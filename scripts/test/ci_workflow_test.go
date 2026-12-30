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
		"ci-android.yml": {"gradle assembleDebug", "apksigner\" verify", "internal/buildinfo/buildinfo.go"},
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

func TestReleaseVerifiesPublishedGHCRImages(t *testing.T) {
	workflow := readWorkflow(t, "release.yml")
	for _, required := range []string{
		`image_repository="ghcr.io/${GITHUB_REPOSITORY,,}"`,
		`export ACTOVO_TEST_RUNTIME_IMAGE="$image_repository:$RELEASE_TAG"`,
		`export ACTOVO_TEST_DEV_IMAGE="$image_repository:dev-$RELEASE_TAG"`,
		`./scripts/test/test-docker-images.sh`,
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("published container verification is missing %q", required)
		}
	}
}

func TestReleaseRequiresVerifiedAndroidAPK(t *testing.T) {
	workflow := readWorkflow(t, "release.yml")
	for _, required := range []string{
		"needs: [build-linux, build-android, build-macos, build-macos-app, build-windows, build-windows-setup]",
		"python3 packaging/build-unix-release.py --android-core --os linux --arch arm64",
		"needs: build-android-core",
		"sha256sum --check actovo-core-arm64.tgz.sha256",
		"python3 scripts/release/sign-android-release.py",
		"\n          go run ./tools/release verify-dist dist\n",
		"dist/*.{tar.gz,dmg,deb,rpm,pkg,zip,sh,ps1,exe,apk}{,.sha256}",
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("发布工作流缺少 Android 验证步骤 %q", required)
		}
	}
}

func TestReleaseVerifiesUnsignedWindowsSetup(t *testing.T) {
	workflow := readWorkflow(t, "release.yml")
	for _, forbidden := range []string{"WINDOWS_SIGNING_CERT_", "-SignedBuild", "sign-windows.ps1"} {
		if strings.Contains(workflow, forbidden) {
			t.Errorf("Windows release must not require %q", forbidden)
		}
	}
	for _, required := range []string{
		"PRERELEASE: ${{ inputs.tag == 'v0.0.3' }}",
		"MAKE_LATEST: ${{ inputs.tag != 'v0.0.3' }}",
		`gh release upload "$RELEASE_TAG" "${assets[@]}" --clobber`,
		`gh release edit "$RELEASE_TAG" --draft=false --prerelease="$PRERELEASE" --latest="$MAKE_LATEST"`,
		"type=raw,value=${{ matrix.latest_tag }},priority=100,enable=${{ inputs.tag != 'v0.0.3' }}",
		"- name: Download and validate exact installer bytes\n        shell: pwsh",
		"Get-FileHash -LiteralPath $env:PUBLISHED_SETUP -Algorithm SHA256",
		"Get-AuthenticodeSignature -LiteralPath $path",
		"test-windows-setup-e2e.ps1",
		"run-windows-installer-e2e-as-standard-user.ps1",
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("release workflow is missing %q", required)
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
