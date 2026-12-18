package gen

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
)

type country struct {
	code      string
	offsetMin int // fixed offset: modelling daylight saving would add nothing here
	weight    float64
}

type group struct {
	name  string
	home  []string // countries where the group is most likely to be someone's main taste
	stars []string // the group's most popular artists, in rank order
	niche []string // least popular artists, each with a few devoted superfans
}

// giantNames are the global mainstream artists, most popular first.
var giantNames = []string{
	"Taylor Swift", "Drake", "Beyoncé", "The Weeknd", "Bad Bunny",
	"Ed Sheeran", "Rihanna", "Ariana Grande", "Billie Eilish", "Dua Lipa",
	"Post Malone", "Kendrick Lamar", "Olivia Rodrigo", "Justin Bieber", "Eminem",
	"Coldplay", "Bruno Mars", "SZA", "Travis Scott", "Harry Styles",
}

// Group 0 is the shared mainstream pool that every user draws from.
var groups = []group{
	{name: "global"},
	{name: "cameroonian-urban", home: []string{"CM", "FR", "CA"},
		stars: []string{"Locko", "Mr Leo", "Tenor", "Daphné"},
		niche: []string{"Tchakala VIP", "Nyangono du Sud"}},
	{name: "afrobeats", home: []string{"NG", "GH", "GB", "ZA"},
		stars: []string{"Burna Boy", "Wizkid", "Rema", "Tems"}},
	{name: "j-pop", home: []string{"JP"},
		stars: []string{"YOASOBI", "Kenshi Yonezu", "Ado"}},
	{name: "k-pop", home: []string{"KR", "ID"},
		stars: []string{"BTS", "BLACKPINK", "NewJeans"}},
	{name: "art-pop", home: []string{"US", "GB", "CA", "AU", "SE", "DE"},
		stars: []string{"Rina Sawayama", "Charli XCX", "FKA twigs"}},
	{name: "latin", home: []string{"MX", "CO", "ES", "BR", "US"},
		stars: []string{"Karol G", "Peso Pluma", "J Balvin"}},
	{name: "bollywood", home: []string{"IN"},
		stars: []string{"Arijit Singh", "Shreya Ghoshal", "A. R. Rahman"}},
}

var countries = []country{
	{"US", -360, 20}, {"GB", 0, 6}, {"FR", 60, 5}, {"DE", 60, 5}, {"CM", 60, 2},
	{"NG", 60, 4}, {"GH", 0, 1}, {"ZA", 120, 2}, {"JP", 540, 6}, {"KR", 540, 3},
	{"ID", 420, 4}, {"BR", -180, 8}, {"MX", -360, 6}, {"CO", -300, 2}, {"ES", 60, 3},
	{"CA", -300, 4}, {"AU", 600, 3}, {"SE", 60, 1}, {"IN", 330, 8},
}

// Skewed enough that a handful of artists dominate and most have a few plays.
const zipfExponent = 1.1

// cdf holds cumulative weights so a weighted pick is one binary search.
type cdf []float64

func newCDF(n int, weight func(i int) float64) cdf {
	c := make(cdf, n)
	sum := 0.0
	for i := range c {
		sum += weight(i)
		c[i] = sum
	}
	return c
}

func (c cdf) sample(r *rand.Rand) int {
	return sort.SearchFloat64s(c, r.Float64()*c[len(c)-1])
}

// pool is a contiguous block of artist IDs ranked by popularity.
type pool struct {
	first uint32
	ranks cdf
}

// World is the artist and track catalogue. Everything in it is derived from
// the artist count, so it needs no random state.
type World struct {
	artists     int
	pools       []pool
	artistGroup []uint8
	trackStart  []uint32 // trackStart[a] is the first track ID of artist a
	names       map[uint32]string
	niche       [][]uint32 // niche artist IDs by group
}

func newWorld(artists int) *World {
	w := &World{
		artists:     artists,
		artistGroup: make([]uint8, artists),
		trackStart:  make([]uint32, artists+1),
		names:       make(map[uint32]string),
		niche:       make([][]uint32, len(groups)),
	}
	giants := max(20, artists/100)
	perGroup := (artists - giants) / (len(groups) - 1)
	first := 0
	for g := range groups {
		n := perGroup
		switch g {
		case 0:
			n = giants
		case len(groups) - 1:
			n = artists - first // the last group absorbs the rounding remainder
		}
		w.pools = append(w.pools, pool{
			first: uint32(first),
			ranks: newCDF(n, func(i int) float64 { return math.Pow(float64(i+1), -zipfExponent) }),
		})
		for a := first; a < first+n; a++ {
			w.artistGroup[a] = uint8(g)
		}
		w.nameArtists(g, first, n)
		first += n
	}
	for a := range artists {
		w.trackStart[a+1] = w.trackStart[a] + uint32(trackCount(a))
	}
	return w
}

// nameArtists puts the stars at the head of a pool and the niche artists at
// its tail, where plain popularity almost never reaches them.
func (w *World) nameArtists(g, first, n int) {
	stars := groups[g].stars
	if g == 0 {
		stars = giantNames
	}
	for i, name := range stars[:min(len(stars), n)] {
		w.names[uint32(first+i)] = name
	}
	for i, name := range groups[g].niche {
		id := uint32(first + n - 1 - i)
		w.names[id] = name
		w.niche[g] = append(w.niche[g], id)
	}
}

func (w *World) pick(r *rand.Rand, group int) uint32 {
	p := w.pools[group]
	return p.first + uint32(p.ranks.sample(r))
}

// pickTrack squares the draw to favour an artist's first tracks, so each has hits.
func (w *World) pickTrack(r *rand.Rand, artist uint32) uint32 {
	x := r.Float64()
	return w.trackStart[artist] + uint32(float64(w.trackCount(artist))*x*x)
}

func (w *World) trackCount(artist uint32) int {
	return int(w.trackStart[artist+1] - w.trackStart[artist])
}

func trackCount(artist int) int { return 3 + int(hash(uint64(artist))%18) }

func (w *World) ArtistName(id uint32) string {
	if name, ok := w.names[id]; ok {
		return name
	}
	return fmt.Sprintf("%s artist %d", groups[w.artistGroup[id]].name, id)
}

func (w *World) TrackName(id uint32) string { return fmt.Sprintf("track %d", id) }

// trackDuration is derived from the ID so a track always has the same length.
// Summing three uniform draws approximates a bell, giving a median near 3 minutes.
func trackDuration(track uint32) uint32 {
	h := hash(uint64(track))
	sum := float64(h&0xffff) + float64(h>>16&0xffff) + float64(h>>32&0xffff)
	z := (sum/65536 - 1.5) * 2
	return uint32(min(max(195_000*math.Exp(0.3*z), 45_000), 480_000))
}

// hash is splitmix64: a cheap, well-mixed function of the ID alone.
func hash(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}
