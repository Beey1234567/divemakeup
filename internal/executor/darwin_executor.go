//go:build darwin

package executor

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/web-casa/divemakeup/internal/broker"
	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	kCGHIDEventTap        uint32 = 0
	kCGEventLeftMouseDown uint32 = 1
	kCGEventLeftMouseUp   uint32 = 2
	kCGEventRightMouseDn  uint32 = 3
	kCGEventRightMouseUp  uint32 = 4
	kCGEventMouseMoved    uint32 = 5
	kCGEventLeftDragged   uint32 = 6
	kCGEventKeyDown       uint32 = 10
	kCGEventKeyUp         uint32 = 11
	kCGEventScrollWheel   uint32 = 22
	kCGEventOtherMouseDn  uint32 = 25
	kCGEventOtherMouseUp  uint32 = 26

	kCGMouseButtonLeft   uint32 = 0
	kCGMouseButtonRight  uint32 = 1
	kCGMouseButtonCenter uint32 = 2

	kCGEventSourceUserData         uint32 = 42
	kCGMouseEventClickState        uint32 = 1
	kCGScrollWheelEventIsCont      uint32 = 88
	kCGScrollWheelEventDeltaAxis1  uint32 = 11
	kCGScrollWheelEventDeltaAxis2  uint32 = 12
	kCGScrollWheelEventPointDelta1 uint32 = 96
	kCGScrollWheelEventPointDelta2 uint32 = 97

	kCGEventFlagMaskAlphaShift uint64 = 0x00010000
	kCGEventFlagMaskShift      uint64 = 0x00020000
	kCGEventFlagMaskControl    uint64 = 0x00040000
	kCGEventFlagMaskAlternate  uint64 = 0x00080000
	kCGEventFlagMaskCommand    uint64 = 0x00100000

	// NSApplicationActivateIgnoringOtherApps = 1 << 1 (AppKit NSRunningApplication.h).
	nsAppActivateIgnoringOtherApps uint64 = 1 << 1
	darwinActivationTimeout               = 120 * time.Millisecond
	darwinActivationPoll                  = 15 * time.Millisecond
)

type cgPoint struct {
	X float64
	Y float64
}

type darwinExecSyms struct {
	once    sync.Once
	initErr error

	cgEventCreate                func(source uintptr) uintptr
	cgEventSetType               func(event uintptr, evType uint32)
	cgEventGetLocation           func(event uintptr) cgPoint
	cgEventCreateMouseEvent      func(source uintptr, mouseType uint32, pos cgPoint, button uint32) uintptr
	cgEventCreateKeyboardEvent   func(source uintptr, virtualKey uint16, keyDown bool) uintptr
	cgEventKeyboardSetUnicodeStr func(event uintptr, length uint64, utf16Ptr *uint16)
	cgEventSetIntegerValueField  func(event uintptr, field uint32, value int64)
	cgEventSetFlags              func(event uintptr, flags uint64)
	cgEventPost                  func(tap uint32, event uintptr)
	cfRelease                    func(cf uintptr)

	// Explicit AppKit/ObjC symbols for fail-closed target PID activation (v0.5.1 Batch 1.2).
	objcGetClass        func(name string) uintptr
	selRegisterName     func(name string) uintptr
	objcMsgSendPtr      func(recv, sel uintptr) uintptr
	objcMsgSendPtrInt32 func(recv, sel uintptr, pid int32) uintptr
	objcMsgSendBool     func(recv, sel uintptr) bool
	objcMsgSendBoolU64  func(recv, sel uintptr, opts uint64) bool
	objcMsgSendInt32    func(recv, sel uintptr) int32

	clsRunningApp      uintptr
	clsWorkspace       uintptr
	selRunningWithPID  uintptr
	selIsActive        uintptr
	selActivateWithOpt uintptr
	selSharedWorkspace uintptr
	selFrontmostApp    uintptr
	selProcessID       uintptr
}

var globalDarwinExec darwinExecSyms

