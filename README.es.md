<div align="center">

<p>
  <a href="./README.md">English</a> · <a href="./README.zh-CN.md">简体中文</a> · <a href="./README.zh-TW.md">繁體中文</a> · <a href="./README.ja.md">日本語</a> · <a href="./README.ko.md">한국어</a> · <a href="./README.de.md">Deutsch</a> · <strong>Español</strong> · <a href="./README.fr.md">Français</a>
</p>

<p>
  <img src="./docs/assets/readme/en/hero.svg" width="100%" alt="Dive Makeup — Alternativa open-source y multiplataforma a Skydive, tutor visual de escritorio en tiempo real y compañero controlable de AI Computer Use en 100% Go y MyGo Native GPU" />
</p>

<p>
  <strong>Alternativa open-source y multiplataforma a Skydive</strong> — un tutor visual de escritorio en tiempo real y compañero controlable de AI Computer Use construido 100 % en Go puro + MyGo Native GPU para macOS 14+, Windows 10/11 y Linux (Wayland &amp; X11).
</p>

<p>
  <a href="https://dive.makeup"><img src="https://img.shields.io/badge/Website-dive.makeup-2563EB?style=flat&labelColor=E8F3FF" alt="Sitio web dive.makeup" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat&label=Release&labelColor=E8F3FF&color=2563EB" alt="Última versión" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat&label=CI&labelColor=E8F3FF&color=059669" alt="Estado de CI" /></a>
  <a href="./go.mod"><img src="https://img.shields.io/badge/Go-1.27.5%20%C2%B7%20CGO%3D0-0284C7?style=flat&labelColor=E8F3FF" alt="Go 1.27.5 CGO=0" /></a>
  <a href="./docs/adr/0002-m1-readonly-boundaries.md"><img src="https://img.shields.io/badge/Modo%20predeterminado-M1%20Solo%20lectura-059669?style=flat&labelColor=ECFDF5" alt="M1 Solo lectura" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/License-Apache--2.0-4F46E5?style=flat&labelColor=EEF2FF" alt="Licencia Apache-2.0" /></a>
</p>

<p>
  <a href="#buscas-una-alternativa-open-source-a-skydive">Alternativa a Skydive</a> ·
  <a href="#capturas-del-producto">Capturas</a> ·
  <a href="#novedades-en-v051">Novedades v0.5.1</a> ·
  <a href="#descargas-y-plataformas-compatibles">Descargas</a> ·
  <a href="#inicio-rápido">Inicio rápido</a> ·
  <a href="#arquitectura-y-aislamiento">Arquitectura</a> ·
  <a href="#qa-fuzzing-y-e2e-en-so-real">QA y Verificación</a> ·
  <a href="#registros-de-diseño-y-cumplimiento">Cumplimiento</a>
</p>

</div>

---

## ¿Buscas una alternativa open-source a Skydive?

Si te gusta el flujo de anotación de pantalla en vivo y guía por voz impulsado por **OpenAI Skydive**, pero necesitas **soporte para Windows 10/11 y Linux**, **compatibilidad con macOS 14+**, **auditabilidad open-source total** o **traer tus propios modelos (BYOK) y tutoría local de $0**, **Dive Makeup** está construido desde cero exactamente para ese propósito:

| Dimensión | OpenAI Skydive (Propietario) | Dive Makeup v0.5.1 (Alternativa Open-Source) |
| :--- | :--- | :--- |
| **Sistemas soportados** | Solo macOS 26+ en el lanzamiento | **macOS 14+ (`arm64`/`amd64`)**, **Windows 10/11 (`amd64`/`arm64`)**, **Linux Wayland &amp; X11 (`amd64`/`arm64`)** |
| **Licencia y runtime** | Cliente cerrado dentro de ChatGPT | **100 % Clean-Room Apache-2.0** Go puro + MyGo `v1.0.0-beta.14` Native GPU (~30 MB RSS, sin Electron/WebView) |
| **Modelos y coste** | Ligado a ChatGPT Pro / Business Premium | **Estudio de modelos Master-Detail + motor LLM local integrado** — Tiempo real (Qwen Omni, Gemini Live, OpenAI `gpt-realtime-2.1`, Custom), Decisión L1, Grounding L2 (AX/UIA + SoM + VLM), Planificador L3, `llama-server` integrado y guía de planes gratuitos |
| **Permisos por defecto** | Automatización de altos privilegios | **M1 Solo lectura por defecto** (sin paquetes de escritura OS enlazados; escritura M1.5 opt-in explícito; matriz de seguridad **S01–S32**) |
| **Ecosistema de agentes** | Runtime cerrado | **MCP 2.0 (`stdio` + HTTP/SSE local)** con guardia Observe-First, parada preventiva `<15ms`, deshacer LIFO `ActionJournal` y SQLite WAL VFS |

