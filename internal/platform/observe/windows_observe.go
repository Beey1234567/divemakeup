//go:build windows

package observe

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"structs"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/privacy"
)

const (
	monitorInfoFPrimary = 0x00000001
	monitorDefaultNull  = 0x00000000
	enumCurrentSettings = 0xFFFFFFFF
	mdtEffectiveDPI     = 0
	dmdoDefault         = 0
	dmdo90              = 1
	dmdo180             = 2
	dmdo270             = 3

	desktopReadObjects    = 0x0001
	uoiName               = 2
	wdaExcludeFromCapture = 0x00000011

	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 == (DPI_AWARENESS_CONTEXT)-4
	dpiAwarenessContextPerMonitorV2 = ^uintptr(3)

	biRGB        = 0
	dibRGBColors = 0
	srccopy      = 0x00CC0020

	ridMandatoryLow    = 0x00001000
	ridMandatoryMedium = 0x00002000
	ridMandatoryHigh   = 0x00003000
	ridMandatorySystem = 0x00004000
)

var (
	modUser32   = windows.NewLazySystemDLL("user32.dll")
	modGDI32    = windows.NewLazySystemDLL("gdi32.dll")
	modShcore   = windows.NewLazySystemDLL("shcore.dll")
	modKernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procEnumDisplayMonitors       = modUser32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW           = modUser32.NewProc("GetMonitorInfoW")
	procMonitorFromWindow         = modUser32.NewProc("MonitorFromWindow")
	procEnumDisplaySettingsW      = modUser32.NewProc("EnumDisplaySettingsW")
	procGetForegroundWindow       = modUser32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId  = modUser32.NewProc("GetWindowThreadProcessId")
	procGetWindowTextW            = modUser32.NewProc("GetWindowTextW")
	procGetWindowRect             = modUser32.NewProc("GetWindowRect")
	procGetWindowDisplayAffinity  = modUser32.NewProc("GetWindowDisplayAffinity")
	procGetLastActivePopup        = modUser32.NewProc("GetLastActivePopup")
	procIsWindowVisible           = modUser32.NewProc("IsWindowVisible")
	procEnumWindows               = modUser32.NewProc("EnumWindows")
	procOpenInputDesktop          = modUser32.NewProc("OpenInputDesktop")
	procCloseDesktop              = modUser32.NewProc("CloseDesktop")
	procGetUserObjectInfoW        = modUser32.NewProc("GetUserObjectInformationW")
	procGetDC                     = modUser32.NewProc("GetDC")
	procReleaseDC                 = modUser32.NewProc("ReleaseDC")
	procSetProcessDpiAwarenessCtx = modUser32.NewProc("SetProcessDpiAwarenessContext")

	procGetDpiForMonitor = modShcore.NewProc("GetDpiForMonitor")

	procCreateCompatibleDC     = modGDI32.NewProc("CreateCompatibleDC")
	procDeleteDC               = modGDI32.NewProc("DeleteDC")
	procCreateCompatibleBitmap = modGDI32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = modGDI32.NewProc("SelectObject")
	procDeleteObject           = modGDI32.NewProc("DeleteObject")
	procBitBlt                 = modGDI32.NewProc("BitBlt")
	procGetDIBits              = modGDI32.NewProc("GetDIBits")

	procGetProcessTimes = modKernel32.NewProc("GetProcessTimes")
)

type winPoint struct {
	_ structs.HostLayout
	X int32
	Y int32
}

