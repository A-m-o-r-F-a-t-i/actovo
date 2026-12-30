import { useEffect, useRef, useState } from 'react';
import { Check, ChevronDown, ShieldCheck } from 'lucide-react';
import { desktopApi } from '../api/client';

const MODES = [
  { id: 'rules', label: '按规则审批', description: '按当前执行规则决定放行、询问或拦截。' },
  { id: 'readonly', label: '仅允许只读', description: '仅允许明确为只读的工具操作。' },
  { id: 'full', label: '完全访问', description: '允许受 ACTOVO 支持的写入和外部操作，仍受硬性保护限制。' },
] as const;

type Mode = typeof MODES[number]['id'];
interface EffectivePermission {
  mode: Mode;
  revision: number;
  scope: 'global' | 'workspace' | 'conversation';
  custom_permissions_enabled: boolean;
}

const endpoint = '/internal/runtime/permissions';
const scopeLabel = { global: '全局默认', workspace: '当前工作区', conversation: '当前任务' };

export function ComposerPermissions({ conversationId, coreReachable }: { conversationId: string | null; coreReachable: boolean }) {
  const scopeID = conversationId && !conversationId.startsWith('draft-') ? conversationId : undefined;
  const scope = scopeID ? 'conversation' : 'global';
  const [effective, setEffective] = useState<EffectivePermission>();
  const [opened, setOpened] = useState(false);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const trigger = useRef<HTMLButtonElement>(null);
  const query = scopeID ? `?conversation_id=${encodeURIComponent(scopeID)}` : '';

  useEffect(() => {
    if (!coreReachable) {
      setEffective(undefined);
      setOpened(false);
      return;
    }
    let disposed = false;
    setLoading(true);
    setError('');
    void desktopApi.coreRequest('GET', `${endpoint}/effective${query}`).then((res) => {
      if (!res.ok) throw new Error(res.error || res.body);
      if (!disposed) setEffective((JSON.parse(res.body) as { effective: EffectivePermission }).effective);
    }).catch(() => {
      if (!disposed) {
        setEffective(undefined);
        setError('无法读取执行权限。');
      }
    }).finally(() => { if (!disposed) setLoading(false); });
    return () => { disposed = true; };
  }, [coreReachable, opened, query]);

  const close = () => {
    setOpened(false);
    trigger.current?.focus();
  };

  const change = async (mode: Mode) => {
    if (!effective || loading || saving || !coreReachable) return;
    setSaving(true);
    setError('');
    try {
      const res = await desktopApi.coreRequest('POST', endpoint, {
        scope, scope_id: scopeID, mode, expected_revision: effective.revision, confirm_full: mode === 'full',
      });
      if (!res.ok) throw new Error(res.error || res.body);
      const updated = (JSON.parse(res.body) as { effective?: EffectivePermission }).effective;
      if (updated) setEffective(updated);
      close();
    } catch {
      setError('权限切换失败。请重新打开权限选择器后重试。');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div
      className="relative shrink-0"
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget) && !saving) setOpened(false);
      }}
      onKeyDown={(event) => {
        if (event.key === 'Escape' && opened) {
          event.stopPropagation();
          close();
        }
      }}
    >
      <button
        type="button"
        ref={trigger}
        aria-expanded={opened}
        disabled={!coreReachable}
        onClick={() => setOpened((value) => !value)}
        title="切换本页执行权限"
        className="flex items-center gap-1 rounded-[7px] px-2 py-1 text-[12px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] disabled:opacity-50"
      >
        <ShieldCheck size={14} strokeWidth={1.75} />
        {MODES.find(({ id }) => id === effective?.mode)?.label ?? '执行权限'}
        <ChevronDown size={12} />
      </button>
      {opened && (
        <div className="absolute bottom-full left-0 z-20 mb-2 w-64 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-1.5 text-[12px] shadow-lg">
          <p className="px-2 py-1 text-[var(--text-secondary)]">修改范围 · {scopeLabel[scope]}</p>
          {effective && <p className="px-2 pb-1 text-[var(--text-secondary)]">
            当前来源 · {scopeLabel[effective.scope]}{effective.custom_permissions_enabled ? ' · 自定义规则已启用' : ''}
          </p>}
          {MODES.filter(({ id }) => id !== 'full' || scope === 'global' || effective?.mode === 'full').map(({ id, label, description }) => (
            <button
              type="button"
              key={id}
              aria-pressed={effective?.mode === id}
              disabled={loading || saving || !effective || effective.mode === id || (id === 'full' && scope !== 'global')}
              onClick={() => void change(id)}
              className="flex w-full items-start gap-2 rounded-[7px] px-2 py-1.5 text-left hover:bg-[var(--bg-hover)] disabled:opacity-65"
            >
              <span className="flex-1"><strong className="block font-medium">{label}</strong>
                <span className="text-[var(--text-secondary)]">{description}</span>
              </span>
              {effective?.mode === id && <Check size={14} className="mt-0.5 text-[var(--accent-action)]" />}
            </button>
          ))}
          {error && <p role="alert" className="px-2 py-1 text-[var(--text-secondary)]">{error}</p>}
        </div>
      )}
    </div>
  );
}
