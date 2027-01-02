package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/externalagent"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
	toolplugin "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/plugin"
	toolskill "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/skill"
	tooltask "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/task"
	toolworkspace "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/workspace"
	hostworkspace "github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

const (
	runtimeAPISource                = "actovo-api"
	runtimeAPIName                  = "workbench/v1"
	runtimeAPIContractRevision      = 3
	runtimeAPIMinimumClientRevision = 3
)

func (r *Runtime) RuntimeStatus() Result {
	tools := r.ToolNames()
	android := map[string]any{"connected": false}
	if r.androidExecutor != nil {
		android = r.androidExecutor.Status()
	}
	localEndpoint, _ := externalagent.LocalEndpoint(r.cfg.Host, r.cfg.Port)
	publicEndpoint := ""
	if strings.TrimSpace(r.cfg.OAuthServerURL) != "" {
		publicEndpoint, _ = externalagent.PublicEndpoint(r.cfg.OAuthServerURL)
	}
	externalAgentAccess := externalagent.Describe(
		localEndpoint,
		publicEndpoint,
		externalagent.AuthModeForRuntime(r.cfg.OAuthEnabled, r.cfg.AuthRequired()),
	)
	return Result{
		"runtime_api":               runtimeAPIName,
		"runtime_contract_revision": runtimeAPIContractRevision,
		"minimum_client_revision":   runtimeAPIMinimumClientRevision,
		"android_executor":          android,
		"external_agent_access":     externalAgentAccess,
		"ok":                        true,
		"source":                    runtimeAPISource,
		"service":                   config.ServerName,
		"version":                   buildinfo.Version,
		"actovo_home":            r.cfg.ACTOVOHome,
		"actovo_default_dir":     r.cfg.ACTOVODefaultDir,
		"path_model":                config.PathModel,
		"auth_enabled":              r.cfg.AuthRequired(),
		"memory_enabled":            r.cfg.Recall.Mode == "host" || r.cfg.Recall.Mode == "client",
		"tool_count":                len(tools),
		"tools":                     tools,
	}
}

func (r *Runtime) RuntimeSkills() (Result, error) {
	return r.skills.RuntimeSkills()
}

func (r *Runtime) RuntimeSkillSummaries() (Result, error) {
	return r.skills.RuntimeSkillSummaries()
}

func (r *Runtime) RuntimeSkill(skill string) (Result, error) {
	return r.skills.RuntimeSkill(skill)
}

func (r *Runtime) RuntimeSkillManage(ctx context.Context, args map[string]any) (Result, error) {
	result, err := r.Call(WithLocalUserAction(ctx), toolskill.ToolPackage, args)
	if err != nil {
		return nil, err
	}
	result["ok"] = true
	result["source"] = runtimeAPISource
	return result, nil
}

func (r *Runtime) RuntimeSkillFiles(skill string) (Result, error) {
	return r.skills.RuntimeSkillFiles(skill)
}

func (r *Runtime) RuntimeSkillFile(skill, relativePath string) (Result, error) {
	return r.skills.RuntimeSkillFile(skill, relativePath)
}

func (r *Runtime) RuntimeTasks(status string, limit int) (Result, error) {
	return r.taskTools.RuntimeTasks(status, limit)
}

func (r *Runtime) RuntimeTask(id string) (Result, error) {
	return r.taskTools.RuntimeTask(id)
}

func (r *Runtime) RuntimeTaskManage(ctx context.Context, args map[string]any) (Result, error) {
	result, err := r.Call(WithLocalUserAction(ctx), tooltask.ToolTaskManage, args)
	if err != nil {
		return nil, err
	}
	result["ok"] = true
	result["source"] = runtimeAPISource
	return result, nil
}

func (r *Runtime) RuntimeWorkspaceManage(ctx context.Context, args map[string]any) (Result, error) {
	result, err := r.Call(WithLocalUserAction(ctx), toolworkspace.ToolManage, args)
	if err != nil {
		return nil, err
	}
	result["ok"] = true
	result["source"] = runtimeAPISource
	return result, nil
}

func (r *Runtime) RuntimeWorkspaces(ctx context.Context) (Result, error) {
	result, err := r.workspaceTools.Manage(ctx, toolworkspace.Request{Action: "list"})
	if err != nil {
		return nil, err
	}
	result["ok"] = true
	result["source"] = runtimeAPISource
	return result, nil
}

func (r *Runtime) RuntimeWorkspace(ctx context.Context, id, project string) (Result, error) {
	result, err := r.workspaceTools.Manage(ctx, toolworkspace.Request{Action: "get", RegisterInput: hostworkspace.RegisterInput{WorkspaceID: strings.TrimSpace(id), Project: strings.TrimSpace(project)}})
	if err != nil {
		return nil, err
	}
	result["ok"] = true
	result["source"] = runtimeAPISource
	return result, nil
}

