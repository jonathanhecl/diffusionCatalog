package ollama

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
)

// Client implements domain.OllamaProvider supporting both native Ollama REST endpoints
// (/api/version, /api/tags, /api/show, /api/chat) and OpenAI-compatible endpoints (oMLX, LMStudio, vLLM, etc.)
// (/v1/models, /v1/chat/completions) on local or remote hosts (e.g. http://127.0.0.1).
type Client struct {
	httpClient     *http.Client
	chatHTTPClient *http.Client
	ctxMu          sync.RWMutex
	modelInfo      map[string]modelRuntimeInfo
}

// modelRuntimeInfo caches what /api/show reports about a model so chat requests can
// size num_ctx and decide whether an output cap is needed without extra round-trips.
type modelRuntimeInfo struct {
	contextLength    int
	supportsThinking bool
	resolved         bool
}

// nonThinkingMaxOutputTokens bounds generation for models without the thinking
// capability. Caption / completion-only fine-tunes do not always emit an
// end-of-sequence token on instruction-heavy prompts, and Ollama then generates
// until num_ctx is exhausted. Thinking-capable models keep the full context.
const nonThinkingMaxOutputTokens = 4096

// NewClient constructs a dual Ollama / oMLX REST API adapter.
func NewClient() *Client {
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
		Resolver:  &net.Resolver{PreferGo: true},
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &Client{
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   90 * time.Second,
		},
		// Chat completions can legitimately run for minutes (large prompts, long
		// captions or thinking traces); output length is bounded per request, so a
		// generous timeout beats aborting a slow generation mid-flight.
		chatHTTPClient: &http.Client{
			Transport: transport,
			Timeout:   5 * time.Minute,
		},
		modelInfo: make(map[string]modelRuntimeInfo),
	}
}

type versionResponse struct {
	Version string `json:"version"`
}

type tagsResponse struct {
	Models []struct {
		Name         string       `json:"name"`
		Details      struct {
			Family        string   `json:"family"`
			Families      []string `json:"families"`
			ParameterSize string   `json:"parameter_size"`
		} `json:"details"`
		Capabilities []string     `json:"capabilities"`
	} `json:"models"`
}

type showRequest struct {
	Model string `json:"model"`
}

type showResponse struct {
	Capabilities  []string               `json:"capabilities"`
	ModelInfo     map[string]interface{} `json:"model_info"`
	ProjectorInfo map[string]interface{} `json:"projector_info"`
}

type ollamaChatRequest struct {
	Model    string                 `json:"model"`
	Messages []ollamaChatMessage    `json:"messages"`
	Stream   bool                   `json:"stream"`
	Think    interface{}            `json:"think,omitempty"`
	Options  map[string]interface{} `json:"options,omitempty"`
}

type ollamaChatMessage struct {
	Role     string   `json:"role"`
	Content  string   `json:"content"`
	Thinking string   `json:"thinking,omitempty"`
	Images   []string `json:"images,omitempty"`
}

type ollamaChatResponse struct {
	Message ollamaChatMessage `json:"message"`
	Error   string            `json:"error,omitempty"`
}

// flexibleCapabilities unmarshals capabilities from either a string slice (["vision", "completion"])
// or a capability object ({"vision": true, "tools": false}) returned by OpenAI-compatible servers.
type flexibleCapabilities []string

// flexibleText accepts either a JSON string or an object/array/primitive and
// flattens it into a searchable string. Some OpenAI-compatible servers (e.g.
// newer oMLX builds) return architecture metadata as an object rather than a
// plain string.
type flexibleText string

func (f *flexibleText) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = ""
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*f = flexibleText(strings.TrimSpace(s))
		return nil
	}
	var v interface{}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*f = flexibleText(strings.Join(flattenJSONText("", v), " "))
	return nil
}

func (f flexibleText) String() string { return string(f) }

func flattenJSONText(key string, v interface{}) []string {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		x = strings.TrimSpace(x)
		if x == "" {
			return nil
		}
		if key != "" {
			return []string{key, x}
		}
		return []string{x}
	case bool:
		if !x {
			return nil
		}
		if key != "" {
			return []string{key, "true"}
		}
		return []string{"true"}
	case float64:
		s := fmt.Sprintf("%v", x)
		if key != "" {
			return []string{key, s}
		}
		return []string{s}
	case []interface{}:
		var out []string
		for _, item := range x {
			out = append(out, flattenJSONText(key, item)...)
		}
		return out
	case map[string]interface{}:
		var out []string
		if key != "" {
			out = append(out, key)
		}
		for k, item := range x {
			out = append(out, flattenJSONText(k, item)...)
		}
		return out
	default:
		s := fmt.Sprintf("%v", x)
		if key != "" {
			return []string{key, s}
		}
		return []string{s}
	}
}

func (fc *flexibleCapabilities) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*fc = nil
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []string
		if err := json.Unmarshal(data, &arr); err != nil {
			return err
		}
		*fc = arr
		return nil
	}
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]interface{}
		if err := json.Unmarshal(data, &obj); err != nil {
			return err
		}
		var out []string
		for k, v := range obj {
			if enabled, ok := v.(bool); ok && enabled {
				out = append(out, k)
			}
		}
		*fc = out
		return nil
	}
	return nil
}

// oMLX / OpenAI-compatible payloads
type omlxModelsResponse struct {
	Data []struct {
		ID               string               `json:"id"`
		OwnedBy          string               `json:"owned_by"`
		Type             flexibleText         `json:"type"`
		ModelType        flexibleText         `json:"model_type"`
		Architecture     flexibleText         `json:"architecture"`
		MaxModelLen      int                  `json:"max_model_len"`
		MaxContextLength int                  `json:"max_context_length"`
		ContextLength    int                  `json:"context_length"`
		ContextWindow    int                  `json:"context_window"`
		Capabilities     flexibleCapabilities `json:"capabilities"`
		Modalities       []string             `json:"modalities"`
		InputModalities  []string             `json:"input_modalities"`
		Tags             []string             `json:"tags"`
		Vision           bool                 `json:"vision"`
		HasVision        bool                 `json:"has_vision"`
		SupportsVision   bool                 `json:"supports_vision"`
		SupportsImage    bool                 `json:"supports_image"`
		Multimodal       bool                 `json:"multimodal"`
		Thinking         bool                 `json:"thinking"`
		SupportsThinking bool                 `json:"supports_thinking"`
		Tools            bool                 `json:"tools"`
		SupportsTools    bool                 `json:"supports_tools"`
	} `json:"data"`
}

