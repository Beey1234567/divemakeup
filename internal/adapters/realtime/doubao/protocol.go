// Package doubao implements Dive Makeup's pure-Go, zero-MyGo, read-only real-time multimodal Tutor
// provider for ByteDance Volcengine Doubao-Seed-Realtime-1.0 (JSON V3 WebSocket protocol on
// wss://openspeech.bytedance.com/api/v3/realtime).
//
// Security & protocol invariants:
//   - Official verified EndpointDoubaoSeedRealtime ONLY; X-Api-Key header ONLY (never query string).
//   - Strictly isolated SecretKeyDoubaoAPIKey (never falls back to Volcengine Ark LLM key).
//   - Unconditional HTTP redirect rejection and TLS >= 1.2.
//   - Read-only M1 tool allowlist: annotate_screen ONLY.
//   - Explicit separation of Doubao error codes: 52000042 (audio idle timeout) vs 55000001 (server inference error).
package doubao

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/dsl"
)

const (
	ProviderName           = string(config.ProviderDoubao)
	AnnotateScreenToolName = "annotate_screen"
	DefaultModel           = config.DefaultDoubaoModel
	DefaultVoice           = config.DefaultDoubaoVoice

	InputSampleRateHz     = 16000
	OutputSampleRateHz    = 24000
	MaxAudioChunkPCMBytes = 640 // 20ms @ 16kHz mono PCM16LE
	MaxImageBase64Bytes   = 512 * 1024
	DefaultReadLimitBytes = int64(4 * 1024 * 1024)
	MaxToolArgsBytes      = 32 * 1024
	MaxServerIDBytes      = 128
	MaxToolCallsPerMsg    = 8
	MaxToolCallsPerTurn   = 16
	MinVideoFrameInterval = 500 * time.Millisecond // Official extension.video.frame_rate <= 2 FPS

	defaultDialTimeout      = 15 * time.Second
	defaultHandshakeTimeout = 10 * time.Second
	defaultWriteTimeout     = 10 * time.Second
	defaultCloseWait        = 300 * time.Millisecond
	eventChannelSize        = 128

	// Conservative local USD/1M-token rates for BYOK budget guardrails.
	priceTextInputPer1M   = 0.80
	priceAudioInputPer1M  = 3.00
	priceImageInputPer1M  = 1.20
	priceTextOutputPer1M  = 3.20
	priceAudioOutputPer1M = 12.00
)

const defaultTutorInstructions = "You are Dive Makeup, a read-only real-time visual desktop tutor. " +
	"Explain clearly and concisely, and guide the user solely via read-only screen annotations using the annotate_screen tool. " +
	"Never claim you clicked, typed, scrolled, or modified the user's computer. " +
	"Always cite the exact active observation_id provided in the turn context."

var (
	ErrProviderClosed      = errors.New("doubao: provider is closed")
	ErrNotConnected        = errors.New("doubao: provider is not connected")
	ErrAlreadyUsed         = errors.New("doubao: provider is single-use; create a fresh instance to reconnect")
	ErrInvalidPolicy       = errors.New("doubao: invalid or non-doubao session policy")
	ErrDisallowedEndpoint  = errors.New("doubao: endpoint is not official verified openspeech.bytedance.com/api/v3/realtime")
	ErrRedirectDisallowed  = errors.New("doubao: HTTP redirects are forbidden on official endpoints")
	ErrMissingSecretReader = errors.New("doubao: SecretReader is required")
	ErrInvalidCredentials  = errors.New("doubao: missing or invalid X-Api-Key")
	ErrEpochRevoked        = errors.New("doubao: turn epoch already revoked")
	ErrDisallowedTool      = errors.New("doubao: disallowed tool call rejected")
	ErrInvalidToolArgs     = errors.New("doubao: invalid annotate_screen arguments")
)

// --- Official Doubao-Seed-Realtime-1.0 Outbound JSON V3 Events ---

type sessionCreateEvent struct {
	Type      string               `json:"type"`
	EventID   string               `json:"event_id,omitempty"`
	Session   sessionCreatePayload `json:"session"`
	Extension *sessionExtension    `json:"extension,omitempty"`
}

