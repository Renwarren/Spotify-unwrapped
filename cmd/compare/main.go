// Command compare runs both Audio Twin methods on the same generated listeners:
// method A's pairs of artists, with every way of choosing them, and method B's
// nearest vector. It prints how well each recovers the planted structure, how
// evenly it shares out the twin choices, and what it costs.
package main

import (
	"flag"
	"fmt"
	"log"
	"runtime"
	"time"

	"unwrapped/internal/embed"
	"unwrapped/internal/gen"
	"unwrapped/internal/stories"
	"unwrapped/internal/twin"
)

func main() {
	var cfg gen.Config
	fit := embed.DefaultConfig()
	flag.Uint64Var(&cfg.Seed, "seed", 1, "random seed")
	flag.IntVar(&cfg.Users, "users", 100_000, "number of users")
	flag.IntVar(&cfg.Plays, "plays", 10_000_000, "approximate total plays")
	flag.IntVar(&cfg.Artists, "artists", 0, "number of artists (0 derives it from plays)")
	flag.IntVar(&fit.Factors, "factors", fit.Factors, "length of each vector")
	flag.Parse()

	d, err := gen.New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	listeners := twin.Profiles(d.Events(), stories.Wrapped2026(), func(u uint32) int { return d.Users()[u].OffsetMinutes() })
	people := twin.PeopleFrom(d.Users())
	ctx := twin.NewContext(listeners, d.GenreRows())

	start := time.Now()
	model, err := embed.Fit(embed.NewMatrix(listeners), fit)
	if err != nil {
		log.Fatal(err)
	}
	fitTime := time.Since(start)

	c := &comparison{d: d, people: people}
	fmt.Printf("%d eligible listeners; vectors of %d numbers fitted in %s\n\n", len(listeners), fit.Factors, fitTime.Round(time.Millisecond))
	c.header()

	type definition struct {
		name     string
		core     twin.Core
		distinct twin.Distinct
	}
	central, centralFloor, farthest := model.CoreCentral(0), model.CoreCentral(20), model.DistinctFarthest(0.02)
	var adults []twin.Key
	for _, def := range []definition{
		{"A: top / tf-idf", twin.CoreTop, twin.DistinctTFIDF},
		{"A: top / off-genre", twin.CoreTop, twin.DistinctOffGenre},
		{"A: top / farthest", twin.CoreTop, farthest},
		{"A: central / off-genre", central, twin.DistinctOffGenre},
		{"A: central>=20 / off-genre", centralFloor, twin.DistinctOffGenre},
		{"A: central>=20 / farthest", centralFloor, farthest},
	} {
		start := time.Now()
		keys := twin.Keys(listeners, people, ctx, def.core, def.distinct)
		twins := twin.Match(keys, people, cfg.Seed)
		c.row(def.name, keys, twins, time.Since(start))
		adults = keys
	}

	start = time.Now()
	neighbors := embed.NearestTwins(model, people, 20, runtime.GOMAXPROCS(0))
	var nearest []twin.Twin
	for i, ns := range neighbors {
		if len(ns) > 0 {
			nearest = append(nearest, twin.Twin{User: model.Users[i], Twin: ns[0].User, Round: 1})
		}
	}
	c.row("B: nearest vector (exact)", adults, nearest, time.Since(start))

	pairs := embed.PairMutually(model.Users, neighbors)
	var mutual []twin.Twin
	var pairSim, oneWaySim float64
	for _, p := range pairs {
		mutual = append(mutual, twin.Twin{User: p.A, Twin: p.B, Round: 1}, twin.Twin{User: p.B, Twin: p.A, Round: 1})
		pairSim += float64(p.Sim)
	}
	c.row("B: forced mutual pairs", adults, mutual, time.Since(start))

	paired := map[uint32]bool{}
	for _, p := range pairs {
		paired[p.A], paired[p.B] = true, true
	}
	var n int
	for i, ns := range neighbors {
		if paired[model.Users[i]] && len(ns) > 0 {
			oneWaySim += float64(ns[0].Sim)
			n++
		}
	}
	fmt.Printf("\nforcing two-way twins pairs %.1f%% of listeners; the pairs have mean cosine %.3f against %.3f for the same listeners' one-way twins\n",
		100*float64(2*len(pairs))/float64(len(adults)), pairSim/float64(len(pairs)), oneWaySim/float64(n))
	fmt.Printf("\ncost: method A is the time in its row (profiles shared); method B adds the %s vector fit to its row's search\n", fitTime.Round(time.Millisecond))
}

