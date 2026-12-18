<div align="center">

<p>
  <a href="./README.md">English</a> · <a href="./README.zh-CN.md">简体中文</a> · <strong>繁體中文</strong> · <a href="./README.ja.md">日本語</a> · <a href="./README.ko.md">한국어</a> · <a href="./README.de.md">Deutsch</a> · <a href="./README.es.md">Español</a> · <a href="./README.fr.md">Français</a>
</p>

<p>
  <img src="./docs/assets/readme/zh/hero.svg" width="100%" alt="Dive Makeup — 開源跨平台 Skydive 替代方案，100% 原生 Go 即時螢幕教學夥伴與可控 AI 桌面協作引擎" />
</p>

<p>
  <strong>開源跨平台 Skydive 替代方案（Skydive Alternative）</strong>——100% 純 Go + MyGo 原生 GPU 即時螢幕教學夥伴與可控 AI 桌面協作引擎，原生支援 macOS 14+、Windows 10/11 與 Linux（Wayland &amp; X11）。
</p>

<p>
  <a href="https://dive.makeup"><img src="https://img.shields.io/badge/%E5%AE%98%E7%B6%B2-dive.makeup-2563EB?style=flat&labelColor=E8F3FF" alt="官網 dive.makeup" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat&label=Release&labelColor=E8F3FF&color=2563EB" alt="最新版本" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat&label=CI&labelColor=E8F3FF&color=059669" alt="CI 狀態" /></a>
  <a href="./go.mod"><img src="https://img.shields.io/badge/Go-1.27.5%20%C2%B7%20CGO%3D0-0284C7?style=flat&labelColor=E8F3FF" alt="Go 1.27.5 CGO=0" /></a>
  <a href="./docs/adr/0002-m1-readonly-boundaries.md"><img src="https://img.shields.io/badge/%E9%A0%90%E8%A8%AD%E6%A8%A1%E5%BC%8F-M1%20%E5%94%AF%E8%AE%80%E6%95%99%E5%AD%B8-059669?style=flat&labelColor=ECFDF5" alt="預設 M1 唯讀教學" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/License-Apache--2.0-4F46E5?style=flat&labelColor=EEF2FF" alt="Apache-2.0 授權" /></a>
</p>

<p>
  <a href="#為什麼選擇-dive-makeup-作為-skydive-開源替代">Skydive 替代對比</a> ·
  <a href="#產品真實截圖">產品截圖</a> ·
  <a href="#v051-核心升級">v0.5.1 升級亮點</a> ·
  <a href="#下載與平台支援">下載安裝</a> ·
  <a href="#快速上手">快速上手</a> ·
  <a href="#多程序縱深隔離架構">架構與安全</a> ·
  <a href="#品質保證模糊測試與實機-e2e">品質與驗證</a> ·
  <a href="#架構決策與合規文件">合規文件</a>
</p>

</div>

---

## 為什麼選擇 Dive Makeup 作為 Skydive 開源替代？

如果您喜歡 **OpenAI Skydive** 的即時螢幕畫圈指引與語音桌面協作體驗，但希望在 **Windows 10/11**、**macOS 14+** 與 **Linux** 上開箱即用，或需要 **完全開源可稽核**、**自帶 API Key（BYOK）自由選模型** 與 **$0 內嵌本地模型教學**，**Dive Makeup** 正是為此潔淨室從零打造的 **Skydive 開源替代方案**：

| 對比維度 | OpenAI Skydive（閉源商業版） | Dive Makeup v0.5.1（開源跨平台替代方案） |
| :--- | :--- | :--- |
| **系統支援** | 首發僅限 macOS 26+ | **macOS 14+ (`arm64`/`amd64`)**、**Windows 10/11 (`amd64`/`arm64`)**、**Linux Wayland &amp; X11 (`amd64`/`arm64`)** |
| **開源與架構** | ChatGPT 內嵌閉源用戶端 | **100% 潔淨室 Apache-2.0** 純 Go + MyGo `v1.0.0-beta.14` 原生 GPU（約 30 MB 記憶體，零 Electron / WebView） |
| **模型與費用** | 綁定 ChatGPT Pro / Business Premium | **雙欄大師模型中心 + 內嵌本地引擎** — 即時多模態（通義千問 / Gemini Live / OpenAI `gpt-realtime-2.1` / 自訂）、L1 決策、L2 視覺定位（AX/UIA + SoM + VLM）、L3 規劃 + 內建 `llama-server` 本地模型與免費額度指南 |
| **預設權限邊界** | 預設高權限桌面控制 | **M1 預設唯讀教學**（編譯期零寫入依賴，顯式二次確認後按需開啟 M1.5，完整 **S01–S32** 安全對抗矩陣含 `window_close` 硬下限） |
| **開放 Agent 生態** | 封閉執行期 | **MCP 2.0（`stdio` + 本地回環 HTTP/SSE）**，支援先觀察後行動守衛、`<15ms` 搶占急停、LIFO 復原堆疊與 SQLite WAL VFS |

