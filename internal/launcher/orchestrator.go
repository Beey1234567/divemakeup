package launcher

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
)

// Version is stamped at release build time via -ldflags "-X github.com/web-casa/divemakeup/internal/launcher.Version=...".
var Version = "0.5.1"

const (
	defaultControlHeartbeat = 5 * time.Second
	brokerDialTimeout       = 8 * time.Second
	execReadyTimeout        = 10 * time.Second
	gracefulExitTimeout     = 4 * time.Second
	supervisorExitTimeout   = 6 * time.Second
)

// SiblingBinaries stores verified, non-symlink canonical paths to Dive Makeup's 6 sibling binaries.
type SiblingBinaries struct {
	Dir        string
	Dive       string
	Broker     string
	Approval   string
	Supervisor string
	Runtime    string
	MCP        string
}

func sameLauncherDir(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

type boundedStderrCapture struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func newBoundedStderrCapture(maxBytes int) *boundedStderrCapture {
	return &boundedStderrCapture{max: maxBytes}
}

func (b *boundedStderrCapture) Write(p []byte) (int, error) {
	b.mu.Lock()
	if rem := b.max - len(b.buf); rem > 0 {
		if len(p) <= rem {
			b.buf = append(b.buf, p...)
		} else {
			b.buf = append(b.buf, p[:rem]...)
		}
	}
	b.mu.Unlock()
	return len(p), nil
}

func (b *boundedStderrCapture) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// classifyBrokerExitCause translates dive-broker stderr diagnostics into a safe, secret-free
// structured reason token so dive UI displays accurate bilingual guidance instead of swallowing
// the failure cause (Audit P0-9).
func classifyBrokerExitCause(stderrText string) string {
	low := strings.ToLower(stderrText)
	switch {
	case strings.Contains(low, "macos_input_monitoring_required"):
		return "macos_input_monitoring_required"
	case strings.Contains(low, "macos_accessibility_required"):
		return "macos_accessibility_required"
	case strings.Contains(low, "os_execution_permission_required") || strings.Contains(low, "permission denied") || strings.Contains(low, "tap permission"):
		return "os_execution_permission_required"
	case strings.Contains(low, "store locked") || strings.Contains(low, "database is locked") || strings.Contains(low, "another instance"):
		return "store_locked"
	case strings.Contains(low, "reparse") || strings.Contains(low, "unsafe db path") || strings.Contains(low, "symlink"):
		return "unsafe_db_path"
	default:
		return ""
	}
}

func binName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func randHex12() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// DiscoverSiblingBinaries resolves and verifies sibling binaries inside binDir, rejecting symlinks
// or paths escaping binDir (Codex P0-2 & P1-06).
func DiscoverSiblingBinaries(binDir string) (SiblingBinaries, error) {
	if strings.TrimSpace(binDir) == "" {
		exe, err := os.Executable()
		if err != nil {
			return SiblingBinaries{}, fmt.Errorf("launcher: resolve executable: %w", err)
		}
		if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil && resolved != "" {
			exe = resolved
		}
		binDir = filepath.Dir(exe)
	}
	resolvedDir, err := filepath.EvalSymlinks(binDir)
	if err != nil {
		return SiblingBinaries{}, fmt.Errorf("launcher: resolve binary directory: %w", err)
	}
	resolvedDir = filepath.Clean(resolvedDir)

	verify := func(base string) (string, error) {
		p := filepath.Join(resolvedDir, binName(base))
		fi, err := os.Lstat(p)
		if err != nil {
			return "", fmt.Errorf("launcher: missing sibling binary %s: %w", binName(base), err)
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return "", fmt.Errorf("launcher: sibling binary %s must be a regular non-symlink file", binName(base))
		}
		canon, err := filepath.EvalSymlinks(p)
		if err != nil {
			return "", fmt.Errorf("launcher: canonicalize sibling binary %s: %w", binName(base), err)
		}
		canon = filepath.Clean(canon)
		if !sameLauncherDir(filepath.Dir(canon), resolvedDir) {
			return "", fmt.Errorf("launcher: sibling binary %s escapes trusted directory", binName(base))
		}
		return canon, nil
	}

	var out SiblingBinaries
	out.Dir = resolvedDir
	if out.Dive, err = verify("dive"); err != nil {
		return SiblingBinaries{}, err
	}
	if out.Broker, err = verify("dive-broker"); err != nil {
		return SiblingBinaries{}, err
	}
	if out.Approval, err = verify("dive-approval"); err != nil {
		return SiblingBinaries{}, err
	}
	if out.Supervisor, err = verify("dive-supervisor"); err != nil {
		return SiblingBinaries{}, err
	}
	if out.Runtime, err = verify("dive-runtime"); err != nil {
		return SiblingBinaries{}, err
	}
	if out.MCP, err = verify("dive-mcp"); err != nil {
		return SiblingBinaries{}, err
	}
	return out, nil
}

// Config configures the zero-MyGo dive-launcher process orchestrator (ADR-0004).
type Config struct {
	BinDir                 string
	LauncherBinary         string
	RuntimeDir             string
	StateDir               string
	SessionID              string
	RequireHealthyTakeover bool
	PeerInspector          func(conn net.Conn) (ipc.PeerIdentity, error)
	Logger                 *slog.Logger
}

// ExecutionStatus reports the sanitized state of the controlled-execution plane.
type ExecutionStatus struct {
	Mode        string
	BrokerReady bool
	ApprovalPID int
	Epoch       uint64
}

type managedProc struct {
	cmd  *exec.Cmd
	done chan error
}

func startManaged(cmd *exec.Cmd) (*managedProc, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	mp := &managedProc{
		cmd:  cmd,
		done: make(chan error, 1),
	}
	go func() {
		mp.done <- cmd.Wait()
		close(mp.done)
	}()
	return mp, nil
}

func (mp *managedProc) pid() int {
	if mp == nil || mp.cmd == nil || mp.cmd.Process == nil {
		return 0
	}
	return mp.cmd.Process.Pid
}

func (mp *managedProc) waitTimeout(d time.Duration) (bool, error) {
	if mp == nil {
		return true, nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case err, ok := <-mp.done:
		if !ok {
			return true, nil
		}
		return true, err
	case <-timer.C:
		return false, nil
	}
}

func (mp *managedProc) stopBounded(grace time.Duration) {
	if mp == nil || mp.cmd == nil || mp.cmd.Process == nil {
		return
	}
	if exited, _ := mp.waitTimeout(25 * time.Millisecond); exited {
		return
	}
	if err := sendGracefulStop(mp.cmd.Process); err == nil {
		if exited, _ := mp.waitTimeout(grace); exited {
			return
		}
	}
	_ = mp.cmd.Process.Kill()
	_, _ = mp.waitTimeout(2 * time.Second)
}

// Orchestrator coordinates the strictly isolated Dive Makeup multi-process topology (ADR-0004):
//   - Default startup launches ONLY read-only cmd/dive (zero broker/approval/supervisor, zero write permissions).
//   - Explicit user consent launches dive-broker (via inherited stdin bootstrap pipe),
//     dive-supervisor (NOT in Windows Job Object), and persistent cmd/dive-approval.
//   - All Enable/Disable/Close lifecycle transitions are strictly serialized under opMu + generation (Codex P1-07).
type Orchestrator struct {
	cfg            Config
	bins           SiblingBinaries
	launcherBin    string
	runtimeDir     string
	ownRuntimeDir  bool
	stateDir       string
	controlSocket  string
	brokerSocket   string
	dbPath         string
	logger         *slog.Logger
	guard          *ChildGuard
	controlAuth    *ipc.Authenticator
	controlSrv     *ipc.Server
	localLLM       *LocalLLMManager
	ticketSeq      atomic.Uint64
	uiPrincipalSeq atomic.Uint64

	// opMu strictly serializes EnableExecution / DisableExecution / Close transactions (Codex P1-07).
	opMu sync.Mutex

	mu             sync.Mutex
	closed         bool
	mode           string // "tutor" | "starting" | "controlled_exec" | "stopping" | "failed"
	transitionGen  uint64
	activeSession  string
	uiProc         *managedProc
	uiPID          int
	brokerProc     *managedProc
	brokerClient   *ipc.Client
	brokerHBCancel context.CancelFunc
	approvalProc   *managedProc
	supervisorProc *managedProc
	mcpProcs       map[*managedProc]struct{}
	lastErr        string
}

// New creates an Orchestrator, validates sibling binaries, provisions a short owner-only 0700
// runtime directory (guaranteed <= 96-byte AF_UNIX socket paths on macOS & Windows), and prepares
// the local RoleUI control server.
func New(cfg Config) (*Orchestrator, error) {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	bins, err := DiscoverSiblingBinaries(cfg.BinDir)
	if err != nil {
		return nil, err
	}
	launcherBin := strings.TrimSpace(cfg.LauncherBinary)
	if launcherBin == "" {
		exe, exeErr := os.Executable()
		if exeErr != nil {
			return nil, fmt.Errorf("launcher: resolve own executable: %w", exeErr)
		}
		launcherBin = exe
	}
	if resolved, rErr := filepath.EvalSymlinks(launcherBin); rErr == nil && resolved != "" {
		launcherBin = resolved
	}
	launcherBin = filepath.Clean(launcherBin)

	rtDir := strings.TrimSpace(cfg.RuntimeDir)
	ownRT := false
	if rtDir == "" {
		var mErr error
		rtDir, mErr = createShortRuntimeDir()
		if mErr != nil {
			return nil, mErr
		}
		ownRT = true
	} else {
		if err := os.MkdirAll(rtDir, 0o700); err != nil {
			return nil, fmt.Errorf("launcher: mkdir runtime dir: %w", err)
		}
	}
	_ = os.Chmod(rtDir, 0o700)

	controlSock := filepath.Join(rtDir, "l.sock")
	brokerSock := filepath.Join(rtDir, "b.sock")
	if err := ipc.ValidateSocketPath(controlSock); err != nil {
		if ownRT {
			_ = os.RemoveAll(rtDir)
		}
		return nil, fmt.Errorf("launcher: control socket path invalid: %w", err)
	}
	if err := ipc.ValidateSocketPath(brokerSock); err != nil {
		if ownRT {
			_ = os.RemoveAll(rtDir)
		}
		return nil, fmt.Errorf("launcher: broker socket path invalid: %w", err)
	}

	// Codex P2-06: Never fall back durable StateDir to ephemeral runtimeDir (fail closed instead).
	// On Windows, let dive-broker's store.Open create/harden stateDir ACLs rather than pre-creating with default ACLs.
	stateDir := strings.TrimSpace(cfg.StateDir)
	if stateDir == "" {
		cfgDir, uErr := os.UserConfigDir()
		if uErr != nil || strings.TrimSpace(cfgDir) == "" {
			if ownRT {
				_ = os.RemoveAll(rtDir)
			}
			return nil, fmt.Errorf("launcher: cannot resolve durable user config directory: %w", uErr)
		}
		stateDir = filepath.Join(cfgDir, "DiveMakeup", "state")
	}
	if runtime.GOOS != "windows" {
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			if ownRT {
				_ = os.RemoveAll(rtDir)
			}
			return nil, fmt.Errorf("launcher: mkdir state dir: %w", err)
		}
	}

	guard, err := newChildGuard()
	if err != nil {
		if ownRT {
			_ = os.RemoveAll(rtDir)
		}
		return nil, err
	}

	o := &Orchestrator{
		cfg:           cfg,
		bins:          bins,
		launcherBin:   launcherBin,
		runtimeDir:    rtDir,
		ownRuntimeDir: ownRT,
		stateDir:      stateDir,
		controlSocket: controlSock,
		brokerSocket:  brokerSock,
		dbPath:        filepath.Join(stateDir, "divemakeup.db"),
		logger:        logger,
		guard:         guard,
		controlAuth:   ipc.NewAuthenticator(30 * time.Second),
		localLLM:      NewLocalLLMManager(bins.Dir, filepath.Join(stateDir, "local-llm"), guard, logger),
		mode:          "tutor",
		mcpProcs:      make(map[*managedProc]struct{}),
	}
	o.localLLM.SetLauncherBinary(launcherBin)

	srv, err := ipc.NewServer(ipc.ServerConfig{
		SocketPath:    controlSock,
		Authenticator: o.controlAuth,
		PeerInspector: cfg.PeerInspector,
		Handler:       o.handleControlIPC,
		OnDisconnect: func(vp ipc.VerifiedPrincipal) {
			o.controlAuth.RevokePrincipal(vp.PrincipalID)
		},
	})
	if err != nil {
		_ = guard.Close()
		if ownRT {
			_ = os.RemoveAll(rtDir)
		}
		return nil, fmt.Errorf("launcher: start control IPC server: %w", err)
	}
	o.controlSrv = srv
	return o, nil
}

