// Package gemini implements Dive Makeup's pure-Go, zero-MyGo, read-only cloud real-time Tutor
// provider for Google Gemini 4 Live (BidiGenerateContent WebSocket API).
//
// Protocol & security invariants enforced here (ADR-0002 & Codex M1 Plan P1-05):
//   - Official verified EndpointGeminiLive ONLY (no query-string API key; x-goog-api-key header only).
//   - Unconditional HTTP redirect rejection and TLS >= 1.2 on dedicated production HTTP client.
//   - Manual PTT turn boundaries: automaticActivityDetection.disabled = true with explicit
//     activityStart / activityEnd and activityHandling = START_OF_ACTIVITY_INTERRUPTS.
//   - thinkingLevel = MINIMAL paired with NON_BLOCKING annotate_screen declaration and SILENT
//     toolResponse scheduling so annotations render smoothly without interrupting speech.
//   - Strict 1 FPS outbound video rate limit, ContextWindowCompression, single-flight
//     goAway.timeLeft / 9-minute soft rotation / 1008 idle recovery with secret-grade resumption handle.
package gemini

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/dsl"
)

const (
	// ProviderName matches config.ProviderGemini.
	ProviderName = string(config.ProviderGemini)

	// AnnotateScreenToolName is the sole read-only tool registered with Gemini Live in M1.
	AnnotateScreenToolName = "annotate_screen"

	// Documented Gemini Live audio/video wire parameters.
	InputAudioMIME     = "audio/pcm;rate=16000"
	InputVideoMIME     = "image/jpeg"
	InputSampleRateHz  = 16000
	OutputSampleRateHz = 24000

	// DefaultVoice is a documented Gemini Live prebuilt voice.
	DefaultVoice = "Puck"

	// DefaultThinkingLevel keeps latency minimal and preserves official NON_BLOCKING + SILENT support.
	DefaultThinkingLevel = "MINIMAL"

	// MaxAudioChunkPCMBytes slices uplink mic audio into 100 ms frames at 16 kHz mono PCM16LE.
	MaxAudioChunkPCMBytes = 3200

	// MaxImageBase64Bytes bounds encoded JPEG payloads transmitted over realtimeInput.video.
	MaxImageBase64Bytes = 2 * 1024 * 1024

	// DefaultReadLimitBytes bounds inbound WebSocket text/binary frames against memory DoS.
	DefaultReadLimitBytes = 4 * 1024 * 1024

	// MaxToolArgsBytes bounds raw JSON tool arguments before parsing.
	MaxToolArgsBytes = 32 * 1024

	// MaxServerIDBytes caps server-supplied call_id / response_id tokens retained in memory.
	MaxServerIDBytes = 128

	// MaxResumeHandleBytes bounds opaque session resumption tokens retained in memory.
	MaxResumeHandleBytes = 4096

	// Tool call & cancellation DoS ceilings per message and per logical turn.
	MaxToolCallsPerMessage  = 8
	MaxToolCallsPerTurn     = 16
	MaxCancelIDsPerMessage  = 64
	MaxModelPartsPerMessage = 64

	// Default ContextWindowCompression parameters (sliding window keeps long sessions alive).
	DefaultCompressionTriggerTokens int64 = 32000
	DefaultCompressionTargetTokens  int64 = 16000

	// DefaultMinVideoFrameInterval enforces Gemini Live's official 1 FPS visual stream ceiling.
	DefaultMinVideoFrameInterval = 1 * time.Second

	// DefaultSoftRotationInterval proactively rotates connections before Gemini's 10-minute session cap.
	DefaultSoftRotationInterval = 9 * time.Minute

	// DefaultGoAwaySafetyMargin rotates slightly before goAway.timeLeft expires.
	DefaultGoAwaySafetyMargin = 10 * time.Second

	// DefaultSystemInstructions enforces read-only visual Tutor behavior.
	DefaultSystemInstructions = "You are Dive Makeup, a read-only visual desktop tutor. " +
		"Explain clearly and concisely, and guide the user solely via read-only screen annotations " +
		"using the annotate_screen tool. Never claim you clicked, typed, scrolled, or modified the user's computer. " +
		"Always cite the exact active observation_id provided in the turn context; if you are unsure of coordinates, explain verbally without guessing."

	// DefaultMaxOutputTokens bounds per-response generation exposure for BYOK spending admission (Codex P0-03).
	DefaultMaxOutputTokens = 2048

	// Conservative local USD/1M-token rates aligned with published Gemini 4 Live API pricing
	// (text $0.75/$4.50, image/video $1.00, audio $3.00/$12.00, thinking $4.50) (Codex P2-01).
	priceTextInputPer1M      = 0.75
	priceAudioInputPer1M     = 3.00
	priceImageInputPer1M     = 1.00
	priceTextOutputPer1M     = 4.50
	priceAudioOutputPer1M    = 12.00
	priceThinkingOutputPer1M = 4.50
	priceFallbackInputPer1M  = 3.00
	priceFallbackOutputPer1M = 12.00
)

