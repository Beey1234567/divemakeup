package ui

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/tutor"
)

// SettingsTab selects the active section inside Dive Makeup's Unified Control Center.
type SettingsTab int

const (
	TabGeneral SettingsTab = iota
	TabModels
	TabScreenPerms
	TabVoice
	TabPrivacyBudget
	TabPracticeReplay
	TabAbout
)

// ModelsSubTab selects which tier is shown inside Control Center -> Models & Keys.
type ModelsSubTab int

const (
	ModelsSubRealtime ModelsSubTab = iota
	ModelsSubDecision
	ModelsSubGrounding
	ModelsSubPlanner
	ModelsSubSpeech
	ModelsSubLocalEngine
	ModelsSubKeys
)

// DisplayChoice represents one live display presented for explicit opt-in in Control Center.
type DisplayChoice struct {
	ID      string
	Label   string
	Primary bool
}

// CustomModelPreset describes one 1-click preset for the Custom Multimodal Model provider.
type CustomModelPreset struct {
	ID       string
	Label    string
	Protocol config.CustomProtocol
	BaseURL  string
	Model    string
}

// CustomModelPresets returns the built-in quick presets for OpenAI/Anthropic-compatible endpoints (verified 2026 IDs).
func CustomModelPresets(c Copy) []CustomModelPreset {
	return []CustomModelPreset{
		{ID: "deepseek", Label: "DeepSeek Flash", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-flash"},
		{ID: "deepseek_pro", Label: "DeepSeek V4 Pro", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-v4-pro"},
		{ID: "claude", Label: "Claude 5.5", Protocol: config.CustomProtocolAnthropic, BaseURL: "https://api.anthropic.com/v1", Model: "claude-sonnet-5-5"},
		{ID: "openai", Label: "GPT-6.2 Sol", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://api.openai.com/v1", Model: "gpt-6.2-sol"},
		{ID: "gemini_free", Label: "Gemini 3.8 Free", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", Model: "gemini-3.8-flash"},
		{ID: "siliconflow", Label: "SiliconFlow Free", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://api.siliconflow.cn/v1", Model: "Qwen/Qwen3-VL-8B-Instruct"},
		{ID: "volc_ark", Label: "Volcengine Ark", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://ark.cn-beijing.volces.com/api/v3", Model: "doubao-seed-2.0-lite"},
		{ID: "ollama", Label: c.PresetOllamaLabel, Protocol: config.CustomProtocolOpenAI, BaseURL: "http://127.0.0.1:11434/v1", Model: config.DefaultOllamaVisionModel},
	}
}

// PlannerPresets returns built-in 2026 presets for the independent L3 General Planner LLM.
func PlannerPresets(c Copy) []CustomModelPreset {
	return []CustomModelPreset{
		{ID: "deepseek", Label: "DeepSeek Flash", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-flash"},
		{ID: "deepseek_r1", Label: c.PresetDeepSeekR1Label, Protocol: config.CustomProtocolOpenAI, BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-v4-pro"},
		{ID: "claude", Label: "Claude Sonnet 5.5", Protocol: config.CustomProtocolAnthropic, BaseURL: "https://api.anthropic.com/v1", Model: "claude-sonnet-5-5"},
		{ID: "openai", Label: "GPT-6.2 Sol", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://api.openai.com/v1", Model: "gpt-6.2-sol"},
		{ID: "gemini_free", Label: "Gemini 3.8 Flash", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", Model: "gemini-3.8-flash"},
		{ID: "siliconflow", Label: "SiliconFlow", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://api.siliconflow.cn/v1", Model: "deepseek-ai/DeepSeek-V4.1-Flash"},
		{ID: "volc_ark", Label: "Volcengine Ark", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://ark.cn-beijing.volces.com/api/v3", Model: "doubao-seed-2.0-pro"},
		{ID: "ollama", Label: c.PresetOllamaLabel, Protocol: config.CustomProtocolOpenAI, BaseURL: "http://127.0.0.1:11434/v1", Model: config.DefaultOllamaPlannerModel},
	}
}

// DecisionStructuredPresets returns quick 2026 presets for fast L1/L2 OpenAI-compatible structured deciders.
func DecisionStructuredPresets(c Copy) []CustomModelPreset {
	return []CustomModelPreset{
		{ID: "deepseek", Label: "DeepSeek Flash", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-flash"},
		{ID: "gemini_lite", Label: "Gemini 3.5 Flash-Lite", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", Model: "gemini-3.5-flash-lite"},
		{ID: "qwen38_flash", Label: "Qwen3.8 Flash", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", Model: "qwen3.8-flash"},
		{ID: "groq", Label: "Groq Llama 3.3", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://api.groq.com/openai/v1", Model: "llama-3.3-70b-versatile"},
		{ID: "siliconflow", Label: "SiliconFlow", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://api.siliconflow.cn/v1", Model: "Qwen/Qwen3-VL-8B-Instruct"},
		{ID: "openrouter", Label: "OpenRouter Free", Protocol: config.CustomProtocolOpenAI, BaseURL: "https://openrouter.ai/api/v1", Model: "openrouter/free"},
		{ID: "ollama", Label: c.PresetOllamaLabel, Protocol: config.CustomProtocolOpenAI, BaseURL: "http://127.0.0.1:11434/v1", Model: config.DefaultOllamaVisionModel},
	}
}

// SettingsState holds reactive Signals for the 100% Native GPU Control Center (zero WebView).
// API key drafts are strictly write-only: TextInput uses Password(true), Save copies into a
// temporary []byte zeroed by config.ZeroBytes, and KeyDraft.Set("") immediately drops UI reference.
type SettingsState struct {
	Lang         *ui.Signal[Language] // Always concrete resolved language (zh/en/zh-TW/ja/de/ko/es/fr).
	LangPref     *ui.Signal[Language] // User preference ("system" or one of the 8 concrete languages).
	Theme        *ui.Signal[ThemeMode]
	ActiveTab    *ui.Signal[SettingsTab]
	ModelsSub    *ui.Signal[ModelsSubTab]
	ReduceMotion *ui.Signal[bool]
	LiveBarDock  *ui.Signal[string]

	// Tier 1: Realtime / Primary Tutor Model
	Provider              *ui.Signal[string]
	QwenRegion            *ui.Signal[string]
	QwenModel             *ui.Signal[string]
	WorkspaceID           *ui.Signal[string]
	GeminiModel           *ui.Signal[string]
	OpenAIModel           *ui.Signal[string]
	DoubaoModel           *ui.Signal[string]
	DoubaoVoice           *ui.Signal[string]
	CustomProtocol        *ui.Signal[string]
	CustomBaseURL         *ui.Signal[string]
	CustomModel           *ui.Signal[string]
	ShowMoreCustomPresets *ui.Signal[bool]
	KeyDraft              *ui.Signal[string]
	KeyConfigured         *ui.Signal[bool]
	TestingConn           *ui.Signal[bool]
	ConnResultText        *ui.Signal[string]
	ConnResultError       *ui.Signal[bool]

	// Tier 2: L1 Decision Model
	DecisionStrategy        *ui.Signal[string]
	DecisionBackend         *ui.Signal[string]
	DecisionGeminiModel     *ui.Signal[string]
	DecisionClefAccountID   *ui.Signal[string]
	DecisionClefModel       *ui.Signal[string]
	DecisionStructuredURL   *ui.Signal[string]
	DecisionStructuredModel *ui.Signal[string]
	DecisionKeyDraft        *ui.Signal[string]
	DecisionKeyConfigured   *ui.Signal[bool]
	DecisionTesting         *ui.Signal[bool]
	DecisionConnText        *ui.Signal[string]
	DecisionConnError       *ui.Signal[bool]

	// Tier 3: L3 General Planner LLM (DeepSeek / Claude / GPT / OpenRouter / Ollama)
	PlannerEnabled       *ui.Signal[bool]
	PlannerProtocol      *ui.Signal[string]
	PlannerBaseURL       *ui.Signal[string]
	PlannerModel         *ui.Signal[string]
	PlannerKeyDraft      *ui.Signal[string]
	PlannerKeyConfigured *ui.Signal[bool]
	PlannerTesting       *ui.Signal[bool]
	PlannerConnText      *ui.Signal[string]
	PlannerConnError     *ui.Signal[bool]
	GroundingTesting     *ui.Signal[bool]
	GroundingConnText    *ui.Signal[string]
	GroundingConnError   *ui.Signal[bool]
	STTTesting           *ui.Signal[bool]
	STTConnText          *ui.Signal[string]
	STTConnError         *ui.Signal[bool]
	TTSTesting           *ui.Signal[bool]
	TTSConnText          *ui.Signal[string]
	TTSConnError         *ui.Signal[bool]
	V030                 *V030ModelSection
	V041                 *V041ControlSection
	KeyVault             *V042KeyVault
	LocalLLM             *LocalLLMUISection
	Displays             *ui.Signal[*[]DisplayChoice]
	ShareConfig          *ui.Signal[*config.ShareConfig]
	MicEnabled           *ui.Signal[bool]
	HandsFree            *ui.Signal[bool]
	OutputRoute          *ui.Signal[string]
	ToggleMaxSecs        *ui.Signal[string]
	ProtectTerminal      *ui.Signal[bool]
	HideFromScreenShare  *ui.Signal[bool]
	MaxSessionMin        *ui.Signal[string]
	SoftCostUSD          *ui.Signal[string]
	HardCostUSD          *ui.Signal[string]
	FeedbackText         *ui.Signal[string]
	FeedbackError        *ui.Signal[bool]
	Saving               *ui.Signal[bool]

	// Live permissions & sandbox completion state surfaced cleanly inside Control Center tabs.
	ScreenPermStatus     *ui.Signal[string]
	MicPermStatus        *ui.Signal[string]
	ShowRestartButton    *ui.Signal[bool]
	PermStatusMsg        *ui.Signal[string]
	CompletedSandboxes   *ui.Signal[*[]string]
	SupportReportPreview *ui.Signal[string]
	SupportReportStatus  *ui.Signal[string]
	SupportReportError   *ui.Signal[bool]

	OnLangChange                      func(lang Language)
	OnLangPrefChange                  func(pref Language)
	OnThemeChange                     func(mode ThemeMode)
	OnShowLiveBar                     func()
	OnSaveKey                         func(key config.SecretKey, rawBytes []byte) error
	OnClearKey                        func(key config.SecretKey) error
	OnCheckKey                        func(key config.SecretKey) (bool, error)
	OnRefreshKeychain                 func()
	OnProviderChanged                 func(key config.SecretKey) bool
	OnTestConnection                  func(cfg config.Config, draftKey []byte) (time.Duration, error)
	OnTestConnectionWithDraft         func(cfg config.Config, slot config.SecretKey, draftKey []byte, excludeDedicated bool) (time.Duration, error)
	OnTestConnectionCtx               func(ctx context.Context, cfg config.Config, slot config.SecretKey, draftKey []byte, excludeDedicated bool) (time.Duration, error)
	OnTestDecisionConnection          func(cfg config.Config, draftKey []byte) (time.Duration, error)
	OnTestDecisionConnectionWithDraft func(cfg config.Config, slot config.SecretKey, draftKey []byte, excludeDedicated bool) (time.Duration, error)
	OnTestDecisionConnectionCtx       func(ctx context.Context, cfg config.Config, slot config.SecretKey, draftKey []byte, excludeDedicated bool) (time.Duration, error)
	OnTestPlannerConnection           func(cfg config.Config, draftKey []byte) (time.Duration, error)
	OnTestPlannerConnectionWithDraft  func(cfg config.Config, slot config.SecretKey, draftKey []byte, excludeDedicated bool) (time.Duration, error)
	OnTestPlannerConnectionCtx        func(ctx context.Context, cfg config.Config, slot config.SecretKey, draftKey []byte, excludeDedicated bool) (time.Duration, error)
	OnTestRoleEndpointCtx             func(ctx context.Context, slot config.SecretKey, protocol config.CustomProtocol, baseURL string, draftSlot config.SecretKey, draftKey []byte, excludeDedicated bool) (time.Duration, error)
	OnSaveConfig                      func(cfg config.Config) error
	OnOpenScreenSetting               func()
	OnOpenMicSetting                  func()
	OnRecheckPerms                    func()
	OnRestartAfterTCC                 func()
	OnRunSandbox                      func(sandboxID string)
	OnOpenReplay                      func()
	OnBuildSupportReport              func() (string, error)
	OnExportSupportReport             func() (string, string, error)
	OnOpenURL                         func(url string)
	OnClose                           func()
	OnContext                         func(ctx *ui.Context)

	baseCfg        config.Config
	displaysEdited bool
	saveGen        atomic.Uint64
	syncGen        atomic.Uint64
	probeGen       atomic.Uint64
	decProbeGen    atomic.Uint64
	planProbeGen   atomic.Uint64
	roleProbeGen   atomic.Uint64
	probeCancelMu  sync.Mutex
	probeCancels   map[string]context.CancelFunc
	credRev        atomic.Uint64 // Non-secret credential revision counter (zero plaintext key in signatures; Astra P2-5/P2-6).
	decCredRev     atomic.Uint64
	planCredRev    atomic.Uint64
}

// NewSettingsState initializes SettingsState from initialCfg sharing langSig.
func NewSettingsState(langSig *ui.Signal[Language], initialCfg config.Config, keyConfigured bool, displays []DisplayChoice) *SettingsState {
	langPref := NormalizeLanguagePref(initialCfg.UI.Language)
	if langSig == nil {
		langSig = ui.NewSignal(ResolveEffectiveLanguage(langPref))
	}
	cfg := initialCfg.Clone()
	route := string(cfg.Audio.OutputRoute)
	if route == "" {
		route = string(config.AudioRouteUnknown)
	}
	qwenModel := strings.TrimSpace(cfg.Provider.QwenModel)
	if qwenModel == "" {
		qwenModel = config.DefaultQwenModel
	}
	geminiModel := strings.TrimSpace(cfg.Provider.GeminiModel)
	if geminiModel == "" {
		geminiModel = config.DefaultGeminiModel
	}
	openaiModel := strings.TrimSpace(cfg.Provider.OpenAIModel)
	if openaiModel == "" {
		openaiModel = config.DefaultOpenAIModel
	}
	doubaoModel := strings.TrimSpace(cfg.Provider.DoubaoModel)
	if doubaoModel == "" {
		doubaoModel = config.DefaultDoubaoModel
	}
	doubaoVoice := strings.TrimSpace(cfg.Provider.DoubaoVoice)
	if doubaoVoice == "" {
		doubaoVoice = config.DefaultDoubaoVoice
	}
	customProto := string(cfg.Provider.EffectiveCustomProtocol())
	customURL := strings.TrimSpace(cfg.Provider.CustomBaseURL)
	if customURL == "" {
		customURL = config.DefaultCustomBaseURL
	}
	customModel := strings.TrimSpace(cfg.Provider.CustomModel)
	if customModel == "" {
		customModel = config.DefaultCustomModel
	}
	decGeminiModel := strings.TrimSpace(cfg.Decision.GeminiModel)
	if decGeminiModel == "" {
		decGeminiModel = config.DefaultDecisionGeminiModel
	}
	decClefModel := strings.TrimSpace(cfg.Decision.ClefModel)
	if decClefModel == "" {
		decClefModel = config.DefaultDecisionClefModel
	}
	decStructURL := strings.TrimSpace(cfg.Decision.StructuredURL)
	if decStructURL == "" {
		decStructURL = config.DefaultDecisionStructuredURL
	}
	decStructModel := strings.TrimSpace(cfg.Decision.StructuredModel)
	if decStructModel == "" {
		decStructModel = config.DefaultDecisionStructuredModel
	}
	planURL := strings.TrimSpace(cfg.Planner.BaseURL)
	if planURL == "" {
		planURL = config.DefaultPlannerBaseURL
	}
	planModel := strings.TrimSpace(cfg.Planner.Model)
	if planModel == "" {
		planModel = config.DefaultPlannerModel
	}
	dispCopy := append([]DisplayChoice(nil), displays...)
	shareCopy := cfg.Share
	emptySB := []string{}
	kv := NewV042KeyVault(cfg, keyConfigured)
	return &SettingsState{
		Lang:                    langSig,
		LangPref:                ui.NewSignal(langPref),
		Theme:                   ui.NewSignal(NormalizeThemeMode(cfg.UI.Theme)),
		ActiveTab:               ui.NewSignal(TabModels),
		ModelsSub:               ui.NewSignal(ModelsSubRealtime),
		Provider:                ui.NewSignal(string(cfg.Provider.Active)),
		QwenRegion:              ui.NewSignal(string(cfg.Provider.QwenRegion)),
		QwenModel:               ui.NewSignal(qwenModel),
		WorkspaceID:             ui.NewSignal(cfg.Provider.WorkspaceID),
		GeminiModel:             ui.NewSignal(geminiModel),
		OpenAIModel:             ui.NewSignal(openaiModel),
		DoubaoModel:             ui.NewSignal(doubaoModel),
		DoubaoVoice:             ui.NewSignal(doubaoVoice),
		CustomProtocol:          ui.NewSignal(customProto),
		CustomBaseURL:           ui.NewSignal(customURL),
		CustomModel:             ui.NewSignal(customModel),
		ShowMoreCustomPresets:   ui.NewSignal(false),
		KeyDraft:                ui.NewSignal(""),
		KeyConfigured:           ui.NewSignal(keyConfigured),
		TestingConn:             ui.NewSignal(false),
		ConnResultText:          ui.NewSignal(""),
		ConnResultError:         ui.NewSignal(false),
		DecisionStrategy:        ui.NewSignal(string(cfg.Decision.EffectiveStrategy())),
		DecisionBackend:         ui.NewSignal(string(cfg.Decision.EffectiveBackend())),
		DecisionGeminiModel:     ui.NewSignal(decGeminiModel),
		DecisionClefAccountID:   ui.NewSignal(cfg.Decision.ClefAccountID),
		DecisionClefModel:       ui.NewSignal(decClefModel),
		DecisionStructuredURL:   ui.NewSignal(decStructURL),
		DecisionStructuredModel: ui.NewSignal(decStructModel),
		DecisionKeyDraft:        ui.NewSignal(""),
		DecisionKeyConfigured:   ui.NewSignal(false),
		DecisionTesting:         ui.NewSignal(false),
		DecisionConnText:        ui.NewSignal(""),
		DecisionConnError:       ui.NewSignal(false),
		PlannerEnabled:          ui.NewSignal(cfg.Planner.Enabled),
		PlannerProtocol:         ui.NewSignal(string(cfg.Planner.EffectiveProtocol())),
		PlannerBaseURL:          ui.NewSignal(planURL),
		PlannerModel:            ui.NewSignal(planModel),
		PlannerKeyDraft:         kv.DraftFor(config.SecretKeyPlannerAPIKey),
		PlannerKeyConfigured:    ui.NewSignal(false),
		PlannerTesting:          ui.NewSignal(false),
		PlannerConnText:         ui.NewSignal(""),
		PlannerConnError:        ui.NewSignal(false),
		GroundingTesting:        ui.NewSignal(false),
		GroundingConnText:       ui.NewSignal(""),
		GroundingConnError:      ui.NewSignal(false),
		STTTesting:              ui.NewSignal(false),
		STTConnText:             ui.NewSignal(""),
		STTConnError:            ui.NewSignal(false),
		TTSTesting:              ui.NewSignal(false),
		TTSConnText:             ui.NewSignal(""),
		TTSConnError:            ui.NewSignal(false),
		probeCancels:            make(map[string]context.CancelFunc),
		V030:                    NewV030ModelSection(cfg),
		V041:                    NewV041ControlSection(cfg),
		KeyVault:                kv,
		LocalLLM:                NewLocalLLMUISection(cfg),
		Displays:                ui.NewSignal(&dispCopy),
		ShareConfig:             ui.NewSignal(&shareCopy),
		MicEnabled:              ui.NewSignal(cfg.Audio.MicEnabled),
		HandsFree:               ui.NewSignal(cfg.Audio.HandsFreeEnabled),
		OutputRoute:             ui.NewSignal(route),
		ToggleMaxSecs:           ui.NewSignal(strconv.Itoa(cfg.Audio.MaxTogglePTTDurationSec)),
		ProtectTerminal:         ui.NewSignal(cfg.Privacy.ProtectTerminals),
		HideFromScreenShare:     ui.NewSignal(cfg.Privacy.HideWindowsFromScreenShare),
		MaxSessionMin:           ui.NewSignal(strconv.Itoa(cfg.Budget.MaxSessionMinutes)),
		SoftCostUSD:             ui.NewSignal(fmt.Sprintf("%.2f", cfg.Budget.SoftCostWarningUSD)),
		HardCostUSD:             ui.NewSignal(fmt.Sprintf("%.2f", cfg.Budget.HardCostLimitUSD)),
		ReduceMotion:            ui.NewSignal(cfg.UI.ReduceMotion),
		LiveBarDock:             ui.NewSignal(string(cfg.UI.EffectiveLiveBarDock())),
		FeedbackText:            ui.NewSignal(""),
		FeedbackError:           ui.NewSignal(false),
		Saving:                  ui.NewSignal(false),
		ScreenPermStatus:        ui.NewSignal("unknown"),
		MicPermStatus:           ui.NewSignal("unknown"),
		ShowRestartButton:       ui.NewSignal(false),
		PermStatusMsg:           ui.NewSignal(""),
		CompletedSandboxes:      ui.NewSignal(&emptySB),
		SupportReportPreview:    ui.NewSignal(""),
		SupportReportStatus:     ui.NewSignal(""),
		SupportReportError:      ui.NewSignal(false),
		baseCfg:                 cfg,
	}
}

// SetDisplays updates the live display list pointer Signal on the UI thread.
func (st *SettingsState) SetDisplays(choices []DisplayChoice) {
	cp := append([]DisplayChoice(nil), choices...)
	st.Displays.Set(&cp)
}

// SetCompletedSandboxes safely updates the completed-sandboxes pointer Signal on the UI thread.
func (st *SettingsState) SetCompletedSandboxes(ids []string) {
	if st.CompletedSandboxes == nil {
		return
	}
	cp := slices.Clone(ids)
	st.CompletedSandboxes.Set(&cp)
}

// ClearDraft immediately clears any unsaved API key draft, invalidates in-flight probes,
// and resets transient feedback on close/hide (Astra R06).
func (st *SettingsState) ClearDraft() {
	st.KeyDraft.Set("")
	if st.DecisionKeyDraft != nil {
		st.DecisionKeyDraft.Set("")
	}
	if st.PlannerKeyDraft != nil {
		st.PlannerKeyDraft.Set("")
	}
	if st.KeyVault != nil {
		st.KeyVault.ClearDrafts()
	}
	st.FeedbackText.Set("")
	if st.FeedbackError != nil {
		st.FeedbackError.Set(false)
	}
	st.invalidateAllProbes()
}

func (st *SettingsState) replaceProbeContext(slot string) (context.Context, context.CancelFunc) {
	st.probeCancelMu.Lock()
	if st.probeCancels == nil {
		st.probeCancels = make(map[string]context.CancelFunc)
	}
	if prev := st.probeCancels[slot]; prev != nil {
		prev()
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.probeCancels[slot] = cancel
	st.probeCancelMu.Unlock()
	return ctx, cancel
}

func (st *SettingsState) cancelProbe(slot string) {
	st.probeCancelMu.Lock()
	if prev := st.probeCancels[slot]; prev != nil {
		prev()
		delete(st.probeCancels, slot)
	}
	st.probeCancelMu.Unlock()
}

func (st *SettingsState) invalidateProviderProbe() {
	st.probeGen.Add(1)
	st.cancelProbe("primary")
	if st.TestingConn != nil {
		st.TestingConn.Set(false)
	}
	st.setConnResult("", false)
}

func (st *SettingsState) invalidateDecisionProbe() {
	st.decProbeGen.Add(1)
	st.cancelProbe("decision")
	if st.DecisionTesting != nil {
		st.DecisionTesting.Set(false)
	}
	st.setDecisionConnResult("", false)
}

func (st *SettingsState) invalidatePlannerProbe() {
	st.planProbeGen.Add(1)
	st.cancelProbe("planner")
	if st.PlannerTesting != nil {
		st.PlannerTesting.Set(false)
	}
	st.setPlannerConnResult("", false)
}

func (st *SettingsState) invalidateRoleProbes() {
	st.roleProbeGen.Add(1)
	for _, k := range []string{"grounding", "stt", "tts"} {
		st.cancelProbe(k)
	}
	if st.GroundingTesting != nil {
		st.GroundingTesting.Set(false)
	}
	if st.GroundingConnText != nil {
		st.GroundingConnText.Set("")
	}
	if st.STTTesting != nil {
		st.STTTesting.Set(false)
	}
	if st.STTConnText != nil {
		st.STTConnText.Set("")
	}
	if st.TTSTesting != nil {
		st.TTSTesting.Set(false)
	}
	if st.TTSConnText != nil {
		st.TTSConnText.Set("")
	}
}

func (st *SettingsState) cancelAllProbes() {
	st.probeCancelMu.Lock()
	for k, fn := range st.probeCancels {
		if fn != nil {
			fn()
		}
		delete(st.probeCancels, k)
	}
	st.probeCancelMu.Unlock()
}

func (st *SettingsState) invalidateAllProbes() {
	st.invalidateProviderProbe()
	st.invalidateDecisionProbe()
	st.invalidatePlannerProbe()
	st.invalidateRoleProbes()
	st.cancelAllProbes()
}

func signalStr(sig *ui.Signal[string]) string {
	if sig == nil {
		return ""
	}
	return sig.Get()
}

func (st *SettingsState) providerProbeSignature() string {
	return strings.Join([]string{
		signalStr(st.Provider),
		signalStr(st.QwenRegion),
		signalStr(st.QwenModel),
		signalStr(st.WorkspaceID),
		signalStr(st.GeminiModel),
		signalStr(st.OpenAIModel),
		signalStr(st.DoubaoModel),
		signalStr(st.DoubaoVoice),
		signalStr(st.CustomProtocol),
		signalStr(st.CustomBaseURL),
		signalStr(st.CustomModel),
		strconv.FormatUint(st.credRev.Load(), 10),
	}, "\x00")
}

func (st *SettingsState) decisionProbeSignature() string {
	openaiURL := ""
	openaiMod := ""
	if st.V030 != nil {
		openaiURL = signalStr(st.V030.DecisionOpenAIURL)
		openaiMod = signalStr(st.V030.DecisionOpenAIMod)
	}
	return strings.Join([]string{
		signalStr(st.DecisionStrategy),
		signalStr(st.DecisionBackend),
		signalStr(st.DecisionGeminiModel),
		signalStr(st.DecisionClefAccountID),
		signalStr(st.DecisionClefModel),
		signalStr(st.DecisionStructuredURL),
		signalStr(st.DecisionStructuredModel),
		openaiURL,
		openaiMod,
		strconv.FormatUint(st.decCredRev.Load(), 10),
	}, "\x00")
}

func (st *SettingsState) plannerProbeSignature() string {
	enabled := "0"
	if st.PlannerEnabled != nil && st.PlannerEnabled.Get() {
		enabled = "1"
	}
	return strings.Join([]string{
		enabled,
		signalStr(st.PlannerProtocol),
		signalStr(st.PlannerBaseURL),
		signalStr(st.PlannerModel),
		strconv.FormatUint(st.planCredRev.Load(), 10),
	}, "\x00")
}

func (st *SettingsState) setFeedback(msg string, isErr bool) {
	if st.FeedbackError != nil {
		st.FeedbackError.Set(isErr)
	}
	st.FeedbackText.Set(msg)
}

func (st *SettingsState) setConnResult(msg string, isErr bool) {
	if st.ConnResultError != nil {
		st.ConnResultError.Set(isErr)
	}
	if st.ConnResultText != nil {
		st.ConnResultText.Set(msg)
	}
}

func (st *SettingsState) setDecisionConnResult(msg string, isErr bool) {
	if st.DecisionConnError != nil {
		st.DecisionConnError.Set(isErr)
	}
	if st.DecisionConnText != nil {
		st.DecisionConnText.Set(msg)
	}
}

func (st *SettingsState) setPlannerConnResult(msg string, isErr bool) {
	if st.PlannerConnError != nil {
		st.PlannerConnError.Set(isErr)
	}
	if st.PlannerConnText != nil {
		st.PlannerConnText.Set(msg)
	}
}

// SyncFromConfig refreshes SettingsState from the latest authoritative SessionCore config on open
// so background fields like UI.OnboardingCompleted are never overwritten by a stale baseCfg.
func (st *SettingsState) SyncFromConfig(cfg config.Config, keyConfigured bool) {
	st.syncFromConfigCore(cfg, keyConfigured, false)
}

func (st *SettingsState) syncFromConfigCore(cfg config.Config, keyConfigured bool, preserveDrafts bool) {
	clean := cfg.Clone()
	st.baseCfg = clean
	st.displaysEdited = false
	if st.LangPref != nil {
		st.LangPref.Set(NormalizeLanguagePref(clean.UI.Language))
	}
	if st.Theme != nil {
		st.Theme.Set(NormalizeThemeMode(clean.UI.Theme))
	}
	st.Provider.Set(string(clean.Provider.Active))
	st.QwenRegion.Set(string(clean.Provider.QwenRegion))
	if st.QwenModel != nil {
		m := strings.TrimSpace(clean.Provider.QwenModel)
		if m == "" {
			m = config.DefaultQwenModel
		}
		st.QwenModel.Set(m)
	}
	st.WorkspaceID.Set(clean.Provider.WorkspaceID)
	if st.GeminiModel != nil {
		m := strings.TrimSpace(clean.Provider.GeminiModel)
		if m == "" {
			m = config.DefaultGeminiModel
		}
		st.GeminiModel.Set(m)
	}
	if st.OpenAIModel != nil {
		m := strings.TrimSpace(clean.Provider.OpenAIModel)
		if m == "" {
			m = config.DefaultOpenAIModel
		}
		st.OpenAIModel.Set(m)
	}
	if st.CustomProtocol != nil {
		st.CustomProtocol.Set(string(clean.Provider.EffectiveCustomProtocol()))
	}
	if st.CustomBaseURL != nil {
		u := strings.TrimSpace(clean.Provider.CustomBaseURL)
		if u == "" {
			u = config.DefaultCustomBaseURL
		}
		st.CustomBaseURL.Set(u)
	}
	if st.CustomModel != nil {
		m := strings.TrimSpace(clean.Provider.CustomModel)
		if m == "" {
			m = config.DefaultCustomModel
		}
		st.CustomModel.Set(m)
	}
	if st.DoubaoModel != nil {
		m := strings.TrimSpace(clean.Provider.DoubaoModel)
		if m == "" {
			m = config.DefaultDoubaoModel
		}
		st.DoubaoModel.Set(m)
	}
	if st.DoubaoVoice != nil {
		v := strings.TrimSpace(clean.Provider.DoubaoVoice)
		if v == "" {
			v = config.DefaultDoubaoVoice
		}
		st.DoubaoVoice.Set(v)
	}
	if !preserveDrafts {
		st.KeyDraft.Set("")
	}
	st.KeyConfigured.Set(keyConfigured)
	st.invalidateAllProbes()

	// Sync L1 Decision Model & L3 General Planner fields
	if st.DecisionStrategy != nil {
		st.DecisionStrategy.Set(string(clean.Decision.EffectiveStrategy()))
	}
	if st.DecisionBackend != nil {
		st.DecisionBackend.Set(string(clean.Decision.EffectiveBackend()))
	}
	if st.DecisionGeminiModel != nil {
		m := strings.TrimSpace(clean.Decision.GeminiModel)
		if m == "" {
			m = config.DefaultDecisionGeminiModel
		}
		st.DecisionGeminiModel.Set(m)
	}
	if st.DecisionClefAccountID != nil {
		st.DecisionClefAccountID.Set(clean.Decision.ClefAccountID)
	}
	if st.DecisionClefModel != nil {
		m := strings.TrimSpace(clean.Decision.ClefModel)
		if m == "" {
			m = config.DefaultDecisionClefModel
		}
		st.DecisionClefModel.Set(m)
	}
	if st.DecisionStructuredURL != nil {
		u := strings.TrimSpace(clean.Decision.StructuredURL)
		if u == "" {
			u = config.DefaultDecisionStructuredURL
		}
		st.DecisionStructuredURL.Set(u)
	}
	if st.DecisionStructuredModel != nil {
		m := strings.TrimSpace(clean.Decision.StructuredModel)
		if m == "" {
			m = config.DefaultDecisionStructuredModel
		}
		st.DecisionStructuredModel.Set(m)
	}
	if !preserveDrafts && st.DecisionKeyDraft != nil {
		st.DecisionKeyDraft.Set("")
	}
	if st.DecisionKeyConfigured != nil && st.OnProviderChanged != nil {
		sk := clean.Decision.ActiveSecretKey()
		configured := sk != "" && st.OnProviderChanged(sk)
		if !configured && clean.Decision.EffectiveBackend() == config.DecisionBackendGemini {
			configured = st.OnProviderChanged(config.SecretKeyGeminiAPIKey)
		}
		st.DecisionKeyConfigured.Set(configured)
	}
	st.setDecisionConnResult("", false)

	if st.PlannerEnabled != nil {
		st.PlannerEnabled.Set(clean.Planner.Enabled)
	}
	if st.PlannerProtocol != nil {
		st.PlannerProtocol.Set(string(clean.Planner.EffectiveProtocol()))
	}
	if st.PlannerBaseURL != nil {
		u := strings.TrimSpace(clean.Planner.BaseURL)
		if u == "" {
			u = config.DefaultPlannerBaseURL
		}
		st.PlannerBaseURL.Set(u)
	}
	if st.PlannerModel != nil {
		m := strings.TrimSpace(clean.Planner.Model)
		if m == "" {
			m = config.DefaultPlannerModel
		}
		st.PlannerModel.Set(m)
	}
	if !preserveDrafts && st.PlannerKeyDraft != nil {
		st.PlannerKeyDraft.Set("")
	}
	if st.PlannerKeyConfigured != nil && st.OnProviderChanged != nil {
		st.PlannerKeyConfigured.Set(st.OnProviderChanged(config.SecretKeyPlannerAPIKey))
	}
	if st.V030 != nil {
		st.V030.SyncFromConfig(clean)
	}
	if st.V041 != nil {
		st.V041.SyncFromConfig(clean)
	}
	if st.KeyVault != nil {
		if preserveDrafts {
			st.KeyVault.SyncFlagsFromConfig(clean)
		} else {
			st.KeyVault.SyncFromConfig(clean)
		}
	}
	if st.LocalLLM != nil {
		st.LocalLLM.SyncFromConfig(clean)
	}
	if st.OnProviderChanged != nil {
		st.refreshAllKeyStatuses()
	}
	st.setPlannerConnResult("", false)
	shareCopy := clean.Share
	st.ShareConfig.Set(&shareCopy)
	st.MicEnabled.Set(clean.Audio.MicEnabled)
	// HandsFree switch is wired to unified MicArbiter + SleepWake + EchoGate continuous capture (v0.5.1).
	st.HandsFree.Set(clean.Audio.HandsFreeEnabled)
	route := string(clean.Audio.OutputRoute)
	if route == "" {
		route = string(config.AudioRouteUnknown)
	}
	st.OutputRoute.Set(route)
	st.ToggleMaxSecs.Set(strconv.Itoa(clean.Audio.MaxTogglePTTDurationSec))
	st.ProtectTerminal.Set(clean.Privacy.ProtectTerminals)
	if st.HideFromScreenShare != nil {
		st.HideFromScreenShare.Set(clean.Privacy.HideWindowsFromScreenShare)
	}
	st.MaxSessionMin.Set(strconv.Itoa(clean.Budget.MaxSessionMinutes))
	st.SoftCostUSD.Set(fmt.Sprintf("%.2f", clean.Budget.SoftCostWarningUSD))
	st.HardCostUSD.Set(fmt.Sprintf("%.2f", clean.Budget.HardCostLimitUSD))
	st.ReduceMotion.Set(clean.UI.ReduceMotion)
	if st.LiveBarDock != nil {
		st.LiveBarDock.Set(string(clean.UI.EffectiveLiveBarDock()))
	}
	st.setFeedback("", false)
	// Never clear Saving while an async OnSaveConfig is still in flight; bump syncGen
	// so any older in-flight completion will not clobber freshly synced edits.
	st.syncGen.Add(1)
}

func (st *SettingsState) currentDisplays() []DisplayChoice {
	if ptr := st.Displays.Get(); ptr != nil {
		return *ptr
	}
	return nil
}

func (st *SettingsState) currentShareConfig() config.ShareConfig {
	if ptr := st.ShareConfig.Get(); ptr != nil {
		return *ptr
	}
	return config.ShareConfig{AuthorizedDisplayIDs: []string{}}
}

func (st *SettingsState) isDisplaySelected(displayID string) bool {
	share := st.currentShareConfig()
	if share.DefaultShareMode == domain.ShareFollowActive && share.AuthorizedDisplayIDs == nil {
		return true
	}
	for _, id := range share.AuthorizedDisplayIDs {
		if id == displayID {
			return true
		}
	}
	return false
}

// ActiveSecretKey returns the allowlisted OS SecretKey for the currently selected provider.
func (st *SettingsState) ActiveSecretKey() config.SecretKey {
	switch config.ProviderID(st.Provider.Get()) {
	case config.ProviderQwen:
		return config.SecretKeyQwenAPIKey
	case config.ProviderGemini:
		return config.SecretKeyGeminiAPIKey
	case config.ProviderOpenAI:
		return config.SecretKeyOpenAIAPIKey
	case config.ProviderDoubao:
		return config.SecretKeyDoubaoAPIKey
	case config.ProviderCustom:
		return config.SecretKeyCustomAPIKey
	default:
		return ""
	}
}

// ActiveDecisionSecretKey returns the OS Keychain slot for the selected L1 Decision backend.
func (st *SettingsState) ActiveDecisionSecretKey() config.SecretKey {
	if st.DecisionBackend == nil {
		return ""
	}
	switch config.DecisionBackend(st.DecisionBackend.Get()) {
	case config.DecisionBackendGemini:
		return config.SecretKeyDecisionGeminiAPIKey
	case config.DecisionBackendClef:
		return config.SecretKeyDecisionClefAPIKey
	case config.DecisionBackendStructured:
		return config.SecretKeyDecisionCustomAPIKey
	case config.DecisionBackendOpenAI:
		return config.SecretKeyDecisionOpenAIAPIKey
	case config.DecisionBackendJev:
		return config.SecretKeyDecisionJevAPIKey
	default:
		return ""
	}
}

// ApplyCustomPreset fills CustomProtocol, CustomBaseURL, and CustomModel from a quick preset.
// Clears only unsaved drafts when switching hosts; persisted credentials are reconciled on Save Changes.
func (st *SettingsState) ApplyCustomPreset(p CustomModelPreset) {
	if st.CustomBaseURL != nil && normalizedOriginFromURL(st.CustomBaseURL.Get()) != normalizedOriginFromURL(p.BaseURL) {
		st.clearDraftForSlot(config.SecretKeyCustomAPIKey)
	}
	if st.CustomProtocol != nil {
		st.CustomProtocol.Set(string(p.Protocol))
	}
	if st.CustomBaseURL != nil {
		st.CustomBaseURL.Set(p.BaseURL)
	}
	if st.CustomModel != nil {
		st.CustomModel.Set(p.Model)
	}
	st.setConnResult("", false)
	st.refreshAllKeyStatuses()
}

// ApplyDecisionStructuredPreset fills DecisionStructuredURL and DecisionStructuredModel from a quick preset.
func (st *SettingsState) ApplyDecisionStructuredPreset(p CustomModelPreset) {
	if st.DecisionStructuredURL != nil && normalizedOriginFromURL(st.DecisionStructuredURL.Get()) != normalizedOriginFromURL(p.BaseURL) {
		st.clearDraftForSlot(config.SecretKeyDecisionCustomAPIKey)
	}
	if st.DecisionStructuredURL != nil {
		st.DecisionStructuredURL.Set(p.BaseURL)
	}
	if st.DecisionStructuredModel != nil {
		st.DecisionStructuredModel.Set(p.Model)
	}
	st.setDecisionConnResult("", false)
	st.refreshAllKeyStatuses()
}

// ApplyPlannerPreset fills PlannerProtocol, PlannerBaseURL, and PlannerModel from a quick preset.
func (st *SettingsState) ApplyPlannerPreset(p CustomModelPreset) {
	if st.PlannerBaseURL != nil && normalizedOriginFromURL(st.PlannerBaseURL.Get()) != normalizedOriginFromURL(p.BaseURL) {
		st.clearDraftForSlot(config.SecretKeyPlannerAPIKey)
	}
	if st.PlannerProtocol != nil {
		st.PlannerProtocol.Set(string(p.Protocol))
	}
	if st.PlannerBaseURL != nil {
		st.PlannerBaseURL.Set(p.BaseURL)
	}
	if st.PlannerModel != nil {
		st.PlannerModel.Set(p.Model)
	}
	st.setPlannerConnResult("", false)
	st.refreshAllKeyStatuses()
}

func targetVendorForSecretKey(st *SettingsState, sk config.SecretKey) string {
	switch sk {
	case config.SecretKeyOpenAIAPIKey, config.SecretKeyDecisionOpenAIAPIKey:
		return "openai"
	case config.SecretKeyGeminiAPIKey, config.SecretKeyDecisionGeminiAPIKey:
		return "gemini"
	case config.SecretKeyQwenAPIKey:
		return "qwen"
	case config.SecretKeyDeepSeekAPIKey:
		return "deepseek"
	case config.SecretKeyAnthropicAPIKey:
		return "anthropic"
	case config.SecretKeyOpenRouterAPIKey, config.SecretKeyDecisionJevAPIKey:
		return "openrouter"
	case config.SecretKeyGroqAPIKey:
		return "groq"
	case config.SecretKeySiliconFlowAPIKey:
		return "siliconflow"
	case config.SecretKeyCustomAPIKey:
		if st != nil && st.CustomProtocol != nil && config.CustomProtocol(st.CustomProtocol.Get()) == config.CustomProtocolAnthropic {
			return "anthropic"
		}
	case config.SecretKeyPlannerAPIKey:
		if st != nil && st.PlannerProtocol != nil && config.CustomProtocol(st.PlannerProtocol.Get()) == config.CustomProtocolAnthropic {
			return "anthropic"
		}
	}
	return ""
}

func (st *SettingsState) saveDraftSecret(sk config.SecretKey, draftSig *ui.Signal[string], configuredSig *ui.Signal[bool]) error {
	c := copyFor(st.Lang.Get())
	if draftSig == nil {
		return nil
	}
	raw := []byte(strings.TrimSpace(draftSig.Get()))
	draftSig.Set("")
	defer config.ZeroBytes(raw)

	if sk == "" || len(raw) == 0 {
		st.setFeedback(c.SettingsKeyEmpty, true)
		return nil
	}
	if vendor := targetVendorForSecretKey(st, sk); vendor != "" {
		if mismatch := config.CheckAPIKeyPrefix(vendor, raw); mismatch != nil {
			st.setFeedback(v030Label(st.Lang.Get(), "prefix_mismatch"), true)
			return config.ErrInvalidConfig
		}
	}
	if st.OnSaveKey != nil {
		if err := st.OnSaveKey(sk, raw); err != nil {
			st.setFeedback(localizedSettingsError(st.Lang.Get(), err), true)
			return err
		}
	}
	if configuredSig != nil {
		configuredSig.Set(true)
	}
	if draftSig == st.DecisionKeyDraft {
		st.decCredRev.Add(1)
		st.invalidateDecisionProbe()
	} else if draftSig == st.PlannerKeyDraft {
		st.planCredRev.Add(1)
		st.invalidatePlannerProbe()
	}
	st.setFeedback(c.SettingsKeySaved, false)
	return nil
}

// ToggleDisplay updates ShareConfig strictly through config.ApplyDisplaySelection so nil
// ShareFollowActive privilege escalation and SharePinnedDisplay silent ignores are impossible.
func (st *SettingsState) ToggleDisplay(displayID string, selected bool) config.ShareConfig {
	choices := st.currentDisplays()
	visibleIDs := make([]string, 0, len(choices))
	for _, ch := range choices {
		visibleIDs = append(visibleIDs, ch.ID)
	}
	st.displaysEdited = true
	next, _ := config.ApplyDisplaySelection(st.currentShareConfig(), visibleIDs, displayID, selected)
	st.ShareConfig.Set(&next)
	return next
}

// SaveAPIKeyFromDraft copies the write-only active provider draft into a temporary []byte,
// invokes OnSaveKey, zeroes the []byte buffer, and drops UI Signal string references immediately.
func (st *SettingsState) SaveAPIKeyFromDraft() error {
	c := copyFor(st.Lang.Get())
	sk := st.ActiveSecretKey()
	rawStr := strings.TrimSpace(st.KeyDraft.Get())
	if rawStr == "" && st.KeyVault != nil && sk != "" {
		rawStr = strings.TrimSpace(st.KeyVault.DraftFor(sk).Get())
	}
	raw := []byte(rawStr)
	// Always drop Signal references immediately even on validation/store failure.
	st.KeyDraft.Set("")
	st.clearDraftForSlot(sk)
	defer config.ZeroBytes(raw)

	if sk == "" || len(raw) == 0 {
		st.setFeedback(c.SettingsKeyEmpty, true)
		return nil
	}
	if vendor := targetVendorForSecretKey(st, sk); vendor != "" {
		if mismatch := config.CheckAPIKeyPrefix(vendor, raw); mismatch != nil {
			st.setFeedback(v030Label(st.Lang.Get(), "prefix_mismatch"), true)
			return config.ErrInvalidConfig
		}
	}
	if st.OnSaveKey != nil {
		if err := st.OnSaveKey(sk, raw); err != nil {
			st.setFeedback(localizedSettingsError(st.Lang.Get(), err), true)
			return err
		}
	}
	st.KeyConfigured.Set(true)
	if st.KeyVault != nil {
		if sig := st.KeyVault.Configured[sk]; sig != nil {
			sig.Set(true)
		}
	}
	st.credRev.Add(1)
	st.decCredRev.Add(1)
	st.planCredRev.Add(1)
	st.invalidateAllProbes()
	st.refreshAllKeyStatuses()
	st.setFeedback(c.SettingsKeySaved, false)
	return nil
}

// BuildConfig constructs a validated config.Config snapshot from current UI Signals.
// Rejects malformed numeric strings explicitly instead of silently preserving stale values.
func (st *SettingsState) BuildConfig() (config.Config, error) {
	cfg := st.baseCfg.Clone()
	cfg.Provider.Active = config.ProviderID(strings.TrimSpace(st.Provider.Get()))
	cfg.Provider.QwenRegion = config.QwenRegion(strings.TrimSpace(st.QwenRegion.Get()))
	if st.QwenModel != nil {
		cfg.Provider.QwenModel = strings.TrimSpace(st.QwenModel.Get())
	}
	cfg.Provider.WorkspaceID = strings.TrimSpace(st.WorkspaceID.Get())
	if st.GeminiModel != nil {
		cfg.Provider.GeminiModel = strings.TrimSpace(st.GeminiModel.Get())
	}
	if st.OpenAIModel != nil {
		cfg.Provider.OpenAIModel = strings.TrimSpace(st.OpenAIModel.Get())
	}
	if st.DoubaoModel != nil {
		cfg.Provider.DoubaoModel = strings.TrimSpace(st.DoubaoModel.Get())
	}
	if st.DoubaoVoice != nil {
		cfg.Provider.DoubaoVoice = strings.TrimSpace(st.DoubaoVoice.Get())
	}
	if st.CustomProtocol != nil {
		cfg.Provider.CustomProtocol = config.CustomProtocol(strings.TrimSpace(st.CustomProtocol.Get()))
	}
	if st.CustomBaseURL != nil {
		cfg.Provider.CustomBaseURL = strings.TrimSpace(st.CustomBaseURL.Get())
	}
	if st.CustomModel != nil {
		cfg.Provider.CustomModel = strings.TrimSpace(st.CustomModel.Get())
	}

	if st.DecisionStrategy != nil {
		cfg.Decision.Strategy = config.DecisionStrategy(strings.TrimSpace(st.DecisionStrategy.Get()))
	}
	if st.DecisionBackend != nil {
		cfg.Decision.Backend = config.DecisionBackend(strings.TrimSpace(st.DecisionBackend.Get()))
	}
	if st.DecisionGeminiModel != nil {
		cfg.Decision.GeminiModel = strings.TrimSpace(st.DecisionGeminiModel.Get())
	}
	if st.DecisionClefAccountID != nil {
		cfg.Decision.ClefAccountID = strings.TrimSpace(st.DecisionClefAccountID.Get())
	}
	if st.DecisionClefModel != nil {
		cfg.Decision.ClefModel = strings.TrimSpace(st.DecisionClefModel.Get())
	}
	if st.DecisionStructuredURL != nil {
		cfg.Decision.StructuredURL = strings.TrimSpace(st.DecisionStructuredURL.Get())
	}
	if st.DecisionStructuredModel != nil {
		cfg.Decision.StructuredModel = strings.TrimSpace(st.DecisionStructuredModel.Get())
	}

	if st.PlannerEnabled != nil {
		cfg.Planner.Enabled = st.PlannerEnabled.Get()
	}
	if st.PlannerProtocol != nil {
		cfg.Planner.Protocol = config.CustomProtocol(strings.TrimSpace(st.PlannerProtocol.Get()))
	}
	if st.PlannerBaseURL != nil {
		cfg.Planner.BaseURL = strings.TrimSpace(st.PlannerBaseURL.Get())
	}
	if st.PlannerModel != nil {
		cfg.Planner.Model = strings.TrimSpace(st.PlannerModel.Get())
	}
	if st.V030 != nil {
		st.V030.ApplyToConfig(&cfg)
	}
	if st.V041 != nil {
		st.V041.ApplyToConfig(&cfg)
	}
	if st.LocalLLM != nil {
		st.LocalLLM.ApplyToConfig(&cfg)
	}

	share := st.currentShareConfig()
	if share.AuthorizedDisplayIDs == nil && (st.displaysEdited || share.DefaultShareMode != domain.ShareFollowActive) {
		share.AuthorizedDisplayIDs = []string{}
	}
	cfg.Share = share

	cfg.Audio.MicEnabled = st.MicEnabled.Get()
	cfg.Audio.HandsFreeEnabled = st.HandsFree.Get()
	cfg.Audio.OutputRoute = config.AudioOutputRoute(strings.TrimSpace(st.OutputRoute.Get()))

	secs, err := strconv.Atoi(strings.TrimSpace(st.ToggleMaxSecs.Get()))
	if err != nil {
		return config.Config{}, errInvalidNumericInput
	}
	cfg.Audio.MaxTogglePTTDurationSec = secs

	cfg.Privacy.ProtectTerminals = st.ProtectTerminal.Get()
	if st.HideFromScreenShare != nil {
		cfg.Privacy.HideWindowsFromScreenShare = st.HideFromScreenShare.Get()
	}
	mins, err := strconv.Atoi(strings.TrimSpace(st.MaxSessionMin.Get()))
	if err != nil {
		return config.Config{}, errInvalidNumericInput
	}
	cfg.Budget.MaxSessionMinutes = mins

	soft, err := strconv.ParseFloat(strings.TrimSpace(st.SoftCostUSD.Get()), 64)
	if err != nil {
		return config.Config{}, errInvalidNumericInput
	}
	cfg.Budget.SoftCostWarningUSD = soft

	hard, err := strconv.ParseFloat(strings.TrimSpace(st.HardCostUSD.Get()), 64)
	if err != nil {
		return config.Config{}, errInvalidNumericInput
	}
	cfg.Budget.HardCostLimitUSD = hard

	if st.LangPref != nil {
		cfg.UI.Language = string(NormalizeLanguagePref(string(st.LangPref.Get())))
	} else {
		cfg.UI.Language = string(st.Lang.Get())
	}
	if st.Theme != nil {
		cfg.UI.Theme = string(NormalizeThemeMode(string(st.Theme.Get())))
	}
	cfg.UI.ReduceMotion = st.ReduceMotion.Get()
	if st.LiveBarDock != nil {
		cfg.UI.LiveBarDock = config.LiveBarDock(strings.TrimSpace(st.LiveBarDock.Get()))
	}
	// Derive persisted Profile purely from effective configuration so BuildConfig() is 100%
	// side-effect free and manual edits never persist a stale preset ID (Codex P1-1 / P2-3).
	if matched := config.DetectProfile(cfg); matched != "" {
		cfg.Profile = matched
	} else {
		cfg.Profile = config.ProfileCustom
	}
	if err := cfg.Validate(); err != nil {
		return config.Config{}, err
	}
	return cfg, nil
}

var errInvalidNumericInput = errors.New("settings: invalid numeric input")

func localizedSettingsError(lang Language, err error) string {
	if err == nil {
		return ""
	}
	c := copyFor(lang)
	if errors.Is(err, errInvalidNumericInput) {
		return c.SettingsInvalidNum
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "workspace_id"):
		return c.ErrWorkspaceID
	case strings.Contains(msg, "qwen region"):
		return c.ErrQwenRegion
	case strings.Contains(msg, "plain http://"):
		return c.ErrPlainHTTP
	case strings.Contains(msg, "clef_account_id"):
		return c.ErrClefAccountID
	case strings.Contains(msg, "custom_base_url") || strings.Contains(msg, "planner.base_url") || strings.Contains(msg, "structured_base_url"):
		return c.ErrInvalidBaseURL
	case strings.Contains(msg, "custom_model") || strings.Contains(msg, "qwen_model") || strings.Contains(msg, "gemini_model") || strings.Contains(msg, "openai_model") || strings.Contains(msg, "clef_model") || strings.Contains(msg, "planner.model") || strings.Contains(msg, "structured_model"):
		return c.ErrInvalidModelID
	case errors.Is(err, config.ErrSecretNotFound) || strings.Contains(msg, "secret not found") || strings.Contains(msg, "empty api key"):
		return c.ErrSecretMissing
	case strings.Contains(msg, "unauthorized") || strings.Contains(msg, "401") || strings.Contains(msg, "403"):
		return c.ErrAuthFailed
	case strings.Contains(msg, "404"):
		return c.ErrEndpointNotFound
	case strings.Contains(msg, "429"):
		return c.ErrRateLimited
	case strings.Contains(msg, "max_toggle_ptt"):
		return c.ErrTogglePTTBounds
	case strings.Contains(msg, "max_session_minutes"):
		return c.ErrSessionMinBounds
	case strings.Contains(msg, "soft_cost"):
		return c.ErrSoftCostExceeds
	case errors.Is(err, config.ErrSecretStoreUnsupported) || strings.Contains(msg, "secret store") || strings.Contains(msg, "keychain") || strings.Contains(msg, "credential"):
		return c.ErrKeychainLocked
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "timed out") || strings.Contains(msg, "deadline exceeded"):
		return c.ErrProbeTimeout
	case strings.Contains(msg, "unreachable") || strings.Contains(msg, "tls") || strings.Contains(msg, "dial"):
		return c.ErrNetworkUnreachable
	default:
		return c.ErrGenericSettings
	}
}

// SettingsWindowOptions builds the unified native Glacier Control Center window.
// Caller MUST apply win.SetContentProtection(true) immediately upon creation.
func SettingsWindowOptions(state *SettingsState) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:         copyFor(state.Lang.Get()).SettingsTitle,
		Width:         1040,
		Height:        680,
		MinWidth:      920,
		MinHeight:     620,
		Hidden:        true,
		DisableResize: false,
		Content:       ui.View(func() { RenderSettings(state) }),
	}
}

var (
	ccShell = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(tokCanvas),
	)
	ccSidebar = s.Of(
		s.Width(214),
		s.Height(s.Fill),
		s.NoShrink(true),
		s.Background(tokSidebar),
		s.BorderWidth(0, 1, 0, 0),
		s.BorderColor(tokBorder),
		s.Padding(s.Pad(20, 12, 16, 12)),
		s.Gap(2),
	)
	ccNavItemBase = s.Of(
		s.Width(s.Fill),
		s.Padding(s.Pad(9, 12)),
		s.Gap(12),
		s.Align(s.Center),
		s.Radius(10),
		s.Cursor(s.CursorPointer),
		motionState,
	)
	ccContentScroll = s.Of(
		s.Width(s.Fill),
		s.Grow(1),
		s.Background(tokCanvas),
	)
	ccContentInner = s.Of(
		s.Width(s.Fill),
		s.Padding(s.Pad(16, 22, 16, 22)),
		s.Gap(12),
	)
	ccFooter = s.Of(
		s.Width(s.Fill),
		s.Padding(s.Pad(12, 22)),
		s.Gap(10),
		s.Align(s.Center),
		s.Background(tokSurface),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(tokBorder),
	)
	ccSegmentTrack = s.Of(
		s.Padding(3),
		s.Gap(2),
		s.Align(s.Center),
		s.Radius(12),
		s.Background(s.LightDark(s.Hex("#E9EFF7"), s.Hex("#1A263E"))),
	)
	ccInputStyle = s.Of(
		s.MinWidth(0),
		s.Radius(9),
		s.Padding(s.Pad(8, 12)),
		s.FontSize(13),
		s.Background(tokSurface),
		s.BorderWidth(1),
		s.BorderColor(s.LightDark(s.Hex("#D5DFEC"), s.Hex("#2A3B5A"))),
		s.TextColor(tokInkPrimary),
		s.PlaceholderColor(tokInkMuted),
	)
)

// renderSegmentedControl renders a crisp Apple/Glacier segmented selector.
func renderSegmentedControl(options []struct{ Value, Label string }, activeVal string, onSelect func(string)) {
	ui.Row().Style(ccSegmentTrack).Children(func() {
		for _, opt := range options {
			o := opt
			selected := o.Value == activeVal
			itemStyle := s.Of(
				s.Padding(s.Pad(7, 16)),
				s.Radius(9),
				s.Cursor(s.CursorPointer),
				s.Align(s.Center),
				s.Justify(s.Center),
				motionState,
			)
			txtColor := tokInkSecondary
			txtWeight := s.Medium
			if selected {
				itemStyle = s.Of(
					itemStyle,
					s.Background(tokSurface),
					s.Shadow(shadowCard),
				)
				txtColor = tokInkPrimary
				txtWeight = s.Semibold
			} else {
				itemStyle = s.Of(itemStyle, s.Background(s.Transparent), s.Hover(s.Background(s.LightDark(s.RGBA(255, 255, 255, 0.6), s.RGBA(255, 255, 255, 0.06)))))
			}
			ui.Row().Style(itemStyle).Label(o.Label).OnClick(func() {
				if onSelect != nil {
					onSelect(o.Value)
				}
			}).Children(func() {
				ui.Text(o.Label).Style(s.FontSize(14), s.FontWeight(txtWeight), s.TextColor(txtColor), s.NoWrap(true))
			})
		}
	})
}

func renderCompactSegmentedControl(options []struct{ Value, Label string }, activeVal string, onSelect func(string)) {
	ui.Row().Style(ccSegmentTrack).Children(func() {
		for _, opt := range options {
			o := opt
			selected := o.Value == activeVal
			itemStyle := s.Of(
				s.Padding(s.Pad(4, 10)),
				s.Radius(8),
				s.Cursor(s.CursorPointer),
				s.Align(s.Center),
				s.Justify(s.Center),
				motionState,
			)
			txtColor := tokInkSecondary
			txtWeight := s.Medium
			if selected {
				itemStyle = s.Of(
					itemStyle,
					s.Background(tokSurface),
					s.Shadow(shadowCard),
				)
				txtColor = tokInkPrimary
				txtWeight = s.Semibold
			} else {
				itemStyle = s.Of(itemStyle, s.Background(s.Transparent), s.Hover(s.Background(s.LightDark(s.RGBA(255, 255, 255, 0.6), s.RGBA(255, 255, 255, 0.06)))))
			}
			ui.Row().Style(itemStyle).Label(o.Label).OnClick(func() {
				if onSelect != nil {
					onSelect(o.Value)
				}
			}).Children(func() {
				ui.Text(o.Label).Style(s.FontSize(12), s.FontWeight(txtWeight), s.TextColor(txtColor), s.NoWrap(true))
			})
		}
	})
}

func renderCompactChip(label string, selected bool, onClick func()) {
	chipStyle := s.Of(
		s.Padding(s.Pad(7, 14)),
		s.Radius(999),
		s.Cursor(s.CursorPointer),
		s.Align(s.Center),
		s.Justify(s.Center),
		motionState,
	)
	txtCol := tokInkSecondary
	txtWt := s.Medium
	if selected {
		chipStyle = s.Of(
			chipStyle,
			s.Background(tokAccentSoft),
			s.BorderWidth(1),
			s.BorderColor(tokAccent),
		)
		txtCol = tokAccentInk
		txtWt = s.Semibold
	} else {
		chipStyle = s.Of(
			chipStyle,
			s.Background(tokSurface),
			s.BorderWidth(1),
			s.BorderColor(tokBorder),
			s.Hover(s.Background(tokSurfaceHover)),
		)
	}
	ui.Row().Style(chipStyle).Label(label).OnClick(func() {
		if onClick != nil {
			onClick()
		}
	}).Children(func() {
		ui.Text(label).Style(s.FontSize(14), s.FontWeight(txtWt), s.TextColor(txtCol), s.NoWrap(true))
	})
}

func permStatusTone(raw string) statusTone {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "granted", "not_required":
		return toneOK
	case "denied", "not_determined":
		return toneWarn
	default:
		return toneNeutral
	}
}

func parseResolutionToken(tok string) (string, bool) {
	clean := strings.Trim(strings.ToLower(strings.TrimSpace(tok)), "()[]")
	parts := strings.Split(clean, "x")
	if len(parts) != 2 {
		return "", false
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return "", false
	}
	return fmt.Sprintf("%d × %d", w, h), true
}

func splitDisplayMeta(choice DisplayChoice, c Copy) (name, meta string) {
	lbl := strings.TrimSpace(choice.Label)
	var res string
	if idx := strings.LastIndex(lbl, "("); idx > 0 && strings.HasSuffix(lbl, ")") {
		inner := strings.TrimSpace(lbl[idx+1 : len(lbl)-1])
		if parsed, ok := parseResolutionToken(inner); ok {
			res = parsed
		}
		lbl = strings.TrimSpace(lbl[:idx])
	}
	if fields := strings.Fields(lbl); len(fields) >= 2 {
		kept := make([]string, 0, len(fields))
		for _, f := range fields {
			if parsed, ok := parseResolutionToken(f); ok {
				if res == "" {
					res = parsed
				}
				continue
			}
			kept = append(kept, f)
		}
		if len(kept) > 0 {
			lbl = strings.Join(kept, " ")
		}
	}
	if lbl == "" || strings.HasPrefix(strings.ToLower(lbl), "display ") || strings.HasPrefix(lbl, `\\.\DISPLAY`) {
		if choice.Primary {
			name = c.DisplayPrimaryLabel
		} else {
			name = c.DisplayExternalLabel
		}
	} else {
		name = lbl
	}
	role := c.DisplayExternalLabel
	if choice.Primary {
		role = c.DisplayPrimaryLabel
	}
	if res != "" {
		return name, role + " · " + res
	}
	return name, role
}

// RenderSettings builds the 100% Native Signals Glacier Ceramic Control Center.
func RenderSettings(state *SettingsState) {
	ctx := ui.Current()
	mode := ThemeLight
	if state.Theme != nil {
		mode = state.Theme.Peek()
	}
	applyGlacierTheme(ctx, mode, false)
	if state.Theme != nil {
		ui.Watch(func() ThemeMode { return state.Theme.Get() }, func(next, _ ThemeMode) {
			applyGlacierTheme(ctx, next, false)
		})
	}
	if state.OnContext != nil {
		state.OnContext(ctx)
	}
	bindReduceMotion(ctx, state.ReduceMotion)

	// Refresh KeyConfigured and invalidate in-flight probes whenever any model/preset/key field changes (Astra R06).
	ui.Watch(state.Provider.Get, func(_, _ string) {
		state.KeyDraft.Set("")
		state.setFeedback("", false)
		state.invalidateProviderProbe()
		state.refreshAllKeyStatuses()
	})
	ui.Watch(state.providerProbeSignature, func(_, _ string) {
		state.invalidateProviderProbe()
	})
	ui.Watch(state.KeyDraft.Get, func(_, _ string) {
		state.credRev.Add(1)
		state.decCredRev.Add(1)
		state.planCredRev.Add(1)
		state.invalidateAllProbes()
	})
	// Bidirectional sync between CloudDecisionEnabled toggle and DecisionStrategy/DecisionBackend (Codex P2-3).
	if state.KeyVault != nil && state.KeyVault.CloudDecisionEnabled != nil {
		ui.Watch(state.KeyVault.CloudDecisionEnabled.Get, func(next, prev bool) {
			if next != prev && next != state.isCloudDecisionActive() {
				state.setCloudDecisionEnabled(next)
			}
		})
		ui.Watch(func() bool { return state.isCloudDecisionActive() }, func(active, _ bool) {
			if state.KeyVault.CloudDecisionEnabled.Peek() != active {
				state.KeyVault.CloudDecisionEnabled.Set(active)
			}
		})
	}
	if state.DecisionBackend != nil {
		ui.Watch(state.DecisionBackend.Get, func(_, _ string) {
			if state.DecisionKeyDraft != nil {
				state.DecisionKeyDraft.Set("")
			}
			state.invalidateDecisionProbe()
			state.refreshAllKeyStatuses()
		})
	}
	ui.Watch(state.decisionProbeSignature, func(_, _ string) {
		state.invalidateDecisionProbe()
	})
	if state.DecisionKeyDraft != nil {
		ui.Watch(state.DecisionKeyDraft.Get, func(_, _ string) {
			state.decCredRev.Add(1)
			state.invalidateDecisionProbe()
		})
	}
	ui.Watch(state.plannerProbeSignature, func(_, _ string) {
		state.invalidatePlannerProbe()
	})
	// Watch every unified KeyVault draft slot once so editing ANY vendor/role draft invalidates
	// dependent probes immediately (Codex P1-6).
	if state.KeyVault != nil {
		for _, sk := range allTrackedDraftSecretKeys {
			sig := state.KeyVault.Drafts[sk]
			if sig == nil {
				continue
			}
			ui.Watch(sig.Get, func(_, _ string) {
				state.credRev.Add(1)
				state.decCredRev.Add(1)
				state.planCredRev.Add(1)
				state.invalidateAllProbes()
			})
		}
	}
	// Clear unsaved host-bound drafts when URL origin changes (Codex P0-2), and initialize compatible
	// STT/TTS providers when toggled ON from defaults (Codex P2-4).
	if state.CustomBaseURL != nil {
		ui.Watch(func() string { return normalizedOriginFromURL(state.CustomBaseURL.Get()) }, func(next, prev string) {
			if prev != "" && next != "" && next != prev {
				state.clearDraftForSlot(config.SecretKeyCustomAPIKey)
				state.refreshAllKeyStatuses()
			}
		})
	}
	if state.PlannerBaseURL != nil {
		ui.Watch(func() string { return normalizedOriginFromURL(state.PlannerBaseURL.Get()) }, func(next, prev string) {
			if prev != "" && next != "" && next != prev {
				state.clearDraftForSlot(config.SecretKeyPlannerAPIKey)
				state.refreshAllKeyStatuses()
			}
		})
	}
	if state.DecisionStructuredURL != nil {
		ui.Watch(func() string { return normalizedOriginFromURL(state.DecisionStructuredURL.Get()) }, func(next, prev string) {
			if prev != "" && next != "" && next != prev {
				state.clearDraftForSlot(config.SecretKeyDecisionCustomAPIKey)
				state.refreshAllKeyStatuses()
			}
		})
	}
	if state.V030 != nil {
		ui.Watch(func() string { return normalizedOriginFromURL(state.V030.DecisionOpenAIURL.Get()) }, func(next, prev string) {
			if prev != "" && next != "" && next != prev {
				state.clearDraftForSlot(config.SecretKeyDecisionOpenAIAPIKey)
				state.refreshAllKeyStatuses()
			}
		})
		ui.Watch(state.V030.STTEnabled.Get, func(on, prev bool) {
			if on && !prev {
				cur := config.SpeechSTTProvider(strings.TrimSpace(state.V030.STTProvider.Peek()))
				if cur == "" || cur == config.SpeechSTTNone {
					state.V030.STTProvider.Set(string(config.SpeechSTTLocalWhisper))
				}
				if strings.TrimSpace(state.V030.STTBaseURL.Peek()) == "" {
					state.V030.STTBaseURL.Set(config.DefaultSTTBaseURL)
				}
				if strings.TrimSpace(state.V030.STTModel.Peek()) == "" {
					state.V030.STTModel.Set(config.DefaultSTTModel)
				}
			}
		})
		ui.Watch(state.V030.TTSEnabled.Get, func(on, prev bool) {
			if on && !prev {
				cur := config.SpeechTTSProvider(strings.TrimSpace(state.V030.TTSProvider.Peek()))
				if cur == "" || cur == config.SpeechTTSNone {
					state.V030.TTSProvider.Set(string(config.SpeechTTSOpenAICompat))
				}
				if strings.TrimSpace(state.V030.TTSBaseURL.Peek()) == "" {
					state.V030.TTSBaseURL.Set(config.DefaultTTSBaseURL)
				}
				if strings.TrimSpace(state.V030.TTSVoice.Peek()) == "" {
					state.V030.TTSVoice.Set(config.DefaultTTSVoice)
				}
			}
		})
	}

	reduceFn := func() bool {
		return state.ReduceMotion != nil && state.ReduceMotion.Get()
	}

	openURL := func(target string) {
		if state.OnOpenURL != nil {
			state.OnOpenURL(target)
			return
		}
		if ctx != nil {
			ctx.OpenURL(target)
		}
	}

	ui.Row().Style(ccShell).Children(func() {
		// 1. Left Glacier Ceramic Navigation Sidebar (216px).
		ui.Column().Style(ccSidebar).Children(func() {
			// Brand Header
			ui.Row().Style(s.Width(s.Fill), s.Padding(s.Pad(2, 10, 22, 10)), s.Gap(11), s.Align(s.Center)).Children(func() {
				ui.Image(iconBrandLogo).Style(s.Width(34), s.Height(34), s.NoShrink(true))
				ui.Text(func() string { return copyFor(state.Lang.Get()).AppTitle }).Style(
					s.FontSize(16),
					s.FontWeight(s.Semibold),
					s.TextColor(tokInkPrimary),
					s.LetterSpacing(-0.3),
				)
			})

			// 7 Clean Navigation Pills
			ui.Dynamic(func() {
				c := copyFor(state.Lang.Get())
				active := TabModels
				if state.ActiveTab != nil {
					active = state.ActiveTab.Get()
				}
				navItems := []struct {
					Tab   SettingsTab
					Icon  string
					Label string
				}{
					{TabGeneral, icoNavGeneral, c.NavGeneral},
					{TabModels, icoNavModels, c.NavModels},
					{TabScreenPerms, icoNavScreen, c.NavScreenPerms},
					{TabVoice, icoNavVoice, c.NavVoice},
					{TabPrivacyBudget, icoNavPrivacy, c.NavPrivacyBudget},
					{TabPracticeReplay, icoNavPractice, c.NavPracticeReplay},
					{TabAbout, icoNavAbout, c.NavAbout},
				}
				for _, item := range navItems {
					it := item
					isActive := it.Tab == active
					rowStyle := ccNavItemBase
					txtCol := tokInkSecondary
					txtWt := s.Medium
					if isActive {
						rowStyle = s.Of(
							ccNavItemBase,
							s.Background(tokSurface),
							s.Shadow(shadowCard),
						)
						txtCol = tokInkPrimary
						txtWt = s.Semibold
					} else {
						rowStyle = s.Of(ccNavItemBase, s.Background(s.Transparent), s.Hover(s.Background(s.LightDark(s.RGBA(255, 255, 255, 0.55), s.RGBA(255, 255, 255, 0.05)))))
					}
					ui.Row().Style(rowStyle).Label(it.Label).OnClick(func() {
						if state.ActiveTab != nil {
							state.ActiveTab.Set(it.Tab)
						}
					}).Children(func() {
						renderNavIcon(it.Icon, 22)
						ui.Text(it.Label).Style(s.FontSize(14), s.FontWeight(txtWt), s.TextColor(txtCol), s.NoWrap(true))
					})
				}
			})

			ui.Spacer()

			// Calm Read-Only Safety Indicator at sidebar base
			ui.Row().Style(s.Padding(s.Pad(8, 12)), s.Gap(8), s.Align(s.Center), s.Radius(999), s.Background(tokStatusOKBg)).Children(func() {
				ui.Icon(iconShield).Style(s.Width(15), s.Height(15), s.TextColor(tokStatusOKFg))
				ui.Text(func() string { return copyFor(state.Lang.Get()).ModeTutor }).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(tokStatusOKFg))
			})
		})

		// 2. Right Workspace Column (Scrollable Content + Sticky Footer).
		ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.Background(tokCanvas)).Children(func() {
			ui.ScrollView().Style(ccContentScroll).Children(func() {
				ui.Column().Style(ccContentInner).Children(func() {
					activeTabFn := func() SettingsTab {
						if state.ActiveTab != nil {
							return state.ActiveTab.Get()
						}
						return TabModels
					}
					// The page entrance is keyed to the active tab only; edits inside a tab re-render the
					// nested Dynamic without replaying the fade-and-rise.
					ui.DynamicOn(activeTabFn, func(SettingsTab) {
						ui.Column().Style(s.Width(s.Fill), s.Gap(18), motionPageEnter).Children(func() {
							ui.Dynamic(func() {
								lang := state.Lang.Get()
								c := copyFor(lang)
								tab := activeTabFn()
								switch tab {
								case TabGeneral:
									renderGeneralTab(state, c)
								case TabModels:
									renderModelsTab(ctx, state, c, openURL)
								case TabScreenPerms:
									renderScreenPermsTab(state, lang, c)
								case TabVoice:
									renderVoiceTab(state, c)
								case TabPrivacyBudget:
									renderPrivacyBudgetTab(state, c)
								case TabPracticeReplay:
									renderPracticeReplayTab(state, lang, c)
								case TabAbout:
									renderAboutTab(ctx, state, c, reduceFn, openURL)
								}
							})
						})
					})
				})
			})

			// Sticky Bottom Action Bar (Feedback + Unsaved Key Draft Reminder + Close + Primary Save Changes)
			ui.Row().Style(ccFooter).Children(func() {
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
					ui.Dynamic(func() {
						msg := strings.TrimSpace(state.FeedbackText.Get())
						if msg != "" {
							col := tokStatusOKFg
							if state.FeedbackError != nil && state.FeedbackError.Get() {
								col = tokStatusDangerFg
							}
							ui.Text(msg).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(col), s.MaxLines(2), s.Grow(1), s.MinWidth(0))
							return
						}
						if state.HasUnsavedKeyDrafts() {
							ui.Text(unsavedKeyDraftHint(state.Lang.Get())).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokStatusWarnFg), s.MaxLines(2), s.Grow(1), s.MinWidth(0))
						}
					})
				})
				ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(func() string {
					return copyFor(state.Lang.Get()).SettingsCloseBtn
				}).OnClick(func() {
					state.ClearDraft()
					if state.OnClose != nil {
						state.OnClose()
					}
				}).Children(func() {
					ui.Text(func() string { return copyFor(state.Lang.Get()).SettingsCloseBtn }).Style(
						s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true),
					)
				})

				ui.Row().Style(stylePrimaryPillBtn, s.NoShrink(true)).Label(func() string {
					return copyFor(state.Lang.Get()).SettingsSaveBtn
				}).Disabled(func() bool {
					return state.Saving != nil && state.Saving.Get()
				}).OnClick(func() {
					// Transactional single-CTA Save Changes (Codex P0-2 / P1-1 / P2-2):
					// 1) Pure config validation.
					// 2) Pre-validate and stage ALL key drafts (zero partial writes on prefix mismatch).
					// 3) Reconcile stale host-bound secrets (abort without advancing host on deletion failure).
					// 4) Persist config, then commit staged keys (zeroing every temporary []byte buffer).
					cfg, err := state.BuildConfig()
					if err != nil {
						// Preserve typed API key drafts on unrelated config validation errors so users never lose keys!
						state.setFeedback(localizedSettingsError(state.Lang.Get(), err), true)
						return
					}
					staged, stageMsg, stageErr := state.stageAllPendingKeyDrafts(cfg)
					if stageErr != nil {
						zeroStagedKeys(staged)
						state.setFeedback(stageMsg, true)
						return
					}
					staleHosts := state.changedHostOrigins(cfg)
					if state.OnSaveConfig != nil {
						if state.Saving != nil {
							state.Saving.Set(true)
						}
						mySaveGen := state.saveGen.Add(1)
						mySyncGen := state.syncGen.Load()
						go func(nextCfg config.Config, stale map[config.SecretKey]string, keys []stagedKeyEntry, sGen, yGen uint64) {
							defer zeroStagedKeys(keys)
							clearedHosts := make(map[config.SecretKey]string, len(stale))
							var saveErr error
							if state.OnClearKey != nil {
								for _, sk := range hostBoundSecretSlotOrder {
									newOrigin, ok := stale[sk]
									if !ok {
										continue
									}
									if err := state.OnClearKey(sk); err != nil {
										saveErr = err
										break
									}
									clearedHosts[sk] = newOrigin
								}
							} else {
								for sk, newOrigin := range stale {
									clearedHosts[sk] = newOrigin
								}
							}
							cfgCommitted := false
							if saveErr == nil {
								saveErr = state.OnSaveConfig(nextCfg)
								cfgCommitted = saveErr == nil
							}
							savedKeys := make([]config.SecretKey, 0, len(keys))
							if saveErr == nil && state.OnSaveKey != nil {
								for _, entry := range keys {
									if err := state.OnSaveKey(entry.Key, entry.Raw); err != nil {
										saveErr = err
										break
									}
									savedKeys = append(savedKeys, entry.Key)
								}
							}
							ctx.Post(func() {
								if state.V030 != nil && state.V030.lastHostBySlot != nil {
									for sk, orig := range clearedHosts {
										state.V030.lastHostBySlot[sk] = orig
									}
								}
								if len(clearedHosts) > 0 || len(savedKeys) > 0 {
									state.credRev.Add(1)
									state.decCredRev.Add(1)
									state.planCredRev.Add(1)
									state.invalidateAllProbes()
								}
								if state.KeyVault != nil {
									for _, sk := range savedKeys {
										// Clear UI draft ONLY after that slot actually persisted (Pi S2 P1-1).
										state.clearDraftForSlot(sk)
										if sig := state.KeyVault.Configured[sk]; sig != nil {
											sig.Set(true)
										}
										if sk == state.ActiveSecretKey() && state.KeyConfigured != nil {
											state.KeyConfigured.Set(true)
										}
									}
								}
								state.refreshAllKeyStatuses()
								if state.saveGen.Load() == sGen && state.Saving != nil {
									state.Saving.Set(false)
								}
								if state.saveGen.Load() != sGen || state.syncGen.Load() != yGen {
									return
								}
								if cfgCommitted {
									state.baseCfg = nextCfg.Clone()
								}
								if saveErr != nil {
									state.setFeedback(localizedSettingsError(state.Lang.Get(), saveErr), true)
									return
								}
								c := copyFor(state.Lang.Get())
								if nextCfg.Provider.Active != config.ProviderMock && len(nextCfg.Share.AuthorizedDisplayIDs) == 0 && nextCfg.Share.DefaultShareMode != domain.ShareFollowActive {
									state.setFeedback(c.SettingsNoDisplayWarn, false)
								} else {
									state.setFeedback(c.SettingsSavedOK, false)
								}
							})
						}(cfg, staleHosts, staged, mySaveGen, mySyncGen)
						return
					}
					// Synchronous save path (used when OnSaveConfig is nil in lightweight tests).
					defer zeroStagedKeys(staged)
					if err := state.ReconcileHostBoundSecrets(cfg); err != nil {
						state.refreshAllKeyStatuses()
						state.setFeedback(localizedSettingsError(state.Lang.Get(), err), true)
						return
					}
					for _, entry := range staged {
						if state.OnSaveKey != nil {
							if err := state.OnSaveKey(entry.Key, entry.Raw); err != nil {
								state.credRev.Add(1)
								state.decCredRev.Add(1)
								state.planCredRev.Add(1)
								state.invalidateAllProbes()
								state.refreshAllKeyStatuses()
								state.setFeedback(localizedSettingsError(state.Lang.Get(), err), true)
								return
							}
						}
						state.clearDraftForSlot(entry.Key)
						if state.KeyVault != nil {
							if sig := state.KeyVault.Configured[entry.Key]; sig != nil {
								sig.Set(true)
							}
						}
						if entry.Key == state.ActiveSecretKey() && state.KeyConfigured != nil {
							state.KeyConfigured.Set(true)
						}
					}
					if len(staged) > 0 {
						state.credRev.Add(1)
						state.decCredRev.Add(1)
						state.planCredRev.Add(1)
						state.invalidateAllProbes()
					}
					state.refreshAllKeyStatuses()
					state.baseCfg = cfg.Clone()
					state.setFeedback(copyFor(state.Lang.Get()).SettingsSavedOK, false)
				}).Children(func() {
					ui.Text(func() string { return copyFor(state.Lang.Get()).SettingsSaveBtn }).Style(
						s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true),
					)
				})
			})
		})
	})
}

func renderGeneralTab(state *SettingsState, c Copy) {
	ui.Text(c.NavGeneral).Style(stylePageTitle)

	ui.Column().Style(styleCard).Children(func() {
		// Language Picker (Follow System + 8 native languages, clean wrapped grid)
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			ui.Text(c.SettingsLangLabel).Style(styleBodyLabel)
			curPref := state.Lang.Get()
			if state.LangPref != nil {
				curPref = state.LangPref.Get()
			}
			opts := SupportedLanguageOptions(c)
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
				for _, opt := range opts {
					o := opt
					renderCompactChip(o.NativeLabel, o.Code == curPref, func() {
						if state.LangPref != nil {
							state.LangPref.Set(o.Code)
						}
						if state.OnLangPrefChange != nil {
							state.OnLangPrefChange(o.Code)
							return
						}
						resolved := ResolveEffectiveLanguage(o.Code)
						if state.Lang.Get() != resolved {
							state.Lang.Set(resolved)
							if state.OnLangChange != nil {
								state.OnLangChange(resolved)
							}
						}
					})
				}
			})
		})

		renderGlacierDivider()

		// Appearance Theme
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Text(c.SettingsAppearanceLabel).Style(styleBodyLabel)
			ui.Spacer()
			curTheme := ThemeLight
			if state.Theme != nil {
				curTheme = state.Theme.Get()
			}
			renderSegmentedControl([]struct{ Value, Label string }{
				{string(ThemeLight), c.ThemeLightLabel},
				{string(ThemeDark), c.ThemeDarkLabel},
				{string(ThemeSystem), c.ThemeSystemLabel},
			}, string(curTheme), func(val string) {
				next := NormalizeThemeMode(val)
				if state.Theme != nil && state.Theme.Get() != next {
					state.Theme.Set(next)
					if state.OnThemeChange != nil {
						state.OnThemeChange(next)
					}
				}
			})
		})

		renderGlacierDivider()

		// Floating LiveBar 1-click Restore Row
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Text(c.SettingsLiveBarRow).Style(styleBodyLabel)
			ui.Spacer()
			ui.Row().Style(styleGhostPillBtn).Label(c.SettingsShowLiveBarBtn).OnClick(func() {
				if state.OnShowLiveBar != nil {
					state.OnShowLiveBar()
				}
			}).Children(func() {
				ui.Icon(iconEye).Style(s.Width(14), s.Height(14), s.TextColor(tokAccent))
				ui.Text(c.SettingsShowLiveBarBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
			})
		})

		// LiveBar Dock Position (persisted & applied live across multi-monitor/notch safe areas)
		if state.LiveBarDock != nil {
			lang := state.Lang.Get()
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
				ui.Text(v050Label(lang, "livebar_dock_label")).Style(styleBodyLabel)
				ui.Spacer()
				renderSegmentedControl([]struct{ Value, Label string }{
					{string(config.LiveBarDockTopCenter), v050Label(lang, "dock_top_center")},
					{string(config.LiveBarDockBottomCenter), v050Label(lang, "dock_bottom_center")},
					{string(config.LiveBarDockTopRight), v050Label(lang, "dock_top_right")},
					{string(config.LiveBarDockTopLeft), v050Label(lang, "dock_top_left")},
				}, state.LiveBarDock.Get(), func(val string) {
					state.LiveBarDock.Set(val)
				})
			})
		}

		renderGlacierDivider()

		// Reduce Motion
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Text(c.SettingsReduceMotion).Style(styleBodyLabel)
			ui.Spacer()
			ui.Switch(state.ReduceMotion, "").Label(c.SettingsReduceMotion)
		})
	})

	// Global Shortcuts Card (MyGo beta.14 interactive ShortcutRecorder + conflict guard)
	ui.Text(c.SettingsShortcutsSec).Style(styleSectionTitle)
	ui.Column().Style(styleCard).Children(func() {
		renderInteractiveShortcutsCard(state, c)
	})
}