---

## Capturas del producto

Todas las capturas siguientes fueron tomadas directamente de Dive Makeup ejecutándose de forma nativa en macOS 14 Sonoma (2× Retina CoreText) y Windows 11 24H2 (Direct3D 11).

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/es/macos-real-desktop.png" width="100%" alt="LiveBar flotante de Dive Makeup en escritorio real de macOS 14 Sonoma" />
      <br /><sub><strong>macOS 14 Sonoma real (2× Retina)</strong> — Barra de menús nativa + LiveBar flotante segura al clic</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/windows-real-desktop.png" width="100%" alt="Dive Makeup LiveBar y Onboarding en escritorio real de Windows 11 24H2" />
      <br /><sub><strong>Windows 11 24H2 real (D3D11)</strong> — LiveBar flotante + Onboarding de permisos mínimos</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/es/control-center-models.png" width="100%" alt="Centro de control de modelos y perfiles" />
      <br /><sub><strong>Estudio de Modelos Master-Detail (Modelo principal)</strong> — Qwen3.8 Omni, Gemini 4 Live, OpenAI Realtime, Doubao-Seed-Realtime-1.0 y Responses API</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/es/control-center-decision.png" width="100%" alt="Enrutamiento de roles L1, L2 y L3" />
      <br /><sub><strong>Enrutamiento por roles (L1 / L2 / L3)</strong> — Configuración independiente para Decisión, Grounding visual, Planificador y Voz</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/es/control-center-local-engine.png" width="100%" alt="Motor LLM local integrado en Dive Makeup (llama-server + Qwen3-VL / Ollama)" />
      <br /><sub><strong>Motor LLM local integrado</strong> — <code>llama-server</code> gestionado (Thin y Bundled) + detección automática de Ollama / LM Studio</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/es/onboarding-practice.png" width="100%" alt="Sandboxes offline integrados en Dive Makeup" />
      <br /><sub><strong>3 sandboxes offline integrados</strong> — Prueba las anotaciones en pantalla al instante sin clave API</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/es/control-center-grounding.png" width="100%" alt="Bóveda de claves API en el llavero del sistema" />
      <br /><sub><strong>Bóveda de claves API</strong> — Almacenamiento unificado en el llavero del SO con pruebas de conexión</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/es/control-center-permissions.png" width="100%" alt="Tarjetas de permisos por pantalla" />
      <br /><sub><strong>Pantalla y permisos</strong> — Autorización explícita por monitor mediante tarjetas visuales</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/es/isolated-approval.png" width="100%" alt="Ventana de aprobación aislada M1.5" />
      <br /><sub><strong>Ventana de aprobación aislada M1.5</strong> — Proceso independiente, lectura completa + clic de ratón armado 350ms</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/es/replay-timeline.png" width="100%" alt="Línea de tiempo de reproducción GPU nativa" />
      <br /><sub><strong>Reproducción GPU nativa</strong> — Auditoría paso a paso saneada con proyección de anotaciones</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>Más pantallas 2× Retina (Bienvenida y controles de privacidad)</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/es/onboarding-welcome.png" width="100%" alt="Asistente de bienvenida de Dive Makeup" />
      <br /><sub><strong>Onboarding sin fricción</strong> — Introducción M1 de solo lectura y sandboxes offline sin clave API</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/es/control-center-privacy.png" width="100%" alt="Controles de privacidad y presupuesto" />
      <br /><sub><strong>Privacidad y presupuesto</strong> — Pausa automática en gestores de contraseñas, Private Mode y topes diarios</sub>
    </td>
  </tr>
</table>

</details>

---

## Novedades en v0.5.1

`v0.5.1` amplía el **Estudio de Modelos Master-Detail** y el **motor LLM local integrado** (Thin y Bundled) de `v0.5.0` con **Doubao-Seed-Realtime-1.0** nativo, **OpenAI `/v1/responses` (`store: false`)**, recuperación robusta de foco/WASAPI y un **motor Voice UX full-duplex en Go puro**:

