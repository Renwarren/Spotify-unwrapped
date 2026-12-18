// Command publish runs the pipeline over generated data and writes every
// eligible user's Wrapped to ScyllaDB: stories first, markers last.
package main

import (
	"context"
	"encoding/json/v2"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gocql/gocql"

	"unwrapped/internal/gen"
	"unwrapped/internal/publish"
	"unwrapped/internal/store"
	"unwrapped/internal/stories"
)

func main() {
	var cfg gen.Config
	host := flag.String("scylla", "127.0.0.1", "ScyllaDB host")
	version := flag.Int("version", 1, "version to publish; a higher one replaces the user's current report")
	writers := flag.Int("writers", 32, "concurrent writers")
	idsOut := flag.String("ids", "data/loadtest/ids.json", "write the user IDs that have a report here, for the load test")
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
	reports, err := publish.Build(d, stories.Wrapped2026(), cfg.Seed)
	if err != nil {
		log.Fatal(err)
	}
	var bytes int
	for _, r := range reports {
		for _, body := range r {
			bytes += len(body)
		}
	}
	fmt.Printf("built %d reports (%.1f KB each) in %s\n", len(reports), float64(bytes)/float64(len(reports))/1024, time.Since(start).Round(time.Millisecond))

	db, err := store.NewScylla(store.Options{Hosts: strings.Split(*host, ","), Consistency: gocql.One, Conns: 4, Timeout: 30 * time.Second})
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	stats, err := publish.Write(context.Background(), db, reports, *version, *writers)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("published %d users as version %d in %s (%.0f users/s)\n", stats.Users, *version, stats.Took.Round(time.Millisecond), float64(stats.Users)/stats.Took.Seconds())

	if err := os.MkdirAll(filepath.Dir(*idsOut), 0o755); err != nil {
		log.Fatal(err)
	}
	f, err := os.Create(*idsOut)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := json.MarshalWrite(f, reports.Users()); err != nil {
		log.Fatal(err)
	}
}
