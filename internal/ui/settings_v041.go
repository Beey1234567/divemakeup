package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
)

// V041ControlSection holds reactive signals for v0.4.1 General & About controls:
// interactive global shortcut recorders (MyGo beta.14 ui.ShortcutRecorder) with recording-time
// global-shortcut pause, and strictly opt-in in-app GitHub Release checking (Codex P1-5, P1-11, Pi Shard 3).
type V041ControlSection struct {
	TogglePTTShortcut     *ui.Signal[ui.KeyShortcut]
	EmergencyStopShortcut *ui.Signal[ui.KeyShortcut]
	ShortcutStatusText    *ui.Signal[string]
	ShortcutStatusError   *ui.Signal[bool]

	CheckingUpdate    *ui.Signal[bool]
	UpdateStatusText  *ui.Signal[string]
	UpdateStatusError *ui.Signal[bool]
	UpdateReleaseURL  *ui.Signal[string]

	OnCheckUpdate       func(ctx context.Context) config.ReleaseCheckResult
	OnShortcutRecording func(recording bool) // Pauses/resumes active OS global shortcuts while recording (Pi Shard 3 P1-2).

	cancelMu     sync.Mutex
	updateCancel context.CancelFunc
	updatePostFn func(func())
	updateGen    atomic.Uint64
}

func parseShortcutOrDefault(acc, fallback string) ui.KeyShortcut {
	if ks, err := ui.ParseKeyShortcut(strings.TrimSpace(acc)); err == nil && !ks.IsZero() {
		return ks
	}
	if ks, err := ui.ParseKeyShortcut(fallback); err == nil {
		return ks
	}
	return ui.KeyShortcut{}
}

// NewV041ControlSection initializes shortcut recorder and update-check signals from cfg.
func NewV041ControlSection(cfg config.Config) *V041ControlSection {
	return &V041ControlSection{
		TogglePTTShortcut:     ui.NewSignal(parseShortcutOrDefault(cfg.UI.EffectiveTogglePTTHotkey(), config.DefaultTogglePTTHotkey)),
		EmergencyStopShortcut: ui.NewSignal(parseShortcutOrDefault(cfg.UI.EffectiveEmergencyStopHotkey(), config.DefaultEmergencyStopHotkey)),
		ShortcutStatusText:    ui.NewSignal(""),
		ShortcutStatusError:   ui.NewSignal(false),
		CheckingUpdate:        ui.NewSignal(false),
		UpdateStatusText:      ui.NewSignal(""),
		UpdateStatusError:     ui.NewSignal(false),
		UpdateReleaseURL:      ui.NewSignal(""),
	}
}

// SyncFromConfig refreshes shortcut signals and clears any stale checking state from authoritative config.
func (sec *V041ControlSection) SyncFromConfig(cfg config.Config) {
	if sec == nil {
		return
	}
	sec.TogglePTTShortcut.Set(parseShortcutOrDefault(cfg.UI.EffectiveTogglePTTHotkey(), config.DefaultTogglePTTHotkey))
	sec.EmergencyStopShortcut.Set(parseShortcutOrDefault(cfg.UI.EffectiveEmergencyStopHotkey(), config.DefaultEmergencyStopHotkey))
	sec.ShortcutStatusText.Set("")
	sec.ShortcutStatusError.Set(false)
	sec.CancelPendingUpdateCheck()
	sec.CheckingUpdate.Set(false)
}

