package client

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/envstore"
)

type Manager struct {
	catalogCacheMu          sync.Mutex
	catalogContext          context.Context
	cancelCatalog           context.CancelFunc
	catalogMu               sync.Mutex
	catalogWG               sync.WaitGroup
	catalogObserver         atomic.Pointer[catalogChangeObserver]
	catalogNoticeGeneration atomic.Uint64
	catalogNoticeQueued     atomic.Bool
	overridePath            string
	runtimeOverrides        map[string]ConfigPatch
	revisionInstance        string
	revisionSequence        uint64
	retiredMu               sync.Mutex
	retired                 map[*serverState]bool
	retiredWG               sync.WaitGroup
	callObserver            atomic.Pointer[toolCallObserver]
	toolReview              atomic.Pointer[toolReviewPolicy]
	registryMu              sync.Mutex
	closed                  atomic.Bool
	mu                      sync.RWMutex
	store                   *store
	envs                    *envstore.Store
	external                ExternalServerProvider
	externalPrepare         func(context.Context, ServerConfig) error
	externalRuntimeLease    func(context.Context, ServerConfig) (func(), error)
	servers                 map[string]ServerConfig
	states                  map[string]*serverState
}

func NewManager(agentDockHome string, provided ...*envstore.Store) (*Manager, error) {
	registry := newStore(agentDockHome)
	servers, err := registry.load()
	if err != nil {
		return nil, err
	}
	envs := (*envstore.Store)(nil)
	if len(provided) > 0 {
		envs = provided[0]
	}
	if envs == nil {
		envs, err = envstore.New(agentDockHome)
		if err != nil {
			return nil, err
		}
	}
	states := make(map[string]*serverState, len(servers))
	for name := range servers {
		states[name] = &serverState{}
	}
	instance, err := revisionInstance()
	if err != nil {
		return nil, err
	}
	catalogContext, cancelCatalog := context.WithCancel(context.Background())
	manager := &Manager{catalogContext: catalogContext, cancelCatalog: cancelCatalog, store: registry, envs: envs, servers: servers, states: states, overridePath: overridePath(agentDockHome), runtimeOverrides: map[string]ConfigPatch{}, revisionInstance: instance, retired: map[*serverState]bool{}}
	for name, cfg := range manager.servers {
		manager.states[name] = manager.newCatalogState(cfg)
		cfg.revision = manager.nextRevisionLocked()
		cfg.overrideSource = "default"
		manager.servers[name] = cfg
	}
	if err = manager.syncRegistry(); err != nil {
		cancelCatalog()
		return nil, err
	}
	return manager, nil
}
