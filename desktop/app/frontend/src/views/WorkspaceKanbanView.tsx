import { useEffect, useState } from 'react';
import { GitBranch, GitMerge, KanbanSquare, RefreshCw, ShieldAlert, Trash2 } from 'lucide-react';
import { desktopApi } from '../api/client';
import type { KanbanColumn } from '../types/actovo';
import { MCPToolReviewPanel } from './ExtensionsView';

const COLUMNS: Array<{ id: KanbanColumn; label: string }> = [
  { id: 'backlog', label: '待排期' },
  { id: 'running', label: '执行中' },
  { id: 'waiting_approval', label: '待审批' },
  { id: 'review_diff', label: 'Diff 审阅' },
  { id: 'done', label: '已完成' },
];

interface WorktreeTask {
  id: string;
  title: string;
  status: string;
  step_count: number;
  completed_steps: number;
  branch?: string;
}

interface Review {
  taskID: string;
  diff: string;
  head_commit: string;
  dirty: boolean;
  truncated: boolean;
}

const endpoint = '/api/v1/task-worktrees';

function taskColumn(task: WorktreeTask): KanbanColumn {
  if (task.status === 'completed' || task.status === 'cancelled') return 'done';
  if (task.branch && (task.status === 'blocked' || task.completed_steps === task.step_count)) return 'review_diff';
  return task.branch ? 'running' : 'backlog';
}

/**
 * 多任务 Git Worktree 协作看板与上游 MCP 隔离审计面板。
 */
export function WorkspaceKanbanView() {
  const [tab, setTab] = useState<'kanban' | 'quarantine'>('kanban');
  const [tasks, setTasks] = useState<WorktreeTask[]>([]);
  const [nextOffset, setNextOffset] = useState<number | null>(null);
  const [review, setReview] = useState<Review | null>(null);
  const [awaitingApproval, setAwaitingApproval] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');

  const loadTasks = async (offset = 0) => {
    const response = await desktopApi.coreRequest('GET', `${endpoint}?offset=${offset}&limit=50`);
    if (!response.ok) throw new Error(response.error || response.body);
    const page = JSON.parse(response.body) as { tasks: WorktreeTask[]; has_more: boolean; next_offset: number };
    setTasks((current) => offset ? [...current, ...page.tasks] : page.tasks);
    setNextOffset(page.has_more ? page.next_offset : null);
  };
  const refresh = async (offset = 0) => {
    setBusy(true);
    setMessage('');
    try {
      await loadTasks(offset);
      if (!offset) setAwaitingApproval([]);
    } catch (error) {
      setMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  };
  useEffect(() => { if (desktopApi.isNativeShell()) void refresh(); }, []);

  const act = async (action: 'create' | 'diff' | 'merge' | 'cleanup', taskID: string, reviewedCommit?: string) => {
    setBusy(true);
    setMessage('');
    try {
      const response = await desktopApi.coreRequest('POST', endpoint, { action, task_id: taskID, reviewed_commit: reviewedCommit });
      if (!response.ok) throw new Error(response.error || response.body);
      const data = JSON.parse(response.body);
      if (data.status === 'pending_approval') {
        setAwaitingApproval((items) => [...items, taskID]);
        setMessage('请求已提交，可在审批页查看和处理。');
      } else if (action === 'diff') {
        setReview({ taskID, diff: data.diff, head_commit: data.head_commit, dirty: data.dirty, truncated: data.truncated });
      } else {
        setReview(null);
        await loadTasks();
      }
    } catch (error) {
      setMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex min-w-0 flex-1 flex-col overflow-hidden bg-[var(--bg-content)] p-6">
      <div className="mb-5 flex items-center justify-between border-b border-[var(--border-subtle)] pb-3">
        <div className="flex items-center gap-2">
          <KanbanSquare size={18} />
          <h1 className="text-[18px] font-semibold text-[var(--text-primary)]">Worktree 协作看板与隔离审计</h1>
        </div>
        <div className="flex items-center gap-1 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-0.5 text-[12px]">
          <button type="button" title="刷新任务" aria-label="刷新任务" disabled={busy} onClick={() => void refresh()} className="px-2 py-1">
            <RefreshCw size={14} />
          </button>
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

      {message && <p className="mb-3 break-words text-sm" role="status">{message}</p>}
      {tab === 'kanban' ? (
        <div className="grid min-h-0 flex-1 grid-cols-5 gap-3 overflow-x-auto">
          {COLUMNS.map((col) => {
            const colTasks = tasks.filter((task) => (awaitingApproval.includes(task.id) ? 'waiting_approval' : taskColumn(task)) === col.id);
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
                        {task.branch && (
                          <button type="button" disabled={busy} onClick={() => void act('diff', task.id)} className="mt-2 rounded border px-2 py-1">
                            查看 Diff
                          </button>
                        )}
                        {!task.branch && col.id === 'backlog' && (
                          <button type="button" disabled={busy} onClick={() => void act('create', task.id)} className="mt-2 rounded border px-2 py-1">
                            创建 Worktree
                          </button>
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
        <div className="flex-1 overflow-y-auto px-4">
          <MCPToolReviewPanel />
        </div>
      )}
      {tab === 'kanban' && nextOffset !== null && (
        <button type="button" disabled={busy} className="mt-2 self-start rounded border px-2 py-1 text-xs" onClick={() => void refresh(nextOffset)}>
          加载更多任务
        </button>
      )}
      {tab === 'kanban' && review && (
        <section className="mt-3 rounded border border-[var(--border-subtle)] p-3">
          <div className="flex items-center gap-2 text-xs">
            <h2 className="mr-auto font-medium">Diff 审阅 · {review.head_commit.slice(0, 12)}</h2>
            <button type="button" disabled={busy || review.dirty || review.truncated} onClick={() => void act('merge', review.taskID, review.head_commit)}
              className="flex items-center gap-1 rounded border px-2 py-1 disabled:opacity-50"><GitMerge size={13} />合并</button>
            <button type="button" disabled={busy || review.dirty} onClick={() => void act('cleanup', review.taskID)}
              className="flex items-center gap-1 rounded border px-2 py-1 disabled:opacity-50"><Trash2 size={13} />清理已合并分支</button>
            <button type="button" onClick={() => setReview(null)} className="px-2 py-1">关闭</button>
          </div>
          <pre className="mt-2 max-h-48 overflow-auto text-xs">{review.diff || '没有已跟踪文件的差异'}</pre>
          {review.dirty && <p className="mt-2 text-xs">提交任务工作区中的修改后可合并。</p>}
          {review.truncated && <p className="mt-2 text-xs">此预览已达到长度上限。请先在 Git 中审阅完整差异。</p>}
        </section>
      )}
    </div>
  );
}
