package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	QuarantineStatusPending  = "pending"
	QuarantineStatusApproved = "approved"
	QuarantineStatusDrifted  = "drifted"
)

// ToolApprovalRecord 记录单个上游动态 MCP 工具的审批指纹与隔离状态。
type ToolApprovalRecord struct {
	ServerID         string    `json:"server_id"`
	ToolName         string    `json:"tool_name"`
	DefinitionSHA256 string    `json:"definition_sha256"`
	Status           string    `json:"status"` // pending | approved | drifted
	ApprovedAt       time.Time `json:"approved_at,omitempty"`
	LastSeenHash     string    `json:"last_seen_hash"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// ToolDigestInput 是参与 SHA-256 指纹计算的规范化工具定义字段。
type ToolDigestInput struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema,omitempty"`
	Annotations map[string]any `json:"annotations,omitempty"`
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
	_ = store.load()
	return store
}

func quarantineKey(serverID, toolName string) string {
	return strings.TrimSpace(serverID) + "::" + strings.TrimSpace(toolName)
}

// ObserveTool 在上游刷新 tools/list 时比对指纹：首次发现标为 pending，指纹变更标为 drifted。
func (q *QuarantineStore) ObserveTool(serverID string, def ToolDigestInput) (ToolApprovalRecord, bool) {
	if q == nil {
		return ToolApprovalRecord{ServerID: serverID, ToolName: def.Name, Status: QuarantineStatusApproved}, false
	}
	hash := ComputeToolDigest(def)
	key := quarantineKey(serverID, def.Name)
	now := time.Now().UTC()

	q.mu.Lock()
	defer q.mu.Unlock()

	existing, ok := q.records[key]
	if !ok {
		rec := ToolApprovalRecord{
			ServerID:         serverID,
			ToolName:         def.Name,
			DefinitionSHA256: hash,
			Status:           QuarantineStatusPending,
			LastSeenHash:     hash,
			UpdatedAt:        now,
		}
		q.records[key] = rec
		_ = q.saveLocked()
		return rec, true
	}

	drifted := false
	existing.LastSeenHash = hash
	existing.UpdatedAt = now
	if existing.Status == QuarantineStatusApproved && existing.DefinitionSHA256 != hash {
		existing.Status = QuarantineStatusDrifted
		drifted = true
	}
	q.records[key] = existing
	_ = q.saveLocked()
	return existing, drifted
}

// Approve 人工确认放行当前最新指纹的工具定义。
func (q *QuarantineStore) Approve(serverID, toolName string) (ToolApprovalRecord, error) {
	if q == nil {
		return ToolApprovalRecord{}, errors.New("quarantine store not initialized")
	}
	key := quarantineKey(serverID, toolName)
	q.mu.Lock()
	defer q.mu.Unlock()
	rec, ok := q.records[key]
	if !ok {
		return ToolApprovalRecord{}, fmt.Errorf("tool %s on server %s not found", toolName, serverID)
	}
	rec.DefinitionSHA256 = rec.LastSeenHash
	rec.Status = QuarantineStatusApproved
	rec.ApprovedAt = time.Now().UTC()
	rec.UpdatedAt = rec.ApprovedAt
	q.records[key] = rec
	return rec, q.saveLocked()
}

// CheckAllowed 校验工具是否处于已放行状态且符合调用意图分级。
func (q *QuarantineStore) CheckAllowed(serverID, toolName, intent string, readOnlyHint, destructiveHint bool) error {
	if q != nil {
		q.mu.RLock()
		rec, ok := q.records[quarantineKey(serverID, toolName)]
		q.mu.RUnlock()
		if !ok || rec.Status != QuarantineStatusApproved {
			status := QuarantineStatusPending
			if ok {
				status = rec.Status
			}
			return fmt.Errorf("TOOL_QUARANTINED: tool %s on server %s is %s and requires approval", toolName, serverID, status)
		}
	}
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

// List 返回全部隔离记录，按 server_id 和 tool_name 排序。
func (q *QuarantineStore) List() []ToolApprovalRecord {
	if q == nil {
		return nil
	}
	q.mu.RLock()
	defer q.mu.RUnlock()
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
	return out
}

func (q *QuarantineStore) load() error {
	if q.path == "" {
		return nil
	}
	raw, err := os.ReadFile(q.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var list []ToolApprovalRecord
	if err := json.Unmarshal(raw, &list); err != nil {
		return err
	}
	for _, rec := range list {
		q.records[quarantineKey(rec.ServerID, rec.ToolName)] = rec
	}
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
	return os.WriteFile(q.path, raw, 0o600)
}
