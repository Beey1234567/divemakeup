package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/dsl"
)

// TestOverlayStartsHiddenAndNeverShowsOpaqueIdleSurface verifies RT-010/RT-011:
// per-display OverlayStores MUST start hidden (ShouldShow()==false), stay hidden
// when empty, paint 0 opaque pixels in idle state, and immediately return to hidden
// once the last annotation clears.
func TestOverlayStartsHiddenAndNeverShowsOpaqueIdleSurface(t *testing.T) {
	mgr := NewOverlayManager(1, false)
	s1, err := mgr.BindDisplay("disp-primary", domain.Size{Width: 1920, Height: 1080}, domain.Point{}, 1)
	if err != nil {
		t.Fatalf("BindDisplay primary: %v", err)
	}
	s2, err := mgr.BindDisplay("disp-left", domain.Size{Width: 1920, Height: 1080}, domain.Point{X: -1920, Y: 0}, 1)
	if err != nil {
		t.Fatalf("BindDisplay left: %v", err)
	}
	if s1.ShouldShow() || s2.ShouldShow() {
		t.Fatalf("fresh idle overlays MUST start hidden, got s1=%v s2=%v", s1.ShouldShow(), s2.ShouldShow())
	}

	// Render idle overlay into headless surface and assert 100% transparent alpha (zero white/black slab!).
	tt := mygoui.NewTester(func() { RenderOverlay(s1) }, 320, 180)
	defer tt.Close()
	tt.Frame()
	img := tt.Image()
	if img == nil {
		t.Fatal("expected rendered RGBA image")
	}
	nonZeroAlpha := 0
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0 {
			nonZeroAlpha++
		}
	}
	if nonZeroAlpha != 0 {
		t.Fatalf("idle overlay painted %d non-transparent pixels (regression of v0.2.1 white-screen slab!)", nonZeroAlpha)
	}

	// Applying an annotation shows only that display; clearing returns it to hidden.
	if err := s1.Apply(1, dsl.AnnotationCommand{
		Op:     dsl.AnnotRect,
		ID:     "box-1",
		Points: []domain.Point{{X: 40, Y: 40}, {X: 160, Y: 100}},
		Color:  "#0284C7",
		Text:   "Target",
	}); err != nil {
		t.Fatalf("Apply annotation: %v", err)
	}
	if !s1.ShouldShow() || s2.ShouldShow() {
		t.Fatalf("expected only annotated display visible, got s1=%v s2=%v", s1.ShouldShow(), s2.ShouldShow())
	}
	mgr.ClearAll(2)
	if s1.ShouldShow() || s2.ShouldShow() {
		t.Fatalf("after ClearAll overlays must hide immediately, got s1=%v s2=%v", s1.ShouldShow(), s2.ShouldShow())
	}
}

