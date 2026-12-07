package client

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ExternalServerProvider supplies dynamic MCP definitions owned by direct
// heavy-plugin packages. Provider results are merged in memory and are never
// persisted into the standalone mcp/servers.json registry.
type ExternalServerProvider func(context.Context) (map[string]ServerConfig, error)

func (m *Manager) SetExternalServerProvider(provider ExternalServerProvider) error {
	m.registryMu.Lock()
	defer m.registryMu.Unlock()
	if err := m.ensureOpenLocked(); err != nil {
		return err
	}
	m.external = provider
	servers, err := m.store.load()
	if err != nil {
		return newError("MCP_REGISTRY_READ_FAILED", "read dynamic MCP registry", true, nil, err)
	}
	combined, err := m.mergeExternalLocked(context.Background(), servers)
	if err != nil {
		return err
	}
	m.mu.Lock()
	staleStates := m.replaceRegistryLocked(combined)
	m.mu.Unlock()
	return closeServerStates(staleStates)
}

func (m *Manager) Add(cfg ServerConfig) (ServerSummary, error) {
	cfg = normalizeServerConfig(cfg)
	if err := validateServerConfig(cfg); err != nil {
		return ServerSummary{}, newError("MCP_CONFIG_INVALID", err.Error(), false, map[string]any{"server": cfg.Name}, err)
	}
	m.registryMu.Lock()
	defer m.registryMu.Unlock()
	if err := m.ensureOpenLocked(); err != nil {
		return ServerSummary{}, err
	}
	external, err := m.externalServersLocked(context.Background())
	if err != nil {
		return ServerSummary{}, err
	}
	if _, exists := external[cfg.Name]; exists {
		return ServerSummary{}, newError("MCP_SERVER_MANAGED_BY_PLUGIN", "dynamic MCP server is owned by an installed plugin", false, map[string]any{"server": cfg.Name}, nil)
	}
	servers, err := m.store.update(func(servers map[string]ServerConfig) error {
		if _, exists := servers[cfg.Name]; exists {
			return newError("MCP_SERVER_EXISTS", "dynamic MCP server already exists", false, map[string]any{"server": cfg.Name}, nil)
		}
		servers[cfg.Name] = cfg
		return nil
	})
	if err != nil {
		var mcpErr *Error
		if errors.As(err, &mcpErr) {
			return ServerSummary{}, err
		}
		return ServerSummary{}, newError("MCP_REGISTRY_WRITE_FAILED", "persist dynamic MCP server", false, map[string]any{"server": cfg.Name}, err)
	}

	combined, err := m.mergeExternalLocked(context.Background(), servers)
	if err != nil {
		return ServerSummary{}, err
	}
	m.mu.Lock()
	staleStates := m.replaceRegistryLocked(combined)
	state := m.states[cfg.Name]
	cfg = m.servers[cfg.Name]
	m.mu.Unlock()
	closeServerStates(staleStates)
	return summaryFor(cfg, state), nil
}

func (m *Manager) Remove(name string) error {
	name = strings.TrimSpace(name)
	m.registryMu.Lock()
	defer m.registryMu.Unlock()
	if err := m.ensureOpenLocked(); err != nil {
		return err
	}
	external, err := m.externalServersLocked(context.Background())
	if err != nil {
		return err
	}
	if _, exists := external[name]; exists {
		return newError("MCP_SERVER_MANAGED_BY_PLUGIN", "dynamic MCP server is owned by an installed plugin", false, map[string]any{"server": name}, nil)
	}
	servers, err := m.store.update(func(servers map[string]ServerConfig) error {
		if _, exists := servers[name]; !exists {
			return newError("MCP_SERVER_NOT_FOUND", "dynamic MCP server not found", false, map[string]any{"server": name}, nil)
		}
		delete(servers, name)
		return nil
	})
	if err != nil {
		var mcpErr *Error
		if errors.As(err, &mcpErr) {
			return err
		}
		return newError("MCP_REGISTRY_WRITE_FAILED", "remove dynamic MCP server", false, map[string]any{"server": name}, err)
	}
	combined, err := m.mergeExternalLocked(context.Background(), servers)
	if err != nil {
		return err
	}
	m.mu.Lock()
	staleStates := m.replaceRegistryLocked(combined)
	m.mu.Unlock()
	return closeServerStates(staleStates)
}

