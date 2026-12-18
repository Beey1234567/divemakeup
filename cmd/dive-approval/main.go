package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
)

//go:embed app-icon.png
var approvalAppIconPNG []byte

func approvalHeaderTitle() string {
	for _, env := range []string{"DIVE_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.ToLower(strings.TrimSpace(os.Getenv(env))); v != "" {
			if strings.HasPrefix(v, "zh") {
				return "高危操作安全确认"
			}
			break
		}
	}
	return "Security Approval Required"
}

// ApprovalPrompt is the minimal structured payload rendered by the isolated dive-approval process.
// By architecture rule (Pi P0-1 / AGENTS.md §2.3), this binary NEVER imports internal/dsl,
// internal/ui, internal/broker, internal/launcher, internal/uiclient, or any ActionProposer path.
type ApprovalPrompt struct {
	ChallengeID           string
	ChallengeNonce        string
	Epoch                 uint64
	Source                string
	TargetApp             string
	ActionSummary         string
	TypedEcho             string // Exact text to be injected (ALWAYS redacted to "<redacted>" when SensitiveRedacted is true)
	SensitiveRedacted     bool   // True when targeting password/secure input so echo is strictly "<redacted>"
	RequireScrollConfirm  bool   // Long payloads require scrolling to bottom before Approve arms (read-to-bottom)
	RequirePaintedBarrier bool   // When true, MarkPaintedFrame() must fire before arming timer unlocks Approve
	RequireExposedWindow  bool   // When true, broker 4-point exposure check must report WindowExposedOK=true
	RiskLabel             string
	ArmDelay              time.Duration
	ExpiresAt             time.Time
}

// FormatTypedEcho returns the safe same-window text echo ("<redacted>" for sensitive/password fields).
func FormatTypedEcho(raw string, sensitive bool) string {
	if sensitive {
		return "<redacted>"
	}
	return raw
}

func formatApprovalMeta(p ApprovalPrompt) string {
	return fmt.Sprintf("Source: %s | Target: %s | Risk: %s | Epoch: %d",
		p.Source, p.TargetApp, p.RiskLabel, p.Epoch)
}

// ApprovalModel guards against clickjacking, focused keyboard Enter/Space activation,
// pre-held mouse buttons across the arming window, blur/hide races, and challenge expiry.
// Signals allow ONE persistent hidden MyGo window to safely handle sequential challenges (ADR-0004).
type ApprovalModel struct {
	Prompt           ApprovalPrompt
	ShownAt          time.Time
	NowFn            func() time.Time
	MetaText         *ui.Signal[string]
	SummaryText      *ui.Signal[string]
	EchoText         *ui.Signal[string]
	NeedScrollUnlock *ui.Signal[bool]
	ScrollConfirmed  *ui.Signal[bool]
	Decided          *ui.Signal[string]
	// Scroll tracks the bounded content region so long-payload confirmation requires the CURRENT
	// challenge to actually be scrolled to its end (reset on every LoadPrompt).
	Scroll *ui.ScrollState
	// ChallengeSeq changes on every LoadPrompt so the content region repaints and records which
	// challenge its latest laid-out scroll metrics belong to.
	ChallengeSeq *ui.Signal[uint64]
	layoutGen    uint64 // challengeGen whose frame produced the current Scroll metrics
	viewMounted  bool   // true once RenderApproval has mounted a live ScrollView
	OnDecision   func(approved bool)

	armedPressActive  bool
	armedReleaseReady bool
	armedReleaseAt    time.Time
	armedReleaseGen   uint64
	challengeGen      uint64
	scrolledToBottom  bool
	paintedFrameReady bool
	windowExposedOK   bool
}

