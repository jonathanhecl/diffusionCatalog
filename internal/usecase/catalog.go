package usecase

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/metadata"
	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
)

// CatalogService coordinates catalog querying, agnostic tagging, grouping,
// multi-root media folders, per-folder .diffusion-catalog.json manifests, runtime DB switching,
// and Ollama / oMLX prompt generation (Vision, Image2Prompt, Text2Prompt).
type CatalogService struct {
	mediaDir string
	cacheDir string
	repo     domain.CatalogRepository
	ollama   domain.OllamaProvider

	aiStatusMu    sync.RWMutex
	aiRefreshMu   sync.Mutex
	aiRefreshing  atomic.Bool
	aiStatusCache AIBackendStatus
	aiStatusTime  time.Time
}

// NewCatalogService creates a new CatalogService.
func NewCatalogService(mediaDir string, repo domain.CatalogRepository, ollama domain.OllamaProvider) *CatalogService {
	s := &CatalogService{
		mediaDir: mediaDir,
		repo:     repo,
		ollama:   ollama,
	}
	if ollama != nil && repo != nil {
		s.triggerBackgroundAIRefresh()
	}
	return s
}

func (s *CatalogService) triggerBackgroundAIRefresh() {
	if s.ollama == nil || s.repo == nil {
		return
	}
	if !s.aiRefreshing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.aiRefreshing.Store(false)
		bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = s.InspectAIBackendsFresh(bgCtx)
	}()
}

// SetCacheDir sets the runtime cache directory for resolving stored crops and cache assets.
func (s *CatalogService) SetCacheDir(cacheDir string) {
	s.cacheDir = cacheDir
}

// CurrentDBPath returns the active global SQLite database path.
func (s *CatalogService) CurrentDBPath() string {
	return s.repo.CurrentDBPath()
}

// SwitchDatabase switches the active global SQLite database file at runtime.
func (s *CatalogService) SwitchDatabase(ctx context.Context, newDBPath string) error {
	if err := s.repo.SwitchDB(ctx, newDBPath); err != nil {
		return err
	}
	roots, _ := s.repo.ListMediaRoots(ctx)
	if len(roots) == 0 && strings.TrimSpace(s.mediaDir) != "" {
		_, _ = s.repo.UpsertMediaRoot(ctx, &domain.MediaRoot{
			Path:    s.mediaDir,
			Label:   filepath.Base(s.mediaDir),
			Enabled: true,
		})
	}
	return nil
}

// ListMediaRoots returns all registered media root folders enriched with their default categories.
func (s *CatalogService) ListMediaRoots(ctx context.Context) ([]domain.MediaRoot, error) {
	roots, err := s.repo.ListMediaRoots(ctx)
	if err != nil {
		return nil, err
	}
	defaults, _ := s.repo.ListDefaultCategories(ctx)
	for i := range roots {
		roots[i].Categories = defaults
	}
	return roots, nil
}

// AddMediaRoot registers a new media root folder (local directory or external drive).
func (s *CatalogService) AddMediaRoot(ctx context.Context, path, label string) (int64, error) {
	root := &domain.MediaRoot{
		Path:    strings.TrimSpace(path),
		Label:   strings.TrimSpace(label),
		Enabled: true,
	}
	return s.repo.UpsertMediaRoot(ctx, root)
}

// DeleteMediaRoot removes a media root folder from the catalog index without deleting any files on disk.
func (s *CatalogService) DeleteMediaRoot(ctx context.Context, id int64) error {
	return s.repo.DeleteMediaRoot(ctx, id)
}

// ListDefaultCategories returns the global default agnostic categories and subcategories.
func (s *CatalogService) ListDefaultCategories(ctx context.Context) ([]domain.DefaultCategory, error) {
	return s.repo.ListDefaultCategories(ctx)
}

// ListTags returns all tags ordered by usage count and name.
func (s *CatalogService) ListTags(ctx context.Context) ([]domain.Tag, error) {
	return s.repo.ListTags(ctx)
}

// UpsertDefaultCategory creates or updates a global default category and its subcategories.
func (s *CatalogService) UpsertDefaultCategory(ctx context.Context, name, facet, color, subcategoriesCSV string) (int64, error) {
	var subs []string
	for _, part := range strings.Split(subcategoriesCSV, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			subs = append(subs, p)
		}
	}
	cat := &domain.DefaultCategory{
		Name:          strings.TrimSpace(name),
		Facet:         strings.TrimSpace(facet),
		Color:         strings.TrimSpace(color),
		Subcategories: subs,
	}
	id, err := s.repo.UpsertDefaultCategory(ctx, cat)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// DeleteDefaultCategory removes a global default category by ID.
func (s *CatalogService) DeleteDefaultCategory(ctx context.Context, id int64) error {
	return s.repo.DeleteDefaultCategory(ctx, id)
}

// MediaRootPathByID returns the filesystem path for a registered media root without
// extra asset-count aggregation or stat calls.
func (s *CatalogService) MediaRootPathByID(ctx context.Context, id int64) string {
	if s.repo == nil || id <= 0 {
		return ""
	}
	p, err := s.repo.GetMediaRootPathByID(ctx, id)
	if err != nil {
		return ""
	}
	return p
}

// ResolveAssetAbsPath resolves the absolute filesystem path of an asset across any registered MediaRoot.
func (s *CatalogService) ResolveAssetAbsPath(ctx context.Context, asset *domain.MediaAsset) string {
	if asset == nil {
		return ""
	}
	rootPath := strings.TrimSpace(asset.RootPath)
	if rootPath == "" && asset.RootID > 0 {
		if p, err := s.repo.GetMediaRootPathByID(ctx, asset.RootID); err == nil {
			rootPath = p
		}
	}
	if rootPath == "" {
		rootPath = s.mediaDir
	}
	cleanRel := normalizeManifestRelPath(rootPath, asset.RelPath)
	return filepath.Join(rootPath, filepath.FromSlash(cleanRel))
}

// Query returns a paginated, facet-filtered catalog page.
func (s *CatalogService) Query(ctx context.Context, filter domain.CatalogFilter) (*domain.CatalogPage, error) {
	if strings.TrimSpace(filter.Query) != "" && s.ollama != nil {
		if settings, err := s.repo.GetSettings(ctx); err == nil && settings.EmbeddingEnabled && strings.TrimSpace(settings.EmbeddingModel) != "" {
			embRoute := settings.ResolveEmbeddingRoute()
			if strings.TrimSpace(embRoute.Model) != "" {
				embedCtx, embedCancel := context.WithTimeout(ctx, 3*time.Second)
				queryVec, err := s.ollama.EmbedText(embedCtx, embRoute.ProviderType, embRoute.BaseURL, embRoute.APIKey, embRoute.Model, filter.Query)
				embedCancel()
				if err != nil {
					log.Printf("[CATALOG] Embedding query error for %q: %v", filter.Query, err)
				} else if len(queryVec) > 0 {
					if similarIDs, err := s.repo.FindSimilarAssetIDs(ctx, queryVec, embRoute.Model, 0.20, 50); err == nil && len(similarIDs) > 0 {
						filter.EmbeddingAssetIDs = similarIDs
						log.Printf("[CATALOG] Semantic search for %q with %s matched %d asset(s)", filter.Query, embRoute.Model, len(similarIDs))
					} else if err != nil {
						log.Printf("[CATALOG] FindSimilarAssetIDs error for %q: %v", filter.Query, err)
					}
				}
			}
		}
	}

	page, err := s.repo.QueryCatalog(ctx, filter)
	if err != nil {
		return nil, err
	}
	defaults, _ := s.repo.ListDefaultCategories(ctx)
	for i := range page.MediaRoots {
		page.MediaRoots[i].Categories = defaults
	}
	return page, nil
}

// GetAsset fetches an asset by ID and increments its view count asynchronously
// so opening detail views never blocks on a background SQLite write lock.
func (s *CatalogService) GetAsset(ctx context.Context, id int64) (*domain.MediaAsset, error) {
	asset, err := s.repo.GetAssetByID(ctx, id)
	if err == nil && asset != nil {
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = s.repo.IncrementAssetView(bgCtx, id)
		}()
	}
	return asset, err
}

// GetAssetWorkflow localizes the full workflow or generation JSON for an asset,
// preferring cached full ComfyUI UI workflows, then inspecting the source media file on disk in pure Go
// (lazily caching the result in SQLite), and finally falling back to RawMetadata JSON.
func (s *CatalogService) GetAssetWorkflow(ctx context.Context, asset *domain.MediaAsset) (*domain.WorkflowInfo, bool) {
	if asset == nil {
		return nil, false
	}

	if asset.Metadata.WorkflowJSON != "" {
		if wf, ok := metadata.ClassifyWorkflowJSON(asset.Metadata.WorkflowJSON); ok && wf.Kind == "comfyui_workflow" {
			wf.FileName = metadata.SuggestedWorkflowFileName(asset.FileName)
			return &wf, true
		}
	}

	if absPath := s.ResolveAssetAbsPath(ctx, asset); absPath != "" {
		if wf, ok := metadata.ExtractWorkflowFromFile(absPath, asset.MediaType); ok {
			wf.FileName = metadata.SuggestedWorkflowFileName(asset.FileName)
			if s.repo != nil && asset.ID > 0 {
				_ = s.repo.UpdateAssetWorkflowJSON(ctx, asset.ID, wf.JSON)
			}
			asset.Metadata.WorkflowJSON = wf.JSON
			return &wf, true
		}
	}

	if asset.Metadata.WorkflowJSON != "" {
		if wf, ok := metadata.ClassifyWorkflowJSON(asset.Metadata.WorkflowJSON); ok {
			wf.FileName = metadata.SuggestedWorkflowFileName(asset.FileName)
			return &wf, true
		}
	}
	if asset.Metadata.RawMetadata != "" {
		if wf, ok := metadata.ClassifyWorkflowJSON(asset.Metadata.RawMetadata); ok {
			wf.FileName = metadata.SuggestedWorkflowFileName(asset.FileName)
			return &wf, true
		}
	}
	return nil, false
}

// GetAssetWorkflowByID fetches an asset without incrementing view count and returns its localized workflow JSON.
func (s *CatalogService) GetAssetWorkflowByID(ctx context.Context, assetID int64) (*domain.WorkflowInfo, error) {
	if s.repo == nil || assetID <= 0 {
		return nil, nil
	}
	asset, err := s.repo.GetAssetByID(ctx, assetID)
	if err != nil {
		return nil, err
	}
	wf, ok := s.GetAssetWorkflow(ctx, asset)
	if !ok {
		return nil, nil
	}
	return wf, nil
}

// DeleteAsset deletes a media file from disk (including sidecars), removes it from folder manifest,
// and deletes the asset record from the repository.
func (s *CatalogService) DeleteAsset(ctx context.Context, id int64) error {
	asset, err := s.repo.GetAssetByID(ctx, id)
	if err != nil {
		return err
	}
	if asset == nil {
		return fmt.Errorf("asset %d not found", id)
	}

	rootPath := s.mediaDir
	if asset.RootPath != "" {
		rootPath = asset.RootPath
	} else if asset.RootID > 0 {
		if roots, err := s.repo.ListMediaRoots(ctx); err == nil {
			for _, r := range roots {
				if r.ID == asset.RootID && r.Path != "" {
					rootPath = r.Path
					break
				}
			}
		}
	}

	cleanRel := normalizeManifestRelPath(rootPath, asset.RelPath)
	fullPath := filepath.Join(rootPath, filepath.FromSlash(cleanRel))

	// 1. Remove from disk if file exists
	if _, err := os.Stat(fullPath); err == nil {
		_ = os.Remove(fullPath)
	}

	// 2. Remove companion sidecars (.txt, .caption, .json)
	base := strings.TrimSuffix(fullPath, filepath.Ext(fullPath))
	for _, ext := range []string{".txt", ".caption", ".json"} {
		sidecar := base + ext
		if sidecar != fullPath {
			_ = os.Remove(sidecar)
		}
	}

	// 3. Remove from folder manifest if it was tracked
	_ = RemoveAssetFromFolderManifest(rootPath, asset.RelPath)

	// 4. Delete from database (cascades to tags, groups, characters, faces, fts)
	return s.repo.DeleteAsset(ctx, id)
}

// GetAdjacentAssetIDs returns the previous and next asset IDs relative to the specified asset ID,
// respecting the specified filter criteria and sort order.
func (s *CatalogService) GetAdjacentAssetIDs(ctx context.Context, id int64, filter domain.CatalogFilter) (int64, int64, error) {
	return s.repo.GetAdjacentAssetIDs(ctx, id, filter)
}

// RelatedAssetsBundle holds related assets sharing the same Category, Group, or Checkpoint Model as a selected asset.
type RelatedAssetsBundle struct {
	SameCategory []domain.MediaAsset
	SameGroup    []domain.MediaAsset
	SameModel    []domain.MediaAsset
}

// GetRelatedAssets finds other cataloged assets that share the same Category, Group, or Checkpoint Model.
func (s *CatalogService) GetRelatedAssets(ctx context.Context, asset *domain.MediaAsset) RelatedAssetsBundle {
	var b RelatedAssetsBundle
	if asset == nil {
		return b
	}

	excludeSelf := func(items []domain.MediaAsset, max int) []domain.MediaAsset {
		var out []domain.MediaAsset
		for _, a := range items {
			if a.ID != asset.ID {
				out = append(out, a)
				if len(out) >= max {
					break
				}
			}
		}
		return out
	}

	if asset.Category != "" {
		if p, err := s.repo.QueryCatalog(ctx, domain.CatalogFilter{Category: asset.Category, PerPage: 12}); err == nil && p != nil {
			b.SameCategory = excludeSelf(p.Assets, 8)
		}
	}
	if len(asset.Groups) > 0 {
		if p, err := s.repo.QueryCatalog(ctx, domain.CatalogFilter{GroupID: asset.Groups[0].ID, PerPage: 12}); err == nil && p != nil {
			b.SameGroup = excludeSelf(p.Assets, 8)
		}
	}
	if asset.Metadata.ModelName != "" {
		if p, err := s.repo.QueryCatalog(ctx, domain.CatalogFilter{ModelName: asset.Metadata.ModelName, PerPage: 12}); err == nil && p != nil {
			b.SameModel = excludeSelf(p.Assets, 8)
		}
	}
	return b
}

// SetAssetCategory updates an asset's category and subcategory in SQLite.
func (s *CatalogService) SetAssetCategory(ctx context.Context, assetID int64, category, subcategory string) error {
	if err := s.repo.UpdateAssetCategory(ctx, assetID, category, subcategory); err != nil {
		return err
	}
	if strings.TrimSpace(category) != "" {
		if t, err := s.repo.UpsertTag(ctx, strings.TrimSpace(category), "category", "#2563eb"); err == nil {
			_ = s.repo.AttachTagToAsset(ctx, assetID, t.ID)
		}
	}
	if strings.TrimSpace(subcategory) != "" {
		if t, err := s.repo.UpsertTag(ctx, strings.TrimSpace(subcategory), "subcategory", "#059669"); err == nil {
			_ = s.repo.AttachTagToAsset(ctx, assetID, t.ID)
		}
	}
	return nil
}

// RateAsset updates an asset's 0-10 score and favorite flag in SQLite.
func (s *CatalogService) RateAsset(ctx context.Context, assetID int64, rating int, favorite bool) error {
	if rating < 0 {
		rating = 0
	}
	if rating > 10 {
		rating = 10
	}
	return s.repo.UpdateAssetRating(ctx, assetID, rating, favorite)
}

// AddTagToAsset creates or updates an agnostic tag and attaches it to an asset in SQLite.
func (s *CatalogService) AddTagToAsset(ctx context.Context, assetID int64, name, facet string) error {
	name = strings.TrimSpace(strings.TrimPrefix(name, "#"))
	if name == "" {
		return nil
	}
	if facet == "" {
		facet = "general"
	}
	t, err := s.repo.UpsertTag(ctx, name, strings.ToLower(strings.TrimSpace(facet)), "#2563eb")
	if err != nil {
		return err
	}
	return s.repo.AttachTagToAsset(ctx, assetID, t.ID)
}

// RemoveTagFromAsset detaches an agnostic tag from an asset.
func (s *CatalogService) RemoveTagFromAsset(ctx context.Context, assetID, tagID int64) error {
	return s.repo.DetachTagFromAsset(ctx, assetID, tagID)
}

