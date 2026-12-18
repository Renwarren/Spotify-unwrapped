// Package fans ranks every listener of an artist, to answer "you are in the top
// 0.05% of this artist's listeners" and "you are fan number 1,234".
//
// The input is each eligible user's total minutes per artist. A fan stands
// ahead of another if they played the artist longer, and on a tie if their user
// ID is lower, which makes the order total and every design agree exactly.
package fans

import (
	"cmp"
	"slices"
	"sort"
	"sync"

	"unwrapped/internal/stories"
)

type Entry = stories.ArtistMs

// Standing is where one listener ranks among an artist's listeners. Listeners
// counts eligible users only.
type Standing struct {
	User, Artist uint32
	Rank         int // 1 is the artist's top fan
	Listeners    int
}

// TopPercent is the share of listeners at or ahead of this one: 0.05 means the
// top 0.05%.
func (s Standing) TopPercent() float64 { return 100 * float64(s.Rank) / float64(s.Listeners) }

// Span says which workers hold an artist's entries: count workers starting at
// start, wrapping around. One worker keeps an artist whole; all of them split it.
type Span func(artist uint32) (start, count int)

// ByArtist gives every artist to one worker. Lookups touch one worker, but a
// popular artist lands entirely on one worker, which is the skew.
func ByArtist(workers int) Span {
	return func(artist uint32) (int, int) { return int(mix(artist) % uint32(workers)), 1 }
}

// SplitAll spreads every artist over every worker, so load is even whatever the
// popularity, and every lookup has to ask every worker.
func SplitAll(workers int) Span {
	return func(uint32) (int, int) { return 0, workers }
}

// SplitHot splits only the artists too big for one worker's fair share, and
// keeps the rest whole, so most lookups stay on one worker.
func SplitHot(entries []Entry, workers int) Span {
	var maxArtist uint32
	for _, e := range entries {
		maxArtist = max(maxArtist, e.Artist)
	}
	sizes := make([]int32, maxArtist+1)
	for _, e := range entries {
		sizes[e.Artist]++
	}
	// An artist above a quarter of a fair share is the one that tips a worker over.
	limit := int32(len(entries) / workers / 4)
	whole := ByArtist(workers)
	return func(artist uint32) (int, int) {
		if artist < uint32(len(sizes)) && sizes[artist] > limit {
			return 0, workers
		}
		return whole(artist)
	}
}

// Loads is how many entries each worker would hold, without doing the ranking.
func Loads(entries []Entry, workers int, span Span) []int {
	loads := make([]int, workers)
	for _, e := range entries {
		loads[place(e, workers, span)]++
	}
	return loads
}

// Rank answers each query with the listener's standing, in query order. Queries
// must also appear in entries. It shuffles the entries to their workers, sorts
// each worker's share, and sums what each worker holding the artist reports.
func Rank(entries, queries []Entry, workers int, span Span) []Standing {
	held := shuffle(entries, workers, span)
	each(workers, func(w int) { slices.SortFunc(held[w], order) })

	routed := make([][]int, workers)
	for qi, q := range queries {
		start, count := span(q.Artist)
		for j := range count {
			w := (start + j) % workers
			routed[w] = append(routed[w], qi)
		}
	}
	type partial struct{ ahead, size int }
	partials := make([][]partial, workers)
	each(workers, func(w int) {
		partials[w] = make([]partial, len(routed[w]))
		for k, qi := range routed[w] {
			partials[w][k].ahead, partials[w][k].size = lookup(held[w], queries[qi])
		}
	})

	out := make([]Standing, len(queries))
	for qi, q := range queries {
		out[qi] = Standing{User: q.User, Artist: q.Artist, Rank: 1}
	}
	for w := range workers {
		for k, qi := range routed[w] {
			out[qi].Rank += partials[w][k].ahead
			out[qi].Listeners += partials[w][k].size
		}
	}
	return out
}

// order sorts by artist, then the fans ahead first.
func order(a, b Entry) int {
	return cmp.Or(cmp.Compare(a.Artist, b.Artist), cmp.Compare(b.Ms, a.Ms), cmp.Compare(a.User, b.User))
}

func ahead(e, q Entry) bool { return e.Ms > q.Ms || (e.Ms == q.Ms && e.User < q.User) }

// lookup counts, among the sorted entries of one worker, how many belong to q's
// artist and how many of those stand ahead of q.
func lookup(sorted []Entry, q Entry) (aheadOfQ, size int) {
	lo, _ := slices.BinarySearchFunc(sorted, q.Artist, func(e Entry, artist uint32) int {
		return cmp.Compare(e.Artist, artist)
	})
	size = sort.Search(len(sorted)-lo, func(i int) bool { return sorted[lo+i].Artist != q.Artist })
	aheadOfQ = sort.Search(size, func(i int) bool { return !ahead(sorted[lo+i], q) })
	return aheadOfQ, size
}

// place picks the worker for an entry. Within an artist's span the user and
// artist together decide. Hashing the user alone would pile all of a heavy
// listener's artists onto one worker.
func place(e Entry, workers int, span Span) int {
	start, count := span(e.Artist)
	return (start + int(mix(e.User+e.Artist*0x85ebca6b)%uint32(count))) % workers
}

// shuffle moves each entry to its worker. Every worker partitions its own chunk
// into per-destination buckets, then every destination collects its buckets, so
// no two goroutines write to the same slice.
func shuffle(entries []Entry, workers int, span Span) [][]Entry {
	buckets := make([][][]Entry, workers) // buckets[chunk][destination]
	each(workers, func(c int) {
		local := make([][]Entry, workers)
		for _, e := range entries[len(entries)*c/workers : len(entries)*(c+1)/workers] {
			dest := place(e, workers, span)
			local[dest] = append(local[dest], e)
		}
		buckets[c] = local
	})
	held := make([][]Entry, workers)
	each(workers, func(dest int) {
		size := 0
		for c := range buckets {
			size += len(buckets[c][dest])
		}
		held[dest] = make([]Entry, 0, size)
		for c := range buckets {
			held[dest] = append(held[dest], buckets[c][dest]...)
		}
	})
	return held
}

func each(n int, fn func(i int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(i)
		}()
	}
	wg.Wait()
}

// mix scrambles IDs so that sequential ones do not land on neighbouring workers.
func mix(id uint32) uint32 { return (id * 0x9e3779b1) >> 8 }

// QueriesFrom asks for the standing of every top artist of every eligible user,
// in a fixed order.
func QueriesFrom(res stories.ResultID) []Entry {
	var queries []Entry
	for user, r := range res.Reports {
		for _, a := range r.TopArtists {
			queries = append(queries, Entry{User: user, Artist: a.Artist, Ms: a.Ms})
		}
	}
	slices.SortFunc(queries, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(a.User, b.User), cmp.Compare(a.Artist, b.Artist))
	})
	return queries
}
