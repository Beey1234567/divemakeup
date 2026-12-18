// Package config implements Dive Makeup's pure-Go, zero-MyGo configuration schema,
// atomic persistence with corruption recovery, secret-reference hygiene, and immutable
// SessionPolicy snapshots that freeze security-sensitive session parameters.
package config

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	// CurrentSchemaVersion is the active persisted config.json schema version.
	CurrentSchemaVersion = 1

	// DefaultServiceID is the stable OS credential store service name shared across
	// development and packaged builds (never relies on variable App.Name / dev suffixes).
	DefaultServiceID = "com.webcasa.divemakeup"

	// DefaultMaxJPEGBytes caps outbound JPEG payloads to stay comfortably within Qwen3.8
	// image.append Base64 limits (256 KiB Base64 ~= 192 KiB raw JPEG).
	DefaultMaxJPEGBytes = 192 * 1024
	MinJPEGBytes        = 24 * 1024
	MaxJPEGBytesCeiling = 2 * 1024 * 1024

	maxExtraKeywords     = 64
	maxExtraKeywordLen   = 64
	maxAuthorizedDispIDs = 32
	maxDisplayIDLen      = 128
	maxWorkspaceIDLen    = 128
	maxModelNameLen      = 128
	maxCustomURLLen      = 512
	defaultTogglePTTSecs = 45
)

var (
	// ErrInvalidConfig reports a configuration validation failure.
	ErrInvalidConfig = errors.New("config: invalid configuration")

	// ErrUnsupportedSchemaVersion reports a config file written by a newer/unknown schema version.
	ErrUnsupportedSchemaVersion = errors.New("config: unsupported schema version")

	// ErrDisallowedEndpoint reports an unverified or non-wss/non-https provider endpoint.
	ErrDisallowedEndpoint = errors.New("config: only official verified wss:// or allowed https:// endpoints are permitted")

	// ErrInlineSecretForbidden reports an attempt to persist raw secrets inside config.json.
	ErrInlineSecretForbidden = errors.New("config: inline secrets are forbidden in config.json; use OS secret store")

	// ErrInvalidSecretKey reports an unallowlisted or malformed secret store key.
	ErrInvalidSecretKey = errors.New("config: secret key is not in allowlist")

	// ErrSecretNotFound reports that no secret is stored under the requested key.
	ErrSecretNotFound = errors.New("config: secret not found")

	// ErrSecretTooLarge reports a secret exceeding the cross-platform 2560-byte OS limit.
	ErrSecretTooLarge = errors.New("config: secret exceeds cross-platform byte limit")

	// ErrSecretStoreUnsupported reports that no OS credential store is available on this host.
	ErrSecretStoreUnsupported = errors.New("config: OS credential store unsupported on this host")
)

// ProviderID identifies an approved M1 real-time Tutor backend.
type ProviderID string

const (
	ProviderMock   ProviderID = "mock"
	ProviderQwen   ProviderID = "qwen"
	ProviderGemini ProviderID = "gemini"
	ProviderOpenAI ProviderID = "openai"
	ProviderDoubao ProviderID = "doubao"
	ProviderCustom ProviderID = "custom"
)

// CustomProtocol selects the HTTP wire protocol for user-defined multimodal models.
type CustomProtocol string

const (
	CustomProtocolOpenAI          CustomProtocol = "openai_compat"
	CustomProtocolOpenAIResponses CustomProtocol = "openai_responses"
	CustomProtocolAnthropic       CustomProtocol = "anthropic_compat"
)

// DecisionStrategy selects how Dive Makeup coordinates L0 local rules with L1 fast decision models.
type DecisionStrategy string

const (
	DecisionStrategyLocalOnly  DecisionStrategy = "local_only"
	DecisionStrategyLocalFirst DecisionStrategy = "local_first"
	DecisionStrategyHybrid     DecisionStrategy = "hybrid"
)

// DecisionBackend selects the L1 fast semantic decision provider.
type DecisionBackend string

const (
	DecisionBackendLocal      DecisionBackend = "local"
	DecisionBackendGemini     DecisionBackend = "gemini"
	DecisionBackendClef       DecisionBackend = "clef"
	DecisionBackendStructured DecisionBackend = "structured"
	DecisionBackendOpenAI     DecisionBackend = "openai_decisions"
	DecisionBackendJev        DecisionBackend = "jev"
)

// VerifyMode selects post-action & high-risk verification depth (v0.3.0).
type VerifyMode string

const (
	VerifyModeOSOnly         VerifyMode = "os_only"
	VerifyModeOSThenVLM      VerifyMode = "os_then_vlm"
	VerifyModeDualBrainBlind VerifyMode = "dual_brain_blind"
)

// GroundingMode selects how semantic targets (@"target") resolve to screen coordinates.
type GroundingMode string

const (
	GroundingModeVLMOnly   GroundingMode = "vlm_only"
	GroundingModeAXThenVLM GroundingMode = "ax_then_vlm"
	GroundingModeAXOnly    GroundingMode = "ax_only"
)

// AXGroundingSupported enables ax_only grounding validation now that Phase 2 (v0.3.1) native
// read-only AX/UIA observation is present (ADR-0005).
const AXGroundingSupported = true

// SpeechSTTProvider identifies the standalone speech-to-text backend for non-Realtime providers.
type SpeechSTTProvider string

const (
	SpeechSTTNone         SpeechSTTProvider = "none"
	SpeechSTTOpenAICompat SpeechSTTProvider = "openai_compat"
	SpeechSTTLocalWhisper SpeechSTTProvider = "local_whisper"
)

// SpeechTTSProvider identifies the standalone text-to-speech backend for non-Realtime providers.
type SpeechTTSProvider string

const (
	SpeechTTSNone         SpeechTTSProvider = "none"
	SpeechTTSOpenAICompat SpeechTTSProvider = "openai_compat"
	SpeechTTSLocalHTTP    SpeechTTSProvider = "local_http"
)

// CLIBridgeKind selects an optional vendor-official read-only CLI subscription bridge
// executed EXCLUSIVELY inside cmd/dive-runtime (ADR-0006).
type CLIBridgeKind string

const (
	CLIBridgeNone   CLIBridgeKind = ""
	CLIBridgeCodex  CLIBridgeKind = "codex"
	CLIBridgeClaude CLIBridgeKind = "claude"
)

// ProfileID selects a 1-click multi-tier model preset bundle.
type ProfileID string

const (
	ProfileCustom        ProfileID = "custom"
	ProfileFreeCloud     ProfileID = "free_cloud"
	ProfileLocalPrivacy  ProfileID = "local_privacy"
	ProfileHybridValue   ProfileID = "hybrid_value"
	ProfileCloudFlagship ProfileID = "cloud_flagship"
	ProfileOfflineTutor  ProfileID = "offline_tutor"
)

// QwenRegion selects an official verified Alibaba Cloud DashScope realtime endpoint.
type QwenRegion string

const (
	QwenRegionCN   QwenRegion = "cn"
	QwenRegionIntl QwenRegion = "intl"
	QwenRegionUS   QwenRegion = "us"
)

