package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	customprov "github.com/web-casa/divemakeup/internal/adapters/realtime/custom"
	"github.com/web-casa/divemakeup/internal/adapters/realtime/gemini"
	mockprov "github.com/web-casa/divemakeup/internal/adapters/realtime/mock"
	openaiprov "github.com/web-casa/divemakeup/internal/adapters/realtime/openai"
	"github.com/web-casa/divemakeup/internal/adapters/realtime/qwen"
	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/decision"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
	"github.com/web-casa/divemakeup/internal/engine/tutor"
	"github.com/web-casa/divemakeup/internal/media"
	"github.com/web-casa/divemakeup/internal/media/speech"
	"github.com/web-casa/divemakeup/internal/platform/observe"
	"github.com/web-casa/divemakeup/internal/ports"
	"github.com/web-casa/divemakeup/internal/privacy"
)

var (
	// ErrReauthInProgress rejects concurrent session starts or config saves while a session
	// transition (start or sensitive-settings reauthorization teardown) is in progress (Pi P1-2, P1-3).
	ErrReauthInProgress = errors.New("session: lifecycle transition or reauthorization in progress")

	// ErrPTTLeaseConflict reports a second PTT source attempting capture while another source owns the lease.
	ErrPTTLeaseConflict = errors.New("session: another push-to-talk source currently holds the mic lease")

	// ErrSessionNotActive reports an attempt to record or submit a turn with no active session.
	ErrSessionNotActive = errors.New("session: no active tutor session")

	// ErrPTTBlockedSafety reports a PTT start or commit blocked fail-closed by permissions, timeout, safety pause, or budget.
	ErrPTTBlockedSafety = errors.New("session: push-to-talk blocked by safety, timeout, permission, or budget gate")
)

// PTTSource identifies the exclusive owner of an active push-to-talk microphone lease (Pi P1-2, ZCode P1-2).
type PTTSource string

const (
	PTTSourceNone         PTTSource = ""
	PTTSourceLiveBar      PTTSource = "livebar_hold"
	PTTSourceGlobalToggle PTTSource = "global_toggle"
	PTTSourceAny          PTTSource = "any" // Used strictly by authoritative Stop/Safety abort paths.
)

// PTTLease models single-owner microphone capture ownership with frozen watchdog duration.
type PTTLease struct {
	Active      bool
	Source      PTTSource
	SessionID   string
	Epoch       uint64
	Token       uint64
	MaxDuration time.Duration
	StartedAt   time.Time
}

// DetailedObserver captures physical frames while reporting OS exclusion and self-pollution state
// to drive ExclusionHealthMachine cleanly across both production and marker-probe modes (Pi P0-1).
type DetailedObserver interface {
	CaptureDetailed(ctx context.Context, req ports.CaptureRequest) (observe.CaptureOutcome, error)
	DisplayRevision() uint64
	Close() error
}

// MicCaptureHandle abstracts read-only microphone capture so SessionCore tests deterministically
// without host audio hardware. Start binds capture-time SessionID and Epoch provenance directly
// onto every emitted tutor.AudioFrame (Pi P1-1).
type MicCaptureHandle interface {
	Start(sessionID string, epoch uint64) error
	StopAndCommit() ([]tutor.AudioFrame, error)
	Abort()
	Close() error
}

// PermissionInspector queries M1-only permissions (Screen Recording + optional Mic) without MyGo coupling.
type PermissionInspector interface {
	CheckAll() (control.PermissionSnapshot, error)
}

// ProviderBuilder constructs a realtime.Provider for a frozen SessionPolicy.
type ProviderBuilder func(policy config.SessionPolicy, secrets config.SecretReader, budget *control.SessionBudget) (realtime.Provider, error)

// SessionCoreCallbacks bridges pure-Go SessionCore state transitions onto UI dispatchers or tests.
type SessionCoreCallbacks struct {
	OnIssue           func(iss control.Issue)
	OnIssueCleared    func()
	OnPhaseChanged    func(phase control.SessionPhase, epoch uint64)
	OnPTTChanged      func(active bool, source PTTSource)
	OnTranscriptDelta func(epoch uint64, turnID, text string)
	OnTranscriptDone  func(epoch uint64, turnID, text string)
	OnSandboxVerified func(res tutor.SandboxResult)
}

// SessionCoreOptions configures the pure-Go, zero-MyGo M1 Tutor session orchestrator.
type SessionCoreOptions struct {
	ConfigStore     *config.Store
	OnboardingStore *config.OnboardingStore
	Secrets         config.SecretStore
	Observer        DetailedObserver
	Mic             MicCaptureHandle
	Audio           tutor.AudioSink
	PlaybackClock   *media.PlaybackClock
	Permissions     PermissionInspector
	ProviderBuilder ProviderBuilder
	OverlayManager  *OverlayManager
	Epochs          *domain.EpochController
	State           *control.StateMachine
	ExclusionHealth *privacy.ExclusionHealthMachine
	Logger          *slog.Logger
	HostOS          string // Defaults to runtime.GOOS; injectable for cross-OS unit tests.
	MarkerEnabled   bool
	Callbacks       SessionCoreCallbacks
	NowFn           func() time.Time
}

// SessionCore encapsulates ALL pure-Go M1 session orchestration (Zero-MyGo dependencies):
//   - Full lifecycle transition gate serializing StartLiveSession / StartSandboxSession / SaveConfig / SaveAPIKey
//   - Single-owner PTTLease + atomic hard-duration CommitPTT check & abort-only Global Toggle watchdog
//   - Production ExclusionHealth closed loop via DetailedObserver
//   - Multi-display topology disappearance fail-closed stop + re-verification + non-blocking async close
//   - Onboarding state machine + bounded TCC restart + rollback-safe persistence + 3 offline sandboxes
//   - Optional hands-free EnergyVAD + EchoGate processing loop
type SessionCore struct {
	cfgStore    *config.Store
	onbStore    *config.OnboardingStore
	secrets     config.SecretStore
	observer    DetailedObserver
	mic         MicCaptureHandle
	audio       tutor.AudioSink
	clock       *media.PlaybackClock
	echoGate    *media.EchoGate
	permissions PermissionInspector
	buildProv   ProviderBuilder
	overlays    *OverlayManager
	epochs      *domain.EpochController
	state       *control.StateMachine
	exclHealth  *privacy.ExclusionHealthMachine
	logger      *slog.Logger
	hostOS      string
	markerOn    bool
	cb          SessionCoreCallbacks
	nowFn       func() time.Time

	// opMu + transitioning serialize ALL session lifecycle mutations (Start/Reauth/SaveConfig/SaveAPIKey)
	// so concurrent starts or saves can NEVER leak dual providers or start with stale authorization (Pi P1-2).
	opMu            sync.Mutex
	transitioning   bool
	cfg             config.Config
	decisionRouter  *decision.Router
	onboarding      *control.OnboardingMachine
	activeEngine    *tutor.TutorEngine
	activePolicy    *config.SessionPolicy
	activeSandboxID string
	liveDisplays    []tutor.OverlayGeometry
	sessionSeq      atomic.Uint64
	replayVisible   atomic.Bool
	closed          bool
	closeWg         sync.WaitGroup

	pttMu          sync.Mutex
	pttLease       PTTLease
	pttTokenSeq    uint64
	pttWatchdog    *time.Timer
	pttWatchdogSeq uint64

	hfMu     sync.Mutex
	hfFrames []tutor.AudioFrame
	hfEpoch  uint64
}

// DefaultProviderBuilder constructs the verified read-only provider (mock, qwen, gemini, openai, or custom).
func DefaultProviderBuilder(policy config.SessionPolicy, secrets config.SecretReader, budget *control.SessionBudget) (realtime.Provider, error) {
	switch policy.Provider() {
	case config.ProviderMock:
		return mockprov.NewProvider(mockprov.Options{}), nil
	case config.ProviderQwen:
		if secrets == nil {
			return nil, config.ErrSecretStoreUnsupported
		}
		return qwen.NewProvider(qwen.Options{
			Secrets: secrets,
			Budget:  budget,
		})
	case config.ProviderGemini:
		if secrets == nil {
			return nil, config.ErrSecretStoreUnsupported
		}
		return gemini.NewProvider(gemini.Options{
			Secrets: secrets,
			Budget:  budget,
		})
	case config.ProviderOpenAI:
		if secrets == nil {
			return nil, config.ErrSecretStoreUnsupported
		}
		return openaiprov.NewProvider(openaiprov.Options{
			Secrets: secrets,
			Budget:  budget,
		})
	case config.ProviderCustom:
		if secrets == nil {
			if policy.CustomAPIKeyOptional() {
				secrets = config.NewMemorySecretStore()
			} else {
				return nil, config.ErrSecretStoreUnsupported
			}
		}
		spCfg := policy.Speech()
		customHost := normalizedHostFromURL(policy.Endpoint())
		var sttClient speech.Transcriber
		if spCfg.CanTranscribeAudio() {
			sttHost := normalizedHostFromURL(spCfg.STTBaseURL)
			if c, err := speech.NewSTTClient(speech.STTConfig{
				BaseURL: spCfg.STTBaseURL,
				Model:   spCfg.STTModel,
				APIKeyFunc: func() ([]byte, error) {
					var fallbacks []config.SecretKey
					if vf := config.VendorFallbackSecretKeyForURL(spCfg.STTBaseURL); vf != "" {
						fallbacks = append(fallbacks, vf)
					}
					// Pi P1-2: ONLY reuse Custom primary key if host strictly matches (never leak cross-vendor keys!).
					if customHost != "" && sttHost == customHost {
						fallbacks = append(fallbacks, config.SecretKeyCustomAPIKey)
					}
					k, _, err := config.ResolveSecretWithFallback(secrets, config.SecretKeySTTAPIKey, fallbacks...)
					return k, err
				},
			}); err == nil {
				sttClient = c
			}
		}
		var ttsClient *speech.TTSClient
		if spCfg.TTSEnabled && spCfg.EffectiveTTSProvider() != config.SpeechTTSNone && strings.TrimSpace(spCfg.TTSBaseURL) != "" {
			ttsHost := normalizedHostFromURL(spCfg.TTSBaseURL)
			if c, err := speech.NewTTSClient(speech.TTSConfig{
				BaseURL: spCfg.TTSBaseURL,
				Model:   spCfg.TTSModel,
				Voice:   spCfg.TTSVoice,
				Speed:   spCfg.TTSSpeed,
				APIKeyFunc: func() ([]byte, error) {
					var fallbacks []config.SecretKey
					if vf := config.VendorFallbackSecretKeyForURL(spCfg.TTSBaseURL); vf != "" {
						fallbacks = append(fallbacks, vf)
					}
					// Pi P1-2: ONLY reuse Custom primary key if host strictly matches.
					if customHost != "" && ttsHost == customHost {
						fallbacks = append(fallbacks, config.SecretKeyCustomAPIKey)
					}
					k, _, err := config.ResolveSecretWithFallback(secrets, config.SecretKeyTTSAPIKey, fallbacks...)
					return k, err
				},
			}); err == nil {
				ttsClient = c
			}
		}
		if fb := config.VendorFallbackSecretKeyForURL(policy.Endpoint()); fb != "" {
			secrets = customPrimarySecretReader{base: secrets, fallback: fb}
		}
		return customprov.NewProvider(customprov.Options{
			Secrets:         secrets,
			Budget:          budget,
			DisableThinking: policy.DisableThinking(),
			ReasoningEffort: policy.ReasoningEffort(),
			STT:             sttClient,
			TTS:             ttsClient,
		})
	default:
		return nil, fmt.Errorf("session: unsupported provider %q", policy.Provider())
	}
}

type customPrimarySecretReader struct {
	base     config.SecretReader
	fallback config.SecretKey
}

func (r customPrimarySecretReader) Get(key config.SecretKey) ([]byte, error) {
	if key == config.SecretKeyCustomAPIKey && r.fallback != "" {
		k, _, err := config.ResolveSecretWithFallback(r.base, key, r.fallback)
		return k, err
	}
	return r.base.Get(key)
}

func (r customPrimarySecretReader) Has(key config.SecretKey) (bool, error) {
	if key == config.SecretKeyCustomAPIKey && r.fallback != "" {
		ok, _, err := config.HasSecretWithFallback(r.base, key, r.fallback)
		return ok, err
	}
	return r.base.Has(key)
}

type probeSecretReader struct {
	base       config.SecretReader
	overlay    map[config.SecretKey][]byte
	blockedKey config.SecretKey
}

