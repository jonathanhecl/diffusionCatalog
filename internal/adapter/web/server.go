package web

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
	"github.com/jonathanhecl/diffusionCatalog/internal/usecase"
)

//go:embed templates/*.html static
var embeddedAssets embed.FS

// Server handles HTTP routing, template rendering, and static/media file delivery.
type Server struct {
	mediaDir         string
	cacheDir         string
	visionEngineName string
	catalog          *usecase.CatalogService
	scanner          *usecase.ScannerService
	auth             *usecase.AuthService
	tmpl             *template.Template

	thumbSem   chan struct{}
	thumbMu    sync.Mutex
	thumbLocks map[string]*sync.Mutex
}

// PaginationItem describes a single pagination button or ellipsis gap.
type PaginationItem struct {
	Page     int
	Label    string
	IsActive bool
	IsGap    bool
}

func pageURL(filter domain.CatalogFilter, pageNum int) string {
	q := url.Values{}
	if pageNum > 0 {
		q.Set("page", strconv.Itoa(pageNum))
	}
	if filter.PerPage > 0 && filter.PerPage != 50 {
		q.Set("per_page", strconv.Itoa(filter.PerPage))
	}
	if qStr := strings.TrimSpace(filter.Query); qStr != "" {
		q.Set("q", qStr)
	}
	if trig := strings.TrimSpace(filter.Trigger); trig != "" {
		q.Set("trigger", trig)
	}
	for _, rid := range filter.GetRootIDs() {
		q.Add("root_id", strconv.FormatInt(rid, 10))
	}
	for _, cat := range filter.GetCategories() {
		q.Add("category", cat)
	}
	if subcat := strings.TrimSpace(filter.Subcategory); subcat != "" {
		q.Set("subcategory", subcat)
	}
	if filter.MinRating > 0 {
		q.Set("min_rating", strconv.Itoa(filter.MinRating))
	}
	if filter.FavoritesOnly {
		q.Set("favorites", "1")
	}
	if eng := strings.TrimSpace(filter.Engine); eng != "" {
		q.Set("engine", eng)
	}
	if mod := strings.TrimSpace(filter.ModelName); mod != "" {
		q.Set("model", mod)
	}
	if mt := strings.TrimSpace(filter.MediaType); mt != "" {
		q.Set("media_type", mt)
	}
	if filter.GroupID > 0 {
		q.Set("group_id", strconv.FormatInt(filter.GroupID, 10))
	}
	for _, tag := range filter.TagNames {
		if t := strings.TrimSpace(tag); t != "" {
			q.Add("tag", t)
		}
	}
	if filter.FaceMode {
		q.Set("face_mode", "1")
	}
	if filter.SortBy != "" && filter.SortBy != "newest" {
		q.Set("sort", filter.SortBy)
	}
	encoded := q.Encode()
	if encoded == "" {
		return "/"
	}
	return "/?" + encoded
}

func sortURL(filter domain.CatalogFilter, sortBy string) string {
	f := filter
	f.SortBy = sortBy
	f.Page = 1
	return pageURL(f, 1)
}

func assetDetailURL(filter domain.CatalogFilter, assetID int64) string {
	pageNum := filter.Page
	if pageNum < 1 {
		pageNum = 1
	}
	base := pageURL(filter, pageNum)
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + "asset_id=" + strconv.FormatInt(assetID, 10)
}

func cleanModelName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "Unknown"
	}
	s = strings.ReplaceAll(s, "%2F", "/")
	s = strings.ReplaceAll(s, "%2f", "/")
	s = strings.ReplaceAll(s, "\\", "/")
	if strings.Contains(s, "/") {
		parts := strings.Split(s, "/")
		for i := len(parts) - 1; i >= 0; i-- {
			p := strings.TrimSpace(parts[i])
			if p != "" {
				s = p
				break
			}
		}
	}
	if strings.Contains(s, ":") {
		parts := strings.Split(s, ":")
		candidate := strings.TrimSpace(parts[len(parts)-1])
		if candidate != "" {
			s = candidate
		}
	}
	return s
}

func paginationList(current, total int) []PaginationItem {
	if total <= 1 {
		return nil
	}
	if current < 1 {
		current = 1
	}
	if current > total {
		current = total
	}

	pageSet := make(map[int]bool)
	pageSet[1] = true
	pageSet[total] = true
	for i := current - 2; i <= current + 2; i++ {
		if i >= 1 && i <= total {
			pageSet[i] = true
		}
	}

	if current <= 3 {
		for i := 1; i <= 5 && i <= total; i++ {
			pageSet[i] = true
		}
	}
	if current >= total-2 {
		for i := total - 4; i <= total; i++ {
			if i >= 1 {
				pageSet[i] = true
			}
		}
	}

	var pages []int
	for p := 1; p <= total; p++ {
		if pageSet[p] {
			pages = append(pages, p)
		}
	}

	var items []PaginationItem
	for i, p := range pages {
		if i > 0 && p > pages[i-1]+1 {
			items = append(items, PaginationItem{
				IsGap: true,
				Label: "…",
			})
		}
		items = append(items, PaginationItem{
			Page:     p,
			Label:    strconv.Itoa(p),
			IsActive: p == current,
		})
	}
	return items
}

// NewServer constructs the HTTP adapter with embedded HTML templates and CSS.
func safeImageDataURL(raw string) template.URL {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	var payload string
	for _, prefix := range []string{
		"data:image/png;base64,",
		"data:image/jpeg;base64,",
		"data:image/jpg;base64,",
		"data:image/webp;base64,",
		"data:image/gif;base64,",
	} {
		if strings.HasPrefix(lower, prefix) {
			payload = trimmed[len(prefix):]
			break
		}
	}
	if payload == "" {
		return ""
	}
	hasData := false
	for i := 0; i < len(payload); i++ {
		c := payload[i]
		switch {
		case (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '=':
			hasData = true
		case c == '\r' || c == '\n' || c == ' ' || c == '\t':
		default:
			return ""
		}
	}
	if !hasData {
		return ""
	}
	return template.URL(trimmed)
}

func NewServer(
	mediaDir, cacheDir, visionEngineName string,
	catalog *usecase.CatalogService,
	scanner *usecase.ScannerService,
	auth *usecase.AuthService,
) (*Server, error) {
	funcs := template.FuncMap{
		"estimateTokens":   domain.EstimateTokens,
		"safeImageDataURL": safeImageDataURL,
		"inInt64Slice": func(slice []int64, target int64) bool {
			for _, v := range slice {
				if v == target {
					return true
				}
			}
			return false
		},
		"hasTag": func(selected []string, target string) bool {
			for _, s := range selected {
				if strings.EqualFold(s, target) {
					return true
				}
			}
			return false
		},
		"mul100": func(v float64) float64 {
			return v * 100.0
		},
		"joinStrings": func(items []string) string {
			return strings.Join(items, ", ")
		},
		"promptTokens": func(prompt string) []string {
			if strings.TrimSpace(prompt) == "" {
				return nil
			}
			var out []string
			seen := make(map[string]bool)
			for _, part := range strings.Split(prompt, ",") {
				tok := strings.TrimSpace(part)
				if tok == "" || len(tok) > 54 {
					continue
				}
				k := strings.ToLower(tok)
				if !seen[k] {
					seen[k] = true
					out = append(out, tok)
					if len(out) >= 18 {
						break
					}
				}
			}
			return out
		},
		"pageRange": func(total int) []int {
			if total < 1 {
				total = 1
			}
			if total > 10 {
				total = 10
			}
			out := make([]int, total)
			for i := 0; i < total; i++ {
				out[i] = i + 1
			}
			return out
		},
		"scoreRange": func() []int {
			out := make([]int, 11)
			for i := 0; i <= 10; i++ {
				out[i] = i
			}
			return out
		},
		"filterQuery": func(f domain.CatalogFilter) string {
			return f.QueryString()
		},
		"filterWithSort": func(f domain.CatalogFilter, sort string) string {
			return f.QueryWithSort(sort)
		},
		"filterWithPage": func(f domain.CatalogFilter, page int) string {
			return f.QueryWithPage(page)
		},
		"filterWithTrigger": func(f domain.CatalogFilter, trigger string) string {
			return f.QueryWithTrigger(trigger)
		},
		"filterWithTag": func(f domain.CatalogFilter, tag string) string {
			return f.QueryWithTag(tag)
		},
		"mediaTypeURL": func(f domain.CatalogFilter, mediaType string) string {
			q := f.QueryWithMediaType(mediaType)
			if q == "" || q == "reset=1" {
				return "/?reset=1"
			}
			return "/?" + q
		},
		"clearFilterURL": func(f domain.CatalogFilter, field string) string {
			q := f.QueryWithoutField(field)
			if q == "" || q == "reset=1" {
				return "/?reset=1"
			}
			return "/?" + q
		},
		"filterWithoutTagURL": func(f domain.CatalogFilter, tag string) string {
			q := f.QueryWithoutTag(tag)
			if q == "" || q == "reset=1" {
				return "/?reset=1"
			}
			return "/?" + q
		},
		"hasRootID": func(f domain.CatalogFilter, id int64) bool {
			return f.HasRootID(id)
		},
		"hasCategory": func(f domain.CatalogFilter, cat string) bool {
			return f.HasCategory(cat)
		},
		"filterWithoutRootIDURL": func(f domain.CatalogFilter, id int64) string {
			q := f.QueryWithoutRootID(id)
			if q == "" || q == "reset=1" {
				return "/?reset=1"
			}
			return "/?" + q
		},
		"filterWithoutCategoryURL": func(f domain.CatalogFilter, cat string) string {
			q := f.QueryWithoutCategory(cat)
			if q == "" || q == "reset=1" {
				return "/?reset=1"
			}
			return "/?" + q
		},
		"rootLabelByID": func(roots []domain.MediaRoot, id int64) string {
			for _, r := range roots {
				if r.ID == id {
					if r.Label != "" {
						return r.Label
					}
					return fmt.Sprintf("Root #%d", r.ID)
				}
			}
			return fmt.Sprintf("Folder #%d", id)
		},
		"providerLabelByID": func(providers []domain.AIProvider, id string) string {
			for _, p := range providers {
				if strings.EqualFold(p.ID, id) {
					return p.Label
				}
			}
			return id
		},
		"providerModelsByID": func(st usecase.AIBackendStatus, settings domain.AppSettings, idOrType string) []domain.OllamaModelInfo {
			needle := strings.TrimSpace(idOrType)
			if st.Providers != nil {
				if ps, ok := st.Providers[needle]; ok {
					return ps.Models
				}
				for k, ps := range st.Providers {
					if strings.EqualFold(k, needle) {
						return ps.Models
					}
				}
			}
			if p, ok := settings.FindProvider(needle); ok {
				if st.Providers != nil {
					if ps, ok := st.Providers[p.ID]; ok {
						return ps.Models
					}
				}
				if p.Type == domain.ProviderOpenAI {
					return st.OMLXModels
				}
				return st.OllamaModels
			}
			t := domain.NormalizeProviderType(domain.AIProviderType(needle))
			if t == domain.ProviderOpenAI {
				return st.OMLXModels
			}
			return st.OllamaModels
		},
		"add": func(a, b int) int {
			return a + b
		},
		"sub": func(a, b int) int {
			return a - b
		},
		"pageURL":        pageURL,
		"sortURL":        sortURL,
		"assetDetailURL": assetDetailURL,
		"paginationList": paginationList,
		"cleanModelName": cleanModelName,
		"limitTags": func(tags []domain.Tag, n int) []domain.Tag {
			if n < 0 {
				n = 0
			}
			if len(tags) > n {
				return tags[:n]
			}
			return tags
		},
	}

	tmpl, err := template.New("catalog.html").Funcs(funcs).ParseFS(embeddedAssets, "templates/*.html")
	if err != nil {
		return nil, err
	}

	if catalog != nil {
		catalog.SetCacheDir(cacheDir)
	}

	return &Server{
		mediaDir:         mediaDir,
		cacheDir:         cacheDir,
		visionEngineName: visionEngineName,
		catalog:          catalog,
		scanner:          scanner,
		auth:             auth,
		tmpl:             tmpl,
		thumbSem:         make(chan struct{}, 4),
		thumbLocks:       make(map[string]*sync.Mutex),
	}, nil
}

// Handler returns the root http.Handler with all routes registered.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Embedded static stylesheet
	mux.Handle("GET /static/", http.FileServer(http.FS(embeddedAssets)))

	// Read-only media folder delivery across multiple roots/disks and local cache crops
	mux.HandleFunc("GET /media/", s.handleServeMedia)
	mux.HandleFunc("GET /thumb/", s.handleServeThumb)
	mux.Handle("GET /cache/", http.StripPrefix("/cache/", http.FileServer(http.Dir(s.cacheDir))))

	// Main Catalog UI
	mux.HandleFunc("GET /", s.handleCatalogIndex)

	// JSON API endpoints
	mux.HandleFunc("GET /api/v1/catalog", s.handleAPICatalog)
	mux.HandleFunc("GET /api/v1/tags", s.handleAPITags)
	mux.HandleFunc("GET /api/v1/assets/{id}/workflow", s.handleDownloadAssetWorkflow)
	mux.HandleFunc("GET /api/v1/settings", s.handleAPISettings)
	mux.HandleFunc("GET /api/v1/ai-status", s.handleAPIAIStatus)
	mux.HandleFunc("POST /api/v1/ai-providers/probe", s.handleAPIProbeProvider)

	// Admin, Settings & Organization actions
	mux.HandleFunc("POST /admin/login", s.handleLogin)
	mux.HandleFunc("POST /admin/logout", s.handleLogout)
	mux.HandleFunc("POST /admin/scan", s.handleScan)
	mux.HandleFunc("POST /admin/scan/reextract-missing", s.handleScanReextractMissing)
	mux.HandleFunc("POST /admin/scan/reextract-all", s.handleScanReextractAll)
	mux.HandleFunc("POST /admin/scan/faces", s.handleScanFaces)
	mux.HandleFunc("POST /admin/faces/cluster/recluster", s.handleClusterFaces)
	mux.HandleFunc("POST /admin/faces/cluster/rename", s.handleRenameFaceCluster)
	mux.HandleFunc("POST /admin/faces/detach", s.handleDetachFace)
	mux.HandleFunc("POST /admin/assets/tag", s.handleAddTag)
	mux.HandleFunc("POST /admin/assets/tag/remove", s.handleRemoveTag)
	mux.HandleFunc("POST /admin/assets/category", s.handleSetAssetCategory)
	mux.HandleFunc("POST /admin/assets/rate", s.handleRateAsset)
	mux.HandleFunc("POST /admin/assets/delete", s.handleDeleteAsset)
	mux.HandleFunc("POST /admin/assets/scan-faces", s.handleScanAssetFaces)
	mux.HandleFunc("POST /admin/groups/create", s.handleCreateGroup)
	mux.HandleFunc("POST /admin/groups/update", s.handleUpdateGroup)
	mux.HandleFunc("POST /admin/groups/delete", s.handleDeleteGroup)
	mux.HandleFunc("POST /admin/groups/attach", s.handleAttachGroup)
	mux.HandleFunc("POST /admin/groups/detach", s.handleDetachGroup)

	// Settings, Multi-Root Media Folders, Default Categories, DB Switcher, Generator System Prompts & Per-Model LoRA Docs
	mux.HandleFunc("POST /admin/settings/save", s.handleSaveSettings)
	mux.HandleFunc("POST /admin/db/switch", s.handleSwitchDB)
	mux.HandleFunc("POST /admin/roots/add", s.handleAddMediaRoot)
	mux.HandleFunc("POST /admin/roots/delete", s.handleDeleteMediaRoot)
	mux.HandleFunc("POST /admin/categories/upsert", s.handleUpsertDefaultCategory)
	mux.HandleFunc("POST /admin/categories/delete", s.handleDeleteDefaultCategory)
	mux.HandleFunc("POST /admin/profiles/upsert", s.handleUpsertProfile)
	mux.HandleFunc("POST /admin/profiles/delete", s.handleDeleteProfile)
	mux.HandleFunc("POST /admin/loras/upsert", s.handleUpsertLoRA)
	mux.HandleFunc("POST /admin/loras/delete", s.handleDeleteLoRA)
	mux.HandleFunc("POST /admin/knowledge/upsert", s.handleUpsertKnowledge)
	mux.HandleFunc("POST /admin/knowledge/delete", s.handleDeleteKnowledge)

	// Live scan status API endpoint
	mux.HandleFunc("GET /api/scan/status", s.handleScanStatus)

	// Ollama AI Actions (Image2Prompt & Text2Prompt)
	mux.HandleFunc("POST /admin/ollama/image2prompt", s.handleImage2Prompt)
	mux.HandleFunc("POST /admin/ollama/text2prompt", s.handleText2Prompt)
	mux.HandleFunc("GET /api/prompts/history", s.handleListPromptHistory)
	mux.HandleFunc("POST /admin/prompts/clear", s.handleClearPrompts)

	// Scene Director / Prompt Studio Compositions & Poses
	mux.HandleFunc("POST /admin/compositions/save", s.handleSaveComposition)
	mux.HandleFunc("POST /admin/compositions/delete", s.handleDeleteComposition)
	mux.HandleFunc("POST /admin/compositions/synthesize", s.handleSynthesizeScene)
	mux.HandleFunc("POST /admin/compositions/image-to-scene", s.handleImageToScene)
	mux.HandleFunc("GET /api/compositions", s.handleListCompositions)
	mux.HandleFunc("GET /api/compositions/", s.handleGetComposition)
	mux.HandleFunc("GET /api/poses", s.handleListPoses)
	mux.HandleFunc("POST /admin/poses/save", s.handleSavePose)
	mux.HandleFunc("POST /admin/poses/delete", s.handleDeletePose)

	return s.loggingMiddleware(mux)
}

type statusResponseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *statusResponseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

func (s *Server) loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.scanner != nil && r.URL.Path != "/api/scan/status" && !strings.HasPrefix(r.URL.Path, "/static/") {
			done := s.scanner.BeginWebRequest()
			defer done()
		}
		start := time.Now()
		rw := &statusResponseWriter{ResponseWriter: w, statusCode: http.StatusOK}
		next.ServeHTTP(rw, r)
		duration := time.Since(start).Round(time.Millisecond)

		// Don't flood console with periodic scan status polling
		if r.URL.Path == "/api/scan/status" {
			return
		}
		log.Printf("[HTTP] %d %s %s (%v) - %s", rw.statusCode, r.Method, r.URL.RequestURI(), duration, r.RemoteAddr)
	})
}

type viewData struct {
	ActiveTab         string
	SettingsSection   string
	MediaDir          string
	CurrentDBPath     string
	VisionEngineName  string
	AdminUser         string
	Filter            domain.CatalogFilter
	FilterQuery       string
	CatalogNavQuery   string
	Page              *domain.CatalogPage
	SelectedAsset     *domain.MediaAsset
	SelectedWorkflow  *domain.WorkflowInfo
	PrevAssetID       int64
	NextAssetID       int64
	RelatedAssets     usecase.RelatedAssetsBundle
	ScanReport        usecase.ScanReport
	ScanStatus        usecase.ScanStatus
	Settings          domain.AppSettings
	PromptProfiles    []domain.PromptProfile
	SelectedGenSlug   string
	SelectedProfile       *domain.PromptProfile
	ModelLoRAs            []domain.ModelLoRA
	KnowledgeSnippets     []domain.KnowledgeSnippet
	SelectedKnowledgeSlug string
	SelectedKnowledge     *domain.KnowledgeSnippet
	GeneratedHistory      []domain.GeneratedPrompt
	AIStatus              usecase.AIBackendStatus
	AIFrontendConfig      AIFrontendConfig
	AIProviders           []domain.AIProvider
	VisionRole            domain.AIRoleConfig
	CompletionRole        domain.AIRoleConfig
	EmbeddingRole         domain.AIRoleConfig
	AIResultPrompt        string
	AIResultError         string
	AIOriginalCaption     string
	AIInputConcept        string
	AITargetProfile       string
	AIMode                string
	AIOverrideProvider    string
	AIOverrideModel       string
	AIOverrideThink       string
	AISelectedLoRAs       []int64
	AISelectedKnowledge   []int64
	AIAttachedData       string
	AIDurationSec        float64
	FlashNotice          string
	StudioCompositions   []domain.StudioComposition
	StudioPoses          []domain.StudioPose
	SelectedComposition  *domain.StudioComposition
	ActiveGroup          *domain.Group
}

// resolveMediaFilePath maps a relative media path (optionally prefixed with
// @root_<id>/) to its absolute filesystem path without heavy aggregate queries.
func (s *Server) resolveMediaFilePath(ctx context.Context, rel string) (string, bool) {
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" || strings.Contains(rel, "..") {
		return "", false
	}

	rootDir := s.mediaDir
	if strings.HasPrefix(rel, "@root_") {
		slash := strings.IndexByte(rel, '/')
		if slash > 6 {
			rootIDStr := rel[6:slash]
			rel = rel[slash+1:]
			if rootID, err := strconv.ParseInt(rootIDStr, 10, 64); err == nil && rootID > 0 {
				if p := s.catalog.MediaRootPathByID(ctx, rootID); p != "" {
					rootDir = p
				}
			}
		}
	}

	return filepath.Join(rootDir, filepath.FromSlash(rel)), true
}

