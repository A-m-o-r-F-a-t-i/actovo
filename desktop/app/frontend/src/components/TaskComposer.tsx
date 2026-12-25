import { useState } from 'react';
import { ArrowUp, ShieldCheck, Target } from 'lucide-react';
import { useAppStore } from '../store/useAppStore';

interface TaskComposerProps {
  mode: 'draft' | 'running' | 'offline';
  contextLabel: string;
  permissionLabel: string;
  hostLabel: string;
  onSend: (text: string) => void;
}

export function TaskComposer({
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
  const [goalEnabled, setGoalEnabled] = useState(false);

  const canSend = mode !== 'offline' && text.trim().length > 0;
  // 按计划 20.10.5：仅当测试功能开启且任务确实处于 running 时才渲染目标模式按钮。
  const renderGoalMode = showGoalMode && mode === 'running';

  const submit = () => {
    if (!canSend) return;
    onSend(text.trim());
    setText('');
  };

  return (
    <div className="mx-auto w-full max-w-[880px] px-5 pb-4 pt-2">
      <div className="mb-1.5 flex items-center justify-between px-2 text-[12px] text-[var(--text-secondary)]">
        <span className="truncate">{contextLabel}</span>
        <span>{hostLabel}</span>
      </div>

      <div className="flex min-h-[112px] flex-col justify-between rounded-[20px] border border-[var(--border-subtle)] bg-[var(--bg-composer)] px-4 pb-3 pt-3 transition-colors focus-within:border-[var(--border-strong)]">
        <textarea
          value={text}
          onChange={(e) => setText(e.target.value)}
          onCompositionStart={() => setComposing(true)}
          onCompositionEnd={() => setComposing(false)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey && !composing) {
              e.preventDefault();
              submit();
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
                onClick={() => setGoalEnabled((v) => !v)}
                className={`flex items-center gap-1 rounded-[7px] border px-2 py-1 text-[12px] transition-colors ${
                  goalEnabled
                    ? 'border-[var(--accent-action)] bg-[var(--accent-soft)] text-[var(--accent-action)]'
                    : 'border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                }`}
              >
                <Target size={13} strokeWidth={1.75} />
                <span>{goalEnabled ? '目标模式 · 开' : '目标模式'}</span>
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
