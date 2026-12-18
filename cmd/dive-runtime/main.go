package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/decision"
	"github.com/web-casa/divemakeup/internal/decision/grounding"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/dsl"
	"github.com/web-casa/divemakeup/internal/engine/classic"
	"github.com/web-casa/divemakeup/internal/ipc"
	"github.com/web-casa/divemakeup/internal/platform/keychain"
	"github.com/web-casa/divemakeup/internal/platform/observe"
	"github.com/web-casa/divemakeup/internal/ports"
	"github.com/web-casa/divemakeup/internal/privacy"
	"github.com/web-casa/divemakeup/internal/telemetry"
)

// ipcActionProposer implements ports.ActionProposer strictly over authenticated local IPC.
// cmd/dive-runtime NEVER imports internal/broker, internal/executor, or internal/store (Codex P1-6).
type ipcActionProposer struct {
	client *ipc.Client
}

var _ ports.ActionProposer = (*ipcActionProposer)(nil)

func (p *ipcActionProposer) Propose(ctx context.Context, prop domain.ActionProposal) (domain.ActionResult, error) {
	var resp ipc.ProposalResponse
	if err := p.client.Call(ctx, ipc.MsgActionProposal, ipc.ProposalRequest{Proposal: prop}, &resp); err != nil {
		return domain.ActionResult{ActionID: prop.ActionID, Epoch: prop.Epoch, Outcome: domain.OutcomeUnknown, Reason: err.Error()}, err
	}
	return resp.Result, nil
}

// ipcStepPersistence routes fenced durable step intent recording through SafetyBroker's SQLite WAL.
type ipcStepPersistence struct {
	client   *ipc.Client
	claimGen int64
}

var _ classic.StepPersistence = (*ipcStepPersistence)(nil)

func (s *ipcStepPersistence) RecordPendingStep(ctx context.Context, intent classic.PendingStepIntent) error {
	return s.client.Call(ctx, ipc.MsgStepRecordPending, ipc.StepPendingRequest{
		TaskID:     intent.TaskID,
		ClaimGen:   s.claimGen,
		Seq:        intent.Seq,
		ActionID:   intent.ActionID,
		Epoch:      intent.Epoch,
		ActionKind: intent.ActionKind,
		Summary:    intent.Summary,
	}, nil)
}

func (s *ipcStepPersistence) FinalizeStep(ctx context.Context, taskID, actionID string, outcome domain.Outcome, verified bool, latencyMS float64) error {
	return s.client.Call(ctx, ipc.MsgStepFinalize, ipc.StepFinalizeRequest{
		TaskID:    taskID,
		ClaimGen:  s.claimGen,
		ActionID:  actionID,
		Outcome:   outcome,
		Verified:  verified,
		LatencyMS: latencyMS,
	}, nil)
}

// exclusionAwareObserver wraps observe.Observer so every Classic capture feeds privacy.ExclusionHealthMachine
// and fails closed if OS capture-side exclusion degrades or self-pollution occurs (Codex P1-7, ZCode P1-2).
type exclusionAwareObserver struct {
	inner *observe.Observer
	mu    sync.Mutex
	excl  *privacy.ExclusionHealthMachine
	seen  bool
}

var _ ports.Observer = (*exclusionAwareObserver)(nil)

func (o *exclusionAwareObserver) Displays(ctx context.Context) ([]domain.DisplayInfo, error) {
	return o.inner.Displays(ctx)
}

func (o *exclusionAwareObserver) ActiveWindow(ctx context.Context, excludePID int) (domain.WindowIdentity, error) {
	return o.inner.ActiveWindow(ctx, excludePID)
}