type winRect struct {
	_      structs.HostLayout
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type monitorInfoExW struct {
	_       structs.HostLayout
	Size    uint32
	Monitor winRect
	Work    winRect
	Flags   uint32
	Device  [32]uint16
}

// devModeW matches Windows SDK wingdi.h DEVMODEW display layout (220 bytes).
type devModeW struct {
	_                  structs.HostLayout
	DeviceName         [32]uint16
	SpecVersion        uint16
	DriverVersion      uint16
	Size               uint16
	DriverExtra        uint16
	Fields             uint32
	PositionX          int32
	PositionY          int32
	DisplayOrientation uint32
	DisplayFixedOutput uint32
	Color              int16
	Duplex             int16
	YResolution        int16
	TTOption           int16
	Collate            int16
	FormName           [32]uint16
	LogPixels          uint16
	BitsPerPel         uint32
	PelsWidth          uint32
	PelsHeight         uint32
	DisplayFlags       uint32
	DisplayFrequency   uint32
	ICMMethod          uint32
	ICMIntent          uint32
	MediaType          uint32
	DitherType         uint32
	Reserved1          uint32
	Reserved2          uint32
	PanningWidth       uint32
	PanningHeight      uint32
}

type bitmapInfoHeader struct {
	_             structs.HostLayout
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	_      structs.HostLayout
	Header bitmapInfoHeader
	Colors [1]uint32
}

// Compile-time Win32 GDI/Monitor ABI size & offset assertions verified on windows/amd64 & windows/arm64.
var (
	_ [8 - unsafe.Sizeof(winPoint{})]byte
	_ [unsafe.Sizeof(winPoint{}) - 8]byte
	_ [4 - unsafe.Offsetof(winPoint{}.Y)]byte
	_ [unsafe.Offsetof(winPoint{}.Y) - 4]byte

	_ [16 - unsafe.Sizeof(winRect{})]byte
	_ [unsafe.Sizeof(winRect{}) - 16]byte
	_ [12 - unsafe.Offsetof(winRect{}.Bottom)]byte
	_ [unsafe.Offsetof(winRect{}.Bottom) - 12]byte

	_ [104 - unsafe.Sizeof(monitorInfoExW{})]byte
	_ [unsafe.Sizeof(monitorInfoExW{}) - 104]byte
	_ [40 - unsafe.Offsetof(monitorInfoExW{}.Device)]byte
	_ [unsafe.Offsetof(monitorInfoExW{}.Device) - 40]byte

	_ [220 - unsafe.Sizeof(devModeW{})]byte
	_ [unsafe.Sizeof(devModeW{}) - 220]byte
	_ [76 - unsafe.Offsetof(devModeW{}.PositionX)]byte
	_ [unsafe.Offsetof(devModeW{}.PositionX) - 76]byte
	_ [84 - unsafe.Offsetof(devModeW{}.DisplayOrientation)]byte
	_ [unsafe.Offsetof(devModeW{}.DisplayOrientation) - 84]byte

	_ [40 - unsafe.Sizeof(bitmapInfoHeader{})]byte
	_ [unsafe.Sizeof(bitmapInfoHeader{}) - 40]byte
)

// Static, once-registered Win32 enumeration callbacks (NEVER allocate syscall.NewCallback per call,
// avoiding Windows' hard 2000-slot runtime callback ceiling!).
var (
	enumRegMu       sync.RWMutex
	enumNextID      atomic.Uintptr
	enumMonitorFns  = make(map[uintptr]func(hMon uintptr) bool)
	enumWindowFns   = make(map[uintptr]func(hwnd uintptr) bool)
	enumMonitorProc = syscall.NewCallback(enumMonitorThunk)
	enumWindowProc  = syscall.NewCallback(enumWindowThunk)

	dpiAwarenessOnce sync.Once
)

func enumMonitorThunk(hMon, _, _, lParam uintptr) uintptr {
	enumRegMu.RLock()
	fn := enumMonitorFns[lParam]
	enumRegMu.RUnlock()
	if fn != nil && !fn(hMon) {
		return 0
	}
	return 1
}

func enumWindowThunk(hwnd, lParam uintptr) uintptr {
	enumRegMu.RLock()
	fn := enumWindowFns[lParam]
	enumRegMu.RUnlock()
	if fn != nil && !fn(hwnd) {
		return 0
	}
	return 1
}

func runEnumMonitors(fn func(hMon uintptr) bool) (bool, error) {
	id := enumNextID.Add(1)
	if id == 0 {
		id = enumNextID.Add(1)
	}
	enumRegMu.Lock()
	enumMonitorFns[id] = fn
	enumRegMu.Unlock()
	defer func() {
		enumRegMu.Lock()
		delete(enumMonitorFns, id)
		enumRegMu.Unlock()
	}()
	r, _, err := procEnumDisplayMonitors.Call(0, 0, enumMonitorProc, id)
	return r != 0, err
}

func runEnumWindows(fn func(hwnd uintptr) bool) {
	id := enumNextID.Add(1)
	if id == 0 {
		id = enumNextID.Add(1)
	}
	enumRegMu.Lock()
	enumWindowFns[id] = fn
	enumRegMu.Unlock()
	defer func() {
		enumRegMu.Lock()
		delete(enumWindowFns, id)
		enumRegMu.Unlock()
	}()
	_, _, _ = procEnumWindows.Call(enumWindowProc, id)
}

func ensurePerMonitorDPIAwareness() {
	dpiAwarenessOnce.Do(func() {
		if err := procSetProcessDpiAwarenessCtx.Find(); err == nil {
			_, _, _ = procSetProcessDpiAwarenessCtx.Call(dpiAwarenessContextPerMonitorV2)
		}
	})
}

type windowsBackend struct {
	dxgi *dxgiCapturer
}

func newPlatformBackend() platformBackend {
	ensurePerMonitorDPIAwareness()
	return &windowsBackend{dxgi: newDXGICapturer()}
}

func hostOS() string   { return runtime.GOOS }
func hostArch() string { return runtime.GOARCH }

func (b *windowsBackend) Name() string {
	return "windows-dxgi-duplication"
}

func (b *windowsBackend) Close() error {
	if b.dxgi != nil {
		return b.dxgi.Close()
	}
	return nil
}

func (b *windowsBackend) Displays(ctx context.Context) ([]domain.DisplayInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ensurePerMonitorDPIAwareness()

	var displays []domain.DisplayInfo
	ok, callErr := runEnumMonitors(func(hMon uintptr) bool {
		var mi monitorInfoExW
		mi.Size = uint32(unsafe.Sizeof(mi))
		r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
		if r == 0 {
			return true
		}

		devName := windows.UTF16ToString(mi.Device[:])
		scale := queryMonitorScale(hMon)

		physX := float64(mi.Monitor.Left)
		physY := float64(mi.Monitor.Top)
		physW := float64(mi.Monitor.Right - mi.Monitor.Left)
		physH := float64(mi.Monitor.Bottom - mi.Monitor.Top)
		rot := 0

		var dm devModeW
		dm.Size = uint16(unsafe.Sizeof(dm))
		if devPtr, err := windows.UTF16PtrFromString(devName); err == nil {
			dr, _, _ := procEnumDisplaySettingsW.Call(uintptr(unsafe.Pointer(devPtr)), enumCurrentSettings, uintptr(unsafe.Pointer(&dm)))
			if dr != 0 && dm.PelsWidth > 0 && dm.PelsHeight > 0 {
				physX = float64(dm.PositionX)
				physY = float64(dm.PositionY)
				physW = float64(dm.PelsWidth)
				physH = float64(dm.PelsHeight)
				switch dm.DisplayOrientation {
				case dmdo90:
					rot = 90
				case dmdo180:
					rot = 180
				case dmdo270:
					rot = 270
				default:
					rot = 0
				}
			}
		}

		if physW <= 0 || physH <= 0 {
			return true
		}
		logBounds := domain.Rect{
			X:      physX / scale,
			Y:      physY / scale,
			Width:  physW / scale,
			Height: physH / scale,
		}
		displays = append(displays, domain.DisplayInfo{
			ID:              devName,
			Name:            devName,
			PhysicalBounds:  domain.Rect{X: physX, Y: physY, Width: physW, Height: physH},
			LogicalBounds:   logBounds,
			ScaleFactor:     scale,
			RotationDegrees: rot,
			IsPrimary:       (mi.Flags & monitorInfoFPrimary) != 0,
		})
		return true
	})
	if !ok && len(displays) == 0 {
		return nil, fmt.Errorf("windows: EnumDisplayMonitors failed: %w", callErr)
	}
	return displays, nil
}

// ActiveDisplayID prefers Win32 MonitorFromWindow(hwnd) under Per-Monitor DPI v2 and falls back
// strictly to physical desktop pixel bounds (never mixing logical and physical coordinate spaces).
func (b *windowsBackend) ActiveDisplayID(_ context.Context, displays []domain.DisplayInfo, win domain.WindowIdentity) string {
	if win.WindowID != "" {
		if hwndVal, err := strconv.ParseUint(win.WindowID, 16, 64); err == nil && hwndVal != 0 {
			hMon, _, _ := procMonitorFromWindow.Call(uintptr(hwndVal), monitorDefaultNull)
			if hMon != 0 {
				var mi monitorInfoExW
				mi.Size = uint32(unsafe.Sizeof(mi))
				if r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); r != 0 {
					devName := windows.UTF16ToString(mi.Device[:])
					for _, d := range displays {
						if strings.EqualFold(d.ID, devName) {
							return d.ID
						}
					}
				}
			}
		}
	}
	return matchDisplayByPhysicalBounds(displays, win)
}

