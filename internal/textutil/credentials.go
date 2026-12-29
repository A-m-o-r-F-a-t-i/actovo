package textutil

import "regexp"

var credentialPatterns = []*regexp.Regexp{
	// GitHub / GitLab / 代码托管令牌
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`glpat-[A-Za-z0-9_\-]{20,}`),
	regexp.MustCompile(`gldt-[A-Za-z0-9_\-]{20,}`),
	// 云厂商密钥（AWS / GCP / Azure）
	regexp.MustCompile(`\b(?:AKIA|ASIA|AIDA|AROA)[0-9A-Z]{16}\b`),
	regexp.MustCompile(`(?i)aws_secret_access_key\s*[:=]\s*['"]?[A-Za-z0-9/+=]{40}['"]?`),
	regexp.MustCompile(`AIza[0-9A-Za-z_\-]{35}`),
	regexp.MustCompile(`(?i)sig=[A-Za-z0-9%+/=]{32,}`),
	// 大模型与开发者平台密钥
	regexp.MustCompile(`sk-ant-(?:api\d{2}-)?[A-Za-z0-9_\-]{20,}`),
	regexp.MustCompile(`sk-(?:proj-|svcacct-)?[A-Za-z0-9_\-]{20,}`),
	regexp.MustCompile(`hf_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`xox[baprs]-[0-9A-Za-z\-]{10,}`),
	regexp.MustCompile(`(?:sk|rk)_(?:live|test)_[0-9A-Za-z]{20,}`),
	regexp.MustCompile(`SG\.[A-Za-z0-9_\-]{22}\.[A-Za-z0-9_\-]{43}`),
	regexp.MustCompile(`AC[a-f0-9]{32}`),
	regexp.MustCompile(`npm_[A-Za-z0-9]{36}`),
	regexp.MustCompile(`pypi-AgEIcHlwaS5vcmc[A-Za-z0-9_\-]{20,}`),
	regexp.MustCompile(`dop_v1_[a-f0-9]{64}`),
	regexp.MustCompile(`vercel_[A-Za-z0-9_\-]{20,}`),
	regexp.MustCompile(`sbp_[a-f0-9]{40}`),
	// 私钥块、JWT、Bearer、Basic Auth、数据库连接串
	regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{10,}\.eyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\b`),
	regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9_\-\.=]{16,}`),
	regexp.MustCompile(`(?i)\bBasic\s+[A-Za-z0-9+/=]{12,}`),
	regexp.MustCompile(`(?i)(?:https?|postgres(?:ql)?|mysql|redis|rediss|mongodb(?:\+srv)?|amqp|amqps)://[^\s/@:]+:[^\s/@]+@[^\s/]+`),
	// 通用键值对与 .env 敏感配置
	regexp.MustCompile(`(?i)\b(?:password|passwd|pwd|token|secret|api_key|apikey|private_key|access_key|client_secret|refresh_token|auth_token|signing_key|accountkey)["']?\s*[:=]\s*(?:"[^"\r\n]+"|'[^'\r\n]+'|[^\s'"&;,]{6,})`),
}

// ReplaceCredentials 对工具输出和持久化审计应用同一组凭据签名。
func ReplaceCredentials(value string, replace func(string) string) string {
	for _, pattern := range credentialPatterns {
		value = pattern.ReplaceAllStringFunc(value, replace)
	}
	return value
}
