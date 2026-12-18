package decision

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	// DefaultClefModel is Cloudflare Workers AI's fast System One decision model.
	DefaultClefModel = "@cf/cloudflare/clef-flash"
	// ClefStandardModel is Cloudflare Workers AI's higher-capacity decision model.
	ClefStandardModel = "@cf/cloudflare/clef-2"
)

// ClefDecisionOptions configures the L1 Cloudflare Workers AI Clef adapter.
type ClefDecisionOptions struct {
	AccountID    string
	Secret       SecretFunc
	Model        string // "@cf/cloudflare/clef-flash" (default) or "@cf/cloudflare/clef-2"
	Endpoint     string // Optional full URL override strictly for httptest servers.
	Timeout      time.Duration
	HTTPClient   *http.Client
	IncludeImage bool
}

// ClefDecisionEngine implements L1 fast bounded decisions via Cloudflare Workers AI Clef.
type ClefDecisionEngine struct {
	secret       SecretFunc
	model        string
	shortModel   string
	endpoint     string
	client       *http.Client
	includeImage bool
}

func validHexAccountID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func validateWorkersAIModelSlug(model string) error {
	parts := strings.Split(strings.TrimSpace(model), "/")
	if len(parts) != 3 || (parts[0] != "@cf" && parts[0] != "@hf") {
		return errors.New("expected @cf/<org>/<model> or @hf/<org>/<model>")
	}
	for _, seg := range parts[1:] {
		if seg == "" || seg == "." || seg == ".." || len(seg) > 64 {
			return errors.New("invalid path segment")
		}
		for i := 0; i < len(seg); i++ {
			c := seg[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
				return errors.New("disallowed character in model slug")
			}
		}
	}
	return nil
}

// NewClefDecisionEngine constructs a hardened Cloudflare Clef L1 decision adapter.
func NewClefDecisionEngine(opts ClefDecisionOptions) (*ClefDecisionEngine, error) {
	if opts.Secret == nil {
		return nil, errors.New("decision: clef requires Secret provider")
	}
	model := strings.TrimSpace(opts.Model)
	if model == "" {
		model = DefaultClefModel
	}
	if err := validateWorkersAIModelSlug(model); err != nil {
		return nil, fmt.Errorf("decision: disallowed clef model %q: %w", model, err)
	}
	shortModel := strings.TrimPrefix(model, "@cf/cloudflare/")

	ep := strings.TrimSpace(opts.Endpoint)
	if ep == "" {
		acct := strings.TrimSpace(opts.AccountID)
		if !validHexAccountID(acct) {
			return nil, errors.New("decision: clef requires valid 32-hex Cloudflare AccountID")
		}
		ep = fmt.Sprintf("https://api.cloudflare.com/client/v4/accounts/%s/ai/run/%s", acct, model)
	}
	if err := ValidateDecisionEndpoint(ep); err != nil {
		return nil, err
	}
	return &ClefDecisionEngine{
		secret:       opts.Secret,
		model:        model,
		shortModel:   shortModel,
		endpoint:     ep,
		client:       newHardenedHTTPClient(opts.Timeout, opts.HTTPClient),
		includeImage: opts.IncludeImage,
	}, nil
}

func (c *ClefDecisionEngine) Name() string {
	return "l1_cloudflare_" + c.shortModel
}

func (c *ClefDecisionEngine) Capabilities() DecisionCaps {
	return DecisionCaps{
		MaxQuestions:         64,
		MaxInputItems:        16,
		SupportsImage:        c.includeImage,
		SupportsJSON:         true,
		SupportsFiles:        false,
		SupportsAudio:        false,
		RequiresInstructions: true,
		IsLocal:              false,
	}
}

type clefDecisionReq struct {
	Model     string                            `json:"model"`
	State     string                            `json:"state"`
	Images    []string                          `json:"images,omitempty"`
	Questions map[string]geminiDecisionQuestion `json:"questions"`
}

type clefDecisionResp struct {
	Success bool `json:"success"`
	Result  struct {
		Model   string                          `json:"model"`
		Answers map[string]geminiDecisionAnswer `json:"answers"`
	} `json:"result"`
	Errors []any `json:"errors"`
}

