package tutor

import (
	"strings"
	"testing"
	"time"
)

func TestV051Batch4SessionLedgerZeroFreeTextAndPrivacyGate(t *testing.T) {
	now := time.Now()
	ledger := NewSessionLedger("sess-44", 1, 4, func() time.Time { return now })

	// Non-allowlisted free text passed into code is strictly stripped; taskID sanitizes special chars.
	ledger.Record("sess-44", 1, LedgerTurnSubmitted, "task-1", "sk-secret-password-free-text", 12, 1)
	ledger.Record("sess-44", 1, LedgerTurnCompleted, "task-1", "ok", 145, 1)
	ledger.Record("sess-44", 2, LedgerTurnInterrupted, "", "interrupted", 30, 1)
	// Mismatched session rejected fail-closed.
	if ledger.Record("sess-other", 2, LedgerTurnCompleted, "", "ok", 10, 1) {
		t.Fatal("expected mismatched session ledger write to be rejected")
	}
	// Ring eviction increments EvictedEntries cleanly without failing.
	ledger.Record("sess-44", 2, LedgerVoiceSleep, "", "idle_sleep", 0, 1)
	ledger.Record("sess-44", 2, LedgerVoiceWake, "", "wake_local", 0, 1)

	snap := ledger.Snapshot()
	if snap.EvictedEntries != 1 || snap.TurnsCompleted != 1 || snap.TurnsInterrupted != 1 {
		t.Fatalf("unexpected ledger snapshot: %+v", snap)
	}
	for _, e := range snap.Recent {
		if strings.Contains(e.Code, "secret") || strings.Contains(e.Code, "password") {
			t.Fatalf("ZERO-TEXT VIOLATION: ledger stored free text in Code: %+v", e)
		}
	}

	// BuildContextLine returns structured enum/numeric state ONLY when session & epoch valid and NOT privacy-paused.
	line := ledger.BuildContextLine("sess-44", 2, false, 1)
	if !strings.Contains(line, "turns_completed=1") || !strings.Contains(line, "pending_tasks=1") {
		t.Fatalf("unexpected context line: %q", line)
	}
	if paused := ledger.BuildContextLine("sess-44", 2, true, 1); paused != "" {
		t.Fatalf("expected empty context line while privacy paused, got %q", paused)
	}
	if stale := ledger.BuildContextLine("sess-44", 1, false, 1); stale != "" {
		t.Fatalf("expected empty context line for stale epoch 1 < active 2, got %q", stale)
	}
	ledger.Clear()
	if after := ledger.BuildContextLine("sess-44", 2, false, 0); after != "" {
		t.Fatalf("expected empty context line after Clear(), got %q", after)
	}
}

