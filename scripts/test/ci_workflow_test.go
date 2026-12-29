package scripts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readWorkflow(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", name))
	if err != nil {
		t.Fatalf("read workflow %s: %v", name, err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func TestWorkflowsUseCurrentActionMajors(t *testing.T) {
	expected := map[string]string{
		"uses: actions/checkout@":               "uses: actions/checkout@v5",
		"uses: actions/setup-go@":               "uses: actions/setup-go@v6",
		"uses: actions/setup-dotnet@":           "uses: actions/setup-dotnet@v5",
		"uses: actions/upload-artifact@":        "uses: actions/upload-artifact@v7",
		"uses: actions/download-artifact@":      "uses: actions/download-artifact@v8",
		"uses: github/codeql-action/init@":      "uses: github/codeql-action/init@v4",
		"uses: github/codeql-action/autobuild@": "uses: github/codeql-action/autobuild@v4",
		"uses: github/codeql-action/analyze@":   "uses: github/codeql-action/analyze@v4",
	}
	foundManagedAction := false
	for _, name := range []string{"ci-core.yml", "ci-desktop.yml", "ci-android.yml", "release.yml", "security.yml"} {
		workflow := readWorkflow(t, name)
		for _, line := range strings.Split(workflow, "\n") {
			trimmed := strings.TrimSpace(line)
			for prefix, want := range expected {
				if !strings.HasPrefix(trimmed, prefix) {
					continue
				}
				foundManagedAction = true
				if trimmed != want {
					t.Fatalf("workflow %s must use %q, got %q", name, want, trimmed)
				}
			}
		}
	}
	if !foundManagedAction {
		t.Fatal("expected workflows to use managed GitHub Actions")
	}
}

func TestConsolidatedWorkflowsValidateBuildsAndDependencies(t *testing.T) {
	for name, required := range map[string][]string{
		"ci-core.yml":    {"go mod verify", "go vet ./...", "go build ./cmd/actovo", "go test -race ./... -count=1 -timeout=12m"},
		"ci-desktop.yml": {"npx tsc --noEmit", "windows/amd64", "darwin/universal", "go test ./bridge/..."},
		"ci-android.yml": {"gradle assembleDebug", "apksigner\" verify"},
		"security.yml":   {"govulncheck", "npm audit --package-lock-only"},
	} {
		workflow := readWorkflow(t, name)
		for _, check := range required {
			if !strings.Contains(workflow, check) {
				t.Errorf("%s is missing %q", name, check)
			}
		}
	}
}

func TestFunnelFixtureRequiresExplicitTargetVersion(t *testing.T) {
	source, err := os.ReadFile("test-windows-tailscale-funnel-lifecycle.ps1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), "[Parameter(Mandatory=$true)][string] $ExpectedVersion") {
		t.Fatal("Funnel lifecycle must not silently inherit an older hardcoded target version")
	}
}
