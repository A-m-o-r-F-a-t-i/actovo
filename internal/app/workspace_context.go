package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

type workspaceContextRequest struct {
	WorkspaceID             string  `json:"workspace_id,omitempty"`
	ConversationTitle       string  `json:"conversation_title,omitempty"`
	Path                    string  `json:"path,omitempty"`
	Workdir                 string  `json:"workdir,omitempty"`
	TargetKind              string  `json:"target_kind,omitempty"`
	KnownContextRevision    string  `json:"known_context_revision,omitempty"`
	ExpectedBindingRevision *uint64 `json:"expected_binding_revision,omitempty"`
	Refresh                 bool    `json:"refresh,omitempty"`
}

type workspaceSkillItem struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	File          string `json:"file"`
	SkillRef      string `json:"skill_ref"`
	SourceType    string `json:"source_type"`
	SourceID      string `json:"source_id"`
	ContentDigest string `json:"content_digest,omitempty"`
}

func watchWorkspaceSkills(files contextFiles, root string) {
	files.Add(root)
	files.Add(filepath.Join(root, ".agents"))
	files.Add(filepath.Join(root, ".agents", "skills"))
}

func (r *Runtime) workspaceContextSkills(ctx context.Context, root string) ([]workspaceSkillItem, []capabilityWarning) {
	files := r.contextSnapshots.projectFiles
	watchWorkspaceSkills(files, root)
	skillIndex, err := indexWorkspaceSkills(ctx, root, files.Add)
	items := make([]workspaceSkillItem, 0, len(skillIndex.Items))
	var warnings []capabilityWarning
	if err != nil {
		return items, []capabilityWarning{{Source: "workspace_skills", Message: "工作区 Skill 索引暂不可用。"}}
	}
	for _, item := range skillIndex.Items {
		skillRef, sourceID, err := r.skills.WorkspaceSkillRef(root, item.Name)
		if err != nil {
			warnings = append(warnings, capabilityWarning{Source: "workspace_skills", Message: "工作区 Skill 引用生成失败：" + item.Name})
			continue
		}
		items = append(items, workspaceSkillItem{
			Name: item.Name, Description: item.Description, File: skillRef + "/SKILL.md",
			SkillRef: skillRef, SourceType: "workspace", SourceID: sourceID, ContentDigest: item.Digest,
		})
	}
	if skillIndex.Truncated {
		warnings = append(warnings, capabilityWarning{Source: "workspace_skills", Message: "工作区 Skill 数量超过索引上限，仅返回稳定排序后的前 50 项。"})
	}
	return items, warnings
}

func (r *Runtime) workspaceContextTool(ctx context.Context, args map[string]any) (Result, error) {
	var request workspaceContextRequest
	if err := decodeToolInput("workspace_context", args, &request); err != nil {
		return nil, err
	}
	if request.WorkspaceID != "" && request.Path != "" {
		return nil, toolError("CONFLICTING_WORKSPACE_SELECTOR", "Choose workspace_id or path.", "validation")
	}
	binding := activity.FromContext(ctx)
	if request.ExpectedBindingRevision != nil && *request.ExpectedBindingRevision != binding.BindingRevision {
		return nil, toolError("CONTEXT_BINDING_CONFLICT", "The current workspace binding revision changed.", "conflict")
	}
	var record workspace.Record
	var target string
	var err error
	if request.Path != "" {
		resolved, resolveErr := r.ws.ResolveExisting(request.Path)
		if resolveErr != nil {
			return nil, workspaceFailure(resolveErr, binding, nil)
		}
		record, target, err = r.workspaceRegistry.ContextWorkspace(ctx, resolved.Abs)
	} else {
		if request.TargetKind == "external" {
			return nil, toolError("INVALID_ARGUMENTS", "An external context target requires an explicit path.", "validation")
		}
		id := request.WorkspaceID
		if id == "" {
			id = binding.WorkspaceID
		}
		record, err = r.workspaceRegistry.Select(ctx, id, "")
		target = filepath.Join(record.Root, record.DefaultWorkdir)
	}
	if err != nil {
		return nil, workspaceFailure(err, binding, nil)
	}
	if record.Runtime != workspace.HostRuntime() {
		return nil, toolError("CONTEXT_WORKSPACE_RUNTIME", "This workspace requires its configured runtime.", "validation")
	}
	if filepath.IsAbs(request.Workdir) {
		return nil, toolError("INVALID_ARGUMENTS", "workdir must be relative to the selected workspace.", "validation")
	}
	var auxiliary *workspace.ResolvedTarget
	switch request.TargetKind {
	case "artifact", "scratch", "cache":
		resolved, targetErr := workspace.ResolveTarget(record, workspace.TargetRequest{Kind: request.TargetKind, Path: request.Workdir, TaskID: binding.TaskID})
		if targetErr != nil {
			return nil, workspaceFailure(targetErr, binding, &record)
		}
		auxiliary = &resolved
	default:
		if request.Workdir != "" {
			target = filepath.Join(record.Root, request.Workdir)
		}
	}
	actual, err := filepath.EvalSymlinks(target)
	if err != nil {
		return nil, workspaceFailure(err, binding, &record)
	}
	relative, err := filepath.Rel(record.Root, actual)
	if err != nil || filepath.IsAbs(relative) || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return nil, workspaceFailure(workspace.ErrWorkspaceBoundary, binding, &record)
	}
	info, err := os.Stat(actual)
	if err != nil {
		return nil, workspaceFailure(err, binding, &record)
	}
	if !info.IsDir() {
		return nil, toolError("INVALID_ARGUMENTS", "The selected workdir is not a directory.", "validation")
	}
	selected := selectedContextWorkspace{record: record, workdir: actual}
	result, err := r.actovoContext(context.WithValue(ctx, selectedContextWorkspaceKey{}, selected), actual)
	if err != nil {
		return nil, err
	}
	skills, warnings := r.workspaceContextSkills(ctx, record.Root)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result["workdir"] = actual
	result["workspace_skills"] = skills
	result["peer_monitor"] = map[string]any{"enabled": r.peerMonitor.Enabled(), "configured_devices": len(r.peerMonitor.Peers())}
	result["recall"] = map[string]any{"enabled": r.cfg.Recall.Mode != "disabled" && r.cfg.Recall.Mode != "", "mode": r.cfg.Recall.Mode}
	if servers, ok := result["dynamic_mcp"].([]any); ok {
		for _, raw := range servers {
			server := modelObject(raw)
			server["scope"] = "actovo_device_mcp"
			server["origin"] = "actovo_device_mcp:" + stringArg(server, "name")
			server["discover_via"], server["inspect_via"], server["invoke_via"] = deviceMCPList, deviceMCPDescribe, deviceMCPCall
		}
	}
	if len(warnings) != 0 {
		var all []capabilityWarning
		if err := remarshal(result["warnings"], &all); err != nil {
			return nil, err
		}
		result["warnings"] = append(all, warnings...)
	}
	if auxiliary != nil {
		result["context_target"] = auxiliary
	}
	return result, nil
}
