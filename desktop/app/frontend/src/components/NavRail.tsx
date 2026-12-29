import { Blocks, History, KanbanSquare, MessageSquareText, Network, Plug, Settings } from 'lucide-react';
import { BrandIcon } from './BrandIcon';
import { useAppStore } from '../store/useAppStore';
import type { PrimaryRoute } from '../types/actovo';

const PRIMARY_ITEMS: Array<{ id: PrimaryRoute; label: string; icon: typeof MessageSquareText }> = [
  { id: 'tasks', label: '任务', icon: MessageSquareText },
  { id: 'kanban', label: 'Worktree 看板与隔离区', icon: KanbanSquare },
  { id: 'undo', label: '撤销历史', icon: History },
  { id: 'extensions', label: '扩展', icon: Blocks },
  { id: 'devices', label: '设备互联与 Recall', icon: Network },
  { id: 'connect', label: 'MCP 接入', icon: Plug },
];

export function NavRail() {
  const primary = useAppStore((s) => s.primary);
  const navigate = useAppStore((s) => s.navigate);

  const renderItem = (id: PrimaryRoute, label: string, Icon: typeof MessageSquareText) => {
    const active = primary === id;
    return (
      <button
        key={id}
        type="button"
        onClick={() => navigate(id)}
        title={label}
        aria-label={label}
        aria-current={active ? 'page' : undefined}
        className={`relative flex h-10 w-10 items-center justify-center rounded-[8px] transition-colors wails-no-drag ${
          active
            ? 'bg-[var(--bg-selected)] text-[var(--text-primary)]'
            : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
        }`}
      >
        {active && (
          <span
            className="absolute left-0 top-2.5 bottom-2.5 w-[2.5px] rounded-r bg-[var(--accent-action)]"
            aria-hidden="true"
          />
        )}
        <Icon size={19} strokeWidth={1.75} />
      </button>
    );
  };

  return (
    <nav
      aria-label="主导航"
      className="flex h-full w-[56px] shrink-0 flex-col items-center justify-between border-r border-[var(--border-subtle)] bg-[var(--bg-rail)] py-3"
    >
      <div className="flex flex-col items-center gap-1.5">
        <div
          className="mb-3 flex h-10 w-10 items-center justify-center text-[var(--text-primary)]"
          title="ACTOVO"
        >
          <BrandIcon size={24} />
        </div>
        {PRIMARY_ITEMS.map((item) => renderItem(item.id, item.label, item.icon))}
      </div>

      <div className="flex flex-col items-center">
        {renderItem('settings', '设置', Settings)}
      </div>
    </nav>
  );
}