func (b *windowsBackend) ActiveWindow(ctx context.Context, excludePIDs []int) (domain.WindowIdentity, *domain.WindowIdentity, error) {
	if err := ctx.Err(); err != nil {
		return domain.WindowIdentity{}, nil, err
	}
	ensurePerMonitorDPIAwareness()

	if secure, deskName := isSecureInputDesktop(); secure {
		return domain.WindowIdentity{
			WindowID:      "secure-desktop",
			AppID:         deskName,
			Title:         "Secure Desktop / Lock Screen",
			Integrity:     domain.IntegritySystem,
			IsSecureInput: true,
			SensitiveApp:  true,
		}, nil, nil
	}

	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 || slices.Contains(excludePIDs, windowPID(fg)) {
		fg = findTopNonExcludedWindow(excludePIDs)
	}
	if fg == 0 {
		return domain.WindowIdentity{
			WindowID:  "desktop",
			Integrity: domain.IntegrityUnknown,
		}, nil, nil
	}

	win, ok := inspectWindow(fg)
	if !ok {
		return domain.WindowIdentity{
			WindowID:  "desktop",
			Integrity: domain.IntegrityUnknown,
		}, nil, nil
	}

	var modal *domain.WindowIdentity
	popup, _, _ := procGetLastActivePopup.Call(fg)
	if popup != 0 && popup != fg {
		vis, _, _ := procIsWindowVisible.Call(popup)
		if vis != 0 && !slices.Contains(excludePIDs, windowPID(popup)) {
			if m, ok := inspectWindow(popup); ok {
				m.IsModal = true
				modal = &m
			}
		}
	}
	return win, modal, nil
}

