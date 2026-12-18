// Package launch models how many people have opened their Wrapped over time and
// replays that through the counter designs. The model is a launch spike plus a
// slower tail, fitted to three readings of the in-app counter.
package launch

import (
	"errors"
	"math"
	"math/rand/v2"
	"time"

	"unwrapped/internal/counter"
)

// Reading is the counter as seen on a phone at one moment.
type Reading struct {
	At     time.Time
	Opened int64
}

// December has no daylight saving, so a fixed offset is Eastern time here.
var eastern = time.FixedZone("EST", -5*3600)

// Readings are the three counter values written down in the README.
var Readings = [3]Reading{
	{time.Date(2026, 12, 2, 23, 17, 0, 0, eastern), 198_812_962},
	{time.Date(2026, 12, 3, 21, 35, 0, 0, eastern), 259_260_138},
	{time.Date(2026, 12, 18, 12, 43, 0, 0, eastern), 342_288_599},
}

// PerSecondAtSecondReading is how fast the counter moved in the 7.5 second
// screen recording made on December 3.
const PerSecondAtSecondReading = 600

// Curve is the rate of opens, in opens per hour, as two decaying exponentials:
// a launch spike and a slower tail. Times are hours since launch.
type Curve struct{ A1, Tau1, A2, Tau2 float64 }

func (c Curve) Rate(h float64) float64 {
	return c.A1*math.Exp(-h/c.Tau1) + c.A2*math.Exp(-h/c.Tau2)
}

// Opened is how many people have opened their Wrapped h hours after launch.
func (c Curve) Opened(h float64) float64 {
	return c.A1*c.Tau1*(1-math.Exp(-h/c.Tau1)) + c.A2*c.Tau2*(1-math.Exp(-h/c.Tau2))
}

// Fit chooses the curve that hits the first two readings and the observed
// speed at the second, for a launch at the given moment and a spike that
// decays with time constant tau1 (hours). The third reading is left out, so
// it can be predicted and checked.
//
// Nothing observed says how fast the spike decayed, so tau1 is an assumption.
// With a longer spike the first day's total can be explained by a huge tail,
// and Fit then reports that there is no stable answer.
func Fit(launch time.Time, tau1 float64) (Curve, error) {
	h1 := Readings[0].At.Sub(launch).Hours()
	h2 := Readings[1].At.Sub(launch).Hours()
	if h1 <= 0 {
		return Curve{}, errors.New("launch must come before the first reading")
	}
	rate2 := float64(PerSecondAtSecondReading) * 3600
	n1, n2 := float64(Readings[0].Opened), float64(Readings[1].Opened)

	// For a trial tail time constant, the speed at the second reading and the
	// total at the first reading fix both amplitudes; what is left over is how
	// far the total at the second reading is from the observed one.
	solve := func(tau2 float64) (c Curve, miss float64) {
		spikeLeft := math.Exp(-h2 / tau1)
		growth := math.Exp(h2 / tau2)
		spikeUntil1 := tau1 * (1 - math.Exp(-h1/tau1))
		tailUntil1 := tau2 * (1 - math.Exp(-h1/tau2))
		a1 := (n1 - rate2*growth*tailUntil1) / (spikeUntil1 - spikeLeft*growth*tailUntil1)
		c = Curve{A1: a1, Tau1: tau1, A2: (rate2 - a1*spikeLeft) * growth, Tau2: tau2}
		return c, c.Opened(h2) - n2
	}
	const lo, hi = 5.0, 2000.0
	a, b := lo, hi
	_, missA := solve(a)
	_, missB := solve(b)
	if missA*missB > 0 {
		return Curve{}, errors.New("launch: no tail decay time fits the readings")
	}
	for range 200 {
		mid := (a + b) / 2
		if _, miss := solve(mid); miss*missA <= 0 {
			b = mid
		} else {
			a = mid
		}
	}
	c, _ := solve((a + b) / 2)
	// A tail that decays over months is the fit giving up, not an answer.
	if c.A1 <= 0 || c.A2 <= 0 || c.Tau2 > 0.9*hi {
		return Curve{}, errors.New("launch: no stable fit; the spike is too slow to separate from the tail")
	}
	return c, nil
}

// Simulate draws the opens in each second after launch: a Poisson count around
// the curve's expected number. It returns one count per second.
func Simulate(c Curve, seconds int, seed uint64) []int32 {
	r := rand.New(rand.NewPCG(seed, seed^0x6c61756e6368))
	opens := make([]int32, seconds)
	for s := range opens {
		mean := c.Opened(float64(s+1)/3600) - c.Opened(float64(s)/3600)
		opens[s] = int32(poisson(r, mean))
	}
	return opens
}

// poisson samples a count. Large means are normal to within a rounding error
// that does not matter here.
func poisson(r *rand.Rand, mean float64) int {
	if mean >= 30 {
		return max(0, int(math.Round(mean+math.Sqrt(mean)*r.NormFloat64())))
	}
	limit, product, n := math.Exp(-mean), 1.0, 0
	for {
		product *= r.Float64()
		if product <= limit {
			return n
		}
		n++
	}
}

// Replay adds each second's opens to total and, when refresh says so, refreshes
// the cached view. It returns what a screen reading the view would have shown at
// the end of each second. Opens are spread over the counter's shards.
func Replay(opens []int32, total counter.Counter, view *counter.Cached, refresh func(second int) bool) []int64 {
	shown := make([]int64, len(opens))
	for s, n := range opens {
		// A request lands on any shard, so split the second's opens over a few.
		for part := range 8 {
			total.Add(int64(n)/8+boolToInt(part < int(n)%8), s*8+part)
		}
		if refresh(s) {
			view.Refresh()
		}
		shown[s] = view.Value()
	}
	return shown
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
