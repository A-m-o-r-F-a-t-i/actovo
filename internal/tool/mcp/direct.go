package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/capabilityrouting"
)

const maxDirectTools = 20

type directApprovalKey struct{}

func WithDirectApproval(ctx context.Context, record ToolApprovalRecord) context.Context {
	return context.WithValue(ctx, directApprovalKey{}, record)
}

func (record ToolApprovalRecord) DirectName() string {
	digest := sha256.Sum256([]byte(record.ServerID + "\x00" + record.ToolName))
	return "hub_direct_" + hex.EncodeToString(digest[:12])
}

func (q *QuarantineStore) SetDirect(ctx context.Context, server, tool, digest string, enabled bool) (ToolApprovalRecord, error) {
	if q == nil {
		return ToolApprovalRecord{}, errors.New("tool review is unavailable")
	}
	release, err := q.lockState(ctx)
	if err != nil {
		return ToolApprovalRecord{}, err
	}
	defer release()
	key := quarantineKey(server, tool)
	record, exists := q.records[key]
	if !exists || digest != record.LastSeenHash {
		return ToolApprovalRecord{}, errors.New("tool definition changed; reload it before updating Direct")
	}
	if record.Direct == enabled {
		return record, nil
	}
	if enabled {
		readOnly, _ := record.Definition.Annotations["readOnlyHint"].(bool)
		destructive, _ := record.Definition.Annotations["destructiveHint"].(bool)
		if record.Status != QuarantineStatusApproved || record.DefinitionSHA256 != digest || !readOnly || destructive {
			return ToolApprovalRecord{}, errors.New("Direct requires a reviewed, read-only tool definition")
		}
		count := 0
		for _, entry := range q.records {
			if entry.Direct {
				count++
			}
		}
		if count >= maxDirectTools {
			return ToolApprovalRecord{}, errors.New("Direct already has 20 mapped tools")
		}
	}
	previous := record
	record.Direct = enabled
	q.records[key] = record
	if err := q.saveLocked(); err != nil {
		q.records[key] = previous
		return ToolApprovalRecord{}, err
	}
	return record, nil
}

func (s *Service) DirectTools(ctx context.Context) ([]ToolApprovalRecord, error) {
	records, err := s.quarantine.Records(ctx)
	if err != nil {
		return nil, err
	}
	index, err := s.mcpClients.EnabledIndexContext(ctx)
	if err != nil {
		return nil, err
	}
	enabled := make(map[string]bool, len(index))
	for _, server := range index {
		enabled[server.Name] = true
	}
	var out []ToolApprovalRecord
	for _, record := range records {
		if !record.Direct || record.Status != QuarantineStatusApproved || record.DefinitionSHA256 != record.LastSeenHash {
			continue
		}
		if !enabled[record.ServerID] || s.ensureAvailable(record.ServerID) != nil || capabilityrouting.RequiresExplicitMCPSelection(s.pluginName(record.ServerID), record.ServerID) {
			continue
		}
		out = append(out, record)
	}
	return out, nil
}
