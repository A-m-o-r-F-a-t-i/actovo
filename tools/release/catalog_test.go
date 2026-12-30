package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo"
)

func TestReleaseCatalogPublishesInstallersAndUpdaterPayloads(t *testing.T) {
	catalog := ReleaseCatalog()
	expected := map[string]bool{
		"ACTOVO-Android-arm64-v" + buildinfo.Version + ".apk":       false,
		"actovo-workbench_" + buildinfo.Version + "_amd64.deb":      false,
		"actovo-workbench_" + buildinfo.Version + "_arm64.deb":      false,
		"actovo-workbench-" + buildinfo.Version + "-1.x86_64.rpm":   false,
		"actovo-workbench-" + buildinfo.Version + "-1.aarch64.rpm":  false,
		"ACTOVO-Setup-windows-amd64-v" + buildinfo.Version + ".exe": false,
		"ACTOVO-Setup-windows-arm64-v" + buildinfo.Version + ".exe": false,
	}
	updatePayloads := []string{
		"actovo_linux_amd64.tar.gz",
		"actovo_linux_arm64.tar.gz",
		"actovo_darwin_amd64.tar.gz",
		"actovo_darwin_arm64.tar.gz",
		"actovo_windows_amd64.zip",
		"actovo_windows_arm64.zip",
		"ACTOVO-macos-universal.zip",
	}
	for _, name := range updatePayloads {
		expected[name] = false
		expected[name+".sha256"] = false
	}
	versionTag := "v" + buildinfo.Version
	for _, arch := range []string{"amd64", "arm64"} {
		for _, name := range []string{
			"ACTOVO-Core-Setup-windows-" + arch + "-" + versionTag + ".exe",
			"ACTOVO-Workbench-macos-" + arch + "-" + versionTag + ".dmg",
			"ACTOVO-Core-Setup-macos-" + arch + "-" + versionTag + ".pkg",
		} {
			expected[name] = false
		}
		for _, name := range []string{
			"ACTOVO-Core-windows-" + arch + "-" + versionTag + ".zip",
			"ACTOVO-Core-macos-" + arch + "-" + versionTag + ".tar.gz",
			"ACTOVO-Core-linux-" + arch + "-" + versionTag + ".tar.gz",
			"ACTOVO-Core-linux-" + arch + "-musl-" + versionTag + ".tar.gz",
		} {
			expected[name], expected[name+".sha256"] = false, false
		}
	}
	for _, artifact := range catalog {
		if !artifact.PublicContract {
			continue
		}
		if artifact.Kind == "bootstrap" {
			t.Fatalf("bootstrap script exposed as public Release contract: %+v", artifact)
		}
		if _, ok := expected[artifact.Name]; !ok {
			t.Fatalf("unexpected public Release asset: %s", artifact.Name)
		}
		expected[artifact.Name] = true
	}
	for name, seen := range expected {
		if !seen {
			t.Fatalf("public Release asset missing: %s", name)
		}
	}
}

func TestReleaseCatalogUsesSingleAndroidInstaller(t *testing.T) {
	androidAPK := "ACTOVO-Android-arm64-v" + buildinfo.Version + ".apk"
	legacyAPK := "ACTOVO-Workbench-" + buildinfo.Version + "-Android-test-signed.apk"
	expected := map[string]bool{
		androidAPK:             false,
		androidAPK + ".sha256": false,
	}
	for _, artifact := range ReleaseCatalog() {
		if artifact.Name == legacyAPK || artifact.Name == legacyAPK+".sha256" {
			t.Fatalf("historical test-signed APK remains in the release catalog: %s", artifact.Name)
		}
		if strings.Contains(artifact.Name, "Android-Core-arm64") {
			t.Fatalf("separate Android Core attachment remains in the release catalog: %s", artifact.Name)
		}
		if _, ok := expected[artifact.Name]; ok {
			if !artifact.Required {
				t.Fatalf("Android release artifact is optional: %+v", artifact)
			}
			expected[artifact.Name] = true
		}
	}
	for name, seen := range expected {
		if !seen {
			t.Fatalf("Android release artifact missing: %s", name)
		}
	}
}

func TestVerifyDistRequiresCatalogArtifacts(t *testing.T) {
	dir := t.TempDir()
	if err := run([]string{"verify-dist", dir}, discard{}); err == nil {
		t.Fatal("empty dist must fail")
	}
	for _, artifact := range ReleaseCatalog() {
		if !artifact.Required {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, artifact.Name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := run([]string{"verify-dist", dir}, discard{}); err != nil {
		t.Fatal(err)
	}
	for _, artifact := range ReleaseCatalog() {
		if artifact.Platform == "android" {
			if err := os.Remove(filepath.Join(dir, artifact.Name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := run([]string{"verify-dist", dir}, discard{}); err == nil {
		t.Fatal("完整发布仍须包含 Android 制品")
	}
	for _, flag := range []string{"--desktop", "--desktop-preview"} {
		if err := run([]string{"verify-dist", dir, flag}, discard{}); err != nil {
			t.Fatalf("桌面资产校验 %s 失败: %v", flag, err)
		}
	}
	setup := "ACTOVO-Setup-windows-arm64-v" + buildinfo.Version + ".exe"
	if err := os.Remove(filepath.Join(dir, setup)); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--desktop", "--desktop-preview"} {
		if err := run([]string{"verify-dist", dir, flag}, discard{}); err == nil {
			t.Fatalf("桌面资产校验 %s 缺少 Windows ARM64 安装包时报错", flag)
		}
	}
}

func TestVerifyVersionMatchesBuildInfo(t *testing.T) {
	if err := run([]string{"verify-version", "v" + strings.TrimPrefix(buildinfo.Version, "v")}, discard{}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"verify-version", "v0.0.0"}, discard{}); err == nil {
		t.Fatal("expected version mismatch")
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
