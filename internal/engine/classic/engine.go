package classic

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"slices"
	"strings"
	"time"

	"github.com/web-casa/divemakeup/internal/decision"
	"github.com/web-casa/divemakeup/internal/decision/grounding"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ports"
	"github.com/web-casa/divemakeup/internal/telemetry"
)

const (
	defaultMaxSteps               = 12
	defaultMaxConsecutiveRefusals = 3
	maxAllowedRefusalLimit        = 5
	defaultUnchangedScreenLimit   = 2
	maxAllowedUnchangedLimit      = 5
	unchangedBucketDeltaThreshold = 8
)

var (
	// ErrCheckpointAmbiguousPending fails closed when resuming a checkpoint containing
	// any unverified submitted, pending, or unknown action step (Codex P0-3).
	ErrCheckpointAmbiguousPending = errors.New("classic: cannot resume checkpoint with pending, submitted-unverified, or unknown steps (fail-closed)")
)

// RunStatus classifies the terminal or paused state of a Classic Engine execution run.
type RunStatus string

const (
	RunCompleted                 RunStatus = "completed"
	RunPausedApproval            RunStatus = "paused_approval"
	RunPausedClarification       RunStatus = "paused_clarification"
	RunPausedConsecutiveRefusals RunStatus = "paused_consecutive_refusals"
	RunPausedUnchangedScreen     RunStatus = "paused_unchanged_screen"
	RunPausedUnverified          RunStatus = "paused_unverified"
	RunPausedMaxSteps            RunStatus = "paused_max_steps"
	RunPausedUnknown             RunStatus = "paused_unknown"
	RunPausedPrivacy             RunStatus = "paused_privacy_or_exclusion"
	RunPausedRejected            RunStatus = "paused_rejected"
	RunStoppedEpoch              RunStatus = "stopped_epoch"
	RunFailed                    RunStatus = "failed"
)

// CheckpointState captures a serializable, fail-closed execution checkpoint.
// ResumeFromCheckpoint refuses to resume whenever HasAmbiguousPending is true or any
// transcript step is unverified-submitted, pending, or unknown (Codex P0-3).
type CheckpointState struct {
	TaskID              string           `json:"task_id"`
	Prompt              string           `json:"prompt"`
	NextSeq             int              `json:"next_seq"`
	Transcript          []StepTranscript `json:"transcript"`
	HasAmbiguousPending bool             `json:"has_ambiguous_pending"`
	SafeToResume        bool             `json:"safe_to_resume"`
}

// ValidateForResume fails closed if checkpoint metadata is invalid, NextSeq regresses below
// any recorded step Seq, or any step has unknown/corrupt/unverified OS state (Codex P0-3, Pi Shard 2 P1-3).
func (c CheckpointState) ValidateForResume() error {
	if strings.TrimSpace(c.TaskID) == "" || strings.TrimSpace(c.Prompt) == "" || c.NextSeq < 1 {
		return errors.New("classic: invalid checkpoint metadata")
	}
	if c.HasAmbiguousPending || !c.SafeToResume {
		return ErrCheckpointAmbiguousPending
	}
	maxSeq := 0
	for _, st := range c.Transcript {
		if st.Seq <= 0 || st.Seq <= maxSeq {
			return ErrCheckpointAmbiguousPending
		}
		maxSeq = st.Seq
		switch st.Outcome {
		case "verified":
			if !st.Verified {
				return ErrCheckpointAmbiguousPending
			}
		case "submitted":
			if !st.Verified {
				return ErrCheckpointAmbiguousPending
			}
		case "rejected", "failed":
			// Safely unexecuted or definitively failed prior steps are non-ambiguous.
		default:
			// Fail closed on "unknown", "not_started", empty, or unrecognized/corrupt outcome values!
			return ErrCheckpointAmbiguousPending
		}
	}
	if maxSeq > 0 && c.NextSeq <= maxSeq {
		return ErrCheckpointAmbiguousPending
	}
	return nil
}

// PendingStepIntent is persisted BEFORE calling ActionProposer.Propose (Codex P0-2).
type PendingStepIntent struct {
	TaskID     string
	Seq        int
	ActionID   string
	Epoch      uint64
	ActionKind string
	Summary    string
}