type openAIChatRequest struct {
	Model              string                 `json:"model"`
	Messages           []interface{}          `json:"messages"`
	Stream             bool                   `json:"stream"`
	ReasoningEffort    string                 `json:"reasoning_effort,omitempty"`
	ChatTemplateKwargs map[string]interface{} `json:"chat_template_kwargs,omitempty"`
	MaxTokens          int                    `json:"max_tokens,omitempty"`
}

type openAITextMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIVisionMessage struct {
	Role    string              `json:"role"`
	Content []openAIVisionBlock `json:"content"`
}

type openAIVisionBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

type openAIChatResponse struct {
	Choices []struct {
		Message struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content,omitempty"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// CheckStatus queries GET /api/version to determine if Ollama is online and its version string.
func (c *Client) CheckStatus(ctx context.Context, baseURL string) (string, bool) {
	return c.CheckStatusWithKey(ctx, baseURL, "")
}

// CheckStatusWithKey queries GET /api/version with optional Bearer authentication.
func (c *Client) CheckStatusWithKey(ctx context.Context, baseURL, apiKey string) (string, bool) {
	baseURL = NormalizeOllamaURL(baseURL)
	shortCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(shortCtx, http.MethodGet, baseURL+"/api/version", nil)
	if err != nil {
		return "", false
	}
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var out versionResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "online", true
	}
	return out.Version, true
}

// ListModels fetches installed models from GET /api/tags and enriches each model concurrently with
// capability metadata from POST /api/show (vision, thinking, tools, completion, context length).
func (c *Client) ListModels(ctx context.Context, baseURL string) ([]domain.OllamaModelInfo, error) {
	return c.ListModelsWithKey(ctx, baseURL, "")
}

// ListModelsWithKey fetches installed Ollama models using optional Bearer authentication.
func (c *Client) ListModelsWithKey(ctx context.Context, baseURL, apiKey string) ([]domain.OllamaModelInfo, error) {
	baseURL = NormalizeOllamaURL(baseURL)
	tagsCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(tagsCtx, http.MethodGet, baseURL+"/api/tags", nil)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama /api/tags returned status %d", resp.StatusCode)
	}

	var tags tagsResponse
	if err := json.NewDecoder(resp.Body).Decode(&tags); err != nil {
		return nil, err
	}

	out := make([]domain.OllamaModelInfo, len(tags.Models))
	for i, m := range tags.Models {
		hasVis := false
		hasThink := inferThinkingFromName(m.Name)
		hasTools := inferToolsFromName(m.Name)
		hasEmb := inferEmbeddingFromName(m.Name)
		hasComp := inferCompletionFromName(m.Name)
		visStatus := "none"
		families := append([]string{m.Details.Family}, m.Details.Families...)
		for _, fam := range families {
			fl := strings.ToLower(strings.TrimSpace(fam))
			if fl == "" {
				continue
			}
			if strings.Contains(fl, "embed") || fl == "clip" || fl == "siglip" {
				hasEmb = true
			}
		}
		if len(m.Capabilities) > 0 {
			hasComp = false
			hasVis = false
			visStatus = "none"
			hasEmb = false
			hasThink = false
			hasTools = false
			for _, capName := range m.Capabilities {
				switch strings.ToLower(capName) {
				case "completion":
					hasComp = true
				case "vision":
					hasVis = true
					visStatus = "confirmed"
				case "embedding":
					hasEmb = true
				case "thinking":
					hasThink = true
				case "tools":
					hasTools = true
				}
			}
		}
		out[i] = domain.OllamaModelInfo{
			Provider:      domain.ProviderOllama,
			Name:          m.Name,
			ParameterSize: m.Details.ParameterSize,
			Family:        m.Details.Family,
			Capabilities:  buildCapabilitySlice(hasComp, hasVis, hasThink, hasTools, hasEmb, m.Capabilities),
			HasCompletion: hasComp,
			HasVision:     hasVis,
			VisionStatus:  visStatus,
			HasThinking:   hasThink,
			HasTools:      hasTools,
			HasEmbedding:  hasEmb,
		}
	}

	// Enrich concurrently via /api/show with bounded concurrency
	showCtx, showCancel := context.WithTimeout(ctx, 8*time.Second)
	defer showCancel()

	sem := make(chan struct{}, 10)
	var wg sync.WaitGroup
	for i := range out {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-showCtx.Done():
				return
			}
			if show, err := c.inspectModel(showCtx, baseURL, apiKey, out[idx].Name); err == nil {
				hasComp := out[idx].HasCompletion
				hasVis := out[idx].HasVision
				visStatus := out[idx].VisionStatus
				hasEmb := out[idx].HasEmbedding
				hasThink := out[idx].HasThinking
				hasTools := out[idx].HasTools

				if len(show.Capabilities) > 0 {
					// Ollama's /api/show capabilities array is the authoritative source of truth.
					hasComp = false
					hasVis = false
					visStatus = "none"
					hasEmb = false
					hasThink = false
					hasTools = false
					for _, capName := range show.Capabilities {
						switch strings.ToLower(capName) {
						case "completion":
							hasComp = true
						case "vision":
							hasVis = true
							visStatus = "confirmed"
						case "embedding":
							hasEmb = true
						case "thinking":
							hasThink = true
						case "tools":
							hasTools = true
						}
					}
				} else {
					// Fallback only when Ollama omits capabilities (older runtimes).
					if !hasVis && show.ProjectorInfo != nil {
						if hasEnc, hasClipKey := show.ProjectorInfo["clip.has_vision_encoder"].(bool); hasClipKey {
							if hasEnc {
								hasVis = true
								visStatus = "inferred"
							}
						} else if len(show.ProjectorInfo) > 0 {
							hasVis = true
							visStatus = "inferred"
						}
					}
					if !hasVis && hasVisionModelInfo(show.ModelInfo) {
						hasVis = true
						visStatus = "inferred"
					}
				}

				out[idx].HasCompletion = hasComp
				out[idx].HasVision = hasVis
				out[idx].VisionStatus = visStatus
				out[idx].HasThinking = hasThink
				out[idx].HasTools = hasTools
				out[idx].HasEmbedding = hasEmb

				ctxLen := extractContextLength(show.ModelInfo)
				if ctxLen > 0 {
					out[idx].ContextLength = ctxLen
				}
				c.cacheModelRuntimeInfo(baseURL, out[idx].Name, modelRuntimeInfo{
					contextLength:    ctxLen,
					supportsThinking: hasThink,
				})
				out[idx].Capabilities = buildCapabilitySlice(hasComp, out[idx].HasVision, out[idx].HasThinking, out[idx].HasTools, out[idx].HasEmbedding, show.Capabilities)
			}
		}(i)
	}
	wg.Wait()

	return out, nil
}

