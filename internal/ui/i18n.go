package ui

import (
	"strings"

	"github.com/web-casa/divemakeup/internal/config"
)

// Language selects the active UI localization or "system" (follow OS locale).
type Language string

const (
	LangSystem Language = "system"
	LangZH     Language = "zh"    // 简体中文 (zh-CN)
	LangEN     Language = "en"    // English
	LangZHTW   Language = "zh-TW" // 繁體中文
	LangJA     Language = "ja"    // 日本語
	LangDE     Language = "de"    // Deutsch
	LangKO     Language = "ko"    // 한국어
	LangES     Language = "es"    // Español
	LangFR     Language = "fr"    // Français
)

// LanguageOption pairs a persisted language preference token with its native label.
type LanguageOption struct {
	Code        Language
	NativeLabel string
}

// AllConcreteLanguages returns all 8 fully localized concrete UI languages in canonical display order.
func AllConcreteLanguages() []Language {
	return []Language{LangZH, LangEN, LangZHTW, LangJA, LangDE, LangKO, LangES, LangFR}
}

// SupportedLanguageOptions returns the 9 selectable options (Follow System + 8 native languages).
func SupportedLanguageOptions(c Copy) []LanguageOption {
	return []LanguageOption{
		{Code: LangSystem, NativeLabel: c.LangFollowSystemLabel},
		{Code: LangZH, NativeLabel: "简体中文"},
		{Code: LangEN, NativeLabel: "English"},
		{Code: LangZHTW, NativeLabel: "繁體中文"},
		{Code: LangJA, NativeLabel: "日本語"},
		{Code: LangDE, NativeLabel: "Deutsch"},
		{Code: LangKO, NativeLabel: "한국어"},
		{Code: LangES, NativeLabel: "Español"},
		{Code: LangFR, NativeLabel: "Français"},
	}
}

// NormalizeLanguagePref maps a config/CLI string to LangSystem or one of the 8 concrete languages,
// sharing config.NormalizeLanguageCode so config & UI layers accept identical BCP-47 tags (Astra R12).
func NormalizeLanguagePref(s string) Language {
	if code := config.NormalizeLanguageCode(s); code != "" {
		return Language(code)
	}
	return LangEN
}

// NormalizeLanguage maps a config/CLI string to a concrete supported Language (defaulting to LangZH
// when empty for legacy direct callers, or matching all 8 BCP-47 language tags cleanly).
func NormalizeLanguage(s string) Language {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return LangZH
	}
	pref := NormalizeLanguagePref(trimmed)
	if pref == LangSystem {
		return LangZH
	}
	return pref
}

// ResolveSystemLanguage picks the closest supported language from an ordered OS locale list
// (e.g. mygo.App.PreferredLanguages() + mygo.App.Locale()), falling back cleanly to LangEN.
func ResolveSystemLanguage(osLocales ...string) Language {
	for _, raw := range osLocales {
		norm := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(raw, "_", "-")))
		if idx := strings.IndexAny(norm, ".@"); idx >= 0 {
			norm = norm[:idx]
		}
		if norm == "" || norm == "c" || norm == "posix" || norm == "system" || norm == "auto" {
			continue
		}
		if code := config.NormalizeLanguageCode(norm); code != "" && code != "system" {
			return Language(code)
		}
	}
	return LangEN
}

// ResolveEffectiveLanguage turns a user preference (including LangSystem) into a concrete Language.
func ResolveEffectiveLanguage(pref Language, osLocales ...string) Language {
	p := NormalizeLanguagePref(string(pref))
	if p == LangSystem {
		return ResolveSystemLanguage(osLocales...)
	}
	return p
}