func (r *Runtime) RuntimeTaskDelete(id string) (Result, error) {
	selected, err := r.tasks.Get(id)
	if err != nil {
		return nil, toolError("TASK_NOT_FOUND", err.Error(), "not_found")
	}
	batch, err := r.RuntimeManagementBatch(context.Background(), "task", BatchRequest{IDs: []string{id}, Action: "delete", ConfirmPermanent: true})
	if err != nil {
		return nil, err
	}
	if len(batch.Items) != 1 {
		return nil, toolError("TASK_DELETE_FAILED", "No per-item deletion result was returned.", "runtime")
	}
	if batch.Items[0].Status != "succeeded" {
		return nil, toolError("TASK_DELETE_PROTECTED", batch.Items[0].Message, "conflict")
	}
	return Result{"ok": true, "source": runtimeAPISource, "action": "delete", "task_id": id, "management_only": true, "deleted_task": selected}, nil
}

func (r *Runtime) RuntimeCapabilities(ctx context.Context, refresh bool) (Result, error) {
	result, err := r.ACTOVOContext(activity.WithDiagnostic(ctx))
	if err != nil {
		return nil, err
	}
	result["source"] = runtimeAPISource
	return result, nil
}

func (r *Runtime) RuntimeMCPServers(ctx context.Context) (Result, error) {
	return r.runtimeMCPManage(ctx, map[string]any{"action": "list"})
}

func (r *Runtime) RuntimeMCPServer(ctx context.Context, name string) (Result, error) {
	return r.runtimeMCPManage(ctx, map[string]any{"action": "inspect", "name": name})
}

func (r *Runtime) RuntimeMCPManage(ctx context.Context, args map[string]any) (Result, error) {
	result, err := r.Call(WithLocalUserAction(ctx), toolmcp.ToolManage, args)
	if err != nil {
		return nil, err
	}
	result["ok"] = true
	result["source"] = runtimeAPISource
	return result, nil
}

func (r *Runtime) RuntimePlugins(ctx context.Context) (Result, error) {
	return r.runtimePluginManage(ctx, map[string]any{"action": "list"})
}

func (r *Runtime) RuntimePlugin(ctx context.Context, name string) (Result, error) {
	return r.runtimePluginManage(ctx, map[string]any{"action": "inspect", "name": name})
}

func (r *Runtime) RuntimePluginManage(ctx context.Context, args map[string]any) (Result, error) {
	result, err := r.Call(WithLocalUserAction(ctx), toolplugin.ToolManage, args)
	if err != nil {
		return nil, err
	}
	result["ok"] = true
	result["source"] = runtimeAPISource
	return result, nil
}

func (r *Runtime) runtimePluginManage(ctx context.Context, args map[string]any) (Result, error) {
	if err := r.validateToolArguments(toolplugin.ToolManage, args); err != nil {
		return nil, err
	}
	var request toolplugin.ManageRequest
	if err := decodeToolInput(toolplugin.ToolManage, args, &request); err != nil {
		return nil, err
	}
	result, err := r.plugins.Manage(ctx, request)
	if err != nil {
		return nil, err
	}
	result["ok"] = true
	result["source"] = runtimeAPISource
	return result, nil
}

func (r *Runtime) runtimeMCPManage(ctx context.Context, args map[string]any) (Result, error) {
	if err := r.validateToolArguments(toolmcp.ToolManage, args); err != nil {
		return nil, err
	}
	var request toolmcp.ManageRequest
	if err := decodeToolInput("mcp_manage", args, &request); err != nil {
		return nil, err
	}
	result, err := r.dynamicMCP.Manage(ctx, request)
	if err != nil {
		return nil, err
	}
	result["ok"] = true
	result["source"] = runtimeAPISource
	return result, nil
}

func (r *Runtime) RuntimeAgents(_ context.Context) (Result, error) {
	profiles := make([]map[string]any, 0, len(r.cfg.ACPProfiles))
	for _, profile := range r.cfg.ACPProfiles {
		profiles = append(profiles, map[string]any{
			"id":      profile.ID,
			"kind":    profile.Kind,
			"command": profile.Command,
			"args":    profile.Args,
			"enabled": profile.Enabled,
		})
	}
	return Result{
		"ok":              true,
		"source":          runtimeAPISource,
		"enabled":         r.cfg.ACPEnabled,
		"default_profile": r.cfg.ACPDefaultProfile,
		"profiles":        profiles,
	}, nil
}

