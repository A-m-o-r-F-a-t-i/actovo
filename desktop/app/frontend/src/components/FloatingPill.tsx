import { useEffect, useState } from 'react';
import { ExternalLink, Lock, Radio, ShieldCheck, ShieldOff, X } from 'lucide-react';
import { desktopApi } from '../api/client';

interface FloatingPillProps {
  pendingApprovals: number;
  coreReachable: boolean;
  standalone: boolean;
}

interface ActiveCall {
  tool_name: string;
  started_at: string;
}

/**
 * 桌面轻量悬浮状态胶囊：
 * 展示隧道与待审批状态，向本机管理面提交全局只读急停。
 */
export function FloatingPill({ pendingApprovals, coreReachable, standalone }: FloatingPillProps) {
  const [tunnelOnline, setTunnelOnline] = useState(false);
  const [activeCall, setActiveCall] = useState<ActiveCall>();
  const [observedAt, setObservedAt] = useState(Date.now);
  const [readOnly, setReadOnly] = useState<boolean | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!desktopApi.isNativeShell() || !coreReachable) return;
    let disposed = false;
    let timer: number | undefined;
    const refreshTunnel = async () => {
      let ready = false;
      try {
        ready = (await desktopApi.controlTunnel('status')).ready;
      } catch {
        // 隧道状态暂不可用时保留本机连接指示。
      }
      if (!disposed) {
        setTunnelOnline(ready);
        timer = window.setTimeout(() => void refreshTunnel(), 5000);
      }
    };
    void refreshTunnel();
    return () => {
      disposed = true;
      window.clearTimeout(timer);
      setTunnelOnline(false);
    };
  }, [coreReachable]);

  useEffect(() => {
    if (!desktopApi.isNativeShell() || !coreReachable || busy) return;
    let disposed = false;
    let timer: number | undefined;
    const refresh = async () => {
      const [mode, calls] = await Promise.allSettled([
        desktopApi.coreRequest('GET', '/api/v1/runtime/read-only').then((res) => res.ok ? JSON.parse(res.body) as { read_only: boolean } : null),
        desktopApi.coreRequest('GET', '/internal/runtime/calls?status=running&limit=1').then((res) => res.ok ? JSON.parse(res.body) as { calls: ActiveCall[] } : null),
      ]);
      if (disposed) return;
      setReadOnly(mode.status === 'fulfilled' ? mode.value?.read_only ?? null : null);
      setActiveCall(calls.status === 'fulfilled' ? calls.value?.calls?.[0] : undefined);
      setObservedAt(Date.now());
      timer = window.setTimeout(() => void refresh(), 2000);
    };
    void refresh();
    return () => {
      disposed = true;
      window.clearTimeout(timer);
    };
  }, [busy, coreReachable]);

  const toggleReadOnly = async () => {
    if (busy || readOnly === null || !coreReachable) return;
    setBusy(true);
    setError('');
    const next = !readOnly;
    try {
      const res = await desktopApi.coreRequest('POST', '/api/v1/runtime/read-only', { read_only: next });
      if (!res.ok) throw new Error(res.body);
      setReadOnly((JSON.parse(res.body) as { read_only: boolean }).read_only);
    } catch {
      setError('急停状态切换失败，请重试。');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className={`z-40 flex items-center gap-2.5 rounded-full border border-[var(--border-subtle)] bg-[var(--bg-sidebar)]/95 px-3.5 py-1.5 text-[12px] shadow-lg backdrop-blur ${standalone ? 'mx-2 mt-2 h-10 text-[var(--text-primary)] wails-drag' : 'fixed bottom-3 right-5'}`}>
      <span className="flex shrink-0 items-center gap-1.5 text-[var(--text-secondary)]">
        <Radio size={13} className={tunnelOnline ? 'text-emerald-400' : 'text-[var(--text-secondary)]'} />
        {tunnelOnline ? '隧道在线' : coreReachable ? '本机就绪' : '本机离线'}
      </span>
      {coreReachable && (
        <span className="min-w-0 truncate text-[var(--text-secondary)]" title={activeCall?.tool_name}>
          {activeCall ? `${activeCall.tool_name} · ${Math.max(0, Math.floor((observedAt - Date.parse(activeCall.started_at)) / 1000))}s` : '空闲'}
        </span>
      )}

      {pendingApprovals > 0 && (
        <span className="rounded-full bg-amber-500/20 px-2 py-0.5 text-[11px] font-medium text-amber-300">
          待审批 {pendingApprovals}
        </span>
      )}

      <button
        type="button"
        onClick={() => void toggleReadOnly()}
        disabled={busy || readOnly === null || !coreReachable}
        title="一键切换全局只读急停模式"
        className={`flex shrink-0 items-center gap-1 rounded-full px-2.5 py-0.5 text-[11px] font-medium transition-colors wails-no-drag ${
          readOnly
            ? 'bg-red-500/20 text-red-300 hover:bg-red-500/30'
            : 'bg-[var(--bg-subtle)] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]'
        }`}
      >
        {readOnly ? <ShieldOff size={12} /> : <ShieldCheck size={12} />}
        {readOnly ? '只读急停中' : '紧急切只读'}
        {readOnly && <Lock size={11} />}
      </button>
      {desktopApi.isNativeShell() && (
        <button
          type="button"
          title={standalone ? '打开工作台' : '打开置顶状态窗'}
          aria-label={standalone ? '打开工作台' : '打开置顶状态窗'}
          className="shrink-0 rounded p-1 hover:bg-[var(--bg-hover)] wails-no-drag"
          onClick={() => void desktopApi.openCompanionWindow().then(() => setError(''), () => setError('无法打开窗口。'))}
        >
          <ExternalLink size={13} />
        </button>
      )}
      {standalone && (
        <button type="button" aria-label="关闭状态窗" className="ml-auto shrink-0 rounded p-1 hover:bg-[var(--bg-hover)] wails-no-drag" onClick={desktopApi.close}>
          <X size={13} />
        </button>
      )}
      {error && <span role="alert" title={error} className="truncate text-red-300">{error}</span>}
    </div>
  );
}
