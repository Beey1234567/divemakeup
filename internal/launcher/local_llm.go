package launcher

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/ipc"
)

const (
	maxLocalLLMRedirects  = 10
	maxExtractedRuntimeMB = 256
)

// LocalLLMManager manages Dive Makeup's embedded loopback-only MIT llama-server process
// and curated GGUF + mmproj vision model storage strictly inside cmd/dive-launcher.
// Supports both packaging modes:
//   - "bundled": preloaded runtime + model shipped inside app resources (offline out-of-the-box)
//   - "thin": lightweight app package with on-demand SHA-256-verified HTTPS download into user cache
type LocalLLMManager struct {
	binDir      string
	cacheDir    string
	launcherBin string
	guard       *ChildGuard
	logger      *slog.Logger
	httpCli     *http.Client

	lifecycleMu sync.Mutex // serializes Start / Stop / Close so concurrent calls never orphan children

	mu              sync.Mutex
	closed          bool
	proc            *managedProc
	reaper          *parentDeathReaper
	apiToken        []byte
	runningPort     int
	loadedModelID   string
	servedAlias     string
	downloadingID   string
	downloadPercent int
	downloadStatus  string
	downloadCancel  context.CancelFunc
	lastErr         string

	dlWg sync.WaitGroup
}

// SetLauncherBinary records the verified dive-launcher executable path used for macOS/BSD
// pipe-EOF parent-death guardian spawning.
func (m *LocalLLMManager) SetLauncherBinary(path string) {
	m.mu.Lock()
	m.launcherBin = strings.TrimSpace(path)
	m.mu.Unlock()
}

// TokenFilePath returns the 0600 port-bound token file path for authenticating local clients
// against the managed llama-server instance.
func (m *LocalLLMManager) TokenFilePath() string {
	return filepath.Join(m.cacheDir, "runtime.token")
}

// NewLocalLLMManager creates a LocalLLMManager resolving bundled resources next to binDir
// (or ../Resources/local-llm on macOS .app bundles) and user-writable cache under cacheDir.
func NewLocalLLMManager(binDir, cacheDir string, guard *ChildGuard, logger *slog.Logger) *LocalLLMManager {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	if strings.TrimSpace(cacheDir) == "" {
		if base, err := os.UserCacheDir(); err == nil && base != "" {
			cacheDir = filepath.Join(base, "DiveMakeup", "local-llm")
		} else {
			cacheDir = filepath.Join(os.TempDir(), "DiveMakeup-local-llm")
		}
	}
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       60 * time.Second,
	}
	cli := &http.Client{
		Transport: tr,
		Timeout:   0, // Downloads use explicit request context cancellation
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxLocalLLMRedirects {
				return errors.New("local_llm: too many HTTP redirects")
			}
			return validateAllowedDownloadURL(req.URL.String())
		},
	}
	return &LocalLLMManager{
		binDir:   filepath.Clean(binDir),
		cacheDir: filepath.Clean(cacheDir),
		guard:    guard,
		logger:   logger,
		httpCli:  cli,
	}
}

func llamaServerBinaryName() string {
	if runtime.GOOS == "windows" {
		return "llama-server.exe"
	}
	return "llama-server"
}

func (m *LocalLLMManager) bundledRoots() []string {
	roots := []string{}
	if m.binDir != "" && m.binDir != "." {
		roots = append(roots, filepath.Join(m.binDir, "local-llm"))
		// macOS .app bundle: Contents/MacOS/dive-launcher -> Contents/Resources/local-llm
		roots = append(roots, filepath.Join(filepath.Dir(m.binDir), "Resources", "local-llm"))
	}
	return roots
}

func isRegularFile(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return fi.Mode().IsRegular() && fi.Size() > 0
}

// resolveRuntimeBinary locates llama-server in bundled resources first, then user cache.
func (m *LocalLLMManager) resolveRuntimeBinary() (path string, isBundled bool) {
	name := llamaServerBinaryName()
	for _, root := range m.bundledRoots() {
		for _, cand := range []string{
			filepath.Join(root, "bin", name),
			filepath.Join(root, name),
		} {
			if isRegularFile(cand) {
				return cand, true
			}
		}
	}
	cached := filepath.Join(m.cacheDir, "bin", name)
	if isRegularFile(cached) {
		return cached, false
	}
	return "", false
}

