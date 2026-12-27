package usecase

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/metadata"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/storage/sqlite"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/vision"
	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
)

func TestEndToEndSeedScanAndCatalogQuery(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, ".cache")
	dbPath := filepath.Join(tmpDir, "test_catalog.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)

	authSvc, err := NewAuthService(ctx, repo, "admin", "admin123")
	if err != nil {
		t.Fatalf("failed to bootstrap default admin: %v", err)
	}
	token, err := authSvc.Authenticate(ctx, "admin", "admin123")
	if err != nil || token == "" {
		t.Fatalf("expected default admin login to succeed, got err=%v", err)
	}

	extractor := metadata.NewExtractor()
	scannerSvc := NewScannerService(mediaDir, cacheDir, repo, extractor, vision.NewNoopEngine())
	catalogSvc := NewCatalogService(mediaDir, repo, nil)

	if err := SeedDemoFolderIfEmpty(ctx, mediaDir, cacheDir, repo, scannerSvc); err != nil {
		t.Fatalf("failed to seed demo folder: %v", err)
	}

	// Verify seeded Settings and Generator System Prompt Profiles (flux, krea2, moss, minimaxh3, sdxl)
	settings, err := catalogSvc.GetSettings(ctx)
	if err != nil {
		t.Fatalf("failed to get settings: %v", err)
	}
	if settings.DefaultTargetGenerator != "flux" {
		t.Errorf("expected default generator 'flux', got %q", settings.DefaultTargetGenerator)
	}

	profiles, err := catalogSvc.ListPromptProfiles(ctx)
	if err != nil {
		t.Fatalf("failed to list prompt profiles: %v", err)
	}
	if len(profiles) < 6 {
		t.Fatalf("expected at least 6 seeded generator profiles (flux, krea2, qwen-image, moss, minimaxh3, sdxl), got %d", len(profiles))
	}

	loras, err := catalogSvc.ListModelLoRAs(ctx, "")
	if err != nil {
		t.Fatalf("failed to list model LoRAs: %v", err)
	}
	if len(loras) < 4 {
		t.Fatalf("expected at least 4 seeded model-specific LoRAs, got %d", len(loras))
	}
	ctxBlock := catalogSvc.buildLoRAContextBlock(ctx, loras[0].ProfileSlug, []int64{loras[0].ID})
	if ctxBlock == "" {
		t.Errorf("expected non-empty LoRA context block for prompt synthesis")
	}

	knowledgeSnippets, err := catalogSvc.ListKnowledgeSnippets(ctx)
	if err != nil {
		t.Fatalf("failed to list knowledge snippets: %v", err)
	}
	if len(knowledgeSnippets) < 3 {
		t.Fatalf("expected at least 3 seeded knowledge snippets, got %d", len(knowledgeSnippets))
	}
	kBlock := catalogSvc.buildKnowledgeContextBlock(ctx, []int64{knowledgeSnippets[0].ID})
	if kBlock == "" {
		t.Errorf("expected non-empty knowledge context block")
	}

	page, err := catalogSvc.Query(ctx, domain.CatalogFilter{PerPage: 50})
	if err != nil {
		t.Fatalf("failed to query catalog: %v", err)
	}
	if page.TotalCount != 6 {
		t.Fatalf("expected 6 seeded diffusion assets, got %d", page.TotalCount)
	}
	if len(page.Groups) != 3 {
		t.Fatalf("expected 3 auto-indexed folder groups, got %d", len(page.Groups))
	}

	// Verify Face Explorer mode: clusters view when Cluster == ""
	facePage, err := catalogSvc.Query(ctx, domain.CatalogFilter{FaceMode: true, PerPage: 50})
	if err != nil {
		t.Fatalf("failed to query face explorer mode: %v", err)
	}
	if len(facePage.FaceClusters) != 3 {
		t.Fatalf("expected 3 face identity clusters, got %d", len(facePage.FaceClusters))
	}
	if facePage.FaceClusters[0].BestCropPath == "" {
		t.Fatalf("expected BestCropPath to be populated for face cluster")
	}

	// Verify specific cluster drilldown
	clusterDetail, err := catalogSvc.Query(ctx, domain.CatalogFilter{FaceMode: true, Cluster: facePage.FaceClusters[0].Label, PerPage: 50})
	if err != nil {
		t.Fatalf("failed to query specific face cluster: %v", err)
	}
	if clusterDetail.TotalCount != 2 {
		t.Fatalf("expected 2 extracted face crops for cluster %s, got %d", facePage.FaceClusters[0].Label, clusterDetail.TotalCount)
	}
}

type mockOllamaProvider struct {
	lastCall         string
	analyzeResponse  string
	imageEmpty       bool
	imageResponse    string
	lastSystemPrompt string
	lastUserPrompt   string
}

func (m *mockOllamaProvider) CheckStatus(ctx context.Context, baseURL string) (string, bool) {
	return "1.0", true
}
func (m *mockOllamaProvider) ListModels(ctx context.Context, baseURL string) ([]domain.OllamaModelInfo, error) {
	return nil, nil
}
func (m *mockOllamaProvider) CheckOMLXStatus(ctx context.Context, baseURL, apiKey string) (bool, int) {
	return false, 0
}
func (m *mockOllamaProvider) ListOMLXModels(ctx context.Context, baseURL, apiKey string) ([]domain.OllamaModelInfo, error) {
	return nil, nil
}
func (m *mockOllamaProvider) ImageToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, absImagePath, userHint, thinkLevel string) (string, error) {
	m.lastCall = "ImageToPrompt"
	m.lastSystemPrompt = systemPrompt
	m.lastUserPrompt = userHint
	if m.imageEmpty {
		return "", nil
	}
	if m.imageResponse != "" {
		return m.imageResponse, nil
	}
	return "vision prompt", nil
}
func (m *mockOllamaProvider) ImagesToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt string, imageSources []string, userHint, thinkLevel string) (string, error) {
	m.lastCall = "ImageToPrompt"
	m.lastSystemPrompt = systemPrompt
	m.lastUserPrompt = userHint
	return "vision prompt", nil
}
func (m *mockOllamaProvider) TextToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, inputConcept, thinkLevel string) (string, error) {
	m.lastCall = "TextToPrompt"
	m.lastSystemPrompt = systemPrompt
	m.lastUserPrompt = inputConcept
	return "remix text prompt", nil
}
func (m *mockOllamaProvider) AnalyzeImage(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, imageSource, userPrompt, thinkLevel string) (string, error) {
	m.lastCall = "AnalyzeImage"
	m.lastSystemPrompt = systemPrompt
	m.lastUserPrompt = userPrompt
	if m.analyzeResponse != "" {
		return m.analyzeResponse, nil
	}
	return `{"aspectRatio":"16:9","canvasWidth":1024,"canvasHeight":576,"elements":[{"id":"el_1","type":"character","name":"Hero","x":500,"y":300,"poseName":"Standing Idle"}]}`, nil
}
func (m *mockOllamaProvider) AnalyzeImages(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt string, imageSources []string, userPrompt, thinkLevel string) (string, error) {
	m.lastCall = "AnalyzeImages"
	return "", nil
}
func (m *mockOllamaProvider) EmbedText(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, text string) ([]float32, error) {
	return nil, nil
}
func (m *mockOllamaProvider) EmbedImage(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model string, imageBytes []byte) ([]float32, error) {
	return nil, nil
}

func TestRemixAndVisionOperationModeAndTargetGeneratorPersistence(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, ".cache")
	dbPath := filepath.Join(tmpDir, "test_remix.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	mockOllama := &mockOllamaProvider{}
	catalogSvc := NewCatalogService(mediaDir, repo, mockOllama)

	// 1. Verify SetDefaultTargetGenerator persists target generator across calls
	if err := catalogSvc.SetDefaultTargetGenerator(ctx, "krea2"); err != nil {
		t.Fatalf("failed to set default target generator: %v", err)
	}
	settings, err := catalogSvc.GetSettings(ctx)
	if err != nil {
		t.Fatalf("failed to get settings: %v", err)
	}
	if settings.DefaultTargetGenerator != "krea2" {
		t.Errorf("expected default target generator 'krea2', got %q", settings.DefaultTargetGenerator)
	}

	// 2. Insert test asset
	rootID, _ := repo.UpsertMediaRoot(ctx, &domain.MediaRoot{Path: mediaDir, Label: "TestRoot"})
	assetID, err := repo.UpsertAsset(ctx, &domain.MediaAsset{
		RootID:    rootID,
		RelPath:   "test_video.mp4",
		FileName:  "test_video.mp4",
		MediaType: domain.MediaTypeVideo,
		Metadata: domain.GenerationParams{
			PositivePrompt: "cyberpunk skyline",
		},
	})
	if err != nil {
		t.Fatalf("failed to insert asset: %v", err)
	}

	// 3. Test mode == "remix" on a video asset: MUST use TextToPrompt, NOT ImageToPrompt
	out, _, err := catalogSvc.RunImage2Prompt(ctx, assetID, "flux", "remix", "make it neon", nil, nil, domain.PromptExecutionOverride{}, false, "")
	if err != nil {
		t.Fatalf("RunImage2Prompt remix mode failed: %v", err)
	}
	if out != "remix text prompt" {
		t.Errorf("unexpected output: %q", out)
	}
	if mockOllama.lastCall != "TextToPrompt" {
		t.Errorf("expected mode 'remix' to call TextToPrompt, got %q", mockOllama.lastCall)
	}

	// 4. Test mode == "vision" on an attached frame: MUST use ImageToPrompt
	outVision, _, err := catalogSvc.RunImage2Prompt(ctx, assetID, "flux", "vision", "inspect visual details", nil, nil, domain.PromptExecutionOverride{}, false, filepath.Join(cacheDir, "fake_frame.jpg"))
	if err != nil {
		t.Fatalf("RunImage2Prompt vision mode failed: %v", err)
	}
	if outVision != "vision prompt" {
		t.Errorf("unexpected output: %q", outVision)
	}
	if mockOllama.lastCall != "ImageToPrompt" {
		t.Errorf("expected mode 'vision' to call ImageToPrompt, got %q", mockOllama.lastCall)
	}
}