// Copy holds clean, concise, jargon-free localized strings for all 8 supported languages.
// Issue titles, summaries, and action labels live in internal/control/issues.go & issues_i18n.go.
type Copy struct {
	AppTitle           string
	ModeTutor          string
	ModeExec           string
	ModePaused         string
	ModeStopped        string
	ModeSafetyStop     string
	PTTIdle            string
	PTTListening       string
	ScopeActiveDisp    string
	ScopeSingleWinSoon string
	OpenInput          string
	StartLive          string
	Interrupt          string
	Stop               string
	MoreMenu           string
	OpenSettings       string
	OpenOnboarding     string
	OpenReplay         string
	HideLiveBar        string
	SwitchToExec       string
	SwitchToTutor      string
	ExecStarting       string
	ExecConsentPrompt  string
	ExecConsentConfirm string
	ExecConsentCancel  string
	SwitchLang         string
	MenuControlCenter  string
	MenuPermissions    string
	MenuSandboxes      string
	MenuReplay         string
	MenuHide           string
	MenuSwitchLang     string
	InputTitle         string
	InputHint          string
	Submit             string
	Cancel             string
	OverlayMarker      string
	TranscriptPrefix   string

	// Localized permission statuses
	PermGranted       string
	PermNeedsRestart  string
	PermDenied        string
	PermNotDetermined string
	PermNotRequired   string
	PermUnknown       string

	// Exec diagnostics
	ExecErrInputMonitoring string
	ExecErrAccessibility   string
	ExecErrOSPermissions   string
	ExecErrStoreLocked     string
	ExecErrUnsafeDBPath    string
	ExecErrTicketMissing   string
	ExecErrAuth            string
	ExecErrClosed          string
	ExecErrCleanup         string
	ExecErrEmergencyStop   string
	ExecErrGeneric         string

	// Unified Control Center (Settings)
	SettingsTitle               string
	NavGeneral                  string
	NavModels                   string
	NavScreenPerms              string
	NavVoice                    string
	NavPrivacyBudget            string
	NavPracticeReplay           string
	NavAbout                    string
	SettingsLangLabel           string
	LangFollowSystemLabel       string
	SettingsAppearanceLabel     string
	ThemeLightLabel             string
	ThemeDarkLabel              string
	ThemeSystemLabel            string
	SettingsLiveBarRow          string
	SettingsShowLiveBarBtn      string
	SettingsShortcutsSec        string
	ShortcutVoiceLabel          string
	ShortcutStopLabel           string
	ProviderQwenName            string
	ProviderQwenTag             string
	ProviderGeminiName          string
	ProviderGeminiTag           string
	ProviderOpenAIName          string
	ProviderOpenAITag           string
	ProviderCustomName          string
	ProviderCustomTag           string
	ProviderMockName            string
	ProviderMockTag             string
	ProviderOfflineNote         string
	CapabilityRealtimeAudio     string
	CapabilityScreenshotText    string
	RegionCNLabel               string
	RegionIntlLabel             string
	SettingsProviderSec         string
	SettingsProvider            string
	SettingsModelVersion        string
	SettingsQwenRegion          string
	SettingsWorkspaceID         string
	SettingsWorkspaceOptional   string
	SettingsCustomProtocol      string
	ProtocolOpenAILabel         string
	ProtocolAnthropicLabel      string
	SettingsCustomBaseURL       string
	SettingsCustomPresets       string
	PresetOllamaLabel           string
	SettingsKeyOptionalLoopback string
	SettingsTestConnBtn         string
	SettingsTestingConn         string
	SettingsTestConnOK          string
	SettingsTestConnFail        string

	// 3-Tier Model Sub-Tabs (Realtime / L1 Decision / L3 General Planner)
	ModelsSubRealtimeLabel    string
	ModelsSubDecisionLabel    string
	ModelsSubPlannerLabel     string
	DecisionStrategyLabel     string
	StrategyLocalOnlyLabel    string
	StrategyLocalFirstLabel   string
	StrategyHybridLabel       string
	DecisionLocalName         string
	DecisionGeminiName        string
	DecisionClefName          string
	DecisionStructuredName    string
	DecisionLocalNote         string
	DecisionGeminiKeyReuse    string
	DecisionClefAccountID     string
	PlannerEnableLabel        string
	PlannerEnableHint         string
	PresetDeepSeekR1Label     string
	SettingsAPIKey            string
	SettingsKeySaved          string
	SettingsKeyNotSet         string
	SettingsKeyEmpty          string
	SettingsSaveKey           string
	SettingsClearKey          string
	SettingsKeyNotice         string
	SettingsDisplaysSec       string
	SettingsNoDisplays        string
	SettingsNoDisplayWarn     string
	SettingsSystemSettingsBtn string
	DisplayPrimaryLabel       string
	DisplayExternalLabel      string
	SettingsAudioSec          string
	SettingsMicEnable         string
	SettingsHandsFree         string
	SettingsHandsFreeBadge    string
	SettingsOutputRoute       string
	RouteAutoLabel            string
	RouteHeadphonesLabel      string
	RouteSpeakerLabel         string
	SettingsToggleMaxSec      string
	SettingsPrivacySec        string
	SettingsProtectTerm       string
	SettingsHardFloor         string
	SettingsBudgetSec         string
	SettingsBudgetMin         string
	SettingsBudgetSoft        string
	SettingsBudgetHard        string
	SettingsReduceMotion      string
	SettingsSaveBtn           string
	SettingsSavedOK           string
	SettingsInvalidNum        string
	SettingsCloseBtn          string
	SettingsReplayCardTitle   string
	SettingsOpenReplayBtn     string

	// About Tab & Menus
	AboutTagline         string
	AboutVersionLabel    string
	AboutPlatformLabel   string
	AboutLicenseLabel    string
	AboutWebsiteLabel    string
	AboutVisitWebsiteBtn string
	AboutRepoLabel       string
	AboutOpenGitHubBtn   string
	AboutCleanRoomNote   string
	MenuEdit             string
	MenuWindow           string

	// Onboarding wizard
	OnbTitle               string
	OnbWelcomeHeading      string
	OnbWelcomeBody         string
	OnbValueReadOnly       string
	OnbValueOffline        string
	OnbValueInstantStop    string
	OnbStartBtn            string
	OnbBackBtn             string
	OnbPermHeading         string
	OnbPermBody            string
	OnbScreenStatus        string
	OnbMicStatus           string
	OnbOpenScreenBtn       string
	OnbOpenMicBtn          string
	OnbRecheckBtn          string
	OnbRestartBtn          string
	OnbSkipOfflineBtn      string
	OnbNextBtn             string
	OnbRecheckGranted      string
	OnbRecheckNeedsRestart string
	OnbRecheckStillDenied  string
	OnbMicRequestedHint    string
	OnbScreenRequestedHint string
	OnbProviderHeading     string
	OnbProviderBody        string
	OnbProviderReadyHint   string
	OnbConfigureBYOKBtn    string
	OnbSkipProviderBtn     string
	OnbPracticeHeading     string
	OnbPracticeBody        string
	OnbRunSandboxBtn       string
	OnbSandboxPassed       string
	OnbSandboxPending      string
	OnbSandboxWindowTitle  string
	OnbSandboxTargetLegend string
	OnbFinishHeading       string
	OnbFinishBody          string
	OnbResetGuideBtn       string
	OnbFinishBtn           string

	// Replay window
	ReplayTitle         string
	ReplayPrev          string
	ReplayNext          string
	ReplayReset         string
	ReplayClose         string
	ReplayNoSteps       string
	ReplayExclusionWarn string
	ReplayHiddenTitle   string
	ReplayHiddenDetail  string
	ReplayOfflineTitle  string
	ReplayBrokerUnavail string
	ReplayLoadFailed    string
	ReplayVerified      string
	ReplayUnverified    string

	// Tray & Dock menus
	TrayTooltip        string
	TrayShowLiveBar    string
	TrayHideLiveBar    string
	TrayStartLive      string
	TrayTogglePTT      string
	TrayInterrupt      string
	TrayStopSession    string
	TrayOpenSettings   string
	TrayOpenOnboarding string
	TrayOpenReplay     string
	TrayOpenAbout      string
	TrayQuit           string

	// Localized Settings & Connectivity Probe Errors (8 languages; Astra R13)
	ErrWorkspaceID        string
	ErrQwenRegion         string
	ErrPlainHTTP          string
	ErrClefAccountID      string
	ErrInvalidBaseURL     string
	ErrInvalidModelID     string
	ErrSecretMissing      string
	ErrAuthFailed         string
	ErrEndpointNotFound   string
	ErrRateLimited        string
	ErrTogglePTTBounds    string
	ErrSessionMinBounds   string
	ErrSoftCostExceeds    string
	ErrKeychainLocked     string
	ErrNetworkUnreachable string
	ErrProbeTimeout       string
	ErrGenericSettings    string
}

