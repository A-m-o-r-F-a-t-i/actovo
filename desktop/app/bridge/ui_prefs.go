package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// UIPreferences 保存本客户端独立的界面偏好，不写入 Core 权限或共享配置。
type UIPreferences struct {
	Theme            string `json:"theme"`
	Density          string `json:"density"`
	Language         string `json:"language"`
	SidebarCollapsed bool   `json:"sidebar_collapsed"`
	ShowGoalMode     bool   `json:"show_goal_mode"`
}

// DefaultUIPreferences 返回符合 ACTOVO 规范的默认偏好（目标模式默认关闭）。
func DefaultUIPreferences() UIPreferences {
	return UIPreferences{
		Theme:            "dark",
		Density:          "comfortable",
		Language:         "zh-CN",
		SidebarCollapsed: false,
		ShowGoalMode:     false,
	}
}

// UIPrefsStore 负责将 UI 偏好安全读写到运行时目录下的 ui-preferences.json。
type UIPrefsStore struct {
	mu   sync.Mutex
	path string
}

/**
 * NewUIPrefsStore 创建基于指定运行时目录的偏好存储。
 * 参数 runtimeRoot：ACTOVO 运行时根目录。
 * 返回值：可并发安全读写的存储实例。
 */
func NewUIPrefsStore(runtimeRoot string) *UIPrefsStore {
	return &UIPrefsStore{
		path: filepath.Join(runtimeRoot, "ui-preferences.json"),
	}
}

/**
 * Load 读取本地 UI 偏好；文件缺失或字段无效时回退默认值。
 * 返回值：归一化后的界面偏好。
 */
func (s *UIPrefsStore) Load() UIPreferences {
	s.mu.Lock()
	defer s.mu.Unlock()

	prefs := DefaultUIPreferences()
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return prefs
	}
	_ = json.Unmarshal(raw, &prefs)
	return normalizeUIPrefs(prefs)
}

/**
 * Save 校验并以临时文件原子替换方式持久化 UI 偏好。
 * 参数 prefs：待保存的界面偏好。
 * 返回值：保存后的归一化偏好与可能出现的写入错误。
 */
func (s *UIPrefsStore) Save(prefs UIPreferences) (UIPreferences, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prefs = normalizeUIPrefs(prefs)
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return prefs, err
	}
	data, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return prefs, err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return prefs, err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return prefs, err
	}
	return prefs, nil
}

func normalizeUIPrefs(p UIPreferences) UIPreferences {
	switch p.Theme {
	case "dark", "light", "system":
	default:
		p.Theme = "dark"
	}
	switch p.Density {
	case "comfortable", "compact":
	default:
		p.Density = "comfortable"
	}
	switch p.Language {
	case "zh-CN", "en", "system":
	default:
		p.Language = "zh-CN"
	}
	return p
}
