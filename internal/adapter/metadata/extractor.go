package metadata

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
)

// Extractor implements domain.MetadataExtractor using pure Go parsers for PNG, JPEG, WebP, and sidecar files.
type Extractor struct{}

// NewExtractor returns a new pure-Go metadata extractor.
func NewExtractor() *Extractor {
	return &Extractor{}
}

// Extract checks embedded diffusion metadata first: if present, it is used and saved to (media).txt
// (only if (media).txt does not already exist). If the prompt is not in metadata, it uses what (media).txt says.
func (e *Extractor) Extract(ctx context.Context, absPath string, mediaType domain.MediaType) (domain.GenerationParams, int, int, error) {
	ext := strings.ToLower(filepath.Ext(absPath))

	var params domain.GenerationParams
	var width, height int

	switch ext {
	case ".png":
		p, w, h, err := ParsePNGFile(absPath)
		if err == nil {
			params = p
			width = w
			height = h
		}
	case ".jpg", ".jpeg":
		width, height = decodeStandardImageConfig(absPath)
		payloads, err := ExtractJPEGEXIFFromFile(absPath)
		if err == nil && len(payloads) > 0 {
			params = extractEXIFParams(payloads)
		}
		if params.PositivePrompt == "" {
			rawParams := scanRawFileForParameters(absPath)
			if rawParams.WorkflowJSON == "" {
				rawParams.WorkflowJSON = params.WorkflowJSON
			}
			params = rawParams
		}
	case ".webp":
		width, height = decodeStandardImageConfig(absPath)
		payloads, err := ExtractWebPEXIFFromFile(absPath)
		if err == nil && len(payloads) > 0 {
			params = extractEXIFParams(payloads)
		}
		if params.PositivePrompt == "" {
			rawParams := scanRawFileForParameters(absPath)
			if rawParams.WorkflowJSON == "" {
				rawParams.WorkflowJSON = params.WorkflowJSON
			}
			params = rawParams
		}
	case ".mp4", ".mov", ".m4v":
		tags, w, h, err := ParseMP4File(absPath)
		if err == nil {
			if w > 0 && h > 0 {
				width = w
				height = h
			}
			params = extractMP4Params(tags)
		}
		if params.PositivePrompt == "" {
			rawParams := scanRawFileForParameters(absPath)
			if rawParams.PositivePrompt != "" {
				if rawParams.WorkflowJSON == "" {
					rawParams.WorkflowJSON = params.WorkflowJSON
				}
				params = rawParams
			}
		}
	case ".webm", ".mkv":
		tags, w, h, err := ParseEBMLFile(absPath)
		if err == nil {
			if w > 0 && h > 0 {
				width = w
				height = h
			}
			params = extractEBMLParams(tags)
		}
		if params.PositivePrompt == "" {
			rawParams := scanRawFileForParameters(absPath)
			if rawParams.PositivePrompt != "" {
				if rawParams.WorkflowJSON == "" {
					rawParams.WorkflowJSON = params.WorkflowJSON
				}
				params = rawParams
			}
		}
	default:
		if mediaType == domain.MediaTypeImage {
			width, height = decodeStandardImageConfig(absPath)
			params = scanRawFileForParameters(absPath)
		} else if mediaType == domain.MediaTypeVideo {
			mp4Tags, mw, mh, err := ParseMP4File(absPath)
			if err == nil && (len(mp4Tags) > 0 || (mw > 0 && mh > 0)) {
				width, height = mw, mh
				params = extractMP4Params(mp4Tags)
			} else {
				tags, w, h, err := ParseEBMLFile(absPath)
				if err == nil {
					width, height = w, h
					params = extractEBMLParams(tags)
				}
			}
			if width == 0 || height == 0 {
				width, height = 1024, 576
			}
			if params.PositivePrompt == "" {
				rawParams := scanRawFileForParameters(absPath)
				if rawParams.PositivePrompt != "" {
					if rawParams.WorkflowJSON == "" {
						rawParams.WorkflowJSON = params.WorkflowJSON
					}
					params = rawParams
				}
			}
		}
	}

	if mediaType == domain.MediaTypeImage && (width == 0 || height == 0) {
		width, height = decodeStandardImageConfig(absPath)
	}

	hasMetadataPrompt := strings.TrimSpace(params.PositivePrompt) != "" || strings.TrimSpace(params.RawMetadata) != ""

	if hasMetadataPrompt {
		// Contains the prompt that generated it in metadata.
		// Save it to companion <media>.txt only if (media).txt does not already exist.
		_ = WritePromptSidecarTXT(absPath, params)
	} else {
		// If not in metadata, use what (media).txt (or companion sidecar) says
		sidecarParams, _, hasSidecar := readSidecarMetadata(absPath)
		if hasSidecar && sidecarParams.PositivePrompt != "" {
			params = sidecarParams
		}
	}

	// Never keep the positive prompt as its own negative prompt: some ComfyUI
	// workflows wire a ConditioningZeroOut that resolves back to the positive text.
	posNorm := normalizePromptText(params.PositivePrompt)
	negNorm := normalizePromptText(params.NegativePrompt)
	if posNorm != "" && negNorm != "" && strings.TrimSpace(strings.ReplaceAll(negNorm, posNorm, "")) == "" {
		params.NegativePrompt = ""
	}

	if params.Engine == "" {
		params.Engine = domain.EngineUnknown
	}
	return params, width, height, nil
}

