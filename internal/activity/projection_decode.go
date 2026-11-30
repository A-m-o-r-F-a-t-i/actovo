package activity

import (
	"runtime"
	"sync"
)

const projectionDecodeBatch = 256

// Decode journal records concurrently, then apply the decoded events in file order.
func scanProjectionEvents(path string, visit func(Event) bool, damaged *bool) error {
	workers := min(4, runtime.GOMAXPROCS(0))
	if workers <= 1 {
		return scanEvents(path, visit, damaged)
	}
	var data []byte
	offsets := make([]int, 1, projectionDecodeBatch+1)
	events := make([]Event, projectionDecodeBatch)
	valid := make([]bool, projectionDecodeBatch)
	process := func() bool {
		count := len(offsets) - 1
		var group sync.WaitGroup
		for worker := range min(workers, count) {
			group.Go(func() {
				for index := worker; index < count; index += workers {
					events[index] = Event{}
					valid[index] = decodeJournalEvent(data[offsets[index]:offsets[index+1]], &events[index])
				}
			})
		}
		group.Wait()
		for index := range count {
			if !valid[index] {
				if damaged != nil {
					*damaged = true
				}
			} else if !visit(events[index]) {
				return false
			}
		}
		data = data[:0]
		offsets = offsets[:1]
		return true
	}
	stopping := false
	err := scanEventLines(path, func(line []byte) bool {
		data = append(data, line...)
		offsets = append(offsets, len(data))
		if len(offsets)-1 < projectionDecodeBatch {
			return true
		}
		stopping = !process()
		return !stopping
	}, damaged)
	if err == nil && !stopping && len(offsets) > 1 {
		process()
	}
	return err
}
