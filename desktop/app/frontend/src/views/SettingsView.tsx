import { useEffect } from 'react';
import { RefreshCw } from 'lucide-react';
import { desktopVersion } from '../api/client';
import { useAppStore } from '../store/useAppStore';
import type { SettingsSection } from '../types/actovo';

const GROUPS: Array<{ title: string; items: Array<{ id: SettingsSection; label: string }> }> = [
  {
    title: '应用',
    items: [
      { id: 'general', label: '常规' },
      { id: 'appearance', label: '外观' },
      { id: 'test-features', label: '测试功能' },
    ],
  },
  {
    title: '服务与连接',
    items: [
      { id: 'runtime', label: 'Core 与运行环境' },
      { id: 'connection', label: '连接与绑定' },
      { id: 'interconnect', label: '设备互联' },
      { id: 'network', label: '网络与代理' },
    ],
  },
  {
    title: '规则与数据',
    items: [
      { id: 'permissions', label: '权限与审批' },
      { id: 'workspaces', label: '工作区与数据路径' },
      { id: 'data', label: '数据与导入' },
      { id: 'updates', label: '更新' },
      { id: 'logs', label: '日志与诊断' },
      { id: 'about', label: '关于' },
    ],
  },
];

function SettingRow({
  settingKey,
  highlighted = false,
  label,
  description,
  control,
}: {
  settingKey?: string;
  highlighted?: boolean;
  label: string;
  description?: string;
  control: React.ReactNode;
}) {
  return (
    <div
      data-setting-key={settingKey}
      className={`flex items-center justify-between gap-6 border-b border-[var(--border-subtle)] px-2 py-4 transition-colors ${
        highlighted ? 'rounded-[8px] bg-[var(--bg-selected)] ring-1 ring-[var(--accent-action)]' : ''
      }`}
    >
      <div className="min-w-0">
        <div className="text-[14px] text-[var(--text-primary)]">{label}</div>
        {description && (
          <div className="mt-0.5 text-[12px] text-[var(--text-secondary)]">{description}</div>
        )}
      </div>
      <div className="shrink-0">{control}</div>
    </div>
  );
}

function Toggle({
  checked,
  onChange,
  label,
  disabled = false,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  label: string;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={`relative h-6 w-11 rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-45 ${
        checked ? 'bg-[var(--accent-action)]' : 'bg-[var(--bg-selected)]'
      }`}
    >
      <span
        className={`absolute top-0.5 h-5 w-5 rounded-full bg-white transition-transform ${
          checked ? 'left-[22px]' : 'left-0.5'
        }`}
      />
    </button>
  );
}

