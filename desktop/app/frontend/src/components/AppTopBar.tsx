import {
  ChevronLeft,
  ChevronRight,
  Minus,
  PanelLeft,
  Plug,
  Search,
  Square,
  X,
} from 'lucide-react';
import { desktopApi } from '../api/client';
import { useAppStore } from '../store/useAppStore';

const PRIMARY_TITLES = {
  tasks: '任务',
  undo: '撤销历史',
  extensions: '扩展',
  devices: '设备互联与 Recall',
  connect: 'MCP 接入',
  settings: '设置',
} as const;

const SUB_TITLES: Record<string, string> = {
  plugins: '插件',
  skills: 'Skills',
  mcp: 'MCP 服务',
  agents: 'Agents (ACP)',
  cua: 'CUA',
  graph: '连接图',
  recall: 'Recall',
  'public-access': '公网地址与隧道',
  oauth: 'OAuth 授权与配对',
  'chatgpt-web': 'ChatGPT Web',
  'claude-web': 'Claude Web',
  'gemini-web': 'Gemini Web',
  'meta-muse': 'Meta Muse',
  codex: 'Codex',
  'claude-code': 'Claude Code',
  cursor: 'Cursor',
  'generic-mcp': '通用 MCP',
  'agent-prompt': '配置提示词',
  general: '常规',
  appearance: '外观',
  'test-features': '测试功能',
  runtime: 'Core 与运行环境',
  connection: '连接与绑定',
  interconnect: '设备互联',
  network: '网络与代理',
  permissions: '权限与审批',
  workspaces: '工作区与数据路径',
  data: '数据与导入',
  updates: '更新',
  logs: '日志与诊断',
  about: '关于',
};

