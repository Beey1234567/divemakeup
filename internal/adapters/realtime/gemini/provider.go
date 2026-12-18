package gemini

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

const (
	defaultDialTimeout      = 15 * time.Second
	defaultHandshakeTimeout = 10 * time.Second
	defaultWriteTimeout     = 10 * time.Second
	defaultEmitTimeout      = 5 * time.Second
	defaultDrainTimeout     = 2 * time.Second
	defaultBaseContextTok   = 512
	eventChannelSize        = 128
	ctrlQueueSize           = 32
	mediaQueueSize          = 64
	maxCancelledCallsRetain = 128
	maxDrainingResponses    = 4
	maxSettledHistory       = 16
)

var (
	// ErrProviderClosed reports an operation attempted on a closed Gemini provider.
	ErrProviderClosed = errors.New("gemini: provider is closed")

	// ErrNotConnected reports a SubmitTurn before Connect() completed or after fatal disconnect.
	ErrNotConnected = errors.New("gemini: provider is not connected")

	// ErrAlreadyUsed reports a duplicate caller Connect() on a single-use Gemini provider.
	ErrAlreadyUsed = errors.New("gemini: provider is single-use; create a fresh instance to reconnect")

	// ErrEpochRevoked reports a SubmitTurn targeting an epoch already revoked by Stop/CancelTurn.
	ErrEpochRevoked = errors.New("gemini: turn epoch already revoked")

	// ErrTurnAlreadyActive reports a concurrent SubmitTurn while an active turn is still in flight.
	ErrTurnAlreadyActive = errors.New("gemini: another turn is already active")

	// ErrMissingSecretReader reports a Gemini provider constructed without a config.SecretReader.
	ErrMissingSecretReader = errors.New("gemini: SecretReader is required")
)

// Compile-time assertions verifying Provider implements realtime.Provider plus optional
// synchronous epoch revocation and Gemini retained-context exposure estimation hooks.
var (
	_ realtime.Provider = (*Provider)(nil)
	_ interface {
		RevokeEpochSync(revokedEpoch, newEpoch uint64)
	} = (*Provider)(nil)
	_ interface {
		EstimateTurnExposure(text string, audioBytes int64, hasImage bool) (int64, int64, float64)
	} = (*Provider)(nil)
)

// Options configures a Gemini 4 Live provider instance.
// Custom endpoints and custom HTTP transports are intentionally absent in production so
// redirects and unapproved hosts can never bypass the verified EndpointGeminiLive allowlist.
type Options struct {
	Secrets                  config.SecretReader
	Budget                   *control.SessionBudget
	Voice                    string
	Instructions             string
	MaxOutputTokens          int
	ReadLimitBytes           int64
	DialTimeout              time.Duration
	HandshakeTimeout         time.Duration
	WriteTimeout             time.Duration
	EmitTimeout              time.Duration
	DrainTimeout             time.Duration
	MinVideoFrameInterval    time.Duration
	SoftRotationInterval     time.Duration
	GoAwaySafetyMargin       time.Duration
	CompressionTriggerTokens int64
	CompressionTargetTokens  int64
	NowFn                    func() time.Time
}

type frameKind uint8

const (
	frameControl frameKind = iota
	frameVideo
	frameActivityStart
	frameAudioChunk
	frameTextInput
	frameActivityEnd
	frameToolResponse
	frameInterrupt
)

type outboundFrame struct {
	connGen    uint64
	turnSeq    uint64
	epoch      uint64
	kind       frameKind
	toolCallID string
	sendCtx    context.Context
	payload    []byte
}

type handshakePhase uint8

const (
	hsAwaitingSetupComplete handshakePhase = iota
	hsDone
)

type handshakeWaiter struct {
	mu      sync.Mutex
	phase   handshakePhase
	readyCh chan struct{}
	errCh   chan error
}

func newHandshakeWaiter() *handshakeWaiter {
	return &handshakeWaiter{
		phase:   hsAwaitingSetupComplete,
		readyCh: make(chan struct{}),
		errCh:   make(chan error, 1),
	}
}

func (h *handshakeWaiter) onSetupComplete() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.phase != hsAwaitingSetupComplete {
		return
	}
	h.phase = hsDone
	close(h.readyCh)
}

func (h *handshakeWaiter) fail(err error) {
	h.mu.Lock()
	select {
	case h.errCh <- err:
	default:
	}
	h.mu.Unlock()
}

type turnPhase uint8

const (
	phaseUploading turnPhase = iota
	phaseAwaitingResponse
	phaseGenerating
	phaseCancelling
	phaseTerminal
)

type geminiTurnState struct {
	seq                  uint64
	sessionID            string
	turnID               string
	epoch                uint64
	phase                turnPhase
	obsID                string
	displayRev           uint64
	targetRev            uint64
	defaultTileID        string
	activityEndSent      bool
	writeInFlight        bool
	cancelSendAfterWrite bool
	audioWasStreamed     bool
	hasOutputTranscr     bool
	callsInTurn          int
	usageSeq             uint64
	reportedInTokens     int64
	reportedOutTokens    int64
	reportedCostUSD      float64
	seenCalls            map[string]struct{}
	submitCtx            context.Context
	submitCancel         context.CancelFunc
	sendCtx              context.Context
	sendCancel           context.CancelFunc
}

func (t *geminiTurnState) cancelContexts() {
	if t == nil {
		return
	}
	if t.submitCancel != nil {
		t.submitCancel()
	}
	if t.sendCancel != nil {
		t.sendCancel()
	}
}

// billingSlot tracks cumulative per-turn token and monetary accounting for active, draining,
// and recently settled turns so mixed-modality deltas and late usage are attributed accurately
// (Codex P0-02, P1-01, P1-02).
type billingSlot struct {
	seq               uint64
	sessionID         string
	turnID            string
	epoch             uint64
	usageSeq          uint64
	reportedInTokens  int64
	reportedOutTokens int64
	reportedCostUSD   float64
	sawInterrupted    bool
	drainTimer        *time.Timer
}

// connInstance encapsulates one WebSocket connection generation with dedicated queues,
// generation-scoped handshake and tool-cancellation tracking, and explicit goroutine lifecycle
// so stale frames, handles, or workers can NEVER cross connection rotations.
type connInstance struct {
	gen       uint64
	conn      *websocket.Conn
	ctx       context.Context
	cancel    context.CancelFunc
	ctrlOut   chan outboundFrame
	mediaOut  chan outboundFrame
	doneCh    chan struct{}
	wg        sync.WaitGroup
	handshake *handshakeWaiter

	toolMu           sync.Mutex
	pendingToolCalls map[string]struct{}
	cancelledCalls   map[string]struct{}
	cancelledOrder   []string
}

func (c *connInstance) markToolPending(id string) {
	c.toolMu.Lock()
	c.pendingToolCalls[id] = struct{}{}
	c.toolMu.Unlock()
}

func (c *connInstance) finishToolPending(id string) {
	c.toolMu.Lock()
	delete(c.pendingToolCalls, id)
	c.toolMu.Unlock()
}

func (c *connInstance) recordToolCancelled(id string) {
	c.toolMu.Lock()
	defer c.toolMu.Unlock()
	if _, exists := c.cancelledCalls[id]; exists {
		return
	}
	// Evict oldest ONLY if NOT currently pending (never revive an in-flight cancelled call - Codex P1-08).
	if len(c.cancelledOrder) >= maxCancelledCallsRetain {
		for idx, cand := range c.cancelledOrder {
			if _, pending := c.pendingToolCalls[cand]; !pending {
				copy(c.cancelledOrder[idx:], c.cancelledOrder[idx+1:])
				c.cancelledOrder[len(c.cancelledOrder)-1] = ""
				c.cancelledOrder = c.cancelledOrder[:len(c.cancelledOrder)-1]
				delete(c.cancelledCalls, cand)
				break
			}
		}
	}
	c.cancelledCalls[id] = struct{}{}
	c.cancelledOrder = append(c.cancelledOrder, id)
}

func (c *connInstance) isToolCancelled(id string) bool {
	if id == "" {
		return false
	}
	c.toolMu.Lock()
	_, ok := c.cancelledCalls[id]
	c.toolMu.Unlock()
	return ok
}

type rotationRequest struct {
	reason           string
	gen              uint64
	mustResetContext bool
}

// Provider implements realtime.Provider for Google Gemini 4 Live (BidiGenerateContent) with
// synchronous revocation through wire transmission, separated outbound/inbound turn ownership,
// retained-context spending admission, exact cumulative monetary delta billing, generation-scoped
// tool cancellation, and single-flight GoAway / 9-minute soft rotation / 1008 idle recovery.
type Provider struct {
	opts  Options
	nowFn func() time.Time

	// Strictly unexported package-local test hooks (production callers NEVER bypass verified endpoints/TLS/1 FPS).
	testDialURL          string
	testHTTPClient       *http.Client
	testWriteGate        func(kind frameKind)
	testMinVideoInterval time.Duration

	mu                     sync.Mutex
	used                   bool
	connected              bool
	closed                 bool
	rotating               bool
	rotateDoneCh           chan struct{}
	drainingForGoAway      bool
	goAwayDeadline         time.Time
	dirtyConnGen           uint64
	dirtyClearedCh         chan struct{}
	hasQueuedRot           bool
	queuedRotReason        string
	queuedRotGen           uint64
	queuedMustReset        bool
	pendingRotation        bool
	pendingRotationReason  string
	pendingMustReset       bool
	connGen                uint64
	rotatedGen             uint64
	policy                 config.SessionPolicy
	officialURL            string
	normalizedModel        string
	budget                 *control.SessionBudget
	maxRevokedEpoch        uint64
	latestKnownEpoch       uint64
	nextTurnSeq            uint64
	invalidatedTurnSeq     uint64
	wireActivityOpen       bool
	wireAudioDirtyTurnSeq  uint64
	lastActivityEndTurnSeq uint64
	lastVideoSentAt        time.Time
	retainedContextTokens  int64

	activeConn     *connInstance
	failedInsts    []*connInstance
	activeTurn     *geminiTurnState
	drainingQueue  []*billingSlot
	settledHistory []*billingSlot

	// Session resumption handle treated strictly as an ephemeral session secret:
	// held in mutable []byte, zeroed on consumption/invalidation/Close, never logged or persisted.
	// Note: conversion to Go string during JSON marshaling creates an immutable copy in runtime heap;
	// owned mutable buffers are zeroed on best-effort basis.
	resumeHandle []byte
	resumable    bool

	goAwayMu        sync.Mutex
	goAwayTimer     *time.Timer
	goAwayHardTimer *time.Timer

	// Exclusive panic-free event-channel lifecycle synchronization (Codex P1-03, P1-10).
	emitMu          sync.Mutex
	eventsClosing   bool
	emitWG          sync.WaitGroup
	closeEventsOnce sync.Once

	rotateCount  atomic.Uint64
	events       chan realtime.Event
	rotateWakeCh chan struct{}
	closeCh      chan struct{}
	closeOnce    sync.Once
	coordWG      sync.WaitGroup
	connWG       sync.WaitGroup
}

// NewProvider validates required options and constructs a single-use Gemini Live provider.
func NewProvider(opts Options) (*Provider, error) {
	if opts.Secrets == nil {
		return nil, ErrMissingSecretReader
	}
	if opts.MaxOutputTokens <= 0 {
		opts.MaxOutputTokens = DefaultMaxOutputTokens
	}
	if opts.ReadLimitBytes <= 0 {
		opts.ReadLimitBytes = DefaultReadLimitBytes
	}
	if opts.DialTimeout <= 0 {
		opts.DialTimeout = defaultDialTimeout
	}
	if opts.HandshakeTimeout <= 0 {
		opts.HandshakeTimeout = defaultHandshakeTimeout
	}
	if opts.WriteTimeout <= 0 {
		opts.WriteTimeout = defaultWriteTimeout
	}
	if opts.EmitTimeout <= 0 {
		opts.EmitTimeout = defaultEmitTimeout
	}
	if opts.DrainTimeout <= 0 {
		opts.DrainTimeout = defaultDrainTimeout
	}
	// Production ceiling strictly enforces >= 1 FPS (1s minimum interval) regardless of public Option value (Codex P2-02).
	if opts.MinVideoFrameInterval < DefaultMinVideoFrameInterval {
		opts.MinVideoFrameInterval = DefaultMinVideoFrameInterval
	}
	if opts.SoftRotationInterval <= 0 {
		opts.SoftRotationInterval = DefaultSoftRotationInterval
	}
	if opts.GoAwaySafetyMargin <= 0 {
		opts.GoAwaySafetyMargin = DefaultGoAwaySafetyMargin
	}
	if opts.CompressionTriggerTokens <= 0 {
		opts.CompressionTriggerTokens = DefaultCompressionTriggerTokens
	}
	if opts.CompressionTargetTokens <= 0 {
		opts.CompressionTargetTokens = DefaultCompressionTargetTokens
	}
	nowFn := opts.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Provider{
		opts:                  opts,
		nowFn:                 nowFn,
		budget:                opts.Budget,
		retainedContextTokens: defaultBaseContextTok,
		events:                make(chan realtime.Event, eventChannelSize),
		rotateWakeCh:          make(chan struct{}, 1),
		closeCh:               make(chan struct{}),
	}, nil
}

