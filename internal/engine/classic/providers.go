package classic

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/decision"
	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	defaultClassicHTTPTimeout = 20 * time.Second
	maxClassicResponseBytes   = 256 * 1024
	defaultAnthropicVersion   = "2023-06-01"
	classicSystemPrompt       = `You are Dive Makeup's bounded desktop planning model. Given the user's goal, active window metadata, and recent step transcript, choose ONE concrete next desktop action, ask a brief clarification question when blocked by ambiguity, or finish the task.
Return ONLY valid JSON matching:
{"done":false,"summary":"short step summary","thought":"brief reasoning","clarify_question":"","action":{"kind":"move|click|double_click|right_click|drag|scroll|text|press|hotkey|release|focus_window","x":0,"y":0,"end_x":0,"end_y":0,"delta_x":0,"delta_y":0,"text":"","keys":[],"mouse_button":"","target_window_id":"","summary":""}}
If user clarification is needed, set "clarify_question" and omit "action". If the goal is complete, set "done":true and omit "action". Never fabricate verification of an unconfirmed action.`
)

// StepTranscript summarizes a prior step for bounded planner context (never includes secrets or raw images).
type StepTranscript struct {
	Seq        int    `json:"seq"`
	ActionID   string `json:"action_id"`
	ActionKind string `json:"action_kind"`
	Summary    string `json:"summary"`
	Outcome    string `json:"outcome"`
	Verified   bool   `json:"verified"`
}

// PlanRequest carries sanitized, privacy-verified observation metadata to a Classic planner.
type PlanRequest struct {
	TaskID       string
	Prompt       string
	StepSeq      int
	History      []StepTranscript
	Observation  domain.ObservationSnapshot
	AdvisoryHint string // Optional non-authoritative harness advisory (e.g. unchanged screen after verified step).
}

// PlanDecision is the single bounded step returned by a Classic planner.
type PlanDecision struct {
	Done            bool
	Summary         string
	Thought         string
	ClarifyQuestion string
	Refused         bool // Set when planner refuses BEFORE any OS action is submitted.
	Action          *domain.Action
}

// Planner generates the next discrete desktop action or completion signal from an observation.
type Planner interface {
	Name() string
	Plan(ctx context.Context, req PlanRequest) (PlanDecision, error)
}

type jsonActionWire struct {
	Kind           string   `json:"kind"`
	X              float64  `json:"x,omitempty"`
	Y              float64  `json:"y,omitempty"`
	EndX           float64  `json:"end_x,omitempty"`
	EndY           float64  `json:"end_y,omitempty"`
	DeltaX         float64  `json:"delta_x,omitempty"`
	DeltaY         float64  `json:"delta_y,omitempty"`
	Text           string   `json:"text,omitempty"`
	Keys           []string `json:"keys,omitempty"`
	MouseButton    string   `json:"mouse_button,omitempty"`
	TargetWindowID string   `json:"target_window_id,omitempty"`
	DisplayID      string   `json:"display_id,omitempty"`
	Summary        string   `json:"summary,omitempty"`
}

type jsonPlanWire struct {
	Done            bool            `json:"done"`
	Summary         string          `json:"summary"`
	Thought         string          `json:"thought,omitempty"`
	ClarifyQuestion string          `json:"clarify_question,omitempty"`
	Refused         bool            `json:"refused,omitempty"`
	Action          *jsonActionWire `json:"action,omitempty"`
}

const maxPlannerTextRunes = 512

// sanitizePlannerText validates UTF-8, strips control characters, and caps planner-authored
// summaries/clarification questions so untrusted LLM output cannot flood UI or TTS (Pi Shard 2 P2-7).
func sanitizePlannerText(raw string) string {
	if !utf8.ValidString(raw) {
		raw = strings.ToValidUTF8(raw, "")
	}
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if r == '\r' || r == '\n' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.Join(strings.Fields(b.String()), " ")
	runes := []rune(clean)
	if len(runes) > maxPlannerTextRunes {
		return string(runes[:maxPlannerTextRunes])
	}
	return clean
}