func (o *exclusionAwareObserver) Capture(ctx context.Context, req ports.CaptureRequest) (domain.ObservationSnapshot, error) {
	o.mu.Lock()
	var gen uint64
	if o.excl.NeedsVerification() {
		gen, _ = o.excl.BeginVerifying()
	} else {
		gen = o.excl.Generation()
	}
	o.mu.Unlock()

	out, err := o.inner.CaptureDetailed(ctx, req)

	o.mu.Lock()
	o.seen = true
	o.excl.RecordObservation(gen, out.DisplayRevision, out.Exclusion, out.SelfPollution, err)
	healthy := o.excl.CanUpload()
	o.mu.Unlock()
	if err != nil {
		return domain.ObservationSnapshot{}, err
	}
	if !healthy {
		return domain.ObservationSnapshot{}, fmt.Errorf("classic observer: capture self-exclusion unhealthy (%s)", out.Exclusion)
	}
	return out.Snapshot, nil
}

func (o *exclusionAwareObserver) Healthy() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.seen {
		return true // Pre-first-capture bootstrap; Capture() immediately evaluates and updates live OS exclusion.
	}
	return o.excl.CanUpload()
}

func parseShareMode(raw string) (domain.ShareMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "follow_active":
		return domain.ShareFollowActive, nil
	case "pinned_display":
		return domain.SharePinnedDisplay, nil
	case "explicit_displays":
		return domain.ShareExplicitDisplays, nil
	default:
		return domain.ShareDisabled, fmt.Errorf("invalid -classic-share-mode %q (allowed: follow_active, pinned_display, explicit_displays)", raw)
	}
}

