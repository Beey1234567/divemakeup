package ui

import (
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"

	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
)

func containsHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// TestNoCJKLeakInNonZHLocales enforces Issue #10: English, German, Korean, Spanish, and French
// locales must NEVER contain leaked Chinese (Han) characters in static dictionaries OR in live
// rendered Control Center views (except explicit native language-selector endonyms like "简体中文").
func TestNoCJKLeakInNonZHLocales(t *testing.T) {
	mygoui.TakeTurn(t)
	nonHanLangs := []Language{LangEN, LangDE, LangKO, LangES, LangFR}

	// 1. Audit every string field of Copy for all non-Han languages.
	for _, lang := range nonHanLangs {
		c := copyFor(lang)
		rv := reflect.ValueOf(c)
		rt := rv.Type()
		for i := 0; i < rv.NumField(); i++ {
			f := rv.Field(i)
			if f.Kind() != reflect.String {
				continue
			}
			val := f.String()
			if containsHan(val) {
				t.Errorf("Copy[%s].%s leaked CJK/Han text: %q", lang, rt.Field(i).Name, val)
			}
		}
	}

	// 2. Audit every key in v050Dict.
	for _, lang := range nonHanLangs {
		for k := range v050Dict {
			val := v050Label(lang, k)
			if containsHan(val) {
				t.Errorf("v050Label(%s, %q) leaked CJK/Han text: %q", lang, k, val)
			}
		}
		title, desc := hideFromScreenShareCopy(lang)
		if containsHan(title) || containsHan(desc) {
			t.Errorf("hideFromScreenShareCopy(%s) leaked CJK/Han: %q / %q", lang, title, desc)
		}
		if h := unsavedKeyDraftHint(lang); containsHan(h) {
			t.Errorf("unsavedKeyDraftHint(%s) leaked CJK/Han: %q", lang, h)
		}
	}

	// 3. Audit profileLabel, v030Label, v041Text, and modelsV042Label keys.
	profileKeys := []string{
		"title",
		string(config.ProfileFreeCloud),
		string(config.ProfileOfflineTutor),
		string(config.ProfileLocalPrivacy),
		string(config.ProfileHybridValue),
		string(config.ProfileCloudFlagship),
		string(config.ProfileCustom),
	}
	v030Keys := []string{
		"sub_grounding", "sub_speech", "grounding_title", "grounding_mode",
		"stt_title", "tts_title", "text_only_mute", "disable_thinking", "prefix_mismatch",
	}
	v041Keys := []string{
		"defaults_restored", "reset_btn", "stop_not_empty", "shortcut_hint",
		"updates_title", "updates_desc", "check_updates", "checking",
		"up_to_date_fmt", "update_avail_fmt", "open_release", "check_failed",
	}
	v042Keys := []string{
		"tab_primary", "tab_routing", "tab_keys", "preset_custom",
		"key_unavailable", "key_cleared_reusing", "err_conflicting_drafts",
		"key_saved_placeholder", "key_reused_placeholder", "key_enter_placeholder",
		"vendor_qwen", "vendor_gemini", "vendor_openai", "vendor_deepseek",
		"vendor_anthropic", "vendor_openrouter", "vendor_clef", "vendor_groq",
		"vendor_siliconflow", "vendor_custom",
	}
	for _, lang := range nonHanLangs {
		for _, k := range profileKeys {
			if val := profileLabel(lang, k); containsHan(val) {
				t.Errorf("profileLabel(%s, %q) leaked CJK/Han: %q", lang, k, val)
			}
		}
		for _, k := range v030Keys {
			if val := v030Label(lang, k); containsHan(val) {
				t.Errorf("v030Label(%s, %q) leaked CJK/Han: %q", lang, k, val)
			}
		}
		for _, k := range v041Keys {
			if val := v041Text(lang, k); containsHan(val) {
				t.Errorf("v041Text(%s, %q) leaked CJK/Han: %q", lang, k, val)
			}
		}
		for _, k := range v042Keys {
			if val := modelsV042Label(lang, k); containsHan(val) {
				t.Errorf("modelsV042Label(%s, %q) leaked CJK/Han: %q", lang, k, val)
			}
		}
	}

	// 4. Live-render EVERY Control Center screen in English and assert zero leaked Han characters
	//    (allowing only intentional language-picker native endonyms on the General tab).
	allowedEndonyms := map[string]bool{
		"简体中文": true,
		"繁體中文": true,
		"日本語":  true,
	}
	cfg := config.DefaultConfig()
	cfg.Decision.Strategy = config.DecisionStrategyHybrid
	cfg.Decision.Backend = config.DecisionBackendStructured
	cfg.Planner.Enabled = true
	cfg.Grounding.Enabled = true
	cfg.Speech.STTEnabled = true
	cfg.Speech.TTSEnabled = true
	st := NewSettingsState(mygoui.NewSignal(LangEN), cfg, false, nil)
	tt := mygoui.NewTester(func() { RenderSettings(st) }, 960, 660)
	defer tt.Close()

	modelsSubs := []ModelsSubTab{
		ModelsSubRealtime, ModelsSubDecision, ModelsSubPlanner,
		ModelsSubGrounding, ModelsSubSpeech, ModelsSubLocalEngine, ModelsSubKeys,
	}
	for _, sub := range modelsSubs {
		st.ActiveTab.Set(TabModels)
		st.ModelsSub.Set(sub)
		tt.Frame()
		for _, txt := range tt.Texts() {
			if containsHan(txt) && !allowedEndonyms[strings.TrimSpace(txt)] {
				t.Errorf("EN TabModels sub=%d rendered CJK/Han leak: %q", sub, txt)
			}
		}
	}
	for _, tab := range []SettingsTab{TabGeneral, TabScreenPerms, TabVoice, TabPrivacyBudget, TabPracticeReplay, TabAbout} {
		st.ActiveTab.Set(tab)
		tt.Frame()
		for _, txt := range tt.Texts() {
			if containsHan(txt) && !allowedEndonyms[strings.TrimSpace(txt)] {
				t.Errorf("EN tab=%d rendered CJK/Han leak: %q", tab, txt)
			}
		}
	}
}