func (p *Provider) effectiveMinVideoInterval() time.Duration {
	if p.testMinVideoInterval > 0 {
		return p.testMinVideoInterval
	}
	return p.opts.MinVideoFrameInterval
}

func (p *Provider) Name() string {
	return ProviderName
}

// SetBudget binds the session's authoritative SessionBudget (invoked automatically by TutorEngine).
func (p *Provider) SetBudget(b *control.SessionBudget) {
	p.mu.Lock()
	p.budget = b
	p.mu.Unlock()
}

// RotationCount returns the number of completed internal seamless connection rotations.
func (p *Provider) RotationCount() uint64 {
	return p.rotateCount.Load()
}

func (p *Provider) Capabilities() realtime.ProviderCapabilities {
	return realtime.ProviderCapabilities{
		SupportsOnDemandTurnImage:     true,
		SupportsContinuousVideo:       true,
		SupportsAudioInput:            true,
		SupportsAudioOutput:           true,
		SupportsStructuredAnnotations: true,
		SupportsSessionResumption:     true,
		SupportsResponseCancel:        true,
		SupportsAudioTruncate:         false,
		SupportsTextTurn:              true,
		UserTranscriptCap:             realtime.UserTranscriptStreamingPartial,
		MaxImageBase64Bytes:           MaxImageBase64Bytes,
		TargetMicSampleRate:           InputSampleRateHz,
		OutputSampleRate:              OutputSampleRateHz,
	}
}

// EstimateTurnExposure computes a conservative pre-flight worst-case budget exposure for Gemini
// Live including retained billable conversation context, current user multimodal input, bounded
// audio output, and simultaneous output transcription exposure (Codex P0-03).
func (p *Provider) EstimateTurnExposure(text string, audioBytes int64, hasImage bool) (estInTokens, estOutTokens int64, estCostUSD float64) {
	p.mu.Lock()
	retained := p.retainedContextTokens
	triggerCap := p.opts.CompressionTriggerTokens
	maxOut := int64(p.opts.MaxOutputTokens)
	p.mu.Unlock()

	if retained < defaultBaseContextTok {
		retained = defaultBaseContextTok
	}
	textIn := int64(len(text)/4) + 32
	audioIn := int64(0)
	if audioBytes > 0 {
		secs := float64(audioBytes) / float64(InputSampleRateHz*2)
		audioIn = int64(secs*32) + 1
	}
	imgIn := int64(0)
	if hasImage {
		imgIn = 258
	}

	estInTokens = retained + textIn + audioIn + imgIn
	if triggerCap > 0 && estInTokens > triggerCap {
		estInTokens = triggerCap
		retained = max(triggerCap-textIn-audioIn-imgIn, 0)
	}

	// Output exposure covers bounded audio output + parallel outputAudioTranscription text output.
	transcriptionEst := max(maxOut/4, 128)
	estOutTokens = maxOut + transcriptionEst

	// Retained context is conservatively priced at the worst-case audio input rate ($3.00/1M)
	// because Gemini Live bills retained audio history on every turn.
	estCostUSD = float64(retained)*priceAudioInputPer1M/1e6 +
		float64(textIn)*priceTextInputPer1M/1e6 +
		float64(audioIn)*priceAudioInputPer1M/1e6 +
		float64(imgIn)*priceImageInputPer1M/1e6 +
		float64(maxOut)*priceAudioOutputPer1M/1e6 +
		float64(transcriptionEst)*priceTextOutputPer1M/1e6

	return estInTokens, estOutTokens, estCostUSD
}

// RevokeEpochSync synchronously revokes revokedEpoch and cancels any in-flight turn's send
// context BEFORE StopCoordinator.Stop() returns so queued or writer-selected private frames
// can NEVER initiate transmission after a safety or user stop (Codex P0-01).
func (p *Provider) RevokeEpochSync(revokedEpoch, newEpoch uint64) {
	var submitCancel, sendCancel context.CancelFunc
	p.mu.Lock()
	if revokedEpoch > p.maxRevokedEpoch {
		p.maxRevokedEpoch = revokedEpoch
	}
	if newEpoch > p.latestKnownEpoch {
		p.latestKnownEpoch = newEpoch
	}
	if t := p.activeTurn; t != nil && t.epoch <= revokedEpoch {
		if t.seq > p.invalidatedTurnSeq {
			p.invalidatedTurnSeq = t.seq
		}
		submitCancel = t.submitCancel
		sendCancel = t.sendCancel
	}
	p.mu.Unlock()

	if submitCancel != nil {
		submitCancel()
	}
	if sendCancel != nil {
		sendCancel()
	}
}

func (p *Provider) buildDialHTTPClient() *http.Client {
	if p.testHTTPClient != nil {
		cp := *p.testHTTPClient
		cp.CheckRedirect = func(*http.Request, []*http.Request) error {
			return ErrRedirectDisallowed
		}
		return &cp
	}
	// Construct a clean isolated Transport directly rather than cloning process-wide
	// http.DefaultTransport so process-level mutations can never weaken TLS >= 1.2 policy.
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   p.opts.DialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     false, // WebSocket Upgrade requires HTTP/1.1.
		MaxIdleConns:          4,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return ErrRedirectDisallowed
		},
	}
}

// Connect establishes the initial Gemini Live BidiGenerateContent WebSocket session, completes
// the setup -> setupComplete handshake, emits EventSessionReady, and starts the single-flight
// rotation coordinator (GoAway + 9-minute soft timer + 1008 idle recovery).
func (p *Provider) Connect(ctx context.Context, policy config.SessionPolicy) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	officialURL, normalizedModel, err := buildOfficialDialURL(policy)
	if err != nil {
		return err
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrProviderClosed
	}
	if p.used {
		p.mu.Unlock()
		return ErrAlreadyUsed
	}
	p.used = true
	p.policy = policy
	p.officialURL = officialURL
	p.normalizedModel = normalizedModel
	p.latestKnownEpoch = policy.Epoch()
	p.mu.Unlock()

	inst, err := p.dialAndSetup(ctx, "")
	if err != nil {
		return err
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		p.teardownInstance(inst, true)
		return ErrProviderClosed
	}
	if inst.ctx.Err() != nil {
		p.mu.Unlock()
		p.teardownInstance(inst, true)
		return errors.New("gemini: connection closed immediately after setupComplete")
	}
	p.activeConn = inst
	p.connected = true
	p.coordWG.Add(1)
	p.mu.Unlock()

	go p.runRotationCoordinator()

	if !p.emitCritical(ctx, realtime.Event{
		Kind:       realtime.EventSessionReady,
		SessionID:  policy.SessionID(),
		Epoch:      policy.Epoch(),
		ObservedAt: p.nowFn(),
	}) {
		_ = p.Close()
		return ErrProviderClosed
	}
	return nil
}

// dialAndSetup performs one authenticated WebSocket dial + BidiGenerateContent setup handshake
// on a brand-new connection generation. Always fetches the API key transiently from SecretReader,
// zeroes raw bytes on EVERY return path, and never forwards raw SecretReader errors verbatim (Codex P2-04).
func (p *Provider) dialAndSetup(ctx context.Context, resumeHandle string) (*connInstance, error) {
	keyBytes, err := p.opts.Secrets.Get(config.SecretKeyGeminiAPIKey)
	if err != nil {
		if len(keyBytes) > 0 {
			config.ZeroBytes(keyBytes)
		}
		if errors.Is(err, config.ErrSecretNotFound) {
			return nil, fmt.Errorf("%w: secret not configured", ErrInvalidCredentials)
		}
		return nil, fmt.Errorf("%w: secret store read failed", ErrInvalidCredentials)
	}
	headers, err := buildAuthHeaders(keyBytes)
	config.ZeroBytes(keyBytes)
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, ErrProviderClosed
	}
	p.connGen++
	gen := p.connGen
	targetURL := p.officialURL
	if p.testDialURL != "" {
		targetURL = p.testDialURL
	}
	model := p.normalizedModel
	p.mu.Unlock()

	dialCtx, dialCancel := context.WithTimeout(ctx, p.opts.DialTimeout)
	doneClose := make(chan struct{})
	go func() {
		select {
		case <-p.closeCh:
			dialCancel()
		case <-doneClose:
		}
	}()
	conn, resp, err := websocket.Dial(dialCtx, targetURL, &websocket.DialOptions{
		HTTPClient: p.buildDialHTTPClient(),
		HTTPHeader: headers,
	})
	close(doneClose)
	dialCancel()

	var statusCode int
	if resp != nil {
		statusCode = resp.StatusCode
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	if err != nil {
		if errors.Is(err, ErrRedirectDisallowed) {
			return nil, ErrRedirectDisallowed
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("gemini: websocket dial canceled: %w", ctx.Err())
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("gemini: websocket dial timed out: %w", context.DeadlineExceeded)
		}
		if statusCode > 0 {
			return nil, fmt.Errorf("gemini: websocket handshake failed (http_status=%d)", statusCode)
		}
		return nil, errors.New("gemini: websocket dial failed")
	}
	conn.SetReadLimit(p.opts.ReadLimitBytes)

	connCtx, connCancel := context.WithCancel(context.Background())
	hw := newHandshakeWaiter()
	inst := &connInstance{
		gen:              gen,
		conn:             conn,
		ctx:              connCtx,
		cancel:           connCancel,
		ctrlOut:          make(chan outboundFrame, ctrlQueueSize),
		mediaOut:         make(chan outboundFrame, mediaQueueSize),
		doneCh:           make(chan struct{}),
		handshake:        hw,
		pendingToolCalls: make(map[string]struct{}),
		cancelledCalls:   make(map[string]struct{}, maxCancelledCallsRetain),
		cancelledOrder:   make([]string, 0, maxCancelledCallsRetain),
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		connCancel()
		_ = conn.CloseNow()
		close(inst.doneCh)
		return nil, ErrProviderClosed
	}
	inst.wg.Add(2)
	p.connWG.Add(1)
	p.mu.Unlock()

	go p.runWriter(inst)
	go p.runReader(inst)
	go func() {
		inst.wg.Wait()
		close(inst.doneCh)
		p.connWG.Done()
	}()

	setupPayloadBytes, err := buildSetupPayload(
		model,
		p.opts.Voice,
		p.opts.Instructions,
		resumeHandle,
		p.opts.MaxOutputTokens,
		p.opts.CompressionTriggerTokens,
		p.opts.CompressionTargetTokens,
	)
	if err != nil {
		p.teardownInstance(inst, true)
		return nil, err
	}

	hsCtx, hsCancel := context.WithTimeout(ctx, p.opts.HandshakeTimeout)
	defer hsCancel()

	if err := p.enqueueControl(hsCtx, inst, outboundFrame{
		connGen: gen,
		kind:    frameControl,
		payload: setupPayloadBytes,
	}); err != nil {
		p.teardownInstance(inst, true)
		return nil, err
	}

	select {
	case <-hw.readyCh:
		return inst, nil
	case hErr := <-hw.errCh:
		p.teardownInstance(inst, true)
		return nil, hErr
	case <-hsCtx.Done():
		p.teardownInstance(inst, true)
		return nil, fmt.Errorf("gemini: wait setupComplete: %w", hsCtx.Err())
	case <-inst.ctx.Done():
		p.teardownInstance(inst, true)
		return nil, errors.New("gemini: connection closed before setupComplete")
	case <-p.closeCh:
		p.teardownInstance(inst, true)
		return nil, ErrProviderClosed
	}
}

