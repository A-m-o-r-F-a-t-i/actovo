package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
	"github.com/A-m-o-r-F-a-t-i/actovo/protocol/mcpcontract"
	"github.com/pelletier/go-toml/v2"
)

const SettingsSchemaVersion = 1
const ConfigFileName = "config.toml"
const UpdateChannelStable = "stable"
const UpdateChannelPrerelease = "prerelease"

var ErrSettingsConflict = errors.New("configuration revision changed")

type FileSettings struct {
	Product       string                 `toml:"product"`
	SchemaVersion int                    `toml:"schema_version"`
	Revision      uint64                 `toml:"revision"`
	Runtime       RuntimeSettings        `toml:"runtime"`
	Server        ServerSettings         `toml:"server"`
	Execution     ExecutionSettings      `toml:"execution"`
	ACP           ACPSettings            `toml:"acp"`
	Permissions   PermissionFileSettings `toml:"permissions"`
	Security      SecuritySettings       `toml:"security"`
	PeerMonitor   PeerMonitorSettings    `toml:"peer_monitor"`
	Recall        RecallSettings         `toml:"recall"`
	Interconnect  InterconnectSettings   `toml:"interconnect"`
	Update        UpdateSettings         `toml:"update"`
}

type SecuritySettings struct {
	AllowElevated bool `toml:"allow_elevated"`
}

type UpdateSettings struct {
	Channel string `toml:"channel"`
}

type RuntimeSettings struct {
	StateRoot         string `toml:"state_root,omitempty"`
	WorkspaceRoot     string `toml:"workspace_root,omitempty"`
	ArtifactRoot      string `toml:"artifact_root,omitempty"`
	ScratchRoot       string `toml:"scratch_root,omitempty"`
	CacheRoot         string `toml:"cache_root,omitempty"`
	LogLevel          string `toml:"log_level"`
	BrowserExecutable string `toml:"browser_executable,omitempty"`
}

type ServerSettings struct {
	Host                         string   `toml:"host"`
	Port                         int      `toml:"port"`
	Stdio                        bool     `toml:"stdio"`
	TokenFile                    string   `toml:"auth_token_file,omitempty"`
	OAuthEnabled                 bool     `toml:"oauth_enabled"`
	OAuthAccessTokenTTLSeconds   int64    `toml:"oauth_access_token_ttl_seconds,omitempty"`
	OAuthAccessTokenNeverExpires bool     `toml:"oauth_access_tokens_never_expire,omitempty"`
	OAuthServerURL               string   `toml:"oauth_server_url,omitempty"`
	TrustedProxyCIDRs            []string `toml:"trusted_proxy_cidrs,omitempty"`
	MCPAppsEnabled               bool     `toml:"mcp_apps_enabled"`
}

type ExecutionSettings struct {
	Shell              string            `toml:"windows_shell,omitempty"`
	ContextTimeoutMS   int               `toml:"context_timeout_ms"`
	InstructionsFile   string            `toml:"instructions_file,omitempty"`
	LoadProjectRules   bool              `toml:"load_project_rules"`
	CommandEnvironment map[string]string `toml:"command_environment,omitempty"`
}

type ACPSettings struct {
	Enabled              bool         `toml:"enabled"`
	DefaultProfile       string       `toml:"default_profile,omitempty"`
	MaxConcurrentPrompts int          `toml:"max_concurrent_prompts,omitempty"`
	InteractionTimeoutMS int          `toml:"interaction_timeout_ms,omitempty"`
	Profiles             []ACPProfile `toml:"profiles,omitempty"`
}

type PermissionFileSettings struct {
	SafeDefaults SystemProtection `toml:"safe_defaults"`
}

type SystemProtection struct {
	ProtectVolumeRootWipe         *bool `toml:"protect_volume_root_wipe,omitempty"`
	ProtectSystemDiskFormat       *bool `toml:"protect_system_disk_format,omitempty"`
	ProtectRawDiskWrite           *bool `toml:"protect_raw_disk_write,omitempty"`
	ProtectMultiVolumeDestruction *bool `toml:"protect_multi_volume_destruction,omitempty"`
}

type InterconnectSettings struct {
	Address            string `toml:"address,omitempty"`
	TLSCertificateFile string `toml:"tls_certificate_file,omitempty"`
	TLSKeyFile         string `toml:"tls_key_file,omitempty"`
}

type PeerMonitorSettings struct {
	DisplayName       string           `toml:"display_name,omitempty"`
	Credentials       []PeerCredential `toml:"credentials,omitempty"`
	Peers             []PeerEndpoint   `toml:"peers,omitempty"`
	Enabled           bool             `toml:"enabled"`
	MaxPeers          int              `toml:"max_peers"`
	BackgroundSummary bool             `toml:"background_summary"`
}

