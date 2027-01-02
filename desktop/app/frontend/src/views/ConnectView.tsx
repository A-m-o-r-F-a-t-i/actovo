import { useEffect, useMemo, useState } from 'react';
import { Check, Copy, Globe, KeyRound, Lock, RefreshCw, ShieldOff, Terminal, Trash2 } from 'lucide-react';
import { defaultFRPOptions, desktopApi } from '../api/client';
import { useAppStore } from '../store/useAppStore';
import type { ConnectClient, OAuthSessionItem, PairingCodeState, TunnelStatus } from '../types/actovo';

const WEB_CLIENTS: Array<{ id: ConnectClient; label: string; hint: string }> = [
  { id: 'chatgpt-web', label: 'ChatGPT Web / Connectors', hint: 'OAuth 2.1 + PKCE，支持 /mcp 与 /mcp/ro' },
  { id: 'claude-web', label: 'Claude Web / Desktop', hint: '支持 CIMD 与 client_secret_post，长任务自动 SSE 心跳' },
  { id: 'gemini-web', label: 'Gemini Web', hint: '支持一次性配对码与只读端点 /mcp/ro' },
  { id: 'meta-muse', label: 'Meta Muse', hint: '标准 Streamable HTTP 远程连接器' },
];

const LOCAL_CLIENTS: Array<{ id: ConnectClient; label: string; hint: string }> = [
  { id: 'codex', label: 'Codex CLI', hint: '本机直连 TOML 配置' },
  { id: 'claude-code', label: 'Claude Code', hint: '一键 CLI 命令接入' },
  { id: 'cursor', label: 'Cursor', hint: '本地 .cursor/mcp.json 配置' },
  { id: 'generic-mcp', label: '通用 MCP 客户端', hint: '标准 Streamable HTTP JSON 配置' },
  { id: 'agent-prompt', label: 'AI 自配置提示词', hint: '粘贴给任意 AI 助手自动完成连接' },
];