func (p *Provider) teardownInstance(inst *connInstance, markRotated bool) {
	if inst == nil {
		return
	}
	if markRotated {
		p.mu.Lock()
		if inst.gen > p.rotatedGen {
			p.rotatedGen = inst.gen
		}
		if p.activeConn == inst {
			p.activeConn = nil
		}
		p.mu.Unlock()
	}
	// If the transport is still alive (proactive rotation), attempt a brief graceful Close handshake
	// so the server releases the prior session lock before the replacement dials with resumeHandle,
	// backed by an unconditional CloseNow() guard for uncooperative peers (Codex P1-05).
	if inst.ctx.Err() == nil {
		guard := time.AfterFunc(100*time.Millisecond, func() {
			_ = inst.conn.CloseNow()
		})
		_ = inst.conn.Close(websocket.StatusNormalClosure, "")
		guard.Stop()
	}
	inst.cancel()
	_ = inst.conn.CloseNow()
	t := time.NewTimer(defaultDrainTimeout)
	defer t.Stop()
	select {
	case <-inst.doneCh:
	case <-t.C:
	}
}

// SubmitTurn executes Gemini Live's manual-VAD turn protocol (`video` @ <=1 FPS -> `activityStart`
// -> optional `text`/`audio` -> `activityEnd`) with synchronously revocable transmission contexts,
// separated outbound/inbound ownership across fast barge-ins, and seamless wait across rotations.
func (p *Provider) SubmitTurn(ctx context.Context, in realtime.TurnInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(in.TurnID) == "" || in.Epoch == 0 {
		return errors.New("gemini: turn requires non-empty turn_id and epoch > 0")
	}
	trimmedText := strings.TrimSpace(in.Text)
	hasAudio := hasNonEmptyAudio(in.AudioPCM16)
	hasObs := in.Observation != nil
	if trimmedText == "" && !hasAudio {
		return errors.New("gemini: turn requires text or audio input")
	}

	var videoPayload []byte
	var obsID string
	var dispRev, targetRev uint64
	var defaultTileID string
	var obsW, obsH int
	if hasObs {
		obs := in.Observation
		if len(obs.EncodedJPEG) == 0 {
			return errors.New("gemini: observation JPEG is empty")
		}
		var err error
		videoPayload, err = buildVideoFramePayload(obs.EncodedJPEG)
		if err != nil {
			return err
		}
		obsID = obs.ObservationID
		dispRev = obs.DisplayRevision
		targetRev = obs.TargetRevision
		if len(obs.Layout.Tiles) == 1 {
			defaultTileID = obs.Layout.Tiles[0].DisplayID
		}
		obsW = int(obs.Layout.EncodedSize.Width)
		obsH = int(obs.Layout.EncodedSize.Height)
	}

	var inst *connInstance
	var turn *geminiTurnState
	var tSeq uint64
	var videoWait time.Duration
	var supersededTurn *geminiTurnState

	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return ErrProviderClosed
		}
		if p.rotating {
			ch := p.rotateDoneCh
			p.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return ctx.Err()
			case <-p.closeCh:
				return ErrProviderClosed
			}
		}
		// Block admission during GoAway draining or dirty-socket reset until replacement finishes (Codex P1-05, P1-07).
		if p.drainingForGoAway && p.activeConn != nil {
			if p.activeTurn == nil {
				p.queueRotationLocked("go_away", p.activeConn.gen, false)
				p.markRotatingLocked()
				ch := p.rotateDoneCh
				p.mu.Unlock()
				p.wakeRotationCoordinator()
				select {
				case <-ch:
					continue
				case <-ctx.Done():
					return ctx.Err()
				case <-p.closeCh:
					return ErrProviderClosed
				}
			}
			p.mu.Unlock()
			return ErrTurnAlreadyActive
		}
		if p.activeConn != nil && p.activeConn.gen <= p.dirtyConnGen && p.dirtyClearedCh != nil {
			ch := p.dirtyClearedCh
			p.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return ctx.Err()
			case <-p.closeCh:
				return ErrProviderClosed
			}
		}
		if !p.connected || p.activeConn == nil {
			p.mu.Unlock()
			return ErrNotConnected
		}
		if in.SessionID != p.policy.SessionID() {
			p.mu.Unlock()
			return ErrInvalidPolicy
		}
		if in.Epoch <= p.maxRevokedEpoch {
			p.mu.Unlock()
			return ErrEpochRevoked
		}
		if p.activeTurn != nil {
			if p.activeTurn.epoch >= in.Epoch {
				p.mu.Unlock()
				return ErrTurnAlreadyActive
			}
			// Fast barge-in: TutorEngine bumped epoch before async CancelTurn acquired p.mu.
			if in.Epoch-1 > p.maxRevokedEpoch {
				p.maxRevokedEpoch = in.Epoch - 1
			}
			oldTurn := p.activeTurn
			needRotateGen := p.retireActiveTurnLocked(oldTurn, in.Epoch-1)
			supersededTurn = oldTurn
			if needRotateGen > 0 {
				p.markDirtyAndQueueRotationLocked("abandoned_audio_reset", needRotateGen)
				ch := p.dirtyClearedCh
				p.mu.Unlock()
				supersededTurn.cancelContexts()
				p.wakeRotationCoordinator()
				select {
				case <-ch:
					continue
				case <-ctx.Done():
					return ctx.Err()
				case <-p.closeCh:
					return ErrProviderClosed
				}
			}
		}
		if in.Epoch > p.latestKnownEpoch {
			p.latestKnownEpoch = in.Epoch
		}

		inst = p.activeConn
		p.nextTurnSeq++
		tSeq = p.nextTurnSeq
		submitCtx, submitCancel := context.WithCancel(inst.ctx)
		sendCtx, sendCancel := context.WithCancel(inst.ctx)
		turn = &geminiTurnState{
			seq:           tSeq,
			sessionID:     in.SessionID,
			turnID:        in.TurnID,
			epoch:         in.Epoch,
			phase:         phaseUploading,
			obsID:         obsID,
			displayRev:    dispRev,
			targetRev:     targetRev,
			defaultTileID: defaultTileID,
			seenCalls:     make(map[string]struct{}),
			submitCtx:     submitCtx,
			submitCancel:  submitCancel,
			sendCtx:       sendCtx,
			sendCancel:    sendCancel,
		}
		p.activeTurn = turn
		minInterval := p.effectiveMinVideoInterval()
		if hasObs && !p.lastVideoSentAt.IsZero() && minInterval > 0 {
			elapsed := p.nowFn().Sub(p.lastVideoSentAt)
			if elapsed < minInterval {
				videoWait = minInterval - elapsed
			}
		}
		p.mu.Unlock()
		break
	}

	if supersededTurn != nil {
		supersededTurn.cancelContexts()
	}

	// Tie caller ctx ONLY to submitCtx (and NOT sendCtx) so normal SubmitTurn return keeps
	// queued frames valid until sent, while RevokeEpochSync/CancelTurn cancels sendCtx immediately!
	stopCallerCancel := context.AfterFunc(ctx, turn.submitCancel)
	defer stopCallerCancel()

	abortTurn := func() {
		var wakeRot bool
		p.mu.Lock()
		if turn.seq > p.invalidatedTurnSeq {
			p.invalidatedTurnSeq = turn.seq
		}
		if p.activeTurn == turn {
			turn.phase = phaseTerminal
			p.activeTurn = nil
		}
		if p.wireAudioDirtyTurnSeq == turn.seq && p.activeConn == inst {
			p.markDirtyAndQueueRotationLocked("abandoned_audio_abort", inst.gen)
			wakeRot = true
		} else if p.activeTurn == nil && p.pendingRotation && p.activeConn != nil {
			p.queueRotationLocked(p.pendingRotationReason, p.activeConn.gen, p.pendingMustReset)
			p.pendingRotation = false
			p.pendingRotationReason = ""
			p.pendingMustReset = false
			wakeRot = true
		}
		p.mu.Unlock()
		turn.cancelContexts()
		if wakeRot {
			p.wakeRotationCoordinator()
		}
	}

	// 1. Optional video frame with strict production >=1 FPS throttle (respecting cancellation!).
	if hasObs {
		if videoWait > 0 {
			vt := time.NewTimer(videoWait)
			select {
			case <-vt.C:
			case <-turn.submitCtx.Done():
				vt.Stop()
				abortTurn()
				return turn.submitCtx.Err()
			case <-turn.sendCtx.Done():
				vt.Stop()
				abortTurn()
				return ErrEpochRevoked
			case <-p.closeCh:
				vt.Stop()
				abortTurn()
				return ErrProviderClosed
			}
		}
		if err := p.enqueueMedia(turn.submitCtx, inst, outboundFrame{
			connGen: inst.gen,
			turnSeq: tSeq,
			epoch:   in.Epoch,
			kind:    frameVideo,
			sendCtx: turn.sendCtx,
			payload: videoPayload,
		}); err != nil {
			abortTurn()
			return err
		}
	}

	// 2. Manual activity boundary start.
	startPayload, err := buildActivityStartPayload()
	if err != nil {
		abortTurn()
		return err
	}
	if err := p.enqueueMedia(turn.submitCtx, inst, outboundFrame{
		connGen: inst.gen,
		turnSeq: tSeq,
		epoch:   in.Epoch,
		kind:    frameActivityStart,
		sendCtx: turn.sendCtx,
		payload: startPayload,
	}); err != nil {
		abortTurn()
		return err
	}

	// 3. Optional text context (observation metadata + user text prompt).
	var composedText string
	if hasObs {
		var obsHint string
		if defaultTileID != "" {
			obsHint = fmt.Sprintf("[Active screen frame: observation_id=%s, tile_id=%s, size=%dx%d. Cite this exact observation_id in annotate_screen.]", obsID, defaultTileID, obsW, obsH)
		} else {
			obsHint = fmt.Sprintf("[Active screen frame: observation_id=%s, size=%dx%d. Cite this exact observation_id in annotate_screen.]", obsID, obsW, obsH)
		}
		if trimmedText != "" {
			composedText = obsHint + "\n" + trimmedText
		} else {
			composedText = obsHint
		}
	} else {
		composedText = trimmedText
	}
	if composedText != "" {
		textPayload, err := buildTextInputPayload(composedText)
		if err != nil {
			abortTurn()
			return err
		}
		if err := p.enqueueMedia(turn.submitCtx, inst, outboundFrame{
			connGen: inst.gen,
			turnSeq: tSeq,
			epoch:   in.Epoch,
			kind:    frameTextInput,
			sendCtx: turn.sendCtx,
			payload: textPayload,
		}); err != nil {
			abortTurn()
			return err
		}
	}

	// 4. Optional 16 kHz mono PCM16 audio chunks.
	if hasAudio {
		for _, chunk := range in.AudioPCM16 {
			for offset := 0; offset < len(chunk); offset += MaxAudioChunkPCMBytes {
				end := offset + MaxAudioChunkPCMBytes
				if end > len(chunk) {
					end = len(chunk)
				}
				audPayload, err := buildAudioChunkPayload(chunk[offset:end])
				if err != nil {
					abortTurn()
					return err
				}
				if err := p.enqueueMedia(turn.submitCtx, inst, outboundFrame{
					connGen: inst.gen,
					turnSeq: tSeq,
					epoch:   in.Epoch,
					kind:    frameAudioChunk,
					sendCtx: turn.sendCtx,
					payload: audPayload,
				}); err != nil {
					abortTurn()
					return err
				}
			}
		}
	}

	// 5. Transition to awaiting response and emit manual activityEnd.
	p.mu.Lock()
	if p.activeTurn != turn || in.Epoch <= p.maxRevokedEpoch || tSeq <= p.invalidatedTurnSeq || turn.sendCtx.Err() != nil {
		p.mu.Unlock()
		abortTurn()
		return ErrEpochRevoked
	}
	turn.phase = phaseAwaitingResponse
	p.mu.Unlock()

	endPayload, err := buildActivityEndPayload()
	if err != nil {
		abortTurn()
		return err
	}
	if err := p.enqueueMedia(turn.submitCtx, inst, outboundFrame{
		connGen: inst.gen,
		turnSeq: tSeq,
		epoch:   in.Epoch,
		kind:    frameActivityEnd,
		sendCtx: turn.sendCtx,
		payload: endPayload,
	}); err != nil {
		abortTurn()
		return err
	}

	// Advance retained billable context monotonically for subsequent turn admission estimates (Codex P0-03).
	p.mu.Lock()
	addTok := int64(len(composedText)/4) + 32
	if hasObs {
		addTok += 258
	}
	if hasAudio {
		var ab int64
		for _, ch := range in.AudioPCM16 {
			ab += int64(len(ch))
		}
		addTok += int64(float64(ab)/float64(InputSampleRateHz*2)*32) + 1
	}
	p.retainedContextTokens += addTok
	if p.opts.CompressionTriggerTokens > 0 && p.retainedContextTokens > p.opts.CompressionTriggerTokens {
		p.retainedContextTokens = p.opts.CompressionTriggerTokens
	}
	p.mu.Unlock()

	return nil
}