func TestImage2PromptCaptionFallbackForCaptionModels(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_caption_fallback.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	mockOllama := &mockOllamaProvider{imageEmpty: true, analyzeResponse: "a detailed caption"}
	catalogSvc := NewCatalogService(filepath.Join(tmpDir, "media"), repo, mockOllama)

	out, _, err := catalogSvc.RunImage2Prompt(ctx, 0, "flux", "vision", "", nil, nil, domain.PromptExecutionOverride{}, false, filepath.Join(tmpDir, "frame.jpg"))
	if err != nil {
		t.Fatalf("RunImage2Prompt with empty model output failed: %v", err)
	}
	if out != "a detailed caption" {
		t.Errorf("expected caption fallback output, got %q", out)
	}
	if mockOllama.lastCall != "AnalyzeImage" {
		t.Errorf("expected empty ImageToPrompt output to retry via AnalyzeImage, got %q", mockOllama.lastCall)
	}
	if mockOllama.lastSystemPrompt != captionFallbackSystemPrompt {
		t.Errorf("expected caption fallback system prompt, got %q", mockOllama.lastSystemPrompt)
	}
}

func TestSceneDirectorStagingAndCompositionCRUD(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	dbPath := filepath.Join(tmpDir, "test_director.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	mockOllama := &mockOllamaProvider{}
	catalogSvc := NewCatalogService(mediaDir, repo, mockOllama)

	// 1. Verify default seeded poses are populated
	poses, err := catalogSvc.ListStudioPoses(ctx)
	if err != nil {
		t.Fatalf("failed to list studio poses: %v", err)
	}
	if len(poses) < 5 {
		t.Errorf("expected at least 5 default seeded poses, got %d", len(poses))
	}

	// 2. Test saving and retrieving a custom pose
	customPose := &domain.StudioPose{
		Name:        "Ninja Stance",
		Category:    "Action",
		PoseJSON:    `{"nose":{"x":45,"y":20}}`,
		Description: "Low crouched guard",
	}
	poseID, err := catalogSvc.UpsertStudioPose(ctx, customPose)
	if err != nil || poseID <= 0 {
		t.Fatalf("failed to save custom pose: %v", err)
	}

	// 3. Test CompileSceneDirectorManifest
	sampleSceneJSON := `{
		"aspectRatio": "16:9 widescreen",
		"canvasWidth": 1280,
		"canvasHeight": 720,
		"elements": [
			{
				"id": "char-1",
				"type": "character",
				"name": "Detective K",
				"features": "40yo weathered face, stubble beard",
				"hair": "messy dark hair with grey temples",
				"clothing": "classic beige trench coat over a rumpled suit",
				"details": "smoking a cigarette, fedora hat",
				"x": 200,
				"y": 550,
				"scale": 1.3,
				"facing": "three_quarter_left",
				"poseName": "Walking / Striding"
			},
			{
				"id": "prop-1",
				"type": "prop",
				"label": "Vintage Armchair",
				"subtype": "chair",
				"x": 950,
				"y": 360,
				"scale": 1.0
			},
			{
				"id": "light-1",
				"type": "light",
				"lightType": "Key Light",
				"x": 150,
				"y": 120,
				"rotation": 45,
				"color": "#fbbf24"
			},
			{
				"id": "note-1",
				"type": "note",
				"text": "Moody film noir, neon reflections on wet asphalt",
				"x": 100,
				"y": 50
			}
		]
	}`

	manifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, sampleSceneJSON)
	if err != nil {
		t.Fatalf("CompileSceneDirectorManifest failed: %v", err)
	}

	if !strings.Contains(manifest, "Detective K") || !strings.Contains(manifest, "Foreground-Left") {
		t.Errorf("expected character in Foreground-Left, manifest:\n%s", manifest)
	}
	if !strings.Contains(manifest, "features: 40yo weathered face") || !strings.Contains(manifest, "clothing: classic beige trench coat") {
		t.Errorf("expected character features and clothing in manifest:\n%s", manifest)
	}
	if !strings.Contains(manifest, "hair: messy dark hair") || !strings.Contains(manifest, "details: smoking a cigarette") {
		t.Errorf("expected character hair and details in manifest:\n%s", manifest)
	}
	if !strings.Contains(manifest, "Vintage Armchair") || !strings.Contains(manifest, "Midground-Right") {
		t.Errorf("expected prop in Midground-Right, manifest:\n%s", manifest)
	}
	if !strings.Contains(manifest, "Moody film noir") {
		t.Errorf("expected director note in manifest:\n%s", manifest)
	}

	// 3b. Test character with separate anatomy, expression, and custom pose name
	anatomySceneJSON := `{
		"aspectRatio": "4:3",
		"elements": [
			{
				"id": "char-2",
				"type": "character",
				"name": "Warrior Queen",
				"x": 200,
				"y": 400,
				"facing": "front",
				"poseName": "High Kick (Martial Arts)",
				"anatomy": "tall athletic muscular build, battle scar across left cheek",
				"expression": "fierce determined combat glare with clenched jaw",
				"hair": "long fiery red braids",
				"clothing": "ornate dragon plate armor"
			}
		]
	}`
	anatomyManifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, anatomySceneJSON)
	if err != nil {
		t.Fatalf("CompileSceneDirectorManifest with anatomy and expression failed: %v", err)
	}
	if !strings.Contains(anatomyManifest, "anatomy: tall athletic muscular build") {
		t.Errorf("expected anatomy in manifest:\n%s", anatomyManifest)
	}
	if !strings.Contains(anatomyManifest, "expression: fierce determined combat glare") {
		t.Errorf("expected expression in manifest:\n%s", anatomyManifest)
	}
	if !strings.Contains(anatomyManifest, "High Kick (Martial Arts)") {
		t.Errorf("expected poseName in manifest:\n%s", anatomyManifest)
	}

	// 3c. Test scene with environment, situation, and time of day
	envSceneJSON := `{
		"aspectRatio": "16:9",
		"environmentType": "indoor",
		"environment": "hospital emergency room with medical equipment and sterile lighting",
		"timeOfDay": "dramatic golden hour sunset, warm fiery orange-gold glow",
		"elements": [
			{
				"id": "char-env",
				"type": "character",
				"name": "Doctor Ramirez",
				"x": 500,
				"y": 300,
				"facing": "front",
				"clothing": "medical scrubs uniform in hospital ceil blue with stethoscope"
			}
		]
	}`
	envManifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, envSceneJSON)
	if err != nil {
		t.Fatalf("CompileSceneDirectorManifest with environment failed: %v", err)
	}
	if !strings.Contains(envManifest, "Setting & Environment: [INDOOR] hospital emergency room") {
		t.Errorf("expected indoor hospital setting in manifest:\n%s", envManifest)
	}
	if !strings.Contains(envManifest, "Time of Day & Atmosphere: dramatic golden hour sunset") {
		t.Errorf("expected golden hour atmosphere in manifest:\n%s", envManifest)
	}

	// 3d. Test character feature marker (body part modification / annotation like robotic arm)
	markerSceneJSON := `{
		"aspectRatio": "16:9",
		"elements": [
			{
				"id": "char-cyborg",
				"type": "character",
				"name": "Cyborg Agent",
				"x": 300,
				"y": 250,
				"facing": "front",
				"poseName": "Standing Idle"
			},
			{
				"id": "marker-arm",
				"type": "prop",
				"subtype": "circle",
				"markerRole": "character_feature",
				"targetCharacterId": "char-cyborg",
				"targetBodyPart": "Left Arm",
				"description": "advanced cybernetic prosthetic arm with chrome plating and exposed blue fiber optics",
				"x": 380,
				"y": 280
			}
		]
	}`
	markerManifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, markerSceneJSON)
	if err != nil {
		t.Fatalf("CompileSceneDirectorManifest with feature marker failed: %v", err)
	}
	if !strings.Contains(markerManifest, "targeted body feature [Left Arm]: advanced cybernetic prosthetic arm") {
		t.Errorf("expected character traits to include targeted body feature on Left Arm, got:\n%s", markerManifest)
	}
	if !strings.Contains(markerManifest, "Character Targeted Features & Body Modifications:") {
		t.Errorf("expected section 'Character Targeted Features & Body Modifications:', got:\n%s", markerManifest)
	}
	if !strings.Contains(markerManifest, "[Cyborg Agent] -> [Left Arm]: advanced cybernetic prosthetic arm") {
		t.Errorf("expected feature line linking Cyborg Agent to Left Arm, got:\n%s", markerManifest)
	}
	if strings.Contains(markerManifest, "Environment, Props & Staging Elements:") {
		t.Errorf("expected feature marker to NOT be listed under Environment, Props & Staging Elements, got:\n%s", markerManifest)
	}

	// 3e. Test character with age, physical height/stature, body build/physique, camera distance framing and multiline director note
	extendedSceneJSON := `{
		"aspectRatio": "16:9",
		"directorNote": "Dramatic anamorphic 50mm shot.\nRim lighting from behind with volumetric atmospheric mist.",
		"elements": [
			{
				"id": "char-hero",
				"type": "character",
				"name": "Eldrin the Elf",
				"age": "120 years old adult",
				"physicalHeight": "195 cm tall stature",
				"physique": "lean athletic wirey build",
				"scale": 1.6,
				"x": 200,
				"y": 600,
				"facing": "front"
			}
		]
	}`
	extendedManifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, extendedSceneJSON)
	if err != nil {
		t.Fatalf("CompileSceneDirectorManifest with extended attributes failed: %v", err)
	}
	if !strings.Contains(extendedManifest, "age: 120 years old adult") {
		t.Errorf("expected age in manifest, got:\n%s", extendedManifest)
	}
	if !strings.Contains(extendedManifest, "physical height/stature: 195 cm tall stature") {
		t.Errorf("expected physical height in manifest, got:\n%s", extendedManifest)
	}
	if !strings.Contains(extendedManifest, "body structure/build: lean athletic wirey build") {
		t.Errorf("expected body structure/build in manifest, got:\n%s", extendedManifest)
	}
	if !strings.Contains(extendedManifest, "camera distance: close foreground / close-up framing (1.6x optical scale)") {
		t.Errorf("expected camera distance framing description, got:\n%s", extendedManifest)
	}
	if !strings.Contains(extendedManifest, "Director Scene Instructions & Cinematography Guidance:") ||
		!strings.Contains(extendedManifest, "Dramatic anamorphic 50mm shot.") ||
		!strings.Contains(extendedManifest, "Rim lighting from behind with volumetric atmospheric mist.") {
		t.Errorf("expected multiline director notes in manifest, got:\n%s", extendedManifest)
	}

	// 4. Test SynthesizeScenePrompt (without canvas capture -> TextToPrompt)
	compiledManifest, generatedPrompt, _, err := catalogSvc.SynthesizeScenePrompt(ctx, sampleSceneJSON, "flux", "cyberpunk aesthetic", nil, nil, domain.PromptExecutionOverride{}, "")
	if err != nil {
		t.Fatalf("SynthesizeScenePrompt failed: %v", err)
	}
	if compiledManifest == "" || generatedPrompt == "" {
		t.Errorf("expected non-empty manifest and prompt, got manifest=%q prompt=%q", compiledManifest, generatedPrompt)
	}
	if mockOllama.lastCall != "TextToPrompt" {
		t.Errorf("expected SynthesizeScenePrompt to invoke TextToPrompt, got %q", mockOllama.lastCall)
	}

	// 4b. Test SynthesizeScenePrompt with visual canvas capture -> ImageToPrompt
	dummyCanvasPath := filepath.Join(tmpDir, "dummy_canvas.png")
	if err := os.WriteFile(dummyCanvasPath, []byte("fake png content"), 0644); err != nil {
		t.Fatalf("failed to write dummy canvas: %v", err)
	}
	_, visionPrompt, _, err := catalogSvc.SynthesizeScenePrompt(ctx, sampleSceneJSON, "flux", "cyberpunk aesthetic", nil, nil, domain.PromptExecutionOverride{}, dummyCanvasPath)
	if err != nil {
		t.Fatalf("SynthesizeScenePrompt with canvas image failed: %v", err)
	}
	if visionPrompt == "" {
		t.Errorf("expected non-empty prompt with canvas vision")
	}
	if mockOllama.lastCall != "ImageToPrompt" {
		t.Errorf("expected SynthesizeScenePrompt with canvasImagePath to invoke ImageToPrompt, got %q", mockOllama.lastCall)
	}

	// 4c. Test SynthesizeScenePrompt with in-memory canvas data URL (no disk temporary files)
	mockOllama.lastCall = ""
	inMemoryDataURL := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	_, inMemoryVisionPrompt, _, err := catalogSvc.SynthesizeScenePrompt(ctx, sampleSceneJSON, "flux", "cyberpunk aesthetic", nil, nil, domain.PromptExecutionOverride{}, inMemoryDataURL)
	if err != nil {
		t.Fatalf("SynthesizeScenePrompt with in-memory data URL failed: %v", err)
	}
	if inMemoryVisionPrompt == "" {
		t.Errorf("expected non-empty prompt with in-memory canvas vision")
	}
	if mockOllama.lastCall != "ImageToPrompt" {
		t.Errorf("expected in-memory data URL to invoke ImageToPrompt, got %q", mockOllama.lastCall)
	}

	// 4d. A model that echoes a manifest line is retried as a plain caption request
	var echoLine string
	for _, line := range strings.Split(compiledManifest, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "- [") && len(trimmed) > 40 {
			echoLine = trimmed
			break
		}
	}
	if echoLine == "" {
		t.Fatalf("expected a subject line in the manifest, got:\n%s", compiledManifest)
	}
	mockOllama.imageResponse = echoLine
	mockOllama.analyzeResponse = "a detailed canvas caption"
	_, echoedPrompt, _, err := catalogSvc.SynthesizeScenePrompt(ctx, sampleSceneJSON, "flux", "cyberpunk aesthetic", nil, nil, domain.PromptExecutionOverride{}, dummyCanvasPath)
	if err != nil {
		t.Fatalf("SynthesizeScenePrompt with echoed manifest failed: %v", err)
	}
	if echoedPrompt != "a detailed canvas caption" {
		t.Errorf("expected the caption fallback, got %q", echoedPrompt)
	}
	if mockOllama.lastSystemPrompt != sceneCaptionFallbackSystemPrompt {
		t.Errorf("expected scene caption fallback system prompt, got %q", mockOllama.lastSystemPrompt)
	}
	mockOllama.imageResponse = ""
	mockOllama.analyzeResponse = ""

	// 5. Test StudioComposition CRUD
	comp := &domain.StudioComposition{
		Name:          "Rainy Street Scene",
		Description:   "Film noir staging with Detective K",
		SceneJSON:     sampleSceneJSON,
		ThumbnailData: "data:image/png;base64,fake",
		PromptOutput:  generatedPrompt,
	}
	compID, err := catalogSvc.SaveStudioComposition(ctx, comp)
	if err != nil || compID <= 0 {
		t.Fatalf("failed to save composition: %v", err)
	}

	saved, err := catalogSvc.GetStudioComposition(ctx, compID)
	if err != nil || saved == nil {
		t.Fatalf("failed to retrieve saved composition: %v", err)
	}
	if saved.Name != "Rainy Street Scene" {
		t.Errorf("expected composition name 'Rainy Street Scene', got %q", saved.Name)
	}

	list, err := catalogSvc.ListStudioCompositions(ctx)
	if err != nil || len(list) != 1 {
		t.Errorf("expected 1 saved composition in list, got %d", len(list))
	}

	if err := catalogSvc.DeleteStudioComposition(ctx, compID); err != nil {
		t.Fatalf("failed to delete composition: %v", err)
	}
	listAfter, _ := catalogSvc.ListStudioCompositions(ctx)
	if len(listAfter) != 0 {
		t.Errorf("expected 0 compositions after deletion, got %d", len(listAfter))
	}
}

