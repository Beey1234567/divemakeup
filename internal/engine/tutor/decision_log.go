package tutor

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

// Mutually exclusive format discriminators enforced fail-closed during replay (Codex v3 P1-11).
const (
	FormatOnlineRedactedLog    = "online_redacted_policy_log_v1"
	FormatSyntheticEvalFixture = "synthetic_turn_eval_fixture_v1"
	DecisionLogSchemaVersion   = 1
)

// RedactedDecisionRecord captures ONLY strictly typed enums and numeric features for opt-in
// online policy telemetry — ZERO raw user text, ZERO screenshots, ZERO secrets (Codex P1-11).
type RedactedDecisionRecord struct {
	Format                  string                            `json:"format"`
	SchemaVersion           int                               `json:"schema_version"`
	ExtractorVersion        string                            `json:"extractor_version"`
	PolicyVersion           string                            `json:"policy_version"`
	TimestampUTC            string                            `json:"timestamp_utc"`
	Moment                  DialogueMoment                    `json:"moment"`
	TranscriptCap           realtime.UserTranscriptCapability `json:"transcript_cap"`
	TurnStyle               config.TurnStyle                  `json:"turn_style"`
	SilenceDurationMS       int                               `json:"silence_duration_ms"`
	SpeechDurationMS        int                               `json:"speech_duration_ms"`
	HasExplicitBargeInAudio bool                              `json:"has_explicit_barge_in_audio"`
	HoldCount               int                               `json:"hold_count"`
	RecordedAction          TurnDecisionAction                `json:"recorded_action"`
	RecordedReasonCode      string                            `json:"recorded_reason_code"`
}

// SyntheticTurnEvalCase is a repo-authored synthetic evaluation fixture carrying artificial
// bilingual test utterances and ground-truth labels for end-to-end heuristic replay (Codex P1-11).
type SyntheticTurnEvalCase struct {
	Format                  string                            `json:"format"`
	SchemaVersion           int                               `json:"schema_version"`
	CaseID                  string                            `json:"case_id"`
	Moment                  DialogueMoment                    `json:"moment"`
	TranscriptCap           realtime.UserTranscriptCapability `json:"transcript_cap"`
	TurnStyle               config.TurnStyle                  `json:"turn_style,omitempty"`
	InputText               string                            `json:"input_text"`
	SilenceDurationMS       int                               `json:"silence_duration_ms"`
	SpeechDurationMS        int                               `json:"speech_duration_ms"`
	HasExplicitBargeInAudio bool                              `json:"has_explicit_barge_in_audio,omitempty"`
	HoldCount               int                               `json:"hold_count,omitempty"`
	ExpectedAction          TurnDecisionAction                `json:"expected_action"`
}

// DecisionLogger is an opt-in (default OFF), bounded in-memory ring of zero-text RedactedDecisionRecord
// entries with atomic, symlink-rejecting 0600 JSONL export (v0.5.1 Batch 4.5, Codex P1-11 & P1-12).
type DecisionLogger struct {
	mu      sync.Mutex
	enabled bool
	cap     int
	records []RedactedDecisionRecord
	nowFn   func() time.Time
}

// NewDecisionLogger creates a DecisionLogger disabled by default (explicit opt-in required).
func NewDecisionLogger(capacity int, nowFn func() time.Time) *DecisionLogger {
	if capacity <= 0 {
		capacity = 512
	}
	if capacity > 4096 {
		capacity = 4096
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &DecisionLogger{
		enabled: false,
		cap:     capacity,
		nowFn:   nowFn,
	}
}

// SetEnabled toggles opt-in redacted decision logging; disabling clears retained records.
func (l *DecisionLogger) SetEnabled(enabled bool) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.enabled = enabled
	if !enabled {
		l.records = nil
	}
	l.mu.Unlock()
}

// Enabled reports whether opt-in logging is currently active.
func (l *DecisionLogger) Enabled() bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.enabled
}

// Record appends one zero-text RedactedDecisionRecord when enabled.
func (l *DecisionLogger) Record(tc TurnContext, dec TurnDecision) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.enabled {
		return
	}
	rec := RedactedDecisionRecord{
		Format:                  FormatOnlineRedactedLog,
		SchemaVersion:           DecisionLogSchemaVersion,
		ExtractorVersion:        HeuristicExtractorVersion,
		PolicyVersion:           HeuristicPolicyVersion,
		TimestampUTC:            l.nowFn().UTC().Format(time.RFC3339),
		Moment:                  tc.Moment,
		TranscriptCap:           tc.TranscriptCap,
		TurnStyle:               tc.TurnStyle,
		SilenceDurationMS:       tc.SilenceDurationMS,
		SpeechDurationMS:        tc.SpeechDurationMS,
		HasExplicitBargeInAudio: tc.HasExplicitBargeInAudio,
		HoldCount:               tc.HoldCount,
		RecordedAction:          dec.Action,
		RecordedReasonCode:      sanitizeIDToken(dec.ReasonCode, 64),
	}
	if len(l.records) >= l.cap {
		copy(l.records, l.records[1:])
		l.records[len(l.records)-1] = rec
		return
	}
	l.records = append(l.records, rec)
}

// ExportJSONL writes all recorded redacted entries atomically with 0600 permissions (best-effort POSIX;
// Windows inherits user-profile ACLs), rejecting symlink targets fail-closed (Codex P1-12).
func (l *DecisionLogger) ExportJSONL(targetPath string) error {
	if l == nil {
		return errors.New("decision_log: nil logger")
	}
	l.mu.Lock()
	cp := append([]RedactedDecisionRecord(nil), l.records...)
	l.mu.Unlock()

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, r := range cp {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return atomicWriteNoSymlink0600(targetPath, buf.Bytes())
}

func atomicWriteNoSymlink0600(targetPath string, data []byte) error {
	cleanPath := filepath.Clean(strings.TrimSpace(targetPath))
	if cleanPath == "" || cleanPath == "." {
		return errors.New("decision_log: empty export path")
	}
	if info, err := os.Lstat(cleanPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("decision_log: refusing to overwrite symlink target")
		}
		if info.IsDir() {
			return errors.New("decision_log: export target is a directory")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(cleanPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".dive-turns-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, cleanPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}
