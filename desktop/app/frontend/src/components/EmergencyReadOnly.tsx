import { useEffect, useState } from 'react';
import { ShieldAlert } from 'lucide-react';
import { desktopApi } from '../api/client';

export function EmergencyReadOnly({ coreReachable }: { coreReachable: boolean }) {
  const [readOnly, setReadOnly] = useState<boolean | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const endpoint = '/api/v1/runtime/read-only';

  useEffect(() => {
    if (!coreReachable) {
      setReadOnly(null);
      setError('');
      return;
    }
    if (busy) return;
    let disposed = false;
    let timer: number | undefined;
    const refresh = async () => {
      const observed = await desktopApi.coreRequest('GET', endpoint).then((res) =>
        res.ok ? (JSON.parse(res.body) as { read_only: boolean }).read_only : null).catch(() => null);
      if (disposed) return;
      setReadOnly(observed ?? null);
      timer = window.setTimeout(() => void refresh(), 2000);
    };
    void refresh();
    return () => {
      disposed = true;
      window.clearTimeout(timer);
    };
  }, [busy, coreReachable]);

  const toggle = async () => {
    if (busy || readOnly === null || !coreReachable) return;
    setBusy(true);
    setError('');
    try {
      const res = await desktopApi.coreRequest('POST', endpoint, { read_only: !readOnly });
      if (!res.ok) throw new Error(res.error || res.body);
      setReadOnly((JSON.parse(res.body) as { read_only: boolean }).read_only);
    } catch {
      setError('急停状态切换失败，请重试。');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1">
      <button
        type="button"
        disabled={busy || readOnly === null || !coreReachable}
        aria-pressed={readOnly === true}
        onClick={() => void toggle()}
        title={readOnly ? '解除全局只读急停' : '停止进行中的写入，并禁止后续写入'}
        className={`flex shrink-0 items-center gap-1 rounded-[7px] px-2 py-1 text-[12px] disabled:opacity-50 wails-no-drag ${
          readOnly ? 'bg-[var(--bg-selected)] text-[var(--text-primary)]' :
            'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
        }`}
      >
        <ShieldAlert size={14} strokeWidth={1.75} />
        {readOnly ? '解除急停' : '只读急停'}
      </button>
      {error && <span role="alert" className="text-[11px] text-[var(--text-secondary)]">{error}</span>}
    </div>
  );
}