| Pilar | Capacidades en v0.5.0 – v0.5.1 |
| :--- | :--- |
| **Doubao Realtime y Responses API** | Proveedor nativo **`Doubao-Seed-Realtime-1.0`** JSON V3 (claves aisladas de Volcengine Ark + avisos de silencio) y soporte completo de **OpenAI `/v1/responses`** con `store: false`. |
| **Motor Voice UX Full-Duplex** | `MicArbiter` unificado + captura Hands-Free, ahorro en 2 niveles (suspensión suave 60s + Pre-roll 400ms / desconexión 10m), `CorrelatedEchoFilter` opt-in, `TurnJudge` de 4 estados, `SessionLedger` sin texto libre + `PoliteScheduler` y `--replay-turns` offline. |
| **Estudio Master-Detail** | Distinción clara entre el modelo principal obligatorio y roles opcionales (L1 / L2 / L3 / Voz / Motor local / Claves), modelos personalizados en cada rol y guía de tiers gratuitos. |
| **Motor LLM local integrado** | Gestión de ciclo de vida de `llama-server` con token `0600` ligado al puerto y reaper pipe-EOF en macOS; disponible en paquete **Thin** (ligero) o **Bundled** (modelo local preincluido). |
| **Claves estables y pulido OS** | Persistencia fiable de API Keys entre reinicios, grounder L2 VLM compatible con OpenAI, ventanas capturables por defecto en macOS (con modo sigilo opcional) e iconos nativos multi-resolución en Windows. |
| **Seguridad en profundidad (S01–S32)** | Límite duro ineludible **`window_close`**, normalización de atajos en frontera confiable, verificación de estabilidad `VerifyTargetPatchStable` (`<=150ms`) y zona muerta opcional de micro-temblor (`<=24px`). |
| **8 idiomas nativos** | Interfaz completa en 8 idiomas incluido español con detección automática del idioma del sistema y `ui.ShortcutRecorder` nativo. |
| **Política de firma open-source** | **[Política de firma de código](docs/CODE_SIGNING_POLICY.md)** publicada; las versiones de macOS se firman con Apple Developer ID y se notarizan oficialmente. |

---

## Cómo funciona

<p align="center">
  <img src="./docs/assets/readme/en/workflow.svg" width="100%" alt="Flujo seguro en cuatro pasos: Observar en privado, Guiar visualmente, Aprobar escrituras, Retomar el control al instante" />
</p>

- **Cero autocontaminación**: Excluye su propia LiveBar y ventanas de anotación mediante `SCContentFilter` (macOS), `WDA_EXCLUDEFROMCAPTURE` (Windows) y Portal/X11 (Linux), con detección automática de autocontaminación.
- **Límites estrictos de privacidad**: Pausa o enmascara automáticamente ante gestores de contraseñas, diálogos de autenticación, SecureInput, pantalla de bloqueo o terminales protegidos; **Private Mode** restringe la captura a un único PID autorizado.
- **Sandboxes offline y Replay GPU**: 3 espacios de práctica sin clave API ni red, junto con reproducción paso a paso en GPU nativa.

---

## Descargas y plataformas compatibles

Descarga los instaladores precompilados (Thin y Bundled) en **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)**:

