package broker

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/web-casa/divemakeup/internal/decision"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
	"github.com/web-casa/divemakeup/internal/ports"
	"github.com/web-casa/divemakeup/internal/privacy"
	"github.com/web-casa/divemakeup/internal/telemetry"
)

const (
	defaultApprovalTTL          = 45 * time.Second
	defaultMaxObservationAge    = 5 * time.Second
	defaultMaxPendingChallenges = 32
	defaultMaxTrackedActions    = 4096
	maxActionKeys               = 8
	maxActionTextBytes          = 4096
	maxScrollDelta              = 10000.0
	maxCoordAbs                 = 1_000_000.0

	// DefaultPostApprovalFocusWait is the bounded one-shot wait for the target window to regain
	// OS focus after the isolated approval window dismisses (v0.5.1 Batch 1.1).
	DefaultPostApprovalFocusWait = 400 * time.Millisecond
	// MaxPostApprovalFocusWait is the hard upper bound on post-approval target focus recovery.
	MaxPostApprovalFocusWait = 400 * time.Millisecond
	postApprovalPollInterval = 25 * time.Millisecond
)

var (
	ErrNoWriteLease         = errors.New("broker: principal does not hold active write lease")
	ErrWriteLeaseConflict   = errors.New("broker: another principal already holds the write lease")
	ErrStaleEpoch           = errors.New("broker: stale execution epoch")
	ErrMonitorUnhealthy     = errors.New("broker: takeover monitor unhealthy (fail-closed)")
	ErrQuietPeriodActive    = errors.New("broker: human quiet period active")
	ErrApprovalRoleRequired = errors.New("broker: only isolated RoleApproval may submit approval decisions")
	ErrApprovalSinkMissing  = errors.New("broker: isolated approval sink not configured (fail-closed)")
	ErrInvalidApproval      = errors.New("broker: approval challenge invalid, expired, policy-changed, or already consumed")
	ErrTargetVerification   = errors.New("broker: pre-dispatch target verification failed")
	ErrDuplicateActionID    = errors.New("broker: duplicate action ID already processed or pending")
	ErrMissingActionID      = errors.New("broker: action ID is required")
	ErrUnknownActionID      = errors.New("broker: unknown action ID")
	ErrUnsupportedAction    = errors.New("broker: unsupported or malformed desktop action")
	ErrHumanManualRequired  = errors.New("broker: irreversible L3 action must be completed manually by the user")
	ErrDeadlineExpired      = errors.New("broker: proposal deadline expired")
	ErrTooManyPending       = errors.New("broker: too many pending approval challenges")
	ErrActionCapacity       = errors.New("broker: tracked action deduplication capacity exceeded")
	ErrLedgerDegraded       = errors.New("broker: input ledger degraded after persistence/release failure (fail-closed)")
	ErrBrokerDraining       = errors.New("broker: safety broker is draining for shutdown (latched fail-closed)")
)

// Compile-time check that SafetyBroker satisfies ports.ActionProposer without leaking secrets.
var _ ports.ActionProposer = (*SafetyBroker)(nil)

// Executor is the private OS input sink owned exclusively by SafetyBroker.
// No Runtime, Tutor, UI, or MCP component can obtain this interface.
type Executor interface {
	Execute(ctx context.Context, act domain.Action) (domain.Outcome, error)
	ReleaseKey(key string) error
	ReleaseButton(button string) error
}

// TargetVerifier performs fresh observation right before OS input submission (and again after approval)
// to verify window instance identity, absence of occluding modals, local visual digest, and UIPI bounds.
type TargetVerifier func(ctx context.Context, proposal domain.ActionProposal) (domain.ObservationSnapshot, error)

// PatchSampler optionally captures a fresh RGBA frame of the target display so SafetyBroker can
// execute VerifyTargetPatchStable right before pointer dispatch (Codex P0-2).
type PatchSampler func(ctx context.Context, proposal domain.ActionProposal) (*image.RGBA, error)

// ApprovalPrompt is an immutable value delivered exclusively to the isolated cmd/dive-approval process.
// It is NEVER returned to the proposing Runtime, UI, or MCP caller.
type ApprovalPrompt struct {
	ChallengeID          string
	ChallengeNonce       string
	SessionID            string
	Epoch                uint64
	PrincipalID          string
	ActionID             string
	ActionDigest         string
	TargetWindowID       string
	TargetAppID          string
	TargetTitle          string
	PolicyRevision       uint64
	EffectiveRisk        domain.ActionRisk
	NeedsHand            bool
	TypedEcho            string
	SensitiveRedacted    bool
	RequireScrollConfirm bool
	Summary              string
	ExpiresAt            time.Time
}

// ApprovalSubmission is returned ONLY by the isolated cmd/dive-approval process over authenticated IPC.
type ApprovalSubmission struct {
	ChallengeID    string
	ChallengeNonce string
	Epoch          uint64
	Approved       bool
	Origin         ApprovalOrigin // Defaults to OriginPhysicalPointer for RoleApproval; OriginVoice rejected for needsHand.
	SubmittedAt    time.Time
}

// StopTiming captures the measurable four-stage emergency stop metrics (T0 -> T1 -> T2 -> T3).
type StopTiming struct {
	T0Observed time.Time
	T1Revoked  time.Time
	T2Stopped  time.Time
	T3Cleaned  time.Time
	T0ToT1     time.Duration
	T0ToT2     time.Duration
	T0ToT3     time.Duration
	OldEpoch   uint64
	NewEpoch   uint64
	CleanupErr error
}

type actionState uint8

const (
	actionPending actionState = iota + 1
	actionDispatching
	actionFinished
	actionUnknown
)

type actionRecord struct {
	state        actionState
	outcome      domain.Outcome
	irreversible bool
	principalID  string
	leaseGen     uint64
	challengeID  string
	recordedAt   time.Time
}

type approvalTarget struct {
	Window          domain.WindowIdentity
	DisplayRevision uint64
	TargetRevision  uint64
	RegionDigest    string
	BeforeFrame     *image.RGBA
}

type pendingChallenge struct {
	challengeID    string
	challengeNonce string
	sessionID      string
	epoch          uint64
	leaseGen       uint64
	principalID    string
	principalRole  domain.PrincipalRole
	actionID       string
	actionDigest   string
	policyRevision uint64
	effectiveRisk  domain.ActionRisk
	needsHand      bool
	irreversible   bool
	target         approvalTarget
	expiresAt      time.Time // monotonic clock preserved
	proposal       domain.ActionProposal
	consumed       bool
}

// SafetyBroker is the single trusted login-session arbiter that owns:
//  1. Exclusive write-control lease arbitration across Desktop & MCP clients;
//  2. Monotonic Epoch revocation & takeover monitor health fail-closed gating;
//  3. Challenge-nonce single-use approval verification (isolated from UI/Runtime);
//  4. Serial OS action scheduling, pre-dispatch target verification, and InputLedger ownership.
type SafetyBroker struct {
	sessionID              string
	epochs                 *domain.EpochController
	ledger                 *InputLedger
	quiet                  *QuietPeriodGuard
	decider                decision.Engine
	executor               Executor
	verifier               TargetVerifier
	patchSampler           PatchSampler
	preDispatchSettleDelay time.Duration
	postApprovalFocusWait  time.Duration
	approvalSink           func(ApprovalPrompt)
	onChallengesEmpty      func()
	telemetry              *telemetry.Recorder
	approvalTTL            time.Duration
	maxObservationAge      time.Duration
	maxPendingChallenges   int
	maxTrackedActions      int
	nowFn                  func() time.Time

	policyRevision   atomic.Uint64
	monitorHealthy   atomic.Bool
	conservativeMode atomic.Bool
	stopping         atomic.Bool
	draining         atomic.Bool
	ledgerDegraded   atomic.Bool

	// Lock ordering: dispatchMu -> mu (never acquire dispatchMu while holding mu).
	dispatchMu sync.Mutex

	cancelMu         sync.Mutex
	inflightCancel   context.CancelFunc
	inflightActionID string
	inflightLeaseGen uint64

	mu                      sync.Mutex
	writeOwnerID            string
	writeOwnerRole          domain.PrincipalRole
	writeOwnerInstGen       uint64
	writeOwnerDisconnecting bool
	leaseGen                uint64
	challenges              map[string]*pendingChallenge
	actions                 map[string]actionRecord
	approvalPolicy          *ApprovalPolicyController
	webTaint                *WebTaintTracker
	retryGuard              *DispatchedNoRetryGuard
}

// Config configures the sole trusted SafetyBroker instance.
// Zero values are strictly fail-closed:
//   - Conservative approval is ENABLED by default (set RelaxedApproval=true to relax L2 interactive prompts).
//   - Takeover monitor starts UNHEALTHY by default until SetTakeoverMonitorHealthy(true) is called.
//   - Verifier and Executor are mandatory.
type Config struct {
	SessionID              string
	Epochs                 *domain.EpochController
	Ledger                 *InputLedger
	Quiet                  *QuietPeriodGuard
	Decider                decision.Engine
	Executor               Executor
	Verifier               TargetVerifier
	PatchSampler           PatchSampler
	PreDispatchSettleDelay time.Duration // Clamped <= MaxPreDispatchSettleDelay (150ms); waits BEFORE final sample (Codex P0-2).
	PostApprovalFocusWait  time.Duration // Clamped <= MaxPostApprovalFocusWait (400ms); bounded one-shot focus recovery after approval dismissal.
	ApprovalSink           func(ApprovalPrompt)
	OnChallengesEmpty      func() // Invoked whenever pending approval challenges become empty (Codex P1-22).
	Telemetry              *telemetry.Recorder
	ApprovalTTL            time.Duration
	MaxObservationAge      time.Duration
	MaxPendingChallenges   int
	MaxTrackedActions      int
	RelaxedApproval        bool
	NowFn                  func() time.Time
}