// LookupWindow resolves a specific Windows top-level HWND by WindowID using strictly read-only Win32 metadata APIs.
func (b *windowsBackend) LookupWindow(ctx context.Context, windowID string, excludePIDs []int) (domain.WindowIdentity, error) {
	if err := ctx.Err(); err != nil {
		return domain.WindowIdentity{}, err
	}
	ensurePerMonitorDPIAwareness()
	s := strings.TrimSpace(windowID)
	if strings.HasPrefix(strings.ToLower(s), "hwnd:") {
		s = strings.TrimSpace(s[5:])
	}
	v, err := strconv.ParseUint(s, 0, 64)
	if err != nil || v == 0 {
		return domain.WindowIdentity{}, fmt.Errorf("observe: invalid windows hwnd %q", windowID)
	}
	hwnd := uintptr(v)
	if slices.Contains(excludePIDs, windowPID(hwnd)) {
		return domain.WindowIdentity{}, fmt.Errorf("observe: window %q belongs to excluded process", windowID)
	}
	win, ok := inspectWindow(hwnd)
	if !ok || win.PID <= 0 {
		return domain.WindowIdentity{}, fmt.Errorf("observe: windows hwnd %q not found", windowID)
	}
	return win, nil
}

// CaptureDisplays captures authorized displays via DXGI Desktop Duplication first, falling back to
// GDI BitBlt when DXGI is unavailable. It inspects GetWindowDisplayAffinity on own windows and
// enumerates visible background sensitive windows so both unexcluded own windows and background
// password managers are masked before leaving the machine.
func (b *windowsBackend) CaptureDisplays(
	ctx context.Context,
	displays []domain.DisplayInfo,
	excludePIDs []int,
	excludeWindowIDs []uint64,
	isSensitive SensitiveClassifier,
) ([]privacy.RawDisplayFrame, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if secure, _ := isSecureInputDesktop(); secure {
		return nil, privacy.ErrCaptureBlockedSensitive
	}

	// Prune DXGI duplication sessions for displays no longer authorized or connected.
	activeSet := make(map[string]struct{}, len(displays))
	for _, d := range displays {
		activeSet[strings.ToLower(d.ID)] = struct{}{}
	}
	b.dxgi.PruneUnused(activeSet)

	unprotectedOwnRectsGlobal, sensRectsGlobal := collectVisibleWindowsWindows(excludePIDs, excludeWindowIDs, isSensitive)

	out := make([]privacy.RawDisplayFrame, 0, len(displays))
	for _, disp := range displays {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Re-check secure desktop before and after each display capture.
		if secure, _ := isSecureInputDesktop(); secure {
			return nil, privacy.ErrCaptureBlockedSensitive
		}

		img, dxgiErr := b.dxgi.captureDisplay(ctx, disp.ID)
		if dxgiErr == nil && img != nil {
			if secure, _ := isSecureInputDesktop(); secure {
				return nil, privacy.ErrCaptureBlockedSensitive
			}
			ib := img.Bounds()
			exclState := privacy.ExclusionConfigured
			var ownMaskRects []image.Rectangle
			if len(unprotectedOwnRectsGlobal) > 0 {
				// Only mask own windows that failed WDA_EXCLUDEFROMCAPTURE so an already-protected
				// full-screen transparent Overlay is never needlessly blacked out.
				exclState = privacy.ExclusionFallbackMasked
				ownMaskRects = projectPhysicalRectsToImage(unprotectedOwnRectsGlobal, disp, ib.Dx(), ib.Dy())
			}
			out = append(out, privacy.RawDisplayFrame{
				Display:                disp,
				Image:                  img,
				SensitiveRegions:       projectPhysicalRectsToImage(sensRectsGlobal, disp, ib.Dx(), ib.Dy()),
				OwnWindowRegions:       ownMaskRects,
				WindowBoundsInPhysical: true,
				Exclusion:              exclState,
			})
			continue
		}

		// Graceful fallback to GDI BitBlt (on Win10 2004+/Win11 DWM also honors WDA_EXCLUDEFROMCAPTURE
		// for BitBlt; only mask unprotected own windows so an excluded full-screen Overlay never blacks out the desktop).
		gdiImg, gdiErr := captureDisplayGDI(disp)
		if gdiErr != nil {
			return nil, fmt.Errorf("windows: capture %s failed (dxgi=%v, gdi=%v)", disp.ID, dxgiErr, gdiErr)
		}
		if secure, _ := isSecureInputDesktop(); secure {
			return nil, privacy.ErrCaptureBlockedSensitive
		}
		ib := gdiImg.Bounds()
		out = append(out, privacy.RawDisplayFrame{
			Display:                disp,
			Image:                  gdiImg,
			SensitiveRegions:       projectPhysicalRectsToImage(sensRectsGlobal, disp, ib.Dx(), ib.Dy()),
			OwnWindowRegions:       projectPhysicalRectsToImage(unprotectedOwnRectsGlobal, disp, ib.Dx(), ib.Dy()),
			WindowBoundsInPhysical: true,
			Exclusion:              privacy.ExclusionFallbackMasked,
		})
	}
	return out, nil
}

