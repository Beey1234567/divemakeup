package ui

// Full 8-language localization table for the v0.5.0 Master-Detail Models & Keys experience,
// Built-in Local Engine manager, Privacy Stealth toggle, and unsaved draft warnings.
// Strictly audited by TestNoCJKLeakInNonZHLocales so non-Chinese locales never leak CJK characters.

type locale8 struct {
	zh, tw, en, ja, de, ko, es, fr string
}

func (l locale8) pick(lang Language) string {
	switch lang {
	case LangZH:
		return l.zh
	case LangZHTW:
		return l.tw
	case LangJA:
		return l.ja
	case LangDE:
		return l.de
	case LangKO:
		return l.ko
	case LangES:
		return l.es
	case LangFR:
		return l.fr
	default:
		return l.en
	}
}

var v050Dict = map[string]locale8{
	"models_subtitle": {
		zh: "只需配置 1 个「必填」主模型即可使用；其余均为可选增强体验",
		tw: "只需設定 1 個「必填」主模型即可使用；其餘均為可選增強體驗",
		en: "Configure just 1 Required primary model to start; all others are optional enhancements",
		ja: "「必須」のメインモデルを1つ設定するだけで開始できます。その他は任意の拡張機能です",
		de: "Konfiguriere nur 1 erforderliches Primärmodell zum Start; alle weiteren sind optional",
		ko: "'필수' 기본 모델 1개만 설정하면 바로 시작할 수 있으며 나머지는 선택 확장 기능입니다",
		es: "Configura solo 1 modelo principal obligatorio para empezar; el resto son mejoras opcionales",
		fr: "Configurez un seul modèle principal requis pour commencer ; les autres sont des options",
	},
	"free_guide_btn": {
		zh: "免费模型清单 ↗", tw: "免費模型清單 ↗", en: "Free Models Guide ↗", ja: "無料モデル一覧 ↗",
		de: "Gratis-Modelle ↗", ko: "무료 모델 안내 ↗", es: "Modelos gratis ↗", fr: "Modèles gratuits ↗",
	},
	"sec_required": {
		zh: "必填 · 开始使用", tw: "必填 · 開始使用", en: "REQUIRED", ja: "必須 · 基本設定",
		de: "ERFORDERLICH", ko: "필수 · 시작하기", es: "OBLIGATORIO", fr: "REQUIS",
	},
	"sec_optional": {
		zh: "可选 · 增强体验", tw: "可選 · 增強體驗", en: "OPTIONAL ENHANCEMENTS", ja: "任意 · 体験を強化",
		de: "OPTIONALE ERWEITERUNGEN", ko: "선택 · 경험 향상", es: "MEJORAS OPCIONALES", fr: "OPTIONS AVANCÉES",
	},
	"sec_engine_keys": {
		zh: "本地引擎与密钥", tw: "本機引擎與金鑰", en: "LOCAL & KEYS", ja: "ローカル＆キー",
		de: "LOKAL & SCHLÜSSEL", ko: "로컬 엔진 및 키", es: "LOCAL Y CLAVES", fr: "LOCAL ET CLÉS",
	},
	"badge_required": {
		zh: "必填", tw: "必填", en: "Required", ja: "必須",
		de: "Erforderlich", ko: "필수", es: "Obligatorio", fr: "Requis",
	},
	"badge_optional": {
		zh: "可选增强", tw: "可選增強", en: "Optional", ja: "任意",
		de: "Optional", ko: "선택", es: "Opcional", fr: "Optionnel",
	},
	"badge_free": {
		zh: "免费额度", tw: "免費額度", en: "Free Tier", ja: "無料枠",
		de: "Gratis", ko: "무료 할당", es: "Gratis", fr: "Gratuit",
	},
	"rail_primary": {
		zh: "主交互模型", tw: "主互動模型", en: "Primary Model", ja: "メイン対話モデル",
		de: "Primärmodell", ko: "기본 대화 모델", es: "Modelo principal", fr: "Modèle principal",
	},
	"rail_decision": {
		zh: "快速决策路由 (L1)", tw: "快速決策路由 (L1)", en: "Decision (L1)", ja: "高速判定 (L1)",
		de: "Entscheidung (L1)", ko: "빠른 결정 (L1)", es: "Decisión (L1)", fr: "Décision (L1)",
	},
	"rail_planner": {
		zh: "复杂任务规划 (L3)", tw: "複雜任務規劃 (L3)", en: "Planner (L3)", ja: "タスク計画 (L3)",
		de: "Planer (L3)", ko: "작업 계획 (L3)", es: "Planificador (L3)", fr: "Planificateur (L3)",
	},
	"rail_grounding": {
		zh: "视觉元素定位 (L2)", tw: "視覺元素定位 (L2)", en: "Grounding (L2)", ja: "視覚特定 (L2)",
		de: "Ortung (L2)", ko: "시각 위치 (L2)", es: "Ubicación (L2)", fr: "Repérage (L2)",
	},
	"rail_speech": {
		zh: "独立语音 STT/TTS", tw: "獨立語音 STT/TTS", en: "Speech STT/TTS", ja: "独立音声 STT/TTS",
		de: "Sprache STT/TTS", ko: "독립 음성 STT/TTS", es: "Voz STT/TTS", fr: "Voix STT/TTS",
	},
	"rail_local_engine": {
		zh: "内置本地引擎", tw: "內建本機引擎", en: "Local Engine", ja: "内蔵ローカル",
		de: "Lokale Engine", ko: "내장 로컬 엔진", es: "Motor local", fr: "Moteur local",
	},
	"rail_key_vault": {
		zh: "服务商密钥库", tw: "服務商金鑰庫", en: "API Key Vault", ja: "API キー管理",
		de: "API-Schlüsseltresor", ko: "API 키 보관함", es: "Bóveda de claves", fr: "Coffre de clés API",
	},
	"rail_key_vault_sub": {
		zh: "集中管理与跨角色复用", tw: "集中管理與跨角色複用", en: "Centralized & auto-reused", ja: "一元管理と自動再利用",
		de: "Zentral & wiederverwendet", ko: "중앙 관리 및 자동 재사용", es: "Centralizado y reutilizable", fr: "Centralisé et réutilisé",
	},
	"primary_desc": {
		zh: "负责看屏、对话与教学引导（必填核心模型）；支持官方实时语音模型、任意自定义端点或本地模型。",
		tw: "負責看屏、對話與教學引導（必填核心模型）；支援官方即時語音模型、任意自訂端點或本機模型。",
		en: "Core required model for screen sight, voice, and guidance. Supports realtime providers, custom OpenAI/Anthropic endpoints, or local models.",
		ja: "画面認識・会話・ガイドを担う必須モデル。公式リアルタイム音声、任意のカスタムAPI、ローカルモデルに対応。",
		de: "Erforderliches Kernmodell für Bildschirm, Sprache und Anleitung. Unterstützt Echtzeit-, eigene API- und lokale Modelle.",
		ko: "화면 인식·대화·안내를 담당하는 필수 핵심 모델입니다. 실시간 모델, 커스텀 API, 로컬 모델을 모두 지원합니다.",
		es: "Modelo principal obligatorio para pantalla, voz y guía. Admite proveedores en tiempo real, APIs personalizadas o modelos locales.",
		fr: "Modèle principal requis pour l'écran, la voix et le guidage. Compatible temps réel, API personnalisées et modèles locaux.",
	},
	"decision_desc": {
		zh: "可选增强：敏感窗口始终由本地规则 <1ms 硬拦截；开启云端/本地 L1 可更准确判断用户意图与任务完成状态。",
		tw: "可選增強：敏感視窗始終由本機規則 <1ms 硬攔截；開啟雲端/本機 L1 可更準確判斷使用者意圖與任務完成狀態。",
		en: "Optional: sensitive windows are always hard-blocked locally (<1 ms). Enable L1 for smarter intent and completion checks.",
		ja: "任意拡張：機密画面は常にローカル規則が <1ms で遮断。L1 を有効にすると意図や完了判定の精度が向上します。",
		de: "Optional: sensible Fenster werden immer lokal (<1 ms) blockiert. L1 verbessert Absichts- und Abschlussprüfungen.",
		ko: "선택 향상: 민감한 창은 항상 로컬 규칙이 <1ms로 차단하며, L1을 켜면 의도와 완료 판단이 더욱 정확해집니다.",
		es: "Opcional: las ventanas sensibles siempre se bloquean localmente (<1 ms). Activa L1 para validar intención y progreso.",
		fr: "Optionnel : les fenêtres sensibles sont toujours bloquées localement (<1 ms). L1 affine l'intention et la fin de tâche.",
	},
	"planner_desc": {
		zh: "可选增强：启用独立的通用推理模型（如 DeepSeek V4.1、Claude 5.5、GPT-6.2 或本地模型）拆解多步骤复杂任务。",
		tw: "可選增強：啟用獨立的通用推理模型（如 DeepSeek V4.1、Claude 5.5、GPT-6.2 或本機模型）拆解多步驟複雜任務。",
		en: "Optional: pair a dedicated reasoning model (DeepSeek V4.1, Claude 5.5, GPT-6.2, or local) for multi-step task planning.",
		ja: "任意拡張：DeepSeek V4.1 / Claude 5.5 / GPT-6.2 などの推論モデルで複数ステップの計画を分解します。",
		de: "Optional: dediziertes Planungsmodell (DeepSeek V4.1, Claude 5.5, GPT-6.2 oder lokal) für komplexe Abläufe.",
		ko: "선택 향상: DeepSeek V4.1, Claude 5.5, GPT-6.2 또는 로컬 추론 모델로 복잡한 다단계 작업을 계획합니다.",
		es: "Opcional: usa un modelo de razonamiento (DeepSeek V4.1, Claude 5.5, GPT-6.2 o local) para planes complejos.",
		fr: "Optionnel : associez un modèle de raisonnement (DeepSeek V4.1, Claude 5.5, GPT-6.2 ou local) pour les tâches complexes.",
	},
	"grounding_desc": {
		zh: "可选增强：默认使用系统辅助功能树（零费用）定位界面控件；仅在画布/游戏/自绘界面需要更准坐标时再开启独立视觉模型。",
		tw: "可選增強：預設使用系統輔助功能樹（零費用）定位介面控制項；僅在畫布/自繪介面需要更準座標時再開啟獨立視覺模型。",
		en: "Optional: OS Accessibility tree handles standard UI controls for free. Add a vision model only for custom-drawn apps or canvases.",
		ja: "任意拡張：標準UIはOSアクセシビリティツリー（無料）で特定します。独自描画UIのみ視覚モデルを追加できます。",
		de: "Optional: Standard-UI wird kostenlos per OS-Barrierefreiheit geortet. Visuelles Modell nur für benutzerdefinierte Oberflächen nötig.",
		ko: "선택 향상: 기본 UI는 OS 접근성 트리(무료)로 찾으며, 캔버스·자체 렌더링 화면에서만 시각 모델을 켜면 됩니다.",
		es: "Opcional: el árbol de accesibilidad del sistema ubica controles gratis; añade un modelo visual solo para lienzos o UIs propias.",
		fr: "Optionnel : l'arbre d'accessibilité du système repère les contrôles gratuitement ; ajoutez un modèle visuel si besoin.",
	},
	"speech_desc": {
		zh: "可选增强：通义千问 / Gemini Live / OpenAI Realtime 已内置语音；仅当你使用 DeepSeek、Claude、自定义或本地文本模型时开启。",
		tw: "可選增強：通義千問 / Gemini Live / OpenAI Realtime 已內建語音；僅當你使用 DeepSeek、Claude、自訂或本機文字模型時開啟。",
		en: "Optional: Qwen, Gemini Live & OpenAI Realtime include native voice. Enable standalone STT/TTS only for text-only or local models.",
		ja: "任意拡張：Qwen / Gemini Live / OpenAI Realtime は音声内蔵。テキスト専用やローカルモデル使用時のみ有効化します。",
		de: "Optional: Qwen, Gemini Live & OpenAI Realtime enthalten Sprache. Nur für reine Text- oder lokale Modelle aktivieren.",
		ko: "선택 향상: Qwen, Gemini Live, OpenAI Realtime은 음성이 내장되어 있으며 텍스트·로컬 모델 사용 시에만 켜세요.",
		es: "Opcional: Qwen, Gemini Live y OpenAI Realtime ya tienen voz. Actívalo solo para modelos de texto o locales.",
		fr: "Optionnel : Qwen, Gemini Live et OpenAI Realtime incluent la voix. À activer uniquement pour les modèles texte ou locaux.",
	},
	"strategy_local_first_title": {
		zh: "本地优先", tw: "本機優先", en: "Local-First", ja: "ローカル優先",
		de: "Lokal zuerst", ko: "로컬 우선", es: "Local primero", fr: "Local d'abord",
	},
	"strategy_local_first_tag": {
		zh: "推荐 · <1ms", tw: "推薦 · <1ms", en: "Recommended · <1ms", ja: "推奨 · <1ms",
		de: "Empfohlen · <1ms", ko: "추천 · <1ms", es: "Recomendado · <1ms", fr: "Recommandé · <1ms",
	},
	"strategy_local_first_desc": {
		zh: "常规风险与状态由本地规则 0 费用秒答；仅当规则判不了语义意图或任务是否完成时，才调用 L1 模型（省约 80% 费用）。",
		tw: "常規風險與狀態由本機規則 0 費用秒答；僅當規則判不了語意意圖或任務是否完成時，才呼叫 L1 模型（省約 80% 費用）。",
		en: "Local deterministic rules answer routine checks at $0 in <1 ms; calls L1 only when semantic intent or completion is uncertain (~80% cheaper).",
		ja: "定型判定はローカル規則が無料・1ms未満で即答。意味意図や完了判定が必要な場合のみ L1 を呼び出します（約80%節約）。",
		de: "Lokale Regeln antworten kostenlos in <1 ms; L1 wird nur bei semantischer Unsicherheit aufgerufen (~80 % günstiger).",
		ko: "일반 검사는 로컬 규칙이 무료·1ms 미만으로 즉시 처리하고, 의미 판단이 필요할 때만 L1을 호출합니다(약 80% 절감).",
		es: "Las reglas locales responden gratis en <1 ms; solo llama a L1 cuando hay duda semántica (~80 % menos costo).",
		fr: "Les règles locales répondent gratuitement en <1 ms ; L1 n'est appelé qu'en cas d'ambiguïté (~80 % d'économie).",
	},
	"strategy_hybrid_title": {
		zh: "混合智能", tw: "混合智慧", en: "Hybrid Smart", ja: "ハイブリッド",
		de: "Hybrid-Smart", ko: "하이브리드", es: "Híbrido", fr: "Hybride",
	},
	"strategy_hybrid_tag": {
		zh: "L0+L1 双校", tw: "L0+L1 雙校", en: "L0+L1 Dual", ja: "L0+L1 高精度",
		de: "L0+L1 Präzise", ko: "L0+L1 이중", es: "L0+L1 Doble", fr: "L0+L1 Double",
	},
	"strategy_hybrid_desc": {
		zh: "本地硬拦截敏感窗口后，所有常规画面也经 L1 小模型二次语义复核（带 5s 缓存），准确率更高，仅消耗极少量 Token。",
		tw: "本機硬攔截敏感視窗後，所有常規畫面也經 L1 小模型二次語意覆核（帶 5s 快取），準確率更高，僅消耗極少量 Token。",
		en: "After local privacy blocking, routine screens also get a fast L1 semantic second check (with 5s cache) for higher accuracy.",
		ja: "ローカルのプライバシー遮断後、通常画面も L1 小型モデルが5秒キャッシュ付きで二次確認し精度を高めます。",
		de: "Nach lokalem Datenschutz-Block prüft L1 normale Bildschirme zusätzlich semantisch (mit 5s-Cache) für höhere Genauigkeit.",
		ko: "로컬 개인정보 차단 후 일반 화면도 L1 소형 모델이 5초 캐시와 함께 이중 검증하여 정확도를 높입니다.",
		es: "Tras el bloqueo local de privacidad, L1 verifica semánticamente las pantallas normales (caché de 5 s) para mayor precisión.",
		fr: "Après blocage local de confidentialité, L1 effectue une double vérification sémantique (cache 5 s) plus précise.",
	},
	"save_key_now": {
		zh: "立即存密钥", tw: "立即存金鑰", en: "Save Key Now", ja: "今すぐ保存",
		de: "Schlüssel speichern", ko: "키 즉시 저장", es: "Guardar clave", fr: "Enregistrer la clé",
	},
	"refresh_keychain": {
		zh: "重新检查钥匙串", tw: "重新檢查鑰匙圈", en: "Re-check Keychain", ja: "キーチェーン再確認",
		de: "Schlüsselbund prüfen", ko: "키체인 다시 확인", es: "Revisar llavero", fr: "Vérifier le trousseau",
	},
	"saved_in_keychain": {
		zh: "✓ 已安全存入系统钥匙串", tw: "✓ 已安全存入系統鑰匙圈", en: "✓ Saved in OS Keychain", ja: "✓ OSキーチェーンに保存済み",
		de: "✓ Im Schlüsselbund gespeichert", ko: "✓ OS 키체인에 저장됨", es: "✓ Guardada en el llavero", fr: "✓ Enregistrée dans le trousseau",
	},
	"reusing_key_banner": {
		zh: "✓ 自动复用已保存密钥：", tw: "✓ 自動複用已儲存金鑰：", en: "✓ Auto-reusing saved key: ", ja: "✓ 保存済みキーを自動再利用：",
		de: "✓ Gespeicherter Schlüssel wiederverwendet: ", ko: "✓ 저장된 키 자동 재사용: ", es: "✓ Reutilizando clave guardada: ", fr: "✓ Clé enregistrée réutilisée : ",
	},
	"keychain_locked_warn": {
		zh: "⚠ 系统钥匙串暂不可访问，请解锁系统凭据库后点击「重新检查钥匙串」或重新保存",
		tw: "⚠ 系統鑰匙圈暫不可存取，請解鎖系統憑證庫後點擊「重新檢查鑰匙圈」或重新儲存",
		en: "⚠ OS Keychain temporarily unavailable. Unlock your credential store and click Re-check Keychain.",
		ja: "⚠ OSキーチェーンにアクセスできません。ロック解除後に再確認してください。",
		de: "⚠ OS-Schlüsselbund nicht erreichbar. Entsperre ihn und prüfe erneut.",
		ko: "⚠ OS 키체인에 접근할 수 없습니다. 잠금 해제 후 다시 확인하세요.",
		es: "⚠ El llavero del sistema no está disponible. Desbloquéalo y vuelve a comprobar.",
		fr: "⚠ Trousseau système inaccessible. Déverrouillez-le puis vérifiez à nouveau.",
	},
	"unsaved_key_draft_hint": {
		zh: "⚠ 检测到未保存的 API 密钥输入：请点击「立即存密钥」或右下角「保存更改」，关闭窗口会清空草稿。",
		tw: "⚠ 偵測到未儲存的 API 金鑰輸入：請點擊「立即存金鑰」或右下角「儲存變更」，關閉視窗會清空草稿。",
		en: "⚠ Unsaved API key draft: click Save Key Now or Save Changes before closing.",
		ja: "⚠ 未保存のAPIキーがあります。閉じる前に「今すぐ保存」または「変更を保存」を押してください。",
		de: "⚠ Ungespeicherter API-Schlüssel: Klicke vor dem Schließen auf Speichern.",
		ko: "⚠ 저장되지 않은 API 키가 있습니다. 닫기 전에 '키 즉시 저장' 또는 '변경 사항 저장'을 클릭하세요.",
		es: "⚠ Clave API sin guardar: haz clic en Guardar clave o Guardar cambios antes de cerrar.",
		fr: "⚠ Clé API non enregistrée : cliquez sur Enregistrer avant de fermer.",
	},
	"custom_model_id_hint": {
		zh: "支持自由填写任意自定义模型 ID", tw: "支援自由填寫任意自訂模型 ID", en: "Enter any custom model ID", ja: "任意のカスタムモデルIDを入力可能",
		de: "Beliebige Modell-ID eingeben", ko: "원하는 커스텀 모델 ID 입력 가능", es: "Escribe cualquier ID de modelo", fr: "Saisissez n'importe quel ID de modèle",
	},
	"quick_presets_hint": {
		zh: "快捷预设（点选自动回填，下方模型 ID 与地址仍可随时自定义）",
		tw: "快捷預設（點選自動回填，下方模型 ID 與位址仍可隨時自訂）",
		en: "Quick presets (fills below; you can still customize Model ID & Base URL freely)",
		ja: "クイックプリセット（選択後もモデルIDとURLを自由に編集可能）",
		de: "Schnellvorlagen (Modell-ID & Basis-URL bleiben frei anpassbar)",
		ko: "빠른 프리셋 (선택 후에도 모델 ID와 주소를 자유롭게 수정 가능)",
		es: "Ajustes rápidos (puedes editar el ID de modelo y la URL libremente)",
		fr: "Préréglages rapides (ID de modèle et URL restent modifiables)",
	},
	"decision_presets_label": {
		zh: "决策模型预设（12+ 含免费额度与本地）", tw: "決策模型預設（12+ 含免費額度與本機）",
		en: "Decision Presets (12+ incl. Free & Local)", ja: "判定モデル（無料枠・ローカル含む12種以上）",
		de: "Entscheidungsmodelle (12+ inkl. Gratis & Lokal)", ko: "결정 모델 프리셋 (무료·로컬 포함 12종+)",
		es: "Modelos de decisión (12+ gratis y locales)", fr: "Modèles de décision (12+ gratuits et locaux)",
	},
	"stealth_title": {
		zh: "防截屏隐身模式（共享屏幕时尽力隐藏 Dive 窗口）",
		tw: "防截圖隱身模式（共享螢幕時盡力隱藏 Dive 視窗）",
		en: "Stealth mode (best-effort hide Dive windows during screen sharing)",
		ja: "ステルスモード（画面共有時に Dive ウィンドウを可能な限り隠す）",
		de: "Stealth-Modus (Dive-Fenster bei Bildschirmfreigabe bestmöglich verbergen)",
		ko: "스텔스 모드(화면 공유 시 Dive 창 숨기기 시도)",
		es: "Modo sigilo (ocultar ventanas de Dive al compartir pantalla)",
		fr: "Mode discret (masquer au mieux les fenêtres Dive lors d'un partage)",
	},
	"stealth_desc": {
		zh: "默认关闭以便自由截图（Dive 自身采集已自动排除本软件窗口）。在 Zoom/腾讯会议等第三方共享屏幕时建议开启（尽力隐藏；高危审批窗始终强制防截屏）。",
		tw: "預設關閉以便自由截圖（Dive 自身擷取已自動排除本軟體視窗）。在第三方會議共享螢幕時建議開啟（盡力隱藏；高危審批視窗始終強制防截圖）。",
		en: "Off by default so OS screenshots work normally (Dive's own capture already excludes Dive windows). Best-effort protection recommended during Zoom/Teams sharing; high-risk approval dialogs always stay protected.",
		ja: "既定オフのため OS 標準のスクショが使えます（Dive 自身の取得は既に除外済み）。Zoom 等の画面共有時にオン推奨（ベストエフォート；高リスク承認窓は常に保護）。",
		de: "Standardmäßig aus für eigene Screenshots (Dive schließt eigene Fenster bereits aus). Best-Effort-Schutz für Zoom/Teams-Freigaben; Sicherheitsabfragen bleiben immer geschützt.",
		ko: "기본 꺼짐 상태라 평소처럼 스크린샷이 가능합니다(Dive 자체 캡처는 이미 제외). Zoom/Teams 공유 시 켜는 것을 권장하며 승인 창은 항상 보호됩니다.",
		es: "Desactivado por defecto para permitir capturas (la captura interna de Dive ya las excluye). Recomendado al compartir en Zoom/Teams; las aprobaciones siempre están protegidas.",
		fr: "Désactivé par défaut pour autoriser les captures (la capture interne de Dive exclut déjà ses fenêtres). Recommandé pour Zoom/Teams ; les approbations restent toujours protégées.",
	},
	"vendor_deepseek": {
		zh: "DeepSeek（官方 V4.1）", tw: "DeepSeek（官方 V4.1）", en: "DeepSeek (Official V4.1)", ja: "DeepSeek（公式 V4.1）",
		de: "DeepSeek (Offiziell V4.1)", ko: "DeepSeek (공식 V4.1)", es: "DeepSeek (Oficial V4.1)", fr: "DeepSeek (Officiel V4.1)",
	},
	"roles_deepseek": {
		zh: "主模型 · 快速决策 · 复杂规划（deepseek-flash / deepseek-v4-pro）",
		tw: "主模型 · 快速決策 · 複雜規劃（deepseek-flash / deepseek-v4-pro）",
		en: "Primary · Decision · Planner (deepseek-flash / deepseek-v4-pro)",
		ja: "メイン・判定・計画（deepseek-flash / deepseek-v4-pro）",
		de: "Primär · Entscheidung · Planer (deepseek-flash / deepseek-v4-pro)",
		ko: "기본 · 결정 · 계획 (deepseek-flash / deepseek-v4-pro)",
		es: "Principal · Decisión · Plan (deepseek-flash / deepseek-v4-pro)",
		fr: "Principal · Décision · Plan (deepseek-flash / deepseek-v4-pro)",
	},
	"vendor_anthropic": {
		zh: "Anthropic Claude", tw: "Anthropic Claude", en: "Anthropic Claude", ja: "Anthropic Claude",
		de: "Anthropic Claude", ko: "Anthropic Claude", es: "Anthropic Claude", fr: "Anthropic Claude",
	},
	"roles_anthropic": {
		zh: "主模型 · 复杂规划（claude-sonnet-5-5 / opus-5-5）",
		tw: "主模型 · 複雜規劃（claude-sonnet-5-5 / opus-5-5）",
		en: "Primary · Planner (claude-sonnet-5-5 / opus-5-5)",
		ja: "メイン・計画（claude-sonnet-5-5 / opus-5-5）",
		de: "Primär · Planer (claude-sonnet-5-5 / opus-5-5)",
		ko: "기본 · 계획 (claude-sonnet-5-5 / opus-5-5)",
		es: "Principal · Planificador (claude-sonnet-5-5 / opus-5-5)",
		fr: "Principal · Planificateur (claude-sonnet-5-5 / opus-5-5)",
	},
	"vendor_openrouter": {
		zh: "OpenRouter（含免费模型与 Jev）", tw: "OpenRouter（含免費模型與 Jev）", en: "OpenRouter (Free models & Jev)", ja: "OpenRouter（無料枠＆Jev）",
		de: "OpenRouter (Gratis & Jev)", ko: "OpenRouter (무료 모델 및 Jev)", es: "OpenRouter (Gratis y Jev)", fr: "OpenRouter (Gratuits et Jev)",
	},
	"roles_openrouter": {
		zh: "主模型 · Jev 快速决策 · 复杂规划", tw: "主模型 · Jev 快速決策 · 複雜規劃",
		en: "Primary · Jev Decision · Planner", ja: "メイン・Jev判定・計画",
		de: "Primär · Jev-Entscheidung · Planer", ko: "기본 · Jev 결정 · 계획",
		es: "Principal · Decisión Jev · Plan", fr: "Principal · Décision Jev · Plan",
	},
	"vendor_groq": {
		zh: "Groq（免费超低延迟 / Whisper）", tw: "Groq（免費超低延遲 / Whisper）", en: "Groq (Free fast LPU / Whisper)", ja: "Groq（無料高速 / Whisper）",
		de: "Groq (Gratis LPU / Whisper)", ko: "Groq (무료 초저지연 / Whisper)", es: "Groq (Gratis / Whisper)", fr: "Groq (Gratuit / Whisper)",
	},
	"roles_groq": {
		zh: "快速决策 · 独立语音转写 STT", tw: "快速決策 · 獨立語音轉寫 STT",
		en: "Fast Decision · Standalone Whisper STT", ja: "高速判定・音声認識 Whisper STT",
		de: "Schnellentscheidung · Whisper STT", ko: "빠른 결정 · 독립 Whisper STT",
		es: "Decisión rápida · Whisper STT", fr: "Décision rapide · Whisper STT",
	},
	"vendor_siliconflow": {
		zh: "硅基流动 SiliconFlow（免费开源模型）", tw: "矽基流動 SiliconFlow（免費開源模型）",
		en: "SiliconFlow (Free OSS models)", ja: "SiliconFlow（無料OSSモデル）",
		de: "SiliconFlow (Gratis OSS-Modelle)", ko: "SiliconFlow (무료 오픈소스 모델)",
		es: "SiliconFlow (Modelos OSS gratis)", fr: "SiliconFlow (Modèles OSS gratuits)",
	},
	"roles_siliconflow": {
		zh: "主视觉模型 · 快速决策 · 复杂规划", tw: "主視覺模型 · 快速決策 · 複雜規劃",
		en: "Vision Primary · Decision · Planner", ja: "視覚メイン・判定・計画",
		de: "Vision · Entscheidung · Planer", ko: "시각 기본 · 결정 · 계획",
		es: "Visión · Decisión · Planificador", fr: "Vision · Décision · Planificateur",
	},
	"local_title": {
		zh: "Dive 内置本地推理引擎（受控 llama-server · MIT）",
		tw: "Dive 內建本機推理引擎（受控 llama-server · MIT）",
		en: "Dive Built-in Local Engine (Managed llama-server · MIT)",
		ja: "Dive 内蔵ローカル推論エンジン（管理型 llama-server · MIT）",
		de: "Dive Lokale Engine (Verwalteter llama-server · MIT)",
		ko: "Dive 내장 로컬 추론 엔진 (관리형 llama-server · MIT)",
		es: "Motor local integrado de Dive (llama-server gestionado · MIT)",
		fr: "Moteur local intégré Dive (llama-server géré · MIT)",
	},
	"local_desc": {
		zh: "无需手动安装 Ollama：独立本地子进程运行（仅监听 127.0.0.1），支持视觉看屏与完全离线使用；同时自动发现本机 Ollama / LM Studio。",
		tw: "無需手動安裝 Ollama：獨立本機子程序執行（僅監聽 127.0.0.1），支援視覺看屏與完全離線使用；同時自動發現本機 Ollama / LM Studio。",
		en: "No external install needed: runs an isolated loopback-only (127.0.0.1) vision server offline, plus auto-discovers local Ollama & LM Studio.",
		ja: "Ollama の手動導入不要。127.0.0.1 限定の独立子プロセスでオフライン視覚推論を実行し、既存の Ollama / LM Studio も自動検出します。",
		de: "Ohne externe Installation: isolierter Loopback-Server (127.0.0.1) für Offline-Vision plus automatische Ollama/LM-Studio-Erkennung.",
		ko: "Ollama 설치 없이 127.0.0.1 전용 격리 프로세스로 오프라인 시각 추론을 실행하며, 로컬 Ollama / LM Studio도 자동 감지합니다.",
		es: "Sin instalar nada externo: ejecuta un servidor visual aislado en 127.0.0.1 sin conexión y detecta Ollama / LM Studio.",
		fr: "Sans installation externe : serveur visuel isolé sur 127.0.0.1 hors ligne, avec détection auto d'Ollama et LM Studio.",
	},
	"local_flavor_thin": {
		zh: "Thin 轻量包 · 按需下载", tw: "Thin 輕量包 · 按需下載", en: "Thin Package · On-Demand", ja: "Thin 軽量版・オンデマンド",
		de: "Thin-Paket · Bei Bedarf", ko: "Thin 경량 패키지 · 필요 시 다운로드", es: "Paquete Thin · Bajo demanda", fr: "Pack Thin · À la demande",
	},
	"local_flavor_bundled": {
		zh: "预置模型包 · 离线开箱即用", tw: "預置模型包 · 離線開箱即用", en: "Bundled Pack · Offline Ready", ja: "モデル同梱版・オフライン対応",
		de: "Bundled-Paket · Offline bereit", ko: "사전 탑재 패키지 · 오프라인 즉시 사용", es: "Paquete completo · Listo sin red", fr: "Pack complet · Prêt hors ligne",
	},
	"local_running": {
		zh: "● 运行中", tw: "● 執行中", en: "● Running", ja: "● 実行中",
		de: "● Läuft", ko: "● 실행 중", es: "● En ejecución", fr: "● En cours",
	},
	"local_stopped": {
		zh: "已停止", tw: "已停止", en: "Stopped", ja: "停止済み",
		de: "Gestoppt", ko: "중지됨", es: "Detenido", fr: "Arrêté",
	},
	"local_start_btn": {
		zh: "启动内置引擎", tw: "啟動內建引擎", en: "Start Local Engine", ja: "ローカルエンジン起動",
		de: "Engine starten", ko: "로컬 엔진 시작", es: "Iniciar motor local", fr: "Démarrer le moteur",
	},
	"local_stop_btn": {
		zh: "停止引擎", tw: "停止引擎", en: "Stop Engine", ja: "エンジン停止",
		de: "Engine stoppen", ko: "엔진 중지", es: "Detener motor", fr: "Arrêter le moteur",
	},
	"local_use_primary": {
		zh: "设为默认主模型", tw: "設為預設主模型", en: "Use as Primary Model", ja: "メインモデルに設定",
		de: "Als Primärmodell nutzen", ko: "기본 모델로 사용", es: "Usar como principal", fr: "Définir comme principal",
	},
	"local_download_btn": {
		zh: "一键下载", tw: "一鍵下載", en: "Download", ja: "ダウンロード",
		de: "Herunterladen", ko: "다운로드", es: "Descargar", fr: "Télécharger",
	},
	"local_downloaded": {
		zh: "已下载", tw: "已下載", en: "Downloaded", ja: "取得済み",
		de: "Heruntergeladen", ko: "다운로드됨", es: "Descargado", fr: "Téléchargé",
	},
	"local_mirror_toggle": {
		zh: "使用国内镜像加速 (hf-mirror.com)", tw: "使用鏡像加速 (hf-mirror.com)", en: "Use HF Mirror (hf-mirror.com)",
		ja: "HFミラーを使用 (hf-mirror.com)", de: "HF-Mirror nutzen (hf-mirror.com)",
		ko: "HF 미러 사용 (hf-mirror.com)", es: "Usar espejo HF (hf-mirror.com)", fr: "Utiliser le miroir HF (hf-mirror.com)",
	},
	"local_detect_btn": {
		zh: "刷新本地引擎与 Ollama", tw: "重新整理本機引擎與 Ollama", en: "Refresh Local & Ollama", ja: "ローカル＆Ollama再検出",
		de: "Lokal & Ollama prüfen", ko: "로컬 및 Ollama 새로고침", es: "Detectar local y Ollama", fr: "Actualiser local et Ollama",
	},
	"local_use_ollama": {
		zh: "一键接入 Ollama", tw: "一鍵接入 Ollama", en: "Connect Ollama", ja: "Ollama に接続",
		de: "Ollama verbinden", ko: "Ollama 연결", es: "Conectar Ollama", fr: "Connecter Ollama",
	},
	"local_use_lmstudio": {
		zh: "一键接入 LM Studio", tw: "一鍵接入 LM Studio", en: "Connect LM Studio", ja: "LM Studio に接続",
		de: "LM Studio verbinden", ko: "LM Studio 연결", es: "Conectar LM Studio", fr: "Connecter LM Studio",
	},
	"local_custom_gguf": {
		zh: "自定义本地 GGUF 路径（可选）", tw: "自訂本機 GGUF 路徑（可選）", en: "Custom local GGUF path (optional)",
		ja: "カスタム GGUF パス（任意）", de: "Eigener GGUF-Pfad (optional)", ko: "사용자 지정 GGUF 경로 (선택)",
		es: "Ruta GGUF local personalizada (opcional)", fr: "Chemin GGUF local personnalisé (optionnel)",
	},
	"local_custom_mmproj": {
		zh: "视觉投影 mmproj 路径（可选）", tw: "視覺投影 mmproj 路徑（可選）", en: "Vision mmproj path (optional)",
		ja: "視覚 mmproj パス（任意）", de: "Vision-mmproj-Pfad (optional)", ko: "비전 mmproj 경로 (선택)",
		es: "Ruta mmproj de visión (opcional)", fr: "Chemin mmproj vision (optionnel)",
	},
	"local_no_launcher": {
		zh: "提示：通过 Dive Launcher（正式安装包）启动时可一键托管下载并启停内置 llama-server；当前亦可直接接入本机 Ollama / LM Studio。",
		tw: "提示：透過 Dive Launcher（正式安裝包）啟動時可一鍵託管下載並啟停內建 llama-server；目前亦可直接接入本機 Ollama / LM Studio。",
		en: "Tip: Launch via Dive Makeup app/launcher to manage embedded llama-server downloads and lifecycle, or connect directly to Ollama / LM Studio below.",
		ja: "ヒント：Dive Launcher 経由で起動すると内蔵 llama-server のダウンロードと管理が可能です。下の Ollama / LM Studio にもすぐ接続できます。",
		de: "Tipp: Über den Dive Launcher lässt sich der integrierte llama-server verwalten; alternativ direkt mit Ollama / LM Studio verbinden.",
		ko: "팁: Dive Launcher로 실행하면 내장 llama-server 다운로드와 제어가 가능하며, 아래 Ollama / LM Studio에도 바로 연결할 수 있습니다.",
		es: "Consejo: inicia con Dive Launcher para gestionar llama-server integrado, o conéctate directamente a Ollama / LM Studio abajo.",
		fr: "Astuce : lancez via Dive Launcher pour gérer llama-server intégré, ou connectez Ollama / LM Studio ci-dessous.",
	},
	"key_status_saved_short": {
		zh: "已存", tw: "已存", en: "Saved", ja: "保存済",
		de: "Gespeichert", ko: "저장됨", es: "Guardada", fr: "Enregistrée",
	},
	"key_status_need_short": {
		zh: "待配密钥", tw: "待配金鑰", en: "Key Needed", ja: "キー必要",
		de: "Key fehlt", ko: "키 필요", es: "Falta clave", fr: "Clé requise",
	},
	"key_count_fmt": {
		zh: "%d 已存", tw: "%d 已存", en: "%d saved", ja: "%d 件保存",
		de: "%d gesp.", ko: "%d개 저장", es: "%d guard.", fr: "%d enreg.",
	},
	"grounding_key_label": {
		zh: "视觉定位 API 密钥（可选）", tw: "視覺定位 API 金鑰（可選）", en: "Grounding API Key (optional)",
		ja: "視覚特定 API キー（任意）", de: "Grounding-API-Schlüssel (optional)", ko: "시각 위치 API 키 (선택)",
		es: "Clave API de ubicación (opcional)", fr: "Clé API repérage (optionnel)",
	},
	"stt_key_label": {
		zh: "STT 语音转写 API 密钥", tw: "STT 語音轉寫 API 金鑰", en: "STT API Key",
		ja: "STT 音声認識 API キー", de: "STT-API-Schlüssel", ko: "STT 음성 인식 API 키",
		es: "Clave API STT", fr: "Clé API STT",
	},
	"tts_key_label": {
		zh: "TTS 语音播报 API 密钥", tw: "TTS 語音播報 API 金鑰", en: "TTS API Key",
		ja: "TTS 音声合成 API キー", de: "TTS-API-Schlüssel", ko: "TTS 음성 합성 API 키",
		es: "Clave API TTS", fr: "Clé API TTS",
	},
	"err_save_host_change_first": {
		zh: "你刚刚修改了端点地址，请点击右下角「保存更改」将新地址与密钥一并安全保存。",
		tw: "你剛剛修改了端點位址，請點擊右下角「儲存變更」將新位址與金鑰一併安全儲存。",
		en: "Endpoint URL changed. Click Save Changes below to commit the new URL and API key together safely.",
		ja: "エンドポイントURLが変更されました。下の「変更を保存」でURLとキーをまとめて安全に保存してください。",
		de: "Endpunkt-URL geändert. Klicke unten auf Änderungen speichern, um URL und Schlüssel gemeinsam zu sichern.",
		ko: "엔드포인트 URL이 변경되었습니다. 아래 '변경 사항 저장'을 눌러 URL과 키를 함께 안전하게 저장하세요.",
		es: "Cambiaste la URL del punto final. Haz clic en Guardar cambios para guardar la URL y la clave juntas.",
		fr: "URL modifiée. Cliquez sur Enregistrer ci-dessous pour sauvegarder l'URL et la clé ensemble.",
	},
	"local_cancel_btn": {
		zh: "取消下载", tw: "取消下載", en: "Cancel", ja: "中止",
		de: "Abbrechen", ko: "취소", es: "Cancelar", fr: "Annuler",
	},
	"local_select_model_btn": {
		zh: "选择此模型", tw: "選擇此模型", en: "Select", ja: "選択",
		de: "Auswählen", ko: "선택", es: "Elegir", fr: "Choisir",
	},
	"local_selected_badge": {
		zh: "当前选中", tw: "目前選中", en: "Selected", ja: "選択中",
		de: "Ausgewählt", ko: "선택됨", es: "Seleccionado", fr: "Sélectionné",
	},
	"local_service_offline": {
		zh: "未检测到运行中的服务", tw: "未偵測到執行中的服務", en: "Not running", ja: "未起動",
		de: "Nicht aktiv", ko: "미실행", es: "No detectado", fr: "Hors ligne",
	},
	"local_start_first_hint": {
		zh: "已切到本地引擎。请先完成模型下载并点击上方「启动本地引擎」，再点右下角「保存更改」。",
		tw: "已切至本機引擎。請先完成模型下載並點擊上方「啟動本機引擎」，再點右下角「儲存變更」。",
		en: "Selected local engine. Download a model and click Start Local Engine above, then click Save Changes.",
		ja: "ローカルエンジンを選択しました。モデルをダウンロードして起動後、「変更を保存」を押してください。",
		de: "Lokale Engine gewählt. Lade ein Modell herunter, starte die Engine oben und klicke dann auf Speichern.",
		ko: "로컬 엔진으로 전환됨. 모델 다운로드 및 엔진 시작 후 '변경 사항 저장'을 누르세요.",
		es: "Motor local seleccionado. Descarga un modelo, inicia el motor arriba y luego pulsa Guardar cambios.",
		fr: "Moteur local sélectionné. Téléchargez un modèle, démarrez le moteur ci-dessus puis enregistrez.",
	},
	"local_accel_auto": {
		zh: "自动 GPU 加速（推荐）", tw: "自動 GPU 加速（推薦）", en: "Auto GPU (Recommended)", ja: "自動 GPU 加速（推奨）",
		de: "Auto GPU (Empfohlen)", ko: "자동 GPU 가속 (추천)", es: "GPU automática (Recomendado)", fr: "GPU auto (Recommandé)",
	},
	"local_accel_cpu": {
		zh: "仅 CPU 兼容模式", tw: "僅 CPU 相容模式", en: "CPU Only", ja: "CPU のみ",
		de: "Nur CPU", ko: "CPU 전용", es: "Solo CPU", fr: "CPU uniquement",
	},
	"local_flavor_thin_short": {
		zh: "轻量", tw: "輕量", en: "Thin", ja: "軽量",
		de: "Thin", ko: "경량", es: "Ligero", fr: "Léger",
	},
	"local_flavor_bundled_short": {
		zh: "预置", tw: "預置", en: "Bundled", ja: "内蔵",
		de: "Paket", ko: "내장", es: "Incluido", fr: "Intégré",
	},
	"grounding_planned_note": {
		zh: "提示：常规桌面软件默认已由系统辅助功能树 0 费用精准定位；下方的视觉模型端点配置会保存供视觉定位运行时使用，新手无需额外付费密钥即可开始。",
		tw: "提示：常規桌面軟體預設已由系統輔助功能樹 0 費用精準定位；下方的視覺模型端點設定會儲存供視覺定位執行時使用，新手無需額外付費金鑰即可開始。",
		en: "Note: Standard desktop apps are grounded for free via the OS Accessibility Tree today. Custom vision grounding settings below are optional and not required to get started.",
		ja: "補足：標準アプリはOSアクセシビリティツリー（無料）で特定されます。下の視覚モデル設定は任意で、開始には不要です。",
		de: "Hinweis: Standard-Apps werden kostenlos per OS-Barrierefreiheit geortet. Die VLM-Einstellungen unten sind optional.",
		ko: "참고: 일반 데스크톱 앱은 OS 접근성 트리(무료)로 정확히 찾습니다. 아래 시각 모델 설정은 선택 사항입니다.",
		es: "Nota: Las apps estándar ya se ubican gratis con el árbol de accesibilidad del sistema. Esta opción es completamente opcional.",
		fr: "Note : Les apps standard sont repérées gratuitement via l'accessibilité système. Cette configuration est entièrement optionnelle.",
	},
	"onb_beginner_free_tip": {
		zh: "新手提示：只需配置 1 个「必填」主模型；支持 Google/硅基流动等免费额度，或内置 0 费用本地引擎。",
		tw: "新手提示：只需設定 1 個「必填」主模型；支援 Google/矽基流動等免費額度，或內建 0 費用本機引擎。",
		en: "Tip: You only need 1 Required primary model — use a free-tier cloud API (Google, SiliconFlow, OpenRouter) or our $0 built-in local engine.",
		ja: "ヒント：「必須」のメインモデル1つだけで開始できます。無料枠のクラウドAPIや内蔵の無料ローカルエンジンも利用可能です。",
		de: "Tipp: Du brauchst nur 1 erforderliches Primärmodell – nutze kostenlose Cloud-APIs oder unsere integrierte lokale Engine.",
		ko: "팁: '필수' 기본 모델 1개만 설정하면 됩니다. 무료 클라우드 API나 내장 무료 로컬 엔진을 바로 사용할 수 있습니다.",
		es: "Consejo: solo necesitas 1 modelo principal obligatorio. Usa una API gratuita en la nube o nuestro motor local integrado sin costo.",
		fr: "Astuce : un seul modèle principal requis suffit — utilisez une API cloud gratuite ou notre moteur local intégré à 0 $.",
	},
	"beginner_try_free_cloud": {
		zh: "一键启用免费云端配方", tw: "一鍵啟用免費雲端配方", en: "Start with Free Cloud", ja: "無料クラウドで開始",
		de: "Mit Gratis-Cloud starten", ko: "무료 클라우드로 시작", es: "Empezar con nube gratis", fr: "Démarrer en cloud gratuit",
	},
	"beginner_try_local": {
		zh: "使用内置本地模型（免密钥）", tw: "使用內建本機模型（免金鑰）", en: "Use Built-in Local Engine (No Key)", ja: "内蔵ローカルモデルを使う（キー不要）",
		de: "Lokale Engine nutzen (ohne Key)", ko: "내장 로컬 엔진 사용 (키 불필요)", es: "Usar motor local (sin clave)", fr: "Moteur local (sans clé)",
	},
	"local_quickstart_steps": {
		zh: "三步免配上手：① 点下方「一键下载」（自动配齐引擎）→ ② 点「启动本地引擎」→ ③ 点「设为默认主模型」并点右下角「保存更改」。",
		tw: "三步免配上手：① 點下方「一鍵下載」（自動配齊引擎）→ ② 點「啟動本機引擎」→ ③ 點「設為預設主模型」並點右下角「儲存變更」。",
		en: "Quickstart: 1) Click Download below (installs runtime + model) → 2) Click Start Local Engine → 3) Click Use as Primary & Save Changes.",
		ja: "3ステップ導入：① 下の「ダウンロード」（エンジンも自動導入）→ ②「エンジン起動」→ ③「メインに設定」して「変更を保存」。",
		de: "Schnellstart: 1) Unten herunterladen (inkl. Runtime) → 2) Lokale Engine starten → 3) Als Primärmodell wählen & speichern.",
		ko: "3단계 빠른 시작: ① 아래 '다운로드'(엔진 자동 설치) → ② '로컬 엔진 시작' → ③ '기본 모델로 설정' 후 '변경 사항 저장'.",
		es: "Inicio rápido: 1) Pulsa Descargar abajo (instala motor + modelo) → 2) Inicia el motor local → 3) Usar como principal y Guardar.",
		fr: "Démarrage rapide : 1) Téléchargez ci-dessous (moteur + modèle) → 2) Démarrez le moteur → 3) Définir en principal et Enregistrer.",
	},
	"more_presets": {
		zh: "更多预设", tw: "更多預設", en: "More", ja: "もっと見る",
		de: "Mehr", ko: "더 보기", es: "Más", fr: "Plus",
	},
	"less_presets": {
		zh: "收起", tw: "收起", en: "Less", ja: "閉じる",
		de: "Weniger", ko: "접기", es: "Menos", fr: "Moins",
	},
	"livebar_dock_label": {
		zh: "悬浮条停靠位置", tw: "懸浮列停靠位置", en: "LiveBar Dock Position", ja: "LiveBar 表示位置",
		de: "LiveBar-Position", ko: "LiveBar 도킹 위치", es: "Posición de LiveBar", fr: "Position de la LiveBar",
	},
	"dock_top_center": {
		zh: "顶部居中", tw: "頂部置中", en: "Top Center", ja: "上部中央",
		de: "Oben Mitte", ko: "상단 가운데", es: "Arriba centro", fr: "Haut centré",
	},
	"dock_bottom_center": {
		zh: "底部居中", tw: "底部置中", en: "Bottom Center", ja: "下部中央",
		de: "Unten Mitte", ko: "하단 가운데", es: "Abajo centro", fr: "Bas centré",
	},
	"dock_top_right": {
		zh: "右上角", tw: "右上角", en: "Top Right", ja: "右上",
		de: "Oben rechts", ko: "오른쪽 상단", es: "Arriba derecha", fr: "Haut droite",
	},
	"dock_top_left": {
		zh: "左上角", tw: "左上角", en: "Top Left", ja: "左上",
		de: "Oben links", ko: "왼쪽 상단", es: "Arriba izquierda", fr: "Haut gauche",
	},
	"provider_doubao_name": {
		zh: "豆包实时语音", tw: "豆包即時語音", en: "Doubao Realtime", ja: "Doubao リアルタイム",
		de: "Doubao Realtime", ko: "Doubao 실시간", es: "Doubao en vivo", fr: "Doubao temps réel",
	},
	"vendor_doubao": {
		zh: "豆包实时语音（火山语音）", tw: "豆包即時語音（火山語音）", en: "Doubao Voice (openspeech)", ja: "Doubao 音声 (openspeech)",
		de: "Doubao Voice (openspeech)", ko: "Doubao 음성 (openspeech)", es: "Doubao Voz (openspeech)", fr: "Doubao Voix (openspeech)",
	},
	"roles_doubao": {
		zh: "仅用于主实时模型（Doubao-Seed-Realtime-1.0，与火山方舟密钥隔离）",
		tw: "僅用於主即時模型（Doubao-Seed-Realtime-1.0，與火山方舟金鑰隔離）",
		en: "Primary Realtime ONLY (Doubao-Seed-Realtime-1.0, isolated from Volcengine Ark)",
		ja: "リアルタイム主モデル専用（Volcengine Ark キーとは分離）",
		de: "Nur Primär-Echtzeitmodell (von Volcengine Ark isoliert)",
		ko: "실시간 기본 모델 전용 (Volcengine Ark 키와 분리)",
		es: "Solo modelo principal en tiempo real (aislado de Volcengine Ark)",
		fr: "Modèle principal temps réel uniquement (isolé de Volcengine Ark)",
	},
	"vendor_volc_ark": {
		zh: "火山方舟（Volcengine Ark）", tw: "火山方舟（Volcengine Ark）", en: "Volcengine Ark", ja: "Volcengine Ark",
		de: "Volcengine Ark", ko: "Volcengine Ark", es: "Volcengine Ark", fr: "Volcengine Ark",
	},
	"roles_volc_ark": {
		zh: "仅用于方舟自定义 / L3 规划模型（ark.cn-beijing.volces.com）",
		tw: "僅用於方舟自訂 / L3 規劃模型（ark.cn-beijing.volces.com）",
		en: "Custom / L3 Planner on ark.cn-beijing.volces.com ONLY",
		ja: "カスタム / L3 プランナー専用（ark.cn-beijing.volces.com）",
		de: "Nur für Custom / L3 Planer auf ark.cn-beijing.volces.com",
		ko: "ark.cn-beijing.volces.com 커스텀 / L3 플래너 전용",
		es: "Solo modelos personalizados / L3 en ark.cn-beijing.volces.com",
		fr: "Modèles personnalisés / L3 sur ark.cn-beijing.volces.com uniquement",
	},
	"support_report_title": {
		zh: "脱敏诊断报告", tw: "脫敏診斷報告", en: "Sanitized Diagnostics", ja: "匿名化診断レポート",
		de: "Anonymisierte Diagnose", ko: "민감 정보 제외 진단 리포트", es: "Diagnóstico anonimizado", fr: "Diagnostic anonymisé",
	},
	"support_report_desc": {
		zh: "仅包含版本、系统架构、权限状态与密钥槽是否存在（不含任何密钥、截图、聊天或自定义域名）。",
		tw: "僅包含版本、系統架構、權限狀態與金鑰槽是否存在（不含任何金鑰、截圖、對話或自訂網域）。",
		en: "Contains only version, OS/arch, permissions, and key-slot presence (zero secrets, screenshots, transcripts, or custom hosts).",
		ja: "バージョン・OS/アーキテクチャ・権限状態・キー有無のみ含みます（キー・画面・会話・独自ホストは一切含まれません）。",
		de: "Enthält nur Version, OS/Arch, Berechtigungen und Key-Slot-Status (keine Secrets, Screenshots, Texte oder Custom-Hosts).",
		ko: "버전, OS/아키텍처, 권한 상태, 키 설정 여부만 포함됩니다 (키·스크린샷·대화·사용자 도메인 미포함).",
		es: "Solo incluye versión, SO/arquitectura, permisos y estado de claves (cero secretos, capturas, textos ni hosts).",
		fr: "Contient uniquement version, OS/arch, autorisations et état des clés (zéro secret, capture, texte ou hôte).",
	},
	"support_report_preview": {
		zh: "预览报告", tw: "預覽報告", en: "Preview JSON", ja: "プレビュー",
		de: "Vorschau", ko: "미리보기", es: "Vista previa", fr: "Aperçu JSON",
	},
	"support_report_hide": {
		zh: "隐藏预览", tw: "隱藏預覽", en: "Hide Preview", ja: "閉じる",
		de: "Ausblenden", ko: "미리보기 닫기", es: "Ocultar", fr: "Masquer",
	},
	"support_report_export": {
		zh: "导出 JSON 报告", tw: "匯出 JSON 報告", en: "Export JSON Report", ja: "JSON レポート出力",
		de: "JSON-Bericht exportieren", ko: "JSON 리포트 내보내기", es: "Exportar informe JSON", fr: "Exporter le rapport JSON",
	},
	"support_report_exported": {
		zh: "已导出脱敏诊断报告：", tw: "已匯出脫敏診斷報告：", en: "Exported sanitized report: ", ja: "匿名化レポートを保存しました: ",
		de: "Bericht exportiert: ", ko: "진단 리포트 저장 완료: ", es: "Informe exportado: ", fr: "Rapport exporté : ",
	},
	"protocol_openai_responses": {
		zh: "Responses API", tw: "Responses API", en: "Responses API", ja: "Responses API",
		de: "Responses API", ko: "Responses API", es: "Responses API", fr: "Responses API",
	},
}

func v050Label(lang Language, key string) string {
	if e, ok := v050Dict[key]; ok {
		return e.pick(lang)
	}
	return key
}

func unsavedKeyDraftHint(lang Language) string {
	return v050Label(lang, "unsaved_key_draft_hint")
}

func hideFromScreenShareCopy(lang Language) (string, string) {
	return v050Label(lang, "stealth_title"), v050Label(lang, "stealth_desc")
}
