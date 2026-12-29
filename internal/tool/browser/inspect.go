package browser

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/network"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

const maxElements = 96
const maxDiagnostics = 12

var browserSlots = make(chan struct{}, 3)

type Request struct {
	URL            string `json:"url"`
	ClickRef       int    `json:"click_ref,omitempty"`
	SnapshotDigest string `json:"snapshot_digest,omitempty"`
}

type Element struct {
	Ref  int    `json:"ref,omitempty"`
	Role string `json:"role"`
	Name string `json:"name,omitempty"`
}

type Failure struct {
	URL   string `json:"url"`
	Error string `json:"error"`
}

type Snapshot struct {
	URL      string    `json:"url"`
	Title    string    `json:"title"`
	Digest   string    `json:"snapshot_digest"`
	Elements []Element `json:"elements"`
	Console  []string  `json:"console"`
	Failures []Failure `json:"failed_requests"`
}

type diagnostics struct {
	mu       sync.Mutex
	console  []string
	failures []Failure
	requests map[network.RequestID]string
}

type axNode struct {
	Ignored bool `json:"ignored"`
	Role    struct {
		Value string `json:"value"`
	} `json:"role"`
	Name struct {
		Value string `json:"value"`
	} `json:"name"`
	Backend cdp.BackendNodeID `json:"backendDOMNodeId"`
}

func Inspect(parent context.Context, executable string, request Request) (Snapshot, error) {
	target, err := url.Parse(strings.TrimSpace(request.URL))
	if err != nil || target.Hostname() == "" || target.User != nil || target.Scheme != "http" && target.Scheme != "https" {
		return Snapshot{}, errors.New("browser requires an HTTP(S) page URL without credentials")
	}
	if (request.ClickRef > 0) != (request.SnapshotDigest != "") {
		return Snapshot{}, errors.New("click_ref and snapshot_digest must be supplied together")
	}
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	select {
	case browserSlots <- struct{}{}:
		defer func() { <-browserSlots }()
	case <-ctx.Done():
		return Snapshot{}, ctx.Err()
	}
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.ExecPath(executable), chromedp.Flag("no-proxy-server", true))
	alloc, closeAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer closeAlloc()
	page, closePage := chromedp.NewContext(alloc)
	defer closePage()
	events := &diagnostics{requests: map[network.RequestID]string{}}
	chromedp.ListenTarget(page, events.capture)
	if err := chromedp.Run(page, network.Enable(), cdpruntime.Enable(), chromedp.Navigate(target.String())); err != nil {
		return Snapshot{}, err
	}
	snapshot, refs, err := readSnapshot(page)
	if err != nil {
		return Snapshot{}, err
	}
	if request.ClickRef > 0 {
		id := refs[request.ClickRef]
		if id == 0 || request.SnapshotDigest != snapshot.Digest {
			return Snapshot{}, errors.New("page changed or ref is no longer available; take another snapshot")
		}
		if err := chromedp.Run(page, chromedp.ActionFunc(func(ctx context.Context) error {
			if err := dom.ScrollIntoViewIfNeeded().WithBackendNodeID(id).Do(ctx); err != nil {
				return err
			}
			quads, err := dom.GetContentQuads().WithBackendNodeID(id).Do(ctx)
			if err != nil {
				return err
			}
			if len(quads) == 0 || len(quads[0]) != 8 {
				return errors.New("snapshot element has no visible area")
			}
			q := quads[0]
			return chromedp.MouseClickXY((q[0]+q[2]+q[4]+q[6])/4, (q[1]+q[3]+q[5]+q[7])/4).Do(ctx)
		})); err != nil {
			return Snapshot{}, err
		}
		snapshot, _, err = readSnapshot(page)
		if err != nil {
			return Snapshot{}, err
		}
	}
	events.mu.Lock()
	snapshot.Console = append([]string{}, events.console...)
	snapshot.Failures = append([]Failure{}, events.failures...)
	events.mu.Unlock()
	return snapshot, nil
}

func readSnapshot(page context.Context) (Snapshot, map[int]cdp.BackendNodeID, error) {
	snapshot := Snapshot{Elements: make([]Element, 0, maxElements)}
	refs := make(map[int]cdp.BackendNodeID)
	var location string
	err := chromedp.Run(page, chromedp.Location(&location), chromedp.Title(&snapshot.Title), chromedp.ActionFunc(func(ctx context.Context) error {
		var tree struct {
			Nodes []axNode `json:"nodes"`
		}
		// 仅解码快照使用的字段，兼容不同 Chromium 版本新增的无障碍属性。
		params := struct {
			Depth int `json:"depth"`
		}{Depth: 16}
		if err := cdp.Execute(ctx, "Accessibility.getFullAXTree", &params, &tree); err != nil {
			return err
		}
		for _, node := range tree.Nodes {
			if node.Ignored {
				continue
			}
			role, name := clip(node.Role.Value), clip(node.Name.Value)
			if role == "" || role == "generic" || role == "InlineTextBox" || role == "StaticText" {
				continue
			}
			entry := Element{Role: role, Name: name}
			switch role {
			case "link", "button", "checkbox", "radio", "switch", "menuitem", "tab":
				if node.Backend != 0 {
					entry.Ref = len(snapshot.Elements) + 1
					refs[entry.Ref] = node.Backend
				}
			}
			snapshot.Elements = append(snapshot.Elements, entry)
			if len(snapshot.Elements) == maxElements {
				break
			}
		}
		return nil
	}))
	snapshot.Title = clip(snapshot.Title)
	snapshot.URL = visibleURL(location)
	raw, _ := json.Marshal(snapshot.Elements)
	snapshot.Digest = fmt.Sprintf("%x", sha256.Sum256(append([]byte(location+"\x00"), raw...)))
	return snapshot, refs, err
}

func visibleURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" {
		return ""
	}
	parsed.RawQuery, parsed.Fragment, parsed.ForceQuery, parsed.User = "", "", false, nil
	return clip(parsed.String())
}

func clip(value string) string {
	for index := range value {
		if index >= 96 {
			return value[:index]
		}
	}
	return value
}

func (d *diagnostics) capture(event any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch event := event.(type) {
	case *network.EventRequestWillBeSent:
		if len(d.requests) < 256 {
			d.requests[event.RequestID] = visibleURL(event.Request.URL)
		}
	case *network.EventLoadingFinished:
		delete(d.requests, event.RequestID)
	case *network.EventResponseReceived:
		if event.Response.Status >= 400 && len(d.failures) < maxDiagnostics {
			d.failures = append(d.failures, Failure{URL: visibleURL(event.Response.URL), Error: fmt.Sprintf("HTTP %d", event.Response.Status)})
		}
	case *network.EventLoadingFailed:
		if !event.Canceled && len(d.failures) < maxDiagnostics {
			d.failures = append(d.failures, Failure{URL: d.requests[event.RequestID], Error: clip(event.ErrorText)})
		}
		delete(d.requests, event.RequestID)
	case *cdpruntime.EventConsoleAPICalled:
		if (event.Type == cdpruntime.APITypeError || event.Type == cdpruntime.APITypeWarning) && len(d.console) < maxDiagnostics && len(event.Args) > 0 {
			text := event.Args[0].Description
			if text == "" {
				_ = json.Unmarshal(event.Args[0].Value, &text)
			}
			d.console = append(d.console, clip(text))
		}
	case *cdpruntime.EventExceptionThrown:
		if event.ExceptionDetails != nil && len(d.console) < maxDiagnostics {
			d.console = append(d.console, clip(event.ExceptionDetails.Text))
		}
	}
}