// retireActiveTurnLocked atomically invalidates t, transfers an already-submitted/generating
// turn onto the inbound draining queue (so delayed audio/interrupted/turnComplete/usage NEVER
// misattribute to a successor turn - Codex P0-02, P1-02), clears p.activeTurn, and enqueues
// START_OF_ACTIVITY_INTERRUPTS when appropriate.
func (p *Provider) retireActiveTurnLocked(t *geminiTurnState, prevEpoch uint64) (needRotateGen uint64) {
	if t == nil {
		return 0
	}
	if t.seq > p.invalidatedTurnSeq {
		p.invalidatedTurnSeq = t.seq
	}

	inst := p.activeConn
	connected := p.connected && !p.closed && inst != nil

	if connected && p.wireAudioDirtyTurnSeq == t.seq {
		// Partial audio hit the wire before activityEnd -> Gemini has no buffer-clear API, so
		// reset/rotate the connection fail-closed without resuming dirty audio state.
		p.pushSettledHistoryLocked(t.toBillingSlot())
		t.phase = phaseTerminal
		p.activeTurn = nil
		return inst.gen
	}

	hadServerTurn := t.activityEndSent || t.phase == phaseGenerating
	needInterrupt := connected && (t.phase == phaseAwaitingResponse || t.phase == phaseGenerating)
	if hadServerTurn && connected {
		slot := t.toBillingSlot()
		if len(p.drainingQueue) >= maxDrainingResponses {
			// Too many overlapping undrained turns: reset connection cleanly.
			p.pushSettledHistoryLocked(slot)
			t.phase = phaseTerminal
			p.activeTurn = nil
			return inst.gen
		}
		gen := inst.gen
		slotSeq := slot.seq
		slot.drainTimer = time.AfterFunc(p.opts.DrainTimeout, func() {
			p.onDrainTimeout(gen, slotSeq)
		})
		p.drainingQueue = append(p.drainingQueue, slot)
	} else {
		p.pushSettledHistoryLocked(t.toBillingSlot())
	}

	if needInterrupt {
		t.phase = phaseCancelling
	} else {
		t.phase = phaseTerminal
	}
	p.activeTurn = nil

	if needInterrupt {
		if intPayload, err := buildActivityStartPayload(); err == nil {
			select {
			case inst.ctrlOut <- outboundFrame{
				connGen: inst.gen,
				turnSeq: t.seq,
				epoch:   prevEpoch,
				kind:    frameInterrupt,
				payload: intPayload,
			}:
			default:
				needRotateGen = inst.gen
			}
		}
	}
	return needRotateGen
}

func (t *geminiTurnState) toBillingSlot() *billingSlot {
	return &billingSlot{
		seq:               t.seq,
		sessionID:         t.sessionID,
		turnID:            t.turnID,
		epoch:             t.epoch,
		usageSeq:          t.usageSeq,
		reportedInTokens:  t.reportedInTokens,
		reportedOutTokens: t.reportedOutTokens,
		reportedCostUSD:   t.reportedCostUSD,
	}
}

func (p *Provider) onDrainTimeout(gen, seq uint64) {
	p.mu.Lock()
	if p.closed || gen <= p.rotatedGen || (p.activeConn != nil && p.activeConn.gen != gen) {
		p.mu.Unlock()
		return
	}
	stillDraining := false
	for _, d := range p.drainingQueue {
		if d.seq == seq {
			stillDraining = true
			break
		}
	}
	if !stillDraining {
		p.mu.Unlock()
		return
	}
	// Ambiguous undrained interrupted response exceeded DrainTimeout: rotate cleanly (Codex P0-02).
	p.markDirtyAndQueueRotationLocked("drain_timeout_reset", gen)
	p.mu.Unlock()
	p.wakeRotationCoordinator()
}

func (p *Provider) popDrainingHeadLocked() *billingSlot {
	if len(p.drainingQueue) == 0 {
		return nil
	}
	head := p.drainingQueue[0]
	p.drainingQueue[0] = nil
	p.drainingQueue = p.drainingQueue[1:]
	if head.drainTimer != nil {
		head.drainTimer.Stop()
		head.drainTimer = nil
	}
	p.pushSettledHistoryLocked(head)
	return head
}

func (p *Provider) clearDrainingQueueLocked() {
	for i, d := range p.drainingQueue {
		if d.drainTimer != nil {
			d.drainTimer.Stop()
			d.drainTimer = nil
		}
		p.pushSettledHistoryLocked(d)
		p.drainingQueue[i] = nil
	}
	p.drainingQueue = nil
}

func (p *Provider) pushSettledHistoryLocked(slot *billingSlot) {
	if slot == nil {
		return
	}
	if len(p.settledHistory) >= maxSettledHistory {
		p.settledHistory[0] = nil
		p.settledHistory = p.settledHistory[1:]
	}
	p.settledHistory = append(p.settledHistory, slot)
}

// CancelTurn atomically revokes prevEpoch, cancels active turn contexts, transfers any
// in-flight server reply to the inbound draining queue, interrupts generation via
// START_OF_ACTIVITY_INTERRUPTS, and wakes deferred rotations. Obsolete cancellations are NO-OPs.
func (p *Provider) CancelTurn(_ context.Context, prevEpoch, newEpoch uint64) error {
	var retiredTurn *geminiTurnState
	var wakeRot bool

	p.mu.Lock()
	if prevEpoch > p.maxRevokedEpoch {
		p.maxRevokedEpoch = prevEpoch
	}
	if newEpoch > p.latestKnownEpoch {
		p.latestKnownEpoch = newEpoch
	}
	var needRotateGen uint64
	if t := p.activeTurn; t != nil && t.epoch <= prevEpoch {
		retiredTurn = t
		needRotateGen = p.retireActiveTurnLocked(t, prevEpoch)
	}
	if needRotateGen > 0 {
		p.markDirtyAndQueueRotationLocked("abandoned_audio_cancel", needRotateGen)
		wakeRot = true
	} else if p.activeTurn == nil && p.pendingRotation && p.activeConn != nil {
		p.queueRotationLocked(p.pendingRotationReason, p.activeConn.gen, p.pendingMustReset)
		p.pendingRotation = false
		p.pendingRotationReason = ""
		p.pendingMustReset = false
		wakeRot = true
	}
	p.mu.Unlock()

	if retiredTurn != nil {
		retiredTurn.cancelContexts()
	}
	if wakeRot {
		p.wakeRotationCoordinator()
	}
	return nil
}

func (p *Provider) Events() <-chan realtime.Event {
	return p.events
}

// Close shuts down active & detached connections, zeroes secret resumption handles, waits for
// ALL event producers (coordinator, all connection instances, and active emitters) to exit
// before closing Events() exactly once (Codex P1-03, P1-10, P2-04).
func (p *Provider) Close() error {
	p.closeOnce.Do(func() {
		p.stopGoAwayTimers()

		// Prevent any new event sends BEFORE tearing down so no concurrent sender can ever panic.
		p.emitMu.Lock()
		p.eventsClosing = true
		p.emitMu.Unlock()

		var instsToClose []*connInstance
		var activeTurn *geminiTurnState
		var rotDoneCh chan struct{}
		var dirtyCh chan struct{}

		p.mu.Lock()
		p.closed = true
		p.connected = false
		if p.activeTurn != nil {
			if p.activeTurn.seq > p.invalidatedTurnSeq {
				p.invalidatedTurnSeq = p.activeTurn.seq
			}
			activeTurn = p.activeTurn
			p.activeTurn.phase = phaseTerminal
			p.activeTurn = nil
		}
		p.clearDrainingQueueLocked()
		if p.activeConn != nil {
			instsToClose = append(instsToClose, p.activeConn)
			p.activeConn = nil
		}
		if len(p.failedInsts) > 0 {
			instsToClose = append(instsToClose, p.failedInsts...)
			p.failedInsts = nil
		}
		if len(p.resumeHandle) > 0 {
			config.ZeroBytes(p.resumeHandle)
			p.resumeHandle = nil
		}
		p.resumable = false
		if p.rotating && p.rotateDoneCh != nil {
			rotDoneCh = p.rotateDoneCh
			p.rotating = false
			p.rotateDoneCh = nil
		}
		if p.dirtyClearedCh != nil {
			dirtyCh = p.dirtyClearedCh
			p.dirtyClearedCh = nil
		}
		p.mu.Unlock()

		close(p.closeCh)
		if rotDoneCh != nil {
			close(rotDoneCh)
		}
		if dirtyCh != nil {
			close(dirtyCh)
		}
		if activeTurn != nil {
			activeTurn.cancelContexts()
		}
		for _, inst := range instsToClose {
			inst.cancel()
			_ = inst.conn.CloseNow()
		}

		// Wait for EVERY goroutine capable of emitting events before closing p.events!
		p.coordWG.Wait()
		p.connWG.Wait()
		p.emitWG.Wait()

		p.closeEventsOnce.Do(func() {
			close(p.events)
		})
	})
	return nil
}

// --- Single-flight connection rotation & session resumption coordinator ---

func (p *Provider) queueRotationLocked(reason string, gen uint64, mustReset bool) {
	// Reject stale requests from already-retired generations (Codex P1-04).
	if gen > 0 && gen <= p.rotatedGen {
		return
	}
	if p.activeConn != nil && gen > 0 && gen < p.activeConn.gen {
		return
	}
	if gen > 0 && gen <= p.dirtyConnGen {
		mustReset = true
	}
	if p.hasQueuedRot && p.queuedRotGen > gen && gen != 0 {
		return
	}
	p.hasQueuedRot = true
	// Preserve high-priority dirty reset dominance monotonically (Codex P1-04).
	if mustReset || !p.queuedMustReset {
		p.queuedRotReason = reason
	}
	if gen > p.queuedRotGen {
		p.queuedRotGen = gen
	}
	p.queuedMustReset = p.queuedMustReset || mustReset
}

func (p *Provider) markDirtyAndQueueRotationLocked(reason string, gen uint64) {
	if gen > p.dirtyConnGen {
		p.dirtyConnGen = gen
	}
	if p.dirtyClearedCh == nil {
		p.dirtyClearedCh = make(chan struct{})
	}
	// Immediately wipe stored resumption handle so a dirty generation can NEVER resume (Codex P1-04).
	if len(p.resumeHandle) > 0 {
		config.ZeroBytes(p.resumeHandle)
		p.resumeHandle = nil
	}
	p.resumable = false
	p.queueRotationLocked(reason, gen, true)
}

func (p *Provider) markRotatingLocked() {
	if !p.rotating {
		p.rotating = true
		p.rotateDoneCh = make(chan struct{})
	}
}

func (p *Provider) wakeRotationCoordinator() {
	select {
	case <-p.closeCh:
	case p.rotateWakeCh <- struct{}{}:
	default:
	}
}

func (p *Provider) requestRotation(reason string, gen uint64, mustReset bool) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.queueRotationLocked(reason, gen, mustReset)
	p.mu.Unlock()
	p.wakeRotationCoordinator()
}

