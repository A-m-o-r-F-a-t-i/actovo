package activity

import (
	"runtime"
	"sync"
)

const projectionDecodeBatch = 256

type projectionBatch struct {
	data    []byte
	offsets [projectionDecodeBatch + 1]int
	events  [projectionDecodeBatch]Event
	valid   [projectionDecodeBatch]bool
	count   int
	decoded sync.WaitGroup
}

func (batch *projectionBatch) decode(workers int) {
	workers = min(workers, batch.count)
	for worker := range workers {
		start := worker * batch.count / workers
		end := (worker + 1) * batch.count / workers
		batch.decoded.Go(func() {
			for index := start; index < end; index++ {
				batch.events[index] = Event{}
				batch.valid[index] = decodeJournalEvent(batch.data[batch.offsets[index]:batch.offsets[index+1]], &batch.events[index])
			}
		})
	}
}

func (batch *projectionBatch) apply(visit func(Event) bool, damaged *bool) bool {
	batch.decoded.Wait()
	for index := range batch.count {
		if !batch.valid[index] {
			if damaged != nil {
				*damaged = true
			}
		} else if !visit(batch.events[index]) {
			return false
		}
	}
	return true
}

// Decode the next batch while the previous batch is applied in journal order.
func scanProjectionEvents(path string, visit func(Event) bool, damaged *bool) error {
	workers := min(4, runtime.GOMAXPROCS(0))
	if workers <= 1 {
		return scanEvents(path, visit, damaged)
	}
	var batches [2]projectionBatch
	current := &batches[0]
	var pending *projectionBatch
	submit := func() bool {
		current.decode(workers)
		previous := pending
		pending = current
		if previous == nil {
			current = &batches[1]
			return true
		}
		keepGoing := previous.apply(visit, damaged)
		previous.data = previous.data[:0]
		previous.count = 0
		current = previous
		return keepGoing
	}
	stopped := false
	err := scanEventLines(path, func(line []byte) bool {
		current.data = append(current.data, line...)
		current.count++
		current.offsets[current.count] = len(current.data)
		if current.count < projectionDecodeBatch {
			return true
		}
		stopped = !submit()
		return !stopped
	}, damaged)
	if err == nil && !stopped && current.count > 0 {
		stopped = !submit()
	}
	if pending != nil {
		if stopped {
			pending.decoded.Wait()
		} else {
			pending.apply(visit, damaged)
		}
	}
	return err
}
