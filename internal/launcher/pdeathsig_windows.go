//go:build windows

package launcher

import "os/exec"

func configureLocalLLMCmd(cmd *exec.Cmd) {
	// Windows ChildGuard attaches the child PID to a KILL_ON_JOB_CLOSE Job Object.
	configureBackgroundCmd(cmd)
}