func decodeStandardImageConfig(absPath string) (int, int) {
	f, err := os.Open(absPath)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

func scanRawFileForParameters(absPath string) domain.GenerationParams {
	f, err := os.Open(absPath)
	if err != nil {
		return domain.GenerationParams{Engine: domain.EngineUnknown}
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return domain.GenerationParams{Engine: domain.EngineUnknown}
	}

	const halfWindow = 256 * 1024
	const maxFull = 2 * halfWindow
	size := info.Size()
	var sample []byte
	if size <= maxFull {
		sample, err = io.ReadAll(io.LimitReader(f, maxFull))
		if err != nil {
			return domain.GenerationParams{Engine: domain.EngineUnknown}
		}
	} else {
		head := make([]byte, halfWindow)
		tail := make([]byte, halfWindow)
		hn, _ := f.ReadAt(head, 0)
		tn, _ := f.ReadAt(tail, size-halfWindow)
		sample = make([]byte, 0, hn+tn)
		sample = append(sample, head[:hn]...)
		sample = append(sample, tail[:tn]...)
	}

	// Look for "Steps:" marker typical of Automatic1111 / Forge EXIF UserComment
	idx := bytes.Index(sample, []byte("Steps:"))
	if idx > 0 {
		start := idx
		// Walk backwards while characters are printable text up to 64KB
		for start > 0 && (start > idx-65536) {
			b := sample[start-1]
			if b == 0 || (b < 32 && b != '\n' && b != '\r' && b != '\t') {
				break
			}
			start--
		}
		end := idx
		for end < len(sample) && (end < idx+4096) {
			b := sample[end]
			if b == 0 {
				break
			}
			end++
		}
		snippet := cleanPrintableASCII(sample[start:end])
		return ParseA1111Parameters(snippet)
	}

	// Look for JSON prompt marker: "prompt":
	pIdx := bytes.Index(sample, []byte(`"prompt":`))
	if pIdx > 0 {
		start := pIdx
		for start > 0 && (start > pIdx-4096) {
			if sample[start] == '{' {
				break
			}
			start--
		}
		if sample[start] == '{' {
			end := pIdx
			depth := 0
			for end < len(sample) && (end < pIdx+65536) {
				if sample[end] == '{' {
					depth++
				} else if sample[end] == '}' {
					depth--
					if depth == 0 {
						end++
						break
					}
				}
				end++
			}
			if depth == 0 && end > start {
				if parsed, ok := ParseJSONMetadata(string(sample[start:end])); ok && parsed.PositivePrompt != "" {
					return parsed
				}
			}
		}
	}

	return domain.GenerationParams{Engine: domain.EngineUnknown}
}

func readSidecarMetadata(absPath string) (domain.GenerationParams, bool, bool) {
	base := strings.TrimSuffix(absPath, filepath.Ext(absPath))
	for _, sideExt := range []string{".txt", ".caption", ".json"} {
		sidePath := base + sideExt
		rawBytes, err := os.ReadFile(sidePath)
		if err != nil {
			continue
		}
		raw := strings.TrimSpace(string(rawBytes))
		if raw == "" {
			continue
		}
		isTXT := sideExt == ".txt"
		if sideExt == ".json" {
			if p, ok := parseJSONMetadata(raw); ok {
				return p, isTXT, true
			}
		}
		if strings.Contains(raw, "Steps:") || strings.Contains(raw, "Seed:") || strings.Contains(raw, "Negative prompt:") {
			return ParseA1111Parameters(raw), isTXT, true
		}
		return domain.GenerationParams{
			Engine:         domain.EngineUnknown,
			PositivePrompt: raw,
			LoRAs:          extractLoRAs(raw),
			RawMetadata:    raw,
		}, isTXT, true
	}
	return domain.GenerationParams{}, false, false
}

// normalizePromptText lowercases and collapses whitespace so prompts can be compared.
func normalizePromptText(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// WritePromptSidecarTXT writes only the positive prompt to a companion <basename>.txt file
// next to the media resource so future scans can read the prompt directly from .txt.
func WritePromptSidecarTXT(absMediaPath string, params domain.GenerationParams) error {
	pos := strings.TrimSpace(params.PositivePrompt)
	if pos == "" {
		return nil
	}

	base := strings.TrimSuffix(absMediaPath, filepath.Ext(absMediaPath))
	txtPath := base + ".txt"

	if existing, err := os.ReadFile(txtPath); err == nil {
		existingText := strings.TrimSpace(string(existing))
		if existingText == pos {
			return nil
		}
		// Keep richer, user-edited sidecars, but heal ones polluted with the
		// positive prompt repeated as negative by older extractors.
		if existingParams, _, hasExisting := readSidecarMetadata(absMediaPath); hasExisting {
			posNorm := normalizePromptText(existingParams.PositivePrompt)
			negNorm := normalizePromptText(existingParams.NegativePrompt)
			polluted := posNorm != "" && negNorm != "" &&
				(negNorm == posNorm || strings.Contains(negNorm, posNorm) || strings.Contains(posNorm, negNorm))
			if !polluted && len(strings.TrimSpace(existingParams.PositivePrompt)) > len(pos) {
				return nil
			}
		}
	}

	return os.WriteFile(txtPath, []byte(pos+"\n"), 0644)
}

func cleanPrintableASCII(b []byte) string {
	var out strings.Builder
	for _, c := range b {
		if (c >= 32 && c <= 126) || c == '\n' || c == '\r' {
			out.WriteByte(c)
		}
	}
	return strings.TrimSpace(out.String())
}

func extractEXIFParams(payloads [][]byte) domain.GenerationParams {
	if len(payloads) == 0 {
		return domain.GenerationParams{}
	}
	texts := extractEXIFStrings(payloads)
	var params domain.GenerationParams
	for _, s := range texts {
		if parsed, found := ClassifyComment(s); found && parsed.PositivePrompt != "" {
			params = parsed
			break
		}
	}
	if wfInfo, ok := extractWorkflowFromEXIFStrings(texts); ok {
		if params.WorkflowJSON == "" || wfInfo.Kind == "comfyui_workflow" {
			if norm, okNorm := NormalizeValidJSON(wfInfo.JSON); okNorm {
				params.WorkflowJSON = norm
			}
		}
	}
	return params
}

func extractMP4Params(tags map[string]string) domain.GenerationParams {
	var params domain.GenerationParams
	if paramsStr, ok := tags["parameters"]; ok && strings.TrimSpace(paramsStr) != "" {
		params = ParseA1111Parameters(paramsStr)
	}
	wfTag := tags["workflow"]
	if strings.TrimSpace(wfTag) == "" {
		wfTag = tags["Workflow"]
	}
	promptTag := tags["prompt"]
	if strings.TrimSpace(promptTag) == "" {
		promptTag = tags["Prompt"]
	}
	if strings.TrimSpace(promptTag) != "" {
		comfyParams := ExtractComfyGraphParams(promptTag, wfTag)
		if params.PositivePrompt == "" {
			params = comfyParams
		} else {
			params.Engine = domain.EngineComfyUI
			if params.ModelName == "" {
				params.ModelName = comfyParams.ModelName
			}
			if len(params.LoRAs) == 0 {
				params.LoRAs = comfyParams.LoRAs
			}
			if params.WorkflowJSON == "" {
				params.WorkflowJSON = comfyParams.WorkflowJSON
			}
		}
	}
	if params.PositivePrompt == "" {
		for _, k := range []string{"description", "comment", "cmt", "title", "civitaiResources"} {
			if val, ok := tags[k]; ok && strings.TrimSpace(val) != "" {
				if parsed, found := ClassifyComment(val); found && parsed.PositivePrompt != "" {
					params = parsed
					break
				}
			}
		}
	}
	if wfNorm, ok := NormalizeValidJSON(wfTag); ok {
		if params.WorkflowJSON == "" {
			params.WorkflowJSON = wfNorm
		} else if existingInfo, okEx := ClassifyWorkflowJSON(params.WorkflowJSON); !okEx || existingInfo.Kind != "comfyui_workflow" {
			if wfInfo, okWf := ClassifyWorkflowJSON(wfNorm); okWf && wfInfo.Kind == "comfyui_workflow" {
				params.WorkflowJSON = wfNorm
			}
		}
		if params.Engine == "" || params.Engine == domain.EngineUnknown {
			params.Engine = domain.EngineComfyUI
		}
		if params.RawMetadata == "" {
			params.RawMetadata = wfTag
		}
	}
	return params
}

func extractEBMLParams(tags map[string]string) domain.GenerationParams {
	wfTag := tags["WORKFLOW"]
	if strings.TrimSpace(wfTag) == "" {
		wfTag = tags["workflow"]
	}
	promptTag := tags["PROMPT"]
	if strings.TrimSpace(promptTag) == "" {
		promptTag = tags["prompt"]
	}
	var params domain.GenerationParams
	if strings.TrimSpace(promptTag) != "" {
		params = ExtractComfyGraphParams(promptTag, wfTag)
	} else {
		for _, k := range []string{"DESCRIPTION", "COMMENT", "TITLE", "Prompt", "prompt"} {
			if val, ok := tags[k]; ok && strings.TrimSpace(val) != "" {
				if parsed, found := ClassifyComment(val); found && parsed.PositivePrompt != "" {
					params = parsed
					break
				}
			}
		}
	}
	if wfNorm, ok := NormalizeValidJSON(wfTag); ok {
		params.WorkflowJSON = wfNorm
		if params.Engine == "" || params.Engine == domain.EngineUnknown {
			params.Engine = domain.EngineComfyUI
		}
		if params.RawMetadata == "" {
			params.RawMetadata = wfTag
		}
	}
	return params
}
