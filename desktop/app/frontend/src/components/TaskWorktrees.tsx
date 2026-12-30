import { useEffect, useState } from 'react';
import { FileDiff, GitBranch, GitMerge, RefreshCw, Trash2 } from 'lucide-react';
import { desktopApi } from '../api/client';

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

const rowAction = 'flex shrink-0 items-center gap-1.5 rounded-[7px] border border-[var(--border-subtle)] px-2.5 py-1 text-[12px] hover:bg-[var(--bg-hover)] disabled:opacity-50';

export function TaskWorktrees({ currentTaskID, coreReachable }: { currentTaskID?: string; coreReachable: boolean }) {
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
      if (!offset) {
        setAwaitingApproval([]);
        setReview(null);
      }
    } catch (error) {
      setMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  };
  useEffect(() => { if (coreReachable) void refresh(); }, [coreReachable]);

  const act = async (action: 'create' | 'diff' | 'merge' | 'cleanup', taskID: string, reviewedCommit?: string) => {
    setBusy(true);
    setMessage('');
    try {
      const response = await desktopApi.coreRequest('POST', endpoint, { action, task_id: taskID, reviewed_commit: reviewedCommit });
      if (!response.ok) throw new Error(response.error || response.body);
      const data = JSON.parse(response.body);
      if (data.status === 'pending_approval') {
        setAwaitingApproval((items) => items.includes(taskID) ? items : [...items, taskID]);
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

  const currentTask = tasks.find((task) => task.id === currentTaskID);
  const orderedTasks = currentTask ? [currentTask, ...tasks.filter((task) => task.id !== currentTaskID)] : tasks;

  return (
    <section id="task-worktrees" aria-labelledby="task-worktrees-title" aria-busy={busy} className="space-y-4">
      <div className="flex items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <GitBranch size={16} />
          <h2 id="task-worktrees-title" className="text-[15px] font-semibold">任务工作区</h2>
        </div>
        <button type="button" disabled={busy || !coreReachable} onClick={() => void refresh()} className={rowAction}>
          <RefreshCw size={13} />刷新
        </button>
      </div>

      {message && <p className="break-words text-sm" role="status">{message}</p>}
      {!coreReachable && <p role="status" className="text-[13px] text-[var(--text-secondary)]">Core 未连接</p>}
      {coreReachable && busy && tasks.length === 0 && <p role="status" className="text-[13px] text-[var(--text-secondary)]">正在读取任务工作区…</p>}
      {coreReachable && !busy && !message && tasks.length === 0 && (
        <p className="text-[13px] text-[var(--text-secondary)]">暂无可管理的任务工作区。</p>
      )}
      <ul className="divide-y divide-[var(--border-subtle)]">
        {orderedTasks.map((task) => {
          const pending = awaitingApproval.includes(task.id);
          return (
            <li key={task.id} className="py-3">
              <div className="flex items-center justify-between gap-3">
                <div className="min-w-0">
                  <h3 className="truncate text-[13px] font-medium">{task.title}</h3>
                  <p className="truncate text-[12px] text-[var(--text-secondary)]">
                    {task.id === currentTaskID && '当前任务 · '}
                    {pending ? '待审批 · ' : ''}
                    {task.branch ?? '未创建 Worktree'} · {task.completed_steps}/{task.step_count} 步
                  </p>
                </div>
                {task.branch ? (
                  <button type="button" aria-expanded={review?.taskID === task.id} disabled={busy || !coreReachable}
                    onClick={() => review?.taskID === task.id ? setReview(null) : void act('diff', task.id)} className={rowAction}>
                    <FileDiff size={14} />{review?.taskID === task.id ? '收起变更' : '审阅变更'}
                  </button>
                ) : !['completed', 'cancelled'].includes(task.status) && (
                  <button type="button" disabled={busy || pending || !coreReachable} onClick={() => void act('create', task.id)} className={rowAction}>
                    创建 Worktree
                  </button>
                )}
              </div>
              {review?.taskID === task.id && (
                <section aria-label="Diff 审阅" className="mt-3 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] p-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <h4 className="mr-auto font-mono text-xs">{review.head_commit.slice(0, 12)}</h4>
                    <button type="button" disabled={!coreReachable || busy || pending || review.dirty || review.truncated}
                      onClick={() => void act('merge', task.id, review.head_commit)} className={rowAction}><GitMerge size={13} />合并</button>
                    <button type="button" disabled={!coreReachable || busy || pending || review.dirty}
                      onClick={() => void act('cleanup', task.id)} className={rowAction}><Trash2 size={13} />清理已合并分支</button>
                  </div>
                  <pre className="mt-2 max-h-64 overflow-auto text-xs">{review.diff || '没有已跟踪文件的差异'}</pre>
                  {review.dirty && <p className="mt-2 text-xs">提交任务工作区中的修改后可合并。</p>}
                  {review.truncated && <p className="mt-2 text-xs">此预览已达到长度上限。请先在 Git 中审阅完整差异。</p>}
                </section>
              )}
            </li>
          );
        })}
      </ul>
      {nextOffset !== null && (
        <button type="button" disabled={busy || !coreReachable} className={rowAction} onClick={() => void refresh(nextOffset)}>
          加载更多任务
        </button>
      )}
    </section>
  );
}
