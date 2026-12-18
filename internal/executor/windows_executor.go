//go:build windows

package executor

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"structs"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/web-casa/divemakeup/internal/broker"
	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	inputMouse    uint32 = 0
	inputKeyboard uint32 = 1

	mouseEventfMove        uint32 = 0x0001
	mouseEventfLeftDown    uint32 = 0x0002
	mouseEventfLeftUp      uint32 = 0x0004
	mouseEventfRightDown   uint32 = 0x0008
	mouseEventfRightUp     uint32 = 0x0010
	mouseEventfMiddleDown  uint32 = 0x0020
	mouseEventfMiddleUp    uint32 = 0x0040
	mouseEventfWheel       uint32 = 0x0800
	mouseEventfHWheel      uint32 = 0x1000
	mouseEventfVirtualDesk uint32 = 0x4000
	mouseEventfAbsolute    uint32 = 0x8000

	keyEventfExtendedKey uint32 = 0x0001
	keyEventfKeyUp       uint32 = 0x0002
	keyEventfUnicode     uint32 = 0x0004

	smXVirtualScreen  uintptr = 76
	smYVirtualScreen  uintptr = 77
	smCXVirtualScreen uintptr = 78
	smCYVirtualScreen uintptr = 79

	swRestore uintptr = 9

	wheelDelta int32 = 120
)

var (
	modUser32                     = windows.NewLazySystemDLL("user32.dll")
	procSendInput                 = modUser32.NewProc("SendInput")
	procGetSystemMetrics          = modUser32.NewProc("GetSystemMetrics")
	procGetCursorPos              = modUser32.NewProc("GetCursorPos")
	procSetProcessDpiAwarenessCtx = modUser32.NewProc("SetProcessDpiAwarenessContext")
	procIsWindow                  = modUser32.NewProc("IsWindow")
	procGetWindowThreadProcessId  = modUser32.NewProc("GetWindowThreadProcessId")
	procSetForegroundWindow       = modUser32.NewProc("SetForegroundWindow")
	procGetForegroundWindow       = modUser32.NewProc("GetForegroundWindow")
	procIsIconic                  = modUser32.NewProc("IsIconic")
	procShowWindow                = modUser32.NewProc("ShowWindow")
	winDpiInitOnce                sync.Once
)

// winMouseInput matches Win32 MOUSEINPUT on 64-bit Windows (windows/amd64 & windows/arm64).
type winMouseInput struct {
	_         structs.HostLayout
	DX        int32
	DY        int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	_pad      uint32
	ExtraInfo uintptr
}

// winKeybdInput matches Win32 KEYBDINPUT on 64-bit Windows (padded to match union size 32 bytes).
type winKeybdInput struct {
	_         structs.HostLayout
	VK        uint16
	Scan      uint16
	Flags     uint32
	Time      uint32
	_pad0     uint32
	ExtraInfo uintptr
	_pad1     uintptr
}

// winInput matches the exact 40-byte 64-bit Win32 INPUT structure (type uint32 + 4B pad + 32B union).
type winInput struct {
	_     structs.HostLayout
	Type  uint32
	_pad  uint32
	Union [32]byte
}

type winPoint struct {
	_ structs.HostLayout
	X int32
	Y int32
}

// Compile-time 64-bit Windows SendInput ABI layout guards.
var (
	_ [40 - unsafe.Sizeof(winInput{})]byte
	_ [unsafe.Sizeof(winInput{}) - 40]byte
	_ [8 - unsafe.Offsetof(winInput{}.Union)]byte
	_ [unsafe.Offsetof(winInput{}.Union) - 8]byte
	_ [32 - unsafe.Sizeof(winMouseInput{})]byte
	_ [32 - unsafe.Sizeof(winKeybdInput{})]byte
)

func initWindowsDPIAwareness() {
	winDpiInitOnce.Do(func() {
		// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
		const dpiAwarenessContextPerMonitorAwareV2 = ^uintptr(3)
		if procSetProcessDpiAwarenessCtx.Find() == nil {
			_, _, _ = procSetProcessDpiAwarenessCtx.Call(dpiAwarenessContextPerMonitorAwareV2)
		}
	})
}

type windowsExecutor struct {
	opts Options
}

func newNativeExecutor(opts Options) broker.Executor {
	initWindowsDPIAwareness()
	return &windowsExecutor{opts: opts}
}

func (e *windowsExecutor) setAutomation(active bool) {
	if e.opts.OnAutomationState != nil {
		e.opts.OnAutomationState(active)
	}
}

func (e *windowsExecutor) currentLocation() domain.Point {
	var pt winPoint
	r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if r == 0 {
		return domain.Point{}
	}
	return domain.Point{X: float64(pt.X), Y: float64(pt.Y)}
}

