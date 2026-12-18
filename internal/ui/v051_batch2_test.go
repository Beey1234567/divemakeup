package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/decision/grounding"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

func TestV051Batch2DoubaoAndVolcArkKeyIsolation(t *testing.T) {
	// Volcengine Ark URL must map exclusively to SecretKeyVolcArkAPIKey, NEVER SecretKeyDoubaoAPIKey.
	if got := config.VendorFallbackSecretKeyForURL("https://ark.cn-beijing.volces.com/api/v3"); got != config.SecretKeyVolcArkAPIKey {
		t.Fatalf("expected VolcArk secret key for ark.cn-beijing.volces.com, got %q", got)
	}
	if got := config.VendorFallbackSecretKeyForURL("wss://openspeech.bytedance.com/api/v3/realtime"); got == config.SecretKeyVolcArkAPIKey {
		t.Fatalf("openspeech.bytedance.com must never fall back to VolcArk key")
	}
	if config.SecretKeyDoubaoAPIKey == config.SecretKeyVolcArkAPIKey {
		t.Fatalf("Doubao realtime key slot and Volcengine Ark key slot must remain distinct")
	}

	// Verify Doubao config validation & model defaults.
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderDoubao
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid doubao config rejected: %v", err)
	}
	if cfg.Provider.DoubaoModel != config.DefaultDoubaoModel {
		t.Fatalf("expected default doubao model %q, got %q", config.DefaultDoubaoModel, cfg.Provider.DoubaoModel)
	}
}

func TestV051Batch2CancellableDraftProbeOnInvalidate(t *testing.T) {
	cfg := config.DefaultConfig()
	st := NewSettingsState(nil, cfg, false, nil)
	ctx1, _ := st.replaceProbeContext("role_stt")
	select {
	case <-ctx1.Done():
		t.Fatal("fresh probe context unexpectedly cancelled")
	default:
	}

	// Replacing same slot cancels previous probe immediately.
	ctx2, _ := st.replaceProbeContext("role_stt")
	select {
	case <-ctx1.Done():
	case <-time.After(time.Second):
		t.Fatal("expected previous probe context to be cancelled on replace")
	}

	// invalidateAllProbes (triggered on ClearDraft / window close) cancels all active probes.
	st.invalidateAllProbes()
	select {
	case <-ctx2.Done():
	case <-time.After(time.Second):
		t.Fatal("expected active probe context to be cancelled on invalidateAllProbes")
	}
}

func TestV051Batch2SmartCardPlacementAvoidanceAndBounds(t *testing.T) {
	workArea := domain.Rect{X: -1920, Y: 0, Width: 1920, Height: 1080}
	preferred := domain.Point{X: -1100, Y: 550}
	cardSize := domain.Size{Width: 320, Height: 180}

	// Input field sits directly over preferred anchor, modal sits to the right.
	avoid := []AvoidRegion{
		{Rect: domain.Rect{X: -1200, Y: 540, Width: 450, Height: 220}, Kind: RegionInputField},
		{Rect: domain.Rect{X: -1020, Y: 380, Width: 400, Height: 300}, Kind: RegionModal},
	}

	pt := ComputeSmartCardPlacement(cardSize, preferred, avoid, workArea)
	placed := domain.Rect{X: pt.X, Y: pt.Y, Width: cardSize.Width, Height: cardSize.Height}
	if placed.X < workArea.X || placed.Y < workArea.Y ||
		placed.X+placed.Width > workArea.X+workArea.Width ||
		placed.Y+placed.Height > workArea.Y+workArea.Height {
		t.Fatalf("placed card %+v escaped negative-origin work area %+v", placed, workArea)
	}
	// Must choose a position that does NOT overlap the input field.
	if inter := intersectRect(placed, avoid[0].Rect); inter.Valid() {
		t.Fatalf("expected smart card placement to avoid input field, got overlap %+v at %+v", inter, placed)
	}
}

