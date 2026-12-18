package grounding

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	defaultVLMGroundingTimeout = 12 * time.Second
	maxVLMGroundingRespBytes   = 64 * 1024
	maxVLMGroundingImageBytes  = 8 * 1024 * 1024
)

var (
	// ErrVLMTargetNotFound is returned when the L2 VLM explicitly reports found=false or omits valid coordinates.
	ErrVLMTargetNotFound = errors.New("grounding: VLM could not locate target element")
)

// OpenAICompatVLMOptions configures an OpenAI-compatible Vision Language Model (Qwen2.5-VL,
// Qwen3-VL, UI-TARS, GPT-4o, Gemini OpenAI-compat, or local llama-server / Ollama) as an L2 VLMResolver.
type OpenAICompatVLMOptions struct {
	Endpoint   string                 // Full /chat/completions URL or base URL (HTTPS required for remote; HTTP allowed on loopback).
	Model      string                 // Model identifier (e.g. "Qwen/Qwen2.5-VL-7B-Instruct").
	Secret     func() ([]byte, error) // Dynamic secret callback; returned slice is zeroed immediately after use.
	Timeout    time.Duration
	HTTPClient *http.Client
}

// OpenAICompatVLMResolver implements VLMResolver over OpenAI-compatible Chat Completions endpoints.
type OpenAICompatVLMResolver struct {
	endpoint string
	model    string
	secret   func() ([]byte, error)
	client   *http.Client
}

var _ VLMResolver = (*OpenAICompatVLMResolver)(nil)

// NewOpenAICompatVLMResolver validates endpoint transport security and constructs an L2 VLMResolver.
func NewOpenAICompatVLMResolver(opts OpenAICompatVLMOptions) (*OpenAICompatVLMResolver, error) {
	ep, err := normalizeGroundingEndpoint(opts.Endpoint)
	if err != nil {
		return nil, err
	}
	model := strings.TrimSpace(opts.Model)
	if model == "" {
		return nil, errors.New("grounding vlm: model is required")
	}
	cli := opts.HTTPClient
	if cli == nil {
		timeout := opts.Timeout
		if timeout <= 0 {
			timeout = defaultVLMGroundingTimeout
		}
		cli = &http.Client{
			Timeout: timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					MinVersion: tls.VersionTLS12,
				},
				MaxIdleConns:    4,
				IdleConnTimeout: 30 * time.Second,
			},
		}
	}
	return &OpenAICompatVLMResolver{
		endpoint: ep,
		model:    model,
		secret:   opts.Secret,
		client:   cli,
	}, nil
}

func normalizeGroundingEndpoint(raw string) (string, error) {
	verified, err := config.VerifyCustomHTTPEndpoint(raw)
	if err != nil {
		return "", fmt.Errorf("grounding vlm: invalid endpoint: %w", err)
	}
	trimmed := strings.TrimRight(verified, "/")
	if strings.HasSuffix(strings.ToLower(trimmed), "/chat/completions") {
		return trimmed, nil
	}
	return trimmed + "/chat/completions", nil
}

// Resolve locates target in frameJPEG by querying the configured OpenAI-compatible VLM.
// Coordinates are returned in frame pixel space when frameJPEG dimensions can be decoded.
func (r *OpenAICompatVLMResolver) Resolve(ctx context.Context, target string, frameJPEG []byte) (domain.Point, float64, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return domain.Point{}, 0, errors.New("grounding vlm: target description is required")
	}
	if len(frameJPEG) == 0 {
		return domain.Point{}, 0, errors.New("grounding vlm: screenshot frame is empty")
	}
	if len(frameJPEG) > maxVLMGroundingImageBytes {
		return domain.Point{}, 0, errors.New("grounding vlm: screenshot frame exceeds maximum size")
	}

	var apiKey []byte
	if r.secret != nil {
		k, err := r.secret()
		if err != nil {
			if !config.IsSecretMissing(err) || !config.IsLoopbackEndpoint(r.endpoint) {
				return domain.Point{}, 0, fmt.Errorf("grounding vlm: credential unavailable: %w", err)
			}
		} else {
			apiKey = bytes.TrimSpace(k)
		}
	}
	defer config.ZeroBytes(apiKey)
	if len(apiKey) == 0 && !config.IsLoopbackEndpoint(r.endpoint) {
		return domain.Point{}, 0, config.ErrSecretNotFound
	}

	frameW, frameH := 0, 0
	mimeType := "image/jpeg"
	if cfg, format, err := image.DecodeConfig(bytes.NewReader(frameJPEG)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		frameW, frameH = cfg.Width, cfg.Height
		if strings.EqualFold(format, "png") {
			mimeType = "image/png"
		}
	}

	dataURL := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(frameJPEG)
	userPrompt := fmt.Sprintf(
		`Locate the UI control described as %q in this screenshot. Return ONLY valid JSON with normalized 0-1000 coordinates relative to the full image (0,0 is top-left; 1000,1000 is bottom-right): {"found":true,"x":500,"y":500,"confidence":0.95}. If the control is not visible or is ambiguous, return {"found":false}.`,
		target,
	)

	payload := map[string]any{
		"model":       r.model,
		"temperature": 0,
		"max_tokens":  160,
		"messages": []map[string]any{
			{
				"role":    "system",
				"content": "You are a precise UI visual grounding engine. Reply with strict JSON only, no markdown or commentary.",
			},
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": userPrompt},
					{"type": "image_url", "image_url": map[string]string{"url": dataURL}},
				},
			},
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return domain.Point{}, 0, fmt.Errorf("grounding vlm: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return domain.Point{}, 0, fmt.Errorf("grounding vlm: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if len(apiKey) > 0 {
		req.Header.Set("Authorization", "Bearer "+string(apiKey))
	}

	resp, err := r.client.Do(req)
	if err != nil {
		return domain.Point{}, 0, fmt.Errorf("grounding vlm: request failed: %w", sanitizeTransportError(err, apiKey))
	}
	defer func() { _ = resp.Body.Close() }()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxVLMGroundingRespBytes+1))
	if err != nil {
		return domain.Point{}, 0, fmt.Errorf("grounding vlm: read response: %w", err)
	}
	if len(rawResp) > maxVLMGroundingRespBytes {
		return domain.Point{}, 0, errors.New("grounding vlm: response exceeded size limit")
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return domain.Point{}, 0, fmt.Errorf("grounding vlm: HTTP redirect rejected (status %d)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return domain.Point{}, 0, fmt.Errorf("grounding vlm: HTTP status %d", resp.StatusCode)
	}

	content, err := extractOpenAIChatContent(rawResp)
	if err != nil {
		return domain.Point{}, 0, err
	}
	return parseVLMGroundingContent(content, frameW, frameH)
}

