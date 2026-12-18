//go:build unix && !linux

package launcher

import (
	"os/exec"
	"syscall"
)

func configureLocalLLMCmd(cmd *exec.Cmd) {
	configureBackgroundCmd(cmd)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}
}
