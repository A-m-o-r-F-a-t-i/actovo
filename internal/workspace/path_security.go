package workspace

import (
	"errors"
	"runtime"
	"strings"
)

// ValidatePathSafety 拦截 Windows 设备路径、未授权 UNC 共享路径与 NTFS 备用数据流（ADS）冒号语法。
func ValidatePathSafety(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.Contains(trimmed, "\x00") {
		return errors.New("path contains null byte")
	}
	// 拒绝 Windows 设备命名空间路径（\\?\ 与 \\.\）以及未授权 UNC 路径（\\server\share 或 //server/share）。
	if strings.HasPrefix(trimmed, `\\?\`) || strings.HasPrefix(trimmed, `\\.\`) ||
		strings.HasPrefix(trimmed, `//?/`) || strings.HasPrefix(trimmed, `//./`) {
		return errors.New("device namespace paths are not permitted")
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
		return errors.New("UNC network share paths are not permitted")
	}
	// Windows 下除盘符位置（如 C:\...）外的冒号均可能是 NTFS Alternate Data Stream（file.txt:stream）。
	if runtime.GOOS == "windows" || (len(trimmed) >= 2 && isASCIIAlpha(trimmed[0]) && trimmed[1] == ':') {
		check := trimmed
		if len(check) >= 2 && isASCIIAlpha(check[0]) && check[1] == ':' {
			check = check[2:]
		}
		if strings.Contains(check, ":") {
			return errors.New("NTFS alternate data stream colon syntax is not permitted")
		}
	}
	return nil
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