func copyFor(lang Language) Copy {
	switch lang {
	case LangZH:
		return copyZH()
	case LangEN:
		return copyEN()
	case LangZHTW:
		return copyZHTW()
	case LangJA:
		return copyJA()
	case LangDE:
		return copyDE()
	case LangKO:
		return copyKO()
	case LangES:
		return copyES()
	case LangFR:
		return copyFR()
	default:
		return copyEN()
	}
}

func copyEN() Copy {
	return Copy{
		AppTitle:           "Dive Makeup",
		ModeTutor:          "Tutor",
		ModeExec:           "Controlled Exec",
		ModePaused:         "Paused",
		ModeStopped:        "Stopped",
		ModeSafetyStop:     "Safety Paused",
		PTTIdle:            "Hold to Talk",
		PTTListening:       "Listening",
		ScopeActiveDisp:    "Pinned Display",
		ScopeSingleWinSoon: "Window",
		OpenInput:          "Ask",
		StartLive:          "Start Live",
		Interrupt:          "Pause Reply",
		Stop:               "Stop",
		MoreMenu:           "More",
		OpenSettings:       "Settings",
		OpenOnboarding:     "Guide",
		OpenReplay:         "Replay",
		HideLiveBar:        "Hide",
		SwitchToExec:       "Enable Exec…",
		SwitchToTutor:      "Back to Tutor",
		ExecStarting:       "Starting…",
		ExecConsentPrompt:  "Enable controlled execution with approval dialogs?",
		ExecConsentConfirm: "Confirm Exec",
		ExecConsentCancel:  "Cancel",
		SwitchLang:         "ZH",
		MenuControlCenter:  "Control Center",
		MenuPermissions:    "Screen & Permissions",
		MenuSandboxes:      "Practice Sandboxes",
		MenuReplay:         "Task Replay",
		MenuHide:           "Hide LiveBar",
		MenuSwitchLang:     "Switch to Chinese",
		InputTitle:         "Ask Dive Makeup",
		InputHint:          "Ask what you want AI to guide on screen…",
		Submit:             "Send",
		Cancel:             "Close",
		OverlayMarker:      "M0-SELF-POLLUTION-MARKER",
		TranscriptPrefix:   "AI",

		PermGranted:       "Granted",
		PermNeedsRestart:  "Restart Needed",
		PermDenied:        "Not Granted",
		PermNotDetermined: "Not Set",
		PermNotRequired:   "Ready",
		PermUnknown:       "Unknown",

		ExecErrInputMonitoring: "Grant macOS Input Monitoring in System Settings -> Privacy & Security, then retry.",
		ExecErrAccessibility:   "Grant macOS Accessibility in System Settings -> Privacy & Security, then retry.",
		ExecErrOSPermissions:   "Grant OS Input Monitoring & Accessibility permissions, then retry.",
		ExecErrStoreLocked:     "Another Dive Makeup instance holds the database lock.",
		ExecErrUnsafeDBPath:    "State directory contains an unsafe symlink and was rejected.",
		ExecErrTicketMissing:   "Execution failed: broker read ticket missing.",
		ExecErrAuth:            "Execution failed: broker authentication error.",
		ExecErrClosed:          "Broker disconnected — switched back to Tutor mode.",
		ExecErrCleanup:         "Cleanup unconfirmed — check broker process.",
		ExecErrEmergencyStop:   "Emergency stop unconfirmed — verify broker stopped.",
		ExecErrGeneric:         "Controlled execution unavailable — check permissions.",

		SettingsTitle:               "Dive Makeup Control Center",
		NavGeneral:                  "General",
		NavModels:                   "Models & Keys",
		NavScreenPerms:              "Screen & Permissions",
		NavVoice:                    "Voice",
		NavPrivacyBudget:            "Privacy & Budget",
		NavPracticeReplay:           "Practice & Replay",
		NavAbout:                    "About",
		SettingsLangLabel:           "Language",
		LangFollowSystemLabel:       "Follow System",
		SettingsAppearanceLabel:     "Appearance",
		ThemeLightLabel:             "Light",
		ThemeDarkLabel:              "Dark",
		ThemeSystemLabel:            "System",
		SettingsLiveBarRow:          "Floating LiveBar",
		SettingsShowLiveBarBtn:      "Show LiveBar",
		SettingsShortcutsSec:        "Global Shortcuts",
		ShortcutVoiceLabel:          "Toggle Voice Input",
		ShortcutStopLabel:           "Emergency Stop",
		ProviderQwenName:            "Qwen Realtime",
		ProviderQwenTag:             "Realtime Audio+Vision",
		ProviderGeminiName:          "Gemini Live",
		ProviderGeminiTag:           "Realtime Audio+Vision",
		ProviderOpenAIName:          "OpenAI Realtime",
		ProviderOpenAITag:           "Realtime Audio+Vision",
		ProviderCustomName:          "Custom Model",
		ProviderCustomTag:           "OpenAI / Claude / Ollama",
		ProviderMockName:            "Sandbox Simulator (No Key)",
		ProviderMockTag:             "Local Demo Only",
		ProviderOfflineNote:         "Runs local scripted demos only — does not call any real AI model or use API quota.",
		CapabilityRealtimeAudio:     "Native WebSocket · Live Voice & Vision",
		CapabilityScreenshotText:    "HTTP Multimodal · Screenshot + Text Vision",
		RegionCNLabel:               "China",
		RegionIntlLabel:             "Global",
		SettingsProviderSec:         "Models & Keys",
		SettingsProvider:            "Provider",
		SettingsModelVersion:        "Model Version",
		SettingsQwenRegion:          "Region",
		SettingsWorkspaceID:         "Workspace ID",
		SettingsWorkspaceOptional:   "Optional",
		SettingsCustomProtocol:      "API Protocol",
		ProtocolOpenAILabel:         "OpenAI Compat",
		ProtocolAnthropicLabel:      "Anthropic Compat",
		SettingsCustomBaseURL:       "Base URL",
		SettingsCustomPresets:       "Quick Presets",
		PresetOllamaLabel:           "Local Ollama",
		SettingsKeyOptionalLoopback: "Optional for local Ollama / LM Studio",
		SettingsTestConnBtn:         "Test Connection",
		SettingsTestingConn:         "Testing…",
		SettingsTestConnOK:          "Connected",
		SettingsTestConnFail:        "Connection failed",
		ModelsSubRealtimeLabel:      "Realtime",
		ModelsSubDecisionLabel:      "Decision (L1)",
		ModelsSubPlannerLabel:       "General LLM",
		DecisionStrategyLabel:       "Routing Strategy",
		StrategyLocalOnlyLabel:      "Local Only",
		StrategyLocalFirstLabel:     "Local First",
		StrategyHybridLabel:         "Hybrid (L0+L1)",
		DecisionLocalName:           "Local Rules (L0)",
		DecisionGeminiName:          "Gemini Decision 2",
		DecisionClefName:            "Cloudflare Clef",
		DecisionStructuredName:      "Fast Structured LLM",
		DecisionLocalNote:           "Deterministic local heuristics run in <1 ms with zero network calls and zero API cost.",
		DecisionGeminiKeyReuse:      "Leave empty to reuse your main Gemini Live API key automatically.",
		DecisionClefAccountID:       "Cloudflare Account ID",
		PlannerEnableLabel:          "Enable Independent General LLM (L3 Planner)",
		PlannerEnableHint:           "Handles multi-step planning, reasoning, and controlled execution (e.g. DeepSeek, Claude, GPT).",
		PresetDeepSeekR1Label:       "DeepSeek R1",
		SettingsAPIKey:              "API Key",
		SettingsKeySaved:            "Saved",
		SettingsKeyNotSet:           "Not Set",
		SettingsKeyEmpty:            "Enter an API key first.",
		SettingsSaveKey:             "Save",
		SettingsClearKey:            "Clear",
		SettingsKeyNotice:           "Stored securely in OS Keychain.",
		SettingsDisplaysSec:         "Authorized Displays",
		SettingsNoDisplays:          "No displays detected yet",
		SettingsNoDisplayWarn:       "Saved — select a display in Screen & Permissions before live tutoring.",
		SettingsSystemSettingsBtn:   "Settings",
		DisplayPrimaryLabel:         "Primary Display",
		DisplayExternalLabel:        "External Display",
		SettingsAudioSec:            "Voice",
		SettingsMicEnable:           "Enable Microphone",
		SettingsHandsFree:           "Hands-Free Voice",
		SettingsHandsFreeBadge:      "M2.5",
		SettingsOutputRoute:         "Audio Output",
		RouteAutoLabel:              "Auto",
		RouteHeadphonesLabel:        "Headphones",
		RouteSpeakerLabel:           "Speaker",
		SettingsToggleMaxSec:        "Max Voice Clip (sec)",
		SettingsPrivacySec:          "Privacy & Budget",
		SettingsProtectTerm:         "Protect Terminal Windows",
		SettingsHardFloor:           "Password managers, lock screens & secure inputs are always protected.",
		SettingsBudgetSec:           "Session Guardrails",
		SettingsBudgetMin:           "Max Min",
		SettingsBudgetSoft:          "Warn ($)",
		SettingsBudgetHard:          "Limit ($)",
		SettingsReduceMotion:        "Reduce Motion",
		SettingsSaveBtn:             "Save Changes",
		SettingsSavedOK:             "Changes saved",
		SettingsInvalidNum:          "Enter valid numbers for voice clip and budget limits.",
		SettingsCloseBtn:            "Close",
		SettingsReplayCardTitle:     "Task Replay",
		SettingsOpenReplayBtn:       "Open Replay",

		AboutTagline:         "Open-Source Cross-Platform Real-Time Visual Screen Companion",
		AboutVersionLabel:    "Version",
		AboutPlatformLabel:   "Platform",
		AboutLicenseLabel:    "License",
		AboutWebsiteLabel:    "Official Website",
		AboutVisitWebsiteBtn: "Visit dive.makeup",
		AboutRepoLabel:       "Source Code",
		AboutOpenGitHubBtn:   "Open GitHub",
		AboutCleanRoomNote:   "100% Clean-Room Apache-2.0 · Read-Only by Default · Keys Stored Only in OS Keychain.",
		MenuEdit:             "Edit",
		MenuWindow:           "Window",

		OnbTitle:               "Welcome to Dive Makeup",
		OnbWelcomeHeading:      "Real-Time Visual Screen Tutor",
		OnbWelcomeBody:         "Observes only the display you authorize and guides with crisp visual overlays.",
		OnbValueReadOnly:       "Read-Only Overlays",
		OnbValueOffline:        "Sandbox Simulator",
		OnbValueInstantStop:    "Instant Stop",
		OnbStartBtn:            "Get Started",
		OnbBackBtn:             "Back",
		OnbPermHeading:         "Enable Screen Recording",
		OnbPermBody:            "Used only to observe your authorized screen — never controls mouse or keyboard.",
		OnbScreenStatus:        "Screen Recording",
		OnbMicStatus:           "Microphone",
		OnbOpenScreenBtn:       "Open Settings",
		OnbOpenMicBtn:          "Authorize",
		OnbRecheckBtn:          "Recheck",
		OnbRestartBtn:          "Restart to Apply",
		OnbSkipOfflineBtn:      "Try Sandbox First",
		OnbNextBtn:             "Continue",
		OnbRecheckGranted:      "Screen Recording is granted — click Continue.",
		OnbRecheckNeedsRestart: "Enabled in macOS Settings? Click Restart to Apply.",
		OnbRecheckStillDenied:  "Still not granted — enable Dive Makeup in System Settings.",
		OnbMicRequestedHint:    "Microphone prompt sent — allow access or enable in System Settings.",
		OnbScreenRequestedHint: "Opened Screen Recording settings — toggle Dive Makeup, then restart.",
		OnbProviderHeading:     "Connect Your AI Model",
		OnbProviderBody:        "Configure Qwen, Gemini, OpenAI, or any custom model in Control Center, or try the sandbox simulator.",
		OnbProviderReadyHint:   "Model and API key are ready.",
		OnbConfigureBYOKBtn:    "Open Models & Keys",
		OnbSkipProviderBtn:     "Use Sandbox Simulator",
		OnbPracticeHeading:     "Try the Built-in Sandbox",
		OnbPracticeBody:        "Test live screen annotations risk-free with built-in interactive scenes.",
		OnbRunSandboxBtn:       "Try Now",
		OnbSandboxPassed:       "Completed",
		OnbSandboxPending:      "Ready",
		OnbSandboxWindowTitle:  "Dive Makeup · Practice Sandbox",
		OnbSandboxTargetLegend: "Live vector annotations drawn directly over the practice workspace.",
		OnbFinishHeading:       "You're Ready",
		OnbFinishBody:          "Use the floating LiveBar or global shortcuts anytime.",
		OnbResetGuideBtn:       "Restart Guide",
		OnbFinishBtn:           "Start Using Dive Makeup",

		ReplayTitle:         "Task Replay",
		ReplayPrev:          "Prev",
		ReplayNext:          "Next",
		ReplayReset:         "Reset",
		ReplayClose:         "Close",
		ReplayNoSteps:       "No steps recorded yet",
		ReplayExclusionWarn: "Capture exclusion unverified — screen sharing paused",
		ReplayHiddenTitle:   "Replay (Hidden)",
		ReplayHiddenDetail:  "Replay hidden while capture exclusion is unverified",
		ReplayOfflineTitle:  "Sandbox Simulator Replay",
		ReplayBrokerUnavail: "Replay Unavailable",
		ReplayLoadFailed:    "Failed to Load Steps",
		ReplayVerified:      "verified",
		ReplayUnverified:    "unverified",

		TrayTooltip:           "Dive Makeup",
		TrayShowLiveBar:       "Show LiveBar",
		TrayHideLiveBar:       "Hide LiveBar",
		TrayStartLive:         "Start Live Tutor",
		TrayTogglePTT:         "Toggle Voice Input",
		TrayInterrupt:         "Pause Reply",
		TrayStopSession:       "Stop Session",
		TrayOpenSettings:      "Control Center…",
		TrayOpenOnboarding:    "Setup Guide…",
		TrayOpenReplay:        "Task Replay…",
		TrayOpenAbout:         "About Dive Makeup…",
		TrayQuit:              "Quit Dive Makeup",
		ErrWorkspaceID:        "Workspace ID may contain only letters, digits, and hyphens, or stay empty.",
		ErrQwenRegion:         "Selected region is unsupported for Qwen Realtime — choose China or Global.",
		ErrPlainHTTP:          "Remote endpoints must use https://; http:// is allowed only for local localhost/127.0.0.1.",
		ErrClefAccountID:      "Enter a valid 32-character hexadecimal Cloudflare Account ID.",
		ErrInvalidBaseURL:     "Enter a valid Base URL (https://... or http://127.0.0.1:...).",
		ErrInvalidModelID:     "Enter a valid model version ID.",
		ErrSecretMissing:      "Enter or save an API key first.",
		ErrAuthFailed:         "Authentication rejected (401/403) — check your API key and permissions.",
		ErrEndpointNotFound:   "Endpoint or model not found (404) — verify Base URL and Model ID.",
		ErrRateLimited:        "Upstream rate-limited (429) — retry shortly.",
		ErrTogglePTTBounds:    "Max voice clip length must be between 5 and 120 seconds.",
		ErrSessionMinBounds:   "Max session duration must be between 1 and 480 minutes.",
		ErrSoftCostExceeds:    "Cost warning threshold cannot exceed the hard limit.",
		ErrKeychainLocked:     "OS credential store is locked — unlock Keychain / Credential Manager and retry.",
		ErrNetworkUnreachable: "Network unreachable or TLS handshake failed — check endpoint and connectivity.",
		ErrProbeTimeout:       "Request timed out — check network latency or endpoint responsiveness.",
		ErrGenericSettings:    "Configuration validation or connection check failed — verify settings and retry.",
	}
}