func extractContextLength(info map[string]interface{}) int {
	maxCtx := 0
	for k, v := range info {
		kl := strings.ToLower(k)
		if strings.HasSuffix(kl, ".context_length") || kl == "context_length" {
			if f, ok := v.(float64); ok && int(f) > maxCtx {
				maxCtx = int(f)
			}
		}
	}
	return maxCtx
}

func (c *Client) cacheModelRuntimeInfo(baseURL, model string, info modelRuntimeInfo) {
	if model == "" {
		return
	}
	info.resolved = true
	key := NormalizeOllamaURL(baseURL) + "|" + model
	c.ctxMu.Lock()
	if c.modelInfo == nil {
		c.modelInfo = make(map[string]modelRuntimeInfo)
	}
	c.modelInfo[key] = info
	c.ctxMu.Unlock()
}

func (c *Client) resolveOllamaRuntimeInfo(ctx context.Context, baseURL, apiKey, model string) modelRuntimeInfo {
	key := NormalizeOllamaURL(baseURL) + "|" + model
	c.ctxMu.RLock()
	if c.modelInfo != nil {
		if info, ok := c.modelInfo[key]; ok && info.resolved {
			c.ctxMu.RUnlock()
			return info
		}
	}
	c.ctxMu.RUnlock()

	showCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	show, err := c.inspectModel(showCtx, baseURL, apiKey, model)
	if err != nil || show == nil {
		return modelRuntimeInfo{}
	}
	info := modelRuntimeInfo{contextLength: extractContextLength(show.ModelInfo)}
	for _, capName := range show.Capabilities {
		if strings.EqualFold(strings.TrimSpace(capName), "thinking") {
			info.supportsThinking = true
		}
	}
	c.cacheModelRuntimeInfo(baseURL, model, info)
	return info
}

// CheckOMLXStatus checks if an OpenAI-compatible / oMLX server (e.g. http://127.0.0.1:8000) is reachable via GET /v1/models.
func (c *Client) CheckOMLXStatus(ctx context.Context, baseURL, apiKey string) (bool, int) {
	models, err := c.ListOMLXModels(ctx, baseURL, apiKey)
	if err != nil {
		return false, 0
	}
	return true, len(models)
}

// ListOMLXModels queries GET {baseURL}/v1/models on an oMLX server, extracting model IDs, capabilities, and max_model_len.
func (c *Client) ListOMLXModels(ctx context.Context, baseURL, apiKey string) ([]domain.OllamaModelInfo, error) {
	baseURL = NormalizeOMLXURL(baseURL)
	if baseURL == "" {
		return nil, fmt.Errorf("empty oMLX URL")
	}
	shortCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(shortCtx, http.MethodGet, baseURL+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := strings.TrimSpace(string(body))
		var apiErr struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &apiErr) == nil && strings.TrimSpace(apiErr.Error.Message) != "" {
			msg = strings.TrimSpace(apiErr.Error.Message)
		}
		if msg != "" {
			return nil, fmt.Errorf("omlx /v1/models returned status %d: %s", resp.StatusCode, msg)
		}
		return nil, fmt.Errorf("omlx /v1/models returned status %d", resp.StatusCode)
	}

	var parsed omlxModelsResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}

	var out []domain.OllamaModelInfo
	for _, m := range parsed.Data {
		ctxLen := m.MaxModelLen
		if ctxLen == 0 {
			ctxLen = m.MaxContextLength
		}
		if ctxLen == 0 {
			ctxLen = m.ContextLength
		}
		if ctxLen == 0 {
			ctxLen = m.ContextWindow
		}

		explicitVision := m.Vision || m.SupportsVision || m.HasVision || m.Multimodal || m.SupportsImage
		for _, field := range []string{m.Type.String(), m.ModelType.String(), m.Architecture.String()} {
			fl := strings.ToLower(strings.TrimSpace(field))
			if fl == "vlm" || strings.Contains(fl, "vision") || strings.Contains(fl, "multimodal") || strings.Contains(fl, "_vl") || strings.Contains(fl, "-vl") {
				explicitVision = true
			}
		}
		for _, tag := range m.Tags {
			tl := strings.ToLower(strings.TrimSpace(tag))
			if tl == "vlm" || tl == "vision" || tl == "multimodal" || tl == "image" {
				explicitVision = true
			}
		}

		hasExplicitCapMeta := len(m.Capabilities) > 0 || len(m.Modalities) > 0 || len(m.InputModalities) > 0
		hasVis := explicitVision
		visStatus := "none"
		if explicitVision {
			visStatus = "confirmed"
		} else if !hasExplicitCapMeta && (inferVisionFromName(m.ID) || inferVisionFromName(m.Architecture.String())) {
			hasVis = true
			visStatus = "inferred"
		}

		hasThink := m.Thinking || m.SupportsThinking
		hasTools := m.Tools || m.SupportsTools
		if !hasExplicitCapMeta {
			if !hasThink {
				hasThink = inferThinkingFromName(m.ID)
			}
			if !hasTools {
				hasTools = inferToolsFromName(m.ID)
			}
		}
		hasEmb := inferEmbeddingFromName(m.ID)
		for _, field := range []string{m.Type.String(), m.ModelType.String(), m.Architecture.String()} {
			if strings.Contains(strings.ToLower(strings.TrimSpace(field)), "embed") {
				hasEmb = true
			}
		}
		hasComp := inferCompletionFromName(m.ID)

		for _, mod := range append(m.Modalities, m.InputModalities...) {
			ml := strings.ToLower(mod)
			if ml == "image" || ml == "vision" || ml == "multimodal" {
				hasVis = true
				visStatus = "confirmed"
			}
			if strings.Contains(ml, "embed") {
				hasEmb = true
			}
		}
		if len(m.Capabilities) > 0 {
			hasExplicitComp := false
			hasOnlyNonComp := false
			for _, capName := range m.Capabilities {
				switch strings.ToLower(capName) {
				case "completion", "chat", "text":
					hasComp = true
					hasExplicitComp = true
				case "vision", "image", "multimodal":
					hasVis = true
					visStatus = "confirmed"
				case "embedding":
					hasEmb = true
					hasOnlyNonComp = true
				case "thinking", "reasoning":
					hasThink = true
				case "tools", "function_calling":
					hasTools = true
				}
			}
			if hasOnlyNonComp && !hasExplicitComp {
				hasComp = false
			}
		}

		caps := buildCapabilitySlice(hasComp, hasVis, hasThink, hasTools, hasEmb, m.Capabilities)

		out = append(out, domain.OllamaModelInfo{
			Provider:      domain.ProviderOpenAI,
			Name:          m.ID,
			ParameterSize: inferParameterSizeFromName(m.ID),
			Family:        "MLX",
			Capabilities:  caps,
			HasCompletion: hasComp,
			HasVision:     hasVis,
			VisionStatus:  visStatus,
			HasThinking:   hasThink,
			HasTools:      hasTools,
			HasEmbedding:  hasEmb,
			ContextLength: ctxLen,
		})
	}
	return out, nil
}

