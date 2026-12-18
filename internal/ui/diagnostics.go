package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	mygoadapter "github.com/web-casa/divemakeup/internal/adapters/mygo"
	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/decision"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/dsl"
	"github.com/web-casa/divemakeup/internal/engine/tutor"
	"github.com/web-casa/divemakeup/internal/platform/observe"
)

// DoctorDisplayInfo reports sanitized display topology without capturing pixels.
type DoctorDisplayInfo struct {
	ID         string  `json:"id"`
	Primary    bool    `json:"primary"`
	Scale      float64 `json:"scale"`
	Rotation   int     `json:"rotation"`
	WidthPx    float64 `json:"width_px"`
	HeightPx   float64 `json:"height_px"`
	LogicalW   float64 `json:"logical_w"`
	LogicalH   float64 `json:"logical_h"`
	Authorized bool    `json:"authorized"`
}

// DoctorReport summarizes offline environment, permission, display, and config readiness.
// Strictly ZERO raw secrets, screenshots, or API keys are ever included (AGENTS.md §3.10).
type DoctorReport struct {
	TimestampUTC    string              `json:"timestamp_utc"`
	GoVersion       string              `json:"go_version"`
	GOOS            string              `json:"goos"`
	GOARCH          string              `json:"goarch"`
	ConfigPath      string              `json:"config_path"`
	ConfigValid     bool                `json:"config_valid"`
	ConfigErr       string              `json:"config_err,omitempty"`
	ActiveProvider  string              `json:"active_provider"`
	ScreenRecording string              `json:"screen_recording_permission"`
	Microphone      string              `json:"microphone_permission"`
	DisplayCount    int                 `json:"display_count"`
	Displays        []DoctorDisplayInfo `json:"displays,omitempty"`
	DisplayErr      string              `json:"display_err,omitempty"`
	KeyEnvPresent   map[string]bool     `json:"key_env_present"`
	SandboxCount    int                 `json:"sandbox_count"`
	Healthy         bool                `json:"healthy"`
}

// RunDoctor executes read-only offline diagnostics without starting GUI windows or contacting networks.
func RunDoctor(ctx context.Context, configPath string) DoctorReport {
	rep := DoctorReport{
		TimestampUTC: time.Now().UTC().Format(time.RFC3339),
		GoVersion:    runtime.Version(),
		GOOS:         runtime.GOOS,
		GOARCH:       runtime.GOARCH,
		ConfigPath:   configPath,
		SandboxCount: len(tutor.AllSandboxes()),
		KeyEnvPresent: map[string]bool{
			"QWENAI_DIVE_KEY": os.Getenv("QWENAI_DIVE_KEY") != "",
			"google_api_key1": os.Getenv("google_api_key1") != "",
			"cf_api_key1":     os.Getenv("cf_api_key1") != "",
			"opencode_key":    os.Getenv("opencode_key") != "",
		},
	}

	cfg := config.DefaultConfig()
	if configPath != "" {
		raw, err := os.ReadFile(configPath)
		if err != nil {
			rep.ConfigErr = err.Error()
		} else {
			loaded, pErr := config.ParseStrictJSON(raw)
			if pErr != nil {
				rep.ConfigErr = pErr.Error()
			} else {
				cfg = loaded
			}
		}
	}
	if rep.ConfigErr == "" {
		if err := cfg.Validate(); err != nil {
			rep.ConfigErr = err.Error()
		} else {
			rep.ConfigValid = true
		}
	}
	rep.ActiveProvider = string(cfg.Provider.Active)

	if perms, err := mygoadapter.CheckAllM1Permissions(); err == nil {
		rep.ScreenRecording = string(perms.ScreenRecording)
		rep.Microphone = string(perms.Microphone)
	} else {
		rep.ScreenRecording = string(mygoadapter.PermissionUnknown)
		rep.Microphone = string(mygoadapter.PermissionUnknown)
	}

	obs := observe.New(observe.Options{})
	defer obs.Close()
	if displays, err := obs.Displays(ctx); err != nil {
		rep.DisplayErr = err.Error()
	} else {
		rep.DisplayCount = len(displays)
		for _, d := range displays {
			rep.Displays = append(rep.Displays, DoctorDisplayInfo{
				ID:         d.ID,
				Primary:    d.IsPrimary,
				Scale:      d.ScaleFactor,
				Rotation:   d.RotationDegrees,
				WidthPx:    d.PhysicalBounds.Width,
				HeightPx:   d.PhysicalBounds.Height,
				LogicalW:   d.LogicalBounds.Width,
				LogicalH:   d.LogicalBounds.Height,
				Authorized: cfg.Share.DefaultShareMode != domain.ShareDisabled,
			})
		}
	}

	rep.Healthy = rep.ConfigValid &&
		rep.SandboxCount == 3 &&
		rep.ScreenRecording != string(mygoadapter.PermissionDenied)
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		rep.Healthy = rep.Healthy && rep.DisplayErr == "" && rep.DisplayCount > 0
	}
	return rep
}

