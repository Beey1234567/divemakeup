package config

import (
	"bytes"
	"errors"
	"net/url"
	"slices"
	"strings"
	"sync"
)

// MaxSecretSize matches MyGo / Windows Credential Manager cross-platform secret size ceiling.
const MaxSecretSize = 2560

// SecretKey restricts OS credential store reads/writes to explicitly allowlisted logical slots.
type SecretKey string

const (
	SecretKeyQwenAPIKey           SecretKey = "provider.qwen.api_key"
	SecretKeyGeminiAPIKey         SecretKey = "provider.gemini.api_key"
	SecretKeyOpenAIAPIKey         SecretKey = "provider.openai.api_key"
	SecretKeyDeepSeekAPIKey       SecretKey = "provider.deepseek.api_key"
	SecretKeyAnthropicAPIKey      SecretKey = "provider.anthropic.api_key"
	SecretKeyOpenRouterAPIKey     SecretKey = "provider.openrouter.api_key"
	SecretKeyGroqAPIKey           SecretKey = "provider.groq.api_key"
	SecretKeySiliconFlowAPIKey    SecretKey = "provider.siliconflow.api_key"
	SecretKeyCustomAPIKey         SecretKey = "provider.custom.api_key"
	SecretKeyDecisionGeminiAPIKey SecretKey = "decision.gemini.api_key"
	SecretKeyDecisionClefAPIKey   SecretKey = "decision.clef.api_key"
	SecretKeyDecisionCustomAPIKey SecretKey = "decision.custom.api_key"
	SecretKeyDecisionOpenAIAPIKey SecretKey = "decision.openai.api_key"
	SecretKeyDecisionJevAPIKey    SecretKey = "decision.jev.api_key"
	SecretKeyGroundingAPIKey      SecretKey = "grounding.api_key"
	SecretKeySTTAPIKey            SecretKey = "speech.stt.api_key"
	SecretKeyTTSAPIKey            SecretKey = "speech.tts.api_key"
	SecretKeyPlannerAPIKey        SecretKey = "planner.api_key"
	SecretKeyGeminiResumeHandle   SecretKey = "session.gemini.resume_handle"
)

// Valid reports whether k belongs to the explicit secret-key allowlist.
func (k SecretKey) Valid() bool {
	switch k {
	case SecretKeyQwenAPIKey,
		SecretKeyGeminiAPIKey,
		SecretKeyOpenAIAPIKey,
		SecretKeyDeepSeekAPIKey,
		SecretKeyAnthropicAPIKey,
		SecretKeyOpenRouterAPIKey,
		SecretKeyGroqAPIKey,
		SecretKeySiliconFlowAPIKey,
		SecretKeyCustomAPIKey,
		SecretKeyDecisionGeminiAPIKey,
		SecretKeyDecisionClefAPIKey,
		SecretKeyDecisionCustomAPIKey,
		SecretKeyDecisionOpenAIAPIKey,
		SecretKeyDecisionJevAPIKey,
		SecretKeyGroundingAPIKey,
		SecretKeySTTAPIKey,
		SecretKeyTTSAPIKey,
		SecretKeyPlannerAPIKey,
		SecretKeyGeminiResumeHandle:
		return true
	default:
		return false
	}
}

// ValidateSecretKey rejects any unknown or empty secret key.
func ValidateSecretKey(k SecretKey) error {
	if !k.Valid() {
		return ErrInvalidSecretKey
	}
	return nil
}

// SecretReader provides read-only credential access for runtime, Tutor engine, and cloud
// provider adapters so runtime paths can never overwrite or delete user credentials.
type SecretReader interface {
	Get(key SecretKey) ([]byte, error)
	Has(key SecretKey) (bool, error)
}

// SecretStore extends SecretReader with Set/Delete strictly for explicit user Settings
// and Onboarding credential provisioning while keeping internal/config 100% Zero-MyGo.
// Implementations MUST NEVER include raw secret bytes in returned error messages.
type SecretStore interface {
	SecretReader
	Set(key SecretKey, value []byte) error
	Delete(key SecretKey) error
}

// ZeroBytes overwrites a mutable byte slice in place to reduce secret lifetime in memory.
func ZeroBytes(b []byte) {
	clear(b)
}

