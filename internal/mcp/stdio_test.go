package mcp

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestServeStdioUsesOfficialSDKTransport(t *testing.T) {
	server := NewServer(nil, config.Config{})
	clientInput, serverOutput := io.Pipe()
	serverInput, clientOutput := io.Pipe()
	serverDone := make(chan error, 1)
	go func() {
		serverDone <- server.ServeStdio(serverInput, serverOutput)
	}()

	client := mcpsdk.NewClient(
		&mcpsdk.Implementation{Name: "agentdock-test", Version: "1.0.0"},
		&mcpsdk.ClientOptions{Capabilities: &mcpsdk.ClientCapabilities{}},
	)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, &mcpsdk.IOTransport{Reader: clientInput, Writer: clientOutput},
		&mcpsdk.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if result := session.InitializeResult(); result == nil || result.ProtocolVersion != "2025-11-25" {
		t.Fatalf("InitializeResult() = %#v", result)
	}
	if err := session.Ping(ctx, nil); err != nil {
		t.Fatalf("Ping() error = %v", err)
	}
	if err := session.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatalf("ServeStdio() error = %v", err)
		}
	case <-ctx.Done():
		t.Fatal("ServeStdio() did not stop after client close")
	}
}

func TestServeStdioRejectsUninitializedServer(t *testing.T) {
	var server *Server
	if err := server.ServeStdio(nil, nil); err == nil {
		t.Fatal("ServeStdio() accepted an uninitialized server")
	}
}

func TestServeStdioAdvertisesStableContextInstructions(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.Config
		want string
	}{
		{name: "default", cfg: config.Config{}, want: deviceRuntimeInstructions},
		{name: "operator instructions", cfg: config.Config{Instructions: "Use the shared workspace."}, want: deviceRuntimeInstructions + "\n\nAdditional operator instructions:\nUse the shared workspace."},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := NewServer(nil, test.cfg)
			clientInput, serverOutput := io.Pipe()
			serverInput, clientOutput := io.Pipe()
			serverDone := make(chan error, 1)
			go func() {
				serverDone <- server.ServeStdio(serverInput, serverOutput)
			}()

			client := mcpsdk.NewClient(
				&mcpsdk.Implementation{Name: "agentdock-test", Version: "1.0.0"},
				&mcpsdk.ClientOptions{Capabilities: &mcpsdk.ClientCapabilities{}},
			)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			session, err := client.Connect(ctx, &mcpsdk.IOTransport{Reader: clientInput, Writer: clientOutput}, nil)
			if err != nil {
				t.Fatalf("Connect() error = %v", err)
			}
			result := session.InitializeResult()
			if result == nil || result.Instructions != test.want {
				t.Fatalf("InitializeResult() = %#v, want stable instructions %q", result, test.want)
			}
			for _, want := range []string{"workspace_context", "tools/list", "response_additions", "command status and exit code", "connection-class", "task__resume"} {
				if !strings.Contains(result.Instructions, want) {
					t.Fatalf("device contract missing %q", want)
				}
			}
			if err := session.Close(); err != nil {
				t.Fatalf("Close() error = %v", err)
			}
			select {
			case err := <-serverDone:
				if err != nil {
					t.Fatalf("ServeStdio() error = %v", err)
				}
			case <-ctx.Done():
				t.Fatal("ServeStdio() did not stop after client close")
			}
		})
	}
}

func TestServeStdioPreservesScopedAGENTSContentThroughContext(t *testing.T) {
	root := t.TempDir()
	cfg := config.Config{
		AgentDockHome:       filepath.Join(root, "state"),
		AgentDockDefaultDir: filepath.Join(root, "workspace"),
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	for path, marker := range map[string]string{
		filepath.Join(cfg.AgentDockHome, "AGENTS.md"):       "GLOBAL-AGENTS-MARKER",
		filepath.Join(cfg.AgentDockDefaultDir, "AGENTS.md"): "WORKSPACE-AGENTS-MARKER",
	} {
		if err := os.WriteFile(path, []byte(marker), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close() }()

	server := NewServer(runtime, cfg)
	clientInput, serverOutput := io.Pipe()
	serverInput, clientOutput := io.Pipe()
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.ServeStdio(serverInput, serverOutput) }()

	client := mcpsdk.NewClient(
		&mcpsdk.Implementation{Name: "agentdock-instructions-test", Version: "1.0.0"},
		&mcpsdk.ClientOptions{Capabilities: &mcpsdk.ClientCapabilities{}},
	)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, &mcpsdk.IOTransport{Reader: clientInput, Writer: clientOutput}, nil)
	if err != nil {
		t.Fatal(err)
	}
	result := session.InitializeResult()
	if result == nil || result.Instructions != deviceRuntimeInstructions {
		t.Fatalf("InitializeResult() = %#v, want stable instructions only", result)
	}
	for _, marker := range []string{"GLOBAL-AGENTS-MARKER", "WORKSPACE-AGENTS-MARKER"} {
		if strings.Contains(result.Instructions, marker) {
			t.Fatalf("MCP initialize duplicated scoped AGENTS.md content %q", marker)
		}
	}
	instructions := readMCPInstructionSnapshot(t, session, cfg.AgentDockDefaultDir)
	if len(instructions.Files) != 2 || instructions.Files[0].Content != "GLOBAL-AGENTS-MARKER" || instructions.Files[1].Content != "WORKSPACE-AGENTS-MARKER" {
		t.Fatalf("MCP context lost scoped AGENTS.md content or rule order: %#v", instructions.Files)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("ServeStdio() did not stop after client close")
	}
}

func TestServeStdioKeepsPrivateAndDeferredToolsOutsideDefaultDirectory(t *testing.T) {
	cfg := config.Config{
		AgentDockDefaultDir: t.TempDir(),
		AgentDockHome:       filepath.Join(t.TempDir(), ".actovo"),
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close() }()

	server := NewServer(runtime, cfg)
	clientInput, serverOutput := io.Pipe()
	serverInput, clientOutput := io.Pipe()
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.ServeStdio(serverInput, serverOutput) }()

	client := mcpsdk.NewClient(
		&mcpsdk.Implementation{Name: "agentdock-schema-test", Version: "1.0.0"},
		&mcpsdk.ClientOptions{Capabilities: &mcpsdk.ClientCapabilities{}},
	)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, &mcpsdk.IOTransport{Reader: clientInput, Writer: clientOutput}, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}

	expected := map[string]bool{}
	for _, name := range []string{
		"workspace_context", "exec_command", "write_stdin", "terminate_session", "list_sessions",
		"apply_patch", "read_file", "search_text", "list_dir", "view_image", "update_plan",
		"insertion_ack", "load_tool_bundle", "load_plugin", "device_mcp_list_tools",
		"device_mcp_search_tools", "device_mcp_describe_tools", "device_mcp_call", "continue_tool_result",
	} {
		expected[name] = true
	}
	for tool, listErr := range session.Tools(ctx, nil) {
		if listErr != nil {
			t.Fatalf("Tools() error = %v", listErr)
		}
		if !expected[tool.Name] {
			t.Fatalf("unexpected default tool: %s", tool.Name)
		}
		delete(expected, tool.Name)
	}
	if len(expected) > 0 {
		t.Fatalf("missing default tools: %v", expected)
	}

	if err := session.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatalf("ServeStdio() error = %v", err)
		}
	case <-ctx.Done():
		t.Fatal("ServeStdio() did not stop after client close")
	}
}
