// Command embed fits listener vectors on generated data and writes them as
// NumPy files for the Python nearest-neighbour experiments.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"unwrapped/internal/embed"
	"unwrapped/internal/gen"
	"unwrapped/internal/stories"
	"unwrapped/internal/twin"
)

func main() {
	var cfg gen.Config
	fit := embed.DefaultConfig()
	out := flag.String("out", "data/embeddings", "output directory")
	flag.Uint64Var(&cfg.Seed, "seed", 1, "random seed")
	flag.IntVar(&cfg.Users, "users", 100_000, "number of users")
	flag.IntVar(&cfg.Plays, "plays", 10_000_000, "approximate total plays")
	flag.IntVar(&cfg.Artists, "artists", 0, "number of artists (0 derives it from plays)")
	flag.IntVar(&fit.Factors, "factors", fit.Factors, "length of each vector")
	flag.IntVar(&fit.Iterations, "iterations", fit.Iterations, "rounds of alternating updates")
	flag.Parse()

	d, err := gen.New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	listeners := twin.Profiles(d.Events(), stories.Wrapped2026(), func(u uint32) int { return d.Users()[u].OffsetMinutes() })
	matrix := embed.NewMatrix(listeners)
	fmt.Printf("%d eligible listeners, %d artists, %d listener-artist pairs\n", len(matrix.Users), len(matrix.Artists), matrix.Nonzeros())

	start := time.Now()
	model, err := embed.Fit(matrix, fit)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("fitted %d factors in %s; loss %.4g after the first iteration, %.4g after the last\n",
		fit.Factors, time.Since(start).Round(time.Millisecond), model.Loss[0], model.Loss[len(model.Loss)-1])

	if err := write(*out, d, model); err != nil {
		log.Fatal(err)
	}
	fmt.Println("wrote", *out)
}

// write saves the vectors with what Python needs to search them: the country
// and age, to apply the matching rules, and the taste group, to judge the result.
func write(dir string, d *gen.Dataset, m embed.Model) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	people := twin.PeopleFrom(d.Users())
	country := make([]uint8, len(m.Users))
	age := make([]uint8, len(m.Users))
	taste := make([]uint8, len(m.Users))
	for i, u := range m.Users {
		country[i], age[i], taste[i] = people[u].Country, people[u].Age, uint8(d.Users()[u].GroupIndex())
	}

	files := []struct {
		name string
		save func(f *os.File) error
	}{
		{"users.npy", func(f *os.File) error { return embed.WriteNPY(f, []int{len(m.Users), m.K}, m.User) }},
		{"user_ids.npy", func(f *os.File) error { return embed.WriteNPY(f, []int{len(m.Users)}, m.Users) }},
		{"country.npy", func(f *os.File) error { return embed.WriteNPY(f, []int{len(country)}, country) }},
		{"age.npy", func(f *os.File) error { return embed.WriteNPY(f, []int{len(age)}, age) }},
		{"taste.npy", func(f *os.File) error { return embed.WriteNPY(f, []int{len(taste)}, taste) }},
		{"artists.npy", func(f *os.File) error { return embed.WriteNPY(f, []int{len(m.Artists), m.K}, m.Item) }},
		{"artist_ids.npy", func(f *os.File) error { return embed.WriteNPY(f, []int{len(m.Artists)}, m.Artists) }},
	}
	for _, file := range files {
		f, err := os.Create(filepath.Join(dir, file.name))
		if err != nil {
			return err
		}
		err = file.save(f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return fmt.Errorf("%s: %w", file.name, err)
		}
	}
	return nil
}
