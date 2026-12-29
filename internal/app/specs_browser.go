package app

import (
	"context"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/browser"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
)

func browserToolSpec() ToolSpec {
	const name = "browser_inspect"
	return ToolSpec{
		Name: name, Title: "Inspect a page in Chromium",
		Description:  "Open a page in an isolated Chromium profile and inspect its accessibility tree, console errors and failed requests. Use a snapshot digest and element ref to perform one verified click.",
		Availability: func(cfg config.Config) bool { return strings.TrimSpace(cfg.BrowserExecutable) != "" },
		Annotations:  mutatingToolAnnotations(false, true),
		Contract: func(name string, _ config.Config) (ToolContract, bool) {
			input := contract.InputObject(map[string]any{
				"url":             contract.String("HTTP or HTTPS page URL."),
				"click_ref":       contract.BoundedInteger("Click one element ref returned by a previous snapshot.", 1, 96),
				"snapshot_digest": contract.String("Required snapshot digest when clicking an element."),
			}, "url")
			output := contract.OutputObject(map[string]any{
				"url":             contract.String("Page URL without credentials, query, or fragment."),
				"title":           contract.String("Page title."),
				"snapshot_digest": contract.String("Digest identifying the current element list."),
				"elements":        contract.ObjectArray("Visible accessibility elements and actionable references."),
				"console":         contract.StringArray("Bounded console warnings and errors."),
				"failed_requests": contract.ObjectArray("Bounded list of network failures."),
			}, "url", "title", "snapshot_digest", "elements", "console", "failed_requests")
			return newToolContract(name, input, output), true
		},
		Handler: typedToolHandler(name, func(ctx context.Context, r *Runtime, request browser.Request) (Result, error) {
			snapshot, err := browser.Inspect(ctx, r.cfg.BrowserExecutable, request)
			if err != nil {
				return nil, toolError("BROWSER_INSPECTION_FAILED", err.Error(), "runtime")
			}
			var result Result
			if err := remarshal(snapshot, &result); err != nil {
				return nil, err
			}
			return result, nil
		}),
	}
}