func (e *windowsExecutor) virtualDesktopBounds() (vx, vy, vw, vh int) {
	x, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	y, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	w, _, _ := procGetSystemMetrics.Call(smCXVirtualScreen)
	h, _, _ := procGetSystemMetrics.Call(smCYVirtualScreen)
	return int(int32(x)), int(int32(y)), int(int32(w)), int(int32(h))
}

func (e *windowsExecutor) sendInputs(inputs []winInput) error {
	if len(inputs) == 0 {
		return nil
	}
	sent, _, callErr := procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(winInput{}),
	)
	if int(sent) != len(inputs) {
		return fmt.Errorf("%w: SendInput delivered %d/%d events (%v)", ErrInputBlockedUIPI, sent, len(inputs), callErr)
	}
	return nil
}

func makeMouseInput(dx, dy int32, mouseData, flags uint32, extra uintptr) winInput {
	in := winInput{Type: inputMouse}
	mi := (*winMouseInput)(unsafe.Pointer(&in.Union[0]))
	mi.DX = dx
	mi.DY = dy
	mi.MouseData = mouseData
	mi.Flags = flags
	mi.ExtraInfo = extra
	return in
}

func makeKeyInput(vk, scan uint16, flags uint32, extra uintptr) winInput {
	in := winInput{Type: inputKeyboard}
	ki := (*winKeybdInput)(unsafe.Pointer(&in.Union[0]))
	ki.VK = vk
	ki.Scan = scan
	ki.Flags = flags
	ki.ExtraInfo = extra
	return in
}

