import { useEffect, useState } from 'react';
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

interface MCPToolReview {
  server_id: string;
  tool_name: string;
  last_seen_hash: string;
  status: 'pending' | 'drifted' | 'approved';
  direct?: boolean;
  definition: { description?: string; input_schema?: unknown; output_schema?: unknown; annotations?: { readOnlyHint?: boolean; destructiveHint?: boolean } };
}

export function MCPToolReviewPanel() {
  const [tools, setTools] = useState<MCPToolReview[]>([]);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const refresh = async () => {
    const response = await desktopApi.coreRequest('GET', '/api/mcp/tool-review');
    if (!response.ok) throw new Error(response.error || response.body || '无法读取外部工具审核列表');
    setTools((JSON.parse(response.body) as { tools: MCPToolReview[] }).tools);
  };
  const update = async (tool?: MCPToolReview, direct?: boolean) => {
    setBusy(true);
    setMessage('');
    try {
      if (tool) {
        const response = await desktopApi.coreRequest('POST', '/api/mcp/tool-review', {
          server_id: tool.server_id, tool_name: tool.tool_name, definition_sha256: tool.last_seen_hash, direct,
        });
        if (!response.ok) {
          await refresh();
          throw new Error(response.error || response.body || '工具审核失败');
        }
      }
      await refresh();
    } catch (error) {
      setMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  };
  useEffect(() => { void update(); }, []);
  return (
    <section className="mt-6 space-y-3">
      <div className="flex items-center justify-between">
        <h2 className="font-medium text-[var(--text-primary)]">外部工具审核</h2>
        <button type="button" disabled={busy} onClick={() => void update()} className="rounded border px-3 py-1 text-sm">刷新审核列表</button>
      </div>
      {message && <p role="alert" className="text-sm">{message}</p>}
      {tools.length === 0 && !busy && !message && <p className="text-sm text-[var(--text-secondary)]">尚未发现外部 MCP 工具。</p>}
      {tools.map((tool) => (
        <details key={JSON.stringify([tool.server_id, tool.tool_name])} className="rounded border border-[var(--border-subtle)] p-3">
          <summary className="cursor-pointer text-sm">
            {tool.server_id} / {tool.tool_name} · {tool.status === 'approved' ? '已放行' : tool.status === 'drifted' ? '定义已变更' : '等待审核'}
          </summary>
          <p className="mt-2 break-words text-sm">{tool.definition.description}</p>
          <pre className="my-2 overflow-x-auto text-xs">{JSON.stringify({
            input: tool.definition.input_schema, output: tool.definition.output_schema, annotations: tool.definition.annotations,
          }, null, 2)}</pre>
          <p className="break-all font-mono text-xs">{tool.last_seen_hash}</p>
          {tool.status !== 'approved' && <button type="button" disabled={busy} onClick={() => void update(tool)}
            className="mt-2 rounded border px-3 py-1 text-sm">放行此定义</button>}
          {tool.status === 'approved' && tool.definition.annotations?.readOnlyHint && !tool.definition.annotations.destructiveHint &&
            <button type="button" disabled={busy} onClick={() => void update(tool, !tool.direct)}
              className="mt-2 rounded border px-3 py-1 text-sm">{tool.direct ? '取消直接调用' : '启用直接调用'}</button>}
        </details>
      ))}
    </section>
  );
}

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
            {section !== 'mcp' && <button
              type="button"
              onClick={() => void handleRefresh()}
              className="flex h-8 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
            >
              <RefreshCw size={13} className={refreshing ? 'animate-spin' : ''} />
              刷新
            </button>}
          </div>

          {statusMessage && (
            <div className="mt-4 text-[13px] text-[var(--text-secondary)]">{statusMessage}</div>
          )}

          {section === 'mcp' ? <MCPToolReviewPanel /> : <div className="mt-8 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-5 py-10 text-center">
            <div className="text-[14px] font-medium text-[var(--text-primary)]">
              {health.reachable ? `暂无已配置的 ${activeMeta.label}` : 'Core 未连接'}
            </div>
            <div className="mt-1.5 text-[12px] text-[var(--text-secondary)]">
              {health.reachable
                ? '点击右上角“刷新”同步当前运行时的扩展状态。'
                : '启动本机 ACTOVO Core 后即可管理 Plugins、Skills、MCP、Agents 与 CUA。'}
            </div>
          </div>}
        </div>
      </main>
    </div>
  );
}
