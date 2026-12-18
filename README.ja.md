<div align="center">

<p>
  <a href="./README.md">English</a> · <a href="./README.zh-CN.md">简体中文</a> · <a href="./README.zh-TW.md">繁體中文</a> · <strong>日本語</strong> · <a href="./README.ko.md">한국어</a> · <a href="./README.de.md">Deutsch</a> · <a href="./README.es.md">Español</a> · <a href="./README.fr.md">Français</a>
</p>

<p>
  <img src="./docs/assets/readme/en/hero.svg" width="100%" alt="Dive Makeup — オープンソース・クロスプラットフォームの Skydive 代替アプリ、100% Go + MyGo ネイティブ GPU リアルタイム視覚デスクトップチューター & 制御可能な AI Computer Use コンパニオン" />
</p>

<p>
  <strong>オープンソース・クロスプラットフォームの Skydive 代替（Skydive Alternative）</strong> — 100% 純 Go + MyGo ネイティブ GPU で構築されたリアルタイム画面案内チューター兼制御可能な AI Computer Use コンパニオン。macOS 14+、Windows 10/11、Linux（Wayland &amp; X11）にネイティブ対応。
</p>

<p>
  <a href="https://dive.makeup"><img src="https://img.shields.io/badge/Website-dive.makeup-2563EB?style=flat&labelColor=E8F3FF" alt="公式サイト dive.makeup" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat&label=Release&labelColor=E8F3FF&color=2563EB" alt="最新リリース" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat&label=CI&labelColor=E8F3FF&color=059669" alt="CI ステータス" /></a>
  <a href="./go.mod"><img src="https://img.shields.io/badge/Go-1.27.5%20%C2%B7%20CGO%3D0-0284C7?style=flat&labelColor=E8F3FF" alt="Go 1.27.5 CGO=0" /></a>
  <a href="./docs/adr/0002-m1-readonly-boundaries.md"><img src="https://img.shields.io/badge/Default%20Mode-M1%20Read--Only-059669?style=flat&labelColor=ECFDF5" alt="デフォルト M1 読み取り専用" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/License-Apache--2.0-4F46E5?style=flat&labelColor=EEF2FF" alt="Apache-2.0 ライセンス" /></a>
</p>

<p>
  <a href="#オープンソースの-skydive-代替をお探しですか">Skydive 比較</a> ·
  <a href="#スクリーンショット">スクリーンショット</a> ·
  <a href="#v051-の主な新機能">v0.5.1 新機能</a> ·
  <a href="#ダウンロードと対応プラットフォーム">ダウンロード</a> ·
  <a href="#クイックスタート">クイックスタート</a> ·
  <a href="#マルチプロセス多層隔離アーキテクチャ">アーキテクチャ</a> ·
  <a href="#qaファジング実機-e2e">QA・検証</a> ·
  <a href="#設計記録とコンプライアンス">コンプライアンス</a>
</p>

</div>

---

## オープンソースの Skydive 代替をお探しですか？

**OpenAI Skydive** が切り開いたリアルタイム画面注釈と音声デスクトップ案内ワークフローが気に入っているものの、**Windows 10/11 や Linux 対応**、**macOS 14+ 互換性**、**完全なオープンソース監査性**、あるいは **BYOK（自分の API キー持ち込み）や内蔵ローカルモデルによる $0 指導** を求める方のために、**Dive Makeup** はゼロからクリーンルーム設計で開発されました。

