import type { ConnectClient, DeviceMode, ExtensionSection, PrimaryRoute, SettingsSection } from '../types/actovo';

export interface SearchSettingEntry {
  settingKey: string;
  section: SettingsSection;
  sectionLabel: string;
  label: string;
  description: string;
  keywords: string[];
}

export interface SearchCommandEntry {
  id: string;
  label: string;
  group: string;
  keywords: string[];
  primary?: PrimaryRoute;
  extensionSection?: ExtensionSection;
  deviceMode?: DeviceMode;
  connectClient?: ConnectClient;
  settingsSection?: SettingsSection;
  action?: 'toggle-theme' | 'toggle-sidebar' | 'restart-core';
}

// 覆盖 SettingsView.tsx 全部 13 个分组及具体设置项，支持中英文别名检索并精准定位高亮。
export const SEARCH_SETTINGS_ITEMS: SearchSettingEntry[] = [
  {
    settingKey: 'general.language',
    section: 'general',
    sectionLabel: '常规',
    label: '界面语言',
    description: '切换桌面界面显示语言（简体中文 / English / 跟随系统）',
    keywords: ['语言', '中文', 'english', 'language', 'locale', 'i18n', '常规', 'general'],
  },
  {
    settingKey: 'general.autostart',
    section: 'general',
    sectionLabel: '常规',
    label: '开机自启动',
    description: '登录系统时自动在后台启动 ACTOVO Core 与托盘',
    keywords: ['开机', '自启', '自启动', '启动项', '登录启动', 'autostart', 'startup', 'boot', '托盘'],
  },
  {
    settingKey: 'general.default-page',
    section: 'general',
    sectionLabel: '常规',
    label: '默认启动页面',
    description: '启动 ACTOVO 时打开的首屏',
    keywords: ['默认', '启动页', '首屏', 'home', 'default page', '任务'],
  },
  {
    settingKey: 'appearance.theme',
    section: 'appearance',
    sectionLabel: '外观',
    label: '主题',
    description: '纯中性炭黑深色与暖白浅色（深色 / 浅色 / 跟随系统）',
    keywords: ['主题', '外观', '深色', '浅色', '暗色', '亮色', '夜间', 'dark', 'light', 'theme', 'appearance'],
  },
  {
    settingKey: 'appearance.density',
    section: 'appearance',
    sectionLabel: '外观',
    label: '界面密度',
    description: '控制执行消息集折叠组头高度（常规 / 紧凑）',
    keywords: ['密度', '紧凑', '宽松', '高度', 'spacing', 'compact', 'comfortable', 'density'],
  },
  {
    settingKey: 'test-features.goal-mode',
    section: 'test-features',
    sectionLabel: '测试功能',
    label: '显示目标模式',
    description: '开启后在运行中的任务输入区显示目标模式开关',
    keywords: ['测试', '实验', '目标模式', 'goal', 'beta', 'test'],
  },
  {
    settingKey: 'runtime.status',
    section: 'runtime',
    sectionLabel: 'Core 与运行环境',
    label: 'Core 服务状态',
    description: '查看、启动或重启本机 ACTOVO Core 服务',
    keywords: ['core', '服务', '状态', '启动', '重启', '在线', '离线', '健康', 'health', 'service', 'restart'],
  },
  {
    settingKey: 'runtime.origin',
    section: 'runtime',
    sectionLabel: 'Core 与运行环境',
    label: '本机监听地址',
    description: 'ACTOVO Core 本地 HTTP 监听地址与端口',
    keywords: ['地址', '端口', '监听', 'port', 'origin', 'http', '127.0.0.1', 'localhost', '8765'],
  },
  {
    settingKey: 'runtime.config-path',
    section: 'runtime',
    sectionLabel: 'Core 与运行环境',
    label: '配置文件路径',
    description: '本机 config.toml 配置文件所在路径',
    keywords: ['配置', '文件', '路径', 'config', 'toml', 'config.toml'],
  },
  {
    settingKey: 'runtime.root',
    section: 'runtime',
    sectionLabel: 'Core 与运行环境',
    label: '运行时目录',
    description: 'ACTOVO 运行时与二进制安装目录',
    keywords: ['运行', '目录', '安装路径', 'runtime', 'root', 'folder'],
  },
  {
    settingKey: 'connection.overview',
    section: 'connection',
    sectionLabel: '连接与绑定',
    label: '连接与绑定',
    description: '管理客户端 OAuth 绑定与本机访问令牌配置',
    keywords: ['连接', '绑定', '配对', 'oauth', 'token', 'bearer', 'connection'],
  },
  {
    settingKey: 'interconnect.overview',
    section: 'interconnect',
    sectionLabel: '设备互联',
    label: '设备互联设置',
    description: '配置跨设备互联与远端节点信任策略',
    keywords: ['设备', '互联', '安卓', '手机', '远端', 'peer', 'android', 'device'],
  },
  {
    settingKey: 'network.overview',
    section: 'network',
    sectionLabel: '网络与代理',
    label: '网络与代理',
    description: '管理公网隧道与代理相关配置',
    keywords: ['网络', '代理', '隧道', 'frp', 'tailscale', 'proxy', 'network', 'tunnel'],
  },
  {
    settingKey: 'permissions.no-wipe-root',
    section: 'permissions',
    sectionLabel: '权限与审批',
    label: '禁止清空整盘或系统根目录',
    description: '系统破坏硬保护（本机安全默认）',
    keywords: ['权限', '审批', '保护', '安全', '根目录', 'permission', 'security'],
  },
  {
    settingKey: 'permissions.no-format',
    section: 'permissions',
    sectionLabel: '权限与审批',
    label: '禁止格式化系统或启动分区',
    description: '系统破坏硬保护（本机安全默认）',
    keywords: ['格式化', '分区', '保护', '权限', 'format'],
  },
  {
    settingKey: 'permissions.no-raw-disk',
    section: 'permissions',
    sectionLabel: '权限与审批',
    label: '禁止覆写原始块设备',
    description: '系统破坏硬保护（本机安全默认）',
    keywords: ['块设备', '覆写', '磁盘', '权限', 'disk'],
  },
  {
    settingKey: 'permissions.no-bulk-system',
    section: 'permissions',
    sectionLabel: '权限与审批',
    label: '禁止批量破坏系统关键目录',
    description: '系统破坏硬保护（本机安全默认）',
    keywords: ['系统目录', '批量', '删除', '保护', '权限'],
  },
  {
    settingKey: 'workspaces.overview',
    section: 'workspaces',
    sectionLabel: '工作区与数据路径',
    label: '工作区与数据路径',
    description: '查看与管理受控工作区及数据存储目录',
    keywords: ['工作区', '数据', '路径', 'workspace', 'path', '目录'],
  },
  {
    settingKey: 'data.overview',
    section: 'data',
    sectionLabel: '数据与导入',
    label: '数据与导入',
    description: '管理数据备份、导入与清理选项',
    keywords: ['数据', '导入', '导出', '备份', 'data', 'import', 'export'],
  },
  {
    settingKey: 'updates.overview',
    section: 'updates',
    sectionLabel: '更新',
    label: '更新',
    description: '检查与管理 ACTOVO 版本更新',
    keywords: ['更新', '升级', '新版本', 'update', 'upgrade', 'release'],
  },
  {
    settingKey: 'logs.overview',
    section: 'logs',
    sectionLabel: '日志与诊断',
    label: '日志与诊断',
    description: '查看运行时日志与诊断信息',
    keywords: ['日志', '诊断', '错误', '排查', 'log', 'debug', 'diagnostic'],
  },
  {
    settingKey: 'about.name',
    section: 'about',
    sectionLabel: '关于',
    label: '产品名称',
    description: 'ACTOVO',
    keywords: ['关于', '产品', '名称', 'about', 'actovo'],
  },
  {
    settingKey: 'about.version',
    section: 'about',
    sectionLabel: '关于',
    label: '版本',
    description: '查看当前桌面端与运行时版本号',
    keywords: ['版本', '版本号', 'version', 'about', '0.0.6'],
  },
  {
    settingKey: 'about.platform',
    section: 'about',
    sectionLabel: '关于',
    label: '平台',
    description: '当前操作系统与 CPU 架构信息',
    keywords: ['平台', '架构', '系统', 'windows', 'amd64', 'platform', 'arch'],
  },
  {
    settingKey: 'about.stack',
    section: 'about',
    sectionLabel: '关于',
    label: '架构',
    description: 'Wails v2 + React + TypeScript',
    keywords: ['架构', '技术栈', 'wails', 'react', 'stack'],
  },
];