func (m *Manager) SetEnabled(name string, enabled bool) (ServerSummary, error) {
	name = strings.TrimSpace(name)
	m.registryMu.Lock()
	defer m.registryMu.Unlock()
	if err := m.ensureOpenLocked(); err != nil {
		return ServerSummary{}, err
	}
	external, err := m.externalServersLocked(context.Background())
	if err != nil {
		return ServerSummary{}, err
	}
	if _, exists := external[name]; exists {
		return ServerSummary{}, newError("MCP_SERVER_MANAGED_BY_PLUGIN", "dynamic MCP server state is managed by its plugin", false, map[string]any{"server": name}, nil)
	}
	var selected ServerConfig
	servers, err := m.store.update(func(servers map[string]ServerConfig) error {
		cfg, exists := servers[name]
		if !exists {
			return newError("MCP_SERVER_NOT_FOUND", "dynamic MCP server not found", false, map[string]any{"server": name}, nil)
		}
		cfg.Enabled = enabled
		servers[name] = cfg
		selected = cfg
		return nil
	})
	if err != nil {
		var mcpErr *Error
		if errors.As(err, &mcpErr) {
			return ServerSummary{}, err
		}
		return ServerSummary{}, newError("MCP_REGISTRY_WRITE_FAILED", "persist dynamic MCP server state", false, map[string]any{"server": name}, err)
	}
	combined, err := m.mergeExternalLocked(context.Background(), servers)
	if err != nil {
		return ServerSummary{}, err
	}
	m.mu.Lock()
	staleStates := m.replaceRegistryLocked(combined)
	state := m.states[name]
	selected = m.servers[name]
	m.mu.Unlock()
	if err := closeServerStates(staleStates); err != nil {
		return ServerSummary{}, err
	}
	if !enabled {
		if err := closeState(state); err != nil {
			return ServerSummary{}, err
		}
	}
	return summaryFor(selected, state), nil
}

func (m *Manager) replaceRegistryLocked(servers map[string]ServerConfig) []*serverState {
	registryChanged := len(servers) != len(m.servers)
	states := make(map[string]*serverState, len(servers))
	stale := make([]*serverState, 0)
	for name, cfg := range servers {
		if previous, exists := m.servers[name]; exists {
			if sameConfiguration(previous, cfg) {
				cfg.revision = previous.revision
				servers[name] = cfg
				states[name] = m.states[name]
				continue
			}
			registryChanged = true
			cfg.revision = m.nextRevisionLocked()
			servers[name] = cfg
			if sameConnection(previous, cfg) {
				states[name] = m.states[name]
				continue
			}
		} else {
			registryChanged = true
			cfg.revision = m.nextRevisionLocked()
			servers[name] = cfg
		}
		if previousState := m.states[name]; previousState != nil {
			stale = append(stale, previousState)
		}
		states[name] = m.newCatalogState(cfg)
	}
	for name, state := range m.states {
		if _, exists := servers[name]; !exists && state != nil {
			stale = append(stale, state)
		}
	}
	m.servers = servers
	m.states = states
	if registryChanged {
		m.queueCatalogNotice()
	}
	return stale
}

func (m *Manager) externalServersLocked(ctx context.Context) (map[string]ServerConfig, error) {
	if m.external == nil {
		return map[string]ServerConfig{}, nil
	}
	provided, err := m.external(ctx)
	if err != nil {
		return nil, pluginRegistryFailure(err)
	}
	servers := make(map[string]ServerConfig, len(provided))
	for key, raw := range provided {
		name := strings.TrimSpace(key)
		cfg := normalizeServerConfig(raw)
		if cfg.Name == "" {
			cfg.Name = name
		}
		if name == "" || cfg.Name != name {
			return nil, newError("MCP_PLUGIN_CONFIG_INVALID", "plugin MCP map key and server name must match", false, map[string]any{"key": key, "server": cfg.Name}, nil)
		}
		if err := validateServerConfig(cfg); err != nil {
			return nil, newError("MCP_PLUGIN_CONFIG_INVALID", err.Error(), false, map[string]any{"server": name}, err)
		}
		servers[name] = cfg
	}
	return servers, nil
}

func (m *Manager) mergeExternalLocked(ctx context.Context, standalone map[string]ServerConfig) (map[string]ServerConfig, error) {
	base, err := m.mergeExternalBaseLocked(ctx, standalone)
	if err != nil {
		return nil, err
	}
	return m.applyOverridesLocked(base)
}

func (m *Manager) mergeExternalBaseLocked(ctx context.Context, standalone map[string]ServerConfig) (map[string]ServerConfig, error) {
	combined := make(map[string]ServerConfig, len(standalone))
	for name, cfg := range standalone {
		combined[name] = cfg
	}
	external, err := m.externalServersLocked(ctx)
	if err != nil {
		return nil, err
	}
	for name, cfg := range external {
		if _, exists := combined[name]; exists {
			return nil, newError("MCP_SERVER_CONFLICT", "plugin MCP server conflicts with a standalone registration", false, map[string]any{"server": name}, nil)
		}
		combined[name] = cfg
	}
	return combined, nil
}

func (m *Manager) syncRegistry() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return m.syncRegistryContext(ctx)
}

func (m *Manager) syncRegistryContext(ctx context.Context) error {
	if err := lockWithContext(ctx, &m.registryMu); err != nil {
		return err
	}
	defer m.registryMu.Unlock()
	if err := m.ensureOpenLocked(); err != nil {
		return err
	}
	servers, err := m.store.loadContext(ctx)
	if err != nil {
		return newError("MCP_REGISTRY_READ_FAILED", "read dynamic MCP registry", true, nil, err)
	}
	combined, err := m.mergeExternalLocked(ctx, servers)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Metadata readers do not wait for an unrelated retired server's call.
	// Check the bound before publishing so cancellation cannot leak clients.
	if !m.canRetireRegistry(combined) {
		return newError("MCP_UPDATE_BUSY", "prior MCP generations are still draining", true, nil, nil)
	}
	m.mu.Lock()
	staleStates := m.replaceRegistryLocked(combined)
	m.mu.Unlock()
	for _, state := range staleStates {
		m.retireState(state)
	}
	return nil
}