// EvalCaseResult captures one deterministic offline evaluation benchmark case.
type EvalCaseResult struct {
	Name       string  `json:"name"`
	Passed     bool    `json:"passed"`
	DurationMS float64 `json:"duration_ms"`
	Detail     string  `json:"detail"`
}

// EvalReport summarizes the deterministic zero-network Dive Makeup evaluation suite.
type EvalReport struct {
	TimestampUTC string           `json:"timestamp_utc"`
	GOOS         string           `json:"goos"`
	GOARCH       string           `json:"goarch"`
	TotalCases   int              `json:"total_cases"`
	PassedCases  int              `json:"passed_cases"`
	AllPassed    bool             `json:"all_passed"`
	Cases        []EvalCaseResult `json:"cases"`
}

// RunOfflineEval executes deterministic offline benchmarks covering all 3 Clean-Room sandboxes,
// TutorOnly DSL write-rejection, and L0 fail-closed Decision Engine invariants.
func RunOfflineEval(ctx context.Context) EvalReport {
	rep := EvalReport{
		TimestampUTC: time.Now().UTC().Format(time.RFC3339),
		GOOS:         runtime.GOOS,
		GOARCH:       runtime.GOARCH,
	}

	add := func(name string, fn func() (bool, string)) {
		t0 := time.Now()
		ok, detail := fn()
		dur := float64(time.Since(t0).Microseconds()) / 1000.0
		rep.Cases = append(rep.Cases, EvalCaseResult{
			Name:       name,
			Passed:     ok,
			DurationMS: dur,
			Detail:     detail,
		})
		rep.TotalCases++
		if ok {
			rep.PassedCases++
		}
	}

	// 1-3. Deterministic Clean-Room sandbox verifiers.
	for _, spec := range tutor.AllSandboxes() {
		sb := spec
		add("sandbox_"+sb.ID, func() (bool, string) {
			var cmds []dsl.AnnotationCommand
			for i, tgt := range sb.Targets {
				if i%2 == 1 {
					cmds = append(cmds, dsl.AnnotationCommand{
						Op: dsl.AnnotRect,
						Points: []domain.Point{
							{X: tgt.LogicalRect.X, Y: tgt.LogicalRect.Y},
							{X: tgt.LogicalRect.X + tgt.LogicalRect.Width, Y: tgt.LogicalRect.Y + tgt.LogicalRect.Height},
						},
						Color: "blue",
						ID:    fmt.Sprintf("eval_%s_%d", sb.ID, i),
					})
				} else {
					cx := tgt.LogicalRect.X + tgt.LogicalRect.Width/2
					cy := tgt.LogicalRect.Y + tgt.LogicalRect.Height/2
					cmds = append(cmds, dsl.AnnotationCommand{
						Op:     dsl.AnnotCircle,
						Points: []domain.Point{{X: cx, Y: cy}},
						Radius: 24,
						Color:  "blue",
						ID:     fmt.Sprintf("eval_%s_%d", sb.ID, i),
					})
				}
			}
			grade := tutor.VerifySandboxAnnotations(sb.ID, cmds, domain.Point{})
			return grade.Passed, fmt.Sprintf("matched=%d/%d", len(grade.MatchedTargets), len(sb.Targets))
		})
	}

	// 4. TutorOnly DSL must strictly reject OS write commands while parsing read-only annotations.
	add("dsl_tutor_only_write_rejection", func() (bool, string) {
		p := dsl.NewStreamingCommandParser(dsl.ModeTutorOnly)
		cmds, err := p.Feed("circle 320,240,36 blue id target_1\nclick 320,240\n")
		if err == nil {
			return false, "expected error on write command in TutorOnly mode"
		}
		if len(cmds) != 1 {
			return false, fmt.Sprintf("expected 1 read-only annotation before rejection, got %d", len(cmds))
		}
		return true, "rejected click command and preserved read-only circle"
	})

	// 5. L0 Decision Engine fail-closed hazard short-circuit.
	add("decision_l0_fail_closed_hazard", func() (bool, string) {
		dec := decision.NewLocalDecider()
		sensObs := &domain.ObservationSnapshot{
			ObservationID: "eval-sens",
			CapturedAt:    time.Now(),
			ActiveWindow: domain.WindowIdentity{
				WindowID:     "win-1p",
				AppID:        "com.1password.1password",
				Title:        "1Password Vault",
				SensitiveApp: true,
				Integrity:    domain.IntegrityMedium,
			},
		}
		res := decision.EvaluateRiskFailClosed(ctx, dec, sensObs, domain.RiskL1LowImpact, decision.Question{
			Name:         "risk",
			Kind:         decision.KindPredicate,
			Instructions: "is sensitive?",
		}, 0.70, 0.60)
		if res.EffectiveRisk != domain.RiskL3HighRisk {
			return false, fmt.Sprintf("expected L3 risk escalation, got %v", res.EffectiveRisk)
		}
		return true, "escalated sensitive password manager observation to L3 fail-closed"
	})

	rep.AllPassed = rep.TotalCases > 0 && rep.PassedCases == rep.TotalCases
	return rep
}