// NewApprovalModel initializes the approval model in an UNARMED state.
// The anti-clickjacking timer does NOT start until MarkShown() is invoked when the window actually appears.
func NewApprovalModel(prompt ApprovalPrompt, nowFn func() time.Time) *ApprovalModel {
	if nowFn == nil {
		nowFn = time.Now
	}
	if prompt.ArmDelay <= 0 {
		prompt.ArmDelay = 350 * time.Millisecond
	}
	prompt.TypedEcho = FormatTypedEcho(prompt.TypedEcho, prompt.SensitiveRedacted)
	return &ApprovalModel{
		Prompt:            prompt,
		NowFn:             nowFn,
		MetaText:          ui.NewSignal(formatApprovalMeta(prompt)),
		SummaryText:       ui.NewSignal(prompt.ActionSummary),
		EchoText:          ui.NewSignal(prompt.TypedEcho),
		NeedScrollUnlock:  ui.NewSignal(prompt.RequireScrollConfirm),
		ScrollConfirmed:   ui.NewSignal(false),
		Decided:           ui.NewSignal("pending"),
		Scroll:            ui.NewScrollState(),
		ChallengeSeq:      ui.NewSignal(uint64(0)),
		layoutGen:         ^uint64(0), // no frame laid out yet
		scrolledToBottom:  !prompt.RequireScrollConfirm,
		paintedFrameReady: !prompt.RequirePaintedBarrier,
		windowExposedOK:   !prompt.RequireExposedWindow,
	}
}

// LoadPrompt resets the model to a fresh UNARMED pending state for the next broker challenge.
// MUST be called on the approval window's UI thread (via w.Update or UI event handler).
func (m *ApprovalModel) LoadPrompt(prompt ApprovalPrompt) {
	if prompt.ArmDelay <= 0 {
		prompt.ArmDelay = 350 * time.Millisecond
	}
	prompt.TypedEcho = FormatTypedEcho(prompt.TypedEcho, prompt.SensitiveRedacted)
	m.challengeGen++
	m.layoutGen = ^uint64(0)
	m.Prompt = prompt
	m.ShownAt = time.Time{}
	m.scrolledToBottom = !prompt.RequireScrollConfirm
	m.paintedFrameReady = !prompt.RequirePaintedBarrier
	m.windowExposedOK = !prompt.RequireExposedWindow
	m.ResetGesture()
	m.MetaText.Set(formatApprovalMeta(prompt))
	m.SummaryText.Set(prompt.ActionSummary)
	m.EchoText.Set(prompt.TypedEcho)
	m.NeedScrollUnlock.Set(prompt.RequireScrollConfirm)
	if m.ScrollConfirmed != nil {
		m.ScrollConfirmed.Set(false)
	}
	m.Decided.Set("pending")
	if m.Scroll != nil {
		m.Scroll.ScrollTo(0, 0)
	}
	if m.ChallengeSeq != nil {
		m.ChallengeSeq.Set(m.challengeGen)
	}
}

// markContentLaidOut records that a frame for the current challenge has been laid out and painted, so
// Scroll.Y()/MaxY() now describe THIS challenge (ScrollTo and new content apply on the next layout).
func (m *ApprovalModel) markContentLaidOut() {
	m.layoutGen = m.challengeGen
}

// contentFullyRead reports whether the current challenge's content region is scrolled to its end
// (or needs no scrolling at all).
func (m *ApprovalModel) contentFullyRead() bool {
	if m.Scroll == nil || m.layoutGen != m.challengeGen {
		return false // no presented frame yet for this challenge: metrics may be the previous one's
	}
	maxY := m.Scroll.MaxY()
	return maxY <= 0.5 || m.Scroll.Y() >= maxY-2
}

// showScrollConfirmButton reports reactively whether the "Confirm Full Payload Read" button should be
// rendered at the bottom of the scroll region (true when explicitly required by the broker OR when a
// short multiline payload physically overflows the bounded viewport).
func (m *ApprovalModel) showScrollConfirmButton() bool {
	if m.ChallengeSeq != nil {
		_ = m.ChallengeSeq.Get()
	}
	if m.ScrollConfirmed != nil && m.ScrollConfirmed.Get() {
		return false
	}
	if m.NeedScrollUnlock != nil && m.NeedScrollUnlock.Get() {
		return true
	}
	if m.Prompt.RequireScrollConfirm {
		return true
	}
	return m.Scroll != nil && m.Scroll.MaxY() > 0.5
}