type sessionCreatePayload struct {
	Model        string            `json:"model"`
	Instructions string            `json:"instructions"`
	Audio        sessionAudioCfg   `json:"audio"`
	Tools        []sessionToolDecl `json:"tools,omitempty"`
}

type sessionAudioCfg struct {
	Input  sessionAudioIn  `json:"input"`
	Output sessionAudioOut `json:"output"`
}

type sessionAudioIn struct {
	Format sessionAudioFormat `json:"format"`
}

type sessionAudioOut struct {
	Format   sessionAudioFormat `json:"format"`
	Voice    string             `json:"voice"`
	Speed    int                `json:"speed"`
	Loudness int                `json:"loudness"`
}

type sessionAudioFormat struct {
	Type string `json:"type"`
	Rate int    `json:"rate"`
}

type sessionToolDecl struct {
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type sessionExtension struct {
	Video *sessionVideoExt `json:"video,omitempty"`
}

type sessionVideoExt struct {
	FrameFormat string `json:"frame_format"`
	FrameRate   int    `json:"frame_rate"`
}

func buildSessionCreatePayload(eventID, model, voice, instructions string) ([]byte, error) {
	m := strings.TrimSpace(model)
	if m == "" || strings.EqualFold(m, "doubao-seed-realtime-1.0") {
		m = DefaultModel
	}
	v := strings.TrimSpace(voice)
	if v == "" {
		v = DefaultVoice
	}
	ins := strings.TrimSpace(instructions)
	if ins == "" {
		ins = defaultTutorInstructions
	}
	ev := sessionCreateEvent{
		Type:    "session.create",
		EventID: eventID,
		Session: sessionCreatePayload{
			Model:        m,
			Instructions: ins,
			Audio: sessionAudioCfg{
				Input: sessionAudioIn{
					Format: sessionAudioFormat{Type: "pcm", Rate: InputSampleRateHz},
				},
				Output: sessionAudioOut{
					Format:   sessionAudioFormat{Type: "pcm_s16le", Rate: OutputSampleRateHz},
					Voice:    v,
					Speed:    0,
					Loudness: 0,
				},
			},
			Tools: []sessionToolDecl{buildAnnotateScreenToolDecl()},
		},
		Extension: &sessionExtension{
			Video: &sessionVideoExt{
				FrameFormat: "JPEG",
				FrameRate:   2,
			},
		},
	}
	return json.Marshal(ev)
}

func buildAnnotateScreenToolDecl() sessionToolDecl {
	return sessionToolDecl{
		Type: "function",
		Name: AnnotateScreenToolName,
		Description: "Draw read-only visual highlights (circle, rect, line, polyline, arc, label, platter, pointer, clear) " +
			"on the user's screen overlay. Must reference the exact observation_id of the active screen frame.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"observation_id": map[string]any{
					"type":        "string",
					"description": "Exact observation_id from the current screen frame context.",
				},
				"tile_id": map[string]any{
					"type":        "string",
					"description": "Display tile_id (required when space is tile_norm_1000).",
				},
				"space": map[string]any{
					"type":        "string",
					"enum":        []string{string(dsl.SpaceFramePx), string(dsl.SpaceTileNorm)},
					"description": "Coordinate space: frame_px or tile_norm_1000.",
				},
				"annotations": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"op":          map[string]any{"type": "string", "enum": []string{"circle", "rect", "line", "polyline", "arc", "label", "platter", "pointer", "clear"}},
							"id":          map[string]any{"type": "string"},
							"points":      map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "number"}, "y": map[string]any{"type": "number"}}, "required": []string{"x", "y"}}},
							"radius":      map[string]any{"type": "number"},
							"start_angle": map[string]any{"type": "number"},
							"end_angle":   map[string]any{"type": "number"},
							"color":       map[string]any{"type": "string"},
							"text":        map[string]any{"type": "string"},
						},
						"required": []string{"op"},
					},
				},
			},
			"required": []string{"observation_id", "space", "annotations"},
		},
	}
}

type audioAppendEvent struct {
	Type    string `json:"type"`
	EventID string `json:"event_id,omitempty"`
	Audio   string `json:"audio"`
}

