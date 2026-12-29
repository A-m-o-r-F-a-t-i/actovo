package bridge

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// RevealInFileManager 从旧版 WPF FileExplorerReveal 迁入：跨平台在文件管理器中定位并高亮指定路径。
func RevealInFileManager(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("文件路径必须是绝对路径")
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		command = exec.Command("explorer.exe", "/select,"+path)
	case "darwin":
		command = exec.Command("open", "-R", path)
	default:
		command = exec.Command("xdg-open", filepath.Dir(path))
	}
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }()
	return nil
}
