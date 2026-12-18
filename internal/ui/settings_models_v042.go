package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
)

// V042KeyVault holds one single reactive draft & configured Signal per config.SecretKey
// shared across Primary, Role Routing, Local Engine, and the API Key Vault.
// Temporary []byte buffers are zeroed via config.ZeroBytes on every exit; UI string Signals are
// cleared immediately on save, explicit clear, cancel, hide, or close.
type V042KeyVault struct {
	Drafts               map[config.SecretKey]*ui.Signal[string]
	Configured           map[config.SecretKey]*ui.Signal[bool]
	CloudDecisionEnabled *ui.Signal[bool]
	KeyRev               *ui.Signal[int]

	// Last non-local decision backend remembered when the user toggles Cloud Fast Decisions off/on.
	lastCloudBackend config.DecisionBackend
	// Last non-local-only decision strategy remembered when toggling Cloud Fast Decisions off/on.
	lastCloudStrategy config.DecisionStrategy
}

type stagedKeyEntry struct {
	Key config.SecretKey
	Raw []byte
}

func zeroStagedKeys(entries []stagedKeyEntry) {
	for i := range entries {
		config.ZeroBytes(entries[i].Raw)
		entries[i].Raw = nil
	}
}

type roleCredKind int

const (
	credMissing roleCredKind = iota
	credDedicated
	credReused
	credUnavailable
)

type roleCredStatus struct {
	Kind         roleCredKind
	ReusedVendor config.SecretKey
}

func (st roleCredStatus) HasKey() bool {
	return st.Kind == credDedicated || st.Kind == credReused
}

var hostBoundSecretSlotOrder = []config.SecretKey{
	config.SecretKeyCustomAPIKey,
	config.SecretKeyPlannerAPIKey,
	config.SecretKeyDecisionCustomAPIKey,
	config.SecretKeyDecisionOpenAIAPIKey,
	config.SecretKeyDecisionJevAPIKey,
	config.SecretKeyGroundingAPIKey,
	config.SecretKeySTTAPIKey,
	config.SecretKeyTTSAPIKey,
}

var allTrackedDraftSecretKeys = []config.SecretKey{
	config.SecretKeyQwenAPIKey,
	config.SecretKeyGeminiAPIKey,
	config.SecretKeyOpenAIAPIKey,
	config.SecretKeyDoubaoAPIKey,
	config.SecretKeyVolcArkAPIKey,
	config.SecretKeyDeepSeekAPIKey,
	config.SecretKeyAnthropicAPIKey,
	config.SecretKeyOpenRouterAPIKey,
	config.SecretKeyGroqAPIKey,
	config.SecretKeySiliconFlowAPIKey,
	config.SecretKeyCustomAPIKey,
	config.SecretKeyDecisionGeminiAPIKey,
	config.SecretKeyDecisionClefAPIKey,
	config.SecretKeyDecisionCustomAPIKey,
	config.SecretKeyDecisionOpenAIAPIKey,
	config.SecretKeyDecisionJevAPIKey,
	config.SecretKeyGroundingAPIKey,
	config.SecretKeyPlannerAPIKey,
	config.SecretKeySTTAPIKey,
	config.SecretKeyTTSAPIKey,
}

type vendorVaultEntry struct {
	Key      config.SecretKey
	Icon     *ui.SVG
	Tint     s.Color
	Fg       s.Color
	ID       string // localization key (modelsV042Label or v050Label)
	Roles    string // localization key for roles served by this vendor
	FreeTier bool
}

var canonicalVendorVaultEntries = []vendorVaultEntry{
	{Key: config.SecretKeyQwenAPIKey, Icon: iconQwenMark, Tint: tokAccentSoft, Fg: tokAccent, ID: "vendor_qwen", Roles: "roles_qwen", FreeTier: true},
	{Key: config.SecretKeyGeminiAPIKey, Icon: iconSparkles, Tint: tokAccentSoft, Fg: tokAccentStrong, ID: "vendor_gemini", Roles: "roles_gemini", FreeTier: true},
	{Key: config.SecretKeyOpenAIAPIKey, Icon: iconCpu, Tint: tokAccentSoft, Fg: tokAccent, ID: "vendor_openai", Roles: "roles_openai"},
	{Key: config.SecretKeyDoubaoAPIKey, Icon: iconSparkles, Tint: tokAccentSoft, Fg: tokAccentStrong, ID: "vendor_doubao", Roles: "roles_doubao"},
	{Key: config.SecretKeyVolcArkAPIKey, Icon: iconGlobe, Tint: tokAccentSoft, Fg: tokAccent, ID: "vendor_volc_ark", Roles: "roles_volc_ark"},
	{Key: config.SecretKeyDeepSeekAPIKey, Icon: iconLayers, Tint: tokAccentSoft, Fg: tokAccent, ID: "vendor_deepseek", Roles: "roles_deepseek"},
	{Key: config.SecretKeyAnthropicAPIKey, Icon: iconSparkles, Tint: tokAccentSoft, Fg: tokAccentStrong, ID: "vendor_anthropic", Roles: "roles_anthropic"},
	{Key: config.SecretKeyOpenRouterAPIKey, Icon: iconGlobe, Tint: tokAccentSoft, Fg: tokAccent, ID: "vendor_openrouter", Roles: "roles_openrouter", FreeTier: true},
	{Key: config.SecretKeyDecisionClefAPIKey, Icon: iconZap, Tint: tokStatusOKBg, Fg: tokStatusOKFg, ID: "vendor_clef", Roles: "roles_clef", FreeTier: true},
	{Key: config.SecretKeyGroqAPIKey, Icon: iconZap, Tint: tokStatusOKBg, Fg: tokStatusOKFg, ID: "vendor_groq", Roles: "roles_groq", FreeTier: true},
	{Key: config.SecretKeySiliconFlowAPIKey, Icon: iconGlobe, Tint: tokStatusOKBg, Fg: tokStatusOKFg, ID: "vendor_siliconflow", Roles: "roles_siliconflow", FreeTier: true},
	{Key: config.SecretKeyCustomAPIKey, Icon: iconGlobe, Tint: tokSurfaceSubtle, Fg: tokInkSecondary, ID: "vendor_custom", Roles: "roles_custom"},
}

// NewV042KeyVault initializes one unified draft Signal per config.SecretKey from initialCfg.
func NewV042KeyVault(initialCfg config.Config, activeKeyConfigured bool) *V042KeyVault {
	cloudOn := initialCfg.Decision.EffectiveStrategy() != config.DecisionStrategyLocalOnly &&
		initialCfg.Decision.EffectiveBackend() != config.DecisionBackendLocal
	v := &V042KeyVault{
		Drafts:               make(map[config.SecretKey]*ui.Signal[string], len(allTrackedDraftSecretKeys)),
		Configured:           make(map[config.SecretKey]*ui.Signal[bool], len(allTrackedDraftSecretKeys)),
		CloudDecisionEnabled: ui.NewSignal(cloudOn),
		KeyRev:               ui.NewSignal(0),
		lastCloudBackend:     config.DecisionBackendGemini,
		lastCloudStrategy:    config.DecisionStrategyLocalFirst,
	}
	activeSK := secretKeyForProvider(initialCfg.Provider.Active)
	for _, sk := range allTrackedDraftSecretKeys {
		v.Drafts[sk] = ui.NewSignal("")
		v.Configured[sk] = ui.NewSignal(activeKeyConfigured && sk == activeSK)
	}
	v.rememberCloudDecision(initialCfg)
	return v
}

// DraftFor returns the single shared reactive draft Signal for sk (never allocates inside render).
func (v *V042KeyVault) DraftFor(sk config.SecretKey) *ui.Signal[string] {
	if v == nil || sk == "" {
		return nil
	}
	return v.Drafts[sk]
}

func secretKeyForProvider(p config.ProviderID) config.SecretKey {
	switch p {
	case config.ProviderQwen:
		return config.SecretKeyQwenAPIKey
	case config.ProviderGemini:
		return config.SecretKeyGeminiAPIKey
	case config.ProviderOpenAI:
		return config.SecretKeyOpenAIAPIKey
	case config.ProviderDoubao:
		return config.SecretKeyDoubaoAPIKey
	case config.ProviderCustom:
		return config.SecretKeyCustomAPIKey
	default:
		return ""
	}
}

// SyncFlagsFromConfig updates the CloudDecisionEnabled toggle & remembered cloud backend/strategy
// WITHOUT clearing any unsaved API key drafts (used when applying 1-click Profile presets; Pi S2 P1-2).
func (v *V042KeyVault) SyncFlagsFromConfig(cfg config.Config) {
	if v == nil {
		return
	}
	v.rememberCloudDecision(cfg)
	cloudOn := cfg.Decision.EffectiveStrategy() != config.DecisionStrategyLocalOnly &&
		cfg.Decision.EffectiveBackend() != config.DecisionBackendLocal
	if v.CloudDecisionEnabled != nil && v.CloudDecisionEnabled.Peek() != cloudOn {
		v.CloudDecisionEnabled.Set(cloudOn)
	}
}

// SyncFromConfig updates the CloudDecisionEnabled toggle, remembered cloud backend/strategy,
// and clears any unsaved vendor key drafts.
func (v *V042KeyVault) SyncFromConfig(cfg config.Config) {
	if v == nil {
		return
	}
	v.SyncFlagsFromConfig(cfg)
	v.ClearDrafts()
}

func (v *V042KeyVault) rememberCloudDecision(cfg config.Config) {
	if v == nil {
		return
	}
	if cfg.Decision.Backend != "" && cfg.Decision.Backend != config.DecisionBackendLocal {
		v.lastCloudBackend = cfg.Decision.Backend
	}
	if cfg.Decision.Strategy != "" && cfg.Decision.Strategy != config.DecisionStrategyLocalOnly {
		v.lastCloudStrategy = cfg.Decision.Strategy
	}
}

// ClearDrafts zeroes all pending vendor key drafts in UI state.
func (v *V042KeyVault) ClearDrafts() {
	if v == nil {
		return
	}
	for _, sig := range v.Drafts {
		if sig != nil && sig.Peek() != "" {
			sig.Set("")
		}
	}
}

// RefreshConfigured queries hasFn for every tracked slot and updates all configured badges.
func (v *V042KeyVault) RefreshConfigured(hasFn func(config.SecretKey) bool) {
	if v == nil || hasFn == nil {
		return
	}
	for _, sk := range allTrackedDraftSecretKeys {
		if sig := v.Configured[sk]; sig != nil {
			sig.Set(hasFn(sk))
		}
	}
}

// HasUnsavedKeyDrafts reports whether any key input currently contains unsaved text.
func (st *SettingsState) HasUnsavedKeyDrafts() bool {
	if st == nil {
		return false
	}
	if st.KeyDraft != nil && strings.TrimSpace(st.KeyDraft.Get()) != "" {
		return true
	}
	if st.DecisionKeyDraft != nil && strings.TrimSpace(st.DecisionKeyDraft.Get()) != "" {
		return true
	}
	if st.PlannerKeyDraft != nil && strings.TrimSpace(st.PlannerKeyDraft.Get()) != "" {
		return true
	}
	if st.KeyVault != nil {
		for _, sk := range allTrackedDraftSecretKeys {
			if sig := st.KeyVault.Drafts[sk]; sig != nil && strings.TrimSpace(sig.Get()) != "" {
				return true
			}
		}
	}
	return false
}

// SaveSlotKeyFromDraft immediately persists a single SecretKey draft to the OS Keychain,
// zeroes the transient []byte buffer, clears the UI draft Signal, and refreshes all role badges.
// Security invariant (Codex P1-1 / Pi S2 P0-1): for host-bound slots whose URL has been edited
// since the last committed config, refuse out-of-band key writes so a new vendor's key can NEVER
// be paired with the old persisted endpoint; keep the draft intact for atomic Save Changes.
func (st *SettingsState) SaveSlotKeyFromDraft(sk config.SecretKey) error {
	if st == nil || sk == "" {
		return nil
	}
	lang := st.Lang.Get()
	c := copyFor(lang)
	raw := readDraftBytesForSlot(st, sk)
	defer config.ZeroBytes(raw)
	if len(raw) == 0 {
		st.setFeedback(c.SettingsKeyEmpty, true)
		return nil
	}
	if slices.Contains(hostBoundSecretSlotOrder, sk) {
		curURL := st.currentURLForSlot(sk)
		if st.hasHostChangedForSlot(sk, curURL) {
			st.setFeedback(v050Label(lang, "err_save_host_change_first"), true)
			return config.ErrInvalidConfig
		}
		if curURL != "" {
			if _, err := config.VerifyCustomHTTPEndpoint(curURL); err != nil {
				st.setFeedback(localizedSettingsError(lang, err), true)
				return err
			}
		}
	}
	if vendor := targetVendorForSecretKey(st, sk); vendor != "" {
		if mismatch := config.CheckAPIKeyPrefix(vendor, raw); mismatch != nil {
			st.setFeedback(v030Label(lang, "prefix_mismatch"), true)
			return config.ErrInvalidConfig
		}
	}
	if st.OnSaveKey != nil {
		if err := st.OnSaveKey(sk, raw); err != nil {
			st.setFeedback(localizedSettingsError(lang, err), true)
			return err
		}
	}
	st.clearDraftForSlot(sk)
	if st.KeyVault != nil {
		if sig := st.KeyVault.Configured[sk]; sig != nil {
			sig.Set(true)
		}
	}
	st.credRev.Add(1)
	st.decCredRev.Add(1)
	st.planCredRev.Add(1)
	st.invalidateAllProbes()
	st.refreshAllKeyStatuses()
	st.setFeedback(c.SettingsKeySaved, false)
	return nil
}

func (st *SettingsState) currentURLForSlot(sk config.SecretKey) string {
	switch sk {
	case config.SecretKeyCustomAPIKey:
		return signalStr(st.CustomBaseURL)
	case config.SecretKeyPlannerAPIKey:
		return signalStr(st.PlannerBaseURL)
	case config.SecretKeyDecisionCustomAPIKey:
		return signalStr(st.DecisionStructuredURL)
	case config.SecretKeyDecisionOpenAIAPIKey:
		if st.V030 != nil {
			return signalStr(st.V030.DecisionOpenAIURL)
		}
	case config.SecretKeyDecisionJevAPIKey:
		if st.V030 != nil {
			return signalStr(st.V030.DecisionJevURL)
		}
	case config.SecretKeyGroundingAPIKey:
		if st.V030 != nil {
			return signalStr(st.V030.GroundingBaseURL)
		}
	case config.SecretKeySTTAPIKey:
		if st.V030 != nil {
			return signalStr(st.V030.STTBaseURL)
		}
	case config.SecretKeyTTSAPIKey:
		if st.V030 != nil {
			return signalStr(st.V030.TTSBaseURL)
		}
	}
	return ""
}

func (st *SettingsState) clearDraftForSlot(sk config.SecretKey) {
	if st == nil || sk == "" {
		return
	}
	if st.KeyVault != nil {
		if sig := st.KeyVault.Drafts[sk]; sig != nil && sig.Peek() != "" {
			sig.Set("")
		}
	}
	if st.KeyDraft != nil && sk == st.ActiveSecretKey() && st.KeyDraft.Peek() != "" {
		st.KeyDraft.Set("")
	}
	if st.DecisionKeyDraft != nil && sk == st.ActiveDecisionSecretKey() && st.DecisionKeyDraft.Peek() != "" {
		st.DecisionKeyDraft.Set("")
	}
	if st.PlannerKeyDraft != nil && sk == config.SecretKeyPlannerAPIKey && st.PlannerKeyDraft.Peek() != "" {
		st.PlannerKeyDraft.Set("")
	}
}

func (st *SettingsState) clearAllDraftsOnly() {
	if st == nil {
		return
	}
	if st.KeyDraft != nil && st.KeyDraft.Peek() != "" {
		st.KeyDraft.Set("")
	}
	if st.DecisionKeyDraft != nil && st.DecisionKeyDraft.Peek() != "" {
		st.DecisionKeyDraft.Set("")
	}
	if st.PlannerKeyDraft != nil && st.PlannerKeyDraft.Peek() != "" {
		st.PlannerKeyDraft.Set("")
	}
	if st.KeyVault != nil {
		st.KeyVault.ClearDrafts()
	}
}

// querySecretSlot checks sk via OnCheckKey (preserving OS store errors), falling back to
// OnProviderChanged or KeyVault.Configured. Subscribes reactively to KeyVault.KeyRev.
func (st *SettingsState) querySecretSlot(sk config.SecretKey) (present bool, unavailable bool) {
	if st == nil || sk == "" {
		return false, false
	}
	if st.KeyVault != nil && st.KeyVault.KeyRev != nil {
		_ = st.KeyVault.KeyRev.Get()
	}
	if st.OnCheckKey != nil {
		ok, err := st.OnCheckKey(sk)
		if err != nil {
			return false, true
		}
		return ok, false
	}
	if st.OnProviderChanged != nil {
		return st.OnProviderChanged(sk), false
	}
	if st.KeyVault != nil {
		if sig := st.KeyVault.Configured[sk]; sig != nil {
			return sig.Get(), false
		}
	}
	return false, false
}

// refreshAllKeyStatuses synchronizes every configured badge (Primary, Decision, Planner, Vendor Vault)
// against the authoritative SecretStore callback.
func (st *SettingsState) refreshAllKeyStatuses() {
	if st == nil {
		return
	}
	if st.OnCheckKey != nil || st.OnProviderChanged != nil {
		hasFn := st.OnProviderChanged
		if st.OnCheckKey != nil {
			hasFn = func(k config.SecretKey) bool {
				ok, err := st.OnCheckKey(k)
				return err == nil && ok
			}
		}
		if st.KeyVault != nil {
			st.KeyVault.RefreshConfigured(hasFn)
		}
		if st.KeyConfigured != nil {
			st.KeyConfigured.Set(st.effectivePrimaryKeyStatus().HasKey())
		}
		if st.DecisionKeyConfigured != nil {
			st.DecisionKeyConfigured.Set(st.effectiveDecisionKeyStatus().HasKey())
		}
		if st.PlannerKeyConfigured != nil {
			st.PlannerKeyConfigured.Set(st.effectivePlannerKeyStatus().HasKey())
		}
	} else if st.KeyVault != nil {
		if sk := st.ActiveSecretKey(); sk != "" && st.KeyConfigured != nil {
			if sig := st.KeyVault.Configured[sk]; sig != nil {
				st.KeyConfigured.Set(sig.Peek())
			}
		}
		if st.DecisionKeyConfigured != nil {
			st.DecisionKeyConfigured.Set(st.effectiveDecisionKeyStatus().HasKey())
		}
		if st.PlannerKeyConfigured != nil {
			st.PlannerKeyConfigured.Set(st.effectivePlannerKeyStatus().HasKey())
		}
	}
	if st.KeyVault != nil && st.KeyVault.KeyRev != nil {
		st.KeyVault.KeyRev.Set(st.KeyVault.KeyRev.Peek() + 1)
	}
}

