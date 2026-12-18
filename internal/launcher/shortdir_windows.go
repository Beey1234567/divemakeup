//go:build windows

package launcher

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/web-casa/divemakeup/internal/ipc"
)

var (
	kernel32ShortPath    = syscall.NewLazyDLL("kernel32.dll")
	procGetShortPathName = kernel32ShortPath.NewProc("GetShortPathNameW")
)

func windowsShortPath(p string) string {
	utf16In, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return p
	}
	buf := make([]uint16, 260)
	n, _, _ := procGetShortPathName.Call(
		uintptr(unsafe.Pointer(utf16In)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if n == 0 {
		return p
	}
	if int(n) >= len(buf) {
		buf = make([]uint16, n+1)
		n, _, _ = procGetShortPathName.Call(
			uintptr(unsafe.Pointer(utf16In)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
		)
		if n == 0 || int(n) >= len(buf) {
			return p
		}
	}
	out := syscall.UTF16ToString(buf[:n])
	if strings.TrimSpace(out) == "" {
		return p
	}
	return out
}

// createShortRuntimeDir creates an owner-private temporary directory guaranteed to keep
// "<dir>\b.sock" within ipc.MaxSocketPathBytes (96 bytes), working around Windows MSIX
// virtualized %TEMP% paths under Packages\WebCasa.DiveMakeup_...\LocalCache\Local\Temp (Audit P0-4).
func createShortRuntimeDir() (string, error) {
	tryBase := func(base string) (string, bool) {
		base = strings.TrimSpace(base)
		if base == "" {
			return "", false
		}
		if err := os.MkdirAll(base, 0o700); err != nil {
			return "", false
		}
		dir, err := os.MkdirTemp(base, "dv-")
		if err != nil {
			return "", false
		}
		dir = NormalizeWindowsVerbatimPathForLegacyConsumer(dir)
		if ipc.ValidateSocketPath(filepath.Join(dir, "b.sock")) == nil {
			return dir, true
		}
		shortDir := NormalizeWindowsVerbatimPathForLegacyConsumer(windowsShortPath(dir))
		if shortDir != dir && ipc.ValidateSocketPath(filepath.Join(shortDir, "b.sock")) == nil {
			return shortDir, true
		}
		_ = os.RemoveAll(dir)
		return "", false
	}

	candidates := []string{os.TempDir()}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		candidates = append(candidates, filepath.Join(home, ".dv"))
	}
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		candidates = append(candidates, filepath.Join(localAppData, "Temp"))
	}

	for _, base := range candidates {
		if dir, ok := tryBase(base); ok {
			return dir, nil
		}
	}
	return "", fmt.Errorf("launcher: unable to allocate <=96-byte AF_UNIX runtime directory on Windows")
}
