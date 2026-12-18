//go:build unix

package launcher

import (
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const reaperCleanByte = 'C'

// parentDeathReaper holds the write end of an anonymous pipe shared with a lightweight
// child-reaper subprocess (used on macOS/BSD where kernel PR_SET_PDEATHSIG does not exist).
// If dive-launcher crashes or is SIGKILLed, the kernel immediately closes pipeW, waking the
// reaper at fd 3 to SIGTERM/SIGKILL the managed llama-server process group with zero polling.
type parentDeathReaper struct {
	once  sync.Once
	pipeW *os.File
}

// Disarm signals clean shutdown (after the managed child has already exited) so the reaper
// exits immediately without signaling any PGID, eliminating PID-reuse risk.
func (r *parentDeathReaper) Disarm() {
	if r == nil {
		return
	}
	r.once.Do(func() {
		if r.pipeW != nil {
			_, _ = r.pipeW.Write([]byte{reaperCleanByte})
			_ = r.pipeW.Close()
		}
	})
}

// spawnParentDeathReaper launches launcherBin with -internal-reap-pgid <childPGID> in its own
// process group, inheriting pipeR at fd 3.
func spawnParentDeathReaper(launcherBin string, childPGID int) (*parentDeathReaper, error) {
	bin := strings.TrimSpace(launcherBin)
	if bin == "" || childPGID <= 1 {
		return nil, nil
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(bin, "-internal-reap-pgid", strconv.Itoa(childPGID))
	cmd.ExtraFiles = []*os.File{r}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil, err
	}
	_ = r.Close()
	go func() { _ = cmd.Wait() }()
	return &parentDeathReaper{pipeW: w}, nil
}

// RunChildPGIDReaper is executed by dive-launcher -internal-reap-pgid <pgid>.
// It blocks on inherited fd 3 until either:
//   - parent writes 'C' (clean stop already finished) -> exits 0 with no signals, OR
//   - fd 3 hits EOF (parent exited/crashed/SIGKILLed) -> SIGTERM then bounded SIGKILL to -childPGID.
func RunChildPGIDReaper(childPGID int) int {
	if childPGID <= 1 {
		return 0
	}
	pipeR := os.NewFile(3, "parent-liveness-pipe")
	if pipeR == nil {
		return 0
	}
	defer func() { _ = pipeR.Close() }()

	var buf [1]byte
	n, err := pipeR.Read(buf[:])
	if n == 1 && buf[0] == reaperCleanByte {
		return 0
	}
	if err != nil && err != io.EOF && n == 0 {
		// Pipe error still means parent side is gone; proceed to reap.
	}

	_ = syscall.Kill(-childPGID, syscall.SIGTERM)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if kerr := syscall.Kill(-childPGID, 0); kerr == syscall.ESRCH {
			return 0
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(-childPGID, syscall.SIGKILL)
	return 0
}
