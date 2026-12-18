package ui

import (
	"context"
	"encoding/binary"
	"math"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
	"github.com/web-casa/divemakeup/internal/engine/tutor"
	"github.com/web-casa/divemakeup/internal/media"
)

func v051ToneFrame(amp float64) []byte {
	out := make([]byte, 320*2)
	for i := 0; i < 320; i++ {
		v := int16(amp * 32767.0 * math.Sin(2*math.Pi*440*float64(i)/16000.0))
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(v))
	}
	return out
}

func newV051Batch4HandsFreeCore(t *testing.T, nowPtr *time.Time, mu *sync.Mutex, prov realtime.Provider) (*SessionCore, *media.PlaybackClock) {
	t.Helper()
	dir := t.TempDir()
	cfgStore, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderMock
	cfg.Audio.MicEnabled = true
	cfg.Audio.HandsFreeEnabled = true
	cfg.Audio.OutputRoute = config.AudioRouteSpeaker
	sleepS := 60
	hardM := 10
	preMS := 100
	cfg.Budget.IdleSleepSeconds = &sleepS
	cfg.Budget.IdleTimeoutMinutes = &hardM
	cfg.Audio.PreRollMillis = &preMS
	cfg.Share.DefaultShareMode = domain.ShareDisabled
	if err := cfgStore.Save(cfg); err != nil {
		t.Fatalf("Save config: %v", err)
	}
	onbStore, err := config.NewOnboardingStore(filepath.Join(dir, "onboarding.json"))
	if err != nil {
		t.Fatalf("NewOnboardingStore: %v", err)
	}
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return *nowPtr
	}
	clk := media.NewPlaybackClock(1, 0, 180*time.Millisecond, nowFn)
	core := NewSessionCore(SessionCoreOptions{
		ConfigStore:     cfgStore,
		OnboardingStore: onbStore,
		Secrets:         newFakeSecretStore(),
		Mic:             &fakeMic{},
		PlaybackClock:   clk,
		Permissions:     fakePermInspector{snap: control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"}},
		ProviderBuilder: func(policy config.SessionPolicy, secrets config.SecretReader, budget *control.SessionBudget) (realtime.Provider, error) {
			return prov, nil
		},
		NowFn: nowFn,
	})
	if err := core.StartLiveSession(context.Background()); err != nil {
		t.Fatalf("StartLiveSession: %v", err)
	}
	t.Cleanup(func() { core.Close() })
	return core, clk
}