---

## 產品真實截圖

以下截圖全部擷取自 Dive Makeup 在真實 macOS 14 Sonoma（2× Retina CoreText 原生字體）與 Windows 11 24H2（Direct3D 11）上的實際運作畫面：

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/macos-real-desktop.png" width="100%" alt="Dive Makeup 懸浮控制列運行在真實 macOS 14 Sonoma 桌面" />
      <br /><sub><strong>macOS 14 Sonoma 實機桌面（2× Retina）</strong> — 原生選單列 + 透明懸浮 LiveBar 控制列</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh/windows-real-desktop.png" width="100%" alt="Dive Makeup 運行在真實 Windows 11 24H2 桌面" />
      <br /><sub><strong>Windows 11 24H2 實機桌面（D3D11）</strong> — 頂部懸浮列 + 最小權限引導頁</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/control-center-models.png" width="100%" alt="Dive Makeup 控制中心主模型與一鍵場景畫像" />
      <br /><sub><strong>雙欄大師模型工作室（必填主模型）</strong> — 通義千問、Gemini Live、OpenAI Realtime、豆包即時語音與自訂 / Responses API</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/control-center-decision.png" width="100%" alt="Dive Makeup 進階分工與 L1 決策、L2 定位、L3 規劃路由設定" />
      <br /><sub><strong>進階分工（L1 / L2 / L3）</strong> — 獨立配置 L1 決策路由、L2 視覺定位、L3 深度規劃與語音鏈路</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/control-center-local-engine.png" width="100%" alt="Dive Makeup 內嵌本地推理引擎（受控 llama-server + Qwen3-VL / Ollama）" />
      <br /><sub><strong>內嵌本地推理引擎</strong> — 受控 <code>llama-server</code>（Thin / Bundled 雙包）+ 自動偵測本機 Ollama / LM Studio</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/onboarding-practice.png" width="100%" alt="Dive Makeup 3 套內建離線沙盒" />
      <br /><sub><strong>3 套內建離線沙盒</strong> — 零 API 金鑰開箱體驗即時畫圈指引與結果核驗</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/control-center-grounding.png" width="100%" alt="Dive Makeup 服務商金鑰保險庫" />
      <br /><sub><strong>服務商金鑰保險庫</strong> — 全部 API Key 統一存放於系統憑證庫，支援逐項連通性測試</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/control-center-permissions.png" width="100%" alt="Dive Makeup 螢幕與權限視覺化多顯示器卡片" />
      <br /><sub><strong>螢幕與權限中心</strong> — 視覺化多顯示器逐屏授權，絕不越權擷取未授權螢幕</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/isolated-approval.png" width="100%" alt="Dive Makeup M1.5 獨立隔離審批視窗" />
      <br /><sub><strong>M1.5 獨立隔離審批視窗</strong> — 獨立程序運行，強制讀到底部 + 350ms 武裝全新滑鼠點擊確認</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/replay-timeline.png" width="100%" alt="Dive Makeup 原生 GPU 回放時間軸" />
      <br /><sub><strong>原生 GPU 回放時間軸</strong> — 脫敏步驟逐幀回放與標註層同步投影</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>更多 2× Retina 實機畫面（首次歡迎引導與隱私預算防線）</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/onboarding-welcome.png" width="100%" alt="Dive Makeup 首次歡迎引導頁" />
      <br /><sub><strong>零門檻首次引導</strong> — 預設 M1 唯讀教學說明與零金鑰離線練習沙盒入口</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/zh-tw/control-center-privacy.png" width="100%" alt="Dive Makeup 隱私與預算護欄設定" />
      <br /><sub><strong>隱私與預算防線</strong> — 密碼管理器自動暫停擷取、單應用 Private Mode 與每日費用上限</sub>
    </td>
  </tr>