| 比較項目 | OpenAI Skydive（プロプライエタリ） | Dive Makeup v0.5.1（オープンソース代替） |
| :--- | :--- | :--- |
| **対応 OS** | ローンチ時は macOS 26+ 限定 | **macOS 14+ (`arm64`/`amd64`)**、**Windows 10/11 (`amd64`/`arm64`)**、**Linux Wayland &amp; X11 (`amd64`/`arm64`)** |
| **ライセンス・基盤** | ChatGPT 付属のクローズドクライアント | **100% クリーンルーム Apache-2.0** 純 Go + MyGo `v1.0.0-beta.14` ネイティブ GPU（約 30 MB RSS、Electron/WebView 不使用） |
| **モデルとコスト** | ChatGPT Pro / Business Premium 固定 | **2 ペイン Master-Detail モデルスタジオ + 内蔵ローカル LLM** — リアルタイム（Qwen Omni / Gemini Live / OpenAI `gpt-realtime-2.1` / Custom）、L1 判断、L2 視覚グラウンディング（AX/UIA + SoM + VLM）、L3 プランナー、内蔵 `llama-server`・無料枠ガイド |
| **デフォルト権限** | 高権限デスクトップ操作 | **M1 デフォルト読み取り専用**（OS 書き込み依存ゼロでコンパイル、M1.5 書き込みは明示承認制、**S01–S32** 敵対的セキュリティマトリクス） |
| **エージェント連携** | クローズドランタイム | **MCP 2.0（`stdio` + ローカル HTTP/SSE）**、Observe-First ガード、`<15ms` 割り込み停止、LIFO `ActionJournal` 取り消し、SQLite WAL VFS |

---

## スクリーンショット

以下のスクリーンショットはすべて、実機の macOS 14 Sonoma（2× Retina CoreText）および Windows 11 24H2（Direct3D 11）上で動作する Dive Makeup から直接取得したものです。

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/macos-real-desktop.png" width="100%" alt="macOS 14 Sonoma 実機デスクトップ上の Dive Makeup LiveBar" />
      <br /><sub><strong>実機 macOS 14 Sonoma (2× Retina)</strong> — ネイティブメニューバー + クリック透過 LiveBar</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/windows-real-desktop.png" width="100%" alt="Windows 11 24H2 実機デスクトップ上の Dive Makeup" />
      <br /><sub><strong>実機 Windows 11 24H2 (D3D11)</strong> — フローティング LiveBar + 最小権限オンボーディング</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/control-center-models.png" width="100%" alt="Dive Makeup モデルとキー設定画面" />
      <br /><sub><strong>2 ペインモデルスタジオ（必須メインモデル）</strong> — Qwen3.8 Omni・Gemini 4 Live・OpenAI Realtime・Doubao-Seed-Realtime-1.0・Responses API</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/control-center-decision.png" width="100%" alt="L1/L2/L3 ロールルーティング設定画面" />
      <br /><sub><strong>ロールルーティング (L1 / L2 / L3)</strong> — 判断・視覚位置特定・詳細計画・音声を個別に設定</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/control-center-local-engine.png" width="100%" alt="Dive Makeup 内蔵ローカル LLM エンジン（llama-server + Qwen3-VL / Ollama）" />
      <br /><sub><strong>内蔵ローカル LLM エンジン</strong> — マネージド <code>llama-server</code>（Thin / Bundled）＋ Ollama / LM Studio 自動検出</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/onboarding-practice.png" width="100%" alt="Dive Makeup オフライン練習サンドボックス" />
      <br /><sub><strong>3 つのオフライン練習サンドボックス</strong> — API キー不要ですぐに画面マーキングを体験</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/control-center-grounding.png" width="100%" alt="OS キーチェーン連携 API キー保管庫" />
      <br /><sub><strong>API キー保管庫</strong> — OS キーチェーン統合管理 + プロバイダー別接続テスト</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/control-center-permissions.png" width="100%" alt="マルチディスプレイ権限管理画面" />
      <br /><sub><strong>画面と権限管理</strong> — ディスプレイ単位の視覚的許可で未許可画面のキャプチャを防止</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/isolated-approval.png" width="100%" alt="M1.5 独立プロセス承認ウィンドウ" />
      <br /><sub><strong>M1.5 独立承認ウィンドウ</strong> — 別プロセス起動・末尾閲覧必須 + 350ms アーム済みマウス操作のみ許可</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/replay-timeline.png" width="100%" alt="ネイティブ GPU リプレイタイムライン" />
      <br /><sub><strong>ネイティブ GPU リプレイタイムライン</strong> — マスク済み監査ステップのオーバーレイ同期再生</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>その他の 2× Retina 画面（オンボーディング＆プライバシー防御）</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/onboarding-welcome.png" width="100%" alt="Dive Makeup オンボーディング画面" />
      <br /><sub><strong>スムーズな初回ガイド</strong> — M1 読み取り専用チューター案内＆キー不要オフラインサンドボックス</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/ja/control-center-privacy.png" width="100%" alt="プライバシーと予算ガードレール" />
      <br /><sub><strong>プライバシー＆予算ガードレール</strong> — パスワード管理アプリ自動一時停止・Private Mode・日次上限</sub>
    </td>
  </tr>
