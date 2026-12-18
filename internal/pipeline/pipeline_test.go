package pipeline

import (
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"unwrapped/internal/gen"
	"unwrapped/internal/model"
	"unwrapped/internal/stories"
)

type design struct {
	name string
	run  func([]Source, stories.Rules, int) stories.ResultID
}

var designs = []design{
	{"shared map", SharedMap},
	{"sharded maps", ShardedMaps},
	{"partition by user", PartitionByUser},
}

func stripes(d *gen.Dataset, n int) []Source {
	sources := make([]Source, n)
	for i := range sources {
		sources[i] = d.EventsStripe(i, n)
	}
	return sources
}

// withoutFirstEvent keeps FirstSong's time only: when a user has two plays in
// the same second, which one is "first" depends on arrival order.
func withoutFirstEvent(r stories.ReportID) stories.ReportID {
	r.FirstSong = model.Event{Time: r.FirstSong.Time}
	return r
}

func TestDesignsMatchTheSingleThreadedVersion(t *testing.T) {
	d, err := gen.New(gen.Config{Seed: 21, Users: 600, Plays: 200_000})
	if err != nil {
		t.Fatal(err)
	}
	rules := stories.Wrapped2026()
	want := stories.ComputeIDs(d.Events(), rules)
	if len(want.Reports) < 50 {
		t.Fatalf("only %d eligible users: the comparison would prove little", len(want.Reports))
	}

	for _, dsn := range designs {
		for _, workers := range []int{1, 3, 8} {
			t.Run(dsn.name, func(t *testing.T) {
				got := dsn.run(stripes(d, workers), rules, workers)
				if got.Events != want.Events || got.Counted != want.Counted || got.Ineligible != want.Ineligible {
					t.Fatalf("%d workers: totals %d/%d/%d, want %d/%d/%d", workers,
						got.Events, got.Counted, got.Ineligible, want.Events, want.Counted, want.Ineligible)
				}
				if len(got.Reports) != len(want.Reports) {
					t.Fatalf("%d workers: %d reports, want %d", workers, len(got.Reports), len(want.Reports))
				}
				for user, w := range want.Reports {
					if !reflect.DeepEqual(withoutFirstEvent(got.Reports[user]), withoutFirstEvent(w)) {
						t.Fatalf("%d workers, user %d: report differs", workers, user)
					}
				}
			})
		}
	}
}

func TestMoreSourcesThanWorkersAndTheReverse(t *testing.T) {
	d, err := gen.New(gen.Config{Seed: 4, Users: 200, Plays: 60_000})
	if err != nil {
		t.Fatal(err)
	}
	rules := stories.Wrapped2026()
	want := stories.ComputeIDs(d.Events(), rules)
	for _, dsn := range designs {
		for _, shape := range [][2]int{{1, 5}, {5, 1}} {
			got := dsn.run(stripes(d, shape[0]), rules, shape[1])
			if got.Counted != want.Counted || len(got.Reports) != len(want.Reports) {
				t.Errorf("%s with %d sources and %d workers disagrees with the baseline", dsn.name, shape[0], shape[1])
			}
		}
	}
}

// A consumer that stops reading must stall the producer after a few batches,
// not let it run through the whole source.
func TestSlowConsumerStallsProducers(t *testing.T) {
	var yielded atomic.Int64
	counted := model.Event{Time: uint32(stories.Wrapped2026().Start.Unix()) + 1, MsPlayed: 60_000}
	src := Source(func(yield func(model.Event) bool) {
		for range 50 * batchSize {
			yielded.Add(1)
			if !yield(counted) {
				return
			}
		}
	})

	out := make(chan []model.Event, 1)
	done := make(chan struct{})
	go func() {
		runSources([]Source{src}, stories.Wrapped2026(), out)
		close(done)
	}()

	// Wait for the producer to stop making progress.
	for last := int64(-1); last != yielded.Load(); {
		last = yielded.Load()
		time.Sleep(30 * time.Millisecond)
	}
	// One batch waiting in the channel, one blocked in send, one being filled.
	if got, limit := yielded.Load(), int64(3*batchSize); got > limit {
		t.Errorf("producer read %d events with nobody consuming, want at most %d", got, limit)
	}

	go func() {
		for range out {
		}
	}()
	<-done
	close(out)
}
