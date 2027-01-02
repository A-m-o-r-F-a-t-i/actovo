import { useCallback, useEffect, useState } from 'react';
import { RefreshCw } from 'lucide-react';
import { desktopApi, desktopVersion } from '../api/client';
import { useAppStore } from '../store/useAppStore';
import type { SettingsSection, TunnelStatus } from '../types/actovo';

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
  const navigate = useAppStore((s) => s.navigate);
  const setConnectClient = useAppStore((s) => s.setConnectClient);
  const highlightedSettingKey = useAppStore((s) => s.highlightedSettingKey);
  const setHighlightedSettingKey = useAppStore((s) => s.setHighlightedSettingKey);

  const [configDoc, setConfigDoc] = useState<{ path: string; revision: string; toml: string } | null>(null);
  const [configDraft, setConfigDraft] = useState('');
  const [configMsg, setConfigMsg] = useState('');
  const [configBusy, setConfigBusy] = useState(false);
  const [workspaces, setWorkspaces] = useState<Array<{ workspace_id?: string; name?: string; root?: string; path?: string }>>([]);
  const [oauthCount, setOAuthCount] = useState<number | null>(null);
  const [tunnelState, setTunnelState] = useState<TunnelStatus | null>(null);
  const [runtimeSummary, setRuntimeSummary] = useState<{
    tool_count?: number;
    auth_enabled?: boolean;
    memory_enabled?: boolean;
    version?: string;
  } | null>(null);

  const loadConfig = useCallback(async () => {
    if (!health.reachable) return;
    setConfigBusy(true);
    setConfigMsg('');
    try {
      const resp = await desktopApi.coreRequest('GET', '/v1/config');
      if (resp.ok && resp.body) {
        const doc = JSON.parse(resp.body) as { path: string; revision: string; toml: string };
        setConfigDoc(doc);
        setConfigDraft(doc.toml);
      } else {
        setConfigMsg(resp.error || resp.body || `读取配置失败（HTTP ${resp.status}）`);
      }
    } finally {
      setConfigBusy(false);
    }
  }, [health.reachable]);

  const saveConfig = async () => {
    if (!configDoc) return;
    setConfigBusy(true);
    setConfigMsg('');
    try {
      const resp = await desktopApi.coreRequest('PUT', '/v1/config', {
        expected_revision: configDoc.revision,
        toml: configDraft,
      });
      if (resp.ok && resp.body) {
        const doc = JSON.parse(resp.body) as { path: string; revision: string; toml: string };
        setConfigDoc(doc);
        setConfigDraft(doc.toml);
        setConfigMsg('配置已保存；部分字段需重启 Core 后生效。');
      } else {
        setConfigMsg(resp.error || resp.body || `保存配置失败（HTTP ${resp.status}）`);
      }
    } finally {
      setConfigBusy(false);
    }
  };

  useEffect(() => {
    if (!health.reachable) return;
    if (['interconnect', 'network', 'data', 'updates'].includes(section)) {
      void loadConfig();
    }
    if (section === 'connection') {
      void desktopApi.coreRequest('GET', '/api/oauth/sessions').then((r) => {
        if (r.ok && r.body) {
          const parsed = JSON.parse(r.body) as { sessions?: unknown[] };
          setOAuthCount(parsed.sessions?.length ?? 0);
        }
      });
    }
    if (section === 'network' && desktopApi.isNativeShell()) {
      void desktopApi.controlTunnel('status').then(setTunnelState).catch(() => {});
    }
    if (section === 'workspaces') {
      void desktopApi.coreRequest('GET', '/internal/runtime/workspaces').then((r) => {
        if (r.ok && r.body) {
          const parsed = JSON.parse(r.body) as { workspaces?: Array<{ workspace_id?: string; name?: string; root?: string; path?: string }> };
          setWorkspaces(parsed.workspaces ?? []);
        }
      });
    }
    if (section === 'logs') {
      void desktopApi.coreRequest('GET', '/internal/runtime/status').then((r) => {
        if (r.ok && r.body) {
          setRuntimeSummary(JSON.parse(r.body) as { tool_count?: number; auth_enabled?: boolean; memory_enabled?: boolean; version?: string });
        }
      });
    }
  }, [health.reachable, loadConfig, section]);

  const parsedUpdateChannel = configDoc?.toml.match(/^\s*channel\s*=\s*['"]?([a-zA-Z-]+)['"]?/m)?.[1] ?? 'stable';
  const parsedPeerEnabled = configDoc?.toml.match(/\[peer_monitor\][\s\S]*?^\s*enabled\s*=\s*(true|false)/m)?.[1] === 'true';

  const revealSafe = async (target?: string) => {
    if (!target) return;
    try {
      await desktopApi.revealInFileManager(target);
    } catch (err) {
      setConfigMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const renderConfigEditor = () => (
    <section className="mt-5 space-y-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-[14px] font-medium text-[var(--text-primary)]">config.toml 在线编辑</h2>
          <p className="text-[11px] text-[var(--text-secondary)]">
            {configDoc ? `版本校验：${configDoc.revision.slice(0, 12)}` : '保存时自动校验 TOML 结构与 revision 冲突'}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <button
            type="button"
            disabled={configBusy || !health.reachable}
            onClick={() => void loadConfig()}
            className="h-7 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[12px] hover:bg-[var(--bg-hover)] disabled:opacity-45"
          >
            重新加载
          </button>
          <button
            type="button"
            disabled={configBusy || !configDoc || configDraft === configDoc.toml}
            onClick={() => void saveConfig()}
            className="h-7 rounded-[7px] bg-[var(--accent-action)] px-3 text-[12px] font-medium text-white disabled:opacity-45"
          >
            {configBusy ? '保存中…' : '保存配置'}
          </button>
          <button
            type="button"
            disabled={serviceBusy || !health.reachable}
            onClick={() => void controlService('restart')}
            className="h-7 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[12px] hover:bg-[var(--bg-hover)] disabled:opacity-45"
          >
            重启 Core
          </button>
        </div>
      </div>
      {configMsg && (
        <div className="rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-3 py-2 text-[12px] text-[var(--text-secondary)]">
          {configMsg}
        </div>
      )}
      <textarea
        value={configDraft}
        onChange={(e) => setConfigDraft(e.target.value)}
        spellCheck={false}
        disabled={!configDoc}
        className="h-[320px] w-full rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-3 font-mono text-[12px] text-[var(--text-primary)] outline-none disabled:opacity-50"
      />
    </section>
  );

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

            {section === 'connection' && (
              <>
                <SettingRow
                  settingKey="connection.overview"
                  highlighted={highlightedSettingKey === 'connection.overview'}
                  label="本机 MCP 端点"
                  description="供本地 IDE / CLI 客户端直连使用"
                  control={
                    <code className="font-mono text-[12px] text-[var(--text-secondary)]">
                      {runtime?.local_mcp_url ?? 'http://127.0.0.1:8765/mcp'}
                    </code>
                  }
                />
                <SettingRow
                  label="已授权 OAuth 会话"
                  description={health.reachable ? '管理已绑定的云端 AI 连接器授权' : 'Core 未连接，启动本机 Core 后读取会话列表'}
                  control={
                    <span className="text-[13px] text-[var(--text-primary)]">
                      {health.reachable ? (oauthCount ?? '—') : '未连接'}
                    </span>
                  }
                />
                <div className="mt-4">
                  <button
                    type="button"
                    onClick={() => {
                      navigate('connect');
                      setConnectClient('oauth');
                    }}
                    className="h-8 rounded-[8px] bg-[var(--accent-action)] px-3.5 text-[12px] font-medium text-white"
                  >
                    前往 MCP 接入与配对
                  </button>
                </div>
              </>
            )}

            {section === 'interconnect' && (
              <>
                <SettingRow
                  settingKey="interconnect.overview"
                  highlighted={highlightedSettingKey === 'interconnect.overview'}
                  label="跨设备互联状态"
                  description={health.reachable ? '可在下方编辑 [peer_monitor] 与 [interconnect] 配置' : 'Core 未连接，启动本机 Core 后加载配置'}
                  control={
                    <span className="text-[13px] text-[var(--text-primary)]">
                      {health.reachable ? (parsedPeerEnabled ? '已启用' : '未启用') : '未连接'}
                    </span>
                  }
                />
                <div className="mt-4 flex items-center gap-2">
                  <button
                    type="button"
                    onClick={() => navigate('devices')}
                    className="h-8 rounded-[8px] bg-[var(--accent-action)] px-3.5 text-[12px] font-medium text-white"
                  >
                    前往设备互联
                  </button>
                </div>
                {health.reachable && renderConfigEditor()}
              </>
            )}

            {section === 'network' && (
              <>
                <SettingRow
                  settingKey="network.overview"
                  highlighted={highlightedSettingKey === 'network.overview'}
                  label="公网隧道状态"
                  description={
                    tunnelState?.ready && tunnelState.public_url
                      ? `公网地址：${tunnelState.public_url}`
                      : tunnelState?.running
                        ? '隧道正在连接…'
                        : '当前未启用公网隧道（仅本机访问）'
                  }
                  control={
                    <button
                      type="button"
                      onClick={() => {
                        navigate('connect');
                        setConnectClient('public-access');
                      }}
                      className="h-8 rounded-[8px] bg-[var(--accent-action)] px-3 text-[12px] font-medium text-white"
                    >
                      前往配置公网隧道
                    </button>
                  }
                />
                {health.reachable ? (
                  renderConfigEditor()
                ) : (
                  <div className="mt-5 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-5 py-6 text-center text-[13px] text-[var(--text-secondary)]">
                    Core 未连接，启动本机 Core 后可在线编辑 config.toml。
                  </div>
                )}
              </>
            )}

            {section === 'workspaces' && (
              <>
                <SettingRow
                  settingKey="workspaces.overview"
                  highlighted={highlightedSettingKey === 'workspaces.overview'}
                  label="Core 数据目录"
                  control={
                    <div className="flex items-center gap-2">
                      <code className="font-mono text-[12px] text-[var(--text-secondary)]">{runtime?.core_home ?? '~/.actovo'}</code>
                      <button
                        type="button"
                        onClick={() => void revealSafe(runtime?.core_home)}
                        className="h-7 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[12px] hover:bg-[var(--bg-hover)]"
                      >
                        打开目录
                      </button>
                    </div>
                  }
                />
                <SettingRow
                  label="配置文件"
                  control={
                    <div className="flex items-center gap-2">
                      <code className="font-mono text-[12px] text-[var(--text-secondary)]">{runtime?.config_path ?? '~/.actovo/config.toml'}</code>
                      <button
                        type="button"
                        onClick={() => void revealSafe(runtime?.config_path)}
                        className="h-7 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[12px] hover:bg-[var(--bg-hover)]"
                      >
                        定位文件
                      </button>
                    </div>
                  }
                />
                <SettingRow
                  label="运行时目录"
                  control={
                    <div className="flex items-center gap-2">
                      <code className="font-mono text-[12px] text-[var(--text-secondary)]">{runtime?.runtime_root || '默认目录'}</code>
                      <button
                        type="button"
                        onClick={() => void revealSafe(runtime?.runtime_root)}
                        className="h-7 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[12px] hover:bg-[var(--bg-hover)]"
                      >
                        打开目录
                      </button>
                    </div>
                  }
                />
                <section className="mt-5 space-y-2">
                  <h2 className="text-[14px] font-medium text-[var(--text-primary)]">
                    已注册工作区（{health.reachable ? workspaces.length : '—'}）
                  </h2>
                  {!health.reachable ? (
                    <div className="text-[12px] text-[var(--text-secondary)]">Core 未连接，启动本机 Core 后读取工作区列表。</div>
                  ) : workspaces.length === 0 ? (
                    <div className="text-[12px] text-[var(--text-secondary)]">当前尚未注册工作区。</div>
                  ) : (
                    workspaces.map((ws) => (
                      <div key={ws.workspace_id || ws.name} className="rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-3.5 py-2.5 text-[12px]">
                        <div className="font-medium text-[var(--text-primary)]">{ws.name || ws.workspace_id}</div>
                        <div className="mt-0.5 truncate font-mono text-[11px] text-[var(--text-secondary)]">{ws.root || ws.path || ws.workspace_id}</div>
                      </div>
                    ))
                  )}
                </section>
              </>
            )}

            {section === 'data' && (
              <>
                <SettingRow
                  settingKey="data.overview"
                  highlighted={highlightedSettingKey === 'data.overview'}
                  label="本地状态与数据目录"
                  description="包含 config.toml、MCP 审核记录、任务历史与凭据"
                  control={
                    <button
                      type="button"
                      onClick={() => void revealSafe(runtime?.core_home)}
                      className="h-8 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] hover:bg-[var(--bg-hover)]"
                    >
                      打开数据目录
                    </button>
                  }
                />
                {health.reachable ? (
                  renderConfigEditor()
                ) : (
                  <div className="mt-5 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-5 py-6 text-center text-[13px] text-[var(--text-secondary)]">
                    Core 未连接，启动本机 Core 后可读取并编辑配置文件。
                  </div>
                )}
              </>
            )}

            {section === 'updates' && (
              <>
                <SettingRow
                  settingKey="updates.overview"
                  highlighted={highlightedSettingKey === 'updates.overview'}
                  label="当前版本"
                  control={
                    <span className="font-mono text-[13px] text-[var(--text-primary)]">
                      {runtime?.version ?? desktopVersion}
                    </span>
                  }
                />
                <SettingRow
                  label="更新通道"
                  description="读取自 config.toml 的 [update] channel"
                  control={
                    <span className="font-mono text-[13px] text-[var(--text-secondary)]">
                      {parsedUpdateChannel}
                    </span>
                  }
                />
                <div className="mt-4">
                  <button
                    type="button"
                    onClick={() => desktopApi.openURL('https://github.com/A-m-o-r-F-a-t-i/actovo/releases')}
                    className="h-8 rounded-[8px] bg-[var(--accent-action)] px-3.5 text-[12px] font-medium text-white"
                  >
                    前往 GitHub Releases 检查更新
                  </button>
                </div>
              </>
            )}

            {section === 'logs' && (
              <>
                <SettingRow
                  settingKey="logs.overview"
                  highlighted={highlightedSettingKey === 'logs.overview'}
                  label="运行诊断目录"
                  description="安装器与 Core 运行日志保存在运行时目录的 logs 子目录"
                  control={
                    <button
                      type="button"
                      onClick={() => void revealSafe(runtime?.runtime_root)}
                      className="h-8 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] hover:bg-[var(--bg-hover)]"
                    >
                      打开运行时目录
                    </button>
                  }
                />
                {health.reachable && runtimeSummary ? (
                  <>
                    <SettingRow
                      label="已加载工具数"
                      control={<span className="font-mono text-[13px] text-[var(--text-primary)]">{runtimeSummary.tool_count ?? '—'}</span>}
                    />
                    <SettingRow
                      label="本机鉴权"
                      control={<span className="text-[13px] text-[var(--text-secondary)]">{runtimeSummary.auth_enabled ? '已启用' : '未启用'}</span>}
                    />
                    <SettingRow
                      label="Recall 记忆模块"
                      control={<span className="text-[13px] text-[var(--text-secondary)]">{runtimeSummary.memory_enabled ? '已启用' : '未启用'}</span>}
                    />
                  </>
                ) : (
                  <div className="mt-5 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-5 py-6 text-center text-[13px] text-[var(--text-secondary)]">
                    Core 未连接，启动本机 Core 后显示运行诊断摘要。
                  </div>
                )}
              </>
            )}
          </div>
        </div>
      </main>
    </div>
  );
}
