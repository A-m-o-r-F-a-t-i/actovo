export type PrimaryRoute = 'tasks' | 'extensions' | 'devices' | 'connect' | 'settings';

export type ExtensionSection = 'plugins' | 'skills' | 'mcp' | 'agents' | 'cua';

export type DeviceMode = 'tasks' | 'graph' | 'recall';
export type RecallSection = 'library' | 'tasks' | 'inbox' | 'host';

export type ConnectClient = 'codex' | 'claude-code' | 'generic-mcp' | 'agent-prompt';

export type SettingsSection =
  | 'general'
  | 'appearance'
  | 'test-features'
  | 'runtime'
  | 'connection'
  | 'interconnect'
  | 'network'
  | 'permissions'
  | 'workspaces'
  | 'data'
  | 'updates'
  | 'logs'
  | 'about';

export interface RuntimeState {
  runtime_root: string;
  core_home: string;
  config_path: string;
  listen_port: number;
  local_origin: string;
  local_mcp_url: string;
  version: string;
  platform: string;
  arch: string;
}

export interface HealthSnapshot {
  reachable: boolean;
  status: 'running' | 'offline' | 'degraded' | string;
  version: string;
  latency_ms: number;
  error?: string;
}

export interface UIPreferences {
  theme: 'dark' | 'light' | 'system';
  density: 'comfortable' | 'compact';
  language: 'zh-CN' | 'en' | 'system';
  sidebar_collapsed: boolean;
  show_goal_mode: boolean;
}

export interface CoreResponse {
  ok: boolean;
  status: number;
  body: string;
  error?: string;
}

export interface ConversationItem {
  id: string;
  title: string;
  workspace: string;
  status: 'running' | 'waiting' | 'completed' | 'failed' | 'idle';
  updatedAt: string;
  pinned?: boolean;
  taskCount?: number;
}

export interface TimelineEventItem {
  id: string;
  kind: 'tool' | 'plan' | 'command' | 'file_mutation' | 'approval' | 'note';
  title: string;
  summary: string;
  status: 'done' | 'running' | 'failed' | 'pending';
  duration?: string;
  timestamp: string;
  argsPreview?: string;
  outputPreview?: string;
  isContinuationChain?: boolean;
  pageRange?: string;
  pageCount?: number;
}

export interface ExecutionGroupItem {
  id: string;
  timeRange: string;
  summary: string;
  status: 'running' | 'done' | 'failed' | 'waiting';
  eventCount: number;
  toolCount: number;
  planProgress?: string;
  events: TimelineEventItem[];
}

export interface PeerDeviceItem {
  id: string;
  name: string;
  platform: 'windows' | 'macos' | 'linux' | 'android';
  status: 'online' | 'offline';
  activeTasks: number;
  isRecallHost?: boolean;
  isLocal?: boolean;
}

export interface RouteSnapshot {
  primary: PrimaryRoute;
  extensionSection: ExtensionSection;
  deviceMode: DeviceMode;
  recallSection: RecallSection;
  connectClient: ConnectClient;
  settingsSection: SettingsSection;
  conversationId: string | null;
}
