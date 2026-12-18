<div align="center">

<p>
  <a href="./README.md">English</a> · <a href="./README.zh-CN.md">简体中文</a> · <a href="./README.zh-TW.md">繁體中文</a> · <a href="./README.ja.md">日本語</a> · <strong>한국어</strong> · <a href="./README.de.md">Deutsch</a> · <a href="./README.es.md">Español</a> · <a href="./README.fr.md">Français</a>
</p>

<p>
  <img src="./docs/assets/readme/en/hero.svg" width="100%" alt="Dive Makeup — 오픈소스 크로스플랫폼 Skydive 대안, 100% Go + MyGo 네이티브 GPU 실시간 화면 튜터 및 제어 가능한 AI Computer Use 컴패니언" />
</p>

<p>
  <strong>오픈소스 크로스플랫폼 Skydive 대안 (Skydive Alternative)</strong> — 100% 순수 Go + MyGo 네이티브 GPU로 제작된 실시간 화면 안내 튜터 및 안전한 AI Computer Use 컴패니언. macOS 14+, Windows 10/11, Linux(Wayland &amp; X11)를 네이티브로 지원합니다.
</p>

<p>
  <a href="https://dive.makeup"><img src="https://img.shields.io/badge/Website-dive.makeup-2563EB?style=flat&labelColor=E8F3FF" alt="공식 웹사이트 dive.makeup" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat&label=Release&labelColor=E8F3FF&color=2563EB" alt="최신 릴리스" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat&label=CI&labelColor=E8F3FF&color=059669" alt="CI 상태" /></a>
  <a href="./go.mod"><img src="https://img.shields.io/badge/Go-1.27.5%20%C2%B7%20CGO%3D0-0284C7?style=flat&labelColor=E8F3FF" alt="Go 1.27.5 CGO=0" /></a>
  <a href="./docs/adr/0002-m1-readonly-boundaries.md"><img src="https://img.shields.io/badge/Default%20Mode-M1%20Read--Only-059669?style=flat&labelColor=ECFDF5" alt="기본 M1 읽기 전용" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/License-Apache--2.0-4F46E5?style=flat&labelColor=EEF2FF" alt="Apache-2.0 라이선스" /></a>
</p>

<p>
  <a href="#오픈소스-skydive-대안을-찾고-계신가요">Skydive 비교</a> ·
  <a href="#제품-스크린샷">스크린샷</a> ·
  <a href="#v051-주요-업데이트">v0.5.1 새 기능</a> ·
  <a href="#다운로드-및-지원-플랫폼">다운로드</a> ·
  <a href="#빠른-시작">빠른 시작</a> ·
  <a href="#멀티프로세스-심층-격리-아키텍처">아키텍처</a> ·
  <a href="#qa-퍼징-및-실기기-e2e">QA 및 검증</a> ·
  <a href="#설계-문서-및-컴플라이언스">컴플라이언스</a>
</p>

</div>

---

## 오픈소스 Skydive 대안을 찾고 계신가요?

**OpenAI Skydive**가 선보인 실시간 화면 주석과 음성 데스크톱 가이드 워크플로를 좋아하지만 **Windows 10/11 및 Linux 지원**, **macOS 14+ 호환성**, **완전한 오픈소스 감사 가능성**, 또는 **BYOK(개인 API 키 사용) 및 내장 로컬 모델 기반 $0 튜터링**이 필요하다면 **Dive Makeup**이 바로 그 목적을 위해 클린룸 방식으로 처음부터 설계된 대안입니다.

