// Package par holds the small helpers the parallel stages share.
package par

import "sync"

// Each runs fn(0) to fn(n-1) in separate goroutines and waits for all of them.
func Each(n int, fn func(i int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(i)
		}()
	}
	wg.Wait()
}

// Mix scrambles an ID before it picks a shard or an owner. Real IDs are not
// sequential, and sequential ones would otherwise land on neighbouring workers
// in lockstep, which for striped sources would also hide the shuffle.
func Mix(id uint32) uint32 { return (id * 0x9e3779b1) >> 8 }