// CreateGroup creates a new agnostic group and optionally links an initial asset.
func (s *CatalogService) CreateGroup(ctx context.Context, name, category, description string, initialAssetID int64) (int64, error) {
	g := &domain.Group{
		Name:        strings.TrimSpace(name),
		Category:    strings.TrimSpace(category),
		Description: strings.TrimSpace(description),
	}
	if initialAssetID > 0 {
		g.CoverAssetID = &initialAssetID
	}
	gid, err := s.repo.CreateGroup(ctx, g)
	if err != nil {
		return 0, err
	}
	if initialAssetID > 0 {
		_ = s.repo.AttachAssetToGroup(ctx, gid, initialAssetID)
	}
	return gid, nil
}

// AssignAssetToGroup attaches an existing asset to a group.
func (s *CatalogService) AssignAssetToGroup(ctx context.Context, groupID, assetID int64) error {
	return s.repo.AttachAssetToGroup(ctx, groupID, assetID)
}

// RemoveAssetFromGroup detaches an asset from a group.
func (s *CatalogService) RemoveAssetFromGroup(ctx context.Context, groupID, assetID int64) error {
	return s.repo.DetachAssetFromGroup(ctx, groupID, assetID)
}

// UpdateGroup updates a collection's title and description.
func (s *CatalogService) UpdateGroup(ctx context.Context, id int64, name, description string) error {
	return s.repo.UpdateGroup(ctx, id, name, description)
}

// DeleteGroup deletes a collection by ID.
func (s *CatalogService) DeleteGroup(ctx context.Context, id int64) error {
	return s.repo.DeleteGroup(ctx, id)
}

// ListGroups returns all agnostic groups.
func (s *CatalogService) ListGroups(ctx context.Context) ([]domain.Group, error) {
	return s.repo.ListGroups(ctx)
}

func (s *CatalogService) RenameFaceCluster(ctx context.Context, oldLabel, newLabel string) error {
	oldLabel = strings.TrimSpace(oldLabel)
	newLabel = strings.TrimSpace(newLabel)
	if oldLabel == "" || newLabel == "" {
		return fmt.Errorf("cluster names cannot be empty")
	}
	return s.repo.RenameFaceCluster(ctx, oldLabel, newLabel)
}

// DetachFaceFromCluster moves a single face out of its current group into a new standalone identity.
func (s *CatalogService) DetachFaceFromCluster(ctx context.Context, faceID int64) error {
	newLabel := fmt.Sprintf("Identity #%d", faceID)
	return s.repo.UpdateFaceCluster(ctx, faceID, newLabel)
}

// GetSettings retrieves application and Ollama model routing settings.
func (s *CatalogService) GetSettings(ctx context.Context) (domain.AppSettings, error) {
	return s.repo.GetSettings(ctx)
}

// SaveSettings updates application and Ollama model routing settings.
func (s *CatalogService) SaveSettings(ctx context.Context, cfg domain.AppSettings) error {
	return s.repo.SaveSettings(ctx, cfg)
}

// SetDefaultTargetGenerator updates the active default target generator slug.
func (s *CatalogService) SetDefaultTargetGenerator(ctx context.Context, slug string) error {
	return s.repo.SetDefaultTargetGenerator(ctx, slug)
}

// ListPromptProfiles returns all generator system prompt profiles (flux, krea2, moss, minimaxh3, etc.).
func (s *CatalogService) ListPromptProfiles(ctx context.Context) ([]domain.PromptProfile, error) {
	return s.repo.ListPromptProfiles(ctx)
}

// UpsertPromptProfile saves or updates a generator system prompt profile.
func (s *CatalogService) UpsertPromptProfile(ctx context.Context, p *domain.PromptProfile) (int64, error) {
	return s.repo.UpsertPromptProfile(ctx, p)
}

// DeletePromptProfile deletes a generator system prompt profile by ID.
func (s *CatalogService) DeletePromptProfile(ctx context.Context, id int64) error {
	return s.repo.DeletePromptProfile(ctx, id)
}

// ListModelLoRAs lists model-scoped LoRA documentation entries.
func (s *CatalogService) ListModelLoRAs(ctx context.Context, profileSlug string) ([]domain.ModelLoRA, error) {
	return s.repo.ListModelLoRAs(ctx, profileSlug)
}

// UpsertModelLoRA creates or updates a model-scoped LoRA documentation entry.
func (s *CatalogService) UpsertModelLoRA(ctx context.Context, l *domain.ModelLoRA) (int64, error) {
	return s.repo.UpsertModelLoRA(ctx, l)
}

// DeleteModelLoRA deletes a model-scoped LoRA documentation entry by ID.
func (s *CatalogService) DeleteModelLoRA(ctx context.Context, id int64) error {
	return s.repo.DeleteModelLoRA(ctx, id)
}

// ListKnowledgeSnippets lists all modular contextual knowledge snippets.
func (s *CatalogService) ListKnowledgeSnippets(ctx context.Context) ([]domain.KnowledgeSnippet, error) {
	return s.repo.ListKnowledgeSnippets(ctx)
}

// UpsertKnowledgeSnippet creates or updates a modular contextual knowledge snippet.
func (s *CatalogService) UpsertKnowledgeSnippet(ctx context.Context, k *domain.KnowledgeSnippet) (int64, error) {
	return s.repo.UpsertKnowledgeSnippet(ctx, k)
}

// DeleteKnowledgeSnippet deletes a knowledge snippet by ID.
func (s *CatalogService) DeleteKnowledgeSnippet(ctx context.Context, id int64) error {
	return s.repo.DeleteKnowledgeSnippet(ctx, id)
}

// GetKnowledgeSnippetByID fetches a knowledge snippet by ID.
func (s *CatalogService) GetKnowledgeSnippetByID(ctx context.Context, id int64) (*domain.KnowledgeSnippet, error) {
	return s.repo.GetKnowledgeSnippetByID(ctx, id)
}

func (s *CatalogService) buildLoRAContextBlock(ctx context.Context, targetSlug string, loraIDs []int64) string {
	if len(loraIDs) == 0 {
		return ""
	}
	loras, err := s.repo.GetModelLoRAsByIDs(ctx, loraIDs)
	if err != nil || len(loras) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Selected LoRAs for Target Model '%s' (MUST be applied in the generated prompt following their rules and examples):\n", targetSlug))
	for i, l := range loras {
		triggerInfo := l.TriggerWords
		if strings.TrimSpace(triggerInfo) == "" {
			triggerInfo = "None (triggerless LoRA — apply via style/description and syntax tag)"
		}
		b.WriteString(fmt.Sprintf(
			"%d) LoRA Name: %s (Target Engine: %s)\n   - Syntax / Weight Tag: %s (Recommended Weight: %s)\n   - Trigger Words: %s\n   - Purpose & Behavior: %s\n   - Reference Usage Examples:\n     %s\n",
			i+1, l.Name, l.ProfileSlug, l.SyntaxTag, l.RecommendedWeight, triggerInfo, l.Description, l.UsageExamples,
		))
	}
	return b.String()
}

func (s *CatalogService) buildKnowledgeContextBlock(ctx context.Context, knowledgeIDs []int64) string {
	if len(knowledgeIDs) == 0 {
		return ""
	}
	snippets, err := s.repo.GetKnowledgeSnippetsByIDs(ctx, knowledgeIDs)
	if err != nil || len(snippets) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("Contextual Knowledge & Domain Directives (MUST be incorporated and respected across prompts):\n")
	for i, snip := range snippets {
		desc := ""
		if strings.TrimSpace(snip.Description) != "" {
			desc = " - " + strings.TrimSpace(snip.Description)
		}
		b.WriteString(fmt.Sprintf(
			"%d) [%s]%s:\n%s\n\n",
			i+1, snip.Title, desc, strings.TrimSpace(snip.Content),
		))
	}
	return strings.TrimSpace(b.String())
}

// AIProviderStatus summarizes the live connectivity and discovered models for a single configured provider.
type AIProviderStatus struct {
	ProviderID string                   `json:"provider_id"`
	Label      string                   `json:"label"`
	Type       domain.AIProviderType    `json:"type"`
	BaseURL    string                   `json:"base_url"`
	Online     bool                     `json:"online"`
	Version    string                   `json:"version,omitempty"`
	Error      string                   `json:"error,omitempty"`
	Models     []domain.OllamaModelInfo `json:"models"`
}

// AIBackendStatus summarizes the live connectivity and discovered models of all configured AI providers.
type AIBackendStatus struct {
	Checked       bool                        `json:"checked"`
	Providers     map[string]AIProviderStatus `json:"providers"`
	OllamaOnline  bool                        `json:"ollama_online"`
	OllamaVersion string                      `json:"ollama_version"`
	OllamaModels  []domain.OllamaModelInfo    `json:"ollama_models"`
	OMLXOnline    bool                        `json:"omlx_online"`
	OMLXModels    []domain.OllamaModelInfo    `json:"omlx_models"`
	AllModels     []domain.OllamaModelInfo    `json:"all_models"`
}

type ollamaKeyProvider interface {
	CheckStatusWithKey(ctx context.Context, baseURL, apiKey string) (string, bool)
	ListModelsWithKey(ctx context.Context, baseURL, apiKey string) ([]domain.OllamaModelInfo, error)
}

// InvalidateAICache resets the cache timestamp so the next call or background refresh fetches fresh data.
func (s *CatalogService) InvalidateAICache() {
	s.aiStatusMu.Lock()
	s.aiStatusTime = time.Time{}
	s.aiStatusMu.Unlock()
}

// InspectAIBackends returns cached AI backend status immediately without blocking HTTP handlers.
// If the cache is cold or stale (>= 1 min), it returns the current cached snapshot (empty if cold)
// and triggers a coalesced background probe.
func (s *CatalogService) InspectAIBackends(ctx context.Context) AIBackendStatus {
	s.aiStatusMu.RLock()
	cached := s.aiStatusCache
	cachedAt := s.aiStatusTime
	s.aiStatusMu.RUnlock()

	if !cachedAt.IsZero() && time.Since(cachedAt) < 1*time.Minute {
		return cached
	}

	s.triggerBackgroundAIRefresh()
	return cached
}

// InspectAIBackendsFresh probes live servers and updates the cache, coalescing concurrent bursts within 5 seconds.
func (s *CatalogService) InspectAIBackendsFresh(ctx context.Context) AIBackendStatus {
	return s.refreshAIBackends(ctx, true)
}

// ForceInspectAIBackends unconditionally probes live servers and updates the cache, bypassing any short-term dedup window.
func (s *CatalogService) ForceInspectAIBackends(ctx context.Context) AIBackendStatus {
	return s.refreshAIBackends(ctx, false)
}

// ProbeProvider tests connectivity and lists discovered models for a single provider configuration (even unsaved).
func (s *CatalogService) ProbeProvider(ctx context.Context, p domain.AIProvider) AIProviderStatus {
	probeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	p.Type = domain.NormalizeProviderType(p.Type)
	p.BaseURL = strings.TrimSpace(p.BaseURL)
	p.APIKey = strings.TrimSpace(p.APIKey)
	p.Label = strings.TrimSpace(p.Label)
	if p.Label == "" {
		if p.Type == domain.ProviderOpenAI {
			p.Label = "OpenAI Compatible"
		} else {
			p.Label = "Ollama"
		}
	}

	res := s.probeSingleProvider(probeCtx, p)
	if p.ID != "" {
		s.aiStatusMu.Lock()
		if s.aiStatusCache.Providers == nil {
			s.aiStatusCache.Providers = make(map[string]AIProviderStatus)
		}
		s.aiStatusCache.Providers[p.ID] = res
		s.aiStatusMu.Unlock()
	}
	return res
}

func (s *CatalogService) probeSingleProvider(ctx context.Context, p domain.AIProvider) AIProviderStatus {
	pType := domain.NormalizeProviderType(p.Type)
	res := AIProviderStatus{
		ProviderID: p.ID,
		Label:      p.Label,
		Type:       pType,
		BaseURL:    strings.TrimSpace(p.BaseURL),
		Models:     []domain.OllamaModelInfo{},
	}
	if s.ollama == nil || res.BaseURL == "" {
		if res.BaseURL == "" {
			res.Error = "endpoint URL is empty"
		}
		return res
	}

	if pType == domain.ProviderOllama {
		var ver string
		var online bool
		var models []domain.OllamaModelInfo
		var listErr error
		if kp, ok := s.ollama.(ollamaKeyProvider); ok && strings.TrimSpace(p.APIKey) != "" {
			ver, online = kp.CheckStatusWithKey(ctx, res.BaseURL, p.APIKey)
			if online {
				models, listErr = kp.ListModelsWithKey(ctx, res.BaseURL, p.APIKey)
			}
		} else {
			ver, online = s.ollama.CheckStatus(ctx, res.BaseURL)
			if online {
				models, listErr = s.ollama.ListModels(ctx, res.BaseURL)
			}
		}
		if online {
			res.Online = true
			res.Version = ver
			if listErr != nil {
				res.Error = listErr.Error()
			}
			for i := range models {
				models[i].ProviderID = p.ID
				models[i].Provider = domain.ProviderOllama
			}
			if models != nil {
				res.Models = models
			}
		} else {
			res.Error = "unreachable"
		}
		return res
	}

	models, err := s.ollama.ListOMLXModels(ctx, res.BaseURL, p.APIKey)
	if err == nil {
		res.Online = true
		for i := range models {
			models[i].ProviderID = p.ID
			models[i].Provider = domain.ProviderOpenAI
		}
		if models != nil {
			res.Models = models
		}
	} else {
		res.Error = err.Error()
	}
	return res
}

func (s *CatalogService) refreshAIBackends(ctx context.Context, respectMinInterval bool) AIBackendStatus {
	s.aiRefreshMu.Lock()
	defer s.aiRefreshMu.Unlock()

	if respectMinInterval {
		// Double-check if another goroutine just refreshed the cache while waiting for the lock
		s.aiStatusMu.RLock()
		if !s.aiStatusTime.IsZero() && time.Since(s.aiStatusTime) < 5*time.Second {
			cached := s.aiStatusCache
			s.aiStatusMu.RUnlock()
			return cached
		}
		s.aiStatusMu.RUnlock()
	}

	// Use an independent probe context with timeout so client cancellations (e.g. browser F5 reload)
	// never abort backend network checks mid-flight or cache false offline states.
	probeCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	st := s.probeAIBackends(probeCtx)
	st.Checked = true

	s.aiStatusMu.Lock()
	s.aiStatusCache = st
	s.aiStatusTime = time.Now()
	s.aiStatusMu.Unlock()

	return st
}

// probeAIBackends checks all configured AI providers concurrently and aggregates their model lists.
func (s *CatalogService) probeAIBackends(ctx context.Context) AIBackendStatus {
	st := AIBackendStatus{
		Providers:    make(map[string]AIProviderStatus),
		OllamaModels: []domain.OllamaModelInfo{},
		OMLXModels:   []domain.OllamaModelInfo{},
		AllModels:    []domain.OllamaModelInfo{},
	}
	if s.ollama == nil || s.repo == nil {
		return st
	}
	cfg, err := s.repo.GetSettings(ctx)
	if err != nil {
		return st
	}

	providers := cfg.EffectiveProviders()
	if len(providers) == 0 {
		return st
	}

	results := make([]AIProviderStatus, len(providers))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Add(1)
		go func(idx int, prov domain.AIProvider) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			results[idx] = s.probeSingleProvider(ctx, prov)
		}(i, p)
	}
	wg.Wait()

	for i, p := range providers {
		res := results[i]
		if res.ProviderID == "" {
			res.ProviderID = p.ID
			res.Label = p.Label
			res.Type = domain.NormalizeProviderType(p.Type)
			res.BaseURL = p.BaseURL
			res.Models = []domain.OllamaModelInfo{}
		}
		st.Providers[p.ID] = res
		if res.Type == domain.ProviderOllama {
			if res.Online {
				st.OllamaOnline = true
				if st.OllamaVersion == "" && res.Version != "" {
					st.OllamaVersion = res.Version
				}
			}
			st.OllamaModels = append(st.OllamaModels, res.Models...)
		} else {
			if res.Online {
				st.OMLXOnline = true
			}
			st.OMLXModels = append(st.OMLXModels, res.Models...)
		}
		st.AllModels = append(st.AllModels, res.Models...)
	}

	return st
}

func (s *CatalogService) lookupCachedModel(providerID, modelName string) (*domain.OllamaModelInfo, bool) {
	modelName = strings.TrimSpace(modelName)
	if modelName == "" {
		return nil, false
	}
	s.aiStatusMu.RLock()
	st := s.aiStatusCache
	s.aiStatusMu.RUnlock()

	if providerID != "" && st.Providers != nil {
		if ps, ok := st.Providers[providerID]; ok {
			for i := range ps.Models {
				if ps.Models[i].Name == modelName {
					m := ps.Models[i]
					return &m, true
				}
			}
		}
	}
	for i := range st.AllModels {
		if st.AllModels[i].Name == modelName {
			m := st.AllModels[i]
			return &m, true
		}
	}
	return nil, false
}

