import { useCallback, useEffect, useState } from 'react';
import { Bot, Loader2, Monitor, Package, Plug, Plus, RefreshCw, Sparkles, Store, Trash2, X } from 'lucide-react';
import { desktopApi } from '../api/client';
import { CUASection } from '../components/extensions/CUASection';
import { ExtensionInstallModal, type InstallModalTab } from '../components/extensions/ExtensionInstallModal';
import { BUILTIN_MCP_PRESETS, type MCPPreset } from '../data/extensionPresets';
import { useAppStore } from '../store/useAppStore';
import type {
  ACPProfileItem,
  ExtensionSection,
  MCPServerItem,
  PluginDefinition,
  SkillInventoryItem,
  ToolchainStatus,
} from '../types/actovo';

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
  definition: {
    description?: string;
    input_schema?: unknown;
    output_schema?: unknown;
    annotations?: { readOnlyHint?: boolean; destructiveHint?: boolean };
  };
}

function parseErr(raw: string, fallback?: string): string {
  if (raw) {
    try {
      const p = JSON.parse(raw) as { error?: string; message?: string };
      if (p.error) return p.error;
      if (p.message) return p.message;
    } catch {
      return raw;
    }
  }
  return fallback || '操作失败';
}

function MCPToolReviewPanel() {
  const [tools, setTools] = useState<MCPToolReview[]>([]);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const refresh = async () => {
    const response = await desktopApi.coreRequest('GET', '/api/mcp/tool-review');
    if (!response.ok) throw new Error(response.error || response.body || '无法读取外部工具审核列表');
    setTools((JSON.parse(response.body) as { tools: MCPToolReview[] }).tools ?? []);
  };
  const update = async (tool?: MCPToolReview, direct?: boolean) => {
    setBusy(true);
    setMessage('');
    try {
      if (tool) {
        const response = await desktopApi.coreRequest('POST', '/api/mcp/tool-review', {
          server_id: tool.server_id,
          tool_name: tool.tool_name,
          definition_sha256: tool.last_seen_hash,
          direct,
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
  const deleteRecord = async (tool: MCPToolReview) => {
    setBusy(true);
    setMessage('');
    try {
      const qs = new URLSearchParams({ server_id: tool.server_id, tool_name: tool.tool_name }).toString();
      const response = await desktopApi.coreRequest('DELETE', `/api/mcp/tool-review?${qs}`);
      if (!response.ok) {
        throw new Error(response.error || response.body || '删除审核记录失败');
      }
      setMessage(`已删除 ${tool.server_id} / ${tool.tool_name} 的审核记录`);
      await refresh();
    } catch (error) {
      setMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  };
  const pruneStale = async () => {
    setBusy(true);
    setMessage('');
    try {
      const response = await desktopApi.coreRequest('DELETE', '/api/mcp/tool-review?stale=true');
      if (!response.ok) {
        throw new Error(response.error || response.body || '清理失效审核记录失败');
      }
      const parsed = JSON.parse(response.body) as { removed?: number };
      const count = parsed.removed ?? 0;
      setMessage(count > 0 ? `已清理 ${count} 条失效审核记录` : '当前没有失效审核记录');
      await refresh();
    } catch (error) {
      setMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  };
  useEffect(() => {
    void update();
  }, []);
  return (
    <section className="mt-8 space-y-3 border-t border-[var(--border-subtle)] pt-6">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-medium text-[var(--text-primary)]">外部工具审核</h2>
        <div className="flex items-center gap-2">
          <button
            type="button"
            disabled={busy || tools.length === 0}
            onClick={() => void pruneStale()}
            className="rounded-[7px] border border-[var(--border-subtle)] px-3 py-1 text-[12px] hover:bg-[var(--bg-hover)] disabled:opacity-45"
          >
            清理失效记录
          </button>
          <button type="button" disabled={busy} onClick={() => void update()} className="rounded-[7px] border border-[var(--border-subtle)] px-3 py-1 text-[12px] hover:bg-[var(--bg-hover)] disabled:opacity-45">
            刷新审核列表
          </button>
        </div>
      </div>
      {message && <p role="alert" className="text-[12px] text-[var(--text-secondary)]">{message}</p>}
      {tools.length === 0 && !busy && !message && <p className="text-[12px] text-[var(--text-secondary)]">尚未发现外部 MCP 工具。</p>}
      {tools.map((tool) => (
        <details key={JSON.stringify([tool.server_id, tool.tool_name])} className="rounded-[8px] border border-[var(--border-subtle)] p-3">
          <summary className="cursor-pointer text-[13px]">
            {tool.server_id} / {tool.tool_name} · {tool.status === 'approved' ? '已放行' : tool.status === 'drifted' ? '定义已变更' : '等待审核'}
          </summary>
          <p className="mt-2 break-words text-[12px] text-[var(--text-secondary)]">{tool.definition.description}</p>
          <pre className="my-2 overflow-x-auto text-[11px]">{JSON.stringify({
            input: tool.definition.input_schema,
            output: tool.definition.output_schema,
            annotations: tool.definition.annotations,
          }, null, 2)}</pre>
          <p className="break-all font-mono text-[11px]">{tool.last_seen_hash}</p>
          <div className="mt-2 flex flex-wrap items-center gap-2">
            {tool.status !== 'approved' && (
              <button type="button" disabled={busy} onClick={() => void update(tool)} className="rounded-[7px] border border-[var(--border-subtle)] px-3 py-1 text-[12px] hover:bg-[var(--bg-hover)]">
                放行此定义
              </button>
            )}
            {tool.status === 'approved' && tool.definition.annotations?.readOnlyHint && !tool.definition.annotations.destructiveHint && (
              <button type="button" disabled={busy} onClick={() => void update(tool, !tool.direct)} className="rounded-[7px] border border-[var(--border-subtle)] px-3 py-1 text-[12px] hover:bg-[var(--bg-hover)]">
                {tool.direct ? '取消直接调用' : '启用直接调用'}
              </button>
            )}
            <button
              type="button"
              disabled={busy}
              onClick={() => void deleteRecord(tool)}
              className="rounded-[7px] border border-[var(--border-subtle)] px-3 py-1 text-[12px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--status-warn)]"
            >
              删除记录
            </button>
          </div>
        </details>
      ))}
    </section>
  );
}

function AddMCPModal({ open, onClose, onAdded }: { open: boolean; onClose: () => void; onAdded: (msg: string) => void }) {
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [transport, setTransport] = useState<'stdio' | 'streamable-http'>('stdio');
  const [command, setCommand] = useState('');
  const [argsText, setArgsText] = useState('');
  const [url, setUrl] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  if (!open) return null;

  const submit = async () => {
    const trimmedName = name.trim();
    if (!trimmedName) {
      setError('请填写 MCP 服务名称');
      return;
    }
    setBusy(true);
    setError('');
    try {
      const payload: Record<string, unknown> = {
        action: 'add',
        name: trimmedName,
        description: description.trim(),
        transport,
        enabled: true,
      };
      if (transport === 'stdio') {
        if (!command.trim()) {
          setError('stdio 模式请填写可执行命令');
          return;
        }
        payload.command = command.trim();
        payload.args = argsText.trim() ? argsText.trim().split(/\s+/) : [];
      } else {
        if (!url.trim()) {
          setError('streamable-http 模式请填写服务 URL');
          return;
        }
        payload.url = url.trim();
      }
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/mcp', payload);
      if (!resp.ok) {
        setError(parseErr(resp.body, resp.error));
        return;
      }
      onAdded(`MCP 服务 ${trimmedName} 已添加`);
      setName('');
      setDescription('');
      setCommand('');
      setArgsText('');
      setUrl('');
      onClose();
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/55 p-4" onMouseDown={onClose}>
      <div role="dialog" aria-modal="true" aria-label="新增 MCP 服务" onMouseDown={(e) => e.stopPropagation()} className="w-full max-w-[480px] rounded-[12px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-5 shadow-2xl">
        <div className="flex items-center justify-between pb-3">
          <h2 className="text-[15px] font-semibold text-[var(--text-primary)]">新增 MCP 服务</h2>
          <button type="button" onClick={onClose} aria-label="关闭" className="rounded p-1 text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]">
            <X size={15} />
          </button>
        </div>
        {error && <div className="mb-3 rounded-[7px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-3 py-2 text-[12px] text-[var(--status-warn)]">{error}</div>}
        <div className="space-y-3 text-[12px]">
          <div>
            <label className="mb-1 block text-[var(--text-secondary)]">名称</label>
            <input value={name} onChange={(e) => setName(e.target.value)} placeholder="my-mcp" className="h-9 w-full rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] outline-none" />
          </div>
          <div>
            <label className="mb-1 block text-[var(--text-secondary)]">传输方式</label>
            <select value={transport} onChange={(e) => setTransport(e.target.value as 'stdio' | 'streamable-http')} className="h-9 w-full rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-2.5 text-[13px]">
              <option value="stdio">stdio（本地进程）</option>
              <option value="streamable-http">streamable-http（远程 HTTP）</option>
            </select>
          </div>
          {transport === 'stdio' ? (
            <>
              <div>
                <label className="mb-1 block text-[var(--text-secondary)]">命令</label>
                <input value={command} onChange={(e) => setCommand(e.target.value)} placeholder="npx / uvx / 可执行文件路径" className="h-9 w-full rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] outline-none" />
              </div>
              <div>
                <label className="mb-1 block text-[var(--text-secondary)]">参数（空格分隔）</label>
                <input value={argsText} onChange={(e) => setArgsText(e.target.value)} placeholder="-y @upstash/context7-mcp" className="h-9 w-full rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] outline-none" />
              </div>
            </>
          ) : (
            <div>
              <label className="mb-1 block text-[var(--text-secondary)]">服务 URL</label>
              <input value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://example.com/mcp" className="h-9 w-full rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] outline-none" />
            </div>
          )}
          <div>
            <label className="mb-1 block text-[var(--text-secondary)]">描述（可选）</label>
            <input value={description} onChange={(e) => setDescription(e.target.value)} placeholder="用途说明" className="h-9 w-full rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] outline-none" />
          </div>
        </div>
        <div className="mt-4 flex justify-end gap-2">
          <button type="button" onClick={onClose} className="h-8 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]">取消</button>
          <button type="button" disabled={busy} onClick={() => void submit()} className="flex h-8 items-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] px-3.5 text-[12px] font-medium text-white disabled:opacity-45">
            {busy && <Loader2 size={13} className="animate-spin" />}
            添加
          </button>
        </div>
      </div>
    </div>
  );
}

export function ExtensionsView() {
  const sidebarCollapsed = useAppStore((s) => s.prefs.sidebar_collapsed);
  const section = useAppStore((s) => s.extensionSection);
  const setSection = useAppStore((s) => s.setExtensionSection);
  const health = useAppStore((s) => s.health);

  const [refreshing, setRefreshing] = useState(false);
  const [busyKey, setBusyKey] = useState('');
  const [statusMessage, setStatusMessage] = useState('');

  const [plugins, setPlugins] = useState<PluginDefinition[]>([]);
  const [skills, setSkills] = useState<SkillInventoryItem[]>([]);
  const [mcpServers, setMCPServers] = useState<MCPServerItem[]>([]);
  const [acpState, setACPState] = useState<{ enabled: boolean; default_profile: string; profiles: ACPProfileItem[] }>({
    enabled: false,
    default_profile: '',
    profiles: [],
  });
  const [toolchains, setToolchains] = useState<ToolchainStatus>({ items: {} });

  const [installModalOpen, setInstallModalOpen] = useState(false);
  const [installModalTab, setInstallModalTab] = useState<InstallModalTab>('marketplace');
  const [installModalTarget, setInstallModalTarget] = useState<'plugin' | 'skill'>('plugin');
  const [addMCPOpen, setAddMCPOpen] = useState(false);

  const activeMeta = NAV_ITEMS.find((i) => i.id === section) ?? NAV_ITEMS[0];

  const loadAll = useCallback(async () => {
    setRefreshing(true);
    try {
      const [tc, pResp, sResp, mResp, aResp] = await Promise.all([
        desktopApi.detectLocalToolchains(),
        health.reachable ? desktopApi.coreRequest('GET', '/internal/runtime/plugins') : Promise.resolve(null),
        health.reachable ? desktopApi.coreRequest('GET', '/internal/runtime/skills?summary=true') : Promise.resolve(null),
        health.reachable ? desktopApi.coreRequest('GET', '/internal/runtime/mcp') : Promise.resolve(null),
        health.reachable ? desktopApi.coreRequest('GET', '/internal/runtime/agents') : Promise.resolve(null),
      ]);
      setToolchains(tc);
      if (pResp?.ok && pResp.body) {
        const parsed = JSON.parse(pResp.body) as { plugins?: PluginDefinition[] };
        setPlugins(parsed.plugins ?? []);
      }
      if (sResp?.ok && sResp.body) {
        const parsed = JSON.parse(sResp.body) as { skills?: SkillInventoryItem[] };
        setSkills(parsed.skills ?? []);
      }
      if (mResp?.ok && mResp.body) {
        const parsed = JSON.parse(mResp.body) as { servers?: MCPServerItem[] };
        setMCPServers(parsed.servers ?? []);
      }
      if (aResp?.ok && aResp.body) {
        const parsed = JSON.parse(aResp.body) as { enabled?: boolean; default_profile?: string; profiles?: ACPProfileItem[] };
        setACPState({
          enabled: Boolean(parsed.enabled),
          default_profile: parsed.default_profile ?? '',
          profiles: parsed.profiles ?? [],
        });
      }
    } finally {
      setRefreshing(false);
    }
  }, [health.reachable]);

  useEffect(() => {
    void loadAll();
  }, [loadAll, section]);

  const openInstallModal = (tab: InstallModalTab, target: 'plugin' | 'skill' = 'plugin') => {
    setInstallModalTab(tab);
    setInstallModalTarget(target);
    setInstallModalOpen(true);
  };

  const pluginAction = async (action: 'enable' | 'disable' | 'remove', name: string) => {
    setBusyKey(`plugin:${name}`);
    setStatusMessage('');
    try {
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/plugins', { action, name });
      if (!resp.ok) {
        setStatusMessage(parseErr(resp.body, resp.error));
        return;
      }
      setStatusMessage(action === 'remove' ? `已卸载插件 ${name}` : `插件 ${name} 已${action === 'enable' ? '启用' : '停用'}`);
      await loadAll();
    } finally {
      setBusyKey('');
    }
  };

  const skillAction = async (action: 'enable' | 'disable' | 'uninstall', skill: string) => {
    setBusyKey(`skill:${skill}`);
    setStatusMessage('');
    try {
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/skills', { action, skill });
      if (!resp.ok) {
        setStatusMessage(parseErr(resp.body, resp.error));
        return;
      }
      setStatusMessage(action === 'uninstall' ? `已卸载 Skill ${skill}` : `Skill ${skill} 已${action === 'enable' ? '启用' : '停用'}`);
      await loadAll();
    } finally {
      setBusyKey('');
    }
  };

  const mcpAction = async (action: 'enable' | 'disable' | 'remove' | 'refresh', name: string) => {
    setBusyKey(`mcp:${name}`);
    setStatusMessage('');
    try {
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/mcp', { action, name });
      if (!resp.ok) {
        setStatusMessage(parseErr(resp.body, resp.error));
        return;
      }
      setStatusMessage(
        action === 'remove' ? `已移除 MCP ${name}` : action === 'refresh' ? `已刷新 MCP ${name}` : `MCP ${name} 已${action === 'enable' ? '启用' : '停用'}`,
      );
      await loadAll();
    } finally {
      setBusyKey('');
    }
  };

  const controlService = useAppStore((s) => s.controlService);

  const agentAction = async (payload: Record<string, unknown>, successMsg: string) => {
    const id = String(payload.id ?? '');
    setBusyKey(`agent:${id}`);
    setStatusMessage('');
    try {
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/agents', payload);
      if (!resp.ok) {
        setStatusMessage(parseErr(resp.body, resp.error));
        return;
      }
      setStatusMessage(`${successMsg}，正在重启 Core 使其生效…`);
      await controlService('restart');
      await loadAll();
      setStatusMessage(successMsg);
    } finally {
      setBusyKey('');
    }
  };

  const installMCPPreset = async (preset: MCPPreset) => {
    setBusyKey(`preset:${preset.id}`);
    setStatusMessage('');
    try {
      let tc = toolchains;
      let info = tc.items[preset.requiredTool];
      if (!info?.available) {
        setStatusMessage(`检测到缺少 ${preset.requiredTool}，正在自动安装…`);
        const res = await desktopApi.installLocalToolchain(preset.requiredTool);
        tc = res.status;
        setToolchains(tc);
        info = tc.items[preset.requiredTool];
        if (!res.installed || !info?.available) {
          setStatusMessage(res.error || `自动安装 ${preset.requiredTool} 失败`);
          return;
        }
      }
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/mcp', {
        action: 'add',
        name: preset.id,
        description: preset.description,
        transport: 'stdio',
        command: info?.path || preset.command,
        args: preset.args,
        enabled: true,
      });
      if (!resp.ok) {
        setStatusMessage(parseErr(resp.body, resp.error));
        return;
      }
      setStatusMessage(`MCP 服务 ${preset.name} 已安装`);
      await loadAll();
    } finally {
      setBusyKey('');
    }
  };

  return (
    <div className="flex min-w-0 flex-1 overflow-hidden">
      {!sidebarCollapsed && (
        <aside aria-label="扩展分类" className="flex h-full w-[240px] shrink-0 flex-col border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-3">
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
                    active ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]' : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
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
        <div className="mx-auto max-w-[880px]">
          <div className="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--border-subtle)] pb-4">
            <h1 className="text-[20px] font-semibold text-[var(--text-primary)]">{activeMeta.label}</h1>
            <div className="flex flex-wrap items-center gap-2">
              {section === 'plugins' && (
                <>
                  <button
                    type="button"
                    disabled={!health.reachable}
                    onClick={() => openInstallModal('marketplace', 'plugin')}
                    className="flex h-8 items-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] px-3 text-[12px] font-medium text-white disabled:opacity-45"
                  >
                    <Store size={13} />
                    插件市场
                  </button>
                  <button
                    type="button"
                    disabled={!health.reachable}
                    onClick={() => openInstallModal('archive', 'plugin')}
                    className="flex h-8 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)] disabled:opacity-45"
                  >
                    <Plus size={13} />
                    从压缩包 / Git 安装
                  </button>
                </>
              )}
              {section === 'skills' && (
                <button
                  type="button"
                  disabled={!health.reachable}
                  onClick={() => openInstallModal('archive', 'skill')}
                  className="flex h-8 items-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] px-3 text-[12px] font-medium text-white disabled:opacity-45"
                >
                  <Plus size={13} />
                  安装 Skill
                </button>
              )}
              {section === 'mcp' && (
                <button
                  type="button"
                  disabled={!health.reachable}
                  onClick={() => setAddMCPOpen(true)}
                  className="flex h-8 items-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] px-3 text-[12px] font-medium text-white disabled:opacity-45"
                >
                  <Plus size={13} />
                  新增 MCP 服务
                </button>
              )}
              <button
                type="button"
                onClick={() => void loadAll()}
                className="flex h-8 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
              >
                <RefreshCw size={13} className={refreshing ? 'animate-spin' : ''} />
                刷新
              </button>
            </div>
          </div>

          {statusMessage && (
            <div className="mt-4 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-3.5 py-2 text-[12px] text-[var(--text-primary)]">
              {statusMessage}
            </div>
          )}

          {!health.reachable && section !== 'cua' && (
            <div className="mt-6 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-5 py-8 text-center">
              <div className="text-[14px] font-medium text-[var(--text-primary)]">Core 未连接</div>
              <div className="mt-1 text-[12px] text-[var(--text-secondary)]">启动本机 ACTOVO Core 后即可安装和管理插件、Skills、MCP、Agents 与 CUA。</div>
            </div>
          )}

          {health.reachable && section === 'plugins' && (
            <div className="mt-5 space-y-2.5">
              {plugins.length === 0 ? (
                <div className="rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-5 py-10 text-center">
                  <div className="text-[14px] font-medium text-[var(--text-primary)]">暂无已安装的插件</div>
                  <div className="mt-1.5 text-[12px] text-[var(--text-secondary)]">点击右上角“插件市场”浏览 Codex / Claude Code 官方插件，或通过压缩包与 Git 仓库安装。</div>
                </div>
              ) : (
                plugins.map((plugin) => (
                  <div key={plugin.name} className="flex flex-wrap items-center justify-between gap-4 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-4 py-3.5">
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="text-[14px] font-medium text-[var(--text-primary)]">{plugin.name}</span>
                        <span className="font-mono text-[11px] text-[var(--text-secondary)]">v{plugin.version}</span>
                        {plugin.source?.catalog && (
                          <span className="rounded bg-[var(--bg-selected)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)]">{plugin.source.catalog}</span>
                        )}
                      </div>
                      <div className="mt-1 text-[12px] text-[var(--text-secondary)]">{plugin.description || '无描述'}</div>
                      <div className="mt-1 text-[11px] text-[var(--text-disabled)]">
                        Skills：{plugin.skills?.length ?? 0} · MCP：{plugin.mcp_servers?.length ?? 0}
                      </div>
                    </div>
                    <div className="flex items-center gap-2">
                      <button
                        type="button"
                        disabled={busyKey === `plugin:${plugin.name}`}
                        onClick={() => void pluginAction(plugin.enabled ? 'disable' : 'enable', plugin.name)}
                        className="h-7 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[12px] hover:bg-[var(--bg-hover)]"
                      >
                        {plugin.enabled ? '停用' : '启用'}
                      </button>
                      <button
                        type="button"
                        disabled={busyKey === `plugin:${plugin.name}`}
                        onClick={() => void pluginAction('remove', plugin.name)}
                        aria-label={`卸载 ${plugin.name}`}
                        className="flex h-7 w-7 items-center justify-center rounded-[7px] border border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--status-warn)]"
                      >
                        <Trash2 size={13} />
                      </button>
                    </div>
                  </div>
                ))
              )}
            </div>
          )}

          {health.reachable && section === 'skills' && (
            <div className="mt-5 space-y-2.5">
              {skills.length === 0 ? (
                <div className="rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-5 py-10 text-center text-[13px] text-[var(--text-secondary)]">
                  暂无已安装的 Skills，点击右上角“安装 Skill”导入压缩包或本地目录。
                </div>
              ) : (
                skills.map((item) => (
                  <div key={`${item.plugin ?? 'standalone'}:${item.skill}`} className="flex flex-wrap items-center justify-between gap-4 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-4 py-3">
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="text-[13px] font-medium text-[var(--text-primary)]">{item.name || item.skill}</span>
                        {item.active_version && <span className="font-mono text-[11px] text-[var(--text-secondary)]">v{item.active_version}</span>}
                        <span className="rounded bg-[var(--bg-selected)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)]">
                          {item.plugin ? `插件 · ${item.plugin}` : item.bundled ? '内置' : '独立'}
                        </span>
                      </div>
                      {item.description && <div className="mt-0.5 truncate text-[12px] text-[var(--text-secondary)]">{item.description}</div>}
                    </div>
                    {!item.plugin && (
                      <div className="flex items-center gap-2">
                        <button
                          type="button"
                          disabled={busyKey === `skill:${item.skill}`}
                          onClick={() => void skillAction(item.enabled ? 'disable' : 'enable', item.skill)}
                          className="h-7 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[12px] hover:bg-[var(--bg-hover)]"
                        >
                          {item.enabled ? '停用' : '启用'}
                        </button>
                        {!item.bundled && (
                          <button
                            type="button"
                            disabled={busyKey === `skill:${item.skill}`}
                            onClick={() => void skillAction('uninstall', item.skill)}
                            aria-label={`卸载 ${item.skill}`}
                            className="flex h-7 w-7 items-center justify-center rounded-[7px] border border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--status-warn)]"
                          >
                            <Trash2 size={13} />
                          </button>
                        )}
                      </div>
                    )}
                  </div>
                ))
              )}
            </div>
          )}

          {health.reachable && section === 'mcp' && (
            <div className="mt-5 space-y-5">
              <section className="space-y-2.5">
                <h2 className="text-[14px] font-medium text-[var(--text-primary)]">已配置的 MCP 服务</h2>
                {mcpServers.length === 0 ? (
                  <div className="rounded-[9px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-4 py-6 text-center text-[12px] text-[var(--text-secondary)]">
                    尚未配置动态 MCP 服务，可点击右上角“新增 MCP 服务”或从下方推荐一键添加。
                  </div>
                ) : (
                  mcpServers.map((server) => (
                    <div key={server.name} className="flex flex-wrap items-center justify-between gap-3 rounded-[9px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-4 py-3">
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2">
                          <span className="text-[13px] font-medium text-[var(--text-primary)]">{server.name}</span>
                          <span className="rounded bg-[var(--bg-selected)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)]">
                            {server.status || (server.enabled ? 'enabled' : 'disabled')}
                          </span>
                          {typeof server.tool_count === 'number' && <span className="text-[11px] text-[var(--text-disabled)]">{server.tool_count} 工具</span>}
                        </div>
                        <div className="mt-0.5 truncate text-[12px] text-[var(--text-secondary)]">{server.description || server.command || server.url}</div>
                      </div>
                      <div className="flex items-center gap-2">
                        <button type="button" disabled={busyKey === `mcp:${server.name}`} onClick={() => void mcpAction('refresh', server.name)} className="h-7 rounded-[7px] border border-[var(--border-subtle)] px-2 text-[11px] hover:bg-[var(--bg-hover)]">刷新</button>
                        {!server.plugin && (
                          <>
                            <button type="button" disabled={busyKey === `mcp:${server.name}`} onClick={() => void mcpAction(server.enabled ? 'disable' : 'enable', server.name)} className="h-7 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[11px] hover:bg-[var(--bg-hover)]">
                              {server.enabled ? '停用' : '启用'}
                            </button>
                            <button type="button" disabled={busyKey === `mcp:${server.name}`} onClick={() => void mcpAction('remove', server.name)} aria-label={`移除 ${server.name}`} className="flex h-7 w-7 items-center justify-center rounded-[7px] border border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--status-warn)]">
                              <Trash2 size={13} />
                            </button>
                          </>
                        )}
                      </div>
                    </div>
                  ))
                )}
              </section>

              <section className="space-y-2.5">
                <h2 className="text-[14px] font-medium text-[var(--text-primary)]">常用开源 MCP 推荐</h2>
                <div className="grid gap-2.5 sm:grid-cols-3">
                  {BUILTIN_MCP_PRESETS.map((preset) => {
                    const exists = mcpServers.some((s) => s.name === preset.id);
                    return (
                      <div key={preset.id} className="flex flex-col justify-between rounded-[9px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] p-3">
                        <div>
                          <div className="text-[13px] font-medium text-[var(--text-primary)]">{preset.name}</div>
                          <div className="mt-1 text-[11px] text-[var(--text-secondary)]">{preset.description}</div>
                        </div>
                        <button
                          type="button"
                          disabled={exists || busyKey === `preset:${preset.id}`}
                          onClick={() => void installMCPPreset(preset)}
                          className="mt-3 h-7 rounded-[7px] border border-[var(--border-subtle)] text-[11px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)] disabled:opacity-45"
                        >
                          {exists ? '已添加' : busyKey === `preset:${preset.id}` ? '安装中…' : '一键添加'}
                        </button>
                      </div>
                    );
                  })}
                </div>
              </section>

              <MCPToolReviewPanel />
            </div>
          )}

          {health.reachable && section === 'agents' && (
            <div className="mt-5 space-y-5">
              <div className="rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] p-4">
                <div className="text-[13px] font-medium text-[var(--text-primary)]">
                  ACP 运行时状态：{acpState.enabled ? '已启用' : '未启用'}
                </div>
                <div className="mt-1 text-[12px] text-[var(--text-secondary)]">
                  {acpState.enabled ? `默认 Profile：${acpState.default_profile || '未指定'}` : '如需启用外部 Agent 协作，请在 config.toml 中配置 ACP profiles 并重启 Core。'}
                </div>
              </div>

              {acpState.profiles.length > 0 && (
                <section className="space-y-2">
                  <h2 className="text-[14px] font-medium text-[var(--text-primary)]">已配置的 ACP Profiles</h2>
                  {acpState.profiles.map((profile) => (
                    <div key={profile.id} className="flex flex-wrap items-center justify-between gap-3 rounded-[9px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-4 py-3 text-[12px]">
                      <div className="min-w-0 flex-1">
                        <div className="font-medium text-[var(--text-primary)]">
                          {profile.id} <span className="text-[var(--text-secondary)]">({profile.kind})</span>
                          {acpState.default_profile === profile.id && (
                            <span className="ml-2 rounded bg-[var(--bg-selected)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)]">默认</span>
                          )}
                        </div>
                        <div className="mt-0.5 truncate font-mono text-[11px] text-[var(--text-secondary)]">{profile.command}</div>
                      </div>
                      <button
                        type="button"
                        disabled={busyKey === `agent:${profile.id}`}
                        onClick={() =>
                          void agentAction(
                            profile.enabled
                              ? { action: 'disable', id: profile.id }
                              : { action: 'upsert', id: profile.id, kind: profile.kind, command: profile.command, enabled: true },
                            profile.enabled ? `已停用 ${profile.id}` : `已启用 ${profile.id}`,
                          )
                        }
                        className="h-7 shrink-0 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[11px] hover:bg-[var(--bg-hover)] disabled:opacity-45"
                      >
                        {busyKey === `agent:${profile.id}` ? '处理中…' : profile.enabled ? '停用并重启 Core' : '启用并重启 Core'}
                      </button>
                    </div>
                  ))}
                </section>
              )}

              <section className="space-y-2">
                <h2 className="text-[14px] font-medium text-[var(--text-primary)]">本机 CLI 探测</h2>
                <div className="grid gap-2 sm:grid-cols-2">
                  {(['codex', 'claude'] as const).map((tool) => {
                    const item = toolchains.items[tool];
                    const configured = acpState.profiles.find((p) => p.id === tool);
                    const alreadyEnabled = Boolean(configured?.enabled);
                    return (
                      <div key={tool} className="flex flex-col justify-between gap-2 rounded-[9px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-4 py-3 text-[12px]">
                        <div>
                          <div className="flex items-center gap-2 font-medium text-[var(--text-primary)]">
                            <span className={`h-2 w-2 rounded-full ${item?.available ? 'bg-[var(--status-ok)]' : 'bg-[var(--text-disabled)]'}`} />
                            <span>{tool}</span>
                          </div>
                          <div className="mt-1 truncate font-mono text-[11px] text-[var(--text-secondary)]" title={item?.path || ''}>
                            {item?.path || '未检测到可执行文件'}
                          </div>
                        </div>
                        {item?.available && !alreadyEnabled && (
                          <button
                            type="button"
                            disabled={busyKey === `agent:${tool}`}
                            onClick={() =>
                              void agentAction(
                                { action: 'upsert', id: tool, kind: tool, command: item.path, set_default: true },
                                `已配置并启用 ${tool}`,
                              )
                            }
                            className="h-7 self-end rounded-[7px] bg-[var(--accent-action)] px-2.5 text-[11px] font-medium text-white disabled:opacity-45"
                          >
                            {busyKey === `agent:${tool}` ? '启用中…' : '一键启用并重启 Core'}
                          </button>
                        )}
                      </div>
                    );
                  })}
                </div>
              </section>
            </div>
          )}

          {section === 'cua' && (
            <CUASection
              plugins={plugins}
              mcpServers={mcpServers}
              onRefresh={loadAll}
              onOpenArchiveInstall={() => openInstallModal('archive', 'plugin')}
            />
          )}
        </div>
      </main>

      <ExtensionInstallModal
        open={installModalOpen}
        initialTab={installModalTab}
        initialTarget={installModalTarget}
        onClose={() => setInstallModalOpen(false)}
        onInstalled={(msg) => {
          setStatusMessage(msg);
          void loadAll();
        }}
      />

      <AddMCPModal
        open={addMCPOpen}
        onClose={() => setAddMCPOpen(false)}
        onAdded={(msg) => {
          setStatusMessage(msg);
          void loadAll();
        }}
      />
    </div>
  );
}
