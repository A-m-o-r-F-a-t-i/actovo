package bridge

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// RevealInFileManager 从旧版 WPF FileExplorerReveal 迁入：跨平台在文件管理器中定位并高亮指定路径。
func RevealInFileManager(path string) error {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return fmt.Errorf("path is required")
	}
	abs, err := filepath.Abs(clean)
	if err != nil {
		return err
	}
	switch runtime.GOOS {
	case "windows":
		return exec.Command("explorer.exe", "/select,"+abs).Start()
	case "darwin":
		return exec.Command("open", "-R", abs).Start()
	default:
		return exec.Command("xdg-open", filepath.Dir(abs)).Start()
	}
}