// ResolveRoleRoute resolves the concrete provider, endpoint, API key, model, and thinking level for a role,
// applying any per-request execution override and stripping ThinkLevel if cached model metadata confirms thinking is unsupported.
func (s *CatalogService) ResolveRoleRoute(cfg domain.AppSettings, role string, override domain.PromptExecutionOverride) domain.ResolvedAIRoute {
	route := cfg.ResolveRole(role)

	overrideProvKey := domain.SanitizeModelValue(override.ProviderID)
	if overrideProvKey == "" {
		overrideProvKey = domain.SanitizeModelValue(string(override.Provider))
	}
	if overrideProvKey != "" {
		if prov, ok := cfg.FindProvider(overrideProvKey); ok {
			route.ProviderID = prov.ID
			route.ProviderLabel = prov.Label
			route.ProviderType = domain.NormalizeProviderType(prov.Type)
			route.BaseURL = prov.BaseURL
			route.APIKey = prov.APIKey
		} else {
			route.ProviderID = overrideProvKey
			route.ProviderType = domain.NormalizeProviderType(domain.AIProviderType(overrideProvKey))
		}
	}

	if mod := domain.SanitizeModelValue(override.Model); mod != "" {
		route.Model = mod
	}

	if tl := domain.SanitizeModelValue(override.ThinkLevel); tl != "" && tl != "settings" && tl != "default" {
		route.ThinkLevel = tl
	}

	if s != nil {
		if modInfo, ok := s.lookupCachedModel(route.ProviderID, route.Model); ok && !modInfo.SupportsThinking() {
			route.ThinkLevel = ""
		}
	}

	return route
}

// ListGeneratedPrompts returns stored prompts generated from assets or prompt studio.
func (s *CatalogService) ListGeneratedPrompts(ctx context.Context, assetID int64, limit int) ([]domain.GeneratedPrompt, error) {
	return s.repo.ListGeneratedPrompts(ctx, assetID, limit)
}

// ClearGeneratedPrompts deletes recorded prompts from storage.
func (s *CatalogService) ClearGeneratedPrompts(ctx context.Context, assetID int64) error {
	if s.repo == nil {
		return nil
	}
	return s.repo.ClearGeneratedPrompts(ctx, assetID)
}

// ResolveExecutionRoute resolves the provider, model, baseURL, and thinking level for a prompt generation task,
// applying any per-request quick overrides on top of the persistent Settings defaults.
func (s *CatalogService) ResolveExecutionRoute(cfg domain.AppSettings, defaultProvider domain.AIProviderType, defaultModel, defaultThink string, override domain.PromptExecutionOverride) (domain.AIProviderType, string, string, string) {
	return resolveExecutionRoute(cfg, defaultProvider, defaultModel, defaultThink, override)
}

func resolveExecutionRoute(cfg domain.AppSettings, defaultProvider domain.AIProviderType, defaultModel, defaultThink string, override domain.PromptExecutionOverride) (domain.AIProviderType, string, string, string) {
	prov := defaultProvider
	model := defaultModel
	think := defaultThink

	if override.Provider != "" {
		prov = override.Provider
		if pMod, pThink := cfg.GetProviderDefaults(prov); pMod != "" {
			model = pMod
			think = pThink
		}
	}

	if override.Model != "" {
		model = override.Model
	}

	prov = domain.AIProviderType(strings.Trim(strings.TrimSpace(string(prov)), "\"' \t\r\n"))
	model = strings.Trim(strings.TrimSpace(model), "\"' \t\r\n")
	think = strings.Trim(strings.TrimSpace(think), "\"' \t\r\n")

	// Auto-detect provider if model name indicates MLX/OpenAI but provider was left as ollama
	modelUpper := strings.ToUpper(model)
	if prov == domain.ProviderOllama && (strings.Contains(modelUpper, "-MLX") || strings.Contains(modelUpper, "MLX-") || strings.HasPrefix(modelUpper, "MLX/") || strings.Contains(modelUpper, ".MLX")) {
		prov = domain.ProviderOpenAI
	}

	if prov == "" {
		prov = domain.ProviderOllama
	}

	if override.ThinkLevel != "" && override.ThinkLevel != "settings" && override.ThinkLevel != "default" {
		think = override.ThinkLevel
	}
	if think == "" {
		think = "off"
	}

	baseURL := cfg.OllamaBaseURL
	if prov == domain.ProviderOpenAI || prov == domain.ProviderOMLX {
		baseURL = cfg.OpenAIBaseURL
		if baseURL == "" {
			baseURL = cfg.OMLXBaseURL
		}
	}
	return prov, model, baseURL, think
}

// captionFallbackSystemPrompt is used when a model returns an empty completion for a
// prompt-engineering instruction: caption fine-tunes usually answer a direct caption request.
const captionFallbackSystemPrompt = "You are an expert image captioner. Describe the image in one detailed paragraph usable as a diffusion prompt: subject, physical attributes, clothing, pose and expression, environment, lighting, colors, style and camera angle. Output only the caption, without preamble or commentary."

const captionFallbackUserPrompt = "Describe this image."

// RunImage2Prompt runs the configured Ollama or oMLX Image2Prompt (or Remix Text2Prompt) on an asset
// using the selected generator profile's system prompt (e.g., flux, krea2, moss, minimaxh3), selected model LoRAs,
// optional contextual knowledge snippets, and optional quick model/thinking overrides.
func (s *CatalogService) RunImage2Prompt(ctx context.Context, assetID int64, profileSlug, mode, userHint string, loraIDs []int64, knowledgeIDs []int64, override domain.PromptExecutionOverride, saveToAsset bool, frameImagePath string) (string, float64, error) {
	return s.runImage2Prompt(ctx, assetID, profileSlug, mode, "", false, userHint, loraIDs, knowledgeIDs, override, saveToAsset, frameImagePath)
}

// RunImage2PromptWithCaption runs Image2Prompt or Remix using an explicit (editable or cleared)
// original caption separated from the user request.
func (s *CatalogService) RunImage2PromptWithCaption(ctx context.Context, assetID int64, profileSlug, mode, originalCaption, userHint string, loraIDs []int64, knowledgeIDs []int64, override domain.PromptExecutionOverride, saveToAsset bool, frameImagePath string) (string, float64, error) {
	return s.runImage2Prompt(ctx, assetID, profileSlug, mode, originalCaption, true, userHint, loraIDs, knowledgeIDs, override, saveToAsset, frameImagePath)
}

func (s *CatalogService) runImage2Prompt(ctx context.Context, assetID int64, profileSlug, mode, originalCaption string, hasOriginalCaption bool, userHint string, loraIDs []int64, knowledgeIDs []int64, override domain.PromptExecutionOverride, saveToAsset bool, frameImagePath string) (string, float64, error) {
	if s.ollama == nil {
		return "", 0, fmt.Errorf("AI provider is not initialized")
	}

	startTime := time.Now()

	var asset *domain.MediaAsset
	if assetID > 0 {
		var err error
		asset, err = s.repo.GetAssetByID(ctx, assetID)
		if err != nil {
			return "", 0, err
		}
	}

	effectiveCaption := strings.TrimSpace(originalCaption)
	if !hasOriginalCaption && asset != nil {
		effectiveCaption = strings.TrimSpace(asset.Metadata.PositivePrompt)
	}

	// If no asset and no attached image or video frame, delegate to Text2Prompt
	if asset == nil && frameImagePath == "" {
		concept := strings.TrimSpace(userHint)
		if effectiveCaption != "" {
			if concept != "" {
				concept = effectiveCaption + "\n\nUSER REQUEST: " + concept
			} else {
				concept = effectiveCaption
			}
		}
		return s.RunText2Prompt(ctx, concept, profileSlug, loraIDs, knowledgeIDs, override)
	}

	cfg, err := s.repo.GetSettings(ctx)
	if err != nil {
		return "", 0, err
	}
	if profileSlug == "" {
		profileSlug = cfg.DefaultTargetGenerator
	}

	var sysPrompt string
	if prof, err := s.repo.GetPromptProfileBySlug(ctx, profileSlug); err == nil && prof != nil {
		sysPrompt = prof.SystemPrompt
	}

	// Build rich context combining editable original caption, selected LoRA docs, knowledge directives, and USER REQUEST
	var contextParts []string
	if effectiveCaption != "" {
		contextParts = append(contextParts, effectiveCaption)
	}
	if loraDoc := s.buildLoRAContextBlock(ctx, profileSlug, loraIDs); loraDoc != "" {
		contextParts = append(contextParts, loraDoc)
	}
	if knowledgeDoc := s.buildKnowledgeContextBlock(ctx, knowledgeIDs); knowledgeDoc != "" {
		contextParts = append(contextParts, knowledgeDoc)
	}
	if strings.TrimSpace(userHint) != "" {
		contextParts = append(contextParts, "USER REQUEST: "+strings.TrimSpace(userHint))
	}
	combinedHint := strings.Join(contextParts, "\n\n")

	var generated string
	var usedRoute domain.ResolvedAIRoute

	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		if asset != nil || frameImagePath != "" {
			mode = "vision"
		} else {
			mode = "remix"
		}
	}

	if mode == "remix" {
		// Prompt Translation / Text Remix via Completion role
		usedRoute = s.ResolveRoleRoute(cfg, domain.AIRoleCompletion, override)
		promptInstruction := "Transform the following reference asset and scene direction into a final generation prompt for target engine '" + profileSlug + "':\n\n" + combinedHint
		if strings.TrimSpace(combinedHint) == "" {
			promptInstruction = "Generate a rich, detailed, high-quality generation prompt for target engine '" + profileSlug + "'."
		}
		generated, err = s.ollama.TextToPrompt(ctx, usedRoute.ProviderType, usedRoute.BaseURL, usedRoute.APIKey, usedRoute.Model, sysPrompt, promptInstruction, usedRoute.ThinkLevel)
		if err != nil {
			return "", 0, err
		}
	} else {
		// Vision analysis / Image Remix via Vision role
		usedRoute = s.ResolveRoleRoute(cfg, domain.AIRoleVision, override)

		var absPath string
		if frameImagePath != "" {
			absPath = frameImagePath
			log.Printf("[AI] Studio using frame or attached image: %s (model: %s)", absPath, usedRoute.Model)
		} else if asset != nil {
			absPath = s.ResolveAssetAbsPath(ctx, asset)
		} else {
			return "", 0, fmt.Errorf("no media asset or image provided for vision analysis")
		}

		generated, err = s.ollama.ImageToPrompt(ctx, usedRoute.ProviderType, usedRoute.BaseURL, usedRoute.APIKey, usedRoute.Model, sysPrompt, absPath, combinedHint, usedRoute.ThinkLevel)
		if err != nil {
			return "", 0, err
		}
		if strings.TrimSpace(generated) == "" {
			// Caption fine-tunes can return an empty completion for instruction-heavy
			// prompt-engineering prompts while captioning perfectly when asked directly.
			log.Printf("[AI] empty prompt from %q, retrying with caption fallback", usedRoute.Model)
			generated, err = s.ollama.AnalyzeImage(ctx, usedRoute.ProviderType, usedRoute.BaseURL, usedRoute.APIKey, usedRoute.Model, captionFallbackSystemPrompt, absPath, captionFallbackUserPrompt, usedRoute.ThinkLevel)
			if err != nil {
				return "", 0, err
			}
		}
	}

	durationSec := time.Since(startTime).Seconds()

	if generated != "" {
		var aid *int64
		if asset != nil {
			aid = &asset.ID
		}
		modelLabel := usedRoute.Model
		if usedRoute.ThinkLevel != "" {
			modelLabel = fmt.Sprintf("%s (think:%s)", usedRoute.Model, usedRoute.ThinkLevel)
		}
		_, _ = s.repo.SaveGeneratedPrompt(ctx, &domain.GeneratedPrompt{
			AssetID:           aid,
			TargetProfileSlug: profileSlug,
			SceneDirection:    strings.TrimSpace(userHint),
			OutputPrompt:      generated,
			Provider:          usedRoute.ProviderType,
			ModelName:         modelLabel,
			DurationSec:       durationSec,
		})
	}

	if saveToAsset && asset != nil && generated != "" {
		_ = s.repo.UpdateAssetPrompt(ctx, asset.ID, generated, profileSlug)
		asset.Metadata.PositivePrompt = generated
		asset.Metadata.Engine = domain.EngineType(profileSlug)
		absPath := s.ResolveAssetAbsPath(ctx, asset)
		_ = metadata.WritePromptSidecarTXT(absPath, asset.Metadata)
	}
	return generated, durationSec, nil
}

// RunText2Prompt expands or converts a text idea/prompt into a target generator prompt using the configured
// Completion role model, the selected generator profile's system prompt, any selected model-specific LoRAs, optional contextual knowledge snippets, and optional quick model/thinking overrides.
func (s *CatalogService) RunText2Prompt(ctx context.Context, inputConcept, profileSlug string, loraIDs []int64, knowledgeIDs []int64, override domain.PromptExecutionOverride) (string, float64, error) {
	if s.ollama == nil {
		return "", 0, fmt.Errorf("AI provider is not initialized")
	}
	startTime := time.Now()
	cfg, err := s.repo.GetSettings(ctx)
	if err != nil {
		return "", 0, err
	}
	if profileSlug == "" {
		profileSlug = cfg.DefaultTargetGenerator
	}

	var sysPrompt string
	if prof, err := s.repo.GetPromptProfileBySlug(ctx, profileSlug); err == nil && prof != nil {
		sysPrompt = prof.SystemPrompt
	}

	var promptBlocks []string
	if strings.TrimSpace(inputConcept) != "" {
		promptBlocks = append(promptBlocks, "Concept / Scene Request:\n"+strings.TrimSpace(inputConcept))
	}
	if loraDoc := s.buildLoRAContextBlock(ctx, profileSlug, loraIDs); loraDoc != "" {
		promptBlocks = append(promptBlocks, loraDoc+"\nIncorporate the selected LoRA trigger words, stylistic guidance, and syntax tag into the final prompt.")
	}
	if knowledgeDoc := s.buildKnowledgeContextBlock(ctx, knowledgeIDs); knowledgeDoc != "" {
		promptBlocks = append(promptBlocks, knowledgeDoc)
	}
	fullUserPrompt := strings.Join(promptBlocks, "\n\n")

	route := s.ResolveRoleRoute(cfg, domain.AIRoleCompletion, override)

	generated, err := s.ollama.TextToPrompt(ctx, route.ProviderType, route.BaseURL, route.APIKey, route.Model, sysPrompt, fullUserPrompt, route.ThinkLevel)
	if err != nil {
		return "", 0, err
	}
	durationSec := time.Since(startTime).Seconds()
	if generated != "" {
		modelLabel := route.Model
		if route.ThinkLevel != "" {
			modelLabel = fmt.Sprintf("%s (think:%s)", route.Model, route.ThinkLevel)
		}
		_, _ = s.repo.SaveGeneratedPrompt(ctx, &domain.GeneratedPrompt{
			TargetProfileSlug: profileSlug,
			SceneDirection:    strings.TrimSpace(inputConcept),
			OutputPrompt:      generated,
			Provider:          route.ProviderType,
			ModelName:         modelLabel,
			DurationSec:       durationSec,
		})
	}
	return generated, durationSec, nil
}

// Studio Composition and Pose persistence methods

func (s *CatalogService) SaveStudioComposition(ctx context.Context, comp *domain.StudioComposition) (int64, error) {
	return s.repo.SaveStudioComposition(ctx, comp)
}

func (s *CatalogService) GetStudioComposition(ctx context.Context, id int64) (*domain.StudioComposition, error) {
	return s.repo.GetStudioCompositionByID(ctx, id)
}

func (s *CatalogService) ListStudioCompositions(ctx context.Context) ([]domain.StudioComposition, error) {
	return s.repo.ListStudioCompositions(ctx)
}

func (s *CatalogService) DeleteStudioComposition(ctx context.Context, id int64) error {
	return s.repo.DeleteStudioComposition(ctx, id)
}

func (s *CatalogService) UpsertStudioPose(ctx context.Context, pose *domain.StudioPose) (int64, error) {
	return s.repo.UpsertStudioPose(ctx, pose)
}

func (s *CatalogService) ListStudioPoses(ctx context.Context) ([]domain.StudioPose, error) {
	return s.repo.ListStudioPoses(ctx)
}

func (s *CatalogService) DeleteStudioPose(ctx context.Context, id int64) error {
	return s.repo.DeleteStudioPose(ctx, id)
}

