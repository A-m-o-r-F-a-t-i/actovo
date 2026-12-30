import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  FileDiff,
  FolderOpen,
  GitBranch,
  Plus,
  RefreshCw,
  Search,
} from 'lucide-react';
import { desktopApi } from '../api/client';
import { CallInspector } from '../components/CallInspector';
import { ExecutionGroupCard } from '../components/ExecutionGroupCard';
import { TaskComposer } from '../components/TaskComposer';
import { TaskWorktrees } from '../components/TaskWorktrees';
import { useAppStore } from '../store/useAppStore';
import type { ConversationItem, ExecutionGroupItem } from '../types/actovo';

export function TasksView() {
  const sidebarCollapsed = useAppStore((s) => s.prefs.sidebar_collapsed);
  const compact = useAppStore((s) => s.prefs.density === 'compact');
  const health = useAppStore((s) => s.health);
  const runtime = useAppStore((s) => s.runtime);
  const activeConversationId = useAppStore((s) => s.activeConversationId);
  const setActiveConversation = useAppStore((s) => s.setActiveConversation);
  const fileEditsOnly = useAppStore((s) => s.fileEditsOnly);
  const toggleFileEditsOnly = useAppStore((s) => s.toggleFileEditsOnly);
  const selectedCall = useAppStore((s) => s.selectedCall);
  const setSelectedCall = useAppStore((s) => s.setSelectedCall);

  const [query, setQuery] = useState('');
  const [showWorktrees, setShowWorktrees] = useState(false);
  const [timelineQuery, setTimelineQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'running' | 'failed' | 'pending'>('all');
  const [conversations, setConversations] = useState<ConversationItem[]>([]);
  const [groupsByConv, setGroupsByConv] = useState<Record<string, ExecutionGroupItem[]>>({});
  const [loading, setLoading] = useState(false);
  const lastSubmission = useRef<{ conversation: string; text: string; id: string } | null>(null);

  const loadConversations = useCallback(async () => {
    setLoading(true);
    try {
      const resp = await desktopApi.coreRequest('GET', '/internal/runtime/conversations?view=active&limit=100');
      if (resp.ok && resp.body) {
        const parsed = JSON.parse(resp.body) as {
          conversations?: Array<Record<string, unknown> & { state?: { active_task_id?: string; workspace_id?: string } }>;
        };
        const mapped: ConversationItem[] = (parsed.conversations ?? []).map((item) => ({
          id: String(item.conversation_id ?? item.id ?? ''),
          title: String(item.title ?? '未命名对话'),
          workspace: String(item.workspace_name ?? item.state?.workspace_id ?? '默认工作区'),
          status: item.terminated_at ? 'completed' : item.in_flight || item.recently_active ? 'running' : 'idle',
          activeTaskId: item.terminated_at ? undefined : item.state?.active_task_id,
          updatedAt: String(item.updated_at ?? ''),
          pinned: Boolean(item.pinned),
        }));
        setConversations((previous) => [...previous.filter((c) => c.id.startsWith('draft-')), ...mapped.filter((c) => c.id)]);
      }
    } catch {
      // 保持当前列表并展示真实连接状态。
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (health.reachable) void loadConversations();
  }, [health.reachable, loadConversations]);

  const createDraft = () => {
    const id = `draft-${Date.now()}`;
    const draft: ConversationItem = {
      id,
      title: '新任务草稿',
      workspace: '本地草稿',
      status: 'idle',
      updatedAt: '刚刚',
    };
    setConversations((prev) => [draft, ...prev]);
    setActiveConversation(id);
  };

  const filteredConversations = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return conversations;
    return conversations.filter((c) => `${c.title} ${c.workspace}`.toLowerCase().includes(q));
  }, [conversations, query]);

  const activeConversation = useMemo(
    () => conversations.find((c) => c.id === activeConversationId) ?? null,
    [conversations, activeConversationId],
  );

  const visibleGroups = useMemo(() => {
    if (!activeConversationId) return [];
    const groups = groupsByConv[activeConversationId] ?? [];
    const q = timelineQuery.trim().toLowerCase();
    return groups
      .map((g) => {
        const events = g.events.filter((e) => {
          if (fileEditsOnly && e.kind !== 'file_mutation') return false;
          if (statusFilter !== 'all' && e.status !== statusFilter) return false;
          if (q && !`${e.title} ${e.summary}`.toLowerCase().includes(q)) return false;
          return true;
        });
        if (events.length === 0 && (fileEditsOnly || statusFilter !== 'all' || q)) return null;
        return { ...g, events, eventCount: events.length };
      })
      .filter((g): g is ExecutionGroupItem => g !== null);
  }, [activeConversationId, groupsByConv, fileEditsOnly, statusFilter, timelineQuery]);

  const handleSend = async (text: string) => {
    const targetId = activeConversationId ?? `draft-${Date.now()}`;
    const insert = activeConversation?.status === 'running' && !targetId.startsWith('draft-');
    if (insert) {
      const previous = lastSubmission.current;
      const submission = previous?.conversation === targetId && previous.text === text
        ? previous : { conversation: targetId, text, id: crypto.randomUUID() };
      lastSubmission.current = submission;
      const result = await desktopApi.coreRequest('POST', `/internal/runtime/conversations/${encodeURIComponent(targetId)}/insertions`,
        { text, submission_id: submission.id });
      if (!result.ok) {
        throw new Error(result.body || result.error || '插入要求发送失败');
      }
      lastSubmission.current = null;
    }
    if (!activeConversationId) {
      const draft: ConversationItem = {
        id: targetId,
        title: text.slice(0, 32),
        workspace: '本地草稿',
        status: 'idle',
        updatedAt: '刚刚',
      };
      setConversations((prev) => [draft, ...prev]);
      setActiveConversation(targetId);
    }
    const now = new Date();
    const timeStr = `${String(now.getHours()).padStart(2, '0')}:${String(now.getMinutes()).padStart(2, '0')}`;
    const newGroup: ExecutionGroupItem = {
      id: `grp-${Date.now()}`,
      timeRange: timeStr,
      summary: text,
      status: 'done',
      eventCount: 1,
      toolCount: 0,
      events: [
        {
          id: `evt-${Date.now()}`,
          kind: 'note',
          title: insert ? '插入要求已加入队列' : '本地任务草稿已保存',
          summary: text,
          status: 'done',
          timestamp: timeStr,
        },
      ],
    };
    setGroupsByConv((prev) => ({
      ...prev,
      [targetId]: [...(prev[targetId] ?? []), newGroup],
    }));
  };

  return (
    <div className="flex min-w-0 flex-1 overflow-hidden">
      {/* 第二侧栏：项目与对话列表 */}
      {!sidebarCollapsed && (
        <aside
          aria-label="对话列表"
          className="flex h-full w-[280px] shrink-0 flex-col border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)]"
        >
          <div className="flex items-center justify-between px-4 pb-2 pt-4">
            <h2 className="text-[14px] font-semibold text-[var(--text-primary)]">本机设备</h2>
            <div className="flex items-center gap-1">
              <button
                type="button"
                onClick={() => void loadConversations()}
                title="刷新对话"
                aria-label="刷新对话"
                className="flex h-7 w-7 items-center justify-center rounded-[7px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              >
                <RefreshCw size={14} className={loading ? 'animate-spin' : ''} />
              </button>
              <button
                type="button"
                onClick={createDraft}
                title="新建任务草稿"
                aria-label="新建任务草稿"
                className="flex h-7 w-7 items-center justify-center rounded-[7px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              >
                <Plus size={16} />
              </button>
            </div>
          </div>

          <div className="px-3 pb-3">
            <div className="flex h-8 items-center gap-2 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-2.5 focus-within:border-[var(--border-strong)]">
              <Search size={13} className="shrink-0 text-[var(--text-secondary)]" />
              <input
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="搜索对话或项目"
                className="w-full bg-transparent text-[13px] text-[var(--text-primary)] outline-none placeholder:text-[var(--text-disabled)]"
              />
            </div>
          </div>

          <div className="flex-1 overflow-y-auto px-2 pb-3">
            {filteredConversations.length === 0 ? (
              <div className="flex flex-col items-center justify-center px-4 py-16 text-center">
                <FolderOpen size={24} className="mb-2 text-[var(--text-disabled)]" strokeWidth={1.5} />
                <div className="text-[13px] text-[var(--text-secondary)]">暂无对话</div>
                <button
                  type="button"
                  onClick={createDraft}
                  className="mt-3 rounded-[8px] border border-[var(--border-subtle)] px-3 py-1.5 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  新建任务草稿
                </button>
              </div>
            ) : (
              <div className="space-y-0.5">
                {filteredConversations.map((item) => {
                  const selected = item.id === activeConversationId;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => setActiveConversation(item.id)}
                      className={`flex h-9 w-full items-center justify-between gap-2 rounded-[8px] px-2.5 text-left text-[13px] transition-colors ${
                        selected
                          ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                          : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                      }`}
                    >
                      <span className="truncate">{item.title}</span>
                      {item.status === 'running' && (
                        <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--accent-action)]" />
                      )}
                    </button>
                  );
                })}
              </div>
            )}
          </div>
        </aside>
      )}

      {/* 主内容区：干净顶栏 + 居中时间线 + 底部宽圆角输入区 */}
      <div className="flex min-w-0 flex-1 flex-col bg-[var(--bg-content)]">
        <div className="flex h-[54px] shrink-0 items-center justify-between gap-4 border-b border-[var(--border-subtle)] px-6">
          <div className="flex min-w-0 items-center gap-3">
            <h1 className="truncate text-[18px] font-semibold text-[var(--text-primary)]">
              {activeConversation ? activeConversation.title : '任务'}
            </h1>
            {activeConversation && (
              <span className="shrink-0 text-[12px] text-[var(--text-secondary)]">
                {activeConversation.workspace}
              </span>
            )}
          </div>

          <div className="flex shrink-0 items-center gap-1.5">
            {activeConversation && !showWorktrees && (
              <button
                type="button"
                onClick={toggleFileEditsOnly}
                aria-pressed={fileEditsOnly}
                className={`flex h-7 items-center gap-1.5 rounded-[7px] border px-2.5 text-[12px] transition-colors ${
                  fileEditsOnly
                    ? 'border-[var(--accent-action)] bg-[var(--accent-soft)] text-[var(--accent-action)]'
                    : 'border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                }`}
              >
                <FileDiff size={13} strokeWidth={1.75} />
                <span>只显示文件编辑</span>
              </button>
            )}
            <button
              type="button"
              aria-expanded={showWorktrees}
              aria-controls={showWorktrees ? 'task-worktrees' : undefined}
              onClick={() => setShowWorktrees((visible) => !visible)}
              className={`flex h-7 items-center gap-1.5 rounded-[7px] px-2.5 text-[12px] ${
                showWorktrees ? 'bg-[var(--bg-selected)] text-[var(--text-primary)]' :
                  'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
              }`}
            >
              <GitBranch size={14} />
              {showWorktrees ? '返回任务记录' : '工作区'}
            </button>
          </div>
        </div>

        {/* 紧凑筛选条（仅选中对话后显示） */}
        {activeConversation && !showWorktrees && (
          <div className="flex shrink-0 items-center gap-2 border-b border-[var(--border-subtle)] px-6 py-2">
            <div className="flex h-7 w-48 items-center gap-1.5 rounded-[7px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-2">
              <Search size={12} className="text-[var(--text-secondary)]" />
              <input
                value={timelineQuery}
                onChange={(e) => setTimelineQuery(e.target.value)}
                placeholder="搜索执行记录"
                className="w-full bg-transparent text-[12px] outline-none placeholder:text-[var(--text-disabled)]"
              />
            </div>
            <select
              value={statusFilter}
              onChange={(e) => setStatusFilter(e.target.value as typeof statusFilter)}
              aria-label="状态筛选"
              className="h-7 rounded-[7px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-2 text-[12px] text-[var(--text-primary)] outline-none"
            >
              <option value="all">全部状态</option>
              <option value="running">运行中</option>
              <option value="pending">待审批</option>
              <option value="failed">失败</option>
            </select>
          </div>
        )}

        {/* 时间线主画布 */}
        <div className="flex-1 overflow-y-auto px-6 py-6">
          <div className="mx-auto w-full max-w-[880px]">
            {showWorktrees ? (
              <TaskWorktrees currentTaskID={activeConversation?.activeTaskId} coreReachable={health.reachable} />
            ) : !activeConversation ? (
              <div className="flex flex-col items-center justify-center py-24 text-center">
                <h2 className="text-[26px] font-semibold tracking-tight text-[var(--text-primary)]">
                  ACTOVO
                </h2>
                <p className="mt-2 max-w-[420px] text-[13px] text-[var(--text-secondary)]">
                  选择左侧对话查看执行记录，或在下方编写新的任务草稿。
                </p>
              </div>
            ) : visibleGroups.length === 0 ? (
              <div className="py-20 text-center text-[13px] text-[var(--text-secondary)]">
                {fileEditsOnly ? '当前任务没有文件编辑记录' : '暂无执行记录'}
              </div>
            ) : (
              visibleGroups.map((group) => (
                <ExecutionGroupCard
                  key={group.id}
                  group={group}
                  compact={compact}
                  onSelectEvent={setSelectedCall}
                />
              ))
            )}
          </div>
        </div>

        {/* 底部居中宽圆角输入区 */}
        <TaskComposer
          key={activeConversationId}
          conversationId={activeConversationId}
          goalEligible={Boolean(activeConversation?.activeTaskId)}
          mode={activeConversation?.status === 'running' ? (health.reachable ? 'running' : 'offline') : 'draft'}
          contextLabel={activeConversation ? activeConversation.workspace : '本地草稿'}
          coreReachable={health.reachable}
          hostLabel={health.reachable ? `Core :${runtime?.listen_port ?? 8765}` : 'Core 未连接'}
          onSend={handleSend}
        />
      </div>

      <CallInspector event={selectedCall} onClose={() => setSelectedCall(null)} />
    </div>
  );
}
