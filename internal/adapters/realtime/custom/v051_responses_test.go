package custom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

type v051StaticSecrets map[config.SecretKey][]byte

func (s v051StaticSecrets) Get(k config.SecretKey) ([]byte, error) {
	if v, ok := s[k]; ok {
		return append([]byte(nil), v...), nil
	}
	return nil, config.ErrSecretNotFound
}

func (s v051StaticSecrets) Has(k config.SecretKey) (bool, error) {
	_, ok := s[k]
	return ok, nil
}

func TestV051Batch3CustomOpenAIResponsesProtocolAndStoreFalse(t *testing.T) {
	var mu sync.Mutex
	var gotPath string
	var gotBody map[string]any
	var respPayload string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotPath = r.URL.Path
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotBody = body
		payload := respPayload
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderCustom
	cfg.Provider.CustomProtocol = config.CustomProtocolOpenAIResponses
	cfg.Provider.CustomBaseURL = srv.URL + "/v1"
	cfg.Provider.CustomModel = "gpt-5.2"
	cfg.Share.DefaultShareMode = domain.ShareDisabled
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate: %v", err)
	}

	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		SessionID: "sess-resp",
		Epoch:     1,
		Config:    cfg,
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy: %v", err)
	}
	if pol.CustomProtocol() != config.CustomProtocolOpenAIResponses {
		t.Fatalf("expected openai_responses in frozen policy, got %q", pol.CustomProtocol())
	}

	prov, err := NewProvider(Options{
		Secrets: v051StaticSecrets{},
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	if err := prov.Connect(context.Background(), pol); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer prov.Close()

	// 1. Completed responses API reply with store:false, input_text + input_image.
	mu.Lock()
	respPayload = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Click Save on the top right."}]}],"usage":{"input_tokens":42,"output_tokens":9}}`
	mu.Unlock()

	err = prov.SubmitTurn(context.Background(), realtime.TurnInput{
		SessionID: "sess-resp",
		Epoch:     1,
		TurnID:    "t1",
		Text:      "Where is Save?",
		Observation: &domain.ObservationSnapshot{
			ObservationID: "obs-1",
			EncodedJPEG:   []byte{0xff, 0xd8, 0xff, 0xd9},
			Layout:        domain.CompositionLayout{EncodedSize: domain.Size{Width: 1280, Height: 720}},
		},
	})
	if err != nil {
		t.Fatalf("SubmitTurn: %v", err)
	}

	var gotText string
	var gotUsage *realtime.UsageDelta
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-prov.Events():
			switch ev.Kind {
			case realtime.EventTranscriptDone:
				gotText = ev.Text
			case realtime.EventUsage:
				gotUsage = ev.Usage
			case realtime.EventError:
				t.Fatalf("unexpected error event: %v", ev.Err)
			case realtime.EventTurnComplete:
				goto done1
			}
		case <-deadline:
			t.Fatal("timed out waiting for openai_responses turn completion")
		}
	}
done1:
	if gotText != "Click Save on the top right." {
		t.Fatalf("unexpected reply text: %q", gotText)
	}
	if gotUsage == nil || gotUsage.InputTokens != 42 || gotUsage.OutputTokens != 9 {
		t.Fatalf("unexpected usage: %+v", gotUsage)
	}
	mu.Lock()
	if gotPath != "/v1/responses" {
		t.Fatalf("expected POST /v1/responses, got %q", gotPath)
	}
	if storeVal, ok := gotBody["store"].(bool); !ok || storeVal != false {
		t.Fatalf("expected mandatory store=false, got %#v", gotBody["store"])
	}
	if _, ok := gotBody["max_output_tokens"]; !ok {
		t.Fatalf("expected max_output_tokens in responses request")
	}
	mu.Unlock()

	// 2. Incomplete status MUST fail closed with EventError.
	mu.Lock()
	respPayload = `{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"truncated"}]}]}`
	mu.Unlock()
	if err := prov.SubmitTurn(context.Background(), realtime.TurnInput{SessionID: "sess-resp", Epoch: 2, TurnID: "t2", Text: "hi"}); err != nil {
		t.Fatalf("SubmitTurn incomplete: %v", err)
	}
	ev := waitForEventKind(t, prov.Events(), realtime.EventError)
	if !strings.Contains(ev.Err.Error(), "incomplete") {
		t.Fatalf("expected incomplete error, got %v", ev.Err)
	}

	// 3. Refusal content part MUST fail closed with EventError.
	mu.Lock()
	respPayload = `{"status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"cannot help"}]}]}`
	mu.Unlock()
	if err := prov.SubmitTurn(context.Background(), realtime.TurnInput{SessionID: "sess-resp", Epoch: 3, TurnID: "t3", Text: "hi"}); err != nil {
		t.Fatalf("SubmitTurn refusal: %v", err)
	}
	ev = waitForEventKind(t, prov.Events(), realtime.EventError)
	if !strings.Contains(ev.Err.Error(), "refused") {
		t.Fatalf("expected refusal error, got %v", ev.Err)
	}

	// 4. ProbeConnection fallback hits /v1/responses with store=false when /models returns 404.
	probeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/responses") {
			t.Errorf("expected probe fallback /responses, got %q", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		if sv, ok := b["store"].(bool); !ok || sv != false {
			t.Errorf("expected probe store=false, got %#v", b["store"])
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"completed"}`))
	}))
	defer probeSrv.Close()

	if _, err := ProbeConnection(context.Background(), config.CustomProtocolOpenAIResponses, probeSrv.URL+"/v1", "gpt-5.2", nil); err != nil {
		t.Fatalf("ProbeConnection openai_responses: %v", err)
	}
}

func waitForEventKind(t *testing.T, ch <-chan realtime.Event, want realtime.EventKind) realtime.Event {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Kind == want {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for event kind %s", want)
		}
	}
}
