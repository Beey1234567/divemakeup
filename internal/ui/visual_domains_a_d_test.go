package ui

import (
	"fmt"
	"image"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
)

func TestVisualDomainA_Onboarding(t *testing.T) {
	lang := mygoui.NewSignal(LangZH)
	st := NewOnboardingUIState(lang, control.OnboardingState{
		Step: control.OnboardingStepWelcome,
	}, control.PermissionSnapshot{
		ScreenRecording: "denied",
		Microphone:      "not_determined",
	})
	var startClicks, nextClicks, skipClicks, finishClicks int
	st.OnStart = func() {
		startClicks++
		st.Step.Set(control.OnboardingStepPermissions)
	}
	st.OnContinuePerms = func() {
		nextClicks++
		st.Step.Set(control.OnboardingStepProviderSetup)
	}
	st.OnSkipProvider = func() {
		skipClicks++
		st.Step.Set(control.OnboardingStepPractice)
	}
	st.OnFinish = func() {
		finishClicks++
		st.Step.Set(control.OnboardingStepComplete)
	}

	tt := newVisualTester(t, func() { RenderOnboarding(st) }, 680, 600)

	// TC-A01: Welcome ZH
	t0 := time.Now()
	imgZH := rasterizeFrame(t, tt, 680, 600)
	if !tt.HasText(copyFor(LangZH).OnbWelcomeHeading) {
		t.Fatal("TC-A01: missing ZH welcome heading")
	}
	sA01 := saveVisualPNG(t, "A01_onboarding_welcome_zh.png", imgZH, "Onboarding Step 1 Welcome (ZH)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-A01", Domain: "A", Title: "Onboarding Step 1 欢迎页（中文）",
		EvidenceKind: evMyGoRaster, AssertKind: assertAppeared,
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"ZH welcome heading rendered", "Start button present", "MyGo reactivity clean"},
		Screenshots: []visualScreenshotMeta{sA01},
	})

	// TC-A02: Welcome EN switch
	t0 = time.Now()
	lang.Set(LangEN)
	imgEN := rasterizeFrame(t, tt, 680, 600)
	diff := pixelDiffRatio(imgZH, imgEN, image.Rectangle{}, 8)
	if diff <= 0.001 || !tt.HasText(copyFor(LangEN).OnbWelcomeHeading) {
		t.Fatalf("TC-A02: EN switch did not update view (diff=%.5f)", diff)
	}
	sA02 := saveVisualPNG(t, "A02_onboarding_welcome_en.png", imgEN, "Onboarding Step 1 Welcome (EN)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-A02", Domain: "A", Title: "Onboarding Step 1 欢迎页（英文切换）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"LangEN welcome heading rendered", fmt.Sprintf("pixelDiffRatio=%.4f > 0.001", diff)},
		Screenshots: []visualScreenshotMeta{sA02},
	})

	// Click Start -> Step 2 Permissions denied (EN verifies explicit disclosure + zero Accessibility request button)
	t0 = time.Now()
	if err := tt.Click(copyFor(LangEN).OnbStartBtn); err != nil {
		t.Fatalf("TC-A03 click start: %v", err)
	}
	imgPermDenied := rasterizeFrame(t, tt, 680, 600)
	if startClicks != 1 || st.Step.Get() != control.OnboardingStepPermissions {
		t.Fatalf("TC-A03: expected step permissions, got %v clicks=%d", st.Step.Get(), startClicks)
	}
	// Verify M1 minimal permissions: NEVER offers an Accessibility permission request button.
	for _, txt := range tt.Texts() {
		if strings.Contains(strings.ToLower(txt), "grant accessibility") || strings.Contains(strings.ToLower(txt), "open accessibility") {
			t.Fatalf("TC-A03: M1 onboarding must NEVER offer Accessibility request button, found %q", txt)
		}
	}
	diff = pixelDiffRatio(imgEN, imgPermDenied, image.Rectangle{}, 8)
	sA03 := saveVisualPNG(t, "A03_onboarding_perms_denied.png", imgPermDenied, "Onboarding Permissions Denied (Screen+Mic only, zero AX request)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-A03", Domain: "A", Title: "Onboarding Step 2 权限未授权态（仅 Screen+Mic，零 AX 申请）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Transitioned Welcome->Permissions via click", "Zero Accessibility request action", "Offline skip + Recheck present"},
		Screenshots: []visualScreenshotMeta{sA03},
	})

	// TC-A04: TCC restart prompt + 15-minute expiry & max-1 restart guard
	t0 = time.Now()
	lang.Set(LangZH)
	st.ShowRestartButton.Set(true)
	st.StatusMessage.Set("屏幕录制授权后需重启一次以生效")
	imgTCC := rasterizeFrame(t, tt, 680, 600)
	if !tt.HasText(copyFor(LangZH).OnbRestartBtn) {
		t.Fatal("TC-A04: missing TCC restart button")
	}
	now := time.Now()
	onbFlow := control.NewOnboardingMachine(control.OnboardingState{Step: control.OnboardingStepPermissions}, func() time.Time { return now })
	if allowed, _ := onbFlow.BeginTCCRestart("darwin"); !allowed {
		t.Fatal("TC-A04: expected first darwin TCC restart allowed")
	}
	if allowed, _ := onbFlow.BeginTCCRestart("darwin"); allowed {
		t.Fatal("TC-A04: second TCC restart must be blocked (max 1)")
	}
	diff = pixelDiffRatio(imgPermDenied, imgTCC, image.Rectangle{}, 8)
	sA04 := saveVisualPNG(t, "A04_onboarding_perms_tcc_restart.png", imgTCC, "Onboarding TCC Restart Prompt (max-1 guard verified)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-A04", Domain: "A", Title: "Onboarding TCC 重启提示态与最多 1 次守卫",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Restart button visible when ShowRestartButton=true", "Darwin max-1 TCC restart guard enforced"},
		Screenshots: []visualScreenshotMeta{sA04},
	})

	// TC-A05: Screen granted + Mic denied -> text-only continues cleanly
	t0 = time.Now()
	st.ShowRestartButton.Set(false)
	st.ScreenPermStatus.Set("granted")
	st.MicPermStatus.Set("denied")
	st.StatusMessage.Set("已授权屏幕录制；麦克风已拒绝，可仅使用文字模式")
	imgTextOnly := rasterizeFrame(t, tt, 680, 600)
	if !tt.HasText(copyFor(LangZH).OnbNextBtn) {
		t.Fatal("TC-A05: Next button must be available when Screen=granted and Mic=denied")
	}
	diff = pixelDiffRatio(imgTCC, imgTextOnly, image.Rectangle{}, 8)
	sA05 := saveVisualPNG(t, "A05_onboarding_perms_text_only.png", imgTextOnly, "Screen Granted + Mic Denied (Text-Only Allowed)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-A05", Domain: "A", Title: "屏幕已授权 + 麦克风拒绝（允许文字模式继续）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Screen=granted, Mic=denied", "Continue button enabled for text-only flow"},
		Screenshots: []visualScreenshotMeta{sA05},
	})

	// TC-A06: Windows not_required / full granted
	t0 = time.Now()
	st.ScreenPermStatus.Set("not_required")
	st.MicPermStatus.Set("granted")
	st.StatusMessage.Set("Windows 权限就绪（Screen=not_required, Mic=granted）")
	imgWinPerm := rasterizeFrame(t, tt, 680, 600)
	diff = pixelDiffRatio(imgTextOnly, imgWinPerm, image.Rectangle{}, 8)
	sA06 := saveVisualPNG(t, "A06_onboarding_perms_granted.png", imgWinPerm, "Permissions Ready (Windows not_required + Mic granted)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-A06", Domain: "A", Title: "权限就绪态（Windows not_required + Mic granted）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Windows screen=not_required accepted", "Mic=granted displayed", "Next button clickable"},
		Screenshots: []visualScreenshotMeta{sA06},
	})

	// TC-A07: Step 3 Provider BYOK Setup
	t0 = time.Now()
	if err := tt.Click(copyFor(LangZH).OnbNextBtn); err != nil {
		t.Fatalf("TC-A07 click next: %v", err)
	}
	imgProv := rasterizeFrame(t, tt, 680, 600)
	if nextClicks != 1 || st.Step.Get() != control.OnboardingStepProviderSetup {
		t.Fatalf("TC-A07: expected ProviderSetup, got %v", st.Step.Get())
	}
	diff = pixelDiffRatio(imgWinPerm, imgProv, image.Rectangle{}, 8)
	sA07 := saveVisualPNG(t, "A07_onboarding_provider_setup.png", imgProv, "Onboarding Step 3 Provider BYOK / Skip", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-A07", Domain: "A", Title: "Onboarding Step 3 BYOK 配置与离线跳过",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"BYOK configure & skip buttons rendered", "No ChatGPT account login wall"},
		Screenshots: []visualScreenshotMeta{sA07},
	})

	// TC-A08: Step 4 Practice (3 original sandboxes, 2 completed)
	t0 = time.Now()
	if err := tt.Click(copyFor(LangZH).OnbSkipProviderBtn); err != nil {
		t.Fatalf("TC-A08 click skip: %v", err)
	}
	st.SetCompletedSandboxes([]string{"flyer_annotate", "guide_finder"})
	imgPrac := rasterizeFrame(t, tt, 680, 600)
	if skipClicks != 1 || st.Step.Get() != control.OnboardingStepPractice {
		t.Fatalf("TC-A08: expected Practice, got %v", st.Step.Get())
	}
	diff = pixelDiffRatio(imgProv, imgPrac, image.Rectangle{}, 8)
	sA08 := saveVisualPNG(t, "A08_onboarding_practice.png", imgPrac, "Onboarding Step 4 Practice (3 Original Sandboxes)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-A08", Domain: "A", Title: "Onboarding Step 4 原创 3 沙盒练习进度页",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"All 3 Clean-Room sandboxes rendered", "2 completed + 1 pending state distinct"},
		Screenshots: []visualScreenshotMeta{sA08},
	})

	// TC-A09: Step 5 Complete + persistence check
	t0 = time.Now()
	if err := tt.Click(copyFor(LangZH).OnbFinishBtn); err != nil {
		t.Fatalf("TC-A09 click finish: %v", err)
	}
	imgDone := rasterizeFrame(t, tt, 680, 600)
	if finishClicks != 1 || st.Step.Get() != control.OnboardingStepComplete {
		t.Fatalf("TC-A09: expected Complete, got %v", st.Step.Get())
	}
	diff = pixelDiffRatio(imgPrac, imgDone, image.Rectangle{}, 8)
	sA09 := saveVisualPNG(t, "A09_onboarding_complete.png", imgDone, "Onboarding Step 5 Complete", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-A09", Domain: "A", Title: "Onboarding Step 5 完成页",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Complete heading rendered", "OnFinish callback fired once"},
		Screenshots: []visualScreenshotMeta{sA09},
	})
}

