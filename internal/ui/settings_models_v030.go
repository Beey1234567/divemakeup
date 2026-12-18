package ui

import (
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
)

// V030ModelSection modularizes all Phase 1 (v0.3.0) multi-tier model signals (Profile,
// L2 Grounding, Standalone STT/TTS, VerifyMode, DisableThinking, ReasoningEffort,
// OpenRouter Realtime, Realtime Text-Only, Planner CLI Bridge, and BaseURL host tracking)
// outside the monolithic SettingsState file (Pi P2-3 / ZCode P2-6).
type V030ModelSection struct {
	Profile            *ui.Signal[string]
	DisableThinking    *ui.Signal[bool]
	ReasoningEffort    *ui.Signal[string]
	OpenRouterRealtime *ui.Signal[bool]
	RealtimeTextOnly   *ui.Signal[bool]
	DecisionVerifyMode *ui.Signal[string]
	DecisionOpenAIURL  *ui.Signal[string]
	DecisionOpenAIMod  *ui.Signal[string]
	DecisionJevURL     *ui.Signal[string]
	DecisionJevMod     *ui.Signal[string]

	// L2 Grounding
	GroundingEnabled *ui.Signal[bool]
	GroundingMode    *ui.Signal[string]
	GroundingBaseURL *ui.Signal[string]
	GroundingModel   *ui.Signal[string]

	// Standalone Speech STT/TTS
	STTEnabled  *ui.Signal[bool]
	STTProvider *ui.Signal[string]
	STTBaseURL  *ui.Signal[string]
	STTModel    *ui.Signal[string]
	TTSEnabled  *ui.Signal[bool]
	TTSProvider *ui.Signal[string]
	TTSBaseURL  *ui.Signal[string]
	TTSModel    *ui.Signal[string]
	TTSVoice    *ui.Signal[string]

	// Planner CLI Bridge (ADR-0006, executed solely in cmd/dive-runtime)
	PlannerCLIBridge *ui.Signal[string]
	FallbackEnabled  *ui.Signal[bool]

	// Track last persisted normalized BaseURL origins per host-bound secret slot so changing a host
	// reconciles stale credentials on Save without deleting them during preview/probes (Codex P0-2 / P1-1 / P1-3).
	lastHostBySlot map[config.SecretKey]string
}

// NewV030ModelSection creates reactive signals initialized from cfg.
func NewV030ModelSection(cfg config.Config) *V030ModelSection {
	sec := &V030ModelSection{
		Profile:            ui.NewSignal(string(cfg.Profile)),
		DisableThinking:    ui.NewSignal(cfg.Provider.DisableThinking),
		ReasoningEffort:    ui.NewSignal(cfg.Provider.ReasoningEffort),
		OpenRouterRealtime: ui.NewSignal(cfg.Provider.OpenRouterRealtime),
		RealtimeTextOnly:   ui.NewSignal(cfg.Speech.RealtimeTextOnly),
		DecisionVerifyMode: ui.NewSignal(string(cfg.Decision.EffectiveVerifyMode())),
		DecisionOpenAIURL:  ui.NewSignal(defaultIfEmpty(cfg.Decision.OpenAIURL, config.DefaultDecisionOpenAIURL)),
		DecisionOpenAIMod:  ui.NewSignal(defaultIfEmpty(cfg.Decision.OpenAIModel, config.DefaultDecisionOpenAIModel)),
		DecisionJevURL:     ui.NewSignal(defaultIfEmpty(cfg.Decision.JevURL, config.DefaultDecisionJevURL)),
		DecisionJevMod:     ui.NewSignal(defaultIfEmpty(cfg.Decision.JevModel, config.DefaultDecisionJevModel)),
		GroundingEnabled:   ui.NewSignal(cfg.Grounding.Enabled),
		GroundingMode:      ui.NewSignal(string(cfg.Grounding.EffectiveMode())),
		GroundingBaseURL:   ui.NewSignal(defaultIfEmpty(cfg.Grounding.BaseURL, config.DefaultGroundingBaseURL)),
		GroundingModel:     ui.NewSignal(defaultIfEmpty(cfg.Grounding.Model, config.DefaultGroundingModel)),
		STTEnabled:         ui.NewSignal(cfg.Speech.STTEnabled),
		STTProvider:        ui.NewSignal(string(cfg.Speech.EffectiveSTTProvider())),
		STTBaseURL:         ui.NewSignal(defaultIfEmpty(cfg.Speech.STTBaseURL, config.DefaultSTTBaseURL)),
		STTModel:           ui.NewSignal(defaultIfEmpty(cfg.Speech.STTModel, config.DefaultSTTModel)),
		TTSEnabled:         ui.NewSignal(cfg.Speech.TTSEnabled),
		TTSProvider:        ui.NewSignal(string(cfg.Speech.EffectiveTTSProvider())),
		TTSBaseURL:         ui.NewSignal(defaultIfEmpty(cfg.Speech.TTSBaseURL, config.DefaultTTSBaseURL)),
		TTSModel:           ui.NewSignal(defaultIfEmpty(cfg.Speech.TTSModel, config.DefaultTTSModel)),
		TTSVoice:           ui.NewSignal(defaultIfEmpty(cfg.Speech.TTSVoice, config.DefaultTTSVoice)),
		PlannerCLIBridge:   ui.NewSignal(string(cfg.Planner.CLIBridge)),
		FallbackEnabled:    ui.NewSignal(cfg.Fallback.Enabled),
		lastHostBySlot:     hostOriginsForConfig(cfg),
	}
	return sec
}