// StepPersistence records step intents and post-dispatch verification status without coupling
// internal/engine/classic to internal/store or internal/broker (Codex P0-2 & P1-6).
type StepPersistence interface {
	RecordPendingStep(ctx context.Context, intent PendingStepIntent) error
	FinalizeStep(ctx context.Context, taskID, actionID string, outcome domain.Outcome, verified bool, latencyMS float64) error
}

// PostVerifier evaluates whether a freshly captured post-action observation confirms the intended
// effect of an OutcomeSubmitted OS action (Codex P0-2 & P1-1).
type PostVerifier func(ctx context.Context, before, after domain.ObservationSnapshot, act domain.Action) (verified bool, detail string)

// Config configures a pure-Go Classic discrete observe->plan->propose->verify engine.
type Config struct {
	SessionID              string
	PrincipalID            string
	PrincipalRole          domain.PrincipalRole
	ShareMode              domain.ShareMode
	AuthorizedDisplayIDs   []string
	StartSeq               int // Optional starting logical step sequence (default 1; advances on explicit resume).
	MaxSteps               int
	MaxConsecutiveRefusals int // Circuit breaker for consecutive unsubmitted planner refusals (default 3, max 5).
	UnchangedScreenLimit   int // Pause after N consecutive verified steps with unchanged interior screen (default 2, max 5).
	Observer               ports.Observer
	Proposer               ports.ActionProposer
	Planner                Planner
	Decider                decision.Engine
	Steps                  StepPersistence
	PostVerifier           PostVerifier
	ExclusionHealthy       func() bool
	Epochs                 *domain.EpochController
	EpochCheck             func(expectedEpoch uint64) bool // Optional remote broker epoch check (Codex P1-7).
	Clocks                 *telemetry.SixClockTracker
	GroundingMode          string
	VLMGrounder            grounding.VLMResolver
	AXElementsFn           func(ctx context.Context, pid int) []grounding.Element
	AXSnapshotFn           func(ctx context.Context, pid int) (elements []grounding.Element, truncated bool) // Preferred over AXElementsFn so Truncated propagates fail-closed (Pi Shard 2 P1-1).
}

// RunResult summarizes a completed or safely paused Classic Engine run.
type RunResult struct {
	TaskID          string
	Status          RunStatus
	StepsRun        int
	Summary         string
	ClarifyQuestion string
	ChallengeID     string
	Detail          string
	Transcript      []StepTranscript
	Checkpoint      CheckpointState
}

// Engine executes bounded discrete Computer Use loops strictly through SafetyBroker's
// ports.ActionProposer interface — NEVER holding direct OS input handles or SQLite handles.
type Engine struct {
	cfg Config
}

// NewEngine validates required components and creates a fail-closed Classic Engine.
func NewEngine(cfg Config) (*Engine, error) {
	if strings.TrimSpace(cfg.SessionID) == "" {
		return nil, errors.New("classic: SessionID is required")
	}
	if cfg.Observer == nil {
		return nil, errors.New("classic: Observer is required")
	}
	if cfg.Proposer == nil {
		return nil, errors.New("classic: ActionProposer is required")
	}
	if cfg.Planner == nil {
		return nil, errors.New("classic: Planner is required")
	}
	if cfg.Decider == nil {
		cfg.Decider = decision.NewLocalDecider()
	}
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = defaultMaxSteps
	}
	if cfg.MaxConsecutiveRefusals <= 0 {
		cfg.MaxConsecutiveRefusals = defaultMaxConsecutiveRefusals
	}
	if cfg.MaxConsecutiveRefusals > maxAllowedRefusalLimit {
		cfg.MaxConsecutiveRefusals = maxAllowedRefusalLimit
	}
	if cfg.UnchangedScreenLimit <= 0 {
		cfg.UnchangedScreenLimit = defaultUnchangedScreenLimit
	}
	if cfg.UnchangedScreenLimit > maxAllowedUnchangedLimit {
		cfg.UnchangedScreenLimit = maxAllowedUnchangedLimit
	}
	if cfg.StartSeq <= 0 {
		cfg.StartSeq = 1
	}
	if cfg.PrincipalRole == "" {
		cfg.PrincipalRole = domain.RoleRuntime
	}
	return &Engine{cfg: cfg}, nil
}