func (st *SettingsState) vendorKeySaved(sk config.SecretKey) bool {
	present, _ := st.querySecretSlot(sk)
	return present
}

func (st *SettingsState) savedVendorCount() int {
	if st == nil || st.KeyVault == nil {
		return 0
	}
	// Read reactive Configured signals (zero synchronous OS Keychain syscalls on render hot-path; Pi S2 P2-8).
	n := 0
	for _, entry := range canonicalVendorVaultEntries {
		if sig := st.KeyVault.Configured[entry.Key]; sig != nil && sig.Get() {
			n++
		}
	}
	return n
}

func (st *SettingsState) effectivePrimaryKeyStatus() roleCredStatus {
	if st == nil {
		return roleCredStatus{Kind: credMissing}
	}
	sk := st.ActiveSecretKey()
	if sk == "" {
		return roleCredStatus{Kind: credMissing}
	}
	if st.OnCheckKey == nil && st.OnProviderChanged == nil {
		if st.KeyConfigured != nil && st.KeyConfigured.Get() {
			return roleCredStatus{Kind: credDedicated}
		}
		return roleCredStatus{Kind: credMissing}
	}
	hostChanged := sk == config.SecretKeyCustomAPIKey && st.CustomBaseURL != nil && st.hasHostChangedForSlot(sk, st.CustomBaseURL.Get())
	if !hostChanged {
		present, unavail := st.querySecretSlot(sk)
		if unavail {
			return roleCredStatus{Kind: credUnavailable}
		}
		if present {
			return roleCredStatus{Kind: credDedicated}
		}
	}
	if sk == config.SecretKeyCustomAPIKey && st.CustomBaseURL != nil {
		fb := config.FallbackSecretKeyForCustomPrimary(config.ProviderConfig{CustomBaseURL: st.CustomBaseURL.Get()})
		if fb != "" {
			present, unavail := st.querySecretSlot(fb)
			if unavail {
				return roleCredStatus{Kind: credUnavailable}
			}
			if present {
				return roleCredStatus{Kind: credReused, ReusedVendor: fb}
			}
		}
	}
	return roleCredStatus{Kind: credMissing}
}

// effectiveDecisionKeyStatus computes the authoritative credential status for the selected cloud
// decision backend using the exact same config.FallbackSecretKeyForDecision policy as runtime.
func (st *SettingsState) effectiveDecisionKeyStatus() roleCredStatus {
	if st == nil || st.DecisionBackend == nil {
		return roleCredStatus{Kind: credMissing}
	}
	decCfg := config.DecisionConfig{
		Backend:       config.DecisionBackend(st.DecisionBackend.Get()),
		StructuredURL: signalStr(st.DecisionStructuredURL),
	}
	if st.V030 != nil {
		decCfg.OpenAIURL = signalStr(st.V030.DecisionOpenAIURL)
		decCfg.JevURL = signalStr(st.V030.DecisionJevURL)
	}
	sk := decCfg.ActiveSecretKey()
	hostChanged := false
	switch decCfg.EffectiveBackend() {
	case config.DecisionBackendStructured:
		hostChanged = st.hasHostChangedForSlot(sk, decCfg.StructuredURL)
	case config.DecisionBackendOpenAI:
		hostChanged = st.hasHostChangedForSlot(sk, decCfg.OpenAIURL)
	case config.DecisionBackendJev:
		hostChanged = st.hasHostChangedForSlot(sk, decCfg.JevURL)
	}
	if sk != "" && !hostChanged {
		present, unavail := st.querySecretSlot(sk)
		if unavail {
			return roleCredStatus{Kind: credUnavailable}
		}
		if present {
			return roleCredStatus{Kind: credDedicated}
		}
	}
	if fb := config.FallbackSecretKeyForDecision(decCfg); fb != "" {
		present, unavail := st.querySecretSlot(fb)
		if unavail {
			return roleCredStatus{Kind: credUnavailable}
		}
		if present {
			return roleCredStatus{Kind: credReused, ReusedVendor: fb}
		}
	}
	return roleCredStatus{Kind: credMissing}
}

func (st *SettingsState) effectivePlannerKeyStatus() roleCredStatus {
	if st == nil {
		return roleCredStatus{Kind: credMissing}
	}
	planURL := signalStr(st.PlannerBaseURL)
	if !st.hasHostChangedForSlot(config.SecretKeyPlannerAPIKey, planURL) {
		present, unavail := st.querySecretSlot(config.SecretKeyPlannerAPIKey)
		if unavail {
			return roleCredStatus{Kind: credUnavailable}
		}
		if present {
			return roleCredStatus{Kind: credDedicated}
		}
	}
	if fb := config.FallbackSecretKeyForPlanner(config.PlannerConfig{BaseURL: planURL}); fb != "" {
		present, unavail := st.querySecretSlot(fb)
		if unavail {
			return roleCredStatus{Kind: credUnavailable}
		}
		if present {
			return roleCredStatus{Kind: credReused, ReusedVendor: fb}
		}
	}
	return roleCredStatus{Kind: credMissing}
}

func (st *SettingsState) effectiveURLSlotKeyStatus(slot config.SecretKey, rawURL string) roleCredStatus {
	if st == nil || slot == "" {
		return roleCredStatus{Kind: credMissing}
	}
	if !st.hasHostChangedForSlot(slot, rawURL) {
		present, unavail := st.querySecretSlot(slot)
		if unavail {
			return roleCredStatus{Kind: credUnavailable}
		}
		if present {
			return roleCredStatus{Kind: credDedicated}
		}
	}
	if fb := config.VendorFallbackSecretKeyForURL(rawURL); fb != "" {
		present, unavail := st.querySecretSlot(fb)
		if unavail {
			return roleCredStatus{Kind: credUnavailable}
		}
		if present {
			return roleCredStatus{Kind: credReused, ReusedVendor: fb}
		}
	}
	return roleCredStatus{Kind: credMissing}
}

// stageAllPendingKeyDrafts collects, deduplicates, and pre-validates EVERY non-empty draft before
// any store or config write occurs, clearing all UI draft signals once captured into []byte.
func (st *SettingsState) stageAllPendingKeyDrafts(cfg config.Config) ([]stagedKeyEntry, string, error) {
	if st == nil {
		return nil, "", nil
	}
	bySlot := make(map[config.SecretKey][]byte)
	addCandidate := func(sk config.SecretKey, rawVal string) (string, error) {
		trimmed := strings.TrimSpace(rawVal)
		if sk == "" || trimmed == "" {
			return "", nil
		}
		raw := []byte(trimmed)
		if existing, exists := bySlot[sk]; exists {
			if string(existing) != string(raw) {
				config.ZeroBytes(raw)
				return modelsV042Label(st.Lang.Get(), "err_conflicting_drafts"), config.ErrInvalidConfig
			}
			config.ZeroBytes(raw)
			return "", nil
		}
		bySlot[sk] = raw
		return "", nil
	}

	cleanup := func() {
		for k, v := range bySlot {
			config.ZeroBytes(v)
			delete(bySlot, k)
		}
	}

	if st.KeyDraft != nil {
		if msg, err := addCandidate(cfg.Provider.ActiveSecretKey(), st.KeyDraft.Get()); err != nil {
			cleanup()
			return nil, msg, err
		}
	}
	if st.DecisionKeyDraft != nil {
		if msg, err := addCandidate(cfg.Decision.ActiveSecretKey(), st.DecisionKeyDraft.Get()); err != nil {
			cleanup()
			return nil, msg, err
		}
	}
	if st.KeyVault != nil {
		for _, sk := range allTrackedDraftSecretKeys {
			if sig := st.KeyVault.Drafts[sk]; sig != nil {
				if msg, err := addCandidate(sk, sig.Get()); err != nil {
					cleanup()
					return nil, msg, err
				}
			}
		}
	}

	// NOTE (Pi S2 P1-1): Keep UI drafts intact until OnSaveConfig + OnSaveKey actually succeed
	// so failed saves, locked keychains, or single-slot prefix mismatches NEVER silently lose typed keys!
	entries := make([]stagedKeyEntry, 0, len(bySlot))
	for _, sk := range allTrackedDraftSecretKeys {
		raw, ok := bySlot[sk]
		if !ok {
			continue
		}
		if vendor := targetVendorForSecretKey(st, sk); vendor != "" {
			if mismatch := config.CheckAPIKeyPrefix(vendor, raw); mismatch != nil {
				zeroStagedKeys(entries)
				for k, v := range bySlot {
					config.ZeroBytes(v)
					delete(bySlot, k)
				}
				return nil, v030Label(st.Lang.Get(), "prefix_mismatch"), config.ErrInvalidConfig
			}
		}
		entries = append(entries, stagedKeyEntry{Key: sk, Raw: raw})
		delete(bySlot, sk)
	}
	for k, v := range bySlot {
		config.ZeroBytes(v)
		delete(bySlot, k)
	}
	return entries, "", nil
}

func (st *SettingsState) isCloudDecisionActive() bool {
	if st == nil {
		return false
	}
	strat := config.DecisionStrategyLocalOnly
	if st.DecisionStrategy != nil {
		strat = config.DecisionStrategy(st.DecisionStrategy.Get())
	}
	backend := config.DecisionBackendLocal
	if st.DecisionBackend != nil {
		backend = config.DecisionBackend(st.DecisionBackend.Get())
	}
	return strat != config.DecisionStrategyLocalOnly && backend != config.DecisionBackendLocal
}

func (st *SettingsState) setCloudDecisionEnabled(on bool) {
	if st == nil {
		return
	}
	if !on {
		if st.KeyVault != nil {
			if st.DecisionBackend != nil {
				if b := config.DecisionBackend(st.DecisionBackend.Get()); b != "" && b != config.DecisionBackendLocal {
					st.KeyVault.lastCloudBackend = b
				}
			}
			if st.DecisionStrategy != nil {
				if sVal := config.DecisionStrategy(st.DecisionStrategy.Get()); sVal != "" && sVal != config.DecisionStrategyLocalOnly {
					st.KeyVault.lastCloudStrategy = sVal
				}
			}
		}
		if st.DecisionStrategy != nil {
			st.DecisionStrategy.Set(string(config.DecisionStrategyLocalOnly))
		}
		if st.DecisionBackend != nil {
			st.DecisionBackend.Set(string(config.DecisionBackendLocal))
		}
		if st.KeyVault != nil && st.KeyVault.CloudDecisionEnabled != nil && st.KeyVault.CloudDecisionEnabled.Peek() {
			st.KeyVault.CloudDecisionEnabled.Set(false)
		}
		return
	}
	targetBackend := config.DecisionBackendGemini
	targetStrategy := config.DecisionStrategyLocalFirst
	if st.KeyVault != nil {
		if st.KeyVault.lastCloudBackend != "" && st.KeyVault.lastCloudBackend != config.DecisionBackendLocal {
			targetBackend = st.KeyVault.lastCloudBackend
		}
		if st.KeyVault.lastCloudStrategy != "" && st.KeyVault.lastCloudStrategy != config.DecisionStrategyLocalOnly {
			targetStrategy = st.KeyVault.lastCloudStrategy
		}
	}
	if st.DecisionStrategy != nil {
		st.DecisionStrategy.Set(string(targetStrategy))
	}
	if st.DecisionBackend != nil {
		st.DecisionBackend.Set(string(targetBackend))
	}
	if st.KeyVault != nil && st.KeyVault.CloudDecisionEnabled != nil && !st.KeyVault.CloudDecisionEnabled.Peek() {
		st.KeyVault.CloudDecisionEnabled.Set(true)
	}
	st.refreshAllKeyStatuses()
}

func detectedProfileID(st *SettingsState) config.ProfileID {
	if st == nil {
		return ""
	}
	cfg := st.baseCfg.Clone()
	cfg.Provider.Active = config.ProviderID(strings.TrimSpace(signalStr(st.Provider)))
	cfg.Provider.QwenModel = strings.TrimSpace(signalStr(st.QwenModel))
	cfg.Provider.GeminiModel = strings.TrimSpace(signalStr(st.GeminiModel))
	cfg.Provider.OpenAIModel = strings.TrimSpace(signalStr(st.OpenAIModel))
	cfg.Provider.CustomProtocol = config.CustomProtocol(strings.TrimSpace(signalStr(st.CustomProtocol)))
	cfg.Provider.CustomBaseURL = strings.TrimSpace(signalStr(st.CustomBaseURL))
	cfg.Provider.CustomModel = strings.TrimSpace(signalStr(st.CustomModel))
	cfg.Decision.Strategy = config.DecisionStrategy(strings.TrimSpace(signalStr(st.DecisionStrategy)))
	cfg.Decision.Backend = config.DecisionBackend(strings.TrimSpace(signalStr(st.DecisionBackend)))
	cfg.Decision.StructuredURL = strings.TrimSpace(signalStr(st.DecisionStructuredURL))
	cfg.Decision.StructuredModel = strings.TrimSpace(signalStr(st.DecisionStructuredModel))
	if st.PlannerEnabled != nil {
		cfg.Planner.Enabled = st.PlannerEnabled.Get()
	}
	cfg.Planner.Protocol = config.CustomProtocol(strings.TrimSpace(signalStr(st.PlannerProtocol)))
	cfg.Planner.BaseURL = strings.TrimSpace(signalStr(st.PlannerBaseURL))
	cfg.Planner.Model = strings.TrimSpace(signalStr(st.PlannerModel))
	if st.V030 != nil {
		st.V030.ApplyToConfig(&cfg)
	}
	return config.DetectProfile(cfg)
}