type PeerCredential struct {
	ID           string   `toml:"id"`
	TokenFile    string   `toml:"token_file"`
	Scopes       []string `toml:"scopes"`
	WorkspaceIDs []string `toml:"workspace_ids,omitempty"`
}

type PeerEndpoint struct {
	TrustCertificateFile string `toml:"trust_certificate_file,omitempty"`
	ID                   string `toml:"id"`
	DisplayName          string `toml:"display_name"`
	URL                  string `toml:"url"`
	Fingerprint          string `toml:"fingerprint,omitempty"`
	TokenFile            string `toml:"token_file"`
}

type RecallSettings struct {
	CaptureTaskCompletion    bool                        `toml:"capture_task_completion,omitempty"`
	AuthorityCertificateFile string                      `toml:"authority_certificate_file,omitempty"`
	TaskDirectory            RecallTaskDirectorySettings `toml:"task_directory"`
	Snapshots                RecallSnapshotSettings      `toml:"snapshots"`
	Capacity                 RecallCapacitySettings      `toml:"capacity"`
	PrivateKeyFile           string                      `toml:"private_key_file,omitempty"`
	EmbeddingModelFile       string                      `toml:"embedding_model_file,omitempty"`
	EmbeddingURL             string                      `toml:"embedding_url,omitempty"`
	EmbeddingModel           string                      `toml:"embedding_model,omitempty"`
	MarkdownDirectory        string                      `toml:"markdown_directory,omitempty"`
	AuthorityID              string                      `toml:"authority_id,omitempty"`
	AuthorityEpoch           uint64                      `toml:"authority_epoch,omitempty"`
	Credentials              []RecallCredential          `toml:"credentials,omitempty"`
	Mode                     string                      `toml:"mode"`
	AuthorityURL             string                      `toml:"authority_url,omitempty"`
	AuthorityFingerprint     string                      `toml:"authority_fingerprint,omitempty"`
	CredentialFile           string                      `toml:"credential_file,omitempty"`
}

type RecallSnapshotSettings struct {
	IntervalHours   uint   `toml:"interval_hours"`
	Keep            uint   `toml:"keep"`
	BackupDirectory string `toml:"backup_directory,omitempty"`
	BackupRecipient string `toml:"backup_recipient,omitempty"`
}

type RecallCapacitySettings struct {
	MaxStorageBytes int64            `toml:"max_storage_bytes"`
	KindBytes       map[string]int64 `toml:"kind_bytes,omitempty"`
}

type RecallCredential struct {
	TaskSources []string `toml:"task_sources,omitempty"`
	EntryScopes []string `toml:"entry_scopes,omitempty"`
	EntryKinds  []string `toml:"entry_kinds,omitempty"`
	ExpiresAt   string   `toml:"expires_at,omitempty"`
	ID          string   `toml:"id"`
	TokenFile   string   `toml:"token_file"`
	Scopes      []string `toml:"scopes"`
}

func (credential RecallCredential) ValidAt(now time.Time) bool {
	if credential.ExpiresAt == "" {
		return true
	}
	expires, err := time.Parse(time.RFC3339, credential.ExpiresAt)
	return err == nil && now.Before(expires)
}

type RecallTaskDirectorySettings struct {
	Sources            []string `toml:"sources,omitempty"`
	Enabled            bool     `toml:"enabled"`
	SourceConcurrency  int      `toml:"source_concurrency"`
	PageSize           int      `toml:"page_size"`
	IndexRetentionDays int      `toml:"index_retention_days"`
	QueryTTLSeconds    int      `toml:"query_ttl_seconds"`
}

const DefaultRecallTaskPageSize = 50

type FileService struct {
	Path string
}

func DefaultFileSettings() FileSettings {
	volume, system, raw, multiple := true, true, true, true
	return FileSettings{
		Product:       "actovo",
		SchemaVersion: SettingsSchemaVersion,
		Revision:      1,
		Runtime:       RuntimeSettings{LogLevel: "info"},
		Server:        ServerSettings{Host: "127.0.0.1", Port: 8765},
		Execution:     ExecutionSettings{ContextTimeoutMS: 5000, LoadProjectRules: true},
		Permissions: PermissionFileSettings{SafeDefaults: SystemProtection{
			ProtectVolumeRootWipe: &volume, ProtectSystemDiskFormat: &system,
			ProtectRawDiskWrite: &raw, ProtectMultiVolumeDestruction: &multiple,
		}},
		PeerMonitor: PeerMonitorSettings{MaxPeers: 16},
		Update:      UpdateSettings{Channel: UpdateChannelStable},
		Recall: RecallSettings{
			Mode:      "disabled",
			Snapshots: RecallSnapshotSettings{Keep: 7},
			TaskDirectory: RecallTaskDirectorySettings{
				Enabled: true, SourceConcurrency: 4, PageSize: DefaultRecallTaskPageSize, QueryTTLSeconds: 30, IndexRetentionDays: 7,
			},
		},
	}
}