// requiresScrollUnlockForApprove enforces fail-closed read-to-bottom confirmation whenever the broker
// flagged a long payload OR the mounted content region physically overflows the viewport (including
// short <240B multiline payloads).
func (m *ApprovalModel) requiresScrollUnlockForApprove() bool {
	if m.ScrollConfirmed != nil && m.ScrollConfirmed.Get() {
		return false
	}
	if m.Prompt.RequireScrollConfirm {
		return true
	}
	if m.viewMounted {
		if m.layoutGen != m.challengeGen {
			return true // fail-closed until current challenge layout has been measured & painted
		}
		return m.Scroll != nil && m.Scroll.MaxY() > 0.5
	}
	return false
}

// MarkScrolledToBottom unlocks read-to-bottom long-payload approval once the user scrolled to the end.
// MUST be called on the approval window's UI thread (AGENTS §3.4).
func (m *ApprovalModel) MarkScrolledToBottom() {
	if !m.contentFullyRead() {
		return // fail-closed: the user has not actually reached the end of this challenge
	}
	m.scrolledToBottom = true
	if m.ScrollConfirmed != nil {
		m.ScrollConfirmed.Set(true)
	}
	if m.NeedScrollUnlock != nil {
		m.NeedScrollUnlock.Set(false)
	}
}

// MarkPaintedFrame satisfies the first-frame painted barrier before approval can arm.
// MUST be called on the approval window's UI thread (AGENTS §3.4).
func (m *ApprovalModel) MarkPaintedFrame() {
	m.paintedFrameReady = true
}

// SetWindowExposed records the 4-point OS WindowFromPoint exposure check verdict.
// MUST be called on the approval window's UI thread (AGENTS §3.4).
// Losing exposure clears ShownAt and gesture state so re-exposure requires a fresh show + ArmDelay settle.
func (m *ApprovalModel) SetWindowExposed(exposed bool) {
	m.windowExposedOK = exposed
	if !exposed {
		m.ShownAt = time.Time{}
		m.ResetGesture()
	}
}

// MarkHiddenOrBlurred clears pointer gesture, ShownAt, AND repaint/exposure/scroll barriers so a hidden
// or blurred approval window MUST complete a fresh show + arming + barrier cycle before approval (Pi P1-3).
func (m *ApprovalModel) MarkHiddenOrBlurred() {
	m.ShownAt = time.Time{}
	m.paintedFrameReady = !m.Prompt.RequirePaintedBarrier
	m.windowExposedOK = !m.Prompt.RequireExposedWindow
	m.scrolledToBottom = !m.Prompt.RequireScrollConfirm
	if m.ScrollConfirmed != nil {
		m.ScrollConfirmed.Set(false)
	}
	if m.NeedScrollUnlock != nil {
		m.NeedScrollUnlock.Set(m.Prompt.RequireScrollConfirm)
	}
	if m.Scroll != nil {
		m.Scroll.ScrollTo(0, 0)
	}
	m.challengeGen++
	m.layoutGen = ^uint64(0)
	if m.ChallengeSeq != nil {
		m.ChallengeSeq.Set(m.challengeGen)
	}
	m.ResetGesture()
}

// MarkShown records the monotonic timestamp when the approval window becomes visible to the user
// and clears any prior pointer gesture state.
func (m *ApprovalModel) MarkShown() {
	m.ShownAt = m.NowFn()
	m.ResetGesture()
}

// ResetGesture clears any in-progress pointer press/release state (called on blur, hide, cancel, or key events).
func (m *ApprovalModel) ResetGesture() {
	m.armedPressActive = false
	m.armedReleaseReady = false
	m.armedReleaseAt = time.Time{}
}

// Expired reports whether the prompt deadline has passed.
func (m *ApprovalModel) Expired() bool {
	if m.Prompt.ExpiresAt.IsZero() {
		return false
	}
	return !m.NowFn().Before(m.Prompt.ExpiresAt)
}

