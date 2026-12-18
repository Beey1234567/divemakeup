<div align="center">

<p>
  <a href="./README.md">English</a> · <strong>简体中文</strong> · <a href="./README.zh-TW.md">繁體中文</a> · <a href="./README.ja.md">日本語</a> · <a href="./README.ko.md">한국어</a> · <a href="./README.de.md">Deutsch</a> · <a href="./README.es.md">Español</a> · <a href="./README.fr.md">Français</a>
</p>

<p>
  <img src="./docs/assets/readme/zh/hero.svg" width="100%" alt="Dive Makeup — 开源跨平台 Skydive 替代方案，100% 原生 Go 实时屏幕教学伙伴与可控 AI 桌面协作引擎" />
</p>

<p>
  <strong>开源跨平台 Skydive 替代方案（Skydive Alternative）</strong>——100% 纯 Go + MyGo 原生 GPU 实时屏幕教学伙伴与可控 AI 桌面协作引擎，原生支持 macOS 14+、Windows 10/11 与 Linux（Wayland &amp; X11）。
</p>

<p>
  <a href="https://dive.makeup"><img src="https://img.shields.io/badge/%E5%AE%98%E7%BD%91-dive.makeup-2563EB?style=flat&labelColor=E8F3FF" alt="官网 dive.makeup" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat&label=Release&labelColor=E8F3FF&color=2563EB" alt="最新版本" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat&label=CI&labelColor=E8F3FF&color=059669" alt="CI 状态" /></a>
  <a href="./go.mod"><img src="https://img.shields.io/badge/Go-1.27.5%20%C2%B7%20CGO%3D0-0284C7?style=flat&labelColor=E8F3FF" alt="Go 1.27.5 CGO=0" /></a>
  <a href="./docs/adr/0002-m1-readonly-boundaries.md"><img src="https://img.shields.io/badge/%E9%BB%98%E8%AE%A4%E6%A8%A1%E5%BC%8F-M1%20%E5%8F%AA%E8%AF%BB%E6%95%99%E5%AD%A6-059669?style=flat&labelColor=ECFDF5" alt="默认 M1 只读教学" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/License-Apache--2.0-4F46E5?style=flat&labelColor=EEF2FF" alt="Apache-2.0 协议" /></a>
</p>

<p>
  <a href="#为什么选择-dive-makeup-作为-skydive-开源替代">Skydive 替代对比</a> ·
  <a href="#产品真实截图">产品截图</a> ·
  <a href="#v051-核心升级">v0.5.1 升级亮点</a> ·
  <a href="#下载与平台支持">下载安装</a> ·
  <a href="#快速上手">快速上手</a> ·
  <a href="#多进程纵深隔离架构">架构与安全</a> ·
  <a href="#质量保障模糊测试与真机-e2e">质量与验证</a> ·
  <a href="#架构决策与合规文档">合规文档</a>
</p>

</div>

---

## 为什么选择 Dive Makeup 作为 Skydive 开源替代？

如果您喜欢 **OpenAI Skydive** 的实时屏幕画圈指引与语音桌面协作体验，但希望在 **Windows 10/11**、**macOS 14+** 与 **Linux** 上开箱使用，或者需要 **完全开源可审计**、**自带 API Key（BYOK）自由选模型** 与 **$0 本地教学引导**，**Dive Makeup** 正是为此洁净室从零打造的 **Skydive 开源替代方案**：

| 对比维度 | OpenAI Skydive（闭源商业版） | Dive Makeup v0.5.1（开源跨平台替代方案） |
| :--- | :--- | :--- |
| **系统支持** | 首发仅限 macOS 26+ | **macOS 14+ (`arm64`/`amd64`)**、**Windows 10/11 (`amd64`/`arm64`)**、**Linux Wayland &amp; X11 (`amd64`/`arm64`)** |
| **开源与架构** | ChatGPT 内嵌闭源客户端 | **100% 洁净室 Apache-2.0** 纯 Go + MyGo `v1.0.0-beta.14` 原生 GPU（约 30 MB 内存，零 Electron / WebView） |
| **模型与费用** | 绑定 ChatGPT Pro / Business Premium | **四层 BYOK 模型中心 + 实时能力目录** — 实时多模态（通义千问 / Gemini Live / OpenAI `gpt-realtime-2.1` / 自定义）、L1 决策（本地规则 / Gemini Decision 2 / Cloudflare Clef / OpenAI `gpt-6-luna` / TypeSafe Jev / Flash）、L2 定位（`ParentTitle > Name` AX/UIA + SoM + VLM）、L3 通用规划 + 独立 STT/TTS 与 CLI 桥接 |
| **默认权限边界** | 默认高权限桌面控制 | **M1 默认只读教学**（编译期零写入依赖，显式二次确认后按需开启 M1.5，完整 **S01–S32** 安全对抗矩阵含 `window_close` 硬下限） |
| **开放 Agent 生态** | 封闭运行时 | **MCP 2.0（`stdio` + 本地回环 HTTP/SSE）**，支持先观察后行动守卫、`<15ms` 抢占急停、LIFO 撤销栈与 SQLite WAL VFS |

