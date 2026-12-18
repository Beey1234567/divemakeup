package config

import (
	"bytes"
	"fmt"
	"math"
	"strings"
)

// validateV030Extensions validates all Phase 1 (v0.3.0) additive schema-v1 fields:
// Profile, ReasoningEffort, Decision OpenAI/Jev/VerifyMode, L2 Grounding, standalone STT/TTS Speech,
// Fallback, and Planner CLI Bridge (ADR-0006).
func (c Config) validateV030Extensions() error {
	switch c.Profile {
	case "", ProfileCustom, ProfileFreeCloud, ProfileLocalPrivacy, ProfileHybridValue, ProfileCloudFlagship, ProfileOfflineTutor:
	default:
		return fmt.Errorf("%w: unsupported profile %q", ErrInvalidConfig, c.Profile)
	}
	if err := validateReasoningEffort("provider.reasoning_effort", c.Provider.ReasoningEffort); err != nil {
		return err
	}
	if c.Provider.OpenRouterRealtime {
		return fmt.Errorf("%w: provider.openrouter_realtime transport is not yet enabled; use direct Gemini/OpenAI or Custom OpenRouter", ErrInvalidConfig)
	}
	if c.Provider.OpenAIResponsesWS {
		return fmt.Errorf("%w: provider.openai_responses_ws transport is not yet enabled; use OpenAI Realtime GA or Custom HTTP", ErrInvalidConfig)
	}
	if err := validateReasoningEffort("planner.reasoning_effort", c.Planner.ReasoningEffort); err != nil {
		return err
	}
	switch c.Planner.CLIBridge {
	case CLIBridgeNone, CLIBridgeCodex, CLIBridgeClaude:
	default:
		return fmt.Errorf("%w: unsupported planner.cli_bridge %q", ErrInvalidConfig, c.Planner.CLIBridge)
	}

	// Decision v0.3.0 extensions: VerifyMode, OpenAI /v1/decisions, TypeSafe Jev.
	switch c.Decision.VerifyMode {
	case "", VerifyModeOSOnly, VerifyModeOSThenVLM, VerifyModeDualBrainBlind:
	default:
		return fmt.Errorf("%w: unsupported decision.verify_mode %q", ErrInvalidConfig, c.Decision.VerifyMode)
	}
	decActive := c.Decision.EffectiveStrategy() != DecisionStrategyLocalOnly
	if err := validateShortIdentifier("decision.openai_model", c.Decision.OpenAIModel, maxModelNameLen, decActive && c.Decision.EffectiveBackend() == DecisionBackendOpenAI); err != nil {
		return err
	}
	if (decActive && c.Decision.EffectiveBackend() == DecisionBackendOpenAI) || strings.TrimSpace(c.Decision.OpenAIURL) != "" {
		if _, err := VerifyCustomHTTPEndpoint(c.Decision.OpenAIURL); err != nil {
			return fmt.Errorf("%w: decision.openai_base_url: %v", ErrDisallowedEndpoint, err)
		}
	}
	if err := validateShortIdentifier("decision.jev_model", c.Decision.JevModel, maxModelNameLen, decActive && c.Decision.EffectiveBackend() == DecisionBackendJev); err != nil {
		return err
	}
	if (decActive && c.Decision.EffectiveBackend() == DecisionBackendJev) || strings.TrimSpace(c.Decision.JevURL) != "" {
		if _, err := VerifyCustomHTTPEndpoint(c.Decision.JevURL); err != nil {
			return fmt.Errorf("%w: decision.jev_base_url: %v", ErrDisallowedEndpoint, err)
		}
	}

	// L2 Grounding tier validation (Pi P1-8: reject ax_only before Phase 2 native AX lands so we never silently leak frames).
	switch c.Grounding.Mode {
	case "", GroundingModeVLMOnly, GroundingModeAXThenVLM:
	case GroundingModeAXOnly:
		if !AXGroundingSupported {
			return fmt.Errorf("%w: grounding.mode ax_only requires native AX/UIA support (available in v0.3.1+); use vlm_only or ax_then_vlm", ErrInvalidConfig)
		}
	default:
		return fmt.Errorf("%w: unsupported grounding.mode %q", ErrInvalidConfig, c.Grounding.Mode)
	}
	switch c.Grounding.Protocol {
	case "", CustomProtocolOpenAI, CustomProtocolOpenAIResponses, CustomProtocolAnthropic:
	default:
		return fmt.Errorf("%w: unsupported grounding.protocol %q", ErrInvalidConfig, c.Grounding.Protocol)
	}
	if err := validateShortIdentifier("grounding.model", c.Grounding.Model, maxModelNameLen, c.Grounding.Enabled && c.Grounding.EffectiveMode() != GroundingModeAXOnly); err != nil {
		return err
	}
	if c.Grounding.Enabled || strings.TrimSpace(c.Grounding.BaseURL) != "" {
		if _, err := VerifyCustomHTTPEndpoint(c.Grounding.BaseURL); err != nil {
			return fmt.Errorf("%w: grounding.base_url: %v", ErrDisallowedEndpoint, err)
		}
	}

	// Standalone Speech (STT / TTS) + Realtime voice/VAD validation.
	switch c.Speech.STTProvider {
	case "", SpeechSTTNone, SpeechSTTOpenAICompat, SpeechSTTLocalWhisper:
	default:
		return fmt.Errorf("%w: unsupported speech.stt_provider %q", ErrInvalidConfig, c.Speech.STTProvider)
	}
	if c.Speech.STTEnabled {
		if c.Speech.EffectiveSTTProvider() == SpeechSTTNone {
			return fmt.Errorf("%w: speech.stt_provider must be selected when stt_enabled is true", ErrInvalidConfig)
		}
		if _, err := VerifyCustomHTTPEndpoint(c.Speech.STTBaseURL); err != nil {
			return fmt.Errorf("%w: speech.stt_base_url: %v", ErrDisallowedEndpoint, err)
		}
		if c.Speech.EffectiveSTTProvider() == SpeechSTTLocalWhisper && !IsLoopbackEndpoint(c.Speech.STTBaseURL) {
			return fmt.Errorf("%w: speech.stt_base_url for local_whisper must target loopback (127.0.0.1/localhost)", ErrDisallowedEndpoint)
		}
	} else if strings.TrimSpace(c.Speech.STTBaseURL) != "" {
		if _, err := VerifyCustomHTTPEndpoint(c.Speech.STTBaseURL); err != nil {
			return fmt.Errorf("%w: speech.stt_base_url: %v", ErrDisallowedEndpoint, err)
		}
	}
	if err := validateShortIdentifier("speech.stt_model", c.Speech.STTModel, maxModelNameLen, c.Speech.STTEnabled); err != nil {
		return err
	}
	if c.Speech.SpeculativePrestart < 0 || c.Speech.SpeculativePrestart > 1000 {
		return fmt.Errorf("%w: speech.speculative_prestart_ms must be in [0, 1000]", ErrInvalidConfig)
	}

	switch c.Speech.TTSProvider {
	case "", SpeechTTSNone, SpeechTTSOpenAICompat, SpeechTTSLocalHTTP:
	default:
		return fmt.Errorf("%w: unsupported speech.tts_provider %q", ErrInvalidConfig, c.Speech.TTSProvider)
	}
	if c.Speech.TTSEnabled {
		if c.Speech.EffectiveTTSProvider() == SpeechTTSNone {
			return fmt.Errorf("%w: speech.tts_provider must be selected when tts_enabled is true", ErrInvalidConfig)
		}
		if _, err := VerifyCustomHTTPEndpoint(c.Speech.TTSBaseURL); err != nil {
			return fmt.Errorf("%w: speech.tts_base_url: %v", ErrDisallowedEndpoint, err)
		}
		if c.Speech.EffectiveTTSProvider() == SpeechTTSLocalHTTP && !IsLoopbackEndpoint(c.Speech.TTSBaseURL) {
			return fmt.Errorf("%w: speech.tts_base_url for local_http must target loopback (127.0.0.1/localhost)", ErrDisallowedEndpoint)
		}
	} else if strings.TrimSpace(c.Speech.TTSBaseURL) != "" {
		if _, err := VerifyCustomHTTPEndpoint(c.Speech.TTSBaseURL); err != nil {
			return fmt.Errorf("%w: speech.tts_base_url: %v", ErrDisallowedEndpoint, err)
		}
	}
	if err := validateShortIdentifier("speech.tts_model", c.Speech.TTSModel, maxModelNameLen, c.Speech.TTSEnabled); err != nil {
		return err
	}
	if err := validateShortIdentifier("speech.tts_voice", c.Speech.TTSVoice, 64, false); err != nil {
		return err
	}
	if err := validateShortIdentifier("speech.realtime_voice", c.Speech.RealtimeVoice, 64, false); err != nil {
		return err
	}
	if c.Speech.TTSSpeed != 0 && (math.IsNaN(c.Speech.TTSSpeed) || math.IsInf(c.Speech.TTSSpeed, 0) || c.Speech.TTSSpeed < 0.25 || c.Speech.TTSSpeed > 4.0) {
		return fmt.Errorf("%w: speech.tts_speed must be in [0.25, 4.0]", ErrInvalidConfig)
	}
	if c.Speech.ServerVADSilenceMS != 0 && (c.Speech.ServerVADSilenceMS < 100 || c.Speech.ServerVADSilenceMS > 3000) {
		return fmt.Errorf("%w: speech.server_vad_silence_ms must be in [100, 3000]", ErrInvalidConfig)
	}

	// Fallback validation.
	switch c.Fallback.FallbackProvider {
	case "", ProviderMock, ProviderQwen, ProviderGemini, ProviderOpenAI, ProviderDoubao, ProviderCustom:
	default:
		return fmt.Errorf("%w: unsupported fallback.fallback_provider %q", ErrInvalidConfig, c.Fallback.FallbackProvider)
	}
	if c.Fallback.MaxRetries < 0 || c.Fallback.MaxRetries > 5 {
		return fmt.Errorf("%w: fallback.max_retries must be in [0, 5]", ErrInvalidConfig)
	}
	return nil
}

