package domain_test

import (
	"testing"

	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
)

func TestOllamaModelInfo_IsEmbeddingVision(t *testing.T) {
	cases := []struct {
		name     string
		model    domain.OllamaModelInfo
		expected bool
	}{
		{
			name: "embeddinggemma-2 with vision and embedding capabilities",
			model: domain.OllamaModelInfo{
				Name:         "embeddinggemma-2:latest",
				Capabilities: []string{"embedding", "vision", "audio"},
				HasVision:    true,
				HasEmbedding: true,
			},
			expected: true,
		},
		{
			name: "clip name without embedding capability is not inferred",
			model: domain.OllamaModelInfo{
				Name:      "clip-vit-base-patch32:latest",
				HasVision: true,
			},
			expected: false,
		},
		{
			name: "text only embedding model",
			model: domain.OllamaModelInfo{
				Name:         "nomic-embed-text:latest",
				Capabilities: []string{"embedding"},
				HasEmbedding: true,
				HasVision:    false,
			},
			expected: false,
		},
		{
			name: "vision only completion LLM",
			model: domain.OllamaModelInfo{
				Name:         "LiquidAI/LFM3-Omni-2B-GGUF:Q4_K_M",
				Capabilities: []string{"tools", "thinking", "completion", "vision", "audio"},
				HasVision:    true,
				HasEmbedding: false,
			},
			expected: false,
		},
		{
			name: "text only LLM",
			model: domain.OllamaModelInfo{
				Name:         "AtomicChat/LFM3-1.7B-Uncensored-GGUF:Q4_K_M",
				Capabilities: []string{"tools", "thinking", "completion"},
				HasVision:    false,
				HasEmbedding: false,
			},
			expected: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.model.IsEmbeddingVision()
			if got != tc.expected {
				t.Fatalf("expected IsEmbeddingVision() = %v, got %v for model %+v", tc.expected, got, tc.model)
			}
		})
	}
}

func TestOllamaModelInfo_IsCompletionModel(t *testing.T) {
	cases := []struct {
		name     string
		model    domain.OllamaModelInfo
		expected bool
	}{
		{
			name: "standard LLM completion model",
			model: domain.OllamaModelInfo{
				Name:          "huggingface.co/grumd0/Nemotron-3.5-Bolt-E4B-Heretic-GGUF:Q4_K_M",
				Capabilities:  []string{"tools", "completion", "vision", "audio"},
				HasCompletion: true,
				HasVision:     true,
			},
			expected: true,
		},
		{
			name: "pure decision model",
			model: domain.OllamaModelInfo{
				Name:          "strands-decider:latest",
				Capabilities:  []string{"decision"},
				HasCompletion: false,
			},
			expected: false,
		},
		{
			name: "pure embedding model",
			model: domain.OllamaModelInfo{
				Name:          "embeddinggemma:latest",
				Capabilities:  []string{"embedding"},
				HasCompletion: false,
				HasEmbedding:  true,
			},
			expected: false,
		},
		{
			name: "multimodal vision embedding model without completion",
			model: domain.OllamaModelInfo{
				Name:          "embeddinggemma-2:latest",
				Capabilities:  []string{"embedding", "vision", "audio"},
				HasCompletion: false,
				HasVision:     true,
				HasEmbedding:  true,
			},
			expected: false,
		},
		{
			name: "speech model",
			model: domain.OllamaModelInfo{
				Name:          "phonon:40m-es",
				Capabilities:  []string{"speech"},
				HasCompletion: false,
			},
			expected: false,
		},
		{
			name: "model without capabilities is not inferred from name",
			model: domain.OllamaModelInfo{
				Name: "bge-m3-embedding",
			},
			expected: true,
		},
		{
			name: "embedding flag without completion returns false",
			model: domain.OllamaModelInfo{
				Name:         "generic-model",
				HasEmbedding: true,
			},
			expected: false,
		},
		{
			name: "standard text model without capabilities inferred as completion",
			model: domain.OllamaModelInfo{
				Name: "mistral:7b-instruct",
			},
			expected: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.model.IsCompletionModel()
			if got != tc.expected {
				t.Fatalf("expected IsCompletionModel() = %v, got %v for model %+v", tc.expected, got, tc.model)
			}
		})
	}
}

