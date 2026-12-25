import { useState } from 'react';
import { BookOpen, Inbox, Laptop, ListTodo, RefreshCw, Server } from 'lucide-react';
import { useAppStore } from '../store/useAppStore';
import type { DeviceMode, PeerDeviceItem, RecallSection } from '../types/actovo';

const RECALL_SECTIONS: Array<{ id: RecallSection; label: string; icon: typeof BookOpen }> = [
  { id: 'library', label: '知识', icon: BookOpen },
  { id: 'tasks', label: '全部设备任务', icon: ListTodo },
  { id: 'inbox', label: '收集箱', icon: Inbox },
  { id: 'host', label: '主机管理', icon: Server },
];

export function DevicesView() {
  const sidebarCollapsed = useAppStore((s) => s.prefs.sidebar_collapsed);
  const mode = useAppStore((s) => s.deviceMode);
  const setMode = useAppStore((s) => s.setDeviceMode);
  const recallSection = useAppStore((s) => s.recallSection);
  const setRecallSection = useAppStore((s) => s.setRecallSection);
  const selectedDeviceId = useAppStore((s) => s.selectedDeviceId);
  const setSelectedDeviceId = useAppStore((s) => s.setSelectedDeviceId);
  const health = useAppStore((s) => s.health);

  const [devices] = useState<PeerDeviceItem[]>([
    {
      id: 'local',
      name: '本机设备',
      platform: 'windows',
      status: health.reachable ? 'online' : 'offline',
      activeTasks: 0,
      isLocal: true,
    },
  ]);

  const modes: Array<{ id: DeviceMode; label: string }> = [
    { id: 'tasks', label: '任务' },
    { id: 'graph', label: '连接图' },
    { id: 'recall', label: 'Recall' },
  ];

  return (
    <div className="flex min-w-0 flex-1 overflow-hidden">
      {/* 第二侧栏：按计划 20.7.1，Recall 模式下切换为知识分类，否则为唯一设备列表 */}
      {!sidebarCollapsed && (
        <aside
          aria-label={mode === 'recall' ? 'Recall 分类' : '设备列表'}
          className="flex h-full w-[260px] shrink-0 flex-col border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-3"
        >
          <h2 className="px-2 pb-3 pt-1 text-[14px] font-semibold text-[var(--text-primary)]">
            {mode === 'recall' ? 'Recall' : '设备'}
          </h2>

          {mode === 'recall' ? (
            <div className="space-y-0.5">
              {RECALL_SECTIONS.map(({ id, label, icon: Icon }) => {
                const active = recallSection === id;
                return (
                  <button
                    key={id}
                    type="button"
                    onClick={() => setRecallSection(id)}
                    className={`flex h-9 w-full items-center gap-2.5 rounded-[8px] px-2.5 text-[13px] ${
                      active
                        ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                        : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                    }`}
                  >
                    <Icon size={15} strokeWidth={1.75} />
                    <span>{label}</span>
                  </button>
                );
              })}
            </div>
          ) : (
            <div className="space-y-0.5">
              <button
                type="button"
                onClick={() => setSelectedDeviceId('all')}
                className={`flex h-9 w-full items-center justify-between rounded-[8px] px-2.5 text-[13px] ${
                  selectedDeviceId === 'all'
                    ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                    : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                }`}
              >
                <span>全部设备</span>
                <span className="text-[11px] text-[var(--text-secondary)]">{devices.length}</span>
              </button>
              {devices.map((device) => (
                <button
                  key={device.id}
                  type="button"
                  onClick={() => setSelectedDeviceId(device.id)}
                  className={`flex h-9 w-full items-center justify-between gap-2 rounded-[8px] px-2.5 text-[13px] ${
                    selectedDeviceId === device.id
                      ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                      : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                  }`}
                >
                  <span className="flex min-w-0 items-center gap-2">
                    <Laptop size={14} className="shrink-0 text-[var(--text-secondary)]" />
                    <span className="truncate">{device.name}</span>
                  </span>
                  <span
                    className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                      device.status === 'online' ? 'bg-[var(--status-ok)]' : 'bg-[var(--text-disabled)]'
                    }`}
                  />
                </button>
              ))}
            </div>
          )}
        </aside>
      )}

      <main className="flex flex-1 flex-col overflow-hidden bg-[var(--bg-content)]">
        <div className="flex h-[54px] shrink-0 items-center justify-between border-b border-[var(--border-subtle)] px-8">
          <div className="flex items-center gap-1 rounded-[8px] bg-[var(--bg-subtle)] p-1">
            {modes.map((m) => (
              <button
                key={m.id}
                type="button"
                onClick={() => setMode(m.id)}
                className={`rounded-[6px] px-3 py-1 text-[13px] transition-colors ${
                  mode === m.id
                    ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                    : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                }`}
              >
                {m.label}
              </button>
            ))}
          </div>

          <button
            type="button"
            className="flex h-8 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
          >
            <RefreshCw size={13} />
            刷新
          </button>
        </div>

        <div className="flex-1 overflow-y-auto px-8 py-6">
          <div className="mx-auto max-w-[920px]">
            {mode === 'tasks' && (
              <div className="rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-5 py-12 text-center text-[13px] text-[var(--text-secondary)]">
                当前范围暂无运行中或待处理任务
              </div>
            )}

            {mode === 'graph' && (
              <div className="space-y-4">
                <div className="flex h-[260px] items-center justify-center rounded-[12px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
                  <div className="flex flex-col items-center gap-2 rounded-[10px] border border-[var(--accent-action)] bg-[var(--bg-subtle)] px-5 py-3">
                    <Laptop size={20} className="text-[var(--accent-action)]" />
                    <span className="text-[13px] font-medium text-[var(--text-primary)]">本机设备</span>
                    <span className="text-[11px] text-[var(--text-secondary)]">
                      {health.reachable ? '在线' : '未连接'}
                    </span>
                  </div>
                </div>
                <div className="text-[13px] text-[var(--text-secondary)]">
                  当前尚未添加其他互联设备，可在“设置 → 设备互联”中按需开启。
                </div>
              </div>
            )}

            {mode === 'recall' && (
              <div className="rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-5 py-12 text-center text-[13px] text-[var(--text-secondary)]">
                {RECALL_SECTIONS.find((s) => s.id === recallSection)?.label} · 尚未连接 Recall 主机
              </div>
            )}
          </div>
        </div>
      </main>
    </div>
  );
}