var (
	// ErrInvalidPolicy reports a SessionPolicy incompatible with the Gemini Live provider.
	ErrInvalidPolicy = errors.New("gemini: invalid or non-gemini SessionPolicy")

	// ErrInvalidCredentials reports missing or malformed Gemini API key credentials.
	ErrInvalidCredentials = errors.New("gemini: missing or invalid API key")

	// ErrRedirectDisallowed reports a server-initiated HTTP redirect blocked during WebSocket upgrade.
	ErrRedirectDisallowed = errors.New("gemini: HTTP redirects are disallowed on official endpoints")

	// ErrDisallowedTool reports a model tool invocation outside the read-only M1 allowlist.
	ErrDisallowedTool = errors.New("gemini: disallowed tool call rejected")

	// ErrInvalidToolArgs reports malformed, oversized, missing-coord, duplicate-key, or ungrounded tool args.
	ErrInvalidToolArgs = errors.New("gemini: invalid annotate_screen arguments")
)

// normalizeGeminiModelName validates and normalizes a Gemini Live model name into "models/<name>".
func normalizeGeminiModelName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: model name is empty", ErrInvalidPolicy)
	}
	modelID := strings.TrimPrefix(trimmed, "models/")
	if modelID == "" || len(modelID) > 128 {
		return "", fmt.Errorf("%w: invalid model identifier length", ErrInvalidPolicy)
	}
	if strings.Contains(modelID, "..") || strings.ContainsRune(modelID, '/') {
		return "", fmt.Errorf("%w: model identifier contains forbidden path characters", ErrInvalidPolicy)
	}
	for i := 0; i < len(modelID); i++ {
		ch := modelID[i]
		ok := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.'
		if !ok {
			return "", fmt.Errorf("%w: model identifier contains disallowed character", ErrInvalidPolicy)
		}
	}
	return "models/" + modelID, nil
}

// buildOfficialDialURL recomputes and verifies the exact official Gemini Live BidiGenerateContent
// endpoint URL from frozen SessionPolicy (no query-string API key!).
func buildOfficialDialURL(policy config.SessionPolicy) (dialURL string, normalizedModel string, err error) {
	if policy.Provider() != config.ProviderGemini {
		return "", "", fmt.Errorf("%w: provider=%q", ErrInvalidPolicy, policy.Provider())
	}
	if strings.TrimSpace(policy.SessionID()) == "" || policy.Epoch() == 0 {
		return "", "", fmt.Errorf("%w: missing session_id or epoch", ErrInvalidPolicy)
	}
	normalizedModel, err = normalizeGeminiModelName(policy.Model())
	if err != nil {
		return "", "", err
	}
	expectedEndpoint, err := config.ResolveVerifiedEndpoint(config.ProviderConfig{
		Active:      config.ProviderGemini,
		GeminiModel: policy.Model(),
	})
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrInvalidPolicy, err)
	}
	if policy.Endpoint() != expectedEndpoint || expectedEndpoint != config.EndpointGeminiLive {
		return "", "", fmt.Errorf("%w: policy endpoint disagrees with official Gemini Live endpoint", ErrInvalidPolicy)
	}
	if err := config.VerifyOfficialWSSEndpoint(expectedEndpoint); err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrInvalidPolicy, err)
	}
	return expectedEndpoint, normalizedModel, nil
}

