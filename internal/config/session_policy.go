package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ports"
)

var (
	// ErrInvalidSessionPolicy reports an invalid or incomplete immutable SessionPolicy construction.
	ErrInvalidSessionPolicy = errors.New("config: invalid session policy")
)

// SessionPolicy is an immutable authorization snapshot frozen at session start (Codex P0-12).
// Active sessions read ONLY from their frozen SessionPolicy — never from mutable Config —
// so modifying provider/endpoint/key/display settings while a session is live can NEVER route
// an old secret to a new endpoint or silently expand screen sharing without explicit re-consent.
type SessionPolicy struct {
	sessionID                    string
	epoch                        uint64
	createdAt                    time.Time
	provider                     ProviderID
	region                       QwenRegion
	model                        string
	endpoint                     string
	customProtocol               CustomProtocol
	disableThinking              bool
	reasoningEffort              string
	workspaceID                  string
	secretKey                    SecretKey
	decisionStrategy             DecisionStrategy
	decisionBackend              DecisionBackend
	decisionVerifyMode           VerifyMode
	decisionModel                string
	decisionEndpoint             string
	decisionSecretKey            SecretKey
	decisionFallbackKey          SecretKey
	grounding                    GroundingConfig
	speech                       SpeechConfig
	plannerEnabled               bool
	plannerProtocol              CustomProtocol
	plannerBaseURL               string
	plannerModel                 string
	shareMode                    domain.ShareMode
	authorizedDisplayIDs         []string
	includeSecondaryTile         bool
	micAllowed                   bool
	handsFreeAllowed             bool
	preRollMillis                int
	enableExperimentalEchoFilter bool
	turnStyle                    TurnStyle
	enableFastTurnJudge          bool
	turnJudgeEndpoint            string
	turnJudgeModel               string
	idleSleepSeconds             int
	idleTimeoutMinutes           int
	protectTerminals             bool
	extraBlockedKeywords         []string
	maxJPEGBytes                 int
	maxSessionDuration           time.Duration
	softCostWarningUSD           float64
	hardCostLimitUSD             float64
	policyHash                   string
}

// SessionPolicyInput carries the validated Config plus session-start bindings (pinned display, mic grant).
type SessionPolicyInput struct {
	Config          Config
	SessionID       string
	Epoch           uint64
	PinnedDisplayID string // Required when ShareMode == SharePinnedDisplay.
	MicAllowed      bool
	CreatedAt       time.Time
}