func runClassicTask(
	logger *slog.Logger,
	configPath, ticketFile, taskID, prompt, provider, endpoint, model, apiKeyEnv, shareModeStr, displayIDsCSV string,
	excludePID, maxSteps int,
	approvalWait time.Duration,
	resumeCheckpointFile string,
) int {
	shareMode, err := parseShareMode(shareModeStr)
	if err != nil {
		logger.Error("fail-closed share mode validation failed", "err", err)
		return 1
	}
	var authDisplays []string
	for _, part := range strings.Split(displayIDsCSV, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			authDisplays = append(authDisplays, trimmed)
		}
	}
	if (shareMode == domain.SharePinnedDisplay || shareMode == domain.ShareExplicitDisplays) && len(authDisplays) == 0 {
		logger.Error("fail-closed: -classic-display-ids is required for pinned_display/explicit_displays")
		return 1
	}

	ticket, secret, err := ipc.ConsumeTicketFile(ticketFile)
	if err != nil {
		logger.Error("consume runtime IPC ticket failed", "err", err)
		return 1
	}
	if ticket.Role != domain.RoleRuntime {
		clear(secret)
		logger.Error("fail-closed: classic runtime requires RoleRuntime ticket", "role", ticket.Role)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	client, err := ipc.Dial(ctx, ticket.SocketPath, ticket.PrincipalID, secret)
	clear(secret)
	if err != nil {
		logger.Error("dial broker IPC failed", "err", err)
		return 1
	}
	defer func() { _ = client.Close() }()
	client.StartHeartbeat(ctx, 5*time.Second)

	var lease ipc.LeaseResponse
	if err := client.Call(ctx, ipc.MsgLeaseAcquire, ipc.LeaseRequest{}, &lease); err != nil {
		logger.Error("acquire write lease failed", "err", err)
		return 1
	}

	if strings.TrimSpace(taskID) == "" {
		taskID = fmt.Sprintf("task_rt_%d", time.Now().Unix())
	}
	// Fail-closed task creation & fenced ClaimTask (Codex P1-3, ZCode P2-3).
	if err := client.Call(ctx, ipc.MsgTaskCreate, ipc.TaskCreateRequest{
		ID:     taskID,
		Title:  taskID,
		Prompt: prompt,
	}, nil); err != nil {
		logger.Error("fail-closed: durable task creation failed", "task_id", taskID, "err", err)
		return 1
	}
	var claim ipc.TaskClaimResponse
	if err := client.Call(ctx, ipc.MsgTaskClaim, ipc.TaskClaimRequest{TaskID: taskID}, &claim); err != nil {
		logger.Error("fail-closed: fenced task claim failed", "task_id", taskID, "err", err)
		return 1
	}

	secReader := keychain.NewReader(config.DefaultServiceID)
	resolved, persistedCfg, rErr := resolveClassicPlannerSettings(classicPlannerResolveOpts{
		ConfigPath:   configPath,
		FlagProvider: provider,
		FlagEndpoint: endpoint,
		FlagModel:    model,
		FlagKeyEnv:   apiKeyEnv,
		Secrets:      secReader,
	})
	if rErr != nil {
		logger.Error("resolve classic planner configuration failed", "err", rErr)
		return 1
	}
	defer config.ZeroBytes(resolved.APIKey)
	logger.Info("resolved classic planner", "source", resolved.Source, "protocol", resolved.Protocol, "model", resolved.Model)

	var planner classic.Planner
	switch resolved.Protocol {
	case config.CustomProtocolAnthropic:
		ap, pErr := classic.NewAnthropicCompatPlanner(classic.AnthropicCompatConfig{
			Endpoint:    resolved.Endpoint,
			Model:       resolved.Model,
			APIKeyBytes: resolved.APIKey,
		})
		if pErr != nil {
			logger.Error("init Anthropic classic planner failed", "err", pErr)
			return 1
		}
		defer ap.Close()
		planner = ap
	case config.CustomProtocolOpenAIResponses:
		rp, pErr := classic.NewOpenAIResponsesPlanner(classic.OpenAICompatConfig{
			Endpoint:    resolved.Endpoint,
			Model:       resolved.Model,
			APIKeyBytes: resolved.APIKey,
		})
		if pErr != nil {
			logger.Error("init OpenAI Responses classic planner failed", "err", pErr)
			return 1
		}
		defer rp.Close()
		planner = rp
	default:
		op, pErr := classic.NewOpenAICompatPlanner(classic.OpenAICompatConfig{
			Endpoint:    resolved.Endpoint,
			Model:       resolved.Model,
			APIKeyBytes: resolved.APIKey,
		})
		if pErr != nil {
			logger.Error("init OpenAI-compat classic planner failed", "err", pErr)
			return 1
		}
		defer op.Close()
		planner = op
	}
	decider := buildRuntimeDecisionRouter(persistedCfg.Decision, secReader)
	vlmGrounder := buildRuntimeVLMGrounder(persistedCfg.Grounding, secReader)
	groundingMode := ""
	if persistedCfg.Grounding.Enabled {
		groundingMode = string(persistedCfg.Grounding.EffectiveMode())
	} else if persistedCfg.Grounding.Mode == config.GroundingModeAXOnly {
		groundingMode = string(config.GroundingModeAXOnly)
	}

	var excludePIDs []int
	if excludePID > 0 {
		excludePIDs = []int{excludePID}
	}
	rawObs := observe.New(observe.Options{ExcludePIDs: excludePIDs})
	defer rawObs.Close()
	obsAdapter := &exclusionAwareObserver{
		inner: rawObs,
		excl:  privacy.NewExclusionHealthMachine(time.Now),
	}

	// Authoritative broker epoch validation before capture, propose, and post-verification (Codex P1-7).
	epochCheck := func(expected uint64) bool {
		checkCtx, checkCancel := context.WithTimeout(ctx, 3*time.Second)
		defer checkCancel()
		var st ipc.BrokerStatusResponse
		if err := client.Call(checkCtx, ipc.MsgBrokerStatus, nil, &st); err != nil {
			return false
		}
		return st.MonitorHealthy && st.Epoch == expected
	}

	// Wire read-only AXSnapshotFn (including ParentTitle + Truncated propagation — Pi Shard 2 P1-1 & P2-9).
	axRunner := observe.NewBoundedAXRunner(2, 400*time.Millisecond)
	axSnapshotFn := func(callCtx context.Context, pid int) ([]grounding.Element, bool) {
		snap, axErr := observe.SnapshotUIElements(callCtx, axRunner, pid)
		if axErr != nil {
			return nil, false
		}
		out := make([]grounding.Element, 0, len(snap.Elements))
		for _, el := range snap.Elements {
			out = append(out, grounding.Element{
				ID:          el.ID,
				Role:        el.Role,
				Name:        el.Name,
				ParentTitle: el.ParentTitle,
				Bounds:      el.Bounds,
				Enabled:     el.Enabled,
				Focused:     el.Focused,
				Sensitive:   el.Sensitive,
			})
		}
		return out, snap.Truncated
	}

	eng, err := classic.NewEngine(classic.Config{
		SessionID:            lease.SessionID,
		PrincipalID:          ticket.PrincipalID,
		PrincipalRole:        ticket.Role,
		ShareMode:            shareMode,
		AuthorizedDisplayIDs: authDisplays,
		MaxSteps:             maxSteps,
		Observer:             obsAdapter,
		Proposer:             &ipcActionProposer{client: client},
		Planner:              planner,
		Decider:              decider,
		Steps:                &ipcStepPersistence{client: client, claimGen: claim.ClaimGen},
		ExclusionHealthy:     obsAdapter.Healthy,
		EpochCheck:           epochCheck,
		GroundingMode:        groundingMode,
		VLMGrounder:          vlmGrounder,
		AXSnapshotFn:         axSnapshotFn,
		// Substantive PostVerifier: checks real UI/window/digest state change, NOT timestamp-based ObservationID (Codex P1-1, ZCode P1-1).
		PostVerifier: func(_ context.Context, before, after domain.ObservationSnapshot, _ domain.Action) (bool, string) {
			if after.SelfPolluted {
				return false, "post-action frame self-polluted"
			}
			digestChanged := before.TargetRegionDigest != "" && after.TargetRegionDigest != "" && after.TargetRegionDigest != before.TargetRegionDigest
			windowChanged := after.ActiveWindow.WindowID != before.ActiveWindow.WindowID ||
				after.ActiveWindow.Title != before.ActiveWindow.Title ||
				after.TargetRevision != before.TargetRevision ||
				after.DisplayRevision != before.DisplayRevision
			if !digestChanged && !windowChanged {
				return false, "no observable UI state change after submitted action"
			}
			return true, "post-action observation confirmed UI state change"
		},
	})
	if err != nil {
		logger.Error("init classic engine failed", "err", err)
		return 1
	}

	var res classic.RunResult
	var runErr error
	if strings.TrimSpace(resumeCheckpointFile) != "" {
		rawCP, rErr := os.ReadFile(resumeCheckpointFile)
		if rErr != nil {
			logger.Error("read classic checkpoint file failed", "err", rErr)
			return 1
		}
		var cp classic.CheckpointState
		if uErr := json.Unmarshal(rawCP, &cp); uErr != nil {
			logger.Error("invalid classic checkpoint JSON", "err", uErr)
			return 1
		}
		res, runErr = eng.ResumeFromCheckpoint(ctx, cp, lease.Epoch)
	} else {
		res, runErr = eng.Run(ctx, taskID, prompt, lease.Epoch)
	}

	// Codex P1-4: On RunPausedApproval, keep the authenticated IPC connection + write lease + heartbeat
	// ALIVE until the approval window finishes or times out so pending challenges are NOT deleted by EOF!
	if res.Status == classic.RunPausedApproval && approvalWait > 0 {
		logger.Info("awaiting user decision in isolated approval window", "challenge_id", res.ChallengeID, "timeout", approvalWait)
		waitCtx, waitCancel := context.WithTimeout(ctx, approvalWait)
		tick := time.NewTicker(500 * time.Millisecond)
		for {
			select {
			case <-waitCtx.Done():
				goto doneApprovalWait
			case <-tick.C:
				var st ipc.BrokerStatusResponse
				if err := client.Call(waitCtx, ipc.MsgBrokerStatus, nil, &st); err != nil || st.Epoch != lease.Epoch {
					goto doneApprovalWait
				}
			}
		}
	doneApprovalWait:
		tick.Stop()
		waitCancel()
	}

	// Persist terminal or paused task status using fenced claim_gen (Codex P1-3).
	finalStatus := "paused"
	if res.Status == classic.RunCompleted {
		finalStatus = "completed"
	} else if res.Status == classic.RunFailed {
		finalStatus = "failed"
	}
	_ = client.Call(ctx, ipc.MsgTaskUpdateStatus, ipc.TaskStatusUpdateRequest{
		TaskID:        taskID,
		ClaimGen:      claim.ClaimGen,
		Status:        finalStatus,
		SpokenSummary: res.Summary,
		ResumeNote:    res.Detail,
	}, nil)

	_ = json.NewEncoder(os.Stdout).Encode(res)
	if runErr != nil {
		logger.Error("classic run ended with error", "status", res.Status, "err", runErr)
		return 1
	}
	return 0
}

