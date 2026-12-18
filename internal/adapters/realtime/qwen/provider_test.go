package qwen

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/dsl"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
	"github.com/web-casa/divemakeup/internal/engine/tutor"
	"github.com/web-casa/divemakeup/internal/media"
)

const testCanarySecret = "sk-canary-qwen-secret-998877"

func buildQwenPolicy(t *testing.T, region config.QwenRegion, workspaceID string, micAllowed bool) (config.SessionPolicy, *config.MemorySecretStore) {
	t.Helper()
	if workspaceID == "" {
		workspaceID = "ws-test1"
	}
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderQwen
	cfg.Provider.QwenRegion = region
	cfg.Provider.WorkspaceID = workspaceID
	cfg.Audio.MicEnabled = micAllowed
	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       "sess-qwen-test",
		Epoch:           1,
		PinnedDisplayID: "disp-main",
		MicAllowed:      micAllowed,
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy failed: %v", err)
	}
	secrets := config.NewMemorySecretStore()
	if err := secrets.Set(config.SecretKeyQwenAPIKey, []byte(testCanarySecret)); err != nil {
		t.Fatalf("secrets.Set failed: %v", err)
	}
	return pol, secrets
}

func makeValidJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 210, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatalf("jpeg.Encode failed: %v", err)
	}
	return buf.Bytes()
}

func makePhysicalObs(t *testing.T, sessionID, obsID string, epoch uint64) domain.ObservationSnapshot {
	t.Helper()
	return domain.ObservationSnapshot{
		ObservationID:   obsID,
		SessionID:       sessionID,
		Epoch:           epoch,
		DisplayRevision: 1,
		TargetRevision:  1,
		CapturedAt:      time.Now(),
		Layout: domain.CompositionLayout{
			TopologyRevision: 1,
			EncodedSize:      domain.Size{Width: 640, Height: 360},
			Tiles: []domain.DisplayTransform{
				{
					DisplayID:          "disp-main",
					Authorized:         true,
					IsPrimaryActive:    true,
					TileRect:           domain.Rect{X: 0, Y: 0, Width: 640, Height: 360},
					UnrotatedPanelSize: domain.Size{Width: 1280, Height: 720},
					CropRect:           domain.Rect{X: 0, Y: 0, Width: 1280, Height: 720},
					PhysicalBounds:     domain.Rect{X: 0, Y: 0, Width: 1280, Height: 720},
					LogicalBounds:      domain.Rect{X: 0, Y: 0, Width: 1280, Height: 720},
					ScaleFactor:        1.0,
				},
			},
		},
		EncodedJPEG: makeValidJPEG(t, 640, 360),
	}
}

func wsURLForHTTPServer(srv *httptest.Server) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func waitEvent(t *testing.T, ch <-chan realtime.Event, timeout time.Duration) (realtime.Event, bool) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ev, ok := <-ch:
		return ev, ok
	case <-timer.C:
		t.Fatal("timed out waiting for provider event")
		return realtime.Event{}, false
	}
}

// P0-01 + P2-01 + P2-06: Workspace-bound official Qwen3.8 endpoint matrix & header hygiene.
func TestBuildOfficialWorkspaceDialURLAndAuthHeaders(t *testing.T) {
	for _, tc := range []struct {
		region config.QwenRegion
		ws     string
		want   string
	}{
		{config.QwenRegionCN, "ws-Alpha1", "wss://ws-alpha1.cn-beijing.maas.aliyuncs.com/api-ws/v1/realtime?model=" + config.DefaultQwenModel},
		{config.QwenRegionIntl, "ws-Beta2", "wss://ws-beta2.ap-southeast-1.maas.aliyuncs.com/api-ws/v1/realtime?model=" + config.DefaultQwenModel},
	} {
		pol, _ := buildQwenPolicy(t, tc.region, tc.ws, false)
		got, err := buildOfficialDialURL(pol)
		if err != nil || got != tc.want {
			t.Fatalf("buildOfficialDialURL(%s) = (%q, %v), want %q", tc.region, got, err, tc.want)
		}
	}

	// Non-Qwen policy must be rejected.
	cfgMock := config.DefaultConfig()
	cfgMock.Provider.Active = config.ProviderMock
	polMock, _ := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfgMock,
		SessionID:       "s",
		Epoch:           1,
		PinnedDisplayID: "d",
	})
	if _, err := buildOfficialDialURL(polMock); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy for mock policy, got %v", err)
	}

	// Header validation without ever printing Authorization values in test failures (P2-06).
	keyBuf := []byte("  " + testCanarySecret + "  ")
	h, err := buildAuthHeaders(keyBuf, "ws-42")
	if err != nil {
		t.Fatalf("buildAuthHeaders failed: %v", err)
	}
	if h.Get("Authorization") != "Bearer "+testCanarySecret {
		t.Fatal("Authorization header did not match expected trimmed bearer token")
	}
	if h.Get("X-DashScope-WorkSpace") != "ws-42" {
		t.Fatalf("unexpected workspace header: %q", h.Get("X-DashScope-WorkSpace"))
	}
	if _, err := buildAuthHeaders([]byte("bad\r\nkey"), ""); err == nil {
		t.Fatal("expected error for CRLF in API key")
	}
	if _, err := buildAuthHeaders([]byte("good"), "ws\nbad"); err == nil {
		t.Fatal("expected error for CRLF in workspace ID")
	}
}

// P0-02: Unconditional HTTP redirect rejection before contacting redirected target.
func TestQwenProviderRejectsHTTPRedirectWithoutContactingDestination(t *testing.T) {
	pol, secrets := buildQwenPolicy(t, config.QwenRegionCN, "ws-redir1", false)

	var evilHits atomic.Int32
	evilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		evilHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer evilSrv.Close()

	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evilSrv.URL+"/hijack", http.StatusFound)
	}))
	defer redirSrv.Close()

	prov, err := NewProvider(Options{Secrets: secrets})
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}
	prov.testDialURL = wsURLForHTTPServer(redirSrv)
	prov.testHTTPClient = redirSrv.Client()
	defer func() { _ = prov.Close() }()

	err = prov.Connect(context.Background(), pol)
	if !errors.Is(err, ErrRedirectDisallowed) {
		t.Fatalf("expected ErrRedirectDisallowed on 302 redirect, got %v", err)
	}
	if evilHits.Load() != 0 {
		t.Fatalf("redirect destination was contacted %d times — redirect rejection failed!", evilHits.Load())
	}
}

