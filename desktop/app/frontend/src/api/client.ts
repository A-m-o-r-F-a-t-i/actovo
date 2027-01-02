import type {
  CoreResponse,
  HealthSnapshot,
  RuntimeState,
  ServiceStatus,
  ToolchainInstallResult,
  ToolchainStatus,
  TunnelStatus,
  UIPreferences,
} from '../types/actovo';
import { version } from '../../package.json';

export const desktopVersion = version;

export interface FRPOptions {
  server_host: string;
  server_port: number;
  public_url: string;
  token_file: string;
}

export const defaultFRPOptions: FRPOptions = { server_host: '', server_port: 7000, public_url: '', token_file: '' };

export interface GoalStatus {
  enabled: boolean;
  message: string;
  sent: number;
}

interface WailsAppBindings {
  GetRuntimeState: () => Promise<RuntimeState>;
  GetUIPreferences: () => Promise<UIPreferences>;
  SaveUIPreferences: (prefs: UIPreferences) => Promise<UIPreferences>;
  CheckCoreHealth: () => Promise<HealthSnapshot>;
  GetServiceStatus: () => Promise<ServiceStatus>;
  ControlService: (action: 'start' | 'restart' | 'stop') => Promise<HealthSnapshot>;
  SetAutostart: (enabled: boolean) => Promise<ServiceStatus>;
  SelectExtensionArchive: () => Promise<string>;
  SelectExtensionDirectory: () => Promise<string>;
  DetectLocalToolchains: () => Promise<ToolchainStatus>;
  InstallLocalToolchain: (tool: string) => Promise<ToolchainInstallResult>;
  CoreRequest: (method: string, path: string, bodyJSON: string) => Promise<CoreResponse>;
  ControlTunnel: (action: 'status' | 'start' | 'stop' | 'regenerate', provider: string, options: FRPOptions) => Promise<TunnelStatus>;
  ConfigureNamedCloudflareTunnel: (serverURL: string, token: string) => Promise<TunnelStatus>;
  CopyText: (text: string) => Promise<void>;
  OpenURL: (url: string) => Promise<void>;
  RevealInFileManager: (path: string) => Promise<void>;
  StartGoalMode: (id: string, port: number, pageURL: string) => Promise<GoalStatus>;
  GoalStatus: (id: string) => Promise<GoalStatus>;
  StopGoalMode: (id: string) => Promise<void>;
  WindowMinimise: () => Promise<void>;
  WindowToggleMaximise: () => Promise<void>;
  WindowClose: () => Promise<void>;
  QuitApp: () => Promise<void>;
  IsStatusWindow: () => Promise<boolean>;
  OpenCompanionWindow: () => Promise<void>;
}

declare global {
  interface Window {
    go?: {
      main?: {
        App?: WailsAppBindings;
      };
    };
    runtime?: {
      EventsOn?: (eventName: string, callback: (...data: unknown[]) => void) => () => void;
    };
  }
}

const PREFS_STORAGE_KEY = 'actovo.ui.preferences';

const defaultPrefs: UIPreferences = {
  theme: 'dark',
  density: 'comfortable',
  language: 'zh-CN',
  sidebar_collapsed: false,
  show_goal_mode: false,
};

const fallbackRuntime: RuntimeState = {
  runtime_root: '',
  core_home: '~/.actovo',
  config_path: '~/.actovo/config.toml',
  listen_port: 8765,
  local_origin: 'http://127.0.0.1:8765',
  local_mcp_url: 'http://127.0.0.1:8765/mcp',
  version: desktopVersion,
  platform: 'web-preview',
  arch: 'unknown',
};

function bindings(): WailsAppBindings | null {
  return window.go?.main?.App ?? null;
}