// Official verified M1 endpoints (ADR-0002 & Decision 6: custom endpoints are deferred post-M1).
const (
	EndpointMockLocal = "mock://local"

	// Shared DashScope endpoints apply ONLY to legacy non-3.8 Qwen realtime models.
	EndpointQwenCN   = "wss://dashscope.aliyuncs.com/api-ws/v1/realtime"
	EndpointQwenIntl = "wss://dashscope-intl.aliyuncs.com/api-ws/v1/realtime"
	EndpointQwenUS   = "wss://dashscope-us.aliyuncs.com/api-ws/v1/realtime"

	// Verified workspace-bound MaaS host suffixes required for qwen3.8-omni-flash-realtime (Codex P0-01).
	Qwen38HostSuffixCN   = ".cn-beijing.maas.aliyuncs.com"
	Qwen38HostSuffixIntl = ".ap-southeast-1.maas.aliyuncs.com"
	QwenRealtimePath     = "/api-ws/v1/realtime"

	GeminiLivePath     = "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
	EndpointGeminiLive = "wss://generativelanguage.googleapis.com" + GeminiLivePath

	OpenAIRealtimePath     = "/v1/realtime"
	EndpointOpenAIRealtime = "wss://api.openai.com" + OpenAIRealtimePath

	OpenAIResponsesWSPath     = "/v1/responses"
	EndpointOpenAIResponsesWS = "wss://api.openai.com" + OpenAIResponsesWSPath

	OpenRouterRealtimePath     = "/api/v1/realtime"
	EndpointOpenRouterRealtime = "wss://openrouter.ai" + OpenRouterRealtimePath

	DoubaoSeedRealtimePath     = "/api/v3/realtime"
	EndpointDoubaoSeedRealtime = "wss://openspeech.bytedance.com" + DoubaoSeedRealtimePath

	DefaultQwenModel               = "qwen3.8-omni-flash-realtime"
	DefaultGeminiModel             = "gemini-4-live"
	DefaultOpenAIModel             = "gpt-realtime-2.1"
	DefaultDoubaoModel             = "1.3.0.0" // Official Volcengine Doubao-Seed-Realtime-1.0 session.model ID.
	DefaultDoubaoVoice             = "zh_female_vv_jupiter_bigtts"
	DefaultCustomProtocol          = CustomProtocolOpenAI
	DefaultCustomBaseURL           = "https://api.openai.com/v1"
	DefaultCustomModel             = "gpt-6.2-sol"
	DefaultDecisionGeminiModel     = "gemini-decision-2"
	DefaultDecisionClefModel       = "@cf/cloudflare/clef-flash"
	DefaultDecisionStructuredURL   = "https://api.deepseek.com/v1"
	DefaultDecisionStructuredModel = "deepseek-flash"
	DefaultDecisionOpenAIURL       = "https://api.openai.com/v1"
	DefaultDecisionOpenAIModel     = "gpt-6-luna"
	DefaultDecisionJevURL          = "https://openrouter.ai/api/v1"
	DefaultDecisionJevModel        = "typesafe/jev"
	DefaultGroundingBaseURL        = "http://127.0.0.1:11434/v1"
	DefaultGroundingModel          = "qwen3-vl:4b"
	DefaultSTTBaseURL              = "http://127.0.0.1:8178/v1"
	DefaultSTTModel                = "whisper-1"
	DefaultTTSBaseURL              = "https://api.openai.com/v1"
	DefaultTTSModel                = "gpt-4o-mini-tts"
	DefaultTTSVoice                = "alloy"
	DefaultPlannerProtocol         = CustomProtocolOpenAI
	DefaultPlannerBaseURL          = "https://api.deepseek.com/v1"
	DefaultPlannerModel            = "deepseek-flash"
	DefaultServerVADSilenceMS      = 320
	DefaultSpeculativePrestartMS   = 120
	DefaultPreRollMillis           = 400
	MaxPreRollMillis               = 2000
	DefaultIdleSleepSeconds        = 60
	MaxIdleSleepSeconds            = 3600
	DefaultIdleTimeoutMinutes      = 10
	MaxIdleTimeoutMinutes          = 240
)

// ShareConfig controls display sharing defaults. Zero-value ShareMode fails closed.
// AuthorizedDisplayIDs deliberately omits `omitempty` so nil (unrestricted ShareFollowActive)
// and []string{} (explicitly revoked -> fail closed) remain distinct across JSON persistence.
type ShareConfig struct {
	DefaultShareMode     domain.ShareMode `json:"default_share_mode"`
	AuthorizedDisplayIDs []string         `json:"authorized_display_ids"`
	IncludeSecondaryTile bool             `json:"include_secondary_tile"`
}

// AudioOutputRoute identifies the user-selected speaker/headphone output path for optional
// hands-free EchoGate suppression ("" / "unknown" and "speaker" both enforce conservative gating).
type AudioOutputRoute string

const (
	AudioRouteUnknown    AudioOutputRoute = "unknown"
	AudioRouteSpeaker    AudioOutputRoute = "speaker"
	AudioRouteHeadphones AudioOutputRoute = "headphones"
)

// TurnStyle controls conversational turn-taking patience vs responsiveness (v0.5.1 Batch 4.3).
type TurnStyle string

const (
	TurnStyleTutorPatient TurnStyle = "tutor_patient"
	TurnStyleConciseFast  TurnStyle = "concise_fast"
)

// AudioConfig controls optional microphone capture and voice interaction ergonomics.
type AudioConfig struct {
	MicEnabled                   bool             `json:"mic_enabled"`
	HandsFreeEnabled             bool             `json:"hands_free_enabled"`
	OutputRoute                  AudioOutputRoute `json:"output_route,omitempty"`
	MaxTogglePTTDurationSec      int              `json:"max_toggle_ptt_duration_sec"`
	ChimeEnabled                 bool             `json:"chime_enabled"`
	PreRollMillis                *int             `json:"pre_roll_millis,omitempty"`
	EnableExperimentalEchoFilter bool             `json:"enable_experimental_echo_filter,omitempty"`
	TurnStyle                    TurnStyle        `json:"turn_style,omitempty"`
	EnableFastTurnJudge          bool             `json:"enable_fast_turn_judge,omitempty"`
	TurnJudgeEndpoint            string           `json:"turn_judge_endpoint,omitempty"`
	TurnJudgeModel               string           `json:"turn_judge_model,omitempty"`
}

// EffectivePreRollMillis returns the configured pre-roll buffer duration in milliseconds.
// nil uses DefaultPreRollMillis (400ms); an explicit *0 disables pre-roll (first syllable not guaranteed).
func (a AudioConfig) EffectivePreRollMillis() int {
	if a.PreRollMillis == nil {
		return DefaultPreRollMillis
	}
	return *a.PreRollMillis
}

// EffectiveTurnStyle returns the normalized TurnStyle (defaulting to TurnStyleTutorPatient).
func (a AudioConfig) EffectiveTurnStyle() TurnStyle {
	if a.TurnStyle == TurnStyleConciseFast {
		return TurnStyleConciseFast
	}
	return TurnStyleTutorPatient
}

// PrivacyConfig controls user-adjustable privacy preferences while enforcing non-disableable
// hard floors for password managers and OS auth/lock/SecureInput screens.
// Intentionally exposes ZERO self-pollution or masking bypass switches.
type PrivacyConfig struct {
	ProtectTerminals           bool     `json:"protect_terminals"`
	HideWindowsFromScreenShare bool     `json:"hide_windows_from_screen_share,omitempty"`
	ExtraBlockedKeywords       []string `json:"extra_blocked_keywords,omitempty"`
	MaxJPEGBytes               int      `json:"max_jpeg_bytes"`
}

// BudgetConfig controls user-visible BYOK spending guardrails (separate from provider context limits).
type BudgetConfig struct {
	MaxSessionMinutes  int     `json:"max_session_minutes"`
	SoftCostWarningUSD float64 `json:"soft_cost_warning_usd"`
	HardCostLimitUSD   float64 `json:"hard_cost_limit_usd"`
	IdleSleepSeconds   *int    `json:"idle_sleep_seconds,omitempty"`
	IdleTimeoutMinutes *int    `json:"idle_timeout_minutes,omitempty"`
}

// EffectiveIdleSleepSeconds returns the soft voice sleep delay in seconds (nil -> 60s; *0 -> disabled).
func (b BudgetConfig) EffectiveIdleSleepSeconds() int {
	if b.IdleSleepSeconds == nil {
		return DefaultIdleSleepSeconds
	}
	return *b.IdleSleepSeconds
}

// EffectiveIdleTimeoutMinutes returns the hard idle disconnect timeout in minutes (nil -> 10m; *0 -> disabled).
func (b BudgetConfig) EffectiveIdleTimeoutMinutes() int {
	if b.IdleTimeoutMinutes == nil {
		return DefaultIdleTimeoutMinutes
	}
	return *b.IdleTimeoutMinutes
}

// LiveBarDock enumerates the user-configured screen anchor corner/edge for the floating LiveBar (v0.5.1 Batch 1.4).
type LiveBarDock string

const (
	LiveBarDockTopCenter    LiveBarDock = "top_center"
	LiveBarDockBottomCenter LiveBarDock = "bottom_center"
	LiveBarDockTopRight     LiveBarDock = "top_right"
	LiveBarDockTopLeft      LiveBarDock = "top_left"
)

