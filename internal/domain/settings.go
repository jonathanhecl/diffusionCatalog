package domain

import (
	"strings"
	"time"
)

// AIProviderType identifies which inference protocol a provider speaks ("ollama" or "openai").
type AIProviderType string

const (
	ProviderOllama AIProviderType = "ollama"
	ProviderOpenAI AIProviderType = "openai"
	ProviderOMLX   AIProviderType = "omlx" // legacy alias for ProviderOpenAI
)

// AI Role identifiers used across Settings, Prompt Studio, Scene Director, and Semantic Search.
const (
	AIRoleVision     = "vision"
	AIRoleCompletion = "completion"
	AIRoleEmbedding  = "embedding"
)

// AIProvider describes a user-configured AI inference endpoint (Ollama or OpenAI-compatible).
type AIProvider struct {
	ID      string         `json:"id"`
	Label   string         `json:"label"`
	Type    AIProviderType `json:"type"` // "ollama" or "openai"
	BaseURL string         `json:"base_url"`
	APIKey  string         `json:"api_key"`
}

// AIRoleConfig binds an application AI role (Vision, Completion, or Embedding) to a configured provider, model, and thinking level.
type AIRoleConfig struct {
	ProviderID string `json:"provider_id"`
	Model      string `json:"model"`
	ThinkLevel string `json:"think_level,omitempty"` // "", "default", "off", "low", "medium", "high"
}

// ResolvedAIRoute holds the concrete provider endpoint, credentials, model, and thinking level for an execution request.
type ResolvedAIRoute struct {
	ProviderID    string         `json:"provider_id"`
	ProviderLabel string         `json:"provider_label"`
	ProviderType  AIProviderType `json:"provider_type"`
	BaseURL       string         `json:"base_url"`
	APIKey        string         `json:"api_key"`
	Model         string         `json:"model"`
	ThinkLevel    string         `json:"think_level"`
}

// NormalizeProviderType maps provider type strings/aliases to canonical ProviderOllama or ProviderOpenAI.
func NormalizeProviderType(t AIProviderType) AIProviderType {
	switch strings.ToLower(strings.TrimSpace(string(t))) {
	case string(ProviderOpenAI), string(ProviderOMLX):
		return ProviderOpenAI
	default:
		return ProviderOllama
	}
}

// SanitizeModelValue trims whitespace and surrounding single/double quotes from model/think strings.
func SanitizeModelValue(raw string) string {
	return strings.Trim(strings.TrimSpace(raw), "\"' \t\r\n")
}

// SlugifyProviderID generates a clean unique lowercase identifier from a provider label.
func SlugifyProviderID(label string, existing map[string]bool) string {
	lower := strings.ToLower(strings.TrimSpace(label))
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = "provider"
	}
	if existing == nil || !existing[base] {
		return base
	}
	for i := 2; ; i++ {
		cand := base + "-" + intToString(i)
		if !existing[cand] {
			return cand
		}
	}
}