func modelsV042Label(lang Language, key string) string {
	if _, ok := v050Dict[key]; ok {
		return v050Label(lang, key)
	}
	dict := map[string]locale8{
		"tab_primary": {
			zh: "主模型", tw: "主模型", en: "Primary", ja: "メインモデル",
			de: "Primär", ko: "기본 모델", es: "Principal", fr: "Principal",
		},
		"tab_routing": {
			zh: "进阶分工", tw: "進階分工", en: "Role Routing", ja: "役割分担",
			de: "Rollen", ko: "역할 분담", es: "Roles", fr: "Rôles",
		},
		"tab_keys": {
			zh: "服务商密钥", tw: "服務商金鑰", en: "API Keys", ja: "API キー",
			de: "API-Schlüssel", ko: "API 키", es: "Claves API", fr: "Clés API",
		},
		"preset_custom": {
			zh: "自定义", tw: "自訂", en: "Custom", ja: "カスタム",
			de: "Benutzerdefiniert", ko: "사용자 지정", es: "Personalizado", fr: "Personnalisé",
		},
		"key_unavailable": {
			zh: "凭据库不可用", tw: "憑證庫不可用", en: "Keychain unavailable", ja: "キーチェーン利用不可",
			de: "Schlüsselbund nicht verfügbar", ko: "키체인 사용 불가", es: "Llavero no disponible", fr: "Trousseau indisponible",
		},
		"key_cleared_reusing": {
			zh: "已清除独立密钥，继续复用", tw: "已清除獨立金鑰，繼續複用", en: "Dedicated key cleared; reusing",
			ja: "個別キーを消去しました（再利用中）", de: "Separater Schlüssel gelöscht; weiterverwendet",
			ko: "개별 키가 삭제되었으며 계속 재사용합니다", es: "Clave dedicada borrada; reutilizando",
			fr: "Clé dédiée supprimée ; réutilisation",
		},
		"err_conflicting_drafts": {
			zh: "同一服务商填写了冲突的密钥草稿，请重新输入。", tw: "同一服務商填寫了衝突的金鑰草稿，請重新輸入。",
			en: "Conflicting API key drafts for the same provider; please re-enter.",
			ja: "同じプロバイダーに矛盾するキー下書きがあります。再入力してください。",
			de: "Widersprüchliche Schlüsselentwürfe für denselben Anbieter; bitte erneut eingeben.",
			ko: "동일한 공급자에 충돌하는 키 초안이 있습니다. 다시 입력하세요.",
			es: "Hay borradores de clave en conflicto para el mismo proveedor.",
			fr: "Brouillons de clé en conflit pour le même fournisseur ; veuillez ressaisir.",
		},
		"key_saved_placeholder": {
			zh: "已安全保存（留空保持不变，输入新密钥可覆盖）", tw: "已安全儲存（留空保持不變，輸入新金鑰可覆蓋）",
			en: "Saved securely (leave blank to keep, or enter new key)",
			ja: "安全に保存済み（空欄で維持、新しいキーで上書き）",
			de: "Sicher gespeichert (leer lassen zum Behalten oder neu eingeben)",
			ko: "안전하게 저장됨 (비워두면 유지, 새 키 입력 시 덮어쓰기)",
			es: "Guardada de forma segura (déjalo vacío para mantenerla)",
			fr: "Enregistrée en sécurité (laissez vide pour conserver)",
		},
		"key_reused_placeholder": {
			zh: "已自动复用厂商密钥（可选单独覆盖）", tw: "已自動複用廠商金鑰（可選單獨覆蓋）",
			en: "Reusing vendor key (optional override)", ja: "プロバイダーキーを自動再利用（上書き任意）",
			de: "Anbieterschlüssel wiederverwendet (optional überschreiben)",
			ko: "공급자 키 자동 재사용 중 (선택 덮어쓰기)",
			es: "Reutilizando clave del proveedor (sobrescritura opcional)",
			fr: "Clé fournisseur réutilisée (remplacement optionnel)",
		},
		"key_enter_placeholder": {
			zh: "输入 API 密钥，点「立即存密钥」或「保存更改」", tw: "輸入 API 金鑰，點「立即存金鑰」或「儲存變更」",
			en: "Enter API key, then click Save Key Now or Save Changes",
			ja: "APIキーを入力し「今すぐ保存」または「変更を保存」を押してください",
			de: "API-Schlüssel eingeben und speichern",
			ko: "API 키를 입력하고 '키 즉시 저장' 또는 '변경 사항 저장'을 클릭하세요",
			es: "Introduce la clave API y haz clic en Guardar",
			fr: "Saisissez la clé API puis cliquez sur Enregistrer",
		},
		"save_footer_hint": {
			zh: "密钥仅存入系统钥匙串，按服务商独立管理，切换预设绝不误删。",
			tw: "金鑰僅存入系統鑰匙圈，按服務商獨立管理，切換預設絕不誤刪。",
			en: "Stored in OS Keychain per vendor; switching presets never deletes other vendor keys.",
			ja: "OSキーチェーンにプロバイダー別で安全保存。プリセット切替で消えません。",
			de: "Pro Anbieter im OS-Schlüsselbund gespeichert; Profilwechsel löscht keine Schlüssel.",
			ko: "공급자별로 OS 키체인에 안전 저장되며 프리셋을 바꿔도 기존 키가 삭제되지 않습니다.",
			es: "Guardada por proveedor en el llavero del sistema; cambiar de ajuste no borra otras claves.",
			fr: "Stockée par fournisseur dans le trousseau ; changer de modèle ne supprime aucune autre clé.",
		},
		"reusing_vendor_prefix": {
			zh: "已复用", tw: "已複用", en: "Reusing", ja: "再利用",
			de: "Wiederverwendet", ko: "재사용 중", es: "Reutilizando", fr: "Réutilise",
		},
		"custom_voice_tip": {
			zh: "截图+文字视觉模式 · 可在左侧「独立语音 STT/TTS」按需开启语音",
			tw: "截圖+文字視覺模式 · 可在左側「獨立語音 STT/TTS」按需開啟語音",
			en: "Screenshot + text · optionally enable Standalone Speech in the left rail",
			ja: "画面+テキストモード · 左メニュー「独立音声」で音声を追加可能",
			de: "Screenshot + Text · Sprache optional links unter Sprache (STT/TTS) aktivieren",
			ko: "화면+텍스트 모드 · 왼쪽 '독립 음성 STT/TTS'에서 음성을 선택 추가할 수 있습니다",
			es: "Captura + texto · activa Voz STT/TTS en la barra izquierda si lo deseas",
			fr: "Capture + texte · activez Voix STT/TTS à gauche si souhaité",
		},
		"role_planner_title": {
			zh: "复杂任务规划", tw: "複雜任務規劃", en: "Complex Task Planner", ja: "複雑タスク計画",
			de: "Komplexer Aufgabenplaner", ko: "복잡 작업 계획", es: "Planificador complejo", fr: "Planificateur avancé",
		},
		"role_planner_off": {
			zh: "关闭时由主模型直接处理；开启后可搭配 DeepSeek / Claude / GPT / 本地模型做多步规划。",
			tw: "關閉時由主模型直接處理；開啟後可搭配 DeepSeek / Claude / GPT / 本機模型做多步規劃。",
			en: "Off uses your primary model only; enable to pair DeepSeek, Claude, GPT, or a local model for multi-step plans.",
			ja: "オフ時はメインモデルのみ使用。オンで DeepSeek / Claude / GPT / ローカルモデルと連携します。",
			de: "Aus nutzt nur das Primärmodell; ein aktiviert DeepSeek, Claude, GPT oder lokale Planung.",
			ko: "끄면 기본 모델만 사용합니다. 켜면 DeepSeek, Claude, GPT 또는 로컬 모델로 다단계 계획을 수행합니다.",
			es: "Desactivado usa solo el modelo principal; actívalo para planificar con DeepSeek, Claude, GPT o local.",
			fr: "Désactivé utilise le modèle principal ; activez pour planifier avec DeepSeek, Claude, GPT ou en local.",
		},
		"role_decision_title": {
			zh: "云端快速状态判断", tw: "雲端快速狀態判斷", en: "Cloud Fast Decision", ja: "クラウド高速判定",
			de: "Cloud-Schnellentscheidung", ko: "클라우드 빠른 결정", es: "Decisión rápida en nube", fr: "Décision rapide cloud",
		},
		"role_decision_off": {
			zh: "当前仅使用本地确定性规则（<1 ms，零费用）；开启后可选择本地优先或混合智能策略。",
			tw: "目前僅使用本機確定性規則（<1 ms，零費用）；開啟後可選擇本機優先或混合智慧策略。",
			en: "Currently using deterministic local rules only (<1 ms, $0); turn on to pick Local-First or Hybrid Smart.",
			ja: "現在ローカル規則のみ使用（<1ms・無料）。オンにするとローカル優先またはハイブリッドを選べます。",
			de: "Derzeit nur lokale Regeln (<1 ms, 0 €); aktiviere dies für Lokal-zuerst oder Hybrid-Smart.",
			ko: "현재 로컬 규칙만 사용 중(<1ms, 무료)입니다. 켜면 로컬 우선 또는 하이브리드 스마트를 선택할 수 있습니다.",
			es: "Usando solo reglas locales (<1 ms, $0); actívalo para elegir Local primero o Híbrido.",
			fr: "Règles locales uniquement (<1 ms, 0 €) ; activez pour choisir Local d'abord ou Hybride.",
		},
		"role_grounding_title": {
			zh: "独立视觉定位模型", tw: "獨立視覺定位模型", en: "Dedicated Visual Grounding", ja: "専用視覚特定モデル",
			de: "Dedizierte visuelle Ortung", ko: "전용 시각 위치 지정 모델", es: "Ubicación visual dedicada", fr: "Repérage visuel dédié",
		},
		"role_grounding_off": {
			zh: "默认优先用系统辅助功能树定位控件（零费用）；仅在复杂自绘界面时按需开启。",
			tw: "預設優先用系統輔助功能樹定位控制項（零費用）；僅在複雜自繪介面時按需開啟。",
			en: "Uses OS Accessibility tree by default ($0); enable a local/cloud VLM only for custom-drawn UIs.",
			ja: "標準では OS アクセシビリティツリー（無料）を使用。独自描画 UI の場合のみ有効化してください。",
			de: "Nutzt standardmäßig die OS-Barrierefreiheit (0 €); VLM nur für eigene Grafik-UIs aktivieren.",
			ko: "기본적으로 OS 접근성 트리(무료)를 사용합니다. 특수 그래픽 UI에서만 VLM을 켜세요.",
			es: "Usa el árbol de accesibilidad del sistema ($0); activa un VLM solo para interfaces propias.",
			fr: "Utilise l'arbre d'accessibilité OS (0 €) ; activez un VLM uniquement pour les UI personnalisées.",
		},
		"role_speech_title": {
			zh: "独立语音模型与推理选项", tw: "獨立語音模型與推理選項", en: "Standalone Speech & Inference", ja: "独立音声と推論オプション",
			de: "Sprache & Inferenzoptionen", ko: "독립 음성 및 추론 옵션", es: "Voz independiente e inferencia", fr: "Voix dédiée et inférence",
		},
		"role_speech_hint": {
			zh: "麦克风与扬声器硬件请在左侧「语音」页设置；此处仅给纯文本或本地模型补充转写与播报。",
			tw: "麥克風與揚聲器硬體請在左側「語音」頁設定；此處僅給純文字或本機模型補充轉寫與播報。",
			en: "Hardware mic & speakers live in the Voice sidebar tab; enable STT/TTS here for text-only or local models.",
			ja: "マイク・スピーカー設定は左メニュー「音声」にあります。ここはテキスト・ローカルモデル用の音声機能です。",
			de: "Mikrofon & Lautsprecher findest du links unter Sprache; hier aktivierst du STT/TTS für Textmodelle.",
			ko: "마이크와 스피커는 왼쪽 '음성' 탭에서 설정하세요. 여기서는 텍스트·로컬 모델용 STT/TTS를 켭니다.",
			es: "El micrófono y altavoces están en la pestaña Voz; aquí activas STT/TTS para modelos de texto.",
			fr: "Micro et haut-parleurs sont dans l'onglet Voix ; activez ici STT/TTS pour les modèles texte.",
		},
		"field_base_url": {
			zh: "接口地址 (Base URL)", tw: "介面位址 (Base URL)", en: "Base URL", ja: "ベースURL",
			de: "Basis-URL", ko: "기본 URL", es: "URL base", fr: "URL de base",
		},
		"field_vision_model": {
			zh: "视觉模型 ID", tw: "視覺模型 ID", en: "Vision Model ID", ja: "視覚モデルID",
			de: "Vision-Modell-ID", ko: "비전 모델 ID", es: "ID de modelo visual", fr: "ID modèle visuel",
		},
		"field_stt_provider": {
			zh: "转写服务", tw: "轉寫服務", en: "STT Service", ja: "音声認識サービス",
			de: "STT-Dienst", ko: "STT 서비스", es: "Servicio STT", fr: "Service STT",
		},
		"field_tts_provider": {
			zh: "播报服务", tw: "播報服務", en: "TTS Service", ja: "音声合成サービス",
			de: "TTS-Dienst", ko: "TTS 서비스", es: "Servicio TTS", fr: "Service TTS",
		},
		"field_model": {
			zh: "模型 ID", tw: "模型 ID", en: "Model ID", ja: "モデルID",
			de: "Modell-ID", ko: "모델 ID", es: "ID del modelo", fr: "ID du modèle",
		},
		"field_voice": {
			zh: "音色", tw: "音色", en: "Voice", ja: "音声",
			de: "Stimme", ko: "음성", es: "Voz", fr: "Voix",
		},
		"keys_intro": {
			zh: "按服务商集中管理密钥：每个厂商只需存 1 次，所有对应角色自动复用，切换模型绝不误删旧密钥。",
			tw: "按服務商集中管理金鑰：每個廠商只需存 1 次，所有對應角色自動複用，切換模型絕不誤刪舊金鑰。",
			en: "Manage keys once per vendor: every matching role reuses them automatically, and switching presets never deletes saved vendor keys.",
			ja: "プロバイダーごとに1回保存すれば全役割で自動再利用。プリセット変更で既存キーは消えません。",
			de: "Schlüssel einmal pro Anbieter speichern: alle passenden Rollen nutzen ihn automatisch wieder.",
			ko: "공급자별로 키를 한 번만 저장하면 모든 역할에서 자동 재사용되며, 모델 변경 시 기존 키가 삭제되지 않습니다.",
			es: "Guarda cada clave una vez por proveedor: todos los roles compatibles la reutilizan automáticamente.",
			fr: "Enregistrez chaque clé une fois par fournisseur : tous les rôles compatibles la réutilisent automatiquement.",
		},
		"vendor_qwen": {
			zh: "通义千问 (Qwen / 百炼)", tw: "通義千問 (Qwen / 百煉)", en: "Qwen (Alibaba DashScope)", ja: "Qwen (Alibaba DashScope)",
			de: "Qwen (Alibaba DashScope)", ko: "Qwen (Alibaba DashScope)", es: "Qwen (Alibaba DashScope)", fr: "Qwen (Alibaba DashScope)",
		},
		"roles_qwen": {
			zh: "实时语音对话 · Qwen3.8 Flash 决策", tw: "即時語音對話 · Qwen3.8 Flash 決策", en: "Realtime Voice · Qwen3.8 Flash Decision",
			ja: "リアルタイム音声・Qwen3.8 Flash 判定", de: "Echtzeit-Sprache · Qwen3.8 Flash",
			ko: "실시간 음성 · Qwen3.8 Flash 결정", es: "Voz en tiempo real · Qwen3.8 Flash", fr: "Voix temps réel · Qwen3.8 Flash",
		},
		"vendor_gemini": {
			zh: "Google Gemini", tw: "Google Gemini", en: "Google Gemini", ja: "Google Gemini",
			de: "Google Gemini", ko: "Google Gemini", es: "Google Gemini", fr: "Google Gemini",
		},
		"roles_gemini": {
			zh: "Gemini 4 Live · Decision 2 · 免费 Flash", tw: "Gemini 4 Live · Decision 2 · 免費 Flash",
			en: "Gemini 4 Live · Decision 2 · Free Flash", ja: "Gemini 4 Live・Decision 2・無料 Flash",
			de: "Gemini 4 Live · Decision 2 · Gratis Flash", ko: "Gemini 4 Live · Decision 2 · 무료 Flash",
			es: "Gemini 4 Live · Decision 2 · Flash gratis", fr: "Gemini 4 Live · Decision 2 · Flash gratuit",
		},
		"vendor_openai": {
			zh: "OpenAI", tw: "OpenAI", en: "OpenAI", ja: "OpenAI",
			de: "OpenAI", ko: "OpenAI", es: "OpenAI", fr: "OpenAI",
		},
		"roles_openai": {
			zh: "Realtime 2.1 · gpt-6-luna 决策 · GPT-6.2 · 语音", tw: "Realtime 2.1 · gpt-6-luna 決策 · GPT-6.2 · 語音",
			en: "Realtime 2.1 · gpt-6-luna · GPT-6.2 · Speech", ja: "Realtime 2.1・gpt-6-luna・GPT-6.2・音声",
			de: "Realtime 2.1 · gpt-6-luna · GPT-6.2 · Sprache", ko: "Realtime 2.1 · gpt-6-luna · GPT-6.2 · 음성",
			es: "Realtime 2.1 · gpt-6-luna · GPT-6.2 · Voz", fr: "Realtime 2.1 · gpt-6-luna · GPT-6.2 · Voix",
		},
		"vendor_clef": {
			zh: "Cloudflare Workers AI (Clef)", tw: "Cloudflare Workers AI (Clef)", en: "Cloudflare Workers AI (Clef)",
			ja: "Cloudflare Workers AI (Clef)", de: "Cloudflare Workers AI (Clef)", ko: "Cloudflare Workers AI (Clef)",
			es: "Cloudflare Workers AI (Clef)", fr: "Cloudflare Workers AI (Clef)",
		},
		"roles_clef": {
			zh: "L1 快速决策（每日 10,000 免费 Neurons）", tw: "L1 快速決策（每日 10,000 免費 Neurons）",
			en: "L1 Fast Decision (10,000 free Neurons/day)", ja: "L1 高速判定（毎日10,000無料Neurons）",
			de: "L1 Entscheidung (10.000 Gratis-Neurons/Tag)", ko: "L1 빠른 결정 (일 10,000 무료 Neurons)",
			es: "Decisión L1 (10.000 Neurons gratis/día)", fr: "Décision L1 (10 000 Neurons gratuits/jour)",
		},
		"vendor_custom": {
			zh: "其他自定义兼容接口", tw: "其他自訂相容介面", en: "Other Custom Endpoint", ja: "その他カスタムAPI",
			de: "Anderer Custom-Endpunkt", ko: "기타 커스텀 엔드포인트", es: "Otro endpoint personalizado", fr: "Autre endpoint personnalisé",
		},
		"roles_custom": {
			zh: "任意自建中转或企业私有网关", tw: "任意自建中轉或企業私有閘道", en: "Self-hosted proxy or private gateway",
			ja: "セルフホスト・企業向けゲートウェイ", de: "Eigener Proxy oder privates Gateway",
			ko: "자체 프록시 또는 사내 게이트웨이", es: "Proxy propio o pasarela privada", fr: "Proxy auto-hébergé ou passerelle privée",
		},
		"status_on": {
			zh: "已开启", tw: "已開啟", en: "On", ja: "オン",
			de: "An", ko: "켜짐", es: "Activo", fr: "Actif",
		},
		"status_off": {
			zh: "未开启", tw: "未開啟", en: "Off", ja: "オフ",
			de: "Aus", ko: "꺼짐", es: "Inactivo", fr: "Inactif",
		},
		"status_local_rules": {
			zh: "仅本地", tw: "僅本機", en: "Local Only", ja: "ローカルのみ",
			de: "Nur lokal", ko: "로컬 전용", es: "Solo local", fr: "Local seul",
		},
		"status_os_ax": {
			zh: "OS AX", tw: "OS AX", en: "OS AX", ja: "OS AX",
			de: "OS AX", ko: "OS AX", es: "OS AX", fr: "OS AX",
		},
	}
	if e, ok := dict[key]; ok {
		return e.pick(lang)
	}
	return key
}

func vendorDisplayName(lang Language, sk config.SecretKey) string {
	switch sk {
	case config.SecretKeyOpenAIAPIKey:
		return "OpenAI"
	case config.SecretKeyGeminiAPIKey:
		return "Gemini"
	case config.SecretKeyQwenAPIKey:
		if lang == LangZH {
			return "通义千问"
		}
		if lang == LangZHTW {
			return "通義千問"
		}
		return "Qwen"
	case config.SecretKeyDeepSeekAPIKey:
		return "DeepSeek"
	case config.SecretKeyAnthropicAPIKey:
		return "Anthropic"
	case config.SecretKeyOpenRouterAPIKey:
		return "OpenRouter"
	case config.SecretKeyGroqAPIKey:
		return "Groq"
	case config.SecretKeySiliconFlowAPIKey:
		if lang == LangZH {
			return "硅基流动"
		}
		if lang == LangZHTW {
			return "矽基流動"
		}
		return "SiliconFlow"
	default:
		return ""
	}
}

func formatReusingBadge(lang Language, vendorSK config.SecretKey) string {
	return modelsV042Label(lang, "reusing_vendor_prefix") + " " + vendorDisplayName(lang, vendorSK)
}

