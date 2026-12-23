package web

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/metadata"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/storage/sqlite"
	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
	"github.com/jonathanhecl/diffusionCatalog/internal/usecase"
)

type blockingVisionEngine struct {
	startedOnce sync.Once
	startedCh   chan struct{}
	releaseCh   chan struct{}
}

func (b *blockingVisionEngine) Name() string { return "blocking-mock-vision" }

func (b *blockingVisionEngine) DetectAndCropFaces(ctx context.Context, assetID int64, absImagePath, cacheDir string) ([]domain.DetectedFace, error) {
	b.startedOnce.Do(func() {
		close(b.startedCh)
	})
	select {
	case <-b.releaseCh:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return []domain.DetectedFace{
		{
			AssetID:       assetID,
			Box:           domain.BoundingBox{X: 10, Y: 10, Width: 20, Height: 20},
			CropRelPath:   "crops/mock.png",
			Confidence:    0.95,
			Embedding:     []float32{0.1, 0.9},
			ClusterLabel:  "Unassigned",
			ExpressionTag: "Detected",
		},
	}, nil
}

type blockingOllamaProvider struct {
	releaseCh chan struct{}
}

func (b *blockingOllamaProvider) waitOrDone(ctx context.Context) error {
	select {
	case <-b.releaseCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *blockingOllamaProvider) CheckStatus(ctx context.Context, baseURL string) (string, bool) {
	if err := b.waitOrDone(ctx); err != nil {
		return "", false
	}
	return "0.6.0", true
}

func (b *blockingOllamaProvider) ListModels(ctx context.Context, baseURL string) ([]domain.OllamaModelInfo, error) {
	if err := b.waitOrDone(ctx); err != nil {
		return nil, err
	}
	return []domain.OllamaModelInfo{{Name: "embeddinggemma-2", Provider: domain.ProviderOllama}}, nil
}

func (b *blockingOllamaProvider) CheckOMLXStatus(ctx context.Context, baseURL, apiKey string) (bool, int) {
	return false, 0
}

func (b *blockingOllamaProvider) ListOMLXModels(ctx context.Context, baseURL, apiKey string) ([]domain.OllamaModelInfo, error) {
	return nil, nil
}

func (b *blockingOllamaProvider) ImageToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, imageSource, userHint, thinkLevel string) (string, error) {
	return "", nil
}

func (b *blockingOllamaProvider) ImagesToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt string, imageSources []string, userHint, thinkLevel string) (string, error) {
	return "", nil
}

func (b *blockingOllamaProvider) TextToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, inputConcept, thinkLevel string) (string, error) {
	return "", nil
}

func (b *blockingOllamaProvider) AnalyzeImage(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, imageSource, userPrompt, thinkLevel string) (string, error) {
	return "", nil
}

func (b *blockingOllamaProvider) AnalyzeImages(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt string, imageSources []string, userPrompt, thinkLevel string) (string, error) {
	return "", nil
}

func (b *blockingOllamaProvider) EmbedText(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, text string) ([]float32, error) {
	if err := b.waitOrDone(ctx); err != nil {
		return nil, err
	}
	return []float32{0.6, 0.8}, nil
}

func (b *blockingOllamaProvider) EmbedImage(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model string, imageBytes []byte) ([]float32, error) {
	if err := b.waitOrDone(ctx); err != nil {
		return nil, err
	}
	return []float32{0.6, 0.8}, nil
}

func writeTestPNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(8, 8, color.RGBA{R: 200, G: 100, B: 50, A: 255})
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("failed to create png %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("failed to encode png %s: %v", path, err)
	}
}