func (p *probeSecretReader) Get(key config.SecretKey) ([]byte, error) {
	if raw, ok := p.overlay[key]; ok {
		return bytes.Clone(raw), nil
	}
	if p.blockedKey != "" && key == p.blockedKey {
		return nil, config.ErrSecretNotFound
	}
	if p.base == nil {
		return nil, config.ErrSecretNotFound
	}
	return p.base.Get(key)
}

func (p *probeSecretReader) Has(key config.SecretKey) (bool, error) {
	if raw, ok := p.overlay[key]; ok {
		return len(raw) > 0, nil
	}
	if p.blockedKey != "" && key == p.blockedKey {
		return false, nil
	}
	if p.base == nil {
		return false, nil
	}
	return p.base.Has(key)
}

func (p *probeSecretReader) zero() {
	for k, v := range p.overlay {
		config.ZeroBytes(v)
		delete(p.overlay, k)
	}
}

// NewSessionCore builds a ready pure-Go SessionCore from opts.
func NewSessionCore(opts SessionCoreOptions) *SessionCore {
	nowFn := opts.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	hostOS := strings.TrimSpace(opts.HostOS)
	if hostOS == "" {
		hostOS = runtime.GOOS
	}
	epochs := opts.Epochs
	if epochs == nil {
		epochs = domain.NewEpochController()
	}
	initialEpoch := epochs.Current()
	sm := opts.State
	if sm == nil {
		sm = control.NewStateMachine(initialEpoch)
	}
	overlays := opts.OverlayManager
	if overlays == nil {
		overlays = NewOverlayManager(initialEpoch, opts.MarkerEnabled)
	}
	exclHealth := opts.ExclusionHealth
	if exclHealth == nil {
		exclHealth = privacy.NewExclusionHealthMachine(nowFn)
	}
	buildProv := opts.ProviderBuilder
	if buildProv == nil {
		buildProv = DefaultProviderBuilder
	}

	cfg := config.DefaultConfig()
	if opts.ConfigStore != nil {
		if res, err := opts.ConfigStore.Load(); err == nil {
			cfg = res.Config
		} else {
			logger.Warn("config load failed, falling back to safe defaults", "err", err)
		}
	}

	onbState := control.DefaultOnboardingState()
	if opts.OnboardingStore != nil {
		if loaded, _, err := opts.OnboardingStore.Load(); err == nil {
			onbState = loaded
		} else {
			logger.Warn("onboarding store load failed, using default state", "err", err)
		}
	}
	onb := control.NewOnboardingMachine(onbState, nowFn)

	clk := opts.PlaybackClock
	if clk == nil {
		clk = media.NewPlaybackClock(initialEpoch, media.DefaultMixerLatency, media.DefaultEchoTailSuppression, nowFn)
	}
	gateCfg := media.DefaultEchoGateConfig()
	gateCfg.Route = toMediaRoute(cfg.Audio.OutputRoute)
	gate := media.NewEchoGate(initialEpoch, clk, gateCfg)

	sc := &SessionCore{
		cfgStore:    opts.ConfigStore,
		onbStore:    opts.OnboardingStore,
		secrets:     opts.Secrets,
		observer:    opts.Observer,
		mic:         opts.Mic,
		audio:       opts.Audio,
		clock:       clk,
		echoGate:    gate,
		permissions: opts.Permissions,
		buildProv:   buildProv,
		overlays:    overlays,
		epochs:      epochs,
		state:       sm,
		exclHealth:  exclHealth,
		logger:      logger,
		hostOS:      hostOS,
		markerOn:    opts.MarkerEnabled,
		cb:          opts.Callbacks,
		nowFn:       nowFn,
		cfg:         cfg,
		onboarding:  onb,
	}
	sc.applyRuntimePreferences(cfg)
	sc.rebuildDecisionRouterLocked()
	return sc
}

// ActiveDecisionRouter returns the live L0/L1 tiered decision router synchronized with Config & SecretStore.
func (c *SessionCore) ActiveDecisionRouter() *decision.Router {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if c.decisionRouter == nil {
		c.rebuildDecisionRouterLocked()
	}
	return c.decisionRouter
}

func (c *SessionCore) rebuildDecisionRouterLocked() {
	router, err := BuildDecisionRouter(c.cfg.Decision, c.secrets)
	if err != nil {
		c.logger.Warn("decision router fell back to L0 local heuristics", "err", err)
		c.decisionRouter = decision.NewRouter(decision.RouterOptions{
			Strategy: decision.StrategyLocalFirst,
			Cache:    decision.NewCache(256, 5*time.Second, c.nowFn),
		})
		return
	}
	c.decisionRouter = router
}

// BuildDecisionRouter constructs a live L0/L1 tiered decision.Router from cfg and secrets.
func BuildDecisionRouter(cfg config.DecisionConfig, secrets config.SecretReader) (*decision.Router, error) {
	strat := decision.StrategyLocalFirst
	switch cfg.EffectiveStrategy() {
	case config.DecisionStrategyHybrid:
		strat = decision.StrategyHybrid
	case config.DecisionStrategyLocalOnly:
		return decision.NewRouter(decision.RouterOptions{
			Strategy: decision.StrategyLocalFirst,
			Cache:    decision.NewCache(256, 5*time.Second, nil),
		}), nil
	}

	opts := decision.RouterOptions{
		Strategy: strat,
		Cache:    decision.NewCache(256, 5*time.Second, nil),
	}

	switch cfg.EffectiveBackend() {
	case config.DecisionBackendLocal:
		return decision.NewRouter(opts), nil

	case config.DecisionBackendGemini:
		if secrets == nil {
			return nil, config.ErrSecretStoreUnsupported
		}
		eng, err := decision.NewGeminiDecisionEngine(decision.GeminiDecisionOptions{
			Model: cfg.ActiveModel(),
			Secret: func() ([]byte, error) {
				k, _, err := config.ResolveSecretWithFallback(
					secrets,
					config.SecretKeyDecisionGeminiAPIKey,
					config.FallbackSecretKeyForDecision(cfg),
				)
				return k, err
			},
		})
		if err != nil {
			return nil, err
		}
		opts.L1Dedicated = eng
		return decision.NewRouter(opts), nil

	case config.DecisionBackendClef:
		if secrets == nil {
			return nil, config.ErrSecretStoreUnsupported
		}
		if strings.TrimSpace(cfg.ClefAccountID) == "" {
			return nil, errors.New("decision: clef_account_id is required")
		}
		eng, err := decision.NewClefDecisionEngine(decision.ClefDecisionOptions{
			AccountID: strings.TrimSpace(cfg.ClefAccountID),
			Model:     cfg.ActiveModel(),
			Secret: func() ([]byte, error) {
				return secrets.Get(config.SecretKeyDecisionClefAPIKey)
			},
		})
		if err != nil {
			return nil, err
		}
		opts.L1Dedicated = eng
		return decision.NewRouter(opts), nil

	case config.DecisionBackendStructured:
		ep, err := config.VerifyCustomHTTPEndpoint(cfg.StructuredURL)
		if err != nil {
			return nil, err
		}
		if !strings.HasSuffix(ep, "/chat/completions") {
			ep = strings.TrimRight(ep, "/") + "/chat/completions"
		}
		fb := config.FallbackSecretKeyForDecision(cfg)
		secretFn := func() ([]byte, error) {
			if tok, ok := config.ResolveManagedLocalTokenForURL(ep); ok {
				return tok, nil
			}
			if secrets == nil {
				if config.IsLoopbackEndpoint(ep) {
					return nil, nil
				}
				return nil, config.ErrSecretStoreUnsupported
			}
			k, _, err := config.ResolveSecretWithFallback(secrets, config.SecretKeyDecisionCustomAPIKey, fb)
			if err != nil && config.IsSecretMissing(err) && config.IsLoopbackEndpoint(ep) {
				return nil, nil
			}
			return k, err
		}
		eng, err := decision.NewStructuredDecisionEngine(decision.StructuredDecisionOptions{
			Endpoint: ep,
			Model:    cfg.ActiveModel(),
			Secret:   secretFn,
		})
		if err != nil {
			return nil, err
		}
		opts.L2Structured = eng
		return decision.NewRouter(opts), nil

	case config.DecisionBackendOpenAI:
		ep, err := config.VerifyCustomHTTPEndpoint(cfg.OpenAIURL)
		if err != nil {
			return nil, err
		}
		fb := config.FallbackSecretKeyForDecision(cfg)
		eng, err := decision.NewOpenAIDecisionEngine(decision.OpenAIDecisionOptions{
			Name:        "openai_decisions",
			BaseURL:     ep,
			Model:       cfg.ActiveModel(),
			SupportsImg: true,
			SecretFunc: func() ([]byte, error) {
				if tok, ok := config.ResolveManagedLocalTokenForURL(ep); ok {
					return tok, nil
				}
				if secrets == nil {
					if config.IsLoopbackEndpoint(ep) {
						return nil, nil
					}
					return nil, config.ErrSecretStoreUnsupported
				}
				k, _, err := config.ResolveSecretWithFallback(secrets, config.SecretKeyDecisionOpenAIAPIKey, fb)
				if err != nil && config.IsSecretMissing(err) && config.IsLoopbackEndpoint(ep) {
					return nil, nil
				}
				return k, err
			},
		})
		if err != nil {
			return nil, err
		}
		opts.L1Dedicated = eng
		return decision.NewRouter(opts), nil

	case config.DecisionBackendJev:
		ep, err := config.VerifyCustomHTTPEndpoint(cfg.JevURL)
		if err != nil {
			return nil, err
		}
		fb := config.FallbackSecretKeyForDecision(cfg)
		eng, err := decision.NewOpenAIDecisionEngine(decision.OpenAIDecisionOptions{
			Name:        "jev",
			BaseURL:     ep,
			Model:       cfg.ActiveModel(),
			SupportsImg: false,
			SecretFunc: func() ([]byte, error) {
				if tok, ok := config.ResolveManagedLocalTokenForURL(ep); ok {
					return tok, nil
				}
				if secrets == nil {
					if config.IsLoopbackEndpoint(ep) {
						return nil, nil
					}
					return nil, config.ErrSecretStoreUnsupported
				}
				k, _, err := config.ResolveSecretWithFallback(secrets, config.SecretKeyDecisionJevAPIKey, fb)
				if err != nil && config.IsSecretMissing(err) && config.IsLoopbackEndpoint(ep) {
					return nil, nil
				}
				return k, err
			},
		})
		if err != nil {
			return nil, err
		}
		opts.L1Dedicated = eng
		return decision.NewRouter(opts), nil

	default:
		return decision.NewRouter(opts), nil
	}
}

func (c *SessionCore) applyRuntimePreferences(cfg config.Config) {
	if c.overlays != nil {
		c.overlays.SetReduceMotion(cfg.UI.ReduceMotion)
	}
	type privacyPrefSetter interface {
		SetPrivacyPreferences(protectTerminals bool, extraKeywords []string)
	}
	if setter, ok := c.observer.(privacyPrefSetter); ok {
		setter.SetPrivacyPreferences(cfg.Privacy.ProtectTerminals, cfg.Privacy.ExtraBlockedKeywords)
	}
}

func toMediaRoute(r config.AudioOutputRoute) media.AudioOutputRoute {
	switch r {
	case config.AudioRouteHeadphones:
		return media.AudioRouteHeadphones
	case config.AudioRouteSpeaker:
		return media.AudioRouteSpeaker
	default:
		return media.AudioRouteUnknown
	}
}

// Config returns a deep-cloned copy of the current validated configuration.
func (c *SessionCore) Config() config.Config {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	return c.cfg.Clone()
}

// ApplyEphemeralConfig updates in-memory configuration WITHOUT writing to config.json
// (used strictly by CLI overrides such as --smoke-exit / --provider so user configs are never clobbered; Pi P1-4).
func (c *SessionCore) ApplyEphemeralConfig(cfg config.Config) error {
	clean := cfg.Clone()
	if err := clean.Validate(); err != nil {
		return err
	}
	c.opMu.Lock()
	c.cfg = clean
	c.opMu.Unlock()
	c.echoGate.SetRoute(toMediaRoute(clean.Audio.OutputRoute), c.epochs.Current())
	c.applyRuntimePreferences(clean)
	return nil
}

