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
// Each comment names the measurement in the README it comes from. CPU costs
// are in core-seconds, which assume the laptop's 12 threads are all busy.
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

	// Top fans: 2.27M listener-artist entries from 20M plays; ranking took
	// 101 ms on 12 workers.
	EntriesPerPlay         float64
	EntryBytes             float64
	FansCoreSecPerMEntries float64

	// Sort-merge-bucket genre join: 56 ms to lay out plus 244 ms, on 12 workers.
	GenreJoinCoreSecPerMEntries float64

	// Distinct counting over 100M plays: HyperLogLog took 129 ms on 12 workers;
	// the exact set held 2.3 GiB.
	SketchCoreSecPerBillionPlays float64
	ExactSetBytesPerPlay         float64

	// Implicit ALS: 64 factors, 8 rounds took 26 s on 12 threads for 1.12M pairs,
	// 27k listeners and 189k artists, about 2.3e11 floating point operations.
	ALSFlopsPerCoreSec float64
	ALSFactors         float64
	ALSIterations      float64

	// Exact nearest twin: 23k adults compared against each other in 5.3 s on 12 threads.
	ExactCoreSecPerPair float64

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
		FansCoreSecPerMEntries: 0.101 * 12 / 2.27,

		GenreJoinCoreSecPerMEntries: (0.056 + 0.244) * 12 / 2.27,

		SketchCoreSecPerBillionPlays: 0.129 * 12 / 100e6 * 1e9,
		ExactSetBytesPerPlay:         2.3 * (1 << 30) / 100e6,

		ALSFlopsPerCoreSec: 2.3e11 / (26 * 12),
		ALSFactors:         64,
		ALSIterations:      8,

		ExactCoreSecPerPair: 5.3 * 12 / (23081.0 * 23081.0),

		ANNBuildCoreSecPerAdult: 184 * 12 / 840e3,
		ANNQueryCoreSec:         0.31e-3,
		ANNBytesPerAdult:        324 * (1 << 20) / 840e3,
		ANNMeasuredAdults:       840e3,
	}
}

// Scenario is Spotify's volumes. Everything here is an input to argue with.
type Scenario struct {
	Name           string
	StreamsPerDay  float64 // plays of 30 seconds or more, which is what Spotify counts
	WindowDays     float64 // January 1 to November 15
	EligibleUsers  float64
	AdultShare     float64 // of eligible users, those 18 or over
	Artists        float64 // catalogue size
	ArtistsPerUser float64 // distinct artists per eligible listener
}

// Streams is the plays of 30 seconds or more inside the Wrapped window.
func (s Scenario) Streams() float64 { return s.StreamsPerDay * s.WindowDays }

// Plays is every play event in the window, skips included, which is what has
// to be read and decoded before the short ones are dropped.
func (s Scenario) Plays(r Rates) float64 { return s.Streams() / r.StreamShare }

// Stage is the cost of one step of the pipeline at a scenario's scale.
type Stage struct {
	Name      string
	CoreHours float64
	MovedTB   float64 // bytes that cross between workers
	HeldTB    float64 // what has to be held in memory or stored
	Note      string
}

const (
	tb   = 1e12
	hour = 3600.0
)

