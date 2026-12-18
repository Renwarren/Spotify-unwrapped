package stories

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"unwrapped/internal/model"
)

func at(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

func play(user uint32, when, artist, track string, ms int64) model.Play {
	return model.Play{User: user, EndTime: at(when), Artist: artist, Track: track, MsPlayed: ms}
}

// eligiblePlays is the least a user can play to qualify: 30 songs over 5 artists.
func eligiblePlays(user uint32) []model.Play {
	var plays []model.Play
	for i := range 30 {
		plays = append(plays, play(user, "2026-03-01 10:00", fmt.Sprintf("artist %d", i%5), fmt.Sprintf("song %d", i), 60_000))
	}
	return plays
}

func run(t *testing.T, plays []model.Play) Result {
	t.Helper()
	res, err := Compute(func(yield func(model.Play, error) bool) {
		for _, p := range plays {
			if !yield(p, nil) {
				return
			}
		}
	}, Wrapped2026())
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestEligibilityThresholds(t *testing.T) {
	tests := map[string]struct {
		plays []model.Play
		want  bool
	}{
		"exactly enough": {eligiblePlays(1), true},
		"one song short": {eligiblePlays(1)[1:], false},
		"one artist short": {func() []model.Play {
			ps := eligiblePlays(1)
			for i := range ps {
				ps[i].Artist = fmt.Sprintf("artist %d", i%4)
			}
			return ps
		}(), false},
		"skips do not count": {func() []model.Play {
			ps := eligiblePlays(1)
			ps[0].MsPlayed = 29_999
			return ps
		}(), false},
		"the same song twice is one song": {func() []model.Play {
			ps := eligiblePlays(1)
			ps[1].Track, ps[1].Artist = ps[0].Track, ps[0].Artist
			return ps
		}(), false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, eligible := run(t, tc.plays).Reports[1]
			if eligible != tc.want {
				t.Errorf("eligible = %v, want %v", eligible, tc.want)
			}
		})
	}
}

func TestWindowBoundaries(t *testing.T) {
	plays := eligiblePlays(1)
	extra := []model.Play{
		play(1, "2025-12-31 23:59", "a", "before", 60_000),
		play(1, "2026-01-01 00:00", "a", "first minute", 60_000),
		play(1, "2026-11-15 23:59", "a", "cutoff day", 60_000),
		play(1, "2026-11-16 00:00", "a", "after", 60_000),
	}
	res := run(t, append(plays, extra...))
	if got, want := res.Counted, len(plays)+2; got != want {
		t.Errorf("counted %d plays, want %d", got, want)
	}
	if res.Plays != len(plays)+4 {
		t.Errorf("read %d plays, want %d", res.Plays, len(plays)+4)
	}
}

func TestMinutesAndDistinctCounts(t *testing.T) {
	plays := append(eligiblePlays(1), play(1, "2026-03-02 10:00", "artist 0", "song 0", 120_000))
	r := run(t, plays).Reports[1]
	if r.Minutes() != 32 {
		t.Errorf("minutes = %v, want 32", r.Minutes())
	}
	if r.Songs != 30 || r.Artists != 5 {
		t.Errorf("songs, artists = %d, %d; want 30, 5", r.Songs, r.Artists)
	}
}

func TestTopListsAndTieBreaks(t *testing.T) {
	plays := eligiblePlays(1)
	plays = append(plays,
		play(1, "2026-04-01 10:00", "artist 3", "song 3", 60_000), // song 3: 2 streams
		play(1, "2026-04-01 10:05", "artist 3", "song 3", 60_000), // song 3: 3 streams
		play(1, "2026-04-01 10:10", "artist 2", "song 2", 90_000), // song 2: 2 streams, more minutes
	)
	r := run(t, plays).Reports[1]
	if len(r.TopSongs) != 5 {
		t.Fatalf("top songs = %d, want 5", len(r.TopSongs))
	}
	if r.TopSongs[0].Track != "song 3" || r.TopSongs[1].Track != "song 2" {
		t.Errorf("top songs start %q, %q; want song 3, song 2", r.TopSongs[0].Track, r.TopSongs[1].Track)
	}
	// Remaining songs tie on streams and minutes, so the name decides.
	if r.TopSongs[2].Track != "song 0" {
		t.Errorf("third song = %q, want song 0", r.TopSongs[2].Track)
	}
	if r.TopArtists[0].Artist != "artist 3" {
		t.Errorf("top artist = %q, want artist 3", r.TopArtists[0].Artist)
	}
}

func TestBiggestDayAndFirstSong(t *testing.T) {
	plays := eligiblePlays(1) // all on March 1
	plays = append(plays,
		play(1, "2026-02-10 08:00", "artist 0", "song 0", 60_000),
		play(1, "2026-07-04 12:00", "artist 0", "song 0", 1_200_000),
		play(1, "2026-07-04 13:00", "artist 0", "song 0", 1_200_000),
	)
	r := run(t, plays).Reports[1]
	if want := at("2026-07-04 00:00"); !r.BiggestDay.Equal(want) || r.BiggestMs != 2_400_000 {
		t.Errorf("biggest day = %v (%d ms), want %v (2400000 ms)", r.BiggestDay, r.BiggestMs, want)
	}
	if !r.FirstSong.EndTime.Equal(at("2026-02-10 08:00")) {
		t.Errorf("first song at %v, want 2026-02-10 08:00", r.FirstSong.EndTime)
	}
}

func TestUsersAreIndependent(t *testing.T) {
	plays := append(eligiblePlays(1), eligiblePlays(2)[:10]...)
	res := run(t, plays)
	if _, ok := res.Reports[1]; !ok {
		t.Error("user 1 should be eligible")
	}
	if _, ok := res.Reports[2]; ok || res.Ineligible != 1 {
		t.Errorf("user 2 should be the one ineligible user, got ineligible=%d", res.Ineligible)
	}
}

func TestComputePassesErrorsOn(t *testing.T) {
	_, err := Compute(func(yield func(model.Play, error) bool) {
		yield(model.Play{}, fmt.Errorf("broken input"))
	}, Wrapped2026())
	if err == nil {
		t.Error("expected the input error")
	}
}

func TestTopLeavesFewerThanNAlone(t *testing.T) {
	got := top([]Ranked{{Artist: "b"}, {Artist: "a"}}, 5)
	if !slices.Equal(got, []Ranked{{Artist: "a"}, {Artist: "b"}}) {
		t.Errorf("got %+v", got)
	}
}