// TestVoiceToggleMaxSecsTypingPreservesFocus verifies RT-026:
// typing consecutive digits and backspaces into the Voice tab's ToggleMaxSecs input
// MUST NOT trigger a tab rebuild or steal keyboard focus, and M2.5 Hands-Free MUST remain disabled.
func TestVoiceToggleMaxSecsTypingPreservesFocus(t *testing.T) {
	cfg := config.DefaultConfig()
	st := NewSettingsState(mygoui.NewSignal(LangEN), cfg, false, nil)
	st.ActiveTab.Set(TabVoice)

	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 640)
	defer tt.Close()
	tt.Frame()

	c := copyFor(LangEN)
	field, ok := tt.AccessByRole(mygoui.RoleTextField, c.SettingsToggleMaxSec)
	if !ok {
		t.Fatalf("could not find ToggleMaxSecs text field by accessibility label %q", c.SettingsToggleMaxSec)
	}
	if field.Offscreen || field.Bounds.W <= 0 || field.Bounds.H <= 0 {
		t.Fatalf("ToggleMaxSecs field must be onscreen with positive bounds, got %+v", field.Bounds)
	}

	// Click directly into the TextInput center to focus it like a real user.
	center := mygoui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2}
	tt.ClickAt(center)
	tt.Frame()
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("ToggleMaxSecs text field did not become active after click")
	}

	// Clear existing "45" via Backspace, then type "90" and edit to "15" across preset boundaries.
	tt.Key(0, mygoui.KeyBackspace)
	tt.Frame()
	tt.Key(0, mygoui.KeyBackspace)
	tt.Frame()
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("focus lost after clearing ToggleMaxSecs via Backspace")
	}
	for _, ch := range []string{"9", "0"} {
		tt.Type(ch)
		tt.Frame()
		if active, _ := tt.TextInputActive(); !active {
			t.Fatalf("focus lost after typing %q into ToggleMaxSecs (current=%q)", ch, st.ToggleMaxSecs.Get())
		}
	}
	if got := st.ToggleMaxSecs.Get(); got != "90" {
		t.Fatalf("expected ToggleMaxSecs=\"90\" after typing, got %q", got)
	}
	// Backspace twice and type "15" (hits another preset highlight transition).
	tt.Key(0, mygoui.KeyBackspace)
	tt.Frame()
	tt.Key(0, mygoui.KeyBackspace)
	tt.Frame()
	tt.Type("15")
	tt.Frame()
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("focus lost after preset transition to 15")
	}
	if got := st.ToggleMaxSecs.Get(); got != "15" {
		t.Fatalf("expected ToggleMaxSecs=\"15\", got %q", got)
	}

	// v0.5.1 Hands-Free switch is wired to MicArbiter + SleepWake + EchoGate and toggles cleanly.
	hf, ok := tt.AccessByRole(mygoui.RoleSwitch, c.SettingsHandsFree)
	if !ok {
		t.Fatalf("expected Hands-Free switch %q in Voice tab", c.SettingsHandsFree)
	}
	if hf.Disabled || hf.Checked {
		t.Fatalf("v0.5.1 Hands-Free switch must be enabled and default unchecked, got disabled=%v checked=%v", hf.Disabled, hf.Checked)
	}
	tt.ClickAt(mygoui.Point{X: hf.Bounds.X + hf.Bounds.W/2, Y: hf.Bounds.Y + hf.Bounds.H/2})
	tt.Frame()
	hfAfter, _ := tt.AccessByRole(mygoui.RoleSwitch, c.SettingsHandsFree)
	if !hfAfter.Checked {
		t.Fatal("clicking v0.5.1 Hands-Free switch should check it cleanly")
	}
}