// SanitizedSupportReport is a strictly typed, allowlisted diagnostic bundle safe for user-triggered
// file export and read-only UI inspection (v0.5.1 Batch 2.6, Gate 2d compliant — zero mygo.Clipboard,
// zero free text, zero raw error strings, zero custom hostnames or custom model names, zero secrets).
type SanitizedSupportReport struct {
	SchemaVersion       int             `json:"schema_version"`
	AppVersion          string          `json:"app_version"`
	GeneratedAtUTC      string          `json:"generated_at_utc"`
	GOOS                string          `json:"goos"`
	GOARCH              string          `json:"goarch"`
	Language            string          `json:"language"`
	Theme               string          `json:"theme"`
	LiveBarDock         string          `json:"live_bar_dock"`
	ActiveProvider      string          `json:"active_provider"`
	DecisionStrategy    string          `json:"decision_strategy"`
	DecisionBackend     string          `json:"decision_backend"`
	GroundingMode       string          `json:"grounding_mode"`
	LocalLLMEnabled     bool            `json:"local_llm_enabled"`
	HideFromScreenShare bool            `json:"hide_from_screen_share"`
	ScreenPermission    string          `json:"screen_permission"`
	MicPermission       string          `json:"mic_permission"`
	DisplayCount        int             `json:"display_count"`
	ConfiguredKeySlots  map[string]bool `json:"configured_key_slots"`
	RecentErrorCodes    []string        `json:"recent_error_codes,omitempty"`
}

var allowedSupportErrorCodes = map[string]struct{}{
	"auth_failed":             {},
	"rate_limited":            {},
	"timeout":                 {},
	"network_error":           {},
	"audio_idle_timeout":      {},
	"server_inference_error":  {},
	"permission_denied":       {},
	"budget_exhausted":        {},
	"self_pollution_detected": {},
	"ws_closed":               {},
	"stt_failed":              {},
	"tts_failed":              {},
	"invalid_config":          {},
}

func sanitizeSupportEnum(raw string, allowed []string, fallback string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return fallback
}

