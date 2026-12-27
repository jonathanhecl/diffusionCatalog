package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/metadata"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/storage/sqlite"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/vision"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/web"
	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
	"github.com/jonathanhecl/diffusionCatalog/internal/usecase"
)

func TestSimplifiedLLMSettingsWorkflow(t *testing.T) {
	server, repo, _, _ := setupTestServer(t)
	handler := server.Handler()
	ctx := context.Background()

	// 1. Initial settings inspection
	initial, err := repo.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings error: %v", err)
	}
	if len(initial.EffectiveProviders()) < 2 {
		t.Errorf("expected at least 2 default synthesized providers, got %d", len(initial.EffectiveProviders()))
	}

	// 2. Submit new multi-provider + 3-role settings (3 providers assigned to separate roles)
	providersPayload := `[
		{"id":"ollama-local","label":"Ollama Local","type":"ollama","base_url":"http://192.168.1.100:11434","api_key":""},
		{"id":"omlx-studio","label":"Mac Mini oMLX","type":"openai","base_url":"http://192.168.1.100:8000","api_key":"test-secret-key"},
		{"id":"ollama-embed","label":"Ollama Embed","type":"ollama","base_url":"http://192.168.1.105:11434","api_key":"emb-secret"}
	]`
	form := url.Values{
		"providers_json":           {providersPayload},
		"vision_provider_id":       {"ollama-local"},
		"vision_model":             {"qwen2.5-vl:7b"},
		"vision_think":             {"low"},
		"completion_provider_id":   {"omlx-studio"},
		"completion_model":         {"SuperQwen3.8-27b-vision"},
		"completion_think":         {"medium"},
		"embedding_enabled":        {"1"},
		"embedding_provider_id":    {"ollama-embed"},
		"embedding_model":          {"embeddinggemma-2"},
		"default_target_generator": {"flux"},
	}

	reqSave := httptest.NewRequest("POST", "/admin/settings/save", strings.NewReader(form.Encode()))
	reqSave.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	wSave := httptest.NewRecorder()
	handler.ServeHTTP(wSave, reqSave)

	if wSave.Code != http.StatusSeeOther {
		t.Fatalf("expected redirect 303 after save, got %d", wSave.Code)
	}

	// 3. Verify settings persisted in repository
	saved, err := repo.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings after save error: %v", err)
	}
	if len(saved.Providers) != 3 {
		t.Fatalf("expected 3 saved providers, got %d", len(saved.Providers))
	}

	vis := saved.ResolveRole(domain.AIRoleVision)
	if vis.ProviderID != "ollama-local" || vis.BaseURL != "http://192.168.1.100:11434" || vis.Model != "qwen2.5-vl:7b" || vis.ThinkLevel != "low" {
		t.Errorf("unexpected vision role resolution: %+v", vis)
	}

	comp := saved.ResolveRole(domain.AIRoleCompletion)
	if comp.ProviderID != "omlx-studio" || comp.BaseURL != "http://192.168.1.100:8000" || comp.APIKey != "test-secret-key" || comp.Model != "SuperQwen3.8-27b-vision" || comp.ThinkLevel != "medium" {
		t.Errorf("unexpected completion role resolution: %+v", comp)
	}

	emb := saved.ResolveEmbeddingRoute()
	if !saved.EmbeddingEnabled || emb.ProviderID != "ollama-embed" || emb.BaseURL != "http://192.168.1.105:11434" || emb.APIKey != "emb-secret" || emb.Model != "embeddinggemma-2" {
		t.Errorf("unexpected embedding role resolution: %+v", emb)
	}

	// 4. Verify unified helper methods (Vision = Remix, Completion = Studio)
	remixProv, remixMod, remixThk := saved.GetRemixDefaults()
	if remixProv != domain.ProviderOllama || remixMod != "qwen2.5-vl:7b" || remixThk != "low" {
		t.Errorf("unexpected RemixDefaults: %v, %v, %v", remixProv, remixMod, remixThk)
	}
	studioProv, studioMod, studioThk := saved.GetStudioDefaults()
	if studioProv != domain.ProviderOpenAI || studioMod != "SuperQwen3.8-27b-vision" || studioThk != "medium" {
		t.Errorf("unexpected StudioDefaults: %v, %v, %v", studioProv, studioMod, studioThk)
	}

	// 5. Verify Settings view rendering has multi-provider + 3-role UI and NO separate Remix/Studio default provider controls
	reqView := httptest.NewRequest("GET", "/?tab=settings", nil)
	wView := httptest.NewRecorder()
	handler.ServeHTTP(wView, reqView)

	if wView.Code != http.StatusOK {
		t.Fatalf("expected status 200 on settings view, got %d", wView.Code)
	}
	body := wView.Body.String()
	for _, want := range []string{
		"1. Configured AI Providers",
		"2. Role Model Assignments",
		"Vision Role",
		"Completion (Text) Role",
		"Embedding Role",
		`id="roleVisionProvider"`,
		`id="roleCompletionProvider"`,
		`id="roleEmbeddingProvider"`,
		"Ollama Local",
		"Mac Mini oMLX",
		"Ollama Embed",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("expected %q in settings view", want)
		}
	}
	if strings.Contains(body, `name="remix_default_provider"`) || strings.Contains(body, `name="studio_default_provider"`) {
		t.Errorf("expected legacy separate remix_default_provider / studio_default_provider selects to be removed")
	}
	if strings.Contains(body, "test-secret-key") || strings.Contains(body, "emb-secret") {
		t.Errorf("expected provider API keys to be masked in settings view")
	}
	if !strings.Contains(body, "***") {
		t.Errorf("expected masked API key placeholder *** in settings view")
	}

	// 6. Re-saving with masked *** keys must preserve stored secrets.
	maskedPayload := strings.ReplaceAll(providersPayload, "test-secret-key", "***")
	maskedPayload = strings.ReplaceAll(maskedPayload, "emb-secret", "***")
	formMasked := url.Values{}
	for k, v := range form {
		formMasked[k] = append([]string(nil), v...)
	}
	formMasked.Set("providers_json", maskedPayload)
	reqMasked := httptest.NewRequest("POST", "/admin/settings/save", strings.NewReader(formMasked.Encode()))
	reqMasked.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	wMasked := httptest.NewRecorder()
	handler.ServeHTTP(wMasked, reqMasked)
	if wMasked.Code != http.StatusSeeOther {
		t.Fatalf("expected redirect 303 after masked save, got %d", wMasked.Code)
	}
	savedMasked, err := repo.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings after masked save error: %v", err)
	}
	if got := savedMasked.ResolveRole(domain.AIRoleCompletion).APIKey; got != "test-secret-key" {
		t.Errorf("expected masked save to preserve completion API key, got %q", got)
	}
	if got := savedMasked.ResolveEmbeddingRoute().APIKey; got != "emb-secret" {
		t.Errorf("expected masked save to preserve embedding API key, got %q", got)
	}
}

