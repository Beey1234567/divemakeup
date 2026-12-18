package doubao

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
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

var _ realtime.Provider = (*Provider)(nil)

// Options configures a single-use Doubao-Seed-Realtime-1.0 WebSocket Tutor provider.
type Options struct {
	Secrets          config.SecretReader
	Budget           *control.SessionBudget
	Voice            string
	Instructions     string
	ReadLimitBytes   int64
	DialTimeout      time.Duration
	HandshakeTimeout time.Duration
	WriteTimeout     time.Duration

	// Unexported test-only seams for deterministic mock WS contract tests.
	testDialURL    string
	testHTTPClient *http.Client
}

type doubaoTurn struct {
	seq              uint64
	sessionID        string
	turnID           string
	epoch            uint64
	obsID            string
	displayRev       uint64
	targetRev        uint64
	defaultTileID    string
	activeRespID     string
	activeQuestionID string
	speaking         bool
	audioStreamed    bool
	callsInTurn      int
	seenCalls        map[string]struct{}
	commitWaitCh     chan struct{}
	commitOnce       sync.Once
	revoked          bool
	completed        bool
}

func (t *doubaoTurn) markCommitted() {
	t.commitOnce.Do(func() { close(t.commitWaitCh) })
}

// Provider implements realtime.Provider over ByteDance Volcengine Doubao-Seed-Realtime-1.0 JSON V3 WS API.
type Provider struct {
	opts   Options
	events chan realtime.Event

	emitMu       sync.Mutex
	eventsClosed bool

	mu                 sync.Mutex
	used               bool
	closed             bool
	connected          bool
	policy             config.SessionPolicy
	budget             *control.SessionBudget
	conn               *websocket.Conn
	connCtx            context.Context
	connCancel         context.CancelFunc
	connGen            uint64
	writeMu            sync.Mutex
	sessionCreatedCh   chan struct{}
	sessionCreatedOk   bool
	sessionClosedCh    chan struct{}
	sessionClosedOk    bool
	handshakeErr       error
	lastVideoSentAt    time.Time
	maxRevokedEpoch    uint64
	nextTurnSeq        uint64
	activeTurn         *doubaoTurn
	settledRespIDs     map[string]struct{}
	retiredRespIDs     map[string]struct{}
	retiredQuestionIDs map[string]struct{}

	eventSeq atomic.Uint64
	frameSeq atomic.Uint64
	wg       sync.WaitGroup
}

// NewProvider creates a single-use Doubao-Seed-Realtime-1.0 real-time provider.
func NewProvider(opts Options) (*Provider, error) {
	if opts.Secrets == nil {
		return nil, ErrMissingSecretReader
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
	return &Provider{
		opts:               opts,
		budget:             opts.Budget,
		events:             make(chan realtime.Event, eventChannelSize),
		sessionCreatedCh:   make(chan struct{}),
		sessionClosedCh:    make(chan struct{}),
		settledRespIDs:     make(map[string]struct{}),
		retiredRespIDs:     make(map[string]struct{}),
		retiredQuestionIDs: make(map[string]struct{}),
	}, nil
}

func (p *Provider) Name() string { return ProviderName }

func (p *Provider) SetBudget(b *control.SessionBudget) {
	p.mu.Lock()
	p.budget = b
	p.mu.Unlock()
}

func (p *Provider) Capabilities() realtime.ProviderCapabilities {
	return realtime.ProviderCapabilities{
		SupportsOnDemandTurnImage:     true,
		SupportsContinuousVideo:       true,
		SupportsAudioInput:            true,
		SupportsAudioOutput:           true,
		SupportsStructuredAnnotations: true,
		SupportsSessionResumption:     false,
		SupportsResponseCancel:        true,
		SupportsAudioTruncate:         false,
		SupportsTextTurn:              true,
		SupportsMuteHint:              true,
		UserTranscriptCap:             realtime.UserTranscriptStreamingPartial,
		MaxImageBase64Bytes:           MaxImageBase64Bytes,
		TargetMicSampleRate:           InputSampleRateHz,
		OutputSampleRate:              OutputSampleRateHz,
	}
}

func (p *Provider) Events() <-chan realtime.Event { return p.events }

func (p *Provider) nextEventID(prefix string) string {
	return fmt.Sprintf("%s_%d", prefix, p.eventSeq.Add(1))
}

func newHardenedHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return ErrRedirectDisallowed
		},
	}
}

