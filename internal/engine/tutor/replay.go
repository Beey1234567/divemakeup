package tutor

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/web-casa/divemakeup/internal/config"
)

const (
	ReplayLayerPolicyEnumOnly    = "policy_enum_only"
	ReplayLayerEndToEndHeuristic = "end_to_end_heuristic"
	maxReplayFileBytes           = 4 * 1024 * 1024 // 4 MiB safety ceiling
)

// ReplayDiff captures one non-matching case without ever echoing raw user text.
type ReplayDiff struct {
	Line           int                `json:"line"`
	CaseID         string             `json:"case_id,omitempty"`
	ExpectedAction TurnDecisionAction `json:"expected_action"`
	ActualAction   TurnDecisionAction `json:"actual_action"`
	ReasonCode     string             `json:"reason_code"`
}

// ReplayReport summarizes a deterministic offline zero-network turn-decision replay run
// with explicit ReplayLayer and version stamps (Codex v3 P1-11).
type ReplayReport struct {
	Format           string       `json:"format"`
	ReplayLayer      string       `json:"replay_layer"`
	SchemaVersion    int          `json:"schema_version"`
	ExtractorVersion string       `json:"extractor_version"`
	PolicyVersion    string       `json:"policy_version"`
	TurnStyle        string       `json:"turn_style"`
	TotalCases       int          `json:"total_cases"`
	MatchedCases     int          `json:"matched_cases"`
	FlippedCases     int          `json:"flipped_cases"`
	Accuracy         float64      `json:"accuracy"`
	FlipRate         float64      `json:"flip_rate"`
	Diffs            []ReplayDiff `json:"diffs,omitempty"`
}

