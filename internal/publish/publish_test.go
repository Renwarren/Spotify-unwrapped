package publish

import (
	"context"
	"encoding/json/v2"
	"errors"
	"sync/atomic"
	"testing"

	"unwrapped/internal/gen"
	"unwrapped/internal/store"
	"unwrapped/internal/stories"
)

func built(t *testing.T) (Reports, *gen.Dataset) {
	t.Helper()
	d, err := gen.New(gen.Config{Seed: 3, Users: 3000, Plays: 600_000, Artists: 15_000})
	if err != nil {
		t.Fatal(err)
	}
	reports, err := Build(d, stories.Wrapped2026(), 1)
	if err != nil {
		t.Fatal(err)
	}
	return reports, d
}

func TestEveryEligibleUserGetsTheCoreStories(t *testing.T) {
	reports, d := built(t)
	if len(reports) < 300 {
		t.Fatalf("only %d reports", len(reports))
	}
	res := stories.ComputeIDs(d.Events(), stories.Wrapped2026())
	if len(reports) != len(res.Reports) {
		t.Fatalf("%d reports for %d eligible users", len(reports), len(res.Reports))
	}

	twins := 0
	for user, bodies := range reports {
		for _, name := range []store.Story{store.Summary, store.TopArtists, store.TopSongs, store.TopGenres} {
			var anything any
			if err := json.Unmarshal(bodies[name], &anything); err != nil {
				t.Fatalf("user %d, story %s: %v", user, name, err)
			}
		}
		if _, ok := bodies[store.Twin]; ok {
			twins++
		}
	}
	if twins < len(reports)/3 {
		t.Errorf("only %d of %d users have a twin story", twins, len(reports))
	}
}

func TestSummaryAndTopListsAgreeWithTheReport(t *testing.T) {
	reports, d := built(t)
	res := stories.ComputeIDs(d.Events(), stories.Wrapped2026())
	world := d.World()

	for _, user := range reports.Users()[:50] {
		r := res.Reports[user]
		var s summary
		if err := json.Unmarshal(reports[user][store.Summary], &s); err != nil {
			t.Fatal(err)
		}
		if want := float64(r.Ms) / 60_000; s.Minutes != want || s.Songs != r.Songs || s.Artists != r.Artists {
			t.Errorf("user %d: summary %+v does not match the report", user, s)
		}
		var artists []topArtist
		if err := json.Unmarshal(reports[user][store.TopArtists], &artists); err != nil {
			t.Fatal(err)
		}
		if len(artists) != len(r.TopArtists) || artists[0].Artist != world.ArtistName(r.TopArtists[0].Artist) {
			t.Errorf("user %d: top artists differ", user)
		}
		for _, a := range artists {
			if a.FanRank < 1 || a.FanRank > a.Listeners || a.TopPercent <= 0 || a.TopPercent > 100 {
				t.Errorf("user %d: implausible fan standing %+v", user, a)
			}
		}
	}
}

func TestWritePublishesEveryUserAndReadsBack(t *testing.T) {
	reports, _ := built(t)
	s := store.NewMem()
	stats, err := Write(context.Background(), s, reports, 1, 8)
	if err != nil || stats.Users != len(reports) {
		t.Fatalf("%+v, %v", stats, err)
	}
	for _, user := range reports.Users()[:100] {
		got, err := s.Get(context.Background(), user)
		if err != nil || got.Version != 1 || len(got.Stories) != len(reports[user]) {
			t.Fatalf("user %d: %+v, %v", user, got, err)
		}
	}
}

// failAfter lets a number of writes through and then fails every one.
type failAfter struct {
	store.Store
	left atomic.Int64
}

func (f *failAfter) PutStories(ctx context.Context, user uint32, v int, st map[store.Story][]byte) error {
	if f.left.Add(-1) < 0 {
		return errors.New("store is down")
	}
	return f.Store.PutStories(ctx, user, v, st)
}

func TestWriteStopsAtTheFirstError(t *testing.T) {
	reports, _ := built(t)
	inner := store.NewMem()
	f := &failAfter{Store: inner}
	f.left.Store(20)
	if _, err := Write(context.Background(), f, reports, 1, 4); err == nil {
		t.Fatal("expected an error")
	}

	published := 0
	for _, user := range reports.Users() {
		if _, err := inner.Get(context.Background(), user); err == nil {
			published++
		}
	}
	if published == 0 || published > 20+4 {
		t.Errorf("%d users were published, want a few (the 20 that succeeded, give or take the writers in flight)", published)
	}
}
