package client

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"time"
)

func (m *Manager) List() []ServerSummary {
	if err := m.syncRegistry(); err != nil {
		slog.Warn("refresh dynamic MCP registry before list failed", "error", err)
	}
	m.mu.RLock()
	names := make([]string, 0, len(m.servers))
	for name := range m.servers {
		names = append(names, name)
	}
	sort.Strings(names)
	items := make([]ServerSummary, 0, len(names))
	for _, name := range names {
		items = append(items, summaryFor(m.servers[name], m.states[name]))
	}
	m.mu.RUnlock()
	return items
}

func (m *Manager) EnabledIndexContext(ctx context.Context) ([]ServerSummary, error) {
	if err := m.syncRegistryContext(ctx); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	items := make([]ServerSummary, 0, len(m.servers))
	for name, cfg := range m.servers {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if cfg.Enabled {
			items = append(items, summaryFor(cfg, m.states[name]))
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}

func (m *Manager) EnabledIndex() []ServerSummary {
	all := m.List()
	items := make([]ServerSummary, 0, len(all))
	for _, item := range all {
		if item.Enabled {
			items = append(items, item)
		}
	}
	return items
}

func (m *Manager) Inspect(name string) (ServerConfig, ServerSummary, error) {
	if err := m.syncRegistry(); err != nil {
		return ServerConfig{}, ServerSummary{}, err
	}
	m.mu.RLock()
	cfg, exists := m.servers[strings.TrimSpace(name)]
	state := m.states[strings.TrimSpace(name)]
	m.mu.RUnlock()
	if !exists {
		return ServerConfig{}, ServerSummary{}, newError("MCP_SERVER_NOT_FOUND", "dynamic MCP server not found", false, map[string]any{"server": name}, nil)
	}
	return cfg, summaryFor(cfg, state), nil
}

func (m *Manager) Refresh(ctx context.Context, name string) (ServerSummary, []ToolSummary, error) {
	if err := m.syncRegistryContext(ctx); err != nil {
		return ServerSummary{}, nil, err
	}
	cfg, state, unlockState, err := m.lockServerContext(ctx, strings.TrimSpace(name))
	if err != nil {
		return ServerSummary{}, nil, err
	}
	defer unlockState()
	if !cfg.Enabled {
		return ServerSummary{}, nil, newError("MCP_SERVER_DISABLED", "dynamic MCP server is disabled", false, map[string]any{"server": cfg.Name}, nil)
	}
	runtimeCfg, err := m.prepareRuntimeConfig(ctx, cfg)
	if err != nil {
		recordStateError(state, err)
		return ServerSummary{}, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.TimeoutMS)*time.Millisecond)
	defer cancel()
	if err = checkExpectedMCPRefresh(ctx, runtimeCfg); err != nil {
		return ServerSummary{}, nil, err
	}
	tools, err := refreshStateLocked(ctx, runtimeCfg, state)
	summary := summaryForLocked(cfg, state)
	if err != nil {
		return summary, nil, err
	}
	items := summarizeTools(cfg.Name, tools)
	for i := range items {
		items[i].SourceType = cfg.SourceType
		items[i].PluginName = cfg.PluginName
	}
	return summary, items, nil
}

// ListTools resolves one enabled server and returns its complete lazy-loaded
// tool index. Heavy plugins use this only after their first-level description
// has been selected, so MCP tool descriptions stay out of the root context.
func (m *Manager) ListTools(ctx context.Context, server string) ([]ToolSummary, error) {
	if err := m.syncRegistryContext(ctx); err != nil {
		return nil, err
	}
	server = strings.TrimSpace(server)
	configs, err := m.searchServers(server)
	if err != nil {
		return nil, err
	}
	if len(configs) != 1 {
		return nil, newError("MCP_SERVER_REQUIRED", "one dynamic MCP server is required", false, map[string]any{"server": server}, nil)
	}
	tools, err := m.ensureTools(ctx, configs[0].Name)
	if err != nil {
		return nil, err
	}
	return summarizeTools(configs[0].Name, tools), nil
}

func (m *Manager) InspectTool(ctx context.Context, qualifiedName string) (string, Tool, error) {
	if err := m.syncRegistryContext(ctx); err != nil {
		return "", Tool{}, err
	}
	server, name, err := splitQualifiedToolName(qualifiedName)
	if err != nil {
		return "", Tool{}, newError("MCP_TOOL_NAME_INVALID", err.Error(), false, map[string]any{"tool": qualifiedName}, err)
	}
	tools, err := m.ensureTools(ctx, server)
	if err != nil {
		return "", Tool{}, err
	}
	tool, exists := tools[name]
	if !exists {
		return "", Tool{}, newError("MCP_TOOL_NOT_FOUND", "MCP tool not found", false, map[string]any{"tool": qualifiedName}, nil)
	}
	return server, tool, nil
}

func (m *Manager) ensureTools(ctx context.Context, name string) (map[string]Tool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cached, fresh, err := m.catalogSnapshot(name); err != nil {
		return nil, err
	} else if fresh || cached.cachedCallable() {
		return cloneTools(cached.Tools), nil
	}
	cfg, state, unlockState, err := m.lockServerContext(ctx, name)
	if err != nil {
		return nil, err
	}
	defer unlockState()
	if !cfg.Enabled {
		return nil, newError("MCP_SERVER_DISABLED", "dynamic MCP server is disabled", false, map[string]any{"server": name}, nil)
	}
	needsStart := state.client == nil || !state.discovered
	var runtimeCfg ServerConfig
	if needsStart {
		runtimeCfg, err = m.prepareRuntimeConfig(ctx, cfg)
		if err != nil {
			recordStateError(state, err)
			return nil, err
		}
	}
	operationCtx, cancel := context.WithTimeout(ctx, time.Duration(cfg.TimeoutMS)*time.Millisecond)
	defer cancel()
	if needsStart {
		return refreshStateLocked(operationCtx, runtimeCfg, state)
	}
	if !catalogFresh(state.snapshot.Load()) {
		return reloadCatalogLocked(operationCtx, cfg, state)
	}
	return cloneTools(state.tools), nil
}

func summarizeTools(server string, tools map[string]Tool) []ToolSummary {
	items := make([]ToolSummary, 0, len(tools))
	for _, tool := range tools {
		items = append(items, toolSummary(server, tool))
	}
	sort.Slice(items, func(i, j int) bool { return items[i].QualifiedName < items[j].QualifiedName })
	return items
}

func toolSummary(server string, tool Tool) ToolSummary {
	schemaDigest, _ := toolSchemaDigest(tool)
	annotationsDigest, _ := toolAnnotationsDigest(tool)
	return ToolSummary{
		Name:              tool.Name,
		QualifiedName:     qualifiedToolName(server, tool.Name),
		Title:             tool.Title,
		Description:       tool.Description,
		Server:            server,
		SchemaDigest:      schemaDigest,
		AnnotationsDigest: annotationsDigest,
		Annotations:       cloneJSONMap(tool.Annotations),
	}
}

func cloneTools(input map[string]Tool) map[string]Tool {
	out := make(map[string]Tool, len(input))
	for name, tool := range input {
		out[name] = cloneTool(tool)
	}
	return out
}

func toolSummaryForConfig(cfg ServerConfig, tool Tool) ToolSummary {
	item := toolSummary(cfg.Name, tool)
	item.SourceType = cfg.SourceType
	item.PluginName = cfg.PluginName
	return item
}

func toolSummaryForCatalog(cfg ServerConfig, catalog Catalog, tool Tool) ToolSummary {
	item := toolSummaryForConfig(cfg, tool)
	item.ServerFingerprint = catalog.ServerFingerprint
	item.CatalogRevision = catalog.Revision
	return item
}