export function SettingsView() {
  const sidebarCollapsed = useAppStore((s) => s.prefs.sidebar_collapsed);
  const section = useAppStore((s) => s.settingsSection);
  const setSection = useAppStore((s) => s.setSettingsSection);
  const prefs = useAppStore((s) => s.prefs);
  const updatePrefs = useAppStore((s) => s.updatePrefs);
  const runtime = useAppStore((s) => s.runtime);
  const health = useAppStore((s) => s.health);
  const serviceStatus = useAppStore((s) => s.serviceStatus);
  const serviceBusy = useAppStore((s) => s.serviceBusy);
  const serviceError = useAppStore((s) => s.serviceError);
  const refreshHealth = useAppStore((s) => s.refreshHealth);
  const setAutostart = useAppStore((s) => s.setAutostart);
  const controlService = useAppStore((s) => s.controlService);
  const highlightedSettingKey = useAppStore((s) => s.highlightedSettingKey);
  const setHighlightedSettingKey = useAppStore((s) => s.setHighlightedSettingKey);

  useEffect(() => {
    if (!highlightedSettingKey) return;
    const node = document.querySelector(`[data-setting-key="${highlightedSettingKey}"]`);
    if (node instanceof HTMLElement) {
      node.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }
    const timer = window.setTimeout(() => setHighlightedSettingKey(null), 2200);
    return () => window.clearTimeout(timer);
  }, [highlightedSettingKey, section, setHighlightedSettingKey]);

  const sectionLabel =
    GROUPS.flatMap((g) => g.items).find((item) => item.id === section)?.label ?? '常规';

  return (
    <div className="flex min-w-0 flex-1 overflow-hidden">
      {!sidebarCollapsed && (
        <aside
          aria-label="设置分类"
          className="flex h-full w-[240px] shrink-0 flex-col overflow-y-auto border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-3"
        >
          <h2 className="px-2 pb-2 pt-1 text-[14px] font-semibold text-[var(--text-primary)]">设置</h2>
          {GROUPS.map((group) => (
            <div key={group.title} className="mt-3">
              <div className="px-2.5 pb-1 text-[11px] font-medium text-[var(--text-disabled)]">
                {group.title}
              </div>
              <div className="space-y-0.5">
                {group.items.map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => setSection(item.id)}
                    className={`flex h-8 w-full items-center rounded-[8px] px-2.5 text-left text-[13px] ${
                      section === item.id
                        ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                        : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                    }`}
                  >
                    {item.label}
                  </button>
                ))}
              </div>
            </div>
          ))}
        </aside>
      )}

      <main className="flex-1 overflow-y-auto bg-[var(--bg-content)] px-8 py-6">
        <div className="mx-auto max-w-[840px]">
          <div className="flex items-center justify-between border-b border-[var(--border-subtle)] pb-4">
            <h1 className="text-[20px] font-semibold text-[var(--text-primary)]">{sectionLabel}</h1>
            {section === 'runtime' && (
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  disabled={serviceBusy}
                  onClick={() => void controlService(health.reachable ? 'restart' : 'start')}
                  className="flex h-8 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)] disabled:opacity-50"
                >
                  {serviceBusy ? '处理中…' : health.reachable ? '重启 Core' : '启动 Core'}
                </button>
                <button
                  type="button"
                  onClick={() => void refreshHealth()}
                  className="flex h-8 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  <RefreshCw size={13} />
                  检测状态
                </button>
              </div>
            )}
          </div>

          <div className="mt-1">
            {section === 'general' && (
              <>
                <SettingRow
                  settingKey="general.language"
                  highlighted={highlightedSettingKey === 'general.language'}
                  label="界面语言"
                  control={
                    <select
                      value={prefs.language}
                      onChange={(e) =>
                        void updatePrefs({
                          language: e.target.value as typeof prefs.language,
                        })
                      }
                      className="h-8 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-2.5 text-[13px] outline-none"
                    >
                      <option value="zh-CN">简体中文</option>
                      <option value="en">English</option>
                      <option value="system">跟随系统</option>
                    </select>
                  }
                />
                <SettingRow
                  settingKey="general.autostart"
                  highlighted={highlightedSettingKey === 'general.autostart'}
                  label="开机自启动"
                  description={
                    serviceError
                      ? serviceError
                      : runtime?.platform === 'darwin'
                        ? '请在系统设置 → 登录项中管理'
                        : serviceStatus?.supported
                          ? '登录系统时自动在后台启动 ACTOVO Core 与托盘'
                          : serviceStatus?.error || '未检测到支持的本机服务安装'
                  }
                  control={
                    <Toggle
                      label="开机自启动"
                      checked={serviceStatus?.startup_enabled ?? false}
                      disabled={serviceBusy || !serviceStatus?.supported}
                      onChange={(next) => void setAutostart(next)}
                    />
                  }
                />
                <SettingRow
                  settingKey="general.default-page"
                  highlighted={highlightedSettingKey === 'general.default-page'}
                  label="默认启动页面"
                  description="启动 ACTOVO 时打开的首屏"
                  control={<span className="text-[13px] text-[var(--text-secondary)]">任务</span>}
                />
              </>
            )}

            {section === 'appearance' && (
              <>
                <SettingRow
                  settingKey="appearance.theme"
                  highlighted={highlightedSettingKey === 'appearance.theme'}
                  label="主题"
                  description="纯中性炭黑深色与暖白浅色"
                  control={
                    <select
                      value={prefs.theme}
                      onChange={(e) =>
                        void updatePrefs({
                          theme: e.target.value as typeof prefs.theme,
                        })
                      }
                      className="h-8 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-2.5 text-[13px] outline-none"
                    >
                      <option value="dark">深色</option>
                      <option value="light">浅色</option>
                      <option value="system">跟随系统</option>
                    </select>
                  }
                />
                <SettingRow
                  settingKey="appearance.density"
                  highlighted={highlightedSettingKey === 'appearance.density'}
                  label="界面密度"
                  description="控制执行消息集折叠组头高度（60 / 52）"
                  control={
                    <select
                      value={prefs.density}
                      onChange={(e) =>
                        void updatePrefs({
                          density: e.target.value as typeof prefs.density,
                        })
                      }
                      className="h-8 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-2.5 text-[13px] outline-none"
                    >
                      <option value="comfortable">常规</option>
                      <option value="compact">紧凑</option>
                    </select>
                  }
                />
              </>
            )}

            {section === 'test-features' && (
              <SettingRow
                settingKey="test-features.goal-mode"
                highlighted={highlightedSettingKey === 'test-features.goal-mode'}
                label="显示目标模式"
                description="默认关闭；开启后仅在获准且处于运行中的任务输入区显示目标模式开关"
                control={
                  <Toggle
                    label="显示目标模式"
                    checked={prefs.show_goal_mode}
                    onChange={(next) => void updatePrefs({ show_goal_mode: next })}
                  />
                }
              />
            )}

            {section === 'runtime' && (
              <>
                {serviceError && (
                  <div className="mt-3 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-4 py-2.5 text-[12px] text-[var(--status-warn)]">
                    {serviceError}
                  </div>
                )}
                <SettingRow
                  settingKey="runtime.status"
                  highlighted={highlightedSettingKey === 'runtime.status'}
                  label="Core 服务状态"
                  description={health.error ?? (health.reachable ? `延迟 ${health.latency_ms} ms` : '等待本机 Core 启动')}
                  control={
                    <span
                      className={`text-[13px] font-medium ${
                        health.reachable ? 'text-[var(--status-ok)]' : 'text-[var(--text-secondary)]'
                      }`}
                    >
                      {health.reachable ? '正在运行' : '未连接'}
                    </span>
                  }
                />
                <SettingRow
                  settingKey="runtime.origin"
                  highlighted={highlightedSettingKey === 'runtime.origin'}
                  label="本机监听地址"
                  control={
                    <code className="font-mono text-[13px] text-[var(--text-secondary)]">
                      {runtime?.local_origin ?? 'http://127.0.0.1:8765'}
                    </code>
                  }
                />
                <SettingRow
                  settingKey="runtime.config-path"
                  highlighted={highlightedSettingKey === 'runtime.config-path'}
                  label="配置文件路径"
                  control={
                    <code className="font-mono text-[12px] text-[var(--text-secondary)]">
                      {runtime?.config_path ?? '~/.actovo/config.toml'}
                    </code>
                  }
                />
                <SettingRow
                  settingKey="runtime.root"
                  highlighted={highlightedSettingKey === 'runtime.root'}
                  label="运行时目录"
                  control={
                    <code className="font-mono text-[12px] text-[var(--text-secondary)]">
                      {runtime?.runtime_root || '默认应用数据目录'}
                    </code>
                  }
                />
              </>
            )}

            {section === 'permissions' && (
              <>
                <SettingRow
                  settingKey="permissions.no-wipe-root"
                  highlighted={highlightedSettingKey === 'permissions.no-wipe-root'}
                  label="禁止清空整盘或系统根目录"
                  description="系统破坏硬保护（本机安全默认）"
                  control={<span className="text-[12px] text-[var(--accent-action)]">已启用</span>}
                />
                <SettingRow
                  settingKey="permissions.no-format"
                  highlighted={highlightedSettingKey === 'permissions.no-format'}
                  label="禁止格式化系统或启动分区"
                  description="系统破坏硬保护（本机安全默认）"
                  control={<span className="text-[12px] text-[var(--accent-action)]">已启用</span>}
                />
                <SettingRow
                  settingKey="permissions.no-raw-disk"
                  highlighted={highlightedSettingKey === 'permissions.no-raw-disk'}
                  label="禁止覆写原始块设备"
                  description="系统破坏硬保护（本机安全默认）"
                  control={<span className="text-[12px] text-[var(--accent-action)]">已启用</span>}
                />
                <SettingRow
                  settingKey="permissions.no-bulk-system"
                  highlighted={highlightedSettingKey === 'permissions.no-bulk-system'}
                  label="禁止批量破坏系统关键目录"
                  description="系统破坏硬保护（本机安全默认）"
                  control={<span className="text-[12px] text-[var(--accent-action)]">已启用</span>}
                />
              </>
            )}

            {section === 'about' && (
              <>
                <SettingRow
                  settingKey="about.name"
                  highlighted={highlightedSettingKey === 'about.name'}
                  label="产品名称"
                  control={<span className="text-[13px] text-[var(--text-primary)]">ACTOVO</span>}
                />
                <SettingRow
                  settingKey="about.version"
                  highlighted={highlightedSettingKey === 'about.version'}
                  label="版本"
                  control={
                    <span className="font-mono text-[13px] text-[var(--text-secondary)]">
                      {runtime?.version ?? desktopVersion}
                    </span>
                  }
                />
                <SettingRow
                  settingKey="about.platform"
                  highlighted={highlightedSettingKey === 'about.platform'}
                  label="平台"
                  control={
                    <span className="font-mono text-[13px] text-[var(--text-secondary)]">
                      {runtime ? `${runtime.platform}/${runtime.arch}` : 'cross-platform'}
                    </span>
                  }
                />
                <SettingRow
                  settingKey="about.stack"
                  highlighted={highlightedSettingKey === 'about.stack'}
                  label="架构"
                  control={
                    <span className="text-[13px] text-[var(--text-secondary)]">
                      Wails v2 + React + TypeScript
                    </span>
                  }
                />
              </>
            )}

            {!['general', 'appearance', 'test-features', 'runtime', 'permissions', 'about'].includes(
              section,
            ) && (
              <div className="mt-6 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-5 py-10 text-center text-[13px] text-[var(--text-secondary)]">
                {sectionLabel}配置将在连接本机 ACTOVO Core 后读取并保存（携带 revision 冲突检查）。
              </div>
            )}
          </div>
        </div>
      </main>
    </div>
  );
}