// renderModelsTabV042 renders the approved Prototype 02 Master-Detail Models & Keys studio:
//   - Left Master Rail grouped into:
//     1) REQUIRED: Primary Model (with bold Required badge)
//     2) OPTIONAL ENHANCEMENTS: L1 Fast Decision, L3 Task Planner, L2 Visual Grounding, Standalone Speech
//     3) LOCAL & KEYS: Built-in Local Engine (Proto 05), Provider Key Vault (Proto 03)
//   - Right Detail Pane: spacious, zero-crowding editor with editable Model ID / Base URL / Protocol,
//     visual Keychain status + instant Save Key Now + Test Connection, and Free Models Guide link.
func renderModelsTabV042(ctx *ui.Context, state *SettingsState, c Copy, openURL func(string)) {
	lang := state.Lang.Get()
	sub := ModelsSubRealtime
	if state.ModelsSub != nil {
		sub = state.ModelsSub.Get()
	}

	// 1. Compact Header Row + Scene Recipe Bar + Free Models Guide Link
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(c.SettingsProviderSec).Style(stylePageTitle)
		ui.Spacer()
		guideBtnLabel := v050Label(lang, "free_guide_btn")
		ui.Row().Style(
			s.Padding(s.Pad(5, 11)),
			s.Radius(999),
			s.Background(tokStatusOKBg),
			s.BorderWidth(1),
			s.BorderColor(s.LightDark(s.Hex("#BBF7D0"), s.RGBA(16, 185, 129, 0.35))),
			s.Align(s.Center),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.LightDark(s.Hex("#DCFCE7"), s.RGBA(16, 185, 129, 0.24)))),
		).Label(guideBtnLabel).OnClick(func() {
			target := config.FreeTierGuideURL(string(lang))
			if openURL != nil {
				openURL(target)
			} else if state.OnOpenURL != nil {
				state.OnOpenURL(target)
			}
		}).Children(func() {
			ui.Text(guideBtnLabel).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(tokStatusOKFg), s.NoWrap(true))
		})
	})

	// 2. Compact 1-Click Scene Recipe Bar (Two-way synced with config.DetectProfile)
	ui.Dynamic(func() {
		activeProf := detectedProfileID(state)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(5)).Children(func() {
			ui.Text(profileLabel(lang, "title")+":").Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(tokInkMuted), s.NoWrap(true))
			for _, pid := range []config.ProfileID{
				config.ProfileFreeCloud,
				config.ProfileHybridValue,
				config.ProfileLocalPrivacy,
				config.ProfileCloudFlagship,
				config.ProfileOfflineTutor,
			} {
				p := pid
				renderPresetChipStyled(profileLabel(lang, string(p)), activeProf == p, false, func() {
					state.ApplyProfilePreset(p)
				})
			}
			if activeProf == "" {
				renderTinyBadge(modelsV042Label(lang, "preset_custom"), "accent")
			}
		})
	})

	// 3. Master-Detail Two-Column Workspace (Prototype 02)
	ui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Start)).Children(func() {
		// Left Master Rail (212px fixed)
		renderMasterRail(ctx, state, lang, c, sub)

		// Right Focused Detail Column
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(12)).Children(func() {
			switch sub {
			case ModelsSubDecision:
				renderDecisionDetailPane(ctx, state, lang, c)
			case ModelsSubPlanner:
				renderPlannerDetailPane(ctx, state, lang, c)
			case ModelsSubGrounding:
				renderGroundingDetailPane(ctx, state, lang, c)
			case ModelsSubSpeech:
				renderSpeechDetailPane(ctx, state, lang, c)
			case ModelsSubLocalEngine:
				renderLocalEngineDetailPane(ctx, state, lang, c)
			case ModelsSubKeys:
				renderVendorKeyVaultSubTab(state, c)
			default:
				renderPrimaryDetailPane(ctx, state, lang, c)
			}
		})
	})
}

func renderMasterRail(ctx *ui.Context, state *SettingsState, lang Language, c Copy, active ModelsSubTab) {
	railSectionHeader := func(title string) {
		ui.Text(title).Style(
			s.FontSize(10.5),
			s.FontWeight(s.Semibold),
			s.TextColor(tokInkMuted),
			s.Padding(s.Pad(2, 4, 0, 4)),
		)
	}

	type railItem struct {
		tab        ModelsSubTab
		title      string
		accessLbl  string
		subtext    string
		badge      string
		badgeTone  string // "required", "ok", "accent", "warn", "purple", "muted"
		secondPill string
		purpleCard bool
	}

	// Live summary values for each rail entry
	provID := config.ProviderID(signalStr(state.Provider))
	primModel := primaryActiveModelSummary(state, c)
	primKeySt := state.effectivePrimaryKeyStatus()
	primStatus := v050Label(lang, "key_status_saved_short")
	primTone := "ok"
	if provID == config.ProviderMock {
		primStatus = profileLabel(lang, string(config.ProfileOfflineTutor))
		primTone = "muted"
	} else if provID == config.ProviderCustom && config.IsLoopbackEndpoint(signalStr(state.CustomBaseURL)) {
		primStatus = profileLabel(lang, string(config.ProfileLocalPrivacy))
		primTone = "purple"
	} else if primKeySt.Kind == credUnavailable {
		primStatus = modelsV042Label(lang, "key_unavailable")
		primTone = "warn"
	} else if !primKeySt.HasKey() {
		primStatus = v050Label(lang, "key_status_need_short")
		primTone = "warn"
	}

	decActive := state.isCloudDecisionActive()
	decBadge := modelsV042Label(lang, "status_local_rules")
	decTone := "muted"
	decSub := "L0 (<1 ms)"
	if decActive {
		if config.DecisionStrategy(signalStr(state.DecisionStrategy)) == config.DecisionStrategyHybrid {
			decBadge = v050Label(lang, "strategy_hybrid_title")
		} else {
			decBadge = v050Label(lang, "strategy_local_first_title")
		}
		decTone = "accent"
		decSub = decisionActiveModelSummary(state)
	}

	planOn := state.PlannerEnabled != nil && state.PlannerEnabled.Get()
	planBadge := modelsV042Label(lang, "status_off")
	planTone := "muted"
	planSub := v050Label(lang, "badge_optional")
	if planOn {
		planBadge = modelsV042Label(lang, "status_on")
		planTone = "ok"
		planSub = defaultIfEmpty(signalStr(state.PlannerModel), config.DefaultPlannerModel)
	}

	grdOn := state.V030 != nil && state.V030.GroundingEnabled.Get()
	grdBadge := modelsV042Label(lang, "status_os_ax")
	grdTone := "muted"
	grdSub := v050Label(lang, "badge_optional")
	if grdOn {
		grdBadge = modelsV042Label(lang, "status_on")
		grdTone = "ok"
		grdSub = defaultIfEmpty(signalStr(state.V030.GroundingModel), config.DefaultGroundingModel)
	}

	sttOn := state.V030 != nil && state.V030.STTEnabled.Get()
	ttsOn := state.V030 != nil && state.V030.TTSEnabled.Get()
	spBadge := modelsV042Label(lang, "status_off")
	spTone := "muted"
	spSub := v050Label(lang, "badge_optional")
	if sttOn || ttsOn {
		spBadge = modelsV042Label(lang, "status_on")
		spTone = "ok"
		parts := []string{}
		if sttOn {
			parts = append(parts, "STT")
		}
		if ttsOn {
			parts = append(parts, "TTS")
		}
		spSub = strings.Join(parts, " + ")
	}

	locSnap := state.LocalLLM.Snapshot()
	locBadge := v050Label(lang, "local_flavor_thin_short")
	locTone := "purple"
	if locSnap.Running {
		locBadge = v050Label(lang, "local_running")
		locTone = "ok"
	} else if locSnap.PackageFlavor == "bundled" {
		locBadge = v050Label(lang, "local_flavor_bundled_short")
	}
	locSub := config.DefaultOllamaVisionModel
	if locSnap.LoadedModelID != "" {
		locSub = locSnap.LoadedModelID
	} else if state.LocalLLM != nil {
		if spec, ok := config.LookupLocalModel(state.LocalLLM.ActiveModelID.Get()); ok {
			locSub = spec.ServedModelName
		}
	}

	savedCnt := state.savedVendorCount()

	renderItem := func(it railItem) {
		isSel := active == it.tab
		bg := tokSurface
		borderCol := tokBorder
		borderW := float32(1)
		if it.purpleCard {
			bg = s.LightDark(s.Hex("#FAF5FF"), s.RGBA(124, 58, 237, 0.12))
			borderCol = s.LightDark(s.Hex("#E9D5FF"), s.RGBA(167, 139, 250, 0.30))
		}
		if isSel {
			bg = s.LightDark(s.Hex("#F5F9FF"), s.RGBA(37, 99, 235, 0.16))
			borderCol = tokAccent
			borderW = 1.5
		}
		cardSt := s.Of(
			s.Width(s.Fill),
			s.Padding(s.Pad(5, 9)),
			s.Gap(1),
			s.Radius(10),
			s.Background(bg),
			s.BorderWidth(borderW),
			s.BorderColor(borderCol),
			s.Cursor(s.CursorPointer),
			s.Hover(s.BorderColor(tokAccent)),
		)
		if isSel {
			cardSt = s.Of(cardSt, s.Shadow(shadowCard))
		}
		lbl := it.accessLbl
		if lbl == "" {
			lbl = it.title
		}
		ui.Column().Style(cardSt).Label(lbl).AccessSelected(isSel).OnClick(func() {
			if state.ModelsSub != nil {
				state.ModelsSub.Set(it.tab)
			}
			// Auto-refresh Local Engine & Ollama/LM Studio status whenever user navigates to Local Engine (Pi S2 P2-4).
			if it.tab == ModelsSubLocalEngine && state.LocalLLM != nil && state.LocalLLM.OnRefreshStatus != nil {
				sec := state.LocalLLM
				prev := sec.Snapshot()
				gen := sec.NextSnapshotGen()
				go func() {
					reqCtx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
					defer cancel()
					snap := prev
					if s, err := sec.OnRefreshStatus(reqCtx); err == nil {
						snap = s
					}
					olOK, olModels, lmOK, lmModels := ProbeExternalLocalServers(reqCtx)
					snap.OllamaReachable = olOK
					snap.OllamaModels = olModels
					snap.LMStudioReachable = lmOK
					snap.LMStudioModels = lmModels
					post := func(fn func()) {
						if ctx != nil {
							ctx.Post(fn)
						} else {
							fn()
						}
					}
					post(func() {
						sec.SetSnapshotIfLatest(gen, snap)
						if snap.DownloadingID != "" {
							sec.StartDownloadPolling(post)
						}
					})
				}()
			}
		}).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				titleCol := tokInkPrimary
				if isSel {
					titleCol = tokAccent
				} else if it.purpleCard {
					titleCol = s.LightDark(s.Hex("#6D28D9"), s.Hex("#C4B5FD"))
				}
				ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip)).Children(func() {
					ui.Text(it.title).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(titleCol), s.NoWrap(true))
				})
				renderTinyBadge(it.badge, it.badgeTone)
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip)).Children(func() {
					ui.Text(it.subtext).Style(s.FontSize(11), s.TextColor(tokInkMuted), s.NoWrap(true))
				})
				if it.secondPill != "" {
					renderTinyBadge(it.secondPill, primTone)
				}
			})
		})
	}

	ui.Column().Style(s.Width(212), s.NoShrink(true), s.Gap(3)).Children(func() {
		railSectionHeader(v050Label(lang, "sec_required"))
		renderItem(railItem{
			tab:        ModelsSubRealtime,
			title:      v050Label(lang, "rail_primary"),
			accessLbl:  modelsV042Label(lang, "tab_primary"),
			subtext:    primModel,
			badge:      v050Label(lang, "badge_required"),
			badgeTone:  "required",
			secondPill: primStatus,
		})

		railSectionHeader(v050Label(lang, "sec_optional"))
		renderItem(railItem{
			tab:       ModelsSubDecision,
			title:     v050Label(lang, "rail_decision"),
			accessLbl: modelsV042Label(lang, "tab_routing"),
			subtext:   decSub,
			badge:     decBadge,
			badgeTone: decTone,
		})
		renderItem(railItem{
			tab:       ModelsSubPlanner,
			title:     v050Label(lang, "rail_planner"),
			accessLbl: v050Label(lang, "rail_planner"),
			subtext:   planSub,
			badge:     planBadge,
			badgeTone: planTone,
		})
		renderItem(railItem{
			tab:       ModelsSubGrounding,
			title:     v050Label(lang, "rail_grounding"),
			accessLbl: v050Label(lang, "rail_grounding"),
			subtext:   grdSub,
			badge:     grdBadge,
			badgeTone: grdTone,
		})
		renderItem(railItem{
			tab:       ModelsSubSpeech,
			title:     v050Label(lang, "rail_speech"),
			accessLbl: v050Label(lang, "rail_speech"),
			subtext:   spSub,
			badge:     spBadge,
			badgeTone: spTone,
		})

		railSectionHeader(v050Label(lang, "sec_engine_keys"))
		renderItem(railItem{
			tab:        ModelsSubLocalEngine,
			title:      v050Label(lang, "rail_local_engine"),
			accessLbl:  v050Label(lang, "rail_local_engine"),
			subtext:    locSub,
			badge:      locBadge,
			badgeTone:  locTone,
			purpleCard: true,
		})
		renderItem(railItem{
			tab:       ModelsSubKeys,
			title:     v050Label(lang, "rail_key_vault"),
			accessLbl: modelsV042Label(lang, "tab_keys"),
			subtext:   v050Label(lang, "rail_key_vault_sub"),
			badge:     fmt.Sprintf(v050Label(lang, "key_count_fmt"), savedCnt),
			badgeTone: "ok",
		})
	})
}

func renderTinyBadge(text, tone string) {
	var bg, fg, bd s.Color
	switch tone {
	case "required":
		bg = s.LightDark(s.Hex("#FEF2F2"), s.RGBA(239, 68, 68, 0.22))
		fg = s.LightDark(s.Hex("#DC2626"), s.Hex("#FCA5A5"))
		bd = s.LightDark(s.Hex("#FECACA"), s.RGBA(239, 68, 68, 0.35))
	case "ok":
		bg = tokStatusOKBg
		fg = tokStatusOKFg
		bd = s.LightDark(s.Hex("#A7F3D0"), s.RGBA(16, 185, 129, 0.35))
	case "accent":
		bg = tokAccentSoft
		fg = tokAccent
		bd = s.LightDark(s.Hex("#BFDBFE"), s.RGBA(59, 130, 246, 0.35))
	case "warn":
		bg = tokStatusWarnBg
		fg = tokStatusWarnFg
		bd = s.LightDark(s.Hex("#FDE68A"), s.RGBA(245, 158, 11, 0.35))
	case "purple":
		bg = s.LightDark(s.Hex("#F5F3FF"), s.RGBA(124, 58, 237, 0.20))
		fg = s.LightDark(s.Hex("#6D28D9"), s.Hex("#C4B5FD"))
		bd = s.LightDark(s.Hex("#DDD6FE"), s.RGBA(167, 139, 250, 0.35))
	default:
		bg = tokSurfaceSubtle
		fg = tokInkMuted
		bd = tokBorder
	}
	ui.Box().Style(
		s.Padding(s.Pad(2, 6)),
		s.Radius(999),
		s.Background(bg),
		s.BorderWidth(1),
		s.BorderColor(bd),
		s.NoShrink(true),
	).Children(func() {
		ui.Text(text).Style(s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(fg), s.NoWrap(true))
	})
}

func primaryActiveModelSummary(st *SettingsState, c Copy) string {
	switch config.ProviderID(signalStr(st.Provider)) {
	case config.ProviderQwen:
		return defaultIfEmpty(signalStr(st.QwenModel), config.DefaultQwenModel)
	case config.ProviderGemini:
		return defaultIfEmpty(signalStr(st.GeminiModel), config.DefaultGeminiModel)
	case config.ProviderOpenAI:
		return defaultIfEmpty(signalStr(st.OpenAIModel), config.DefaultOpenAIModel)
	case config.ProviderDoubao:
		return "Doubao-Seed-Realtime-1.0 (" + defaultIfEmpty(signalStr(st.DoubaoModel), config.DefaultDoubaoModel) + ")"
	case config.ProviderCustom:
		return defaultIfEmpty(signalStr(st.CustomModel), config.DefaultCustomModel)
	default:
		return c.ProviderMockName
	}
}

func decisionActiveModelSummary(st *SettingsState) string {
	switch config.DecisionBackend(signalStr(st.DecisionBackend)) {
	case config.DecisionBackendGemini:
		return defaultIfEmpty(signalStr(st.DecisionGeminiModel), config.DefaultDecisionGeminiModel)
	case config.DecisionBackendClef:
		return defaultIfEmpty(signalStr(st.DecisionClefModel), config.DefaultDecisionClefModel)
	case config.DecisionBackendOpenAI:
		if st.V030 != nil {
			return defaultIfEmpty(signalStr(st.V030.DecisionOpenAIMod), config.DefaultDecisionOpenAIModel)
		}
		return config.DefaultDecisionOpenAIModel
	case config.DecisionBackendJev:
		if st.V030 != nil {
			return defaultIfEmpty(signalStr(st.V030.DecisionJevMod), config.DefaultDecisionJevModel)
		}
		return config.DefaultDecisionJevModel
	case config.DecisionBackendStructured:
		return defaultIfEmpty(signalStr(st.DecisionStructuredModel), config.DefaultDecisionStructuredModel)
	default:
		return "L0 (<1 ms)"
	}
}

