package app

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/publicpreview"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
)

const portExposureTool = "expose_port"

func newPublicPreview(cfg config.Config) *publicpreview.Manager {
	_, interconnectPort, _ := net.SplitHostPort(cfg.Interconnect.Address)
	port, _ := strconv.Atoi(interconnectPort)
	return publicpreview.New(cfg.Port, cfg.AdminPort, port)
}

func (r *Runtime) PublicPreviewHandler() http.Handler { return r.publicPreview }

func portExposureToolSpec() ToolSpec {
	return ToolSpec{
		Name: portExposureTool, Title: "Expose a development preview",
		Description: "Start, list, or stop temporary read-only previews for a local development server using the configured HTTPS tunnel.",
		Availability: func(cfg config.Config) bool {
			u, err := url.Parse(cfg.OAuthServerURL)
			return err == nil && u.Scheme == "https" && u.Hostname() != ""
		},
		Annotations: mutatingToolAnnotations(false, true),
		Contract: func(name string, _ config.Config) (ToolContract, bool) {
			input := contract.InputObject(map[string]any{
				"action":      map[string]any{"type": "string", "enum": []string{"start", "list", "stop"}},
				"local_port":  contract.BoundedInteger("Local development server port for start.", 1024, 65535),
				"ttl_seconds": contract.BoundedInteger("Preview life in seconds.", 1, 14400),
				"id":          contract.String("Preview ID for stop."),
			}, "action")
			output := contract.OutputObject(map[string]any{
				"action":   contract.String("Preview operation."),
				"preview":  map[string]any{"type": "object", "additionalProperties": true},
				"previews": contract.ObjectArray("Active previews from this connection."),
				"stopped":  contract.Boolean("Whether the preview closed."),
			}, "action")
			return newToolContract(name, input, output), true
		},
		Handler: typedToolHandler(portExposureTool, managePortExposure),
	}
}

type previewRequest struct {
	Action     string `json:"action"`
	LocalPort  int    `json:"local_port,omitempty"`
	TTLSeconds int    `json:"ttl_seconds,omitempty"`
	ID         string `json:"id,omitempty"`
}

func managePortExposure(ctx context.Context, r *Runtime, request previewRequest) (Result, error) {
	binding := activity.FromContext(ctx)
	owner := binding.SourceOwnerKey
	if owner == "" {
		owner = binding.ConversationID
	}
	switch request.Action {
	case "start":
		entry, err := r.publicPreview.Expose(owner, request.LocalPort, r.cfg.OAuthServerURL, time.Duration(request.TTLSeconds)*time.Second)
		if err != nil {
			return nil, toolError("PREVIEW_UNAVAILABLE", err.Error(), "validation")
		}
		return Result{"action": "start", "preview": entry}, nil
	case "list":
		entries := r.publicPreview.List(owner)
		sort.Slice(entries, func(i, j int) bool { return entries[i].ExpiresAt.Before(entries[j].ExpiresAt) })
		return Result{"action": "list", "previews": entries}, nil
	case "stop":
		if request.ID == "" {
			return nil, toolError("PREVIEW_ID_REQUIRED", "Preview ID is required.", "validation")
		}
		return Result{"action": "stop", "stopped": r.publicPreview.Stop(owner, request.ID)}, nil
	default:
		return nil, toolError("INVALID_ACTION", "Unknown preview action.", "validation")
	}
}