// Binaries returns the verified sibling executable paths.
func (o *Orchestrator) Binaries() SiblingBinaries { return o.bins }

// ControlSocketPath returns dive-launcher's local RoleUI control socket path.
func (o *Orchestrator) ControlSocketPath() string { return o.controlSocket }

// BrokerSocketPath returns the short socket path used when dive-broker is active.
func (o *Orchestrator) BrokerSocketPath() string { return o.brokerSocket }

// Mode reports the current launcher mode ("tutor", "starting", "controlled_exec", "stopping", or "failed").
func (o *Orchestrator) Mode() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.mode
}

// ProvisionControlUITicket registers a verified RoleUI process instance on the launcher control server
// and writes an exclusive 0600 one-shot ticket file with a 30s server-side TTL.
func (o *Orchestrator) ProvisionControlUITicket(pid int, uiBinary string) (string, error) {
	if pid <= 0 {
		return "", errors.New("launcher: valid UI pid required")
	}
	if strings.TrimSpace(uiBinary) == "" {
		uiBinary = o.bins.Dive
	}
	if resolved, err := filepath.EvalSymlinks(uiBinary); err == nil && resolved != "" {
		uiBinary = filepath.Clean(resolved)
	}
	principalID := fmt.Sprintf("ui-ctrl-%d", o.uiPrincipalSeq.Add(1))
	secret, err := o.controlAuth.RegisterPrincipalWithTTL(principalID, domain.RoleUI, ipc.PeerIdentity{
		PID:        pid,
		BinaryPath: uiBinary,
	}, ipc.DefaultTicketTTL)
	if err != nil {
		return "", err
	}
	defer clear(secret)

	tPath := filepath.Join(o.runtimeDir, fmt.Sprintf("ctrl-%d.ticket", o.ticketSeq.Add(1)))
	if err := ipc.WriteTicketFileExclusive(tPath, ipc.Ticket{
		PrincipalID:     principalID,
		Role:            domain.RoleUI,
		SocketPath:      o.controlSocket,
		SecretHex:       hex.EncodeToString(secret),
		ExpiresAtUnixMs: time.Now().Add(ipc.DefaultTicketTTL).UTC().UnixMilli(),
	}); err != nil {
		o.controlAuth.RevokePrincipal(principalID)
		return "", err
	}
	return tPath, nil
}

