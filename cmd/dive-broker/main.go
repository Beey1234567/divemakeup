package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/web-casa/divemakeup/internal/broker"
	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/executor"
	"github.com/web-casa/divemakeup/internal/ipc"
	"github.com/web-casa/divemakeup/internal/platform/observe"
	"github.com/web-casa/divemakeup/internal/platform/takeover"
	"github.com/web-casa/divemakeup/internal/ports"
	"github.com/web-casa/divemakeup/internal/store"
	"github.com/web-casa/divemakeup/internal/telemetry"
)

// smokeNoopExecutor is strictly for M0 structural smoke checks — it performs NO OS input injection.
type smokeNoopExecutor struct{}

func (smokeNoopExecutor) Execute(_ context.Context, _ domain.Action) (domain.Outcome, error) {
	return domain.OutcomeVerified, nil
}
func (smokeNoopExecutor) ReleaseKey(string) error    { return nil }
func (smokeNoopExecutor) ReleaseButton(string) error { return nil }

func smokeVerifier(_ context.Context, p domain.ActionProposal) (domain.ObservationSnapshot, error) {
	return domain.ObservationSnapshot{
		ObservationID: p.ObservationID,
		SessionID:     p.SessionID,
		Epoch:         p.Epoch,
		CapturedAt:    time.Now(),
		ActiveWindow: domain.WindowIdentity{
			WindowID:             "smoke-win",
			PID:                  os.Getpid(),
			ProcessStartUnixNano: 1,
			AppID:                "divemakeup.smoke",
			Title:                "M0 Smoke",
			Integrity:            domain.IntegrityMedium,
		},
	}, nil
}

func mintRandomSourceTag() (uint64, error) {
	var b [8]byte
	for i := 0; i < 4; i++ {
		if _, err := rand.Read(b[:]); err != nil {
			return 0, fmt.Errorf("broker: CSPRNG unavailable for takeover source tag: %w", err)
		}
		if tag := binary.LittleEndian.Uint64(b[:]); tag != 0 {
			return tag, nil
		}
	}
	return 0, fmt.Errorf("broker: CSPRNG generated zero source tag repeatedly")
}

