//go:build unix

package launcher

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
)

// TestHelperReapChildPGID is a Go test subprocess helper mirroring dive-launcher -internal-reap-pgid.
func TestHelperReapChildPGID(t *testing.T) {
	raw := os.Getenv("DIVECYOU_TEST_REAP_PGID")
	if raw == "" {
		return
	}
	pgid, err := strconv.Atoi(raw)
	if err != nil {
		os.Exit(2)
	}
	os.Exit(RunChildPGIDReaper(pgid))
}

func TestUnixParentDeathReaperCleansChildOnPipeEOFAndSkipsOnDisarm(t *testing.T) {
	testBin, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	// Case 1: Abrupt parent pipe close (simulating SIGKILL of dive-launcher) MUST reap the child PGID.
	sleepCmd := exec.Command("sleep", "60")
	sleepCmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := sleepCmd.Start(); err != nil {
		t.Fatalf("start child sleep: %v", err)
	}
	childPGID := sleepCmd.Process.Pid
	doneCh := make(chan error, 1)
	go func() { doneCh <- sleepCmd.Wait() }()

	r, w, err := os.Pipe()
	if err != nil {
		_ = syscall.Kill(-childPGID, syscall.SIGKILL)
		t.Fatalf("os.Pipe: %v", err)
	}
	reaperCmd := exec.Command(testBin, "-test.run=^TestHelperReapChildPGID$")
	reaperCmd.Env = append(os.Environ(), fmt.Sprintf("DIVECYOU_TEST_REAP_PGID=%d", childPGID))
	reaperCmd.ExtraFiles = []*os.File{r}
	reaperCmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := reaperCmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		_ = syscall.Kill(-childPGID, syscall.SIGKILL)
		t.Fatalf("start reaper helper: %v", err)
	}
	_ = r.Close()

	// Close write end WITHOUT sending 'C' -> simulates parent crash/SIGKILL.
	_ = w.Close()

	select {
	case <-doneCh:
	case <-time.After(4 * time.Second):
		_ = syscall.Kill(-childPGID, syscall.SIGKILL)
		t.Fatal("child process group was NOT reaped after parent pipe EOF")
	}
	_ = reaperCmd.Wait()

	// Case 2: Disarm ('C' byte) exits cleanly WITHOUT signaling the target PGID.
	sleepCmd2 := exec.Command("sleep", "60")
	sleepCmd2.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := sleepCmd2.Start(); err != nil {
		t.Fatalf("start child sleep 2: %v", err)
	}
	defer func() {
		_ = syscall.Kill(-sleepCmd2.Process.Pid, syscall.SIGKILL)
		_ = sleepCmd2.Wait()
	}()
	r2, w2, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe 2: %v", err)
	}
	reaperCmd2 := exec.Command(testBin, "-test.run=^TestHelperReapChildPGID$")
	reaperCmd2.Env = append(os.Environ(), fmt.Sprintf("DIVECYOU_TEST_REAP_PGID=%d", sleepCmd2.Process.Pid))
	reaperCmd2.ExtraFiles = []*os.File{r2}
	reaperCmd2.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := reaperCmd2.Start(); err != nil {
		_ = r2.Close()
		_ = w2.Close()
		t.Fatalf("start reaper helper 2: %v", err)
	}
	_ = r2.Close()

	reaper := &parentDeathReaper{pipeW: w2}
	reaper.Disarm()
	if err := reaperCmd2.Wait(); err != nil {
		t.Fatalf("disarmed reaper exited with error: %v", err)
	}
	// Child 2 must still be alive because Disarm signaled clean shutdown.
	if err := syscall.Kill(-sleepCmd2.Process.Pid, 0); err != nil {
		t.Fatalf("disarmed reaper unexpectedly killed child PGID: %v", err)
	}
}