// BuildSessionPolicy freezes a validated Config and runtime bindings into an immutable SessionPolicy.
func BuildSessionPolicy(in SessionPolicyInput) (SessionPolicy, error) {
	if err := in.Config.Validate(); err != nil {
		return SessionPolicy{}, fmt.Errorf("%w: %v", ErrInvalidSessionPolicy, err)
	}
	sid := strings.TrimSpace(in.SessionID)
	if sid == "" {
		return SessionPolicy{}, fmt.Errorf("%w: session_id is required", ErrInvalidSessionPolicy)
	}
	if in.Epoch == 0 {
		return SessionPolicy{}, fmt.Errorf("%w: epoch must be > 0", ErrInvalidSessionPolicy)
	}
	endpoint, err := ResolveVerifiedEndpoint(in.Config.Provider)
	if err != nil {
		return SessionPolicy{}, fmt.Errorf("%w: %v", ErrInvalidSessionPolicy, err)
	}

	mode := in.Config.Share.DefaultShareMode
	var authDisplays []string
	includeSecondary := in.Config.Share.IncludeSecondaryTile

	switch mode {
	case domain.ShareDisabled:
		authDisplays = nil
		includeSecondary = false
	case domain.SharePinnedDisplay:
		pinned := strings.TrimSpace(in.PinnedDisplayID)
		if pinned == "" {
			return SessionPolicy{}, fmt.Errorf("%w: SharePinnedDisplay requires a non-empty PinnedDisplayID", ErrInvalidSessionPolicy)
		}
		authDisplays = []string{pinned}
		includeSecondary = false
	case domain.ShareFollowActive:
		// nil means follow active display unrestricted; explicit non-empty slice pins allowed subset.
		if in.Config.Share.AuthorizedDisplayIDs != nil {
			authDisplays = normalizeUniqueIDs(in.Config.Share.AuthorizedDisplayIDs)
			if len(authDisplays) == 0 {
				return SessionPolicy{}, fmt.Errorf("%w: explicit empty AuthorizedDisplayIDs under ShareFollowActive", ErrInvalidSessionPolicy)
			}
		}
	case domain.ShareExplicitDisplays:
		authDisplays = normalizeUniqueIDs(in.Config.Share.AuthorizedDisplayIDs)
		if len(authDisplays) == 0 {
			return SessionPolicy{}, fmt.Errorf("%w: ShareExplicitDisplays requires at least one display ID", ErrInvalidSessionPolicy)
		}
	default:
		return SessionPolicy{}, fmt.Errorf("%w: unsupported share mode %d", ErrInvalidSessionPolicy, mode)
	}

	extraKW := normalizeKeywords(in.Config.Privacy.ExtraBlockedKeywords)
	createdAt := in.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now()
	}

	micGranted := in.MicAllowed && in.Config.Audio.MicEnabled
	p := SessionPolicy{
		sessionID:                    sid,
		epoch:                        in.Epoch,
		createdAt:                    createdAt,
		provider:                     in.Config.Provider.Active,
		region:                       in.Config.Provider.QwenRegion,
		model:                        in.Config.Provider.ActiveModel(),
		endpoint:                     endpoint,
		customProtocol:               in.Config.Provider.EffectiveCustomProtocol(),
		disableThinking:              in.Config.Provider.DisableThinking,
		reasoningEffort:              strings.TrimSpace(in.Config.Provider.ReasoningEffort),
		workspaceID:                  strings.TrimSpace(in.Config.Provider.WorkspaceID),
		secretKey:                    in.Config.Provider.ActiveSecretKey(),
		decisionStrategy:             in.Config.Decision.EffectiveStrategy(),
		decisionBackend:              in.Config.Decision.EffectiveBackend(),
		decisionVerifyMode:           in.Config.Decision.EffectiveVerifyMode(),
		decisionModel:                in.Config.Decision.ActiveModel(),
		decisionEndpoint:             effectiveDecisionEndpoint(in.Config.Decision),
		decisionSecretKey:            in.Config.Decision.ActiveSecretKey(),
		decisionFallbackKey:          FallbackSecretKeyForDecision(in.Config.Decision),
		grounding:                    in.Config.Grounding,
		speech:                       in.Config.Speech,
		plannerEnabled:               in.Config.Planner.Enabled,
		plannerProtocol:              in.Config.Planner.EffectiveProtocol(),
		plannerBaseURL:               strings.TrimSpace(in.Config.Planner.BaseURL),
		plannerModel:                 strings.TrimSpace(in.Config.Planner.Model),
		shareMode:                    mode,
		authorizedDisplayIDs:         authDisplays,
		includeSecondaryTile:         includeSecondary,
		micAllowed:                   micGranted,
		handsFreeAllowed:             micGranted && in.Config.Audio.HandsFreeEnabled,
		preRollMillis:                in.Config.Audio.EffectivePreRollMillis(),
		enableExperimentalEchoFilter: in.Config.Audio.EnableExperimentalEchoFilter,
		turnStyle:                    in.Config.Audio.EffectiveTurnStyle(),
		enableFastTurnJudge:          in.Config.Audio.EnableFastTurnJudge,
		turnJudgeEndpoint:            strings.TrimSpace(in.Config.Audio.TurnJudgeEndpoint),
		turnJudgeModel:               strings.TrimSpace(in.Config.Audio.TurnJudgeModel),
		idleSleepSeconds:             in.Config.Budget.EffectiveIdleSleepSeconds(),
		idleTimeoutMinutes:           in.Config.Budget.EffectiveIdleTimeoutMinutes(),
		protectTerminals:             in.Config.Privacy.ProtectTerminals,
		extraBlockedKeywords:         extraKW,
		maxJPEGBytes:                 in.Config.Privacy.MaxJPEGBytes,
		maxSessionDuration:           time.Duration(in.Config.Budget.MaxSessionMinutes) * time.Minute,
		softCostWarningUSD:           in.Config.Budget.SoftCostWarningUSD,
		hardCostLimitUSD:             in.Config.Budget.HardCostLimitUSD,
	}
	p.policyHash = computePolicyHash(p)
	return p, nil
}

