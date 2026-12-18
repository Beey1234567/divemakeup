package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/dsl"
)

// TestExportBilingualShowcaseScreenshots exports symmetric ZH/EN MyGo GPU raster PNGs
// into docs/screenshots/{zh,en}/ when DIVE_EXPORT_SHOWCASE=1 is explicitly set.
func TestExportBilingualShowcaseScreenshots(t *testing.T) {
	if os.Getenv("DIVE_EXPORT_SHOWCASE") != "1" {
		t.Skip("set DIVE_EXPORT_SHOWCASE=1 to regenerate docs/screenshots/{zh,en}")
	}

	root := filepath.Join("..", "..", "docs", "screenshots")
	langs := []struct {
		lang Language
		dir  string
	}{
		{LangZH, "zh"},
		{LangEN, "en"},
	}

	for _, item := range langs {
		outDir := filepath.Join(root, item.dir)
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", outDir, err)
		}

		// 1. Control Center (920x640) across key tabs
		langSig := mygoui.NewSignal(item.lang)
		displays := []DisplayChoice{
			{ID: "disp-primary", Label: "Built-in Retina (2560x1600)", Primary: true},
			{ID: "disp-ext", Label: "External 4K (3840x2160)", Primary: false},
		}
		cfg := config.DefaultConfig()
		cfg.Provider.Active = config.ProviderQwen
		cfg.Provider.QwenRegion = config.QwenRegionCN
		cfg.Decision.Strategy = config.DecisionStrategyHybrid
		cfg.Decision.Backend = config.DecisionBackendGemini
		cfg.Decision.GeminiModel = config.DefaultDecisionGeminiModel
		cfg.Planner.Enabled = true
		cfg.Planner.Protocol = config.DefaultPlannerProtocol
		cfg.Planner.BaseURL = config.DefaultPlannerBaseURL
		cfg.Planner.Model = config.DefaultPlannerModel
		cfg.UI.Theme = string(ThemeLight)

		st := NewSettingsState(langSig, cfg, true, displays)
		st.ScreenPermStatus.Set("granted")
		st.MicPermStatus.Set("granted")
		st.ShowRestartButton.Set(false)
		sc := config.ShareConfig{
			DefaultShareMode:     domain.SharePinnedDisplay,
			AuthorizedDisplayIDs: []string{"disp-primary"},
			IncludeSecondaryTile: true,
		}
		st.ShareConfig.Set(&sc)

		ttSettings := newVisualTester(t, func() { RenderSettings(st) }, 920, 640)

		// Models -> Primary (主模型)
		st.ActiveTab.Set(TabModels)
		st.ModelsSub.Set(ModelsSubRealtime)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-models.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// Models -> Role Routing (进阶分工)
		st.ModelsSub.Set(ModelsSubDecision)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-decision.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// Models -> API Keys Vault (服务商密钥)
		st.ModelsSub.Set(ModelsSubKeys)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-grounding.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// General (9 languages + LiveBar recovery + shortcuts)
		st.ActiveTab.Set(TabGeneral)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-general.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// Screen & Permissions + Multi-Display cards
		st.ActiveTab.Set(TabScreenPerms)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-permissions.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// Privacy & Budget
		st.ActiveTab.Set(TabPrivacyBudget)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-privacy.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// 2. Onboarding Welcome & 3-Sandbox Practice (680x600)
		initOnb := control.DefaultOnboardingState()
		perms := control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"}
		onb := NewOnboardingUIState(langSig, initOnb, perms)
		onb.Theme.Set(ThemeLight)
		onb.Step.Set(control.OnboardingStepWelcome)
		ttOnb := newVisualTester(t, func() { RenderOnboarding(onb) }, 680, 600)
		exportShowcasePNG(t, filepath.Join(outDir, "onboarding-welcome.png"), rasterizeFrame(t, ttOnb, 680, 600))

		onb.Step.Set(control.OnboardingStepPractice)
		onb.SetCompletedSandboxes([]string{"flyer_annotate", "guide_finder"})
		exportShowcasePNG(t, filepath.Join(outDir, "onboarding-practice.png"), rasterizeFrame(t, ttOnb, 680, 600))

		// 3. Native GPU Replay Timeline (640x360)
		repStore := NewReplayStore()
		repTitle := "Deploy Audit Task"
		repSum := "Highlight Save Button [REDACTED]"
		if item.lang == LangZH {
			repTitle = "发布前安全核验任务"
			repSum = "圈选并验证“发布确认”按钮 [已脱敏]"
		}
		repStore.Load("task-v040-1", repTitle, []ReplayStep{
			{
				Seq: 1, ActionID: "a1", ActionKind: "annotate", Summary: repSum,
				Outcome: "verified", Verified: true, LatencyMS: 18.4,
				Annotations: []dsl.AnnotationCommand{
					{Op: dsl.AnnotCircle, ID: "rep-c1", Points: []domain.Point{{X: 220, Y: 140}}, Radius: 44, Color: "#38BDF8"},
				},
			},
			{
				Seq: 2, ActionID: "a2", ActionKind: "click", Summary: "Confirm Deploy",
				Outcome: "verified", Verified: true, LatencyMS: 24.1,
			},
		})
		repState := NewReplayUIState(langSig, repStore)
		repState.Theme.Set(ThemeLight)
		repState.TaskHeader.Set(repTitle + " (task-v040-1)")
		repState.ExclusionVerifier = func() bool { return true }
		repState.OnSuspendSharing = func(string) bool { return true }
		repState.RefreshFromStore()
		ttRep := newVisualTester(t, func() { RenderReplay(repState) }, 640, 360)
		exportShowcasePNG(t, filepath.Join(outDir, "replay-timeline.png"), rasterizeFrame(t, ttRep, 640, 360))
	}
}

func exportShowcasePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
}

// TestExportAllLangsShowcaseScreenshots exports all 8 concrete UI languages
// (en, zh, zh-tw, ja, de, ko, es, fr) at 2x Retina into DIVEMAKEUP_SHOWCASE_OUT
// when DIVE_EXPORT_ALL_LANGS=1 is explicitly set.
func TestExportAllLangsShowcaseScreenshots(t *testing.T) {
	if os.Getenv("DIVE_EXPORT_ALL_LANGS") != "1" {
		t.Skip("set DIVE_EXPORT_ALL_LANGS=1 to export 8-language 2x Retina showcase assets")
	}
	root := os.Getenv("DIVEMAKEUP_SHOWCASE_OUT")
	if root == "" {
		t.Fatal("DIVEMAKEUP_SHOWCASE_OUT is required")
	}

	type langSpec struct {
		lang      Language
		dir       string
		step1Text string
		step2Text string
		repTitle  string
		repSum    string
	}

	langs := []langSpec{
		{LangEN, "en", "1. Authorize primary display", "2. Save scope", "Pre-Release Audit", "Circled 'Publish' button [REDACTED]"},
		{LangZH, "zh", "1. 仅勾选允许观察的主屏幕", "2. 保存权限边界", "发布前安全核验", "圈选并验证“发布确认”按钮 [已脱敏]"},
		{LangZHTW, "zh-tw", "1. 僅勾選允許觀察的主螢幕", "2. 儲存權限邊界", "發佈前安全核驗", "圈選並驗證「發佈確認」按鈕 [已脫敏]"},
		{LangJA, "ja", "1. 主ディスプレイのみ許可", "2. 範囲を保存", "リリース前監査", "「公開確認」ボタンを丸囲み [マスク済]"},
		{LangDE, "de", "1. Hauptdisplay freigeben", "2. Auswahl sichern", "Release-Prüfung", "Schaltfläche markiert [GESCHWÄRZT]"},
		{LangKO, "ko", "1. 기본 디스플레이만 허용", "2. 범위 저장", "배포 전 감사", "'게시 확인' 버튼 강조 표시 [마스킹됨]"},
		{LangES, "es", "1. Autorizar pantalla principal", "2. Guardar alcance", "Auditoría previa", "Botón 'Publicar' marcado [CENSURADO]"},
		{LangFR, "fr", "1. Autoriser l'écran principal", "2. Enregistrer", "Audit pré-sortie", "Bouton « Publier » entouré [MASQUÉ]"},
	}

	for _, item := range langs {
		outDir := filepath.Join(root, item.dir)
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", outDir, err)
		}

		langSig := mygoui.NewSignal(item.lang)
		displays := []DisplayChoice{
			{ID: "disp-primary", Label: "Built-in Retina (2560x1600)", Primary: true},
			{ID: "disp-ext", Label: "External 4K (3840x2160)", Primary: false},
		}
		cfg := config.DefaultConfig()
		cfg.Provider.Active = config.ProviderQwen
		cfg.Provider.QwenRegion = config.QwenRegionCN
		cfg.Decision.Strategy = config.DecisionStrategyHybrid
		cfg.Decision.Backend = config.DecisionBackendGemini
		cfg.Decision.GeminiModel = config.DefaultDecisionGeminiModel
		cfg.Planner.Enabled = true
		cfg.Planner.Protocol = config.DefaultPlannerProtocol
		cfg.Planner.BaseURL = config.DefaultPlannerBaseURL
		cfg.Planner.Model = config.DefaultPlannerModel
		cfg.UI.Theme = string(ThemeLight)

		st := NewSettingsState(langSig, cfg, true, displays)
		st.OnCheckKey = func(sk config.SecretKey) (bool, error) {
			switch sk {
			case config.SecretKeyQwenAPIKey, config.SecretKeyGeminiAPIKey, config.SecretKeyDeepSeekAPIKey, config.SecretKeyDoubaoAPIKey:
				return true, nil
			default:
				return false, nil
			}
		}
		st.refreshAllKeyStatuses()
		st.ScreenPermStatus.Set("granted")
		st.MicPermStatus.Set("granted")
		st.ShowRestartButton.Set(false)
		sc := config.ShareConfig{
			DefaultShareMode:     domain.SharePinnedDisplay,
			AuthorizedDisplayIDs: []string{"disp-primary"},
			IncludeSecondaryTile: true,
		}
		st.ShareConfig.Set(&sc)

		ttSettings := newVisualTester(t, func() { RenderSettings(st) }, 920, 640)

		st.ActiveTab.Set(TabModels)
		st.ModelsSub.Set(ModelsSubRealtime)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-models.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.ModelsSub.Set(ModelsSubDecision)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-decision.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.ModelsSub.Set(ModelsSubLocalEngine)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-local-engine.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.ModelsSub.Set(ModelsSubKeys)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-grounding.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.ActiveTab.Set(TabGeneral)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-general.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.ActiveTab.Set(TabScreenPerms)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-permissions.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.ActiveTab.Set(TabPrivacyBudget)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-privacy.png"), rasterizeFrame(t, ttSettings, 920, 640))

		st.ActiveTab.Set(TabPracticeReplay)
		exportShowcasePNG(t, filepath.Join(outDir, "control-center-practice.png"), rasterizeFrame(t, ttSettings, 920, 640))

		// Onboarding Welcome & Practice
		initOnb := control.DefaultOnboardingState()
		perms := control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"}
		onb := NewOnboardingUIState(langSig, initOnb, perms)
		onb.Theme.Set(ThemeLight)
		onb.Step.Set(control.OnboardingStepWelcome)
		ttOnb := newVisualTester(t, func() { RenderOnboarding(onb) }, 680, 600)
		exportShowcasePNG(t, filepath.Join(outDir, "onboarding-welcome.png"), rasterizeFrame(t, ttOnb, 680, 600))

		onb.Step.Set(control.OnboardingStepPractice)
		onb.SetCompletedSandboxes([]string{"flyer_annotate", "guide_finder"})
		exportShowcasePNG(t, filepath.Join(outDir, "onboarding-practice.png"), rasterizeFrame(t, ttOnb, 680, 600))

		// Replay Timeline
		repStore := NewReplayStore()
		repStore.Load("task-v051-1", item.repTitle, []ReplayStep{
			{
				Seq: 1, ActionID: "a1", ActionKind: "annotate", Summary: item.repSum,
				Outcome: "verified", Verified: true, LatencyMS: 16.2,
				Annotations: []dsl.AnnotationCommand{
					{Op: dsl.AnnotCircle, ID: "rep-c1", Points: []domain.Point{{X: 220, Y: 140}}, Radius: 44, Color: "#38BDF8"},
				},
			},
			{
				Seq: 2, ActionID: "a2", ActionKind: "approve", Summary: item.step2Text,
				Outcome: "verified", Verified: true, LatencyMS: 21.8,
			},
		})
		repState := NewReplayUIState(langSig, repStore)
		repState.Theme.Set(ThemeLight)
		repState.TaskHeader.Set(item.repTitle + " (v0.5.1)")
		repState.ExclusionVerifier = func() bool { return true }
		repState.OnSuspendSharing = func(string) bool { return true }
		repState.RefreshFromStore()
		ttRep := newVisualTester(t, func() { RenderReplay(repState) }, 640, 360)
		exportShowcasePNG(t, filepath.Join(outDir, "replay-timeline.png"), rasterizeFrame(t, ttRep, 640, 360))

		// Floating LiveBar (Tutor + Exec)
		lb := NewLiveBarStateWithLang(langSig, 1)
		lb.Theme.Set(ThemeLight)
		ttLB := newVisualTester(t, func() { RenderLiveBar(lb) }, float32(liveBarWindowWidth), float32(liveBarCompactH))
		exportShowcasePNG(t, filepath.Join(outDir, "livebar-tutor.png"), rasterizeFrame(t, ttLB, liveBarWindowWidth, liveBarCompactH))

		lb.SetExecMode(true, "")
		exportShowcasePNG(t, filepath.Join(outDir, "livebar-exec.png"), rasterizeFrame(t, ttLB, liveBarWindowWidth, liveBarCompactH))

		// Transparent Whiteboard DSL v2 Overlay layer matching Screen & Permissions target coordinates (920x640 DIP -> 1840x1280 2x)
		ovStore := NewOverlayStore(1, false)
		ovStore.SetSharingActive(true)
		guideBatch := []dsl.AnnotationCommand{
			{Op: dsl.AnnotRect, ID: "g-rect", Points: []domain.Point{{X: 336, Y: 362}, {X: 576, Y: 526}}, Color: "#2563EB"},
			{Op: dsl.AnnotCircle, ID: "g-circle", Points: []domain.Point{{X: 540, Y: 404}}, Radius: 28, Color: "#F59E0B"},
			{Op: dsl.AnnotLine, ID: "g-arrow", Points: []domain.Point{{X: 578, Y: 492}, {X: 742, Y: 586}}, Color: "#2563EB"},
			{Op: dsl.AnnotPlatter, ID: "g-platter", Points: []domain.Point{{X: 642, Y: 432}}, Text: item.step1Text, Color: "#2563EB"},
			{Op: dsl.AnnotLabel, ID: "g-label", Points: []domain.Point{{X: 704, Y: 540}}, Text: item.step2Text, Color: "#0F172A"},
		}
		if err := ovStore.ApplyBatch(1, guideBatch); err != nil {
			t.Fatalf("overlay batch %s: %v", item.dir, err)
		}
		exportShowcasePNG(t, filepath.Join(outDir, "overlay-tutor-layer.png"), renderOverlayTransparentRGBA(t, ovStore, 920, 640))
	}
}
