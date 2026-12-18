package joins

import (
	"sync/atomic"

	"unwrapped/internal/par"
)

// ShuffleHash sends both sides to the worker that owns the artist, hash-joins
// there, and then sends the partial sums to the workers that own the users. It
// moves each side once and the result once, however many workers there are, and
// no worker holds more than its share of the catalogue.
func ShuffleHash(byUser [][]Entry, catalog []GenreRow, topN int) (Result, Stats) {
	workers := len(byUser)
	var moved atomic.Int64
	entries := shuffleParts(byUser, func(e Entry) int { return owner(e.Artist, workers) }, &moved)
	genres := shuffleParts(split(catalog, workers), func(r GenreRow) int { return owner(r.Artist, workers) }, &moved)

	partials := make([][]partial, workers)
	par.Each(workers, func(w int) {
		index := buildHash(genres[w])
		var rows []partial
		for _, e := range entries[w] {
			for _, g := range index[e.Artist] {
				rows = append(rows, partial{e.User, g, e.Ms})
			}
		}
		partials[w] = compact(rows)
	})
	return reduceByUser(partials, topN, &moved), Stats{moved.Load()}
}
