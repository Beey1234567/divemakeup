package broker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
)

func TestV051Batch3ActionFocusWindowDedicatedVerification(t *testing.T) {
	bgTarget := domain.WindowIdentity{
		WindowID:             "hwnd:0x1042",
		PID:                  4242,
		ProcessStartUnixNano: 17000004242,
		AppID:                "notepad.exe",
		Title:                "Notes - Notepad",
		Integrity:            domain.IntegrityMedium,
	}
	fgOther := domain.WindowIdentity{
		WindowID:             "hwnd:0x9999",
		PID:                  9999,
		ProcessStartUnixNano: 17000009999,
		AppID:                "explorer.exe",
		Title:                "Desktop",
		Integrity:            domain.IntegrityMedium,
	}

	currentActive := fgOther
	currentFocusTarget := &bgTarget

	verifier := func(_ context.Context, p domain.ActionProposal) (domain.ObservationSnapshot, error) {
		var ftCopy *domain.WindowIdentity
		if currentFocusTarget != nil {
			cp := *currentFocusTarget
			ftCopy = &cp
		}
		return domain.ObservationSnapshot{
			ObservationID:     "obs-v051",
			SessionID:         p.SessionID,
			Epoch:             p.Epoch,
			DisplayRevision:   1,
			TargetRevision:    1,
			CapturedAt:        time.Now(),
			ActiveWindow:      currentActive,
			FocusTargetWindow: ftCopy,
		}, nil
	}

	exec := &fakeExecutor{}
	var prompt ApprovalPrompt
	b := newTestBroker(t, exec, verifier, func(p ApprovalPrompt) {
		prompt = p
	})
	if err := b.AcquireWriteLease("rt-1", domain.RoleRuntime); err != nil {
		t.Fatalf("AcquireWriteLease: %v", err)
	}

	// 1. Background target window succeeds when FocusTargetWindow matches requested TargetWindowID,
	// even though ActiveWindow is a different non-sensitive foreground window.
	prop := v051Proposal(b.CurrentEpoch(), "act-focus-ok", domain.Action{
		Kind:           domain.ActionFocusWindow,
		TargetWindowID: "hwnd:0x1042",
		Summary:        "focus notepad",
	})
	prop.DisplayRevision = 1
	prop.TargetRevision = 1
	res, err := b.Propose(context.Background(), prop)
	if err != nil || !res.ApprovalRequired {
		t.Fatalf("expected ActionFocusWindow to mint approval challenge, got res=%+v err=%v", res, err)
	}
	subRes, err := b.SubmitApproval(context.Background(), approverPrincipal(), ApprovalSubmission{
		ChallengeID:    prompt.ChallengeID,
		ChallengeNonce: prompt.ChallengeNonce,
		Epoch:          prompt.Epoch,
		Approved:       true,
	})
	if err != nil || (subRes.Outcome != domain.OutcomeSubmitted && subRes.Outcome != domain.OutcomeVerified) {
		t.Fatalf("expected approved ActionFocusWindow to execute, got res=%+v err=%v", subRes, err)
	}
	if exec.count() != 1 || exec.lastAction().TargetPID != 4242 || exec.lastAction().TargetWindowID != "hwnd:0x1042" {
		t.Fatalf("expected executor TargetPID=4242 & WindowID=hwnd:0x1042, got count=%d action=%+v", exec.count(), exec.lastAction())
	}

	// 2. Empty TargetWindowID rejected syntactically.
	if _, err := b.Propose(context.Background(), v051Proposal(b.CurrentEpoch(), "act-focus-empty", domain.Action{
		Kind: domain.ActionFocusWindow,
	})); !errors.Is(err, ErrUnsupportedAction) {
		t.Fatalf("expected ErrUnsupportedAction for empty TargetWindowID, got %v", err)
	}

	// 3. Elevated UIPI focus target rejected fail-closed.
	elev := bgTarget
	elev.Integrity = domain.IntegrityHigh
	currentFocusTarget = &elev
	if _, err := b.Propose(context.Background(), v051Proposal(b.CurrentEpoch(), "act-focus-uipi", domain.Action{
		Kind:           domain.ActionFocusWindow,
		TargetWindowID: "hwnd:0x1042",
	})); !errors.Is(err, ErrTargetVerification) {
		t.Fatalf("expected ErrTargetVerification for elevated UIPI focus target, got %v", err)
	}

	// 4. Sensitive active foreground window blocks focus stealing fail-closed.
	currentFocusTarget = &bgTarget
	currentActive = fgOther
	currentActive.SensitiveApp = true
	if _, err := b.Propose(context.Background(), v051Proposal(b.CurrentEpoch(), "act-focus-sens-active", domain.Action{
		Kind:           domain.ActionFocusWindow,
		TargetWindowID: "hwnd:0x1042",
	})); !errors.Is(err, ErrTargetVerification) {
		t.Fatalf("expected ErrTargetVerification when active window is sensitive, got %v", err)
	}

	// 5. Sensitive target window rejected fail-closed.
	currentActive = fgOther
	sensTarget := bgTarget
	sensTarget.SensitiveApp = true
	currentFocusTarget = &sensTarget
	if _, err := b.Propose(context.Background(), v051Proposal(b.CurrentEpoch(), "act-focus-sens-target", domain.Action{
		Kind:           domain.ActionFocusWindow,
		TargetWindowID: "hwnd:0x1042",
	})); !errors.Is(err, ErrTargetVerification) {
		t.Fatalf("expected ErrTargetVerification for sensitive focus target, got %v", err)
	}
}