// Vec3DTO represents a 3D coordinate or Euler rotation triplet.
type Vec3DTO struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

// Camera3DDTO stores the active 3D perspective camera state and cinematography metadata.
type Camera3DDTO struct {
	Position      *Vec3DTO `json:"position,omitempty"`
	Target        *Vec3DTO `json:"target,omitempty"`
	FOV           float64  `json:"fov,omitempty"`
	FocalLengthMm float64  `json:"focalLengthMm,omitempty"`
	ElevationDeg  float64  `json:"elevationDeg,omitempty"`
	RollDeg       float64  `json:"rollDeg,omitempty"`
	AngleLabel    string   `json:"angleLabel,omitempty"`
	Preset        string   `json:"preset,omitempty"`
}

// Scene Director DTOs for spatial prompt compilation
type SceneElementDTO struct {
	ID                string                 `json:"id"`
	Type              string                 `json:"type"` // "character", "silhouette", "prop", "light", "camera", "note"
	Subtype           string                 `json:"subtype,omitempty"`
	SkeletonType      string                 `json:"skeletonType,omitempty"` // "biped" (or legacy "humanoid"), "quadruped"
	Name              string                 `json:"name,omitempty"`
	Label             string                 `json:"label,omitempty"`
	PropType          string                 `json:"propType,omitempty"`
	SpecificType      string                 `json:"specificType,omitempty"` // user-specified prop appearance/type (e.g. "horse-drawn stagecoach", "stone castle portico")
	X                 float64                `json:"x"`
	Y                 float64                `json:"y"`
	Width             float64                `json:"width,omitempty"`
	Height            float64                `json:"height,omitempty"`
	Scale             float64                `json:"scale,omitempty"`
	Pos3D             *Vec3DTO               `json:"pos3d,omitempty"`
	Rot3D             *Vec3DTO               `json:"rot3d,omitempty"`
	Scale3D           *Vec3DTO               `json:"scale3d,omitempty"`
	Pose3D            map[string]Vec3DTO     `json:"pose3d,omitempty"`
	DepthPlane        string                 `json:"depthPlane,omitempty"`     // "extreme_foreground", "foreground", "midground", "background", "far_background"
	CameraDistance    *float64               `json:"cameraDistance,omitempty"` // 0 (closest to camera / extreme close-up) to 100 (farthest / horizon)
	Rotation          float64                `json:"rotation,omitempty"`
	FlipH             bool                   `json:"flipH,omitempty"`
	Facing            string                 `json:"facing,omitempty"`
	PoseName          string                 `json:"poseName,omitempty"`
	PosePolicy        string                 `json:"posePolicy,omitempty"` // "adaptive" or "fixed"
	Pose              map[string]interface{} `json:"pose,omitempty"`
	Gender            string                 `json:"gender,omitempty"`  // e.g. "male", "female", "androgynous", or custom text
	Stature           string                 `json:"stature,omitempty"` // e.g. "dwarf", "child", "short", "average", "tall", "giant", or custom text
	Species           string                 `json:"species,omitempty"` // free text for quadrupeds (e.g. "dog", "horse", "cat", "wolf", "dragon")
	Age               string                 `json:"age,omitempty"`
	PhysicalHeight    string                 `json:"physicalHeight,omitempty"`
	Physique          string                 `json:"physique,omitempty"`
	Anatomy           string                 `json:"anatomy,omitempty"`
	Expression        string                 `json:"expression,omitempty"`
	Features          string                 `json:"features,omitempty"`
	Hair              string                 `json:"hair,omitempty"`
	Clothing          string                 `json:"clothing,omitempty"`
	Details           string                 `json:"details,omitempty"`
	Description       string                 `json:"description,omitempty"`
	MarkerRole        string                 `json:"markerRole,omitempty"`        // "environment" or "character_feature"
	TargetCharacterID string                 `json:"targetCharacterId,omitempty"` // ID of target character if linked
	TargetBodyPart    string                 `json:"targetBodyPart,omitempty"`    // e.g. "Left Arm", "Right Knee", "Head / Face"
	LookingAtID       string                 `json:"lookingAtId,omitempty"`
	LookingAtName     string                 `json:"lookingAtName,omitempty"`
	LookingAtPart     string                 `json:"lookingAtPart,omitempty"` // "head", "torso", "hips", "hands", "l_hand", "r_hand", "legs", "feet"
	GazeMode          string                 `json:"gazeMode,omitempty"`      // "eyes_only" or "head_and_eyes"
	EyeGaze           *Vec3DTO               `json:"eyeGaze,omitempty"`       // x: yawDeg, y: pitchDeg
	LightType         string                 `json:"lightType,omitempty"`
	Color             string                 `json:"color,omitempty"`
	Angle             string                 `json:"angle,omitempty"`
	FOV               string                 `json:"fov,omitempty"`
	Text              string                 `json:"text,omitempty"`
	Layer             int                    `json:"layer,omitempty"`
}

// SceneInteractionDTO represents a physical attachment or mount constraint between two scene entities.
type SceneInteractionDTO struct {
	ID          string   `json:"id,omitempty"`
	SourceID    string   `json:"sourceId"`
	SourcePart  string   `json:"sourcePart"`
	TargetID    string   `json:"targetId"`
	TargetPart  string   `json:"targetPart"`
	TargetSpot  string   `json:"targetSpot,omitempty"`
	LocalOffset *Vec3DTO `json:"localOffset,omitempty"`
	Kind        string   `json:"kind,omitempty"` // "mount" or "limb"
	ActionLabel string   `json:"actionLabel,omitempty"`
	Status      string   `json:"status,omitempty"`      // "ok", "elevated", or "stretched"
	Adaptation  string   `json:"adaptation,omitempty"`  // "source_adapted", "target_adapted", or "elevated"
	AdaptedPose string   `json:"adaptedPose,omitempty"` // e.g. "Kneeling (One Knee)", "Elevated"
}

type SceneDirectorDTO struct {
	SceneVersion    int                   `json:"sceneVersion,omitempty"`
	AspectRatio     string                `json:"aspectRatio"`
	CanvasWidth     float64               `json:"canvasWidth"`
	CanvasHeight    float64               `json:"canvasHeight"`
	Perspective     string                `json:"perspective,omitempty"`     // "front" or "side"
	StudioTheme     string                `json:"studioTheme,omitempty"`     // "light" or "dark"
	Translucent     bool                  `json:"translucent,omitempty"`
	Camera3D        *Camera3DDTO          `json:"camera3d,omitempty"`
	EnvironmentType string                `json:"environmentType,omitempty"` // "any", "indoor", "outdoor"
	Environment     string                `json:"environment,omitempty"`
	TimeOfDay       string                `json:"timeOfDay,omitempty"`
	Elements        []SceneElementDTO     `json:"elements"`
	Interactions    []SceneInteractionDTO `json:"interactions,omitempty"`
	DirectorNote    string                `json:"directorNote,omitempty"`
}

func clampCameraDistance(d float64) float64 {
	if d < 0 {
		return 0
	}
	if d > 100 {
		return 100
	}
	return d
}

func normalizeDepthPlane(plane string) string {
	key := strings.ToLower(strings.TrimSpace(plane))
	key = strings.ReplaceAll(key, "-", "_")
	key = strings.ReplaceAll(key, " ", "_")
	switch key {
	case "extreme_foreground", "close_up", "closeup", "extreme_close_up":
		return "extreme_foreground"
	case "foreground", "front", "near":
		return "foreground"
	case "midground", "middle", "mid":
		return "midground"
	case "background", "back", "far":
		return "background"
	case "far_background", "distant", "distant_background", "horizon":
		return "far_background"
	default:
		return ""
	}
}

func depthPlaneFromDistance(dist float64) string {
	d := clampCameraDistance(dist)
	switch {
	case d <= 15:
		return "extreme_foreground"
	case d <= 35:
		return "foreground"
	case d <= 65:
		return "midground"
	case d <= 85:
		return "background"
	default:
		return "far_background"
	}
}

func defaultDistanceForPlane(plane string) (float64, bool) {
	switch normalizeDepthPlane(plane) {
	case "extreme_foreground":
		return 8, true
	case "foreground":
		return 25, true
	case "midground":
		return 50, true
	case "background":
		return 75, true
	case "far_background":
		return 92, true
	default:
		return 50, false
	}
}

func depthPlaneDisplayLabel(plane string) string {
	switch normalizeDepthPlane(plane) {
	case "extreme_foreground":
		return "Extreme Foreground"
	case "foreground":
		return "Foreground"
	case "midground":
		return "Midground"
	case "background":
		return "Background"
	case "far_background":
		return "Far Background"
	default:
		return "Midground"
	}
}

func depthPlaneFramingPhrase(plane string) string {
	switch normalizeDepthPlane(plane) {
	case "extreme_foreground":
		return "extreme foreground / close-up near lens"
	case "foreground":
		return "foreground / close to camera"
	case "midground":
		return "midground / medium camera distance"
	case "background":
		return "background / distant from camera"
	case "far_background":
		return "far background / distant horizon"
	default:
		return "midground / medium camera distance"
	}
}

func isFeatureMarkerElement(el SceneElementDTO) bool {
	subLower := strings.ToLower(strings.TrimSpace(el.Subtype))
	return el.MarkerRole == "character_feature" || subLower == "marker" || (el.MarkerRole != "environment" && strings.TrimSpace(el.TargetBodyPart) != "")
}

func isGenericPropLabel(val, category string) bool {
	v := strings.ToLower(strings.TrimSpace(val))
	if v == "" {
		return true
	}
	if category != "" && strings.EqualFold(v, category) {
		return true
	}
	switch v {
	case "vehicle", "vehicle / mount", "architecture", "architecture / structure",
		"furniture", "furniture / seat", "nature", "nature / terrain",
		"object", "object / item", "prop", "prop object", "generic", "circle":
		return true
	}
	return false
}

func genericPropCategoryFallback(category string) string {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "vehicle":
		return "Vehicle / Mount"
	case "architecture":
		return "Architectural Structure"
	case "furniture":
		return "Furniture"
	case "nature":
		return "Natural Element"
	case "object":
		return "Prop Object"
	default:
		return "Prop object"
	}
}

func formatStatureDescription(stature string) string {
	s := strings.TrimSpace(stature)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "dwarf", "dwarf/gnome", "gnome":
		return "dwarf / gnome stature"
	case "child":
		return "child stature"
	case "short":
		return "short stature"
	case "average":
		return "average height"
	case "tall":
		return "tall stature"
	case "giant":
		return "giant towering stature"
	default:
		return s
	}
}

// normalizeSceneElement upgrades legacy character, quadruped, prop, and depth fields
// into the unified Scene Director schema while preserving custom user text.
func normalizeSceneElement(el SceneElementDTO) SceneElementDTO {
	el.Type = strings.ToLower(strings.TrimSpace(el.Type))
	subTrim := strings.TrimSpace(el.Subtype)
	subLower := strings.ToLower(subTrim)
	skelLower := strings.ToLower(strings.TrimSpace(el.SkeletonType))
	el.Gender = strings.TrimSpace(el.Gender)
	el.Stature = strings.TrimSpace(el.Stature)
	el.Species = strings.TrimSpace(el.Species)
	el.SpecificType = strings.TrimSpace(el.SpecificType)

	switch el.Type {
	case "character", "silhouette":
		switch subLower {
		case "male", "female":
			el.Subtype = "person"
			if el.Gender == "" {
				el.Gender = subLower
			}
			if skelLower == "" || skelLower == "humanoid" {
				el.SkeletonType = "biped"
			}
		case "child":
			el.Subtype = "person"
			if el.Stature == "" {
				el.Stature = "child"
			}
			if skelLower == "" || skelLower == "humanoid" {
				el.SkeletonType = "biped"
			}
		case "dog", "horse", "cat":
			el.Subtype = "quadruped"
			el.SkeletonType = "quadruped"
			if el.Species == "" {
				el.Species = subLower
			}
		case "quadruped":
			el.Subtype = "quadruped"
			el.SkeletonType = "quadruped"
		case "", "person", "human", "humanoid":
			if skelLower == "quadruped" {
				el.Subtype = "quadruped"
				el.SkeletonType = "quadruped"
			} else {
				el.Subtype = "person"
				if skelLower == "" || skelLower == "humanoid" {
					el.SkeletonType = "biped"
				}
			}
		default:
			if skelLower == "quadruped" {
				el.Subtype = "quadruped"
				el.SkeletonType = "quadruped"
				if el.Species == "" {
					el.Species = subTrim
				}
			} else if skelLower == "humanoid" {
				el.SkeletonType = "biped"
			}
		}

	case "prop":
		if isFeatureMarkerElement(el) {
			if subLower == "marker" || subLower == "" {
				el.Subtype = "marker"
			}
		} else {
			switch subLower {
			case "vehicle", "architecture", "furniture", "nature", "object":
				el.Subtype = subLower
			case "car", "truck", "motorcycle", "bicycle", "boat", "ship", "carriage", "stagecoach", "wagon", "spaceship":
				el.Subtype = "vehicle"
				if el.SpecificType == "" {
					el.SpecificType = subTrim
				}
			case "window", "door", "stairs", "ladder", "bridge", "archway", "wall", "pillar", "column", "portico", "building", "house", "gate":
				el.Subtype = "architecture"
				if el.SpecificType == "" {
					el.SpecificType = subTrim
				}
			case "sofa", "chair", "table", "bed", "desk", "bench", "stool", "couch", "throne", "bookshelf", "cabinet":
				el.Subtype = "furniture"
				if el.SpecificType == "" {
					el.SpecificType = subTrim
				}
			case "tree", "rock", "boulder", "bush", "flower", "plant", "pond", "river", "fire", "campfire", "cliff", "mountain", "grass":
				el.Subtype = "nature"
				if el.SpecificType == "" {
					el.SpecificType = subTrim
				}
			case "streetlight", "lamp", "lantern", "chest", "crate", "barrel", "pedestal", "portal", "statue", "sign":
				el.Subtype = "object"
				if el.SpecificType == "" {
					el.SpecificType = subTrim
				}
			case "", "circle", "generic":
				el.Subtype = "object"
			default:
				el.Subtype = "object"
				if el.SpecificType == "" {
					el.SpecificType = subTrim
				}
			}
		}
	}

	// Synchronize explicit cameraDistance and depthPlane when either is provided.
	normPlane := normalizeDepthPlane(el.DepthPlane)
	if el.CameraDistance != nil {
		clamped := clampCameraDistance(*el.CameraDistance)
		el.CameraDistance = &clamped
		if normPlane == "" {
			normPlane = depthPlaneFromDistance(clamped)
		}
		el.DepthPlane = normPlane
	} else if normPlane != "" {
		el.DepthPlane = normPlane
		d, _ := defaultDistanceForPlane(normPlane)
		el.CameraDistance = &d
	} else {
		el.DepthPlane = ""
	}

	return el
}

type resolvedElementDepth struct {
	planeKey         string
	planeLabel       string
	distance         float64
	hasExplicitDepth bool
}

func resolveElementDepth(el SceneElementDTO, yNorm float64) resolvedElementDepth {
	normPlane := normalizeDepthPlane(el.DepthPlane)
	if el.CameraDistance != nil {
		dist := clampCameraDistance(*el.CameraDistance)
		if normPlane == "" {
			normPlane = depthPlaneFromDistance(dist)
		}
		return resolvedElementDepth{
			planeKey:         normPlane,
			planeLabel:       depthPlaneDisplayLabel(normPlane),
			distance:         dist,
			hasExplicitDepth: true,
		}
	}
	if normPlane != "" {
		dist, _ := defaultDistanceForPlane(normPlane)
		return resolvedElementDepth{
			planeKey:         normPlane,
			planeLabel:       depthPlaneDisplayLabel(normPlane),
			distance:         dist,
			hasExplicitDepth: true,
		}
	}

	// Legacy fallback based on vertical placement (yNorm) and optical scale.
	planeKey := "midground"
	estDist := 50.0
	if yNorm > 0.65 || el.Scale > 1.25 {
		planeKey = "foreground"
		estDist = 25.0
		if el.Scale > 1.25 {
			estDist = clampCameraDistance(30.0 - (el.Scale-1.25)*30.0)
		}
	} else if yNorm < 0.35 || (el.Scale > 0 && el.Scale < 0.75) {
		planeKey = "background"
		estDist = 75.0
		if el.Scale > 0 && el.Scale < 0.75 {
			estDist = clampCameraDistance(70.0 + (0.75-el.Scale)*40.0)
		}
	} else {
		estDist = clampCameraDistance(50.0 + (0.5-yNorm)*25.0)
		if el.Scale > 0 && el.Scale != 1.0 {
			estDist = clampCameraDistance(estDist - (el.Scale-1.0)*25.0)
		}
	}
	return resolvedElementDepth{
		planeKey:         planeKey,
		planeLabel:       depthPlaneDisplayLabel(planeKey),
		distance:         estDist,
		hasExplicitDepth: false,
	}
}