func (s *Server) handleServeMedia(w http.ResponseWriter, r *http.Request) {
	fullPath, ok := s.resolveMediaFilePath(r.Context(), strings.TrimPrefix(r.URL.Path, "/media/"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeFile(w, r, fullPath)
}

const thumbMaxDimension = 512

func (s *Server) lockThumb(key string) func() {
	s.thumbMu.Lock()
	mu, ok := s.thumbLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		s.thumbLocks[key] = mu
	}
	s.thumbMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (s *Server) handleServeThumb(w http.ResponseWriter, r *http.Request) {
	fullPath, ok := s.resolveMediaFilePath(r.Context(), strings.TrimPrefix(r.URL.Path, "/thumb/"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	ext := strings.ToLower(filepath.Ext(fullPath))
	switch ext {
	case ".mp4", ".webm", ".mov", ".m4v", ".mkv", ".gif":
		http.NotFound(w, r)
		return
	}

	thumbsDir := filepath.Join(s.cacheDir, "thumbs")
	_ = os.MkdirAll(thumbsDir, 0755)
	sum := sha256.Sum256([]byte(fullPath))
	cacheName := fmt.Sprintf("%x-%d-%d.jpg", sum, info.Size(), info.ModTime().UnixNano())
	cachePath := filepath.Join(thumbsDir, cacheName)

	serveThumb := func() {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, cachePath)
	}

	if _, err := os.Stat(cachePath); err == nil {
		serveThumb()
		return
	}

	unlock := s.lockThumb(cacheName)
	defer unlock()

	if _, err := os.Stat(cachePath); err == nil {
		serveThumb()
		return
	}

	select {
	case s.thumbSem <- struct{}{}:
		defer func() { <-s.thumbSem }()
	case <-r.Context().Done():
		return
	}

	if _, err := os.Stat(cachePath); err == nil {
		serveThumb()
		return
	}
	if err := generateThumbnail(fullPath, cachePath); err != nil {
		// Unsupported image format or decode failure: fall back to the original.
		w.Header().Set("Cache-Control", "public, max-age=600")
		http.ServeFile(w, r, fullPath)
		return
	}
	serveThumb()
}

func generateThumbnail(srcPath, dstPath string) error {
	f, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return err
	}
	srcBounds := img.Bounds()
	sw, sh := srcBounds.Dx(), srcBounds.Dy()
	if sw <= 0 || sh <= 0 {
		return fmt.Errorf("empty image")
	}

	scale := math.Min(float64(thumbMaxDimension)/float64(sw), float64(thumbMaxDimension)/float64(sh))
	if scale > 1 {
		scale = 1
	}
	dw := int(math.Round(float64(sw) * scale))
	dh := int(math.Round(float64(sh) * scale))
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}

	out := resizeAndCompositeOverDark(img, dw, dh)

	tmp, err := os.CreateTemp(filepath.Dir(dstPath), "thumb-*.jpg")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	encErr := jpeg.Encode(tmp, out, &jpeg.Options{Quality: 82})
	closeErr := tmp.Close()
	if encErr != nil {
		_ = os.Remove(tmpName)
		return encErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpName)
		return closeErr
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// resizeAndCompositeOverDark scales src to dstW x dstH and alpha-composites over
// the UI's dark thumbnail background (RGB 13,13,15) in a single pass with fast
// paths for common decoded image types.
func resizeAndCompositeOverDark(src image.Image, dstW, dstH int) *image.RGBA {
	const (
		bgR = 13.0
		bgG = 13.0
		bgB = 15.0
	)
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))

	clampByte := func(v float64) uint8 {
		if v <= 0 {
			return 0
		}
		if v >= 255 {
			return 255
		}
		return uint8(v)
	}

	var sample func(x, y int) (r, g, b, a float64)
	switch im := src.(type) {
	case *image.RGBA:
		sample = func(x, y int) (float64, float64, float64, float64) {
			off := (sb.Min.Y+y-im.Rect.Min.Y)*im.Stride + (sb.Min.X+x-im.Rect.Min.X)*4
			return float64(im.Pix[off]), float64(im.Pix[off+1]), float64(im.Pix[off+2]), float64(im.Pix[off+3]) / 255.0
		}
	case *image.NRGBA:
		sample = func(x, y int) (float64, float64, float64, float64) {
			off := (sb.Min.Y+y-im.Rect.Min.Y)*im.Stride + (sb.Min.X+x-im.Rect.Min.X)*4
			a := float64(im.Pix[off+3]) / 255.0
			return float64(im.Pix[off]) * a, float64(im.Pix[off+1]) * a, float64(im.Pix[off+2]) * a, a
		}
	case *image.YCbCr:
		sample = func(x, y int) (float64, float64, float64, float64) {
			sx, sy := sb.Min.X+x, sb.Min.Y+y
			yi := im.YOffset(sx, sy)
			ci := im.COffset(sx, sy)
			r, g, b := color.YCbCrToRGB(im.Y[yi], im.Cb[ci], im.Cr[ci])
			return float64(r), float64(g), float64(b), 1.0
		}
	default:
		sample = func(x, y int) (float64, float64, float64, float64) {
			r, g, b, a := src.At(sb.Min.X+x, sb.Min.Y+y).RGBA()
			return float64(r) / 257.0, float64(g) / 257.0, float64(b) / 257.0, float64(a) / 65535.0
		}
	}

	if dstW == sw && dstH == sh {
		for y := 0; y < dstH; y++ {
			row := y * dst.Stride
			for x := 0; x < dstW; x++ {
				r, g, b, a := sample(x, y)
				inv := 1.0 - a
				idx := row + x*4
				dst.Pix[idx] = clampByte(r + bgR*inv)
				dst.Pix[idx+1] = clampByte(g + bgG*inv)
				dst.Pix[idx+2] = clampByte(b + bgB*inv)
				dst.Pix[idx+3] = 255
			}
		}
		return dst
	}

	xRatio := float64(sw) / float64(dstW)
	yRatio := float64(sh) / float64(dstH)
	x0s := make([]int, dstW)
	x1s := make([]int, dstW)
	fxs := make([]float64, dstW)
	for x := 0; x < dstW; x++ {
		sx := (float64(x)+0.5)*xRatio - 0.5
		x0 := int(math.Floor(sx))
		fx := sx - float64(x0)
		x1 := x0 + 1
		if x0 < 0 {
			x0 = 0
		} else if x0 >= sw {
			x0 = sw - 1
		}
		if x1 < 0 {
			x1 = 0
		} else if x1 >= sw {
			x1 = sw - 1
		}
		x0s[x] = x0
		x1s[x] = x1
		fxs[x] = fx
	}

	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*yRatio - 0.5
		y0 := int(math.Floor(sy))
		fy := sy - float64(y0)
		y1 := y0 + 1
		if y0 < 0 {
			y0 = 0
		} else if y0 >= sh {
			y0 = sh - 1
		}
		if y1 < 0 {
			y1 = 0
		} else if y1 >= sh {
			y1 = sh - 1
		}
		row := y * dst.Stride
		for x := 0; x < dstW; x++ {
			x0 := x0s[x]
			x1 := x1s[x]
			fx := fxs[x]
			r00, g00, b00, a00 := sample(x0, y0)
			r10, g10, b10, a10 := sample(x1, y0)
			r01, g01, b01, a01 := sample(x0, y1)
			r11, g11, b11, a11 := sample(x1, y1)

			w00 := (1 - fx) * (1 - fy)
			w10 := fx * (1 - fy)
			w01 := (1 - fx) * fy
			w11 := fx * fy

			r := r00*w00 + r10*w10 + r01*w01 + r11*w11
			g := g00*w00 + g10*w10 + g01*w01 + g11*w11
			b := b00*w00 + b10*w10 + b01*w01 + b11*w11
			a := a00*w00 + a10*w10 + a01*w01 + a11*w11
			inv := 1.0 - a

			idx := row + x*4
			dst.Pix[idx] = clampByte(r + bgR*inv)
			dst.Pix[idx+1] = clampByte(g + bgG*inv)
			dst.Pix[idx+2] = clampByte(b + bgB*inv)
			dst.Pix[idx+3] = 255
		}
	}
	return dst
}