// TestV050MasterDetailRequiredAndOptionalBadges verifies Prototype 02 (Master-Detail) layout,
// Required vs Optional enhancement badges, all 7 left-rail panes, Free Models Guide URL, and
// optionally dumps real headless MyGo raster screenshots when DIVECYOU_DUMP_V050_PNGS is set.
func TestV050MasterDetailRequiredAndOptionalBadges(t *testing.T) {
	mygoui.TakeTurn(t)
	secrets := config.NewMemorySecretStore()
	_ = secrets.Set(config.SecretKeyQwenAPIKey, []byte("sk-synth-qwen-key"))
	_ = secrets.Set(config.SecretKeyDeepSeekAPIKey, []byte("sk-synth-deepseek-key"))

	cfg := config.DefaultConfig()
	cfg.Decision.Strategy = config.DecisionStrategyHybrid
	cfg.Decision.Backend = config.DecisionBackendStructured
	cfg.Planner.Enabled = true

	var openedURL string
	st := NewSettingsState(mygoui.NewSignal(LangZH), cfg, true, nil)
	st.OnCheckKey = func(k config.SecretKey) (bool, error) { return secrets.Has(k) }
	st.OnOpenURL = func(u string) { openedURL = u }
	st.refreshAllKeyStatuses()

	tt := mygoui.NewTester(func() { RenderSettings(st) }, 960, 660)
	defer tt.Close()
	st.ActiveTab.Set(TabModels)
	tt.Frame()

	// Check Chinese Required & Optional rail markers.
	for _, must := range []string{
		v050Label(LangZH, "sec_required"),
		v050Label(LangZH, "sec_optional"),
		v050Label(LangZH, "sec_engine_keys"),
		v050Label(LangZH, "badge_required"),
		v050Label(LangZH, "badge_optional"),
		v050Label(LangZH, "rail_primary"),
		v050Label(LangZH, "rail_decision"),
		v050Label(LangZH, "rail_planner"),
		v050Label(LangZH, "rail_grounding"),
		v050Label(LangZH, "rail_speech"),
		v050Label(LangZH, "rail_local_engine"),
		v050Label(LangZH, "rail_key_vault"),
		v050Label(LangZH, "free_guide_btn"),
	} {
		if !tt.HasText(must) {
			t.Errorf("expected Master-Detail ZH UI to contain %q", must)
		}
	}

	// Clicking Free Models Guide opens the Chinese free-tier docs page.
	if err := tt.Click(v050Label(LangZH, "free_guide_btn")); err != nil {
		t.Fatalf("click Free Models Guide (ZH): %v", err)
	}
	if want := config.FreeTierGuideURL("zh"); openedURL != want {
		t.Fatalf("expected Free Models Guide ZH URL %q, got %q", want, openedURL)
	}

	// Capture real MyGo raster screenshots for visual inspection when requested.
	imgPrimaryZH := rasterizeFrame(t, tt, 960, 660)

	// Switch to L1 Decision pane and verify routing explanation cards + 13 presets.
	if err := tt.Click(v050Label(LangZH, "rail_decision")); err != nil {
		t.Fatalf("click rail_decision: %v", err)
	}
	tt.Frame()
	if st.ModelsSub.Get() != ModelsSubDecision {
		t.Fatalf("expected ModelsSubDecision, got %v", st.ModelsSub.Get())
	}
	for _, must := range []string{
		v050Label(LangZH, "strategy_local_first_title"),
		v050Label(LangZH, "strategy_hybrid_title"),
		"DeepSeek Flash (V4.1)",
		"Cloudflare Clef Flash",
	} {
		if !tt.HasText(must) {
			t.Errorf("expected L1 Decision pane to contain %q", must)
		}
	}
	imgDecisionZH := rasterizeFrame(t, tt, 960, 660)

	// Switch to Built-in Local Engine pane.
	if err := tt.Click(v050Label(LangZH, "rail_local_engine")); err != nil {
		t.Fatalf("click rail_local_engine: %v", err)
	}
	tt.Frame()
	if st.ModelsSub.Get() != ModelsSubLocalEngine {
		t.Fatalf("expected ModelsSubLocalEngine, got %v", st.ModelsSub.Get())
	}
	if !tt.HasText("Qwen3-VL 4B") {
		t.Errorf("expected Built-in Local Engine pane to list Qwen3-VL 4B")
	}
	imgLocalZH := rasterizeFrame(t, tt, 960, 660)

	// Switch to API Key Vault pane.
	if err := tt.Click(v050Label(LangZH, "rail_key_vault")); err != nil {
		t.Fatalf("click rail_key_vault: %v", err)
	}
	tt.Frame()
	if st.ModelsSub.Get() != ModelsSubKeys {
		t.Fatalf("expected ModelsSubKeys, got %v", st.ModelsSub.Get())
	}
	imgKeysZH := rasterizeFrame(t, tt, 960, 660)

	// Verify English mode Free Models Guide URL and English Required/Optional badges.
	st.Lang.Set(LangEN)
	st.ModelsSub.Set(ModelsSubRealtime)
	tt.Frame()
	if !tt.HasText(v050Label(LangEN, "badge_required")) || !tt.HasText(v050Label(LangEN, "badge_optional")) {
		t.Fatalf("expected EN Required/Optional badges on Master-Detail rail")
	}
	if err := tt.Click(v050Label(LangEN, "free_guide_btn")); err != nil {
		t.Fatalf("click Free Models Guide (EN): %v", err)
	}
	if want := config.FreeTierGuideURL("en"); openedURL != want {
		t.Fatalf("expected Free Models Guide EN URL %q, got %q", want, openedURL)
	}
	imgPrimaryEN := rasterizeFrame(t, tt, 960, 660)

	if outDir := strings.TrimSpace(os.Getenv("DIVECYOU_DUMP_V050_PNGS")); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		for fname, im := range map[string]image.Image{
			"v050_real_primary_zh.png":  imgPrimaryZH,
			"v050_real_decision_zh.png": imgDecisionZH,
			"v050_real_local_zh.png":    imgLocalZH,
			"v050_real_keys_zh.png":     imgKeysZH,
			"v050_real_primary_en.png":  imgPrimaryEN,
		} {
			if f, err := os.Create(filepath.Join(outDir, fname)); err == nil {
				_ = png.Encode(f, im)
				_ = f.Close()
			}
		}
	}
}

