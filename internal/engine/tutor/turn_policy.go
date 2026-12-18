package tutor

import (
	"strings"
	"time"
	"unicode"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

// DialogueMoment models the four core full-duplex conversational states plus explicit non-dialogue
// states (submitting, echo tail, privacy pause, sleep) so every transition is well-defined (Codex P1-7).
type DialogueMoment string

const (
	MomentIdle              DialogueMoment = "idle"
	MomentUserSpeaking      DialogueMoment = "user_speaking"
	MomentAssistantSpeaking DialogueMoment = "assistant_speaking"
	MomentBothSpeaking      DialogueMoment = "both_speaking"
	MomentSubmitting        DialogueMoment = "submitting"
	MomentPlaybackTail      DialogueMoment = "playback_tail"
	MomentPausedPrivacy     DialogueMoment = "paused_privacy"
	MomentSleeping          DialogueMoment = "sleeping"
)

// TurnDecisionAction enumerates deterministic turn-taking actions produced by TurnJudge.
type TurnDecisionAction string

const (
	TurnNoOp                TurnDecisionAction = "no_op"
	TurnContinueListening   TurnDecisionAction = "continue_listening"
	TurnHoldForContinuation TurnDecisionAction = "hold_for_continuation"
	TurnCommitUserTurn      TurnDecisionAction = "commit_user_turn"
	TurnInterruptAssistant  TurnDecisionAction = "interrupt_assistant"
	TurnIgnoreBackchannel   TurnDecisionAction = "ignore_backchannel"
	TurnDropStaleOrPaused   TurnDecisionAction = "drop_stale_or_paused"
)

// TurnContext is an immutable snapshot evaluated by HeuristicTurnJudge or opt-in OpenAICompatTurnJudge.
// UserText MUST originate strictly from verified user speech/text input — NEVER assistant EventTranscriptDelta.
type TurnContext struct {
	SessionID               string
	Epoch                   uint64
	UtteranceSeq            uint64
	SnapshotVersion         uint64
	Moment                  DialogueMoment
	TranscriptCap           realtime.UserTranscriptCapability
	TurnStyle               config.TurnStyle
	UserText                string // Untrusted user speech/text; truncated <=256 runes before any model call; never logged.
	SilenceDurationMS       int
	SpeechDurationMS        int
	HasExplicitBargeInAudio bool
	HoldCount               int
	Deadline                time.Time
}

// TurnDecision is the bounded, zero-free-text output of a TurnJudge evaluation.
type TurnDecision struct {
	Action     TurnDecisionAction `json:"action"`
	Confidence float64            `json:"confidence"`
	ReasonCode string             `json:"reason_code"`
	Source     string             `json:"source"`
	HoldMillis int                `json:"hold_millis,omitempty"`
	LatencyMS  float64            `json:"latency_ms,omitempty"`
}

const (
	HeuristicPolicyVersion    = "v0.5.1-heuristic-1"
	HeuristicExtractorVersion = "v0.5.1-extract-1"
	maxTurnHoldCount          = 1
)

var (
	explicitInterruptPhrasesZH = []string{
		"停一下", "停下", "先停", "别说了", "先别说", "等等", "等一下", "稍等", "打断一下", "不对", "错了", "不是这个", "取消",
	}
	explicitInterruptExactZH = map[string]struct{}{
		"停": {}, "等": {}, "不": {}, "错了": {}, "算了": {},
	}
	explicitInterruptPhrasesEN = []string{
		"stop", "wait", "hold on", "pause", "cancel", "no wait", "actually no", "never mind", "excuse me",
	}

	backchannelExact = map[string]struct{}{
		// Chinese short acknowledgements
		"嗯": {}, "嗯嗯": {}, "嗯哼": {}, "哦": {}, "哦哦": {}, "好": {}, "好的": {}, "好哒": {},
		"对": {}, "对对": {}, "是的": {}, "没错": {}, "明白": {}, "明白了": {}, "知道了": {}, "行": {}, "可以": {}, "收到": {},
		// English short acknowledgements
		"ok": {}, "okay": {}, "yeah": {}, "yep": {}, "yes": {}, "uh-huh": {}, "uh huh": {},
		"mhm": {}, "mm-hmm": {}, "right": {}, "sure": {}, "got it": {}, "i see": {}, "aha": {}, "hmm": {},
	}

	trailingContinuationZH = []string{
		"但是", "不过", "因为", "所以", "而且", "并且", "或者", "然后", "就是", "那个",
		"如果", "假如", "虽然", "比如", "比方说", "还有", "另外", "也就是说", "的话",
		"嗯", "呃", "额", "啊",
	}
	trailingContinuationEN = map[string]struct{}{
		"and": {}, "but": {}, "so": {}, "because": {}, "or": {}, "if": {}, "when": {},
		"while": {}, "though": {}, "although": {}, "however": {}, "then": {}, "like": {},
		"um": {}, "uh": {}, "er": {}, "well": {}, "actually": {}, "basically": {},
		"about": {}, "with": {}, "to": {}, "for": {}, "that": {},
	}
)

// HeuristicTurnJudge provides deterministic, zero-network, zero-allocation-lightweight turn-taking
// rules supporting both streaming partial transcripts (Gemini Live) and batch-STT post-VAD
// continuation holds (Custom + batch STT) (v0.5.1 Batch 4.3, Codex P1-7).
type HeuristicTurnJudge struct{}

// Evaluate classifies tc into a deterministic TurnDecision.
func (HeuristicTurnJudge) Evaluate(tc TurnContext) TurnDecision {
	switch tc.Moment {
	case MomentPausedPrivacy:
		return TurnDecision{Action: TurnDropStaleOrPaused, Confidence: 1.0, ReasonCode: "privacy_paused", Source: "guard"}
	case MomentSleeping:
		return TurnDecision{Action: TurnDropStaleOrPaused, Confidence: 1.0, ReasonCode: "voice_sleeping", Source: "guard"}
	case MomentSubmitting:
		return TurnDecision{Action: TurnNoOp, Confidence: 1.0, ReasonCode: "already_submitting", Source: "guard"}
	case MomentAssistantSpeaking, MomentPlaybackTail:
		if tc.HasExplicitBargeInAudio {
			return TurnDecision{Action: TurnInterruptAssistant, Confidence: 0.90, ReasonCode: "acoustic_barge_in", Source: "heuristic"}
		}
		return TurnDecision{Action: TurnNoOp, Confidence: 0.95, ReasonCode: "assistant_floor_active", Source: "heuristic"}
	}

	trimmed := strings.TrimSpace(tc.UserText)
	norm := normalizeTurnText(trimmed)

	// Overlap state: user speaking while assistant is still speaking.
	if tc.Moment == MomentBothSpeaking {
		// Honest capability layering (Codex P1-7): if provider lacks streaming partial user
		// transcripts (e.g. Custom + batch STT or None), overlap decisions rely strictly on
		// acoustic barge-in rules without pretending to inspect nonexistent mid-speech text.
		if tc.TranscriptCap != realtime.UserTranscriptStreamingPartial || norm == "" {
			if tc.HasExplicitBargeInAudio && tc.SpeechDurationMS >= 160 {
				return TurnDecision{Action: TurnInterruptAssistant, Confidence: 0.88, ReasonCode: "acoustic_barge_in_overlap", Source: "heuristic"}
			}
			return TurnDecision{Action: TurnContinueListening, Confidence: 0.75, ReasonCode: "acoustic_overlap_hold", Source: "heuristic"}
		}
		if isExplicitInterrupt(norm) {
			return TurnDecision{Action: TurnInterruptAssistant, Confidence: 0.98, ReasonCode: "explicit_interrupt", Source: "heuristic"}
		}
		if isShortBackchannel(norm) {
			return TurnDecision{Action: TurnIgnoreBackchannel, Confidence: 0.94, ReasonCode: "backchannel_overlap", Source: "heuristic"}
		}
		if len([]rune(norm)) >= 4 {
			return TurnDecision{Action: TurnInterruptAssistant, Confidence: 0.86, ReasonCode: "substantive_barge_in", Source: "heuristic"}
		}
		return TurnDecision{Action: TurnContinueListening, Confidence: 0.70, ReasonCode: "short_overlap_wait", Source: "heuristic"}
	}

	// User speaking or post-VAD pause (MomentUserSpeaking / MomentIdle).
	if norm == "" {
		if tc.SpeechDurationMS > 0 && tc.SilenceDurationMS < 500 {
			return TurnDecision{Action: TurnContinueListening, Confidence: 0.80, ReasonCode: "awaiting_transcript", Source: "heuristic"}
		}
		return TurnDecision{Action: TurnNoOp, Confidence: 0.95, ReasonCode: "empty_utterance", Source: "heuristic"}
	}

	// Trailing dangling clause/particle check (especially critical for Custom + BatchFinal STT
	// so pausing mid-sentence on "就是..." / "然后..." / "so..." holds briefly instead of firing VLM).
	if hasTrailingContinuation(trimmed, norm) {
		if tc.HoldCount < maxTurnHoldCount && tc.SilenceDurationMS < 1400 {
			holdMS := 700
			if tc.TurnStyle == config.TurnStyleConciseFast {
				holdMS = 450
			}
			return TurnDecision{
				Action:     TurnHoldForContinuation,
				Confidence: 0.88,
				ReasonCode: "trailing_continuation_particle",
				Source:     "heuristic",
				HoldMillis: holdMS,
			}
		}
		return TurnDecision{Action: TurnCommitUserTurn, Confidence: 0.78, ReasonCode: "hold_timeout_commit", Source: "heuristic"}
	}

	// Clear terminal punctuation -> immediate commit.
	if hasTerminalPunctuation(trimmed) {
		return TurnDecision{Action: TurnCommitUserTurn, Confidence: 0.96, ReasonCode: "complete_punctuation", Source: "heuristic"}
	}

	minSilence := 500
	if tc.TurnStyle == config.TurnStyleConciseFast {
		minSilence = 320
	}
	if tc.SilenceDurationMS >= minSilence {
		return TurnDecision{Action: TurnCommitUserTurn, Confidence: 0.86, ReasonCode: "pause_complete", Source: "heuristic"}
	}
	return TurnDecision{Action: TurnContinueListening, Confidence: 0.78, ReasonCode: "short_pause", Source: "heuristic"}
}

func normalizeTurnText(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimRight(s, ".,!?;:。，！？；：…~ ")
	return strings.TrimSpace(s)
}

func hasTerminalPunctuation(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	runes := []rune(s)
	last := runes[len(runes)-1]
	switch last {
	case '。', '？', '！', '?', '!':
		return true
	case '.':
		// Exclude trailing ellipsis "..." which signals continuation, not completion.
		if len(runes) >= 2 && runes[len(runes)-2] == '.' {
			return false
		}
		return true
	default:
		return false
	}
}

func isExplicitInterrupt(norm string) bool {
	if _, ok := explicitInterruptExactZH[norm]; ok {
		return true
	}
	for _, p := range explicitInterruptPhrasesZH {
		if strings.Contains(norm, p) {
			return true
		}
	}
	fields := splitAlphaWords(norm)
	joined := strings.Join(fields, " ")
	for _, p := range explicitInterruptPhrasesEN {
		if joined == p || strings.HasPrefix(joined, p+" ") {
			return true
		}
	}
	return false
}

func isShortBackchannel(norm string) bool {
	if len([]rune(norm)) > 12 {
		return false
	}
	_, ok := backchannelExact[norm]
	return ok
}

func hasTrailingContinuation(raw, norm string) bool {
	trimmed := strings.TrimSpace(raw)
	if strings.HasSuffix(trimmed, "...") || strings.HasSuffix(trimmed, "…") || strings.HasSuffix(trimmed, "，") || strings.HasSuffix(trimmed, ",") || strings.HasSuffix(trimmed, "、") {
		return true
	}
	for _, p := range trailingContinuationZH {
		if strings.HasSuffix(norm, p) {
			return true
		}
	}
	words := splitAlphaWords(norm)
	if len(words) > 0 {
		last := words[len(words)-1]
		if _, ok := trailingContinuationEN[last]; ok {
			return true
		}
	}
	return false
}

func splitAlphaWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && r != '\'' && r != '-'
	})
}

// TruncateTurnExcerpt returns a valid UTF-8 excerpt capped to at most maxRunes runes.
func TruncateTurnExcerpt(raw string, maxRunes int) string {
	clean := strings.TrimSpace(strings.ToValidUTF8(raw, ""))
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	return string(runes[len(runes)-maxRunes:])
}