// Decide evaluates qs in a single non-autoregressive forward pass against Cloudflare Clef.
func (c *ClefDecisionEngine) Decide(ctx context.Context, obs *domain.ObservationSnapshot, qs []Question) (map[string]Answer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	caps := c.Capabilities()
	if len(qs) == 0 || len(qs) > caps.MaxQuestions {
		return nil, fmt.Errorf("decision: batch size %d out of range 1..%d", len(qs), caps.MaxQuestions)
	}

	qMap := make(map[string]geminiDecisionQuestion, len(qs))
	seen := make(map[string]struct{}, len(qs))
	for _, q := range qs {
		if err := q.Validate(); err != nil {
			return nil, err
		}
		if _, dup := seen[q.Name]; dup {
			return nil, fmt.Errorf("decision: duplicate question %q", q.Name)
		}
		seen[q.Name] = struct{}{}
		switch q.Kind {
		case KindPredicate:
			qMap[q.Name] = geminiDecisionQuestion{
				Type:         "noul",
				Instructions: q.Instructions,
			}
		case KindChoice:
			criteria := make(map[string]string, len(q.Choices))
			for _, ch := range q.Choices {
				desc := strings.TrimSpace(ch.Description)
				if desc == "" {
					desc = ch.Value
				}
				criteria[ch.Value] = desc
			}
			qMap[q.Name] = geminiDecisionQuestion{
				Type:         "choice",
				Instructions: q.Instructions,
				Criteria:     criteria,
			}
		case KindScore:
			qMap[q.Name] = geminiDecisionQuestion{
				Type:         "score",
				Instructions: q.Instructions,
				Criteria:     defaultScoreRubric(q.Levels),
			}
		default:
			return nil, fmt.Errorf("decision: unsupported kind %q", q.Kind)
		}
	}

	payload := clefDecisionReq{
		Model:     c.shortModel,
		State:     SummarizeObservation(obs),
		Questions: qMap,
	}
	if c.includeImage && obs != nil && len(obs.EncodedJPEG) > 0 && len(obs.EncodedJPEG) <= maxDecisionImageBytes {
		payload.Images = []string{"data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(obs.EncodedJPEG)}
	}

	reqBody, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	keyBytes, err := c.secret()
	if err != nil {
		return nil, fmt.Errorf("decision: load clef key: %w", err)
	}
	trimmed := bytes.TrimSpace(keyBytes)
	if len(trimmed) == 0 {
		zeroBytes(keyBytes)
		return nil, errors.New("decision: empty clef API key")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(reqBody))
	if err != nil {
		zeroBytes(keyBytes)
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+string(trimmed))
	zeroBytes(keyBytes)

	start := time.Now()
	resp, err := c.client.Do(req)
	latencyMS := float64(time.Since(start).Microseconds()) / 1000.0
	if err != nil {
		return nil, errors.New("decision: clef request failed (status=network)")
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := readBoundedBody(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &MalformedDecisionError{
			Backend: c.Name(),
			Reason:  fmt.Sprintf("HTTP %d", resp.StatusCode),
		}
	}

	var parsed clefDecisionResp
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, &MalformedDecisionError{Backend: c.Name(), Reason: "invalid JSON response"}
	}
	if !parsed.Success || len(parsed.Errors) > 0 {
		return nil, &MalformedDecisionError{Backend: c.Name(), Reason: "upstream success=false"}
	}

	out := make(map[string]Answer, len(qs))
	for _, q := range qs {
		rawAns, ok := parsed.Result.Answers[q.Name]
		if !ok {
			return nil, &MalformedDecisionError{Backend: c.Name(), Reason: fmt.Sprintf("missing answer %q", q.Name)}
		}
		ans, err := convertSystemOneAnswer(c.Name(), q, rawAns.Noul, rawAns.Choice, rawAns.Score, rawAns.Probabilities, rawAns.Confidence, rawAns.Refusal, latencyMS)
		if err != nil {
			return nil, err
		}
		out[q.Name] = ans
	}
	return out, nil
}
