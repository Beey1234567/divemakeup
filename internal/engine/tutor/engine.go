// Package tutor implements Dive Makeup's pure-Go, zero-MyGo real-time read-only Tutor engine.
// It coordinates frozen SessionPolicy, StopCoordinator, SessionBudget, SentFrameRegistry,
// untrusted annotation validation, exact per-display overlay projection, and provider streaming.
package tutor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/decision"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/dsl"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

const (
	defaultCancelTimeout      = 2 * time.Second
	defaultDecisionTimeout    = 1500 * time.Millisecond
	defaultMicSampleRateHz    = 16000
	defaultAudioBytesPerSec   = defaultMicSampleRateHz * 2 // 16 kHz mono PCM16LE
	callbackQueueSize         = 128
	maxAnisotropicScaleRatio  = 1.05
	maxPendingReservations    = 16
	defaultEstTurnOutTokens   = int64(512)
	defaultEstTurnImageTokens = int64(1024)
)

var (
	// ErrEngineAlreadyStarted reports a duplicate Start() call on a starting or running engine.
	ErrEngineAlreadyStarted = errors.New("tutor: engine already started")

	// ErrEngineClosed reports an operation attempted after Close().
	ErrEngineClosed = errors.New("tutor: engine is closed")

	// ErrSessionRevokedDuringStart reports that a stop or safety revocation occurred while Connect() was in flight.
	ErrSessionRevokedDuringStart = errors.New("tutor: session revoked while starting")

	// ErrSessionNotActive reports a SubmitTurn call when the session is Idle, Stopped, or StoppedForSafety.
	ErrSessionNotActive = errors.New("tutor: session is not active")

	// ErrTurnInProgress reports a SubmitTurn call while an earlier turn is still active; call InterruptReply first.
	ErrTurnInProgress = errors.New("tutor: previous turn still active; interrupt before starting new turn")

	// ErrEmptyTurn reports a turn with neither text nor audio input.
	ErrEmptyTurn = errors.New("tutor: turn requires text or audio input")

	// ErrScreenSharingDisabled reports an observation attached while frozen policy forbids screen sharing.
	ErrScreenSharingDisabled = errors.New("tutor: screen sharing is disabled by frozen session policy")

	// ErrImageNotSupported reports an observation attached for a provider that does not declare image capability.
	ErrImageNotSupported = errors.New("tutor: provider does not support on-demand turn images")

	// ErrObservationTooLarge reports a JPEG exceeding policy MaxJPEGBytes or provider MaxImageBase64Bytes.
	ErrObservationTooLarge = errors.New("tutor: observation JPEG exceeds size or base64 budget")

	// ErrInvalidObservationPayload reports an empty, unreadable, or dimension-mismatched JPEG payload.
	ErrInvalidObservationPayload = errors.New("tutor: invalid observation JPEG payload or dimensions")

	// ErrMicNotAllowed reports audio attached while frozen policy forbids microphone input.
	ErrMicNotAllowed = errors.New("tutor: microphone input is disabled by frozen session policy")

	// ErrAudioInputNotSupported reports audio frames submitted to a provider that declares SupportsAudioInput=false (Astra R07).
	ErrAudioInputNotSupported = errors.New("tutor: provider does not support audio input; use text input")

	// ErrSelfPollutedObservation reports an observation flagged as containing own overlay pixels.
	ErrSelfPollutedObservation = errors.New("tutor: self-polluted observation blocked")

	// ErrSensitiveObservation reports an observation containing a sensitive or SecureInput foreground/modal window.
	ErrSensitiveObservation = errors.New("tutor: sensitive or secure-input observation blocked")

	// ErrExclusionUnverified reports a physical screen upload attempted without verified exclusion health.
	ErrExclusionUnverified = errors.New("tutor: exclusion health unverified; physical upload blocked")

	// ErrUnauthorizedDisplay reports an observation tile outside the frozen policy display allowlist.
	ErrUnauthorizedDisplay = errors.New("tutor: observation contains display outside frozen session policy")

	// ErrStaleTurnEpoch reports a turn observation or audio frame with missing/mismatched provenance or revoked epoch.
	ErrStaleTurnEpoch = errors.New("tutor: turn provenance missing, mismatched, or revoked")

	// ErrProviderMismatch reports a Provider whose Name() disagrees with the frozen SessionPolicy provider.
	ErrProviderMismatch = errors.New("tutor: provider identity does not match frozen session policy")
)

// ObservationSource explicitly distinguishes physical OS screen capture from the offline synthetic sandbox.
// The zero value (SourcePhysicalCapture) fails closed and requires verified ExclusionHealth.
type ObservationSource uint8

const (
	SourcePhysicalCapture ObservationSource = iota
	SourceOfflineSandbox
)

// AudioFrame binds captured microphone PCM16LE bytes to their immutable capture-time session and epoch
// provenance so stale queued audio can NEVER be relabeled under a fresh epoch (Codex P0-03).
type AudioFrame struct {
	SessionID string
	Epoch     uint64
	PCM16     []byte
}

// ExclusionHealthGate abstracts privacy.ExclusionHealthMachine so TutorEngine enforces fail-closed
// capture-exclusion verification before physical screen uploads while remaining decoupled.
type ExclusionHealthGate interface {
	CanUpload() bool
}

// DecisionGate abstracts L0/L1 tiered decision routing (e.g. *decision.Router) so TutorEngine
// executes configured screen-state / risk checks on live observations while remaining pure-Go (Astra R04).
type DecisionGate interface {
	Decide(ctx context.Context, obs *domain.ObservationSnapshot, questions []decision.Question) (map[string]decision.Answer, error)
}

// OverlayGeometry describes one active display's MyGo Overlay window in local DIP space.
type OverlayGeometry struct {
	DisplayID        string
	LogicalSize      domain.Size
	OverlayInset     domain.Point
	GeometryRevision uint64
}

// OverlayBatchItem pairs one validated, OverlayLocal-projected annotation command with its target display.
type OverlayBatchItem struct {
	DisplayID string
	Command   dsl.AnnotationCommand
}

// OverlaySink decouples pure-Go TutorEngine from MyGo UI windows (ADR-0002 Zero-MyGo core).
// ApplyBatch commits an entire annotation batch atomically under (epoch, expectedDisplayRev, expectedTargetRev).
type OverlaySink interface {
	DisplayOverlayGeometry(displayID string) (OverlayGeometry, bool)
	ApplyBatch(epoch, expectedDisplayRev, expectedTargetRev uint64, items []OverlayBatchItem) error
	ClearAll(newEpoch uint64)
}

// AudioSink decouples pure-Go TutorEngine from MyGo StreamingPlayer (ADR-0002 Zero-MyGo core).
type AudioSink interface {
	BeginTurn(epoch uint64) error
	PushPCM16(epoch uint64, pcm16 []byte) error
	FinishTurn(epoch uint64)
	Interrupt(newEpoch uint64) error
	PlayedDuration() time.Duration
}

// RevisionSource supplies live display topology and active target window revisions so
// stale annotations degrade safely to speech/text instead of misdrawing.
type RevisionSource interface {
	CurrentRevisions() (displayRev, targetRev uint64)
}

// DegradedNotice reports a non-fatal annotation rejection or stale-geometry degradation
// without leaking any raw screen pixels, window titles, or user secrets.
type DegradedNotice struct {
	Epoch         uint64
	TurnID        string
	ObservationID string
	Code          string
	Detail        string
}

// Callbacks receives pure-Go runtime notifications from TutorEngine on a dedicated sequential
// callback dispatcher goroutine so invoking Close() inside any callback NEVER self-deadlocks.
// Callers bridging to MyGo UI MUST marshal any ui.Signal writes onto the UI thread via ui.Context.Post.
type Callbacks struct {
	OnTranscriptDelta func(epoch uint64, turnID, delta string)
	OnTranscriptDone  func(epoch uint64, turnID, fullText string)
	OnUserTranscript  func(epoch uint64, turnID, text string)
	OnTurnComplete    func(epoch uint64, turnID string)
	OnDegradedNotice  func(notice DegradedNotice)
	OnWarning         func(reasonCode, detail string)
	OnError           func(err error)
	OnStopReport      func(rep control.StopReport)
	OnCutInputs       func(mode control.StopMode, newPhase control.SessionPhase)
}

// Options configures a TutorEngine instance.
type Options struct {
	Policy          config.SessionPolicy
	Provider        realtime.Provider
	Epochs          *domain.EpochController
	State           *control.StateMachine
	Bus             *control.EventBus
	Budget          *control.SessionBudget
	Overlay         OverlaySink
	Audio           AudioSink
	Revisions       RevisionSource
	ExclusionHealth ExclusionHealthGate
	Decider         DecisionGate
	Callbacks       Callbacks
	MaxSentFrames   int
	CancelTimeout   time.Duration
	NowFn           func() time.Time
}

// TurnRequest packages one user-initiated Tutor turn with explicit capture-time provenance.
type TurnRequest struct {
	Text              string
	AudioFrames       []AudioFrame
	Observation       *domain.ObservationSnapshot
	ObservationSource ObservationSource
}

// EngineMetrics exposes non-PII counters for local telemetry and vertical-slice verification.
type EngineMetrics struct {
	TurnsSubmitted      uint64
	AnnotationsApplied  uint64
	AnnotationsDegraded uint64
	StaleEventsDropped  uint64
	AudioChunksPushed   uint64
	DecisionCalls       uint64
	DecisionWarnings    uint64
}

type lifecycleState uint8

const (
	lifecycleIdle lifecycleState = iota
	lifecycleStarting
	lifecycleRunning
	lifecycleClosed
)