---

## 产品真实截图

以下截图全部采集自 Dive Makeup `v0.5.1` 在真实 macOS 14 Sonoma（2× Retina CoreText 苹方 / SF Pro 原生字体）与 Windows 11 24H2（Direct3D 11）上的实际运行画面：

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/macos-real-desktop.png" width="100%" alt="Dive Makeup 悬浮控制条运行在真实 macOS 14 Sonoma 桌面" />
      <br /><sub><strong>macOS 14 Sonoma 真机桌面（2× Retina）</strong> — 原生菜单栏 + 透明悬浮 LiveBar 控制条</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/windows-real-desktop.png" width="100%" alt="Dive Makeup 运行在真实 Windows 11 24H2 桌面" />
      <br /><sub><strong>Windows 11 24H2 真机桌面（D3D11）</strong> — 顶部悬浮条 + 最小权限引导页</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/control-center-models.png" width="100%" alt="Dive Makeup 控制中心主模型与一键场景画像" />
      <br /><sub><strong>双栏大师模型工作室（必填主模型）</strong> — 通义千问、Gemini Live、OpenAI Realtime、豆包实时语音与自定义 / Responses API</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/control-center-decision.png" width="100%" alt="Dive Makeup 进阶分工与 L1 决策、L2 定位、L3 规划路由配置" />
      <br /><sub><strong>进阶分工（L1 / L2 / L3）</strong> — 独立配置 L1 决策路由、L2 视觉定位、L3 深度规划与语音链路</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/control-center-local-engine.png" width="100%" alt="Dive Makeup 内置本地推理引擎（受控 llama-server + Qwen3-VL / Ollama）" />
      <br /><sub><strong>内置本地推理引擎</strong> — 受控 <code>llama-server</code>（Thin 按需 / Bundled 预置）+ 自动发现本机 Ollama / LM Studio</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/onboarding-practice.png" width="100%" alt="Dive Makeup 3 套内置离线沙盒" />
      <br /><sub><strong>3 套内置离线沙盒</strong> — 零 API 密钥开箱体验实时画圈引导与结果核验</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/control-center-grounding.png" width="100%" alt="Dive Makeup 服务商密钥保险库" />
      <br /><sub><strong>服务商密钥保险库</strong> — 全部 API Key 统一存放在系统凭据库，支持逐项连通性测试</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/control-center-permissions.png" width="100%" alt="Dive Makeup 屏幕与权限可视化多显示器卡片" />
      <br /><sub><strong>屏幕与权限中心</strong> — 可视化多显示器逐屏授权，绝不越权采集未授权屏幕</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/isolated-approval.png" width="100%" alt="Dive Makeup M1.5 独立隔离审批窗" />
      <br /><sub><strong>M1.5 独立隔离审批窗</strong> — 独立进程运行，强制读到底部 + 350ms 武装全新鼠标点击确认</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/replay-timeline.png" width="100%" alt="Dive Makeup 原生 GPU 回放时间轴" />
      <br /><sub><strong>原生 GPU 回放时间轴</strong> — 脱敏步骤逐帧回放与标注层同步投影</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>更多 2× Retina 实机画面（首次欢迎引导与隐私预算防线）</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/onboarding-welcome.png" width="100%" alt="Dive Makeup 首次欢迎引导页" />
      <br /><sub><strong>零门槛首次引导</strong> — 默认 M1 只读教学说明与零密钥离线练习沙盒入口</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/control-center-privacy.png" width="100%" alt="Dive Makeup 隐私与预算护栏设置" />
      <br /><sub><strong>隐私与预算防线</strong> — 密码管理器自动暂停采集、单应用 Private Mode 与每日费用上限</sub>
    </td>
  </tr>