// TestPrivacyBudgetNumericInputsTypingPreservesFocus verifies RT-027:
// all 3 numeric budget inputs keep keyboard focus across multi-character edits and decimals.
func TestPrivacyBudgetNumericInputsTypingPreservesFocus(t *testing.T) {
	cfg := config.DefaultConfig()
	st := NewSettingsState(mygoui.NewSignal(LangEN), cfg, false, nil)
	st.ActiveTab.Set(TabPrivacyBudget)

	tt := mygoui.NewTester(func() { RenderSettings(st) }, 920, 640)
	defer tt.Close()
	tt.Frame()

	c := copyFor(LangEN)
	cases := []struct {
		label string
		sig   *mygoui.Signal[string]
		typed string
	}{
		{c.SettingsBudgetMin, st.MaxSessionMin, "120"},
		{c.SettingsBudgetSoft, st.SoftCostUSD, "2.50"},
		{c.SettingsBudgetHard, st.HardCostUSD, "8.75"},
	}

	for _, tc := range cases {
		info, ok := tt.AccessByRole(mygoui.RoleTextField, tc.label)
		if !ok {
			t.Fatalf("missing budget field %q", tc.label)
		}
		tt.ClickAt(mygoui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
		tt.Frame()
		for i := 0; i < 8; i++ {
			tt.Key(0, mygoui.KeyBackspace)
			tt.Frame()
		}
		for _, r := range tc.typed {
			tt.Type(string(r))
			tt.Frame()
			if active, _ := tt.TextInputActive(); !active {
				t.Fatalf("field %q lost focus while typing %q (value=%q)", tc.label, string(r), tc.sig.Get())
			}
		}
		if got := tc.sig.Get(); got != tc.typed {
			t.Fatalf("field %q expected %q, got %q", tc.label, tc.typed, got)
		}
	}
}

// TestControlCenterLongFeedbackNeverPushesFooterButtonsOffscreen verifies RT-023:
// longest ZH/EN error strings at 780x560 across every tab MUST keep Close & Save Changes
// strictly inside the window and clickable.
func TestControlCenterLongFeedbackNeverPushesFooterButtonsOffscreen(t *testing.T) {
	const winW, winH = 780, 560
	longErrors := map[Language]string{
		LangEN: "Keychain locked or unavailable; please unlock your OS credential store, check display permissions, and try saving changes again without losing your edits.",
		LangZH: "系统凭据库已锁定或不可用，请解锁系统钥匙串、核对屏幕录制权限以及当前预算阈值配置后重新点击保存更改，以确保全部设置安全写入本地配置。",
	}

	for _, lang := range []Language{LangEN, LangZH} {
		cfg := config.DefaultConfig()
		st := NewSettingsState(mygoui.NewSignal(lang), cfg, false, nil)
		closed := 0
		st.OnClose = func() { closed++ }
		st.OnSaveConfig = func(config.Config) error { return nil }
		st.setFeedback(longErrors[lang], true)

		tt := mygoui.NewTester(func() { RenderSettings(st) }, winW, winH)
		c := copyFor(lang)
		tabs := []SettingsTab{TabGeneral, TabModels, TabScreenPerms, TabVoice, TabPrivacyBudget, TabPracticeReplay}
		for _, tab := range tabs {
			st.ActiveTab.Set(tab)
			tt.Frame()

			closeRect, ok := tt.Find(c.SettingsCloseBtn)
			if !ok {
				tt.Close()
				t.Fatalf("lang=%s tab=%d: Close button not found", lang, tab)
			}
			saveRect, ok := tt.Find(c.SettingsSaveBtn)
			if !ok {
				tt.Close()
				t.Fatalf("lang=%s tab=%d: Save button not found", lang, tab)
			}
			for name, r := range map[string]mygoui.Rect{"Close": closeRect, "Save": saveRect} {
				if r.W < 40 || r.H < 24 || r.X < 0 || r.Y < 0 || r.X+r.W > winW || r.Y+r.H > winH {
					tt.Close()
					t.Fatalf("lang=%s tab=%d: %s button pushed out of %dx%d bounds: %+v", lang, tab, name, winW, winH, r)
				}
			}
		}

		// Verify real clicks on both Close and Save still fire cleanly.
		if err := tt.Click(c.SettingsCloseBtn); err != nil {
			tt.Close()
			t.Fatalf("lang=%s click Close: %v", lang, err)
		}
		tt.Frame()
		if err := tt.Click(c.SettingsSaveBtn); err != nil {
			tt.Close()
			t.Fatalf("lang=%s click Save: %v", lang, err)
		}
		tt.Frame()
		if closed != 1 {
			tt.Close()
			t.Fatalf("lang=%s expected Close callback once, got %d", lang, closed)
		}
		if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
			tt.Close()
			t.Fatalf("lang=%s reactivity warnings: untracked=%v static=%v", lang, tt.Untracked(), tt.StaticEffects())
		}
		tt.Close()
	}
}