// ReplayDecisionsFile reads a bounded JSONL file from disk (rejecting symlinks & oversize files)
// and evaluates it offline with zero network calls and zero secret reads.
func ReplayDecisionsFile(path string, styleOverride config.TurnStyle) (ReplayReport, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return ReplayReport{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ReplayReport{}, errors.New("replay: refusing to read symlink input")
	}
	if info.Size() > maxReplayFileBytes {
		return ReplayReport{}, fmt.Errorf("replay: input exceeds %d byte cap", maxReplayFileBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ReplayReport{}, err
	}
	return ReplayDecisions(raw, styleOverride)
}

// ReplayDecisions replays JSONL turn logs or synthetic evaluation fixtures offline.
// Enforces strict mutual exclusion between FormatOnlineRedactedLog and FormatSyntheticEvalFixture:
// unknown formats or mixed-format files are rejected fail-closed (Codex v3 P1-11).
func ReplayDecisions(raw []byte, styleOverride config.TurnStyle) (ReplayReport, error) {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)

	var detectedFormat string
	var rep ReplayReport
	rep.SchemaVersion = DecisionLogSchemaVersion
	rep.ExtractorVersion = HeuristicExtractorVersion
	rep.PolicyVersion = HeuristicPolicyVersion
	if styleOverride != "" {
		rep.TurnStyle = string(styleOverride)
	} else {
		rep.TurnStyle = string(config.TurnStyleTutorPatient)
	}

	judge := HeuristicTurnJudge{}
	lineNum := 0

	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var header struct {
			Format        string `json:"format"`
			SchemaVersion int    `json:"schema_version"`
		}
		if err := json.Unmarshal([]byte(line), &header); err != nil {
			return ReplayReport{}, fmt.Errorf("replay: line %d invalid JSON: %w", lineNum, err)
		}
		if header.Format != FormatOnlineRedactedLog && header.Format != FormatSyntheticEvalFixture {
			return ReplayReport{}, fmt.Errorf("replay: line %d unsupported format %q", lineNum, header.Format)
		}
		if header.SchemaVersion != DecisionLogSchemaVersion {
			return ReplayReport{}, fmt.Errorf("replay: line %d unsupported schema_version %d", lineNum, header.SchemaVersion)
		}
		if detectedFormat == "" {
			detectedFormat = header.Format
			rep.Format = detectedFormat
			if detectedFormat == FormatOnlineRedactedLog {
				rep.ReplayLayer = ReplayLayerPolicyEnumOnly
			} else {
				rep.ReplayLayer = ReplayLayerEndToEndHeuristic
			}
		} else if header.Format != detectedFormat {
			return ReplayReport{}, fmt.Errorf("replay: line %d mixes incompatible formats (%q vs %q)", lineNum, header.Format, detectedFormat)
		}

		switch detectedFormat {
		case FormatOnlineRedactedLog:
			// Reject any line smuggling input_text into online redacted logs!
			var probe map[string]any
			if err := json.Unmarshal([]byte(line), &probe); err == nil {
				if _, hasText := probe["input_text"]; hasText {
					return ReplayReport{}, fmt.Errorf("replay: line %d online_redacted_policy_log_v1 must not contain input_text", lineNum)
				}
			}
			var rec RedactedDecisionRecord
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				return ReplayReport{}, fmt.Errorf("replay: line %d decode redacted record: %w", lineNum, err)
			}
			style := rec.TurnStyle
			if styleOverride != "" {
				style = styleOverride
			}
			dec := judge.Evaluate(TurnContext{
				Moment:                  rec.Moment,
				TranscriptCap:           rec.TranscriptCap,
				TurnStyle:               style,
				SilenceDurationMS:       rec.SilenceDurationMS,
				SpeechDurationMS:        rec.SpeechDurationMS,
				HasExplicitBargeInAudio: rec.HasExplicitBargeInAudio,
				HoldCount:               rec.HoldCount,
			})
			rep.TotalCases++
			if dec.Action == rec.RecordedAction {
				rep.MatchedCases++
			} else {
				rep.FlippedCases++
				rep.Diffs = append(rep.Diffs, ReplayDiff{
					Line:           lineNum,
					ExpectedAction: rec.RecordedAction,
					ActualAction:   dec.Action,
					ReasonCode:     dec.ReasonCode,
				})
			}

		case FormatSyntheticEvalFixture:
			var fx SyntheticTurnEvalCase
			if err := json.Unmarshal([]byte(line), &fx); err != nil {
				return ReplayReport{}, fmt.Errorf("replay: line %d decode synthetic fixture: %w", lineNum, err)
			}
			style := fx.TurnStyle
			if styleOverride != "" {
				style = styleOverride
			}
			if style == "" {
				style = config.TurnStyleTutorPatient
			}
			dec := judge.Evaluate(TurnContext{
				Moment:                  fx.Moment,
				TranscriptCap:           fx.TranscriptCap,
				TurnStyle:               style,
				UserText:                fx.InputText,
				SilenceDurationMS:       fx.SilenceDurationMS,
				SpeechDurationMS:        fx.SpeechDurationMS,
				HasExplicitBargeInAudio: fx.HasExplicitBargeInAudio,
				HoldCount:               fx.HoldCount,
			})
			rep.TotalCases++
			if dec.Action == fx.ExpectedAction {
				rep.MatchedCases++
			} else {
				rep.FlippedCases++
				rep.Diffs = append(rep.Diffs, ReplayDiff{
					Line:           lineNum,
					CaseID:         sanitizeIDToken(fx.CaseID, 48),
					ExpectedAction: fx.ExpectedAction,
					ActualAction:   dec.Action,
					ReasonCode:     dec.ReasonCode,
				})
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return ReplayReport{}, err
	}
	if rep.TotalCases == 0 {
		return ReplayReport{}, errors.New("replay: input contains zero records")
	}
	rep.Accuracy = float64(rep.MatchedCases) / float64(rep.TotalCases)
	rep.FlipRate = float64(rep.FlippedCases) / float64(rep.TotalCases)
	return rep, nil
}