// SaveLanguage persists only UI.Language cleanly without disrupting or reauthorizing active sessions (Audit P1-10).
func (c *SessionCore) SaveLanguage(lang string) error {
	cleanLang := config.NormalizeLanguageCode(lang)
	if cleanLang == "" {
		cleanLang = "system"
	}
	c.opMu.Lock()
	if c.closed {
		c.opMu.Unlock()
		return errors.New("session: core closed")
	}
	next := c.cfg.Clone()
	next.UI.Language = cleanLang
	if err := next.Validate(); err != nil {
		c.opMu.Unlock()
		return err
	}
	if c.cfgStore != nil {
		if err := c.cfgStore.Save(next); err != nil {
			c.opMu.Unlock()
			return err
		}
	}
	c.cfg = next
	c.opMu.Unlock()
	return nil
}

// SaveTheme persists only UI.Theme cleanly without disrupting or reauthorizing active sessions.
func (c *SessionCore) SaveTheme(theme string) error {
	cleanTheme := string(NormalizeThemeMode(theme))
	c.opMu.Lock()
	if c.closed {
		c.opMu.Unlock()
		return errors.New("session: core closed")
	}
	next := c.cfg.Clone()
	next.UI.Theme = cleanTheme
	if err := next.Validate(); err != nil {
		c.opMu.Unlock()
		return err
	}
	if c.cfgStore != nil {
		if err := c.cfgStore.Save(next); err != nil {
			c.opMu.Unlock()
			return err
		}
	}
	c.cfg = next
	c.opMu.Unlock()
	return nil
}

// IsLiveSharingActive reports whether a live desktop screen-sharing session (NOT an offline sandbox)
// is active OR a lifecycle start/reauth transition is currently in flight (Codex P1-1: prevents
// Replay idle shortcut from racing with an in-progress StartLiveSession).
func (c *SessionCore) IsLiveSharingActive() bool {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if c.transitioning {
		return true
	}
	return c.activePolicy != nil && c.activeSandboxID == "" && c.activePolicy.ScreenSharingAllowed()
}

// HandleMicHardwareError aborts any active PTT lease and surfaces a structured audio hardware issue (Audit P1-4).
func (c *SessionCore) HandleMicHardwareError(err error) {
	if err == nil {
		return
	}
	c.AbortPTT(PTTSourceAny, 0, false)
	c.emitIssue(control.ClassifyError(err))
}

// OnboardingState returns a deep copy of the current OnboardingMachine state.
func (c *SessionCore) OnboardingState() control.OnboardingState {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	return c.onboarding.State()
}

// EchoGate returns the hands-free EchoGate synchronized with PlaybackClock and AudioOutputRoute.
func (c *SessionCore) EchoGate() *media.EchoGate {
	return c.echoGate
}

// ExclusionHealth returns the authoritative own-window exclusion state machine.
func (c *SessionCore) ExclusionHealth() *privacy.ExclusionHealthMachine {
	return c.exclHealth
}

// ActivePolicy returns a copy of the currently active frozen SessionPolicy (if any).
func (c *SessionCore) ActivePolicy() (config.SessionPolicy, bool) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if c.activePolicy == nil {
		return config.SessionPolicy{}, false
	}
	return *c.activePolicy, true
}

// ActiveSandboxID returns the currently bound offline sandbox ID (or "" when in live desktop mode).
func (c *SessionCore) ActiveSandboxID() string {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	return c.activeSandboxID
}

// PTTLeaseSnapshot returns a copy of the current microphone lease state.
func (c *SessionCore) PTTLeaseSnapshot() PTTLease {
	c.pttMu.Lock()
	defer c.pttMu.Unlock()
	return c.pttLease
}

// ApplyStartupResume reconciles --after-tcc-restart against persisted onboarding state and
// authoritative OS permissions, immediately persisting consumption so stale markers never replay.
func (c *SessionCore) ApplyStartupResume(afterTCCFlag bool) (bool, *control.Issue) {
	perms := c.queryPermissions()

	c.opMu.Lock()
	resumed, iss := c.onboarding.ApplyStartupResume(c.hostOS, afterTCCFlag, perms)
	st := c.onboarding.State()
	_ = c.persistOnboardingLocked(st)
	c.opMu.Unlock()

	if iss != nil {
		c.emitIssue(*iss)
	}
	return resumed, iss
}

// PrepareTCCRestart validates the macOS TCC restart cap (max 1) and atomically persists
// onboarding.json BEFORE the caller invokes mygo.App.Relaunch("--after-tcc-restart").
// Rolls back in-memory state if persistence fails so the single auto-restart quota is never lost (Pi P2-6).
func (c *SessionCore) PrepareTCCRestart() (bool, *control.Issue) {
	c.opMu.Lock()
	prev := c.onboarding.State()
	allowed, iss := c.onboarding.BeginTCCRestart(c.hostOS)
	if allowed {
		if err := c.persistOnboardingLocked(c.onboarding.State()); err != nil {
			c.onboarding.RollbackState(prev)
			c.opMu.Unlock()
			c.logger.Warn("failed to persist onboarding state prior to TCC restart; rolled back quota", "err", err)
			failIss := control.NewIssue(control.IssueScreenPermissionRequired)
			c.emitIssue(failIss)
			return false, &failIss
		}
	}
	c.opMu.Unlock()

	if iss != nil {
		c.emitIssue(*iss)
	}
	return allowed, iss
}

// PrepareManualTCCRestart persists pending_tcc_restart for an explicit user click on macOS
// "Restart to Apply" without permanently locking out retries after earlier relaunches (Audit P0-1, P1-2).
func (c *SessionCore) PrepareManualTCCRestart() bool {
	c.opMu.Lock()
	prev := c.onboarding.State()
	allowed := c.onboarding.BeginManualTCCRestart(c.hostOS)
	if allowed {
		if err := c.persistOnboardingLocked(c.onboarding.State()); err != nil {
			c.onboarding.RollbackState(prev)
			c.opMu.Unlock()
			c.logger.Warn("failed to persist onboarding state prior to manual TCC restart", "err", err)
			failIss := control.NewIssue(control.IssueScreenPermissionRequired)
			c.emitIssue(failIss)
			return false
		}
	}
	c.opMu.Unlock()
	return allowed
}

// RecordOnboardingShown records a zero-PII onboarding shown event.
func (c *SessionCore) RecordOnboardingShown() {
	c.opMu.Lock()
	c.onboarding.MarkShown()
	_ = c.persistOnboardingLocked(c.onboarding.State())
	c.opMu.Unlock()
}

// RecordScreenPermissionPrompt records a zero-PII Screen Recording prompt click.
func (c *SessionCore) RecordScreenPermissionPrompt() {
	c.opMu.Lock()
	c.onboarding.RecordScreenPermissionPrompt()
	_ = c.persistOnboardingLocked(c.onboarding.State())
	c.opMu.Unlock()
}

// RecordMicPermissionPrompt records a zero-PII Microphone prompt click.
func (c *SessionCore) RecordMicPermissionPrompt() {
	c.opMu.Lock()
	c.onboarding.RecordMicPermissionPrompt()
	_ = c.persistOnboardingLocked(c.onboarding.State())
	c.opMu.Unlock()
}

// GoBackOnboarding moves one step backward in the onboarding wizard and persists progress (Audit P1-6).
func (c *SessionCore) GoBackOnboarding() control.OnboardingStep {
	c.opMu.Lock()
	step := c.onboarding.GoBack()
	_ = c.persistOnboardingLocked(c.onboarding.State())
	c.opMu.Unlock()
	return step
}

// ResetOnboarding resets the wizard back to the Permissions step so users can re-run setup or sandboxes (Audit P1-6).
func (c *SessionCore) ResetOnboarding() control.OnboardingState {
	c.opMu.Lock()
	c.onboarding.Reset()
	c.onboarding.AdvanceFromWelcome()
	st := c.onboarding.State()
	_ = c.persistOnboardingLocked(st)
	c.opMu.Unlock()
	return st
}

// CheckAndAdvanceOnboardingPermissions verifies M1-only permissions (Screen Recording + optional Mic)
// and persists onboarding progress.
func (c *SessionCore) CheckAndAdvanceOnboardingPermissions(userGuidedToSettings, allowOfflineSkip bool) (bool, *control.Issue) {
	perms := c.queryPermissions()
	c.opMu.Lock()
	ok, iss := c.onboarding.AdvanceFromPermissions(c.hostOS, perms, userGuidedToSettings, allowOfflineSkip)
	_ = c.persistOnboardingLocked(c.onboarding.State())
	c.opMu.Unlock()
	if iss != nil {
		c.emitIssue(*iss)
	}
	return ok, iss
}

// AdvanceOnboardingFromWelcome transitions Welcome -> Permissions.
func (c *SessionCore) AdvanceOnboardingFromWelcome() control.OnboardingStep {
	c.opMu.Lock()
	step := c.onboarding.AdvanceFromWelcome()
	_ = c.persistOnboardingLocked(c.onboarding.State())
	c.opMu.Unlock()
	return step
}

// AdvanceOnboardingFromProvider transitions ProviderSetup -> Practice.
func (c *SessionCore) AdvanceOnboardingFromProvider(skipped bool) control.OnboardingStep {
	c.opMu.Lock()
	step := c.onboarding.AdvanceFromProviderSetup(skipped)
	_ = c.persistOnboardingLocked(c.onboarding.State())
	c.opMu.Unlock()
	return step
}

// CompleteOnboarding marks onboarding completed in both onboarding.json and config.json.
func (c *SessionCore) CompleteOnboarding() {
	c.opMu.Lock()
	st := c.onboarding.Finish()
	_ = c.persistOnboardingLocked(st)
	c.cfg.UI.OnboardingCompleted = true
	if c.cfgStore != nil {
		_ = c.cfgStore.Save(c.cfg)
	}
	c.opMu.Unlock()
}

// SaveAPIKey writes keyBytes into the OS SecretStore (zeroing the buffer immediately afterward)
// and triggers the ReauthGate if key belongs to the currently active cloud provider.
func (c *SessionCore) SaveAPIKey(key config.SecretKey, keyBytes []byte) error {
	defer config.ZeroBytes(keyBytes)

	if c.secrets == nil {
		c.emitIssue(control.NewIssue(control.IssueSecretStoreUnavailable))
		return config.ErrSecretStoreUnsupported
	}

	c.opMu.Lock()
	if c.closed {
		c.opMu.Unlock()
		return errors.New("session: core closed")
	}
	if c.transitioning {
		c.opMu.Unlock()
		return ErrReauthInProgress
	}
	c.transitioning = true
	c.opMu.Unlock()

	defer func() {
		c.opMu.Lock()
		c.transitioning = false
		c.opMu.Unlock()
	}()

	if err := c.secrets.Set(key, keyBytes); err != nil {
		c.emitIssue(control.ClassifyError(err))
		return err
	}

	c.opMu.Lock()
	if key == config.SecretKeyDecisionGeminiAPIKey || key == config.SecretKeyGeminiAPIKey ||
		key == config.SecretKeyDecisionClefAPIKey || key == config.SecretKeyDecisionCustomAPIKey ||
		key == config.SecretKeyDecisionOpenAIAPIKey || key == config.SecretKeyDecisionJevAPIKey ||
		key == config.SecretKeyOpenAIAPIKey || key == config.SecretKeyQwenAPIKey {
		c.rebuildDecisionRouterLocked()
	}
	c.opMu.Unlock()

	// If the updated/deleted key affects the active cloud session (primary, vendor fallback,
	// decision, or active speech STT/TTS routes), revoke the live session via ReauthGate (Codex P1-7).
	c.opMu.Lock()
	needsReauth := c.activePolicy != nil && key != "" && policyDependsOnSecretKey(*c.activePolicy, key)
	var oldEngine *tutor.TutorEngine
	if needsReauth {
		oldEngine = c.activeEngine
		c.activeEngine = nil
		c.activePolicy = nil
		c.activeSandboxID = ""
	}
	c.opMu.Unlock()

	if needsReauth {
		c.teardownEngineForReauth(oldEngine, "api key updated or cleared for active provider")
		c.emitIssue(control.NewIssue(control.IssueReauthorizationRequired))
	}
	return nil
}

// TestProviderConnection performs a read-only, zero-secret connectivity and auth probe
// against the candidate provider configuration without mutating active sessions or persisted config.
// If draftKey is non-empty, it is used in-memory for the probe and zeroed before returning.
func (c *SessionCore) TestProviderConnection(ctx context.Context, cfg config.Config, draftKey []byte) (time.Duration, error) {
	return c.testProviderConnection(ctx, cfg, cfg.Provider.ActiveSecretKey(), draftKey, false)
}