// resolveModelFiles locates a curated model's GGUF (+ optional mmproj) in bundled resources or user cache.
func (m *LocalLLMManager) resolveModelFiles(spec config.LocalModelSpec) (ggufPath, mmprojPath string, isBundled bool, ok bool) {
	checkDir := func(modelsDir string) (string, string, bool) {
		g := filepath.Join(modelsDir, spec.GGUFFile)
		if !isRegularFile(g) {
			return "", "", false
		}
		mm := ""
		if spec.MMProjFile != "" {
			mmCand := filepath.Join(modelsDir, spec.MMProjFile)
			if !isRegularFile(mmCand) {
				return "", "", false
			}
			mm = mmCand
		}
		return g, mm, true
	}
	for _, root := range m.bundledRoots() {
		if g, mm, found := checkDir(filepath.Join(root, "models")); found {
			return g, mm, true, true
		}
	}
	if g, mm, found := checkDir(filepath.Join(m.cacheDir, "models")); found {
		return g, mm, false, true
	}
	return "", "", false, false
}

func detectLocalAcceleratorLabel() string {
	switch runtime.GOOS {
	case "darwin":
		if runtime.GOARCH == "arm64" {
			return "Apple Metal"
		}
		return "macOS CPU"
	case "windows":
		if _, err := exec.LookPath("nvidia-smi.exe"); err == nil {
			return "CUDA / Vulkan"
		}
		return "Vulkan / CPU"
	default:
		if _, err := exec.LookPath("nvidia-smi"); err == nil {
			return "CUDA / Vulkan"
		}
		return "Vulkan / CPU"
	}
}

// Status returns a sanitized snapshot of runtime flavor (thin vs bundled), running process,
// downloaded models, and active download progress.
func (m *LocalLLMManager) Status() ipc.LocalLLMStatusPayload {
	rtPath, rtBundled := m.resolveRuntimeBinary()
	hasBundledModel := false
	downloaded := make([]string, 0, 4)
	for _, spec := range config.CuratedLocalModels() {
		if _, _, bnd, ok := m.resolveModelFiles(spec); ok {
			downloaded = append(downloaded, spec.ID)
			if bnd {
				hasBundledModel = true
			}
		}
	}
	sort.Strings(downloaded)
	flavor := "thin"
	if rtBundled || hasBundledModel {
		flavor = "bundled"
	}

	m.mu.Lock()
	running := m.proc != nil && m.runningPort > 0
	if running {
		if exited, _ := m.proc.waitTimeout(1 * time.Millisecond); exited {
			m.proc = nil
			m.runningPort = 0
			m.loadedModelID = ""
			m.servedAlias = ""
			running = false
		}
	}
	port := m.runningPort
	loaded := m.loadedModelID
	alias := m.servedAlias
	dlID := m.downloadingID
	dlPct := m.downloadPercent
	dlStatus := m.downloadStatus
	lastErr := m.lastErr
	m.mu.Unlock()

	baseURL := ""
	if running && port > 0 {
		baseURL = fmt.Sprintf("http://127.0.0.1:%d/v1", port)
	}
	return ipc.LocalLLMStatusPayload{
		PackageFlavor:    flavor,
		RuntimeInstalled: rtPath != "",
		Running:          running,
		LoopbackBaseURL:  baseURL,
		LoadedModelID:    loaded,
		ServedAlias:      alias,
		AcceleratorLabel: detectLocalAcceleratorLabel(),
		DownloadedModels: downloaded,
		DownloadingID:    dlID,
		DownloadPercent:  dlPct,
		DownloadStatus:   dlStatus,
		ErrorText:        lastErr,
	}
}

func validateAllowedDownloadURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" {
		return errors.New("local_llm: download URL must use https")
	}
	if u.User != nil {
		return errors.New("local_llm: download URL must not contain userinfo credentials")
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "huggingface.co",
		"cdn-lfs.hf.co",
		"cdn-lfs-us-1.hf.co",
		"cdn-lfs-eu-1.hf.co",
		"cas-bridge.xethub.hf.co",
		"hf-mirror.com",
		"github.com",
		"objects.githubusercontent.com",
		"release-assets.githubusercontent.com",
		"github-releases.githubusercontent.com":
		return nil
	default:
		return fmt.Errorf("local_llm: disallowed download host %q", host)
	}
}