func resolvePropDisplayName(el SceneElementDTO) string {
	specific := strings.TrimSpace(el.SpecificType)
	label := strings.TrimSpace(el.Label)
	propType := strings.TrimSpace(el.PropType)
	category := strings.TrimSpace(el.Subtype)

	if specific != "" {
		if label != "" && !strings.EqualFold(label, specific) && !isGenericPropLabel(label, category) {
			return fmt.Sprintf("%s (%s)", specific, label)
		}
		return specific
	}
	if label != "" && !isGenericPropLabel(label, category) {
		return label
	}
	if propType != "" && !isGenericPropLabel(propType, category) {
		return propType
	}
	if label != "" {
		return label
	}
	return genericPropCategoryFallback(category)
}

func resolveCharacterDisplayName(el SceneElementDTO) string {
	if name := strings.TrimSpace(el.Name); name != "" {
		return name
	}
	if label := strings.TrimSpace(el.Label); label != "" {
		return label
	}
	if el.Subtype == "quadruped" || el.SkeletonType == "quadruped" {
		if sp := strings.TrimSpace(el.Species); sp != "" {
			return sp
		}
		return "Quadruped Creature"
	}
	return "Person / Character"
}

func resolveElementNameForManifest(el SceneElementDTO) string {
	if el.Type == "prop" {
		return resolvePropDisplayName(el)
	}
	return resolveCharacterDisplayName(el)
}

func formatAttachmentPart(part string) string {
	switch strings.ToLower(strings.TrimSpace(part)) {
	case "l_hand":
		return "left hand"
	case "r_hand":
		return "right hand"
	case "l_foot":
		return "left foot"
	case "r_foot":
		return "right foot"
	case "l_knee":
		return "left knee"
	case "r_knee":
		return "right knee"
	case "":
		return "body"
	default:
		return strings.ReplaceAll(strings.TrimSpace(part), "_", " ")
	}
}

func formatLookAtPart(part string) string {
	switch strings.ToLower(strings.TrimSpace(part)) {
	case "", "head", "face":
		return "face/head"
	case "torso", "chest":
		return "torso"
	case "hips", "waist":
		return "hips"
	case "hands":
		return "hands"
	case "l_hand", "left_hand":
		return "left hand"
	case "r_hand", "right_hand":
		return "right hand"
	case "legs", "knees":
		return "legs"
	case "feet":
		return "feet"
	default:
		return strings.TrimSpace(part)
	}
}

func formatCamera3DSummary(cam *Camera3DDTO) string {
	if cam == nil {
		return "Cinematic standard framing, eye-level angle."
	}
	var parts []string
	angle := strings.TrimSpace(cam.AngleLabel)
	if angle == "" {
		angle = "eye-level"
	}
	if cam.ElevationDeg != 0 {
		parts = append(parts, fmt.Sprintf("%s angle (%.0f° elevation)", angle, cam.ElevationDeg))
	} else {
		parts = append(parts, fmt.Sprintf("%s angle", angle))
	}
	if cam.FocalLengthMm > 0 {
		lensDesc := "standard lens"
		switch {
		case cam.FocalLengthMm <= 28:
			lensDesc = "wide-angle lens"
		case cam.FocalLengthMm <= 40:
			lensDesc = "moderate wide lens"
		case cam.FocalLengthMm <= 65:
			lensDesc = "standard natural lens"
		case cam.FocalLengthMm <= 105:
			lensDesc = "portrait telephoto lens"
		default:
			lensDesc = "compressed telephoto lens"
		}
		parts = append(parts, fmt.Sprintf("%.0fmm %s", cam.FocalLengthMm, lensDesc))
	} else if cam.FOV > 0 {
		parts = append(parts, fmt.Sprintf("%.0f° FOV", cam.FOV))
	}
	if math.Abs(cam.RollDeg) >= 1.5 {
		tiltDir := "clockwise"
		if cam.RollDeg < 0 {
			tiltDir = "counter-clockwise"
		}
		parts = append(parts, fmt.Sprintf("Dutch tilt %.0f° %s", math.Abs(cam.RollDeg), tiltDir))
	}
	return strings.Join(parts, ", ") + "."
}

// CompileSceneDirectorManifest converts a structured 2D/3D scene JSON into a spatial composition manifest.
func (s *CatalogService) CompileSceneDirectorManifest(ctx context.Context, sceneJSON string) (string, error) {
	if strings.TrimSpace(sceneJSON) == "" || sceneJSON == "{}" {
		return "Standard composition, eye-level framing, empty canvas (no staged subjects or props).", nil
	}

	var scene SceneDirectorDTO
	if err := json.Unmarshal([]byte(sceneJSON), &scene); err != nil {
		return "Scene elements arranged in 2D space: " + sceneJSON, nil
	}

	width := scene.CanvasWidth
	if width <= 0 {
		width = 1000
	}
	height := scene.CanvasHeight
	if height <= 0 {
		height = 562
	}

	aspectRatio := scene.AspectRatio
	if aspectRatio == "" {
		aspectRatio = "16:9 widescreen"
	}

	// Normalize all elements once up front for consistent lookup, legacy support, and depth resolution.
	elements := make([]SceneElementDTO, len(scene.Elements))
	for i, raw := range scene.Elements {
		elements[i] = normalizeSceneElement(raw)
	}

	cameraSummary := "Cinematic standard framing, eye-level angle."
	if scene.Camera3D != nil {
		cameraSummary = formatCamera3DSummary(scene.Camera3D)
	}
	var subjectLines []string
	var propLines []string
	var lightLines []string
	var noteLines []string

	// 1. Index characters to resolve character feature markers (e.g. robotic arm, injured knee)
	type charRef struct {
		id   string
		name string
		x    float64
		y    float64
	}
	var chars []charRef
	for _, el := range elements {
		if el.Type == "character" || el.Type == "silhouette" {
			chars = append(chars, charRef{
				id:   el.ID,
				name: resolveCharacterDisplayName(el),
				x:    el.X,
				y:    el.Y,
			})
		}
	}

	charFeatures := make(map[string][]string)
	var featureLines []string
	for _, el := range elements {
		if !isFeatureMarkerElement(el) {
			continue
		}

		targetCharID := el.TargetCharacterID
		targetCharName := ""
		if targetCharID != "" {
			for _, c := range chars {
				if c.id == targetCharID {
					targetCharName = c.name
					break
				}
			}
		}
		if targetCharID == "" && len(chars) > 0 {
			bestDist := 1e12
			for _, c := range chars {
				dx := c.x - el.X
				dy := c.y - el.Y
				dist := dx*dx + dy*dy
				if dist < bestDist {
					bestDist = dist
					targetCharID = c.id
					targetCharName = c.name
				}
			}
		}
		if targetCharName == "" {
			targetCharName = "Subject"
		}

		bodyPart := strings.TrimSpace(el.TargetBodyPart)
		if bodyPart == "" {
			bodyPart = "Targeted Body Area"
		}

		desc := strings.TrimSpace(el.Description)
		if desc == "" {
			desc = strings.TrimSpace(el.Details)
		}
		if desc == "" {
			desc = strings.TrimSpace(el.Label)
		}
		if desc == "" {
			desc = "special feature detail"
		}

		featStr := fmt.Sprintf("[%s]: %s", bodyPart, desc)
		if targetCharID != "" {
			charFeatures[targetCharID] = append(charFeatures[targetCharID], featStr)
		}
		featureLines = append(featureLines, fmt.Sprintf("- [%s] -> %s (indicated by targeted body marker)", targetCharName, featStr))
	}

	type depthEntry struct {
		name             string
		planeLabel       string
		planeKey         string
		distance         float64
		hasExplicitDepth bool
		layer            int
		order            int
	}
	var depthEntries []depthEntry
	anyExplicitDepth := false

	for idx, el := range elements {
		xNorm := el.X / width
		hPos := "Center"
		if xNorm < 0.35 {
			hPos = "Left"
		} else if xNorm > 0.65 {
			hPos = "Right"
		}

		yNorm := el.Y / height
		depthInfo := resolveElementDepth(el, yNorm)
		if depthInfo.hasExplicitDepth {
			anyExplicitDepth = true
		}
		loc := fmt.Sprintf("%s-%s", depthInfo.planeLabel, hPos)

		switch el.Type {
		case "camera":
			ang := el.Angle
			if ang == "" {
				ang = "eye-level shot"
			}
			fov := el.FOV
			if fov == "" {
				fov = "standard cinematic field of view"
			}
			cameraSummary = fmt.Sprintf("%s angle, %s.", ang, fov)

		case "character", "silhouette":
			isQuad := el.Subtype == "quadruped" || el.SkeletonType == "quadruped"

			resolvedFacing := resolveCameraRelativeFacing3D(el, scene.Camera3D)
			facingDesc := "facing directly toward camera (front view, chest and face visible)"
			switch resolvedFacing {
			case "back":
				facingDesc = "facing away from camera / back directly to viewer (rear view)"
			case "left":
				facingDesc = "side profile facing viewer's left (chest pointing left, back toward right)"
			case "right":
				facingDesc = "side profile facing viewer's right (chest pointing right, back toward left)"
			case "three_quarter_left":
				facingDesc = "front three-quarter view angled toward viewer's left (front/chest mostly visible)"
			case "three_quarter_right":
				facingDesc = "front three-quarter view angled toward viewer's right (front/chest mostly visible)"
			case "back_three_quarter_left":
				facingDesc = "back three-quarter view angled away toward viewer's left (back/rear mostly visible)"
			case "back_three_quarter_right":
				facingDesc = "back three-quarter view angled away toward viewer's right (back/rear mostly visible)"
			}

			mirrorDesc := ""
			if el.FlipH {
				mirrorDesc = " (mirrored pose)"
			}

			poseDesc := ""
			if el.PoseName != "" {
				poseDesc = fmt.Sprintf(", in %s posture", el.PoseName)
			}

			charName := resolveCharacterDisplayName(el)

			scaleDesc := ""
			if depthInfo.hasExplicitDepth {
				distText := fmt.Sprintf("distance %.0f/100", depthInfo.distance)
				if el.Scale > 0 && el.Scale != 1.0 {
					scaleDesc = fmt.Sprintf(", camera distance: %s (%s, %.1fx optical scale)", depthPlaneFramingPhrase(depthInfo.planeKey), distText, el.Scale)
				} else {
					scaleDesc = fmt.Sprintf(", camera distance: %s (%s)", depthPlaneFramingPhrase(depthInfo.planeKey), distText)
				}
			} else {
				if el.Scale > 1.25 {
					scaleDesc = fmt.Sprintf(", camera distance: close foreground / close-up framing (%.1fx optical scale)", el.Scale)
				} else if el.Scale < 0.75 && el.Scale > 0 {
					scaleDesc = fmt.Sprintf(", camera distance: distant background framing (%.1fx optical scale)", el.Scale)
				} else if el.Scale > 0 && el.Scale != 1.0 {
					scaleDesc = fmt.Sprintf(", camera distance: midground framing (%.1fx optical scale)", el.Scale)
				}
			}

			var charTraits []string
			if isQuad {
				if el.Species != "" {
					charTraits = append(charTraits, "species/creature: "+el.Species+" (quadruped)")
				} else {
					charTraits = append(charTraits, "type: quadruped animal/creature")
				}
			} else {
				if el.Gender != "" {
					charTraits = append(charTraits, "figure/gender: "+el.Gender)
				}
			}

			if strings.TrimSpace(el.Age) != "" {
				charTraits = append(charTraits, "age: "+strings.TrimSpace(el.Age))
			}

			statureDesc := formatStatureDescription(el.Stature)
			physHeight := strings.TrimSpace(el.PhysicalHeight)
			if statureDesc != "" && physHeight != "" {
				if strings.Contains(strings.ToLower(physHeight), strings.ToLower(el.Stature)) {
					charTraits = append(charTraits, "physical height/stature: "+physHeight)
				} else {
					charTraits = append(charTraits, fmt.Sprintf("physical height/stature: %s (%s)", statureDesc, physHeight))
				}
			} else if statureDesc != "" {
				charTraits = append(charTraits, "physical height/stature: "+statureDesc)
			} else if physHeight != "" {
				charTraits = append(charTraits, "physical height/stature: "+physHeight)
			}

			if strings.TrimSpace(el.Physique) != "" {
				charTraits = append(charTraits, "body structure/build: "+strings.TrimSpace(el.Physique))
			}
			if strings.TrimSpace(el.Anatomy) != "" {
				charTraits = append(charTraits, "anatomy: "+strings.TrimSpace(el.Anatomy))
			}
			if strings.TrimSpace(el.Features) != "" && strings.TrimSpace(el.Features) != strings.TrimSpace(el.Anatomy) {
				charTraits = append(charTraits, "features: "+strings.TrimSpace(el.Features))
			}
			if strings.TrimSpace(el.Expression) != "" {
				charTraits = append(charTraits, "expression: "+strings.TrimSpace(el.Expression))
			}
			if strings.TrimSpace(el.Hair) != "" {
				charTraits = append(charTraits, "hair: "+strings.TrimSpace(el.Hair))
			}
			if strings.TrimSpace(el.Clothing) != "" {
				charTraits = append(charTraits, "clothing: "+strings.TrimSpace(el.Clothing))
			}
			if strings.TrimSpace(el.Details) != "" {
				charTraits = append(charTraits, "details: "+strings.TrimSpace(el.Details))
			}

			gazeTarget := strings.TrimSpace(el.LookingAtName)
			if gazeTarget == "" && el.LookingAtID != "" {
				if el.LookingAtID == "__camera__" {
					gazeTarget = "Camera"
				} else {
					for _, other := range elements {
						if other.ID == el.LookingAtID {
							if other.Type == "prop" {
								gazeTarget = resolvePropDisplayName(other)
							} else {
								gazeTarget = resolveCharacterDisplayName(other)
							}
							break
						}
					}
				}
			}
			if gazeTarget != "" {
				partLabel := formatLookAtPart(el.LookingAtPart)
				gazeClause := fmt.Sprintf("gaze: looking directly at [%s]", gazeTarget)
				if partLabel != "" && el.LookingAtID != "__camera__" {
					gazeClause = fmt.Sprintf("gaze: looking directly at [%s]'s %s", gazeTarget, partLabel)
				}
				if el.GazeMode == "eyes_only" {
					gazeClause += " (eyes shifted independently while head remains oriented separately)"
				}
				charTraits = append(charTraits, gazeClause)
			} else if el.EyeGaze != nil && (math.Abs(el.EyeGaze.X) >= 5 || math.Abs(el.EyeGaze.Y) >= 5) {
				var dirs []string
				if el.EyeGaze.X >= 5 {
					dirs = append(dirs, "left")
				} else if el.EyeGaze.X <= -5 {
					dirs = append(dirs, "right")
				}
				if el.EyeGaze.Y >= 5 {
					dirs = append(dirs, "down")
				} else if el.EyeGaze.Y <= -5 {
					dirs = append(dirs, "up")
				}
				charTraits = append(charTraits, fmt.Sprintf("gaze: eyes glancing %s (head independent)", strings.Join(dirs, " and ")))
			}
			if feats, ok := charFeatures[el.ID]; ok && len(feats) > 0 {
				for _, f := range feats {
					charTraits = append(charTraits, "targeted body feature "+f)
				}
			}
			traitsDesc := ""
			if len(charTraits) > 0 {
				traitsDesc = " [" + strings.Join(charTraits, ", ") + "]"
			}

			subjectLines = append(subjectLines, fmt.Sprintf("- [%s]%s positioned in %s: %s%s%s%s.",
				charName, traitsDesc, loc, facingDesc, poseDesc, mirrorDesc, scaleDesc))

			depthEntries = append(depthEntries, depthEntry{
				name:             charName,
				planeLabel:       depthInfo.planeLabel,
				planeKey:         depthInfo.planeKey,
				distance:         depthInfo.distance,
				hasExplicitDepth: depthInfo.hasExplicitDepth,
				layer:            el.Layer,
				order:            idx,
			})

		case "prop":
			if isFeatureMarkerElement(el) {
				// Handled as character feature marker, skip environment prop
				continue
			}
			propName := resolvePropDisplayName(el)
			desc := strings.TrimSpace(el.Description)
			details := strings.TrimSpace(el.Details)
			if desc != "" && details != "" && !strings.EqualFold(desc, details) {
				desc = desc + "; " + details
			} else if desc == "" {
				desc = details
			}
			propDisplay := propName
			if desc != "" && !strings.EqualFold(desc, propName) {
				propDisplay += fmt.Sprintf(" (%s)", desc)
			}

			propDepthSuffix := ""
			if depthInfo.hasExplicitDepth {
				distText := fmt.Sprintf("distance %.0f/100", depthInfo.distance)
				if el.Scale > 0 && el.Scale != 1.0 {
					propDepthSuffix = fmt.Sprintf(", camera distance: %s (%s, %.1fx optical scale)", depthPlaneFramingPhrase(depthInfo.planeKey), distText, el.Scale)
				} else {
					propDepthSuffix = fmt.Sprintf(", camera distance: %s (%s)", depthPlaneFramingPhrase(depthInfo.planeKey), distText)
				}
			} else if el.Scale > 1.25 {
				propDepthSuffix = fmt.Sprintf(", camera distance: close foreground framing (%.1fx optical scale)", el.Scale)
			} else if el.Scale > 0 && el.Scale < 0.75 {
				propDepthSuffix = fmt.Sprintf(", camera distance: distant background framing (%.1fx optical scale)", el.Scale)
			}

			propLines = append(propLines, fmt.Sprintf("- [%s] located in %s%s.", propDisplay, loc, propDepthSuffix))

			depthEntries = append(depthEntries, depthEntry{
				name:             propName,
				planeLabel:       depthInfo.planeLabel,
				planeKey:         depthInfo.planeKey,
				distance:         depthInfo.distance,
				hasExplicitDepth: depthInfo.hasExplicitDepth,
				layer:            el.Layer,
				order:            idx,
			})

		case "light":
			lType := el.LightType
			if lType == "" {
				lType = "Directional light"
			}
			colorDesc := ""
			if el.Color != "" {
				colorDesc = fmt.Sprintf(" (tint %s)", el.Color)
			}
			lightLines = append(lightLines, fmt.Sprintf("- %s positioned at %s shining into the scene at %0.0f°%s.",
				lType, loc, el.Rotation, colorDesc))

		case "note":
			if strings.TrimSpace(el.Text) != "" {
				noteLines = append(noteLines, fmt.Sprintf("- Directive note at %s: \"%s\"", loc, el.Text))
			}
		}
	}

	var sb strings.Builder
	sb.WriteString("[SPATIAL SCENE COMPOSITION MANIFEST]\n")
	sb.WriteString(fmt.Sprintf("Aspect Ratio: %s\n", aspectRatio))
	if scene.Perspective == "side" {
		sb.WriteString("Perspective: Lateral Side-View / Profile Scene Staging\n")
	}
	sb.WriteString(fmt.Sprintf("Framing & Camera Perspective: %s\n", cameraSummary))

	if strings.TrimSpace(scene.Environment) != "" || strings.TrimSpace(scene.TimeOfDay) != "" {
		envDesc := strings.TrimSpace(scene.Environment)
		if scene.EnvironmentType != "" && scene.EnvironmentType != "any" {
			envDesc = fmt.Sprintf("[%s] %s", strings.ToUpper(scene.EnvironmentType), envDesc)
		}
		if envDesc != "" {
			sb.WriteString(fmt.Sprintf("Setting & Environment: %s\n", envDesc))
		}
		if strings.TrimSpace(scene.TimeOfDay) != "" {
			sb.WriteString(fmt.Sprintf("Time of Day & Atmosphere: %s\n", strings.TrimSpace(scene.TimeOfDay)))
		}
	}

	if len(subjectLines) > 0 {
		sb.WriteString("Subjects & Characters:\n")
		sb.WriteString(strings.Join(subjectLines, "\n") + "\n")
	} else if len(elements) == 0 {
		sb.WriteString("Subjects & Characters:\n- Empty canvas (no staged characters, creatures, or props placed; focus on environment, framing, and director directives).\n")
	} else {
		sb.WriteString("Subjects & Characters:\n- No characters or creatures placed (prop and environment-focused composition).\n")
	}

	if relLines := buildCharacterRelativeRelations(elements, width); len(relLines) > 0 {
		sb.WriteString("Character Relative Orientations & Spatial Relationships:\n")
		sb.WriteString(strings.Join(relLines, "\n") + "\n")
	}

	if len(featureLines) > 0 {
		sb.WriteString("Character Targeted Features & Body Modifications:\n")
		sb.WriteString(strings.Join(featureLines, "\n") + "\n")
	}

	if len(scene.Interactions) > 0 {
		elNames := make(map[string]SceneElementDTO, len(elements))
		for _, el := range elements {
			elNames[el.ID] = el
		}
		var intLines []string
		for _, att := range scene.Interactions {
			src, okS := elNames[att.SourceID]
			dst, okD := elNames[att.TargetID]
			if !okS || !okD {
				continue
			}
			srcName := resolveElementNameForManifest(src)
			dstName := resolveElementNameForManifest(dst)
			dstPart := formatAttachmentPart(att.TargetPart)
			spotSuffix := ""
			if sp := strings.TrimSpace(att.TargetSpot); sp != "" && sp != "center" {
				if sp == "exact" {
					spotSuffix = " (pinned spot)"
				} else {
					spotSuffix = fmt.Sprintf(" (%s)", strings.ReplaceAll(sp, "_", " "))
				}
			}
			adaptSuffix := ""
			switch att.Adaptation {
			case "elevated":
				adaptSuffix = " (elevated in air to reach)"
			case "source_adapted", "target_adapted":
				if p := strings.TrimSpace(att.AdaptedPose); p != "" {
					if att.Adaptation == "target_adapted" {
						adaptSuffix = fmt.Sprintf(" (%s adapted to %s to reach)", dstName, p)
					} else {
						adaptSuffix = fmt.Sprintf(" (adapted to %s to reach)", p)
					}
				}
			}
			action := strings.TrimSpace(att.ActionLabel)
			if att.Kind == "mount" || att.SourcePart == "hips" || att.SourcePart == "torso" || att.SourcePart == "body" {
				if action == "" {
					if dst.Subtype == "quadruped" || dst.SkeletonType == "quadruped" {
						action = "riding/seated on"
					} else {
						action = "seated/mounted on"
					}
				}
				intLines = append(intLines, fmt.Sprintf("- [%s] %s [%s]'s %s%s%s.", srcName, action, dstName, dstPart, spotSuffix, adaptSuffix))
			} else {
				if action == "" {
					action = "touching/attached to"
				}
				srcPart := formatAttachmentPart(att.SourcePart)
				intLines = append(intLines, fmt.Sprintf("- [%s]'s %s %s [%s]'s %s%s%s.", srcName, srcPart, action, dstName, dstPart, spotSuffix, adaptSuffix))
			}
		}
		if len(intLines) > 0 {
			sb.WriteString("Entity Interactions & Physical Attachments:\n")
			sb.WriteString(strings.Join(intLines, "\n") + "\n")
		}
	}

	if len(propLines) > 0 {
		sb.WriteString("Environment, Props & Staging Elements:\n")
		sb.WriteString(strings.Join(propLines, "\n") + "\n")
	}

	if len(depthEntries) >= 2 || (len(depthEntries) == 1 && anyExplicitDepth) {
		sort.SliceStable(depthEntries, func(i, j int) bool {
			if math.Abs(depthEntries[i].distance-depthEntries[j].distance) > 0.5 {
				return depthEntries[i].distance < depthEntries[j].distance
			}
			if depthEntries[i].layer != depthEntries[j].layer {
				return depthEntries[i].layer > depthEntries[j].layer
			}
			return depthEntries[i].order < depthEntries[j].order
		})

		sb.WriteString("Depth & Camera Distance Staging (closest to farthest from camera):\n")
		if len(depthEntries) == 1 {
			e := depthEntries[0]
			sb.WriteString(fmt.Sprintf("- Primary depth placement: [%s] in %s (distance %.0f/100, %s).\n",
				e.name, e.planeLabel, e.distance, depthPlaneFramingPhrase(e.planeKey)))
		} else {
			var chain strings.Builder
			for i, e := range depthEntries {
				if i > 0 {
					prev := depthEntries[i-1]
					if math.Abs(e.distance-prev.distance) <= 5 && e.planeKey == prev.planeKey {
						chain.WriteString(" alongside ")
					} else {
						chain.WriteString(" in front of ")
					}
				}
				if e.hasExplicitDepth {
					chain.WriteString(fmt.Sprintf("[%s] (%s, dist %.0f/100)", e.name, e.planeLabel, e.distance))
				} else {
					chain.WriteString(fmt.Sprintf("[%s] (%s)", e.name, e.planeLabel))
				}
			}
			sb.WriteString(fmt.Sprintf("- Foreground-to-background order: %s.\n", chain.String()))

			spread := depthEntries[len(depthEntries)-1].distance - depthEntries[0].distance
			if spread >= 25 {
				sb.WriteString("- Spatial depth & occlusion cues: Closer foreground elements appear proportionally larger, sharper, and naturally overlap farther background elements behind them with clear photographic depth separation.\n")
			}
		}
	}

	if len(lightLines) > 0 {
		sb.WriteString("Lighting & Illumination Vectors:\n")
		sb.WriteString(strings.Join(lightLines, "\n") + "\n")
	} else {
		sb.WriteString("Lighting: Balanced studio/natural cinematic illumination.\n")
	}

	if len(noteLines) > 0 {
		sb.WriteString("Director Canvas Directives & Annotations:\n")
		sb.WriteString(strings.Join(noteLines, "\n") + "\n")
	}

	if strings.TrimSpace(scene.DirectorNote) != "" {
		sb.WriteString("Director Scene Instructions & Cinematography Guidance:\n")
		sb.WriteString(strings.TrimSpace(scene.DirectorNote) + "\n")
	}

	return sb.String(), nil
}

