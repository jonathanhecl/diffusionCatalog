package usecase

import (
	"context"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/metadata"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/storage/sqlite"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/vision"
	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
)

func TestFormatETA(t *testing.T) {
	tests := []struct {
		secs     int64
		expected string
	}{
		{-1, "< 5s"},
		{0, "< 5s"},
		{5, "5s"},
		{59, "59s"},
		{60, "1m"},
		{75, "1m 15s"},
		{3600, "1h 00m"},
		{3665, "1h 01m"},
	}

	for _, tc := range tests {
		actual := formatETA(tc.secs)
		if actual != tc.expected {
			t.Errorf("formatETA(%d) = %q; want %q", tc.secs, actual, tc.expected)
		}
	}
}

func TestScannerLiveProgressAndETA(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, "cache")
	dbPath := filepath.Join(tmpDir, "test.db")

	_ = os.MkdirAll(mediaDir, 0755)
	_ = os.MkdirAll(cacheDir, 0755)

	// Create 5 synthetic image files
	for i := 1; i <= 5; i++ {
		imgPath := filepath.Join(mediaDir, itoa64(int64(i))+".png")
		img := renderSyntheticArtwork(100, 100, color.RGBA{10, 20, 30, 255}, color.RGBA{40, 50, 60, 255}, i)
		f, err := os.Create(imgPath)
		if err != nil {
			t.Fatalf("os.Create error: %v", err)
		}
		if err := png.Encode(f, img); err != nil {
			f.Close()
			t.Fatalf("png.Encode error: %v", err)
		}
		f.Close()
	}

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open error: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db, dbPath)
	extractor := metadata.NewExtractor()
	scanner := NewScannerService(mediaDir, cacheDir, repo, extractor, vision.NewNoopEngine())

	// Test progress recording unit logic
	scanner.status.TotalFiles = 100
	scanner.status.IsScanning = true
	scanner.status.Phase = "indexing"
	startTime := time.Now().Add(-2 * time.Second)

	scanned, total, pct := scanner.recordProgress("test.png", "media", false, startTime)
	if scanned != 1 || total != 100 || pct != 1 {
		t.Errorf("unexpected recordProgress output: scanned=%d, total=%d, pct=%d", scanned, total, pct)
	}

	st := scanner.Status()
	if st.Speed <= 0 {
		t.Errorf("expected positive speed, got %f", st.Speed)
	}
	if st.EtaSeconds <= 0 {
		t.Errorf("expected positive eta_seconds, got %d", st.EtaSeconds)
	}
	if st.EtaFormatted == "" {
		t.Errorf("expected non-empty eta_formatted")
	}

	// Now run full Scan
	report, err := scanner.Scan(ctx)
	if err != nil {
		t.Fatalf("scanner.Scan failed: %v", err)
	}
	if report.ScannedFiles != 5 {
		t.Errorf("expected 5 scanned files, got %d", report.ScannedFiles)
	}

	finalStatus := scanner.Status()
	if finalStatus.IsScanning {
		t.Errorf("expected IsScanning to be false after completion")
	}
	if finalStatus.Phase != "completed" {
		t.Errorf("expected Phase to be 'completed', got %q", finalStatus.Phase)
	}
	if finalStatus.ProgressPct != 100 {
		t.Errorf("expected ProgressPct to be 100, got %d", finalStatus.ProgressPct)
	}
	if finalStatus.EtaSeconds != 0 {
		t.Errorf("expected EtaSeconds to be 0 after completion, got %d", finalStatus.EtaSeconds)
	}
}

type gatedExtractor struct {
	startedOnce sync.Once
	startedCh   chan struct{}
	releaseCh   chan struct{}
	calls       atomic.Int32
}

func (g *gatedExtractor) Extract(ctx context.Context, absPath string, mediaType domain.MediaType) (domain.GenerationParams, int, int, error) {
	g.calls.Add(1)
	g.startedOnce.Do(func() {
		if g.startedCh != nil {
			close(g.startedCh)
		}
	})
	if g.releaseCh != nil {
		select {
		case <-g.releaseCh:
		case <-ctx.Done():
			return domain.GenerationParams{}, 0, 0, ctx.Err()
		}
	}
	return domain.GenerationParams{Engine: domain.EngineUnknown}, 100, 100, nil
}