// ApproveArmed returns true only AFTER the window has been shown, painted, verified exposed,
// scrolled to bottom (if long payload), the monotonic settle window has elapsed, and not expired.
func (m *ApprovalModel) ApproveArmed() bool {
	if m.Decided.Get() != "pending" || m.ShownAt.IsZero() || m.Expired() {
		return false
	}
	if !m.paintedFrameReady || !m.windowExposedOK {
		return false
	}
	if m.requiresScrollUnlockForApprove() {
		return false
	}
	return m.NowFn().Sub(m.ShownAt) >= m.Prompt.ArmDelay
}

// Invalidate marks the pending challenge as expired/invalidated so it can never be approved.
func (m *ApprovalModel) Invalidate() {
	m.ResetGesture()
	if m.Decided.Get() == "pending" {
		m.Decided.Set("expired")
	}
}

// Reject immediately records a fail-safe rejection at any time while still pending.
func (m *ApprovalModel) Reject() {
	m.ResetGesture()
	if m.Decided.Get() != "pending" {
		return
	}
	m.Decided.Set("rejected")
	if m.OnDecision != nil {
		m.OnDecision(false)
	}
}

// HandleApprovePointer tracks a complete, fresh primary-button press-and-release gesture
// that MUST start after the window is armed and complete without cancellation.
func (m *ApprovalModel) HandleApprovePointer(ev ui.PointerEvent) {
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button == 0 && m.ApproveArmed() {
			m.armedPressActive = true
			m.armedReleaseReady = false
			m.armedReleaseAt = time.Time{}
		} else {
			// Pre-held press before arming or non-primary button is rejected.
			m.ResetGesture()
		}
	case ui.PointerRelease:
		if ev.Button == 0 && m.armedPressActive && m.ApproveArmed() {
			m.armedPressActive = false
			m.armedReleaseReady = true
			m.armedReleaseAt = m.NowFn()
			m.armedReleaseGen = m.challengeGen
		} else {
			m.ResetGesture()
		}
	case ui.PointerCancel:
		m.ResetGesture()
	}
}

// decideApprovedFromGesture commits approval ONLY when backed by a freshly verified
// armed primary-button press-and-release gesture on the Approve button.
func (m *ApprovalModel) decideApprovedFromGesture() {
	defer m.ResetGesture()
	if m.Decided.Get() != "pending" {
		return
	}
	if m.Expired() {
		m.Decided.Set("expired")
		return
	}
	if !m.armedReleaseReady || !m.ApproveArmed() || m.armedReleaseGen != m.challengeGen {
		return
	}
	// Codex P1-18: MyGo delivers PointerRelease and OnClick in separate sequential callbacks on the
	// UI thread (separated by nanoseconds/microseconds under real time.Now()). Allow a tight bounded
	// 250ms single-use gesture window bound to the exact challengeGen instead of impossible delta==0!
	elapsed := m.NowFn().Sub(m.armedReleaseAt)
	if elapsed < 0 || elapsed > 250*time.Millisecond {
		return
	}
	m.Decided.Set("approved")
	if m.OnDecision != nil {
		m.OnDecision(true)
	}
}

// ApprovalWindowOptions creates a fixed-position, standard, non-click-through security dialog.
// NEVER uses SetInputRegion, NEVER places over target coordinates, and consumes activation clicks.
func ApprovalWindowOptions(m *ApprovalModel) mygo.WindowOptions {
	pos := &mygo.Point{X: 80, Y: 80}
	return mygo.WindowOptions{
		Title:                  "Dive Makeup Security Approval",
		Width:                  460,
		Height:                 280,
		Position:               pos,
		UseContentSize:         true,
		AlwaysOnTop:            true,
		DisableResize:          true,
		ConsumeActivationClick: true,
		Content:                ui.View(func() { RenderApproval(m) }),
	}
}

var (
	// The approval surface deliberately keeps its own high-contrast "security slate + amber" identity,
	// visually unlike every model-driven Dive Makeup surface, so it cannot be mimicked by an overlay.
	approvalCard = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(s.Pad(18, 20)),
		s.Gap(12),
		s.Background(s.Hex("#0F1626")),
		s.BorderWidth(2),
		s.BorderColor(s.Hex("#F59E0B")),
	)
	approvalTitle = s.Of(
		s.FontSize(18),
		s.FontWeight(s.Semibold),
		s.LetterSpacing(-0.2),
		s.TextColor(s.Hex("#FDE68A")),
	)
	approvalMeta = s.Of(
		s.FontSize(13),
		s.LineHeight(1.45),
		s.TextColor(s.Hex("#B8C4D6")),
	)
	approvalBody = s.Of(
		s.FontSize(16),
		s.FontWeight(s.Medium),
		s.LineHeight(1.45),
		s.TextColor(s.Hex("#F8FAFC")),
	)
	approvalRow = s.Of(
		s.Width(s.Fill),
		s.Gap(10),
		s.Align(s.Center),
	)
)