type comparison struct {
	d      *gen.Dataset
	people []twin.Person
}

func (c *comparison) header() {
	fmt.Printf("%-26s %8s %-13s %8s %8s %8s %8s %6s %8s %9s %9s\n",
		"method", "matched", "round 1/2/3", "mutual", "never", "top 1%", "most", "taste", "CA/FR>CM", "superfans", "time")
	fmt.Printf("%-26s %8s %-13s %8s %8s %8s %8s %6s %8s %9s %9s\n",
		"", "", "", "", "chosen", "share", "chosen", "", "(base)", "together", "")
}

func (c *comparison) row(name string, adults []twin.Key, twins []twin.Twin, took time.Duration) {
	taste := func(u uint32) int { return c.d.Users()[u].GroupIndex() }
	s := twin.Summarize(adults, twins, taste)
	spread := twin.SpreadOf(len(adults), twins)
	toCM, base := c.cameroonFlow(adults, twins)
	rounds := "-"
	if s.ByRound[1]+s.ByRound[2] > 0 || s.ByRound[0] > 0 && name[0] == 'A' {
		rounds = fmt.Sprintf("%.0f/%.0f/%.0f%%", pct(s.ByRound[0], s.Users), pct(s.ByRound[1], s.Users), pct(s.ByRound[2], s.Users))
	}
	fmt.Printf("%-26s %7.1f%% %-13s %7.1f%% %7.1f%% %7.1f%% %8d %5.0f%% %3.0f%% (%2.0f%%) %8.0f%% %9s\n",
		name, pct(s.Matched, s.Users), rounds, pct(s.Mutual, max(s.Matched, 1)), 100*spread.NeverChosen, 100*spread.Top1PctShare, spread.MostChosen,
		100*s.SameTaste, 100*toCM, 100*base, 100*c.superfansTogether(twins), took.Round(time.Millisecond))
}

func pct(n, of int) float64 { return 100 * float64(n) / float64(of) }

// cameroonFlow looks at listeners whose main taste is Cameroonian urban but who
// live in Canada or France: how many were matched with someone in Cameroon, and
// how many would be if they had picked at random among the other listeners of
// that taste outside their own country.
func (c *comparison) cameroonFlow(adults []twin.Key, twins []twin.Twin) (share, baseline float64) {
	users := c.d.Users()
	inCM, outside := map[string]int{}, map[string]int{}
	total := 0
	// The pool is the listeners twins are drawn from: eligible adults.
	for _, k := range adults {
		u := &users[k.User]
		if u.Groups[0] == "cameroonian-urban" {
			total++
			outside[u.Country]++
			if u.Country == "CM" {
				inCM[u.Country]++
			}
		}
	}
	var asked, hit int
	var expected float64
	for _, t := range twins {
		u := &users[t.User]
		if u.Groups[0] != "cameroonian-urban" || (u.Country != "CA" && u.Country != "FR") {
			continue
		}
		asked++
		if users[t.Twin].Country == "CM" {
			hit++
		}
		expected += float64(inCM["CM"]) / float64(total-outside[u.Country])
	}
	if asked == 0 {
		return 0, 0
	}
	return float64(hit) / float64(asked), expected / float64(asked)
}

// superfansTogether is the share of superfans whose twin is a fan of the same
// niche artist.
func (c *comparison) superfansTogether(twins []twin.Twin) float64 {
	users := c.d.Users()
	var fans, together int
	for _, t := range twins {
		if f := users[t.User].Superfan; f != "" {
			fans++
			if users[t.Twin].Superfan == f {
				together++
			}
		}
	}
	if fans == 0 {
		return 0
	}
	return float64(together) / float64(fans)
}