func TestAPIProbeProvider(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, "cache")
	db, err := sqlite.Open(ctx, filepath.Join(tmpDir, "probe.db"))
	if err != nil {
		t.Fatalf("sqlite.Open error: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	authSvc, _ := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, metadata.NewExtractor(), vision.NewNoopEngine())
	catalogSvc := usecase.NewCatalogService(mediaDir, repo, &modelFilterTestOllamaMock{})
	server, err := web.NewServer(mediaDir, cacheDir, "noop", catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("web.NewServer error: %v", err)
	}
	handler := server.Handler()

	// Empty base_url -> 400
	reqBad := httptest.NewRequest("POST", "/api/v1/ai-providers/probe", strings.NewReader(`{"label":"Empty","type":"ollama","base_url":""}`))
	reqBad.Header.Set("Content-Type", "application/json")
	wBad := httptest.NewRecorder()
	handler.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty base_url, got %d", wBad.Code)
	}

	// Valid probe -> 200 JSON with models
	reqOK := httptest.NewRequest("POST", "/api/v1/ai-providers/probe", strings.NewReader(`{"id":"custom-ollama","label":"Custom Ollama","type":"ollama","base_url":"http://127.0.0.1:11434"}`))
	reqOK.Header.Set("Content-Type", "application/json")
	wOK := httptest.NewRecorder()
	handler.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid probe, got %d", wOK.Code)
	}
	var resp struct {
		ProviderID string                   `json:"provider_id"`
		Online     bool                     `json:"online"`
		Models     []domain.OllamaModelInfo `json:"models"`
	}
	if err := json.NewDecoder(wOK.Body).Decode(&resp); err != nil {
		t.Fatalf("failed decoding probe JSON: %v", err)
	}
	if resp.ProviderID != "custom-ollama" || !resp.Online || len(resp.Models) != 5 {
		t.Errorf("unexpected probe response: %+v", resp)
	}
}