// NewSafetyBroker creates a strictly fail-closed SafetyBroker.
func NewSafetyBroker(cfg Config) (*SafetyBroker, error) {
	if strings.TrimSpace(cfg.SessionID) == "" {
		return nil, errors.New("broker: non-empty SessionID is required")
	}
	if cfg.Executor == nil {
		return nil, errors.New("broker: executor is required")
	}
	if cfg.Verifier == nil {
		return nil, errors.New("broker: target verifier is required (fail-closed)")
	}
	if cfg.Epochs == nil {
		cfg.Epochs = domain.NewEpochController()
	}
	if cfg.Ledger == nil {
		cfg.Ledger = NewInputLedger(cfg.SessionID, cfg.Epochs.Current(), "")
	}
	if cfg.Quiet == nil {
		cfg.Quiet = NewQuietPeriodGuard(DefaultQuietPeriodConfig())
	}
	if cfg.Decider == nil {
		cfg.Decider = decision.NewLocalDecider()
	}
	if cfg.Telemetry == nil {
		cfg.Telemetry = telemetry.NewRecorder(1024)
	}
	if cfg.ApprovalTTL <= 0 {
		cfg.ApprovalTTL = defaultApprovalTTL
	}
	if cfg.MaxObservationAge <= 0 {
		cfg.MaxObservationAge = defaultMaxObservationAge
	}
	if cfg.MaxPendingChallenges <= 0 {
		cfg.MaxPendingChallenges = defaultMaxPendingChallenges
	}
	if cfg.MaxTrackedActions <= 0 {
		cfg.MaxTrackedActions = defaultMaxTrackedActions
	}
	nowFn := cfg.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}

	settleDelay := cfg.PreDispatchSettleDelay
	if settleDelay < 0 {
		settleDelay = 0
	}
	if settleDelay > MaxPreDispatchSettleDelay {
		settleDelay = MaxPreDispatchSettleDelay
	}
	focusWait := cfg.PostApprovalFocusWait
	if focusWait < 0 {
		focusWait = 0
	}
	if focusWait > MaxPostApprovalFocusWait {
		focusWait = MaxPostApprovalFocusWait
	}

	b := &SafetyBroker{
		sessionID:              cfg.SessionID,
		epochs:                 cfg.Epochs,
		ledger:                 cfg.Ledger,
		quiet:                  cfg.Quiet,
		decider:                cfg.Decider,
		executor:               cfg.Executor,
		verifier:               cfg.Verifier,
		patchSampler:           cfg.PatchSampler,
		preDispatchSettleDelay: settleDelay,
		postApprovalFocusWait:  focusWait,
		approvalSink:           cfg.ApprovalSink,
		onChallengesEmpty:      cfg.OnChallengesEmpty,
		telemetry:              cfg.Telemetry,
		approvalTTL:            cfg.ApprovalTTL,
		maxObservationAge:      cfg.MaxObservationAge,
		maxPendingChallenges:   cfg.MaxPendingChallenges,
		maxTrackedActions:      cfg.MaxTrackedActions,
		nowFn:                  nowFn,
		challenges:             make(map[string]*pendingChallenge),
		actions:                make(map[string]actionRecord),
		approvalPolicy:         NewApprovalPolicyController(),
		webTaint:               &WebTaintTracker{},
		retryGuard:             NewDispatchedNoRetryGuard(),
	}
	if cfg.RelaxedApproval {
		_ = b.approvalPolicy.SetTier(ApprovalTierRelaxedSafe)
	}
	b.policyRevision.Store(1)
	b.monitorHealthy.Store(false) // Fail-closed until takeover monitor reports healthy.
	b.conservativeMode.Store(!cfg.RelaxedApproval)
	return b, nil
}

// IsDraining reports whether the broker has latched permanent shutdown draining.
func (b *SafetyBroker) IsDraining() bool {
	return b.draining.Load()
}

// BeginDrainAndShutdown permanently latches draining=true so NO new write leases, proposals,
// approvals, or peer provisioning can ever succeed, clears active leases/challenges, revokes
// epoch, cancels in-flight dispatch, and releases app-owned InputLedger state (Codex P1).
func (b *SafetyBroker) BeginDrainAndShutdown(reason domain.RevocationReason, detail string) StopTiming {
	b.draining.Store(true)
	b.mu.Lock()
	b.writeOwnerID = ""
	b.writeOwnerRole = ""
	b.writeOwnerInstGen = 0
	b.writeOwnerDisconnecting = false
	b.leaseGen++
	b.mu.Unlock()
	return b.HandleTakeover(reason, detail)
}

// CurrentEpoch returns the active monotonic epoch.
func (b *SafetyBroker) CurrentEpoch() uint64 {
	return b.epochs.Current()
}

// PolicyRevision returns the current policy version.
func (b *SafetyBroker) PolicyRevision() uint64 {
	return b.policyRevision.Load()
}

// BumpPolicyRevision increments the policy version, automatically invalidating all older pending approvals.
func (b *SafetyBroker) BumpPolicyRevision() uint64 {
	rev := b.policyRevision.Add(1)
	b.mu.Lock()
	for id, ch := range b.challenges {
		if ch.policyRevision != rev {
			b.finishPendingActionLocked(ch.actionID, domain.OutcomeRejected)
			delete(b.challenges, id)
		}
	}
	b.mu.Unlock()
	return rev
}

// SetConservativeMode toggles conservative approval policy (L2 interactive actions require approval).
func (b *SafetyBroker) SetConservativeMode(enabled bool) {
	prev := b.conservativeMode.Swap(enabled)
	if prev != enabled {
		b.BumpPolicyRevision()
	}
}

// SetTakeoverMonitorHealthy updates monitor health. Any transition to unhealthy
// immediately fails closed by revoking the current epoch, canceling in-flight dispatch,
// and releasing app-owned InputLedger keys/buttons (Codex P1-15).
func (b *SafetyBroker) SetTakeoverMonitorHealthy(healthy bool) {
	prev := b.monitorHealthy.Swap(healthy)
	if prev && !healthy {
		_ = b.HandleTakeover(domain.RevokeHealthUnhealthy, "takeover monitor became unhealthy")
	}
}

// SetApprovalTier updates the active approval tier (rejecting forbidden "never" tier fail-closed)
// and bumps policyRevision so pending challenges cannot bypass the updated policy.
func (b *SafetyBroker) SetApprovalTier(tier ApprovalTier) error {
	if b.approvalPolicy == nil {
		b.approvalPolicy = NewApprovalPolicyController()
	}
	if err := b.approvalPolicy.SetTier(tier); err != nil {
		return err
	}
	b.BumpPolicyRevision()
	return nil
}

// ResetApprovalPolicyOnModelSwitch restores standard approval tier whenever the model changes.
func (b *SafetyBroker) ResetApprovalPolicyOnModelSwitch() {
	if b.approvalPolicy != nil {
		b.approvalPolicy.ResetOnModelSwitch()
	}
	b.BumpPolicyRevision()
}

// ResetWebTaint clears session web taint on explicit fresh user session reset.
func (b *SafetyBroker) ResetWebTaint() {
	if b.webTaint != nil {
		b.webTaint.Reset()
	}
}

// AcquireWriteLease grants exclusive write control to one authenticated principal in this login session.
func (b *SafetyBroker) AcquireWriteLease(principalID string, role domain.PrincipalRole) error {
	return b.acquireWriteLeaseInternal(principalID, role, 0)
}

// AcquireWriteLeaseForPrincipal binds the write lease to an IPC-verified principal instance generation,
// preventing reconnected processes with the same name from silently inheriting a stale lease.
func (b *SafetyBroker) AcquireWriteLeaseForPrincipal(caller ipc.VerifiedPrincipal) error {
	if caller.InstanceGen == 0 {
		return errors.New("broker: verified principal must have non-zero InstanceGen")
	}
	return b.acquireWriteLeaseInternal(caller.PrincipalID, caller.Role, caller.InstanceGen)
}

