package joins

import (
	"cmp"
	"maps"
	"slices"
	"testing"
	"unsafe"

	"unwrapped/internal/gen"
	"unwrapped/internal/stories"
)

const topN = 5

// runAll runs the three joins on the same data with the same worker count.
func runAll(entries []Entry, catalog []GenreRow, workers int) map[string]Result {
	byUser := PartitionByUser(entries, workers)
	out := map[string]Result{}
	out["broadcast"], _ = Broadcast(byUser, catalog, topN)
	out["shuffle hash"], _ = ShuffleHash(byUser, catalog, topN)
	buckets, _ := PrepareSMB(byUser, catalog)
	out["sort merge bucket"], _ = SortMergeBucket(buckets, topN)
	return out
}

// naive is the definition: every entry meets every genre of its artist.
func naive(entries []Entry, catalog []GenreRow) Result {
	genresOf := map[uint32][]uint16{}
	for _, r := range catalog {
		genresOf[r.Artist] = append(genresOf[r.Artist], r.Genre)
	}
	sums := map[uint32]map[uint16]int64{}
	for _, e := range entries {
		for _, g := range genresOf[e.Artist] {
			if sums[e.User] == nil {
				sums[e.User] = map[uint16]int64{}
			}
			sums[e.User][g] += e.Ms
		}
	}
	res := Result{}
	for user, byGenre := range sums {
		var all []GenreMs
		for g, ms := range byGenre {
			all = append(all, GenreMs{g, ms})
		}
		slices.SortFunc(all, func(a, b GenreMs) int { return cmp.Or(cmp.Compare(b.Ms, a.Ms), cmp.Compare(a.Genre, b.Genre)) })
		res[user] = all[:min(topN, len(all))]
	}
	return res
}

func equal(a, b Result) bool {
	return maps.EqualFunc(a, b, func(x, y []GenreMs) bool { return slices.Equal(x, y) })
}

func TestJoinsByHand(t *testing.T) {
	entries := []Entry{
		{User: 1, Artist: 10, Ms: 300},
		{User: 1, Artist: 11, Ms: 200},
		{User: 2, Artist: 10, Ms: 50},
		{User: 2, Artist: 99, Ms: 9999}, // not in the catalogue: an inner join drops it
	}
	catalog := []GenreRow{{Artist: 10, Genre: 1}, {Artist: 10, Genre: 2}, {Artist: 11, Genre: 2}}
	want := Result{
		1: {{Genre: 2, Ms: 500}, {Genre: 1, Ms: 300}},
		2: {{Genre: 1, Ms: 50}, {Genre: 2, Ms: 50}}, // tied minutes: the lower genre first
	}
	for _, workers := range []int{1, 2, 5} {
		for name, got := range runAll(entries, catalog, workers) {
			if !equal(got, want) {
				t.Errorf("%s, %d workers: got %v, want %v", name, workers, got, want)
			}
		}
	}
}

func generated(t *testing.T) ([]Entry, []GenreRow) {
	t.Helper()
	d, err := gen.New(gen.Config{Seed: 8, Users: 3000, Plays: 500_000, Artists: 20_000})
	if err != nil {
		t.Fatal(err)
	}
	_, entries := stories.ComputeIDsWithArtists(d.Events(), stories.Wrapped2026())
	return entries, d.GenreRows()
}

func TestEveryJoinMatchesTheDefinition(t *testing.T) {
	entries, catalog := generated(t)
	want := naive(entries, catalog)
	if len(want) < 500 {
		t.Fatalf("only %d users: too few to prove anything", len(want))
	}
	for _, workers := range []int{1, 3, 8} {
		for name, got := range runAll(entries, catalog, workers) {
			if !equal(got, want) {
				t.Errorf("%s, %d workers: result differs from the definition", name, workers)
			}
		}
	}
}

func TestBytesMoved(t *testing.T) {
	entries, catalog := generated(t)
	const workers = 8
	byUser := PartitionByUser(entries, workers)
	rowBytes := int64(unsafe.Sizeof(GenreRow{}))

	_, broadcast := Broadcast(byUser, catalog, topN)
	if want := workers * int64(len(catalog)) * rowBytes; broadcast.BytesMoved != want {
		t.Errorf("broadcast moved %d bytes, want %d: one full copy per worker", broadcast.BytesMoved, want)
	}

	_, shuffle := ShuffleHash(byUser, catalog, topN)
	buckets, prepare := PrepareSMB(byUser, catalog)
	_, merge := SortMergeBucket(buckets, topN)

	if merge.BytesMoved >= shuffle.BytesMoved {
		t.Errorf("sort-merge-bucket moved %d bytes, shuffle hash %d: preparing the data should save the shuffle", merge.BytesMoved, shuffle.BytesMoved)
	}
	// The preparation is the shuffle the other join pays, minus the partials.
	if prepare.BytesMoved == 0 || prepare.BytesMoved+merge.BytesMoved != shuffle.BytesMoved {
		t.Errorf("prepare %d + merge %d should add up to shuffle hash %d", prepare.BytesMoved, merge.BytesMoved, shuffle.BytesMoved)
	}
}
