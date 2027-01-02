//go:build !windows

package bridge

import "os/exec"

func configureHiddenCommand(*exec.Cmd) {}
