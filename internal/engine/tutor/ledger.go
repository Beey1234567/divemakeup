package tutor

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// LedgerEventKind enumerates strictly typed session lifecycle & task events recorded by SessionLedger.
// ZERO free text, steering text, screen/AX text, or task output is ever stored (Codex v3 P0-3).
type LedgerEventKind string

const (
	LedgerTurnSubmitted    LedgerEventKind = "turn_submitted"
	LedgerTurnCompleted    LedgerEventKind = "turn_completed"
	LedgerTurnInterrupted  LedgerEventKind = "turn_interrupted"
	LedgerVoiceSleep       LedgerEventKind = "voice_sleep"
	LedgerVoiceWake        LedgerEventKind = "voice_wake"
	LedgerTaskEnqueued     LedgerEventKind = "task_enqueued"
	LedgerTaskClaimed      LedgerEventKind = "task_claimed"
	LedgerTaskDelivered    LedgerEventKind = "task_delivered"
	LedgerTaskFailed       LedgerEventKind = "task_failed"
	LedgerPrivacyPaused    LedgerEventKind = "privacy_paused"
	LedgerProactiveSpoken  LedgerEventKind = "proactive_spoken"
	LedgerProactiveIgnored LedgerEventKind = "proactive_ignored"
)

var allowedLedgerCodes = map[string]struct{}{
	"":                 {},
	"ok":               {},
	"interrupted":      {},
	"timeout":          {},
	"idle_sleep":       {},
	"wake_local":       {},
	"wake_reconnect":   {},
	"privacy_pause":    {},
	"budget_limit":     {},
	"task_ok":          {},
	"task_failed":      {},
	"task_cancelled":   {},
	"delivery_retry":   {},
	"overflow_dropped": {},
	"mute_locked":      {},
}

// LedgerEntry is a strictly typed, zero-free-text session telemetry entry.
type LedgerEntry struct {
	Seq        uint64          `json:"seq"`
	AtOffsetMS int64           `json:"at_offset_ms"`
	SessionID  string          `json:"session_id"`
	Epoch      uint64          `json:"epoch"`
	Kind       LedgerEventKind `json:"kind"`
	TaskID     string          `json:"task_id,omitempty"`
	Code       string          `json:"code,omitempty"`
	DurationMS int64           `json:"duration_ms,omitempty"`
	Count      int             `json:"count,omitempty"`
}

// LedgerSnapshot is an immutable numeric/enum summary returned outside the ledger lock.
type LedgerSnapshot struct {
	SessionID        string        `json:"session_id"`
	ActiveEpoch      uint64        `json:"active_epoch"`
	TurnsSubmitted   uint64        `json:"turns_submitted"`
	TurnsCompleted   uint64        `json:"turns_completed"`
	TurnsInterrupted uint64        `json:"turns_interrupted"`
	VoiceSleeps      uint64        `json:"voice_sleeps"`
	VoiceWakes       uint64        `json:"voice_wakes"`
	TasksDelivered   uint64        `json:"tasks_delivered"`
	EvictedEntries   uint64        `json:"evicted_entries"`
	Recent           []LedgerEntry `json:"recent,omitempty"`
}

const defaultLedgerCapacity = 256

// SessionLedger tracks bounded session state using ONLY typed enums, sanitized task IDs, numeric
// counters, and monotonic durations (v0.5.1 Batch 4.4, Codex v3 P0-3).
//
// Lock order invariant (Codex P1-10): SessionLedger NEVER invokes external callbacks while holding
// its mutex; callers take Snapshot() or BuildContextLine() and act outside the lock.
type SessionLedger struct {
	mu               sync.Mutex
	nowFn            func() time.Time
	sessionID        string
	startedAt        time.Time
	activeEpoch      uint64
	cap              int
	ring             []LedgerEntry
	head             int
	count            int
	nextSeq          uint64
	evicted          uint64
	turnsSubmitted   uint64
	turnsCompleted   uint64
	turnsInterrupted uint64
	voiceSleeps      uint64
	voiceWakes       uint64
	tasksDelivered   uint64
}