func (d *darwinExecSyms) init() error {
	d.once.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			d.initErr = fmt.Errorf("darwin executor: dlopen CoreGraphics: %w", err)
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			d.initErr = fmt.Errorf("darwin executor: dlopen CoreFoundation: %w", err)
			return
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			d.initErr = fmt.Errorf("darwin executor: dlopen Foundation: %w", err)
			return
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			d.initErr = fmt.Errorf("darwin executor: dlopen AppKit: %w", err)
			return
		}
		objc, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			d.initErr = fmt.Errorf("darwin executor: dlopen libobjc: %w", err)
			return
		}
		for _, item := range []struct {
			dst  any
			lib  uintptr
			name string
		}{
			{&d.cgEventCreate, cg, "CGEventCreate"},
			{&d.cgEventSetType, cg, "CGEventSetType"},
			{&d.cgEventGetLocation, cg, "CGEventGetLocation"},
			{&d.cgEventCreateMouseEvent, cg, "CGEventCreateMouseEvent"},
			{&d.cgEventCreateKeyboardEvent, cg, "CGEventCreateKeyboardEvent"},
			{&d.cgEventKeyboardSetUnicodeStr, cg, "CGEventKeyboardSetUnicodeString"},
			{&d.cgEventSetIntegerValueField, cg, "CGEventSetIntegerValueField"},
			{&d.cgEventSetFlags, cg, "CGEventSetFlags"},
			{&d.cgEventPost, cg, "CGEventPost"},
			{&d.cfRelease, cf, "CFRelease"},
			{&d.objcGetClass, objc, "objc_getClass"},
			{&d.selRegisterName, objc, "sel_registerName"},
			{&d.objcMsgSendPtr, objc, "objc_msgSend"},
			{&d.objcMsgSendPtrInt32, objc, "objc_msgSend"},
			{&d.objcMsgSendBool, objc, "objc_msgSend"},
			{&d.objcMsgSendBoolU64, objc, "objc_msgSend"},
			{&d.objcMsgSendInt32, objc, "objc_msgSend"},
		} {
			sym, sErr := purego.Dlsym(item.lib, item.name)
			if sErr != nil || sym == 0 {
				d.initErr = fmt.Errorf("darwin executor: missing symbol %s: %w", item.name, sErr)
				return
			}
			purego.RegisterFunc(item.dst, sym)
		}
		d.clsRunningApp = d.objcGetClass("NSRunningApplication")
		d.clsWorkspace = d.objcGetClass("NSWorkspace")
		d.selRunningWithPID = d.selRegisterName("runningApplicationWithProcessIdentifier:")
		d.selIsActive = d.selRegisterName("isActive")
		d.selActivateWithOpt = d.selRegisterName("activateWithOptions:")
		d.selSharedWorkspace = d.selRegisterName("sharedWorkspace")
		d.selFrontmostApp = d.selRegisterName("frontmostApplication")
		d.selProcessID = d.selRegisterName("processIdentifier")
		if d.clsRunningApp == 0 || d.clsWorkspace == 0 ||
			d.selRunningWithPID == 0 || d.selIsActive == 0 ||
			d.selActivateWithOpt == 0 || d.selSharedWorkspace == 0 ||
			d.selFrontmostApp == 0 || d.selProcessID == 0 {
			d.initErr = fmt.Errorf("darwin executor: failed to resolve AppKit NSRunningApplication/NSWorkspace runtime selectors")
			return
		}
	})
	return d.initErr
}

type darwinExecutor struct {
	opts Options
}

func newNativeExecutor(opts Options) broker.Executor {
	return &darwinExecutor{opts: opts}
}

func (e *darwinExecutor) setAutomation(active bool) {
	if e.opts.OnAutomationState != nil {
		e.opts.OnAutomationState(active)
	}
}

func (e *darwinExecutor) currentLocation() domain.Point {
	ev := globalDarwinExec.cgEventCreate(0)
	if ev == 0 {
		return domain.Point{}
	}
	defer globalDarwinExec.cfRelease(ev)
	pt := globalDarwinExec.cgEventGetLocation(ev)
	return domain.Point{X: pt.X, Y: pt.Y}
}

func (e *darwinExecutor) postEvent(ev uintptr) error {
	if ev == 0 {
		return ErrInputBlockedUIPI
	}
	if e.opts.SourceTag != 0 {
		globalDarwinExec.cgEventSetIntegerValueField(ev, kCGEventSourceUserData, int64(e.opts.SourceTag))
	}
	globalDarwinExec.cgEventPost(kCGHIDEventTap, ev)
	return nil
}

