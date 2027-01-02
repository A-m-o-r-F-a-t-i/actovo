import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ArrowRight,
  Check,
  Copy,
  Globe,
  KeyRound,
  Lock,
  RefreshCw,
  ShieldOff,
  Terminal,
  Trash2,
  Zap,
} from 'lucide-react';
import { defaultFRPOptions, desktopApi } from '../api/client';
import { useAppStore } from '../store/useAppStore';
import type { ConnectClient, OAuthSessionItem, PairingCodeState, TunnelStatus } from '../types/actovo';

const CUSTOM_PUBLIC_BASE_KEY = 'actovo.connect.customPublicBase';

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

type OtherPublicTab = 'named' | 'tailscale' | 'frp' | 'custom';

function loadSavedPublicBase(): string {
  try {
    return localStorage.getItem(CUSTOM_PUBLIC_BASE_KEY) ?? '';
  } catch {
    return '';
  }
}

export function ConnectView() {
  const sidebarCollapsed = useAppStore((s) => s.prefs.sidebar_collapsed);
  const client = useAppStore((s) => s.connectClient);
  const setClient = useAppStore((s) => s.setConnectClient);
  const runtime = useAppStore((s) => s.runtime);

  const [copiedField, setCopiedField] = useState<string | null>(null);
  const [tunnel, setTunnel] = useState<TunnelStatus | null>(null);
  const [tunnelPending, setTunnelPending] = useState(false);
  const [tunnelError, setTunnelError] = useState('');
  const [otherTab, setOtherTab] = useState<OtherPublicTab>('named');

  const [namedURL, setNamedURL] = useState('');
  const [namedToken, setNamedToken] = useState('');
  const [frpOptions, setFRPOptions] = useState(defaultFRPOptions);
  const [customPublicBase, setCustomPublicBase] = useState<string>(loadSavedPublicBase);

  const [pairingScope, setPairingScope] = useState<'mcp:write' | 'mcp:read'>('mcp:write');
  const [pairing, setPairing] = useState<PairingCodeState | null>(null);
  const [remainingSec, setRemainingSec] = useState(0);
  const [sessions, setSessions] = useState<OAuthSessionItem[]>([]);
  const [loadingSessions, setLoadingSessions] = useState(false);

  const isWindows = runtime?.platform === 'windows';
  const localOrigin = runtime?.local_origin ?? 'http://127.0.0.1:8765';
  const listenPort = runtime?.listen_port ?? 8765;
  const adminPort = runtime?.admin_port ?? 8766;

  const isCFQuick = tunnel?.provider === 'cloudflare' && tunnel?.mode === 'quick';
  const isTunnelReady = Boolean(tunnel?.ready && tunnel?.public_url);
  const activePublicOrigin = (customPublicBase.trim() || (isTunnelReady ? tunnel?.public_url ?? '' : '')).replace(/\/+$/, '');
  const isWebClient = WEB_CLIENTS.some((c) => c.id === client);
  const endpointOrigin = isWebClient && activePublicOrigin ? activePublicOrigin : localOrigin;
  const endpointRW = `${endpointOrigin}/mcp`;
  const endpointRO = `${endpointOrigin}/mcp/ro`;

  const saveCustomPublicBase = (value: string) => {
    setCustomPublicBase(value);
    try {
      const trimmed = value.trim();
      if (trimmed) {
        localStorage.setItem(CUSTOM_PUBLIC_BASE_KEY, trimmed);
      } else {
        localStorage.removeItem(CUSTOM_PUBLIC_BASE_KEY);
      }
    } catch {
      // 忽略本地存储写入异常
    }
  };

  const controlTunnel = useCallback(
    async (action: 'status' | 'start' | 'stop' | 'regenerate', provider = 'cloudflare') => {
      setTunnelPending(true);
      setTunnelError('');
      try {
        const result = await desktopApi.controlTunnel(action, provider, frpOptions);
        setTunnel(result);
        if (action === 'status') {
          if (result.provider === 'tailscale') setOtherTab('tailscale');
          else if (result.provider === 'frp') setOtherTab('frp');
          else if (result.provider === 'cloudflare' && result.mode === 'named') setOtherTab('named');
        }
      } catch (error) {
        setTunnelError(error instanceof Error ? error.message : String(error));
      } finally {
        setTunnelPending(false);
      }
    },
    [frpOptions],
  );

  const saveNamedTunnel = async () => {
    setTunnelPending(true);
    setTunnelError('');
    try {
      const result = await desktopApi.configureNamedCloudflareTunnel(namedURL, namedToken);
      setTunnel(result);
      setNamedToken('');
    } catch (error) {
      setTunnelError(error instanceof Error ? error.message : String(error));
    } finally {
      setTunnelPending(false);
    }
  };

  const loadSessions = useCallback(async () => {
    setLoadingSessions(true);
    try {
      const res = await desktopApi.coreRequest('GET', '/api/oauth/sessions');
      if (res.ok && res.body) {
        const parsed = JSON.parse(res.body) as { sessions?: OAuthSessionItem[] };
        setSessions(parsed.sessions ?? []);
      }
    } catch {
      // 浏览器预览模式忽略
    } finally {
      setLoadingSessions(false);
    }
  }, []);

  useEffect(() => {
    void loadSessions();
    if (desktopApi.isNativeShell()) void controlTunnel('status');
  }, [controlTunnel, loadSessions]);

  // 隧道连接中或 FRP 运行中时每 2 秒自动刷新状态，拿到公网 URL 后自动停止高频轮询。
  useEffect(() => {
    const needsPoll =
      desktopApi.isNativeShell() &&
      !tunnelPending &&
      Boolean(tunnel?.running) &&
      (!tunnel?.ready || !tunnel?.public_url || tunnel?.provider === 'frp');
    if (!needsPoll) return;
    let active = true;
    const timer = window.setInterval(() => {
      void desktopApi
        .controlTunnel('status')
        .then((status) => {
          if (active) setTunnel(status);
        })
        .catch((error) => {
          if (active) setTunnelError(String(error));
        });
    }, 2000);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, [tunnel?.provider, tunnel?.public_url, tunnel?.ready, tunnel?.running, tunnelPending]);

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
    const res = await desktopApi.coreRequest('POST', '/api/oauth/pairing-code', { scope: pairingScope });
    if (res.ok && res.body) {
      const data = JSON.parse(res.body) as {
        code: string;
        expires_at: string;
        ttl_seconds: number;
        scope: 'mcp:read' | 'mcp:write';
      };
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

  const copy = async (field: string, value: string) => {
    if (await desktopApi.copyText(value)) {
      setCopiedField(field);
      setTimeout(() => setCopiedField(null), 1500);
    }
  };

  const snippet = useMemo(() => {
    switch (client) {
      case 'chatgpt-web':
        return `1. 在 ChatGPT 设置 -> Connectors -> Create 中填写 MCP Server URL：\n   读写端点：${endpointRW}\n   只读端点：${endpointRO}\n2. 认证方式选择 OAuth 2.1（自动发现 /.well-known/oauth-protected-resource）。\n3. 浏览器弹出 Actovo 授权页时，粘贴左侧“OAuth 授权与配对”中生成的 120 秒一次性配对码即可完成绑定。`;
      case 'claude-web':
        return `1. 在 Claude Settings -> Integrations -> Add Custom Integration 中填入：\n   MCP URL：${endpointRW}\n2. Claude 会自动完成 CIMD / client_secret_post OAuth 握手。\n3. 弹出授权页后输入左侧“OAuth 授权与配对”中生成的一次性配对码完成授权，长任务自动通过 SSE 进度心跳保活。`;
      case 'gemini-web':
        return `1. 在 Gemini MCP 扩展配置中填写只读或读写地址：\n   推荐只读起点：${endpointRO}\n   完整读写地址：${endpointRW}\n2. 使用一次性配对码完成 OAuth 授权，可随时在“OAuth 授权与配对”中一键吊销。`;
      case 'meta-muse':
        return `MCP Streamable HTTP Endpoint:\n${endpointRW}\nRead-Only Endpoint:\n${endpointRO}\nDiscovery: ${endpointOrigin}/.well-known/oauth-protected-resource`;
      case 'codex':
        return `[mcp_servers.actovo]\nurl = "${localOrigin}/mcp"\nbearer_token_env_var = "ACTOVO_AUTH_TOKEN"`;
      case 'claude-code':
        return `claude mcp add --transport http actovo ${localOrigin}/mcp`;
      case 'cursor':
        return JSON.stringify(
          {
            mcpServers: {
              actovo: {
                url: `${localOrigin}/mcp`,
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
                url: `${localOrigin}/mcp`,
                readOnlyUrl: `${localOrigin}/mcp/ro`,
                headers: { Authorization: 'Bearer <YOUR_ACTOVO_TOKEN>' },
              },
            },
          },
          null,
          2,
        );
      case 'agent-prompt':
        return `请连接本机 ACTOVO MCP 服务：\n- 读写地址：${localOrigin}/mcp\n- 只读地址：${localOrigin}/mcp/ro\n- 认证方式：OAuth 2.1（一次性配对码授权）或本机 Bearer Token\n- 注意：不要填写 ${adminPort} 管理端口，仅连接 ${listenPort} 对外 MCP 端点。`;
      default:
        return '';
    }
  }, [adminPort, client, endpointOrigin, endpointRO, endpointRW, listenPort, localOrigin]);

  const currentMeta = [...WEB_CLIENTS, ...LOCAL_CLIENTS].find((c) => c.id === client);
  const publicDotClass = activePublicOrigin
    ? 'bg-[var(--status-ok)]'
    : tunnel?.running
      ? 'bg-[var(--status-warn)]'
      : 'bg-[var(--text-disabled)]';

  const renderEndpointCards = (rwUrl: string, roUrl: string) => (
    <div className="grid gap-3 md:grid-cols-2">
      <div className="flex items-center justify-between gap-2 rounded-[9px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] px-3.5 py-2.5">
        <div className="min-w-0">
          <div className="text-[11px] text-[var(--text-secondary)]">读写端点 (/mcp)</div>
          <div className="truncate font-mono text-[12px] text-[var(--text-primary)]">{rwUrl}</div>
        </div>
        <button
          type="button"
          onClick={() => void copy(`rw:${rwUrl}`, rwUrl)}
          className="flex h-7 shrink-0 items-center gap-1 rounded-[6px] border border-[var(--border-subtle)] px-2 text-[11px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
        >
          {copiedField === `rw:${rwUrl}` ? <Check size={12} /> : <Copy size={12} />}
          {copiedField === `rw:${rwUrl}` ? '已复制' : '复制'}
        </button>
      </div>
      <div className="flex items-center justify-between gap-2 rounded-[9px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] px-3.5 py-2.5">
        <div className="min-w-0">
          <div className="flex items-center gap-1 text-[11px] text-[var(--text-secondary)]">
            <Lock size={11} />
            只读端点 (/mcp/ro)
          </div>
          <div className="truncate font-mono text-[12px] text-[var(--text-primary)]">{roUrl}</div>
        </div>
        <button
          type="button"
          onClick={() => void copy(`ro:${roUrl}`, roUrl)}
          className="flex h-7 shrink-0 items-center gap-1 rounded-[6px] border border-[var(--border-subtle)] px-2 text-[11px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
        >
          {copiedField === `ro:${roUrl}` ? <Check size={12} /> : <Copy size={12} />}
          {copiedField === `ro:${roUrl}` ? '已复制' : '复制'}
        </button>
      </div>
    </div>
  );

  return (
    <div className="flex min-w-0 flex-1 overflow-hidden">
      {!sidebarCollapsed && (
        <aside
          aria-label="MCP 接入导航"
          className="flex h-full w-[250px] shrink-0 flex-col overflow-y-auto border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-3"
        >
          <h2 className="px-2 pb-2 pt-1 text-[11px] font-semibold uppercase tracking-wide text-[var(--text-disabled)]">
            公网与授权
          </h2>
          <div className="mb-4 space-y-0.5">
            <button
              type="button"
              onClick={() => setClient('public-access')}
              className={`flex h-9 w-full items-center justify-between rounded-[8px] px-2.5 text-[13px] ${
                client === 'public-access'
                  ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                  : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
              }`}
            >
              <span className="flex items-center gap-2.5 truncate">
                <Globe size={14} strokeWidth={1.75} className="shrink-0" />
                <span className="truncate">公网地址与隧道</span>
              </span>
              <span className={`h-2 w-2 shrink-0 rounded-full ${publicDotClass}`} />
            </button>
            <button
              type="button"
              onClick={() => setClient('oauth')}
              className={`flex h-9 w-full items-center justify-between rounded-[8px] px-2.5 text-[13px] ${
                client === 'oauth'
                  ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                  : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
              }`}
            >
              <span className="flex items-center gap-2.5 truncate">
                <KeyRound size={14} strokeWidth={1.75} className="shrink-0" />
                <span className="truncate">OAuth 授权与配对</span>
              </span>
              {sessions.length > 0 && (
                <span className="rounded bg-[var(--bg-content)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)]">
                  {sessions.length}
                </span>
              )}
            </button>
          </div>

          <h2 className="px-2 pb-2 text-[11px] font-semibold uppercase tracking-wide text-[var(--text-disabled)]">
            Web / 云端 AI 接入指引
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
                <Globe size={14} strokeWidth={1.75} className="shrink-0" />
                <span className="truncate">{item.label}</span>
              </button>
            ))}
          </div>

          <h2 className="px-2 pb-2 text-[11px] font-semibold uppercase tracking-wide text-[var(--text-disabled)]">
            本地 IDE / CLI 接入指引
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
                <Terminal size={14} strokeWidth={1.75} className="shrink-0" />
                <span className="truncate">{item.label}</span>
              </button>
            ))}
          </div>
        </aside>
      )}

      <main className="flex-1 overflow-y-auto bg-[var(--bg-content)] px-8 py-6">
        <div className="mx-auto max-w-[880px] space-y-6">
          {client === 'public-access' && (
            <>
              <div className="border-b border-[var(--border-subtle)] pb-4">
                <h1 className="text-[20px] font-semibold text-[var(--text-primary)]">公网地址与隧道</h1>
                <p className="mt-1 text-[13px] text-[var(--text-secondary)]">
                  为 ChatGPT / Claude / Gemini 等云端 AI 配置可访问的公网 HTTPS 地址；本地 IDE / CLI 无需开启公网。
                </p>
              </div>

              {/* 主卡片：Cloudflare 一键临时公网地址 */}
              <section className="space-y-4 rounded-[12px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div>
                    <h2 className="flex items-center gap-2 text-[15px] font-semibold text-[var(--text-primary)]">
                      <Zap size={16} className="text-[var(--accent-action)]" />
                      Cloudflare 一键临时公网地址（Quick Tunnel）
                    </h2>
                    <p className="mt-1 text-[12px] text-[var(--text-secondary)]">
                      无需注册账号或配置域名，使用内置 cloudflared 一键生成 trycloudflare.com 临时公网 HTTPS 地址。
                    </p>
                  </div>
                  <span className="inline-flex items-center gap-1.5 rounded-full border border-[var(--border-subtle)] bg-[var(--bg-content)] px-2.5 py-1 text-[11px] text-[var(--text-primary)]">
                    <span className={`h-2 w-2 rounded-full ${publicDotClass}`} />
                    {activePublicOrigin
                      ? customPublicBase.trim()
                        ? '使用手动反代域名'
                        : isCFQuick
                          ? 'CF 临时地址已就绪'
                          : '公网地址已就绪'
                      : tunnel?.running
                        ? '正在获取公网地址…'
                        : '仅本机访问'}
                  </span>
                </div>

                {activePublicOrigin && renderEndpointCards(`${activePublicOrigin}/mcp`, `${activePublicOrigin}/mcp/ro`)}

                {tunnelError && (
                  <p role="alert" className="rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 py-2 text-[12px] text-[var(--status-warn)]">
                    {tunnelError}
                  </p>
                )}
                {tunnel?.diagnostic && !tunnelError && (
                  <p className="rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 py-2 text-[12px] text-[var(--text-secondary)]">
                    {tunnel.diagnostic}
                  </p>
                )}

                <div className="flex flex-wrap items-center gap-2">
                  {isCFQuick && tunnel?.running ? (
                    <>
                      <button
                        type="button"
                        disabled={tunnelPending || !desktopApi.isNativeShell()}
                        onClick={() => void controlTunnel('regenerate', 'cloudflare')}
                        className="flex h-9 items-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] px-4 text-[13px] font-medium text-white disabled:opacity-50"
                      >
                        <RefreshCw size={14} className={tunnelPending ? 'animate-spin' : ''} />
                        {tunnelPending ? '正在生成…' : '重新生成临时地址'}
                      </button>
                      <button
                        type="button"
                        disabled={tunnelPending || !desktopApi.isNativeShell()}
                        onClick={() => void controlTunnel('stop', 'cloudflare')}
                        className="h-9 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3.5 text-[13px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)] disabled:opacity-50"
                      >
                        停止隧道
                      </button>
                    </>
                  ) : (
                    <button
                      type="button"
                      disabled={tunnelPending || !desktopApi.isNativeShell()}
                      onClick={() => void controlTunnel('start', 'cloudflare')}
                      className="flex h-9 items-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] px-4 text-[13px] font-medium text-white disabled:opacity-50"
                    >
                      <Zap size={14} />
                      {tunnelPending ? '正在启动…' : '一键生成 CF 临时公网地址'}
                    </button>
                  )}
                  <button
                    type="button"
                    disabled={tunnelPending || !desktopApi.isNativeShell()}
                    onClick={() => void controlTunnel('status')}
                    className="flex h-9 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)] disabled:opacity-50"
                  >
                    <RefreshCw size={13} />
                    刷新状态
                  </button>
                </div>
              </section>

              {/* 次卡片：其他公网访问方式 */}
              <section className="space-y-4 rounded-[12px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h2 className="text-[14px] font-semibold text-[var(--text-primary)]">其他公网访问方式</h2>
                  <div className="flex flex-wrap items-center gap-1 text-[12px]">
                    {([
                      { id: 'named' as const, label: 'Cloudflare 固定域名' },
                      ...(isWindows ? [{ id: 'tailscale' as const, label: 'Tailscale Funnel' }] : []),
                      { id: 'frp' as const, label: '自定义 FRP' },
                      { id: 'custom' as const, label: '手动反代域名' },
                    ]).map((tab) => (
                      <button
                        key={tab.id}
                        type="button"
                        onClick={() => setOtherTab(tab.id)}
                        className={`rounded-[7px] px-2.5 py-1 ${
                          otherTab === tab.id
                            ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                            : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                        }`}
                      >
                        {tab.label}
                      </button>
                    ))}
                  </div>
                </div>

                {otherTab === 'named' && (
                  <div className="space-y-3 text-[12px]">
                    <p className="text-[var(--text-secondary)]">
                      绑定自己在 Cloudflare Zero Trust 创建的 Named Tunnel，重启后域名保持不变。
                    </p>
                    <div className="grid gap-3 sm:grid-cols-2">
                      <label className="flex flex-col gap-1 text-[var(--text-secondary)]">
                        固定公网 HTTPS 域名
                        <input
                          type="text"
                          value={namedURL}
                          onChange={(e) => setNamedURL(e.target.value)}
                          placeholder="https://mcp.example.com"
                          className="h-9 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] text-[var(--text-primary)] outline-none"
                        />
                      </label>
                      <label className="flex flex-col gap-1 text-[var(--text-secondary)]">
                        Cloudflare Tunnel Token
                        <input
                          type="password"
                          value={namedToken}
                          onChange={(e) => setNamedToken(e.target.value)}
                          placeholder="粘贴 Tunnel Token"
                          className="h-9 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] text-[var(--text-primary)] outline-none"
                        />
                      </label>
                    </div>
                    <div className="flex items-center gap-2">
                      <button
                        type="button"
                        disabled={tunnelPending || !desktopApi.isNativeShell() || !namedURL.trim() || !namedToken.trim()}
                        onClick={() => void saveNamedTunnel()}
                        className="h-8 rounded-[8px] bg-[var(--accent-action)] px-3.5 text-[12px] font-medium text-white disabled:opacity-45"
                      >
                        保存并启动固定隧道
                      </button>
                      {tunnel?.provider === 'cloudflare' && tunnel?.mode === 'named' && tunnel?.running && (
                        <button
                          type="button"
                          disabled={tunnelPending}
                          onClick={() => void controlTunnel('stop', 'cloudflare')}
                          className="h-8 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                        >
                          停止隧道
                        </button>
                      )}
                    </div>
                  </div>
                )}

                {otherTab === 'tailscale' && isWindows && (
                  <div className="space-y-3 text-[12px]">
                    <p className="text-[var(--text-secondary)]">
                      需本机已登录 Tailscale 并在后台开启 Funnel，启用后会映射到固定 *.ts.net 公网域名。
                    </p>
                    <div className="flex items-center gap-2">
                      {tunnel?.provider === 'tailscale' && tunnel?.running ? (
                        <button
                          type="button"
                          disabled={tunnelPending || !desktopApi.isNativeShell()}
                          onClick={() => void controlTunnel('stop', 'tailscale')}
                          className="h-8 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3.5 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                        >
                          停止 Tailscale Funnel
                        </button>
                      ) : (
                        <button
                          type="button"
                          disabled={tunnelPending || !desktopApi.isNativeShell()}
                          onClick={() => void controlTunnel('start', 'tailscale')}
                          className="h-8 rounded-[8px] bg-[var(--accent-action)] px-3.5 text-[12px] font-medium text-white disabled:opacity-45"
                        >
                          启用 Tailscale Funnel
                        </button>
                      )}
                    </div>
                  </div>
                )}

                {otherTab === 'frp' && (
                  <div className="space-y-3 text-[12px]">
                    <p className="text-[var(--text-secondary)]">连接自有公网 frps 服务，将本机端口映射至你的 HTTPS 域名。</p>
                    <fieldset disabled={tunnelPending || (tunnel?.provider === 'frp' && tunnel?.running)} className="grid grid-cols-2 gap-3">
                      {([
                        ['server_host', 'frps 地址'],
                        ['server_port', 'frps 控制端口'],
                        ['public_url', '公网 HTTPS 地址（含路径前缀）'],
                        ['token_file', '认证令牌文件（可选）'],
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
                            className="h-9 min-w-0 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] text-[var(--text-primary)] outline-none"
                          />
                        </label>
                      ))}
                    </fieldset>
                    <div className="flex items-center gap-2">
                      {tunnel?.provider === 'frp' && tunnel?.running ? (
                        <button
                          type="button"
                          disabled={tunnelPending}
                          onClick={() => void controlTunnel('stop', 'frp')}
                          className="h-8 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3.5 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                        >
                          停止 FRP 隧道
                        </button>
                      ) : (
                        <button
                          type="button"
                          disabled={tunnelPending || !desktopApi.isNativeShell()}
                          onClick={() => void controlTunnel('start', 'frp')}
                          className="h-8 rounded-[8px] bg-[var(--accent-action)] px-3.5 text-[12px] font-medium text-white disabled:opacity-45"
                        >
                          启动 FRP 隧道
                        </button>
                      )}
                    </div>
                  </div>
                )}

                {otherTab === 'custom' && (
                  <div className="space-y-3 text-[12px]">
                    <p className="text-[12px] text-[var(--text-secondary)]">
                      如果你已通过 Nginx / Caddy / 路由器自行反向代理到 <code className="font-mono">{localOrigin}</code>，在此填写公网地址即可用于云端 AI 指引复制。
                    </p>
                    <div className="flex items-center gap-2">
                      <input
                        type="text"
                        value={customPublicBase}
                        onChange={(e) => saveCustomPublicBase(e.target.value)}
                        placeholder="https://mcp.your-domain.com"
                        className="h-9 flex-1 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] text-[var(--text-primary)] outline-none"
                      />
                      {customPublicBase && (
                        <button
                          type="button"
                          onClick={() => saveCustomPublicBase('')}
                          className="h-9 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[12px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
                        >
                          清除
                        </button>
                      )}
                    </div>
                  </div>
                )}
              </section>
            </>
          )}

          {client === 'oauth' && (
            <>
              <div className="border-b border-[var(--border-subtle)] pb-4">
                <h1 className="text-[20px] font-semibold text-[var(--text-primary)]">OAuth 授权与配对</h1>
                <p className="mt-1 text-[13px] text-[var(--text-secondary)]">
                  为 ChatGPT / Claude / Gemini 等云端 AI 生成 120 秒一次性配对码，并管理已绑定的授权会话。
                </p>
              </div>

              <div className="grid gap-4 md:grid-cols-2">
                <section className="space-y-3 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-4">
                  <div className="flex items-center justify-between">
                    <span className="flex items-center gap-1.5 text-[13px] font-semibold text-[var(--text-primary)]">
                      <KeyRound size={15} className="text-[var(--accent-action)]" />
                      一次性配对码（120 秒有效）
                    </span>
                    <select
                      value={pairingScope}
                      onChange={(e) => setPairingScope(e.target.value as 'mcp:write' | 'mcp:read')}
                      className="rounded-[6px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-2 py-1 text-[12px] outline-none"
                    >
                      <option value="mcp:write">读写 (mcp:write)</option>
                      <option value="mcp:read">只读 (mcp:read)</option>
                    </select>
                  </div>
                  <p className="text-[12px] text-[var(--text-secondary)]">
                    浏览器弹出 ACTOVO OAuth 授权页时，粘贴下方生成的一次性配对码即可完成绑定。
                  </p>

                  {pairing ? (
                    <div className="flex items-center justify-between rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3.5 py-3">
                      <div>
                        <div className="font-mono text-[20px] font-semibold tracking-widest text-[var(--text-primary)]">
                          {pairing.code}
                        </div>
                        <div className="mt-0.5 text-[11px] text-[var(--text-secondary)]">
                          剩余 {remainingSec}s · {pairing.scope}
                        </div>
                      </div>
                      <button
                        type="button"
                        onClick={() => void copy('pairing', pairing.code)}
                        className="flex h-8 items-center gap-1 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[12px] hover:bg-[var(--bg-hover)]"
                      >
                        {copiedField === 'pairing' ? <Check size={13} /> : <Copy size={13} />}
                        {copiedField === 'pairing' ? '已复制' : '复制'}
                      </button>
                    </div>
                  ) : null}

                  <button
                    type="button"
                    onClick={() => void generatePairingCode()}
                    className="flex h-9 w-full items-center justify-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] text-[13px] font-medium text-white"
                  >
                    <KeyRound size={14} />
                    {pairing ? '重新生成配对码' : '生成新配对码'}
                  </button>
                </section>

                <section className="space-y-3 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-4">
                  <div className="flex items-center justify-between">
                    <span className="text-[13px] font-semibold text-[var(--text-primary)]">
                      已授权 OAuth 会话（{sessions.length}）
                    </span>
                    <div className="flex items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() => void loadSessions()}
                        aria-label="刷新会话"
                        className="rounded p-1 text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
                      >
                        <RefreshCw size={13} className={loadingSessions ? 'animate-spin' : ''} />
                      </button>
                      {sessions.length > 0 && (
                        <button
                          type="button"
                          onClick={() => void revokeSession()}
                          className="flex items-center gap-1 rounded-[6px] px-2 py-1 text-[11px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                        >
                          <ShieldOff size={12} />
                          全部吊销
                        </button>
                      )}
                    </div>
                  </div>
                  {sessions.length === 0 ? (
                    <div className="rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-4 py-8 text-center text-[12px] text-[var(--text-secondary)]">
                      暂无已授权会话
                    </div>
                  ) : (
                    <div className="space-y-2">
                      {sessions.map((s) => (
                        <div
                          key={s.grant_id}
                          className="flex items-center justify-between gap-2 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 py-2 text-[12px]"
                        >
                          <div className="min-w-0">
                            <div className="truncate font-medium text-[var(--text-primary)]">{s.client_name || s.client_id}</div>
                            <div className="truncate text-[11px] text-[var(--text-secondary)]">
                              {s.redirect_host || s.resource} · {s.scope === 'mcp:read' ? '只读' : '读写'}
                            </div>
                          </div>
                          <button
                            type="button"
                            onClick={() => void revokeSession(s.grant_id)}
                            aria-label={`吊销 ${s.client_name || s.client_id}`}
                            className="shrink-0 rounded p-1 text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--status-warn)]"
                          >
                            <Trash2 size={13} />
                          </button>
                        </div>
                      ))}
                    </div>
                  )}
                </section>
              </div>
            </>
          )}

          {client !== 'public-access' && client !== 'oauth' && (
            <>
              <div className="border-b border-[var(--border-subtle)] pb-4">
                <h1 className="text-[20px] font-semibold text-[var(--text-primary)]">{currentMeta?.label}</h1>
                {currentMeta?.hint && <p className="mt-1 text-[13px] text-[var(--text-secondary)]">{currentMeta.hint}</p>}
              </div>

              {isWebClient && (
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] px-4 py-3 text-[12px]">
                  {activePublicOrigin ? (
                    <>
                      <span className="inline-flex items-center gap-2 text-[var(--text-primary)]">
                        <span className="h-2 w-2 rounded-full bg-[var(--status-ok)]" />
                        当前使用公网地址：<code className="font-mono">{activePublicOrigin}</code>
                      </span>
                      <button
                        type="button"
                        onClick={() => setClient('public-access')}
                        className="text-[var(--accent-action)] hover:underline"
                      >
                        管理公网设置
                      </button>
                    </>
                  ) : (
                    <>
                      <span className="text-[var(--status-warn)]">
                        云端 AI 无法访问本机 127.0.0.1，请先配置公网 HTTPS 地址。
                      </span>
                      <button
                        type="button"
                        onClick={() => setClient('public-access')}
                        className="flex h-7 items-center gap-1 rounded-[7px] bg-[var(--accent-action)] px-3 text-[12px] font-medium text-white"
                      >
                        前往一键生成 CF 临时公网地址
                        <ArrowRight size={13} />
                      </button>
                    </>
                  )}
                </div>
              )}

              {renderEndpointCards(endpointRW, endpointRO)}

              <section className="space-y-2">
                <div className="flex items-center justify-between">
                  <span className="text-[13px] font-medium text-[var(--text-primary)]">接入指引与配置片段</span>
                  <button
                    type="button"
                    onClick={() => void copy('snippet', snippet)}
                    className="flex h-7 items-center gap-1 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[12px] hover:bg-[var(--bg-hover)]"
                  >
                    {copiedField === 'snippet' ? <Check size={13} /> : <Copy size={13} />}
                    {copiedField === 'snippet' ? '已复制' : '复制内容'}
                  </button>
                </div>
                <pre className="overflow-x-auto whitespace-pre-wrap rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-4 font-mono text-[12px] leading-relaxed text-[var(--text-primary)]">
                  {snippet}
                </pre>
              </section>

              {isWebClient && (
                <div className="flex justify-end">
                  <button
                    type="button"
                    onClick={() => setClient('oauth')}
                    className="flex h-8 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                  >
                    <KeyRound size={13} />
                    前往生成 120 秒 OAuth 配对码
                    <ArrowRight size={13} />
                  </button>
                </div>
              )}
            </>
          )}
        </div>
      </main>
    </div>
  );
}