// buildAuthHeaders validates and trims apiKey in mutable []byte before constructing the
// x-goog-api-key header (keeping credentials strictly out of WebSocket URLs and logs).
func buildAuthHeaders(apiKey []byte) (http.Header, error) {
	trimmed := bytes.TrimSpace(apiKey)
	if len(trimmed) == 0 {
		return nil, ErrInvalidCredentials
	}
	for _, b := range trimmed {
		if b < 0x21 || b >= 0x7f {
			return nil, ErrInvalidCredentials
		}
	}
	h := make(http.Header, 1)
	h.Set("x-goog-api-key", string(trimmed))
	return h, nil
}

func effectiveBaseInstructions(custom string) string {
	if s := strings.TrimSpace(custom); s != "" {
		return s
	}
	return DefaultSystemInstructions
}

// --- Outbound BidiGenerateContent client frames ---

type setupEnvelope struct {
	Setup setupPayload `json:"setup"`
}

type setupPayload struct {
	Model                    string                    `json:"model"`
	GenerationConfig         setupGenerationConfig     `json:"generationConfig"`
	SystemInstruction        setupSystemInstruction    `json:"systemInstruction"`
	Tools                    []setupToolContainer      `json:"tools"`
	RealtimeInputConfig      setupRealtimeInputConfig  `json:"realtimeInputConfig"`
	InputAudioTranscription  map[string]any            `json:"inputAudioTranscription"`
	OutputAudioTranscription map[string]any            `json:"outputAudioTranscription"`
	ContextWindowCompression *setupContextCompression  `json:"contextWindowCompression,omitempty"`
	SessionResumption        setupSessionResumptionCfg `json:"sessionResumption"`
}

type setupGenerationConfig struct {
	ResponseModalities []string            `json:"responseModalities"`
	MaxOutputTokens    int                 `json:"maxOutputTokens,omitempty"`
	ThinkingConfig     setupThinkingConfig `json:"thinkingConfig"`
	SpeechConfig       *setupSpeechConfig  `json:"speechConfig,omitempty"`
}

type setupThinkingConfig struct {
	ThinkingLevel string `json:"thinkingLevel"`
}

type setupSpeechConfig struct {
	VoiceConfig setupVoiceConfig `json:"voiceConfig"`
}

type setupVoiceConfig struct {
	PrebuiltVoiceConfig setupPrebuiltVoice `json:"prebuiltVoiceConfig"`
}

type setupPrebuiltVoice struct {
	VoiceName string `json:"voiceName"`
}

type setupSystemInstruction struct {
	Parts []wireTextPart `json:"parts"`
}

type wireTextPart struct {
	Text string `json:"text"`
}

type setupToolContainer struct {
	FunctionDeclarations []setupFunctionDecl `json:"functionDeclarations"`
}

type setupFunctionDecl struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Behavior    string         `json:"behavior"`
	Parameters  map[string]any `json:"parameters"`
}

type setupRealtimeInputConfig struct {
	AutomaticActivityDetection setupAutoActivityDetection `json:"automaticActivityDetection"`
	ActivityHandling           string                     `json:"activityHandling"`
}

type setupAutoActivityDetection struct {
	Disabled bool `json:"disabled"`
}

type setupContextCompression struct {
	TriggerTokens int64              `json:"triggerTokens,string,omitempty"`
	SlidingWindow setupSlidingWindow `json:"slidingWindow"`
}

type setupSlidingWindow struct {
	TargetTokens int64 `json:"targetTokens,string,omitempty"`
}

type setupSessionResumptionCfg struct {
	Handle string `json:"handle,omitempty"`
}

