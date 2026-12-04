package bootstrap

import (
	"strings"
	"testing"
)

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