type pendingReservation struct {
	turnID string
	res    control.Reservation
}

type appliedToolOverlay struct {
	epoch      uint64
	dispRev    uint64
	targetRev  uint64
	displayIDs []string
	namedIDs   []struct {
		displayID string
		id        string
	}
	hasUnnamed bool
}

// syncEpochRevoker is an optional non-blocking local revocation hook implemented by cloud
// providers so StopCoordinator.CutInputs synchronously blocks queued/selected media writes
// BEFORE Stop() returns (Codex M1 Step 5 P0-01).
type syncEpochRevoker interface {
	RevokeEpochSync(revokedEpoch, newEpoch uint64)
}

// turnCostEstimator is an optional provider-specific exposure estimator that accounts for
// provider-retained billable context, bounded output, and transcription exposure (Codex P0-03).
type turnCostEstimator interface {
	EstimateTurnExposure(text string, audioBytes int64, hasImage bool) (estInTokens, estOutTokens int64, estCostUSD float64)
}

// TutorEngine orchestrates a single real-time, read-only Tutor session under strict epoch fencing,
// frozen SessionPolicy enforcement, four-pipeline StopCoordinator control, and immutable
// sent-frame coordinate projection.
type TutorEngine struct {
	policy             config.SessionPolicy
	provider           realtime.Provider
	epochs             *domain.EpochController
	state              *control.StateMachine
	bus                *control.EventBus
	stop               *control.StopCoordinator
	budget             *control.SessionBudget
	softWarningEmitted atomic.Bool
	frames             *realtime.SentFrameRegistry
	overlay            OverlaySink
	audio              AudioSink
	revisions          RevisionSource
	exclusionHealth    ExclusionHealthGate
	decider            DecisionGate
	callbacks          Callbacks
	cancelTimeout      time.Duration
	nowFn              func() time.Time

	mu                     sync.Mutex
	lifecycle              lifecycleState
	pumpStarted            bool
	stopGen                uint64
	turnSeq                uint64
	activeTurnID           string
	activeTurnEpoch        uint64
	activeTurnAudioStarted bool
	activeTurnCancel       context.CancelFunc
	pendingResOrder        []pendingReservation
	cancelledToolCalls     map[string]uint64
	appliedToolOverlays    map[string]appliedToolOverlay
	unsubEpochs            func()
	steering               *LiveSteeringQueue
	whiteboard             *dsl.WhiteboardCanvas

	closing     atomic.Bool
	stopCh      chan struct{}
	pumpDone    chan struct{}
	cbCh        chan func()
	cbStopCh    chan struct{}
	cbDone      chan struct{}
	closeErrMu  sync.Mutex
	closeErr    error
	closeDoneCh chan struct{}

	turnsSubmitted      atomic.Uint64
	annotationsApplied  atomic.Uint64
	annotationsDegraded atomic.Uint64
	staleEventsDropped  atomic.Uint64
	audioChunksPushed   atomic.Uint64
	decisionCalls       atomic.Uint64
	decisionWarnings    atomic.Uint64
}

// NewTutorEngine validates dependencies, frozen policy/provider agreement, and constructs a ready-to-start TutorEngine.
func NewTutorEngine(opts Options) (*TutorEngine, error) {
	if opts.Provider == nil {
		return nil, errors.New("tutor: provider is required")
	}
	if strings.TrimSpace(opts.Policy.SessionID()) == "" || opts.Policy.Epoch() == 0 {
		return nil, errors.New("tutor: valid frozen SessionPolicy is required")
	}
	if opts.Provider.Name() != string(opts.Policy.Provider()) {
		return nil, fmt.Errorf("%w: provider=%q policy=%q", ErrProviderMismatch, opts.Provider.Name(), opts.Policy.Provider())
	}

	bus := opts.Bus
	epochs := opts.Epochs
	state := opts.State
	if bus != nil {
		if bus.Epochs() == nil {
			return nil, errors.New("tutor: event bus must carry a non-nil epoch controller")
		}
		epochs = bus.Epochs()
		if state == nil {
			state = bus.State()
		}
	}
	if epochs == nil {
		epochs = domain.NewEpochController()
	}
	if state == nil {
		state = control.NewStateMachine(epochs.Current())
	}

	nowFn := opts.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}

	budget := opts.Budget
	if budget == nil {
		budget = control.NewSessionBudgetWithClock(deriveBudgetLimits(opts.Policy), nowFn)
	}
	cancelTimeout := opts.CancelTimeout
	if cancelTimeout <= 0 {
		cancelTimeout = defaultCancelTimeout
	}

	revisions := opts.Revisions
	if revisions == nil && opts.Overlay != nil {
		if rs, ok := opts.Overlay.(RevisionSource); ok {
			revisions = rs
		}
	}

	eng := &TutorEngine{
		policy:              opts.Policy,
		provider:            opts.Provider,
		epochs:              epochs,
		state:               state,
		bus:                 bus,
		budget:              budget,
		frames:              realtime.NewSentFrameRegistry(opts.MaxSentFrames),
		overlay:             opts.Overlay,
		audio:               opts.Audio,
		revisions:           revisions,
		exclusionHealth:     opts.ExclusionHealth,
		decider:             opts.Decider,
		callbacks:           opts.Callbacks,
		cancelTimeout:       cancelTimeout,
		nowFn:               nowFn,
		cancelledToolCalls:  make(map[string]uint64),
		appliedToolOverlays: make(map[string]appliedToolOverlay),
		steering:            NewLiveSteeringQueue(16),
		whiteboard:          dsl.NewWhiteboardCanvas(),
		stopCh:              make(chan struct{}),
		pumpDone:            make(chan struct{}),
		cbCh:                make(chan func(), callbackQueueSize),
		cbStopCh:            make(chan struct{}),
		cbDone:              make(chan struct{}),
		closeDoneCh:         make(chan struct{}),
	}

	eng.stop = control.NewStopCoordinator(epochs, state, bus, control.StopHooks{
		ReadPlayedDuration: func() time.Duration {
			if eng.audio != nil {
				return eng.audio.PlayedDuration()
			}
			return 0
		},
		CutInputs: func(mode control.StopMode, newPhase control.SessionPhase) {
			curEp := eng.epochs.Current()
			if revoker, ok := eng.provider.(syncEpochRevoker); ok {
				revoker.RevokeEpochSync(curEp, curEp+1)
			}
			eng.closeAdmissionGate()
			if eng.callbacks.OnCutInputs != nil {
				eng.callbacks.OnCutInputs(mode, newPhase)
			}
		},
		MuteAudio: func(newEpoch uint64) {
			if revoker, ok := eng.provider.(syncEpochRevoker); ok && newEpoch > 0 {
				revoker.RevokeEpochSync(newEpoch-1, newEpoch)
			}
			if eng.audio != nil {
				_ = eng.audio.Interrupt(newEpoch)
			}
		},
		ClearOverlay: func(newEpoch uint64) {
			eng.frames.Clear()
			if eng.overlay != nil {
				eng.overlay.ClearAll(newEpoch)
			}
		},
		CancelProvider: func(prevEpoch, newEpoch uint64, _ control.StopMode) {
			ctx, cancel := context.WithTimeout(context.Background(), eng.cancelTimeout)
			defer cancel()
			_ = eng.provider.CancelTurn(ctx, prevEpoch, newEpoch)
		},
	}, nowFn)

	go eng.runCallbackWorker()

	// Share the session's authoritative SessionBudget with budget-aware cloud providers so
	// multi-response tool continuations reserve and settle against the exact same ceiling (Codex P0-05).
	if aware, ok := opts.Provider.(interface{ SetBudget(*control.SessionBudget) }); ok {
		aware.SetBudget(budget)
	}
	return eng, nil
}

// InjectSteering enqueues a live mid-run user correction bound to the current epoch without restarting the session.
func (e *TutorEngine) InjectSteering(text string) bool {
	if e.steering == nil || e.epochs == nil {
		return false
	}
	return e.steering.Push(e.epochs.Current(), text)
}

// DrainSteering returns all pending live steering notes for the active epoch, dropping stale-epoch notes.
func (e *TutorEngine) DrainSteering() []SteeringNote {
	if e.steering == nil || e.epochs == nil {
		return nil
	}
	return e.steering.DrainForEpoch(e.epochs.Current())
}

// ExportWhiteboardBBoxes exports live annotation bounding boxes for seamless barge-in continuation.
func (e *TutorEngine) ExportWhiteboardBBoxes() []dsl.CanvasObjectBBox {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.whiteboard == nil {
		return nil
	}
	return e.whiteboard.ExportBBoxes()
}

// EraseWhiteboardIDs incrementally erases only the specified annotation IDs.
func (e *TutorEngine) EraseWhiteboardIDs(ids []string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.whiteboard == nil {
		return 0
	}
	return e.whiteboard.EraseIDs(ids)
}

func deriveBudgetLimits(pol config.SessionPolicy) control.BudgetLimits {
	var lim control.BudgetLimits
	switch pol.Provider() {
	case config.ProviderGemini:
		lim = control.DefaultGeminiLiveLimits()
	default:
		lim = control.DefaultQwenLimits()
	}
	if d := pol.MaxSessionDuration(); d > 0 {
		lim.MaxSessionDuration = d
	}
	if pol.SoftCostWarningUSD() >= 0 {
		lim.SoftCostWarningUSD = pol.SoftCostWarningUSD()
	}
	if pol.HardCostLimitUSD() >= 0 {
		lim.MaxEstimatedCostUSD = pol.HardCostLimitUSD()
	}
	return lim
}