</table>

</details>

---

## v0.5.1 核心升級

`v0.5.1` 在 `v0.5.0` **雙欄大師模型工作室** 與 **內嵌本地大模型引擎**（Thin / Bundled 雙包）基礎上，新增 **豆包即時語音原生支援**、全鏈路 **OpenAI `/v1/responses`（強制 `store: false`）**、跨平台焦點與音訊韌性強化，以及 5 項純 Go **Voice UX 全雙工語音引擎**：

| 能力支柱 | v0.5.0 – v0.5.1 已落地能力 |
| :--- | :--- |
| **豆包即時語音與 Responses API** | 新增 **`Doubao-Seed-Realtime-1.0`** 官方 JSON V3 即時主模型（與火山方舟 Ark 雙金鑰嚴格隔離、支援靜音保活提示）；全鏈路支援 **OpenAI `/v1/responses`**（強制 `store: false`）。 |
| **純 Go Voice UX 全雙工引擎** | 統一 `MicArbiter` 與 Hands-Free 連續擷取、兩級閒置省 Token（60s 軟休眠 + 400ms Pre-roll 零丟首字喚醒、10m 硬逾時斷線）、實驗性 `CorrelatedEchoFilter`、四態 `TurnJudge`、零自由文本 `SessionLedger` + `PoliteScheduler` 與離線 `--replay-turns`。 |
| **雙欄大師模型中心（Master-Detail）** | 左側清晰標註「必填主模型」與「可選增強角色（L1 決策 / L2 定位 / L3 規劃 / 語音 / 本地模型 / 金鑰庫）」；所有角色統一支援自訂模型名稱與草稿態一鍵連通性測試；內建免費額度與本地部署入口指引。 |
| **內嵌本地大模型引擎（Zero-Key）** | 內建受控本機 `llama-server` 生命週期管理器，附 `0600` 權限連接埠綁定 Token 與 macOS 管道 EOF 父程序死亡自動清理（Reaper）；同時提供 **Thin 輕量包** 與 **Bundled 預置模型包**，開箱即可離線運行。 |
| **金鑰持久穩定與跨平台細節打磨** | 徹底修復 API Key 重啟遺失與非預期清空；新增 OpenAI 相容 L2 VLM 視覺定位器；macOS 視窗預設可被系統截圖（並保留可選隱身防擷取開關）；Windows 全套 GUI 執行檔嵌入原生多尺寸圖示資源。 |
| **縱深安全體系（S01–S32）** | 不可繞過的 **`window_close` 硬下限**、Broker 單一可信邊界熱鍵正規化、`<=150ms` 有界落穩校驗 `VerifyTargetPatchStable`，以及可選 `<=24px` 溫和滑鼠微抖動死區。 |
| **原生多語系與互動控制** | 完整支援 8 種介面語言（簡體中文 / English / 繁體中文 / 日本語 / 한국어 / Deutsch / Español / Français）並預設跟隨系統語言；內建原生 `ui.ShortcutRecorder` 快捷鍵錄製與純按需檢查更新。 |
| **開源程式碼簽章合規政策** | 正式發佈 **[程式碼簽章政策（CODE_SIGNING_POLICY.md）](docs/CODE_SIGNING_POLICY.md)**，macOS 正式版啟用 Apple Developer ID 簽章與官方公證。 |

---

## 四步人機協同閉環

<p align="center">
  <img src="./docs/assets/readme/zh/workflow.svg" width="100%" alt="Dive Makeup 四步人機協同閉環：隱私邊界觀察、透明畫圈指引、隔離審批執行、隨時實體接管" />
</p>