func TestDeleteAsset(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	_ = os.MkdirAll(mediaDir, 0755)
	dbPath := filepath.Join(tmpDir, "test_delete.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	catalogSvc := NewCatalogService(mediaDir, repo, nil)

	// Create test file on disk and companion .txt
	filePath := filepath.Join(mediaDir, "cyberpunk_art.png")
	txtPath := filepath.Join(mediaDir, "cyberpunk_art.txt")
	if err := os.WriteFile(filePath, []byte("fake image data"), 0644); err != nil {
		t.Fatalf("failed to write test image: %v", err)
	}
	if err := os.WriteFile(txtPath, []byte("cyberpunk prompt"), 0644); err != nil {
		t.Fatalf("failed to write test txt: %v", err)
	}

	asset := &domain.MediaAsset{
		RelPath:   "cyberpunk_art.png",
		FileName:  "cyberpunk_art.png",
		FileHash:  "aabbcc112233",
		MediaType: domain.MediaTypeImage,
		Width:     1024,
		Height:    1024,
		FileSize:  15,
	}
	assetID, err := repo.UpsertAsset(ctx, asset)
	if err != nil || assetID <= 0 {
		t.Fatalf("failed to insert asset: %v", err)
	}

	// Verify asset exists in DB and files exist on disk
	retrieved, err := catalogSvc.GetAsset(ctx, assetID)
	if err != nil || retrieved == nil {
		t.Fatalf("failed to retrieve asset before delete")
	}

	// Delete asset via catalog service
	if err := catalogSvc.DeleteAsset(ctx, assetID); err != nil {
		t.Fatalf("DeleteAsset failed: %v", err)
	}

	// Verify file is gone from disk
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Errorf("expected media file to be deleted from disk")
	}

	// Verify companion .txt is gone from disk
	if _, err := os.Stat(txtPath); !os.IsNotExist(err) {
		t.Errorf("expected companion .txt to be deleted from disk")
	}

	// Verify record is gone from DB
	after, err := repo.GetAssetByID(ctx, assetID)
	if err == nil && after != nil {
		t.Errorf("expected asset to be deleted from database, but found: %+v", after)
	}
}

func TestResolveExecutionRoute(t *testing.T) {
	catalogSvc := &CatalogService{}
	cfg := domain.AppSettings{
		OllamaBaseURL: "http://127.0.0.1:11434",
		OMLXBaseURL:   "http://127.0.0.1:8000",
	}

	// 1. Standard Ollama model
	p, m, url, th := catalogSvc.ResolveExecutionRoute(cfg, domain.ProviderOllama, "llama3:latest", "default", domain.PromptExecutionOverride{})
	if p != domain.ProviderOllama || m != "llama3:latest" || url != "http://127.0.0.1:11434" || th != "default" {
		t.Errorf("unexpected standard ollama resolution: %v, %v, %v, %v", p, m, url, th)
	}

	// 2. MLX model configured with ollama provider (should auto-detect OpenAI/oMLX provider)
	p, m, url, th = catalogSvc.ResolveExecutionRoute(cfg, domain.ProviderOllama, "SuperQwen3.8-27b-abliterated-MLX-4bit", "default", domain.PromptExecutionOverride{})
	if p != domain.ProviderOpenAI {
		t.Errorf("expected auto-detected ProviderOpenAI for MLX model, got %v", p)
	}
	if url != "http://127.0.0.1:8000" {
		t.Errorf("expected OMLXBaseURL http://127.0.0.1:8000, got %v", url)
	}

	// 3. Override provider & model & thinking
	ov := domain.PromptExecutionOverride{
		Provider:   domain.ProviderOpenAI,
		Model:      "custom-mlx-model",
		ThinkLevel: "medium",
	}
	p, m, url, th = catalogSvc.ResolveExecutionRoute(cfg, domain.ProviderOllama, "llama3:latest", "off", ov)
	if p != domain.ProviderOpenAI || m != "custom-mlx-model" || url != "http://127.0.0.1:8000" || th != "medium" {
		t.Errorf("unexpected override resolution: %v, %v, %v, %v", p, m, url, th)
	}
}

type countingMockOllamaProvider struct {
	checkStatusCalls int
	mu               sync.Mutex
}

func (m *countingMockOllamaProvider) CheckStatus(ctx context.Context, baseURL string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkStatusCalls++
	return "0.1.32", true
}

func (m *countingMockOllamaProvider) ListModels(ctx context.Context, baseURL string) ([]domain.OllamaModelInfo, error) {
	return []domain.OllamaModelInfo{
		{Name: "llama3:latest", Provider: domain.ProviderOllama},
	}, nil
}

func (m *countingMockOllamaProvider) CheckOMLXStatus(ctx context.Context, baseURL, apiKey string) (bool, int) {
	return true, 1
}