// Connect dials the verified Doubao-Seed-Realtime-1.0 endpoint using ONLY X-Api-Key header,
// sends session.create, and waits for session.created.
func (p *Provider) Connect(ctx context.Context, policy config.SessionPolicy) error {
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
	p.mu.Unlock()

	if policy.Provider() != config.ProviderDoubao || strings.TrimSpace(policy.SessionID()) == "" || policy.Epoch() == 0 {
		p.closeEvents()
		return ErrInvalidPolicy
	}

	dialURL := policy.Endpoint()
	if p.opts.testDialURL != "" {
		dialURL = p.opts.testDialURL
	} else {
		if err := config.VerifyOfficialWSSEndpoint(dialURL); err != nil {
			p.closeEvents()
			return fmt.Errorf("%w: %v", ErrDisallowedEndpoint, err)
		}
		if dialURL != config.EndpointDoubaoSeedRealtime {
			p.closeEvents()
			return ErrDisallowedEndpoint
		}
	}

	// Strictly read SecretKeyDoubaoAPIKey (never falls back to Volcengine Ark key!).
	apiKey, err := p.opts.Secrets.Get(config.SecretKeyDoubaoAPIKey)
	if err != nil {
		p.closeEvents()
		return fmt.Errorf("%w: %v", ErrInvalidCredentials, err)
	}
	defer config.ZeroBytes(apiKey)
	if len(strings.TrimSpace(string(apiKey))) == 0 {
		p.closeEvents()
		return ErrInvalidCredentials
	}

	httpClient := p.opts.testHTTPClient
	if httpClient == nil {
		httpClient = newHardenedHTTPClient()
	} else {
		cp := *httpClient
		cp.CheckRedirect = func(*http.Request, []*http.Request) error {
			return ErrRedirectDisallowed
		}
		httpClient = &cp
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, p.opts.DialTimeout)
	defer dialCancel()

	hdr := http.Header{}
	hdr.Set("X-Api-Key", strings.TrimSpace(string(apiKey)))

	conn, _, err := websocket.Dial(dialCtx, dialURL, &websocket.DialOptions{
		HTTPClient: httpClient,
		HTTPHeader: hdr,
	})
	if err != nil {
		p.closeEvents()
		return errors.New("doubao: websocket dial failed")
	}
	conn.SetReadLimit(p.opts.ReadLimitBytes)

	connCtx, connCancel := context.WithCancel(context.Background())

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		connCancel()
		_ = conn.CloseNow()
		p.closeEvents()
		return ErrProviderClosed
	}
	p.policy = policy
	p.conn = conn
	p.connCtx = connCtx
	p.connCancel = connCancel
	p.connGen++
	gen := p.connGen
	p.wg.Add(1)
	p.mu.Unlock()

	go p.readLoop(connCtx, conn, gen)

	voice := strings.TrimSpace(p.opts.Voice)
	if voice == "" {
		voice = DefaultVoice
	}
	createPayload, err := buildSessionCreatePayload(p.nextEventID("sc"), policy.Model(), voice, p.opts.Instructions)
	if err != nil {
		_ = p.Close()
		return err
	}
	if err := p.writeFrame(ctx, createPayload); err != nil {
		_ = p.Close()
		return fmt.Errorf("doubao: send session.create: %w", err)
	}

	hsCtx, hsCancel := context.WithTimeout(ctx, p.opts.HandshakeTimeout)
	defer hsCancel()
	select {
	case <-p.sessionCreatedCh:
		p.mu.Lock()
		hsErr := p.handshakeErr
		if hsErr == nil && !p.closed {
			p.connected = true
		}
		p.mu.Unlock()
		if hsErr != nil {
			_ = p.Close()
			return hsErr
		}
	case <-hsCtx.Done():
		_ = p.Close()
		return fmt.Errorf("doubao: wait session.created: %w", hsCtx.Err())
	}

	p.emit(realtime.Event{
		Kind:       realtime.EventSessionReady,
		SessionID:  policy.SessionID(),
		Epoch:      policy.Epoch(),
		ObservedAt: time.Now(),
	})
	return nil
}