func (s *Server) handleCatalogIndex(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// Reset filter request: clears the saved filter cookie and redirects to clean root
	if r.URL.Query().Get("reset") == "1" {
		http.SetCookie(w, &http.Cookie{
			Name:     "dc_catalog_filter",
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
		target := "/"
		if pp := r.URL.Query().Get("per_page"); pp != "" && pp != "50" {
			target = "/?per_page=" + pp
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}

	rawTab := r.URL.Query().Get("tab")
	tab := rawTab
	if tab == "remix" {
		tab = "studio"
	}
	if tab == "groups" {
		tab = "collections"
	}
	if tab == "characters" {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if tab == "generators" {
		q := r.URL.Query()
		q.Set("tab", "settings")
		if !q.Has("section") {
			q.Set("section", "generators")
		}
		http.Redirect(w, r, "/?"+q.Encode(), http.StatusFound)
		return
	}

	settingsSection := r.URL.Query().Get("section")
	if settingsSection == "" {
		if r.URL.Query().Get("gen") != "" {
			settingsSection = "generators"
		} else {
			settingsSection = "providers"
		}
	}

	// If opening the catalog grid directly with no query parameters, and a saved filter cookie exists,
	// redirect to restore the saved filters in the URL so user sees them clearly.
	// We deliberately ignore face_mode from the cookie so visiting "/" never traps the user in Face Explorer.
	if (rawTab == "" || rawTab == "catalog") && r.URL.Query().Get("asset_id") == "" && !hasExplicitFilterParams(r.URL.Query()) && !r.URL.Query().Has("page") {
		if c, err := r.Cookie("dc_catalog_filter"); err == nil && strings.TrimSpace(c.Value) != "" {
			vals, err := url.ParseQuery(c.Value)
			if err == nil {
				vals.Del("face_mode")
				vals.Del("cluster")
				cleanVal := vals.Encode()
				if cleanVal != "" {
					http.Redirect(w, r, "/?"+cleanVal, http.StatusFound)
					return
				}
			}
		}
	}

	filter := parseCatalogFilter(r)
	filterQuery := filter.QueryString()

	// Update cookie when browsing the catalog grid:
	// - If active filters or sort are present, persist them (excluding face_mode, which is a view mode).
	// - If explicit empty filter params were submitted (e.g. user selected "All Categories" and "All Folders"), clear the cookie.
	if (rawTab == "" || rawTab == "catalog") && r.URL.Query().Get("asset_id") == "" {
		cookieFilter := filter.FilterWithoutField("face_mode").FilterWithoutField("cluster")
		if cookieFilter.HasActiveFilters() || cookieFilter.SortBy != "" {
			http.SetCookie(w, &http.Cookie{
				Name:     "dc_catalog_filter",
				Value:    cookieFilter.QueryString(),
				Path:     "/",
				MaxAge:   86400 * 30, // 30 days
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
		} else if hasExplicitFilterParams(r.URL.Query()) {
			http.SetCookie(w, &http.Cookie{
				Name:     "dc_catalog_filter",
				Value:    "",
				Path:     "/",
				MaxAge:   -1,
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
		}
	}

	var selectedAsset *domain.MediaAsset
	var selectedWorkflow *domain.WorkflowInfo
	var relatedAssets usecase.RelatedAssetsBundle
	var prevAssetID, nextAssetID int64
	if assetIDStr := r.URL.Query().Get("asset_id"); assetIDStr != "" {
		if id, err := strconv.ParseInt(assetIDStr, 10, 64); err == nil && id > 0 {
			if a, err := s.catalog.GetAsset(ctx, id); err == nil {
				selectedAsset = a
				if wf, ok := s.catalog.GetAssetWorkflow(ctx, a); ok {
					selectedWorkflow = wf
				}
				relatedAssets = s.catalog.GetRelatedAssets(ctx, a)
				prevAssetID, nextAssetID, _ = s.catalog.GetAdjacentAssetIDs(ctx, id, filter)
			}
		}
	}

	if tab == "" {
		if selectedAsset != nil {
			tab = "asset_detail"
		} else if filter.FaceMode {
			tab = "faces"
		} else {
			tab = "catalog"
		}
	}

	page, err := s.catalog.Query(ctx, filter)
	if err != nil {
		http.Error(w, "Failed to query catalog: "+err.Error(), http.StatusInternalServerError)
		return
	}

	settings, _ := s.catalog.GetSettings(ctx)
	profiles, _ := s.catalog.ListPromptProfiles(ctx)
	loras, _ := s.catalog.ListModelLoRAs(ctx, "")
	knowledgeSnippets, _ := s.catalog.ListKnowledgeSnippets(ctx)
	history, _ := s.catalog.ListGeneratedPrompts(ctx, 0, 30)

	selectedGenSlug := r.URL.Query().Get("gen")
	var selectedProfile *domain.PromptProfile
	if selectedGenSlug != "__new__" {
		for i := range profiles {
			if selectedGenSlug == "" || strings.EqualFold(profiles[i].Slug, selectedGenSlug) {
				selectedProfile = &profiles[i]
				selectedGenSlug = profiles[i].Slug
				break
			}
		}
	}

	selectedKnowledgeSlug := r.URL.Query().Get("slug")
	var selectedKnowledge *domain.KnowledgeSnippet
	if selectedKnowledgeSlug != "__new__" {
		for i := range knowledgeSnippets {
			if selectedKnowledgeSlug == "" || strings.EqualFold(knowledgeSnippets[i].Slug, selectedKnowledgeSlug) {
				selectedKnowledge = &knowledgeSnippets[i]
				selectedKnowledgeSlug = knowledgeSnippets[i].Slug
				break
			}
		}
	}

	var aiStatus usecase.AIBackendStatus
	if tab == "settings" || tab == "studio" || tab == "director" || tab == "asset_detail" || tab == "remix" {
		if r.URL.Query().Get("refresh") == "1" {
			aiStatus = s.catalog.ForceInspectAIBackends(ctx)
		} else {
			aiStatus = s.catalog.InspectAIBackends(ctx)
		}
	}

	var studioCompositions []domain.StudioComposition
	var studioPoses []domain.StudioPose
	var selectedComposition *domain.StudioComposition
	if tab == "director" || tab == "studio" {
		studioCompositions, _ = s.catalog.ListStudioCompositions(ctx)
		studioPoses, _ = s.catalog.ListStudioPoses(ctx)
		if compIDStr := r.URL.Query().Get("composition_id"); compIDStr != "" {
			if cid, err := strconv.ParseInt(compIDStr, 10, 64); err == nil && cid > 0 {
				selectedComposition, _ = s.catalog.GetStudioComposition(ctx, cid)
			}
		}
	}

	defaultTarget := settings.DefaultTargetGenerator
	if defaultTarget == "" {
		if len(profiles) > 0 {
			defaultTarget = profiles[0].Slug
		} else {
			defaultTarget = "flux"
		}
	}
	if qTarget := r.URL.Query().Get("target_profile"); qTarget != "" {
		defaultTarget = qTarget
	} else if qProfile := r.URL.Query().Get("profile_slug"); qProfile != "" {
		defaultTarget = qProfile
	}

	defaultMode := r.URL.Query().Get("mode")
	if defaultMode == "" {
		if selectedAsset != nil {
			defaultMode = "vision"
		} else {
			defaultMode = "remix"
		}
	}

	inputConcept := r.URL.Query().Get("concept")
	var originalCaption string
	if selectedAsset != nil && selectedAsset.Metadata.PositivePrompt != "" {
		originalCaption = selectedAsset.Metadata.PositivePrompt
	}

	var activeGroup *domain.Group
	if filter.GroupID > 0 && page != nil {
		for i := range page.Groups {
			if page.Groups[i].ID == filter.GroupID {
				activeGroup = &page.Groups[i]
				break
			}
		}
	}

	catalogNavFilter := filter.FilterWithoutField("face_mode")
	catalogNavQuery := catalogNavFilter.QueryString()
	if !catalogNavFilter.HasActiveFilters() && (catalogNavFilter.SortBy == "" || catalogNavFilter.SortBy == "newest") {
		catalogNavQuery = ""
	}

	data := viewData{
		ActiveTab:             tab,
		SettingsSection:       settingsSection,
		MediaDir:              s.mediaDir,
		CurrentDBPath:         s.catalog.CurrentDBPath(),
		VisionEngineName:      s.visionEngineName,
		AdminUser:             s.currentAdmin(r),
		Filter:                filter,
		FilterQuery:           filterQuery,
		CatalogNavQuery:       catalogNavQuery,
		Page:                  page,
		SelectedAsset:         selectedAsset,
		SelectedWorkflow:      selectedWorkflow,
		PrevAssetID:           prevAssetID,
		NextAssetID:           nextAssetID,
		RelatedAssets:         relatedAssets,
		ScanReport:            s.scanner.LastReport(),
		ScanStatus:            s.scanner.Status(),
		Settings:              settings,
		PromptProfiles:        profiles,
		SelectedGenSlug:       selectedGenSlug,
		SelectedProfile:       selectedProfile,
		ModelLoRAs:            loras,
		KnowledgeSnippets:     knowledgeSnippets,
		SelectedKnowledgeSlug: selectedKnowledgeSlug,
		SelectedKnowledge:     selectedKnowledge,
		GeneratedHistory:      history,
		AIStatus:              aiStatus,
		AIFrontendConfig:      buildAIFrontendConfig(settings, aiStatus),
		AIProviders:           settings.EffectiveProviders(),
		VisionRole:            settings.GetVisionRole(),
		CompletionRole:        settings.GetCompletionRole(),
		EmbeddingRole:         settings.GetEmbeddingRole(),
		AIOriginalCaption:     originalCaption,
		AIInputConcept:        inputConcept,
		AITargetProfile:       defaultTarget,
		AIMode:                defaultMode,
		FlashNotice:           r.URL.Query().Get("notice"),
		StudioCompositions:    studioCompositions,
		StudioPoses:           studioPoses,
		SelectedComposition:   selectedComposition,
		ActiveGroup:           activeGroup,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "catalog.html", data); err != nil {
		log.Printf("template render error: %v", err)
	}
}

func (s *Server) handleAPICatalog(w http.ResponseWriter, r *http.Request) {
	filter := parseCatalogFilter(r)
	page, err := s.catalog.Query(r.Context(), filter)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(page)
}

func (s *Server) handleAPITags(w http.ResponseWriter, r *http.Request) {
	facet := strings.TrimSpace(r.URL.Query().Get("facet"))
	tags, err := s.catalog.ListTags(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	total := len(tags)
	if facet != "" {
		filtered := make([]domain.Tag, 0, len(tags))
		for _, t := range tags {
			if strings.EqualFold(strings.TrimSpace(t.Facet), facet) {
				filtered = append(filtered, t)
			}
		}
		tags = filtered
	}
	if tags == nil {
		tags = []domain.Tag{}
	}
	facetTotal := len(tags)
	if offset, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && offset > 0 {
		if offset >= len(tags) {
			tags = []domain.Tag{}
		} else {
			tags = tags[offset:]
		}
	}
	if limit, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && limit > 0 && limit < len(tags) {
		tags = tags[:limit]
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"tags":        tags,
		"total":       total,
		"facet_total": facetTotal,
	})
}

func (s *Server) handleAPISettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg, _ := s.catalog.GetSettings(ctx)
	profiles, _ := s.catalog.ListPromptProfiles(ctx)
	roots, _ := s.catalog.ListMediaRoots(ctx)
	cats, _ := s.catalog.ListDefaultCategories(ctx)
	var aiStatus usecase.AIBackendStatus
	if r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true" {
		aiStatus = s.catalog.ForceInspectAIBackends(ctx)
	} else {
		aiStatus = s.catalog.InspectAIBackends(ctx)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"current_db_path":    s.catalog.CurrentDBPath(),
		"settings":           cfg,
		"prompt_profiles":    profiles,
		"media_roots":        roots,
		"default_categories": cats,
		"ai_status":          aiStatus,
	})
}

func (s *Server) handleAPIAIStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	force := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	var st usecase.AIBackendStatus
	if force {
		st = s.catalog.ForceInspectAIBackends(ctx)
	} else {
		cached := s.catalog.InspectAIBackends(ctx)
		// If cached status has not finished its first check, probe fresh
		if !cached.Checked {
			st = s.catalog.InspectAIBackendsFresh(ctx)
		} else {
			st = cached
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st)
}

type AIFrontendModel struct {
	Name          string   `json:"name"`
	Provider      string   `json:"provider"`
	ProviderID    string   `json:"provider_id"`
	Size          string   `json:"size"`
	Family        string   `json:"family"`
	Capabilities  []string `json:"capabilities"`
	Completion    bool     `json:"completion"`
	Vision        bool     `json:"vision"`
	Thinking      bool     `json:"thinking"`
	Embedding     bool     `json:"embedding"`
	ContextLength int      `json:"context_length"`
}

type AIFrontendProvider struct {
	ID      string            `json:"id"`
	Label   string            `json:"label"`
	Type    string            `json:"type"`
	BaseURL string            `json:"base_url"`
	APIKey  string            `json:"api_key"`
	Online  bool              `json:"online"`
	Version string            `json:"version,omitempty"`
	Error   string            `json:"error,omitempty"`
	Models  []AIFrontendModel `json:"models"`
}

type AIFrontendRoles struct {
	Vision           domain.AIRoleConfig `json:"vision"`
	Completion       domain.AIRoleConfig `json:"completion"`
	Embedding        domain.AIRoleConfig `json:"embedding"`
	EmbeddingEnabled bool                `json:"embedding_enabled"`
}

type AIFrontendConfig struct {
	Checked   bool                 `json:"checked"`
	Providers []AIFrontendProvider `json:"providers"`
	Roles     AIFrontendRoles      `json:"roles"`
}

func buildAIFrontendConfig(settings domain.AppSettings, aiStatus usecase.AIBackendStatus) AIFrontendConfig {
	provs := settings.EffectiveProviders()
	outProvs := make([]AIFrontendProvider, 0, len(provs))
	for _, p := range provs {
		maskedKey := ""
		if strings.TrimSpace(p.APIKey) != "" {
			maskedKey = "***"
		}
		fp := AIFrontendProvider{
			ID:      p.ID,
			Label:   p.Label,
			Type:    string(domain.NormalizeProviderType(p.Type)),
			BaseURL: p.BaseURL,
			APIKey:  maskedKey,
			Models:  []AIFrontendModel{},
		}
		if aiStatus.Providers != nil {
			if st, ok := aiStatus.Providers[p.ID]; ok {
				fp.Online = st.Online
				fp.Version = st.Version
				fp.Error = st.Error
				for _, m := range st.Models {
					caps := m.Capabilities
					if caps == nil {
						caps = []string{}
					}
					fp.Models = append(fp.Models, AIFrontendModel{
						Name:          m.Name,
						Provider:      string(m.Provider),
						ProviderID:    p.ID,
						Size:          m.ParameterSize,
						Family:        m.Family,
						Capabilities:  caps,
						Completion:    m.IsCompletionModel(),
						Vision:        m.HasVision || m.HasCapability("vision"),
						Thinking:      m.SupportsThinking(),
						Embedding:     m.HasEmbedding || m.HasCapability("embedding"),
						ContextLength: m.ContextLength,
					})
				}
			}
		}
		outProvs = append(outProvs, fp)
	}
	return AIFrontendConfig{
		Checked:   aiStatus.Checked,
		Providers: outProvs,
		Roles: AIFrontendRoles{
			Vision:           settings.GetVisionRole(),
			Completion:       settings.GetCompletionRole(),
			Embedding:        settings.GetEmbeddingRole(),
			EmbeddingEnabled: settings.EmbeddingEnabled,
		},
	}
}

func (s *Server) handleAPIProbeProvider(w http.ResponseWriter, r *http.Request) {
	var req domain.AIProvider
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid JSON payload"})
		return
	}
	req.BaseURL = strings.TrimSpace(req.BaseURL)
	if req.BaseURL == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "endpoint URL is required"})
		return
	}
	req.APIKey = strings.TrimSpace(req.APIKey)
	if req.ID != "" && (req.APIKey == "" || req.APIKey == "***") {
		if settings, err := s.catalog.GetSettings(r.Context()); err == nil {
			for _, p := range settings.EffectiveProviders() {
				if strings.EqualFold(strings.TrimSpace(p.ID), strings.TrimSpace(req.ID)) {
					req.APIKey = p.APIKey
					break
				}
			}
		}
	}
	st := s.catalog.ProbeProvider(r.Context(), req)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st)
}

func (s *Server) handleSwitchDB(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	newPath := strings.TrimSpace(r.FormValue("db_path"))
	if newPath == "" {
		http.Redirect(w, r, "/?tab=settings&section=db&notice=Database+path+cannot+be+empty", http.StatusSeeOther)
		return
	}
	if err := s.catalog.SwitchDatabase(r.Context(), newPath); err != nil {
		http.Redirect(w, r, "/?tab=settings&section=db&notice=Failed+to+switch+DB:+"+err.Error(), http.StatusSeeOther)
		return
	}
	s.catalog.InvalidateAICache()
	if r.FormValue("rescan") == "1" || r.FormValue("rescan") == "on" {
		s.scanner.StartScanAsync()
	}
	http.Redirect(w, r, "/?tab=settings&section=db&notice=Switched+active+global+database+to+"+newPath, http.StatusSeeOther)
}

func (s *Server) handleAddMediaRoot(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	path := strings.TrimSpace(r.FormValue("path"))
	label := strings.TrimSpace(r.FormValue("label"))
	if path != "" {
		log.Printf("[CATALOG] Adding media root folder: %s (label: %s)", path, label)
		_, _ = s.catalog.AddMediaRoot(r.Context(), path, label)
		s.scanner.StartScanAsync()
	}
	if r.Header.Get("Accept") == "application/json" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "added_and_scanning"})
		return
	}
	http.Redirect(w, r, "/?tab=settings&section=folders&notice=Media+folder+registered+and+scan+started", http.StatusSeeOther)
}

func (s *Server) handleDeleteMediaRoot(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if id > 0 {
		_ = s.catalog.DeleteMediaRoot(r.Context(), id)
	}
	http.Redirect(w, r, "/?tab=settings&section=folders&notice=Media+folder+removed+from+index", http.StatusSeeOther)
}

func (s *Server) handleUpsertDefaultCategory(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	name := strings.TrimSpace(r.FormValue("name"))
	facet := strings.TrimSpace(r.FormValue("facet"))
	color := strings.TrimSpace(r.FormValue("color"))
	subs := strings.TrimSpace(r.FormValue("subcategories"))
	if name != "" {
		_, _ = s.catalog.UpsertDefaultCategory(r.Context(), name, facet, color, subs)
	}
	http.Redirect(w, r, "/?tab=settings&section=categories&notice=Default+category+updated+and+synced+to+folder+manifests", http.StatusSeeOther)
}

func (s *Server) handleDeleteDefaultCategory(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if id > 0 {
		_ = s.catalog.DeleteDefaultCategory(r.Context(), id)
	}
	http.Redirect(w, r, "/?tab=settings&section=categories&notice=Default+category+deleted", http.StatusSeeOther)
}