func (p SessionPolicy) SessionID() string              { return p.sessionID }
func (p SessionPolicy) Epoch() uint64                  { return p.epoch }
func (p SessionPolicy) CreatedAt() time.Time           { return p.createdAt }
func (p SessionPolicy) Provider() ProviderID           { return p.provider }
func (p SessionPolicy) Region() QwenRegion             { return p.region }
func (p SessionPolicy) Model() string                  { return p.model }
func (p SessionPolicy) Endpoint() string               { return p.endpoint }
func (p SessionPolicy) CustomProtocol() CustomProtocol { return p.customProtocol }
func (p SessionPolicy) DisableThinking() bool          { return p.disableThinking }
func (p SessionPolicy) ReasoningEffort() string        { return p.reasoningEffort }
func (p SessionPolicy) DecisionVerifyMode() VerifyMode { return p.decisionVerifyMode }
func (p SessionPolicy) Grounding() GroundingConfig     { return p.grounding }
func (p SessionPolicy) Speech() SpeechConfig           { return p.speech }
func (p SessionPolicy) CustomAPIKeyOptional() bool {
	return p.provider == ProviderCustom && IsLoopbackEndpoint(p.endpoint)
}
func (p SessionPolicy) WorkspaceID() string                  { return p.workspaceID }
func (p SessionPolicy) SecretKey() SecretKey                 { return p.secretKey }
func (p SessionPolicy) DecisionStrategy() DecisionStrategy   { return p.decisionStrategy }
func (p SessionPolicy) DecisionBackend() DecisionBackend     { return p.decisionBackend }
func (p SessionPolicy) DecisionModel() string                { return p.decisionModel }
func (p SessionPolicy) DecisionSecretKey() SecretKey         { return p.decisionSecretKey }
func (p SessionPolicy) DecisionFallbackSecretKey() SecretKey { return p.decisionFallbackKey }
func (p SessionPolicy) PlannerEnabled() bool                 { return p.plannerEnabled }
func (p SessionPolicy) PlannerProtocol() CustomProtocol      { return p.plannerProtocol }
func (p SessionPolicy) PlannerBaseURL() string               { return p.plannerBaseURL }
func (p SessionPolicy) PlannerModel() string                 { return p.plannerModel }
func (p SessionPolicy) ShareMode() domain.ShareMode          { return p.shareMode }
func (p SessionPolicy) IncludeSecondaryTile() bool           { return p.includeSecondaryTile }
func (p SessionPolicy) MicAllowed() bool                     { return p.micAllowed }
func (p SessionPolicy) HandsFreeAllowed() bool               { return p.handsFreeAllowed }
func (p SessionPolicy) PreRollMillis() int                   { return p.preRollMillis }
func (p SessionPolicy) EnableExperimentalEchoFilter() bool   { return p.enableExperimentalEchoFilter }
func (p SessionPolicy) TurnStyle() TurnStyle                 { return p.turnStyle }
func (p SessionPolicy) EnableFastTurnJudge() bool            { return p.enableFastTurnJudge }
func (p SessionPolicy) TurnJudgeEndpoint() string            { return p.turnJudgeEndpoint }
func (p SessionPolicy) TurnJudgeModel() string               { return p.turnJudgeModel }
func (p SessionPolicy) IdleSleepSeconds() int                { return p.idleSleepSeconds }
func (p SessionPolicy) IdleTimeoutMinutes() int              { return p.idleTimeoutMinutes }
func (p SessionPolicy) ProtectTerminals() bool               { return p.protectTerminals }
func (p SessionPolicy) MaxJPEGBytes() int                    { return p.maxJPEGBytes }
func (p SessionPolicy) MaxSessionDuration() time.Duration    { return p.maxSessionDuration }
func (p SessionPolicy) SoftCostWarningUSD() float64          { return p.softCostWarningUSD }
func (p SessionPolicy) HardCostLimitUSD() float64            { return p.hardCostLimitUSD }
func (p SessionPolicy) PolicyHash() string                   { return p.policyHash }
func (p SessionPolicy) ScreenSharingAllowed() bool           { return p.shareMode != domain.ShareDisabled }

// WithEpoch derives a new immutable SessionPolicy advancing monotonically to nextEpoch
// without altering any authorized privacy, provider, or display-sharing boundaries.
func (p SessionPolicy) WithEpoch(nextEpoch uint64) (SessionPolicy, error) {
	if nextEpoch <= p.epoch {
		return SessionPolicy{}, fmt.Errorf("%w: next epoch %d must exceed frozen epoch %d", ErrInvalidSessionPolicy, nextEpoch, p.epoch)
	}
	next := p
	next.epoch = nextEpoch
	next.authorizedDisplayIDs = p.AuthorizedDisplayIDs()
	next.extraBlockedKeywords = p.ExtraBlockedKeywords()
	return next, nil
}