func TestSettingsVerticalNavbarAndSystemPrompts(t *testing.T) {
	server, repo, _, _ := setupTestServer(t)
	handler := server.Handler()
	ctx := context.Background()

	// 1. /?tab=generators redirects directly to /?tab=settings&section=generators
	reqGen := httptest.NewRequest("GET", "/?tab=generators&gen=flux", nil)
	wGen := httptest.NewRecorder()
	handler.ServeHTTP(wGen, reqGen)
	if wGen.Code != http.StatusFound {
		t.Fatalf("expected redirect 302 from /?tab=generators, got %d", wGen.Code)
	}
	loc := wGen.Header().Get("Location")
	if !strings.Contains(loc, "tab=settings") || !strings.Contains(loc, "section=generators") {
		t.Errorf("expected location to redirect to tab=settings&section=generators, got %q", loc)
	}

	// 2. /?tab=settings renders vertical navigation sidebar
	reqSettings := httptest.NewRequest("GET", "/?tab=settings", nil)
	wSettings := httptest.NewRecorder()
	handler.ServeHTTP(wSettings, reqSettings)
	if wSettings.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for /?tab=settings, got %d", wSettings.Code)
	}
	settingsBody := wSettings.Body.String()
	if !strings.Contains(settingsBody, "AI &amp; ROUTING") {
		t.Errorf("expected 'AI & ROUTING' in settings vertical navbar")
	}
	if !strings.Contains(settingsBody, "SYSTEM PROMPTS") {
		t.Errorf("expected 'SYSTEM PROMPTS' in settings vertical navbar")
	}
	if !strings.Contains(settingsBody, "STORAGE &amp; DATA") {
		t.Errorf("expected 'STORAGE & DATA' in settings vertical navbar")
	}
	if !strings.Contains(settingsBody, "+ Add New System Prompt") {
		t.Errorf("expected '+ Add New System Prompt' in settings vertical navbar")
	}

	// 3. Upsert a new system prompt profile
	formProfile := url.Values{
		"slug":            {"wan21"},
		"name":            {"Wan 2.1 Video"},
		"target_modality": {"video"},
		"description":     {"Wan video diffusion model family"},
		"system_prompt":   {"You are an expert prompt engineer for Wan 2.1 video generation."},
	}
	reqUpsert := httptest.NewRequest("POST", "/admin/profiles/upsert", strings.NewReader(formProfile.Encode()))
	reqUpsert.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	wUpsert := httptest.NewRecorder()
	handler.ServeHTTP(wUpsert, reqUpsert)
	if wUpsert.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect after profile upsert, got %d", wUpsert.Code)
	}
	upsertLoc := wUpsert.Header().Get("Location")
	if !strings.Contains(upsertLoc, "tab=settings") || !strings.Contains(upsertLoc, "section=generators") || !strings.Contains(upsertLoc, "gen=wan21") {
		t.Errorf("expected upsert redirect to settings generators section, got %q", upsertLoc)
	}

	// 4. Verify persisted in DB
	prof, err := repo.GetPromptProfileBySlug(ctx, "wan21")
	if err != nil || prof == nil {
		t.Fatalf("expected profile wan21 to exist in repo, err: %v", err)
	}
	if prof.SystemPrompt != "You are an expert prompt engineer for Wan 2.1 video generation." {
		t.Errorf("unexpected system prompt: %q", prof.SystemPrompt)
	}

	// 5. GET /?tab=settings&section=generators&gen=wan21 renders system prompt and file loader button
	reqGenView := httptest.NewRequest("GET", "/?tab=settings&section=generators&gen=wan21", nil)
	wGenView := httptest.NewRecorder()
	handler.ServeHTTP(wGenView, reqGenView)
	if wGenView.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for generators view in settings, got %d", wGenView.Code)
	}
	genViewBody := wGenView.Body.String()
	if !strings.Contains(genViewBody, "Wan 2.1 Video") {
		t.Errorf("expected 'Wan 2.1 Video' in view body")
	}
	if !strings.Contains(genViewBody, "Load from .txt / .md") {
		t.Errorf("expected 'Load from .txt / .md' button in system prompt editor")
	}
	if !strings.Contains(genViewBody, "You are an expert prompt engineer for Wan 2.1 video generation.") {
		t.Errorf("expected system prompt content in textarea")
	}
}