// SendMuteHint transmits official Doubao input_audio_mute.commit / input_audio_unmute.commit
// events so soft-sleep pauses avoid upstream 52000042 audio idle timeout disconnects.
func (p *Provider) SendMuteHint(ctx context.Context, muted bool) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrProviderClosed
	}
	if !p.connected {
		p.mu.Unlock()
		return ErrNotConnected
	}
	p.mu.Unlock()

	typ := "input_audio_unmute.commit"
	if muted {
		typ = "input_audio_mute.commit"
	}
	payload, err := buildSimpleEvent(p.nextEventID("mute"), typ)
	if err != nil {
		return err
	}
	return p.writeFrame(ctx, payload)
}

// SubmitTurn transmits optional JPEG screen frame (<=2 FPS), PCM16 audio chunks (+ commit),
// and/or user text context via official Doubao-Seed-Realtime-1.0 JSON V3 events.
func (p *Provider) SubmitTurn(ctx context.Context, in realtime.TurnInput) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrProviderClosed
	}
	if !p.connected {
		p.mu.Unlock()
		return ErrNotConnected
	}
	if in.Epoch == 0 || in.Epoch <= p.maxRevokedEpoch {
		p.mu.Unlock()
		return ErrEpochRevoked
	}
	p.nextTurnSeq++
	t := &doubaoTurn{
		seq:          p.nextTurnSeq,
		sessionID:    p.policy.SessionID(),
		turnID:       in.TurnID,
		epoch:        in.Epoch,
		seenCalls:    make(map[string]struct{}),
		commitWaitCh: make(chan struct{}),
	}
	if in.Observation != nil {
		t.obsID = in.Observation.ObservationID
		t.displayRev = in.Observation.DisplayRevision
		t.targetRev = in.Observation.TargetRevision
		if len(in.Observation.Layout.Tiles) > 0 {
			t.defaultTileID = in.Observation.Layout.Tiles[0].DisplayID
		}
	}
	if p.activeTurn != nil {
		p.retireTurnIDsLocked(p.activeTurn, "", "")
	}
	p.activeTurn = t
	lastVid := p.lastVideoSentAt
	p.mu.Unlock()

	// 1. Optional screen frame (strictly <= 2 FPS via input_image_buffer.append).
	if in.Observation != nil && len(in.Observation.EncodedJPEG) > 0 {
		now := time.Now()
		if lastVid.IsZero() || now.Sub(lastVid) >= MinVideoFrameInterval {
			frameID := fmt.Sprintf("frame_%d", p.frameSeq.Add(1))
			imgPayload, err := buildImageAppendPayload(p.nextEventID("img"), frameID, in.Observation.EncodedJPEG)
			if err != nil {
				return err
			}
			if err := p.writeFrame(ctx, imgPayload); err != nil {
				return err
			}
			p.mu.Lock()
			p.lastVideoSentAt = now
			p.mu.Unlock()
		}
	}

	// 2. Optional user text / observation context item.
	trimmedText := strings.TrimSpace(in.Text)
	if trimmedText != "" || t.obsID != "" {
		msg := trimmedText
		if t.obsID != "" {
			prefix := fmt.Sprintf("[Screen observation_id=%s", t.obsID)
			if t.defaultTileID != "" {
				prefix += fmt.Sprintf(" tile_id=%s", t.defaultTileID)
			}
			prefix += "]"
			if msg != "" {
				msg = prefix + "\n" + msg
			} else {
				msg = prefix
			}
		}
		if msg != "" {
			txtPayload, err := buildUserTextItemPayload(p.nextEventID("msg"), p.nextEventID("item"), msg)
			if err != nil {
				return err
			}
			if err := p.writeFrame(ctx, txtPayload); err != nil {
				return err
			}
		}
	}

	// 3. Optional 16kHz PCM16 audio chunks sliced to 20ms (640B) + input_audio_buffer.commit.
	sentAudio := false
	for _, buf := range in.AudioPCM16 {
		for off := 0; off < len(buf); off += MaxAudioChunkPCMBytes {
			end := off + MaxAudioChunkPCMBytes
			if end > len(buf) {
				end = len(buf)
			}
			chunk := buf[off:end]
			if len(chunk) == 0 {
				continue
			}
			apPayload, err := buildAudioAppendPayload(p.nextEventID("aud"), chunk)
			if err != nil {
				return err
			}
			if err := p.writeFrame(ctx, apPayload); err != nil {
				return err
			}
			sentAudio = true
		}
	}
	if sentAudio {
		commitPayload, err := buildSimpleEvent(p.nextEventID("cmt"), "input_audio_buffer.commit")
		if err != nil {
			return err
		}
		if err := p.writeFrame(ctx, commitPayload); err != nil {
			return err
		}
		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		select {
		case <-t.commitWaitCh:
		case <-waitCtx.Done():
			return fmt.Errorf("doubao: timed out waiting for input_audio_buffer.committed: %w", waitCtx.Err())
		}
	}
	return nil
}

