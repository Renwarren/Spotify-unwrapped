package gen

import (
	"math"
	"math/rand/v2"
)

const (
	heavyShare     = 0.01 // fraction of users who are heavy listeners
	heavyWeight    = 40   // a heavy listener plays this many times the average
	multiTasteRate = 0.10
	superfanRate   = 0.04 // of users whose main taste has niche artists
	superfanShare  = 0.40 // of a superfan's plays that go to that artist
	// Play counts are heavy-tailed: most listeners are light, a few play a lot.
	activitySigma = 1.0
)

// User is a synthetic listener. Age is kept so the 18+ rule for Audio Twin
// can be applied later.
type User struct {
	ID      uint32   `json:"id"`
	Country string   `json:"country"`
	Age     int      `json:"age"`
	Groups  []string `json:"groups"`
	Heavy   bool     `json:"heavy"`
	// Superfan names the niche artist a user plays obsessively, if any.
	Superfan string `json:"superfan,omitempty"`

	offsetMin int
	groupIdx  []int
	weight    float64 // share of all plays, relative to other users
	fanOf     uint32
}

var groupsByCountry = func() map[string][]int {
	m := make(map[string][]int)
	for i, g := range groups {
		for _, c := range g.home {
			m[c] = append(m[c], i)
		}
	}
	return m
}()

var countryCDF = newCDF(len(countries), func(i int) float64 { return countries[i].weight })

func newUser(seed uint64, id uint32, w *World) User {
	// The high bit keeps this stream apart from the play stream of the same user.
	r := rand.New(rand.NewPCG(seed, uint64(id)|1<<32))
	c := countries[countryCDF.sample(r)]
	u := User{
		ID:        id,
		Country:   c.code,
		Age:       min(max(int(r.NormFloat64()*9+27), 13), 75),
		Heavy:     r.Float64() < heavyShare,
		offsetMin: c.offsetMin,
	}
	u.weight = math.Exp(r.NormFloat64() * activitySigma)
	if u.Heavy {
		u.weight *= heavyWeight
	}
	u.groupIdx = []int{mainTaste(r, c.code)}
	if r.Float64() < multiTasteRate {
		if second := 1 + r.IntN(len(groups)-1); second != u.groupIdx[0] {
			u.groupIdx = append(u.groupIdx, second)
		}
	}
	for _, g := range u.groupIdx {
		u.Groups = append(u.Groups, groups[g].name)
	}
	// Drawn last so users without niche artists keep their existing streams.
	if niche := w.niche[u.groupIdx[0]]; len(niche) > 0 && r.Float64() < superfanRate {
		u.fanOf = niche[r.IntN(len(niche))]
		u.Superfan = w.ArtistName(u.fanOf)
	}
	return u
}

// mainTaste prefers a group native to the country, which plants the
// country-to-taste correlation; countries with none get a random group.
func mainTaste(r *rand.Rand, country string) int {
	if home := groupsByCountry[country]; len(home) > 0 {
		return home[r.IntN(len(home))]
	}
	return 1 + r.IntN(len(groups)-1)
}