func renderShortcutRow(label string, keys []string) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.Text(label).Style(styleBodyLabel)
		ui.Spacer()
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			for _, k := range keys {
				ui.Box().Style(styleKeycap).Children(func() {
					ui.Text(k).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkSecondary), s.NoWrap(true))
				})
			}
		})
	})
}

func renderModelsTab(ctx *ui.Context, state *SettingsState, c Copy, openURL func(string)) {
	renderModelsTabV042(ctx, state, c, openURL)
}

func renderAboutTab(ctx *ui.Context, state *SettingsState, c Copy, reduceFn func() bool, openURL func(string)) {
	ui.Text(c.NavAbout).Style(stylePageTitle)

	// Brand Hero Card
	ui.Column().Style(styleCard, s.Align(s.Center), s.Padding(s.Pad(24, 24))).Children(func() {
		ui.Image(iconBrandLogo).Style(s.Width(64), s.Height(64), s.NoShrink(true))
		ui.Text(c.AppTitle).Style(
			s.FontSize(20),
			s.FontWeight(s.Semibold),
			s.TextColor(tokInkPrimary),
			s.LetterSpacing(-0.3),
		)
		ui.Text(c.AboutTagline).Style(s.FontSize(14), s.TextColor(tokInkSecondary), s.TextAlign(s.Center))

		ui.Row().Style(s.Gap(8), s.Wrap(true), s.Justify(s.Center)).Children(func() {
			for _, badge := range []string{
				c.AboutVersionLabel + " v" + AppVersion,
				runtime.GOOS + "/" + runtime.GOARCH,
				"Apache-2.0",
			} {
				b := badge
				ui.Box().Style(
					s.Padding(s.Pad(4, 11)),
					s.Radius(999),
					s.Background(tokSurfaceSubtle),
					s.BorderWidth(1),
					s.BorderColor(tokBorder),
				).Children(func() {
					ui.Text(b).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkSecondary), s.NoWrap(true))
				})
			}
		})
	})

	// Official Links Card (https://dive.makeup + GitHub)
	ui.Column().Style(styleCard).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			renderIconTile(iconGlobe, tokAccentSoft, tokAccent)
			ui.Column().Style(s.Gap(2), s.Grow(1)).Children(func() {
				ui.Text(c.AboutWebsiteLabel).Style(styleBodyLabel)
				ui.Text(OfficialWebsiteURL).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokAccentInk))
			})
			ui.Row().Style(stylePrimaryPillBtn, s.NoShrink(true)).Label(c.AboutVisitWebsiteBtn).OnClick(func() {
				openURL(OfficialWebsiteURL)
			}).Children(func() {
				ui.Icon(iconExternalLink).Style(s.Width(13), s.Height(13), s.TextColor(s.Hex("#FFFFFF")))
				ui.Text(c.AboutVisitWebsiteBtn).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
			})
		})

		renderGlacierDivider()

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			renderIconTile(iconLayers, tokSurfaceSubtle, tokInkSecondary)
			ui.Column().Style(s.Gap(2), s.Grow(1)).Children(func() {
				ui.Text(c.AboutRepoLabel).Style(styleBodyLabel)
				ui.Text(GitHubRepoURL).Style(styleMutedCaption)
			})
			ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(c.AboutOpenGitHubBtn).OnClick(func() {
				openURL(GitHubRepoURL)
			}).Children(func() {
				ui.Icon(iconExternalLink).Style(s.Width(13), s.Height(13), s.TextColor(tokInkSecondary))
				ui.Text(c.AboutOpenGitHubBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
			})
		})
	})

	// Opt-In Software Updates Card
	renderAboutUpdateCard(ctx, state, openURL)

	// Gate 2d Compliant Sanitized Support Report Card (read-only preview + atomic 0600 file export, zero Clipboard)
	renderAboutSupportReportCard(ctx, state)

	// Clean-Room & Security Notice
	ui.Row().Style(styleCard, s.Align(s.Center), s.Gap(12)).Children(func() {
		renderIconTile(iconShield, tokStatusOKBg, tokStatusOKFg)
		ui.Text(c.AboutCleanRoomNote).Style(s.FontSize(12), s.TextColor(tokInkSecondary), s.Grow(1))
	})
}