</table>

</details>

---

## v0.5.1 核心升级

`v0.5.1` 在 `v0.5.0` **双栏大师模型工作室与内置本地 LLM 引擎**（Thin 精简包 + Bundled 预置模型包）基础上，正式落地 **豆包实时语音原生适配**、全链路 **OpenAI `/v1/responses`（强制 `store: false`）**、跨平台焦点/音频韧性加固，以及 5 项纯 Go **Voice UX 全双工语音交互引擎**：

| 能力支柱 | v0.5.0 – v0.5.1 已落地能力 |
| :--- | :--- |
| **豆包实时原生接入与 Responses API** | 新增 **`Doubao-Seed-Realtime-1.0`** 官方 JSON V3 实时主模型适配器，严格隔离豆包语音（`openspeech.bytedance.com`）与火山方舟（Ark）双密钥槽、支持响应 ID 隔离与静音保活提示；自定义主模型、L3 规划器与 `dive-runtime` 全链路支持 **OpenAI `/v1/responses`**（强制 `"store": false`）。 |
| **纯 Go Voice UX 全双工引擎** | 统一 `MicArbiter` / `MicLease` 与生产态 Hands-Free 连续采集；两级空闲省 Token（**60s 软休眠 + 400ms Pre-roll 环形预缓冲**零重复零丢首字本地唤醒、**10 分钟硬超时自动断开**）；解码器读出驱动的 `PlaybackReference` + 可选实验性 `CorrelatedEchoFilter`；按真实能力分层的四态 `TurnJudge`；零自由文本纯枚举 `SessionLedger` + `PoliteScheduler`；以及零联网离线评测 `dive-launcher --replay-turns`。 |
| **双栏大师工作室与内嵌本地大模型** | 左栏按角色分组 + 必填/可选徽章，支持全角色草稿态可取消一键连通性测试、920×640 紧凑预设折叠、内嵌 `llama-server` 本地 GGUF 引擎（Thin / Bundled 双包发布）、macOS 默认可截屏与 Windows 原生图标，并提供完整 8 语种软件界面与多语言 README。 |
| **系统焦点、音频与诊断全面加固** | Broker 审批后 `<=400ms` 有界焦点恢复等待、Broker 权威注入 `TargetPID` 与 macOS/Windows `ActionFocusWindow` 精确句柄/PID 校验、WASAPI 蓝牙麦克风瞬态自动重连、LiveBar `WorkArea` 安全区停靠持久化、Qwen `response.done` 工具缓冲、Gemini `inputTranscription`、全屏语义 vs 光标指代区分与零剪贴板脱敏诊断报告原子 `0600` 导出。 |

<details>
<summary><strong>v0.4.1 – v0.4.2 里程碑回顾（Glacier Silk 视觉、S01–S32 安全与签名）</strong></summary>

`v0.5.1` 基于 **MyGo `v1.0.0-beta.14`** 全面重构了模型配置体验，新增 Glacier Silk 质感视觉打磨与 Apple Developer ID 签名公证正式版，并将对抗安全矩阵强化至 **S01–S32**：

