package pipeline

import (
	"sync"

	"unwrapped/internal/model"
	"unwrapped/internal/stories"
)

// SharedMap is the simplest parallel design: every aggregator appends to one
// map behind one mutex. The lock is taken per event, so it serialises the
// stage and shows why adding cores does not help.
func SharedMap(sources []Source, rules stories.Rules, workers int) stories.ResultID {
	var mu sync.Mutex
	byUser := make(map[uint32][]model.Event)

	batches := make(chan []model.Event, channelDepth)
	var aggregators sync.WaitGroup
	for range workers {
		aggregators.Add(1)
		go func() {
			defer aggregators.Done()
			for batch := range batches {
				for _, e := range batch {
					mu.Lock()
					byUser[e.User] = append(byUser[e.User], e)
					mu.Unlock()
				}
			}
		}()
	}

	c := runSources(sources, rules, batches)
	close(batches)
	aggregators.Wait()

	users := make([]userEvents, 0, len(byUser))
	for user, evs := range byUser {
		users = append(users, userEvents{user, evs})
	}
	reports, ineligible := buildReports(users, rules, workers)
	return result(c, reports, ineligible)
}