// ApplyToConfig writes validated shortcut accelerators into cfg while preserving portable
// CmdOrCtrl defaults when the host-expanded binding is unchanged (Pi Shard 3 P2-1).
func (sec *V041ControlSection) ApplyToConfig(cfg *config.Config) {
	if sec == nil || cfg == nil {
		return
	}
	if ks := sec.TogglePTTShortcut.Get(); !ks.IsZero() {
		acc := ks.Accelerator()
		switch {
		case config.SameHostHotkey(acc, cfg.UI.EffectiveTogglePTTHotkey()) && strings.TrimSpace(cfg.UI.TogglePTTHotkey) != "":
			// Preserve existing portable accelerator string untouched.
		case config.SameHostHotkey(acc, config.DefaultTogglePTTHotkey):
			cfg.UI.TogglePTTHotkey = config.DefaultTogglePTTHotkey
		default:
			cfg.UI.TogglePTTHotkey = acc
		}
	} else {
		cfg.UI.TogglePTTHotkey = config.DefaultTogglePTTHotkey
	}

	if ks := sec.EmergencyStopShortcut.Get(); !ks.IsZero() {
		acc := ks.Accelerator()
		switch {
		case config.SameHostHotkey(acc, cfg.UI.EffectiveEmergencyStopHotkey()) && strings.TrimSpace(cfg.UI.EmergencyStopHotkey) != "":
			// Preserve existing portable accelerator string untouched.
		case config.SameHostHotkey(acc, config.DefaultEmergencyStopHotkey):
			cfg.UI.EmergencyStopHotkey = config.DefaultEmergencyStopHotkey
		default:
			cfg.UI.EmergencyStopHotkey = acc
		}
	} else {
		cfg.UI.EmergencyStopHotkey = config.DefaultEmergencyStopHotkey
	}
}

// CancelPendingUpdateCheck cancels any in-flight GitHub Release HTTP probe on Settings close/hide,
// advances updateGen so late responses are discarded, and resets CheckingUpdate=false so the button
// can never stay permanently stuck (Codex P1-11, Pi Shard 3 P1-3).
func (sec *V041ControlSection) CancelPendingUpdateCheck() {
	if sec == nil {
		return
	}
	sec.updateGen.Add(1)
	sec.cancelMu.Lock()
	cancel := sec.updateCancel
	post := sec.updatePostFn
	sec.updateCancel = nil
	sec.cancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
	reset := func() {
		sec.CheckingUpdate.Set(false)
	}
	if post != nil {
		post(reset)
	} else {
		reset()
	}
}

