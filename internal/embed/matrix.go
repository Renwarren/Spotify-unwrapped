// Package embed turns each listener's artist minutes into a short vector, so
// that listeners with similar taste end up close together. It factorises the
// listener-by-artist matrix with implicit-feedback ALS, which treats an artist
// that was never played as a weak "no" rather than as a missing value.
package embed

import (
	"math"
	"slices"

	"unwrapped/internal/twin"
)

// compressed holds a sparse matrix by rows: row i is idx[start[i]:start[i+1]].
type compressed struct {
	start []int32
	idx   []int32
	val   []float32
}

func (c compressed) row(i int) (idx []int32, val []float32) {
	return c.idx[c.start[i]:c.start[i+1]], c.val[c.start[i]:c.start[i+1]]
}

// Matrix is the listening matrix, kept by row (per listener) and by column (per
// artist) because ALS alternately needs both.
type Matrix struct {
	Users   []uint32 // row to user ID
	Artists []uint32 // column to artist ID
	byUser  compressed
	byItem  compressed
}

// NewMatrix weights each listener-artist pair as log(1 + minutes) times
// 1 + ln(listeners / artist's listeners): big for a lot of listening and
// bigger still for an artist few others play (tf-idf). The 1 keeps an artist
// everybody plays from vanishing.
func NewMatrix(listeners []twin.Listener) Matrix {
	degree := map[uint32]int{}
	for _, l := range listeners {
		for _, a := range l.Artists {
			degree[a.Artist]++
		}
	}
	artists := make([]uint32, 0, len(degree))
	for a := range degree {
		artists = append(artists, a)
	}
	slices.Sort(artists)
	column := make(map[uint32]int32, len(artists))
	for c, a := range artists {
		column[a] = int32(c)
	}

	m := Matrix{Users: make([]uint32, len(listeners)), Artists: artists}
	m.byUser.start = make([]int32, len(listeners)+1)
	for i, l := range listeners {
		m.Users[i] = l.User
		for _, a := range l.Artists {
			idf := 1 + math.Log(float64(len(listeners))/float64(degree[a.Artist]))
			m.byUser.idx = append(m.byUser.idx, column[a.Artist])
			m.byUser.val = append(m.byUser.val, float32(math.Log1p(float64(a.Ms)/60_000)*idf))
		}
		m.byUser.start[i+1] = int32(len(m.byUser.idx))
	}
	m.byItem = transpose(m.byUser, len(artists))
	return m
}

// transpose swaps rows and columns with a counting sort.
func transpose(c compressed, columns int) compressed {
	t := compressed{start: make([]int32, columns+1), idx: make([]int32, len(c.idx)), val: make([]float32, len(c.val))}
	for _, j := range c.idx {
		t.start[j+1]++
	}
	for j := range columns {
		t.start[j+1] += t.start[j]
	}
	next := slices.Clone(t.start[:columns])
	for i := range len(c.start) - 1 {
		cols, vals := c.row(i)
		for k, j := range cols {
			t.idx[next[j]] = int32(i)
			t.val[next[j]] = vals[k]
			next[j]++
		}
	}
	return t
}

// Nonzeros is the number of listener-artist pairs.
func (m Matrix) Nonzeros() int { return len(m.byUser.idx) }