const sceneStagingReferenceSystemDirective = `CRITICAL VISUAL REFERENCE RULES (SCENE STAGING):
- The attached image is ONLY a spatial blocking and staging reference diagram (like a 3D posing mannequin or storyboard mockup). It is NOT the final art style, color palette, or character appearance.
- Colored mannequins (blue, red, pink, rose, purple, green, grey, pastel, etc.), smooth plastic/clay/blocky bodies, simple geometric prop placeholders, floating name/expression bubbles, and the blank studio floor/background are STRICTLY schematic color-coding used to distinguish subjects and spatial layout.
- NEVER describe subjects as mannequins, dolls, 3D models, statues, or blue/red/pink/green/colored figures, and NEVER transfer placeholder mannequin colors onto skin, hair, clothing, fur, or props unless the Spatial Layout Manifest or Style Directives explicitly request those colors.
- USE the reference image ONLY to read spatial geometry and composition: exact body poses, limb angles, hand/contact interactions, head orientation and eye gaze direction, relative distances, depth planes (foreground/midground/background), relative character heights/scale, prop placement, camera angle, framing, perspective, and light direction.
- ALWAYS trust the manifest's explicit front/back orientation labels (front view vs rear view / back three-quarter view) and the "Character Relative Orientations & Spatial Relationships" section (face-to-face, back-to-back, facing another character's back, side-by-side) rather than guessing which side of a mannequin is front vs back.
- TAKE ALL visual identity, realism/art style, skin tone, anatomy, hair, clothing, expressions, materials, environment, and atmosphere from the Spatial Layout Manifest and Style Directives — rendering every subject as a real/intended living character and every placeholder prop as the described real object inside the described setting.`

const sceneCaptionFallbackSystemPrompt = "You are an expert prompt writer. The attached image is ONLY a spatial blocking reference with color-coded 3D/2D mannequins (blue, red, green, etc.) and placeholder props — NEVER mention mannequins, dolls, 3D renders, floating text bubbles, studio floors, or placeholder blue/red/green colors. Use the image strictly for poses, relative positions, distances, gaze, and camera angle, and combine them with the provided Spatial Layout Manifest to write one cohesive, production-ready diffusion prompt describing real characters, clothing, objects, lighting, and setting. Output only the final prompt without preamble."

// resolveCameraRelativeFacing3D returns the element's explicit facing, or computes an
// 8-way camera-relative facing from 3D world position/yaw and camera placement.
func resolveCameraRelativeFacing3D(el SceneElementDTO, cam *Camera3DDTO) string {
	if strings.TrimSpace(el.Facing) != "" {
		return strings.TrimSpace(el.Facing)
	}
	if cam == nil || el.Pos3D == nil || el.Rot3D == nil {
		return "front"
	}

	fwdX := math.Sin(el.Rot3D.Y)
	fwdZ := math.Cos(el.Rot3D.Y)

	toCamX := cam.Position.X - el.Pos3D.X
	toCamZ := cam.Position.Z - el.Pos3D.Z
	toCamLen := math.Hypot(toCamX, toCamZ)
	if toCamLen < 1e-6 {
		return "front"
	}
	toCamX /= toCamLen
	toCamZ /= toCamLen

	dot := fwdX*toCamX + fwdZ*toCamZ
	if dot > 1 {
		dot = 1
	} else if dot < -1 {
		dot = -1
	}

	// Camera forward on XZ plane: from camera position toward camera target.
	camFwdX := cam.Target.X - cam.Position.X
	camFwdZ := cam.Target.Z - cam.Position.Z
	camFwdLen := math.Hypot(camFwdX, camFwdZ)
	if camFwdLen < 1e-6 {
		camFwdX, camFwdZ = 0, -1
	} else {
		camFwdX /= camFwdLen
		camFwdZ /= camFwdLen
	}
	// Camera right vector = camFwd x worldUp(0,1,0) = (-camFwdZ, 0, camFwdX).
	camRightX := -camFwdZ
	camRightZ := camFwdX
	sideDot := fwdX*camRightX + fwdZ*camRightZ

	if dot >= 0.80 {
		return "front"
	}
	if dot <= -0.75 {
		return "back"
	}
	if math.Abs(dot) <= 0.35 {
		if sideDot >= 0 {
			return "right"
		}
		return "left"
	}
	if dot < -0.35 {
		if sideDot >= 0 {
			return "back_three_quarter_right"
		}
		return "back_three_quarter_left"
	}
	if sideDot >= 0 {
		return "three_quarter_right"
	}
	return "three_quarter_left"
}