func v041Text(lang Language, key string) string {
	type tr struct{ zh, tw, en, ja, de, ko, es, fr string }
	dict := map[string]tr{
		"defaults_restored": {
			zh: "已恢复默认全局快捷键（点击“保存更改”生效）",
			tw: "已恢復預設全域快速鍵（點擊「儲存變更」生效）",
			en: "Defaults restored (click Save Changes to apply)",
			ja: "デフォルトのショートカットを復元しました（「変更を保存」で適用）",
			de: "Standardkürzel wiederhergestellt (Änderungen speichern zum Anwenden)",
			ko: "기본 단축키가 복원되었습니다(변경 사항 저장을 눌러 적용)",
			es: "Atajos predeterminados restaurados (haz clic en Guardar cambios)",
			fr: "Raccourcis par défaut restaurés (cliquez sur Enregistrer)",
		},
		"reset_btn": {
			zh: "恢复默认", tw: "恢復預設", en: "Reset Defaults", ja: "初期値に戻す",
			de: "Zurücksetzen", ko: "기본값 복원", es: "Restablecer", fr: "Réinitialiser",
		},
		"stop_not_empty": {
			zh: "紧急停止快捷键不可清空，已自动恢复默认组合。",
			tw: "緊急停止快速鍵不可清空，已自動恢復預設組合。",
			en: "Emergency Stop cannot be empty; restored default shortcut.",
			ja: "緊急停止ショートカットは空にできないため、デフォルトに戻しました。",
			de: "Not-Aus-Kürzel darf nicht leer sein; Standard wiederhergestellt.",
			ko: "긴급 중지 단축키는 비울 수 없어 기본값으로 복원되었습니다.",
			es: "La parada de emergencia no puede estar vacía; se restauró el valor predeterminado.",
			fr: "Le raccourci d'arrêt d'urgence ne peut pas être vide ; valeur par défaut restaurée.",
		},
		"shortcut_hint": {
			zh: "点击右侧快捷键框即可录制自定义按键（录制期间自动暂停现有全局快捷键并拦截系统保留键冲突）。",
			tw: "點擊右側快速鍵框即可錄製自訂按鍵（錄製期間自動暫停現有全域快速鍵並攔截系統保留鍵衝突）。",
			en: "Click a shortcut box to record a custom binding (active shortcuts pause while recording).",
			ja: "右のショートカット欄をクリックしてカスタムキーを登録します（登録中は既存のグローバルキーを一時停止）。",
			de: "Klicke auf ein Kürzelfeld, um eine eigene Kombination aufzunehmen (aktive Kürzel pausieren dabei).",
			ko: "오른쪽 단축키 상자를 클릭해 사용자 지정 키를 녹화하세요(녹화 중 기존 전역 단축키 일시 중지).",
			es: "Haz clic en un campo de atajo para grabar una combinación (los atajos activos se pausan).",
			fr: "Cliquez sur un champ de raccourci pour enregistrer une combinaison (raccourcis actifs en pause).",
		},
		"updates_title": {
			zh: "软件更新", tw: "軟體更新", en: "Software updates", ja: "ソフトウェア更新",
			de: "Software-Updates", ko: "소프트웨어 업데이트", es: "Actualizaciones", fr: "Mises à jour",
		},
		"updates_desc": {
			zh: "只在你点击时联网检查，后台不会上传或下载任何内容。",
			tw: "只在你點擊時連網檢查，背景不會上傳或下載任何內容。",
			en: "Checks GitHub only when you click. Nothing runs in the background.",
			ja: "クリックした時のみ GitHub を確認します。バックグラウンド通信は行いません。",
			de: "Prüft GitHub nur auf Klick. Im Hintergrund läuft nichts.",
			ko: "클릭할 때만 GitHub를 확인하며 백그라운드에서 실행되지 않습니다.",
			es: "Comprueba GitHub solo al hacer clic. Nada se ejecuta en segundo plano.",
			fr: "Vérifie GitHub uniquement lorsque vous cliquez. Rien ne tourne en arrière-plan.",
		},
		"check_updates": {
			zh: "检查更新", tw: "檢查更新", en: "Check for Updates", ja: "更新を確認",
			de: "Nach Updates suchen", ko: "업데이트 확인", es: "Buscar actualizaciones", fr: "Vérifier les mises à jour",
		},
		"checking": {
			zh: "检查中...", tw: "檢查中...", en: "Checking...", ja: "確認中...",
			de: "Prüfe...", ko: "확인 중...", es: "Comprobando...", fr: "Vérification...",
		},
		"open_release": {
			zh: "前往下载", tw: "前往下載", en: "Open Release", ja: "リリースを開く",
			de: "Release öffnen", ko: "릴리스 열기", es: "Abrir versión", fr: "Ouvrir la version",
		},
		"check_failed": {
			zh: "检查失败：", tw: "檢查失敗：", en: "Check failed: ", ja: "確認に失敗：",
			de: "Prüfung fehlgeschlagen: ", ko: "확인 실패: ", es: "Error al comprobar: ", fr: "Échec de la vérification : ",
		},
		"update_avail_fmt": {
			zh: "发现新版本 v%s（当前 v%s），下载后请核对 SHA256SUMS。",
			tw: "發現新版本 v%s（目前 v%s），下載後請核對 SHA256SUMS。",
			en: "Update available: v%s (current v%s). Verify SHA256SUMS before replacing.",
			ja: "新しいバージョン v%s が利用可能です（現在 v%s）。置換前に SHA256SUMS を確認してください。",
			de: "Update verfügbar: v%s (aktuell v%s). Vor dem Ersetzen SHA256SUMS prüfen.",
			ko: "새 버전 v%s 사용 가능(현재 v%s). 교체 전 SHA256SUMS를 확인하세요.",
			es: "Actualización disponible: v%s (actual v%s). Verifica SHA256SUMS antes de reemplazar.",
			fr: "Mise à jour disponible : v%s (actuelle v%s). Vérifiez SHA256SUMS avant de remplacer.",
		},
		"up_to_date_fmt": {
			zh: "已是最新版本（v%s）", tw: "已是最新版本（v%s）", en: "Up to date (v%s)",
			ja: "最新バージョンです（v%s）", de: "Auf dem neuesten Stand (v%s)",
			ko: "최신 버전입니다 (v%s)", es: "Actualizado (v%s)", fr: "À jour (v%s)",
		},
	}
	v, ok := dict[key]
	if !ok {
		return key
	}
	switch lang {
	case LangZH:
		return v.zh
	case LangZHTW:
		return v.tw
	case LangJA:
		return v.ja
	case LangDE:
		return v.de
	case LangKO:
		return v.ko
	case LangES:
		return v.es
	case LangFR:
		return v.fr
	default:
		return v.en
	}
}

