//go:build windows

package desktopruntime

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/processlock"
)

func TestHealthVersionRejectsAnotherCoreVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"version":"1.1.9"}`))
	}))
	defer server.Close()
	if !testHealth(context.Background(), server.URL) {
		t.Fatal("generic health should accept the healthy endpoint")
	}
	if !testHealthVersion(context.Background(), server.URL, "v1.1.9") {
		t.Fatal("matching Core version was rejected")
	}
	if testHealthVersion(context.Background(), server.URL, "1.1.10") {
		t.Fatal("another Core version satisfied startup readiness")
	}
}

func TestCoreListenAddressPreflightRejectsOccupiedPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port, err := strconv.Atoi(strings.TrimPrefix(listener.Addr().String(), "127.0.0.1:"))
	if err != nil {
		t.Fatal(err)
	}
	err = ensureCoreListenAddressAvailable(Manifest{Host: "127.0.0.1", Port: port})
	if err == nil || !strings.Contains(err.Error(), listener.Addr().String()) {
		t.Fatalf("occupied address error = %v", err)
	}
}

func TestResolveAvailableCorePortsShiftsPastOccupiedPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	occupiedPort := listener.Addr().(*net.TCPAddr).Port
	root := t.TempDir()
	manifest := Manifest{
		SchemaVersion:   SchemaVersion,
		InstallRoot:     root,
		AgentDockBinary: filepath.Join(root, "bin", "actovo-cli.exe"),
		Host:            "127.0.0.1",
		Port:            occupiedPort,
		AdminPort:       occupiedPort + 1,
		LocalMCPURL:     "http://127.0.0.1:" + strconv.Itoa(occupiedPort) + "/mcp",
		TunnelMode:      "none",
		InstallChannel:  "setup",
	}
	if err := Save(filepath.Join(root, "runtime.json"), manifest); err != nil {
		t.Fatal(err)
	}
	shifted, err := resolveAvailableCorePorts(manifest, root)
	if err != nil {
		t.Fatalf("resolveAvailableCorePorts failed: %v", err)
	}
	if shifted.Port == occupiedPort || shifted.AdminPort != shifted.Port+1 {
		t.Fatalf("unexpected shifted ports: port=%d admin=%d occupied=%d", shifted.Port, shifted.AdminPort, occupiedPort)
	}
	wantURL := "http://127.0.0.1:" + strconv.Itoa(shifted.Port) + "/mcp"
	if shifted.LocalMCPURL != wantURL {
		t.Fatalf("LocalMCPURL=%q, want %q", shifted.LocalMCPURL, wantURL)
	}
	reloaded, err := Load(filepath.Join(root, "runtime.json"))
	if err != nil {
		t.Fatalf("reload runtime.json: %v", err)
	}
	if reloaded.Port != shifted.Port || reloaded.AdminPort != shifted.AdminPort {
		t.Fatalf("persisted ports mismatch: got (%d,%d), want (%d,%d)", reloaded.Port, reloaded.AdminPort, shifted.Port, shifted.AdminPort)
	}
}

func TestCoreServiceLockSerializesLifecycleActions(t *testing.T) {
	root := t.TempDir()
	held, acquired, err := processlock.TryAcquire(coreServiceLockPath(root))
	if err != nil || !acquired {
		t.Fatalf("hold lifecycle lock: lock=%v acquired=%v err=%v", held, acquired, err)
	}
	called := false
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err = withCoreServiceLock(ctx, root, func() error {
		called = true
		return nil
	})
	if err == nil || !errors.Is(err, context.DeadlineExceeded) || called {
		t.Fatalf("contended lifecycle action: called=%v err=%v", called, err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	if err := withCoreServiceLock(context.Background(), root, func() error {
		called = true
		return nil
	}); err != nil || !called {
		t.Fatalf("released lifecycle action: called=%v err=%v", called, err)
	}
}
