package tutor

import (
	"strings"
	"sync"
	"time"
)

// TaskOwnership binds a background completion report authoritatively to its owning session,
// task ID, creation epoch, and scheduler generation (Codex v3 P1-10).
type TaskOwnership struct {
	SessionID     string
	TaskID        string
	CreationEpoch uint64
	Generation    uint64
}

// TaskReportState models the idempotent pending -> claimed -> delivered delivery state machine
// (Codex v3 P1-9). Failed or interrupted deliveries safely roll back claimed -> pending.
type TaskReportState uint8

const (
	TaskPending TaskReportState = iota
	TaskClaimed
	TaskDelivered
	TaskCancelled
)

func (s TaskReportState) String() string {
	switch s {
	case TaskPending:
		return "pending"
	case TaskClaimed:
		return "claimed"
	case TaskDelivered:
		return "delivered"
	case TaskCancelled:
		return "cancelled"
	default:
		return "unknown"
	}
}

// PendingTaskReport stores strictly typed, zero-free-text completion metadata awaiting polite delivery.
type PendingTaskReport struct {
	Ownership  TaskOwnership
	Kind       string // Allowlisted enum (e.g. "sandbox_check", "local_model_ready", "step_completed")
	StatusCode string // Allowlisted enum (e.g. "task_ok", "task_failed")
	State      TaskReportState
	CreatedAt  time.Time
	ClaimedAt  time.Time
	Attempts   int
}

// ProactiveEnvironment supplies live conversational politeness signals checked under PoliteScheduler's lock.
type ProactiveEnvironment struct {
	SessionID         string
	ActiveEpoch       uint64
	UserSpeaking      bool
	AssistantSpeaking bool
	ActiveTurn        bool
	PrivacyPaused     bool
	VoiceSleeping     bool
	SinceLastInput    time.Duration
}

// PoliteSchedulerConfig tunes typing hold, anti-nagging exponential backoff, and queue capacity.
type PoliteSchedulerConfig struct {
	MaxPendingTasks    int           // Independent queue cap (default 64; separate from evictable Ledger ring).
	TypingHoldDuration time.Duration // Defer proactive speech while user typed/interacted recently (default 2.5s).
	BaseCooldown       time.Duration // Initial proactive cooldown (default 15s).
	MaxCooldown        time.Duration // Exponential backoff ceiling (default 5m).
	MaxIgnoredRemarks  int           // Consecutive ignored proactive remarks before mute lock (default 3).
}

// DefaultPoliteSchedulerConfig returns respectful, non-nagging proactive delivery defaults.
func DefaultPoliteSchedulerConfig() PoliteSchedulerConfig {
	return PoliteSchedulerConfig{
		MaxPendingTasks:    64,
		TypingHoldDuration: 2500 * time.Millisecond,
		BaseCooldown:       15 * time.Second,
		MaxCooldown:        5 * time.Minute,
		MaxIgnoredRemarks:  3,
	}
}

// SchedulerStats exposes non-PII queue, backpressure, and backoff counters.
type SchedulerStats struct {
	PendingCount   int
	ClaimedCount   int
	DeliveredCount uint64
	OverflowDrops  uint64
	IgnoredRemarks int
	MuteLocked     bool
	Generation     uint64
}

var allowedTaskKinds = map[string]struct{}{
	"background_check":  {},
	"sandbox_verify":    {},
	"local_model_ready": {},
	"step_completed":    {},
	"download_finished": {},
}

// PoliteScheduler manages an independent durable-in-session pending task report queue and
// anti-nagging proactive speech policy (v0.5.1 Batch 4.4, Codex v3 P1-9 & P1-10).
//
// Strict Lock Order Invariant (Codex P1-10):
//   - Every method acquires ONLY s.mu, copies value snapshots, and releases s.mu immediately.
//   - PoliteScheduler NEVER calls TutorEngine, UI, or Watchers while holding s.mu.
//   - Callers claim via ClaimNextDeliverable, submit through TutorEngine (with full admission,
//     budget, and privacy checks) OUTSIDE the lock, and then call MarkDelivered or ReleaseClaim.
type PoliteScheduler struct {
	mu             sync.Mutex
	cfg            PoliteSchedulerConfig
	nowFn          func() time.Time
	sessionID      string
	generation     uint64
	queue          []PendingTaskReport
	deliveredIDs   map[string]struct{}
	deliveredCount uint64
	overflowDrops  uint64
	lastSpokenAt   time.Time
	ignoredRemarks int
	muteLocked     bool
}