func sanitizeTransportError(err error, secret []byte) error {
	if err == nil || len(secret) == 0 {
		return err
	}
	msg := err.Error()
	s := string(secret)
	if strings.Contains(msg, s) {
		return errors.New(strings.ReplaceAll(msg, s, "[REDACTED]"))
	}
	return err
}

func extractOpenAIChatContent(raw []byte) (string, error) {
	var env struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return "", fmt.Errorf("grounding vlm: decode response envelope: %w", err)
	}
	if len(env.Choices) == 0 {
		return "", errors.New("grounding vlm: response contained no choices")
	}
	rawContent := bytes.TrimSpace(env.Choices[0].Message.Content)
	if len(rawContent) == 0 {
		return "", errors.New("grounding vlm: empty message content")
	}
	var asStr string
	if err := json.Unmarshal(rawContent, &asStr); err == nil {
		return strings.TrimSpace(asStr), nil
	}
	// Some OpenAI-compatible servers return structured content parts: [{"type":"text","text":"..."}].
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(rawContent, &parts); err == nil {
		var b strings.Builder
		for _, p := range parts {
			if strings.TrimSpace(p.Text) != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(strings.TrimSpace(p.Text))
			}
		}
		if b.Len() > 0 {
			return b.String(), nil
		}
	}
	return "", errors.New("grounding vlm: unsupported message content format")
}

// parseVLMGroundingContent parses JSON object or array grounding outputs from heterogeneous VLMs:
//   - {"found":true,"x":500,"y":250,"confidence":0.95}
//   - {"point":[500,250]} / {"point_2d":[500,250]} / {"coordinates":[500,250]}
//   - {"bbox_2d":[x1,y1,x2,y2]} / {"bbox":[x1,y1,x2,y2]}
//   - Bare array [500, 250] or [x1, y1, x2, y2] (Qwen-VL / UI-TARS style)
func parseVLMGroundingContent(content string, frameW, frameH int) (domain.Point, float64, error) {
	cleaned := stripJSONCodeFence(content)
	if cleaned == "" {
		return domain.Point{}, 0, ErrVLMTargetNotFound
	}

	// Extract first JSON value ({...} or [...]) in case a VLM wraps JSON with terse prose.
	candidate := extractFirstJSONSpan(cleaned)
	if candidate == "" {
		return domain.Point{}, 0, ErrVLMTargetNotFound
	}

	if strings.HasPrefix(candidate, "[") {
		var nums []float64
		if err := json.Unmarshal([]byte(candidate), &nums); err != nil {
			return domain.Point{}, 0, fmt.Errorf("grounding vlm: parse array coordinates: %w", err)
		}
		pt, ok := pointFromCoordSlice(nums)
		if !ok {
			return domain.Point{}, 0, ErrVLMTargetNotFound
		}
		return projectVLMPoint(pt, "", frameW, frameH), 0.85, nil
	}

	var obj struct {
		Found       *bool     `json:"found"`
		X           *float64  `json:"x"`
		Y           *float64  `json:"y"`
		Confidence  *float64  `json:"confidence"`
		CoordSpace  string    `json:"coord_space"`
		Point       []float64 `json:"point"`
		Point2D     []float64 `json:"point_2d"`
		Coordinates []float64 `json:"coordinates"`
		BBox2D      []float64 `json:"bbox_2d"`
		BBox        []float64 `json:"bbox"`
	}
	if err := json.Unmarshal([]byte(candidate), &obj); err != nil {
		return domain.Point{}, 0, fmt.Errorf("grounding vlm: parse object coordinates: %w", err)
	}
	if obj.Found != nil && !*obj.Found {
		return domain.Point{}, 0, ErrVLMTargetNotFound
	}

	var rawPt domain.Point
	hasPt := false
	switch {
	case obj.X != nil && obj.Y != nil:
		rawPt = domain.Point{X: *obj.X, Y: *obj.Y}
		hasPt = true
	case len(obj.Point) > 0:
		rawPt, hasPt = pointFromCoordSlice(obj.Point)
	case len(obj.Point2D) > 0:
		rawPt, hasPt = pointFromCoordSlice(obj.Point2D)
	case len(obj.Coordinates) > 0:
		rawPt, hasPt = pointFromCoordSlice(obj.Coordinates)
	case len(obj.BBox2D) > 0:
		rawPt, hasPt = pointFromCoordSlice(obj.BBox2D)
	case len(obj.BBox) > 0:
		rawPt, hasPt = pointFromCoordSlice(obj.BBox)
	}
	if !hasPt || !isFinitePoint(rawPt) || rawPt.X < 0 || rawPt.Y < 0 {
		return domain.Point{}, 0, ErrVLMTargetNotFound
	}

	conf := 0.85
	if obj.Confidence != nil && !math.IsNaN(*obj.Confidence) && !math.IsInf(*obj.Confidence, 0) {
		conf = clampFloat(*obj.Confidence, 0, 1)
	}
	return projectVLMPoint(rawPt, obj.CoordSpace, frameW, frameH), conf, nil
}