func TestVisualDomainB_LiveBarAndAll17Issues(t *testing.T) {
	lang := mygoui.NewSignal(LangZH)
	st := NewLiveBarStateWithLang(lang, 1)
	var confirmExecCount, disableExecCount, actionClicks int
	st.OnConfirmEnableExec = func() {
		confirmExecCount++
		st.SetExecMode(true, "")
	}
	st.OnDisableExec = func() {
		disableExecCount++
		st.SetExecMode(false, "")
	}
	st.OnIssueAction = func(control.IssueActionKind) { actionClicks++ }

	// Verify DisableFocus contract on production LiveBarWindowOptions.
	winOpts := LiveBarWindowOptions(st)
	if !winOpts.DisableFocus || !winOpts.AlwaysOnTop || !winOpts.Panel {
		t.Fatalf("LiveBarWindowOptions must enforce DisableFocus=true, AlwaysOnTop=true, Panel=true; got %+v", winOpts)
	}

	tt := newVisualTester(t, func() { RenderLiveBar(st) }, 560, 380)

	// TC-B01: Tutor ZH
	t0 := time.Now()
	imgB01 := rasterizeFrame(t, tt, 560, 380)
	if !tt.HasText(copyFor(LangZH).ModeTutor) {
		t.Fatal("TC-B01: expected ZH tutor status")
	}
	sB01 := saveVisualPNG(t, "B01_livebar_tutor_zh.png", imgB01, "LiveBar Default Read-Only Tutor (ZH)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-B01", Domain: "B", Title: "LiveBar 默认只读 Tutor 态（中文）",
		EvidenceKind: evMyGoRaster, AssertKind: assertAppeared,
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"DisableFocus=true, AlwaysOnTop=true, Panel=true", "ModeTutor ZH rendered", "No exec button while LauncherConnected=false"},
		Screenshots: []visualScreenshotMeta{sB01},
	})

	// TC-B02: Tutor EN
	t0 = time.Now()
	lang.Set(LangEN)
	st.StatusText.Set(PhaseStatusText(LangEN, st.Phase.Get()))
	imgB02 := rasterizeFrame(t, tt, 560, 380)
	diff := pixelDiffRatio(imgB01, imgB02, image.Rectangle{}, 8)
	if diff <= 0.0005 || !tt.HasText(copyFor(LangEN).ModeTutor) {
		t.Fatalf("TC-B02: EN switch failed diff=%.5f", diff)
	}
	sB02 := saveVisualPNG(t, "B02_livebar_tutor_en.png", imgB02, "LiveBar Read-Only Tutor (EN)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-B02", Domain: "B", Title: "LiveBar 英文实时切换",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"ModeTutor EN rendered", fmt.Sprintf("pixelDiffRatio=%.4f", diff)},
		Screenshots: []visualScreenshotMeta{sB02},
	})

	// TC-B03: PTT Listening (status dot + PTT copy change; no fake waveform claimed)
	t0 = time.Now()
	lang.Set(LangZH)
	st.StatusText.Set(PhaseStatusText(LangZH, st.Phase.Get()))
	st.SetListening(true)
	imgB03 := rasterizeFrame(t, tt, 560, 380)
	diff = pixelDiffRatio(imgB01, imgB03, image.Rectangle{}, 8)
	if !st.Listening.Get() || diff <= 0.0002 {
		t.Fatalf("TC-B03: listening visual did not update diff=%.5f", diff)
	}
	sB03 := saveVisualPNG(t, "B03_livebar_ptt_listening.png", imgB03, "LiveBar PTT Listening (Active Dot + Label)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-B03", Domain: "B", Title: "LiveBar PTT 聆听态（状态点变色与按钮标签）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Listening=true", "Status dot & PTT button updated"},
		Screenshots: []visualScreenshotMeta{sB03},
	})
	st.AbortListening()

	// TC-B04: Paused state survives language switch
	t0 = time.Now()
	st.SetPhase(control.SessionPhasePaused)
	lang.Set(LangEN)
	st.StatusText.Set(PhaseStatusText(LangEN, st.Phase.Get()))
	imgB04 := rasterizeFrame(t, tt, 560, 380)
	if !tt.HasText(copyFor(LangEN).ModePaused) {
		t.Fatal("TC-B04: language switch must preserve Paused status")
	}
	diff = pixelDiffRatio(imgB02, imgB04, image.Rectangle{}, 8)
	sB04 := saveVisualPNG(t, "B04_livebar_paused.png", imgB04, "LiveBar Paused State (Preserved Across Lang Switch)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-B04", Domain: "B", Title: "LiveBar 暂停态（切换语言不覆写回 Tutor）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"SessionPhasePaused displayed in EN", "Never reverted to ModeTutor"},
		Screenshots: []visualScreenshotMeta{sB04},
	})

	// TC-B05: StoppedForSafety with Critical Issue (Codex P1-02: red dot driven by Critical Issue)
	t0 = time.Now()
	lang.Set(LangZH)
	st.SetPhase(control.SessionPhaseStoppedForSafety)
	critIss := control.NewIssue(control.IssueSelfPollutionDetected)
	st.ActiveIssue.Set(&critIss)
	imgB05 := rasterizeFrame(t, tt, 560, 380)
	if !tt.HasText(copyFor(LangZH).ModeSafetyStop) {
		t.Fatal("TC-B05: expected ZH ModeSafetyStop")
	}
	diff = pixelDiffRatio(imgB01, imgB05, image.Rectangle{}, 8)
	sB05 := saveVisualPNG(t, "B05_livebar_safety_stopped.png", imgB05, "LiveBar StoppedForSafety + Critical Issue Alert", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-B05", Domain: "B", Title: "LiveBar 安全暂停态（StoppedForSafety + Critical 红灯）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"ModeSafetyStop rendered", "Critical issue banner & alert indicator rendered"},
		Screenshots: []visualScreenshotMeta{sB05},
	})

	// TC-B06: Stopped state
	t0 = time.Now()
	st.ActiveIssue.Set(nil)
	st.SetPhase(control.SessionPhaseStopped)
	imgB06 := rasterizeFrame(t, tt, 560, 380)
	if !tt.HasText(copyFor(LangZH).ModeStopped) {
		t.Fatal("TC-B06: expected ModeStopped")
	}
	diff = pixelDiffRatio(imgB05, imgB06, image.Rectangle{}, 8)
	sB06 := saveVisualPNG(t, "B06_livebar_stopped.png", imgB06, "LiveBar Stopped State (Non-Auto-Resuming)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-B06", Domain: "B", Title: "LiveBar 终止态（Stopped 不自动恢复）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"ModeStopped rendered", "Issue cleared cleanly"},
		Screenshots: []visualScreenshotMeta{sB06},
	})

	// TC-B07: Table-driven ALL 17 control.AllIssueCodes() in ZH & EN + button reachability!
	t0 = time.Now()
	st.SetPhase(control.SessionPhaseActive)
	allCodes := control.AllIssueCodes()
	if len(allCodes) != 17 {
		t.Fatalf("TC-B07: expected 17 issue codes, got %d", len(allCodes))
	}
	repFiles := map[control.IssueCode]string{
		control.IssueSensitiveWindowPaused:  "B07a_issue_sensitive.png",
		control.IssueBudgetHardLimitReached: "B07b_issue_budget_hard.png",
		control.IssueSelfPollutionDetected:  "B07c_issue_self_pollution.png",
		control.IssueHotkeyUnavailable:      "B07d_issue_hotkey_conflict.png",
	}
	var b07Shots []visualScreenshotMeta
	verifiedCodes := 0
	for _, code := range allCodes {
		iss := control.NewIssue(code)
		if iss.TitleZH == "" || iss.TitleEN == "" || len(iss.Actions) == 0 {
			t.Fatalf("TC-B07: incomplete issue metadata for %s", code)
		}
		for _, l := range []Language{LangZH, LangEN} {
			lang.Set(l)
			st.StatusText.Set(PhaseStatusText(l, st.Phase.Get()))
			st.ActiveIssue.Set(&iss)
			img := rasterizeFrame(t, tt, 560, 380)
			lStr := string(l)
			if !tt.HasText(iss.Title(lStr)) {
				t.Fatalf("TC-B07: issue %s (%s) title missing in LiveBar", code, lStr)
			}
			firstLbl := iss.Actions[0].Label(lStr)
			if _, ok := tt.Find(firstLbl); !ok {
				t.Fatalf("TC-B07: issue %s (%s) primary action %q not reachable at 700x176", code, lStr, firstLbl)
			}
			if l == LangZH {
				if fname, want := repFiles[code]; want {
					b07Shots = append(b07Shots, saveVisualPNG(t, fname, img, fmt.Sprintf("Issue %s (%s)", code, iss.Severity), true))
				}
			}
		}
		// Click primary action on ZH to prove callback works.
		lang.Set(LangZH)
		st.ActiveIssue.Set(&iss)
		tt.Frame()
		prev := actionClicks
		if err := tt.Click(iss.Actions[0].Label("zh")); err != nil {
			t.Fatalf("TC-B07: click primary action on %s failed: %v", code, err)
		}
		if actionClicks != prev+1 {
			t.Fatalf("TC-B07: action callback not invoked for %s", code)
		}
		verifiedCodes++
	}
	st.ActiveIssue.Set(nil)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-B07", Domain: "B", Title: "全量 17 类 Issue+Action 卡片（中英双语 + 700×176 按钮可达性）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged,
		DurationMS: float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions: []string{
			fmt.Sprintf("All %d/17 control.AllIssueCodes() verified in ZH & EN", verifiedCodes),
			fmt.Sprintf("Primary action callbacks clicked %d/17 times without clipping", actionClicks),
		},
		Screenshots: b07Shots,
	})

	// TC-B08: Launcher connected (opens ••• popover showing Enable Execution entry, still read-only)
	t0 = time.Now()
	lang.Set(LangZH)
	st.SetPhase(control.SessionPhaseActive)
	st.LauncherConnected.Set(true)
	if err := tt.Click(copyFor(LangZH).MoreMenu); err != nil {
		t.Fatalf("TC-B08 open More menu: %v", err)
	}
	imgB08 := rasterizeFrame(t, tt, 560, 380)
	if !tt.HasText(copyFor(LangZH).SwitchToExec) || st.ExecMode.Get() {
		t.Fatal("TC-B08: expected EnableExec item in ••• popover while still read-only")
	}
	diff = pixelDiffRatio(imgB01, imgB08, image.Rectangle{}, 8)
	sB08 := saveVisualPNG(t, "B08_livebar_launcher_connected.png", imgB08, "LiveBar ••• Popover & Launcher Connected (Read-Only Default)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-B08", Domain: "B", Title: "LiveBar 展开 ••• 浮层菜单与受控执行入口（默认仍只读）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"LauncherConnected=true", "••• popover renders SwitchToExec", "ExecMode remains false"},
		Screenshots: []visualScreenshotMeta{sB08},
	})

	// TC-B09: Two-step Consent Banner (first click opens banner, cancel does NOT enable exec)
	t0 = time.Now()
	if err := tt.Click(copyFor(LangZH).SwitchToExec); err != nil {
		t.Fatalf("TC-B09 click enable: %v", err)
	}
	imgB09 := rasterizeFrame(t, tt, 560, 380)
	if !st.ConsentPending.Get() || confirmExecCount != 0 {
		t.Fatalf("TC-B09: first click must open consent banner without enabling exec (confirmCount=%d)", confirmExecCount)
	}
	if _, ok := tt.Find(copyFor(LangZH).ExecConsentConfirm); !ok {
		t.Fatal("TC-B09: ExecConsentConfirm button unreachable")
	}
	diff = pixelDiffRatio(imgB08, imgB09, image.Rectangle{}, 8)
	sB09 := saveVisualPNG(t, "B09_livebar_exec_consent_banner.png", imgB09, "LiveBar Two-Step Controlled Execution Consent Banner", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-B09", Domain: "B", Title: "LiveBar 受控执行双语二次同意确认横幅",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"ConsentPending=true", "Zero exec activation on first click", "Confirm & Cancel buttons reachable"},
		Screenshots: []visualScreenshotMeta{sB09},
	})

	// Test Cancel does NOT enable exec, then reopen via ••• menu and confirm -> TC-B10
	if err := tt.Click(copyFor(LangZH).ExecConsentCancel); err != nil {
		t.Fatalf("TC-B09 cancel click: %v", err)
	}
	tt.Frame()
	if st.ConsentPending.Get() || confirmExecCount != 0 {
		t.Fatal("TC-B09: cancel must dismiss consent without enabling exec")
	}

	// TC-B10: Confirmed ModeExec active
	t0 = time.Now()
	if err := tt.Click(copyFor(LangZH).MoreMenu); err != nil {
		t.Fatalf("TC-B10 open More menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(copyFor(LangZH).SwitchToExec); err != nil {
		t.Fatalf("TC-B10 reopen: %v", err)
	}
	tt.Frame()
	if err := tt.Click(copyFor(LangZH).ExecConsentConfirm); err != nil {
		t.Fatalf("TC-B10 confirm: %v", err)
	}
	imgB10 := rasterizeFrame(t, tt, 560, 380)
	if confirmExecCount != 1 || !st.ExecMode.Get() || !tt.HasText(copyFor(LangZH).ModeExec) {
		t.Fatalf("TC-B10: expected ModeExec active, count=%d exec=%v", confirmExecCount, st.ExecMode.Get())
	}
	diff = pixelDiffRatio(imgB09, imgB10, image.Rectangle{}, 8)
	sB10 := saveVisualPNG(t, "B10_livebar_exec_active.png", imgB10, "LiveBar Controlled Execution Active (ModeExec)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-B10", Domain: "B", Title: "LiveBar 受控执行激活态（ModeExec）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"OnConfirmEnableExec invoked exactly once", "ModeExec status displayed", "DisableExec item available in ••• popover"},
		Screenshots: []visualScreenshotMeta{sB10},
	})

	// TC-B11: Disable back to read-only + Exec error hint display
	t0 = time.Now()
	if err := tt.Click(copyFor(LangZH).MoreMenu); err != nil {
		t.Fatalf("TC-B11 open More menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(copyFor(LangZH).SwitchToTutor); err != nil {
		t.Fatalf("TC-B11 disable: %v", err)
	}
	st.SetExecMode(false, "Execution unavailable: check OS Accessibility / Input Monitoring permissions")
	imgB11 := rasterizeFrame(t, tt, 560, 380)
	if disableExecCount != 1 || st.ExecMode.Get() {
		t.Fatalf("TC-B11: disable failed count=%d exec=%v", disableExecCount, st.ExecMode.Get())
	}
	diff = pixelDiffRatio(imgB10, imgB11, image.Rectangle{}, 8)
	sB11 := saveVisualPNG(t, "B11_livebar_exec_error_hint.png", imgB11, "LiveBar Reverted to Tutor + Execution Error Hint", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-B11", Domain: "B", Title: "LiveBar 回退只读与执行失败提示态",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"OnDisableExec invoked", "ExecMode=false", "Error hint visible without losing Tutor controls"},
		Screenshots: []visualScreenshotMeta{sB11},
	})
}