func (c *SessionCore) testProviderConnection(ctx context.Context, cfg config.Config, draftSlot config.SecretKey, draftKey []byte, excludeDedicated bool) (time.Duration, error) {
	defer config.ZeroBytes(draftKey)

	clean := cfg.Clone()
	clean.Share.DefaultShareMode = domain.ShareDisabled
	clean.Share.AuthorizedDisplayIDs = []string{}
	if err := clean.Validate(); err != nil {
		return 0, err
	}
	if clean.Provider.Active == config.ProviderMock {
		return 0, nil
	}

	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	// Build a temporary SecretReader preserving credential provenance (draftSlot) and optional
	// dedicated-slot exclusion when the user edited BaseURL to a different host (Codex P0-1 / P1-1).
	pr := &probeSecretReader{
		base:    c.secrets,
		overlay: make(map[config.SecretKey][]byte, 1),
	}
	defer pr.zero()
	sk := clean.Provider.ActiveSecretKey()
	if excludeDedicated && sk != "" {
		pr.blockedKey = sk
	}
	trimmedDraft := bytes.TrimSpace(draftKey)
	if len(trimmedDraft) > 0 && draftSlot != "" {
		pr.overlay[draftSlot] = bytes.Clone(trimmedDraft)
	}
	var reader config.SecretReader = pr

	if clean.Provider.Active == config.ProviderCustom {
		var keyBytes []byte
		if k, _, err := config.ResolveSecretWithFallback(
			reader,
			config.SecretKeyCustomAPIKey,
			config.FallbackSecretKeyForCustomPrimary(clean.Provider),
		); err == nil {
			keyBytes = k
		} else if !config.IsSecretMissing(err) {
			return 0, err
		}
		defer config.ZeroBytes(keyBytes)
		return customprov.ProbeConnection(probeCtx, clean.Provider.EffectiveCustomProtocol(), clean.Provider.CustomBaseURL, clean.Provider.CustomModel, keyBytes)
	}

	if c.secrets == nil && len(pr.overlay) == 0 {
		return 0, config.ErrSecretStoreUnsupported
	}
	if has, err := reader.Has(sk); err != nil {
		return 0, err
	} else if !has {
		return 0, config.ErrSecretNotFound
	}

	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:    clean,
		SessionID: "probe-conn",
		Epoch:     1,
		CreatedAt: c.nowFn(),
	})
	if err != nil {
		return 0, err
	}
	prov, err := c.buildProv(pol, reader, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = prov.Close() }()

	start := time.Now()
	if err := prov.Connect(probeCtx, pol); err != nil {
		return time.Since(start), err
	}
	return time.Since(start), nil
}

// TestDecisionConnection runs a lightweight read-only single-predicate probe against the
// configured L1 Decision model without mutating active sessions or persisted config.
func (c *SessionCore) TestDecisionConnection(ctx context.Context, cfg config.Config, draftKey []byte) (time.Duration, error) {
	return c.testDecisionConnection(ctx, cfg, cfg.Decision.ActiveSecretKey(), draftKey, false)
}

func (c *SessionCore) testDecisionConnection(ctx context.Context, cfg config.Config, draftSlot config.SecretKey, draftKey []byte, excludeDedicated bool) (time.Duration, error) {
	defer config.ZeroBytes(draftKey)

	clean := cfg.Clone()
	if err := clean.Validate(); err != nil {
		return 0, err
	}
	if clean.Decision.EffectiveStrategy() == config.DecisionStrategyLocalOnly || clean.Decision.EffectiveBackend() == config.DecisionBackendLocal {
		return 0, nil
	}

	// Preserve exact draftSlot provenance so vendor drafts can NEVER be promoted into unrestricted
	// dedicated decision slots (Codex P0-1).
	pr := &probeSecretReader{
		base:    c.secrets,
		overlay: make(map[config.SecretKey][]byte, 1),
	}
	defer pr.zero()
	sk := clean.Decision.ActiveSecretKey()
	if excludeDedicated && sk != "" {
		pr.blockedKey = sk
	}
	trimmedDraft := bytes.TrimSpace(draftKey)
	if len(trimmedDraft) > 0 && draftSlot != "" {
		pr.overlay[draftSlot] = bytes.Clone(trimmedDraft)
	}
	var reader config.SecretReader = pr

	probeCfg := clean.Decision
	// Force Hybrid during explicit connectivity probe so L1/L2 backend is actually exercised!
	probeCfg.Strategy = config.DecisionStrategyHybrid
	router, err := BuildDecisionRouter(probeCfg, reader)
	if err != nil {
		return 0, err
	}

	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	obs := &domain.ObservationSnapshot{
		ObservationID: "probe-obs-1",
		SessionID:     "probe-decision",
		Epoch:         1,
		CapturedAt:    c.nowFn(),
		ActiveWindow: domain.WindowIdentity{
			AppID:     "com.webcasa.divemakeup.probe",
			Title:     "Connectivity Health Check",
			Integrity: domain.IntegrityMedium,
		},
	}
	start := time.Now()
	_, err = router.Decide(probeCtx, obs, []decision.Question{
		{
			Name:         "probe_ready",
			Kind:         decision.KindPredicate,
			Instructions: "Is the observed window titled Connectivity Health Check?",
		},
	})
	return time.Since(start), err
}

// TestPlannerConnection runs a zero-secret read-only reachability & auth probe against the
// independent L3 General Planner LLM (e.g. DeepSeek, Claude, GPT, OpenRouter, local Ollama).
func (c *SessionCore) TestPlannerConnection(ctx context.Context, cfg config.Config, draftKey []byte) (time.Duration, error) {
	return c.testPlannerConnection(ctx, cfg, config.SecretKeyPlannerAPIKey, draftKey, false)
}

func (c *SessionCore) testPlannerConnection(ctx context.Context, cfg config.Config, draftSlot config.SecretKey, draftKey []byte, excludeDedicated bool) (time.Duration, error) {
	defer config.ZeroBytes(draftKey)

	clean := cfg.Clone()
	if err := clean.Validate(); err != nil {
		return 0, err
	}
	pr := &probeSecretReader{
		base:    c.secrets,
		overlay: make(map[config.SecretKey][]byte, 1),
	}
	defer pr.zero()
	if excludeDedicated {
		pr.blockedKey = config.SecretKeyPlannerAPIKey
	}
	trimmedDraft := bytes.TrimSpace(draftKey)
	if len(trimmedDraft) > 0 && draftSlot != "" {
		pr.overlay[draftSlot] = bytes.Clone(trimmedDraft)
	}
	var keyBytes []byte
	if k, _, err := config.ResolveSecretWithFallback(
		pr,
		config.SecretKeyPlannerAPIKey,
		config.FallbackSecretKeyForPlanner(clean.Planner),
	); err == nil {
		keyBytes = k
	} else if !config.IsSecretMissing(err) {
		return 0, err
	}
	defer config.ZeroBytes(keyBytes)

	return customprov.ProbeConnection(ctx, clean.Planner.EffectiveProtocol(), clean.Planner.BaseURL, clean.Planner.Model, keyBytes)
}

func policyDependsOnSecretKey(pol config.SessionPolicy, key config.SecretKey) bool {
	if pol.SecretKey() == key {
		return true
	}
	if pol.Provider() == config.ProviderCustom {
		if fb := config.VendorFallbackSecretKeyForURL(pol.Endpoint()); fb == key {
			return true
		}
		sp := pol.Speech()
		if sp.CanTranscribeAudio() {
			if key == config.SecretKeySTTAPIKey || key == config.SecretKeyCustomAPIKey || config.FallbackSecretKeyForSpeechSTT(sp) == key {
				return true
			}
		}
		if sp.TTSEnabled && sp.EffectiveTTSProvider() != config.SpeechTTSNone {
			if key == config.SecretKeyTTSAPIKey || key == config.SecretKeyCustomAPIKey || config.FallbackSecretKeyForSpeechTTS(sp) == key {
				return true
			}
		}
	}
	if pol.DecisionStrategy() != config.DecisionStrategyLocalOnly && pol.DecisionBackend() != config.DecisionBackendLocal {
		if dsk := pol.DecisionSecretKey(); dsk != "" && key == dsk {
			return true
		}
		if fb := pol.DecisionFallbackSecretKey(); fb != "" && key == fb {
			return true
		}
	}
	return false
}

// HasAPIKey reports whether key exists in the OS SecretStore (zeroing fetched bytes immediately).
func (c *SessionCore) HasAPIKey(key config.SecretKey) (bool, error) {
	if c.secrets == nil {
		return false, config.ErrSecretStoreUnsupported
	}
	return c.secrets.Has(key)
}

// InvalidateSecretCache clears any cached Keychain existence booleans so subsequent HasAPIKey calls
// re-query the OS credential store directly (e.g., after macOS runloop starts or Keychain unlocks).
func (c *SessionCore) InvalidateSecretCache() {
	if inv, ok := c.secrets.(interface{ InvalidateCache() }); ok {
		inv.InvalidateCache()
	}
}

// SaveConfig validates and atomically persists newCfg inside the serialized lifecycle gate (Pi P1-2, P1-3):
//   - Rejects with ErrReauthInProgress if another start/reauth transition is currently active.
//   - Preserves OnboardingCompleted=true once completed if not explicitly reset.
//   - If an active live session exists and ANY of the 12 security-sensitive SessionPolicy fields changed,
//     tears down the old session (draining async provider cancellations) and emits IssueReauthorizationRequired.
func (c *SessionCore) SaveConfig(newCfg config.Config) (reauthTriggered bool, diffs []string, err error) {
	clean := newCfg.Clone()
	if err := clean.Validate(); err != nil {
		c.emitIssue(control.ClassifyError(err))
		return false, nil, err
	}

	c.opMu.Lock()
	if c.closed {
		c.opMu.Unlock()
		return false, nil, errors.New("session: core closed")
	}
	if c.transitioning {
		c.opMu.Unlock()
		return false, nil, ErrReauthInProgress
	}
	c.transitioning = true
	// Never let a stale Settings snapshot silently regress OnboardingCompleted back to false (Pi P2-9).
	if c.cfg.UI.OnboardingCompleted {
		clean.UI.OnboardingCompleted = true
	}
	if c.cfgStore != nil {
		if err := c.cfgStore.Save(clean); err != nil {
			c.transitioning = false
			c.opMu.Unlock()
			c.emitIssue(control.ClassifyError(err))
			return false, nil, err
		}
	}

	oldRoute := c.cfg.Audio.OutputRoute
	c.cfg = clean
	c.rebuildDecisionRouterLocked()

	var oldEngine *tutor.TutorEngine
	var staleSandboxEngine *tutor.TutorEngine
	if c.activePolicy != nil && c.activeSandboxID == "" {
		pinned := ""
		if len(clean.Share.AuthorizedDisplayIDs) == 1 {
			pinned = clean.Share.AuthorizedDisplayIDs[0]
		} else if len(c.activePolicy.AuthorizedDisplayIDs()) > 0 {
			pinned = c.activePolicy.AuthorizedDisplayIDs()[0]
		}
		candPol, polErr := config.BuildSessionPolicy(config.SessionPolicyInput{
			Config:          clean,
			SessionID:       c.activePolicy.SessionID(),
			Epoch:           c.activePolicy.Epoch(),
			PinnedDisplayID: pinned,
			MicAllowed:      c.activePolicy.MicAllowed(),
		})
		if polErr != nil {
			reauthTriggered = true
			diffs = []string{"policy_invalidated"}
		} else {
			reauthTriggered, diffs = c.activePolicy.RequiresReauthorization(candPol)
		}
		if reauthTriggered {
			oldEngine = c.activeEngine
			c.activeEngine = nil
			c.activePolicy = nil
		}
	} else if c.activePolicy != nil && c.activeSandboxID != "" && clean.Provider.Active != config.ProviderMock {
		// Audit P0-5: When user switches from default offline mock sandbox to a real BYOK cloud provider,
		// retire the pre-started offline sandbox so subsequent prompts route to the configured cloud provider
		// instead of silently replying with mock sandbox output.
		staleSandboxEngine = c.activeEngine
		c.activeEngine = nil
		c.activePolicy = nil
		c.activeSandboxID = ""
	}
	c.opMu.Unlock()

	defer func() {
		c.opMu.Lock()
		c.transitioning = false
		c.opMu.Unlock()
	}()

	c.applyRuntimePreferences(clean)
	if oldRoute != clean.Audio.OutputRoute {
		c.echoGate.SetRoute(toMediaRoute(clean.Audio.OutputRoute), c.epochs.Current())
	}

	if staleSandboxEngine != nil {
		c.overlays.SetSharingActive(false)
		c.overlays.ClearAll(c.epochs.Current())
		c.closeEngineAsync(staleSandboxEngine)
		c.notifyPhase(control.SessionPhaseStopped, c.epochs.Current())
	}

	if reauthTriggered {
		c.teardownEngineForReauth(oldEngine, "sensitive settings changed: "+strings.Join(diffs, ","))
		if clean.Share.DefaultShareMode == domain.ShareDisabled {
			c.emitIssue(control.NewIssue(control.IssueNoAuthorizedDisplay))
		} else {
			c.emitIssue(control.NewIssue(control.IssueReauthorizationRequired))
		}
	}
	return reauthTriggered, diffs, nil
}