func (m *countingMockOllamaProvider) ListOMLXModels(ctx context.Context, baseURL, apiKey string) ([]domain.OllamaModelInfo, error) {
	return []domain.OllamaModelInfo{
		{Name: "mlx-qwen:latest", Provider: domain.ProviderOpenAI},
	}, nil
}

func (m *countingMockOllamaProvider) ImageToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, absImagePath, userHint, thinkLevel string) (string, error) {
	return "", nil
}
func (m *countingMockOllamaProvider) ImagesToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt string, imageSources []string, userHint, thinkLevel string) (string, error) {
	return "", nil
}

func (m *countingMockOllamaProvider) TextToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, inputConcept, thinkLevel string) (string, error) {
	return "", nil
}

func (m *countingMockOllamaProvider) AnalyzeImage(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, imageSource, userPrompt, thinkLevel string) (string, error) {
	return "", nil
}
func (m *countingMockOllamaProvider) AnalyzeImages(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt string, imageSources []string, userPrompt, thinkLevel string) (string, error) {
	return "", nil
}
func (m *countingMockOllamaProvider) EmbedText(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, text string) ([]float32, error) {
	return nil, nil
}
func (m *countingMockOllamaProvider) EmbedImage(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model string, imageBytes []byte) ([]float32, error) {
	return nil, nil
}

