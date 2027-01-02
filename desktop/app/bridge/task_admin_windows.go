//go:build windows

package bridge

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

const defaultScheduledTaskName = "ACTOVO"

type taskAdminRequest struct {
	Action          string
	TaskName        string
	BackupDirectory string
	LauncherPath    string
	RuntimeRoot     string
	UserSID         string
	UserName        string
	Enabled         *bool
}

type taskBackupState struct {
	SchemaVersion      int    `json:"SchemaVersion"`
	Exists             bool   `json:"Exists"`
	WasEnabled         bool   `json:"WasEnabled"`
	WasRunning         bool   `json:"WasRunning"`
	SecurityDescriptor string `json:"SecurityDescriptor,omitempty"`
	XmlDigest          string `json:"XmlDigest,omitempty"`
}

/**
 * MaybeRunTaskAdmin 拦截 Windows 安装/升级/卸载传入的 --task-admin 参数，
 * 在拉起 GUI 窗口之前完成计划任务事务管理。
 * 参数 args：命令行参数切片（不含程序名）。
 * 返回值：进程退出码及是否已接管执行。
 */
func MaybeRunTaskAdmin(args []string) (int, bool) {
	if runtimeRoot, ok := parseFlagWithValue(args, "--run-core-task", "--runtime-root"); ok {
		return runCoreTask(runtimeRoot), true
	}
	if runtimeRoot, ok := parseFlagWithValue(args, "--start-core", "--runtime-root"); ok {
		if runtimeRoot == "" {
			runtimeRoot = ResolveRuntimeRoot()
		}
		return runRuntimeCLICommand(runtimeRoot, "service", "start", "--runtime-root", runtimeRoot), true
	}
	if runtimeRoot, ok := parseFlagWithValue(args, "--start-tunnel", "--runtime-root"); ok {
		if runtimeRoot == "" {
			runtimeRoot = ResolveRuntimeRoot()
		}
		return runRuntimeCLICommand(runtimeRoot, "tunnel", "start", "--runtime-root", runtimeRoot), true
	}
	hasFlag := false
	for _, arg := range args {
		if strings.EqualFold(arg, "--task-admin") {
			hasFlag = true
			break
		}
	}
	if !hasFlag {
		return 0, false
	}

	req, err := parseTaskAdminArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1, true
	}
	if err := executeTaskAdmin(req); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1, true
	}
	return 0, true
}

func parseTaskAdminArgs(args []string) (taskAdminRequest, error) {
	read := func(name string, required bool) (string, error) {
		for i := 0; i < len(args)-1; i++ {
			if strings.EqualFold(args[i], name) {
				v := strings.TrimSpace(args[i+1])
				if v != "" {
					return v, nil
				}
				break
			}
		}
		if required {
			return "", fmt.Errorf("missing required argument: %s", name)
		}
		return "", nil
	}

	action, err := read("--task-admin", true)
	if err != nil {
		return taskAdminRequest{}, err
	}
	switch action {
	case "prepare-elevated", "prepare-standard", "restore", "remove", "set-enabled":
	default:
		return taskAdminRequest{}, fmt.Errorf("unsupported --task-admin action: %s", action)
	}

	taskName, _ := read("--task-name", false)
	if taskName == "" {
		taskName = defaultScheduledTaskName
	}
	if strings.ContainsAny(taskName, `\/`) {
		return taskAdminRequest{}, fmt.Errorf("invalid --task-name: %s", taskName)
	}

	backupDir, _ := read("--backup-directory", false)
	launcherPath, _ := read("--launcher-path", false)
	runtimeRoot, _ := read("--runtime-root", false)
	userSID, _ := read("--user-sid", false)
	userName, _ := read("--user-name", false)
	enabledRaw, _ := read("--enabled", false)

	var enabled *bool
	if enabledRaw != "" {
		switch strings.ToLower(enabledRaw) {
		case "true":
			v := true
			enabled = &v
		case "false":
			v := false
			enabled = &v
		default:
			return taskAdminRequest{}, fmt.Errorf("invalid boolean for --enabled: %s", enabledRaw)
		}
	}

	return taskAdminRequest{
		Action:          action,
		TaskName:        taskName,
		BackupDirectory: backupDir,
		LauncherPath:    launcherPath,
		RuntimeRoot:     runtimeRoot,
		UserSID:         userSID,
		UserName:        userName,
		Enabled:         enabled,
	}, nil
}

