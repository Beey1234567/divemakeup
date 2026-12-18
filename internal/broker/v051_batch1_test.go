package broker

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
)

func v051ValidObs(sessID string, epoch uint64) domain.ObservationSnapshot {
	return domain.ObservationSnapshot{
		ObservationID: "obs-v051",
		SessionID:     sessID,
		Epoch:         epoch,
		CapturedAt:    time.Now(),
		ActiveWindow: domain.WindowIdentity{
			WindowID:             "win-target-1",
			PID:                  4242,
			ProcessStartUnixNano: 1000,
			AppID:                "com.example.app",
			Title:                "Workspace",
			Integrity:            domain.IntegrityMedium,
			Bounds:               domain.Rect{X: 0, Y: 0, Width: 1280, Height: 800},
		},
	}
}

func v051Proposal(epoch uint64, actionID string, act domain.Action) domain.ActionProposal {
	return domain.ActionProposal{
		SessionID:     "sess-1",
		Epoch:         epoch,
		ActionID:      actionID,
		PrincipalID:   "rt-1",
		PrincipalRole: domain.RoleRuntime,
		ObservationID: "obs-v051",
		Action:        act,
	}
}

func TestV051Batch1ProposerTargetPIDRejectedAndBrokerAuthoritativeStamped(t *testing.T) {
	exec := &fakeExecutor{}
	var prompt ApprovalPrompt
	b := newTestBroker(t, exec, defaultVerifier(v051ValidObs("sess-1", 0)), func(p ApprovalPrompt) {
		prompt = p
	})
	if err := b.AcquireWriteLease("rt-1", domain.RoleRuntime); err != nil {
		t.Fatalf("AcquireWriteLease: %v", err)
	}

	// 1. Proposer MUST NOT set TargetPID directly (fail-closed syntax rejection).
	badProp := v051Proposal(b.CurrentEpoch(), "act-spoof-pid", domain.Action{
		Kind:        domain.ActionClick,
		TargetPoint: domain.Point{X: 120, Y: 140},
		TargetPID:   99999,
	})
	if _, err := b.Propose(context.Background(), badProp); !errors.Is(err, ErrUnsupportedAction) {
		t.Fatalf("expected ErrUnsupportedAction when proposer sets TargetPID, got %v", err)
	}

	// 2. Valid proposal receives broker-authoritative TargetPID=4242 before mintChallenge and reaches Executor.
	okProp := v051Proposal(b.CurrentEpoch(), "act-auth-pid", domain.Action{
		Kind:        domain.ActionClick,
		TargetPoint: domain.Point{X: 120, Y: 140},
		Summary:     "click button",
	})
	res, err := b.Propose(context.Background(), okProp)
	if err != nil || !res.ApprovalRequired {
		t.Fatalf("expected approval required, res=%+v err=%v", res, err)
	}
	subRes, err := b.SubmitApproval(context.Background(), approverPrincipal(), ApprovalSubmission{
		ChallengeID:    prompt.ChallengeID,
		ChallengeNonce: prompt.ChallengeNonce,
		Epoch:          prompt.Epoch,
		Approved:       true,
	})
	if err != nil || (subRes.Outcome != domain.OutcomeSubmitted && subRes.Outcome != domain.OutcomeVerified) {
		t.Fatalf("SubmitApproval failed: res=%+v err=%v", subRes, err)
	}
	if exec.count() != 1 || exec.lastAction().TargetPID != 4242 {
		t.Fatalf("expected executor to receive broker-stamped TargetPID=4242, got count=%d action=%+v", exec.count(), exec.lastAction())
	}
}