export function AppTopBar() {
  const primary = useAppStore((s) => s.primary);
  const extensionSection = useAppStore((s) => s.extensionSection);
  const deviceMode = useAppStore((s) => s.deviceMode);
  const connectClient = useAppStore((s) => s.connectClient);
  const settingsSection = useAppStore((s) => s.settingsSection);
  const health = useAppStore((s) => s.health);
  const historyIndex = useAppStore((s) => s.historyIndex);
  const historyLength = useAppStore((s) => s.history.length);

  const goBack = useAppStore((s) => s.goBack);
  const goForward = useAppStore((s) => s.goForward);
  const toggleSidebar = useAppStore((s) => s.toggleSidebar);
  const sidebarCollapsed = useAppStore((s) => s.prefs.sidebar_collapsed);
  const commandPaletteOpen = useAppStore((s) => s.commandPaletteOpen);
  const setCommandPaletteOpen = useAppStore((s) => s.setCommandPaletteOpen);
  const openCommandPalette = useAppStore((s) => s.openCommandPalette);
  const navigate = useAppStore((s) => s.navigate);
  const setSettingsSection = useAppStore((s) => s.setSettingsSection);

  const subKey =
    primary === 'extensions'
      ? extensionSection
      : primary === 'devices'
        ? deviceMode
        : primary === 'connect'
          ? connectClient
          : primary === 'settings'
            ? settingsSection
            : null;

  const subLabel = subKey ? SUB_TITLES[subKey] : null;
  const statusColor =
    health.status === 'running'
      ? 'bg-[var(--status-ok)]'
      : health.status === 'degraded'
        ? 'bg-[var(--status-warn)]'
        : 'bg-[var(--text-disabled)]';
  const statusText =
    health.status === 'running'
      ? 'Core 在线'
      : health.status === 'degraded'
        ? 'Core 异常'
        : 'Core 未连接';

  return (
    <header
      className="grid h-[50px] shrink-0 grid-cols-[1fr_auto_1fr] items-center border-b border-[var(--border-subtle)] bg-[var(--bg-window)] pl-3 select-none wails-drag"
      onDoubleClick={() => desktopApi.toggleMaximise()}
    >
      {/* 左侧导航控制与面包屑 */}
      <div className="flex min-w-0 items-center gap-1 overflow-hidden">
        <button
          type="button"
          onClick={toggleSidebar}
          title={sidebarCollapsed ? '展开侧栏 (Ctrl+B)' : '收起侧栏 (Ctrl+B)'}
          aria-label={sidebarCollapsed ? '展开侧栏' : '收起侧栏'}
          aria-expanded={!sidebarCollapsed}
          disabled={primary === 'undo'}
          className="flex h-7 w-7 items-center justify-center rounded-[6px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] wails-no-drag"
        >
          <PanelLeft size={16} strokeWidth={1.75} />
        </button>
        <button
          type="button"
          onClick={goBack}
          disabled={historyIndex <= 0}
          title="后退 (Alt+Left)"
          aria-label="后退"
          className="flex h-7 w-7 items-center justify-center rounded-[6px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] disabled:opacity-35 wails-no-drag"
        >
          <ChevronLeft size={16} strokeWidth={1.75} />
        </button>
        <button
          type="button"
          onClick={goForward}
          disabled={historyIndex >= historyLength - 1}
          title="前进 (Alt+Right)"
          aria-label="前进"
          className="flex h-7 w-7 items-center justify-center rounded-[6px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] disabled:opacity-35 wails-no-drag"
        >
          <ChevronRight size={16} strokeWidth={1.75} />
        </button>

        <div className="ml-2 flex min-w-0 items-center gap-1.5 text-[13px]">
          <span className="font-semibold tracking-tight text-[var(--text-primary)]">ACTOVO</span>
          <span className="text-[var(--text-disabled)]">/</span>
          <span className="truncate text-[var(--text-secondary)]">{PRIMARY_TITLES[primary]}</span>
          {subLabel && (
            <>
              <span className="text-[var(--text-disabled)]">/</span>
              <span className="truncate text-[var(--text-primary)]">{subLabel}</span>
            </>
          )}
        </div>
      </div>

      {/* 中间通用搜索触发器（固定居中，不随左侧面包屑文字长度偏移） */}
      <button
        type="button"
        onClick={() => (commandPaletteOpen ? setCommandPaletteOpen(false) : openCommandPalette('all'))}
        className="mx-3 hidden h-7 w-72 items-center justify-between justify-self-center rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-2.5 text-[12px] text-[var(--text-secondary)] transition-colors hover:border-[var(--border-strong)] hover:text-[var(--text-primary)] md:flex wails-no-drag"
      >
        <span className="flex items-center gap-1.5 truncate">
          <Search size={13} strokeWidth={1.75} className="shrink-0" />
          <span className="truncate">搜索设置、记录、扩展或命令…</span>
        </span>
        <kbd className="shrink-0 rounded bg-[var(--bg-selected)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)]">
          Ctrl K
        </kbd>
      </button>

      {/* 右侧状态与窗口控制 */}
      <div className="flex h-full items-center justify-self-end wails-no-drag">
        <button
          type="button"
          onClick={() => {
            navigate('settings');
            setSettingsSection('runtime');
          }}
          className="mr-1.5 flex h-7 items-center gap-1.5 rounded-[7px] px-2 text-[12px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          title="查看 Core 运行状态"
        >
          <span className={`h-2 w-2 rounded-full ${statusColor}`} aria-hidden="true" />
          <span className="hidden sm:inline">{statusText}</span>
        </button>

        <button
          type="button"
          onClick={() => navigate('connect')}
          title="MCP 接入"
          aria-label="MCP 接入"
          className="mr-2 flex h-7 w-7 items-center justify-center rounded-[7px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
        >
          <Plug size={15} strokeWidth={1.75} />
        </button>

        <div className="flex h-full items-center border-l border-[var(--border-subtle)]">
          <button
            type="button"
            onClick={() => desktopApi.minimise()}
            aria-label="最小化"
            className="flex h-full w-11 items-center justify-center text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <Minus size={14} strokeWidth={1.75} />
          </button>
          <button
            type="button"
            onClick={() => desktopApi.toggleMaximise()}
            aria-label="最大化"
            className="flex h-full w-11 items-center justify-center text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <Square size={11} strokeWidth={1.75} />
          </button>
          <button
            type="button"
            onClick={() => desktopApi.close()}
            aria-label="关闭"
            className="flex h-full w-11 items-center justify-center text-[var(--text-secondary)] hover:bg-[#c42b1c] hover:text-white"
          >
            <X size={15} strokeWidth={1.75} />
          </button>
        </div>
      </div>
    </header>
  );
}