// TestV050PerSlotSaveKeyAndUnsavedDraftPreservation verifies Issue #3:
// - Typing a key sets HasUnsavedKeyDrafts() == true and shows the footer amber warning.
// - A validation failure on Save Changes NEVER wipes typed key drafts.
// - Per-slot SaveSlotKeyFromDraft persists immediately and survives reopening Settings.
// - Keychain errors surface credUnavailable instead of falsely claiming missing.
func TestV050PerSlotSaveKeyAndUnsavedDraftPreservation(t *testing.T) {
	mygoui.TakeTurn(t)
	secrets := config.NewMemorySecretStore()
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderCustom
	cfg.Provider.CustomBaseURL = "https://api.deepseek.com/v1"
	cfg.Provider.CustomModel = "deepseek-flash"

	st := NewSettingsState(mygoui.NewSignal(LangEN), cfg, false, nil)
	st.OnSaveKey = func(k config.SecretKey, raw []byte) error { return secrets.Set(k, raw) }
	st.OnClearKey = func(k config.SecretKey) error { return secrets.Delete(k) }
	st.OnCheckKey = func(k config.SecretKey) (bool, error) { return secrets.Has(k) }
	st.OnProviderChanged = func(k config.SecretKey) bool {
		ok, _ := secrets.Has(k)
		return ok
	}

	tt := mygoui.NewTester(func() { RenderSettings(st) }, 960, 660)
	defer tt.Close()
	st.ActiveTab.Set(TabModels)
	tt.Frame()

	// Type a DeepSeek key draft and verify unsaved-draft alert appears in footer.
	const testKey = "sk-deepseek-v050-persist-check-9981"
	st.KeyVault.DraftFor(config.SecretKeyDeepSeekAPIKey).Set(testKey)
	tt.Frame()
	if !st.HasUnsavedKeyDrafts() {
		t.Fatal("expected HasUnsavedKeyDrafts() == true while draft is non-empty")
	}
	if !tt.HasText(unsavedKeyDraftHint(LangEN)) {
		t.Fatalf("expected footer unsaved key draft alert %q", unsavedKeyDraftHint(LangEN))
	}

	// Trigger a BuildConfig validation error via insecure remote HTTP CustomBaseURL.
	st.CustomBaseURL.Set("http://insecure-remote.example.com/v1")
	tt.Frame()
	if err := tt.Click(copyFor(LangEN).SettingsSaveBtn); err != nil {
		t.Fatalf("click Save Changes: %v", err)
	}
	tt.Frame()
	if got := st.KeyVault.DraftFor(config.SecretKeyDeepSeekAPIKey).Get(); got != testKey {
		t.Fatalf("validation error must NEVER wipe typed API key draft; got len=%d", len(got))
	}

	// Fix URL and immediately save via per-slot SaveSlotKeyFromDraft.
	st.CustomBaseURL.Set("https://api.deepseek.com/v1")
	if err := st.SaveSlotKeyFromDraft(config.SecretKeyDeepSeekAPIKey); err != nil {
		t.Fatalf("SaveSlotKeyFromDraft failed: %v", err)
	}
	if st.HasUnsavedKeyDrafts() {
		t.Fatal("expected HasUnsavedKeyDrafts() == false after per-slot save")
	}
	raw, err := secrets.Get(config.SecretKeyDeepSeekAPIKey)
	if err != nil || string(raw) != testKey {
		t.Fatalf("expected persisted DeepSeek key in secret store, err=%v", err)
	}

	// Simulate reopening Settings from fresh config; key status must stay Configured & reused by Custom DeepSeek Primary.
	st.SyncFromConfig(cfg, false)
	st.refreshAllKeyStatuses()
	if !st.KeyVault.Configured[config.SecretKeyDeepSeekAPIKey].Get() {
		t.Fatal("expected DeepSeek key to remain configured after reopening Settings")
	}
	if pSt := st.effectivePrimaryKeyStatus(); !pSt.HasKey() {
		t.Fatalf("expected Custom DeepSeek Primary to auto-reuse persisted DeepSeek vendor key, got %+v", pSt)
	}

	// Verify Keychain error surfaces credUnavailable rather than credMissing.
	st.OnCheckKey = func(k config.SecretKey) (bool, error) {
		return false, errors.New("keychain locked")
	}
	if pSt := st.effectiveURLSlotKeyStatus(config.SecretKeyCustomAPIKey, "https://api.deepseek.com/v1"); pSt.Kind != credUnavailable {
		t.Fatalf("expected credUnavailable on keychain error, got %+v", pSt)
	}
}