func validateReasoningEffort(field, v string) error {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "none", "low", "medium", "high":
		return nil
	default:
		return fmt.Errorf("%w: unsupported %s %q", ErrInvalidConfig, field, v)
	}
}

// EffectiveMode returns the normalized L2 grounding mode (default vlm_only).
func (g GroundingConfig) EffectiveMode() GroundingMode {
	switch g.Mode {
	case GroundingModeVLMOnly, GroundingModeAXThenVLM, GroundingModeAXOnly:
		return g.Mode
	default:
		return GroundingModeVLMOnly
	}
}

// KeyOptional reports whether the L2 grounding endpoint targets loopback (Ollama / MLX / local sidecar).
func (g GroundingConfig) KeyOptional() bool {
	return IsLoopbackEndpoint(g.BaseURL)
}

// EffectiveSTTProvider returns the normalized standalone STT backend.
func (s SpeechConfig) EffectiveSTTProvider() SpeechSTTProvider {
	switch s.STTProvider {
	case SpeechSTTOpenAICompat, SpeechSTTLocalWhisper:
		return s.STTProvider
	default:
		return SpeechSTTNone
	}
}

// EffectiveTTSProvider returns the normalized standalone TTS backend.
func (s SpeechConfig) EffectiveTTSProvider() SpeechTTSProvider {
	switch s.TTSProvider {
	case SpeechTTSOpenAICompat, SpeechTTSLocalHTTP:
		return s.TTSProvider
	default:
		return SpeechTTSNone
	}
}