func (c *Client) inspectModel(ctx context.Context, baseURL, apiKey, modelName string) (*showResponse, error) {
	payload, _ := json.Marshal(showRequest{Model: modelName})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/show", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out showResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AnalyzeImage encodes an image (either from a local file path or in-memory data URL/base64)
// and sends it to either Ollama (/api/chat) or oMLX (/v1/chat/completions) using a custom system prompt,
// user prompt, and optional thinking level.
func (c *Client) AnalyzeImage(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, imageSource, userPrompt, thinkLevel string) (string, error) {
	return c.AnalyzeImages(ctx, provider, baseURL, apiKey, model, systemPrompt, []string{imageSource}, userPrompt, thinkLevel)
}

// AnalyzeImages encodes multiple images (local file paths or in-memory data URLs/base64)
// and sends them to either Ollama (/api/chat) or oMLX (/v1/chat/completions) using a custom system prompt,
// user prompt, and optional thinking level.
func (c *Client) AnalyzeImages(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt string, imageSources []string, userPrompt, thinkLevel string) (string, error) {
	if strings.TrimSpace(model) == "" {
		return "", fmt.Errorf("no vision / image model configured in Settings")
	}

	type preparedImage struct {
		b64    string
		urlStr string
	}
	var prepImages []preparedImage
	for _, src := range imageSources {
		trimmedSource := strings.TrimSpace(src)
		if trimmedSource == "" {
			continue
		}
		var b64 string
		var urlStr string
		if strings.HasPrefix(trimmedSource, "data:image/") {
			urlStr = trimmedSource
			idx := strings.Index(trimmedSource, ";base64,")
			if idx != -1 {
				b64 = trimmedSource[idx+8:]
			} else {
				b64 = trimmedSource
			}
		} else if strings.HasPrefix(trimmedSource, "base64:") {
			b64 = strings.TrimPrefix(trimmedSource, "base64:")
			urlStr = "data:image/png;base64," + b64
		} else {
			imgBytes, err := os.ReadFile(trimmedSource)
			if err != nil {
				log.Printf("[VISION] warning: failed to read image file %q: %v", trimmedSource, err)
				continue
			}
			b64 = base64.StdEncoding.EncodeToString(imgBytes)
			urlStr = "data:image/png;base64," + b64
		}
		b64 = strings.TrimSpace(b64)
		if b64 != "" {
			prepImages = append(prepImages, preparedImage{b64: b64, urlStr: urlStr})
		}
	}

	if len(prepImages) == 0 {
		return c.TextToPrompt(ctx, provider, baseURL, apiKey, model, systemPrompt, userPrompt, thinkLevel)
	}

	if provider == domain.ProviderOMLX || provider == domain.ProviderOpenAI {
		var imgURLs []string
		for _, pi := range prepImages {
			imgURLs = append(imgURLs, pi.urlStr)
		}
		return c.executeOMLXMultiVisionChat(ctx, NormalizeOMLXURL(baseURL), apiKey, model, systemPrompt, userPrompt, imgURLs, thinkLevel)
	}

	var b64Images []string
	for _, pi := range prepImages {
		b64Images = append(b64Images, pi.b64)
	}

	var messages []ollamaChatMessage
	if strings.TrimSpace(systemPrompt) != "" {
		messages = append(messages, ollamaChatMessage{
			Role:    "system",
			Content: systemPrompt,
		})
	}
	messages = append(messages, ollamaChatMessage{
		Role:    "user",
		Content: userPrompt,
		Images:  b64Images,
	})

	return c.executeOllamaChat(ctx, NormalizeOllamaURL(baseURL), apiKey, model, messages, thinkLevel)
}

// ImageToPrompt encodes an image (either from a local file path or in-memory data URL/base64)
// and sends it to either Ollama (/api/chat) or oMLX (/v1/chat/completions) using the target
// generator's system prompt and optional thinking level.
func (c *Client) ImageToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, imageSource, userHint, thinkLevel string) (string, error) {
	return c.ImagesToPrompt(ctx, provider, baseURL, apiKey, model, systemPrompt, []string{imageSource}, userHint, thinkLevel)
}

// ImagesToPrompt encodes multiple images (e.g. scene image + character reference images)
// and sends them to the multimodal vision model with system instructions and user hints.
func (c *Client) ImagesToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt string, imageSources []string, userHint, thinkLevel string) (string, error) {
	userContent := "Analyze the provided image(s) and generate a complete, production-ready generation prompt following your system instructions. Output only the final prompt without conversational filler."
	if strings.TrimSpace(userHint) != "" {
		userContent += "\n\n" + strings.TrimSpace(userHint)
	}

	return c.AnalyzeImages(ctx, provider, baseURL, apiKey, model, systemPrompt, imageSources, userContent, thinkLevel)
}

// TextToPrompt expands or converts an input concept or existing prompt into a target generator prompt
// using either Ollama (/api/chat) or oMLX (/v1/chat/completions) and optional thinking level.
func (c *Client) TextToPrompt(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, systemPrompt, inputConcept, thinkLevel string) (string, error) {
	if strings.TrimSpace(model) == "" {
		return "", fmt.Errorf("no text2prompt model configured in Settings")
	}

	if provider == domain.ProviderOMLX || provider == domain.ProviderOpenAI {
		return c.executeOMLXTextChat(ctx, NormalizeOMLXURL(baseURL), apiKey, model, systemPrompt, inputConcept, thinkLevel)
	}

	var messages []ollamaChatMessage
	if strings.TrimSpace(systemPrompt) != "" {
		messages = append(messages, ollamaChatMessage{
			Role:    "system",
			Content: systemPrompt,
		})
	}
	messages = append(messages, ollamaChatMessage{
		Role:    "user",
		Content: inputConcept,
	})

	return c.executeOllamaChat(ctx, NormalizeOllamaURL(baseURL), apiKey, model, messages, thinkLevel)
}