// Policy returns the immutable SessionPolicy frozen for this engine.
func (e *TutorEngine) Policy() config.SessionPolicy {
	return e.policy
}

// Phase returns the current StopCoordinator session phase.
func (e *TutorEngine) Phase() control.SessionPhase {
	return e.stop.Phase()
}

// CurrentEpoch returns the active monotonic execution epoch.
func (e *TutorEngine) CurrentEpoch() uint64 {
	return e.epochs.Current()
}

// StopMetrics returns non-PII interruption counters and the latest stop report.
func (e *TutorEngine) StopMetrics() control.StopMetrics {
	return e.stop.Metrics()
}

// BudgetSnapshot returns current session token/media/cost usage.
func (e *TutorEngine) BudgetSnapshot() control.BudgetUsage {
	return e.budget.Snapshot()
}

// Metrics returns non-PII engine telemetry counters.
func (e *TutorEngine) Metrics() EngineMetrics {
	return EngineMetrics{
		TurnsSubmitted:      e.turnsSubmitted.Load(),
		AnnotationsApplied:  e.annotationsApplied.Load(),
		AnnotationsDegraded: e.annotationsDegraded.Load(),
		StaleEventsDropped:  e.staleEventsDropped.Load(),
		AudioChunksPushed:   e.audioChunksPushed.Load(),
		DecisionCalls:       e.decisionCalls.Load(),
		DecisionWarnings:    e.decisionWarnings.Load(),
	}
}

// Start reserves the Starting lifecycle state, connects the provider under the frozen policy,
// verifies no stop or safety revocation occurred during Connect(), enters Active on the exact
// captured starting epoch, and launches the event pump and external-revocation watcher (Codex P0-01, P1-01).
func (e *TutorEngine) Start(ctx context.Context) error {
	e.mu.Lock()
	if e.lifecycle == lifecycleClosed || e.closing.Load() {
		e.mu.Unlock()
		return ErrEngineClosed
	}
	if e.lifecycle == lifecycleStarting || e.lifecycle == lifecycleRunning {
		e.mu.Unlock()
		return ErrEngineAlreadyStarted
	}
	// Never resurrect a stopped or safety-stopped engine without constructing a fresh authorized session.
	if phase := e.stop.Phase(); phase == control.SessionPhaseStopped || phase == control.SessionPhaseStoppedForSafety {
		e.mu.Unlock()
		return ErrSessionNotActive
	}
	startEpoch := e.epochs.Current()
	startStopGen := e.stopGen
	e.lifecycle = lifecycleStarting
	e.mu.Unlock()

	connectPolicy := e.policy
	if startEpoch > connectPolicy.Epoch() {
		var err error
		connectPolicy, err = connectPolicy.WithEpoch(startEpoch)
		if err != nil {
			e.rollbackStart()
			return err
		}
	}

	e.state.SetConnection(control.ConnConnecting)
	if err := e.provider.Connect(ctx, connectPolicy); err != nil {
		e.state.SetConnection(control.ConnDisconnected)
		e.rollbackStart()
		return err
	}

	e.mu.Lock()
	if e.lifecycle == lifecycleClosed || e.closing.Load() {
		e.mu.Unlock()
		e.state.SetConnection(control.ConnDisconnected)
		_ = e.provider.Close()
		return ErrEngineClosed
	}
	if e.stopGen != startStopGen || !e.epochs.IsValid(startEpoch) {
		e.lifecycle = lifecycleIdle
		e.mu.Unlock()
		e.state.SetConnection(control.ConnDisconnected)
		_ = e.provider.Close()
		return ErrSessionRevokedDuringStart
	}
	phase := e.stop.Phase()
	if phase == control.SessionPhaseStopped || phase == control.SessionPhaseStoppedForSafety {
		e.lifecycle = lifecycleIdle
		e.mu.Unlock()
		e.state.SetConnection(control.ConnDisconnected)
		_ = e.provider.Close()
		return ErrSessionRevokedDuringStart
	}
	if !e.stop.StartSession(startEpoch) {
		e.lifecycle = lifecycleIdle
		e.mu.Unlock()
		e.state.SetConnection(control.ConnDisconnected)
		_ = e.provider.Close()
		return ErrSessionRevokedDuringStart
	}

	evCh, unsub := e.epochs.Subscribe()
	e.unsubEpochs = unsub
	e.pumpStarted = true
	e.lifecycle = lifecycleRunning
	e.mu.Unlock()

	e.state.SetConnectionForEpoch(startEpoch, control.ConnReady)
	go e.runEventPump(evCh)

	// If provider supports explicit mic mute hints (e.g. Doubao V3) and session is not continuously
	// streaming hands-free audio at startup, notify muted=true so PTT idle gaps never hit 52000042.
	if !e.policy.HandsFreeAllowed() {
		e.SetMicMutedHint(ctx, true)
	}
	return nil
}

// SetMicMutedHint forwards an optional microphone mute/unmute lifecycle signal to providers that
// advertise SupportsMuteHint (e.g. Doubao-Seed-Realtime-1.0) so PTT gaps or voice sleep avoid
// upstream audio-idle timeouts without ever failing the local turn path (v0.5.1 Codex P1).
func (e *TutorEngine) SetMicMutedHint(ctx context.Context, muted bool) {
	if e == nil || e.provider == nil || !e.provider.Capabilities().SupportsMuteHint {
		return
	}
	mp, ok := e.provider.(realtime.MuteHintProvider)
	if !ok {
		return
	}
	e.mu.Lock()
	running := e.lifecycle == lifecycleRunning
	e.mu.Unlock()
	if !running {
		return
	}
	hintCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = mp.SendMuteHint(hintCtx, muted)
}

func (e *TutorEngine) rollbackStart() {
	e.mu.Lock()
	if e.lifecycle == lifecycleStarting {
		e.lifecycle = lifecycleIdle
	}
	e.mu.Unlock()
}

