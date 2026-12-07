# GitHub Windows 构建与发布

在 GitHub Actions 运行 **Windows Package**，将 `ref` 设为待验证的分支或提交，选择 `amd64` 或 `amd64,arm64`。启用 `installation_tests` 后，托管 Windows runner 还会验证离线安装、同版本修复、启动和卸载。构建产物与验证记录作为 Actions Artifact 保留 30 天。

构建使用仓库指定的 Go 与 .NET 8 SDK，由 `packaging/windows/build-windows-release.ps1` 生成桌面 Setup、Core Setup、Core ZIP 和供更新使用的归档。`verify-windows-release-assets.ps1` 检查版本、提交、架构、校验和及 cloudflared 的 Authenticode 签名。ACTOVO 预览安装器在报告中标为未签名。

正式准备 0.0.1 预发布时，从 `main` 运行 **ACTOVO Workbench Release**，选择 `publish=true` 和 `prerelease=true`。工作流固定实际构建提交，同时验证双架构 Windows、macOS、Linux、Android 和 OCI 镜像。发布脚本使用 `docs/releases/v0.0.1.md`，先上传并复核草稿资产，再公开预发布。
