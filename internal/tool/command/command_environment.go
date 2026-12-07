package command

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
)

func (svc *Service) commandEnv(skillName string, extra map[string]string) ([]string, error) {
	return svc.commandEnvWithRuntime(skillName, extra, nil)
}

func (svc *Service) commandEnvWithRuntime(skillName string, extra, runtime map[string]string) ([]string, error) {
	env, err := svc.baseCommandEnv()
	if err != nil {
		return nil, err
	}
	overrides, err := svc.commandEnvOverrides(skillName, extra)
	if err != nil {
		return nil, err
	}
	for key, value := range overrides {
		setPlatformCommandEnv(env, key, value)
	}
	// 运行时保留变量最后写入，确保 Skill env、请求 env 和宿主映射都不能覆盖。
	for key, value := range runtime {
		setPlatformCommandEnv(env, key, value)
	}
	return formatCommandEnv(env), nil
}

func (svc *Service) internalCommandEnv(extra map[string]string) ([]string, error) {
	env, err := svc.baseCommandEnv()
	if err != nil {
		return nil, err
	}
	for key, value := range extra {
		setPlatformCommandEnv(env, key, value)
	}
	return formatCommandEnv(env), nil
}

func (svc *Service) baseCommandEnv() (map[string]string, error) {
	env := map[string]string{}
	keys := append([]string{"PATH", "LANG", "LC_ALL", "SSL_CERT_FILE", "SSL_CERT_DIR", "TEMP", "TMP"}, platformCommandEnvKeys()...)
	for _, key := range keys {
		if value := os.Getenv(key); value != "" {
			env[key] = value
		}
	}
	repairPlatformCommandEnv(env)
	env["ACTOVO_HOME"] = svc.config().AgentDockHome
	env["ACTOVO_DEFAULT_DIR"] = svc.config().AgentDockDefaultDir
	hostHome := ""
	if resolvedHome, err := os.UserHomeDir(); err == nil && resolvedHome != "" {
		hostHome = resolvedHome
		env["HOME"] = resolvedHome
	}
	// macOS 的 launchd 默认只提供系统 PATH。命令工具需要补齐常见用户级可执行目录，
	// 否则 Homebrew、~/.local/bin 中已安装的 CLI 在桌面服务里会表现为“未安装”。
	if commandPath := platformCommandPath(env["PATH"], hostHome); commandPath != "" {
		env["PATH"] = commandPath
	}
	commandTempDir := filepath.Join(svc.config().AgentDockHome, "tmp")
	env["TMPDIR"] = commandTempDir
	configurePlatformCommandTempEnv(env, commandTempDir)
	if err := os.MkdirAll(commandTempDir, 0o755); err != nil {
		return nil, fmt.Errorf("create command temp directory: %w", err)
	}
	svc.applyHostEnvMapping(env)
	return env, nil
}

// applyHostEnvMapping 只复制部署者显式声明的宿主变量；未配置的宿主环境继续保持隔离。
func (svc *Service) applyHostEnvMapping(env map[string]string) {
	for childKey, hostKey := range svc.config().CommandEnvFromEnv {
		if config.IsReservedCommandEnvironmentKey(childKey) {
			continue
		}
		if value, ok := os.LookupEnv(hostKey); ok {
			setPlatformCommandEnv(env, childKey, value)
		}
	}
}

func formatCommandEnv(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for key, value := range env {
		out = append(out, key+"="+value)
	}
	return out
}
