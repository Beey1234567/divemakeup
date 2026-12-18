package ui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
)

func waitForSaveIdle(t *testing.T, tt *mygoui.Tester, st *SettingsState) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if st.Saving == nil || !st.Saving.Get() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for SettingsState.Saving to return to false on UI thread")
}

func TestV042ModelsVaultSingleSaveAndReuse(t *testing.T) {
	mygoui.TakeTurn(t)
	secrets := config.NewMemorySecretStore()
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderOpenAI
	cfg.Planner.Enabled = true
	cfg.Planner.Protocol = config.CustomProtocolOpenAI
	cfg.Planner.BaseURL = "https://api.openai.com/v1"
	cfg.Planner.Model = "gpt-5.4"
	cfg.Decision.Strategy = config.DecisionStrategyHybrid
	cfg.Decision.Backend = config.DecisionBackendOpenAI

	st := NewSettingsState(mygoui.NewSignal(LangEN), cfg, false, nil)
	st.OnSaveKey = func(k config.SecretKey, raw []byte) error { return secrets.Set(k, raw) }
	st.OnClearKey = func(k config.SecretKey) error { return secrets.Delete(k) }
	st.OnCheckKey = func(k config.SecretKey) (bool, error) { return secrets.Has(k) }
	st.OnProviderChanged = func(k config.SecretKey) bool {
		ok, _ := secrets.Has(k)
		return ok
	}
	savedCh := make(chan config.Config, 4)
	st.OnSaveConfig = func(c config.Config) error {
		savedCh <- c
		return nil
	}

	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 640)
	defer tt.Close()
	st.ActiveTab.Set(TabModels)
	tt.Frame()

	// Navigate to API Keys sub-tab and enter OpenAI key once.
	if err := tt.Click(modelsV042Label(LangEN, "tab_keys")); err != nil {
		t.Fatalf("click API Keys sub-tab: %v", err)
	}
	tt.Frame()
	if st.ModelsSub.Get() != ModelsSubKeys {
		t.Fatalf("expected ModelsSubKeys, got %v", st.ModelsSub.Get())
	}
	const syntheticOpenAIKey = "sk-proj-synthetic-vault-test-key-9988"
	st.KeyVault.Drafts[config.SecretKeyOpenAIAPIKey].Set(syntheticOpenAIKey)
	tt.Frame()

	// Live password-field masking & accessibility check BEFORE saving (Codex P2-7).
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, syntheticOpenAIKey) {
			t.Fatal("live plaintext API key leaked into UI text tree while typing in API Keys vault")
		}
	}
	for _, acc := range tt.AccessAll() {
		if strings.Contains(acc.Value, syntheticOpenAIKey) || strings.Contains(acc.Name, syntheticOpenAIKey) {
			t.Fatalf("live plaintext API key leaked into accessibility tree: %+v", acc)
		}
	}

	// Single bottom-right Save Changes must persist config + vault key, drop draft, and refresh all roles.
	if err := tt.Click(copyFor(LangEN).SettingsSaveBtn); err != nil {
		t.Fatalf("click Save Changes: %v", err)
	}
	var savedCfg config.Config
	select {
	case savedCfg = <-savedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnSaveConfig")
	}
	waitForSaveIdle(t, tt, st)

	if got := st.KeyVault.Drafts[config.SecretKeyOpenAIAPIKey].Get(); got != "" {
		t.Fatalf("expected OpenAI vault draft cleared after Save Changes, got len=%d", len(got))
	}
	raw, err := secrets.Get(config.SecretKeyOpenAIAPIKey)
	if err != nil || string(raw) != syntheticOpenAIKey {
		t.Fatalf("SecretStore did not persist OpenAI vault key: err=%v", err)
	}
	if !st.KeyConfigured.Get() {
		t.Fatal("expected Primary OpenAI KeyConfigured=true immediately after saving in API Keys vault")
	}
	if savedCfg.Provider.Active != config.ProviderOpenAI {
		t.Fatalf("expected OnSaveConfig to receive provider=openai, got %q", savedCfg.Provider.Active)
	}

	// Both Planner (https://api.openai.com/v1) and OpenAI Decisions must report automatic OpenAI key reuse!
	pSt := st.effectivePlannerKeyStatus()
	if pSt.Kind != credReused || pSt.ReusedVendor != config.SecretKeyOpenAIAPIKey {
		t.Fatalf("expected Planner to reuse OpenAI vendor key, got %+v", pSt)
	}
	dSt := st.effectiveDecisionKeyStatus()
	if dSt.Kind != credReused || dSt.ReusedVendor != config.SecretKeyOpenAIAPIKey {
		t.Fatalf("expected OpenAI Decisions to reuse OpenAI vendor key, got %+v", dSt)
	}

	// Switching to Role Routing tab should show the "Reusing OpenAI" badge.
	if err := tt.Click(modelsV042Label(LangEN, "tab_routing")); err != nil {
		t.Fatalf("click Role Routing sub-tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Reusing OpenAI") {
		t.Fatal("expected 'Reusing OpenAI' status pill inside Role Routing")
	}

	// Changing Planner BaseURL to a new host AND typing a new Planner key in one Save Changes click
	// must NOT delete the newly typed key via host-bound secret reconciliation.
	st.PlannerBaseURL.Set("https://api.deepseek.com/v1")
	tt.Frame()
	st.PlannerModel.Set("deepseek-chat")
	const syntheticDeepSeekKey = "sk-synthetic-deepseek-planner-key-7744"
	st.PlannerKeyDraft.Set(syntheticDeepSeekKey)
	tt.Frame()
	if err := tt.Click(copyFor(LangEN).SettingsSaveBtn); err != nil {
		t.Fatalf("click Save Changes after host+key change: %v", err)
	}
	select {
	case <-savedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second OnSaveConfig")
	}
	waitForSaveIdle(t, tt, st)
	pRaw, err := secrets.Get(config.SecretKeyPlannerAPIKey)
	if err != nil || string(pRaw) != syntheticDeepSeekKey {
		t.Fatalf("new Planner key was lost during host change + unified Save Changes: err=%v", err)
	}
}