func TestV051Batch4UnifiedMicArbiterSafetyStopIdleSleepAndBargeInCarryover(t *testing.T) {
	var clkMu sync.Mutex
	now := time.Now()
	prov := &v051CapturePromptProvider{}
	core, clk := newV051Batch4HandsFreeCore(t, &now, &clkMu, prov)

	// 1. Start production Hands-Free consumer & verify unified MicArbiter rejects concurrent PTT.
	framesCh := make(chan tutor.AudioFrame, 16)
	if _, err := core.StartHandsFreeConsumer(context.Background(), framesCh); err != nil {
		t.Fatalf("StartHandsFreeConsumer: %v", err)
	}
	if _, err := core.BeginPTT(PTTSourceLiveBar); err != ErrPTTLeaseConflict {
		t.Fatalf("expected ErrPTTLeaseConflict while Hands-Free lease active, got %v", err)
	}

	// 2. Privacy pause blocks Hands-Free frames fail-closed.
	core.SetPrivacyPaused(true)
	core.opMu.Lock()
	ep := core.activeEngine.CurrentEpoch()
	core.opMu.Unlock()
	if dec, _, _ := core.FeedHandsFreeFrame(context.Background(), ep, v051ToneFrame(0.35)); !dec.Suppressed {
		t.Fatal("expected FeedHandsFreeFrame suppressed while privacyPaused=true")
	}
	core.SetPrivacyPaused(false)

	// 3. BargeInCarryover during speaker playback: interrupts reply, advances legal rep.NewEpoch,
	// and retains triggering near-end frame under the new epoch!
	clk.OnAudioQueued(ep, 24000, 24000) // simulate active speaker playback
	loud := v051ToneFrame(0.45)
	var bargeDec media.EchoGateDecision
	for i := 0; i < 4; i++ {
		bargeDec, _, _ = core.FeedHandsFreeFrame(context.Background(), ep, loud)
		if bargeDec.BargeInOverride {
			break
		}
	}
	if !bargeDec.BargeInOverride {
		t.Fatal("expected high-energy near-end speech to trigger BargeInOverride during playback")
	}
	core.opMu.Lock()
	newEp := core.activeEngine.CurrentEpoch()
	core.opMu.Unlock()
	if newEp <= ep {
		t.Fatalf("expected epoch to advance on BargeInOverride (%d -> %d)", ep, newEp)
	}
	core.hfMu.Lock()
	carryCount := len(core.hfFrames)
	var carryEp uint64
	if carryCount > 0 {
		carryEp = core.hfFrames[0].Epoch
	}
	core.hfMu.Unlock()
	if carryCount != 1 || carryEp != newEp {
		t.Fatalf("expected BargeInCarryover to retain 1 triggering frame at legal newEpoch=%d, got count=%d epoch=%d", newEp, carryCount, carryEp)
	}

	// 4. Two-tier Idle Power State:
	//    - Advance +65s -> Tier 1 enters VoiceSleeping!
	clk.OnStop(newEp, 0)
	clkMu.Lock()
	now = now.Add(65 * time.Second)
	curNow := now
	clkMu.Unlock()
	slept, timedOut := core.CheckIdlePowerState(curNow)
	if !slept || timedOut || core.VoicePowerState() != media.VoiceSleeping {
		t.Fatalf("expected Tier 1 VoiceSleeping at +65s, got slept=%v timedOut=%v state=%v", slept, timedOut, core.VoicePowerState())
	}
	// Short noise burst (2 frames) while sleeping stays asleep with zero wake.
	for i := 0; i < 2; i++ {
		if dec, _, _ := core.FeedHandsFreeFrame(context.Background(), newEp, loud); !dec.Suppressed {
			t.Fatal("expected short noise burst while sleeping to stay suppressed")
		}
	}
	// Advance to +11m -> Tier 2 hard idle timeout terminates session cleanly & revokes HandsFree lease!
	clkMu.Lock()
	now = now.Add(10 * time.Minute)
	curNow = now
	clkMu.Unlock()
	_, timedOut = core.CheckIdlePowerState(curNow)
	if !timedOut {
		t.Fatal("expected Tier 2 hard idle timeout at +11m")
	}
	// Verify consumer loop exited cleanly (Close/Wait does not hang) and lease was revoked.
	core.hfLoopWg.Wait()
	core.pttMu.Lock()
	leaseActive := core.pttLease.Active
	core.pttMu.Unlock()
	if leaseActive {
		t.Fatal("expected HandsFree MicLease revoked after idle timeout StopSession")
	}
}

func TestV051Batch4InternalTutorSafetyStopSynchronouslyRevokesMicLease(t *testing.T) {
	var clkMu sync.Mutex
	now := time.Now()
	prov := &v051CapturePromptProvider{}
	core, _ := newV051Batch4HandsFreeCore(t, &now, &clkMu, prov)

	framesCh := make(chan tutor.AudioFrame, 4)
	if _, err := core.StartHandsFreeConsumer(context.Background(), framesCh); err != nil {
		t.Fatalf("StartHandsFreeConsumer: %v", err)
	}

	// Trigger SafetyStop DIRECTLY on TutorEngine (simulating internal budget exhaustion / disconnect),
	// bypassing SessionCore.StopSession — OnCutInputs MUST synchronously revoke MicLease!
	core.opMu.Lock()
	eng := core.activeEngine
	core.opMu.Unlock()
	eng.SafetyStop(control.StopSourceBudgetExhausted, "internal budget stop")

	core.pttMu.Lock()
	active := core.pttLease.Active
	core.pttMu.Unlock()
	if active {
		t.Fatal("Codex P0-1 REGRESSION: internal TutorEngine SafetyStop did not synchronously revoke MicLease")
	}
	core.hfLoopWg.Wait()
}

