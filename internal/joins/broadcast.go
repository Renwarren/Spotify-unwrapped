package joins

import (
	"slices"
	"sync/atomic"
	"unsafe"

	"unwrapped/internal/par"
)

// Broadcast copies the whole catalogue to every worker, so each can join its own
// users with no shuffle. The cost is the copy: it grows with the number of
// workers and with the catalogue, and must fit in every worker's memory.
// byUser is the listener stage's own layout (see PartitionByUser).
func Broadcast(byUser [][]Entry, catalog []GenreRow, topN int) (Result, Stats) {
	workers := len(byUser)
	var moved atomic.Int64
	results := make([]Result, workers)
	par.Each(workers, func(w int) {
		// Each worker takes its own copy, as it would over the network.
		mine := slices.Clone(catalog)
		moved.Add(int64(len(mine)) * int64(unsafe.Sizeof(GenreRow{})))
		index := buildHash(mine)

		var rows []partial
		for _, e := range byUser[w] {
			for _, g := range index[e.Artist] {
				rows = append(rows, partial{e.User, g, e.Ms})
			}
		}
		// A worker holds all of its users' entries, so it can finish them here.
		results[w] = finish(compact(rows), topN)
	})
	return mergeResults(results), Stats{moved.Load()}
}