func TestInspectAIBackendsCachingAndInvalidation(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	dbPath := filepath.Join(tmpDir, "test_cache.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	mock := &countingMockOllamaProvider{}

	// Configure settings to enable Ollama
	_ = repo.SaveSettings(ctx, domain.AppSettings{
		OllamaEnabled: true,
		OllamaBaseURL: "http://127.0.0.1:11434",
		OpenAIEnabled: true,
		OpenAIBaseURL: "http://127.0.0.1:8000",
	})

	catalogSvc := NewCatalogService(mediaDir, repo, mock)

	// First call should probe servers
	st1 := catalogSvc.InspectAIBackendsFresh(ctx)
	if !st1.OllamaOnline || len(st1.OllamaModels) != 1 {
		t.Fatalf("expected st1 to have 1 ollama model and be online, got: %+v", st1)
	}
	mock.mu.Lock()
	initialCalls := mock.checkStatusCalls
	mock.mu.Unlock()

	if initialCalls == 0 {
		t.Fatalf("expected at least 1 CheckStatus call, got 0")
	}

	// Second call should hit the 1-minute cache without probing again
	st2 := catalogSvc.InspectAIBackends(ctx)
	if !st2.OllamaOnline || len(st2.AllModels) != 2 {
		t.Fatalf("expected cached status with 2 all models, got %+v", st2)
	}

	mock.mu.Lock()
	callsAfterCacheHit := mock.checkStatusCalls
	mock.mu.Unlock()

	if callsAfterCacheHit != initialCalls {
		t.Errorf("expected cache hit to NOT increment checkStatusCalls: before=%d, after=%d", initialCalls, callsAfterCacheHit)
	}

	// Invalidate cache
	catalogSvc.InvalidateAICache()

	// Third call should re-probe
	st3 := catalogSvc.InspectAIBackendsFresh(ctx)
	if !st3.OllamaOnline {
		t.Fatalf("expected st3 to be online after re-probe")
	}

	mock.mu.Lock()
	callsAfterInvalidate := mock.checkStatusCalls
	mock.mu.Unlock()

	if callsAfterInvalidate <= callsAfterCacheHit {
		t.Errorf("expected checkStatusCalls to increase after cache invalidation: was %d, now %d", callsAfterCacheHit, callsAfterInvalidate)
	}

	// Fourth call via ForceInspectAIBackends immediately (<5s) must STILL bypass the 5s dedup window
	st4 := catalogSvc.ForceInspectAIBackends(ctx)
	if !st4.OllamaOnline {
		t.Fatalf("expected st4 to be online after forced re-probe")
	}

	mock.mu.Lock()
	callsAfterForce := mock.checkStatusCalls
	mock.mu.Unlock()

	if callsAfterForce <= callsAfterInvalidate {
		t.Errorf("expected ForceInspectAIBackends to increment checkStatusCalls immediately: was %d, now %d", callsAfterInvalidate, callsAfterForce)
	}
}

func TestImageToScene(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	dbPath := filepath.Join(tmpDir, "test_i2s.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	mockOllama := &mockOllamaProvider{
		analyzeResponse: `
		` + "```json" + `
		{
			"aspectRatio": "16:9",
			"canvasWidth": 1024,
			"canvasHeight": 576,
			"perspective": "front",
			"environmentType": "outdoor",
			"environment": "Rainy cyberpunk alleyway with neon signs",
			"timeOfDay": "night",
			"elements": [
				{
					"type": "character",
					"subtype": "female",
					"name": "Detective",
					"x": 400,
					"y": 300,
					"poseName": "Walking / Striding",
					"facing": "three_quarter_left"
				},
				{
					"type": "prop",
					"subtype": "car",
					"label": "Hovercar",
					"x": 800,
					"y": 450
				},
				{
					"type": "light",
					"lightType": "Key Light",
					"color": "#38bdf8",
					"x": 200,
					"y": 150,
					"rotation": 45
				}
			]
		}
		` + "```",
	}

	repo := sqlite.NewRepository(db)
	catalogSvc := NewCatalogService(mediaDir, repo, mockOllama)
	_ = catalogSvc.SaveSettings(ctx, domain.AppSettings{
		RemixDefaultProvider: domain.ProviderOllama,
		VisionModel:          "llava:latest",
		OllamaDefaultModel:   "llava:latest",
	})

	dummyImage := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	sceneJSON, scene, err := catalogSvc.ImageToScene(ctx, dummyImage, "cyberpunk tone", "16:9", 1024, 576, domain.PromptExecutionOverride{})
	if err != nil {
		t.Fatalf("ImageToScene failed: %v", err)
	}

	if mockOllama.lastCall != "AnalyzeImage" {
		t.Errorf("expected AnalyzeImage to be called, got %q", mockOllama.lastCall)
	}

	if scene == nil {
		t.Fatalf("expected non-nil scene")
	}

	if scene.AspectRatio != "16:9" || scene.CanvasWidth != 1024 || scene.CanvasHeight != 576 {
		t.Errorf("expected enforced aspect ratio 16:9 (1024x576), got %s (%fx%f)", scene.AspectRatio, scene.CanvasWidth, scene.CanvasHeight)
	}

	if scene.EnvironmentType != "outdoor" || scene.TimeOfDay != "night" {
		t.Errorf("unexpected scene environment: %+v", scene)
	}

	if len(scene.Elements) != 3 {
		t.Fatalf("expected 3 elements, got %d", len(scene.Elements))
	}

	char := scene.Elements[0]
	if char.Type != "character" || char.Subtype != "person" || char.SkeletonType != "biped" || char.Gender != "female" || char.PoseName != "Walking / Striding" {
		t.Errorf("expected legacy female character to normalize into unified person, got: %+v", char)
	}
	if char.ID == "" {
		t.Errorf("expected auto-generated element ID")
	}
	if char.DepthPlane == "" || char.CameraDistance == nil {
		t.Errorf("expected default depthPlane and cameraDistance to be populated, got plane=%q dist=%v", char.DepthPlane, char.CameraDistance)
	}

	prop := scene.Elements[1]
	if prop.Type != "prop" || prop.Subtype != "vehicle" || prop.SpecificType != "car" || prop.Label != "Hovercar" {
		t.Errorf("expected legacy car prop to normalize into vehicle with specificType 'car', got: %+v", prop)
	}

	if !strings.Contains(sceneJSON, "Detective") {
		t.Errorf("expected sceneJSON to contain 'Detective', got %s", sceneJSON)
	}
}

func TestSceneDirectorOverhaulManifestAndNormalization(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_scene_overhaul.db")
	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	mockOllama := &mockOllamaProvider{}
	catalogSvc := NewCatalogService(filepath.Join(tmpDir, "media"), repo, mockOllama)

	t.Run("empty scene handling in manifest and synthesis", func(t *testing.T) {
		emptyCases := []struct {
			name      string
			sceneJSON string
			wantSub   string
		}{
			{
				name:      "empty string",
				sceneJSON: "",
				wantSub:   "empty canvas",
			},
			{
				name:      "empty json object",
				sceneJSON: "{}",
				wantSub:   "empty canvas",
			},
			{
				name:      "zero elements array with environment",
				sceneJSON: `{"aspectRatio":"16:9","canvasWidth":1280,"canvasHeight":720,"environmentType":"outdoor","environment":"misty alpine valley","timeOfDay":"dawn","directorNote":"Wide establishing landscape shot","elements":[]}`,
				wantSub:   "Empty canvas",
			},
		}

		for _, tc := range emptyCases {
			t.Run(tc.name, func(t *testing.T) {
				manifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, tc.sceneJSON)
				if err != nil {
					t.Fatalf("CompileSceneDirectorManifest failed: %v", err)
				}
				if !strings.Contains(manifest, tc.wantSub) {
					t.Errorf("expected manifest to contain %q, got:\n%s", tc.wantSub, manifest)
				}
				gotManifest, gotPrompt, _, err := catalogSvc.SynthesizeScenePrompt(ctx, tc.sceneJSON, "flux", "", nil, nil, domain.PromptExecutionOverride{}, "")
				if err != nil {
					t.Fatalf("SynthesizeScenePrompt on empty scene failed: %v", err)
				}
				if gotManifest == "" || gotPrompt == "" {
					t.Errorf("expected non-empty manifest and prompt for empty scene, got manifest=%q prompt=%q", gotManifest, gotPrompt)
				}
			})
		}
	})

	t.Run("unified person gender and stature including dwarf and custom stature", func(t *testing.T) {
		sceneJSON := `{
			"aspectRatio": "16:9",
			"canvasWidth": 1280,
			"canvasHeight": 720,
			"elements": [
				{
					"id": "p1",
					"type": "character",
					"subtype": "person",
					"skeletonType": "biped",
					"name": "Bram Ironfoot",
					"gender": "male",
					"stature": "dwarf",
					"physicalHeight": "115 cm",
					"x": 320,
					"y": 420,
					"facing": "front",
					"poseName": "Standing Idle"
				},
				{
					"id": "p2",
					"type": "character",
					"subtype": "person",
					"skeletonType": "humanoid",
					"name": "Sora",
					"gender": "androgynous",
					"stature": "slender towering elven build",
					"x": 920,
					"y": 380,
					"facing": "left"
				}
			]
		}`
		manifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, sceneJSON)
		if err != nil {
			t.Fatalf("CompileSceneDirectorManifest failed: %v", err)
		}
		for _, want := range []string{
			"Bram Ironfoot",
			"figure/gender: male",
			"physical height/stature: dwarf / gnome stature (115 cm)",
			"Sora",
			"figure/gender: androgynous",
			"physical height/stature: slender towering elven build",
		} {
			if !strings.Contains(manifest, want) {
				t.Errorf("expected manifest to contain %q, got:\n%s", want, manifest)
			}
		}
	})

	t.Run("unified quadruped with free-text species", func(t *testing.T) {
		sceneJSON := `{
			"aspectRatio": "16:9",
			"canvasWidth": 1280,
			"canvasHeight": 720,
			"elements": [
				{
					"id": "q1",
					"type": "character",
					"subtype": "quadruped",
					"skeletonType": "quadruped",
					"species": "armored timber wolf",
					"name": "Fenrir",
					"details": "scarred snout, frosted grey fur",
					"x": 640,
					"y": 460,
					"facing": "right"
				},
				{
					"id": "q2",
					"type": "character",
					"subtype": "quadruped",
					"species": "winged obsidian dragon",
					"x": 960,
					"y": 260,
					"facing": "left"
				}
			]
		}`
		manifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, sceneJSON)
		if err != nil {
			t.Fatalf("CompileSceneDirectorManifest failed: %v", err)
		}
		for _, want := range []string{
			"[Fenrir]",
			"species/creature: armored timber wolf (quadruped)",
			"[winged obsidian dragon]",
			"species/creature: winged obsidian dragon (quadruped)",
		} {
			if !strings.Contains(manifest, want) {
				t.Errorf("expected manifest to contain %q, got:\n%s", want, manifest)
			}
		}
	})

	t.Run("functional props prioritize specificType over generic category label", func(t *testing.T) {
		sceneJSON := `{
			"aspectRatio": "16:9",
			"canvasWidth": 1280,
			"canvasHeight": 720,
			"elements": [
				{
					"id": "pr1",
					"type": "prop",
					"subtype": "vehicle",
					"label": "Vehicle",
					"specificType": "horse-drawn stagecoach",
					"description": "weathered mahogany with brass lanterns",
					"x": 300,
					"y": 400
				},
				{
					"id": "pr2",
					"type": "prop",
					"subtype": "architecture",
					"label": "Architecture",
					"specificType": "stone castle portico",
					"details": "moss-covered Gothic arches",
					"x": 900,
					"y": 250
				},
				{
					"id": "pr3",
					"type": "prop",
					"subtype": "nature",
					"x": 600,
					"y": 300
				}
			]
		}`
		manifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, sceneJSON)
		if err != nil {
			t.Fatalf("CompileSceneDirectorManifest failed: %v", err)
		}
		for _, want := range []string{
			"[horse-drawn stagecoach (weathered mahogany with brass lanterns)]",
			"[stone castle portico (moss-covered Gothic arches)]",
			"[Natural Element]",
		} {
			if !strings.Contains(manifest, want) {
				t.Errorf("expected manifest to contain %q, got:\n%s", want, manifest)
			}
		}
		if strings.Contains(manifest, "[Vehicle") || strings.Contains(manifest, "[Architecture") {
			t.Errorf("expected specificType to take priority over generic category labels, got:\n%s", manifest)
		}
	})

	t.Run("camera distance and depth plane spatial compilation including distance zero", func(t *testing.T) {
		sceneJSON := `{
			"aspectRatio": "16:9",
			"canvasWidth": 1280,
			"canvasHeight": 720,
			"elements": [
				{
					"id": "far-prop",
					"type": "prop",
					"subtype": "architecture",
					"specificType": "stone castle portico",
					"depthPlane": "far_background",
					"cameraDistance": 94,
					"x": 1000,
					"y": 300,
					"scale": 0.5
				},
				{
					"id": "mid-wolf",
					"type": "character",
					"subtype": "quadruped",
					"species": "gray wolf",
					"name": "Gray Wolf",
					"depthPlane": "midground",
					"cameraDistance": 50,
					"x": 640,
					"y": 400,
					"scale": 1.0
				},
				{
					"id": "close-hero",
					"type": "character",
					"subtype": "person",
					"gender": "female",
					"name": "Ranger",
					"depthPlane": "extreme_foreground",
					"cameraDistance": 0,
					"x": 220,
					"y": 500,
					"scale": 1.6
				}
			]
		}`
		manifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, sceneJSON)
		if err != nil {
			t.Fatalf("CompileSceneDirectorManifest failed: %v", err)
		}
		for _, want := range []string{
			"Extreme Foreground-Left",
			"extreme foreground / close-up near lens (distance 0/100, 1.6x optical scale)",
			"Midground-Center",
			"midground / medium camera distance (distance 50/100)",
			"Far Background-Right",
			"far background / distant horizon (distance 94/100, 0.5x optical scale)",
			"Depth & Camera Distance Staging (closest to farthest from camera):",
			"[Ranger] (Extreme Foreground, dist 0/100) in front of [Gray Wolf] (Midground, dist 50/100) in front of [stone castle portico] (Far Background, dist 94/100)",
			"Spatial depth & occlusion cues:",
		} {
			if !strings.Contains(manifest, want) {
				t.Errorf("expected manifest to contain %q, got:\n%s", want, manifest)
			}
		}
	})

	t.Run("legacy subtype backward compatibility table", func(t *testing.T) {
		cases := []struct {
			name             string
			input            SceneElementDTO
			wantSubtype      string
			wantSkeletonType string
			wantGender       string
			wantStature      string
			wantSpecies      string
			wantSpecificType string
		}{
			{
				name:             "legacy male",
				input:            SceneElementDTO{Type: "character", Subtype: "male"},
				wantSubtype:      "person",
				wantSkeletonType: "biped",
				wantGender:       "male",
			},
			{
				name:             "legacy female",
				input:            SceneElementDTO{Type: "character", Subtype: "female"},
				wantSubtype:      "person",
				wantSkeletonType: "biped",
				wantGender:       "female",
			},
			{
				name:             "legacy child",
				input:            SceneElementDTO{Type: "character", Subtype: "child"},
				wantSubtype:      "person",
				wantSkeletonType: "biped",
				wantStature:      "child",
			},
			{
				name:             "legacy dog",
				input:            SceneElementDTO{Type: "character", Subtype: "dog"},
				wantSubtype:      "quadruped",
				wantSkeletonType: "quadruped",
				wantSpecies:      "dog",
			},
			{
				name:             "legacy horse",
				input:            SceneElementDTO{Type: "character", Subtype: "horse"},
				wantSubtype:      "quadruped",
				wantSkeletonType: "quadruped",
				wantSpecies:      "horse",
			},
			{
				name:             "legacy cat",
				input:            SceneElementDTO{Type: "character", Subtype: "cat"},
				wantSubtype:      "quadruped",
				wantSkeletonType: "quadruped",
				wantSpecies:      "cat",
			},
			{
				name:             "legacy car prop",
				input:            SceneElementDTO{Type: "prop", Subtype: "car"},
				wantSubtype:      "vehicle",
				wantSpecificType: "car",
			},
			{
				name:             "legacy sofa prop",
				input:            SceneElementDTO{Type: "prop", Subtype: "sofa"},
				wantSubtype:      "furniture",
				wantSpecificType: "sofa",
			},
			{
				name:             "legacy door prop",
				input:            SceneElementDTO{Type: "prop", Subtype: "door"},
				wantSubtype:      "architecture",
				wantSpecificType: "door",
			},
			{
				name:             "legacy tree prop",
				input:            SceneElementDTO{Type: "prop", Subtype: "tree"},
				wantSubtype:      "nature",
				wantSpecificType: "tree",
			},
			{
				name:             "legacy streetlight prop",
				input:            SceneElementDTO{Type: "prop", Subtype: "streetlight"},
				wantSubtype:      "object",
				wantSpecificType: "streetlight",
			},
			{
				name:             "legacy generic prop omits generic specificType",
				input:            SceneElementDTO{Type: "prop", Subtype: "generic"},
				wantSubtype:      "object",
				wantSpecificType: "",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := normalizeSceneElement(tc.input)
				if got.Subtype != tc.wantSubtype {
					t.Errorf("Subtype = %q, want %q", got.Subtype, tc.wantSubtype)
				}
				if got.SkeletonType != tc.wantSkeletonType {
					t.Errorf("SkeletonType = %q, want %q", got.SkeletonType, tc.wantSkeletonType)
				}
				if got.Gender != tc.wantGender {
					t.Errorf("Gender = %q, want %q", got.Gender, tc.wantGender)
				}
				if got.Stature != tc.wantStature {
					t.Errorf("Stature = %q, want %q", got.Stature, tc.wantStature)
				}
				if got.Species != tc.wantSpecies {
					t.Errorf("Species = %q, want %q", got.Species, tc.wantSpecies)
				}
				if got.SpecificType != tc.wantSpecificType {
					t.Errorf("SpecificType = %q, want %q", got.SpecificType, tc.wantSpecificType)
				}
			})
		}
	})

	t.Run("ImageToScene preserves unified schema and cameraDistance zero", func(t *testing.T) {
		mockOllama.analyzeResponse = `{
			"aspectRatio": "16:9",
			"canvasWidth": 1280,
			"canvasHeight": 720,
			"elements": [
				{
					"type": "character",
					"subtype": "person",
					"skeletonType": "biped",
					"gender": "male",
					"stature": "dwarf",
					"name": "Blacksmith",
					"depthPlane": "extreme_foreground",
					"cameraDistance": 0,
					"x": 260,
					"y": 480
				},
				{
					"type": "character",
					"subtype": "quadruped",
					"species": "draft horse",
					"name": "Draft Horse",
					"cameraDistance": 52,
					"x": 700,
					"y": 420
				},
				{
					"type": "prop",
					"subtype": "architecture",
					"specificType": "stone castle portico",
					"depthPlane": "far_background",
					"x": 980,
					"y": 240
				}
			]
		}`
		dummyImage := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
		rawJSON, scene, err := catalogSvc.ImageToScene(ctx, dummyImage, "", "16:9", 1280, 720, domain.PromptExecutionOverride{})
		if err != nil {
			t.Fatalf("ImageToScene failed: %v", err)
		}
		if len(scene.Elements) != 3 {
			t.Fatalf("expected 3 elements, got %d", len(scene.Elements))
		}
		p := scene.Elements[0]
		if p.Subtype != "person" || p.Gender != "male" || p.Stature != "dwarf" || p.CameraDistance == nil || *p.CameraDistance != 0 || p.DepthPlane != "extreme_foreground" {
			t.Errorf("unexpected person element: %+v", p)
		}
		if !strings.Contains(rawJSON, `"cameraDistance":0`) {
			t.Errorf("expected re-encoded JSON to preserve cameraDistance:0, got: %s", rawJSON)
		}
		q := scene.Elements[1]
		if q.Subtype != "quadruped" || q.SkeletonType != "quadruped" || q.Species != "draft horse" || q.DepthPlane != "midground" {
			t.Errorf("unexpected quadruped element: %+v", q)
		}
		pr := scene.Elements[2]
		if pr.Subtype != "architecture" || pr.SpecificType != "stone castle portico" || pr.DepthPlane != "far_background" || pr.CameraDistance == nil || *pr.CameraDistance != 92 {
			t.Errorf("unexpected prop element: %+v", pr)
		}

		for _, promptToken := range []string{
			`"person"`, `"quadruped"`, `"vehicle"`, `"architecture"`, `"furniture"`, `"nature"`, `"object"`,
			`specificType`, `depthPlane`, `cameraDistance`,
			`sceneVersion`, `camera3d`, `pos3d`, `rot3d`, `lookingAtId`, `interactions`,
			`back_three_quarter_left`, `Quadruped: Standing Alert`, `Superhero Flight`, `Standing Embrace (Hug)`,
		} {
			if !strings.Contains(ImageToSceneSystemPrompt, promptToken) {
				t.Errorf("expected ImageToSceneSystemPrompt to document %s", promptToken)
			}
		}
	})
}