func TestModelNameQuoteSanitization(t *testing.T) {
	server, repo, _, _ := setupTestServer(t)
	handler := server.Handler()
	ctx := context.Background()

	// 1. Save settings with quotes around default model names
	form := url.Values{
		"ollama_enabled":           {"1"},
		"ollama_base_url":          {"http://mac-mini.local:11434"},
		"ollama_default_model":     {`"huggingface.co/grumd0/Nemotron-3.5-Bolt-E4B-Heretic-GGUF:Q4_K_M"`},
		"ollama_default_think":     {"off"},
		"openai_enabled":           {"1"},
		"openai_base_url":          {"http://mac-mini.local:8000"},
		"openai_default_model":     {`"bonsai-2-27b"`},
		"openai_default_think":     {"low"},
		"remix_default_provider":   {"ollama"},
		"studio_default_provider":  {"openai"},
		"default_target_generator": {"flux"},
	}

	reqSave := httptest.NewRequest("POST", "/admin/settings/save", strings.NewReader(form.Encode()))
	reqSave.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	wSave := httptest.NewRecorder()
	handler.ServeHTTP(wSave, reqSave)

	if wSave.Code != http.StatusSeeOther {
		t.Fatalf("expected redirect 303 after save, got %d", wSave.Code)
	}

	saved, err := repo.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings error: %v", err)
	}
	if saved.OllamaDefaultModel != "huggingface.co/grumd0/Nemotron-3.5-Bolt-E4B-Heretic-GGUF:Q4_K_M" {
		t.Errorf("expected sanitized model without quotes, got: %q", saved.OllamaDefaultModel)
	}
	if saved.OpenAIDefaultModel != "bonsai-2-27b" {
		t.Errorf("expected sanitized model without quotes, got: %q", saved.OpenAIDefaultModel)
	}

	// 2. Verify rendered JS in catalog.html doesn't contain double escaped quotes
	reqView := httptest.NewRequest("GET", "/?tab=director", nil)
	wView := httptest.NewRecorder()
	handler.ServeHTTP(wView, reqView)

	if wView.Code != http.StatusOK {
		t.Fatalf("expected status 200 on director view, got %d", wView.Code)
	}
	body := wView.Body.String()
	// Must NOT contain escaped quotes in string literals like: defaultModel: "\"bonsai-2-27b\""
	if strings.Contains(body, `defaultModel: "\"`) || strings.Contains(body, `name: "\"`) {
		t.Errorf("catalog.html contains double-quoted/escaped model names in JS config")
	}
}

