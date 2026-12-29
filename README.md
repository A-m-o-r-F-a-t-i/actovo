# ACTOVO Workbench

English · [简体中文](./README.zh-CN.md)

ACTOVO connects MCP clients to devices. Core executes authorized tool calls and records their results. The native Workbench lets users inspect tasks, supply additional instructions, and review approvals.

**[Download ACTOVO](https://github.com/A-m-o-r-F-a-t-i/actovo/releases)** · [Issues](https://github.com/A-m-o-r-F-a-t-i/actovo/issues) · [Actions](https://github.com/A-m-o-r-F-a-t-i/actovo/actions)

The release page provides Windows and macOS desktop installers, plus architecture-specific Linux `.deb`, `.rpm`, and CLI archives. After installing a Linux package, use `actovo config path` to locate the configuration and `systemctl --user enable --now actovo` to start the user service. The release asset `package-manager-manifests.zip` contains Homebrew, WinGet, Scoop, and AUR manifests. Check each channel for public repository availability.

## Build and start Core

1. Build Core with `go build ./cmd/actovo` and build the optional importer with `go build ./cmd/actovo-migrate`.
2. Use `actovo config path` to locate `config.toml`. Create the file with the output of `actovo config print-default`.
3. Set `runtime.workspace_root` to your workspace. Configure `server.auth_token_file` before exposing Core over the network.
4. Run `actovo config validate`, then `actovo serve`. The default MCP endpoint is http://127.0.0.1:8765/mcp.
5. Add the endpoint to your MCP client as actovo and call `workspace_context`.

Core offers 19 tools by default. Use `load_tool_bundle` for task lifecycle and Recall tools. The `workspace_context` tool selects and reads the current workspace. When a result includes a delivery cursor, use `continue_tool_result` to read the frozen result.

Load the `office` bundle to read and edit XLSX cells or DOCX paragraphs. Copy the revision returned by `read_office_document` into `expected_revision` when editing. Saved edits appear in the workspace undo history. `read_pdf_page` uses Poppler's `pdftotext` and `pdftoppm` on the Core PATH. OCR for scanned pages also uses Tesseract.

The updater uses the stable channel by default. To opt into prereleases, set `update.channel` to `"prerelease"` in `config.toml`, then run `actovo update --check`.

## Device tasks and Recall

To use ChatGPT Goal Mode, open your conversation in Chromium launched with a dedicated user data directory and an available loopback remote-debugging port. In ACTOVO Settings, enable Goal Mode. Select the bound task conversation and provide the browser port and exact ChatGPT conversation URL. The Workbench sends one continuation after five uninterrupted idle minutes, then waits for verifiable task progress before sending again. Stopping Goal Mode or closing the Workbench ends observation.

The Workbench has native Windows, macOS, and Android clients. Peer connections let a user browse task summaries and open conversations on the device where they run. The target device evaluates each operation, including supplemental instructions.

A Peer credential can restrict access to named workspaces through `workspace_ids`. The scope applies to device totals, tasks, remote conversations, and supplements.

Recall credentials can limit knowledge access by `entry_scopes` and `entry_kinds` and expire at the RFC 3339 timestamp in `expires_at`. These limits apply to search, entry reads and writes, version history, restores, and capture submissions. Reviewing the entire inbox, rebuilding the index, or making a snapshot requires unrestricted entry access and the `maintain` scope. Private notes use the separate `private-notes` scope.

On the Recall host, open **Recall clients** to issue, rotate, or revoke client credentials and review recent access. Copy the new key when it appears and store it in the client's configured credential file.

Recall indexes accepted knowledge separately from tasks. A configured Recall authority can query task summaries from approved devices. Each Recall credential defines its own allowed sources. Android can connect as a Recall client.

Recall indexes cards, documents, facts, workflows, and evolution records. A search result contains the entry ID and revision. Pass those values as `entry_id` and `revision` to `recall_read` to retrieve the cited version.

To add semantic ranking, set `embedding_model_file` in `[recall]` on the host to a local UTF-8 word vector file (one word and its space-separated vector per line, up to 64 MiB). Core indexes entries in the background and keeps full-text search available while indexing.

To use local Ollama or an OpenAI-compatible service, set `embedding_url = "http://127.0.0.1:11434/v1/embeddings"` and `embedding_model = "nomic-embed-text"` in `[recall]`. Recall sends indexed text and search queries to the configured loopback service. BM25 and substring search remain available if the service is offline.

Set `markdown_directory` in `[recall]` to mirror existing Recall Markdown documents into a separate editor folder. Keep each file's Recall revision comment when editing its body in Obsidian or VS Code. Edits create Recall revisions and update link indexes. If both copies changed, the Recall storage status reports a conflict and keeps both versions.

Create `compound-tools.yaml` in the ACTOVO state directory and restart Core to enable `run_compound_tool`. The file accepts YAML or JSON. Each item in its `recipes` list has a `name` and `steps`. Each step specifies a `tool`, fixed `arguments` and selected result `fields`. Omit the call's `name` to list recipes. Each step uses the conversation's permissions and approval rules. The recipe returns its progress if a step fails, requires approval, or starts a background command.

For a self-hosted FRP relay, set Core's `[server].oauth_server_url` to a URL with one HTTPS path prefix, such as `https://mcp.example.com/win`, and use a separate local administration port. Point the public HTTPS proxy at the frps HTTP virtual host port. With `frpc` on PATH, use **Connect → Custom FRP** in the Workbench, or run `actovo tunnel frp --frps-host frps.example.com --public-url https://mcp.example.com/win --token-file frp-token.txt`. Use `--frpc` in the CLI to select the installed client. The MCP address is `https://mcp.example.com/win/mcp`. Closing the Workbench or pressing Ctrl+C in the CLI ends the corresponding session.

For an SSH reverse tunnel, use the same Core settings and run `actovo tunnel ssh --destination deploy@mcp.example.com --remote-port 18765 --public-url https://mcp.example.com/win`. The SSH host must be in `known_hosts`. Configure its HTTPS proxy to route `/win/`, `/.well-known/oauth-authorization-server/win`, and `/.well-known/oauth-protected-resource/win/` to `http://127.0.0.1:18765`, preserving the request paths. Use a different path prefix and remote port per device.

To connect through [OpenAI Secure MCP Tunnel](https://developers.openai.com/api/docs/guides/secure-mcp-tunnels), install the OpenAI `tunnel-client` and create a tunnel in your OpenAI workspace. Run `actovo tunnel openai --tunnel-id <id> --mcp-server-url http://127.0.0.1:8765/mcp`, then choose **Tunnel** in ChatGPT's connection settings. To reuse the configured profile, run `actovo tunnel openai`. Ctrl+C ends the local tunnel process.

Set `browser_executable` in `[runtime]` to a local Chromium executable and load the `browser` bundle to use `browser_inspect`. It starts an isolated profile for each inspection and returns an accessibility snapshot, console errors, and failed requests. To test one click, supply the element's `click_ref` and its `snapshot_digest` from a previous inspection of the same URL.

With an active HTTPS tunnel, load the `artifact-publishing` bundle and use `expose_port` to create a temporary read-only preview for a loopback development server. The URL is a capability link. Use relative asset URLs or configure the app to serve under the preview path. List active links with `action: list` and revoke a link with `action: stop` and its ID.

With an ACP profile enabled, `worktree_task` with `action: launch` and a `prompt` creates an isolated Git worktree for the current task and starts an asynchronous ACP run there. Follow the returned run ID with `acp_prompt` events. Review the completed changes with `worktree_task` and `action: diff` before merging the reviewed commit.

Save knowledge drafts on your device from the Recall knowledge page. Submit a draft when you are ready to write it to the configured Recall authority.

When a remote authority is unreachable, the knowledge page can show recent entry metadata for up to five minutes. The desktop Recall host page exports encrypted backups and transfer snapshots and verifies them before import into an empty destination.

To move a Recall authority, run `actovo recall freeze` on the old host and copy the complete snapshot directory. Use its `manifest_sha256` with `actovo recall import --snapshot <directory> --manifest-sha256 <value>` on a new host with an empty Recall location. Configure the original encryption key on the new host when the store includes private notes. After import, update the endpoint, certificate fingerprint, epoch, and credentials on every client. The old host remains readable.

To back up an active authority, run `actovo recall backup --directory <directory> --recipient <age-public-key>` and retain the reported manifest digest. Use `actovo recall restore --backup <file> --identity-file <key-file> --manifest-sha256 <digest> --preview` to verify the backup. Omit `--preview` to restore to an empty Recall location. With `--new-authority`, the restored store receives a distinct identity.

For scheduled encrypted exports, set `backup_directory` and `backup_recipient` alongside `interval_hours` in `[recall.snapshots]`. A mounted backup directory can be on a separate device. Each export includes an encrypted archive and a manifest digest for manual restore.

Set `interval_hours = 24` and `keep = 7` under `[recall.snapshots]` in the authority's `config.toml`, then restart Core to enable scheduled snapshots. The retention count applies to scheduled snapshots under `recall/snapshots/scheduled`. The authority creates a snapshot when a new revision is available.

Set `max_storage_bytes` under `[recall.capacity]` to limit storage on the authority. Set a kind under `[recall.capacity.kind_bytes]` to limit its current content bytes, for example `document = 104857600`. Restart Core to apply these settings. Admission checks reserve room for index growth. The authority page warns near a configured limit, and entries remain readable and deletable at capacity.

## Import selected data

Run `actovo-migrate inspect` with `--source` pointing to the stopped AgentDock Workbench state directory and `--destination` pointing to an empty ACTOVO state directory. Then run `actovo-migrate import` with the same directories and `--selection` pointing to a JSON file containing the chosen categories. The following selection adds one artifact by its path relative to the source artifacts directory.

    {"categories":["settings","tasks","artifacts"],"artifacts":["example.txt"]}

The import report lists new IDs and files that require review. Use `actovo-migrate resume` with the destination and import ID to retrieve the result.

## Source and license

ACTOVO is the independently maintained successor to [AgentDock Workbench](https://github.com/A-m-o-r-F-a-t-i/AgentDock-Workbench), which was based on the Apache-2.0-licensed [uvwt/agentdock](https://github.com/uvwt/agentdock). ACTOVO maintains its own Core contracts, Workbench clients, packaging and releases. The [project lineage](./docs/project-lineage.md), [license](./LICENSE), and [notices](./NOTICE) record the source and attribution.