// captureDisplayGDI locks its OS thread (ReleaseDC requirement), restores the prior bitmap
// BEFORE calling GetDIBits (Microsoft GetDIBits contract), and verifies all scanlines were read.
func captureDisplayGDI(disp domain.DisplayInfo) (*image.RGBA, error) {
	x := int(math.Round(disp.PhysicalBounds.X))
	y := int(math.Round(disp.PhysicalBounds.Y))
	w := int(math.Round(disp.PhysicalBounds.Width))
	h := int(math.Round(disp.PhysicalBounds.Height))
	if w <= 0 || h <= 0 || w > windowsMaxImageDim || h > windowsMaxImageDim {
		return nil, fmt.Errorf("gdi: invalid display bounds %dx%d", w, h)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, errors.New("gdi: GetDC(NULL) failed")
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, errors.New("gdi: CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(hdcMem)

	hBmp, _, _ := procCreateCompatibleBitmap.Call(hdcScreen, uintptr(w), uintptr(h))
	if hBmp == 0 {
		return nil, errors.New("gdi: CreateCompatibleBitmap failed")
	}
	defer procDeleteObject.Call(hBmp)

	oldObj, _, selErr := procSelectObject.Call(hdcMem, hBmp)
	if oldObj == 0 {
		return nil, fmt.Errorf("gdi: SelectObject failed: %w", selErr)
	}
	selected := true
	restoreOld := func() {
		if selected {
			_, _, _ = procSelectObject.Call(hdcMem, oldObj)
			selected = false
		}
	}
	defer restoreOld()

	ok, _, bitErr := procBitBlt.Call(hdcMem, 0, 0, uintptr(w), uintptr(h), hdcScreen, uintptr(x), uintptr(y), srccopy)
	// Per Microsoft GetDIBits docs, hBmp MUST NOT be selected into any DC during GetDIBits!
	restoreOld()
	if ok == 0 {
		return nil, fmt.Errorf("gdi: BitBlt failed: %w", bitErr)
	}

	var bi bitmapInfo
	bi.Header.Size = uint32(unsafe.Sizeof(bi.Header))
	bi.Header.Width = int32(w)
	bi.Header.Height = -int32(h) // top-down DIB
	bi.Header.Planes = 1
	bi.Header.BitCount = 32
	bi.Header.Compression = biRGB

	buf := make([]byte, w*h*4)
	lines, _, dibErr := procGetDIBits.Call(hdcMem, hBmp, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), dibRGBColors)
	if lines != uintptr(h) {
		return nil, fmt.Errorf("gdi: GetDIBits returned %d/%d lines: %w", lines, h, dibErr)
	}

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(buf); i += 4 {
		dst.Pix[i] = buf[i+2]   // R
		dst.Pix[i+1] = buf[i+1] // G
		dst.Pix[i+2] = buf[i]   // B
		dst.Pix[i+3] = 255      // A
	}
	return dst, nil
}

func queryMonitorScale(hMon uintptr) float64 {
	if err := procGetDpiForMonitor.Find(); err != nil {
		return 1.0
	}
	var dpiX, dpiY uint32
	hr, _, _ := procGetDpiForMonitor.Call(hMon, mdtEffectiveDPI, uintptr(unsafe.Pointer(&dpiX)), uintptr(unsafe.Pointer(&dpiY)))
	if hr != 0 || dpiX == 0 {
		return 1.0
	}
	return float64(dpiX) / 96.0
}

func isSecureInputDesktop() (bool, string) {
	hDesk, _, _ := procOpenInputDesktop.Call(0, 0, desktopReadObjects)
	if hDesk == 0 {
		return true, "secure-desktop-access-denied"
	}
	defer procCloseDesktop.Call(hDesk)

	var nameBuf [128]uint16
	var needed uint32
	ok, _, _ := procGetUserObjectInfoW.Call(
		hDesk,
		uoiName,
		uintptr(unsafe.Pointer(&nameBuf[0])),
		uintptr(len(nameBuf)*2),
		uintptr(unsafe.Pointer(&needed)),
	)
	if ok == 0 {
		return true, "unknown-desktop"
	}
	name := windows.UTF16ToString(nameBuf[:])
	if !strings.EqualFold(name, "Default") {
		return true, name
	}
	return false, name
}

func windowPID(hwnd uintptr) int {
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return int(pid)
}

func findTopNonExcludedWindow(excludePIDs []int) uintptr {
	var found uintptr
	runEnumWindows(func(hwnd uintptr) bool {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 || IsWindowCloaked(hwnd) {
			return true
		}
		pid := windowPID(hwnd)
		if pid <= 0 || slices.Contains(excludePIDs, pid) {
			return true
		}
		var rc winRect
		if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); ok == 0 {
			return true
		}
		if rc.Right-rc.Left <= 1 || rc.Bottom-rc.Top <= 1 {
			return true
		}
		found = hwnd
		return false // stop enumeration at topmost visible window
	})
	return found
}

