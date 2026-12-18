package counter

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

func counters() map[string]Counter {
	return map[string]Counter{"atomic": &Atomic{}, "sharded": NewSharded(16)}
}

func TestEveryAddIsCounted(t *testing.T) {
	for name, c := range counters() {
		var wg sync.WaitGroup
		for g := range 24 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 50_000 {
					c.Add(1, g)
				}
			}()
		}
		wg.Wait()
		if got := c.Total(); got != 24*50_000 {
			t.Errorf("%s: total %d, want %d", name, got, 24*50_000)
		}
	}
}

func TestShardsSitOnSeparateCacheLines(t *testing.T) {
	if size := unsafe.Sizeof(shard{}); size != cacheLine {
		t.Errorf("a shard is %d bytes, want one cache line of %d", size, cacheLine)
	}
}

func TestNegativeKeysStillPickAShard(t *testing.T) {
	c := NewSharded(4)
	c.Add(5, -3)
	if c.Total() != 5 {
		t.Errorf("total %d, want 5", c.Total())
	}
}

func TestCachedLagsUntilRefreshed(t *testing.T) {
	src := NewSharded(4)
	view := NewCached(src)
	src.Add(100, 0)
	if view.Value() != 0 {
		t.Errorf("shown %d before any refresh, want 0", view.Value())
	}
	src.Add(50, 1)
	if got := view.Refresh(); got != 150 || view.Value() != 150 {
		t.Errorf("after refresh: returned %d, shown %d, want 150", got, view.Value())
	}
	src.Add(7, 2)
	if view.Value() != 150 {
		t.Errorf("the shown value moved to %d without a refresh", view.Value())
	}
}

func TestRefreshEveryCatchesUpAndStops(t *testing.T) {
	src := NewSharded(4)
	view := NewCached(src)
	stop := view.RefreshEvery(5 * time.Millisecond)
	src.Add(42, 0)
	deadline := time.Now().Add(2 * time.Second)
	for view.Value() != 42 {
		if time.Now().After(deadline) {
			stop()
			t.Fatal("the cached value never caught up")
		}
		time.Sleep(time.Millisecond)
	}
	stop()
	src.Add(1, 0)
	time.Sleep(30 * time.Millisecond)
	if view.Value() != 42 {
		t.Errorf("shown %d after stop, want it frozen at 42", view.Value())
	}
}

func TestShownTotalNeverGoesBackwards(t *testing.T) {
	src := NewSharded(8)
	view := NewCached(src)
	stop := view.RefreshEvery(time.Millisecond)
	defer stop()

	var writers sync.WaitGroup
	var done atomic.Bool
	for g := range 4 {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for !done.Load() {
				src.Add(1, g)
			}
		}()
	}
	var last int64
	for range 2000 {
		v := view.Value()
		if v < last {
			t.Fatalf("shown total fell from %d to %d", last, v)
		}
		last = v
		time.Sleep(10 * time.Microsecond)
	}
	done.Store(true)
	writers.Wait()
}

// Run with: go test -bench . ./internal/counter
func BenchmarkAdd(b *testing.B) {
	for _, parallelism := range []int{1, 4} { // goroutines per CPU
		for name, c := range map[string]Counter{"atomic": &Atomic{}, "sharded-64": NewSharded(64)} {
			b.Run(fmt.Sprintf("%s/goroutines-per-cpu=%d", name, parallelism), func(b *testing.B) {
				b.SetParallelism(parallelism)
				var ticket atomic.Int64
				b.RunParallel(func(pb *testing.PB) {
					key := int(ticket.Add(1))
					for pb.Next() {
						c.Add(1, key)
					}
				})
			})
		}
	}
}

// BenchmarkRead measures a read while eight goroutines keep writing, which is
// what a screen showing the counter meets on launch day.
func BenchmarkRead(b *testing.B) {
	for _, name := range []string{"sum of shards", "cached"} {
		b.Run(name, func(b *testing.B) {
			src := NewSharded(64)
			view := NewCached(src)
			view.Refresh()
			var done atomic.Bool
			var wg sync.WaitGroup
			for g := range 8 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for !done.Load() {
						src.Add(1, g)
					}
				}()
			}
			b.ResetTimer()
			var sink int64
			for range b.N {
				if name == "cached" {
					sink += view.Value()
				} else {
					sink += src.Total()
				}
			}
			b.StopTimer()
			done.Store(true)
			wg.Wait()
			_ = sink
		})
	}
}
