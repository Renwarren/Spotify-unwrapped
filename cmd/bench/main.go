// Command bench runs a pipeline version over generated data and reports where
// it spends time and memory.
package main

import (
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"runtime"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"unwrapped/internal/bench"
	"unwrapped/internal/distinct"
	"unwrapped/internal/fans"
	"unwrapped/internal/gen"
	"unwrapped/internal/hll"
	"unwrapped/internal/joins"
	"unwrapped/internal/model"
	"unwrapped/internal/pipeline"
	"unwrapped/internal/stories"
)

type summary struct{ plays, counted, eligible, ineligible int }

func main() {
	var cfg gen.Config
	version := flag.String("version", "v0", "v0 (strings), v1 (integer IDs), v2 (daily rollups), fans (top-fan ranking), joins (top genres), distinct (distinct counting), or a parallel design: shared, sharded, partitioned")
	workersFlag := flag.String("workers", "1", "comma-separated worker counts for the parallel designs, e.g. 1,2,4,8,12")
	preload := flag.Bool("preload", true, "generate events before measuring, so v1 and the parallel designs are timed on aggregation alone")
	cpuProfile := flag.String("cpuprofile", "", "write a CPU profile to this file")
	mutexProfile := flag.String("mutexprofile", "", "write a mutex contention profile to this file")
	flag.Uint64Var(&cfg.Seed, "seed", 1, "random seed")
	flag.IntVar(&cfg.Users, "users", 100_000, "number of users")
	flag.IntVar(&cfg.Plays, "plays", 10_000_000, "approximate total plays")
	flag.IntVar(&cfg.Artists, "artists", 0, "number of artists (0 derives it from plays)")
	flag.Parse()

	d, err := gen.New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	stop := startProfiles(*cpuProfile, *mutexProfile)
	defer stop()

	// Generated once, outside the measured region, and shared by every run.
	var events []model.Event
	if *preload && *version != "v0" {
		events = slices.Collect(d.Events())
	}
	in := input{d: d, events: events}

	switch *version {
	case "v0", "v1":
		report(*version, cfg, 0, measure(serial(in, *version)), 0)
	case "v2":
		runRollups(in)
	case "fans":
		runFans(in, parseWorkers(*workersFlag))
	case "joins":
		runJoins(in, parseWorkers(*workersFlag))
	case "distinct":
		runDistinct(in, parseWorkers(*workersFlag))
	case "shared", "sharded", "partitioned":
		sweep(in, cfg, *version, parseWorkers(*workersFlag))
	default:
		log.Fatalf("unknown version %q", *version)
	}
}

// runDistinct counts distinct listener-song pairs exactly and by sketch, then
// shows how the sketch's error depends on the precision and the true count.
func runDistinct(in input, workers []int) {
	events := in.events
	if !in.preloaded() {
		events = slices.Collect(in.d.Events())
	}
	const precision = 14
	for _, w := range workers {
		chunks := distinct.Chunks(events, w)
		var exact distinct.Result
		m := bench.Measure(func() { exact = distinct.Exact(chunks, distinct.UserTrack) })
		fmt.Printf("%d plays, %.0f distinct listener-song pairs\n", len(events), exact.Count)
		fmt.Printf("%-22s x1   wall=%-7s peak heap=%5d MiB  moved=%8.2f MiB\n", "exact, one set", m.Wall.Round(time.Millisecond), m.PeakHeap>>20, 0.0)

		var sharded distinct.Result
		m = bench.Measure(func() { sharded = distinct.ShardedExact(chunks, distinct.UserTrack, w) })
		fmt.Printf("%-22s x%-3d wall=%-7s peak heap=%5d MiB  moved=%8.2f MiB\n", "exact, sharded sets", w, m.Wall.Round(time.Millisecond), m.PeakHeap>>20, float64(sharded.BytesMoved)/(1<<20))

		var sketch distinct.Result
		var err error
		m = bench.Measure(func() { sketch, err = distinct.Sketch(chunks, distinct.UserTrack, precision) })
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%-22s x%-3d wall=%-7s peak heap=%5d MiB  moved=%8.2f MiB  estimate %.0f (%+.2f%%)\n",
			"HyperLogLog p=14", w, m.Wall.Round(time.Millisecond), m.PeakHeap>>20, float64(sketch.BytesMoved)/(1<<20),
			sketch.Count, (sketch.Count-exact.Count)/exact.Count*100)
	}

	fmt.Println("\nerror of one sketch by true count and precision (standard error in brackets):")
	precisions := []uint8{10, 12, 14, 16}
	fmt.Printf("%12s", "distinct")
	for _, p := range precisions {
		s, _ := hll.New(p)
		fmt.Printf("  p=%d (%.2f%%, %d KiB)", p, s.StdError()*100, s.Bytes()>>10)
	}
	fmt.Println()
	r := rand.New(rand.NewPCG(7, 7))
	for _, n := range []int{1_000, 10_000, 100_000, 1_000_000, 10_000_000} {
		fmt.Printf("%12d", n)
		sketches := make([]*hll.Sketch, len(precisions))
		for i, p := range precisions {
			sketches[i], _ = hll.New(p)
		}
		for range n {
			k := r.Uint64()
			for _, s := range sketches {
				s.Add(k)
			}
		}
		for i, s := range sketches {
			fmt.Printf("  %*s", 18+len(fmt.Sprint(precisions[i]))-1, fmt.Sprintf("%+.2f%%", (s.Estimate()-float64(n))/float64(n)*100))
		}
		fmt.Println()
	}
}