// UIConfig holds non-sensitive interface preferences, global hotkey bindings, and TCC restart flags.
type UIConfig struct {
	Language              string      `json:"language"`
	Theme                 string      `json:"theme,omitempty"` // "light" (default), "dark", or "system"
	ReduceMotion          bool        `json:"reduce_motion"`
	OnboardingCompleted   bool        `json:"onboarding_completed"`
	PendingTCCRestart     bool        `json:"pending_tcc_restart"`
	TogglePTTHotkey       string      `json:"toggle_ptt_hotkey,omitempty"`
	EmergencyStopHotkey   string      `json:"emergency_stop_hotkey,omitempty"`
	GentleMouseDeadZonePx int         `json:"gentle_mouse_dead_zone_px,omitempty"`
	LiveBarDock           LiveBarDock `json:"live_bar_dock,omitempty"`
}

// EffectiveLiveBarDock returns the validated dock preference or LiveBarDockTopCenter by default.
func (u UIConfig) EffectiveLiveBarDock() LiveBarDock {
	switch LiveBarDock(strings.ToLower(strings.TrimSpace(string(u.LiveBarDock)))) {
	case LiveBarDockBottomCenter:
		return LiveBarDockBottomCenter
	case LiveBarDockTopRight:
		return LiveBarDockTopRight
	case LiveBarDockTopLeft:
		return LiveBarDockTopLeft
	default:
		return LiveBarDockTopCenter
	}
}

// EffectiveTogglePTTHotkey returns the configured voice hotkey or DefaultTogglePTTHotkey.
func (u UIConfig) EffectiveTogglePTTHotkey() string {
	if s := strings.TrimSpace(u.TogglePTTHotkey); s != "" {
		return s
	}
	return DefaultTogglePTTHotkey
}

// EffectiveEmergencyStopHotkey returns the configured emergency stop hotkey or DefaultEmergencyStopHotkey.
func (u UIConfig) EffectiveEmergencyStopHotkey() string {
	if s := strings.TrimSpace(u.EmergencyStopHotkey); s != "" {
		return s
	}
	return DefaultEmergencyStopHotkey
}

// ProviderConfig selects the cloud, custom, or local sandbox simulator backend without ever storing raw API keys.
type ProviderConfig struct {
	Active             ProviderID     `json:"active"`
	QwenRegion         QwenRegion     `json:"qwen_region"`
	QwenModel          string         `json:"qwen_model"`
	WorkspaceID        string         `json:"workspace_id,omitempty"`
	GeminiModel        string         `json:"gemini_model"`
	OpenAIModel        string         `json:"openai_model,omitempty"`
	DoubaoModel        string         `json:"doubao_model,omitempty"`
	DoubaoVoice        string         `json:"doubao_voice,omitempty"`
	OpenRouterRealtime bool           `json:"openrouter_realtime,omitempty"`
	OpenAIResponsesWS  bool           `json:"openai_responses_ws,omitempty"`
	CustomProtocol     CustomProtocol `json:"custom_protocol,omitempty"`
	CustomBaseURL      string         `json:"custom_base_url,omitempty"`
	CustomModel        string         `json:"custom_model,omitempty"`
	DisableThinking    bool           `json:"disable_thinking,omitempty"`
	ReasoningEffort    string         `json:"reasoning_effort,omitempty"` // "", "none", "low", "medium", "high"
	AllowOllamaRemote  bool           `json:"allow_ollama_remote,omitempty"`
}

// DecisionConfig configures the optional L1 fast decision model layer (Gemini Decision 2,
// Cloudflare Workers AI Clef, OpenAI /v1/decisions, TypeSafe Jev, or OpenAI-compatible structured models)
// plus post-action verification depth (VerifyMode).
type DecisionConfig struct {
	Strategy        DecisionStrategy `json:"strategy,omitempty"`
	Backend         DecisionBackend  `json:"backend,omitempty"`
	VerifyMode      VerifyMode       `json:"verify_mode,omitempty"`
	GeminiModel     string           `json:"gemini_model,omitempty"`
	ClefAccountID   string           `json:"clef_account_id,omitempty"`
	ClefModel       string           `json:"clef_model,omitempty"`
	StructuredURL   string           `json:"structured_base_url,omitempty"`
	StructuredModel string           `json:"structured_model,omitempty"`
	OpenAIURL       string           `json:"openai_base_url,omitempty"`
	OpenAIModel     string           `json:"openai_model,omitempty"`
	JevURL          string           `json:"jev_base_url,omitempty"`
	JevModel        string           `json:"jev_model,omitempty"`
}

// GroundingConfig configures the dedicated L2 visual grounding / motor tier (UI-TARS, GUI-Actor,
// Dexter, or OpenAI-compatible VLM sidecar) coordinated with native AX/UIA (v0.3.0+).
type GroundingConfig struct {
	Enabled  bool           `json:"enabled,omitempty"`
	Mode     GroundingMode  `json:"mode,omitempty"`
	Protocol CustomProtocol `json:"protocol,omitempty"`
	BaseURL  string         `json:"base_url,omitempty"`
	Model    string         `json:"model,omitempty"`
}

// SpeechConfig configures standalone STT/TTS HTTP adapters (unlocking voice interaction for
// DeepSeek/Claude/OpenRouter/Ollama) plus Realtime output modality, voice, and VAD tuning.
type SpeechConfig struct {
	STTEnabled          bool              `json:"stt_enabled,omitempty"`
	STTProvider         SpeechSTTProvider `json:"stt_provider,omitempty"`
	STTBaseURL          string            `json:"stt_base_url,omitempty"`
	STTModel            string            `json:"stt_model,omitempty"`
	SpeculativePrestart int               `json:"speculative_prestart_ms,omitempty"`
	TTSEnabled          bool              `json:"tts_enabled,omitempty"`
	TTSProvider         SpeechTTSProvider `json:"tts_provider,omitempty"`
	TTSBaseURL          string            `json:"tts_base_url,omitempty"`
	TTSModel            string            `json:"tts_model,omitempty"`
	TTSVoice            string            `json:"tts_voice,omitempty"`
	TTSSpeed            float64           `json:"tts_speed,omitempty"`
	RealtimeTextOnly    bool              `json:"realtime_text_only,omitempty"`
	RealtimeVoice       string            `json:"realtime_voice,omitempty"`
	ServerVADSilenceMS  int               `json:"server_vad_silence_ms,omitempty"`
}

// FallbackConfig configures automatic transient retry / downgrade behavior on 429 or timeout.
type FallbackConfig struct {
	Enabled          bool       `json:"enabled,omitempty"`
	FallbackProvider ProviderID `json:"fallback_provider,omitempty"`
	MaxRetries       int        `json:"max_retries,omitempty"`
}

// PlannerConfig configures an independent general-purpose reasoning/planning LLM (L3 Planner,
// e.g. DeepSeek, Claude, GPT, OpenRouter, local Ollama, or ADR-0006 CLI subscription bridge)
// for complex multi-step tasks and controlled execution.
type PlannerConfig struct {
	Enabled         bool           `json:"enabled,omitempty"`
	Protocol        CustomProtocol `json:"protocol,omitempty"`
	BaseURL         string         `json:"base_url,omitempty"`
	Model           string         `json:"model,omitempty"`
	DisableThinking bool           `json:"disable_thinking,omitempty"`
	ReasoningEffort string         `json:"reasoning_effort,omitempty"`
	CLIBridge       CLIBridgeKind  `json:"cli_bridge,omitempty"`
}

// Config is the persisted, secret-free Dive Makeup application configuration (Schema v1).
type Config struct {
	SchemaVersion int             `json:"schema_version"`
	Profile       ProfileID       `json:"profile,omitempty"`
	Provider      ProviderConfig  `json:"provider"`
	Decision      DecisionConfig  `json:"decision,omitempty"`
	Grounding     GroundingConfig `json:"grounding,omitempty"`
	Speech        SpeechConfig    `json:"speech,omitempty"`
	Fallback      FallbackConfig  `json:"fallback,omitempty"`
	Planner       PlannerConfig   `json:"planner,omitempty"`
	LocalLLM      LocalLLMConfig  `json:"local_llm,omitempty"`
	Share         ShareConfig     `json:"share"`
	Audio         AudioConfig     `json:"audio"`
	Privacy       PrivacyConfig   `json:"privacy"`
	Budget        BudgetConfig    `json:"budget"`
	UI            UIConfig        `json:"ui"`
}