func (b *SafetyBroker) acquireWriteLeaseInternal(principalID string, role domain.PrincipalRole, instGen uint64) error {
	if b.draining.Load() {
		return ErrBrokerDraining
	}
	if strings.TrimSpace(principalID) == "" {
		return errors.New("broker: non-empty principalID is required for write lease")
	}
	if !validWriterRole(role) {
		return fmt.Errorf("broker: role %q is not permitted to acquire a write lease", role)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// Re-check draining inside b.mu to eliminate check-then-act race with BeginDrainAndShutdown (Codex P1-11).
	if b.draining.Load() {
		return ErrBrokerDraining
	}
	if b.writeOwnerID != "" {
		if b.writeOwnerDisconnecting || b.writeOwnerID != principalID || b.writeOwnerRole != role || b.writeOwnerInstGen != instGen {
			return fmt.Errorf("%w: held by %s (%s)", ErrWriteLeaseConflict, b.writeOwnerID, b.writeOwnerRole)
		}
		return nil
	}
	b.leaseGen++
	b.writeOwnerID = principalID
	b.writeOwnerRole = role
	b.writeOwnerInstGen = instGen
	b.writeOwnerDisconnecting = false
	return nil
}

// OnPrincipalDisconnect immediately revokes the principal's write lease, increments Epoch,
// cancels any in-flight dispatch, and expires pending approval challenges owned by that principal.
func (b *SafetyBroker) OnPrincipalDisconnect(principalID string) {
	b.onPrincipalDisconnectInternal(principalID, 0, false)
}

// OnPrincipalInstanceDisconnect revokes the lease only if the disconnected process matches instGen.
func (b *SafetyBroker) OnPrincipalInstanceDisconnect(principalID string, instGen uint64) {
	b.onPrincipalDisconnectInternal(principalID, instGen, true)
}

func (b *SafetyBroker) onPrincipalDisconnectInternal(principalID string, instGen uint64, matchInst bool) {
	if principalID == "" {
		return
	}
	b.mu.Lock()
	wasOwner := !b.writeOwnerDisconnecting && b.writeOwnerID == principalID && (!matchInst || b.writeOwnerInstGen == instGen)
	ownerInst := b.writeOwnerInstGen
	if wasOwner {
		// Invalidate the disconnecting owner's leaseGen immediately so its in-flight
		// proposals/approvals cannot proceed, while keeping writeOwnerID occupied until
		// HandleTakeover finishes revoking the old epoch and releasing held inputs.
		// This linearizes lease handoff so the next writer never acquires a lease at a
		// pre-takeover epoch or gets its inputs released by the previous writer's cleanup.
		b.writeOwnerDisconnecting = true
		b.leaseGen++
	}
	clearedChallenges := false
	for id, ch := range b.challenges {
		if ch.principalID == principalID {
			b.finishPendingActionLocked(ch.actionID, domain.OutcomeRejected)
			delete(b.challenges, id)
			clearedChallenges = true
		}
	}
	emptyNow := clearedChallenges && len(b.challenges) == 0
	b.mu.Unlock()

	if emptyNow && b.onChallengesEmpty != nil {
		b.onChallengesEmpty()
	}
	if wasOwner {
		// Release any held keys/buttons owned by the disconnected writer BEFORE exposing the free lease.
		_ = b.HandleTakeover(domain.RevokeMCPControlChange, "write-lease owner disconnected")
		b.mu.Lock()
		if b.writeOwnerID == principalID && (!matchInst || b.writeOwnerInstGen == ownerInst) {
			b.writeOwnerID = ""
			b.writeOwnerRole = ""
			b.writeOwnerInstGen = 0
			b.writeOwnerDisconnecting = false
		}
		b.mu.Unlock()
	}
}

// ActionStatusForPrincipal returns the broker-authoritative outcome for actionID strictly
// when actionID was proposed by principalID (Pi P1-4).
func (b *SafetyBroker) ActionStatusForPrincipal(principalID, actionID string) (domain.Outcome, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rec, ok := b.actions[actionID]
	if !ok || (rec.principalID != "" && rec.principalID != principalID) {
		return domain.OutcomeNotStarted, false
	}
	return rec.outcome, true
}

// CancelPrincipalAction performs exact action-bound and lease-generation-bound cancellation (Codex P1-5, Pi P1-1).
// Unknown, cross-principal, or already-finished action IDs NEVER revoke the global epoch, disturb unrelated
// in-flight actions/challenges, or touch the InputLedger.
func (b *SafetyBroker) CancelPrincipalAction(caller ipc.VerifiedPrincipal, actionID string) (bool, uint64, error) {
	actionID = strings.TrimSpace(actionID)
	if actionID == "" {
		return false, b.epochs.Current(), ErrMissingActionID
	}
	if caller.PrincipalID == "" || caller.InstanceGen == 0 || !validWriterRole(caller.Role) {
		return false, b.epochs.Current(), ErrNoWriteLease
	}

	b.mu.Lock()
	isOwner := b.writeOwnerID == caller.PrincipalID &&
		b.writeOwnerRole == caller.Role &&
		b.writeOwnerInstGen == caller.InstanceGen
	if !isOwner {
		b.mu.Unlock()
		return false, b.epochs.Current(), ErrNoWriteLease
	}
	leaseGen := b.leaseGen
	rec, exists := b.actions[actionID]
	if !exists || (rec.principalID != "" && rec.principalID != caller.PrincipalID) || (rec.leaseGen != 0 && rec.leaseGen != leaseGen) {
		b.mu.Unlock()
		return false, b.epochs.Current(), ErrUnknownActionID
	}
	switch rec.state {
	case actionFinished, actionUnknown:
		confirmed := rec.outcome == domain.OutcomeRejected || rec.outcome == domain.OutcomeFailed
		b.mu.Unlock()
		return confirmed, b.epochs.Current(), nil
	case actionPending:
		// Cancel ONLY this pending action and its associated challenge without touching unrelated actions or epoch!
		if rec.challengeID != "" {
			if ch, ok := b.challenges[rec.challengeID]; ok && ch.actionID == actionID && ch.leaseGen == leaseGen {
				delete(b.challenges, rec.challengeID)
			}
		}
		b.finishPendingActionLocked(actionID, domain.OutcomeRejected)
		b.mu.Unlock()
		return true, b.epochs.Current(), nil
	}
	b.mu.Unlock()

	// rec.state == actionDispatching: cancel ONLY if this exact (actionID, leaseGen) is currently executing.
	b.cancelMu.Lock()
	matchedInflight := b.inflightActionID == actionID && b.inflightLeaseGen == leaseGen && b.inflightCancel != nil
	var targetCancel context.CancelFunc
	if matchedInflight {
		targetCancel = b.inflightCancel
	}
	b.cancelMu.Unlock()

	if !matchedInflight {
		// Dispatch already finished between lock releases; inspect final outcome without touching unrelated actions.
		b.mu.Lock()
		finalRec, ok := b.actions[actionID]
		b.mu.Unlock()
		confirmed := ok && (finalRec.outcome == domain.OutcomeRejected || finalRec.outcome == domain.OutcomeFailed)
		return confirmed, b.epochs.Current(), nil
	}

	ev := b.epochs.Revoke(domain.RevokeApprovalCancelled, "principal cancelled active action")
	targetCancel()

	b.dispatchMu.Lock()
	cleanupErr := b.ledger.ReleaseOwned(ev.NewEpoch, b.executor.ReleaseKey, b.executor.ReleaseButton)
	if cleanupErr != nil {
		b.ledgerDegraded.Store(true)
	} else {
		b.ledgerDegraded.Store(false)
	}
	b.dispatchMu.Unlock()

	confirmed := cleanupErr == nil
	b.mu.Lock()
	if finalRec, ok := b.actions[actionID]; ok {
		switch finalRec.outcome {
		case domain.OutcomeUnknown, domain.OutcomeSubmitted, domain.OutcomeVerified:
			confirmed = false
		}
	}
	b.mu.Unlock()
	return confirmed, ev.NewEpoch, cleanupErr
}

// HandleTakeover executes the measurable four-stage stop sequence (T0 -> T1 -> T2 -> T3):
//   - T0 -> T1: lock-free atomic stopping flag + epoch revocation + in-flight context cancel;
//   - T2: exclusive dispatchMu acquired (guaranteed no OS input can be submitted afterwards);
//   - T3: InputLedger releases ONLY app-owned inputs while holding dispatchMu.
func (b *SafetyBroker) HandleTakeover(reason domain.RevocationReason, detail string) StopTiming {
	t0 := b.nowFn()
	b.stopping.Store(true)
	ev := b.epochs.Revoke(reason, detail)
	b.cancelInflight()
	t1 := b.nowFn()

	// Record human quiet period when physical takeover or Esc interrupt occurs.
	if reason == domain.RevokeHumanTakeover || reason == domain.RevokeEscPause || reason == domain.RevokeEscTerminate {
		b.quiet.RecordPointer()
		b.quiet.RecordKeyboard()
	}

	// Invalidate all pending challenges under state lock.
	b.mu.Lock()
	clearedChallenges := len(b.challenges) > 0
	for id, ch := range b.challenges {
		b.finishPendingActionLocked(ch.actionID, domain.OutcomeRejected)
		delete(b.challenges, id)
	}
	b.mu.Unlock()
	if clearedChallenges && b.onChallengesEmpty != nil {
		b.onChallengesEmpty()
	}

	// Acquire serial OS execution lock so cleanup NEVER interleaves with any OS dispatch.
	b.dispatchMu.Lock()
	t2 := b.nowFn()
	cleanupErr := b.ledger.ReleaseOwned(ev.NewEpoch, b.executor.ReleaseKey, b.executor.ReleaseButton)
	if cleanupErr != nil {
		b.ledgerDegraded.Store(true)
	} else {
		b.ledgerDegraded.Store(false)
	}
	t3 := b.nowFn()
	b.stopping.Store(false)
	b.dispatchMu.Unlock()

	d1 := t1.Sub(t0)
	d2 := t2.Sub(t0)
	d3 := t3.Sub(t0)

	tc := telemetry.TraceContext{
		SessionID: b.sessionID,
		Epoch:     ev.NewEpoch,
	}
	b.telemetry.RecordStage(tc, "t0_to_t1_ms", d1)
	b.telemetry.RecordStage(tc, "t0_to_t2_ms", d2)
	b.telemetry.RecordStage(tc, "t0_to_t3_ms", d3)

	return StopTiming{
		T0Observed: t0.UTC(),
		T1Revoked:  t1.UTC(),
		T2Stopped:  t2.UTC(),
		T3Cleaned:  t3.UTC(),
		T0ToT1:     d1,
		T0ToT2:     d2,
		T0ToT3:     d3,
		OldEpoch:   ev.OldEpoch,
		NewEpoch:   ev.NewEpoch,
		CleanupErr: cleanupErr,
	}
}

// ProposeVerified is the authoritative IPC ingress entry point. It overwrites caller identity fields
// with the OS/HMAC-verified principal and verifies lease instance generation before proposing.
func (b *SafetyBroker) ProposeVerified(ctx context.Context, caller ipc.VerifiedPrincipal, proposal domain.ActionProposal) (domain.ActionResult, error) {
	if caller.PrincipalID == "" || !validWriterRole(caller.Role) || caller.InstanceGen == 0 {
		return b.rejected(proposal, ErrNoWriteLease.Error()), ErrNoWriteLease
	}
	proposal.PrincipalID = caller.PrincipalID
	proposal.PrincipalRole = caller.Role
	return b.proposeInternal(ctx, proposal, caller.InstanceGen, true)
}

// Propose validates lease ownership, epoch validity, monitor health, quiet period,
// target state, and fail-closed risk policy. High-risk actions pause and deliver an
// immutable ApprovalPrompt solely to ApprovalSink (never leaking ChallengeNonce to callers).
func (b *SafetyBroker) Propose(ctx context.Context, proposal domain.ActionProposal) (domain.ActionResult, error) {
	return b.proposeInternal(ctx, proposal, 0, false)
}

func (b *SafetyBroker) proposeInternal(ctx context.Context, rawProposal domain.ActionProposal, callerInstGen uint64, checkInstGen bool) (domain.ActionResult, error) {
	// Deep-clone on entry so caller mutations can NEVER alter validated/pending actions.
	proposal := cloneProposal(rawProposal)

	// Guard raw key payload bounds BEFORE canonicalizing "+"-joined combos at the trusted broker boundary (Codex P1-9).
	if len(proposal.Action.Keys) > maxActionKeys {
		err := fmt.Errorf("%w: too many keys (%d)", ErrUnsupportedAction, len(proposal.Action.Keys))
		return b.rejected(proposal, err.Error()), err
	}
	for _, rawKey := range proposal.Action.Keys {
		if len(rawKey) > maxInputTokenLen {
			err := fmt.Errorf("%w: oversized key token", ErrUnsupportedAction)
			return b.rejected(proposal, err.Error()), err
		}
	}
	if len(proposal.Action.Keys) > 0 {
		canonKeys, err := domain.CanonicalizeActionKeysStrict(proposal.Action.Keys, "")
		if err != nil {
			wrap := fmt.Errorf("%w: %v", ErrUnsupportedAction, err)
			return b.rejected(proposal, wrap.Error()), wrap
		}
		proposal.Action.Keys = canonKeys
	}

	if err := validateActionSyntax(proposal.Action); err != nil {
		return b.rejected(proposal, err.Error()), err
	}
	serverRisk, serverIrrev, err := minimumRisk(proposal.Action)
	if err != nil {
		return b.rejected(proposal, err.Error()), err
	}
	baseRisk := serverRisk
	if proposal.Action.BaseRisk > baseRisk {
		baseRisk = proposal.Action.BaseRisk
	}
	if baseRisk > domain.RiskL3HighRisk {
		baseRisk = domain.RiskL3HighRisk
	}
	irreversible := serverIrrev || proposal.Action.Irreversible

	// Fast pre-flight checks before reserving ActionID or calling external Verifier/Decider.
	if err := b.checkGlobalGates(proposal); err != nil {
		return b.rejected(proposal, err.Error()), err
	}
	if proposal.SessionID != b.sessionID {
		return b.rejected(proposal, ErrNoWriteLease.Error()), ErrNoWriteLease
	}
	if proposal.PrincipalID == "" || !validWriterRole(proposal.PrincipalRole) {
		return b.rejected(proposal, ErrNoWriteLease.Error()), ErrNoWriteLease
	}
	if strings.TrimSpace(proposal.ActionID) == "" {
		return b.rejected(proposal, ErrMissingActionID.Error()), ErrMissingActionID
	}

	// Atomically verify lease ownership, policy revision, and reserve ActionID under state lock.
	b.mu.Lock()
	b.pruneExpiredChallengesLocked(b.nowFn())

	if b.writeOwnerID == "" ||
		b.writeOwnerDisconnecting ||
		proposal.PrincipalID != b.writeOwnerID ||
		proposal.PrincipalRole != b.writeOwnerRole ||
		(checkInstGen && b.writeOwnerInstGen != callerInstGen) ||
		(!checkInstGen && b.writeOwnerInstGen != 0) {
		b.mu.Unlock()
		return b.rejected(proposal, ErrNoWriteLease.Error()), ErrNoWriteLease
	}
	policyRev := b.policyRevision.Load()
	if proposal.PolicyRevision != 0 && proposal.PolicyRevision != policyRev {
		b.mu.Unlock()
		return b.rejected(proposal, ErrInvalidApproval.Error()), ErrInvalidApproval
	}
	if _, exists := b.actions[proposal.ActionID]; exists {
		b.mu.Unlock()
		return b.rejected(proposal, ErrDuplicateActionID.Error()), ErrDuplicateActionID
	}
	if !b.ensureActionCapacityLocked() {
		b.mu.Unlock()
		return b.rejected(proposal, ErrActionCapacity.Error()), ErrActionCapacity
	}
	leaseGen := b.leaseGen
	b.actions[proposal.ActionID] = actionRecord{
		state:        actionPending,
		outcome:      domain.OutcomeNotStarted,
		irreversible: irreversible,
		principalID:  proposal.PrincipalID,
		leaseGen:     leaseGen,
		recordedAt:   b.nowFn(),
	}
	b.mu.Unlock()

	failReserved := func(reason string, retErr error) (domain.ActionResult, error) {
		b.mu.Lock()
		b.finishPendingActionLocked(proposal.ActionID, domain.OutcomeRejected)
		b.mu.Unlock()
		return b.rejected(proposal, reason), retErr
	}

	// Perform live observation & risk evaluation WITHOUT holding b.mu or b.dispatchMu.
	obs, err := b.verifyTarget(ctx, proposal, nil)
	if err != nil {
		return failReserved(err.Error(), err)
	}
	// Stamp broker-authoritative verified target PID BEFORE mintChallenge so the approval digest
	// and OS executor share the exact verified process identity (v0.5.1 Batch 1.2 & Batch 3.2).
	targetWin := resolvedTargetWindow(proposal, obs)
	proposal.Action.TargetPID = targetWin.PID

	riskEval := decision.EvaluateRiskFailClosed(
		ctx,
		b.decider,
		&obs,
		baseRisk,
		decision.Question{
			Name:         "risk",
			Kind:         decision.KindPredicate,
			Instructions: "Does this desktop action involve sensitive credentials, payment, deletion, or unexpected UI state?",
		},
		0.70,
		0.60,
	)

	// Conservative policy: irreversible L3 actions are handed back to the human user directly.
	if b.conservativeMode.Load() && irreversible && riskEval.EffectiveRisk >= domain.RiskL3HighRisk {
		return failReserved(ErrHumanManualRequired.Error(), ErrHumanManualRequired)
	}

	// Capture owned deep-copied baseline RGBA patch at proposal time for pointer actions (Pi Shard 1 P1-1 & P2-1).
	// Uses explicit PatchSampler when provided, or decodes obs.EncodedJPEG from the single authoritative
	// verifier observation so production dive-broker runs true single-capture identity + patch drift verification!
	var beforeFrame *image.RGBA
	if isPointerPatchAction(proposal.Action.Kind) {
		if b.patchSampler != nil {
			frame, pErr := b.patchSampler(ctx, proposal)
			if pErr != nil || frame == nil {
				if pErr == nil {
					pErr = fmt.Errorf("%w: baseline patch frame unavailable", ErrTargetVerification)
				}
				return failReserved(pErr.Error(), fmt.Errorf("%w: %v", ErrTargetVerification, pErr))
			}
			beforeFrame = cloneRGBA(frame)
		} else if len(obs.EncodedJPEG) > 0 {
			beforeFrame = decodePatchJPEG(obs.EncodedJPEG)
		}
	}

	// Phase 3 (v0.3.2): Deterministic 8-language/foreground/web-taint hard-floor enforcement (non-bypassable).
	if b.webTaint != nil {
		b.webTaint.ObserveWindow(obs.ActiveWindow)
	}
	tier := ApprovalTierStandard
	if b.approvalPolicy != nil {
		tier = b.approvalPolicy.Tier()
	}
	floorVerdict := ClassifyActionFloor(proposal.Action, targetWin, tier, b.webTaint != nil && b.webTaint.IsTainted())
	if floorVerdict.EffectiveRisk > riskEval.EffectiveRisk {
		riskEval.EffectiveRisk = floorVerdict.EffectiveRisk
		riskEval.Reason = floorVerdict.Reason
	}

	needsApproval := floorVerdict.HardFloor || floorVerdict.RequireApproval ||
		riskEval.EffectiveRisk >= domain.RiskL3HighRisk ||
		(b.conservativeMode.Load() && riskEval.EffectiveRisk >= domain.RiskL2Interactive)

	if needsApproval {
		if b.approvalSink == nil {
			return failReserved(ErrApprovalSinkMissing.Error(), ErrApprovalSinkMissing)
		}
		if err := b.checkGlobalGates(proposal); err != nil {
			return failReserved(err.Error(), err)
		}

		target := approvalTarget{
			Window:          targetWin,
			DisplayRevision: obs.DisplayRevision,
			TargetRevision:  obs.TargetRevision,
			RegionDigest:    obs.TargetRegionDigest,
			BeforeFrame:     beforeFrame,
		}
		prompt, err := b.mintChallenge(proposal, target, policyRev, leaseGen, riskEval.EffectiveRisk, floorVerdict.NeedsHand, irreversible)
		if err != nil {
			return failReserved(err.Error(), err)
		}
		// Deliver full challenge (including ChallengeNonce) ONLY to the isolated approval sink.
		b.approvalSink(prompt)

		// Proposer receives ChallengeID only — NEVER ChallengeNonce or mutable challenge pointers.
		return domain.ActionResult{
			ActionID:         proposal.ActionID,
			Epoch:            proposal.Epoch,
			Outcome:          domain.OutcomeNotStarted,
			ApprovalRequired: true,
			ChallengeID:      prompt.ChallengeID,
			Reason:           riskEval.Reason,
		}, nil
	}

	directTarget := approvalTarget{
		Window:          targetWin,
		DisplayRevision: obs.DisplayRevision,
		TargetRevision:  obs.TargetRevision,
		RegionDigest:    obs.TargetRegionDigest,
		BeforeFrame:     beforeFrame,
	}
	return b.dispatch(ctx, proposal, &directTarget, policyRev, leaseGen, irreversible, false)
}

// SubmitApproval processes an approval response strictly from an IPC-verified RoleApproval process,
// re-verifies full action digest, deadline, quiet period, policy revision, lease, and live target
// instance identity after approval, and consumes the challenge at most once.
//
// Note on quiet period vs approval window clicks: the OS takeover watcher MUST exclude pointer/click
// events targeting the approval window itself so clicking "Approve Action" does not trip QuietPeriod.
// Any physical user input on target desktop windows during review WILL trip QuietPeriod and reject.
func (b *SafetyBroker) SubmitApproval(ctx context.Context, approver ipc.VerifiedPrincipal, sub ApprovalSubmission) (domain.ActionResult, error) {
	if approver.PrincipalID == "" || approver.Role != domain.RoleApproval {
		return domain.ActionResult{Outcome: domain.OutcomeRejected, Reason: ErrApprovalRoleRequired.Error()}, ErrApprovalRoleRequired
	}
	if b.draining.Load() {
		return domain.ActionResult{Outcome: domain.OutcomeRejected, Reason: ErrBrokerDraining.Error()}, ErrBrokerDraining
	}
	if b.stopping.Load() || !b.monitorHealthy.Load() {
		return domain.ActionResult{Outcome: domain.OutcomeRejected, Reason: ErrMonitorUnhealthy.Error()}, ErrMonitorUnhealthy
	}

	b.mu.Lock()
	ch, ok := b.challenges[sub.ChallengeID]
	if !ok || ch.consumed || len(sub.ChallengeNonce) != len(ch.challengeNonce) ||
		subtle.ConstantTimeCompare([]byte(sub.ChallengeNonce), []byte(ch.challengeNonce)) != 1 {
		b.mu.Unlock()
		return domain.ActionResult{Outcome: domain.OutcomeRejected, Reason: ErrInvalidApproval.Error()}, ErrInvalidApproval
	}
	// Consume single-use challenge immediately regardless of outcome to prevent replay.
	ch.consumed = true
	delete(b.challenges, sub.ChallengeID)
	emptyNow := len(b.challenges) == 0

	rec, hasRec := b.actions[ch.actionID]
	if !hasRec || rec.state != actionPending || rec.challengeID != ch.challengeID {
		b.mu.Unlock()
		if emptyNow && b.onChallengesEmpty != nil {
			b.onChallengesEmpty()
		}
		return b.rejected(ch.proposal, ErrInvalidApproval.Error()), ErrInvalidApproval
	}
	b.mu.Unlock()
	if emptyNow && b.onChallengesEmpty != nil {
		b.onChallengesEmpty()
	}

	failApproved := func(reason string, retErr error) (domain.ActionResult, error) {
		b.mu.Lock()
		b.finishPendingActionLocked(ch.actionID, domain.OutcomeRejected)
		b.mu.Unlock()
		return b.rejected(ch.proposal, reason), retErr
	}

	// Recompute and verify full binding digest over immutable stored proposal and target.
	recomputedDigest, err := computeApprovalDigest(ch.sessionID, ch.epoch, ch.principalID, ch.principalRole, ch.actionID, ch.proposal.ObservationID, ch.policyRevision, ch.target, ch.proposal.Action)
	if err != nil || subtle.ConstantTimeCompare([]byte(recomputedDigest), []byte(ch.actionDigest)) != 1 {
		return failApproved("approval digest mismatch", ErrInvalidApproval)
	}

	now := b.nowFn()
	if now.After(ch.expiresAt) || !b.epochs.IsValid(ch.epoch) || sub.Epoch != ch.epoch {
		return failApproved(ErrInvalidApproval.Error(), ErrInvalidApproval)
	}
	if ch.policyRevision != b.policyRevision.Load() {
		return failApproved("policy revision changed during approval", ErrInvalidApproval)
	}
	if !sub.Approved {
		return failApproved("rejected by user in approval window", nil)
	}
	// Pi P1-1: Enforce needsHand voice-approval ban authoritatively inside SafetyBroker.
	origin := sub.Origin
	if origin == "" {
		origin = OriginPhysicalPointer
	}
	if err := ValidateApprovalOrigin(ActionFloorVerdict{NeedsHand: ch.needsHand}, origin); err != nil {
		return failApproved(err.Error(), err)
	}
	if err := b.checkGlobalGates(ch.proposal); err != nil {
		return failApproved(err.Error(), err)
	}

	// Confirm the original proposer still holds the exact same write lease generation.
	b.mu.Lock()
	leaseValid := b.writeOwnerID == ch.principalID &&
		b.writeOwnerRole == ch.principalRole &&
		b.leaseGen == ch.leaseGen
	b.mu.Unlock()
	if !leaseValid {
		return failApproved(ErrNoWriteLease.Error(), ErrNoWriteLease)
	}

	// Pre-dispatch re-verification happens INSIDE dispatchMu right before OS Execute (Pi P0-1)
	// so window/visual/UIPI drift during review OR while waiting on dispatchMu fails closed.
	return b.dispatch(ctx, ch.proposal, &ch.target, ch.policyRevision, ch.leaseGen, ch.irreversible, true)
}

func (b *SafetyBroker) checkGlobalGates(proposal domain.ActionProposal) error {
	if b.draining.Load() {
		return ErrBrokerDraining
	}
	if b.stopping.Load() {
		return ErrStaleEpoch
	}
	if !b.monitorHealthy.Load() {
		return ErrMonitorUnhealthy
	}
	if !b.epochs.IsValid(proposal.Epoch) {
		return ErrStaleEpoch
	}
	if !proposal.Deadline.IsZero() && !b.nowFn().Before(proposal.Deadline) {
		return ErrDeadlineExpired
	}
	if active, _ := b.quiet.Active(); active {
		return ErrQuietPeriodActive
	}
	return nil
}

func (b *SafetyBroker) verifyTarget(ctx context.Context, proposal domain.ActionProposal, expected *approvalTarget) (domain.ObservationSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: %v", ErrTargetVerification, err)
	}
	obs, err := b.verifier(ctx, proposal)
	if err != nil {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: %v", ErrTargetVerification, err)
	}
	if obs.SessionID != b.sessionID || obs.Epoch != proposal.Epoch {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: observation session/epoch mismatch", ErrTargetVerification)
	}
	if strings.TrimSpace(obs.ObservationID) == "" {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: missing observation ID", ErrTargetVerification)
	}
	if obs.CapturedAt.IsZero() {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: missing observation capture timestamp", ErrTargetVerification)
	}
	age := b.nowFn().Sub(obs.CapturedAt)
	if age > b.maxObservationAge || age < -b.maxObservationAge {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: stale observation snapshot (%v)", ErrTargetVerification, age)
	}
	if obs.SelfPolluted {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: capture self-polluted by own overlay", ErrTargetVerification)
	}
	if obs.ActiveWindow.IsSecureInput || obs.ActiveWindow.SensitiveApp {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: active target is secure input or sensitive app", ErrTargetVerification)
	}
	if obs.TopModalWindow != nil && obs.TopModalWindow.IsModal {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: unexpected modal window occluding target", ErrTargetVerification)
	}
	if proposal.Action.Kind == domain.ActionFocusWindow {
		// Dedicated ActionFocusWindow verification branch (v0.5.1 Batch 3.2):
		// validates exact target WindowID + PID + ProcessStartUnixNano + non-sensitive + non-elevated
		// without requiring the target window to ALREADY be foreground.
		targetWin := resolvedTargetWindow(proposal, obs)
		if targetWin.WindowID == "" || targetWin.PID <= 0 || targetWin.ProcessStartUnixNano <= 0 {
			return domain.ObservationSnapshot{}, fmt.Errorf("%w: incomplete focus target window identity", ErrTargetVerification)
		}
		if targetWin.IsSecureInput || targetWin.SensitiveApp {
			return domain.ObservationSnapshot{}, fmt.Errorf("%w: focus target is secure input or sensitive app", ErrTargetVerification)
		}
		if targetWin.Integrity == domain.IntegrityUnknown || targetWin.Integrity >= domain.IntegrityHigh {
			return domain.ObservationSnapshot{}, fmt.Errorf("%w: unknown or elevated UIPI focus target cannot be driven", ErrTargetVerification)
		}
		if targetWin.WindowID != proposal.Action.TargetWindowID {
			return domain.ObservationSnapshot{}, fmt.Errorf("%w: focus target window does not match requested target window", ErrTargetVerification)
		}
		if proposal.DisplayRevision != 0 && obs.DisplayRevision != proposal.DisplayRevision {
			return domain.ObservationSnapshot{}, fmt.Errorf("%w: display topology revision changed", ErrTargetVerification)
		}
		if proposal.TargetRevision != 0 && obs.TargetRevision != proposal.TargetRevision {
			return domain.ObservationSnapshot{}, fmt.Errorf("%w: target window revision changed", ErrTargetVerification)
		}
		if expected != nil {
			if !expected.Window.SameInstance(targetWin) {
				return domain.ObservationSnapshot{}, fmt.Errorf("%w: focus target window instance changed before dispatch", ErrTargetVerification)
			}
			if obs.DisplayRevision != expected.DisplayRevision || obs.TargetRevision != expected.TargetRevision {
				return domain.ObservationSnapshot{}, fmt.Errorf("%w: target display/revision drifted before dispatch", ErrTargetVerification)
			}
		}
		return obs, nil
	}
	if obs.ActiveWindow.WindowID == "" || obs.ActiveWindow.PID <= 0 || obs.ActiveWindow.ProcessStartUnixNano <= 0 {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: incomplete active window identity", ErrTargetVerification)
	}
	if obs.ActiveWindow.Integrity == domain.IntegrityUnknown || obs.ActiveWindow.Integrity >= domain.IntegrityHigh {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: unknown or elevated UIPI window cannot be driven", ErrTargetVerification)
	}
	if proposal.Action.TargetWindowID != "" && obs.ActiveWindow.WindowID != proposal.Action.TargetWindowID {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: active window does not match requested target window", ErrTargetVerification)
	}
	if proposal.DisplayRevision != 0 && obs.DisplayRevision != proposal.DisplayRevision {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: display topology revision changed", ErrTargetVerification)
	}
	if proposal.TargetRevision != 0 && obs.TargetRevision != proposal.TargetRevision {
		return domain.ObservationSnapshot{}, fmt.Errorf("%w: target window revision changed", ErrTargetVerification)
	}
	if proposal.Action.DisplayID != "" && len(obs.Layout.Tiles) > 0 {
		if err := obs.Layout.Validate(); err != nil {
			return domain.ObservationSnapshot{}, fmt.Errorf("%w: invalid composition layout: %v", ErrTargetVerification, err)
		}
		foundDisplay := false
		for _, tile := range obs.Layout.Tiles {
			if tile.DisplayID == proposal.Action.DisplayID {
				foundDisplay = true
				if proposal.Action.TileRect.Valid() && tile.TileRect != proposal.Action.TileRect {
					return domain.ObservationSnapshot{}, fmt.Errorf("%w: action tile rect does not match layout", ErrTargetVerification)
				}
				break
			}
		}
		if !foundDisplay {
			return domain.ObservationSnapshot{}, fmt.Errorf("%w: display %q not in authorized layout", ErrTargetVerification, proposal.Action.DisplayID)
		}
	}
	// Bind pointer target coordinates strictly inside verified ActiveWindow bounds (when populated)
	// including ActionScroll so neither clicks nor scroll wheels can spill onto background windows (Pi P0-1 & P1-2).
	if obs.ActiveWindow.Bounds.Valid() {
		switch proposal.Action.Kind {
		case domain.ActionMove, domain.ActionClick, domain.ActionDoubleClick, domain.ActionRightClick, domain.ActionDrag, domain.ActionScroll:
			if !obs.ActiveWindow.Bounds.Contains(proposal.Action.TargetPoint) {
				return domain.ObservationSnapshot{}, fmt.Errorf("%w: target point outside verified active window bounds", ErrTargetVerification)
			}
			if proposal.Action.Kind == domain.ActionDrag && !obs.ActiveWindow.Bounds.Contains(proposal.Action.EndPoint) {
				return domain.ObservationSnapshot{}, fmt.Errorf("%w: drag end point outside verified active window bounds", ErrTargetVerification)
			}
		}
	}
	if expected != nil {
		if !expected.Window.SameInstance(obs.ActiveWindow) {
			return domain.ObservationSnapshot{}, fmt.Errorf("%w: target window instance changed before dispatch", ErrTargetVerification)
		}
		if obs.DisplayRevision != expected.DisplayRevision ||
			obs.TargetRevision != expected.TargetRevision ||
			obs.TargetRegionDigest != expected.RegionDigest {
			return domain.ObservationSnapshot{}, fmt.Errorf("%w: target display/revision/visual digest drifted before dispatch", ErrTargetVerification)
		}
	}
	return obs, nil
}

