package tutor

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
)

const (
	turnJudgeMaxDeadline    = 800 * time.Millisecond
	turnJudgeMaxRespBytes   = 32 * 1024 // 32 KiB cap (Codex P1-8)
	turnJudgeMaxExcerptRune = 256       // Minimal excerpt cap (Codex P0-2)
	turnJudgeReserveInTok   = 180
	turnJudgeReserveOutTok  = 32
	turnJudgeReserveCostUSD = 0.0005
)

// TurnJudge evaluates a TurnContext snapshot into a bounded TurnDecision.
type TurnJudge interface {
	Evaluate(ctx context.Context, tc TurnContext) TurnDecision
}

// TurnFreshnessFunc reports whether the utterance context is still live (same session, epoch,
// utterance sequence, snapshot version, and not privacy-paused). Checked BOTH before issuing an
// external request AND after receiving its response (Codex P1-8).
type TurnFreshnessFunc func(sessionID string, epoch, utteranceSeq, snapshotVersion uint64) bool

// OpenAICompatTurnJudgeOptions configures the opt-in fast secondary LLM TurnJudge bound strictly
// to a frozen SessionPolicy (Codex v3 P0-2 & P1-8).
type OpenAICompatTurnJudgeOptions struct {
	Policy                  config.SessionPolicy
	Secrets                 config.SecretReader
	Budget                  *control.SessionBudget
	SupportsDisableThinking bool
	IsFresh                 TurnFreshnessFunc
	HTTPClient              *http.Client
	NowFn                   func() time.Time
}

// OpenAICompatTurnJudge is an optional opt-in (<800ms) fast turn-completeness classifier.
//
// Security & Budget Invariants (Codex v3 P0-2 & P1-8):
//   - Disabled unless frozen SessionPolicy.EnableFastTurnJudge() == true.
//   - Endpoint & Model are frozen from SessionPolicy; origin/credential boundary is strictly isolated:
//     official cloud keys NEVER leave their verified vendor origin; loopback NEVER inherits cloud keys.
//   - Redirects disabled, TLS >= 1.2, response capped at 32 KiB, excerpt capped at 256 runes.
//   - Reserves and settles tokens/cost through SessionBudget on every path.
//   - At most ONE bounded 400 compatibility retry (dropping thinking param) within the same <=800ms deadline.
//   - Dual freshness check discards stale decisions fail-closed.
//   - ZERO user text, API keys, or endpoint URLs ever appear in errors or decisions.
type OpenAICompatTurnJudge struct {
	policy                  config.SessionPolicy
	endpoint                string
	model                   string
	secrets                 config.SecretReader
	budget                  *control.SessionBudget
	supportsDisableThinking bool
	isFresh                 TurnFreshnessFunc
	client                  *http.Client
	nowFn                   func() time.Time
	heuristic               HeuristicTurnJudge
}

// NewOpenAICompatTurnJudge validates frozen SessionPolicy TurnJudge settings fail-closed.
func NewOpenAICompatTurnJudge(opts OpenAICompatTurnJudgeOptions) (*OpenAICompatTurnJudge, error) {
	if !opts.Policy.EnableFastTurnJudge() {
		return nil, errors.New("turn_judge: fast turn judge is disabled by frozen session policy")
	}
	rawEP := strings.TrimSpace(opts.Policy.TurnJudgeEndpoint())
	if rawEP == "" {
		return nil, errors.New("turn_judge: frozen turn_judge_endpoint is required")
	}
	cleanEP, err := config.VerifyCustomHTTPEndpoint(rawEP)
	if err != nil {
		return nil, errors.New("turn_judge: invalid frozen endpoint")
	}
	model := strings.TrimSpace(opts.Policy.TurnJudgeModel())
	if model == "" {
		return nil, errors.New("turn_judge: frozen turn_judge_model is required")
	}
	cli := opts.HTTPClient
	if cli == nil {
		cli = &http.Client{
			Timeout: turnJudgeMaxDeadline,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
				MaxIdleConns:    2,
				IdleConnTimeout: 30 * time.Second,
			},
		}
	}
	nowFn := opts.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	return &OpenAICompatTurnJudge{
		policy:                  opts.Policy,
		endpoint:                normalizeTurnJudgeEndpoint(cleanEP),
		model:                   model,
		secrets:                 opts.Secrets,
		budget:                  opts.Budget,
		supportsDisableThinking: opts.SupportsDisableThinking,
		isFresh:                 opts.IsFresh,
		client:                  cli,
		nowFn:                   nowFn,
	}, nil
}

