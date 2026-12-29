package desktopruntime

import (
	"strings"
	"testing"
	"time"
)

func TestRenderFRPCConfigAndPortExposureManager(t *testing.T) {
	toml, err := RenderFRPCConfig(TunnelProviderConfig{
		Provider:   "frp",
		ServerAddr: "frp.example.internal",
		ServerPort: 7000,
		LocalPort:  8765,
		PathPrefix: "win",
		AuthToken:  "secret-token",
	}, "actovo-win")
	if err != nil {
		t.Fatalf("RenderFRPCConfig failed: %v", err)
	}
	if !strings.Contains(toml, `locations = ["/win"]`) || !strings.Contains(toml, `localPort = 8765`) {
		t.Fatalf("unexpected frpc config:\n%s", toml)
	}

	mgr := NewPortExposureManager()
	entry, err := mgr.Expose(3000, "https://tunnel.example.internal", 10*time.Minute)
	if err != nil || !strings.HasSuffix(entry.PublicURL, "/preview/3000") {
		t.Fatalf("Expose failed: %+v err=%v", entry, err)
	}
	if len(mgr.ListActive(time.Now().UTC())) != 1 {
		t.Fatal("expected 1 active exposed port")
	}
	if !mgr.Stop(entry.ID) || len(mgr.ListActive(time.Now().UTC())) != 0 {
		t.Fatal("Stop did not remove exposed port")
	}
}