func executeTaskAdmin(req taskAdminRequest) error {
	token := windows.GetCurrentProcessToken()
	if !token.IsElevated() {
		return errors.New("计划任务管理需要管理员权限")
	}
	if req.Action == "prepare-elevated" || req.Action == "set-enabled" {
		current, err := token.GetTokenUser()
		if err != nil {
			return err
		}
		if err := checkTaskAdminUser(req.UserSID, current.User.Sid.String()); err != nil {
			return err
		}
	}
	switch req.Action {
	case "prepare-elevated", "prepare-standard":
		if strings.TrimSpace(req.BackupDirectory) == "" {
			return errors.New("backup directory is required")
		}
		if strings.TrimSpace(req.RuntimeRoot) == "" {
			return errors.New("runtime root is required")
		}
		if err := saveTaskBackup(req.TaskName, req.BackupDirectory); err != nil {
			return err
		}
		_ = removeScheduledTask(req.TaskName)
		if err := stopInstalledRuntime(req.RuntimeRoot); err != nil {
			_ = restoreTaskBackup(req.TaskName, req.BackupDirectory, req.RuntimeRoot)
			return err
		}
		if req.Action == "prepare-elevated" {
			if err := createElevatedTask(req); err != nil {
				_ = restoreTaskBackup(req.TaskName, req.BackupDirectory, req.RuntimeRoot)
				return err
			}
		}
		return nil

	case "restore":
		if strings.TrimSpace(req.BackupDirectory) == "" {
			return errors.New("backup directory is required")
		}
		if strings.TrimSpace(req.RuntimeRoot) == "" {
			return errors.New("runtime root is required")
		}
		return restoreTaskBackup(req.TaskName, req.BackupDirectory, req.RuntimeRoot)

	case "remove":
		if strings.TrimSpace(req.RuntimeRoot) == "" {
			return errors.New("runtime root is required")
		}
		if err := removeScheduledTask(req.TaskName); err != nil {
			return err
		}
		return stopInstalledRuntime(req.RuntimeRoot)

	case "set-enabled":
		if req.Enabled == nil {
			return errors.New("--enabled is required for set-enabled")
		}
		return setScheduledTaskEnabled(req.TaskName, *req.Enabled)
	}
	return fmt.Errorf("unsupported action: %s", req.Action)
}

func checkTaskAdminUser(expectedSID, currentSID string) error {
	if expectedSID == "" || !strings.EqualFold(expectedSID, currentSID) {
		return errors.New("提权操作必须由当前 Windows 用户确认")
	}
	return nil
}

func runPowerShellHidden(script string) (string, error) {
	script = "$ProgressPreference = 'SilentlyContinue'\n" + script
	u16 := utf16.Encode([]rune(script))
	buf := make([]byte, len(u16)*2)
	for i, c := range u16 {
		buf[i*2] = byte(c)
		buf[i*2+1] = byte(c >> 8)
	}
	encoded := base64.StdEncoding.EncodeToString(buf)

	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand", encoded)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return strings.TrimSpace(string(exitErr.Stderr)), err
		}
		return strings.TrimSpace(string(out)), err
	}
	return strings.TrimSpace(string(out)), nil
}

func psQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func saveTaskBackup(taskName, backupDir string) error {
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return err
	}
	statePath := filepath.Join(backupDir, "state.json")
	if _, err := os.Stat(statePath); err == nil {
		return errors.New("scheduled task backup already exists")
	}

	script := fmt.Sprintf(`
$ErrorActionPreference = 'Stop'
$svc = New-Object -ComObject Schedule.Service
$svc.Connect()
$root = $svc.GetFolder('\')
try {
  $task = $root.GetTask(%s)
} catch {
  @{ exists = $false } | ConvertTo-Json -Compress
  exit 0
}
@{
  exists = $true
  wasEnabled = [bool]$task.Enabled
  wasRunning = ([int]$task.State -eq 4)
  sddl = [string]$task.GetSecurityDescriptor(4)
  xml = [string]$task.Xml
} | ConvertTo-Json -Compress -Depth 4
`, psQuote(taskName))

	out, err := runPowerShellHidden(script)
	if err != nil {
		return fmt.Errorf("failed to inspect scheduled task: %w (%s)", err, out)
	}

	var parsed struct {
		Exists     bool   `json:"exists"`
		WasEnabled bool   `json:"wasEnabled"`
		WasRunning bool   `json:"wasRunning"`
		SDDL       string `json:"sddl"`
		XML        string `json:"xml"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		return fmt.Errorf("failed to parse scheduled task backup payload: %w", err)
	}

	state := taskBackupState{SchemaVersion: 2, Exists: parsed.Exists}
	if parsed.Exists {
		state.WasEnabled = parsed.WasEnabled
		state.WasRunning = parsed.WasRunning
		state.SecurityDescriptor = parsed.SDDL
		sum := sha256.Sum256([]byte(parsed.XML))
		state.XmlDigest = strings.ToUpper(hex.EncodeToString(sum[:]))
		if err := writeUTF16LEFile(filepath.Join(backupDir, "task.xml"), parsed.XML); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return os.WriteFile(statePath, raw, 0o600)
}

func writeUTF16LEFile(path, content string) error {
	u16 := utf16.Encode([]rune(content))
	buf := make([]byte, 2+len(u16)*2)
	buf[0], buf[1] = 0xFF, 0xFE
	for i, c := range u16 {
		buf[2+i*2] = byte(c)
		buf[2+i*2+1] = byte(c >> 8)
	}
	return os.WriteFile(path, buf, 0o600)
}

func readUTF16OrUTF8File(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		n := (len(data) - 2) / 2
		u16 := make([]uint16, n)
		for i := 0; i < n; i++ {
			u16[i] = uint16(data[2+i*2]) | uint16(data[2+i*2+1])<<8
		}
		return string(utf16.Decode(u16)), nil
	}
	return string(data), nil
}

func restoreTaskBackup(taskName, backupDir, runtimeRoot string) error {
	statePath := filepath.Join(backupDir, "state.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		return err
	}
	var state taskBackupState
	if err := json.Unmarshal(raw, &state); err != nil {
		return err
	}
	if !state.Exists {
		_ = removeScheduledTask(taskName)
		if runtimeRoot != "" {
			_ = stopInstalledRuntime(runtimeRoot)
		}
		return nil
	}
	xmlText, err := readUTF16OrUTF8File(filepath.Join(backupDir, "task.xml"))
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(xmlText))
	if state.XmlDigest != "" && !strings.EqualFold(state.XmlDigest, hex.EncodeToString(sum[:])) {
		return errors.New("scheduled task backup XML digest mismatch")
	}
	enabledVal := "$false"
	if state.WasEnabled {
		enabledVal = "$true"
	}
	script := fmt.Sprintf(`
$ErrorActionPreference = 'Stop'
$svc = New-Object -ComObject Schedule.Service
$svc.Connect()
$root = $svc.GetFolder('\')
$xml = [IO.File]::ReadAllText(%s)
$task = $root.RegisterTask(%s, $xml, 6, $null, $null, 3, %s)
$task.Enabled = %s
`, psQuote(filepath.Join(backupDir, "task.xml")), psQuote(taskName), psQuote(state.SecurityDescriptor), enabledVal)
	out, err := runPowerShellHidden(script)
	if err != nil {
		return fmt.Errorf("failed to restore scheduled task: %w (%s)", err, out)
	}
	return nil
}

func removeScheduledTask(taskName string) error {
	script := fmt.Sprintf(`
$ErrorActionPreference = 'Stop'
$svc = New-Object -ComObject Schedule.Service
$svc.Connect()
$root = $svc.GetFolder('\')
try {
  $task = $root.GetTask(%s)
  try { $task.Stop(0) } catch {}
  $root.DeleteTask(%s, 0)
} catch {}
`, psQuote(taskName), psQuote(taskName))
	out, err := runPowerShellHidden(script)
	if err != nil {
		return fmt.Errorf("failed to remove scheduled task: %w (%s)", err, out)
	}
	return nil
}

func setScheduledTaskEnabled(taskName string, enabled bool) error {
	val := "$false"
	if enabled {
		val = "$true"
	}
	script := fmt.Sprintf(`
$ErrorActionPreference = 'Stop'
$svc = New-Object -ComObject Schedule.Service
$svc.Connect()
$root = $svc.GetFolder('\')
$task = $root.GetTask(%s)
$task.Enabled = %s
`, psQuote(taskName), val)
	out, err := runPowerShellHidden(script)
	if err != nil {
		return fmt.Errorf("failed to update scheduled task enabled state: %w (%s)", err, out)
	}
	return nil
}

func parseFlagWithValue(args []string, triggerFlag, valueFlag string) (string, bool) {
	found := false
	for _, arg := range args {
		if strings.EqualFold(arg, triggerFlag) {
			found = true
			break
		}
	}
	if !found {
		return "", false
	}
	for i := 0; i < len(args)-1; i++ {
		if strings.EqualFold(args[i], valueFlag) {
			return strings.TrimSpace(args[i+1]), true
		}
	}
	return "", true
}

func runRuntimeCLICommand(runtimeRoot string, args ...string) int {
	if runtimeRoot == "" {
		fmt.Fprintln(os.Stderr, "missing --runtime-root")
		return 2
	}
	binary := filepath.Join(runtimeRoot, "bin", "actovo-cli.exe")
	if _, err := os.Stat(binary); err != nil {
		fmt.Fprintf(os.Stderr, "core shim not found: %s\n", binary)
		return 1
	}
	workDir := filepath.Join(os.Getenv("USERPROFILE"), "ACTOVO")
	_ = os.MkdirAll(workDir, 0o755)
	cmd := exec.Command(binary, args...)
	cmd.Dir = workDir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	}
	return 0
}

func runCoreTask(runtimeRoot string) int {
	if runtimeRoot == "" {
		fmt.Fprintln(os.Stderr, "missing --runtime-root for --run-core-task")
		return 2
	}
	return runRuntimeCLICommand(runtimeRoot, "service", "launch-core", "--runtime-root", runtimeRoot)
}

func createElevatedTask(req taskAdminRequest) error {
	if strings.TrimSpace(req.LauncherPath) == "" {
		return errors.New("launcher path is required for prepare-elevated")
	}
	userID := req.UserSID
	if userID == "" {
		userID = req.UserName
	}
	sddl := fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;%s)", userID)
	script := fmt.Sprintf(`
$ErrorActionPreference = 'Stop'
$svc = New-Object -ComObject Schedule.Service
$svc.Connect()
$root = $svc.GetFolder('\')
$def = $svc.NewTask(0)
$def.RegistrationInfo.Description = 'ACTOVO'
$def.Principal.UserId = %s
$def.Principal.LogonType = 3
$def.Principal.RunLevel = 1
$def.Settings.Enabled = $false
$def.Settings.MultipleInstances = 2
$def.Settings.DisallowStartIfOnBatteries = $false
$def.Settings.StopIfGoingOnBatteries = $false
$def.Settings.ExecutionTimeLimit = 'PT0S'
$trigger = $def.Triggers.Create(9)
$trigger.UserId = %s
$action = $def.Actions.Create(0)
$action.Path = %s
$action.Arguments = '--run-core-task --runtime-root ' + ('"' + %s + '"')
$task = $root.RegisterTaskDefinition(%s, $def, 6, $null, $null, 3)
$task.Enabled = $false
$task.SetSecurityDescriptor(%s, 0)
`, psQuote(userID), psQuote(userID), psQuote(req.LauncherPath), psQuote(req.RuntimeRoot), psQuote(req.TaskName), psQuote(sddl))
	out, err := runPowerShellHidden(script)
	if err != nil {
		return fmt.Errorf("failed to create elevated scheduled task: %w (%s)", err, out)
	}
	return nil
}

func stopInstalledRuntime(runtimeRoot string) error {
	root, err := filepath.Abs(runtimeRoot)
	if err != nil {
		return err
	}
	expected := []string{
		filepath.Join(root, "bin", "actovo-cli.exe"),
		filepath.Join(root, "bin", "ACTOVO.exe"),
	}
	if raw, err := os.ReadFile(filepath.Join(root, "active-version.json")); err == nil {
		var active struct {
			ActiveVersion   string `json:"active_version"`
			FallbackVersion string `json:"fallback_version"`
		}
		if json.Unmarshal(raw, &active) == nil {
			for _, v := range []string{active.ActiveVersion, active.FallbackVersion} {
				v = strings.TrimPrefix(strings.TrimSpace(v), "v")
				if v != "" {
					gen := filepath.Join(root, "versions", "v"+v)
					expected = append(expected,
						filepath.Join(gen, "actovo-core.exe"),
						filepath.Join(gen, "ACTOVO.exe"),
					)
				}
			}
		}
	}

	deadline := time.Now().Add(15 * time.Second)
	var quoted []string
	for _, p := range expected {
		quoted = append(quoted, psQuote(p))
	}
	listExpr := "@(" + strings.Join(quoted, ",") + ")"
	script := fmt.Sprintf(`
$ErrorActionPreference = 'SilentlyContinue'
$targets = [System.Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
foreach ($p in %s) { [void]$targets.Add([IO.Path]::GetFullPath($p)) }
$procs = Get-Process -Name 'actovo-cli','actovo-core','ACTOVO' -ErrorAction SilentlyContinue
foreach ($proc in $procs) {
  try {
    $fn = $proc.MainModule.FileName
    if ($fn -and $targets.Contains([IO.Path]::GetFullPath($fn))) {
      Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue
    }
  } catch {}
}
`, listExpr)
	for {
		_, _ = runPowerShellHidden(script)
		locked := false
		for _, p := range expected {
			if _, err := os.Stat(p); err != nil {
				continue
			}
			f, err := os.OpenFile(p, os.O_RDWR, 0)
			if err != nil {
				locked = true
				break
			}
			_ = f.Close()
		}
		if !locked {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("timed out stopping installed ACTOVO runtime")
		}
		time.Sleep(250 * time.Millisecond)
	}
}