// DefaultConfig returns a conservative, safe-by-default M1 configuration:
// offline Mock provider until BYOK is configured, SharePinnedDisplay, PTT (hands-free off),
// terminal protection enabled, and bounded JPEG/cost defaults.
func DefaultConfig() Config {
	return Config{
		SchemaVersion: CurrentSchemaVersion,
		Profile:       ProfileOfflineTutor,
		Provider: ProviderConfig{
			Active:            ProviderMock,
			QwenRegion:        QwenRegionCN,
			QwenModel:         DefaultQwenModel,
			GeminiModel:       DefaultGeminiModel,
			OpenAIModel:       DefaultOpenAIModel,
			DoubaoModel:       DefaultDoubaoModel,
			DoubaoVoice:       DefaultDoubaoVoice,
			CustomProtocol:    DefaultCustomProtocol,
			CustomBaseURL:     DefaultCustomBaseURL,
			CustomModel:       DefaultCustomModel,
			AllowOllamaRemote: false,
		},
		Decision: DecisionConfig{
			Strategy:        DecisionStrategyLocalFirst,
			Backend:         DecisionBackendLocal,
			VerifyMode:      VerifyModeOSOnly,
			GeminiModel:     DefaultDecisionGeminiModel,
			ClefModel:       DefaultDecisionClefModel,
			StructuredURL:   DefaultDecisionStructuredURL,
			StructuredModel: DefaultDecisionStructuredModel,
			OpenAIURL:       DefaultDecisionOpenAIURL,
			OpenAIModel:     DefaultDecisionOpenAIModel,
			JevURL:          DefaultDecisionJevURL,
			JevModel:        DefaultDecisionJevModel,
		},
		Grounding: GroundingConfig{
			Enabled:  false,
			Mode:     GroundingModeVLMOnly,
			Protocol: CustomProtocolOpenAI,
			BaseURL:  DefaultGroundingBaseURL,
			Model:    DefaultGroundingModel,
		},
		Speech: SpeechConfig{
			STTEnabled:          false,
			STTProvider:         SpeechSTTNone,
			STTBaseURL:          DefaultSTTBaseURL,
			STTModel:            DefaultSTTModel,
			SpeculativePrestart: DefaultSpeculativePrestartMS,
			TTSEnabled:          false,
			TTSProvider:         SpeechTTSNone,
			TTSBaseURL:          DefaultTTSBaseURL,
			TTSModel:            DefaultTTSModel,
			TTSVoice:            DefaultTTSVoice,
			TTSSpeed:            1.0,
			RealtimeTextOnly:    false,
			RealtimeVoice:       DefaultTTSVoice,
			ServerVADSilenceMS:  DefaultServerVADSilenceMS,
		},
		Fallback: FallbackConfig{
			Enabled:          false,
			FallbackProvider: ProviderMock,
			MaxRetries:       1,
		},
		Planner: PlannerConfig{
			Enabled:  false,
			Protocol: DefaultPlannerProtocol,
			BaseURL:  DefaultPlannerBaseURL,
			Model:    DefaultPlannerModel,
		},
		LocalLLM: LocalLLMConfig{
			Enabled:       false,
			RuntimeMode:   LocalRuntimeEmbedded,
			ActiveModelID: DefaultLocalModelID,
			Accelerator:   LocalAccelAuto,
			ContextSize:   DefaultEmbeddedContextSize,
			Port:          DefaultEmbeddedLocalPort,
		},
		Share: ShareConfig{
			DefaultShareMode:     domain.SharePinnedDisplay,
			IncludeSecondaryTile: false,
		},
		Audio: AudioConfig{
			MicEnabled:              true,
			HandsFreeEnabled:        false,
			OutputRoute:             AudioRouteUnknown,
			MaxTogglePTTDurationSec: defaultTogglePTTSecs,
			ChimeEnabled:            true,
		},
		Privacy: PrivacyConfig{
			ProtectTerminals: true,
			MaxJPEGBytes:     DefaultMaxJPEGBytes,
		},
		Budget: BudgetConfig{
			MaxSessionMinutes:  60,
			SoftCostWarningUSD: 1.00,
			HardCostLimitUSD:   5.00,
		},
		UI: UIConfig{
			Language:            "system",
			Theme:               "light",
			ReduceMotion:        false,
			OnboardingCompleted: false,
			PendingTCCRestart:   false,
		},
	}
}

func cloneIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// Clone returns a deep copy of Config so callers cannot mutate shared slices or pointer fields.
func (c Config) Clone() Config {
	out := c
	out.Share.AuthorizedDisplayIDs = slices.Clone(c.Share.AuthorizedDisplayIDs)
	out.Privacy.ExtraBlockedKeywords = slices.Clone(c.Privacy.ExtraBlockedKeywords)
	out.Audio.PreRollMillis = cloneIntPtr(c.Audio.PreRollMillis)
	out.Budget.IdleSleepSeconds = cloneIntPtr(c.Budget.IdleSleepSeconds)
	out.Budget.IdleTimeoutMinutes = cloneIntPtr(c.Budget.IdleTimeoutMinutes)
	return out
}

