// Package project estimates what the pipeline would cost at Spotify's scale by
// multiplying costs measured on one laptop by Spotify's published volumes.
//
// This is arithmetic, not a simulation. It assumes each stage costs the same per
// unit at any size, apart from the few places where the algorithm says
// otherwise (exact search grows with the square of the listeners, the
// factorisation has a cost per row as well as per pair, and graph search grows
// with the log of the data). It leaves out what a cluster adds: the network,
// disks, replication, retries and stragglers. Read the results as orders of
// magnitude that show which stages dominate, not as forecasts.
package project

import (
	"fmt"
	"math"
)

// Rates are costs measured on the development laptop (12 threads, 15.7 GB).
// Each comment names the measurement in the README it comes from. CPU costs are
// in core-seconds, measured with one worker. Dividing a 12-worker wall time by 12
// instead would count all twelve threads as whole cores, but they deliver only
// about 4 to 5 times one (cmd/scaling), so it would overstate the cost 2 to 3
// times. The graph index's build rate is the one still taken that way.
type Rates struct {
	// Decoding the export's JSON with encoding/json/v2 on one core: 782,000 plays
	// a second, 107 MB/s, so 136 bytes a play (BenchmarkPlays in internal/ingest).
	DecodeCoreSecPerBillionPlays float64
	JSONBytesPerPlay             float64

	// Aggregation: partition by user, one worker, 20M plays in 3.5 s.
	AggregateCoreSecPerBillionPlays float64
	// The in-memory aggregator held 4.2 GiB for 100M plays.
	AggregateMemoryBytesPerPlay float64
	// A counted play is five 4-byte fields.
	EventBytes float64
	// Share of play events that last 30 seconds and so count as streams: 74% in
	// the real export (4,627 of 6,249 plays in the window), 73% in the generated
	// data. The window is applied separately, by the scenario's WindowDays.
	StreamShare float64

	// Daily rollups: 3.7 s of daily jobs and 1.2 s final job for 20M plays.
	RollupDailyCoreSecPerBillionPlays float64
	RollupFinalCoreSecPerBillionPlays float64
	RollupBytesPerPlay                float64 // 221 MiB for 20M plays

	// Top fans: 2.27M listener-artist entries from 20M plays; ranking took 769 ms
	// on one worker (splitting only the hot artists).
	EntriesPerPlay         float64
	EntryBytes             float64
	FansCoreSecPerMEntries float64

	// Sort-merge-bucket genre join: 283 ms to lay out plus 1,145 ms, on one worker.
	GenreJoinCoreSecPerMEntries float64

	// Distinct counting: HyperLogLog took 98 ms on one worker for 20M plays; the
	// exact set held 2.3 GiB per 100M plays.
	SketchCoreSecPerBillionPlays float64
	ExactSetBytesPerPlay         float64

	// Implicit ALS: 64 factors, 8 rounds took 117.7 s on one worker (28.9 s on 12)
	// for 1.12M pairs, 27k listeners and 189k artists, about 2.3e11 floating point
	// operations.
	ALSFlopsPerCoreSec float64
	ALSFactors         float64
	ALSIterations      float64

	// Exact nearest twin: 23k adults compared against each other in 24.1 s on one
	// worker (5.1 s on 12).
	ExactCoreSecPerPair float64
	// The same search as a blocked matrix product on one thread (numpy, python -m
	// twin_ann.blas_rate): 23,081 random 64-dimensional vectors, three runs at
	// 3.32, 3.47 and 3.40e-9 core-seconds per pair. The Go loop above is scalar, so
	// this is the fair cost of doing the search exactly.
	ExactBLASCoreSecPerPair float64

	// Voyager at 840k adults: 184 s to build, 0.31 ms a query, 324 MiB.
	ANNBuildCoreSecPerAdult float64
	ANNQueryCoreSec         float64
	ANNBytesPerAdult        float64
	ANNMeasuredAdults       float64 // the size those were measured at
}