func (sec *V041ControlSection) resetDefaultShortcuts(lang Language) {
	if sec == nil {
		return
	}
	sec.TogglePTTShortcut.Set(parseShortcutOrDefault(config.DefaultTogglePTTHotkey, config.DefaultTogglePTTHotkey))
	sec.EmergencyStopShortcut.Set(parseShortcutOrDefault(config.DefaultEmergencyStopHotkey, config.DefaultEmergencyStopHotkey))
	sec.ShortcutStatusError.Set(false)
	sec.ShortcutStatusText.Set(v041Text(lang, "defaults_restored"))
}

func renderInteractiveShortcutsCard(state *SettingsState, c Copy) {
	sec := state.V041
	if sec == nil {
		renderShortcutRow(c.ShortcutVoiceLabel, []string{"Cmd / Ctrl", "Shift", "Space"})
		renderGlacierDivider()
		renderShortcutRow(c.ShortcutStopLabel, []string{"Cmd / Ctrl", "Alt", "Shift", "E"})
		return
	}
	lang := state.Lang.Get()
	resetLabel := v041Text(lang, "reset_btn")

	onRec := func(recording bool) {
		if sec.OnShortcutRecording != nil {
			sec.OnShortcutRecording(recording)
		}
	}

	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
		ui.Text(c.ShortcutVoiceLabel).Style(styleBodyLabel)
		ui.Spacer()
		ui.ShortcutRecorder(sec.TogglePTTShortcut).
			Label(c.ShortcutVoiceLabel).
			OnRecording(onRec).
			Validate(func(k ui.KeyShortcut) error {
				if k.IsZero() {
					return nil
				}
				acc := k.Accelerator()
				if err := config.ValidateHotkey(acc); err != nil {
					return err
				}
				if conflict, owner := config.DetectHotkeyConflict(acc); conflict {
					return fmt.Errorf("conflicts with %s", owner)
				}
				if stop := sec.EmergencyStopShortcut.Get(); !stop.IsZero() && config.HotkeysCollide(acc, stop.Accelerator()) {
					return config.ErrHotkeyCollision
				}
				return nil
			}).
			OnChange(func() {
				sec.ShortcutStatusText.Set("")
				sec.ShortcutStatusError.Set(false)
			})
	})

	renderGlacierDivider()

	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
		ui.Text(c.ShortcutStopLabel).Style(styleBodyLabel)
		ui.Spacer()
		ui.ShortcutRecorder(sec.EmergencyStopShortcut).
			Label(c.ShortcutStopLabel).
			OnRecording(onRec).
			Validate(func(k ui.KeyShortcut) error {
				if k.IsZero() {
					return config.ErrEmptyEmergencyStopHotkey
				}
				acc := k.Accelerator()
				if err := config.ValidateEmergencyStopHotkey(acc); err != nil {
					return err
				}
				if ptt := sec.TogglePTTShortcut.Get(); !ptt.IsZero() && config.HotkeysCollide(ptt.Accelerator(), acc) {
					return config.ErrHotkeyCollision
				}
				return nil
			}).
			OnChange(func() {
				// MyGo ShortcutRecorder Backspace/Clear bypasses Validate when clearing to zero;
				// immediately restore default Emergency Stop with clear user feedback (Pi Shard 3 P2-5).
				if sec.EmergencyStopShortcut.Get().IsZero() {
					sec.EmergencyStopShortcut.Set(parseShortcutOrDefault(config.DefaultEmergencyStopHotkey, config.DefaultEmergencyStopHotkey))
					sec.ShortcutStatusError.Set(true)
					sec.ShortcutStatusText.Set(v041Text(lang, "stop_not_empty"))
					return
				}
				sec.ShortcutStatusText.Set("")
				sec.ShortcutStatusError.Set(false)
			})
	})

	renderGlacierDivider()

	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
		ui.Dynamic(func() {
			msg := strings.TrimSpace(sec.ShortcutStatusText.Get())
			if msg == "" {
				hint := v041Text(lang, "shortcut_hint")
				ui.Text(hint).Style(styleMutedCaption, style.Grow(1))
				return
			}
			col := tokStatusOKFg
			if sec.ShortcutStatusError.Get() {
				col = tokStatusDangerFg
			}
			ui.Text(msg).Style(style.FontSize(12), style.FontWeight(style.Medium), style.TextColor(col), style.Grow(1))
		})
		ui.Row().Style(styleGhostPillBtn, style.NoShrink(true)).Label(resetLabel).OnClick(func() {
			sec.resetDefaultShortcuts(lang)
		}).Children(func() {
			ui.Text(resetLabel).Style(style.FontSize(12), style.FontWeight(style.Medium), style.TextColor(tokInkPrimary), style.NoWrap(true))
		})
	})
}

