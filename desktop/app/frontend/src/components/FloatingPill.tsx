import { useEffect, useState } from 'react';
import { Lock, Radio, ShieldCheck, ShieldOff } from 'lucide-react';
import { desktopApi } from '../api/client';

interface FloatingPillProps {
  pendingApprovals: number;
  coreReachable: boolean;
}

/**
 * 桌面轻量悬浮状态胶囊：
 * 展示隧道与待审批状态，向本机管理面提交全局只读急停。
 */
export function FloatingPill({ pendingApprovals, coreReachable }: FloatingPillProps) {
  const [tunnelOnline, setTunnelOnline] = useState(false);
  const [readOnly, setReadOnly] = useState<boolean | null>(null);
  const [loadingReadOnly, setLoadingReadOnly] = useState(true);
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
    if (!desktopApi.isNativeShell() || !coreReachable) return;
    let disposed = false;
    void desktopApi.coreRequest('GET', '/api/v1/runtime/read-only').then((res) => {
      if (!res.ok) throw new Error(res.body);
      if (!disposed) setReadOnly((JSON.parse(res.body) as { read_only: boolean }).read_only);
    }).catch(() => {
      if (!disposed) setError('无法读取急停状态。');
    }).finally(() => {
      if (!disposed) setLoadingReadOnly(false);
    });
    return () => {
      disposed = true;
      setReadOnly(null);
      setLoadingReadOnly(true);
      setError('');
    };
  }, [coreReachable]);

  const toggleReadOnly = async () => {
    if (busy || loadingReadOnly || !coreReachable) return;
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
    <div className="fixed bottom-3 right-5 z-40 flex items-center gap-2.5 rounded-full border border-[var(--border-subtle)] bg-[var(--bg-sidebar)]/95 px-3.5 py-1.5 text-[12px] shadow-lg backdrop-blur">
      <span className="flex items-center gap-1.5 text-[var(--text-secondary)]">
        <Radio size={13} className={tunnelOnline ? 'text-emerald-400' : 'text-[var(--text-secondary)]'} />
        {tunnelOnline ? '隧道在线' : coreReachable ? '本机就绪' : '本机离线'}
      </span>

      {pendingApprovals > 0 && (
        <span className="rounded-full bg-amber-500/20 px-2 py-0.5 text-[11px] font-medium text-amber-300">
          待审批 {pendingApprovals}
        </span>
      )}

      <button
        type="button"
        onClick={() => void toggleReadOnly()}
        disabled={busy || loadingReadOnly || !coreReachable}
        title="一键切换全局只读急停模式"
        className={`flex items-center gap-1 rounded-full px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
          readOnly
            ? 'bg-red-500/20 text-red-300 hover:bg-red-500/30'
            : 'bg-[var(--bg-subtle)] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]'
        }`}
      >
        {readOnly ? <ShieldOff size={12} /> : <ShieldCheck size={12} />}
        {readOnly ? '只读急停中' : '紧急切只读'}
        {readOnly && <Lock size={11} />}
      </button>
      {error && <span role="alert" className="text-red-300">{error}</span>}
    </div>
  );
}
