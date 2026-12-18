package stories

import (
	"fmt"
	"testing"

	"unwrapped/internal/gen"
	"unwrapped/internal/model"
)

// userWithPlays returns the counted events of one generated user near n plays.
func userWithPlays(b *testing.B, n int) []model.Event {
	b.Helper()
	d, err := gen.New(gen.Config{Seed: 9, Users: 2000, Plays: 2000 * 500, Artists: 50_000})
	if err != nil {
		b.Fatal(err)
	}
	rules := Wrapped2026()
	perUser := map[uint32][]model.Event{}
	for e := range d.Events() {
		if rules.CountsEvent(e) {
			perUser[e.User] = append(perUser[e.User], e)
		}
	}
	var best []model.Event
	for _, evs := range perUser {
		if best == nil || abs(len(evs)-n) < abs(len(best)-n) {
			best = evs
		}
	}
	return best
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func BenchmarkBuildReport(b *testing.B) {
	for _, n := range []int{100, 1000, 20000} {
		evs := userWithPlays(b, n)
		b.Run(fmt.Sprintf("plays=%d", len(evs)), func(b *testing.B) {
			scratch := make([]model.Event, len(evs))
			rules := Wrapped2026()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				// BuildReport reorders its input, so each run gets a fresh copy.
				copy(scratch, evs)
				BuildReport(1, scratch, rules)
			}
		})
	}
}