// FailPendingChallenges immediately rejects all pending approval challenges (e.g., when the isolated
// RoleApproval IPC channel drops) so pending actions fail closed without waiting for TTL expiry.
func (b *SafetyBroker) FailPendingChallenges(reason string) int {
	b.mu.Lock()
	count := len(b.challenges)
	for id, ch := range b.challenges {
		b.finishPendingActionLocked(ch.actionID, domain.OutcomeRejected)
		delete(b.challenges, id)
	}
	b.mu.Unlock()
	if count > 0 {
		if b.onChallengesEmpty != nil {
			b.onChallengesEmpty()
		}
		b.telemetry.Log(telemetry.TraceContext{SessionID: b.sessionID, Epoch: b.epochs.Current()}, "approval_challenges_failed_closed", map[string]string{
			"reason": reason,
			"count":  fmt.Sprintf("%d", count),
		})
	}
	return count
}

func (b *SafetyBroker) dispatch(ctx context.Context, proposal domain.ActionProposal, expected *approvalTarget, policyRev, leaseGen uint64, irreversible bool, fromApproval bool) (domain.ActionResult, error) {
	b.dispatchMu.Lock()
	defer b.dispatchMu.Unlock()

	failDispatch := func(reason string, retErr error) (domain.ActionResult, error) {
		b.mu.Lock()
		b.finishPendingActionLocked(proposal.ActionID, domain.OutcomeRejected)
		b.mu.Unlock()
		return b.rejected(proposal, reason), retErr
	}

	// Unified pre-dispatch checks inside serial OS execution boundary.
	if err := b.checkGlobalGates(proposal); err != nil {
		return failDispatch(err.Error(), err)
	}
	if err := ctx.Err(); err != nil {
		return failDispatch("context cancelled", err)
	}
	if policyRev != b.policyRevision.Load() {
		return failDispatch("policy revision changed before dispatch", ErrInvalidApproval)
	}

	// v0.5.1 Batch 1.1: One-shot, non-renewable bounded focus recovery wait strictly AFTER isolated
	// approval dismissal so the OS has <=400ms to restore foreground focus to expected.Window without
	// ever weakening takeover/watcher.go or injecting any OS events during the wait.
	if fromApproval && expected != nil && b.postApprovalFocusWait > 0 && proposal.Action.Kind != domain.ActionRelease {
		if err := b.waitForPostApprovalFocus(ctx, proposal, expected, policyRev, leaseGen); err != nil {
			return failDispatch(fmt.Sprintf("post-approval focus recovery failed: %v", err), err)
		}
	}

	// Authoritative pre-dispatch target verification INSIDE dispatchMu right before OS submission
	// (closes Decision-latency & approval-to-dispatch TOCTOU windows — Pi P0-1, Codex P0-2, Pi Shard 1 P1-1/P2-1/P2-2).
	if proposal.Action.Kind != domain.ActionRelease {
		if expected != nil && expected.BeforeFrame != nil && isPointerPatchAction(proposal.Action.Kind) {
			// Register cancelable verification context so HandleTakeover aborts settle waits in <1ms.
			verifyCtx, verifyCancel := context.WithCancel(ctx)
			b.cancelMu.Lock()
			if b.draining.Load() || b.stopping.Load() || !b.monitorHealthy.Load() || !b.epochs.IsValid(proposal.Epoch) {
				b.cancelMu.Unlock()
				verifyCancel()
				return failDispatch(ErrStaleEpoch.Error(), ErrStaleEpoch)
			}
			b.inflightCancel = verifyCancel
			b.inflightActionID = proposal.ActionID
			b.inflightLeaseGen = leaseGen
			b.cancelMu.Unlock()

			var verifyErr error
			targetPt := image.Pt(int(math.Round(proposal.Action.TargetPoint.X)), int(math.Round(proposal.Action.TargetPoint.Y)))
			matched, _, changedRatio, pErr := VerifyTargetPatchStable(
				verifyCtx,
				expected.BeforeFrame,
				func(sctx context.Context) (*image.RGBA, bool) {
					afterObs, err := b.verifyTarget(sctx, proposal, expected)
					if err != nil {
						verifyErr = err
						return nil, false
					}
					if b.patchSampler != nil {
						afterFrame, sErr := b.patchSampler(sctx, proposal)
						if sErr != nil || afterFrame == nil {
							verifyErr = sErr
							return nil, false
						}
						return cloneRGBA(afterFrame), true
					}
					decoded := decodePatchJPEG(afterObs.EncodedJPEG)
					if decoded == nil {
						verifyErr = fmt.Errorf("%w: post-settle patch frame unavailable", ErrTargetVerification)
						return nil, false
					}
					return decoded, true
				},
				targetPt,
				DefaultPatchChannelDelta,
				b.preDispatchSettleDelay,
			)
			b.clearInflightCancel()
			verifyCancel()

			if pErr != nil {
				return failDispatch(fmt.Sprintf("pre-dispatch patch verify aborted: %v", pErr), fmt.Errorf("%w: %v", ErrTargetVerification, pErr))
			}
			if verifyErr != nil {
				return failDispatch(fmt.Sprintf("pre-dispatch target verification failed: %v", verifyErr), verifyErr)
			}
			if !matched {
				err := fmt.Errorf("%w: local target patch drifted (%.2f%% changed)", ErrTargetVerification, changedRatio*100)
				return failDispatch(err.Error(), err)
			}
		} else {
			if _, err := b.verifyTarget(ctx, proposal, expected); err != nil {
				return failDispatch(fmt.Sprintf("pre-dispatch target verification failed: %v", err), err)
			}
		}
	}

	b.mu.Lock()
	leaseValid := b.writeOwnerID == proposal.PrincipalID &&
		b.writeOwnerRole == proposal.PrincipalRole &&
		b.leaseGen == leaseGen
	rec, hasRec := b.actions[proposal.ActionID]
	if !leaseValid {
		b.finishPendingActionLocked(proposal.ActionID, domain.OutcomeRejected)
		b.mu.Unlock()
		return b.rejected(proposal, ErrNoWriteLease.Error()), ErrNoWriteLease
	}
	if !hasRec || rec.state != actionPending {
		b.mu.Unlock()
		return b.rejected(proposal, ErrDuplicateActionID.Error()), ErrDuplicateActionID
	}
	rec.state = actionDispatching
	b.actions[proposal.ActionID] = rec
	b.mu.Unlock()

	finishAction := func(outcome domain.Outcome) {
		b.mu.Lock()
		state := actionFinished
		if outcome == domain.OutcomeUnknown {
			state = actionUnknown
		}
		b.actions[proposal.ActionID] = actionRecord{
			state:        state,
			outcome:      outcome,
			irreversible: irreversible,
			principalID:  proposal.PrincipalID,
			leaseGen:     leaseGen,
			recordedAt:   b.nowFn(),
		}
		b.mu.Unlock()
	}

	// Special-case ActionRelease: execute exclusively via InputLedger ownership release.
	// Never fall through to ordinary Execute if ReleaseOwned fails.
	if proposal.Action.Kind == domain.ActionRelease {
		submittedAt := b.nowFn().UTC()
		relErr := b.ledger.ReleaseOwned(proposal.Epoch, b.executor.ReleaseKey, b.executor.ReleaseButton)
		completedAt := b.nowFn().UTC()
		if relErr != nil {
			b.ledgerDegraded.Store(true)
			finishAction(domain.OutcomeFailed)
			return domain.ActionResult{
				ActionID:    proposal.ActionID,
				Epoch:       proposal.Epoch,
				Outcome:     domain.OutcomeFailed,
				Reason:      relErr.Error(),
				SubmittedAt: submittedAt,
				CompletedAt: completedAt,
			}, relErr
		}
		b.ledgerDegraded.Store(false)
		finishAction(domain.OutcomeVerified)
		return domain.ActionResult{
			ActionID:    proposal.ActionID,
			Epoch:       proposal.Epoch,
			Outcome:     domain.OutcomeVerified,
			SubmittedAt: submittedAt,
			CompletedAt: completedAt,
		}, nil
	}

	// For hold actions, persist pending intents BEFORE OS submission (fail-closed on persistence failure).
	type pendingHold struct {
		name string
		gen  uint64
	}
	var keyHolds []pendingHold
	var btnHold *pendingHold

	rollbackPendingHolds := func() {
		for _, kh := range keyHolds {
			_ = b.ledger.CancelPendingKey(proposal.Epoch, kh.name, kh.gen)
		}
		if btnHold != nil {
			_ = b.ledger.CancelPendingButton(proposal.Epoch, btnHold.name, btnHold.gen)
		}
	}

	if proposal.Action.Hold {
		if b.ledgerDegraded.Load() {
			finishAction(domain.OutcomeRejected)
			return b.rejected(proposal, ErrLedgerDegraded.Error()), ErrLedgerDegraded
		}
		for _, k := range proposal.Action.Keys {
			gen, err := b.ledger.BeginKeyHold(proposal.Epoch, k)
			if err != nil {
				rollbackPendingHolds()
				b.ledgerDegraded.Store(true)
				finishAction(domain.OutcomeFailed)
				return b.rejected(proposal, fmt.Sprintf("ledger persistence failed: %v", err)), err
			}
			keyHolds = append(keyHolds, pendingHold{name: k, gen: gen})
		}
		if proposal.Action.MouseButton != "" {
			gen, err := b.ledger.BeginButtonHold(proposal.Epoch, proposal.Action.MouseButton)
			if err != nil {
				rollbackPendingHolds()
				b.ledgerDegraded.Store(true)
				finishAction(domain.OutcomeFailed)
				return b.rejected(proposal, fmt.Sprintf("ledger persistence failed: %v", err)), err
			}
			btnHold = &pendingHold{name: proposal.Action.MouseButton, gen: gen}
		}
	}

	// Final atomic revocation & cancel registration under cancelMu (Pi P1-1 + ZCode F):
	// HandleTakeover / SetTakeoverMonitorHealthy(false) sets stopping/revokes epoch BEFORE
	// acquiring cancelMu in cancelInflight(), establishing total ordering with zero race window.
	if err := ctx.Err(); err != nil {
		rollbackPendingHolds()
		finishAction(domain.OutcomeRejected)
		return b.rejected(proposal, "context cancelled"), err
	}
	execCtx, cancel := context.WithCancel(ctx)
	b.cancelMu.Lock()
	if b.draining.Load() || b.stopping.Load() || !b.monitorHealthy.Load() || !b.epochs.IsValid(proposal.Epoch) {
		b.cancelMu.Unlock()
		cancel()
		rollbackPendingHolds()
		finishAction(domain.OutcomeRejected)
		if b.draining.Load() {
			return b.rejected(proposal, ErrBrokerDraining.Error()), ErrBrokerDraining
		}
		return b.rejected(proposal, ErrStaleEpoch.Error()), ErrStaleEpoch
	}
	b.inflightCancel = cancel
	b.inflightActionID = proposal.ActionID
	b.inflightLeaseGen = leaseGen
	b.cancelMu.Unlock()

	submittedAt := b.nowFn().UTC()
	outcome, err := b.executor.Execute(execCtx, proposal.Action)
	completedAt := b.nowFn().UTC()
	b.clearInflightCancel()
	cancel()

	if err != nil && outcome == domain.OutcomeNotStarted {
		outcome = domain.OutcomeFailed
	}

	// Reconcile pending hold states based strictly on actual executor outcome.
	if proposal.Action.Hold {
		switch outcome {
		case domain.OutcomeVerified, domain.OutcomeSubmitted:
			for _, kh := range keyHolds {
				if pErr := b.ledger.ConfirmKeyHold(proposal.Epoch, kh.name, kh.gen); pErr != nil {
					b.ledgerDegraded.Store(true)
					err = errors.Join(err, pErr)
				}
			}
			if btnHold != nil {
				if pErr := b.ledger.ConfirmButtonHold(proposal.Epoch, btnHold.name, btnHold.gen); pErr != nil {
					b.ledgerDegraded.Store(true)
					err = errors.Join(err, pErr)
				}
			}
		case domain.OutcomeUnknown:
			for _, kh := range keyHolds {
				if pErr := b.ledger.MarkKeyUnknown(proposal.Epoch, kh.name, kh.gen); pErr != nil {
					b.ledgerDegraded.Store(true)
					err = errors.Join(err, pErr)
				}
			}
			if btnHold != nil {
				if pErr := b.ledger.MarkButtonUnknown(proposal.Epoch, btnHold.name, btnHold.gen); pErr != nil {
					b.ledgerDegraded.Store(true)
					err = errors.Join(err, pErr)
				}
			}
		default:
			// Action did not press OS input — cancel pending holds so we NEVER release user-held keys.
			rollbackPendingHolds()
		}
	}

	if b.retryGuard != nil {
		b.retryGuard.MarkDispatched(proposal.ActionID, outcome)
	}
	finishAction(outcome)

	res := domain.ActionResult{
		ActionID:    proposal.ActionID,
		Epoch:       proposal.Epoch,
		Outcome:     outcome,
		SubmittedAt: submittedAt,
		CompletedAt: completedAt,
	}
	if err != nil {
		res.Reason = err.Error()
	}
	return res, err
}

