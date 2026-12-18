package control

import (
	"sync"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
)

// StopMode separates interrupting the current reply from ending the sharing session
// or halting for safety (Decision 4 & ADR-0002 §3).
type StopMode string

const (
	// StopModeInterruptReply cancels the in-flight model reply and audio output while
	// keeping an active authorized sharing session alive in SessionPhasePaused.
	StopModeInterruptReply StopMode = "interrupt_reply"

	// StopModeEndSession terminates the sharing session cleanly into SessionPhaseStopped;
	// it MUST NOT auto-resume without explicit user restart.
	StopModeEndSession StopMode = "end_session"

	// StopModeSafetyPause halts screen, microphone, and model reply together upon sensitive
	// window entry, SecureInput, self-pollution, or permission loss into SessionPhaseStoppedForSafety.
	StopModeSafetyPause StopMode = "safety_pause"
)

// SessionPhase models the high-level session lifecycle owned by StopCoordinator.
type SessionPhase string

const (
	SessionPhaseIdle             SessionPhase = "idle"
	SessionPhaseActive           SessionPhase = "active"
	SessionPhasePaused           SessionPhase = "paused"
	SessionPhaseStopped          SessionPhase = "stopped"
	SessionPhaseStoppedForSafety SessionPhase = "stopped_for_safety"
)

// StopSource enumerates every authoritative stop/interrupt trigger across M1 and M1.5.
type StopSource string

const (
	StopSourceLiveBarButton     StopSource = "livebar_button"
	StopSourceGlobalHotkey      StopSource = "global_hotkey"
	StopSourceDoubleEsc         StopSource = "double_esc"
	StopSourceNewPTT            StopSource = "new_ptt_barge_in"
	StopSourceTrayInterrupt     StopSource = "tray_interrupt"
	StopSourceTrayQuit          StopSource = "tray_quit"
	StopSourceSensitiveWindow   StopSource = "sensitive_window"
	StopSourceSelfPollution     StopSource = "self_pollution"
	StopSourcePermissionRevoked StopSource = "permission_revoked"
	StopSourceDisconnect        StopSource = "disconnect"
	StopSourceBudgetExhausted   StopSource = "budget_exhausted"
	StopSourceHumanTakeover     StopSource = "human_takeover"
	StopSourceSettingsChange    StopSource = "settings_change"
	StopSourceDisplayTopology   StopSource = "display_topology"
	StopSourceIdleTimeout       StopSource = "idle_timeout"
)

// StopRequest is the single canonical command accepted by StopCoordinator.
type StopRequest struct {
	Source StopSource
	Mode   StopMode
	Reason domain.RevocationReason
	Detail string
	At     time.Time // Optional monotonic T0 timestamp; defaults to nowFn().
}

// StopReport records exact per-stage stop timings and resulting session state without PII.
type StopReport struct {
	PrevEpoch               uint64
	NewEpoch                uint64
	Source                  StopSource
	Mode                    StopMode
	ResultPhase             SessionPhase
	PlayedBeforeStop        time.Duration
	T0ToInputCut            time.Duration
	T0ToEpochRevoked        time.Duration
	T0ToAudioMute           time.Duration
	T0ToOverlayClear        time.Duration
	T0ToTotal               time.Duration
	ProviderCancelScheduled bool
}

// StopMetrics aggregates non-PII interruption counters for local telemetry and verification.
type StopMetrics struct {
	TotalStops             uint64
	EscInterruptCount      uint64
	SteeringInterruptCount uint64
	SafetyStopCount        uint64
	SessionEndCount        uint64
	LastReport             StopReport
}

// StopHooks binds the four cleanup pipelines orchestrated by StopCoordinator.
// All hooks are optional; local hooks are invoked strictly OUTSIDE stateMu so re-entrant calls
// to Phase(), Metrics(), or Stop() NEVER deadlock. CancelProvider runs asynchronously off the
// critical path so slow network transports can never delay local silence or overlay clear.
type StopHooks struct {
	// ReadPlayedDuration reads how much of the current reply was heard BEFORE resetting playback.
	ReadPlayedDuration func() time.Duration
	// CutInputs synchronously aborts active PTT mic capture and closes outbound media gates.
	CutInputs func(mode StopMode, newPhase SessionPhase)
	// MuteAudio synchronously silences playback and invalidates read-ahead buffers for newEpoch.
	MuteAudio func(newEpoch uint64)
	// ClearOverlay synchronously clears all annotations and stale captions for newEpoch.
	ClearOverlay func(newEpoch uint64)
	// CancelProvider sends an asynchronous protocol cancellation (e.g. response.cancel) off the critical path.
	CancelProvider func(prevEpoch, newEpoch uint64, mode StopMode)
}

