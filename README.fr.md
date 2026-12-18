<div align="center">

<p>
  <a href="./README.md">English</a> · <a href="./README.zh-CN.md">简体中文</a> · <a href="./README.zh-TW.md">繁體中文</a> · <a href="./README.ja.md">日本語</a> · <a href="./README.ko.md">한국어</a> · <a href="./README.de.md">Deutsch</a> · <a href="./README.es.md">Español</a> · <strong>Français</strong>
</p>

<p>
  <img src="./docs/assets/readme/en/hero.svg" width="100%" alt="Dive Makeup — Alternative open-source multiplateforme à Skydive, tuteur visuel de bureau en temps réel et compagnon AI Computer Use contrôlable en 100 % Go et MyGo Native GPU" />
</p>

<p>
  <strong>Alternative open-source et multiplateforme à Skydive</strong> — un tuteur visuel de bureau en temps réel et compagnon AI Computer Use maîtrisable, conçu 100 % en Go pur + MyGo Native GPU pour macOS 14+, Windows 10/11 et Linux (Wayland &amp; X11).
</p>

<p>
  <a href="https://dive.makeup"><img src="https://img.shields.io/badge/Website-dive.makeup-2563EB?style=flat&labelColor=E8F3FF" alt="Site web dive.makeup" /></a>
  <a href="https://github.com/web-casa/divemakeup/releases"><img src="https://img.shields.io/github/v/release/web-casa/divemakeup?style=flat&label=Release&labelColor=E8F3FF&color=2563EB" alt="Dernière version" /></a>
  <a href="https://github.com/web-casa/divemakeup/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/web-casa/divemakeup/ci.yml?branch=main&style=flat&label=CI&labelColor=E8F3FF&color=059669" alt="Statut CI" /></a>
  <a href="./go.mod"><img src="https://img.shields.io/badge/Go-1.27.5%20%C2%B7%20CGO%3D0-0284C7?style=flat&labelColor=E8F3FF" alt="Go 1.27.5 CGO=0" /></a>
  <a href="./docs/adr/0002-m1-readonly-boundaries.md"><img src="https://img.shields.io/badge/Mode%20par%20d%C3%A9faut-M1%20Lecture%20seule-059669?style=flat&labelColor=ECFDF5" alt="M1 Lecture seule" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/License-Apache--2.0-4F46E5?style=flat&labelColor=EEF2FF" alt="Licence Apache-2.0" /></a>
</p>

<p>
  <a href="#vous-cherchez-une-alternative-open-source-à-skydive">Alternative à Skydive</a> ·
  <a href="#captures-décran">Captures</a> ·
  <a href="#nouveautés-de-la-v051">Nouveautés v0.5.1</a> ·
  <a href="#téléchargements-et-plateformes-prises-en-charge">Téléchargements</a> ·
  <a href="#démarrage-rapide">Démarrage rapide</a> ·
  <a href="#architecture-et-isolation">Architecture</a> ·
  <a href="#qa-fuzzing-et-e2e-sur-os-réel">QA &amp; Vérification</a> ·
  <a href="#dossiers-de-conception-et-conformité">Conformité</a>
</p>

</div>

---

## Vous cherchez une alternative open-source à Skydive ?

Si vous appréciez l'annotation d'écran en direct et le guidage vocal initiés par **OpenAI Skydive**, mais que vous avez besoin de **Windows 10/11 et Linux**, de la **compatibilité macOS 14+**, d'une **auditabilité open-source totale** ou de **vos propres clés API (BYOK) et d'un tutorat local à 0 €**, **Dive Makeup** a été conçu from scratch en clean-room exactement pour cela :