func buildAudioAppendPayload(eventID string, pcm16 []byte) ([]byte, error) {
	if len(pcm16) == 0 {
		return nil, errors.New("doubao: empty PCM audio chunk")
	}
	return json.Marshal(audioAppendEvent{
		Type:    "input_audio_buffer.append",
		EventID: eventID,
		Audio:   base64.StdEncoding.EncodeToString(pcm16),
	})
}

type simpleEvent struct {
	Type    string `json:"type"`
	EventID string `json:"event_id,omitempty"`
}

func buildSimpleEvent(eventID, typ string) ([]byte, error) {
	return json.Marshal(simpleEvent{Type: typ, EventID: eventID})
}

type imageAppendEvent struct {
	Type    string `json:"type"`
	EventID string `json:"event_id,omitempty"`
	Image   string `json:"image"`
	FrameID string `json:"frame_id,omitempty"`
}

func buildImageAppendPayload(eventID, frameID string, jpegBytes []byte) ([]byte, error) {
	if len(jpegBytes) == 0 {
		return nil, errors.New("doubao: empty JPEG frame")
	}
	if base64.StdEncoding.EncodedLen(len(jpegBytes)) > MaxImageBase64Bytes {
		return nil, fmt.Errorf("doubao: encoded JPEG exceeds %d-byte limit", MaxImageBase64Bytes)
	}
	return json.Marshal(imageAppendEvent{
		Type:    "input_image_buffer.append",
		EventID: eventID,
		Image:   base64.StdEncoding.EncodeToString(jpegBytes),
		FrameID: frameID,
	})
}

type convItemCreateEvent struct {
	Type    string     `json:"type"`
	EventID string     `json:"event_id,omitempty"`
	Items   []convItem `json:"items"`
}

type convItem struct {
	ID      string            `json:"id,omitempty"`
	Type    string            `json:"type,omitempty"`
	CallID  string            `json:"call_id,omitempty"`
	Role    string            `json:"role"`
	Content []convItemContent `json:"content"`
}

type convItemContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func buildUserTextItemPayload(eventID, itemID, text string) ([]byte, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("doubao: empty user text item")
	}
	return json.Marshal(convItemCreateEvent{
		Type:    "conversation.item.create",
		EventID: eventID,
		Items: []convItem{
			{
				ID:   itemID,
				Type: "message",
				Role: "user",
				Content: []convItemContent{
					{Type: "input_text", Text: text},
				},
			},
		},
	})
}

func buildToolOutputsPayload(eventID string, items []convItem) ([]byte, error) {
	if len(items) == 0 {
		return nil, errors.New("doubao: empty tool output items")
	}
	return json.Marshal(convItemCreateEvent{
		Type:    "conversation.item.create",
		EventID: eventID,
		Items:   items,
	})
}

// --- Official Doubao-Seed-Realtime-1.0 Inbound JSON V3 Events ---

type serverEvent struct {
	Type       string            `json:"type"`
	EventID    string            `json:"event_id,omitempty"`
	QuestionID string            `json:"question_id,omitempty"`
	ResponseID string            `json:"response_id,omitempty"`
	ItemID     string            `json:"item_id,omitempty"`
	Delta      string            `json:"delta,omitempty"`
	Text       string            `json:"text,omitempty"`
	Transcript string            `json:"transcript,omitempty"`
	StatusCode string            `json:"status_code,omitempty"`
	Session    *serverSessionObj `json:"session,omitempty"`
	Response   *serverRespObj    `json:"response,omitempty"`
	Items      []serverItemObj   `json:"items,omitempty"`
	Error      *serverErrorObj   `json:"error,omitempty"`
}

type serverSessionObj struct {
	ID string `json:"id,omitempty"`
}

type serverRespObj struct {
	ID     string          `json:"id,omitempty"`
	Status string          `json:"status,omitempty"`
	Usage  *serverUsageObj `json:"usage,omitempty"`
}