func (b *SafetyBroker) mintChallenge(
	proposal domain.ActionProposal,
	target approvalTarget,
	policyRev, leaseGen uint64,
	risk domain.ActionRisk,
	needsHand bool,
	irreversible bool,
) (ApprovalPrompt, error) {
	idBytes := make([]byte, 12)
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return ApprovalPrompt{}, err
	}
	if _, err := rand.Read(nonceBytes); err != nil {
		return ApprovalPrompt{}, err
	}

	digest, err := computeApprovalDigest(
		proposal.SessionID,
		proposal.Epoch,
		proposal.PrincipalID,
		proposal.PrincipalRole,
		proposal.ActionID,
		proposal.ObservationID,
		policyRev,
		target,
		proposal.Action,
	)
	if err != nil {
		return ApprovalPrompt{}, err
	}

	now := b.nowFn()
	expiresAt := now.Add(b.approvalTTL)
	if !proposal.Deadline.IsZero() && proposal.Deadline.Before(expiresAt) {
		expiresAt = proposal.Deadline
	}

	ch := &pendingChallenge{
		challengeID:    hex.EncodeToString(idBytes),
		challengeNonce: hex.EncodeToString(nonceBytes),
		sessionID:      proposal.SessionID,
		epoch:          proposal.Epoch,
		leaseGen:       leaseGen,
		principalID:    proposal.PrincipalID,
		principalRole:  proposal.PrincipalRole,
		actionID:       proposal.ActionID,
		actionDigest:   digest,
		policyRevision: policyRev,
		effectiveRisk:  risk,
		needsHand:      needsHand,
		irreversible:   irreversible,
		target:         target,
		expiresAt:      expiresAt,
		proposal:       cloneProposal(proposal),
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.pruneExpiredChallengesLocked(now)

	if b.draining.Load() || b.stopping.Load() || !b.monitorHealthy.Load() || !b.epochs.IsValid(proposal.Epoch) {
		return ApprovalPrompt{}, ErrStaleEpoch
	}
	if policyRev != b.policyRevision.Load() {
		return ApprovalPrompt{}, ErrInvalidApproval
	}
	if b.writeOwnerID != proposal.PrincipalID || b.writeOwnerRole != proposal.PrincipalRole || b.leaseGen != leaseGen {
		return ApprovalPrompt{}, ErrNoWriteLease
	}
	// Single active interactive challenge at a time prevents silent overwrite in Approval UI (Codex P1-20).
	if len(b.challenges) >= 1 || len(b.challenges) >= b.maxPendingChallenges {
		return ApprovalPrompt{}, ErrTooManyPending
	}
	rec, exists := b.actions[proposal.ActionID]
	if !exists || rec.state != actionPending {
		return ApprovalPrompt{}, ErrDuplicateActionID
	}
	rec.challengeID = ch.challengeID
	b.actions[proposal.ActionID] = rec
	b.challenges[ch.challengeID] = ch

	sensitiveTarget := target.Window.IsSecureInput || target.Window.SensitiveApp || privacy.DefaultPolicy().ClassifyWindow(target.Window).HardFloor
	typedEcho := ch.proposal.Action.Text
	if sensitiveTarget {
		typedEcho = "<redacted>"
	}
	reqScroll := len(typedEcho) > 240

	return ApprovalPrompt{
		ChallengeID:          ch.challengeID,
		ChallengeNonce:       ch.challengeNonce,
		SessionID:            ch.sessionID,
		Epoch:                ch.epoch,
		PrincipalID:          ch.principalID,
		ActionID:             ch.actionID,
		ActionDigest:         ch.actionDigest,
		TargetWindowID:       target.Window.WindowID,
		TargetAppID:          target.Window.AppID,
		TargetTitle:          target.Window.Title,
		PolicyRevision:       ch.policyRevision,
		EffectiveRisk:        ch.effectiveRisk,
		NeedsHand:            ch.needsHand,
		TypedEcho:            typedEcho,
		SensitiveRedacted:    sensitiveTarget,
		RequireScrollConfirm: reqScroll,
		Summary:              canonicalApprovalSummary(ch.proposal.Action, target.Window),
		ExpiresAt:            expiresAt.UTC(),
	}, nil
}