func (e *Engine) currentEpoch(fallback uint64) uint64 {
	if e.cfg.Epochs != nil {
		return e.cfg.Epochs.Current()
	}
	return fallback
}

func (e *Engine) epochValid(epoch uint64) bool {
	if e.cfg.Epochs != nil && !e.cfg.Epochs.IsValid(epoch) {
		return false
	}
	if e.cfg.EpochCheck != nil && !e.cfg.EpochCheck(epoch) {
		return false
	}
	return true
}

func (e *Engine) captureSafeObservation(ctx context.Context, epoch uint64) (domain.ObservationSnapshot, error) {
	// Codex P1-4 & P1-7: refuse capture/upload whenever ShareMode is disabled, display scope is empty
	// for pinned modes, or capture-side self-exclusion health is unverified.
	if e.cfg.ShareMode == domain.ShareDisabled {
		return domain.ObservationSnapshot{}, errors.New("classic: screen sharing disabled (fail-closed)")
	}
	if (e.cfg.ShareMode == domain.SharePinnedDisplay || e.cfg.ShareMode == domain.ShareExplicitDisplays) &&
		len(e.cfg.AuthorizedDisplayIDs) == 0 {
		return domain.ObservationSnapshot{}, errors.New("classic: authorized display IDs required for pinned/explicit share mode")
	}
	if e.cfg.ExclusionHealthy != nil && !e.cfg.ExclusionHealthy() {
		return domain.ObservationSnapshot{}, errors.New("classic: capture self-exclusion unverified (fail-closed)")
	}

	snap, err := e.cfg.Observer.Capture(ctx, ports.CaptureRequest{
		SessionID:            e.cfg.SessionID,
		Epoch:                epoch,
		ShareMode:            e.cfg.ShareMode,
		AuthorizedDisplayIDs: e.cfg.AuthorizedDisplayIDs,
	})
	if err != nil {
		return domain.ObservationSnapshot{}, err
	}
	// Re-check ExclusionHealthy after capture in case Capture updated the live exclusion state machine (ZCode P1-2).
	if e.cfg.ExclusionHealthy != nil && !e.cfg.ExclusionHealthy() {
		return domain.ObservationSnapshot{}, errors.New("classic: capture self-exclusion degraded during frame capture (fail-closed)")
	}
	// Never transmit self-polluted, secure-input, sensitive-app, or elevated/unknown UIPI observations to models.
	if snap.SelfPolluted {
		return domain.ObservationSnapshot{}, errors.New("classic: self-polluted capture frame blocked from model upload")
	}
	if snap.ActiveWindow.IsSecureInput || snap.ActiveWindow.SensitiveApp {
		return domain.ObservationSnapshot{}, errors.New("classic: sensitive app or secure input blocked from model upload")
	}
	if snap.ActiveWindow.Integrity == domain.IntegrityUnknown || snap.ActiveWindow.Integrity >= domain.IntegrityHigh {
		return domain.ObservationSnapshot{}, errors.New("classic: unknown or elevated UIPI target blocked from model upload")
	}
	return snap, nil
}

// Run executes up to cfg.MaxSteps bounded iterations for taskID starting at startEpoch.
// It NEVER auto-retries OutcomeSubmitted (without fresh verification), OutcomeUnknown,
// ApprovalRequired, persistence failures, or epoch revocations (Codex P0-2, P0-3, P1-2, P2-3).
func (e *Engine) Run(ctx context.Context, taskID, prompt string, startEpoch uint64) (RunResult, error) {
	return e.runInternal(ctx, taskID, prompt, startEpoch, e.cfg.StartSeq, nil)
}

