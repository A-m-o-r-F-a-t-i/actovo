# Windows Workbench

从发行页选择与 Windows 架构匹配的 Setup。安装器提供全新安装和可选导入。需要在后台运行时，可用对应的 Core 安装包或便携包。

在 Workbench 设置中编辑服务端口、日志和运行选项。在“扩展”管理插件、Skill、MCP 与 Agent 配置，在“设备互联与 Recall”管理对端及查看任务。使用设置中的配置和日志入口确认当前实例路径。

```powershell
actovo version --json
actovo config path
actovo service status --runtime-root "<runtime.json 所在目录>"
```

纯 Core 部署使用 [配置速查](configuration.md) 的 `config.toml` 入口。连接异常时先查本机服务和端口，再检查客户端的 MCP 地址及授权。需要 Tailscale 公网入口时，见 [Funnel 配置](tailscale.md)。
