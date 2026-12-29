import { useState } from 'react';
import { GitBranch, GitMerge, KanbanSquare, ShieldAlert, Trash2 } from 'lucide-react';
import type { KanbanColumn, KanbanTaskItem, QuarantineToolItem } from '../types/actovo';

const COLUMNS: Array<{ id: KanbanColumn; label: string }> = [
  { id: 'backlog', label: '待排期' },
  { id: 'running', label: '执行中' },
  { id: 'waiting_approval', label: '待审批' },
  { id: 'review_diff', label: 'Diff 审阅' },
  { id: 'done', label: '已完成' },
];

/**
 * 多任务 Git Worktree 协作看板与上游 MCP 隔离审计面板。
 */
export function WorkspaceKanbanView() {
  const [tab, setTab] = useState<'kanban' | 'quarantine'>('kanban');
  const [tasks] = useState<KanbanTaskItem[]>([]);
  const [quarantineItems] = useState<QuarantineToolItem[]>([]);

  return (
    <div className="flex min-w-0 flex-1 flex-col overflow-hidden bg-[var(--bg-content)] p-6">
      <div className="mb-5 flex items-center justify-between border-b border-[var(--border-subtle)] pb-3">
        <div className="flex items-center gap-2">
          <KanbanSquare size={18} />
          <h1 className="text-[18px] font-semibold text-[var(--text-primary)]">Worktree 协作看板与隔离审计</h1>
        </div>
        <div className="flex items-center gap-1 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-0.5 text-[12px]">
          <button
            type="button"
            onClick={() => setTab('kanban')}
            className={`rounded-[6px] px-3 py-1 ${tab === 'kanban' ? 'bg-[var(--bg-selected)] text-[var(--text-primary)]' : 'text-[var(--text-secondary)]'}`}
          >
            Worktree 看板
          </button>
          <button
            type="button"
            onClick={() => setTab('quarantine')}
            className={`flex items-center gap-1 rounded-[6px] px-3 py-1 ${tab === 'quarantine' ? 'bg-[var(--bg-selected)] text-[var(--text-primary)]' : 'text-[var(--text-secondary)]'}`}
          >
            <ShieldAlert size={13} />
            MCP 隔离区
          </button>
        </div>
      </div>

      {tab === 'kanban' ? (
        <div className="grid min-h-0 flex-1 grid-cols-5 gap-3 overflow-x-auto">
          {COLUMNS.map((col) => {
            const colTasks = tasks.filter((t) => t.column === col.id);
            return (
              <div
                key={col.id}
                className="flex min-w-[200px] flex-col rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-3"
              >
                <div className="mb-3 flex items-center justify-between text-[12px] font-semibold text-[var(--text-primary)]">
                  <span>{col.label}</span>
                  <span className="rounded bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[11px] text-[var(--text-secondary)]">
                    {colTasks.length}
                  </span>
                </div>
                <div className="flex-1 space-y-2 overflow-y-auto">
                  {colTasks.length === 0 ? (
                    <div className="rounded-[8px] border border-dashed border-[var(--border-subtle)] p-3 text-center text-[11px] text-[var(--text-secondary)]">
                      暂无任务
                    </div>
                  ) : (
                    colTasks.map((task) => (
                      <div
                        key={task.id}
                        className="rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] p-3 text-[12px]"
                      >
                        <div className="font-medium text-[var(--text-primary)]">{task.title}</div>
                        {task.branch && (
                          <div className="mt-1 flex items-center gap-1 font-mono text-[11px] text-[var(--text-secondary)]">
                            <GitBranch size={11} />
                            {task.branch}
                          </div>
                        )}
                        {col.id === 'review_diff' && (
                          <div className="mt-2 flex items-center gap-1.5">
                            <button
                              type="button"
                              className="flex items-center gap-1 rounded bg-[var(--accent-action)] px-2 py-1 text-[11px] text-white"
                            >
                              <GitMerge size={11} />
                              合并
                            </button>
                            <button
                              type="button"
                              className="flex items-center gap-1 rounded border border-[var(--border-subtle)] px-2 py-1 text-[11px] text-[var(--text-secondary)]"
                            >
                              <Trash2 size={11} />
                              丢弃
                            </button>
                          </div>
                        )}
                      </div>
                    ))
                  )}
                </div>
              </div>
            );
          })}
        </div>
      ) : (
        <div className="flex-1 overflow-y-auto rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-4">
          {quarantineItems.length === 0 ? (
            <p className="text-[13px] text-[var(--text-secondary)]">
              当前没有待复核或发生 SHA-256 定义漂移的上游 MCP 工具。
            </p>
          ) : (
            <div className="space-y-2">
              {quarantineItems.map((item) => (
                <div
                  key={`${item.server_id}::${item.tool_name}`}
                  className="flex items-center justify-between rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] p-3 text-[12px]"
                >
                  <div>
                    <div className="font-medium text-[var(--text-primary)]">
                      {item.server_id} / {item.tool_name}
                    </div>
                    <div className="font-mono text-[11px] text-[var(--text-secondary)]">
                      状态：{item.status} · 指纹：{item.last_seen_hash.slice(0, 12)}
                    </div>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