// RenderApproval builds the isolated approval surface.
// Focused keyboard activation via Enter or Space is explicitly intercepted and blocked;
// approval requires a fresh armed primary-pointer press-and-release inside the button.
func RenderApproval(m *ApprovalModel) {
	m.viewMounted = true
	ui.Current().SetTheme(ui.DarkTheme())
	ui.Column().Style(approvalCard).Children(func() {
		// Variable-length content scrolls inside a bounded region so the Reject / Approve row below is
		// always fully visible and clickable, whatever the metadata or payload length.
		ui.ScrollView().TrackScroll(m.Scroll).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			// Zero-gap outer wrapper so the 0×0 layout probe never adds a ghost vertical gap above the title.
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				probe := ui.Box().Style(s.Width(0), s.Height(0)).Draw(func(_ *ui.Painter, _ ui.Rect) {
					m.markContentLaidOut()
				})
				ui.Watch(m.ChallengeSeq.Get, func(_, _ uint64) { probe.Repaint() })
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text(approvalHeaderTitle()).Style(approvalTitle)
					ui.Text(m.MetaText).Style(approvalMeta)
					ui.Text(m.SummaryText).Style(approvalBody)
					ui.Show(func() bool { return m.EchoText != nil && m.EchoText.Get() != "" }, func() {
						ui.Text(func() string { return "Payload: " + m.EchoText.Get() }).Style(approvalMeta)
					})
				})
			})
		})
		ui.Row().Style(approvalRow, s.NoShrink(true)).Children(func() {
			// Rendered in the fixed-height action row (never inside ScrollView) so the confirmation
			// button cannot inflate or perpetuate the ScrollView's measured MaxY() across challenges.
			ui.Show(func() bool { return m.showScrollConfirmButton() }, func() {
				ui.Button("Confirm Full Payload Read").
					Style(s.FontSize(12), s.Padding(s.Pad(6, 10))).
					OnClick(func() { m.MarkScrolledToBottom() })
			})
			ui.Spacer()
			ui.Button("Reject").OnClick(func() { m.Reject() })
			ui.PrimaryButton("Approve Action").
				OnKey(func(k ui.KeyEvent) bool {
					if k.Key == ui.KeyEnter || k.Key == ui.KeySpace {
						m.ResetGesture()
						return true
					}
					return false
				}).
				OnKeyUp(func(k ui.KeyEvent) bool {
					if k.Key == ui.KeyEnter || k.Key == ui.KeySpace {
						m.ResetGesture()
						return true
					}
					return false
				}).
				OnFocus(func(focused bool) {
					if !focused {
						m.ResetGesture()
					}
				}).
				OnPointer(func(ev ui.PointerEvent) {
					m.HandleApprovePointer(ev)
				}).
				OnClick(func() {
					m.decideApprovedFromGesture()
				})
		})
	})
}

