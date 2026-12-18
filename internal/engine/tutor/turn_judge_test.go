package tutor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

type v051SecretMap map[config.SecretKey][]byte

func (m v051SecretMap) Get(k config.SecretKey) ([]byte, error) {
	if v, ok := m[k]; ok {
		return append([]byte(nil), v...), nil
	}
	return nil, config.ErrSecretNotFound
}
func (m v051SecretMap) Has(k config.SecretKey) (bool, error) {
	_, ok := m[k]
	return ok, nil
}

func TestV051Batch4TurnJudgeCredentialIsolationBudgetFreshnessAnd400Retry(t *testing.T) {
	var authHeader atomic.Value
	var reqCount atomic.Int32
	var freshFlag atomic.Bool
	freshFlag.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader.Store(r.Header.Get("Authorization"))
		n := reqCount.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		// First call with think:false returns 400 -> verify single bounded retry without think param (Codex P1-8).
		if n == 1 {
			if _, hasThink := body["think"]; hasThink {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"unknown field think"}`))
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"hold_for_continuation\",\"confidence\":0.91}"}}],"usage":{"prompt_tokens":40,"completion_tokens":12}}`))
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderQwen // Official cloud provider configured!
	cfg.Share.DefaultShareMode = domain.ShareDisabled
	cfg.Audio.EnableFastTurnJudge = true
	cfg.Audio.TurnJudgeEndpoint = srv.URL + "/v1" // Loopback judge endpoint!
	cfg.Audio.TurnJudgeModel = "qwen3-0.6b"

	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		SessionID: "sess-tj",
		Epoch:     1,
		Config:    cfg,
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy: %v", err)
	}

	budget := control.NewSessionBudget(control.BudgetLimits{
		SoftCostWarningUSD:  1.0,
		MaxEstimatedCostUSD: 5.0,
	})

	judge, err := NewOpenAICompatTurnJudge(OpenAICompatTurnJudgeOptions{
		Policy: pol,
		Secrets: v051SecretMap{
			config.SecretKeyQwenAPIKey:   []byte("sk-qwen-must-never-leak-to-loopback"),
			config.SecretKeyOpenAIAPIKey: []byte("sk-openai-must-never-leak-to-loopback"),
		},
		Budget:                  budget,
		SupportsDisableThinking: true,
		IsFresh: func(sid string, ep, seq, ver uint64) bool {
			return freshFlag.Load()
		},
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatTurnJudge: %v", err)
	}

	// Ambiguous pause text triggers fast judge, retries once on 400, settles budget, NEVER leaks cloud key to loopback!
	dec := judge.Evaluate(context.Background(), TurnContext{
		SessionID:         "sess-tj",
		Epoch:             1,
		UtteranceSeq:      1,
		SnapshotVersion:   1,
		Moment:            MomentUserSpeaking,
		TranscriptCap:     realtime.UserTranscriptBatchFinal,
		TurnStyle:         config.TurnStyleTutorPatient,
		UserText:          "我想看一下这里的设置",
		SilenceDurationMS: 420,
		SpeechDurationMS:  900,
	})
	if dec.Action != TurnHoldForContinuation || dec.Source != "fast_llm" {
		t.Fatalf("expected fast_llm hold_for_continuation after 400 retry, got %+v", dec)
	}
	if reqCount.Load() != 2 {
		t.Fatalf("expected exactly 2 requests (initial + 1 compat retry), got %d", reqCount.Load())
	}
	if gotAuth, _ := authHeader.Load().(string); gotAuth != "" {
		t.Fatalf("SECURITY VIOLATION: cloud API key leaked to loopback judge endpoint: %q", gotAuth)
	}
	usage := budget.Snapshot()
	if usage.InputTokens != 40 || usage.OutputTokens != 12 || usage.ReservedInputTokens != 0 {
		t.Fatalf("expected settled budget 40/12 with 0 reserved, got %+v", usage)
	}

	// Stale freshness check drops decision fail-closed without calling network.
	prevCalls := reqCount.Load()
	freshFlag.Store(false)
	staleDec := judge.Evaluate(context.Background(), TurnContext{
		SessionID:         "sess-tj",
		Epoch:             1,
		UtteranceSeq:      2,
		SnapshotVersion:   1,
		Moment:            MomentUserSpeaking,
		TranscriptCap:     realtime.UserTranscriptBatchFinal,
		UserText:          "帮我看看",
		SilenceDurationMS: 420,
	})
	if staleDec.Action != TurnDropStaleOrPaused || reqCount.Load() != prevCalls {
		t.Fatalf("expected stale utterance dropped before HTTP call, got dec=%+v calls=%d->%d", staleDec, prevCalls, reqCount.Load())
	}

	// Custom origin credential isolation: remote custom TurnJudge endpoint MUST NOT receive Qwen/OpenAI key!
	cfgRemote := config.DefaultConfig()
	cfgRemote.Provider.Active = config.ProviderQwen
	cfgRemote.Share.DefaultShareMode = domain.ShareDisabled
	cfgRemote.Audio.EnableFastTurnJudge = true
	cfgRemote.Audio.TurnJudgeEndpoint = "https://untrusted-custom-judge.example.com/v1"
	cfgRemote.Audio.TurnJudgeModel = "small-judge"
	polRemote, err := config.BuildSessionPolicy(config.SessionPolicyInput{SessionID: "s2", Epoch: 1, Config: cfgRemote})
	if err != nil {
		t.Fatalf("BuildSessionPolicy remote: %v", err)
	}
	remoteJudge, err := NewOpenAICompatTurnJudge(OpenAICompatTurnJudgeOptions{
		Policy: polRemote,
		Secrets: v051SecretMap{
			config.SecretKeyQwenAPIKey:   []byte("sk-qwen-secret"),
			config.SecretKeyOpenAIAPIKey: []byte("sk-openai-secret"),
			config.SecretKeyCustomAPIKey: []byte("sk-custom-secret"),
		},
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatTurnJudge remote: %v", err)
	}
	if key, err := remoteJudge.resolveScopedCredential(); err == nil || len(key) > 0 {
		t.Fatalf("SECURITY VIOLATION: untrusted custom TurnJudge origin received credentials (err=%v len=%d)", err, len(key))
	}
}