func newV051Batch2Core(t *testing.T, mic MicCaptureHandle, prov realtime.Provider) *SessionCore {
	t.Helper()
	dir := t.TempDir()
	cfgStore, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderMock
	cfg.Audio.MicEnabled = true
	cfg.Share.DefaultShareMode = domain.ShareDisabled
	if err := cfgStore.Save(cfg); err != nil {
		t.Fatalf("Save config: %v", err)
	}
	onbStore, err := config.NewOnboardingStore(filepath.Join(dir, "onboarding.json"))
	if err != nil {
		t.Fatalf("NewOnboardingStore: %v", err)
	}
	core := NewSessionCore(SessionCoreOptions{
		ConfigStore:     cfgStore,
		OnboardingStore: onbStore,
		Secrets:         newFakeSecretStore(),
		Mic:             mic,
		Permissions:     fakePermInspector{snap: control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"}},
		ProviderBuilder: func(policy config.SessionPolicy, secrets config.SecretReader, budget *control.SessionBudget) (realtime.Provider, error) {
			return prov, nil
		},
	})
	if err := core.StartLiveSession(context.Background()); err != nil {
		t.Fatalf("StartLiveSession: %v", err)
	}
	t.Cleanup(func() {
		core.StopSession(control.StopSourceLiveBarButton, "test_cleanup")
	})
	return core
}

func TestV051Batch2PerWindowMicOwnershipIsolation(t *testing.T) {
	mic := &fakeMic{}
	capProv := &v051CapturePromptProvider{}
	core := newV051Batch2Core(t, mic, capProv)

	// LiveBar owns the mic lease.
	if _, err := core.BeginPTT(PTTSourceLiveBar); err != nil {
		t.Fatalf("BeginPTT(LiveBar): %v", err)
	}
	// Closing Settings or QuickInput MUST NOT kill LiveBar's active capture!
	if core.AbortMicIfOwnedBy(PTTSourceSettings) {
		t.Fatal("AbortMicIfOwnedBy(Settings) unexpectedly aborted LiveBar lease")
	}
	if core.AbortMicIfOwnedBy(PTTSourceQuickInput) {
		t.Fatal("AbortMicIfOwnedBy(QuickInput) unexpectedly aborted LiveBar lease")
	}
	if core.AbortMicIfOwnedBy(PTTSourceNone) {
		t.Fatal("AbortMicIfOwnedBy(None) unexpectedly returned true")
	}
	mic.mu.Lock()
	aborts := mic.aborts
	mic.mu.Unlock()
	if aborts != 0 {
		t.Fatalf("expected 0 hardware mic aborts, got %d", aborts)
	}
	// LiveBar owner CAN abort its own lease.
	if !core.AbortMicIfOwnedBy(PTTSourceLiveBar) {
		t.Fatal("expected AbortMicIfOwnedBy(LiveBar) to succeed")
	}
	mic.mu.Lock()
	aborts = mic.aborts
	mic.mu.Unlock()
	if aborts != 1 {
		t.Fatalf("expected 1 hardware mic abort, got %d", aborts)
	}

	// Settings-owned capture IS cleanly aborted when Settings closes.
	if _, err := core.BeginPTT(PTTSourceSettings); err != nil {
		t.Fatalf("BeginPTT(Settings): %v", err)
	}
	if !core.AbortMicIfOwnedBy(PTTSourceSettings) {
		t.Fatal("expected AbortMicIfOwnedBy(Settings) to abort Settings-owned lease")
	}
}

func TestV051Batch2SubmitTextTurnWithCursorDeicticAndWholePage(t *testing.T) {
	capProv := &v051CapturePromptProvider{}
	turnDone := make(chan string, 4)
	dir := t.TempDir()
	cfgStore, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderMock
	cfg.Audio.MicEnabled = true
	cfg.Share.DefaultShareMode = domain.ShareDisabled
	if err := cfgStore.Save(cfg); err != nil {
		t.Fatalf("Save config: %v", err)
	}
	onbStore, err := config.NewOnboardingStore(filepath.Join(dir, "onboarding.json"))
	if err != nil {
		t.Fatalf("NewOnboardingStore: %v", err)
	}
	core := NewSessionCore(SessionCoreOptions{
		ConfigStore:     cfgStore,
		OnboardingStore: onbStore,
		Secrets:         newFakeSecretStore(),
		Mic:             &fakeMic{},
		Permissions:     fakePermInspector{snap: control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"}},
		ProviderBuilder: func(policy config.SessionPolicy, secrets config.SecretReader, budget *control.SessionBudget) (realtime.Provider, error) {
			return capProv, nil
		},
		Callbacks: SessionCoreCallbacks{
			OnTranscriptDone: func(_ uint64, turnID, _ string) {
				turnDone <- turnID
			},
		},
	})
	if err := core.StartLiveSession(context.Background()); err != nil {
		t.Fatalf("StartLiveSession: %v", err)
	}
	t.Cleanup(func() { core.StopSession(control.StopSourceLiveBarButton, "test_cleanup") })

	waitTurn := func(turnID string, wantCompleted uint64) {
		t.Helper()
		select {
		case got := <-turnDone:
			if got != turnID {
				t.Fatalf("expected turn %s done, got %s", turnID, got)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for turn %s completion", turnID)
		}
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			core.opMu.Lock()
			eng := core.activeEngine
			core.opMu.Unlock()
			if eng != nil && eng.BudgetSnapshot().ReservedInputTokens == 0 {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for turn %d completion", wantCompleted)
	}

	elems := []grounding.Element{
		{Role: "button", Name: "Export", Bounds: domain.Rect{X: 10, Y: 10, Width: 100, Height: 40}},
		{Role: "textfield", Name: "SecretAPIKey", Bounds: domain.Rect{X: 200, Y: 10, Width: 150, Height: 40}, Sensitive: true},
	}

	tid1, err := core.SubmitTextTurnWithCursor(context.Background(), "这个按钮干嘛的", domain.Point{}, domain.Point{X: 40, Y: 25}, elems)
	if err != nil {
		t.Fatalf("SubmitTextTurnWithCursor deictic: %v", err)
	}
	waitTurn(tid1, 1)
	if got := capProv.lastPrompt(); !strings.Contains(got, `button "Export"`) {
		t.Fatalf("expected cursor target enrichment, got %q", got)
	}

	tid2, err := core.SubmitTextTurnWithCursor(context.Background(), "帮我总结一下整个屏幕", domain.Point{}, domain.Point{X: 40, Y: 25}, elems)
	if err != nil {
		t.Fatalf("SubmitTextTurnWithCursor whole-page: %v", err)
	}
	waitTurn(tid2, 2)
	if got := capProv.lastPrompt(); !strings.Contains(got, "whole-screen overview") {
		t.Fatalf("expected whole-screen overview enrichment, got %q", got)
	}

	tid3, err := core.SubmitTextTurnWithCursor(context.Background(), "帮我总结一下整个屏幕", domain.Point{}, domain.Point{X: 250, Y: 25}, elems)
	if err != nil {
		t.Fatalf("SubmitTextTurnWithCursor sensitive: %v", err)
	}
	waitTurn(tid3, 3)
	if got := capProv.lastPrompt(); !strings.Contains(got, "redacted sensitive") || strings.Contains(got, "SecretAPIKey") {
		t.Fatalf("expected sensitive control redaction with zero leakage, got %q", got)
	}
}

func TestV051Batch2SanitizedSupportReportZeroLeakAndNoSymlink(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderCustom
	cfg.Provider.CustomBaseURL = "https://internal-secret-corp.example.net/v1"
	cfg.Provider.CustomModel = "private-secret-model-99"
	cfg.UI.Language = "en"

	rep := BuildSanitizedSupportReport(
		cfg,
		control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "denied"},
		2,
		func(sk config.SecretKey) bool { return sk == config.SecretKeyDoubaoAPIKey },
		[]string{"auth_failed", "raw_leak_sk-1234567890", "audio_idle_timeout", "https://secret.internal"},
	)
	rawBytes, err := FormatSupportReportJSON(rep)
	if err != nil {
		t.Fatalf("FormatSupportReportJSON: %v", err)
	}
	rawStr := string(rawBytes)
	for _, forbidden := range []string{
		"internal-secret-corp.example.net",
		"private-secret-model-99",
		"sk-1234567890",
		"https://secret.internal",
		"raw_leak",
	} {
		if strings.Contains(rawStr, forbidden) {
			t.Fatalf("ZERO-SECRET VIOLATION: support report leaked %q:\n%s", forbidden, rawStr)
		}
	}

	var parsed SanitizedSupportReport
	if err := json.Unmarshal(rawBytes, &parsed); err != nil {
		t.Fatalf("unmarshal sanitized report: %v", err)
	}
	if len(parsed.RecentErrorCodes) != 2 || parsed.RecentErrorCodes[0] != "auth_failed" || parsed.RecentErrorCodes[1] != "audio_idle_timeout" {
		t.Fatalf("expected allowlisted codes only, got %v", parsed.RecentErrorCodes)
	}
	if !parsed.ConfiguredKeySlots[string(config.SecretKeyDoubaoAPIKey)] || parsed.ConfiguredKeySlots[string(config.SecretKeyVolcArkAPIKey)] {
		t.Fatalf("unexpected ConfiguredKeySlots: %+v", parsed.ConfiguredKeySlots)
	}

	// Atomic 0600 export & symlink rejection.
	dir := t.TempDir()
	outPath := filepath.Join(dir, "support.json")
	if err := ExportSanitizedSupportReport(outPath, rep); err != nil {
		t.Fatalf("ExportSanitizedSupportReport: %v", err)
	}
	info, err := os.Stat(outPath)
	if err != nil {
		t.Fatalf("stat exported report: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}

	// Symlink target must be rejected fail-closed.
	if runtime.GOOS != "windows" {
		target := filepath.Join(dir, "real.txt")
		_ = os.WriteFile(target, []byte("keep"), 0o600)
		link := filepath.Join(dir, "link.json")
		if err := os.Symlink(target, link); err == nil {
			if err := ExportSanitizedSupportReport(link, rep); err == nil {
				t.Fatal("expected ExportSanitizedSupportReport to reject symlink target")
			}
			got, _ := os.ReadFile(target)
			if string(got) != "keep" {
				t.Fatalf("symlink target was modified: %q", string(got))
			}
		}
	}
}

type v051CapturePromptProvider struct {
	mu     sync.Mutex
	prompt atomic.Value
	events chan realtime.Event
	closed bool
}

func (p *v051CapturePromptProvider) Name() string { return "mock" }
func (p *v051CapturePromptProvider) Capabilities() realtime.ProviderCapabilities {
	return realtime.ProviderCapabilities{
		SupportsTextTurn: true,
	}
}
func (p *v051CapturePromptProvider) Connect(ctx context.Context, policy config.SessionPolicy) error {
	p.mu.Lock()
	p.events = make(chan realtime.Event, 16)
	p.closed = false
	p.mu.Unlock()
	return nil
}
func (p *v051CapturePromptProvider) SubmitTurn(ctx context.Context, in realtime.TurnInput) error {
	p.prompt.Store(in.Text)
	p.mu.Lock()
	ch := p.events
	closed := p.closed
	p.mu.Unlock()
	if ch != nil && !closed {
		ch <- realtime.Event{
			Kind:      realtime.EventTranscriptDone,
			SessionID: in.SessionID,
			Epoch:     in.Epoch,
			TurnID:    in.TurnID,
			Text:      "ok",
		}
		ch <- realtime.Event{
			Kind:      realtime.EventTurnComplete,
			SessionID: in.SessionID,
			Epoch:     in.Epoch,
			TurnID:    in.TurnID,
		}
	}
	return nil
}
func (p *v051CapturePromptProvider) CancelTurn(ctx context.Context, prevEpoch, newEpoch uint64) error {
	return nil
}
func (p *v051CapturePromptProvider) Events() <-chan realtime.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.events
}
func (p *v051CapturePromptProvider) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.events != nil && !p.closed {
		p.closed = true
		close(p.events)
	}
	return nil
}
func (p *v051CapturePromptProvider) lastPrompt() string {
	v, _ := p.prompt.Load().(string)
	return v
}