| Dimension | OpenAI Skydive (Propriétaire) | Dive Makeup v0.5.1 (Alternative Open-Source) |
| :--- | :--- | :--- |
| **Systèmes supportés** | macOS 26+ uniquement au lancement | **macOS 14+ (`arm64`/`amd64`)**, **Windows 10/11 (`amd64`/`arm64`)**, **Linux Wayland &amp; X11 (`amd64`/`arm64`)** |
| **Licence &amp; Runtime** | Compagnon fermé intégré à ChatGPT | **100 % Clean-Room Apache-2.0** Go pur + MyGo `v1.0.0-beta.14` Native GPU (~30 Mo RSS, zéro Electron/WebView) |
| **Modèles &amp; Coûts** | Verrouillé sur ChatGPT Pro / Business Premium | **Studio de modèles Master-Detail + moteur LLM local embarqué** — Temps réel (Qwen Omni, Gemini Live, OpenAI `gpt-realtime-2.1`, Custom), Décision L1, Grounding L2 (AX/UIA + SoM + VLM), Planificateur L3, `llama-server` intégré &amp; guide d'offres gratuites |
| **Permissions par défaut** | Automatisation bureau à privilèges élevés | **M1 Lecture seule par défaut** (aucun paquet d'écriture OS lié ; écriture M1.5 sur activation explicite ; matrice de sécurité **S01–S32**) |
| **Interopérabilité Agent** | Runtime fermé | **MCP 2.0 (`stdio` + HTTP/SSE local)** avec garde Observe-First, arrêt préemptif `<15ms`, annulation LIFO `ActionJournal` et SQLite WAL VFS |

---

## Captures d'écran

Toutes les captures ci-dessous proviennent directement de Dive Makeup exécuté nativement sur macOS 14 Sonoma (2× Retina CoreText) et Windows 11 24H2 (Direct3D 11).

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/macos-real-desktop.png" width="100%" alt="LiveBar flottante Dive Makeup sur bureau macOS 14 Sonoma réel" />
      <br /><sub><strong>macOS 14 Sonoma réel (2× Retina)</strong> — Barre de menus native + LiveBar flottante protégée contre les clics</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/en/windows-real-desktop.png" width="100%" alt="Dive Makeup LiveBar et Onboarding sur bureau Windows 11 24H2 réel" />
      <br /><sub><strong>Windows 11 24H2 réel (D3D11)</strong> — LiveBar flottante + Onboarding à permissions minimales</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/control-center-models.png" width="100%" alt="Centre de contrôle des modèles et profils" />
      <br /><sub><strong>Studio Modèles Master-Detail (Modèle principal)</strong> — Qwen3.8 Omni, Gemini 4 Live, OpenAI Realtime, Doubao-Seed-Realtime-1.0 et Responses API</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/control-center-decision.png" width="100%" alt="Routage des rôles L1, L2 et L3" />
      <br /><sub><strong>Routage par rôle (L1 / L2 / L3)</strong> — Attribution indépendante pour Décision, Grounding visuel, Planificateur &amp; Voix</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/control-center-local-engine.png" width="100%" alt="Moteur LLM local intégré Dive Makeup (llama-server + Qwen3-VL / Ollama)" />
      <br /><sub><strong>Moteur LLM local intégré</strong> — <code>llama-server</code> géré (Thin et Bundled) + détection auto Ollama / LM Studio</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/onboarding-practice.png" width="100%" alt="Bacs à sable hors-ligne intégrés Dive Makeup" />
      <br /><sub><strong>3 bacs à sable hors-ligne intégrés</strong> — Testez immédiatement le guidage visuel sans clé API</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/control-center-grounding.png" width="100%" alt="Coffre-fort de clés API dans le trousseau système" />
      <br /><sub><strong>Coffre-fort de clés API</strong> — Stockage unifié dans le trousseau OS avec tests de connexion par fournisseur</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/control-center-permissions.png" width="100%" alt="Cartes de permissions multi-écrans" />
      <br /><sub><strong>Écran &amp; Permissions</strong> — Autorisation explicite écran par écran via des cartes visuelles</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/isolated-approval.png" width="100%" alt="Fenêtre d'approbation isolée M1.5" />
      <br /><sub><strong>Approbation isolée M1.5</strong> — Processus OS distinct, lecture jusqu'en bas + clic souris armé 350ms</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/replay-timeline.png" width="100%" alt="Chronologie Replay GPU native" />
      <br /><sub><strong>Chronologie Replay GPU native</strong> — Relecture d'audit expurgée étape par étape avec projection des annotations</sub>
    </td>
  </tr>
</table>

<details>
<summary><strong>Plus d'écrans 2× Retina (Accueil et garde-fous de confidentialité)</strong></summary>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/onboarding-welcome.png" width="100%" alt="Assistant de bienvenue Dive Makeup" />
      <br /><sub><strong>Onboarding sans friction</strong> — Présentation M1 lecture seule &amp; accès immédiat aux bacs à sable hors ligne</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/fr/control-center-privacy.png" width="100%" alt="Garde-fous de confidentialité et de budget" />
      <br /><sub><strong>Confidentialité &amp; Budget</strong> — Pause automatique sur gestionnaires de mots de passe, Private Mode &amp; plafonds</sub>
    </td>
  </tr>
</table>

</details>

---

## Nouveautés de la v0.5.1

`v0.5.1` enrichit le **Studio de modèles Master-Detail** et le **moteur LLM local embarqué** (Thin & Bundled) de la `v0.5.0` avec **Doubao-Seed-Realtime-1.0** natif, **OpenAI `/v1/responses` (`store: false`)**, le durcissement focus OS / WASAPI et un **moteur Voice UX full-duplex 100 % Go** :

| Pilier | Apports v0.5.0 – v0.5.1 |
| :--- | :--- |
| **Doubao Realtime & Responses API** | Fournisseur natif **`Doubao-Seed-Realtime-1.0`** JSON V3 (isolation stricte des clés Volcengine Ark + signaux de coupure micro) et support complet **OpenAI `/v1/responses`** (`store: false`). |
| **Moteur Voice UX Full-Duplex** | `MicArbiter` unifié + capture Hands-Free, veille 2 niveaux (veille douce 60s + Pre-roll 400ms / déconnexion 10m), `CorrelatedEchoFilter` opt-in, `TurnJudge` 4 états, `SessionLedger` zéro texte libre + `PoliteScheduler` et `--replay-turns` hors ligne. |
| **Studio Master-Detail** | Distinction claire entre modèle principal requis et rôles optionnels (L1 / L2 / L3 / Voix / Local / Clés), saisie de modèle personnalisé partout et guide intégré des offres gratuites. |
| **Moteur LLM local embarqué** | Cycle de vie géré de `llama-server` avec jeton `0600` lié au port et reaper pipe-EOF sur macOS ; proposé en édition **Thin** (légère) ou **Bundled** (modèle local préintégré). |
| **Clés persistantes &amp; finition OS** | Persistance fiable des clés API au redémarrage, grounder L2 VLM compatible OpenAI, captures d'écran autorisées par défaut sur macOS (mode furtif optionnel) et icônes natives sur Windows. |
| **Défense en profondeur (S01–S32)** | Plancher strict **`window_close`**, canonisation unique des raccourcis côté Broker, vérification de stabilité `VerifyTargetPatchStable` (`<=150ms`) et zone morte optionnelle de micro-mouvements (`<=24px`). |
| **8 langues natives** | Interface complète en 8 langues dont le français avec suivi automatique de la langue système et `ui.ShortcutRecorder` natif. |
| **Politique de signature open-source** | **[Politique de signature de code](docs/CODE_SIGNING_POLICY.md)** publiée ; les releases macOS sont signées Apple Developer ID et notarisées. |

---

## Fonctionnement

<p align="center">
  <img src="./docs/assets/readme/en/workflow.svg" width="100%" alt="Flux sécurisé en quatre étapes : Observer en privé, Guider visuellement, Approuver les écritures, Reprendre la main à tout moment" />
</p>

- **Zéro auto-pollution** : Exclut nativement sa LiveBar et ses calques d'annotation via `SCContentFilter` (macOS), `WDA_EXCLUDEFROMCAPTURE` (Windows) et Portal/X11 (Linux), avec détection automatique d'auto-pollution.
- **Garde-fous de confidentialité** : Mise en pause ou masquage automatique dès qu'un gestionnaire de mots de passe, une fenêtre d'authentification, un champ SecureInput, l'écran verrouillé ou un terminal protégé prend le focus ; **Private Mode** verrouille la capture sur un seul PID autorisé.
- **Bacs à sable hors ligne &amp; Replay GPU** : 3 espaces d'entraînement sans clé API ni réseau et lecture GPU native.

---

## Téléchargements et plateformes prises en charge

Téléchargez les paquets précompilés (Thin et Bundled) sur **[GitHub Releases](https://github.com/web-casa/divemakeup/releases)** :

| Plateforme | Architectures | Paquets | Statut |
| :--- | :--- | :--- | :--- |
| **macOS 14+** | `arm64`, `amd64` | `.dmg`, `.app.tar.gz` | **100 % natif** — ScreenCaptureKit, CoreGraphics, AudioCapture, CGEventTap, AX optionnel ; signature Developer ID &amp; notarisation Apple |
| **Windows 10/11** | `amd64`, `arm64` | `.msix`, `-portable.zip` | **100 % natif** — DXGI Desktop Duplication, tone-mapping HDR LUT, exclusion `WDA`, `SendInput`, Win32 UIA &amp; hooks bas niveau |
| **Linux (Wayland &amp; X11)** | `amd64`, `arm64` | `.deb`, `.rpm`, `.tar.gz` | **Support officiel M4** — UI MyGo GTK4/Vulkan, XDG Desktop Portal / PipeWire &amp; X11, géométrie wlroots 8 transformations, IPC `SO_PEERCRED`, MCP 2.0 |

---

## Démarrage rapide

### 1. Compiler et lancer localement

Nécessite **Go 1.27.5** (`GOTOOLCHAIN=local`). Lancez toujours via `dive-launcher` (mode M1 lecture seule par défaut) :

```bash
go build -o bin/ ./cmd/...
./bin/dive-launcher --lang fr
```

### 2. Diagnostics, benchmarks, évaluation hors ligne &amp; MCP

```bash
./bin/dive-launcher --doctor --json
./bin/dive-launcher --bench --json
./bin/dive-launcher --eval
./bin/dive-launcher --print-mcp-config
```

<details>
<summary><strong>Portes développeur, audit de licences &amp; packaging local</strong></summary>

```bash
./scripts/check_gates.sh
./scripts/check_third_party_licenses.sh
VERSION=0.5.1 ARCH=arm64 ./scripts/package_macos.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_windows.sh
VERSION=0.5.1 ARCH=amd64 ./scripts/package_linux.sh
```

</details>

---

## Architecture et isolation

Dive Makeup sépare strictement son interface GPU MyGo d'un **cœur Go pur Zero-MyGo** (`CGO_ENABLED=0` sur les 6 cibles : `darwin/windows/linux` × `amd64/arm64`).

<p align="center">
  <img src="./docs/assets/readme/en/architecture.svg" width="100%" alt="Architecture multi-processus de défense en profondeur Dive Makeup" />
</p>

| Binaire | Responsabilité | Porte d'isolation |
| :--- | :--- | :--- |
| `cmd/dive-launcher` | Point d'entrée unifié, orchestrateur de modes, moteur LLM local et diagnostics | Zero-MyGo (Gate 1), aucun Broker/Executor/Store/SQLite (Gate 2e) |
| `cmd/dive` | UI GPU native lecture seule, Onboarding, Studio modèles, LiveBar, Tableau blanc, Replay | Liste blanche ADR-0002/0004, AST Gates 2b–2d, zéro écriture/IPC direct |
| `cmd/dive-broker` | Unique `SafetyBroker`, IPC AF_UNIX vérifié OS + HMAC-SHA256, exécuteur OS, SQLite WAL | Zero-MyGo (Gate 1), moniteur de reprise fail-closed |
| `cmd/dive-approval` | Fenêtre d'approbation isolée minimale (lecture complète + clic souris armé 350ms) | Aucun DSL/UI/`uiclient`/Broker/Executor/Store (Gate 3) |
| `cmd/dive-supervisor` | Chien de garde du Broker et libération d'urgence `InputLedger` des touches/boutons | Zero-MyGo (Gate 1) |
| `cmd/dive-runtime` | Double moteur de proposition (Temps réel + Planificateur classique, L0–L3, AX/SoM/VLM) | Zero-MyGo (Gate 1), aucun Broker/Executor/Store (Gate 2e) |
| `cmd/dive-mcp` | Serveur officiel Go MCP SDK (`stdio` + HTTP/SSE local) avec Observe-First et arrêt `<15ms` | Zero-MyGo (Gate 1), stdout JSON-RPC pur |

---

## QA, Fuzzing et E2E sur OS réel

```bash
make fuzz FUZZ_TIME=10s
make bench
make visual-offline
```

Pour la vérification automatisée sur bureaux réels, consultez **[`qa/README.md`](qa/README.md)**.

---

## Dossiers de conception et conformité

Dive Makeup est une implémentation **100 % Clean-Room Apache-2.0**, sans aucun code ni actif AGPL, GPL, non licencié ou propriétaire.

- [Spécification de design Glacier Ceramic &amp; Liquid Glass](docs/DESIGN.md)
- [Feuille de route produit](docs/ROADMAP.md)
- [ADR-0001 : Architecture de référence](docs/adr/0001-architecture-baseline.md)
- [ADR-0002 : Frontières lecture seule M1](docs/adr/0002-m1-readonly-boundaries.md)
- [ADR-0003 : Exécution contrôlée M1.5 &amp; SafetyBroker](docs/adr/0003-m15-controlled-execution.md)
- [ADR-0004 : Lanceur unifié &amp; IPC RoleUI](docs/adr/0004-unified-launcher-roleui-ipc.md)
- [ADR-0005 : Frontières d'accessibilité optionnelles M1.5](docs/adr/0005-m15-optional-accessibility-boundaries.md)
- [ADR-0006 : Frontière de confiance du pont CLI opt-in](docs/adr/0006-cli-subscription-bridge-trust-boundary.md)
- [Provenance Clean-Room &amp; conformité](docs/CLEANROOM.md)
- [Politique de signature de code](docs/CODE_SIGNING_POLICY.md)
- [Brouillon de divulgation Microsoft Store 7.20](docs/compliance/ms-store-7.20-draft.md)
- [Licence Apache-2.0](LICENSE)

> **Avis de marques et d'indépendance** : *Skydive* et *ChatGPT* sont des produits/marques déposées d'OpenAI. **Dive Makeup** est une alternative open-source indépendante Apache-2.0 clean-room à Skydive et n'est ni affiliée, ni sponsorisée, ni approuvée par OpenAI.
