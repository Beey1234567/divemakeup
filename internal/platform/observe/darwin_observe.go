//go:build darwin

package observe

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"slices"
	"strconv"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"golang.org/x/sys/unix"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/privacy"
)

const (
	kCGWindowListOptionOnScreenOnly     uint32 = 1 << 0
	kCGWindowListExcludeDesktopElements uint32 = 1 << 4
	kCFStringEncodingUTF8               uint32 = 0x08000100
	kCFNumberSInt32Type                 int32  = 3
	kCFNumberSInt64Type                 int32  = 4
	kCGImageAlphaPremultipliedLast      uint32 = 1
	kCGBitmapByteOrder32Big             uint32 = 4 << 12
	kPixelFormatBGRA                    uint32 = 0x42475241 // 'BGRA'
	darwinMaxActiveDisplays                    = 32
	darwinMaxUTF8BufBytes                      = 512
	darwinMaxImageDim                          = 8192 // caps RGBA allocation <= 256 MiB
)

type cgPoint struct {
	_ structs.HostLayout
	X float64
	Y float64
}

type cgSize struct {
	_      structs.HostLayout
	Width  float64
	Height float64
}

type cgRect struct {
	_      structs.HostLayout
	Origin cgPoint
	Size   cgSize
}

// Compile-time ABI layout and offset assertions verified across darwin/arm64 & darwin/amd64 cross-builds.
var (
	_ [16 - unsafe.Sizeof(cgPoint{})]byte
	_ [unsafe.Sizeof(cgPoint{}) - 16]byte
	_ [8 - unsafe.Offsetof(cgPoint{}.Y)]byte
	_ [unsafe.Offsetof(cgPoint{}.Y) - 8]byte
	_ [16 - unsafe.Sizeof(cgSize{})]byte
	_ [unsafe.Sizeof(cgSize{}) - 16]byte
	_ [8 - unsafe.Offsetof(cgSize{}.Height)]byte
	_ [unsafe.Offsetof(cgSize{}.Height) - 8]byte
	_ [32 - unsafe.Sizeof(cgRect{})]byte
	_ [unsafe.Sizeof(cgRect{}) - 32]byte
	_ [16 - unsafe.Offsetof(cgRect{}.Size)]byte
	_ [unsafe.Offsetof(cgRect{}.Size) - 16]byte
)

type darwinSyms struct {
	once    sync.Once
	initErr error

	// CoreGraphics (strictly read-only display, window-list, and bitmap conversion APIs)
	cgGetActiveDisplayList      func(maxDisplays uint32, activeDisplays *uint32, displayCount *uint32) int32
	cgMainDisplayID             func() uint32
	cgDisplayBounds             func(display uint32) cgRect
	cgDisplayCopyDisplayMode    func(display uint32) uintptr
	cgDisplayModeGetPixelWidth  func(mode uintptr) uintptr
	cgDisplayModeGetPixelHeight func(mode uintptr) uintptr
	cgDisplayModeRelease        func(mode uintptr)
	cgDisplayRotation           func(display uint32) float64
	cgWindowListCopyWindowInfo  func(option uint32, relativeToWindow uint32) uintptr
	cgRectMakeWithDictRep       func(dict uintptr, rect *cgRect) bool
	cgImageGetWidth             func(img uintptr) uintptr
	cgImageGetHeight            func(img uintptr) uintptr
	cgImageRetain               func(img uintptr) uintptr
	cgImageRelease              func(img uintptr)
	cgColorSpaceCreateDeviceRGB func() uintptr
	cgColorSpaceRelease         func(cs uintptr)
	cgBitmapContextCreate       func(data unsafe.Pointer, width, height, bitsPerComponent, bytesPerRow uintptr, cs uintptr, bitmapInfo uint32) uintptr
	cgContextDrawImage          func(ctx uintptr, rect cgRect, img uintptr)
	cgContextRelease            func(ctx uintptr)

	// CoreFoundation
	cfRelease            func(cf uintptr)
	cfRetain             func(cf uintptr) uintptr
	cfArrayGetCount      func(arr uintptr) int64
	cfArrayGetValueAtIdx func(arr uintptr, idx int64) uintptr
	cfDictGetValue       func(dict uintptr, key uintptr) uintptr
	cfStringCreate       func(alloc uintptr, cStr *byte, enc uint32) uintptr
	cfStringGetCString   func(str uintptr, buf *byte, bufSize int64, enc uint32) bool
	cfNumberGetValue     func(num uintptr, numType int32, valPtr unsafe.Pointer) bool

	// Carbon HIToolbox (read-only secure keyboard input check)
	isSecureEventInputEnabled func() bool

	// Cached CFString dictionary keys (loaded via dlsym from CoreGraphics)
	keyWindowNumber    uintptr
	keyWindowOwnerPID  uintptr
	keyWindowLayer     uintptr
	keyWindowOwnerName uintptr
	keyWindowName      uintptr
	keyWindowBounds    uintptr

	// Cached Objective-C classes and selectors (ScreenCaptureKit + Foundation)
	clsAutoreleasePool     objc.Class
	clsMutableArray        objc.Class
	clsSCShareableContent  objc.Class
	clsSCContentFilter     objc.Class
	clsSCStreamConfig      objc.Class
	clsSCScreenshotManager objc.Class

	selAlloc             objc.SEL
	selInit              objc.SEL
	selDrain             objc.SEL
	selRetain            objc.SEL
	selRelease           objc.SEL
	selCount             objc.SEL
	selObjectAtIndex     objc.SEL
	selAddObject         objc.SEL
	selWindows           objc.SEL
	selDisplays          objc.SEL
	selDisplayID         objc.SEL
	selWindowID          objc.SEL
	selOwningApplication objc.SEL
	selProcessID         objc.SEL
	selGetShareable      objc.SEL
	selInitWithDispExcl  objc.SEL
	selSetWidth          objc.SEL
	selSetHeight         objc.SEL
	selSetPixelFormat    objc.SEL
	selSetShowsCursor    objc.SEL
	selCaptureImage      objc.SEL
	selLocalizedDesc     objc.SEL
	selUTF8String        objc.SEL
}