// MemorySecretStore is an in-memory lock-protected SecretStore for deterministic tests
// and ephemeral headless/offline runs where no OS keyring is present.
type MemorySecretStore struct {
	mu      sync.RWMutex
	secrets map[SecretKey][]byte
}

// NewMemorySecretStore creates an empty in-memory SecretStore.
func NewMemorySecretStore() *MemorySecretStore {
	return &MemorySecretStore{
		secrets: make(map[SecretKey][]byte),
	}
}

func (m *MemorySecretStore) Get(key SecretKey) ([]byte, error) {
	if err := ValidateSecretKey(key); err != nil {
		return nil, err
	}
	m.mu.RLock()
	v, ok := m.secrets[key]
	if !ok {
		m.mu.RUnlock()
		return nil, ErrSecretNotFound
	}
	// Clone strictly INSIDE RLock so concurrent Set/Delete calling ZeroBytes(prev) cannot race.
	cp := bytes.Clone(v)
	m.mu.RUnlock()
	return cp, nil
}

func (m *MemorySecretStore) Set(key SecretKey, value []byte) error {
	if err := ValidateSecretKey(key); err != nil {
		return err
	}
	if len(value) == 0 {
		return m.Delete(key)
	}
	if len(value) > MaxSecretSize {
		return ErrSecretTooLarge
	}
	cp := slices.Clone(value)
	m.mu.Lock()
	if prev, ok := m.secrets[key]; ok {
		ZeroBytes(prev)
	}
	m.secrets[key] = cp
	m.mu.Unlock()
	return nil
}

func (m *MemorySecretStore) Delete(key SecretKey) error {
	if err := ValidateSecretKey(key); err != nil {
		return err
	}
	m.mu.Lock()
	if prev, ok := m.secrets[key]; ok {
		ZeroBytes(prev)
		delete(m.secrets, key)
	}
	m.mu.Unlock()
	return nil
}

func (m *MemorySecretStore) Has(key SecretKey) (bool, error) {
	if err := ValidateSecretKey(key); err != nil {
		return false, err
	}
	m.mu.RLock()
	_, ok := m.secrets[key]
	m.mu.RUnlock()
	return ok, nil
}

// IsSecretMissing reports whether err represents a missing credential rather than an OS failure.
func IsSecretMissing(err error) bool {
	return errors.Is(err, ErrSecretNotFound)
}

// VendorFallbackSecretKeyForURL returns the primary vendor SecretKey ONLY when rawURL is a strict
// canonical HTTPS origin (no userinfo, no non-443 explicit port, no trailing dot, no query/fragment)
// on that vendor's exact official host. Any HTTP, loopback, custom, or third-party host returns ""
// fail-closed so vendor keys can never be sent to an unrelated domain.
func VendorFallbackSecretKeyForURL(rawURL string) SecretKey {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "https") {
		return ""
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	if port := u.Port(); port != "" && port != "443" {
		return ""
	}
	rawHost := u.Hostname()
	if rawHost == "" || strings.HasSuffix(rawHost, ".") {
		return ""
	}
	switch strings.ToLower(rawHost) {
	case "api.openai.com":
		return SecretKeyOpenAIAPIKey
	case "generativelanguage.googleapis.com":
		return SecretKeyGeminiAPIKey
	case "dashscope.aliyuncs.com", "dashscope-intl.aliyuncs.com":
		return SecretKeyQwenAPIKey
	case "api.deepseek.com":
		return SecretKeyDeepSeekAPIKey
	case "api.anthropic.com":
		return SecretKeyAnthropicAPIKey
	case "openrouter.ai":
		return SecretKeyOpenRouterAPIKey
	case "api.groq.com":
		return SecretKeyGroqAPIKey
	case "api.siliconflow.cn", "api.siliconflow.com":
		return SecretKeySiliconFlowAPIKey
	default:
		return ""
	}
}