func buildSessionBudget(pol config.SessionPolicy) *control.SessionBudget {
	var limits control.BudgetLimits
	switch pol.Provider() {
	case config.ProviderGemini:
		limits = control.DefaultGeminiLiveLimits()
	default:
		limits = control.DefaultQwenLimits()
	}
	if pol.MaxSessionDuration() > 0 {
		limits.MaxSessionDuration = pol.MaxSessionDuration()
	}
	limits.SoftCostWarningUSD = pol.SoftCostWarningUSD()
	limits.MaxEstimatedCostUSD = pol.HardCostLimitUSD()
	return control.NewSessionBudget(limits)
}

func (c *SessionCore) teardownEngineForReauth(oldEngine *tutor.TutorEngine, detail string) {
	c.AbortPTT(PTTSourceAny, 0, false)
	c.resetHandsFreeBuffers(c.epochs.Current())
	if oldEngine != nil {
		oldEngine.StopSession(control.StopSourceSettingsChange, detail)
		done := make(chan struct{})
		go func() {
			_ = oldEngine.Close()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			c.logger.Warn("reauth teardown wait timed out; escalating to safety stop")
			ev := c.epochs.Revoke(domain.RevokeEscTerminate, "reauth teardown timeout")
			c.state.OnEpochRevoked(ev.NewEpoch)
			c.notifyPhase(control.SessionPhaseStoppedForSafety, ev.NewEpoch)
			c.overlays.ClearAll(ev.NewEpoch)
			return
		}
	}
	c.overlays.ClearAll(c.epochs.Current())
	c.notifyPhase(control.SessionPhaseStopped, c.epochs.Current())
}

// closeEngineAsync closes oldEngine off the UI main thread while tracking it in closeWg so
// SessionCore.Close() waits cleanly and UI Stop/Topology callbacks never freeze (Pi P2-3).
func (c *SessionCore) closeEngineAsync(oldEngine *tutor.TutorEngine) {
	if oldEngine == nil {
		return
	}
	c.closeWg.Add(1)
	go func() {
		defer c.closeWg.Done()
		_ = oldEngine.Close()
	}()
}

// StartSandboxSession launches an offline zero-network, zero-permission session bound strictly
// to ProviderMock and one of the 3 canonical sandboxes (FlyerAnnotate, GuideFinder, MockForm).
// Serialized under transitioning so concurrent starts/saves never leak dual engines (Pi P1-2).
func (c *SessionCore) StartSandboxSession(ctx context.Context, sandboxID string) error {
	spec, ok := tutor.SandboxByID(sandboxID)
	if !ok {
		return fmt.Errorf("session: unknown sandbox %q", sandboxID)
	}

	c.opMu.Lock()
	if c.closed {
		c.opMu.Unlock()
		return errors.New("session: core closed")
	}
	if c.transitioning {
		c.opMu.Unlock()
		return ErrReauthInProgress
	}
	c.transitioning = true
	cfg := c.cfg.Clone()
	prev := c.activeEngine
	c.opMu.Unlock()

	defer func() {
		c.opMu.Lock()
		c.transitioning = false
		c.opMu.Unlock()
	}()

	if _, ok := c.overlays.DisplayOverlayGeometry(spec.DisplayID); !ok {
		_, _ = c.overlays.BindDisplay(spec.DisplayID, spec.LogicalSize, domain.Point{}, 0)
	}

	cfg.Provider.Active = config.ProviderMock
	cfg.Share = config.ShareConfig{
		DefaultShareMode:     domain.SharePinnedDisplay,
		AuthorizedDisplayIDs: []string{spec.DisplayID},
		IncludeSecondaryTile: false,
	}

	// Tear down previous engine cleanly BEFORE starting replacement (guarantees <= 1 active provider).
	if prev != nil {
		c.AbortPTT(PTTSourceAny, 0, false)
		c.opMu.Lock()
		if c.activeEngine == prev {
			c.activeEngine = nil
			c.activePolicy = nil
			c.activeSandboxID = ""
		}
		c.opMu.Unlock()
		_ = prev.Close()
	}

	seq := c.sessionSeq.Add(1)
	ep := c.epochs.Current()
	if seq > 1 || prev != nil {
		ep = c.epochs.Revoke(domain.RevokeEscPause, "start sandbox session").NewEpoch
	}
	c.overlays.SetSharingActive(false)
	c.overlays.ClearAll(ep)
	sid := fmt.Sprintf("sandbox-%s-%d", spec.ID, seq)
	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       sid,
		Epoch:           ep,
		PinnedDisplayID: spec.DisplayID,
		MicAllowed:      false,
		CreatedAt:       c.nowFn(),
	})
	if err != nil {
		return err
	}
	budget := buildSessionBudget(pol)
	prov, err := c.buildProv(pol, nil, budget)
	if err != nil {
		return err
	}
	eng, err := tutor.NewTutorEngine(tutor.Options{
		Policy:          pol,
		Provider:        prov,
		Epochs:          c.epochs,
		State:           c.state,
		Budget:          budget,
		Overlay:         c.overlays,
		Audio:           c.audio,
		Revisions:       c.overlays,
		ExclusionHealth: c.exclHealth,
		Callbacks:       c.buildEngineCallbacks(spec.ID),
		NowFn:           c.nowFn,
	})
	if err != nil {
		_ = prov.Close()
		return err
	}
	if err := eng.Start(ctx); err != nil {
		_ = eng.Close()
		return err
	}

	c.opMu.Lock()
	if c.closed {
		c.opMu.Unlock()
		_ = eng.Close()
		return errors.New("session: core closed")
	}
	c.activeEngine = eng
	c.activePolicy = &pol
	c.activeSandboxID = spec.ID
	c.echoGate.Reset(ep)
	c.resetHandsFreeBuffers(ep)
	c.opMu.Unlock()

	c.clearIssue()
	// Offline sandbox runs against synthetic fixture frames, NOT live OS desktop screen sharing.
	// Keep sharingActive=false so idle full-screen Overlay windows stay Hidden until actual
	// sandbox annotations arrive or the user explicitly starts a live desktop sharing session.
	c.overlays.SetSharingActive(false)
	c.notifyPhase(control.SessionPhaseActive, ep)
	return nil
}

// StartLiveSession starts a real desktop Tutor session (Mock, Qwen, or Gemini) under the
// serialized transitioning gate (Pi P1-2):
//  1. Validates config, BYOK key, M1 permissions, live display topology, and ExclusionHealth
//     BEFORE tearing down any currently running session (so failed starts never destroy healthy state!).
//  2. Serializes against concurrent StartLiveSession / SaveConfig / SaveAPIKey so dual providers
//     and stale-config starts are impossible.
func (c *SessionCore) StartLiveSession(ctx context.Context) error {
	c.opMu.Lock()
	if c.closed {
		c.opMu.Unlock()
		return errors.New("session: core closed")
	}
	if c.transitioning {
		c.opMu.Unlock()
		return ErrReauthInProgress
	}
	// Codex P1-25: Refuse to restart live desktop sharing while Replay window is open without verified exclusion!
	if c.replayVisible.Load() && !c.IsExclusionVerified() {
		c.opMu.Unlock()
		return errors.New("session: cannot start screen sharing while Replay window is open without verified capture exclusion")
	}
	c.transitioning = true
	cfg := c.cfg.Clone()
	liveDisplays := slices.Clone(c.liveDisplays)
	prev := c.activeEngine
	c.opMu.Unlock()

	defer func() {
		c.opMu.Lock()
		c.transitioning = false
		c.opMu.Unlock()
	}()

	if err := cfg.Validate(); err != nil {
		c.emitIssue(control.ClassifyError(err))
		return err
	}

	var secretReader config.SecretReader
	if sk := cfg.Provider.ActiveSecretKey(); sk != "" {
		keyOptional := cfg.Provider.Active == config.ProviderCustom && config.IsLoopbackEndpoint(cfg.Provider.CustomBaseURL)
		if c.secrets == nil {
			if keyOptional {
				secretReader = config.NewMemorySecretStore()
			} else {
				c.emitIssue(control.NewIssue(control.IssueSecretStoreUnavailable))
				return config.ErrSecretStoreUnsupported
			}
		} else {
			var fallbacks []config.SecretKey
			if cfg.Provider.Active == config.ProviderCustom {
				if fb := config.FallbackSecretKeyForCustomPrimary(cfg.Provider); fb != "" {
					fallbacks = append(fallbacks, fb)
				}
			}
			has, _, err := config.HasSecretWithFallback(c.secrets, sk, fallbacks...)
			if err != nil && !keyOptional {
				c.emitIssue(control.ClassifyError(err))
				return err
			}
			if !has && !keyOptional {
				c.emitIssue(control.NewIssue(control.IssueAPIKeyMissing))
				return config.ErrSecretNotFound
			}
			secretReader = c.secrets
		}
	}

	perms := c.queryPermissions()
	if cfg.Share.DefaultShareMode != domain.ShareDisabled && !perms.ScreenGranted() {
		c.emitIssue(control.NewIssue(control.IssueScreenPermissionRequired))
		return errors.New("session: screen recording permission required")
	}
	// Custom HTTP models accept audio ONLY when standalone STT is configured (Astra R07 + v0.3.0 STT).
	providerSupportsAudio := cfg.Provider.Active != config.ProviderCustom || cfg.Speech.CanTranscribeAudio()
	micAllowed := providerSupportsAudio && cfg.Audio.MicEnabled && perms.MicGranted()
	micAdvisoryNeeded := providerSupportsAudio && cfg.Audio.MicEnabled && !perms.MicGranted()

	visibleIDs := make([]string, 0, len(liveDisplays))
	for _, d := range liveDisplays {
		visibleIDs = append(visibleIDs, d.DisplayID)
	}
	validIDs, _, hasAuth := config.ValidateAuthorizedDisplaysAgainstTopology(cfg.Share, visibleIDs)
	pinnedID := ""
	if cfg.Share.DefaultShareMode == domain.SharePinnedDisplay {
		if !hasAuth || len(validIDs) != 1 {
			c.emitIssue(control.NewIssue(control.IssueNoAuthorizedDisplay))
			return privacy.ErrNoAuthorizedDisplay
		}
		pinnedID = validIDs[0]
	} else if cfg.Share.DefaultShareMode != domain.ShareDisabled && !hasAuth {
		c.emitIssue(control.NewIssue(control.IssueNoAuthorizedDisplay))
		return privacy.ErrNoAuthorizedDisplay
	}

	// Build candidate policy first and run mandatory ExclusionHealth verification BEFORE tearing down prev.
	probePol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       "verify-probe",
		Epoch:           c.epochs.Current(),
		PinnedDisplayID: pinnedID,
		MicAllowed:      micAllowed,
		CreatedAt:       c.nowFn(),
	})
	if err != nil {
		c.emitIssue(control.ClassifyError(err))
		return err
	}
	if probePol.ScreenSharingAllowed() && c.observer != nil {
		if err := c.verifyExclusionHealth(ctx, probePol, true); err != nil {
			return err
		}
	}

	// Validation & ExclusionHealth succeeded: now tear down prior engine cleanly before connecting new provider.
	if prev != nil {
		c.AbortPTT(PTTSourceAny, 0, false)
		c.opMu.Lock()
		if c.activeEngine == prev {
			c.activeEngine = nil
			c.activePolicy = nil
			c.activeSandboxID = ""
		}
		c.opMu.Unlock()
		_ = prev.Close()
	}

	seq := c.sessionSeq.Add(1)
	ep := c.epochs.Current()
	if seq > 1 || prev != nil {
		ep = c.epochs.Revoke(domain.RevokeEscPause, "start live tutor session").NewEpoch
	}
	c.overlays.ClearAll(ep)
	sid := fmt.Sprintf("live-%s-%d", cfg.Provider.Active, seq)
	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       sid,
		Epoch:           ep,
		PinnedDisplayID: pinnedID,
		MicAllowed:      micAllowed,
		CreatedAt:       c.nowFn(),
	})
	if err != nil {
		c.emitIssue(control.ClassifyError(err))
		return err
	}

	budget := buildSessionBudget(pol)
	prov, err := c.buildProv(pol, secretReader, budget)
	if err != nil {
		c.emitIssue(control.ClassifyError(err))
		return err
	}

	eng, err := tutor.NewTutorEngine(tutor.Options{
		Policy:          pol,
		Provider:        prov,
		Epochs:          c.epochs,
		State:           c.state,
		Budget:          budget,
		Overlay:         c.overlays,
		Audio:           c.audio,
		Revisions:       c.overlays,
		ExclusionHealth: c.exclHealth,
		Decider:         c.ActiveDecisionRouter(),
		Callbacks:       c.buildEngineCallbacks(""),
		NowFn:           c.nowFn,
	})
	if err != nil {
		_ = prov.Close()
		c.emitIssue(control.ClassifyError(err))
		return err
	}

	if err := eng.Start(ctx); err != nil {
		_ = eng.Close()
		c.emitIssue(control.ClassifyError(err))
		return err
	}

	c.opMu.Lock()
	if c.closed {
		c.opMu.Unlock()
		_ = eng.Close()
		return errors.New("session: core closed")
	}
	// Codex P1-1: Re-check replayVisible atomically under opMu right before installing the live engine!
	if c.replayVisible.Load() && pol.ScreenSharingAllowed() && !c.IsExclusionVerified() {
		c.opMu.Unlock()
		_ = eng.Close()
		return errors.New("session: cannot activate screen sharing while Replay window is open without verified capture exclusion")
	}
	c.activeEngine = eng
	c.activePolicy = &pol
	c.activeSandboxID = ""
	c.echoGate.Reset(ep)
	c.resetHandsFreeBuffers(ep)
	c.opMu.Unlock()

	// Audit P0-8 & P1-8: Clear stale error banners on successful start (preserving non-fatal mic advisory
	// if mic is enabled but ungranted), and illuminate blue sharing borders ONLY on authorized displays!
	if micAdvisoryNeeded {
		c.emitIssue(control.NewIssue(control.IssueMicPermissionDenied))
	} else {
		c.clearIssue()
	}
	c.overlays.SetSharingActiveDisplays(pol.ScreenSharingAllowed(), pol.AuthorizedDisplayIDs())
	c.notifyPhase(control.SessionPhaseActive, ep)
	return nil
}