var globalDarwinSyms darwinSyms

func registerLibFuncSafe(fptr any, lib uintptr, name string) error {
	sym, err := purego.Dlsym(lib, name)
	if err != nil || sym == 0 {
		return fmt.Errorf("darwin: missing symbol %s: %w", name, err)
	}
	purego.RegisterFunc(fptr, sym)
	return nil
}

func (d *darwinSyms) init() error {
	d.once.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			d.initErr = fmt.Errorf("darwin: dlopen CoreGraphics: %w", err)
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			d.initErr = fmt.Errorf("darwin: dlopen CoreFoundation: %w", err)
			return
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			d.initErr = fmt.Errorf("darwin: dlopen Foundation: %w", err)
			return
		}
		carbon, err := purego.Dlopen("/System/Library/Frameworks/Carbon.framework/Carbon", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			d.initErr = fmt.Errorf("darwin: dlopen Carbon: %w", err)
			return
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/ScreenCaptureKit.framework/ScreenCaptureKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			d.initErr = fmt.Errorf("darwin: dlopen ScreenCaptureKit (requires macOS 14+): %w", err)
			return
		}

		// Register every required symbol with explicit compile-time constants so AST Gate 2b
		// verifies every symbol unconditionally without any init() exemption.
		for _, err := range []error{
			registerLibFuncSafe(&d.cgGetActiveDisplayList, cg, "CGGetActiveDisplayList"),
			registerLibFuncSafe(&d.cgMainDisplayID, cg, "CGMainDisplayID"),
			registerLibFuncSafe(&d.cgDisplayBounds, cg, "CGDisplayBounds"),
			registerLibFuncSafe(&d.cgDisplayCopyDisplayMode, cg, "CGDisplayCopyDisplayMode"),
			registerLibFuncSafe(&d.cgDisplayModeGetPixelWidth, cg, "CGDisplayModeGetPixelWidth"),
			registerLibFuncSafe(&d.cgDisplayModeGetPixelHeight, cg, "CGDisplayModeGetPixelHeight"),
			registerLibFuncSafe(&d.cgDisplayModeRelease, cg, "CGDisplayModeRelease"),
			registerLibFuncSafe(&d.cgDisplayRotation, cg, "CGDisplayRotation"),
			registerLibFuncSafe(&d.cgWindowListCopyWindowInfo, cg, "CGWindowListCopyWindowInfo"),
			registerLibFuncSafe(&d.cgRectMakeWithDictRep, cg, "CGRectMakeWithDictionaryRepresentation"),
			registerLibFuncSafe(&d.cgImageGetWidth, cg, "CGImageGetWidth"),
			registerLibFuncSafe(&d.cgImageGetHeight, cg, "CGImageGetHeight"),
			registerLibFuncSafe(&d.cgImageRetain, cg, "CGImageRetain"),
			registerLibFuncSafe(&d.cgImageRelease, cg, "CGImageRelease"),
			registerLibFuncSafe(&d.cgColorSpaceCreateDeviceRGB, cg, "CGColorSpaceCreateDeviceRGB"),
			registerLibFuncSafe(&d.cgColorSpaceRelease, cg, "CGColorSpaceRelease"),
			registerLibFuncSafe(&d.cgBitmapContextCreate, cg, "CGBitmapContextCreate"),
			registerLibFuncSafe(&d.cgContextDrawImage, cg, "CGContextDrawImage"),
			registerLibFuncSafe(&d.cgContextRelease, cg, "CGContextRelease"),
			registerLibFuncSafe(&d.cfRelease, cf, "CFRelease"),
			registerLibFuncSafe(&d.cfRetain, cf, "CFRetain"),
			registerLibFuncSafe(&d.cfArrayGetCount, cf, "CFArrayGetCount"),
			registerLibFuncSafe(&d.cfArrayGetValueAtIdx, cf, "CFArrayGetValueAtIndex"),
			registerLibFuncSafe(&d.cfDictGetValue, cf, "CFDictionaryGetValue"),
			registerLibFuncSafe(&d.cfStringCreate, cf, "CFStringCreateWithCString"),
			registerLibFuncSafe(&d.cfStringGetCString, cf, "CFStringGetCString"),
			registerLibFuncSafe(&d.cfNumberGetValue, cf, "CFNumberGetValue"),
			registerLibFuncSafe(&d.isSecureEventInputEnabled, carbon, "IsSecureEventInputEnabled"),
		} {
			if err != nil {
				d.initErr = err
				return
			}
		}

		d.keyWindowNumber = d.loadCFStringSymbol(cg, "kCGWindowNumber")
		d.keyWindowOwnerPID = d.loadCFStringSymbol(cg, "kCGWindowOwnerPID")
		d.keyWindowLayer = d.loadCFStringSymbol(cg, "kCGWindowLayer")
		d.keyWindowOwnerName = d.loadCFStringSymbol(cg, "kCGWindowOwnerName")
		d.keyWindowName = d.loadCFStringSymbol(cg, "kCGWindowName")
		d.keyWindowBounds = d.loadCFStringSymbol(cg, "kCGWindowBounds")

		d.clsAutoreleasePool = objc.GetClass("NSAutoreleasePool")
		d.clsMutableArray = objc.GetClass("NSMutableArray")
		d.clsSCShareableContent = objc.GetClass("SCShareableContent")
		d.clsSCContentFilter = objc.GetClass("SCContentFilter")
		d.clsSCStreamConfig = objc.GetClass("SCStreamConfiguration")
		d.clsSCScreenshotManager = objc.GetClass("SCScreenshotManager")

		if d.clsAutoreleasePool == 0 || d.clsMutableArray == 0 ||
			d.clsSCShareableContent == 0 || d.clsSCContentFilter == 0 ||
			d.clsSCStreamConfig == 0 || d.clsSCScreenshotManager == 0 {
			d.initErr = errors.New("darwin: ScreenCaptureKit classes unavailable (requires macOS 14+)")
			return
		}

		d.selAlloc = objc.RegisterName("alloc")
		d.selInit = objc.RegisterName("init")
		d.selDrain = objc.RegisterName("drain")
		d.selRetain = objc.RegisterName("retain")
		d.selRelease = objc.RegisterName("release")
		d.selCount = objc.RegisterName("count")
		d.selObjectAtIndex = objc.RegisterName("objectAtIndex:")
		d.selAddObject = objc.RegisterName("addObject:")
		d.selWindows = objc.RegisterName("windows")
		d.selDisplays = objc.RegisterName("displays")
		d.selDisplayID = objc.RegisterName("displayID")
		d.selWindowID = objc.RegisterName("windowID")
		d.selOwningApplication = objc.RegisterName("owningApplication")
		d.selProcessID = objc.RegisterName("processID")
		d.selGetShareable = objc.RegisterName("getShareableContentExcludingDesktopWindows:onScreenWindowsOnly:completionHandler:")
		d.selInitWithDispExcl = objc.RegisterName("initWithDisplay:excludingWindows:")
		d.selSetWidth = objc.RegisterName("setWidth:")
		d.selSetHeight = objc.RegisterName("setHeight:")
		d.selSetPixelFormat = objc.RegisterName("setPixelFormat:")
		d.selSetShowsCursor = objc.RegisterName("setShowsCursor:")
		d.selCaptureImage = objc.RegisterName("captureImageWithFilter:configuration:completionHandler:")
		d.selLocalizedDesc = objc.RegisterName("localizedDescription")
		d.selUTF8String = objc.RegisterName("UTF8String")
	})
	return d.initErr
}