// CancelTurn synchronously revokes prevEpoch and sends official Doubao response.cancel.
func (p *Provider) CancelTurn(ctx context.Context, prevEpoch, newEpoch uint64) error {
	p.mu.Lock()
	if prevEpoch > p.maxRevokedEpoch {
		p.maxRevokedEpoch = prevEpoch
	}
	if newEpoch > 0 && newEpoch-1 > p.maxRevokedEpoch {
		p.maxRevokedEpoch = newEpoch - 1
	}
	if p.activeTurn != nil && p.activeTurn.epoch <= p.maxRevokedEpoch {
		p.retireTurnIDsLocked(p.activeTurn, "", "")
		p.activeTurn.revoked = true
		p.activeTurn.markCommitted()
		p.activeTurn = nil
	}
	connected := p.connected && !p.closed
	p.mu.Unlock()

	if !connected {
		return nil
	}
	cancelPayload, err := buildSimpleEvent(p.nextEventID("cancel"), "response.cancel")
	if err != nil {
		return err
	}
	return p.writeFrame(ctx, cancelPayload)
}

// Close gracefully sends official session.close, waits up to 300ms for session.closed,
// tears down the WebSocket, and closes the event channel cleanly.
func (p *Provider) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	wasConnected := p.connected
	p.connected = false
	if p.activeTurn != nil {
		p.activeTurn.revoked = true
		p.activeTurn.markCommitted()
		p.activeTurn = nil
	}
	conn := p.conn
	connCancel := p.connCancel
	closedCh := p.sessionClosedCh
	p.mu.Unlock()

	if wasConnected && conn != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), defaultCloseWait)
		if payload, err := buildSimpleEvent(p.nextEventID("close"), "session.close"); err == nil {
			_ = p.writeFrame(closeCtx, payload)
			select {
			case <-closedCh:
			case <-closeCtx.Done():
			}
		}
		cancel()
	}

	if connCancel != nil {
		connCancel()
	}
	if conn != nil {
		_ = conn.Close(websocket.StatusNormalClosure, "client_close")
	}
	p.wg.Wait()
	p.closeEvents()
	return nil
}

func (p *Provider) writeFrame(ctx context.Context, payload []byte) error {
	p.mu.Lock()
	conn := p.conn
	p.mu.Unlock()
	if conn == nil {
		return ErrNotConnected
	}
	wCtx, cancel := context.WithTimeout(ctx, p.opts.WriteTimeout)
	defer cancel()
	p.writeMu.Lock()
	err := conn.Write(wCtx, websocket.MessageText, payload)
	p.writeMu.Unlock()
	return err
}

func (p *Provider) readLoop(connCtx context.Context, conn *websocket.Conn, gen uint64) {
	defer p.wg.Done()
	for {
		msgType, raw, err := conn.Read(connCtx)
		if err != nil {
			p.signalHandshakeErr(errors.New("doubao: connection closed before session.created"))
			p.mu.Lock()
			wasClosed := p.closed
			sid := p.policy.SessionID()
			ep := p.policy.Epoch()
			if p.activeTurn != nil {
				ep = p.activeTurn.epoch
				p.activeTurn.markCommitted()
				p.activeTurn = nil
			}
			p.connected = false
			p.mu.Unlock()
			if !wasClosed {
				p.emit(realtime.Event{
					Kind:       realtime.EventDisconnected,
					SessionID:  sid,
					Epoch:      ep,
					ObservedAt: time.Now(),
					ReasonCode: "ws_closed",
				})
			}
			return
		}
		if msgType != websocket.MessageText {
			continue
		}
		ev, pErr := parseServerEvent(raw)
		if pErr != nil {
			continue
		}
		p.handleServerEvent(connCtx, ev, gen)
	}
}

