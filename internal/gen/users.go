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
	City     string `json:"city"`
	// Birthday is only the day of the year; Age is the year.
	BirthMonth int `json:"birthMonth"`
	BirthDay   int `json:"birthDay"`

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
	// Drawn after everything else so the earlier draws keep their streams.
	u.City = cities[c.code][r.IntN(3)]
	u.BirthMonth = 1 + r.IntN(12)
	u.BirthDay = 1 + r.IntN(daysInMonth[u.BirthMonth-1])
	return u
}

// GroupIndex is the user's main taste group, as an index into the group list.
func (u *User) GroupIndex() int { return u.groupIdx[0] }

// OffsetMinutes is the user's fixed offset from UTC, for turning a play's UTC
// time into the time on their clock.
func (u *User) OffsetMinutes() int { return u.offsetMin }

// daysInMonth treats February as 28 days, which every birthday year allows.
var daysInMonth = [12]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

// cities lists three cities per country, by country code.
var cities = map[string][3]string{
	"US": {"New York", "Los Angeles", "Chicago"}, "GB": {"London", "Manchester", "Glasgow"},
	"FR": {"Paris", "Lyon", "Marseille"}, "DE": {"Berlin", "Hamburg", "Munich"},
	"CM": {"Douala", "Yaoundé", "Garoua"}, "NG": {"Lagos", "Abuja", "Port Harcourt"},
	"GH": {"Accra", "Kumasi", "Tamale"}, "ZA": {"Johannesburg", "Cape Town", "Durban"},
	"JP": {"Tokyo", "Osaka", "Nagoya"}, "KR": {"Seoul", "Busan", "Incheon"},
	"ID": {"Jakarta", "Surabaya", "Bandung"}, "BR": {"São Paulo", "Rio de Janeiro", "Brasília"},
	"MX": {"Mexico City", "Guadalajara", "Monterrey"}, "CO": {"Bogotá", "Medellín", "Cali"},
	"ES": {"Madrid", "Barcelona", "Valencia"}, "CA": {"Toronto", "Montréal", "Vancouver"},
	"AU": {"Sydney", "Melbourne", "Brisbane"}, "SE": {"Stockholm", "Gothenburg", "Malmö"},
	"IN": {"Mumbai", "Delhi", "Bengaluru"},
}

// mainTaste prefers a group native to the country, which plants the
// country-to-taste correlation; countries with none get a random group.
func mainTaste(r *rand.Rand, country string) int {
	if home := groupsByCountry[country]; len(home) > 0 {
		return home[r.IntN(len(home))]
	}
	return 1 + r.IntN(len(groups)-1)
}
