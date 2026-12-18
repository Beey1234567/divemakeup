package ui

import (
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
)

func TestV025AllEightLanguagesCompleteAndSystemLocaleResolution(t *testing.T) {
	// 1. Every single string field in Copy MUST be non-empty across all 8 languages.
	for _, lang := range AllConcreteLanguages() {
		c := copyFor(lang)
		v := reflect.ValueOf(c)
		typ := v.Type()
		for i := 0; i < v.NumField(); i++ {
			if v.Field(i).Kind() == reflect.String && strings.TrimSpace(v.Field(i).String()) == "" {
				t.Fatalf("lang %q has empty Copy.%s", lang, typ.Field(i).Name)
			}
		}
		// Every Issue & Action MUST localize cleanly without empty strings.
		for _, code := range control.AllIssueCodes() {
			iss := control.NewIssue(code)
			if strings.TrimSpace(iss.Title(string(lang))) == "" || strings.TrimSpace(iss.Summary(string(lang))) == "" {
				t.Fatalf("lang %q issue %q has empty title or summary", lang, code)
			}
			for _, act := range iss.Actions {
				if strings.TrimSpace(act.Label(string(lang))) == "" {
					t.Fatalf("lang %q action %q has empty label", lang, act.Kind)
				}
			}
		}
	}

	// 2. Follow System OS locale matching across BCP-47 tags and Unix locale strings.
	cases := []struct {
		locales []string
		want    Language
	}{
		{[]string{"zh-Hans-CN", "en-US"}, LangZH},
		{[]string{"zh_CN.UTF-8"}, LangZH},
		{[]string{"zh-Hant-TW", "zh-Hans"}, LangZHTW},
		{[]string{"zh-HK"}, LangZHTW},
		{[]string{"ja-JP"}, LangJA},
		{[]string{"de-DE"}, LangDE},
		{[]string{"ko-KR"}, LangKO},
		{[]string{"es-MX"}, LangES},
		{[]string{"fr-FR"}, LangFR},
		{[]string{"en-GB"}, LangEN},
		{[]string{"C", "POSIX", ""}, LangEN},
		{[]string{"it-IT", "fr-CA"}, LangFR},
	}
	for _, tc := range cases {
		if got := ResolveSystemLanguage(tc.locales...); got != tc.want {
			t.Fatalf("ResolveSystemLanguage(%v) = %q, want %q", tc.locales, got, tc.want)
		}
	}
}