// SubmitTurn validates capture-time provenance, frozen policy, exclusion health, spending reservation,
// and turn serialization before dispatching to the provider under a synchronously revocable gate.
func (e *TutorEngine) SubmitTurn(ctx context.Context, req TurnRequest) (string, error) {
	trimmedText := strings.TrimSpace(req.Text)
	if trimmedText == "" && len(req.AudioFrames) == 0 {
		return "", ErrEmptyTurn
	}

	e.mu.Lock()
	if e.lifecycle == lifecycleClosed || e.closing.Load() {
		e.mu.Unlock()
		return "", ErrEngineClosed
	}
	if e.lifecycle != lifecycleRunning {
		e.mu.Unlock()
		return "", ErrSessionNotActive
	}
	if e.activeTurnID != "" {
		e.mu.Unlock()
		return "", ErrTurnInProgress
	}
	curEpoch := e.epochs.Current()
	curStopGen := e.stopGen
	phase := e.stop.Phase()
	e.mu.Unlock()

	if phase != control.SessionPhaseActive && phase != control.SessionPhasePaused {
		// Idle, Stopped, and StoppedForSafety MUST NEVER auto-resume on SubmitTurn.
		return "", ErrSessionNotActive
	}

	// Validate capture-time provenance and frozen authorization BEFORE changing phase or reserving budget (Codex P0-03, P0-04).
	var audioChunks [][]byte
	var audioBytes int64
	if len(req.AudioFrames) > 0 {
		if !e.provider.Capabilities().SupportsAudioInput {
			return "", ErrAudioInputNotSupported
		}
		if !e.policy.MicAllowed() {
			return "", ErrMicNotAllowed
		}
		audioChunks = make([][]byte, 0, len(req.AudioFrames))
		for _, frame := range req.AudioFrames {
			if frame.SessionID != e.policy.SessionID() || frame.Epoch == 0 || frame.Epoch != curEpoch {
				return "", ErrStaleTurnEpoch
			}
			if len(frame.PCM16) == 0 {
				continue
			}
			audioChunks = append(audioChunks, slices.Clone(frame.PCM16))
			audioBytes += int64(len(frame.PCM16))
		}
		if trimmedText == "" && len(audioChunks) == 0 {
			return "", ErrEmptyTurn
		}
	}

	var snapCopy *domain.ObservationSnapshot
	var frameCount int64
	if req.Observation != nil {
		snap, err := e.validateAndPrepareObservation(*req.Observation, req.ObservationSource, curEpoch)
		if err != nil {
			return "", err
		}
		snapCopy = &snap
		frameCount = 1
	}

	// Atomically reserve worst-case turn budget BEFORE dispatch (Codex P1-13 & Step 5 P0-03).
	// Include bounded L1 Decision exposure when a production DecisionGate will execute on this turn (Astra P1-1).
	var estIn, estOut int64
	var estCost float64
	if estimator, ok := e.provider.(turnCostEstimator); ok {
		estIn, estOut, estCost = estimator.EstimateTurnExposure(trimmedText, audioBytes, snapCopy != nil)
	} else {
		estIn, estOut, estCost = estimateTurnReservation(trimmedText, audioBytes, snapCopy != nil, e.policy.Provider())
	}
	willRunDecision := e.decider != nil && snapCopy != nil && req.ObservationSource == SourcePhysicalCapture
	if willRunDecision {
		estIn += 256
		estOut += 64
		estCost += 0.0005
	}
	res, err := e.budget.Reserve(estIn, estOut, estCost)
	if err != nil {
		if errors.Is(err, control.ErrBudgetExhausted) {
			e.dispatchStop(control.StopRequest{
				Source: control.StopSourceBudgetExhausted,
				Mode:   control.StopModeEndSession,
				Detail: err.Error(),
			})
		}
		return "", err
	}

	// Re-enter critical section to check admission gate, resume paused session if needed,
	// register active turn + revocable context, and stage pending observation.
	e.mu.Lock()
	if e.lifecycle != lifecycleRunning || e.closing.Load() {
		e.mu.Unlock()
		e.budget.ReleaseReservation(res)
		return "", ErrEngineClosed
	}
	if e.stopGen != curStopGen || !e.epochs.IsValid(curEpoch) {
		e.mu.Unlock()
		e.budget.ReleaseReservation(res)
		return "", ErrStaleTurnEpoch
	}
	if e.activeTurnID != "" {
		e.mu.Unlock()
		e.budget.ReleaseReservation(res)
		return "", ErrTurnInProgress
	}

	switch e.stop.Phase() {
	case control.SessionPhaseActive:
	case control.SessionPhasePaused:
		if !e.stop.ResumeFromPause(curEpoch) {
			e.mu.Unlock()
			e.budget.ReleaseReservation(res)
			return "", ErrSessionNotActive
		}
	default:
		e.mu.Unlock()
		e.budget.ReleaseReservation(res)
		return "", ErrSessionNotActive
	}

	e.turnSeq++
	turnID := fmt.Sprintf("turn-%d", e.turnSeq)
	if snapCopy != nil {
		if err := e.frames.BeginPending(turnID, *snapCopy); err != nil {
			e.mu.Unlock()
			e.budget.ReleaseReservation(res)
			return "", err
		}
	}

	turnCtx, turnCancel := context.WithCancel(context.Background())
	e.activeTurnID = turnID
	e.activeTurnEpoch = curEpoch
	e.activeTurnAudioStarted = false
	e.activeTurnCancel = turnCancel
	e.trackPendingReservationLocked(turnID, res)
	e.mu.Unlock()

	// Tie caller submission context ONLY for the duration of the SubmitTurn call itself.
	stopCallerCancel := context.AfterFunc(ctx, turnCancel)

	// Production L0/L1 Decision hook (Astra R04 / P1-1): executes strictly AFTER atomic turn admission,
	// budget reservation, and revocable turnCtx registration so Stop/Interrupt/Close immediately cancels
	// in-flight L1 requests and concurrent callers cannot bypass turn admission.
	if willRunDecision {
		decCtx, decCancel := context.WithTimeout(turnCtx, defaultDecisionTimeout)
		answers, decErr := e.decider.Decide(decCtx, snapCopy, []decision.Question{
			{
				Name: "screen_state",
				Kind: decision.KindChoice,
				Choices: []decision.ChoiceOption{
					{Value: "ready"},
					{Value: "loading"},
					{Value: "sensitive"},
					{Value: "off_task"},
				},
				Instructions: "Classify whether the observed screen is ready for read-only visual tutoring, still loading, sensitive, or off-task.",
			},
		})
		decCancel()
		e.decisionCalls.Add(1)

		e.mu.Lock()
		revokedDuringDec := turnCtx.Err() != nil || e.stopGen != curStopGen || !e.epochs.IsValid(curEpoch) || e.stop.Phase() != control.SessionPhaseActive
		e.mu.Unlock()
		if revokedDuringDec {
			stopCallerCancel()
			if snapCopy != nil {
				e.frames.RollbackPending(snapCopy.ObservationID)
			}
			e.abortTurnAndReleaseReservation(turnID)
			return "", ErrStaleTurnEpoch
		}
		if decErr == nil {
			if ans, ok := answers["screen_state"]; ok && ans.Choice != nil {
				if strings.EqualFold(strings.TrimSpace(*ans.Choice), "sensitive") {
					e.decisionWarnings.Add(1)
					if e.callbacks.OnWarning != nil {
						e.enqueueCallback(func() {
							e.callbacks.OnWarning("decision_sensitive_hint", "L1 decision model flagged potential sensitive content on screen")
						})
					}
				}
			}
		}
	}

	in := realtime.TurnInput{
		SessionID:   e.policy.SessionID(),
		Epoch:       curEpoch,
		TurnID:      turnID,
		Text:        trimmedText,
		AudioPCM16:  audioChunks,
		Observation: snapCopy,
	}
	submitErr := e.provider.SubmitTurn(turnCtx, in)
	stopCallerCancel()

	if submitErr != nil {
		if snapCopy != nil {
			e.frames.RollbackPending(snapCopy.ObservationID)
		}
		e.abortTurnAndReleaseReservation(turnID)
		return "", submitErr
	}

	// Verify no stop raced while provider.SubmitTurn was executing (Codex P0-02).
	e.mu.Lock()
	racedStop := e.stopGen != curStopGen || !e.epochs.IsValid(curEpoch) || e.stop.Phase() != control.SessionPhaseActive
	e.mu.Unlock()
	if racedStop {
		if snapCopy != nil {
			e.frames.RollbackPending(snapCopy.ObservationID)
		}
		e.abortTurnAndReleaseReservation(turnID)
		// Best-effort cancellation of the turn that just raced with Stop.
		go func(ep uint64) {
			cctx, cancel := context.WithTimeout(context.Background(), e.cancelTimeout)
			defer cancel()
			_ = e.provider.CancelTurn(cctx, ep, e.epochs.Current())
		}(curEpoch)
		return "", ErrStaleTurnEpoch
	}

	if snapCopy != nil {
		e.frames.CommitPending(snapCopy.ObservationID)
	}

	// Charge media history ONLY after provider acceptance (Codex P1-13).
	audioSecs := computeAudioSeconds(audioBytes, e.provider.Capabilities().TargetMicSampleRate)
	if audioSecs > 0 || frameCount > 0 {
		if err := e.budget.RecordMedia(audioSecs, 0, frameCount); err != nil {
			if errors.Is(err, control.ErrBudgetExhausted) {
				e.dispatchStop(control.StopRequest{
					Source: control.StopSourceBudgetExhausted,
					Mode:   control.StopModeEndSession,
					Detail: err.Error(),
				})
			}
			return turnID, err
		}
	}

	e.turnsSubmitted.Add(1)
	return turnID, nil
}

// InterruptReply stops the current in-flight model reply and speech while keeping the session
// alive in SessionPhasePaused (e.g., single Esc / new PTT barge-in).
func (e *TutorEngine) InterruptReply(source control.StopSource, detail string) control.StopReport {
	return e.dispatchStop(control.StopRequest{
		Source: source,
		Mode:   control.StopModeInterruptReply,
		Detail: detail,
	})
}

// StopSession ends the sharing session cleanly into SessionPhaseStopped (no auto-resume).
func (e *TutorEngine) StopSession(source control.StopSource, detail string) control.StopReport {
	return e.dispatchStop(control.StopRequest{
		Source: source,
		Mode:   control.StopModeEndSession,
		Detail: detail,
	})
}

// SafetyStop halts screen, microphone, audio, overlays, and provider into SessionPhaseStoppedForSafety.
func (e *TutorEngine) SafetyStop(source control.StopSource, detail string) control.StopReport {
	return e.dispatchStop(control.StopRequest{
		Source: source,
		Mode:   control.StopModeSafetyPause,
		Detail: detail,
	})
}

