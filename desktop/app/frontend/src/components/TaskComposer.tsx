import { useEffect, useState } from 'react';
import { ArrowUp, ShieldCheck, Target } from 'lucide-react';
import { desktopApi } from '../api/client';
import type { GoalStatus } from '../api/client';
import { useAppStore } from '../store/useAppStore';

interface TaskComposerProps {
  conversationId: string | null;
  goalEligible: boolean;
  mode: 'draft' | 'running' | 'offline';
  contextLabel: string;
  permissionLabel: string;
  hostLabel: string;
  onSend: (text: string) => Promise<void>;
}

export function TaskComposer({
  conversationId,
  goalEligible,
  mode,
  contextLabel,
  permissionLabel,
  hostLabel,
  onSend,
}: TaskComposerProps) {
  const showGoalMode = useAppStore((s) => s.prefs.show_goal_mode);
  const navigate = useAppStore((s) => s.navigate);
  const setSettingsSection = useAppStore((s) => s.setSettingsSection);

  const [text, setText] = useState('');
  const [composing, setComposing] = useState(false);
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState('');
  const [goal, setGoal] = useState<GoalStatus>();
  const [goalForm, setGoalForm] = useState(false);
  const [goalPort, setGoalPort] = useState('9222');
  const [goalURL, setGoalURL] = useState('');
  const [goalPending, setGoalPending] = useState(false);
  const [goalError, setGoalError] = useState('');

  const canSend = !sending && mode !== 'offline' && text.trim().length > 0;
  const renderGoalMode = goal?.enabled || (showGoalMode && goalEligible && desktopApi.isNativeShell());

  useEffect(() => {
    if (!conversationId || !desktopApi.isNativeShell()) return;
    let active = true;
    const refresh = () => {
      void desktopApi.goalStatus(conversationId).then((status) => {
        if (active) setGoal(status);
      }).catch((error) => {
        if (active) setGoalError(String(error));
      });
    };
    refresh();
    const timer = window.setInterval(refresh, 5000);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, [conversationId, goalPending]);

  const changeGoal = async (action: 'start' | 'stop') => {
    if (!conversationId) return;
    setGoalPending(true);
    setGoalError('');
    try {
      if (action === 'start') {
        setGoal(await desktopApi.startGoalMode(conversationId, Number(goalPort), goalURL));
        setGoalForm(false);
      } else {
        await desktopApi.stopGoalMode(conversationId);
        setGoal(await desktopApi.goalStatus(conversationId));
      }
    } catch (error) {
      setGoalError(String(error));
    } finally {
      setGoalPending(false);
    }
  };

  const submit = async () => {
    if (!canSend) return;
    setSending(true);
    setSendError('');
    try {
      await onSend(text.trim());
      setText('');
    } catch (error) {
      setSendError(String(error));
    } finally {
      setSending(false);
    }
  };

  return (
    <div className="mx-auto w-full max-w-[880px] px-5 pb-4 pt-2">
      <div className="mb-1.5 flex items-center justify-between px-2 text-[12px] text-[var(--text-secondary)]">
        <span className="truncate">{contextLabel}</span>
        <span>{hostLabel}</span>
      </div>

      <div className="flex min-h-[112px] flex-col justify-between rounded-[20px] border border-[var(--border-subtle)] bg-[var(--bg-composer)] px-4 pb-3 pt-3 transition-colors focus-within:border-[var(--border-strong)]">
        {renderGoalMode && goalForm && (
          <div className="mb-3 flex flex-wrap items-end gap-2 text-[12px]">
            <label className="flex flex-col gap-1">
              本机调试端口
              <input className="w-24 rounded border border-[var(--border-subtle)] bg-[var(--bg-content)] px-2 py-1"
                type="number" value={goalPort} onChange={(e) => setGoalPort(e.target.value)} />
            </label>
            <label className="flex min-w-48 flex-1 flex-col gap-1">
              已打开的 ChatGPT 对话地址
              <input className="rounded border border-[var(--border-subtle)] bg-[var(--bg-content)] px-2 py-1"
                type="url" value={goalURL} onChange={(e) => setGoalURL(e.target.value)} />
            </label>
            <button type="button" disabled={goalPending || !goalURL.trim()} onClick={() => void changeGoal('start')}
              className="rounded border border-[var(--border-subtle)] px-2 py-1 disabled:opacity-40">
              绑定并开启
            </button>
          </div>
        )}
        {(goalError || goal?.message) && (
          <p role={goalError ? 'alert' : 'status'} className="mb-2 text-[12px] text-[var(--text-secondary)]">
            {goalError || goal?.message}
          </p>
        )}
        {sendError && <p role="alert" className="mb-2 text-[12px] text-[var(--text-secondary)]">{sendError}</p>}
        <textarea
          value={text}
          disabled={sending}
          onChange={(e) => setText(e.target.value)}
          onCompositionStart={() => setComposing(true)}
          onCompositionEnd={() => setComposing(false)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey && !composing) {
              e.preventDefault();
              void submit();
            }
          }}
          rows={2}
          placeholder={
            mode === 'running'
              ? '输入插入要求（Enter 发送，Shift+Enter 换行）…'
              : mode === 'offline'
                ? 'Core 未连接，草稿仅保留在本地…'
                : '编写任务草稿（Enter 保存，Shift+Enter 换行）…'
          }
          className="max-h-[200px] min-h-[52px] w-full resize-none bg-transparent text-[14px] leading-relaxed text-[var(--text-primary)] outline-none placeholder:text-[var(--text-disabled)]"
        />

        <div className="mt-2 flex items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => {
                navigate('settings');
                setSettingsSection('permissions');
              }}
              className="flex items-center gap-1 rounded-[7px] px-2 py-1 text-[12px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              title="查看当前权限与保护规则"
            >
              <ShieldCheck size={13} strokeWidth={1.75} className="text-[var(--accent-action)]" />
              <span>{permissionLabel}</span>
            </button>

            {renderGoalMode && (
              <button
                type="button"
                disabled={goalPending || !conversationId}
                onClick={() => goal?.enabled ? void changeGoal('stop') : setGoalForm((v) => !v)}
                className={`flex items-center gap-1 rounded-[7px] border px-2 py-1 text-[12px] transition-colors ${
                  goal?.enabled
                    ? 'border-[var(--accent-action)] bg-[var(--accent-soft)] text-[var(--accent-action)]'
                    : 'border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                }`}
              >
                <Target size={13} strokeWidth={1.75} />
                <span>{goal?.enabled ? '停止目标模式' : '目标模式'}</span>
              </button>
            )}
          </div>

          <button
            type="button"
            disabled={!canSend}
            onClick={submit}
            title={mode === 'running' ? '发送插入' : '保存草稿'}
            aria-label={mode === 'running' ? '发送插入' : '保存草稿'}
            className="flex h-8 items-center gap-1 rounded-[10px] bg-[var(--accent-action)] px-3 text-[12px] font-medium text-[#181818] transition-opacity hover:opacity-90 disabled:bg-[var(--bg-selected)] disabled:text-[var(--text-disabled)] disabled:opacity-100"
          >
            <ArrowUp size={14} strokeWidth={2.2} />
            <span>{mode === 'running' ? '发送插入' : '保存草稿'}</span>
          </button>
        </div>
      </div>
    </div>
  );
}