// verifyExclusionHealth executes a verification observation via DetailedObserver.
// explicitUserRecovery is true ONLY on explicit user-initiated StartLiveSession; passive mid-turn
// re-checks NEVER auto-clear sticky HealthBlocked (Pi P2-2).
func (c *SessionCore) verifyExclusionHealth(ctx context.Context, pol config.SessionPolicy, explicitUserRecovery bool) error {
	if c.exclHealth.Snapshot().State == privacy.HealthBlocked {
		if !explicitUserRecovery {
			c.emitIssue(control.NewIssue(control.IssueSelfPollutionDetected))
			return privacy.ErrSelfPollutedCapture
		}
		c.exclHealth.BeginRecoveryVerification("explicit_user_session_restart")
	}
	probeGen, ok := c.exclHealth.BeginVerifying()
	if !ok {
		c.emitIssue(control.NewIssue(control.IssueSelfPollutionDetected))
		return privacy.ErrSelfPollutedCapture
	}

	out, capErr := c.observer.CaptureDetailed(ctx, pol.CaptureRequest(1920))
	if errors.Is(capErr, privacy.ErrCaptureBlockedSensitive) {
		c.emitIssue(control.NewIssue(control.IssueSensitiveWindowPaused))
		return capErr
	}
	if errors.Is(capErr, privacy.ErrNoAuthorizedDisplay) || errors.Is(capErr, privacy.ErrShareDisabled) {
		c.emitIssue(control.NewIssue(control.IssueNoAuthorizedDisplay))
		return capErr
	}

	dispRev, _ := c.overlays.CurrentRevisions()
	obsRev := max(out.DisplayRevision, dispRev)
	health := c.exclHealth.RecordObservation(probeGen, obsRev, out.Exclusion, out.SelfPollution, capErr)
	switch health {
	case privacy.HealthHealthy:
		return nil
	case privacy.HealthDegraded:
		c.emitIssue(control.NewIssue(control.IssueExclusionDegraded))
		return nil
	case privacy.HealthBlocked:
		c.emitIssue(control.NewIssue(control.IssueSelfPollutionDetected))
		if capErr != nil {
			return capErr
		}
		return privacy.ErrSelfPollutedCapture
	default:
		if capErr != nil {
			c.emitIssue(control.ClassifyError(capErr))
			return capErr
		}
		c.emitIssue(control.NewIssue(control.IssueSelfPollutionDetected))
		return tutor.ErrExclusionUnverified
	}
}

// HandleDisplaysChanged reconciles display topology changes atomically (Pi P1-7, P2-3):
//  1. Updates OverlayManager (clearing stale annotations & advancing DisplayRevision).
//  2. Invalidates ExclusionHealth so subsequent captures MUST re-verify before uploading.
//  3. If an active live session's authorized display vanished, synchronously stops local pipelines
//     and closes the provider asynchronously (never freezing the UI main thread!).
func (c *SessionCore) HandleDisplaysChanged(displays []tutor.OverlayGeometry) (dispRev uint64, stopped bool) {
	dispRev = c.overlays.UpdateDisplays(displays, 0)
	c.exclHealth.OnTopologyOrOverlayChanged(dispRev, "display_topology_changed")

	visibleIDs := make([]string, 0, len(displays))
	for _, d := range displays {
		if id := strings.TrimSpace(d.DisplayID); id != "" {
			visibleIDs = append(visibleIDs, id)
		}
	}

	c.opMu.Lock()
	c.liveDisplays = slices.Clone(displays)
	var stopEngine *tutor.TutorEngine
	if c.activePolicy != nil && c.activeSandboxID == "" && c.activePolicy.ScreenSharingAllowed() {
		shareCfg := config.ShareConfig{
			DefaultShareMode:     c.activePolicy.ShareMode(),
			AuthorizedDisplayIDs: c.activePolicy.AuthorizedDisplayIDs(),
			IncludeSecondaryTile: c.activePolicy.IncludeSecondaryTile(),
		}
		_, _, hasAuth := config.ValidateAuthorizedDisplaysAgainstTopology(shareCfg, visibleIDs)
		if !hasAuth {
			stopEngine = c.activeEngine
			c.activeEngine = nil
			c.activePolicy = nil
			stopped = true
		}
	}
	c.opMu.Unlock()

	if stopEngine != nil {
		c.overlays.SetSharingActive(false)
		c.AbortPTT(PTTSourceAny, 0, false)
		c.resetHandsFreeBuffers(c.epochs.Current())
		rep := stopEngine.StopSession(control.StopSourceDisplayTopology, "authorized display disconnected")
		c.closeEngineAsync(stopEngine)
		c.notifyPhase(rep.ResultPhase, rep.NewEpoch)
		c.emitIssue(control.NewIssue(control.IssueNoAuthorizedDisplay))
	}
	return dispRev, stopped
}

// SubmitTextTurn sends a user text prompt paired with either the active offline sandbox observation
// or a live privacy-filtered physical screen observation.
func (c *SessionCore) SubmitTextTurn(ctx context.Context, text string, overlayInset domain.Point) (string, error) {
	c.opMu.Lock()
	eng := c.activeEngine
	pol := c.activePolicy
	sandboxID := c.activeSandboxID
	c.opMu.Unlock()

	if eng == nil || pol == nil {
		return "", ErrSessionNotActive
	}

	if sandboxID != "" {
		dispRev, targetRev := c.overlays.CurrentRevisions()
		obs, err := tutor.BuildSandboxObservation(sandboxID, tutor.FlyerObservationOptions{
			SessionID:       pol.SessionID(),
			Epoch:           eng.CurrentEpoch(),
			DisplayRevision: dispRev,
			TargetRevision:  targetRev,
			OverlayInset:    overlayInset,
		})
		if err != nil {
			return "", err
		}
		turnID, err := eng.SubmitTurn(ctx, tutor.TurnRequest{
			Text:              text,
			Observation:       &obs,
			ObservationSource: tutor.SourceOfflineSandbox,
		})
		if err != nil {
			c.emitIssue(control.ClassifyError(err))
			return "", err
		}
		return turnID, nil
	}

	var obsPtr *domain.ObservationSnapshot
	var src tutor.ObservationSource
	if pol.ScreenSharingAllowed() && c.observer != nil {
		obs, err := c.capturePhysicalForTurn(ctx, *pol, eng)
		if err != nil {
			return "", err
		}
		obsPtr = &obs
		src = tutor.SourcePhysicalCapture
	}
	turnID, err := eng.SubmitTurn(ctx, tutor.TurnRequest{
		Text:              text,
		Observation:       obsPtr,
		ObservationSource: src,
	})
	if err != nil {
		c.emitIssue(control.ClassifyError(err))
		return "", err
	}
	return turnID, nil
}

func (c *SessionCore) capturePhysicalForTurn(ctx context.Context, pol config.SessionPolicy, eng *tutor.TutorEngine) (domain.ObservationSnapshot, error) {
	if c.exclHealth.NeedsVerification() {
		if err := c.verifyExclusionHealth(ctx, pol, false); err != nil {
			return domain.ObservationSnapshot{}, err
		}
	}
	if !c.exclHealth.CanUpload() {
		c.emitIssue(control.NewIssue(control.IssueSelfPollutionDetected))
		return domain.ObservationSnapshot{}, tutor.ErrExclusionUnverified
	}

	probeGen := c.exclHealth.Generation()
	req := pol.CaptureRequest(1920)
	req.Epoch = eng.CurrentEpoch()
	out, err := c.observer.CaptureDetailed(ctx, req)
	if errors.Is(err, privacy.ErrCaptureBlockedSensitive) {
		c.AbortPTT(PTTSourceAny, 0, false)
		eng.SafetyStop(control.StopSourceSensitiveWindow, "sensitive window blocked capture")
		c.emitIssue(control.NewIssue(control.IssueSensitiveWindowPaused))
		return domain.ObservationSnapshot{}, err
	}
	dispRev, targetRev := c.overlays.CurrentRevisions()
	obsRev := max(out.DisplayRevision, dispRev)
	if errors.Is(err, privacy.ErrSelfPollutedCapture) || errors.Is(err, privacy.ErrExclusionFailed) {
		c.exclHealth.RecordObservation(probeGen, obsRev, out.Exclusion, out.SelfPollution, err)
		c.AbortPTT(PTTSourceAny, 0, false)
		eng.SafetyStop(control.StopSourceSelfPollution, "self-pollution or exclusion failure")
		c.emitIssue(control.NewIssue(control.IssueSelfPollutionDetected))
		return domain.ObservationSnapshot{}, err
	}
	health := c.exclHealth.RecordObservation(probeGen, obsRev, out.Exclusion, out.SelfPollution, err)
	if err != nil {
		c.emitIssue(control.ClassifyError(err))
		return domain.ObservationSnapshot{}, err
	}
	// Fail-closed on ANY state other than Healthy or Degraded (including Unknown/Verifying/Blocked; Pi P2-1).
	if health != privacy.HealthHealthy && health != privacy.HealthDegraded {
		c.AbortPTT(PTTSourceAny, 0, false)
		eng.SafetyStop(control.StopSourceSelfPollution, "exclusion health unverified or blocked")
		c.emitIssue(control.NewIssue(control.IssueSelfPollutionDetected))
		if health == privacy.HealthBlocked {
			return domain.ObservationSnapshot{}, privacy.ErrSelfPollutedCapture
		}
		return domain.ObservationSnapshot{}, tutor.ErrExclusionUnverified
	}
	if health == privacy.HealthDegraded {
		c.emitIssue(control.NewIssue(control.IssueExclusionDegraded))
	}
	snap := out.Snapshot
	if snap.DisplayRevision < dispRev {
		snap.DisplayRevision = dispRev
		snap.Layout.TopologyRevision = dispRev
	}
	if snap.TargetRevision < targetRev {
		snap.TargetRevision = targetRev
	}
	return snap, nil
}