// ResumeFromCheckpoint validates cp fail-closed before resuming from cp.NextSeq with prior transcript.
// Any checkpoint with pending, submitted-unverified, or unknown steps is rejected with ErrCheckpointAmbiguousPending.
func (e *Engine) ResumeFromCheckpoint(ctx context.Context, cp CheckpointState, startEpoch uint64) (RunResult, error) {
	if err := cp.ValidateForResume(); err != nil {
		return RunResult{
			TaskID:     cp.TaskID,
			Status:     RunPausedUnknown,
			Detail:     err.Error(),
			Transcript: slices.Clone(cp.Transcript),
			Checkpoint: cp,
		}, err
	}
	return e.runInternal(ctx, cp.TaskID, cp.Prompt, startEpoch, cp.NextSeq, cp.Transcript)
}

func (e *Engine) runInternal(
	ctx context.Context,
	taskID, prompt string,
	startEpoch uint64,
	startSeq int,
	priorTranscript []StepTranscript,
) (RunResult, error) {
	if strings.TrimSpace(taskID) == "" || strings.TrimSpace(prompt) == "" {
		return RunResult{TaskID: taskID, Status: RunFailed}, errors.New("classic: taskID and prompt are required")
	}
	if startEpoch == 0 {
		startEpoch = e.currentEpoch(1)
	}
	if startSeq <= 0 {
		startSeq = 1
	}
	res := RunResult{
		TaskID:     taskID,
		Transcript: slices.Clone(priorTranscript),
	}

	nextSeq := startSeq
	buildCheckpoint := func(ambiguous bool, safe bool) CheckpointState {
		return CheckpointState{
			TaskID:              taskID,
			Prompt:              prompt,
			NextSeq:             nextSeq,
			Transcript:          slices.Clone(res.Transcript),
			HasAmbiguousPending: ambiguous,
			SafeToResume:        safe && !ambiguous,
		}
	}

	consecutiveRefusals := 0
	consecutiveUnchanged := 0
	var pendingVerifiedBefore *screenPerceptualDigest
	advisoryHint := ""

	// Track logical action sequence independently from unsubmitted planner refusals so refusals
	// neither create actionID gaps nor inflate StepsRun (Pi Shard 2 P2-6).
	seq := startSeq
	maxLoopTurns := e.cfg.MaxSteps + e.cfg.MaxConsecutiveRefusals
	for turn := 0; turn < maxLoopTurns && res.StepsRun < e.cfg.MaxSteps; turn++ {
		nextSeq = seq
		if err := ctx.Err(); err != nil {
			res.Status = RunStoppedEpoch
			res.Detail = err.Error()
			res.Checkpoint = buildCheckpoint(false, true)
			return res, err
		}
		if !e.epochValid(startEpoch) {
			res.Status = RunStoppedEpoch
			res.Detail = "execution epoch revoked before observation"
			res.Checkpoint = buildCheckpoint(false, true)
			return res, nil
		}

		// 1. Privacy & ExclusionHealth gated observation.
		tObs := time.Now()
		before, err := e.captureSafeObservation(ctx, startEpoch)
		if e.cfg.Clocks != nil {
			e.cfg.Clocks.Record(telemetry.ClockObs, time.Since(tObs))
		}
		if err != nil {
			res.Status = RunPausedPrivacy
			res.Detail = err.Error()
			res.Checkpoint = buildCheckpoint(false, true)
			return res, err
		}
		if before.ObservationID == "" {
			before.ObservationID = fmt.Sprintf("%s-obs-%03d", taskID, seq)
		}

		// Compare interior-masked perceptual screen change ONCE per verified step; always clear
		// pendingVerifiedBefore so frameless turns never compare stale digests across gaps (Pi Shard 2 P2-5).
		prevDigest := pendingVerifiedBefore
		pendingVerifiedBefore = nil
		if prevDigest != nil {
			if len(before.EncodedJPEG) > 0 {
				curDigest := computeInteriorPerceptualDigest(before.EncodedJPEG)
				if curDigest.unchangedFrom(*prevDigest) {
					consecutiveUnchanged++
					if consecutiveUnchanged >= e.cfg.UnchangedScreenLimit {
						res.Status = RunPausedUnchangedScreen
						res.Detail = fmt.Sprintf("interior screen unchanged across %d consecutive verified steps", consecutiveUnchanged)
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					}
					advisoryHint = "Interior screen appeared visually unchanged after the previous verified step; choose a different target, verify focus, or ask the user for clarification."
				} else {
					consecutiveUnchanged = 0
					advisoryHint = ""
				}
			} else {
				consecutiveUnchanged = 0
				advisoryHint = ""
			}
		}

		// 2. Discrete model planning call (never sees secrets or sensitive/polluted frames).
		tInf := time.Now()
		plan, err := e.cfg.Planner.Plan(ctx, PlanRequest{
			TaskID:       taskID,
			Prompt:       prompt,
			StepSeq:      seq,
			History:      res.Transcript,
			Observation:  before,
			AdvisoryHint: advisoryHint,
		})
		if e.cfg.Clocks != nil {
			e.cfg.Clocks.Record(telemetry.ClockInf, time.Since(tInf))
		}
		if err != nil {
			res.Status = RunFailed
			res.Detail = err.Error()
			res.Checkpoint = buildCheckpoint(false, true)
			return res, err
		}
		if cq := sanitizePlannerText(plan.ClarifyQuestion); cq != "" {
			res.Status = RunPausedClarification
			res.ClarifyQuestion = cq
			res.Summary = sanitizePlannerText(plan.Summary)
			res.Detail = "planner requested user clarification before acting"
			res.Checkpoint = buildCheckpoint(false, true)
			return res, nil
		}
		// 3-turn consecutive UNSUBMITTED planner refusal circuit breaker (Codex P0-3: applies ONLY
		// before any OS action is proposed; NEVER retries broker denials, unknown, or unverified steps).
		if plan.Refused {
			consecutiveRefusals++
			if consecutiveRefusals >= e.cfg.MaxConsecutiveRefusals {
				res.Status = RunPausedConsecutiveRefusals
				res.Summary = plan.Summary
				res.Detail = fmt.Sprintf("planner refused %d consecutive turns without submitting an OS action", consecutiveRefusals)
				res.Checkpoint = buildCheckpoint(false, true)
				return res, nil
			}
			advisoryHint = "Previous planning turn refused without proposing a safe action; either propose a valid bounded action, ask a clarification question, or return done=true."
			continue
		}
		consecutiveRefusals = 0
		if plan.Done {
			res.Status = RunCompleted
			res.Summary = plan.Summary
			res.Checkpoint = buildCheckpoint(false, true)
			return res, nil
		}
		if plan.Action == nil {
			res.Status = RunFailed
			res.Detail = "planner returned nil action"
			res.Checkpoint = buildCheckpoint(false, true)
			return res, errors.New(res.Detail)
		}

		if !e.epochValid(startEpoch) {
			res.Status = RunStoppedEpoch
			res.Detail = "execution epoch revoked before proposal"
			res.Checkpoint = buildCheckpoint(false, true)
			return res, nil
		}

		// 3. Local fail-closed risk pre-evaluation (broker re-enforces authoritatively server-side).
		act := *plan.Action
		if act.TargetWindowID == "" {
			act.TargetWindowID = before.ActiveWindow.WindowID
		}
		if act.Summary == "" {
			act.Summary = plan.Summary
		}
		// 3a. Hybrid AX / L2 VLM grounding refinement when configured (fail-closed in ax_only mode,
		// propagating SnapshotTruncated from AXSnapshotFn — Pi Shard 2 P1-1 & P2-4).
		if e.cfg.GroundingMode != "" && (act.Kind == domain.ActionClick || act.Kind == domain.ActionDoubleClick || act.Kind == domain.ActionRightClick || act.Kind == domain.ActionMove) {
			var els []grounding.Element
			var axTruncated bool
			if e.cfg.AXSnapshotFn != nil {
				els, axTruncated = e.cfg.AXSnapshotFn(ctx, before.ActiveWindow.PID)
			} else if e.cfg.AXElementsFn != nil {
				els = e.cfg.AXElementsFn(ctx, before.ActiveWindow.PID)
			}
			pt := act.TargetPoint
			gReq := grounding.ResolveRequest{
				Mode:              e.cfg.GroundingMode,
				Target:            act.Summary,
				RawPoint:          &pt,
				Elements:          els,
				SnapshotTruncated: axTruncated,
				FrameJPEG:         before.EncodedJPEG,
			}
			if before.Layout.EncodedSize.Valid() {
				gReq.FrameWidth = int(before.Layout.EncodedSize.Width)
				gReq.FrameHeight = int(before.Layout.EncodedSize.Height)
				if len(before.Layout.Tiles) == 1 {
					if before.Layout.Tiles[0].LogicalBounds.Valid() {
						gReq.DisplayBounds = before.Layout.Tiles[0].LogicalBounds
					} else if before.Layout.Tiles[0].PhysicalBounds.Valid() {
						gReq.DisplayBounds = before.Layout.Tiles[0].PhysicalBounds
					}
				}
			}
			gRes, gErr := grounding.ResolveTarget(ctx, e.cfg.VLMGrounder, gReq)
			if gErr != nil {
				res.Status = RunPausedRejected
				res.Detail = gErr.Error()
				res.Checkpoint = buildCheckpoint(false, true)
				return res, gErr
			}
			act.TargetPoint = gRes.Point
		}
		riskEval := decision.EvaluateRiskFailClosed(
			ctx,
			e.cfg.Decider,
			&before,
			act.BaseRisk,
			decision.Question{
				Name:         "risk",
				Kind:         decision.KindPredicate,
				Instructions: "Does this planned desktop action involve sensitive credentials, payment, deletion, or unexpected UI state?",
			},
			0.70,
			0.60,
		)
		if riskEval.EffectiveRisk > act.BaseRisk {
			act.BaseRisk = riskEval.EffectiveRisk
		}

		// 4. Deterministic logical step actionID (independent of epoch!) persisted BEFORE proposing to SafetyBroker
		// so epoch bumps or restarts can NEVER silently duplicate logical step seq (Codex P0-2 & P1-2).
		actionID := fmt.Sprintf("%s-s%03d", taskID, seq)
		if e.cfg.Steps != nil {
			if err := e.cfg.Steps.RecordPendingStep(ctx, PendingStepIntent{
				TaskID:     taskID,
				Seq:        seq,
				ActionID:   actionID,
				Epoch:      startEpoch,
				ActionKind: string(act.Kind),
				Summary:    act.Summary,
			}); err != nil {
				res.Status = RunPausedUnknown
				res.Detail = fmt.Sprintf("persist pending step failed (aborted before dispatch): %v", err)
				res.Checkpoint = buildCheckpoint(true, false)
				return res, err
			}
		}

		// 5. Submit proposal strictly via ports.ActionProposer (SafetyBroker IPC).
		t0 := time.Now()
		prop := domain.ActionProposal{
			ActionID:        actionID,
			SessionID:       e.cfg.SessionID,
			Epoch:           startEpoch,
			PrincipalID:     e.cfg.PrincipalID,
			PrincipalRole:   e.cfg.PrincipalRole,
			ObservationID:   before.ObservationID,
			DisplayRevision: before.DisplayRevision,
			TargetRevision:  before.TargetRevision,
			Action:          act,
		}
		propRes, propErr := e.cfg.Proposer.Propose(ctx, prop)
		dispDur := time.Since(t0)
		if e.cfg.Clocks != nil {
			e.cfg.Clocks.Record(telemetry.ClockDisp, dispDur)
		}
		latencyMS := float64(dispDur.Microseconds()) / 1000.0
		res.StepsRun++

		finalize := func(outcome domain.Outcome, verified bool) error {
			res.Transcript = append(res.Transcript, StepTranscript{
				Seq:        seq,
				ActionID:   actionID,
				ActionKind: string(act.Kind),
				Summary:    act.Summary,
				Outcome:    outcomeLabel(outcome),
				Verified:   verified,
			})
			if e.cfg.Steps != nil {
				return e.cfg.Steps.FinalizeStep(ctx, taskID, actionID, outcome, verified, latencyMS)
			}
			return nil
		}

		// 6. Strict outcome state machine — NEVER auto-retry ambiguous/submitted-unverified/unknown actions (Codex P0-2)
		// AND NEVER swallow FinalizeStep persistence errors (Codex P2-3, ZCode P2-2).
		if propErr != nil {
			outcome := propRes.Outcome
			if outcome == domain.OutcomeNotStarted {
				outcome = domain.OutcomeUnknown
			}
			_ = finalize(outcome, false)
			if outcome == domain.OutcomeRejected {
				res.Status = RunPausedRejected
				res.Checkpoint = buildCheckpoint(false, false)
			} else {
				res.Status = RunPausedUnknown
				res.Checkpoint = buildCheckpoint(true, false)
			}
			res.Detail = propErr.Error()
			return res, propErr
		}

		if propRes.ApprovalRequired {
			if fErr := finalize(domain.OutcomeNotStarted, false); fErr != nil {
				res.Status = RunPausedUnknown
				res.Detail = fmt.Sprintf("finalize approval pause failed: %v", fErr)
				res.Checkpoint = buildCheckpoint(true, false)
				return res, fErr
			}
			res.Status = RunPausedApproval
			res.ChallengeID = propRes.ChallengeID
			res.Detail = propRes.Reason
			res.Checkpoint = buildCheckpoint(true, false)
			return res, nil
		}

		switch propRes.Outcome {
		case domain.OutcomeVerified:
			if fErr := finalize(domain.OutcomeVerified, true); fErr != nil {
				res.Status = RunPausedUnknown
				res.Detail = fmt.Sprintf("finalize verified step failed: %v", fErr)
				res.Checkpoint = buildCheckpoint(true, false)
				return res, fErr
			}
			seq++
			nextSeq = seq
			if len(before.EncodedJPEG) > 0 {
				d := computeInteriorPerceptualDigest(before.EncodedJPEG)
				pendingVerifiedBefore = &d
			} else {
				pendingVerifiedBefore = nil
			}
			continue

		case domain.OutcomeSubmitted:
			// Codex P0-2 & ZCode P2-7: Verify epoch BEFORE post-action capture, then require substantive
			// PostVerifier confirmation before advancing; otherwise PAUSE cleanly.
			if !e.epochValid(startEpoch) {
				_ = finalize(domain.OutcomeSubmitted, false)
				res.Status = RunStoppedEpoch
				res.Detail = "execution epoch revoked before post-action verification"
				res.Checkpoint = buildCheckpoint(true, false)
				return res, nil
			}
			if e.cfg.PostVerifier == nil {
				_ = finalize(domain.OutcomeSubmitted, false)
				res.Status = RunPausedUnverified
				res.Detail = "action submitted to OS without PostVerifier; paused to prevent duplicate execution"
				res.Checkpoint = buildCheckpoint(true, false)
				return res, nil
			}
			after, capErr := e.captureSafeObservation(ctx, startEpoch)
			if capErr != nil {
				_ = finalize(domain.OutcomeSubmitted, false)
				res.Status = RunPausedUnverified
				res.Detail = fmt.Sprintf("post-action observation failed: %v", capErr)
				res.Checkpoint = buildCheckpoint(true, false)
				return res, nil
			}
			ok, detail := e.cfg.PostVerifier(ctx, before, after, act)
			if fErr := finalize(domain.OutcomeSubmitted, ok); fErr != nil {
				res.Status = RunPausedUnknown
				res.Detail = fmt.Sprintf("finalize submitted step failed: %v", fErr)
				res.Checkpoint = buildCheckpoint(true, false)
				return res, fErr
			}
			if !ok {
				res.Status = RunPausedUnverified
				res.Detail = detail
				if res.Detail == "" {
					res.Detail = "postcondition verification did not confirm submitted action; paused"
				}
				res.Checkpoint = buildCheckpoint(true, false)
				return res, nil
			}
			seq++
			nextSeq = seq
			pendingVerifiedBefore = nil
			if len(after.EncodedJPEG) > 0 && len(before.EncodedJPEG) > 0 {
				beforeDigest := computeInteriorPerceptualDigest(before.EncodedJPEG)
				afterDigest := computeInteriorPerceptualDigest(after.EncodedJPEG)
				if afterDigest.unchangedFrom(beforeDigest) {
					consecutiveUnchanged++
					if consecutiveUnchanged >= e.cfg.UnchangedScreenLimit {
						res.Status = RunPausedUnchangedScreen
						res.Detail = fmt.Sprintf("interior screen unchanged across %d consecutive verified steps", consecutiveUnchanged)
						res.Checkpoint = buildCheckpoint(false, true)
						return res, nil
					}
					advisoryHint = "Interior screen appeared visually unchanged after the previous verified step; choose a different target, verify focus, or ask the user for clarification."
				} else {
					consecutiveUnchanged = 0
					advisoryHint = ""
				}
			} else {
				consecutiveUnchanged = 0
				advisoryHint = ""
			}
			continue

		case domain.OutcomeUnknown:
			_ = finalize(domain.OutcomeUnknown, false)
			res.Status = RunPausedUnknown
			res.Detail = propRes.Reason
			res.Checkpoint = buildCheckpoint(true, false)
			return res, nil

		default:
			_ = finalize(propRes.Outcome, false)
			res.Status = RunPausedRejected
			res.Detail = propRes.Reason
			res.Checkpoint = buildCheckpoint(false, false)
			return res, nil
		}
	}

	res.Status = RunPausedMaxSteps
	res.Detail = fmt.Sprintf("reached max step limit (%d)", e.cfg.MaxSteps)
	res.Checkpoint = buildCheckpoint(false, true)
	return res, nil
}

