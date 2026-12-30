import { useEffect, useState } from 'react';
import { ExternalLink, Radio, X } from 'lucide-react';
import { desktopApi } from '../api/client';
import { EmergencyReadOnly } from './EmergencyReadOnly';

interface StatusToolbarProps {
  pendingApprovals: number;
  coreReachable: boolean;
}

interface ActiveCall {
  tool_name: string;
  started_at: string;
}

export function StatusToolbar({ pendingApprovals, coreReachable }: StatusToolbarProps) {
  const [tunnelOnline, setTunnelOnline] = useState(false);
  const [activeCall, setActiveCall] = useState<ActiveCall>();
  const [observedAt, setObservedAt] = useState(Date.now);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!desktopApi.isNativeShell() || !coreReachable) return;
    let disposed = false;
    let timer: number | undefined;
    const refreshTunnel = async () => {
      let ready = false;
      try {
        const status = await desktopApi.controlTunnel('status');
        ready = status.running && status.ready;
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
    if (!desktopApi.isNativeShell() || !coreReachable) return;
    let disposed = false;
    let timer: number | undefined;
    const refresh = async () => {
      const calls = await desktopApi.coreRequest('GET', '/internal/runtime/calls?status=running&limit=1')
        .then((res) => res.ok ? JSON.parse(res.body) as { calls: ActiveCall[] } : null).catch(() => null);
      if (disposed) return;
      setActiveCall(calls?.calls?.[0]);
      setObservedAt(Date.now());
      timer = window.setTimeout(() => void refresh(), 2000);
    };
    void refresh();
    return () => {
      disposed = true;
      window.clearTimeout(timer);
    };
  }, [coreReachable]);

  return (
    <div className="flex h-full items-center gap-3 border-b border-[var(--border-subtle)] bg-[var(--bg-window)] px-3 text-[12px] text-[var(--text-primary)] wails-drag">
      <span className="flex shrink-0 items-center gap-1.5 text-[var(--text-secondary)]">
        <Radio size={13} className={tunnelOnline ? 'text-emerald-400' : 'text-[var(--text-secondary)]'} />
        {tunnelOnline ? '隧道在线' : coreReachable ? '本机就绪' : '本机离线'}
      </span>
      {coreReachable && (
        <span className="min-w-0 flex-1 truncate text-[var(--text-secondary)]" title={activeCall?.tool_name}>
          {activeCall ? `${activeCall.tool_name} · ${Math.max(0, Math.floor((observedAt - Date.parse(activeCall.started_at)) / 1000))}s` : '空闲'}
        </span>
      )}

      {pendingApprovals > 0 && (
        <span className="rounded-full bg-amber-500/20 px-2 py-0.5 text-[11px] font-medium text-amber-300">
          待审批 {pendingApprovals}
        </span>
      )}

      <EmergencyReadOnly coreReachable={coreReachable} />
      {desktopApi.isNativeShell() && (
        <button
          type="button"
          title="打开工作台"
          aria-label="打开工作台"
          className="shrink-0 rounded p-1 hover:bg-[var(--bg-hover)] wails-no-drag"
          onClick={() => void desktopApi.openCompanionWindow().then(() => setError(''), () => setError('无法打开窗口。'))}
        >
          <ExternalLink size={13} />
        </button>
      )}
      <button type="button" aria-label="关闭状态窗" className="ml-auto shrink-0 rounded p-1 hover:bg-[var(--bg-hover)] wails-no-drag" onClick={desktopApi.close}>
        <X size={13} />
      </button>
      {error && <span role="alert" title={error} className="truncate text-red-300">{error}</span>}
    </div>
  );
}
