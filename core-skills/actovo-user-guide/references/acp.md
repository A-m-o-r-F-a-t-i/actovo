# Coding Agent 与 ACP

在 Workbench 的“扩展”区域打开 Agent Profiles。选择已安装的 Codex、Claude 或 Grok Build Adapter，或添加自定义 ACP Adapter。自定义 Profile 使用可执行文件的绝对路径与独立参数列表。

启用所需 Profile，选择默认 Profile，再保存设置。相同 Profile 的 ID 用于关联已有会话，修改展示名时保留同一 ID。Adapter 的登录、凭据和权限由该 Adapter 和 ACTOVO 的当前策略处理。

无界面 Core 的 `[acp]` 和 `[[acp.profiles]]` 以当前 `actovo config print-default` 和配置校验为准。验证时确认目标设备、实际 Adapter 可执行文件、Profile 启用状态以及一条有明确结果的会话。浏览器或桌面操作从扩展提供的实际能力中选择。