func (p *Provider) signalHandshakeErr(err error) {
	p.mu.Lock()
	if !p.sessionCreatedOk {
		p.sessionCreatedOk = true
		p.handshakeErr = err
		close(p.sessionCreatedCh)
	}
	p.mu.Unlock()
}

func (p *Provider) handleServerEvent(connCtx context.Context, ev serverEvent, _ uint64) {
	switch ev.Type {
	case "session.created":
		p.mu.Lock()
		if !p.sessionCreatedOk {
			p.sessionCreatedOk = true
			close(p.sessionCreatedCh)
		}
		p.mu.Unlock()

	case "session.closed":
		p.mu.Lock()
		if !p.sessionClosedOk {
			p.sessionClosedOk = true
			close(p.sessionClosedCh)
		}
		p.mu.Unlock()

	case "input_audio_buffer.committed":
		p.mu.Lock()
		if p.activeTurn != nil {
			p.activeTurn.markCommitted()
		}
		p.mu.Unlock()

	case "conversation.item.input_audio_transcription.delta":
		if ev.Delta == "" {
			return
		}
		p.emitUserTranscript(ev.Delta)

	case "conversation.item.input_audio_transcription.completed":
		if ev.Transcript == "" {
			return
		}
		p.emitUserTranscript(ev.Transcript)

	case "response.created":
		p.mu.Lock()
		if p.activeTurn != nil && !p.activeTurn.revoked && p.activeTurn.epoch > p.maxRevokedEpoch {
			if _, ok := p.matchOrBindTurnLocked(p.activeTurn, ev.ResponseID, ev.QuestionID); ok {
				p.activeTurn.speaking = true
			}
		}
		p.mu.Unlock()

	case "response.output_text.delta":
		if ev.Delta == "" {
			return
		}
		sid, ep, tid, rid, ok := p.activeTurnSnapshot(ev.ResponseID, ev.QuestionID)
		if !ok {
			return
		}
		p.emit(realtime.Event{
			Kind:       realtime.EventTranscriptDelta,
			SessionID:  sid,
			Epoch:      ep,
			TurnID:     tid,
			ResponseID: rid,
			ObservedAt: time.Now(),
			Text:       ev.Delta,
		})

	case "response.output_text.done":
		if ev.Text == "" {
			return
		}
		sid, ep, tid, rid, ok := p.activeTurnSnapshot(ev.ResponseID, ev.QuestionID)
		if !ok {
			return
		}
		p.emit(realtime.Event{
			Kind:       realtime.EventTranscriptDone,
			SessionID:  sid,
			Epoch:      ep,
			TurnID:     tid,
			ResponseID: rid,
			ObservedAt: time.Now(),
			Text:       ev.Text,
		})

	case "response.output_audio.started":
		p.mu.Lock()
		if p.activeTurn != nil && !p.activeTurn.revoked && p.activeTurn.epoch > p.maxRevokedEpoch {
			p.activeTurn.speaking = true
		}
		p.mu.Unlock()

	case "response.output_audio.delta":
		if ev.Delta == "" {
			return
		}
		sid, ep, tid, rid, ok := p.activeTurnSnapshot(ev.ResponseID, ev.QuestionID)
		if !ok {
			return
		}
		pcm, err := base64.StdEncoding.DecodeString(ev.Delta)
		if err != nil || len(pcm) == 0 {
			return
		}
		p.mu.Lock()
		if p.activeTurn != nil && p.activeTurn.turnID == tid {
			p.activeTurn.audioStreamed = true
		}
		p.mu.Unlock()
		p.emit(realtime.Event{
			Kind:       realtime.EventAudioDelta,
			SessionID:  sid,
			Epoch:      ep,
			TurnID:     tid,
			ResponseID: rid,
			ObservedAt: time.Now(),
			AudioPCM16: pcm,
		})

	case "response.output_audio.done":
		sid, ep, tid, rid, ok := p.activeTurnSnapshot(ev.ResponseID, ev.QuestionID)
		if !ok {
			return
		}
		p.emit(realtime.Event{
			Kind:       realtime.EventAudioDone,
			SessionID:  sid,
			Epoch:      ep,
			TurnID:     tid,
			ResponseID: rid,
			ObservedAt: time.Now(),
		})

	case "response.function_call_arguments.done":
		p.handleFunctionCalls(connCtx, ev)

	case "response.canceled":
		// Official spec: transition back to LISTENING and flush downstream audio playback immediately.
		respID := firstNonEmptyID(ev.ResponseID)
		qID := firstNonEmptyID(ev.QuestionID)
		p.mu.Lock()
		t := p.activeTurn
		var sid, tid, rid string
		var ep uint64
		var emitCancel bool
		if p.isRetiredRespLocked(respID) || p.isRetiredQuestionLocked(qID) {
			p.mu.Unlock()
			return
		}
		if t != nil {
			matchedRID, ok := p.matchOrBindTurnLocked(t, respID, qID)
			if !ok {
				// Late cancel for an older response MUST NOT terminate the newer turn (Codex P1).
				p.retireRespIDLocked(respID)
				p.retireQuestionIDLocked(qID)
				p.mu.Unlock()
				return
			}
			rid = matchedRID
			p.retireTurnIDsLocked(t, respID, qID)
			t.speaking = false
			if !t.revoked && t.epoch > p.maxRevokedEpoch {
				sid, ep, tid = t.sessionID, t.epoch, t.turnID
				emitCancel = true
			}
			t.completed = true
			p.activeTurn = nil
		} else {
			p.retireRespIDLocked(respID)
			p.retireQuestionIDLocked(qID)
		}
		p.mu.Unlock()
		if emitCancel {
			p.emit(realtime.Event{
				Kind:       realtime.EventError,
				SessionID:  sid,
				Epoch:      ep,
				TurnID:     tid,
				ResponseID: rid,
				ObservedAt: time.Now(),
				ReasonCode: "response_canceled",
				Err:        errors.New("doubao: response canceled"),
			})
		}

	case "response.done":
		var usage *serverUsageObj
		var rawRespID string
		if ev.Response != nil {
			usage = ev.Response.Usage
			rawRespID = ev.Response.ID
		}
		respID := firstNonEmptyID(rawRespID, ev.ResponseID)
		qID := firstNonEmptyID(ev.QuestionID)
		p.mu.Lock()
		t := p.activeTurn
		budget := p.budget
		if p.isRetiredRespLocked(respID) || p.isRetiredQuestionLocked(qID) {
			p.mu.Unlock()
			return
		}
		if t == nil {
			p.retireRespIDLocked(respID)
			p.retireQuestionIDLocked(qID)
			p.mu.Unlock()
			return
		}
		matchedRID, ok := p.matchOrBindTurnLocked(t, respID, qID)
		if !ok {
			// Late response.done from a superseded response MUST NOT clear the active turn (Codex P1).
			p.retireRespIDLocked(respID)
			p.retireQuestionIDLocked(qID)
			p.mu.Unlock()
			return
		}
		sid, ep, tid := t.sessionID, t.epoch, t.turnID
		rid := firstNonEmptyID(matchedRID, ev.EventID)
		p.retireTurnIDsLocked(t, respID, qID)
		valid := !t.revoked && ep > p.maxRevokedEpoch
		t.speaking = false
		t.completed = true
		p.activeTurn = nil
		alreadySettled := false
		if rid != "" {
			if _, ok := p.settledRespIDs[rid]; ok {
				alreadySettled = true
			} else {
				p.settledRespIDs[rid] = struct{}{}
			}
		}
		p.mu.Unlock()

		if usage != nil && (usage.InputTokens > 0 || usage.OutputTokens > 0) && !alreadySettled {
			estCost := estimateUsageCostUSD(usage)
			if budget != nil && rid != "" {
				_, _ = budget.RecordResponseUsage(rid, usage.InputTokens, usage.OutputTokens, estCost)
			}
			p.emit(realtime.Event{
				Kind:       realtime.EventUsage,
				SessionID:  sid,
				Epoch:      ep,
				TurnID:     tid,
				ResponseID: rid,
				ObservedAt: time.Now(),
				Usage: &realtime.UsageDelta{
					ResponseID:       rid,
					InputTokens:      usage.InputTokens,
					OutputTokens:     usage.OutputTokens,
					ConfirmedCostUSD: estCost,
					CostEstimated:    true,
				},
			})
		}
		if valid {
			p.emit(realtime.Event{
				Kind:       realtime.EventTurnComplete,
				SessionID:  sid,
				Epoch:      ep,
				TurnID:     tid,
				ResponseID: rid,
				ObservedAt: time.Now(),
			})
		}

	case "error", "conversation.item.input_audio_transcription.failed":
		reasonCode, safeMsg := mapSafeServerError(ev.Error)
		if !p.isSessionReady() {
			p.signalHandshakeErr(errors.New(safeMsg))
			return
		}
		p.mu.Lock()
		sid := p.policy.SessionID()
		ep := p.policy.Epoch()
		var tid, rid string
		if p.activeTurn != nil {
			ep = p.activeTurn.epoch
			tid = p.activeTurn.turnID
			rid = p.activeTurn.activeRespID
			if ev.Type == "error" {
				p.activeTurn.markCommitted()
				p.activeTurn = nil
			}
		}
		p.mu.Unlock()
		if ev.Type == "conversation.item.input_audio_transcription.failed" {
			p.emit(realtime.Event{
				Kind:       realtime.EventWarning,
				SessionID:  sid,
				Epoch:      ep,
				TurnID:     tid,
				ObservedAt: time.Now(),
				ReasonCode: reasonCode,
				Text:       safeMsg,
			})
			return
		}
		p.emit(realtime.Event{
			Kind:       realtime.EventError,
			SessionID:  sid,
			Epoch:      ep,
			TurnID:     tid,
			ResponseID: rid,
			ObservedAt: time.Now(),
			ReasonCode: reasonCode,
			Err:        errors.New(safeMsg),
		})
	}
}