</table>

</details>

---

## v0.5.1 の主な新機能

`v0.5.1` は `v0.5.0` の **2 ペイン Master-Detail モデルスタジオ** と **内蔵ローカル LLM エンジン**（Thin / Bundled）に加え、ネイティブ **Doubao-Seed-Realtime-1.0**、**OpenAI `/v1/responses`（`store: false` 強制）**、OS フォーカス／WASAPI 復帰強化、および 5 つの純 Go **Voice UX 全二重エンジン** を統合しました：

| 柱 | v0.5.0 – v0.5.1 の実装内容 |
| :--- | :--- |
| **Doubao リアルタイム & Responses API** | **`Doubao-Seed-Realtime-1.0`** JSON V3 ネイティブ対応（Volcengine Ark との厳格なキー分離・無音ミュート通知付き）および **OpenAI `/v1/responses`**（`store: false`）全経路対応。 |
| **純 Go Voice UX 全二重エンジン** | 統合 `MicArbiter` + Hands-Free 連続録音、2 段階アイドル節電（60 秒ソフトスリープ + 400ms Pre-roll 復帰／10 分ハード切断）、実験的 `CorrelatedEchoFilter`、4 状態 `TurnJudge`、自由テキストゼロの `SessionLedger` + `PoliteScheduler`、オフライン `--replay-turns` を搭載。 |
| **Master-Detail モデルスタジオ** | 左サイドバーで「必須メインモデル」と「任意拡張ロール（L1 / L2 / L3 / 音声 / ローカル / キー庫）」を明確分離。全ロールでカスタムモデル名入力と下書き接続テストに対応し、無料モデル枠ガイドへの導線も搭載。 |
| **内蔵ローカル LLM エンジン（ゼロキー）** | 管理型 `llama-server` ライフサイクル管理、ポート紐付け `0600` トークン認証、macOS パイプ EOF 親プロセス監視リーパーを搭載。軽量な **Thin 版** と即利用可能な **Bundled 版** の 2 形態で配布。 |
| **認証情報永続化と OS 品質向上** | API キー保存時の再起動消失を解消し、OpenAI 互換 L2 VLM グラウンダーを追加。macOS ウィンドウはデフォルトでスクリーンショット可能（任意のステルス保護切替対応）、Windows 全 GUI バイナリにネイティブマルチサイズアイコンを埋め込み。 |
| **多層防御セキュリティ (S01–S32)** | バイパス不能な **`window_close` ハードフロア**、信頼境界でのホットキー正規化、`<=150ms` 安定性検証 `VerifyTargetPatchStable`、任意の `<=24px` マウス微揺れデッドゾーンを標準装備。 |
| **8 言語ネイティブ UI** | 日本語を含む 8 言語に対応し OS 言語に自動追従。ネイティブ `ui.ShortcutRecorder` とオプトイン型の更新確認も内蔵。 |
| **オープンソース署名ポリシー** | **[コード署名ポリシー（CODE_SIGNING_POLICY.md）](docs/CODE_SIGNING_POLICY.md)** を公開。macOS リリースでは Apple Developer ID 署名と公証を自動適用。 |

---

## 動作フロー