func main() {
	configPath := flag.String("config", "", "Optional path to Dive Makeup config.json (defaults to OS user config path; supplies L3 Planner & L1 Decision)")
	ticketFile := flag.String("ticket-file", "", "Optional one-shot 0600 IPC ticket file to submit a proposal or run Classic task")
	proposalFile := flag.String("proposal-file", "", "Path to JSON proposal file (or '-' for stdin; avoids argv exposure)")
	proposalJSON := flag.String("proposal-json", "", "Deprecated: inline JSON proposal (prefer -proposal-file to avoid argv exposure)")
	classicPrompt := flag.String("classic-prompt", "", "Optional Classic Engine task goal (requires -ticket-file, -classic-endpoint, -classic-model)")
	classicTaskID := flag.String("classic-task-id", "", "Optional explicit task ID for Classic Engine mode")
	classicProvider := flag.String("classic-provider", "openai", "Classic planner protocol: openai or anthropic")
	classicEndpoint := flag.String("classic-endpoint", "", "HTTPS or loopback model endpoint for Classic Engine")
	classicModel := flag.String("classic-model", "", "Model ID for Classic Engine")
	classicKeyEnv := flag.String("classic-api-key-env", "", "Environment variable name holding API key (never pass secret on CLI)")
	classicShareMode := flag.String("classic-share-mode", "follow_active", "Share mode: follow_active, pinned_display, or explicit_displays")
	classicDisplayIDs := flag.String("classic-display-ids", "", "Comma-separated authorized display IDs for pinned/explicit share modes")
	classicExcludePID := flag.Int("classic-exclude-pid", 0, "Optional companion GUI PID to exclude from Classic capture")
	classicMaxSteps := flag.Int("classic-max-steps", 8, "Maximum discrete Classic Engine iterations")
	classicApprovalWait := flag.Duration("classic-approval-wait", 45*time.Second, "Keep IPC lease alive while awaiting isolated approval decision")
	classicResumeCheckpoint := flag.String("classic-resume-checkpoint", "", "Optional CheckpointState JSON file for fail-closed Classic Engine resume")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	if *ticketFile != "" && (strings.TrimSpace(*classicPrompt) != "" || strings.TrimSpace(*classicResumeCheckpoint) != "") {
		os.Exit(runClassicTask(logger, *configPath, *ticketFile, *classicTaskID, *classicPrompt, *classicProvider, *classicEndpoint, *classicModel, *classicKeyEnv, *classicShareMode, *classicDisplayIDs, *classicExcludePID, *classicMaxSteps, *classicApprovalWait, *classicResumeCheckpoint))
	}

	if *ticketFile != "" {
		var rawProp []byte
		switch {
		case *proposalFile == "-":
			var err error
			rawProp, err = io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
			if err != nil {
				logger.Error("read proposal from stdin failed", "err", err)
				os.Exit(1)
			}
		case *proposalFile != "":
			var err error
			rawProp, err = os.ReadFile(*proposalFile)
			if err != nil {
				logger.Error("read proposal file failed", "err", err)
				os.Exit(1)
			}
		case *proposalJSON != "":
			rawProp = []byte(*proposalJSON)
		default:
			logger.Error("-proposal-file (or -classic-prompt) is required when -ticket-file is set")
			os.Exit(1)
		}
		var prop domain.ActionProposal
		if err := json.Unmarshal(rawProp, &prop); err != nil {
			logger.Error("invalid proposal JSON", "err", err)
			os.Exit(1)
		}
		ticket, secret, err := ipc.ConsumeTicketFile(*ticketFile)
		if err != nil {
			logger.Error("consume runtime IPC ticket failed", "err", err)
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		client, err := ipc.Dial(ctx, ticket.SocketPath, ticket.PrincipalID, secret)
		clear(secret)
		if err != nil {
			logger.Error("dial broker IPC failed", "err", err)
			os.Exit(1)
		}
		defer func() { _ = client.Close() }()

		var leaseResp ipc.LeaseResponse
		if err := client.Call(ctx, ipc.MsgLeaseAcquire, ipc.LeaseRequest{SessionID: prop.SessionID}, &leaseResp); err != nil {
			logger.Error("acquire write lease failed", "err", err)
			os.Exit(1)
		}
		if prop.Epoch == 0 {
			prop.Epoch = leaseResp.Epoch
		}
		var propResp ipc.ProposalResponse
		if err := client.Call(ctx, ipc.MsgActionProposal, ipc.ProposalRequest{Proposal: prop}, &propResp); err != nil {
			logger.Error("proposal rejected", "err", err)
			os.Exit(1)
		}
		_ = json.NewEncoder(os.Stdout).Encode(propResp.Result)
		return
	}

	epochs := domain.NewEpochController()
	sm := control.NewStateMachine(epochs.Current())
	budget := control.NewSessionBudget(control.DefaultQwenLimits())
	decider := decision.NewLocalDecider()
	parser := dsl.NewStreamingCommandParser(dsl.ModeTutorOnly)
	rec := telemetry.NewRecorder(256)

	cmds, err := parser.Feed("circle 640,360,40 blue id demo_btn\n")
	if err != nil {
		logger.Error("dsl parse failed", "err", err)
		os.Exit(1)
	}
	if err := budget.AllowPaidRequest(); err != nil {
		logger.Error("session budget check failed", "err", err)
		os.Exit(1)
	}
	obs := &domain.ObservationSnapshot{
		ObservationID: "init",
		SessionID:     "runtime-smoke",
		Epoch:         epochs.Current(),
		CapturedAt:    time.Now(),
		ActiveWindow: domain.WindowIdentity{
			WindowID:             "smoke-win",
			PID:                  os.Getpid(),
			ProcessStartUnixNano: 1,
			Integrity:            domain.IntegrityMedium,
		},
	}
	answers, err := decider.Decide(context.Background(), obs, []decision.Question{
		{Name: "risk", Kind: decision.KindPredicate, Instructions: "baseline check"},
	})
	if err != nil {
		logger.Error("baseline decision failed", "err", err)
		os.Exit(1)
	}
	if ans, ok := answers["risk"]; !ok || ans.Refusal != "" || ans.Err != nil {
		logger.Error("baseline decision returned invalid answer", "ok", ok)
		os.Exit(1)
	}
	rec.Log(telemetry.TraceContext{SessionID: "runtime-smoke", Epoch: epochs.Current()}, "runtime_ready", map[string]string{
		"control": string(sm.Snapshot().Control),
	})
	fmt.Fprintf(os.Stderr, "dive-runtime ok: epoch=%d parsed_annotations=%d\n", epochs.Current(), len(cmds))
}