// AuthorizedDisplayIDs returns a defensive clone so callers cannot mutate frozen display bounds.
func (p SessionPolicy) AuthorizedDisplayIDs() []string {
	if p.authorizedDisplayIDs == nil {
		return nil
	}
	return slices.Clone(p.authorizedDisplayIDs)
}

// ExtraBlockedKeywords returns a defensive clone of user-added sensitive keywords.
func (p SessionPolicy) ExtraBlockedKeywords() []string {
	return slices.Clone(p.extraBlockedKeywords)
}

// CaptureRequest builds a strictly policy-bounded CaptureRequest pinned to the policy's frozen epoch.
func (p SessionPolicy) CaptureRequest(maxLongEdgePx int) ports.CaptureRequest {
	return ports.CaptureRequest{
		SessionID:            p.sessionID,
		Epoch:                p.epoch,
		ShareMode:            p.shareMode,
		AuthorizedDisplayIDs: p.AuthorizedDisplayIDs(),
		IncludeSecondaryTile: p.includeSecondaryTile,
		MaxLongEdgePx:        maxLongEdgePx,
		MaxEncodedBytes:      p.maxJPEGBytes,
	}
}

// RequiresReauthorization compares two frozen SessionPolicy snapshots and reports whether
// any security-sensitive boundary changed (requiring active session revocation & fresh consent).
func (p SessionPolicy) RequiresReauthorization(next SessionPolicy) (bool, []string) {
	var diffs []string
	if p.provider != next.provider {
		diffs = append(diffs, "provider")
	}
	if p.region != next.region {
		diffs = append(diffs, "region")
	}
	if p.model != next.model {
		diffs = append(diffs, "model")
	}
	if p.endpoint != next.endpoint {
		diffs = append(diffs, "endpoint")
	}
	if p.provider == ProviderCustom && p.customProtocol != next.customProtocol {
		diffs = append(diffs, "custom_protocol")
	}
	if p.workspaceID != next.workspaceID {
		diffs = append(diffs, "workspace_id")
	}
	if p.secretKey != next.secretKey {
		diffs = append(diffs, "secret_key")
	}
	if p.decisionStrategy != next.decisionStrategy || p.decisionBackend != next.decisionBackend || p.decisionModel != next.decisionModel || p.decisionEndpoint != next.decisionEndpoint {
		diffs = append(diffs, "decision_model")
	}
	if p.speech != next.speech {
		diffs = append(diffs, "speech_model")
	}
	if p.grounding != next.grounding {
		diffs = append(diffs, "grounding_model")
	}
	if p.plannerEnabled != next.plannerEnabled || (p.plannerEnabled && (p.plannerProtocol != next.plannerProtocol || p.plannerBaseURL != next.plannerBaseURL || p.plannerModel != next.plannerModel)) {
		diffs = append(diffs, "planner_model")
	}
	if p.shareMode != next.shareMode {
		diffs = append(diffs, "share_mode")
	}
	if !equalStringSlicesNilAware(p.authorizedDisplayIDs, next.authorizedDisplayIDs) {
		diffs = append(diffs, "authorized_displays")
	}
	if p.includeSecondaryTile != next.includeSecondaryTile {
		diffs = append(diffs, "include_secondary_tile")
	}
	if p.micAllowed != next.micAllowed {
		diffs = append(diffs, "mic_allowed")
	}
	if p.handsFreeAllowed != next.handsFreeAllowed {
		diffs = append(diffs, "hands_free_allowed")
	}
	if p.enableFastTurnJudge != next.enableFastTurnJudge ||
		(next.enableFastTurnJudge && (p.turnJudgeEndpoint != next.turnJudgeEndpoint || p.turnJudgeModel != next.turnJudgeModel)) {
		diffs = append(diffs, "turn_judge")
	}
	if p.protectTerminals != next.protectTerminals || !slices.Equal(p.extraBlockedKeywords, next.extraBlockedKeywords) {
		diffs = append(diffs, "privacy_rules")
	}
	return len(diffs) > 0, diffs
}

