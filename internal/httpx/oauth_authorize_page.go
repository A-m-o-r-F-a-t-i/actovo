package httpx

import (
	_ "embed"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/auth"
)

// 授权页必须保持完全自包含，避免 OAuth 流程依赖第三方静态资源或前端构建链路。
//
//go:embed oauth_authorize_page.html
var authorizePageHTML string

var authorizePageTemplate = template.Must(template.New("oauth-authorize").Parse(authorizePageHTML))

type authorizePageData struct {
	ResponseType        string
	ClientID            string
	RedirectURI         string
	CodeChallenge       string
	CodeChallengeMethod string
	Resource            string
	Scope               string
	State               string
	Error               string
	ClientName          string
	ClientInitial       string
	RedirectHost        string
	TargetScopeLabel    string
	UseStaticPassword   bool
	CancelURL           string
	Action              string
}

// 不设置 form-action。Chromium 会把表单提交后的整条 HTTP 重定向链都纳入该指令校验，
// 而 OAuth 客户端的已注册 callback 仍可能继续跳转到另一个来源。ACTOVO 无法也不应枚举
// 客户端 callback 后续的导航目标；真正的 redirect_uri 安全边界由服务端注册信息校验负责。
// 授权页本身没有脚本，表单 action 使用同源授权路径，其余 CSP 继续禁止外部资源、
// base URL 改写和第三方嵌入。
const authorizationPageCSP = "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'"

func writeAuthorizeForm(w http.ResponseWriter, values url.Values, errorText, clientName string) {
	writeAuthorizeFormWithMode(w, values, errorText, clientName, false)
}

func writeAuthorizeFormWithMode(w http.ResponseWriter, values url.Values, errorText, clientName string, allowStaticPassword bool) {
	writeAuthorizeFormAt(w, values, errorText, clientName, allowStaticPassword, "/oauth/authorize")
}

func writeAuthorizeFormAt(w http.ResponseWriter, values url.Values, errorText, clientName string, allowStaticPassword bool, action string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	// 仅保留来源，不发送含授权参数的完整 URL，同时让浏览器提交表单时保留 Origin。
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	w.Header().Set("Content-Security-Policy", authorizationPageCSP)

	message := ""
	switch errorText {
	case "":
	case "pairing_code_locked":
		message = "配对码连续输入错误次数过多已锁定，请在 ACTOVO 桌面端重新生成。"
	case "invalid_pairing_code":
		message = "配对码不正确或已过期，请在 ACTOVO 桌面端获取最新配对码后重试。"
	default:
		message = "验证码或密码不正确，请重试。"
	}
	redirectHost := "已注册的应用"
	if parsed, err := url.Parse(values.Get("redirect_uri")); err == nil && parsed.Host != "" {
		redirectHost = parsed.Host
	}
	clientName = strings.TrimSpace(clientName)
	if clientName == "" {
		clientName = "未命名应用"
	}
	clientInitial := "?"
	if runes := []rune(clientName); len(runes) > 0 {
		clientInitial = string(runes[0])
	}
	resource := strings.TrimSpace(values.Get("resource"))
	scopeLabel := "读写权限 (/mcp)"
	if strings.HasSuffix(resource, "/mcp/ro") || strings.HasSuffix(resource, "/mcp/hub/direct") || values.Get("scope") == "mcp:read" {
		scopeLabel = "只读权限"
	}
	cancelValues := url.Values{"error": {"access_denied"}}
	if state := values.Get("state"); state != "" {
		cancelValues.Set("state", state)
	}
	data := authorizePageData{
		ResponseType:        values.Get("response_type"),
		ClientID:            values.Get("client_id"),
		RedirectURI:         values.Get("redirect_uri"),
		CodeChallenge:       values.Get("code_challenge"),
		CodeChallengeMethod: values.Get("code_challenge_method"),
		Resource:            resource,
		Scope:               values.Get("scope"),
		State:               values.Get("state"),
		Error:               message,
		ClientName:          clientName,
		ClientInitial:       clientInitial,
		RedirectHost:        redirectHost,
		TargetScopeLabel:    scopeLabel,
		UseStaticPassword:   allowStaticPassword,
		CancelURL:           auth.AppendQuery(values.Get("redirect_uri"), cancelValues),
		Action:              action,
	}
	if err := authorizePageTemplate.Execute(w, data); err != nil {
		slog.Warn("write OAuth authorization form failed", "error", err)
	}
}