// Validate checks every schema, allowlist, finiteness, and safety bound in Config.
func (c Config) Validate() error {
	if c.SchemaVersion != CurrentSchemaVersion {
		return fmt.Errorf("%w: got %d want %d", ErrUnsupportedSchemaVersion, c.SchemaVersion, CurrentSchemaVersion)
	}
	switch c.Provider.Active {
	case ProviderMock, ProviderQwen, ProviderGemini, ProviderOpenAI, ProviderDoubao, ProviderCustom:
	default:
		return fmt.Errorf("%w: unsupported provider %q", ErrInvalidConfig, c.Provider.Active)
	}
	switch c.Provider.QwenRegion {
	case QwenRegionCN, QwenRegionIntl, QwenRegionUS:
	default:
		return fmt.Errorf("%w: unsupported qwen region %q", ErrInvalidConfig, c.Provider.QwenRegion)
	}
	if err := validateShortIdentifier("qwen_model", c.Provider.QwenModel, maxModelNameLen, true); err != nil {
		return err
	}
	if err := validateShortIdentifier("gemini_model", c.Provider.GeminiModel, maxModelNameLen, true); err != nil {
		return err
	}
	if err := validateShortIdentifier("openai_model", c.Provider.OpenAIModel, maxModelNameLen, c.Provider.Active == ProviderOpenAI); err != nil {
		return err
	}
	if err := validateShortIdentifier("doubao_model", c.Provider.DoubaoModel, maxModelNameLen, false); err != nil {
		return err
	}
	if err := validateShortIdentifier("doubao_voice", c.Provider.DoubaoVoice, maxModelNameLen, false); err != nil {
		return err
	}
	switch c.Provider.CustomProtocol {
	case "", CustomProtocolOpenAI, CustomProtocolOpenAIResponses, CustomProtocolAnthropic:
	default:
		return fmt.Errorf("%w: unsupported custom_protocol %q", ErrInvalidConfig, c.Provider.CustomProtocol)
	}
	if err := validateShortIdentifier("custom_model", c.Provider.CustomModel, maxModelNameLen, c.Provider.Active == ProviderCustom); err != nil {
		return err
	}
	if c.Provider.Active == ProviderCustom || strings.TrimSpace(c.Provider.CustomBaseURL) != "" {
		if _, err := VerifyCustomHTTPEndpoint(c.Provider.CustomBaseURL); err != nil {
			return err
		}
	}
	if err := validateShortIdentifier("workspace_id", c.Provider.WorkspaceID, maxWorkspaceIDLen, false); err != nil {
		return err
	}

	// Validate L1 Decision Model configuration.
	switch c.Decision.Strategy {
	case "", DecisionStrategyLocalOnly, DecisionStrategyLocalFirst, DecisionStrategyHybrid:
	default:
		return fmt.Errorf("%w: unsupported decision.strategy %q", ErrInvalidConfig, c.Decision.Strategy)
	}
	switch c.Decision.Backend {
	case "", DecisionBackendLocal, DecisionBackendGemini, DecisionBackendClef, DecisionBackendStructured, DecisionBackendOpenAI, DecisionBackendJev:
	default:
		return fmt.Errorf("%w: unsupported decision.backend %q", ErrInvalidConfig, c.Decision.Backend)
	}
	if err := validateShortIdentifier("decision.gemini_model", c.Decision.GeminiModel, maxModelNameLen, false); err != nil {
		return err
	}
	if err := validateShortIdentifier("decision.clef_model", c.Decision.ClefModel, maxModelNameLen, false); err != nil {
		return err
	}
	clefActive := c.Decision.EffectiveStrategy() != DecisionStrategyLocalOnly && c.Decision.EffectiveBackend() == DecisionBackendClef
	if clefActive {
		if strings.TrimSpace(c.Decision.ClefAccountID) == "" {
			return fmt.Errorf("%w: decision.clef_account_id is required when Cloudflare Clef is enabled", ErrInvalidConfig)
		}
		if err := ValidateWorkersAIModelID(c.Decision.ActiveModel()); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidConfig, err)
		}
	}
	if id := strings.TrimSpace(c.Decision.ClefAccountID); id != "" {
		if err := validateClefAccountID(id); err != nil {
			return err
		}
	}
	if err := validateShortIdentifier("decision.structured_model", c.Decision.StructuredModel, maxModelNameLen, c.Decision.EffectiveStrategy() != DecisionStrategyLocalOnly && c.Decision.EffectiveBackend() == DecisionBackendStructured); err != nil {
		return err
	}
	if (c.Decision.EffectiveStrategy() != DecisionStrategyLocalOnly && c.Decision.EffectiveBackend() == DecisionBackendStructured) || strings.TrimSpace(c.Decision.StructuredURL) != "" {
		if _, err := VerifyCustomHTTPEndpoint(c.Decision.StructuredURL); err != nil {
			return fmt.Errorf("%w: decision.structured_base_url: %v", ErrDisallowedEndpoint, err)
		}
	}

	// Validate L3 General Planner LLM configuration.
	switch c.Planner.Protocol {
	case "", CustomProtocolOpenAI, CustomProtocolOpenAIResponses, CustomProtocolAnthropic:
	default:
		return fmt.Errorf("%w: unsupported planner.protocol %q", ErrInvalidConfig, c.Planner.Protocol)
	}
	if err := validateShortIdentifier("planner.model", c.Planner.Model, maxModelNameLen, c.Planner.Enabled); err != nil {
		return err
	}
	if c.Planner.Enabled || strings.TrimSpace(c.Planner.BaseURL) != "" {
		if _, err := VerifyCustomHTTPEndpoint(c.Planner.BaseURL); err != nil {
			return fmt.Errorf("%w: planner.base_url: %v", ErrDisallowedEndpoint, err)
		}
	}
	if c.Provider.Active == ProviderQwen && RequiresWorkspaceEndpoint(c.Provider.ActiveModel()) {
		if strings.TrimSpace(c.Provider.WorkspaceID) != "" {
			if err := ValidateWorkspaceDNSLabel(c.Provider.WorkspaceID); err != nil {
				return fmt.Errorf("%w: qwen3.8-omni-flash-realtime workspace_id must be a valid DNS label: %v", ErrInvalidConfig, err)
			}
		}
		if c.Provider.QwenRegion != QwenRegionCN && c.Provider.QwenRegion != QwenRegionIntl {
			return fmt.Errorf("%w: qwen3.8-omni-flash-realtime is verified only for cn and intl regions", ErrInvalidConfig)
		}
	}

	switch c.Share.DefaultShareMode {
	case domain.ShareDisabled, domain.SharePinnedDisplay, domain.ShareFollowActive, domain.ShareExplicitDisplays:
	case domain.ShareSingleWindow:
		return fmt.Errorf("%w: ShareSingleWindow is not supported in M1", ErrInvalidConfig)
	default:
		return fmt.Errorf("%w: unknown share mode %d", ErrInvalidConfig, c.Share.DefaultShareMode)
	}
	if len(c.Share.AuthorizedDisplayIDs) > maxAuthorizedDispIDs {
		return fmt.Errorf("%w: too many authorized_display_ids (max %d)", ErrInvalidConfig, maxAuthorizedDispIDs)
	}
	for _, id := range c.Share.AuthorizedDisplayIDs {
		if err := validateShortIdentifier("authorized_display_id", id, maxDisplayIDLen, true); err != nil {
			return err
		}
	}

	if c.Audio.MaxTogglePTTDurationSec < 5 || c.Audio.MaxTogglePTTDurationSec > 120 {
		return fmt.Errorf("%w: max_toggle_ptt_duration_sec must be in [5, 120]", ErrInvalidConfig)
	}
	switch c.Audio.OutputRoute {
	case "", AudioRouteUnknown, AudioRouteSpeaker, AudioRouteHeadphones:
	default:
		return fmt.Errorf("%w: unsupported audio output_route %q", ErrInvalidConfig, c.Audio.OutputRoute)
	}
	if c.Audio.PreRollMillis != nil && (*c.Audio.PreRollMillis < 0 || *c.Audio.PreRollMillis > MaxPreRollMillis) {
		return fmt.Errorf("%w: pre_roll_millis must be in [0, %d]", ErrInvalidConfig, MaxPreRollMillis)
	}
	switch c.Audio.TurnStyle {
	case "", TurnStyleTutorPatient, TurnStyleConciseFast:
	default:
		return fmt.Errorf("%w: unsupported audio turn_style %q", ErrInvalidConfig, c.Audio.TurnStyle)
	}
	if strings.TrimSpace(c.Audio.TurnJudgeEndpoint) != "" {
		if _, err := VerifyCustomHTTPEndpoint(c.Audio.TurnJudgeEndpoint); err != nil {
			return fmt.Errorf("%w: audio.turn_judge_endpoint: %v", ErrDisallowedEndpoint, err)
		}
	}
	if err := validateShortIdentifier("audio.turn_judge_model", c.Audio.TurnJudgeModel, maxModelNameLen, false); err != nil {
		return err
	}

	if c.Privacy.MaxJPEGBytes < MinJPEGBytes || c.Privacy.MaxJPEGBytes > MaxJPEGBytesCeiling {
		return fmt.Errorf("%w: max_jpeg_bytes must be in [%d, %d]", ErrInvalidConfig, MinJPEGBytes, MaxJPEGBytesCeiling)
	}
	if len(c.Privacy.ExtraBlockedKeywords) > maxExtraKeywords {
		return fmt.Errorf("%w: too many extra_blocked_keywords (max %d)", ErrInvalidConfig, maxExtraKeywords)
	}
	for _, kw := range c.Privacy.ExtraBlockedKeywords {
		t := strings.TrimSpace(kw)
		if t == "" || len(t) > maxExtraKeywordLen {
			return fmt.Errorf("%w: invalid extra_blocked_keyword length", ErrInvalidConfig)
		}
	}

	if c.Budget.MaxSessionMinutes < 1 || c.Budget.MaxSessionMinutes > 480 {
		return fmt.Errorf("%w: max_session_minutes must be in [1, 480]", ErrInvalidConfig)
	}
	if math.IsNaN(c.Budget.SoftCostWarningUSD) || math.IsInf(c.Budget.SoftCostWarningUSD, 0) || c.Budget.SoftCostWarningUSD < 0 {
		return fmt.Errorf("%w: invalid soft_cost_warning_usd", ErrInvalidConfig)
	}
	if math.IsNaN(c.Budget.HardCostLimitUSD) || math.IsInf(c.Budget.HardCostLimitUSD, 0) || c.Budget.HardCostLimitUSD < 0 {
		return fmt.Errorf("%w: invalid hard_cost_limit_usd", ErrInvalidConfig)
	}
	if c.Budget.HardCostLimitUSD > 0 && c.Budget.SoftCostWarningUSD > c.Budget.HardCostLimitUSD {
		return fmt.Errorf("%w: soft_cost_warning_usd cannot exceed hard_cost_limit_usd", ErrInvalidConfig)
	}
	if c.Budget.IdleSleepSeconds != nil && (*c.Budget.IdleSleepSeconds < 0 || *c.Budget.IdleSleepSeconds > MaxIdleSleepSeconds) {
		return fmt.Errorf("%w: idle_sleep_seconds must be in [0, %d]", ErrInvalidConfig, MaxIdleSleepSeconds)
	}
	if c.Budget.IdleTimeoutMinutes != nil && (*c.Budget.IdleTimeoutMinutes < 0 || *c.Budget.IdleTimeoutMinutes > MaxIdleTimeoutMinutes) {
		return fmt.Errorf("%w: idle_timeout_minutes must be in [0, %d]", ErrInvalidConfig, MaxIdleTimeoutMinutes)
	}

	switch NormalizeLanguageCode(c.UI.Language) {
	case "system", "zh", "en", "zh-TW", "ja", "de", "ko", "es", "fr":
	default:
		return fmt.Errorf("%w: unsupported language %q", ErrInvalidConfig, c.UI.Language)
	}
	switch strings.ToLower(strings.TrimSpace(c.UI.Theme)) {
	case "", "light", "dark", "system":
	default:
		return fmt.Errorf("%w: unsupported theme %q", ErrInvalidConfig, c.UI.Theme)
	}
	if err := ValidateHotkeyPair(c.UI.TogglePTTHotkey, c.UI.EmergencyStopHotkey); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if c.UI.GentleMouseDeadZonePx < 0 || c.UI.GentleMouseDeadZonePx > MaxGentleMouseDeadZonePx {
		return fmt.Errorf("%w: gentle_mouse_dead_zone_px must be in [0, %d]", ErrInvalidConfig, MaxGentleMouseDeadZonePx)
	}
	switch LiveBarDock(strings.ToLower(strings.TrimSpace(string(c.UI.LiveBarDock)))) {
	case "", LiveBarDockTopCenter, LiveBarDockBottomCenter, LiveBarDockTopRight, LiveBarDockTopLeft:
	default:
		return fmt.Errorf("%w: unsupported live_bar_dock %q", ErrInvalidConfig, c.UI.LiveBarDock)
	}

	if err := c.LocalLLM.Validate(); err != nil {
		return err
	}
	if err := c.validateV030Extensions(); err != nil {
		return err
	}

	if _, err := ResolveVerifiedEndpoint(c.Provider); err != nil {
		return err
	}
	return nil
}