func renderAboutSupportReportCard(ctx *ui.Context, state *SettingsState) {
	lang := state.Lang.Get()
	ui.Column().Style(styleCard, s.Gap(10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			renderIconTile(iconShield, tokAccentSoft, tokAccent)
			ui.Column().Style(s.Gap(2), s.Grow(1)).Children(func() {
				ui.Text(v050Label(lang, "support_report_title")).Style(styleBodyLabel)
				ui.Text(v050Label(lang, "support_report_desc")).Style(styleMutedCaption)
			})
		})
		ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Dynamic(func() {
				curLang := state.Lang.Get()
				hasPreview := state.SupportReportPreview != nil && strings.TrimSpace(state.SupportReportPreview.Get()) != ""
				label := v050Label(curLang, "support_report_preview")
				if hasPreview {
					label = v050Label(curLang, "support_report_hide")
				}
				ui.Row().Style(styleGhostPillBtn).Label(label).OnClick(func() {
					if hasPreview {
						state.SupportReportPreview.Set("")
						return
					}
					if state.OnBuildSupportReport == nil {
						return
					}
					go func() {
						txt, err := state.OnBuildSupportReport()
						ctx.Post(func() {
							if err != nil {
								state.SupportReportStatus.Set(err.Error())
								state.SupportReportError.Set(true)
								return
							}
							state.SupportReportError.Set(false)
							state.SupportReportPreview.Set(txt)
						})
					}()
				}).Children(func() {
					ui.Text(label).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
				})
			})
			exportLabel := v050Label(lang, "support_report_export")
			ui.Row().Style(stylePrimaryPillBtn).Label(exportLabel).OnClick(func() {
				if state.OnExportSupportReport == nil {
					return
				}
				go func() {
					txt, outPath, err := state.OnExportSupportReport()
					ctx.Post(func() {
						if err != nil {
							state.SupportReportStatus.Set(err.Error())
							state.SupportReportError.Set(true)
							return
						}
						state.SupportReportError.Set(false)
						state.SupportReportPreview.Set(txt)
						state.SupportReportStatus.Set(v050Label(state.Lang.Get(), "support_report_exported") + outPath)
					})
				}()
			}).Children(func() {
				ui.Text(exportLabel).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
			})
		})
		ui.Dynamic(func() {
			if state.SupportReportStatus == nil {
				return
			}
			msg := strings.TrimSpace(state.SupportReportStatus.Get())
			if msg == "" {
				return
			}
			col := tokStatusOKFg
			if state.SupportReportError != nil && state.SupportReportError.Get() {
				col = tokStatusDangerFg
			}
			ui.Text(msg).Style(s.FontSize(12), s.TextColor(col))
		})
		ui.Dynamic(func() {
			if state.SupportReportPreview == nil {
				return
			}
			preview := strings.TrimSpace(state.SupportReportPreview.Get())
			if preview == "" {
				return
			}
			ui.Box().Style(
				s.Width(s.Fill),
				s.Padding(s.Pad(10, 12)),
				s.Radius(10),
				s.Background(tokSurfaceSubtle),
				s.BorderWidth(1),
				s.BorderColor(tokBorder),
			).Children(func() {
				ui.Text(preview).Style(s.FontSize(11), s.TextColor(tokInkSecondary))
			})
		})
	})
}