func renderAboutUpdateCard(ctx *ui.Context, state *SettingsState, openURL func(string)) {
	sec := state.V041
	if sec == nil {
		return
	}
	lang := state.Lang.Get()
	title := v041Text(lang, "updates_title")
	desc := v041Text(lang, "updates_desc")
	btnLabel := v041Text(lang, "check_updates")
	checkingLabel := v041Text(lang, "checking")
	openRelLabel := v041Text(lang, "open_release")

	post := func(fn func()) {
		if ctx != nil {
			ctx.Post(fn)
		} else {
			fn()
		}
	}
	sec.cancelMu.Lock()
	sec.updatePostFn = post
	sec.cancelMu.Unlock()

	ui.Column().Style(styleCard).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
			ui.Column().Style(style.Gap(4), style.Grow(1)).Children(func() {
				ui.Text(title).Style(style.FontSize(16), style.FontWeight(style.Semibold), style.TextColor(tokInkPrimary))
				ui.Text(desc).Style(styleBodySub)
			})
			ui.Dynamic(func() {
				checking := sec.CheckingUpdate.Get()
				lbl := btnLabel
				if checking {
					lbl = checkingLabel
				}
				ui.Row().Style(styleGhostPillBtn, style.NoShrink(true)).Label(lbl).OnClick(func() {
					if sec.CheckingUpdate.Get() {
						return
					}
					sec.CancelPendingUpdateCheck()
					myGen := sec.updateGen.Add(1)
					sec.CheckingUpdate.Set(true)
					sec.UpdateStatusError.Set(false)
					sec.UpdateStatusText.Set(checkingLabel)
					sec.UpdateReleaseURL.Set("")

					reqCtx, cancel := context.WithCancel(context.Background())
					sec.cancelMu.Lock()
					sec.updateCancel = cancel
					sec.cancelMu.Unlock()

					checker := sec.OnCheckUpdate
					if checker == nil {
						checker = func(c context.Context) config.ReleaseCheckResult {
							return config.CheckLatestReleaseOptIn(c, AppVersion, true)
						}
					}
					go func() {
						defer cancel()
						res := checker(reqCtx)
						cancelled := reqCtx.Err() != nil
						post(func() {
							// Discard late results from superseded or cancelled generations (Pi Shard 3 P1-3).
							if sec.updateGen.Load() != myGen {
								return
							}
							sec.CheckingUpdate.Set(false)
							if cancelled {
								return
							}
							if res.Error != "" {
								sec.UpdateStatusError.Set(true)
								sec.UpdateStatusText.Set(v041Text(lang, "check_failed") + res.Error)
								return
							}
							sec.UpdateStatusError.Set(false)
							if res.UpdateAvail {
								sec.UpdateReleaseURL.Set(res.ReleaseURL)
								sec.UpdateStatusText.Set(fmt.Sprintf(v041Text(lang, "update_avail_fmt"), res.LatestVersion, res.CurrentVersion))
							} else {
								sec.UpdateStatusText.Set(fmt.Sprintf(v041Text(lang, "up_to_date_fmt"), res.CurrentVersion))
							}
						})
					}()
				}).Children(func() {
					ui.Text(lbl).Style(style.FontSize(13), style.FontWeight(style.Medium), style.TextColor(tokInkPrimary), style.NoWrap(true))
				})
			})
		})

		ui.Dynamic(func() {
			msg := strings.TrimSpace(sec.UpdateStatusText.Get())
			relURL := strings.TrimSpace(sec.UpdateReleaseURL.Get())
			if msg == "" {
				return
			}
			col := tokStatusOKFg
			if sec.UpdateStatusError.Get() {
				col = tokStatusDangerFg
			}
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
				ui.Text(msg).Style(style.FontSize(12), style.FontWeight(style.Medium), style.TextColor(col), style.Grow(1))
				if relURL != "" && config.ValidateReleaseHTMLURL(relURL) == nil {
					ui.Row().Style(stylePrimaryPillBtn, style.NoShrink(true)).Label(openRelLabel).OnClick(func() {
						openURL(relURL)
					}).Children(func() {
						ui.Text(openRelLabel).Style(style.FontSize(12), style.FontWeight(style.Semibold), style.TextColor(style.Hex("#FFFFFF")), style.NoWrap(true))
					})
				}
			})
		})
	})
}

