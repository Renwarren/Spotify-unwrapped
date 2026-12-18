package main

import (
	"flag"
	"fmt"
	"log"
	"time"

	"unwrapped/internal/gen"
)

func main() {
	var (
		cfg    gen.Config
		out    = flag.String("out", "data/gen", "output directory")
		format = flag.String("format", string(gen.FormatBinary), "plays format: bin or jsonl")
	)
	flag.Uint64Var(&cfg.Seed, "seed", 1, "random seed; the same seed gives the same data")
	flag.IntVar(&cfg.Users, "users", 10_000, "number of users")
	flag.IntVar(&cfg.Plays, "plays", 1_000_000, "approximate total plays")
	flag.IntVar(&cfg.Artists, "artists", 0, "number of artists (0 derives it from users)")
	flag.Parse()

	d, err := gen.New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	start := time.Now()
	n, err := d.Write(*out, gen.Format(*format))
	if err != nil {
		log.Fatal(err)
	}
	elapsed := time.Since(start)
	fmt.Printf("wrote %d plays for %d users to %s in %s (%.0f plays/s)\n",
		n, cfg.Users, *out, elapsed.Round(time.Millisecond), float64(n)/elapsed.Seconds())
}
