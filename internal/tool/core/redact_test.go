package core

import (
	"strings"
	"testing"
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
	}
	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			redacted := RedactSecrets(tc.input, nil)
			if strings.Contains(redacted, tc.secret) {
				t.Fatalf("secret leaked in redacted output: %q", redacted)
			}
		})
	}
}
