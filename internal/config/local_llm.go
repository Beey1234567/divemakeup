package config

import (
	"fmt"
	"strings"
)

// LocalRuntimeMode selects how Dive Makeup connects to local vision/text inference.
type LocalRuntimeMode string

const (
	LocalRuntimeEmbedded LocalRuntimeMode = "embedded" // Managed MIT llama-server owned by dive-launcher
	LocalRuntimeOllama   LocalRuntimeMode = "ollama"   // User's local Ollama (http://127.0.0.1:11434/v1)
	LocalRuntimeLMStudio LocalRuntimeMode = "lmstudio" // User's local LM Studio (http://127.0.0.1:1234/v1)
)

// LocalAccelerator selects GPU/CPU backend preference for the embedded llama-server.
type LocalAccelerator string

const (
	LocalAccelAuto   LocalAccelerator = "auto"
	LocalAccelMetal  LocalAccelerator = "metal"
	LocalAccelVulkan LocalAccelerator = "vulkan"
	LocalAccelCUDA   LocalAccelerator = "cuda"
	LocalAccelCPU    LocalAccelerator = "cpu"
)

// Default local vision model IDs (verified late-2026 open-weights Apache-2.0 / MIT vision catalog).
const (
	DefaultLocalModelID        = "qwen3-vl-4b-q4"
	DefaultOllamaVisionModel   = "qwen3-vl:4b"
	DefaultOllamaPlannerModel  = "gemma4:e4b"
	DefaultEmbeddedLocalPort   = 18492
	DefaultEmbeddedContextSize = 8192
)

// LocalLLMConfig configures Dive Makeup's embedded managed llama-server runtime or external
// local Ollama/LM Studio discovery. Strictly loopback-only (127.0.0.1).
type LocalLLMConfig struct {
	Enabled          bool             `json:"enabled,omitempty"`
	RuntimeMode      LocalRuntimeMode `json:"runtime_mode,omitempty"`
	ActiveModelID    string           `json:"active_model_id,omitempty"`
	CustomGGUFPath   string           `json:"custom_gguf_path,omitempty"`
	CustomMMProjPath string           `json:"custom_mmproj_path,omitempty"`
	Accelerator      LocalAccelerator `json:"accelerator,omitempty"`
	ContextSize      int              `json:"context_size,omitempty"`
	Port             int              `json:"port,omitempty"`
	MirrorEnabled    bool             `json:"mirror_enabled,omitempty"`
}

// EffectiveRuntimeMode returns the normalized local runtime mode (defaults to embedded).
func (l LocalLLMConfig) EffectiveRuntimeMode() LocalRuntimeMode {
	switch l.RuntimeMode {
	case LocalRuntimeEmbedded, LocalRuntimeOllama, LocalRuntimeLMStudio:
		return l.RuntimeMode
	default:
		return LocalRuntimeEmbedded
	}
}

// EffectiveAccelerator returns the normalized hardware accelerator preference.
func (l LocalLLMConfig) EffectiveAccelerator() LocalAccelerator {
	switch l.Accelerator {
	case LocalAccelAuto, LocalAccelMetal, LocalAccelVulkan, LocalAccelCUDA, LocalAccelCPU:
		return l.Accelerator
	default:
		return LocalAccelAuto
	}
}

// EffectiveModelID returns the active local model catalog ID (defaults to qwen3-vl-4b-q4).
func (l LocalLLMConfig) EffectiveModelID() string {
	if s := strings.TrimSpace(l.ActiveModelID); s != "" {
		return s
	}
	return DefaultLocalModelID
}

// EffectivePort returns the configured loopback port (defaults to 18492 for embedded llama-server).
func (l LocalLLMConfig) EffectivePort() int {
	if l.Port >= 1024 && l.Port <= 65535 {
		return l.Port
	}
	return DefaultEmbeddedLocalPort
}

// EffectiveContextSize returns the configured token context window (defaults to 8192).
func (l LocalLLMConfig) EffectiveContextSize() int {
	if l.ContextSize >= 2048 && l.ContextSize <= 131072 {
		return l.ContextSize
	}
	return DefaultEmbeddedContextSize
}

// LoopbackBaseURL returns the canonical 127.0.0.1 OpenAI-compatible base URL for this local runtime.
func (l LocalLLMConfig) LoopbackBaseURL() string {
	switch l.EffectiveRuntimeMode() {
	case LocalRuntimeOllama:
		return "http://127.0.0.1:11434/v1"
	case LocalRuntimeLMStudio:
		return "http://127.0.0.1:1234/v1"
	default:
		return fmt.Sprintf("http://127.0.0.1:%d/v1", l.EffectivePort())
	}
}