// NewSessionLedger creates a zero-free-text ledger bound strictly to sessionID & initialEpoch.
func NewSessionLedger(sessionID string, initialEpoch uint64, capacity int, nowFn func() time.Time) *SessionLedger {
	if capacity <= 0 {
		capacity = defaultLedgerCapacity
	}
	if capacity > 1024 {
		capacity = 1024
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &SessionLedger{
		nowFn:       nowFn,
		sessionID:   sanitizeIDToken(sessionID, 64),
		startedAt:   nowFn(),
		activeEpoch: initialEpoch,
		cap:         capacity,
		ring:        make([]LedgerEntry, capacity),
	}
}

// Record appends a strictly typed event entry to the bounded ring, validating session binding
// and allowlisted reason code (rejecting any non-allowlisted free text).
func (l *SessionLedger) Record(sessionID string, epoch uint64, kind LedgerEventKind, taskID, code string, durationMS int64, count int) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sessionID == "" || sessionID != l.sessionID || epoch == 0 {
		return false
	}
	if epoch > l.activeEpoch {
		l.activeEpoch = epoch
	}
	normCode := strings.ToLower(strings.TrimSpace(code))
	if _, ok := allowedLedgerCodes[normCode]; !ok {
		normCode = ""
	}
	if durationMS < 0 {
		durationMS = 0
	}
	l.nextSeq++
	entry := LedgerEntry{
		Seq:        l.nextSeq,
		AtOffsetMS: l.nowFn().Sub(l.startedAt).Milliseconds(),
		SessionID:  l.sessionID,
		Epoch:      epoch,
		Kind:       kind,
		TaskID:     sanitizeIDToken(taskID, 48),
		Code:       normCode,
		DurationMS: durationMS,
		Count:      count,
	}
	switch kind {
	case LedgerTurnSubmitted:
		l.turnsSubmitted++
	case LedgerTurnCompleted:
		l.turnsCompleted++
	case LedgerTurnInterrupted:
		l.turnsInterrupted++
	case LedgerVoiceSleep:
		l.voiceSleeps++
	case LedgerVoiceWake:
		l.voiceWakes++
	case LedgerTaskDelivered:
		l.tasksDelivered++
	}
	if l.count < l.cap {
		idx := (l.head + l.count) % l.cap
		l.ring[idx] = entry
		l.count++
	} else {
		l.ring[l.head] = entry
		l.head = (l.head + 1) % l.cap
		l.evicted++
	}
	return true
}

// BuildContextLine emits a strictly structured numeric/enum state line for session continuity,
// returning "" if sessionID mismatches, epoch is stale, or privacyPaused is true (Codex P0-3).
func (l *SessionLedger) BuildContextLine(sessionID string, epoch uint64, privacyPaused bool, pendingTasks int) string {
	if l == nil || privacyPaused {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sessionID == "" || sessionID != l.sessionID || epoch < l.activeEpoch {
		return ""
	}
	if pendingTasks < 0 {
		pendingTasks = 0
	}
	return fmt.Sprintf(
		"[session_state epoch=%d turns_completed=%d turns_interrupted=%d tasks_delivered=%d pending_tasks=%d]",
		epoch, l.turnsCompleted, l.turnsInterrupted, l.tasksDelivered, pendingTasks,
	)
}

// Snapshot returns a defensive copy of counters and recent typed entries.
func (l *SessionLedger) Snapshot() LedgerSnapshot {
	if l == nil {
		return LedgerSnapshot{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	recent := make([]LedgerEntry, l.count)
	for i := 0; i < l.count; i++ {
		recent[i] = l.ring[(l.head+i)%l.cap]
	}
	return LedgerSnapshot{
		SessionID:        l.sessionID,
		ActiveEpoch:      l.activeEpoch,
		TurnsSubmitted:   l.turnsSubmitted,
		TurnsCompleted:   l.turnsCompleted,
		TurnsInterrupted: l.turnsInterrupted,
		VoiceSleeps:      l.voiceSleeps,
		VoiceWakes:       l.voiceWakes,
		TasksDelivered:   l.tasksDelivered,
		EvictedEntries:   l.evicted,
		Recent:           recent,
	}
}

// Clear wipes all entries and session binding so zero state ever crosses sessions.
func (l *SessionLedger) Clear() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.ring {
		l.ring[i] = LedgerEntry{}
	}
	l.sessionID = ""
	l.activeEpoch = 0
	l.head = 0
	l.count = 0
	l.evicted = 0
	l.turnsSubmitted = 0
	l.turnsCompleted = 0
	l.turnsInterrupted = 0
	l.voiceSleeps = 0
	l.voiceWakes = 0
	l.tasksDelivered = 0
}

func sanitizeIDToken(raw string, maxLen int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == ':' {
			b.WriteRune(r)
			if b.Len() >= maxLen {
				break
			}
		}
	}
	return b.String()
}
