import { useEffect, useState } from 'react';
import { AlertTriangle, Check, ShieldAlert, X } from 'lucide-react';
import type { ApprovalRequest } from '../types/actovo';

interface ApprovalOverlayProps {
  queue: ApprovalRequest[];
  onDecision: (requestId: string, decision: 'allow_once' | 'allow_dir' | 'deny', reason?: string) => void;
}

const ANTI_MISCLICK_MS = 350;

/**
 * FIFO 审批队列卡片：
 * - 始终锁定队首审批请求，避免并发弹窗覆盖；
 * - 每次展示新卡片强制 350ms 冷却锁，防止误触批准；
 * - 高危（destructive）操作隐藏「本会话允许同目录」按钮。
 */
export function ApprovalOverlay({ queue, onDecision }: ApprovalOverlayProps) {
  const current = queue[0] ?? null;
  const [cooldownReady, setCooldownReady] = useState(false);
  const [denyReason, setDenyReason] = useState('');

  useEffect(() => {
    if (!current) return;
    setCooldownReady(false);
    setDenyReason('');
    const timer = window.setTimeout(() => setCooldownReady(true), ANTI_MISCLICK_MS);
    return () => window.clearTimeout(timer);
  }, [current?.requestId]);

  if (!current) return null;

  const isDestructive = current.riskLevel === 'destructive';
  const riskBadge = isDestructive
    ? 'bg-red-500/15 text-red-400 border-red-500/30'
    : current.riskLevel === 'write'
      ? 'bg-amber-500/15 text-amber-400 border-amber-500/30'
      : 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30';

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="操作审批请求"
      className="fixed bottom-16 right-5 z-50 w-[440px] rounded-[12px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-4 shadow-2xl"
    >
      <div className="mb-3 flex items-center justify-between">
        <div className="flex items-center gap-2">
          {isDestructive ? (
            <ShieldAlert size={16} className="text-red-400" />
          ) : (
            <AlertTriangle size={16} className="text-amber-400" />
          )}
          <span className="text-[13px] font-semibold text-[var(--text-primary)]">
            {current.toolName}
          </span>
          <span className={`rounded border px-1.5 py-0.5 text-[11px] font-medium ${riskBadge}`}>
            {isDestructive ? '高危操作' : current.riskLevel === 'write' ? '写入操作' : '只读操作'}
          </span>
        </div>
        {queue.length > 1 && (
          <span className="rounded bg-[var(--bg-subtle)] px-2 py-0.5 text-[11px] text-[var(--text-secondary)]">
            队列 1 / {queue.length}
          </span>
        )}
      </div>

      <p className="mb-2 text-[13px] text-[var(--text-primary)]">{current.summary}</p>
      <pre className="mb-3 max-h-28 overflow-auto rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] p-2.5 font-mono text-[12px] text-[var(--text-secondary)]">
        {current.commandOrPath}
      </pre>

      {current.diffPreview && (
        <pre className="mb-3 max-h-32 overflow-auto rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] p-2.5 font-mono text-[11px] text-[var(--text-secondary)]">
          {current.diffPreview}
        </pre>
      )}

      <input
        type="text"
        value={denyReason}
        onChange={(e) => setDenyReason(e.target.value)}
        placeholder="拒绝原因（可选）"
        className="mb-3 h-8 w-full rounded-[7px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-2.5 text-[12px] text-[var(--text-primary)] outline-none"
      />

      <div className="flex items-center justify-end gap-2">
        <button
          type="button"
          onClick={() => onDecision(current.requestId, 'deny', denyReason.trim() || undefined)}
          className="flex h-8 items-center gap-1 rounded-[7px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
        >
          <X size={13} />
          拒绝
        </button>

        {!isDestructive && (
          <button
            type="button"
            disabled={!cooldownReady}
            onClick={() => onDecision(current.requestId, 'allow_dir')}
            className="flex h-8 items-center gap-1 rounded-[7px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)] disabled:cursor-not-allowed disabled:opacity-45"
          >
            本会话允许同目录
          </button>
        )}

        <button
          type="button"
          disabled={!cooldownReady}
          onClick={() => onDecision(current.requestId, 'allow_once')}
          className="flex h-8 items-center gap-1 rounded-[7px] bg-[var(--accent-action)] px-3 text-[12px] font-medium text-white hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-45"
        >
          <Check size={13} />
          {cooldownReady ? '仅本次允许' : '请确认...'}
        </button>
      </div>
    </div>
  );
}