func (d *darwinSyms) loadCFStringSymbol(lib uintptr, symbol string) uintptr {
	if sym, err := purego.Dlsym(lib, symbol); err == nil && sym != 0 {
		if val := *(*uintptr)(unsafe.Pointer(sym)); val != 0 {
			return val
		}
	}
	return d.makeCFString(symbol)
}

func (d *darwinSyms) makeCFString(s string) uintptr {
	raw := append([]byte(s), 0)
	return d.cfStringCreate(0, &raw[0], kCFStringEncodingUTF8)
}

func (d *darwinSyms) readCFString(cfStr uintptr) string {
	if cfStr == 0 {
		return ""
	}
	var buf [darwinMaxUTF8BufBytes]byte
	if !d.cfStringGetCString(cfStr, &buf[0], int64(len(buf)), kCFStringEncodingUTF8) {
		return ""
	}
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	return string(buf[:n])
}

func (d *darwinSyms) readCFInt64(cfNum uintptr) (int64, bool) {
	if cfNum == 0 {
		return 0, false
	}
	var out int64
	if !d.cfNumberGetValue(cfNum, kCFNumberSInt64Type, unsafe.Pointer(&out)) {
		var out32 int32
		if !d.cfNumberGetValue(cfNum, kCFNumberSInt32Type, unsafe.Pointer(&out32)) {
			return 0, false
		}
		return int64(out32), true
	}
	return out, true
}