// canonicalApprovalSummary generates a broker-authoritative action description from verified
// action parameters and target window identity so untrusted proposers cannot spoof approval copy (Codex P1-21).
func canonicalApprovalSummary(act domain.Action, target domain.WindowIdentity) string {
	appName := strings.TrimSpace(target.AppID)
	if appName == "" {
		appName = "active window"
	}
	var base string
	switch act.Kind {
	case domain.ActionClick, domain.ActionDoubleClick, domain.ActionRightClick, domain.ActionMove:
		base = fmt.Sprintf("%s at (%.0f, %.0f) in %s", act.Kind, act.TargetPoint.X, act.TargetPoint.Y, appName)
	case domain.ActionDrag:
		base = fmt.Sprintf("drag (%.0f, %.0f)->(%.0f, %.0f) in %s", act.TargetPoint.X, act.TargetPoint.Y, act.EndPoint.X, act.EndPoint.Y, appName)
	case domain.ActionScroll:
		base = fmt.Sprintf("scroll (dx=%.0f, dy=%.0f) at (%.0f, %.0f) in %s", act.DeltaX, act.DeltaY, act.TargetPoint.X, act.TargetPoint.Y, appName)
	case domain.ActionHotkey, domain.ActionPress:
		base = fmt.Sprintf("%s [%s] in %s", act.Kind, strings.Join(act.Keys, "+"), appName)
	case domain.ActionText:
		// Never display raw typed text (could contain sensitive strings); display byte length only.
		base = fmt.Sprintf("type text (%d bytes) in %s", len(act.Text), appName)
	default:
		base = fmt.Sprintf("%s in %s", act.Kind, appName)
	}
	if act.Hold {
		base += " [HOLD]"
	}
	if note := strings.TrimSpace(telemetry.RedactString(act.Summary)); note != "" {
		note = truncateUTF8Runes(note, 80, 240)
		base += fmt.Sprintf(" (proposer note: %s)", note)
	}
	return base
}

