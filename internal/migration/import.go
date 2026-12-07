package migration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

const product = "AgentDock Workbench"
const maxMetadata = 16 << 20

var importIDPattern = regexp.MustCompile("^[0-9]{1,24}$")

type Category struct {
	ID       string   `json:"id"`
	Selected bool     `json:"selected_by_default"`
	Paths    []string `json:"paths,omitempty"`
	Files    int      `json:"files"`
	Bytes    int64    `json:"bytes"`
	Reason   string   `json:"requires_action,omitempty"`
}

type Inspection struct {
	Product      string     `json:"source_product"`
	Source       string     `json:"source"`
	Destination  string     `json:"destination"`
	Categories   []Category `json:"categories"`
	ActiveWrites bool       `json:"active_writes"`
}

type Selection struct {
	Categories []string `json:"categories"`
	Artifacts  []string `json:"artifacts,omitempty"`
}

type Report struct {
	ImportID string `json:"import_id"`
	Inspection
	Selection Selection                    `json:"selection"`
	Imported  map[string]int               `json:"imported"`
	IDs       map[string]map[string]string `json:"source_ids"`
	Review    []string                     `json:"requires_review,omitempty"`
	Committed bool                         `json:"committed"`
	CreatedAt time.Time                    `json:"created_at"`
}

func paths(source, destination string) (string, string, error) {
	if source == "" || destination == "" {
		return "", "", errors.New("source and destination are required")
	}
	source, err := filepath.Abs(source)
	if err != nil {
		return "", "", err
	}
	destination, err = filepath.Abs(destination)
	if err != nil {
		return "", "", err
	}
	source, err = workspace.CanonicalNativePath(source)
	if err != nil {
		return "", "", err
	}
	destination, err = workspace.CanonicalNativePath(destination)
	if err != nil {
		return "", "", err
	}
	for _, pair := range [][2]string{{source, destination}, {destination, source}} {
		relative, err := filepath.Rel(pair[0], pair[1])
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return "", "", errors.New("source and destination cannot overlap")
		}
	}
	return source, destination, nil
}

func knownCategories() []Category {
	return []Category{
		{ID: "settings", Selected: true, Paths: []string{"agentdock.env"}},
		{ID: "workspaces", Selected: true, Paths: []string{"workspaces.json"}},
		{ID: "tasks", Selected: true, Paths: []string{"tasks"}},
		{ID: "conversations", Selected: true, Paths: []string{"execution/conversations.json"}},
		{ID: "history", Selected: true, Paths: []string{"tasks/activity"}},
		{ID: "skills", Selected: true, Paths: []string{"skills", "instructions.md"}},
		{ID: "permissions", Selected: true, Paths: []string{"execution/permissions/policy.json"}},
		{ID: "artifacts", Paths: []string{"artifacts"}, Reason: "Select specific attachment files before importing."},
		{ID: "plugins", Selected: true, Paths: []string{"mcp/servers.json"}},
		{ID: "credentials", Reason: "Sign in again using ACTOVO."},
	}
}

func Inspect(source, destination string) (Inspection, error) {
	source, destination, err := paths(source, destination)
	if err != nil {
		return Inspection{}, err
	}
	root, err := os.OpenRoot(source)
	if err != nil {
		return Inspection{}, err
	}
	defer root.Close()
	result := Inspection{Product: product, Source: source, Destination: destination, Categories: knownCategories()}
	formatRecognized := false
	for i := range result.Categories {
		category := &result.Categories[i]
		for _, item := range category.Paths {
			err := fs.WalkDir(root.FS(), item, func(name string, entry fs.DirEntry, err error) error {
				if errors.Is(err, os.ErrNotExist) && name == item {
					return nil
				}
				if err != nil {
					return err
				}
				if category.ID == "tasks" && name == "tasks/activity" {
					return fs.SkipDir
				}
				if entry.IsDir() && strings.HasPrefix(entry.Name(), ".") {
					return fs.SkipDir
				}
				if entry.Type().IsRegular() {
					info, err := entry.Info()
					if err != nil {
						return err
					}
					category.Files++
					category.Bytes += info.Size()
				}
				return nil
			})
			if err != nil {
				return Inspection{}, err
			}
		}
		if category.Selected && category.Files != 0 {
			formatRecognized = true
		}
	}
	if !formatRecognized {
		return Inspection{}, errors.New("no recognized AgentDock Workbench data was found")
	}
	result.ActiveWrites, err = sourceBusy(root)
	return result, err
}