func copyZH() Copy {
	return Copy{
		AppTitle:           "Dive Makeup",
		ModeTutor:          "教学模式",
		ModeExec:           "受控执行",
		ModePaused:         "已暂停",
		ModeStopped:        "已停止",
		ModeSafetyStop:     "安全已暂停",
		PTTIdle:            "按住说话",
		PTTListening:       "聆听中",
		ScopeActiveDisp:    "当前屏幕",
		ScopeSingleWinSoon: "单窗",
		OpenInput:          "提问",
		StartLive:          "开始教学",
		Interrupt:          "打断回答",
		Stop:               "停止",
		MoreMenu:           "更多",
		OpenSettings:       "设置",
		OpenOnboarding:     "引导",
		OpenReplay:         "回放",
		HideLiveBar:        "隐藏",
		SwitchToExec:       "开启受控执行…",
		SwitchToTutor:      "切回只读教学",
		ExecStarting:       "启动中…",
		ExecConsentPrompt:  "将启用受控执行（每步操作均需独立审批确认），确定开启？",
		ExecConsentConfirm: "确认开启",
		ExecConsentCancel:  "取消",
		SwitchLang:         "EN",
		MenuControlCenter:  "控制中心与设置",
		MenuPermissions:    "屏幕与权限",
		MenuSandboxes:      "练习沙盒",
		MenuReplay:         "任务回放",
		MenuHide:           "隐藏悬浮条",
		MenuSwitchLang:     "Switch to English",
		InputTitle:         "向 Dive Makeup 提问",
		InputHint:          "输入你想让 AI 指引的操作…",
		Submit:             "发送",
		Cancel:             "关闭",
		OverlayMarker:      "M0-SELF-POLLUTION-MARKER",
		TranscriptPrefix:   "AI",

		PermGranted:       "已授权",
		PermNeedsRestart:  "需重启生效",
		PermDenied:        "未授权",
		PermNotDetermined: "未授权",
		PermNotRequired:   "已就绪",
		PermUnknown:       "未检测",

		ExecErrInputMonitoring: "请在「系统设置 → 隐私与安全性 → 输入监控」开启 Dive Makeup 后重试。",
		ExecErrAccessibility:   "请在「系统设置 → 隐私与安全性 → 辅助功能」开启 Dive Makeup 后重试。",
		ExecErrOSPermissions:   "请先授予系统「输入监控」与「辅助功能」权限后重试。",
		ExecErrStoreLocked:     "另一个 Dive Makeup 实例正在使用本地任务库。",
		ExecErrUnsafeDBPath:    "数据目录包含不安全的符号链接，已拒绝启动。",
		ExecErrTicketMissing:   "启动失败：缺少后台只读票据。",
		ExecErrAuth:            "启动失败：后台双向身份校验未通过。",
		ExecErrClosed:          "后台执行连接已断开，已切回教学模式。",
		ExecErrCleanup:         "停止清理未确认，请检查后台状态。",
		ExecErrEmergencyStop:   "紧急停止未收到确认，请检查后台进程。",
		ExecErrGeneric:         "受控执行暂不可用，请检查系统权限。",

		SettingsTitle:               "Dive Makeup 控制中心",
		NavGeneral:                  "通用",
		NavModels:                   "模型与密钥",
		NavScreenPerms:              "屏幕与权限",
		NavVoice:                    "语音",
		NavPrivacyBudget:            "隐私与预算",
		NavPracticeReplay:           "练习与回放",
		NavAbout:                    "关于",
		SettingsLangLabel:           "界面语言",
		LangFollowSystemLabel:       "跟随系统",
		SettingsAppearanceLabel:     "外观主题",
		ThemeLightLabel:             "浅色",
		ThemeDarkLabel:              "深色",
		ThemeSystemLabel:            "跟随系统",
		SettingsLiveBarRow:          "悬浮控制条",
		SettingsShowLiveBarBtn:      "显示悬浮条",
		SettingsShortcutsSec:        "全局快捷键",
		ShortcutVoiceLabel:          "切换语音输入",
		ShortcutStopLabel:           "紧急停止",
		ProviderQwenName:            "通义千问",
		ProviderQwenTag:             "实时音视频",
		ProviderGeminiName:          "Gemini Live",
		ProviderGeminiTag:           "实时音视频",
		ProviderOpenAIName:          "OpenAI Realtime",
		ProviderOpenAITag:           "实时音视频",
		ProviderCustomName:          "自定义模型",
		ProviderCustomTag:           "OpenAI / Claude / Ollama",
		ProviderMockName:            "内置沙盒模拟（免密钥）",
		ProviderMockTag:             "本地演示",
		ProviderOfflineNote:         "此模式仅在本地离线演示屏幕标注与交互，不会调用真实 AI 模型，也不消耗额度。",
		CapabilityRealtimeAudio:     "原生 WebSocket · 实时语音 + 视觉",
		CapabilityScreenshotText:    "HTTP 多模态 · 截图 + 文字问答与标注",
		RegionCNLabel:               "中国内地",
		RegionIntlLabel:             "国际 / 新加坡",
		SettingsProviderSec:         "模型与密钥",
		SettingsProvider:            "模型提供方",
		SettingsModelVersion:        "模型版本 ID",
		SettingsQwenRegion:          "服务区域",
		SettingsWorkspaceID:         "工作区 ID",
		SettingsWorkspaceOptional:   "选填",
		SettingsCustomProtocol:      "接口协议",
		ProtocolOpenAILabel:         "OpenAI 兼容",
		ProtocolAnthropicLabel:      "Anthropic 兼容",
		SettingsCustomBaseURL:       "接口地址 (Base URL)",
		SettingsCustomPresets:       "快捷预设",
		PresetOllamaLabel:           "Ollama 本地",
		SettingsKeyOptionalLoopback: "本地 Ollama / LM Studio 可留空",
		SettingsTestConnBtn:         "测试连通性",
		SettingsTestingConn:         "测试中…",
		SettingsTestConnOK:          "连通成功",
		SettingsTestConnFail:        "连通失败",
		ModelsSubRealtimeLabel:      "实时对话",
		ModelsSubDecisionLabel:      "决策模型",
		ModelsSubPlannerLabel:       "通用大模型",
		DecisionStrategyLabel:       "路由策略",
		StrategyLocalOnlyLabel:      "仅本地规则",
		StrategyLocalFirstLabel:     "本地优先",
		StrategyHybridLabel:         "混合智能",
		DecisionLocalName:           "本地规则 (L0)",
		DecisionGeminiName:          "Gemini Decision 2",
		DecisionClefName:            "Cloudflare Clef",
		DecisionStructuredName:      "快速结构化模型",
		DecisionLocalNote:           "确定性本地规则在 1 毫秒内完成状态与风险判断，零网络请求、零费用。",
		DecisionGeminiKeyReuse:      "留空将自动复用主 Gemini Live 密钥，也可单独保存。",
		DecisionClefAccountID:       "Cloudflare Account ID",
		PlannerEnableLabel:          "启用独立通用规划大模型 (L3)",
		PlannerEnableHint:           "用于复杂多步任务规划、深度推理与受控执行（如 DeepSeek、Claude、GPT）；关闭时仅在使用自定义 HTTP 主模型时自动复用。",
		PresetDeepSeekR1Label:       "DeepSeek 推理",
		SettingsAPIKey:              "API 密钥",
		SettingsKeySaved:            "已安全保存",
		SettingsKeyNotSet:           "未配置",
		SettingsKeyEmpty:            "请先输入 API 密钥。",
		SettingsSaveKey:             "保存",
		SettingsClearKey:            "清除",
		SettingsKeyNotice:           "密钥安全存入系统凭据库，绝不写入配置文件。",
		SettingsDisplaysSec:         "选择允许 AI 观察的屏幕",
		SettingsNoDisplays:          "暂未检测到显示器",
		SettingsNoDisplayWarn:       "已保存 · 请在「屏幕与权限」勾选至少一块屏幕。",
		SettingsSystemSettingsBtn:   "系统设置",
		DisplayPrimaryLabel:         "主显示器",
		DisplayExternalLabel:        "外接显示器",
		SettingsAudioSec:            "语音设置",
		SettingsMicEnable:           "启用麦克风",
		SettingsHandsFree:           "免提连续对话",
		SettingsHandsFreeBadge:      "M2.5",
		SettingsOutputRoute:         "音频输出设备",
		RouteAutoLabel:              "自动",
		RouteHeadphonesLabel:        "耳机",
		RouteSpeakerLabel:           "扬声器",
		SettingsToggleMaxSec:        "单次语音上限（秒）",
		SettingsPrivacySec:          "隐私与预算",
		SettingsProtectTerm:         "自动保护终端窗口",
		SettingsHardFloor:           "密码管理器、系统锁屏与安全输入已始终受保护。",
		SettingsBudgetSec:           "费用与时长护栏",
		SettingsBudgetMin:           "最长（分钟）",
		SettingsBudgetSoft:          "提醒 ($)",
		SettingsBudgetHard:          "上限 ($)",
		SettingsReduceMotion:        "减少动态效果",
		SettingsSaveBtn:             "保存更改",
		SettingsSavedOK:             "更改已保存",
		SettingsInvalidNum:          "请检查语音时长或费用护栏数字格式。",
		SettingsCloseBtn:            "关闭",
		SettingsReplayCardTitle:     "任务回放",
		SettingsOpenReplayBtn:       "打开回放",

		AboutTagline:         "开源跨平台实时视觉屏幕引导助手",
		AboutVersionLabel:    "版本",
		AboutPlatformLabel:   "运行平台",
		AboutLicenseLabel:    "开源协议",
		AboutWebsiteLabel:    "官方网站",
		AboutVisitWebsiteBtn: "访问 dive.makeup",
		AboutRepoLabel:       "开源仓库",
		AboutOpenGitHubBtn:   "打开 GitHub",
		AboutCleanRoomNote:   "100% 净室开源 Apache-2.0 · 默认只读零键鼠写入 · API 密钥仅存于系统钥匙串。",
		MenuEdit:             "编辑",
		MenuWindow:           "窗口",

		OnbTitle:               "欢迎使用 Dive Makeup",
		OnbWelcomeHeading:      "实时视觉屏幕引导助手",
		OnbWelcomeBody:         "仅观察你授权的画面并用屏幕标注指引，绝不擅自操作鼠标键盘。",
		OnbValueReadOnly:       "只读屏幕标注",
		OnbValueOffline:        "内置沙盒模拟",
		OnbValueInstantStop:    "随时一键停止",
		OnbStartBtn:            "开始使用",
		OnbBackBtn:             "上一步",
		OnbPermHeading:         "开启屏幕录制权限",
		OnbPermBody:            "仅用于观察你授权的画面，绝不操作鼠标键盘。",
		OnbScreenStatus:        "屏幕录制",
		OnbMicStatus:           "麦克风",
		OnbOpenScreenBtn:       "前往设置",
		OnbOpenMicBtn:          "前往授权",
		OnbRecheckBtn:          "重新检查",
		OnbRestartBtn:          "重启以生效",
		OnbSkipOfflineBtn:      "先试内置沙盒",
		OnbNextBtn:             "继续",
		OnbRecheckGranted:      "屏幕录制已授权，点击「继续」即可下一步。",
		OnbRecheckNeedsRestart: "已在 macOS 开启开关？请点击「重启以生效」。",
		OnbRecheckStillDenied:  "暂未检测到授权，请在系统设置开启后重试。",
		OnbMicRequestedHint:    "已发起麦克风授权请求，请在系统弹窗中允许。",
		OnbScreenRequestedHint: "已打开录屏设置，勾选 Dive Makeup 后点击「重启以生效」。",
		OnbProviderHeading:     "连接你的多模态模型",
		OnbProviderBody:        "在控制中心配置通义千问、Gemini、OpenAI 或自定义模型，或先体验内置沙盒模拟。",
		OnbProviderReadyHint:   "模型与密钥已就绪。",
		OnbConfigureBYOKBtn:    "前往配置模型",
		OnbSkipProviderBtn:     "使用沙盒模拟",
		OnbPracticeHeading:     "体验内置练习沙盒",
		OnbPracticeBody:        "无需联网与密钥，直接感受实时屏幕矢量标注效果。",
		OnbRunSandboxBtn:       "立即体验",
		OnbSandboxPassed:       "已完成",
		OnbSandboxPending:      "待体验",
		OnbSandboxWindowTitle:  "Dive Makeup · 练习沙盒",
		OnbSandboxTargetLegend: "实时矢量标注直接绘制在练习画布上方。",
		OnbFinishHeading:       "准备就绪",
		OnbFinishBody:          "随时通过悬浮灵动条或全局快捷键唤醒引导。",
		OnbResetGuideBtn:       "重新引导",
		OnbFinishBtn:           "开始使用 Dive Makeup",

		ReplayTitle:         "任务回放",
		ReplayPrev:          "上一步",
		ReplayNext:          "下一步",
		ReplayReset:         "重置",
		ReplayClose:         "关闭",
		ReplayNoSteps:       "暂无回放步骤",
		ReplayExclusionWarn: "采集排除未验证，已暂停屏幕共享",
		ReplayHiddenTitle:   "任务回放（已隐藏）",
		ReplayHiddenDetail:  "采集排除未验证且共享暂停未确认，已隐藏回放内容",
		ReplayOfflineTitle:  "内置沙盒模拟回放",
		ReplayBrokerUnavail: "回放暂不可用",
		ReplayLoadFailed:    "加载步骤失败",
		ReplayVerified:      "已验证",
		ReplayUnverified:    "未验证",

		TrayTooltip:           "Dive Makeup",
		TrayShowLiveBar:       "显示悬浮条",
		TrayHideLiveBar:       "隐藏悬浮条",
		TrayStartLive:         "开始实时教学",
		TrayTogglePTT:         "切换语音输入",
		TrayInterrupt:         "打断当前回答",
		TrayStopSession:       "结束会话",
		TrayOpenSettings:      "控制中心…",
		TrayOpenOnboarding:    "使用引导…",
		TrayOpenReplay:        "任务回放…",
		TrayOpenAbout:         "关于 Dive Makeup…",
		TrayQuit:              "退出 Dive Makeup",
		ErrWorkspaceID:        "工作区 ID 仅支持字母、数字与短横线，或留空使用默认服务。",
		ErrQwenRegion:         "所选区域暂不支持当前实时模型，请选择「中国内地」或「国际 / 新加坡」。",
		ErrPlainHTTP:          "远程接口必须使用 https://；仅本机 Ollama/LM Studio (127.0.0.1/localhost) 允许 http://。",
		ErrClefAccountID:      "请填写有效的 32 位十六进制 Cloudflare Account ID。",
		ErrInvalidBaseURL:     "请输入合法的接口地址 (Base URL)。",
		ErrInvalidModelID:     "请输入有效的模型版本 ID。",
		ErrSecretMissing:      "请先输入或保存 API 密钥后再测试。",
		ErrAuthFailed:         "鉴权失败 (401/403)，请检查 API 密钥与权限。",
		ErrEndpointNotFound:   "接口地址或模型不存在 (404)，请核对 Base URL 与模型 ID。",
		ErrRateLimited:        "上游限流或额度不足 (429)，请稍后再试。",
		ErrTogglePTTBounds:    "单次语音上限需在 5 到 120 秒之间。",
		ErrSessionMinBounds:   "最长会话时长需在 1 到 480 分钟之间。",
		ErrSoftCostExceeds:    "提醒阈值不能高于费用上限。",
		ErrKeychainLocked:     "系统凭据库已锁定或不可用，请解锁钥匙串后重试。",
		ErrNetworkUnreachable: "网络不可达或 TLS 握手失败，请检查地址与网络连接。",
		ErrProbeTimeout:       "连接测试超时，请检查网络或服务响应。",
		ErrGenericSettings:    "配置校验或连通性检查失败，请核对参数后重试。",
	}
}