// Validate checks bounds and enum values for LocalLLMConfig.
func (l LocalLLMConfig) Validate() error {
	switch l.RuntimeMode {
	case "", LocalRuntimeEmbedded, LocalRuntimeOllama, LocalRuntimeLMStudio:
	default:
		return fmt.Errorf("%w: unsupported local_llm.runtime_mode %q", ErrInvalidConfig, l.RuntimeMode)
	}
	switch l.Accelerator {
	case "", LocalAccelAuto, LocalAccelMetal, LocalAccelVulkan, LocalAccelCUDA, LocalAccelCPU:
	default:
		return fmt.Errorf("%w: unsupported local_llm.accelerator %q", ErrInvalidConfig, l.Accelerator)
	}
	if err := validateShortIdentifier("local_llm.active_model_id", l.ActiveModelID, maxModelNameLen, false); err != nil {
		return err
	}
	if len(strings.TrimSpace(l.CustomGGUFPath)) > maxCustomURLLen {
		return fmt.Errorf("%w: local_llm.custom_gguf_path too long", ErrInvalidConfig)
	}
	if len(strings.TrimSpace(l.CustomMMProjPath)) > maxCustomURLLen {
		return fmt.Errorf("%w: local_llm.custom_mmproj_path too long", ErrInvalidConfig)
	}
	if l.Port != 0 && (l.Port < 1024 || l.Port > 65535) {
		return fmt.Errorf("%w: local_llm.port must be in [1024, 65535]", ErrInvalidConfig)
	}
	if l.ContextSize != 0 && (l.ContextSize < 2048 || l.ContextSize > 131072) {
		return fmt.Errorf("%w: local_llm.context_size must be in [2048, 131072]", ErrInvalidConfig)
	}
	return nil
}

// LocalModelSpec describes a curated, Apache-2.0 / MIT-licensed GGUF + mmproj vision model
// supported by Dive Makeup's embedded llama-server manager (Thin on-demand download & Bundled preloaded pack).
type LocalModelSpec struct {
	ID              string `json:"id"`
	DisplayName     string `json:"display_name"`
	ServedModelName string `json:"served_model_name"`
	License         string `json:"license"`
	SizeGB          string `json:"size_gb"`
	MinRAMGB        int    `json:"min_ram_gb"`
	Vision          bool   `json:"vision"`
	Recommended     bool   `json:"recommended,omitempty"`
	GGUFFile        string `json:"gguf_file"`
	GGUFURL         string `json:"gguf_url"`
	GGUFMirrorURL   string `json:"gguf_mirror_url"`
	GGUFSHA256      string `json:"gguf_sha256,omitempty"`
	MMProjFile      string `json:"mmproj_file,omitempty"`
	MMProjURL       string `json:"mmproj_url,omitempty"`
	MMProjMirrorURL string `json:"mmproj_mirror_url,omitempty"`
	MMProjSHA256    string `json:"mmproj_sha256,omitempty"`
	SummaryEN       string `json:"summary_en"`
	SummaryZH       string `json:"summary_zh"`
}

// LlamaRuntimeSpec describes a verified, pinned MIT llama.cpp server binary release for one OS/arch.
type LlamaRuntimeSpec struct {
	Tag        string
	OS         string
	Arch       string
	Archive    string // "tar.gz" or "zip"
	BinaryName string // "llama-server" or "llama-server.exe"
	URL        string
	SHA256     string
	License    string
}

const PinnedLlamaCppTag = "b13435"