// Project prices every stage.
func Project(s Scenario, r Rates) []Stage {
	plays := s.Plays(r)
	counted := s.Streams()
	entries := s.EligibleUsers * s.ArtistsPerUser
	adults := s.EligibleUsers * s.AdultShare
	billions := plays / 1e9

	alsFlops := r.ALSIterations * (2*entries*r.ALSFactors*r.ALSFactors +
		(s.EligibleUsers+s.Artists)*(math.Pow(r.ALSFactors, 3)/3+r.ALSFactors*r.ALSFactors))
	// Graph search costs a little more per operation as the graph grows.
	annScale := math.Log(adults) / math.Log(r.ANNMeasuredAdults)
	exactPairs := adults * adults

	return []Stage{
		{
			Name:      "decode the plays from JSON",
			CoreHours: billions * r.DecodeCoreSecPerBillionPlays / hour,
			Note:      "reads " + tbNote(plays*r.JSONBytesPerPlay/tb) + " of JSON; a binary format would cost less per play",
		},
		{
			Name:      "aggregate every play per user (v1/sharded)",
			CoreHours: billions * r.AggregateCoreSecPerBillionPlays / hour,
			MovedTB:   counted * r.EventBytes / tb,
			HeldTB:    plays * r.AggregateMemoryBytesPerPlay / tb,
			Note:      "all plays held in memory at once",
		},
		{
			Name:      "daily rollups plus final merge (v2)",
			CoreHours: billions * (r.RollupDailyCoreSecPerBillionPlays + r.RollupFinalCoreSecPerBillionPlays) / hour,
			MovedTB:   counted * r.EventBytes / tb,
			HeldTB:    plays * r.RollupBytesPerPlay / tb,
			Note:      "after the cutoff only the final merge is left: " + hoursNote(billions*r.RollupFinalCoreSecPerBillionPlays/hour),
		},
		{
			Name:      "top-fan ranking",
			CoreHours: plays * r.EntriesPerPlay / 1e6 * r.FansCoreSecPerMEntries / hour,
			MovedTB:   plays * r.EntriesPerPlay * r.EntryBytes / tb,
			HeldTB:    plays * r.EntriesPerPlay * r.EntryBytes / tb,
			Note:      "needs hot artists split across workers",
		},
		{
			Name:      "top genres (sort-merge-bucket join)",
			CoreHours: plays * r.EntriesPerPlay / 1e6 * r.GenreJoinCoreSecPerMEntries / hour,
			MovedTB:   plays * r.EntriesPerPlay * r.EntryBytes / tb,
			HeldTB:    0,
			Note:      "catalogue is tiny against the listening it joins",
		},
		{
			Name:      "distinct counts, HyperLogLog",
			CoreHours: billions * r.SketchCoreSecPerBillionPlays / hour,
			MovedTB:   0,
			HeldTB:    0,
			Note:      "kilobytes per counter; an exact set would hold " + tbNote(plays*r.ExactSetBytesPerPlay/tb),
		},
		{
			Name:      "listener vectors (implicit ALS)",
			CoreHours: alsFlops / r.ALSFlopsPerCoreSec / hour,
			MovedTB:   0,
			HeldTB:    (s.EligibleUsers + s.Artists) * r.ALSFactors * 4 / tb,
			Note:      "vectors only; the listener-artist matrix is another " + tbNote(entries*8/tb),
		},
		{
			Name:      "nearest twin, exact search",
			CoreHours: exactPairs * r.ExactCoreSecPerPair / hour,
			Note:      "grows with the square of the listeners",
		},
		{
			Name:      "nearest twin, graph index",
			CoreHours: (adults*r.ANNBuildCoreSecPerAdult + adults*r.ANNQueryCoreSec) * annScale / hour,
			HeldTB:    adults * r.ANNBytesPerAdult / tb,
			Note:      "build plus one query per adult",
		},
	}
}

func hoursNote(h float64) string { return fmt.Sprintf("%.3g core-hours", h) }
func tbNote(v float64) string    { return fmt.Sprintf("%.3g TB", v) }

// Cluster is the machines the work is spread over.
type Cluster struct {
	Nodes, CoresPerNode int
	Efficiency          float64 // the share of each core's time that is useful work
}

// Wall is how long a stage takes on the cluster, in seconds.
func (c Cluster) Wall(core float64) float64 {
	return core * hour / (float64(c.Nodes*c.CoresPerNode) * c.Efficiency)
}

// CostPerMillionUsers is the compute cost, in dollars, for each million eligible
// users, at a price per core-hour. The price is an assumption, not a Spotify figure.
func CostPerMillionUsers(coreHours, eligibleUsers, dollarsPerCoreHour float64) float64 {
	return coreHours * dollarsPerCoreHour / (eligibleUsers / 1e6)
}