func (p *Provider) isSessionReady() bool {
	p.mu.Lock()
	ok := p.sessionCreatedOk
	p.mu.Unlock()
	return ok
}

func (p *Provider) emitUserTranscript(text string) {
	p.mu.Lock()
	t := p.activeTurn
	if t == nil || t.revoked || t.epoch <= p.maxRevokedEpoch {
		p.mu.Unlock()
		return
	}
	sid, ep, tid, rid := t.sessionID, t.epoch, t.turnID, t.activeRespID
	p.mu.Unlock()
	p.emit(realtime.Event{
		Kind:       realtime.EventUserTranscript,
		SessionID:  sid,
		Epoch:      ep,
		TurnID:     tid,
		ResponseID: rid,
		ObservedAt: time.Now(),
		Text:       text,
	})
}

func (p *Provider) isRetiredRespLocked(id string) bool {
	if id == "" {
		return false
	}
	_, ok := p.retiredRespIDs[id]
	return ok
}

func (p *Provider) retireRespIDLocked(id string) {
	id = firstNonEmptyID(id)
	if id == "" {
		return
	}
	if len(p.retiredRespIDs) >= 1024 {
		clear(p.retiredRespIDs)
	}
	p.retiredRespIDs[id] = struct{}{}
}

func (p *Provider) isRetiredQuestionLocked(id string) bool {
	if id == "" {
		return false
	}
	_, ok := p.retiredQuestionIDs[id]
	return ok
}