func TestV051Batch1PostApprovalFocusRecoveryWait(t *testing.T) {
	t.Run("recovers_within_400ms_and_dispatches", func(t *testing.T) {
		exec := &fakeExecutor{}
		var calls atomic.Int32
		verifier := func(_ context.Context, p domain.ActionProposal) (domain.ObservationSnapshot, error) {
			n := calls.Add(1)
			snap := v051ValidObs("sess-1", p.Epoch)
			// Proposal check (#1) sees target window. First 2 post-approval checks (#2,#3) simulate
			// OS still dismissing approval dialog (transient empty window / other window), then #4 restores target.
			if n == 2 {
				snap.ActiveWindow = domain.WindowIdentity{}
			} else if n == 3 {
				snap.ActiveWindow.WindowID = "win-approval-transient"
				snap.ActiveWindow.PID = 8888
			}
			return snap, nil
		}
		var prompt ApprovalPrompt
		b, err := NewSafetyBroker(Config{
			SessionID:             "sess-1",
			Executor:              exec,
			Verifier:              verifier,
			ApprovalSink:          func(p ApprovalPrompt) { prompt = p },
			Quiet:                 NewQuietPeriodGuard(QuietPeriodConfig{}),
			PostApprovalFocusWait: DefaultPostApprovalFocusWait,
		})
		if err != nil {
			t.Fatalf("NewSafetyBroker: %v", err)
		}
		b.SetTakeoverMonitorHealthy(true)
		if err := b.AcquireWriteLease("rt-1", domain.RoleRuntime); err != nil {
			t.Fatalf("AcquireWriteLease: %v", err)
		}
		prop := v051Proposal(b.CurrentEpoch(), "act-focus-recover", domain.Action{
			Kind:        domain.ActionClick,
			TargetPoint: domain.Point{X: 120, Y: 140},
		})
		if _, err := b.Propose(context.Background(), prop); err != nil {
			t.Fatalf("Propose: %v", err)
		}
		res, err := b.SubmitApproval(context.Background(), approverPrincipal(), ApprovalSubmission{
			ChallengeID:    prompt.ChallengeID,
			ChallengeNonce: prompt.ChallengeNonce,
			Epoch:          prompt.Epoch,
			Approved:       true,
		})
		if err != nil || (res.Outcome != domain.OutcomeSubmitted && res.Outcome != domain.OutcomeVerified) {
			t.Fatalf("expected post-approval focus recovery to succeed, res=%+v err=%v", res, err)
		}
		if calls.Load() < 4 {
			t.Fatalf("expected bounded polling retries before recovery, got calls=%d", calls.Load())
		}
	})

	t.Run("sensitive_app_fails_closed_immediately_without_retry", func(t *testing.T) {
		exec := &fakeExecutor{}
		var calls atomic.Int32
		verifier := func(_ context.Context, p domain.ActionProposal) (domain.ObservationSnapshot, error) {
			n := calls.Add(1)
			snap := v051ValidObs("sess-1", p.Epoch)
			if n >= 2 {
				snap.ActiveWindow.SensitiveApp = true
			}
			return snap, nil
		}
		var prompt ApprovalPrompt
		b, err := NewSafetyBroker(Config{
			SessionID:             "sess-1",
			Executor:              exec,
			Verifier:              verifier,
			ApprovalSink:          func(p ApprovalPrompt) { prompt = p },
			Quiet:                 NewQuietPeriodGuard(QuietPeriodConfig{}),
			PostApprovalFocusWait: DefaultPostApprovalFocusWait,
		})
		if err != nil {
			t.Fatalf("NewSafetyBroker: %v", err)
		}
		b.SetTakeoverMonitorHealthy(true)
		if err := b.AcquireWriteLease("rt-1", domain.RoleRuntime); err != nil {
			t.Fatalf("AcquireWriteLease: %v", err)
		}
		prop := v051Proposal(b.CurrentEpoch(), "act-sensitive-fail", domain.Action{
			Kind:        domain.ActionClick,
			TargetPoint: domain.Point{X: 120, Y: 140},
		})
		if _, err := b.Propose(context.Background(), prop); err != nil {
			t.Fatalf("Propose: %v", err)
		}
		start := time.Now()
		res, err := b.SubmitApproval(context.Background(), approverPrincipal(), ApprovalSubmission{
			ChallengeID:    prompt.ChallengeID,
			ChallengeNonce: prompt.ChallengeNonce,
			Epoch:          prompt.Epoch,
			Approved:       true,
		})
		elapsed := time.Since(start)
		if !errors.Is(err, ErrTargetVerification) || res.Outcome != domain.OutcomeRejected {
			t.Fatalf("expected immediate ErrTargetVerification on sensitive app, res=%+v err=%v", res, err)
		}
		if calls.Load() != 2 || elapsed > 150*time.Millisecond {
			t.Fatalf("expected immediate fail-closed without retry (calls=2), got calls=%d elapsed=%v", calls.Load(), elapsed)
		}
	})

	t.Run("permanent_mismatch_times_out_fail_closed", func(t *testing.T) {
		exec := &fakeExecutor{}
		var calls atomic.Int32
		verifier := func(_ context.Context, p domain.ActionProposal) (domain.ObservationSnapshot, error) {
			n := calls.Add(1)
			snap := v051ValidObs("sess-1", p.Epoch)
			if n >= 2 {
				snap.ActiveWindow.WindowID = "win-never-recovers"
				snap.ActiveWindow.PID = 7777
			}
			return snap, nil
		}
		var prompt ApprovalPrompt
		b, err := NewSafetyBroker(Config{
			SessionID:             "sess-1",
			Executor:              exec,
			Verifier:              verifier,
			ApprovalSink:          func(p ApprovalPrompt) { prompt = p },
			Quiet:                 NewQuietPeriodGuard(QuietPeriodConfig{}),
			PostApprovalFocusWait: 80 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("NewSafetyBroker: %v", err)
		}
		b.SetTakeoverMonitorHealthy(true)
		if err := b.AcquireWriteLease("rt-1", domain.RoleRuntime); err != nil {
			t.Fatalf("AcquireWriteLease: %v", err)
		}
		prop := v051Proposal(b.CurrentEpoch(), "act-focus-timeout", domain.Action{
			Kind:        domain.ActionClick,
			TargetPoint: domain.Point{X: 120, Y: 140},
		})
		if _, err := b.Propose(context.Background(), prop); err != nil {
			t.Fatalf("Propose: %v", err)
		}
		res, err := b.SubmitApproval(context.Background(), approverPrincipal(), ApprovalSubmission{
			ChallengeID:    prompt.ChallengeID,
			ChallengeNonce: prompt.ChallengeNonce,
			Epoch:          prompt.Epoch,
			Approved:       true,
		})
		if !errors.Is(err, ErrTargetVerification) || res.Outcome != domain.OutcomeRejected {
			t.Fatalf("expected fail-closed timeout ErrTargetVerification, res=%+v err=%v", res, err)
		}
	})
}

func TestV051Batch1UTF8SafeApprovalSummaryTruncation(t *testing.T) {
	// 40 Chinese characters = 120 UTF-8 bytes (> 80 bytes!). Old note[:80] sliced mid-rune and corrupted UTF-8.
	longZH := strings.Repeat("点击确认提交按钮", 15) // 120 runes, 360 bytes
	sum := canonicalApprovalSummary(domain.Action{
		Kind:        domain.ActionClick,
		TargetPoint: domain.Point{X: 10, Y: 20},
		Summary:     longZH,
	}, domain.WindowIdentity{AppID: "com.example.app"})

	if !utf8.ValidString(sum) {
		t.Fatalf("canonicalApprovalSummary produced invalid UTF-8: %q", sum)
	}
	if !strings.Contains(sum, "...") {
		t.Fatalf("expected ellipsis truncation on long multi-byte summary: %q", sum)
	}

	// Also verify invalid UTF-8 bytes are cleaned safely.
	bad := "你好\xff\xfe世界" + strings.Repeat("测试", 60)
	got := truncateUTF8Runes(bad, 80, 240)
	if !utf8.ValidString(got) {
		t.Fatalf("truncateUTF8Runes failed to produce valid UTF-8: %q", got)
	}
	// Ensure short 30-rune Chinese note (90 bytes) is NOT truncated at 80 bytes!
	short30 := strings.Repeat("中文", 15) // 30 runes = 90 bytes
	if out := truncateUTF8Runes(short30, 80, 240); out != short30 {
		t.Fatalf("expected 30-rune Chinese note not to truncate at 80 bytes, got %q", out)
	}

	_ = ipc.VerifiedPrincipal{}
}