func setupTestScannerMedia(t *testing.T, count int) (string, string, *sqlite.Repository) {
	t.Helper()
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaDir := filepath.Join(tmpDir, "media")
	cacheDir := filepath.Join(tmpDir, "cache")
	dbPath := filepath.Join(tmpDir, "scanner.db")
	if err := os.MkdirAll(mediaDir, 0755); err != nil {
		t.Fatalf("mkdir media: %v", err)
	}
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		t.Fatalf("mkdir cache: %v", err)
	}
	for i := 1; i <= count; i++ {
		imgPath := filepath.Join(mediaDir, itoa64(int64(i))+".png")
		img := renderSyntheticArtwork(32, 32, color.RGBA{10, 20, 30, 255}, color.RGBA{40, 50, 60, 255}, i)
		f, err := os.Create(imgPath)
		if err != nil {
			t.Fatalf("os.Create error: %v", err)
		}
		if err := png.Encode(f, img); err != nil {
			f.Close()
			t.Fatalf("png.Encode error: %v", err)
		}
		f.Close()
	}
	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open error: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := sqlite.NewRepository(db, dbPath)
	t.Cleanup(func() { _ = repo.Close() })
	return mediaDir, cacheDir, repo
}

func TestScannerYieldsToActiveWebRequests(t *testing.T) {
	mediaDir, cacheDir, repo := setupTestScannerMedia(t, 3)
	scanner := NewScannerService(mediaDir, cacheDir, repo, metadata.NewExtractor(), vision.NewNoopEngine())
	scanner.SetWebQuietWindow(40 * time.Millisecond)

	done := scanner.BeginWebRequest()
	released := false
	defer func() {
		if !released {
			done()
		}
	}()

	scanDone := make(chan ScanReport, 1)
	scanErr := make(chan error, 1)
	go func() {
		rep, err := scanner.Scan(context.Background())
		if err != nil {
			scanErr <- err
			return
		}
		scanDone <- rep
	}()

	select {
	case rep := <-scanDone:
		t.Fatalf("expected scan to pause while web request is active, finished early with %+v", rep)
	case err := <-scanErr:
		t.Fatalf("unexpected scan error: %v", err)
	case <-time.After(120 * time.Millisecond):
	}

	released = true
	done()

	select {
	case err := <-scanErr:
		t.Fatalf("scan failed after releasing web request: %v", err)
	case rep := <-scanDone:
		if rep.ScannedFiles != 3 {
			t.Errorf("expected 3 scanned files, got %d", rep.ScannedFiles)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("scan did not resume and finish after web request completed")
	}
}

func TestScannerIndexedFilesOnlyCountsChangedAssets(t *testing.T) {
	ctx := context.Background()
	mediaDir, cacheDir, repo := setupTestScannerMedia(t, 4)
	scanner := NewScannerService(mediaDir, cacheDir, repo, metadata.NewExtractor(), vision.NewNoopEngine())
	scanner.SetWebQuietWindow(0)

	firstReport, err := scanner.Scan(ctx)
	if err != nil {
		t.Fatalf("first scan error: %v", err)
	}
	if firstReport.ScannedFiles != 4 {
		t.Fatalf("expected first scan ScannedFiles=4, got %d", firstReport.ScannedFiles)
	}
	if st := scanner.Status(); st.IndexedFiles != 4 {
		t.Fatalf("expected first scan IndexedFiles=4, got %d", st.IndexedFiles)
	}

	secondReport, err := scanner.Scan(ctx)
	if err != nil {
		t.Fatalf("second scan error: %v", err)
	}
	if secondReport.UnchangedFiles != 4 {
		t.Fatalf("expected second scan UnchangedFiles=4, got %d", secondReport.UnchangedFiles)
	}
	if st := scanner.Status(); st.IndexedFiles != 0 {
		t.Fatalf("expected second scan IndexedFiles=0 for unchanged files, got %d", st.IndexedFiles)
	}
}

func TestScannerConcurrentScanGuard(t *testing.T) {
	mediaDir, cacheDir, repo := setupTestScannerMedia(t, 2)
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	t.Cleanup(release)

	ext := &gatedExtractor{
		startedCh: make(chan struct{}),
		releaseCh: releaseCh,
	}
	scanner := NewScannerService(mediaDir, cacheDir, repo, ext, vision.NewNoopEngine())
	scanner.SetWebQuietWindow(0)

	firstDone := make(chan ScanReport, 1)
	go func() {
		rep, err := scanner.Scan(context.Background())
		if err != nil {
			t.Errorf("first scan error: %v", err)
		}
		firstDone <- rep
	}()

	select {
	case <-ext.startedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for first scan to start extracting")
	}

	if started := scanner.StartScanAsync(); started {
		t.Fatalf("expected StartScanAsync to return false while another scan is running")
	}
	secondReport, err := scanner.Scan(context.Background())
	if err != nil {
		t.Fatalf("concurrent Scan returned error: %v", err)
	}
	if secondReport.ScannedFiles != 0 {
		t.Errorf("expected concurrent Scan to return without scanning, got %+v", secondReport)
	}

	release()
	select {
	case rep := <-firstDone:
		if rep.ScannedFiles != 2 {
			t.Errorf("expected first scan ScannedFiles=2, got %d", rep.ScannedFiles)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("first scan did not finish after release")
	}
	if got := ext.calls.Load(); got != 2 {
		t.Errorf("expected extractor to be called once per file (2), got %d", got)
	}
}
