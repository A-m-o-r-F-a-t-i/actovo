package activity

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
)

const defaultSegmentBytes = 8 << 20
const defaultSegments = 8

type Options struct {
	SegmentBytes int64
	Segments     int
	AppendEvents int
	AppendBytes  int64
}
type Store struct {
	projection       *callProjection
	root             string
	options          Options
	mu               resourceMutex
	payloadMu        resourceMutex
	appendQueueMu    sync.Mutex
	appendQueue      []*appendRequest
	appendWorker     bool
	appendBudget     appendBudget
	changed          chan struct{}
	redactor         Redactor
	payloadDirectory os.FileInfo
}

func New(root string, options Options, secrets ...string) (*Store, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("activity root is required")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(abs, 0700); err != nil {
		return nil, err
	}
	if err = regularPath(abs, true); err != nil {
		return nil, err
	}
	if options.SegmentBytes <= 0 {
		options.SegmentBytes = defaultSegmentBytes
	}
	if options.Segments <= 0 {
		options.Segments = defaultSegments
	}
	if options.Segments > 64 {
		return nil, errors.New("activity segment count exceeds 64")
	}
	if options.AppendEvents == 0 {
		options.AppendEvents = 256
	}
	if options.AppendBytes == 0 {
		options.AppendBytes = 8 << 20
	}
	if options.AppendEvents < 1 || options.AppendEvents > 4096 || options.AppendBytes < MaxEventBytes || options.AppendBytes > 128<<20 {
		return nil, errors.New("invalid activity append capacity")
	}
	store := &Store{root: abs, options: options, changed: make(chan struct{}), redactor: NewRedactor(secrets...)}
	store.appendBudget.stats = AppendStatistics{EventLimit: options.AppendEvents, ByteLimit: options.AppendBytes}
	return store, nil
}

func (s *Store) Changed() <-chan struct{} { s.mu.Lock(); defer s.mu.Unlock(); return s.changed }

func (s *Store) lock(ctx context.Context) (func(), error) {
	return s.lockResource(ctx, &s.mu, ".activity.lock")
}

func (s *Store) lockPayload(ctx context.Context) (func(), error) {
	return s.lockResource(ctx, &s.payloadMu, ".payload.lock")
}

func (s *Store) lockResource(ctx context.Context, mutex *resourceMutex, name string) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := mutex.LockContext(ctx); err != nil {
		return nil, err
	}
	release, err := filelock.Acquire(ctx, filepath.Join(s.root, name))
	if err != nil {
		mutex.Unlock()
		return nil, err
	}
	return func() { release(); mutex.Unlock() }, nil
}