func TestStudioAttachedImageClientSessionStorage(t *testing.T) {
	server, _, _, _ := setupTestServer(t)
	handler := server.Handler()

	reqView := httptest.NewRequest("GET", "/?tab=studio", nil)
	wView := httptest.NewRecorder()
	handler.ServeHTTP(wView, reqView)

	if wView.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on studio view, got %d", wView.Code)
	}
	body := wView.Body.String()
	if !strings.Contains(body, "sessionStorage.setItem('dc_studio_attached_image'") {
		t.Errorf("expected sessionStorage caching for attached image in studio")
	}
	if !strings.Contains(body, "restoreStudioAttachedImage") {
		t.Errorf("expected restoreStudioAttachedImage function in studio")
	}
	if !strings.Contains(body, "removeStudioAttachedImage") {
		t.Errorf("expected removeStudioAttachedImage function in studio")
	}
}

func TestDirectorNewPosesPresetsRendering(t *testing.T) {
	server, _, _, _ := setupTestServer(t)
	handler := server.Handler()

	reqView := httptest.NewRequest("GET", "/?tab=director", nil)
	wView := httptest.NewRecorder()
	handler.ServeHTTP(wView, reqView)

	if wView.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on director view, got %d", wView.Code)
	}
	body := wView.Body.String()

	expectedSubstrings := []string{
		`data-subtype="marker"`,
		"Body Feature",
		"propRoleSelect",
		"propFeatureControls",
		"propBodyPartInput",
		`data-subtype="person"`,
		`data-subtype="quadruped"`,
		`data-subtype="vehicle"`,
		`data-subtype="architecture"`,
		`data-subtype="furniture"`,
		`data-subtype="nature"`,
		`data-subtype="object"`,
		"QUADRUPEDS",
		"btnPoseTabBiped",
		"btnPoseTabQuadruped",
		"quickPoseGridFront",
		"quickPoseGridQuadrupedFront",
		"3D Scene Director",
		`id="director3dMount"`,
		`id="btnModeObject"`,
		`id="btnModePose"`,
		`id="btnToggleTranslucent"`,
		`id="btnToggleStudioTheme"`,
		`id="btnToggleGrid"`,
		`id="camLensSelect"`,
		`id="charSpeciesInput"`,
		`id="propSpecificTypeInput"`,
		`id="charAgeGroup"`,
		`data-age-group="kids"`,
		`data-age-group="senior"`,
		`id="charHeightInput"`,
		`id="charPhysiqueInput"`,
		`id="propFramingBadge"`,
		"Camera Distance (Live 3D):",
		`<textarea id="noteTextInput"`,
		`<textarea id="directorUserHint"`,
	}

	for _, substr := range expectedSubstrings {
		if !strings.Contains(body, substr) {
			t.Errorf("expected director view to contain %q, but not found", substr)
		}
	}

	// Ensure no duplicate closing block or syntax error around updateSpatialManifest
	if strings.Contains(body, "viewer.textContent = manifest.trim();\n  }\n    if (lights.length)") {
		t.Errorf("found duplicate corrupted updateSpatialManifest closure")
	}
}

