//go:build windows

package bridge

import (
	"os/exec"
	"syscall"
)

func configureHiddenCommand(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