<p align="center">
  <img src="./docs/assets/readme/en/workflow.svg" width="100%" alt="プライバシー保護下の観察、視覚的案内、分離承認、いつでも即座に人間が引き継ぎ可能な 4 ステップワークフロー" />
</p>

- **自己汚染ゼロ**：macOS `SCContentFilter`、Windows `WDA_EXCLUDEFROMCAPTURE`、Linux Portal/X11 により自身の LiveBar や注釈オーバーレイをキャプチャ対象から除外し、自動自己汚染検出を併用。
- **プライバシーハードフロア**：パスワードマネージャー、OS 認証ダイアログ、SecureInput 入力欄、ロック画面、保護ターミナルにフォーカスが移ると自動一時停止・マスク。単一 PID 限定の **Private Mode** も搭載。
- **内蔵オフラインサンドボックス＆リプレイ**：API キー・ネットワーク不要で 3 種の練習ワークスペースとネイティブ GPU リプレイタイムラインを試用可能。

---

## ダウンロードと対応プラットフォーム

ビルド済みインストーラーは **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)** からダウンロードできます（Thin 版 / Bundled 版を提供）。

| プラットフォーム | アーキテクチャ | 配布形式 | ステータス |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`, `.app.tar.gz` | **完全ネイティブ** — ScreenCaptureKit、CoreGraphics、AudioCapture、CGEventTap、任意 AX 位置特定；Apple Developer ID 署名＆公証済み |
| **Windows 10/11** | `amd64`, `arm64` | `.msix`, `-portable.zip` | **完全ネイティブ** — DXGI Desktop Duplication、HDR LUT トーンマッピング、`WDA` 除外、`SendInput`、Win32 UIA、低レベル入力フック |
| **Linux (Wayland &amp; X11)** | `amd64`, `arm64` | `.deb`, `.rpm`, `.tar.gz` | **M4 正式サポート** — MyGo GTK4/Vulkan UI、XDG Desktop Portal / PipeWire &amp; X11、wlroots 8 変換幾何、`SO_PEERCRED` IPC、MCP 2.0 |

---

## クイックスタート

### 1. ローカルビルドと起動

必要環境：**Go 1.27.5**（`GOTOOLCHAIN=local`）。常に統合エントリポイント `dive-launcher` から起動してください（デフォルトは安全な M1 読み取り専用モード）。

```bash
# 全 7 バイナリをビルド
go build -o bin/ ./cmd/...

# Dive Makeup を起動（日本語 UI で開始）
./bin/dive-launcher --lang ja
```

### 2. 診断・ベンチマーク・オフライン評価・MCP 設定

```bash
# 完全読み取り専用のヘルスチェック（通信ゼロ・秘密情報出力ゼロ）
./bin/dive-launcher --doctor --json

# 内蔵マイクロベンチマーク（DSL パース p95、描画誤差、停止率）
./bin/dive-launcher --bench --json

# ネットワーク不要の決定論的評価スイート
./bin/dive-launcher --eval

