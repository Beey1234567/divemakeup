package doubao

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

const testDoubaoCanaryKey = "doubao-canary-key-never-leak-7744"

func buildDoubaoPolicy(t *testing.T, micAllowed bool) (config.SessionPolicy, *config.MemorySecretStore) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderDoubao
	cfg.Provider.DoubaoModel = config.DefaultDoubaoModel
	cfg.Audio.MicEnabled = micAllowed
	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       "sess-doubao-test",
		Epoch:           1,
		PinnedDisplayID: "disp-main",
		MicAllowed:      micAllowed,
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy: %v", err)
	}
	secrets := config.NewMemorySecretStore()
	if err := secrets.Set(config.SecretKeyDoubaoAPIKey, []byte(testDoubaoCanaryKey)); err != nil {
		t.Fatalf("secrets.Set: %v", err)
	}
	return pol, secrets
}

func wsURLForServer(srv *httptest.Server) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func TestDoubaoSeedRealtimeJSONV3FullContract(t *testing.T) {
	var mu sync.Mutex
	var gotAPIKey string
	var sawSessionCreate, sawAudioAppend, sawAudioCommit, sawImageAppend, sawToolReturn, sawMute, sawClose bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAPIKey = r.Header.Get("X-Api-Key")
		mu.Unlock()
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		sendJSON := func(v any) {
			b, _ := json.Marshal(v)
			_ = c.Write(ctx, websocket.MessageText, b)
		}
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var ev map[string]any
			_ = json.Unmarshal(raw, &ev)
			typ, _ := ev["type"].(string)
			switch typ {
			case "session.create":
				sess, _ := ev["session"].(map[string]any)
				if sess["model"] == "1.3.0.0" {
					mu.Lock()
					sawSessionCreate = true
					mu.Unlock()
				}
				sendJSON(map[string]any{"type": "session.created", "event_id": "e1", "session": map[string]any{"id": "dlg-1"}})
			case "input_image_buffer.append":
				mu.Lock()
				sawImageAppend = true
				mu.Unlock()
			case "input_audio_buffer.append":
				mu.Lock()
				sawAudioAppend = true
				mu.Unlock()
			case "input_audio_buffer.commit":
				mu.Lock()
				sawAudioCommit = true
				mu.Unlock()
				sendJSON(map[string]any{"type": "input_audio_buffer.committed", "event_id": "e2"})
				sendJSON(map[string]any{"type": "conversation.item.input_audio_transcription.completed", "transcript": "圈一下右上角按钮"})
				sendJSON(map[string]any{"type": "response.created", "question_id": "q-1", "event_id": "e3"})
				sendJSON(map[string]any{
					"type": "response.function_call_arguments.done",
					"items": []map[string]any{
						{
							"id":        "item_1",
							"type":      "function_call",
							"call_id":   "call_annot_1",
							"name":      AnnotateScreenToolName,
							"arguments": `{"observation_id":"obs-db-1","space":"frame_px","annotations":[{"op":"circle","points":[{"x":300,"y":120}],"radius":24}]}`,
						},
					},
				})
				sendJSON(map[string]any{"type": "response.output_text.delta", "question_id": "q-1", "response_id": "resp-db-1", "delta": "已标注右上角按钮。"})
				sendJSON(map[string]any{"type": "response.output_audio.started", "question_id": "q-1"})
				sendJSON(map[string]any{"type": "response.output_audio.delta", "question_id": "q-1", "response_id": "resp-db-1", "delta": base64.StdEncoding.EncodeToString(make([]byte, 480))})
				sendJSON(map[string]any{"type": "response.output_audio.done", "question_id": "q-1", "response_id": "resp-db-1"})
				sendJSON(map[string]any{
					"type": "response.done",
					"response": map[string]any{
						"id": "resp-db-1",
						"usage": map[string]any{
							"input_tokens":  200,
							"output_tokens": 50,
						},
					},
				})
			case "conversation.item.create":
				items, _ := ev["items"].([]any)
				for _, rawIt := range items {
					it, _ := rawIt.(map[string]any)
					if it["role"] == "tool" && it["call_id"] == "call_annot_1" {
						mu.Lock()
						sawToolReturn = true
						mu.Unlock()
					}
				}
			case "input_audio_mute.commit":
				mu.Lock()
				sawMute = true
				mu.Unlock()
			case "session.close":
				mu.Lock()
				sawClose = true
				mu.Unlock()
				sendJSON(map[string]any{"type": "session.closed"})
				return
			}
		}
	}))
	defer srv.Close()

	pol, secrets := buildDoubaoPolicy(t, true)
	p, err := NewProvider(Options{
		Secrets:        secrets,
		testDialURL:    wsURLForServer(srv),
		testHTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if err := p.Connect(context.Background(), pol); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	obs := &domain.ObservationSnapshot{
		ObservationID: "obs-db-1",
		SessionID:     pol.SessionID(),
		Epoch:         1,
		EncodedJPEG:   []byte{0xff, 0xd8, 0xff, 0xd9},
	}
	if err := p.SubmitTurn(context.Background(), realtime.TurnInput{
		SessionID:   pol.SessionID(),
		Epoch:       1,
		TurnID:      "t-db-1",
		AudioPCM16:  [][]byte{make([]byte, 1280)},
		Observation: obs,
	}); err != nil {
		t.Fatalf("SubmitTurn: %v", err)
	}

	var gotUserSub, gotTextDelta, gotAnnot, gotAudio, gotUsage, gotDone bool
	deadline := time.After(3 * time.Second)
	for !gotDone {
		select {
		case ev := <-p.Events():
			switch ev.Kind {
			case realtime.EventUserTranscript:
				gotUserSub = strings.Contains(ev.Text, "圈一下")
			case realtime.EventTranscriptDelta:
				gotTextDelta = strings.Contains(ev.Text, "已标注")
			case realtime.EventAnnotationBatch:
				gotAnnot = len(ev.Annotations) == 1
			case realtime.EventAudioDelta:
				gotAudio = len(ev.AudioPCM16) == 480
			case realtime.EventUsage:
				gotUsage = ev.Usage != nil && ev.Usage.InputTokens == 200
			case realtime.EventTurnComplete:
				gotDone = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for Doubao turn completion")
		}
	}

	if err := p.SendMuteHint(context.Background(), true); err != nil {
		t.Fatalf("SendMuteHint: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if gotAPIKey != testDoubaoCanaryKey {
		t.Fatalf("expected X-Api-Key header set cleanly, got len=%d", len(gotAPIKey))
	}
	if !sawSessionCreate || !sawImageAppend || !sawAudioAppend || !sawAudioCommit || !sawToolReturn || !sawMute || !sawClose {
		t.Fatalf("missing wire events: create=%v img=%v aud=%v cmt=%v tool=%v mute=%v close=%v",
			sawSessionCreate, sawImageAppend, sawAudioAppend, sawAudioCommit, sawToolReturn, sawMute, sawClose)
	}
	if !gotUserSub || !gotTextDelta || !gotAnnot || !gotAudio || !gotUsage {
		t.Fatalf("missing downstream events: userSub=%v text=%v annot=%v audio=%v usage=%v",
			gotUserSub, gotTextDelta, gotAnnot, gotAudio, gotUsage)
	}
}

func TestDoubaoCredentialIsolationAndErrorCodes(t *testing.T) {
	// 1. Volcengine Ark key MUST NOT be used by Doubao Voice provider (Pi P0-2)!
	pol, _ := buildDoubaoPolicy(t, false)
	arkOnlySecrets := config.NewMemorySecretStore()
	_ = arkOnlySecrets.Set(config.SecretKeyVolcArkAPIKey, []byte("ark-only-key-must-never-leak-to-openspeech"))

	p, err := NewProvider(Options{Secrets: arkOnlySecrets})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if err := p.Connect(context.Background(), pol); err == nil {
		t.Fatal("expected Doubao Voice Connect to fail when only SecretKeyVolcArkAPIKey is present")
	}

	// 2. VendorFallbackSecretKeyForURL maps ark.cn-beijing.volces.com strictly to SecretKeyVolcArkAPIKey
	// and NEVER returns SecretKeyDoubaoAPIKey for any HTTP URL.
	if got := config.VendorFallbackSecretKeyForURL("https://ark.cn-beijing.volces.com/api/v3"); got != config.SecretKeyVolcArkAPIKey {
		t.Fatalf("expected Volcengine Ark URL to map to SecretKeyVolcArkAPIKey, got %q", got)
	}
	if got := config.VendorFallbackSecretKeyForURL("https://openspeech.bytedance.com/api/v3"); got != "" {
		t.Fatalf("expected openspeech HTTP fallback to remain isolated (empty), got %q", got)
	}

	// 3. Error code mapping MUST distinguish 52000042 (audio idle timeout) vs 55000001 (server inference error)
	// and never echo raw upstream secrets.
	c1, m1 := mapSafeServerError(&serverErrorObj{Code: 52000042, Message: testDoubaoCanaryKey})
	c2, m2 := mapSafeServerError(&serverErrorObj{Code: 55000001, Message: testDoubaoCanaryKey})
	if c1 != "audio_idle_timeout" || c2 != "server_inference_error" {
		t.Fatalf("unexpected error code mapping: 52000042->%q, 55000001->%q", c1, c2)
	}
	if strings.Contains(m1, testDoubaoCanaryKey) || strings.Contains(m2, testDoubaoCanaryKey) {
		t.Fatal("safe error message leaked raw upstream text")
	}
}

func TestDoubaoLateCancelledResponseNeverContaminatesNewTurn(t *testing.T) {
	p, err := NewProvider(Options{Secrets: config.NewMemorySecretStore()})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	defer p.closeEvents()

	// Turn 1 bound to resp_old, then cancelled at epoch 1 -> epoch 2.
	p.mu.Lock()
	p.activeTurn = &doubaoTurn{
		sessionID:    "sess-1",
		epoch:        1,
		turnID:       "t1",
		activeRespID: "resp_old",
		commitWaitCh: make(chan struct{}),
	}
	p.mu.Unlock()
	_ = p.CancelTurn(context.Background(), 1, 2)

	// Start fresh Turn 2 at epoch 2.
	p.mu.Lock()
	p.activeTurn = &doubaoTurn{
		sessionID:    "sess-1",
		epoch:        2,
		turnID:       "t2",
		commitWaitCh: make(chan struct{}),
	}
	p.mu.Unlock()

	// Late audio delta + response.done from resp_old arrive AFTER Turn 2 started!
	p.handleServerEvent(context.Background(), serverEvent{
		Type:       "response.output_audio.delta",
		ResponseID: "resp_old",
		Delta:      base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4}),
	}, 1)
	p.handleServerEvent(context.Background(), serverEvent{
		Type:       "response.done",
		ResponseID: "resp_old",
	}, 1)

	// Turn 2 MUST still be active and receive zero stale events!
	select {
	case ev := <-p.Events():
		t.Fatalf("stale resp_old leaked into Turn 2 events: %+v", ev)
	default:
	}
	p.mu.Lock()
	stillActive := p.activeTurn != nil && p.activeTurn.turnID == "t2"
	p.mu.Unlock()
	if !stillActive {
		t.Fatal("Codex P1 REGRESSION: late resp_old response.done cleared active Turn 2")
	}

	// Fresh resp_new events DO deliver cleanly to Turn 2!
	p.handleServerEvent(context.Background(), serverEvent{
		Type:       "response.created",
		ResponseID: "resp_new",
	}, 1)
	p.handleServerEvent(context.Background(), serverEvent{
		Type:       "response.done",
		ResponseID: "resp_new",
	}, 1)
	select {
	case ev := <-p.Events():
		if ev.Kind != realtime.EventTurnComplete || ev.TurnID != "t2" || ev.ResponseID != "resp_new" {
			t.Fatalf("unexpected Turn 2 completion event: %+v", ev)
		}
	default:
		t.Fatal("expected Turn 2 EventTurnComplete for resp_new")
	}
}