// StopCoordinator is the sole authoritative four-pipeline interruption and session-stop
// orchestrator (Codex P0-10 + REA WP2).
type StopCoordinator struct {
	epochs *domain.EpochController
	state  *StateMachine
	bus    *EventBus
	nowFn  func() time.Time
	hooks  StopHooks

	stateMu          sync.Mutex
	phase            SessionPhase
	metrics          StopMetrics
	stopping         bool
	lastHandledEpoch uint64
	pendingReq       *StopRequest
	cancelChans      []chan struct{}
}

// NewStopCoordinator creates a StopCoordinator starting in SessionPhaseIdle.
// When bus is non-nil, its authoritative EpochController (and StateMachine if state is nil)
// are reused so StopCoordinator and EventBus can never diverge across split epoch authorities.
func NewStopCoordinator(epochs *domain.EpochController, state *StateMachine, bus *EventBus, hooks StopHooks, nowFn func() time.Time) *StopCoordinator {
	if bus != nil {
		if bus.Epochs() != nil {
			epochs = bus.Epochs()
		}
		if state == nil {
			state = bus.State()
		}
	}
	if epochs == nil {
		epochs = domain.NewEpochController()
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &StopCoordinator{
		epochs: epochs,
		state:  state,
		bus:    bus,
		nowFn:  nowFn,
		hooks:  hooks,
		phase:  SessionPhaseIdle,
	}
}

// Phase returns the current high-level session phase without blocking on running stop hooks.
func (c *StopCoordinator) Phase() SessionPhase {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.phase
}

// Metrics returns a snapshot of aggregated non-PII stop counters without blocking on hooks.
func (c *StopCoordinator) Metrics() StopMetrics {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.metrics
}

// StartSession transitions Idle / Stopped / StoppedForSafety / Paused explicitly into Active
// ONLY when expectedEpoch matches the current active epoch.
func (c *StopCoordinator) StartSession(expectedEpoch uint64) bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if expectedEpoch == 0 || !c.epochs.IsValid(expectedEpoch) {
		return false
	}
	c.phase = SessionPhaseActive
	return true
}

// ResumeFromPause transitions ONLY from SessionPhasePaused back to SessionPhaseActive for
// the current valid epoch. Idle, Stopped, and StoppedForSafety MUST use explicit StartSession
// and NEVER auto-resume via ResumeFromPause.
func (c *StopCoordinator) ResumeFromPause(expectedEpoch uint64) bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.phase != SessionPhasePaused {
		return false
	}
	if expectedEpoch == 0 || !c.epochs.IsValid(expectedEpoch) {
		return false
	}
	c.phase = SessionPhaseActive
	return true
}

// Stop executes the deterministic four-pipeline interruption sequence with zero re-entrancy deadlock:
//   - Hooks run strictly OUTSIDE stateMu so callbacks invoking Phase(), Metrics(), or Stop()
//     never deadlock.
//   - If Stop() is called concurrently or re-entrantly while another Stop() is mid-pipeline,
//     it immediately applies monotonic epoch revocation + phase escalation under stateMu and
//     coalesces its request for the active runner to drain, returning an accurate StopReport
//     without blocking.
func (c *StopCoordinator) Stop(req StopRequest) StopReport {
	t0 := req.At
	if t0.IsZero() {
		t0 = c.nowFn()
	}
	req.At = t0
	req.Mode = resolveEffectiveStopMode(req.Mode, req.Source)
	req.Reason = normalizeRevocationReason(req.Reason, req.Source, req.Mode)

	c.stateMu.Lock()
	if c.stopping {
		// Re-entrant or concurrent Stop while pipeline is active: immediately advance phase/epoch
		// atomically and coalesce cleanup so we NEVER deadlock even if invoked inside a hook.
		nextPhase := targetPhaseForStop(c.phase, req.Mode)
		c.phase = nextPhase
		ev := c.epochs.Revoke(req.Reason, req.Detail)
		if ev.NewEpoch > c.lastHandledEpoch {
			c.lastHandledEpoch = ev.NewEpoch
		}
		if c.state != nil {
			c.state.OnEpochRevoked(ev.NewEpoch)
		}
		if c.bus != nil {
			c.bus.Frames().ClearIf(func(cur domain.ObservationSnapshot) bool {
				return cur.Epoch < ev.NewEpoch
			})
			c.bus.DrainStaleAudio()
		}
		c.coalescePendingLocked(req)
		rep := StopReport{
			PrevEpoch:        ev.OldEpoch,
			NewEpoch:         ev.NewEpoch,
			Source:           req.Source,
			Mode:             req.Mode,
			ResultPhase:      nextPhase,
			T0ToEpochRevoked: nonNegDuration(c.nowFn().Sub(t0)),
			T0ToTotal:        nonNegDuration(c.nowFn().Sub(t0)),
		}
		c.recordMetricsLocked(rep)
		c.stateMu.Unlock()
		return rep
	}
	c.stopping = true
	c.stateMu.Unlock()

	var firstReport StopReport
	first := true
	cur := req
	for {
		rep := c.executeStopOnce(cur, first)
		if first {
			firstReport = rep
			first = false
		}
		c.stateMu.Lock()
		if c.pendingReq == nil {
			c.stopping = false
			c.stateMu.Unlock()
			return firstReport
		}
		cur = *c.pendingReq
		c.pendingReq = nil
		c.stateMu.Unlock()
	}
}