func mapOllamaThinkParam(model, thinkLevel string) interface{} {
	tl := strings.ToLower(strings.TrimSpace(thinkLevel))
	switch tl {
	case "", "default":
		return nil
	case "off", "false", "none":
		return false
	case "low", "medium", "high":
		// GPT-OSS supports string levels ("low", "medium", "high"); standard thinking models expect boolean true.
		if strings.Contains(strings.ToLower(model), "gpt-oss") {
			return tl
		}
		return true
	case "on", "true":
		return true
	default:
		return nil
	}
}

func (c *Client) executeOllamaChat(ctx context.Context, baseURL, apiKey, model string, messages []ollamaChatMessage, thinkLevel string) (string, error) {
	reqPayload := ollamaChatRequest{
		Model:    model,
		Messages: messages,
		Stream:   false,
		Think:    mapOllamaThinkParam(model, thinkLevel),
	}
	runtimeInfo := c.resolveOllamaRuntimeInfo(ctx, baseURL, apiKey, model)
	opts := map[string]interface{}{}
	if runtimeInfo.contextLength > 0 {
		opts["num_ctx"] = runtimeInfo.contextLength
	}
	if !runtimeInfo.supportsThinking {
		// Without a cap these models can generate until the whole context is
		// exhausted (and then time out); thinking-capable models keep it uncapped.
		opts["num_predict"] = nonThinkingMaxOutputTokens
	}
	reqPayload.Options = opts
	out, statusCode, body, err := c.doOllamaChatAttempt(ctx, baseURL, apiKey, reqPayload)
	if err != nil {
		return "", err
	}
	// Graceful fallback if the selected model does not support thinking or rejects the think parameter
	if statusCode == http.StatusBadRequest && reqPayload.Think != nil {
		reqPayload.Think = nil
		out, statusCode, body, err = c.doOllamaChatAttempt(ctx, baseURL, apiKey, reqPayload)
		if err != nil {
			return "", err
		}
	}
	if statusCode != http.StatusOK {
		var errResp struct {
			Error string `json:"error"`
		}
		if jsonErr := json.Unmarshal(body, &errResp); jsonErr == nil && errResp.Error != "" {
			return "", fmt.Errorf("ollama error (status %d): %s", statusCode, errResp.Error)
		}
		return "", fmt.Errorf("ollama /api/chat returned status %d: %s", statusCode, string(body))
	}
	if out.Error != "" {
		return "", fmt.Errorf("ollama error: %s", out.Error)
	}
	return CleanAIPrompt(out.Message.Content), nil
}

