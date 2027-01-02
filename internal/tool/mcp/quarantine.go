package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/processlock"
	mcpclient "github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp/client"
)

const (
	QuarantineStatusPending  = "pending"
	QuarantineStatusApproved = "approved"
	QuarantineStatusDrifted  = "drifted"
)

// ToolApprovalRecord 记录单个上游动态 MCP 工具的审批指纹与隔离状态。
type ToolApprovalRecord struct {
	ServerID         string          `json:"server_id"`
	ToolName         string          `json:"tool_name"`
	DefinitionSHA256 string          `json:"definition_sha256"`
	Status           string          `json:"status"` // pending | approved | drifted
	ApprovedAt       time.Time       `json:"approved_at,omitempty"`
	LastSeenHash     string          `json:"last_seen_hash"`
	UpdatedAt        time.Time       `json:"updated_at"`
	Definition       ToolDigestInput `json:"definition"`
	Direct           bool            `json:"direct,omitempty"`
}

// ToolDigestInput 是参与 SHA-256 指纹计算的规范化工具定义字段。
type ToolDigestInput struct {
	Name              string         `json:"name"`
	Description       string         `json:"description"`
	InputSchema       map[string]any `json:"input_schema,omitempty"`
	Annotations       map[string]any `json:"annotations,omitempty"`
	ServerFingerprint string         `json:"server_fingerprint,omitempty"`
	OutputSchema      map[string]any `json:"output_schema,omitempty"`
}

// EnableToolReview 为正式 Core 入口启用外部 MCP 工具审核。
func (s *Service) EnableToolReview(coreHome string) (*QuarantineStore, error) {
	store := NewQuarantineStore(coreHome)
	if store.loadErr != nil {
		return nil, store.loadErr
	}
	s.quarantine = store
	s.mcpClients.SetToolReviewPolicy(func(ctx context.Context, server, fingerprint string, tool mcpclient.Tool) error {
		status, _, err := store.observeToolContext(ctx, server, reviewDefinition(fingerprint, tool))
		if err != nil {
			return toolErrorDetails("TOOL_REVIEW_UNAVAILABLE", "Unable to record the external tool definition.", "runtime", map[string]any{"executed": false})
		}
		if status.Status != QuarantineStatusApproved || status.DefinitionSHA256 != status.LastSeenHash {
			return toolErrorDetails("TOOL_QUARANTINED", "Review this external tool in the local MCP service settings before calling it.", "permission",
				map[string]any{"server": server, "tool": tool.Name, "status": status.Status, "definition_sha256": status.LastSeenHash, "executed": false})
		}
		if pinned, ok := ctx.Value(directApprovalKey{}).(ToolApprovalRecord); ok &&
			(!status.Direct || pinned.ServerID != server || pinned.ToolName != tool.Name || pinned.DefinitionSHA256 != status.DefinitionSHA256) {
			return toolErrorDetails("DIRECT_TOOL_CHANGED", "The Direct mapping was disabled or changed since discovery.", "permission", map[string]any{"executed": false})
		}
		readOnly, _ := tool.Annotations["readOnlyHint"].(bool)
		destructive, declared := tool.Annotations["destructiveHint"].(bool)
		if err := checkToolIntent(tool.Name, toolCallIntent(ctx), readOnly, destructive || !declared && !readOnly); err != nil {
			return toolErrorDetails("INTENT_MISMATCH", err.Error(), "permission", map[string]any{"server": server, "tool": tool.Name, "executed": false})
		}
		return nil
	})
	return store, nil
}

func reviewDefinition(fingerprint string, tool mcpclient.Tool) ToolDigestInput {
	return ToolDigestInput{Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema, Annotations: tool.Annotations,
		ServerFingerprint: fingerprint, OutputSchema: tool.OutputSchema}
}

type toolCallIntentKey struct{}

func withToolCallIntent(ctx context.Context, intent string) context.Context {
	return context.WithValue(ctx, toolCallIntentKey{}, intent)
}

func toolCallIntent(ctx context.Context) string {
	intent, _ := ctx.Value(toolCallIntentKey{}).(string)
	return intent
}