func (p *Provider) scheduleGoAwayTimers(timeLeft time.Duration, gen uint64) {
	now := p.nowFn()
	deadline := now.Add(timeLeft)

	p.mu.Lock()
	if p.closed || gen <= p.rotatedGen || (p.activeConn != nil && p.activeConn.gen != gen) {
		p.mu.Unlock()
		return
	}
	if p.goAwayDeadline.IsZero() || deadline.Before(p.goAwayDeadline) {
		p.goAwayDeadline = deadline
	}
	p.mu.Unlock()

	softDelay := time.Duration(0)
	if timeLeft > p.opts.GoAwaySafetyMargin {
		softDelay = timeLeft - p.opts.GoAwaySafetyMargin
	}
	// Hard fallback deadline fires BEFORE the server closes the socket even if a turn is long-running (Codex P1-07).
	hardMargin := min(200*time.Millisecond, timeLeft/4)
	hardDelay := max(timeLeft-hardMargin, 0)

	p.goAwayMu.Lock()
	defer p.goAwayMu.Unlock()
	if p.goAwayTimer != nil {
		p.goAwayTimer.Stop()
		p.goAwayTimer = nil
	}
	if p.goAwayHardTimer != nil {
		p.goAwayHardTimer.Stop()
		p.goAwayHardTimer = nil
	}

	if softDelay <= 0 {
		p.mu.Lock()
		if !p.closed && gen > p.rotatedGen && (p.activeConn == nil || p.activeConn.gen == gen) {
			p.drainingForGoAway = true
			p.queueRotationLocked("go_away", gen, false)
		}
		p.mu.Unlock()
		p.wakeRotationCoordinator()
	} else {
		p.goAwayTimer = time.AfterFunc(softDelay, func() {
			p.mu.Lock()
			if !p.closed && gen > p.rotatedGen && (p.activeConn == nil || p.activeConn.gen == gen) {
				p.drainingForGoAway = true
				p.queueRotationLocked("go_away", gen, false)
			}
			p.mu.Unlock()
			p.wakeRotationCoordinator()
		})
	}

	if hardDelay > 0 {
		p.goAwayHardTimer = time.AfterFunc(hardDelay, func() {
			p.forceGoAwayDeadline(gen)
		})
	}
}

// forceGoAwayDeadline enforces the absolute server GoAway cutoff if a long-running active turn
// did not finish in time (Codex P1-07): cleanly terminates the active turn and forces rotation.
func (p *Provider) forceGoAwayDeadline(gen uint64) {
	var turn *geminiTurnState
	var sid, tid string
	var ep, tSeq uint64
	var emitAudioDone bool

	p.mu.Lock()
	if p.closed || gen <= p.rotatedGen || (p.activeConn != nil && p.activeConn.gen != gen) {
		p.mu.Unlock()
		return
	}
	p.drainingForGoAway = true
	if p.activeTurn != nil {
		turn = p.activeTurn
		sid, ep, tid, tSeq = turn.sessionID, turn.epoch, turn.turnID, turn.seq
		emitAudioDone = turn.audioWasStreamed
		if turn.seq > p.invalidatedTurnSeq {
			p.invalidatedTurnSeq = turn.seq
		}
		p.pushSettledHistoryLocked(turn.toBillingSlot())
		turn.phase = phaseTerminal
		p.activeTurn = nil
	}
	p.queueRotationLocked("go_away_deadline", gen, false)
	p.mu.Unlock()

	if turn != nil {
		turn.cancelContexts()
		respID := fmt.Sprintf("gem-g%d-t%d", gen, tSeq)
		if emitAudioDone {
			p.emitCritical(context.Background(), realtime.Event{
				Kind:       realtime.EventAudioDone,
				SessionID:  sid,
				Epoch:      ep,
				TurnID:     tid,
				ResponseID: respID,
			})
		}
		p.emitCritical(context.Background(), realtime.Event{
			Kind:       realtime.EventError,
			SessionID:  sid,
			Epoch:      ep,
			TurnID:     tid,
			ResponseID: respID,
			ReasonCode: "go_away_deadline",
			Err:        errors.New("gemini: turn aborted before server goAway deadline"),
		})
	}
	p.wakeRotationCoordinator()
}

func (p *Provider) stopGoAwayTimers() {
	p.goAwayMu.Lock()
	if p.goAwayTimer != nil {
		p.goAwayTimer.Stop()
		p.goAwayTimer = nil
	}
	if p.goAwayHardTimer != nil {
		p.goAwayHardTimer.Stop()
		p.goAwayHardTimer = nil
	}
	p.goAwayMu.Unlock()
}

func (p *Provider) runRotationCoordinator() {
	defer p.coordWG.Done()
	defer p.stopGoAwayTimers()

	softTimer := time.NewTimer(p.opts.SoftRotationInterval)
	defer softTimer.Stop()

	resetSoftTimer := func() {
		if !softTimer.Stop() {
			select {
			case <-softTimer.C:
			default:
			}
		}
		softTimer.Reset(p.opts.SoftRotationInterval)
	}

	for {
		var req rotationRequest
		var haveReq bool

		p.mu.Lock()
		if p.hasQueuedRot {
			req = rotationRequest{
				reason:           p.queuedRotReason,
				gen:              p.queuedRotGen,
				mustResetContext: p.queuedMustReset,
			}
			p.hasQueuedRot = false
			p.queuedRotReason = ""
			p.queuedRotGen = 0
			p.queuedMustReset = false
			haveReq = true
		}
		p.mu.Unlock()

		if !haveReq {
			select {
			case <-p.closeCh:
				return
			case <-softTimer.C:
				p.mu.Lock()
				var curGen uint64
				if p.activeConn != nil {
					curGen = p.activeConn.gen
				}
				p.mu.Unlock()
				if curGen == 0 {
					continue
				}
				req = rotationRequest{reason: "soft_rotation", gen: curGen}
			case <-p.rotateWakeCh:
				continue
			}
		}

		if p.executeSingleFlightRotation(req) {
			resetSoftTimer()
		}
	}
}

// executeSingleFlightRotation performs an atomic sequential cutover from old/failed generation(s)
// to a fresh connection generation. Explicitly closes and drains ALL previous transports BEFORE
// consuming any resumption handle, validates newInst liveness BEFORE publishing, and updates
// SessionBudget.MarkConnectionRotated() (Codex P1-04, P1-05, P1-06, P2-06).
func (p *Provider) executeSingleFlightRotation(req rotationRequest) bool {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return false
	}
	// Coalesce stale requests belonging to an already-replaced generation.
	if p.activeConn != nil && req.gen > 0 && req.gen != p.activeConn.gen && len(p.failedInsts) == 0 {
		p.mu.Unlock()
		return false
	}
	if p.activeConn == nil && len(p.failedInsts) == 0 {
		p.mu.Unlock()
		return false
	}

	// Defer proactive rotations (goAway / 9-min soft timer) until an active turn finishes.
	if p.activeTurn != nil && (req.reason == "go_away" || req.reason == "soft_rotation") && !req.mustResetContext {
		p.pendingRotation = true
		p.pendingRotationReason = req.reason
		p.pendingMustReset = p.pendingMustReset || req.mustResetContext
		p.mu.Unlock()
		return false
	}

	budget := p.budget
	policy := p.policy
	latestEpoch := p.latestKnownEpoch

	var instsToTearDown []*connInstance
	if p.activeConn != nil {
		if p.activeConn.gen > p.rotatedGen {
			p.rotatedGen = p.activeConn.gen
		}
		instsToTearDown = append(instsToTearDown, p.activeConn)
		p.activeConn = nil
	}
	if len(p.failedInsts) > 0 {
		for _, fi := range p.failedInsts {
			if fi.gen > p.rotatedGen {
				p.rotatedGen = fi.gen
			}
		}
		instsToTearDown = append(instsToTearDown, p.failedInsts...)
		p.failedInsts = nil
	}

	// Budget admission check BEFORE opening a replacement connection!
	if budget != nil {
		if err := budget.AllowPaidRequest(); err != nil {
			p.connected = false
			rotDone := p.finishRotatingLocked()
			dirtyCh := p.finishDirtyLocked()
			p.mu.Unlock()
			closeIfNonNil(rotDone)
			closeIfNonNil(dirtyCh)
			for _, old := range instsToTearDown {
				p.teardownInstance(old, true)
			}
			p.emitTerminalDisconnect(policy.SessionID(), latestEpoch, "budget_exhausted_rotation")
			return false
		}
	}

	p.markRotatingLocked()
	doneCh := p.rotateDoneCh
	p.pendingRotation = false
	p.pendingRotationReason = ""
	p.pendingMustReset = false
	p.drainingForGoAway = false
	p.goAwayDeadline = time.Time{}
	p.clearDrainingQueueLocked()

	// Dirty generation unconditionally suppresses session resumption regardless of trigger reason (Codex P1-04).
	dirtyGen := req.mustResetContext || req.gen <= p.dirtyConnGen
	for _, old := range instsToTearDown {
		if old.gen <= p.dirtyConnGen {
			dirtyGen = true
		}
	}

	var resumeHandle string
	var usedResume bool
	if !dirtyGen && p.resumable && len(p.resumeHandle) > 0 {
		resumeHandle = string(p.resumeHandle)
		usedResume = true
	}
	if len(p.resumeHandle) > 0 {
		config.ZeroBytes(p.resumeHandle)
		p.resumeHandle = nil
	}
	p.resumable = false
	p.wireActivityOpen = false
	p.wireAudioDirtyTurnSeq = 0
	p.lastActivityEndTurnSeq = 0
	p.mu.Unlock()

	p.stopGoAwayTimers()

	// Step 1: Explicitly close & drain ALL old/failed connection generations BEFORE dialing replacement (Codex P1-05).
	for _, old := range instsToTearDown {
		p.teardownInstance(old, true)
	}

	// Step 2: Dial replacement connection generation (single-use resumption handle if valid & clean).
	rotCtx, rotCancel := context.WithTimeout(context.Background(), p.opts.DialTimeout+p.opts.HandshakeTimeout)
	defer rotCancel()
	newInst, err := p.dialAndSetup(rotCtx, resumeHandle)
	if err != nil {
		p.mu.Lock()
		p.connected = false
		rotDone := p.finishRotatingLocked()
		dirtyCh := p.finishDirtyLocked()
		wasClosed := p.closed
		ep := p.latestKnownEpoch
		p.mu.Unlock()
		closeIfNonNil(rotDone)
		closeIfNonNil(dirtyCh)

		if !wasClosed && policy.SessionID() != "" {
			p.emitTerminalDisconnect(policy.SessionID(), ep, "rotation_failed_"+req.reason)
		}
		return false
	}

	// Step 3: Verify replacement liveness UNDER publication lock before publishing (Codex P1-06)!
	p.mu.Lock()
	if p.closed || newInst.ctx.Err() != nil {
		wasClosed := p.closed
		ep := p.latestKnownEpoch
		p.connected = false
		rotDone := p.finishRotatingLocked()
		dirtyCh := p.finishDirtyLocked()
		p.mu.Unlock()
		closeIfNonNil(rotDone)
		closeIfNonNil(dirtyCh)
		p.teardownInstance(newInst, true)
		if !wasClosed && policy.SessionID() != "" {
			p.emitTerminalDisconnect(policy.SessionID(), ep, "rotation_dead_after_setup_"+req.reason)
		}
		return false
	}
	p.activeConn = newInst
	p.connected = true
	if !usedResume {
		// Context reset starts a fresh baseline prompt size.
		p.retainedContextTokens = defaultBaseContextTok
	}
	rotDone := p.finishRotatingLocked()
	dirtyCh := p.finishDirtyLocked()
	if doneCh == rotDone {
		doneCh = nil
	}
	p.mu.Unlock()

	closeIfNonNil(rotDone)
	closeIfNonNil(doneCh)
	closeIfNonNil(dirtyCh)

	// Synchronize SessionBudget connection lifetime & rotation counter while preserving cumulative spend (Codex P2-06).
	if budget != nil {
		budget.MarkConnectionRotated()
	}
	p.rotateCount.Add(1)
	if usedResume {
		p.emitWarning("session_rotated", "gemini live connection seamlessly rotated with resumption handle ("+req.reason+")")
	} else {
		p.emitWarning("context_reset", "gemini live session reconnected without resumable handle; conversation context was reset ("+req.reason+")")
	}
	return true
}

func (p *Provider) finishRotatingLocked() chan struct{} {
	ch := p.rotateDoneCh
	p.rotating = false
	p.rotateDoneCh = nil
	return ch
}

func (p *Provider) finishDirtyLocked() chan struct{} {
	ch := p.dirtyClearedCh
	p.dirtyClearedCh = nil
	return ch
}

func closeIfNonNil(ch chan struct{}) {
	if ch != nil {
		close(ch)
	}
}