// StartTutorUI spawns ONLY the read-only cmd/dive desktop binary and delivers its one-shot
// RoleUI control ticket via an atomic non-secret pointer file (zero secrets in argv/env).
func (o *Orchestrator) StartTutorUI(uiArgs []string) (*managedProc, error) {
	// Re-verify sibling binaries right before spawn (Codex P1-06).
	bins, err := DiscoverSiblingBinaries(o.bins.Dir)
	if err != nil {
		return nil, err
	}
	ptrPath := filepath.Join(o.runtimeDir, fmt.Sprintf("ui-%d.ptr", o.ticketSeq.Add(1)))
	args := make([]string, 0, len(uiArgs)+2)
	args = append(args, "-launcher-ticket-pointer", ptrPath)
	args = append(args, uiArgs...)

	cmd := exec.Command(bins.Dive, args...)
	cmd.Env = replaceOrAppendEnv(os.Environ(), config.LocalLLMTokenFileEnv, o.localLLM.TokenFilePath())
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	mp, err := startManaged(cmd)
	if err != nil {
		return nil, fmt.Errorf("launcher: start dive UI: %w", err)
	}
	pid := mp.pid()
	if err := o.guard.Attach(pid); err != nil {
		mp.stopBounded(2 * time.Second)
		return nil, fmt.Errorf("launcher: attach dive UI to process guard failed: %w", err)
	}

	ticketPath, err := o.ProvisionControlUITicket(pid, bins.Dive)
	if err != nil {
		mp.stopBounded(2 * time.Second)
		return nil, err
	}
	if err := ipc.WriteTicketPointerExclusive(ptrPath, ticketPath); err != nil {
		_ = os.Remove(ticketPath)
		mp.stopBounded(2 * time.Second)
		return nil, err
	}

	o.mu.Lock()
	o.uiProc = mp
	o.uiPID = pid
	o.mu.Unlock()
	o.logger.Info("launched read-only Tutor UI (dive)", "pid", pid)
	return mp, nil
}

// RunUI starts cmd/dive in read-only Tutor mode, optionally enables controlled execution if
// initialConsent is explicitly true, and waits until either cmd/dive exits or ctx is cancelled.
func (o *Orchestrator) RunUI(ctx context.Context, uiArgs []string, initialConsent bool) error {
	uiProc, err := o.StartTutorUI(uiArgs)
	if err != nil {
		return err
	}
	if initialConsent {
		if _, err := o.EnableExecution(ctx, true); err != nil {
			o.logger.Warn("initial execution plane startup failed; staying in read-only tutor mode", "err", err)
		}
	}
	select {
	case <-ctx.Done():
		return o.Close(context.Background())
	case waitErr := <-uiProc.done:
		closeErr := o.Close(context.Background())
		if waitErr != nil {
			return waitErr
		}
		return closeErr
	}
}

// EnableExecution starts the controlled-execution plane (dive-broker via inherited stdin pipe
// bootstrap, dive-supervisor outside Windows Job Object, and persistent cmd/dive-approval)
// ONLY when consentAck is explicitly true (ADR-0004 fail-closed, serialized under opMu — Codex P1-07).
func (o *Orchestrator) EnableExecution(ctx context.Context, consentAck bool) (ExecutionStatus, error) {
	if !consentAck {
		return ExecutionStatus{Mode: "tutor"}, errors.New("launcher: explicit user consent required to enable controlled execution")
	}

	o.opMu.Lock()
	defer o.opMu.Unlock()
	return o.enableExecutionLocked(ctx)
}