var curatedLlamaRuntimes = []LlamaRuntimeSpec{
	{
		Tag:        PinnedLlamaCppTag,
		OS:         "darwin",
		Arch:       "arm64",
		Archive:    "tar.gz",
		BinaryName: "llama-server",
		URL:        "https://github.com/ggml-org/llama.cpp/releases/download/b13435/llama-b13435-bin-macos-arm64.tar.gz",
		SHA256:     "b8fc9481304339d3cc5f65765c15a586ac23685a889e7f1c0d72a2e3218240b4",
		License:    "MIT",
	},
	{
		Tag:        PinnedLlamaCppTag,
		OS:         "windows",
		Arch:       "amd64",
		Archive:    "zip",
		BinaryName: "llama-server.exe",
		URL:        "https://github.com/ggml-org/llama.cpp/releases/download/b13435/llama-b13435-bin-win-vulkan-x64.zip",
		SHA256:     "3944d9c22ea564b768eff65086dd701686912b9d4c4f88306dff6fe9c35fffc4",
		License:    "MIT",
	},
	{
		Tag:        PinnedLlamaCppTag,
		OS:         "windows",
		Arch:       "arm64",
		Archive:    "zip",
		BinaryName: "llama-server.exe",
		URL:        "https://github.com/ggml-org/llama.cpp/releases/download/b13435/llama-b13435-bin-win-vulkan-arm64.zip",
		SHA256:     "b8fa762e2f71820b6a65097eb5a9cdef511e2dc034b1e46863fc2bdb7da24d2d",
		License:    "MIT",
	},
	{
		Tag:        PinnedLlamaCppTag,
		OS:         "linux",
		Arch:       "amd64",
		Archive:    "tar.gz",
		BinaryName: "llama-server",
		URL:        "https://github.com/ggml-org/llama.cpp/releases/download/b13435/llama-b13435-bin-ubuntu-vulkan-x64.tar.gz",
		SHA256:     "ee501b9984abf969c13f98bf05b71046f8d15020fcf7049af11bc17769afc2e4",
		License:    "MIT",
	},
	{
		Tag:        PinnedLlamaCppTag,
		OS:         "linux",
		Arch:       "arm64",
		Archive:    "tar.gz",
		BinaryName: "llama-server",
		URL:        "https://github.com/ggml-org/llama.cpp/releases/download/b13435/llama-b13435-bin-ubuntu-vulkan-arm64.tar.gz",
		SHA256:     "3b9613b5b50d0c5ee24569d3d41596fb12e646ced50109d9040982dc6a529394",
		License:    "MIT",
	},
}

// CuratedLlamaRuntime returns the verified pinned MIT llama.cpp server release for (goos, goarch).
func CuratedLlamaRuntime(goos, goarch string) (LlamaRuntimeSpec, bool) {
	osNorm := strings.ToLower(strings.TrimSpace(goos))
	archNorm := strings.ToLower(strings.TrimSpace(goarch))
	for _, r := range curatedLlamaRuntimes {
		if r.OS == osNorm && r.Arch == archNorm {
			return r, true
		}
	}
	return LlamaRuntimeSpec{}, false
}

