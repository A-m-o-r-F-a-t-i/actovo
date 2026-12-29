import { useEffect, useState } from 'react';
import { ApprovalOverlay } from './components/ApprovalOverlay';
import { AppTopBar } from './components/AppTopBar';
import { CommandPalette } from './components/CommandPalette';
import { FloatingPill } from './components/FloatingPill';
import { NavRail } from './components/NavRail';
import { useAppStore } from './store/useAppStore';
import type { ApprovalRequest } from './types/actovo';
import { ConnectView } from './views/ConnectView';
import { DevicesView } from './views/DevicesView';
import { ExtensionsView } from './views/ExtensionsView';
import { SettingsView } from './views/SettingsView';
import { TasksView } from './views/TasksView';
import { UndoHistoryView } from './views/UndoHistoryView';
import { WorkspaceKanbanView } from './views/WorkspaceKanbanView';

export default function App() {
  const primary = useAppStore((s) => s.primary);
  const bootstrap = useAppStore((s) => s.bootstrap);
  const refreshHealth = useAppStore((s) => s.refreshHealth);
  const health = useAppStore((s) => s.health);
  const setCommandPaletteOpen = useAppStore((s) => s.setCommandPaletteOpen);
  const toggleSidebar = useAppStore((s) => s.toggleSidebar);
  const navigate = useAppStore((s) => s.navigate);
  const goBack = useAppStore((s) => s.goBack);
  const goForward = useAppStore((s) => s.goForward);
  const [approvalQueue, setApprovalQueue] = useState<ApprovalRequest[]>([]);

  useEffect(() => {
    void bootstrap();
    const timer = window.setInterval(() => void refreshHealth(), 10000);
    return () => window.clearInterval(timer);
  }, [bootstrap, refreshHealth]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const mod = e.ctrlKey || e.metaKey;
      if (mod && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setCommandPaletteOpen(true);
      } else if (mod && e.key.toLowerCase() === 'b') {
        e.preventDefault();
        toggleSidebar();
      } else if (mod && e.key === ',') {
        e.preventDefault();
        navigate('settings');
      } else if (e.altKey && e.key === 'ArrowLeft') {
        e.preventDefault();
        goBack();
      } else if (e.altKey && e.key === 'ArrowRight') {
        e.preventDefault();
        goForward();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [goBack, goForward, navigate, setCommandPaletteOpen, toggleSidebar]);

  const handleApprovalDecision = (requestId: string) => {
    setApprovalQueue((prev) => prev.filter((item) => item.requestId !== requestId));
  };

  return (
    <div className="flex h-full w-full flex-col overflow-hidden bg-[var(--bg-window)] text-[var(--text-primary)]">
      <AppTopBar />
      <div className="flex min-h-0 flex-1 overflow-hidden">
        <NavRail />
        {primary === 'tasks' && <TasksView />}
        {primary === 'kanban' && <WorkspaceKanbanView />}
        {primary === 'undo' && <UndoHistoryView />}
        {primary === 'extensions' && <ExtensionsView />}
        {primary === 'devices' && <DevicesView />}
        {primary === 'connect' && <ConnectView />}
        {primary === 'settings' && <SettingsView />}
      </div>
      <CommandPalette />
      <ApprovalOverlay queue={approvalQueue} onDecision={handleApprovalDecision} />
      <FloatingPill pendingApprovals={approvalQueue.length} tunnelOnline={health.reachable} />
    </div>
  );
}