func inspectWindow(hwnd uintptr) (domain.WindowIdentity, bool) {
	pid := windowPID(hwnd)
	var rc winRect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); ok == 0 {
		return domain.WindowIdentity{}, false
	}
	if rc.Right <= rc.Left || rc.Bottom <= rc.Top {
		return domain.WindowIdentity{}, false
	}

	var titleBuf [256]uint16
	_, _, _ = procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&titleBuf[0])), uintptr(len(titleBuf)))
	title := windows.UTF16ToString(titleBuf[:])

	appID, startNano, integrity := inspectProcess(uint32(pid))
	return domain.WindowIdentity{
		WindowID:             strconv.FormatUint(uint64(hwnd), 16),
		PID:                  pid,
		ProcessStartUnixNano: startNano,
		AppID:                appID,
		Title:                title,
		Bounds: domain.Rect{
			X:      float64(rc.Left),
			Y:      float64(rc.Top),
			Width:  float64(rc.Right - rc.Left),
			Height: float64(rc.Bottom - rc.Top),
		},
		Integrity: integrity,
	}, true
}

func inspectProcess(pid uint32) (appID string, startUnixNano int64, integrity domain.IntegrityLevel) {
	if pid == 0 {
		return "", 0, domain.IntegrityUnknown
	}
	hProc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		// Fail closed: unable to inspect process identity/integrity -> IntegrityUnknown
		// (SafetyBroker rejects both IntegrityUnknown and >= IntegrityHigh).
		return "", 0, domain.IntegrityUnknown
	}
	defer windows.CloseHandle(hProc)

	var pathBuf [windows.MAX_PATH]uint16
	size := uint32(len(pathBuf))
	if err := windows.QueryFullProcessImageName(hProc, 0, &pathBuf[0], &size); err == nil {
		appID = filepath.Base(windows.UTF16ToString(pathBuf[:size]))
	}

	var creation, exit, kernel, user windows.Filetime
	if ok, _, _ := procGetProcessTimes.Call(
		uintptr(hProc),
		uintptr(unsafe.Pointer(&creation)),
		uintptr(unsafe.Pointer(&exit)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	); ok != 0 {
		startUnixNano = creation.Nanoseconds()
	}

	integrity = queryProcessIntegrity(hProc)
	return appID, startUnixNano, integrity
}