// buildCharacterRelativeRelations derives explicit pairwise facing and proximity
// statements between staged 3D characters so models do not confuse front vs back.
func buildCharacterRelativeRelations(elements []SceneElementDTO, canvasWidth float64) []string {
	type char3D struct {
		el   SceneElementDTO
		name string
	}
	var chars []char3D
	for _, el := range elements {
		if (el.Type == "character" || el.Type == "silhouette") && el.Pos3D != nil && el.Rot3D != nil {
			chars = append(chars, char3D{
				el:   el,
				name: resolveCharacterDisplayName(el),
			})
		}
	}
	if len(chars) < 2 {
		return nil
	}

	type pair struct{ i, j int }
	var pairs []pair
	if len(chars) <= 6 {
		for i := 0; i < len(chars); i++ {
			for j := i + 1; j < len(chars); j++ {
				pairs = append(pairs, pair{i, j})
			}
		}
	} else {
		seen := make(map[[2]int]bool)
		type neighbor struct {
			j int
			d float64
		}
		for i := 0; i < len(chars); i++ {
			var neighbors []neighbor
			for j := 0; j < len(chars); j++ {
				if i == j {
					continue
				}
				dx := chars[j].el.Pos3D.X - chars[i].el.Pos3D.X
				dz := chars[j].el.Pos3D.Z - chars[i].el.Pos3D.Z
				neighbors = append(neighbors, neighbor{j: j, d: math.Hypot(dx, dz)})
			}
			sort.Slice(neighbors, func(a, b int) bool { return neighbors[a].d < neighbors[b].d })
			limit := 2
			if len(neighbors) < limit {
				limit = len(neighbors)
			}
			for _, n := range neighbors[:limit] {
				lo, hi := i, n.j
				if lo > hi {
					lo, hi = hi, lo
				}
				key := [2]int{lo, hi}
				if !seen[key] {
					seen[key] = true
					pairs = append(pairs, pair{lo, hi})
				}
			}
		}
	}

	lines := make([]string, 0, len(pairs))
	for _, p := range pairs {
		a := chars[p.i]
		b := chars[p.j]
		fwdAX, fwdAZ := math.Sin(a.el.Rot3D.Y), math.Cos(a.el.Rot3D.Y)
		fwdBX, fwdBZ := math.Sin(b.el.Rot3D.Y), math.Cos(b.el.Rot3D.Y)
		headingDot := fwdAX*fwdBX + fwdAZ*fwdBZ

		dx := b.el.Pos3D.X - a.el.Pos3D.X
		dz := b.el.Pos3D.Z - a.el.Pos3D.Z
		dist := math.Hypot(dx, dz)

		var relation string
		var distClause string
		if dist < 0.05 {
			if headingDot >= 0.65 {
				relation = fmt.Sprintf("[%s] and [%s] are facing the same direction", a.name, b.name)
			} else if headingDot <= -0.65 {
				relation = fmt.Sprintf("[%s] and [%s] are facing opposite directions", a.name, b.name)
			} else {
				relation = fmt.Sprintf("[%s] and [%s] are angled differently", a.name, b.name)
			}
			distClause = "same position / overlapping"
		} else {
			dirX, dirZ := dx/dist, dz/dist
			dotA := fwdAX*dirX + fwdAZ*dirZ
			dotB := fwdBX*(-dirX) + fwdBZ*(-dirZ)

			switch {
			case dotA >= 0.65 && dotB >= 0.65:
				relation = fmt.Sprintf("[%s] and [%s] are facing each other (face-to-face)", a.name, b.name)
			case dotA <= -0.65 && dotB <= -0.65:
				relation = fmt.Sprintf("[%s] and [%s] are back-to-back (facing away from each other)", a.name, b.name)
			case dotA >= 0.65 && dotB <= -0.65:
				relation = fmt.Sprintf("[%s] is facing [%s]'s back ([%s] has their back turned away from [%s])", a.name, b.name, b.name, a.name)
			case dotB >= 0.65 && dotA <= -0.65:
				relation = fmt.Sprintf("[%s] is facing [%s]'s back ([%s] has their back turned away from [%s])", b.name, a.name, a.name, b.name)
			case dotA >= 0.65:
				relation = fmt.Sprintf("[%s] is facing [%s]'s side ([%s] is turned sideways relative to [%s])", a.name, b.name, b.name, a.name)
			case dotB >= 0.65:
				relation = fmt.Sprintf("[%s] is facing [%s]'s side ([%s] is turned sideways relative to [%s])", b.name, a.name, a.name, b.name)
			case dotA <= -0.65:
				relation = fmt.Sprintf("[%s] has their back turned to [%s], while [%s] is turned sideways relative to [%s]", a.name, b.name, b.name, a.name)
			case dotB <= -0.65:
				relation = fmt.Sprintf("[%s] has their back turned to [%s], while [%s] is turned sideways relative to [%s]", b.name, a.name, a.name, b.name)
			case headingDot >= 0.65:
				relation = fmt.Sprintf("[%s] and [%s] are side-by-side facing the same direction", a.name, b.name)
			case headingDot <= -0.65:
				relation = fmt.Sprintf("[%s] and [%s] are side-by-side facing opposite directions", a.name, b.name)
			default:
				relation = fmt.Sprintf("[%s] and [%s] are positioned side-by-side angled differently", a.name, b.name)
			}

			proximity := "separated"
			if dist <= 1.1 {
				proximity = "close proximity"
			} else if dist <= 2.4 {
				proximity = "conversational distance"
			}
			distClause = fmt.Sprintf("%.1fm apart (%s)", dist, proximity)
		}

		orderClause := ""
		if canvasWidth > 0 && math.Abs(a.el.X-b.el.X) >= canvasWidth*0.06 {
			leftName, rightName := a.name, b.name
			if a.el.X > b.el.X {
				leftName, rightName = b.name, a.name
			}
			orderClause = fmt.Sprintf("; [%s] on viewer's left, [%s] on viewer's right", leftName, rightName)
		}

		lines = append(lines, fmt.Sprintf("- %s; %s%s.", relation, distClause, orderClause))
	}
	return lines
}

// SynthesizeScenePrompt compiles the scene JSON into a spatial manifest and calls ImageToPrompt if a canvas screenshot (file path or in-memory data URL) is provided,
// falling back to TextToPrompt.
func (s *CatalogService) SynthesizeScenePrompt(ctx context.Context, sceneJSON, targetProfileSlug, userHint string, loraIDs []int64, knowledgeIDs []int64, override domain.PromptExecutionOverride, canvasImage string) (manifest string, prompt string, durationSec float64, err error) {
	startTime := time.Now()
	compiledManifest, err := s.CompileSceneDirectorManifest(ctx, sceneJSON)
	if err != nil {
		return "", "", 0, err
	}

	inputConcept := compiledManifest
	if strings.TrimSpace(userHint) != "" {
		inputConcept = fmt.Sprintf("%s\n\nStyle & Atmosphere Directives:\n%s", compiledManifest, strings.TrimSpace(userHint))
	}

	cfg, err := s.repo.GetSettings(ctx)
	if err != nil {
		return compiledManifest, "", 0, err
	}
	if targetProfileSlug == "" {
		targetProfileSlug = cfg.DefaultTargetGenerator
	}

	var sysPrompt string
	if prof, err := s.repo.GetPromptProfileBySlug(ctx, targetProfileSlug); err == nil && prof != nil {
		sysPrompt = prof.SystemPrompt
	}

	var promptBlocks []string
	promptBlocks = append(promptBlocks, inputConcept)
	if loraDoc := s.buildLoRAContextBlock(ctx, targetProfileSlug, loraIDs); loraDoc != "" {
		promptBlocks = append(promptBlocks, loraDoc+"\nIncorporate the selected LoRA trigger words, stylistic guidance, and syntax tag into the final prompt.")
	}
	if knowledgeDoc := s.buildKnowledgeContextBlock(ctx, knowledgeIDs); knowledgeDoc != "" {
		promptBlocks = append(promptBlocks, knowledgeDoc)
	}
	fullUserPrompt := strings.Join(promptBlocks, "\n\n")

	// If a canvas screenshot is provided, attempt multimodal vision synthesis when the selected Completion model supports vision
	if strings.TrimSpace(canvasImage) != "" && s.ollama != nil {
		route := s.ResolveRoleRoute(cfg, domain.AIRoleCompletion, override)
		canUseVision := true
		if modInfo, ok := s.lookupCachedModel(route.ProviderID, route.Model); ok && !modInfo.HasVision {
			canUseVision = false
		}
		if canUseVision {
			visualHintDesc := "a 2D scene staging layout with positioned subjects, poses, lighting, camera framing and environment elements"
			var parsedScene SceneDirectorDTO
			if json.Unmarshal([]byte(sceneJSON), &parsedScene) == nil && parsedScene.SceneVersion >= 2 {
				visualHintDesc = "a 3D mannequin scene staging render with positioned stylized figures, gaze orientation, 3D camera perspective, lighting, shadows, and props"
			}
			visionSysPrompt := sceneStagingReferenceSystemDirective
			if strings.TrimSpace(sysPrompt) != "" {
				visionSysPrompt = strings.TrimSpace(sysPrompt) + "\n\n" + sceneStagingReferenceSystemDirective
			}
			visualHint := fmt.Sprintf("REFERENCE IMAGE ONLY: This image is a visual canvas capture of %s used strictly as a spatial blocking reference (NOT final colors, materials, or art style).\nExtract ONLY poses, limb positions, distances, relative placement, depth, gaze direction, framing, and camera angle from the image. Ignore mannequin colors (blue/red/pink/green/etc.), floating label bubbles, and the blank studio background.\n\nSpatial Layout Manifest (authoritative source for character appearance, clothing, props, setting, and style):\n%s\n\nSynthesize one cohesive, production-ready diffusion prompt combining the spatial composition and poses from the reference image with the real characters, outfits, objects, environment, lighting, and style defined in the manifest.", visualHintDesc, fullUserPrompt)
			generated, vErr := s.ollama.ImageToPrompt(ctx, route.ProviderType, route.BaseURL, route.APIKey, route.Model, visionSysPrompt, canvasImage, visualHint, route.ThinkLevel)
			if vErr == nil && strings.TrimSpace(generated) != "" && !looksLikeManifestEcho(generated, inputConcept) {
				durationSec = time.Since(startTime).Seconds()
				modelLabel := fmt.Sprintf("%s (canvas vision)", route.Model)
				if route.ThinkLevel != "" {
					modelLabel = fmt.Sprintf("%s (canvas vision, think:%s)", route.Model, route.ThinkLevel)
				}
				_, _ = s.repo.SaveGeneratedPrompt(ctx, &domain.GeneratedPrompt{
					TargetProfileSlug: targetProfileSlug,
					SceneDirection:    strings.TrimSpace(inputConcept),
					OutputPrompt:      generated,
					Provider:          route.ProviderType,
					ModelName:         modelLabel,
					DurationSec:       durationSec,
				})
				return compiledManifest, generated, durationSec, nil
			}
			if vErr == nil {
				// Caption-style fine-tunes answer a manifest with an echo or a
				// boilerplate line. Ask them plainly to caption using the image as a reference only.
				fallbackUserPrompt := fmt.Sprintf("Write the final diffusion prompt using the attached image strictly as a pose, distance, and camera-angle reference (ignore mannequin colors and studio backdrop) combined with this scene manifest:\n\n%s", fullUserPrompt)
				captioned, cErr := s.ollama.AnalyzeImage(ctx, route.ProviderType, route.BaseURL, route.APIKey, route.Model, sceneCaptionFallbackSystemPrompt, canvasImage, fallbackUserPrompt, route.ThinkLevel)
				if cErr == nil && strings.TrimSpace(captioned) != "" {
					durationSec = time.Since(startTime).Seconds()
					modelLabel := fmt.Sprintf("%s (canvas caption)", route.Model)
					if route.ThinkLevel != "" {
						modelLabel = fmt.Sprintf("%s (canvas caption, think:%s)", route.Model, route.ThinkLevel)
					}
					_, _ = s.repo.SaveGeneratedPrompt(ctx, &domain.GeneratedPrompt{
						TargetProfileSlug: targetProfileSlug,
						SceneDirection:    strings.TrimSpace(inputConcept),
						OutputPrompt:      captioned,
						Provider:          route.ProviderType,
						ModelName:         modelLabel,
						DurationSec:       durationSec,
					})
					return compiledManifest, captioned, durationSec, nil
				}
				log.Printf("[SCENE] Canvas caption fallback failed (%v)", cErr)
			}
			log.Printf("[SCENE] Vision prompt synthesis with canvas screenshot failed (%v), falling back to TextToPrompt", vErr)
		}
	}

	generatedPrompt, durationSec, err := s.RunText2Prompt(ctx, fullUserPrompt, targetProfileSlug, nil, nil, override)
	if err != nil {
		return compiledManifest, "", 0, err
	}

	return compiledManifest, generatedPrompt, durationSec, nil
}

// looksLikeManifestEcho reports whether a model merely repeated part of the
// spatial manifest instead of generating a prompt.
func looksLikeManifestEcho(output, manifest string) bool {
	out := normalizeEchoText(output)
	if out == "" {
		return true
	}
	man := normalizeEchoText(manifest)
	if man != "" && (strings.Contains(man, out) || strings.Contains(out, man)) {
		return true
	}
	for _, line := range strings.Split(manifest, "\n") {
		l := normalizeEchoText(strings.TrimLeft(line, "-•* \t"))
		if len(l) >= 24 && strings.Contains(out, l) {
			return true
		}
	}
	return false
}

func normalizeEchoText(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// ImageToSceneSystemPrompt provides instructions for multimodal models to deconstruct an image into 3D SceneDirector JSON (sceneVersion 2).
const ImageToSceneSystemPrompt = `You are an expert 3D visual scene director and spatial composition analyst.
Your task is to analyze the provided image/photo and reconstruct it into a 3D SceneDirector staging JSON matching sceneVersion 2.

=== 1. 3D WORLD COORDINATE SYSTEM (right-handed, Y-up, meters) ===
- Floor plane is y = 0. Stage center is (0, 0, 0).
- +X = viewer's right (typical stage range: -4.0 to +4.0).
- +Y = up (0 = standing on floor, > 0 = airborne or elevated lights).
- +Z = toward the default front camera (-5.0 = far background, 0 = midground, +2.5 = close foreground).
- rot3d.y is in RADIANS (character's local front faces +Z when rot3d.y = 0):
  * 0.00  = facing directly toward front camera (+Z)
  * 1.57  = profile facing viewer's right (+X)
  * -1.57 = profile facing viewer's left (-X)
  * 3.14  = facing away from camera / back to viewer (-Z)
  * 0.78  = front three-quarter right
  * -0.78 = front three-quarter left
  * 2.36  = back three-quarter right
  * -2.36 = back three-quarter left
- Multi-character orientation examples:
  * Face-to-face: A at x=-0.8, rot3d.y=1.57; B at x=0.8, rot3d.y=-1.57.
  * Back-to-back: A at x=-0.4, rot3d.y=-1.57; B at x=0.4, rot3d.y=1.57.
  * A facing B's back: A at x=-0.9, rot3d.y=1.57; B at x=0.9, rot3d.y=1.57.
  * Side-by-side facing camera: A at x=-0.6, rot3d.y=0; B at x=0.6, rot3d.y=0.

=== 2. ASPECT RATIO, CANVAS & CAMERA (camera3d) ===
- aspectRatio: "16:9", "4:3", "1:1", "9:16", "3:4", or "21:9" matching image orientation.
- canvasWidth / canvasHeight: 1280x720 (16:9), 1024x768 (4:3), 900x900 (1:1), 720x1280 (9:16), 768x1024 (3:4), 1440x617 (21:9).
- camera3d:
  * position: {"x": float, "y": float, "z": float}
  * target:   {"x": float, "y": float, "z": float}
  * focalLengthMm: integer (24 wide, 35 standard, 50 natural, 85 portrait, 135 telephoto)
  * rollDeg: Dutch tilt degrees (-25 to +25, 0 = level)
  * angleLabel: "Eye-Level", "Low Angle", "High Angle", "Bird's-Eye Overhead", or "Worm's-Eye Extreme Low"
  Example camera setups:
  * Eye-Level standard: position (0, 1.45, 4.4), target (0, 0.92, 0), focalLengthMm 35
  * Low Angle hero:     position (0.6, 0.35, 3.8), target (0, 1.15, 0), focalLengthMm 28
  * High Angle:         position (1.6, 3.2, 3.4), target (0, 0.75, 0), focalLengthMm 35
  * Close-Up portrait:  position (0, 1.45, 2.2), target (0, 1.35, 0), focalLengthMm 85

=== 3. ENVIRONMENT ===
- environmentType: "indoor" or "outdoor"
- environment: vivid description of the background and surroundings (e.g., "cyberpunk alley with neon signage", "sunlit modern living room")
- timeOfDay: "day", "night", "golden hour", "dusk", "foggy morning", etc.
- perspective: "front" (default) or "side"

=== 4. CHARACTERS (BIPEDS & QUADRUPEDS) ===
Assign every element a short unique "id" (e.g. "char_1", "char_2", "horse_1", "prop_1") so gaze and interactions can reference them.

For every visible person or humanoid figure:
- id: unique string
- type: "character"
- subtype: "person"
- skeletonType: "biped"
- gender: "male", "female", or "androgynous"
- ageGroup: "kids", "young", "adult", or "senior"
- stature: "dwarf", "child", "short", "average", "tall", or "giant"
- physicalHeight: e.g. "175 cm"
- name: concise label (e.g. "Protagonist", "Woman in trenchcoat")
- pos3d: {"x": meters, "y": meters, "z": meters} (y=0 on floor, >0 if airborne/jumping/hanging)
- rot3d: {"x": 0, "y": radians, "z": 0}
- scale3d: {"x": 1, "y": 1, "z": 1}
- facing: one of "front", "back", "left", "right", "three_quarter_left", "three_quarter_right", "back_three_quarter_left", "back_three_quarter_right"
- depthPlane: one of "extreme_foreground", "foreground", "midground", "background", "far_background"
- cameraDistance: integer 0 to 100 (0 = extreme close-up, 25 = foreground, 50 = midground, 75 = background, 100 = far horizon)
- x, y: approximate 2D projection center within canvas bounds
- lookingAtId: "__camera__" if looking at viewer, another element's "id", or omit
- lookingAtPart: "head", "torso", "hips", "hands", "l_hand", "r_hand", "legs", or "feet"
- gazeMode: "eyes_only" or "head_and_eyes"
- poseName: CHOOSE THE EXACT CLOSEST MATCH from these 3D biped poses:
  * Standing: "Standing Idle", "Arms Crossed", "Hands on Hips", "Victory (Chest Out)", "Model Runway", "Leaning Forward"
  * Kneeling: "Kneeling (Both Knees)", "Kneeling (One Knee)", "Crawling / All Fours", "Kneeling on Heels"
  * Sitting:  "Sitting Relaxed", "Sitting Cross-Legged (Lotus)", "Sitting Legs Forward", "Sitting: Horseback Riding", "Sitting: Hugging Knees"
  * Lying:    "Lying Down", "Defeated (Collapsed)", "Lying on Side (Reclined)", "Lying Prone (Stomach)"
  * Sports:   "Boxing Guard (Defense)", "High Kick (Martial Arts)", "Warrior II (Yoga Pose)", "Deep Squat (Gym)", "Soccer Kick"
  * Couple:   "Holding Hand (Left)", "Holding Hand (Right)", "Pointing Forward", "Hands Up (Surrender / Cheer)", "Hands on Face (Shock)", "Standing Embrace (Hug)", "Handshake (Greeting)", "Waving Hello"
  * Aerial:   "Hanging / Suspended", "Superhero Flight", "Mid-Air Jump / Leap", "Floating / Levitating"
  * Action:   "Walking / Striding", "Running / Sprint", "Crouching Action", "Reaching Dynamic", "Hero Landing", "Combat Stance"
- clothing, expression, hair, anatomy, physique, details: concise descriptions

For every visible four-legged animal or quadruped creature:
- id: unique string
- type: "character"
- subtype: "quadruped"
- skeletonType: "quadruped"
- species: free text (e.g. "dog", "horse", "cat", "wolf", "bear", "stag", "dragon")
- physicalHeight: e.g. "75 cm" (dog), "165 cm" (horse)
- name: concise label
- pos3d, rot3d (radians), scale3d, facing, depthPlane, cameraDistance, x, y, details
- poseName: CHOOSE THE EXACT CLOSEST MATCH from:
  "Quadruped: Standing Alert", "Quadruped: Trotting / Walking", "Quadruped: Galloping / Running", "Quadruped: Sitting", "Quadruped: Lying Down / Resting", "Quadruped: Stalking / Pouncing"

=== 5. PROPS & OBJECTS ===
- id: unique string
- type: "prop"
- subtype: ONE of "vehicle", "architecture", "furniture", "nature", "object", "marker"
  ("marker" is ONLY for targeted anatomical body-feature markers attached to a character, with markerRole: "character_feature", targetCharacterId, targetBodyPart)
- specificType: concrete object identity (e.g. "vintage leather sofa", "stone castle portico", "horse-drawn stagecoach", "ancient oak tree")
- label: short display name
- description: material, color, and styling details
- pos3d, rot3d (radians), scale3d, depthPlane, cameraDistance, x, y

=== 6. PHYSICAL INTERACTIONS (OPTIONAL) ===
When characters physically touch, hold hands, hug, sit on furniture, or ride an animal/vehicle, include entries in "interactions":
- sourceId: element id of the acting character
- sourcePart: "r_hand", "l_hand", "r_foot", "l_foot", "hips", or "torso"
- targetId: element id of the target character/prop
- targetPart: "head", "torso", "hips", "l_hand", "r_hand", "back", "body", or "surface"
- targetSpot: "top", "front", "back", "saddle", "center", etc.
- kind: "mount" (for hips/torso/body) or "limb" (for hands/feet)
- actionLabel: short verb (e.g. "holding hand", "riding", "resting hand on")

=== 7. LIGHTING & DIRECTOR NOTE ===
- Lights: type "light", lightType ("Key Light", "Rim Light", "Ambient Light", "Neon Glow"), pos3d (e.g. {"x": 2.2, "y": 3.1, "z": 2.4}), color (hex), x, y, rotation (degrees).
- directorNote: concise cinematography guidance (framing, focal depth, lens, atmosphere).

=== OUTPUT FORMAT ===
Return ONLY a valid, parseable JSON object (no markdown fences, no commentary):
{
  "sceneVersion": 2,
  "aspectRatio": "16:9",
  "canvasWidth": 1280,
  "canvasHeight": 720,
  "perspective": "front",
  "camera3d": {
    "position": {"x": 0, "y": 1.45, "z": 4.4},
    "target": {"x": 0, "y": 0.92, "z": 0},
    "focalLengthMm": 35,
    "rollDeg": 0,
    "angleLabel": "Eye-Level"
  },
  "environmentType": "indoor",
  "environment": "...",
  "timeOfDay": "golden hour",
  "directorNote": "...",
  "elements": [],
  "interactions": []
}`

// cleanJSONResponse strips markdown fences and extracts the outermost JSON block.
func cleanJSONResponse(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") {
		lines := strings.Split(raw, "\n")
		if len(lines) >= 2 && strings.HasPrefix(lines[0], "```") {
			lines = lines[1:]
		}
		if len(lines) >= 1 && strings.HasPrefix(lines[len(lines)-1], "```") {
			lines = lines[:len(lines)-1]
		}
		raw = strings.TrimSpace(strings.Join(lines, "\n"))
	}
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start != -1 && end != -1 && end > start {
		return raw[start : end+1]
	}
	return raw
}