func (w jsonPlanWire) toDecision() (PlanDecision, error) {
	dec := PlanDecision{
		Done:            w.Done,
		Summary:         sanitizePlannerText(w.Summary),
		Thought:         sanitizePlannerText(w.Thought),
		ClarifyQuestion: sanitizePlannerText(w.ClarifyQuestion),
		Refused:         w.Refused,
	}
	if dec.Done || dec.ClarifyQuestion != "" || dec.Refused {
		return dec, nil
	}
	if w.Action == nil || strings.TrimSpace(w.Action.Kind) == "" {
		return PlanDecision{}, errors.New("classic: planner returned done=false without a valid action")
	}
	dec.Action = &domain.Action{
		Kind:           domain.ActionKind(strings.TrimSpace(w.Action.Kind)),
		TargetPoint:    domain.Point{X: w.Action.X, Y: w.Action.Y},
		EndPoint:       domain.Point{X: w.Action.EndX, Y: w.Action.EndY},
		DeltaX:         w.Action.DeltaX,
		DeltaY:         w.Action.DeltaY,
		Text:           w.Action.Text,
		Keys:           w.Action.Keys,
		MouseButton:    strings.TrimSpace(w.Action.MouseButton),
		TargetWindowID: strings.TrimSpace(w.Action.TargetWindowID),
		DisplayID:      strings.TrimSpace(w.Action.DisplayID),
		Summary:        strings.TrimSpace(w.Action.Summary),
	}
	return dec, nil
}

func newHardenedHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = defaultClassicHTTPTimeout
	}
	return &http.Client{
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

func buildUserPromptText(req PlanRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Task ID: %s\nStep: %d\nGoal: %s\n", req.TaskID, req.StepSeq, strings.TrimSpace(req.Prompt))
	w := req.Observation.ActiveWindow
	fmt.Fprintf(&b, "Active Window: id=%q app=%q title=%q bounds=(%.0f,%.0f %.0fx%.0f)\n",
		w.WindowID, w.AppID, w.Title, w.Bounds.X, w.Bounds.Y, w.Bounds.Width, w.Bounds.Height)
	if len(req.History) > 0 {
		b.WriteString("Recent Steps:\n")
		start := 0
		if len(req.History) > 8 {
			start = len(req.History) - 8
		}
		for _, h := range req.History[start:] {
			fmt.Fprintf(&b, "- #%d action=%s kind=%s outcome=%s verified=%t summary=%q\n",
				h.Seq, h.ActionID, h.ActionKind, h.Outcome, h.Verified, h.Summary)
		}
	}
	if strings.TrimSpace(req.AdvisoryHint) != "" {
		fmt.Fprintf(&b, "Harness Advisory: %s\n", strings.TrimSpace(req.AdvisoryHint))
	}
	return b.String()
}

func stripMarkdownFence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = s[idx+1:]
		} else {
			// Handle single-line fenced JSON like ```{"done":true}``` (ZCode P2-4).
			s = strings.TrimPrefix(s, "```")
			s = strings.TrimPrefix(s, "json")
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	return strings.TrimSpace(s)
}

// OpenAICompatConfig configures an OpenAI-compatible Classic planner (OpenCode Go DeepSeek V4.1 Flash,
// OpenAI GPT, Ollama, or LM Studio).
type OpenAICompatConfig struct {
	Endpoint     string
	Model        string
	APIKey       string
	APIKeyBytes  []byte // Optional byte-slice secret avoiding immutable Go string copies (Astra P2-6).
	ExtraHeaders map[string]string
	SendImage    bool
	Timeout      time.Duration
	HTTPClient   *http.Client
}

// OpenAICompatPlanner implements Planner over OpenAI-compatible Chat Completions endpoints.
type OpenAICompatPlanner struct {
	mu           sync.Mutex
	closed       bool
	endpoint     string
	model        string
	apiKey       []byte
	extraHeaders map[string]string
	sendImage    bool
	client       *http.Client
}

