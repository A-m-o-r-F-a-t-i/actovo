import { create } from 'zustand';
import { desktopApi, desktopVersion } from '../api/client';
import type {
  ConnectClient,
  DeviceMode,
  ExtensionSection,
  HealthSnapshot,
  PrimaryRoute,
  RecallSection,
  RouteSnapshot,
  RuntimeState,
  SearchScope,
  ServiceStatus,
  SettingsSection,
  TimelineEventItem,
  UIPreferences,
} from '../types/actovo';

function resolveTheme(theme: UIPreferences['theme']): 'dark' | 'light' {
  if (theme === 'system') {
    return window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  }
  return theme;
}

function applyThemeToDocument(theme: UIPreferences['theme']): void {
  document.documentElement.setAttribute('data-theme', resolveTheme(theme));
}

function snapshotOf(state: AppStore): RouteSnapshot {
  return {
    primary: state.primary,
    extensionSection: state.extensionSection,
    deviceMode: state.deviceMode,
    recallSection: state.recallSection,
    connectClient: state.connectClient,
    settingsSection: state.settingsSection,
    conversationId: state.activeConversationId,
  };
}

interface AppStore {
  initialized: boolean;
  runtime: RuntimeState | null;
  health: HealthSnapshot;
  serviceStatus: ServiceStatus | null;
  serviceBusy: boolean;
  serviceError: string;
  prefs: UIPreferences;

  primary: PrimaryRoute;
  extensionSection: ExtensionSection;
  deviceMode: DeviceMode;
  recallSection: RecallSection;
  connectClient: ConnectClient;
  settingsSection: SettingsSection;

  activeConversationId: string | null;
  selectedDeviceId: string;
  fileEditsOnly: boolean;
  selectedCall: TimelineEventItem | null;
  commandPaletteOpen: boolean;
  commandPaletteScope: SearchScope;
  highlightedSettingKey: string | null;

  history: RouteSnapshot[];
  historyIndex: number;

  bootstrap: () => Promise<void>;
  refreshRuntime: () => Promise<void>;
  refreshHealth: () => Promise<void>;
  refreshServiceStatus: () => Promise<void>;
  setAutostart: (enabled: boolean) => Promise<void>;
  controlService: (action: 'start' | 'restart' | 'stop') => Promise<void>;
  updatePrefs: (patch: Partial<UIPreferences>) => Promise<void>;

  navigate: (primary: PrimaryRoute) => void;
  setExtensionSection: (section: ExtensionSection) => void;
  setDeviceMode: (mode: DeviceMode) => void;
  setRecallSection: (section: RecallSection) => void;
  setConnectClient: (client: ConnectClient) => void;
  setSettingsSection: (section: SettingsSection) => void;

  setActiveConversation: (id: string | null) => void;
  setSelectedDeviceId: (id: string) => void;
  toggleFileEditsOnly: () => void;
  setSelectedCall: (call: TimelineEventItem | null) => void;
  toggleSidebar: () => void;
  setCommandPaletteOpen: (open: boolean) => void;
  setCommandPaletteScope: (scope: SearchScope) => void;
  openCommandPalette: (scope?: SearchScope) => void;
  setHighlightedSettingKey: (key: string | null) => void;

  goBack: () => void;
  goForward: () => void;
}

const initialRoute: RouteSnapshot = {
  primary: 'tasks',
  extensionSection: 'plugins',
  deviceMode: 'tasks',
  recallSection: 'library',
  connectClient: 'public-access',
  settingsSection: 'general',
  conversationId: null,
};

