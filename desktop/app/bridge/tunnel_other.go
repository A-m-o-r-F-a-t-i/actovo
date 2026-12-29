//go:build !windows

package bridge

import "os/exec"

func hideTunnelWindow(_ *exec.Cmd) {}
