# ACTOVO 配置速查

`actovo config path` 按命令行 `--config`、`ACTOVO_CONFIG`、`ACTOVO_HOME/config.toml` 的顺序查找配置。普通用户的默认状态目录是 `~/.actovo`。服务与容器按实际启动账户和挂载位置查找。

```sh
actovo config path
actovo config print-default
actovo config validate --config /path/to/config.toml
actovo serve --config /path/to/config.toml
```

- `[server]` 管理 `host`、`port`、`auth_token_file` 和 MCP Apps UI。配置文件保存凭据文件路径。
- `[runtime]` 管理工作区和日志选项。设置 `workspace_root` 后，用 `workspace_context` 确认当前工作区。
- `[interconnect]` 管理设备连接。对端凭据的授权范围决定可读任务和可用动作。
- `[recall]` 管理 Recall 主机或客户端。用主机界面发放客户端凭据并选择访问范围。
- Recall 主机可在 `[recall]` 中设置 `capture_task_completion = true`，将已验收任务的摘要和已验证事实送入本机 Recall 收件箱，供用户审核后收录。
- Core 默认以普通用户权限运行。确需以管理员或 root 运行时，可为本次启动传入 `--allow-elevated`，或在 `[security]` 中设置 `allow_elevated = true`。
- `[update]` 的 `channel = "prerelease"` 接收预发布更新。用 `actovo update --check` 查看可用版本。

用桌面界面保存其提供的设置。手工编辑服务配置时，先用实际服务配置路径校验，再通过当前服务管理器重启 Core。重启后检查本机 `/healthz`，再确认 MCP 客户端能读取 `workspace_context`。
