import { useEffect, useMemo, useRef, useState } from 'react';
import { Blocks, MessageSquareText, Network, Plug, Search, Settings } from 'lucide-react';
import { useAppStore } from '../store/useAppStore';

interface PaletteAction {
  id: string;
  label: string;
  group: string;
  icon: typeof Search;
  run: () => void;
}

export function CommandPalette() {
  const open = useAppStore((s) => s.commandPaletteOpen);
  const setOpen = useAppStore((s) => s.setCommandPaletteOpen);
  const navigate = useAppStore((s) => s.navigate);
  const setSettingsSection = useAppStore((s) => s.setSettingsSection);
  const setExtensionSection = useAppStore((s) => s.setExtensionSection);
  const setDeviceMode = useAppStore((s) => s.setDeviceMode);
  const updatePrefs = useAppStore((s) => s.updatePrefs);
  const prefs = useAppStore((s) => s.prefs);

  const [query, setQuery] = useState('');
  const [cursor, setCursor] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);

  const actions = useMemo<PaletteAction[]>(
    () => [
      { id: 'go-tasks', label: '前往任务', group: '导航', icon: MessageSquareText, run: () => navigate('tasks') },
      {
        id: 'go-ext-plugins',
        label: '扩展 · 插件',
        group: '导航',
        icon: Blocks,
        run: () => {
          navigate('extensions');
          setExtensionSection('plugins');
        },
      },
      {
        id: 'go-ext-mcp',
        label: '扩展 · MCP 服务',
        group: '导航',
        icon: Blocks,
        run: () => {
          navigate('extensions');
          setExtensionSection('mcp');
        },
      },
      {
        id: 'go-devices',
        label: '设备互联与 Recall · 任务',
        group: '导航',
        icon: Network,
        run: () => {
          navigate('devices');
          setDeviceMode('tasks');
        },
      },
      {
        id: 'go-devices-recall',
        label: '设备互联与 Recall · 知识库',
        group: '导航',
        icon: Network,
        run: () => {
          navigate('devices');
          setDeviceMode('recall');
        },
      },
      { id: 'go-connect', label: 'MCP 接入指南', group: '导航', icon: Plug, run: () => navigate('connect') },
      {
        id: 'go-settings-runtime',
        label: '设置 · Core 与运行环境',
        group: '设置',
        icon: Settings,
        run: () => {
          navigate('settings');
          setSettingsSection('runtime');
        },
      },
      {
        id: 'go-settings-test',
        label: '设置 · 测试功能',
        group: '设置',
        icon: Settings,
        run: () => {
          navigate('settings');
          setSettingsSection('test-features');
        },
      },
      {
        id: 'toggle-theme',
        label: prefs.theme === 'light' ? '切换为深色主题' : '切换为浅色主题',
        group: '外观',
        icon: Settings,
        run: () => void updatePrefs({ theme: prefs.theme === 'light' ? 'dark' : 'light' }),
      },
    ],
    [navigate, prefs.theme, setDeviceMode, setExtensionSection, setSettingsSection, updatePrefs],
  );

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return actions;
    return actions.filter((a) => `${a.group} ${a.label}`.toLowerCase().includes(q));
  }, [actions, query]);

  useEffect(() => {
    if (open) {
      setQuery('');
      setCursor(0);
      requestAnimationFrame(() => inputRef.current?.focus());
    }
  }, [open]);

  if (!open) return null;

  const close = () => setOpen(false);
  const execute = (action: PaletteAction | undefined) => {
    if (!action) return;
    action.run();
    close();
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center bg-black/50 pt-[14vh]"
      onMouseDown={close}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label="全局搜索"
        onMouseDown={(e) => e.stopPropagation()}
        className="w-full max-w-[520px] overflow-hidden rounded-[12px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] shadow-2xl"
      >
        <div className="flex items-center gap-2.5 border-b border-[var(--border-subtle)] px-3.5 py-2.5">
          <Search size={16} className="text-[var(--text-secondary)]" />
          <input
            ref={inputRef}
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setCursor(0);
            }}
            onKeyDown={(e) => {
              if (e.key === 'Escape') close();
              if (e.key === 'ArrowDown') {
                e.preventDefault();
                setCursor((c) => Math.min(c + 1, Math.max(0, filtered.length - 1)));
              }
              if (e.key === 'ArrowUp') {
                e.preventDefault();
                setCursor((c) => Math.max(0, c - 1));
              }
              if (e.key === 'Enter') {
                e.preventDefault();
                execute(filtered[cursor]);
              }
            }}
            placeholder="搜索页面、设置或操作…"
            className="w-full bg-transparent text-[14px] text-[var(--text-primary)] outline-none placeholder:text-[var(--text-disabled)]"
          />
        </div>

        <div className="max-h-[320px] overflow-y-auto p-1.5">
          {filtered.length === 0 ? (
            <div className="px-3 py-6 text-center text-[13px] text-[var(--text-secondary)]">
              没有匹配的命令
            </div>
          ) : (
            filtered.map((item, idx) => {
              const Icon = item.icon;
              const selected = idx === cursor;
              return (
                <button
                  key={item.id}
                  type="button"
                  onMouseEnter={() => setCursor(idx)}
                  onClick={() => execute(item)}
                  className={`flex w-full items-center justify-between rounded-[8px] px-3 py-2 text-left text-[13px] ${
                    selected ? 'bg-[var(--bg-selected)] text-[var(--text-primary)]' : 'text-[var(--text-secondary)]'
                  }`}
                >
                  <span className="flex items-center gap-2.5">
                    <Icon size={15} strokeWidth={1.75} />
                    <span>{item.label}</span>
                  </span>
                  <span className="text-[11px] text-[var(--text-disabled)]">{item.group}</span>
                </button>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
}
