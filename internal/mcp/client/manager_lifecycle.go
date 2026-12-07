package client

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/envstore"
)

func closeServerStates(states []*serverState) error {
	var result error
	for _, state := range states {
		result = errors.Join(result, closeState(state))
	}
	return result
}

func (m *Manager) Close() error {
	m.registryMu.Lock()
	defer m.registryMu.Unlock()
	m.catalogMu.Lock()
	alreadyClosed := m.closed.Swap(true)
	if m.cancelCatalog != nil {
		m.cancelCatalog()
	}
	m.catalogMu.Unlock()
	if alreadyClosed {
		return nil
	}
	m.mu.RLock()
	states := make([]*serverState, 0, len(m.states))
	for _, state := range m.states {
		states = append(states, state)
	}
	m.mu.RUnlock()
	var result error
	for _, state := range states {
		result = errors.Join(result, closeState(state))
	}
	m.catalogWG.Wait()
	m.retiredWG.Wait()
	return result
}

func (m *Manager) lockServer(name string) (ServerConfig, *serverState, func(), error) {
	return m.lockServerContext(context.Background(), name)
}

func (m *Manager) lockServerContext(ctx context.Context, name string) (ServerConfig, *serverState, func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return ServerConfig{}, nil, nil, err
		}
		if m.closed.Load() {
			return ServerConfig{}, nil, nil, newError("MCP_MANAGER_CLOSED", "dynamic MCP manager is closed", false, nil, nil)
		}
		m.mu.RLock()
		_, exists := m.servers[name]
		state := m.states[name]
		m.mu.RUnlock()
		if !exists {
			return ServerConfig{}, nil, nil, newError("MCP_SERVER_NOT_FOUND", "dynamic MCP server not found", false, map[string]any{"server": name}, nil)
		}
		// Never hold registry RLock while waiting for another tool invocation. Metadata
		// updates remain instantaneous even when multiple calls queue on this server.
		if err := lockWithContext(ctx, &state.mu); err != nil {
			return ServerConfig{}, nil, nil, err
		}
		if m.closed.Load() {
			state.mu.Unlock()
			return ServerConfig{}, nil, nil, newError("MCP_MANAGER_CLOSED", "dynamic MCP manager is closed", false, nil, nil)
		}
		m.mu.RLock()
		cfg, exists := m.servers[name]
		current := m.states[name]
		m.mu.RUnlock()
		if !exists || current != state {
			state.mu.Unlock()
			continue
		}
		return cfg, state, state.mu.Unlock, nil
	}
}

func (m *Manager) ensureOpenLocked() error {
	if !m.closed.Load() {
		return nil
	}
	return newError("MCP_MANAGER_CLOSED", "dynamic MCP manager is closed", false, nil, nil)
}

func (m *Manager) runtimeConfig(cfg ServerConfig) (ServerConfig, error) {
	key := cfg.StorageKey
	if key == "" {
		key = cfg.Name
	}
	values, err := m.envs.Load(envstore.Scope{Kind: envstore.ScopeMCP, Name: key})
	if err != nil {
		return ServerConfig{}, newError("MCP_ENV_READ_FAILED", "read dynamic MCP environment", false, map[string]any{"server": cfg.Name}, err)
	}
	if cfg.PluginRoot != "" {
		for key := range values {
			if config.IsReservedPluginEnvironmentKey(key) {
				return ServerConfig{}, newError("MCP_ENV_READ_FAILED", "Plugin environment overrides a reserved variable", false, map[string]any{"server": cfg.Name, "key": key}, nil)
			}
		}
		cfg.SourceType = "plugin"
		if values == nil {
			values = map[string]string{}
		}
		// Only explicitly declared bindings may read a host value; scoped credentials
		// override those host bindings and are never written into Plugin provenance.
		for _, name := range cfg.HeaderEnv {
			if _, ok := values[name]; !ok {
				if value, exists := os.LookupEnv(name); exists {
					values[name] = value
				}
			}
		}
		for child, name := range cfg.EnvFromEnv {
			value, ok := values[name]
			if !ok {
				value, ok = os.LookupEnv(name)
			}
			if !ok {
				return ServerConfig{}, newError("MCP_AUTH_REQUIRED", "required Plugin environment binding is missing", false, map[string]any{"server": cfg.Name, "env": name}, nil)
			}
			values[child] = value
		}
		values[config.PluginDataDirEnvKey] = cfg.PluginData
	}
	cfg.RuntimeEnv = values
	return cfg, nil
}

func initializeStateLocked(ctx context.Context, cfg ServerConfig, state *serverState) (map[string]Tool, error) {
	_ = closeStateClientLocked(state)
	state.tools = nil
	var releaseRuntime func()
	if state.runtimeAcquire != nil {
		var err error
		releaseRuntime, err = state.runtimeAcquire(ctx, cfg)
		if err != nil {
			if releaseRuntime != nil {
				releaseRuntime()
			}
			recordStateError(state, err)
			return nil, err
		}
	}
	defer func() {
		if releaseRuntime != nil {
			releaseRuntime()
		}
	}()
	client, err := newProtocolClient(cfg)
	if err != nil {
		recordStateError(state, err)
		return nil, err
	}
	if notifier, ok := client.(interface{ setCatalogChanged(func()) }); ok && state.catalogChanged != nil {
		notifier.setCatalogChanged(func() { state.catalogChanged(client) })
	}
	if err := client.initialize(ctx); err != nil {
		_ = client.close()
		recordStateError(state, err)
		return nil, err
	}
	generation := protocolGeneration(client)
	listed, err := client.listTools(ctx)
	if err != nil {
		_ = client.close()
		recordStateError(state, err)
		return nil, err
	}
	tools, err := compileCatalog(ctx, cfg, listed)
	if err == nil && generation != protocolGeneration(client) {
		err = newError("MCP_CATALOG_CHANGED", "tool directory changed during pagination", true, map[string]any{"server": cfg.Name}, nil)
	}
	if err != nil {
		_ = client.close()
		recordStateError(state, err)
		return nil, err
	}
	state.catalogGeneration = generation
	state.client = client
	state.runtimeRelease, releaseRuntime = releaseRuntime, nil
	state.tools = tools
	state.lastError = ""
	state.lastErrorCode = ""
	state.refreshedAt = time.Now().UTC()
	state.discovered = true
	if info, ok := client.(interface{ ServerVersion() string }); ok {
		state.serverVersion = info.ServerVersion()
	}
	publishStateLocked(state)
	return cloneTools(tools), nil
}

func newProtocolClient(cfg ServerConfig) (protocolClient, error) {
	switch cfg.Transport {
	case TransportStreamableHTTP:
		return newStreamableHTTPClient(cfg), nil
	case TransportStdio:
		return newStdioClient(cfg), nil
	default:
		return nil, newError("MCP_TRANSPORT_UNSUPPORTED", fmt.Sprintf("unsupported MCP transport %q", cfg.Transport), false, map[string]any{"server": cfg.Name}, nil)
	}
}

func closeState(state *serverState) error {
	if state == nil {
		return nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	err := closeStateClientLocked(state)
	state.tools = nil
	state.lastError = ""
	state.lastErrorCode = ""
	state.refreshedAt = time.Time{}
	state.discovered = false
	publishStateLocked(state)
	return err
}

func closeStateClientLocked(state *serverState) error {
	var err error
	if state.client != nil {
		err = state.client.close()
		state.client = nil
	}
	if release := state.runtimeRelease; release != nil {
		state.runtimeRelease = nil
		release()
	}
	return err
}