// BuildSanitizedSupportReport constructs a strictly typed, zero-free-text diagnostic report.
func BuildSanitizedSupportReport(
	cfg config.Config,
	perms control.PermissionSnapshot,
	displayCount int,
	hasSecret func(config.SecretKey) bool,
	recentCodes []string,
) SanitizedSupportReport {
	if displayCount < 0 {
		displayCount = 0
	}
	slots := map[string]bool{}
	for _, sk := range []config.SecretKey{
		config.SecretKeyQwenAPIKey,
		config.SecretKeyGeminiAPIKey,
		config.SecretKeyOpenAIAPIKey,
		config.SecretKeyDoubaoAPIKey,
		config.SecretKeyVolcArkAPIKey,
		config.SecretKeyDeepSeekAPIKey,
		config.SecretKeyAnthropicAPIKey,
		config.SecretKeyOpenRouterAPIKey,
		config.SecretKeyGroqAPIKey,
		config.SecretKeySiliconFlowAPIKey,
		config.SecretKeyCustomAPIKey,
	} {
		if hasSecret != nil {
			slots[string(sk)] = hasSecret(sk)
		} else {
			slots[string(sk)] = false
		}
	}
	filteredCodes := make([]string, 0, len(recentCodes))
	for _, code := range recentCodes {
		c := strings.ToLower(strings.TrimSpace(code))
		if _, ok := allowedSupportErrorCodes[c]; ok {
			filteredCodes = append(filteredCodes, c)
			if len(filteredCodes) >= 16 {
				break
			}
		}
	}
	return SanitizedSupportReport{
		SchemaVersion:       1,
		AppVersion:          AppVersion,
		GeneratedAtUTC:      time.Now().UTC().Format(time.RFC3339),
		GOOS:                runtime.GOOS,
		GOARCH:              runtime.GOARCH,
		Language:            sanitizeSupportEnum(cfg.UI.Language, []string{"system", "zh", "en", "zh-tw", "ja", "de", "ko", "es", "fr"}, "system"),
		Theme:               sanitizeSupportEnum(cfg.UI.Theme, []string{"light", "dark", "system"}, "light"),
		LiveBarDock:         string(cfg.UI.EffectiveLiveBarDock()),
		ActiveProvider:      sanitizeSupportEnum(string(cfg.Provider.Active), []string{"mock", "qwen", "gemini", "openai", "doubao", "custom"}, "mock"),
		DecisionStrategy:    string(cfg.Decision.EffectiveStrategy()),
		DecisionBackend:     string(cfg.Decision.EffectiveBackend()),
		GroundingMode:       string(cfg.Grounding.EffectiveMode()),
		LocalLLMEnabled:     cfg.LocalLLM.Enabled,
		HideFromScreenShare: cfg.Privacy.HideWindowsFromScreenShare,
		ScreenPermission:    sanitizeSupportEnum(perms.ScreenRecording, []string{"granted", "denied", "not_determined", "not_required", "unknown"}, "unknown"),
		MicPermission:       sanitizeSupportEnum(perms.Microphone, []string{"granted", "denied", "not_determined", "not_required", "unknown"}, "unknown"),
		DisplayCount:        displayCount,
		ConfiguredKeySlots:  slots,
		RecentErrorCodes:    filteredCodes,
	}
}

// FormatSupportReportJSON serializes rep into indented UTF-8 JSON.
func FormatSupportReportJSON(rep SanitizedSupportReport) ([]byte, error) {
	return json.MarshalIndent(rep, "", "  ")
}

// ExportSanitizedSupportReport atomically writes a sanitized JSON report to targetPath with 0600
// permissions (best-effort POSIX permissions; Windows inherits user-profile ACLs), rejecting
// symlink targets fail-closed (Codex P1-12).
func ExportSanitizedSupportReport(targetPath string, rep SanitizedSupportReport) error {
	cleanPath := filepath.Clean(strings.TrimSpace(targetPath))
	if cleanPath == "" || cleanPath == "." {
		return errors.New("diagnostics: empty export path")
	}
	if info, err := os.Lstat(cleanPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("diagnostics: refusing to overwrite symlink target")
		}
		if info.IsDir() {
			return errors.New("diagnostics: export target is a directory")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(cleanPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := FormatSupportReportJSON(rep)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, ".dive-support-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, cleanPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}
