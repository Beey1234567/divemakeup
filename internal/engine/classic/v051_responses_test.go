package classic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/web-casa/divemakeup/internal/domain"
)

func TestV051Batch3ClassicOpenAIResponsesPlanner(t *testing.T) {
	var mu sync.Mutex
	var gotBody map[string]any
	var respJSON string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotBody = body
		out := respJSON
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(out))
	}))
	defer srv.Close()

	planner, err := NewOpenAIResponsesPlanner(OpenAICompatConfig{
		Endpoint:   srv.URL + "/v1/responses",
		Model:      "gpt-5.2",
		SendImage:  true,
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewOpenAIResponsesPlanner: %v", err)
	}
	defer planner.Close()

	// 1. Valid completed action response with mandatory store=false.
	mu.Lock()
	respJSON = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"done\":false,\"summary\":\"click save\",\"action\":{\"kind\":\"click\",\"x\":100,\"y\":200}}"}]}]}`
	mu.Unlock()

	dec, err := planner.Plan(context.Background(), PlanRequest{
		TaskID:  "task-1",
		Prompt:  "Click save",
		StepSeq: 1,
		Observation: domain.ObservationSnapshot{
			EncodedJPEG: []byte{0xff, 0xd8, 0xff, 0xd9},
			ActiveWindow: domain.WindowIdentity{
				WindowID: "win-1",
				AppID:    "notes",
				Title:    "Notes",
			},
		},
	})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if dec.Action == nil || dec.Action.Kind != domain.ActionClick || dec.Action.TargetPoint.X != 100 {
		t.Fatalf("unexpected plan decision: %+v", dec)
	}
	mu.Lock()
	if storeVal, ok := gotBody["store"].(bool); !ok || storeVal != false {
		t.Fatalf("expected mandatory store=false, got %#v", gotBody["store"])
	}
	mu.Unlock()

	// 2. Incomplete status rejected fail-closed.
	mu.Lock()
	respJSON = `{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"{\"done\":true}"}]}]}`
	mu.Unlock()
	if _, err := planner.Plan(context.Background(), PlanRequest{TaskID: "task-2", Prompt: "Click save"}); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("expected incomplete error, got %v", err)
	}

	// 3. Refusal part surfaces Refused=true without submitting any OS action.
	mu.Lock()
	respJSON = `{"status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"unsafe"}]}]}`
	mu.Unlock()
	decRef, err := planner.Plan(context.Background(), PlanRequest{TaskID: "task-3", Prompt: "Click save"})
	if err != nil || !decRef.Refused || decRef.Action != nil {
		t.Fatalf("expected Refused=true with nil action, got dec=%+v err=%v", decRef, err)
	}
}