func (d *darwinSyms) nsStringToGo(nsStr objc.ID) string {
	if nsStr == 0 {
		return ""
	}
	ptr := objc.Send[*byte](nsStr, d.selUTF8String)
	if ptr == nil {
		return ""
	}
	var out []byte
	for i := 0; i < darwinMaxUTF8BufBytes; i++ {
		b := *(*byte)(unsafe.Add(unsafe.Pointer(ptr), i))
		if b == 0 {
			break
		}
		out = append(out, b)
	}
	return string(out)
}

// nsErrorString creates a short-lived thread-local autorelease pool so it is safe to call
// from arbitrary ScreenCaptureKit completion handler threads.
func (d *darwinSyms) nsErrorString(nsErr objc.ID) string {
	if nsErr == 0 {
		return ""
	}
	var msg string
	_ = d.withAutoreleasePool(func() error {
		desc := objc.Send[objc.ID](nsErr, d.selLocalizedDesc)
		msg = d.nsStringToGo(desc)
		return nil
	})
	if msg == "" {
		return "ScreenCaptureKit error"
	}
	return msg
}

// withAutoreleasePool pins the goroutine to a single OS thread for the entire lifetime of
// NSAutoreleasePool so alloc/init and drain ALWAYS execute on the same thread's autorelease stack.
func (d *darwinSyms) withAutoreleasePool(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	pool := objc.ID(d.clsAutoreleasePool).Send(d.selAlloc).Send(d.selInit)
	if pool == 0 {
		return errors.New("darwin: failed to allocate NSAutoreleasePool")
	}
	defer pool.Send(d.selDrain)
	return fn()
}

type darwinBackend struct {
	syms *darwinSyms
}

func newPlatformBackend() platformBackend {
	return &darwinBackend{syms: &globalDarwinSyms}
}

func hostOS() string   { return runtime.GOOS }
func hostArch() string { return runtime.GOARCH }

func (b *darwinBackend) Name() string {
	return "darwin-screencapturekit"
}

func (b *darwinBackend) Close() error {
	return nil
}

func (b *darwinBackend) Displays(ctx context.Context) ([]domain.DisplayInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := b.syms.init(); err != nil {
		return nil, err
	}

	var ids [darwinMaxActiveDisplays]uint32
	var count uint32
	if rc := b.syms.cgGetActiveDisplayList(uint32(len(ids)), &ids[0], &count); rc != 0 {
		return nil, fmt.Errorf("darwin: CGGetActiveDisplayList failed (err=%d)", rc)
	}
	mainID := b.syms.cgMainDisplayID()

	out := make([]domain.DisplayInfo, 0, count)
	for i := uint32(0); i < count; i++ {
		id := ids[i]
		bounds := b.syms.cgDisplayBounds(id)
		logW, logH := bounds.Size.Width, bounds.Size.Height
		if logW <= 0 || logH <= 0 {
			continue
		}
		physW, physH := logW, logH

		if mode := b.syms.cgDisplayCopyDisplayMode(id); mode != 0 {
			pw := float64(b.syms.cgDisplayModeGetPixelWidth(mode))
			ph := float64(b.syms.cgDisplayModeGetPixelHeight(mode))
			b.syms.cgDisplayModeRelease(mode)
			if pw > 0 && ph > 0 {
				physW, physH = pw, ph
			}
		}

		scale := physW / logW
		if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
			scale = 1.0
		}
		rot := normalizeRotation(b.syms.cgDisplayRotation(id))

		// Keep Quartz logical desktop origin intact; PhysicalBounds records per-display physical pixel
		// dimensions anchored in the display's own frame without invalid cross-display origin scaling.
		out = append(out, domain.DisplayInfo{
			ID:   strconv.FormatUint(uint64(id), 10),
			Name: fmt.Sprintf("Display-%d", id),
			LogicalBounds: domain.Rect{
				X:      bounds.Origin.X,
				Y:      bounds.Origin.Y,
				Width:  logW,
				Height: logH,
			},
			PhysicalBounds: domain.Rect{
				X:      bounds.Origin.X,
				Y:      bounds.Origin.Y,
				Width:  physW,
				Height: physH,
			},
			ScaleFactor:     scale,
			RotationDegrees: rot,
			IsPrimary:       id == mainID,
		})
	}
	return out, nil
}

// ActiveDisplayID resolves macOS window ownership strictly in Quartz logical desktop coordinates
// so mixed Retina (2x) and external (1x) displays never collide in coordinate space.
func (b *darwinBackend) ActiveDisplayID(_ context.Context, displays []domain.DisplayInfo, win domain.WindowIdentity) string {
	return matchDisplayByLogicalBounds(displays, win)
}

type darwinWindowEntry struct {
	ident domain.WindowIdentity
	layer int64
}

