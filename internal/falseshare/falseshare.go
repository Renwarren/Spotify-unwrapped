// Package falseshare demonstrates false sharing: goroutines that update
// different counters still slow each other down if the counters sit on the same
// cache line, because the line bounces between cores.
package falseshare

import (
	"sync"
	"sync/atomic"
)

// cacheLine is 64 bytes on the x86 CPUs this was measured on. Some ARM chips use 128.
const cacheLine = 64

type paddedCounter struct {
	n atomic.Int64
	_ [cacheLine - 8]byte
}

// CountAdjacent has each worker increment its own counter, with the counters
// packed next to each other in one slice.
func CountAdjacent(workers, increments int) int64 {
	counters := make([]atomic.Int64, workers)
	run(workers, increments, func(i int) *atomic.Int64 { return &counters[i] })
	return sum(counters, func(c *atomic.Int64) int64 { return c.Load() })
}

// CountPadded is the same work with each counter on its own cache line.
func CountPadded(workers, increments int) int64 {
	counters := make([]paddedCounter, workers)
	run(workers, increments, func(i int) *atomic.Int64 { return &counters[i].n })
	return sum(counters, func(c *paddedCounter) int64 { return c.n.Load() })
}

// run uses atomic adds so the compiler cannot keep a counter in a register,
// which would hide the memory traffic being measured.
func run(workers, increments int, counter func(i int) *atomic.Int64) {
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		c := counter(i)
		go func() {
			defer wg.Done()
			for range increments {
				c.Add(1)
			}
		}()
	}
	wg.Wait()
}

func sum[T any](counters []T, load func(*T) int64) int64 {
	var total int64
	for i := range counters {
		total += load(&counters[i])
	}
	return total
}