func ResolveSettingsFile(explicit string) (string, error) {
	resolved := strings.TrimSpace(explicit)
	if resolved == "" {
		resolved = strings.TrimSpace(os.Getenv("ACTOVO_CONFIG"))
	}
	if resolved != "" {
		return filepath.Abs(resolved)
	}
	root, err := bootstrapStateRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, ConfigFileName), nil
}

func bootstrapStateRoot() (string, error) {
	if root := strings.TrimSpace(os.Getenv("ACTOVO_HOME")); root != "" {
		return filepath.Abs(root)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".actovo"), nil
}

func (service FileService) read() ([]byte, error) {
	file, err := os.Open(service.Path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxSettingsBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxSettingsBytes {
		return nil, errors.New("TOML settings exceed the size limit")
	}
	return data, nil
}

func (service FileService) Load() (FileSettings, error) {
	data, err := service.read()
	if err != nil {
		return FileSettings{}, err
	}
	return service.decode(data)
}

func (service FileService) decode(data []byte) (FileSettings, error) {
	settings := DefaultFileSettings()
	decoder := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields()
	if err := decoder.Decode(&settings); err != nil {
		var failure *toml.DecodeError
		if errors.As(err, &failure) {
			line, column := failure.Position()
			return FileSettings{}, fmt.Errorf("%s:%d:%d: %w", service.Path, line, column, err)
		}
		return FileSettings{}, fmt.Errorf("%s: %w", service.Path, err)
	}
	return settings, nil
}

func (service FileService) Save(ctx context.Context, settings FileSettings, expected uint64) (FileSettings, error) {
	release, err := filelock.Acquire(ctx, service.Path+".lock")
	if err != nil {
		return FileSettings{}, err
	}
	defer release()
	return service.saveLocked(settings, expected)
}

func (service FileService) saveLocked(settings FileSettings, expected uint64) (FileSettings, error) {
	current, err := service.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return FileSettings{}, err
	}
	if current.Revision != expected {
		return FileSettings{}, ErrSettingsConflict
	}
	settings.Revision = expected + 1
	if _, err = service.RuntimeConfig(settings); err != nil {
		return FileSettings{}, err
	}
	out, err := toml.Marshal(settings)
	if err != nil {
		return FileSettings{}, err
	}
	if err = atomicfile.Write(service.Path, out, 0600); err != nil {
		return FileSettings{}, err
	}
	return settings, nil
}

