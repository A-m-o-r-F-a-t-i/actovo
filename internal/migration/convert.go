package migration

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	mcpclient "github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp/client"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/permission"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

func legacyJSON(root *os.Root, name string, output any) (bool, error) {
	file, err := root.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer file.Close()
	return true, parseJSON(file, output)
}

func importSettings(root *os.Root, settings *config.FileSettings, report *Report) error {
	file, err := root.Open("agentdock.env")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(io.LimitReader(file, maxMetadata))
	for scanner.Scan() {
		name, value, found := strings.Cut(strings.TrimSpace(scanner.Text()), "=")
		if !found {
			continue
		}
		name, value = strings.TrimPrefix(name, "export "), strings.Trim(strings.TrimSpace(value), "'\"")
		switch name {
		case "AGENTDOCK_DEFAULT_DIR":
			if !availableProject(root.Name(), value) {
				report.Review = append(report.Review, "Review the legacy default workspace path.")
				continue
			}
			settings.Runtime.WorkspaceRoot = value
		case "AGENTDOCK_LOG_LEVEL":
			switch value {
			case "debug", "info", "warn", "error":
				settings.Runtime.LogLevel = value
			default:
				report.Review = append(report.Review, "Review the legacy logging preference.")
				continue
			}
		case "AGENTDOCK_WINDOWS_COMMAND_SHELL":
			settings.Execution.Shell = value
		default:
			continue
		}
		report.Imported["settings"]++
	}
	return scanner.Err()
}