// NewPoliteScheduler creates a scheduler bound to sessionID.
func NewPoliteScheduler(sessionID string, cfg PoliteSchedulerConfig, nowFn func() time.Time) *PoliteScheduler {
	def := DefaultPoliteSchedulerConfig()
	if cfg.MaxPendingTasks <= 0 {
		cfg.MaxPendingTasks = def.MaxPendingTasks
	}
	if cfg.TypingHoldDuration <= 0 {
		cfg.TypingHoldDuration = def.TypingHoldDuration
	}
	if cfg.BaseCooldown <= 0 {
		cfg.BaseCooldown = def.BaseCooldown
	}
	if cfg.MaxCooldown < cfg.BaseCooldown {
		cfg.MaxCooldown = def.MaxCooldown
	}
	if cfg.MaxIgnoredRemarks <= 0 {
		cfg.MaxIgnoredRemarks = def.MaxIgnoredRemarks
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &PoliteScheduler{
		cfg:          cfg,
		nowFn:        nowFn,
		sessionID:    sanitizeIDToken(sessionID, 64),
		generation:   1,
		deliveredIDs: make(map[string]struct{}),
	}
}

// EnqueueTaskResult idempotently registers a completed background task report for polite delivery.
// Rejects mismatched sessions, empty task IDs, or already-delivered/queued duplicate task IDs.
func (s *PoliteScheduler) EnqueueTaskResult(own TaskOwnership, kind, statusCode string) bool {
	if s == nil {
		return false
	}
	taskID := sanitizeIDToken(own.TaskID, 48)
	if taskID == "" || own.CreationEpoch == 0 {
		return false
	}
	normKind := strings.ToLower(strings.TrimSpace(kind))
	if _, ok := allowedTaskKinds[normKind]; !ok {
		normKind = "background_check"
	}
	normStatus := strings.ToLower(strings.TrimSpace(statusCode))
	if _, ok := allowedLedgerCodes[normStatus]; !ok || normStatus == "" {
		normStatus = "task_ok"
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessionID == "" || own.SessionID != s.sessionID {
		return false
	}
	if _, done := s.deliveredIDs[taskID]; done {
		return false
	}
	for _, item := range s.queue {
		if item.Ownership.TaskID == taskID {
			return false
		}
	}
	if len(s.queue) >= s.cfg.MaxPendingTasks {
		s.overflowDrops++
		return false
	}
	s.queue = append(s.queue, PendingTaskReport{
		Ownership: TaskOwnership{
			SessionID:     s.sessionID,
			TaskID:        taskID,
			CreationEpoch: own.CreationEpoch,
			Generation:    s.generation,
		},
		Kind:       normKind,
		StatusCode: normStatus,
		State:      TaskPending,
		CreatedAt:  s.nowFn(),
	})
	return true
}

// ClaimNextDeliverable transitions at most ONE eligible TaskPending item -> TaskClaimed and
// returns a value copy when all politeness, typing-hold, privacy, backoff, and mute guards pass.
// Caller MUST submit delivery OUTSIDE the lock and settle via MarkDelivered or ReleaseClaim.
func (s *PoliteScheduler) ClaimNextDeliverable(env ProactiveEnvironment) (PendingTaskReport, bool) {
	if s == nil {
		return PendingTaskReport{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.sessionID == "" || env.SessionID != s.sessionID || env.ActiveEpoch == 0 {
		return PendingTaskReport{}, false
	}
	// Fail-closed silence/privacy/politeness gates.
	if env.PrivacyPaused || env.VoiceSleeping || env.UserSpeaking || env.AssistantSpeaking || env.ActiveTurn {
		return PendingTaskReport{}, false
	}
	if env.SinceLastInput < s.cfg.TypingHoldDuration {
		return PendingTaskReport{}, false
	}
	if s.muteLocked {
		return PendingTaskReport{}, false
	}
	now := s.nowFn()
	if !s.lastSpokenAt.IsZero() && now.Sub(s.lastSpokenAt) < s.currentCooldownLocked() {
		return PendingTaskReport{}, false
	}
	// At most one claimed delivery in flight at a time.
	for _, item := range s.queue {
		if item.State == TaskClaimed {
			return PendingTaskReport{}, false
		}
	}
	for i := range s.queue {
		if s.queue[i].State == TaskPending {
			s.queue[i].State = TaskClaimed
			s.queue[i].ClaimedAt = now
			s.queue[i].Attempts++
			return s.queue[i], true
		}
	}
	return PendingTaskReport{}, false
}

// MarkDelivered transitions TaskClaimed -> TaskDelivered after TutorEngine has accepted and
// completed the spoken/text report, removing it from the pending queue idempotently.
func (s *PoliteScheduler) MarkDelivered(taskID string, generation uint64) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != s.generation {
		return false
	}
	for i := range s.queue {
		if s.queue[i].Ownership.TaskID == taskID && s.queue[i].State == TaskClaimed {
			s.queue = append(s.queue[:i], s.queue[i+1:]...)
			s.deliveredIDs[taskID] = struct{}{}
			s.deliveredCount++
			s.lastSpokenAt = s.nowFn()
			return true
		}
	}
	return false
}

// ReleaseClaim rolls a failed, cancelled, or barge-in-interrupted delivery safely back from
// TaskClaimed -> TaskPending so the report is NEVER silently lost (Codex P1-9).
func (s *PoliteScheduler) ReleaseClaim(taskID string, generation uint64) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != s.generation {
		return false
	}
	for i := range s.queue {
		if s.queue[i].Ownership.TaskID == taskID && s.queue[i].State == TaskClaimed {
			s.queue[i].State = TaskPending
			s.queue[i].ClaimedAt = time.Time{}
			return true
		}
	}
	return false
}

// OnInterruptReply preserves same-session pending background tasks across a user barge-in while
// safely releasing any in-flight TaskClaimed item back to TaskPending (Codex P1-10).
func (s *PoliteScheduler) OnInterruptReply() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.queue {
		if s.queue[i].State == TaskClaimed {
			s.queue[i].State = TaskPending
			s.queue[i].ClaimedAt = time.Time{}
		}
	}
}

// OnSessionEnded revokes and clears ALL pending/claimed tasks on StopSession / SafetyStop so
// zero stale task reports can ever leak across sessions (Codex P1-10).
func (s *PoliteScheduler) OnSessionEnded() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	s.queue = nil
	s.sessionID = ""
	s.deliveredIDs = make(map[string]struct{})
	s.ignoredRemarks = 0
	s.muteLocked = false
}

