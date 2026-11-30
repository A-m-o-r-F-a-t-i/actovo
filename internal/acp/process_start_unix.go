//go:build darwin || linux

package acp

import (
	"os/exec"

	processcontrol "github.com/A-m-o-r-F-a-t-i/actovo/internal/process"
)

func configureAgentCommand(cmd *exec.Cmd) {
	processcontrol.Configure(cmd)
}
