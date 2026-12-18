package pipeline

import (
	"sync"

	"unwrapped/internal/model"
	"unwrapped/internal/par"
	"unwrapped/internal/stories"
)

const shardCount = 256

type shard struct {
	mu     sync.Mutex
	byUser map[uint32][]model.Event
}

// ShardedMaps splits the shared map into shardCount maps with one lock each, so
// aggregators only collide when two events hash to the same shard.
func ShardedMaps(sources []Source, rules stories.Rules, workers int) stories.ResultID {
	shards := make([]shard, shardCount)
	for i := range shards {
		shards[i].byUser = make(map[uint32][]model.Event)
	}

	batches := make(chan []model.Event, channelDepth)
	var aggregators sync.WaitGroup
	for range workers {
		aggregators.Add(1)
		go func() {
			defer aggregators.Done()
			for batch := range batches {
				for _, e := range batch {
					s := &shards[shardOf(e.User)]
					s.mu.Lock()
					s.byUser[e.User] = append(s.byUser[e.User], e)
					s.mu.Unlock()
				}
			}
		}()
	}

	c := runSources(sources, rules, batches)
	close(batches)
	aggregators.Wait()

	var users []userEvents
	for i := range shards {
		for user, evs := range shards[i].byUser {
			users = append(users, userEvents{user, evs})
		}
	}
	reports, ineligible := buildReports(users, rules, workers)
	return result(c, reports, ineligible)
}

func shardOf(user uint32) uint32 { return par.Mix(user) % shardCount }
