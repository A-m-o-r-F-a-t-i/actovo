# ACTOVO Workbench

[English](./README.md) · 简体中文

ACTOVO 将 MCP 客户端连接到设备。Core 执行获准的工具调用并记录结果，原生工作台提供任务查看、补充指令和审批入口。

**[下载 ACTOVO](https://github.com/A-m-o-r-F-a-t-i/actovo/releases)** · [问题反馈](https://github.com/A-m-o-r-F-a-t-i/actovo/issues) · [构建记录](https://github.com/A-m-o-r-F-a-t-i/actovo/actions)

Windows 和 macOS 可下载桌面安装包。Linux 可下载按架构构建的 `.deb`、`.rpm` 或命令行归档。安装 Linux 包后，先用 `actovo config path` 找到配置路径，再用 `systemctl --user enable --now actovo` 启动用户服务。发布资产中的 `package-manager-manifests.zip` 包含 Homebrew、WinGet、Scoop 和 AUR 清单。清单随发布生成，公共源收录进度以对应渠道为准。

## 构建并启动 Core

1. 用 `go build ./cmd/actovo` 构建 Core。用 `go build ./cmd/actovo-migrate` 构建迁移程序。
2. 用 `actovo config path` 查找 `config.toml` 的位置，并按 `actovo config print-default` 的输出创建配置。
3. 将 `runtime.workspace_root` 指向工作区。对网络开放 Core 前，通过 `server.auth_token_file` 指定凭据文件。
4. 用 `actovo config validate` 验证配置，再运行 `actovo serve`。默认 MCP 端点为 http://127.0.0.1:8765/mcp。
5. 在 MCP 客户端中将服务注册为 actovo，然后调用 `workspace_context`。

Core 默认提供 19 个工具。用 `load_tool_bundle` 加载任务生命周期和 Recall 工具。通过 `workspace_context` 选择工作区并读取规则。结果带有交付游标时，用 `continue_tool_result` 继续读取同一次调用已经保留的结果。

加载 `office` 工具包可读写 XLSX 单元格和 DOCX 段落。编辑时把 `read_office_document` 返回的修订号填入 `expected_revision`，保存后的修改可在工作区撤销记录中恢复。`read_pdf_page` 从 Core 的 PATH 调用 Poppler 的 `pdftotext` 和 `pdftoppm`。扫描页 OCR 还需要 Tesseract。

更新器默认查找正式版。要接收预发布，请在 `config.toml` 中将 `update.channel` 设为 `"prerelease"`，再运行 `actovo update --check`。

## 设备任务与 Recall

使用 ChatGPT 目标模式时，用独立数据目录启动 Chromium 并开启回环调试端口，在其中打开目标对话。在 ACTOVO 设置中开启目标模式，选择已绑定任务的对话，再输入浏览器调试端口与准确的 ChatGPT 对话地址。连续静默五分钟后发送一次续接，确认任务产生新进展后才可再次发送。停止目标模式或关闭工作台会结束观察。

Windows、macOS 和 Android 提供原生工作台。通过 Peer 连接可浏览任务摘要，并在任务所属设备上打开对话。补充指令由目标设备按当前任务和授权处理。

可在 Peer 凭据的 `workspace_ids` 中指定可访问的工作区。设备汇总、任务列表、远程对话和补充操作都会检查这一范围。

Recall 凭据可用 `entry_scopes` 和 `entry_kinds` 限定知识条目范围，在 `expires_at` 写入 RFC 3339 格式的字符串设定失效时间。限制覆盖搜索、读写、历史版本、恢复和候选提交。审阅整个收件箱、重建索引和创建快照需要完整条目访问权限及 `maintain` 授权。私密笔记使用独立的 `private-notes` 授权。

在 Recall 主机的「客户端凭据」中可创建、轮换或撤销凭据，也可查看最近访问。生成的新密钥会显示在本次操作结果中，可复制到客户端配置引用的凭据文件。

Recall 为已接受的知识建立独立索引。Recall 主机可按授权范围查询设备任务，每份 Recall 凭据都单独指定可见来源。Android 可作为 Recall 客户端连接。

Recall 索引卡片、文档、事实、工作流和演进记录。搜索结果包含条目 ID 和修订号，可将两者作为 `entry_id` 和 `revision` 传给 `recall_read`，读取引用对应的版本。

可在 Recall 主机的 `[recall]` 中设置 `embedding_model_file` 启用语义排序。它读取本机 UTF-8 词向量文件，每行是一个词和用空格分隔的向量，文件上限为 64 MiB。后台生成语义索引期间，全文搜索仍可用。

使用本机 Ollama 或 OpenAI 兼容服务时，在 `[recall]` 中设置 `embedding_url = "http://127.0.0.1:11434/v1/embeddings"` 和 `embedding_model = "nomic-embed-text"`。Recall 将索引文本和查询发送到指定的本机回环服务。服务不可用时仍可使用 BM25 和子串检索。

在 `[recall]` 中设置 `markdown_directory`，即可将现有 Recall Markdown 文档同步到独立的编辑目录。在 Obsidian 或 VS Code 中编辑正文时保留文件首行的 Recall 修订注释。编辑会生成 Recall 修订并更新链接索引。两边同时修改时，Recall 存储状态报告冲突并保留两份内容。

在 ACTOVO 状态目录创建 `compound-tools.yaml` 并重启 Core，可启用 `run_compound_tool`。该文件接受 YAML 或 JSON，顶层 `recipes` 列表的每项填写 `name` 和 `steps`。每步填写 `tool`、固定的 `arguments` 和需要返回的 `fields`，例如 `{tool: git_inspect, arguments: {action: status}, fields: [status]}`。省略调用参数 `name` 可列出配方。每一步沿用当前会话的权限和审批，出错、等待审批或命令转入后台时返回已执行步骤。

使用自有 FRP 时，把 Core 的 `[server].oauth_server_url` 配为带单段路径的 HTTPS 地址，例如 `https://mcp.example.com/win`，并启用独立的本机管理端口。让公网 HTTPS 反向代理将该域名的请求转发到 frps HTTP 虚拟主机端口。将 `frpc` 加入 PATH 后，在工作台的「连接 → 自定义 FRP」启动隧道，也可运行 `actovo tunnel frp --frps-host frps.example.com --public-url https://mcp.example.com/win --token-file frp-token.txt`。命令行支持 `--frpc` 指定已安装的客户端。MCP URL 为 `https://mcp.example.com/win/mcp`。关闭工作台或在命令行按 Ctrl+C，可结束对应的隧道会话。

使用 SSH 反向隧道时，沿用相同的 Core 设置，再运行 `actovo tunnel ssh --destination deploy@mcp.example.com --remote-port 18765 --public-url https://mcp.example.com/win`。SSH 主机须已记录在 `known_hosts`。配置该主机的 HTTPS 反向代理，把 `/win/`、`/.well-known/oauth-authorization-server/win` 及 `/.well-known/oauth-protected-resource/win/` 转发到 `http://127.0.0.1:18765`，保留原请求路径。每台设备使用独立路径前缀及远端端口。

使用 [OpenAI Secure MCP Tunnel](https://developers.openai.com/api/docs/guides/secure-mcp-tunnels) 时，先安装 OpenAI 的 `tunnel-client`，并在 OpenAI 工作区创建隧道。运行 `actovo tunnel openai --tunnel-id <id> --mcp-server-url http://127.0.0.1:8765/mcp`，然后在 ChatGPT 连接设置中选择 **Tunnel**。后续执行 `actovo tunnel openai` 可复用配置，按 Ctrl+C 结束本机隧道进程。

在 `[runtime]` 中设置 `browser_executable` 指向本机 Chromium 可执行文件，并加载 `browser` 工具包，即可使用 `browser_inspect`。每次检查使用独立浏览器配置，返回无障碍快照、控制台错误和失败请求。测试单次点击时，传入同一 URL 上一次快照的 `click_ref` 和 `snapshot_digest`。

公网 HTTPS 隧道运行时，加载 `artifact-publishing` 工具包并调用 `expose_port`，即可为本机开发服务生成有时限的只读预览链接。持有链接即可访问。静态资源使用相对地址，或让应用按预览路径部署。用 `action: list` 查看链接，用 `action: stop` 和预览 ID 关闭链接。

启用 ACP 配置后，调用 `worktree_task` 并传入 `action: launch` 和 `prompt`，会为当前任务创建隔离的 Git Worktree 并启动后台 ACP 运行。通过 `acp_prompt` 的事件查看返回的运行 ID，完成后用 `worktree_task action: diff` 审阅，再合并已审阅的提交。

在 Recall 知识页可把草稿保存在本机。手动提交时，已配置的 Recall 主机会校验权限和修订号，再写入条目。

远程 Recall 主机断开时，知识页可显示五分钟内的条目信息副本。桌面端主机管理页可导出加密备份和迁移快照，并在导入空数据目录前校验和预览。

切换 Recall 主机时，在旧主机运行 `actovo recall freeze`。复制命令返回的完整快照目录，将 `manifest_sha256` 作为 `actovo recall import --snapshot <目录> --manifest-sha256 <值>` 的参数。新主机须配置为 `host`，且数据目录里尚无 Recall 库。有私密笔记时，通过新主机的密钥引用提供原密钥。导入后，在各客户端更新新主机地址、证书指纹、epoch 和凭据。旧主机继续提供只读查询。

备份运行中的 Recall 主机时，运行 `actovo recall backup --directory <目录> --recipient <age 公钥>`，并保存返回的清单摘要。用 `actovo recall restore --backup <文件> --identity-file <密钥文件> --manifest-sha256 <摘要> --preview` 校验备份。移除 `--preview` 可恢复到空 Recall 目录，添加 `--new-authority` 会创建独立主机标识。

自动导出加密备份时，在 `[recall.snapshots]` 中设置 `interval_hours`、`backup_directory` 和 `backup_recipient`。备份目录可以挂载自另一台设备。目录会收到加密归档和清单摘要，可用于手动恢复。

在主机的 `config.toml` 中设置 `[recall.snapshots]` 下的 `interval_hours = 24` 和 `keep = 7`，重启 Core 后启用定时快照。保留数量适用于 `recall/snapshots/scheduled` 下的定时快照。主机在有新版本时生成快照。

使用 `[recall.capacity]` 下的 `max_storage_bytes` 限制主机存储容量，使用 `[recall.capacity.kind_bytes]` 下的类型名限制该类当前正文的字节数，例如 `document = 104857600`。重启 Core 后生效。总容量检查为索引增长预留空间。接近任一上限时，主机页面显示容量提示，达到上限后仍可读取和删除条目。

## 导入选定数据

用 `actovo-migrate inspect` 检查已停止的 AgentDock Workbench 数据目录。通过 `--source` 指定源目录，通过 `--destination` 指定空的 ACTOVO 数据目录。随后运行 `actovo-migrate import`，沿用这两个目录，并通过 `--selection` 传入所选类别的 JSON 文件。以下选择还指定了一个附件，路径相对于源目录的 artifacts 文件夹。

    {"categories":["settings","tasks","artifacts"],"artifacts":["example.txt"]}

导入报告列出新生成的标识和待审文件。用 `actovo-migrate resume` 指定目标目录和导入 ID 可读取导入结果。

## 来源与许可证

ACTOVO 是 [AgentDock Workbench](https://github.com/A-m-o-r-F-a-t-i/AgentDock-Workbench) 的独立后继项目。AgentDock Workbench 基于采用 Apache License 2.0 的 [uvwt/agentdock](https://github.com/uvwt/agentdock)。ACTOVO 独立维护 Core 合同、工作台客户端、安装包和发行版。[项目沿革](./docs/project-lineage.md)、[许可证](./LICENSE)和[署名说明](./NOTICE)记录了两层来源和版权。
