package grounding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
)

func makeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 240, G: 244, B: 250, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatalf("encode test jpeg: %v", err)
	}
	return buf.Bytes()
}

func TestOpenAICompatVLMResolverFormatsAndSecurity(t *testing.T) {
	frame := makeTestJPEG(t, 1280, 720)

	cases := []struct {
		name     string
		content  string
		wantX    float64
		wantY    float64
		wantErr  error
		wantConf float64
	}{
		{
			name:     "object_normalized_1000",
			content:  `{"found":true,"x":500,"y":250,"confidence":0.94}`,
			wantX:    640,
			wantY:    180,
			wantConf: 0.94,
		},
		{
			name:     "bare_array_point",
			content:  "```json\n[250, 500]\n```",
			wantX:    320,
			wantY:    360,
			wantConf: 0.85,
		},
		{
			name:     "object_point_2d_array",
			content:  `Here is the point: {"point_2d": [750, 500], "confidence": 0.88}`,
			wantX:    960,
			wantY:    360,
			wantConf: 0.88,
		},
		{
			name:     "object_bbox_2d_midpoint",
			content:  `{"bbox_2d": [200, 400, 400, 600]}`,
			wantX:    384, // 300/1000 * 1280
			wantY:    360, // 500/1000 * 720
			wantConf: 0.85,
		},
		{
			name:     "explicit_pixel_space",
			content:  `{"found":true,"x":1050,"y":610,"coord_space":"pixel","confidence":0.91}`,
			wantX:    1050,
			wantY:    610,
			wantConf: 0.91,
		},
		{
			name:    "not_found_fails_closed",
			content: `{"found":false}`,
			wantErr: ErrVLMTargetNotFound,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotAuth string
			var gotModel string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAuth = r.Header.Get("Authorization")
				var reqBody map[string]any
				_ = json.NewDecoder(r.Body).Decode(&reqBody)
				gotModel, _ = reqBody["model"].(string)
				resp := map[string]any{
					"choices": []map[string]any{
						{"message": map[string]any{"content": tc.content}},
					},
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(resp)
			}))
			defer srv.Close()

			res, err := NewOpenAICompatVLMResolver(OpenAICompatVLMOptions{
				Endpoint: srv.URL + "/v1",
				Model:    "Qwen/Qwen2.5-VL-7B-Instruct",
				Secret: func() ([]byte, error) {
					return []byte("sk-ground-secret-xyz"), nil
				},
			})
			if err != nil {
				t.Fatalf("NewOpenAICompatVLMResolver: %v", err)
			}
			pt, conf, err := res.Resolve(context.Background(), "Export button", frame)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected %v, got pt=%+v err=%v", tc.wantErr, pt, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Resolve failed: %v", err)
			}
			if gotAuth != "Bearer sk-ground-secret-xyz" || gotModel != "Qwen/Qwen2.5-VL-7B-Instruct" {
				t.Fatalf("unexpected auth/model: auth=%q model=%q", gotAuth, gotModel)
			}
			if pt.X != tc.wantX || pt.Y != tc.wantY || conf != tc.wantConf {
				t.Fatalf("got pt=%+v conf=%.2f want=(%.0f,%.0f) conf=%.2f", pt, conf, tc.wantX, tc.wantY, tc.wantConf)
			}
		})
	}
}

func TestOpenAICompatVLMResolverSecurityAndHybridIntegration(t *testing.T) {
	frame := makeTestJPEG(t, 1000, 500)

	// 1. Remote HTTP (non-loopback) is rejected at construction.
	if _, err := NewOpenAICompatVLMResolver(OpenAICompatVLMOptions{
		Endpoint: "http://api.siliconflow.cn/v1",
		Model:    "Qwen/Qwen2.5-VL-7B-Instruct",
	}); err == nil {
		t.Fatal("expected insecure remote HTTP grounding endpoint to be rejected")
	}

	// 2. Remote HTTPS with missing secret fails closed without network access.
	remoteRes, err := NewOpenAICompatVLMResolver(OpenAICompatVLMOptions{
		Endpoint: "https://api.siliconflow.cn/v1",
		Model:    "Qwen/Qwen2.5-VL-7B-Instruct",
		Secret:   func() ([]byte, error) { return nil, config.ErrSecretNotFound },
	})
	if err != nil {
		t.Fatalf("construct remote resolver: %v", err)
	}
	if _, _, err := remoteRes.Resolve(context.Background(), "Save", frame); !errors.Is(err, config.ErrSecretNotFound) {
		t.Fatalf("expected ErrSecretNotFound for remote endpoint without key, got %v", err)
	}

	// 3. Redirects are rejected fail-closed.
	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/steal", http.StatusFound)
	}))
	defer redirSrv.Close()
	redirRes, err := NewOpenAICompatVLMResolver(OpenAICompatVLMOptions{
		Endpoint: redirSrv.URL + "/v1",
		Model:    "local-vlm",
	})
	if err != nil {
		t.Fatalf("construct redirect resolver: %v", err)
	}
	if _, _, err := redirRes.Resolve(context.Background(), "Save", frame); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("expected redirect rejection, got %v", err)
	}

	// 4. Integration with ResolveTarget: ax_only NEVER calls VLM; ax_then_vlm invokes VLM and HitTest blocks sensitive targets.
	var calls atomic.Int32
	vlmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"found":true,"x":450,"y":220,"confidence":0.92}`}},
			},
		})
	}))
	defer vlmSrv.Close()
	liveVLM, err := NewOpenAICompatVLMResolver(OpenAICompatVLMOptions{
		Endpoint: vlmSrv.URL + "/v1",
		Model:    "local-vlm",
	})
	if err != nil {
		t.Fatalf("construct live loopback resolver: %v", err)
	}

	els := []Element{
		{ID: "pwd", Role: "SecureTextField", Name: "Password", Bounds: domain.Rect{X: 400, Y: 100, Width: 100, Height: 40}, Enabled: true, Sensitive: true},
	}
	// ax_only MUST NOT call HTTP VLM.
	if _, err := ResolveTarget(context.Background(), liveVLM, ResolveRequest{
		Mode:      ModeAXOnly,
		Target:    "Missing",
		Elements:  els,
		FrameJPEG: frame,
	}); !errors.Is(err, ErrAXTargetNotFound) || calls.Load() != 0 {
		t.Fatalf("ax_only must never call VLM: err=%v calls=%d", err, calls.Load())
	}

	// ax_then_vlm calls VLM -> point (450, 110) lands inside sensitive password field -> HitTest MUST fail closed!
	if _, err := ResolveTarget(context.Background(), liveVLM, ResolveRequest{
		Mode:      ModeAXThenVLM,
		Target:    "Login box",
		Elements:  els,
		FrameJPEG: frame,
	}); !errors.Is(err, ErrHitTestSensitiveTarget) || calls.Load() != 1 {
		t.Fatalf("expected HitTest ErrHitTestSensitiveTarget after 1 VLM call, got err=%v calls=%d", err, calls.Load())
	}
}