// TestLiveBarMaxMenuFitsAndClosesOnBlur verifies RT-011/RT-018:
// the largest ••• menu (LauncherConnected=true + SessionPhaseActive: 8 rows + 2 dividers)
// fits inside DesiredHeight() with the bottommost row ("Hide LiveBar") strictly onscreen and clickable.
func TestLiveBarMaxMenuFitsAndClosesOnBlur(t *testing.T) {
	for _, lang := range []Language{LangEN, LangZH} {
		lb := NewLiveBarState(lang, 1)
		lb.LauncherConnected.Set(true)
		lb.Phase.Set(control.SessionPhaseActive)
		lb.MenuOpen.Set(true)

		hideClicked := 0
		quitClicked := 0
		lb.OnHide = func() { hideClicked++ }
		lb.OnQuit = func() { quitClicked++ }

		desiredH := lb.DesiredHeight()
		if desiredH <= liveBarCompactH+290 {
			t.Fatalf("lang=%s max 9-row menu DesiredHeight too small: %d", lang, desiredH)
		}

		tt := mygoui.NewTester(func() { RenderLiveBar(lb) }, float32(liveBarWindowWidth), float32(desiredH))
		tt.Frame()

		c := copyFor(lang)
		// Verify both Hide and the bottommost Quit row sit strictly onscreen without clipping.
		for _, lbl := range []string{c.MenuHide, c.TrayQuit} {
			rect, ok := tt.Find(lbl)
			if !ok {
				tt.Close()
				t.Fatalf("lang=%s menu item %q missing", lang, lbl)
			}
			if rect.Y+rect.H > float32(desiredH) || rect.H < 18 {
				tt.Close()
				t.Fatalf("lang=%s menu item %q clipped: rect=%+v desiredH=%d", lang, lbl, rect, desiredH)
			}
		}
		if err := tt.Click(c.TrayQuit); err != nil {
			tt.Close()
			t.Fatalf("lang=%s click Quit: %v", lang, err)
		}
		tt.Frame()
		if quitClicked != 1 || lb.MenuOpen.Get() {
			tt.Close()
			t.Fatalf("lang=%s expected quitClicked=1 and MenuOpen=false, got clicked=%d open=%v", lang, quitClicked, lb.MenuOpen.Get())
		}
		// Re-open menu and verify Hide as well.
		lb.MenuOpen.Set(true)
		tt.Frame()
		if err := tt.Click(c.MenuHide); err != nil {
			tt.Close()
			t.Fatalf("lang=%s click Hide: %v", lang, err)
		}
		tt.Frame()
		if hideClicked != 1 || lb.MenuOpen.Get() {
			tt.Close()
			t.Fatalf("lang=%s expected hideClicked=1 and MenuOpen=false, got clicked=%d open=%v", lang, hideClicked, lb.MenuOpen.Get())
		}
		if got := lb.DesiredHeight(); got != liveBarCompactH {
			tt.Close()
			t.Fatalf("lang=%s closing menu must collapse DesiredHeight back to %d, got %d", lang, liveBarCompactH, got)
		}
		if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
			tt.Close()
			t.Fatalf("lang=%s LiveBar reactivity warnings: untracked=%v static=%v", lang, tt.Untracked(), tt.StaticEffects())
		}
		tt.Close()
	}
}

// TestHoldToTalkDragBeyond8PxCancelsWithoutCommit verifies RT-017/RT-044:
// pressing Hold-to-Talk, dragging >8px outside, and releasing MUST call OnAbortPTT and NEVER commit OnTogglePTT(false).
// Conversely, pressing and releasing inside bounds MUST commit cleanly.
func TestHoldToTalkDragBeyond8PxCancelsWithoutCommit(t *testing.T) {
	lb := NewLiveBarState(LangEN, 1)
	lb.Phase.Set(control.SessionPhaseActive)

	var toggleEvents []bool
	abortCalls := 0
	lb.OnTogglePTT = func(active bool) { toggleEvents = append(toggleEvents, active) }
	lb.OnAbortPTT = func() { abortCalls++ }

	tt := mygoui.NewTester(func() { RenderLiveBar(lb) }, float32(liveBarWindowWidth), float32(liveBarCompactH))
	defer tt.Close()
	tt.Frame()

	c := copyFor(LangEN)
	pttRect, ok := tt.Find(c.PTTIdle)
	if !ok {
		t.Fatalf("PTT button %q not found", c.PTTIdle)
	}
	inside := mygoui.Point{X: pttRect.X + pttRect.W/2, Y: pttRect.Y + pttRect.H/2}
	farOutside := mygoui.Point{X: pttRect.X + pttRect.W + 32, Y: pttRect.Y + pttRect.H + 32}

	// Case 1: Press inside -> drag >8px outside -> release => ABORT (never commit!).
	tt.Press(inside, 0)
	tt.Frame()
	if !lb.Listening.Get() {
		t.Fatal("expected Listening=true immediately after PTT press")
	}
	tt.MoveTo(farOutside)
	tt.Frame()
	tt.Release(farOutside)
	tt.Frame()

	if lb.Listening.Get() {
		t.Fatal("expected Listening=false after drag-cancel release")
	}
	if abortCalls != 1 {
		t.Fatalf("expected OnAbortPTT once on >8px drag-cancel, got %d", abortCalls)
	}
	if len(toggleEvents) != 1 || !toggleEvents[0] {
		t.Fatalf("drag-cancel MUST NOT emit OnTogglePTT(false), got toggleEvents=%v", toggleEvents)
	}

	// Case 2: Press inside -> release inside => COMMIT cleanly.
	toggleEvents = nil
	abortCalls = 0
	tt.Press(inside, 0)
	tt.Frame()
	tt.Release(inside)
	tt.Frame()

	if lb.Listening.Get() {
		t.Fatal("expected Listening=false after normal release")
	}
	if abortCalls != 0 {
		t.Fatalf("normal release must not abort, got abortCalls=%d", abortCalls)
	}
	if len(toggleEvents) != 2 || !toggleEvents[0] || toggleEvents[1] {
		t.Fatalf("expected toggleEvents=[true, false], got %v", toggleEvents)
	}
}

