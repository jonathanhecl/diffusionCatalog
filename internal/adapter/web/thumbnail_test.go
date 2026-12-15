package web

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/metadata"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/storage/sqlite"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/vision"
	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
	"github.com/jonathanhecl/diffusionCatalog/internal/usecase"
)

func writeLargeTestPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 120, A: 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create png: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
}

func TestThumbnailEndpointServesSmallCachedJPEGAndCatalogUsesIt(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, "cache")
	dbPath := filepath.Join(tmpDir, "thumbs.db")
	_ = os.MkdirAll(mediaDir, 0755)
	_ = os.MkdirAll(cacheDir, 0755)

	writeLargeTestPNG(t, filepath.Join(mediaDir, "sample.png"), 1200, 800)

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open error: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db, dbPath)
	defer repo.Close()
	rootID, err := repo.UpsertMediaRoot(ctx, &domain.MediaRoot{Path: mediaDir, Label: "media", Enabled: true})
	if err != nil {
		t.Fatalf("UpsertMediaRoot error: %v", err)
	}
	if _, err := repo.UpsertAsset(ctx, &domain.MediaAsset{
		RootID:    rootID,
		RelPath:   "sample.png",
		FileName:  "sample.png",
		MediaType: domain.MediaTypeImage,
		Metadata:  domain.GenerationParams{Engine: domain.EngineUnknown},
	}); err != nil {
		t.Fatalf("UpsertAsset error: %v", err)
	}

	catalogSvc := usecase.NewCatalogService(mediaDir, repo, nil)
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, metadata.NewExtractor(), vision.NewNoopEngine())
	authSvc, err := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	if err != nil {
		t.Fatalf("NewAuthService error: %v", err)
	}
	srv, err := NewServer(mediaDir, cacheDir, "noop", catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("NewServer error: %v", err)
	}
	handler := srv.Handler()

	// Catalog grid must request thumbnails instead of full-resolution media.
	homeReq := httptest.NewRequest(http.MethodGet, "/", nil)
	homeRec := httptest.NewRecorder()
	handler.ServeHTTP(homeRec, homeReq)
	if homeRec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d", homeRec.Code)
	}
	body := homeRec.Body.String()
	if !strings.Contains(body, `src="/thumb/sample.png"`) {
		t.Errorf("expected catalog grid to use /thumb/sample.png")
	}
	if strings.Contains(body, `src="/media/sample.png"`) {
		t.Errorf("did not expect catalog grid to embed full /media/sample.png")
	}

	thumbReq := httptest.NewRequest(http.MethodGet, "/thumb/sample.png", nil)
	thumbRec := httptest.NewRecorder()
	handler.ServeHTTP(thumbRec, thumbReq)
	if thumbRec.Code != http.StatusOK {
		t.Fatalf("GET /thumb/sample.png status = %d body=%s", thumbRec.Code, thumbRec.Body.String())
	}
	if ct := thumbRec.Header().Get("Content-Type"); !strings.Contains(ct, "image/jpeg") {
		t.Errorf("expected JPEG thumbnail content type, got %q", ct)
	}
	if cc := thumbRec.Header().Get("Cache-Control"); !strings.Contains(cc, "max-age=") {
		t.Errorf("expected Cache-Control on thumbnail response, got %q", cc)
	}
	cfg, err := jpeg.DecodeConfig(strings.NewReader(thumbRec.Body.String()))
	if err != nil {
		t.Fatalf("decode thumbnail JPEG: %v", err)
	}
	if cfg.Width > thumbMaxDimension || cfg.Height > thumbMaxDimension {
		t.Errorf("expected thumbnail <= %dpx, got %dx%d", thumbMaxDimension, cfg.Width, cfg.Height)
	}
	if cfg.Width != 512 || cfg.Height != 341 {
		t.Errorf("expected proportional 512x341 thumbnail for 1200x800 source, got %dx%d", cfg.Width, cfg.Height)
	}
	cached, err := filepath.Glob(filepath.Join(cacheDir, "thumbs", "*.jpg"))
	if err != nil || len(cached) != 1 {
		t.Errorf("expected one cached thumbnail file, got %v err=%v", cached, err)
	}

	// Media endpoint must still serve the original with cache headers.
	mediaReq := httptest.NewRequest(http.MethodGet, "/media/sample.png", nil)
	mediaRec := httptest.NewRecorder()
	handler.ServeHTTP(mediaRec, mediaReq)
	if mediaRec.Code != http.StatusOK {
		t.Fatalf("GET /media/sample.png status = %d", mediaRec.Code)
	}
	if cc := mediaRec.Header().Get("Cache-Control"); !strings.Contains(cc, "max-age=") {
		t.Errorf("expected Cache-Control on media response, got %q", cc)
	}
	if _, err := jpeg.DecodeConfig(io.NopCloser(strings.NewReader(mediaRec.Body.String()))); err == nil {
		t.Errorf("expected original PNG bytes from /media, not JPEG")
	}
}

func TestAPITagsReturnsFacetTagsForLazySidebar(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, "cache")
	dbPath := filepath.Join(tmpDir, "tags.db")
	_ = os.MkdirAll(mediaDir, 0755)
	_ = os.MkdirAll(cacheDir, 0755)

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open error: %v", err)
	}
	defer db.Close()
	repo := sqlite.NewRepository(db, dbPath)
	defer repo.Close()

	rootID, _ := repo.UpsertMediaRoot(ctx, &domain.MediaRoot{Path: mediaDir, Label: "media", Enabled: true})
	assetID, _ := repo.UpsertAsset(ctx, &domain.MediaAsset{RootID: rootID, RelPath: "a.png", FileName: "a.png", MediaType: domain.MediaTypeImage})
	lora, _ := repo.UpsertTag(ctx, "lora_a", "lora", "#7c3aed")
	_ = repo.AttachTagToAsset(ctx, assetID, lora.ID)
	general, _ := repo.UpsertTag(ctx, "general_a", "general", "#2563eb")
	_ = repo.AttachTagToAsset(ctx, assetID, general.ID)

	catalogSvc := usecase.NewCatalogService(mediaDir, repo, nil)
	scannerSvc := usecase.NewScannerService(mediaDir, cacheDir, repo, metadata.NewExtractor(), vision.NewNoopEngine())
	authSvc, _ := usecase.NewAuthService(ctx, repo, "admin", "admin123")
	srv, err := NewServer(mediaDir, cacheDir, "noop", catalogSvc, scannerSvc, authSvc)
	if err != nil {
		t.Fatalf("NewServer error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/tags?facet=lora", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Tags  []domain.Tag `json:"tags"`
		Total int          `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if len(payload.Tags) != 1 || payload.Tags[0].Name != "lora_a" {
		t.Errorf("expected only lora_a tag, got %+v", payload.Tags)
	}
}