func (p *Provider) retireQuestionIDLocked(id string) {
	id = firstNonEmptyID(id)
	if id == "" {
		return
	}
	if len(p.retiredQuestionIDs) >= 1024 {
		clear(p.retiredQuestionIDs)
	}
	p.retiredQuestionIDs[id] = struct{}{}
}

func (p *Provider) retireTurnIDsLocked(t *doubaoTurn, respID, qID string) {
	p.retireRespIDLocked(respID)
	p.retireQuestionIDLocked(qID)
	if t != nil {
		p.retireRespIDLocked(t.activeRespID)
		p.retireQuestionIDLocked(t.activeQuestionID)
	}
}

func (p *Provider) matchOrBindTurnLocked(t *doubaoTurn, rawRespID, rawQID string) (string, bool) {
	respID := firstNonEmptyID(rawRespID)
	qID := firstNonEmptyID(rawQID)
	if p.isRetiredRespLocked(respID) || p.isRetiredQuestionLocked(qID) {
		return "", false
	}
	if respID != "" && t.activeRespID != "" && t.activeRespID != respID {
		return "", false
	}
	if qID != "" && t.activeQuestionID != "" && t.activeQuestionID != qID {
		return "", false
	}
	if respID != "" && t.activeRespID == "" {
		t.activeRespID = respID
	}
	if qID != "" && t.activeQuestionID == "" {
		t.activeQuestionID = qID
	}
	return firstNonEmptyID(respID, t.activeRespID, qID, t.activeQuestionID), true
}

