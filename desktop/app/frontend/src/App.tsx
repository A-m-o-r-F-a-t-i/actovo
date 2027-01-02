import { useEffect, useState } from 'react';
import { desktopApi } from './api/client';
import { ApprovalOverlay } from './components/ApprovalOverlay';
import { AppTopBar } from './components/AppTopBar';
import { CommandPalette } from './components/CommandPalette';
import { StatusToolbar } from './components/StatusToolbar';
import { NavRail } from './components/NavRail';
import { useAppStore } from './store/useAppStore';
import type { ApprovalRequest } from './types/actovo';
import { ConnectView } from './views/ConnectView';
import { DevicesView } from './views/DevicesView';
import { ExtensionsView } from './views/ExtensionsView';
import { SettingsView } from './views/SettingsView';
import { TasksView } from './views/TasksView';
import { UndoHistoryView } from './views/UndoHistoryView';

export default function App({ statusWindow }: { statusWindow: boolean }) {
  const primary = useAppStore((s) => s.primary);
  const bootstrap = useAppStore((s) => s.bootstrap);
  const refreshRuntime = useAppStore((s) => s.refreshRuntime);
  const refreshHealth = useAppStore((s) => s.refreshHealth);
  const refreshServiceStatus = useAppStore((s) => s.refreshServiceStatus);
  const health = useAppStore((s) => s.health);
  const setCommandPaletteOpen = useAppStore((s) => s.setCommandPaletteOpen);
  const toggleSidebar = useAppStore((s) => s.toggleSidebar);
  const navigate = useAppStore((s) => s.navigate);
  const goBack = useAppStore((s) => s.goBack);
  const goForward = useAppStore((s) => s.goForward);
  const [approvalQueue, setApprovalQueue] = useState<ApprovalRequest[]>([]);
  const [approvalError, setApprovalError] = useState('');

  useEffect(() => {
    if (!desktopApi.isNativeShell() || !health.reachable) return;
    let disposed = false;
    let timer: number | undefined;
    const refresh = async () => {
      try {
        const response = await desktopApi.coreRequest('GET', '/internal/runtime/approvals?status=pending&limit=200');
        if (disposed || !response.ok) return;
        const body = JSON.parse(response.body) as { approvals: {
          approval_id: string; tool: string; operation: string; reason: string; summary?: string;
          scope_description: string; created_at: string; expires_at: string; approval_reviewer?: string;
        }[] };
        const pending = body.approvals.filter((item) => !item.approval_reviewer || item.approval_reviewer === 'user');
        pending.sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at) || a.approval_id.localeCompare(b.approval_id));
        const current = pending[0];
        let fixedRequest = '';
        if (current) {
          const detail = await desktopApi.coreRequest('GET', '/internal/runtime/approvals/' + encodeURIComponent(current.approval_id));
          if (detail.ok) fixedRequest = (JSON.parse(detail.body) as { fixed_request?: string }).fixed_request ?? '';
        }
        if (disposed) return;
        setApprovalQueue(pending.map((item) => ({
          requestId: item.approval_id,
          toolName: item.tool,
          riskLevel: item.operation === 'read' ? 'read' : 'destructive',
          summary: item.summary || item.reason,
          commandOrPath: item.approval_id === current?.approval_id && fixedRequest ? fixedRequest : item.scope_description,
          createdAt: item.created_at,
          ttlSec: Math.max(0, Math.floor((Date.parse(item.expires_at) - Date.now()) / 1000)),
        })));
      } catch {
        if (!disposed) setApprovalError('暂时无法读取审批请求。');
      } finally {
        if (!disposed) timer = window.setTimeout(() => void refresh(), 2000);
      }
    };
    void refresh();
    return () => {
      disposed = true;
      window.clearTimeout(timer);
    };
  }, [health.reachable]);

  useEffect(() => {
    void bootstrap();
    const timer = window.setInterval(() => void refreshHealth(), 10000);
    const unsubscribe = window.runtime?.EventsOn?.('core:health-changed', () => {
      void refreshRuntime();
      void refreshHealth();
      void refreshServiceStatus();
    });
    return () => {
      window.clearInterval(timer);
      unsubscribe?.();
    };
  }, [bootstrap, refreshHealth, refreshRuntime, refreshServiceStatus]);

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
    if (statusWindow) return;
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [goBack, goForward, navigate, setCommandPaletteOpen, statusWindow, toggleSidebar]);

  const handleApprovalDecision = async (requestId: string, decision: 'allow_once' | 'deny') => {
    setApprovalError('');
    try {
      const action = decision === 'deny' ? 'reject' : 'approve';
      const response = await desktopApi.coreRequest('POST', '/internal/runtime/approvals/' + encodeURIComponent(requestId) + '/' + action, {});
      if (!response.ok) {
        setApprovalError('审批提交失败，请重试。');
        return;
      }
      setApprovalQueue((previous) => previous.filter((item) => item.requestId !== requestId));
    } catch {
      setApprovalError('审批提交失败，请重试。');
    }
  };

  if (statusWindow) return <StatusToolbar pendingApprovals={health.reachable ? approvalQueue.length : 0} coreReachable={health.reachable} />;

  return (
    <div className="flex h-full w-full flex-col overflow-hidden bg-[var(--bg-window)] text-[var(--text-primary)]">
      <AppTopBar />
      <div className="flex min-h-0 flex-1 overflow-hidden">
        <NavRail />
        {primary === 'tasks' && <TasksView />}
        {primary === 'undo' && <UndoHistoryView />}
        {primary === 'extensions' && <ExtensionsView />}
        {primary === 'devices' && <DevicesView />}
        {primary === 'connect' && <ConnectView />}
        {primary === 'settings' && <SettingsView />}
      </div>
      <CommandPalette />
      <ApprovalOverlay queue={approvalQueue} error={approvalError} onDecision={handleApprovalDecision} />
    </div>
  );
}