func pointFromCoordSlice(nums []float64) (domain.Point, bool) {
	switch len(nums) {
	case 2:
		pt := domain.Point{X: nums[0], Y: nums[1]}
		return pt, isFinitePoint(pt) && pt.X >= 0 && pt.Y >= 0
	case 4:
		for _, v := range nums {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				return domain.Point{}, false
			}
		}
		return domain.Point{
			X: (nums[0] + nums[2]) / 2,
			Y: (nums[1] + nums[3]) / 2,
		}, true
	default:
		return domain.Point{}, false
	}
}

func projectVLMPoint(pt domain.Point, coordSpace string, frameW, frameH int) domain.Point {
	if frameW <= 0 || frameH <= 0 {
		return pt
	}
	space := strings.ToLower(strings.TrimSpace(coordSpace))
	var out domain.Point
	switch space {
	case "pixel", "pixels", "px":
		out = pt
	case "normalized_1", "unit":
		out = domain.Point{X: pt.X * float64(frameW), Y: pt.Y * float64(frameH)}
	case "normalized_1000", "qwen_1000":
		out = domain.Point{X: pt.X / 1000.0 * float64(frameW), Y: pt.Y / 1000.0 * float64(frameH)}
	default:
		// Default prompt contract asks for 0..1000 normalized coordinates.
		// Handle unit [0..1] floats when both values are strictly fractional <= 1.0,
		// and preserve explicit pixel coordinates if any coordinate exceeds 1000.
		switch {
		case pt.X > 1000 || pt.Y > 1000:
			out = pt
		case pt.X <= 1.0 && pt.Y <= 1.0 && (pt.X != math.Trunc(pt.X) || pt.Y != math.Trunc(pt.Y)):
			out = domain.Point{X: pt.X * float64(frameW), Y: pt.Y * float64(frameH)}
		default:
			out = domain.Point{X: pt.X / 1000.0 * float64(frameW), Y: pt.Y / 1000.0 * float64(frameH)}
		}
	}
	maxX := math.Max(0, float64(frameW)-1)
	maxY := math.Max(0, float64(frameH)-1)
	out.X = clampFloat(out.X, 0, maxX)
	out.Y = clampFloat(out.Y, 0, maxY)
	return out
}

func stripJSONCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = s[idx+1:]
		} else {
			s = strings.TrimPrefix(s, "```")
			s = strings.TrimPrefix(s, "json")
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	return strings.TrimSpace(s)
}

func extractFirstJSONSpan(s string) string {
	startObj := strings.IndexByte(s, '{')
	startArr := strings.IndexByte(s, '[')
	start := -1
	openCh, closeCh := byte(0), byte(0)
	switch {
	case startObj >= 0 && (startArr < 0 || startObj < startArr):
		start, openCh, closeCh = startObj, '{', '}'
	case startArr >= 0:
		start, openCh, closeCh = startArr, '[', ']'
	default:
		return ""
	}
	depth := 0
	inStr := false
	escaped := false
	for i := start; i < len(s); i++ {
		ch := s[i]
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case openCh:
			depth++
		case closeCh:
			depth--
			if depth == 0 {
				return s[start : i+1]
			}
		}
	}
	return ""
}
