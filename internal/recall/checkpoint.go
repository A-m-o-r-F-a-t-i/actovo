package recall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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
	WorkspaceRoot string    `json:"workspace_root"`
	Summary       string    `json:"summary"`
	ModifiedFiles []string  `json:"modified_files,omitempty"`
	PendingTasks  []string  `json:"pending_tasks,omitempty"`
	KeyDecisions  []string  `json:"key_decisions,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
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

// FetchOpenAICompatibleEmbedding 对接本地 Ollama 或 OpenAI 兼容 /v1/embeddings 端点。
func FetchOpenAICompatibleEmbedding(ctx context.Context, endpoint, apiKey, model, input string) ([]float32, error) {
	if strings.TrimSpace(endpoint) == "" || strings.TrimSpace(input) == "" {
		return nil, errors.New("embedding endpoint and input are required")
	}
	if strings.TrimSpace(model) == "" {
		model = "nomic-embed-text"
	}
	body, _ := json.Marshal(map[string]any{
		"model": model,
		"input": input,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("embedding endpoint returned status %d", resp.StatusCode)
	}
	var parsed struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	if len(parsed.Data) == 0 || len(parsed.Data[0].Embedding) == 0 {
		return nil, errors.New("empty embedding response")
	}
	return parsed.Data[0].Embedding, nil
}