// NewOpenAICompatPlanner validates endpoint TLS/loopback rules and initializes a hardened OpenAI-compatible planner.
func NewOpenAICompatPlanner(cfg OpenAICompatConfig) (*OpenAICompatPlanner, error) {
	ep := strings.TrimSpace(cfg.Endpoint)
	if err := decision.ValidateDecisionEndpoint(ep); err != nil {
		return nil, fmt.Errorf("classic openai: %w", err)
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, errors.New("classic openai: model is required")
	}
	cli := cfg.HTTPClient
	if cli == nil {
		cli = newHardenedHTTPClient(cfg.Timeout)
	}
	hdrs := make(map[string]string, len(cfg.ExtraHeaders))
	for k, v := range cfg.ExtraHeaders {
		// Never allow ExtraHeaders to override Authorization or Content-Type (ZCode P2-6).
		if strings.EqualFold(strings.TrimSpace(k), "Authorization") || strings.EqualFold(strings.TrimSpace(k), "Content-Type") {
			continue
		}
		hdrs[k] = v
	}
	var keyBuf []byte
	if len(cfg.APIKeyBytes) > 0 {
		keyBuf = bytes.Clone(bytes.TrimSpace(cfg.APIKeyBytes))
	} else if s := strings.TrimSpace(cfg.APIKey); s != "" {
		keyBuf = []byte(s)
	}
	return &OpenAICompatPlanner{
		endpoint:     ep,
		model:        model,
		apiKey:       keyBuf,
		extraHeaders: hdrs,
		sendImage:    cfg.SendImage,
		client:       cli,
	}, nil
}

// Close zeroes in-memory API key bytes and marks the planner closed (ZCode P2-8).
func (p *OpenAICompatPlanner) Close() {
	p.mu.Lock()
	clear(p.apiKey)
	p.apiKey = nil
	p.closed = true
	p.mu.Unlock()
}

func (p *OpenAICompatPlanner) Name() string { return "openai_compat:" + p.model }

