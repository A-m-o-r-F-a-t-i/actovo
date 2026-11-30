package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/recall"
)

func runRecallCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if buildinfo.EmbeddedAndroid {
		return errors.New("Android is a Recall client")
	}
	if len(args) == 0 || args[0] != "freeze" && args[0] != "import" {
		return errors.New("usage: actovo recall freeze [--config FILE] | import --snapshot DIR --manifest-sha256 DIGEST [--recovery] [--config FILE]")
	}
	flags := flag.NewFlagSet("actovo recall "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	filename := flags.String("config", "", "Path to config.toml")
	var snapshot, digest string
	var recovery bool
	if args[0] == "import" {
		flags.StringVar(&snapshot, "snapshot", "", "Directory containing the transferred Recall snapshot")
		flags.StringVar(&digest, "manifest-sha256", "", "Digest reported by the old authority")
		flags.BoolVar(&recovery, "recovery", false, "Recover from a snapshot into a new authority identity")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || args[0] == "import" && (snapshot == "" || digest == "") {
		return errors.New("Recall import requires a snapshot directory and its manifest digest")
	}
	path, err := config.ResolveSettingsFile(*filename)
	if err != nil {
		return err
	}
	service := config.FileService{Path: path}
	settings, err := service.Load()
	if err != nil {
		return err
	}
	runtime, err := service.RuntimeConfig(settings)
	if err != nil {
		return err
	}
	if runtime.Recall.Mode != "host" {
		return errors.New("configure recall.mode as host for authority migration")
	}
	if args[0] == "import" {
		keyFile := ""
		if runtime.Recall.PrivateKeyFile != "" {
			keyFile = service.ResolveReference(runtime.Recall.PrivateKeyFile)
		}
		result, err := recall.ImportSnapshot(ctx, runtime.AgentDockHome, snapshot, recall.ImportOptions{
			ManifestDigest: digest, PrivateKeyFile: keyFile, Recovery: recovery,
		})
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(result)
	}
	if _, err := os.Stat(filepath.Join(runtime.AgentDockHome, "recall", "authority.json")); err != nil {
		return err
	}
	store, err := recall.Open(ctx, runtime.AgentDockHome)
	if err != nil {
		return err
	}
	defer store.Close()
	result, err := store.FreezeForTransfer(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(struct {
		*recall.Transfer
		Path string `json:"snapshot_path"`
	}{result, filepath.Join(runtime.AgentDockHome, "recall", "snapshots", result.ID)})
}
