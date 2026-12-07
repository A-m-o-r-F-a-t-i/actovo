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
	if len(args) == 0 {
		return errors.New("usage: actovo recall freeze | import | backup | restore")
	}
	flags := flag.NewFlagSet("actovo recall "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	filename := flags.String("config", "", "Path to config.toml")
	var snapshot, digest, directory, recipient, archive, identity string
	var recovery, preview bool
	switch args[0] {
	case "freeze":
	case "import":
		flags.StringVar(&snapshot, "snapshot", "", "Directory containing the transferred Recall snapshot")
		flags.StringVar(&digest, "manifest-sha256", "", "Digest reported by the old authority")
		flags.BoolVar(&recovery, "recovery", false, "Recover from a snapshot into a new authority identity")
	case "backup":
		flags.StringVar(&directory, "directory", "", "Destination directory for the encrypted snapshot")
		flags.StringVar(&recipient, "recipient", "", "age X25519 public recipient")
	case "restore":
		flags.StringVar(&archive, "backup", "", "Encrypted Recall backup file")
		flags.StringVar(&digest, "manifest-sha256", "", "Digest reported when creating the backup")
		flags.StringVar(&identity, "identity-file", "", "File containing the age X25519 backup identity")
		flags.BoolVar(&preview, "preview", false, "Verify the backup without installing it")
		flags.BoolVar(&recovery, "new-authority", false, "Restore into a distinct authority identity")
	default:
		return errors.New("usage: actovo recall freeze | import | backup | restore")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || args[0] == "import" && (snapshot == "" || digest == "") ||
		args[0] == "backup" && (directory == "" || recipient == "") ||
		args[0] == "restore" && (archive == "" || digest == "" || identity == "") {
		return errors.New("required Recall options are missing or an extra argument was provided")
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
		return errors.New("configure recall.mode as host for authority management")
	}
	if args[0] == "import" || args[0] == "restore" {
		keyFile := ""
		if runtime.Recall.PrivateKeyFile != "" {
			keyFile = service.ResolveReference(runtime.Recall.PrivateKeyFile)
		}
		options := recall.ImportOptions{
			ManifestDigest: digest, PrivateKeyFile: keyFile, Recovery: recovery,
		}
		var result recall.Snapshot
		if args[0] == "restore" {
			result, err = recall.RestoreBackup(ctx, runtime.AgentDockHome, archive, recall.BackupRestoreOptions{
				ImportOptions: options, IdentityFile: identity, Preview: preview,
			})
		} else {
			result, err = recall.ImportSnapshot(ctx, runtime.AgentDockHome, snapshot, options)
		}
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
	if args[0] == "backup" {
		result, err := store.ExportBackup(ctx, directory, recipient)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(result)
	}
	result, err := store.FreezeForTransfer(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(struct {
		*recall.Transfer
		Path string `json:"snapshot_path"`
	}{result, filepath.Join(runtime.AgentDockHome, "recall", "snapshots", result.ID)})
}