// NormalizeLanguageCode normalizes a persisted or BCP-47 UI.Language preference into its canonical
// token ("system", "zh", "en", "zh-TW", "ja", "de", "ko", "es", "fr") or returns "" if unsupported (Astra R12).
func NormalizeLanguageCode(raw string) string {
	s := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(raw, "_", "-")))
	if idx := strings.IndexAny(s, ".@"); idx >= 0 {
		s = s[:idx]
	}
	switch {
	case s == "" || s == "system" || s == "auto":
		return "system"
	case s == "zh-tw" || s == "zh-hk" || s == "zh-mo" || strings.HasPrefix(s, "zh-hant"):
		return "zh-TW"
	case s == "zh" || s == "zh-cn" || s == "zh-sg" || strings.HasPrefix(s, "zh-hans") || strings.HasPrefix(s, "zh-"):
		return "zh"
	case s == "en" || strings.HasPrefix(s, "en-"):
		return "en"
	case s == "ja" || strings.HasPrefix(s, "ja-"):
		return "ja"
	case s == "de" || strings.HasPrefix(s, "de-"):
		return "de"
	case s == "ko" || strings.HasPrefix(s, "ko-"):
		return "ko"
	case s == "es" || strings.HasPrefix(s, "es-"):
		return "es"
	case s == "fr" || strings.HasPrefix(s, "fr-"):
		return "fr"
	default:
		return ""
	}
}

// ActiveModel returns the model identifier for the active provider.
func (p ProviderConfig) ActiveModel() string {
	switch p.Active {
	case ProviderQwen:
		return strings.TrimSpace(p.QwenModel)
	case ProviderGemini:
		return strings.TrimSpace(p.GeminiModel)
	case ProviderOpenAI:
		m := strings.TrimSpace(p.OpenAIModel)
		if m == "" {
			return DefaultOpenAIModel
		}
		return m
	case ProviderDoubao:
		m := strings.TrimSpace(p.DoubaoModel)
		if m == "" {
			return DefaultDoubaoModel
		}
		return m
	case ProviderCustom:
		return strings.TrimSpace(p.CustomModel)
	case ProviderMock:
		return "mock-tutor-v1"
	default:
		return ""
	}
}

// EffectiveCustomProtocol returns the normalized custom HTTP wire protocol (defaulting to openai_compat).
func (p ProviderConfig) EffectiveCustomProtocol() CustomProtocol {
	switch p.CustomProtocol {
	case CustomProtocolAnthropic:
		return CustomProtocolAnthropic
	case CustomProtocolOpenAIResponses:
		return CustomProtocolOpenAIResponses
	default:
		return CustomProtocolOpenAI
	}
}

// EffectiveStrategy returns the normalized decision routing strategy.
func (d DecisionConfig) EffectiveStrategy() DecisionStrategy {
	switch d.Strategy {
	case DecisionStrategyLocalOnly, DecisionStrategyLocalFirst, DecisionStrategyHybrid:
		return d.Strategy
	default:
		return DecisionStrategyLocalFirst
	}
}

// EffectiveBackend returns the normalized L1 decision backend.
func (d DecisionConfig) EffectiveBackend() DecisionBackend {
	switch d.Backend {
	case DecisionBackendLocal, DecisionBackendGemini, DecisionBackendClef, DecisionBackendStructured, DecisionBackendOpenAI, DecisionBackendJev:
		return d.Backend
	default:
		return DecisionBackendLocal
	}
}

// EffectiveVerifyMode returns the normalized verification depth.
func (d DecisionConfig) EffectiveVerifyMode() VerifyMode {
	switch d.VerifyMode {
	case VerifyModeOSOnly, VerifyModeOSThenVLM, VerifyModeDualBrainBlind:
		return d.VerifyMode
	default:
		return VerifyModeOSOnly
	}
}

// ActiveModel returns the model identifier for the active L1 decision backend.
func (d DecisionConfig) ActiveModel() string {
	switch d.EffectiveBackend() {
	case DecisionBackendGemini:
		if m := strings.TrimSpace(d.GeminiModel); m != "" {
			return m
		}
		return DefaultDecisionGeminiModel
	case DecisionBackendClef:
		if m := strings.TrimSpace(d.ClefModel); m != "" {
			return m
		}
		return DefaultDecisionClefModel
	case DecisionBackendStructured:
		if m := strings.TrimSpace(d.StructuredModel); m != "" {
			return m
		}
		return DefaultDecisionStructuredModel
	case DecisionBackendOpenAI:
		if m := strings.TrimSpace(d.OpenAIModel); m != "" {
			return m
		}
		return DefaultDecisionOpenAIModel
	case DecisionBackendJev:
		if m := strings.TrimSpace(d.JevModel); m != "" {
			return m
		}
		return DefaultDecisionJevModel
	default:
		return "l0-local-heuristics"
	}
}

// ActiveSecretKey returns the OS Keychain slot for the active L1 decision backend (or "" for L0 local).
func (d DecisionConfig) ActiveSecretKey() SecretKey {
	switch d.EffectiveBackend() {
	case DecisionBackendGemini:
		return SecretKeyDecisionGeminiAPIKey
	case DecisionBackendClef:
		return SecretKeyDecisionClefAPIKey
	case DecisionBackendStructured:
		return SecretKeyDecisionCustomAPIKey
	case DecisionBackendOpenAI:
		return SecretKeyDecisionOpenAIAPIKey
	case DecisionBackendJev:
		return SecretKeyDecisionJevAPIKey
	default:
		return ""
	}
}

// KeyOptional reports whether the configured L1 decision backend can operate without its dedicated key
// (L0 local, or loopback structured/openai/jev endpoint like Ollama/vLLM).
func (d DecisionConfig) KeyOptional() bool {
	switch d.EffectiveBackend() {
	case DecisionBackendLocal:
		return true
	case DecisionBackendStructured:
		return IsLoopbackEndpoint(d.StructuredURL)
	case DecisionBackendOpenAI:
		return IsLoopbackEndpoint(d.OpenAIURL)
	case DecisionBackendJev:
		return IsLoopbackEndpoint(d.JevURL)
	default:
		return false
	}
}

// EffectiveProtocol returns the normalized Planner wire protocol (defaulting to openai_compat).
func (p PlannerConfig) EffectiveProtocol() CustomProtocol {
	switch p.Protocol {
	case CustomProtocolAnthropic:
		return CustomProtocolAnthropic
	case CustomProtocolOpenAIResponses:
		return CustomProtocolOpenAIResponses
	default:
		return CustomProtocolOpenAI
	}
}

// ActiveSecretKey returns the OS Keychain slot for the independent general-purpose Planner LLM.
func (p PlannerConfig) ActiveSecretKey() SecretKey {
	return SecretKeyPlannerAPIKey
}

// KeyOptional reports whether the Planner endpoint targets local loopback (Ollama / LM Studio).
func (p PlannerConfig) KeyOptional() bool {
	return IsLoopbackEndpoint(p.BaseURL)
}