func renderScreenPermsTab(state *SettingsState, lang Language, c Copy) {
	// Header Row + Right Recheck Ghost Button
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		ui.Text(c.NavScreenPerms).Style(stylePageTitle)
		ui.Spacer()
		ui.Row().Style(styleGhostPillBtn).Label(c.OnbRecheckBtn).OnClick(func() {
			if state.OnRecheckPerms != nil {
				state.OnRecheckPerms()
			}
		}).Children(func() {
			ui.Icon(iconRefresh).Style(s.Width(14), s.Height(14), s.TextColor(tokInkSecondary))
			ui.Text(c.OnbRecheckBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
		})
	})

	// Permissions Card
	srRaw := "unknown"
	micRaw := "unknown"
	if state.ScreenPermStatus != nil {
		srRaw = state.ScreenPermStatus.Get()
	}
	if state.MicPermStatus != nil {
		micRaw = state.MicPermStatus.Get()
	}
	srNotRequired := strings.EqualFold(strings.TrimSpace(srRaw), "not_required")
	srGranted := strings.EqualFold(strings.TrimSpace(srRaw), "granted") || srNotRequired
	micGranted := strings.EqualFold(strings.TrimSpace(micRaw), "granted") || strings.EqualFold(strings.TrimSpace(micRaw), "not_required")
	showRestart := !srGranted && ((state.ShowRestartButton != nil && state.ShowRestartButton.Get()) || runtime.GOOS == "darwin")

	srPillText := localizedPermissionStatus(lang, srRaw)
	if showRestart {
		srPillText = c.PermNeedsRestart
	}

	ui.Column().Style(styleCard).Children(func() {
		// Row 1: Screen Recording
		ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
			renderFluentTile(icoNavScreen)
			ui.Column().Style(s.Gap(4), s.Align(s.Start)).Children(func() {
				ui.Text(c.OnbScreenStatus).Style(styleBodyLabel)
				renderStatusPill(func() string { return srPillText }, func() statusTone {
					if showRestart {
						return toneWarn
					}
					return permStatusTone(srRaw)
				})
			})
			ui.Spacer()
			if showRestart {
				ui.Row().Style(stylePrimaryPillBtn).Label(c.OnbRestartBtn).OnClick(func() {
					if state.OnRestartAfterTCC != nil {
						state.OnRestartAfterTCC()
					}
				}).Children(func() {
					ui.Text(c.OnbRestartBtn).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
				})
			}
			if !srNotRequired {
				ui.Row().Style(styleGhostPillBtn).Label(c.SettingsSystemSettingsBtn).OnClick(func() {
					if state.OnOpenScreenSetting != nil {
						state.OnOpenScreenSetting()
					}
				}).Children(func() {
					ui.Text(c.SettingsSystemSettingsBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
				})
			}
		})

		renderGlacierDivider()

		// Row 2: Microphone
		ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
			renderFluentTile(icoNavVoice)
			ui.Column().Style(s.Gap(4), s.Align(s.Start)).Children(func() {
				ui.Text(c.OnbMicStatus).Style(styleBodyLabel)
				renderStatusPill(func() string { return localizedPermissionStatus(lang, micRaw) }, func() statusTone {
					return permStatusTone(micRaw)
				})
			})
			ui.Spacer()
			if micGranted {
				ui.Box().Style(s.Width(28), s.Height(28), s.Radius(14), s.Align(s.Center), s.Justify(s.Center), s.Background(tokStatusOKBg)).Children(func() {
					ui.Icon(iconCheck).Style(s.Width(14), s.Height(14), s.TextColor(tokStatusOKFg))
				})
			} else {
				ui.Row().Style(styleGhostPillBtn).Label(c.OnbOpenMicBtn).OnClick(func() {
					if state.OnOpenMicSetting != nil {
						state.OnOpenMicSetting()
					}
				}).Children(func() {
					ui.Text(c.OnbOpenMicBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
				})
			}
		})

		if state.PermStatusMsg != nil {
			if msg := strings.TrimSpace(state.PermStatusMsg.Get()); msg != "" {
				renderGlacierDivider()
				ui.Text(msg).Style(s.FontSize(12), s.TextColor(tokAccentInk))
			}
		}
	})

	// Visual Display Picker Section
	ui.Text(c.SettingsDisplaysSec).Style(styleSectionTitle)
	choices := state.currentDisplays()
	if len(choices) == 0 {
		ui.Row().Style(styleCard, s.Align(s.Center)).Children(func() {
			renderIconTile(iconMonitor, tokSurfaceSubtle, tokInkMuted)
			ui.Text(c.SettingsNoDisplays).Style(styleBodySub)
		})
		return
	}

	ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Wrap(true)).Children(func() {
		for _, ch := range choices {
			choice := ch
			selected := state.isDisplaySelected(choice.ID)
			dispName, dispRes := splitDisplayMeta(choice, c)
			clickLabel := choice.Label
			if clickLabel == "" {
				clickLabel = dispName
			}
			cardStyle := s.Of(
				s.MinWidth(210),
				s.Grow(1),
				s.Padding(12),
				s.Gap(10),
				s.Radius(14),
				s.Background(tokSurface),
				s.Cursor(s.CursorPointer),
			)
			if selected {
				cardStyle = s.Of(cardStyle, s.BorderWidth(2), s.BorderColor(tokAccent), s.Shadow(shadowCard))
			} else {
				cardStyle = s.Of(cardStyle, s.BorderWidth(1), s.BorderColor(tokBorder), s.Hover(s.Background(tokSurfaceSubtle)))
			}

			ui.Column().Style(cardStyle).Label(clickLabel).AccessSelected(selected).OnClick(func() {
				state.ToggleDisplay(choice.ID, !selected)
			}).Children(func() {
				screenGrad := gradMonitorNeutral
				screenBorder := tokBorder
				if selected {
					screenGrad = gradMonitorSelected
					screenBorder = tokAccent
				}
				ui.Column().Style(
					s.Width(s.Fill),
					s.Height(68),
					s.Padding(8),
					s.Radius(8),
					ui.GradientFill(screenGrad),
					s.BorderWidth(1),
					s.BorderColor(screenBorder),
				).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Width(42), s.Height(14), s.Radius(4), s.Background(s.RGBA(255, 255, 255, 0.72)))
						ui.Spacer()
						renderCheckCircle(selected)
					})
					ui.Spacer()
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
						ui.Box().Style(s.Width(54), s.Height(6), s.Radius(3), s.Background(s.RGBA(255, 255, 255, 0.78)))
					})
				})

				ui.Column().Style(s.Gap(2), s.Align(s.Start)).Children(func() {
					ui.Text(dispName).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary), s.NoWrap(true))
					ui.Text(dispRes).Style(styleMutedCaption)
				})
			})
		}
	})
}