| 能力支柱 | v0.4.1 – v0.4.2 已落地能力 |
| :--- | :--- |
| **Glacier Silk 视觉与三栏模型中心** | 将 **模型与密钥** 重构为清晰的 **主模型（含 4 套一键场景画像）/ 进阶分工（L1/L2/L3 与语音）/ 服务商密钥保险库** 三页签，搭配 Fluent 质感冰川表面与 macOS CoreText / Windows DirectWrite 2× 高分字体。 |
| **MyGo `beta.14` 与交互式配置** | **控制中心 → 常规** 新增原生 `ui.ShortcutRecorder` 快捷键录制器（先注册新键再注销旧键的原子热替换 + 系统冲突拦截与失败回滚）；**关于** 页新增纯按需手动 **检查更新**（零后台联网、SSRF 严格锁死官方 Release API）。 |
| **实时能力目录与 Harness 韧性** | 内置实时多模态能力目录（显式标注 GLM 视频模式无 Function Calling 等限制、强化 OpenAI `gpt-realtime-2.1` 协议契约测试）；Classic 引擎新增结构化澄清暂停（`RunPausedClarification`）、3 轮未提交规划拒绝熔断、排除边缘 8% 的屏幕无变化提示与 Fail-Closed 断点续跑校验（`CheckpointState`）。 |
| **纵深安全体系（S01–S32）** | 新增不可绕过的 **`window_close` 硬下限**（拦截 `Cmd+Q` / `Ctrl+Q` / `Alt+F4` / `Cmd+W` / `Ctrl+W` / `AXCloseButton` 及 8 语种关闭窗口/退出应用操作）、Broker 可信边界一次性热键归一化（`primary+x`、`shift+enter`）、`<=150ms` 有界落稳单次 `VerifyTargetPatchStable`（漂移永久拒绝绝不重试）与可选 `<=24px` 有界微抖动死区。 |
| **白板指示指针与 AX 父容器消歧** | 新增只读 **`AnnotPointer`** 指针光标标注（含密码框避让与 Epoch 清屏），macOS/Windows 辅助功能快照新增经脱敏截断的 **`ParentTitle > Name`** 父容器消歧定位。 |
| **开源代码签名合规政策** | 正式发布 **[代码签名政策（CODE_SIGNING_POLICY.md）](docs/CODE_SIGNING_POLICY.md)**，完成 SignPath Foundation 免费开源 Windows 签名申请准备（macOS 正式版已启用 Apple Developer ID 签名与官方公证）。 |

</details>

<details>
<summary><strong>v0.4.0 架构基线回顾（5 阶段核心能力）</strong></summary>

- **四层模型中心与场景画像**：4 套一键场景画像（离线练习 / 本地隐私 / 混合推荐 / 云端旗舰），完整 L0/L1/L2/L3 与独立 STT/TTS 路由，可选 CLI 订阅桥接（[ADR-0006](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)），切换 `BaseURL` 自动清空旧 Key 防串号。
- **精准感知与混合定位**：AX/UIA → SoM → 编号导航 → VLM 混合定位管线（[ADR-0005](docs/adr/0005-m15-optional-accessibility-boundaries.md)）、36 槽防重叠 Set-of-Mark、Windows HDR SDR 白点亮度 LUT 校准与 6 时钟延迟观测。
- **白板 DSL v2 与 $0 本地教学**：60fps 渐进矢量笔迹、`bbox` 反馈与增量 `erase(ids)`、`$0` 本地 GuideMode 与 LocalWatcher、实时中途纠偏队列、安全工作流模板与 LiveBar 智能避让。
- **MCP 2.0 与 Linux M4 正式版**：先观察后行动守卫、`<15ms` 抢占急停、本地回环 HTTP/SSE 桥接、Linux Wayland/wlroots 8 变换与 X11 正式支持、`--doctor --json`、`--bench --json` 与 6 架构 `CGO_ENABLED=0` CI 门禁。

</details>

---

## 四步人机协同闭环

<p align="center">
  <img src="./docs/assets/readme/zh/workflow.svg" width="100%" alt="Dive Makeup 四步人机协同闭环：隐私边界观察、透明画圈指引、隔离审批执行、随时物理接管" />
</p>

- **系统级自画面排除，零自污染**：在 macOS 使用 `SCContentFilter`、在 Windows 使用 `WDA_EXCLUDEFROMCAPTURE`、在 Linux 使用 Portal/X11 排除自身悬浮条与标注窗，配合区域遮蔽兜底与自污染自动检测，避免模型“看见自己画的圈”陷入死循环。
- **隐私安全硬下限**：前台切换至密码管理器、系统认证窗、安全输入（SecureInput）、锁屏或受保护终端时自动暂停或遮蔽采集；并支持单应用 **Private Mode** 将采集严格裁剪至唯一授权应用 PID。
- **内置离线沙盒与原生 GPU 回放**：无需 API Key 即可在 3 套内置离线练习工作区体验实时画圈指引，并可在 100% 原生 GPU 时间轴中逐帧回放任务过程。

---

## 下载与平台支持

前往 **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)** 下载对应系统的预编译安装包：