// ============================================================================
// Detail Pane 1: Primary Model (REQUIRED)
// ============================================================================
func renderPrimaryDetailPane(ctx *ui.Context, state *SettingsState, lang Language, c Copy) {
	ui.Column().Style(styleCard, s.Padding(s.Pad(9, 13)), s.Gap(5)).Children(func() {
		// Header with explicit REQUIRED badge
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(v050Label(lang, "rail_primary")).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary))
			renderTinyBadge(v050Label(lang, "badge_required"), "required")
			ui.Spacer()
		})
		ui.Text(v050Label(lang, "primary_desc")).Style(s.FontSize(11), s.TextColor(tokInkMuted))

		// Provider selection cards (5 choices)
		activeProv := config.ProviderID(signalStr(state.Provider))
		type provItem struct {
			id    config.ProviderID
			label string
			sub   string
		}
		provs := []provItem{
			{config.ProviderQwen, c.ProviderQwenName, "qwen3.8-omni"},
			{config.ProviderGemini, c.ProviderGeminiName, "gemini-4-live"},
			{config.ProviderOpenAI, c.ProviderOpenAIName, "gpt-realtime-2.1"},
			{config.ProviderDoubao, v050Label(lang, "provider_doubao_name"), "1.3.0.0"},
			{config.ProviderCustom, c.ProviderCustomName, "DeepSeek / Claude / Local"},
			{config.ProviderMock, c.ProviderMockName, c.ProviderOfflineNote},
		}
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(5)).Children(func() {
			for _, pr := range provs {
				p := pr
				sel := activeProv == p.id
				bg := tokSurface
				fg := tokInkSecondary
				bd := tokBorder
				wt := s.Medium
				if sel {
					bg = tokAccentSoft
					fg = tokAccent
					bd = tokAccent
					wt = s.Semibold
				}
				ui.Row().Style(
					s.Padding(s.Pad(4, 8)),
					s.Radius(999),
					s.Background(bg),
					s.BorderWidth(1),
					s.BorderColor(bd),
					s.Align(s.Center),
					s.Gap(4),
					s.Cursor(s.CursorPointer),
					s.Hover(s.BorderColor(tokAccent)),
				).Label(p.label).AccessSelected(sel).OnClick(func() {
					state.Provider.Set(string(p.id))
					state.setConnResult("", false)
					state.refreshAllKeyStatuses()
				}).Children(func() {
					ui.Text(p.label).Style(s.FontSize(11.5), s.FontWeight(wt), s.TextColor(fg), s.NoWrap(true))
					if sel {
						ui.Box().Style(s.Width(14), s.Height(14), s.Radius(7), s.Background(tokAccent), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Label("selected-check").AccessHidden(true).Children(func() {
							ui.Icon(iconCheck).Style(s.Width(9), s.Height(9), s.TextColor(s.Hex("#FFFFFF")))
						})
					}
				})
			}
		})

		// Provider-specific model ID (ALWAYS customizable!) + Region / Base URL / Protocol
		switch activeProv {
		case config.ProviderQwen:
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Text(c.SettingsQwenRegion).Style(styleBodyLabel)
				ui.Spacer()
				renderSegmentedControl([]struct{ Value, Label string }{
					{string(config.QwenRegionCN), c.RegionCNLabel},
					{string(config.QwenRegionIntl), c.RegionIntlLabel},
				}, signalStr(state.QwenRegion), func(val string) {
					state.QwenRegion.Set(val)
				})
			})
			renderModelVersionWithChips(c.SettingsModelVersion, state.QwenModel, config.DefaultQwenModel, []string{
				"qwen3.8-omni-flash-realtime",
				"qwen3.6-omni-realtime",
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Text(c.SettingsWorkspaceID).Style(styleBodyLabel)
				ui.TextInput(state.WorkspaceID).Placeholder(c.SettingsWorkspaceOptional).Style(ccInputStyle, s.Grow(1)).Label(c.SettingsWorkspaceID)
			})
		case config.ProviderGemini:
			renderModelVersionWithChips(c.SettingsModelVersion, state.GeminiModel, config.DefaultGeminiModel, []string{
				"gemini-4-live",
				"gemini-3.8-live",
			})
		case config.ProviderOpenAI:
			renderModelVersionWithChips(c.SettingsModelVersion, state.OpenAIModel, config.DefaultOpenAIModel, []string{
				"gpt-realtime-2.1",
				"gpt-realtime-2.1-mini",
				"gpt-live-1.1",
			})
		case config.ProviderDoubao:
			renderModelVersionWithChips(c.SettingsModelVersion, state.DoubaoModel, config.DefaultDoubaoModel, []string{
				"1.3.0.0",
			})
			if state.DoubaoVoice != nil {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(modelsV042Label(lang, "field_voice")).Style(styleBodyLabel)
					ui.TextInput(state.DoubaoVoice).Placeholder(config.DefaultDoubaoVoice).Style(ccInputStyle, s.Grow(1)).Label("Doubao · " + modelsV042Label(lang, "field_voice"))
				})
			}
		case config.ProviderCustom:
			ui.Dynamic(func() {
				curURL := strings.TrimRight(strings.TrimSpace(signalStr(state.CustomBaseURL)), "/")
				curMod := strings.TrimSpace(signalStr(state.CustomModel))
				allPresets := CustomModelPresets(c)
				expanded := state.ShowMoreCustomPresets != nil && state.ShowMoreCustomPresets.Get()
				const collapsedLimit = 3
				visible := allPresets
				hiddenCount := 0
				if !expanded && len(allPresets) > collapsedLimit {
					visible = make([]CustomModelPreset, 0, collapsedLimit+1)
					visible = append(visible, allPresets[:collapsedLimit]...)
					// Always surface the currently selected preset if it lives beyond the first 3.
					for _, pr := range allPresets[collapsedLimit:] {
						if strings.EqualFold(curURL, pr.BaseURL) && strings.EqualFold(curMod, pr.Model) {
							visible = append(visible, pr)
						} else {
							hiddenCount++
						}
					}
				}
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4)).Children(func() {
					for _, pr := range visible {
						p := pr
						sel := strings.EqualFold(curURL, p.BaseURL) && strings.EqualFold(curMod, p.Model)
						renderPresetChipStyled(p.Label, sel, false, func() {
							state.ApplyCustomPreset(p)
						})
					}
					if state.ShowMoreCustomPresets != nil && len(allPresets) > collapsedLimit {
						if !expanded && hiddenCount > 0 {
							toggleLbl := fmt.Sprintf("%s (+%d)", v050Label(lang, "more_presets"), hiddenCount)
							renderPresetChipStyled(toggleLbl, false, false, func() {
								state.ShowMoreCustomPresets.Set(true)
							})
						} else if expanded {
							renderPresetChipStyled(v050Label(lang, "less_presets"), false, false, func() {
								state.ShowMoreCustomPresets.Set(false)
							})
						}
					}
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
				renderCompactSegmentedControl([]struct{ Value, Label string }{
					{string(config.CustomProtocolOpenAI), c.ProtocolOpenAILabel},
					{string(config.CustomProtocolOpenAIResponses), v050Label(lang, "protocol_openai_responses")},
					{string(config.CustomProtocolAnthropic), c.ProtocolAnthropicLabel},
				}, signalStr(state.CustomProtocol), func(val string) {
					state.CustomProtocol.Set(val)
				})
				ui.Spacer()
				if state.V030 != nil {
					ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.Text(v030Label(lang, "disable_thinking")).Style(styleMutedCaption)
						ui.Switch(state.V030.DisableThinking, "").Label(v030Label(lang, "disable_thinking"))
					})
				}
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Text(c.SettingsCustomBaseURL).Style(styleMutedCaption)
					ui.TextInput(state.CustomBaseURL).Placeholder(config.DefaultCustomBaseURL).Style(ccInputStyle, s.Width(s.Fill)).Label(c.SettingsCustomBaseURL)
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Text(c.SettingsModelVersion).Style(styleMutedCaption)
					ui.TextInput(state.CustomModel).Placeholder(config.DefaultCustomModel).Style(ccInputStyle, s.Width(s.Fill)).Label(c.SettingsModelVersion)
				})
			})
		case config.ProviderMock:
			ui.Text(c.ProviderOfflineNote).Style(styleBodySub)
			// Beginner-friendly 1-click starter CTAs right inside default offline landing card
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Padding(s.Pad(4, 0, 0, 0))).Children(func() {
				ui.Row().Style(stylePrimaryPillBtn, s.NoShrink(true)).Label(v050Label(lang, "beginner_try_free_cloud")).OnClick(func() {
					state.ApplyProfilePreset(config.ProfileFreeCloud)
				}).Children(func() {
					ui.Text(v050Label(lang, "beginner_try_free_cloud")).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
				})
				ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(v050Label(lang, "beginner_try_local")).OnClick(func() {
					if state.ModelsSub != nil {
						state.ModelsSub.Set(ModelsSubLocalEngine)
					}
				}).Children(func() {
					ui.Text(v050Label(lang, "beginner_try_local")).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(tokAccent), s.NoWrap(true))
				})
			})
		}

		// API Key + Instant Save Key + Connectivity Probe (for non-Mock)
		if activeProv != config.ProviderMock {
			renderGlacierDivider()
			sk := state.ActiveSecretKey()
			draftSig := state.KeyDraft
			if state.KeyVault != nil && sk != "" {
				if vs := state.KeyVault.DraftFor(sk); vs != nil {
					draftSig = vs
				}
			}
			isLoopback := activeProv == config.ProviderCustom && config.IsLoopbackEndpoint(signalStr(state.CustomBaseURL))
			renderRoleKeyBlock(ctx, state, lang, c, keyBlockOpts{
				slot:          sk,
				draftSig:      draftSig,
				status:        state.effectivePrimaryKeyStatus(),
				inputLabel:    c.SettingsAPIKey,
				testBtnLabel:  c.SettingsTestConnBtn,
				testingSig:    state.TestingConn,
				connTextSig:   state.ConnResultText,
				connErrSig:    state.ConnResultError,
				loopbackNoKey: isLoopback,
				onTestConn:    func() { runPrimaryConnectionProbe(ctx, state, c) },
				showClearKey:  true,
			})
		}
	})
}

// ============================================================================
// Detail Pane 2: L1 Fast Decision & Routing Strategy (OPTIONAL ENHANCEMENT)
// ============================================================================
func renderDecisionDetailPane(ctx *ui.Context, state *SettingsState, lang Language, c Copy) {
	decRole := modelsV042Label(lang, "role_decision_title")
	ui.Column().Style(styleCard, s.Padding(s.Pad(12, 15)), s.Gap(8)).Children(func() {
		// Header with Optional badge + Cloud Assist Switch
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(v050Label(lang, "rail_decision")).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary))
			renderTinyBadge(v050Label(lang, "badge_optional"), "muted")
			ui.Spacer()
			if state.KeyVault != nil && state.KeyVault.CloudDecisionEnabled != nil {
				ui.Switch(state.KeyVault.CloudDecisionEnabled, "").Label(decRole).OnChange(func() {
					state.setCloudDecisionEnabled(state.KeyVault.CloudDecisionEnabled.Get())
				})
			}
		})
		ui.Text(v050Label(lang, "decision_desc")).Style(s.FontSize(11.5), s.TextColor(tokInkMuted))

		if !state.isCloudDecisionActive() {
			renderGlacierDivider()
			ui.Row().Style(s.Width(s.Fill), s.Padding(s.Pad(10, 12)), s.Radius(11), s.Background(tokSurfaceSubtle), s.BorderWidth(1), s.BorderColor(tokBorder), s.Gap(10), s.Align(s.Center)).Children(func() {
				renderIconTile(iconShield, tokStatusOKBg, tokStatusOKFg)
				ui.Text(modelsV042Label(lang, "role_decision_off")).Style(s.FontSize(12.5), s.TextColor(tokInkSecondary), s.Grow(1))
			})
			return
		}

		// Visual Side-by-Side Routing Strategy Explanation Cards (Solves User Issue #2!)
		curStrat := config.DecisionStrategy(signalStr(state.DecisionStrategy))
		if curStrat == config.DecisionStrategyLocalOnly {
			curStrat = config.DecisionStrategyLocalFirst
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Stretch)).Children(func() {
			renderStrategyExplainCard(
				v050Label(lang, "strategy_local_first_title"),
				v050Label(lang, "strategy_local_first_tag"),
				v050Label(lang, "strategy_local_first_desc"),
				curStrat == config.DecisionStrategyLocalFirst,
				"ok",
				func() { state.DecisionStrategy.Set(string(config.DecisionStrategyLocalFirst)) },
			)
			renderStrategyExplainCard(
				v050Label(lang, "strategy_hybrid_title"),
				v050Label(lang, "strategy_hybrid_tag"),
				v050Label(lang, "strategy_hybrid_desc"),
				curStrat == config.DecisionStrategyHybrid,
				"accent",
				func() { state.DecisionStrategy.Set(string(config.DecisionStrategyHybrid)) },
			)
		})

		// Explicit Backend Selector (supports arbitrary Custom OpenAI-compat, Gemini, OpenAI, Clef, OpenRouter Jev)
		curBackend := config.DecisionBackend(signalStr(state.DecisionBackend))
		curModel := decisionActiveModelSummary(state)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(5)).Children(func() {
			for _, b := range []struct {
				id    config.DecisionBackend
				label string
			}{
				{config.DecisionBackendGemini, c.DecisionGeminiName},
				{config.DecisionBackendOpenAI, "OpenAI Decisions"},
				{config.DecisionBackendClef, c.DecisionClefName},
				{config.DecisionBackendJev, "OpenRouter Jev"},
				{config.DecisionBackendStructured, c.DecisionStructuredName},
			} {
				bo := b
				renderCompactChip(bo.label, curBackend == bo.id, func() {
					state.DecisionBackend.Set(string(bo.id))
					state.setDecisionConnResult("", false)
					state.refreshAllKeyStatuses()
				})
			}
		})

		// 12+ Curated 2026 Decision Presets (including Free Tier + Jev + Local; Solves User Issue #5!)
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(v050Label(lang, "decision_presets_label")).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(tokInkMuted))
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(5)).Children(func() {
				for _, pr := range config.DecisionPresets() {
					p := pr
					sel := curBackend == p.Backend && strings.EqualFold(curModel, p.Model)
					lbl := p.Label
					if p.FreeTier {
						lbl = p.Label + " · " + v050Label(lang, "badge_free")
					}
					renderPresetChipStyled(lbl, sel, p.FreeTier, func() {
						state.DecisionBackend.Set(string(p.Backend))
						switch p.Backend {
						case config.DecisionBackendGemini:
							state.DecisionGeminiModel.Set(p.Model)
						case config.DecisionBackendOpenAI:
							if state.V030 != nil {
								state.V030.DecisionOpenAIURL.Set(p.BaseURL)
								state.V030.DecisionOpenAIMod.Set(p.Model)
							}
						case config.DecisionBackendClef:
							state.DecisionClefModel.Set(p.Model)
						case config.DecisionBackendJev:
							if state.V030 != nil {
								state.V030.DecisionJevURL.Set(p.BaseURL)
								state.V030.DecisionJevMod.Set(p.Model)
							}
						case config.DecisionBackendStructured:
							state.ApplyDecisionStructuredPreset(CustomModelPreset{
								ID: p.ID, Label: p.Label, Protocol: config.CustomProtocolOpenAI, BaseURL: p.BaseURL, Model: p.Model,
							})
						}
						state.setDecisionConnResult("", false)
						state.refreshAllKeyStatuses()
					})
				}
			})
		})

		// Editable Model ID & Endpoint fields for EVERY Decision backend (Solves User Issue #4!)
		switch curBackend {
		case config.DecisionBackendGemini:
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Text(c.SettingsModelVersion).Style(styleBodyLabel)
				ui.TextInput(state.DecisionGeminiModel).Placeholder(config.DefaultDecisionGeminiModel).Style(ccInputStyle, s.Grow(1)).Label(decRole + " · " + c.SettingsModelVersion)
			})
		case config.DecisionBackendOpenAI:
			if state.V030 != nil {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Text(c.SettingsCustomBaseURL).Style(styleBodyLabel)
					ui.TextInput(state.V030.DecisionOpenAIURL).Placeholder(config.DefaultDecisionOpenAIURL).Style(ccInputStyle, s.Grow(1)).Label(decRole + " · " + c.SettingsCustomBaseURL)
				})
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Text(c.SettingsModelVersion).Style(styleBodyLabel)
					ui.TextInput(state.V030.DecisionOpenAIMod).Placeholder(config.DefaultDecisionOpenAIModel).Style(ccInputStyle, s.Grow(1)).Label(decRole + " · " + c.SettingsModelVersion)
				})
			}
		case config.DecisionBackendClef:
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Text(c.DecisionClefAccountID).Style(styleBodyLabel)
				ui.TextInput(state.DecisionClefAccountID).Placeholder("32-hex Cloudflare Account ID").Style(ccInputStyle, s.Grow(1)).Label(c.DecisionClefAccountID)
			})
			renderModelVersionWithChips(decRole+" · "+c.SettingsModelVersion, state.DecisionClefModel, config.DefaultDecisionClefModel, []string{
				"@cf/cloudflare/clef-flash",
				"@cf/cloudflare/clef-2",
			})
		case config.DecisionBackendJev:
			if state.V030 != nil {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Text(c.SettingsCustomBaseURL).Style(styleBodyLabel)
					ui.TextInput(state.V030.DecisionJevURL).Placeholder(config.DefaultDecisionJevURL).Style(ccInputStyle, s.Grow(1)).Label(decRole + " · " + c.SettingsCustomBaseURL)
				})
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Text(c.SettingsModelVersion).Style(styleBodyLabel)
					ui.TextInput(state.V030.DecisionJevMod).Placeholder(config.DefaultDecisionJevModel).Style(ccInputStyle, s.Grow(1)).Label(decRole + " · " + c.SettingsModelVersion)
				})
			}
		case config.DecisionBackendStructured:
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Text(c.SettingsCustomBaseURL).Style(styleBodyLabel)
				ui.TextInput(state.DecisionStructuredURL).Placeholder(config.DefaultDecisionStructuredURL).Style(ccInputStyle, s.Grow(1)).Label(decRole + " · " + c.SettingsCustomBaseURL)
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Text(c.SettingsModelVersion).Style(styleBodyLabel)
				ui.TextInput(state.DecisionStructuredModel).Placeholder(config.DefaultDecisionStructuredModel).Style(ccInputStyle, s.Grow(1)).Label(decRole + " · " + c.SettingsModelVersion)
			})
		}

		renderGlacierDivider()

		sk := state.ActiveDecisionSecretKey()
		draftSig := state.DecisionKeyDraft
		if state.KeyVault != nil && sk != "" {
			if vs := state.KeyVault.DraftFor(sk); vs != nil {
				draftSig = vs
			}
		}
		isLoopback := (curBackend == config.DecisionBackendStructured && config.IsLoopbackEndpoint(signalStr(state.DecisionStructuredURL))) ||
			(curBackend == config.DecisionBackendOpenAI && state.V030 != nil && config.IsLoopbackEndpoint(signalStr(state.V030.DecisionOpenAIURL))) ||
			(curBackend == config.DecisionBackendJev && state.V030 != nil && config.IsLoopbackEndpoint(signalStr(state.V030.DecisionJevURL)))
		renderRoleKeyBlock(ctx, state, lang, c, keyBlockOpts{
			slot:          sk,
			draftSig:      draftSig,
			status:        state.effectiveDecisionKeyStatus(),
			inputLabel:    decRole + " · " + c.SettingsAPIKey,
			testBtnLabel:  decRole + " · " + c.SettingsTestConnBtn,
			testingSig:    state.DecisionTesting,
			connTextSig:   state.DecisionConnText,
			connErrSig:    state.DecisionConnError,
			loopbackNoKey: isLoopback,
			onTestConn:    func() { runDecisionConnectionProbe(ctx, state, c) },
			showClearKey:  true,
		})
	})
}

