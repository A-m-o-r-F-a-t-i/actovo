package activity

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const appendBatchWindow = 250 * time.Microsecond
const maxAppendBatch = 64

type appendRequest struct {
	ctx       context.Context
	event     Event
	done      chan appendResult
	mu        sync.Mutex
	cancelled bool
	committed bool
	ticket    *appendTicket
	enqueued  time.Time
}
type appendResult struct {
	event Event
	err   error
}
type preparedAppend struct {
	request *appendRequest
	event   Event
	data    []byte
	path    string
}

func (s *Store) Append(ctx context.Context, e Event) (Event, error) {
	reservation, err := s.ReserveAppend(ctx, 1)
	if err != nil {
		return Event{}, err
	}
	defer reservation.Close()
	return reservation.Append(ctx, e)
}

func (s *Store) enqueueAppend(ctx context.Context, e Event, ticket *appendTicket) (Event, error) {
	if err := ctx.Err(); err != nil {
		ticket.finish(Event{}, err)
		return Event{}, err
	}
	request := &appendRequest{ctx: ctx, event: e, done: make(chan appendResult, 1), ticket: ticket, enqueued: time.Now()}
	s.appendQueueMu.Lock()
	s.appendQueue = append(s.appendQueue, request)
	if !s.appendWorker {
		s.appendWorker = true
		go s.drainAppendQueue()
	}
	s.appendQueueMu.Unlock()
	select {
	case result := <-request.done:
		return result.event, result.err
	case <-ctx.Done():
		request.mu.Lock()
		if request.committed {
			request.mu.Unlock()
			result := <-request.done
			return result.event, result.err
		}
		request.cancelled = true
		request.event = Event{}
		request.mu.Unlock()
		s.removeQueued(request)
		ticket.finish(Event{}, ctx.Err())
		return Event{}, ctx.Err()
	}
}

// AppendBatch durably appends a small, already ordered lifecycle group with a
// single journal synchronization. The cross-process lock and projection update
// cover the whole group, so readers can never observe reordered sequence IDs.
func (s *Store) AppendBatch(ctx context.Context, events []Event) (written []Event, resultErr error) {
	if len(events) == 0 {
		return []Event{}, nil
	}
	if len(events) > maxAppendBatch {
		return nil, fmt.Errorf("activity append batch exceeds %d events", maxAppendBatch)
	}
	reservation, err := s.ReserveAppend(ctx, len(events))
	if err != nil {
		return nil, err
	}
	defer reservation.Close()
	requests := make([]*appendRequest, 0, len(events))
	defer func() {
		for index, request := range requests {
			var saved Event
			if index < len(written) {
				saved = written[index]
			}
			request.ticket.finish(saved, resultErr)
		}
	}()
	for _, event := range events {
		ticket, err := reservation.take()
		if err != nil {
			return nil, err
		}
		prepared, err := s.prepareAppend(ctx, event)
		if err != nil {
			ticket.finish(Event{}, err)
			return nil, err
		}
		requests = append(requests, &appendRequest{ctx: ctx, event: prepared, ticket: ticket, enqueued: time.Now()})
	}
	release, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		release()
		return nil, err
	}
	started := time.Now()
	results := s.appendBatchLocked(requests)
	s.measureAppend(requests, started)
	release()
	appended := make([]Event, len(requests))
	for index, request := range requests {
		result, ok := results[request]
		if !ok {
			result.err = errors.New("activity append batch did not produce a result")
		}
		appended[index] = result.event
		resultErr = errors.Join(resultErr, result.err)
	}
	return appended, resultErr
}

func (s *Store) prepareAppend(ctx context.Context, e Event) (Event, error) {
	if err := ctx.Err(); err != nil {
		return Event{}, err
	}
	if err := e.Binding.Validate(); err != nil {
		return Event{}, err
	}
	if !validKind(e.Kind) {
		return Event{}, errors.New("invalid activity kind")
	}
	if err := validateRawAppend(e); err != nil {
		return Event{}, err
	}
	e = s.redactor.Event(e)
	if err := validatePreparedAppend(e); err != nil {
		return Event{}, err
	}
	if len(e.ToolName) > 160 || len(e.SessionID) > 80 || len(e.Runtime) > 32 || len(e.Status) > 32 {
		return Event{}, errors.New("activity metadata is too long")
	}
	if err := ctx.Err(); err != nil {
		return Event{}, err
	}
	return e, nil
}

func (request *appendRequest) commit() error {
	request.mu.Lock()
	defer request.mu.Unlock()
	if request.cancelled {
		return request.ctx.Err()
	}
	if err := request.ctx.Err(); err != nil {
		request.cancelled = true
		return err
	}
	request.committed = true
	return nil
}

func appendBatchLockContext(requests []*appendRequest) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	var remaining atomic.Int32
	remaining.Store(int32(len(requests)))
	stops := make([]func() bool, 0, len(requests))
	for _, request := range requests {
		stop := context.AfterFunc(request.ctx, func() {
			if remaining.Add(-1) == 0 {
				cancel()
			}
		})
		stops = append(stops, stop)
	}
	cleanup := func() {
		cancel()
		for _, stop := range stops {
			stop()
		}
	}
	return ctx, cleanup
}

func (s *Store) drainAppendQueue() {
	for {
		time.Sleep(appendBatchWindow)
		s.appendQueueMu.Lock()
		if len(s.appendQueue) == 0 {
			s.appendWorker = false
			s.appendQueueMu.Unlock()
			return
		}
		count := min(len(s.appendQueue), maxAppendBatch)
		batch := append([]*appendRequest(nil), s.appendQueue[:count]...)
		clear(s.appendQueue[:count])
		s.appendQueue = s.appendQueue[count:]
		if len(s.appendQueue) == 0 {
			s.appendQueue = nil
		}
		s.appendQueueMu.Unlock()
		s.appendBatch(batch)
	}
}