// --- Panic-free event emission & authoritative terminal notification ---

func (p *Provider) tryBeginEmit() bool {
	p.emitMu.Lock()
	defer p.emitMu.Unlock()
	if p.eventsClosing {
		return false
	}
	p.emitWG.Add(1)
	return true
}

func (p *Provider) emitCritical(ctx context.Context, ev realtime.Event) bool {
	if !p.tryBeginEmit() {
		return false
	}
	defer p.emitWG.Done()

	if ev.ObservedAt.IsZero() {
		ev.ObservedAt = p.nowFn()
	}
	t := time.NewTimer(p.opts.EmitTimeout)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-p.closeCh:
		return false
	case p.events <- ev:
		return true
	case <-t.C:
		// Persistent consumer backpressure: authoritatively terminate stream so TutorEngine
		// observes EOF even if the channel remains saturated (Codex P1-10).
		go func() { _ = p.Close() }()
		return false
	}
}

func (p *Provider) emitBestEffort(ev realtime.Event) bool {
	if !p.tryBeginEmit() {
		return false
	}
	defer p.emitWG.Done()

	if ev.ObservedAt.IsZero() {
		ev.ObservedAt = p.nowFn()
	}
	select {
	case <-p.closeCh:
		return false
	case p.events <- ev:
		return true
	default:
		return false
	}
}

// emitTerminalDisconnect delivers EventDisconnected and, if persistent saturation prevents
// delivery, closes the provider stream cleanly so TutorEngine ALWAYS learns of the dead socket (Codex P1-10).
func (p *Provider) emitTerminalDisconnect(sessionID string, epoch uint64, reason string) {
	if sessionID == "" {
		return
	}
	delivered := p.emitCritical(context.Background(), realtime.Event{
		Kind:       realtime.EventDisconnected,
		SessionID:  sessionID,
		Epoch:      epoch,
		ReasonCode: reason,
		ObservedAt: p.nowFn(),
	})
	if !delivered {
		go func() { _ = p.Close() }()
	}
}

// --- Bounded single-writer & single-reader goroutines ---

func (p *Provider) enqueueControl(ctx context.Context, inst *connInstance, frame outboundFrame) error {
	select {
	case <-p.closeCh:
		return ErrProviderClosed
	case <-inst.ctx.Done():
		return ErrNotConnected
	case <-ctx.Done():
		return ctx.Err()
	case inst.ctrlOut <- frame:
		return nil
	}
}

func (p *Provider) enqueueMedia(ctx context.Context, inst *connInstance, frame outboundFrame) error {
	select {
	case <-p.closeCh:
		return ErrProviderClosed
	case <-inst.ctx.Done():
		return ErrNotConnected
	case <-ctx.Done():
		return ctx.Err()
	case inst.mediaOut <- frame:
		return nil
	}
}

// runWriter is the SINGLE WebSocket writer goroutine bound strictly to inst.
func (p *Provider) runWriter(inst *connInstance) {
	defer inst.wg.Done()

	writeOne := func(frame outboundFrame) bool {
		if frame.connGen != inst.gen {
			return true
		}

		p.mu.Lock()
		switch frame.kind {
		case frameInterrupt:
			if p.lastActivityEndTurnSeq != frame.turnSeq || p.wireActivityOpen {
				p.mu.Unlock()
				return true
			}
			p.lastActivityEndTurnSeq = 0
			p.wireActivityOpen = true
		case frameToolResponse:
			if frame.epoch <= p.maxRevokedEpoch || frame.turnSeq <= p.invalidatedTurnSeq || (frame.sendCtx != nil && frame.sendCtx.Err() != nil) {
				p.mu.Unlock()
				inst.finishToolPending(frame.toolCallID)
				return true
			}
			if inst.isToolCancelled(frame.toolCallID) {
				p.mu.Unlock()
				inst.finishToolPending(frame.toolCallID)
				return true
			}
		default:
			if frame.turnSeq > 0 {
				if frame.epoch <= p.maxRevokedEpoch || frame.turnSeq <= p.invalidatedTurnSeq || (frame.sendCtx != nil && frame.sendCtx.Err() != nil) {
					p.mu.Unlock()
					return true
				}
			}
			switch frame.kind {
			case frameActivityStart:
				if p.wireActivityOpen {
					p.mu.Unlock()
					return true
				}
				p.wireActivityOpen = true
			case frameAudioChunk:
				if frame.turnSeq > p.wireAudioDirtyTurnSeq {
					p.wireAudioDirtyTurnSeq = frame.turnSeq
				}
			case frameActivityEnd:
				p.wireActivityOpen = false
				if p.wireAudioDirtyTurnSeq == frame.turnSeq {
					p.wireAudioDirtyTurnSeq = 0
				}
				p.lastActivityEndTurnSeq = frame.turnSeq
				if p.activeTurn != nil && p.activeTurn.seq == frame.turnSeq {
					p.activeTurn.activityEndSent = true
				}
			}
		}
		p.mu.Unlock()

		if p.testWriteGate != nil {
			p.testWriteGate(frame.kind)
		}

		// Final synchronous authorization & cancellation re-check IMMEDIATELY before conn.Write (Codex P0-01, P1-08)!
		var activeTurnForWrite *geminiTurnState
		p.mu.Lock()
		if frame.sendCtx != nil && frame.sendCtx.Err() != nil {
			p.mu.Unlock()
			if frame.kind == frameToolResponse {
				inst.finishToolPending(frame.toolCallID)
			}
			return true
		}
		if frame.kind == frameToolResponse && inst.isToolCancelled(frame.toolCallID) {
			p.mu.Unlock()
			inst.finishToolPending(frame.toolCallID)
			return true
		}
		if frame.turnSeq > 0 && p.activeTurn != nil && p.activeTurn.seq == frame.turnSeq {
			activeTurnForWrite = p.activeTurn
			activeTurnForWrite.writeInFlight = true
		}
		p.mu.Unlock()

		// For private media/text/tool frames, bind conn.Write to frame.sendCtx so a mid-write
		// stop fails closed immediately. For frameActivityEnd (zero user data, strictly closing an
		// already-sent turn), line 2090 already rejected pre-write revocations; binding Write to
		// inst.ctx prevents a fast barge-in arriving during conn.Write's epilogue (after the peer
		// already read activityEnd and replied) from tearing down the healthy WebSocket.
		baseCtx := inst.ctx
		if frame.sendCtx != nil && frame.kind != frameActivityEnd {
			baseCtx = frame.sendCtx
		}
		wCtx, cancel := context.WithTimeout(baseCtx, p.opts.WriteTimeout)
		err := inst.conn.Write(wCtx, websocket.MessageText, frame.payload)
		cancel()
		if frame.kind == frameToolResponse {
			inst.finishToolPending(frame.toolCallID)
		}

		// Clear writeInFlight and perform deferred normal-completion context cleanup safely AFTER conn.Write returned (Codex P2-03).
		var deferredSendCancel context.CancelFunc
		if activeTurnForWrite != nil {
			p.mu.Lock()
			activeTurnForWrite.writeInFlight = false
			if activeTurnForWrite.cancelSendAfterWrite {
				activeTurnForWrite.cancelSendAfterWrite = false
				deferredSendCancel = activeTurnForWrite.sendCancel
			}
			p.mu.Unlock()
		}
		if deferredSendCancel != nil {
			deferredSendCancel()
		}
		if err != nil {
			inst.cancel()
			_ = inst.conn.CloseNow()
			return false
		}

		// Update 1 FPS video timestamp strictly AFTER successful wire write (Codex P2-02).
		if frame.kind == frameVideo {
			p.mu.Lock()
			p.lastVideoSentAt = p.nowFn()
			p.mu.Unlock()
		}
		return true
	}

	for {
		select {
		case <-inst.ctx.Done():
			return
		case <-p.closeCh:
			return
		case frame := <-inst.ctrlOut:
			if !writeOne(frame) {
				return
			}
			continue
		default:
		}

		select {
		case <-inst.ctx.Done():
			return
		case <-p.closeCh:
			return
		case frame := <-inst.ctrlOut:
			if !writeOne(frame) {
				return
			}
		case frame := <-inst.mediaOut:
			if !writeOne(frame) {
				return
			}
		}
	}
}

// runReader is the SINGLE bounded WebSocket reader goroutine bound strictly to inst.
func (p *Provider) runReader(inst *connInstance) {
	defer inst.wg.Done()

	for {
		msgType, raw, err := inst.conn.Read(inst.ctx)
		if err != nil {
			p.handleReaderExit(inst, err)
			return
		}
		if msgType != websocket.MessageText && msgType != websocket.MessageBinary {
			continue
		}
		var msg serverMessage
		if uErr := json.Unmarshal(raw, &msg); uErr != nil {
			if errors.Is(uErr, errBoundedCollectionExceeded) {
				p.failTurnToolLimit(inst)
				continue
			}
			p.mu.Lock()
			inHandshake := inst.handshake != nil
			p.mu.Unlock()
			if !inHandshake {
				p.emitWarning("malformed_server_event", "failed to decode Gemini Live server frame")
			}
			continue
		}
		p.handleServerMessage(inst, msg)
	}
}

func (p *Provider) handleReaderExit(inst *connInstance, readErr error) {
	// Never leak raw peer close reasons that could carry sensitive echoes.
	closeStatus := websocket.CloseStatus(readErr)
	reason := "websocket_closed"
	if closeStatus >= 0 {
		reason = fmt.Sprintf("ws_close_%d", int(closeStatus))
	} else if errors.Is(readErr, context.Canceled) {
		reason = "context_canceled"
	}

	p.mu.Lock()
	wasClosed := p.closed
	wasIntentionalRotation := inst.gen <= p.rotatedGen
	hw := inst.handshake
	policy := p.policy

	if wasIntentionalRotation || wasClosed {
		p.mu.Unlock()
		inst.cancel()
		return
	}

	if hw != nil {
		inst.handshake = nil
		p.mu.Unlock()
		inst.cancel()
		hw.fail(fmt.Errorf("gemini: connection closed during handshake (%s)", reason))
		return
	}

	// Only act if this reader belongs to the currently published active connection generation.
	if p.activeConn != inst {
		p.mu.Unlock()
		inst.cancel()
		return
	}

	isIdle := p.activeTurn == nil
	isIdle1008 := closeStatus == websocket.StatusPolicyViolation
	canResume := p.resumable && len(p.resumeHandle) > 0 && inst.gen > p.dirtyConnGen

	// Idle 1008 inactivity disconnect or idle drop with valid resumption handle transfers inst
	// ownership to the coordinator AND publishes rotating=true BEFORE unlocking (Codex P1-05)!
	if isIdle && (isIdle1008 || canResume) {
		p.activeConn = nil
		p.failedInsts = append(p.failedInsts, inst)
		p.markRotatingLocked()
		rotReason := "resumable_drop_recovery"
		if isIdle1008 {
			rotReason = "idle_1008_recovery"
		}
		p.queueRotationLocked(rotReason, inst.gen, false)
		p.mu.Unlock()
		inst.cancel()
		p.wakeRotationCoordinator()
		return
	}

	// Non-recoverable disconnect: fail closed cleanly.
	p.activeConn = nil
	var activeTurn *geminiTurnState
	var disconnectEpoch uint64
	if p.activeTurn != nil {
		activeTurn = p.activeTurn
		disconnectEpoch = p.activeTurn.epoch
		p.activeTurn.phase = phaseTerminal
		p.activeTurn = nil
	} else {
		disconnectEpoch = p.latestKnownEpoch
	}
	p.clearDrainingQueueLocked()
	p.connected = false
	p.mu.Unlock()

	inst.cancel()
	_ = inst.conn.CloseNow()
	if activeTurn != nil {
		activeTurn.cancelContexts()
	}
	if policy.SessionID() != "" {
		p.emitTerminalDisconnect(policy.SessionID(), disconnectEpoch, reason)
	}
}

