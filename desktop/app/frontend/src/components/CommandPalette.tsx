import { useEffect, useMemo, useRef, useState } from 'react';
import { Blocks, Compass, MessageSquareText, Monitor, Search, Settings } from 'lucide-react';
import { desktopApi } from '../api/client';
import { BUILTIN_CUA_PRESETS } from '../data/extensionPresets';
import { SEARCH_PAGE_COMMANDS, SEARCH_SETTINGS_ITEMS } from '../data/searchIndex';
import { useAppStore } from '../store/useAppStore';
import type { ExtensionSection, SearchScope } from '../types/actovo';

interface SearchResultItem {
  id: string;
  scope: Exclude<SearchScope, 'all'>;
  title: string;
  subtitle?: string;
  badge: string;
  icon: typeof Search;
  run: () => void;
}

const SCOPES: Array<{ id: SearchScope; label: string }> = [
  { id: 'all', label: '全部' },
  { id: 'settings', label: '在设置中' },
  { id: 'records', label: '在记录中' },
  { id: 'extensions', label: '在扩展中' },
  { id: 'commands', label: '页面与命令' },
];

export function CommandPalette() {
  const open = useAppStore((s) => s.commandPaletteOpen);
  const scope = useAppStore((s) => s.commandPaletteScope);
  const setScope = useAppStore((s) => s.setCommandPaletteScope);
  const setOpen = useAppStore((s) => s.setCommandPaletteOpen);
  const health = useAppStore((s) => s.health);
  const navigate = useAppStore((s) => s.navigate);
  const setSettingsSection = useAppStore((s) => s.setSettingsSection);
  const setHighlightedSettingKey = useAppStore((s) => s.setHighlightedSettingKey);
  const setExtensionSection = useAppStore((s) => s.setExtensionSection);
  const setDeviceMode = useAppStore((s) => s.setDeviceMode);
  const setConnectClient = useAppStore((s) => s.setConnectClient);
  const setActiveConversation = useAppStore((s) => s.setActiveConversation);
  const updatePrefs = useAppStore((s) => s.updatePrefs);
  const toggleSidebar = useAppStore((s) => s.toggleSidebar);
  const controlService = useAppStore((s) => s.controlService);
  const prefs = useAppStore((s) => s.prefs);

  const [query, setQuery] = useState('');
  const [cursor, setCursor] = useState(0);
  const [recordItems, setRecordItems] = useState<Array<{ id: string; title: string; subtitle: string; conversationId?: string }>>([]);
  const [extensionItems, setExtensionItems] = useState<Array<{ id: string; title: string; subtitle: string; badge: string; section: ExtensionSection }>>([]);
  const [loadingDynamic, setLoadingDynamic] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) return;
    setQuery('');
    setCursor(0);
    requestAnimationFrame(() => inputRef.current?.focus());

    const builtinExt = BUILTIN_CUA_PRESETS.map((preset) => ({
      id: `cua-preset:${preset.id}`,
      title: preset.name,
      subtitle: preset.description,
      badge: 'CUA 推荐',
      section: 'cua' as ExtensionSection,
    }));

    if (!health.reachable) {
      setRecordItems([]);
      setExtensionItems(builtinExt);
      return;
    }

    let cancelled = false;
    setLoadingDynamic(true);
    void Promise.all([
      desktopApi.coreRequest('GET', '/internal/runtime/conversations?view=active&limit=100'),
      desktopApi.coreRequest('GET', '/internal/runtime/tasks?limit=100'),
      desktopApi.coreRequest('GET', '/internal/runtime/plugins'),
      desktopApi.coreRequest('GET', '/internal/runtime/skills?summary=true'),
      desktopApi.coreRequest('GET', '/internal/runtime/mcp'),
    ])
      .then(([convResp, taskResp, pluginResp, skillResp, mcpResp]) => {
        if (cancelled) return;
        const recs: Array<{ id: string; title: string; subtitle: string; conversationId?: string }> = [];
        if (convResp.ok && convResp.body) {
          const parsed = JSON.parse(convResp.body) as { conversations?: Array<Record<string, unknown>> };
          for (const c of parsed.conversations ?? []) {
            const id = String(c.conversation_id ?? c.id ?? '');
            if (!id) continue;
            recs.push({
              id: `conv:${id}`,
              title: String(c.title ?? '未命名对话'),
              subtitle: `对话 · ${String(c.workspace_name ?? '默认工作区')}`,
              conversationId: id,
            });
          }
        }
        if (taskResp.ok && taskResp.body) {
          const parsed = JSON.parse(taskResp.body) as { tasks?: Array<Record<string, unknown>> };
          for (const t of parsed.tasks ?? []) {
            const id = String(t.task_id ?? t.id ?? '');
            if (!id) continue;
            recs.push({
              id: `task:${id}`,
              title: String(t.title ?? t.summary ?? id),
              subtitle: `任务 · ${String(t.status ?? '')}`,
            });
          }
        }
        setRecordItems(recs);

        const exts = [...builtinExt];
        if (pluginResp.ok && pluginResp.body) {
          const parsed = JSON.parse(pluginResp.body) as { plugins?: Array<{ name: string; description?: string }> };
          for (const p of parsed.plugins ?? []) {
            exts.push({ id: `plugin:${p.name}`, title: p.name, subtitle: p.description ?? '已安装插件', badge: '插件', section: 'plugins' });
          }
        }
        if (skillResp.ok && skillResp.body) {
          const parsed = JSON.parse(skillResp.body) as { skills?: Array<{ skill: string; name?: string; description?: string }> };
          for (const s of parsed.skills ?? []) {
            exts.push({ id: `skill:${s.skill}`, title: s.name || s.skill, subtitle: s.description ?? 'Skill', badge: 'Skill', section: 'skills' });
          }
        }
        if (mcpResp.ok && mcpResp.body) {
          const parsed = JSON.parse(mcpResp.body) as { servers?: Array<{ name: string; description?: string }> };
          for (const m of parsed.servers ?? []) {
            exts.push({ id: `mcp:${m.name}`, title: m.name, subtitle: m.description ?? 'MCP 服务', badge: 'MCP', section: 'mcp' });
          }
        }
        setExtensionItems(exts);
      })
      .finally(() => {
        if (!cancelled) setLoadingDynamic(false);
      });

    return () => {
      cancelled = true;
    };
  }, [health.reachable, open]);

  const allResults = useMemo<SearchResultItem[]>(() => {
    const q = query.trim().toLowerCase();
    const match = (text: string) => !q || text.toLowerCase().includes(q);

    const settingsHits: SearchResultItem[] = SEARCH_SETTINGS_ITEMS.filter((item) =>
      match(`${item.sectionLabel} ${item.label} ${item.description} ${item.keywords.join(' ')}`),
    ).map((item) => ({
      id: `setting:${item.settingKey}`,
      scope: 'settings',
      title: item.label,
      subtitle: item.description,
      badge: `设置 · ${item.sectionLabel}`,
      icon: Settings,
      run: () => {
        navigate('settings');
        setSettingsSection(item.section);
        setHighlightedSettingKey(item.settingKey);
      },
    }));

    const recordHits: SearchResultItem[] = recordItems
      .filter((item) => match(`${item.title} ${item.subtitle}`))
      .map((item) => ({
        id: item.id,
        scope: 'records',
        title: item.title,
        subtitle: item.subtitle,
        badge: '记录',
        icon: MessageSquareText,
        run: () => {
          navigate('tasks');
          if (item.conversationId) setActiveConversation(item.conversationId);
        },
      }));

    const extHits: SearchResultItem[] = extensionItems
      .filter((item) => match(`${item.title} ${item.subtitle} ${item.badge}`))
      .map((item) => ({
        id: item.id,
        scope: 'extensions',
        title: item.title,
        subtitle: item.subtitle,
        badge: item.badge,
        icon: item.section === 'cua' ? Monitor : Blocks,
        run: () => {
          navigate('extensions');
          setExtensionSection(item.section);
        },
      }));

    const commandHits: SearchResultItem[] = SEARCH_PAGE_COMMANDS.filter((item) =>
      match(`${item.group} ${item.label} ${item.keywords.join(' ')}`),
    ).map((item) => ({
      id: item.id,
      scope: 'commands',
      title: item.label,
      badge: item.group,
      icon: Compass,
      run: () => {
        if (item.action === 'toggle-theme') {
          void updatePrefs({ theme: prefs.theme === 'light' ? 'dark' : 'light' });
          return;
        }
        if (item.action === 'toggle-sidebar') {
          toggleSidebar();
          return;
        }
        if (item.action === 'restart-core') {
          void controlService('restart');
          return;
        }
        if (item.primary) navigate(item.primary);
        if (item.extensionSection) setExtensionSection(item.extensionSection);
        if (item.deviceMode) setDeviceMode(item.deviceMode);
        if (item.connectClient) setConnectClient(item.connectClient);
        if (item.settingsSection) setSettingsSection(item.settingsSection);
      },
    }));

    return [...settingsHits, ...recordHits, ...extHits, ...commandHits];
  }, [
    controlService,
    extensionItems,
    navigate,
    prefs.theme,
    query,
    recordItems,
    setActiveConversation,
    setConnectClient,
    setDeviceMode,
    setExtensionSection,
    setHighlightedSettingKey,
    setSettingsSection,
    toggleSidebar,
    updatePrefs,
  ]);

  const counts = useMemo(() => {
    const map: Record<SearchScope, number> = {
      all: allResults.length,
      settings: 0,
      records: 0,
      extensions: 0,
      commands: 0,
    };
    for (const item of allResults) map[item.scope] += 1;
    return map;
  }, [allResults]);

  const visibleResults = useMemo(() => {
    if (scope !== 'all') return allResults.filter((item) => item.scope === scope);
    if (query.trim()) return allResults;
    const perScope = new Map<string, number>();
    return allResults.filter((item) => {
      const count = perScope.get(item.scope) ?? 0;
      if (count >= 4) return false;
      perScope.set(item.scope, count + 1);
      return true;
    });
  }, [allResults, query, scope]);

  if (!open) return null;

  const close = () => setOpen(false);
  const execute = (item: SearchResultItem | undefined) => {
    if (!item) return;
    item.run();
    close();
  };

  const cycleScope = () => {
    const idx = SCOPES.findIndex((s) => s.id === scope);
    setScope(SCOPES[(idx + 1) % SCOPES.length].id);
    setCursor(0);
  };

  return (
    <div className="fixed inset-0 z-50 flex items-start justify-center bg-black/35 pt-[54px]" onMouseDown={close}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label="通用搜索"
        onMouseDown={(e) => e.stopPropagation()}
        className="w-full max-w-[640px] overflow-hidden rounded-[12px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] shadow-2xl"
      >
        <div className="flex items-center gap-2.5 border-b border-[var(--border-subtle)] px-3.5 py-2.5">
          <Search size={16} className="shrink-0 text-[var(--text-secondary)]" />
          <input
            ref={inputRef}
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setCursor(0);
            }}
            onKeyDown={(e) => {
              if (e.key === 'Escape') close();
              if (e.key === 'Tab') {
                e.preventDefault();
                cycleScope();
              }
              if (e.key === 'ArrowDown') {
                e.preventDefault();
                setCursor((c) => Math.min(c + 1, Math.max(0, visibleResults.length - 1)));
              }
              if (e.key === 'ArrowUp') {
                e.preventDefault();
                setCursor((c) => Math.max(0, c - 1));
              }
              if (e.key === 'Enter') {
                e.preventDefault();
                execute(visibleResults[cursor]);
              }
            }}
            placeholder="搜索设置项、对话与任务记录、扩展或命令…"
            className="w-full bg-transparent text-[14px] text-[var(--text-primary)] outline-none placeholder:text-[var(--text-disabled)]"
          />
          <span className="shrink-0 text-[10px] text-[var(--text-disabled)]">Tab 切换范围</span>
        </div>

        <div className="flex flex-wrap items-center gap-1 border-b border-[var(--border-subtle)] px-3 py-2">
          {SCOPES.map((item) => {
            const active = scope === item.id;
            return (
              <button
                key={item.id}
                type="button"
                onClick={() => {
                  setScope(item.id);
                  setCursor(0);
                  inputRef.current?.focus();
                }}
                className={`flex h-7 items-center gap-1.5 rounded-[7px] px-2.5 text-[12px] transition-colors ${
                  active
                    ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                    : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                }`}
              >
                <span>{item.label}</span>
                <span className="text-[10px] text-[var(--text-disabled)]">{counts[item.id]}</span>
              </button>
            );
          })}
        </div>

        <div className="max-h-[360px] overflow-y-auto p-1.5">
          {scope === 'records' && !health.reachable ? (
            <div className="px-3 py-8 text-center text-[13px] text-[var(--text-secondary)]">
              Core 未连接，无法检索对话与任务记录。
            </div>
          ) : visibleResults.length === 0 ? (
            <div className="px-3 py-8 text-center text-[13px] text-[var(--text-secondary)]">
              {loadingDynamic ? '正在加载记录与扩展…' : '没有匹配的结果'}
            </div>
          ) : (
            visibleResults.map((item, idx) => {
              const Icon = item.icon;
              const selected = idx === cursor;
              return (
                <button
                  key={item.id}
                  type="button"
                  onMouseEnter={() => setCursor(idx)}
                  onClick={() => execute(item)}
                  className={`flex w-full items-center justify-between gap-3 rounded-[8px] px-3 py-2 text-left text-[13px] ${
                    selected ? 'bg-[var(--bg-selected)] text-[var(--text-primary)]' : 'text-[var(--text-secondary)]'
                  }`}
                >
                  <span className="flex min-w-0 items-center gap-2.5">
                    <Icon size={15} strokeWidth={1.75} className="shrink-0" />
                    <span className="min-w-0">
                      <span className="block truncate text-[var(--text-primary)]">{item.title}</span>
                      {item.subtitle && <span className="block truncate text-[11px] text-[var(--text-secondary)]">{item.subtitle}</span>}
                    </span>
                  </span>
                  <span className="shrink-0 text-[11px] text-[var(--text-disabled)]">{item.badge}</span>
                </button>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
}