// Measured are the numbers from this repository's README.
func Measured() Rates {
	return Rates{
		DecodeCoreSecPerBillionPlays: 1e9 / 782e3,
		JSONBytesPerPlay:             106.75e6 / 782e3,

		AggregateCoreSecPerBillionPlays: 3.5 / 20e6 * 1e9,
		AggregateMemoryBytesPerPlay:     4.2 * (1 << 30) / 100e6,
		EventBytes:                      20,
		StreamShare:                     0.74,

		RollupDailyCoreSecPerBillionPlays: 3.7 / 20e6 * 1e9,
		RollupFinalCoreSecPerBillionPlays: 1.2 / 20e6 * 1e9,
		RollupBytesPerPlay:                221 * (1 << 20) / 20e6,

		EntriesPerPlay:         2.27 / 20,
		EntryBytes:             16,
		FansCoreSecPerMEntries: 0.769 / 2.27,

		GenreJoinCoreSecPerMEntries: (0.283 + 1.145) / 2.27,

		SketchCoreSecPerBillionPlays: 0.098 / 20e6 * 1e9,
		ExactSetBytesPerPlay:         2.3 * (1 << 30) / 100e6,

		ALSFlopsPerCoreSec: 2.3e11 / 117.7,
		ALSFactors:         64,
		ALSIterations:      8,

		ExactCoreSecPerPair:     24.08 / (23081.0 * 23081.0),
		ExactBLASCoreSecPerPair: 3.4e-9,

		ANNBuildCoreSecPerAdult: 184 * 12 / 840e3,
		ANNQueryCoreSec:         0.31e-3,
		ANNBytesPerAdult:        324 * (1 << 20) / 840e3,
		ANNMeasuredAdults:       840e3,
	}
}

// WindowDays is January 1 to November 15, 2026.
const WindowDays = 319

// Scenario is Spotify's volumes. Everything here is an input to argue with.
type Scenario struct {
	Name           string
	StreamsPerDay  float64 // plays of 30 seconds or more, which is what Spotify counts
	WindowDays     float64
	EligibleUsers  float64
	AdultShare     float64 // of eligible users, those 18 or over
	Artists        float64 // catalogue size
	ArtistsPerUser float64 // distinct artists per eligible listener
}

// FromMAU builds a scenario from monthly users, the one volume Spotify publishes.
// streamsPerMAUPerDay is the share of monthly users who listen on a given day
// times the streams each of them plays, so 10 can be 40% of users at 25 streams.
func FromMAU(name string, mau, streamsPerMAUPerDay, eligibleShare float64) Scenario {
	return Scenario{
		Name: name, StreamsPerDay: mau * streamsPerMAUPerDay, WindowDays: WindowDays,
		EligibleUsers: mau * eligibleShare, AdultShare: 0.84, Artists: 10e6, ArtistsPerUser: 41,
	}
}

// Streams is the plays of 30 seconds or more inside the Wrapped window.
func (s Scenario) Streams() float64 { return s.StreamsPerDay * s.WindowDays }

// Plays is every play event in the window, skips included, which is what has
// to be read and decoded before the short ones are dropped.
func (s Scenario) Plays(r Rates) float64 { return s.Streams() / r.StreamShare }

// Stage keys. Aggregation and the twin search each have alternatives, of which a
// real pipeline runs one.
const (
	KeyDecode         = "decode"
	KeyAggregateRAM   = "aggregate-memory"
	KeyAggregateRoll  = "aggregate-rollup"
	KeyFans           = "fans"
	KeyGenres         = "genres"
	KeySketch         = "distinct"
	KeyVectors        = "vectors"
	KeyTwinExactLoop  = "twin-exact-go"
	KeyTwinExactBLAS  = "twin-exact-blas"
	KeyTwinGraphIndex = "twin-graph"
)

// Stage is the cost of one step of the pipeline at a scenario's scale.
type Stage struct {
	Key         string
	Name        string
	CoreHours   float64
	MovedTB     float64 // bytes that cross between workers
	HeldTB      float64 // what has to be held in memory or stored
	MemoryBound bool    // must hold its data in RAM, so runs on memory-optimised machines
	// AfterCutoffShare is the part of the stage's work that cannot start before the
	// window closes. It is below 1 only for the daily rollups.
	AfterCutoffShare float64
	Note             string
	Calc             string // the arithmetic with the numbers in, to check by hand
}

const (
	tb   = 1e12
	hour = 3600.0
)