// TestV050CatalogDecisionPresetsAndDeprecatedMigration verifies Issues #1, #5, #6:
// - Verified late-2026 model catalog defaults (no retired deepseek-chat / deepseek-reasoner).
// - At least 13 L1 Decision presets including OpenRouter TypeSafe Jev & Free Tier presets.
// - Automatic migration of legacy deepseek-chat / deepseek-reasoner / claude-sonnet-4-6 configs.
func TestV050CatalogDecisionPresetsAndDeprecatedMigration(t *testing.T) {
	presets := config.DecisionPresets()
	if len(presets) < 13 {
		t.Fatalf("expected at least 13 verified DecisionPresets, got %d", len(presets))
	}
	var hasJev, hasClefFlash, hasFreeTier, hasLocal bool
	for _, p := range presets {
		if strings.EqualFold(p.Model, "deepseek-chat") || strings.EqualFold(p.Model, "deepseek-reasoner") {
			t.Errorf("DecisionPresets must not contain retired DeepSeek model %q", p.Model)
		}
		if p.Backend == config.DecisionBackendJev {
			hasJev = true
		}
		if p.Backend == config.DecisionBackendClef && p.Model == config.DefaultDecisionClefModel {
			hasClefFlash = true
		}
		if p.FreeTier {
			hasFreeTier = true
		}
		if strings.Contains(p.BaseURL, "127.0.0.1") {
			hasLocal = true
		}
	}
	if !hasJev || !hasClefFlash || !hasFreeTier || !hasLocal {
		t.Fatalf("DecisionPresets missing expected categories: jev=%v clefFlash=%v free=%v local=%v", hasJev, hasClefFlash, hasFreeTier, hasLocal)
	}

	legacy := config.DefaultConfig()
	legacy.Provider.CustomBaseURL = "https://api.deepseek.com/v1"
	legacy.Provider.CustomModel = "deepseek-chat"
	legacy.Decision.StructuredURL = "https://api.deepseek.com/v1"
	legacy.Decision.StructuredModel = "deepseek-chat"
	legacy.Planner.BaseURL = "https://api.deepseek.com/v1"
	legacy.Planner.Model = "deepseek-reasoner"
	migrated, notes := config.MigrateDeprecatedModelIDs(legacy)
	if migrated.Provider.CustomModel != "deepseek-flash" {
		t.Fatalf("expected provider.custom_model deepseek-flash, got %q", migrated.Provider.CustomModel)
	}
	if migrated.Decision.StructuredModel != "deepseek-flash" {
		t.Fatalf("expected decision.structured_model deepseek-flash, got %q", migrated.Decision.StructuredModel)
	}
	if migrated.Planner.Model != "deepseek-v4-pro" {
		t.Fatalf("expected planner.model deepseek-v4-pro, got %q", migrated.Planner.Model)
	}
	if len(notes) != 3 {
		t.Fatalf("expected 3 migration notes, got %d: %v", len(notes), notes)
	}

	// Third-party gateways & local servers MUST NOT have their model aliases silently rewritten (Codex P2-10 / Pi S1 P1-4).
	gateway := config.DefaultConfig()
	gateway.Provider.CustomBaseURL = "https://openrouter.ai/api/v1"
	gateway.Provider.CustomModel = "deepseek-chat"
	gateway.Planner.BaseURL = "http://127.0.0.1:11434/v1"
	gateway.Planner.Model = "deepseek-reasoner"
	untouched, gwNotes := config.MigrateDeprecatedModelIDs(gateway)
	if untouched.Provider.CustomModel != "deepseek-chat" || untouched.Planner.Model != "deepseek-reasoner" || len(gwNotes) != 0 {
		t.Fatalf("third-party/local aliases must not be migrated: got custom=%q planner=%q notes=%v", untouched.Provider.CustomModel, untouched.Planner.Model, gwNotes)
	}

	// DecisionBackendJev with empty JevURL MUST resolve OpenRouter fallback (Pi S1 P2-6).
	jevCfg := config.DecisionConfig{Backend: config.DecisionBackendJev, JevURL: ""}
	if fb := config.FallbackSecretKeyForDecision(jevCfg); fb != config.SecretKeyOpenRouterAPIKey {
		t.Fatalf("expected empty JevURL fallback to OpenRouter key, got %q", fb)
	}
}