| 비교 항목 | OpenAI Skydive (독점 소프트웨어) | Dive Makeup v0.5.1 (오픈소스 대안) |
| :--- | :--- | :--- |
| **지원 OS** | 출시 기준 macOS 26+ 전용 | **macOS 14+ (`arm64`/`amd64`)**, **Windows 10/11 (`amd64`/`arm64`)**, **Linux Wayland &amp; X11 (`amd64`/`arm64`)** |
| **라이선스 및 런타임** | ChatGPT 내장 클로즈드 클라이언트 | **100% 클린룸 Apache-2.0** 순수 Go + MyGo `v1.0.0-beta.14` 네이티브 GPU (~30 MB RSS, Electron/WebView 없음) |
| **모델 및 비용** | ChatGPT Pro / Business Premium 종속 | **Master-Detail 2단 모델 스튜디오 + 내장 로컬 LLM** — 실시간(Qwen Omni, Gemini Live, OpenAI `gpt-realtime-2.1`, Custom), L1 의사결정, L2 시각 그라운딩(AX/UIA + SoM + VLM), L3 플래너, 내장 `llama-server` 및 무료 티어 가이드 |
| **기본 권한 경계** | 높은 권한의 데스크톱 자동화 | **기본 M1 읽기 전용** (OS 쓰기 패키지 미링크, M1.5 쓰기는 명시적 동의 필요, **S01–S32** 보안 매트릭스) |
| **에이전트 연동** | 폐쇄형 런타임 | **MCP 2.0 (`stdio` + 루프백 HTTP/SSE)**, Observe-First 가드, `<15ms` 선점 중지, LIFO `ActionJournal` 실행 취소, SQLite WAL VFS |

---

## 제품 스크린샷

아래 스크린샷은 모두 실제 macOS 14 Sonoma(2× Retina CoreText) 및 Windows 11 24H2(Direct3D 11) 환경에서 실행된 Dive Makeup 화면을 직접 캡처한 것입니다.

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/macos-real-desktop.png" width="100%" alt="실제 macOS 14 Sonoma 데스크톱의 Dive Makeup LiveBar" />
      <br /><sub><strong>실제 macOS 14 Sonoma (2× Retina)</strong> — 네이티브 메뉴 막대 + 플로팅 클릭 안전 LiveBar</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/windows-real-desktop.png" width="100%" alt="실제 Windows 11 24H2 데스크톱의 Dive Makeup" />
      <br /><sub><strong>실제 Windows 11 24H2 (D3D11)</strong> — 플로팅 LiveBar + 최소 권한 온보딩</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/control-center-models.png" width="100%" alt="Dive Makeup 모델 및 키 제어 센터" />
      <br /><sub><strong>2단 마스터 모델 스튜디오 (필수 기본 모델)</strong> — Qwen3.8 Omni · Gemini 4 Live · OpenAI Realtime · Doubao-Seed-Realtime-1.0 · Responses API</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/control-center-decision.png" width="100%" alt="L1/L2/L3 역할 라우팅 화면" />
      <br /><sub><strong>역할 라우팅 (L1 / L2 / L3)</strong> — 의사결정·시각 그라운딩·심층 계획·음성을 독립적으로 라우팅</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/control-center-local-engine.png" width="100%" alt="Dive Makeup 내장 로컬 LLM 엔진 (llama-server + Qwen3-VL / Ollama)" />
      <br /><sub><strong>내장 로컬 LLM 엔진</strong> — 관리형 <code>llama-server</code> (Thin / Bundled) + Ollama / LM Studio 자동 감지</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/onboarding-practice.png" width="100%" alt="Dive Makeup 오프라인 연습 샌드박스" />
      <br /><sub><strong>내장 오프라인 연습 샌드박스 3종</strong> — API 키 없이 즉시 화면 원형 가이드 체험</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/control-center-grounding.png" width="100%" alt="OS 키체인 연동 API 키 보관함" />
      <br /><sub><strong>API 키 보관함</strong> — OS 키체인 통합 자격 증명 저장소 + 공급자별 연결 테스트</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/control-center-permissions.png" width="100%" alt="멀티 디스플레이 권한 설정 화면" />
      <br /><sub><strong>화면 및 권한</strong> — 디스플레이별 시각적 카드로 명시적 권한 부여</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/isolated-approval.png" width="100%" alt="M1.5 격리 승인 창" />
      <br /><sub><strong>M1.5 격리 승인 창</strong> — 별도 OS 프로세스, 끝까지 읽기 + 350ms 무장 후 새 마우스 클릭 필수</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/replay-timeline.png" width="100%" alt="네이티브 GPU 리플레이 타임라인" />
      <br /><sub><strong>네이티브 GPU 리플레이 타임라인</strong> — 민감정보 제거된 감사 단계별 오버레이 동기 재생</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>추가 2× Retina 화면 (온보딩 및 개인정보 보호 가드레일)</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/onboarding-welcome.png" width="100%" alt="Dive Makeup 온보딩 시작 마법사" />
      <br /><sub><strong>간편한 초기 안내</strong> — M1 읽기 전용 튜터 소개 및 오프라인 연습 샌드박스 바로 시작</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ko/control-center-privacy.png" width="100%" alt="개인정보 보호 및 예산 가드레일" />
      <br /><sub><strong>개인정보 및 예산 가드레일</strong> — 비밀번호 관리자 자동 일시정지, Private Mode 및 일일 지출 한도</sub>
    </td>
  </tr>