func hostOriginsForConfig(cfg config.Config) map[config.SecretKey]string {
	return map[config.SecretKey]string{
		config.SecretKeyCustomAPIKey:         normalizedOriginFromURL(defaultIfEmpty(cfg.Provider.CustomBaseURL, config.DefaultCustomBaseURL)),
		config.SecretKeyPlannerAPIKey:        normalizedOriginFromURL(defaultIfEmpty(cfg.Planner.BaseURL, config.DefaultPlannerBaseURL)),
		config.SecretKeyDecisionCustomAPIKey: normalizedOriginFromURL(defaultIfEmpty(cfg.Decision.StructuredURL, config.DefaultDecisionStructuredURL)),
		config.SecretKeyDecisionOpenAIAPIKey: normalizedOriginFromURL(defaultIfEmpty(cfg.Decision.OpenAIURL, config.DefaultDecisionOpenAIURL)),
		config.SecretKeyDecisionJevAPIKey:    normalizedOriginFromURL(defaultIfEmpty(cfg.Decision.JevURL, config.DefaultDecisionJevURL)),
		config.SecretKeyGroundingAPIKey:      normalizedOriginFromURL(defaultIfEmpty(cfg.Grounding.BaseURL, config.DefaultGroundingBaseURL)),
		config.SecretKeySTTAPIKey:            normalizedOriginFromURL(defaultIfEmpty(cfg.Speech.STTBaseURL, config.DefaultSTTBaseURL)),
		config.SecretKeyTTSAPIKey:            normalizedOriginFromURL(defaultIfEmpty(cfg.Speech.TTSBaseURL, config.DefaultTTSBaseURL)),
	}
}

func normalizedOriginFromURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

func defaultIfEmpty(v, fallback string) string {
	if s := strings.TrimSpace(v); s != "" {
		return s
	}
	return fallback
}

func normalizedHostFromURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// SyncFromConfig updates all v0.3.0 signals symmetrically from cfg.
func (m *V030ModelSection) SyncFromConfig(cfg config.Config) {
	if m == nil {
		return
	}
	m.Profile.Set(string(cfg.Profile))
	m.DisableThinking.Set(cfg.Provider.DisableThinking)
	m.ReasoningEffort.Set(cfg.Provider.ReasoningEffort)
	m.OpenRouterRealtime.Set(cfg.Provider.OpenRouterRealtime)
	m.RealtimeTextOnly.Set(cfg.Speech.RealtimeTextOnly)
	m.DecisionVerifyMode.Set(string(cfg.Decision.EffectiveVerifyMode()))
	m.DecisionOpenAIURL.Set(defaultIfEmpty(cfg.Decision.OpenAIURL, config.DefaultDecisionOpenAIURL))
	m.DecisionOpenAIMod.Set(defaultIfEmpty(cfg.Decision.OpenAIModel, config.DefaultDecisionOpenAIModel))
	m.DecisionJevURL.Set(defaultIfEmpty(cfg.Decision.JevURL, config.DefaultDecisionJevURL))
	m.DecisionJevMod.Set(defaultIfEmpty(cfg.Decision.JevModel, config.DefaultDecisionJevModel))
	m.GroundingEnabled.Set(cfg.Grounding.Enabled)
	m.GroundingMode.Set(string(cfg.Grounding.EffectiveMode()))
	m.GroundingBaseURL.Set(defaultIfEmpty(cfg.Grounding.BaseURL, config.DefaultGroundingBaseURL))
	m.GroundingModel.Set(defaultIfEmpty(cfg.Grounding.Model, config.DefaultGroundingModel))
	m.STTEnabled.Set(cfg.Speech.STTEnabled)
	m.STTProvider.Set(string(cfg.Speech.EffectiveSTTProvider()))
	m.STTBaseURL.Set(defaultIfEmpty(cfg.Speech.STTBaseURL, config.DefaultSTTBaseURL))
	m.STTModel.Set(defaultIfEmpty(cfg.Speech.STTModel, config.DefaultSTTModel))
	m.TTSEnabled.Set(cfg.Speech.TTSEnabled)
	m.TTSProvider.Set(string(cfg.Speech.EffectiveTTSProvider()))
	m.TTSBaseURL.Set(defaultIfEmpty(cfg.Speech.TTSBaseURL, config.DefaultTTSBaseURL))
	m.TTSModel.Set(defaultIfEmpty(cfg.Speech.TTSModel, config.DefaultTTSModel))
	m.TTSVoice.Set(defaultIfEmpty(cfg.Speech.TTSVoice, config.DefaultTTSVoice))
	m.PlannerCLIBridge.Set(string(cfg.Planner.CLIBridge))
	m.FallbackEnabled.Set(cfg.Fallback.Enabled)
	m.lastHostBySlot = hostOriginsForConfig(cfg)
}

// ApplyToConfig writes all v0.3.0 signals symmetrically into cfg without mutating any UI signals.
func (m *V030ModelSection) ApplyToConfig(cfg *config.Config) {
	if m == nil || cfg == nil {
		return
	}
	cfg.Profile = config.ProfileID(strings.TrimSpace(m.Profile.Get()))
	cfg.Provider.DisableThinking = m.DisableThinking.Get()
	cfg.Provider.ReasoningEffort = strings.TrimSpace(m.ReasoningEffort.Get())
	cfg.Provider.OpenRouterRealtime = m.OpenRouterRealtime.Get()
	cfg.Speech.RealtimeTextOnly = m.RealtimeTextOnly.Get()
	cfg.Decision.VerifyMode = config.VerifyMode(strings.TrimSpace(m.DecisionVerifyMode.Get()))
	cfg.Decision.OpenAIURL = strings.TrimSpace(m.DecisionOpenAIURL.Get())
	cfg.Decision.OpenAIModel = strings.TrimSpace(m.DecisionOpenAIMod.Get())
	cfg.Decision.JevURL = strings.TrimSpace(m.DecisionJevURL.Get())
	cfg.Decision.JevModel = strings.TrimSpace(m.DecisionJevMod.Get())
	cfg.Grounding.Enabled = m.GroundingEnabled.Get()
	cfg.Grounding.Mode = config.GroundingMode(strings.TrimSpace(m.GroundingMode.Get()))
	cfg.Grounding.BaseURL = strings.TrimSpace(m.GroundingBaseURL.Get())
	cfg.Grounding.Model = strings.TrimSpace(m.GroundingModel.Get())
	cfg.Speech.STTEnabled = m.STTEnabled.Get()
	sttProv := config.SpeechSTTProvider(strings.TrimSpace(m.STTProvider.Get()))
	if cfg.Speech.STTEnabled && (sttProv == "" || sttProv == config.SpeechSTTNone) {
		sttProv = config.SpeechSTTLocalWhisper
	}
	cfg.Speech.STTProvider = sttProv
	cfg.Speech.STTBaseURL = strings.TrimSpace(m.STTBaseURL.Get())
	cfg.Speech.STTModel = strings.TrimSpace(m.STTModel.Get())
	cfg.Speech.TTSEnabled = m.TTSEnabled.Get()
	ttsProv := config.SpeechTTSProvider(strings.TrimSpace(m.TTSProvider.Get()))
	if cfg.Speech.TTSEnabled && (ttsProv == "" || ttsProv == config.SpeechTTSNone) {
		ttsProv = config.SpeechTTSOpenAICompat
	}
	cfg.Speech.TTSProvider = ttsProv
	cfg.Speech.TTSBaseURL = strings.TrimSpace(m.TTSBaseURL.Get())
	cfg.Speech.TTSModel = strings.TrimSpace(m.TTSModel.Get())
	cfg.Speech.TTSVoice = strings.TrimSpace(m.TTSVoice.Get())
	cfg.Planner.CLIBridge = config.CLIBridgeKind(strings.TrimSpace(m.PlannerCLIBridge.Get()))
	cfg.Fallback.Enabled = m.FallbackEnabled.Get()
}

