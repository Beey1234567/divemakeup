package config

import (
	"net/url"
	"strings"
)

// CapabilityState explicitly distinguishes verified support, verified lack of support,
// and unverified/unknown status (never guessing unsupported features as supported).
type CapabilityState string

const (
	CapSupported   CapabilityState = "supported"
	CapUnsupported CapabilityState = "unsupported"
	CapUnknown     CapabilityState = "unknown"
)

// ModelCapabilityEntry records verified modality and tool-calling capabilities for a known model ID.
type ModelCapabilityEntry struct {
	ModelID         string          `json:"model_id"`
	Provider        ProviderID      `json:"provider"`
	AudioInOut      CapabilityState `json:"audio_in_out"`
	ScreenVision    CapabilityState `json:"screen_vision"`
	FunctionCalling CapabilityState `json:"function_calling"`
	TypedTextInput  CapabilityState `json:"typed_text_input"`
	RecommendedTier string          `json:"recommended_tier"`
	HarnessGuidance string          `json:"harness_guidance"`
	VideoFCWarning  string          `json:"video_fc_warning,omitempty"`
}

var knownModelCatalog = []ModelCapabilityEntry{
	{
		ModelID:         DefaultQwenModel,
		Provider:        ProviderQwen,
		AudioInOut:      CapSupported,
		ScreenVision:    CapSupported,
		FunctionCalling: CapSupported,
		TypedTextInput:  CapSupported,
		RecommendedTier: "primary_realtime",
		HarnessGuidance: "Recommended primary realtime executor for explicit short steps; keep clarification, multi-step decomposition, and post-verification in the harness.",
	},
	{
		ModelID:         DefaultGeminiModel,
		Provider:        ProviderGemini,
		AudioInOut:      CapSupported,
		ScreenVision:    CapSupported,
		FunctionCalling: CapSupported,
		TypedTextInput:  CapSupported,
		RecommendedTier: "primary_realtime",
		HarnessGuidance: "Recommended primary realtime executor with strong spoken barge-in recovery; pair with harness clarification & L3 planner for ambiguous or long-horizon tasks.",
	},
	{
		ModelID:         DefaultOpenAIModel,
		Provider:        ProviderOpenAI,
		AudioInOut:      CapSupported,
		ScreenVision:    CapSupported,
		FunctionCalling: CapSupported,
		TypedTextInput:  CapSupported,
		RecommendedTier: "candidate_realtime",
		HarnessGuidance: "Native WebSocket realtime adapter verified against wire contract tests; pair with harness clarification & post-verification.",
	},
	{
		ModelID:         "glm-realtime-flash",
		Provider:        ProviderCustom,
		AudioInOut:      CapSupported,
		ScreenVision:    CapSupported,
		FunctionCalling: CapUnsupported,
		TypedTextInput:  CapUnknown,
		RecommendedTier: "unsupported_video_fc",
		HarnessGuidance: "Do not use for tool-calling screen automation.",
		VideoFCWarning:  "GLM-Realtime Flash lacks Function Calling in video mode; use Qwen3.8-Omni, Gemini 4 Live, or OpenAI Realtime instead.",
	},
	{
		ModelID:         DefaultDoubaoModel,
		Provider:        ProviderDoubao,
		AudioInOut:      CapSupported,
		ScreenVision:    CapSupported,
		FunctionCalling: CapSupported,
		TypedTextInput:  CapSupported,
		RecommendedTier: "primary_realtime",
		HarnessGuidance: "Native Doubao-Seed-Realtime-1.0 (model 1.3.0.0) JSON V3 realtime adapter on wss://openspeech.bytedance.com/api/v3/realtime with separate X-Api-Key credential isolation.",
	},
	{
		ModelID:         "doubao-seed-realtime-1.0",
		Provider:        ProviderDoubao,
		AudioInOut:      CapSupported,
		ScreenVision:    CapSupported,
		FunctionCalling: CapSupported,
		TypedTextInput:  CapSupported,
		RecommendedTier: "primary_realtime",
		HarnessGuidance: "Alias for native Doubao-Seed-Realtime-1.0 (session.model 1.3.0.0) JSON V3 realtime adapter.",
	},
}

// LookupModelCapability returns known capability metadata for modelID (case-insensitive).
// Unknown models return an entry populated with CapUnknown (never falsely claiming support).
func LookupModelCapability(modelID string) (ModelCapabilityEntry, bool) {
	norm := strings.ToLower(strings.TrimSpace(modelID))
	for _, entry := range knownModelCatalog {
		if strings.ToLower(entry.ModelID) == norm {
			return entry, true
		}
	}
	if strings.Contains(norm, "glm-realtime") {
		for _, entry := range knownModelCatalog {
			if entry.ModelID == "glm-realtime-flash" {
				cp := entry
				cp.ModelID = strings.TrimSpace(modelID)
				return cp, true
			}
		}
	}
	return ModelCapabilityEntry{
		ModelID:         strings.TrimSpace(modelID),
		AudioInOut:      CapUnknown,
		ScreenVision:    CapUnknown,
		FunctionCalling: CapUnknown,
		TypedTextInput:  CapUnknown,
		RecommendedTier: "custom_unverified",
		HarnessGuidance: "Custom model capabilities are unverified; run connectivity probe and keep M1 Read-Only or Standard approval tier.",
	}, false
}

// KnownRealtimeCatalog returns a copy of all documented realtime model entries.
func KnownRealtimeCatalog() []ModelCapabilityEntry {
	out := make([]ModelCapabilityEntry, len(knownModelCatalog))
	copy(out, knownModelCatalog)
	return out
}

