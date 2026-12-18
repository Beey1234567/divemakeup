package gemini

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

func TestV051Batch1GeminiInputTranscriptionAndDrainingIsolation(t *testing.T) {
	var setupMu sync.Mutex
	var sawInputAudioTranscr bool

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
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var msg map[string]any
			_ = json.Unmarshal(raw, &msg)
			if setup, ok := msg["setup"].(map[string]any); ok {
				if _, has := setup["inputAudioTranscription"]; has {
					setupMu.Lock()
					sawInputAudioTranscr = true
					setupMu.Unlock()
				}
				sendJSON(map[string]any{"setupComplete": map[string]any{}})
				continue
			}
			if ri, ok := msg["realtimeInput"].(map[string]any); ok {
				if _, hasEnd := ri["activityEnd"]; hasEnd {
					sendJSON(map[string]any{
						"serverContent": map[string]any{
							"inputTranscription": map[string]any{"text": "帮我看看这里怎么设置"},
						},
					})
					sendJSON(map[string]any{
						"serverContent": map[string]any{
							"outputTranscription": map[string]any{"text": "点击右上角设置即可。"},
							"turnComplete":        true,
						},
					})
				}
			}
		}
	}))
	defer srv.Close()

	pol, secrets := buildGeminiPolicy(t, true)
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

	if p.Capabilities().UserTranscriptCap != realtime.UserTranscriptStreamingPartial {
		t.Fatalf("expected Gemini UserTranscriptStreamingPartial capability, got %v", p.Capabilities().UserTranscriptCap)
	}

	if err := p.Connect(context.Background(), pol); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	setupMu.Lock()
	gotSetup := sawInputAudioTranscr
	setupMu.Unlock()
	if !gotSetup {
		t.Fatal("expected Gemini setup payload to include inputAudioTranscription")
	}

	if err := p.SubmitTurn(context.Background(), realtime.TurnInput{
		SessionID:  pol.SessionID(),
		Epoch:      1,
		TurnID:     "t-gem-ut-1",
		AudioPCM16: [][]byte{make([]byte, 640)},
	}); err != nil {
		t.Fatalf("SubmitTurn: %v", err)
	}

	var gotUserText, gotAssistantText string
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-p.Events():
			switch ev.Kind {
			case realtime.EventUserTranscript:
				gotUserText += ev.Text
			case realtime.EventTranscriptDelta:
				gotAssistantText += ev.Text
			case realtime.EventTurnComplete:
				goto verify
			}
		case <-deadline:
			t.Fatal("timed out waiting for Gemini turn complete")
		}
	}
verify:
	if !strings.Contains(gotUserText, "帮我看看这里怎么设置") {
		t.Fatalf("expected EventUserTranscript text, got %q", gotUserText)
	}
	if !strings.Contains(gotAssistantText, "点击右上角设置") {
		t.Fatalf("expected separate EventTranscriptDelta assistant text, got %q", gotAssistantText)
	}
	if strings.Contains(gotAssistantText, "帮我看看这里怎么设置") {
		t.Fatal("user transcription must never be mixed into assistant EventTranscriptDelta")
	}
}