</table>

</details>

---

## v0.5.1 주요 업데이트

`v0.5.1`은 `v0.5.0`의 **2단 Master-Detail 모델 스튜디오**와 **내장 로컬 LLM 엔진**(Thin / Bundled)에 더해, 네이티브 **Doubao-Seed-Realtime-1.0**, **OpenAI `/v1/responses` (`store: false`)**, OS 포커스/WASAPI 복구 강화 및 5대 순수 Go **Voice UX 전이중 엔진**을 제공합니다:

| 핵심 축 | v0.5.0 – v0.5.1 구현 사항 |
| :--- | :--- |
| **Doubao 실시간 & Responses API** | **`Doubao-Seed-Realtime-1.0`** 공식 JSON V3 실시간 어댑터(Volcengine Ark 키 완전 분리·음소거 힌트 지원) 및 **OpenAI `/v1/responses`**(`store: false` 강제) 전 구간 지원. |
| **순수 Go Voice UX 전이중 엔진** | 통합 `MicArbiter` + Hands-Free 연속 캡처, 2단계 유휴 절전(60초 소프트 슬립 + 400ms Pre-roll / 10분 자동 종료), 실험적 `CorrelatedEchoFilter`, 4상태 `TurnJudge`, 자유 텍스트 제로 `SessionLedger` + `PoliteScheduler`, 오프라인 `--replay-turns` 평가. |
| **Master-Detail 모델 스튜디오** | 필수 기본 모델과 선택적 확장 역할(L1 의사결정 / L2 그라운딩 / L3 플래너 / 음성 / 로컬 엔진 / 키 보관함)을 명확히 구분하고, 모든 역할에서 사용자 정의 모델 입력과 무료 모델 가이드를 제공합니다. |
| **내장 로컬 LLM 엔진 (무료·오프라인)** | `0600` 포트 바인딩 토큰과 macOS 파이프 EOF 부모 종료 정리(Reaper)를 갖춘 관리형 `llama-server` 내장. 경량 **Thin** 버전과 즉시 실행 가능한 **Bundled** 버전 두 가지로 배포합니다. |
| **키 영속성 및 OS 완성도 향상** | 재시작 시 API 키 유지 문제를 해결하고 OpenAI 호환 L2 VLM 그라운더를 추가했습니다. macOS 창은 기본적으로 스크린샷 캡처 가능(선택적 스텔스 모드 지원)하며, Windows GUI 바이너리에 네이티브 아이콘을 포함했습니다. |
| **심층 방어 보안 (S01–S32)** | 우회 불가능한 **`window_close` 하드 플로어**, 신뢰 경계 단축키 정규화, `<=150ms` 안정화 검증 `VerifyTargetPatchStable`, 선택적 `<=24px` 마우스 미세 떨림 데드존을 제공합니다. |
| **8개 언어 네이티브 지원** | 한국어 포함 8개 언어 및 OS 언어 자동 감지를 지원하며 네이티브 `ui.ShortcutRecorder`와 온디맨드 업데이트 확인을 제공합니다. |
| **오픈소스 코드 서명 정책** | **[코드 서명 정책(CODE_SIGNING_POLICY.md)](docs/CODE_SIGNING_POLICY.md)**을 공개했으며 macOS 릴리스에 Apple Developer ID 서명과 공증을 적용합니다. |