func main() {
	summary := flag.String("summary", "Confirm sensitive desktop action", "Action summary")
	source := flag.String("source", "runtime", "Verified caller source")
	target := flag.String("target", "Active Window", "Target application")
	risk := flag.String("risk", "L3_high_risk", "Effective risk label")
	ticketFile := flag.String("ticket-file", "", "Optional one-shot 0600 IPC ticket file to connect to dive-broker as RoleApproval")
	ticketStdin := flag.Bool("ticket-stdin", false, "Read one-shot broker ticket path from inherited stdin pipe (zero-race launcher mode)")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	resolvedTicket := *ticketFile
	if *ticketStdin {
		p, err := ipc.ReadTicketPathFromReader(os.Stdin)
		if err != nil {
			logger.Error("failed to read approval ticket path from stdin", "err", err)
			os.Exit(1)
		}
		resolvedTicket = p
	}

	if resolvedTicket != "" {
		ticket, secret, err := ipc.ConsumeTicketFile(resolvedTicket)
		if err != nil {
			logger.Error("failed to consume approval IPC ticket", "err", err)
			os.Exit(1)
		}
		if ticket.Role != domain.RoleApproval {
			clear(secret)
			logger.Error("fail-closed: ticket role is not approval", "role", ticket.Role)
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		client, err := ipc.Dial(ctx, ticket.SocketPath, ticket.PrincipalID, secret)
		clear(secret)
		if err != nil {
			cancel()
			logger.Error("failed to dial broker IPC", "err", err)
			os.Exit(1)
		}
		if err := client.SubscribeApproval(ctx); err != nil {
			cancel()
			_ = client.Close()
			logger.Error("failed to subscribe as isolated RoleApproval", "err", err)
			os.Exit(1)
		}
		cancel()
		defer func() { _ = client.Close() }()
		logger.Info("dive-approval subscribed to persistent broker challenge stream", "principal", ticket.PrincipalID)
		runPersistentApprovalUI(client, logger)
		return
	}

	model := NewApprovalModel(ApprovalPrompt{
		ChallengeID:   "m0-poc",
		Epoch:         1,
		Source:        *source,
		TargetApp:     *target,
		ActionSummary: *summary,
		RiskLabel:     *risk,
		ExpiresAt:     time.Now().Add(45 * time.Second),
	}, time.Now)
	runSingleApprovalUI(model, logger)
}

func runPersistentApprovalUI(client *ipc.Client, logger *slog.Logger) {
	// Keep the persistent hidden approval helper out of the macOS Dock and prevent
	// startup activateIgnoringOtherApps focus stealing while idle (Audit P1-1).
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)

	model := NewApprovalModel(ApprovalPrompt{
		ChallengeID:   "idle",
		ActionSummary: "Waiting for broker challenge",
		ArmDelay:      350 * time.Millisecond,
	}, time.Now)
	model.Invalidate()

	var quitting atomic.Bool
	var activeMu sync.Mutex
	var activeChallenge *ipc.ApprovalChallengePayload

	offBeforeQuit := mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		quitting.Store(true)
	})
	defer offBeforeQuit()

	mygo.App.WhenReady(func() {
		opts := ApprovalWindowOptions(model)
		opts.Hidden = true
		w := mygo.NewWindow(opts)
		w.SetContentProtection(true)
		if len(approvalAppIconPNG) > 0 {
			_ = w.SetIcon(approvalAppIconPNG)
		}
		w.OnShow(func() {
			model.MarkShown()
		})
		w.OnBlur(func() {
			model.MarkHiddenOrBlurred()
		})
		w.OnHide(func() {
			model.MarkHiddenOrBlurred()
		})
		w.OnClose(func(e *mygo.CloseEvent) {
			if quitting.Load() {
				return
			}
			e.PreventDefault()
			model.Reject()
			w.Hide()
		})
		model.OnDecision = func(approved bool) {
			activeMu.Lock()
			ch := activeChallenge
			activeChallenge = nil
			activeMu.Unlock()
			w.Hide()
			if ch == nil {
				return
			}
			logger.Info("approval decision recorded", "approved", approved, "epoch", ch.Epoch)
			go func(c ipc.ApprovalChallengePayload, ok bool) {
				callCtx, callCancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer callCancel()
				if err := client.Call(callCtx, ipc.MsgApprovalDecision, ipc.ApprovalDecisionPayload{
					ChallengeID:     c.ChallengeID,
					ChallengeNonce:  c.ChallengeNonce,
					Epoch:           c.Epoch,
					Approved:        ok,
					SubmittedAtUnix: time.Now().UTC().UnixMilli(),
				}, nil); err != nil {
					logger.Error("failed to submit approval decision", "err", err)
				}
			}(*ch, approved)
		}

		go func() {
			for {
				select {
				case ch, ok := <-client.Challenges():
					if !ok {
						quitting.Store(true)
						w.Update(func() {
							model.Invalidate()
							w.Hide()
							mygo.App.Quit()
						})
						return
					}
					chCopy := ch
					expiresAt := time.UnixMilli(chCopy.ExpiresAtUnix)
					// Codex P1-20: Never display an already-expired challenge; immediately reject fail-closed.
					if !expiresAt.IsZero() && !time.Now().Before(expiresAt) {
						go func(c ipc.ApprovalChallengePayload) {
							callCtx, callCancel := context.WithTimeout(context.Background(), 3*time.Second)
							defer callCancel()
							_ = client.Call(callCtx, ipc.MsgApprovalDecision, ipc.ApprovalDecisionPayload{
								ChallengeID:     c.ChallengeID,
								ChallengeNonce:  c.ChallengeNonce,
								Epoch:           c.Epoch,
								Approved:        false,
								SubmittedAtUnix: time.Now().UTC().UnixMilli(),
							}, nil)
						}(chCopy)
						continue
					}
					w.Update(func() {
						activeMu.Lock()
						activeChallenge = &chCopy
						activeMu.Unlock()
						model.LoadPrompt(ApprovalPrompt{
							ChallengeID:          chCopy.ChallengeID,
							ChallengeNonce:       chCopy.ChallengeNonce,
							Epoch:                chCopy.Epoch,
							Source:               chCopy.PrincipalID,
							TargetApp:            chCopy.TargetAppID,
							ActionSummary:        chCopy.Summary,
							TypedEcho:            FormatTypedEcho(chCopy.TypedEcho, chCopy.SensitiveRedacted),
							SensitiveRedacted:    chCopy.SensitiveRedacted,
							RequireScrollConfirm: chCopy.RequireScrollConfirm,
							RiskLabel:            chCopy.EffectiveRisk.String(),
							ArmDelay:             350 * time.Millisecond,
							ExpiresAt:            expiresAt,
						})
						// Force a real hidden -> shown transition so OnShow starts the arming timer
						// strictly after the new prompt has been committed to the window (Codex P1-19).
						if w.IsVisible() {
							w.Hide()
						}
						w.Show()
						w.Focus()
					})
					// Automatically hide expired challenge without granting approval.
					if ttl := time.Until(expiresAt); ttl > 0 {
						go func(cid string, wait time.Duration) {
							timer := time.NewTimer(wait)
							defer timer.Stop()
							select {
							case <-client.Done():
								return
							case <-timer.C:
								w.Update(func() {
									activeMu.Lock()
									match := activeChallenge != nil && activeChallenge.ChallengeID == cid
									if match {
										activeChallenge = nil
									}
									activeMu.Unlock()
									if match {
										model.Invalidate()
										w.Hide()
									}
								})
							}
						}(chCopy.ChallengeID, ttl+25*time.Millisecond)
					}
				case <-client.Done():
					quitting.Store(true)
					w.Update(func() {
						model.Invalidate()
						w.Hide()
						mygo.App.Quit()
					})
					return
				}
			}
		}()
	})

	if err := mygo.App.Run(); err != nil {
		logger.Error("dive-approval exited", "err", err)
		os.Exit(1)
	}
}

func runSingleApprovalUI(model *ApprovalModel, logger *slog.Logger) {
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(ApprovalWindowOptions(model))
		w.SetContentProtection(true)
		if len(approvalAppIconPNG) > 0 {
			_ = w.SetIcon(approvalAppIconPNG)
		}
		w.OnShow(func() {
			model.MarkShown()
		})
		w.OnBlur(func() {
			model.MarkHiddenOrBlurred()
		})
		w.OnHide(func() {
			model.MarkHiddenOrBlurred()
		})
		w.OnClose(func(_ *mygo.CloseEvent) {
			model.Reject()
		})
		model.OnDecision = func(approved bool) {
			logger.Info("approval decision recorded", "approved", approved)
			w.Close()
		}
		model.MarkShown()
	})
	if err := mygo.App.Run(); err != nil {
		logger.Error("dive-approval exited", "err", err)
		os.Exit(1)
	}
}