func TestLocalLLMManagerPassesAPIKeyViaEnvAndPersistsPortBoundToken(t *testing.T) {
	// Build a tiny fake llama-server shell script using python3 if available, enforcing LLAMA_API_KEY auth on /health & /v1/models.
	pyBin, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable for fake llama-server auth test")
	}

	cacheDir := t.TempDir()
	binDir := filepath.Join(cacheDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ggufPath := filepath.Join(t.TempDir(), "custom.gguf")
	if err := os.WriteFile(ggufPath, []byte("GGUF"), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeServer := filepath.Join(binDir, "llama-server")
	script := fmt.Sprintf(`#!%s
import http.server, os, sys

# Refuse if --api-key appeared on CLI args (must come from LLAMA_API_KEY env only!)
if "--api-key" in sys.argv:
    sys.stderr.write("api-key leaked on argv\n")
    sys.exit(99)

port = 18492
for i, a in enumerate(sys.argv):
    if a == "--port" and i + 1 < len(sys.argv):
        port = int(sys.argv[i + 1])

api_key = os.environ.get("LLAMA_API_KEY", "")
if not api_key.startswith("dive-local-"):
    sys.stderr.write("missing LLAMA_API_KEY\n")
    sys.exit(98)

class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args): pass
    def do_GET(self):
        if self.headers.get("Authorization") != "Bearer " + api_key:
            self.send_response(401)
            self.end_headers()
            return
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{"status":"ok"}')

http.server.HTTPServer(("127.0.0.1", port), H).serve_forever()
`, pyBin)
	if err := os.WriteFile(fakeServer, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	mgr := NewLocalLLMManager(t.TempDir(), cacheDir, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st, err := mgr.Start(ctx, "", ggufPath, "", config.LocalAccelCPU, 0, 4096)
	if err != nil {
		t.Fatalf("LocalLLMManager.Start failed: %v", err)
	}
	defer func() { _ = mgr.Close(context.Background()) }()

	if !st.Running || !strings.HasPrefix(st.LoopbackBaseURL, "http://127.0.0.1:") {
		t.Fatalf("expected running local server, got %+v", st)
	}

	// Token file must exist with 0600 permissions and match ONLY the running port.
	tokPath := mgr.TokenFilePath()
	fi, err := os.Stat(tokPath)
	if err != nil {
		t.Fatalf("expected runtime.token file: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms on runtime.token, got %o", fi.Mode().Perm())
	}
	tok, ok := config.ResolveManagedLocalTokenForURLFromFile(tokPath, st.LoopbackBaseURL)
	if !ok || len(tok) < 20 {
		t.Fatalf("expected valid port-bound token from runtime.token, ok=%v len=%d", ok, len(tok))
	}
	defer config.ZeroBytes(tok)

	// Unauthenticated request MUST get HTTP 401; authenticated request with resolved token gets HTTP 200.
	baseRoot := strings.TrimSuffix(st.LoopbackBaseURL, "/v1")
	respUnauth, err := http.Get(baseRoot + "/v1/models")
	if err != nil {
		t.Fatalf("unauth GET failed: %v", err)
	}
	_ = respUnauth.Body.Close()
	if respUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected HTTP 401 without Bearer token, got %d", respUnauth.StatusCode)
	}

	reqAuth, _ := http.NewRequest(http.MethodGet, baseRoot+"/v1/models", nil)
	reqAuth.Header.Set("Authorization", "Bearer "+string(tok))
	respAuth, err := http.DefaultClient.Do(reqAuth)
	if err != nil {
		t.Fatalf("auth GET failed: %v", err)
	}
	_ = respAuth.Body.Close()
	if respAuth.StatusCode != http.StatusOK {
		t.Fatalf("expected HTTP 200 with managed Bearer token, got %d", respAuth.StatusCode)
	}

	// Stop MUST remove runtime.token cleanly.
	if err := mgr.Stop(context.Background()); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if _, err := os.Stat(tokPath); !os.IsNotExist(err) {
		t.Fatalf("expected runtime.token deleted on Stop, stat err=%v", err)
	}
}
