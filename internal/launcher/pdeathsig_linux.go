//go:build linux

package launcher

import (
	"os/exec"
	"syscall"
)

func configureLocalLLMCmd(cmd *exec.Cmd) {
	configureBackgroundCmd(cmd)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Pdeathsig: syscall.SIGTERM,
		Setpgid:   true,
	}
}