// getCanvasDimensionsForRatio returns standard width and height for a target aspect ratio matching Scene Director canvas.
func getCanvasDimensionsForRatio(ratio string) (float64, float64) {
	switch ratio {
	case "1:1":
		return 900, 900
	case "9:16":
		return 720, 1280
	case "3:4":
		return 768, 1024
	case "4:3":
		return 1024, 768
	case "21:9":
		return 1440, 617
	case "16:9":
		return 1280, 720
	default:
		return 1024, 768
	}
}

// detectImageDimensionsAndRatio decodes an image config to find its natural dimensions and closest matching standard ratio.
func detectImageDimensionsAndRatio(imageSource string) (string, float64, float64) {
	type ratioCandidate struct {
		name   string
		ratio  float64
		width  float64
		height float64
	}
	candidates := []ratioCandidate{
		{name: "9:16", ratio: 9.0 / 16.0, width: 720, height: 1280},
		{name: "3:4", ratio: 3.0 / 4.0, width: 768, height: 1024},
		{name: "1:1", ratio: 1.0, width: 900, height: 900},
		{name: "4:3", ratio: 4.0 / 3.0, width: 1024, height: 768},
		{name: "16:9", ratio: 16.0 / 9.0, width: 1280, height: 720},
		{name: "21:9", ratio: 21.0 / 9.0, width: 1440, height: 617},
	}

	var imgReader io.Reader
	trimmed := strings.TrimSpace(imageSource)
	if strings.HasPrefix(trimmed, "data:image/") {
		idx := strings.Index(trimmed, ";base64,")
		if idx != -1 {
			b, err := base64.StdEncoding.DecodeString(trimmed[idx+8:])
			if err == nil {
				imgReader = bytes.NewReader(b)
			}
		}
	} else if strings.HasPrefix(trimmed, "base64:") {
		b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(trimmed, "base64:"))
		if err == nil {
			imgReader = bytes.NewReader(b)
		}
	} else if _, err := os.Stat(trimmed); err == nil {
		if f, err := os.Open(trimmed); err == nil {
			defer f.Close()
			imgReader = f
		}
	}

	if imgReader != nil {
		if cfg, _, err := image.DecodeConfig(imgReader); err == nil && cfg.Width > 0 && cfg.Height > 0 {
			actual := float64(cfg.Width) / float64(cfg.Height)
			best := candidates[4] // default 16:9
			minDiff := math.Abs(math.Log(actual) - math.Log(best.ratio))
			for _, c := range candidates {
				diff := math.Abs(math.Log(actual) - math.Log(c.ratio))
				if diff < minDiff {
					minDiff = diff
					best = c
				}
			}
			return best.name, best.width, best.height
		}
	}

	return "16:9", 1280, 720
}

// ImageToScene analyzes an input image using a multimodal Vision LLM and converts it into a SceneDirectorDTO composition.
func (s *CatalogService) ImageToScene(ctx context.Context, imageSource, userHint, targetAspectRatio string, canvasWidth, canvasHeight float64, override domain.PromptExecutionOverride) (string, *SceneDirectorDTO, error) {
	if s.ollama == nil {
		return "", nil, fmt.Errorf("AI vision provider is not configured")
	}
	if strings.TrimSpace(imageSource) == "" {
		return "", nil, fmt.Errorf("image source cannot be empty")
	}

	cfg, err := s.repo.GetSettings(ctx)
	if err != nil {
		return "", nil, err
	}

	route := s.ResolveRoleRoute(cfg, domain.AIRoleVision, override)

	if strings.TrimSpace(targetAspectRatio) == "" || canvasWidth <= 0 || canvasHeight <= 0 {
		detRatio, detW, detH := detectImageDimensionsAndRatio(imageSource)
		if strings.TrimSpace(targetAspectRatio) == "" {
			targetAspectRatio = detRatio
		}
		if canvasWidth <= 0 || canvasHeight <= 0 {
			canvasWidth = detW
			canvasHeight = detH
		}
	}

	userPrompt := fmt.Sprintf("Analyze this image and reconstruct it into the SceneDirector 3D staging JSON format (sceneVersion: 2) according to your system prompt.\nInclude camera3d, pos3d (in meters, y=0 floor), rot3d (in RADIANS), scale3d, exact 3D poseName, 8-way facing, lookingAtId (when clear), and interactions (when subjects physically touch, hold hands, sit on furniture, or ride mounts).\n\nTARGET STAGING CANVAS:\n- Aspect Ratio: %s\n- Canvas Dimensions: %0.0fx%0.0f (width x height)\n- 2D Fallback Coordinate System: x in [0, %0.0f], y in [0, %0.0f].\n\nEnsure 'sceneVersion' is 2, 'aspectRatio' is '%s', 'canvasWidth' is %0.0f, and 'canvasHeight' is %0.0f. Return ONLY the JSON object.",
		targetAspectRatio, canvasWidth, canvasHeight, canvasWidth, canvasHeight, targetAspectRatio, canvasWidth, canvasHeight)
	if strings.TrimSpace(userHint) != "" {
		userPrompt += "\nAdditional user directives / hints:\n" + strings.TrimSpace(userHint)
	}

	rawJSON, err := s.ollama.AnalyzeImage(ctx, route.ProviderType, route.BaseURL, route.APIKey, route.Model, ImageToSceneSystemPrompt, imageSource, userPrompt, route.ThinkLevel)
	if err != nil {
		return "", nil, fmt.Errorf("vision analysis failed: %w", err)
	}

	cleaned := cleanJSONResponse(rawJSON)
	var scene SceneDirectorDTO
	if err := json.Unmarshal([]byte(cleaned), &scene); err != nil {
		return cleaned, nil, fmt.Errorf("failed to parse generated scene JSON: %w", err)
	}

	// Validate, normalize into the unified 3D Scene Director schema, and sanitize defaults
	scene.SceneVersion = 2
	scene.AspectRatio = targetAspectRatio
	scene.CanvasWidth = canvasWidth
	scene.CanvasHeight = canvasHeight
	if scene.Perspective == "" {
		scene.Perspective = "front"
	}
	if scene.Camera3D != nil {
		sanitizeCamera3D(scene.Camera3D)
	}
	if scene.Elements == nil {
		scene.Elements = []SceneElementDTO{}
	}
	validIDs := make(map[string]bool, len(scene.Elements))
	for i := range scene.Elements {
		el := normalizeSceneElement(scene.Elements[i])
		if el.ID == "" {
			el.ID = fmt.Sprintf("el_%d_%d", time.Now().UnixNano(), i)
		}
		validIDs[el.ID] = true
		sanitizeElement3D(&el)
		if el.Type == "character" || el.Type == "silhouette" {
			isQuad := el.Subtype == "quadruped" || el.SkeletonType == "quadruped"
			if el.Width <= 0 {
				if isQuad {
					el.Width = 220
				} else {
					el.Width = 150
				}
			}
			if el.Height <= 0 {
				if isQuad {
					el.Height = 150
				} else {
					el.Height = 270
				}
			}
			if el.Scale <= 0 {
				el.Scale = 1.0
			}
			if el.Facing == "" {
				if el.Pos3D != nil && el.Rot3D != nil {
					el.Facing = resolveCameraRelativeFacing3D(el, scene.Camera3D)
				} else {
					el.Facing = "front"
				}
			}
			if el.PoseName == "" {
				if isQuad {
					el.PoseName = "Quadruped: Standing Alert"
				} else {
					el.PoseName = "Standing Idle"
				}
			}
		}
		if el.Type == "character" || el.Type == "silhouette" || (el.Type == "prop" && !isFeatureMarkerElement(el)) {
			if el.CameraDistance == nil && el.DepthPlane == "" && canvasHeight > 0 {
				yNorm := el.Y / canvasHeight
				resolved := resolveElementDepth(el, yNorm)
				d := math.Round(resolved.distance)
				el.CameraDistance = &d
				el.DepthPlane = resolved.planeKey
			}
		}
		scene.Elements[i] = el
	}

	if len(scene.Interactions) > 0 {
		cleanInts := make([]SceneInteractionDTO, 0, len(scene.Interactions))
		for i, att := range scene.Interactions {
			if att.SourceID == "" || att.TargetID == "" || att.SourceID == att.TargetID {
				continue
			}
			if !validIDs[att.SourceID] || !validIDs[att.TargetID] {
				continue
			}
			if att.ID == "" {
				att.ID = fmt.Sprintf("att_%d_%d", time.Now().UnixNano(), i)
			}
			if att.Kind == "" {
				switch strings.ToLower(strings.TrimSpace(att.SourcePart)) {
				case "hips", "torso", "body", "back":
					att.Kind = "mount"
				default:
					att.Kind = "limb"
				}
			}
			if strings.TrimSpace(att.TargetSpot) == "" {
				att.TargetSpot = "center"
			}
			cleanInts = append(cleanInts, att)
		}
		scene.Interactions = cleanInts
	}

	reencoded, err := json.Marshal(scene)
	if err != nil {
		return cleaned, &scene, nil
	}

	return string(reencoded), &scene, nil
}

func sanitizeCamera3D(cam *Camera3DDTO) {
	if cam == nil {
		return
	}
	if cam.FocalLengthMm <= 0 {
		cam.FocalLengthMm = 35
	} else if cam.FocalLengthMm < 14 {
		cam.FocalLengthMm = 14
	} else if cam.FocalLengthMm > 200 {
		cam.FocalLengthMm = 200
	}
	if cam.FOV <= 0 || cam.FOV > 130 {
		cam.FOV = math.Round(2*math.Atan(12.0/cam.FocalLengthMm)*(180.0/math.Pi)*10) / 10
	}
	if cam.RollDeg < -45 {
		cam.RollDeg = -45
	} else if cam.RollDeg > 45 {
		cam.RollDeg = 45
	}
	if cam.Position == nil {
		cam.Position = &Vec3DTO{X: 0, Y: 1.45, Z: 4.4}
	}
	if cam.Target == nil {
		cam.Target = &Vec3DTO{X: 0, Y: 0.92, Z: 0}
	}
	outOfBounds := math.Abs(cam.Position.X) > 50 || math.Abs(cam.Position.Y) > 50 || math.Abs(cam.Position.Z) > 50 ||
		math.Abs(cam.Target.X) > 50 || math.Abs(cam.Target.Y) > 50 || math.Abs(cam.Target.Z) > 50
	dx := cam.Position.X - cam.Target.X
	dy := cam.Position.Y - cam.Target.Y
	dz := cam.Position.Z - cam.Target.Z
	dist := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if outOfBounds || dist < 0.5 {
		cam.Position = &Vec3DTO{X: 0, Y: 1.45, Z: 4.4}
		cam.Target = &Vec3DTO{X: 0, Y: 0.92, Z: 0}
	}
}

func sanitizeElement3D(el *SceneElementDTO) {
	if el == nil {
		return
	}
	if el.Pos3D != nil {
		// Discard pixel-scale garbage so frontend compat.js hydrates cleanly from x/y/cameraDistance.
		if math.Abs(el.Pos3D.X) > 20 || math.Abs(el.Pos3D.Z) > 20 || math.Abs(el.Pos3D.Y) > 15 {
			el.Pos3D = nil
		}
	}
	if el.Rot3D != nil {
		// Convert accidental degree outputs into radians.
		if math.Abs(el.Rot3D.X) > 6.5 || math.Abs(el.Rot3D.Y) > 6.5 || math.Abs(el.Rot3D.Z) > 6.5 {
			el.Rot3D.X = el.Rot3D.X * math.Pi / 180.0
			el.Rot3D.Y = el.Rot3D.Y * math.Pi / 180.0
			el.Rot3D.Z = el.Rot3D.Z * math.Pi / 180.0
		}
	}
	if el.Scale3D != nil {
		if el.Scale3D.X <= 0.1 || el.Scale3D.X > 6.0 ||
			el.Scale3D.Y <= 0.1 || el.Scale3D.Y > 6.0 ||
			el.Scale3D.Z <= 0.1 || el.Scale3D.Z > 6.0 {
			el.Scale3D = &Vec3DTO{X: 1, Y: 1, Z: 1}
		}
	}
}
