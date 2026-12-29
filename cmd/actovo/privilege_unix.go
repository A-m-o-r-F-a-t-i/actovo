//go:build !windows

package main

import (
	"fmt"
	"os"
	"strings"
)

func isRunningElevated() bool {
	return os.Geteuid() == 0
}

func checkElevatedPrivilege(allowElevated bool) error {
	if allowElevated || strings.EqualFold(strings.TrimSpace(os.Getenv("ACTOVO_ALLOW_ELEVATED")), "true") {
		return nil
	}
	if isRunningElevated() {
		return fmt.Errorf("refusing to start Actovo Core as root; run as a non-privileged user or set --allow-elevated / ACTOVO_ALLOW_ELEVATED=true")
	}
	return nil
}
