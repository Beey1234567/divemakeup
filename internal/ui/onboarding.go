package ui

import (
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/engine/tutor"
)

// localizedPermissionStatus translates normalized OS permission states into localized ZH/EN copy.
func localizedPermissionStatus(lang Language, raw string) string {
	c := copyFor(lang)
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "granted":
		return c.PermGranted
	case "denied":
		return c.PermDenied
	case "not_determined":
		return c.PermNotDetermined
	case "not_required":
		return c.PermNotRequired
	default:
		return c.PermUnknown
	}
}

// OnboardingUIState holds reactive Signals for the 5-step M1 read-only Onboarding wizard.
// M1 strictly requests Screen Recording + optional Microphone ONLY (never Accessibility).
type OnboardingUIState struct {
	Lang               *ui.Signal[Language]
	Theme              *ui.Signal[ThemeMode]
	ReduceMotion       *ui.Signal[bool]
	Step               *ui.Signal[control.OnboardingStep]
	ScreenPermStatus   *ui.Signal[string]
	MicPermStatus      *ui.Signal[string]
	ShowRestartButton  *ui.Signal[bool]
	ProviderReady      *ui.Signal[bool]
	CompletedSandboxes *ui.Signal[*[]string]
	StatusMessage      *ui.Signal[string]

	OnStart             func()
	OnBack              func()
	OnOpenScreenSetting func()
	OnOpenMicSetting    func()
	OnRecheckPerms      func()
	OnRestartAfterTCC   func()
	OnSkipOffline       func()
	OnContinuePerms     func()
	OnOpenSettings      func()
	OnOpenURL           func(rawURL string)
	OnContinueProvider  func()
	OnSkipProvider      func()
	OnRunSandbox        func(sandboxID string)
	OnResetGuide        func()
	OnFinish            func()
	OnContext           func(ctx *ui.Context)
}

// NewOnboardingUIState constructs OnboardingUIState synchronized with initial state.
func NewOnboardingUIState(langSig *ui.Signal[Language], initial control.OnboardingState, perms control.PermissionSnapshot) *OnboardingUIState {
	if langSig == nil {
		langSig = ui.NewSignal(LangZH)
	}
	sbCopy := slices.Clone(initial.CompletedSandboxes)
	return &OnboardingUIState{
		Lang:               langSig,
		Theme:              ui.NewSignal(ThemeLight),
		ReduceMotion:       ui.NewSignal(false),
		Step:               ui.NewSignal(initial.Step),
		ScreenPermStatus:   ui.NewSignal(perms.ScreenRecording),
		MicPermStatus:      ui.NewSignal(perms.Microphone),
		ShowRestartButton:  ui.NewSignal(false),
		ProviderReady:      ui.NewSignal(false),
		CompletedSandboxes: ui.NewSignal(&sbCopy),
		StatusMessage:      ui.NewSignal(""),
	}
}

// SetCompletedSandboxes safely updates the completed-sandboxes pointer Signal on the UI thread.
func (st *OnboardingUIState) SetCompletedSandboxes(ids []string) {
	cp := slices.Clone(ids)
	st.CompletedSandboxes.Set(&cp)
}

// OnboardingWindowOptions configures the minimalist Glacier Onboarding wizard window.
// Caller MUST apply win.SetContentProtection(true) immediately after creation.
func OnboardingWindowOptions(state *OnboardingUIState) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:          copyFor(state.Lang.Get()).OnbTitle,
		Width:          680,
		Height:         600,
		UseContentSize: true,
		Hidden:         true,
		DisableResize:  false,
		Content:        ui.View(func() { RenderOnboarding(state) }),
	}
}