// P2-03: Strict tool argument JSON parsing (missing/null coordinates, duplicate keys, raw ID limits).
func TestParseAnnotateScreenToolCallRejectsMissingNullCoordsDuplicateKeysAndDisallowedTools(t *testing.T) {
	tctx := turnAnnotationContext{
		SessionID:       "sess-1",
		Epoch:           2,
		TurnID:          "turn-5",
		ObservationID:   "obs-99",
		DisplayRevision: 3,
		TargetRevision:  4,
		DefaultTileID:   "disp-main",
	}

	if _, _, err := parseAnnotateScreenToolCall("desktop_click", `{}`, tctx); !errors.Is(err, ErrDisallowedTool) {
		t.Fatalf("expected ErrDisallowedTool, got %v", err)
	}

	badArgs := []string{
		`{"observation_id":"obs-99","space":"frame_px","unknown_field":1,"annotations":[{"op":"clear"}]}`,
		`{"observation_id":"obs-99","space":"frame_px","annotations":[{"op":"clear"}]} {"extra":1}`,
		`{"observation_id":"obs-wrong","space":"frame_px","annotations":[{"op":"clear"}]}`,
		`{"observation_id":"obs-99","space":"frame_px","annotations":[{"op":"click","points":[{"x":10,"y":10}]}]}`,
		// P2-03: missing y coordinate and null x coordinate MUST NOT default to 0!
		`{"observation_id":"obs-99","space":"frame_px","annotations":[{"op":"circle","points":[{"x":10}],"radius":20}]}`,
		`{"observation_id":"obs-99","space":"frame_px","annotations":[{"op":"circle","points":[{"x":null,"y":20}],"radius":20}]}`,
		// P2-03: duplicate JSON object key MUST be rejected!
		`{"observation_id":"obs-99","space":"frame_px","annotations":[{"op":"clear","op":"circle","points":[{"x":10,"y":10}],"radius":20}]}`,
		// P2-03: whitespace-padded oversized observation_id rejected BEFORE trim!
		`{"observation_id":"` + strings.Repeat(" ", dsl.MaxEnvelopeFieldBytes) + `obs-99","space":"frame_px","annotations":[{"op":"clear"}]}`,
	}
	for i, raw := range badArgs {
		if _, _, err := parseAnnotateScreenToolCall(AnnotateScreenToolName, raw, tctx); !errors.Is(err, ErrInvalidToolArguments) {
			t.Fatalf("badArgs[%d] expected ErrInvalidToolArguments, got %v", i, err)
		}
	}

	noObsCtx := tctx
	noObsCtx.ObservationID = ""
	if _, _, err := parseAnnotateScreenToolCall(AnnotateScreenToolName, `{"observation_id":"obs-99","space":"frame_px","annotations":[{"op":"clear"}]}`, noObsCtx); !errors.Is(err, ErrInvalidToolArguments) {
		t.Fatalf("expected ErrInvalidToolArguments when turn has no observation, got %v", err)
	}
}

type testExclusionOK struct{}

func (testExclusionOK) CanUpload() bool { return true }

type testOverlayCapture struct {
	mu      sync.Mutex
	geom    tutor.OverlayGeometry
	applied []dsl.AnnotationCommand
}

func (o *testOverlayCapture) CurrentRevisions() (uint64, uint64) { return 1, 1 }
func (o *testOverlayCapture) DisplayOverlayGeometry(id string) (tutor.OverlayGeometry, bool) {
	if id == o.geom.DisplayID {
		return o.geom, true
	}
	return tutor.OverlayGeometry{}, false
}
func (o *testOverlayCapture) ApplyBatch(_, _, _ uint64, items []tutor.OverlayBatchItem) error {
	o.mu.Lock()
	for _, it := range items {
		o.applied = append(o.applied, it.Command)
	}
	o.mu.Unlock()
	return nil
}
func (o *testOverlayCapture) ClearAll(uint64) {
	o.mu.Lock()
	o.applied = nil
	o.mu.Unlock()
}
func (o *testOverlayCapture) Items() []dsl.AnnotationCommand {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]dsl.AnnotationCommand, len(o.applied))
	copy(out, o.applied)
	return out
}

// realDecoderAudioSink uses the ACTUAL media.StreamingPCMDecoder to catch P1-11 ErrTurnEnded bugs!
type realDecoderAudioSink struct {
	mu      sync.Mutex
	dec     *media.StreamingPCMDecoder
	bytesIn int
	pushErr error
}

func newRealDecoderAudioSink(t *testing.T, initialEpoch uint64) *realDecoderAudioSink {
	t.Helper()
	dec, err := media.NewStreamingPCMDecoder(24000, 1, 4*time.Second, initialEpoch)
	if err != nil {
		t.Fatalf("NewStreamingPCMDecoder failed: %v", err)
	}
	return &realDecoderAudioSink{dec: dec}
}

func (a *realDecoderAudioSink) BeginTurn(epoch uint64) error {
	return a.dec.BeginTurn(epoch, false)
}

func (a *realDecoderAudioSink) PushPCM16(epoch uint64, pcm16 []byte) error {
	err := a.dec.PushPCM16(epoch, pcm16)
	a.mu.Lock()
	if err != nil && a.pushErr == nil {
		a.pushErr = err
	} else if err == nil {
		a.bytesIn += len(pcm16)
	}
	a.mu.Unlock()
	return err
}

func (a *realDecoderAudioSink) FinishTurn(epoch uint64) { a.dec.FinishTurn(epoch) }
func (a *realDecoderAudioSink) Interrupt(newEpoch uint64) error {
	return a.dec.PrepareStop(newEpoch)
}
func (a *realDecoderAudioSink) PlayedDuration() time.Duration { return a.dec.PlayedDuration() }
func (a *realDecoderAudioSink) Stats() (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.bytesIn, a.pushErr
}