// ApplyProfilePreset applies a 1-click multi-tier profile onto SettingsState UI signals WITHOUT
// mutating persisted OS credentials (stale host-bound credentials are reconciled safely on Save Changes;
// Codex P1-1). Any unsaved drafts for slots whose host changed are cleared immediately.
func (st *SettingsState) ApplyProfilePreset(id config.ProfileID) {
	if st == nil {
		return
	}
	base, err := st.BuildConfig()
	if err != nil {
		base = st.baseCfg.Clone()
	}
	savedOrigins := map[config.SecretKey]string(nil)
	if st.V030 != nil {
		savedOrigins = make(map[config.SecretKey]string, len(st.V030.lastHostBySlot))
		for k, v := range st.V030.lastHostBySlot {
			savedOrigins[k] = v
		}
	}
	next := config.ApplyProfile(base, id)
	configured := st.KeyConfigured != nil && st.KeyConfigured.Get()
	// Preserve any unsaved API key drafts the user has already typed (Pi S2 P1-2).
	st.syncFromConfigCore(next, configured, true)
	// Preserve the persisted host origins until Save Changes actually commits and reconciles them!
	if st.V030 != nil && len(savedOrigins) > 0 {
		st.V030.lastHostBySlot = savedOrigins
	}
	st.refreshAllKeyStatuses()
}

// hasHostChangedForSlot reports whether the current edited URL for sk points to a different origin
// than the last persisted origin in lastHostBySlot (used by probes & UI status without deleting keys).
func (st *SettingsState) hasHostChangedForSlot(sk config.SecretKey, currentURL string) bool {
	if st == nil || st.V030 == nil || st.V030.lastHostBySlot == nil {
		return false
	}
	prev := st.V030.lastHostBySlot[sk]
	cur := normalizedOriginFromURL(currentURL)
	return prev != "" && cur != "" && prev != cur
}

// changedHostOrigins returns every host-bound SecretKey whose origin in cfg differs from the last
// persisted origin.
func (st *SettingsState) changedHostOrigins(cfg config.Config) map[config.SecretKey]string {
	if st == nil || st.V030 == nil || st.V030.lastHostBySlot == nil {
		return nil
	}
	nextOrigins := hostOriginsForConfig(cfg)
	changed := make(map[config.SecretKey]string)
	for sk, nextOrigin := range nextOrigins {
		prevOrigin := st.V030.lastHostBySlot[sk]
		if prevOrigin != "" && nextOrigin != "" && prevOrigin != nextOrigin {
			changed[sk] = nextOrigin
		}
	}
	return changed
}

// ReconcileHostBoundSecrets deletes stale dedicated credentials for every host-bound slot whose
// origin changed in cfg. Returns the first deletion error immediately WITHOUT advancing the
// remembered origin for any slot that failed to clear (Codex P0-2 / P1-3).
func (st *SettingsState) ReconcileHostBoundSecrets(cfg config.Config) error {
	if st == nil || st.V030 == nil {
		return nil
	}
	for _, sk := range []config.SecretKey{
		config.SecretKeyCustomAPIKey,
		config.SecretKeyPlannerAPIKey,
		config.SecretKeyDecisionCustomAPIKey,
		config.SecretKeyDecisionOpenAIAPIKey,
		config.SecretKeyDecisionJevAPIKey,
		config.SecretKeyGroundingAPIKey,
		config.SecretKeySTTAPIKey,
		config.SecretKeyTTSAPIKey,
	} {
		nextOrigin := hostOriginsForConfig(cfg)[sk]
		if _, err := st.ClearStaleKeyIfHostChanged(sk, nextOrigin); err != nil {
			return err
		}
	}
	return nil
}

