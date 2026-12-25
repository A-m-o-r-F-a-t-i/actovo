import { useState } from 'react';
import {
  ChevronDown,
  ChevronRight,
  FileDiff,
  FileText,
  ListChecks,
  ShieldAlert,
  Terminal,
  Wrench,
} from 'lucide-react';
import { BrandIcon } from './BrandIcon';
import type { ExecutionGroupItem, TimelineEventItem } from '../types/actovo';

interface ExecutionGroupCardProps {
  group: ExecutionGroupItem;
  compact: boolean;
  onSelectEvent: (event: TimelineEventItem) => void;
}

const GROUP_STATUS_LABEL = {
  running: '进行中',
  done: '已完成',
  failed: '失败',
  waiting: '待审批',
} as const;

function eventIcon(kind: TimelineEventItem['kind']) {
  switch (kind) {
    case 'file_mutation':
      return FileDiff;
    case 'command':
      return Terminal;
    case 'plan':
      return ListChecks;
    case 'approval':
      return ShieldAlert;
    case 'note':
      return FileText;
    default:
      return Wrench;
  }
}

export function ExecutionGroupCard({ group, compact, onSelectEvent }: ExecutionGroupCardProps) {
  const [expanded, setExpanded] = useState(false);
  const statsParts = [
    `${group.eventCount} 个事件`,
    `${group.toolCount} 次工具`,
    ...(group.planProgress ? [`计划 ${group.planProgress}`] : []),
  ];

  const statusTone =
    group.status === 'failed'
      ? 'text-[var(--status-error)]'
      : group.status === 'waiting'
        ? 'text-[var(--status-warn)]'
        : group.status === 'running'
          ? 'text-[var(--accent-action)]'
          : 'text-[var(--text-secondary)]';

  return (
    <div className={compact ? 'mb-2' : 'mb-3'}>
      <div className="flex items-start gap-2.5">
        <div
          className="mt-1 flex h-6 w-6 shrink-0 items-center justify-center rounded-[6px] bg-[var(--bg-subtle)] text-[var(--text-primary)]"
          aria-hidden="true"
        >
          <BrandIcon size={15} />
        </div>

        <div className="min-w-0 flex-1">
          <button
            type="button"
            aria-expanded={expanded}
            onClick={() => setExpanded((v) => !v)}
            className={`w-full rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] text-left transition-colors hover:bg-[var(--bg-hover)] ${
              compact ? 'min-h-[52px] px-2.5 py-1.5' : 'min-h-[60px] px-3 py-2'
            }`}
          >
            <div className="flex items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-1.5 text-[12px]">
                <span className="font-semibold text-[var(--text-primary)]">ACTOVO</span>
                <span className="text-[var(--text-disabled)]">·</span>
                <span className="truncate text-[var(--text-secondary)]">{group.timeRange}</span>
              </div>
              <div className="flex shrink-0 items-center gap-1.5 text-[12px]">
                <span className={statusTone}>{GROUP_STATUS_LABEL[group.status]}</span>
                {expanded ? (
                  <ChevronDown size={14} className="text-[var(--text-secondary)]" />
                ) : (
                  <ChevronRight size={14} className="text-[var(--text-secondary)]" />
                )}
              </div>
            </div>
            <div
              className={`mt-0.5 text-[13px] text-[var(--text-primary)] ${
                compact ? 'truncate' : 'line-clamp-2'
              }`}
            >
              {group.summary}
            </div>
            <div className="mt-0.5 truncate text-[12px] text-[var(--text-secondary)]">
              {statsParts.join(' · ')}
            </div>
          </button>

          {expanded && (
            <div className="mt-1 divide-y divide-[var(--border-subtle)] rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-content)]">
              {group.events.map((evt) => {
                const Icon = eventIcon(evt.kind);
                return (
                  <button
                    key={evt.id}
                    type="button"
                    onClick={() => onSelectEvent(evt)}
                    className="flex min-h-[38px] w-full items-center gap-2.5 px-3 py-1.5 text-left text-[13px] transition-colors hover:bg-[var(--bg-hover)]"
                  >
                    <Icon
                      size={14}
                      strokeWidth={1.75}
                      className={
                        evt.status === 'failed'
                          ? 'shrink-0 text-[var(--status-error)]'
                          : 'shrink-0 text-[var(--text-secondary)]'
                      }
                    />
                    <span className="min-w-0 flex-1 truncate text-[var(--text-primary)]">
                      {evt.title}
                      {evt.isContinuationChain && evt.pageRange && (
                        <span className="ml-2 text-[12px] text-[var(--text-secondary)]">
                          {evt.pageRange} · {evt.pageCount ?? 1} 页
                        </span>
                      )}
                    </span>
                    {evt.duration && (
                      <span className="shrink-0 text-[12px] text-[var(--text-secondary)]">
                        {evt.duration}
                      </span>
                    )}
                    <span className="shrink-0 text-[11px] text-[var(--text-disabled)]">
                      {evt.timestamp}
                    </span>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