// ComputeToolDigest 对工具名称、描述、参数 Schema 与注解做确定性序列化并计算 SHA-256。
func ComputeToolDigest(input ToolDigestInput) string {
	raw, _ := json.Marshal(input)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// QuarantineStore 持久化维护上游动态 MCP 工具的定义漂移隔离状态。
type QuarantineStore struct {
	mu      sync.RWMutex
	path    string
	records map[string]ToolApprovalRecord
	loadErr error
	loaded  os.FileInfo
}

func NewQuarantineStore(coreHome string) *QuarantineStore {
	path := ""
	if strings.TrimSpace(coreHome) != "" {
		path = filepath.Join(coreHome, "mcp", "tool-approvals.json")
	}
	store := &QuarantineStore{
		path:    path,
		records: map[string]ToolApprovalRecord{},
	}
	store.loadErr = store.load()
	return store
}

func quarantineKey(serverID, toolName string) string {
	return strings.TrimSpace(serverID) + "::" + strings.TrimSpace(toolName)
}

// ObserveTool 在上游刷新 tools/list 时比对指纹：首次发现标为 pending，指纹变更标为 drifted。
func (q *QuarantineStore) ObserveTool(serverID string, def ToolDigestInput) (ToolApprovalRecord, bool) {
	record, changed, _ := q.observeTool(serverID, def)
	return record, changed
}

func (q *QuarantineStore) observeTool(serverID string, def ToolDigestInput) (ToolApprovalRecord, bool, error) {
	return q.observeToolContext(context.Background(), serverID, def)
}

func (q *QuarantineStore) observeToolContext(ctx context.Context, serverID string, def ToolDigestInput) (ToolApprovalRecord, bool, error) {
	if q == nil {
		return ToolApprovalRecord{ServerID: serverID, ToolName: def.Name, Status: QuarantineStatusApproved}, false, nil
	}
	hash := ComputeToolDigest(def)
	key := quarantineKey(serverID, def.Name)
	now := time.Now().UTC()

	release, err := q.lockState(ctx)
	if err != nil {
		return ToolApprovalRecord{}, false, err
	}
	defer release()

	existing, ok := q.records[key]
	if ok && existing.LastSeenHash == hash && existing.Definition.Name != "" {
		return existing, false, nil
	}
	if !ok {
		rec := ToolApprovalRecord{
			ServerID:         serverID,
			ToolName:         def.Name,
			DefinitionSHA256: hash,
			Status:           QuarantineStatusPending,
			LastSeenHash:     hash,
			UpdatedAt:        now,
			Definition:       def,
		}
		q.records[key] = rec
		if err := q.saveLocked(); err != nil {
			delete(q.records, key)
			return rec, false, err
		}
		slog.Info("外部 MCP 工具等待审核", "server", serverID, "tool", def.Name, "definition_sha256", hash)
		return rec, true, nil
	}

	drifted := false
	previous := existing
	existing.LastSeenHash = hash
	existing.UpdatedAt = now
	existing.Definition = def
	if existing.Status == QuarantineStatusApproved && existing.DefinitionSHA256 != hash {
		existing.Status = QuarantineStatusDrifted
		existing.Direct = false
		drifted = true
	}
	q.records[key] = existing
	if err := q.saveLocked(); err != nil {
		q.records[key] = previous
		return existing, false, err
	}
	if drifted {
		slog.Info("外部 MCP 工具定义已变更", "server", serverID, "tool", def.Name, "definition_sha256", hash)
	}
	return existing, drifted, nil
}

// Approve 人工确认放行当前最新指纹的工具定义。
func (q *QuarantineStore) Approve(serverID, toolName string) (ToolApprovalRecord, error) {
	return q.approve(serverID, toolName, "")
}

// ApproveDefinition 只放行操作员刚查看的定义，避免误批准随后变更的工具。
func (q *QuarantineStore) ApproveDefinition(serverID, toolName, expectedHash string) (ToolApprovalRecord, error) {
	if len(expectedHash) != sha256.Size*2 {
		return ToolApprovalRecord{}, errors.New("the reviewed definition digest is required")
	}
	return q.approve(serverID, toolName, expectedHash)
}

func (q *QuarantineStore) approve(serverID, toolName, expectedHash string) (ToolApprovalRecord, error) {
	if q == nil {
		return ToolApprovalRecord{}, errors.New("quarantine store not initialized")
	}
	key := quarantineKey(serverID, toolName)
	release, err := q.lockState(context.Background())
	if err != nil {
		return ToolApprovalRecord{}, err
	}
	defer release()
	rec, ok := q.records[key]
	if !ok {
		return ToolApprovalRecord{}, fmt.Errorf("tool %s on server %s not found", toolName, serverID)
	}
	if expectedHash != "" && expectedHash != rec.LastSeenHash {
		return ToolApprovalRecord{}, errors.New("tool definition changed; reload it before approving")
	}
	previous := rec
	rec.DefinitionSHA256 = rec.LastSeenHash
	rec.Status = QuarantineStatusApproved
	rec.ApprovedAt = time.Now().UTC()
	rec.UpdatedAt = rec.ApprovedAt
	q.records[key] = rec
	if err := q.saveLocked(); err != nil {
		q.records[key] = previous
		return ToolApprovalRecord{}, err
	}
	slog.Info("已放行外部 MCP 工具", "server", serverID, "tool", toolName, "definition_sha256", rec.DefinitionSHA256)
	return rec, nil
}

// CheckAllowed 校验工具是否处于已放行状态且符合调用意图分级。
func (q *QuarantineStore) CheckAllowed(serverID, toolName, intent string, readOnlyHint, destructiveHint bool) error {
	if q != nil {
		release, err := q.lockState(context.Background())
		if err != nil {
			return err
		}
		rec, ok := q.records[quarantineKey(serverID, toolName)]
		release()
		if !ok || rec.Status != QuarantineStatusApproved {
			status := QuarantineStatusPending
			if ok {
				status = rec.Status
			}
			return fmt.Errorf("TOOL_QUARANTINED: tool %s on server %s is %s and requires approval", toolName, serverID, status)
		}
	}
	return checkToolIntent(toolName, intent, readOnlyHint, destructiveHint)
}

func checkToolIntent(toolName, intent string, readOnlyHint, destructiveHint bool) error {
	switch strings.ToLower(strings.TrimSpace(intent)) {
	case "read":
		if destructiveHint || !readOnlyHint {
			return fmt.Errorf("INTENT_MISMATCH: read intent cannot invoke non-read-only tool %s", toolName)
		}
	case "write":
		if destructiveHint {
			return fmt.Errorf("INTENT_MISMATCH: write intent cannot invoke destructive tool %s", toolName)
		}
	}
	return nil
}

// DeleteRecord 删除单条外部 MCP 工具审核记录，若记录不存在返回 false。
func (q *QuarantineStore) DeleteRecord(ctx context.Context, serverID, toolName string) (bool, error) {
	if q == nil {
		return false, errors.New("quarantine store not initialized")
	}
	serverID = strings.TrimSpace(serverID)
	toolName = strings.TrimSpace(toolName)
	if serverID == "" || toolName == "" {
		return false, errors.New("server_id and tool_name are required")
	}
	release, err := q.lockState(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	key := quarantineKey(serverID, toolName)
	previous, ok := q.records[key]
	if !ok {
		return false, nil
	}
	delete(q.records, key)
	if err := q.saveLocked(); err != nil {
		q.records[key] = previous
		return false, err
	}
	slog.Info("已删除外部 MCP 工具审核记录", "server", serverID, "tool", toolName)
	return true, nil
}

// PruneServers 删除所有已不在 activeServers 集合中的 MCP 服务审核记录。
func (q *QuarantineStore) PruneServers(ctx context.Context, activeServers map[string]bool) (int, error) {
	if q == nil {
		return 0, errors.New("quarantine store not initialized")
	}
	release, err := q.lockState(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	removed := make(map[string]ToolApprovalRecord)
	for key, rec := range q.records {
		if !activeServers[strings.TrimSpace(rec.ServerID)] {
			removed[key] = rec
			delete(q.records, key)
		}
	}
	if len(removed) == 0 {
		return 0, nil
	}
	if err := q.saveLocked(); err != nil {
		for key, rec := range removed {
			q.records[key] = rec
		}
		return 0, err
	}
	slog.Info("已清理失效外部 MCP 工具审核记录", "removed", len(removed))
	return len(removed), nil
}

// List 返回全部隔离记录，按 server_id 和 tool_name 排序。
func (q *QuarantineStore) List() []ToolApprovalRecord {
	records, _ := q.Records(context.Background())
	return records
}

// Records 刷新本机其他 Core 进程写入的审核记录。
func (q *QuarantineStore) Records(ctx context.Context) ([]ToolApprovalRecord, error) {
	if q == nil {
		return nil, nil
	}
	release, err := q.lockState(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	out := make([]ToolApprovalRecord, 0, len(q.records))
	for _, rec := range q.records {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ServerID != out[j].ServerID {
			return out[i].ServerID < out[j].ServerID
		}
		return out[i].ToolName < out[j].ToolName
	})
	return out, nil
}

func (q *QuarantineStore) lockState(ctx context.Context) (func(), error) {
	q.mu.Lock()
	if q.path == "" {
		return q.mu.Unlock, nil
	}
	lockCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	lock, err := processlock.Acquire(lockCtx, q.path+".lock")
	if err != nil {
		q.mu.Unlock()
		return nil, err
	}
	release := func() {
		_ = lock.Release()
		q.mu.Unlock()
	}
	if err := q.load(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func (q *QuarantineStore) load() error {
	if q.path == "" {
		return nil
	}
	file, err := os.Open(q.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			q.records = map[string]ToolApprovalRecord{}
			q.loaded = nil
			return nil
		}
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if q.loaded != nil && os.SameFile(q.loaded, info) && q.loaded.Size() == info.Size() && q.loaded.ModTime().Equal(info.ModTime()) {
		return nil
	}
	var list []ToolApprovalRecord
	if err := json.NewDecoder(file).Decode(&list); err != nil {
		return err
	}
	q.records = make(map[string]ToolApprovalRecord, len(list))
	for _, rec := range list {
		q.records[quarantineKey(rec.ServerID, rec.ToolName)] = rec
	}
	q.loaded = info
	return nil
}

func (q *QuarantineStore) saveLocked() error {
	if q.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(q.path), 0o700); err != nil {
		return err
	}
	list := make([]ToolApprovalRecord, 0, len(q.records))
	for _, rec := range q.records {
		list = append(list, rec)
	}
	sort.Slice(list, func(i, j int) bool {
		return quarantineKey(list[i].ServerID, list[i].ToolName) < quarantineKey(list[j].ServerID, list[j].ToolName)
	})
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(q.path, raw, 0o600)
}