func (e *darwinExecutor) postMouse(evType uint32, pt domain.Point, btn uint32, clickCount int64) error {
	ev := globalDarwinExec.cgEventCreateMouseEvent(0, evType, cgPoint{X: pt.X, Y: pt.Y}, btn)
	if ev == 0 {
		return ErrInputBlockedUIPI
	}
	defer globalDarwinExec.cfRelease(ev)
	if clickCount > 1 {
		globalDarwinExec.cgEventSetIntegerValueField(ev, kCGMouseEventClickState, clickCount)
	}
	return e.postEvent(ev)
}

func (e *darwinExecutor) moveTo(ctx context.Context, to domain.Point, preset domain.SpeedPreset, dragged bool) error {
	from := e.currentLocation()
	pts, stepDelay := InterpolatePath(from, to, preset)
	if e.opts.StepIntervalOverride > 0 {
		stepDelay = e.opts.StepIntervalOverride
	}
	evType := kCGEventMouseMoved
	if dragged {
		evType = kCGEventLeftDragged
	}
	for i, pt := range pts {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.postMouse(evType, pt, kCGMouseButtonLeft, 1); err != nil {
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

func (e *darwinExecutor) frontmostPID() int {
	ws := globalDarwinExec.objcMsgSendPtr(globalDarwinExec.clsWorkspace, globalDarwinExec.selSharedWorkspace)
	if ws == 0 {
		return 0
	}
	app := globalDarwinExec.objcMsgSendPtr(ws, globalDarwinExec.selFrontmostApp)
	if app == 0 {
		return 0
	}
	return int(globalDarwinExec.objcMsgSendInt32(app, globalDarwinExec.selProcessID))
}

// ensureAppActivated activates the broker-verified TargetPID before posting macOS pointer/key events
// and verifies frontmost process identity fail-closed (v0.5.1 Batch 1.2).
func (e *darwinExecutor) ensureAppActivated(ctx context.Context, targetPID int) error {
	if targetPID <= 0 || targetPID > math.MaxInt32 {
		return fmt.Errorf("darwin executor: invalid target pid %d", targetPID)
	}
	app := globalDarwinExec.objcMsgSendPtrInt32(globalDarwinExec.clsRunningApp, globalDarwinExec.selRunningWithPID, int32(targetPID))
	if app == 0 {
		return fmt.Errorf("darwin executor: target pid %d is not running", targetPID)
	}
	if globalDarwinExec.objcMsgSendBool(app, globalDarwinExec.selIsActive) && e.frontmostPID() == targetPID {
		return nil
	}
	if !globalDarwinExec.objcMsgSendBoolU64(app, globalDarwinExec.selActivateWithOpt, nsAppActivateIgnoringOtherApps) {
		return fmt.Errorf("darwin executor: failed to activate target pid %d", targetPID)
	}
	deadline := time.Now().Add(darwinActivationTimeout)
	for {
		if globalDarwinExec.objcMsgSendBool(app, globalDarwinExec.selIsActive) && e.frontmostPID() == targetPID {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("darwin executor: target pid %d activation timed out (frontmost=%d)", targetPID, e.frontmostPID())
		}
		if err := sleepContext(ctx, darwinActivationPoll); err != nil {
			return err
		}
	}
}

func (e *darwinExecutor) Execute(ctx context.Context, act domain.Action) (domain.Outcome, error) {
	if err := ctx.Err(); err != nil {
		return domain.OutcomeNotStarted, err
	}
	if err := globalDarwinExec.init(); err != nil {
		return domain.OutcomeFailed, err
	}

	e.setAutomation(true)
	defer e.setAutomation(false)

	switch act.Kind {
	case domain.ActionFocusWindow:
		if err := e.ensureAppActivated(ctx, act.TargetPID); err != nil {
			return domain.OutcomeFailed, err
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionClick, domain.ActionDoubleClick, domain.ActionRightClick,
		domain.ActionDrag, domain.ActionScroll, domain.ActionPress, domain.ActionHotkey, domain.ActionText:
		if act.TargetPID > 0 {
			if err := e.ensureAppActivated(ctx, act.TargetPID); err != nil {
				return domain.OutcomeFailed, err
			}
		}
	}

	switch act.Kind {
	case domain.ActionMove:
		if err := e.moveTo(ctx, act.TargetPoint, act.Speed, false); err != nil {
			return domain.OutcomeUnknown, err
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionClick, domain.ActionDoubleClick, domain.ActionRightClick:
		if err := e.moveTo(ctx, act.TargetPoint, act.Speed, false); err != nil {
			return domain.OutcomeUnknown, err
		}
		btn, downType, upType := darwinMouseButton(act.MouseButton)
		if act.Kind == domain.ActionRightClick {
			btn, downType, upType = kCGMouseButtonRight, kCGEventRightMouseDn, kCGEventRightMouseUp
		}
		clicks := int64(1)
		if act.Kind == domain.ActionDoubleClick {
			clicks = 2
		}
		for c := int64(1); c <= clicks; c++ {
			if err := ctx.Err(); err != nil {
				return domain.OutcomeUnknown, err
			}
			if err := e.postMouse(downType, act.TargetPoint, btn, c); err != nil {
				return domain.OutcomeFailed, err
			}
			if act.Hold && c == clicks {
				return domain.OutcomeSubmitted, nil
			}
			if err := e.postMouse(upType, act.TargetPoint, btn, c); err != nil {
				return domain.OutcomeUnknown, err
			}
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionDrag:
		if err := e.moveTo(ctx, act.TargetPoint, act.Speed, false); err != nil {
			return domain.OutcomeUnknown, err
		}
		if err := e.postMouse(kCGEventLeftMouseDown, act.TargetPoint, kCGMouseButtonLeft, 1); err != nil {
			return domain.OutcomeFailed, err
		}
		if err := e.moveTo(ctx, act.EndPoint, act.Speed, true); err != nil {
			_ = e.postMouse(kCGEventLeftMouseUp, act.EndPoint, kCGMouseButtonLeft, 1)
			return domain.OutcomeUnknown, err
		}
		if !act.Hold {
			if err := e.postMouse(kCGEventLeftMouseUp, act.EndPoint, kCGMouseButtonLeft, 1); err != nil {
				return domain.OutcomeUnknown, err
			}
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionScroll:
		// Move pointer onto verified target point before scrolling so wheel events cannot spill onto background windows (Pi P1-2).
		if act.TargetPoint.X != 0 || act.TargetPoint.Y != 0 {
			if err := e.moveTo(ctx, act.TargetPoint, act.Speed, false); err != nil {
				return domain.OutcomeUnknown, err
			}
		}
		// Strictly NON-VARIADIC scroll event construction (ABI-safe on both darwin/arm64 & darwin/amd64).
		ev := globalDarwinExec.cgEventCreate(0)
		if ev == 0 {
			return domain.OutcomeFailed, ErrInputBlockedUIPI
		}
		defer globalDarwinExec.cfRelease(ev)
		globalDarwinExec.cgEventSetType(ev, kCGEventScrollWheel)
		globalDarwinExec.cgEventSetIntegerValueField(ev, kCGScrollWheelEventIsCont, 1)
		dy := int64(math.Round(act.DeltaY))
		dx := int64(math.Round(act.DeltaX))
		globalDarwinExec.cgEventSetIntegerValueField(ev, kCGScrollWheelEventDeltaAxis1, dy)
		globalDarwinExec.cgEventSetIntegerValueField(ev, kCGScrollWheelEventDeltaAxis2, dx)
		globalDarwinExec.cgEventSetIntegerValueField(ev, kCGScrollWheelEventPointDelta1, dy)
		globalDarwinExec.cgEventSetIntegerValueField(ev, kCGScrollWheelEventPointDelta2, dx)
		if err := e.postEvent(ev); err != nil {
			return domain.OutcomeFailed, err
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionPress:
		if len(act.Keys) != 1 {
			return domain.OutcomeRejected, broker.ErrUnsupportedAction
		}
		kc, ok := darwinKeycode(act.Keys[0])
		if !ok {
			return domain.OutcomeRejected, fmt.Errorf("%w: unknown darwin key %q", broker.ErrUnsupportedAction, act.Keys[0])
		}
		if err := e.postKey(kc, true, 0); err != nil {
			return domain.OutcomeFailed, err
		}
		if !act.Hold {
			if err := e.postKey(kc, false, 0); err != nil {
				return domain.OutcomeUnknown, err
			}
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionHotkey:
		if len(act.Keys) == 0 {
			return domain.OutcomeRejected, broker.ErrUnsupportedAction
		}
		var flags uint64
		codes := make([]uint16, 0, len(act.Keys))
		for _, k := range act.Keys {
			kc, ok := darwinKeycode(k)
			if !ok {
				return domain.OutcomeRejected, fmt.Errorf("%w: unknown darwin key %q", broker.ErrUnsupportedAction, k)
			}
			flags |= darwinModifierFlag(k)
			codes = append(codes, kc)
		}
		for _, kc := range codes {
			if err := ctx.Err(); err != nil {
				return domain.OutcomeUnknown, err
			}
			if err := e.postKey(kc, true, flags); err != nil {
				return domain.OutcomeUnknown, err
			}
		}
		if !act.Hold {
			for i := len(codes) - 1; i >= 0; i-- {
				if err := e.postKey(codes[i], false, flags); err != nil {
					return domain.OutcomeUnknown, err
				}
			}
		}
		return domain.OutcomeSubmitted, nil

	case domain.ActionText:
		// PeriodSubstitutionGuard: break consecutive spaces with non-coalesced pause so macOS
		// double-space auto-period substitution never corrupts injected text or mutates global prefs.
		segs := PeriodSubstitutionSegments(act.Text)
		for idx, seg := range segs {
			if err := ctx.Err(); err != nil {
				return domain.OutcomeUnknown, err
			}
			u16 := utf16.Encode([]rune(seg))
			// Chunk at 16 UTF-16 code units per CGEvent (CoreGraphics maximum reliable batch).
			for off := 0; off < len(u16); off += 16 {
				end := off + 16
				if end > len(u16) {
					end = len(u16)
				}
				chunk := u16[off:end]
				if err := e.postUnicodeChunk(chunk); err != nil {
					return domain.OutcomeUnknown, err
				}
			}
			if idx < len(segs)-1 {
				// Break macOS's double-space auto-period window between consecutive spaces.
				if err := sleepContext(ctx, 120*time.Millisecond); err != nil {
					return domain.OutcomeUnknown, err
				}
			}
		}
		return domain.OutcomeSubmitted, nil

	default:
		return domain.OutcomeRejected, broker.ErrUnsupportedAction
	}
}

func (e *darwinExecutor) postKey(kc uint16, down bool, flags uint64) error {
	ev := globalDarwinExec.cgEventCreateKeyboardEvent(0, kc, down)
	if ev == 0 {
		return ErrInputBlockedUIPI
	}
	defer globalDarwinExec.cfRelease(ev)
	if flags != 0 {
		globalDarwinExec.cgEventSetFlags(ev, flags)
	}
	return e.postEvent(ev)
}

func (e *darwinExecutor) postUnicodeChunk(chunk []uint16) error {
	if len(chunk) == 0 {
		return nil
	}
	evDown := globalDarwinExec.cgEventCreateKeyboardEvent(0, 0, true)
	if evDown == 0 {
		return ErrInputBlockedUIPI
	}
	defer globalDarwinExec.cfRelease(evDown)
	globalDarwinExec.cgEventKeyboardSetUnicodeStr(evDown, uint64(len(chunk)), (*uint16)(unsafe.Pointer(&chunk[0])))
	if err := e.postEvent(evDown); err != nil {
		return err
	}
	evUp := globalDarwinExec.cgEventCreateKeyboardEvent(0, 0, false)
	if evUp == 0 {
		return ErrInputBlockedUIPI
	}
	defer globalDarwinExec.cfRelease(evUp)
	globalDarwinExec.cgEventKeyboardSetUnicodeStr(evUp, uint64(len(chunk)), (*uint16)(unsafe.Pointer(&chunk[0])))
	return e.postEvent(evUp)
}

func (e *darwinExecutor) ReleaseKey(key string) error {
	if err := globalDarwinExec.init(); err != nil {
		return err
	}
	kc, ok := darwinKeycode(key)
	if !ok {
		return fmt.Errorf("%w: unknown darwin key %q", broker.ErrInvalidInputToken, key)
	}
	e.setAutomation(true)
	defer e.setAutomation(false)
	return e.postKey(kc, false, 0)
}

func (e *darwinExecutor) ReleaseButton(button string) error {
	if err := globalDarwinExec.init(); err != nil {
		return err
	}
	btn, _, upType := darwinMouseButton(button)
	e.setAutomation(true)
	defer e.setAutomation(false)
	return e.postMouse(upType, e.currentLocation(), btn, 1)
}

func darwinMouseButton(name string) (btn uint32, downType uint32, upType uint32) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "right":
		return kCGMouseButtonRight, kCGEventRightMouseDn, kCGEventRightMouseUp
	case "middle":
		return kCGMouseButtonCenter, kCGEventOtherMouseDn, kCGEventOtherMouseUp
	default:
		return kCGMouseButtonLeft, kCGEventLeftMouseDown, kCGEventLeftMouseUp
	}
}

func darwinModifierFlag(name string) uint64 {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "shift", "lshift", "rshift", "shiftleft", "shiftright":
		return kCGEventFlagMaskShift
	case "ctrl", "control", "lctrl", "rctrl", "controlleft", "controlright":
		return kCGEventFlagMaskControl
	case "alt", "option", "lalt", "ralt", "altleft", "altright":
		return kCGEventFlagMaskAlternate
	case "cmd", "command", "meta", "super", "lcmd", "rcmd", "metaleft", "metaright":
		return kCGEventFlagMaskCommand
	case "capslock":
		return kCGEventFlagMaskAlphaShift
	default:
		return 0
	}
}

var darwinKeyMap = map[string]uint16{
	"a": 0x00, "s": 0x01, "d": 0x02, "f": 0x03, "h": 0x04, "g": 0x05, "z": 0x06, "x": 0x07,
	"c": 0x08, "v": 0x09, "b": 0x0B, "q": 0x0C, "w": 0x0D, "e": 0x0E, "r": 0x0F, "y": 0x10,
	"t": 0x11, "1": 0x12, "2": 0x13, "3": 0x14, "4": 0x15, "6": 0x16, "5": 0x17, "=": 0x18,
	"9": 0x19, "7": 0x1A, "-": 0x1B, "8": 0x1C, "0": 0x1D, "]": 0x1E, "o": 0x1F, "u": 0x20,
	"[": 0x21, "i": 0x22, "p": 0x23, "l": 0x25, "j": 0x26, "'": 0x27, "k": 0x28, ";": 0x29,
	"\\": 0x2A, ",": 0x2B, "/": 0x2C, "n": 0x2D, "m": 0x2E, ".": 0x2F, "`": 0x32,
	"enter": 0x24, "return": 0x24, "tab": 0x30, "space": 0x31, "backspace": 0x33, "escape": 0x35, "esc": 0x35,
	"cmd": 0x37, "command": 0x37, "meta": 0x37, "super": 0x37, "lcmd": 0x37, "rcmd": 0x36, "metaleft": 0x37, "metaright": 0x36,
	"shift": 0x38, "lshift": 0x38, "rshift": 0x3C, "shiftleft": 0x38, "shiftright": 0x3C,
	"capslock": 0x39,
	"alt":      0x3A, "option": 0x3A, "lalt": 0x3A, "ralt": 0x3D, "altleft": 0x3A, "altright": 0x3D,
	"ctrl": 0x3B, "control": 0x3B, "lctrl": 0x3B, "rctrl": 0x3E, "controlleft": 0x3B, "controlright": 0x3E,
	"delete": 0x75, "del": 0x75, "home": 0x73, "end": 0x77, "pageup": 0x74, "pagedown": 0x79,
	"left": 0x7B, "right": 0x7C, "down": 0x7D, "up": 0x7E,
	"f1": 0x7A, "f2": 0x78, "f3": 0x63, "f4": 0x76, "f5": 0x60, "f6": 0x61,
	"f7": 0x62, "f8": 0x64, "f9": 0x65, "f10": 0x6D, "f11": 0x67, "f12": 0x6F,
}

func darwinKeycode(token string) (uint16, bool) {
	kc, ok := darwinKeyMap[strings.ToLower(strings.TrimSpace(token))]
	return kc, ok
}