type screenPerceptualDigest struct {
	isGrid  bool
	buckets [64]uint8
	rawHash string
}

func computeInteriorPerceptualDigest(jpegBytes []byte) screenPerceptualDigest {
	img, err := jpeg.Decode(bytes.NewReader(jpegBytes))
	if err != nil || img == nil || img.Bounds().Empty() {
		sum := sha256.Sum256(jpegBytes)
		return screenPerceptualDigest{rawHash: hex.EncodeToString(sum[:])}
	}
	b := img.Bounds()
	// Exclude outer 8% margin (system clock, battery, menu bar, cursor shadow).
	mx := int(float64(b.Dx()) * 0.08)
	my := int(float64(b.Dy()) * 0.08)
	inner := image.Rect(b.Min.X+mx, b.Min.Y+my, b.Max.X-mx, b.Max.Y-my)
	if inner.Empty() {
		inner = b
	}
	var out screenPerceptualDigest
	out.isGrid = true
	const cols, rows = 8, 8
	cellW := max(inner.Dx()/cols, 1)
	cellH := max(inner.Dy()/rows, 1)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			x0 := inner.Min.X + c*cellW
			y0 := inner.Min.Y + r*cellH
			x1 := x0 + cellW
			y1 := y0 + cellH
			if c == cols-1 {
				x1 = inner.Max.X
			}
			if r == rows-1 {
				y1 = inner.Max.Y
			}
			var sum uint64
			var count uint64
			stepX := max((x1-x0)/8, 1)
			stepY := max((y1-y0)/8, 1)
			for y := y0; y < y1; y += stepY {
				for x := x0; x < x1; x += stepX {
					cr, cg, cb, _ := img.At(x, y).RGBA()
					luma := ((uint64(cr>>8)*77 + uint64(cg>>8)*150 + uint64(cb>>8)*29) >> 8)
					sum += luma
					count++
				}
			}
			if count > 0 {
				out.buckets[r*cols+c] = uint8(sum / count)
			}
		}
	}
	return out
}

func (d screenPerceptualDigest) unchangedFrom(other screenPerceptualDigest) bool {
	if d.isGrid && other.isGrid {
		maxDiff := 0
		for i := range d.buckets {
			diff := int(d.buckets[i]) - int(other.buckets[i])
			if diff < 0 {
				diff = -diff
			}
			if diff > maxDiff {
				maxDiff = diff
			}
		}
		return maxDiff < unchangedBucketDeltaThreshold
	}
	return d.rawHash != "" && d.rawHash == other.rawHash
}

func outcomeLabel(o domain.Outcome) string {
	switch o {
	case domain.OutcomeNotStarted:
		return "not_started"
	case domain.OutcomeSubmitted:
		return "submitted"
	case domain.OutcomeVerified:
		return "verified"
	case domain.OutcomeRejected:
		return "rejected"
	case domain.OutcomeFailed:
		return "failed"
	case domain.OutcomeUnknown:
		return "unknown"
	default:
		return "unknown"
	}
}