// ClearStaleKeyIfHostChanged deletes a stored host-bound credential whenever newURL points to a
// different origin, advancing lastHostBySlot ONLY after deletion succeeds (Codex P0-2).
func (st *SettingsState) ClearStaleKeyIfHostChanged(sk config.SecretKey, newURL string) (bool, error) {
	if st == nil || st.V030 == nil {
		return false, nil
	}
	if st.V030.lastHostBySlot == nil {
		st.V030.lastHostBySlot = make(map[config.SecretKey]string)
	}
	newOrigin := normalizedOriginFromURL(newURL)
	prevOrigin := st.V030.lastHostBySlot[sk]
	if prevOrigin == "" || newOrigin == "" || prevOrigin == newOrigin {
		if newOrigin != "" {
			st.V030.lastHostBySlot[sk] = newOrigin
		}
		return false, nil
	}
	if st.OnClearKey != nil {
		if err := st.OnClearKey(sk); err != nil {
			// Fail closed: keep prevOrigin unchanged so retries & probes still treat the old key as stale.
			return false, err
		}
	}
	st.V030.lastHostBySlot[sk] = newOrigin
	st.credRev.Add(1)
	st.decCredRev.Add(1)
	st.planCredRev.Add(1)
	st.invalidateAllProbes()
	return true, nil
}

func profileLabel(lang Language, key string) string {
	switch key {
	case "title":
		switch lang {
		case LangZH:
			return "场景配方"
		case LangZHTW:
			return "場景配方"
		case LangJA:
			return "プリセット"
		case LangDE:
			return "Profil"
		case LangKO:
			return "프로필"
		case LangES:
			return "Perfil"
		case LangFR:
			return "Profil"
		default:
			return "Profile"
		}
	case string(config.ProfileFreeCloud):
		switch lang {
		case LangZH:
			return "零成本免费云"
		case LangZHTW:
			return "零成本免費雲"
		case LangJA:
			return "無料クラウド"
		case LangDE:
			return "Gratis-Cloud"
		case LangKO:
			return "무료 클라우드"
		case LangES:
			return "Nube gratis"
		case LangFR:
			return "Cloud gratuit"
		default:
			return "Free Cloud"
		}
	case string(config.ProfileOfflineTutor):
		switch lang {
		case LangZH:
			return "离线练习"
		case LangZHTW:
			return "離線練習"
		case LangJA:
			return "オフライン練習"
		case LangDE:
			return "Offline"
		case LangKO:
			return "오프라인 연습"
		case LangES:
			return "Sin conexión"
		case LangFR:
			return "Hors ligne"
		default:
			return "Offline"
		}
	case string(config.ProfileLocalPrivacy):
		switch lang {
		case LangZH:
			return "纯本地隐私"
		case LangZHTW:
			return "純本機隱私"
		case LangJA:
			return "ローカル専用"
		case LangDE:
			return "Lokal"
		case LangKO:
			return "로컬 프라이버시"
		case LangES:
			return "Local"
		case LangFR:
			return "Local"
		default:
			return "Local"
		}
	case string(config.ProfileHybridValue):
		switch lang {
		case LangZH:
			return "混合推荐"
		case LangZHTW:
			return "混合推薦"
		case LangJA:
			return "ハイブリッド推奨"
		case LangDE:
			return "Hybrid"
		case LangKO:
			return "하이브리드 추천"
		case LangES:
			return "Híbrido"
		case LangFR:
			return "Hybride"
		default:
			return "Hybrid"
		}
	case string(config.ProfileCloudFlagship):
		switch lang {
		case LangZH:
			return "云端旗舰"
		case LangZHTW:
			return "雲端旗艦"
		case LangJA:
			return "クラウド最上位"
		case LangDE:
			return "Flaggschiff"
		case LangKO:
			return "클라우드 플래그십"
		case LangES:
			return "Avanzado"
		case LangFR:
			return "Haut de gamme"
		default:
			return "Flagship"
		}
	default:
		return key
	}
}