func (c *Client) doOllamaChatAttempt(ctx context.Context, baseURL, apiKey string, reqPayload ollamaChatRequest) (ollamaChatResponse, int, []byte, error) {
	var out ollamaChatResponse
	payload, err := json.Marshal(reqPayload)
	if err != nil {
		return out, 0, nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/chat", bytes.NewReader(payload))
	if err != nil {
		return out, 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}

	httpClient := c.chatHTTPClient
	if httpClient == nil {
		httpClient = c.httpClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return out, 0, nil, fmt.Errorf("failed to connect to Ollama at %s: %w", baseURL, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusOK {
		_ = json.Unmarshal(body, &out)
	}
	return out, resp.StatusCode, body, nil
}

func applyOMLXThinkingDirective(userPrompt, thinkLevel string) (string, string, map[string]interface{}) {
	tl := strings.ToLower(strings.TrimSpace(thinkLevel))
	switch tl {
	case "off", "false", "none":
		// For Qwen3 / MLX models on oMLX, chat_template_kwargs.enable_thinking=false disables <think> generation
		return userPrompt, "", map[string]interface{}{"enable_thinking": false}
	case "low", "medium", "high":
		return userPrompt, tl, map[string]interface{}{"enable_thinking": true}
	case "on", "true":
		return userPrompt, "medium", map[string]interface{}{"enable_thinking": true}
	default:
		return userPrompt, "", nil
	}
}

func (c *Client) executeOMLXTextChat(ctx context.Context, baseURL, apiKey, model, systemPrompt, userPrompt, thinkLevel string) (string, error) {
	adjPrompt, effort, kwargs := applyOMLXThinkingDirective(userPrompt, thinkLevel)
	var messages []interface{}
	if strings.TrimSpace(systemPrompt) != "" {
		messages = append(messages, openAITextMessage{Role: "system", Content: systemPrompt})
	}
	messages = append(messages, openAITextMessage{Role: "user", Content: adjPrompt})
	return c.doOMLXChat(ctx, baseURL, apiKey, model, messages, effort, kwargs)
}

func (c *Client) executeOMLXVisionChat(ctx context.Context, baseURL, apiKey, model, systemPrompt, userPrompt, b64Image, thinkLevel string) (string, error) {
	return c.executeOMLXMultiVisionChat(ctx, baseURL, apiKey, model, systemPrompt, userPrompt, []string{b64Image}, thinkLevel)
}

func (c *Client) executeOMLXMultiVisionChat(ctx context.Context, baseURL, apiKey, model, systemPrompt, userPrompt string, imgURLs []string, thinkLevel string) (string, error) {
	adjPrompt, effort, kwargs := applyOMLXThinkingDirective(userPrompt, thinkLevel)
	var messages []interface{}
	if strings.TrimSpace(systemPrompt) != "" {
		messages = append(messages, openAITextMessage{Role: "system", Content: systemPrompt})
	}
	contentBlocks := []openAIVisionBlock{
		{Type: "text", Text: adjPrompt},
	}
	for _, u := range imgURLs {
		targetURL := u
		if !strings.HasPrefix(targetURL, "data:image/") {
			targetURL = "data:image/png;base64," + targetURL
		}
		contentBlocks = append(contentBlocks, openAIVisionBlock{
			Type:     "image_url",
			ImageURL: &openAIImageURL{URL: targetURL},
		})
	}
	messages = append(messages, openAIVisionMessage{
		Role:    "user",
		Content: contentBlocks,
	})
	return c.doOMLXChat(ctx, baseURL, apiKey, model, messages, effort, kwargs)
}

func (c *Client) doOMLXChat(ctx context.Context, baseURL, apiKey, model string, messages []interface{}, effort string, kwargs map[string]interface{}) (string, error) {
	payload, err := json.Marshal(openAIChatRequest{
		Model:              model,
		Messages:           messages,
		Stream:             false,
		ReasoningEffort:    effort,
		ChatTemplateKwargs: kwargs,
	})
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to connect to oMLX at %s: %w", baseURL, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		var errResp struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
			Message string `json:"message"`
		}
		if jsonErr := json.Unmarshal(body, &errResp); jsonErr == nil {
			if errResp.Error.Message != "" {
				return "", fmt.Errorf("omlx error (status %d): %s", resp.StatusCode, errResp.Error.Message)
			}
			if errResp.Message != "" {
				return "", fmt.Errorf("omlx error (status %d): %s", resp.StatusCode, errResp.Message)
			}
		}
		return "", fmt.Errorf("omlx /v1/chat/completions returned status %d: %s", resp.StatusCode, string(body))
	}

	var out openAIChatResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	if out.Error != nil && out.Error.Message != "" {
		return "", fmt.Errorf("omlx error: %s", out.Error.Message)
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("omlx returned empty choices")
	}
	return CleanAIPrompt(out.Choices[0].Message.Content), nil
}

// CleanAIPrompt cleans up LLM output for diffusion synthesis:
// - Removes <think>...</think> and unclosed <think> blocks
// - Normalizes escaped characters (\r\n, \n, \r, \t, /r/n) into real line breaks
// - Extracts prompt from markdown code fences (```markdown ... ``` or ~~~)
// - Strips conversational preambles ("Here is the prompt for Flux:", "Prompt:", etc.)
// - Strips conversational postambles ("Hope this helps!", "Let me know...", etc.)
// - Trims leading/trailing quotes and backticks
func CleanAIPrompt(raw string) string {
	s := stripThinkTags(raw)
	if s == "" {
		return ""
	}

	// 1. Normalize literal string escape sequences if present (\r\n, \n, \r, \t, /r/n)
	if strings.Contains(s, `\r\n`) {
		s = strings.ReplaceAll(s, `\r\n`, "\n")
	}
	if strings.Contains(s, `\n`) {
		s = strings.ReplaceAll(s, `\n`, "\n")
	}
	if strings.Contains(s, `\r`) {
		s = strings.ReplaceAll(s, `\r`, "\n")
	}
	if strings.Contains(s, `\t`) {
		s = strings.ReplaceAll(s, `\t`, " ")
	}
	s = strings.ReplaceAll(s, "/r/n", "\n")
	s = strings.ReplaceAll(s, "/r", "\n")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")

	// 2. Extract content from markdown code blocks if the model wrapped the prompt in ```...```
	if openIdx := strings.Index(s, "```"); openIdx != -1 {
		rest := s[openIdx+3:]
		newlineIdx := strings.Index(rest, "\n")
		var blockContent string
		if newlineIdx != -1 {
			blockContent = rest[newlineIdx+1:]
		} else {
			blockContent = rest
		}

		if closeIdx := strings.Index(blockContent, "```"); closeIdx != -1 {
			s = strings.TrimSpace(blockContent[:closeIdx])
		} else {
			s = strings.TrimSpace(blockContent)
		}
	} else if openTilde := strings.Index(s, "~~~"); openTilde != -1 {
		rest := s[openTilde+3:]
		newlineIdx := strings.Index(rest, "\n")
		var blockContent string
		if newlineIdx != -1 {
			blockContent = rest[newlineIdx+1:]
		} else {
			blockContent = rest
		}
		if closeIdx := strings.Index(blockContent, "~~~"); closeIdx != -1 {
			s = strings.TrimSpace(blockContent[:closeIdx])
		} else {
			s = strings.TrimSpace(blockContent)
		}
	}

	// 3. Strip conversational preambles line-by-line
	lines := strings.Split(s, "\n")
	startLine := 0
	for startLine < len(lines) {
		trimmed := strings.TrimSpace(lines[startLine])
		if trimmed == "" {
			startLine++
			continue
		}
		lower := strings.ToLower(trimmed)
		if isConversationalPreamble(lower) {
			startLine++
			continue
		}
		if stripped := stripPromptLabel(trimmed); stripped != trimmed {
			lines[startLine] = stripped
			break
		}
		break
	}
	lines = lines[startLine:]

	// 4. Strip conversational postambles
	endLine := len(lines)
	for endLine > 0 {
		trimmed := strings.TrimSpace(lines[endLine-1])
		if trimmed == "" {
			endLine--
			continue
		}
		lower := strings.ToLower(trimmed)
		if isConversationalPostamble(lower) {
			endLine--
			continue
		}
		break
	}
	lines = lines[:endLine]

	s = strings.Join(lines, "\n")
	s = strings.TrimSpace(s)

	// Strip enclosing backticks or quotes if wrapped
	if strings.HasPrefix(s, "`") && strings.HasSuffix(s, "`") && len(s) > 1 {
		s = strings.Trim(s, "`")
	}
	if strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) && len(s) > 1 {
		s = strings.Trim(s, `"`)
	}

	trimmedCandidate := strings.TrimSpace(s)
	// If the model produced a JSON object (e.g. {"prompt": "..."}), extract the prompt value
	if strings.HasPrefix(trimmedCandidate, "{") && strings.HasSuffix(trimmedCandidate, "}") {
		var obj map[string]interface{}
		if err := json.Unmarshal([]byte(trimmedCandidate), &obj); err == nil && len(obj) > 0 {
			for _, k := range []string{"prompt", "positive_prompt", "positive", "diffusion_prompt", "output", "image_prompt", "scene_prompt", "result", "caption"} {
				if v, ok := obj[k]; ok {
					if strVal, ok := v.(string); ok && strings.TrimSpace(strVal) != "" {
						return strings.TrimSpace(strVal)
					}
				}
			}
		}
	}

	return trimmedCandidate
}

func isConversationalPreamble(lower string) bool {
	cleaned := strings.TrimLeft(lower, "*#-> \t")
	prefixes := []string{
		"here is the prompt",
		"here is your prompt",
		"here's the prompt",
		"here's your prompt",
		"here is a prompt",
		"here's a prompt",
		"here is the revised prompt",
		"here's the revised prompt",
		"here is the generated prompt",
		"here's the generated prompt",
		"here is the final prompt",
		"here is a refined prompt",
		"here's a refined prompt",
		"sure, here is",
		"sure! here is",
		"sure, here's",
		"certainly! here is",
		"certainly! here's",
		"certainly, here is",
		"based on the image",
		"based on the concept",
		"prompt for flux",
		"prompt for krea",
		"prompt for sdxl",
		"prompt for qwen",
		"prompt for minimax",
		"prompt for moss",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(cleaned, p) {
			return true
		}
	}
	return false
}

