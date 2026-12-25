import { useMemo, useState } from 'react';
import { Check, Copy, Terminal } from 'lucide-react';
import { desktopApi } from '../api/client';
import { useAppStore } from '../store/useAppStore';
import type { ConnectClient } from '../types/actovo';

const CLIENTS: Array<{ id: ConnectClient; label: string }> = [
  { id: 'codex', label: 'Codex' },
  { id: 'claude-code', label: 'Claude Code' },
  { id: 'generic-mcp', label: '通用 MCP' },
  { id: 'agent-prompt', label: '配置提示词' },
];

export function ConnectView() {
  const sidebarCollapsed = useAppStore((s) => s.prefs.sidebar_collapsed);
  const client = useAppStore((s) => s.connectClient);
  const setClient = useAppStore((s) => s.setConnectClient);
  const runtime = useAppStore((s) => s.runtime);

  const [copiedField, setCopiedField] = useState<'url' | 'config' | null>(null);
  const endpoint = runtime?.local_mcp_url ?? 'http://127.0.0.1:8765/mcp';

  const snippet = useMemo(() => {
    switch (client) {
      case 'codex':
        return `[mcp_servers.actovo]\nurl = "${endpoint}"\nbearer_token_env_var = "ACTOVO_AUTH_TOKEN"`;
      case 'claude-code':
        return `claude mcp add --transport http actovo ${endpoint}`;
      case 'generic-mcp':
        return JSON.stringify(
          {
            mcpServers: {
              actovo: {
                url: endpoint,
                headers: {
                  Authorization: 'Bearer <YOUR_ACTOVO_TOKEN>',
                },
              },
            },
          },
          null,
          2,
        );
      case 'agent-prompt':
        return `请将本机 ACTOVO MCP 服务接入当前环境：\n地址：${endpoint}\n认证：Bearer Token（从 ACTOVO 设置或本地凭据存储获取）`;
    }
  }, [client, endpoint]);

  const copy = async (field: 'url' | 'config', value: string) => {
    if (await desktopApi.copyText(value)) {
      setCopiedField(field);
      setTimeout(() => setCopiedField(null), 1500);
    }
  };

  return (
    <div className="flex min-w-0 flex-1 overflow-hidden">
      {!sidebarCollapsed && (
        <aside
          aria-label="客户端类型"
          className="flex h-full w-[240px] shrink-0 flex-col border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-3"
        >
          <h2 className="px-2 pb-3 pt-1 text-[14px] font-semibold text-[var(--text-primary)]">
            MCP 接入
          </h2>
          <div className="space-y-0.5">
            {CLIENTS.map((item) => (
              <button
                key={item.id}
                type="button"
                onClick={() => setClient(item.id)}
                className={`flex h-9 w-full items-center gap-2.5 rounded-[8px] px-2.5 text-[13px] ${
                  client === item.id
                    ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                    : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                }`}
              >
                <Terminal size={14} strokeWidth={1.75} />
                <span>{item.label}</span>
              </button>
            ))}
          </div>
        </aside>
      )}

      <main className="flex-1 overflow-y-auto bg-[var(--bg-content)] px-8 py-6">
        <div className="mx-auto max-w-[840px] space-y-6">
          <div className="border-b border-[var(--border-subtle)] pb-4">
            <h1 className="text-[20px] font-semibold text-[var(--text-primary)]">
              {CLIENTS.find((c) => c.id === client)?.label}
            </h1>
          </div>

          <section className="space-y-2">
            <label className="text-[12px] font-medium text-[var(--text-secondary)]">本机 MCP 地址</label>
            <div className="flex items-center gap-2">
              <input
                readOnly
                value={endpoint}
                className="h-9 flex-1 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-3 font-mono text-[13px] text-[var(--text-primary)] outline-none"
              />
              <button
                type="button"
                onClick={() => void copy('url', endpoint)}
                className="flex h-9 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
              >
                {copiedField === 'url' ? <Check size={13} /> : <Copy size={13} />}
                {copiedField === 'url' ? '已复制' : '复制地址'}
              </button>
            </div>
          </section>

          <section className="space-y-2">
            <div className="flex items-center justify-between">
              <label className="text-[12px] font-medium text-[var(--text-secondary)]">配置片段</label>
              <button
                type="button"
                onClick={() => void copy('config', snippet)}
                className="flex h-7 items-center gap-1 rounded-[7px] px-2 text-[12px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              >
                {copiedField === 'config' ? <Check size={13} /> : <Copy size={13} />}
                {copiedField === 'config' ? '已复制' : '复制配置'}
              </button>
            </div>
            <pre className="overflow-x-auto rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-4 font-mono text-[13px] leading-relaxed text-[var(--text-primary)]">
              {snippet}
            </pre>
          </section>
        </div>
      </main>
    </div>
  );
}