func buildSetupPayload(model, voice, instructions, resumeHandle string, maxOutputTokens int, triggerTokens, targetTokens int64) ([]byte, error) {
	if strings.TrimSpace(voice) == "" {
		voice = DefaultVoice
	}
	if maxOutputTokens <= 0 {
		maxOutputTokens = DefaultMaxOutputTokens
	}
	if triggerTokens <= 0 {
		triggerTokens = DefaultCompressionTriggerTokens
	}
	if targetTokens <= 0 || targetTokens >= triggerTokens {
		targetTokens = triggerTokens / 2
	}
	setup := setupPayload{
		Model: model,
		GenerationConfig: setupGenerationConfig{
			ResponseModalities: []string{"AUDIO"},
			MaxOutputTokens:    maxOutputTokens,
			ThinkingConfig: setupThinkingConfig{
				ThinkingLevel: DefaultThinkingLevel,
			},
			SpeechConfig: &setupSpeechConfig{
				VoiceConfig: setupVoiceConfig{
					PrebuiltVoiceConfig: setupPrebuiltVoice{
						VoiceName: strings.TrimSpace(voice),
					},
				},
			},
		},
		SystemInstruction: setupSystemInstruction{
			Parts: []wireTextPart{{Text: effectiveBaseInstructions(instructions)}},
		},
		Tools: []setupToolContainer{
			{
				FunctionDeclarations: []setupFunctionDecl{buildAnnotateScreenFunctionDecl()},
			},
		},
		RealtimeInputConfig: setupRealtimeInputConfig{
			AutomaticActivityDetection: setupAutoActivityDetection{Disabled: true},
			ActivityHandling:           "START_OF_ACTIVITY_INTERRUPTS",
		},
		InputAudioTranscription:  map[string]any{},
		OutputAudioTranscription: map[string]any{},
		ContextWindowCompression: &setupContextCompression{
			TriggerTokens: triggerTokens,
			SlidingWindow: setupSlidingWindow{
				TargetTokens: targetTokens,
			},
		},
		SessionResumption: setupSessionResumptionCfg{
			Handle: resumeHandle,
		},
	}
	return json.Marshal(setupEnvelope{Setup: setup})
}

func buildAnnotateScreenFunctionDecl() setupFunctionDecl {
	return setupFunctionDecl{
		Name: AnnotateScreenToolName,
		Description: "Draw read-only visual highlights (circle, rect, line, polyline, arc, label, platter, pointer, clear) " +
			"on the user's screen overlay. Must reference the exact observation_id of the active screen frame.",
		Behavior: "NON_BLOCKING",
		Parameters: map[string]any{
			"type": "OBJECT",
			"properties": map[string]any{
				"observation_id": map[string]any{
					"type":        "STRING",
					"description": "Exact observation_id from the current screen frame context.",
				},
				"tile_id": map[string]any{
					"type":        "STRING",
					"description": "Display tile_id (required when space is tile_norm_1000).",
				},
				"space": map[string]any{
					"type":        "STRING",
					"enum":        []string{string(dsl.SpaceFramePx), string(dsl.SpaceTileNorm)},
					"description": "Coordinate space: frame_px or tile_norm_1000.",
				},
				"annotations": map[string]any{
					"type": "ARRAY",
					"items": map[string]any{
						"type": "OBJECT",
						"properties": map[string]any{
							"op":          map[string]any{"type": "STRING", "enum": []string{"circle", "rect", "line", "polyline", "arc", "label", "platter", "pointer", "clear"}},
							"id":          map[string]any{"type": "STRING"},
							"points":      map[string]any{"type": "ARRAY", "items": map[string]any{"type": "OBJECT", "properties": map[string]any{"x": map[string]any{"type": "NUMBER"}, "y": map[string]any{"type": "NUMBER"}}, "required": []string{"x", "y"}}},
							"radius":      map[string]any{"type": "NUMBER"},
							"start_angle": map[string]any{"type": "NUMBER"},
							"end_angle":   map[string]any{"type": "NUMBER"},
							"color":       map[string]any{"type": "STRING"},
							"text":        map[string]any{"type": "STRING"},
						},
						"required": []string{"op"},
					},
				},
			},
			"required": []string{"observation_id", "space", "annotations"},
		},
	}
}

type realtimeInputEnvelope struct {
	RealtimeInput realtimeInputPayload `json:"realtimeInput"`
}

type realtimeInputPayload struct {
	Audio         *wireBlob `json:"audio,omitempty"`
	Video         *wireBlob `json:"video,omitempty"`
	Text          string    `json:"text,omitempty"`
	ActivityStart *struct{} `json:"activityStart,omitempty"`
	ActivityEnd   *struct{} `json:"activityEnd,omitempty"`
}

type wireBlob struct {
	MIMEType string `json:"mimeType"`
	Data     string `json:"data"`
}

func buildActivityStartPayload() ([]byte, error) {
	return json.Marshal(realtimeInputEnvelope{
		RealtimeInput: realtimeInputPayload{
			ActivityStart: &struct{}{},
		},
	})
}

func buildActivityEndPayload() ([]byte, error) {
	return json.Marshal(realtimeInputEnvelope{
		RealtimeInput: realtimeInputPayload{
			ActivityEnd: &struct{}{},
		},
	})
}