| Plataforma | Arquitecturas | Paquetes | Estado |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`, `.app.tar.gz` | **Totalmente nativo** — ScreenCaptureKit, CoreGraphics, AudioCapture, CGEventTap, AX opcional; firma Developer ID y notarización Apple |
| **Windows 10/11** | `amd64`, `arm64` | `.msix`, `-portable.zip` | **Totalmente nativo** — DXGI Desktop Duplication, mapeo HDR LUT, exclusión `WDA`, `SendInput`, Win32 UIA y hooks de bajo nivel |
| **Linux (Wayland &amp; X11)** | `amd64`, `arm64` | `.deb`, `.rpm`, `.tar.gz` | **Soporte formal M4** — UI MyGo GTK4/Vulkan, XDG Desktop Portal / PipeWire y X11, geometría wlroots de 8 transformaciones, IPC `SO_PEERCRED`, MCP 2.0 |

---

## Inicio rápido

### 1. Compilar y ejecutar localmente

Requiere **Go 1.27.5** (`GOTOOLCHAIN=local`). Inicia siempre mediante `dive-launcher` (modo M1 de solo lectura por defecto):

```bash
go build -o bin/ ./cmd/...
./bin/dive-launcher --lang es
```

### 2. Diagnóstico, benchmarks, evaluación offline y MCP

```bash
./bin/dive-launcher --doctor --json
./bin/dive-launcher --bench --json
./bin/dive-launcher --eval
./bin/dive-launcher --print-mcp-config
```

<details>
<summary><strong>Puertas de desarrollo, auditoría de licencias y empaquetado local</strong></summary>

```bash
./scripts/check_gates.sh
./scripts/check_third_party_licenses.sh
VERSION=0.5.1 ARCH=arm64 ./scripts/package_macos.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_windows.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_linux.sh
```

</details>

---

## Arquitectura y aislamiento

Dive Makeup separa estrictamente su interfaz GPU MyGo de un **núcleo Go puro Zero-MyGo** (`CGO_ENABLED=0` en los 6 objetivos: `darwin/windows/linux` × `amd64/arm64`).

<p align="center">
  <img src="./docs/assets/readme/en/architecture.svg" width="100%" alt="Arquitectura multiproceso de defensa en profundidad de Dive Makeup" />
</p>

| Binario | Responsabilidad | Puerta de aislamiento |
| :--- | :--- | :--- |
| `cmd/dive-launcher` | Punto de entrada unificado, orquestador de modos, motor LLM local y diagnósticos | Zero-MyGo (Gate 1), sin Broker/Executor/Store/SQLite (Gate 2e) |
| `cmd/dive` | UI GPU nativa de solo lectura, Onboarding, Estudio de modelos, LiveBar, Pizarra, Replay | Lista permitida ADR-0002/0004, AST Gates 2b–2d, cero escritura/IPC directo |
| `cmd/dive-broker` | Único `SafetyBroker`, IPC AF_UNIX autenticado por OS + HMAC-SHA256, ejecutor OS, SQLite WAL | Zero-MyGo (Gate 1), monitor de toma de control fail-closed |
| `cmd/dive-approval` | Ventana de aprobación aislada mínima (lectura hasta el final + clic armado 350ms) | Sin DSL/UI/`uiclient`/Broker/Executor/Store (Gate 3) |
| `cmd/dive-supervisor` | Vigilante del Broker y liberador de teclas/botones `InputLedger` ante fallos | Zero-MyGo (Gate 1) |
| `cmd/dive-runtime` | Proponente dual (Tiempo real + Planificador clásico, L0–L3, AX/SoM/VLM) | Zero-MyGo (Gate 1), sin Broker/Executor/Store (Gate 2e) |
| `cmd/dive-mcp` | Servidor oficial Go MCP SDK (`stdio` + HTTP/SSE local) con Observe-First y parada `<15ms` | Zero-MyGo (Gate 1), stdout JSON-RPC puro |

---

## QA, Fuzzing y E2E en SO real

```bash
make fuzz FUZZ_TIME=10s
make bench
make visual-offline
```

Para la verificación automatizada en escritorios reales, consulta **[`qa/README.md`](qa/README.md)**.

---

## Registros de diseño y cumplimiento

Dive Makeup es una implementación **100 % Clean-Room Apache-2.0** sin código ni recursos AGPL, GPL, sin licencia o propietarios.

- [Especificación de diseño Glacier Ceramic &amp; Liquid Glass](docs/DESIGN.md)
- [Hoja de ruta del producto](docs/ROADMAP.md)
- [ADR-0001: Línea base de arquitectura](docs/adr/0001-architecture-baseline.md)
- [ADR-0002: Límites de solo lectura M1](docs/adr/0002-m1-readonly-boundaries.md)
- [ADR-0003: Ejecución controlada M1.5 y SafetyBroker](docs/adr/0003-m15-controlled-execution.md)
- [ADR-0004: Lanzador unificado e IPC RoleUI](docs/adr/0004-unified-launcher-roleui-ipc.md)
- [ADR-0005: Límites opcionales de accesibilidad M1.5](docs/adr/0005-m15-optional-accessibility-boundaries.md)
- [ADR-0006: Frontera de confianza del puente CLI opt-in](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- [Procedencia Clean-Room y cumplimiento](docs/CLEANROOM.md)
- [Política de firma de código](docs/CODE_SIGNING_POLICY.md)
- [Borrador de divulgación Microsoft Store 7.20](docs/compliance/ms-store-7.20-draft.md)
- [Licencia Apache-2.0](LICENSE)

> **Aviso de marcas e independencia**: *Skydive* y *ChatGPT* son productos/marcas comerciales de OpenAI. **Dive Makeup** es una alternativa open-source independiente Apache-2.0 clean-room a Skydive y no está afiliada, patrocinada ni respaldada por OpenAI.