// StartDownload validates the curated model, starts an asynchronous SHA-256-verified background
// download (installing the pinned llama-server runtime automatically if missing on Thin installs),
// and returns immediately so IPC calls never block on multi-GB transfers.
func (m *LocalLLMManager) StartDownload(modelID string, useMirror bool) (ipc.LocalLLMStatusPayload, error) {
	spec, ok := config.LookupLocalModel(modelID)
	if !ok {
		return m.Status(), fmt.Errorf("local_llm: unknown model %q", modelID)
	}
	if strings.TrimSpace(spec.GGUFSHA256) == "" || (spec.MMProjFile != "" && strings.TrimSpace(spec.MMProjSHA256) == "") {
		return m.Status(), fmt.Errorf("local_llm: model %q is missing pinned SHA-256 digests (fail-closed)", spec.ID)
	}
	modelsDir := filepath.Join(m.cacheDir, "models")
	if err := os.MkdirAll(modelsDir, 0o700); err != nil {
		return m.Status(), fmt.Errorf("local_llm: prepare models dir: %w", err)
	}

	dlCtx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		return m.Status(), errors.New("local_llm: manager is closed")
	}
	if m.downloadingID != "" {
		activeID := m.downloadingID
		m.mu.Unlock()
		cancel()
		return m.Status(), fmt.Errorf("local_llm: download already in progress (%s)", activeID)
	}
	m.downloadingID = spec.ID
	m.downloadPercent = 0
	m.downloadStatus = "downloading"
	m.downloadCancel = cancel
	m.lastErr = ""
	m.dlWg.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.dlWg.Done()
		defer cancel()
		err := m.runDownloadPipeline(dlCtx, spec, useMirror, modelsDir)
		m.mu.Lock()
		m.downloadingID = ""
		m.downloadCancel = nil
		if err == nil {
			m.downloadPercent = 100
			m.downloadStatus = "ready"
			m.lastErr = ""
		} else if errors.Is(err, context.Canceled) {
			m.downloadStatus = "cancelled"
			m.lastErr = ""
		} else {
			m.downloadStatus = "error"
			m.lastErr = err.Error()
		}
		m.mu.Unlock()
	}()

	return m.Status(), nil
}

// DownloadModel performs a synchronous curated model + runtime download (primarily for tests & CLI).
func (m *LocalLLMManager) DownloadModel(ctx context.Context, modelID string, useMirror bool) (ipc.LocalLLMStatusPayload, error) {
	if _, err := m.StartDownload(modelID, useMirror); err != nil {
		return m.Status(), err
	}
	done := make(chan struct{})
	go func() {
		m.dlWg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		m.CancelDownload()
		<-done
		return m.Status(), ctx.Err()
	}
	st := m.Status()
	if st.ErrorText != "" {
		return st, errors.New(st.ErrorText)
	}
	if st.DownloadStatus == "cancelled" {
		return st, context.Canceled
	}
	return st, nil
}

type downloadJob struct {
	url       string
	dest      string
	sha256    string
	isArchive bool
	archive   string
	binDir    string
}

