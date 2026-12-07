---
name: actovo-user-guide
description: 解释 ACTOVO Workbench 的安装、MCP 接入、运行配置、设备任务、Recall 和常见故障。适用于 Windows、macOS、Linux、Docker、独立 Core 和 Android。
version: 0.0.1
---

# ACTOVO 用户指南

ACTOVO Core 在指定设备上执行获授权的 MCP 调用，并保留任务和调用记录。Windows、macOS 与 Android Workbench 提供任务、对话、审批和设备界面。Core 可以随桌面应用运行，也可以作为独立服务或容器运行。

先确认用户选择的设备、运行方式和实际端点。用 `workspace_context` 读取当前工作区及其规则，按当前连接返回的工具目录查看参数。默认本机地址是 `http://127.0.0.1:8765/mcp`。跨机器接入使用 TLS 和相应凭据，凭据留在客户端配置或凭据文件中。

## 任务、设备与 Recall

- 实质性工作通过 `load_tool_bundle` 打开 `task-lifecycle`，优先恢复已有任务，再记录计划、检查点、阻塞和完成结果。
- 在“设备互联与 Recall”选择设备后查看任务或连接图。打开任务可查看其对话。目标设备按权限判断是否展示详情或接收补充内容。
- 从 `load_tool_bundle` 打开 `recall` 可搜索和读取已授权的知识。一个互联组配置一个可写 Recall 主机。Android 连接为客户端。主机离线时可在本机保存待提交草稿，恢复连接后由用户提交。
- 本机外部 MCP 由“扩展”管理。用设备 MCP 的目录和 Schema 确认工具后，再通过 `device_mcp_call` 调用。返回游标时使用 `continue_tool_result` 继续读取原结果。

## 配置、安装与排查

用 `actovo config path` 定位当前配置，按 [配置速查](references/configuration.md) 校验并生效。先复查本机 Core 状态，再验证远程地址与认证。更换 ACTOVO 连接后，让 MCP 客户端重新加载工具目录。

- [Windows](references/windows.md) · [macOS](references/macos.md) · [Linux 与独立 Core](references/linux.md) · [Docker](references/docker.md)
- [Coding Agent 与 ACP](references/acp.md) · [Windows Tailscale Funnel](references/tailscale.md)

从 AgentDock Workbench 切换时，可在非 Android 安装器中选择旧目录并预览导入。确认 ACTOVO 的工作区和权限后，在 MCP 客户端配置新端点。
