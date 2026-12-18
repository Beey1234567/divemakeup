package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/engine/classic"
)

func TestResolveClassicPlannerFromPersistedL3PlannerConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	store, err := config.NewStore(cfgPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := config.DefaultConfig()
	cfg.Planner.Enabled = true
	cfg.Planner.Protocol = config.CustomProtocolOpenAI
	cfg.Planner.BaseURL = "https://api.deepseek.com/v1"
	cfg.Planner.Model = "deepseek-v4-pro"
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	secrets := config.NewMemorySecretStore()
	if err := secrets.Set(config.SecretKeyPlannerAPIKey, []byte("sk-deepseek-planner-key")); err != nil {
		t.Fatalf("Set planner key: %v", err)
	}

	res, _, err := resolveClassicPlannerSettings(classicPlannerResolveOpts{
		ConfigPath: cfgPath,
		Secrets:    secrets,
	})
	if err != nil {
		t.Fatalf("resolveClassicPlannerSettings: %v", err)
	}
	defer config.ZeroBytes(res.APIKey)

	if res.Source != "config.planner" {
		t.Fatalf("expected source config.planner, got %q", res.Source)
	}
	if res.Endpoint != "https://api.deepseek.com/v1/chat/completions" {
		t.Fatalf("expected normalized /chat/completions endpoint, got %q", res.Endpoint)
	}
	if res.Model != "deepseek-v4-pro" || string(res.APIKey) != "sk-deepseek-planner-key" {
		t.Fatalf("unexpected planner resolution: model=%q keyLen=%d", res.Model, len(res.APIKey))
	}
}

func TestResolveClassicPlannerReusesCustomPrimaryWhenDisabled(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	store, _ := config.NewStore(cfgPath)
	cfg := config.DefaultConfig()
	cfg.Planner.Enabled = false
	cfg.Provider.Active = config.ProviderCustom
	cfg.Provider.CustomProtocol = config.CustomProtocolAnthropic
	cfg.Provider.CustomBaseURL = "https://api.anthropic.com/v1"
	cfg.Provider.CustomModel = "claude-sonnet-5-5"
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	secrets := config.NewMemorySecretStore()
	_ = secrets.Set(config.SecretKeyCustomAPIKey, []byte("sk-ant-primary"))

	res, _, err := resolveClassicPlannerSettings(classicPlannerResolveOpts{
		ConfigPath: cfgPath,
		Secrets:    secrets,
	})
	if err != nil {
		t.Fatalf("resolveClassicPlannerSettings fallback: %v", err)
	}
	defer config.ZeroBytes(res.APIKey)

	if res.Source != "config.provider.custom" || res.Protocol != config.CustomProtocolAnthropic {
		t.Fatalf("expected custom primary fallback, got source=%q proto=%q", res.Source, res.Protocol)
	}
	if res.Endpoint != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("expected /messages endpoint, got %q", res.Endpoint)
	}
	if string(res.APIKey) != "sk-ant-primary" {
		t.Fatal("expected custom primary API key from keychain")
	}
}