func buildAudioChunkPayload(pcm16 []byte) ([]byte, error) {
	if len(pcm16) == 0 {
		return nil, errors.New("gemini: empty audio PCM chunk")
	}
	return json.Marshal(realtimeInputEnvelope{
		RealtimeInput: realtimeInputPayload{
			Audio: &wireBlob{
				MIMEType: InputAudioMIME,
				Data:     base64.StdEncoding.EncodeToString(pcm16),
			},
		},
	})
}

func buildVideoFramePayload(jpeg []byte) ([]byte, error) {
	if len(jpeg) == 0 {
		return nil, errors.New("gemini: empty JPEG frame")
	}
	if base64.StdEncoding.EncodedLen(len(jpeg)) > MaxImageBase64Bytes {
		return nil, fmt.Errorf("gemini: encoded JPEG exceeds %d-byte limit", MaxImageBase64Bytes)
	}
	return json.Marshal(realtimeInputEnvelope{
		RealtimeInput: realtimeInputPayload{
			Video: &wireBlob{
				MIMEType: InputVideoMIME,
				Data:     base64.StdEncoding.EncodeToString(jpeg),
			},
		},
	})
}

func buildTextInputPayload(text string) ([]byte, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("gemini: empty text input")
	}
	return json.Marshal(realtimeInputEnvelope{
		RealtimeInput: realtimeInputPayload{
			Text: text,
		},
	})
}

type toolResponseEnvelope struct {
	ToolResponse toolResponsePayload `json:"toolResponse"`
}

type toolResponsePayload struct {
	FunctionResponses []wireFunctionResponse `json:"functionResponses"`
}

type wireFunctionResponse struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Scheduling string         `json:"scheduling"`
	Response   map[string]any `json:"response"`
}

// buildToolResponsePayload returns a SILENT non-blocking tool acknowledgement.
// Reports "validated_and_queued" honestly because TutorEngine projects and verifies overlays asynchronously.
func buildToolResponsePayload(callID, name string, ok bool, count int, errCode string) ([]byte, error) {
	resp := map[string]any{
		"ok":     ok,
		"status": "validated_and_queued",
		"count":  count,
	}
	if !ok {
		resp = map[string]any{
			"ok":     false,
			"status": "rejected",
			"error":  errCode,
		}
	}
	return json.Marshal(toolResponseEnvelope{
		ToolResponse: toolResponsePayload{
			FunctionResponses: []wireFunctionResponse{
				{
					ID:         callID,
					Name:       name,
					Scheduling: "SILENT",
					Response:   resp,
				},
			},
		},
	})
}

// --- Inbound BidiGenerateContentServerMessage decoding ---

type serverMessage struct {
	SetupComplete           json.RawMessage                `json:"setupComplete,omitempty"`
	ServerContent           *serverContentPayload          `json:"serverContent,omitempty"`
	ToolCall                *serverToolCallPayload         `json:"toolCall,omitempty"`
	ToolCallCancellation    *serverToolCallCancellation    `json:"toolCallCancellation,omitempty"`
	UsageMetadata           *serverUsageMetadata           `json:"usageMetadata,omitempty"`
	SessionResumptionUpdate *serverSessionResumptionUpdate `json:"sessionResumptionUpdate,omitempty"`
	GoAway                  *serverGoAwayPayload           `json:"goAway,omitempty"`
}

type serverContentPayload struct {
	ModelTurn           *serverModelTurn     `json:"modelTurn,omitempty"`
	InputTranscription  *serverTranscription `json:"inputTranscription,omitempty"`
	OutputTranscription *serverTranscription `json:"outputTranscription,omitempty"`
	TurnComplete        bool                 `json:"turnComplete,omitempty"`
	GenerationComplete  bool                 `json:"generationComplete,omitempty"`
	Interrupted         bool                 `json:"interrupted,omitempty"`
	InteractionStatus   string               `json:"interactionStatus,omitempty"`
}

var errBoundedCollectionExceeded = errors.New("gemini: inbound JSON collection exceeds safety ceiling")

type boundedPartSlice []serverPart

func (s *boundedPartSlice) UnmarshalJSON(raw []byte) error {
	return decodeBoundedArray(raw, MaxModelPartsPerMessage, func(dec *json.Decoder) error {
		var p serverPart
		if err := dec.Decode(&p); err != nil {
			return err
		}
		*s = append(*s, p)
		return nil
	})
}

