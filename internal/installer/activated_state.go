package installer

import (
	"encoding/json"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/desktopruntime"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/envstore"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
)

type unixRuntimeManifest struct {
	SchemaVersion     int    `json:"schema_version"`
	ServiceManager    string `json:"service_manager"`
	ServiceName       string `json:"service_name"`
	TunnelServiceName string `json:"tunnel_service_name"`
	AgentDockBinary   string `json:"agentdock_binary"`
	CloudflaredBinary string `json:"cloudflared_binary"`
	EnvironmentFile   string `json:"environment_file"`
	TunnelEnvironment string `json:"tunnel_environment"`
}

func writeUnixManifest(path string, manifest unixRuntimeManifest) error {
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicfile.Write(path, data, 0o644)
}

func readActivatedInstall(request Request) (activatedInstall, error) {
	if runtime.GOOS == "windows" {
		manifest, err := desktopruntime.Load(filepath.Join(request.RuntimeRoot, "runtime.json"))
		if err != nil {
			return activatedInstall{}, err
		}
		return activatedInstall{
			LocalMCPURL:   manifest.LocalMCPURL,
			PublicURL:     manifest.EffectivePublicAccess().URL,
			PrivilegeMode: manifest.PrivilegeMode,
			ActiveVersion: windowsCommittedGeneration(request),
		}, nil
	}
	probe := request
	probe.ServerURL = ""
	probe.Host = ""
	probe.Port = 0
	return resultFromEnv(filepath.Join(request.RuntimeRoot, "actovo.env"), probe)
}

func resultFromEnv(envFile string, request Request) (activatedInstall, error) {
	host := request.Host
	port := request.Port
	if values, err := envstore.ParseFile(envFile); err == nil {
		if host == "" {
			host = values["ACTOVO_HOST"]
		}
		if port == 0 {
			port, _ = strconv.Atoi(values["ACTOVO_PORT"])
		}
		if request.ServerURL == "" {
			request.ServerURL = values["ACTOVO_SERVER_URL"]
		}
	}
	if host == "" {
		host = "127.0.0.1"
	}
	if port == 0 {
		port = 8765
	}
	return activatedInstall{
		LocalMCPURL:   localMCPURL(host, port),
		PublicURL:     strings.TrimSpace(request.ServerURL),
		ActiveVersion: request.Version,
	}, nil
}