func TestResolveClassicPlannerLoopbackAllowsEmptyKeyAndRemoteFailsClosed(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	store, _ := config.NewStore(cfgPath)

	// 1. Loopback Ollama with empty key MUST succeed.
	cfg := config.DefaultConfig()
	cfg.Planner.Enabled = true
	cfg.Planner.BaseURL = "http://127.0.0.1:11434/v1"
	cfg.Planner.Model = "qwen2.5:14b"
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save loopback: %v", err)
	}
	res, _, err := resolveClassicPlannerSettings(classicPlannerResolveOpts{
		ConfigPath: cfgPath,
		Secrets:    config.NewMemorySecretStore(),
	})
	if err != nil {
		t.Fatalf("loopback empty key should succeed: %v", err)
	}
	if len(res.APIKey) != 0 || res.Endpoint != "http://127.0.0.1:11434/v1/chat/completions" {
		t.Fatalf("unexpected loopback resolution: %+v", res)
	}

	// 2. Remote HTTPS without key MUST fail closed.
	cfg.Planner.BaseURL = "https://api.openai.com/v1"
	cfg.Planner.Model = "gpt-5.4"
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save remote: %v", err)
	}
	if _, _, err := resolveClassicPlannerSettings(classicPlannerResolveOpts{
		ConfigPath: cfgPath,
		Secrets:    config.NewMemorySecretStore(),
	}); err == nil || !strings.Contains(err.Error(), "API key missing") {
		t.Fatalf("expected missing API key error for remote planner, got %v", err)
	}

	// 3. P2-3: Loopback Anthropic planner with empty key MUST succeed in both resolver and constructor.
	cfg.Planner.Enabled = true
	cfg.Planner.Protocol = config.CustomProtocolAnthropic
	cfg.Planner.BaseURL = "http://127.0.0.1:8080/v1"
	cfg.Planner.Model = "claude-local-proxy"
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save loopback anthropic: %v", err)
	}
	antRes, _, err := resolveClassicPlannerSettings(classicPlannerResolveOpts{
		ConfigPath: cfgPath,
		Secrets:    config.NewMemorySecretStore(),
	})
	if err != nil {
		t.Fatalf("P2-3: loopback anthropic resolver failed: %v", err)
	}
	ap, err := classic.NewAnthropicCompatPlanner(classic.AnthropicCompatConfig{
		Endpoint:    antRes.Endpoint,
		Model:       antRes.Model,
		APIKeyBytes: antRes.APIKey,
	})
	if err != nil {
		t.Fatalf("P2-3: NewAnthropicCompatPlanner must allow empty key on loopback: %v", err)
	}
	ap.Close()

	// 4. P2-4: Explicit missing OR corrupt -config file MUST fail closed (never silently fallback).
	if _, _, err := resolveClassicPlannerSettings(classicPlannerResolveOpts{
		ConfigPath:   filepath.Join(dir, "does-not-exist.json"),
		FlagEndpoint: "http://127.0.0.1:11434/v1",
		FlagModel:    "llama3",
	}); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("P2-4: expected fail-closed error for missing explicit -config, got %v", err)
	}
	corruptPath := filepath.Join(dir, "corrupt.json")
	_ = os.WriteFile(corruptPath, []byte(`{not valid json`), 0o600)
	if _, _, err := resolveClassicPlannerSettings(classicPlannerResolveOpts{
		ConfigPath:   corruptPath,
		FlagEndpoint: "http://127.0.0.1:11434/v1",
		FlagModel:    "llama3",
	}); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("P2-4: expected fail-closed error for corrupt -config, got %v", err)
	}
}

func TestBuildRuntimeVLMGrounderWiringAndLocalAuth(t *testing.T) {
	// 1. Disabled or ax_only MUST return nil VLMResolver (zero image uploads).
	if got := buildRuntimeVLMGrounder(config.GroundingConfig{Enabled: false, Mode: config.GroundingModeVLMOnly}, config.NewMemorySecretStore()); got != nil {
		t.Fatalf("disabled grounding must return nil resolver")
	}
	if got := buildRuntimeVLMGrounder(config.GroundingConfig{Enabled: true, Mode: config.GroundingModeAXOnly}, config.NewMemorySecretStore()); got != nil {
		t.Fatalf("ax_only grounding must return nil resolver")
	}

	// 2. Enabled grounding wires SecretKeyGroundingAPIKey (and managed local token override on matching loopback port).
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"found":true,"x":500,"y":500,"confidence":0.9}`}},
			},
		})
	}))
	defer srv.Close()

	var jpegBuf bytes.Buffer
	_ = jpeg.Encode(&jpegBuf, image.NewRGBA(image.Rect(0, 0, 1000, 500)), nil)

	secrets := config.NewMemorySecretStore()
	_ = secrets.Set(config.SecretKeyGroundingAPIKey, []byte("sk-ground-dedicated"))

	res := buildRuntimeVLMGrounder(config.GroundingConfig{
		Enabled: true,
		Mode:    config.GroundingModeAXThenVLM,
		BaseURL: srv.URL + "/v1",
		Model:   "Qwen/Qwen2.5-VL-7B-Instruct",
	}, secrets)
	if res == nil {
		t.Fatal("expected non-nil VLMResolver when grounding is enabled")
	}
	pt, conf, err := res.Resolve(context.Background(), "Save button", jpegBuf.Bytes())
	if err != nil || pt.X != 500 || pt.Y != 250 || conf != 0.9 || gotAuth != "Bearer sk-ground-dedicated" {
		t.Fatalf("unexpected grounding resolve: pt=%+v conf=%.2f auth=%q err=%v", pt, conf, gotAuth, err)
	}

	// 3. When a managed local token file matches the loopback port, it takes precedence over stale keys.
	parts := strings.Split(srv.Listener.Addr().String(), ":")
	port, _ := strconv.Atoi(parts[len(parts)-1])
	tokPath := filepath.Join(t.TempDir(), "runtime.token")
	if err := config.WriteManagedLocalTokenFile(tokPath, port, "dive-local-ephemeral-999"); err != nil {
		t.Fatalf("WriteManagedLocalTokenFile: %v", err)
	}
	t.Setenv(config.LocalLLMTokenFileEnv, tokPath)
	pt, _, err = res.Resolve(context.Background(), "Save button", jpegBuf.Bytes())
	if err != nil || pt.X != 500 || gotAuth != "Bearer dive-local-ephemeral-999" {
		t.Fatalf("expected managed local token precedence on matching port, auth=%q err=%v", gotAuth, err)
	}
}
