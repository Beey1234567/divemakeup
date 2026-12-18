package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/engine/tutor"
	"github.com/web-casa/divemakeup/internal/launcher"
)

// filterLaunchArgs strips legacy macOS LaunchServices process serial number flags (-psn_*)
// so standard flag parsing never aborts .app launches (Audit P2-5).
func filterLaunchArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if strings.HasPrefix(a, "-psn_") {
			continue
		}
		out = append(out, a)
	}
	return out
}

// dive-launcher is the single user-facing entry point for Dive Makeup (ADR-0004).
// It is zero-MyGo, zero-broker, and zero-sqlite:
//   - Default mode launches ONLY read-only cmd/dive (no Accessibility/Input Monitoring prompts).
//   - Controlled execution (dive-broker + persistent dive-approval + dive-supervisor) starts ONLY
//     after explicit in-UI double-confirmation consent (or explicit --accept-execution-consent).
func main() {
	os.Exit(run())
}

// run encapsulates the launcher lifecycle so all deferred cleanups ALWAYS execute before process exit (Codex P2-05).
func run() int {
	fs := flag.NewFlagSet("dive-launcher", flag.ContinueOnError)
	langFlag := fs.String("lang", "", "Optional UI language override: zh or en (empty follows saved config)")
	configFlag := fs.String("config", "", "Optional path to config.json")
	afterTCCFlag := fs.Bool("after-tcc-restart", false, "Resume macOS onboarding after Screen Recording TCC relaunch")
	providerFlag := fs.String("provider", "", "Optional provider override: mock, qwen, or gemini")
	sandboxFlag := fs.String("sandbox", "", "Optional startup offline sandbox: flyer_annotate, guide_finder, or mock_form")
	acceptExec := fs.Bool("accept-execution-consent", false, "Explicit CLI opt-in to enable controlled execution plane (required for --mcp-stdio)")
	mcpStdio := fs.Bool("mcp-stdio", false, "Provision a fresh RoleMCP session and serve official MCP over stdio (requires --accept-execution-consent)")
	printMCPConfig := fs.Bool("print-mcp-config", false, "Print ready-to-paste Claude Desktop / Cursor / Codex MCP config JSON and exit")
	doctorFlag := fs.Bool("doctor", false, "Run read-only offline diagnostics and exit")
	jsonFlag := fs.Bool("json", false, "Emit machine-readable JSON output for --doctor, --bench, or --check-update")
	benchFlag := fs.Bool("bench", false, "Run deterministic local latency and precision benchmark and exit")
	checkUpdateFlag := fs.Bool("check-update", false, "Opt-in read-only GitHub Release check (<=3s, zero telemetry, no auto-download)")
	evalFlag := fs.Bool("eval", false, "Run deterministic offline evaluation suite via sibling dive binary and exit")
	replayTurnsFlag := fs.String("replay-turns", "", "Run offline zero-network turn-decision replay against a JSONL log/fixture file and exit")
	replayStyleFlag := fs.String("replay-style", "", "Optional turn_style override for --replay-turns (tutor_patient or concise_fast)")
	versionFlag := fs.Bool("version", false, "Print Dive Makeup version and exit")
	reapPGIDFlag := fs.Int("internal-reap-pgid", 0, "Internal parent-death guardian for managed local inference child")
	if err := fs.Parse(filterLaunchArgs(os.Args[1:])); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if *reapPGIDFlag > 0 {
		return launcher.RunChildPGIDReaper(*reapPGIDFlag)
	}

	if *versionFlag {
		fmt.Printf("Dive Makeup %s\n", launcher.Version)
		return 0
	}

	if *benchFlag {
		rep := launcher.RunDeterministicBench()
		if *jsonFlag {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
		} else {
			fmt.Printf("Dive Makeup %s bench: samples=%d dsl_p50=%.3fms dsl_p95=%.3fms canvas_err=%.3fpx stall=%.2f%%\n",
				rep.Version, rep.SampleCount, rep.DSLParseP50Ms, rep.DSLParseP95Ms, rep.CanvasZeroDOMClickErrorPx, rep.SpeechDrawStallRatePct)
		}
		return 0
	}

	if path := strings.TrimSpace(*replayTurnsFlag); path != "" {
		style := config.TurnStyle(strings.TrimSpace(*replayStyleFlag))
		if style != "" && style != config.TurnStyleTutorPatient && style != config.TurnStyleConciseFast {
			fmt.Fprintf(os.Stderr, "dive-launcher: invalid --replay-style %q (want tutor_patient or concise_fast)\n", style)
			return 2
		}
		rep, err := tutor.ReplayDecisionsFile(path, style)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dive-launcher: replay failed: %v\n", err)
			return 1
		}
		if *jsonFlag {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
		} else {
			fmt.Printf("Dive Makeup %s replay (%s): cases=%d matched=%d flipped=%d accuracy=%.2f%% flip_rate=%.2f%%\n",
				launcher.Version, rep.ReplayLayer, rep.TotalCases, rep.MatchedCases, rep.FlippedCases, rep.Accuracy*100, rep.FlipRate*100)
		}
		return 0
	}

	if *checkUpdateFlag {
		res := launcher.CheckLatestReleaseOptIn(context.Background(), launcher.Version, true, "")
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return 0
	}

	if *doctorFlag && *jsonFlag {
		rep := launcher.RunDoctorReport()
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		if !rep.AllOK {
			return 1
		}
		return 0
	}

	if *printMCPConfig {
		exe, _ := os.Executable()
		snippet, err := launcher.MCPConfigJSON(exe)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dive-launcher: format mcp config failed: %v\n", err)
			return 1
		}
		fmt.Print(snippet)
		return 0
	}

	if *mcpStdio && !*acceptExec {
		fmt.Fprintln(os.Stderr, "dive-launcher: fail-closed: --mcp-stdio requires explicit --accept-execution-consent")
		return 1
	}

	bins, err := launcher.DiscoverSiblingBinaries("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "dive-launcher: sibling binary verification failed: %v\n", err)
		return 1
	}

	// Delegate --doctor and --eval straight to verified read-only sibling `dive` without touching IPC/broker.
	if *doctorFlag || *evalFlag {
		var args []string
		if *doctorFlag {
			args = append(args, "-doctor")
			if *configFlag != "" {
				args = append(args, "-config", *configFlag)
			}
		} else {
			args = append(args, "-eval")
		}
		cmd := exec.Command(bins.Dive, args...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				return ee.ExitCode()
			}
			fmt.Fprintf(os.Stderr, "dive-launcher: delegate failed: %v\n", err)
			return 1
		}
		return 0
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	orch, err := launcher.New(launcher.Config{
		RequireHealthyTakeover: true,
		Logger:                 logger,
	})
	if err != nil {
		logger.Error("failed to initialize dive-launcher orchestrator", "err", err)
		return 1
	}
	defer func() { _ = orch.Close(context.Background()) }()

	if *mcpStdio {
		if err := orch.RunMCPStdio(ctx, *acceptExec); err != nil {
			logger.Error("mcp stdio session exited with error", "err", err)
			return 1
		}
		return 0
	}

	var uiArgs []string
	if *langFlag != "" {
		uiArgs = append(uiArgs, "-lang", *langFlag)
	}
	if *configFlag != "" {
		uiArgs = append(uiArgs, "-config", *configFlag)
	}
	if *afterTCCFlag {
		uiArgs = append(uiArgs, "-after-tcc-restart")
	}
	if *providerFlag != "" {
		uiArgs = append(uiArgs, "-provider", *providerFlag)
	}
	if *sandboxFlag != "" {
		uiArgs = append(uiArgs, "-sandbox", *sandboxFlag)
	}

	if err := orch.RunUI(ctx, uiArgs, *acceptExec); err != nil {
		logger.Error("dive-launcher exited with error", "err", err)
		return 1
	}
	return 0
}