func (c *StopCoordinator) executeStopOnce(req StopRequest, recordMetrics bool) StopReport {
	t0 := req.At
	mode := req.Mode
	reason := req.Reason

	// Publish escalated phase immediately before running lock-free hooks so Phase() never
	// transiently reports Active while synchronous stop hooks are executing (Codex P0-02).
	c.stateMu.Lock()
	c.phase = targetPhaseForStop(c.phase, mode)
	nextPhase := c.phase
	c.stateMu.Unlock()

	// Step 1: Capture heard playback duration BEFORE resetting player state (lock-free).
	var playedBefore time.Duration
	if c.hooks.ReadPlayedDuration != nil {
		if d := c.hooks.ReadPlayedDuration(); d > 0 {
			playedBefore = d
		}
	}

	// Step 2: Synchronously close input & outbound gates (lock-free; never commits PTT).
	if c.hooks.CutInputs != nil {
		c.hooks.CutInputs(mode, nextPhase)
	}
	tInputCut := nonNegDuration(c.nowFn().Sub(t0))

	// Step 3: Atomically advance execution epoch and record lastHandledEpoch in the same
	// critical section (zero callbacks under lock), then finalize bus/state cleanup lock-free.
	c.stateMu.Lock()
	ev := c.epochs.Revoke(reason, req.Detail)
	if ev.NewEpoch > c.lastHandledEpoch {
		c.lastHandledEpoch = ev.NewEpoch
	}
	c.phase = targetPhaseForStop(c.phase, mode)
	finalPhase := c.phase
	c.stateMu.Unlock()

	if c.bus != nil {
		c.bus.FinalizeEmergencyStop(ev, reason, req.Detail)
		if c.state != nil && c.state != c.bus.State() {
			c.state.OnEpochRevoked(ev.NewEpoch)
		}
	} else if c.state != nil {
		c.state.OnEpochRevoked(ev.NewEpoch)
	}
	tEpochRevoked := nonNegDuration(c.nowFn().Sub(t0))

	// Step 4a: Synchronously silence audio output & discard read-ahead buffers (lock-free).
	if c.hooks.MuteAudio != nil {
		c.hooks.MuteAudio(ev.NewEpoch)
	}
	tAudioMute := nonNegDuration(c.nowFn().Sub(t0))

	// Step 4b: Synchronously clear all overlays and stale captions (lock-free).
	if c.hooks.ClearOverlay != nil {
		c.hooks.ClearOverlay(ev.NewEpoch)
	}
	tOverlayClear := nonNegDuration(c.nowFn().Sub(t0))

	// Step 5: Schedule asynchronous provider cancellation off the local critical path,
	// tracked via per-task completion channel (safe against concurrent WaitAsyncCancels).
	scheduled := false
	if c.hooks.CancelProvider != nil {
		scheduled = true
		cancelFn := c.hooks.CancelProvider
		prevEp := ev.OldEpoch
		newEp := ev.NewEpoch
		doneCh := make(chan struct{})
		c.stateMu.Lock()
		c.cancelChans = append(c.cancelChans, doneCh)
		c.stateMu.Unlock()
		go func() {
			defer func() {
				close(doneCh)
				c.removeCancelChan(doneCh)
			}()
			cancelFn(prevEp, newEp, mode)
		}()
	}

	tTotal := nonNegDuration(c.nowFn().Sub(t0))
	rep := StopReport{
		PrevEpoch:               ev.OldEpoch,
		NewEpoch:                ev.NewEpoch,
		Source:                  req.Source,
		Mode:                    mode,
		ResultPhase:             finalPhase,
		PlayedBeforeStop:        playedBefore,
		T0ToInputCut:            tInputCut,
		T0ToEpochRevoked:        tEpochRevoked,
		T0ToAudioMute:           tAudioMute,
		T0ToOverlayClear:        tOverlayClear,
		T0ToTotal:               tTotal,
		ProviderCancelScheduled: scheduled,
	}

	if recordMetrics {
		c.stateMu.Lock()
		c.recordMetricsLocked(rep)
		c.stateMu.Unlock()
	}
	return rep
}