func renderVoiceTab(state *SettingsState, c Copy) {
	ui.Text(c.SettingsAudioSec).Style(stylePageTitle)

	ui.Column().Style(styleCard).Children(func() {
		// Mic Enable
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Text(c.SettingsMicEnable).Style(styleBodyLabel)
			ui.Spacer()
			ui.Switch(state.MicEnabled, "").Label(c.SettingsMicEnable)
		})

		renderGlacierDivider()

		// Output Route Segmented Control
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Text(c.SettingsOutputRoute).Style(styleBodyLabel)
			ui.Spacer()
			renderSegmentedControl([]struct{ Value, Label string }{
				{string(config.AudioRouteUnknown), c.RouteAutoLabel},
				{string(config.AudioRouteHeadphones), c.RouteHeadphonesLabel},
				{string(config.AudioRouteSpeaker), c.RouteSpeakerLabel},
			}, state.OutputRoute.Get(), func(val string) {
				state.OutputRoute.Set(val)
			})
		})

		renderGlacierDivider()

		// Max Toggle-PTT Seconds with crisp quick presets + manual input (isolated in ui.Dynamic).
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(c.SettingsToggleMaxSec).Style(styleBodyLabel)
			ui.Spacer()
			ui.Dynamic(func() {
				renderSegmentedControl([]struct{ Value, Label string }{
					{"15", "15s"},
					{"45", "45s"},
					{"90", "90s"},
				}, strings.TrimSpace(state.ToggleMaxSecs.Get()), func(val string) {
					state.ToggleMaxSecs.Set(val)
				})
			})
			ui.TextInput(state.ToggleMaxSecs).Style(ccInputStyle, s.Width(64)).Label(c.SettingsToggleMaxSec)
		})

		renderGlacierDivider()

		// Hands-Free (v0.5.1 unified MicArbiter + SleepWake + EchoGate)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(c.SettingsHandsFree).Style(styleBodyLabel)
			ui.Box().Style(s.Padding(s.Pad(2, 8)), s.Radius(999), s.Background(tokAccentSoft), s.BorderWidth(1), s.BorderColor(tokBorder)).Children(func() {
				ui.Text(c.SettingsHandsFreeBadge).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(tokAccentInk))
			})
			ui.Spacer()
			ui.Switch(state.HandsFree, "").Label(c.SettingsHandsFree)
		})
	})
}

