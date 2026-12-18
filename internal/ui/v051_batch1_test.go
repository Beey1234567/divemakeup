package ui

import (
	"sync/atomic"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
)

func TestV051Batch0CustomPrimaryFitsViewport600AndPresetExpandToggle(t *testing.T) {
	langSig := mygoui.NewSignal(LangZH)
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderCustom
	cfg.Provider.CustomBaseURL = "https://api.deepseek.com/v1"
	cfg.Provider.CustomModel = "deepseek-flash"

	st := NewSettingsState(langSig, cfg, true, nil)
	var tested atomic.Bool
	st.OnTestConnection = func(_ config.Config, _ []byte) (time.Duration, error) {
		tested.Store(true)
		return 12 * time.Millisecond, nil
	}

	// Verify 40px stricter than CI's 920x640 so cross-OS CJK font metrics always have generous headroom!
	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 600)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click(copyFor(LangZH).SettingsTestConnBtn); err != nil {
		t.Fatalf("Batch 0 regression: SettingsTestConnBtn not clickable at 920x600: %v", err)
	}
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tested.Load() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !tested.Load() {
		t.Fatal("expected Test Connection handler to fire at 920x600")
	}

	// Expand hidden presets chip and verify toggle flips cleanly.
	if err := tt.Click("更多预设 (+5)"); err != nil {
		t.Fatalf("click expand presets chip: %v", err)
	}
	tt.Frame()
	if !st.ShowMoreCustomPresets.Get() {
		t.Fatal("expected ShowMoreCustomPresets=true after clicking expand chip")
	}
	if err := tt.Click(v050Label(LangZH, "less_presets")); err != nil {
		t.Fatalf("click collapse presets chip: %v", err)
	}
	tt.Frame()
	if st.ShowMoreCustomPresets.Get() {
		t.Fatal("expected ShowMoreCustomPresets=false after clicking collapse chip")
	}
}

func TestV051Batch1ComputeLiveBarAnchorAndDockPersistence(t *testing.T) {
	// 1. Standard WorkArea already excluding macOS menu bar (WorkArea.Y = 38 > Bounds.Y = 0):
	// MUST preserve WorkArea-first without double-counting 38pt!
	waMac := domain.Rect{X: 0, Y: 38, Width: 1512, Height: 900}
	boundsMac := domain.Rect{X: 0, Y: 0, Width: 1512, Height: 982}
	pt := ComputeLiveBarAnchor(config.LiveBarDockTopCenter, 420, 56, waMac, boundsMac, "darwin")
	if pt.Y != 52 { // 38 + 14
		t.Fatalf("expected WorkArea-first Y=52 without double notch offset, got %+v", pt)
	}

	// 2. macOS fallback when WorkArea.Y == Bounds.Y (notch/menu bar not excluded):
	// MUST apply conservative 38pt notch safe inset!
	waFlat := domain.Rect{X: 0, Y: 0, Width: 1512, Height: 982}
	ptNotch := ComputeLiveBarAnchor(config.LiveBarDockTopCenter, 420, 56, waFlat, boundsMac, "darwin")
	if ptNotch.Y != 38 {
		t.Fatalf("expected macOS notch fallback Y=38, got %+v", ptNotch)
	}

	// 3. Negative multi-monitor left display & all 4 dock anchors.
	negWA := domain.Rect{X: -1920, Y: 0, Width: 1920, Height: 1040}
	ptBottom := ComputeLiveBarAnchor(config.LiveBarDockBottomCenter, 400, 60, negWA, negWA, "windows")
	if ptBottom.X != -1160 || ptBottom.Y != 966 { // -1920 + (1920-400)/2 = -1160; 1040 - 60 - 14 = 966
		t.Fatalf("unexpected negative-monitor bottom_center anchor: %+v", ptBottom)
	}
	ptRight := ComputeLiveBarAnchor(config.LiveBarDockTopRight, 400, 60, negWA, negWA, "windows")
	if ptRight.X != -414 || ptRight.Y != 14 {
		t.Fatalf("unexpected top_right anchor: %+v", ptRight)
	}
	ptLeft := ComputeLiveBarAnchor(config.LiveBarDockTopLeft, 400, 60, negWA, negWA, "linux")
	if ptLeft.X != -1906 || ptLeft.Y != 14 {
		t.Fatalf("unexpected top_left anchor: %+v", ptLeft)
	}

	// 4. Oversized panel clamps safely to area origin instead of producing negative overflow.
	tinyWA := domain.Rect{X: 100, Y: 50, Width: 200, Height: 40}
	ptClamp := ComputeLiveBarAnchor(config.LiveBarDockBottomCenter, 500, 80, tinyWA, tinyWA, "linux")
	if ptClamp.X != 100 || ptClamp.Y != 50 {
		t.Fatalf("expected oversized panel clamped to area origin (100,50), got %+v", ptClamp)
	}

	// 5. Config roundtrip + invalid dock rejection.
	cfg := config.DefaultConfig()
	cfg.UI.LiveBarDock = config.LiveBarDockTopRight
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid LiveBarDock failed Validate: %v", err)
	}
	cfg.UI.LiveBarDock = "invalid_corner"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected invalid LiveBarDock to fail Validate")
	}

	// 6. SettingsState roundtrip persists LiveBarDock cleanly.
	langSig := mygoui.NewSignal(LangEN)
	cfg.UI.LiveBarDock = config.LiveBarDockBottomCenter
	st := NewSettingsState(langSig, cfg, false, nil)
	if st.LiveBarDock.Get() != string(config.LiveBarDockBottomCenter) {
		t.Fatalf("expected LiveBarDock=bottom_center, got %q", st.LiveBarDock.Get())
	}
	st.LiveBarDock.Set(string(config.LiveBarDockTopLeft))
	built, err := st.BuildConfig()
	if err != nil {
		t.Fatalf("BuildConfig: %v", err)
	}
	if built.UI.LiveBarDock != config.LiveBarDockTopLeft {
		t.Fatalf("expected built LiveBarDock=top_left, got %q", built.UI.LiveBarDock)
	}
}