func (s *Server) handleSetAssetCategory(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	assetID, _ := strconv.ParseInt(r.FormValue("asset_id"), 10, 64)
	cat := strings.TrimSpace(r.FormValue("category"))
	sub := strings.TrimSpace(r.FormValue("subcategory"))
	if assetID > 0 {
		_ = s.catalog.SetAssetCategory(r.Context(), assetID, cat, sub)
	}
	if ret := strings.TrimSpace(r.FormValue("return_url")); ret != "" && strings.HasPrefix(ret, "/") {
		http.Redirect(w, r, ret, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/?asset_id="+strconv.FormatInt(assetID, 10)+"&notice=Asset+classification+saved", http.StatusSeeOther)
}

func (s *Server) handleRateAsset(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_ = r.ParseForm()
	assetID, _ := strconv.ParseInt(r.FormValue("asset_id"), 10, 64)
	if assetID <= 0 {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	current, _ := s.catalog.GetAsset(ctx, assetID)
	rating := 0
	favorite := false
	if current != nil {
		rating = current.Rating
		favorite = current.Favorite
	}

	if rStr := strings.TrimSpace(r.FormValue("rating")); rStr != "" {
		if parsed, err := strconv.Atoi(rStr); err == nil {
			rating = parsed
		}
	}
	if fStr := strings.TrimSpace(r.FormValue("favorite")); fStr != "" {
		favorite = fStr == "1" || fStr == "true" || fStr == "on"
	} else if r.FormValue("toggle_favorite") == "1" {
		favorite = !favorite
	}

	_ = s.catalog.RateAsset(ctx, assetID, rating, favorite)

	if ret := strings.TrimSpace(r.FormValue("return_url")); ret != "" && strings.HasPrefix(ret, "/") {
		http.Redirect(w, r, ret, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/?asset_id="+strconv.FormatInt(assetID, 10)+"&notice=Score+and+favorite+saved", http.StatusSeeOther)
}

func (s *Server) handleDeleteAsset(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_ = r.ParseForm()
	assetID, _ := strconv.ParseInt(r.FormValue("asset_id"), 10, 64)
	if assetID <= 0 {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	nextID, _ := strconv.ParseInt(r.FormValue("next_id"), 10, 64)
	returnURL := strings.TrimSpace(r.FormValue("return_url"))

	err := s.catalog.DeleteAsset(ctx, assetID)
	if err != nil {
		log.Printf("Failed to delete asset %d: %v", assetID, err)
	}

	// JSON / AJAX client request
	if r.Header.Get("Accept") == "application/json" || r.Header.Get("X-Requested-With") == "XMLHttpRequest" {
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success":    true,
			"deleted_id": assetID,
			"next_id":    nextID,
		})
		return
	}

	if returnURL != "" && strings.HasPrefix(returnURL, "/") {
		http.Redirect(w, r, returnURL, http.StatusSeeOther)
		return
	}
	if nextID > 0 {
		http.Redirect(w, r, "/?asset_id="+strconv.FormatInt(nextID, 10)+"&notice=Media+deleted+successfully", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/?notice=Media+deleted+successfully", http.StatusSeeOther)
}

func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	current, _ := s.catalog.GetSettings(r.Context())
	defTarget := r.FormValue("default_target_generator")
	if defTarget == "" {
		defTarget = current.DefaultTargetGenerator
	}
	autoCaption := r.FormValue("auto_caption_on_scan") == "on" || r.FormValue("auto_caption_on_scan") == "true" || r.FormValue("auto_caption_on_scan") == "1"
	embeddingEnabled := r.FormValue("embedding_enabled") == "on" || r.FormValue("embedding_enabled") == "true" || r.FormValue("embedding_enabled") == "1"

	var cfg domain.AppSettings
	if r.Form.Has("providers_json") {
		var providers []domain.AIProvider
		rawProvJSON := strings.TrimSpace(r.FormValue("providers_json"))
		if rawProvJSON != "" {
			if err := json.Unmarshal([]byte(rawProvJSON), &providers); err != nil {
				providers = current.EffectiveProviders()
			}
		}
		if providers == nil {
			providers = []domain.AIProvider{}
		}
		existingKeys := make(map[string]string)
		for _, cp := range current.EffectiveProviders() {
			existingKeys[strings.ToLower(strings.TrimSpace(cp.ID))] = strings.TrimSpace(cp.APIKey)
		}
		for i := range providers {
			providers[i].ID = domain.SanitizeModelValue(providers[i].ID)
			providers[i].Label = strings.TrimSpace(providers[i].Label)
			providers[i].Type = domain.NormalizeProviderType(providers[i].Type)
			providers[i].BaseURL = strings.TrimSpace(providers[i].BaseURL)
			providers[i].APIKey = strings.TrimSpace(providers[i].APIKey)
			if providers[i].APIKey == "" || providers[i].APIKey == "***" {
				if oldKey, ok := existingKeys[strings.ToLower(providers[i].ID)]; ok {
					providers[i].APIKey = oldKey
				} else {
					providers[i].APIKey = ""
				}
			}
		}

		visionRole := domain.AIRoleConfig{
			ProviderID: domain.SanitizeModelValue(r.FormValue("vision_provider_id")),
			Model:      domain.SanitizeModelValue(r.FormValue("vision_model")),
			ThinkLevel: domain.SanitizeModelValue(r.FormValue("vision_think")),
		}
		completionRole := domain.AIRoleConfig{
			ProviderID: domain.SanitizeModelValue(r.FormValue("completion_provider_id")),
			Model:      domain.SanitizeModelValue(r.FormValue("completion_model")),
			ThinkLevel: domain.SanitizeModelValue(r.FormValue("completion_think")),
		}
		embeddingRole := domain.AIRoleConfig{
			ProviderID: domain.SanitizeModelValue(r.FormValue("embedding_provider_id")),
			Model:      domain.SanitizeModelValue(r.FormValue("embedding_model")),
		}

		cfg = domain.AppSettings{
			Providers:              providers,
			ProvidersConfigured:    true,
			VisionRole:             visionRole,
			CompletionRole:         completionRole,
			EmbeddingRole:          embeddingRole,
			DefaultTargetGenerator: defTarget,
			AutoCaptionOnScan:      autoCaption,
			EmbeddingEnabled:       embeddingEnabled,
		}
		cfg.Normalize()
	} else {
		ollamaEnabled := r.FormValue("ollama_enabled") == "on" || r.FormValue("ollama_enabled") == "true" || r.FormValue("ollama_enabled") == "1"
		openaiEnabled := r.FormValue("openai_enabled") == "on" || r.FormValue("openai_enabled") == "true" || r.FormValue("openai_enabled") == "1"

		ollamaBaseURL := strings.TrimSpace(r.FormValue("ollama_base_url"))
		if ollamaBaseURL == "" {
			ollamaBaseURL = current.OllamaBaseURL
		}
		openaiBaseURL := strings.TrimSpace(r.FormValue("openai_base_url"))
		if openaiBaseURL == "" {
			openaiBaseURL = strings.TrimSpace(r.FormValue("omlx_base_url"))
		}
		if openaiBaseURL == "" {
			openaiBaseURL = current.OpenAIBaseURL
		}
		openaiAPIKey := strings.TrimSpace(r.FormValue("openai_api_key"))
		if openaiAPIKey == "" {
			openaiAPIKey = strings.TrimSpace(r.FormValue("omlx_api_key"))
		}

		ollamaDefModel := domain.SanitizeModelValue(r.FormValue("ollama_default_model"))
		if ollamaDefModel == "" {
			ollamaDefModel = current.OllamaDefaultModel
		}
		ollamaDefThink := domain.SanitizeModelValue(r.FormValue("ollama_default_think"))
		if ollamaDefThink == "" {
			ollamaDefThink = "off"
		}

		openaiDefModel := domain.SanitizeModelValue(r.FormValue("openai_default_model"))
		if openaiDefModel == "" {
			openaiDefModel = current.OpenAIDefaultModel
		}
		openaiDefThink := domain.SanitizeModelValue(r.FormValue("openai_default_think"))
		if openaiDefThink == "" {
			openaiDefThink = "low"
		}

		remixDefProv := domain.AIProviderType(r.FormValue("remix_default_provider"))
		if remixDefProv == "" {
			remixDefProv = current.RemixDefaultProvider
		}
		if remixDefProv == "" {
			remixDefProv = domain.ProviderOllama
		}

		studioDefProv := domain.AIProviderType(r.FormValue("studio_default_provider"))
		if studioDefProv == "" {
			studioDefProv = current.StudioDefaultProvider
		}
		if studioDefProv == "" {
			studioDefProv = domain.ProviderOpenAI
		}

		embeddingProvider := domain.AIProviderType(r.FormValue("embedding_provider"))
		if embeddingProvider == "" {
			embeddingProvider = current.EmbeddingProvider
		}
		if embeddingProvider == "" {
			embeddingProvider = domain.ProviderOllama
		}
		embeddingModel := domain.SanitizeModelValue(r.FormValue("embedding_model"))
		if embeddingModel == "" && embeddingEnabled {
			embeddingModel = current.EmbeddingModel
			if embeddingModel == "" {
				embeddingModel = "embeddinggemma-2"
			}
		}

		cfg = domain.AppSettings{
			OllamaEnabled:          ollamaEnabled,
			OllamaBaseURL:          ollamaBaseURL,
			OllamaDefaultModel:     ollamaDefModel,
			OllamaDefaultThink:     ollamaDefThink,
			OpenAIEnabled:          openaiEnabled,
			OpenAIBaseURL:          openaiBaseURL,
			OpenAIAPIKey:           openaiAPIKey,
			OpenAIDefaultModel:     openaiDefModel,
			OpenAIDefaultThink:     openaiDefThink,
			RemixDefaultProvider:   remixDefProv,
			StudioDefaultProvider:  studioDefProv,
			DefaultTargetGenerator: defTarget,
			AutoCaptionOnScan:      autoCaption,
			EmbeddingEnabled:       embeddingEnabled,
			EmbeddingProvider:      embeddingProvider,
			EmbeddingModel:         embeddingModel,

			// Compatibility sync
			OMLXBaseURL:          openaiBaseURL,
			OMLXAPIKey:           openaiAPIKey,
			VisionProvider:       remixDefProv,
			VisionModel:          ollamaDefModel,
			VisionThink:          ollamaDefThink,
			Image2PromptProvider: remixDefProv,
			Image2PromptModel:    ollamaDefModel,
			Image2PromptThink:    ollamaDefThink,
			Text2PromptProvider:  studioDefProv,
			Text2PromptModel:     openaiDefModel,
			Text2PromptThink:     openaiDefThink,
		}
		cfg.Normalize()
	}

	_ = s.catalog.SaveSettings(r.Context(), cfg)
	s.catalog.InvalidateAICache()
	go func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = s.catalog.InspectAIBackendsFresh(bgCtx)
	}()
	http.Redirect(w, r, "/?tab=settings&section=providers&notice=Settings+saved+successfully", http.StatusSeeOther)
}

func (s *Server) handleUpsertProfile(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	p := &domain.PromptProfile{
		Slug:           r.FormValue("slug"),
		Name:           r.FormValue("name"),
		TargetModality: domain.MediaType(r.FormValue("target_modality")),
		Description:    r.FormValue("description"),
		SystemPrompt:   r.FormValue("system_prompt"),
	}
	if p.Name != "" && p.SystemPrompt != "" {
		_, _ = s.catalog.UpsertPromptProfile(r.Context(), p)
	}
	http.Redirect(w, r, "/?tab=settings&section=generators&gen="+p.Slug+"&notice=Generator+model+profile+saved", http.StatusSeeOther)
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if id > 0 {
		_ = s.catalog.DeletePromptProfile(r.Context(), id)
	}
	http.Redirect(w, r, "/?tab=settings&section=generators&notice=Generator+model+deleted", http.StatusSeeOther)
}

func (s *Server) handleUpsertLoRA(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	l := &domain.ModelLoRA{
		ProfileSlug:       r.FormValue("profile_slug"),
		Name:              r.FormValue("name"),
		SyntaxTag:         r.FormValue("syntax_tag"),
		TriggerWords:      r.FormValue("trigger_words"),
		RecommendedWeight: r.FormValue("recommended_weight"),
		Description:       r.FormValue("description"),
		UsageExamples:     r.FormValue("usage_examples"),
	}
	if l.ProfileSlug != "" && l.Name != "" {
		_, _ = s.catalog.UpsertModelLoRA(r.Context(), l)
	}
	http.Redirect(w, r, "/?tab=settings&section=generators&gen="+l.ProfileSlug+"&notice=LoRA+documentation+saved", http.StatusSeeOther)
}

func (s *Server) handleDeleteLoRA(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	genSlug := r.FormValue("profile_slug")
	if id > 0 {
		_ = s.catalog.DeleteModelLoRA(r.Context(), id)
	}
	http.Redirect(w, r, "/?tab=settings&section=generators&gen="+genSlug+"&notice=LoRA+deleted", http.StatusSeeOther)
}

func (s *Server) handleUpsertKnowledge(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	slug := strings.TrimSpace(r.FormValue("slug"))
	title := strings.TrimSpace(r.FormValue("title"))
	if slug == "" && title != "" {
		slug = strings.ToLower(strings.ReplaceAll(title, " ", "-"))
	}
	k := &domain.KnowledgeSnippet{
		Slug:        slug,
		Title:       title,
		Description: strings.TrimSpace(r.FormValue("description")),
		Content:     r.FormValue("content"),
	}
	if k.Title != "" && k.Content != "" {
		_, _ = s.catalog.UpsertKnowledgeSnippet(r.Context(), k)
	}
	http.Redirect(w, r, "/?tab=settings&section=knowledge&slug="+k.Slug+"&notice=Knowledge+snippet+saved", http.StatusSeeOther)
}

func (s *Server) handleDeleteKnowledge(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if id > 0 {
		_ = s.catalog.DeleteKnowledgeSnippet(r.Context(), id)
	}
	http.Redirect(w, r, "/?tab=settings&section=knowledge&notice=Knowledge+snippet+deleted", http.StatusSeeOther)
}

func parseLoRAIDs(vals []string) []int64 {
	var out []int64
	for _, v := range vals {
		if id, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && id > 0 {
			out = append(out, id)
		}
	}
	return out
}

func parseExecutionOverride(r *http.Request) domain.PromptExecutionOverride {
	var ov domain.PromptExecutionOverride
	route := domain.SanitizeModelValue(r.FormValue("override_route"))
	if route != "" {
		if parts := strings.SplitN(route, "|", 2); len(parts) == 2 {
			ov.ProviderID = domain.SanitizeModelValue(parts[0])
			ov.Provider = domain.AIProviderType(ov.ProviderID)
			ov.Model = domain.SanitizeModelValue(parts[1])
		} else {
			ov.Model = domain.SanitizeModelValue(route)
		}
	} else {
		provID := domain.SanitizeModelValue(r.FormValue("override_provider_id"))
		if provID == "" {
			provID = domain.SanitizeModelValue(r.FormValue("override_provider"))
		}
		ov.ProviderID = provID
		ov.Provider = domain.AIProviderType(provID)
		ov.Model = domain.SanitizeModelValue(r.FormValue("override_model"))
	}
	ov.ThinkLevel = domain.SanitizeModelValue(r.FormValue("override_think"))
	return ov
}

func (s *Server) handleImage2Prompt(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		_ = r.ParseForm()
	}
	assetID, _ := strconv.ParseInt(r.FormValue("asset_id"), 10, 64)
	profileSlug := r.FormValue("profile_slug")
	mode := r.FormValue("mode")
	originalCaption := r.FormValue("original_caption")
	hasOriginalCaption := r.Form.Has("original_caption")
	userHint := r.FormValue("user_hint")
	if userHint == "" {
		userHint = r.FormValue("concept")
	}
	loraIDs := parseLoRAIDs(r.Form["lora_id"])
	knowledgeIDs := parseLoRAIDs(r.Form["knowledge_id"])
	override := parseExecutionOverride(r)
	saveToAsset := r.FormValue("save_to_asset") == "1" || r.FormValue("save_to_asset") == "on"

	var frameImagePath string
	rawImagePayload := strings.TrimSpace(r.FormValue("attached_image_data"))
	if rawImagePayload == "" {
		rawImagePayload = strings.TrimSpace(r.FormValue("video_frame_data"))
	}
	if rawImagePayload != "" {
		if strings.HasPrefix(rawImagePayload, "data:image/") {
			frameImagePath = rawImagePayload
		} else {
			frameImagePath = "data:image/jpeg;base64," + rawImagePayload
		}
		log.Printf("[STUDIO] Attached image captured in memory (%d chars)", len(frameImagePath))
	}

	if frameImagePath == "" && r.MultipartForm != nil {
		if file, _, err := r.FormFile("attached_file"); err == nil && file != nil {
			defer file.Close()
			if buf, err := io.ReadAll(file); err == nil && len(buf) > 0 {
				mimeType := http.DetectContentType(buf)
				if !strings.HasPrefix(mimeType, "image/") {
					mimeType = "image/jpeg"
				}
				frameImagePath = fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(buf))
				log.Printf("[STUDIO] Uploaded file encoded in-memory (%d bytes, %s)", len(buf), mimeType)
			}
		}
	}

	if profileSlug != "" {
		_ = s.catalog.SetDefaultTargetGenerator(ctx, profileSlug)
	}

	var outPrompt string
	var durationSec float64
	var runErr error
	if hasOriginalCaption {
		outPrompt, durationSec, runErr = s.catalog.RunImage2PromptWithCaption(ctx, assetID, profileSlug, mode, originalCaption, userHint, loraIDs, knowledgeIDs, override, saveToAsset, frameImagePath)
	} else {
		outPrompt, durationSec, runErr = s.catalog.RunImage2Prompt(ctx, assetID, profileSlug, mode, userHint, loraIDs, knowledgeIDs, override, saveToAsset, frameImagePath)
	}

	isAJAX := r.Header.Get("X-Requested-With") == "XMLHttpRequest" || strings.Contains(r.Header.Get("Accept"), "application/json")
	if isAJAX {
		w.Header().Set("Content-Type", "application/json")
		if runErr != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status": "error",
				"error":  runErr.Error(),
			})
			return
		}

		cfg, _ := s.catalog.GetSettings(ctx)
		role := domain.AIRoleVision
		if strings.EqualFold(strings.TrimSpace(mode), "remix") {
			role = domain.AIRoleCompletion
		}
		route := s.catalog.ResolveRoleRoute(cfg, role, override)
		provLabel := route.ProviderLabel
		if provLabel == "" {
			provLabel = string(route.ProviderType)
		}

		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":           "ok",
			"asset_id":         assetID,
			"prompt":           outPrompt,
			"duration_sec":     durationSec,
			"target_profile":   profileSlug,
			"provider":         provLabel,
			"provider_id":      route.ProviderID,
			"provider_type":    route.ProviderType,
			"model":            route.Model,
			"think":            route.ThinkLevel,
			"mode":             mode,
			"original_caption": originalCaption,
			"input_concept":    userHint,
		})
		return
	}

	filter := parseCatalogFilter(r)
	page, _ := s.catalog.Query(ctx, filter)
	var selectedAsset *domain.MediaAsset
	var prevAssetID, nextAssetID int64
	var relatedAssets usecase.RelatedAssetsBundle
	if assetID > 0 {
		selectedAsset, _ = s.catalog.GetAsset(ctx, assetID)
		prevAssetID, nextAssetID, _ = s.catalog.GetAdjacentAssetIDs(ctx, assetID, filter)
		relatedAssets = s.catalog.GetRelatedAssets(ctx, selectedAsset)
		if !hasOriginalCaption && selectedAsset != nil {
			originalCaption = selectedAsset.Metadata.PositivePrompt
		}
	}
	settings, _ := s.catalog.GetSettings(ctx)
	profiles, _ := s.catalog.ListPromptProfiles(ctx)
	loras, _ := s.catalog.ListModelLoRAs(ctx, "")
	knowledgeSnippets, _ := s.catalog.ListKnowledgeSnippets(ctx)
	history, _ := s.catalog.ListGeneratedPrompts(ctx, 0, 30)
	aiStatus := s.catalog.InspectAIBackends(ctx)

	activeTab := "studio"
	if r.FormValue("source_tab") == "asset_detail" {
		activeTab = "asset_detail"
	}

	data := viewData{
		ActiveTab:           activeTab,
		MediaDir:            s.mediaDir,
		CurrentDBPath:       s.catalog.CurrentDBPath(),
		VisionEngineName:    s.visionEngineName,
		AdminUser:           s.currentAdmin(r),
		Filter:              filter,
		FilterQuery:         filter.QueryString(),
		Page:                page,
		SelectedAsset:       selectedAsset,
		PrevAssetID:         prevAssetID,
		NextAssetID:         nextAssetID,
		RelatedAssets:       relatedAssets,
		ScanReport:          s.scanner.LastReport(),
		ScanStatus:          s.scanner.Status(),
		Settings:            settings,
		PromptProfiles:      profiles,
		ModelLoRAs:          loras,
		KnowledgeSnippets:   knowledgeSnippets,
		GeneratedHistory:    history,
		AIStatus:              aiStatus,
		AIFrontendConfig:      buildAIFrontendConfig(settings, aiStatus),
		AIProviders:           settings.EffectiveProviders(),
		VisionRole:            settings.GetVisionRole(),
		CompletionRole:        settings.GetCompletionRole(),
		EmbeddingRole:         settings.GetEmbeddingRole(),
		AIResultPrompt:        outPrompt,
		AIOriginalCaption:     originalCaption,
		AIInputConcept:        userHint,
		AITargetProfile:       profileSlug,
		AIMode:                mode,
		AIOverrideProvider:    override.ProviderID,
		AIOverrideModel:       override.Model,
		AIOverrideThink:       override.ThinkLevel,
		AISelectedLoRAs:       loraIDs,
		AISelectedKnowledge:   knowledgeIDs,
		AIAttachedData:        frameImagePath,
		AIDurationSec:         durationSec,
	}
	if runErr != nil {
		data.AIResultError = runErr.Error()
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = s.tmpl.ExecuteTemplate(w, "catalog.html", data)
}