func (c *StopCoordinator) coalescePendingLocked(req StopRequest) {
	if c.pendingReq == nil {
		cp := req
		c.pendingReq = &cp
		return
	}
	if stopModeSeverity(req.Mode) >= stopModeSeverity(c.pendingReq.Mode) {
		cp := req
		c.pendingReq = &cp
	}
}

func (c *StopCoordinator) recordMetricsLocked(rep StopReport) {
	c.metrics.TotalStops++
	if rep.Source == StopSourceDoubleEsc {
		c.metrics.EscInterruptCount++
	}
	if rep.Source == StopSourceNewPTT {
		c.metrics.SteeringInterruptCount++
	}
	if rep.Mode == StopModeSafetyPause {
		c.metrics.SafetyStopCount++
	}
	if rep.Mode == StopModeEndSession {
		c.metrics.SessionEndCount++
	}
	c.metrics.LastReport = rep
}

func (c *StopCoordinator) removeCancelChan(target chan struct{}) {
	c.stateMu.Lock()
	for i, ch := range c.cancelChans {
		if ch == target {
			last := len(c.cancelChans) - 1
			c.cancelChans[i] = c.cancelChans[last]
			c.cancelChans[last] = nil
			c.cancelChans = c.cancelChans[:last]
			break
		}
	}
	c.stateMu.Unlock()
}

// SyncExternalRevocation idempotently aligns StopCoordinator state and executes the four
// local/async cleanup pipelines when an external caller revoked the shared EpochController
// directly (without recursively invoking epochs.Revoke again). Events already originated by
// StopCoordinator.Stop() are ignored cleanly.
func (c *StopCoordinator) SyncExternalRevocation(ev domain.EpochEvent, src StopSource, mode StopMode) (StopReport, bool) {
	if ev.NewEpoch == 0 {
		return StopReport{}, false
	}
	effMode := resolveEffectiveStopMode(mode, src)
	t0 := c.nowFn()

	c.stateMu.Lock()
	if ev.NewEpoch <= c.lastHandledEpoch {
		c.stateMu.Unlock()
		return StopReport{}, false
	}
	c.lastHandledEpoch = ev.NewEpoch
	c.phase = targetPhaseForStop(c.phase, effMode)
	finalPhase := c.phase
	c.stateMu.Unlock()

	if c.state != nil {
		c.state.OnEpochRevoked(ev.NewEpoch)
	}
	if c.bus != nil {
		c.bus.Frames().ClearIf(func(cur domain.ObservationSnapshot) bool {
			return cur.Epoch < ev.NewEpoch
		})
		c.bus.DrainStaleAudio()
	}

	var playedBefore time.Duration
	if c.hooks.ReadPlayedDuration != nil {
		if d := c.hooks.ReadPlayedDuration(); d > 0 {
			playedBefore = d
		}
	}
	if c.hooks.CutInputs != nil {
		c.hooks.CutInputs(effMode, finalPhase)
	}
	tInputCut := nonNegDuration(c.nowFn().Sub(t0))

	if c.hooks.MuteAudio != nil {
		c.hooks.MuteAudio(ev.NewEpoch)
	}
	tAudioMute := nonNegDuration(c.nowFn().Sub(t0))

	if c.hooks.ClearOverlay != nil {
		c.hooks.ClearOverlay(ev.NewEpoch)
	}
	tOverlayClear := nonNegDuration(c.nowFn().Sub(t0))

	scheduled := false
	if c.hooks.CancelProvider != nil {
		scheduled = true
		cancelFn := c.hooks.CancelProvider
		prevEp := ev.OldEpoch
		newEp := ev.NewEpoch
		doneCh := make(chan struct{})
		c.stateMu.Lock()
		c.cancelChans = append(c.cancelChans, doneCh)
		c.stateMu.Unlock()
		go func() {
			defer func() {
				close(doneCh)
				c.removeCancelChan(doneCh)
			}()
			cancelFn(prevEp, newEp, effMode)
		}()
	}

	rep := StopReport{
		PrevEpoch:               ev.OldEpoch,
		NewEpoch:                ev.NewEpoch,
		Source:                  src,
		Mode:                    effMode,
		ResultPhase:             finalPhase,
		PlayedBeforeStop:        playedBefore,
		T0ToInputCut:            tInputCut,
		T0ToEpochRevoked:        0,
		T0ToAudioMute:           tAudioMute,
		T0ToOverlayClear:        tOverlayClear,
		T0ToTotal:               nonNegDuration(c.nowFn().Sub(t0)),
		ProviderCancelScheduled: scheduled,
	}
	c.stateMu.Lock()
	c.recordMetricsLocked(rep)
	c.stateMu.Unlock()
	return rep, true
}