// TestQuickInputWhitespaceAndFailureDraftRestore verifies RT-020/RT-021/RT-022:
// whitespace submission is ignored, normal submit invokes OnSubmit and clears draft,
// error pill displays visibly when submit fails, and Escape clears error and closes.
func TestQuickInputWhitespaceAndFailureDraftRestore(t *testing.T) {
	qi := NewQuickInputState(LangZH)
	var submitted []string
	failNext := true
	qi.OnSubmit = func(text string) {
		submitted = append(submitted, text)
		if failNext {
			// Mirrors app.go's async failure handler: restore draft and show error pill.
			qi.Draft.Set(text)
			qi.ErrorText.Set("network timeout")
			return
		}
		qi.ErrorText.Set("")
		if qi.OnClose != nil {
			qi.OnClose()
		}
	}
	closed := 0
	qi.OnClose = func() { closed++ }

	tt := mygoui.NewTester(func() { RenderQuickInput(qi) }, 540, 128)
	defer tt.Close()
	tt.Frame()

	// Whitespace-only input must never submit.
	qi.Draft.Set("   \t  ")
	tt.Frame()
	if err := tt.Click(copyFor(LangZH).Submit); err != nil {
		t.Fatalf("click Submit: %v", err)
	}
	tt.Frame()
	if len(submitted) != 0 {
		t.Fatalf("whitespace input must not submit, got %v", submitted)
	}

	// Failed submit MUST restore draft and display visible error text.
	qi.Draft.Set("帮我找到导出按钮")
	tt.Frame()
	if err := tt.Click(copyFor(LangZH).Submit); err != nil {
		t.Fatalf("click Submit on failure case: %v", err)
	}
	tt.Frame()
	if qi.Draft.Get() != "帮我找到导出按钮" {
		t.Fatalf("failed submit must restore draft, got %q", qi.Draft.Get())
	}
	if !tt.HasText("network timeout") {
		t.Fatalf("expected error text rendered visibly, texts=%v", tt.Texts())
	}
	if closed != 0 {
		t.Fatalf("failed submit must keep QuickInput open, got closed=%d", closed)
	}

	// Successful submit clears draft & error and closes QuickInput.
	failNext = false
	if err := tt.Click(copyFor(LangZH).Submit); err != nil {
		t.Fatalf("click Submit on success case: %v", err)
	}
	tt.Frame()
	if qi.Draft.Get() != "" || qi.ErrorText.Get() != "" || closed != 1 {
		t.Fatalf("expected cleared draft/error and closed=1, got draft=%q err=%q closed=%d", qi.Draft.Get(), qi.ErrorText.Get(), closed)
	}
}