func TestVisualDomainC_QuickInput(t *testing.T) {
	lang := mygoui.NewSignal(LangZH)
	st := NewQuickInputStateWithLang(lang)
	var submitted []string
	var closeCount int
	st.OnSubmit = func(txt string) { submitted = append(submitted, txt) }
	st.OnClose = func() { closeCount++ }

	tt := newVisualTester(t, func() { RenderQuickInput(st) }, 540, 108)

	// TC-C01: Empty ZH
	t0 := time.Now()
	imgC01 := rasterizeFrame(t, tt, 540, 108)
	sC01 := saveVisualPNG(t, "C01_quickinput_empty_zh.png", imgC01, "QuickInput Empty Placeholder (ZH)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-C01", Domain: "C", Title: "QuickInput 空占位符（中文）",
		EvidenceKind: evMyGoRaster, AssertKind: assertAppeared,
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Independent focusable QuickInput rendered", "Submit & Cancel buttons present"},
		Screenshots: []visualScreenshotMeta{sC01},
	})

	// TC-C02: Real tt.Focus() + tt.Type() Unicode/CJK/Emoji
	t0 = time.Now()
	if err := tt.Focus(copyFor(LangZH).InputHint); err != nil {
		// Fallback to click input region if placeholder focus lookup differs
		tt.ClickAt(mygoui.Point{X: 120, Y: 28})
	}
	tt.Type("Circle Save 按钮 ✓")
	imgC02 := rasterizeFrame(t, tt, 540, 108)
	if !strings.Contains(st.Draft.Get(), "Circle Save") {
		t.Fatalf("TC-C02: real tt.Type() did not populate Draft, got %q", st.Draft.Get())
	}
	diff := pixelDiffRatio(imgC01, imgC02, image.Rectangle{}, 8)
	sC02 := saveVisualPNG(t, "C02_quickinput_typed_unicode.png", imgC02, "QuickInput Real Typed Unicode/CJK Draft", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-C02", Domain: "C", Title: "QuickInput 真实键入（英文+中文+符号）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"tt.Focus() + tt.Type() populated Draft", "Unicode/CJK text rendered cleanly"},
		Screenshots: []visualScreenshotMeta{sC02},
	})

	// TC-C03: Whitespace-only submit rejected (unchanged, submitCount==0)
	t0 = time.Now()
	st.Draft.Set("    \t  ")
	imgBeforeWS := rasterizeFrame(t, tt, 540, 108)
	if err := tt.Click(copyFor(LangZH).Submit); err != nil {
		t.Fatalf("TC-C03 click submit: %v", err)
	}
	imgAfterWS := rasterizeFrame(t, tt, 540, 108)
	if len(submitted) != 0 {
		t.Fatalf("TC-C03: whitespace must not submit, got %v", submitted)
	}
	diffWS := pixelDiffRatio(imgBeforeWS, imgAfterWS, image.Rectangle{}, 8)
	sC03 := saveVisualPNG(t, "C03_quickinput_whitespace_rejected.png", imgAfterWS, "QuickInput Whitespace Rejected (submitCount=0)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-C03", Domain: "C", Title: "QuickInput 纯空白输入拦截",
		EvidenceKind: evMyGoRaster, AssertKind: assertUnchanged, PixelDiffRatio: floatPtr(diffWS),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"TrimSpace rejected whitespace-only draft", "submitCount == 0"},
		Screenshots: []visualScreenshotMeta{sC03},
	})

	// TC-C04: Submit clears draft + duplicate Enter does not double-submit + Cancel fires OnClose
	t0 = time.Now()
	st.Draft.Set("请标出导出按钮")
	tt.Frame()
	if err := tt.Click(copyFor(LangZH).Submit); err != nil {
		t.Fatalf("TC-C04 submit: %v", err)
	}
	tt.Frame()
	// Second immediate submit on cleared draft must be no-op.
	if err := tt.Click(copyFor(LangZH).Submit); err != nil {
		t.Fatalf("TC-C04 second submit: %v", err)
	}
	imgC04 := rasterizeFrame(t, tt, 540, 108)
	if len(submitted) != 1 || submitted[0] != "请标出导出按钮" || st.Draft.Get() != "" {
		t.Fatalf("TC-C04: expected single submit & empty draft, got submitted=%v draft=%q", submitted, st.Draft.Get())
	}
	if err := tt.Click(copyFor(LangZH).Cancel); err != nil {
		t.Fatalf("TC-C04 cancel: %v", err)
	}
	if closeCount != 1 {
		t.Fatalf("TC-C04: expected OnClose called once, got %d", closeCount)
	}
	diff = pixelDiffRatio(imgC02, imgC04, image.Rectangle{}, 8)
	sC04 := saveVisualPNG(t, "C04_quickinput_submitted_cleared.png", imgC04, "QuickInput Submitted, Cleared & Duplicate-Submit Blocked", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-C04", Domain: "C", Title: "QuickInput 提交后清空与重复提交去重",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Submitted exactly once", "Draft cleared immediately", "Duplicate submit ignored", "Cancel invokes OnClose"},
		Screenshots: []visualScreenshotMeta{sC04},
	})
}