// FallbackSecretKeyForDecision returns the single authoritative fallback vendor SecretKey allowed
// for the configured L1 Decision backend and endpoint origin ("" when only a dedicated key or no key
// is permitted). Enforces exact official HTTPS origin for OpenAI/Structured/Jev endpoints.
func FallbackSecretKeyForDecision(d DecisionConfig) SecretKey {
	switch d.EffectiveBackend() {
	case DecisionBackendGemini:
		return SecretKeyGeminiAPIKey
	case DecisionBackendOpenAI:
		u := strings.TrimSpace(d.OpenAIURL)
		if u == "" {
			u = DefaultDecisionOpenAIURL
		}
		if VendorFallbackSecretKeyForURL(u) == SecretKeyOpenAIAPIKey {
			return SecretKeyOpenAIAPIKey
		}
		return ""
	case DecisionBackendStructured:
		u := strings.TrimSpace(d.StructuredURL)
		if u == "" {
			u = DefaultDecisionStructuredURL
		}
		return VendorFallbackSecretKeyForURL(u)
	case DecisionBackendJev:
		u := strings.TrimSpace(d.JevURL)
		if u == "" {
			u = DefaultDecisionJevURL
		}
		return VendorFallbackSecretKeyForURL(u)
	default:
		return ""
	}
}

// FallbackSecretKeyForPlanner returns the verified vendor fallback key for Planner.BaseURL (or "").
func FallbackSecretKeyForPlanner(p PlannerConfig) SecretKey {
	u := strings.TrimSpace(p.BaseURL)
	if u == "" {
		u = DefaultPlannerBaseURL
	}
	return VendorFallbackSecretKeyForURL(u)
}

// FallbackSecretKeyForCustomPrimary returns the verified vendor fallback key for Provider.CustomBaseURL (or "").
func FallbackSecretKeyForCustomPrimary(p ProviderConfig) SecretKey {
	u := strings.TrimSpace(p.CustomBaseURL)
	if u == "" {
		u = DefaultCustomBaseURL
	}
	return VendorFallbackSecretKeyForURL(u)
}

// FallbackSecretKeyForSpeechSTT returns the verified vendor fallback key for Speech.STTBaseURL (or "").
func FallbackSecretKeyForSpeechSTT(s SpeechConfig) SecretKey {
	return VendorFallbackSecretKeyForURL(s.STTBaseURL)
}

// FallbackSecretKeyForSpeechTTS returns the verified vendor fallback key for Speech.TTSBaseURL (or "").
func FallbackSecretKeyForSpeechTTS(s SpeechConfig) SecretKey {
	return VendorFallbackSecretKeyForURL(s.TTSBaseURL)
}

// ResolveSecretWithFallback reads primary first, then each valid non-empty fallback slot in order,
// returning a trimmed clone of the first non-empty secret along with the matched slot. Non-missing
// store errors are returned immediately (fail-closed) without trying fallbacks.
func ResolveSecretWithFallback(reader SecretReader, primary SecretKey, fallbacks ...SecretKey) ([]byte, SecretKey, error) {
	if reader == nil {
		return nil, "", ErrSecretNotFound
	}
	seen := make(map[SecretKey]struct{}, 1+len(fallbacks))
	candidates := make([]SecretKey, 0, 1+len(fallbacks))
	if primary != "" {
		candidates = append(candidates, primary)
	}
	candidates = append(candidates, fallbacks...)
	for _, sk := range candidates {
		if sk == "" || !sk.Valid() {
			continue
		}
		if _, dup := seen[sk]; dup {
			continue
		}
		seen[sk] = struct{}{}
		raw, err := reader.Get(sk)
		if err == nil {
			trimmed := bytes.TrimSpace(raw)
			out := bytes.Clone(trimmed)
			ZeroBytes(raw)
			if len(out) > 0 {
				return out, sk, nil
			}
			continue
		}
		if !IsSecretMissing(err) {
			return nil, "", err
		}
	}
	return nil, "", ErrSecretNotFound
}

// HasSecretWithFallback reports whether primary or any valid fallback slot currently holds a secret,
// returning the first matched slot.
func HasSecretWithFallback(reader SecretReader, primary SecretKey, fallbacks ...SecretKey) (bool, SecretKey, error) {
	if reader == nil {
		return false, "", nil
	}
	seen := make(map[SecretKey]struct{}, 1+len(fallbacks))
	candidates := make([]SecretKey, 0, 1+len(fallbacks))
	if primary != "" {
		candidates = append(candidates, primary)
	}
	candidates = append(candidates, fallbacks...)
	for _, sk := range candidates {
		if sk == "" || !sk.Valid() {
			continue
		}
		if _, dup := seen[sk]; dup {
			continue
		}
		seen[sk] = struct{}{}
		ok, err := reader.Has(sk)
		if err != nil {
			return false, "", err
		}
		if ok {
			return true, sk, nil
		}
	}
	return false, "", nil
}