// CanTranscribeAudio reports whether standalone STT is enabled and configured to unlock voice input
// for non-Realtime custom HTTP models (DeepSeek / Claude / OpenRouter / Ollama).
func (s SpeechConfig) CanTranscribeAudio() bool {
	return s.STTEnabled && s.EffectiveSTTProvider() != SpeechSTTNone && strings.TrimSpace(s.STTBaseURL) != ""
}

// ApplyProfile mutates a copy of Config to match one of the 4 one-click multi-tier profiles
// while preserving the user's Share, Privacy, Budget, and UI preferences untouched.
func ApplyProfile(base Config, id ProfileID) Config {
	cfg := base.Clone()
	cfg.Profile = id
	switch id {
	case ProfileFreeCloud:
		cfg.Provider.Active = ProviderCustom
		cfg.Provider.CustomProtocol = CustomProtocolOpenAI
		cfg.Provider.CustomBaseURL = "https://generativelanguage.googleapis.com/v1beta/openai"
		cfg.Provider.CustomModel = "gemini-3.8-flash"
		cfg.Provider.DisableThinking = false
		cfg.Decision.Strategy = DecisionStrategyLocalFirst
		cfg.Decision.Backend = DecisionBackendStructured
		cfg.Decision.VerifyMode = VerifyModeOSOnly
		cfg.Decision.StructuredURL = "https://generativelanguage.googleapis.com/v1beta/openai"
		cfg.Decision.StructuredModel = "gemini-3.5-flash-lite"
		cfg.Grounding.Enabled = false
		cfg.Speech.STTEnabled = false
		cfg.Speech.TTSEnabled = false
		cfg.Planner.Enabled = false
		cfg.Fallback.Enabled = false
	case ProfileLocalPrivacy:
		cfg.Provider.Active = ProviderCustom
		cfg.Provider.CustomProtocol = CustomProtocolOpenAI
		cfg.Provider.CustomBaseURL = "http://127.0.0.1:11434/v1"
		cfg.Provider.CustomModel = DefaultOllamaVisionModel
		cfg.Provider.DisableThinking = true
		cfg.Provider.AllowOllamaRemote = false
		cfg.Decision.Strategy = DecisionStrategyLocalFirst
		cfg.Decision.Backend = DecisionBackendLocal
		cfg.Decision.VerifyMode = VerifyModeOSOnly
		cfg.Grounding.Enabled = true
		cfg.Grounding.Mode = GroundingModeVLMOnly
		cfg.Grounding.BaseURL = "http://127.0.0.1:11434/v1"
		cfg.Grounding.Model = DefaultOllamaVisionModel
		cfg.Speech.STTEnabled = true
		cfg.Speech.STTProvider = SpeechSTTLocalWhisper
		cfg.Speech.STTBaseURL = DefaultSTTBaseURL
		cfg.Speech.STTModel = DefaultSTTModel
		cfg.Speech.TTSEnabled = false
		cfg.Speech.TTSProvider = SpeechTTSNone
		cfg.Planner.Enabled = true
		cfg.Planner.Protocol = CustomProtocolOpenAI
		cfg.Planner.BaseURL = "http://127.0.0.1:11434/v1"
		cfg.Planner.Model = DefaultOllamaPlannerModel
		cfg.Planner.DisableThinking = true
		cfg.Fallback.Enabled = false
	case ProfileHybridValue:
		cfg.Provider.Active = ProviderQwen
		cfg.Provider.QwenModel = DefaultQwenModel
		cfg.Decision.Strategy = DecisionStrategyHybrid
		cfg.Decision.Backend = DecisionBackendStructured
		cfg.Decision.VerifyMode = VerifyModeOSThenVLM
		cfg.Decision.StructuredURL = DefaultDecisionStructuredURL
		cfg.Decision.StructuredModel = DefaultDecisionStructuredModel
		cfg.Planner.Enabled = true
		cfg.Planner.Protocol = CustomProtocolOpenAI
		cfg.Planner.BaseURL = DefaultPlannerBaseURL
		cfg.Planner.Model = DefaultPlannerModel
		cfg.Fallback.Enabled = true
		cfg.Fallback.FallbackProvider = ProviderCustom
		cfg.Fallback.MaxRetries = 2
	case ProfileCloudFlagship:
		cfg.Provider.Active = ProviderOpenAI
		cfg.Provider.OpenAIModel = DefaultOpenAIModel
		cfg.Provider.OpenRouterRealtime = false
		cfg.Decision.Strategy = DecisionStrategyHybrid
		cfg.Decision.Backend = DecisionBackendOpenAI
		cfg.Decision.VerifyMode = VerifyModeDualBrainBlind
		cfg.Decision.OpenAIURL = DefaultDecisionOpenAIURL
		cfg.Decision.OpenAIModel = DefaultDecisionOpenAIModel
		cfg.Planner.Enabled = true
		cfg.Planner.Protocol = CustomProtocolAnthropic
		cfg.Planner.BaseURL = "https://api.anthropic.com/v1"
		cfg.Planner.Model = "claude-sonnet-5-5"
		cfg.Fallback.Enabled = true
		cfg.Fallback.FallbackProvider = ProviderGemini
		cfg.Fallback.MaxRetries = 2
	case ProfileOfflineTutor:
		cfg.Provider.Active = ProviderMock
		cfg.Decision.Strategy = DecisionStrategyLocalOnly
		cfg.Decision.Backend = DecisionBackendLocal
		cfg.Decision.VerifyMode = VerifyModeOSOnly
		cfg.Grounding.Enabled = false
		cfg.Speech.STTEnabled = false
		cfg.Speech.TTSEnabled = false
		cfg.Planner.Enabled = false
		cfg.Fallback.Enabled = false
	}
	return cfg
}

