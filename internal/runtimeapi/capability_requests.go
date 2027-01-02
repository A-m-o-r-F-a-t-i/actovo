package runtimeapi

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
)

type runtimeSkillManageRequest struct {
	Action    string `json:"action"`
	Skill     string `json:"skill"`
	Source    string `json:"source,omitempty"`
	Version   string `json:"version,omitempty"`
	Activate  *bool  `json:"activate,omitempty"`
	PurgeData *bool  `json:"purge_data,omitempty"`
}

func decodeRuntimeSkillRequest(body []byte) (map[string]any, error) {
	if len(body) > 8*1024 {
		return nil, runtimeCapabilityRequestError("INVALID_SKILL_REQUEST", "Skill request body is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var request runtimeSkillManageRequest
	if err := decoder.Decode(&request); err != nil {
		return nil, runtimeCapabilityRequestError("INVALID_SKILL_REQUEST", "invalid Skill request body")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, runtimeCapabilityRequestError("INVALID_SKILL_REQUEST", "request body must contain exactly one JSON value")
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	args := map[string]any{"action": action}
	switch action {
	case "validate", "install":
		if strings.TrimSpace(request.Source) == "" {
			return nil, runtimeCapabilityRequestError("SKILL_SOURCE_REQUIRED", "Skill source path or URL is required")
		}
		args["source"] = strings.TrimSpace(request.Source)
		if strings.TrimSpace(request.Version) != "" {
			args["version"] = strings.TrimSpace(request.Version)
		}
		if action == "install" && request.Activate != nil {
			args["activate"] = *request.Activate
		}
	case "enable", "disable", "uninstall":
		if strings.TrimSpace(request.Skill) == "" {
			return nil, runtimeCapabilityRequestError("SKILL_NAME_REQUIRED", "Skill name is required")
		}
		args["skill"] = strings.TrimSpace(request.Skill)
		if action == "uninstall" {
			if strings.TrimSpace(request.Version) != "" {
				args["version"] = strings.TrimSpace(request.Version)
			}
			if request.PurgeData != nil {
				args["purge_data"] = *request.PurgeData
			}
		}
	default:
		return nil, runtimeCapabilityRequestError("SKILL_ACTION_UNSUPPORTED", "Skill action is not available through the Runtime API")
	}
	return args, nil
}

type runtimePluginManageRequest struct {
	Action                string `json:"action"`
	Name                  string `json:"name"`
	Source                string `json:"source"`
	SourceType            string `json:"source_type,omitempty"`
	SourceAdapter         string `json:"source_adapter,omitempty"`
	SourceVersion         string `json:"source_version,omitempty"`
	GitRef                string `json:"git_ref,omitempty"`
	GitCommit             string `json:"git_commit,omitempty"`
	Subdir                string `json:"subdir,omitempty"`
	SHA256                string `json:"sha256,omitempty"`
	Catalog               string `json:"catalog,omitempty"`
	CatalogItem           string `json:"catalog_item,omitempty"`
	Enabled               *bool  `json:"enabled,omitempty"`
	ReviewToken           string `json:"review_token,omitempty"`
	MemberType            string `json:"member_type"`
	Member                string `json:"member"`
	Confirmed             *bool  `json:"confirmed,omitempty"`
	ConfirmedSourceChange *bool  `json:"confirmed_source_change,omitempty"`
}

var runtimePluginManageActions = map[string]bool{
	"catalog": true, "validate": true, "install": true, "update": true,
	"remove": true, "enable": true, "disable": true,
	"member_enable": true, "member_disable": true,
	"heavy_enable": true, "heavy_disable": true,
}

func decodeRuntimePluginRequest(body []byte) (map[string]any, error) {
	if len(body) > 64*1024 {
		return nil, runtimeCapabilityRequestError("INVALID_PLUGIN_REQUEST", "plugin request body is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var request runtimePluginManageRequest
	if err := decoder.Decode(&request); err != nil {
		return nil, runtimeCapabilityRequestError("INVALID_PLUGIN_REQUEST", "invalid plugin request body")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, runtimeCapabilityRequestError("INVALID_PLUGIN_REQUEST", "request body must contain exactly one JSON value")
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if !runtimePluginManageActions[action] {
		return nil, runtimeCapabilityRequestError("PLUGIN_ACTION_UNSUPPORTED", "plugin action is not available through the Runtime API")
	}
	args := map[string]any{"action": action}
	switch action {
	case "catalog":
		if strings.TrimSpace(request.Source) == "" {
			return nil, runtimeCapabilityRequestError("PLUGIN_SOURCE_REQUIRED", "plugin catalog source is required")
		}
		args["source"] = request.Source
	case "validate", "install":
		if strings.TrimSpace(request.Source) == "" {
			return nil, runtimeCapabilityRequestError("PLUGIN_SOURCE_REQUIRED", "plugin directory, archive, Git, or catalog source is required")
		}
		args["source"] = request.Source
	case "update":
		if strings.TrimSpace(request.Name) == "" {
			return nil, runtimeCapabilityRequestError("PLUGIN_NAME_REQUIRED", "plugin name is required for update")
		}
		if strings.TrimSpace(request.Source) == "" {
			return nil, runtimeCapabilityRequestError("PLUGIN_SOURCE_REQUIRED", "plugin directory, archive, Git, or catalog source is required")
		}
		args["name"] = request.Name
		args["source"] = request.Source
	case "member_enable", "member_disable":
		if strings.TrimSpace(request.Name) == "" || strings.TrimSpace(request.MemberType) == "" || strings.TrimSpace(request.Member) == "" {
			return nil, runtimeCapabilityRequestError("PLUGIN_MEMBER_REQUIRED", "plugin name, member_type, and member are required")
		}
		args["name"] = request.Name
		args["member_type"] = request.MemberType
		args["member"] = request.Member
	default:
		if strings.TrimSpace(request.Name) == "" {
			return nil, runtimeCapabilityRequestError("PLUGIN_NAME_REQUIRED", "plugin name is required")
		}
		args["name"] = request.Name
	}
	if action == "catalog" || action == "validate" || action == "install" || action == "update" {
		for key, value := range map[string]string{
			"source_type":    request.SourceType,
			"source_adapter": request.SourceAdapter,
			"source_version": request.SourceVersion,
			"git_ref":        request.GitRef,
			"git_commit":     request.GitCommit,
			"subdir":         request.Subdir,
			"sha256":         request.SHA256,
			"catalog":        request.Catalog,
			"catalog_item":   request.CatalogItem,
		} {
			if strings.TrimSpace(value) != "" {
				args[key] = strings.TrimSpace(value)
			}
		}
	}
	if request.Enabled != nil && (action == "install" || action == "update") {
		args["enabled"] = *request.Enabled
	}
	if (action == "install" || action == "update") && request.ReviewToken != "" {
		args["review_token"] = request.ReviewToken
	}
	// Preserve explicit client consent; validation and package review never imply
	// permission to change an installed source. Nil also keeps legacy requests unchanged.
	if request.Confirmed != nil {
		args["confirmed"] = *request.Confirmed
	}
	if request.ConfirmedSourceChange != nil {
		args["confirmed_source_change"] = *request.ConfirmedSourceChange
	}
	return args, nil
}

func runtimePluginName(path string) (string, bool) {
	const prefix = "/internal/runtime/plugins/"
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	name := strings.TrimSpace(strings.TrimPrefix(path, prefix))
	if name == "" || strings.Contains(name, "/") {
		return "", false
	}
	return name, true
}

func runtimeCapabilityRequestError(code, message string) error {
	return &app.ToolError{Code: code, Message: message, Category: "validation"}
}