func (service FileService) RuntimeConfig(settings FileSettings) (Config, error) {
	if settings.Product != "actovo" || settings.SchemaVersion != SettingsSchemaVersion || settings.Revision == 0 {
		return Config{}, fmt.Errorf("unsupported settings schema or revision in %s", service.Path)
	}
	adminPort, err := runtimeAdminPort(settings.Server.Port)
	if err != nil {
		return Config{}, err
	}
	if settings.Execution.ContextTimeoutMS < 100 || settings.Execution.ContextTimeoutMS > 30000 {
		return Config{}, errors.New("execution.context_timeout_ms must be in 100..30000")
	}
	if settings.Update.Channel != "" && settings.Update.Channel != UpdateChannelStable && settings.Update.Channel != UpdateChannelPrerelease {
		return Config{}, errors.New("update.channel must be stable or prerelease")
	}
	if settings.PeerMonitor.MaxPeers < 1 || len(settings.PeerMonitor.Peers) > settings.PeerMonitor.MaxPeers {
		return Config{}, errors.New("peer_monitor.max_peers must be positive and cover all configured peers")
	}
	if settings.Interconnect.Address != "" {
		if _, _, err := net.SplitHostPort(settings.Interconnect.Address); err != nil {
			return Config{}, fmt.Errorf("interconnect.address: %w", err)
		}
		if settings.Interconnect.TLSCertificateFile == "" || settings.Interconnect.TLSKeyFile == "" {
			return Config{}, errors.New("interconnect requires a TLS certificate and key file")
		}
		settings.Interconnect.TLSCertificateFile = service.ResolveReference(settings.Interconnect.TLSCertificateFile)
		settings.Interconnect.TLSKeyFile = service.ResolveReference(settings.Interconnect.TLSKeyFile)
	}
	taskDirectory := settings.Recall.TaskDirectory
	if taskDirectory.Enabled && (taskDirectory.SourceConcurrency < 1 || taskDirectory.SourceConcurrency > 16 ||
		taskDirectory.PageSize < 1 || taskDirectory.PageSize > 100 || taskDirectory.QueryTTLSeconds < 1 || taskDirectory.QueryTTLSeconds > 30 || taskDirectory.IndexRetentionDays < 0 || taskDirectory.IndexRetentionDays > 365) {
		return Config{}, errors.New("recall.task_directory requires source_concurrency 1..16, page_size 1..100 and query_ttl_seconds 1..30 and index_retention_days 0..365")
	}
	snapshots := settings.Recall.Snapshots
	if snapshots.IntervalHours > 24*365 || snapshots.Keep > 365 || snapshots.IntervalHours > 0 && snapshots.Keep == 0 {
		return Config{}, errors.New("recall.snapshots requires interval_hours 0..8760 and keep 1..365 when enabled")
	}
	if (snapshots.BackupDirectory == "") != (snapshots.BackupRecipient == "") || snapshots.BackupDirectory != "" && snapshots.IntervalHours == 0 {
		return Config{}, errors.New("scheduled Recall backups require a directory, age recipient and snapshot interval")
	}
	capacity := settings.Recall.Capacity
	if capacity.MaxStorageBytes < 0 {
		return Config{}, errors.New("recall.capacity.max_storage_bytes must be nonnegative")
	}
	for kind, bytes := range capacity.KindBytes {
		valid := kind == mcpcontract.RecallPrivateNoteKind ||
			kind != mcpcontract.RecallMarkdownKind && slices.Contains(mcpcontract.RecallIndexedKinds(), kind)
		if !valid || bytes <= 0 {
			return Config{}, fmt.Errorf("recall.capacity.kind_bytes.%s requires a supported kind and a positive limit", kind)
		}
	}
	for _, credential := range settings.Recall.Credentials {
		if credential.ExpiresAt != "" {
			if _, err := time.Parse(time.RFC3339, credential.ExpiresAt); err != nil {
				return Config{}, fmt.Errorf("recall credential %q expires_at must be RFC3339: %w", credential.ID, err)
			}
		}
		for _, kind := range credential.EntryKinds {
			if !slices.Contains(mcpcontract.RecallIndexedKinds(), kind) {
				return Config{}, fmt.Errorf("recall credential %q has invalid entry kind %q", credential.ID, kind)
			}
		}
		for _, scope := range credential.EntryScopes {
			if !slices.Contains(mcpcontract.RecallEntryScopes(), scope) {
				return Config{}, fmt.Errorf("recall credential %q has invalid entry scope %q", credential.ID, scope)
			}
		}
	}
	switch settings.Recall.Mode {
	case "disabled", "host":
	case "client":
		endpoint, err := url.Parse(settings.Recall.AuthorityURL)
		if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" ||
			strings.TrimSpace(settings.Recall.AuthorityFingerprint) == "" || strings.TrimSpace(settings.Recall.CredentialFile) == "" ||
			settings.Recall.AuthorityID == "" || settings.Recall.AuthorityEpoch == 0 {
			return Config{}, errors.New("recall client requires HTTPS, fingerprint, credential file, authority ID and epoch")
		}
	default:
		return Config{}, errors.New("recall.mode must be disabled, host or client")
	}
	stateRoot := settings.Runtime.StateRoot
	if stateRoot == "" {
		var err error
		stateRoot, err = bootstrapStateRoot()
		if err != nil {
			return Config{}, err
		}
	}
	runtime := Config{
		SettingsFile: service.Path, AgentDockHome: stateRoot, AgentDockDefaultDir: settings.Runtime.WorkspaceRoot,
		BrowserExecutable:     settings.Runtime.BrowserExecutable,
		AllowElevated:         settings.Security.AllowElevated,
		AgentDockArtifactRoot: settings.Runtime.ArtifactRoot, AgentDockScratchRoot: settings.Runtime.ScratchRoot,
		AgentDockCacheRoot: settings.Runtime.CacheRoot, LogLevel: settings.Runtime.LogLevel,
		Host: settings.Server.Host, Port: settings.Server.Port, AdminPort: adminPort, Stdio: settings.Server.Stdio,
		OAuthEnabled: settings.Server.OAuthEnabled, OAuthServerURL: settings.Server.OAuthServerURL,
		OAuthAccessTokenTTLSeconds: settings.Server.OAuthAccessTokenTTLSeconds, OAuthAccessTokenNeverExpires: settings.Server.OAuthAccessTokenNeverExpires,
		MCPAppsEnabled: settings.Server.MCPAppsEnabled, TrustedProxyCIDRs: settings.Server.TrustedProxyCIDRs,
		ContextTimeoutMS: settings.Execution.ContextTimeoutMS, WindowsCommandShell: settings.Execution.Shell,
		InstructionsFile: settings.Execution.InstructionsFile, AgentsAutoLoadDisabled: !settings.Execution.LoadProjectRules,
		CommandEnvFromEnv: settings.Execution.CommandEnvironment,
		ACPEnabled:        settings.ACP.Enabled, ACPDefaultProfile: settings.ACP.DefaultProfile, ACPProfiles: slices.Clone(settings.ACP.Profiles),
		ACPMaxPrompts: settings.ACP.MaxConcurrentPrompts, ACPInteractionMS: settings.ACP.InteractionTimeoutMS,
		SystemProtection: settings.Permissions.SafeDefaults, PeerMonitor: settings.PeerMonitor, Recall: settings.Recall,
		Interconnect: settings.Interconnect,
	}
	if tokenFile := strings.TrimSpace(settings.Server.TokenFile); tokenFile != "" {
		if !filepath.IsAbs(tokenFile) {
			tokenFile = filepath.Join(filepath.Dir(service.Path), tokenFile)
		}
		token, err := os.ReadFile(tokenFile)
		if err != nil {
			return Config{}, fmt.Errorf("load server.auth_token_file: %w", err)
		}
		runtime.AuthToken = strings.TrimSpace(string(token))
		if runtime.AuthToken == "" {
			return Config{}, errors.New("server.auth_token_file is empty")
		}
	}
	if err := runtime.normalize(false); err != nil {
		return Config{}, err
	}
	return runtime, runtime.ValidateAuth()
}