func (o *Orchestrator) enableExecutionLocked(ctx context.Context) (ExecutionStatus, error) {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return ExecutionStatus{Mode: "tutor"}, errors.New("launcher: orchestrator closed")
	}
	if o.mode == "failed" {
		errMsg := o.lastErr
		o.mu.Unlock()
		return ExecutionStatus{Mode: "failed"}, fmt.Errorf("launcher: execution plane locked after unconfirmed cleanup (%s)", errMsg)
	}
	if o.mode == "controlled_exec" && o.brokerClient != nil {
		st := ExecutionStatus{
			Mode:        "controlled_exec",
			BrokerReady: true,
			ApprovalPID: o.approvalProc.pid(),
		}
		o.mu.Unlock()
		return st, nil
	}
	o.transitionGen++
	myGen := o.transitionGen
	o.mode = "starting"
	o.mu.Unlock()

	// Codex P1-06: Re-verify all sibling binaries immediately prior to spawning privileged helpers!
	bins, err := DiscoverSiblingBinaries(o.bins.Dir)
	if err != nil {
		o.setModeIfGen(myGen, "tutor", "")
		return ExecutionStatus{Mode: "tutor"}, err
	}

	// Codex P1-14: Fresh unpredictable session ID + session-scoped ledger file so old supervisors
	// can NEVER interfere with or delete a newer session's ledger snapshot!
	sessSuffix, err := randHex12()
	if err != nil {
		o.setModeIfGen(myGen, "tutor", "")
		return ExecutionStatus{Mode: "tutor"}, fmt.Errorf("launcher: CSPRNG session ID: %w", err)
	}
	sessionID := "dive-" + sessSuffix
	if strings.TrimSpace(o.cfg.SessionID) != "" {
		sessionID = o.cfg.SessionID + "-" + sessSuffix[:8]
	}
	ledgerPath := filepath.Join(o.stateDir, fmt.Sprintf("ledger-%s.json", sessionID))

	// Clean any stale broker socket or tickets before starting fresh broker.
	_ = os.Remove(o.brokerSocket)
	_ = os.RemoveAll(filepath.Join(o.runtimeDir, "t"))

	// 1. Mint 32-byte CSPRNG launcher bootstrap secret (passed strictly via inherited stdin pipe, NEVER on disk!).
	bootSecret := make([]byte, 32)
	if _, err := rand.Read(bootSecret); err != nil {
		o.setModeIfGen(myGen, "tutor", "")
		return ExecutionStatus{Mode: "tutor"}, fmt.Errorf("launcher: mint bootstrap secret: %w", err)
	}
	defer clear(bootSecret)

	launcherPrincipalID := fmt.Sprintf("launcher-%d-%s", os.Getpid(), sessSuffix[:8])
	brokerCmd := exec.Command(bins.Broker,
		"-smoke=false",
		"-serve",
		"-socket", o.brokerSocket,
		"-db", o.dbPath,
		"-session", sessionID,
		"-ledger-snapshot", ledgerPath,
		"-launcher-stdin-bootstrap",
	)
	brokerCmd.Env = replaceOrAppendEnv(os.Environ(), config.LocalLLMTokenFileEnv, o.localLLM.TokenFilePath())
	configureBackgroundCmd(brokerCmd)
	brokerStderr := newBoundedStderrCapture(4096)
	brokerCmd.Stderr = io.MultiWriter(os.Stderr, brokerStderr)
	stdinPipe, err := brokerCmd.StdinPipe()
	if err != nil {
		o.setModeIfGen(myGen, "tutor", "")
		return ExecutionStatus{Mode: "tutor"}, fmt.Errorf("launcher: create broker stdin pipe: %w", err)
	}
	brokerMP, err := startManaged(brokerCmd)
	if err != nil {
		_ = stdinPipe.Close()
		o.setModeIfGen(myGen, "tutor", "")
		return ExecutionStatus{Mode: "tutor"}, fmt.Errorf("launcher: start dive-broker: %w", err)
	}

	var localBC *ipc.Client
	var localHBCancel context.CancelFunc
	var localAppMP *managedProc
	var localSupMP *managedProc

	// Scoped local rollback touches ONLY processes created in this failed transaction (Codex P1-07).
	rollbackLocal := func(cause error) (ExecutionStatus, error) {
		if localHBCancel != nil {
			localHBCancel()
		}
		if localBC != nil {
			sdCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = localBC.Call(sdCtx, ipc.MsgBrokerShutdown, ipc.BrokerShutdownRequest{Reason: "startup rollback"}, nil)
			cancel()
			_ = localBC.Close()
		}
		if brokerMP != nil {
			brokerMP.stopBounded(2 * time.Second)
		}
		if localAppMP != nil {
			localAppMP.stopBounded(2 * time.Second)
		}
		if localSupMP != nil {
			if exited, _ := localSupMP.waitTimeout(2 * time.Second); !exited {
				localSupMP.stopBounded(1 * time.Second)
			}
		}
		_ = os.RemoveAll(filepath.Join(o.runtimeDir, "t"))
		_ = os.Remove(o.brokerSocket)
		o.setModeIfGen(myGen, "tutor", "")
		return ExecutionStatus{Mode: "tutor"}, cause
	}

	bootPayload := ipc.LauncherBootstrap{
		PrincipalID:    launcherPrincipalID,
		LauncherPID:    os.Getpid(),
		LauncherBinary: o.launcherBin,
		SecretHex:      hex.EncodeToString(bootSecret),
		IssuedAtUnixMs: time.Now().UTC().UnixMilli(),
	}
	wErr := ipc.WriteBootstrapToWriter(stdinPipe, bootPayload)
	bootPayload.SecretHex = ""
	cErr := stdinPipe.Close()
	if wErr != nil || cErr != nil {
		return rollbackLocal(fmt.Errorf("launcher: write broker bootstrap pipe: %w", errors.Join(wErr, cErr)))
	}

	// 2. Dial dive-broker with bounded retry until socket is bound and mutually authenticated.
	dialCtx, dialCancel := context.WithTimeout(ctx, brokerDialTimeout)
	defer dialCancel()
	brokerClient, err := o.dialBrokerWithRetry(dialCtx, brokerMP, brokerStderr, launcherPrincipalID, bootSecret)
	if err != nil {
		return rollbackLocal(err)
	}
	localBC = brokerClient
	hbCtx, hbCancel := context.WithCancel(context.Background())
	localHBCancel = hbCancel
	brokerClient.StartHeartbeat(hbCtx, defaultControlHeartbeat)

	provisionLocal := func(role domain.PrincipalRole, pid int, binPath string) (ipc.ProvisionPeerResponse, error) {
		pCtx, pCancel := context.WithTimeout(ctx, 5*time.Second)
		defer pCancel()
		var resp ipc.ProvisionPeerResponse
		if err := brokerClient.Call(pCtx, ipc.MsgProvisionPeer, ipc.ProvisionPeerRequest{
			Role:       role,
			PID:        pid,
			BinaryPath: binPath,
		}, &resp); err != nil {
			return ipc.ProvisionPeerResponse{}, err
		}
		return resp, nil
	}

	// 3. Spawn dive-supervisor (crash-recovery watchdog — intentionally NOT attached to Windows Job Object!).
	supCmd := exec.Command(bins.Supervisor,
		"-ledger-snapshot", ledgerPath,
		"-session-id", sessionID,
		"-ticket-stdin",
	)
	configureBackgroundCmd(supCmd)
	supCmd.Stderr = os.Stderr
	supStdin, err := supCmd.StdinPipe()
	if err != nil {
		return rollbackLocal(fmt.Errorf("launcher: supervisor stdin pipe: %w", err))
	}
	supMP, err := startManaged(supCmd)
	if err != nil {
		_ = supStdin.Close()
		return rollbackLocal(fmt.Errorf("launcher: start dive-supervisor: %w", err))
	}
	localSupMP = supMP

	supProv, err := provisionLocal(domain.RoleSupervisor, supMP.pid(), bins.Supervisor)
	if err != nil {
		_ = supStdin.Close()
		return rollbackLocal(fmt.Errorf("launcher: provision supervisor peer: %w", err))
	}
	_, wErr = io.WriteString(supStdin, supProv.TicketPath+"\n")
	cErr = supStdin.Close()
	if wErr != nil || cErr != nil {
		return rollbackLocal(fmt.Errorf("launcher: deliver supervisor ticket path: %w", errors.Join(wErr, cErr)))
	}

	// 4. Spawn persistent isolated cmd/dive-approval (MUST attach to ChildGuard on Windows; Codex P1-17).
	appCmd := exec.Command(bins.Approval, "-ticket-stdin")
	appCmd.Stderr = os.Stderr
	appStdin, err := appCmd.StdinPipe()
	if err != nil {
		return rollbackLocal(fmt.Errorf("launcher: approval stdin pipe: %w", err))
	}
	appMP, err := startManaged(appCmd)
	if err != nil {
		_ = appStdin.Close()
		return rollbackLocal(fmt.Errorf("launcher: start dive-approval: %w", err))
	}
	localAppMP = appMP
	if err := o.guard.Attach(appMP.pid()); err != nil {
		_ = appStdin.Close()
		return rollbackLocal(fmt.Errorf("launcher: attach dive-approval to process guard failed: %w", err))
	}

	appProv, err := provisionLocal(domain.RoleApproval, appMP.pid(), bins.Approval)
	if err != nil {
		_ = appStdin.Close()
		return rollbackLocal(fmt.Errorf("launcher: provision approval peer: %w", err))
	}
	_, wErr = io.WriteString(appStdin, appProv.TicketPath+"\n")
	cErr = appStdin.Close()
	if wErr != nil || cErr != nil {
		return rollbackLocal(fmt.Errorf("launcher: deliver approval ticket path: %w", errors.Join(wErr, cErr)))
	}

	// 5. Wait until broker confirms RoleApproval, RoleSupervisor, !Draining, and MonitorHealthy (Codex P1-09).
	readyCtx, readyCancel := context.WithTimeout(ctx, execReadyTimeout)
	defer readyCancel()
	status, err := o.waitForExecutionReady(readyCtx, brokerClient, brokerMP, appMP, supMP)
	if err != nil {
		return rollbackLocal(err)
	}

	// Publish generation atomically under o.mu.
	o.mu.Lock()
	o.activeSession = sessionID
	o.brokerProc = brokerMP
	o.brokerClient = brokerClient
	o.brokerHBCancel = hbCancel
	o.approvalProc = appMP
	o.supervisorProc = supMP
	o.mode = "controlled_exec"
	o.mu.Unlock()

	// Codex P1-10: Monitor liveness of all mandatory execution children; if any dies unexpectedly,
	// immediately tear down the execution plane for myGen so the UI never believes exec is live.
	go o.watchExecutionChildren(myGen, brokerClient, brokerMP, appMP, supMP)

	o.logger.Info("controlled execution plane ready",
		"session", sessionID,
		"broker_pid", brokerMP.pid(),
		"approval_pid", appMP.pid(),
		"supervisor_pid", supMP.pid(),
		"epoch", status.Epoch,
	)
	return ExecutionStatus{
		Mode:        "controlled_exec",
		BrokerReady: true,
		ApprovalPID: appMP.pid(),
		Epoch:       status.Epoch,
	}, nil
}

