package recall

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/securepath"
)

const SessionCheckpointFile = ".actovo-checkpoint.md"
const maxSessionCheckpointBytes = 64 << 10

// SessionCheckpoint 表示跨会话断点续传检查点（兼容 .actovo-checkpoint.md）。
type SessionCheckpoint struct {
	WorkspaceRoot  string    `json:"workspace_root"`
	Summary        string    `json:"summary"`
	ModifiedFiles  []string  `json:"modified_files,omitempty"`
	PendingTasks   []string  `json:"pending_tasks,omitempty"`
	KeyDecisions   []string  `json:"key_decisions,omitempty"`
	CommandResults []string  `json:"command_results,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
}

var wikilinkRe = regexp.MustCompile(`\[\[([^\]|]+)(?:\|[^\]]+)?\]\]`)

// ExtractWikilinks 解析 Markdown 中的 [[wikilink]] 双向图谱引用。
func ExtractWikilinks(markdown string) []string {
	matches := wikilinkRe.FindAllStringSubmatch(markdown, -1)
	seen := map[string]struct{}{}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		target := strings.TrimSpace(m[1])
		if target == "" {
			continue
		}
		if _, ok := seen[target]; !ok {
			seen[target] = struct{}{}
			out = append(out, target)
		}
	}
	return out
}

// SaveSessionCheckpoint 将当前会话进度与待办持久化到工作区 .actovo-checkpoint.md。
func SaveSessionCheckpoint(cp SessionCheckpoint) (string, error) {
	if strings.TrimSpace(cp.WorkspaceRoot) == "" {
		return "", errors.New("workspace_root is required")
	}
	cp.UpdatedAt = time.Now().UTC()
	var b strings.Builder
	b.WriteString("# Actovo Session Checkpoint\n\n")
	fmt.Fprintf(&b, "- Updated: %s\n\n", cp.UpdatedAt.Format(time.RFC3339))
	b.WriteString("## Summary\n\n")
	b.WriteString(strings.TrimSpace(cp.Summary) + "\n\n")
	if len(cp.ModifiedFiles) > 0 {
		b.WriteString("## Modified Files\n\n")
		for _, f := range cp.ModifiedFiles {
			fmt.Fprintf(&b, "- `%s`\n", f)
		}
		b.WriteString("\n")
	}
	if len(cp.PendingTasks) > 0 {
		b.WriteString("## Pending Tasks\n\n")
		for _, t := range cp.PendingTasks {
			fmt.Fprintf(&b, "- [ ] %s\n", t)
		}
		b.WriteString("\n")
	}
	if len(cp.KeyDecisions) > 0 {
		b.WriteString("## Key Decisions\n\n")
		for _, d := range cp.KeyDecisions {
			fmt.Fprintf(&b, "- %s\n", d)
		}
		b.WriteString("\n")
	}
	if len(cp.CommandResults) > 0 {
		b.WriteString("## Command Results\n\n")
		for _, result := range cp.CommandResults {
			fmt.Fprintf(&b, "- %s\n", result)
		}
		b.WriteString("\n")
	}
	rawMeta, _ := json.Marshal(cp)
	fmt.Fprintf(&b, "<!-- actovo-checkpoint-json:%s -->\n", string(rawMeta))

	if b.Len() > maxSessionCheckpointBytes {
		return "", errors.New("session checkpoint exceeds 64 KiB")
	}
	path := filepath.Join(cp.WorkspaceRoot, SessionCheckpointFile)
	if err := atomicfile.Write(path, []byte(b.String()), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// LoadSessionCheckpoint 读取工作区最新的会话检查点。
func LoadSessionCheckpoint(workspaceRoot string) (SessionCheckpoint, error) {
	raw, err := securepath.ReadRegular(workspaceRoot, SessionCheckpointFile, maxSessionCheckpointBytes)
	if err != nil {
		return SessionCheckpoint{}, err
	}
	text := string(raw)
	const prefix = "<!-- actovo-checkpoint-json:"
	start := strings.LastIndex(text, prefix)
	if start >= 0 {
		rest := strings.TrimSpace(text[start+len(prefix):])
		if encoded, ok := strings.CutSuffix(rest, " -->"); ok {
			var cp SessionCheckpoint
			if err := json.Unmarshal([]byte(encoded), &cp); err == nil {
				cp.WorkspaceRoot = workspaceRoot
				return cp, nil
			}
		}
	}
	return SessionCheckpoint{WorkspaceRoot: workspaceRoot, Summary: strings.TrimSpace(text)}, nil
}