// OnRemarkIgnored increments the ignored proactive counter, applying exponential backoff and
// engaging the mute lock once MaxIgnoredRemarks consecutive proactive remarks go unanswered.
func (s *PoliteScheduler) OnRemarkIgnored() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ignoredRemarks++
	s.lastSpokenAt = s.nowFn()
	if s.ignoredRemarks >= s.cfg.MaxIgnoredRemarks {
		s.muteLocked = true
	}
}

// OnUserEngaged clears exponential backoff and unlocks proactive speech when the user initiates
// a new turn or responds.
func (s *PoliteScheduler) OnUserEngaged() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ignoredRemarks = 0
	s.muteLocked = false
}

// Stats returns a point-in-time snapshot of queue depth, backpressure drops, and mute state.
func (s *PoliteScheduler) Stats() SchedulerStats {
	if s == nil {
		return SchedulerStats{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var pend, claimed int
	for _, item := range s.queue {
		switch item.State {
		case TaskPending:
			pend++
		case TaskClaimed:
			claimed++
		}
	}
	return SchedulerStats{
		PendingCount:   pend,
		ClaimedCount:   claimed,
		DeliveredCount: s.deliveredCount,
		OverflowDrops:  s.overflowDrops,
		IgnoredRemarks: s.ignoredRemarks,
		MuteLocked:     s.muteLocked,
		Generation:     s.generation,
	}
}

func (s *PoliteScheduler) currentCooldownLocked() time.Duration {
	cd := s.cfg.BaseCooldown
	for i := 0; i < s.ignoredRemarks; i++ {
		cd *= 2
		if cd >= s.cfg.MaxCooldown {
			return s.cfg.MaxCooldown
		}
	}
	return cd
}
