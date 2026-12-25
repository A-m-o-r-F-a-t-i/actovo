import { useState } from 'react';
import { Copy, Check, X } from 'lucide-react';
import { desktopApi } from '../api/client';
import type { TimelineEventItem } from '../types/actovo';

interface CallInspectorProps {
  event: TimelineEventItem | null;
  onClose: () => void;
}

export function CallInspector({ event, onClose }: CallInspectorProps) {
  const [tab, setTab] = useState<'overview' | 'args' | 'output'>('overview');
  const [copied, setCopied] = useState(false);

  if (!event) return null;

  const copyPayload = async (content: string) => {
    const ok = await desktopApi.copyText(content);
    if (ok) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    }
  };

  return (
    <aside
      aria-label="调用详情"
      className="flex h-full w-[380px] shrink-0 flex-col border-l border-[var(--border-subtle)] bg-[var(--bg-sidebar)]"
    >
      <div className="flex h-[54px] items-center justify-between border-b border-[var(--border-subtle)] px-4">
        <div className="min-w-0">
          <div className="truncate text-[14px] font-semibold text-[var(--text-primary)]">
            {event.title}
          </div>
          <div className="text-[11px] text-[var(--text-secondary)]">
            {event.timestamp} {event.duration ? `· ${event.duration}` : ''}
          </div>
        </div>
        <button
          type="button"
          onClick={onClose}
          aria-label="关闭详情"
          className="flex h-7 w-7 items-center justify-center rounded-[6px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
        >
          <X size={15} />
        </button>
      </div>

      <div className="flex gap-1 border-b border-[var(--border-subtle)] px-3 py-2 text-[12px]">
        {(
          [
            ['overview', '概览'],
            ['args', '完整参数'],
            ['output', '结果'],
          ] as const
        ).map(([key, label]) => (
          <button
            key={key}
            type="button"
            onClick={() => setTab(key)}
            className={`rounded-[6px] px-2.5 py-1 ${
              tab === key
                ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
            }`}
          >
            {label}
          </button>
        ))}
      </div>

      <div className="flex-1 overflow-y-auto p-4 text-[13px]">
        {tab === 'overview' && (
          <div className="space-y-3">
            <div>
              <div className="text-[11px] text-[var(--text-secondary)]">类型</div>
              <div className="mt-0.5 text-[var(--text-primary)]">{event.kind}</div>
            </div>
            <div>
              <div className="text-[11px] text-[var(--text-secondary)]">状态</div>
              <div className="mt-0.5 text-[var(--text-primary)]">{event.status}</div>
            </div>
            <div>
              <div className="text-[11px] text-[var(--text-secondary)]">摘要</div>
              <div className="mt-0.5 whitespace-pre-wrap text-[var(--text-primary)]">
                {event.summary}
              </div>
            </div>
          </div>
        )}

        {tab === 'args' && (
          <div>
            <div className="mb-2 flex items-center justify-between">
              <span className="text-[12px] text-[var(--text-secondary)]">调用参数</span>
              <button
                type="button"
                onClick={() => void copyPayload(event.argsPreview ?? '{}')}
                className="flex items-center gap-1 rounded-[6px] px-2 py-1 text-[11px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
              >
                {copied ? <Check size={12} /> : <Copy size={12} />}
                {copied ? '已复制' : '复制'}
              </button>
            </div>
            <pre className="overflow-x-auto rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] p-3 font-mono text-[12px] text-[var(--text-primary)]">
              {event.argsPreview ?? '无参数数据'}
            </pre>
          </div>
        )}

        {tab === 'output' && (
          <pre className="overflow-x-auto rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] p-3 font-mono text-[12px] text-[var(--text-primary)] whitespace-pre-wrap">
            {event.outputPreview ?? '无结果输出'}
          </pre>
        )}
      </div>
    </aside>
  );
}