func renderPrivacyBudgetTab(state *SettingsState, c Copy) {
	ui.Text(c.SettingsPrivacySec).Style(stylePageTitle)

	// Privacy Protection Card
	ui.Column().Style(styleCard).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Text(c.SettingsProtectTerm).Style(styleBodyLabel)
			ui.Spacer()
			ui.Switch(state.ProtectTerminal, "").Label(c.SettingsProtectTerm)
		})

		if state.HideFromScreenShare != nil && runtime.GOOS != "linux" {
			renderGlacierDivider()
			stealthTitle, stealthDesc := hideFromScreenShareCopy(state.Lang.Get())
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
				ui.Column().Style(s.Gap(3), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text(stealthTitle).Style(styleBodyLabel)
					ui.Text(stealthDesc).Style(styleMutedCaption)
				})
				ui.Switch(state.HideFromScreenShare, "").Label(stealthTitle)
			})
		}

		renderGlacierDivider()

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			renderIconTile(iconShield, tokStatusOKBg, tokStatusOKFg)
			ui.Text(c.SettingsHardFloor).Style(s.FontSize(14), s.TextColor(tokInkSecondary), s.Grow(1))
		})
	})

	// Budget Guardrails Card
	ui.Text(c.SettingsBudgetSec).Style(styleSectionTitle)
	ui.Column().Style(styleCard).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(6)).Children(func() {
				ui.Text(c.SettingsBudgetMin).Style(styleBodySub)
				ui.TextInput(state.MaxSessionMin).Style(ccInputStyle, s.Width(s.Fill)).Label(c.SettingsBudgetMin)
			})
			ui.Column().Style(s.Grow(1), s.Gap(6)).Children(func() {
				ui.Text(c.SettingsBudgetSoft).Style(styleBodySub)
				ui.TextInput(state.SoftCostUSD).Style(ccInputStyle, s.Width(s.Fill)).Label(c.SettingsBudgetSoft)
			})
			ui.Column().Style(s.Grow(1), s.Gap(6)).Children(func() {
				ui.Text(c.SettingsBudgetHard).Style(styleBodySub)
				ui.TextInput(state.HardCostUSD).Style(ccInputStyle, s.Width(s.Fill)).Label(c.SettingsBudgetHard)
			})
		})
	})
}