var (
	onbRoot = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(tokCanvas),
	)
	onbCenterWrap = s.Of(
		s.Width(s.Fill),
		s.Padding(s.Pad(18, 40, 18, 40)),
		s.Gap(16),
		s.Align(s.Center),
	)
	onbStepBody = s.Of(
		s.Width(s.Fill),
		s.Gap(16),
		s.Align(s.Center),
		motionPageEnter,
	)
	onbHeroHeading = s.Of(
		s.FontSize(26),
		s.FontWeight(s.Semibold),
		s.TextColor(tokInkPrimary),
		s.LetterSpacing(-0.6),
		s.TextAlign(s.Center),
	)
	onbHeroSub = s.Of(
		s.FontSize(15),
		s.LineHeight(1.5),
		s.TextColor(tokInkSecondary),
		s.TextAlign(s.Center),
		s.MaxWidth(480),
	)
	onbCenteredCard = s.Of(
		styleCard,
		s.MaxWidth(540),
	)
	onbFooterRow = s.Of(
		s.Width(s.Fill),
		s.MaxWidth(540),
		s.Gap(8),
		s.Align(s.Center),
	)
)

func onboardingStepIndex(step control.OnboardingStep) int {
	switch step {
	case control.OnboardingStepWelcome:
		return 0
	case control.OnboardingStepPermissions:
		return 1
	case control.OnboardingStepProviderSetup:
		return 2
	case control.OnboardingStepPractice:
		return 3
	default:
		return 4
	}
}

func onboardingArtFor(step control.OnboardingStep) string {
	switch step {
	case control.OnboardingStepWelcome:
		return artOnbWelcome
	case control.OnboardingStepPermissions:
		return artOnbPermissions
	case control.OnboardingStepProviderSetup:
		return artOnbProvider
	case control.OnboardingStepPractice:
		return artOnbPractice
	default:
		return artOnbComplete
	}
}

func renderOnboardingProgress(step control.OnboardingStep) {
	idx := onboardingStepIndex(step)
	// Map 5 steps cleanly onto 4 progress segments (Welcome=1st, Perms=2nd, Provider=3rd, Practice/Complete=4th).
	filled := idx + 1
	if filled > 4 {
		filled = 4
	}
	ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		for i := 0; i < 4; i++ {
			col := s.LightDark(s.Hex("#DCE5F1"), s.Hex("#24344F"))
			w := float32(28)
			if i < filled {
				col = tokAccent
			}
			if i == filled-1 {
				w = 44
			}
			ui.Box().Style(s.Width(w), s.Height(5), s.Radius(3), s.Background(col), motionState)
		}
	})
}

// renderOnboardingHero shows the step's Fluent illustration (the Dive mascot), a large headline and one
// calm sentence. Steps whose content is tall use a smaller illustration so nothing scrolls at 680×600.
func renderOnboardingHero(step control.OnboardingStep, title, subtitle string, _ func() bool) {
	artH := float32(188)
	switch step {
	case control.OnboardingStepPermissions:
		artH = 140
	case control.OnboardingStepProviderSetup:
		artH = 132
	case control.OnboardingStepPractice:
		artH = 96
	}
	ui.Column().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		renderArt(onboardingArtFor(step), artH*720/440, artH)
		ui.Text(title).Style(onbHeroHeading)
		ui.Text(subtitle).Style(onbHeroSub)
	})
}