export const desktopApi = {
  async isStatusWindow(): Promise<boolean> {
    return (await bindings()?.IsStatusWindow()) ?? false;
  },

  async openCompanionWindow(): Promise<void> {
    await bindings()?.OpenCompanionWindow();
  },

  isNativeShell(): boolean {
    return bindings() !== null;
  },

  async getRuntimeState(): Promise<RuntimeState> {
    const app = bindings();
    if (app) return app.GetRuntimeState();
    return fallbackRuntime;
  },

  async getUIPreferences(): Promise<UIPreferences> {
    const app = bindings();
    if (app) return app.GetUIPreferences();
    try {
      const raw = localStorage.getItem(PREFS_STORAGE_KEY);
      if (raw) return { ...defaultPrefs, ...JSON.parse(raw) };
    } catch {
      // 忽略本地预览缓存解析失败，回退默认值。
    }
    return defaultPrefs;
  },

  async saveUIPreferences(prefs: UIPreferences): Promise<UIPreferences> {
    const app = bindings();
    if (app) return app.SaveUIPreferences(prefs);
    localStorage.setItem(PREFS_STORAGE_KEY, JSON.stringify(prefs));
    return prefs;
  },

  async checkCoreHealth(): Promise<HealthSnapshot> {
    const app = bindings();
    if (app) return app.CheckCoreHealth();
    return {
      reachable: false,
      status: 'offline',
      version: desktopVersion,
      latency_ms: 0,
      error: '浏览器预览模式未连接本机 Core',
    };
  },

  async getServiceStatus(): Promise<ServiceStatus> {
    const app = bindings();
    if (app) return app.GetServiceStatus();
    return {
      running: false,
      healthy: false,
      startup_enabled: false,
      supported: false,
      error: '浏览器预览模式不支持管理本机服务',
    };
  },

  async controlService(action: 'start' | 'restart' | 'stop'): Promise<HealthSnapshot> {
    const app = bindings();
    if (!app) throw new Error('浏览器预览模式无法管理本机 Core');
    return app.ControlService(action);
  },

  async setAutostart(enabled: boolean): Promise<ServiceStatus> {
    const app = bindings();
    if (!app) throw new Error('浏览器预览模式无法修改开机自启动');
    return app.SetAutostart(enabled);
  },

  async selectExtensionArchive(): Promise<string> {
    const app = bindings();
    if (!app) throw new Error('请在 ACTOVO 桌面应用中选择压缩包');
    return app.SelectExtensionArchive();
  },

  async selectExtensionDirectory(): Promise<string> {
    const app = bindings();
    if (!app) throw new Error('请在 ACTOVO 桌面应用中选择本地目录');
    return app.SelectExtensionDirectory();
  },

  async detectLocalToolchains(): Promise<ToolchainStatus> {
    const app = bindings();
    if (!app) return { items: {} };
    return app.DetectLocalToolchains();
  },

  async installLocalToolchain(tool: string): Promise<ToolchainInstallResult> {
    const app = bindings();
    if (!app) {
      return {
        tool,
        installed: false,
        output: '',
        error: '请在 ACTOVO 桌面应用中自动安装本机依赖',
        status: { items: {} },
      };
    }
    return app.InstallLocalToolchain(tool);
  },

  openURL(url: string): void {
    const app = bindings();
    if (app) {
      void app.OpenURL(url);
      return;
    }
    window.open(url, '_blank', 'noopener,noreferrer');
  },

  async coreRequest(method: string, path: string, body?: unknown): Promise<CoreResponse> {
    const app = bindings();
    const payload = body === undefined ? '' : JSON.stringify(body);
    if (app) return app.CoreRequest(method, path, payload);
    return { ok: false, status: 0, body: '', error: 'preview_mode' };
  },

  async controlTunnel(action: 'status' | 'start' | 'stop' | 'regenerate', provider = '', options = defaultFRPOptions): Promise<TunnelStatus> {
    const app = bindings();
    if (!app) throw new Error('浏览器预览模式无法管理本机隧道');
    return app.ControlTunnel(action, provider, options);
  },

  async configureNamedCloudflareTunnel(serverURL: string, token: string): Promise<TunnelStatus> {
    const app = bindings();
    if (!app) throw new Error('浏览器预览模式无法配置固定隧道');
    return app.ConfigureNamedCloudflareTunnel(serverURL, token);
  },

  async copyText(text: string): Promise<boolean> {
    const app = bindings();
    try {
      if (app) {
        await app.CopyText(text);
        return true;
      }
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      return false;
    }
  },

  async revealInFileManager(path: string): Promise<void> {
    const app = bindings();
    if (!app) throw new Error('请在 ACTOVO 桌面应用中定位文件');
    await app.RevealInFileManager(path);
  },

  async startGoalMode(id: string, port: number, pageURL: string): Promise<GoalStatus> {
    const app = bindings();
    if (!app) throw new Error('请在 ACTOVO 桌面应用中绑定目标');
    return app.StartGoalMode(id, port, pageURL);
  },

  async goalStatus(id: string): Promise<GoalStatus | undefined> {
    return bindings()?.GoalStatus(id);
  },

  async stopGoalMode(id: string): Promise<void> {
    await bindings()?.StopGoalMode(id);
  },

  minimise(): void {
    bindings()?.WindowMinimise();
  },

  toggleMaximise(): void {
    bindings()?.WindowToggleMaximise();
  },

  close(): void {
    bindings()?.WindowClose();
  },

  quit(): void {
    bindings()?.QuitApp();
  },
};