func availableProject(source, dir string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	target, err := workspace.CanonicalNativePath(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(source, target)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	info, err := os.Stat(target)
	return err == nil && info.IsDir()
}

func importWorkspaces(ctx context.Context, root *os.Root, stage string, settings config.FileSettings, report *Report) error {
	var catalog struct {
		SchemaVersion int                `json:"schema_version"`
		Workspaces    []workspace.Record `json:"workspaces"`
	}
	found, err := legacyJSON(root, "workspaces.json", &catalog)
	if err != nil || !found {
		return err
	}
	if catalog.SchemaVersion != 1 {
		return errors.New("unsupported workspace schema")
	}
	defaultRoot := settings.Runtime.WorkspaceRoot
	if defaultRoot == "" {
		for _, row := range catalog.Workspaces {
			if row.Runtime == workspace.HostRuntime() && availableProject(root.Name(), row.Root) {
				defaultRoot = row.Root
				break
			}
		}
		if defaultRoot == "" {
			report.Review = append(report.Review, "Map the imported workspace paths where the original folders are accessible.")
			return nil
		}
	}
	registry, err := workspace.NewRegistryWithRoots(stage, defaultRoot, workspace.DefaultRoots{
		ArtifactRoot: filepath.Join(report.Destination, "artifacts"),
		ScratchRoot:  filepath.Join(report.Destination, "scratch"),
		CacheRoot:    filepath.Join(report.Destination, "cache"),
	})
	if err != nil {
		return err
	}
	mapping := make(map[string]string)
	for _, row := range catalog.Workspaces {
		if row.Runtime != "wsl" && !availableProject(root.Name(), row.Root) {
			report.Review = append(report.Review, "Map unavailable workspace "+row.Name+".")
			continue
		}
		registered, err := registry.Register(ctx, workspace.RegisterInput{
			Name: row.Name, Project: row.Project, Kind: row.Kind, Runtime: row.Runtime,
			Distribution: row.Distribution, Root: row.Root, DefaultWorkdir: row.DefaultWorkdir,
		})
		if err != nil {
			return err
		}
		mapping[row.ID] = registered.ID
	}
	report.IDs["workspaces"], report.Imported["workspaces"] = mapping, len(mapping)
	return nil
}

func importTasks(ctx context.Context, root *os.Root, stage string, _ config.FileSettings, report *Report) error {
	paths, err := fs.ReadDir(root.FS(), "tasks")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	store, err := taskstate.New(filepath.Join(stage, "tasks"))
	if err != nil {
		return err
	}
	tasks, threads := map[string]string{}, map[string]string{}
	for _, item := range paths {
		if !item.Type().IsRegular() || !strings.HasPrefix(item.Name(), "tsk_") || filepath.Ext(item.Name()) != ".json" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		var task taskstate.Task
		found, err := legacyJSON(root, "tasks/"+item.Name(), &task)
		if err != nil {
			return err
		}
		if !found || task.ID+".json" != item.Name() {
			return errors.New("legacy task identity mismatch")
		}
		dir := "tasks/threads/" + task.ID
		entries, err := fs.ReadDir(root.FS(), dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		var branches []taskstate.TaskThread
		for _, entry := range entries {
			if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			var thread taskstate.TaskThread
			found, err := legacyJSON(root, dir+"/"+entry.Name(), &thread)
			if err != nil {
				return err
			}
			if !found || thread.ID+".json" != entry.Name() {
				return errors.New("legacy thread identity mismatch")
			}
			branches = append(branches, thread)
		}
		result, mapping, err := store.ImportHistory(ctx, task, branches, report.IDs["workspaces"])
		if err != nil {
			return err
		}
		for source, target := range mapping {
			threads[task.ID+"/"+source] = target
		}
		tasks[task.ID] = result.ID
	}
	report.IDs["tasks"], report.IDs["threads"] = tasks, threads
	report.Imported["tasks"] = len(tasks)
	return nil
}

func importConversations(ctx context.Context, root *os.Root, stage string, _ config.FileSettings, report *Report) error {
	var source struct {
		SchemaVersion int                              `json:"schema_version"`
		Items         map[string]activity.Conversation `json:"items"`
	}
	found, err := legacyJSON(root, "execution/conversations.json", &source)
	if err != nil || !found {
		return err
	}
	if source.SchemaVersion != 1 {
		return errors.New("unsupported conversation schema")
	}
	registry, err := activity.NewConversationRegistry(filepath.Join(stage, "execution"))
	if err != nil {
		return err
	}
	ids, err := registry.ImportHistory(ctx, source.Items, report.IDs["tasks"], report.IDs["workspaces"])
	if err != nil {
		return err
	}
	report.IDs["conversations"], report.Imported["conversations"] = ids, len(ids)
	return nil
}

func importHistory(ctx context.Context, root *os.Root, stage string, _ config.FileSettings, report *Report) error {
	const dir = "tasks/activity"
	segments, err := fs.ReadDir(root.FS(), dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	target, err := activity.New(filepath.Join(stage, dir), activity.Options{Segments: 64})
	if err != nil {
		return err
	}
	calls := map[string]string{}
	batch := make([]activity.Event, 0, 32)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		_, err := target.AppendBatch(ctx, batch)
		batch = batch[:0]
		return err
	}
	for _, segment := range segments {
		if !segment.Type().IsRegular() || !strings.HasSuffix(segment.Name(), ".jsonl") {
			continue
		}
		err = readEvents(root, dir+"/"+segment.Name(), func(old activity.Event) error {
			if old.CallID == "" {
				return nil
			}
			id := calls[old.CallID]
			if id == "" {
				var err error
				id, err = activity.NewExecutionID("call_")
				if err != nil {
					return err
				}
				calls[old.CallID] = id
			}
			task := report.IDs["tasks"][old.TaskID]
			thread := report.IDs["threads"][old.TaskID+"/"+old.ThreadID]
			if task == "" {
				thread = ""
			}
			event := activity.Event{
				Binding: activity.Binding{CallID: id, ConversationID: report.IDs["conversations"][old.ConversationID],
					TaskID: task, ThreadID: thread, WorkspaceID: report.IDs["workspaces"][old.WorkspaceID]},
				Kind: old.Kind, Status: old.Status, CreatedAt: old.CreatedAt, ToolName: old.ToolName,
				Title: old.Title, Summary: old.Summary, OutputPreview: old.OutputPreview, StderrPreview: old.StderrPreview,
				ExitCode: old.ExitCode, ElapsedMS: old.ElapsedMS, LegacyImport: true,
			}
			batch = append(batch, event)
			if len(batch) == cap(batch) {
				return flush()
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if err := flush(); err != nil {
		return err
	}
	report.IDs["calls"], report.Imported["history"] = calls, len(calls)
	if len(calls) != 0 {
		report.Review = append(report.Review, "Imported calls retain their visible history. Select original attachments separately.")
	}
	return nil
}

func readEvents(root *os.Root, name string, yield func(activity.Event) error) error {
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 8192), activity.MaxEventBytes+1024)
	for scanner.Scan() {
		var event activity.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return err
		}
		if err := yield(event); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func importSkills(_ context.Context, root *os.Root, stage string, _ config.FileSettings, report *Report) error {
	for _, item := range []string{"skills", "instructions.md"} {
		err := fs.WalkDir(root.FS(), item, func(name string, entry fs.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) && name == item {
				return nil
			}
			if err != nil {
				return err
			}
			if entry.IsDir() && strings.HasPrefix(entry.Name(), ".") {
				return fs.SkipDir
			}
			if !entry.Type().IsRegular() || !strings.EqualFold(filepath.Ext(name), ".md") {
				return nil
			}
			file, err := root.Open(name)
			if err != nil {
				return err
			}
			raw, readErr := io.ReadAll(io.LimitReader(file, maxMetadata+1))
			_ = file.Close()
			if readErr != nil {
				return readErr
			}
			if len(raw) > maxMetadata {
				return fmt.Errorf("%s exceeds import limit", name)
			}
			if err := atomicfile.Write(filepath.Join(stage, "imported-content", filepath.FromSlash(name)), raw, 0600); err != nil {
				return err
			}
			report.Imported["skills"]++
			return nil
		})
		if err != nil {
			return err
		}
	}
	if report.Imported["skills"] != 0 {
		report.Review = append(report.Review, "Review imported Skill text and instructions before activating them.")
	}
	return nil
}

func importPermissions(ctx context.Context, root *os.Root, stage string, _ config.FileSettings, report *Report) error {
	var legacy permission.Policy
	found, err := legacyJSON(root, "execution/permissions/policy.json", &legacy)
	if err != nil || !found {
		return err
	}
	if legacy.SchemaVersion < 1 || legacy.SchemaVersion > permission.CurrentSchemaVersion {
		return errors.New("unsupported permission schema")
	}
	register, err := permission.New(filepath.Join(stage, "execution", "permissions"))
	if err != nil {
		return err
	}
	match := []permission.Rule{}
	for _, rule := range legacy.Rules {
		if rule.Effect != permission.Deny && rule.Effect != permission.Ask {
			continue
		}
		if rule.WorkspaceID != "" {
			rule.WorkspaceID = report.IDs["workspaces"][rule.WorkspaceID]
			if rule.WorkspaceID == "" {
				continue
			}
		}
		match = append(match, rule)
	}
	sort.Slice(match, func(i, j int) bool { return match[i].ID < match[j].ID })
	current, err := register.Get(ctx)
	if err != nil {
		return err
	}
	enabled := true
	next := permission.Rules
	if legacy.GlobalMode == permission.ReadOnly {
		next = permission.ReadOnly
	}
	_, err = register.Update(ctx, permission.Change{Scope: "global", Mode: next, ExpectedRevision: current.Revision, CustomPermissionsEnabled: &enabled, Rules: &match})
	if err == nil {
		report.Imported["permissions"] = len(match)
		report.Review = append(report.Review, "Review imported approval rules and recreate any required allow rules.")
	}
	return err
}

func importExtensions(_ context.Context, root *os.Root, stage string, _ config.FileSettings, report *Report) error {
	var source struct {
		Version int                      `json:"version"`
		Servers []mcpclient.ServerConfig `json:"servers"`
	}
	found, err := legacyJSON(root, "mcp/servers.json", &source)
	if err != nil || !found {
		return err
	}
	if source.Version != 1 {
		return errors.New("unsupported device MCP registry")
	}
	destination := []mcpclient.ServerConfig{}
	for _, old := range source.Servers {
		endpoint, parseErr := url.Parse(old.URL)
		if old.Transport != mcpclient.TransportStreamableHTTP || parseErr != nil || endpoint.User != nil ||
			(endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.Host == "" || endpoint.RawQuery != "" || endpoint.Fragment != "" {
			report.Review = append(report.Review, "Reconfigure the imported MCP server "+old.Name+".")
			continue
		}
		destination = append(destination, mcpclient.ServerConfig{
			Name: old.Name, Description: old.Description, Transport: old.Transport, URL: endpoint.String(), Enabled: false,
		})
	}
	if len(destination) == 0 {
		return nil
	}
	raw, err := json.MarshalIndent(struct {
		Version int                      `json:"version"`
		Servers []mcpclient.ServerConfig `json:"servers"`
	}{Version: 1, Servers: destination}, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(filepath.Join(stage, "mcp", "servers.json"), raw, 0600); err != nil {
		return err
	}
	report.Imported["plugins"] = len(destination)
	report.Review = append(report.Review, "Review the disabled MCP server definitions in Extensions before enabling them.")
	return nil
}

func importArtifacts(ctx context.Context, root *os.Root, stage string, _ config.FileSettings, report *Report) error {
	imported := make(map[string]string, len(report.Selection.Artifacts))
	for _, name := range report.Selection.Artifacts {
		if err := ctx.Err(); err != nil {
			return err
		}
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") ||
			!filepath.IsLocal(filepath.FromSlash(name)) {
			return fmt.Errorf("invalid relative artifact path %q", name)
		}
		from := "artifacts/" + name
		to := "artifacts/imported/" + name
		if _, exists := imported[from]; exists {
			return fmt.Errorf("duplicate artifact %q", name)
		}
		if err := copyArtifact(root, from, filepath.Join(stage, filepath.FromSlash(to))); err != nil {
			return fmt.Errorf("artifact %q: %w", name, err)
		}
		imported[from] = to
	}
	report.IDs["artifacts"], report.Imported["artifacts"] = imported, len(imported)
	return nil
}

func copyArtifact(root *os.Root, from, destination string) error {
	var info fs.FileInfo
	var err error
	path := ""
	for _, part := range strings.Split(from, "/") {
		path += part
		info, err = root.Lstat(filepath.FromSlash(path))
		if err != nil {
			return err
		}
		if path == from && !info.Mode().IsRegular() || path != from && !info.IsDir() {
			return errors.New("selected artifact must be a regular file inside the artifact directory")
		}
		path += "/"
	}
	input, err := root.Open(filepath.FromSlash(from))
	if err != nil {
		return err
	}
	defer input.Close()
	opened, err := input.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(opened, info) {
		return errors.New("artifact changed while it was being opened")
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, input)
	return errors.Join(copyErr, output.Sync(), output.Close())
}