export const SEARCH_PAGE_COMMANDS: SearchCommandEntry[] = [
  { id: 'go-tasks', label: '前往任务', group: '导航', keywords: ['tasks', '任务', '对话'], primary: 'tasks' },
  { id: 'go-undo', label: '撤销历史', group: '导航', keywords: ['undo', '撤销', '快照', '回滚'], primary: 'undo' },
  { id: 'go-ext-plugins', label: '扩展 · 插件（安装 / 市场）', group: '扩展', keywords: ['plugin', '插件', '市场', '压缩包', 'codex', 'claude'], primary: 'extensions', extensionSection: 'plugins' },
  { id: 'go-ext-skills', label: '扩展 · Skills', group: '扩展', keywords: ['skill', '技能'], primary: 'extensions', extensionSection: 'skills' },
  { id: 'go-ext-mcp', label: '扩展 · MCP 服务', group: '扩展', keywords: ['mcp', '服务', '审核'], primary: 'extensions', extensionSection: 'mcp' },
  { id: 'go-ext-agents', label: '扩展 · Agents (ACP)', group: '扩展', keywords: ['agent', 'acp', 'codex', 'claude'], primary: 'extensions', extensionSection: 'agents' },
  { id: 'go-ext-cua', label: '扩展 · CUA（电脑控制推荐）', group: '扩展', keywords: ['cua', '电脑控制', 'desktop', 'windows-mcp', 'playwright'], primary: 'extensions', extensionSection: 'cua' },
  { id: 'go-devices', label: '设备互联与 Recall · 任务', group: '导航', keywords: ['device', '设备', '任务'], primary: 'devices', deviceMode: 'tasks' },
  { id: 'go-devices-graph', label: '设备互联与 Recall · 连接图', group: '导航', keywords: ['graph', '连接图', '拓扑'], primary: 'devices', deviceMode: 'graph' },
  { id: 'go-devices-recall', label: '设备互联与 Recall · 知识库', group: '导航', keywords: ['recall', '知识库', '记忆'], primary: 'devices', deviceMode: 'recall' },
  { id: 'go-connect-public', label: 'MCP 接入 · 公网地址与隧道', group: '接入', keywords: ['公网', '隧道', 'tunnel', 'cloudflare', 'cf', '临时地址', 'tailscale', 'frp'], primary: 'connect', connectClient: 'public-access' },
  { id: 'go-connect-oauth', label: 'MCP 接入 · OAuth 授权与配对', group: '接入', keywords: ['oauth', '配对码', '会话', '授权', '吊销'], primary: 'connect', connectClient: 'oauth' },
  { id: 'go-connect-codex', label: 'MCP 接入 · Codex', group: '接入', keywords: ['connect', 'codex', 'mcp'], primary: 'connect', connectClient: 'codex' },
  { id: 'go-connect-claude-code', label: 'MCP 接入 · Claude Code', group: '接入', keywords: ['connect', 'claude', 'mcp'], primary: 'connect', connectClient: 'claude-code' },
  { id: 'go-connect-cursor', label: 'MCP 接入 · Cursor', group: '接入', keywords: ['connect', 'cursor', 'mcp'], primary: 'connect', connectClient: 'cursor' },
  { id: 'go-connect-generic', label: 'MCP 接入 · 通用 MCP', group: '接入', keywords: ['connect', 'generic', 'mcp'], primary: 'connect', connectClient: 'generic-mcp' },
  { id: 'cmd-toggle-theme', label: '切换深色 / 浅色主题', group: '命令', keywords: ['theme', 'dark', 'light', '主题'], action: 'toggle-theme' },
  { id: 'cmd-toggle-sidebar', label: '展开 / 收起侧栏', group: '命令', keywords: ['sidebar', '侧栏', '折叠'], action: 'toggle-sidebar' },
  { id: 'cmd-restart-core', label: '重启 ACTOVO Core 服务', group: '命令', keywords: ['restart', 'core', '重启'], action: 'restart-core' },
];
