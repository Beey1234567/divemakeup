package config

import (
	"encoding/json"
	"testing"

	"github.com/web-casa/divemakeup/internal/domain"
)

func TestV051Batch4VoiceConfigDefaultsCloneMigrationAndPolicyFreeze(t *testing.T) {
	// 1. Legacy JSON without new fields deserializes cleanly and resolves safe defaults.
	cfg := DefaultConfig()
	cfg.Share.DefaultShareMode = domain.ShareDisabled
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	parsed, err := ParseStrictJSON(raw)
	if err != nil {
		t.Fatalf("ParseStrictJSON: %v", err)
	}
	if parsed.Audio.EffectivePreRollMillis() != DefaultPreRollMillis {
		t.Fatalf("want pre-roll %d, got %d", DefaultPreRollMillis, parsed.Audio.EffectivePreRollMillis())
	}
	if parsed.Audio.EnableExperimentalEchoFilter {
		t.Fatal("experimental echo filter must default to false")
	}
	if parsed.Audio.EffectiveTurnStyle() != TurnStyleTutorPatient {
		t.Fatalf("want turn style %q, got %q", TurnStyleTutorPatient, parsed.Audio.EffectiveTurnStyle())
	}
	if parsed.Audio.EnableFastTurnJudge {
		t.Fatal("fast turn judge must default to false")
	}
	if parsed.Budget.EffectiveIdleSleepSeconds() != DefaultIdleSleepSeconds {
		t.Fatalf("want idle sleep %ds, got %d", DefaultIdleSleepSeconds, parsed.Budget.EffectiveIdleSleepSeconds())
	}
	if parsed.Budget.EffectiveIdleTimeoutMinutes() != DefaultIdleTimeoutMinutes {
		t.Fatalf("want idle timeout %dm, got %d", DefaultIdleTimeoutMinutes, parsed.Budget.EffectiveIdleTimeoutMinutes())
	}

	// 2. Explicit *0 disables pre-roll / idle timers cleanly (distinct from nil default).
	zero := 0
	cfg.Audio.PreRollMillis = &zero
	cfg.Budget.IdleSleepSeconds = &zero
	cfg.Budget.IdleTimeoutMinutes = &zero
	if err := cfg.Validate(); err != nil {
		t.Fatalf("explicit zero voice/idle config rejected: %v", err)
	}
	cloned := cfg.Clone()
	*cloned.Audio.PreRollMillis = 800
	*cloned.Budget.IdleSleepSeconds = 120
	*cloned.Budget.IdleTimeoutMinutes = 30
	if cfg.Audio.EffectivePreRollMillis() != 0 || cfg.Budget.EffectiveIdleSleepSeconds() != 0 || cfg.Budget.EffectiveIdleTimeoutMinutes() != 0 {
		t.Fatal("Config.Clone failed to deep copy *int pointers")
	}

	// 3. Invalid bounds & disallowed turn_judge_endpoint fail closed.
	bad := cfg.Clone()
	tooLarge := MaxPreRollMillis + 1
	bad.Audio.PreRollMillis = &tooLarge
	if err := bad.Validate(); err == nil {
		t.Fatal("expected out-of-range pre_roll_millis to fail Validate")
	}
	bad = cfg.Clone()
	bad.Audio.TurnStyle = "unknown_style"
	if err := bad.Validate(); err == nil {
		t.Fatal("expected unknown turn_style to fail Validate")
	}
	bad = cfg.Clone()
	bad.Audio.TurnJudgeEndpoint = "http://remote-insecure.example.com/v1"
	if err := bad.Validate(); err == nil {
		t.Fatal("expected non-HTTPS remote turn_judge_endpoint to fail Validate")
	}

	// 4. SessionPolicy freezes TurnJudge boundary and triggers RequiresReauthorization + PolicyHash change.
	pol1, err := BuildSessionPolicy(SessionPolicyInput{SessionID: "s1", Epoch: 1, Config: cfg})
	if err != nil {
		t.Fatalf("BuildSessionPolicy pol1: %v", err)
	}
	cfg2 := cfg.Clone()
	cfg2.Audio.EnableFastTurnJudge = true
	cfg2.Audio.TurnJudgeEndpoint = "http://127.0.0.1:11434/v1"
	cfg2.Audio.TurnJudgeModel = "qwen3-0.6b"
	pol2, err := BuildSessionPolicy(SessionPolicyInput{SessionID: "s1", Epoch: 1, Config: cfg2})
	if err != nil {
		t.Fatalf("BuildSessionPolicy pol2: %v", err)
	}
	if pol1.PolicyHash() == pol2.PolicyHash() {
		t.Fatal("expected PolicyHash to change when EnableFastTurnJudge changes")
	}
	if need, diffs := pol1.RequiresReauthorization(pol2); !need || len(diffs) == 0 {
		t.Fatalf("expected RequiresReauthorization=true on TurnJudge boundary change, got need=%v diffs=%v", need, diffs)
	}
}