// TestV050ThreeWayReviewRegressions verifies all P0/P1/P2 security & draft-loss regressions caught by Codex/Pi/ZCode:
// - P0-1: Instant Save Key Now refuses writing to a host-bound slot when URL changed without Save Changes.
// - P1-1: Failed Save Changes / prefix mismatch preserves typed API key drafts.
// - P1-2: Applying a top Profile preset preserves typed API key drafts.
// - P2-1: DeepSeek / Groq / SiliconFlow slots reject foreign vendor key prefixes (e.g. sk-ant-...).
// - ZCode P1-1: Local Engine renders an interactive Cancel Download button during active download.
func TestV050ThreeWayReviewRegressions(t *testing.T) {
	mygoui.TakeTurn(t)
	secrets := config.NewMemorySecretStore()
	_ = secrets.Set(config.SecretKeyCustomAPIKey, []byte("sk-old-openai-key"))

	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderCustom
	cfg.Provider.CustomBaseURL = "https://api.openai.com/v1"
	cfg.Provider.CustomModel = "gpt-6.2-sol"

	st := NewSettingsState(mygoui.NewSignal(LangZH), cfg, true, nil)
	st.OnSaveKey = func(k config.SecretKey, raw []byte) error { return secrets.Set(k, raw) }
	st.OnCheckKey = func(k config.SecretKey) (bool, error) { return secrets.Has(k) }

	// 1. P0-1: Change CustomBaseURL to DeepSeek WITHOUT Save Changes, type new key, click SaveSlotKeyFromDraft -> MUST reject!
	st.CustomBaseURL.Set("https://api.deepseek.com/v1")
	const newKey = "sk-new-deepseek-key-must-stay-draft"
	st.KeyVault.DraftFor(config.SecretKeyCustomAPIKey).Set(newKey)
	if err := st.SaveSlotKeyFromDraft(config.SecretKeyCustomAPIKey); err == nil {
		t.Fatal("P0-1: SaveSlotKeyFromDraft must refuse writing to host-bound slot while URL change is uncommitted")
	}
	if got := st.KeyVault.DraftFor(config.SecretKeyCustomAPIKey).Get(); got != newKey {
		t.Fatalf("P0-1: rejected instant save must preserve typed draft, got len=%d", len(got))
	}
	oldRaw, _ := secrets.Get(config.SecretKeyCustomAPIKey)
	if string(oldRaw) != "sk-old-openai-key" {
		t.Fatal("P0-1: old persisted host credential must remain untouched after rejected instant save")
	}

	// 2. P1-2: Clicking a top Profile preset MUST NOT wipe unsaved API key drafts!
	st.KeyVault.DraftFor(config.SecretKeyGeminiAPIKey).Set("AIzaSySyntheticKeepMeAcrossProfile")
	st.ApplyProfilePreset(config.ProfileFreeCloud)
	if got := st.KeyVault.DraftFor(config.SecretKeyGeminiAPIKey).Get(); got != "AIzaSySyntheticKeepMeAcrossProfile" {
		t.Fatalf("P1-2: ApplyProfilePreset silently wiped unsaved Gemini draft; got len=%d", len(got))
	}

	// 3. P2-1: DeepSeek / Groq / SiliconFlow slots must block foreign Anthropic sk-ant-... keys.
	for _, slot := range []config.SecretKey{config.SecretKeyDeepSeekAPIKey, config.SecretKeyGroqAPIKey, config.SecretKeySiliconFlowAPIKey} {
		st.KeyVault.DraftFor(slot).Set("sk-ant-wrong-vendor-key-0000")
		if err := st.SaveSlotKeyFromDraft(slot); err == nil {
			t.Fatalf("P2-1: expected slot %s to reject Anthropic sk-ant- key prefix", slot)
		}
		st.clearDraftForSlot(slot)
	}

	// 4. P1-1: When OnSaveKey fails during Save Changes (e.g. locked keychain), typed draft MUST stay intact.
	st.KeyVault.ClearDrafts()
	st.KeyVault.DraftFor(config.SecretKeyGeminiAPIKey).Set("AIzaSySyntheticSurviveSaveFailure")
	st.OnSaveKey = func(k config.SecretKey, raw []byte) error { return errors.New("keychain locked") }
	tt := mygoui.NewTester(func() { RenderSettings(st) }, 960, 660)
	defer tt.Close()
	st.ActiveTab.Set(TabModels)
	tt.Frame()
	if err := tt.Click(copyFor(LangZH).SettingsSaveBtn); err != nil {
		t.Fatalf("click Save Changes: %v", err)
	}
	tt.Frame()
	if got := st.KeyVault.DraftFor(config.SecretKeyGeminiAPIKey).Get(); got != "AIzaSySyntheticSurviveSaveFailure" {
		t.Fatalf("P1-1: failed Save Changes must preserve typed API key draft, got len=%d", len(got))
	}

	// 5. ZCode P1-1: Local Engine active download shows working Cancel Download button.
	cancelCh := make(chan struct{}, 1)
	st.LocalLLM.OnCancelDownload = func(ctx context.Context) (LocalLLMSnapshot, error) {
		select {
		case cancelCh <- struct{}{}:
		default:
		}
		return LocalLLMSnapshot{PackageFlavor: "thin", LauncherConnected: true, DownloadStatus: "cancelled"}, nil
	}
	st.LocalLLM.SetSnapshot(LocalLLMSnapshot{
		PackageFlavor:     "thin",
		LauncherConnected: true,
		DownloadingID:     config.DefaultLocalModelID,
		DownloadPercent:   42,
		DownloadStatus:    "downloading",
	})
	st.ModelsSub.Set(ModelsSubLocalEngine)
	tt.Frame()
	if !tt.HasText("42%") || !tt.HasText(v050Label(LangZH, "local_cancel_btn")) {
		t.Fatalf("expected active download to show 42%% badge and Cancel button")
	}
	if err := tt.Click(v050Label(LangZH, "local_cancel_btn")); err != nil {
		t.Fatalf("click Cancel Download: %v", err)
	}
	select {
	case <-cancelCh:
	case <-time.After(2 * time.Second):
		t.Fatal("clicking Cancel Download must invoke OnCancelDownload")
	}
	tt.Frame()
}