func renderPracticeReplayTab(state *SettingsState, lang Language, c Copy) {
	ui.Text(c.NavPracticeReplay).Style(stylePageTitle)

	var completed []string
	if state.CompletedSandboxes != nil {
		if ptr := state.CompletedSandboxes.Get(); ptr != nil {
			completed = *ptr
		}
	}

	// Built-in Practice Sandboxes Card
	ui.Column().Style(styleCard).Children(func() {
		all := tutor.AllSandboxes()
		for i, sb := range all {
			spec := sb
			title := sandboxDisplayTitle(spec, lang)
			passed := slices.Contains(completed, spec.ID)
			if i > 0 {
				renderGlacierDivider()
			}
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
				renderSandboxThumb(spec.ID)
				ui.Column().Style(s.Gap(6), s.Grow(1), s.Align(s.Start)).Children(func() {
					ui.Text(title).Style(styleBodyLabel)
					renderStatusPill(func() string {
						if passed {
							return c.OnbSandboxPassed
						}
						return c.OnbSandboxPending
					}, func() statusTone {
						if passed {
							return toneOK
						}
						return toneNeutral
					})
				})
				ui.Row().Style(stylePrimaryPillBtn).Label(c.OnbRunSandboxBtn).OnClick(func() {
					if state.OnRunSandbox != nil {
						state.OnRunSandbox(spec.ID)
					}
				}).Children(func() {
					ui.Text(c.OnbRunSandboxBtn).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
				})
			})
		}
	})

	// Task Replay Card
	ui.Row().Style(styleCard, s.Align(s.Center)).Children(func() {
		renderFluentTile(icoNavPractice)
		ui.Text(c.SettingsReplayCardTitle).Style(styleBodyLabel)
		ui.Spacer()
		ui.Row().Style(styleGhostPillBtn).Label(c.SettingsOpenReplayBtn).OnClick(func() {
			if state.OnOpenReplay != nil {
				state.OnOpenReplay()
			}
		}).Children(func() {
			ui.Text(c.SettingsOpenReplayBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
		})
	})
}