func TestWebCatalogRemainsResponsiveDuringMediaAnalysis(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, "cache")
	dbPath := filepath.Join(tmpDir, "nonblocking.db")
	_ = os.MkdirAll(mediaDir, 0755)
	_ = os.MkdirAll(cacheDir, 0755)

	const numImages = 4
	for i := 1; i <= numImages; i++ {
		writeTestPNG(t, filepath.Join(mediaDir, "render_"+strconv.Itoa(i)+".png"))
	}

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open error: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db, dbPath)
	defer repo.Close()

	_ = repo.SaveSettings(ctx, domain.AppSettings{
		OllamaEnabled:    true,
		OllamaBaseURL:    "http://127.0.0.1:11434",
		EmbeddingEnabled: true,
		EmbeddingModel:   "embeddinggemma-2",
	})

	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() {
		releaseOnce.Do(func() {
			close(releaseCh)
		})
	}
	t.Cleanup(releaseAll)

	mockVision := &blockingVisionEngine{
		startedCh: make(chan struct{}),
		releaseCh: releaseCh,
	}
	mockOllama := &blockingOllamaProvider{releaseCh: releaseCh}

	extractor := metadata.NewExtractor()
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, extractor, mockVision)
	scannerSvc.SetOllamaProvider(mockOllama)
	catalogSvc := usecase.NewCatalogService(mediaDir, repo, mockOllama)
	authSvc, err := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	if err != nil {
		t.Fatalf("NewAuthService error: %v", err)
	}

	srv, err := NewServer(mediaDir, cacheDir, mockVision.Name(), catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("NewServer error: %v", err)
	}
	handler := srv.Handler()

	if started := scannerSvc.StartScanAsync(); !started {
		t.Fatalf("expected StartScanAsync to launch background scan")
	}

	// Wait until Pass 1 (fast indexing) finishes and Pass 2 is blocked inside face/embedding analysis.
	select {
	case <-mockVision.startedCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for scanner to enter Pass 2 analysis")
	}

	assertFastGet := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		type respResult struct {
			rec *httptest.ResponseRecorder
			dur time.Duration
		}
		ch := make(chan respResult, 1)
		go func() {
			start := time.Now()
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			ch <- respResult{rec: rec, dur: time.Since(start)}
		}()

		select {
		case res := <-ch:
			if res.rec.Code != http.StatusOK {
				t.Fatalf("GET %s returned status %d, expected 200", path, res.rec.Code)
			}
			if res.dur >= 1*time.Second {
				t.Fatalf("GET %s took %v while analysis was active; expected < 1s", path, res.dur)
			}
			return res.rec
		case <-time.After(1 * time.Second):
			t.Fatalf("GET %s blocked for >= 1s while media analysis was running", path)
			return nil
		}
	}

	// 1. Root catalog HTML renders immediately and already includes Pass 1 indexed images.
	homeRec := assertFastGet("/")
	homeBody := homeRec.Body.String()
	for i := 1; i <= numImages; i++ {
		name := "render_" + strconv.Itoa(i) + ".png"
		if !strings.Contains(homeBody, name) {
			t.Errorf("expected GET / during Pass 2 analysis to render %q immediately", name)
		}
	}

	// 2. JSON catalog API returns all indexed assets promptly.
	apiRec := assertFastGet("/api/v1/catalog")
	var page domain.CatalogPage
	if err := json.Unmarshal(apiRec.Body.Bytes(), &page); err != nil {
		t.Fatalf("failed to parse /api/v1/catalog JSON: %v", err)
	}
	if page.TotalCount != numImages {
		t.Errorf("expected TotalCount=%d during analysis, got %d", numImages, page.TotalCount)
	}

	// 3. Settings page with cold AI backend cache and blocked Ollama must still respond immediately.
	_ = assertFastGet("/?tab=settings")

	// 4. Scan status API must respond promptly and report active scanning in analyzing phase.
	statusRec := assertFastGet("/api/scan/status")
	var scanSt usecase.ScanStatus
	if err := json.Unmarshal(statusRec.Body.Bytes(), &scanSt); err != nil {
		t.Fatalf("failed to parse /api/scan/status JSON: %v", err)
	}
	if !scanSt.IsScanning {
		t.Errorf("expected IsScanning=true while mock analysis gate is closed")
	}
	if scanSt.Phase != "analyzing" {
		t.Errorf("expected Phase='analyzing' during Pass 2, got %q", scanSt.Phase)
	}

	// Release analysis gate and wait for background scan completion.
	releaseAll()
	deadline := time.Now().Add(5 * time.Second)
	for scannerSvc.IsScanning() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if scannerSvc.IsScanning() {
		t.Fatalf("scanner did not finish within 5s after releasing analysis gate")
	}

	// Verify faces and embeddings from Pass 2 were persisted.
	faces, err := repo.ListFacesWithEmbeddings(ctx)
	if err != nil {
		t.Fatalf("ListFacesWithEmbeddings error: %v", err)
	}
	if len(faces) != numImages {
		t.Errorf("expected %d detected faces saved after analysis, got %d", numImages, len(faces))
	}
	for _, a := range page.Assets {
		hasEmb, err := repo.HasAssetEmbedding(ctx, a.ID, "embeddinggemma-2")
		if err != nil {
			t.Fatalf("HasAssetEmbedding error for asset %d: %v", a.ID, err)
		}
		if !hasEmb {
			t.Errorf("expected embedding to be persisted for asset %d (%s)", a.ID, a.FileName)
		}
	}
}

type blockingPass1Extractor struct {
	startedOnce sync.Once
	startedCh   chan struct{}
	releaseCh   chan struct{}
}

func (b *blockingPass1Extractor) Extract(ctx context.Context, absPath string, mediaType domain.MediaType) (domain.GenerationParams, int, int, error) {
	b.startedOnce.Do(func() {
		close(b.startedCh)
	})
	select {
	case <-b.releaseCh:
	case <-ctx.Done():
		return domain.GenerationParams{}, 0, 0, ctx.Err()
	}
	return domain.GenerationParams{Engine: domain.EngineUnknown}, 16, 16, nil
}

