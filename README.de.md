<div align="center">

<p>
  <a href="./README.md">English</a> · <a href="./README.zh-CN.md">简体中文</a> · <a href="./README.zh-TW.md">繁體中文</a> · <a href="./README.ja.md">日本語</a> · <a href="./README.ko.md">한국어</a> · <strong>Deutsch</strong> · <a href="./README.es.md">Español</a> · <a href="./README.fr.md">Français</a>
</p>

<p>
  <img src="./docs/assets/readme/en/hero.svg" width="100%" alt="Dive Makeup — Open-Source-Plattformübergreifende Skydive-Alternative, Echtzeit-Desktop-Tutor & kontrollierbarer AI-Computer-Use-Begleiter in 100 % Go + MyGo Native GPU" />
</p>

<p>
  <strong>Open-Source- &amp; plattformübergreifende Skydive-Alternative</strong> — ein 100 % reiner Go + MyGo Native GPU Echtzeit-Desktop-Tutor und sicher kontrollierbarer AI-Computer-Use-Begleiter für macOS 14+, Windows 10/11 und Linux (Wayland &amp; X11).
</p>

<p>
  <a href="https://dive.makeup"><img src="https://img.shields.io/badge/Website-dive.makeup-2563EB?style=flat&labelColor=E8F3FF" alt="Website dive.makeup" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat&label=Release&labelColor=E8F3FF&color=2563EB" alt="Aktuelle Version" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat&label=CI&labelColor=E8F3FF&color=059669" alt="CI-Status" /></a>
  <a href="./go.mod"><img src="https://img.shields.io/badge/Go-1.27.5%20%C2%B7%20CGO%3D0-0284C7?style=flat&labelColor=E8F3FF" alt="Go 1.27.5 CGO=0" /></a>
  <a href="./docs/adr/0002-m1-readonly-boundaries.md"><img src="https://img.shields.io/badge/Standardmodus-M1%20Read--Only-059669?style=flat&labelColor=ECFDF5" alt="M1 Read-Only Standard" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/License-Apache--2.0-4F46E5?style=flat&labelColor=EEF2FF" alt="Apache-2.0-Lizenz" /></a>
</p>

<p>
  <a href="#auf-der-suche-nach-einer-open-source-skydive-alternative">Skydive-Vergleich</a> ·
  <a href="#produkt-screenshots">Screenshots</a> ·
  <a href="#neu-in-v051">Neu in v0.5.1</a> ·
  <a href="#downloads--plattformunterstützung">Downloads</a> ·
  <a href="#schnellstart">Schnellstart</a> ·
  <a href="#architektur--mehrprozess-isolation">Architektur</a> ·
  <a href="#qa-fuzzing--echte-os-e2e-tests">QA &amp; Verifikation</a> ·
  <a href="#architekturentscheidungen--compliance">Compliance</a>
</p>

</div>

---

## Auf der Suche nach einer Open-Source-Skydive-Alternative?

Wenn Sie den Live-Bildschirm-Annotations- und Sprach-Workflow von **OpenAI Skydive** schätzen, aber **Windows 10/11- &amp; Linux-Unterstützung**, **macOS 14+-Kompatibilität**, **vollständige Open-Source-Prüfbarkeit** oder **BYOK (eigene API-Keys) &amp; lokale 0-€-Modelle** benötigen, wurde **Dive Makeup** sauber von Grund auf genau dafür entwickelt:

