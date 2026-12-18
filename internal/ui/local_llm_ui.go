package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
)

// LocalLLMSnapshot represents the live status of Dive Makeup's embedded managed llama-server
// runtime plus discovered external local engines (Ollama / LM Studio).
type LocalLLMSnapshot struct {
	PackageFlavor     string            `json:"package_flavor"` // "thin" or "bundled"
	RuntimeInstalled  bool              `json:"runtime_installed"`
	Running           bool              `json:"running"`
	LoopbackBaseURL   string            `json:"loopback_base_url"`
	LoadedModelID     string            `json:"loaded_model_id"`
	ServedAlias       string            `json:"served_alias"`
	AcceleratorLabel  string            `json:"accelerator_label"`
	DownloadedModels  []string          `json:"downloaded_models"`
	DownloadingID     string            `json:"downloading_id"`
	DownloadPercent   int               `json:"download_percent"`
	DownloadStatus    string            `json:"download_status"`
	OllamaReachable   bool              `json:"ollama_reachable"`
	OllamaModels      []string          `json:"ollama_models"`
	LMStudioReachable bool              `json:"lmstudio_reachable"`
	LMStudioModels    []string          `json:"lmstudio_models"`
	ErrorText         string            `json:"error_text"`
	LauncherConnected bool              `json:"launcher_connected"`
	ModelPaths        map[string]string `json:"model_paths,omitempty"`
}

// LocalLLMUISection holds reactive signals and callbacks for the Control Center -> Built-in Local Engine view.
type LocalLLMUISection struct {
	Enabled          *ui.Signal[bool]
	RuntimeMode      *ui.Signal[string]
	ActiveModelID    *ui.Signal[string]
	CustomGGUFPath   *ui.Signal[string]
	CustomMMProjPath *ui.Signal[string]
	Accelerator      *ui.Signal[string]
	MirrorEnabled    *ui.Signal[bool]
	Port             int
	ContextSize      int

	Status        *ui.Signal[*LocalLLMSnapshot]
	Busy          *ui.Signal[bool]
	StatusMessage *ui.Signal[string]
	StatusError   *ui.Signal[bool]

	OnRefreshStatus  func(ctx context.Context) (LocalLLMSnapshot, error)
	OnDownloadModel  func(ctx context.Context, modelID string, useMirror bool) (LocalLLMSnapshot, error)
	OnCancelDownload func(ctx context.Context) (LocalLLMSnapshot, error)
	OnStartEngine    func(ctx context.Context, modelID string, customGGUF, customMMProj string, accel config.LocalAccelerator, port, contextSize int) (LocalLLMSnapshot, error)
	OnStopEngine     func(ctx context.Context) (LocalLLMSnapshot, error)

	// snapGen enforces strictly monotonic last-writer-wins snapshot ordering across concurrent probes
	// (openControlCenter vs manual Refresh vs live download poller; ZCode P1-2).
	snapGen    atomic.Uint64
	pollMu     sync.Mutex
	pollCancel context.CancelFunc
}

// NewLocalLLMUISection initializes reactive signals from cfg.
func NewLocalLLMUISection(cfg config.Config) *LocalLLMUISection {
	initSnap := &LocalLLMSnapshot{
		PackageFlavor:   "thin",
		LoopbackBaseURL: cfg.LocalLLM.LoopbackBaseURL(),
	}
	return &LocalLLMUISection{
		Enabled:          ui.NewSignal(cfg.LocalLLM.Enabled),
		RuntimeMode:      ui.NewSignal(string(cfg.LocalLLM.EffectiveRuntimeMode())),
		ActiveModelID:    ui.NewSignal(cfg.LocalLLM.EffectiveModelID()),
		CustomGGUFPath:   ui.NewSignal(strings.TrimSpace(cfg.LocalLLM.CustomGGUFPath)),
		CustomMMProjPath: ui.NewSignal(strings.TrimSpace(cfg.LocalLLM.CustomMMProjPath)),
		Accelerator:      ui.NewSignal(string(cfg.LocalLLM.EffectiveAccelerator())),
		MirrorEnabled:    ui.NewSignal(cfg.LocalLLM.MirrorEnabled),
		Port:             cfg.LocalLLM.EffectivePort(),
		ContextSize:      cfg.LocalLLM.EffectiveContextSize(),
		Status:           ui.NewSignal(initSnap),
		Busy:             ui.NewSignal(false),
		StatusMessage:    ui.NewSignal(""),
		StatusError:      ui.NewSignal(false),
	}
}

