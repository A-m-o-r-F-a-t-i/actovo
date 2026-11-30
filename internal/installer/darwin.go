package installer

// CLI LaunchAgent 标签必须和 Darwin 运行时在“非 App Bundle”路径上读取的名字一致。
// ACTOVO.app / SMAppService 使用 io.github.amorfati.actovo.core 与 .tunnel，不能写进 CLI 安装器。
const (
	darwinCLICoreLabel   = "io.github.amorfati.actovo"
	darwinCLITunnelLabel = "io.github.amorfati.actovo.cloudflared"
)