// FreeTierGuideURL returns the official Dive Makeup documentation page listing verified
// free-tier LLM API providers, quotas, and privacy caveats for the given language code.
func FreeTierGuideURL(lang string) string {
	switch NormalizeLanguageCode(lang) {
	case "zh", "zh-TW":
		return "https://dive.makeup/zh/docs/models/free-tiers"
	default:
		return "https://dive.makeup/docs/models/free-tiers"
	}
}

// DecisionPresetEntry describes a curated 2026 L1 fast-decision model preset (12+ verified options).
type DecisionPresetEntry struct {
	ID       string
	Label    string
	Backend  DecisionBackend
	BaseURL  string
	Model    string
	FreeTier bool
	Local    bool
}

var decisionPresets2026 = []DecisionPresetEntry{
	{ID: "gemini_dec2", Label: "Gemini Decision 2", Backend: DecisionBackendGemini, Model: DefaultDecisionGeminiModel},
	{ID: "openai_luna", Label: "OpenAI gpt-6-luna", Backend: DecisionBackendOpenAI, BaseURL: DefaultDecisionOpenAIURL, Model: DefaultDecisionOpenAIModel},
	{ID: "clef_flash", Label: "Cloudflare Clef Flash", Backend: DecisionBackendClef, Model: DefaultDecisionClefModel, FreeTier: true},
	{ID: "clef_2", Label: "Cloudflare Clef 2", Backend: DecisionBackendClef, Model: "@cf/cloudflare/clef-2", FreeTier: true},
	{ID: "openrouter_jev", Label: "OpenRouter TypeSafe Jev", Backend: DecisionBackendJev, BaseURL: DefaultDecisionJevURL, Model: DefaultDecisionJevModel},
	{ID: "deepseek_flash", Label: "DeepSeek Flash (V4.1)", Backend: DecisionBackendStructured, BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-flash"},
	{ID: "gemini_flash_lite", Label: "Gemini 3.5 Flash-Lite", Backend: DecisionBackendStructured, BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", Model: "gemini-3.5-flash-lite", FreeTier: true},
	{ID: "qwen38_flash", Label: "Qwen3.8 Flash", Backend: DecisionBackendStructured, BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", Model: "qwen3.8-flash", FreeTier: true},
	{ID: "groq_llama", Label: "Groq Llama 3.3 70B", Backend: DecisionBackendStructured, BaseURL: "https://api.groq.com/openai/v1", Model: "llama-3.3-70b-versatile", FreeTier: true},
	{ID: "siliconflow_qwen3vl", Label: "SiliconFlow Qwen3-VL", Backend: DecisionBackendStructured, BaseURL: "https://api.siliconflow.cn/v1", Model: "Qwen/Qwen3-VL-8B-Instruct", FreeTier: true},
	{ID: "openrouter_free", Label: "OpenRouter Free Router", Backend: DecisionBackendStructured, BaseURL: "https://openrouter.ai/api/v1", Model: "openrouter/free", FreeTier: true},
	{ID: "local_embedded", Label: "Local Qwen3-VL 4B", Backend: DecisionBackendStructured, BaseURL: "http://127.0.0.1:18492/v1", Model: "qwen3-vl:4b", Local: true},
	{ID: "local_ollama", Label: "Ollama Qwen3-VL 4B", Backend: DecisionBackendStructured, BaseURL: "http://127.0.0.1:11434/v1", Model: "qwen3-vl:4b", Local: true},
}

// DecisionPresets returns a copy of all verified 2026 L1 Decision model presets.
func DecisionPresets() []DecisionPresetEntry {
	out := make([]DecisionPresetEntry, len(decisionPresets2026))
	copy(out, decisionPresets2026)
	return out
}

func endpointHost(rawURL, defaultURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		u = strings.TrimSpace(defaultURL)
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

// MigrateDeprecatedModelIDs upgrades retired upstream model IDs (such as DeepSeek's retired
// deepseek-chat / deepseek-reasoner as of 2026-07-24) to their verified current equivalents
// ONLY when the configured endpoint targets the issuing official provider host, so custom
// gateways, proxies, and local servers that still serve legacy aliases are never broken.
func MigrateDeprecatedModelIDs(cfg Config) (Config, []string) {
	out := cfg.Clone()
	var notes []string
	upgrade := func(slot, rawURL, defaultURL, cur string) string {
		host := endpointHost(rawURL, defaultURL)
		switch strings.ToLower(strings.TrimSpace(cur)) {
		case "deepseek-chat":
			if host == "api.deepseek.com" {
				notes = append(notes, slot+": deepseek-chat -> deepseek-flash")
				return "deepseek-flash"
			}
		case "deepseek-reasoner":
			if host == "api.deepseek.com" {
				notes = append(notes, slot+": deepseek-reasoner -> deepseek-v4-pro")
				return "deepseek-v4-pro"
			}
		case "claude-sonnet-4-6":
			if host == "api.anthropic.com" {
				notes = append(notes, slot+": claude-sonnet-4-6 -> claude-sonnet-5-5")
				return "claude-sonnet-5-5"
			}
		}
		return cur
	}
	out.Provider.CustomModel = upgrade("provider.custom_model", out.Provider.CustomBaseURL, DefaultCustomBaseURL, out.Provider.CustomModel)
	out.Decision.StructuredModel = upgrade("decision.structured_model", out.Decision.StructuredURL, DefaultDecisionStructuredURL, out.Decision.StructuredModel)
	out.Planner.Model = upgrade("planner.model", out.Planner.BaseURL, DefaultPlannerBaseURL, out.Planner.Model)
	return out, notes
}