type v051MuteHintProvider struct {
	v051CapturePromptProvider
	muteMu    sync.Mutex
	muteHints []bool
}

func (p *v051MuteHintProvider) Capabilities() realtime.ProviderCapabilities {
	return realtime.ProviderCapabilities{
		SupportsTextTurn:   true,
		SupportsAudioInput: true,
		SupportsMuteHint:   true,
	}
}

func (p *v051MuteHintProvider) SendMuteHint(_ context.Context, muted bool) error {
	p.muteMu.Lock()
	p.muteHints = append(p.muteHints, muted)
	p.muteMu.Unlock()
	return nil
}

func (p *v051MuteHintProvider) hints() []bool {
	p.muteMu.Lock()
	defer p.muteMu.Unlock()
	return append([]bool(nil), p.muteHints...)
}

func TestV051Batch4ScheduledIdleWatcherAndDoubaoMuteHints(t *testing.T) {
	var clkMu sync.Mutex
	now := time.Now()
	prov := &v051MuteHintProvider{}
	dir := t.TempDir()
	cfgStore, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderMock
	cfg.Audio.MicEnabled = true
	cfg.Audio.HandsFreeEnabled = false // PTT mode: starts muted -> BeginPTT unmutes -> AbortPTT re-mutes
	sleepS := 30
	hardM := 1
	cfg.Budget.IdleSleepSeconds = &sleepS
	cfg.Budget.IdleTimeoutMinutes = &hardM
	cfg.Share.DefaultShareMode = domain.ShareDisabled
	if err := cfgStore.Save(cfg); err != nil {
		t.Fatalf("Save config: %v", err)
	}
	onbStore, err := config.NewOnboardingStore(filepath.Join(dir, "onboarding.json"))
	if err != nil {
		t.Fatalf("NewOnboardingStore: %v", err)
	}
	nowFn := func() time.Time {
		clkMu.Lock()
		defer clkMu.Unlock()
		return now
	}
	core := NewSessionCore(SessionCoreOptions{
		ConfigStore:       cfgStore,
		OnboardingStore:   onbStore,
		Secrets:           newFakeSecretStore(),
		Mic:               &fakeMic{},
		Permissions:       fakePermInspector{snap: control.PermissionSnapshot{ScreenRecording: "granted", Microphone: "granted"}},
		IdleCheckInterval: 10 * time.Millisecond,
		ProviderBuilder: func(policy config.SessionPolicy, secrets config.SecretReader, budget *control.SessionBudget) (realtime.Provider, error) {
			return prov, nil
		},
		NowFn: nowFn,
	})
	if err := core.StartLiveSession(context.Background()); err != nil {
		t.Fatalf("StartLiveSession: %v", err)
	}
	t.Cleanup(func() { core.Close() })

	// 1. Verify PTT lifecycle emits [muted=true (startup), muted=false (BeginPTT), muted=true (AbortPTT)].
	if _, err := core.BeginPTT(PTTSourceLiveBar); err != nil {
		t.Fatalf("BeginPTT: %v", err)
	}
	core.AbortPTT(PTTSourceLiveBar, 0, false)
	hints := prov.hints()
	if len(hints) < 3 || hints[0] != true || hints[1] != false || hints[2] != true {
		t.Fatalf("expected mute-hint sequence [true, false, true], got %v", hints)
	}

	// 2. Advance virtual clock past 1m WITHOUT calling CheckIdlePowerState manually:
	// the scheduled background idle watcher MUST automatically stop the session!
	clkMu.Lock()
	now = now.Add(90 * time.Second)
	clkMu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		core.opMu.Lock()
		eng := core.activeEngine
		core.opMu.Unlock()
		if eng == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("scheduled background idle watcher failed to automatically stop idle session")
}