// DetectProfile checks whether cfg's effective model, decision, grounding, speech, planner, and
// fallback fields exactly match one of the 4 built-in presets, returning "" (custom) if any field diverges.
func DetectProfile(cfg Config) ProfileID {
	for _, pid := range []ProfileID{
		ProfileOfflineTutor,
		ProfileFreeCloud,
		ProfileLocalPrivacy,
		ProfileHybridValue,
		ProfileCloudFlagship,
	} {
		expected := ApplyProfile(cfg, pid)
		if profileFieldsEqual(cfg, expected, pid) {
			return pid
		}
	}
	return ""
}

func profileFieldsEqual(a, b Config, pid ProfileID) bool {
	if a.Provider.Active != b.Provider.Active {
		return false
	}
	switch pid {
	case ProfileOfflineTutor:
		return a.Decision.EffectiveStrategy() == DecisionStrategyLocalOnly &&
			a.Decision.EffectiveBackend() == DecisionBackendLocal &&
			a.Decision.EffectiveVerifyMode() == VerifyModeOSOnly &&
			!a.Grounding.Enabled &&
			!a.Speech.STTEnabled &&
			!a.Speech.TTSEnabled &&
			!a.Planner.Enabled &&
			!a.Fallback.Enabled
	case ProfileFreeCloud:
		return a.Provider.EffectiveCustomProtocol() == b.Provider.EffectiveCustomProtocol() &&
			strings.EqualFold(strings.TrimRight(strings.TrimSpace(a.Provider.CustomBaseURL), "/"), strings.TrimRight(b.Provider.CustomBaseURL, "/")) &&
			strings.TrimSpace(a.Provider.CustomModel) == b.Provider.CustomModel &&
			a.Provider.DisableThinking == b.Provider.DisableThinking &&
			a.Decision.EffectiveStrategy() == DecisionStrategyLocalFirst &&
			a.Decision.EffectiveBackend() == DecisionBackendStructured &&
			a.Decision.EffectiveVerifyMode() == b.Decision.EffectiveVerifyMode() &&
			strings.EqualFold(strings.TrimRight(strings.TrimSpace(a.Decision.StructuredURL), "/"), strings.TrimRight(b.Decision.StructuredURL, "/")) &&
			strings.TrimSpace(a.Decision.StructuredModel) == b.Decision.StructuredModel &&
			!a.Grounding.Enabled &&
			!a.Speech.STTEnabled &&
			!a.Speech.TTSEnabled &&
			!a.Planner.Enabled &&
			!a.Fallback.Enabled
	case ProfileLocalPrivacy:
		return a.Provider.EffectiveCustomProtocol() == b.Provider.EffectiveCustomProtocol() &&
			strings.EqualFold(strings.TrimRight(strings.TrimSpace(a.Provider.CustomBaseURL), "/"), strings.TrimRight(b.Provider.CustomBaseURL, "/")) &&
			strings.TrimSpace(a.Provider.CustomModel) == b.Provider.CustomModel &&
			a.Provider.DisableThinking == b.Provider.DisableThinking &&
			a.Decision.EffectiveBackend() == DecisionBackendLocal &&
			a.Decision.EffectiveVerifyMode() == VerifyModeOSOnly &&
			a.Grounding.Enabled &&
			a.Grounding.EffectiveMode() == b.Grounding.EffectiveMode() &&
			strings.EqualFold(strings.TrimRight(strings.TrimSpace(a.Grounding.BaseURL), "/"), strings.TrimRight(b.Grounding.BaseURL, "/")) &&
			strings.TrimSpace(a.Grounding.Model) == b.Grounding.Model &&
			a.Speech.STTEnabled &&
			a.Speech.EffectiveSTTProvider() == SpeechSTTLocalWhisper &&
			IsLoopbackEndpoint(a.Speech.STTBaseURL) &&
			(!a.Speech.TTSEnabled || (a.Speech.EffectiveTTSProvider() == SpeechTTSLocalHTTP && IsLoopbackEndpoint(a.Speech.TTSBaseURL))) &&
			a.Planner.Enabled &&
			a.Planner.EffectiveProtocol() == b.Planner.EffectiveProtocol() &&
			strings.EqualFold(strings.TrimRight(strings.TrimSpace(a.Planner.BaseURL), "/"), strings.TrimRight(b.Planner.BaseURL, "/")) &&
			strings.TrimSpace(a.Planner.Model) == b.Planner.Model &&
			!a.Fallback.Enabled
	case ProfileHybridValue:
		return a.Provider.ActiveModel() == b.Provider.ActiveModel() &&
			a.Decision.EffectiveStrategy() == DecisionStrategyHybrid &&
			a.Decision.EffectiveBackend() == DecisionBackendStructured &&
			a.Decision.EffectiveVerifyMode() == VerifyModeOSThenVLM &&
			strings.EqualFold(strings.TrimRight(strings.TrimSpace(a.Decision.StructuredURL), "/"), strings.TrimRight(b.Decision.StructuredURL, "/")) &&
			strings.TrimSpace(a.Decision.StructuredModel) == b.Decision.StructuredModel &&
			a.Planner.Enabled &&
			a.Planner.EffectiveProtocol() == b.Planner.EffectiveProtocol() &&
			strings.EqualFold(strings.TrimRight(strings.TrimSpace(a.Planner.BaseURL), "/"), strings.TrimRight(b.Planner.BaseURL, "/")) &&
			strings.TrimSpace(a.Planner.Model) == b.Planner.Model
	case ProfileCloudFlagship:
		return a.Provider.ActiveModel() == b.Provider.ActiveModel() &&
			a.Decision.EffectiveStrategy() == DecisionStrategyHybrid &&
			a.Decision.EffectiveBackend() == DecisionBackendOpenAI &&
			a.Decision.EffectiveVerifyMode() == VerifyModeDualBrainBlind &&
			strings.EqualFold(strings.TrimRight(strings.TrimSpace(a.Decision.OpenAIURL), "/"), strings.TrimRight(b.Decision.OpenAIURL, "/")) &&
			strings.TrimSpace(a.Decision.OpenAIModel) == b.Decision.OpenAIModel &&
			a.Planner.Enabled &&
			a.Planner.EffectiveProtocol() == b.Planner.EffectiveProtocol() &&
			strings.EqualFold(strings.TrimRight(strings.TrimSpace(a.Planner.BaseURL), "/"), strings.TrimRight(b.Planner.BaseURL, "/")) &&
			strings.TrimSpace(a.Planner.Model) == b.Planner.Model
	default:
		return false
	}
}