var curatedLocalModels = []LocalModelSpec{
	{
		ID:              "qwen3-vl-4b-q4",
		DisplayName:     "Qwen3-VL 4B Instruct (Q4_K_M + mmproj)",
		ServedModelName: "qwen3-vl:4b",
		License:         "Apache-2.0",
		SizeGB:          "2.95 GB",
		MinRAMGB:        6,
		Vision:          true,
		Recommended:     true,
		GGUFFile:        "Qwen3VL-4B-Instruct-Q4_K_M.gguf",
		GGUFURL:         "https://huggingface.co/Qwen/Qwen3-VL-4B-Instruct-GGUF/resolve/main/Qwen3VL-4B-Instruct-Q4_K_M.gguf",
		GGUFMirrorURL:   "https://hf-mirror.com/Qwen/Qwen3-VL-4B-Instruct-GGUF/resolve/main/Qwen3VL-4B-Instruct-Q4_K_M.gguf",
		GGUFSHA256:      "66358cb18bb6b3b1b6675aa412c7a88ef01d228f481184d13668e5201c730a0a",
		MMProjFile:      "mmproj-Qwen3VL-4B-Instruct-Q8_0.gguf",
		MMProjURL:       "https://huggingface.co/Qwen/Qwen3-VL-4B-Instruct-GGUF/resolve/main/mmproj-Qwen3VL-4B-Instruct-Q8_0.gguf",
		MMProjMirrorURL: "https://hf-mirror.com/Qwen/Qwen3-VL-4B-Instruct-GGUF/resolve/main/mmproj-Qwen3VL-4B-Instruct-Q8_0.gguf",
		MMProjSHA256:    "30ba2c7dd3127a4561b6cba9d13d0f711c91bdb38742e2f56d73c8cb596bd06d",
		SummaryEN:       "Best balanced local vision model (6 GB RAM); strong Chinese/English OCR & UI grounding.",
		SummaryZH:       "推荐平衡档（需 6 GB 内存）；中英文 OCR 与界面元素定位均优秀，可同时担任主视觉、L1 决策与 L2 定位。",
	},
	{
		ID:              "gemma4-e4b-q4",
		DisplayName:     "Gemma 4 E4B Vision (Q4_0 + mmproj)",
		ServedModelName: "gemma4:e4b",
		License:         "Apache-2.0",
		SizeGB:          "5.15 GB",
		MinRAMGB:        8,
		Vision:          true,
		GGUFFile:        "gemma-4-E4B-it-Q4_0.gguf",
		GGUFURL:         "https://huggingface.co/ggml-org/gemma-4-E4B-it-GGUF/resolve/main/gemma-4-E4B-it-Q4_0.gguf",
		GGUFMirrorURL:   "https://hf-mirror.com/ggml-org/gemma-4-E4B-it-GGUF/resolve/main/gemma-4-E4B-it-Q4_0.gguf",
		GGUFSHA256:      "a555b900214b477d8880e7832e0b8925e139b0159640036b09fe472b6f2097f2",
		MMProjFile:      "mmproj-gemma-4-E4B-it-Q8_0.gguf",
		MMProjURL:       "https://huggingface.co/ggml-org/gemma-4-E4B-it-GGUF/resolve/main/mmproj-gemma-4-E4B-it-Q8_0.gguf",
		MMProjMirrorURL: "https://hf-mirror.com/ggml-org/gemma-4-E4B-it-GGUF/resolve/main/mmproj-gemma-4-E4B-it-Q8_0.gguf",
		MMProjSHA256:    "9257f21a0f5358204b4a612cff83fad2e56412f4f607f0049331ce60c0cf9d34",
		SummaryEN:       "Google Apache-2.0 native multimodal model (8 GB RAM); crisp English & developer UI reasoning.",
		SummaryZH:       "Google Apache-2.0 原生多模态小模型（需 8 GB 内存）；英文、代码与开发工具界面理解极佳。",
	},
	{
		ID:              "qwen3-vl-8b-q4",
		DisplayName:     "Qwen3-VL 8B Instruct (Q4_K_M + mmproj)",
		ServedModelName: "qwen3-vl:8b",
		License:         "Apache-2.0",
		SizeGB:          "5.78 GB",
		MinRAMGB:        12,
		Vision:          true,
		GGUFFile:        "Qwen3VL-8B-Instruct-Q4_K_M.gguf",
		GGUFURL:         "https://huggingface.co/Qwen/Qwen3-VL-8B-Instruct-GGUF/resolve/main/Qwen3VL-8B-Instruct-Q4_K_M.gguf",
		GGUFMirrorURL:   "https://hf-mirror.com/Qwen/Qwen3-VL-8B-Instruct-GGUF/resolve/main/Qwen3VL-8B-Instruct-Q4_K_M.gguf",
		GGUFSHA256:      "67d1659bfe71b89d50b45a4ad1a9e5b997e5bb16ce5da66a6a6167abd569e9e2",
		MMProjFile:      "mmproj-Qwen3VL-8B-Instruct-Q8_0.gguf",
		MMProjURL:       "https://huggingface.co/Qwen/Qwen3-VL-8B-Instruct-GGUF/resolve/main/mmproj-Qwen3VL-8B-Instruct-Q8_0.gguf",
		MMProjMirrorURL: "https://hf-mirror.com/Qwen/Qwen3-VL-8B-Instruct-GGUF/resolve/main/mmproj-Qwen3VL-8B-Instruct-Q8_0.gguf",
		MMProjSHA256:    "c6ba85508d82f42590e6eb77d5340369ab6fecf107a7561d809523d8aa5f3bfd",
		SummaryEN:       "High-accuracy local flagship vision model (12+ GB RAM); ideal for dense dashboards and multi-step planning.",
		SummaryZH:       "高精度本地旗舰视觉模型（需 12 GB+ 内存）；适合复杂后台报表与长链路离线规划。",
	},
}

// CuratedLocalModels returns a copy of Dive Makeup's verified local vision GGUF catalog.
func CuratedLocalModels() []LocalModelSpec {
	out := make([]LocalModelSpec, len(curatedLocalModels))
	copy(out, curatedLocalModels)
	return out
}

// LookupLocalModel looks up a curated local model by ID or ServedModelName (case-insensitive).
func LookupLocalModel(id string) (LocalModelSpec, bool) {
	norm := strings.ToLower(strings.TrimSpace(id))
	for _, spec := range curatedLocalModels {
		if strings.ToLower(spec.ID) == norm || strings.ToLower(spec.ServedModelName) == norm {
			return spec, true
		}
	}
	return LocalModelSpec{}, false
}