func TestDirectorPoseGalleryAndModalClosing(t *testing.T) {
	server, _, _, _ := setupTestServer(t)
	handler := server.Handler()

	reqView := httptest.NewRequest("GET", "/?tab=director", nil)
	wView := httptest.NewRecorder()
	handler.ServeHTTP(wView, reqView)
	if wView.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on director view, got %d", wView.Code)
	}
	body := wView.Body.String()

	modalIDs := []string{
		"scenesModal",
		"imageToSceneModal",
		"poseSaveModal",
		"poseGalleryModal",
	}
	for _, id := range modalIDs {
		needle := `id="` + id + `" class="director-modal"`
		if !strings.Contains(body, needle) {
			t.Errorf("expected modal %q to have class director-modal (missing %q)", id, needle)
		}
	}

	categoryCounts := []string{
		"pose-count-all",
		"pose-count-standing",
		"pose-count-kneeling",
		"pose-count-sitting",
		"pose-count-lying",
		"pose-count-sports",
		"pose-count-couple",
		"pose-count-aerial",
		"pose-count-action",
		"pose-count-quadruped",
		"pose-count-custom",
	}
	for _, spanID := range categoryCounts {
		needle := `id="` + spanID + `"`
		if !strings.Contains(body, needle) {
			t.Errorf("expected pose gallery count span %q in director HTML", spanID)
		}
	}

	reqJS := httptest.NewRequest("GET", "/static/js/director3d/director3d.js", nil)
	wJS := httptest.NewRecorder()
	handler.ServeHTTP(wJS, reqJS)
	if wJS.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for director3d.js, got %d", wJS.Code)
	}
	jsBody := wJS.Body.String()
	if strings.Contains(jsBody, `div[style*="position:fixed"]`) {
		t.Errorf("director3d.js still contains broken position:fixed substring selector")
	}
	for _, token := range []string{"director-modal", "Escape", "createPose3DThumbnailSVG", "normalizePoseCategory"} {
		if !strings.Contains(jsBody, token) {
			t.Errorf("expected director3d.js to contain %q", token)
		}
	}
}

func TestDirectorSynthesizerMatchesPromptStudioFeedback(t *testing.T) {
	server, _, _, _ := setupTestServer(t)
	handler := server.Handler()

	reqView := httptest.NewRequest("GET", "/?tab=director", nil)
	wView := httptest.NewRecorder()
	handler.ServeHTTP(wView, reqView)
	if wView.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on director view, got %d", wView.Code)
	}
	body := wView.Body.String()
	for _, token := range []string{
		`id="directorOutputContainer"`,
		`id="directorPromptTokensBadge"`,
		`window.notifyGenerationFinished`,
	} {
		if !strings.Contains(body, token) {
			t.Errorf("expected director HTML to contain %q", token)
		}
	}

	reqJS := httptest.NewRequest("GET", "/static/js/director3d/director3d.js", nil)
	wJS := httptest.NewRecorder()
	handler.ServeHTTP(wJS, reqJS)
	if wJS.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for director3d.js, got %d", wJS.Code)
	}
	jsBody := wJS.Body.String()
	for _, token := range []string{
		"#2e1065",
		"#9333ea",
		"#052e24",
		"#10b981",
		"directorPromptTokensBadge",
		"window.notifyGenerationFinished",
	} {
		if !strings.Contains(jsBody, token) {
			t.Errorf("expected director3d.js to contain %q", token)
		}
	}
}

