// Package joins compares three ways to join each listener's artists to the
// artist-to-genre catalogue and rank every user's top genres:
//
//   - Broadcast: send the whole catalogue to every worker; listeners stay put.
//   - ShuffleHash: send both sides to the worker that owns the artist, then hash-join.
//   - SortMergeBucket: both sides were stored pre-bucketed by artist and sorted,
//     so the join is a merge scan with nothing to move or sort.
//
// All three return the same Result and report how many bytes they moved.
package joins

import (
	"cmp"
	"slices"
	"sync/atomic"
	"unsafe"

	"unwrapped/internal/model"
	"unwrapped/internal/par"
	"unwrapped/internal/stories"
)

type (
	Entry    = stories.ArtistMs // a user's total minutes for one artist
	GenreRow = model.ArtistGenre
)

// GenreMs is a user's total minutes in one genre.
type GenreMs struct {
	Genre uint16
	Ms    int64
}

// Result holds each user's top genres, best first, by minutes then genre ID.
type Result map[uint32][]GenreMs

// Stats counts the bytes that crossed between workers.
type Stats struct{ BytesMoved int64 }

// partial is a user's minutes in a genre, summed over some of their artists.
type partial struct {
	User  uint32
	Genre uint16
	Ms    int64
}

// PartitionByUser lays entries out as they come out of the listener stage:
// each worker holds every entry of its own users. It is not part of any join.
func PartitionByUser(entries []Entry, workers int) [][]Entry {
	parts := make([][]Entry, workers)
	for _, e := range entries {
		w := par.Mix(e.User) % uint32(workers)
		parts[w] = append(parts[w], e)
	}
	return parts
}

func owner(artist uint32, workers int) int { return int(par.Mix(artist) % uint32(workers)) }

// buildHash indexes a catalogue by artist, as the build side of a hash join.
func buildHash(rows []GenreRow) map[uint32][]uint16 {
	index := make(map[uint32][]uint16, len(rows)/2)
	for _, r := range rows {
		index[r.Artist] = append(index[r.Artist], r.Genre)
	}
	return index
}

// compact sums partials of the same user and genre. It sorts rows in place.
func compact(rows []partial) []partial {
	slices.SortFunc(rows, func(a, b partial) int {
		return cmp.Or(cmp.Compare(a.User, b.User), cmp.Compare(a.Genre, b.Genre))
	})
	out := rows[:0]
	for _, r := range rows {
		if n := len(out); n > 0 && out[n-1].User == r.User && out[n-1].Genre == r.Genre {
			out[n-1].Ms += r.Ms
		} else {
			out = append(out, r)
		}
	}
	return out
}

// finish turns compacted rows, ordered by user, into each user's top genres.
func finish(rows []partial, topN int) Result {
	res := Result{}
	for i := 0; i < len(rows); {
		user := rows[i].User
		var genres []GenreMs
		for ; i < len(rows) && rows[i].User == user; i++ {
			genres = insertTop(genres, GenreMs{rows[i].Genre, rows[i].Ms}, topN)
		}
		res[user] = genres
	}
	return res
}

// insertTop keeps the best n in order without sorting everything.
func insertTop(top []GenreMs, g GenreMs, n int) []GenreMs {
	better := func(a, b GenreMs) bool { return a.Ms > b.Ms || (a.Ms == b.Ms && a.Genre < b.Genre) }
	switch {
	case len(top) < n:
		top = append(top, g)
	case better(g, top[n-1]):
		top[n-1] = g
	default:
		return top
	}
	for i := len(top) - 1; i > 0 && better(top[i], top[i-1]); i-- {
		top[i], top[i-1] = top[i-1], top[i]
	}
	return top
}

// reduceByUser is the second shuffle of the two artist-keyed joins: their
// output is spread by artist, so partial sums must travel to the worker that
// owns each user before the top genres can be taken.
func reduceByUser(parts [][]partial, topN int, moved *atomic.Int64) Result {
	workers := len(parts)
	owned := shuffleParts(parts, func(p partial) int { return int(par.Mix(p.User) % uint32(workers)) }, moved)
	results := make([]Result, workers)
	par.Each(workers, func(w int) { results[w] = finish(compact(owned[w]), topN) })
	return mergeResults(results)
}

// mergeResults combines results whose users do not overlap.
func mergeResults(results []Result) Result {
	total := 0
	for _, r := range results {
		total += len(r)
	}
	out := make(Result, total)
	for _, r := range results {
		for user, genres := range r {
			out[user] = genres
		}
	}
	return out
}

// shuffleParts moves every item to the worker dest names. Worker c starts
// holding parts[c]; items that stay put are not counted as moved. Every worker
// first sorts its own items into per-destination buckets, then every
// destination collects its buckets, so no two goroutines write the same slice.
func shuffleParts[T any](parts [][]T, dest func(T) int, moved *atomic.Int64) [][]T {
	workers := len(parts)
	var size T
	itemBytes := int64(unsafe.Sizeof(size))

	buckets := make([][][]T, workers) // buckets[source][destination]
	par.Each(workers, func(c int) {
		local := make([][]T, workers)
		for _, item := range parts[c] {
			d := dest(item)
			local[d] = append(local[d], item)
		}
		for d, b := range local {
			if d != c {
				moved.Add(int64(len(b)) * itemBytes)
			}
		}
		buckets[c] = local
	})
	held := make([][]T, workers)
	par.Each(workers, func(d int) {
		n := 0
		for c := range buckets {
			n += len(buckets[c][d])
		}
		held[d] = make([]T, 0, n)
		for c := range buckets {
			held[d] = append(held[d], buckets[c][d]...)
		}
	})
	return held
}

// split cuts a slice into n chunks, standing in for data spread over n workers.
func split[T any](items []T, n int) [][]T {
	parts := make([][]T, n)
	for i := range parts {
		parts[i] = items[len(items)*i/n : len(items)*(i+1)/n]
	}
	return parts
}
