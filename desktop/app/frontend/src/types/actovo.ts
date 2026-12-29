export type PrimaryRoute = 'tasks' | 'kanban' | 'undo' | 'extensions' | 'devices' | 'connect' | 'settings';

export type ExtensionSection = 'plugins' | 'skills' | 'mcp' | 'agents' | 'cua';

export type DeviceMode = 'tasks' | 'graph' | 'recall';
export type RecallSection = 'library' | 'tasks' | 'inbox' | 'host';

export type ConnectClient =
  | 'chatgpt-web'
  | 'claude-web'
  | 'gemini-web'
  | 'meta-muse'
  | 'codex'
  | 'claude-code'
  | 'cursor'
  | 'generic-mcp'
  | 'agent-prompt';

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
  admin_port?: number;
  local_origin: string;
  local_mcp_url: string;
  version: string;
  platform: string;
  arch: string;
}

export interface TunnelStatus {
  provider: 'cloudflared' | 'tailscale_funnel' | 'frp' | 'ssh_reverse' | 'secure_relay' | 'none';
  active: boolean;
  publicUrl: string;
  latencyMs: number;
  uptimeSec: number;
  lastError?: string;
}

export interface PairingCodeState {
  code: string;
  expiresAt: string;
  ttlSeconds: number;
  scope: 'mcp:read' | 'mcp:write';
}

export interface OAuthSessionItem {
  grant_id: string;
  client_id: string;
  client_name: string;
  resource: string;
  issued_at: number;
  expires_at: number;
  redirect_host?: string;
}

export interface ApprovalRequest {
  requestId: string;
  toolName: string;
  riskLevel: 'read' | 'write' | 'destructive';
  summary: string;
  commandOrPath: string;
  diffPreview?: string;
  createdAt: string;
  ttlSec: number;
}

export interface FileSnapshotFileItem {
  path: string;
  existed_before: boolean;
  action: 'create' | 'modify' | 'delete' | 'move';
  move_from?: string;
}

export interface FileSnapshotEntry {
  id: string;
  workspace_root: string;
  operation: string;
  timestamp: string;
  undone: boolean;
  files: FileSnapshotFileItem[];
}

export interface QuarantineToolItem {
  server_id: string;
  tool_name: string;
  definition_sha256: string;
  last_seen_hash: string;
  status: 'pending' | 'approved' | 'drifted';
  updated_at: string;
}

export type KanbanColumn = 'backlog' | 'running' | 'waiting_approval' | 'review_diff' | 'done';

export interface KanbanTaskItem {
  id: string;
  title: string;
  column: KanbanColumn;
  branch?: string;
  worktreePath?: string;
  diffSummary?: string;
  updatedAt: string;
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