// runJoins times the three ways to join listeners' artists to the genre
// catalogue. SMB is shown in two parts: laying the data out once, and the join.
func runJoins(in input, workers []int) {
	events := in.events
	if !in.preloaded() {
		events = slices.Collect(in.d.Events())
	}
	_, entries := stories.ComputeIDsWithArtists(slices.Values(events), stories.Wrapped2026())
	catalog := in.d.GenreRows()
	const topN = 5
	fmt.Printf("%d listener-artist entries, %d catalogue rows\n", len(entries), len(catalog))

	var res joins.Result
	var st joins.Stats
	line := func(name string, w int, m bench.Result) {
		fmt.Printf("%-24s x%-3d wall=%-7s moved=%6.1f MiB  peak heap=%d MiB\n",
			name, w, m.Wall.Round(time.Millisecond), float64(st.BytesMoved)/(1<<20), m.PeakHeap>>20)
	}
	for _, w := range workers {
		byUser := joins.PartitionByUser(entries, w)
		line("broadcast hash", w, bench.Measure(func() { res, st = joins.Broadcast(byUser, catalog, topN) }))
		line("shuffle hash", w, bench.Measure(func() { res, st = joins.ShuffleHash(byUser, catalog, topN) }))

		var buckets joins.Buckets
		line("sort-merge-bucket, prepare", w, bench.Measure(func() { buckets, st = joins.PrepareSMB(byUser, catalog) }))
		line("sort-merge-bucket, join", w, bench.Measure(func() { res, st = joins.SortMergeBucket(buckets, topN) }))
	}
	fmt.Printf("top genres computed for %d users\n", len(res))
}

var fanDesigns = []struct {
	name string
	span func(entries []stories.ArtistMs, workers int) fans.Span
}{
	{"by artist", func(_ []stories.ArtistMs, w int) fans.Span { return fans.ByArtist(w) }},
	{"split all", func(_ []stories.ArtistMs, w int) fans.Span { return fans.SplitAll(w) }},
	{"split hot", fans.SplitHot},
}

// runFans times the top-fan ranking per design, then shows how unevenly each
// design would spread the entries over many more partitions than this laptop
// has threads, which is where a popular artist starts to hurt.
func runFans(in input, workers []int) {
	events := in.events
	if !in.preloaded() {
		events = slices.Collect(in.d.Events())
	}
	res, entries := stories.ComputeIDsWithArtists(slices.Values(events), stories.Wrapped2026())
	queries := fans.QueriesFrom(res)
	fmt.Printf("%d listener-artist entries from %d eligible users, %d standings asked for\n",
		len(entries), len(res.Reports), len(queries))

	for _, w := range workers {
		for _, d := range fanDesigns {
			span := d.span(entries, w)
			m := bench.Measure(func() { fans.Rank(entries, queries, w, span) })
			fmt.Printf("%-10s x%-3d wall=%s  peak heap=%d MiB  busiest worker holds %.2fx the average\n",
				d.name, w, m.Wall.Round(time.Millisecond), m.PeakHeap>>20, imbalance(entries, w, span))
		}
	}

	fmt.Println("busiest partition against the average, by number of partitions:")
	for _, p := range []int{12, 128, 1024, 8192} {
		fmt.Printf("  %5d partitions:", p)
		for _, d := range fanDesigns {
			fmt.Printf("  %s %.1fx", d.name, imbalance(entries, p, d.span(entries, p)))
		}
		fmt.Println()
	}
}

func imbalance(entries []stories.ArtistMs, partitions int, span fans.Span) float64 {
	loads := fans.Loads(entries, partitions, span)
	return float64(slices.Max(loads)) / (float64(len(entries)) / float64(partitions))
}

