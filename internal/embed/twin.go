package embed

import (
	"unwrapped/internal/twin"
)

// The two definitions below are the embedding-based candidates for the Audio
// Twin artists. They need a fitted model, so they are methods on it.

// CoreCentral is the artist, among those the listener played, whose vector is
// closest to the listener's own: the one that best sums up their taste.
func (m Model) CoreCentral() twin.Core {
	rows, cols := m.indexes()
	return func(l twin.Listener) uint32 {
		user := m.UserVector(rows[l.User])
		best, bestSim := l.Artists[0].Artist, -2.0
		for _, a := range l.Artists {
			if sim := Cosine(user, m.ItemVector(cols[a.Artist])); sim > bestSim {
				best, bestSim = a.Artist, sim
			}
		}
		return best
	}
}

// DistinctFarthest is the artist farthest, in vector terms, from the core
// artist, among those the listener gave at least minShare of their minutes. The
// floor keeps one stray play from winning on distance alone.
func (m Model) DistinctFarthest(minShare float64) twin.Distinct {
	_, cols := m.indexes()
	return func(_ twin.Context, l twin.Listener, core uint32) uint32 {
		var total float64
		for _, a := range l.Artists {
			total += float64(a.Ms)
		}
		coreVec := m.ItemVector(cols[core])

		var pick uint32
		pickSim, found := 2.0, false
		var fallback twin.Listening
		for _, a := range l.Artists {
			if a.Artist == core {
				continue
			}
			if a.Ms > fallback.Ms {
				fallback = a
			}
			if float64(a.Ms) < minShare*total {
				continue
			}
			if sim := Cosine(coreVec, m.ItemVector(cols[a.Artist])); sim < pickSim {
				pick, pickSim, found = a.Artist, sim, true
			}
		}
		if !found {
			return fallback.Artist
		}
		return pick
	}
}

// indexes maps user and artist IDs to rows of the model.
func (m Model) indexes() (rows, cols map[uint32]int) {
	rows = make(map[uint32]int, len(m.Users))
	for i, u := range m.Users {
		rows[u] = i
	}
	cols = make(map[uint32]int, len(m.Artists))
	for j, a := range m.Artists {
		cols[a] = j
	}
	return rows, cols
}