func (e *windowsExecutor) moveTo(ctx context.Context, to domain.Point, preset domain.SpeedPreset) error {
	vx, vy, vw, vh := e.virtualDesktopBounds()
	from := e.currentLocation()
	pts, stepDelay := InterpolatePath(from, to, preset)
	if e.opts.StepIntervalOverride > 0 {
		stepDelay = e.opts.StepIntervalOverride
	}
	for i, pt := range pts {
		if err := ctx.Err(); err != nil {
			return err
		}
		nx, ny, err := NormalizeVirtualDesktopCoords(pt, vx, vy, vw, vh)
		if err != nil {
			return err
		}
		in := makeMouseInput(nx, ny, 0, mouseEventfMove|mouseEventfAbsolute|mouseEventfVirtualDesk, uintptr(e.opts.SourceTag))
		if err := e.sendInputs([]winInput{in}); err != nil {
			return err
		}
		if i < len(pts)-1 && stepDelay > 0 {
			if err := sleepContext(ctx, stepDelay); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *windowsExecutor) Execute(ctx context.Context, act domain.Action) (domain.Outcome, error) {
	if err := ctx.Err(); err != nil {
		return domain.OutcomeNotStarted, err
	}
	initWindowsDPIAwareness()

	e.setAutomation(true)
	defer e.setAutomation(false)
	extra := uintptr(e.opts.SourceTag)

	switch act.Kind {
	case domain.ActionMove:
		if err := e.moveTo(ctx, act.TargetPoint, act.Speed); err != nil {
			return domain.OutcomeFailed, err
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionClick, domain.ActionDoubleClick, domain.ActionRightClick:
		if err := e.moveTo(ctx, act.TargetPoint, act.Speed); err != nil {
			return domain.OutcomeFailed, err
		}
		downFlag, upFlag := winMouseFlags(act.MouseButton)
		if act.Kind == domain.ActionRightClick {
			downFlag, upFlag = mouseEventfRightDown, mouseEventfRightUp
		}
		clicks := 1
		if act.Kind == domain.ActionDoubleClick {
			clicks = 2
		}
		for i := 0; i < clicks; i++ {
			if err := ctx.Err(); err != nil {
				return domain.OutcomeUnknown, err
			}
			if err := e.sendInputs([]winInput{makeMouseInput(0, 0, 0, downFlag, extra)}); err != nil {
				return domain.OutcomeFailed, err
			}
			if act.Hold && i == clicks-1 {
				return domain.OutcomeSubmitted, nil
			}
			if err := e.sendInputs([]winInput{makeMouseInput(0, 0, 0, upFlag, extra)}); err != nil {
				return domain.OutcomeUnknown, err
			}
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionDrag:
		if err := e.moveTo(ctx, act.TargetPoint, act.Speed); err != nil {
			return domain.OutcomeFailed, err
		}
		if err := e.sendInputs([]winInput{makeMouseInput(0, 0, 0, mouseEventfLeftDown, extra)}); err != nil {
			return domain.OutcomeFailed, err
		}
		if err := e.moveTo(ctx, act.EndPoint, act.Speed); err != nil {
			_ = e.sendInputs([]winInput{makeMouseInput(0, 0, 0, mouseEventfLeftUp, extra)})
			return domain.OutcomeUnknown, err
		}
		if !act.Hold {
			if err := e.sendInputs([]winInput{makeMouseInput(0, 0, 0, mouseEventfLeftUp, extra)}); err != nil {
				return domain.OutcomeUnknown, err
			}
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionScroll:
		// Move pointer onto verified target point before scrolling so wheel events cannot spill onto background windows (Pi P1-2).
		if act.TargetPoint.X != 0 || act.TargetPoint.Y != 0 {
			if err := e.moveTo(ctx, act.TargetPoint, act.Speed); err != nil {
				return domain.OutcomeFailed, err
			}
		}
		var batch []winInput
		if dy := int32(math.Round(act.DeltaY)); dy != 0 {
			batch = append(batch, makeMouseInput(0, 0, uint32(dy*wheelDelta), mouseEventfWheel, extra))
		}
		if dx := int32(math.Round(act.DeltaX)); dx != 0 {
			batch = append(batch, makeMouseInput(0, 0, uint32(dx*wheelDelta), mouseEventfHWheel, extra))
		}
		if err := e.sendInputs(batch); err != nil {
			return domain.OutcomeFailed, err
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionPress:
		if len(act.Keys) != 1 {
			return domain.OutcomeRejected, broker.ErrUnsupportedAction
		}
		vk, ext, ok := winVirtualKey(act.Keys[0])
		if !ok {
			return domain.OutcomeRejected, fmt.Errorf("%w: unknown windows key %q", broker.ErrUnsupportedAction, act.Keys[0])
		}
		var flags uint32
		if ext {
			flags |= keyEventfExtendedKey
		}
		if err := e.sendInputs([]winInput{makeKeyInput(vk, 0, flags, extra)}); err != nil {
			return domain.OutcomeFailed, err
		}
		if !act.Hold {
			if err := e.sendInputs([]winInput{makeKeyInput(vk, 0, flags|keyEventfKeyUp, extra)}); err != nil {
				return domain.OutcomeUnknown, err
			}
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionHotkey:
		if len(act.Keys) == 0 {
			return domain.OutcomeRejected, broker.ErrUnsupportedAction
		}
		type vkEntry struct {
			vk  uint16
			ext bool
		}
		entries := make([]vkEntry, 0, len(act.Keys))
		for _, k := range act.Keys {
			vk, ext, ok := winVirtualKey(k)
			if !ok {
				return domain.OutcomeRejected, fmt.Errorf("%w: unknown windows key %q", broker.ErrUnsupportedAction, k)
			}
			entries = append(entries, vkEntry{vk: vk, ext: ext})
		}
		batch := make([]winInput, 0, len(entries)*2)
		for _, en := range entries {
			var f uint32
			if en.ext {
				f |= keyEventfExtendedKey
			}
			batch = append(batch, makeKeyInput(en.vk, 0, f, extra))
		}
		if !act.Hold {
			for i := len(entries) - 1; i >= 0; i-- {
				f := keyEventfKeyUp
				if entries[i].ext {
					f |= keyEventfExtendedKey
				}
				batch = append(batch, makeKeyInput(entries[i].vk, 0, f, extra))
			}
		}
		if err := e.sendInputs(batch); err != nil {
			return domain.OutcomeFailed, err
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionText:
		u16 := utf16.Encode([]rune(act.Text))
		batch := make([]winInput, 0, len(u16)*2)
		for _, code := range u16 {
			batch = append(batch,
				makeKeyInput(0, code, keyEventfUnicode, extra),
				makeKeyInput(0, code, keyEventfUnicode|keyEventfKeyUp, extra),
			)
		}
		if err := e.sendInputs(batch); err != nil {
			return domain.OutcomeFailed, err
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionFocusWindow:
		if err := e.focusWindow(ctx, act.TargetWindowID, act.TargetPID); err != nil {
			return domain.OutcomeFailed, err
		}
		return domain.OutcomeSubmitted, nil

	default:
		return domain.OutcomeRejected, broker.ErrUnsupportedAction
	}
}

func parseWindowsHWND(raw string) (uintptr, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("windows focus: empty target window id")
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "hwnd:") {
		s = strings.TrimSpace(s[5:])
	}
	v, err := strconv.ParseUint(s, 0, 64)
	if err != nil || v == 0 {
		return 0, fmt.Errorf("windows focus: invalid hwnd %q", raw)
	}
	return uintptr(v), nil
}

// focusWindow verifies live HWND + authoritative TargetPID ownership before activating and
// requires post-focus GetForegroundWindow() + PID confirmation fail-closed (v0.5.1 Batch 3.2).
func (e *windowsExecutor) focusWindow(ctx context.Context, windowID string, targetPID int) error {
	if targetPID <= 0 {
		return fmt.Errorf("windows focus: missing broker-authoritative target_pid")
	}
	hwnd, err := parseWindowsHWND(windowID)
	if err != nil {
		return err
	}
	if r, _, _ := procIsWindow.Call(hwnd); r == 0 {
		return fmt.Errorf("windows focus: target hwnd is no longer a valid window")
	}
	var actualPID uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&actualPID)))
	if actualPID == 0 || actualPID != uint32(targetPID) {
		return fmt.Errorf("windows focus: hwnd pid mismatch (want=%d got=%d)", targetPID, actualPID)
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)

	deadline := time.Now().Add(120 * time.Millisecond)
	for {
		fg, _, _ := procGetForegroundWindow.Call()
		if fg == hwnd {
			var fgPID uint32
			_, _, _ = procGetWindowThreadProcessId.Call(fg, uintptr(unsafe.Pointer(&fgPID)))
			if fgPID == uint32(targetPID) {
				return nil
			}
		}
		if time.Now().After(deadline) {
			break
		}
		if err := sleepContext(ctx, 10*time.Millisecond); err != nil {
			return err
		}
	}
	return fmt.Errorf("windows focus: foreground verification failed for target pid %d", targetPID)
}

func (e *windowsExecutor) ReleaseKey(key string) error {
	vk, ext, ok := winVirtualKey(key)
	if !ok {
		return fmt.Errorf("%w: unknown windows key %q", broker.ErrInvalidInputToken, key)
	}
	e.setAutomation(true)
	defer e.setAutomation(false)
	flags := keyEventfKeyUp
	if ext {
		flags |= keyEventfExtendedKey
	}
	return e.sendInputs([]winInput{makeKeyInput(vk, 0, flags, uintptr(e.opts.SourceTag))})
}

func (e *windowsExecutor) ReleaseButton(button string) error {
	_, upFlag := winMouseFlags(button)
	e.setAutomation(true)
	defer e.setAutomation(false)
	return e.sendInputs([]winInput{makeMouseInput(0, 0, 0, upFlag, uintptr(e.opts.SourceTag))})
}

func winMouseFlags(name string) (down, up uint32) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "right":
		return mouseEventfRightDown, mouseEventfRightUp
	case "middle":
		return mouseEventfMiddleDown, mouseEventfMiddleUp
	default:
		return mouseEventfLeftDown, mouseEventfLeftUp
	}
}

var winKeyMap = map[string]struct {
	vk  uint16
	ext bool
}{
	"backspace": {0x08, false}, "tab": {0x09, false}, "enter": {0x0D, false}, "return": {0x0D, false},
	"shift": {0x10, false}, "lshift": {0xA0, false}, "rshift": {0xA1, true}, "shiftleft": {0xA0, false}, "shiftright": {0xA1, true},
	"ctrl": {0x11, false}, "control": {0x11, false}, "lctrl": {0xA2, false}, "rctrl": {0xA3, true}, "controlleft": {0xA2, false}, "controlright": {0xA3, true},
	"alt": {0x12, false}, "option": {0x12, false}, "lalt": {0xA4, false}, "ralt": {0xA5, true}, "altleft": {0xA4, false}, "altright": {0xA5, true},
	"capslock": {0x14, false}, "escape": {0x1B, false}, "esc": {0x1B, false}, "space": {0x20, false},
	"pageup": {0x21, true}, "pagedown": {0x22, true}, "end": {0x23, true}, "home": {0x24, true},
	"left": {0x25, true}, "up": {0x26, true}, "right": {0x27, true}, "down": {0x28, true},
	"delete": {0x2E, true}, "del": {0x2E, true},
	"cmd": {0x5B, true}, "command": {0x5B, true}, "meta": {0x5B, true}, "super": {0x5B, true}, "win": {0x5B, true},
	"lcmd": {0x5B, true}, "rcmd": {0x5C, true}, "metaleft": {0x5B, true}, "metaright": {0x5C, true},
	"f1": {0x70, false}, "f2": {0x71, false}, "f3": {0x72, false}, "f4": {0x73, false},
	"f5": {0x74, false}, "f6": {0x75, false}, "f7": {0x76, false}, "f8": {0x77, false},
	"f9": {0x78, false}, "f10": {0x79, false}, "f11": {0x7A, false}, "f12": {0x7B, false},
}

func winVirtualKey(token string) (uint16, bool, bool) {
	t := strings.ToLower(strings.TrimSpace(token))
	if entry, ok := winKeyMap[t]; ok {
		return entry.vk, entry.ext, true
	}
	if len(t) == 1 {
		ch := t[0]
		if ch >= 'a' && ch <= 'z' {
			return uint16('A' + (ch - 'a')), false, true
		}
		if ch >= '0' && ch <= '9' {
			return uint16(ch), false, true
		}
	}
	return 0, false, false
}