func (b *darwinBackend) listOnScreenWindows(secureInput bool) ([]darwinWindowEntry, error) {
	arr := b.syms.cgWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly|kCGWindowListExcludeDesktopElements, 0)
	if arr == 0 {
		return nil, errors.New("darwin: CGWindowListCopyWindowInfo returned nil")
	}
	defer b.syms.cfRelease(arr)

	count := b.syms.cfArrayGetCount(arr)
	entries := make([]darwinWindowEntry, 0, count)
	type procMeta struct {
		startNano int64
		uid       uint32
		ok        bool
	}
	// Deduplicate unix.SysctlKinfoProc within this single window-list snapshot (eliminating
	// redundant syscalls across shared PIDs like WindowServer/Finder/dive with zero PID-reuse staleness).
	metaCache := make(map[int]procMeta, 32)
	for i := int64(0); i < count; i++ {
		dict := b.syms.cfArrayGetValueAtIdx(arr, i)
		if dict == 0 {
			continue
		}
		pid64, ok := b.syms.readCFInt64(b.syms.cfDictGetValue(dict, b.syms.keyWindowOwnerPID))
		if !ok || pid64 <= 0 {
			continue
		}
		winNum, ok := b.syms.readCFInt64(b.syms.cfDictGetValue(dict, b.syms.keyWindowNumber))
		if !ok || winNum <= 0 {
			continue
		}
		layer, _ := b.syms.readCFInt64(b.syms.cfDictGetValue(dict, b.syms.keyWindowLayer))

		var bounds cgRect
		if boundsDict := b.syms.cfDictGetValue(dict, b.syms.keyWindowBounds); boundsDict != 0 {
			_ = b.syms.cgRectMakeWithDictRep(boundsDict, &bounds)
		}
		if bounds.Size.Width <= 1 || bounds.Size.Height <= 1 {
			continue
		}

		pid := int(pid64)
		ownerName := b.syms.readCFString(b.syms.cfDictGetValue(dict, b.syms.keyWindowOwnerName))
		title := b.syms.readCFString(b.syms.cfDictGetValue(dict, b.syms.keyWindowName))
		pm, cached := metaCache[pid]
		if !cached {
			startNano, uid, metaOK := darwinProcessMeta(pid)
			pm = procMeta{startNano: startNano, uid: uid, ok: metaOK}
			metaCache[pid] = pm
		}
		startNano, uid, metaOK := pm.startNano, pm.uid, pm.ok
		integrity := domain.IntegrityUnknown
		if metaOK {
			if uid == 0 {
				integrity = domain.IntegrityHigh
			} else {
				integrity = domain.IntegrityMedium
			}
		}

		entries = append(entries, darwinWindowEntry{
			layer: layer,
			ident: domain.WindowIdentity{
				WindowID:             strconv.FormatInt(winNum, 10),
				PID:                  pid,
				ProcessStartUnixNano: startNano,
				AppID:                ownerName,
				Title:                title,
				Bounds: domain.Rect{
					X:      bounds.Origin.X,
					Y:      bounds.Origin.Y,
					Width:  bounds.Size.Width,
					Height: bounds.Size.Height,
				},
				Integrity:     integrity,
				IsSecureInput: secureInput,
			},
		})
	}
	return entries, nil
}

func (b *darwinBackend) ActiveWindow(ctx context.Context, excludePIDs []int) (domain.WindowIdentity, *domain.WindowIdentity, error) {
	if err := ctx.Err(); err != nil {
		return domain.WindowIdentity{}, nil, err
	}
	if err := b.syms.init(); err != nil {
		return domain.WindowIdentity{}, nil, err
	}

	secureInput := b.syms.isSecureEventInputEnabled()
	entries, err := b.listOnScreenWindows(secureInput)
	if err != nil {
		return domain.WindowIdentity{}, nil, err
	}

	var primaryWin domain.WindowIdentity
	var foundPrimary bool
	var elevatedCandidates []darwinWindowEntry

	for _, e := range entries {
		if slices.Contains(excludePIDs, e.ident.PID) {
			continue
		}
		if e.layer == 0 && !foundPrimary {
			primaryWin = e.ident
			foundPrimary = true
			break
		}
		// Only consider realistic modal/alert/dialog layers (floating/modal panel 3..25 or SecurityAgent).
		if e.layer >= 3 && e.layer <= 25 && !foundPrimary {
			elevatedCandidates = append(elevatedCandidates, e)
		}
	}

	var topModal *domain.WindowIdentity
	if foundPrimary {
		for _, c := range elevatedCandidates {
			sameOwner := c.ident.PID == primaryWin.PID
			isSystemPrompt := c.ident.Integrity == domain.IntegrityHigh
			if (sameOwner || isSystemPrompt) && rectsOverlap(c.ident.Bounds, primaryWin.Bounds) {
				m := c.ident
				m.IsModal = true
				topModal = &m
				break
			}
		}
	} else if len(elevatedCandidates) > 0 {
		m := elevatedCandidates[0].ident
		m.IsModal = true
		return m, &m, nil
	}

	if !foundPrimary {
		return domain.WindowIdentity{
			WindowID:      "desktop",
			IsSecureInput: secureInput,
			Integrity:     domain.IntegrityUnknown,
		}, nil, nil
	}
	return primaryWin, topModal, nil
}