func TestV051Batch4PoliteSchedulerStateMachineBackoffAndStopModes(t *testing.T) {
	now := time.Now()
	sched := NewPoliteScheduler("sess-44", PoliteSchedulerConfig{
		MaxPendingTasks:    2,
		TypingHoldDuration: 2 * time.Second,
		BaseCooldown:       10 * time.Second,
		MaxCooldown:        60 * time.Second,
		MaxIgnoredRemarks:  2,
	}, func() time.Time { return now })

	// Enqueue 2 tasks + verify idempotent duplicate rejection + backpressure overflow drop.
	if !sched.EnqueueTaskResult(TaskOwnership{SessionID: "sess-44", TaskID: "t1", CreationEpoch: 1}, "sandbox_verify", "task_ok") {
		t.Fatal("expected t1 enqueue")
	}
	if sched.EnqueueTaskResult(TaskOwnership{SessionID: "sess-44", TaskID: "t1", CreationEpoch: 1}, "sandbox_verify", "task_ok") {
		t.Fatal("expected duplicate t1 enqueue rejected")
	}
	if !sched.EnqueueTaskResult(TaskOwnership{SessionID: "sess-44", TaskID: "t2", CreationEpoch: 1}, "local_model_ready", "task_ok") {
		t.Fatal("expected t2 enqueue")
	}
	if sched.EnqueueTaskResult(TaskOwnership{SessionID: "sess-44", TaskID: "t3", CreationEpoch: 1}, "background_check", "task_ok") {
		t.Fatal("expected t3 rejected when queue full")
	}
	if sched.Stats().OverflowDrops != 1 {
		t.Fatalf("expected OverflowDrops=1, got %+v", sched.Stats())
	}

	env := ProactiveEnvironment{
		SessionID:      "sess-44",
		ActiveEpoch:    1,
		SinceLastInput: 5 * time.Second,
	}

	// Privacy paused & typing hold block claiming fail-closed.
	pausedEnv := env
	pausedEnv.PrivacyPaused = true
	if _, ok := sched.ClaimNextDeliverable(pausedEnv); ok {
		t.Fatal("expected PrivacyPaused to block ClaimNextDeliverable")
	}
	typingEnv := env
	typingEnv.SinceLastInput = 500 * time.Millisecond
	if _, ok := sched.ClaimNextDeliverable(typingEnv); ok {
		t.Fatal("expected TypingHoldDuration to defer ClaimNextDeliverable")
	}

	// Claim t1 -> simulate barge-in interruption -> OnInterruptReply rolls t1 back to pending (never lost!).
	claimed, ok := sched.ClaimNextDeliverable(env)
	if !ok || claimed.Ownership.TaskID != "t1" {
		t.Fatalf("expected to claim t1, got %+v ok=%v", claimed, ok)
	}
	// While t1 is claimed, t2 cannot be claimed concurrently.
	if _, ok2 := sched.ClaimNextDeliverable(env); ok2 {
		t.Fatal("expected single in-flight claimed delivery")
	}
	sched.OnInterruptReply()
	if st := sched.Stats(); st.PendingCount != 2 || st.ClaimedCount != 0 {
		t.Fatalf("expected OnInterruptReply to restore claimed->pending, got %+v", st)
	}

	// Re-claim t1 and MarkDelivered -> removed permanently & duplicate re-enqueue rejected.
	claimed, ok = sched.ClaimNextDeliverable(env)
	if !ok || claimed.Ownership.TaskID != "t1" || claimed.Attempts != 2 {
		t.Fatalf("expected second claim attempt for t1, got %+v ok=%v", claimed, ok)
	}
	if !sched.MarkDelivered(claimed.Ownership.TaskID, claimed.Ownership.Generation) {
		t.Fatal("expected MarkDelivered to succeed")
	}
	if sched.EnqueueTaskResult(TaskOwnership{SessionID: "sess-44", TaskID: "t1", CreationEpoch: 2}, "sandbox_verify", "task_ok") {
		t.Fatal("expected already-delivered t1 to remain idempotently rejected")
	}

	// Exponential backoff + MaxIgnoredRemarks mute lock.
	sched.OnRemarkIgnored() // ignored=1 -> cooldown 20s
	now = now.Add(15 * time.Second)
	if _, ok := sched.ClaimNextDeliverable(env); ok {
		t.Fatal("expected exponential backoff (20s) to block claim at 15s")
	}
	sched.OnRemarkIgnored() // ignored=2 -> mute locked!
	now = now.Add(5 * time.Minute)
	if _, ok := sched.ClaimNextDeliverable(env); ok || !sched.Stats().MuteLocked {
		t.Fatalf("expected MuteLocked after MaxIgnoredRemarks, stats=%+v", sched.Stats())
	}
	// User re-engages -> unlocks mute and delivers t2 cleanly.
	sched.OnUserEngaged()
	if c2, ok := sched.ClaimNextDeliverable(env); !ok || c2.Ownership.TaskID != "t2" {
		t.Fatalf("expected t2 deliverable after OnUserEngaged, got %+v ok=%v", c2, ok)
	}

	// OnSessionEnded wipes everything and invalidates old generation.
	sched.OnSessionEnded()
	if st := sched.Stats(); st.PendingCount != 0 || st.ClaimedCount != 0 {
		t.Fatalf("expected empty queue after OnSessionEnded, got %+v", st)
	}
}