// SyncFromConfig updates local LLM UI signals symmetrically from cfg.
func (sec *LocalLLMUISection) SyncFromConfig(cfg config.Config) {
	if sec == nil {
		return
	}
	sec.Enabled.Set(cfg.LocalLLM.Enabled)
	sec.RuntimeMode.Set(string(cfg.LocalLLM.EffectiveRuntimeMode()))
	sec.ActiveModelID.Set(cfg.LocalLLM.EffectiveModelID())
	sec.CustomGGUFPath.Set(strings.TrimSpace(cfg.LocalLLM.CustomGGUFPath))
	sec.CustomMMProjPath.Set(strings.TrimSpace(cfg.LocalLLM.CustomMMProjPath))
	sec.Accelerator.Set(string(cfg.LocalLLM.EffectiveAccelerator()))
	sec.MirrorEnabled.Set(cfg.LocalLLM.MirrorEnabled)
	sec.Port = cfg.LocalLLM.EffectivePort()
	sec.ContextSize = cfg.LocalLLM.EffectiveContextSize()
}

// ApplyToConfig writes local LLM UI signals into cfg cleanly.
func (sec *LocalLLMUISection) ApplyToConfig(cfg *config.Config) {
	if sec == nil || cfg == nil {
		return
	}
	cfg.LocalLLM.Enabled = sec.Enabled.Get()
	cfg.LocalLLM.RuntimeMode = config.LocalRuntimeMode(strings.TrimSpace(sec.RuntimeMode.Get()))
	cfg.LocalLLM.ActiveModelID = strings.TrimSpace(sec.ActiveModelID.Get())
	cfg.LocalLLM.CustomGGUFPath = strings.TrimSpace(sec.CustomGGUFPath.Get())
	cfg.LocalLLM.CustomMMProjPath = strings.TrimSpace(sec.CustomMMProjPath.Get())
	cfg.LocalLLM.Accelerator = config.LocalAccelerator(strings.TrimSpace(sec.Accelerator.Get()))
	cfg.LocalLLM.MirrorEnabled = sec.MirrorEnabled.Get()
	if sec.Port >= 1024 && sec.Port <= 65535 {
		cfg.LocalLLM.Port = sec.Port
	}
	if sec.ContextSize >= 1024 && sec.ContextSize <= 131072 {
		cfg.LocalLLM.ContextSize = sec.ContextSize
	}
}

// Snapshot returns the current non-nil LocalLLMSnapshot.
func (sec *LocalLLMUISection) Snapshot() LocalLLMSnapshot {
	if sec == nil || sec.Status == nil {
		return LocalLLMSnapshot{PackageFlavor: "thin"}
	}
	if p := sec.Status.Get(); p != nil {
		return *p
	}
	return LocalLLMSnapshot{PackageFlavor: "thin"}
}

// NextSnapshotGen allocates a monotonic snapshot generation token before launching an async probe.
func (sec *LocalLLMUISection) NextSnapshotGen() uint64 {
	if sec == nil {
		return 0
	}
	return sec.snapGen.Add(1)
}

// SetSnapshot atomically advances snapGen and publishes a copy of snap on the UI thread.
func (sec *LocalLLMUISection) SetSnapshot(snap LocalLLMSnapshot) {
	if sec == nil || sec.Status == nil {
		return
	}
	sec.snapGen.Add(1)
	cp := snap
	sec.Status.Set(&cp)
}

