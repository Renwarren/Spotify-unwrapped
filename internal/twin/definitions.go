package twin

import (
	"math"
	"slices"

	"unwrapped/internal/model"
)

// Context is what a definition may look at beyond one listener: how popular
// each artist is, and what genres they belong to.
type Context struct {
	Listeners int
	degree    []int32 // degree[a] is how many listeners played artist a
	genres    genreIndex
}

func NewContext(listeners []Listener, catalog []model.ArtistGenre) Context {
	var maxArtist uint32
	for _, l := range listeners {
		for _, a := range l.Artists {
			maxArtist = max(maxArtist, a.Artist)
		}
	}
	c := Context{Listeners: len(listeners), degree: make([]int32, maxArtist+1), genres: newGenreIndex(catalog, maxArtist)}
	for _, l := range listeners {
		for _, a := range l.Artists {
			c.degree[a.Artist]++
		}
	}
	return c
}

// genreIndex lists each artist's genres in a flat array, indexed by artist ID.
type genreIndex struct {
	start  []uint32
	genres []uint16
	count  int // number of distinct genre IDs
}

func newGenreIndex(catalog []model.ArtistGenre, maxArtist uint32) genreIndex {
	g := genreIndex{start: make([]uint32, maxArtist+2)}
	for _, r := range catalog {
		if r.Artist <= maxArtist {
			g.start[r.Artist+1]++
		}
		g.count = max(g.count, int(r.Genre)+1)
	}
	for a := range g.start[1:] {
		g.start[a+1] += g.start[a]
	}
	g.genres = make([]uint16, g.start[len(g.start)-1])
	next := slices.Clone(g.start)
	for _, r := range catalog {
		if r.Artist <= maxArtist {
			g.genres[next[r.Artist]] = r.Genre
			next[r.Artist]++
		}
	}
	return g
}

func (g genreIndex) of(artist uint32) []uint16 {
	if int(artist)+1 >= len(g.start) {
		return nil
	}
	return g.genres[g.start[artist]:g.start[artist+1]]
}

// noArtist skips nobody. It cannot be 0, which is a real artist.
const noArtist = ^uint32(0)

// Core picks the artist that is core to a listener's usual sound.
type Core func(Listener) uint32

// Distinct picks the artist most distinct from their regular rotation. It is
// never the core artist.
type Distinct func(ctx Context, l Listener, core uint32) uint32

// CoreTop is the artist they played for the most minutes.
func CoreTop(l Listener) uint32 {
	return best(l, func(a Listening) float64 { return float64(a.Ms) }, noArtist)
}

// CoreSteady is the artist played in the most different months, then the most
// minutes: the one they come back to, not just the one they binged.
func CoreSteady(l Listener) uint32 {
	return best(l, func(a Listening) float64 { return float64(activeMonths(a))*1e15 + float64(a.Ms) }, noArtist)
}

// DistinctTFIDF is the artist that is large in this listener's listening and
// rare among everyone's: their share of the listener's minutes, weighted by
// how unusual the artist is. It favours niche artists.
func DistinctTFIDF(ctx Context, l Listener, core uint32) uint32 {
	var total float64
	for _, a := range l.Artists {
		total += float64(a.Ms)
	}
	return best(l, func(a Listening) float64 {
		idf := math.Log(float64(ctx.Listeners) / float64(ctx.degree[a.Artist]))
		return float64(a.Ms) / total * idf
	}, core)
}

// DistinctOffGenre is the artist they played most that is outside their two
// favourite genres: the furthest they stray, among artists they truly play.
// It favours popular artists, because the ones people play most are popular.
func DistinctOffGenre(ctx Context, l Listener, core uint32) uint32 {
	minutes := make([]int64, ctx.genres.count)
	for _, a := range l.Artists {
		for _, g := range ctx.genres.of(a.Artist) {
			minutes[g] += a.Ms
		}
	}
	favourite := [2]int{-1, -1}
	for g := range minutes {
		switch {
		case favourite[0] < 0 || minutes[g] > minutes[favourite[0]]:
			favourite = [2]int{g, favourite[0]}
		case favourite[1] < 0 || minutes[g] > minutes[favourite[1]]:
			favourite[1] = g
		}
	}
	outside := func(a Listening) bool {
		for _, g := range ctx.genres.of(a.Artist) {
			if int(g) == favourite[0] || int(g) == favourite[1] {
				return false
			}
		}
		return true
	}
	if pick, ok := bestWhere(l, core, outside, func(a Listening) float64 { return float64(a.Ms) }); ok {
		return pick
	}
	// Everything they play shares a favourite genre, so no artist is far off.
	return best(l, func(a Listening) float64 { return float64(a.Ms) }, core)
}

// best returns the artist with the highest score, skipping one artist. Ties go
// to the lower ID, so the choice never depends on iteration order.
func best(l Listener, score func(Listening) float64, skip uint32) uint32 {
	pick, _ := bestWhere(l, skip, func(Listening) bool { return true }, score)
	return pick
}

func bestWhere(l Listener, skip uint32, keep func(Listening) bool, score func(Listening) float64) (uint32, bool) {
	var pick uint32
	var top float64
	found := false
	for _, a := range l.Artists {
		if a.Artist == skip || !keep(a) {
			continue
		}
		if s := score(a); !found || s > top {
			pick, top, found = a.Artist, s, true
		}
	}
	return pick, found
}
