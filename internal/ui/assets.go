package ui

import (
	"embed"
	"log/slog"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/engine/tutor"
)

// Original Clean-Room Fluent-style illustrations and color icons (generated for Dive Makeup,
// Apache-2.0). Bitmaps are palette-compressed PNGs decoded lazily on first use and shared
// read-only across every window.
//
//go:embed assets/*.png
var assetFS embed.FS

// Asset names (file stem inside internal/ui/assets).
const (
	artOnbWelcome     = "onb-welcome"
	artOnbPermissions = "onb-permissions"
	artOnbProvider    = "onb-provider"
	artOnbPractice    = "onb-practice"
	artOnbComplete    = "onb-complete"
	artEmptyReplay    = "empty-replay"
	artEmptyKey       = "empty-key"
	artEmptyScreen    = "empty-screen"
	artEmptyTasks     = "empty-tasks"
	artSandboxFlyer   = "sb-flyer"
	artSandboxConsole = "sb-console"
	artSandboxForm    = "sb-form"

	icoNavGeneral  = "nav-general"
	icoNavModels   = "nav-models"
	icoNavScreen   = "nav-screen"
	icoNavVoice    = "nav-voice"
	icoNavPrivacy  = "nav-privacy"
	icoNavPractice = "nav-practice"
	icoNavAbout    = "nav-about"
	icoValReadOnly = "val-readonly"
	icoValSandbox  = "val-sandbox"
	icoValStop     = "val-stop"
)

var (
	assetMu    sync.Mutex
	assetCache = map[string]*ui.Bitmap{}
)

// assetBitmap returns the decoded embedded bitmap for name, or nil when it is missing or corrupt
// (callers simply skip drawing; art is never load-bearing for any control or safety path).
func assetBitmap(name string) *ui.Bitmap {
	assetMu.Lock()
	defer assetMu.Unlock()
	if bm, ok := assetCache[name]; ok {
		return bm
	}
	data, err := assetFS.ReadFile("assets/" + name + ".png")
	if err != nil {
		slog.Warn("ui asset missing", "name", name)
		assetCache[name] = nil
		return nil
	}
	bm, err := ui.DecodeBitmap(data)
	if err != nil {
		slog.Warn("ui asset decode failed", "name", name, "err", err)
		assetCache[name] = nil
		return nil
	}
	assetCache[name] = bm
	return bm
}

// renderArt places an embedded illustration at the given display size (DIPs), contained.
func renderArt(name string, w, h float32) {
	bm := assetBitmap(name)
	if bm == nil {
		return
	}
	ui.Image(bm).Fit(ui.Contain).Style(s.Width(w), s.Height(h), s.NoShrink(true))
}

// renderNavIcon places a Fluent color icon bitmap at size×size DIPs.
func renderNavIcon(name string, size float32) {
	bm := assetBitmap(name)
	if bm == nil {
		ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
		return
	}
	ui.Image(bm).Fit(ui.Contain).Style(s.Width(size), s.Height(size), s.NoShrink(true))
}

// sandboxArtFor maps a practice sandbox ID to its illustration.
func sandboxArtFor(id string) string {
	switch id {
	case tutor.SandboxGuideFinderID:
		return artSandboxConsole
	case tutor.SandboxMockFormID:
		return artSandboxForm
	default:
		return artSandboxFlyer
	}
}

// renderSandboxThumb draws a sandbox illustration inside a soft tinted tile.
func renderSandboxThumb(id string) {
	ui.Box().Style(
		s.Width(68), s.Height(48), s.NoShrink(true), s.Radius(12),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(s.LightDark(s.Hex("#EEF4FD"), s.Hex("#1A263E"))),
	).Children(func() {
		renderArt(sandboxArtFor(id), 60, 40)
	})
}

var (
	appIconOnce sync.Once
	appIconRaw  []byte
)

// appIconPNGBytes returns the embedded 256x256 Dive Makeup icon PNG bytes.
func appIconPNGBytes() []byte {
	appIconOnce.Do(func() {
		data, err := assetFS.ReadFile("assets/app-icon.png")
		if err != nil {
			slog.Warn("embedded app-icon.png missing", "err", err)
			return
		}
		appIconRaw = data
	})
	return appIconRaw
}

// applyWindowAppIcon sets the Dive Makeup brand logo on the native window titlebar and taskbar
// (Win32 WM_SETICON ICON_SMALL + ICON_BIG and Linux window icon) alongside PE .rsrc embedding.
func applyWindowAppIcon(w *mygo.Window) {
	if w == nil {
		return
	}
	if raw := appIconPNGBytes(); len(raw) > 0 {
		_ = w.SetIcon(raw)
	}
}