- **系統級自畫面排除，零自污染**：在 macOS 使用 `SCContentFilter`、在 Windows 使用 `WDA_EXCLUDEFROMCAPTURE`、在 Linux 使用 Portal/X11 排除自身懸浮列與標註視窗，搭配區域遮蔽兜底與自污染自動偵測。
- **隱私安全硬下限**：前景切換至密碼管理器、系統認證視窗、安全輸入（SecureInput）、鎖定畫面或受保護終端機時自動暫停或遮蔽擷取；並支援單應用 **Private Mode** 將擷取嚴格裁剪至唯一授權應用 PID。
- **內建離線沙盒與原生 GPU 回放**：無需 API Key 即可在 3 套內建離線練習工作區體驗即時畫圈指引，並可在 100% 原生 GPU 時間軸中逐幀回放任務過程。

---

## 下載與平台支援

前往 **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)** 下載對應系統的預編譯安裝包（提供 Thin 輕量版與 Bundled 預置本地模型版）：

| 作業系統 | 支援架構 | 發佈產物 | 支援狀態 |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`、`.app.tar.gz` | **完整原生支援** — ScreenCaptureKit、CoreGraphics、AudioCapture、CGEventTap 與可選 AX 定位；正式發佈啟用 Apple Developer ID 簽章與官方公證 |
| **Windows 10/11** | `amd64`, `arm64` | `.msix`、`-portable.zip` | **完整原生支援** — DXGI 桌面擷取、HDR LUT 映射、`WDA` 視窗排除、`SendInput`、Win32 UIA 定位與底層實體鍵鼠搶占鉤子 |
| **Linux（Wayland &amp; X11）** | `amd64`, `arm64` | `.deb`、`.rpm`、`.tar.gz` | **M4 正式支援** — MyGo GTK4/Vulkan 原生介面、XDG Desktop Portal / PipeWire 與 X11 擷取、wlroots 8 變換座標、`SO_PEERCRED` IPC 與 MCP 2.0 |

---

## 快速上手

### 1. 本地編譯與啟動

環境需求：**Go 1.27.5**（`GOTOOLCHAIN=local`）。請始終透過統一入口 `dive-launcher` 啟動，它會依最小權限原則預設僅拉起唯讀教學介面：

```bash
# 編譯全部 7 個兄弟程序二進位檔
go build -o bin/ ./cmd/...

# 啟動 Dive Makeup（預設進入 M1 唯讀教學模式；支援 8 種介面語言）
./bin/dive-launcher --lang zh-TW
```

### 2. 離線健檢、效能基準、零網路評測與 MCP 設定

```bash
# 嚴格唯讀健康檢查（零網路存取，絕不輸出任何憑證；支援 --json）
./bin/dive-launcher --doctor --json

# 執行內建本地微基準測試（DSL 解析 p95、畫布誤差、停頓率）
./bin/dive-launcher --bench --json

# 執行零網路確定性評測套件（3 套沙盒 + DSL 解析 + L0 決策規則）
./bin/dive-launcher --eval

# 輸出可直接貼至 Claude Desktop / Cursor / Codex 的 MCP stdio 設定 JSON
./bin/dive-launcher --print-mcp-config
```

<details>
<summary><strong>開發者完整門禁校驗、開源授權稽核與本地打包指令</strong></summary>

```bash
# 執行全部 CI 安全與 6 目標架構跨平台門禁
./scripts/check_gates.sh

# 稽核全部第三方 Go 相依授權（強制僅允許 MIT/BSD/ISC/Apache-2.0）
./scripts/check_third_party_licenses.sh