func TestV025LiveBarRestoreMenusAndAboutWebsite(t *testing.T) {
	// Verify Tray, Dock, and App menus all carry Show LiveBar & About Dive Makeup across all 8 languages.
	for _, lang := range AllConcreteLanguages() {
		c := copyFor(lang)
		trayM := BuildTrayMenu(lang, TrayCallbacks{})
		if trayM.ItemByID("show_livebar") == nil || trayM.ItemByID("open_about") == nil {
			t.Fatalf("lang %q tray menu missing show_livebar or open_about", lang)
		}
		dockM := BuildDockMenu(lang, TrayCallbacks{})
		if dockM.ItemByID("dock_show_livebar") == nil || dockM.ItemByID("dock_open_about") == nil {
			t.Fatalf("lang %q dock menu missing show_livebar or open_about", lang)
		}
		appM := BuildAppMenu(lang, TrayCallbacks{})
		if appM.ItemByID("win_show_livebar") == nil || appM.ItemByID("app_about") == nil {
			t.Fatalf("lang %q app menu missing win_show_livebar or app_about", lang)
		}
		if trayM.ItemByID("show_livebar").Label != c.TrayShowLiveBar {
			t.Fatalf("lang %q tray show_livebar label mismatch", lang)
		}
	}

	// Headless UI interaction: General tab -> Show LiveBar, Language switching -> About tab -> https://dive.makeup
	lang := mygoui.NewSignal(LangZH)
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderQwen
	st := NewSettingsState(lang, cfg, true, []DisplayChoice{{ID: "d1", Label: "Built-in Retina Display (2560x1600)", Primary: true}})

	var showLiveBarClicks int
	var openedURL string
	var testedProvider atomic.Value
	st.OnShowLiveBar = func() { showLiveBarClicks++ }
	st.OnOpenURL = func(u string) { openedURL = u }
	st.OnTestConnection = func(c config.Config, _ []byte) (time.Duration, error) {
		testedProvider.Store(c.Provider.Active)
		return 88 * time.Millisecond, nil
	}

	tt := newVisualTester(t, func() { RenderSettings(st) }, 920, 640)

	// 1. Models & Keys tab: switch to OpenAI Realtime & Custom Model (Ollama preset) + Test Connection!
	st.ActiveTab.Set(TabModels)
	_ = rasterizeFrame(t, tt, 920, 640)
	if err := tt.Click(copyFor(LangZH).ProviderOpenAIName); err != nil {
		t.Fatalf("click OpenAI Realtime card: %v", err)
	}
	_ = rasterizeFrame(t, tt, 920, 640)
	if st.Provider.Get() != string(config.ProviderOpenAI) {
		t.Fatalf("expected provider=openai, got %q", st.Provider.Get())
	}

	if err := tt.Click(copyFor(LangZH).ProviderCustomName); err != nil {
		t.Fatalf("click Custom Model card: %v", err)
	}
	imgCustom := rasterizeFrame(t, tt, 920, 640)
	if st.Provider.Get() != string(config.ProviderCustom) {
		t.Fatalf("expected provider=custom, got %q", st.Provider.Get())
	}

	// Click Test Connection -> verify async probe updates ConnResultText cleanly!
	if err := tt.Click(copyFor(LangZH).SettingsTestConnBtn); err != nil {
		t.Fatalf("click Test Connection: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if strings.Contains(st.ConnResultText.Get(), "88 ms") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	gotProv, _ := testedProvider.Load().(config.ProviderID)
	if gotProv != config.ProviderCustom || !strings.Contains(st.ConnResultText.Get(), "88 ms") {
		t.Fatalf("expected Test Connection OK (88 ms) for custom, got prov=%q text=%q", gotProv, st.ConnResultText.Get())
	}

	// Apply Local Ollama preset programmatically & check fields
	presets := CustomModelPresets(copyFor(LangZH))
	st.ApplyCustomPreset(presets[len(presets)-1])
	if !config.IsLoopbackEndpoint(st.CustomBaseURL.Get()) {
		t.Fatalf("expected loopback Ollama preset URL, got %q", st.CustomBaseURL.Get())
	}

	// 2. General tab: click Show LiveBar button + switch language to French!
	if err := tt.Click(copyFor(LangZH).NavGeneral); err != nil {
		t.Fatalf("click General tab: %v", err)
	}
	imgGeneral := rasterizeFrame(t, tt, 920, 640)
	if err := tt.Click(copyFor(LangZH).SettingsShowLiveBarBtn); err != nil {
		t.Fatalf("click Show LiveBar in General tab: %v", err)
	}
	if showLiveBarClicks != 1 {
		t.Fatalf("expected OnShowLiveBar called once, got %d", showLiveBarClicks)
	}

	if err := tt.Click("Français"); err != nil {
		t.Fatalf("click Français language chip: %v", err)
	}
	_ = rasterizeFrame(t, tt, 920, 640)
	if st.Lang.Get() != LangFR || st.LangPref.Get() != LangFR {
		t.Fatalf("expected Lang=fr LangPref=fr, got lang=%q pref=%q", st.Lang.Get(), st.LangPref.Get())
	}

	// Test About tab in French first, then switch back to ZH and verify https://dive.makeup CTA!
	if err := tt.Click(copyFor(LangFR).NavAbout); err != nil {
		t.Fatalf("click About tab in French: %v", err)
	}
	_ = rasterizeFrame(t, tt, 920, 640)
	st.Lang.Set(LangZH)
	st.LangPref.Set(LangZH)
	tt.Frame()
	if err := tt.Click(copyFor(LangZH).NavAbout); err != nil {
		t.Fatalf("click About tab: %v", err)
	}
	imgAbout := rasterizeFrame(t, tt, 920, 640)
	if err := tt.Click(copyFor(LangZH).AboutVisitWebsiteBtn); err != nil {
		t.Fatalf("click Visit dive.makeup button: %v", err)
	}
	if openedURL != OfficialWebsiteURL {
		t.Fatalf("expected OnOpenURL(%q), got %q", OfficialWebsiteURL, openedURL)
	}

	// Save optional inspection PNGs when requested via DIVECYOU_DUMP_V025_PNGS=<dir>
	if outDir := strings.TrimSpace(os.Getenv("DIVECYOU_DUMP_V025_PNGS")); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		for fname, im := range map[string]image.Image{
			"v025_models_custom.png": imgCustom,
			"v025_general_8lang.png": imgGeneral,
			"v025_about.png":         imgAbout,
		} {
			if f, err := os.Create(filepath.Join(outDir, fname)); err == nil {
				_ = png.Encode(f, im)
				_ = f.Close()
			}
		}
	}
}

func TestV025DecisionAndPlannerSubTabsAndLiveLoopbackProbes(t *testing.T) {
	// Spin up a local loopback mock OpenAI-compat server acting as BOTH Structured Decision & DeepSeek Planner!
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-chat"}]}`))
			return
		}
		if r.URL.Path == "/v1/chat/completions" {
			ans := `{"answers":{"probe_ready":{"probability":0.95,"confidence":0.96,"refusal":""}}}`
			resp := map[string]any{
				"choices": []map[string]any{
					{"message": map[string]any{"role": "assistant", "content": ans}},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	secrets := config.NewMemorySecretStore()
	core := NewSessionCore(SessionCoreOptions{Secrets: secrets})
	defer core.Close()

	// 1. Real SessionCore.TestDecisionConnection & TestPlannerConnection against local loopback server!
	cfg := config.DefaultConfig()
	cfg.Decision.Strategy = config.DecisionStrategyHybrid
	cfg.Decision.Backend = config.DecisionBackendStructured
	cfg.Decision.StructuredURL = srv.URL + "/v1"
	cfg.Decision.StructuredModel = "deepseek-v4.1-flash"
	if _, err := core.TestDecisionConnection(context.Background(), cfg, nil); err != nil {
		t.Fatalf("TestDecisionConnection loopback structured failed: %v", err)
	}

	cfg.Planner.Enabled = true
	cfg.Planner.Protocol = config.CustomProtocolOpenAI
	cfg.Planner.BaseURL = srv.URL + "/v1"
	cfg.Planner.Model = "deepseek-chat"
	if _, err := core.TestPlannerConnection(context.Background(), cfg, nil); err != nil {
		t.Fatalf("TestPlannerConnection loopback DeepSeek failed: %v", err)
	}

	// 2. Headless UI test clicking Decision (L1) & General LLM (L3 Planner) sub-tabs + Save + Probes!
	lang := mygoui.NewSignal(LangZH)
	st := NewSettingsState(lang, cfg, true, nil)
	st.OnSaveKey = func(k config.SecretKey, raw []byte) error { return secrets.Set(k, raw) }
	st.OnProviderChanged = func(k config.SecretKey) bool {
		ok, _ := secrets.Has(k)
		return ok
	}
	st.OnTestDecisionConnection = func(c config.Config, draft []byte) (time.Duration, error) {
		return core.TestDecisionConnection(context.Background(), c, draft)
	}
	st.OnTestPlannerConnection = func(c config.Config, draft []byte) (time.Duration, error) {
		return core.TestPlannerConnection(context.Background(), c, draft)
	}

	tt := newVisualTester(t, func() { RenderSettings(st) }, 920, 640)
	st.ActiveTab.Set(TabModels)
	_ = rasterizeFrame(t, tt, 920, 640)

	// Switch to L3 Planner in the Master-Detail left rail and test loopback DeepSeek server!
	if err := tt.Click(v050Label(LangZH, "rail_planner")); err != nil {
		t.Fatalf("click Planner rail item: %v", err)
	}
	_ = rasterizeFrame(t, tt, 920, 640)
	if st.ModelsSub.Get() != ModelsSubPlanner {
		t.Fatalf("expected ModelsSubPlanner, got %v", st.ModelsSub.Get())
	}
	// Run Planner Test Connection against loopback mock DeepSeek server!
	plannerTestLabel := modelsV042Label(LangZH, "role_planner_title") + " · " + copyFor(LangZH).SettingsTestConnBtn
	if err := tt.Click(plannerTestLabel); err != nil {
		t.Fatalf("click Planner Test Connection: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if strings.Contains(st.PlannerConnText.Get(), "✓") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !strings.Contains(st.PlannerConnText.Get(), "✓") {
		t.Fatalf("expected Planner probe OK, got %q", st.PlannerConnText.Get())
	}
	// Click DeepSeek V4 Pro preset -> updates PlannerModel to deepseek-v4-pro (replacing retired deepseek-reasoner)
	if err := tt.Click(copyFor(LangZH).PresetDeepSeekR1Label); err != nil {
		t.Fatalf("click DeepSeek Pro preset: %v", err)
	}
	imgPlanner := rasterizeFrame(t, tt, 920, 640)
	if st.PlannerModel.Get() != "deepseek-v4-pro" {
		t.Fatalf("expected PlannerModel=deepseek-v4-pro, got %q", st.PlannerModel.Get())
	}

	// Switch to L1 Decision rail item, click Cloudflare Clef, switch back to Structured & run Decision Test Connection!
	if err := tt.Click(modelsV042Label(LangZH, "tab_routing")); err != nil {
		t.Fatalf("click Decision rail item: %v", err)
	}
	_ = rasterizeFrame(t, tt, 920, 640)
	if err := tt.Click(copyFor(LangZH).DecisionClefName); err != nil {
		t.Fatalf("click Cloudflare Clef card: %v", err)
	}
	imgDecisionClef := rasterizeFrame(t, tt, 920, 640)
	if err := tt.Click(copyFor(LangZH).DecisionStructuredName); err != nil {
		t.Fatalf("click Structured Decision card: %v", err)
	}
	_ = rasterizeFrame(t, tt, 920, 640)
	decTestLabel := modelsV042Label(LangZH, "role_decision_title") + " · " + copyFor(LangZH).SettingsTestConnBtn
	for range 4 {
		r, ok := tt.Find(decTestLabel)
		if ok && r.Y+r.H <= 560 {
			break
		}
		tt.Scroll(mygoui.Point{X: 600, Y: 320}, 0, 140)
		tt.Advance(80 * time.Millisecond)
		tt.Frame()
	}
	if err := tt.Click(decTestLabel); err != nil {
		t.Fatalf("click Decision Test Connection: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if strings.Contains(st.DecisionConnText.Get(), "✓") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !strings.Contains(st.DecisionConnText.Get(), "✓") {
		t.Fatalf("expected Decision probe OK, got %q", st.DecisionConnText.Get())
	}

	if outDir := strings.TrimSpace(os.Getenv("DIVECYOU_DUMP_V025_PNGS")); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		for fname, im := range map[string]image.Image{
			"v025_models_decision_clef.png": imgDecisionClef,
			"v025_models_planner.png":       imgPlanner,
		} {
			if f, err := os.Create(filepath.Join(outDir, fname)); err == nil {
				_ = png.Encode(f, im)
				_ = f.Close()
			}
		}
	}
}
