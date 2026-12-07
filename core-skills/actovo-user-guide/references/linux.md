# Linux 服务与独立 Core

发行页同时提供便携 Core 以及 Debian 和 RPM 软件包。使用原生包管理器安装时，`actovo` 位于系统命令路径。需要托管服务的部署使用本次发行的安装脚本和对应架构的归档，服务名默认为 `actovo`。

用实际服务账户和启动环境查询 `actovo config path`。执行 `actovo config validate --config <路径>` 校验配置后，通过当前 systemd 或 OpenRC 服务重启并检查 `/healthz`。

单独启动 Core 时用 `actovo serve --config <路径>`。可选旧数据导入由安装器在用户点选源目录后启动。配置导入与 MCP 连接切换按 [配置速查](configuration.md) 验证。
