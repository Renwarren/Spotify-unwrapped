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
	version := flag.String("version", "v0", "pipeline version: v0 (strings) or v1 (integer IDs)")
	flag.Uint64Var(&cfg.Seed, "seed", 1, "random seed")
	flag.IntVar(&cfg.Users, "users", 100_000, "number of users")
	flag.IntVar(&cfg.Plays, "plays", 10_000_000, "approximate total plays")
	flag.IntVar(&cfg.Artists, "artists", 0, "number of artists (0 derives it from plays)")
	flag.Parse()

	d, err := gen.New(cfg)
	if err != nil {
		log.Fatal(err)
	}

	var run func() summary
	switch *version {
	case "v0":
		// Built before measuring, so name tables are not charged to the pipeline.
		plays := d.Plays()
		run = func() summary {
			res, err := stories.Compute(plays, stories.Wrapped2026())
			if err != nil {
				log.Fatal(err)
			}
			return summary{res.Plays, res.Counted, len(res.Reports), res.Ineligible}
		}
	case "v1":
		run = func() summary {
			res := stories.ComputeIDs(d.Events(), stories.Wrapped2026())
			return summary{res.Events, res.Counted, len(res.Reports), res.Ineligible}
		}
	default:
		log.Fatalf("unknown version %q", *version)
	}

	var sum summary
	m := bench.Measure(func() { sum = run() })

	fmt.Printf("%s  users=%d plays=%d\n", *version, cfg.Users, sum.plays)
	fmt.Printf("    wall=%s  plays/s=%.0f\n", m.Wall.Round(time.Millisecond), float64(sum.plays)/m.Wall.Seconds())
	fmt.Printf("    peak heap=%d MiB  gcs=%d  gc cpu=%s\n", m.PeakHeap>>20, m.GCs, m.GCCPU.Round(time.Millisecond))
	fmt.Printf("    eligible=%d  ineligible=%d  counted plays=%d\n", sum.eligible, sum.ineligible, sum.counted)
}

type summary struct{ plays, counted, eligible, ineligible int }