---

## 작동 방식

<p align="center">
  <img src="./docs/assets/readme/en/workflow.svg" width="100%" alt="프라이버시 기반 관찰, 시각적 안내, 격리된 쓰기 승인, 언제든 즉각 인계 가능한 4단계 워크플로" />
</p>

- **자가 오염 제로**: macOS `SCContentFilter`, Windows `WDA_EXCLUDEFROMCAPTURE`, Linux Portal/X11로 자체 LiveBar와 주석 창을 캡처에서 제외하며 자동 자가 오염 감지를 병행합니다.
- **프라이버시 하드 플로어**: 비밀번호 관리자, OS 인증 프롬프트, SecureInput, 잠금 화면, 보호 터미널이 포커스되면 즉시 캡처를 일시정지하거나 마스킹하며 단일 PID 제한 **Private Mode**를 제공합니다.
- **내장 오프라인 샌드박스 및 리플레이**: API 키나 네트워크 없이 3가지 모의 워크스페이스와 네이티브 GPU 리플레이 타임라인을 체험할 수 있습니다.

---

## 다운로드 및 지원 플랫폼

**[GitHub Releases](https://github.com/web-casa/divemakeup/releases)**에서 사전 빌드된 설치 파일(Thin / Bundled)을 다운로드하세요.

| 플랫폼 | 아키텍처 | 배포 패키지 | 상태 |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`, `.app.tar.gz` | **완전 네이티브** — ScreenCaptureKit, CoreGraphics, AudioCapture, CGEventTap, 선택적 AX 그라운딩; Apple Developer ID 서명 및 공증 |
| **Windows 10/11** | `amd64`, `arm64` | `.msix`, `-portable.zip` | **완전 네이티브** — DXGI Desktop Duplication, HDR LUT 톤매핑, `WDA` 제외, `SendInput`, Win32 UIA, 저수준 입력 훅 |
| **Linux (Wayland &amp; X11)** | `amd64`, `arm64` | `.deb`, `.rpm`, `.tar.gz` | **M4 정식 지원** — MyGo GTK4/Vulkan UI, XDG Desktop Portal / PipeWire &amp; X11, wlroots 8변환 좌표, `SO_PEERCRED` IPC, MCP 2.0 |

---

## 빠른 시작

### 1. 로컬 빌드 및 실행

필수 환경: **Go 1.27.5** (`GOTOOLCHAIN=local`). 항상 통합 진입점인 `dive-launcher`로 실행하세요(기본 M1 읽기 전용 모드).

```bash
# 전체 7개 바이너리 빌드
go build -o bin/ ./cmd/...

# Dive Makeup 실행 (한국어 UI)
./bin/dive-launcher --lang ko
```

### 2. 진단, 벤치마크, 오프라인 평가 및 MCP 설정

```bash
./bin/dive-launcher --doctor --json
./bin/dive-launcher --bench --json
./bin/dive-launcher --eval
./bin/dive-launcher --print-mcp-config
```

<details>
<summary><strong>개발자 게이트, 라이선스 감사 및 로컬 패키징 명령어</strong></summary>

```bash
./scripts/check_gates.sh
./scripts/check_third_party_licenses.sh
VERSION=0.5.1 ARCH=arm64 ./scripts/package_macos.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_windows.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_linux.sh
```

</details>

---

## 멀티프로세스 심층 격리 아키텍처

Dive Makeup은 MyGo GPU 인터페이스와 **Zero-MyGo 순수 Go 코어**를 엄격히 분리합니다(6개 타깃 전체 `CGO_ENABLED=0` 빌드).

<p align="center">
  <img src="./docs/assets/readme/en/architecture.svg" width="100%" alt="Dive Makeup 멀티프로세스 심층 방어 격리 아키텍처" />
</p>

| 바이너리 | 역할 | 하드 격리 게이트 |
| :--- | :--- | :--- |
| `cmd/dive-launcher` | 통합 진입점, 모드 오케스트레이터, 로컬 LLM 관리, `--doctor`/`--bench`/`--eval`/`--mcp-stdio` | Zero-MyGo (Gate 1), Broker/Executor/Store/SQLite 미링크 (Gate 2e) |
| `cmd/dive` | 네이티브 GPU 읽기 전용 튜터 UI, 온보딩, 모델 제어 센터, LiveBar, 화이트보드, 리플레이 | ADR-0002/0004 허용 목록, AST Gates 2b–2d, 쓰기/직접 IPC 제로 |
| `cmd/dive-broker` | 단일 `SafetyBroker`, OS 피어 + HMAC-SHA256 IPC, OS 실행기, `ActionJournal`, SQLite WAL | Zero-MyGo (Gate 1), Fail-Closed 테이크오버 모니터 및 대상 검증 |
| `cmd/dive-approval` | 최소 독립 승인 창(끝까지 읽기 + 350ms 무장 새 마우스 클릭만 허용) | DSL/UI/`uiclient`/Broker/Executor/Store 미링크 (Gate 3) |
| `cmd/dive-supervisor` | Broker 워치독 및 크래시 복구 `InputLedger` 키/버튼 해제기 | Zero-MyGo (Gate 1) |
| `cmd/dive-runtime` | 듀얼 엔진 프로포저(Realtime + Classic 플래너, L0–L3 의사결정, AX/SoM/VLM 그라운딩) | Zero-MyGo (Gate 1), Broker/Executor/Store 미링크 (Gate 2e) |
| `cmd/dive-mcp` | 공식 Go MCP SDK(`stdio` + 루프백 HTTP/SSE) 서버, Observe-First 가드 및 `<15ms` 중지 | Zero-MyGo (Gate 1), stdout 순수 JSON-RPC |

---

## QA, 퍼징 및 실기기 E2E

```bash
make fuzz FUZZ_TIME=10s
make bench
make visual-offline
```

실제 OS 데스크톱 자동화 검증 상세 내용은 **[`qa/README.md`](qa/README.md)**를 참고하세요.

---

## 설계 문서 및 컴플라이언스

Dive Makeup은 AGPL, GPL, 미허가 또는 독점 코드와 자산을 전혀 포함하지 않는 **100% 클린룸 Apache-2.0** 구현체입니다.

- [Glacier Ceramic &amp; Liquid Glass 디자인 사양](docs/DESIGN.md)
- [제품 로드맵](docs/ROADMAP.md)
- [ADR-0001: 아키텍처 베이스라인](docs/adr/0001-architecture-baseline.md)
- [ADR-0002: M1 읽기 전용 경계](docs/adr/0002-m1-readonly-boundaries.md)
- [ADR-0003: M1.5 제어 실행 및 SafetyBroker](docs/adr/0003-m15-controlled-execution.md)
- [ADR-0004: 통합 멀티프로세스 런처 및 RoleUI IPC](docs/adr/0004-unified-launcher-roleui-ipc.md)
- [ADR-0005: M1.5 선택적 접근성 그라운딩 경계](docs/adr/0005-m15-optional-accessibility-boundaries.md)
- [ADR-0006: 옵트인 CLI 구독 브리지 신뢰 경계](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- [Clean-Room 출처 및 컴플라이언스](docs/CLEANROOM.md)
- [코드 서명 정책](docs/CODE_SIGNING_POLICY.md)
- [Microsoft Store 7.20 공개 초안](docs/compliance/ms-store-7.20-draft.md)
- [Apache-2.0 라이선스](LICENSE)

> **상표 및 독립성 고지**: *Skydive*와 *ChatGPT*는 OpenAI의 제품/상표입니다. **Dive Makeup**은 독립적으로 개발된 클린룸 Apache-2.0 오픈소스 Skydive 대안이며 OpenAI와 제휴, 후원 또는 보증 관계가 없습니다.
