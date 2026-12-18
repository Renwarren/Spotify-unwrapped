package fans

import (
	"slices"
	"testing"

	"unwrapped/internal/gen"
	"unwrapped/internal/stories"
)

func designs(entries []Entry, workers int) map[string]Span {
	return map[string]Span{
		"by artist": ByArtist(workers),
		"split all": SplitAll(workers),
		"split hot": SplitHot(entries, workers),
	}
}

func TestStandingsByHand(t *testing.T) {
	entries := []Entry{
		{User: 1, Artist: 7, Ms: 500},
		{User: 2, Artist: 7, Ms: 900},
		{User: 3, Artist: 7, Ms: 500}, // ties with user 1; the lower ID stands ahead
		{User: 4, Artist: 7, Ms: 100},
		{User: 1, Artist: 8, Ms: 50},
	}
	queries := []Entry{entries[0], entries[1], entries[2], entries[3], entries[4]}
	want := []Standing{
		{User: 1, Artist: 7, Rank: 2, Listeners: 4},
		{User: 2, Artist: 7, Rank: 1, Listeners: 4},
		{User: 3, Artist: 7, Rank: 3, Listeners: 4},
		{User: 4, Artist: 7, Rank: 4, Listeners: 4},
		{User: 1, Artist: 8, Rank: 1, Listeners: 1},
	}
	for _, workers := range []int{1, 2, 5} {
		for name, span := range designs(entries, workers) {
			if got := Rank(entries, queries, workers, span); !slices.Equal(got, want) {
				t.Errorf("%s, %d workers:\n got %+v\nwant %+v", name, workers, got, want)
			}
		}
	}
	if got := want[1].TopPercent(); got != 25 {
		t.Errorf("rank 1 of 4 is the top %v%%, want 25", got)
	}
}

func generated(t *testing.T) (*gen.Dataset, stories.ResultID, []Entry) {
	t.Helper()
	d, err := gen.New(gen.Config{Seed: 6, Users: 20_000, Plays: 3_000_000, Artists: 60_000})
	if err != nil {
		t.Fatal(err)
	}
	res, entries := stories.ComputeIDsWithArtists(d.Events(), stories.Wrapped2026())
	return d, res, entries
}

// bruteForce is the definition, with no shuffling or searching.
func bruteForce(entries, queries []Entry) []Standing {
	out := make([]Standing, len(queries))
	for i, q := range queries {
		out[i] = Standing{User: q.User, Artist: q.Artist, Rank: 1}
		for _, e := range entries {
			if e.Artist != q.Artist {
				continue
			}
			out[i].Listeners++
			if ahead(e, q) {
				out[i].Rank++
			}
		}
	}
	return out
}

func TestEveryDesignMatchesTheDefinition(t *testing.T) {
	_, res, entries := generated(t)
	queries := QueriesFrom(res)
	if len(queries) < 500 {
		t.Fatalf("only %d queries", len(queries))
	}
	want := bruteForce(entries, queries[:600])
	for _, workers := range []int{1, 3, 8} {
		for name, span := range designs(entries, workers) {
			got := Rank(entries, queries[:600], workers, span)
			if !slices.Equal(got, want) {
				t.Fatalf("%s, %d workers: standings differ from the definition", name, workers)
			}
		}
	}
}

// A niche artist's superfans give it 40% of their plays, so every one of them
// should stand ahead of the few ordinary listeners who found it.
func TestSuperfansOutrankEveryoneElse(t *testing.T) {
	d, res, entries := generated(t)
	standings := Rank(entries, QueriesFrom(res), 4, ByArtist(4))

	var superfans []Standing
	perArtist := map[uint32]int{}
	for _, s := range standings {
		u := d.Users()[s.User]
		if u.Superfan != "" && d.World().ArtistName(s.Artist) == u.Superfan {
			superfans = append(superfans, s)
			perArtist[s.Artist]++
		}
	}
	if len(superfans) < 10 {
		t.Fatalf("only %d superfans to check", len(superfans))
	}
	outsiders := 0
	for _, s := range superfans {
		if s.Rank > perArtist[s.Artist] {
			t.Errorf("superfan %d of artist %d ranks %d, behind an ordinary listener (%d superfans)",
				s.User, s.Artist, s.Rank, perArtist[s.Artist])
		}
		outsiders += s.Listeners - perArtist[s.Artist]
	}
	if outsiders == 0 {
		t.Error("no ordinary listener played a niche artist, so the ranking was not tested against any")
	}
}

func TestSplittingEvensOutAHotArtist(t *testing.T) {
	// One artist holds half of all entries, as a giant does among thousands of workers.
	var entries []Entry
	for u := range uint32(5000) {
		entries = append(entries, Entry{User: u, Artist: 0, Ms: int64(u)})
		entries = append(entries, Entry{User: u, Artist: 1 + u%2000, Ms: 1})
	}
	const workers = 64
	imbalance := func(span Span) float64 {
		loads := Loads(entries, workers, span)
		return float64(slices.Max(loads)) / (float64(len(entries)) / workers)
	}
	whole, all, hot := imbalance(ByArtist(workers)), imbalance(SplitAll(workers)), imbalance(SplitHot(entries, workers))
	if whole < 20 {
		t.Errorf("by artist: busiest worker has %.1fx the average, want a clear skew", whole)
	}
	if all > 1.5 || hot > 1.5 {
		t.Errorf("splitting left the busiest worker at %.1fx (all) and %.1fx (hot) the average", all, hot)
	}
}

func TestSplitHotOnlyTouchesManyWorkersForHotArtists(t *testing.T) {
	entries := []Entry{{User: 1, Artist: 0}, {User: 2, Artist: 0}, {User: 3, Artist: 0}, {User: 4, Artist: 0}}
	for u := range uint32(40) {
		entries = append(entries, Entry{User: u, Artist: 1 + u})
	}
	span := SplitHot(entries, 4)
	if _, count := span(0); count != 4 {
		t.Errorf("the hot artist spans %d workers, want all 4", count)
	}
	if _, count := span(5); count != 1 {
		t.Errorf("a small artist spans %d workers, want 1", count)
	}
}