# Claude Desktop / Cursor / Codex 用の MCP stdio 設定 JSON を出力
./bin/dive-launcher --print-mcp-config
```

<details>
<summary><strong>開発者ゲート・ライセンス監査・ローカルパッケージング</strong></summary>

```bash
./scripts/check_gates.sh
./scripts/check_third_party_licenses.sh
VERSION=0.5.1 ARCH=arm64 ./scripts/package_macos.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_windows.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_linux.sh
```

</details>

---

## マルチプロセス多層隔離アーキテクチャ

Dive Makeup は MyGo ネイティブ GPU 界面と **Zero-MyGo 純 Go コア** を厳格に分離しています（全 6 ターゲット `darwin/windows/linux` × `amd64/arm64` で `CGO_ENABLED=0` ビルド）。

<p align="center">
  <img src="./docs/assets/readme/en/architecture.svg" width="100%" alt="Dive Makeup マルチプロセス多層防御隔離アーキテクチャ" />
</p>

| バイナリ | 役割 | ハード隔離ゲート |
| :--- | :--- | :--- |
| `cmd/dive-launcher` | 統合起動エントリポイント、モード統括、ローカル LLM 管理、`--doctor`/`--bench`/`--eval`/`--mcp-stdio` | Zero-MyGo (Gate 1)、Broker/Executor/Store/SQLite 非リンク (Gate 2e) |
| `cmd/dive` | ネイティブ GPU 読み取り専用 UI、オンボーディング、モデル管理、LiveBar、ホワイトボード、リプレイ | ADR-0002/0004 許可リスト、AST Gates 2b–2d、書き込み・直接 IPC ゼロ |
| `cmd/dive-broker` | 単一 `SafetyBroker`、OS ピア認証 + HMAC-SHA256 IPC、OS 実行器、`ActionJournal`、SQLite WAL | Zero-MyGo (Gate 1)、Fail-Closed テイクオーバー監視＆対象検証 |
| `cmd/dive-approval` | 最小構成の独立承認ウィンドウ（末尾閲覧 + 350ms アーム済みマウス押下・解放のみ許可） | DSL/UI/`uiclient`/Broker/Executor/Store 完全非リンク (Gate 3) |
| `cmd/dive-supervisor` | Broker 監視＆クラッシュ時の `InputLedger` キー/ボタン強制解放 | Zero-MyGo (Gate 1) |
| `cmd/dive-runtime` | デュアルエンジン提案器（Realtime + Classic プランナー、L0–L3 判断、AX/SoM/VLM グラウンディング） | Zero-MyGo (Gate 1)、Broker/Executor/Store 非リンク (Gate 2e) |
| `cmd/dive-mcp` | 公式 Go MCP SDK（`stdio` + ローカル HTTP/SSE）サーバー、Observe-First ガード＆`<15ms` 停止 | Zero-MyGo (Gate 1)、stdout 純粋 JSON-RPC |

---

## QA・ファジング・実機 E2E

```bash
make fuzz FUZZ_TIME=10s
make bench
make visual-offline
```

実機 OS での自動化検証（Windows 11 `pywinauto`、macOS `CGWindow`/`AXUIElement`、Ubuntu X11/Wayland、`@midscene/computer` 探索テスト）の詳細は **[`qa/README.md`](qa/README.md)** をご覧ください。

---

## 設計記録とコンプライアンス

Dive Makeup は AGPL・GPL・未許諾・プロプライエタリコードを一切含まない **100% クリーンルーム Apache-2.0** 実装です。

- [Glacier Ceramic &amp; Liquid Glass デザイン仕様](docs/DESIGN.md)
- [プロダクトロードマップ](docs/ROADMAP.md)
- [ADR-0001: アーキテクチャベースライン](docs/adr/0001-architecture-baseline.md)
- [ADR-0002: M1 読み取り専用境界](docs/adr/0002-m1-readonly-boundaries.md)
- [ADR-0003: M1.5 制御実行と SafetyBroker](docs/adr/0003-m15-controlled-execution.md)
- [ADR-0004: 統合マルチプロセスランチャーと RoleUI IPC](docs/adr/0004-unified-launcher-roleui-ipc.md)
- [ADR-0005: M1.5 任意アクセシビリティ境界](docs/adr/0005-m15-optional-accessibility-boundaries.md)
- [ADR-0006: オプトイン CLI サブスクリプションブリッジ信頼境界](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- [Clean-Room 由来とコンプライアンス](docs/CLEANROOM.md)
- [コード署名ポリシー](docs/CODE_SIGNING_POLICY.md)
- [Microsoft Store 7.20 開示ドラフト](docs/compliance/ms-store-7.20-draft.md)
- [Apache-2.0 ライセンス](LICENSE)

> **商標および独立性に関する注記**：*Skydive* および *ChatGPT* は OpenAI の製品・商標です。**Dive Makeup** は独立して開発されたクリーンルーム Apache-2.0 オープンソースの Skydive 代替プロジェクトであり、OpenAI との提携・協賛・承認関係はありません。