func renderStrategyExplainCard(title, tag, desc string, selected bool, tagTone string, onClick func()) {
	bg := tokSurfaceSubtle
	bd := tokBorder
	bw := float32(1)
	prefix := "○ "
	if selected {
		bg = s.LightDark(s.Hex("#F5F9FF"), s.RGBA(37, 99, 235, 0.14))
		bd = tokAccent
		bw = 1.5
		prefix = "● "
	}
	st := s.Of(
		s.Grow(1),
		s.MinWidth(0),
		s.Padding(s.Pad(7, 9)),
		s.Gap(3),
		s.Radius(10),
		s.Background(bg),
		s.BorderWidth(bw),
		s.BorderColor(bd),
		s.Cursor(s.CursorPointer),
		s.Hover(s.BorderColor(tokAccent)),
	)
	ui.Column().Style(st).Label(title).AccessSelected(selected).OnClick(onClick).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(prefix+title).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary), s.Grow(1), s.MinWidth(0), s.NoWrap(true))
			renderTinyBadge(tag, tagTone)
		})
		ui.Text(desc).Style(s.FontSize(11.5), s.TextColor(tokInkSecondary))
	})
}

// ============================================================================
// Detail Pane 3: L3 Complex Task Planner (OPTIONAL ENHANCEMENT)
// ============================================================================
func renderPlannerDetailPane(ctx *ui.Context, state *SettingsState, lang Language, c Copy) {
	plannerRole := modelsV042Label(lang, "role_planner_title")
	ui.Column().Style(styleCard, s.Gap(12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(v050Label(lang, "rail_planner")).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary))
			renderTinyBadge(v050Label(lang, "badge_optional"), "muted")
			ui.Spacer()
			ui.Switch(state.PlannerEnabled, "").Label(plannerRole)
		})
		ui.Text(v050Label(lang, "planner_desc")).Style(styleMutedCaption)

		if state.PlannerEnabled == nil || !state.PlannerEnabled.Get() {
			renderGlacierDivider()
			ui.Text(modelsV042Label(lang, "role_planner_off")).Style(styleBodySub)
			return
		}

		renderGlacierDivider()

		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Text(v050Label(lang, "quick_presets_hint")).Style(styleMutedCaption)
			curURL := strings.TrimRight(strings.TrimSpace(signalStr(state.PlannerBaseURL)), "/")
			curMod := strings.TrimSpace(signalStr(state.PlannerModel))
			ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
				for _, pr := range PlannerPresets(c) {
					p := pr
					sel := strings.EqualFold(curURL, p.BaseURL) && strings.EqualFold(curMod, p.Model)
					isFree := p.ID == "gemini_free" || p.ID == "siliconflow"
					renderPresetChipStyled(p.Label, sel, isFree, func() {
						state.ApplyPlannerPreset(p)
					})
				}
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
			ui.Text(c.SettingsCustomProtocol).Style(styleMutedCaption)
			renderCompactSegmentedControl([]struct{ Value, Label string }{
				{string(config.CustomProtocolOpenAI), c.ProtocolOpenAILabel},
				{string(config.CustomProtocolOpenAIResponses), v050Label(lang, "protocol_openai_responses")},
				{string(config.CustomProtocolAnthropic), c.ProtocolAnthropicLabel},
			}, signalStr(state.PlannerProtocol), func(val string) {
				state.PlannerProtocol.Set(val)
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Text(c.SettingsCustomBaseURL).Style(styleMutedCaption)
				ui.TextInput(state.PlannerBaseURL).Placeholder(config.DefaultPlannerBaseURL).Style(ccInputStyle, s.Width(s.Fill)).Label(plannerRole + " · " + c.SettingsCustomBaseURL)
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Text(c.SettingsModelVersion).Style(styleMutedCaption)
				ui.TextInput(state.PlannerModel).Placeholder(config.DefaultPlannerModel).Style(ccInputStyle, s.Width(s.Fill)).Label(plannerRole + " · " + c.SettingsModelVersion)
			})
		})

		renderGlacierDivider()

		isLoopback := config.IsLoopbackEndpoint(signalStr(state.PlannerBaseURL))
		renderRoleKeyBlock(ctx, state, lang, c, keyBlockOpts{
			slot:          config.SecretKeyPlannerAPIKey,
			draftSig:      state.PlannerKeyDraft,
			status:        state.effectivePlannerKeyStatus(),
			inputLabel:    plannerRole + " · " + c.SettingsAPIKey,
			testBtnLabel:  plannerRole + " · " + c.SettingsTestConnBtn,
			testingSig:    state.PlannerTesting,
			connTextSig:   state.PlannerConnText,
			connErrSig:    state.PlannerConnError,
			loopbackNoKey: isLoopback,
			onTestConn:    func() { runPlannerConnectionProbe(ctx, state, c) },
			showClearKey:  true,
		})
	})
}

// ============================================================================
// Detail Pane 4: L2 Visual Grounding (OPTIONAL ENHANCEMENT)
// ============================================================================
func renderGroundingDetailPane(ctx *ui.Context, state *SettingsState, lang Language, c Copy) {
	if state.V030 == nil {
		return
	}
	grdRole := modelsV042Label(lang, "role_grounding_title")
	ui.Column().Style(styleCard, s.Gap(12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(v050Label(lang, "rail_grounding")).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary))
			renderTinyBadge(v050Label(lang, "badge_optional"), "muted")
			ui.Spacer()
			ui.Switch(state.V030.GroundingEnabled, "").Label(grdRole)
		})
		ui.Text(v050Label(lang, "grounding_desc")).Style(styleMutedCaption)

		if !state.V030.GroundingEnabled.Get() {
			renderGlacierDivider()
			ui.Text(modelsV042Label(lang, "role_grounding_off")).Style(styleBodySub)
			return
		}

		renderGlacierDivider()

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(v030Label(lang, "grounding_mode")).Style(styleBodyLabel)
			ui.Spacer()
			renderSegmentedControl([]struct{ Value, Label string }{
				{string(config.GroundingModeAXOnly), "OS AX"},
				{string(config.GroundingModeAXThenVLM), "AX + VLM"},
				{string(config.GroundingModeVLMOnly), "VLM Only"},
			}, state.V030.GroundingMode.Get(), func(val string) {
				state.V030.GroundingMode.Set(val)
			})
		})

		ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
			for _, pr := range []struct {
				label, url, model string
			}{
				{"Local Built-in Qwen3-VL 4B", "http://127.0.0.1:18492/v1", config.DefaultOllamaVisionModel},
				{"Ollama Qwen3-VL 4B", "http://127.0.0.1:11434/v1", config.DefaultOllamaVisionModel},
				{"Ollama Gemma 4 E4B", "http://127.0.0.1:11434/v1", config.DefaultOllamaPlannerModel},
				{"SiliconFlow Qwen3-VL", "https://api.siliconflow.cn/v1", "Qwen/Qwen3-VL-8B-Instruct"},
			} {
				p := pr
				sel := strings.EqualFold(strings.TrimRight(signalStr(state.V030.GroundingBaseURL), "/"), p.url) &&
					strings.EqualFold(signalStr(state.V030.GroundingModel), p.model)
				renderCompactChip(p.label, sel, func() {
					state.V030.GroundingBaseURL.Set(p.url)
					state.V030.GroundingModel.Set(p.model)
					state.refreshAllKeyStatuses()
				})
			}
		})

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(modelsV042Label(lang, "field_base_url")).Style(styleBodyLabel)
			ui.TextInput(state.V030.GroundingBaseURL).Placeholder(config.DefaultGroundingBaseURL).Style(ccInputStyle, s.Grow(1)).Label(grdRole + " · " + modelsV042Label(lang, "field_base_url"))
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(modelsV042Label(lang, "field_vision_model")).Style(styleBodyLabel)
			ui.TextInput(state.V030.GroundingModel).Placeholder(config.DefaultGroundingModel).Style(ccInputStyle, s.Grow(1)).Label(modelsV042Label(lang, "field_vision_model"))
		})

		// Honest guidance note: OS AX handles standard UIs for free today (Codex P2-9).
		ui.Text(v050Label(lang, "grounding_planned_note")).Style(styleMutedCaption)

		// Dedicated or reused Key input for Grounding
		renderGlacierDivider()
		grdURL := signalStr(state.V030.GroundingBaseURL)
		renderRoleKeyBlock(ctx, state, lang, c, keyBlockOpts{
			slot:          config.SecretKeyGroundingAPIKey,
			draftSig:      state.KeyVault.DraftFor(config.SecretKeyGroundingAPIKey),
			status:        state.effectiveURLSlotKeyStatus(config.SecretKeyGroundingAPIKey, grdURL),
			inputLabel:    v050Label(lang, "grounding_key_label"),
			testBtnLabel:  grdRole + " · " + c.SettingsTestConnBtn,
			testingSig:    state.GroundingTesting,
			connTextSig:   state.GroundingConnText,
			connErrSig:    state.GroundingConnError,
			loopbackNoKey: config.IsLoopbackEndpoint(grdURL),
			onTestConn: func() {
				runRoleEndpointProbe(ctx, state, c, "grounding", config.SecretKeyGroundingAPIKey, config.CustomProtocolOpenAI, signalStr(state.V030.GroundingBaseURL), state.GroundingTesting, state.GroundingConnText, state.GroundingConnError)
			},
			showClearKey: true,
		})
	})
}

// ============================================================================
// Detail Pane 5: Standalone Speech STT/TTS (OPTIONAL ENHANCEMENT)
// ============================================================================
func renderSpeechDetailPane(ctx *ui.Context, state *SettingsState, lang Language, c Copy) {
	if state.V030 == nil {
		return
	}
	ui.Column().Style(styleCard, s.Gap(12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(v050Label(lang, "rail_speech")).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary))
			renderTinyBadge(v050Label(lang, "badge_optional"), "muted")
		})
		ui.Text(v050Label(lang, "speech_desc")).Style(styleMutedCaption)

		renderGlacierDivider()

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(v030Label(lang, "text_only_mute")).Style(styleBodyLabel, s.Grow(1))
			ui.Switch(state.V030.RealtimeTextOnly, "").Label(v030Label(lang, "text_only_mute"))
		})

		renderGlacierDivider()

		// STT block
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(v030Label(lang, "stt_title")).Style(styleBodyLabel, s.Grow(1))
			ui.Switch(state.V030.STTEnabled, "").Label(v030Label(lang, "stt_title")).OnChange(func() {
				if state.V030.STTEnabled.Get() && (state.V030.STTProvider.Get() == "" || state.V030.STTProvider.Get() == string(config.SpeechSTTNone)) {
					state.V030.STTProvider.Set(string(config.SpeechSTTLocalWhisper))
				}
			})
		})
		if state.V030.STTEnabled.Get() {
			ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
				renderCompactChip("Local Whisper", state.V030.STTProvider.Get() == string(config.SpeechSTTLocalWhisper), func() {
					state.V030.STTProvider.Set(string(config.SpeechSTTLocalWhisper))
					state.V030.STTBaseURL.Set(config.DefaultSTTBaseURL)
					state.V030.STTModel.Set(config.DefaultSTTModel)
				})
				renderPresetChipStyled("Groq Whisper v3 · "+v050Label(lang, "badge_free"), strings.Contains(signalStr(state.V030.STTBaseURL), "api.groq.com"), true, func() {
					state.V030.STTProvider.Set(string(config.SpeechSTTOpenAICompat))
					state.V030.STTBaseURL.Set("https://api.groq.com/openai/v1")
					state.V030.STTModel.Set("whisper-large-v3")
				})
				renderCompactChip("OpenAI Whisper", strings.Contains(signalStr(state.V030.STTBaseURL), "api.openai.com"), func() {
					state.V030.STTProvider.Set(string(config.SpeechSTTOpenAICompat))
					state.V030.STTBaseURL.Set("https://api.openai.com/v1")
					state.V030.STTModel.Set("gpt-4o-mini-transcribe")
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Text(modelsV042Label(lang, "field_base_url")).Style(styleBodyLabel)
				ui.TextInput(state.V030.STTBaseURL).Placeholder(config.DefaultSTTBaseURL).Style(ccInputStyle, s.Grow(1)).Label("STT · " + modelsV042Label(lang, "field_base_url"))
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Text(modelsV042Label(lang, "field_model")).Style(styleBodyLabel)
				ui.TextInput(state.V030.STTModel).Placeholder(config.DefaultSTTModel).Style(ccInputStyle, s.Grow(1)).Label("STT · " + modelsV042Label(lang, "field_model"))
			})
			sttURL := signalStr(state.V030.STTBaseURL)
			renderRoleKeyBlock(ctx, state, lang, c, keyBlockOpts{
				slot:          config.SecretKeySTTAPIKey,
				draftSig:      state.KeyVault.DraftFor(config.SecretKeySTTAPIKey),
				status:        state.effectiveURLSlotKeyStatus(config.SecretKeySTTAPIKey, sttURL),
				inputLabel:    v050Label(lang, "stt_key_label"),
				testBtnLabel:  "STT · " + c.SettingsTestConnBtn,
				testingSig:    state.STTTesting,
				connTextSig:   state.STTConnText,
				connErrSig:    state.STTConnError,
				loopbackNoKey: config.IsLoopbackEndpoint(sttURL),
				onTestConn: func() {
					runRoleEndpointProbe(ctx, state, c, "stt", config.SecretKeySTTAPIKey, config.CustomProtocolOpenAI, signalStr(state.V030.STTBaseURL), state.STTTesting, state.STTConnText, state.STTConnError)
				},
				showClearKey: true,
			})
		}

		renderGlacierDivider()

		// TTS block
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(v030Label(lang, "tts_title")).Style(styleBodyLabel, s.Grow(1))
			ui.Switch(state.V030.TTSEnabled, "").Label(v030Label(lang, "tts_title")).OnChange(func() {
				if state.V030.TTSEnabled.Get() && (state.V030.TTSProvider.Get() == "" || state.V030.TTSProvider.Get() == string(config.SpeechTTSNone)) {
					state.V030.TTSProvider.Set(string(config.SpeechTTSOpenAICompat))
				}
			})
		})
		if state.V030.TTSEnabled.Get() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Text(modelsV042Label(lang, "field_tts_provider")).Style(styleBodyLabel)
				ui.Spacer()
				renderSegmentedControl([]struct{ Value, Label string }{
					{string(config.SpeechTTSOpenAICompat), "OpenAI Compat"},
					{string(config.SpeechTTSLocalHTTP), "Local HTTP"},
				}, state.V030.TTSProvider.Get(), func(val string) {
					state.V030.TTSProvider.Set(val)
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Text(modelsV042Label(lang, "field_base_url")).Style(styleBodyLabel)
				ui.TextInput(state.V030.TTSBaseURL).Placeholder(config.DefaultTTSBaseURL).Style(ccInputStyle, s.Grow(1)).Label("TTS · " + modelsV042Label(lang, "field_base_url"))
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Text(modelsV042Label(lang, "field_model")).Style(styleBodyLabel)
				ui.TextInput(state.V030.TTSModel).Placeholder(config.DefaultTTSModel).Style(ccInputStyle, s.Grow(1)).Label("TTS · " + modelsV042Label(lang, "field_model"))
				ui.Text(modelsV042Label(lang, "field_voice")).Style(styleBodySub)
				ui.TextInput(state.V030.TTSVoice).Placeholder(config.DefaultTTSVoice).Style(ccInputStyle, s.Width(96)).Label("TTS · " + modelsV042Label(lang, "field_voice"))
			})
			ttsURL := signalStr(state.V030.TTSBaseURL)
			renderRoleKeyBlock(ctx, state, lang, c, keyBlockOpts{
				slot:          config.SecretKeyTTSAPIKey,
				draftSig:      state.KeyVault.DraftFor(config.SecretKeyTTSAPIKey),
				status:        state.effectiveURLSlotKeyStatus(config.SecretKeyTTSAPIKey, ttsURL),
				inputLabel:    v050Label(lang, "tts_key_label"),
				testBtnLabel:  "TTS · " + c.SettingsTestConnBtn,
				testingSig:    state.TTSTesting,
				connTextSig:   state.TTSConnText,
				connErrSig:    state.TTSConnError,
				loopbackNoKey: config.IsLoopbackEndpoint(ttsURL),
				onTestConn: func() {
					runRoleEndpointProbe(ctx, state, c, "tts", config.SecretKeyTTSAPIKey, config.CustomProtocolOpenAI, signalStr(state.V030.TTSBaseURL), state.TTSTesting, state.TTSConnText, state.TTSConnError)
				},
				showClearKey: true,
			})
		}
	})
}