func (p *Provider) handleServerMessage(inst *connInstance, msg serverMessage) {
	// Generation-scoped handshake check: clear inst.handshake atomically on setupComplete so
	// immediate server pushes (sessionResumptionUpdate / goAway) on the next frame are never dropped.
	p.mu.Lock()
	hw := inst.handshake
	if hw != nil && len(msg.SetupComplete) > 0 {
		inst.handshake = nil
		p.mu.Unlock()
		hw.onSetupComplete()
		return
	}
	p.mu.Unlock()
	if hw != nil {
		return
	}

	// 1. Session resumption handle updates (strictly rejected for closed or retired generations - Codex P2-04).
	if msg.SessionResumptionUpdate != nil {
		p.handleSessionResumptionUpdate(inst, msg.SessionResumptionUpdate)
	}

	// 2. Server GoAway warning (retains absolute monotonic drain deadline - Codex P1-07).
	if msg.GoAway != nil {
		p.handleGoAway(inst, msg.GoAway)
	}

	// Determine whether this message carries a terminal turn boundary for partial vs final billing (Codex P0-03).
	isTurnTerminal := msg.ServerContent != nil &&
		((msg.ServerContent.TurnComplete && !isInteractionStillInProgress(msg.ServerContent.InteractionStatus)) ||
			msg.ServerContent.Interrupted)

	// 3. Usage metadata (exact cumulative monetary delta accounting + draining-first attribution - Codex P1-01, P1-02).
	if msg.UsageMetadata != nil {
		p.handleUsageMetadata(inst, msg.UsageMetadata, isTurnTerminal)
	}

	// 4. Tool call cancellation (revokes queued responses AND emits EventToolCallCancelled for pending overlays - Codex P1-08).
	if msg.ToolCallCancellation != nil {
		p.handleToolCallCancellation(inst, msg.ToolCallCancellation)
	}

	// 5. Non-blocking read-only annotate_screen tool calls.
	if msg.ToolCall != nil {
		p.handleToolCalls(inst, msg.ToolCall)
	}

	// 6. Streaming audio, output transcription, interruption, and turn completion (draining-aware - Codex P0-02).
	if msg.ServerContent != nil {
		p.handleServerContent(inst, msg.ServerContent)
	}
}

func (p *Provider) handleSessionResumptionUpdate(inst *connInstance, upd *serverSessionResumptionUpdate) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Reject late updates from closed or retired/dirty generations so handles cannot be repopulated after wipe (Codex P2-04).
	if p.closed || inst.gen <= p.rotatedGen || inst.gen <= p.dirtyConnGen {
		return
	}
	if p.activeConn != nil && p.activeConn != inst {
		return
	}
	if !upd.Resumable {
		if len(p.resumeHandle) > 0 {
			config.ZeroBytes(p.resumeHandle)
			p.resumeHandle = nil
		}
		p.resumable = false
		return
	}
	if upd.NewHandle != "" {
		if valid, ok := validBoundedResumeHandle(upd.NewHandle); ok {
			if len(p.resumeHandle) > 0 {
				config.ZeroBytes(p.resumeHandle)
			}
			p.resumeHandle = []byte(valid)
			p.resumable = true
		}
	}
}

func (p *Provider) handleGoAway(inst *connInstance, ga *serverGoAwayPayload) {
	timeLeft, ok := parseProtobufDuration(ga.TimeLeft)
	if !ok {
		p.scheduleGoAwayTimers(0, inst.gen)
		return
	}
	p.scheduleGoAwayTimers(timeLeft, inst.gen)
}

// handleUsageMetadata computes exact incremental monetary delta (NEVER proportional scaling)
// and attributes usage to the exact draining, active, or settled turn (Codex P0-03, P1-01, P1-02).
func (p *Provider) handleUsageMetadata(inst *connInstance, u *serverUsageMetadata, isTurnTerminal bool) {
	inTok, outTok, totalCostUSD := estimateUsageCostUSD(u)
	if inTok == 0 && outTok == 0 {
		return
	}

	var sid, tid, respID string
	var ep uint64
	var deltaIn, deltaOut int64
	var deltaCost float64
	var partial bool

	p.mu.Lock()
	// Update retained billable context size from authoritative server promptTokenCount (Codex P0-03).
	if inTok > p.retainedContextTokens {
		p.retainedContextTokens = inTok
		if p.opts.CompressionTriggerTokens > 0 && p.retainedContextTokens > p.opts.CompressionTriggerTokens {
			p.retainedContextTokens = p.opts.CompressionTriggerTokens
		}
	}

	applyDelta := func(seq uint64, sID, tID string, epoch uint64, usageSeq *uint64, repIn, repOut *int64, repCost *float64, isPartial bool) {
		dIn := max(inTok-*repIn, 0)
		dOut := max(outTok-*repOut, 0)
		dCost := totalCostUSD - *repCost
		if dIn == 0 && dOut == 0 && dCost <= 0 {
			return
		}
		if dCost < 0 || (dCost == 0 && (dIn > 0 || dOut > 0)) {
			// Conservative fallback if upstream revised modality breakdown downward.
			dCost = float64(dIn)*priceFallbackInputPer1M/1e6 + float64(dOut)*priceFallbackOutputPer1M/1e6
		}
		*repIn = max(*repIn, inTok)
		*repOut = max(*repOut, outTok)
		*repCost = max(*repCost+dCost, totalCostUSD)
		*usageSeq++
		sid, ep, tid = sID, epoch, tID
		respID = fmt.Sprintf("gem-g%d-t%d-u%d", inst.gen, seq, *usageSeq)
		deltaIn, deltaOut, deltaCost = dIn, dOut, dCost
		partial = isPartial
	}

	// Attribution priority:
	// 1. Draining interrupted response (guarantees delayed Turn A usage NEVER lands on Turn B - Codex P1-02).
	// 2. Active turn that has already sent activityEnd or entered generation.
	// 3. Most recent settled turn history entry (for usage frames trailing immediately after turnComplete).
	if len(p.drainingQueue) > 0 {
		dr := p.drainingQueue[0]
		applyDelta(dr.seq, dr.sessionID, dr.turnID, dr.epoch, &dr.usageSeq, &dr.reportedInTokens, &dr.reportedOutTokens, &dr.reportedCostUSD, false)
	} else if t := p.activeTurn; t != nil && (t.activityEndSent || t.phase == phaseGenerating) && t.epoch > p.maxRevokedEpoch && t.seq > p.invalidatedTurnSeq {
		applyDelta(t.seq, t.sessionID, t.turnID, t.epoch, &t.usageSeq, &t.reportedInTokens, &t.reportedOutTokens, &t.reportedCostUSD, !isTurnTerminal)
	} else if n := len(p.settledHistory); n > 0 {
		ls := p.settledHistory[n-1]
		applyDelta(ls.seq, ls.sessionID, ls.turnID, ls.epoch, &ls.usageSeq, &ls.reportedInTokens, &ls.reportedOutTokens, &ls.reportedCostUSD, false)
	}
	p.mu.Unlock()

	if respID == "" || (deltaIn == 0 && deltaOut == 0 && deltaCost <= 0) {
		return
	}
	p.emitCritical(inst.ctx, realtime.Event{
		Kind:       realtime.EventUsage,
		SessionID:  sid,
		Epoch:      ep,
		TurnID:     tid,
		ResponseID: respID,
		Usage: &realtime.UsageDelta{
			ResponseID:       respID,
			InputTokens:      deltaIn,
			OutputTokens:     deltaOut,
			ConfirmedCostUSD: deltaCost,
			CostEstimated:    true,
			Partial:          partial,
		},
	})
}

func (p *Provider) handleToolCallCancellation(inst *connInstance, c *serverToolCallCancellation) {
	if len(c.IDs) == 0 {
		return
	}
	cancelledIDs := make([]string, 0, len(c.IDs))
	for _, rawID := range c.IDs {
		id, ok := validBoundedServerID(rawID)
		if !ok {
			continue
		}
		inst.recordToolCancelled(id)
		cancelledIDs = append(cancelledIDs, id)
	}
	if len(cancelledIDs) == 0 {
		return
	}

	p.mu.Lock()
	sid := p.policy.SessionID()
	ep := p.latestKnownEpoch
	var tid string
	if p.activeTurn != nil {
		ep = p.activeTurn.epoch
		tid = p.activeTurn.turnID
	}
	p.mu.Unlock()

	// Emit structured EventToolCallCancelled so TutorEngine revokes pending/applied overlays (Codex P1-08).
	if sid != "" {
		p.emitCritical(inst.ctx, realtime.Event{
			Kind:                 realtime.EventToolCallCancelled,
			SessionID:            sid,
			Epoch:                ep,
			TurnID:               tid,
			CancelledToolCallIDs: cancelledIDs,
			ReasonCode:           "tool_call_cancelled",
		})
	}
	p.emitWarning("tool_call_cancelled", fmt.Sprintf("server cancelled %d pending tool call(s)", len(cancelledIDs)))
}

func (p *Provider) handleToolCalls(inst *connInstance, tc *serverToolCallPayload) {
	if len(tc.FunctionCalls) == 0 {
		return
	}
	if len(tc.FunctionCalls) > MaxToolCallsPerMessage {
		p.failTurnToolLimit(inst)
		return
	}

	for _, fc := range tc.FunctionCalls {
		callID, ok := validBoundedServerID(fc.ID)
		if !ok {
			p.emitWarning("tool_call_invalid_id", "toolCall missing or oversized call id")
			continue
		}
		if inst.isToolCancelled(callID) {
			continue
		}

		p.mu.Lock()
		// Ignore delayed tool calls belonging to a draining interrupted response (Codex P0-02).
		if len(p.drainingQueue) > 0 {
			p.mu.Unlock()
			return
		}
		t := p.activeTurn
		if t == nil || (!t.activityEndSent && t.phase != phaseGenerating) || t.epoch <= p.maxRevokedEpoch || t.seq <= p.invalidatedTurnSeq {
			p.mu.Unlock()
			return
		}
		t.phase = phaseGenerating
		if _, dup := t.seenCalls[callID]; dup {
			p.mu.Unlock()
			continue
		}
		if t.callsInTurn >= MaxToolCallsPerTurn {
			p.mu.Unlock()
			p.failTurnToolLimit(inst)
			return
		}
		t.seenCalls[callID] = struct{}{}
		t.callsInTurn++
		tSeq := t.seq
		tSendCtx := t.sendCtx
		tctx := turnAnnotationContext{
			SessionID:       t.sessionID,
			Epoch:           t.epoch,
			TurnID:          t.turnID,
			ObservationID:   t.obsID,
			DisplayRevision: t.displayRev,
			TargetRevision:  t.targetRev,
			DefaultTileID:   t.defaultTileID,
		}
		p.mu.Unlock()

		env, cmds, err := parseAnnotateScreenToolCall(fc.Name, fc.Args, tctx)
		if err != nil {
			errCode := "invalid_arguments"
			if errors.Is(err, ErrDisallowedTool) {
				errCode = "disallowed_tool"
			}
			p.emitWarning(errCode, "rejected model tool call")
			if outPayload, mErr := buildToolResponsePayload(callID, safeToolNameForAck(fc.Name), false, 0, errCode); mErr == nil {
				inst.markToolPending(callID)
				if qErr := p.enqueueMedia(inst.ctx, inst, outboundFrame{
					connGen:    inst.gen,
					turnSeq:    tSeq,
					epoch:      tctx.Epoch,
					kind:       frameToolResponse,
					toolCallID: callID,
					sendCtx:    tSendCtx,
					payload:    outPayload,
				}); qErr != nil {
					inst.finishToolPending(callID)
				}
			}
			continue
		}

		// Re-check cancellation before emitting annotation batch or queueing acknowledgement.
		if inst.isToolCancelled(callID) {
			continue
		}

		respID := fmt.Sprintf("gem-g%d-t%d", inst.gen, tSeq)
		p.emitCritical(inst.ctx, realtime.Event{
			Kind:          realtime.EventAnnotationBatch,
			SessionID:     tctx.SessionID,
			Epoch:         tctx.Epoch,
			TurnID:        tctx.TurnID,
			ResponseID:    respID,
			ToolCallID:    callID,
			AnnotationEnv: env,
			Annotations:   cmds,
		})

		if inst.isToolCancelled(callID) {
			continue
		}
		if outPayload, mErr := buildToolResponsePayload(callID, AnnotateScreenToolName, true, len(cmds), ""); mErr == nil {
			inst.markToolPending(callID)
			if qErr := p.enqueueMedia(inst.ctx, inst, outboundFrame{
				connGen:    inst.gen,
				turnSeq:    tSeq,
				epoch:      tctx.Epoch,
				kind:       frameToolResponse,
				toolCallID: callID,
				sendCtx:    tSendCtx,
				payload:    outPayload,
			}); qErr != nil {
				inst.finishToolPending(callID)
			}
		}
	}
}