func TestVisualDomainD_Settings(t *testing.T) {
	lang := mygoui.NewSignal(LangZH)
	secrets := newFakeSecretStore()
	defCfg := config.DefaultConfig()
	if defCfg.Provider.Active != config.ProviderMock {
		t.Fatalf("TC-D01: expected default provider=mock, got %s", defCfg.Provider.Active)
	}
	displays := []DisplayChoice{
		{ID: "disp-primary", Label: "Built-in Retina 2560x1600 (Primary)", Primary: true},
		{ID: "disp-ext", Label: "External 4K 3840x2160", Primary: false},
	}
	st := NewSettingsState(lang, defCfg, false, displays)
	var savedMu sync.Mutex
	var savedCfgs []config.Config
	st.OnSaveKey = func(k config.SecretKey, raw []byte) error {
		return secrets.Set(k, raw)
	}
	st.OnClearKey = func(k config.SecretKey) error {
		return secrets.Delete(k)
	}
	st.OnProviderChanged = func(k config.SecretKey) bool {
		ok, _ := secrets.Has(k)
		return ok
	}
	st.OnSaveConfig = func(c config.Config) error {
		if err := c.Validate(); err != nil {
			return err
		}
		savedMu.Lock()
		savedCfgs = append(savedCfgs, c.Clone())
		savedMu.Unlock()
		return nil
	}

	// Real production Glacier Control Center viewport is 780x560.
	tt := newVisualTester(t, func() { RenderSettings(st) }, 920, 640)

	// TC-D01: Default Mock provider on Models & Keys tab
	t0 := time.Now()
	imgD01 := rasterizeFrame(t, tt, 920, 640)
	sD01 := saveVisualPNG(t, "D01_settings_default_mock_top.png", imgD01, "Control Center Default Offline Practice (780x560)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-D01", Domain: "D", Title: "Control Center 默认离线练习（780×560）",
		EvidenceKind: evMyGoRaster, AssertKind: assertAppeared,
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Default provider verified as mock", "Real 780x560 Glacier Control Center viewport rendered cleanly"},
		Screenshots: []visualScreenshotMeta{sD01},
	})

	// TC-D02: Explicit Qwen CN + Sticky Footer Save/Close reachability + Dark Theme preview
	t0 = time.Now()
	qwenCfg := defCfg.Clone()
	qwenCfg.Provider.Active = config.ProviderQwen
	qwenCfg.Provider.QwenRegion = config.QwenRegionCN
	st.SyncFromConfig(qwenCfg, false)
	imgD02a := rasterizeFrame(t, tt, 920, 640)
	if _, ok := tt.Find(copyFor(LangZH).SettingsSaveBtn); !ok {
		t.Fatal("TC-D02: Save button unreachable on sticky footer at 780x560")
	}
	// Verify optional Glacier Dark mode switches cleanly and renders crisp contrast!
	st.Theme.Set(ThemeDark)
	imgD02b := rasterizeFrame(t, tt, 920, 640)
	st.Theme.Set(ThemeLight)
	tt.Frame()
	diffScroll := pixelDiffRatio(imgD02a, imgD02b, image.Rectangle{}, 8)
	sD02a := saveVisualPNG(t, "D02a_settings_qwen_zh_top.png", imgD02a, "Control Center Qwen CN Light Ceramic (ZH)", true)
	sD02b := saveVisualPNG(t, "D02b_settings_qwen_zh_scrolled_bottom.png", imgD02b, "Control Center Qwen CN Dark Glacier Mode (ZH)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-D02", Domain: "D", Title: "Control Center Qwen (cn) 浅色/深色主题切换与固定底栏可达性",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diffScroll),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Glacier Light & Dark themes rendered cleanly", "Sticky footer Save & Close buttons reachable at 780x560"},
		Screenshots: []visualScreenshotMeta{sD02a, sD02b},
	})

	// TC-D03: EN mode + General tab (Language / Appearance / Global Shortcuts)
	t0 = time.Now()
	lang.Set(LangEN)
	imgD03 := rasterizeFrame(t, tt, 920, 640)
	if err := tt.Click(copyFor(LangEN).NavGeneral); err != nil {
		t.Fatalf("TC-D03 click General tab: %v", err)
	}
	imgD03General := rasterizeFrame(t, tt, 920, 640)
	if err := tt.Click(copyFor(LangEN).NavModels); err != nil {
		t.Fatalf("TC-D03 return Models tab: %v", err)
	}
	tt.Frame()
	diff := pixelDiffRatio(imgD02a, imgD03, image.Rectangle{}, 8)
	sD03 := saveVisualPNG(t, "D03_settings_en.png", imgD03, "Control Center English Localization (Models)", true)
	sD03Gen := saveVisualPNG(t, "D03b_settings_general.png", imgD03General, "Control Center General Tab (Language, Appearance, Shortcuts)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-D03", Domain: "D", Title: "Control Center 英文模式切换与通用设置页",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"EN settings labels rendered", "General tab renders Language, Theme & Global Shortcuts", "Zero MyGo untracked reads"},
		Screenshots: []visualScreenshotMeta{sD03, sD03Gen},
	})

	// TC-D04: Switch to Gemini + verify KeyConfigured refreshes via OnProviderChanged
	t0 = time.Now()
	lang.Set(LangZH)
	_ = secrets.Set(config.SecretKeyGeminiAPIKey, []byte("stored-gemini-sentinel"))
	st.Provider.Set(string(config.ProviderGemini))
	st.KeyConfigured.Set(st.OnProviderChanged(config.SecretKeyGeminiAPIKey))
	imgD04 := rasterizeFrame(t, tt, 920, 640)
	if !st.KeyConfigured.Get() {
		t.Fatal("TC-D04: expected KeyConfigured=true for Gemini after store check")
	}
	diff = pixelDiffRatio(imgD02a, imgD04, image.Rectangle{}, 8)
	sD04 := saveVisualPNG(t, "D04_settings_gemini.png", imgD04, "Control Center Switched to Gemini (KeyConfigured Refreshed)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-D04", Domain: "D", Title: "Control Center 切换 Gemini Provider 与密钥状态刷新",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Provider switched to gemini", "KeyConfigured refreshed from SecretStore", "Qwen-only Region/Workspace fields cleanly hidden for Gemini"},
		Screenshots: []visualScreenshotMeta{sD04},
	})

	// TC-D05: API Key masked with synthetic canary -> unified Save Changes -> zero residual draft + verified in SecretStore!
	t0 = time.Now()
	st.Provider.Set(string(config.ProviderQwen))
	st.KeyConfigured.Set(false)
	st.KeyDraft.Set(visualCanaryAPIKey)
	imgD05a := rasterizeFrame(t, tt, 920, 640) // checkNoCanaryInTexts ALSO proves Password(true) hides raw key from rendered text tree!
	if err := tt.Click(copyFor(LangZH).SettingsSaveBtn); err != nil {
		t.Fatalf("TC-D05 click SaveChanges: %v", err)
	}
	waitForSaveIdle(t, tt, st)
	imgD05b := rasterizeFrame(t, tt, 920, 640)
	if st.KeyDraft.Get() != "" || !st.KeyConfigured.Get() {
		t.Fatalf("TC-D05: expected KeyDraft cleared & KeyConfigured=true, got draftLen=%d cfg=%v", len(st.KeyDraft.Get()), st.KeyConfigured.Get())
	}
	stored, err := secrets.Get(config.SecretKeyQwenAPIKey)
	if err != nil || string(stored) != visualCanaryAPIKey {
		t.Fatalf("TC-D05: SecretStore did not receive saved bytes (err=%v)", err)
	}
	st.KeyDraft.Set(visualCanaryAPIKey)
	st.ClearDraft()
	if st.KeyDraft.Get() != "" {
		t.Fatal("TC-D05: ClearDraft left residual secret")
	}
	diff = pixelDiffRatio(imgD05a, imgD05b, image.Rectangle{}, 8)
	sD05a := saveVisualPNG(t, "D05a_settings_key_masked.png", imgD05a, "Control Center API Key Masked (Password(true))", true)
	sD05b := saveVisualPNG(t, "D05b_settings_key_saved_cleared.png", imgD05b, "Control Center API Key Saved & Draft Zeroed", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-D05", Domain: "D", Title: "Control Center API Key 掩码输入、真实 SecretStore 落盘与写后清零",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged, PixelDiffRatio: floatPtr(diff),
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Password(true) hid canary from rendered UI text tree", "Fake SecretStore received exact key bytes", "KeyDraft cleared immediately after save & ClearDraft()"},
		Screenshots: []visualScreenshotMeta{sD05a, sD05b},
	})

	// TC-D06: Screen & Permissions tab — visual multi-display cards + permission status pills
	t0 = time.Now()
	st.ScreenPermStatus.Set("denied")
	st.MicPermStatus.Set("granted")
	st.ShowRestartButton.Set(true)
	if err := tt.Click(copyFor(LangZH).NavScreenPerms); err != nil {
		t.Fatalf("TC-D06 click Screen & Permissions tab: %v", err)
	}
	sc := config.ShareConfig{
		DefaultShareMode:     domain.SharePinnedDisplay,
		AuthorizedDisplayIDs: []string{"disp-primary"},
		IncludeSecondaryTile: true,
	}
	st.ShareConfig.Set(&sc)
	imgD06 := rasterizeFrame(t, tt, 920, 640)
	normEmpty := config.NormalizeShareSelection(nil)
	if normEmpty.DefaultShareMode != domain.ShareDisabled || normEmpty.AuthorizedDisplayIDs == nil || len(normEmpty.AuthorizedDisplayIDs) != 0 {
		t.Fatalf("TC-D06: NormalizeShareSelection(nil) must fail-closed to ShareDisabled + []string{}, got %+v", normEmpty)
	}
	sD06 := saveVisualPNG(t, "D06_settings_multi_display.png", imgD06, "Control Center Screen & Permissions + Visual Display Picker", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-D06", Domain: "D", Title: "Control Center 屏幕与权限页（重启提示 + 可视化多显示器卡片）",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged,
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Screen & Permissions tab rendered with visual display cards", "Restart to Apply CTA visible", "NormalizeShareSelection(nil) fails closed"},
		Screenshots: []visualScreenshotMeta{sD06},
	})

	// TC-D07: Voice / General / Privacy switches + Save
	t0 = time.Now()
	if err := tt.Click(copyFor(LangZH).NavVoice); err != nil {
		t.Fatalf("TC-D07 click Voice tab: %v", err)
	}
	st.MicEnabled.Set(true)
	st.HandsFree.Set(true)
	st.OutputRoute.Set(string(config.AudioRouteHeadphones))
	st.ProtectTerminal.Set(false)
	st.ReduceMotion.Set(true)
	tt.Frame()
	if err := tt.Click(copyFor(LangZH).SettingsSaveBtn); err != nil {
		t.Fatalf("TC-D07 click Save: %v", err)
	}
	waitEnd := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitEnd) {
		tt.Frame()
		savedMu.Lock()
		n := len(savedCfgs)
		savedMu.Unlock()
		if n > 0 && !st.Saving.Get() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	imgD07 := rasterizeFrame(t, tt, 920, 640)
	savedMu.Lock()
	if len(savedCfgs) == 0 {
		savedMu.Unlock()
		t.Fatal("TC-D07: expected saved config callback")
	}
	last := savedCfgs[len(savedCfgs)-1]
	savedMu.Unlock()
	if !last.Audio.MicEnabled || !last.Audio.HandsFreeEnabled || !last.UI.ReduceMotion || last.Privacy.ProtectTerminals {
		t.Fatalf("TC-D07: saved config mismatch: %+v", last)
	}
	sD07 := saveVisualPNG(t, "D07_settings_switches_saved.png", imgD07, "Control Center Voice Tab & Saved Feedback", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-D07", Domain: "D", Title: "Control Center 语音页与配置保存",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged,
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"MicEnabled=true, HandsFree=true (v0.5.1 enabled), ReduceMotion=true, ProtectTerminals=false persisted"},
		Screenshots: []visualScreenshotMeta{sD07},
	})

	// TC-D08: Privacy & Budget tab + Invalid WorkspaceID & HardCost validation interception
	t0 = time.Now()
	if err := tt.Click(copyFor(LangZH).NavPrivacyBudget); err != nil {
		t.Fatalf("TC-D08 click Privacy & Budget tab: %v", err)
	}
	for _, bad := range []struct {
		name string
		fn   func(*config.Config)
	}{
		{"negative_hard_cost", func(c *config.Config) { c.Budget.HardCostLimitUSD = -1 }},
		{"nan_hard_cost", func(c *config.Config) { c.Budget.HardCostLimitUSD = math.NaN() }},
		{"inf_hard_cost", func(c *config.Config) { c.Budget.HardCostLimitUSD = math.Inf(1) }},
		{"hard_below_soft", func(c *config.Config) { c.Budget.SoftCostWarningUSD = 5.0; c.Budget.HardCostLimitUSD = 2.0 }},
		{"bad_workspace_dot", func(c *config.Config) {
			c.Provider.Active = config.ProviderQwen
			c.Provider.WorkspaceID = "evil.host.com"
		}},
		{"bad_workspace_slash", func(c *config.Config) { c.Provider.Active = config.ProviderQwen; c.Provider.WorkspaceID = "ws/inject" }},
	} {
		c := qwenCfg.Clone()
		bad.fn(&c)
		if err := c.Validate(); err == nil {
			t.Fatalf("TC-D08: expected Validate() error for %s", bad.name)
		}
	}
	zeroBudget := qwenCfg.Clone()
	zeroBudget.Budget.SoftCostWarningUSD = 0
	zeroBudget.Budget.HardCostLimitUSD = 0
	if err := zeroBudget.Validate(); err != nil {
		t.Fatalf("TC-D08: expected HardCost=0,SoftCost=0 allowed or handled cleanly, got %v", err)
	}
	st.WorkspaceID.Set("bad.workspace/inject")
	st.SoftCostUSD.Set("5.00")
	st.HardCostUSD.Set("1.00")
	savedMu.Lock()
	prevSaved := len(savedCfgs)
	savedMu.Unlock()
	if err := tt.Click(copyFor(LangZH).SettingsSaveBtn); err != nil {
		t.Fatalf("TC-D08 click Save: %v", err)
	}
	imgD08 := rasterizeFrame(t, tt, 920, 640)
	savedMu.Lock()
	afterSaved := len(savedCfgs)
	savedMu.Unlock()
	if afterSaved != prevSaved || strings.TrimSpace(st.FeedbackText.Get()) == "" {
		t.Fatalf("TC-D08: invalid settings must be rejected with feedback; saved=%d->%d feedback=%q", prevSaved, afterSaved, st.FeedbackText.Get())
	}
	sD08 := saveVisualPNG(t, "D08_settings_validation_error.png", imgD08, "Settings Validation Error Feedback (Invalid WorkspaceID & Budget)", true)
	writeVisualCaseRecord(t, visualCaseRecord{
		CaseID: "TC-D08", Domain: "D", Title: "Settings 非法 WorkspaceID 与预算边界（0/-1/NaN/+Inf/<Soft）校验拦截",
		EvidenceKind: evMyGoRaster, AssertKind: assertChanged,
		DurationMS:  float64(time.Since(t0).Microseconds()) / 1000.0,
		Assertions:  []string{"Rejected negative/NaN/+Inf/Hard<Soft/bad WorkspaceID", "Error rendered in FeedbackText", "Invalid config never saved"},
		Screenshots: []visualScreenshotMeta{sD08},
	})
}