// RenderOnboarding builds the 100% Native Signals minimalist Glacier Ceramic Onboarding wizard.
func RenderOnboarding(state *OnboardingUIState) {
	ctx := ui.Current()
	mode := ThemeLight
	if state.Theme != nil {
		mode = state.Theme.Peek()
	}
	applyGlacierTheme(ctx, mode, false)
	if state.Theme != nil {
		ui.Watch(func() ThemeMode { return state.Theme.Get() }, func(next, _ ThemeMode) {
			applyGlacierTheme(ctx, next, false)
		})
	}
	if state.OnContext != nil {
		state.OnContext(ctx)
	}
	bindReduceMotion(ctx, state.ReduceMotion)

	reduceFn := func() bool {
		return state.ReduceMotion != nil && state.ReduceMotion.Get()
	}

	ui.ScrollView().Style(onbRoot).Children(func() {
		ui.Column().Style(onbCenterWrap).Children(func() {
			ui.Dynamic(func() {
				renderOnboardingProgress(state.Step.Get())
			})

			// The page entrance is keyed to the step only: settings/permission changes re-render the
			// inner Dynamic without replaying the fade-and-rise.
			ui.DynamicOn(func() control.OnboardingStep { return state.Step.Get() }, func(control.OnboardingStep) {
				ui.Column().Style(onbStepBody).Children(func() {
					ui.Dynamic(func() {
						lang := state.Lang.Get()
						c := copyFor(lang)
						step := state.Step.Get()
						switch step {
						case control.OnboardingStepWelcome:
							renderOnboardingHero(step, c.OnbWelcomeHeading, c.OnbWelcomeBody, reduceFn)

							// Three promises, each a Fluent color icon over one short line (no boxed chips).
							ui.Row().Style(s.Width(s.Fill), s.MaxWidth(540), s.Justify(s.Center), s.Gap(28), s.Padding(s.Pad(4, 0, 6, 0))).Children(func() {
								pills := []struct {
									Icon string
									Text string
								}{
									{icoValReadOnly, c.OnbValueReadOnly},
									{icoValSandbox, c.OnbValueOffline},
									{icoValStop, c.OnbValueInstantStop},
								}
								for _, p := range pills {
									ui.Column().Style(s.Gap(8), s.Align(s.Center), s.Width(140)).Children(func() {
										renderNavIcon(p.Icon, 32)
										ui.Text(p.Text).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.TextAlign(s.Center))
									})
								}
							})

							ui.Row().Style(onbFooterRow, s.Justify(s.Center)).Children(func() {
								ui.Row().Style(stylePrimaryPillBtn, s.Padding(s.Pad(12, 40))).Label(c.OnbStartBtn).OnClick(func() {
									if state.OnStart != nil {
										state.OnStart()
									} else {
										state.Step.Set(control.OnboardingStepPermissions)
									}
								}).Children(func() {
									ui.Text(c.OnbStartBtn).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
									ui.Icon(iconArrowRight).Style(s.Width(16), s.Height(16), s.TextColor(s.Hex("#FFFFFF")))
								})
							})

						case control.OnboardingStepPermissions:
							renderOnboardingHero(step, c.OnbPermHeading, c.OnbPermBody, reduceFn)

							srRaw := state.ScreenPermStatus.Get()
							micRaw := state.MicPermStatus.Get()
							srNotRequired := strings.EqualFold(strings.TrimSpace(srRaw), "not_required")
							srGranted := strings.EqualFold(strings.TrimSpace(srRaw), "granted") || srNotRequired
							micGranted := strings.EqualFold(strings.TrimSpace(micRaw), "granted") || strings.EqualFold(strings.TrimSpace(micRaw), "not_required")
							showRestart := !srGranted && (state.ShowRestartButton.Get() || runtime.GOOS == "darwin")

							srPillText := localizedPermissionStatus(lang, srRaw)
							if showRestart {
								srPillText = c.PermNeedsRestart
							}

							ui.Column().Style(onbCenteredCard).Children(func() {
								// Screen Recording Row
								ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
									renderFluentTile(icoNavScreen)
									ui.Column().Style(s.Gap(4), s.Align(s.Start)).Children(func() {
										ui.Text(c.OnbScreenStatus).Style(styleBodyLabel)
										renderStatusPill(func() string { return srPillText }, func() statusTone {
											if showRestart {
												return toneWarn
											}
											return permStatusTone(srRaw)
										})
									})
									ui.Spacer()
									if !srNotRequired {
										ui.Row().Style(styleGhostPillBtn).Label(c.OnbOpenScreenBtn).OnClick(func() {
											if state.OnOpenScreenSetting != nil {
												state.OnOpenScreenSetting()
											}
										}).Children(func() {
											ui.Text(c.OnbOpenScreenBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokAccentInk), s.NoWrap(true))
										})
									}
								})

								renderGlacierDivider()

								// Microphone Row
								ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
									renderFluentTile(icoNavVoice)
									ui.Column().Style(s.Gap(4), s.Align(s.Start)).Children(func() {
										ui.Text(c.OnbMicStatus).Style(styleBodyLabel)
										renderStatusPill(func() string { return localizedPermissionStatus(lang, micRaw) }, func() statusTone {
											return permStatusTone(micRaw)
										})
									})
									ui.Spacer()
									if micGranted {
										ui.Box().Style(s.Width(28), s.Height(28), s.Radius(14), s.Align(s.Center), s.Justify(s.Center), s.Background(tokStatusOKBg)).Children(func() {
											ui.Icon(iconCheck).Style(s.Width(14), s.Height(14), s.TextColor(tokStatusOKFg))
										})
									} else {
										ui.Row().Style(styleGhostPillBtn).Label(c.OnbOpenMicBtn).OnClick(func() {
											if state.OnOpenMicSetting != nil {
												state.OnOpenMicSetting()
											}
										}).Children(func() {
											ui.Text(c.OnbOpenMicBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
										})
									}
								})
							})

							// Clean two-zone footer: understated left links + right Recheck + ONE primary cobalt CTA
							ui.Row().Style(onbFooterRow).Children(func() {
								ui.Row().Style(styleTextLinkBtn).Label(c.OnbBackBtn).OnClick(func() {
									if state.OnBack != nil {
										state.OnBack()
									}
								}).Children(func() {
									ui.Text(c.OnbBackBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkMuted), s.NoWrap(true))
								})
								ui.Row().Style(styleTextLinkBtn).Label(c.OnbSkipOfflineBtn).OnClick(func() {
									if state.OnSkipOffline != nil {
										state.OnSkipOffline()
									}
								}).Children(func() {
									ui.Text(c.OnbSkipOfflineBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkMuted), s.NoWrap(true))
								})
								ui.Spacer()
								ui.Row().Style(styleGhostPillBtn).Label(c.OnbRecheckBtn).OnClick(func() {
									if state.OnRecheckPerms != nil {
										state.OnRecheckPerms()
									}
								}).Children(func() {
									ui.Icon(iconRefresh).Style(s.Width(13), s.Height(13), s.TextColor(tokInkSecondary))
									ui.Text(c.OnbRecheckBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkPrimary), s.NoWrap(true))
								})
								if showRestart {
									ui.Row().Style(stylePrimaryPillBtn).Label(c.OnbRestartBtn).OnClick(func() {
										if state.OnRestartAfterTCC != nil {
											state.OnRestartAfterTCC()
										}
									}).Children(func() {
										ui.Text(c.OnbRestartBtn).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
									})
									ui.Row().Style(styleTextLinkBtn).Label(c.OnbNextBtn).OnClick(func() {
										if state.OnContinuePerms != nil {
											state.OnContinuePerms()
										}
									}).Children(func() {
										ui.Text(c.OnbNextBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkSecondary), s.NoWrap(true))
									})
								} else {
									ui.Row().Style(stylePrimaryPillBtn).Label(c.OnbNextBtn).OnClick(func() {
										if state.OnContinuePerms != nil {
											state.OnContinuePerms()
										}
									}).Children(func() {
										ui.Text(c.OnbNextBtn).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
									})
								}
							})

						case control.OnboardingStepProviderSetup:
							renderOnboardingHero(step, c.OnbProviderHeading, c.OnbProviderBody, reduceFn)
							ready := state.ProviderReady != nil && state.ProviderReady.Get()

							ui.Row().Style(onbCenteredCard, s.Align(s.Center)).Children(func() {
								renderFluentTile(icoNavModels)
								ui.Column().Style(s.Gap(4), s.Grow(1), s.Align(s.Start)).Children(func() {
									ui.Text(c.NavModels).Style(styleBodyLabel)
									renderStatusPill(func() string {
										if ready {
											return c.OnbProviderReadyHint
										}
										return c.SettingsKeyNotSet
									}, func() statusTone {
										if ready {
											return toneOK
										}
										return toneWarn
									})
								})
								btnStyle := stylePrimaryPillBtn
								txtCol := s.Hex("#FFFFFF")
								if ready {
									btnStyle = styleGhostPillBtn
									txtCol = tokInkPrimary
								}
								ui.Row().Style(btnStyle).Label(c.OnbConfigureBYOKBtn).OnClick(func() {
									if state.OnOpenSettings != nil {
										state.OnOpenSettings()
									}
								}).Children(func() {
									ui.Text(c.OnbConfigureBYOKBtn).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(txtCol), s.NoWrap(true))
								})
							})

							// Beginner reassurance strip: Free-Tier APIs & $0 Built-in Local Engine shortcut
							ui.Row().Style(s.Width(s.Fill), s.MaxWidth(540), s.Padding(s.Pad(8, 12)), s.Radius(12), s.Background(tokStatusOKBg), s.BorderWidth(1), s.BorderColor(s.LightDark(s.Hex("#A7F3D0"), s.RGBA(16, 185, 129, 0.35))), s.Align(s.Center), s.Gap(10)).Children(func() {
								ui.Text(v050Label(lang, "onb_beginner_free_tip")).Style(s.FontSize(12), s.TextColor(tokStatusOKFg), s.Grow(1), s.MinWidth(0))
								ui.Row().Style(s.Padding(s.Pad(4, 10)), s.Radius(999), s.Background(tokSurface), s.BorderWidth(1), s.BorderColor(s.LightDark(s.Hex("#A7F3D0"), s.RGBA(16, 185, 129, 0.45))), s.NoShrink(true), s.Cursor(s.CursorPointer)).Label(v050Label(lang, "free_guide_btn")).OnClick(func() {
									target := config.FreeTierGuideURL(string(lang))
									if state.OnOpenURL != nil {
										state.OnOpenURL(target)
									} else if ctx != nil {
										ctx.OpenURL(target)
									}
								}).Children(func() {
									ui.Text(v050Label(lang, "free_guide_btn")).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(tokStatusOKFg), s.NoWrap(true))
								})
							})

							ui.Row().Style(onbFooterRow).Children(func() {
								ui.Row().Style(styleTextLinkBtn).Label(c.OnbBackBtn).OnClick(func() {
									if state.OnBack != nil {
										state.OnBack()
									}
								}).Children(func() {
									ui.Text(c.OnbBackBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkMuted), s.NoWrap(true))
								})
								ui.Row().Style(styleTextLinkBtn).Label(c.OnbSkipProviderBtn).OnClick(func() {
									if state.OnSkipProvider != nil {
										state.OnSkipProvider()
									}
								}).Children(func() {
									ui.Text(c.OnbSkipProviderBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkMuted), s.NoWrap(true))
								})
								ui.Spacer()
								nextStyle := styleGhostPillBtn
								nextTxt := tokInkPrimary
								if ready {
									nextStyle = stylePrimaryPillBtn
									nextTxt = s.Hex("#FFFFFF")
								}
								ui.Row().Style(nextStyle).Label(c.OnbNextBtn).OnClick(func() {
									if state.OnContinueProvider != nil {
										state.OnContinueProvider()
									} else if state.OnSkipProvider != nil {
										state.OnSkipProvider()
									}
								}).Children(func() {
									ui.Text(c.OnbNextBtn).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(nextTxt), s.NoWrap(true))
								})
							})

						case control.OnboardingStepPractice:
							renderOnboardingHero(step, c.OnbPracticeHeading, c.OnbPracticeBody, reduceFn)

							var completed []string
							if ptr := state.CompletedSandboxes.Get(); ptr != nil {
								completed = *ptr
							}
							ui.Column().Style(onbCenteredCard, s.Padding(s.Pad(14, 18)), s.Gap(12)).Children(func() {
								all := tutor.AllSandboxes()
								for i, sb := range all {
									spec := sb
									title := sandboxDisplayTitle(spec, lang)
									passed := slices.Contains(completed, spec.ID)
									if i > 0 {
										renderGlacierDivider()
									}
									ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
										renderSandboxThumb(spec.ID)
										// One calm line per sandbox: title, plus a status pill only once it is completed.
										ui.Row().Style(s.Gap(10), s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
											ui.Text(title).Style(styleBodyLabel, s.SingleLine(true), s.Ellipsis("…"))
											if passed {
												renderStatusPill(func() string { return c.OnbSandboxPassed }, func() statusTone { return toneOK })
											}
										})
										ui.Row().Style(styleGhostPillBtn).Label(c.OnbRunSandboxBtn).OnClick(func() {
											if state.OnRunSandbox != nil {
												state.OnRunSandbox(spec.ID)
											}
										}).Children(func() {
											ui.Text(c.OnbRunSandboxBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokAccentInk), s.NoWrap(true))
										})
									})
								}
							})

							ui.Row().Style(onbFooterRow).Children(func() {
								ui.Row().Style(styleTextLinkBtn).Label(c.OnbBackBtn).OnClick(func() {
									if state.OnBack != nil {
										state.OnBack()
									}
								}).Children(func() {
									ui.Text(c.OnbBackBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkMuted), s.NoWrap(true))
								})
								ui.Spacer()
								ui.Row().Style(stylePrimaryPillBtn).Label(c.OnbFinishBtn).OnClick(func() {
									if state.OnFinish != nil {
										state.OnFinish()
									} else {
										state.Step.Set(control.OnboardingStepComplete)
									}
								}).Children(func() {
									ui.Text(c.OnbFinishBtn).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
								})
							})

						default: // OnboardingStepComplete
							renderOnboardingHero(step, c.OnbFinishHeading, c.OnbFinishBody, reduceFn)

							ui.Column().Style(onbCenteredCard).Children(func() {
								renderShortcutRow(c.ShortcutVoiceLabel, []string{"Cmd / Ctrl", "Shift", "Space"})
								renderGlacierDivider()
								renderShortcutRow(c.ShortcutStopLabel, []string{"Cmd / Ctrl", "Alt", "Shift", "E"})
							})

							ui.Row().Style(onbFooterRow).Children(func() {
								ui.Row().Style(styleTextLinkBtn).Label(c.OnbResetGuideBtn).OnClick(func() {
									if state.OnResetGuide != nil {
										state.OnResetGuide()
									} else {
										state.Step.Set(control.OnboardingStepPermissions)
									}
								}).Children(func() {
									ui.Text(c.OnbResetGuideBtn).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(tokInkMuted), s.NoWrap(true))
								})
								ui.Spacer()
								ui.Row().Style(stylePrimaryPillBtn).Label(c.OnbFinishBtn).OnClick(func() {
									if state.OnFinish != nil {
										state.OnFinish()
									}
								}).Children(func() {
									ui.Text(c.OnbFinishBtn).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")), s.NoWrap(true))
								})
							})
						}
					})
				})
			})

			ui.Dynamic(func() {
				if msg := strings.TrimSpace(state.StatusMessage.Get()); msg != "" {
					ui.Row().Style(s.MaxWidth(540), s.Padding(s.Pad(8, 16)), s.Radius(12), s.Background(tokAccentSoft)).Children(func() {
						ui.Text(msg).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(tokAccentInk))
					})
				}
			})
		})
	})
}