// perUnit spells out n units at a cost of rate core-seconds each.
func perUnit(n float64, unit string, rate float64) string {
	return fmt.Sprintf("%.4g %s x %.4g core-s = %.4g core-s; / 3600 = %.4g core-h", n, unit, rate, n*rate, n*rate/hour)
}

func bytesCalc(what string, n, bytesEach float64) string {
	return fmt.Sprintf("%s: %.4g x %.4g B = %.4g TB", what, n, bytesEach, n*bytesEach/tb)
}

// Project prices every stage.
func Project(s Scenario, r Rates) []Stage {
	plays := s.Plays(r)
	counted := s.Streams()
	entries := s.EligibleUsers * s.ArtistsPerUser
	adults := s.EligibleUsers * s.AdultShare
	billions := plays / 1e9
	mEntries := plays * r.EntriesPerPlay / 1e6

	alsFlops := r.ALSIterations * (2*entries*r.ALSFactors*r.ALSFactors +
		(s.EligibleUsers+s.Artists)*(math.Pow(r.ALSFactors, 3)/3+r.ALSFactors*r.ALSFactors))
	// Graph search costs a little more per operation as the graph grows.
	annScale := math.Log(adults) / math.Log(r.ANNMeasuredAdults)
	exactPairs := adults * adults
	rollRate := r.RollupDailyCoreSecPerBillionPlays + r.RollupFinalCoreSecPerBillionPlays
	annCore := (adults*r.ANNBuildCoreSecPerAdult + adults*r.ANNQueryCoreSec) * annScale
	finalOnly := billions * r.RollupFinalCoreSecPerBillionPlays / hour

	stages := []Stage{
		{
			Key: KeyDecode, Name: "decode the plays from JSON",
			CoreHours: billions * r.DecodeCoreSecPerBillionPlays / hour,
			Note:      "reads " + tbNote(plays*r.JSONBytesPerPlay/tb) + " of JSON; a binary format would cost less per play",
			Calc: perUnit(billions, "billion plays", r.DecodeCoreSecPerBillionPlays) + "; " +
				bytesCalc("read", plays, r.JSONBytesPerPlay),
		},
		{
			Key: KeyAggregateRAM, Name: "aggregate every play per user (v1/sharded)",
			CoreHours:   billions * r.AggregateCoreSecPerBillionPlays / hour,
			MovedTB:     counted * r.EventBytes / tb,
			HeldTB:      plays * r.AggregateMemoryBytesPerPlay / tb,
			MemoryBound: true,
			Note:        "all plays held in memory at once",
			Calc: perUnit(billions, "billion plays", r.AggregateCoreSecPerBillionPlays) + "; " +
				bytesCalc("moved", counted, r.EventBytes) + "; " + bytesCalc("held", plays, r.AggregateMemoryBytesPerPlay),
		},
		{
			Key: KeyAggregateRoll, Name: "daily rollups plus final merge (v2)",
			CoreHours: billions * rollRate / hour,
			MovedTB:   counted * r.EventBytes / tb,
			HeldTB:    plays * r.RollupBytesPerPlay / tb,
			Note:      "after the cutoff only the final merge is left: " + hoursNote(finalOnly),
			Calc: perUnit(billions, "billion plays", rollRate) + "; " +
				bytesCalc("moved", counted, r.EventBytes) + "; " + bytesCalc("held", plays, r.RollupBytesPerPlay),
		},
		{
			Key: KeyFans, Name: "top-fan ranking",
			CoreHours: mEntries * r.FansCoreSecPerMEntries / hour,
			MovedTB:   plays * r.EntriesPerPlay * r.EntryBytes / tb,
			HeldTB:    plays * r.EntriesPerPlay * r.EntryBytes / tb,
			Note:      "needs hot artists split across workers",
			Calc: perUnit(mEntries, "M entries", r.FansCoreSecPerMEntries) + "; " +
				bytesCalc("moved and held", plays*r.EntriesPerPlay, r.EntryBytes),
		},
		{
			Key: KeyGenres, Name: "top genres (sort-merge-bucket join)",
			CoreHours: mEntries * r.GenreJoinCoreSecPerMEntries / hour,
			MovedTB:   plays * r.EntriesPerPlay * r.EntryBytes / tb,
			Note:      "catalogue is tiny against the listening it joins",
			Calc: perUnit(mEntries, "M entries", r.GenreJoinCoreSecPerMEntries) + "; " +
				bytesCalc("moved", plays*r.EntriesPerPlay, r.EntryBytes),
		},
		{
			Key: KeySketch, Name: "distinct counts, HyperLogLog",
			CoreHours: billions * r.SketchCoreSecPerBillionPlays / hour,
			Note:      "kilobytes per counter; an exact set would hold " + tbNote(plays*r.ExactSetBytesPerPlay/tb),
			Calc: perUnit(billions, "billion plays", r.SketchCoreSecPerBillionPlays) + "; " +
				bytesCalc("an exact set would hold", plays, r.ExactSetBytesPerPlay),
		},
		{
			Key: KeyVectors, Name: "listener vectors (implicit ALS)",
			CoreHours: alsFlops / r.ALSFlopsPerCoreSec / hour,
			HeldTB:    (s.EligibleUsers + s.Artists) * r.ALSFactors * 4 / tb,
			Note:      "vectors only; the listener-artist matrix is another " + tbNote(entries*8/tb),
			Calc: fmt.Sprintf("%.0f rounds x (2 x %.4g entries x %.0f^2 + %.4g rows x (%.0f^3/3 + %.0f^2)) = %.4g flops; / %.4g flops per core-s / 3600 = %.4g core-h",
				r.ALSIterations, entries, r.ALSFactors, s.EligibleUsers+s.Artists, r.ALSFactors, r.ALSFactors,
				alsFlops, r.ALSFlopsPerCoreSec, alsFlops/r.ALSFlopsPerCoreSec/hour),
		},
		{
			Key: KeyTwinExactLoop, Name: "nearest twin, exact search (Go loop)",
			CoreHours: exactPairs * r.ExactCoreSecPerPair / hour,
			Note:      "grows with the square of the listeners",
			Calc:      perUnit(exactPairs, "adult pairs", r.ExactCoreSecPerPair),
		},
		{
			Key: KeyTwinExactBLAS, Name: "nearest twin, exact search (matrix product)",
			CoreHours: exactPairs * r.ExactBLASCoreSecPerPair / hour,
			Note:      "the same search at BLAS speed; still the square of the listeners",
			Calc:      perUnit(exactPairs, "adult pairs", r.ExactBLASCoreSecPerPair),
		},
		{
			Key: KeyTwinGraphIndex, Name: "nearest twin, graph index",
			CoreHours: annCore / hour,
			HeldTB:    adults * r.ANNBytesPerAdult / tb,
			Note:      "build plus one query per adult",
			Calc: fmt.Sprintf("%.4g adults x (%.4g build + %.4g query) core-s x log scale %.3f = %.4g core-s; / 3600 = %.4g core-h",
				adults, r.ANNBuildCoreSecPerAdult, r.ANNQueryCoreSec, annScale, annCore, annCore/hour),
		},
	}

	for i := range stages {
		stages[i].AfterCutoffShare = 1
		if stages[i].Key == KeyAggregateRoll {
			// The final merge, plus the last day's share of the daily jobs.
			final := r.RollupFinalCoreSecPerBillionPlays
			stages[i].AfterCutoffShare = (final + r.RollupDailyCoreSecPerBillionPlays/WindowDays) / rollRate
		}
	}
	return stages
}

// Pick returns the stage with the key, or the zero Stage.
func Pick(stages []Stage, key string) Stage {
	for _, st := range stages {
		if st.Key == key {
			return st
		}
	}
	return Stage{}
}

// Pipeline is the stages one design runs: the decode, one way of aggregating,
// the fans, genres, sketches and vectors, and, if twinKey is not empty, one twin search.
func Pipeline(stages []Stage, aggregateKey, twinKey string) []Stage {
	keys := []string{KeyDecode, aggregateKey, KeyFans, KeyGenres, KeySketch, KeyVectors}
	if twinKey != "" {
		keys = append(keys, twinKey)
	}
	out := make([]Stage, 0, len(keys))
	for _, k := range keys {
		out = append(out, Pick(stages, k))
	}
	return out
}

func hoursNote(h float64) string { return fmt.Sprintf("%.3g core-hours", h) }
func tbNote(v float64) string    { return fmt.Sprintf("%.3g TB", v) }