# 本地建置可重現桌面安裝包
VERSION=0.5.1 ARCH=arm64 ./scripts/package_macos.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_windows.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_linux.sh
```

</details>

---

## 多程序縱深隔離架構

Dive Makeup 將 MyGo 原生 GPU 介面層與 **零 MyGo 純 Go 核心引擎** 徹底解耦（涵蓋 `darwin/arm64`、`darwin/amd64`、`windows/amd64`、`windows/arm64`、`linux/amd64`、`linux/arm64` 全部 6 目標的 `CGO_ENABLED=0` 建置）。即便 UI 層未來替換或發生異常，寫入權限仍嚴格封鎖在作業系統級身分校驗 + HMAC 認證 IPC 與獨立審批程序之後。

<p align="center">
  <img src="./docs/assets/readme/zh/architecture.svg" width="100%" alt="Dive Makeup 多程序縱深安全隔離架構圖" />
</p>

| 二進位程序 | 核心職責 | 硬性安全隔離門禁 |
| :--- | :--- | :--- |
| `cmd/dive-launcher` | `.app` / MSIX / Linux 唯一使用者入口、模式編排器、受控本地引擎管理與診斷子命令 | 零 MyGo（Gate 1）、嚴禁連結 Broker/Executor/Store/SQLite（Gate 2e） |
| `cmd/dive` | 原生 GPU 唯讀教學介面、Onboarding、雙欄模型控制中心、懸浮列、白板疊加層、原生回放 | ADR-0002/0004 白名單、AST 門禁 2b–2d + `uiclient-readonly`、零寫入/儲存/直連 IPC |
| `cmd/dive-broker` | 工作階段唯一 `SafetyBroker`、OS 身分 + HMAC-SHA256 雙向認證 AF_UNIX IPC、OS 執行器、SQLite 單寫者 | 零 MyGo（Gate 1）、接管監聽與目標校驗未就緒前拒絕啟動寫入 |
| `cmd/dive-approval` | 極簡常駐獨立互動審批視窗（讀到底部 + 350ms 武裝全新滑鼠按壓釋放手勢，封鎖鍵盤誤觸） | 嚴禁連結 DSL/UI/`uiclient`/launcher/Broker/Executor/Store（Gate 3） |
| `cmd/dive-supervisor` | Broker 看門狗與崩潰兜底 `InputLedger` 按鍵釋放器 | 零 MyGo（Gate 1） |
| `cmd/dive-runtime` | 雙引擎提議器（即時教學 + 經典規劃器、L0–L3 分層決策、AX/SoM/VLM 混合定位） | 零 MyGo（Gate 1）、嚴禁連結 Broker/Executor/Store（Gate 2e） |
| `cmd/dive-mcp` | 官方 Go MCP SDK（`stdio` + 本地回環 HTTP/SSE）服務，支援先觀察後行動守衛與 `<15ms` 搶占急停 | 零 MyGo（Gate 1）、嚴禁連結 Broker/Executor/Store（Gate 2e）、stdout 純淨 JSON-RPC |

---

## 品質保證、模糊測試與實機 E2E

Dive Makeup 結合了 Go 原生模糊測試、協議黃金契約樣本（`tests/fixtures/protocol_fixtures.jsonl`）、**S01–S32** 對抗安全矩陣、防漏跑視覺清單門禁與真實桌面作業系統 E2E 自動化驗證：

```bash
make fuzz FUZZ_TIME=10s
make bench
make visual-offline
```

實機桌面級自動化驗收詳情請參見 **[`qa/README.md`](qa/README.md)**。

---

## 架構決策與合規文件

Dive Makeup 為 **100% 潔淨室（Clean-Room）** Apache-2.0 開源實作，不含任何 AGPL、GPL、未授權或閉源商業程式碼及素材。

- [Glacier 陶瓷與液態玻璃介面設計規範](docs/DESIGN.md)
- [產品演進路線圖 Roadmap](docs/ROADMAP.md)
- [ADR-0001：架構基線](docs/adr/0001-architecture-baseline.md)
- [ADR-0002：M1 唯讀隔離邊界](docs/adr/0002-m1-readonly-boundaries.md)
- [ADR-0003：M1.5 受控執行與 SafetyBroker](docs/adr/0003-m15-controlled-execution.md)
- [ADR-0004：統一多程序啟動器與唯讀 RoleUI IPC](docs/adr/0004-unified-launcher-roleui-ipc.md)
- [ADR-0005：M1.5 可選輔助功能定位邊界](docs/adr/0005-m15-optional-accessibility-boundaries.md)
- [ADR-0006：可選 CLI 訂閱橋接信任邊界](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- [Clean-Room 來源與合規聲明](docs/CLEANROOM.md)
- [開源程式碼簽章政策（Apple 公證與 SignPath Foundation）](docs/CODE_SIGNING_POLICY.md)
- [Microsoft Store 7.20 合規揭露草案](docs/compliance/ms-store-7.20-draft.md)
- [Apache-2.0 開源授權](LICENSE)

> **商標與獨立性聲明**：*Skydive* 與 *ChatGPT* 為 OpenAI 旗下產品/商標。**Dive Makeup** 是一款獨立研發、100% 潔淨室 Apache-2.0 開源的 Skydive 替代專案，與 OpenAI 無任何隸屬、贊助或背書關係。
