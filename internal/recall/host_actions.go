package recall

import (
	"context"
	"encoding/hex"
	"errors"
	"path/filepath"
)

var ErrHostActionInvalid = errors.New("RECALL_HOST_ACTION_INVALID")
var ErrHostStoreActive = errors.New("RECALL_HOST_STORE_ACTIVE")

type HostActionRequest struct {
	Action         string `json:"action"`
	Path           string `json:"path,omitempty"`
	Recipient      string `json:"recipient,omitempty"`
	IdentityFile   string `json:"identity_file,omitempty"`
	ManifestDigest string `json:"manifest_sha256,omitempty"`
	AuthorityID    string `json:"authority_id,omitempty"`
	AuthorityEpoch uint64 `json:"authority_epoch,omitempty"`
	NewAuthority   bool   `json:"new_authority,omitempty"`
	Preview        bool   `json:"preview,omitempty"`
}

type HostActionResult struct {
	Backup       *Backup   `json:"backup,omitempty"`
	Transfer     *Transfer `json:"transfer,omitempty"`
	SnapshotPath string    `json:"snapshot_path,omitempty"`
	Snapshot     *Snapshot `json:"snapshot,omitempty"`
}

func (r *Router) LocalHostAction(ctx context.Context, input HostActionRequest) (HostActionResult, error) {
	switch input.Action {
	case "backup":
		if r.store == nil {
			return HostActionResult{}, ErrHostRequired
		}
		if !filepath.IsAbs(input.Path) || input.Recipient == "" {
			return HostActionResult{}, ErrHostActionInvalid
		}
		backup, err := r.store.ExportBackup(ctx, input.Path, input.Recipient)
		return HostActionResult{Backup: &backup}, err
	case "freeze":
		if r.store == nil {
			return HostActionResult{}, ErrHostRequired
		}
		if input.AuthorityID != r.store.Authority.ID || input.AuthorityEpoch != r.store.Authority.Epoch {
			return HostActionResult{}, ErrAuthorityChanged
		}
		transfer, err := r.store.FreezeForTransfer(ctx)
		if err != nil {
			return HostActionResult{}, err
		}
		return HostActionResult{Transfer: transfer, SnapshotPath: filepath.Join(r.store.root, "snapshots", transfer.ID)}, nil
	case "restore-backup", "import-transfer":
		return r.localRestore(ctx, input)
	default:
		return HostActionResult{}, ErrHostActionInvalid
	}
}

func (r *Router) localRestore(ctx context.Context, input HostActionRequest) (HostActionResult, error) {
	if r.store != nil && !input.Preview {
		return HostActionResult{}, ErrHostStoreActive
	}
	if !filepath.IsAbs(input.Path) || len(input.ManifestDigest) != 64 ||
		input.Action == "restore-backup" && !filepath.IsAbs(input.IdentityFile) {
		return HostActionResult{}, ErrHostActionInvalid
	}
	if _, err := hex.DecodeString(input.ManifestDigest); err != nil {
		return HostActionResult{}, ErrHostActionInvalid
	}
	keyFile := r.runtimeSettings().Recall.PrivateKeyFile
	if keyFile != "" && !filepath.IsAbs(keyFile) {
		keyFile = filepath.Join(filepath.Dir(r.config.SettingsFile), keyFile)
	}
	options := ImportOptions{ManifestDigest: input.ManifestDigest, PrivateKeyFile: keyFile, Recovery: input.NewAuthority}
	var snapshot Snapshot
	var err error
	if input.Action == "restore-backup" {
		snapshot, err = RestoreBackup(ctx, r.config.AgentDockHome, input.Path, BackupRestoreOptions{
			ImportOptions: options, IdentityFile: input.IdentityFile, Preview: input.Preview,
		})
	} else {
		snapshot, err = importSnapshot(ctx, r.config.AgentDockHome, input.Path, options, false, input.Preview)
	}
	return HostActionResult{Snapshot: &snapshot}, err
}
