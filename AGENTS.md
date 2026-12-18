# AGENTS.md — Dive Makeup Engineering Rules

## 1. Toolchain & Build Policy
- Go version: **Go 1.27.5** with `GOTOOLCHAIN=local`.
- Release & cross-compile target: **`CGO_ENABLED=0`** across `darwin/arm64`, `darwin/amd64`, `windows/amd64`, `windows/arm64`, `linux/amd64`, `linux/arm64`.
- Concurrency verification: **`CGO_ENABLED=1 go test -race ./...`** must pass in CI.

## 2. Hard Dependency & Security Isolation Gates
1. **Zero-MyGo Core**: None of the following packages or binaries may transitively import `github.com/egoist/mygo`:
   - `./internal/domain/...`
   - `./internal/dsl/...`
   - `./internal/ports/...`
   - `./internal/decision/...`
   - `./internal/control/...`
   - `./internal/config/...`
   - `./internal/media/...`
   - `./internal/engine/...`
   - `./internal/adapters/realtime/...`
   - `./internal/ipc/...`
   - `./internal/uiclient/...`
   - `./internal/launcher/...`
   - `./internal/store/...`
   - `./internal/mcpserver/...`
   - `./internal/broker/...`
   - `./internal/executor/...`
   - `./internal/telemetry/...`
   - `./internal/privacy/...`
   - `./internal/platform/...`
   - `./cmd/dive-launcher`, `./cmd/dive-broker`, `./cmd/dive-supervisor`, `./cmd/dive-runtime`, `./cmd/dive-mcp`
2. **M1 Read-Only Isolation Guarantee (per `docs/adr/0002-m1-readonly-boundaries.md` & `docs/adr/0004-unified-launcher-roleui-ipc.md`)**:
   - Default builds of `./cmd/dive` must NOT link `./internal/broker`, `./internal/platform/takeover`, `./internal/input`, `./internal/executor`, `./internal/store`, `./internal/mcpserver`, `./internal/launcher`, or `modernc.org/sqlite`, and must NOT directly import `./internal/ipc` (all `RoleUI` read-only, emergency-stop, and user-confirmed scoped privacy-cleanup `MsgDataClear` communication routes exclusively through the AST-verified narrow package `./internal/uiclient` per `ADR-0004`). Allowed internal packages: `domain`, `dsl`, `control`, `decision`, `config`, `media`, `ui`, `uiclient`, `telemetry`, `ports`, `privacy`, `platform/observe`, `engine/tutor`, `engine/realtime`, `adapters/realtime/qwen`, `adapters/realtime/gemini`, `adapters/realtime/openai`, `adapters/realtime/doubao`, `adapters/realtime/custom`, `adapters/realtime/mock`, `adapters/mygo`.
   - `internal/platform/observe` and `internal/privacy` MUST contain zero OS write/focus injection symbols (AST Gate 2b).
   - Pure-Go M1 core packages (`config`, `media`, `decision`, `dsl`, `control`, `engine/...`, `adapters/realtime/...`) MUST NOT import `os/exec`, `unsafe`, `syscall`, `purego`, or `golang.org/x/sys` (AST Gate 2c).
   - M1 requests ONLY Screen Recording + optional Microphone; Accessibility / Input Monitoring / Apple Events are forbidden until M1.5.
3. **Approval Separation**: `cmd/dive-approval` is a minimal independent approval UI; it must never import model DSL parsers, Overlay renderers, or `ActionProposer` paths.
4. **MyGo 1.0 Signals API Only**:
   - Pinned strictly to `github.com/egoist/mygo v1.0.0-beta.14` with no unapproved `replace` directives.
   - `ui.View` runs once per window; bind all dynamic labels, colors, and subtrees via `ui.Signal`, `func() T` closures, `ui.Dynamic`, `ui.Show`, or `ui.For`.
   - Use upstream `WindowOptions.DisableFocus` + `Panel` (do NOT reference non-existent fork fields like `PanelKeyboardNever`).
   - NEVER use `Window.SetInputRegion` for security approvals.
   - NEVER assume `Window.SetContentProtection(true)` prevents capture on macOS (`NSWindowSharingNone` is deprecated); always combine explicit capture-side exclusion with automated self-pollution detection.

## 3. Mandatory Runtime, Concurrency & Safety Invariants
1. **Authoritative IPC Identity**: All `SafetyBroker` authorization identities MUST originate from OS/HMAC-verified IPC peer records (`ipc.VerifiedPrincipal`), never from client-declared fields.
2. **Fail-Closed Startup**: Real write execution is forbidden until both a live takeover monitor (`SetTakeoverMonitorHealthy(true)`) and a non-nil `TargetVerifier` are active.
3. **Broker-Exclusive Challenges**: All `ApprovalChallenge` objects and `ChallengeNonce` values remain exclusive to `SafetyBroker` and the isolated `cmd/dive-approval` channel; never expose secret fields or mutable pointers to proposers.
4. **UI Main-Thread Signal Writes**: All `ui.Signal` mutations MUST run on the owning window's UI thread via `ui.Context.Post(...)`; background stores remain pure lock-protected Go types.
5. **Fresh Armed Approval Gestures**: `cmd/dive-approval` MUST block focused `Enter`/`Space` activation, start the arming timer only when the window is actually shown (`MarkShown`), and require a fresh armed primary-pointer press-and-release gesture.
6. **Fail-Closed Input Ownership**: Every `InputLedger` ownership transition MUST handle persistence errors and partial release failures without deleting unconfirmed/unreleased entries.
7. **Per-Target Cross-Platform Gates**: All dependency isolation checks MUST run against every release `GOOS/GOARCH` target, never host-only.
8. **Fail-Fast Dependency Analysis**: Any `go list` error or empty dependency graph MUST fail the gate script immediately.
9. **Explicit Geometry Conventions**: Maintain explicit separation of unrotated panel coordinates, rotated display coordinates, half-open `Rect.Contains` bounds, and finite-value validation across 0°/90°/180°/270° rotations.
10. **Zero Secret Leakage**: Neither audit logs nor test failure diagnostics may ever print session secrets, API keys, passwords, raw screenshots/audio, or approval nonces.

## 4. Clean-Room & License Hygiene
- Project license: **Apache-2.0**.
- Never copy code or assets from AGPL-3.0, GPL-3.0, unlicensed, or proprietary software.
- Use monotonic `time.Now()` for in-process durations/cooldowns; convert to `.UTC()` only at serialization/logging boundaries.

## 5. Verification Command
Run `./scripts/check_gates.sh` before finishing any milestone step.