export const useAppStore = create<AppStore>((set, get) => ({
  initialized: false,
  runtime: null,
  health: { reachable: false, status: 'offline', version: desktopVersion, latency_ms: 0 },
  serviceStatus: null,
  serviceBusy: false,
  serviceError: '',
  prefs: {
    theme: 'dark',
    density: 'comfortable',
    language: 'zh-CN',
    sidebar_collapsed: false,
    show_goal_mode: false,
  },

  primary: 'tasks',
  extensionSection: 'plugins',
  deviceMode: 'tasks',
  recallSection: 'library',
  connectClient: 'public-access',
  settingsSection: 'general',

  activeConversationId: null,
  selectedDeviceId: 'all',
  fileEditsOnly: false,
  selectedCall: null,
  commandPaletteOpen: false,
  commandPaletteScope: 'all',
  highlightedSettingKey: null,

  history: [initialRoute],
  historyIndex: 0,

  bootstrap: async () => {
    const [runtime, prefs, health, serviceStatus] = await Promise.all([
      desktopApi.getRuntimeState(),
      desktopApi.getUIPreferences(),
      desktopApi.checkCoreHealth(),
      desktopApi.getServiceStatus(),
    ]);
    applyThemeToDocument(prefs.theme);
    set({ initialized: true, runtime, prefs, health, serviceStatus });
  },

  refreshRuntime: async () => {
    const runtime = await desktopApi.getRuntimeState();
    set({ runtime });
  },

  refreshHealth: async () => {
    const health = await desktopApi.checkCoreHealth();
    set({ health });
  },

  refreshServiceStatus: async () => {
    const serviceStatus = await desktopApi.getServiceStatus();
    set({ serviceStatus });
  },

  setAutostart: async (enabled) => {
    set({ serviceBusy: true, serviceError: '' });
    try {
      const serviceStatus = await desktopApi.setAutostart(enabled);
      set({ serviceStatus });
    } catch (err) {
      set({ serviceError: err instanceof Error ? err.message : String(err) });
      const serviceStatus = await desktopApi.getServiceStatus();
      set({ serviceStatus });
    } finally {
      set({ serviceBusy: false });
    }
  },

  controlService: async (action) => {
    set({ serviceBusy: true, serviceError: '' });
    try {
      const health = await desktopApi.controlService(action);
      const serviceStatus = await desktopApi.getServiceStatus();
      set({ health, serviceStatus });
    } catch (err) {
      set({ serviceError: err instanceof Error ? err.message : String(err) });
      const [health, serviceStatus] = await Promise.all([
        desktopApi.checkCoreHealth(),
        desktopApi.getServiceStatus(),
      ]);
      set({ health, serviceStatus });
    } finally {
      set({ serviceBusy: false });
    }
  },

  updatePrefs: async (patch) => {
    const next = { ...get().prefs, ...patch };
    applyThemeToDocument(next.theme);
    set({ prefs: next });
    const saved = await desktopApi.saveUIPreferences(next);
    set({ prefs: saved });
  },

  navigate: (primary) => {
    const current = get();
    if (current.primary === primary) return;
    const nextSnap: RouteSnapshot = { ...snapshotOf(current), primary };
    const nextHistory = [...current.history.slice(0, current.historyIndex + 1), nextSnap];
    set({
      primary,
      selectedCall: null,
      history: nextHistory,
      historyIndex: nextHistory.length - 1,
    });
  },

  setExtensionSection: (extensionSection) => set({ extensionSection }),
  setDeviceMode: (deviceMode) => set({ deviceMode }),
  setRecallSection: (recallSection) => set({ recallSection }),
  setConnectClient: (connectClient) => set({ connectClient }),
  setSettingsSection: (settingsSection) => set({ settingsSection }),

  setActiveConversation: (activeConversationId) => set({ activeConversationId, selectedCall: null }),
  setSelectedDeviceId: (selectedDeviceId) => set({ selectedDeviceId }),
  toggleFileEditsOnly: () => set((s) => ({ fileEditsOnly: !s.fileEditsOnly })),
  setSelectedCall: (selectedCall) => set({ selectedCall }),
  toggleSidebar: () => {
    const next = !get().prefs.sidebar_collapsed;
    void get().updatePrefs({ sidebar_collapsed: next });
  },
  setCommandPaletteOpen: (commandPaletteOpen) => set({ commandPaletteOpen }),
  setCommandPaletteScope: (commandPaletteScope) => set({ commandPaletteScope }),
  openCommandPalette: (scope) =>
    set((s) => ({
      commandPaletteOpen: true,
      commandPaletteScope: scope ?? s.commandPaletteScope,
    })),
  setHighlightedSettingKey: (highlightedSettingKey) => set({ highlightedSettingKey }),

  goBack: () => {
    const { historyIndex, history } = get();
    if (historyIndex <= 0) return;
    const target = history[historyIndex - 1];
    set({
      primary: target.primary,
      extensionSection: target.extensionSection,
      deviceMode: target.deviceMode,
      recallSection: target.recallSection,
      connectClient: target.connectClient,
      settingsSection: target.settingsSection,
      activeConversationId: target.conversationId,
      historyIndex: historyIndex - 1,
    });
  },

  goForward: () => {
    const { historyIndex, history } = get();
    if (historyIndex >= history.length - 1) return;
    const target = history[historyIndex + 1];
    set({
      primary: target.primary,
      extensionSection: target.extensionSection,
      deviceMode: target.deviceMode,
      recallSection: target.recallSection,
      connectClient: target.connectClient,
      settingsSection: target.settingsSection,
      activeConversationId: target.conversationId,
      historyIndex: historyIndex + 1,
    });
  },
}));
