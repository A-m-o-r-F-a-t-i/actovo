import { useCallback, useEffect, useState } from 'react';
import { ExternalLink, Loader2, Package, Trash2 } from 'lucide-react';
import { desktopApi } from '../../api/client';
import { BUILTIN_CUA_PRESETS, CUA_KNOWN_NAMES, type CUAPreset } from '../../data/extensionPresets';
import type { MCPServerItem, PluginDefinition, ToolchainStatus } from '../../types/actovo';

interface CUASectionProps {
  plugins: PluginDefinition[];
  mcpServers: MCPServerItem[];
  onRefresh: () => Promise<void>;
  onOpenArchiveInstall: () => void;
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

export function CUASection({ plugins, mcpServers, onRefresh, onOpenArchiveInstall }: CUASectionProps) {
  const [toolchains, setToolchains] = useState<ToolchainStatus>({ items: {} });
  const [busyId, setBusyId] = useState<string>('');
  const [statusMessage, setStatusMessage] = useState('');
  const [installLog, setInstallLog] = useState('');

  const loadToolchains = useCallback(async () => {
    const next = await desktopApi.detectLocalToolchains();
    setToolchains(next);
    return next;
  }, []);

  useEffect(() => {
    void loadToolchains();
  }, [loadToolchains]);

  const installedCUAPlugins = plugins.filter((p) => p.name.toLowerCase().includes('computer-use') || p.name.toLowerCase().includes('cua'));
  const installedCUAServers = mcpServers.filter((s) => CUA_KNOWN_NAMES.has(s.name.toLowerCase()) || s.name.toLowerCase().includes('cua'));

  const handleInstallTool = async (tool: string) => {
    setBusyId(`tool:${tool}`);
    setStatusMessage(`正在自动安装 ${tool}…`);
    setInstallLog('');
    try {
      const res = await desktopApi.installLocalToolchain(tool);
      setToolchains(res.status);
      if (res.output) setInstallLog(res.output);
      if (res.installed) {
        setStatusMessage(`${tool} 安装完成`);
      } else {
        setStatusMessage(res.error || `${tool} 安装未完成`);
      }
      return res;
    } finally {
      setBusyId('');
    }
  };

  const handleInstallPreset = async (preset: CUAPreset) => {
    setBusyId(preset.id);
    setStatusMessage('');
    setInstallLog('');
    try {
      let current = toolchains;
      let toolInfo = current.items[preset.requiredTool];
      if (!toolInfo?.available) {
        setStatusMessage(`检测到缺少 ${preset.requiredTool}，正在运行内嵌安装脚本…`);
        const res = await desktopApi.installLocalToolchain(preset.requiredTool);
        current = res.status;
        setToolchains(current);
        if (res.output) setInstallLog(res.output);
        toolInfo = current.items[preset.requiredTool];
        if (!res.installed || !toolInfo?.available) {
          setStatusMessage(res.error || `自动安装 ${preset.requiredTool} 失败，请手动安装后重试`);
          return;
        }
      }
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/mcp', {
        action: 'add',
        name: preset.id,
        description: preset.description,
        transport: 'stdio',
        command: toolInfo?.path || preset.command,
        args: preset.args,
        enabled: true,
      });
      if (!resp.ok) {
        setStatusMessage(parseErr(resp.body, resp.error));
        return;
      }
      setStatusMessage(`${preset.name} 已安装并启用`);
      await onRefresh();
    } finally {
      setBusyId('');
    }
  };

  const handleToggleServer = async (server: MCPServerItem) => {
    setBusyId(`srv:${server.name}`);
    setStatusMessage('');
    try {
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/mcp', {
        action: server.enabled ? 'disable' : 'enable',
        name: server.name,
      });
      if (!resp.ok) {
        setStatusMessage(parseErr(resp.body, resp.error));
        return;
      }
      await onRefresh();
    } finally {
      setBusyId('');
    }
  };

  const handleRemoveServer = async (server: MCPServerItem) => {
    setBusyId(`srv:${server.name}`);
    setStatusMessage('');
    try {
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/mcp', {
        action: 'remove',
        name: server.name,
      });
      if (!resp.ok) {
        setStatusMessage(parseErr(resp.body, resp.error));
        return;
      }
      setStatusMessage(`已移除 ${server.name}`);
      await onRefresh();
    } finally {
      setBusyId('');
    }
  };

  return (
    <div className="mt-5 space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-4 py-3">
        <div className="flex flex-wrap items-center gap-4 text-[12px]">
          <span className="font-medium text-[var(--text-primary)]">运行依赖：</span>
          {(['uvx', 'npx', 'git'] as const).map((tool) => {
            const item = toolchains.items[tool];
            const ready = Boolean(item?.available);
            return (
              <span key={tool} className="inline-flex items-center gap-1.5" title={item?.path || '未检测到'}>
                <span className={`h-2 w-2 rounded-full ${ready ? 'bg-[var(--status-ok)]' : 'bg-[var(--text-disabled)]'}`} />
                <span className="font-mono text-[var(--text-primary)]">{tool}</span>
                {!ready && (tool === 'uvx' || tool === 'npx') && (
                  <button
                    type="button"
                    disabled={Boolean(busyId)}
                    onClick={() => void handleInstallTool(tool)}
                    className="rounded border border-[var(--border-subtle)] px-1.5 py-0.5 text-[11px] text-[var(--accent-action)] hover:bg-[var(--bg-hover)] disabled:opacity-45"
                  >
                    {busyId === `tool:${tool}` ? '安装中…' : '自动安装'}
                  </button>
                )}
              </span>
            );
          })}
        </div>
        <button
          type="button"
          onClick={onOpenArchiveInstall}
          className="flex h-7 items-center gap-1.5 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
        >
          <Package size={13} />
          从压缩包导入 CUA 插件
        </button>
      </div>

      {statusMessage && (
        <div className="rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-3.5 py-2 text-[12px] text-[var(--text-primary)]">
          {statusMessage}
          {installLog && (
            <details className="mt-2">
              <summary className="cursor-pointer text-[11px] text-[var(--text-secondary)]">查看安装输出</summary>
              <pre className="mt-1 max-h-40 overflow-auto whitespace-pre-wrap rounded bg-[var(--bg-content)] p-2 font-mono text-[11px] text-[var(--text-secondary)]">
                {installLog}
              </pre>
            </details>
          )}
        </div>
      )}

      {(installedCUAPlugins.length > 0 || installedCUAServers.length > 0) && (
        <section className="space-y-2.5">
          <h2 className="text-[14px] font-medium text-[var(--text-primary)]">已安装的 CUA 能力</h2>
          {installedCUAPlugins.map((plugin) => (
            <div key={plugin.name} className="flex items-center justify-between rounded-[9px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-4 py-3">
              <div>
                <div className="text-[13px] font-medium text-[var(--text-primary)]">
                  {plugin.name} <span className="font-mono text-[11px] text-[var(--text-secondary)]">v{plugin.version}</span>
                </div>
                <div className="mt-0.5 text-[12px] text-[var(--text-secondary)]">{plugin.description || 'CUA 插件'}</div>
              </div>
              <span className="text-[12px] text-[var(--text-secondary)]">{plugin.enabled ? '已启用' : '已停用'}</span>
            </div>
          ))}
          {installedCUAServers.map((server) => (
            <div key={server.name} className="flex items-center justify-between gap-3 rounded-[9px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-4 py-3">
              <div className="min-w-0">
                <div className="text-[13px] font-medium text-[var(--text-primary)]">
                  {server.name}{' '}
                  <span className="rounded bg-[var(--bg-selected)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)]">
                    {server.status || (server.enabled ? 'enabled' : 'disabled')}
                  </span>
                </div>
                <div className="mt-0.5 truncate text-[12px] text-[var(--text-secondary)]">{server.description || server.command || server.url}</div>
              </div>
              <div className="flex shrink-0 items-center gap-2">
                <button
                  type="button"
                  disabled={busyId === `srv:${server.name}`}
                  onClick={() => void handleToggleServer(server)}
                  className="h-7 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[11px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  {server.enabled ? '停用' : '启用'}
                </button>
                <button
                  type="button"
                  disabled={busyId === `srv:${server.name}`}
                  onClick={() => void handleRemoveServer(server)}
                  aria-label={`移除 ${server.name}`}
                  className="flex h-7 w-7 items-center justify-center rounded-[7px] border border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--status-warn)]"
                >
                  <Trash2 size={13} />
                </button>
              </div>
            </div>
          ))}
        </section>
      )}

      <section className="space-y-3">
        <div>
          <h2 className="text-[14px] font-medium text-[var(--text-primary)]">推荐开源 CUA（GitHub）</h2>
          <p className="mt-0.5 text-[12px] text-[var(--text-secondary)]">点击即可一键安装；若缺少所需依赖（uvx / npx），将自动执行内嵌安装脚本。</p>
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          {BUILTIN_CUA_PRESETS.map((preset) => {
            const installed = installedCUAServers.some((s) => s.name === preset.id);
            const busy = busyId === preset.id;
            return (
              <div key={preset.id} className="flex flex-col justify-between rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] p-4">
                <div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[14px] font-medium text-[var(--text-primary)]">{preset.name}</span>
                    <span className="rounded bg-[var(--bg-selected)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)]">{preset.platform}</span>
                  </div>
                  <p className="mt-1.5 text-[12px] leading-relaxed text-[var(--text-secondary)]">{preset.description}</p>
                  <div className="mt-2 font-mono text-[11px] text-[var(--text-disabled)]">
                    依赖：{preset.requiredTool} · {preset.command} {preset.args.join(' ')}
                  </div>
                </div>
                <div className="mt-4 flex items-center justify-between gap-2">
                  <button
                    type="button"
                    onClick={() => desktopApi.openURL(preset.repo)}
                    className="inline-flex items-center gap-1 text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
                  >
                    GitHub <ExternalLink size={11} />
                  </button>
                  <button
                    type="button"
                    disabled={installed || Boolean(busyId)}
                    onClick={() => void handleInstallPreset(preset)}
                    className="flex h-7 items-center gap-1.5 rounded-[7px] bg-[var(--accent-action)] px-3 text-[12px] font-medium text-white disabled:opacity-45"
                  >
                    {busy && <Loader2 size={12} className="animate-spin" />}
                    {installed ? '已安装' : busy ? '安装中…' : '一键安装'}
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      </section>
    </div>
  );
}