// LookupWindow resolves a specific on-screen macOS window by WindowID via read-only CGWindowListCopyWindowInfo.
func (b *darwinBackend) LookupWindow(ctx context.Context, windowID string, excludePIDs []int) (domain.WindowIdentity, error) {
	if err := ctx.Err(); err != nil {
		return domain.WindowIdentity{}, err
	}
	if err := b.syms.init(); err != nil {
		return domain.WindowIdentity{}, err
	}
	secureInput := b.syms.isSecureEventInputEnabled()
	entries, err := b.listOnScreenWindows(secureInput)
	if err != nil {
		return domain.WindowIdentity{}, err
	}
	for _, e := range entries {
		if slices.Contains(excludePIDs, e.ident.PID) {
			continue
		}
		if e.ident.WindowID == windowID {
			return e.ident, nil
		}
	}
	return domain.WindowIdentity{}, fmt.Errorf("observe: darwin window %q not found", windowID)
}

// CaptureDisplays captures authorized displays via ScreenCaptureKit SCScreenshotManager
// while explicitly constructing an SCContentFilter excluding ALL windows belonging to
// excludePIDs or excludeWindowIDs, AND collecting background sensitive/own window regions
// so the privacy pipeline masks background password managers and unverified own windows.
func (b *darwinBackend) CaptureDisplays(
	ctx context.Context,
	displays []domain.DisplayInfo,
	excludePIDs []int,
	excludeWindowIDs []uint64,
	isSensitive SensitiveClassifier,
) ([]privacy.RawDisplayFrame, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := b.syms.init(); err != nil {
		return nil, err
	}

	secureInput := b.syms.isSecureEventInputEnabled()
	visibleWins, err := b.listOnScreenWindows(secureInput)
	if err != nil {
		return nil, err
	}

	type ownWindowRec struct {
		id     uint64
		bounds domain.Rect
	}
	var ownVisible []ownWindowRec
	var sensitiveGlobal []domain.Rect
	for _, e := range visibleWins {
		wid, _ := strconv.ParseUint(e.ident.WindowID, 10, 64)
		if slices.Contains(excludePIDs, e.ident.PID) || slices.Contains(excludeWindowIDs, wid) {
			ownVisible = append(ownVisible, ownWindowRec{id: wid, bounds: e.ident.Bounds})
			continue
		}
		if isSensitive != nil && isSensitive(e.ident) {
			sensitiveGlobal = append(sensitiveGlobal, e.ident.Bounds)
		}
	}

	var out []privacy.RawDisplayFrame
	capErr := b.syms.withAutoreleasePool(func() error {
		content, err := b.fetchShareableContent(ctx)
		if err != nil {
			return err
		}
		defer content.Send(b.syms.selRelease)

		exclArr := objc.ID(b.syms.clsMutableArray).Send(b.syms.selAlloc).Send(b.syms.selInit)
		if exclArr == 0 {
			return errors.New("darwin: failed to allocate exclusion NSMutableArray")
		}
		defer exclArr.Send(b.syms.selRelease)

		scWindows := content.Send(b.syms.selWindows)
		winCount := objc.Send[uint64](scWindows, b.syms.selCount)
		excludedWinIDs := make(map[uint64]struct{}, len(ownVisible))
		for i := uint64(0); i < winCount; i++ {
			scWin := objc.Send[objc.ID](scWindows, b.syms.selObjectAtIndex, i)
			if scWin == 0 {
				continue
			}
			wid := uint64(objc.Send[uint32](scWin, b.syms.selWindowID))
			var pid int
			if app := scWin.Send(b.syms.selOwningApplication); app != 0 {
				pid = int(objc.Send[int32](app, b.syms.selProcessID))
			}
			if slices.Contains(excludePIDs, pid) || slices.Contains(excludeWindowIDs, wid) {
				exclArr.Send(b.syms.selAddObject, scWin)
				if wid > 0 {
					excludedWinIDs[wid] = struct{}{}
				}
			}
		}

		// Compare exact WindowIDs (never window counts!) so only genuinely unmatched own windows
		// receive fallback masking, preventing an SCK-excluded full-screen transparent Overlay
		// from blacking out the entire desktop workspace.
		var unmatchedOwnGlobal []domain.Rect
		for _, ow := range ownVisible {
			if _, matched := excludedWinIDs[ow.id]; !matched {
				unmatchedOwnGlobal = append(unmatchedOwnGlobal, ow.bounds)
			}
		}

		scDisplays := content.Send(b.syms.selDisplays)
		dispCount := objc.Send[uint64](scDisplays, b.syms.selCount)
		scDispByID := make(map[string]objc.ID, dispCount)
		for i := uint64(0); i < dispCount; i++ {
			scDisp := objc.Send[objc.ID](scDisplays, b.syms.selObjectAtIndex, i)
			if scDisp == 0 {
				continue
			}
			did := objc.Send[uint32](scDisp, b.syms.selDisplayID)
			scDispByID[strconv.FormatUint(uint64(did), 10)] = scDisp
		}

		out = make([]privacy.RawDisplayFrame, 0, len(displays))
		for _, disp := range displays {
			scDisp, ok := scDispByID[disp.ID]
			if !ok {
				continue
			}
			img, err := b.captureOneDisplay(ctx, scDisp, exclArr, disp)
			if err != nil {
				return err
			}
			ib := img.Bounds()
			ownMaskRects := projectLogicalRectsToImage(unmatchedOwnGlobal, disp, ib.Dx(), ib.Dy())
			dispExcl := privacy.ExclusionConfigured
			if len(ownMaskRects) > 0 {
				dispExcl = privacy.ExclusionFallbackMasked
				// Fail closed if an unexcluded own window (such as a full-screen Overlay) covers
				// more than half the display, rather than silently uploading a blacked-out screen.
				dispArea := ib.Dx() * ib.Dy()
				for _, r := range ownMaskRects {
					if dispArea > 0 && r.Dx()*r.Dy()*2 > dispArea {
						dispExcl = privacy.ExclusionFailed
						break
					}
				}
			}
			out = append(out, privacy.RawDisplayFrame{
				Display:                disp,
				Image:                  img,
				SensitiveRegions:       projectLogicalRectsToImage(sensitiveGlobal, disp, ib.Dx(), ib.Dy()),
				OwnWindowRegions:       ownMaskRects,
				WindowBoundsInPhysical: false,
				Exclusion:              dispExcl,
			})
		}
		return nil
	})

	if capErr != nil {
		return nil, capErr
	}
	return out, nil
}