// KeyPrefixMismatch reports an anti-footgun mismatch when a user pastes an API key belonging to a
// different vendor (e.g., Anthropic "sk-ant-" into OpenAI, or Google "AIza" into Qwen/OpenAI).
// Never includes any portion of the raw secret in its return values (Zero Secret Leakage).
type KeyPrefixMismatch struct {
	ExpectedVendor string
	DetectedVendor string
}

// CheckAPIKeyPrefix inspects only well-known public vendor key prefixes using byte slices
// (zero immutable Go string copies of raw secrets) and returns a non-nil KeyPrefixMismatch
// if the user clearly pasted the wrong provider's key.
func CheckAPIKeyPrefix(targetProvider string, rawKey []byte) *KeyPrefixMismatch {
	k := bytes.TrimSpace(rawKey)
	if len(k) == 0 {
		return nil
	}
	detected := ""
	switch {
	case bytes.HasPrefix(k, []byte("sk-ant-")):
		detected = "anthropic"
	case bytes.HasPrefix(k, []byte("sk-or-v1-")):
		detected = "openrouter"
	case bytes.HasPrefix(k, []byte("AIza")):
		detected = "google"
	case bytes.HasPrefix(k, []byte("sk-proj-")):
		detected = "openai"
	case bytes.HasPrefix(k, []byte("gsk_")):
		detected = "groq"
	}
	if detected == "" {
		return nil
	}
	want := strings.ToLower(strings.TrimSpace(targetProvider))
	switch want {
	case "openai", "openai_decisions":
		if detected != "openai" {
			return &KeyPrefixMismatch{ExpectedVendor: "openai", DetectedVendor: detected}
		}
	case "anthropic", "anthropic_compat":
		if detected != "anthropic" {
			return &KeyPrefixMismatch{ExpectedVendor: "anthropic", DetectedVendor: detected}
		}
	case "gemini", "google":
		if detected != "google" {
			return &KeyPrefixMismatch{ExpectedVendor: "google", DetectedVendor: detected}
		}
	case "qwen", "dashscope":
		if detected != "" {
			return &KeyPrefixMismatch{ExpectedVendor: "qwen", DetectedVendor: detected}
		}
	case "openrouter", "jev":
		if detected != "openrouter" {
			return &KeyPrefixMismatch{ExpectedVendor: "openrouter", DetectedVendor: detected}
		}
	case "groq":
		if detected != "groq" {
			return &KeyPrefixMismatch{ExpectedVendor: "groq", DetectedVendor: detected}
		}
	case "deepseek", "siliconflow":
		// Reject unambiguous foreign vendor prefixes (Anthropic/OpenRouter/Google/OpenAI-proj/Groq).
		return &KeyPrefixMismatch{ExpectedVendor: want, DetectedVendor: detected}
	}
	return nil
}
