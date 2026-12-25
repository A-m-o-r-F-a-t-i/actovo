import { useState } from 'react';
import { Bot, Monitor, Package, Plug, RefreshCw, Sparkles } from 'lucide-react';
import { desktopApi } from '../api/client';
import { useAppStore } from '../store/useAppStore';
import type { ExtensionSection } from '../types/actovo';

const NAV_ITEMS: Array<{ id: ExtensionSection; label: string; icon: typeof Package }> = [
  { id: 'plugins', label: '插件', icon: Package },
  { id: 'skills', label: 'Skills', icon: Sparkles },
  { id: 'mcp', label: 'MCP 服务', icon: Plug },
  { id: 'agents', label: 'Agents (ACP)', icon: Bot },
  { id: 'cua', label: 'CUA', icon: Monitor },
];

export function ExtensionsView() {
  const sidebarCollapsed = useAppStore((s) => s.prefs.sidebar_collapsed);
  const section = useAppStore((s) => s.extensionSection);
  const setSection = useAppStore((s) => s.setExtensionSection);
  const health = useAppStore((s) => s.health);

  const [refreshing, setRefreshing] = useState(false);
  const [statusMessage, setStatusMessage] = useState<string>('');

  const activeMeta = NAV_ITEMS.find((i) => i.id === section) ?? NAV_ITEMS[0];

  const handleRefresh = async () => {
    setRefreshing(true);
    setStatusMessage('');
    try {
      const resp = await desktopApi.coreRequest('GET', `/internal/runtime/${section}`);
      if (!resp.ok) {
        setStatusMessage(
          resp.error === 'preview_mode' || !health.reachable
            ? 'Core 未连接，无法加载扩展清单。'
            : `读取失败（HTTP ${resp.status}）`,
        );
      } else {
        setStatusMessage('已刷新');
      }
    } finally {
      setRefreshing(false);
    }
  };

  return (
    <div className="flex min-w-0 flex-1 overflow-hidden">
      {!sidebarCollapsed && (
        <aside
          aria-label="扩展分类"
          className="flex h-full w-[240px] shrink-0 flex-col border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-3"
        >
          <h2 className="px-2 pb-3 pt-1 text-[14px] font-semibold text-[var(--text-primary)]">扩展</h2>
          <div className="space-y-0.5">
            {NAV_ITEMS.map(({ id, label, icon: Icon }) => {
              const active = id === section;
              return (
                <button
                  key={id}
                  type="button"
                  onClick={() => setSection(id)}
                  className={`flex h-9 w-full items-center gap-2.5 rounded-[8px] px-2.5 text-[13px] transition-colors ${
                    active
                      ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                      : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                  }`}
                >
                  <Icon size={15} strokeWidth={1.75} />
                  <span>{label}</span>
                </button>
              );
            })}
          </div>
        </aside>
      )}

      <main className="flex-1 overflow-y-auto bg-[var(--bg-content)] px-8 py-6">
        <div className="mx-auto max-w-[840px]">
          <div className="flex items-center justify-between border-b border-[var(--border-subtle)] pb-4">
            <h1 className="text-[20px] font-semibold text-[var(--text-primary)]">
              {activeMeta.label}
            </h1>
            <button
              type="button"
              onClick={() => void handleRefresh()}
              className="flex h-8 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
            >
              <RefreshCw size={13} className={refreshing ? 'animate-spin' : ''} />
              刷新
            </button>
          </div>

          {statusMessage && (
            <div className="mt-4 text-[13px] text-[var(--text-secondary)]">{statusMessage}</div>
          )}

          <div className="mt-8 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-5 py-10 text-center">
            <div className="text-[14px] font-medium text-[var(--text-primary)]">
              {health.reachable ? `暂无已配置的 ${activeMeta.label}` : 'Core 未连接'}
            </div>
            <div className="mt-1.5 text-[12px] text-[var(--text-secondary)]">
              {health.reachable
                ? '点击右上角“刷新”同步当前运行时的扩展状态。'
                : '启动本机 ACTOVO Core 后即可管理 Plugins、Skills、MCP、Agents 与 CUA。'}
            </div>
          </div>
        </div>
      </main>
    </div>
  );
}