func (s *Store) appendBatch(batch []*appendRequest) {
	results := make(map[*appendRequest]appendResult, len(batch))
	active := make([]*appendRequest, 0, len(batch))
	for _, request := range batch {
		if err := request.ctx.Err(); err != nil {
			results[request] = appendResult{err: err}
			continue
		}
		active = append(active, request)
	}
	if len(active) > 0 {
		lockCtx, cancel := appendBatchLockContext(active)
		release, err := s.lock(lockCtx)
		cancel()
		if err != nil {
			for _, request := range active {
				results[request] = appendResult{err: err}
			}
		} else {
			stillActive := active[:0]
			for _, request := range active {
				if err := request.commit(); err != nil {
					results[request] = appendResult{err: err}
					continue
				}
				stillActive = append(stillActive, request)
			}
			if len(stillActive) > 0 {
				started := time.Now()
				for request, result := range s.appendBatchLocked(stillActive) {
					results[request] = result
				}
				s.measureAppend(stillActive, started)
			}
			release()
		}
	}
	for _, request := range batch {
		result, ok := results[request]
		if !ok {
			result.err = errors.New("activity append batch did not produce a result")
		}
		request.ticket.finish(result.event, result.err)
		request.done <- result
	}
}

// appendBatchLocked allocates sequence numbers while the cross-process journal
// lock is held, then makes the journal itself the durable source of truth. A
// caller only receives a sequence after the containing segment has been synced.
// The optional sequence state may remain ahead after an older interrupted
// writer, so those already-reserved gaps are still never reused.
func (s *Store) appendBatchLocked(requests []*appendRequest) map[*appendRequest]appendResult {
	results := make(map[*appendRequest]appendResult, len(requests))
	failAll := func(err error) map[*appendRequest]appendResult {
		for _, request := range requests {
			results[request] = appendResult{err: err}
		}
		return results
	}
	files, err := s.segments()
	if err != nil {
		return failAll(err)
	}
	state, err := s.state(files)
	if err != nil {
		return failAll(err)
	}
	if uint64(len(requests)) > ^uint64(0)-state.Seq {
		return failAll(errors.New("activity sequence exhausted"))
	}
	currentPath := ""
	var currentSize int64
	if len(files) > 0 {
		currentPath = files[len(files)-1]
		if err = repairTail(currentPath); err != nil {
			return failAll(err)
		}
		info, statErr := os.Stat(currentPath)
		if statErr != nil {
			return failAll(statErr)
		}
		currentSize = info.Size()
	}
	prepared := make([]preparedAppend, 0, len(requests))
	for _, request := range requests {
		state.Seq++
		event := request.event
		event.SchemaVersion, event.Seq, event.CreatedAt = SchemaVersion, state.Seq, time.Now().UTC()
		var id [12]byte
		if _, err = rand.Read(id[:]); err != nil {
			return failAll(err)
		}
		event.EventID = "evt_" + hex.EncodeToString(id[:])
		data, marshalErr := json.Marshal(event)
		if marshalErr != nil {
			return failAll(marshalErr)
		}
		data = append(data, '\n')
		if len(data) > MaxEventBytes {
			return failAll(errors.New("activity event exceeds size limit"))
		}
		if currentPath == "" || currentSize+int64(len(data)) > s.options.SegmentBytes {
			currentPath = filepath.Join(s.root, fmt.Sprintf("%020d.jsonl", event.Seq))
			currentSize = 0
			files = append(files, currentPath)
		}
		prepared = append(prepared, preparedAppend{request: request, event: event, data: data, path: currentPath})
		currentSize += int64(len(data))
	}
	succeeded := make([]preparedAppend, 0, len(prepared))
	for start := 0; start < len(prepared); {
		end := start + 1
		for end < len(prepared) && prepared[end].path == prepared[start].path {
			end++
		}
		path := prepared[start].path
		if err = regularPath(path, false); err == nil {
			var block bytes.Buffer
			for _, item := range prepared[start:end] {
				_, _ = block.Write(item.data)
			}
			var file *os.File
			file, err = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if err == nil {
				written, writeErr := file.Write(block.Bytes())
				if writeErr == nil && written != block.Len() {
					writeErr = io.ErrShortWrite
				}
				syncErr := file.Sync()
				closeErr := file.Close()
				err = errors.Join(writeErr, syncErr, closeErr)
			}
		}
		if err != nil {
			for _, item := range prepared[start:] {
				results[item.request] = appendResult{err: err}
			}
			break
		}
		for _, item := range prepared[start:end] {
			s.projectAppendedLocked(item.event)
			results[item.request] = appendResult{event: item.event}
			succeeded = append(succeeded, item)
		}
		start = end
	}
	if len(succeeded) == 0 {
		return results
	}
	close(s.changed)
	s.changed = make(chan struct{})
	files, err = s.segments()
	if err == nil && len(files) > s.options.Segments {
		count := len(files) - s.options.Segments
		start, _ := segmentSequence(files[count])
		state.PrunedThrough = start - 1
		if err = s.saveState(state); err == nil {
			for _, old := range files[:count] {
				if removeErr := os.Remove(old); removeErr != nil {
					err = removeErr
					break
				}
			}
		}
	}
	if err != nil {
		for _, item := range succeeded {
			result := results[item.request]
			result.err = err
			results[item.request] = result
		}
	}
	return results
}