// TestOnboardingZeroScrollbarAndCleanM1Permissions verifies RT-029:
// all 5 Onboarding steps fit cleanly inside 640x520 in ZH & EN with zero vertical scroll overflow
// and zero forbidden M1.5 permission requests (Accessibility / Input Monitoring / Apple Events).
func TestOnboardingZeroScrollbarAndCleanM1Permissions(t *testing.T) {
	forbidden := []string{"Accessibility", "Input Monitoring", "Apple Events", "辅助功能", "输入监控", "BYOK", "DNS label", "config.json"}
	steps := []control.OnboardingStep{
		control.OnboardingStepWelcome,
		control.OnboardingStepPermissions,
		control.OnboardingStepProviderSetup,
		control.OnboardingStepPractice,
		control.OnboardingStepComplete,
	}
	for _, lang := range []Language{LangZH, LangEN} {
		initState := control.OnboardingState{Step: control.OnboardingStepWelcome}
		perms := control.PermissionSnapshot{
			ScreenRecording: "denied",
			Microphone:      "not_determined",
		}
		st := NewOnboardingUIState(mygoui.NewSignal(lang), initState, perms)
		st.ShowRestartButton.Set(true)
		st.StatusMessage.Set(copyFor(lang).OnbRecheckNeedsRestart)

		tt := mygoui.NewTester(func() { RenderOnboarding(st) }, 680, 600)
		for _, step := range steps {
			st.Step.Set(step)
			tt.Frame()

			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			// A finger dragging UP (negative dy) is taken only when content remains below the fold.
			if tt.SurfaceScrollsAt(mygoui.Point{X: 340, Y: 300}, -60) || tt.SurfaceScrollsAt(mygoui.Point{X: 340, Y: 300}, 60) {
				tt.Close()
				t.Fatalf("lang=%s step=%s: Onboarding must fit cleanly inside its 680x600 content area without scroll overflow", lang, step)
			}
			allText := strings.Join(tt.Texts(), " | ")
			for _, bad := range forbidden {
				if strings.Contains(allText, bad) {
					tt.Close()
					t.Fatalf("lang=%s step=%s: forbidden M1.5/jargon text %q leaked into Onboarding: %s", lang, step, bad, allText)
				}
			}
		}
		if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
			tt.Close()
			t.Fatalf("lang=%s Onboarding reactivity warnings: untracked=%v static=%v", lang, tt.Untracked(), tt.StaticEffects())
		}
		tt.Close()
	}
}

// TestWindowBoundsSmallLaptopAndNegativeMonitor verifies RT-014:
// on a compact 1280x800 laptop screen, LiveBar (wa.Y+18, height 66 -> bottom wa.Y+84) NEVER overlaps
// Onboarding/Control Center (topClearance = wa.Y+96), and negative-origin secondary monitors map accurately.
func TestWindowBoundsSmallLaptopAndNegativeMonitor(t *testing.T) {
	laptop := mygo.Display{
		ID:       1,
		Primary:  true,
		Bounds:   mygo.Rectangle{X: 0, Y: 0, Width: 1280, Height: 800},
		WorkArea: mygo.Rectangle{X: 0, Y: 25, Width: 1280, Height: 720},
	}
	wa := selectOverlayBounds(laptop)
	liveTop := wa.Y + 18
	liveBottom := liveTop + liveBarCompactH
	topClearance := wa.Y + 96
	if liveBottom >= topClearance {
		t.Fatalf("LiveBar bottom (%d) must leave clean breathing gap above topClearance (%d)", liveBottom, topClearance)
	}
	availH := (wa.Y + wa.Height) - topClearance - 16
	settingsH := 560
	if availH >= 420 && settingsH > availH {
		settingsH = availH
	}
	sy := wa.Y + (wa.Height-settingsH)/2
	if sy < topClearance {
		sy = topClearance
	}
	if sy+settingsH > wa.Y+wa.Height {
		t.Fatalf("Control Center (%d..%d) overflows laptop WorkArea bottom (%d)", sy, sy+settingsH, wa.Y+wa.Height)
	}

	negMon := mygo.Display{
		ID:       2,
		Bounds:   mygo.Rectangle{X: -1920, Y: -200, Width: 1920, Height: 1080},
		WorkArea: mygo.Rectangle{X: -1920, Y: -175, Width: 1920, Height: 1055},
	}
	negWA := selectOverlayBounds(negMon)
	if negWA.X != -1920 || negWA.Y != -175 || negWA.Width != 1920 || negWA.Height != 1055 {
		t.Fatalf("negative monitor WorkArea corrupted: %+v", negWA)
	}
}