| Kriterium | OpenAI Skydive (Proprietär) | Dive Makeup v0.5.1 (Open-Source-Alternative) |
| :--- | :--- | :--- |
| **Betriebssysteme** | Zum Start nur macOS 26+ | **macOS 14+ (`arm64`/`amd64`)**, **Windows 10/11 (`amd64`/`arm64`)**, **Linux Wayland &amp; X11 (`amd64`/`arm64`)** |
| **Lizenz &amp; Laufzeit** | Geschlossener Client in ChatGPT | **100 % Clean-Room Apache-2.0**, reines Go + MyGo `v1.0.0-beta.14` Native GPU (~30 MB RAM, kein Electron/WebView) |
| **Modelle &amp; Kosten** | Gebunden an ChatGPT Pro / Business Premium | **Master-Detail-Modellstudio + integrierte lokale LLM-Engine** — Echtzeit (Qwen Omni, Gemini Live, OpenAI `gpt-realtime-2.1`, Custom), L1-Entscheidung, L2-Grounding (AX/UIA + SoM + VLM), L3-Planer, integrierter `llama-server` &amp; Gratis-Kontingent-Guide |
| **Standardrechte** | Hochprivilegierte Desktop-Steuerung | **Standardmäßig M1 Read-Only** (keine OS-Schreibpakete gelinkt; M1.5-Schreibaktionen nur per expliziter Zustimmung; **S01–S32** Sicherheitsmatrix) |
| **Agenten-Ökosystem** | Geschlossene Laufzeit | **MCP 2.0 (`stdio` + Loopback HTTP/SSE)** mit Observe-First-Schutz, `<15ms` Sofort-Stopp, LIFO `ActionJournal`-Undo &amp; SQLite WAL VFS |

---

## Produkt-Screenshots

Alle folgenden Screenshots stammen direkt von Dive Makeup nativ auf macOS 14 Sonoma (2× Retina CoreText) und Windows 11 24H2 (Direct3D 11).

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/macos-real-desktop.png" width="100%" alt="Dive Makeup LiveBar auf echtem macOS 14 Sonoma Desktop" />
      <br /><sub><strong>Echtes macOS 14 Sonoma (2× Retina)</strong> — Native Menüleiste + klicksichere LiveBar</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/windows-real-desktop.png" width="100%" alt="Dive Makeup LiveBar und Onboarding auf echtem Windows 11 24H2 Desktop" />
      <br /><sub><strong>Echtes Windows 11 24H2 (D3D11)</strong> — Schwebende LiveBar + Minimal-Berechtigungs-Onboarding</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/control-center-models.png" width="100%" alt="Dive Makeup Kontrollzentrum Hauptmodell und Profile" />
      <br /><sub><strong>Master-Detail-Modellstudio (Pflicht-Hauptmodell)</strong> — Qwen3.8 Omni, Gemini 4 Live, OpenAI Realtime, Doubao-Seed-Realtime-1.0 &amp; Responses API</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/control-center-decision.png" width="100%" alt="Rollen-Routing für L1, L2 und L3" />
      <br /><sub><strong>Rollen-Routing (L1 / L2 / L3)</strong> — Unabhängige Zuordnung für Entscheidung, visuelles Grounding, Planer &amp; Sprache</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/control-center-local-engine.png" width="100%" alt="Dive Makeup Integrierte lokale LLM-Engine (llama-server + Qwen3-VL / Ollama)" />
      <br /><sub><strong>Integrierte lokale LLM-Engine</strong> — Verwalteter <code>llama-server</code> (Thin &amp; Bundled) + Ollama / LM Studio Auto-Erkennung</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/onboarding-practice.png" width="100%" alt="Dive Makeup Offline-Sandboxes" />
      <br /><sub><strong>3 integrierte Offline-Sandboxes</strong> — Sofort ohne API-Schlüssel live üben und verifizieren</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/control-center-grounding.png" width="100%" alt="API-Schlüsseltresor im OS-Schlüsselbund" />
      <br /><sub><strong>API-Schlüsseltresor</strong> — Einheitliche OS-Keychain-Speicherung mit Verbindungstests pro Anbieter</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/control-center-permissions.png" width="100%" alt="Bildschirm- und Berechtigungskarten" />
      <br /><sub><strong>Bildschirm &amp; Berechtigungen</strong> — Explizite Freigabe pro Display über visuelle Karten</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/isolated-approval.png" width="100%" alt="M1.5 Isoliertes Freigabefenster" />
      <br /><sub><strong>M1.5 Isoliertes Freigabefenster</strong> — Separater OS-Prozess, Lesen bis zum Ende + 350ms scharfgeschalteter Mausklick</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/replay-timeline.png" width="100%" alt="Native GPU Replay-Zeitleiste" />
      <br /><sub><strong>Native GPU Replay-Zeitleiste</strong> — Bereinigte Schritt-für-Schritt-Wiedergabe mit Overlay-Projektion</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>Weitere 2× Retina-Ansichten (Onboarding &amp; Datenschutz-Leitplanken)</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/onboarding-welcome.png" width="100%" alt="Dive Makeup Onboarding-Assistent" />
      <br /><sub><strong>Reibungsloses Onboarding</strong> — M1 Read-Only-Einführung &amp; sofortiger Offline-Übungssandbox-Start</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/de/control-center-privacy.png" width="100%" alt="Datenschutz- und Budget-Leitplanken" />
      <br /><sub><strong>Datenschutz &amp; Budget</strong> — Auto-Pause bei Passwort-Managern, Private Mode &amp; Tageslimits</sub>
    </td>
  </tr>