// validateClefAccountID enforces Cloudflare's canonical 32-hex Account ID format,
// matching decision.NewClefDecisionEngine so invalid IDs fail at save time rather than
// silently degrading to L0 at runtime (Astra R10).
func validateClefAccountID(id string) error {
	if len(id) != 32 {
		return fmt.Errorf("%w: decision.clef_account_id must be a 32-character hex Cloudflare Account ID", ErrInvalidConfig)
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		ok := (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F') || (ch >= '0' && ch <= '9')
		if !ok {
			return fmt.Errorf("%w: decision.clef_account_id must contain only hexadecimal characters", ErrInvalidConfig)
		}
	}
	return nil
}

// ValidateWorkersAIModelID validates Cloudflare Workers AI model identifiers in strict
// "@cf/<org>/<model>" or "@hf/<org>/<model>" form, rejecting path traversal or URL metacharacters.
func ValidateWorkersAIModelID(model string) error {
	m := strings.TrimSpace(model)
	parts := strings.Split(m, "/")
	if len(parts) != 3 || (parts[0] != "@cf" && parts[0] != "@hf") {
		return fmt.Errorf("unsupported decision.clef_model %q (expected @cf/<org>/<model> or @hf/<org>/<model>)", model)
	}
	for _, seg := range parts[1:] {
		if seg == "" || seg == "." || seg == ".." || len(seg) > 64 {
			return fmt.Errorf("invalid segment in decision.clef_model %q", model)
		}
		for i := 0; i < len(seg); i++ {
			ch := seg[i]
			ok := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.'
			if !ok {
				return fmt.Errorf("disallowed character in decision.clef_model %q", model)
			}
		}
	}
	return nil
}

// ActiveSecretKey returns the allowlisted OS secret store key required by the active provider,
// or empty string for offline ProviderMock.
func (p ProviderConfig) ActiveSecretKey() SecretKey {
	switch p.Active {
	case ProviderQwen:
		return SecretKeyQwenAPIKey
	case ProviderGemini:
		return SecretKeyGeminiAPIKey
	case ProviderOpenAI:
		return SecretKeyOpenAIAPIKey
	case ProviderDoubao:
		return SecretKeyDoubaoAPIKey
	case ProviderCustom:
		return SecretKeyCustomAPIKey
	default:
		return ""
	}
}

// RequiresWorkspaceEndpoint reports whether model requires a workspace-bound MaaS hostname
// ({WorkspaceId}.{region}.maas.aliyuncs.com) rather than legacy shared DashScope hosts.
func RequiresWorkspaceEndpoint(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "qwen3.8-")
}

// ValidateWorkspaceDNSLabel validates that id is a strict single ASCII DNS label (RFC 1123,
// 1..63 chars, [a-zA-Z0-9-], no leading/trailing hyphen, no dots or whitespace).
func ValidateWorkspaceDNSLabel(id string) error {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" || trimmed != id {
		return errors.New("workspace_id must be a non-empty single DNS label without surrounding whitespace")
	}
	if len(id) > 63 {
		return errors.New("workspace_id exceeds 63-byte DNS label limit")
	}
	if id[0] == '-' || id[len(id)-1] == '-' {
		return errors.New("workspace_id must not start or end with '-'")
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		ok := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-'
		if !ok {
			return errors.New("workspace_id contains disallowed DNS label characters")
		}
	}
	return nil
}

// ResolveVerifiedEndpoint returns the exact official verified WebSocket endpoint for p,
// enforcing workspace-bound MaaS hostnames for qwen3.8-omni-flash-realtime and rejecting
// unverified model-region combinations, invalid DNS labels, non-wss schemes, or credentials.
func ResolveVerifiedEndpoint(p ProviderConfig) (string, error) {
	switch p.Active {
	case ProviderMock:
		return EndpointMockLocal, nil
	case ProviderQwen:
		var raw string
		if RequiresWorkspaceEndpoint(p.ActiveModel()) {
			if strings.TrimSpace(p.WorkspaceID) != "" {
				if err := ValidateWorkspaceDNSLabel(p.WorkspaceID); err != nil {
					return "", fmt.Errorf("%w: %v", ErrDisallowedEndpoint, err)
				}
				ws := strings.ToLower(p.WorkspaceID)
				switch p.QwenRegion {
				case QwenRegionCN:
					raw = "wss://" + ws + Qwen38HostSuffixCN + QwenRealtimePath
				case QwenRegionIntl:
					raw = "wss://" + ws + Qwen38HostSuffixIntl + QwenRealtimePath
				default:
					return "", fmt.Errorf("%w: qwen3.8-omni-flash-realtime unsupported in region %q", ErrDisallowedEndpoint, p.QwenRegion)
				}
			} else {
				// Official shared DashScope endpoint verified live for standard platform.qianwenai.com keys.
				switch p.QwenRegion {
				case QwenRegionCN:
					raw = EndpointQwenCN
				case QwenRegionIntl:
					raw = EndpointQwenIntl
				default:
					return "", fmt.Errorf("%w: qwen3.8-omni-flash-realtime unsupported in region %q", ErrDisallowedEndpoint, p.QwenRegion)
				}
			}
		} else {
			switch p.QwenRegion {
			case QwenRegionCN:
				raw = EndpointQwenCN
			case QwenRegionIntl:
				raw = EndpointQwenIntl
			case QwenRegionUS:
				raw = EndpointQwenUS
			default:
				return "", fmt.Errorf("%w: unknown qwen region %q", ErrDisallowedEndpoint, p.QwenRegion)
			}
		}
		if err := VerifyOfficialWSSEndpoint(raw); err != nil {
			return "", err
		}
		return raw, nil
	case ProviderGemini:
		ep := EndpointGeminiLive
		if p.OpenRouterRealtime {
			ep = EndpointOpenRouterRealtime
		}
		if err := VerifyOfficialWSSEndpoint(ep); err != nil {
			return "", err
		}
		return ep, nil
	case ProviderOpenAI:
		ep := EndpointOpenAIRealtime
		if p.OpenRouterRealtime {
			ep = EndpointOpenRouterRealtime
		} else if p.OpenAIResponsesWS {
			ep = EndpointOpenAIResponsesWS
		}
		if err := VerifyOfficialWSSEndpoint(ep); err != nil {
			return "", err
		}
		return ep, nil
	case ProviderDoubao:
		if err := VerifyOfficialWSSEndpoint(EndpointDoubaoSeedRealtime); err != nil {
			return "", err
		}
		return EndpointDoubaoSeedRealtime, nil
	case ProviderCustom:
		return VerifyCustomHTTPEndpoint(p.CustomBaseURL)
	default:
		return "", fmt.Errorf("%w: unknown provider %q", ErrDisallowedEndpoint, p.Active)
	}
}

var officialVerifiedHostPaths = map[string][]string{
	"dashscope.aliyuncs.com":            {QwenRealtimePath},
	"dashscope-intl.aliyuncs.com":       {QwenRealtimePath},
	"dashscope-us.aliyuncs.com":         {QwenRealtimePath},
	"generativelanguage.googleapis.com": {GeminiLivePath},
	"api.openai.com":                    {OpenAIRealtimePath, OpenAIResponsesWSPath},
	"openrouter.ai":                     {OpenRouterRealtimePath},
	"openspeech.bytedance.com":          {DoubaoSeedRealtimePath},
}

// IsLoopbackHost reports whether host refers exclusively to the local loopback interface
// (localhost, 127.0.0.0/8, ::1) where plain http:// (e.g. Ollama / LM Studio) is safe.
func IsLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return addr.IsLoopback()
	}
	return false
}

// IsLoopbackEndpoint reports whether raw parses as an HTTP/HTTPS URL targeting a loopback host.
func IsLoopbackEndpoint(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && IsLoopbackHost(u.Hostname())
}