func TestKnowledgeBaseSettingsAndTokenBudgetLifecycle(t *testing.T) {
	server, repo, _, _ := setupTestServer(t)
	handler := server.Handler()
	ctx := context.Background()

	// 1. GET /?tab=settings renders KNOWLEDGE BASE in vertical sidebar
	reqSettings := httptest.NewRequest("GET", "/?tab=settings", nil)
	wSettings := httptest.NewRecorder()
	handler.ServeHTTP(wSettings, reqSettings)
	if wSettings.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for settings, got %d", wSettings.Code)
	}
	settingsBody := wSettings.Body.String()
	if !strings.Contains(settingsBody, "KNOWLEDGE BASE") {
		t.Errorf("expected 'KNOWLEDGE BASE' in settings vertical navbar")
	}
	if !strings.Contains(settingsBody, "+ Add New Knowledge") {
		t.Errorf("expected '+ Add New Knowledge' in settings vertical navbar")
	}

	// 2. Upsert a new knowledge snippet
	formKnowledge := url.Values{
		"slug":        {"anamorphic-optics"},
		"title":       {"Anamorphic Optics & Flares"},
		"description": {"Oval bokeh and streak flare rules"},
		"content":     {"Ensure subtle horizontal cyan streaks and oval bokeh across all specular highlights."},
	}
	reqUpsert := httptest.NewRequest("POST", "/admin/knowledge/upsert", strings.NewReader(formKnowledge.Encode()))
	reqUpsert.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	wUpsert := httptest.NewRecorder()
	handler.ServeHTTP(wUpsert, reqUpsert)
	if wUpsert.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect after knowledge upsert, got %d", wUpsert.Code)
	}
	upsertLoc := wUpsert.Header().Get("Location")
	if !strings.Contains(upsertLoc, "section=knowledge") || !strings.Contains(upsertLoc, "slug=anamorphic-optics") {
		t.Errorf("expected upsert redirect to knowledge section, got %q", upsertLoc)
	}

	// 3. Verify in DB
	snippets, err := repo.ListKnowledgeSnippets(ctx)
	if err != nil {
		t.Fatalf("failed to list knowledge snippets: %v", err)
	}
	var found *domain.KnowledgeSnippet
	for i := range snippets {
		if snippets[i].Slug == "anamorphic-optics" {
			found = &snippets[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected anamorphic-optics to be saved in DB")
	}
	if found.Title != "Anamorphic Optics & Flares" {
		t.Errorf("expected title 'Anamorphic Optics & Flares', got %q", found.Title)
	}

	// 4. GET /?tab=settings&section=knowledge&slug=anamorphic-optics renders knowledge content & token count badge
	reqView := httptest.NewRequest("GET", "/?tab=settings&section=knowledge&slug=anamorphic-optics", nil)
	wView := httptest.NewRecorder()
	handler.ServeHTTP(wView, reqView)
	if wView.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for knowledge view, got %d", wView.Code)
	}
	viewBody := wView.Body.String()
	if !strings.Contains(viewBody, "Anamorphic Optics &amp; Flares") && !strings.Contains(viewBody, "Anamorphic Optics & Flares") {
		t.Errorf("expected knowledge title in view body")
	}
	if !strings.Contains(viewBody, "Ensure subtle horizontal cyan streaks and oval bokeh") {
		t.Errorf("expected knowledge content in textarea")
	}
	if !strings.Contains(viewBody, "Load from .txt / .md") {
		t.Errorf("expected 'Load from .txt / .md' file picker button")
	}

	// 5. GET /?tab=studio renders knowledge chips and Context Weight budget bar
	reqStudio := httptest.NewRequest("GET", "/?tab=studio", nil)
	wStudio := httptest.NewRecorder()
	handler.ServeHTTP(wStudio, reqStudio)
	if wStudio.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for studio, got %d", wStudio.Code)
	}
	studioBody := wStudio.Body.String()
	if !strings.Contains(studioBody, "Contextual Knowledge &amp; Directives") && !strings.Contains(studioBody, "Incorporate Contextual Knowledge") {
		t.Errorf("expected contextual knowledge section in studio")
	}
	if !strings.Contains(studioBody, "Anamorphic Optics &amp; Flares") && !strings.Contains(studioBody, "Anamorphic Optics & Flares") {
		t.Errorf("expected knowledge chip in studio")
	}
	if !strings.Contains(studioBody, "studio-context-budget-bar") {
		t.Errorf("expected studio context budget bar")
	}

	// 6. Delete knowledge snippet
	formDel := url.Values{"id": {strconv.FormatInt(found.ID, 10)}}
	reqDel := httptest.NewRequest("POST", "/admin/knowledge/delete", strings.NewReader(formDel.Encode()))
	reqDel.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	wDel := httptest.NewRecorder()
	handler.ServeHTTP(wDel, reqDel)
	if wDel.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect after delete, got %d", wDel.Code)
	}
	delSnippet, _ := repo.GetKnowledgeSnippetByID(ctx, found.ID)
	if delSnippet != nil {
		t.Errorf("expected deleted snippet to be nil")
	}
}