// Evaluate runs heuristic pre-screening first; only ambiguous dialogue turns invoke the bounded
// opt-in fast LLM classifier under SessionBudget reservation and dual freshness verification.
func (j *OpenAICompatTurnJudge) Evaluate(ctx context.Context, tc TurnContext) TurnDecision {
	start := j.nowFn()
	// Non-dialogue guards and crisp heuristic verdicts never spend tokens.
	base := j.heuristic.Evaluate(tc)
	if base.Source == "guard" || base.Confidence >= 0.92 {
		base.LatencyMS = float64(j.nowFn().Sub(start).Microseconds()) / 1000.0
		return base
	}
	if j.isFresh != nil && !j.isFresh(tc.SessionID, tc.Epoch, tc.UtteranceSeq, tc.SnapshotVersion) {
		return TurnDecision{Action: TurnDropStaleOrPaused, Confidence: 1.0, ReasonCode: "stale_before_judge", Source: "guard"}
	}

	// Enforce strict <=800ms total deadline bounded by caller deadline.
	deadline := start.Add(turnJudgeMaxDeadline)
	if !tc.Deadline.IsZero() && tc.Deadline.Before(deadline) {
		deadline = tc.Deadline
	}
	if !deadline.After(start) {
		return base
	}
	reqCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	// Resolve credentials strictly within frozen origin boundary (Codex P0-2).
	apiKey, keyErr := j.resolveScopedCredential()
	if keyErr != nil {
		return base
	}
	defer config.ZeroBytes(apiKey)

	// Reserve budget BEFORE sending any external request (Codex P1-8).
	var res control.Reservation
	var reserved bool
	if j.budget != nil {
		var rErr error
		res, rErr = j.budget.Reserve(turnJudgeReserveInTok, turnJudgeReserveOutTok, turnJudgeReserveCostUSD)
		if rErr != nil {
			return base
		}
		reserved = true
	}
	settled := false
	defer func() {
		if reserved && !settled && j.budget != nil {
			j.budget.ReleaseReservation(res)
		}
	}()

	excerpt := TruncateTurnExcerpt(tc.UserText, turnJudgeMaxExcerptRune)
	dec, inTok, outTok, ok := j.callClassifier(reqCtx, apiKey, tc, excerpt, j.supportsDisableThinking)
	if !ok {
		return base
	}
	if reserved && j.budget != nil {
		// Settle conservatively with small token-cost estimate using an idempotent response ID.
		estCost := float64(inTok+outTok) * 0.000001
		respID := fmt.Sprintf("turnjudge-%s-%d-%d-%d", tc.SessionID, tc.Epoch, tc.UtteranceSeq, tc.SnapshotVersion)
		_, _ = j.budget.CommitReservationForResponse(res, respID, inTok, outTok, estCost)
		settled = true
	}

	// Second freshness check BEFORE applying decision (Codex P1-8).
	if j.isFresh != nil && !j.isFresh(tc.SessionID, tc.Epoch, tc.UtteranceSeq, tc.SnapshotVersion) {
		return TurnDecision{Action: TurnDropStaleOrPaused, Confidence: 1.0, ReasonCode: "stale_after_judge", Source: "guard"}
	}
	dec.LatencyMS = float64(j.nowFn().Sub(start).Microseconds()) / 1000.0
	return dec
}

// resolveScopedCredential enforces strict origin/credential isolation (Codex P0-2):
//   - Loopback endpoints use ONLY a managed port-bound local token (or unauthenticated), NEVER cloud keys.
//   - Official vendor endpoints may use ONLY their exact host-matched vendor secret key.
//   - Custom remote endpoints may use SecretKeyCustomAPIKey ONLY if their exact origin matches the
//     frozen primary Custom endpoint; official cloud keys NEVER cross to custom origins.
func (j *OpenAICompatTurnJudge) resolveScopedCredential() ([]byte, error) {
	if config.IsLoopbackEndpoint(j.endpoint) {
		if tok, ok := config.ResolveManagedLocalTokenForURL(j.endpoint); ok {
			return tok, nil
		}
		return nil, nil
	}
	if j.secrets == nil {
		return nil, config.ErrSecretNotFound
	}
	// Exact official vendor host allowlist check.
	if vendorSlot := config.VendorFallbackSecretKeyForURL(j.endpoint); vendorSlot != "" {
		k, err := j.secrets.Get(vendorSlot)
		if err == nil && len(bytes.TrimSpace(k)) > 0 {
			return k, nil
		}
	}
	// Allow Custom key ONLY when frozen provider is Custom and exact scheme+host origin matches.
	if j.policy.Provider() == config.ProviderCustom && sameURLOrigin(j.endpoint, j.policy.Endpoint()) {
		k, err := j.secrets.Get(config.SecretKeyCustomAPIKey)
		if err == nil && len(bytes.TrimSpace(k)) > 0 {
			return k, nil
		}
	}
	return nil, config.ErrSecretNotFound
}