// runRollups times the two phases of v2 apart: the daily jobs, which run all
// year, and the final job, which is all that is left to do after the cutoff.
func runRollups(in input) {
	rules := stories.Wrapped2026()
	events := in.d.Events()
	if in.preloaded() {
		events = slices.Values(in.events)
	}

	var r stories.Rollup
	daily := bench.Measure(func() { r = stories.RollUp(events, rules.MinPlayMs) })
	var streams int
	for _, s := range r.Songs {
		streams += int(s.Streams)
	}
	rawBytes := streams * int(unsafe.Sizeof(model.Event{}))
	fmt.Printf("v2 daily jobs  wall=%s  peak heap=%d MiB  gc cpu=%s\n",
		daily.Wall.Round(time.Millisecond), daily.PeakHeap>>20, daily.GCCPU.Round(time.Millisecond))
	fmt.Printf("               %d plays became %d song-days in %d user-days: %d MiB instead of %d MiB (%.2fx smaller)\n",
		streams, len(r.Songs), len(r.Days), r.Bytes()>>20, rawBytes>>20, float64(rawBytes)/float64(r.Bytes()))

	var res stories.ResultID
	final := bench.Measure(func() {
		var err error
		if res, err = stories.FromRollups(r, rules); err != nil {
			log.Fatal(err)
		}
	})
	fmt.Printf("v2 final job   wall=%s  peak heap=%d MiB  gc cpu=%s  eligible=%d\n",
		final.Wall.Round(time.Millisecond), final.PeakHeap>>20, final.GCCPU.Round(time.Millisecond), len(res.Reports))
}

// input is the data a run reads: preloaded events, or the generator itself.
type input struct {
	d      *gen.Dataset
	events []model.Event
}

func (in input) preloaded() bool { return in.events != nil }

// sources splits the input into n independent streams.
func (in input) sources(n int) []pipeline.Source {
	sources := make([]pipeline.Source, n)
	for i := range sources {
		if in.preloaded() {
			lo, hi := len(in.events)*i/n, len(in.events)*(i+1)/n
			sources[i] = slices.Values(in.events[lo:hi])
		} else {
			// One generator stripe per source, so reading scales with the workers too.
			sources[i] = in.d.EventsStripe(i, n)
		}
	}
	return sources
}

func serial(in input, version string) func() summary {
	if version == "v0" {
		// Built before measuring, so name tables are not charged to the pipeline.
		plays := in.d.Plays()
		return func() summary {
			res, err := stories.Compute(plays, stories.Wrapped2026())
			if err != nil {
				log.Fatal(err)
			}
			return summary{res.Plays, res.Counted, len(res.Reports), res.Ineligible}
		}
	}
	events := in.d.Events()
	if in.preloaded() {
		events = slices.Values(in.events)
	}
	return func() summary {
		res := stories.ComputeIDs(events, stories.Wrapped2026())
		return summary{res.Events, res.Counted, len(res.Reports), res.Ineligible}
	}
}

func parallel(in input, version string, workers int) func() summary {
	designs := map[string]func([]pipeline.Source, stories.Rules, int) stories.ResultID{
		"shared":      pipeline.SharedMap,
		"sharded":     pipeline.ShardedMaps,
		"partitioned": pipeline.PartitionByUser,
	}
	return func() summary {
		res := designs[version](in.sources(workers), stories.Wrapped2026(), workers)
		return summary{res.Events, res.Counted, len(res.Reports), res.Ineligible}
	}
}

// sweep runs one design at each worker count and prints speedup against the first.
func sweep(in input, cfg gen.Config, version string, workers []int) {
	var base time.Duration
	for _, w := range workers {
		m := measure(parallel(in, version, w))
		if base == 0 {
			base = m.res.Wall
		}
		report(version, cfg, w, m, float64(base)/float64(m.res.Wall))
	}
}

type measured struct {
	res bench.Result
	sum summary
}

func measure(run func() summary) measured {
	var m measured
	m.res = bench.Measure(func() { m.sum = run() })
	return m
}

func report(version string, cfg gen.Config, workers int, m measured, speedup float64) {
	label := version
	if workers > 0 {
		label = fmt.Sprintf("%s x%d", version, workers)
	}
	fmt.Printf("%-16s plays=%d  wall=%s  plays/s=%.1fM  peak heap=%d MiB  gc cpu=%s",
		label, m.sum.plays, m.res.Wall.Round(time.Millisecond),
		float64(m.sum.plays)/m.res.Wall.Seconds()/1e6, m.res.PeakHeap>>20, m.res.GCCPU.Round(time.Millisecond))
	if speedup > 0 {
		fmt.Printf("  speedup=%.2fx", speedup)
	}
	fmt.Printf("  eligible=%d\n", m.sum.eligible)
}

func parseWorkers(s string) []int {
	var out []int
	for _, part := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 1 {
			log.Fatalf("bad worker count %q", part)
		}
		out = append(out, n)
	}
	return out
}

// startProfiles returns a function that finishes and writes the profiles.
func startProfiles(cpu, mutex string) func() {
	var stops []func()
	if cpu != "" {
		f, err := os.Create(cpu)
		if err != nil {
			log.Fatal(err)
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			log.Fatal(err)
		}
		stops = append(stops, func() { pprof.StopCPUProfile(); f.Close() })
	}
	if mutex != "" {
		runtime.SetMutexProfileFraction(5)
		stops = append(stops, func() {
			f, err := os.Create(mutex)
			if err != nil {
				log.Fatal(err)
			}
			defer f.Close()
			if err := pprof.Lookup("mutex").WriteTo(f, 0); err != nil {
				log.Fatal(err)
			}
		})
	}
	return func() {
		for _, stop := range stops {
			stop()
		}
	}
}