</table>

</details>

---

## Neu in v0.5.1

`v0.5.1` erweitert das `v0.5.0` **Zweispalten-Master-Detail-Modellstudio** und die **integrierte lokale LLM-Engine** (Thin & Bundled) um natives **Doubao-Seed-Realtime-1.0**, **OpenAI `/v1/responses` (`store: false`)**, gehärtete OS-Fokus-/WASAPI-Wiederherstellung sowie eine 5-teilige Pure-Go **Voice-UX-Vollduplex-Engine**:

| Säule | Funktionen in v0.5.0 – v0.5.1 |
| :--- | :--- |
| **Doubao Realtime & Responses API** | Natives **`Doubao-Seed-Realtime-1.0`** JSON-V3-WebSocket-Backend (strikt von Volcengine Ark isolierte Keys + Mute-Hints) und durchgängiges **OpenAI `/v1/responses`** (`store: false`). |
| **Pure-Go Voice-UX-Engine** | Einheitlicher `MicArbiter` + Hands-Free-Streaming, zweistufiger Idle-Schutz (60s Soft-Sleep + 400ms Pre-Roll / 10m Hard-Disconnect), experimenteller `CorrelatedEchoFilter`, 4-Zustands-`TurnJudge`, freitextfreies `SessionLedger` + `PoliteScheduler` und Offline-`--replay-turns`. |
| **Master-Detail-Modellstudio** | Klare Kennzeichnung von Pflicht-Hauptmodell und optionalen Rollen (L1 / L2 / L3 / Sprache / Lokal / Schlüsseltresor), eigene Modellnamen in allen Rollen und direkter Einstieg zum Gratis-Modell-Guide. |
| **Integrierte lokale LLM-Engine** | Verwalteter lokaler `llama-server` mit `0600` Port-Token und macOS Pipe-EOF Parent-Death-Reaper; erhältlich als **Thin**-Paket oder **Bundled**-Paket mit vorkonfiguriertem lokalem Modell. |
| **Zuverlässige Schlüssel &amp; OS-Feinschliff** | Dauerhafte API-Key-Persistenz über Neustarts, OpenAI-kompatibler L2-VLM-Grounder, standardmäßig screenshotfähige macOS-Fenster (optionaler Stealth-Schutz) und native Multi-Size-Icons in allen Windows-GUI-Binaries. |
| **Defense-in-Depth (S01–S32)** | Nicht umgehbare **`window_close`-Schutzgrenze**, vertrauenswürdige Hotkey-Kanonisierung, `<=150ms` Stabilitätsprüfung `VerifyTargetPatchStable` und optionale `<=24px` Maus-Mikrozitter-Totzone. |
| **8 Sprachen nativ** | Volle Lokalisierung in 8 Sprachen inkl. Deutsch mit automatischer Systemsprachenerkennung sowie nativem `ui.ShortcutRecorder`. |
| **Open-Source-Signaturpolitik** | Formale **[Code-Signing-Richtlinie](docs/CODE_SIGNING_POLICY.md)**; macOS-Releases sind mit Apple Developer ID signiert und beglaubigt. |