func (p *Provider) activeTurnSnapshot(respID, qID string) (sid string, ep uint64, tid, rid string, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := p.activeTurn
	if t == nil || t.revoked || t.epoch <= p.maxRevokedEpoch {
		return "", 0, "", "", false
	}
	rid, ok = p.matchOrBindTurnLocked(t, respID, qID)
	if !ok {
		return "", 0, "", "", false
	}
	return t.sessionID, t.epoch, t.turnID, rid, true
}

func (p *Provider) handleFunctionCalls(connCtx context.Context, ev serverEvent) {
	if len(ev.Items) == 0 {
		return
	}
	p.mu.Lock()
	t := p.activeTurn
	if t == nil || t.revoked || t.epoch <= p.maxRevokedEpoch {
		p.mu.Unlock()
		return
	}
	rid, ok := p.matchOrBindTurnLocked(t, ev.ResponseID, ev.QuestionID)
	if !ok {
		p.mu.Unlock()
		return
	}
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

	var toolResponses []convItem
	for _, item := range ev.Items {
		callID, ok := validBoundedServerID(item.CallID)
		if !ok {
			continue
		}
		p.mu.Lock()
		if p.activeTurn != t || t.revoked || t.epoch <= p.maxRevokedEpoch {
			p.mu.Unlock()
			return
		}
		if _, dup := t.seenCalls[callID]; dup {
			p.mu.Unlock()
			continue
		}
		if t.callsInTurn >= MaxToolCallsPerTurn {
			p.mu.Unlock()
			break
		}
		t.seenCalls[callID] = struct{}{}
		t.callsInTurn++
		p.mu.Unlock()

		env, cmds, err := parseAnnotateScreenToolCall(item.Name, item.Arguments, tctx)
		if err != nil {
			errCode := "invalid_arguments"
			if errors.Is(err, ErrDisallowedTool) {
				errCode = "disallowed_tool"
			}
			toolResponses = append(toolResponses, convItem{
				CallID: callID,
				Role:   "tool",
				Content: []convItemContent{
					{Type: "input_text", Text: fmt.Sprintf(`{"ok":false,"error":%q}`, errCode)},
				},
			})
			continue
		}
		p.emit(realtime.Event{
			Kind:          realtime.EventAnnotationBatch,
			SessionID:     tctx.SessionID,
			Epoch:         tctx.Epoch,
			TurnID:        tctx.TurnID,
			ResponseID:    rid,
			ToolCallID:    callID,
			ObservedAt:    time.Now(),
			AnnotationEnv: env,
			Annotations:   cmds,
		})
		toolResponses = append(toolResponses, convItem{
			CallID: callID,
			Role:   "tool",
			Content: []convItemContent{
				{Type: "input_text", Text: fmt.Sprintf(`{"ok":true,"applied":%d}`, len(cmds))},
			},
		})
	}
	if len(toolResponses) > 0 {
		if payload, err := buildToolOutputsPayload(p.nextEventID("tool"), toolResponses); err == nil {
			_ = p.writeFrame(connCtx, payload)
		}
	}
}

func firstNonEmptyID(candidates ...string) string {
	for _, c := range candidates {
		if id, ok := validBoundedServerID(c); ok {
			return id
		}
	}
	return ""
}

func (p *Provider) emit(ev realtime.Event) {
	p.emitMu.Lock()
	defer p.emitMu.Unlock()
	if p.eventsClosed {
		return
	}
	select {
	case p.events <- ev:
	default:
	}
}

func (p *Provider) closeEvents() {
	p.emitMu.Lock()
	if !p.eventsClosed {
		p.eventsClosed = true
		close(p.events)
	}
	p.emitMu.Unlock()
}