func (s *Server) handleText2Prompt(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_ = r.ParseForm()
	assetID, _ := strconv.ParseInt(r.FormValue("asset_id"), 10, 64)
	profileSlug := r.FormValue("profile_slug")
	concept := r.FormValue("concept")
	loraIDs := parseLoRAIDs(r.Form["lora_id"])
	knowledgeIDs := parseLoRAIDs(r.Form["knowledge_id"])
	override := parseExecutionOverride(r)

	if profileSlug != "" {
		_ = s.catalog.SetDefaultTargetGenerator(ctx, profileSlug)
	}

	outPrompt, durationSec, runErr := s.catalog.RunText2Prompt(ctx, concept, profileSlug, loraIDs, knowledgeIDs, override)

	filter := parseCatalogFilter(r)
	page, _ := s.catalog.Query(ctx, filter)
	settings, _ := s.catalog.GetSettings(ctx)
	profiles, _ := s.catalog.ListPromptProfiles(ctx)
	loras, _ := s.catalog.ListModelLoRAs(ctx, "")
	knowledgeSnippets, _ := s.catalog.ListKnowledgeSnippets(ctx)
	history, _ := s.catalog.ListGeneratedPrompts(ctx, 0, 30)
	aiStatus := s.catalog.InspectAIBackends(ctx)

	activeTab := "studio"
	var selectedAsset *domain.MediaAsset
	var relatedAssets usecase.RelatedAssetsBundle
	var prevAssetID, nextAssetID int64
	if assetID > 0 {
		selectedAsset, _ = s.catalog.GetAsset(ctx, assetID)
		relatedAssets = s.catalog.GetRelatedAssets(ctx, selectedAsset)
		prevAssetID, nextAssetID, _ = s.catalog.GetAdjacentAssetIDs(ctx, assetID, filter)
		activeTab = "asset_detail"
	}

	data := viewData{
		ActiveTab:           activeTab,
		MediaDir:            s.mediaDir,
		CurrentDBPath:       s.catalog.CurrentDBPath(),
		VisionEngineName:    s.visionEngineName,
		AdminUser:           s.currentAdmin(r),
		Filter:              filter,
		FilterQuery:         filter.QueryString(),
		Page:                page,
		SelectedAsset:       selectedAsset,
		PrevAssetID:         prevAssetID,
		NextAssetID:         nextAssetID,
		RelatedAssets:       relatedAssets,
		ScanReport:          s.scanner.LastReport(),
		ScanStatus:          s.scanner.Status(),
		Settings:            settings,
		PromptProfiles:      profiles,
		ModelLoRAs:          loras,
		KnowledgeSnippets:   knowledgeSnippets,
		GeneratedHistory:    history,
		AIStatus:            aiStatus,
		AIFrontendConfig:    buildAIFrontendConfig(settings, aiStatus),
		AIProviders:         settings.EffectiveProviders(),
		VisionRole:          settings.GetVisionRole(),
		CompletionRole:      settings.GetCompletionRole(),
		EmbeddingRole:       settings.GetEmbeddingRole(),
		AIResultPrompt:      outPrompt,
		AIInputConcept:      concept,
		AITargetProfile:     profileSlug,
		AIMode:              "remix",
		AIOverrideProvider:  override.ProviderID,
		AIOverrideModel:     override.Model,
		AIOverrideThink:     override.ThinkLevel,
		AISelectedLoRAs:     loraIDs,
		AISelectedKnowledge: knowledgeIDs,
		AIDurationSec:       durationSec,
	}
	if runErr != nil {
		data.AIResultError = runErr.Error()
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = s.tmpl.ExecuteTemplate(w, "catalog.html", data)
}

func (s *Server) handleListPromptHistory(w http.ResponseWriter, r *http.Request) {
	limit := 30
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			if n < 1 {
				limit = 1
			} else if n > 100 {
				limit = 100
			} else {
				limit = n
			}
		}
	}

	items, err := s.catalog.ListGeneratedPrompts(r.Context(), 0, limit)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	type historyItemDTO struct {
		ID          int64   `json:"id"`
		AssetID     int64   `json:"asset_id"`
		Target      string  `json:"target"`
		Input       string  `json:"input"`
		Output      string  `json:"output"`
		Provider    string  `json:"provider"`
		Model       string  `json:"model"`
		DurationSec float64 `json:"duration_sec"`
		CreatedAt   string  `json:"created_at"`
	}
	out := make([]historyItemDTO, 0, len(items))
	for _, it := range items {
		var aID int64
		if it.AssetID != nil {
			aID = *it.AssetID
		}
		createdStr := ""
		if !it.CreatedAt.IsZero() {
			createdStr = it.CreatedAt.Format("2006-01-02 15:04")
		}
		out = append(out, historyItemDTO{
			ID:          it.ID,
			AssetID:     aID,
			Target:      it.TargetProfileSlug,
			Input:       it.SceneDirection,
			Output:      it.OutputPrompt,
			Provider:    string(it.Provider),
			Model:       it.ModelName,
			DurationSec: it.DurationSec,
			CreatedAt:   createdStr,
		})
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) handleClearPrompts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_ = r.ParseForm()
	assetID, _ := strconv.ParseInt(r.FormValue("asset_id"), 10, 64)
	all := r.FormValue("all") == "1" || r.FormValue("all") == "true" || assetID == 0
	if all {
		assetID = 0
	}
	if err := s.catalog.ClearGeneratedPrompts(ctx, assetID); err != nil {
		http.Error(w, "Failed to clear prompt history: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if r.Header.Get("Accept") == "application/json" || strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		return
	}
	http.Redirect(w, r, "/?tab=studio&notice=Prompt+history+cleared", http.StatusSeeOther)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	user := r.FormValue("username")
	pass := r.FormValue("password")

	token, err := s.auth.Authenticate(r.Context(), user, pass)
	if err != nil {
		http.Redirect(w, r, "/?tab=login&error=1", http.StatusSeeOther)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "dc_admin_session",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:   "dc_admin_session",
		Value:  "",
		Path:   "/",
		MaxAge: -1,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	log.Printf("[CATALOG] Folder rescan triggered")
	s.scanner.StartScanAsync()
	if r.Header.Get("Accept") == "application/json" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "started"})
		return
	}
	referer := r.Header.Get("Referer")
	if referer == "" {
		referer = "/"
	}
	http.Redirect(w, r, referer, http.StatusSeeOther)
}

