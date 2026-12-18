// Command twin runs Audio Twin on generated data with each way of choosing the
// two artists, and prints how they compare.
package main

import (
	"flag"
	"fmt"
	"log"
	"time"

	"unwrapped/internal/gen"
	"unwrapped/internal/stories"
	"unwrapped/internal/twin"
)

func main() {
	var cfg gen.Config
	flag.Uint64Var(&cfg.Seed, "seed", 1, "random seed")
	flag.IntVar(&cfg.Users, "users", 100_000, "number of users")
	flag.IntVar(&cfg.Plays, "plays", 10_000_000, "approximate total plays")
	flag.IntVar(&cfg.Artists, "artists", 0, "number of artists (0 derives it from plays)")
	flag.Parse()

	d, err := gen.New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	start := time.Now()
	listeners := twin.Profiles(d.Events(), stories.Wrapped2026(), func(u uint32) int { return d.Users()[u].OffsetMinutes() })
	people := twin.PeopleFrom(d.Users())
	ctx := twin.NewContext(listeners, d.GenreRows())
	fmt.Printf("%d users, %d eligible, profiles built in %s\n\n", cfg.Users, len(listeners), time.Since(start).Round(time.Millisecond))

	cores := []struct {
		name string
		fn   twin.Core
	}{{"top minutes", twin.CoreTop}, {"steadiest", twin.CoreSteady}}
	distincts := []struct {
		name string
		fn   twin.Distinct
	}{{"tf-idf", twin.DistinctTFIDF}, {"off-genre", twin.DistinctOffGenre}}

	fmt.Printf("%-24s %8s %8s %7s %7s %9s %8s %9s\n", "core / distinct", "matched", "exact", "bucket", "alone", "mutual", "max", "same")
	fmt.Printf("%-24s %8s %8s %7s %7s %9s %8s %9s\n", "", "", "pair", "max", "", "", "chosen", "taste")
	var example struct {
		keys  []twin.Key
		twins []twin.Twin
	}
	for _, c := range cores {
		for _, dd := range distincts {
			keys := twin.Keys(listeners, people, ctx, c.fn, dd.fn)
			twins := twin.Match(keys, people, cfg.Seed)
			s := twin.Summarize(keys, twins, func(u uint32) int { return d.Users()[u].GroupIndex() })
			pct := func(n int) string { return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(s.Users)) }
			fmt.Printf("%-24s %8s %8s %7d %7s %9s %8d %5.0f%% (%.0f%%)\n", c.name+" / "+dd.name,
				pct(s.Matched), pct(s.ByRound[0]), s.LargestBucket, pct(s.InSingleton), pct(s.Mutual), s.MaxChosen, 100*s.SameTaste, 100*s.Baseline)
			if c.name == "top minutes" && dd.name == "off-genre" {
				example.keys, example.twins = keys, twins
			}
		}
	}
	fmt.Println("\nmatched: got a twin in any round; exact pair: got one with both artists the same;")
	fmt.Println("bucket max: listeners sharing the biggest pair; alone: nobody else has their pair;")
	fmt.Println("mutual: the twin chose them back; max chosen: most listeners that picked one person;")
	fmt.Println("same taste: twins sharing a main taste group (two random listeners share the bracket).")

	byUser := map[uint32]twin.Listener{}
	for _, l := range listeners {
		byUser[l.User] = l
	}
	if len(example.twins) > 0 {
		tw := example.twins[len(example.twins)/2]
		r := twin.RevealFor(people[tw.Twin], byUser[tw.Twin].PeakHour, 0)
		u, other := d.Users()[tw.User], d.Users()[tw.Twin]
		fmt.Printf("\nexample (round %d): user %d in %s is matched with a listener in %s, %s; they usually listen in the %s; sign %s\n",
			tw.Round, u.ID, u.City+", "+u.Country, other.City, other.Country, r.TimeOfDay, r.Sign)
	}
}