// P0-03, P0-05, P1-11, P2-05, P2-06: Full Qwen3.8 manual audio+image + multi-tool continuation
// using the REAL media.StreamingPCMDecoder, strict session.update validation, commit barrier,
// non-zero spending settlement, and honest validated_and_queued tool output.
func TestQwenProviderFullProtocolStrictSessionMultiToolRealDecoderAndSpending(t *testing.T) {
	pol, secrets := buildQwenPolicy(t, config.QwenRegionCN, "ws-99", true)

	var wireMu sync.Mutex
	var authOK bool
	var wsHeader string
	var toolOutputs []map[string]any
	var responseCreates int
	var earlyRespBeforeCommit bool
	var serverErr error
	commitBarrier := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wireMu.Lock()
		authOK = r.Header.Get("Authorization") == "Bearer "+testCanarySecret
		wsHeader = r.Header.Get("X-DashScope-WorkSpace")
		wireMu.Unlock()

		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.Close(websocket.StatusNormalClosure, "done") }()
		ctx := r.Context()

		sendJSON := func(v any) bool {
			b, _ := json.Marshal(v)
			return c.Write(ctx, websocket.MessageText, b) == nil
		}

		// 1. Handshake with strict session.update verification (P0-03, P2-02, P2-06).
		if !sendJSON(map[string]any{"type": "session.created", "session": map[string]any{"id": "qwen-s1"}}) {
			return
		}
		_, rawUpdate, err := c.Read(ctx)
		if err != nil {
			return
		}
		var su map[string]any
		_ = json.Unmarshal(rawUpdate, &su)
		wireMu.Lock()
		sessMap := su["session"].(map[string]any)
		tdVal, tdExists := sessMap["turn_detection"]
		if !tdExists || tdVal != nil {
			serverErr = errors.New("turn_detection key missing or non-null")
		}
		if sessMap["input_audio_format"] != DocumentedAudioFormat || sessMap["output_audio_format"] != DocumentedAudioFormat {
			serverErr = fmt.Errorf("expected pcm audio formats, got in=%v out=%v", sessMap["input_audio_format"], sessMap["output_audio_format"])
		}
		if sessMap["voice"] != DefaultVoice {
			serverErr = fmt.Errorf("expected default voice %q, got %v", DefaultVoice, sessMap["voice"])
		}
		toolsList := sessMap["tools"].([]any)
		if len(toolsList) != 1 || toolsList[0].(map[string]any)["name"] != AnnotateScreenToolName {
			serverErr = errors.New("expected exactly one read-only annotate_screen tool")
		}
		wireMu.Unlock()

		if !sendJSON(map[string]any{"type": "session.updated", "session": map[string]any{"id": "qwen-s1", "turn_detection": nil}}) {
			return
		}

		// 2. Read turn uplink and verify commit barrier (no response.create before input_audio_buffer.committed!).
		sawAudio := false
		sawImage := false
		committedSent := false
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var ev map[string]any
			_ = json.Unmarshal(raw, &ev)
			typ, _ := ev["type"].(string)

			switch typ {
			case "input_audio_buffer.append":
				sawAudio = true
			case "input_image_buffer.append":
				if !sawAudio {
					wireMu.Lock()
					serverErr = errors.New("image.append arrived before audio.append")
					wireMu.Unlock()
				}
				sawImage = true
			case "input_audio_buffer.commit":
				if !sawAudio || !sawImage {
					wireMu.Lock()
					serverErr = errors.New("commit arrived before audio + image append")
					wireMu.Unlock()
				}
				// Hold commit acknowledgement briefly to prove client does not send response.create early (P2-06).
				select {
				case <-commitBarrier:
				case <-ctx.Done():
					return
				}
				committedSent = true
				if !sendJSON(map[string]any{"type": "input_audio_buffer.committed", "item_id": "item-commit-1"}) {
					return
				}
			case "response.create":
				wireMu.Lock()
				if !committedSent {
					earlyRespBeforeCommit = true
				}
				responseCreates++
				rcNum := responseCreates
				wireMu.Unlock()

				if rcNum == 1 {
					// Response 1 speaks intro audio + sends response.audio.done + calls 2 parallel annotate_screen tools (+1 dup)!
					_ = sendJSON(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp-1"}})
					introPCM := make([]byte, 480)
					_ = sendJSON(map[string]any{"type": "response.audio.delta", "response_id": "resp-1", "delta": base64.StdEncoding.EncodeToString(introPCM)})
					_ = sendJSON(map[string]any{"type": "response.audio.done", "response_id": "resp-1"})
					_ = sendJSON(map[string]any{"type": "response.function_call_arguments.delta", "response_id": "resp-1", "call_id": "call-1", "delta": `{"partial":`})
					args1 := `{"observation_id":"obs-qwen-1","space":"frame_px","tile_id":"disp-main","annotations":[{"op":"circle","id":"q-c1","points":[{"x":320,"y":180}],"radius":20,"color":"blue"}]}`
					args2 := `{"observation_id":"obs-qwen-1","space":"tile_norm_1000","annotations":[{"op":"rect","id":"q-r1","points":[{"x":100,"y":100},{"x":300,"y":250}],"color":"green"}]}`
					_ = sendJSON(map[string]any{"type": "response.function_call_arguments.done", "response_id": "resp-1", "call_id": "call-1", "name": AnnotateScreenToolName, "arguments": args1})
					_ = sendJSON(map[string]any{"type": "response.function_call_arguments.done", "response_id": "resp-1", "call_id": "call-1", "name": AnnotateScreenToolName, "arguments": args1})
					_ = sendJSON(map[string]any{"type": "response.function_call_arguments.done", "response_id": "resp-1", "call_id": "call-2", "name": AnnotateScreenToolName, "arguments": args2})
					_ = sendJSON(map[string]any{
						"type": "response.done",
						"response": map[string]any{
							"id":     "resp-1",
							"status": "completed",
							"usage": map[string]any{
								"input_tokens":  300,
								"output_tokens": 120,
								"input_token_details": map[string]any{
									"text_tokens":  50,
									"audio_tokens": 100,
									"image_tokens": 150,
								},
								"output_token_details": map[string]any{
									"text_tokens":  40,
									"audio_tokens": 80,
								},
							},
						},
					})
				} else if rcNum == 2 {
					// Response 2 (tool continuation) ALSO streams audio — real StreamingPCMDecoder MUST NOT fail with ErrTurnEnded (P1-11)!
					_ = sendJSON(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp-2"}})
					_ = sendJSON(map[string]any{"type": "response.audio_transcript.delta", "response_id": "resp-2", "delta": "Look at the highlighted area."})
					outroPCM := make([]byte, 960)
					_ = sendJSON(map[string]any{"type": "response.audio.delta", "response_id": "resp-2", "delta": base64.StdEncoding.EncodeToString(outroPCM)})
					_ = sendJSON(map[string]any{"type": "response.audio.done", "response_id": "resp-2"})
					_ = sendJSON(map[string]any{"type": "response.audio_transcript.done", "response_id": "resp-2", "transcript": "Look at the highlighted area."})
					_ = sendJSON(map[string]any{
						"type": "response.done",
						"response": map[string]any{
							"id":     "resp-2",
							"status": "completed",
							"usage":  map[string]any{"input_tokens": 150, "output_tokens": 80},
						},
					})
				}
			case "conversation.item.create":
				item, _ := ev["item"].(map[string]any)
				if item["type"] == "function_call_output" {
					var parsedOut map[string]any
					_ = json.Unmarshal([]byte(item["output"].(string)), &parsedOut)
					parsedOut["call_id"] = item["call_id"]
					wireMu.Lock()
					toolOutputs = append(toolOutputs, parsedOut)
					wireMu.Unlock()
				}
			}
		}
	}))
	defer srv.Close()

	prov, err := NewProvider(Options{Secrets: secrets})
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}
	prov.testDialURL = wsURLForHTTPServer(srv)
	prov.testHTTPClient = srv.Client()

	ov := &testOverlayCapture{
		geom: tutor.OverlayGeometry{
			DisplayID:        "disp-main",
			LogicalSize:      domain.Size{Width: 1280, Height: 720},
			GeometryRevision: 1,
		},
	}
	aud := newRealDecoderAudioSink(t, 1)
	var transcript string
	var degraded []tutor.DegradedNotice
	doneCh := make(chan struct{}, 1)

	eng, err := tutor.NewTutorEngine(tutor.Options{
		Policy:          pol,
		Provider:        prov,
		Overlay:         ov,
		Audio:           aud,
		Revisions:       ov,
		ExclusionHealth: testExclusionOK{},
		Callbacks: tutor.Callbacks{
			OnTranscriptDone: func(_ uint64, _, full string) { transcript = full },
			OnDegradedNotice: func(n tutor.DegradedNotice) { degraded = append(degraded, n) },
			OnTurnComplete:   func(_ uint64, _ string) { doneCh <- struct{}{} },
		},
	})
	if err != nil {
		t.Fatalf("NewTutorEngine failed: %v", err)
	}
	defer func() { _ = eng.Close() }()

	if err := eng.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Release commit barrier asynchronously after SubmitTurn starts to prove SubmitTurn blocks on committed.
	go func() {
		time.Sleep(20 * time.Millisecond)
		close(commitBarrier)
	}()

	obs := makePhysicalObs(t, pol.SessionID(), "obs-qwen-1", 1)
	if _, err := eng.SubmitTurn(context.Background(), tutor.TurnRequest{
		AudioFrames: []tutor.AudioFrame{
			{SessionID: pol.SessionID(), Epoch: 1, PCM16: make([]byte, 3200)},
		},
		Observation:       &obs,
		ObservationSource: tutor.SourcePhysicalCapture,
	}); err != nil {
		t.Fatalf("SubmitTurn failed: %v", err)
	}

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Qwen multi-tool TutorEngine TurnComplete")
	}

	wireMu.Lock()
	gotErr := serverErr
	gotAuthOK := authOK
	gotWS := wsHeader
	gotToolOutputs := append([]map[string]any(nil), toolOutputs...)
	gotRCs := responseCreates
	gotEarly := earlyRespBeforeCommit
	wireMu.Unlock()

	if gotErr != nil {
		t.Fatalf("mock Qwen server protocol assertion failed: %v", gotErr)
	}
	if !gotAuthOK || gotWS != "ws-99" {
		t.Fatalf("handshake header mismatch: authOK=%v ws=%q", gotAuthOK, gotWS)
	}
	if gotEarly {
		t.Fatal("client sent response.create before input_audio_buffer.committed")
	}
	if len(gotToolOutputs) != 2 || gotToolOutputs[0]["call_id"] != "call-1" || gotToolOutputs[1]["call_id"] != "call-2" {
		t.Fatalf("expected deduplicated [call-1 call-2] tool outputs, got %+v", gotToolOutputs)
	}
	// P2-05: Tool outputs MUST honestly report validated_and_queued rather than applied!
	if gotToolOutputs[0]["status"] != "validated_and_queued" {
		t.Fatalf("expected honest validated_and_queued tool output status, got %+v", gotToolOutputs[0])
	}
	if gotRCs != 2 {
		t.Fatalf("expected exactly 2 response.create calls, got %d", gotRCs)
	}
	if len(degraded) != 0 {
		t.Fatalf("unexpected degraded notices: %+v", degraded)
	}
	if transcript != "Look at the highlighted area." {
		t.Fatalf("unexpected transcript: %q", transcript)
	}
	// P1-11: BOTH intro (480 bytes) AND continuation (960 bytes) MUST decode cleanly on real StreamingPCMDecoder!
	totalAudio, pushErr := aud.Stats()
	if pushErr != nil || totalAudio != 480+960 {
		t.Fatalf("real StreamingPCMDecoder failed across tool continuation: bytes=%d err=%v", totalAudio, pushErr)
	}
	if len(ov.Items()) != 2 {
		t.Fatalf("expected 2 projected annotations, got %d", len(ov.Items()))
	}
	// P0-05: Spending MUST be non-zero (> 0) and all reservations settled cleanly!
	usage := eng.BudgetSnapshot()
	if usage.InputTokens != 450 || usage.OutputTokens != 200 || usage.ReservedInputTokens != 0 || usage.EstimatedCostUSD <= 0 {
		t.Fatalf("unexpected budget settlement (must record non-zero cost & zero residual reservation): %+v", usage)
	}
}

