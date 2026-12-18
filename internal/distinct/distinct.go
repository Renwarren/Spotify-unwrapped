// Package distinct counts distinct keys over events three ways: one exact set,
// exact sets sharded by key hash, and HyperLogLog sketches merged at the end.
// The first two give the exact answer and need memory in proportion to the
// number of distinct keys; the sketch gives an estimate in constant memory.
package distinct

import (
	"unsafe"

	"unwrapped/internal/hll"
	"unwrapped/internal/model"
	"unwrapped/internal/par"
)

// Keyer says what to count: the key of an event, such as its user and artist.
type Keyer func(model.Event) uint64

// UserArtist counts listener-artist pairs; UserTrack counts listener-song pairs.
func UserArtist(e model.Event) uint64 { return uint64(e.User)<<32 | uint64(e.Artist) }
func UserTrack(e model.Event) uint64  { return uint64(e.User)<<32 | uint64(e.Track) }

// Result is a count and the bytes that crossed between workers to get it.
type Result struct {
	Count      float64
	BytesMoved int64
}

// Exact keeps every distinct key in one set, on one goroutine.
func Exact(chunks [][]model.Event, key Keyer) Result {
	set := map[uint64]struct{}{}
	for _, chunk := range chunks {
		for _, e := range chunk {
			set[key(e)] = struct{}{}
		}
	}
	return Result{Count: float64(len(set))}
}

// ShardedExact sends every key to the worker that owns its hash, and each owner
// keeps a set of its own keys. The sets never overlap, so the counts just add
// up, but every key has to travel and every distinct key has to be stored.
func ShardedExact(chunks [][]model.Event, key Keyer, workers int) Result {
	// buckets[chunk][owner]: what each reader has set aside for each owner.
	buckets := make([][][]uint64, len(chunks))
	par.Each(len(chunks), func(c int) {
		local := make([][]uint64, workers)
		for _, e := range chunks[c] {
			k := key(e)
			o := ownerOf(k, workers)
			local[o] = append(local[o], k)
		}
		buckets[c] = local
	})

	var moved int64
	counts := make([]int, workers)
	sent := make([]int64, workers)
	par.Each(workers, func(o int) {
		set := map[uint64]struct{}{}
		for c := range buckets {
			for _, k := range buckets[c][o] {
				set[k] = struct{}{}
			}
			if c != o {
				sent[o] += int64(len(buckets[c][o])) * int64(unsafe.Sizeof(uint64(0)))
			}
		}
		counts[o] = len(set)
	})
	total := 0
	for o := range workers {
		total += counts[o]
		moved += sent[o]
	}
	return Result{Count: float64(total), BytesMoved: moved}
}

// Sketch gives each worker a sketch of its own chunk and merges them. Only the
// sketches travel, so traffic depends on the worker count and precision, not on
// how many keys there are.
func Sketch(chunks [][]model.Event, key Keyer, precision uint8) (Result, error) {
	sketches := make([]*hll.Sketch, len(chunks))
	errs := make([]error, len(chunks))
	par.Each(len(chunks), func(c int) {
		s, err := hll.New(precision)
		if err != nil {
			errs[c] = err
			return
		}
		for _, e := range chunks[c] {
			s.Add(key(e))
		}
		sketches[c] = s
	})
	for _, err := range errs {
		if err != nil {
			return Result{}, err
		}
	}

	merged := sketches[0]
	var moved int64
	for _, s := range sketches[1:] {
		if err := merged.Merge(s); err != nil {
			return Result{}, err
		}
		moved += int64(s.Bytes())
	}
	return Result{Count: merged.Estimate(), BytesMoved: moved}, nil
}

func ownerOf(key uint64, workers int) int {
	// The high half is the user, which is far from uniform; scramble both halves.
	return int(par.Mix(uint32(key>>32)^par.Mix(uint32(key))) % uint32(workers))
}

// Chunks cuts events into n parts, standing in for data spread over n workers.
func Chunks(events []model.Event, n int) [][]model.Event {
	parts := make([][]model.Event, n)
	for i := range parts {
		parts[i] = events[len(events)*i/n : len(events)*(i+1)/n]
	}
	return parts
}
