package config

import (
	"errors"
	"slices"
	"testing"
)

func TestV025OpenAIAndCustomProviderValidation(t *testing.T) {
	// 1. OpenAI Realtime official endpoint & secret allowlist.
	cfg := DefaultConfig()
	cfg.Provider.Active = ProviderOpenAI
	cfg.Provider.OpenAIModel = "gpt-realtime"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("OpenAI config validate failed: %v", err)
	}
	if cfg.Provider.ActiveSecretKey() != SecretKeyOpenAIAPIKey || !SecretKeyOpenAIAPIKey.Valid() {
		t.Fatalf("unexpected OpenAI secret key: %q", cfg.Provider.ActiveSecretKey())
	}
	ep, err := ResolveVerifiedEndpoint(cfg.Provider)
	if err != nil || ep != EndpointOpenAIRealtime {
		t.Fatalf("OpenAI endpoint mismatch: got (%q, %v) want %q", ep, err, EndpointOpenAIRealtime)
	}

	// 2. Custom HTTPS endpoint + Anthropic protocol.
	cfgC := DefaultConfig()
	cfgC.Provider.Active = ProviderCustom
	cfgC.Provider.CustomProtocol = CustomProtocolAnthropic
	cfgC.Provider.CustomBaseURL = "https://api.anthropic.com/v1/"
	cfgC.Provider.CustomModel = "claude-sonnet-4-6"
	if err := cfgC.Validate(); err != nil {
		t.Fatalf("Custom HTTPS config validate failed: %v", err)
	}
	epC, err := ResolveVerifiedEndpoint(cfgC.Provider)
	if err != nil || epC != "https://api.anthropic.com/v1" {
		t.Fatalf("Custom endpoint normalize failed: got (%q, %v)", epC, err)
	}

	// 3. Local Ollama / LM Studio loopback plain http:// allowed.
	for _, okURL := range []string{
		"http://127.0.0.1:11434/v1",
		"http://localhost:1234/v1",
		"http://[::1]:11434/v1",
		"https://openrouter.ai/api/v1",
	} {
		if _, err := VerifyCustomHTTPEndpoint(okURL); err != nil {
			t.Fatalf("VerifyCustomHTTPEndpoint(%q) should succeed, got %v", okURL, err)
		}
	}

	// 4. Reject insecure remote http://, userinfo, query smuggling, fragments, or control chars.
	for _, badURL := range []string{
		"",
		"http://api.openai.com/v1",
		"http://192.168.1.50:11434/v1",
		"https://user:pass@api.openai.com/v1",
		"https://api.openai.com/v1?api_key=leak",
		"https://api.openai.com/v1#frag",
		"ftp://api.openai.com/v1",
		"https://api.openai.com/v1\r\nX-Injected: 1",
	} {
		if _, err := VerifyCustomHTTPEndpoint(badURL); !errors.Is(err, ErrDisallowedEndpoint) {
			t.Fatalf("VerifyCustomHTTPEndpoint(%q) must fail with ErrDisallowedEndpoint, got %v", badURL, err)
		}
	}

	// 5. SessionPolicy tracks CustomProtocol changes in RequiresReauthorization & PolicyHash.
	pol1, err := BuildSessionPolicy(SessionPolicyInput{
		Config:          cfgC,
		SessionID:       "s1",
		Epoch:           1,
		PinnedDisplayID: "d1",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy pol1: %v", err)
	}
	cfgC2 := cfgC.Clone()
	cfgC2.Provider.CustomProtocol = CustomProtocolOpenAI
	pol2, err := BuildSessionPolicy(SessionPolicyInput{
		Config:          cfgC2,
		SessionID:       "s1",
		Epoch:           1,
		PinnedDisplayID: "d1",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy pol2: %v", err)
	}
	if need, diffs := pol1.RequiresReauthorization(pol2); !need || !slices.Contains(diffs, "custom_protocol") {
		t.Fatalf("expected custom_protocol reauth diff, got need=%v diffs=%v", need, diffs)
	}
	if pol1.PolicyHash() == pol2.PolicyHash() {
		t.Fatal("PolicyHash must change when custom_protocol changes")
	}

	// 6. All 8 languages + "system" validate cleanly; legacy config.json without new fields loads cleanly.
	for _, lang := range []string{"system", "zh", "zh-CN", "en", "zh-TW", "ja", "de", "ko", "es", "fr"} {
		c := DefaultConfig()
		c.UI.Language = lang
		if err := c.Validate(); err != nil {
			t.Fatalf("expected language %q valid, got %v", lang, err)
		}
	}
	legacyJSON := `{"schema_version":1,"provider":{"active":"qwen","qwen_region":"cn","qwen_model":"qwen3.8-omni-flash-realtime","gemini_model":"gemini-4-live"},"ui":{"language":"zh","theme":"light"}}`
	parsed, err := ParseStrictJSON([]byte(legacyJSON))
	if err != nil {
		t.Fatalf("legacy config.json must parse cleanly: %v", err)
	}
	if parsed.Provider.OpenAIModel != DefaultOpenAIModel || parsed.Provider.CustomBaseURL != DefaultCustomBaseURL {
		t.Fatalf("expected default openai/custom fields populated on legacy JSON, got %+v", parsed.Provider)
	}

	// 7. L1 Decision Model & L3 General Planner LLM validation, secret keys & SessionPolicy freeze.
	for _, sk := range []SecretKey{
		SecretKeyDecisionGeminiAPIKey,
		SecretKeyDecisionClefAPIKey,
		SecretKeyDecisionCustomAPIKey,
		SecretKeyPlannerAPIKey,
	} {
		if !sk.Valid() {
			t.Fatalf("expected secret key %q in allowlist", sk)
		}
	}

	cfgDP := DefaultConfig()
	cfgDP.Decision.Strategy = DecisionStrategyHybrid
	cfgDP.Decision.Backend = DecisionBackendClef
	cfgDP.Decision.ClefAccountID = "d21ea03ded5500cc6d6bb84f8f27b7d0"
	cfgDP.Decision.ClefModel = "@cf/cloudflare/clef-2"
	cfgDP.Planner.Enabled = true
	cfgDP.Planner.Protocol = CustomProtocolOpenAI
	cfgDP.Planner.BaseURL = "https://api.deepseek.com/v1"
	cfgDP.Planner.Model = "deepseek-v4-pro"
	if err := cfgDP.Validate(); err != nil {
		t.Fatalf("valid decision+planner config failed: %v", err)
	}

	// Reject non-32-hex Clef Account ID (Astra R10), empty Account ID when Clef active, malformed/traversal Clef model, and non-loopback HTTP planner URL.
	for _, badID := range []string{"../evil", "acct_12345", "", "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"} {
		badClef := cfgDP.Clone()
		badClef.Decision.ClefAccountID = badID
		if err := badClef.Validate(); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("R10: expected ErrInvalidConfig for clef_account_id=%q, got %v", badID, err)
		}
	}
	for _, badM := range []string{"../evil/model", "not-a-cf-model", "@cf/cloudflare/bad?x=1", "@cf/../escape"} {
		badClefModel := cfgDP.Clone()
		badClefModel.Decision.ClefModel = badM
		if err := badClefModel.Validate(); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("R10: expected ErrInvalidConfig for disallowed clef_model=%q, got %v", badM, err)
		}
	}
	// Custom Workers AI models (@cf/<org>/<model>) are permitted.
	customClef := cfgDP.Clone()
	customClef.Decision.ClefModel = "@cf/meta/llama-3.3-70b-instruct-fp8-fast"
	if err := customClef.Validate(); err != nil {
		t.Fatalf("expected custom Workers AI model valid, got %v", err)
	}
	badPlan := cfgDP.Clone()
	badPlan.Planner.BaseURL = "http://api.deepseek.com/v1"
	if err := badPlan.Validate(); !errors.Is(err, ErrDisallowedEndpoint) {
		t.Fatalf("expected ErrDisallowedEndpoint for remote http planner, got %v", err)
	}

	// R12: BCP-47 full script tags accepted consistently across config and UI layers.
	for _, bcp := range []string{"zh-Hant-TW", "zh-Hans-CN", "zh-HK", "en-AU", "fr-CA", "es-AR"} {
		c := DefaultConfig()
		c.UI.Language = bcp
		if err := c.Validate(); err != nil {
			t.Fatalf("R12: expected BCP-47 language %q valid in config.Validate, got %v", bcp, err)
		}
	}
	badLang := DefaultConfig()
	badLang.UI.Language = "pt-BR"
	if err := badLang.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("R12: expected unsupported language pt-BR rejected, got %v", err)
	}

	// SessionPolicy detects decision_model and planner_model changes cleanly.
	polDP1, err := BuildSessionPolicy(SessionPolicyInput{Config: cfgDP, SessionID: "s-dp", Epoch: 1, PinnedDisplayID: "d1"})
	if err != nil {
		t.Fatalf("BuildSessionPolicy polDP1: %v", err)
	}
	cfgDP2 := cfgDP.Clone()
	cfgDP2.Decision.Backend = DecisionBackendGemini
	cfgDP2.Planner.Model = "deepseek-flash"
	polDP2, err := BuildSessionPolicy(SessionPolicyInput{Config: cfgDP2, SessionID: "s-dp", Epoch: 1, PinnedDisplayID: "d1"})
	if err != nil {
		t.Fatalf("BuildSessionPolicy polDP2: %v", err)
	}
	need, diffs := polDP1.RequiresReauthorization(polDP2)
	if !need || !slices.Contains(diffs, "decision_model") || !slices.Contains(diffs, "planner_model") {
		t.Fatalf("expected decision_model & planner_model reauth diffs, got need=%v diffs=%v", need, diffs)
	}
}