func safeToolNameForAck(raw string) string {
	if id, ok := validBoundedServerID(strings.TrimSpace(raw)); ok {
		return id
	}
	return "unknown_tool"
}

// failTurnToolLimit routes over-limit failures through a unified terminal transition that
// invalidates remaining outbound work, cancels turn contexts, preserves billing attribution,
// resets dirty connections, and wakes deferred rotations (Codex P1-09).
func (p *Provider) failTurnToolLimit(inst *connInstance) {
	var turn *geminiTurnState
	var sid, tid string
	var ep, tSeq uint64
	var emitAudioDone bool
	var wakeRot bool

	p.mu.Lock()
	t := p.activeTurn
	if t == nil {
		p.mu.Unlock()
		p.emitWarning("tool_call_limit_exceeded", "inbound message exceeded bounded collection limit")
		return
	}
	turn = t
	sid, ep, tid, tSeq = t.sessionID, t.epoch, t.turnID, t.seq
	emitAudioDone = t.audioWasStreamed
	if t.seq > p.invalidatedTurnSeq {
		p.invalidatedTurnSeq = t.seq
	}
	p.pushSettledHistoryLocked(t.toBillingSlot())
	t.phase = phaseTerminal
	p.activeTurn = nil

	if p.wireAudioDirtyTurnSeq == t.seq && p.activeConn == inst {
		p.markDirtyAndQueueRotationLocked("tool_limit_dirty_reset", inst.gen)
		wakeRot = true
	} else if p.pendingRotation && p.activeConn != nil {
		p.queueRotationLocked(p.pendingRotationReason, p.activeConn.gen, p.pendingMustReset)
		p.pendingRotation = false
		p.pendingRotationReason = ""
		p.pendingMustReset = false
		wakeRot = true
	}
	p.mu.Unlock()

	turn.cancelContexts()

	respID := fmt.Sprintf("gem-g%d-t%d", inst.gen, tSeq)
	if emitAudioDone {
		p.emitCritical(inst.ctx, realtime.Event{
			Kind:       realtime.EventAudioDone,
			SessionID:  sid,
			Epoch:      ep,
			TurnID:     tid,
			ResponseID: respID,
		})
	}
	p.emitCritical(inst.ctx, realtime.Event{
		Kind:       realtime.EventError,
		SessionID:  sid,
		Epoch:      ep,
		TurnID:     tid,
		ResponseID: respID,
		ReasonCode: "tool_call_limit_exceeded",
		Err:        errors.New("gemini: per-turn tool call limit exceeded"),
	})
	if wakeRot {
		p.wakeRotationCoordinator()
	}
}

func (p *Provider) handleServerContent(inst *connInstance, sc *serverContentPayload) {
	p.mu.Lock()
	// Drain interrupted prior response(s) through their terminal boundary BEFORE letting any
	// successor turn consume inbound response events (Codex P0-02)!
	if len(p.drainingQueue) > 0 {
		dr := p.drainingQueue[0]
		if sc.Interrupted && sc.TurnComplete {
			p.popDrainingHeadLocked()
			p.mu.Unlock()
			return
		}
		if sc.Interrupted {
			dr.sawInterrupted = true
			p.mu.Unlock()
			return
		}
		if sc.TurnComplete && !isInteractionStillInProgress(sc.InteractionStatus) {
			p.popDrainingHeadLocked()
			p.mu.Unlock()
			return
		}
		// If server already sent interrupted (without separate turnComplete) and now fresh content
		// for a submitted successor turn arrives, finish draining A and deliver to B.
		hasFreshContent := (sc.ModelTurn != nil && len(sc.ModelTurn.Parts) > 0) ||
			(sc.OutputTranscription != nil && sc.OutputTranscription.Text != "")
		if dr.sawInterrupted && hasFreshContent && p.activeTurn != nil && p.activeTurn.activityEndSent {
			p.popDrainingHeadLocked()
		} else {
			// Delayed audio/text belonging to draining Turn A -> drop silently!
			p.mu.Unlock()
			return
		}
	}

	t := p.activeTurn
	if t == nil || t.epoch <= p.maxRevokedEpoch || t.seq <= p.invalidatedTurnSeq {
		p.mu.Unlock()
		return
	}
	// Handle user-side inputTranscription while uploading (before activityEndSent) OR during generation
	// without advancing phase prematurely or mixing it with assistant EventTranscriptDelta (v0.5.1 Batch 1.5).
	if !t.activityEndSent && t.phase != phaseGenerating {
		userTxt := ""
		if sc.InputTranscription != nil {
			userTxt = sc.InputTranscription.Text
		}
		sid, ep, tid, tSeq := t.sessionID, t.epoch, t.turnID, t.seq
		p.mu.Unlock()
		if userTxt != "" {
			p.emitBestEffort(realtime.Event{
				Kind:       realtime.EventUserTranscript,
				SessionID:  sid,
				Epoch:      ep,
				TurnID:     tid,
				ResponseID: fmt.Sprintf("gem-g%d-t%d", inst.gen, tSeq),
				Text:       userTxt,
			})
		}
		return
	}
	t.phase = phaseGenerating
	sid, ep, tid, tSeq := t.sessionID, t.epoch, t.turnID, t.seq
	p.mu.Unlock()

	respID := fmt.Sprintf("gem-g%d-t%d", inst.gen, tSeq)

	// 1. Server-side interruption releases active turn cleanly and cancels child contexts (Codex P2-03).
	if sc.Interrupted {
		var emitAudioDone bool
		var wakeRot bool
		var finishedTurn *geminiTurnState

		p.mu.Lock()
		if p.activeTurn == t {
			finishedTurn = t
			emitAudioDone = t.audioWasStreamed
			p.pushSettledHistoryLocked(t.toBillingSlot())
			t.phase = phaseTerminal
			p.activeTurn = nil
			if p.pendingRotation && p.activeConn != nil {
				p.queueRotationLocked(p.pendingRotationReason, p.activeConn.gen, p.pendingMustReset)
				p.pendingRotation = false
				p.pendingRotationReason = ""
				p.pendingMustReset = false
				wakeRot = true
			}
		}
		p.mu.Unlock()

		if finishedTurn != nil {
			finishedTurn.cancelContexts()
		}
		if emitAudioDone {
			p.emitCritical(inst.ctx, realtime.Event{
				Kind:       realtime.EventAudioDone,
				SessionID:  sid,
				Epoch:      ep,
				TurnID:     tid,
				ResponseID: respID,
			})
		}
		p.emitCritical(inst.ctx, realtime.Event{
			Kind:       realtime.EventError,
			SessionID:  sid,
			Epoch:      ep,
			TurnID:     tid,
			ResponseID: respID,
			ReasonCode: "response_interrupted",
			Err:        errors.New("gemini: server interrupted response"),
		})
		if wakeRot {
			p.wakeRotationCoordinator()
		}
		return
	}

	// 2a. Read-only user input audio transcription (untrusted subtitle only; never routed to TTS/logs/approval).
	if sc.InputTranscription != nil && sc.InputTranscription.Text != "" {
		p.emitBestEffort(realtime.Event{
			Kind:       realtime.EventUserTranscript,
			SessionID:  sid,
			Epoch:      ep,
			TurnID:     tid,
			ResponseID: respID,
			Text:       sc.InputTranscription.Text,
		})
	}

	// 2b. Output audio transcription deltas.
	if sc.OutputTranscription != nil && sc.OutputTranscription.Text != "" {
		p.mu.Lock()
		if p.activeTurn == t {
			t.hasOutputTranscr = true
		}
		p.mu.Unlock()
		p.emitBestEffort(realtime.Event{
			Kind:       realtime.EventTranscriptDelta,
			SessionID:  sid,
			Epoch:      ep,
			TurnID:     tid,
			ResponseID: respID,
			Text:       sc.OutputTranscription.Text,
		})
	}

	// 3. Model turn parts (24 kHz mono PCM16 inlineData + non-thought text).
	if sc.ModelTurn != nil {
		for _, part := range sc.ModelTurn.Parts {
			if part.Thought {
				// Never forward internal thinking traces as user captions.
				continue
			}
			if part.InlineData != nil && part.InlineData.Data != "" {
				mimeLower := strings.ToLower(strings.TrimSpace(part.InlineData.MIMEType))
				if strings.HasPrefix(mimeLower, "audio/pcm") {
					pcm, err := base64.StdEncoding.DecodeString(part.InlineData.Data)
					if err != nil {
						p.emitWarning("audio_decode_failed", "invalid base64 PCM audio delta")
						continue
					}
					if len(pcm) > 0 {
						p.mu.Lock()
						if p.activeTurn == t {
							t.audioWasStreamed = true
						}
						p.mu.Unlock()
						p.emitCritical(inst.ctx, realtime.Event{
							Kind:       realtime.EventAudioDelta,
							SessionID:  sid,
							Epoch:      ep,
							TurnID:     tid,
							ResponseID: respID,
							AudioPCM16: pcm,
						})
					}
				}
			}
			if part.Text != "" {
				p.mu.Lock()
				skipText := p.activeTurn == t && t.hasOutputTranscr
				p.mu.Unlock()
				if !skipText {
					p.emitBestEffort(realtime.Event{
						Kind:       realtime.EventTranscriptDelta,
						SessionID:  sid,
						Epoch:      ep,
						TurnID:     tid,
						ResponseID: respID,
						Text:       part.Text,
					})
				}
			}
		}
	}

	// 4. Turn completion (guard against in-progress interactionStatus & cancel child contexts - Codex P2-03).
	if sc.TurnComplete && !isInteractionStillInProgress(sc.InteractionStatus) {
		var emitAudioDone bool
		var wakeRot bool
		var submitCancel context.CancelFunc
		var sendCancelNow context.CancelFunc

		p.mu.Lock()
		if p.activeTurn == t {
			emitAudioDone = t.audioWasStreamed
			p.pushSettledHistoryLocked(t.toBillingSlot())
			t.phase = phaseTerminal
			p.activeTurn = nil
			submitCancel = t.submitCancel
			if t.writeInFlight {
				// Defer sendCancel until conn.Write returns microseconds later so healthy WebSocket is never closed mid-return!
				t.cancelSendAfterWrite = true
			} else {
				sendCancelNow = t.sendCancel
			}
			if p.pendingRotation && p.activeConn != nil {
				p.queueRotationLocked(p.pendingRotationReason, p.activeConn.gen, p.pendingMustReset)
				p.pendingRotation = false
				p.pendingRotationReason = ""
				p.pendingMustReset = false
				wakeRot = true
			}
		}
		p.mu.Unlock()

		if submitCancel != nil {
			submitCancel()
		}
		if sendCancelNow != nil {
			sendCancelNow()
		}
		if emitAudioDone {
			p.emitCritical(inst.ctx, realtime.Event{
				Kind:       realtime.EventAudioDone,
				SessionID:  sid,
				Epoch:      ep,
				TurnID:     tid,
				ResponseID: respID,
			})
		}
		p.emitCritical(inst.ctx, realtime.Event{
			Kind:       realtime.EventTurnComplete,
			SessionID:  sid,
			Epoch:      ep,
			TurnID:     tid,
			ResponseID: respID,
		})
		if wakeRot {
			p.wakeRotationCoordinator()
		}
	}
}

func isInteractionStillInProgress(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "IN_PROGRESS", "INTERACTION_STATUS_IN_PROGRESS", "RUNNING", "PENDING", "THINKING":
		return true
	default:
		return false
	}
}

func (p *Provider) emitWarning(code, detail string) {
	p.mu.Lock()
	sid := p.policy.SessionID()
	ep := p.latestKnownEpoch
	if p.activeTurn != nil {
		ep = p.activeTurn.epoch
	}
	p.mu.Unlock()
	if sid == "" {
		return
	}
	p.emitBestEffort(realtime.Event{
		Kind:       realtime.EventWarning,
		SessionID:  sid,
		Epoch:      ep,
		ReasonCode: code,
		Text:       detail,
	})
}

func hasNonEmptyAudio(chunks [][]byte) bool {
	for _, ch := range chunks {
		if len(ch) > 0 {
			return true
		}
	}
	return false
}