func TestImageToScene3DSanitization(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	db, err := sqlite.Open(ctx, filepath.Join(tmpDir, "test_i2s_3d.db"))
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	mockOllama := &mockOllamaProvider{
		analyzeResponse: `{
			"aspectRatio": "16:9",
			"canvasWidth": 1280,
			"canvasHeight": 720,
			"camera3d": {
				"position": {"x": 0, "y": 1.6, "z": 4.2},
				"target": {"x": 0, "y": 0.9, "z": 0},
				"focalLengthMm": 300,
				"rollDeg": 90
			},
			"elements": [
				{
					"id": "c1",
					"type": "character",
					"subtype": "person",
					"name": "Hero",
					"x": 400,
					"y": 400,
					"pos3d": {"x": -0.6, "y": 0, "z": 0.2},
					"rot3d": {"x": 0, "y": 90, "z": 0},
					"scale3d": {"x": 10, "y": 1, "z": 1}
				},
				{
					"id": "c2",
					"type": "character",
					"subtype": "person",
					"name": "PixelLeak",
					"x": 850,
					"y": 400,
					"pos3d": {"x": 640, "y": 0, "z": 0},
					"rot3d": {"x": 0, "y": -1.57, "z": 0}
				},
				{
					"id": "q1",
					"type": "character",
					"subtype": "quadruped",
					"species": "horse",
					"name": "Steed",
					"x": 600,
					"y": 420
				}
			],
			"interactions": [
				{"sourceId": "c1", "sourcePart": "hips", "targetId": "q1", "targetPart": "back"},
				{"sourceId": "c1", "sourcePart": "r_hand", "targetId": "c2", "targetPart": "l_hand"},
				{"sourceId": "c1", "sourcePart": "r_hand", "targetId": "missing", "targetPart": "head"},
				{"sourceId": "c1", "sourcePart": "r_hand", "targetId": "c1", "targetPart": "head"}
			]
		}`,
	}
	catalogSvc := NewCatalogService(tmpDir, sqlite.NewRepository(db), mockOllama)
	dummyImage := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

	_, scene, err := catalogSvc.ImageToScene(ctx, dummyImage, "", "16:9", 1280, 720, domain.PromptExecutionOverride{})
	if err != nil {
		t.Fatalf("ImageToScene failed: %v", err)
	}
	if scene.SceneVersion != 2 {
		t.Errorf("expected sceneVersion=2, got %d", scene.SceneVersion)
	}
	if scene.Camera3D == nil {
		t.Fatalf("expected camera3d to be preserved")
	}
	if scene.Camera3D.FocalLengthMm != 200 {
		t.Errorf("expected clamped focalLengthMm=200, got %v", scene.Camera3D.FocalLengthMm)
	}
	if scene.Camera3D.FOV <= 0 || scene.Camera3D.FOV > 130 {
		t.Errorf("expected derived valid FOV, got %v", scene.Camera3D.FOV)
	}
	if scene.Camera3D.RollDeg != 45 {
		t.Errorf("expected clamped rollDeg=45, got %v", scene.Camera3D.RollDeg)
	}

	c1 := scene.Elements[0]
	if c1.Rot3D == nil || math.Abs(c1.Rot3D.Y-math.Pi/2) > 0.02 {
		t.Errorf("expected degree rot3d.y=90 converted to ~1.5708 rad, got %+v", c1.Rot3D)
	}
	if c1.Scale3D == nil || c1.Scale3D.X != 1 {
		t.Errorf("expected invalid scale3d reset to 1, got %+v", c1.Scale3D)
	}

	c2 := scene.Elements[1]
	if c2.Pos3D != nil {
		t.Errorf("expected pixel-scale pos3d to be cleared to nil, got %+v", c2.Pos3D)
	}

	q1 := scene.Elements[2]
	if q1.PoseName != "Quadruped: Standing Alert" {
		t.Errorf("expected quadruped default poseName, got %q", q1.PoseName)
	}

	if len(scene.Interactions) != 2 {
		t.Fatalf("expected 2 valid interactions after filtering, got %d: %+v", len(scene.Interactions), scene.Interactions)
	}
	if scene.Interactions[0].Kind != "mount" || scene.Interactions[0].TargetSpot != "center" {
		t.Errorf("expected mount kind and default center spot, got %+v", scene.Interactions[0])
	}
	if scene.Interactions[1].Kind != "limb" {
		t.Errorf("expected limb kind, got %+v", scene.Interactions[1])
	}
}

func TestKnowledgeSnippetCRUDAndPromptInjection(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	dbPath := filepath.Join(tmpDir, "test_knowledge.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	mockOllama := &mockOllamaProvider{}
	catalogSvc := NewCatalogService(mediaDir, repo, mockOllama)

	// 1. Create a knowledge snippet
	snip := &domain.KnowledgeSnippet{
		Slug:        "custom-lighting",
		Title:       "Custom Neon Lighting",
		Description: "Atmospheric neon rim lighting guide",
		Content:     "CRITICAL LIGHTING DIRECTIVE: Always inject neon magenta and cyan rim light with deep shadows.",
	}
	id, err := catalogSvc.UpsertKnowledgeSnippet(ctx, snip)
	if err != nil {
		t.Fatalf("failed to upsert knowledge snippet: %v", err)
	}
	if id <= 0 {
		t.Fatalf("expected positive ID, got %d", id)
	}

	// 2. Fetch by ID
	fetched, err := catalogSvc.GetKnowledgeSnippetByID(ctx, id)
	if err != nil || fetched == nil {
		t.Fatalf("failed to get knowledge snippet: %v", err)
	}
	if fetched.Title != snip.Title {
		t.Errorf("expected title %q, got %q", snip.Title, fetched.Title)
	}

	// 3. Test prompt injection in Text2Prompt
	_, _, err = catalogSvc.RunText2Prompt(ctx, "a lone netrunner in an alley", "flux", nil, []int64{id}, domain.PromptExecutionOverride{})
	if err != nil {
		t.Fatalf("RunText2Prompt with knowledge failed: %v", err)
	}
	if !strings.Contains(mockOllama.lastUserPrompt, "Custom Neon Lighting") {
		t.Errorf("expected knowledge title in user prompt, got: %s", mockOllama.lastUserPrompt)
	}
	if !strings.Contains(mockOllama.lastUserPrompt, "CRITICAL LIGHTING DIRECTIVE") {
		t.Errorf("expected knowledge content in user prompt, got: %s", mockOllama.lastUserPrompt)
	}

	// 4. Delete snippet
	if err := catalogSvc.DeleteKnowledgeSnippet(ctx, id); err != nil {
		t.Fatalf("failed to delete knowledge snippet: %v", err)
	}
	postDel, _ := catalogSvc.GetKnowledgeSnippetByID(ctx, id)
	if postDel != nil {
		t.Errorf("expected nil after delete, got %+v", postDel)
	}
}

func TestRunImage2PromptWithCaptionSeparation(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	_ = os.MkdirAll(mediaDir, 0755)
	_ = os.WriteFile(filepath.Join(mediaDir, "sample.png"), []byte("img"), 0644)
	dbPath := filepath.Join(tmpDir, "test_caption_sep.db")

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	mockOllama := &mockOllamaProvider{}
	catalogSvc := NewCatalogService(mediaDir, repo, mockOllama)

	rootID, _ := repo.UpsertMediaRoot(ctx, &domain.MediaRoot{Path: mediaDir, Label: "TestRoot"})
	assetID, err := repo.UpsertAsset(ctx, &domain.MediaAsset{
		RootID:    rootID,
		RelPath:   "sample.png",
		FileName:  "sample.png",
		MediaType: domain.MediaTypeImage,
		Metadata: domain.GenerationParams{
			PositivePrompt: "indexed original caption",
		},
	})
	if err != nil {
		t.Fatalf("failed to insert asset: %v", err)
	}

	// 1. Vision mode with edited Original Caption + User Request
	_, _, err = catalogSvc.RunImage2PromptWithCaption(ctx, assetID, "flux", "vision", "edited original caption", "change sky to aurora", nil, nil, domain.PromptExecutionOverride{}, false, "")
	if err != nil {
		t.Fatalf("RunImage2PromptWithCaption (vision) failed: %v", err)
	}
	wantCombined := "edited original caption\n\nUSER REQUEST: change sky to aurora"
	if mockOllama.lastUserPrompt != wantCombined {
		t.Errorf("expected vision userHint %q, got %q", wantCombined, mockOllama.lastUserPrompt)
	}

	// 2. Remix text mode with Original Caption + User Request
	_, _, err = catalogSvc.RunImage2PromptWithCaption(ctx, assetID, "flux", "remix", "edited original caption", "make it anime", nil, nil, domain.PromptExecutionOverride{}, false, "")
	if err != nil {
		t.Fatalf("RunImage2PromptWithCaption (remix) failed: %v", err)
	}
	wantSuffix := "\n\nedited original caption\n\nUSER REQUEST: make it anime"
	if !strings.HasSuffix(mockOllama.lastUserPrompt, wantSuffix) {
		t.Errorf("expected remix prompt to end with %q, got %q", wantSuffix, mockOllama.lastUserPrompt)
	}

	// 3. Clearing Original Caption explicitly must NOT fall back to asset.Metadata.PositivePrompt
	_, _, err = catalogSvc.RunImage2PromptWithCaption(ctx, assetID, "flux", "vision", "", "only user request", nil, nil, domain.PromptExecutionOverride{}, false, "")
	if err != nil {
		t.Fatalf("RunImage2PromptWithCaption (cleared caption) failed: %v", err)
	}
	if mockOllama.lastUserPrompt != "USER REQUEST: only user request" {
		t.Errorf("expected %q when caption cleared, got %q", "USER REQUEST: only user request", mockOllama.lastUserPrompt)
	}
	if strings.Contains(mockOllama.lastUserPrompt, "indexed original caption") {
		t.Errorf("did not expect indexed original caption when explicitly cleared, got %q", mockOllama.lastUserPrompt)
	}
}

type multiProviderMockOllama struct {
	mockOllamaProvider
	modelsByURL    map[string][]domain.OllamaModelInfo
	capturedCalls  []string
}

func (m *multiProviderMockOllama) CheckStatus(ctx context.Context, baseURL string) (string, bool) {
	return "0.9.0", true
}

func (m *multiProviderMockOllama) ListModels(ctx context.Context, baseURL string) ([]domain.OllamaModelInfo, error) {
	return m.modelsByURL[baseURL], nil
}

func (m *multiProviderMockOllama) ListOMLXModels(ctx context.Context, baseURL, apiKey string) ([]domain.OllamaModelInfo, error) {
	return m.modelsByURL[baseURL], nil
}

func (m *multiProviderMockOllama) ImageToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, imageSource, userHint, thinkLevel string) (string, error) {
	m.capturedCalls = append(m.capturedCalls, fmt.Sprintf("vision|%s|%s|%s|%s|%s", provider, baseURL, apiKey, model, thinkLevel))
	return "vision prompt", nil
}