func (service FileService) ResolveReference(filename string) string {
	if filepath.IsAbs(filename) {
		return filename
	}
	return filepath.Join(filepath.Dir(service.Path), filename)
}

func DefaultSettingsTOML() ([]byte, error) {
	return toml.Marshal(DefaultFileSettings())
}

func (service FileService) InitializeManaged(ctx context.Context, runtime Config) error {
	release, err := filelock.Acquire(ctx, service.Path+".lock")
	if err != nil {
		return err
	}
	defer release()
	if _, err := service.Load(); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	settings := DefaultFileSettings()
	settings.Runtime = RuntimeSettings{
		StateRoot: runtime.AgentDockHome, WorkspaceRoot: runtime.AgentDockDefaultDir,
		ArtifactRoot: runtime.AgentDockArtifactRoot, ScratchRoot: runtime.AgentDockScratchRoot,
		CacheRoot: runtime.AgentDockCacheRoot, LogLevel: runtime.LogLevel,
		BrowserExecutable: runtime.BrowserExecutable,
	}
	settings.Server = ServerSettings{
		Host: runtime.Host, Port: runtime.Port, Stdio: runtime.Stdio,
		OAuthAccessTokenTTLSeconds: runtime.OAuthAccessTokenTTLSeconds, OAuthAccessTokenNeverExpires: runtime.OAuthAccessTokenNeverExpires,
		TrustedProxyCIDRs: runtime.TrustedProxyCIDRs, MCPAppsEnabled: runtime.MCPAppsEnabled,
	}
	settings.Execution = ExecutionSettings{
		Shell: runtime.WindowsCommandShell, ContextTimeoutMS: runtime.ContextTimeoutMS,
		InstructionsFile: runtime.InstructionsFile, LoadProjectRules: !runtime.AgentsAutoLoadDisabled,
		CommandEnvironment: runtime.CommandEnvFromEnv,
	}
	settings.ACP = ACPSettings{
		Enabled: runtime.ACPEnabled, DefaultProfile: runtime.ACPDefaultProfile, Profiles: slices.Clone(runtime.ACPProfiles),
		MaxConcurrentPrompts: runtime.ACPMaxPrompts, InteractionTimeoutMS: runtime.ACPInteractionMS,
	}
	if runtime.AuthToken != "" {
		settings.Server.TokenFile = filepath.Join("credentials", "mcp-bearer")
		if err := atomicfile.Write(service.ResolveReference(settings.Server.TokenFile), []byte(runtime.AuthToken), 0600); err != nil {
			return err
		}
	}
	_, err = service.saveLocked(settings, 0)
	return err
}