---

## Funktionsweise

<p align="center">
  <img src="./docs/assets/readme/en/workflow.svg" width="100%" alt="Vierstufiger sicherer Workflow: Privat beobachten, Visuell anleiten, Schreibvorgänge freigeben, Jederzeit übernehmen" />
</p>

- **Keine Selbstverschmutzung**: Schließt LiveBar und Overlay-Fenster nativ per `SCContentFilter` (macOS), `WDA_EXCLUDEFROMCAPTURE` (Windows) bzw. Portal/X11 (Linux) aus, ergänzt durch automatische Selbstverschmutzungserkennung.
- **Harte Datenschutzgrenzen**: Pausiert oder maskiert automatisch bei Passwort-Managern, System-Passwortabfragen, SecureInput, Sperrbildschirm oder geschützten Terminals; **Private Mode** begrenzt die Erfassung auf genau eine freigegebene App-PID.
- **Offline-Sandboxes &amp; GPU-Replay**: 3 integrierte Übungsumgebungen ganz ohne API-Key sowie native GPU-Zeitleisten-Wiedergabe.

---

## Downloads &amp; Plattformunterstützung

Fertige Pakete (Thin &amp; Bundled) gibt es unter **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)**:

| Plattform | Architekturen | Pakete | Status |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`, `.app.tar.gz` | **Voll nativ** — ScreenCaptureKit, CoreGraphics, AudioCapture, CGEventTap, optionales AX-Grounding; Apple Developer ID signiert &amp; notariell beglaubigt |
| **Windows 10/11** | `amd64`, `arm64` | `.msix`, `-portable.zip` | **Voll nativ** — DXGI Desktop Duplication, HDR-LUT-Tonemapping, `WDA`-Ausschluss, `SendInput`, Win32 UIA &amp; Low-Level-Hooks |
| **Linux (Wayland &amp; X11)** | `amd64`, `arm64` | `.deb`, `.rpm`, `.tar.gz` | **Offizieller M4-Support** — MyGo GTK4/Vulkan UI, XDG Desktop Portal / PipeWire &amp; X11, wlroots 8-Transform-Geometrie, `SO_PEERCRED` IPC, MCP 2.0 |

---

## Schnellstart

### 1. Lokal bauen &amp; starten

Erfordert **Go 1.27.5** (`GOTOOLCHAIN=local`). Starten Sie stets über `dive-launcher` (standardmäßig M1 Read-Only):

```bash
go build -o bin/ ./cmd/...
./bin/dive-launcher --lang de
```

### 2. Diagnose, Benchmarks, Offline-Eval &amp; MCP

```bash
./bin/dive-launcher --doctor --json
./bin/dive-launcher --bench --json
./bin/dive-launcher --eval
./bin/dive-launcher --print-mcp-config
```

<details>
<summary><strong>Entwickler-Gates, Lizenzprüfung &amp; lokales Packaging</strong></summary>

```bash
./scripts/check_gates.sh
./scripts/check_third_party_licenses.sh
VERSION=0.5.1 ARCH=arm64 ./scripts/package_macos.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_windows.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_linux.sh
```

</details>

---

## Architektur &amp; Mehrprozess-Isolation

Dive Makeup trennt die MyGo-GPU-Oberfläche strikt vom **Zero-MyGo Pure-Go-Kern** (`CGO_ENABLED=0` für alle 6 Ziele: `darwin/windows/linux` × `amd64/arm64`).

<p align="center">
  <img src="./docs/assets/readme/en/architecture.svg" width="100%" alt="Dive Makeup Mehrprozess-Sicherheitsarchitektur" />
</p>

| Binary | Aufgabe | Harte Isolations-Gates |
| :--- | :--- | :--- |
| `cmd/dive-launcher` | Einheitlicher Einstiegspunkt, Modus-Orchestrator, lokale LLM-Verwaltung, Diagnose-CLI | Zero-MyGo (Gate 1), kein Broker/Executor/Store/SQLite (Gate 2e) |
| `cmd/dive` | Native GPU Read-Only Tutor-UI, Onboarding, Modellstudio, LiveBar, Whiteboard, Replay | ADR-0002/0004 Allowlist, AST Gates 2b–2d, keine Schreib-/Direkt-IPC-Pfade |
| `cmd/dive-broker` | Einziger `SafetyBroker`, OS-Peer + HMAC-SHA256 IPC, OS-Executor, `ActionJournal`, SQLite WAL | Zero-MyGo (Gate 1), Fail-Closed Takeover-Monitor &amp; Zielprüfung |
| `cmd/dive-approval` | Minimaler isolierter Freigabeprozess (Bis-unten-Lesen + 350ms scharfgeschalteter Mausklick) | Kein DSL/UI/`uiclient`/Broker/Executor/Store (Gate 3) |
| `cmd/dive-supervisor` | Broker-Watchdog &amp; Crash-Recovery `InputLedger`-Tastenfreigabe | Zero-MyGo (Gate 1) |
| `cmd/dive-runtime` | Dual-Engine-Proposer (Realtime + Classic-Planer, L0–L3 Entscheidung, AX/SoM/VLM) | Zero-MyGo (Gate 1), kein Broker/Executor/Store (Gate 2e) |
| `cmd/dive-mcp` | Offizieller Go MCP SDK (`stdio` + Loopback HTTP/SSE) Server mit Observe-First &amp; `<15ms` Stopp | Zero-MyGo (Gate 1), reines JSON-RPC auf stdout |

---

## QA, Fuzzing &amp; Echte OS-E2E-Tests

```bash
make fuzz FUZZ_TIME=10s
make bench
make visual-offline
```

Details zur echten Desktop-Verifikation finden Sie in **[`qa/README.md`](qa/README.md)**.

---

## Architekturentscheidungen &amp; Compliance

Dive Makeup ist eine **100 % Clean-Room**-Implementierung unter **Apache-2.0** ohne AGPL-, GPL-, unlizenzierte oder proprietäre Inhalte.

- [Glacier Ceramic &amp; Liquid Glass Design-Spezifikation](docs/DESIGN.md)
- [Produkt-Roadmap](docs/ROADMAP.md)
- [ADR-0001: Architektur-Baseline](docs/adr/0001-architecture-baseline.md)
- [ADR-0002: M1 Read-Only-Grenzen](docs/adr/0002-m1-readonly-boundaries.md)
- [ADR-0003: M1.5 Kontrollierte Ausführung &amp; SafetyBroker](docs/adr/0003-m15-controlled-execution.md)
- [ADR-0004: Einheitlicher Launcher &amp; RoleUI IPC](docs/adr/0004-unified-launcher-roleui-ipc.md)
- [ADR-0005: M1.5 Optionale Accessibility-Grenzen](docs/adr/0005-m15-optional-accessibility-boundaries.md)
- [ADR-0006: Opt-In CLI Subscription Bridge Vertrauensgrenze](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- [Clean-Room-Herkunft &amp; Compliance](docs/CLEANROOM.md)
- [Code-Signing-Richtlinie](docs/CODE_SIGNING_POLICY.md)
- [Microsoft Store 7.20 Offenlegungsentwurf](docs/compliance/ms-store-7.20-draft.md)
- [Apache-2.0-Lizenz](LICENSE)

> **Marken- &amp; Unabhängigkeitshinweis**: *Skydive* und *ChatGPT* sind Produkte/Marken von OpenAI. **Dive Makeup** ist eine unabhängige Clean-Room Apache-2.0 Open-Source-Alternative zu Skydive und steht in keiner Verbindung zu OpenAI.