type boundedFunctionCallSlice []serverFunctionCall

func (s *boundedFunctionCallSlice) UnmarshalJSON(raw []byte) error {
	return decodeBoundedArray(raw, MaxToolCallsPerMessage, func(dec *json.Decoder) error {
		var fc serverFunctionCall
		if err := dec.Decode(&fc); err != nil {
			return err
		}
		*s = append(*s, fc)
		return nil
	})
}

type boundedCancelIDSlice []string

func (s *boundedCancelIDSlice) UnmarshalJSON(raw []byte) error {
	return decodeBoundedArray(raw, MaxCancelIDsPerMessage, func(dec *json.Decoder) error {
		var id string
		if err := dec.Decode(&id); err != nil {
			return err
		}
		*s = append(*s, id)
		return nil
	})
}

// decodeBoundedArray enforces maximum JSON array length DURING streaming decode so a hostile
// 4 MiB frame filled with empty elements cannot allocate huge typed Go slices (Codex P2-07).
func decodeBoundedArray(raw []byte, maxItems int, decodeElem func(*json.Decoder) error) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return errors.New("gemini: expected JSON array")
	}
	count := 0
	for dec.More() {
		count++
		if count > maxItems {
			return errBoundedCollectionExceeded
		}
		if err := decodeElem(dec); err != nil {
			return err
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := endTok.(json.Delim); !ok || d != ']' {
		return errors.New("gemini: expected closing array delimiter")
	}
	return nil
}

type serverModelTurn struct {
	Parts boundedPartSlice `json:"parts,omitempty"`
}

type serverPart struct {
	Text       string    `json:"text,omitempty"`
	Thought    bool      `json:"thought,omitempty"`
	InlineData *wireBlob `json:"inlineData,omitempty"`
}

type serverTranscription struct {
	Text string `json:"text,omitempty"`
}

type serverToolCallPayload struct {
	FunctionCalls boundedFunctionCallSlice `json:"functionCalls,omitempty"`
}

type serverFunctionCall struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

type serverToolCallCancellation struct {
	IDs boundedCancelIDSlice `json:"ids,omitempty"`
}

type serverUsageMetadata struct {
	PromptTokenCount      int64                  `json:"promptTokenCount"`
	ResponseTokenCount    int64                  `json:"responseTokenCount"`
	ThoughtsTokenCount    int64                  `json:"thoughtsTokenCount"`
	TotalTokenCount       int64                  `json:"totalTokenCount"`
	PromptTokensDetails   []serverModalityTokens `json:"promptTokensDetails,omitempty"`
	ResponseTokensDetails []serverModalityTokens `json:"responseTokensDetails,omitempty"`
}

type serverModalityTokens struct {
	Modality   string `json:"modality"`
	TokenCount int64  `json:"tokenCount"`
}

type serverSessionResumptionUpdate struct {
	NewHandle                      string `json:"newHandle,omitempty"`
	Resumable                      bool   `json:"resumable,omitempty"`
	LastConsumedClientMessageIndex string `json:"lastConsumedClientMessageIndex,omitempty"`
}

type serverGoAwayPayload struct {
	TimeLeft string `json:"timeLeft,omitempty"`
}

// parseProtobufDuration strictly parses a Protobuf JSON Duration string (e.g. "50s", "12.5s", "0.25s").
func parseProtobufDuration(raw string) (time.Duration, bool) {
	s := strings.TrimSpace(raw)
	if len(s) < 2 || len(s) > 32 || !strings.HasSuffix(s, "s") {
		return 0, false
	}
	num := strings.TrimSuffix(s, "s")
	if strings.HasPrefix(num, "-") || strings.HasPrefix(num, "+") {
		return 0, false
	}
	secs, err := strconv.ParseFloat(num, 64)
	if err != nil || math.IsNaN(secs) || math.IsInf(secs, 0) || secs < 0 || secs > 86400 {
		return 0, false
	}
	return time.Duration(secs * float64(time.Second)), true
}

// estimateUsageCostUSD computes a conservative non-zero USD estimate from Gemini Live usageMetadata.
func estimateUsageCostUSD(u *serverUsageMetadata) (inTokens, outTokens int64, costUSD float64) {
	if u == nil {
		return 0, 0, 0
	}
	inTokens = max(u.PromptTokenCount, 0)
	outTokens = max(u.ResponseTokenCount, 0)
	thoughts := max(u.ThoughtsTokenCount, 0)
	if thoughts > 0 {
		outTokens += thoughts
	}
	if inTokens == 0 && outTokens == 0 {
		return 0, 0, 0
	}

	var inCost float64
	var accountedIn int64
	for _, d := range u.PromptTokensDetails {
		if d.TokenCount <= 0 {
			continue
		}
		accountedIn += d.TokenCount
		switch strings.ToUpper(strings.TrimSpace(d.Modality)) {
		case "TEXT":
			inCost += float64(d.TokenCount) * priceTextInputPer1M / 1e6
		case "AUDIO":
			inCost += float64(d.TokenCount) * priceAudioInputPer1M / 1e6
		case "IMAGE", "VIDEO":
			inCost += float64(d.TokenCount) * priceImageInputPer1M / 1e6
		default:
			inCost += float64(d.TokenCount) * priceFallbackInputPer1M / 1e6
		}
	}
	if rem := inTokens - accountedIn; rem > 0 {
		inCost += float64(rem) * priceFallbackInputPer1M / 1e6
	}

	var outCost float64
	var accountedOut int64
	for _, d := range u.ResponseTokensDetails {
		if d.TokenCount <= 0 {
			continue
		}
		accountedOut += d.TokenCount
		switch strings.ToUpper(strings.TrimSpace(d.Modality)) {
		case "TEXT":
			outCost += float64(d.TokenCount) * priceTextOutputPer1M / 1e6
		case "AUDIO":
			outCost += float64(d.TokenCount) * priceAudioOutputPer1M / 1e6
		default:
			outCost += float64(d.TokenCount) * priceFallbackOutputPer1M / 1e6
		}
	}
	if thoughts > 0 {
		outCost += float64(thoughts) * priceThinkingOutputPer1M / 1e6
		accountedOut += thoughts
	}
	if rem := outTokens - accountedOut; rem > 0 {
		outCost += float64(rem) * priceFallbackOutputPer1M / 1e6
	}

	total := inCost + outCost
	if total <= 0 {
		total = float64(inTokens)*priceFallbackInputPer1M/1e6 + float64(outTokens)*priceFallbackOutputPer1M/1e6
	}
	return inTokens, outTokens, total
}

// --- Strict annotate_screen JSON tool-call parsing & validation ---

type turnAnnotationContext struct {
	SessionID       string
	Epoch           uint64
	TurnID          string
	ObservationID   string
	DisplayRevision uint64
	TargetRevision  uint64
	DefaultTileID   string
}

type wireAnnotateArgs struct {
	ObservationID string               `json:"observation_id"`
	TileID        string               `json:"tile_id"`
	Space         string               `json:"space"`
	Annotations   []wireAnnotationItem `json:"annotations"`
}

type wirePoint struct {
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
}

type wireAnnotationItem struct {
	Op         string      `json:"op"`
	ID         string      `json:"id,omitempty"`
	Points     []wirePoint `json:"points,omitempty"`
	Radius     float64     `json:"radius,omitempty"`
	StartAngle float64     `json:"start_angle,omitempty"`
	EndAngle   float64     `json:"end_angle,omitempty"`
	Color      string      `json:"color,omitempty"`
	Text       string      `json:"text,omitempty"`
}

func validBoundedServerID(raw string) (string, bool) {
	if len(raw) == 0 || len(raw) > MaxServerIDBytes {
		return "", false
	}
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b < 0x21 || b >= 0x7f {
			return "", false
		}
	}
	return raw, true
}

