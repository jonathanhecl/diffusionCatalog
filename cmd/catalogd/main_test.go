package main

import (
	"strings"
	"testing"
)

func TestFormatStartupBanner(t *testing.T) {
	tests := []struct {
		name       string
		webURL     string
		configFile string
		mediaDir   string
		dbPath     string
	}{
		{
			name:       "default local configuration",
			webURL:     "http://127.0.0.1:1080",
			configFile: "config.json",
			mediaDir:   "/Users/hide/media",
			dbPath:     "./catalog-local.db",
		},
		{
			name:       "custom port and external paths",
			webURL:     "http://127.0.0.1:8080",
			configFile: "/etc/catalog/config.json",
			mediaDir:   "/mnt/external/renders",
			dbPath:     "/var/lib/catalog.db",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			banner := formatStartupBanner(tt.webURL, tt.configFile, tt.mediaDir, tt.dbPath)

			if !strings.Contains(banner, tt.webURL) {
				t.Fatalf("expected banner to contain web URL %q, got:\n%s", tt.webURL, banner)
			}
			if !strings.Contains(banner, tt.configFile) || !strings.Contains(banner, tt.mediaDir) || !strings.Contains(banner, tt.dbPath) {
				t.Fatalf("expected banner to include config/media/db paths, got:\n%s", banner)
			}
			if strings.Contains(banner, "8091") {
				t.Fatalf("did not expect vision worker port in web startup banner:\n%s", banner)
			}

			// Verify the URL sits cleanly on its own line with no trailing punctuation so terminals linkify cleanly.
			var urlLineFound bool
			for _, line := range strings.Split(banner, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.Contains(trimmed, tt.webURL) {
					urlLineFound = true
					if !strings.HasSuffix(trimmed, tt.webURL) {
						t.Errorf("expected web URL to be at end of its line without trailing text/punctuation, got %q", trimmed)
					}
				}
			}
			if !urlLineFound {
				t.Errorf("expected dedicated line containing %q", tt.webURL)
			}
		})
	}
}