func (m *LocalLLMManager) runDownloadPipeline(ctx context.Context, spec config.LocalModelSpec, useMirror bool, modelsDir string) error {
	jobs := make([]downloadJob, 0, 3)

	// 1. On Thin installs lacking a local llama-server binary, automatically fetch & verify pinned MIT runtime.
	if rtBin, _ := m.resolveRuntimeBinary(); rtBin == "" {
		rtSpec, supported := config.CuratedLlamaRuntime(runtime.GOOS, runtime.GOARCH)
		if !supported {
			return fmt.Errorf("local_llm: no official prebuilt llama-server available for %s/%s; connect Ollama or LM Studio instead", runtime.GOOS, runtime.GOARCH)
		}
		binDir := filepath.Join(m.cacheDir, "bin")
		if err := os.MkdirAll(binDir, 0o700); err != nil {
			return fmt.Errorf("local_llm: prepare bin dir: %w", err)
		}
		jobs = append(jobs, downloadJob{
			url:       rtSpec.URL,
			dest:      filepath.Join(m.cacheDir, fmt.Sprintf("llama-%s-%s-%s.%s", rtSpec.Tag, rtSpec.OS, rtSpec.Arch, rtSpec.Archive)),
			sha256:    rtSpec.SHA256,
			isArchive: true,
			archive:   rtSpec.Archive,
			binDir:    binDir,
		})
	}

	// 2. Curated vision GGUF + mmproj files.
	ggufURL := spec.GGUFURL
	mmURL := spec.MMProjURL
	if useMirror {
		if spec.GGUFMirrorURL != "" {
			ggufURL = spec.GGUFMirrorURL
		}
		if spec.MMProjMirrorURL != "" {
			mmURL = spec.MMProjMirrorURL
		}
	}
	jobs = append(jobs, downloadJob{url: ggufURL, dest: filepath.Join(modelsDir, spec.GGUFFile), sha256: spec.GGUFSHA256})
	if spec.MMProjFile != "" && mmURL != "" {
		jobs = append(jobs, downloadJob{url: mmURL, dest: filepath.Join(modelsDir, spec.MMProjFile), sha256: spec.MMProjSHA256})
	}

	for idx, job := range jobs {
		if !job.isArchive && isRegularFile(job.dest) {
			continue
		}
		if err := validateAllowedDownloadURL(job.url); err != nil {
			return err
		}
		if err := m.downloadFileAtomic(ctx, job.url, job.dest, job.sha256, idx, len(jobs)); err != nil {
			return err
		}
		if job.isArchive {
			err := extractLlamaRuntimeArchive(job.dest, job.archive, job.binDir)
			_ = os.Remove(job.dest)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *LocalLLMManager) downloadFileAtomic(ctx context.Context, rawURL, destPath, wantSHA string, idx, total int) error {
	wantSHA = strings.ToLower(strings.TrimSpace(wantSHA))
	if len(wantSHA) != 64 {
		return fmt.Errorf("local_llm: refusing unverified download without 64-hex SHA-256 digest for %s", filepath.Base(destPath))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "DiveMakeup/"+Version)
	resp, err := m.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("local_llm: download HTTP %d", resp.StatusCode)
	}

	tmpPath := destPath + ".part"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	w := io.MultiWriter(f, h)
	buf := make([]byte, 128*1024)
	var written int64
	contentLen := resp.ContentLength
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				_ = f.Close()
				return werr
			}
			written += int64(n)
			if contentLen > 0 {
				pct := int((written * 100) / contentLen)
				overall := (idx*100 + pct) / total
				if overall > 99 {
					overall = 99
				}
				m.mu.Lock()
				m.downloadPercent = overall
				m.mu.Unlock()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			return rerr
		}
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	gotSHA := hex.EncodeToString(h.Sum(nil))
	if gotSHA != wantSHA {
		return fmt.Errorf("local_llm: SHA-256 mismatch for %s (got %s)", filepath.Base(destPath), gotSHA)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func isWantedRuntimeAsset(base string) bool {
	low := strings.ToLower(base)
	if low == "llama-server" || low == "llama-server.exe" || low == "license" || strings.HasPrefix(low, "license-") {
		return true
	}
	return strings.HasSuffix(low, ".dylib") || strings.HasSuffix(low, ".dll") || strings.Contains(low, ".so")
}

func safeRuntimeTargetName(entryName string) (string, bool) {
	cleaned := strings.ReplaceAll(entryName, "\\", "/")
	if strings.HasPrefix(cleaned, "/") || strings.Contains(cleaned, "..") {
		return "", false
	}
	base := filepath.Base(cleaned)
	if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
		return "", false
	}
	if !isWantedRuntimeAsset(base) {
		return "", false
	}
	return base, true
}

func extractLlamaRuntimeArchive(archivePath, kind, destBinDir string) error {
	if err := os.MkdirAll(destBinDir, 0o700); err != nil {
		return err
	}
	var totalBytes int64
	const maxBytes = int64(maxExtractedRuntimeMB) * 1024 * 1024
	foundServer := false
	serverName := llamaServerBinaryName()

	writeFile := func(name string, r io.Reader, execPerm bool) error {
		dst := filepath.Join(destBinDir, name)
		perm := os.FileMode(0o600)
		if execPerm {
			perm = 0o700
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
		if err != nil {
			return err
		}
		lr := io.LimitReader(r, maxBytes-totalBytes+1)
		n, err := io.Copy(out, lr)
		if err != nil {
			_ = out.Close()
			_ = os.Remove(dst)
			return err
		}
		totalBytes += n
		if totalBytes > maxBytes {
			_ = out.Close()
			_ = os.Remove(dst)
			return errors.New("local_llm: runtime archive exceeded safety size limit")
		}
		if err := out.Sync(); err != nil {
			_ = out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		if strings.EqualFold(name, serverName) {
			foundServer = true
		}
		return nil
	}

	switch kind {
	case "zip":
		zr, err := zip.OpenReader(archivePath)
		if err != nil {
			return fmt.Errorf("local_llm: open zip: %w", err)
		}
		defer zr.Close()
		for _, zf := range zr.File {
			if zf.FileInfo().IsDir() || zf.Mode()&os.ModeSymlink != 0 {
				continue
			}
			base, ok := safeRuntimeTargetName(zf.Name)
			if !ok {
				continue
			}
			rc, err := zf.Open()
			if err != nil {
				return err
			}
			werr := writeFile(base, rc, strings.EqualFold(base, serverName))
			_ = rc.Close()
			if werr != nil {
				return werr
			}
		}
	case "tar.gz":
		f, err := os.Open(archivePath)
		if err != nil {
			return err
		}
		defer f.Close()
		gz, err := gzip.NewReader(f)
		if err != nil {
			return fmt.Errorf("local_llm: open gzip: %w", err)
		}
		defer gz.Close()
		tr := tar.NewReader(gz)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return fmt.Errorf("local_llm: read tar: %w", err)
			}
			if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
				continue
			}
			base, ok := safeRuntimeTargetName(hdr.Name)
			if !ok {
				continue
			}
			if err := writeFile(base, tr, strings.EqualFold(base, serverName) || (hdr.Mode&0o111 != 0)); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("local_llm: unsupported archive format %q", kind)
	}

	if !foundServer {
		return fmt.Errorf("local_llm: verified archive did not contain %s", serverName)
	}
	return nil
}

// CancelDownload aborts an active model download cleanly.
func (m *LocalLLMManager) CancelDownload() ipc.LocalLLMStatusPayload {
	m.mu.Lock()
	cancel := m.downloadCancel
	if cancel != nil {
		m.downloadStatus = "cancelled"
		m.lastErr = ""
	}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return m.Status()
}

func pickFreeLoopbackPort(preferred int) (int, error) {
	if preferred >= 1024 && preferred <= 65535 {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", preferred))
		if err == nil {
			_ = ln.Close()
			return preferred, nil
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

func validateUserGGUFPath(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" || trimmed == "." {
		return "", errors.New("local_llm: GGUF path must not be empty")
	}
	clean := filepath.Clean(trimmed)
	if clean == "" || clean == "." {
		return "", errors.New("local_llm: GGUF path must be a regular .gguf file")
	}
	fi, err := os.Lstat(clean)
	if err != nil {
		return "", fmt.Errorf("local_llm: file unreadable: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return "", errors.New("local_llm: GGUF path must be a regular non-symlink file")
	}
	if !strings.HasSuffix(strings.ToLower(clean), ".gguf") {
		return "", errors.New("local_llm: file must have .gguf extension")
	}
	return clean, nil
}

func validateAccelerator(accel config.LocalAccelerator) (config.LocalAccelerator, error) {
	switch accel {
	case "", config.LocalAccelAuto:
		return config.LocalAccelAuto, nil
	case config.LocalAccelCPU, config.LocalAccelMetal, config.LocalAccelVulkan, config.LocalAccelCUDA:
		return accel, nil
	default:
		return "", fmt.Errorf("local_llm: unsupported accelerator %q", accel)
	}
}

// Start launches the managed loopback-only llama-server process bound strictly to 127.0.0.1
// and waits for /health readiness before returning. Serialized under lifecycleMu so concurrent
// Start/Stop/Close calls can never leak an orphaned server process.
func (m *LocalLLMManager) Start(ctx context.Context, modelID, customGGUF, customMMProj string, accel config.LocalAccelerator, preferredPort, contextSize int) (ipc.LocalLLMStatusPayload, error) {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()

	m.mu.Lock()
	isClosed := m.closed
	m.mu.Unlock()
	if isClosed {
		return m.Status(), errors.New("local_llm: manager is closed")
	}

	normAccel, err := validateAccelerator(accel)
	if err != nil {
		m.setLastError(err.Error())
		return m.Status(), err
	}

	rtBin, _ := m.resolveRuntimeBinary()
	if rtBin == "" {
		msg := "local_llm: llama-server runtime binary not found (click Download Model to auto-install the verified runtime, or install the Bundled package)"
		m.setLastError(msg)
		return m.Status(), errors.New(msg)
	}

	var ggufPath, mmprojPath, servedAlias, resolvedID string
	if strings.TrimSpace(customGGUF) != "" {
		g, err := validateUserGGUFPath(customGGUF)
		if err != nil {
			m.setLastError(err.Error())
			return m.Status(), err
		}
		ggufPath = g
		if strings.TrimSpace(customMMProj) != "" {
			mm, err := validateUserGGUFPath(customMMProj)
			if err != nil {
				m.setLastError(err.Error())
				return m.Status(), err
			}
			mmprojPath = mm
		}
		servedAlias = strings.TrimSuffix(filepath.Base(ggufPath), filepath.Ext(ggufPath))
		resolvedID = servedAlias
	} else {
		lookupID := strings.TrimSpace(modelID)
		if lookupID == "" {
			lookupID = config.DefaultLocalModelID
		}
		spec, ok := config.LookupLocalModel(lookupID)
		if !ok {
			msg := fmt.Sprintf("local_llm: unknown model %q", lookupID)
			m.setLastError(msg)
			return m.Status(), errors.New(msg)
		}
		g, mm, _, found := m.resolveModelFiles(spec)
		if !found {
			msg := fmt.Sprintf("local_llm: model %s is not downloaded yet", spec.ID)
			m.setLastError(msg)
			return m.Status(), errors.New(msg)
		}
		ggufPath = g
		mmprojPath = mm
		servedAlias = spec.ServedModelName
		resolvedID = spec.ID
	}

	// Stop any prior managed server cleanly under lifecycleMu before starting the new model.
	m.stopLocked()

	if preferredPort < 1024 || preferredPort > 65535 {
		preferredPort = config.DefaultEmbeddedLocalPort
	}
	if contextSize < 1024 || contextSize > 131072 {
		contextSize = config.DefaultEmbeddedContextSize
	}

	port, err := pickFreeLoopbackPort(preferredPort)
	if err != nil {
		m.setLastError(err.Error())
		return m.Status(), err
	}

	// Mint a fresh per-launch 256-bit Bearer token passed via LLAMA_API_KEY env var
	// (never on CLI args, never logged, never exposed over IPC) so untrusted local
	// processes cannot call the loopback inference server unauthenticated.
	rawTok := make([]byte, 32)
	if _, err := rand.Read(rawTok); err != nil {
		m.setLastError("local_llm: failed to generate auth token")
		return m.Status(), fmt.Errorf("local_llm: mint api token: %w", err)
	}
	tokenStr := "dive-local-" + hex.EncodeToString(rawTok)
	config.ZeroBytes(rawTok)
	tokenBytes := []byte(tokenStr)

	cliGGUF := NormalizeWindowsVerbatimPathForLegacyConsumer(ggufPath)
	args := []string{
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--model", cliGGUF,
		"--alias", servedAlias,
		"--ctx-size", strconv.Itoa(contextSize),
		"--no-webui",
	}
	if mmprojPath != "" {
		args = append(args, "--mmproj", NormalizeWindowsVerbatimPathForLegacyConsumer(mmprojPath))
	}
	if normAccel == config.LocalAccelCPU {
		args = append(args, "-ngl", "0")
	} else {
		args = append(args, "-ngl", "99")
	}

	cmd := exec.Command(rtBin, args...)
	cmd.Env = replaceOrAppendEnv(os.Environ(), "LLAMA_API_KEY", tokenStr)
	configureLocalLLMCmd(cmd)
	stderrCap := newBoundedStderrCapture(4096)
	cmd.Stderr = stderrCap
	mp, err := startManaged(cmd)
	if err != nil {
		config.ZeroBytes(tokenBytes)
		m.setLastError(err.Error())
		return m.Status(), fmt.Errorf("local_llm: start llama-server: %w", err)
	}
	if m.guard != nil && mp.pid() > 0 {
		if err := m.guard.Attach(mp.pid()); err != nil {
			m.logger.Warn("local_llm: attach child guard failed", "err", err)
		}
	}
	var reaper *parentDeathReaper
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" && mp.pid() > 1 {
		m.mu.Lock()
		lBin := m.launcherBin
		m.mu.Unlock()
		if r, rErr := spawnParentDeathReaper(lBin, mp.pid()); rErr != nil {
			m.logger.Warn("local_llm: attach macOS parent-death reaper failed", "err", rErr)
		} else {
			reaper = r
		}
	}

	// Register pending child immediately BEFORE readiness wait so Close/Stop can never miss it.
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		mp.stopBounded(2 * time.Second)
		reaper.Disarm()
		config.ZeroBytes(tokenBytes)
		return m.Status(), errors.New("local_llm: manager closed during startup")
	}
	m.proc = mp
	m.reaper = reaper
	m.apiToken = tokenBytes
	m.runningPort = port
	m.loadedModelID = resolvedID
	m.servedAlias = servedAlias
	m.mu.Unlock()

	// Wait for loopback /health readiness (bounded to 20s or ctx deadline).
	healthURL := fmt.Sprintf("http://127.0.0.1:%d/health", port)
	hc := &http.Client{Timeout: 1 * time.Second}
	deadline := time.Now().Add(20 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			break
		}
		m.mu.Lock()
		closedNow := m.closed
		m.mu.Unlock()
		if closedNow {
			break
		}
		if exited, werr := mp.waitTimeout(50 * time.Millisecond); exited {
			m.clearProcIfMatch(mp)
			msg := fmt.Sprintf("local_llm: llama-server exited prematurely (%v): %s", werr, strings.TrimSpace(stderrCap.String()))
			m.setLastError(msg)
			return m.Status(), errors.New(msg)
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		req.Header.Set("Authorization", "Bearer "+tokenStr)
		resp, rerr := hc.Do(req)
		if rerr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !ready {
		mp.stopBounded(2 * time.Second)
		m.clearProcIfMatch(mp)
		msg := "local_llm: timed out waiting for llama-server /health readiness"
		if ctx.Err() != nil {
			msg = "local_llm: startup cancelled before /health readiness"
		}
		m.setLastError(msg)
		return m.Status(), errors.New(msg)
	}

	if err := config.WriteManagedLocalTokenFile(m.TokenFilePath(), port, tokenStr); err != nil {
		mp.stopBounded(2 * time.Second)
		m.clearProcIfMatch(mp)
		msg := fmt.Sprintf("local_llm: persist runtime auth token failed: %v", err)
		m.setLastError(msg)
		return m.Status(), errors.New(msg)
	}

	m.mu.Lock()
	m.lastErr = ""
	m.mu.Unlock()
	m.logger.Info("managed local llama-server ready", "port", port, "model", resolvedID, "alias", servedAlias)
	return m.Status(), nil
}

func replaceOrAppendEnv(base []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if strings.HasPrefix(kv, prefix) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, prefix+val)
}

func (m *LocalLLMManager) clearProcIfMatch(mp *managedProc) {
	m.mu.Lock()
	var reaper *parentDeathReaper
	var tok []byte
	matched := m.proc == mp
	if matched {
		m.proc = nil
		reaper = m.reaper
		m.reaper = nil
		tok = m.apiToken
		m.apiToken = nil
		m.runningPort = 0
		m.loadedModelID = ""
		m.servedAlias = ""
	}
	m.mu.Unlock()
	if matched {
		config.RemoveManagedLocalTokenFile(m.TokenFilePath())
		config.ZeroBytes(tok)
		reaper.Disarm()
	}
}

func (m *LocalLLMManager) stopLocked() {
	m.mu.Lock()
	mp := m.proc
	reaper := m.reaper
	tok := m.apiToken
	m.proc = nil
	m.reaper = nil
	m.apiToken = nil
	m.runningPort = 0
	m.loadedModelID = ""
	m.servedAlias = ""
	m.mu.Unlock()
	config.RemoveManagedLocalTokenFile(m.TokenFilePath())
	config.ZeroBytes(tok)
	if mp != nil {
		mp.stopBounded(2 * time.Second)
	}
	reaper.Disarm()
}

// Stop gracefully terminates the managed llama-server child process (idempotent).
func (m *LocalLLMManager) Stop(_ context.Context) error {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()
	m.stopLocked()
	return nil
}

// Close marks the manager closed, cancels any active download, waits for download cleanup,
// and terminates any running or starting llama-server process cleanly.
func (m *LocalLLMManager) Close(_ context.Context) error {
	m.mu.Lock()
	m.closed = true
	cancel := m.downloadCancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.dlWg.Wait()

	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()
	m.stopLocked()
	return nil
}

func (m *LocalLLMManager) setLastError(msg string) {
	m.mu.Lock()
	m.lastErr = msg
	m.mu.Unlock()
}