type serverUsageObj struct {
	TotalTokens        int64             `json:"total_tokens,omitempty"`
	InputTokens        int64             `json:"input_tokens,omitempty"`
	OutputTokens       int64             `json:"output_tokens,omitempty"`
	InputTokenDetails  *serverTokenSplit `json:"input_token_details,omitempty"`
	OutputTokenDetails *serverTokenSplit `json:"output_token_details,omitempty"`
}

type serverTokenSplit struct {
	TextTokens  int64 `json:"text_tokens,omitempty"`
	AudioTokens int64 `json:"audio_tokens,omitempty"`
	ImageTokens int64 `json:"image_tokens,omitempty"`
}

type serverItemObj struct {
	ID        string `json:"id,omitempty"`
	Type      string `json:"type,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type serverErrorObj struct {
	Type    string `json:"type,omitempty"`
	Code    any    `json:"code,omitempty"` // Can be numeric (52000042) or string.
	Message string `json:"message,omitempty"`
}

func parseServerEvent(raw []byte) (serverEvent, error) {
	if len(raw) == 0 || int64(len(raw)) > DefaultReadLimitBytes {
		return serverEvent{}, errors.New("doubao: empty or oversized server frame")
	}
	var ev serverEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return serverEvent{}, errors.New("doubao: malformed JSON server event")
	}
	if strings.TrimSpace(ev.Type) == "" {
		return serverEvent{}, errors.New("doubao: missing server event type")
	}
	if len(ev.Items) > MaxToolCallsPerMsg {
		ev.Items = ev.Items[:MaxToolCallsPerMsg]
	}
	return ev, nil
}

// mapSafeServerError translates upstream Doubao error codes strictly into allowlisted reason codes
// without ever leaking raw upstream strings or credentials.
// Explicitly distinguishes 52000042 (audio idle timeout) from 55000001 (server inference error).
func mapSafeServerError(e *serverErrorObj) (reasonCode string, safeMsg string) {
	if e == nil {
		return "doubao_server_error", "doubao: upstream server error"
	}
	code := strings.TrimSpace(fmt.Sprintf("%v", e.Code))
	switch code {
	case "52000042":
		return "audio_idle_timeout", "doubao: upstream audio idle timeout (52000042)"
	case "55000001":
		return "server_inference_error", "doubao: upstream server inference error (55000001)"
	case "401", "403", "45000001", "45000002":
		return "auth_failed", "doubao: authentication failed (check Doubao Voice X-Api-Key)"
	case "429", "45000010":
		return "rate_limited", "doubao: upstream rate limit exceeded"
	case "audio_unintelligible":
		return "audio_unintelligible", "doubao: audio input could not be transcribed"
	default:
		return "doubao_server_error", "doubao: upstream server error"
	}
}

func estimateUsageCostUSD(u *serverUsageObj) float64 {
	if u == nil {
		return 0
	}
	var cost float64
	if u.InputTokenDetails != nil {
		cost += float64(maxInt64(u.InputTokenDetails.TextTokens, 0)) * priceTextInputPer1M / 1e6
		cost += float64(maxInt64(u.InputTokenDetails.AudioTokens, 0)) * priceAudioInputPer1M / 1e6
		cost += float64(maxInt64(u.InputTokenDetails.ImageTokens, 0)) * priceImageInputPer1M / 1e6
	} else {
		cost += float64(maxInt64(u.InputTokens, 0)) * priceAudioInputPer1M / 1e6
	}
	if u.OutputTokenDetails != nil {
		cost += float64(maxInt64(u.OutputTokenDetails.TextTokens, 0)) * priceTextOutputPer1M / 1e6
		cost += float64(maxInt64(u.OutputTokenDetails.AudioTokens, 0)) * priceAudioOutputPer1M / 1e6
	} else {
		cost += float64(maxInt64(u.OutputTokens, 0)) * priceAudioOutputPer1M / 1e6
	}
	return cost
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func validBoundedServerID(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > MaxServerIDBytes {
		return "", false
	}
	return s, true
}

type turnAnnotationContext struct {
	SessionID       string
	Epoch           uint64
	TurnID          string
	ObservationID   string
	DisplayRevision uint64
	TargetRevision  uint64
	DefaultTileID   string
}

type annotateToolArgs struct {
	ObservationID string             `json:"observation_id"`
	TileID        string             `json:"tile_id"`
	Space         string             `json:"space"`
	Annotations   []annotateToolItem `json:"annotations"`
}

type annotateToolItem struct {
	Op         string           `json:"op"`
	ID         string           `json:"id,omitempty"`
	Points     []annotateToolPt `json:"points,omitempty"`
	Radius     float64          `json:"radius,omitempty"`
	StartAngle float64          `json:"start_angle,omitempty"`
	EndAngle   float64          `json:"end_angle,omitempty"`
	Color      string           `json:"color,omitempty"`
	Text       string           `json:"text,omitempty"`
}

type annotateToolPt struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

func parseAnnotateScreenToolCall(name, rawArgs string, tctx turnAnnotationContext) (dsl.AnnotationEnvelope, []dsl.AnnotationCommand, error) {
	if strings.TrimSpace(name) != AnnotateScreenToolName {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: %q", ErrDisallowedTool, name)
	}
	if len(rawArgs) == 0 || len(rawArgs) > MaxToolArgsBytes {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: empty or oversized arguments", ErrInvalidToolArgs)
	}
	var args annotateToolArgs
	dec := json.NewDecoder(bytes.NewReader([]byte(rawArgs)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: invalid JSON", ErrInvalidToolArgs)
	}
	obsID := strings.TrimSpace(args.ObservationID)
	if obsID == "" {
		obsID = tctx.ObservationID
	}
	if obsID == "" {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: missing observation_id", ErrInvalidToolArgs)
	}
	space := dsl.CoordSpace(strings.TrimSpace(args.Space))
	if space != dsl.SpaceFramePx && space != dsl.SpaceTileNorm {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: invalid coordinate space", ErrInvalidToolArgs)
	}
	tileID := strings.TrimSpace(args.TileID)
	if tileID == "" {
		tileID = tctx.DefaultTileID
	}
	if len(args.Annotations) == 0 || len(args.Annotations) > 32 {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: invalid annotation count", ErrInvalidToolArgs)
	}
	cmds := make([]dsl.AnnotationCommand, 0, len(args.Annotations))
	for _, it := range args.Annotations {
		op := dsl.AnnotationOp(strings.ToLower(strings.TrimSpace(it.Op)))
		switch op {
		case dsl.AnnotCircle, dsl.AnnotRect, dsl.AnnotLine, dsl.AnnotPolyline,
			dsl.AnnotArc, dsl.AnnotLabel, dsl.AnnotPlatter, dsl.AnnotPointer, dsl.AnnotClear:
		default:
			return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: unsupported annotation op", ErrInvalidToolArgs)
		}
		if math.IsNaN(it.Radius) || math.IsInf(it.Radius, 0) ||
			math.IsNaN(it.StartAngle) || math.IsInf(it.StartAngle, 0) ||
			math.IsNaN(it.EndAngle) || math.IsInf(it.EndAngle, 0) {
			return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: non-finite geometry", ErrInvalidToolArgs)
		}
		pts := make([]domain.Point, 0, len(it.Points))
		for _, pt := range it.Points {
			p := domain.Point{X: pt.X, Y: pt.Y}
			if !p.Valid() {
				return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: non-finite point", ErrInvalidToolArgs)
			}
			pts = append(pts, p)
		}
		cmds = append(cmds, dsl.AnnotationCommand{
			Op:         op,
			ID:         strings.TrimSpace(it.ID),
			Points:     pts,
			Radius:     it.Radius,
			StartAngle: it.StartAngle,
			EndAngle:   it.EndAngle,
			Color:      strings.TrimSpace(it.Color),
			Text:       strings.TrimSpace(it.Text),
		})
	}
	env := dsl.AnnotationEnvelope{
		SessionID:       tctx.SessionID,
		Epoch:           tctx.Epoch,
		TurnID:          tctx.TurnID,
		ObservationID:   obsID,
		DisplayRevision: tctx.DisplayRevision,
		TargetRevision:  tctx.TargetRevision,
		TileID:          tileID,
		Space:           space,
	}
	return env, cmds, nil
}
