package pipeline

import (
	"sync"

	"unwrapped/internal/model"
	"unwrapped/internal/par"
	"unwrapped/internal/stories"
)

// PartitionByUser gives every user to one owner, chosen by user ID. Producers
// route each event to its owner over a bounded channel, so owners keep private
// maps and never take a lock. The routing is the shuffle: it costs a channel
// send per batch but removes all contention.
func PartitionByUser(sources []Source, rules stories.Rules, workers int) stories.ResultID {
	inboxes := make([]chan []model.Event, workers)
	for i := range inboxes {
		inboxes[i] = make(chan []model.Event, channelDepth)
	}

	type partial struct {
		reports    map[uint32]stories.ReportID
		ineligible int
	}
	partials := make([]partial, workers)
	var owners sync.WaitGroup
	for i := range workers {
		owners.Add(1)
		go func() {
			defer owners.Done()
			byUser := make(map[uint32][]model.Event)
			for batch := range inboxes[i] {
				for _, e := range batch {
					byUser[e.User] = append(byUser[e.User], e)
				}
			}
			users := make([]userEvents, 0, len(byUser))
			for user, evs := range byUser {
				users = append(users, userEvents{user, evs})
			}
			// One owner's users are built by that owner alone, in parallel with the others.
			reports, ineligible := buildReports(users, rules, 1)
			partials[i] = partial{reports, ineligible}
		}()
	}

	var (
		producers sync.WaitGroup
		mu        sync.Mutex
		total     counts
	)
	for _, src := range sources {
		producers.Add(1)
		go func() {
			defer producers.Done()
			routes := make([]batcher, workers)
			for i := range routes {
				routes[i].send = func(batch []model.Event) { inboxes[i] <- batch }
			}
			c := scan(src, rules, func(e model.Event) {
				routes[par.Mix(e.User)%uint32(workers)].add(e)
			})
			for i := range routes {
				routes[i].flush()
			}
			mu.Lock()
			total = total.add(c)
			mu.Unlock()
		}()
	}
	producers.Wait()
	for _, inbox := range inboxes {
		close(inbox)
	}
	owners.Wait()

	reports := make(map[uint32]stories.ReportID)
	ineligible := 0
	for _, p := range partials {
		for user, r := range p.reports {
			reports[user] = r
		}
		ineligible += p.ineligible
	}
	return result(total, reports, ineligible)
}