// shortcutRegistrar abstracts mygo.GlobalShortcut so two-phase atomic rebinding and rollback
// can be deterministically unit-tested (Codex P1-5, Pi Shard 3 P1-1).
type shortcutRegistrar interface {
	Register(acc string, fn func()) error
	Unregister(acc string)
}

type mygoShortcutRegistrar struct{}

func (mygoShortcutRegistrar) Register(acc string, fn func()) error {
	return mygo.GlobalShortcut.Register(acc, fn)
}

func (mygoShortcutRegistrar) Unregister(acc string) {
	mygo.GlobalShortcut.Unregister(acc)
}

// RebindGlobalShortcutAtomically registers newAcc BEFORE unregistering oldAcc when they differ,
// eliminating the race window where another process steals oldAcc during a failed swap (Codex P1-5).
func RebindGlobalShortcutAtomically(reg shortcutRegistrar, oldAcc, newAcc string, fn func()) (activeAcc string, err error) {
	oldAcc = strings.TrimSpace(oldAcc)
	newAcc = strings.TrimSpace(newAcc)
	if newAcc == "" {
		return oldAcc, errors.New("shortcut: empty target accelerator")
	}
	if (oldAcc == newAcc && oldAcc != "") || (oldAcc != "" && config.SameHostHotkey(oldAcc, newAcc)) {
		return oldAcc, nil
	}
	if err := reg.Register(newAcc, fn); err != nil {
		// Old binding was NEVER unregistered — remains active and intact.
		return oldAcc, err
	}
	if oldAcc != "" && oldAcc != newAcc {
		reg.Unregister(oldAcc)
	}
	return newAcc, nil
}