func stripPromptLabel(line string) string {
	cleaned := strings.TrimSpace(line)
	lower := strings.ToLower(cleaned)
	labelPrefixes := []string{
		"**prompt:**",
		"**prompt**:",
		"prompt:",
		"**positive prompt:**",
		"**positive prompt**:",
		"positive prompt:",
		"**final prompt:**",
		"final prompt:",
		"**generation prompt:**",
		"generation prompt:",
		"**result:**",
		"result:",
		"output:",
	}
	for _, lp := range labelPrefixes {
		if strings.HasPrefix(lower, lp) {
			return strings.TrimSpace(cleaned[len(lp):])
		}
	}
	return line
}

func isConversationalPostamble(lower string) bool {
	cleaned := strings.TrimLeft(lower, "*#-> \t")
	prefixes := []string{
		"hope this helps",
		"hope you like it",
		"let me know if you need",
		"let me know if you want",
		"feel free to ask",
		"enjoy generating",
		"happy generating",
		"notes:",
		"**notes:**",
		"parameters:",
		"**parameters:**",
		"settings:",
		"**settings:**",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(cleaned, p) {
			return true
		}
	}
	return false
}

// stripThinkTags removes any inline <think>...</think> or <thinking>...</thinking> blocks from the final prompt output.
func stripThinkTags(raw string) string {
	s := strings.TrimSpace(raw)
	for _, tag := range []struct{ open, close string }{
		{"<think>", "</think>"},
		{"<thinking>", "</thinking>"},
		{"<thought>", "</thought>"},
	} {
		for {
			start := strings.Index(strings.ToLower(s), tag.open)
			if start == -1 {
				break
			}
			end := strings.Index(strings.ToLower(s[start:]), tag.close)
			if end == -1 {
				// Unclosed thinking block (truncated): strip to the end
				s = strings.TrimSpace(s[:start])
				break
			}
			s = strings.TrimSpace(s[:start] + s[start+end+len(tag.close):])
		}
	}
	return strings.TrimSpace(s)
}

// NormalizeOllamaURL normalizes local or remote host strings (e.g. "http://127.0.0.1" -> "http://127.0.0.1:11434").
func NormalizeOllamaURL(raw string) string {
	return normalizeEndpoint(raw, "http://127.0.0.1:11434", "11434")
}

// NormalizeOMLXURL normalizes local or remote OpenAI-compatible host strings (e.g. "http://127.0.0.1" -> "http://127.0.0.1:8000").
func NormalizeOMLXURL(raw string) string {
	return normalizeEndpoint(raw, "http://127.0.0.1:8000", "8000")
}

func normalizeEndpoint(raw, fallback, defaultPort string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return fallback
	}
	if !strings.Contains(u, "://") {
		u = "http://" + u
	}
	u = strings.TrimRight(u, "/")
	u = strings.TrimSuffix(u, "/api")
	u = strings.TrimSuffix(u, "/v1")

	parsed, err := url.Parse(u)
	if err == nil && parsed.Scheme == "http" && parsed.Port() == "" && parsed.Host != "" {
		parsed.Host = parsed.Host + ":" + defaultPort
		return strings.TrimRight(parsed.String(), "/")
	}
	return u
}

func hasVisionModelInfo(info map[string]interface{}) bool {
	if len(info) == 0 {
		return false
	}
	for k, v := range info {
		kl := strings.ToLower(k)
		if kl == "vision.block_count" ||
			strings.HasSuffix(kl, ".vision.block_count") ||
			strings.HasSuffix(kl, ".vision.num_hidden_layers") ||
			strings.HasSuffix(kl, ".vision.embedding_length") {
			if n, ok := v.(float64); ok && n > 0 {
				return true
			}
		}
		if kl == "clip.has_vision_encoder" || strings.HasSuffix(kl, ".has_vision_encoder") {
			if b, ok := v.(bool); ok && b {
				return true
			}
		}
	}
	return false
}