func TestV042OpenAIDecisionProbeNeverLeaksVendorKeyToLoopback(t *testing.T) {
	mygoui.TakeTurn(t)
	var authMu sync.Mutex
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authMu.Lock()
		gotAuth = r.Header.Get("Authorization")
		authMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"answer\":\"yes\",\"confidence\":0.99}"}}]}`))
	}))
	defer srv.Close()

	secrets := config.NewMemorySecretStore()
	_ = secrets.Set(config.SecretKeyOpenAIAPIKey, []byte("sk-proj-stored-vendor-secret"))
	core := NewSessionCore(SessionCoreOptions{Secrets: secrets})
	defer core.Close()

	cfg := config.DefaultConfig()
	cfg.Decision.Strategy = config.DecisionStrategyHybrid
	cfg.Decision.Backend = config.DecisionBackendOpenAI
	cfg.Decision.OpenAIURL = srv.URL + "/v1/decisions"
	cfg.Decision.OpenAIModel = "local-decision-model"

	st := NewSettingsState(mygoui.NewSignal(LangEN), cfg, false, nil)
	st.OnCheckKey = func(k config.SecretKey) (bool, error) { return secrets.Has(k) }
	st.OnTestDecisionConnectionWithDraft = func(c config.Config, slot config.SecretKey, draft []byte, excl bool) (time.Duration, error) {
		return core.testDecisionConnection(context.Background(), c, slot, draft, excl)
	}
	// Also put an unsaved OpenAI vendor key draft into the vault.
	st.KeyVault.Drafts[config.SecretKeyOpenAIAPIKey].Set("sk-proj-unsaved-vendor-draft")

	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 640)
	defer tt.Close()
	st.ActiveTab.Set(TabModels)
	st.ModelsSub.Set(ModelsSubDecision)
	tt.Frame()

	// UI badge MUST NOT claim OpenAI reuse for a loopback decision endpoint (Codex P0-1).
	if decSt := st.effectiveDecisionKeyStatus(); decSt.Kind == credReused {
		t.Fatalf("loopback OpenAI Decision endpoint must NOT report vendor key reuse, got %+v", decSt)
	}

	// Scroll Role Routing into view if needed so the Decision Test Connection button is unobstructed.
	decTestLabel := modelsV042Label(LangEN, "role_decision_title") + " · " + copyFor(LangEN).SettingsTestConnBtn
	for range 6 {
		r, ok := tt.Find(decTestLabel)
		if ok && r.Y+r.H <= 560 {
			break
		}
		tt.Scroll(mygoui.Point{X: 560, Y: 320}, 0, 160)
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	if err := tt.Click(decTestLabel); err != nil {
		r, ok := tt.Find(decTestLabel)
		t.Fatalf("click Decision Test Connection (found=%v rect=%+v): %v", ok, r, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if strings.TrimSpace(st.DecisionConnText.Get()) != "" && !st.DecisionTesting.Get() {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	authMu.Lock()
	hdr := gotAuth
	authMu.Unlock()
	if hdr != "" {
		t.Fatalf("P0-1 regression: loopback decision server received Authorization header %q", hdr)
	}
}

func TestV042HostReconciliationFailureAbortsSaveAndProbesNeverDeleteKeys(t *testing.T) {
	mygoui.TakeTurn(t)
	secrets := config.NewMemorySecretStore()
	const origDeepSeekKey = "sk-persisted-deepseek-planner-key"
	_ = secrets.Set(config.SecretKeyPlannerAPIKey, []byte(origDeepSeekKey))

	cfg := config.DefaultConfig()
	cfg.Planner.Enabled = true
	cfg.Planner.BaseURL = "https://api.deepseek.com/v1"
	cfg.Planner.Model = "deepseek-chat"

	var failClear atomic.Bool
	var saveCfgCalls atomic.Int32
	var probeExcludedDedicated atomic.Bool
	st := NewSettingsState(mygoui.NewSignal(LangEN), cfg, false, nil)
	st.OnSaveKey = func(k config.SecretKey, raw []byte) error { return secrets.Set(k, raw) }
	st.OnClearKey = func(k config.SecretKey) error {
		if failClear.Load() {
			return errors.New("keychain locked")
		}
		return secrets.Delete(k)
	}
	st.OnCheckKey = func(k config.SecretKey) (bool, error) { return secrets.Has(k) }
	st.OnSaveConfig = func(c config.Config) error {
		saveCfgCalls.Add(1)
		return nil
	}
	st.OnTestPlannerConnectionWithDraft = func(_ config.Config, _ config.SecretKey, _ []byte, excl bool) (time.Duration, error) {
		probeExcludedDedicated.Store(excl)
		return 12 * time.Millisecond, nil
	}

	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 640)
	defer tt.Close()
	st.ActiveTab.Set(TabModels)
	st.ModelsSub.Set(ModelsSubPlanner)
	tt.Frame()
	// Codex P1-1: probe MUST NOT delete persisted SecretKeyPlannerAPIKey, and MUST exclude it from probe!
	st.PlannerBaseURL.Set("https://api.anthropic.com/v1")
	tt.Frame()
	plannerTestLabel := modelsV042Label(LangEN, "role_planner_title") + " · " + copyFor(LangEN).SettingsTestConnBtn
	if err := tt.Click(plannerTestLabel); err != nil {
		t.Fatalf("click Planner Test Connection: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if strings.Contains(st.PlannerConnText.Get(), "✓") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !probeExcludedDedicated.Load() {
		t.Fatal("P1-1 regression: probe after unsaved host change must exclude stale persisted dedicated key")
	}
	if has, _ := secrets.Has(config.SecretKeyPlannerAPIKey); !has {
		t.Fatal("P1-1 regression: connection probe deleted persisted Planner credential before Save Changes")
	}

	// 2. Simulate Keychain deletion error on Save Changes -> must abort BEFORE OnSaveConfig and keep old remembered host (Codex P0-2).
	failClear.Store(true)
	if err := tt.Click(copyFor(LangEN).SettingsSaveBtn); err != nil {
		t.Fatalf("click Save Changes with failing OnClearKey: %v", err)
	}
	waitForSaveIdle(t, tt, st)
	if saveCfgCalls.Load() != 0 {
		t.Fatalf("P0-2 regression: OnSaveConfig called %d times despite failed host key reconciliation", saveCfgCalls.Load())
	}
	if !st.FeedbackError.Get() {
		t.Fatal("expected error feedback when host key reconciliation fails")
	}
	if !st.hasHostChangedForSlot(config.SecretKeyPlannerAPIKey, "https://api.anthropic.com/v1") {
		t.Fatal("P0-2 regression: remembered host advanced despite failed OnClearKey")
	}
}

func TestV042VaultEditInvalidatesInFlightProbe(t *testing.T) {
	mygoui.TakeTurn(t)
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderOpenAI
	st := NewSettingsState(mygoui.NewSignal(LangEN), cfg, true, nil)

	started := make(chan struct{})
	release := make(chan struct{})
	st.OnTestConnectionWithDraft = func(_ config.Config, _ config.SecretKey, _ []byte, _ bool) (time.Duration, error) {
		close(started)
		<-release
		return 33 * time.Millisecond, nil
	}

	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 640)
	defer tt.Close()
	st.ActiveTab.Set(TabModels)
	tt.Frame()

	if err := tt.Click(copyFor(LangEN).SettingsTestConnBtn); err != nil {
		t.Fatalf("click Test Connection: %v", err)
	}
	<-started
	// Edit OpenAI draft in the unified vault while probe is in flight (Codex P1-6).
	st.KeyVault.Drafts[config.SecretKeyOpenAIAPIKey].Set("sk-proj-edited-mid-probe")
	tt.Frame()
	close(release)
	time.Sleep(40 * time.Millisecond)
	tt.Frame()

	if got := st.ConnResultText.Get(); got != "" {
		t.Fatalf("P1-6 regression: stale in-flight probe published %q after vault key edit", got)
	}
}

func TestV042STTToggleFromDefaultsValidatesCleanly(t *testing.T) {
	mygoui.TakeTurn(t)
	cfg := config.DefaultConfig()
	st := NewSettingsState(mygoui.NewSignal(LangEN), cfg, false, nil)
	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 640)
	defer tt.Close()

	st.ActiveTab.Set(TabModels)
	st.ModelsSub.Set(ModelsSubDecision)
	tt.Frame()

	// Codex P2-4: Enabling STT from defaults (STTProvider == none) must initialize local_whisper and validate.
	st.V030.STTEnabled.Set(true)
	tt.Frame()
	built, err := st.BuildConfig()
	if err != nil {
		t.Fatalf("P2-4 regression: enabling STT from defaults failed BuildConfig(): %v", err)
	}
	if built.Speech.EffectiveSTTProvider() != config.SpeechSTTLocalWhisper {
		t.Fatalf("expected STTProvider=local_whisper, got %q", built.Speech.EffectiveSTTProvider())
	}
}

func TestV042CloudDecisionToggleAndProgressiveDisclosure(t *testing.T) {
	mygoui.TakeTurn(t)
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderQwen
	cfg.Planner.Enabled = false
	cfg.Decision.Strategy = config.DecisionStrategyLocalOnly
	cfg.Decision.Backend = config.DecisionBackendLocal
	cfg.Grounding.Enabled = false
	cfg.Speech.STTEnabled = false
	cfg.Speech.TTSEnabled = false

	st := NewSettingsState(mygoui.NewSignal(LangZH), cfg, true, nil)
	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 640)
	defer tt.Close()

	st.ActiveTab.Set(TabModels)
	st.ModelsSub.Set(ModelsSubDecision)
	tt.Frame()

	// All 4 optional roles are OFF -> zero internal form fields should be visible (progressive disclosure).
	for _, hiddenLabel := range []string{
		modelsV042Label(LangZH, "field_vision_model"),
		modelsV042Label(LangZH, "field_stt_provider"),
		modelsV042Label(LangZH, "field_tts_provider"),
		copyFor(LangZH).DecisionStrategyLabel,
		copyFor(LangZH).PresetDeepSeekR1Label,
	} {
		if tt.HasText(hiddenLabel) {
			t.Fatalf("disabled role leaked %q into collapsed Role Routing view", hiddenLabel)
		}
	}

	// Toggle Cloud Fast Decision ON via reactive Switch -> upgrades cleanly to local_first + gemini.
	st.KeyVault.CloudDecisionEnabled.Set(true)
	tt.Frame()
	if !st.isCloudDecisionActive() {
		t.Fatal("expected Cloud Fast Decision active after toggling switch ON")
	}
	if st.DecisionStrategy.Get() == string(config.DecisionStrategyLocalOnly) || st.DecisionBackend.Get() == string(config.DecisionBackendLocal) {
		t.Fatalf("contradictory cloud decision state: strategy=%q backend=%q", st.DecisionStrategy.Get(), st.DecisionBackend.Get())
	}

	// Pick Clef, toggle OFF, then toggle back ON -> remembers Clef cleanly!
	st.DecisionBackend.Set(string(config.DecisionBackendClef))
	tt.Frame()
	st.KeyVault.CloudDecisionEnabled.Set(false)
	tt.Frame()
	if st.DecisionStrategy.Get() != string(config.DecisionStrategyLocalOnly) || st.DecisionBackend.Get() != string(config.DecisionBackendLocal) {
		t.Fatalf("expected clean local_only+local when toggled OFF, got strategy=%q backend=%q", st.DecisionStrategy.Get(), st.DecisionBackend.Get())
	}
	st.KeyVault.CloudDecisionEnabled.Set(true)
	tt.Frame()
	if st.DecisionBackend.Get() != string(config.DecisionBackendClef) {
		t.Fatalf("expected remembered backend=clef after OFF->ON, got %q", st.DecisionBackend.Get())
	}
}

func TestV042ScenePresetsTwoWaySync(t *testing.T) {
	mygoui.TakeTurn(t)
	cfg := config.DefaultConfig()
	// Start with cloud TTS enabled to verify ProfileLocalPrivacy disables it (Codex P1-2).
	cfg.Speech.TTSEnabled = true
	cfg.Speech.TTSProvider = config.SpeechTTSOpenAICompat
	cfg.Speech.TTSBaseURL = "https://api.openai.com/v1"

	st := NewSettingsState(mygoui.NewSignal(LangEN), cfg, true, nil)
	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 640)
	defer tt.Close()

	st.ActiveTab.Set(TabModels)
	st.ModelsSub.Set(ModelsSubRealtime)
	tt.Frame()

	for _, pid := range []config.ProfileID{
		config.ProfileLocalPrivacy,
		config.ProfileOfflineTutor,
		config.ProfileHybridValue,
		config.ProfileCloudFlagship,
	} {
		st.ApplyProfilePreset(pid)
		tt.Frame()
		if got := detectedProfileID(st); got != pid {
			t.Fatalf("ApplyProfilePreset(%q): detectedProfileID=%q (want %q)", pid, got, pid)
		}
		if slices.Contains(tt.Texts(), modelsV042Label(LangEN, "preset_custom")) {
			t.Fatalf("preset %q should not show Custom pill when unmodified", pid)
		}
		if pid == config.ProfileLocalPrivacy && st.V030.TTSEnabled.Get() {
			t.Fatal("P1-2 regression: ProfileLocalPrivacy left cloud TTS enabled")
		}
	}

	// Manually toggling Planner OFF from Flagship must switch detectedProfileID to "" and persist ProfileCustom.
	st.PlannerEnabled.Set(false)
	tt.Frame()
	if got := detectedProfileID(st); got != "" {
		t.Fatalf("expected Custom (empty ProfileID) after manual edit, got %q", got)
	}
	if !slices.Contains(tt.Texts(), modelsV042Label(LangEN, "preset_custom")) {
		t.Fatal("expected Custom pill to appear after manual deviation from preset")
	}
	built, err := st.BuildConfig()
	if err != nil {
		t.Fatalf("BuildConfig failed: %v", err)
	}
	if built.Profile != config.ProfileCustom {
		t.Fatalf("P2-3 regression: BuildConfig persisted stale profile %q instead of %q", built.Profile, config.ProfileCustom)
	}
}

func TestV042ModelsHygieneAndCompactBounds(t *testing.T) {
	mygoui.TakeTurn(t)
	for _, lang := range []Language{LangZH, LangZHTW, LangEN} {
		cfg := config.DefaultConfig()
		cfg.Provider.Active = config.ProviderQwen
		st := NewSettingsState(mygoui.NewSignal(lang), cfg, true, nil)
		const w, h = 880, 600
		tt := mygoui.NewTester(func() { RenderSettings(st) }, w, h)

		st.ActiveTab.Set(TabModels)
		for _, sub := range []ModelsSubTab{ModelsSubRealtime, ModelsSubDecision, ModelsSubKeys} {
			st.ModelsSub.Set(sub)
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			for _, label := range []string{
				modelsV042Label(lang, "tab_primary"),
				modelsV042Label(lang, "tab_routing"),
				modelsV042Label(lang, "tab_keys"),
				copyFor(lang).SettingsSaveBtn,
			} {
				r, ok := tt.Find(label)
				if !ok {
					tt.Close()
					t.Fatalf("lang=%s sub=%v: %q not found", lang, sub, label)
				}
				if r.X < 0 || r.X+r.W > w || r.Y < 0 || r.Y+r.H > h {
					tt.Close()
					t.Fatalf("lang=%s sub=%v: %q clipped/overflowed at %dx%d: %+v", lang, sub, label, w, h, r)
				}
			}
		}

		// Expand all roles and verify zero MyGo reactive hygiene violations & distinct text-field labels (Codex P2-6).
		st.ModelsSub.Set(ModelsSubDecision)
		st.PlannerEnabled.Set(true)
		st.KeyVault.CloudDecisionEnabled.Set(true)
		st.DecisionBackend.Set(string(config.DecisionBackendStructured))
		st.V030.GroundingEnabled.Set(true)
		st.V030.STTEnabled.Set(true)
		st.V030.TTSEnabled.Set(true)
		tt.Frame()

		seenFields := map[string]bool{}
		for _, acc := range tt.AccessAll() {
			if acc.Role == mygoui.RoleTextField && acc.Name != "" {
				if seenFields[acc.Name] {
					tt.Close()
					t.Fatalf("lang=%s: duplicate text-field accessibility label %q in expanded Role Routing", lang, acc.Name)
				}
				seenFields[acc.Name] = true
			}
		}

		if u := tt.Untracked(); len(u) > 0 {
			tt.Close()
			t.Fatalf("lang=%s: Untracked signal reads: %+v", lang, u)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			tt.Close()
			t.Fatalf("lang=%s: StaticEffects: %+v", lang, se)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			tt.Close()
			t.Fatalf("lang=%s: OwnedWrites: %+v", lang, ow)
		}
		if sw := tt.StoreWrites(); len(sw) > 0 {
			tt.Close()
			t.Fatalf("lang=%s: StoreWrites: %+v", lang, sw)
		}
		tt.Close()
	}
}