func intToString(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// AppSettings stores configurable application options, dynamic AI providers, and role-based model routing preferences.
type AppSettings struct {
	// Dynamic multi-provider registry & role assignments
	Providers           []AIProvider `json:"providers"`
	ProvidersConfigured bool         `json:"providers_configured,omitempty"`
	VisionRole          AIRoleConfig `json:"vision_role"`
	CompletionRole      AIRoleConfig `json:"completion_role"`
	EmbeddingRole       AIRoleConfig `json:"embedding_role"`

	// 1. Ollama Provider (legacy / synced compatibility fields)
	OllamaEnabled      bool   `json:"ollama_enabled"`
	OllamaBaseURL      string `json:"ollama_base_url"`
	OllamaDefaultModel string `json:"ollama_default_model"`
	OllamaDefaultThink string `json:"ollama_default_think"` // "default", "off", "low", "medium", "high"

	// 2. OpenAI-Compatible Provider (oMLX, vLLM, OpenAI) (legacy / synced compatibility fields)
	OpenAIEnabled      bool   `json:"openai_enabled"`
	OpenAIBaseURL      string `json:"openai_base_url"`
	OpenAIAPIKey       string `json:"openai_api_key"`
	OpenAIDefaultModel string `json:"openai_default_model"`
	OpenAIDefaultThink string `json:"openai_default_think"` // "default", "off", "low", "medium", "high"

	// 3 & 4. Context Defaults (legacy / synced compatibility fields)
	RemixDefaultProvider  AIProviderType `json:"remix_default_provider"`  // "ollama" or "openai"
	StudioDefaultProvider AIProviderType `json:"studio_default_provider"` // "ollama" or "openai"

	// General
	DefaultTargetGenerator string `json:"default_target_generator"`
	AutoCaptionOnScan      bool   `json:"auto_caption_on_scan"`

	// Multimodal Embedding Settings
	EmbeddingEnabled  bool           `json:"embedding_enabled"`
	EmbeddingProvider AIProviderType `json:"embedding_provider"`
	EmbeddingModel    string         `json:"embedding_model"`

	// Legacy / Compatibility fields (kept in sync for backwards compatibility)
	OMLXBaseURL          string         `json:"omlx_base_url,omitempty"`
	OMLXAPIKey           string         `json:"omlx_api_key,omitempty"`
	VisionProvider       AIProviderType `json:"vision_provider,omitempty"`
	VisionModel          string         `json:"vision_model,omitempty"`
	VisionThink          string         `json:"vision_think,omitempty"`
	Image2PromptProvider AIProviderType `json:"image2prompt_provider,omitempty"`
	Image2PromptModel    string         `json:"image2prompt_model,omitempty"`
	Image2PromptThink    string         `json:"image2prompt_think,omitempty"`
	Text2PromptProvider  AIProviderType `json:"text2prompt_provider,omitempty"`
	Text2PromptModel     string         `json:"text2prompt_model,omitempty"`
	Text2PromptThink     string         `json:"text2prompt_think,omitempty"`
}

// EffectiveProviders returns the normalized slice of configured AI providers,
// synthesizing defaults from legacy fields if dynamic Providers have not been explicitly configured yet.
func (s AppSettings) EffectiveProviders() []AIProvider {
	if s.ProvidersConfigured || len(s.Providers) > 0 {
		out := make([]AIProvider, 0, len(s.Providers))
		seen := make(map[string]bool)
		for _, p := range s.Providers {
			p.Label = strings.TrimSpace(p.Label)
			p.BaseURL = strings.TrimSpace(p.BaseURL)
			p.APIKey = strings.TrimSpace(p.APIKey)
			p.Type = NormalizeProviderType(p.Type)
			if p.BaseURL == "" && p.Label == "" {
				continue
			}
			if p.Label == "" {
				if p.Type == ProviderOpenAI {
					p.Label = "OpenAI Compatible"
				} else {
					p.Label = "Ollama"
				}
			}
			id := strings.ToLower(strings.TrimSpace(p.ID))
			if id == "" || seen[id] {
				id = SlugifyProviderID(p.Label, seen)
			}
			p.ID = id
			seen[id] = true
			out = append(out, p)
		}
		return out
	}

	var out []AIProvider
	if s.OllamaEnabled || strings.TrimSpace(s.OllamaBaseURL) != "" {
		base := strings.TrimSpace(s.OllamaBaseURL)
		if base == "" {
			base = "http://127.0.0.1:11434"
		}
		out = append(out, AIProvider{
			ID:      "ollama",
			Label:   "Ollama",
			Type:    ProviderOllama,
			BaseURL: base,
		})
	}
	openaiURL := strings.TrimSpace(s.OpenAIBaseURL)
	if openaiURL == "" {
		openaiURL = strings.TrimSpace(s.OMLXBaseURL)
	}
	openaiKey := strings.TrimSpace(s.OpenAIAPIKey)
	if openaiKey == "" {
		openaiKey = strings.TrimSpace(s.OMLXAPIKey)
	}
	if s.OpenAIEnabled || openaiURL != "" {
		if openaiURL == "" {
			openaiURL = "http://127.0.0.1:8000"
		}
		out = append(out, AIProvider{
			ID:      "openai",
			Label:   "OpenAI Compatible",
			Type:    ProviderOpenAI,
			BaseURL: openaiURL,
			APIKey:  openaiKey,
		})
	}
	return out
}

// FindProvider locates a provider by exact ID (case-insensitive), or falls back to matching by legacy provider type ("ollama"/"openai"/"omlx").
func (s AppSettings) FindProvider(idOrType string) (AIProvider, bool) {
	needle := strings.ToLower(SanitizeModelValue(idOrType))
	if needle == "" {
		return AIProvider{}, false
	}
	providers := s.EffectiveProviders()
	for _, p := range providers {
		if strings.EqualFold(p.ID, needle) {
			return p, true
		}
	}
	if needle == string(ProviderOllama) || needle == string(ProviderOpenAI) || needle == string(ProviderOMLX) {
		targetType := NormalizeProviderType(AIProviderType(needle))
		for _, p := range providers {
			if NormalizeProviderType(p.Type) == targetType {
				return p, true
			}
		}
	}
	return AIProvider{}, false
}

// Normalize canonicalizes dynamic providers and roles, migrates legacy fields when needed,
// and keeps legacy fields synchronized for backwards compatibility.
func (s *AppSettings) Normalize() {
	wasConfigured := s.ProvidersConfigured
	s.Providers = s.EffectiveProviders()
	s.ProvidersConfigured = true

	sanitizeRole := func(rc *AIRoleConfig) {
		rc.ProviderID = SanitizeModelValue(rc.ProviderID)
		rc.Model = SanitizeModelValue(rc.Model)
		rc.ThinkLevel = SanitizeModelValue(rc.ThinkLevel)
	}
	sanitizeRole(&s.VisionRole)
	sanitizeRole(&s.CompletionRole)
	sanitizeRole(&s.EmbeddingRole)

	// Migrate legacy Vision role if empty and not yet explicitly configured
	if !wasConfigured && s.VisionRole.ProviderID == "" && s.VisionRole.Model == "" {
		prov := s.RemixDefaultProvider
		if prov == "" {
			prov = s.Image2PromptProvider
		}
		if prov == "" {
			prov = s.VisionProvider
		}
		if prov == "" {
			prov = ProviderOllama
		}
		mod, think := s.legacyProviderDefaults(prov)
		if s.VisionModel != "" && (prov == ProviderOllama && s.OllamaDefaultModel == "") {
			mod = s.VisionModel
		}
		if p, ok := s.FindProvider(string(prov)); ok {
			s.VisionRole.ProviderID = p.ID
		} else {
			s.VisionRole.ProviderID = string(NormalizeProviderType(prov))
		}
		s.VisionRole.Model = SanitizeModelValue(mod)
		s.VisionRole.ThinkLevel = SanitizeModelValue(think)
	}

	// Migrate legacy Completion role if empty and not yet explicitly configured
	if !wasConfigured && s.CompletionRole.ProviderID == "" && s.CompletionRole.Model == "" {
		prov := s.StudioDefaultProvider
		if prov == "" {
			prov = s.Text2PromptProvider
		}
		if prov == "" {
			prov = ProviderOpenAI
		}
		mod, think := s.legacyProviderDefaults(prov)
		if p, ok := s.FindProvider(string(prov)); ok {
			s.CompletionRole.ProviderID = p.ID
		} else {
			s.CompletionRole.ProviderID = string(NormalizeProviderType(prov))
		}
		s.CompletionRole.Model = SanitizeModelValue(mod)
		s.CompletionRole.ThinkLevel = SanitizeModelValue(think)
	}

	// Migrate legacy Embedding role if empty and not yet explicitly configured
	if !wasConfigured && s.EmbeddingRole.ProviderID == "" && s.EmbeddingRole.Model == "" {
		prov := s.EmbeddingProvider
		if prov == "" {
			prov = ProviderOllama
		}
		if p, ok := s.FindProvider(string(prov)); ok {
			s.EmbeddingRole.ProviderID = p.ID
		} else {
			s.EmbeddingRole.ProviderID = string(NormalizeProviderType(prov))
		}
		s.EmbeddingRole.Model = SanitizeModelValue(s.EmbeddingModel)
	}

	// Reconcile role ProviderIDs against existing providers (e.g. legacy "omlx" -> "openai" or renamed ID)
	reconcileRoleProvider := func(rc *AIRoleConfig) {
		if rc.ProviderID == "" {
			return
		}
		if p, ok := s.FindProvider(rc.ProviderID); ok {
			rc.ProviderID = p.ID
			return
		}
		// Keep empty if no matching provider exists and it wasn't a legacy type alias
		if len(s.Providers) > 0 {
			lower := strings.ToLower(rc.ProviderID)
			if lower == "ollama" || lower == "openai" || lower == "omlx" {
				rc.ProviderID = ""
			}
		}
	}
	reconcileRoleProvider(&s.VisionRole)
	reconcileRoleProvider(&s.CompletionRole)
	reconcileRoleProvider(&s.EmbeddingRole)

	// Sync legacy fields from normalized providers & roles
	s.OllamaEnabled = false
	s.OllamaBaseURL = ""
	s.OpenAIEnabled = false
	s.OpenAIBaseURL = ""
	s.OpenAIAPIKey = ""
	s.OMLXBaseURL = ""
	s.OMLXAPIKey = ""
	for _, p := range s.Providers {
		if p.Type == ProviderOllama && !s.OllamaEnabled {
			s.OllamaEnabled = true
			s.OllamaBaseURL = p.BaseURL
		}
		if p.Type == ProviderOpenAI && !s.OpenAIEnabled {
			s.OpenAIEnabled = true
			s.OpenAIBaseURL = p.BaseURL
			s.OpenAIAPIKey = p.APIKey
			s.OMLXBaseURL = p.BaseURL
			s.OMLXAPIKey = p.APIKey
		}
	}

	visRoute := s.ResolveRole(AIRoleVision)
	compRoute := s.ResolveRole(AIRoleCompletion)
	embRoute := s.ResolveRole(AIRoleEmbedding)

	s.RemixDefaultProvider = visRoute.ProviderType
	s.StudioDefaultProvider = compRoute.ProviderType
	s.EmbeddingProvider = embRoute.ProviderType
	s.EmbeddingModel = embRoute.Model

	s.VisionProvider = visRoute.ProviderType
	s.VisionModel = visRoute.Model
	s.VisionThink = visRoute.ThinkLevel
	s.Image2PromptProvider = visRoute.ProviderType
	s.Image2PromptModel = visRoute.Model
	s.Image2PromptThink = visRoute.ThinkLevel
	s.Text2PromptProvider = compRoute.ProviderType
	s.Text2PromptModel = compRoute.Model
	s.Text2PromptThink = compRoute.ThinkLevel

	if visRoute.ProviderType == ProviderOllama && visRoute.Model != "" {
		s.OllamaDefaultModel = visRoute.Model
		s.OllamaDefaultThink = visRoute.ThinkLevel
	} else if compRoute.ProviderType == ProviderOllama && compRoute.Model != "" {
		s.OllamaDefaultModel = compRoute.Model
		s.OllamaDefaultThink = compRoute.ThinkLevel
	}
	if compRoute.ProviderType == ProviderOpenAI && compRoute.Model != "" {
		s.OpenAIDefaultModel = compRoute.Model
		s.OpenAIDefaultThink = compRoute.ThinkLevel
	} else if visRoute.ProviderType == ProviderOpenAI && visRoute.Model != "" {
		s.OpenAIDefaultModel = visRoute.Model
		s.OpenAIDefaultThink = visRoute.ThinkLevel
	}
}

func (s AppSettings) legacyProviderDefaults(provider AIProviderType) (string, string) {
	if provider == ProviderOpenAI || provider == ProviderOMLX {
		model := s.OpenAIDefaultModel
		if model == "" {
			model = s.Text2PromptModel
		}
		think := s.OpenAIDefaultThink
		if think == "" {
			think = s.Text2PromptThink
		}
		if think == "" {
			think = "low"
		}
		return model, think
	}
	model := s.OllamaDefaultModel
	if model == "" {
		model = s.VisionModel
	}
	if model == "" {
		model = s.Image2PromptModel
	}
	think := s.OllamaDefaultThink
	if think == "" {
		think = s.VisionThink
	}
	if think == "" {
		think = "off"
	}
	return model, think
}

// GetProviderDefaults returns the default model and thinking level for a given provider ID or type.
func (s AppSettings) GetProviderDefaults(provider AIProviderType) (string, string) {
	needle := strings.ToLower(SanitizeModelValue(string(provider)))
	if needle != "" {
		if vr := s.GetVisionRole(); strings.EqualFold(vr.ProviderID, needle) && vr.Model != "" {
			return vr.Model, vr.ThinkLevel
		}
		if cr := s.GetCompletionRole(); strings.EqualFold(cr.ProviderID, needle) && cr.Model != "" {
			return cr.Model, cr.ThinkLevel
		}
	}
	return s.legacyProviderDefaults(provider)
}

// GetVisionRole returns the Vision role configuration, falling back to legacy fields if unnormalized.
func (s AppSettings) GetVisionRole() AIRoleConfig {
	if s.VisionRole.ProviderID != "" || s.VisionRole.Model != "" || s.ProvidersConfigured {
		return AIRoleConfig{
			ProviderID: SanitizeModelValue(s.VisionRole.ProviderID),
			Model:      SanitizeModelValue(s.VisionRole.Model),
			ThinkLevel: SanitizeModelValue(s.VisionRole.ThinkLevel),
		}
	}
	prov := s.RemixDefaultProvider
	if prov == "" {
		if s.Image2PromptProvider != "" {
			prov = s.Image2PromptProvider
		} else if s.VisionProvider != "" {
			prov = s.VisionProvider
		} else {
			prov = ProviderOllama
		}
	}
	mod, think := s.legacyProviderDefaults(prov)
	return AIRoleConfig{
		ProviderID: string(NormalizeProviderType(prov)),
		Model:      SanitizeModelValue(mod),
		ThinkLevel: SanitizeModelValue(think),
	}
}

// GetCompletionRole returns the Completion (text) role configuration, falling back to legacy fields if unnormalized.
func (s AppSettings) GetCompletionRole() AIRoleConfig {
	if s.CompletionRole.ProviderID != "" || s.CompletionRole.Model != "" || s.ProvidersConfigured {
		return AIRoleConfig{
			ProviderID: SanitizeModelValue(s.CompletionRole.ProviderID),
			Model:      SanitizeModelValue(s.CompletionRole.Model),
			ThinkLevel: SanitizeModelValue(s.CompletionRole.ThinkLevel),
		}
	}
	prov := s.StudioDefaultProvider
	if prov == "" {
		if s.Text2PromptProvider != "" {
			prov = s.Text2PromptProvider
		} else {
			prov = ProviderOpenAI
		}
	}
	mod, think := s.legacyProviderDefaults(prov)
	return AIRoleConfig{
		ProviderID: string(NormalizeProviderType(prov)),
		Model:      SanitizeModelValue(mod),
		ThinkLevel: SanitizeModelValue(think),
	}
}

// GetEmbeddingRole returns the Embedding role configuration, falling back to legacy fields if unnormalized.
func (s AppSettings) GetEmbeddingRole() AIRoleConfig {
	if s.EmbeddingRole.ProviderID != "" || s.EmbeddingRole.Model != "" || s.ProvidersConfigured {
		return AIRoleConfig{
			ProviderID: SanitizeModelValue(s.EmbeddingRole.ProviderID),
			Model:      SanitizeModelValue(s.EmbeddingRole.Model),
			ThinkLevel: SanitizeModelValue(s.EmbeddingRole.ThinkLevel),
		}
	}
	prov := s.EmbeddingProvider
	if prov == "" {
		prov = ProviderOllama
	}
	return AIRoleConfig{
		ProviderID: string(NormalizeProviderType(prov)),
		Model:      SanitizeModelValue(s.EmbeddingModel),
	}
}

// ResolveRole resolves the concrete provider connection, model, and think level for a role ("vision", "completion", or "embedding").
func (s AppSettings) ResolveRole(role string) ResolvedAIRoute {
	var rc AIRoleConfig
	switch strings.ToLower(strings.TrimSpace(role)) {
	case AIRoleVision:
		rc = s.GetVisionRole()
	case AIRoleEmbedding:
		rc = s.GetEmbeddingRole()
	default:
		rc = s.GetCompletionRole()
	}

	providers := s.EffectiveProviders()
	var prov AIProvider
	found := false
	if rc.ProviderID != "" {
		prov, found = s.FindProvider(rc.ProviderID)
	}
	if !found && rc.ProviderID == "" && len(providers) > 0 {
		prov = providers[0]
		found = true
	}
	if !found {
		// Fallback for legacy/unconfigured settings
		pType := NormalizeProviderType(AIProviderType(rc.ProviderID))
		if rc.ProviderID == "" && strings.EqualFold(role, AIRoleCompletion) {
			pType = ProviderOpenAI
		}
		baseURL := strings.TrimSpace(s.OllamaBaseURL)
		apiKey := ""
		label := "Ollama"
		if pType == ProviderOpenAI {
			baseURL = strings.TrimSpace(s.OpenAIBaseURL)
			if baseURL == "" {
				baseURL = strings.TrimSpace(s.OMLXBaseURL)
			}
			apiKey = strings.TrimSpace(s.OpenAIAPIKey)
			if apiKey == "" {
				apiKey = strings.TrimSpace(s.OMLXAPIKey)
			}
			label = "OpenAI Compatible"
		}
		prov = AIProvider{
			ID:      string(pType),
			Label:   label,
			Type:    pType,
			BaseURL: baseURL,
			APIKey:  apiKey,
		}
	}

	return ResolvedAIRoute{
		ProviderID:    prov.ID,
		ProviderLabel: prov.Label,
		ProviderType:  NormalizeProviderType(prov.Type),
		BaseURL:       prov.BaseURL,
		APIKey:        prov.APIKey,
		Model:         rc.Model,
		ThinkLevel:    rc.ThinkLevel,
	}
}

// ResolveEmbeddingRoute resolves the provider, endpoint, API key, and model for multimodal embeddings.
func (s AppSettings) ResolveEmbeddingRoute() ResolvedAIRoute {
	return s.ResolveRole(AIRoleEmbedding)
}

// GetRemixDefaults returns the default provider, model, and thinking level for Vision/Remix tasks.
func (s AppSettings) GetRemixDefaults() (AIProviderType, string, string) {
	route := s.ResolveRole(AIRoleVision)
	return route.ProviderType, route.Model, route.ThinkLevel
}

// GetStudioDefaults returns the default provider, model, and thinking level for Completion/Studio tasks.
func (s AppSettings) GetStudioDefaults() (AIProviderType, string, string) {
	route := s.ResolveRole(AIRoleCompletion)
	return route.ProviderType, route.Model, route.ThinkLevel
}

// PromptProfile defines a target diffusion or video generator (e.g., flux, krea2, moss, minimaxh3)
// and the dedicated system prompt used by Ollama/oMLX for image2prompt and text2prompt generation.
type PromptProfile struct {
	ID             int64     `json:"id"`
	Slug           string    `json:"slug"`
	Name           string    `json:"name"`
	TargetModality MediaType `json:"target_modality"` // "image" or "video"
	Description    string    `json:"description"`
	SystemPrompt   string    `json:"system_prompt"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// TokenCount returns the estimated LLM token count of the system prompt.
func (p *PromptProfile) TokenCount() int {
	return EstimateTokens(p.SystemPrompt)
}

// ModelLoRA stores documentation, trigger words, weight syntax, and few-shot usage examples
// for a LoRA scoped to a specific target generator model (e.g. flux, krea2, qwen-image, minimaxh3).
type ModelLoRA struct {
	ID                int64     `json:"id"`
	ProfileSlug       string    `json:"profile_slug"`       // e.g. "flux", "krea2", "qwen-image", "minimaxh3"
	Name              string    `json:"name"`               // e.g. "Anamorphic Halation v2"
	SyntaxTag         string    `json:"syntax_tag"`         // e.g. "<lora:krea2_halation:0.75>" or empty if trigger-only
	TriggerWords      string    `json:"trigger_words"`      // e.g. "anamorphic_halation, tungsten bloom" (empty if no trigger)
	RecommendedWeight string    `json:"recommended_weight"` // e.g. "0.75"
	Description       string    `json:"description"`        // What the LoRA is for and how it behaves on this engine
	UsageExamples     string    `json:"usage_examples"`     // Concrete example prompts showing proper usage
	CreatedAt         time.Time `json:"created_at"`
}

// TokenCount returns the estimated LLM token count of the LoRA documentation and usage examples.
func (l *ModelLoRA) TokenCount() int {
	combined := strings.TrimSpace(l.SyntaxTag + " " + l.TriggerWords + " " + l.Description + " " + l.UsageExamples)
	return EstimateTokens(combined)
}

// OllamaModelInfo represents a model discovered from either an Ollama server (/api/tags + /api/show)
// or an OpenAI-compatible server (/v1/models).
type OllamaModelInfo struct {
	ProviderID    string         `json:"provider_id,omitempty"`
	Provider      AIProviderType `json:"provider"` // "ollama" or "openai"
	Name          string         `json:"name"`
	ParameterSize string         `json:"parameter_size"`
	Family        string         `json:"family"`
	Capabilities  []string       `json:"capabilities"`
	HasCompletion bool           `json:"has_completion"`
	HasVision     bool           `json:"has_vision"`
	VisionStatus  string         `json:"vision_status"` // "confirmed", "inferred", or "none"
	HasThinking   bool           `json:"has_thinking"`
	HasTools      bool           `json:"has_tools"`
	HasEmbedding  bool           `json:"has_embedding"`
	ContextLength int            `json:"context_length"`
}

// HasCapability checks whether a specific capability string is declared for this model.
func (m OllamaModelInfo) HasCapability(capName string) bool {
	target := strings.ToLower(strings.TrimSpace(capName))
	for _, c := range m.Capabilities {
		if strings.ToLower(strings.TrimSpace(c)) == target {
			return true
		}
	}
	return false
}

// IsCompletionModel returns true if the model is capable of generating prompt completions.
// Models strictly intended for embeddings, decision/classification, or speech/audio are excluded.
func (m OllamaModelInfo) IsCompletionModel() bool {
	if m.HasCompletion {
		return true
	}
	if len(m.Capabilities) > 0 {
		return m.HasCapability("completion")
	}
	nameLower := strings.ToLower(m.Name)
	famLower := strings.ToLower(m.Family)
	for _, banned := range []string{"embed", "decider", "decision", "rerank", "phonon", "whisper", "tts", "stt"} {
		if strings.Contains(nameLower, banned) || strings.Contains(famLower, banned) {
			return false
		}
	}
	return true
}

// IsVisionModel returns true if the model supports both vision and completion.
func (m OllamaModelInfo) IsVisionModel() bool {
	return (m.HasVision || m.HasCapability("vision")) && m.IsCompletionModel()
}

// SupportsThinking returns true if the model declares thinking/reasoning capability.
func (m OllamaModelInfo) SupportsThinking() bool {
	return m.HasThinking || m.HasCapability("thinking") || m.HasCapability("reasoning")
}

// IsEmbeddingVision returns true if the model supports both embedding and vision.
func (m OllamaModelInfo) IsEmbeddingVision() bool {
	hasVis := m.HasVision || m.HasCapability("vision")
	hasEmb := m.HasEmbedding || m.HasCapability("embedding")
	if len(m.Capabilities) > 0 {
		return hasVis && hasEmb
	}
	nameLower := strings.ToLower(m.Name)
	famLower := strings.ToLower(m.Family)
	if strings.Contains(nameLower, "embed") || strings.Contains(famLower, "embed") ||
		strings.Contains(nameLower, "clip") || strings.Contains(famLower, "clip") ||
		strings.Contains(nameLower, "siglip") || strings.Contains(famLower, "siglip") {
		hasEmb = true
	}
	if strings.Contains(nameLower, "vision") || strings.Contains(nameLower, "-vl") || strings.Contains(nameLower, "_vl") {
		hasVis = true
	}
	return hasVis && hasEmb
}

// PromptExecutionOverride allows overriding the default Settings AI backend/model and thinking level
// at prompt-generation time without modifying persistent application settings.
type PromptExecutionOverride struct {
	ProviderID string         `json:"provider_id,omitempty"`
	Provider   AIProviderType `json:"provider,omitempty"`
	Model      string         `json:"model,omitempty"`
	ThinkLevel string         `json:"think_level,omitempty"` // "", "default", "off", "low", "medium", "high"
}

// GeneratedPrompt records a prompt synthesized by Ollama/oMLX from a cataloged Asset or prompt studio input.
type GeneratedPrompt struct {
	ID                int64          `json:"id"`
	AssetID           *int64         `json:"asset_id,omitempty"`
	TargetProfileSlug string         `json:"target_profile_slug"`
	SceneDirection    string         `json:"scene_direction"`
	OutputPrompt      string         `json:"output_prompt"`
	Provider          AIProviderType `json:"provider"`
	ModelName         string         `json:"model_name"`
	DurationSec       float64        `json:"duration_sec"`
	CreatedAt         time.Time      `json:"created_at"`
}
