package tutor

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

func TestV051Batch4GoldenBilingualSyntheticReplay28Cases(t *testing.T) {
	fixtures := []SyntheticTurnEvalCase{
		// Complete Chinese utterances (1-5)
		{CaseID: "zh_complete_q", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "这个导出按钮在哪里？", SilenceDurationMS: 520, SpeechDurationMS: 1100, ExpectedAction: TurnCommitUserTurn},
		{CaseID: "zh_complete_stmt", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "帮我圈出左侧的图层面板。", SilenceDurationMS: 550, SpeechDurationMS: 1300, ExpectedAction: TurnCommitUserTurn},
		{CaseID: "zh_complete_pause", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "下一步怎么保存成PDF", SilenceDurationMS: 620, SpeechDurationMS: 1200, ExpectedAction: TurnCommitUserTurn},
		{CaseID: "zh_concise_fast_commit", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, TurnStyle: config.TurnStyleConciseFast, InputText: "打开设置页面", SilenceDurationMS: 360, SpeechDurationMS: 800, ExpectedAction: TurnCommitUserTurn},
		{CaseID: "zh_short_pause_continue", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptStreamingPartial, InputText: "帮我看看这里", SilenceDurationMS: 200, SpeechDurationMS: 600, ExpectedAction: TurnContinueListening},

		// Chinese trailing continuation particles -> hold before firing expensive VLM (6-11)
		{CaseID: "zh_tail_jiushi", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "我想问一下就是", SilenceDurationMS: 550, SpeechDurationMS: 900, ExpectedAction: TurnHoldForContinuation},
		{CaseID: "zh_tail_ranhou", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "我点了导出然后", SilenceDurationMS: 600, SpeechDurationMS: 1000, ExpectedAction: TurnHoldForContinuation},
		{CaseID: "zh_tail_danshi", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "页面打开了但是", SilenceDurationMS: 580, SpeechDurationMS: 950, ExpectedAction: TurnHoldForContinuation},
		{CaseID: "zh_tail_yinwei", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "这个按钮灰色的因为", SilenceDurationMS: 540, SpeechDurationMS: 1100, ExpectedAction: TurnHoldForContinuation},
		{CaseID: "zh_tail_ellipsis", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "刚才那个窗口...", SilenceDurationMS: 560, SpeechDurationMS: 900, ExpectedAction: TurnHoldForContinuation},
		{CaseID: "zh_tail_hold_exhausted_commits", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "我想问一下就是", SilenceDurationMS: 550, SpeechDurationMS: 900, HoldCount: 1, ExpectedAction: TurnCommitUserTurn},

		// Complete English utterances & trailing continuation particles (12-17)
		{CaseID: "en_complete_q", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "Where is the export button?", SilenceDurationMS: 520, SpeechDurationMS: 1100, ExpectedAction: TurnCommitUserTurn},
		{CaseID: "en_complete_period", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "Highlight the terminal icon.", SilenceDurationMS: 480, SpeechDurationMS: 980, ExpectedAction: TurnCommitUserTurn},
		{CaseID: "en_tail_and", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "I clicked preferences and", SilenceDurationMS: 540, SpeechDurationMS: 1000, ExpectedAction: TurnHoldForContinuation},
		{CaseID: "en_tail_because", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "It did not save because", SilenceDurationMS: 580, SpeechDurationMS: 1150, ExpectedAction: TurnHoldForContinuation},
		{CaseID: "en_tail_so", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "The build failed so", SilenceDurationMS: 520, SpeechDurationMS: 900, ExpectedAction: TurnHoldForContinuation},
		{CaseID: "en_tail_long_silence_commits", Moment: MomentUserSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "The build failed so", SilenceDurationMS: 1500, SpeechDurationMS: 900, ExpectedAction: TurnCommitUserTurn},

		// Streaming overlap: backchannels ignored vs explicit/substantive interrupts (18-23)
		{CaseID: "overlap_zh_backchannel_en", Moment: MomentBothSpeaking, TranscriptCap: realtime.UserTranscriptStreamingPartial, InputText: "嗯嗯", SpeechDurationMS: 220, ExpectedAction: TurnIgnoreBackchannel},
		{CaseID: "overlap_zh_backchannel_haode", Moment: MomentBothSpeaking, TranscriptCap: realtime.UserTranscriptStreamingPartial, InputText: "好的", SpeechDurationMS: 240, ExpectedAction: TurnIgnoreBackchannel},
		{CaseID: "overlap_en_backchannel_uhhuh", Moment: MomentBothSpeaking, TranscriptCap: realtime.UserTranscriptStreamingPartial, InputText: "uh-huh", SpeechDurationMS: 260, ExpectedAction: TurnIgnoreBackchannel},
		{CaseID: "overlap_zh_explicit_stop", Moment: MomentBothSpeaking, TranscriptCap: realtime.UserTranscriptStreamingPartial, InputText: "等一下先停", SpeechDurationMS: 320, ExpectedAction: TurnInterruptAssistant},
		{CaseID: "overlap_en_explicit_wait", Moment: MomentBothSpeaking, TranscriptCap: realtime.UserTranscriptStreamingPartial, InputText: "wait stop", SpeechDurationMS: 300, ExpectedAction: TurnInterruptAssistant},
		{CaseID: "overlap_substantive_barge_in", Moment: MomentBothSpeaking, TranscriptCap: realtime.UserTranscriptStreamingPartial, InputText: "我不是要改字体我是要改边距", SpeechDurationMS: 700, ExpectedAction: TurnInterruptAssistant},

		// Batch-STT overlap honest acoustic rules (24-25)
		{CaseID: "batch_overlap_no_barge_hold", Moment: MomentBothSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "", SpeechDurationMS: 120, HasExplicitBargeInAudio: false, ExpectedAction: TurnContinueListening},
		{CaseID: "batch_overlap_acoustic_barge", Moment: MomentBothSpeaking, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "", SpeechDurationMS: 220, HasExplicitBargeInAudio: true, ExpectedAction: TurnInterruptAssistant},

		// Non-dialogue guards: privacy pause, voice sleep, submitting (26-28)
		{CaseID: "guard_privacy_paused", Moment: MomentPausedPrivacy, TranscriptCap: realtime.UserTranscriptStreamingPartial, InputText: "帮我看一下密码", SilenceDurationMS: 600, ExpectedAction: TurnDropStaleOrPaused},
		{CaseID: "guard_sleeping", Moment: MomentSleeping, TranscriptCap: realtime.UserTranscriptNone, InputText: "", SilenceDurationMS: 600, ExpectedAction: TurnDropStaleOrPaused},
		{CaseID: "guard_submitting", Moment: MomentSubmitting, TranscriptCap: realtime.UserTranscriptBatchFinal, InputText: "hi", SilenceDurationMS: 600, ExpectedAction: TurnNoOp},
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, fx := range fixtures {
		fx.Format = FormatSyntheticEvalFixture
		fx.SchemaVersion = DecisionLogSchemaVersion
		if err := enc.Encode(fx); err != nil {
			t.Fatalf("encode fixture %s: %v", fx.CaseID, err)
		}
	}

	rep, err := ReplayDecisions(buf.Bytes(), "")
	if err != nil {
		t.Fatalf("ReplayDecisions: %v", err)
	}
	if rep.ReplayLayer != ReplayLayerEndToEndHeuristic {
		t.Fatalf("expected replay_layer=%q, got %q", ReplayLayerEndToEndHeuristic, rep.ReplayLayer)
	}
	if rep.TotalCases != 28 || rep.MatchedCases != 28 || rep.FlippedCases != 0 || rep.Accuracy != 1.0 {
		t.Fatalf("expected 28/28 golden fixture matches, got matched=%d/%d diffs=%+v", rep.MatchedCases, rep.TotalCases, rep.Diffs)
	}
}

func TestV051Batch4DecisionLogFormatExclusionZeroTextAndNoSymlink(t *testing.T) {
	dir := t.TempDir()
	logger := NewDecisionLogger(16, time.Now)
	if logger.Enabled() {
		t.Fatal("DecisionLogger must be disabled by default (opt-in)")
	}
	// Disabled logger records nothing.
	logger.Record(TurnContext{Moment: MomentPausedPrivacy, UserText: "super-secret-transcript"}, TurnDecision{Action: TurnDropStaleOrPaused, ReasonCode: "privacy_paused"})

	logger.SetEnabled(true)
	logger.Record(TurnContext{
		Moment:            MomentPausedPrivacy,
		TranscriptCap:     realtime.UserTranscriptNone,
		TurnStyle:         config.TurnStyleTutorPatient,
		UserText:          "sk-never-write-user-text",
		SilenceDurationMS: 500,
	}, TurnDecision{Action: TurnDropStaleOrPaused, ReasonCode: "privacy_paused"})
	logger.Record(TurnContext{
		Moment:                  MomentBothSpeaking,
		TranscriptCap:           realtime.UserTranscriptBatchFinal,
		TurnStyle:               config.TurnStyleTutorPatient,
		SpeechDurationMS:        240,
		HasExplicitBargeInAudio: true,
	}, TurnDecision{Action: TurnInterruptAssistant, ReasonCode: "acoustic_barge_in_overlap"})

	outPath := filepath.Join(dir, "turns.jsonl")
	if err := logger.ExportJSONL(outPath); err != nil {
		t.Fatalf("ExportJSONL: %v", err)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(raw), "sk-never-write-user-text") || strings.Contains(string(raw), "input_text") {
		t.Fatalf("ZERO-TEXT VIOLATION: online redacted log leaked user text:\n%s", string(raw))
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(outPath); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 permissions, got err=%v perm=%o", err, st.Mode().Perm())
		}
	}

	// Replay online redacted log reports policy_enum_only layer cleanly.
	rep, err := ReplayDecisionsFile(outPath, "")
	if err != nil {
		t.Fatalf("ReplayDecisionsFile: %v", err)
	}
	if rep.ReplayLayer != ReplayLayerPolicyEnumOnly || rep.TotalCases != 2 || rep.MatchedCases != 2 {
		t.Fatalf("unexpected redacted replay report: %+v", rep)
	}

	// Mixing formats MUST fail closed!
	mixed := append(append([]byte(nil), raw...), []byte(`{"format":"synthetic_turn_eval_fixture_v1","schema_version":1,"case_id":"x","moment":"idle","input_text":"hi","expected_action":"no_op"}`+"\n")...)
	if _, err := ReplayDecisions(mixed, ""); err == nil || !strings.Contains(err.Error(), "mixes incompatible formats") {
		t.Fatalf("expected mixed-format rejection, got %v", err)
	}

	// Smuggling input_text inside online_redacted_policy_log_v1 MUST fail closed!
	smuggled := []byte(`{"format":"online_redacted_policy_log_v1","schema_version":1,"moment":"idle","input_text":"leak","recorded_action":"no_op"}` + "\n")
	if _, err := ReplayDecisions(smuggled, ""); err == nil {
		t.Fatal("expected input_text inside online_redacted_policy_log_v1 to fail closed")
	}

	// Symlink export target rejected fail-closed.
	if runtime.GOOS != "windows" {
		target := filepath.Join(dir, "keep.txt")
		_ = os.WriteFile(target, []byte("intact"), 0o600)
		link := filepath.Join(dir, "symlink.jsonl")
		if err := os.Symlink(target, link); err == nil {
			if err := logger.ExportJSONL(link); err == nil {
				t.Fatal("expected ExportJSONL to reject symlink target")
			}
			if _, err := ReplayDecisionsFile(link, ""); err == nil {
				t.Fatal("expected ReplayDecisionsFile to reject symlink input")
			}
		}
	}
}