func (o *Orchestrator) setModeIfGen(gen uint64, mode, errMsg string) {
	o.mu.Lock()
	if o.transitionGen == gen {
		o.mode = mode
		o.lastErr = errMsg
	}
	o.mu.Unlock()
}

func (o *Orchestrator) watchExecutionChildren(gen uint64, bc *ipc.Client, brokerMP, appMP, supMP *managedProc) {
	var reason string
	select {
	case <-bc.Done():
		reason = "broker IPC connection dropped unexpectedly"
	case <-brokerMP.done:
		reason = "dive-broker process exited unexpectedly"
	case <-appMP.done:
		reason = "dive-approval process exited unexpectedly"
	case <-supMP.done:
		reason = "dive-supervisor watchdog exited unexpectedly"
	}

	o.mu.Lock()
	stillCurrent := o.transitionGen == gen && o.mode == "controlled_exec" && !o.closed
	o.mu.Unlock()
	if !stillCurrent {
		return
	}
	o.logger.Warn("critical controlled-execution child terminated; revoking execution plane fail-closed", "reason", reason)
	_ = o.DisableExecution(context.Background(), reason)
}

func (o *Orchestrator) dialBrokerWithRetry(ctx context.Context, brokerMP *managedProc, brokerStderr *boundedStderrCapture, principalID string, secret []byte) (*ipc.Client, error) {
	var lastErr error
	for {
		c, err := ipc.Dial(ctx, o.brokerSocket, principalID, secret)
		if err == nil {
			// Verify mutual server authentication immediately via MsgBrokerStatus.
			var st ipc.BrokerStatusResponse
			if sErr := c.Call(ctx, ipc.MsgBrokerStatus, nil, &st); sErr == nil {
				return c, nil
			} else {
				_ = c.Close()
				lastErr = sErr
			}
		} else {
			lastErr = err
		}
		select {
		case exitErr := <-brokerMP.done:
			if brokerStderr != nil {
				if cause := classifyBrokerExitCause(brokerStderr.String()); cause != "" {
					return nil, fmt.Errorf("launcher: dive-broker exited during startup (%s): %v", cause, exitErr)
				}
			}
			return nil, fmt.Errorf("launcher: dive-broker exited during startup: %v (last dial err: %v)", exitErr, lastErr)
		case <-ctx.Done():
			return nil, fmt.Errorf("launcher: timed out connecting to dive-broker: %w (last err: %v)", ctx.Err(), lastErr)
		case <-time.After(40 * time.Millisecond):
		}
	}
}