// ============================================================================
// Detail Pane 6: Built-in Local Engine Manager (Proto 05 view inside Proto 02)
// ============================================================================
func renderLocalEngineDetailPane(ctx *ui.Context, state *SettingsState, lang Language, c Copy) {
	sec := state.LocalLLM
	if sec == nil {
		return
	}
	snap := sec.Snapshot()
	isZH := lang == LangZH || lang == LangZHTW

	post := func(fn func()) {
		if ctx != nil {
			ctx.Post(fn)
		} else {
			fn()
		}
	}

	refreshLocal := func() {
		if sec.Busy.Get() {
			return
		}
		sec.Busy.Set(true)
		gen := sec.NextSnapshotGen()
		go func() {
			reqCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			prev := sec.Snapshot()
			next := prev
			var err error
			if sec.OnRefreshStatus != nil {
				if fetched, ferr := sec.OnRefreshStatus(reqCtx); ferr == nil {
					next = fetched
				} else {
					err = ferr
				}
			}
			olOK, olModels, lmOK, lmModels := ProbeExternalLocalServers(reqCtx)
			next.OllamaReachable = olOK
			next.OllamaModels = olModels
			next.LMStudioReachable = lmOK
			next.LMStudioModels = lmModels
			post(func() {
				sec.Busy.Set(false)
				sec.SetSnapshotIfLatest(gen, next)
				if next.DownloadingID != "" {
					sec.StartDownloadPolling(post)
				}
				if err != nil {
					sec.StatusError.Set(true)
					sec.StatusMessage.Set(err.Error())
				} else {
					sec.StatusError.Set(false)
					sec.StatusMessage.Set("")
				}
			})
		}()
	}

	ui.Column().Style(styleCard, s.Gap(12)).Children(func() {
		// Banner header: Package Flavor (Thin vs Bundled) + Running state + Accelerator
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(v050Label(lang, "local_title")).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary), s.Grow(1), s.MinWidth(0))
			if snap.PackageFlavor == "bundled" {
				renderTinyBadge(v050Label(lang, "local_flavor_bundled"), "purple")
			} else {
				renderTinyBadge(v050Label(lang, "local_flavor_thin"), "accent")
			}
		})
		ui.Text(v050Label(lang, "local_desc")).Style(styleMutedCaption)
		ui.Box().Style(s.Width(s.Fill), s.Padding(s.Pad(7, 10)), s.Radius(9), s.Background(tokSurfaceSubtle), s.BorderWidth(1), s.BorderColor(tokBorder)).Children(func() {
			ui.Text(v050Label(lang, "local_quickstart_steps")).Style(s.FontSize(11.5), s.TextColor(tokInkSecondary))
		})

		// Engine Control Strip
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(s.Pad(10, 12)),
			s.Radius(11),
			s.Background(s.LightDark(s.Hex("#F5F3FF"), s.RGBA(124, 58, 237, 0.14))),
			s.BorderWidth(1),
			s.BorderColor(s.LightDark(s.Hex("#DDD6FE"), s.RGBA(167, 139, 250, 0.30))),
			s.Align(s.Center),
			s.Gap(8),
			s.Wrap(true),
		).Children(func() {
			if snap.Running {
				renderTinyBadge(v050Label(lang, "local_running")+" · "+snap.LoopbackBaseURL, "ok")
			} else {
				renderTinyBadge(v050Label(lang, "local_stopped"), "muted")
			}
			if snap.AcceleratorLabel != "" {
				renderTinyBadge(snap.AcceleratorLabel, "purple")
			}
			ui.Spacer()
			ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(v050Label(lang, "local_detect_btn")).OnClick(refreshLocal).Children(func() {
				ui.Text(v050Label(lang, "local_detect_btn")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
			})
			if snap.Running {
				ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(v050Label(lang, "local_stop_btn")).OnClick(func() {
					if sec.OnStopEngine == nil || sec.Busy.Get() {
						return
					}
					sec.Busy.Set(true)
					go func() {
						reqCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						defer cancel()
						next, err := sec.OnStopEngine(reqCtx)
						post(func() {
							sec.Busy.Set(false)
							if err == nil {
								sec.SetSnapshot(next)
							} else {
								sec.StatusError.Set(true)
								sec.StatusMessage.Set(err.Error())
							}
						})
					}()
				}).Children(func() {
					ui.Text(v050Label(lang, "local_stop_btn")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
				})
			} else if sec.OnStartEngine != nil {
				ui.Row().Style(stylePrimaryPillBtn, s.NoShrink(true)).Label(v050Label(lang, "local_start_btn")).OnClick(func() {
					if sec.Busy.Get() {
						return
					}
					sec.Busy.Set(true)
					modelID := sec.ActiveModelID.Get()
					customGGUF := sec.CustomGGUFPath.Get()
					customMM := sec.CustomMMProjPath.Get()
					accel := config.LocalAccelerator(sec.Accelerator.Get())
					port := sec.Port
					ctxSize := sec.ContextSize
					go func() {
						reqCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
						defer cancel()
						next, err := sec.OnStartEngine(reqCtx, modelID, customGGUF, customMM, accel, port, ctxSize)
						post(func() {
							sec.Busy.Set(false)
							if err == nil {
								prev := sec.Snapshot()
								next.OllamaReachable = prev.OllamaReachable
								next.OllamaModels = prev.OllamaModels
								next.LMStudioReachable = prev.LMStudioReachable
								next.LMStudioModels = prev.LMStudioModels
								sec.SetSnapshot(next)
								sec.StatusError.Set(false)
								sec.StatusMessage.Set("")
							} else {
								sec.StatusError.Set(true)
								sec.StatusMessage.Set(err.Error())
							}
						})
					}()
				}).Children(func() {
					ui.Text(v050Label(lang, "local_start_btn")).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
				})
			}
			// 1-Click Use Local Built-in as Primary Model (resolves live running URL + served alias when active; Codex P2-2 / Pi S2 P2-5)
			ui.Row().Style(stylePrimaryPillBtn, s.NoShrink(true)).Label(v050Label(lang, "local_use_primary")).OnClick(func() {
				baseURL := snap.LoopbackBaseURL
				if baseURL == "" {
					p := sec.Port
					if p < 1024 || p > 65535 {
						p = config.DefaultEmbeddedLocalPort
					}
					baseURL = fmt.Sprintf("http://127.0.0.1:%d/v1", p)
				}
				served := snap.ServedAlias
				if served == "" {
					served = config.DefaultOllamaVisionModel
					if spec, ok := config.LookupLocalModel(sec.ActiveModelID.Get()); ok {
						served = spec.ServedModelName
					}
				}
				state.Provider.Set(string(config.ProviderCustom))
				state.ApplyCustomPreset(CustomModelPreset{
					ID: "local_embedded", Label: "Local Built-in", Protocol: config.CustomProtocolOpenAI, BaseURL: baseURL, Model: served,
				})
				sec.Enabled.Set(true)
				sec.RuntimeMode.Set(string(config.LocalRuntimeEmbedded))
				if snap.Running {
					state.setFeedback(v050Label(lang, "local_use_primary")+": "+served, false)
				} else {
					state.setFeedback(v050Label(lang, "local_start_first_hint"), false)
				}
			}).Children(func() {
				ui.Text(v050Label(lang, "local_use_primary")).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
			})
		})

		if !snap.LauncherConnected {
			ui.Text(v050Label(lang, "local_no_launcher")).Style(styleMutedCaption)
		}

		// Mirror toggle & honest 2-option Accelerator selector (Auto GPU -ngl 99 vs CPU Only -ngl 0; Codex P2-6)
		curAccel := string(config.LocalAccelAuto)
		if config.LocalAccelerator(sec.Accelerator.Get()) == config.LocalAccelCPU {
			curAccel = string(config.LocalAccelCPU)
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(10)).Children(func() {
			renderSegmentedControl([]struct{ Value, Label string }{
				{string(config.LocalAccelAuto), v050Label(lang, "local_accel_auto")},
				{string(config.LocalAccelCPU), v050Label(lang, "local_accel_cpu")},
			}, curAccel, func(val string) {
				sec.Accelerator.Set(val)
			})
			ui.Spacer()
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(v050Label(lang, "local_mirror_toggle")).Style(styleMutedCaption)
				ui.Switch(sec.MirrorEnabled, "").Label(v050Label(lang, "local_mirror_toggle"))
			})
		})

		renderGlacierDivider()

		// Curated GGUF + mmproj Vision Models Catalog
		activeModelID := sec.ActiveModelID.Get()
		for _, spec := range config.CuratedLocalModels() {
			sp := spec
			isSel := strings.EqualFold(activeModelID, sp.ID)
			isDownloaded := slices.Contains(snap.DownloadedModels, sp.ID)
			isDownloading := snap.DownloadingID == sp.ID
			bg := tokSurface
			bd := tokBorder
			if isSel {
				bg = s.LightDark(s.Hex("#F5F9FF"), s.RGBA(37, 99, 235, 0.14))
				bd = tokAccent
			}
			summary := sp.SummaryEN
			if isZH {
				summary = sp.SummaryZH
			}
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(s.Pad(9, 11)),
				s.Radius(11),
				s.Background(bg),
				s.BorderWidth(1),
				s.BorderColor(bd),
				s.Align(s.Center),
				s.Gap(10),
			).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
						ui.Text(sp.DisplayName).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary))
						renderTinyBadge(sp.SizeGB+" · "+sp.License, "muted")
						if isDownloaded {
							renderTinyBadge(v050Label(lang, "local_downloaded"), "ok")
						} else if isDownloading {
							renderTinyBadge(fmt.Sprintf("%d%%", snap.DownloadPercent), "warn")
						}
					})
					ui.Text(summary).Style(s.FontSize(11.5), s.TextColor(tokInkSecondary))
				})
				if isDownloading && sec.OnCancelDownload != nil {
					// Interactive Cancel Download button — never blocked by Busy (ZCode P1-1 / Codex P2-3).
					ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(v050Label(lang, "local_cancel_btn")).OnClick(func() {
						go func() {
							reqCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
							defer cancel()
							next, err := sec.OnCancelDownload(reqCtx)
							post(func() {
								sec.StopPolling()
								if err == nil {
									prev := sec.Snapshot()
									next.OllamaReachable = prev.OllamaReachable
									next.OllamaModels = prev.OllamaModels
									next.LMStudioReachable = prev.LMStudioReachable
									next.LMStudioModels = prev.LMStudioModels
									sec.SetSnapshot(next)
									sec.StatusError.Set(false)
									sec.StatusMessage.Set("")
								} else {
									sec.StatusError.Set(true)
									sec.StatusMessage.Set(err.Error())
								}
							})
						}()
					}).Children(func() {
						ui.Text(v050Label(lang, "local_cancel_btn")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokStatusDangerFg), s.NoWrap(true))
					})
				} else if isDownloaded {
					ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(sp.ID).OnClick(func() {
						sec.ActiveModelID.Set(sp.ID)
					}).Children(func() {
						lbl := v050Label(lang, "local_selected_badge")
						if !isSel {
							lbl = v050Label(lang, "local_select_model_btn")
						}
						ui.Text(lbl).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
					})
				} else if sec.OnDownloadModel != nil {
					ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(v050Label(lang, "local_download_btn") + " " + sp.ID).Disabled(snap.DownloadingID != "").OnClick(func() {
						if snap.DownloadingID != "" || sec.Busy.Get() {
							return
						}
						sec.ActiveModelID.Set(sp.ID)
						sec.Busy.Set(true)
						useMirror := sec.MirrorEnabled.Get()
						go func() {
							// Async launcher RPC returns immediately (<5ms), then StartDownloadPolling tracks live progress!
							reqCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
							defer cancel()
							next, err := sec.OnDownloadModel(reqCtx, sp.ID, useMirror)
							post(func() {
								sec.Busy.Set(false)
								if err == nil {
									prev := sec.Snapshot()
									next.OllamaReachable = prev.OllamaReachable
									next.OllamaModels = prev.OllamaModels
									next.LMStudioReachable = prev.LMStudioReachable
									next.LMStudioModels = prev.LMStudioModels
									sec.SetSnapshot(next)
									sec.StatusError.Set(false)
									sec.StatusMessage.Set("")
									if next.DownloadingID != "" {
										sec.StartDownloadPolling(post)
									}
								} else {
									sec.StatusError.Set(true)
									sec.StatusMessage.Set(err.Error())
								}
							})
						}()
					}).Children(func() {
						ui.Text(v050Label(lang, "local_download_btn")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokAccent), s.NoWrap(true))
					})
				} else {
					ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(sp.ID).OnClick(func() {
						sec.ActiveModelID.Set(sp.ID)
					}).Children(func() {
						ui.Text(sp.ServedModelName).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkSecondary), s.NoWrap(true))
					})
				}
			})
		}

		// Custom local GGUF + mmproj paths
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.TextInput(sec.CustomGGUFPath).Placeholder(v050Label(lang, "local_custom_gguf")).Style(ccInputStyle, s.Grow(1)).Label(v050Label(lang, "local_custom_gguf"))
			ui.TextInput(sec.CustomMMProjPath).Placeholder(v050Label(lang, "local_custom_mmproj")).Style(ccInputStyle, s.Grow(1)).Label(v050Label(lang, "local_custom_mmproj"))
		})

		// External Ollama & LM Studio Discovery (disabled with clear status when not running; Pi S2 P2-5)
		renderGlacierDivider()
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(8)).Children(func() {
			ollamaText := "Ollama (127.0.0.1:11434)"
			if snap.OllamaReachable {
				if len(snap.OllamaModels) > 0 {
					ollamaText += ": " + strings.Join(snap.OllamaModels[:min(3, len(snap.OllamaModels))], ", ")
				} else {
					ollamaText += " ✓"
				}
			} else {
				ollamaText += " · " + v050Label(lang, "local_service_offline")
			}
			ui.Text(ollamaText).Style(s.FontSize(12), s.TextColor(tokInkSecondary), s.Grow(1), s.MinWidth(0))
			ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(v050Label(lang, "local_use_ollama")).Disabled(!snap.OllamaReachable).OnClick(func() {
				if !snap.OllamaReachable {
					return
				}
				model := config.DefaultOllamaVisionModel
				if len(snap.OllamaModels) > 0 {
					model = snap.OllamaModels[0]
				}
				state.Provider.Set(string(config.ProviderCustom))
				state.ApplyCustomPreset(CustomModelPreset{
					ID: "ollama", Label: "Ollama", Protocol: config.CustomProtocolOpenAI, BaseURL: "http://127.0.0.1:11434/v1", Model: model,
				})
				sec.RuntimeMode.Set(string(config.LocalRuntimeOllama))
				state.setFeedback("Ollama: "+model, false)
			}).Children(func() {
				col := tokInkPrimary
				if !snap.OllamaReachable {
					col = tokInkMuted
				}
				ui.Text(v050Label(lang, "local_use_ollama")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(col), s.NoWrap(true))
			})
			ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(v050Label(lang, "local_use_lmstudio")).Disabled(!snap.LMStudioReachable).OnClick(func() {
				if !snap.LMStudioReachable {
					return
				}
				model := config.DefaultOllamaVisionModel
				if len(snap.LMStudioModels) > 0 {
					model = snap.LMStudioModels[0]
				}
				state.Provider.Set(string(config.ProviderCustom))
				state.ApplyCustomPreset(CustomModelPreset{
					ID: "lmstudio", Label: "LM Studio", Protocol: config.CustomProtocolOpenAI, BaseURL: "http://127.0.0.1:1234/v1", Model: model,
				})
				sec.RuntimeMode.Set(string(config.LocalRuntimeLMStudio))
				state.setFeedback("LM Studio: "+model, false)
			}).Children(func() {
				col := tokInkPrimary
				if !snap.LMStudioReachable {
					col = tokInkMuted
				}
				ui.Text(v050Label(lang, "local_use_lmstudio")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(col), s.NoWrap(true))
			})
		})

		if msg := strings.TrimSpace(sec.StatusMessage.Get()); msg != "" {
			col := tokStatusOKFg
			if sec.StatusError.Get() {
				col = tokStatusDangerFg
			}
			ui.Text(msg).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(col))
		}
	})
}

// ============================================================================
// Detail Pane 7: Unified Provider Key Vault (Proto 03 view inside Proto 02)
// ============================================================================
func renderVendorKeyVaultSubTab(state *SettingsState, c Copy) {
	lang := state.Lang.Get()
	if state.KeyVault == nil {
		return
	}

	ui.Column().Style(styleCard, s.Gap(12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(v050Label(lang, "rail_key_vault")).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary))
				ui.Text(modelsV042Label(lang, "keys_intro")).Style(styleMutedCaption)
			})
			ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(v050Label(lang, "refresh_keychain")).OnClick(func() {
				if state.OnRefreshKeychain != nil {
					state.OnRefreshKeychain()
				}
				state.refreshAllKeyStatuses()
			}).Children(func() {
				ui.Text(v050Label(lang, "refresh_keychain")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
			})
		})

		renderGlacierDivider()

		for i, entry := range canonicalVendorVaultEntries {
			e := entry
			if i > 0 {
				renderGlacierDivider()
			}
			draftSig := state.KeyVault.Drafts[e.Key]
			vendorName := modelsV042Label(lang, e.ID)
			rolesText := modelsV042Label(lang, e.Roles)
			saved, unavail := state.querySecretSlot(e.Key)

			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					renderIconTile(e.Icon, e.Tint, e.Fg)
					ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Text(vendorName).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(tokInkPrimary))
							if e.FreeTier {
								renderTinyBadge(v050Label(lang, "badge_free"), "ok")
							}
						})
						ui.Text(rolesText).Style(styleMutedCaption)
					})
					if unavail {
						renderTinyBadge(modelsV042Label(lang, "key_unavailable"), "warn")
					} else if saved {
						renderTinyBadge(v050Label(lang, "saved_in_keychain"), "ok")
					} else {
						renderTinyBadge(c.SettingsKeyNotSet, "muted")
					}
				})

				placeholder := modelsV042Label(lang, "key_enter_placeholder")
				if saved {
					placeholder = modelsV042Label(lang, "key_saved_placeholder")
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.TextInput(draftSig).Password(true).Placeholder(placeholder).Style(ccInputStyle, s.Grow(1)).Label(vendorName)
					ui.Dynamic(func() {
						hasDraft := draftSig != nil && strings.TrimSpace(draftSig.Get()) != ""
						if hasDraft {
							ui.Row().Style(stylePrimaryPillBtn, s.NoShrink(true)).Label(v050Label(lang, "save_key_now") + " " + vendorName).OnClick(func() {
								_ = state.SaveSlotKeyFromDraft(e.Key)
							}).Children(func() {
								ui.Text(v050Label(lang, "save_key_now")).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
							})
						}
						if saved || hasDraft {
							ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(c.SettingsClearKey + " " + vendorName).OnClick(func() {
								state.clearDraftForSlot(e.Key)
								if state.OnClearKey != nil && saved {
									if err := state.OnClearKey(e.Key); err != nil {
										state.setFeedback(localizedSettingsError(state.Lang.Get(), err), true)
										return
									}
									if sig := state.KeyVault.Configured[e.Key]; sig != nil {
										sig.Set(false)
									}
									state.credRev.Add(1)
									state.decCredRev.Add(1)
									state.planCredRev.Add(1)
									state.invalidateAllProbes()
									state.refreshAllKeyStatuses()
									state.setFeedback(c.SettingsKeyNotSet, false)
								}
							}).Children(func() {
								ui.Text(c.SettingsClearKey).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkSecondary), s.NoWrap(true))
							})
						}
					})
				})
			})
		}
	})
}

// ============================================================================
// Shared Key Input + Saved Status Banner + Instant Save + Test Connection Block
// ============================================================================
type keyBlockOpts struct {
	slot          config.SecretKey
	draftSig      *ui.Signal[string]
	status        roleCredStatus
	inputLabel    string
	testBtnLabel  string
	testingSig    *ui.Signal[bool]
	connTextSig   *ui.Signal[string]
	connErrSig    *ui.Signal[bool]
	loopbackNoKey bool
	onTestConn    func()
	showClearKey  bool
}