func v030Label(lang Language, key string) string {
	type tr struct{ zh, tw, en, ja, de, ko, es, fr string }
	dict := map[string]tr{
		"sub_grounding": {
			zh: "元素定位", tw: "元素定位", en: "Grounding", ja: "要素特定",
			de: "Element-Ortung", ko: "요소 위치 지정", es: "Ubicación visual", fr: "Repérage visuel",
		},
		"sub_speech": {
			zh: "语音", tw: "語音", en: "Speech", ja: "音声",
			de: "Sprache", ko: "음성", es: "Voz", fr: "Voix",
		},
		"grounding_title": {
			zh: "使用独立的视觉定位模型", tw: "使用獨立的視覺定位模型", en: "Use a dedicated grounding model",
			ja: "専用の視覚要素特定モデルを使用", de: "Dediziertes Grounding-Modell nutzen",
			ko: "전용 시각 위치 지정 모델 사용", es: "Usar modelo dedicado de ubicación visual",
			fr: "Utiliser un modèle dédié de repérage visuel",
		},
		"grounding_mode": {
			zh: "定位解析模式", tw: "定位解析模式", en: "Grounding Mode", ja: "特定モード",
			de: "Ortung-Modus", ko: "위치 지정 모드", es: "Modo de ubicación", fr: "Mode de repérage",
		},
		"stt_title": {
			zh: "独立语音转文字（让自定义模型也能听懂语音）", tw: "獨立語音轉文字（讓自訂模型也能聽懂語音）",
			en: "Separate speech-to-text (adds voice to custom models)",
			ja: "独立した音声認識（カスタムモデルでも音声入力）",
			de: "Separates Speech-to-Text (Sprache für eigene Modelle)",
			ko: "독립 음성 인식(커스텀 모델에도 음성 입력 지원)",
			es: "Voz a texto independiente (añade voz a modelos personalizados)",
			fr: "Reconnaissance vocale dédiée (ajoute la voix aux modèles personnalisés)",
		},
		"tts_title": {
			zh: "独立语音播报", tw: "獨立語音播報", en: "Separate text-to-speech", ja: "独立した音声読み上げ",
			de: "Separates Text-to-Speech", ko: "독립 음성 합성(TTS)", es: "Texto a voz independiente", fr: "Synthèse vocale dédiée",
		},
		"text_only_mute": {
			zh: "实时模型只回复文字（静音）", tw: "即時模型僅回覆文字（靜音）", en: "Text-only replies (muted)",
			ja: "テキストのみ応答（ミュート）", de: "Nur Textantworten (stumm)",
			ko: "텍스트 전용 응답(음소거)", es: "Solo respuestas de texto (silencio)", fr: "Réponses texte uniquement (muet)",
		},
		"disable_thinking": {
			zh: "关闭深度思考（响应更快）", tw: "關閉深度思考（回應更快）", en: "Turn off extended thinking (faster)",
			ja: "深い思考をオフにする（高速応答）", de: "Erweitertes Denken deaktivieren (schneller)",
			ko: "깊은 사고 끄기(더 빠른 응답)", es: "Desactivar razonamiento extendido (más rápido)",
			fr: "Désactiver la réflexion étendue (plus rapide)",
		},
		"prefix_mismatch": {
			zh: "密钥前缀与当前所选厂商不匹配，已阻止误保存", tw: "金鑰前綴與目前所選廠商不符，已阻止誤儲存",
			en: "API key prefix does not match selected provider; save blocked",
			ja: "APIキーのプレフィックスが選択したプロバイダーと一致しないため保存を中止しました",
			de: "API-Schlüssel-Präfix passt nicht zum gewählten Anbieter; Speichern blockiert",
			ko: "API 키 접두사가 선택한 공급자와 일치하지 않아 저장이 차단되었습니다",
			es: "El prefijo de la clave API no coincide con el proveedor seleccionado; guardado bloqueado",
			fr: "Le préfixe de la clé API ne correspond pas au fournisseur sélectionné ; enregistrement bloqué",
		},
	}
	v, ok := dict[key]
	if !ok {
		return key
	}
	switch lang {
	case LangZH:
		return v.zh
	case LangZHTW:
		return v.tw
	case LangJA:
		return v.ja
	case LangDE:
		return v.de
	case LangKO:
		return v.ko
	case LangES:
		return v.es
	case LangFR:
		return v.fr
	default:
		return v.en
	}
}
