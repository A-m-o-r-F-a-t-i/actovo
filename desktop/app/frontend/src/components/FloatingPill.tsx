import { useEffect, useState } from 'react';
import { Lock, Radio, ShieldCheck, ShieldOff } from 'lucide-react';
import { desktopApi } from '../api/client';

interface FloatingPillProps {
  pendingApprovals: number;
  tunnelOnline: boolean;
  activeToolName?: string;
}

/**
 * 桌面轻量悬浮状态胶囊：
 * 展示实时运行状态、待审批角标、隧道在线指示，并提供 0.1 秒一键全局只读急停开关。
 */
export function FloatingPill({ pendingApprovals, tunnelOnline, activeToolName }: FloatingPillProps) {
  const [readOnly, setReadOnly] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    void desktopApi.coreRequest('GET', '/api/v1/runtime/read-only').then((res) => {
      if (!res.ok) return;
      try {
        const parsed = JSON.parse(res.body) as { read_only?: boolean };
        setReadOnly(Boolean(parsed.read_only));
      } catch {
        // 忽略预览模式解析错误
      }
    });
  }, []);

  const toggleReadOnly = async () => {
    if (busy) return;
    setBusy(true);
    const next = !readOnly;
    setReadOnly(next);
    try {
      const res = await desktopApi.coreRequest('POST', '/api/v1/runtime/read-only', JSON.stringify({ read_only: next }));
      if (res.ok) {
        const parsed = JSON.parse(res.body) as { read_only?: boolean };
        setReadOnly(Boolean(parsed.read_only));
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="fixed bottom-3 right-5 z-40 flex items-center gap-2.5 rounded-full border border-[var(--border-subtle)] bg-[var(--bg-sidebar)]/95 px-3.5 py-1.5 text-[12px] shadow-lg backdrop-blur">
      <span className="flex items-center gap-1.5 text-[var(--text-secondary)]">
        <Radio size={13} className={tunnelOnline ? 'text-emerald-400' : 'text-[var(--text-secondary)]'} />
        {activeToolName ? `执行中: ${activeToolName}` : tunnelOnline ? '隧道在线' : '本机就绪'}
      </span>

      {pendingApprovals > 0 && (
        <span className="rounded-full bg-amber-500/20 px-2 py-0.5 text-[11px] font-medium text-amber-300">
          待审批 {pendingApprovals}
        </span>
      )}

      <button
        type="button"
        onClick={() => void toggleReadOnly()}
        disabled={busy}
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
    </div>
  );
}