func validBoundedResumeHandle(raw string) (string, bool) {
	if len(raw) == 0 || len(raw) > MaxResumeHandleBytes {
		return "", false
	}
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b < 0x21 || b >= 0x7f {
			return "", false
		}
	}
	return raw, true
}

func parseAnnotateScreenToolCall(name string, rawArgs json.RawMessage, tctx turnAnnotationContext) (dsl.AnnotationEnvelope, []dsl.AnnotationCommand, error) {
	if strings.TrimSpace(name) != AnnotateScreenToolName {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: tool %q", ErrDisallowedTool, name)
	}
	// Check raw byte ceiling BEFORE trimming to block whitespace-padding DoS.
	if len(rawArgs) == 0 || len(rawArgs) > MaxToolArgsBytes {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: arguments length out of bounds", ErrInvalidToolArgs)
	}
	trimmed := bytes.TrimSpace(rawArgs)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: arguments must be a JSON object", ErrInvalidToolArgs)
	}
	if err := rejectDuplicateJSONKeys(trimmed); err != nil {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: %v", ErrInvalidToolArgs, err)
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var parsed wireAnnotateArgs
	if err := dec.Decode(&parsed); err != nil {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: malformed JSON payload", ErrInvalidToolArgs)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: trailing JSON data", ErrInvalidToolArgs)
	}

	// Enforce raw identifier byte ceilings BEFORE trimming.
	if len(parsed.ObservationID) > dsl.MaxEnvelopeFieldBytes || len(parsed.TileID) > dsl.MaxEnvelopeFieldBytes || len(parsed.Space) > dsl.MaxCoordSpaceBytes {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: envelope identifier exceeds raw byte limit", ErrInvalidToolArgs)
	}
	if len(parsed.Annotations) == 0 || len(parsed.Annotations) > dsl.MaxBatchAnnotations {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: annotations count out of range", ErrInvalidToolArgs)
	}
	if tctx.ObservationID == "" {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: active turn has no attached screen observation", ErrInvalidToolArgs)
	}
	obsID := strings.TrimSpace(parsed.ObservationID)
	if obsID == "" || obsID != tctx.ObservationID {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: observation_id does not match active turn observation", ErrInvalidToolArgs)
	}

	tileID := strings.TrimSpace(parsed.TileID)
	space := dsl.CoordSpace(strings.TrimSpace(parsed.Space))
	if space == dsl.SpaceTileNorm && tileID == "" {
		tileID = tctx.DefaultTileID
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

	cmds := make([]dsl.AnnotationCommand, len(parsed.Annotations))
	for i, w := range parsed.Annotations {
		pts := make([]domain.Point, len(w.Points))
		for j, p := range w.Points {
			if p.X == nil || p.Y == nil {
				return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: point missing x or y coordinate", ErrInvalidToolArgs)
			}
			pts[j] = domain.Point{X: *p.X, Y: *p.Y}
		}
		cmds[i] = dsl.AnnotationCommand{
			Op:         dsl.AnnotationOp(w.Op),
			ID:         w.ID,
			Points:     pts,
			Radius:     w.Radius,
			StartAngle: w.StartAngle,
			EndAngle:   w.EndAngle,
			Color:      w.Color,
			Text:       w.Text,
		}
	}

	validated, err := dsl.ValidateAnnotationBatch(env, cmds)
	if err != nil {
		return dsl.AnnotationEnvelope{}, nil, fmt.Errorf("%w: %v", ErrInvalidToolArgs, err)
	}
	return env, validated, nil
}