// BeginPTT acquires the single-owner microphone lease after passing all fail-closed pre-gates
// (active session, MicAllowed, OS mic permission, non-SafetyPause, non-HealthBlocked, budget,
// and lease exclusivity) BEFORE opening microphone hardware (Pi P1-1, P1-2, ZCode P1-2).
// For PTTSourceGlobalToggle, freezes MaxTogglePTTDurationSec and arms an abort-only watchdog.
func (c *SessionCore) BeginPTT(source PTTSource) (uint64, error) {
	if source != PTTSourceLiveBar && source != PTTSourceGlobalToggle {
		return 0, fmt.Errorf("session: invalid PTT source %q", source)
	}

	c.opMu.Lock()
	eng := c.activeEngine
	pol := c.activePolicy
	maxSecs := c.cfg.Audio.MaxTogglePTTDurationSec
	trans := c.transitioning
	sandbox := c.activeSandboxID
	c.opMu.Unlock()

	if trans || eng == nil || pol == nil {
		c.emitIssue(control.NewIssue(control.IssueReauthorizationRequired))
		return 0, ErrSessionNotActive
	}
	if !pol.MicAllowed() {
		if sandbox != "" {
			c.emitIssue(control.Issue{
				Code:      control.IssueMicPermissionDenied,
				Severity:  control.IssueSeverityInfo,
				TitleZH:   "离线沙盒仅支持文字练习",
				TitleEN:   "Offline sandbox uses text prompts only",
				SummaryZH: "当前处于零权限离线练习模式，请使用「输入」发送练习问题，或先在设置配置提供方后点击「开始教学」使用语音。",
				SummaryEN: "You are in the zero-permission offline sandbox. Use Type to test prompts, or configure a provider and click Start Live for voice.",
				Actions: []control.IssueAction{
					{Kind: control.ActionOpenSettings, LabelZH: "打开设置", LabelEN: "Open Settings", Primary: true},
					{Kind: control.ActionDismiss, LabelZH: "关闭提示", LabelEN: "Dismiss"},
				},
				OccurredAt: c.nowFn().UTC(),
			})
			return 0, ErrPTTBlockedSafety
		}
		if pol.Provider() == config.ProviderCustom && !pol.Speech().CanTranscribeAudio() {
			c.emitIssue(control.Issue{
				Code:      control.IssueMicPermissionDenied,
				Severity:  control.IssueSeverityInfo,
				TitleZH:   "自定义 HTTP 模型仅支持文字与截图输入",
				TitleEN:   "Custom HTTP models use text + screenshot input only",
				SummaryZH: "当前自定义模型不支持原始语音流，请点击「输入」发送文字问题，或在设置中切换通义千问 / Gemini Live / OpenAI Realtime 以启用语音。",
				SummaryEN: "Custom OpenAI/Anthropic HTTP endpoints do not accept raw PCM audio. Click Type to send text questions, or switch to Qwen / Gemini Live / OpenAI Realtime for voice.",
				Actions: []control.IssueAction{
					{Kind: control.ActionOpenSettings, LabelZH: "切换模型", LabelEN: "Switch Model", Primary: true},
					{Kind: control.ActionDismiss, LabelZH: "关闭提示", LabelEN: "Dismiss"},
				},
				OccurredAt: c.nowFn().UTC(),
			})
			return 0, tutor.ErrAudioInputNotSupported
		}
		c.emitIssue(control.NewIssue(control.IssueMicPermissionDenied))
		return 0, ErrPTTBlockedSafety
	}
	phase := eng.Phase()
	if phase == control.SessionPhaseStopped || phase == control.SessionPhaseStoppedForSafety {
		return 0, ErrPTTBlockedSafety
	}
	if sandbox == "" && pol.ScreenSharingAllowed() && c.exclHealth.Snapshot().State == privacy.HealthBlocked {
		c.emitIssue(control.NewIssue(control.IssueSelfPollutionDetected))
		return 0, ErrPTTBlockedSafety
	}
	if !c.queryPermissions().MicGranted() {
		c.emitIssue(control.NewIssue(control.IssueMicPermissionDenied))
		return 0, ErrPTTBlockedSafety
	}
	if b := eng.BudgetSnapshot(); b.Exhausted {
		c.emitIssue(control.NewIssue(control.IssueBudgetHardLimitReached))
		return 0, ErrPTTBlockedSafety
	}

	ep := eng.CurrentEpoch()
	sid := pol.SessionID()
	if maxSecs < 5 {
		maxSecs = 45
	}
	frozenMaxDur := time.Duration(maxSecs) * time.Second

	c.pttMu.Lock()
	if c.pttLease.Active {
		c.pttMu.Unlock()
		return 0, ErrPTTLeaseConflict
	}
	c.pttTokenSeq++
	token := c.pttTokenSeq
	lease := PTTLease{
		Active:      true,
		Source:      source,
		SessionID:   sid,
		Epoch:       ep,
		Token:       token,
		MaxDuration: frozenMaxDur,
		StartedAt:   c.nowFn(),
	}
	c.pttLease = lease
	c.pttMu.Unlock()

	if c.mic != nil {
		if err := c.mic.Start(sid, ep); err != nil {
			c.pttMu.Lock()
			if c.pttLease.Active && c.pttLease.Token == token {
				c.pttLease = PTTLease{}
			}
			c.pttMu.Unlock()
			c.emitIssue(control.ClassifyError(err))
			return 0, err
		}
	}

	// Codex P1-2: Re-verify lease ownership under pttMu AFTER c.mic.Start returns; if StopSession
	// or AbortPTT revoked this lease while audio hardware was opening, abort hardware cleanly and
	// NEVER publish MediaListening or OnPTTChanged(true)!
	c.pttMu.Lock()
	stillOwned := c.pttLease.Active && c.pttLease.Token == token
	if !stillOwned {
		c.pttMu.Unlock()
		if c.mic != nil {
			c.mic.Abort()
		}
		return 0, ErrPTTBlockedSafety
	}
	// Arm abort-only watchdog for Global Toggle hotkey (Pi P1-2, P1-5: NEVER auto-commits a paid turn!).
	if source == PTTSourceGlobalToggle {
		c.pttWatchdogSeq++
		wSeq := c.pttWatchdogSeq
		c.pttWatchdog = time.AfterFunc(frozenMaxDur, func() {
			c.onToggleWatchdogExpired(token, wSeq)
		})
	}
	c.pttMu.Unlock()

	c.state.SetMedia(control.MediaListening)
	if c.cb.OnPTTChanged != nil {
		c.cb.OnPTTChanged(true, source)
	}
	return token, nil
}

// onToggleWatchdogExpired atomically consumes the matching lease inside ONE pttMu acquisition
// (eliminating the check-then-abort TOCTOU gap; Pi P1-5) and strictly aborts without committing.
func (c *SessionCore) onToggleWatchdogExpired(token uint64, wSeq uint64) {
	c.pttMu.Lock()
	if !c.pttLease.Active || c.pttLease.Source != PTTSourceGlobalToggle || c.pttLease.Token != token || c.pttWatchdogSeq != wSeq {
		c.pttMu.Unlock()
		return
	}
	c.pttLease = PTTLease{}
	if c.pttWatchdog != nil {
		c.pttWatchdog.Stop()
		c.pttWatchdog = nil
	}
	c.pttMu.Unlock()

	if c.mic != nil {
		c.mic.Abort()
	}
	c.state.SetMedia(control.MediaMuted)
	if c.cb.OnPTTChanged != nil {
		c.cb.OnPTTChanged(false, PTTSourceGlobalToggle)
	}
	c.emitIssue(control.NewIssue(control.IssueTogglePTTTimeout))
}

// CommitPTT ends and submits the active microphone turn ONLY if:
//  1. source+token match the active lease owner (non-owners are a strict no-op);
//  2. Global Toggle hard MaxDuration has NOT elapsed (checked atomically under pttMu using nowFn(); Pi P1-5);
//  3. epoch, session phase, and ExclusionHealth/sensitive gates remain valid.
//
// Any timeout or safety degradation downgrades cleanly to Abort without submitting a paid turn.
func (c *SessionCore) CommitPTT(ctx context.Context, source PTTSource, token uint64) (string, bool, error) {
	c.pttMu.Lock()
	if !c.pttLease.Active || c.pttLease.Source != source || (token != 0 && c.pttLease.Token != token) {
		c.pttMu.Unlock()
		return "", false, nil // Non-owner no-op.
	}
	lease := c.pttLease
	c.pttLease = PTTLease{}
	if c.pttWatchdog != nil {
		c.pttWatchdog.Stop()
		c.pttWatchdog = nil
	}
	timedOut := lease.Source == PTTSourceGlobalToggle && lease.MaxDuration > 0 && c.nowFn().Sub(lease.StartedAt) > lease.MaxDuration
	c.pttMu.Unlock()

	c.state.SetMedia(control.MediaMuted)
	if c.cb.OnPTTChanged != nil {
		c.cb.OnPTTChanged(false, source)
	}

	if timedOut {
		if c.mic != nil {
			c.mic.Abort()
		}
		c.emitIssue(control.NewIssue(control.IssueTogglePTTTimeout))
		return "", false, ErrPTTBlockedSafety
	}

	c.opMu.Lock()
	eng := c.activeEngine
	pol := c.activePolicy
	trans := c.transitioning
	sandbox := c.activeSandboxID
	c.opMu.Unlock()

	if trans || eng == nil || pol == nil || eng.CurrentEpoch() != lease.Epoch || pol.SessionID() != lease.SessionID ||
		eng.Phase() == control.SessionPhaseStopped || eng.Phase() == control.SessionPhaseStoppedForSafety ||
		(sandbox == "" && pol.ScreenSharingAllowed() && !c.exclHealth.CanUpload()) {
		if c.mic != nil {
			c.mic.Abort()
		}
		return "", false, ErrPTTBlockedSafety
	}

	var frames []tutor.AudioFrame
	if c.mic != nil {
		var err error
		frames, err = c.mic.StopAndCommit()
		if err != nil {
			c.emitIssue(control.ClassifyError(err))
			return "", false, err
		}
	}
	if len(frames) == 0 {
		return "", false, nil
	}

	var obsPtr *domain.ObservationSnapshot
	var obsSrc tutor.ObservationSource
	if sandbox == "" && pol.ScreenSharingAllowed() && c.observer != nil {
		obs, err := c.capturePhysicalForTurn(ctx, *pol, eng)
		if err != nil {
			return "", false, err
		}
		obsPtr = &obs
		obsSrc = tutor.SourcePhysicalCapture
	}

	turnID, err := eng.SubmitTurn(ctx, tutor.TurnRequest{
		AudioFrames:       frames,
		Observation:       obsPtr,
		ObservationSource: obsSrc,
	})
	if err != nil {
		c.emitIssue(control.ClassifyError(err))
		return "", false, err
	}
	return turnID, true, nil
}

// AbortPTT immediately cancels an active microphone lease WITHOUT submitting a model turn.
//   - source == PTTSourceAny aborts any active lease (used by Stop/Safety/EpochRevoke).
//   - source == PTTSourceLiveBar only aborts LiveBar-owned leases (blur/hide never kills Global Toggle!).
//   - isWatchdogTimeout == true emits IssueTogglePTTTimeout.
func (c *SessionCore) AbortPTT(source PTTSource, token uint64, isWatchdogTimeout bool) bool {
	c.pttMu.Lock()
	if !c.pttLease.Active {
		c.pttMu.Unlock()
		return false
	}
	if source != PTTSourceAny && c.pttLease.Source != source {
		c.pttMu.Unlock()
		return false
	}
	if token != 0 && c.pttLease.Token != token {
		c.pttMu.Unlock()
		return false
	}
	owner := c.pttLease.Source
	c.pttLease = PTTLease{}
	if c.pttWatchdog != nil {
		c.pttWatchdog.Stop()
		c.pttWatchdog = nil
	}
	c.pttMu.Unlock()

	if c.mic != nil {
		c.mic.Abort()
	}
	c.state.SetMedia(control.MediaMuted)
	if c.cb.OnPTTChanged != nil {
		c.cb.OnPTTChanged(false, owner)
	}
	if isWatchdogTimeout {
		c.emitIssue(control.NewIssue(control.IssueTogglePTTTimeout))
	}
	return true
}