// fetchShareableContent uses a mutex-guarded single-handoff state so context cancellation returns
// immediately without blocking on a stalled completion block AND guarantees zero ObjC reference leaks.
func (b *darwinBackend) fetchShareableContent(ctx context.Context) (objc.ID, error) {
	var mu sync.Mutex
	var done bool
	var contentRes objc.ID
	var errRes error
	ready := make(chan struct{}, 1)

	block := objc.NewBlock(func(_ objc.Block, content objc.ID, nsErr objc.ID) {
		var err error
		if nsErr != 0 {
			err = errors.New(b.syms.nsErrorString(nsErr))
		} else if content == 0 {
			err = errors.New("darwin: SCShareableContent returned nil")
		}

		mu.Lock()
		if done {
			// Caller already timed out; do NOT retain content so ScreenCaptureKit releases it cleanly.
			mu.Unlock()
			return
		}
		if err == nil {
			content.Send(b.syms.selRetain)
			contentRes = content
		} else {
			errRes = err
		}
		done = true
		mu.Unlock()

		select {
		case ready <- struct{}{}:
		default:
		}
	})
	defer block.Release()

	objc.ID(b.syms.clsSCShareableContent).Send(b.syms.selGetShareable, false, true, block)

	select {
	case <-ready:
		mu.Lock()
		c, e := contentRes, errRes
		mu.Unlock()
		return c, e
	case <-ctx.Done():
		mu.Lock()
		alreadyDelivered := done
		done = true
		c := contentRes
		contentRes = 0
		mu.Unlock()
		if alreadyDelivered && c != 0 {
			c.Send(b.syms.selRelease)
		}
		return 0, fmt.Errorf("%w: SCShareableContent: %v", ErrCaptureTimeout, ctx.Err())
	}
}

func (b *darwinBackend) captureOneDisplay(ctx context.Context, scDisp objc.ID, exclWindows objc.ID, disp domain.DisplayInfo) (*image.RGBA, error) {
	filter := objc.ID(b.syms.clsSCContentFilter).Send(b.syms.selAlloc).Send(b.syms.selInitWithDispExcl, scDisp, exclWindows)
	if filter == 0 {
		return nil, errors.New("darwin: SCContentFilter initWithDisplay:excludingWindows: failed")
	}
	defer filter.Send(b.syms.selRelease)

	cfg := objc.ID(b.syms.clsSCStreamConfig).Send(b.syms.selAlloc).Send(b.syms.selInit)
	if cfg == 0 {
		return nil, errors.New("darwin: SCStreamConfiguration init failed")
	}
	defer cfg.Send(b.syms.selRelease)

	w := uint64(math.Round(disp.PhysicalBounds.Width))
	h := uint64(math.Round(disp.PhysicalBounds.Height))
	if w == 0 || w > darwinMaxImageDim {
		w = min(uint64(1920), darwinMaxImageDim)
	}
	if h == 0 || h > darwinMaxImageDim {
		h = min(uint64(1080), darwinMaxImageDim)
	}
	cfg.Send(b.syms.selSetWidth, w)
	cfg.Send(b.syms.selSetHeight, h)
	cfg.Send(b.syms.selSetPixelFormat, kPixelFormatBGRA)
	cfg.Send(b.syms.selSetShowsCursor, false)

	var mu sync.Mutex
	var done bool
	var cgImgRes uintptr
	var errRes error
	ready := make(chan struct{}, 1)

	// Use unsafe.Pointer for CGImageRef parameter so purego encodes an explicit pointer type.
	block := objc.NewBlock(func(_ objc.Block, cgImgPtr unsafe.Pointer, nsErr objc.ID) {
		var err error
		if nsErr != 0 {
			err = errors.New(b.syms.nsErrorString(nsErr))
		} else if cgImgPtr == nil {
			err = errors.New("darwin: SCScreenshotManager returned nil CGImage")
		}

		mu.Lock()
		if done {
			mu.Unlock()
			return
		}
		if err == nil {
			imgRef := uintptr(cgImgPtr)
			b.syms.cgImageRetain(imgRef)
			cgImgRes = imgRef
		} else {
			errRes = err
		}
		done = true
		mu.Unlock()

		select {
		case ready <- struct{}{}:
		default:
		}
	})
	defer block.Release()

	objc.ID(b.syms.clsSCScreenshotManager).Send(b.syms.selCaptureImage, filter, cfg, block)

	var cgImg uintptr
	select {
	case <-ready:
		mu.Lock()
		cgImg = cgImgRes
		err := errRes
		mu.Unlock()
		if err != nil {
			return nil, err
		}
	case <-ctx.Done():
		mu.Lock()
		alreadyDelivered := done
		done = true
		staleImg := cgImgRes
		cgImgRes = 0
		mu.Unlock()
		if alreadyDelivered && staleImg != 0 {
			b.syms.cgImageRelease(staleImg)
		}
		return nil, fmt.Errorf("%w: SCScreenshotManager: %v", ErrCaptureTimeout, ctx.Err())
	}
	defer b.syms.cgImageRelease(cgImg)

	return b.cgImageToRGBA(cgImg)
}