func sourceBusy(root *os.Root) (bool, error) {
	for _, name := range []string{"tasks/.store.lock", "tasks/.thread-transaction.json", "execution/.conversations.lock", "tasks/activity/.activity.lock"} {
		_, err := root.Lstat(name)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

func openStage(destination, importID string) string {
	return filepath.Join(filepath.Dir(destination), ".actovo-import-"+importID)
}

func Import(ctx context.Context, source, destination, selectionFile string, port int, workspace string) (Report, error) {
	if port < 1 || port > 65535 {
		return Report{}, errors.New("ACTOVO port must be between 1 and 65535")
	}
	inspection, err := Inspect(source, destination)
	if err != nil {
		return Report{}, err
	}
	if inspection.ActiveWrites {
		return Report{}, errors.New("AgentDock is writing state; stop that instance before importing")
	}
	destination = inspection.Destination
	var selection Selection
	if err = readJSON(selectionFile, &selection); err != nil {
		return Report{}, err
	}
	if len(selection.Categories) == 0 {
		return Report{}, errors.New("select at least one import category")
	}
	selected := map[string]bool{}
	for _, id := range selection.Categories {
		if selected[id] {
			return Report{}, fmt.Errorf("duplicate import category %q", id)
		}
		known := false
		for _, category := range inspection.Categories {
			if category.ID != id {
				continue
			}
			if category.Reason != "" && id != "artifacts" {
				return Report{}, fmt.Errorf("%s: %s", id, category.Reason)
			}
			known = true
		}
		if !known {
			return Report{}, fmt.Errorf("unknown import category %q", id)
		}
		selected[id] = true
	}
	if selected["artifacts"] != (len(selection.Artifacts) > 0) {
		return Report{}, errors.New("select the artifacts category together with its individual files")
	}
	unlock, err := filelock.Acquire(ctx, destination+".import.lock")
	if err != nil {
		return Report{}, err
	}
	defer unlock()
	if err = requireEmptyDestination(destination); err != nil {
		return Report{}, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(destination), ".actovo-import-")
	if err != nil {
		return Report{}, err
	}
	ready := false
	defer func() {
		if !ready {
			_ = os.RemoveAll(stage)
		}
	}()
	root, err := os.OpenRoot(inspection.Source)
	if err != nil {
		return Report{}, err
	}
	defer root.Close()
	report := Report{
		ImportID:   strings.TrimPrefix(filepath.Base(stage), ".actovo-import-"),
		Inspection: inspection, Selection: selection, Imported: map[string]int{},
		IDs: map[string]map[string]string{}, CreatedAt: time.Now().UTC(),
	}
	settings := config.DefaultFileSettings()
	settings.Runtime.StateRoot = destination
	settings.Runtime.WorkspaceRoot = workspace
	settings.Server.Port = port
	if selected["settings"] {
		if err = importSettings(root, &settings, &report); err != nil {
			return Report{}, err
		}
	}
	settingsService := config.FileService{Path: filepath.Join(stage, config.ConfigFileName)}
	if _, err = settingsService.Save(ctx, settings, 0); err != nil {
		return Report{}, err
	}
	for _, convert := range []struct {
		category string
		run      func(context.Context, *os.Root, string, config.FileSettings, *Report) error
	}{
		{"workspaces", importWorkspaces}, {"tasks", importTasks},
		{"conversations", importConversations}, {"history", importHistory},
		{"skills", importSkills}, {"permissions", importPermissions}, {"plugins", importExtensions}, {"artifacts", importArtifacts},
	} {
		if selected[convert.category] {
			report.Imported[convert.category] = 0
			if err = convert.run(ctx, root, stage, settings, &report); err != nil {
				return Report{}, fmt.Errorf("%s: %w", convert.category, err)
			}
		}
	}
	if busy, err := sourceBusy(root); err != nil || busy {
		if err == nil {
			err = errors.New("AgentDock changed state during import; retry after stopping it")
		}
		return Report{}, err
	}
	if err = writeReport(stage, report); err != nil {
		return Report{}, err
	}
	ready = true
	return commit(ctx, stage, report)
}

func Resume(ctx context.Context, destination, importID string) (Report, error) {
	if !importIDPattern.MatchString(importID) {
		return Report{}, errors.New("invalid import ID")
	}
	var err error
	destination, err = workspace.CanonicalNativePath(destination)
	if err != nil {
		return Report{}, err
	}
	unlock, err := filelock.Acquire(ctx, destination+".import.lock")
	if err != nil {
		return Report{}, err
	}
	defer unlock()
	for _, dir := range []string{destination, openStage(destination, importID)} {
		var report Report
		err := readJSON(filepath.Join(dir, "import-report.json"), &report)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return Report{}, err
		}
		if report.ImportID != importID || report.Destination != destination || report.Product != product {
			continue
		}
		if dir == destination {
			report.Committed = true
			return report, nil
		}
		return commit(ctx, dir, report)
	}
	return Report{}, errors.New("import transaction was not found")
}

func commit(ctx context.Context, stage string, report Report) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, fmt.Errorf("import %s: %w", report.ImportID, err)
	}
	if err := requireEmptyDestination(report.Destination); err != nil {
		return Report{}, err
	}
	if err := os.Remove(report.Destination); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Report{}, err
	}
	report.Committed = true
	if err := writeReport(stage, report); err != nil {
		return Report{}, err
	}
	if err := os.Rename(stage, report.Destination); err != nil {
		return Report{}, fmt.Errorf("import %s: %w", report.ImportID, err)
	}
	return report, nil
}

func requireEmptyDestination(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("destination must be a directory")
	}
	entries, err := os.ReadDir(path)
	if err == nil && len(entries) != 0 {
		return errors.New("destination already contains ACTOVO data")
	}
	return err
}

func readJSON(path string, output any) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return parseJSON(file, output)
}

func parseJSON(file io.Reader, output any) error {
	raw, err := io.ReadAll(io.LimitReader(file, maxMetadata+1))
	if err != nil {
		return err
	}
	if len(raw) > maxMetadata {
		return errors.New("state file exceeds import limit")
	}
	return json.Unmarshal(raw, output)
}

func writeReport(stage string, report Report) error {
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(stage, "import-report.json"), raw, 0600)
}