export function ConnectView() {
  const sidebarCollapsed = useAppStore((s) => s.prefs.sidebar_collapsed);
  const client = useAppStore((s) => s.connectClient);
  const setClient = useAppStore((s) => s.setConnectClient);
  const runtime = useAppStore((s) => s.runtime);

  const [copiedField, setCopiedField] = useState<string | null>(null);
  const [tunnelProvider, setTunnelProvider] = useState<'cloudflare' | 'tailscale' | 'frp'>('cloudflare');
  const [frpOptions, setFRPOptions] = useState(defaultFRPOptions);
  const [tunnel, setTunnel] = useState<TunnelStatus | null>(null);
  const [tunnelPending, setTunnelPending] = useState(false);
  const [tunnelError, setTunnelError] = useState('');
  const [publicBase, setPublicBase] = useState('');
  const [pairingScope, setPairingScope] = useState<'mcp:write' | 'mcp:read'>('mcp:write');
  const [pairing, setPairing] = useState<PairingCodeState | null>(null);
  const [remainingSec, setRemainingSec] = useState(0);
  const [sessions, setSessions] = useState<OAuthSessionItem[]>([]);
  const [loadingSessions, setLoadingSessions] = useState(false);

  const localOrigin = runtime?.local_origin ?? 'http://127.0.0.1:8765';
  const isWebClient = WEB_CLIENTS.some((c) => c.id === client);
  const publicOrigin = publicBase.trim() || (tunnel?.ready ? tunnel.public_url : '');
  const activeOrigin = isWebClient && publicOrigin ? publicOrigin.replace(/\/+$/, '') : localOrigin;
  const endpointRW = `${activeOrigin}/mcp`;
  const endpointRO = `${activeOrigin}/mcp/ro`;

  const controlTunnel = async (action: 'status' | 'start' | 'stop') => {
    setTunnelPending(true);
    setTunnelError('');
    try {
      const result = await desktopApi.controlTunnel(action, tunnelProvider, frpOptions);
      setTunnel(result);
      if (action === 'status' && result.provider === 'tailscale') setTunnelProvider('tailscale');
      if (action === 'status' && result.provider === 'frp') setTunnelProvider('frp');
    } catch (error) {
      setTunnelError(error instanceof Error ? error.message : String(error));
    } finally {
      setTunnelPending(false);
    }
  };

  const loadSessions = async () => {
    setLoadingSessions(true);
    try {
      const res = await desktopApi.coreRequest('GET', '/api/oauth/sessions');
      if (res.ok) {
        const parsed = JSON.parse(res.body) as { sessions?: OAuthSessionItem[] };
        setSessions(parsed.sessions ?? []);
      }
    } catch {
      // 浏览器预览模式忽略
    } finally {
      setLoadingSessions(false);
    }
  };

  useEffect(() => {
    void loadSessions();
    if (desktopApi.isNativeShell()) void controlTunnel('status');
  }, []);

  useEffect(() => {
    if (tunnel?.provider !== 'frp' || !tunnel.running || tunnelPending) return;
    let active = true;
    const timer = window.setInterval(() => {
      void desktopApi.controlTunnel('status').then((status) => {
        if (active) setTunnel(status);
      }).catch((error) => {
        if (active) setTunnelError(String(error));
      });
    }, 5000);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, [tunnel?.provider, tunnel?.running, tunnelPending]);

  useEffect(() => {
    if (!pairing) {
      setRemainingSec(0);
      return;
    }
    const update = () => {
      const diff = Math.max(0, Math.floor((new Date(pairing.expiresAt).getTime() - Date.now()) / 1000));
      setRemainingSec(diff);
      if (diff <= 0) setPairing(null);
    };
    update();
    const timer = window.setInterval(update, 1000);
    return () => window.clearInterval(timer);
  }, [pairing]);

  const generatePairingCode = async () => {
    const res = await desktopApi.coreRequest(
      'POST',
      '/api/oauth/pairing-code',
      { scope: pairingScope },
    );
    if (res.ok) {
      const data = JSON.parse(res.body) as { code: string; expires_at: string; ttl_seconds: number; scope: 'mcp:read' | 'mcp:write' };
      setPairing({
        code: data.code,
        expiresAt: data.expires_at,
        ttlSeconds: data.ttl_seconds,
        scope: data.scope,
      });
    }
  };

  const revokeSession = async (grantId?: string) => {
    const grantIds = grantId ? [grantId] : sessions.map((session) => session.grant_id);
    for (const id of grantIds) {
      const res = await desktopApi.coreRequest('POST', '/api/oauth/sessions/revoke', { grant_id: id });
      if (!res.ok) break;
    }
    await loadSessions();
  };

  const snippet = useMemo(() => {
    switch (client) {
      case 'chatgpt-web':
        return `1. 在 ChatGPT 设置 -> Connectors -> Create 中填写 MCP Server URL：\n   读写端点：${endpointRW}\n   只读端点：${endpointRO}\n2. 认证方式选择 OAuth 2.1（自动发现 /.well-known/oauth-protected-resource）。\n3. 浏览器弹出 Actovo 授权页时，粘贴下方生成的 120 秒一次性配对码即可完成绑定。`;
      case 'claude-web':
        return `1. 在 Claude Settings -> Integrations -> Add Custom Integration 中填入：\n   MCP URL：${endpointRW}\n2. Claude 会自动完成 CIMD / client_secret_post OAuth 握手。\n3. 弹出授权页后输入一次性配对码完成授权，长任务自动通过 SSE 进度心跳保活。`;
      case 'gemini-web':
        return `1. 在 Gemini MCP 扩展配置中填写只读或读写地址：\n   推荐只读起点：${endpointRO}\n   完整读写地址：${endpointRW}\n2. 使用一次性配对码完成 OAuth 授权，可随时在下方会话列表一键吊销。`;
      case 'meta-muse':
        return `MCP Streamable HTTP Endpoint:\n${endpointRW}\nRead-Only Endpoint:\n${endpointRO}\nDiscovery: ${activeOrigin}/.well-known/oauth-protected-resource`;
      case 'codex':
        return `[mcp_servers.actovo]\nurl = "${endpointRW}"\nbearer_token_env_var = "ACTOVO_AUTH_TOKEN"`;
      case 'claude-code':
        return `claude mcp add --transport http actovo ${endpointRW}`;
      case 'cursor':
        return JSON.stringify(
          {
            mcpServers: {
              actovo: {
                url: endpointRW,
                headers: { Authorization: 'Bearer <YOUR_ACTOVO_TOKEN>' },
              },
            },
          },
          null,
          2,
        );
      case 'generic-mcp':
        return JSON.stringify(
          {
            mcpServers: {
              actovo: {
                url: endpointRW,
                readOnlyUrl: endpointRO,
                headers: { Authorization: 'Bearer <YOUR_ACTOVO_TOKEN>' },
              },
            },
          },
          null,
          2,
        );
      case 'agent-prompt': {
        const listenPort = runtime?.listen_port ?? 8765;
        const adminPort = runtime?.admin_port ?? 8766;
        return `请连接本机 ACTOVO MCP 服务：\n- 读写地址：${endpointRW}\n- 只读地址：${endpointRO}\n- 认证方式：OAuth 2.1（一次性配对码授权）或本机 Bearer Token\n- 注意：不要填写 ${adminPort} 管理端口，仅连接 ${listenPort} 对外 MCP 端点。`;
      }
    }
  }, [activeOrigin, client, endpointRO, endpointRW, runtime?.admin_port, runtime?.listen_port]);

  const copy = async (field: string, value: string) => {
    if (await desktopApi.copyText(value)) {
      setCopiedField(field);
      setTimeout(() => setCopiedField(null), 1500);
    }
  };

  const currentMeta = [...WEB_CLIENTS, ...LOCAL_CLIENTS].find((c) => c.id === client);

  return (
    <div className="flex min-w-0 flex-1 overflow-hidden">
      {!sidebarCollapsed && (
        <aside
          aria-label="客户端类型"
          className="flex h-full w-[250px] shrink-0 flex-col border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-3 overflow-y-auto"
        >
          <h2 className="px-2 pb-2 pt-1 text-[12px] font-semibold uppercase tracking-wide text-[var(--text-secondary)]">
            Web / 云端 AI 连接器
          </h2>
          <div className="mb-4 space-y-0.5">
            {WEB_CLIENTS.map((item) => (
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
                <Globe size={14} strokeWidth={1.75} />
                <span className="truncate">{item.label}</span>
              </button>
            ))}
          </div>

          <h2 className="px-2 pb-2 text-[12px] font-semibold uppercase tracking-wide text-[var(--text-secondary)]">
            本地 IDE / CLI 客户端
          </h2>
          <div className="space-y-0.5">
            {LOCAL_CLIENTS.map((item) => (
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
                <span className="truncate">{item.label}</span>
              </button>
            ))}
          </div>
        </aside>
      )}

      <main className="flex-1 overflow-y-auto bg-[var(--bg-content)] px-8 py-6">
        <div className="mx-auto max-w-[880px] space-y-6">
          <div className="border-b border-[var(--border-subtle)] pb-4">
            <h1 className="text-[20px] font-semibold text-[var(--text-primary)]">{currentMeta?.label}</h1>
            {currentMeta?.hint && <p className="mt-1 text-[13px] text-[var(--text-secondary)]">{currentMeta.hint}</p>}
          </div>

          {/* 隧道与双端点控制条 */}
          <section className="rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-4 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-[13px] font-semibold text-[var(--text-primary)]">公网隧道与对外 MCP 端点</span>
              <div className="flex items-center gap-1.5 text-[12px]">
                {(['cloudflare', 'tailscale', 'frp'] as const).filter((p) => p !== 'tailscale' || runtime?.platform === 'windows').map((p) => (
                  <button
                    key={p}
                    type="button"
                    onClick={() => setTunnelProvider(p)}
                    className={`rounded-[6px] px-2.5 py-1 ${
                      tunnelProvider === p
                        ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                        : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                    }`}
                  >
                    {{ cloudflare: 'Cloudflare Tunnel', tailscale: 'Tailscale Funnel', frp: '自定义 FRP' }[p]}
                  </button>
                ))}
              </div>
            </div>

            {tunnelProvider === 'frp' && (
              <fieldset disabled={tunnelPending || tunnel?.running} className="grid grid-cols-2 gap-2 text-[12px]">
                {([
                  ['server_host', 'frps 地址'], ['server_port', 'frps 控制端口'],
                  ['public_url', '公网 HTTPS 地址（含路径前缀）'], ['token_file', '认证令牌文件（可选）'],
                ] as const).map(([key, label]) => (
                  <label key={key} className="flex min-w-0 flex-col gap-1 text-[var(--text-secondary)]">
                    {label}
                    <input
                      type={key === 'server_port' ? 'number' : 'text'}
                      value={frpOptions[key]}
                      onChange={(e) => {
                        const value = key === 'server_port' ? Number(e.target.value) : e.target.value;
                        setFRPOptions((current) => ({ ...current, [key]: value }));
                      }}
                      className="min-w-0 rounded-[6px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-2 py-1 text-[var(--text-primary)]"
                    />
                  </label>
                ))}
              </fieldset>
            )}

            <p className="text-[12px] text-[var(--text-secondary)]">
              {tunnelProvider === 'cloudflare' && '内置 cloudflared，零配置点击“启动隧道”即可获得临时公网 HTTPS 地址（重启隧道后域名会变化）。'}
              {tunnelProvider === 'tailscale' && '需本机已登录 Tailscale 并在后台开启 Funnel，点击“启动隧道”映射到固定 *.ts.net 域名。'}
              {tunnelProvider === 'frp' && '填写自有公网 frps 服务与反代 HTTPS 地址后点击“启动隧道”。'}
            </p>

            <div className="flex flex-wrap items-center gap-2 text-[12px]">
              <span role="status" className="inline-flex items-center gap-1.5 text-[var(--text-primary)]">
                <span
                  className={`h-2 w-2 rounded-full ${
                    tunnel?.ready && Boolean(tunnel?.public_url)
                      ? 'bg-[var(--status-ok)]'
                      : tunnel?.running
                        ? 'bg-[var(--status-warn)]'
                        : 'bg-[var(--text-disabled)]'
                  }`}
                />
                {tunnel?.ready && Boolean(tunnel?.public_url)
                  ? `公网端点已就绪（${tunnel.public_url}）`
                  : tunnel?.running
                    ? '隧道正在连接…'
                    : '未启用公网隧道（当前仅本机访问）'}
              </span>
              <button
                type="button"
                className={
                  tunnel?.running
                    ? 'rounded-[7px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 py-1 text-[var(--text-primary)] hover:bg-[var(--bg-hover)] disabled:opacity-50'
                    : 'rounded-[7px] bg-[var(--accent-action)] px-3 py-1 font-medium text-white disabled:opacity-50'
                }
                disabled={tunnelPending || !desktopApi.isNativeShell()}
                onClick={() => void controlTunnel(tunnel?.running ? 'stop' : 'start')}
              >
                {tunnelPending ? '处理中…' : tunnel?.running ? '停止隧道' : '启动隧道'}
              </button>
              <button
                type="button"
                className="rounded-[7px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 py-1 text-[var(--text-primary)] hover:bg-[var(--bg-hover)] disabled:opacity-50"
                disabled={tunnelPending || !desktopApi.isNativeShell()}
                onClick={() => void controlTunnel('status')}
              >
                刷新状态
              </button>
              {(tunnelError || tunnel?.diagnostic) && (
                <p role="alert" className="basis-full text-[var(--status-warn)]">{tunnelError || tunnel?.diagnostic}</p>
              )}
            </div>

            {isWebClient && (
              <div className="flex items-center gap-2">
                <input
                  type="text"
                  value={publicBase}
                  onChange={(e) => setPublicBase(e.target.value)}
                  placeholder="公网隧道域名（如 https://your-tunnel.trycloudflare.com），留空则显示本机地址"
                  className="h-9 flex-1 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[12px] text-[var(--text-primary)] outline-none"
                />
              </div>
            )}

            <div className="grid grid-cols-1 gap-2.5 md:grid-cols-2">
              <div className="flex items-center gap-2 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 py-2">
                <div className="min-w-0 flex-1">
                  <div className="text-[11px] text-[var(--text-secondary)]">读写端点 (/mcp)</div>
                  <div className="truncate font-mono text-[12px] text-[var(--text-primary)]">{endpointRW}</div>
                </div>
                <button
                  type="button"
                  onClick={() => void copy('rw', endpointRW)}
                  className="flex h-7 items-center gap-1 rounded-[6px] border border-[var(--border-subtle)] px-2 text-[11px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  {copiedField === 'rw' ? <Check size={12} /> : <Copy size={12} />}
                  复制
                </button>
              </div>

              <div className="flex items-center gap-2 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 py-2">
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1 text-[11px] text-[var(--text-secondary)]">
                    <Lock size={11} /> 只读端点 (/mcp/ro)
                  </div>
                  <div className="truncate font-mono text-[12px] text-[var(--text-primary)]">{endpointRO}</div>
                </div>
                <button
                  type="button"
                  onClick={() => void copy('ro', endpointRO)}
                  className="flex h-7 items-center gap-1 rounded-[6px] border border-[var(--border-subtle)] px-2 text-[11px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  {copiedField === 'ro' ? <Check size={12} /> : <Copy size={12} />}
                  复制
                </button>
              </div>
            </div>
          </section>

          {/* 一次性配对码与 OAuth 会话管理 */}
          <section className="grid grid-cols-1 gap-4 md:grid-cols-2">
            <div className="rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-4 space-y-3">
              <div className="flex items-center justify-between">
                <span className="flex items-center gap-1.5 text-[13px] font-semibold text-[var(--text-primary)]">
                  <KeyRound size={14} /> 一次性配对码（120 秒有效）
                </span>
                <select
                  value={pairingScope}
                  onChange={(e) => setPairingScope(e.target.value as 'mcp:write' | 'mcp:read')}
                  className="rounded border border-[var(--border-subtle)] bg-[var(--bg-content)] px-2 py-0.5 text-[11px] text-[var(--text-primary)]"
                >
                  <option value="mcp:write">读写 (mcp:write)</option>
                  <option value="mcp:read">只读 (mcp:read)</option>
                </select>
              </div>

              {pairing ? (
                <div className="flex items-center justify-between rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 py-2.5">
                  <div>
                    <div className="font-mono text-[18px] font-bold tracking-widest text-[var(--text-primary)]">
                      {pairing.code}
                    </div>
                    <div className="text-[11px] text-[var(--text-secondary)]">
                      剩余 {remainingSec}s · 单次使用即失效
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={() => void copy('pair', pairing.code)}
                    className="flex h-8 items-center gap-1 rounded-[7px] bg-[var(--accent-action)] px-3 text-[12px] text-white"
                  >
                    {copiedField === 'pair' ? <Check size={13} /> : <Copy size={13} />}
                    复制
                  </button>
                </div>
              ) : (
                <p className="text-[12px] text-[var(--text-secondary)]">
                  浏览器 OAuth 授权页不再需要输入静态主密码，点击下方生成一次性配对码。
                </p>
              )}

              <button
                type="button"
                onClick={() => void generatePairingCode()}
                className="flex h-8 w-full items-center justify-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] text-[12px] font-medium text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
              >
                <KeyRound size={13} />
                生成新配对码
              </button>
            </div>

            <div className="rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-4 space-y-3">
              <div className="flex items-center justify-between">
                <span className="text-[13px] font-semibold text-[var(--text-primary)]">
                  已授权 OAuth 会话（{sessions.length}）
                </span>
                <div className="flex items-center gap-1.5">
                  <button
                    type="button"
                    onClick={() => void loadSessions()}
                    className="rounded p-1 text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
                    title="刷新会话"
                  >
                    <RefreshCw size={13} className={loadingSessions ? 'animate-spin' : ''} />
                  </button>
                  {sessions.length > 0 && (
                    <button
                      type="button"
                      onClick={() => void revokeSession()}
                      className="flex items-center gap-1 rounded px-2 py-0.5 text-[11px] text-red-400 hover:bg-red-500/10"
                    >
                      <ShieldOff size={12} /> 全部吊销
                    </button>
                  )}
                </div>
              </div>

              {sessions.length === 0 ? (
                <p className="text-[12px] text-[var(--text-secondary)]">当前没有活跃的云端 OAuth 授权会话。</p>
              ) : (
                <div className="max-h-32 space-y-1.5 overflow-y-auto">
                  {sessions.map((s) => (
                    <div
                      key={s.grant_id}
                      className="flex items-center justify-between rounded-[7px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-2.5 py-1.5 text-[12px]"
                    >
                      <div className="min-w-0 flex-1">
                        <div className="truncate font-medium text-[var(--text-primary)]">{s.client_name || s.client_id}</div>
                        <div className="truncate text-[11px] text-[var(--text-secondary)]">
                          {s.redirect_host || s.resource}
                          {s.scope && ` · ${s.scope === 'mcp:read' ? '只读' : s.scope === 'mcp:write' ? '读写' : s.scope}`}
                        </div>
                      </div>
                      <button
                        type="button"
                        onClick={() => void revokeSession(s.grant_id)}
                        className="ml-2 rounded p-1 text-red-400 hover:bg-red-500/10"
                        title="吊销该会话"
                      >
                        <Trash2 size={13} />
                      </button>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </section>

          {/* 客户端配置与引导 */}
          <section className="space-y-2">
            <div className="flex items-center justify-between">
              <label className="text-[12px] font-medium text-[var(--text-secondary)]">接入指引与配置片段</label>
              <button
                type="button"
                onClick={() => void copy('config', snippet)}
                className="flex h-7 items-center gap-1 rounded-[7px] px-2 text-[12px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              >
                {copiedField === 'config' ? <Check size={13} /> : <Copy size={13} />}
                {copiedField === 'config' ? '已复制' : '复制内容'}
              </button>
            </div>
            <pre className="overflow-x-auto rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-4 font-mono text-[13px] leading-relaxed text-[var(--text-primary)] whitespace-pre-wrap">
              {snippet}
            </pre>
          </section>
        </div>
      </main>
    </div>
  );
}
