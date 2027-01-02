export interface MarketplacePreset {
  id: string;
  name: string;
  source: string;
  catalog: 'openai' | 'claude' | 'auto';
  description: string;
}

export interface CUAPreset {
  id: string;
  name: string;
  repo: string;
  platform: string;
  requiredTool: 'uvx' | 'npx';
  command: string;
  args: string[];
  description: string;
}

export interface MCPPreset {
  id: string;
  name: string;
  repo: string;
  requiredTool: 'uvx' | 'npx';
  command: string;
  args: string[];
  description: string;
}

// 内置官方插件市场：仅包含 Codex 与 Claude Code 两个官方仓库，支持额外输入自定义市场 URL。
export const BUILTIN_MARKETPLACES: MarketplacePreset[] = [
  {
    id: 'openai-codex',
    name: 'OpenAI Codex 官方市场',
    source: 'https://github.com/openai/plugins',
    catalog: 'openai',
    description: 'OpenAI 官方 Codex 插件集合（.agents/plugins/marketplace.json）',
  },
  {
    id: 'claude-official',
    name: 'Claude Code 官方市场',
    source: 'https://github.com/anthropics/claude-plugins-official',
    catalog: 'claude',
    description: 'Anthropic 官方 Claude Code 插件集合（.claude-plugin/marketplace.json）',
  },
];

// 内置 GitHub 开源 CUA 推荐目录：点击一键安装为受管动态 MCP 服务，缺失依赖时自动执行内嵌安装脚本。
export const BUILTIN_CUA_PRESETS: CUAPreset[] = [
  {
    id: 'windows-mcp',
    name: 'Windows-MCP',
    repo: 'https://github.com/CursorTouch/Windows-MCP',
    platform: 'Windows',
    requiredTool: 'uvx',
    command: 'uvx',
    args: ['windows-mcp'],
    description: '轻量级 Windows 原生桌面控制（UI Automation / 键鼠 / 窗口管理）',
  },
  {
    id: 'playwright-mcp',
    name: 'Playwright MCP',
    repo: 'https://github.com/microsoft/playwright-mcp',
    platform: '全平台',
    requiredTool: 'npx',
    command: 'npx',
    args: ['-y', '@playwright/mcp@latest'],
    description: '微软官方浏览器自动化 CUA，基于无障碍快照控制网页',
  },
  {
    id: 'trycua-cua',
    name: 'TryCUA / Cua',
    repo: 'https://github.com/trycua/cua',
    platform: '跨平台',
    requiredTool: 'uvx',
    command: 'uvx',
    args: ['cua-mcp-server'],
    description: '开源跨平台 Computer-Use Agent 框架与沙箱控制 MCP 服务',
  },
];

// 常用开源 MCP 快捷安装模板。
export const BUILTIN_MCP_PRESETS: MCPPreset[] = [
  {
    id: 'context7',
    name: 'Context7',
    repo: 'https://github.com/upstash/context7',
    requiredTool: 'npx',
    command: 'npx',
    args: ['-y', '@upstash/context7-mcp'],
    description: '检索最新开源库与框架官方文档',
  },
  {
    id: 'fetch',
    name: 'Fetch',
    repo: 'https://github.com/modelcontextprotocol/servers',
    requiredTool: 'uvx',
    command: 'uvx',
    args: ['mcp-server-fetch'],
    description: '抓取网页并转换为适合模型的 Markdown 内容',
  },
  {
    id: 'filesystem',
    name: 'Filesystem',
    repo: 'https://github.com/modelcontextprotocol/servers',
    requiredTool: 'npx',
    command: 'npx',
    args: ['-y', '@modelcontextprotocol/server-filesystem'],
    description: '官方受控目录文件读写 MCP 服务（添加后可按需指定目录参数）',
  },
];

export const CUA_KNOWN_NAMES = new Set([
  'windows-mcp',
  'playwright-mcp',
  'trycua-cua',
  'cua-driver',
  'chatgpt-native-computer-use',
]);