func queryProcessIntegrity(hProc windows.Handle) domain.IntegrityLevel {
	var token windows.Token
	if err := windows.OpenProcessToken(hProc, windows.TOKEN_QUERY, &token); err != nil {
		return domain.IntegrityUnknown
	}
	defer token.Close()

	var needed uint32
	_ = windows.GetTokenInformation(token, windows.TokenIntegrityLevel, nil, 0, &needed)
	minSize := uint32(unsafe.Sizeof(windows.Tokenmandatorylabel{}))
	if needed < minSize || needed > 4096 {
		return domain.IntegrityUnknown
	}
	buf := make([]byte, needed)
	if err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, &buf[0], needed, &needed); err != nil {
		return domain.IntegrityUnknown
	}
	if needed < minSize {
		return domain.IntegrityUnknown
	}
	tml := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&buf[0]))
	if tml.Label.Sid == nil || !tml.Label.Sid.IsValid() {
		return domain.IntegrityUnknown
	}
	count := tml.Label.Sid.SubAuthorityCount()
	if count == 0 {
		return domain.IntegrityUnknown
	}
	rid := tml.Label.Sid.SubAuthority(uint32(count - 1))
	switch {
	case rid >= ridMandatorySystem:
		return domain.IntegritySystem
	case rid >= ridMandatoryHigh:
		return domain.IntegrityHigh
	case rid >= ridMandatoryMedium:
		return domain.IntegrityMedium
	case rid >= ridMandatoryLow:
		return domain.IntegrityLow
	default:
		return domain.IntegrityUnknown
	}
}