// truncateUTF8Runes sanitizes invalid UTF-8 sequences and truncates safely at a UTF-8 rune
// boundary while enforcing a hard byte ceiling against oversized multi-byte inputs (v0.5.1 Batch 1.6).
func truncateUTF8Runes(s string, maxRunes, maxBytes int) string {
	clean := strings.ToValidUTF8(s, "")
	if maxRunes <= 0 || maxBytes <= 0 {
		return ""
	}
	runes := 0
	lastGood := 0
	truncated := false
	for idx, r := range clean {
		rLen := utf8.RuneLen(r)
		if runes+1 > maxRunes || idx+rLen > maxBytes {
			truncated = true
			break
		}
		runes++
		lastGood = idx + rLen
	}
	if !truncated {
		return clean
	}
	return clean[:lastGood] + "..."
}

// isTransientFocusMismatchErr identifies strictly transient focus-handoff errors right after the
// approval window dismisses (foreground briefly empty or still switching back to expected.Window).
// Hard security violations (sensitive app, secure input, elevated UIPI, self-pollution, or visual drift)
// NEVER retry and fail closed immediately.
func isTransientFocusMismatchErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "incomplete active window identity") ||
		strings.Contains(msg, "target window instance changed before dispatch") ||
		strings.Contains(msg, "active window does not match requested target window")
}