func runHardwareProbe(logger *slog.Logger, extraExcludePID int, probeFrames int) int {
	if probeFrames < 1 {
		probeFrames = 1
	}
	if probeFrames > 10 {
		probeFrames = 10
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(6+probeFrames*2)*time.Second)
	defer cancel()

	var excludePIDs []int
	if extraExcludePID > 0 {
		excludePIDs = []int{extraExcludePID}
	}
	obs := observe.New(observe.Options{ExcludePIDs: excludePIDs})
	defer obs.Close()
	rep := obs.Probe(ctx, "m0-probe", 1)
	if rep.Err != "" {
		rep.Err = telemetry.RedactString(rep.Err)
	}

	type warmFrameMetric struct {
		TotalMS            float64 `json:"total_ms"`
		BackendCaptureMS   float64 `json:"backend_capture_ms"`
		PrivacyComposeMS   float64 `json:"privacy_compose_ms"`
		EncodedBytes       int     `json:"encoded_bytes"`
		NonBlackPixelRatio float64 `json:"non_black_pixel_ratio"`
	}
	var warmFrameDurationsMS []float64
	var warmMetrics []warmFrameMetric
	if rep.Err == "" && probeFrames > 1 {
		warmFrameDurationsMS = make([]float64, 0, probeFrames-1)
		warmMetrics = make([]warmFrameMetric, 0, probeFrames-1)
		for i := 2; i <= probeFrames; i++ {
			wrep := obs.Probe(ctx, "m0-probe", uint64(i))
			elapsedMS := float64(wrep.CaptureDuration.Microseconds()) / 1000.0
			warmFrameDurationsMS = append(warmFrameDurationsMS, elapsedMS)
			warmMetrics = append(warmMetrics, warmFrameMetric{
				TotalMS:            elapsedMS,
				BackendCaptureMS:   wrep.BackendCaptureMS,
				PrivacyComposeMS:   wrep.PrivacyComposeMS,
				EncodedBytes:       wrep.EncodedBytes,
				NonBlackPixelRatio: wrep.NonBlackPixelRatio,
			})
			if wrep.Err != "" {
				rep.Err = telemetry.RedactString(wrep.Err)
				break
			}
		}
	}

	watcher := takeover.New(takeover.Options{})
	watchCtx, watchCancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	watchErr := watcher.Start(watchCtx, func(_ ports.TakeoverSignal) {})
	var watchHealthy bool
	var beats uint64
	if watchErr == nil {
		// Verify sustained periodic heartbeats (not just the initial startup beat) before stopping.
		deadline := time.Now().Add(650 * time.Millisecond)
		for time.Now().Before(deadline) {
			if watcher.BeatCount() >= 2 {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		watchHealthy = watcher.Healthy()
		beats = watcher.BeatCount()
	}
	watchCancel()
	watcher.Wait()

	type probeOutput struct {
		Observe              observe.ProbeReport `json:"observe"`
		WarmFrameDurationsMS []float64           `json:"warm_frame_durations_ms,omitempty"`
		WarmFrameMetrics     []warmFrameMetric   `json:"warm_frame_metrics,omitempty"`
		TakeoverHealthy      bool                `json:"takeover_healthy"`
		TakeoverBeats        uint64              `json:"takeover_beats"`
		TakeoverErr          string              `json:"takeover_err,omitempty"`
	}
	out := probeOutput{
		Observe:              rep,
		WarmFrameDurationsMS: warmFrameDurationsMS,
		WarmFrameMetrics:     warmMetrics,
		TakeoverHealthy:      watchHealthy,
		TakeoverBeats:        beats,
	}
	if watchErr != nil {
		out.TakeoverErr = telemetry.RedactString(watchErr.Error())
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		logger.Error("encode probe report failed", "err", err)
		return 1
	}
	// Fail-closed exit status: BOTH observation and sustained takeover monitoring MUST succeed.
	if rep.Err != "" || watchErr != nil || !watchHealthy || beats < 2 {
		return 1
	}
	return 0
}

func resolveBrokerBinDir() (string, error) {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return "", fmt.Errorf("broker: resolve executable path: %w", err)
	}
	if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil && resolved != "" {
		exe = resolved
	}
	return filepath.Clean(filepath.Dir(exe)), nil
}

func runServeDaemon(logger *slog.Logger, socketPath, sessionID, dbPath, ledgerPath string, stdinBootstrap bool) int {
	binDir, err := resolveBrokerBinDir()
	if err != nil {
		logger.Error("fail-closed: cannot resolve trusted sibling binary dir", "err", err)
		return 1
	}

	// Codex P0-03: Validate inherited launcher bootstrap + parent PID + exact dive-launcher basename
	// BEFORE opening SQLite, binding any IPC socket, or starting OS monitors!
	var boot ipc.LauncherBootstrap
	var bootSecret []byte
	if stdinBootstrap {
		var bErr error
		boot, bootSecret, bErr = ipc.ReadBootstrapFromReader(os.Stdin)
		if bErr != nil {
			logger.Error("fail-closed: read inherited launcher bootstrap failed", "err", bErr)
			return 1
		}
		defer clear(bootSecret)
		ppid, pErr := actualParentPID()
		if pErr != nil || ppid != boot.LauncherPID {
			logger.Error("fail-closed: bootstrap launcher PID does not match actual OS parent PID", "claimed", boot.LauncherPID, "ppid", ppid, "err", pErr)
			return 1
		}
		canonLauncher, lErr := filepath.EvalSymlinks(boot.LauncherBinary)
		if lErr != nil || filepath.Clean(filepath.Dir(canonLauncher)) != binDir {
			logger.Error("fail-closed: bootstrap launcher binary outside trusted sibling dir")
			return 1
		}
		base := filepath.Base(canonLauncher)
		if (runtime.GOOS == "windows" && !strings.EqualFold(base, "dive-launcher.exe")) ||
			(runtime.GOOS != "windows" && base != "dive-launcher") {
			logger.Error("fail-closed: bootstrap binary is not dive-launcher", "base", base)
			return 1
		}
	}

	cfgDir, err := os.UserConfigDir()
	if err != nil || cfgDir == "" {
		logger.Error("fail-closed: cannot resolve user config directory for durable state", "err", err)
		return 1
	}
	var ownSocketDir string
	if socketPath == "" {
		// Codex P1-05: Always use a dedicated private subdir, never OS TempDir root.
		sDir, mErr := os.MkdirTemp("", "dv-b-")
		if mErr != nil {
			logger.Error("fail-closed: create private broker socket dir failed", "err", mErr)
			return 1
		}
		if runtime.GOOS != "windows" && ipc.ValidateSocketPath(filepath.Join(sDir, "b.sock")) != nil {
			_ = os.RemoveAll(sDir)
			sDir, mErr = os.MkdirTemp("/tmp", "dv-b-")
			if mErr != nil {
				logger.Error("fail-closed: create fallback /tmp broker socket dir failed", "err", mErr)
				return 1
			}
		}
		ownSocketDir = sDir
		defer func() { _ = os.RemoveAll(ownSocketDir) }()
		socketPath = filepath.Join(sDir, "b.sock")
	}
	if dbPath == "" {
		dbPath = filepath.Join(cfgDir, "DiveMakeup", "state", "divemakeup.db")
	}
	if sessionID == "" {
		sessionID = fmt.Sprintf("broker-%d", time.Now().Unix())
	}

	// Pass empty instanceID so store.Open ALWAYS mints a unique CSPRNG fencing ID independent of sessionID (Codex P1-9, Pi P1-3).
	taskStore, err := store.Open(dbPath, "")
	if err != nil {
		logger.Error("fail-closed: open authoritative SQLite WAL store failed", "err", err)
		return 1
	}
	defer func() { _ = taskStore.Close() }()
	if recovered, rErr := taskStore.RecoverInterruptedTasks(context.Background()); rErr != nil {
		logger.Error("fail-closed: fenced recovery of interrupted tasks failed", "err", rErr)
		return 1
	} else if recovered > 0 {
		logger.Warn("recovered interrupted tasks from previous broker instance (paused for user resume)", "count", recovered)
	}

	sourceTag, err := mintRandomSourceTag()
	if err != nil {
		logger.Error("fail-closed: cannot mint CSPRNG source tag", "err", err)
		return 1
	}
	epochs := domain.NewEpochController()
	ledger := broker.NewInputLedger(sessionID, epochs.Current(), ledgerPath)
	rec := telemetry.NewRecorder(1024)
	obs := observe.New(observe.Options{})
	defer obs.Close()

	var watcher *takeover.Watcher
	exec := executor.New(executor.Options{
		SourceTag: sourceTag,
		OnAutomationState: func(active bool) {
			if watcher != nil {
				watcher.SetAutomationActive(active)
			}
		},
	})

	liveVerifier := func(ctx context.Context, p domain.ActionProposal) (domain.ObservationSnapshot, error) {
		capReq := ports.CaptureRequest{
			SessionID: p.SessionID,
			Epoch:     p.Epoch,
			ShareMode: domain.ShareFollowActive,
		}
		if p.Action.DisplayID != "" {
			capReq.ShareMode = domain.SharePinnedDisplay
			capReq.AuthorizedDisplayIDs = []string{p.Action.DisplayID}
		}
		snap, err := obs.Capture(ctx, capReq)
		if err != nil {
			return domain.ObservationSnapshot{}, err
		}
		if snap.ObservationID == "" {
			snap.ObservationID = fmt.Sprintf("obs-%d", time.Now().UnixNano())
		}
		if p.Action.Kind == domain.ActionFocusWindow && strings.TrimSpace(p.Action.TargetWindowID) != "" {
			if targetWin, lErr := obs.LookupWindow(ctx, p.Action.TargetWindowID); lErr == nil {
				snap.FocusTargetWindow = &targetWin
			}
		}
		snap.TargetRegionDigest = broker.ComputeFrameDigest(snap.EncodedJPEG)
		return snap, nil
	}

	ctx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSig()

	daemon, err := broker.NewDaemon(broker.DaemonConfig{
		SocketPath:    socketPath,
		Store:         taskStore,
		AllowedBinDir: binDir,
		TicketDir:     filepath.Join(filepath.Dir(socketPath), "t"),
		BrokerConfig: broker.Config{
			SessionID:              sessionID,
			Epochs:                 epochs,
			Ledger:                 ledger,
			Executor:               exec,
			Verifier:               liveVerifier,
			PreDispatchSettleDelay: 35 * time.Millisecond, // Pi Shard 1 P1-1: single-capture JPEG patch verification active in production.
			PostApprovalFocusWait:  broker.DefaultPostApprovalFocusWait,
			Telemetry:              rec,
			RelaxedApproval:        false, // Codex P0-1: Always enforce strict interactive approval in production builds.
		},
		OnApprovalStart: func(ttl time.Duration) {
			if watcher != nil {
				// Matches cmd/dive-approval's fixed top-left security dialog geometry so deliberate
				// Approve/Reject clicks inside the dialog do not self-destruct the challenge.
				watcher.SetApprovalWindowRect(domain.Rect{X: 80, Y: 80, Width: 440, Height: 240})
				watcher.SetApprovalInProgress(ttl)
			}
		},
		OnApprovalEnd: func() {
			if watcher != nil {
				watcher.ClearApprovalInProgress()
			}
		},
		OnApprovalConnected: func(pid int) {
			// Codex P1-25: exclude isolated dive-approval from broker's own live verifier captures too!
			if pid > 0 {
				obs.SetExtraExcludePIDs([]int{pid})
			}
		},
		OnApprovalDisconnect: func(_ int) {
			obs.SetExtraExcludePIDs(nil)
		},
		OnShutdown: func() {
			stopSig()
		},
	})
	if err != nil {
		logger.Error("failed to start broker daemon", "err", err)
		return 1
	}
	defer func() { _ = daemon.Close() }()

	if stdinBootstrap {
		if err := daemon.RegisterLauncherBootstrap(boot, bootSecret); err != nil {
			logger.Error("fail-closed: register launcher bootstrap failed", "err", err)
			return 1
		}
		clear(bootSecret)
		logger.Info("registered sole verified RoleLauncher via inherited pipe", "launcher_pid", boot.LauncherPID)
		// Codex P1-16: Fail-closed initial connect watchdog so broker exits cleanly if launcher crashes before dialing.
		go func() {
			timer := time.NewTimer(30 * time.Second)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if !daemon.LauncherConnected() {
					logger.Error("fail-closed: RoleLauncher never authenticated within 30s; shutting down broker")
					stopSig()
				}
			}
		}()
	}

	// Fail-closed startup: Takeover monitor MUST start healthy before SafetyBroker unlocks writes.
	watcher = takeover.New(takeover.Options{
		ExpectedSourceTag: sourceTag,
		OnHealthChange: func(healthy bool) {
			daemon.Broker().SetTakeoverMonitorHealthy(healthy)
			if !healthy {
				logger.Warn("takeover monitor degraded; write execution locked fail-closed")
			}
		},
	})
	// Wire opt-in bounded mouse micro-jitter dead-zone from persisted user config (default 0 = disabled, Pi Shard 3 P2-3).
	if cfgStore, err := config.NewStore(""); err == nil {
		if loadRes, loadErr := cfgStore.Load(); loadErr == nil && loadRes.Config.UI.GentleMouseDeadZonePx > 0 {
			watcher.SetGentleMouseDeadZone(float64(loadRes.Config.UI.GentleMouseDeadZonePx), takeover.MaxGentleMouseDeadZoneDur)
		}
	}
	// Reset dead-zone baseline/window on EVERY monotonic epoch revocation (Pi Shard 1 P2-3).
	epochCh, unsubEpoch := epochs.Subscribe()
	defer unsubEpoch()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-epochCh:
				if !ok {
					return
				}
				watcher.ResetDeadZoneOnEpochChange()
			}
		}
	}()
	if err := watcher.Start(ctx, func(sig ports.TakeoverSignal) {
		timing := daemon.Broker().HandleTakeover(sig.Reason, sig.Detail)
		logger.Info("human takeover handled",
			"reason", sig.Reason,
			"old_epoch", timing.OldEpoch,
			"new_epoch", timing.NewEpoch,
			"t0_to_t3", timing.T0ToT3,
		)
	}); err != nil {
		logger.Error("takeover watcher failed to start (fail-closed, staying locked)", "err", err)
		return 1
	}
	defer func() {
		stopSig()
		watcher.Wait()
	}()

	logger.Info("dive-broker serving authenticated local IPC",
		"socket", daemon.Server().SocketPath(),
		"session_id", sessionID,
		"sqlite_version", taskStore.SQLiteVersion(),
		"pid", os.Getpid(),
	)

	<-ctx.Done()
	timing := daemon.Broker().BeginDrainAndShutdown(domain.RevokeAppShutdownUpdate, "broker shutdown")
	if timing.CleanupErr != nil {
		logger.Error("shutdown ledger cleanup failed", "err", timing.CleanupErr)
		return 1
	}
	logger.Info("dive-broker stopped cleanly", "final_epoch", timing.NewEpoch)
	return 0
}

