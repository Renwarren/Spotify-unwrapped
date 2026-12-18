// Command bench runs a pipeline version over generated data and reports where
// it spends time and memory.
package main

import (
	"flag"
	"fmt"
	"log"
	"time"

	"unwrapped/internal/bench"
	"unwrapped/internal/gen"
	"unwrapped/internal/stories"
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
	// Built before measuring, so name tables are not charged to the pipeline.
	plays := d.Plays()

	var res stories.Result
	m := bench.Measure(func() {
		res, err = stories.Compute(plays, stories.Wrapped2026())
	})
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("v0  users=%d plays=%d\n", cfg.Users, res.Plays)
	fmt.Printf("    wall=%s  plays/s=%.0f\n", m.Wall.Round(time.Millisecond), float64(res.Plays)/m.Wall.Seconds())
	fmt.Printf("    peak heap=%d MiB  gcs=%d  gc cpu=%s\n",
		m.PeakHeap>>20, m.GCs, m.GCCPU.Round(time.Millisecond))
	fmt.Printf("    eligible=%d  ineligible=%d  counted plays=%d\n", len(res.Reports), res.Ineligible, res.Counted)
}
