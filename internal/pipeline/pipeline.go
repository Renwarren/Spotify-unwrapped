// Package pipeline holds the parallel designs for the Wrapped stories. All of
// them read events from several sources through bounded channels and share the
// per-user aggregation in stories.BuildReport, so they differ only in how
// events reach the users' slices.
package pipeline

import (
	"iter"
	"sync"
	"sync/atomic"

	"unwrapped/internal/model"
	"unwrapped/internal/stories"
)

// Source is one independent stream of events, such as one file or one stripe
// of generated users.
type Source = iter.Seq[model.Event]

const (
	batchSize = 4096 // one channel send per batch, not per event
	// A small buffer is the point: a slow stage fills it and stalls its
	// producers, instead of letting batches pile up in memory.
	channelDepth = 4
)

type counts struct{ events, counted int }

func (c counts) add(o counts) counts {
	return counts{c.events + o.events, c.counted + o.counted}
}

// batcher groups counted events so channel traffic is per batch.
type batcher struct {
	buf  []model.Event
	send func([]model.Event)
}

func (b *batcher) add(e model.Event) {
	if b.buf == nil {
		b.buf = make([]model.Event, 0, batchSize)
	}
	b.buf = append(b.buf, e)
	if len(b.buf) == batchSize {
		b.send(b.buf)
		b.buf = nil
	}
}

func (b *batcher) flush() {
	if len(b.buf) > 0 {
		b.send(b.buf)
		b.buf = nil
	}
}

// scan reads one source, keeps the events that count, and tallies both.
func scan(src Source, rules stories.Rules, add func(model.Event)) counts {
	var c counts
	for e := range src {
		c.events++
		if rules.CountsEvent(e) {
			c.counted++
			add(e)
		}
	}
	return c
}

// runSources scans every source in its own goroutine and sends counted events
// to out in batches. It returns once all sources are drained; closing out is
// left to the caller, who may have more to send.
func runSources(sources []Source, rules stories.Rules, out chan<- []model.Event) counts {
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		total counts
	)
	for _, src := range sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := batcher{send: func(batch []model.Event) { out <- batch }}
			c := scan(src, rules, b.add)
			b.flush()
			mu.Lock()
			total = total.add(c)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return total
}

type userEvents struct {
	user uint32
	evs  []model.Event
}

// buildReports turns each user's events into a report, spread over workers.
func buildReports(users []userEvents, rules stories.Rules, workers int) (map[uint32]stories.ReportID, int) {
	const chunk = 64 // users per claim: small enough to balance heavy users
	var (
		next atomic.Int64
		wg   sync.WaitGroup
		mu   sync.Mutex
	)
	reports := make(map[uint32]stories.ReportID)
	ineligible := 0
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			local := make(map[uint32]stories.ReportID)
			skipped := 0
			for {
				end := int(next.Add(chunk))
				start := end - chunk
				if start >= len(users) {
					break
				}
				for _, u := range users[start:min(end, len(users))] {
					if r, ok := stories.BuildReport(u.user, u.evs, rules); ok {
						local[u.user] = r
					} else {
						skipped++
					}
				}
			}
			mu.Lock()
			defer mu.Unlock()
			for user, r := range local {
				reports[user] = r
			}
			ineligible += skipped
		}()
	}
	wg.Wait()
	return reports, ineligible
}

func result(c counts, reports map[uint32]stories.ReportID, ineligible int) stories.ResultID {
	return stories.ResultID{Reports: reports, Ineligible: ineligible, Events: c.events, Counted: c.counted}
}

// mix scrambles a user ID before it picks a shard or an owner. Real IDs are not
// sequential, and sequential ones would otherwise map to neighbours in lockstep,
// which for striped sources would also keep every event on its producer's own
// owner and hide the shuffle.
func mix(user uint32) uint32 { return (user * 0x9e3779b1) >> 8 }