func TestOllamaModelInfo_VisionAndThinkingCapabilities(t *testing.T) {
	cases := []struct {
		name           string
		model          domain.OllamaModelInfo
		wantVision     bool
		wantThinking   bool
		wantEmbVision  bool
	}{
		{
			name: "vision completion model without thinking",
			model: domain.OllamaModelInfo{
				Name:          "qwen2.5vl:7b",
				Capabilities:  []string{"completion", "vision"},
				HasCompletion: true,
				HasVision:     true,
				HasThinking:   false,
			},
			wantVision:    true,
			wantThinking:  false,
			wantEmbVision: false,
		},
		{
			name: "thinking completion model without vision",
			model: domain.OllamaModelInfo{
				Name:          "qwen3:8b",
				Capabilities:  []string{"completion", "thinking", "tools"},
				HasCompletion: true,
				HasVision:     false,
				HasThinking:   true,
			},
			wantVision:    false,
			wantThinking:  true,
			wantEmbVision: false,
		},
		{
			name: "embedding+vision without completion is NOT a vision chat model",
			model: domain.OllamaModelInfo{
				Name:          "embeddinggemma-2:latest",
				Capabilities:  []string{"embedding", "vision"},
				HasCompletion: false,
				HasVision:     true,
				HasEmbedding:  true,
			},
			wantVision:    false,
			wantThinking:  false,
			wantEmbVision: true,
		},
		{
			name: "explicit capabilities without embedding does not trigger name heuristic",
			model: domain.OllamaModelInfo{
				Name:          "clip-chat-vision:latest",
				Capabilities:  []string{"completion", "vision"},
				HasCompletion: true,
				HasVision:     true,
			},
			wantVision:    true,
			wantThinking:  false,
			wantEmbVision: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.model.IsVisionModel(); got != tc.wantVision {
				t.Errorf("IsVisionModel() = %v, want %v", got, tc.wantVision)
			}
			if got := tc.model.SupportsThinking(); got != tc.wantThinking {
				t.Errorf("SupportsThinking() = %v, want %v", got, tc.wantThinking)
			}
			if got := tc.model.IsEmbeddingVision(); got != tc.wantEmbVision {
				t.Errorf("IsEmbeddingVision() = %v, want %v", got, tc.wantEmbVision)
			}
		})
	}
}

func TestAppSettings_MultiProviderAndRoleResolution(t *testing.T) {
	s := domain.AppSettings{
		Providers: []domain.AIProvider{
			{ID: "ollama-local", Label: "Ollama Local", Type: domain.ProviderOllama, BaseURL: "http://127.0.0.1:11434"},
			{ID: "omlx-mac", Label: "Mac Mini oMLX", Type: domain.ProviderOpenAI, BaseURL: "http://192.168.1.50:8000", APIKey: "secret-omlx"},
			{ID: "ollama-embed", Label: "Ollama Embed", Type: domain.ProviderOllama, BaseURL: "http://192.168.1.60:11434", APIKey: "embed-key"},
		},
		ProvidersConfigured: true,
		VisionRole: domain.AIRoleConfig{
			ProviderID: "ollama-local",
			Model:      "qwen2.5vl:7b",
			ThinkLevel: "off",
		},
		CompletionRole: domain.AIRoleConfig{
			ProviderID: "omlx-mac",
			Model:      "qwen3-27b",
			ThinkLevel: "medium",
		},
		EmbeddingRole: domain.AIRoleConfig{
			ProviderID: "ollama-embed",
			Model:      "embeddinggemma-2",
		},
		EmbeddingEnabled: true,
	}
	s.Normalize()

	vis := s.ResolveRole(domain.AIRoleVision)
	if vis.ProviderID != "ollama-local" || vis.ProviderType != domain.ProviderOllama || vis.BaseURL != "http://127.0.0.1:11434" || vis.Model != "qwen2.5vl:7b" || vis.ThinkLevel != "off" {
		t.Errorf("unexpected vision route: %+v", vis)
	}

	comp := s.ResolveRole(domain.AIRoleCompletion)
	if comp.ProviderID != "omlx-mac" || comp.ProviderType != domain.ProviderOpenAI || comp.BaseURL != "http://192.168.1.50:8000" || comp.APIKey != "secret-omlx" || comp.Model != "qwen3-27b" || comp.ThinkLevel != "medium" {
		t.Errorf("unexpected completion route: %+v", comp)
	}

	emb := s.ResolveEmbeddingRoute()
	if emb.ProviderID != "ollama-embed" || emb.ProviderType != domain.ProviderOllama || emb.BaseURL != "http://192.168.1.60:11434" || emb.APIKey != "embed-key" || emb.Model != "embeddinggemma-2" {
		t.Errorf("unexpected embedding route: %+v", emb)
	}

	// Remix defaults -> Vision role; Studio defaults -> Completion role
	rp, rm, rt := s.GetRemixDefaults()
	if rp != domain.ProviderOllama || rm != "qwen2.5vl:7b" || rt != "off" {
		t.Errorf("expected GetRemixDefaults to match VisionRole, got %v, %q, %q", rp, rm, rt)
	}
	sp, sm, st := s.GetStudioDefaults()
	if sp != domain.ProviderOpenAI || sm != "qwen3-27b" || st != "medium" {
		t.Errorf("expected GetStudioDefaults to match CompletionRole, got %v, %q, %q", sp, sm, st)
	}
}