// rejectDuplicateJSONKeys recursively checks a JSON value for duplicate object keys at any depth.
func rejectDuplicateJSONKeys(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := checkJSONValueNoDupKeys(dec, 0); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected trailing JSON token")
	}
	return nil
}

func checkJSONValueNoDupKeys(dec *json.Decoder, depth int) error {
	if depth > 32 {
		return errors.New("JSON nesting depth exceeded")
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := make(map[string]struct{}, 8)
		for dec.More() {
			kTok, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := kTok.(string)
			if !ok {
				return errors.New("expected JSON object key")
			}
			// Reject case-folded duplicates (e.g. "x" and "X") because encoding/json matches
			// struct fields case-insensitively (Codex P2-07).
			folded := strings.ToLower(key)
			if _, dup := seen[folded]; dup {
				return errors.New("duplicate or case-ambiguous JSON object key")
			}
			seen[folded] = struct{}{}
			if err := checkJSONValueNoDupKeys(dec, depth+1); err != nil {
				return err
			}
		}
		endTok, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := endTok.(json.Delim); !ok || d != '}' {
			return errors.New("expected closing brace")
		}
	case '[':
		for dec.More() {
			if err := checkJSONValueNoDupKeys(dec, depth+1); err != nil {
				return err
			}
		}
		endTok, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := endTok.(json.Delim); !ok || d != ']' {
			return errors.New("expected closing bracket")
		}
	}
	return nil
}