func (m *multiProviderMockOllama) TextToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, inputConcept, thinkLevel string) (string, error) {
	m.capturedCalls = append(m.capturedCalls, fmt.Sprintf("text|%s|%s|%s|%s|%s", provider, baseURL, apiKey, model, thinkLevel))
	return "text prompt", nil
}

func TestMultiProviderProbingAndRoleRouting(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	_ = os.MkdirAll(mediaDir, 0755)
	_ = os.WriteFile(filepath.Join(mediaDir, "pic.png"), []byte("img"), 0644)

	db, err := sqlite.Open(ctx, filepath.Join(tmpDir, "multi_prov.db"))
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	mock := &multiProviderMockOllama{
		modelsByURL: map[string][]domain.OllamaModelInfo{
			"http://10.0.0.1:11434": {
				{Name: "llava-no-think:7b", HasCompletion: true, HasVision: true, HasThinking: false, Capabilities: []string{"completion", "vision"}},
			},
			"http://10.0.0.2:11434": {
				{Name: "qwen3-think:14b", HasCompletion: true, HasVision: false, HasThinking: true, Capabilities: []string{"completion", "thinking"}},
			},
			"http://10.0.0.3:8000": {
				{Name: "mlx-embed-vl", HasCompletion: false, HasVision: true, HasEmbedding: true, Capabilities: []string{"embedding", "vision"}},
			},
		},
	}

	_ = repo.SaveSettings(ctx, domain.AppSettings{
		Providers: []domain.AIProvider{
			{ID: "ollama-vis", Label: "Ollama Vision", Type: domain.ProviderOllama, BaseURL: "http://10.0.0.1:11434"},
			{ID: "ollama-txt", Label: "Ollama Text", Type: domain.ProviderOllama, BaseURL: "http://10.0.0.2:11434", APIKey: "txt-key"},
			{ID: "omlx-emb", Label: "oMLX Embed", Type: domain.ProviderOpenAI, BaseURL: "http://10.0.0.3:8000", APIKey: "emb-key"},
		},
		ProvidersConfigured: true,
		VisionRole: domain.AIRoleConfig{
			ProviderID: "ollama-vis",
			Model:      "llava-no-think:7b",
			ThinkLevel: "high", // Must be stripped because cached model does NOT declare thinking
		},
		CompletionRole: domain.AIRoleConfig{
			ProviderID: "ollama-txt",
			Model:      "qwen3-think:14b",
			ThinkLevel: "medium", // Must be preserved because model declares thinking
		},
		EmbeddingRole: domain.AIRoleConfig{
			ProviderID: "omlx-emb",
			Model:      "mlx-embed-vl",
		},
		EmbeddingEnabled: true,
	})

	catalogSvc := NewCatalogService(mediaDir, repo, mock)
	st := catalogSvc.InspectAIBackendsFresh(ctx)
	if len(st.Providers) != 3 {
		t.Fatalf("expected 3 probed providers, got %d", len(st.Providers))
	}
	if len(st.AllModels) != 3 {
		t.Fatalf("expected 3 total models across providers, got %d", len(st.AllModels))
	}

	// Ad-hoc probe for unsaved provider
	adhoc := catalogSvc.ProbeProvider(ctx, domain.AIProvider{
		Label:   "Adhoc",
		Type:    domain.ProviderOllama,
		BaseURL: "http://10.0.0.2:11434",
	})
	if !adhoc.Online || len(adhoc.Models) != 1 || adhoc.Models[0].Name != "qwen3-think:14b" {
		t.Errorf("unexpected adhoc probe result: %+v", adhoc)
	}

	rootID, _ := repo.UpsertMediaRoot(ctx, &domain.MediaRoot{Path: mediaDir, Label: "Root"})
	assetID, _ := repo.UpsertAsset(ctx, &domain.MediaAsset{RootID: rootID, RelPath: "pic.png", FileName: "pic.png", MediaType: domain.MediaTypeImage})

	// Vision mode -> VisionRole (ollama-vis, think cleared since llava-no-think has no thinking)
	if _, _, err := catalogSvc.RunImage2Prompt(ctx, assetID, "flux", "vision", "detail", nil, nil, domain.PromptExecutionOverride{}, false, ""); err != nil {
		t.Fatalf("RunImage2Prompt vision failed: %v", err)
	}
	// Text Remix mode -> CompletionRole (ollama-txt, think=medium preserved)
	if _, _, err := catalogSvc.RunImage2Prompt(ctx, assetID, "flux", "remix", "detail", nil, nil, domain.PromptExecutionOverride{}, false, ""); err != nil {
		t.Fatalf("RunImage2Prompt remix failed: %v", err)
	}

	if len(mock.capturedCalls) != 2 {
		t.Fatalf("expected 2 AI calls, got %d", len(mock.capturedCalls))
	}
	if mock.capturedCalls[0] != "vision|ollama|http://10.0.0.1:11434||llava-no-think:7b|" {
		t.Errorf("unexpected vision call: %s", mock.capturedCalls[0])
	}
	if mock.capturedCalls[1] != "text|ollama|http://10.0.0.2:11434|txt-key|qwen3-think:14b|medium" {
		t.Errorf("unexpected completion call: %s", mock.capturedCalls[1])
	}
}

func TestCompileSceneDirectorManifest3DAndVisionHint(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_3d.db")
	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	mockOllama := &mockOllamaProvider{}
	repo := sqlite.NewRepository(db)
	catalogSvc := NewCatalogService(tmpDir, repo, mockOllama)

	scene3DJSON := `{
		"sceneVersion": 2,
		"aspectRatio": "16:9",
		"canvasWidth": 1280,
		"canvasHeight": 720,
		"studioTheme": "light",
		"translucent": true,
		"camera3d": {
			"position": {"x": 2.4, "y": 2.8, "z": 4.2},
			"target": {"x": 0, "y": 0.9, "z": 0},
			"fov": 26.9,
			"focalLengthMm": 85,
			"elevationDeg": 22,
			"rollDeg": -10,
			"angleLabel": "High Angle",
			"preset": "high"
		},
		"environmentType": "outdoor",
		"environment": "minimalist plaza at sunset",
		"elements": [
			{
				"id": "p1",
				"type": "character",
				"subtype": "person",
				"skeletonType": "biped",
				"name": "Alex",
				"gender": "male",
				"physicalHeight": "182 cm",
				"x": 520,
				"y": 360,
				"width": 180,
				"height": 420,
				"pos3d": {"x": -0.45, "y": 0, "z": 0.1},
				"rot3d": {"x": 0, "y": 0.35, "z": 0},
				"cameraDistance": 35,
				"depthPlane": "foreground",
				"facing": "three_quarter_right",
				"poseName": "Holding Hand (Right)"
			}
		]
	}`

	manifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, scene3DJSON)
	if err != nil {
		t.Fatalf("CompileSceneDirectorManifest 3D failed: %v", err)
	}
	for _, want := range []string{"High Angle", "22° elevation", "85mm portrait telephoto lens", "Dutch tilt 10° counter-clockwise", "Alex", "Holding Hand (Right)"} {
		if !strings.Contains(manifest, want) {
			t.Errorf("expected 3D manifest to contain %q, got:\n%s", want, manifest)
		}
	}

	inMemoryDataURL := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	if _, _, _, err := catalogSvc.SynthesizeScenePrompt(ctx, scene3DJSON, "flux", "soft light", nil, nil, domain.PromptExecutionOverride{}, inMemoryDataURL); err != nil {
		t.Fatalf("SynthesizeScenePrompt 3D failed: %v", err)
	}
	if !strings.Contains(mockOllama.lastUserPrompt, "3D mannequin scene staging render") {
		t.Errorf("expected 3D vision hint in user prompt, got:\n%s", mockOllama.lastUserPrompt)
	}
	for _, want := range []string{
		"spatial blocking",
		"blue, red, pink",
		"NEVER describe subjects as mannequins",
		"camera angle",
	} {
		if !strings.Contains(mockOllama.lastSystemPrompt, want) {
			t.Errorf("expected vision system prompt to contain %q, got:\n%s", want, mockOllama.lastSystemPrompt)
		}
	}
	if !strings.Contains(mockOllama.lastUserPrompt, "REFERENCE IMAGE ONLY") {
		t.Errorf("expected user prompt to reinforce reference-only image usage, got:\n%s", mockOllama.lastUserPrompt)
	}

	// Verify caption fallback also receives reference-only directive and manifest
	mockOllama.imageEmpty = true
	mockOllama.analyzeResponse = "A tall man standing at sunset extending his hand in a minimalist plaza."
	if _, _, _, err := catalogSvc.SynthesizeScenePrompt(ctx, scene3DJSON, "flux", "soft light", nil, nil, domain.PromptExecutionOverride{}, inMemoryDataURL); err != nil {
		t.Fatalf("SynthesizeScenePrompt 3D fallback failed: %v", err)
	}
	if mockOllama.lastCall != "AnalyzeImage" {
		t.Fatalf("expected fallback to call AnalyzeImage, got %q", mockOllama.lastCall)
	}
	for _, want := range []string{"spatial blocking reference", "blue, red, green", "NEVER mention mannequins"} {
		if !strings.Contains(mockOllama.lastSystemPrompt, want) {
			t.Errorf("expected fallback system prompt to contain %q, got:\n%s", want, mockOllama.lastSystemPrompt)
		}
	}
	if !strings.Contains(mockOllama.lastUserPrompt, "Alex") {
		t.Errorf("expected fallback user prompt to include manifest details, got:\n%s", mockOllama.lastUserPrompt)
	}
}