func renderRoleKeyBlock(ctx *ui.Context, state *SettingsState, lang Language, c Copy, opt keyBlockOpts) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
		// Status header row (NEVER pretends a saved key is missing or swallows Keychain errors!)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(c.SettingsAPIKey).Style(styleBodyLabel)
			ui.Spacer()
			switch opt.status.Kind {
			case credDedicated:
				renderTinyBadge(v050Label(lang, "saved_in_keychain"), "ok")
			case credReused:
				renderTinyBadge(formatReusingBadge(lang, opt.status.ReusedVendor), "accent")
			case credUnavailable:
				renderTinyBadge(modelsV042Label(lang, "key_unavailable"), "warn")
			default:
				if opt.loopbackNoKey {
					renderTinyBadge(c.SettingsKeyOptionalLoopback, "purple")
				} else {
					renderTinyBadge(c.SettingsKeyNotSet, "muted")
				}
			}
		})

		if opt.status.Kind == credUnavailable {
			ui.Text(v050Label(lang, "keychain_locked_warn")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokStatusWarnFg))
		}

		placeholder := modelsV042Label(lang, "key_enter_placeholder")
		if opt.status.Kind == credDedicated {
			placeholder = modelsV042Label(lang, "key_saved_placeholder")
		} else if opt.status.Kind == credReused {
			placeholder = modelsV042Label(lang, "key_reused_placeholder")
		} else if opt.loopbackNoKey {
			placeholder = c.SettingsKeyOptionalLoopback
		}

		ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
			if opt.draftSig != nil {
				ui.TextInput(opt.draftSig).Password(true).Placeholder(placeholder).Style(ccInputStyle, s.Grow(1)).Label(opt.inputLabel)
			}
			// Per-slot Instant Save Key button when user has typed a key draft!
			ui.Dynamic(func() {
				if opt.slot == "" || opt.draftSig == nil || strings.TrimSpace(opt.draftSig.Get()) == "" {
					return
				}
				saveLbl := v050Label(lang, "save_key_now")
				ui.Row().Style(stylePrimaryPillBtn, s.NoShrink(true)).Label(saveLbl).OnClick(func() {
					_ = state.SaveSlotKeyFromDraft(opt.slot)
				}).Children(func() {
					ui.Text(saveLbl).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
				})
			})
			if opt.showClearKey && opt.slot != "" && opt.status.Kind == credDedicated {
				ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(c.SettingsClearKey).OnClick(func() {
					state.clearDraftForSlot(opt.slot)
					if state.OnClearKey != nil {
						if err := state.OnClearKey(opt.slot); err != nil {
							state.setFeedback(localizedSettingsError(state.Lang.Get(), err), true)
							return
						}
					}
					state.credRev.Add(1)
					state.decCredRev.Add(1)
					state.planCredRev.Add(1)
					state.invalidateAllProbes()
					state.refreshAllKeyStatuses()
					state.setFeedback(c.SettingsKeyNotSet, false)
				}).Children(func() {
					ui.Text(c.SettingsClearKey).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(tokInkSecondary), s.NoWrap(true))
				})
			}
			if opt.onTestConn != nil {
				ui.Row().Style(styleGhostPillBtn, s.NoShrink(true)).Label(opt.testBtnLabel).Disabled(func() bool {
					return opt.testingSig != nil && opt.testingSig.Get()
				}).OnClick(opt.onTestConn).Children(func() {
					ui.Text(c.SettingsTestConnBtn).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(tokAccent), s.NoWrap(true))
				})
			}
		})

		if opt.connTextSig != nil {
			ui.Dynamic(func() {
				msg := strings.TrimSpace(opt.connTextSig.Get())
				if msg == "" {
					return
				}
				col := tokStatusOKFg
				if opt.connErrSig != nil && opt.connErrSig.Get() {
					col = tokStatusDangerFg
				}
				ui.Text(msg).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(col))
			})
		}
		ui.Text(modelsV042Label(lang, "save_footer_hint")).Style(styleMutedCaption)
	})
}

func renderPresetChipStyled(label string, selected bool, freeTier bool, onClick func()) {
	bg := tokSurface
	fg := tokInkSecondary
	bd := tokBorder
	if freeTier {
		bg = tokStatusOKBg
		fg = tokStatusOKFg
		bd = s.LightDark(s.Hex("#86EFAC"), s.RGBA(16, 185, 129, 0.40))
	}
	if selected {
		bg = tokAccentSoft
		fg = tokAccent
		bd = tokAccent
	}
	ui.Row().Style(
		s.Padding(s.Pad(3, 8)),
		s.Radius(999),
		s.Background(bg),
		s.BorderWidth(1),
		s.BorderColor(bd),
		s.Cursor(s.CursorPointer),
		s.Hover(s.BorderColor(tokAccent)),
	).Label(label).AccessSelected(selected).OnClick(onClick).Children(func() {
		wt := s.Medium
		if selected {
			wt = s.Semibold
		}
		ui.Text(label).Style(s.FontSize(11), s.FontWeight(wt), s.TextColor(fg), s.NoWrap(true))
	})
}

func renderModelVersionWithChips(label string, sig *ui.Signal[string], placeholder string, presets []string) {
	if sig == nil {
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(label).Style(styleBodyLabel)
			ui.TextInput(sig).Placeholder(placeholder).Style(ccInputStyle, s.Grow(1)).Label(label)
		})
		if len(presets) > 0 {
			cur := strings.TrimSpace(sig.Get())
			ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
				for _, p := range presets {
					preset := p
					renderCompactChip(preset, strings.EqualFold(cur, preset), func() {
						sig.Set(preset)
					})
				}
			})
		}
	})
}

func readDraftBytesForSlot(state *SettingsState, sk config.SecretKey) []byte {
	if state == nil || sk == "" {
		return nil
	}
	if state.KeyVault != nil {
		if vs := state.KeyVault.DraftFor(sk); vs != nil {
			if t := strings.TrimSpace(vs.Get()); t != "" {
				return []byte(t)
			}
		}
	}
	if sk == state.ActiveSecretKey() && state.KeyDraft != nil {
		if t := strings.TrimSpace(state.KeyDraft.Get()); t != "" {
			return []byte(t)
		}
	}
	if sk == state.ActiveDecisionSecretKey() && state.DecisionKeyDraft != nil {
		if t := strings.TrimSpace(state.DecisionKeyDraft.Get()); t != "" {
			return []byte(t)
		}
	}
	return nil
}

func runPrimaryConnectionProbe(ctx *ui.Context, state *SettingsState, c Copy) {
	cfg, err := state.BuildConfig()
	if err != nil {
		state.setConnResult(localizedSettingsError(state.Lang.Get(), err), true)
		return
	}
	if state.OnTestConnection == nil && state.OnTestConnectionWithDraft == nil && state.OnTestConnectionCtx == nil {
		state.setConnResult(c.SettingsTestConnOK, false)
		return
	}
	sk := cfg.Provider.ActiveSecretKey()
	draftSlot := sk
	draftCopy := readDraftBytesForSlot(state, sk)
	if len(draftCopy) == 0 && cfg.Provider.Active == config.ProviderCustom {
		if fb := config.FallbackSecretKeyForCustomPrimary(cfg.Provider); fb != "" {
			if v := readDraftBytesForSlot(state, fb); len(v) > 0 {
				draftSlot = fb
				draftCopy = v
			}
		}
	}
	excludeDedicated := cfg.Provider.Active == config.ProviderCustom && state.hasHostChangedForSlot(config.SecretKeyCustomAPIKey, cfg.Provider.CustomBaseURL)
	if state.TestingConn != nil {
		state.TestingConn.Set(true)
	}
	state.setConnResult(c.SettingsTestingConn, false)
	myGen := state.probeGen.Add(1)
	expectedSig := state.providerProbeSignature()
	probeCtx, probeCancel := state.replaceProbeContext("primary")
	go func(pctx context.Context, pcancel context.CancelFunc, probeCfg config.Config, slot config.SecretKey, keyBuf []byte, excl bool, gen uint64, sig string) {
		defer pcancel()
		defer config.ZeroBytes(keyBuf)
		var lat time.Duration
		var probeErr error
		if state.OnTestConnectionCtx != nil {
			lat, probeErr = state.OnTestConnectionCtx(pctx, probeCfg, slot, keyBuf, excl)
		} else if state.OnTestConnectionWithDraft != nil {
			lat, probeErr = state.OnTestConnectionWithDraft(probeCfg, slot, keyBuf, excl)
		} else {
			lat, probeErr = state.OnTestConnection(probeCfg, keyBuf)
		}
		if pctx.Err() != nil {
			return
		}
		ctx.Post(func() {
			if state.probeGen.Load() != gen || state.providerProbeSignature() != sig {
				return
			}
			if state.TestingConn != nil {
				state.TestingConn.Set(false)
			}
			curC := copyFor(state.Lang.Get())
			if probeErr != nil {
				state.setConnResult(curC.SettingsTestConnFail+": "+localizedSettingsError(state.Lang.Get(), probeErr), true)
				return
			}
			state.setConnResult(fmt.Sprintf("✓ %s (%d ms)", curC.SettingsTestConnOK, lat.Milliseconds()), false)
		})
	}(probeCtx, probeCancel, cfg, draftSlot, draftCopy, excludeDedicated, myGen, expectedSig)
}

func runDecisionConnectionProbe(ctx *ui.Context, state *SettingsState, c Copy) {
	cfg, err := state.BuildConfig()
	if err != nil {
		state.setDecisionConnResult(localizedSettingsError(state.Lang.Get(), err), true)
		return
	}
	if state.OnTestDecisionConnection == nil && state.OnTestDecisionConnectionWithDraft == nil && state.OnTestDecisionConnectionCtx == nil {
		state.setDecisionConnResult(c.SettingsTestConnOK, false)
		return
	}
	sk := cfg.Decision.ActiveSecretKey()
	draftSlot := sk
	draftCopy := readDraftBytesForSlot(state, sk)
	if len(draftCopy) == 0 {
		if fb := config.FallbackSecretKeyForDecision(cfg.Decision); fb != "" {
			if v := readDraftBytesForSlot(state, fb); len(v) > 0 {
				draftSlot = fb
				draftCopy = v
			}
		}
	}
	excludeDedicated := false
	switch cfg.Decision.EffectiveBackend() {
	case config.DecisionBackendStructured:
		excludeDedicated = state.hasHostChangedForSlot(sk, cfg.Decision.StructuredURL)
	case config.DecisionBackendOpenAI:
		excludeDedicated = state.hasHostChangedForSlot(sk, cfg.Decision.OpenAIURL)
	case config.DecisionBackendJev:
		excludeDedicated = state.hasHostChangedForSlot(sk, cfg.Decision.JevURL)
	}
	if state.DecisionTesting != nil {
		state.DecisionTesting.Set(true)
	}
	state.setDecisionConnResult(c.SettingsTestingConn, false)
	myGen := state.decProbeGen.Add(1)
	expectedSig := state.decisionProbeSignature()
	probeCtx, probeCancel := state.replaceProbeContext("decision")
	go func(pctx context.Context, pcancel context.CancelFunc, probeCfg config.Config, slot config.SecretKey, keyBuf []byte, excl bool, gen uint64, sig string) {
		defer pcancel()
		defer config.ZeroBytes(keyBuf)
		var lat time.Duration
		var probeErr error
		if state.OnTestDecisionConnectionCtx != nil {
			lat, probeErr = state.OnTestDecisionConnectionCtx(pctx, probeCfg, slot, keyBuf, excl)
		} else if state.OnTestDecisionConnectionWithDraft != nil {
			lat, probeErr = state.OnTestDecisionConnectionWithDraft(probeCfg, slot, keyBuf, excl)
		} else {
			lat, probeErr = state.OnTestDecisionConnection(probeCfg, keyBuf)
		}
		if pctx.Err() != nil {
			return
		}
		ctx.Post(func() {
			if state.decProbeGen.Load() != gen || state.decisionProbeSignature() != sig {
				return
			}
			if state.DecisionTesting != nil {
				state.DecisionTesting.Set(false)
			}
			curC := copyFor(state.Lang.Get())
			if probeErr != nil {
				state.setDecisionConnResult(curC.SettingsTestConnFail+": "+localizedSettingsError(state.Lang.Get(), probeErr), true)
				return
			}
			state.setDecisionConnResult(fmt.Sprintf("✓ %s (%d ms)", curC.SettingsTestConnOK, lat.Milliseconds()), false)
		})
	}(probeCtx, probeCancel, cfg, draftSlot, draftCopy, excludeDedicated, myGen, expectedSig)
}

func runPlannerConnectionProbe(ctx *ui.Context, state *SettingsState, c Copy) {
	cfg, err := state.BuildConfig()
	if err != nil {
		state.setPlannerConnResult(localizedSettingsError(state.Lang.Get(), err), true)
		return
	}
	if state.OnTestPlannerConnection == nil && state.OnTestPlannerConnectionWithDraft == nil && state.OnTestPlannerConnectionCtx == nil {
		state.setPlannerConnResult(c.SettingsTestConnOK, false)
		return
	}
	draftSlot := config.SecretKeyPlannerAPIKey
	draftCopy := readDraftBytesForSlot(state, config.SecretKeyPlannerAPIKey)
	if len(draftCopy) == 0 {
		if fb := config.FallbackSecretKeyForPlanner(cfg.Planner); fb != "" {
			if v := readDraftBytesForSlot(state, fb); len(v) > 0 {
				draftSlot = fb
				draftCopy = v
			}
		}
	}
	excludeDedicated := state.hasHostChangedForSlot(config.SecretKeyPlannerAPIKey, cfg.Planner.BaseURL)
	if state.PlannerTesting != nil {
		state.PlannerTesting.Set(true)
	}
	state.setPlannerConnResult(c.SettingsTestingConn, false)
	myGen := state.planProbeGen.Add(1)
	expectedSig := state.plannerProbeSignature()
	probeCtx, probeCancel := state.replaceProbeContext("planner")
	go func(pctx context.Context, pcancel context.CancelFunc, probeCfg config.Config, slot config.SecretKey, keyBuf []byte, excl bool, gen uint64, sig string) {
		defer pcancel()
		defer config.ZeroBytes(keyBuf)
		var lat time.Duration
		var probeErr error
		if state.OnTestPlannerConnectionCtx != nil {
			lat, probeErr = state.OnTestPlannerConnectionCtx(pctx, probeCfg, slot, keyBuf, excl)
		} else if state.OnTestPlannerConnectionWithDraft != nil {
			lat, probeErr = state.OnTestPlannerConnectionWithDraft(probeCfg, slot, keyBuf, excl)
		} else {
			lat, probeErr = state.OnTestPlannerConnection(probeCfg, keyBuf)
		}
		if pctx.Err() != nil {
			return
		}
		ctx.Post(func() {
			if state.planProbeGen.Load() != gen || state.plannerProbeSignature() != sig {
				return
			}
			if state.PlannerTesting != nil {
				state.PlannerTesting.Set(false)
			}
			curC := copyFor(state.Lang.Get())
			if probeErr != nil {
				state.setPlannerConnResult(curC.SettingsTestConnFail+": "+localizedSettingsError(state.Lang.Get(), probeErr), true)
				return
			}
			state.setPlannerConnResult(fmt.Sprintf("✓ %s (%d ms)", curC.SettingsTestConnOK, lat.Milliseconds()), false)
		})
	}(probeCtx, probeCancel, cfg, draftSlot, draftCopy, excludeDedicated, myGen, expectedSig)
}

func runRoleEndpointProbe(
	ctx *ui.Context,
	state *SettingsState,
	c Copy,
	roleKey string,
	slot config.SecretKey,
	protocol config.CustomProtocol,
	baseURL string,
	testingSig *ui.Signal[bool],
	textSig *ui.Signal[string],
	errSig *ui.Signal[bool],
) {
	setRes := func(msg string, isErr bool) {
		if textSig != nil {
			textSig.Set(msg)
		}
		if errSig != nil {
			errSig.Set(isErr)
		}
	}
	cleanURL, err := config.VerifyCustomHTTPEndpoint(baseURL)
	if err != nil {
		setRes(localizedSettingsError(state.Lang.Get(), err), true)
		return
	}
	if state.OnTestRoleEndpointCtx == nil {
		setRes(c.SettingsTestConnOK, false)
		return
	}
	draftSlot := slot
	draftCopy := readDraftBytesForSlot(state, slot)
	if len(draftCopy) == 0 {
		if fb := config.VendorFallbackSecretKeyForURL(cleanURL); fb != "" {
			if v := readDraftBytesForSlot(state, fb); len(v) > 0 {
				draftSlot = fb
				draftCopy = v
			}
		}
	}
	excludeDedicated := state.hasHostChangedForSlot(slot, cleanURL)
	if testingSig != nil {
		testingSig.Set(true)
	}
	setRes(c.SettingsTestingConn, false)
	myGen := state.roleProbeGen.Add(1)
	probeCtx, probeCancel := state.replaceProbeContext(roleKey)
	go func(pctx context.Context, pcancel context.CancelFunc, u string, dSlot config.SecretKey, keyBuf []byte, excl bool, gen uint64) {
		defer pcancel()
		defer config.ZeroBytes(keyBuf)
		lat, probeErr := state.OnTestRoleEndpointCtx(pctx, slot, protocol, u, dSlot, keyBuf, excl)
		if pctx.Err() != nil {
			return
		}
		post := func(fn func()) {
			if ctx != nil {
				ctx.Post(fn)
			} else {
				fn()
			}
		}
		post(func() {
			if state.roleProbeGen.Load() != gen {
				return
			}
			if testingSig != nil {
				testingSig.Set(false)
			}
			curC := copyFor(state.Lang.Get())
			if probeErr != nil {
				setRes(curC.SettingsTestConnFail+": "+localizedSettingsError(state.Lang.Get(), probeErr), true)
				return
			}
			setRes(fmt.Sprintf("✓ %s (%d ms)", curC.SettingsTestConnOK, lat.Milliseconds()), false)
		})
	}(probeCtx, probeCancel, cleanURL, draftSlot, draftCopy, excludeDedicated, myGen)
}