// collectVisibleWindowsWindows enumerates visible top-level windows once using the static callback,
// returning unprotected own-window rects lacking WDA_EXCLUDEFROMCAPTURE (for selective fallback
// masking) and background sensitive window rects for pre-encode redaction.
func collectVisibleWindowsWindows(
	excludePIDs []int,
	excludeWindowIDs []uint64,
	isSensitive SensitiveClassifier,
) (unprotectedOwnRects []domain.Rect, sensitiveRects []domain.Rect) {
	runEnumWindows(func(hwnd uintptr) bool {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 || IsWindowCloaked(hwnd) {
			return true
		}
		var rc winRect
		if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); ok == 0 {
			return true
		}
		if rc.Right <= rc.Left || rc.Bottom <= rc.Top {
			return true
		}
		bounds := domain.Rect{
			X:      float64(rc.Left),
			Y:      float64(rc.Top),
			Width:  float64(rc.Right - rc.Left),
			Height: float64(rc.Bottom - rc.Top),
		}

		pid := windowPID(hwnd)
		if slices.Contains(excludePIDs, pid) || slices.Contains(excludeWindowIDs, uint64(hwnd)) {
			if !VerifyWindowExcludeFromCapture(hwnd) {
				unprotectedOwnRects = append(unprotectedOwnRects, bounds)
			}
			return true
		}

		if isSensitive != nil {
			if win, ok := inspectWindow(hwnd); ok {
				if isSensitive(win) {
					sensitiveRects = append(sensitiveRects, bounds)
				}
			}
		}
		return true
	})
	return unprotectedOwnRects, sensitiveRects
}

func projectPhysicalRectsToImage(globalRects []domain.Rect, disp domain.DisplayInfo, imgW, imgH int) []image.Rectangle {
	if !disp.PhysicalBounds.Valid() || imgW <= 0 || imgH <= 0 {
		return nil
	}
	scaleX := float64(imgW) / disp.PhysicalBounds.Width
	scaleY := float64(imgH) / disp.PhysicalBounds.Height
	imgBounds := image.Rect(0, 0, imgW, imgH)

	var out []image.Rectangle
	for _, r := range globalRects {
		if !r.Valid() {
			continue
		}
		x0 := (r.X - disp.PhysicalBounds.X) * scaleX
		y0 := (r.Y - disp.PhysicalBounds.Y) * scaleY
		x1 := (r.X + r.Width - disp.PhysicalBounds.X) * scaleX
		y1 := (r.Y + r.Height - disp.PhysicalBounds.Y) * scaleY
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
