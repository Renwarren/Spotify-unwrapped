package stories

import (
	"slices"
	"testing"
	"time"

	"unwrapped/internal/gen"
	"unwrapped/internal/model"
)

func eventSeq(events []model.Event) func(func(model.Event) bool) {
	return func(yield func(model.Event) bool) {
		for _, e := range events {
			if !yield(e) {
				return
			}
		}
	}
}

func ev(user uint32, when string, artist, track, ms uint32) model.Event {
	return model.Event{User: user, Time: uint32(at(when).Unix()), Artist: artist, Track: track, MsPlayed: ms}
}

// eligibleEvents is the least a user can play to qualify: 30 songs over 5 artists.
func eligibleEvents(user uint32) []model.Event {
	var evs []model.Event
	for i := range uint32(30) {
		evs = append(evs, ev(user, "2026-03-01 10:00", i%5, i, 60_000))
	}
	return evs
}

func TestV1EligibilityThresholds(t *testing.T) {
	oneArtistShort := eligibleEvents(1)
	for i := range oneArtistShort {
		oneArtistShort[i].Artist = uint32(i % 4)
	}
	skipped := eligibleEvents(1)
	skipped[0].MsPlayed = 29_999

	tests := map[string]struct {
		events []model.Event
		want   bool
	}{
		"exactly enough":    {eligibleEvents(1), true},
		"one song short":    {eligibleEvents(1)[1:], false},
		"one artist short":  {oneArtistShort, false},
		"skips don't count": {skipped, false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, ok := ComputeIDs(eventSeq(tc.events), Wrapped2026()).Reports[1]
			if ok != tc.want {
				t.Errorf("eligible = %v, want %v", ok, tc.want)
			}
		})
	}
}

func TestV1WindowBoundaries(t *testing.T) {
	evs := append(eligibleEvents(1),
		ev(1, "2025-12-31 23:59", 0, 100, 60_000),
		ev(1, "2026-01-01 00:00", 0, 101, 60_000),
		ev(1, "2026-11-15 23:59", 0, 102, 60_000),
		ev(1, "2026-11-16 00:00", 0, 103, 60_000),
	)
	res := ComputeIDs(eventSeq(evs), Wrapped2026())
	if res.Events != len(evs) || res.Counted != 32 {
		t.Errorf("events, counted = %d, %d; want %d, 32", res.Events, res.Counted, len(evs))
	}
}

func TestV1TiesKeepTheEarlierDayAndFirstEvent(t *testing.T) {
	evs := eligibleEvents(1)                                      // 30 minutes on March 1
	evs = append(evs, ev(1, "2026-02-01 08:00", 0, 0, 1_800_000)) // 30 minutes on Feb 1
	evs = append(evs, ev(1, "2026-02-01 08:00", 1, 1, 1_000))     // same instant, later in the input
	r := ComputeIDs(eventSeq(evs), Wrapped2026()).Reports[1]

	if want := at("2026-02-01 00:00"); !r.BiggestDay.Equal(want) {
		t.Errorf("biggest day = %v, want the earlier tie %v", r.BiggestDay, want)
	}
	if r.FirstSong.Track != 0 {
		t.Errorf("first song track = %d, want the first of the tied events", r.FirstSong.Track)
	}
}

// TestV1MatchesV0 holds the two versions to the same answers on generated data
// that has skips, cutoff-day plays and users on both sides of eligibility.
func TestV1MatchesV0(t *testing.T) {
	d, err := gen.New(gen.Config{Seed: 11, Users: 400, Plays: 120_000})
	if err != nil {
		t.Fatal(err)
	}
	rules := Wrapped2026()
	v0, err := Compute(d.Plays(), rules)
	if err != nil {
		t.Fatal(err)
	}
	v1 := ComputeIDs(d.Events(), rules)

	if v0.Plays != v1.Events || v0.Counted != v1.Counted || v0.Ineligible != v1.Ineligible {
		t.Fatalf("totals differ: v0 %+v, v1 %d/%d/%d", v0, v1.Events, v1.Counted, v1.Ineligible)
	}
	if len(v0.Reports) != len(v1.Reports) || len(v0.Reports) < 50 {
		t.Fatalf("%d v0 reports, %d v1 reports; want equal and at least 50", len(v0.Reports), len(v1.Reports))
	}

	w := d.World()
	for user, a := range v0.Reports {
		b := v1.Reports[user]
		if a.Ms != b.Ms || a.Songs != b.Songs || a.Artists != b.Artists {
			t.Fatalf("user %d: v0 %d/%d/%d, v1 %d/%d/%d", user, a.Ms, a.Songs, a.Artists, b.Ms, b.Songs, b.Artists)
		}
		if !a.BiggestDay.Equal(b.BiggestDay) || a.BiggestMs != b.BiggestMs {
			t.Fatalf("user %d: biggest day differs", user)
		}
		if a.FirstSong.Artist != w.ArtistName(b.FirstSong.Artist) || a.FirstSong.Track != w.TrackName(b.FirstSong.Track) ||
			!a.FirstSong.EndTime.Equal(time.Unix(int64(b.FirstSong.Time), 0).UTC()) {
			t.Fatalf("user %d: first song differs", user)
		}
		sameRanking(t, user, "songs", a.TopSongs, b.TopSongs, func(r RankedID) (string, string) {
			return w.ArtistName(r.Artist), w.TrackName(r.Track)
		})
		sameRanking(t, user, "artists", a.TopArtists, b.TopArtists, func(r RankedID) (string, string) {
			return w.ArtistName(r.Artist), ""
		})
	}
}

// sameRanking compares streams and minutes at every rank. Names are compared
// only where no neighbour ties, because v0 and v1 break exact ties differently.
func sameRanking(t *testing.T, user uint32, what string, a []Ranked, b []RankedID, names func(RankedID) (string, string)) {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("user %d top %s: %d vs %d entries", user, what, len(a), len(b))
	}
	tied := func(i int) bool {
		for _, j := range []int{i - 1, i + 1} {
			if j >= 0 && j < len(a) && a[j].Streams == a[i].Streams && a[j].Ms == a[i].Ms {
				return true
			}
		}
		return false
	}
	for i := range a {
		if a[i].Streams != b[i].Streams || a[i].Ms != b[i].Ms {
			t.Fatalf("user %d top %s #%d: v0 %d/%d, v1 %d/%d", user, what, i+1, a[i].Streams, a[i].Ms, b[i].Streams, b[i].Ms)
		}
		artist, track := names(b[i])
		if !tied(i) && (a[i].Artist != artist || a[i].Track != track) {
			t.Fatalf("user %d top %s #%d: v0 %q/%q, v1 %q/%q", user, what, i+1, a[i].Artist, a[i].Track, artist, track)
		}
	}
}

func TestTopIDsMatchesAFullSort(t *testing.T) {
	items := []RankedID{
		{Artist: 3, Track: 1, Streams: 2, Ms: 10},
		{Artist: 1, Track: 2, Streams: 5, Ms: 1},
		{Artist: 2, Track: 3, Streams: 2, Ms: 10}, // ties with the first on streams and minutes
		{Artist: 9, Track: 4, Streams: 2, Ms: 99},
		{Artist: 4, Track: 5, Streams: 1, Ms: 500},
	}
	got := topIDs(slices.Clone(items), 3)
	want := []RankedID{items[1], items[3], items[2]}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := topIDs(items, 10); len(got) != len(items) {
		t.Errorf("asking for more than exist returned %d of %d", len(got), len(items))
	}
	if got := topIDs(items, 0); len(got) != 0 {
		t.Errorf("asking for none returned %d", len(got))
	}
}