| 操作系统 | 支持架构 | 发布产物 | 支持状态 |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`、`.app.tar.gz` | **完整原生支持** — ScreenCaptureKit、CoreGraphics、AudioCapture、CGEventTap 与可选 AX 定位；正式发布启用 Apple Developer ID 签名与官方公证 |
| **Windows 10/11** | `amd64`, `arm64` | `.msix`、`-portable.zip` | **完整原生支持** — DXGI 桌面采集、HDR LUT 映射、`WDA` 窗口排除、`SendInput`、Win32 UIA 定位与底层物理键鼠抢占钩子（待 [SignPath Foundation](docs/CODE_SIGNING_POLICY.md) 批复前为未签名包） |
| **Linux（Wayland &amp; X11）** | `amd64`, `arm64` | `.deb`、`.rpm`、`.tar.gz` | **M4 正式支持** — MyGo GTK4/Vulkan 原生界面、XDG Desktop Portal / PipeWire 与 X11 采集、wlroots 8 变换坐标、`SO_PEERCRED` IPC 与 MCP 2.0 |

---

## 快速上手

### 1. 本地编译与启动

环境要求：**Go 1.27.5**（`GOTOOLCHAIN=local`）。请始终通过统一入口 `dive-launcher` 启动，它会按最小权限原则默认仅拉起只读教学界面：

```bash
# 编译全部 7 个兄弟进程二进制
go build -o bin/ ./cmd/...

# 启动 Dive Makeup（默认进入 M1 只读教学模式；默认跟随系统语言，支持 8 种界面语言）
./bin/dive-launcher --lang zh
```

### 2. 离线体检、性能基准、零网络评测与 MCP 配置

```bash
# 严格只读健康体检（零网络访问，绝不输出任何凭据；支持 --json）
./bin/dive-launcher --doctor --json

# 运行内置本地微基准（DSL 解析 p95、画布误差、停顿率）
./bin/dive-launcher --bench --json

# 运行零网络确定性评测套件（3 套沙盒 + DSL 解析 + L0 决策规则）
./bin/dive-launcher --eval

# 输出可直接粘贴至 Claude Desktop / Cursor / Codex 的 MCP stdio 配置 JSON
./bin/dive-launcher --print-mcp-config
```

<details>
<summary><strong>开发者完整门禁校验、开源协议审计与本地打包命令</strong></summary>

```bash
# 运行全部 CI 安全与 6 目标架构跨平台门禁（Zero-MyGo、ADR-0002/0004/0005/0006 白名单、
# AST 门禁 2b–2e、7 二进制 × 6 架构 CGO_ENABLED=0 交叉编译、全量单测、CGO_ENABLED=1 -race、go vet）
./scripts/check_gates.sh

# 审计全部第三方 Go 依赖开源协议（强制仅允许 MIT/BSD/ISC/Apache-2.0）
./scripts/check_third_party_licenses.sh