func (s *Server) handleScanStatus(w http.ResponseWriter, r *http.Request) {
	st := s.scanner.Status()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st)
}

func (s *Server) handleScanReextractMissing(w http.ResponseWriter, r *http.Request) {
	log.Printf("[CATALOG] Re-extracting missing metadata triggered")
	s.scanner.StartReextractMissingMetadataAsync()
	if r.Header.Get("Accept") == "application/json" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "started"})
		return
	}
	referer := r.Header.Get("Referer")
	if referer == "" {
		referer = "/?tab=settings"
	}
	http.Redirect(w, r, referer, http.StatusSeeOther)
}

func (s *Server) handleScanReextractAll(w http.ResponseWriter, r *http.Request) {
	log.Printf("[CATALOG] Full metadata re-extraction triggered")
	s.scanner.StartReextractAllMetadataAsync()
	if r.Header.Get("Accept") == "application/json" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "started"})
		return
	}
	referer := r.Header.Get("Referer")
	if referer == "" {
		referer = "/?tab=settings"
	}
	http.Redirect(w, r, referer, http.StatusSeeOther)
}

func (s *Server) handleScanFaces(w http.ResponseWriter, r *http.Request) {
	log.Printf("[CATALOG] Face detection scan triggered")
	s.scanner.StartFaceScanAsync()
	if r.Header.Get("Accept") == "application/json" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "started"})
		return
	}
	referer := r.Header.Get("Referer")
	if referer == "" {
		referer = "/?face_mode=1"
	}
	http.Redirect(w, r, referer, http.StatusSeeOther)
}

func (s *Server) handleClusterFaces(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	threshold := 0.50
	if thStr := r.FormValue("threshold"); thStr != "" {
		if val, err := strconv.ParseFloat(thStr, 64); err == nil && val > 0 {
			threshold = val
		}
	}
	count, err := s.scanner.ClusterDetectedFaces(r.Context(), threshold)
	if r.Header.Get("Accept") == "application/json" {
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "ok", "clusters": count})
		return
	}
	referer := r.Header.Get("Referer")
	if referer == "" {
		referer = "/?face_mode=1"
	}
	http.Redirect(w, r, referer, http.StatusSeeOther)
}

func (s *Server) handleRenameFaceCluster(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	oldLabel := r.FormValue("old_label")
	newLabel := r.FormValue("new_name")
	err := s.catalog.RenameFaceCluster(r.Context(), oldLabel, newLabel)
	if r.Header.Get("Accept") == "application/json" {
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "ok"})
		return
	}
	referer := r.Header.Get("Referer")
	if referer == "" || strings.Contains(referer, "cluster=") {
		referer = "/?face_mode=1&cluster=" + url.QueryEscape(newLabel)
	}
	http.Redirect(w, r, referer, http.StatusSeeOther)
}

func (s *Server) handleDetachFace(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	faceID, _ := strconv.ParseInt(r.FormValue("face_id"), 10, 64)
	if faceID > 0 {
		_ = s.catalog.DetachFaceFromCluster(r.Context(), faceID)
	}
	if r.Header.Get("Accept") == "application/json" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "ok"})
		return
	}
	referer := r.Header.Get("Referer")
	if referer == "" {
		referer = "/?face_mode=1"
	}
	http.Redirect(w, r, referer, http.StatusSeeOther)
}

func (s *Server) handleScanAssetFaces(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	assetID, _ := strconv.ParseInt(r.FormValue("asset_id"), 10, 64)
	if assetID > 0 {
		count, err := s.scanner.ScanAssetFaces(r.Context(), assetID)
		if r.Header.Get("Accept") == "application/json" {
			w.Header().Set("Content-Type", "application/json")
			if err != nil {
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "ok", "faces_found": count})
			return
		}
	}
	referer := r.Header.Get("Referer")
	if referer == "" {
		referer = "/"
	}
	http.Redirect(w, r, referer, http.StatusSeeOther)
}