func TestWebCatalogRemainsResponsiveDuringPass1IndexingAndHidesAutoScanBanner(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, "cache")
	dbPath := filepath.Join(tmpDir, "pass1_nonblocking.db")
	_ = os.MkdirAll(mediaDir, 0755)
	_ = os.MkdirAll(cacheDir, 0755)

	writeTestPNG(t, filepath.Join(mediaDir, "existing.png"))
	writeTestPNG(t, filepath.Join(mediaDir, "incoming.png"))

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open error: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db, dbPath)
	defer repo.Close()

	rootID, err := repo.UpsertMediaRoot(ctx, &domain.MediaRoot{
		Path:    mediaDir,
		Label:   "media",
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("UpsertMediaRoot error: %v", err)
	}
	if _, err := repo.UpsertAsset(ctx, &domain.MediaAsset{
		RootID:    rootID,
		RelPath:   "existing.png",
		FileName:  "existing.png",
		MediaType: domain.MediaTypeImage,
		Metadata:  domain.GenerationParams{Engine: domain.EngineUnknown},
	}); err != nil {
		t.Fatalf("UpsertAsset error: %v", err)
	}

	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() {
		releaseOnce.Do(func() { close(releaseCh) })
	}
	t.Cleanup(releaseAll)

	ext := &blockingPass1Extractor{
		startedCh: make(chan struct{}),
		releaseCh: releaseCh,
	}
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, ext, nil)
	scannerSvc.SetWebQuietWindow(0)
	catalogSvc := usecase.NewCatalogService(mediaDir, repo, nil)
	authSvc, err := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	if err != nil {
		t.Fatalf("NewAuthService error: %v", err)
	}
	srv, err := NewServer(mediaDir, cacheDir, "noop", catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("NewServer error: %v", err)
	}
	handler := srv.Handler()

	// Run a background (non-manual) scan that pauses in Pass 1 extraction.
	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		_, _ = scannerSvc.Scan(context.Background())
	}()

	select {
	case <-ext.startedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for scanner to enter Pass 1 extraction")
	}

	assertFastGet := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		type respResult struct {
			rec *httptest.ResponseRecorder
			dur time.Duration
		}
		ch := make(chan respResult, 1)
		go func() {
			start := time.Now()
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			ch <- respResult{rec: rec, dur: time.Since(start)}
		}()
		select {
		case res := <-ch:
			if res.rec.Code != http.StatusOK {
				t.Fatalf("GET %s returned status %d, expected 200", path, res.rec.Code)
			}
			if res.dur >= 1*time.Second {
				t.Fatalf("GET %s took %v during Pass 1 indexing; expected < 1s", path, res.dur)
			}
			return res.rec
		case <-time.After(1 * time.Second):
			t.Fatalf("GET %s blocked for >= 1s during Pass 1 indexing", path)
			return nil
		}
	}

	homeRec := assertFastGet("/")
	homeBody := homeRec.Body.String()
	if !strings.Contains(homeBody, "existing.png") {
		t.Errorf("expected GET / during Pass 1 to render existing.png")
	}
	if !strings.Contains(homeBody, `id="scan-progress-banner" class="scan-progress-banner" style="display:none;"`) {
		t.Errorf("expected #scan-progress-banner to stay hidden during background auto-scan")
	}

	_ = assertFastGet("/api/v1/catalog")
	_ = assertFastGet("/thumb/existing.png")

	releaseAll()
	select {
	case <-scanDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("background scan did not finish after releasing Pass 1 gate")
	}

	// Verify banner IS shown when a manual scan is active.
	releaseManual := make(chan struct{})
	var releaseManualOnce sync.Once
	releaseManualFn := func() { releaseManualOnce.Do(func() { close(releaseManual) }) }
	t.Cleanup(releaseManualFn)

	writeTestPNG(t, filepath.Join(mediaDir, "manual.png"))
	manualExt := &blockingPass1Extractor{
		startedCh: make(chan struct{}),
		releaseCh: releaseManual,
	}
	manualScanner := usecase.NewScannerService(mediaDir, cacheDir, repo, manualExt, nil)
	manualScanner.SetWebQuietWindow(0)
	manualSrv, err := NewServer(mediaDir, cacheDir, "noop", catalogSvc, manualScanner, authSvc)
	if err != nil {
		t.Fatalf("NewServer manual error: %v", err)
	}
	if !manualScanner.StartScanAsync() {
		t.Fatalf("expected StartScanAsync to start manual scan")
	}
	select {
	case <-manualExt.startedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for manual scan Pass 1 extraction")
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	manualSrv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / manual scan status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `id="scan-progress-banner" class="scan-progress-banner" style="display:none;"`) {
		t.Errorf("expected #scan-progress-banner to be visible during manual scan")
	}
	releaseManualFn()
	deadline := time.Now().Add(3 * time.Second)
	for manualScanner.IsScanning() && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
}