// FeedHandsFreeFrame feeds one 20ms PCM16LE mic frame through EchoGate + EnergyVAD when
// optional hands-free mode is explicitly enabled in the frozen SessionPolicy (Pi P2-8):
//   - Suppresses acoustic speaker echo during playback + unified 180ms tail unless BargeInOverride fires.
//   - Triggers InterruptReply on high-energy BargeInOverride during playback.
//   - Buffers active utterance frames with bound SessionID+Epoch and submits on VADSpeechEnded.
//   - Strictly aborts and emits IssueTogglePTTTimeout on VADMaxDurationHit (never auto-commits).
func (c *SessionCore) FeedHandsFreeFrame(ctx context.Context, epoch uint64, pcm16 []byte) (media.EchoGateDecision, string, error) {
	c.opMu.Lock()
	eng := c.activeEngine
	pol := c.activePolicy
	trans := c.transitioning
	sandbox := c.activeSandboxID
	c.opMu.Unlock()

	if trans || eng == nil || pol == nil || !pol.HandsFreeAllowed() || epoch == 0 || eng.CurrentEpoch() != epoch {
		return media.EchoGateDecision{Suppressed: true}, "", nil
	}
	if eng.Phase() == control.SessionPhaseStopped || eng.Phase() == control.SessionPhaseStoppedForSafety {
		return media.EchoGateDecision{Suppressed: true}, "", nil
	}

	dec := c.echoGate.ProcessFrame(epoch, pcm16)
	if dec.Suppressed {
		return dec, "", nil
	}

	if dec.BargeInOverride {
		rep := c.InterruptReply(control.StopSourceNewPTT, "hands-free high-energy barge-in")
		epoch = rep.NewEpoch
		c.resetHandsFreeBuffers(epoch)
		return dec, "", nil
	}

	switch dec.VAD.Transition {
	case media.VADSpeechStarted, media.VADSpeechContinuing:
		c.hfMu.Lock()
		if c.hfEpoch != epoch {
			c.hfEpoch = epoch
			c.hfFrames = nil
		}
		if len(c.hfFrames) < 6000 {
			c.hfFrames = append(c.hfFrames, tutor.AudioFrame{
				SessionID: pol.SessionID(),
				Epoch:     epoch,
				PCM16:     slices.Clone(pcm16),
			})
		}
		c.hfMu.Unlock()
		return dec, "", nil

	case media.VADUtteranceTooShort:
		c.resetHandsFreeBuffers(epoch)
		return dec, "", nil

	case media.VADMaxDurationHit:
		c.resetHandsFreeBuffers(epoch)
		c.emitIssue(control.NewIssue(control.IssueTogglePTTTimeout))
		return dec, "", ErrPTTBlockedSafety

	case media.VADSpeechEnded:
		c.hfMu.Lock()
		frames := slices.Clone(c.hfFrames)
		c.hfFrames = nil
		c.hfMu.Unlock()
		if len(frames) == 0 {
			return dec, "", nil
		}
		var obsPtr *domain.ObservationSnapshot
		var obsSrc tutor.ObservationSource
		if sandbox == "" && pol.ScreenSharingAllowed() && c.observer != nil {
			obs, err := c.capturePhysicalForTurn(ctx, *pol, eng)
			if err != nil {
				return dec, "", err
			}
			obsPtr = &obs
			obsSrc = tutor.SourcePhysicalCapture
		}
		turnID, err := eng.SubmitTurn(ctx, tutor.TurnRequest{
			AudioFrames:       frames,
			Observation:       obsPtr,
			ObservationSource: obsSrc,
		})
		if err != nil {
			c.emitIssue(control.ClassifyError(err))
			return dec, "", err
		}
		return dec, turnID, nil
	}
	return dec, "", nil
}

func (c *SessionCore) resetHandsFreeBuffers(newEpoch uint64) {
	c.hfMu.Lock()
	c.hfEpoch = newEpoch
	c.hfFrames = nil
	c.hfMu.Unlock()
}

// InterruptReply pauses the current model response (mutes TTS, clears overlays, bumps epoch)
// while keeping the active session alive for the next user turn.
func (c *SessionCore) InterruptReply(source control.StopSource, detail string) control.StopReport {
	c.AbortPTT(PTTSourceAny, 0, false)
	c.opMu.Lock()
	eng := c.activeEngine
	c.opMu.Unlock()

	if eng != nil {
		rep := eng.InterruptReply(source, detail)
		c.echoGate.Reset(rep.NewEpoch)
		c.resetHandsFreeBuffers(rep.NewEpoch)
		c.notifyPhase(rep.ResultPhase, rep.NewEpoch)
		return rep
	}
	ep := c.epochs.Revoke(domain.RevokeEscPause, detail).NewEpoch
	c.overlays.ClearAll(ep)
	c.echoGate.Reset(ep)
	c.resetHandsFreeBuffers(ep)
	c.notifyPhase(control.SessionPhasePaused, ep)
	return control.StopReport{NewEpoch: ep, Source: source, Mode: control.StopModeInterruptReply, ResultPhase: control.SessionPhasePaused}
}

// StopSession terminates the active session completely (EndSession): synchronously cuts PTT,
// mutes audio, clears overlays, and revokes epoch (<1ms), then closes the network provider
// asynchronously so the UI main thread never freezes (Pi P2-3).
func (c *SessionCore) StopSession(source control.StopSource, detail string) control.StopReport {
	c.overlays.SetSharingActive(false)
	c.AbortPTT(PTTSourceAny, 0, false)
	c.opMu.Lock()
	eng := c.activeEngine
	c.activeEngine = nil
	c.activePolicy = nil
	c.activeSandboxID = ""
	c.opMu.Unlock()

	var rep control.StopReport
	if eng != nil {
		rep = eng.StopSession(source, detail)
		c.closeEngineAsync(eng)
	} else {
		ep := c.epochs.Revoke(domain.RevokeEscTerminate, detail).NewEpoch
		c.overlays.ClearAll(ep)
		rep = control.StopReport{NewEpoch: ep, Source: source, Mode: control.StopModeEndSession, ResultPhase: control.SessionPhaseStopped}
	}
	c.echoGate.Reset(rep.NewEpoch)
	c.resetHandsFreeBuffers(rep.NewEpoch)
	c.notifyPhase(rep.ResultPhase, rep.NewEpoch)
	return rep
}

// GradeSandbox performs pure read-only deterministic grading of rendered OverlayManager annotations
// WITHOUT mutating funnel counters or writing onboarding.json (safe for polling loops; Pi P2-9).
func (c *SessionCore) GradeSandbox(sandboxID string, overlayInset domain.Point) tutor.SandboxResult {
	spec, ok := tutor.SandboxByID(sandboxID)
	if !ok {
		return tutor.SandboxResult{SandboxID: sandboxID}
	}
	_, cmds, _ := c.overlays.SnapshotDisplay(spec.DisplayID)
	return tutor.VerifySandboxAnnotations(spec.ID, cmds, overlayInset)
}

// VerifySandbox deterministically grades rendered OverlayManager annotations for sandboxID
// and records completion once into OnboardingMachine + OnboardingStore.
func (c *SessionCore) VerifySandbox(sandboxID string, overlayInset domain.Point) tutor.SandboxResult {
	res := c.GradeSandbox(sandboxID, overlayInset)
	if _, ok := tutor.SandboxByID(sandboxID); !ok {
		return res
	}

	c.opMu.Lock()
	c.onboarding.RecordSandboxResult(res.SandboxID, res.Passed)
	_ = c.persistOnboardingLocked(c.onboarding.State())
	c.opMu.Unlock()

	if c.cb.OnSandboxVerified != nil {
		c.cb.OnSandboxVerified(res)
	}
	return res
}

// Close shuts down any active TutorEngine, pending async closes, microphone, observer, and audio sink cleanly (Pi P2-4).
func (c *SessionCore) Close() {
	c.overlays.SetSharingActive(false)
	c.AbortPTT(PTTSourceAny, 0, false)

	c.opMu.Lock()
	if c.closed {
		c.opMu.Unlock()
		return
	}
	c.closed = true
	eng := c.activeEngine
	c.activeEngine = nil
	c.activePolicy = nil
	c.opMu.Unlock()

	if eng != nil {
		_ = eng.Close()
	}
	c.closeWg.Wait()
	if c.mic != nil {
		_ = c.mic.Close()
	}
	if c.observer != nil {
		_ = c.observer.Close()
	}
	if closer, ok := c.audio.(io.Closer); ok && closer != nil {
		_ = closer.Close()
	}
}

func (c *SessionCore) buildEngineCallbacks(sandboxID string) tutor.Callbacks {
	return tutor.Callbacks{
		OnTranscriptDelta: func(ep uint64, turnID, delta string) {
			if c.cb.OnTranscriptDelta != nil {
				c.cb.OnTranscriptDelta(ep, turnID, delta)
			}
		},
		OnTranscriptDone: func(ep uint64, turnID, full string) {
			if c.cb.OnTranscriptDone != nil {
				c.cb.OnTranscriptDone(ep, turnID, full)
			}
		},
		OnTurnComplete: func(ep uint64, turnID string) {
			if sandboxID != "" {
				var inset domain.Point
				if spec, ok := tutor.SandboxByID(sandboxID); ok {
					if geom, ok := c.overlays.DisplayOverlayGeometry(spec.DisplayID); ok {
						inset = geom.OverlayInset
					}
				}
				c.VerifySandbox(sandboxID, inset)
			}
		},
		OnWarning: func(code, _ string) {
			switch code {
			case "budget_soft_warning":
				c.emitIssue(control.NewIssue(control.IssueBudgetSoftWarning))
			case "budget_hard_limit":
				c.emitIssue(control.NewIssue(control.IssueBudgetHardLimitReached))
			}
		},
		OnError: func(err error) {
			if err != nil {
				c.emitIssue(control.ClassifyError(err))
			}
		},
		OnStopReport: func(rep control.StopReport) {
			if rep.ResultPhase == control.SessionPhaseStopped || rep.ResultPhase == control.SessionPhaseStoppedForSafety {
				c.overlays.SetSharingActive(false)
			}
			c.notifyPhase(rep.ResultPhase, rep.NewEpoch)
		},
	}
}

func (c *SessionCore) queryPermissions() control.PermissionSnapshot {
	if c.permissions == nil {
		return control.PermissionSnapshot{
			ScreenRecording: "not_required",
			Microphone:      "not_required",
		}
	}
	snap, err := c.permissions.CheckAll()
	if err != nil {
		return control.PermissionSnapshot{
			ScreenRecording: "unknown",
			Microphone:      "unknown",
		}
	}
	return snap
}

func (c *SessionCore) persistOnboardingLocked(st control.OnboardingState) error {
	if c.onbStore == nil {
		return nil
	}
	return c.onbStore.Save(st)
}

func (c *SessionCore) emitIssue(iss control.Issue) {
	if c.cb.OnIssue != nil {
		c.cb.OnIssue(iss)
	}
}

func (c *SessionCore) clearIssue() {
	if c.cb.OnIssueCleared != nil {
		c.cb.OnIssueCleared()
	}
}

func (c *SessionCore) notifyPhase(phase control.SessionPhase, ep uint64) {
	if c.cb.OnPhaseChanged != nil {
		c.cb.OnPhaseChanged(phase, ep)
	}
}

// SetExtraExcludePIDs dynamically updates auxiliary Dive Makeup helper PIDs (e.g. dive-approval
// during controlled execution) on the underlying capture observer so approval windows never
// trigger capture self-pollution (ADR-0004).
func (c *SessionCore) SetExtraExcludePIDs(pids []int) {
	type extraPIDExcluder interface {
		SetExtraExcludePIDs([]int)
	}
	if ex, ok := c.observer.(extraPIDExcluder); ok {
		ex.SetExtraExcludePIDs(pids)
	}
}

// IsExclusionVerified reports whether capture-side own-window exclusion is currently verified.
func (c *SessionCore) IsExclusionVerified() bool {
	if c.exclHealth == nil {
		return false
	}
	snap := c.exclHealth.Snapshot()
	return snap.State == privacy.HealthHealthy && snap.LastExclusionState == privacy.ExclusionVerified
}

// SetReplayVisible records whether the Native GPU Replay window is currently shown under opMu
// so StartLiveSession and Replay visibility checks are strictly serialized (Codex P1-1, P1-25).
func (c *SessionCore) SetReplayVisible(visible bool) {
	c.opMu.Lock()
	c.replayVisible.Store(visible)
	c.opMu.Unlock()
}

// SuspendSharingForReplay halts active LIVE desktop screen sharing fail-closed before revealing Replay
// whenever capture-side exclusion has not yet been verified, while preserving offline zero-capture
// sandboxes intact (AGENTS.md §2.4, Codex P1-25 & P2-08).
func (c *SessionCore) SuspendSharingForReplay(reason string) bool {
	c.opMu.Lock()
	isLiveSharing := c.activePolicy != nil && c.activeSandboxID == "" && c.activePolicy.ScreenSharingAllowed()
	inTransition := c.transitioning
	c.opMu.Unlock()
	if inTransition {
		return false
	}
	if isLiveSharing {
		c.StopSession(control.StopSourceSelfPollution, reason)
	}
	c.opMu.Lock()
	stillLive := c.activePolicy != nil && c.activeSandboxID == "" && c.activePolicy.ScreenSharingAllowed()
	c.opMu.Unlock()
	return !stillLive
}