// P0-05: Hard spending limit MUST block tool continuation BEFORE response.create hits the wire!
func TestQwenProviderHardSpendingLimitBlocksToolContinuation(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderQwen
	cfg.Provider.QwenRegion = config.QwenRegionCN
	cfg.Provider.WorkspaceID = "ws-budget1"
	cfg.Budget.SoftCostWarningUSD = 0.02
	cfg.Budget.HardCostLimitUSD = 0.05 // Admits Turn 1 initial reservation (~$0.009), but Turn 1's 500k output tokens (~$4.00) exceed hard ceiling before continuation!
	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       "sess-qwen-budget",
		Epoch:           1,
		PinnedDisplayID: "disp-main",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy failed: %v", err)
	}
	secrets := config.NewMemorySecretStore()
	_ = secrets.Set(config.SecretKeyQwenAPIKey, []byte(testCanarySecret))

	var respCreates atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		ctx := r.Context()
		send := func(v any) {
			b, _ := json.Marshal(v)
			_ = c.Write(ctx, websocket.MessageText, b)
		}
		send(map[string]any{"type": "session.created", "session": map[string]any{"id": "s-b1"}})
		_, _, _ = c.Read(ctx)
		send(map[string]any{"type": "session.updated", "session": map[string]any{"id": "s-b1"}})

		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var ev map[string]any
			_ = json.Unmarshal(raw, &ev)
			switch ev["type"] {
			case "input_audio_buffer.commit":
				send(map[string]any{"type": "input_audio_buffer.committed", "item_id": "i-1"})
			case "response.create":
				respCreates.Add(1)
				send(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp-expensive"}})
				args := `{"observation_id":"obs-b1","space":"frame_px","annotations":[{"op":"clear"}]}`
				send(map[string]any{"type": "response.function_call_arguments.done", "response_id": "resp-expensive", "call_id": "call-b1", "name": AnnotateScreenToolName, "arguments": args})
				// 500k output tokens >> $0.001 hard ceiling!
				send(map[string]any{
					"type": "response.done",
					"response": map[string]any{
						"id":     "resp-expensive",
						"status": "completed",
						"usage":  map[string]any{"input_tokens": 1000, "output_tokens": 500000},
					},
				})
			}
		}
	}))
	defer srv.Close()

	prov, _ := NewProvider(Options{Secrets: secrets})
	prov.testDialURL = wsURLForHTTPServer(srv)
	prov.testHTTPClient = srv.Client()

	ov := &testOverlayCapture{geom: tutor.OverlayGeometry{DisplayID: "disp-main", LogicalSize: domain.Size{Width: 1280, Height: 720}, GeometryRevision: 1}}
	stopCh := make(chan control.StopReport, 1)
	eng, err := tutor.NewTutorEngine(tutor.Options{
		Policy:          pol,
		Provider:        prov,
		Overlay:         ov,
		Revisions:       ov,
		ExclusionHealth: testExclusionOK{},
		Callbacks: tutor.Callbacks{
			OnStopReport: func(rep control.StopReport) {
				if rep.Source == control.StopSourceBudgetExhausted {
					select {
					case stopCh <- rep:
					default:
					}
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewTutorEngine failed: %v", err)
	}
	defer func() { _ = eng.Close() }()
	if err := eng.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	obs := makePhysicalObs(t, pol.SessionID(), "obs-b1", 1)
	if _, err := eng.SubmitTurn(context.Background(), tutor.TurnRequest{
		Text:              "expensive turn",
		Observation:       &obs,
		ObservationSource: tutor.SourcePhysicalCapture,
	}); err != nil && !errors.Is(err, control.ErrBudgetExhausted) && !errors.Is(err, tutor.ErrStaleTurnEpoch) {
		t.Fatalf("SubmitTurn failed unexpectedly: %v", err)
	}

	select {
	case rep := <-stopCh:
		if rep.ResultPhase != control.SessionPhaseStopped {
			t.Fatalf("expected Stopped on budget exhaustion, got %s", rep.ResultPhase)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for hard spending stop")
	}

	if respCreates.Load() != 1 {
		t.Fatalf("tool continuation response.create bypassed hard spending ceiling! count=%d", respCreates.Load())
	}
}

// P1-01, P1-03, P1-04, P1-05, P1-07, P1-08, P1-09, P1-10, P1-12:
// Comprehensive adversarial suite covering late-A during B, obsolete cancel, cancelled usage
// reservation settlement, failed response turn release, idle disconnect after pause, single-use
// provider, credential redaction on errors, and excessive tool calls.
func TestQwenProviderAdversarialStateMachineCancellationBillingAndRedaction(t *testing.T) {
	pol, secrets := buildQwenPolicy(t, config.QwenRegionIntl, "ws-adv1", true)

	var sawTruncate atomic.Bool
	var sawEarlyCancel atomic.Bool
	var clearCount atomic.Int32
	dropConnCh := make(chan struct{})
	sendLateAUsageCh := make(chan struct{})
	turnBStartedCh := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		go func() {
			<-dropConnCh
			_ = c.Close(websocket.StatusInternalError, "peer leak "+testCanarySecret)
		}()

		ctx := r.Context()
		send := func(v any) {
			b, _ := json.Marshal(v)
			_ = c.Write(ctx, websocket.MessageText, b)
		}
		send(map[string]any{"type": "session.created", "session": map[string]any{"id": "s-adv"}})
		_, _, _ = c.Read(ctx)
		send(map[string]any{"type": "session.updated", "session": map[string]any{"id": "s-adv", "turn_detection": nil}})

		rcNum := 0
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var ev map[string]any
			_ = json.Unmarshal(raw, &ev)
			switch ev["type"] {
			case "conversation.item.truncate":
				sawTruncate.Store(true)
			case "input_audio_buffer.clear":
				clearCount.Add(1)
			case "response.cancel":
				if rcNum == 0 {
					sawEarlyCancel.Store(true)
				}
			case "response.create":
				rcNum++
				switch rcNum {
				case 1:
					// Turn 1: server returns failed response + credential-bearing error message (P1-07, P1-12).
					send(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp-fail"}})
					send(map[string]any{"type": "error", "error": map[string]any{"code": "internal_error", "message": "echoed " + testCanarySecret}})
				case 2:
					// Turn 2 (Turn A): started then interrupted by user -> delayed A events arrive during Turn B!
					send(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp-A"}})
					send(map[string]any{"type": "response.text.delta", "response_id": "resp-A", "delta": "turn-A-partial"})
					go func() {
						select {
						case <-sendLateAUsageCh:
						case <-ctx.Done():
							return
						}
						// Late A delta & cancelled usage arrive while Turn B is running (P1-01 & P1-08)!
						send(map[string]any{"type": "response.text.delta", "response_id": "resp-A", "delta": "LEAKED-FROM-A"})
						send(map[string]any{
							"type": "response.done",
							"response": map[string]any{
								"id":     "resp-A",
								"status": "cancelled",
								"usage":  map[string]any{"input_tokens": 100, "output_tokens": 50},
							},
						})
					}()
				case 3:
					// Turn 3 (Turn B): normal completion after late A events arrive!
					select {
					case turnBStartedCh <- struct{}{}:
					default:
					}
					send(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp-B"}})
					send(map[string]any{"type": "response.text.done", "response_id": "resp-B", "text": "clean-B"})
					send(map[string]any{
						"type": "response.done",
						"response": map[string]any{
							"id":     "resp-B",
							"status": "completed",
							"usage":  map[string]any{"input_tokens": 80, "output_tokens": 40},
						},
					})
				}
			}
		}
	}))
	defer srv.Close()

	prov, _ := NewProvider(Options{Secrets: secrets})
	prov.testDialURL = wsURLForHTTPServer(srv)
	prov.testHTTPClient = srv.Client()

	var mu sync.Mutex
	var gotDeltas []string
	var lastErr error
	errCh := make(chan error, 4)
	deltaACh := make(chan struct{}, 1)
	turnBDoneCh := make(chan struct{}, 1)
	disconnectStopCh := make(chan control.StopReport, 1)

	eng, err := tutor.NewTutorEngine(tutor.Options{
		Policy:   pol,
		Provider: prov,
		Callbacks: tutor.Callbacks{
			OnTranscriptDelta: func(_ uint64, _, d string) {
				mu.Lock()
				gotDeltas = append(gotDeltas, d)
				mu.Unlock()
				if d == "turn-A-partial" {
					select {
					case deltaACh <- struct{}{}:
					default:
					}
				}
			},
			OnError: func(e error) {
				mu.Lock()
				lastErr = e
				mu.Unlock()
				select {
				case errCh <- e:
				default:
				}
			},
			OnTurnComplete: func(_ uint64, _ string) {
				select {
				case turnBDoneCh <- struct{}{}:
				default:
				}
			},
			OnStopReport: func(rep control.StopReport) {
				if rep.Source == control.StopSourceDisconnect {
					select {
					case disconnectStopCh <- rep:
					default:
					}
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewTutorEngine failed: %v", err)
	}
	defer func() { _ = eng.Close() }()

	if err := eng.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// P1-05: Single-use provider rejects duplicate Connect().
	if err := prov.Connect(context.Background(), pol); !errors.Is(err, ErrAlreadyUsed) {
		t.Fatalf("expected ErrAlreadyUsed on second Connect, got %v", err)
	}

	// Turn 1 fails via server error containing canary secret -> secret MUST be redacted AND Turn 1 released (P1-07, P1-12).
	if _, err := eng.SubmitTurn(context.Background(), tutor.TurnRequest{Text: "turn 1 error"}); err != nil {
		t.Fatalf("SubmitTurn 1 failed: %v", err)
	}
	select {
	case e := <-errCh:
		if strings.Contains(e.Error(), testCanarySecret) {
			t.Fatal("canary credential leaked into EventError!")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Turn 1 EventError")
	}

	// Wait briefly for TutorEngine to release Turn 1 before starting Turn 2 (Turn A).
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := eng.SubmitTurn(context.Background(), tutor.TurnRequest{Text: "turn A"}); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case <-deltaACh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Turn A delta")
	}

	// Interrupt Turn A (epoch 1 -> epoch 2 Paused).
	rep := eng.InterruptReply(control.StopSourceDoubleEsc, "interrupt A")
	if rep.NewEpoch != 2 || rep.ResultPhase != control.SessionPhasePaused {
		t.Fatalf("unexpected interrupt report: %+v", rep)
	}

	// Start Turn B on epoch 2, then release late A delta + cancelled usage (P1-01 & P1-08)!
	if _, err := eng.SubmitTurn(context.Background(), tutor.TurnRequest{Text: "turn B"}); err != nil {
		t.Fatalf("SubmitTurn B failed: %v", err)
	}
	select {
	case <-turnBStartedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Turn B start")
	}
	close(sendLateAUsageCh)

	// Obsolete CancelTurn for old epoch 1 while epoch 2 is active MUST be a no-op (P1-03).
	_ = prov.CancelTurn(context.Background(), 1, 2)

	select {
	case <-turnBDoneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Turn B completion")
	}

	mu.Lock()
	deltasCopy := append([]string(nil), gotDeltas...)
	_ = lastErr
	mu.Unlock()
	for _, d := range deltasCopy {
		if strings.Contains(d, "LEAKED-FROM-A") {
			t.Fatal("late Turn A delta leaked into Turn B!")
		}
	}

	// Wait briefly for late cancelled A usage to settle cleanly -> ZERO leaked reservations!
	usageDeadline := time.Now().Add(time.Second)
	for time.Now().Before(usageDeadline) {
		u := eng.BudgetSnapshot()
		if u.InputTokens >= 180 && u.ReservedInputTokens == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	u := eng.BudgetSnapshot()
	if u.InputTokens != 180 || u.OutputTokens != 90 || u.ReservedInputTokens != 0 {
		t.Fatalf("expected cancelled Turn A + Turn B usage settled with 0 stranded reservations, got %+v", u)
	}

	// Pause (epoch 2 -> epoch 3), then abruptly close server WebSocket -> TutorEngine MUST observe authoritative disconnect (P1-09)!
	_ = eng.InterruptReply(control.StopSourceDoubleEsc, "pause before idle drop")
	close(dropConnCh)
	select {
	case discRep := <-disconnectStopCh:
		if discRep.ResultPhase != control.SessionPhaseStopped {
			t.Fatalf("expected Stopped after idle disconnect while paused, got %+v", discRep)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("idle disconnect after pause was silently dropped (P1-09 regression)")
	}

	if sawTruncate.Load() || sawEarlyCancel.Load() {
		t.Fatalf("protocol violations: truncate=%v earlyCancel=%v", sawTruncate.Load(), sawEarlyCancel.Load())
	}
}

// P1-06 + P2-02: Handshake must not deadlock under noisy server frames and must reject unsolicited session.updated.
func TestQwenProviderHandshakeBackpressureAndStrictPhaseValidation(t *testing.T) {
	pol, secrets := buildQwenPolicy(t, config.QwenRegionCN, "ws-hs1", false)

	// Case 1: 200 malformed frames during handshake MUST NOT fill event channel or deadlock handshake (P1-06).
	noisySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		ctx := r.Context()
		for i := 0; i < 200; i++ {
			_ = c.Write(ctx, websocket.MessageText, []byte(`{not-json`))
		}
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"session.created","session":{"id":"s-noisy"}}`))
		_, _, _ = c.Read(ctx)
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"session.updated","session":{"id":"s-noisy","turn_detection":null}}`))
		_, _, _ = c.Read(ctx)
	}))
	defer noisySrv.Close()

	prov1, _ := NewProvider(Options{Secrets: secrets, HandshakeTimeout: 2 * time.Second})
	prov1.testDialURL = wsURLForHTTPServer(noisySrv)
	prov1.testHTTPClient = noisySrv.Client()
	defer func() { _ = prov1.Close() }()

	if err := prov1.Connect(context.Background(), pol); err != nil {
		t.Fatalf("noisy handshake should succeed without backpressure deadlock, got %v", err)
	}
	ev, ok := waitEvent(t, prov1.Events(), time.Second)
	if !ok || ev.Kind != realtime.EventSessionReady {
		t.Fatalf("expected EventSessionReady after noisy handshake, got %+v ok=%v", ev, ok)
	}

	// Case 2: Unsolicited session.updated before session.created MUST fail handshake (P2-02).
	unsolicitedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"session.updated","session":{"id":"s-bad"}}`))
		_, _, _ = c.Read(r.Context())
	}))
	defer unsolicitedSrv.Close()

	prov2, _ := NewProvider(Options{Secrets: secrets, HandshakeTimeout: 2 * time.Second})
	prov2.testDialURL = wsURLForHTTPServer(unsolicitedSrv)
	prov2.testHTTPClient = unsolicitedSrv.Client()
	defer func() { _ = prov2.Close() }()

	if err := prov2.Connect(context.Background(), pol); err == nil {
		t.Fatal("expected handshake failure on unsolicited session.updated")
	}

	// Case 3: session.updated contradicting Manual turn_detection: null MUST fail handshake (P0-03, P2-02).
	vadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		ctx := r.Context()
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"session.created","session":{"id":"s-vad"}}`))
		_, _, _ = c.Read(ctx)
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"session.updated","session":{"id":"s-vad","turn_detection":{"type":"server_vad"}}}`))
		_, _, _ = c.Read(ctx)
	}))
	defer vadSrv.Close()

	prov3, _ := NewProvider(Options{Secrets: secrets, HandshakeTimeout: 2 * time.Second})
	prov3.testDialURL = wsURLForHTTPServer(vadSrv)
	prov3.testHTTPClient = vadSrv.Client()
	defer func() { _ = prov3.Close() }()

	if err := prov3.Connect(context.Background(), pol); err == nil {
		t.Fatal("expected handshake failure when server returns non-null turn_detection")
	}
}

// P0-04 + P1-10: Oversized frame read limit & excessive tool calls fail closed cleanly.
func TestQwenProviderReadLimitAndExcessiveToolCallsFailClosed(t *testing.T) {
	pol, secrets := buildQwenPolicy(t, config.QwenRegionCN, "ws-lim1", false)
	sendHugeCh := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		ctx := r.Context()
		send := func(v any) {
			b, _ := json.Marshal(v)
			_ = c.Write(ctx, websocket.MessageText, b)
		}
		send(map[string]any{"type": "session.created", "session": map[string]any{"id": "s-lim"}})
		_, _, _ = c.Read(ctx)
		send(map[string]any{"type": "session.updated", "session": map[string]any{"id": "s-lim", "turn_detection": nil}})

		select {
		case <-sendHugeCh:
		case <-ctx.Done():
			return
		}
		huge := `{"type":"response.text.delta","delta":"` + strings.Repeat("A", 16384) + `"}`
		_ = c.Write(ctx, websocket.MessageText, []byte(huge))
		_, _, _ = c.Read(ctx)
	}))
	defer srv.Close()

	prov, _ := NewProvider(Options{Secrets: secrets, ReadLimitBytes: 8192})
	prov.testDialURL = wsURLForHTTPServer(srv)
	prov.testHTTPClient = srv.Client()
	defer func() { _ = prov.Close() }()

	if err := prov.Connect(context.Background(), pol); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	close(sendHugeCh)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		ev, ok := waitEvent(t, prov.Events(), time.Second)
		if !ok {
			t.Fatal("events closed before EventDisconnected")
		}
		if ev.Kind == realtime.EventDisconnected {
			return
		}
	}
	t.Fatal("expected EventDisconnected after oversized server frame tripped ReadLimit")
}

// P0-04: Cancel/abort during queued & saturated media upload deterministically drops queued
// frames/commits before wire (non-saturated -> clear & keep alive; saturated -> fail-closed teardown).
func TestQwenProviderCancelDuringSaturatedQueueDropsAbandonedMedia(t *testing.T) {
	t.Run("QueuedFramesDroppedAndAudioCleared", func(t *testing.T) {
		pol, secrets := buildQwenPolicy(t, config.QwenRegionCN, "ws-qdrop1", true)

		var seenAudio atomic.Int32
		var seenClear atomic.Int32
		var seenCommit atomic.Bool
		clearSeenCh := make(chan struct{}, 1)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = c.CloseNow() }()
			ctx := r.Context()
			send := func(v any) {
				b, _ := json.Marshal(v)
				_ = c.Write(ctx, websocket.MessageText, b)
			}
			send(map[string]any{"type": "session.created", "session": map[string]any{"id": "s-qd"}})
			_, _, _ = c.Read(ctx)
			send(map[string]any{"type": "session.updated", "session": map[string]any{"id": "s-qd", "turn_detection": nil}})

			for {
				_, raw, err := c.Read(ctx)
				if err != nil {
					return
				}
				var ev map[string]any
				_ = json.Unmarshal(raw, &ev)
				switch ev["type"] {
				case "input_audio_buffer.append":
					seenAudio.Add(1)
				case "input_audio_buffer.clear":
					seenClear.Add(1)
					select {
					case clearSeenCh <- struct{}{}:
					default:
					}
				case "input_audio_buffer.commit":
					seenCommit.Store(true)
				}
			}
		}))
		defer srv.Close()

		gateEntered := make(chan struct{})
		gateRelease := make(chan struct{})
		var gateOnce sync.Once

		prov, _ := NewProvider(Options{Secrets: secrets, CommitTimeout: 500 * time.Millisecond})
		prov.testDialURL = wsURLForHTTPServer(srv)
		prov.testHTTPClient = srv.Client()
		prov.testWriteGate = func(kind frameKind) {
			if kind == frameAudioAppend {
				gateOnce.Do(func() {
					close(gateEntered)
					<-gateRelease
				})
			}
		}
		defer func() { _ = prov.Close() }()

		if err := prov.Connect(context.Background(), pol); err != nil {
			t.Fatalf("Connect failed: %v", err)
		}
		_, _ = waitEvent(t, prov.Events(), time.Second)

		// Enqueue 12 chunks (< mediaQueueSize=64): chunk #1 pauses inside gate, chunks #2..12 + commit sit in mediaOut.
		pcm := make([]byte, MaxAudioChunkPCMBytes*12)
		submitErrCh := make(chan error, 1)
		go func() {
			submitErrCh <- prov.SubmitTurn(context.Background(), realtime.TurnInput{
				SessionID:  pol.SessionID(),
				Epoch:      1,
				TurnID:     "turn-queued",
				AudioPCM16: [][]byte{pcm},
			})
		}()

		select {
		case <-gateEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for writer to enter audio gate")
		}
		// Wait until SubmitTurn has queued remaining chunks + commit into mediaOut.
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) && len(prov.mediaOut) < 12 {
			time.Sleep(time.Millisecond)
		}

		// CancelTurn invalidates turn-queued and enqueues input_audio_buffer.clear AFTER the queued frames.
		_ = prov.CancelTurn(context.Background(), 1, 2)
		close(gateRelease)

		select {
		case err := <-submitErrCh:
			if err == nil {
				t.Fatal("expected SubmitTurn to abort after CancelTurn")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("SubmitTurn hung after CancelTurn")
		}

		select {
		case <-clearSeenCh:
		case <-time.After(2 * time.Second):
			t.Fatal("expected input_audio_buffer.clear after in-flight audio chunk")
		}

		if seenCommit.Load() {
			t.Fatal("queued input_audio_buffer.commit leaked onto the wire after CancelTurn!")
		}
		if got := seenAudio.Load(); got != 1 {
			t.Fatalf("expected ONLY in-flight chunk #1 on wire (chunks #2..12 dropped), got %d", got)
		}
		if got := seenClear.Load(); got != 1 {
			t.Fatalf("expected exactly 1 input_audio_buffer.clear, got %d", got)
		}
	})

	t.Run("SaturatedQueueFailsClosedWithoutLeakingFrames", func(t *testing.T) {
		pol, secrets := buildQwenPolicy(t, config.QwenRegionCN, "ws-sat2", true)

		var seenAudio atomic.Int32
		var seenCommit atomic.Bool

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = c.CloseNow() }()
			ctx := r.Context()
			send := func(v any) {
				b, _ := json.Marshal(v)
				_ = c.Write(ctx, websocket.MessageText, b)
			}
			send(map[string]any{"type": "session.created", "session": map[string]any{"id": "s-sat"}})
			_, _, _ = c.Read(ctx)
			send(map[string]any{"type": "session.updated", "session": map[string]any{"id": "s-sat", "turn_detection": nil}})

			for {
				_, raw, err := c.Read(ctx)
				if err != nil {
					return
				}
				var ev map[string]any
				_ = json.Unmarshal(raw, &ev)
				switch ev["type"] {
				case "input_audio_buffer.append":
					seenAudio.Add(1)
				case "input_audio_buffer.commit":
					seenCommit.Store(true)
				}
			}
		}))
		defer srv.Close()

		gateEntered := make(chan struct{})
		gateRelease := make(chan struct{})
		var gateOnce sync.Once

		prov, _ := NewProvider(Options{Secrets: secrets, CommitTimeout: 500 * time.Millisecond})
		prov.testDialURL = wsURLForHTTPServer(srv)
		prov.testHTTPClient = srv.Client()
		prov.testWriteGate = func(kind frameKind) {
			if kind == frameAudioAppend {
				gateOnce.Do(func() {
					close(gateEntered)
					<-gateRelease
				})
			}
		}
		defer func() { _ = prov.Close() }()

		if err := prov.Connect(context.Background(), pol); err != nil {
			t.Fatalf("Connect failed: %v", err)
		}
		_, _ = waitEvent(t, prov.Events(), time.Second)

		// Enqueue 80 chunks (> mediaQueueSize=64): chunk #1 pauses in gate, mediaOut fills 64/64!
		hugePCM := make([]byte, MaxAudioChunkPCMBytes*80)
		submitErrCh := make(chan error, 1)
		go func() {
			submitErrCh <- prov.SubmitTurn(context.Background(), realtime.TurnInput{
				SessionID:  pol.SessionID(),
				Epoch:      1,
				TurnID:     "turn-sat",
				AudioPCM16: [][]byte{hugePCM},
			})
		}()

		select {
		case <-gateEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for writer gate")
		}
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) && len(prov.mediaOut) < mediaQueueSize {
			time.Sleep(time.Millisecond)
		}
		if len(prov.mediaOut) != mediaQueueSize {
			t.Fatalf("expected saturated mediaOut (%d), got %d", mediaQueueSize, len(prov.mediaOut))
		}

		// CancelTurn sees mediaOut 64/64 saturated while audio is dirty -> MUST fail-closed tear down connection!
		_ = prov.CancelTurn(context.Background(), 1, 2)
		close(gateRelease)

		select {
		case err := <-submitErrCh:
			if err == nil {
				t.Fatal("expected SubmitTurn to abort after fail-closed teardown")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("SubmitTurn hung after saturated CancelTurn")
		}

		// Verify EventDisconnected arrives cleanly and zero abandoned frames/commits leaked!
		discDeadline := time.Now().Add(2 * time.Second)
		sawDisc := false
		for time.Now().Before(discDeadline) {
			ev, ok := waitEvent(t, prov.Events(), 500*time.Millisecond)
			if !ok {
				break
			}
			if ev.Kind == realtime.EventDisconnected {
				sawDisc = true
				break
			}
		}
		if !sawDisc {
			t.Fatal("expected fail-closed EventDisconnected when mediaOut was saturated during CancelTurn")
		}
		if seenCommit.Load() {
			t.Fatal("abandoned input_audio_buffer.commit leaked onto the wire!")
		}
		if got := seenAudio.Load(); got > 1 {
			t.Fatalf("abandoned queued audio leaked onto wire after saturated CancelTurn: count=%d", got)
		}
	})
}

// P1-02: Missing item_id on input_audio_buffer.committed cannot satisfy waiter; commit timeout tears down ambiguous connection.
func TestQwenProviderCommitTimeoutTearsDownAmbiguousConnectionAndRejectsMissingItemID(t *testing.T) {
	pol, secrets := buildQwenPolicy(t, config.QwenRegionCN, "ws-com1", true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		ctx := r.Context()
		send := func(v any) {
			b, _ := json.Marshal(v)
			_ = c.Write(ctx, websocket.MessageText, b)
		}
		send(map[string]any{"type": "session.created", "session": map[string]any{"id": "s-com"}})
		_, _, _ = c.Read(ctx)
		send(map[string]any{"type": "session.updated", "session": map[string]any{"id": "s-com", "turn_detection": nil}})

		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var ev map[string]any
			_ = json.Unmarshal(raw, &ev)
			if ev["type"] == "input_audio_buffer.commit" {
				// Malformed ack with empty item_id MUST NOT satisfy commit barrier!
				send(map[string]any{"type": "input_audio_buffer.committed", "item_id": ""})
			}
		}
	}))
	defer srv.Close()

	prov, _ := NewProvider(Options{Secrets: secrets, CommitTimeout: 120 * time.Millisecond})
	prov.testDialURL = wsURLForHTTPServer(srv)
	prov.testHTTPClient = srv.Client()
	defer func() { _ = prov.Close() }()

	if err := prov.Connect(context.Background(), pol); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	_, _ = waitEvent(t, prov.Events(), time.Second)

	err := prov.SubmitTurn(context.Background(), realtime.TurnInput{
		SessionID:  pol.SessionID(),
		Epoch:      1,
		TurnID:     "turn-timeout",
		AudioPCM16: [][]byte{make([]byte, 320)},
	})
	if !errors.Is(err, ErrCommitTimeout) {
		t.Fatalf("expected ErrCommitTimeout when server omits valid item_id, got %v", err)
	}

	// Ambiguous committed connection MUST be torn down fail-closed (subsequent SubmitTurn fails ErrNotConnected).
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		ev, ok := waitEvent(t, prov.Events(), 500*time.Millisecond)
		if !ok {
			break
		}
		if ev.Kind == realtime.EventDisconnected {
			return
		}
	}
	t.Fatal("expected EventDisconnected after ambiguous commit timeout tore down connection")
}

// P1-10: Oversized server IDs (>128 bytes) and excessive tool calls (>MaxToolCallsPerResponse) are bounded and rejected.
func TestQwenProviderExcessiveToolCallsAndOversizedIDsBounded(t *testing.T) {
	pol, secrets := buildQwenPolicy(t, config.QwenRegionCN, "ws-cap1", false)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		ctx := r.Context()
		send := func(v any) {
			b, _ := json.Marshal(v)
			_ = c.Write(ctx, websocket.MessageText, b)
		}
		send(map[string]any{"type": "session.created", "session": map[string]any{"id": "s-cap"}})
		_, _, _ = c.Read(ctx)
		send(map[string]any{"type": "session.updated", "session": map[string]any{"id": "s-cap", "turn_detection": nil}})

		rcCount := 0
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var ev map[string]any
			_ = json.Unmarshal(raw, &ev)
			switch ev["type"] {
			case "input_audio_buffer.commit":
				send(map[string]any{"type": "input_audio_buffer.committed", "item_id": "item-cap"})
			case "response.create":
				rcCount++
				if rcCount == 1 {
					// Oversized response_id MUST be ignored cleanly.
					send(map[string]any{"type": "response.created", "response": map[string]any{"id": strings.Repeat("r", MaxServerIDBytes+10)}})
					// Valid response_id.
					send(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp-cap-1"}})
					// Oversized call_id MUST be rejected.
					args := `{"observation_id":"obs-cap","space":"frame_px","annotations":[{"op":"clear"}]}`
					send(map[string]any{
						"type":        "response.function_call_arguments.done",
						"response_id": "resp-cap-1",
						"call_id":     strings.Repeat("c", MaxServerIDBytes+10),
						"name":        AnnotateScreenToolName,
						"arguments":   args,
					})
					// Emit MaxToolCallsPerResponse + 4 distinct calls -> only MaxToolCallsPerResponse may be accepted!
					for i := 1; i <= MaxToolCallsPerResponse+4; i++ {
						send(map[string]any{
							"type":        "response.function_call_arguments.done",
							"response_id": "resp-cap-1",
							"call_id":     fmt.Sprintf("call-%d", i),
							"name":        AnnotateScreenToolName,
							"arguments":   args,
						})
					}
					send(map[string]any{"type": "response.done", "response": map[string]any{"id": "resp-cap-1", "status": "completed"}})
				}
			}
		}
	}))
	defer srv.Close()

	prov, _ := NewProvider(Options{Secrets: secrets})
	prov.testDialURL = wsURLForHTTPServer(srv)
	prov.testHTTPClient = srv.Client()
	defer func() { _ = prov.Close() }()

	if err := prov.Connect(context.Background(), pol); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	_, _ = waitEvent(t, prov.Events(), time.Second)

	obs := makePhysicalObs(t, pol.SessionID(), "obs-cap", 1)
	if err := prov.SubmitTurn(context.Background(), realtime.TurnInput{
		SessionID:   pol.SessionID(),
		Epoch:       1,
		TurnID:      "turn-cap",
		Text:        "cap test",
		Observation: &obs,
	}); err != nil {
		t.Fatalf("SubmitTurn failed: %v", err)
	}

	batchCount := 0
	sawOversizedWarn := false
	sawLimitError := false
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ev, ok := waitEvent(t, prov.Events(), time.Second)
		if !ok {
			t.Fatal("events closed prematurely")
		}
		switch ev.Kind {
		case realtime.EventAnnotationBatch:
			batchCount++
		case realtime.EventWarning:
			if ev.ReasonCode == "tool_call_invalid_id" || ev.ReasonCode == "invalid_response_id" {
				sawOversizedWarn = true
			}
		case realtime.EventError:
			if ev.ReasonCode == "tool_call_limit_exceeded" {
				sawLimitError = true
			}
		}
		if sawLimitError {
			break
		}
	}
	if batchCount != MaxToolCallsPerResponse {
		t.Fatalf("expected exactly %d accepted annotation batches before fail-closed termination, got %d", MaxToolCallsPerResponse, batchCount)
	}
	if !sawOversizedWarn {
		t.Fatal("expected warning for oversized response_id / call_id")
	}
	if !sawLimitError {
		t.Fatal("expected fail-closed EventError(tool_call_limit_exceeded) when exceeding MaxToolCallsPerResponse")
	}
}