func (p *OpenAICompatPlanner) Plan(ctx context.Context, req PlanRequest) (PlanDecision, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return PlanDecision{}, errors.New("classic openai: planner closed")
	}
	keyCopy := bytes.Clone(p.apiKey)
	p.mu.Unlock()
	defer clear(keyCopy)
	userText := buildUserPromptText(req)
	var userContent any = userText
	if p.sendImage && len(req.Observation.EncodedJPEG) > 0 && !req.Observation.SelfPolluted {
		userContent = []map[string]any{
			{"type": "text", "text": userText},
			{
				"type": "image_url",
				"image_url": map[string]string{
					"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(req.Observation.EncodedJPEG),
				},
			},
		}
	}

	bodyObj := map[string]any{
		"model":       p.model,
		"temperature": 0,
		"max_tokens":  512,
		"response_format": map[string]string{
			"type": "json_object",
		},
		"messages": []map[string]any{
			{"role": "system", "content": classicSystemPrompt},
			{"role": "user", "content": userContent},
		},
	}
	rawReq, err := json.Marshal(bodyObj)
	if err != nil {
		return PlanDecision{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return PlanDecision{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if len(keyCopy) > 0 {
		httpReq.Header.Set("Authorization", "Bearer "+string(keyCopy))
	}
	for k, v := range p.extraHeaders {
		httpReq.Header.Set(k, v)
	}

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return PlanDecision{}, fmt.Errorf("classic openai: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxClassicResponseBytes+1))
	if err != nil {
		return PlanDecision{}, fmt.Errorf("classic openai: read body: %w", err)
	}
	if len(rawResp) > maxClassicResponseBytes {
		return PlanDecision{}, errors.New("classic openai: response exceeds 256 KiB cap")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PlanDecision{}, fmt.Errorf("classic openai: HTTP %d", resp.StatusCode)
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return PlanDecision{}, fmt.Errorf("classic openai: decode envelope: %w", err)
	}
	if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
		return PlanDecision{}, errors.New("classic openai: empty completion content")
	}

	var wire jsonPlanWire
	if err := json.Unmarshal([]byte(stripMarkdownFence(parsed.Choices[0].Message.Content)), &wire); err != nil {
		return PlanDecision{}, fmt.Errorf("classic openai: decode plan JSON: %w", err)
	}
	return wire.toDecision()
}

// AnthropicCompatConfig configures an Anthropic Messages API planner with strict security parity (Codex P1-4).
type AnthropicCompatConfig struct {
	Endpoint         string
	Model            string
	APIKey           string
	APIKeyBytes      []byte // Optional byte-slice secret avoiding immutable Go string copies (Astra P2-6).
	AnthropicVersion string
	SendImage        bool
	Timeout          time.Duration
	HTTPClient       *http.Client
}

// AnthropicCompatPlanner implements Planner over Anthropic /v1/messages using structured tool_use.
type AnthropicCompatPlanner struct {
	mu               sync.Mutex
	closed           bool
	endpoint         string
	model            string
	apiKey           []byte
	anthropicVersion string
	sendImage        bool
	client           *http.Client
}

// NewAnthropicCompatPlanner enforces endpoint HTTPS/loopback validation, TLS >= 1.2, no redirects,
// bounded response reads, and key zeroing on Close (Codex P1-4).
func NewAnthropicCompatPlanner(cfg AnthropicCompatConfig) (*AnthropicCompatPlanner, error) {
	ep := strings.TrimSpace(cfg.Endpoint)
	if ep == "" {
		ep = "https://api.anthropic.com/v1/messages"
	}
	if err := decision.ValidateDecisionEndpoint(ep); err != nil {
		return nil, fmt.Errorf("classic anthropic: %w", err)
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, errors.New("classic anthropic: model is required")
	}
	var keyBuf []byte
	if len(cfg.APIKeyBytes) > 0 {
		keyBuf = bytes.Clone(bytes.TrimSpace(cfg.APIKeyBytes))
	} else if s := strings.TrimSpace(cfg.APIKey); s != "" {
		keyBuf = []byte(s)
	}
	// Remote HTTPS Anthropic endpoints require an API key; loopback endpoints (local proxies/Ollama) allow empty key (Astra P2-3).
	if len(keyBuf) == 0 && !config.IsLoopbackEndpoint(ep) {
		return nil, errors.New("classic anthropic: api key is required")
	}
	ver := strings.TrimSpace(cfg.AnthropicVersion)
	if ver == "" {
		ver = defaultAnthropicVersion
	}
	cli := cfg.HTTPClient
	if cli == nil {
		cli = newHardenedHTTPClient(cfg.Timeout)
	}
	return &AnthropicCompatPlanner{
		endpoint:         ep,
		model:            model,
		apiKey:           keyBuf,
		anthropicVersion: ver,
		sendImage:        cfg.SendImage,
		client:           cli,
	}, nil
}

// Close zeroes in-memory API key bytes and marks the planner closed (ZCode P2-8).
func (p *AnthropicCompatPlanner) Close() {
	p.mu.Lock()
	clear(p.apiKey)
	p.apiKey = nil
	p.closed = true
	p.mu.Unlock()
}

func (p *AnthropicCompatPlanner) Name() string { return "anthropic_compat:" + p.model }

func (p *AnthropicCompatPlanner) Plan(ctx context.Context, req PlanRequest) (PlanDecision, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return PlanDecision{}, errors.New("classic anthropic: planner closed")
	}
	keyCopy := bytes.Clone(p.apiKey)
	p.mu.Unlock()
	defer clear(keyCopy)

	blocks := []map[string]any{
		{"type": "text", "text": buildUserPromptText(req)},
	}
	if p.sendImage && len(req.Observation.EncodedJPEG) > 0 && !req.Observation.SelfPolluted {
		blocks = append(blocks, map[string]any{
			"type": "image",
			"source": map[string]string{
				"type":       "base64",
				"media_type": "image/jpeg",
				"data":       base64.StdEncoding.EncodeToString(req.Observation.EncodedJPEG),
			},
		})
	}

	bodyObj := map[string]any{
		"model":       p.model,
		"max_tokens":  512,
		"temperature": 0,
		"system":      classicSystemPrompt,
		"tool_choice": map[string]string{"type": "any"},
		"tools": []map[string]any{
			{
				"name":        "desktop_action",
				"description": "Propose one bounded desktop action for Dive Makeup SafetyBroker.",
				"input_schema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"kind":             map[string]string{"type": "string"},
						"x":                map[string]string{"type": "number"},
						"y":                map[string]string{"type": "number"},
						"end_x":            map[string]string{"type": "number"},
						"end_y":            map[string]string{"type": "number"},
						"delta_x":          map[string]string{"type": "number"},
						"delta_y":          map[string]string{"type": "number"},
						"text":             map[string]string{"type": "string"},
						"keys":             map[string]any{"type": "array", "items": map[string]string{"type": "string"}},
						"mouse_button":     map[string]string{"type": "string"},
						"target_window_id": map[string]string{"type": "string"},
						"summary":          map[string]string{"type": "string"},
					},
					"required": []string{"kind"},
				},
			},
			{
				"name":        "finish_task",
				"description": "Mark the current task as completed after verifying the desktop state.",
				"input_schema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"summary": map[string]string{"type": "string"},
					},
					"required": []string{"summary"},
				},
			},
		},
		"messages": []map[string]any{
			{"role": "user", "content": blocks},
		},
	}

	rawReq, err := json.Marshal(bodyObj)
	if err != nil {
		return PlanDecision{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return PlanDecision{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if len(keyCopy) > 0 {
		httpReq.Header.Set("x-api-key", string(keyCopy))
	}
	httpReq.Header.Set("anthropic-version", p.anthropicVersion)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return PlanDecision{}, fmt.Errorf("classic anthropic: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxClassicResponseBytes+1))
	if err != nil {
		return PlanDecision{}, fmt.Errorf("classic anthropic: read body: %w", err)
	}
	if len(rawResp) > maxClassicResponseBytes {
		return PlanDecision{}, errors.New("classic anthropic: response exceeds 256 KiB cap")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PlanDecision{}, fmt.Errorf("classic anthropic: HTTP %d", resp.StatusCode)
	}

	var parsed struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
	}
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return PlanDecision{}, fmt.Errorf("classic anthropic: decode envelope: %w", err)
	}

	var thought string
	for _, blk := range parsed.Content {
		switch blk.Type {
		case "text":
			if thought == "" {
				thought = strings.TrimSpace(blk.Text)
			}
		case "tool_use":
			switch blk.Name {
			case "finish_task":
				var fin struct {
					Summary string `json:"summary"`
				}
				if err := json.Unmarshal(blk.Input, &fin); err != nil {
					return PlanDecision{}, fmt.Errorf("classic anthropic: decode finish_task: %w", err)
				}
				return PlanDecision{Done: true, Summary: strings.TrimSpace(fin.Summary), Thought: thought}, nil
			case "desktop_action":
				var act jsonActionWire
				if err := json.Unmarshal(blk.Input, &act); err != nil {
					return PlanDecision{}, fmt.Errorf("classic anthropic: decode desktop_action: %w", err)
				}
				return jsonPlanWire{
					Done:    false,
					Summary: act.Summary,
					Thought: thought,
					Action:  &act,
				}.toDecision()
			}
		}
	}
	return PlanDecision{}, errors.New("classic anthropic: response contained neither desktop_action nor finish_task tool_use")
}

// OpenAIResponsesPlanner implements Planner over OpenAI's /v1/responses API with mandatory
// "store": false, typed input_text/input_image items, strict refusal/incomplete/failed handling,
// and in-memory key zeroing on Close (v0.5.1 Batch 3.3).
type OpenAIResponsesPlanner struct {
	mu           sync.Mutex
	closed       bool
	endpoint     string
	model        string
	apiKey       []byte
	extraHeaders map[string]string
	sendImage    bool
	client       *http.Client
}

// NewOpenAIResponsesPlanner validates endpoint TLS/loopback rules and initializes an OpenAI Responses planner.
func NewOpenAIResponsesPlanner(cfg OpenAICompatConfig) (*OpenAIResponsesPlanner, error) {
	ep := strings.TrimSpace(cfg.Endpoint)
	if err := decision.ValidateDecisionEndpoint(ep); err != nil {
		return nil, fmt.Errorf("classic openai_responses: %w", err)
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, errors.New("classic openai_responses: model is required")
	}
	cli := cfg.HTTPClient
	if cli == nil {
		cli = newHardenedHTTPClient(cfg.Timeout)
	}
	hdrs := make(map[string]string, len(cfg.ExtraHeaders))
	for k, v := range cfg.ExtraHeaders {
		if strings.EqualFold(strings.TrimSpace(k), "Authorization") || strings.EqualFold(strings.TrimSpace(k), "Content-Type") {
			continue
		}
		hdrs[k] = v
	}
	var keyBuf []byte
	if len(cfg.APIKeyBytes) > 0 {
		keyBuf = bytes.Clone(bytes.TrimSpace(cfg.APIKeyBytes))
	} else if s := strings.TrimSpace(cfg.APIKey); s != "" {
		keyBuf = []byte(s)
	}
	return &OpenAIResponsesPlanner{
		endpoint:     ep,
		model:        model,
		apiKey:       keyBuf,
		extraHeaders: hdrs,
		sendImage:    cfg.SendImage,
		client:       cli,
	}, nil
}

// Close zeroes in-memory API key bytes and marks the planner closed.
func (p *OpenAIResponsesPlanner) Close() {
	p.mu.Lock()
	clear(p.apiKey)
	p.apiKey = nil
	p.closed = true
	p.mu.Unlock()
}

func (p *OpenAIResponsesPlanner) Name() string { return "openai_responses:" + p.model }

func (p *OpenAIResponsesPlanner) Plan(ctx context.Context, req PlanRequest) (PlanDecision, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return PlanDecision{}, errors.New("classic openai_responses: planner closed")
	}
	keyCopy := bytes.Clone(p.apiKey)
	p.mu.Unlock()
	defer clear(keyCopy)

	userParts := []map[string]any{
		{"type": "input_text", "text": buildUserPromptText(req)},
	}
	if p.sendImage && len(req.Observation.EncodedJPEG) > 0 && !req.Observation.SelfPolluted {
		userParts = append(userParts, map[string]any{
			"type":      "input_image",
			"image_url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(req.Observation.EncodedJPEG),
		})
	}

	bodyObj := map[string]any{
		"model":             p.model,
		"store":             false,
		"temperature":       0,
		"max_output_tokens": 512,
		"instructions":      classicSystemPrompt,
		"text": map[string]any{
			"format": map[string]string{"type": "json_object"},
		},
		"input": []map[string]any{
			{"role": "user", "content": userParts},
		},
	}
	rawReq, err := json.Marshal(bodyObj)
	if err != nil {
		return PlanDecision{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return PlanDecision{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if len(keyCopy) > 0 {
		httpReq.Header.Set("Authorization", "Bearer "+string(keyCopy))
	}
	for k, v := range p.extraHeaders {
		httpReq.Header.Set(k, v)
	}

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return PlanDecision{}, fmt.Errorf("classic openai_responses: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxClassicResponseBytes+1))
	if err != nil {
		return PlanDecision{}, fmt.Errorf("classic openai_responses: read body: %w", err)
	}
	if len(rawResp) > maxClassicResponseBytes {
		return PlanDecision{}, errors.New("classic openai_responses: response exceeds 256 KiB cap")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PlanDecision{}, fmt.Errorf("classic openai_responses: HTTP %d", resp.StatusCode)
	}

	var parsed struct {
		Status string `json:"status"`
		Error  *struct {
			Code string `json:"code"`
		} `json:"error"`
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return PlanDecision{}, fmt.Errorf("classic openai_responses: decode envelope: %w", err)
	}
	if parsed.Error != nil {
		return PlanDecision{}, errors.New("classic openai_responses: upstream returned error object")
	}
	switch strings.ToLower(strings.TrimSpace(parsed.Status)) {
	case "", "completed":
	case "incomplete", "failed", "cancelled":
		return PlanDecision{}, fmt.Errorf("classic openai_responses: terminal status %s", parsed.Status)
	default:
		return PlanDecision{}, fmt.Errorf("classic openai_responses: unexpected status %q", parsed.Status)
	}

	var content strings.Builder
	for _, item := range parsed.Output {
		for _, part := range item.Content {
			switch part.Type {
			case "refusal":
				return PlanDecision{Refused: true, Summary: "planner refused request"}, nil
			case "output_text":
				content.WriteString(part.Text)
			}
		}
	}
	txt := strings.TrimSpace(content.String())
	if txt == "" {
		return PlanDecision{}, errors.New("classic openai_responses: empty output_text")
	}

	var wire jsonPlanWire
	if err := json.Unmarshal([]byte(stripMarkdownFence(txt)), &wire); err != nil {
		return PlanDecision{}, fmt.Errorf("classic openai_responses: decode plan JSON: %w", err)
	}
	return wire.toDecision()
}