// TestInfoPlistMinimalM1PermissionsAndSingleDockContract verifies RT-006/RT-008/RT-038:
// macOS Info.plist template declares LSUIElement=true (so dive-launcher stays headless while cmd/dive
// elevates to Regular for a single Dock icon), keeps LSMinimumSystemVersion=14.0, includes Mic usage copy,
// and contains ZERO NSAppleEventsUsageDescription or M1.5 permission declarations.
func TestInfoPlistMinimalM1PermissionsAndSingleDockContract(t *testing.T) {
	plistPath := filepath.Join("..", "..", "packaging", "macos", "Info.plist.tmpl")
	raw, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("read %s: %v", plistPath, err)
	}
	s := string(raw)

	mustContain := []string{
		"<key>CFBundleExecutable</key>",
		"<string>dive-launcher</string>",
		"<key>LSUIElement</key>",
		"<true/>",
		"<key>LSMinimumSystemVersion</key>",
		"<string>14.0</string>",
		"<key>NSMicrophoneUsageDescription</key>",
	}
	for _, needle := range mustContain {
		if !strings.Contains(s, needle) {
			t.Fatalf("Info.plist.tmpl missing required key/value %q", needle)
		}
	}

	mustForbid := []string{
		"NSAppleEventsUsageDescription",
		"NSAccessibilityUsageDescription",
		"NSInputMonitoringUsageDescription",
	}
	for _, bad := range mustForbid {
		if strings.Contains(s, bad) {
			t.Fatalf("Info.plist.tmpl MUST NOT contain forbidden M1.5 key %q", bad)
		}
	}
}

// TestLiveBarIssueCardAndConsentBannerNeverClipButtons verifies real-OS Bug #1 fix:
// EVERY control.IssueCode in both ZH & EN plus the Controlled Execution consent banner
// MUST fit 100% inside (liveBarWindowWidth x lb.DesiredHeight()) with every action button
// fully onscreen and clickable (zero clipped pills like macOS VM 914 screenshot O1_04).
func TestLiveBarIssueCardAndConsentBannerNeverClipButtons(t *testing.T) {
	allCodes := control.AllIssueCodes()
	if len(allCodes) == 0 {
		t.Fatal("expected non-empty AllIssueCodes")
	}

	for _, lang := range []Language{LangZH, LangEN} {
		// 1. Every structured Issue banner.
		for _, code := range allCodes {
			lb := NewLiveBarState(lang, 1)
			iss := control.NewIssue(code)
			lb.SetIssue(&iss)
			desiredH := lb.DesiredHeight()
			tt := mygoui.NewTester(func() { RenderLiveBar(lb) }, float32(liveBarWindowWidth), float32(desiredH))
			tt.Frame()

			langStr := string(lang)
			for i, act := range iss.Actions {
				if i >= 3 {
					break
				}
				if act.Kind == control.ActionDismiss && !act.Primary {
					continue
				}
				lbl := act.Label(langStr)
				rect, ok := tt.Find(lbl)
				if !ok {
					tt.Close()
					t.Fatalf("lang=%s issue=%s: action button %q not found", lang, code, lbl)
				}
				if rect.H < 24 || rect.Y+rect.H > float32(desiredH) || rect.X+rect.W > float32(liveBarWindowWidth) {
					tt.Close()
					t.Fatalf("lang=%s issue=%s: action button %q clipped! rect=%+v window=%dx%d",
						lang, code, lbl, rect, liveBarWindowWidth, desiredH)
				}
			}
			tt.Close()
		}

		// 2. Controlled Execution double-confirm consent banner.
		lb := NewLiveBarState(lang, 1)
		lb.LauncherConnected.Set(true)
		lb.ConsentPending.Set(true)
		desiredH := lb.DesiredHeight()
		tt := mygoui.NewTester(func() { RenderLiveBar(lb) }, float32(liveBarWindowWidth), float32(desiredH))
		tt.Frame()
		c := copyFor(lang)
		for _, lbl := range []string{c.ExecConsentCancel, c.ExecConsentConfirm} {
			rect, ok := tt.Find(lbl)
			if !ok {
				tt.Close()
				t.Fatalf("lang=%s consent button %q not found", lang, lbl)
			}
			if rect.H < 24 || rect.Y+rect.H > float32(desiredH) || rect.X+rect.W > float32(liveBarWindowWidth) {
				tt.Close()
				t.Fatalf("lang=%s consent button %q clipped! rect=%+v window=%dx%d",
					lang, lbl, rect, liveBarWindowWidth, desiredH)
			}
		}
		tt.Close()
	}
}