func (b *darwinBackend) cgImageToRGBA(cgImg uintptr) (*image.RGBA, error) {
	w := int(b.syms.cgImageGetWidth(cgImg))
	h := int(b.syms.cgImageGetHeight(cgImg))
	if w <= 0 || h <= 0 || w > darwinMaxImageDim || h > darwinMaxImageDim {
		return nil, fmt.Errorf("darwin: invalid CGImage dimensions %dx%d", w, h)
	}

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	cs := b.syms.cgColorSpaceCreateDeviceRGB()
	if cs == 0 {
		return nil, errors.New("darwin: CGColorSpaceCreateDeviceRGB failed")
	}
	defer b.syms.cgColorSpaceRelease(cs)

	// Pin dst.Pix for the entire native CGBitmapContext lifetime across multiple FFI calls.
	var pinner runtime.Pinner
	pinner.Pin(&dst.Pix[0])
	defer pinner.Unpin()

	bmpCtx := b.syms.cgBitmapContextCreate(
		unsafe.Pointer(&dst.Pix[0]),
		uintptr(w),
		uintptr(h),
		8,
		uintptr(dst.Stride),
		cs,
		kCGImageAlphaPremultipliedLast|kCGBitmapByteOrder32Big,
	)
	if bmpCtx == 0 {
		return nil, errors.New("darwin: CGBitmapContextCreate failed")
	}
	defer b.syms.cgContextRelease(bmpCtx)

	b.syms.cgContextDrawImage(bmpCtx, cgRect{
		Origin: cgPoint{X: 0, Y: 0},
		Size:   cgSize{Width: float64(w), Height: float64(h)},
	}, cgImg)
	return dst, nil
}

func darwinProcessMeta(pid int) (startUnixNano int64, uid uint32, ok bool) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || kp == nil {
		return 0, 0, false
	}
	tv := kp.Proc.P_starttime
	startNano := int64(tv.Sec)*1_000_000_000 + int64(tv.Usec)*1_000
	if startNano <= 0 {
		return 0, kp.Eproc.Ucred.Uid, false
	}
	return startNano, kp.Eproc.Ucred.Uid, true
}

func projectLogicalRectsToImage(globalRects []domain.Rect, disp domain.DisplayInfo, imgW, imgH int) []image.Rectangle {
	if !disp.LogicalBounds.Valid() || imgW <= 0 || imgH <= 0 {
		return nil
	}
	scaleX := float64(imgW) / disp.LogicalBounds.Width
	scaleY := float64(imgH) / disp.LogicalBounds.Height
	imgBounds := image.Rect(0, 0, imgW, imgH)

	var out []image.Rectangle
	for _, r := range globalRects {
		if !r.Valid() {
			continue
		}
		x0 := (r.X - disp.LogicalBounds.X) * scaleX
		y0 := (r.Y - disp.LogicalBounds.Y) * scaleY
		x1 := (r.X + r.Width - disp.LogicalBounds.X) * scaleX
		y1 := (r.Y + r.Height - disp.LogicalBounds.Y) * scaleY
		// Conservative Floor/Ceil outward rounding ensures no edge pixel of a sensitive window escapes masking.
		local := image.Rect(
			int(math.Floor(x0)),
			int(math.Floor(y0)),
			int(math.Ceil(x1)),
			int(math.Ceil(y1)),
		).Intersect(imgBounds)
		if !local.Empty() {
			out = append(out, local)
		}
	}
	return out
}

func rectsOverlap(a, b domain.Rect) bool {
	if !a.Valid() || !b.Valid() {
		return false
	}
	return a.X < b.X+b.Width && b.X < a.X+a.Width && a.Y < b.Y+b.Height && b.Y < a.Y+a.Height
}

func normalizeRotation(deg float64) int {
	if math.IsNaN(deg) || math.IsInf(deg, 0) {
		return 0
	}
	r := int(math.Round(deg)) % 360
	if r < 0 {
		r += 360
	}
	switch r {
	case 90, 180, 270:
		return r
	default:
		return 0
	}
}
