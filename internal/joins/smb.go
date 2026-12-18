package joins

import (
	"cmp"
	"slices"
	"sync/atomic"

	"unwrapped/internal/par"
)

// Buckets is both sides stored for a sort-merge-bucket join: bucket b holds the
// artists owned by worker b, sorted by artist, in the entries and in the catalogue.
type Buckets struct {
	Entries [][]Entry
	Catalog [][]GenreRow
}

// PrepareSMB lays the data out for SortMergeBucket. It is the shuffle and the
// sort that the other joins do on every run, paid here once, when the data is
// written. The listener stage's output has to be bucketed by artist for the
// top-fan ranking anyway, and the catalogue changes rarely.
func PrepareSMB(byUser [][]Entry, catalog []GenreRow) (Buckets, Stats) {
	workers := len(byUser)
	var moved atomic.Int64
	b := Buckets{
		Entries: shuffleParts(byUser, func(e Entry) int { return owner(e.Artist, workers) }, &moved),
		Catalog: shuffleParts(split(catalog, workers), func(r GenreRow) int { return owner(r.Artist, workers) }, &moved),
	}
	par.Each(workers, func(w int) {
		slices.SortFunc(b.Entries[w], func(x, y Entry) int { return cmp.Compare(x.Artist, y.Artist) })
		slices.SortFunc(b.Catalog[w], func(x, y GenreRow) int { return cmp.Compare(x.Artist, y.Artist) })
	})
	return b, Stats{moved.Load()}
}

// SortMergeBucket joins matching buckets with one merge scan each. Nothing is
// shuffled and no hash table is built, so the only traffic left is the partial
// sums going to the workers that own the users.
func SortMergeBucket(b Buckets, topN int) (Result, Stats) {
	workers := len(b.Entries)
	var moved atomic.Int64
	partials := make([][]partial, workers)
	par.Each(workers, func(w int) {
		entries, catalog := b.Entries[w], b.Catalog[w]
		var rows []partial
		j := 0
		for i := 0; i < len(entries); {
			artist := entries[i].Artist
			for j < len(catalog) && catalog[j].Artist < artist {
				j++
			}
			end := j
			for end < len(catalog) && catalog[end].Artist == artist {
				end++
			}
			for ; i < len(entries) && entries[i].Artist == artist; i++ {
				for _, g := range catalog[j:end] {
					rows = append(rows, partial{entries[i].User, g.Genre, entries[i].Ms})
				}
			}
		}
		partials[w] = compact(rows)
	})
	return reduceByUser(partials, topN, &moved), Stats{moved.Load()}
}