func main() {
	smoke := flag.Bool("smoke", true, "Run M0 headless SafetyBroker smoke self-check")
	probe := flag.Bool("probe", false, "Run real-OS read-only observe & takeover probe (macOS/Windows)")
	serve := flag.Bool("serve", false, "Run M1.5 authenticated local IPC SafetyBroker daemon")
	socketPath := flag.String("socket", "", "Owner-only short AF_UNIX socket path (<=96 bytes) for -serve mode")
	dbPath := flag.String("db", "", "Owner-only SQLite WAL database path for -serve mode")
	sessionID := flag.String("session", "", "Explicit broker session ID for -serve mode")
	stdinBootstrap := flag.Bool("launcher-stdin-bootstrap", false, "Read sole RoleLauncher bootstrap secret once from inherited stdin pipe")
	excludePID := flag.Int("exclude-pid", 0, "Optional external GUI PID to exclude during -probe capture self-pollution verification")
	probeFrames := flag.Int("probe-frames", 1, "Number of captures (1..10) to run within one warm Observer during -probe")
	ledgerPath := flag.String("ledger-snapshot", "", "Optional path to persist InputLedger crash-recovery snapshot")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if *probe {
		os.Exit(runHardwareProbe(logger, *excludePID, *probeFrames))
	}
	if *serve {
		os.Exit(runServeDaemon(logger, *socketPath, *sessionID, *dbPath, *ledgerPath, *stdinBootstrap))
	}

	epochs := domain.NewEpochController()
	ledger := broker.NewInputLedger("m0-broker", epochs.Current(), *ledgerPath)
	auth := ipc.NewAuthenticator(30 * time.Second)
	rec := telemetry.NewRecorder(256)

	sb, err := broker.NewSafetyBroker(broker.Config{
		SessionID: "m0-broker",
		Epochs:    epochs,
		Ledger:    ledger,
		Executor:  smokeNoopExecutor{},
		Verifier:  smokeVerifier,
		Telemetry: rec,
	})
	if err != nil {
		logger.Error("failed to initialize safety broker", "err", err)
		os.Exit(1)
	}

	if *smoke {
		sb.SetTakeoverMonitorHealthy(true)
		exePath, err := os.Executable()
		if err != nil || exePath == "" {
			exePath = "dive-broker"
		}
		if _, err := auth.RegisterPrincipal("smoke-runtime", domain.RoleRuntime, ipc.PeerIdentity{
			BinaryPath: exePath,
			PID:        os.Getpid(),
		}); err != nil {
			logger.Error("register smoke principal failed", "err", err)
			os.Exit(1)
		}
		timing := sb.HandleTakeover(domain.RevokeEscPause, "m0 smoke check")
		if timing.CleanupErr != nil {
			logger.Error("takeover cleanup failed", "err", timing.CleanupErr)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "dive-broker ok: epoch=%d t0_to_t1=%v t0_to_t2=%v t0_to_t3=%v\n",
			timing.NewEpoch, timing.T0ToT1, timing.T0ToT2, timing.T0ToT3)
	}
}
