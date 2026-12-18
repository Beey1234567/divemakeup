package qwen

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

// TestV051Batch1ToolOutputsBufferedUntilResponseDoneCompleted verifies that Qwen buffers
// conversation.item.create (function_call_output) until response.done(status=completed), flushes
// all buffered outputs strictly BEFORE response.create, and discards buffered outputs when
// response.done arrives with status=cancelled/failed/incomplete.
func TestV051Batch1ToolOutputsBufferedUntilResponseDoneCompleted(t *testing.T) {
	t.Run("flushes_after_completed_before_response_create", func(t *testing.T) {
		var mu sync.Mutex
		var wireOrder []string
		respDoneSent := make(chan struct{})

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			sendJSON(map[string]any{"type": "session.created", "session": map[string]any{"id": "qwen-buf-s1"}})
			turnCount := 0
			for {
				_, raw, err := c.Read(ctx)
				if err != nil {
					return
				}
				var ev map[string]any
				_ = json.Unmarshal(raw, &ev)
				typ, _ := ev["type"].(string)
				switch typ {
				case "session.update":
					sendJSON(map[string]any{"type": "session.updated"})
				case "input_audio_buffer.commit":
					sendJSON(map[string]any{"type": "input_audio_buffer.committed", "item_id": "item-buf-1"})
				case "conversation.item.create":
					item, _ := ev["item"].(map[string]any)
					if item["type"] == "function_call_output" {
						mu.Lock()
						wireOrder = append(wireOrder, "fco:"+item["call_id"].(string))
						mu.Unlock()
					}
				case "response.create":
					turnCount++
					mu.Lock()
					wireOrder = append(wireOrder, "response.create")
					mu.Unlock()
					if turnCount == 1 {
						sendJSON(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp-buf-1"}})
						sendJSON(map[string]any{
							"type":        "response.function_call_arguments.done",
							"response_id": "resp-buf-1",
							"call_id":     "call-1",
							"name":        AnnotateScreenToolName,
							"arguments":   `{"observation_id":"obs-1","space":"frame_px","annotations":[{"op":"circle","points":[{"x":100,"y":100}],"radius":20}]}`,
						})
						// Pause briefly to verify NO function_call_output leaked onto wire before response.done!
						time.Sleep(40 * time.Millisecond)
						mu.Lock()
						wireOrder = append(wireOrder, "server.response.done")
						mu.Unlock()
						sendJSON(map[string]any{
							"type": "response.done",
							"response": map[string]any{
								"id":     "resp-buf-1",
								"status": "completed",
								"usage":  map[string]any{"input_tokens": 50, "output_tokens": 20},
							},
						})
						close(respDoneSent)
					} else {
						sendJSON(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp-buf-2"}})
						sendJSON(map[string]any{"type": "response.audio_transcript.done", "response_id": "resp-buf-2", "transcript": "Done."})
						sendJSON(map[string]any{
							"type": "response.done",
							"response": map[string]any{
								"id":     "resp-buf-2",
								"status": "completed",
								"usage":  map[string]any{"input_tokens": 60, "output_tokens": 25},
							},
						})
					}
				}
			}
		}))
		defer srv.Close()

		pol, secrets := buildQwenPolicy(t, config.QwenRegionCN, "ws-buf", false)
		p, err := NewProvider(Options{
			Secrets:     secrets,
			DialTimeout: 2 * time.Second,
		})
		if err != nil {
			t.Fatalf("NewProvider: %v", err)
		}
		p.testDialURL = wsURLForHTTPServer(srv)
		p.testHTTPClient = srv.Client()
		defer p.Close()

		if err := p.Connect(context.Background(), pol); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		obs := &domain.ObservationSnapshot{
			ObservationID: "obs-1",
			SessionID:     pol.SessionID(),
			Epoch:         1,
			EncodedJPEG:   []byte{0xff, 0xd8, 0xff, 0xd9},
			Layout:        domain.CompositionLayout{EncodedSize: domain.Size{Width: 640, Height: 480}},
		}
		if err := p.SubmitTurn(context.Background(), realtime.TurnInput{
			SessionID:   pol.SessionID(),
			Epoch:       1,
			TurnID:      "t-buf-1",
			Text:        "Circle it",
			Observation: obs,
		}); err != nil {
			t.Fatalf("SubmitTurn: %v", err)
		}

		deadline := time.After(3 * time.Second)
		for {
			select {
			case ev := <-p.Events():
				if ev.Kind == realtime.EventTurnComplete {
					goto done
				}
			case <-deadline:
				t.Fatal("timed out waiting for EventTurnComplete")
			}
		}
	done:
		<-respDoneSent
		mu.Lock()
		got := append([]string(nil), wireOrder...)
		mu.Unlock()
		// Exact expected order: response.create -> server.response.done -> fco:call-1 -> response.create
		want := []string{"response.create", "server.response.done", "fco:call-1", "response.create"}
		if len(got) != len(want) {
			t.Fatalf("unexpected wire order: got=%v want=%v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("wire order mismatch at %d: got=%v want=%v", i, got, want)
			}
		}
	})

	t.Run("discards_buffered_outputs_on_cancelled_response", func(t *testing.T) {
		var mu sync.Mutex
		var fcoCount int

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			sendJSON(map[string]any{"type": "session.created", "session": map[string]any{"id": "qwen-cancel-s1"}})
			for {
				_, raw, err := c.Read(ctx)
				if err != nil {
					return
				}
				var ev map[string]any
				_ = json.Unmarshal(raw, &ev)
				typ, _ := ev["type"].(string)
				switch typ {
				case "session.update":
					sendJSON(map[string]any{"type": "session.updated"})
				case "input_audio_buffer.commit":
					sendJSON(map[string]any{"type": "input_audio_buffer.committed", "item_id": "item-buf-1"})
				case "conversation.item.create":
					item, _ := ev["item"].(map[string]any)
					if item["type"] == "function_call_output" {
						mu.Lock()
						fcoCount++
						mu.Unlock()
					}
				case "response.create":
					sendJSON(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp-cancel-1"}})
					sendJSON(map[string]any{
						"type":        "response.function_call_arguments.done",
						"response_id": "resp-cancel-1",
						"call_id":     "call-c1",
						"name":        AnnotateScreenToolName,
						"arguments":   `{"observation_id":"obs-1","space":"frame_px","annotations":[{"op":"circle","points":[{"x":100,"y":100}],"radius":20}]}`,
					})
					sendJSON(map[string]any{
						"type": "response.done",
						"response": map[string]any{
							"id":     "resp-cancel-1",
							"status": "cancelled",
						},
					})
				}
			}
		}))
		defer srv.Close()

		pol, secrets := buildQwenPolicy(t, config.QwenRegionCN, "ws-cancel", false)
		p, err := NewProvider(Options{
			Secrets:     secrets,
			DialTimeout: 2 * time.Second,
		})
		if err != nil {
			t.Fatalf("NewProvider: %v", err)
		}
		p.testDialURL = wsURLForHTTPServer(srv)
		p.testHTTPClient = srv.Client()
		defer p.Close()

		if err := p.Connect(context.Background(), pol); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		obs := &domain.ObservationSnapshot{
			ObservationID: "obs-1",
			SessionID:     pol.SessionID(),
			Epoch:         1,
			EncodedJPEG:   []byte{0xff, 0xd8, 0xff, 0xd9},
			Layout:        domain.CompositionLayout{EncodedSize: domain.Size{Width: 640, Height: 480}},
		}
		if err := p.SubmitTurn(context.Background(), realtime.TurnInput{
			SessionID:   pol.SessionID(),
			Epoch:       1,
			TurnID:      "t-cancel-1",
			Text:        "Circle it",
			Observation: obs,
		}); err != nil {
			t.Fatalf("SubmitTurn: %v", err)
		}

		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-p.Events():
				if ev.Kind == realtime.EventError && ev.ReasonCode == "response_cancelled" {
					time.Sleep(40 * time.Millisecond)
					mu.Lock()
					gotFCO := fcoCount
					mu.Unlock()
					if gotFCO != 0 {
						t.Fatalf("expected 0 function_call_output frames on cancelled response, got %d", gotFCO)
					}
					return
				}
			case <-deadline:
				t.Fatal("timed out waiting for response_cancelled error event")
			}
		}
	})
}
