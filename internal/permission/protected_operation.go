package permission

import (
	"encoding/base64"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
)

const (
	ProtectVolumeRootWipe           = "volume_root_wipe"
	ProtectSystemDiskFormat         = "system_disk_format"
	ProtectRawDiskWrite             = "raw_disk_write"
	ProtectMultiVolumeDestruction   = "multi_volume_destruction"
)

var systemDriveReference = regexp.MustCompile(`(?i)\$env:systemdrive|%systemdrive%|\$\{systemdrive\}`)

// ProtectedCommand identifies explicit system-volume destruction before dispatch.
func ProtectedCommand(command string) string {
	return protectedCommand(command, 0)
}

func protectedCommand(command string, depth int) string {
	if depth > 4 {
		return ""
	}
	for _, fields := range protectedCommandWords(command) {
		tool := strings.ToLower(path.Base(strings.ReplaceAll(fields[0], "\\", "/")))
		tool = strings.TrimSuffix(tool, ".exe")
		args := fields[1:]
		var operation string
		switch tool {
		case "cmd", "bash", "sh", "zsh", "pwsh", "powershell":
			for n, argument := range args {
				switch strings.ToLower(argument) {
				case "-c", "/c", "/k", "-command":
					operation = protectedCommand(strings.Join(args[n+1:], " "), depth+1)
				case "-encodedcommand", "-enc":
					if n+1 < len(args) {
						operation = protectedCommand(decodeCommandText(args[n+1]), depth+1)
					}
				}
				if operation != "" {
					break
				}
			}
		case "rm", "remove-item", "ri", "rmdir", "rd", "del", "erase":
			if hasRecursiveDeleteFlag(args) {
				roots := countDistinctVolumeRoots(args)
				if roots > 1 {
					operation = ProtectMultiVolumeDestruction
				} else if roots == 1 {
					operation = ProtectVolumeRootWipe
				}
			}
		case "find":
			if slices.Contains(args, "-delete") && len(args) > 0 && isVolumeRoot(args[0]) {
				operation = ProtectVolumeRootWipe
			}
		case "format", "format-volume":
			if slices.ContainsFunc(args, isWindowsSystemVolume) {
				operation = ProtectSystemDiskFormat
			}
		case "clear-disk":
			operation = ProtectSystemDiskFormat
		case "diskpart":
			operation = ProtectSystemDiskFormat
		case "diskutil":
			if len(args) > 1 && (strings.EqualFold(args[0], "eraseDisk") || strings.EqualFold(args[0], "eraseVolume") || strings.EqualFold(args[0], "partitionDisk")) && args[len(args)-1] == "/" {
				operation = ProtectSystemDiskFormat
			}
		case "dd":
			for _, argument := range args {
				if target, found := strings.CutPrefix(argument, "of="); found && isRawBlockDevice(target) {
					operation = ProtectRawDiskWrite
					break
				}
			}
		default:
			if tool == "mkfs" || strings.HasPrefix(tool, "mkfs.") {
				if slices.ContainsFunc(args, isRawBlockDevice) {
					operation = ProtectSystemDiskFormat
				}
			}
		}
		if operation != "" {
			return operation
		}
	}
	return ""
}

func protectedCommandWords(command string) [][]string {
	var commands [][]string
	var fields []string
	var word strings.Builder
	var quoted rune
	flushWord := func() {
		if word.Len() > 0 {
			fields = append(fields, word.String())
			word.Reset()
		}
	}
	flushCommand := func() {
		flushWord()
		if len(fields) > 0 {
			commands = append(commands, fields)
			fields = nil
		}
	}
	for _, value := range command {
		switch {
		case quoted != 0:
			if value == quoted {
				quoted = 0
			} else {
				word.WriteRune(value)
			}
		case value == '"' || value == '\'':
			quoted = value
		case value == ';' || value == '|' || value == '&' || value == '\n':
			flushCommand()
		case unicode.IsSpace(value):
			flushWord()
		default:
			word.WriteRune(value)
		}
	}
	flushCommand()
	return commands
}

func hasRecursiveDeleteFlag(fields []string) bool {
	for _, field := range fields {
		flag := strings.ToLower(field)
		switch flag {
		case "--recursive", "-recurse", "/s":
			return true
		}
		if strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "--") && strings.ContainsRune(flag[1:], 'r') {
			if strings.Trim(flag[1:], "rfiavd") == "" {
				return true
			}
		}
	}
	return false
}

func countDistinctVolumeRoots(args []string) int {
	seen := make(map[string]struct{})
	for _, value := range args {
		if !isVolumeRoot(value) {
			continue
		}
		normalized := strings.ToLower(strings.TrimSuffix(strings.ReplaceAll(strings.TrimSpace(systemDriveReference.ReplaceAllString(value, os.Getenv("SystemDrive"))), "\\", "/"), "*"))
		seen[normalized] = struct{}{}
	}
	return len(seen)
}

func isVolumeRoot(value string) bool {
	value = strings.TrimSpace(systemDriveReference.ReplaceAllString(value, os.Getenv("SystemDrive")))
	value = strings.ReplaceAll(value, "\\", "/")
	value = strings.TrimSuffix(value, "*")
	if value == "/" {
		return true
	}
	return len(value) == 3 && value[1:] == ":/" && unicode.IsLetter(rune(value[0]))
}

func isWindowsSystemVolume(value string) bool {
	drive := strings.TrimSuffix(os.Getenv("SystemDrive"), ":")
	if drive == "" {
		return false
	}
	value = systemDriveReference.ReplaceAllString(value, drive)
	value = strings.TrimRight(value, ":/\\")
	return strings.EqualFold(value, drive)
}

func isRawBlockDevice(target string) bool {
	windows := strings.ToLower(strings.ReplaceAll(target, "/", "\\"))
	if strings.HasPrefix(windows, "\\\\.\\physicaldrive") {
		return strings.TrimPrefix(windows, "\\\\.\\physicaldrive") != "" &&
			strings.Trim(strings.TrimPrefix(windows, "\\\\.\\physicaldrive"), "0123456789") == ""
	}
	if !strings.HasPrefix(target, "/dev/") {
		return false
	}
	info, err := os.Stat(target)
	return err == nil && info.Mode()&os.ModeDevice != 0 && info.Mode()&os.ModeCharDevice == 0
}

func decodeCommandText(value string) string {
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(data)%2 != 0 {
		return ""
	}
	words := make([]uint16, len(data)/2)
	for index := range words {
		words[index] = uint16(data[2*index]) | uint16(data[2*index+1])<<8
	}
	return string(utf16.Decode(words))
}
