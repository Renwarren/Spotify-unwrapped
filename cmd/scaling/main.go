// Command scaling runs real workloads at 1 to N workers next to two ceilings:
// a loop that only does arithmetic (what the cores can give) and one that only
// streams memory (what the memory bus can give). A workload that follows the
// first is limited by cores, one that follows the second by memory.
//
// Run it with GOGC set (for example GOGC=100) so the result says what the
// collector was allowed to do; GOGC=off shows what it costs.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"unwrapped/internal/bench"
	"unwrapped/internal/embed"
	"unwrapped/internal/gen"
	"unwrapped/internal/pipeline"
	"unwrapped/internal/stories"
	"unwrapped/internal/twin"
)

func main() {
	var cfg gen.Config
	workloads := flag.String("workload", "alu,memory,stories,twin", "comma-separated: alu, memory, stories, twin")
	maxWorkers := flag.Int("max", runtime.NumCPU(), "largest worker count")
	reps := flag.Int("reps", 3, "runs per worker count; the median is reported")
	flag.Uint64Var(&cfg.Seed, "seed", 1, "random seed")
	flag.IntVar(&cfg.Users, "users", 200_000, "users for the stories workload")
	flag.IntVar(&cfg.Plays, "plays", 20_000_000, "plays for the stories workload")
	flag.Parse()

	fmt.Printf("GOGC=%q GOMAXPROCS=%d logical CPUs=%d\n", os.Getenv("GOGC"), runtime.GOMAXPROCS(0), runtime.NumCPU())
	for _, name := range strings.Split(*workloads, ",") {
		switch name {
		case "alu":
			run("alu: arithmetic only", *maxWorkers, *reps, aluWork())
		case "memory":
			run("memory: streaming reads only", *maxWorkers, *reps, memoryWork())
		case "stories":
			run("stories: partition by user", *maxWorkers, *reps, storiesWork(cfg))
		case "twin":
			run("twin: exact nearest twin", *maxWorkers, *reps, twinWork())
		default:
			log.Fatalf("unknown workload %q", name)
		}
	}
}

// run times fn at each worker count and prints speedup against one worker.
func run(title string, maxWorkers, reps int, fn func(workers int)) {
	fmt.Printf("\n%s\n%7s %10s %8s %10s %9s\n", title, "workers", "wall", "speedup", "efficiency", "gc cpu")
	var base time.Duration
	for w := 1; w <= maxWorkers; w++ {
		results := make([]bench.Result, reps)
		for i := range results {
			results[i] = bench.Measure(func() { fn(w) })
		}
		slices.SortFunc(results, func(a, b bench.Result) int { return int(a.Wall - b.Wall) })
		m := results[reps/2]
		if w == 1 {
			base = m.Wall
		}
		speedup := float64(base) / float64(m.Wall)
		fmt.Printf("%7d %10s %7.2fx %9.0f%% %9s\n", w, m.Wall.Round(time.Millisecond), speedup, speedup/float64(w)*100, m.GCCPU.Round(time.Millisecond))
	}
}

// spread runs fn(i, n) on n goroutines and waits for all of them.
func spread(n int, fn func(i, n int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(i, n)
		}()
	}
	wg.Wait()
}

// Results are added here so the compiler cannot discard the work being timed.
var sink atomic.Uint64

func aluWork() func(int) {
	const total = 2_000_000_000
	return func(workers int) {
		out := make([]uint64, workers)
		spread(workers, func(i, n int) {
			// A chain of dependent operations touches no memory, so only the core limits it.
			x := uint64(88172645463325252) + uint64(i)
			for range total / n {
				x ^= x << 13
				x ^= x >> 7
				x ^= x << 17
			}
			out[i] = x
		})
		sink.Add(out[0])
	}
}

func memoryWork() func(int) {
	data := make([]uint64, 1<<27) // 1 GiB, far beyond any cache
	for i := range data {
		data[i] = uint64(i)
	}
	const passes = 3
	return func(workers int) {
		out := make([]uint64, workers)
		spread(workers, func(i, n int) {
			var sum uint64
			part := data[len(data)*i/n : len(data)*(i+1)/n]
			for range passes {
				for _, v := range part {
					sum += v
				}
			}
			out[i] = sum
		})
		sink.Add(out[0])
	}
}

func storiesWork(cfg gen.Config) func(int) {
	d, err := gen.New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	// Generated once, outside the timing, so only aggregation is measured.
	events := slices.Collect(d.Events())
	rules := stories.Wrapped2026()
	return func(workers int) {
		sources := make([]pipeline.Source, workers)
		for i := range sources {
			sources[i] = slices.Values(events[len(events)*i/workers : len(events)*(i+1)/workers])
		}
		sink.Add(uint64(pipeline.PartitionByUser(sources, rules, workers).Counted))
	}
}

func twinWork() func(int) {
	// The size the exact-search rate in internal/project was measured at.
	d, err := gen.New(gen.Config{Seed: 1, Users: 100_000, Plays: 10_000_000})
	if err != nil {
		log.Fatal(err)
	}
	listeners := twin.Profiles(d.Events(), stories.Wrapped2026(), func(u uint32) int { return d.Users()[u].OffsetMinutes() })
	model, err := embed.Fit(embed.NewMatrix(listeners), embed.DefaultConfig())
	if err != nil {
		log.Fatal(err)
	}
	people := twin.PeopleFrom(d.Users())
	return func(workers int) {
		sink.Add(uint64(len(embed.NearestTwins(model, people, 1, workers))))
	}
}