# 本地构建可复现桌面安装包
VERSION=0.5.1 ARCH=arm64 ./scripts/package_macos.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_windows.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_linux.sh
```

</details>

---

## 多进程纵深隔离架构

Dive Makeup 将 MyGo 原生 GPU 界面层与 **零 MyGo 纯 Go 核心引擎** 彻底解耦（覆盖 `darwin/arm64`、`darwin/amd64`、`windows/amd64`、`windows/arm64`、`linux/amd64`、`linux/arm64` 全部 6 目标的 `CGO_ENABLED=0` 构建）。即便 UI 层未来替换或遭遇异常，写操作权限仍严格封锁在操作系统级身份校验 + HMAC 认证 IPC 与独立审批进程之后。

<p align="center">
  <img src="./docs/assets/readme/zh/architecture.svg" width="100%" alt="Dive Makeup 多进程纵深安全隔离架构图：涵盖 dive-launcher、只读 dive UI、M1.5 受控执行平面与 M2/M3 开放式 Harness" />
</p>

| 二进制进程 | 核心职责 | 硬性安全隔离门禁 |
| :--- | :--- | :--- |
| `cmd/dive-launcher` | `.app` / MSIX / Linux 唯一用户入口、模式编排器、`--mcp-stdio`、`--print-mcp-config`、`--doctor`、`--bench`、`--eval` | 零 MyGo（Gate 1）、严禁链接 Broker/Executor/Store/SQLite（Gate 2e） |
| `cmd/dive` | 原生 GPU 只读教学界面、Onboarding、四层模型控制中心、悬浮条模式切换、白板叠加层、原生 Replay 回放 | ADR-0002/0004 白名单、AST 门禁 2b–2d + `uiclient-readonly`、零写入/存储/直连 IPC |
| `cmd/dive-broker` | 会话唯一 `SafetyBroker`、OS 身份 + HMAC-SHA256 双向认证 AF_UNIX IPC、OS 执行器、`ActionJournal` 撤销栈、SQLite 单写者 | 零 MyGo（Gate 1）、未就绪接管监听与目标校验前拒绝启动写入、继承 stdin 管道握手 |
| `cmd/dive-approval` | 极简常驻独立交互审批窗（读到底部 + 350ms 武装全新鼠标按压释放手势，屏蔽键盘回车误触） | 严禁链接 DSL/UI/`uiclient`/launcher/Broker/Executor/Store（Gate 3） |
| `cmd/dive-supervisor` | Broker 看门狗与崩溃兜底 `InputLedger` 按键释放器（独立于 Windows Job Object） | 零 MyGo（Gate 1） |
| `cmd/dive-runtime` | 双引擎提议器（实时教学 + OpenAI/Anthropic 兼容经典规划器、L0–L3 分层决策、AX/SoM 混合定位与后置校验） | 零 MyGo（Gate 1）、严禁链接 Broker/Executor/Store（Gate 2e） |
| `cmd/dive-mcp` | 官方 Go MCP SDK（`stdio` + 本地回环 HTTP/SSE）服务，支持先观察后行动守卫与 `<15ms` 抢占急停 | 零 MyGo（Gate 1）、严禁链接 Broker/Executor/Store（Gate 2e）、stdout 纯净 JSON-RPC |

---

## 质量保障、模糊测试与真机 E2E

Dive Makeup 结合了 Go 原生模糊测试、协议黄金契约样本（`tests/fixtures/protocol_fixtures.jsonl`）、**S01–S32** 对抗安全矩阵、防漏跑视觉清单门禁与真实桌面操作系统 E2E 自动化验证：

```bash
# 针对 6 大核心包执行 Go 原生模糊测试（dsl、ipc、domain、privacy、realtime/{qwen,gemini}、store）
make fuzz FUZZ_TIME=10s

# 运行核心路径微基准测试（DSL 解析、HMAC IPC 帧编码、多屏旋转坐标变换、1080p 自污染扫描）
make bench

# 运行离线视觉回归套件并强制校验防漏跑清单（78/78 用例全部计入且不可静默跳过）
make visual-offline
```

真机桌面级自动化验收详情（包含 Windows 11 `pywinauto` UIA + 透明穿透 + 强杀 Broker 恢复、macOS `CGWindow`/`AXUIElement` + 密码管理器隐私对抗、Ubuntu X11/Wayland 实测，以及独立 `@midscene/computer` 黑盒 AI 体验探索）请参见 **[`qa/README.md`](qa/README.md)**。

---

## 架构决策与合规文档

Dive Makeup 为 **100% 洁净室（Clean-Room）** Apache-2.0 开源实现，不含任何 AGPL、GPL、未授权或闭源商业代码及素材。

- [Glacier 陶瓷与液态玻璃界面设计规范](docs/DESIGN.md)
- [产品演进路线图 Roadmap（`v0.2.5` – `v0.4.0`）](docs/ROADMAP.md)
- [ADR-0001：架构基线](docs/adr/0001-architecture-baseline.md)
- [ADR-0002：M1 只读隔离边界](docs/adr/0002-m1-readonly-boundaries.md)
- [ADR-0003：M1.5 受控执行与 SafetyBroker](docs/adr/0003-m15-controlled-execution.md)
- [ADR-0004：统一多进程启动器与只读 RoleUI IPC](docs/adr/0004-unified-launcher-roleui-ipc.md)
- [ADR-0005：M1.5 可选辅助功能定位边界](docs/adr/0005-m15-optional-accessibility-boundaries.md)
- [ADR-0006：可选 CLI 订阅桥接信任边界](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- [Clean-Room 来源与合规声明](docs/CLEANROOM.md)
- [开源代码签名政策（Apple 公证与 SignPath Foundation）](docs/CODE_SIGNING_POLICY.md)
- [Microsoft Store 7.20 合规披露草案](docs/compliance/ms-store-7.20-draft.md)
- [Apache-2.0 开源协议](LICENSE)

> **商标与独立性声明**：*Skydive* 与 *ChatGPT* 为 OpenAI 旗下产品/商标。**Dive Makeup** 是一款独立研发、100% 洁净室 Apache-2.0 开源的 Skydive 替代项目，与 OpenAI 无任何隶属、赞助或背书关系。
