# Docker 与 Docker Compose

使用 ACTOVO 发行页列出的镜像和版本标签。Compose 文件中的 `ACTOVO_IMAGE` 选择镜像，`ACTOVO_CONFIG_FILE` 选择挂载到容器 `/etc/actovo/config.toml` 的配置。MCP 启动命令为 `actovo serve`，凭据按 Compose 配置挂载为 secret。

更改镜像、端口绑定、挂载或启动环境后，使用 `docker compose up -d` 应用容器配置。检查 `docker compose ps` 和 `docker compose logs`，再核对容器的健康状态与宿主的实际端口映射。默认端口映射绑定到宿主回环地址。

容器运行配置和工作区来自各自的挂载。按 [配置速查](configuration.md) 检查实际的 `config.toml`。更新镜像前保留持久化卷和配置备份。
