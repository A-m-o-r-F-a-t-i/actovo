package core

import (
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
)

func TestRedactSecretsCoversMajorCredentialClasses(t *testing.T) {
	samples := []struct {
		name   string
		input  string
		secret string
	}{
		{"github_pat", "token=github_pat_11ABCDEF1234567890abcdef", "github_pat_11ABCDEF1234567890abcdef"},
		{"aws_key", "export AWS_ACCESS_KEY_ID=AKIAIOSFODNN7EXAMPLE", "AKIAIOSFODNN7EXAMPLE"},
		{"openai_key", "OPENAI_API_KEY=sk-proj-1234567890abcdefghijklmnop", "sk-proj-1234567890abcdefghijklmnop"},
		{"anthropic_key", "key=sk-ant-api03-abcdefghijklmnopqrstuvwxyz1234", "sk-ant-api03-abcdefghijklmnopqrstuvwxyz1234"},
		{"google_api_key", "AIzaSyD-1234567890abcdefghijklmnopqrstuv", "AIzaSyD-1234567890abcdefghijklmnopqrstuv"},
		{"jwt", "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U", "dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"},
		{"postgres_url", "postgres://admin:supersecret@db.internal:5432/prod", "supersecret"},
		{"pem_key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEpAIBAAKCAQEA12345\n-----END RSA PRIVATE KEY-----", "MIIEpAIBAAKCAQEA12345"},
		{"bearer", "Authorization: Bearer myVeryLongSecretTokenValue12345", "myVeryLongSecretTokenValue12345"},
		{"github_classic", "ghp_" + strings.Repeat("X", 36), "ghp_" + strings.Repeat("X", 36)},
		{"github_oauth", "gho_" + strings.Repeat("X", 36), "gho_" + strings.Repeat("X", 36)},
		{"gitlab_pat", "glpat-" + strings.Repeat("X", 20), "glpat-" + strings.Repeat("X", 20)},
		{"gitlab_deploy", "gldt-" + strings.Repeat("X", 20), "gldt-" + strings.Repeat("X", 20)},
		{"aws_session_id", "ASIAABCDEFGHIJKLMNOP", "ASIAABCDEFGHIJKLMNOP"},
		{"aws_secret", "AWS_SECRET_ACCESS_KEY=" + strings.Repeat("A", 40), strings.Repeat("A", 40)},
		{"azure_sas", "https://blob.example.test/container?sig=" + strings.Repeat("A", 32), strings.Repeat("A", 32)},
		{"huggingface", "hf_" + strings.Repeat("A", 25), "hf_" + strings.Repeat("A", 25)},
		{"slack", "xoxb-12345678-abcdefghijkl", "xoxb-12345678-abcdefghijkl"},
		{"stripe", "sk_live_" + strings.Repeat("A", 24), "sk_live_" + strings.Repeat("A", 24)},
		{"sendgrid", "SG." + strings.Repeat("A", 22) + "." + strings.Repeat("B", 43), strings.Repeat("B", 43)},
		{"twilio", "AC" + strings.Repeat("a1", 16), "AC" + strings.Repeat("a1", 16)},
		{"npm", "npm_" + strings.Repeat("A", 36), "npm_" + strings.Repeat("A", 36)},
		{"pypi", "pypi-AgEIcHlwaS5vcmc" + strings.Repeat("A", 25), strings.Repeat("A", 25)},
		{"digitalocean", "dop_v1_" + strings.Repeat("b", 64), strings.Repeat("b", 64)},
		{"vercel", "vercel_" + strings.Repeat("A", 25), "vercel_" + strings.Repeat("A", 25)},
		{"supabase", "sbp_" + strings.Repeat("c", 40), strings.Repeat("c", 40)},
		{"oauth_refresh", `"refresh_token": "test refresh credential"`, "test refresh credential"},
		{"basic", "Authorization: Basic dGVzdC11c2VyOnRlc3QtcGFzcw==", "dGVzdC11c2VyOnRlc3QtcGFzcw=="},
		{"mysql_url", "mysql://user:test-mysql@db.example.test/base", "test-mysql"},
		{"redis_url", "rediss://user:test-redis@cache.example.test/0", "test-redis"},
		{"mongodb_url", "mongodb+srv://user:test-mongo@db.example.test/base", "test-mongo"},
		{"azure_storage", "DefaultEndpointsProtocol=https;AccountName=archive;AccountKey=testAccountCredential", "testAccountCredential"},
	}
	audit := activity.NewRedactor()
	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			redacted := RedactSecrets(tc.input, nil)
			if strings.Contains(redacted, tc.secret) {
				t.Fatal("工具输出仍包含凭据")
			}
			event := audit.Event(activity.Event{OutputPreview: tc.input, ParameterSummary: tc.input})
			if strings.Contains(event.OutputPreview, tc.secret) || strings.Contains(event.ParameterSummary, tc.secret) {
				t.Fatal("持久化审计事件仍包含凭据")
			}
		})
	}
}
