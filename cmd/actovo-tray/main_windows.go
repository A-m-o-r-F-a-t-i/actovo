//go:build windows

package main

import (
	"fmt"
	"os"

	"github.com/A-m-o-r-F-a-t-i/actovo/desktop/windows/tray"
)

func main() {
	if err := tray.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "ACTOVO.Workbench:", err)
		os.Exit(1)
	}
}
