import { useEffect } from 'react';
import { AppTopBar } from './components/AppTopBar';
import { CommandPalette } from './components/CommandPalette';
import { NavRail } from './components/NavRail';
import { useAppStore } from './store/useAppStore';
import { ConnectView } from './views/ConnectView';
import { DevicesView } from './views/DevicesView';
import { ExtensionsView } from './views/ExtensionsView';
import { SettingsView } from './views/SettingsView';
import { TasksView } from './views/TasksView';

export default function App() {
  const primary = useAppStore((s) => s.primary);
  const bootstrap = useAppStore((s) => s.bootstrap);
  const refreshHealth = useAppStore((s) => s.refreshHealth);
  const setCommandPaletteOpen = useAppStore((s) => s.setCommandPaletteOpen);
  const toggleSidebar = useAppStore((s) => s.toggleSidebar);
  const navigate = useAppStore((s) => s.navigate);
  const goBack = useAppStore((s) => s.goBack);
  const goForward = useAppStore((s) => s.goForward);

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

  return (
    <div className="flex h-full w-full flex-col overflow-hidden bg-[var(--bg-window)] text-[var(--text-primary)]">
      <AppTopBar />
      <div className="flex min-h-0 flex-1 overflow-hidden">
        <NavRail />
        {primary === 'tasks' && <TasksView />}
        {primary === 'extensions' && <ExtensionsView />}
        {primary === 'devices' && <DevicesView />}
        {primary === 'connect' && <ConnectView />}
        {primary === 'settings' && <SettingsView />}
      </div>
      <CommandPalette />
    </div>
  );
}
