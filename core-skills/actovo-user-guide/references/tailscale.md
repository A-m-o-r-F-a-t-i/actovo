# Windows Tailscale Funnel

在已安装的 Tailscale 客户端完成登录和设备授权，然后在 ACTOVO 的公网访问区域选择 Tailscale Funnel。检测设备名称、域名和现有映射后启用，使用 ACTOVO 提供的 MCP URL 及对应 Bearer 或 OAuth 凭据。

使用实际 `runtime.json` 所在目录查询状态。

```powershell
actovo tunnel status --runtime-root "<运行目录>" --provider tailscale
```

配置会校验当前目标和已存在的路径。恢复操作以实际状态和 ACTOVO 的映射所有权为准。遇到路径冲突时保留现有映射，按控制面板显示的冲突位置处理。启用后从客户端验证 HTTPS 地址和认证后的 MCP 连接。