func (e *TutorEngine) closeAdmissionGate() {
	e.mu.Lock()
	e.stopGen++
	cancel := e.activeTurnCancel
	e.activeTurnCancel = nil
	e.activeTurnID = ""
	e.activeTurnEpoch = 0
	e.activeTurnAudioStarted = false
	clear(e.cancelledToolCalls)
	clear(e.appliedToolOverlays)
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (e *TutorEngine) dispatchStop(req control.StopRequest) control.StopReport {
	// Close the engine's synchronous admission gate FIRST before coordinator hooks run (Codex P0-02).
	e.closeAdmissionGate()
	rep := e.stop.Stop(req)
	if e.callbacks.OnStopReport != nil {
		cb := e.callbacks.OnStopReport
		e.enqueueCallback(func() { cb(rep) })
	}
	return rep
}

// Close initiates non-reentrant shutdown, cancels in-flight turns, stops the event pump, closes
// the provider, releases unsettled reservations, and waits for pump & async cancels cleanly.
// Safe to invoke from ANY callback (OnError, OnTurnComplete, OnStopReport) without self-deadlock (Codex P1-02).
func (e *TutorEngine) Close() error {
	if !e.closing.CompareAndSwap(false, true) {
		// Re-entrant or concurrent Close(): do NOT block recursively on self.
		return nil
	}
	defer close(e.closeDoneCh)

	e.mu.Lock()
	wasPumpStarted := e.pumpStarted
	unsub := e.unsubEpochs
	e.unsubEpochs = nil
	e.lifecycle = lifecycleClosed
	e.mu.Unlock()

	if unsub != nil {
		unsub()
	}

	e.dispatchStop(control.StopRequest{
		Source: control.StopSourceTrayQuit,
		Mode:   control.StopModeEndSession,
		Detail: "tutor engine closed",
	})

	close(e.stopCh)
	err := e.provider.Close()
	if wasPumpStarted {
		<-e.pumpDone
	}
	e.stop.WaitAsyncCancels()
	e.releaseAllPendingReservations()
	close(e.cbStopCh)

	e.closeErrMu.Lock()
	e.closeErr = err
	e.closeErrMu.Unlock()
	return err
}

func (e *TutorEngine) runCallbackWorker() {
	defer close(e.cbDone)
	for {
		select {
		case <-e.cbStopCh:
			// Drain already-queued non-blocking callbacks before exiting unless none remain.
			for {
				select {
				case fn := <-e.cbCh:
					if fn != nil {
						fn()
					}
				default:
					return
				}
			}
		case fn := <-e.cbCh:
			if fn != nil {
				fn()
			}
		}
	}
}

func (e *TutorEngine) enqueueCallback(fn func()) {
	if fn == nil {
		return
	}
	select {
	case <-e.cbStopCh:
		return
	default:
	}
	select {
	case e.cbCh <- fn:
	case <-e.stopCh:
	case <-e.cbStopCh:
	}
}

func (e *TutorEngine) runEventPump(epochEvCh <-chan domain.EpochEvent) {
	defer close(e.pumpDone)
	evCh := e.provider.Events()

	var expiryCh <-chan time.Time
	var expiryTimer *time.Timer
	if maxDur := e.policy.MaxSessionDuration(); maxDur > 0 {
		elapsed := e.nowFn().Sub(e.policy.CreatedAt())
		rem := maxDur - elapsed
		if rem <= 0 {
			e.dispatchStop(control.StopRequest{
				Source: control.StopSourceBudgetExhausted,
				Mode:   control.StopModeEndSession,
				Detail: "session duration ceiling reached",
			})
			return
		}
		expiryTimer = time.NewTimer(rem)
		expiryCh = expiryTimer.C
		defer expiryTimer.Stop()
	}

	for {
		select {
		case <-e.stopCh:
			return
		case <-expiryCh:
			e.dispatchStop(control.StopRequest{
				Source: control.StopSourceBudgetExhausted,
				Mode:   control.StopModeEndSession,
				Detail: "session duration ceiling reached",
			})
			return
		case epEv, ok := <-epochEvCh:
			if !ok {
				epochEvCh = nil
				continue
			}
			e.handleExternalRevocation(epEv)
		case ev, ok := <-evCh:
			if !ok {
				// Unexpected event-channel closure MUST be treated as authoritative disconnect (Codex P1-07).
				if !e.closing.Load() {
					e.state.SetConnection(control.ConnDisconnected)
					e.dispatchStop(control.StopRequest{
						Source: control.StopSourceDisconnect,
						Mode:   control.StopModeEndSession,
						Detail: "provider event stream closed unexpectedly",
					})
				}
				return
			}
			e.handleEvent(ev)
		}
	}
}

func (e *TutorEngine) handleExternalRevocation(epEv domain.EpochEvent) {
	src, mode := mapExternalRevocation(epEv.Reason)
	rep, applied := e.stop.SyncExternalRevocation(epEv, src, mode)
	if applied && e.callbacks.OnStopReport != nil {
		cb := e.callbacks.OnStopReport
		e.enqueueCallback(func() { cb(rep) })
	}
}

func mapExternalRevocation(r domain.RevocationReason) (control.StopSource, control.StopMode) {
	switch r {
	case domain.RevokeSensitiveWindow:
		return control.StopSourceSensitiveWindow, control.StopModeSafetyPause
	case domain.RevokeSelfPollution:
		return control.StopSourceSelfPollution, control.StopModeSafetyPause
	case domain.RevokePermissionLost:
		return control.StopSourcePermissionRevoked, control.StopModeSafetyPause
	case domain.RevokeHumanTakeover:
		return control.StopSourceHumanTakeover, control.StopModeSafetyPause
	case domain.RevokeEscPause:
		return control.StopSourceDoubleEsc, control.StopModeInterruptReply
	case domain.RevokeBudgetExhausted:
		return control.StopSourceBudgetExhausted, control.StopModeEndSession
	case domain.RevokeModelReconnect:
		return control.StopSourceDisconnect, control.StopModeEndSession
	default:
		return control.StopSourceLiveBarButton, control.StopModeEndSession
	}
}

func (e *TutorEngine) handleEvent(ev realtime.Event) {
	// Require exact SessionID match on ALL provider events (Codex P1-07).
	if ev.SessionID != e.policy.SessionID() {
		e.staleEventsDropped.Add(1)
		return
	}

	switch ev.Kind {
	case realtime.EventSessionReady:
		if ev.Epoch != 0 && ev.Epoch < e.epochs.Current() {
			e.staleEventsDropped.Add(1)
			return
		}
		if e.stop.Phase() == control.SessionPhaseStopped || e.stop.Phase() == control.SessionPhaseStoppedForSafety {
			e.staleEventsDropped.Add(1)
			return
		}
		if ev.Epoch != 0 {
			e.state.SetConnectionForEpoch(ev.Epoch, control.ConnReady)
		} else {
			e.state.SetConnection(control.ConnReady)
		}
		return

	case realtime.EventDisconnected:
		// Connection-scoped disconnects (Epoch == 0 or >= current epoch) are authoritative even while
		// paused so idle disconnects after interruption never leave the engine falsely resumable (Codex P1-09).
		if ev.Epoch != 0 && ev.Epoch < e.epochs.Current() {
			e.staleEventsDropped.Add(1)
			return
		}
		e.state.SetConnection(control.ConnDisconnected)
		e.dispatchStop(control.StopRequest{
			Source: control.StopSourceDisconnect,
			Mode:   control.StopModeEndSession,
			Detail: ev.ReasonCode,
		})
		return

	case realtime.EventWarning:
		if ev.Epoch != 0 && ev.Epoch < e.epochs.Current() {
			e.staleEventsDropped.Add(1)
			return
		}
		if e.callbacks.OnWarning != nil {
			cb := e.callbacks.OnWarning
			code, text := ev.ReasonCode, ev.Text
			e.enqueueCallback(func() { cb(code, text) })
		}
		return

	case realtime.EventError:
		if ev.Epoch != 0 && ev.Epoch < e.epochs.Current() {
			e.staleEventsDropped.Add(1)
			return
		}
		// Release active turn on terminal turn-scoped server error so TutorEngine never wedges in ErrTurnInProgress (Codex P1-07).
		if ev.TurnID != "" {
			if e.finishAudioIfStarted(ev.Epoch, ev.TurnID) && e.audio != nil {
				e.audio.FinishTurn(ev.Epoch)
			}
			e.completeActiveTurn(ev.TurnID)
			if ev.Epoch != 0 {
				e.state.SetMediaForEpoch(ev.Epoch, control.MediaMuted)
			}
		}
		if e.callbacks.OnError != nil && ev.Err != nil {
			cb := e.callbacks.OnError
			err := ev.Err
			e.enqueueCallback(func() { cb(err) })
		}
		return

	case realtime.EventUsage:
		// Keep billing settlement independent from content freshness so legitimate late billing is always settled.
		e.handleUsageEvent(ev)
		return

	case realtime.EventToolCallCancelled:
		if ev.Epoch != 0 && ev.Epoch < e.epochs.Current() {
			e.staleEventsDropped.Add(1)
			return
		}
		e.handleToolCallCancelled(ev)
		return
	}

	// All content-producing events MUST match active epoch, active phase, AND active TurnID (Codex P1-04).
	if !e.isTurnEventFresh(ev.Epoch, ev.TurnID) {
		e.staleEventsDropped.Add(1)
		return
	}

	switch ev.Kind {
	case realtime.EventTranscriptDelta:
		if e.callbacks.OnTranscriptDelta != nil {
			cb := e.callbacks.OnTranscriptDelta
			ep, tid, txt := ev.Epoch, ev.TurnID, ev.Text
			e.enqueueCallback(func() { cb(ep, tid, txt) })
		}

	case realtime.EventTranscriptDone:
		if e.callbacks.OnTranscriptDone != nil {
			cb := e.callbacks.OnTranscriptDone
			ep, tid, txt := ev.Epoch, ev.TurnID, ev.Text
			e.enqueueCallback(func() { cb(ep, tid, txt) })
		}

	case realtime.EventUserTranscript:
		// Strictly read-only user speech subtitle: never routed to TTS, logs, diagnostics, or approval.
		if e.callbacks.OnUserTranscript != nil && ev.Text != "" {
			cb := e.callbacks.OnUserTranscript
			ep, tid, txt := ev.Epoch, ev.TurnID, ev.Text
			e.enqueueCallback(func() { cb(ep, tid, txt) })
		}

	case realtime.EventAudioDelta:
		if e.audio != nil && len(ev.AudioPCM16) > 0 {
			if err := e.ensureTurnAudioBegun(ev.Epoch, ev.TurnID); err != nil {
				e.emitWarning("audio_begin_failed", err.Error())
				return
			}
			if err := e.audio.PushPCM16(ev.Epoch, ev.AudioPCM16); err != nil {
				if e.isTurnEventFresh(ev.Epoch, ev.TurnID) {
					e.emitWarning("audio_push_failed", err.Error())
				}
				return
			}
			e.audioChunksPushed.Add(1)
			e.state.SetMediaForEpoch(ev.Epoch, control.MediaSpeaking)
		}

	case realtime.EventAudioDone:
		if e.finishAudioIfStarted(ev.Epoch, ev.TurnID) && e.audio != nil {
			e.audio.FinishTurn(ev.Epoch)
		}
		e.state.SetMediaForEpoch(ev.Epoch, control.MediaMuted)

	case realtime.EventAnnotationBatch:
		e.handleAnnotationBatch(ev)

	case realtime.EventTurnComplete:
		if e.finishAudioIfStarted(ev.Epoch, ev.TurnID) && e.audio != nil {
			e.audio.FinishTurn(ev.Epoch)
		}
		e.completeActiveTurn(ev.TurnID)
		e.state.SetMediaForEpoch(ev.Epoch, control.MediaMuted)
		if e.callbacks.OnTurnComplete != nil {
			cb := e.callbacks.OnTurnComplete
			ep, tid := ev.Epoch, ev.TurnID
			e.enqueueCallback(func() { cb(ep, tid) })
		}
	}
}

func (e *TutorEngine) handleUsageEvent(ev realtime.Event) {
	if ev.Usage == nil || strings.TrimSpace(ev.Usage.ResponseID) == "" {
		e.emitWarning("usage_invalid", "usage event missing response_id")
		return
	}

	costUSD := ev.Usage.ConfirmedCostUSD
	// Never let paid cloud token usage settle at $0.00 and bypass hard spending limits (Codex P0-05).
	if costUSD == 0 && e.policy.Provider() != config.ProviderMock && (ev.Usage.InputTokens > 0 || ev.Usage.OutputTokens > 0) {
		costUSD = float64(ev.Usage.InputTokens)*0.000004 + float64(ev.Usage.OutputTokens)*0.000016
	}

	var err error
	if ev.Usage.Partial {
		// Partial mid-turn usage settles actual consumed tokens while preserving remaining worst-case
		// reserved exposure until final turn settlement (Codex M1 Step 5 P0-03).
		if res, ok := e.peekPendingReservation(ev.TurnID); ok {
			_, err = e.budget.SettlePartialReservation(
				res,
				ev.Usage.ResponseID,
				ev.Usage.InputTokens,
				ev.Usage.OutputTokens,
				costUSD,
			)
		} else {
			_, err = e.budget.RecordResponseUsage(
				ev.Usage.ResponseID,
				ev.Usage.InputTokens,
				ev.Usage.OutputTokens,
				costUSD,
			)
		}
	} else if res, ok := e.popPendingReservation(ev.TurnID); ok {
		_, err = e.budget.CommitReservationForResponse(
			res,
			ev.Usage.ResponseID,
			ev.Usage.InputTokens,
			ev.Usage.OutputTokens,
			costUSD,
		)
	} else {
		_, err = e.budget.RecordResponseUsage(
			ev.Usage.ResponseID,
			ev.Usage.InputTokens,
			ev.Usage.OutputTokens,
			costUSD,
		)
	}
	if err != nil {
		if errors.Is(err, control.ErrBudgetExhausted) {
			e.dispatchStop(control.StopRequest{
				Source: control.StopSourceBudgetExhausted,
				Mode:   control.StopModeEndSession,
				Detail: err.Error(),
			})
			return
		}
		e.emitWarning("usage_invalid", err.Error())
		return
	}
	// If a budget-aware provider already settled this ResponseID and crossed the hard ceiling,
	// ensure TutorEngine immediately stops the session even when CommitReservationForResponse deduplicated.
	if bErr := e.budget.AllowPaidRequest(); errors.Is(bErr, control.ErrBudgetExhausted) {
		e.dispatchStop(control.StopRequest{
			Source: control.StopSourceBudgetExhausted,
			Mode:   control.StopModeEndSession,
			Detail: bErr.Error(),
		})
		return
	}
	if e.budget.Snapshot().SoftCostWarning && e.softWarningEmitted.CompareAndSwap(false, true) {
		e.emitWarning("budget_soft_warning", "session estimated spend reached soft warning threshold")
	}
}

func (e *TutorEngine) finishAudioIfStarted(epoch uint64, turnID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.activeTurnID == turnID && e.activeTurnEpoch == epoch && e.activeTurnAudioStarted {
		e.activeTurnAudioStarted = false
		return true
	}
	return false
}

func (e *TutorEngine) emitWarning(code, detail string) {
	if e.callbacks.OnWarning != nil {
		cb := e.callbacks.OnWarning
		e.enqueueCallback(func() { cb(code, detail) })
	}
}

func (e *TutorEngine) ensureTurnAudioBegun(epoch uint64, turnID string) error {
	e.mu.Lock()
	if e.activeTurnID != turnID || e.activeTurnEpoch != epoch {
		e.mu.Unlock()
		return ErrStaleTurnEpoch
	}
	if e.activeTurnAudioStarted {
		e.mu.Unlock()
		return nil
	}
	e.activeTurnAudioStarted = true
	e.mu.Unlock()

	if err := e.audio.BeginTurn(epoch); err != nil {
		e.mu.Lock()
		if e.activeTurnID == turnID && e.activeTurnEpoch == epoch {
			e.activeTurnAudioStarted = false
		}
		e.mu.Unlock()
		return err
	}
	return nil
}

func (e *TutorEngine) completeActiveTurn(turnID string) {
	var cancel context.CancelFunc
	var leftover *control.Reservation
	e.mu.Lock()
	if e.activeTurnID == turnID {
		cancel = e.activeTurnCancel
		e.activeTurnCancel = nil
		e.activeTurnID = ""
		e.activeTurnEpoch = 0
		e.activeTurnAudioStarted = false
	}
	if res, ok := e.popPendingReservationLocked(turnID); ok {
		leftover = &res
	}
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if leftover != nil {
		e.budget.ReleaseReservation(*leftover)
	}
}

func (e *TutorEngine) abortTurnAndReleaseReservation(turnID string) {
	e.completeActiveTurn(turnID)
}

func (e *TutorEngine) trackPendingReservationLocked(turnID string, res control.Reservation) {
	if len(e.pendingResOrder) >= maxPendingReservations {
		evict := e.pendingResOrder[0]
		e.pendingResOrder = e.pendingResOrder[1:]
		e.budget.ReleaseReservation(evict.res)
	}
	e.pendingResOrder = append(e.pendingResOrder, pendingReservation{turnID: turnID, res: res})
}

func (e *TutorEngine) peekPendingReservation(turnID string) (control.Reservation, bool) {
	if turnID == "" {
		return control.Reservation{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, item := range e.pendingResOrder {
		if item.turnID == turnID {
			return item.res, true
		}
	}
	return control.Reservation{}, false
}

func (e *TutorEngine) popPendingReservation(turnID string) (control.Reservation, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.popPendingReservationLocked(turnID)
}

func (e *TutorEngine) popPendingReservationLocked(turnID string) (control.Reservation, bool) {
	if turnID == "" {
		return control.Reservation{}, false
	}
	for i, item := range e.pendingResOrder {
		if item.turnID == turnID {
			e.pendingResOrder = append(e.pendingResOrder[:i], e.pendingResOrder[i+1:]...)
			return item.res, true
		}
	}
	return control.Reservation{}, false
}

func (e *TutorEngine) releaseAllPendingReservations() {
	e.mu.Lock()
	items := e.pendingResOrder
	e.pendingResOrder = nil
	e.mu.Unlock()
	for _, item := range items {
		e.budget.ReleaseReservation(item.res)
	}
}

func (e *TutorEngine) isTurnEventFresh(eventEpoch uint64, turnID string) bool {
	if eventEpoch == 0 || turnID == "" {
		return false
	}
	if !e.epochs.IsValid(eventEpoch) || e.stop.Phase() != control.SessionPhaseActive {
		return false
	}
	e.mu.Lock()
	ok := e.activeTurnID == turnID && e.activeTurnEpoch == eventEpoch
	e.mu.Unlock()
	return ok
}

func (e *TutorEngine) handleToolCallCancelled(ev realtime.Event) {
	ids := ev.CancelledToolCallIDs
	if ev.ToolCallID != "" {
		ids = append(append([]string(nil), ids...), ev.ToolCallID)
	}
	if len(ids) == 0 {
		return
	}
	curEp := e.epochs.Current()
	var toRevoke []appliedToolOverlay

	e.mu.Lock()
	for _, id := range ids {
		if id == "" {
			continue
		}
		if len(e.cancelledToolCalls) < 256 {
			e.cancelledToolCalls[id] = curEp
		}
		if applied, ok := e.appliedToolOverlays[id]; ok {
			delete(e.appliedToolOverlays, id)
			if applied.epoch == curEp {
				toRevoke = append(toRevoke, applied)
			}
		}
	}
	e.mu.Unlock()

	if e.overlay == nil || len(toRevoke) == 0 {
		return
	}
	for _, rec := range toRevoke {
		if rec.hasUnnamed {
			e.overlay.ClearAll(curEp)
			return
		}
		if len(rec.namedIDs) == 0 {
			continue
		}
		clearItems := make([]OverlayBatchItem, 0, len(rec.namedIDs))
		for _, n := range rec.namedIDs {
			clearItems = append(clearItems, OverlayBatchItem{
				DisplayID: n.displayID,
				Command: dsl.AnnotationCommand{
					Op: dsl.AnnotClear,
					ID: n.id,
				},
			})
		}
		if e.revisions != nil {
			dispRev, targetRev := e.revisions.CurrentRevisions()
			_ = e.overlay.ApplyBatch(curEp, dispRev, targetRev, clearItems)
		}
	}
}

func (e *TutorEngine) isToolCallCancelled(epoch uint64, callID string) bool {
	if callID == "" {
		return false
	}
	e.mu.Lock()
	ep, ok := e.cancelledToolCalls[callID]
	e.mu.Unlock()
	return ok && ep >= epoch
}

func (e *TutorEngine) handleAnnotationBatch(ev realtime.Event) {
	if ev.AnnotationEnv.SessionID != ev.SessionID ||
		ev.AnnotationEnv.Epoch != ev.Epoch ||
		ev.AnnotationEnv.TurnID != ev.TurnID {
		e.emitDegraded(ev, "envelope_mismatch", "annotation envelope metadata disagrees with event")
		return
	}
	if e.isToolCallCancelled(ev.Epoch, ev.ToolCallID) {
		e.staleEventsDropped.Add(1)
		return
	}
	if e.overlay == nil {
		e.emitDegraded(ev, "overlay_unavailable", "no overlay sink registered")
		return
	}

	validated, err := dsl.ValidateAnnotationBatch(ev.AnnotationEnv, ev.Annotations)
	if err != nil {
		e.emitDegraded(ev, "annotation_invalid", err.Error())
		return
	}

	if e.revisions == nil {
		e.emitDegraded(ev, "stale_geometry", "live revision source unavailable")
		return
	}
	curDispRev, curTargetRev := e.revisions.CurrentRevisions()

	rec, err := e.frames.ResolveForAnnotation(ev.AnnotationEnv, ev.Epoch, curDispRev, curTargetRev)
	if err != nil {
		e.emitDegraded(ev, classifyResolveError(err), err.Error())
		return
	}

	// Stage and project ALL commands atomically before committing any of them (Codex P1-10).
	projected := make([]OverlayBatchItem, 0, len(validated))
	for _, cmd := range validated {
		items, code, pErr := e.projectCommand(ev.AnnotationEnv, rec, cmd)
		if pErr != nil {
			e.emitDegraded(ev, code, pErr.Error())
			return
		}
		projected = append(projected, items...)
	}

	if !e.isTurnEventFresh(ev.Epoch, ev.TurnID) || e.isToolCallCancelled(ev.Epoch, ev.ToolCallID) {
		e.staleEventsDropped.Add(1)
		return
	}

	// Atomic revision-fenced commit: compares (epoch, DisplayRevision, TargetRevision) under lock (Codex P1-10, P1-11).
	if err := e.overlay.ApplyBatch(ev.Epoch, rec.DisplayRevision, rec.TargetRevision, projected); err != nil {
		if !e.isTurnEventFresh(ev.Epoch, ev.TurnID) {
			e.staleEventsDropped.Add(1)
			return
		}
		e.emitDegraded(ev, "overlay_apply_failed", err.Error())
		return
	}
	if ev.ToolCallID != "" {
		var tracked appliedToolOverlay
		tracked.epoch = ev.Epoch
		tracked.dispRev = rec.DisplayRevision
		tracked.targetRev = rec.TargetRevision
		for _, it := range projected {
			if it.Command.Op == dsl.AnnotClear {
				continue
			}
			if it.Command.ID == "" {
				tracked.hasUnnamed = true
			} else {
				tracked.namedIDs = append(tracked.namedIDs, struct {
					displayID string
					id        string
				}{displayID: it.DisplayID, id: it.Command.ID})
			}
		}
		e.mu.Lock()
		if _, alreadyCancelled := e.cancelledToolCalls[ev.ToolCallID]; !alreadyCancelled {
			e.appliedToolOverlays[ev.ToolCallID] = tracked
		}
		e.mu.Unlock()
	}
	e.annotationsApplied.Add(uint64(len(projected)))
}

func (e *TutorEngine) projectCommand(
	env dsl.AnnotationEnvelope,
	rec realtime.SentFrameRecord,
	cmd dsl.AnnotationCommand,
) ([]OverlayBatchItem, string, error) {
	if cmd.Op == dsl.AnnotClear {
		if env.TileID != "" {
			if _, ok := findTile(rec.Layout, env.TileID); !ok {
				return nil, "unknown_tile", errors.New("requested clear tile not present in observation")
			}
			geom, ok := e.overlay.DisplayOverlayGeometry(env.TileID)
			if !ok {
				return nil, "display_unavailable", errors.New("overlay display unavailable")
			}
			if geom.GeometryRevision == 0 || geom.GeometryRevision != rec.DisplayRevision {
				return nil, "stale_geometry", errors.New("overlay geometry revision changed")
			}
			return []OverlayBatchItem{{DisplayID: env.TileID, Command: cmd}}, "", nil
		}
		out := make([]OverlayBatchItem, 0, len(rec.Layout.Tiles))
		for _, tile := range rec.Layout.Tiles {
			geom, ok := e.overlay.DisplayOverlayGeometry(tile.DisplayID)
			if !ok {
				return nil, "display_unavailable", errors.New("observation display unavailable for clear")
			}
			if geom.GeometryRevision == 0 || geom.GeometryRevision != rec.DisplayRevision {
				return nil, "stale_geometry", errors.New("overlay geometry revision changed")
			}
			out = append(out, OverlayBatchItem{DisplayID: tile.DisplayID, Command: cmd})
		}
		if len(out) == 0 {
			return nil, "display_unavailable", errors.New("no matching overlay display available for clear")
		}
		return out, "", nil
	}

	var targetTile domain.DisplayTransform
	var modelPts []domain.Point
	var modelRadius float64

	switch env.Space {
	case dsl.SpaceTileNorm:
		tile, ok := findTile(rec.Layout, env.TileID)
		if !ok {
			return nil, "unknown_tile", errors.New("requested tile_id not found in observation layout")
		}
		targetTile = tile
		content := tile.ContentTileRect()
		right := content.X + content.Width
		bottom := content.Y + content.Height
		modelPts = make([]domain.Point, len(cmd.Points))
		for i, pt := range cmd.Points {
			// Clamp final composed coordinate using math.Nextafter so floating-point rounding
			// near 1000 can NEVER land on the exclusive upper boundary (Codex P2-04).
			mx := clampHalfOpen(content.X+(pt.X/1000.0)*content.Width, content.X, right)
			my := clampHalfOpen(content.Y+(pt.Y/1000.0)*content.Height, content.Y, bottom)
			modelPts[i] = domain.Point{X: mx, Y: my}
		}
		if cmd.Op == dsl.AnnotCircle || cmd.Op == dsl.AnnotArc {
			modelRadius = cmd.Radius * math.Min(content.Width, content.Height) / 1000.0
		}

	case dsl.SpaceFramePx:
		modelPts = cmd.Points
		modelRadius = cmd.Radius
		for i, pt := range modelPts {
			mp, err := rec.Layout.MapModelPoint(pt)
			if err != nil {
				return nil, "projection_failed", fmt.Errorf("point[%d]: %w", i, err)
			}
			if env.TileID != "" && mp.DisplayID != env.TileID {
				return nil, "unknown_tile", errors.New("point resolved outside requested tile_id")
			}
			if i == 0 {
				tile, ok := findTile(rec.Layout, mp.DisplayID)
				if !ok {
					return nil, "unknown_tile", errors.New("resolved tile missing from layout")
				}
				targetTile = tile
			} else if mp.DisplayID != targetTile.DisplayID {
				return nil, "cross_display_shape", errors.New("annotation spans multiple displays")
			}
		}

	default:
		return nil, "annotation_invalid", errors.New("unsupported coord space")
	}

	geom, ok := e.overlay.DisplayOverlayGeometry(targetTile.DisplayID)
	if !ok {
		return nil, "display_unavailable", errors.New("overlay display not bound")
	}
	if !geom.LogicalSize.Valid() || !geom.OverlayInset.Valid() {
		return nil, "display_unavailable", errors.New("overlay display geometry invalid")
	}
	// Fail closed when overlay geometry revision is zero or disagrees with observation (Codex P1-09).
	if geom.GeometryRevision == 0 || geom.GeometryRevision != rec.DisplayRevision {
		return nil, "stale_geometry", errors.New("overlay display geometry revision changed since observation")
	}

	projectedPts := make([]domain.Point, len(modelPts))
	for i, pt := range modelPts {
		mp, err := rec.Layout.MapModelPointToOverlay(pt, geom.LogicalSize, geom.OverlayInset)
		if err != nil {
			return nil, "projection_failed", fmt.Errorf("point[%d] overlay projection failed: %w", i, err)
		}
		if mp.DisplayID != targetTile.DisplayID {
			return nil, "cross_display_shape", errors.New("point projected to unexpected display")
		}
		projectedPts[i] = mp.OverlayLocal
	}

	projectedCmd := cmd
	projectedCmd.Points = projectedPts
	if cmd.Op == dsl.AnnotCircle || cmd.Op == dsl.AnnotArc {
		scale, ok := computeTileRadiusScale(targetTile, geom.LogicalSize)
		if !ok {
			return nil, "anisotropic_scale", errors.New("anisotropic display transform exceeds circle fidelity bound")
		}
		r := modelRadius * scale
		if math.IsNaN(r) || math.IsInf(r, 0) || r <= 0 || r > dsl.MaxAnnotationRadius {
			return nil, "projection_failed", errors.New("projected radius invalid")
		}
		projectedCmd.Radius = r
	}

	sanitized, err := dsl.ValidateAnnotation(projectedCmd)
	if err != nil {
		return nil, "projection_failed", err
	}
	if len(rec.SensitiveRects) > 0 {
		if err := dsl.ValidateNotOverPasswordRects(sanitized, rec.SensitiveRects); err != nil {
			return nil, "annotation_over_sensitive_rect", err
		}
	}
	return []OverlayBatchItem{{DisplayID: targetTile.DisplayID, Command: sanitized}}, "", nil
}

func (e *TutorEngine) emitDegraded(ev realtime.Event, code, detail string) {
	e.annotationsDegraded.Add(1)
	if e.callbacks.OnDegradedNotice != nil {
		cb := e.callbacks.OnDegradedNotice
		notice := DegradedNotice{
			Epoch:         ev.Epoch,
			TurnID:        ev.TurnID,
			ObservationID: ev.AnnotationEnv.ObservationID,
			Code:          code,
			Detail:        detail,
		}
		e.enqueueCallback(func() { cb(notice) })
	}
}

func (e *TutorEngine) validateAndPrepareObservation(
	in domain.ObservationSnapshot,
	source ObservationSource,
	curEpoch uint64,
) (domain.ObservationSnapshot, error) {
	if !e.policy.ScreenSharingAllowed() {
		return domain.ObservationSnapshot{}, ErrScreenSharingDisabled
	}
	caps := e.provider.Capabilities()
	if !caps.SupportsOnDemandTurnImage {
		return domain.ObservationSnapshot{}, ErrImageNotSupported
	}

	// Self-pollution and sensitive foreground/modal windows trigger fail-closed SafetyStop (Codex P0-04 B).
	if in.SelfPolluted {
		e.dispatchStop(control.StopRequest{
			Source: control.StopSourceSelfPollution,
			Mode:   control.StopModeSafetyPause,
			Detail: "observation self-pollution detected",
		})
		return domain.ObservationSnapshot{}, ErrSelfPollutedObservation
	}
	if in.ActiveWindow.IsSecureInput || in.ActiveWindow.SensitiveApp ||
		(in.TopModalWindow != nil && (in.TopModalWindow.IsSecureInput || in.TopModalWindow.SensitiveApp)) {
		e.dispatchStop(control.StopRequest{
			Source: control.StopSourceSensitiveWindow,
			Mode:   control.StopModeSafetyPause,
			Detail: "sensitive or secure-input window detected on observation",
		})
		return domain.ObservationSnapshot{}, ErrSensitiveObservation
	}

	// Enforce exclusion-health verification for physical captures; offline synthetic sandbox is restricted to MockProvider (Codex P0-04 C).
	switch source {
	case SourceOfflineSandbox:
		if e.policy.Provider() != config.ProviderMock {
			return domain.ObservationSnapshot{}, ErrExclusionUnverified
		}
	case SourcePhysicalCapture:
		if e.exclusionHealth == nil || !e.exclusionHealth.CanUpload() {
			return domain.ObservationSnapshot{}, ErrExclusionUnverified
		}
	default:
		return domain.ObservationSnapshot{}, ErrExclusionUnverified
	}

	// Require explicit, exact capture-time provenance — NEVER invent session or epoch (Codex P0-03).
	if in.SessionID != e.policy.SessionID() || in.Epoch == 0 || in.Epoch != curEpoch {
		return domain.ObservationSnapshot{}, ErrStaleTurnEpoch
	}
	if in.DisplayRevision == 0 || in.TargetRevision == 0 {
		return domain.ObservationSnapshot{}, ErrStaleTurnEpoch
	}
	if err := in.Layout.Validate(); err != nil {
		return domain.ObservationSnapshot{}, err
	}
	if in.Layout.TopologyRevision != in.DisplayRevision {
		return domain.ObservationSnapshot{}, ErrStaleTurnEpoch
	}

	// Enforce frozen display-sharing scope accurately across all ShareModes (Codex P0-04 A).
	if err := e.validateObservationDisplays(in.Layout.Tiles); err != nil {
		return domain.ObservationSnapshot{}, err
	}

	// Enforce JPEG presence, raw policy byte cap, provider Base64 cap, and decoded dimension agreement (Codex P1-14).
	if len(in.EncodedJPEG) == 0 {
		return domain.ObservationSnapshot{}, ErrInvalidObservationPayload
	}
	if maxRaw := e.policy.MaxJPEGBytes(); maxRaw > 0 && len(in.EncodedJPEG) > maxRaw {
		return domain.ObservationSnapshot{}, ErrObservationTooLarge
	}
	b64Bytes := ((len(in.EncodedJPEG) + 2) / 3) * 4
	if caps.MaxImageBase64Bytes > 0 && b64Bytes > caps.MaxImageBase64Bytes {
		return domain.ObservationSnapshot{}, ErrObservationTooLarge
	}
	imgCfg, err := jpeg.DecodeConfig(bytes.NewReader(in.EncodedJPEG))
	if err != nil {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: %v", ErrInvalidObservationPayload, err)
	}
	if float64(imgCfg.Width) != in.Layout.EncodedSize.Width || float64(imgCfg.Height) != in.Layout.EncodedSize.Height {
		return domain.ObservationSnapshot{}, ErrInvalidObservationPayload
	}

	return cloneObservation(in), nil
}

func (e *TutorEngine) validateObservationDisplays(tiles []domain.DisplayTransform) error {
	if len(tiles) == 0 {
		return ErrUnauthorizedDisplay
	}
	authIDs := e.policy.AuthorizedDisplayIDs()

	switch e.policy.ShareMode() {
	case domain.SharePinnedDisplay:
		if len(tiles) != 1 || len(authIDs) != 1 || tiles[0].DisplayID != authIDs[0] {
			return ErrUnauthorizedDisplay
		}
		return nil

	case domain.ShareFollowActive:
		primaryCount := 0
		for _, t := range tiles {
			if t.IsPrimaryActive {
				primaryCount++
			}
			if authIDs != nil && !slices.Contains(authIDs, t.DisplayID) {
				return ErrUnauthorizedDisplay
			}
		}
		if primaryCount != 1 {
			return ErrUnauthorizedDisplay
		}
		if len(tiles) == 1 {
			return nil
		}
		// Secondary tile under ShareFollowActive requires BOTH IncludeSecondaryTile AND explicit display allowlist (matching privacy/pipeline.go).
		if !e.policy.IncludeSecondaryTile() || authIDs == nil || len(tiles) > 2 {
			return ErrUnauthorizedDisplay
		}
		return nil

	case domain.ShareExplicitDisplays:
		if len(authIDs) == 0 {
			return ErrUnauthorizedDisplay
		}
		if len(tiles) > 1 && !e.policy.IncludeSecondaryTile() {
			return ErrUnauthorizedDisplay
		}
		if len(tiles) > 2 {
			return ErrUnauthorizedDisplay
		}
		for _, t := range tiles {
			if !slices.Contains(authIDs, t.DisplayID) {
				return ErrUnauthorizedDisplay
			}
		}
		return nil

	default:
		return ErrUnauthorizedDisplay
	}
}

func cloneObservation(in domain.ObservationSnapshot) domain.ObservationSnapshot {
	out := in
	out.Layout.Tiles = slices.Clone(in.Layout.Tiles)
	out.EncodedJPEG = slices.Clone(in.EncodedJPEG)
	if in.TopModalWindow != nil {
		cp := *in.TopModalWindow
		out.TopModalWindow = &cp
	}
	return out
}

func findTile(layout domain.CompositionLayout, displayID string) (domain.DisplayTransform, bool) {
	for _, t := range layout.Tiles {
		if t.DisplayID == displayID {
			return t, true
		}
	}
	return domain.DisplayTransform{}, false
}

// computeTileRadiusScale computes the isotropic scale factor converting a distance in
// composed model pixels inside tile into local MyGo Overlay DIPs, rejecting materially
// anisotropic scaling (>5% axis distortion) so circles never silently distort (Codex P2-05).
func computeTileRadiusScale(tile domain.DisplayTransform, overlayLogicalSize domain.Size) (float64, bool) {
	content := tile.ContentTileRect()
	var dispPhysPerModelX, dispPhysPerModelY float64
	if tile.RotationDegrees == 90 || tile.RotationDegrees == 270 {
		dispPhysPerModelX = tile.CropRect.Height / content.Width
		dispPhysPerModelY = tile.CropRect.Width / content.Height
	} else {
		dispPhysPerModelX = tile.CropRect.Width / content.Width
		dispPhysPerModelY = tile.CropRect.Height / content.Height
	}
	dipPerModelX := dispPhysPerModelX * (overlayLogicalSize.Width / tile.PhysicalBounds.Width)
	dipPerModelY := dispPhysPerModelY * (overlayLogicalSize.Height / tile.PhysicalBounds.Height)
	if dipPerModelX <= 0 || dipPerModelY <= 0 || math.IsNaN(dipPerModelX) || math.IsNaN(dipPerModelY) || math.IsInf(dipPerModelX, 0) || math.IsInf(dipPerModelY, 0) {
		return 0, false
	}
	lo := math.Min(dipPerModelX, dipPerModelY)
	hi := math.Max(dipPerModelX, dipPerModelY)
	if hi/lo > maxAnisotropicScaleRatio {
		return 0, false
	}
	return math.Sqrt(dipPerModelX * dipPerModelY), true
}

func clampHalfOpen(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	upper := math.Nextafter(hi, lo)
	if v > upper {
		return upper
	}
	return v
}

func computeAudioSeconds(bytes int64, sampleRateHz int) float64 {
	if bytes <= 0 {
		return 0
	}
	if sampleRateHz <= 0 {
		return float64(bytes) / float64(defaultAudioBytesPerSec)
	}
	return float64(bytes) / float64(sampleRateHz*2)
}

func estimateTurnReservation(text string, audioBytes int64, hasImage bool, prov config.ProviderID) (inTokens, outTokens int64, estCostUSD float64) {
	inTokens = int64(len(text)/4) + 32
	if audioBytes > 0 {
		inTokens += int64(computeAudioSeconds(audioBytes, defaultMicSampleRateHz) * 32)
	}
	if hasImage {
		inTokens += defaultEstTurnImageTokens
	}
	outTokens = defaultEstTurnOutTokens
	if prov == config.ProviderMock {
		return inTokens, outTokens, 0
	}
	// Conservative worst-case pre-flight cost estimate for cloud providers before confirmed usage settles.
	estCostUSD = float64(inTokens)*0.000004 + float64(outTokens)*0.000016
	return inTokens, outTokens, estCostUSD
}

func classifyResolveError(err error) string {
	switch {
	case errors.Is(err, realtime.ErrObservationStaleGeometry):
		return "stale_geometry"
	case errors.Is(err, realtime.ErrStaleAnnotationEpoch):
		return "stale_epoch"
	case errors.Is(err, realtime.ErrUnknownObservation):
		return "unknown_observation"
	case errors.Is(err, realtime.ErrObservationMismatch):
		return "observation_mismatch"
	default:
		return "resolve_failed"
	}
}