func (r *Runtime) RuntimeAgentManage(ctx context.Context, args map[string]any) (Result, error) {
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	id := strings.TrimSpace(stringArg(args, "id"))
	if id == "" {
		return nil, toolError("ACP_ID_REQUIRED", "ACP profile id is required", "validation")
	}
	settingsPath := strings.TrimSpace(r.cfg.SettingsFile)
	if settingsPath == "" {
		var err error
		settingsPath, err = config.ResolveSettingsFile("")
		if err != nil {
			return nil, toolError("ACP_CONFIG_RESOLVE_FAILED", err.Error(), "runtime")
		}
	}
	service := config.FileService{Path: settingsPath}
	settings, err := service.Load()
	expected := settings.Revision
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, toolError("ACP_CONFIG_LOAD_FAILED", err.Error(), "runtime")
		}
		settings = config.DefaultFileSettings()
		expected = 0
	}

	switch action {
	case "upsert":
		command := strings.TrimSpace(stringArg(args, "command"))
		if command == "" || !filepath.IsAbs(command) {
			return nil, toolError("ACP_COMMAND_INVALID", "ACP command must be an absolute executable path", "validation")
		}
		kind := strings.ToLower(strings.TrimSpace(stringArg(args, "kind")))
		if kind == "" {
			switch id {
			case "codex", "claude", "grok":
				kind = id
			default:
				kind = "custom"
			}
		}
		enabled := true
		if raw, ok := args["enabled"].(bool); ok {
			enabled = raw
		}
		var profileArgs []string
		if rawArgs, ok := args["args"].([]any); ok {
			for _, item := range rawArgs {
				if text, ok := item.(string); ok {
					profileArgs = append(profileArgs, text)
				}
			}
		}
		profile := config.ACPProfile{
			ID:      id,
			Kind:    kind,
			Command: filepath.Clean(command),
			Args:    profileArgs,
			Enabled: enabled,
		}
		updated := false
		for i := range settings.ACP.Profiles {
			if settings.ACP.Profiles[i].ID == id {
				if len(profile.Args) == 0 && len(settings.ACP.Profiles[i].Args) > 0 {
					profile.Args = settings.ACP.Profiles[i].Args
				}
				profile.EnvFromEnv = settings.ACP.Profiles[i].EnvFromEnv
				profile.DisplayName = settings.ACP.Profiles[i].DisplayName
				settings.ACP.Profiles[i] = profile
				updated = true
				break
			}
		}
		if !updated {
			settings.ACP.Profiles = append(settings.ACP.Profiles, profile)
		}
		if enabled {
			settings.ACP.Enabled = true
			if setDefault, _ := args["set_default"].(bool); setDefault || strings.TrimSpace(settings.ACP.DefaultProfile) == "" {
				settings.ACP.DefaultProfile = id
			}
		} else {
			reconcileDisabledACP(&settings.ACP, id)
		}
	case "disable":
		found := false
		for i := range settings.ACP.Profiles {
			if settings.ACP.Profiles[i].ID == id {
				settings.ACP.Profiles[i].Enabled = false
				found = true
				break
			}
		}
		if !found {
			return nil, toolError("ACP_PROFILE_NOT_FOUND", "ACP profile not found", "not_found")
		}
		reconcileDisabledACP(&settings.ACP, id)
	default:
		return nil, toolError("ACP_ACTION_UNSUPPORTED", "unsupported ACP agent action", "validation")
	}

	saved, err := service.Save(ctx, settings, expected)
	if err != nil {
		return nil, toolError("ACP_CONFIG_SAVE_FAILED", err.Error(), "runtime")
	}
	return Result{
		"ok":               true,
		"source":           runtimeAPISource,
		"restart_required": true,
		"enabled":          saved.ACP.Enabled,
		"default_profile":  saved.ACP.DefaultProfile,
		"profiles":         saved.ACP.Profiles,
	}, nil
}

func reconcileDisabledACP(acp *config.ACPSettings, disabledID string) {
	firstEnabled := ""
	for _, p := range acp.Profiles {
		if p.Enabled {
			firstEnabled = p.ID
			break
		}
	}
	if firstEnabled == "" {
		acp.Enabled = false
		acp.DefaultProfile = ""
		return
	}
	if acp.DefaultProfile == disabledID || strings.TrimSpace(acp.DefaultProfile) == "" {
		acp.DefaultProfile = firstEnabled
	}
}

func (r *Runtime) RuntimeCompletionNotifications(ctx context.Context, limit int) (Result, error) {
	if !activity.IsLocalManagement(ctx) {
		return nil, activity.ErrConversationOwner
	}
	items, err := r.tasks.ClaimCompletionNotifications(ctx, limit, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	return Result{"notifications": items}, nil
}