// VerifyCustomHTTPEndpoint validates a user-configured multimodal model base URL:
//   - Requires https:// for any remote host;
//   - Allows http:// ONLY for loopback hosts (127.0.0.1 / localhost / ::1) to support local Ollama / LM Studio;
//   - Forbids embedded credentials (userinfo), query parameters, fragments, and control characters.
func VerifyCustomHTTPEndpoint(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: custom_base_url is required", ErrDisallowedEndpoint)
	}
	if len(trimmed) > maxCustomURLLen {
		return "", fmt.Errorf("%w: custom_base_url exceeds %d bytes", ErrDisallowedEndpoint, maxCustomURLLen)
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f || r == '\n' || r == '\r' || r == '\t' {
			return "", fmt.Errorf("%w: custom_base_url contains control characters", ErrDisallowedEndpoint)
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: malformed custom_base_url", ErrDisallowedEndpoint)
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: custom_base_url userinfo credentials forbidden", ErrDisallowedEndpoint)
	}
	if u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: custom_base_url must not contain query or fragment", ErrDisallowedEndpoint)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", fmt.Errorf("%w: custom_base_url host is required", ErrDisallowedEndpoint)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !IsLoopbackHost(host) {
			return "", fmt.Errorf("%w: plain http:// is allowed only for localhost/127.0.0.1; use https:// for remote endpoints", ErrDisallowedEndpoint)
		}
	default:
		return "", fmt.Errorf("%w: custom_base_url scheme must be https (or http for localhost)", ErrDisallowedEndpoint)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

// VerifyOfficialWSSEndpoint strictly enforces wss://, default TLS port (no explicit custom port),
// no userinfo credentials, no query/fragment/ForceQuery delimiters, and canonical escaped paths
// matching either an exact verified shared host+path or a strict single-DNS-label workspace MaaS host+path.
func VerifyOfficialWSSEndpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: malformed url", ErrDisallowedEndpoint)
	}
	if u.Scheme != "wss" {
		return fmt.Errorf("%w: scheme is not wss", ErrDisallowedEndpoint)
	}
	if u.User != nil {
		return fmt.Errorf("%w: url userinfo credentials forbidden", ErrDisallowedEndpoint)
	}
	if u.Port() != "" {
		return fmt.Errorf("%w: custom ports forbidden on official endpoints", ErrDisallowedEndpoint)
	}
	if u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%w: base endpoint must not contain query or fragment", ErrDisallowedEndpoint)
	}
	host := strings.ToLower(u.Hostname())
	// Compare canonical EscapedPath() so percent-encoded separators (e.g. %2F, %2e) can never bypass path checks (Codex P2-05).
	escapedPath := u.EscapedPath()
	if wantPaths, ok := officialVerifiedHostPaths[host]; ok {
		for _, wantPath := range wantPaths {
			if escapedPath == wantPath && u.Path == wantPath {
				return nil
			}
		}
		return fmt.Errorf("%w: endpoint path is not in verified official allowlist", ErrDisallowedEndpoint)
	}
	for _, suffix := range []string{Qwen38HostSuffixCN, Qwen38HostSuffixIntl} {
		if strings.HasSuffix(host, suffix) && escapedPath == QwenRealtimePath && u.Path == QwenRealtimePath {
			label := strings.TrimSuffix(host, suffix)
			if ValidateWorkspaceDNSLabel(label) == nil {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: endpoint host is not in M1 official allowlist", ErrDisallowedEndpoint)
}

func validateShortIdentifier(field, val string, maxLen int, required bool) error {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		if required {
			return fmt.Errorf("%w: %s is required", ErrInvalidConfig, field)
		}
		return nil
	}
	if len(trimmed) > maxLen {
		return fmt.Errorf("%w: %s exceeds %d bytes", ErrInvalidConfig, field, maxLen)
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f || r == '\n' || r == '\r' || r == '\t' {
			return fmt.Errorf("%w: %s contains control characters", ErrInvalidConfig, field)
		}
	}
	return nil
}

// NormalizeShareSelection maps an explicit UI display selection into a strictly honest ShareConfig
// whose AuthorizedDisplayIDs is ALWAYS non-nil ([]string{} when empty, NEVER JSON null):
//   - 0 displays -> ShareDisabled + []string{} (fail-closed, stops sharing immediately)
//   - 1 display  -> SharePinnedDisplay + []string{id} (IncludeSecondaryTile=false)
//   - >=2 displays -> ShareExplicitDisplays + sorted unique []string{...} (IncludeSecondaryTile=true)
func NormalizeShareSelection(selectedIDs []string) ShareConfig {
	ids := normalizeUniqueIDs(selectedIDs)
	if ids == nil {
		ids = []string{}
	}
	switch len(ids) {
	case 0:
		return ShareConfig{
			DefaultShareMode:     domain.ShareDisabled,
			AuthorizedDisplayIDs: []string{},
			IncludeSecondaryTile: false,
		}
	case 1:
		return ShareConfig{
			DefaultShareMode:     domain.SharePinnedDisplay,
			AuthorizedDisplayIDs: ids,
			IncludeSecondaryTile: false,
		}
	default:
		return ShareConfig{
			DefaultShareMode:     domain.ShareExplicitDisplays,
			AuthorizedDisplayIDs: ids,
			IncludeSecondaryTile: true,
		}
	}
}

// ApplyDisplaySelection handles toggling one display checkbox in Settings while eliminating
// ShareFollowActive(nil) privilege escalation and SharePinnedDisplay silent-ignore bugs (Pi P0-2, ZCode P1-1):
//   - If cur is ShareFollowActive with nil AuthorizedDisplayIDs, toggling any display FIRST materializes
//     the currently visible displays into an explicit non-nil slice so unchecking a display NEVER keeps nil.
//   - Checking a 2nd+ display automatically migrates SharePinnedDisplay -> ShareExplicitDisplays.
//   - Unchecking the last remaining display returns ShareDisabled + []string{} and hasAuthorized=false.
func ApplyDisplaySelection(cur ShareConfig, visibleDisplayIDs []string, toggledID string, selected bool) (ShareConfig, bool) {
	target := strings.TrimSpace(toggledID)
	visible := normalizeUniqueIDs(visibleDisplayIDs)

	var current []string
	if cur.DefaultShareMode == domain.ShareFollowActive && cur.AuthorizedDisplayIDs == nil {
		current = slices.Clone(visible)
	} else {
		current = normalizeUniqueIDs(cur.AuthorizedDisplayIDs)
	}

	set := make(map[string]struct{}, len(current)+1)
	for _, id := range current {
		set[id] = struct{}{}
	}
	if target != "" {
		if selected {
			set[target] = struct{}{}
		} else {
			delete(set, target)
		}
	}

	nextIDs := make([]string, 0, len(set))
	for id := range set {
		nextIDs = append(nextIDs, id)
	}
	next := NormalizeShareSelection(nextIDs)
	return next, next.DefaultShareMode != domain.ShareDisabled && len(next.AuthorizedDisplayIDs) > 0
}

// ValidateAuthorizedDisplaysAgainstTopology intersects configured displays against the live OS topology
// so stale numeric display IDs are NEVER blindly inherited across restarts or hot-unplugs (Pi P1-7).
func ValidateAuthorizedDisplaysAgainstTopology(cfg ShareConfig, visibleDisplayIDs []string) (validIDs []string, missingIDs []string, hasAuthorized bool) {
	visible := make(map[string]struct{}, len(visibleDisplayIDs))
	for _, id := range normalizeUniqueIDs(visibleDisplayIDs) {
		visible[id] = struct{}{}
	}
	if cfg.DefaultShareMode == domain.ShareDisabled || len(visible) == 0 {
		return []string{}, normalizeUniqueIDs(cfg.AuthorizedDisplayIDs), false
	}
	if cfg.DefaultShareMode == domain.ShareFollowActive && cfg.AuthorizedDisplayIDs == nil {
		all := normalizeUniqueIDs(visibleDisplayIDs)
		return all, []string{}, len(all) > 0
	}
	validIDs = []string{}
	missingIDs = []string{}
	for _, id := range normalizeUniqueIDs(cfg.AuthorizedDisplayIDs) {
		if _, ok := visible[id]; ok {
			validIDs = append(validIDs, id)
		} else {
			missingIDs = append(missingIDs, id)
		}
	}
	if cfg.DefaultShareMode == domain.SharePinnedDisplay {
		return validIDs, missingIDs, len(validIDs) == 1 && len(missingIDs) == 0
	}
	if cfg.DefaultShareMode == domain.ShareExplicitDisplays {
		// Fail closed if ANY explicitly authorized display vanished so silent subset drift cannot occur (Pi P2-7).
		return validIDs, missingIDs, len(validIDs) > 0 && len(missingIDs) == 0
	}
	return validIDs, missingIDs, len(validIDs) > 0
}
