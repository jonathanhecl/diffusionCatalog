package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExtractEmbeddedWorkerSkipsUpToDateFiles(t *testing.T) {
	dir := t.TempDir()
	if err := extractEmbeddedWorker(dir); err != nil {
		t.Fatalf("initial extractEmbeddedWorker error: %v", err)
	}
	markerPath := filepath.Join(dir, ".embedded.sha256")
	if _, err := os.Stat(markerPath); err != nil {
		t.Fatalf("expected embedded worker hash marker: %v", err)
	}
	target := filepath.Join(dir, "app.py")
	firstInfo, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat extracted file: %v", err)
	}

	time.Sleep(20 * time.Millisecond)
	if err := extractEmbeddedWorker(dir); err != nil {
		t.Fatalf("second extractEmbeddedWorker error: %v", err)
	}
	secondInfo, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat extracted file after skip: %v", err)
	}
	if !firstInfo.ModTime().Equal(secondInfo.ModTime()) {
		t.Fatalf("expected up-to-date embedded worker to skip rewriting files")
	}

	// Removing the marker must force re-extraction.
	_ = os.Remove(markerPath)
	time.Sleep(20 * time.Millisecond)
	if err := extractEmbeddedWorker(dir); err != nil {
		t.Fatalf("third extractEmbeddedWorker error: %v", err)
	}
	thirdInfo, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat extracted file after re-extract: %v", err)
	}
	if firstInfo.ModTime().Equal(thirdInfo.ModTime()) {
		t.Fatalf("expected extraction when hash marker is missing")
	}
}

func TestFormatVisionWorkerReadyLog(t *testing.T) {
	tests := []struct {
		name string
		port string
	}{
		{name: "default port", port: "8091"},
		{name: "custom port with spaces", port: " 9091 "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := formatVisionWorkerReadyLog(tt.port)
			trimmedPort := strings.TrimSpace(tt.port)

			if !strings.Contains(msg, trimmedPort) {
				t.Fatalf("expected log message to mention port %q, got %q", trimmedPort, msg)
			}
			if strings.Contains(msg, "http://") || strings.Contains(msg, "https://") {
				t.Errorf("expected no clickable http/https scheme in vision worker log, got %q", msg)
			}
			if strings.Contains(msg, "127.0.0.1:"+trimmedPort) || strings.Contains(msg, "localhost:"+trimmedPort) {
				t.Errorf("expected no clickable host:port address in vision worker log, got %q", msg)
			}
		})
	}
}