// WaitAsyncCancels waits for all currently scheduled asynchronous provider-cancel goroutines
// to complete without WaitGroup reuse hazards under concurrent Stop() calls.
func (c *StopCoordinator) WaitAsyncCancels() {
	for {
		c.stateMu.Lock()
		if len(c.cancelChans) == 0 {
			c.stateMu.Unlock()
			return
		}
		snapshot := make([]chan struct{}, len(c.cancelChans))
		copy(snapshot, c.cancelChans)
		c.stateMu.Unlock()
		for _, ch := range snapshot {
			<-ch
		}
	}
}

func stopModeSeverity(m StopMode) int {
	switch m {
	case StopModeSafetyPause:
		return 3
	case StopModeEndSession:
		return 2
	case StopModeInterruptReply:
		return 1
	default:
		return 2
	}
}

// resolveEffectiveStopMode enforces mandatory safety-source precedence so a caller passing
// StopModeInterruptReply for a safety/permission/takeover trigger can NEVER produce a resumable Paused state.
func resolveEffectiveStopMode(requested StopMode, src StopSource) StopMode {
	var minMode StopMode
	switch src {
	case StopSourceSensitiveWindow, StopSourceSelfPollution, StopSourcePermissionRevoked, StopSourceHumanTakeover:
		minMode = StopModeSafetyPause
	case StopSourceTrayQuit, StopSourceBudgetExhausted, StopSourceDisconnect, StopSourceSettingsChange, StopSourceDisplayTopology, StopSourceIdleTimeout:
		minMode = StopModeEndSession
	case StopSourceNewPTT, StopSourceTrayInterrupt:
		minMode = StopModeInterruptReply
	default:
		minMode = ""
	}

	eff := requested
	switch eff {
	case StopModeInterruptReply, StopModeEndSession, StopModeSafetyPause:
	default:
		if minMode != "" {
			eff = minMode
		} else {
			eff = StopModeEndSession
		}
	}
	if minMode != "" && stopModeSeverity(minMode) > stopModeSeverity(eff) {
		return minMode
	}
	return eff
}

func normalizeRevocationReason(r domain.RevocationReason, src StopSource, mode StopMode) domain.RevocationReason {
	if r != "" {
		return r
	}
	switch src {
	case StopSourceDoubleEsc:
		if mode == StopModeInterruptReply {
			return domain.RevokeEscPause
		}
		return domain.RevokeEscTerminate
	case StopSourceSensitiveWindow:
		return domain.RevokeSensitiveWindow
	case StopSourceSelfPollution:
		return domain.RevokeSelfPollution
	case StopSourcePermissionRevoked:
		return domain.RevokePermissionLost
	case StopSourceDisconnect:
		return domain.RevokeModelReconnect
	case StopSourceTrayQuit:
		return domain.RevokeAppShutdownUpdate
	case StopSourceBudgetExhausted:
		return domain.RevokeBudgetExhausted
	case StopSourceHumanTakeover:
		return domain.RevokeHumanTakeover
	default:
		if mode == StopModeInterruptReply {
			return domain.RevokeEscPause
		}
		return domain.RevokeEscTerminate
	}
}

// targetPhaseForStop enforces monotonic stop severity and prevents Idle -> Paused escalation
// (so ResumeFromPause can NEVER activate a session that never passed StartSession).
func targetPhaseForStop(current SessionPhase, mode StopMode) SessionPhase {
	switch mode {
	case StopModeSafetyPause:
		return SessionPhaseStoppedForSafety
	case StopModeEndSession:
		if current == SessionPhaseStoppedForSafety {
			return SessionPhaseStoppedForSafety
		}
		return SessionPhaseStopped
	case StopModeInterruptReply:
		switch current {
		case SessionPhaseActive:
			return SessionPhasePaused
		case SessionPhasePaused, SessionPhaseIdle, SessionPhaseStopped, SessionPhaseStoppedForSafety:
			return current
		default:
			return SessionPhaseStopped
		}
	default:
		return SessionPhaseStopped
	}
}

func nonNegDuration(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	return d
}