// SetSnapshotIfLatest publishes snap on the UI thread ONLY if gen matches the latest issued probe,
// preventing slower stale probes from overwriting fresher snapshots (ZCode P1-2).
func (sec *LocalLLMUISection) SetSnapshotIfLatest(gen uint64, snap LocalLLMSnapshot) bool {
	if sec == nil || sec.Status == nil {
		return false
	}
	if gen != 0 && sec.snapGen.Load() != gen {
		return false
	}
	cp := snap
	sec.Status.Set(&cp)
	return true
}

// StopPolling cancels any active live-download status polling goroutine cleanly (e.g. on Settings hide/close).
func (sec *LocalLLMUISection) StopPolling() {
	if sec == nil {
		return
	}
	sec.pollMu.Lock()
	cancel := sec.pollCancel
	sec.pollCancel = nil
	sec.pollMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// StartDownloadPolling polls OnRefreshStatus every 500ms while a download is active so the UI
// displays live 0%..100% progress and exits automatically once the download finishes or cancels.
func (sec *LocalLLMUISection) StartDownloadPolling(post func(func())) {
	if sec == nil || sec.OnRefreshStatus == nil || post == nil {
		return
	}
	sec.StopPolling()
	pollCtx, cancel := context.WithCancel(context.Background())
	sec.pollMu.Lock()
	sec.pollCancel = cancel
	sec.pollMu.Unlock()

	go func() {
		defer func() {
			cancel()
			sec.pollMu.Lock()
			if sec.pollCancel != nil {
				sec.pollCancel = nil
			}
			sec.pollMu.Unlock()
		}()
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-pollCtx.Done():
				return
			case <-ticker.C:
				gen := sec.NextSnapshotGen()
				reqCtx, reqCancel := context.WithTimeout(pollCtx, 3*time.Second)
				next, err := sec.OnRefreshStatus(reqCtx)
				reqCancel()
				if err != nil {
					if pollCtx.Err() != nil {
						return
					}
					continue
				}
				done := next.DownloadingID == ""
				post(func() {
					prev := sec.Snapshot()
					next.OllamaReachable = prev.OllamaReachable
					next.OllamaModels = prev.OllamaModels
					next.LMStudioReachable = prev.LMStudioReachable
					next.LMStudioModels = prev.LMStudioModels
					sec.SetSnapshotIfLatest(gen, next)
					if next.ErrorText != "" {
						sec.StatusError.Set(true)
						sec.StatusMessage.Set(next.ErrorText)
					} else if done {
						sec.StatusError.Set(false)
						sec.StatusMessage.Set("")
					}
				})
				if done {
					return
				}
			}
		}
	}()
}

// ProbeExternalLocalServers performs fast, pure-Go loopback-only HTTP discovery of local Ollama
// (127.0.0.1:11434) and LM Studio (127.0.0.1:1234) servers with zero os/exec calls.
func ProbeExternalLocalServers(ctx context.Context) (ollamaOK bool, ollamaModels []string, lmOK bool, lmModels []string) {
	c := &http.Client{Timeout: 800 * time.Millisecond}
	ollamaOK, ollamaModels = probeOllamaLoopback(ctx, c)
	lmOK, lmModels = probeLMStudioLoopback(ctx, c)
	return ollamaOK, ollamaModels, lmOK, lmModels
}

func probeOllamaLoopback(ctx context.Context, c *http.Client) (bool, []string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:11434/api/tags", nil)
	if err != nil {
		return false, nil
	}
	resp, err := c.Do(req)
	if err != nil {
		return false, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, nil
	}
	var parsed struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if json.NewDecoder(resp.Body).Decode(&parsed) != nil {
		return false, nil
	}
	var models []string
	for _, m := range parsed.Models {
		if name := strings.TrimSpace(m.Name); name != "" {
			models = append(models, name)
		}
	}
	return true, models
}

func probeLMStudioLoopback(ctx context.Context, c *http.Client) (bool, []string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:1234/v1/models", nil)
	if err != nil {
		return false, nil
	}
	resp, err := c.Do(req)
	if err != nil {
		return false, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, nil
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&parsed) != nil {
		return false, nil
	}
	var models []string
	for _, m := range parsed.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			models = append(models, id)
		}
	}
	return true, models
}
