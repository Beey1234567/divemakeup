package launcher

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
)

func TestLocalLLMManagerFlavorDetectionThinAndBundled(t *testing.T) {
	// 1. Thin mode: empty binDir & cacheDir
	thinBin := t.TempDir()
	thinCache := t.TempDir()
	mgrThin := NewLocalLLMManager(thinBin, thinCache, nil, nil)
	stThin := mgrThin.Status()
	if stThin.PackageFlavor != "thin" || stThin.RuntimeInstalled || stThin.Running {
		t.Fatalf("expected thin flavor without runtime, got %+v", stThin)
	}

	// 2. Bundled mode (Windows/Linux sibling local-llm/bin + local-llm/models)
	bundledBin := t.TempDir()
	bundledCache := t.TempDir()
	rtDir := filepath.Join(bundledBin, "local-llm", "bin")
	modDir := filepath.Join(bundledBin, "local-llm", "models")
	if err := os.MkdirAll(rtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rtDir, llamaServerBinaryName()), []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	spec, ok := config.LookupLocalModel(config.DefaultLocalModelID)
	if !ok {
		t.Fatalf("default local model %q missing from catalog", config.DefaultLocalModelID)
	}
	if err := os.WriteFile(filepath.Join(modDir, spec.GGUFFile), []byte("gguf-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modDir, spec.MMProjFile), []byte("mmproj-data"), 0o644); err != nil {
		t.Fatal(err)
	}

	mgrBundled := NewLocalLLMManager(bundledBin, bundledCache, nil, nil)
	stBundled := mgrBundled.Status()
	if stBundled.PackageFlavor != "bundled" || !stBundled.RuntimeInstalled {
		t.Fatalf("expected bundled flavor with runtime installed, got %+v", stBundled)
	}
	if len(stBundled.DownloadedModels) != 1 || stBundled.DownloadedModels[0] != spec.ID {
		t.Fatalf("expected bundled model %q discovered, got %+v", spec.ID, stBundled.DownloadedModels)
	}

	// 3. macOS .app Contents/Resources/local-llm layout
	appRoot := t.TempDir()
	macOSBin := filepath.Join(appRoot, "Contents", "MacOS")
	resModels := filepath.Join(appRoot, "Contents", "Resources", "local-llm", "models")
	if err := os.MkdirAll(macOSBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(resModels, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resModels, spec.GGUFFile), []byte("gguf-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resModels, spec.MMProjFile), []byte("mmproj-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	mgrMac := NewLocalLLMManager(macOSBin, t.TempDir(), nil, nil)
	if got := mgrMac.Status().PackageFlavor; got != "bundled" {
		t.Fatalf("expected macOS Contents/Resources/local-llm detected as bundled, got %q", got)
	}
}

func TestLocalLLMManagerSecurityInvariantsAndFailClosedChecks(t *testing.T) {
	if err := validateAllowedDownloadURL("https://huggingface.co/Qwen/model.gguf"); err != nil {
		t.Fatalf("huggingface.co should be allowed: %v", err)
	}
	if err := validateAllowedDownloadURL("https://hf-mirror.com/Qwen/model.gguf"); err != nil {
		t.Fatalf("hf-mirror.com should be allowed: %v", err)
	}
	if err := validateAllowedDownloadURL("https://objects.githubusercontent.com/release.tar.gz"); err != nil {
		t.Fatalf("objects.githubusercontent.com should be allowed: %v", err)
	}
	for _, bad := range []string{
		"http://huggingface.co/model.gguf",
		"https://evil.example/model.gguf",
		"https://user:pass@huggingface.co/model.gguf",
		"file:///etc/passwd",
	} {
		if err := validateAllowedDownloadURL(bad); err == nil {
			t.Fatalf("expected disallowed URL %q rejected", bad)
		}
	}

	// Archive traversal checks.
	for _, bad := range []string{"../llama-server", "/usr/bin/llama-server", "a/../../llama-server", "evil.sh"} {
		if _, ok := safeRuntimeTargetName(bad); ok {
			t.Fatalf("expected archive entry %q rejected", bad)
		}
	}
	if base, ok := safeRuntimeTargetName("build/bin/llama-server"); !ok || base != "llama-server" {
		t.Fatalf("expected build/bin/llama-server accepted as llama-server, got %q ok=%v", base, ok)
	}

	// GGUF path validation: empty, ".", symlink, and non-.gguf must all fail closed.
	for _, badPath := range []string{"", " ", ".", " . "} {
		if _, err := validateUserGGUFPath(badPath); err == nil {
			t.Fatalf("expected invalid GGUF path %q rejected", badPath)
		}
	}
	tmp := t.TempDir()
	target := filepath.Join(tmp, "real.gguf")
	_ = os.WriteFile(target, []byte("gguf"), 0o644)
	link := filepath.Join(tmp, "link.gguf")
	if err := os.Symlink(target, link); err == nil {
		if _, err := validateUserGGUFPath(link); err == nil {
			t.Fatal("expected symlink GGUF path rejected fail-closed")
		}
	}
	if _, err := validateUserGGUFPath(filepath.Join(tmp, "bad.txt")); err == nil {
		t.Fatal("expected non-.gguf file rejected")
	}

	// Every curated model MUST have non-empty 64-hex pinned SHA-256 digests.
	for _, sp := range config.CuratedLocalModels() {
		if len(sp.GGUFSHA256) != 64 {
			t.Errorf("model %s missing 64-hex GGUFSHA256", sp.ID)
		}
		if sp.MMProjFile != "" && len(sp.MMProjSHA256) != 64 {
			t.Errorf("model %s missing 64-hex MMProjSHA256", sp.ID)
		}
	}

	mgr := NewLocalLLMManager(t.TempDir(), t.TempDir(), nil, nil)
	if _, err := mgr.DownloadModel(context.Background(), "nonexistent-model", false); err == nil {
		t.Fatal("expected unknown model ID rejected")
	}

	// downloadFileAtomic MUST fail closed on empty SHA-256, mismatch, and disallowed redirect.
	body := []byte("synthetic-gguf-payload")
	sum := sha256.Sum256(body)
	goodHex := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect-evil" {
			http.Redirect(w, r, "https://evil.example/payload", http.StatusFound)
			return
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "test.gguf")
	if err := mgr.downloadFileAtomic(context.Background(), srv.URL+"/ok", dst, "", 0, 1); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected fail-closed error on empty SHA-256, got %v", err)
	}
	if err := mgr.downloadFileAtomic(context.Background(), srv.URL+"/ok", dst, strings.Repeat("0", 64), 0, 1); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
	if err := mgr.downloadFileAtomic(context.Background(), srv.URL+"/redirect-evil", dst, goodHex, 0, 1); err == nil || !strings.Contains(err.Error(), "disallowed download host") {
		t.Fatalf("expected redirect allowlist rejection, got %v", err)
	}
	if err := mgr.downloadFileAtomic(context.Background(), srv.URL+"/ok", dst, goodHex, 0, 1); err != nil {
		t.Fatalf("expected valid SHA-256 download to succeed, got %v", err)
	}

	// Start must reject unknown model, invalid accelerator, and calls after Close.
	rtBinDir := filepath.Join(mgr.cacheDir, "bin")
	_ = os.MkdirAll(rtBinDir, 0o755)
	_ = os.WriteFile(filepath.Join(rtBinDir, llamaServerBinaryName()), []byte("stub"), 0o755)
	if _, err := mgr.Start(context.Background(), "unknown-model", "", "", config.LocalAccelAuto, 0, 0); err == nil {
		t.Fatal("expected Start to reject unknown model ID")
	}
	if _, err := mgr.Start(context.Background(), config.DefaultLocalModelID, "", "", config.LocalAccelerator("bogus"), 0, 0); err == nil {
		t.Fatal("expected Start to reject invalid accelerator")
	}
	if err := mgr.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := mgr.Start(context.Background(), config.DefaultLocalModelID, "", "", config.LocalAccelAuto, 0, 0); err == nil {
		t.Fatal("expected Start after Close to fail closed")
	}
}