func (o *Orchestrator) waitForExecutionReady(ctx context.Context, bc *ipc.Client, brokerMP, appMP, supMP *managedProc) (ipc.BrokerStatusResponse, error) {
	for {
		callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		var st ipc.BrokerStatusResponse
		err := bc.Call(callCtx, ipc.MsgBrokerStatus, nil, &st)
		cancel()
		if err == nil && !st.Draining && st.ApprovalReady && st.SupervisorReady && (!o.cfg.RequireHealthyTakeover || st.MonitorHealthy) {
			return st, nil
		}
		select {
		case exitErr := <-brokerMP.done:
			return ipc.BrokerStatusResponse{}, fmt.Errorf("launcher: dive-broker exited before ready: %v", exitErr)
		case exitErr := <-appMP.done:
			return ipc.BrokerStatusResponse{}, fmt.Errorf("launcher: dive-approval exited before ready: %v", exitErr)
		case exitErr := <-supMP.done:
			return ipc.BrokerStatusResponse{}, fmt.Errorf("launcher: dive-supervisor exited before ready: %v", exitErr)
		case <-ctx.Done():
			return ipc.BrokerStatusResponse{}, fmt.Errorf("launcher: timed out waiting for execution readiness: %w (approval=%v supervisor=%v monitor=%v draining=%v)",
				ctx.Err(), st.ApprovalReady, st.SupervisorReady, st.MonitorHealthy, st.Draining)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (o *Orchestrator) provisionBrokerPeer(ctx context.Context, role domain.PrincipalRole, pid int, binPath string) (ipc.ProvisionPeerResponse, error) {
	o.mu.Lock()
	bc := o.brokerClient
	o.mu.Unlock()
	if bc == nil {
		return ipc.ProvisionPeerResponse{}, errors.New("launcher: broker is not active")
	}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var resp ipc.ProvisionPeerResponse
	if err := bc.Call(callCtx, ipc.MsgProvisionPeer, ipc.ProvisionPeerRequest{
		Role:       role,
		PID:        pid,
		BinaryPath: binPath,
	}, &resp); err != nil {
		return ipc.ProvisionPeerResponse{}, err
	}
	return resp, nil
}

// DisableExecution performs serialized, ordered cross-platform shutdown of the controlled-execution plane:
// proposers/MCP -> authenticated MsgBrokerShutdown (checking Cleaned=true!) -> wait broker clean exit
// (with supervisor alive!) -> reap dive-approval -> wait dive-supervisor recovery -> clean tickets (Codex P1-07 & P1-13).
func (o *Orchestrator) DisableExecution(ctx context.Context, reason string) error {
	o.opMu.Lock()
	defer o.opMu.Unlock()
	return o.disableExecutionLocked(ctx, reason)
}

func (o *Orchestrator) disableExecutionLocked(ctx context.Context, reason string) error {
	o.mu.Lock()
	o.transitionGen++
	myGen := o.transitionGen
	bc := o.brokerClient
	hbCancel := o.brokerHBCancel
	brokerMP := o.brokerProc
	appMP := o.approvalProc
	supMP := o.supervisorProc
	mcps := make([]*managedProc, 0, len(o.mcpProcs))
	for mp := range o.mcpProcs {
		mcps = append(mcps, mp)
	}
	o.brokerClient = nil
	o.brokerHBCancel = nil
	o.brokerProc = nil
	o.approvalProc = nil
	o.supervisorProc = nil
	o.mcpProcs = make(map[*managedProc]struct{})
	if bc != nil || brokerMP != nil || appMP != nil || supMP != nil {
		o.mode = "stopping"
	} else if o.mode != "failed" {
		o.mode = "tutor"
	}
	o.mu.Unlock()

	if hbCancel != nil {
		hbCancel()
	}

	// 1. Stop any running proposers / MCP sessions before draining broker.
	for _, mp := range mcps {
		mp.stopBounded(2 * time.Second)
	}

	// 2. Ask broker to latch draining, release InputLedger, and confirm Cleaned=true via authenticated IPC.
	var errs []error
	brokerCleaned := (bc == nil && brokerMP == nil)
	if bc != nil {
		sdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		var resp ipc.BrokerShutdownResponse
		if err := bc.Call(sdCtx, ipc.MsgBrokerShutdown, ipc.BrokerShutdownRequest{Reason: reason}, &resp); err != nil {
			errs = append(errs, fmt.Errorf("broker shutdown IPC failed: %w", err))
		} else if !resp.Cleaned || resp.CleanupErr != "" {
			errs = append(errs, fmt.Errorf("broker ledger cleanup unconfirmed (cleaned=%v err=%q)", resp.Cleaned, resp.CleanupErr))
		} else {
			brokerCleaned = true
		}
		cancel()
		_ = bc.Close()
	}

	// 3. Wait for broker to exit cleanly while dive-supervisor stays alive as crash safety net.
	if brokerMP != nil {
		exited, waitErr := brokerMP.waitTimeout(gracefulExitTimeout)
		if !exited {
			errs = append(errs, errors.New("dive-broker did not exit gracefully; forced stop"))
			brokerCleaned = false
			brokerMP.stopBounded(2 * time.Second)
		} else if waitErr != nil {
			errs = append(errs, fmt.Errorf("dive-broker exited with error: %w", waitErr))
			brokerCleaned = false
		}
	}

	// 4. Reap isolated approval UI (exits automatically on broker disconnect; bounded fallback).
	if appMP != nil {
		if exited, _ := appMP.waitTimeout(2 * time.Second); !exited {
			appMP.stopBounded(1 * time.Second)
		}
	}

	// 5. Wait generously for crash-recovery watchdog to complete ledger inspection/release cleanly (Codex P1-13).
	if supMP != nil {
		exited, supErr := supMP.waitTimeout(supervisorExitTimeout)
		if !exited {
			errs = append(errs, errors.New("dive-supervisor did not confirm clean exit"))
			supMP.stopBounded(1 * time.Second)
		} else if supErr != nil {
			errs = append(errs, fmt.Errorf("dive-supervisor recovery failed: %w", supErr))
		} else if !brokerCleaned {
			// Supervisor exited 0 cleanly AFTER broker exited -> crash recovery succeeded cleanly!
			brokerCleaned = true
			errs = nil
		}
	}

	_ = os.RemoveAll(filepath.Join(o.runtimeDir, "t"))
	_ = os.Remove(o.brokerSocket)

	joined := errors.Join(errs...)
	if joined != nil || !brokerCleaned {
		// Fail closed: lock execution plane in "failed" state until user restarts cleanly (Codex P1-13).
		msg := "cleanup unconfirmed"
		if joined != nil {
			msg = joined.Error()
		}
		o.setModeIfGen(myGen, "failed", msg)
		if joined == nil {
			joined = errors.New("launcher: controlled execution cleanup unconfirmed")
		}
		return joined
	}

	o.setModeIfGen(myGen, "tutor", "")
	return nil
}

// RunMCPStdio dynamically provisions a fresh RoleMCP session against a live SafetyBroker
// ONLY when consentAck is explicitly true (Codex P0-01 — zero silent auto-consent!).
func (o *Orchestrator) RunMCPStdio(ctx context.Context, consentAck bool) error {
	if !consentAck {
		return errors.New("launcher: --mcp-stdio requires explicit --accept-execution-consent (fail-closed)")
	}
	bins, err := DiscoverSiblingBinaries(o.bins.Dir)
	if err != nil {
		return err
	}
	if _, err := o.EnableExecution(ctx, true); err != nil {
		return fmt.Errorf("launcher: start execution plane for MCP stdio: %w", err)
	}
	defer func() { _ = o.DisableExecution(context.Background(), "mcp stdio session ended") }()

	ptrPath := filepath.Join(o.runtimeDir, fmt.Sprintf("mcp-%d.ptr", o.ticketSeq.Add(1)))
	cmd := exec.Command(bins.MCP, "-ticket-pointer", ptrPath)
	cmd.Env = replaceOrAppendEnv(os.Environ(), config.LocalLLMTokenFileEnv, o.localLLM.TokenFilePath())
	configureBackgroundCmd(cmd)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	mp, err := startManaged(cmd)
	if err != nil {
		return fmt.Errorf("launcher: start dive-mcp: %w", err)
	}
	if err := o.guard.Attach(mp.pid()); err != nil {
		mp.stopBounded(2 * time.Second)
		return fmt.Errorf("launcher: attach dive-mcp to process guard failed: %w", err)
	}

	o.mu.Lock()
	o.mcpProcs[mp] = struct{}{}
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		delete(o.mcpProcs, mp)
		o.mu.Unlock()
	}()

	prov, err := o.provisionBrokerPeer(ctx, domain.RoleMCP, mp.pid(), bins.MCP)
	if err != nil {
		mp.stopBounded(2 * time.Second)
		return fmt.Errorf("launcher: provision RoleMCP peer: %w", err)
	}
	if err := ipc.WriteTicketPointerExclusive(ptrPath, prov.TicketPath); err != nil {
		_ = os.Remove(prov.TicketPath)
		mp.stopBounded(2 * time.Second)
		return fmt.Errorf("launcher: write MCP ticket pointer: %w", err)
	}

	select {
	case <-ctx.Done():
		mp.stopBounded(2 * time.Second)
		return nil
	case waitErr := <-mp.done:
		return waitErr
	}
}

// handleControlIPC serves dive-launcher's local AF_UNIX control socket strictly for verified RoleUI.
func (o *Orchestrator) handleControlIPC(ctx context.Context, vp ipc.VerifiedPrincipal, msgType string, payload []byte) (any, error) {
	if vp.Role != domain.RoleUI {
		return nil, ipc.ErrForbiddenRole
	}
	switch msgType {
	case ipc.MsgBrokerStatus:
		o.mu.Lock()
		mode := o.mode
		sess := o.activeSession
		o.mu.Unlock()
		return ipc.BrokerStatusResponse{
			SessionID:     sess,
			ApprovalReady: mode == "controlled_exec",
		}, nil

	case ipc.MsgUserIntent:
		var req ipc.UserIntentRequest
		if len(payload) > 0 {
			if err := json.Unmarshal(payload, &req); err != nil {
				return nil, fmt.Errorf("launcher: decode user intent: %w", err)
			}
		}
		switch req.Action {
		case "status":
			o.mu.Lock()
			mode := o.mode
			appPID := o.approvalProc.pid()
			ready := o.brokerClient != nil && mode == "controlled_exec"
			detail := o.lastErr
			o.mu.Unlock()
			return ipc.UserIntentResponse{
				Mode:        mode,
				ApprovalPID: appPID,
				BrokerReady: ready,
				Detail:      detail,
			}, nil

		case "enable_execution":
			if !req.ConsentAcknowledged {
				return nil, errors.New("launcher: explicit user consent required")
			}
			st, err := o.EnableExecution(ctx, true)
			if err != nil {
				return nil, err
			}
			// Provision a strictly read-only RoleUI broker ticket for the caller's exact verified OS peer!
			uiProv, err := o.provisionBrokerPeer(ctx, domain.RoleUI, vp.Peer.PID, vp.Peer.BinaryPath)
			if err != nil {
				// Codex P1-24: Roll back execution plane if RoleUI read ticket provisioning fails!
				_ = o.DisableExecution(context.Background(), "RoleUI broker ticket provisioning failed")
				return nil, fmt.Errorf("launcher: provision RoleUI broker read ticket: %w", err)
			}
			return ipc.UserIntentResponse{
				Mode:             st.Mode,
				BrokerTicketPath: uiProv.TicketPath,
				ApprovalPID:      st.ApprovalPID,
				BrokerReady:      st.BrokerReady,
			}, nil

		case "disable_execution":
			if err := o.DisableExecution(ctx, "user switched to read-only tutor mode"); err != nil {
				// Codex P1-24: Propagate disable/cleanup failure as an IPC error instead of masking as Tutor success!
				return nil, err
			}
			return ipc.UserIntentResponse{
				Mode:        "tutor",
				BrokerReady: false,
			}, nil

		case "emergency_stop":
			o.mu.Lock()
			bc := o.brokerClient
			mode := o.mode
			appPID := o.approvalProc.pid()
			o.mu.Unlock()
			if bc == nil {
				return ipc.UserIntentResponse{
					Mode:        mode,
					ApprovalPID: appPID,
					BrokerReady: false,
					Detail:      "no active broker",
				}, nil
			}
			stopCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			var stopResp ipc.EmergencyStopResponse
			err := bc.Call(stopCtx, ipc.MsgEmergencyStop, ipc.EmergencyStopPayload{
				Reason: domain.RevokeEscTerminate,
				Detail: "UI emergency stop relayed by dive-launcher",
			}, &stopResp)
			cancel()
			if err != nil {
				return nil, fmt.Errorf("launcher: emergency stop unconfirmed: %w", err)
			}
			if stopResp.CleanupErr != "" {
				return nil, fmt.Errorf("launcher: emergency stop ledger cleanup failed: %s", stopResp.CleanupErr)
			}
			return ipc.UserIntentResponse{
				Mode:        mode,
				ApprovalPID: appPID,
				BrokerReady: true,
				Detail:      fmt.Sprintf("revoked epoch %d -> %d", stopResp.OldEpoch, stopResp.NewEpoch),
			}, nil

		case "local_llm_status":
			st := o.localLLM.Status()
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalLLM: &st}, nil

		case "local_llm_download":
			st, err := o.localLLM.StartDownload(req.ModelID, req.UseMirror)
			if err != nil {
				return nil, err
			}
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalLLM: &st}, nil

		case "local_llm_cancel":
			st := o.localLLM.CancelDownload()
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalLLM: &st}, nil

		case "local_llm_start":
			st, err := o.localLLM.Start(ctx, req.ModelID, req.CustomGGUFPath, req.CustomMMProjPath, config.LocalAccelerator(req.Accelerator), req.Port, req.ContextSize)
			if err != nil {
				return nil, err
			}
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalLLM: &st}, nil

		case "local_llm_stop":
			if err := o.localLLM.Stop(ctx); err != nil {
				return nil, err
			}
			st := o.localLLM.Status()
			return ipc.UserIntentResponse{Mode: o.currentMode(), LocalLLM: &st}, nil

		default:
			return nil, fmt.Errorf("launcher: unknown user intent action %q", req.Action)
		}

	default:
		return nil, ipc.ErrForbiddenRole
	}
}