func TestCompileSceneDirectorManifestGranularGaze(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	db, err := sqlite.Open(ctx, filepath.Join(tmpDir, "test_gaze.db"))
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	catalogSvc := NewCatalogService(tmpDir, sqlite.NewRepository(db), nil)
	sceneJSON := `{
		"sceneVersion": 2,
		"aspectRatio": "4:3",
		"canvasWidth": 1024,
		"canvasHeight": 768,
		"elements": [
			{
				"id": "a",
				"type": "character",
				"subtype": "person",
				"skeletonType": "biped",
				"name": "Person A",
				"gender": "male",
				"expression": "happy",
				"lookingAtId": "b",
				"lookingAtPart": "hands",
				"gazeMode": "eyes_only"
			},
			{
				"id": "b",
				"type": "character",
				"subtype": "person",
				"skeletonType": "biped",
				"name": "Person B",
				"gender": "female",
				"expression": "smirk",
				"eyeGaze": {"x": 28, "y": 12, "z": 0}
			}
		]
	}`

	manifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, sceneJSON)
	if err != nil {
		t.Fatalf("CompileSceneDirectorManifest failed: %v", err)
	}
	for _, want := range []string{
		"looking directly at [Person B]'s hands",
		"eyes shifted independently while head remains oriented separately",
		"eyes glancing left and down (head independent)",
	} {
		if !strings.Contains(manifest, want) {
			t.Errorf("expected manifest to contain %q, got:\n%s", want, manifest)
		}
	}
}

func TestCompileSceneDirectorManifestInteractions(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	db, err := sqlite.Open(ctx, filepath.Join(tmpDir, "test_interactions.db"))
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	catalogSvc := NewCatalogService(tmpDir, sqlite.NewRepository(db), nil)
	sceneJSON := `{
		"sceneVersion": 2,
		"aspectRatio": "16:9",
		"canvasWidth": 1280,
		"canvasHeight": 720,
		"elements": [
			{"id": "a", "type": "character", "subtype": "person", "skeletonType": "biped", "name": "Person A", "gender": "male", "posePolicy": "adaptive"},
			{"id": "b", "type": "character", "subtype": "person", "skeletonType": "biped", "name": "Person B", "gender": "female", "posePolicy": "fixed"},
			{"id": "h", "type": "character", "subtype": "quadruped", "skeletonType": "quadruped", "name": "Quadruped A", "species": "horse"}
		],
		"interactions": [
			{"id": "i1", "sourceId": "a", "sourcePart": "r_hand", "targetId": "b", "targetPart": "head", "targetSpot": "nose", "kind": "limb", "actionLabel": "booping", "adaptation": "source_adapted", "adaptedPose": "Kneeling (One Knee)"},
			{"id": "i2", "sourceId": "b", "sourcePart": "hips", "targetId": "h", "targetPart": "back", "targetSpot": "saddle", "kind": "mount"},
			{"id": "i3", "sourceId": "b", "sourcePart": "l_hand", "targetId": "a", "targetPart": "head", "targetSpot": "top", "kind": "limb", "status": "elevated", "adaptation": "elevated", "adaptedPose": "Elevated"}
		]
	}`

	manifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, sceneJSON)
	if err != nil {
		t.Fatalf("CompileSceneDirectorManifest failed: %v", err)
	}
	for _, want := range []string{
		"Entity Interactions & Physical Attachments:",
		"[Person A]'s right hand booping [Person B]'s head (nose) (adapted to Kneeling (One Knee) to reach).",
		"[Person B] riding/seated on [Quadruped A]'s back (saddle).",
		"[Person B]'s left hand touching/attached to [Person A]'s head (top) (elevated in air to reach).",
	} {
		if !strings.Contains(manifest, want) {
			t.Errorf("expected manifest to contain %q, got:\n%s", want, manifest)
		}
	}
}

func TestCompileSceneDirectorManifestCharacterRelativeOrientations(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	db, err := sqlite.Open(ctx, filepath.Join(tmpDir, "test_rel.db"))
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer db.Close()

	catalogSvc := NewCatalogService(tmpDir, sqlite.NewRepository(db), nil)

	tests := []struct {
		name      string
		sceneJSON string
		wants     []string
	}{
		{
			name: "face to face",
			sceneJSON: `{
				"sceneVersion": 2,
				"canvasWidth": 1000,
				"canvasHeight": 750,
				"elements": [
					{"id": "a", "type": "character", "name": "A", "x": 300, "y": 400, "pos3d": {"x": -1, "y": 0, "z": 0}, "rot3d": {"x": 0, "y": 1.5708, "z": 0}},
					{"id": "b", "type": "character", "name": "B", "x": 700, "y": 400, "pos3d": {"x": 1, "y": 0, "z": 0}, "rot3d": {"x": 0, "y": -1.5708, "z": 0}}
				]
			}`,
			wants: []string{
				"Character Relative Orientations & Spatial Relationships:",
				"[A] and [B] are facing each other (face-to-face)",
				"2.0m apart (conversational distance)",
				"[A] on viewer's left, [B] on viewer's right",
			},
		},
		{
			name: "facing another character back",
			sceneJSON: `{
				"sceneVersion": 2,
				"canvasWidth": 1000,
				"canvasHeight": 750,
				"elements": [
					{"id": "a", "type": "character", "name": "A", "x": 300, "y": 400, "pos3d": {"x": -1, "y": 0, "z": 0}, "rot3d": {"x": 0, "y": 1.5708, "z": 0}},
					{"id": "b", "type": "character", "name": "B", "x": 700, "y": 400, "pos3d": {"x": 1, "y": 0, "z": 0}, "rot3d": {"x": 0, "y": 1.5708, "z": 0}}
				]
			}`,
			wants: []string{
				"[A] is facing [B]'s back ([B] has their back turned away from [A])",
			},
		},
		{
			name: "back to back",
			sceneJSON: `{
				"sceneVersion": 2,
				"canvasWidth": 1000,
				"canvasHeight": 750,
				"elements": [
					{"id": "a", "type": "character", "name": "A", "x": 300, "y": 400, "pos3d": {"x": -1, "y": 0, "z": 0}, "rot3d": {"x": 0, "y": -1.5708, "z": 0}},
					{"id": "b", "type": "character", "name": "B", "x": 700, "y": 400, "pos3d": {"x": 1, "y": 0, "z": 0}, "rot3d": {"x": 0, "y": 1.5708, "z": 0}}
				]
			}`,
			wants: []string{
				"[A] and [B] are back-to-back (facing away from each other)",
			},
		},
		{
			name: "side by side facing same direction",
			sceneJSON: `{
				"sceneVersion": 2,
				"canvasWidth": 1000,
				"canvasHeight": 750,
				"elements": [
					{"id": "a", "type": "character", "name": "A", "x": 350, "y": 400, "pos3d": {"x": -0.5, "y": 0, "z": 0}, "rot3d": {"x": 0, "y": 0, "z": 0}},
					{"id": "b", "type": "character", "name": "B", "x": 650, "y": 400, "pos3d": {"x": 0.5, "y": 0, "z": 0}, "rot3d": {"x": 0, "y": 0, "z": 0}}
				]
			}`,
			wants: []string{
				"[A] and [B] are side-by-side facing the same direction",
				"1.0m apart (close proximity)",
			},
		},
		{
			name: "back three quarter facing labels",
			sceneJSON: `{
				"sceneVersion": 2,
				"canvasWidth": 1000,
				"canvasHeight": 750,
				"elements": [
					{"id": "a", "type": "character", "name": "A", "facing": "back_three_quarter_left", "x": 300, "y": 400},
					{"id": "b", "type": "character", "name": "B", "facing": "back_three_quarter_right", "x": 700, "y": 400}
				]
			}`,
			wants: []string{
				"back three-quarter view angled away toward viewer's left (back/rear mostly visible)",
				"back three-quarter view angled away toward viewer's right (back/rear mostly visible)",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manifest, err := catalogSvc.CompileSceneDirectorManifest(ctx, tt.sceneJSON)
			if err != nil {
				t.Fatalf("CompileSceneDirectorManifest failed: %v", err)
			}
			for _, want := range tt.wants {
				if !strings.Contains(manifest, want) {
					t.Errorf("expected manifest to contain %q, got:\n%s", want, manifest)
				}
			}
		})
	}

	if !strings.Contains(sceneStagingReferenceSystemDirective, "Character Relative Orientations & Spatial Relationships") {
		t.Errorf("expected sceneStagingReferenceSystemDirective to reference Character Relative Orientations & Spatial Relationships")
	}
}