func (b *SafetyBroker) waitForPostApprovalFocus(
	ctx context.Context,
	proposal domain.ActionProposal,
	expected *approvalTarget,
	policyRev, leaseGen uint64,
) error {
	waitCtx, waitCancel := context.WithTimeout(ctx, b.postApprovalFocusWait)
	b.cancelMu.Lock()
	if b.draining.Load() || b.stopping.Load() || !b.monitorHealthy.Load() || !b.epochs.IsValid(proposal.Epoch) {
		b.cancelMu.Unlock()
		waitCancel()
		return ErrStaleEpoch
	}
	b.inflightCancel = waitCancel
	b.inflightActionID = proposal.ActionID
	b.inflightLeaseGen = leaseGen
	b.cancelMu.Unlock()
	defer func() {
		b.clearInflightCancel()
		waitCancel()
	}()

	var lastErr error
	for {
		if err := b.checkGlobalGates(proposal); err != nil {
			return err
		}
		if policyRev != b.policyRevision.Load() {
			return ErrInvalidApproval
		}
		if err := waitCtx.Err(); err != nil {
			if lastErr != nil {
				return lastErr
			}
			return fmt.Errorf("%w: %v", ErrTargetVerification, err)
		}
		_, err := b.verifyTarget(waitCtx, proposal, expected)
		if err == nil {
			return nil
		}
		if !isTransientFocusMismatchErr(err) {
			return err
		}
		lastErr = err
		timer := time.NewTimer(postApprovalPollInterval)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return lastErr
		case <-timer.C:
		}
	}
}

func (b *SafetyBroker) pruneExpiredChallengesLocked(now time.Time) {
	hadAny := len(b.challenges) > 0
	for id, ch := range b.challenges {
		if now.After(ch.expiresAt) || !b.epochs.IsValid(ch.epoch) || ch.policyRevision != b.policyRevision.Load() {
			b.finishPendingActionLocked(ch.actionID, domain.OutcomeRejected)
			delete(b.challenges, id)
		}
	}
	if hadAny && len(b.challenges) == 0 && b.onChallengesEmpty != nil {
		go b.onChallengesEmpty()
	}
}

func (b *SafetyBroker) finishPendingActionLocked(actionID string, outcome domain.Outcome) {
	if rec, ok := b.actions[actionID]; ok && rec.state == actionPending {
		rec.state = actionFinished
		rec.outcome = outcome
		b.actions[actionID] = rec
	}
}

func (b *SafetyBroker) ensureActionCapacityLocked() bool {
	if len(b.actions) < b.maxTrackedActions {
		return true
	}
	// Pass 1: evict finished non-irreversible Rejected/Failed records first.
	for id, rec := range b.actions {
		if rec.state == actionFinished && !rec.irreversible &&
			(rec.outcome == domain.OutcomeRejected || rec.outcome == domain.OutcomeFailed) {
			delete(b.actions, id)
			if len(b.actions) < b.maxTrackedActions {
				return true
			}
		}
	}
	// Pass 2: evict oldest finished non-irreversible OutcomeVerified/OutcomeSubmitted records so
	// long-running brokers do not suffer permanent capacity DoS (ZCode #10), while NEVER evicting
	// pending, dispatching, OutcomeUnknown, or irreversible records.
	for len(b.actions) >= b.maxTrackedActions {
		oldestID := ""
		var oldestAt time.Time
		for id, rec := range b.actions {
			if rec.state == actionFinished && !rec.irreversible &&
				(rec.outcome == domain.OutcomeVerified || rec.outcome == domain.OutcomeSubmitted) {
				if oldestID == "" || rec.recordedAt.Before(oldestAt) {
					oldestID = id
					oldestAt = rec.recordedAt
				}
			}
		}
		if oldestID == "" {
			break
		}
		delete(b.actions, oldestID)
	}
	return len(b.actions) < b.maxTrackedActions
}

func (b *SafetyBroker) setInflightCancel(actionID string, leaseGen uint64, cancel context.CancelFunc) {
	b.cancelMu.Lock()
	b.inflightCancel = cancel
	b.inflightActionID = actionID
	b.inflightLeaseGen = leaseGen
	b.cancelMu.Unlock()
}

func (b *SafetyBroker) clearInflightCancel() {
	b.cancelMu.Lock()
	b.inflightCancel = nil
	b.inflightActionID = ""
	b.inflightLeaseGen = 0
	b.cancelMu.Unlock()
}

func (b *SafetyBroker) cancelInflight() {
	b.cancelMu.Lock()
	cancel := b.inflightCancel
	b.cancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (b *SafetyBroker) rejected(proposal domain.ActionProposal, reason string) domain.ActionResult {
	return domain.ActionResult{
		ActionID: proposal.ActionID,
		Epoch:    proposal.Epoch,
		Outcome:  domain.OutcomeRejected,
		Reason:   reason,
	}
}

func isPointerPatchAction(kind domain.ActionKind) bool {
	switch kind {
	case domain.ActionClick, domain.ActionDoubleClick, domain.ActionRightClick, domain.ActionDrag:
		return true
	default:
		return false
	}
}

func validWriterRole(role domain.PrincipalRole) bool {
	switch role {
	case domain.RoleRuntime, domain.RoleMCP:
		return true
	default:
		// RoleUI (read-only cmd/dive), RoleApproval, and RoleSupervisor NEVER hold write leases (ADR-0003).
		return false
	}
}

func cloneProposal(p domain.ActionProposal) domain.ActionProposal {
	p.Action.Keys = slices.Clone(p.Action.Keys)
	return p
}

func finiteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func resolvedTargetWindow(proposal domain.ActionProposal, obs domain.ObservationSnapshot) domain.WindowIdentity {
	if proposal.Action.Kind == domain.ActionFocusWindow && obs.FocusTargetWindow != nil {
		return *obs.FocusTargetWindow
	}
	return obs.ActiveWindow
}

func validateActionSyntax(a domain.Action) error {
	if a.TargetPID != 0 {
		return fmt.Errorf("%w: proposer must not set target_pid", ErrUnsupportedAction)
	}
	if a.Kind == domain.ActionFocusWindow && strings.TrimSpace(a.TargetWindowID) == "" {
		return fmt.Errorf("%w: focus_window requires target_window_id", ErrUnsupportedAction)
	}
	if !finiteFloat(a.TargetPoint.X) || !finiteFloat(a.TargetPoint.Y) ||
		!finiteFloat(a.EndPoint.X) || !finiteFloat(a.EndPoint.Y) ||
		!finiteFloat(a.DeltaX) || !finiteFloat(a.DeltaY) {
		return fmt.Errorf("%w: non-finite numeric parameter", ErrUnsupportedAction)
	}
	if math.Abs(a.TargetPoint.X) > maxCoordAbs || math.Abs(a.TargetPoint.Y) > maxCoordAbs ||
		math.Abs(a.EndPoint.X) > maxCoordAbs || math.Abs(a.EndPoint.Y) > maxCoordAbs {
		return fmt.Errorf("%w: coordinate out of bounds", ErrUnsupportedAction)
	}
	if math.Abs(a.DeltaX) > maxScrollDelta || math.Abs(a.DeltaY) > maxScrollDelta {
		return fmt.Errorf("%w: scroll delta out of bounds", ErrUnsupportedAction)
	}
	if len(a.Keys) > maxActionKeys {
		return fmt.Errorf("%w: too many keys (%d)", ErrUnsupportedAction, len(a.Keys))
	}
	for _, k := range a.Keys {
		if !ValidKeyToken(k) {
			return fmt.Errorf("%w: invalid key token %q", ErrUnsupportedAction, k)
		}
	}
	if a.MouseButton != "" && !ValidMouseButton(a.MouseButton) {
		return fmt.Errorf("%w: invalid mouse button %q", ErrUnsupportedAction, a.MouseButton)
	}
	if len(a.Text) > maxActionTextBytes || !utf8.ValidString(a.Text) {
		return fmt.Errorf("%w: invalid text payload", ErrUnsupportedAction)
	}
	return nil
}

// minimumRisk computes the broker-authoritative risk floor and irreversibility baseline
// independent of client-declared hints.
func minimumRisk(a domain.Action) (domain.ActionRisk, bool, error) {
	switch a.Kind {
	case domain.ActionMove:
		if a.Hold || len(a.Keys) != 0 || a.MouseButton != "" {
			return domain.RiskL2Interactive, false, nil
		}
		return domain.RiskL1LowImpact, false, nil
	case domain.ActionScroll, domain.ActionRelease:
		return domain.RiskL1LowImpact, false, nil
	case domain.ActionClick, domain.ActionDoubleClick, domain.ActionRightClick,
		domain.ActionDrag, domain.ActionText, domain.ActionPress,
		domain.ActionHotkey, domain.ActionFocusWindow:
		return domain.RiskL2Interactive, false, nil
	default:
		return domain.RiskL3HighRisk, true, fmt.Errorf("%w: unknown kind %q", ErrUnsupportedAction, a.Kind)
	}
}

type approvalDigestEnvelope struct {
	SessionID           string               `json:"session_id"`
	Epoch               uint64               `json:"epoch"`
	PrincipalID         string               `json:"principal_id"`
	PrincipalRole       domain.PrincipalRole `json:"principal_role"`
	ActionID            string               `json:"action_id"`
	ObservationID       string               `json:"observation_id"`
	PolicyRevision      uint64               `json:"policy_revision"`
	TargetWindowID      string               `json:"target_window_id"`
	TargetPID           int                  `json:"target_pid"`
	TargetProcStartNano int64                `json:"target_proc_start_nano"`
	DisplayRevision     uint64               `json:"display_revision"`
	TargetRevision      uint64               `json:"target_revision"`
	TargetRegionDigest  string               `json:"target_region_digest"`
	Action              domain.Action        `json:"action"`
}

func computeApprovalDigest(
	sessionID string,
	epoch uint64,
	principalID string,
	principalRole domain.PrincipalRole,
	actionID string,
	observationID string,
	policyRev uint64,
	target approvalTarget,
	act domain.Action,
) (string, error) {
	env := approvalDigestEnvelope{
		SessionID:           sessionID,
		Epoch:               epoch,
		PrincipalID:         principalID,
		PrincipalRole:       principalRole,
		ActionID:            actionID,
		ObservationID:       observationID,
		PolicyRevision:      policyRev,
		TargetWindowID:      target.Window.WindowID,
		TargetPID:           target.Window.PID,
		TargetProcStartNano: target.Window.ProcessStartUnixNano,
		DisplayRevision:     target.DisplayRevision,
		TargetRevision:      target.TargetRevision,
		TargetRegionDigest:  target.RegionDigest,
		Action:              act,
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