func (j *OpenAICompatTurnJudge) callClassifier(ctx context.Context, apiKey []byte, tc TurnContext, excerpt string, sendThinkFalse bool) (TurnDecision, int64, int64, bool) {
	doOnce := func(withThinkFalse bool) (int, []byte, error) {
		payload := map[string]any{
			"model":       j.model,
			"temperature": 0,
			"max_tokens":  48,
			"messages": []map[string]string{
				{
					"role":    "system",
					"content": `Classify user speech turn completeness. Reply ONLY JSON: {"action":"commit_user_turn|hold_for_continuation|continue_listening|interrupt_assistant|ignore_backchannel","confidence":0.0}`,
				},
				{
					"role":    "user",
					"content": fmt.Sprintf("moment=%s style=%s silence_ms=%d text=%q", tc.Moment, tc.TurnStyle, tc.SilenceDurationMS, excerpt),
				},
			},
		}
		if withThinkFalse {
			payload["think"] = false
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, j.endpoint, bytes.NewReader(body))
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if trimmed := bytes.TrimSpace(apiKey); len(trimmed) > 0 && !bytes.ContainsAny(trimmed, "\r\n") {
			req.Header.Set("Authorization", "Bearer "+string(trimmed))
		}
		resp, err := j.client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		raw, rErr := io.ReadAll(io.LimitReader(resp.Body, turnJudgeMaxRespBytes+1))
		if rErr != nil || len(raw) > turnJudgeMaxRespBytes {
			return resp.StatusCode, nil, errors.New("turn_judge: response read failed or exceeded 32 KiB cap")
		}
		return resp.StatusCode, raw, nil
	}

	status, raw, err := doOnce(sendThinkFalse)
	if err == nil && status == http.StatusBadRequest && sendThinkFalse && ctx.Err() == nil {
		// At most ONE bounded compatibility retry without think:false within same <=800ms deadline (Codex P1-8).
		status, raw, err = doOnce(false)
	}
	if err != nil || status < 200 || status >= 300 {
		return TurnDecision{}, 0, 0, false
	}

	var env struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || len(env.Choices) == 0 {
		return TurnDecision{}, 0, 0, false
	}
	content := strings.TrimSpace(env.Choices[0].Message.Content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var verdict struct {
		Action     string  `json:"action"`
		Confidence float64 `json:"confidence"`
	}
	if err := json.Unmarshal([]byte(content), &verdict); err != nil {
		return TurnDecision{}, env.Usage.PromptTokens, env.Usage.CompletionTokens, false
	}
	if math.IsNaN(verdict.Confidence) || math.IsInf(verdict.Confidence, 0) || verdict.Confidence < 0 || verdict.Confidence > 1 {
		return TurnDecision{}, env.Usage.PromptTokens, env.Usage.CompletionTokens, false
	}
	act, valid := validateTurnJudgeAction(verdict.Action, tc.Moment)
	if !valid {
		return TurnDecision{}, env.Usage.PromptTokens, env.Usage.CompletionTokens, false
	}
	dec := TurnDecision{
		Action:     act,
		Confidence: verdict.Confidence,
		ReasonCode: "fast_llm_classified",
		Source:     "fast_llm",
	}
	if act == TurnHoldForContinuation {
		dec.HoldMillis = 600
	}
	return dec, env.Usage.PromptTokens, env.Usage.CompletionTokens, true
}

func validateTurnJudgeAction(raw string, moment DialogueMoment) (TurnDecisionAction, bool) {
	act := TurnDecisionAction(strings.TrimSpace(raw))
	switch act {
	case TurnCommitUserTurn, TurnHoldForContinuation, TurnContinueListening:
		if moment == MomentBothSpeaking {
			return "", false
		}
		return act, true
	case TurnInterruptAssistant, TurnIgnoreBackchannel:
		if moment != MomentBothSpeaking {
			return "", false
		}
		return act, true
	default:
		return "", false
	}
}

func normalizeTurnJudgeEndpoint(base string) string {
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(strings.ToLower(b), "/chat/completions") {
		return b
	}
	return b + "/chat/completions"
}

func sameURLOrigin(a, b string) bool {
	ua, errA := url.Parse(strings.TrimSpace(a))
	ub, errB := url.Parse(strings.TrimSpace(b))
	if errA != nil || errB != nil || ua.Host == "" || ub.Host == "" {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}