func (s *Server) handleAddTag(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	assetID, _ := strconv.ParseInt(r.FormValue("asset_id"), 10, 64)
	name := r.FormValue("name")
	facet := r.FormValue("facet")
	if assetID > 0 && name != "" {
		_ = s.catalog.AddTagToAsset(r.Context(), assetID, name, facet)
	}
	if ret := strings.TrimSpace(r.FormValue("return_url")); ret != "" && strings.HasPrefix(ret, "/") {
		http.Redirect(w, r, ret, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/?asset_id="+strconv.FormatInt(assetID, 10), http.StatusSeeOther)
}

func (s *Server) handleRemoveTag(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	assetID, _ := strconv.ParseInt(r.FormValue("asset_id"), 10, 64)
	tagID, _ := strconv.ParseInt(r.FormValue("tag_id"), 10, 64)
	if assetID > 0 && tagID > 0 {
		_ = s.catalog.RemoveTagFromAsset(r.Context(), assetID, tagID)
	}
	http.Redirect(w, r, "/?asset_id="+strconv.FormatInt(assetID, 10)+"&notice=Tag+removed", http.StatusSeeOther)
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	name := r.FormValue("name")
	category := r.FormValue("category")
	desc := r.FormValue("description")
	if name != "" {
		_, _ = s.catalog.CreateGroup(r.Context(), name, category, desc, 0)
	}
	http.Redirect(w, r, "/?tab=collections", http.StatusSeeOther)
}

func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	ctx := r.Context()
	var id int64
	var name, desc string

	if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		var req struct {
			ID          int64  `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if json.NewDecoder(r.Body).Decode(&req) == nil {
			id = req.ID
			name = req.Name
			desc = req.Description
		}
	} else {
		id, _ = strconv.ParseInt(r.FormValue("id"), 10, 64)
		name = r.FormValue("name")
		desc = r.FormValue("description")
	}

	name = strings.TrimSpace(name)
	desc = strings.TrimSpace(desc)
	if id > 0 && name != "" {
		_ = s.catalog.UpdateGroup(ctx, id, name, desc)
	}

	if strings.Contains(r.Header.Get("Accept"), "application/json") || strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		return
	}
	http.Redirect(w, r, "/?tab=collections&notice=Collection+updated", http.StatusSeeOther)
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	ctx := r.Context()
	var id int64

	if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		var req struct {
			ID int64 `json:"id"`
		}
		if json.NewDecoder(r.Body).Decode(&req) == nil {
			id = req.ID
		}
	} else {
		id, _ = strconv.ParseInt(r.FormValue("id"), 10, 64)
	}

	if id > 0 {
		_ = s.catalog.DeleteGroup(ctx, id)
	}

	if strings.Contains(r.Header.Get("Accept"), "application/json") || strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		return
	}
	http.Redirect(w, r, "/?tab=collections&notice=Collection+deleted", http.StatusSeeOther)
}

func (s *Server) handleAttachGroup(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	assetID, _ := strconv.ParseInt(r.FormValue("asset_id"), 10, 64)
	groupID, _ := strconv.ParseInt(r.FormValue("group_id"), 10, 64)
	if assetID > 0 && groupID > 0 {
		_ = s.catalog.AssignAssetToGroup(r.Context(), groupID, assetID)
	}
	http.Redirect(w, r, "/?asset_id="+strconv.FormatInt(assetID, 10)+"&notice=Added+to+collection", http.StatusSeeOther)
}

func (s *Server) handleDetachGroup(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	assetID, _ := strconv.ParseInt(r.FormValue("asset_id"), 10, 64)
	groupID, _ := strconv.ParseInt(r.FormValue("group_id"), 10, 64)
	if assetID > 0 && groupID > 0 {
		_ = s.catalog.RemoveAssetFromGroup(r.Context(), groupID, assetID)
	}
	http.Redirect(w, r, "/?asset_id="+strconv.FormatInt(assetID, 10)+"&notice=Removed+from+collection", http.StatusSeeOther)
}

func (s *Server) currentAdmin(r *http.Request) string {
	c, err := r.Cookie("dc_admin_session")
	if err != nil {
		return "admin (default)"
	}
	if user, ok := s.auth.VerifyToken(c.Value); ok {
		return user
	}
	return "admin (default)"
}

func hasExplicitFilterParams(q url.Values) bool {
	return q.Has("root_id") || q.Has("category") || q.Has("subcategory") ||
		q.Has("favorites") || q.Has("min_rating") || q.Has("trigger") ||
		q.Has("engine") || q.Has("model") || q.Has("media_type") ||
		q.Has("group_id") || q.Has("tag") ||
		q.Has("q") || q.Has("sort") || q.Has("face_mode") || q.Has("cluster")
}

func parseCatalogFilterFromValues(q url.Values) domain.CatalogFilter {
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	perPage, _ := strconv.Atoi(q.Get("per_page"))
	if perPage < 1 {
		perPage = 50
	}
	var rootIDs []int64
	for _, rStr := range q["root_id"] {
		if id, err := strconv.ParseInt(strings.TrimSpace(rStr), 10, 64); err == nil && id > 0 {
			rootIDs = append(rootIDs, id)
		}
	}
	rootID, _ := strconv.ParseInt(q.Get("root_id"), 10, 64)
	if rootID == 0 && len(rootIDs) > 0 {
		rootID = rootIDs[0]
	}

	var categories []string
	for _, cStr := range q["category"] {
		cTrim := strings.TrimSpace(cStr)
		if cTrim != "" {
			categories = append(categories, cTrim)
		}
	}
	category := strings.TrimSpace(q.Get("category"))
	if category == "" && len(categories) > 0 {
		category = categories[0]
	}

	groupID, _ := strconv.ParseInt(q.Get("group_id"), 10, 64)
	minRating, _ := strconv.Atoi(q.Get("min_rating"))
	favoritesOnly := q.Get("favorites") == "1" || q.Get("favorites") == "true" || q.Get("favorites") == "on"
	faceMode := q.Get("face_mode") == "1" || q.Get("face_mode") == "true"
	cluster := strings.TrimSpace(q.Get("cluster"))
	mediaType := strings.ToLower(strings.TrimSpace(q.Get("media_type")))
	if mediaType != string(domain.MediaTypeImage) && mediaType != string(domain.MediaTypeVideo) {
		mediaType = ""
	}

	return domain.CatalogFilter{
		Query:         q.Get("q"),
		Trigger:       q.Get("trigger"),
		RootID:        rootID,
		RootIDs:       rootIDs,
		Category:      category,
		Categories:    categories,
		Subcategory:   q.Get("subcategory"),
		MinRating:     minRating,
		FavoritesOnly: favoritesOnly,
		Engine:        q.Get("engine"),
		ModelName:     q.Get("model"),
		MediaType:     mediaType,
		GroupID:       groupID,
		TagNames:      q["tag"],
		FaceMode:      faceMode,
		Cluster:       cluster,
		SortBy:        q.Get("sort"),
		Page:          page,
		PerPage:       perPage,
	}
}

func parseCatalogFilter(r *http.Request) domain.CatalogFilter {
	q := r.URL.Query()
	if !hasExplicitFilterParams(q) {
		if c, err := r.Cookie("dc_catalog_filter"); err == nil && strings.TrimSpace(c.Value) != "" {
			if cookieVals, err := url.ParseQuery(c.Value); err == nil && len(cookieVals) > 0 {
				cookieVals.Del("face_mode")
				cookieVals.Del("cluster")
				f := parseCatalogFilterFromValues(cookieVals)
				if q.Has("page") {
					if p, _ := strconv.Atoi(q.Get("page")); p > 0 {
						f.Page = p
					}
				}
				if q.Has("per_page") {
					if pp, _ := strconv.Atoi(q.Get("per_page")); pp > 0 {
						f.PerPage = pp
					}
				}
				return f
			}
		}
	}
	return parseCatalogFilterFromValues(q)
}

// Scene Director & Composition HTTP handlers

func (s *Server) handleSaveComposition(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	ctx := r.Context()

	var comp domain.StudioComposition
	if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		if err := json.NewDecoder(r.Body).Decode(&comp); err != nil {
			http.Error(w, "Invalid JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
	} else {
		id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
		comp.ID = id
		comp.Name = strings.TrimSpace(r.FormValue("name"))
		comp.Description = strings.TrimSpace(r.FormValue("description"))
		comp.SceneJSON = r.FormValue("scene_json")
		comp.ThumbnailData = r.FormValue("thumbnail_data")
		comp.PromptOutput = r.FormValue("prompt_output")
	}

	if comp.Name == "" {
		comp.Name = "Untitled Scene"
	}

	id, err := s.catalog.SaveStudioComposition(ctx, &comp)
	if err != nil {
		if strings.Contains(r.Header.Get("Accept"), "application/json") || strings.Contains(r.Header.Get("Content-Type"), "application/json") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
			return
		}
		http.Redirect(w, r, "/?tab=director&notice=Error+saving+composition:+"+err.Error(), http.StatusSeeOther)
		return
	}

	if strings.Contains(r.Header.Get("Accept"), "application/json") || strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status": "ok",
			"id":     id,
			"name":   comp.Name,
		})
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/?tab=director&composition_id=%d&notice=Scene+composition+saved+successfully", id), http.StatusSeeOther)
}

func (s *Server) handleDeleteComposition(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if id <= 0 {
		var req struct {
			ID int64 `json:"id"`
		}
		if json.NewDecoder(r.Body).Decode(&req) == nil {
			id = req.ID
		}
	}
	if id > 0 {
		_ = s.catalog.DeleteStudioComposition(ctx, id)
	}

	if strings.Contains(r.Header.Get("Accept"), "application/json") || strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		return
	}
	http.Redirect(w, r, "/?tab=director&notice=Scene+composition+deleted", http.StatusSeeOther)
}

func (s *Server) handleListCompositions(w http.ResponseWriter, r *http.Request) {
	comps, err := s.catalog.ListStudioCompositions(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if comps == nil {
		comps = []domain.StudioComposition{}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(comps)
}

func (s *Server) handleGetComposition(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimPrefix(r.URL.Path, "/api/compositions/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	comp, err := s.catalog.GetStudioComposition(r.Context(), id)
	if err != nil || comp == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(comp)
}

func (s *Server) handleSynthesizeScene(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	ctx := r.Context()

	var sceneJSON, canvasImageData, targetProfile, userHint string
	var loraIDs, knowledgeIDs []int64
	var override domain.PromptExecutionOverride

	if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		var req struct {
			SceneJSON       string   `json:"scene_json"`
			CanvasImageData string   `json:"canvas_image_data"`
			TargetProfile   string   `json:"target_profile"`
			UserHint        string   `json:"user_hint"`
			LoRAIDs         []int64  `json:"lora_ids"`
			KnowledgeIDs    []int64  `json:"knowledge_ids"`
			ProviderID      string   `json:"provider_id"`
			Provider        string   `json:"provider"`
			Model           string   `json:"model"`
			ThinkLevel      string   `json:"think_level"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			sceneJSON = req.SceneJSON
			canvasImageData = req.CanvasImageData
			targetProfile = req.TargetProfile
			userHint = req.UserHint
			loraIDs = req.LoRAIDs
			knowledgeIDs = req.KnowledgeIDs
			provID := domain.SanitizeModelValue(req.ProviderID)
			if provID == "" {
				provID = domain.SanitizeModelValue(req.Provider)
			}
			override = domain.PromptExecutionOverride{
				ProviderID: provID,
				Provider:   domain.AIProviderType(provID),
				Model:      domain.SanitizeModelValue(req.Model),
				ThinkLevel: domain.SanitizeModelValue(req.ThinkLevel),
			}
		}
	} else {
		sceneJSON = r.FormValue("scene_json")
		canvasImageData = r.FormValue("canvas_image_data")
		targetProfile = r.FormValue("target_profile")
		userHint = r.FormValue("user_hint")
		loraIDs = parseLoRAIDs(r.Form["lora_id"])
		knowledgeIDs = parseLoRAIDs(r.Form["knowledge_id"])
		override = parseExecutionOverride(r)
	}

	canvasImage := strings.TrimSpace(canvasImageData)
	if canvasImage != "" {
		log.Printf("[SCENE] Canvas capture processed in memory (%d chars)", len(canvasImage))
	}

	if targetProfile != "" {
		_ = s.catalog.SetDefaultTargetGenerator(ctx, targetProfile)
	}

	manifest, prompt, durationSec, err := s.catalog.SynthesizeScenePrompt(ctx, sceneJSON, targetProfile, userHint, loraIDs, knowledgeIDs, override, canvasImage)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":   "error",
			"error":    err.Error(),
			"manifest": manifest,
		})
		return
	}

	cfg, _ := s.catalog.GetSettings(ctx)
	route := s.catalog.ResolveRoleRoute(cfg, domain.AIRoleCompletion, override)
	provLabel := route.ProviderLabel
	if provLabel == "" {
		provLabel = string(route.ProviderType)
	}

	effectiveTarget := targetProfile
	if effectiveTarget == "" {
		effectiveTarget = cfg.DefaultTargetGenerator
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":         "ok",
		"manifest":       manifest,
		"prompt":         prompt,
		"target_profile": effectiveTarget,
		"duration_sec":   durationSec,
		"provider":      provLabel,
		"provider_id":   route.ProviderID,
		"provider_type": route.ProviderType,
		"model":         route.Model,
		"think":         route.ThinkLevel,
		"used_vision":   canvasImage != "",
	})
}

func (s *Server) handleImageToScene(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var imageData, userHint, targetRatio string
	var canvasW, canvasH float64
	var override domain.PromptExecutionOverride

	contentType := r.Header.Get("Content-Type")
	if strings.Contains(contentType, "application/json") {
		var req struct {
			ImageData    string  `json:"image_data"`
			UserHint     string  `json:"user_hint"`
			ProviderID   string  `json:"provider_id"`
			Provider     string  `json:"provider"`
			Model        string  `json:"model"`
			ThinkLevel   string  `json:"think_level"`
			AspectRatio  string  `json:"aspect_ratio"`
			CanvasWidth  float64 `json:"canvas_width"`
			CanvasHeight float64 `json:"canvas_height"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			imageData = req.ImageData
			userHint = req.UserHint
			targetRatio = strings.TrimSpace(req.AspectRatio)
			canvasW = req.CanvasWidth
			canvasH = req.CanvasHeight
			provID := domain.SanitizeModelValue(req.ProviderID)
			if provID == "" {
				provID = domain.SanitizeModelValue(req.Provider)
			}
			override = domain.PromptExecutionOverride{
				ProviderID: provID,
				Provider:   domain.AIProviderType(provID),
				Model:      domain.SanitizeModelValue(req.Model),
				ThinkLevel: domain.SanitizeModelValue(req.ThinkLevel),
			}
		}
	} else if strings.Contains(contentType, "multipart/form-data") {
		if err := r.ParseMultipartForm(32 << 20); err == nil {
			userHint = r.FormValue("user_hint")
			targetRatio = strings.TrimSpace(r.FormValue("aspect_ratio"))
			if cw, err := strconv.ParseFloat(r.FormValue("canvas_width"), 64); err == nil {
				canvasW = cw
			}
			if ch, err := strconv.ParseFloat(r.FormValue("canvas_height"), 64); err == nil {
				canvasH = ch
			}
			override = parseExecutionOverride(r)
			file, header, err := r.FormFile("image_file")
			if err == nil {
				defer file.Close()
				buf, _ := io.ReadAll(file)
				mimeType := header.Header.Get("Content-Type")
				if mimeType == "" {
					mimeType = "image/png"
				}
				imageData = fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(buf))
			} else {
				imageData = r.FormValue("image_data")
			}
		}
	} else {
		_ = r.ParseForm()
		imageData = r.FormValue("image_data")
		userHint = r.FormValue("user_hint")
		targetRatio = strings.TrimSpace(r.FormValue("aspect_ratio"))
		if cw, err := strconv.ParseFloat(r.FormValue("canvas_width"), 64); err == nil {
			canvasW = cw
		}
		if ch, err := strconv.ParseFloat(r.FormValue("canvas_height"), 64); err == nil {
			canvasH = ch
		}
		override = parseExecutionOverride(r)
	}

	imageData = strings.TrimSpace(imageData)
	if imageData == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status": "error",
			"error":  "no image data provided",
		})
		return
	}

	sceneJSON, scene, err := s.catalog.ImageToScene(ctx, imageData, userHint, targetRatio, canvasW, canvasH, override)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status": "error",
			"error":  err.Error(),
		})
		return
	}

	cfg, _ := s.catalog.GetSettings(ctx)
	route := s.catalog.ResolveRoleRoute(cfg, domain.AIRoleVision, override)
	provLabel := route.ProviderLabel
	if provLabel == "" {
		provLabel = string(route.ProviderType)
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":        "ok",
		"scene_json":    sceneJSON,
		"scene":         scene,
		"provider":      provLabel,
		"provider_id":   route.ProviderID,
		"provider_type": route.ProviderType,
		"model":         route.Model,
		"think":         route.ThinkLevel,
	})
}

func (s *Server) handleListPoses(w http.ResponseWriter, r *http.Request) {
	poses, err := s.catalog.ListStudioPoses(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(poses)
}

func (s *Server) handleSavePose(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	ctx := r.Context()

	var pose domain.StudioPose
	if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		_ = json.NewDecoder(r.Body).Decode(&pose)
	} else {
		id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
		pose.ID = id
		pose.Name = strings.TrimSpace(r.FormValue("name"))
		pose.Category = strings.TrimSpace(r.FormValue("category"))
		pose.PoseJSON = strings.TrimSpace(r.FormValue("pose_json"))
		pose.Description = strings.TrimSpace(r.FormValue("description"))
	}

	if pose.Name == "" {
		http.Error(w, "Pose name is required", http.StatusBadRequest)
		return
	}
	if pose.Category == "" {
		pose.Category = "Custom"
	}

	id, err := s.catalog.UpsertStudioPose(ctx, &pose)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "ok", "id": id, "name": pose.Name})
}

func (s *Server) handleDeletePose(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if id <= 0 {
		var req struct {
			ID int64 `json:"id"`
		}
		if json.NewDecoder(r.Body).Decode(&req) == nil {
			id = req.ID
		}
	}
	if id > 0 {
		_ = s.catalog.DeleteStudioPose(ctx, id)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *Server) handleDownloadAssetWorkflow(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimSpace(r.PathValue("id"))
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "invalid asset id", http.StatusBadRequest)
		return
	}

	wf, err := s.catalog.GetAssetWorkflowByID(r.Context(), id)
	if err != nil || wf == nil || strings.TrimSpace(wf.JSON) == "" {
		http.Error(w, "workflow not found for this asset", http.StatusNotFound)
		return
	}

	fileName := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(wf.FileName, `"`, ""), "\r", ""), "\n", "")
	if fileName == "" {
		fileName = fmt.Sprintf("asset_%d_workflow.json", id)
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fileName))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, wf.JSON)
}