// RebindGlobalShortcutPairAtomically performs a true two-phase commit across BOTH Toggle PTT and
// Emergency Stop shortcuts (Pi Shard 3 P1-1):
//  1. Validates the pair (format, OS-reserved conflict, mutual collision).
//  2. Phase 1: Registers any newly changed shortcut(s) BEFORE unregistering any old shortcut;
//     if the second registration fails, immediately rolls back the first new registration so BOTH
//     old bindings remain intact with zero partial state drift.
//  3. Phase 2: Only after BOTH registrations succeed, unregisters replaced old shortcut(s).
func RebindGlobalShortcutPairAtomically(
	reg shortcutRegistrar,
	oldPTT, oldStop, newPTT, newStop string,
	pttFn, stopFn func(),
) (activePTT, activeStop string, err error) {
	oldPTT = strings.TrimSpace(oldPTT)
	oldStop = strings.TrimSpace(oldStop)
	newPTT = strings.TrimSpace(newPTT)
	newStop = strings.TrimSpace(newStop)
	if err := config.ValidateHotkeyPair(newPTT, newStop); err != nil {
		return oldPTT, oldStop, err
	}
	if newPTT == "" {
		newPTT = config.DefaultTogglePTTHotkey
	}
	if newStop == "" {
		newStop = config.DefaultEmergencyStopHotkey
	}

	pttSame := oldPTT != "" && (oldPTT == newPTT || config.SameHostHotkey(oldPTT, newPTT))
	stopSame := oldStop != "" && (oldStop == newStop || config.SameHostHotkey(oldStop, newStop))

	// Special case: user swaps PTT and Stop with each other (newPTT == oldStop || newStop == oldPTT).
	// Unregister only the overlapping old slot(s) and re-register atomically with full rollback on error.
	crossSwap := (!pttSame && oldStop != "" && config.SameHostHotkey(newPTT, oldStop)) ||
		(!stopSame && oldPTT != "" && config.SameHostHotkey(newStop, oldPTT))
	if crossSwap {
		if oldPTT != "" {
			reg.Unregister(oldPTT)
		}
		if oldStop != "" {
			reg.Unregister(oldStop)
		}
		if err := reg.Register(newPTT, pttFn); err != nil {
			if oldPTT != "" {
				_ = reg.Register(oldPTT, pttFn)
			}
			if oldStop != "" {
				_ = reg.Register(oldStop, stopFn)
			}
			return oldPTT, oldStop, err
		}
		if err := reg.Register(newStop, stopFn); err != nil {
			reg.Unregister(newPTT)
			if oldPTT != "" {
				_ = reg.Register(oldPTT, pttFn)
			}
			if oldStop != "" {
				_ = reg.Register(oldStop, stopFn)
			}
			return oldPTT, oldStop, err
		}
		return newPTT, newStop, nil
	}

	// Standard two-phase commit: register BOTH new shortcuts BEFORE unregistering ANY old shortcut.
	registeredNewPTT := false
	if !pttSame {
		if err := reg.Register(newPTT, pttFn); err != nil {
			return oldPTT, oldStop, err
		}
		registeredNewPTT = true
	}
	if !stopSame {
		if err := reg.Register(newStop, stopFn); err != nil {
			if registeredNewPTT {
				reg.Unregister(newPTT)
			}
			return oldPTT, oldStop, err
		}
	}

	// Phase 2: Both registrations succeeded — now unregister replaced old bindings cleanly.
	if !pttSame && oldPTT != "" {
		reg.Unregister(oldPTT)
	}
	if !stopSame && oldStop != "" {
		reg.Unregister(oldStop)
	}

	finalPTT := oldPTT
	if !pttSame {
		finalPTT = newPTT
	}
	finalStop := oldStop
	if !stopSame {
		finalStop = newStop
	}
	return finalPTT, finalStop, nil
}