func effectiveDecisionEndpoint(d DecisionConfig) string {
	switch d.EffectiveBackend() {
	case DecisionBackendStructured:
		if u := strings.TrimSpace(d.StructuredURL); u != "" {
			return u
		}
		return DefaultDecisionStructuredURL
	case DecisionBackendOpenAI:
		if u := strings.TrimSpace(d.OpenAIURL); u != "" {
			return u
		}
		return DefaultDecisionOpenAIURL
	case DecisionBackendJev:
		if u := strings.TrimSpace(d.JevURL); u != "" {
			return u
		}
		return DefaultDecisionJevURL
	case DecisionBackendClef:
		return strings.TrimSpace(d.ClefAccountID)
	default:
		return ""
	}
}

func normalizeUniqueIDs(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

func normalizeKeywords(kws []string) []string {
	seen := make(map[string]struct{}, len(kws))
	out := make([]string, 0, len(kws))
	for _, kw := range kws {
		kw = strings.ToLower(strings.TrimSpace(kw))
		if kw == "" {
			continue
		}
		if _, dup := seen[kw]; dup {
			continue
		}
		seen[kw] = struct{}{}
		out = append(out, kw)
	}
	slices.Sort(out)
	return out
}

func equalStringSlicesNilAware(a, b []string) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return slices.Equal(a, b)
}

func computePolicyHash(p SessionPolicy) string {
	h := sha256.New()
	writeStr := func(k, v string) {
		_, _ = fmt.Fprintf(h, "%d:%s=%d:%s\n", len(k), k, len(v), v)
	}
	writeSlice := func(k string, items []string) {
		if items == nil {
			_, _ = fmt.Fprintf(h, "%d:%s=-1\n", len(k), k)
			return
		}
		_, _ = fmt.Fprintf(h, "%d:%s=%d\n", len(k), k, len(items))
		for _, item := range items {
			_, _ = fmt.Fprintf(h, "  %d:%s\n", len(item), item)
		}
	}
	writeStr("provider", string(p.provider))
	writeStr("region", string(p.region))
	writeStr("model", p.model)
	writeStr("endpoint", p.endpoint)
	if p.provider == ProviderCustom {
		writeStr("custom_protocol", string(p.customProtocol))
	}
	writeStr("workspace", p.workspaceID)
	writeStr("secret_key", string(p.secretKey))
	writeStr("decision_strategy", string(p.decisionStrategy))
	writeStr("decision_backend", string(p.decisionBackend))
	writeStr("decision_model", p.decisionModel)
	writeStr("planner_enabled", fmt.Sprintf("%t", p.plannerEnabled))
	if p.plannerEnabled {
		writeStr("planner_protocol", string(p.plannerProtocol))
		writeStr("planner_base_url", p.plannerBaseURL)
		writeStr("planner_model", p.plannerModel)
	}
	writeStr("share_mode", fmt.Sprintf("%d", p.shareMode))
	writeSlice("displays", p.authorizedDisplayIDs)
	writeStr("secondary", fmt.Sprintf("%t", p.includeSecondaryTile))
	writeStr("mic", fmt.Sprintf("%t", p.micAllowed))
	writeStr("hands_free", fmt.Sprintf("%t", p.handsFreeAllowed))
	writeStr("pre_roll_ms", fmt.Sprintf("%d", p.preRollMillis))
	writeStr("exp_echo_filter", fmt.Sprintf("%t", p.enableExperimentalEchoFilter))
	writeStr("turn_style", string(p.turnStyle))
	writeStr("fast_turn_judge", fmt.Sprintf("%t", p.enableFastTurnJudge))
	if p.enableFastTurnJudge {
		writeStr("turn_judge_endpoint", p.turnJudgeEndpoint)
		writeStr("turn_judge_model", p.turnJudgeModel)
	}
	writeStr("idle_sleep_s", fmt.Sprintf("%d", p.idleSleepSeconds))
	writeStr("idle_timeout_m", fmt.Sprintf("%d", p.idleTimeoutMinutes))
	writeStr("protect_terminals", fmt.Sprintf("%t", p.protectTerminals))
	writeSlice("extra_kw", p.extraBlockedKeywords)
	writeStr("max_jpeg", fmt.Sprintf("%d", p.maxJPEGBytes))
	writeStr("max_session_dur", p.maxSessionDuration.String())
	writeStr("soft_cost_usd", fmt.Sprintf("%.6f", p.softCostWarningUSD))
	writeStr("hard_cost_usd", fmt.Sprintf("%.6f", p.hardCostLimitUSD))
	return hex.EncodeToString(h.Sum(nil))
}