func inferVisionFromName(modelID string) bool {
	lower := strings.ToLower(modelID)
	// Fallback only for OpenAI /v1/models endpoints that omit capabilities/modalities metadata.
	for _, kw := range []string{
		"-vl", "_vl", "/vl", "vl-", "2.5vl", "25vl", "3vl", "2vl",
		"vision", "vlm", "multimodal", "pixtral", "llava", "minicpm-v", "minicpm-o",
		"paligemma", "internvl", "molmo", "glm-4v", "glm4v", "glm-4.1v", "glm-4.5v", "glm-4.6v",
		"qvq", "mllama", "florence", "deepseek-vl", "idefics", "smolvlm",
		"phi-3.5-vision", "phi-3-vision", "phi-4-multimodal",
		"janus", "chameleon", "aria", "cogvlm", "kimi-vl", "step-vl", "keye-vl", "ovis", "ui-tars",
		"granite-vision", "aya-vision", "command-a-vision",
		"qwen3.8", "superqwen", "bonsai",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func inferThinkingFromName(modelID string) bool {
	lower := strings.ToLower(modelID)
	for _, kw := range []string{
		"qwen3", "superqwen", "deepseek-r1", "r1", "qwq", "qvq",
		"thinking", "reason", "bonsai", "gemma4", "gemma-4", "gpt-oss", "lfm2-thinking", "lfm2.5-thinking", "magistral", "cogito",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func inferToolsFromName(modelID string) bool {
	lower := strings.ToLower(modelID)
	for _, kw := range []string{
		"qwen", "llama3", "llama-3", "mistral", "gemma3", "gemma-3", "gemma4", "gemma-4",
		"bonsai", "command-r", "hermes", "nemotron", "gpt-oss", "lfm2", "granite",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func inferEmbeddingFromName(modelID string) bool {
	lower := strings.ToLower(modelID)
	for _, kw := range []string{
		"embed", "embedding", "clip", "siglip", "bge-visual",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func inferCompletionFromName(modelID string) bool {
	lower := strings.ToLower(modelID)
	for _, banned := range []string{"embed", "decider", "decision", "rerank", "phonon", "whisper", "tts", "stt"} {
		if strings.Contains(lower, banned) {
			return false
		}
	}
	return true
}

func inferParameterSizeFromName(modelID string) string {
	parts := strings.FieldsFunc(modelID, func(r rune) bool {
		return r == '-' || r == '_' || r == ':'
	})
	for _, p := range parts {
		pl := strings.ToLower(p)
		if strings.HasSuffix(pl, "b") && len(pl) >= 2 && pl[0] >= '0' && pl[0] <= '9' {
			return strings.ToUpper(p)
		}
	}
	return ""
}

func buildCapabilitySlice(completion, vision, thinking, tools, embedding bool, existing []string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(c string) {
		c = strings.ToLower(strings.TrimSpace(c))
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	if completion {
		add("completion")
	}
	for _, c := range existing {
		add(c)
	}
	if vision {
		add("vision")
	}
	if thinking {
		add("thinking")
	}
	if tools {
		add("tools")
	}
	if embedding {
		add("embedding")
	}
	return out
}

type ollamaEmbedRequest struct {
	Model string      `json:"model"`
	Input interface{} `json:"input"`
}

type ollamaEmbedResponse struct {
	Model      string      `json:"model"`
	Embeddings [][]float32 `json:"embeddings"`
	Error      string      `json:"error,omitempty"`
}

type legacyEmbeddingsRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
}

type legacyEmbeddingsResponse struct {
	Embedding []float32 `json:"embedding"`
	Error     string    `json:"error,omitempty"`
}

type openaiEmbeddingsRequest struct {
	Model string      `json:"model"`
	Input interface{} `json:"input"`
}

type openaiEmbeddingsResponse struct {
	Data []struct {
		Embedding []float32 `json:"embedding"`
		Index     int       `json:"index"`
	} `json:"data"`
	Error struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// EmbedText generates a vector embedding for a text query using Ollama's /api/embed or OpenAI-compatible /v1/embeddings.
func (c *Client) EmbedText(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model, text string) ([]float32, error) {
	if provider == domain.ProviderOpenAI || provider == domain.ProviderOMLX {
		baseURL = NormalizeOMLXURL(baseURL)
		model = strings.TrimSpace(model)
		if model == "" {
			return nil, fmt.Errorf("embedding model is not specified")
		}
		payload, err := json.Marshal(openaiEmbeddingsRequest{
			Model: model,
			Input: text,
		})
		if err != nil {
			return nil, err
		}
		endpoint := baseURL + "/v1/embeddings"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if strings.TrimSpace(apiKey) != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("openai embeddings request failed: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("openai embeddings returned status %d: %s", resp.StatusCode, string(b))
		}
		var out openaiEmbeddingsResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return nil, err
		}
		if len(out.Data) == 0 {
			return nil, fmt.Errorf("no embedding returned by openai model %q", model)
		}
		return out.Data[0].Embedding, nil
	}

	baseURL = NormalizeOllamaURL(baseURL)
	model = strings.TrimSpace(model)
	if model == "" {
		return nil, fmt.Errorf("embedding model is not specified")
	}

	payload, err := json.Marshal(ollamaEmbedRequest{
		Model: model,
		Input: []string{text},
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/embed", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}

	resp, err := c.httpClient.Do(req)
	if err == nil && resp.StatusCode == http.StatusOK {
		defer resp.Body.Close()
		var out ollamaEmbedResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err == nil && len(out.Embeddings) > 0 {
			return out.Embeddings[0], nil
		}
	}
	if resp != nil {
		resp.Body.Close()
	}

	// Fallback to legacy /api/embeddings for older Ollama versions
	legacyPayload, _ := json.Marshal(legacyEmbeddingsRequest{
		Model:  model,
		Prompt: text,
	})
	reqLegacy, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/embeddings", bytes.NewReader(legacyPayload))
	if err != nil {
		return nil, err
	}
	reqLegacy.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		reqLegacy.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}

	respLegacy, err := c.httpClient.Do(reqLegacy)
	if err != nil {
		return nil, fmt.Errorf("failed to call /api/embed or /api/embeddings: %w", err)
	}
	defer respLegacy.Body.Close()

	if respLegacy.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(respLegacy.Body)
		return nil, fmt.Errorf("ollama embeddings returned status %d: %s", respLegacy.StatusCode, string(body))
	}

	var legacyOut legacyEmbeddingsResponse
	if err := json.NewDecoder(respLegacy.Body).Decode(&legacyOut); err != nil {
		return nil, err
	}
	if len(legacyOut.Embedding) == 0 {
		return nil, fmt.Errorf("no embedding returned for model %q", model)
	}
	return legacyOut.Embedding, nil
}

// EmbedImage generates a vector embedding for an image using Ollama's multimodal /api/embed or OpenAI-compatible endpoint.
func (c *Client) EmbedImage(ctx context.Context, provider domain.AIProviderType, baseURL, apiKey, model string, imageBytes []byte) ([]float32, error) {
	if provider == domain.ProviderOpenAI || provider == domain.ProviderOMLX {
		baseURL = NormalizeOMLXURL(baseURL)
		model = strings.TrimSpace(model)
		if model == "" {
			return nil, fmt.Errorf("embedding model is not specified")
		}
		if len(imageBytes) == 0 {
			return nil, fmt.Errorf("image bytes are empty")
		}
		b64Image := base64.StdEncoding.EncodeToString(imageBytes)
		payload, err := json.Marshal(openaiEmbeddingsRequest{
			Model: model,
			Input: []map[string]string{{"image": b64Image}},
		})
		if err != nil {
			return nil, err
		}
		endpoint := baseURL + "/v1/embeddings"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if strings.TrimSpace(apiKey) != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("openai embeddings request failed: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("openai embeddings returned status %d: %s", resp.StatusCode, string(b))
		}
		var out openaiEmbeddingsResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return nil, err
		}
		if len(out.Data) == 0 {
			return nil, fmt.Errorf("no embedding returned by openai model %q", model)
		}
		return out.Data[0].Embedding, nil
	}

	baseURL = NormalizeOllamaURL(baseURL)
	model = strings.TrimSpace(model)
	if model == "" {
		return nil, fmt.Errorf("embedding model is not specified")
	}
	if len(imageBytes) == 0 {
		return nil, fmt.Errorf("image bytes are empty")
	}

	b64Image := base64.StdEncoding.EncodeToString(imageBytes)
	payload, err := json.Marshal(ollamaEmbedRequest{
		Model: model,
		Input: []map[string]string{
			{"image": b64Image},
		},
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/embed", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama /api/embed request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("ollama /api/embed returned status %d: %s", resp.StatusCode, string(body))
	}

	var out ollamaEmbedResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.Error != "" {
		return nil, fmt.Errorf("ollama embed error: %s", out.Error)
	}
	if len(out.Embeddings) == 0 {
		return nil, fmt.Errorf("no embeddings returned by model %q", model)
	}
	return out.Embeddings[0], nil
}
