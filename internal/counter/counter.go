// Package counter holds the designs for a counter that millions of requests
// bump and millions of screens read: one shared atomic, shards on separate
// cache lines, and a cached total that readers can load for free.
package counter

import (
	"sync/atomic"
	"time"
)

// Counter is a counter that many goroutines add to. The key says which part of
// the counter to touch, so callers pass something that differs per goroutine.
type Counter interface {
	Add(n int64, key int)
	Total() int64
}

// Atomic is one shared value. Every add from every core hits the same cache
// line, so cores take turns.
type Atomic struct{ n atomic.Int64 }

func (c *Atomic) Add(n int64, _ int) { c.n.Add(n) }
func (c *Atomic) Total() int64       { return c.n.Load() }

// cacheLine is 64 bytes on the x86 CPUs this was measured on. Some ARM chips use 128.
const cacheLine = 64

type shard struct {
	n atomic.Int64
	_ [cacheLine - 8]byte // keeps neighbouring shards off this one's cache line
}

// Sharded spreads adds over several counters, so cores working on different
// shards do not disturb each other. Reading the total sums every shard, which
// is the cost of the cheap writes.
type Sharded struct{ shards []shard }

func NewSharded(shards int) *Sharded { return &Sharded{shards: make([]shard, shards)} }

func (c *Sharded) Add(n int64, key int) { c.shards[uint(key)%uint(len(c.shards))].n.Add(n) }

// Total is not an instant in time: adds that land while it sums may or may not
// be counted. Each shard only grows, so the total never goes backwards between
// two calls made one after the other.
func (c *Sharded) Total() int64 {
	var total int64
	for i := range c.shards {
		total += c.shards[i].n.Load()
	}
	return total
}

// Cached shows a snapshot of another counter. Readers load one number, however
// many shards there are and however often they read; the price is that the
// number is up to one refresh interval old.
type Cached struct {
	source Counter
	shown  atomic.Int64
}

func NewCached(source Counter) *Cached { return &Cached{source: source} }

// Refresh takes a new snapshot. Call it from one goroutine only: two racing
// refreshes could publish an older total after a newer one.
func (c *Cached) Refresh() int64 {
	v := c.source.Total()
	c.shown.Store(v)
	return v
}

func (c *Cached) Value() int64 { return c.shown.Load() }

// RefreshEvery refreshes on a timer until the returned function is called.
func (c *Cached) RefreshEvery(interval time.Duration) (stop func()) {
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				c.Refresh()
			case <-done:
				return
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}