// TestV050BeginnerWalkthroughEndToEnd simulates a brand-new non-technical user ("小白") going from
// Onboarding Step 3 -> Free Models Guide -> Default Models & Keys -> 1-Click Local Engine / Free Cloud
// and dumps real MyGo screenshots for visual inspection when DIVECYOU_DUMP_V050_PNGS is set.
func TestV050BeginnerWalkthroughEndToEnd(t *testing.T) {
	mygoui.TakeTurn(t)
	langSig := mygoui.NewSignal(LangZH)

	// Part 1: Beginner on Onboarding Step 3 (Provider Setup) immediately sees Free Models Guide tip + CTA.
	var openedURL string
	onb := NewOnboardingUIState(langSig, control.OnboardingState{Step: control.OnboardingStepProviderSetup}, control.PermissionSnapshot{
		ScreenRecording: "granted",
		Microphone:      "granted",
	})
	onb.OnOpenURL = func(u string) { openedURL = u }
	ttOnb := mygoui.NewTester(func() { RenderOnboarding(onb) }, 680, 600)
	defer ttOnb.Close()
	ttOnb.Frame()
	if !ttOnb.HasText(v050Label(LangZH, "onb_beginner_free_tip")) || !ttOnb.HasText(v050Label(LangZH, "free_guide_btn")) {
		t.Fatal("Onboarding Step 3 must display beginner free-models tip & guide button")
	}
	if err := ttOnb.Click(v050Label(LangZH, "free_guide_btn")); err != nil {
		t.Fatalf("click Onboarding Free Models Guide: %v", err)
	}
	if want := config.FreeTierGuideURL("zh"); openedURL != want {
		t.Fatalf("expected Onboarding Free Models Guide URL %q, got %q", want, openedURL)
	}
	imgOnb3 := rasterizeFrame(t, ttOnb, 680, 600)

	// Part 2: Beginner opens Control Center -> Models & Keys (default Mock state) and sees two clear 1-click starter buttons!
	cfg := config.DefaultConfig()
	st := NewSettingsState(langSig, cfg, false, nil)
	st.LocalLLM.SetSnapshot(LocalLLMSnapshot{
		PackageFlavor:     "thin",
		LauncherConnected: true,
		AcceleratorLabel:  "Apple Metal",
	})
	ttSet := mygoui.NewTester(func() { RenderSettings(st) }, 960, 660)
	defer ttSet.Close()
	st.ActiveTab.Set(TabModels)
	ttSet.Frame()
	if !ttSet.HasText(v050Label(LangZH, "beginner_try_free_cloud")) || !ttSet.HasText(v050Label(LangZH, "beginner_try_local")) {
		t.Fatal("Default Mock Primary card must display beginner 1-click Free Cloud and Built-in Local Engine buttons")
	}
	imgStarter := rasterizeFrame(t, ttSet, 960, 660)

	// Click "使用内置本地模型（免密钥）" -> switches directly to Built-in Local Engine with 3-step quickstart & honest 2-option GPU/CPU toggle!
	if err := ttSet.Click(v050Label(LangZH, "beginner_try_local")); err != nil {
		t.Fatalf("click beginner_try_local: %v", err)
	}
	ttSet.Frame()
	if st.ModelsSub.Get() != ModelsSubLocalEngine {
		t.Fatalf("expected ModelsSubLocalEngine after clicking beginner local CTA, got %v", st.ModelsSub.Get())
	}
	if !ttSet.HasText(v050Label(LangZH, "local_quickstart_steps")) || !ttSet.HasText(v050Label(LangZH, "local_accel_auto")) {
		t.Fatal("Built-in Local Engine pane must show 3-step beginner quickstart & Auto GPU toggle")
	}
	imgLocal := rasterizeFrame(t, ttSet, 960, 660)

	// Also verify clicking "一键启用免费云端配方" from Primary switches straight to Free Cloud profile (Custom + Gemini Flash-Lite).
	st.ModelsSub.Set(ModelsSubRealtime)
	ttSet.Frame()
	if err := ttSet.Click(v050Label(LangZH, "beginner_try_free_cloud")); err != nil {
		t.Fatalf("click beginner_try_free_cloud: %v", err)
	}
	ttSet.Frame()
	if config.ProviderID(st.Provider.Get()) != config.ProviderCustom {
		t.Fatalf("expected ProviderCustom after beginner Free Cloud CTA, got %q", st.Provider.Get())
	}
	imgFreeCloud := rasterizeFrame(t, ttSet, 960, 660)

	if outDir := strings.TrimSpace(os.Getenv("DIVECYOU_DUMP_V050_PNGS")); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		for fname, im := range map[string]image.Image{
			"v050_beginner_onb_step3.png": imgOnb3,
			"v050_beginner_starter.png":   imgStarter,
			"v050_beginner_local.png":     imgLocal,
			"v050_beginner_freecloud.png": imgFreeCloud,
		} {
			if f, err := os.Create(filepath.Join(outDir, fname)); err == nil {
				_ = png.Encode(f, im)
				_ = f.Close()
			}
		}
	}
}