// Close shuts down the controlled-execution plane, UI child, control server, Win32 Job Object,
// and private runtime directory cleanly (serialized under opMu — Codex P1-07).
func (o *Orchestrator) Close(ctx context.Context) error {
	o.opMu.Lock()
	defer o.opMu.Unlock()

	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return nil
	}
	o.closed = true
	uiMP := o.uiProc
	o.uiProc = nil
	o.mu.Unlock()

	errExec := o.disableExecutionLocked(ctx, "launcher shutdown")
	var errLocal error
	if o.localLLM != nil {
		errLocal = o.localLLM.Close(ctx)
	}
	if uiMP != nil {
		uiMP.stopBounded(2 * time.Second)
	}
	var errSrv error
	if o.controlSrv != nil {
		errSrv = o.controlSrv.Close()
	}
	var errGuard error
	if o.guard != nil {
		errGuard = o.guard.Close()
	}
	if o.ownRuntimeDir {
		_ = os.RemoveAll(o.runtimeDir)
	}
	return errors.Join(errExec, errLocal, errSrv, errGuard)
}

func (o *Orchestrator) currentMode() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.mode
}

// MCPConfigJSON returns a ready-to-paste Claude Desktop / Cursor / Codex MCP client config snippet
// WITHOUT silently attaching --accept-execution-consent (Codex P0-01: user must explicitly opt in
// after reviewing controlled execution permissions!).
func MCPConfigJSON(launcherExe string) (string, error) {
	if strings.TrimSpace(launcherExe) == "" {
		exe, err := os.Executable()
		if err != nil {
			launcherExe = "dive-launcher"
		} else {
			launcherExe = exe
		}
	}
	cfg := map[string]any{
		"mcpServers": map[string]any{
			"divemakeup": map[string]any{
				"command": launcherExe,
				"args":    []string{"--mcp-stdio"},
				"_note":   "Add \"--accept-execution-consent\" to args ONLY after reviewing controlled execution & OS approval requirements.",
			},
		},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw) + "\n", nil
}
