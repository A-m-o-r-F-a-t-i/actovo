package installer

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/desktopruntime"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/envstore"
)

func shouldWaitForHealth(request Request) bool {
	if !request.StartService || request.SkipHealth {
		return false
	}
	switch runtimeGOOS() {
	case "linux":
		manager := request.ServiceManager
		if manager == "auto" {
			manager = detectLinuxServiceManager(request)
		}
		return manager == "systemd" || manager == "openrc"
	case "darwin":
		return request.RegisterService
	case "windows":
		return true
	default:
		return false
	}
}

func resolveListenAddress(request Request) (host string, port int) {
	host, port = request.Host, request.Port
	if host != "" && port != 0 {
		return host, port
	}
	if runtimeGOOS() == "windows" {
		manifest, err := desktopruntime.Load(filepath.Join(request.RuntimeRoot, "runtime.json"))
		if err == nil {
			if host == "" {
				host = manifest.Host
			}
			if port == 0 {
				port = manifest.Port
			}
		}
		return host, port
	}
	values, err := envstore.ParseFile(filepath.Join(request.RuntimeRoot, "actovo.env"))
	if err != nil {
		return host, port
	}
	if host == "" {
		host = values["ACTOVO_HOST"]
	}
	if port == 0 {
		port, _ = strconv.Atoi(values["ACTOVO_PORT"])
	}
	return host, port
}

func waitHealthyWithProbe(ctx context.Context, request Request, endpoint string, timeout time.Duration) error {
	if runtimeGOOS() == "darwin" {
		return waitHealthyCurl(ctx, endpoint, request.Version, timeout)
	}
	return waitHealthy(ctx, endpoint, timeout)
}

func waitHealthyCurl(ctx context.Context, endpoint, version string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last error
	want := strings.TrimPrefix(version, "v")
	for time.Now().Before(deadline) {
		cmd := installerCommand(ctx, "curl", "-fsS", "--max-time", "2", endpoint)
		out, err := cmd.Output()
		if err != nil {
			last = err
		} else {
			var body struct {
				OK      bool   `json:"ok"`
				Version string `json:"version"`
			}
			if json.Unmarshal(out, &body) == nil && body.OK {
				if want == "" || want == "unknown" || strings.TrimPrefix(body.Version, "v") == want {
					return nil
				}
				last = fmt.Errorf("health version %s, want %s", body.Version, version)
			} else {
				last = fmt.Errorf("%s 返回非健康响应", endpoint)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	if last == nil {
		last = fmt.Errorf("health check timed out: %s", endpoint)
	}
	return last
}
