package project

import "fmt"

// Prices are AWS list prices in us-east-1, per vCPU-hour. An x86 vCPU is a
// hyperthread, which is also what a "core-second" measured here is (12 threads
// on the laptop), so core-hours and vCPU-hours are the same unit. A Graviton
// vCPU is a whole core, so it is probably a little stronger than a laptop
// thread; that is left out.
//
// Each is the hourly price of a two-vCPU instance divided by two, read from
// third-party price trackers (doit.com, holori.com) in December 2026, not from
// AWS: c7i.large $0.0892, c7g.large $0.0725, r7g.large $0.1071 (16 GiB), and
// the lowest-zone spot snapshot for c7g.large $0.0245 and r7g.large $0.0456.
// Spot moves by the minute and zone. Data moving between availability zones is
// $0.01 a GB in each direction.
type Prices struct {
	CPU             float64 // compute-optimised
	MemoryOptimised float64 // for stages that hold their data in RAM
	CrossAZPerGB    float64 // both directions
}

var (
	X86OnDemand      = Prices{CPU: 0.0892 / 2, MemoryOptimised: 0.1071 / 2, CrossAZPerGB: 0.02}
	GravitonOnDemand = Prices{CPU: 0.0725 / 2, MemoryOptimised: 0.1071 / 2, CrossAZPerGB: 0.02}
	GravitonSpot     = Prices{CPU: 0.0245 / 2, MemoryOptimised: 0.0456 / 2, CrossAZPerGB: 0.02}
)

// Stack is one way of building and running the pipeline.
type Stack struct {
	Name        string
	Prices      Prices
	Utilisation float64 // useful work per billed core-hour
	Aggregate   string  // KeyAggregateRAM or KeyAggregateRoll
	// FansSkew is the busiest worker's load over the average. A cluster that
	// cannot release machines as they finish is billed for the slowest one, so
	// this multiplies the stage: an upper bound.
	FansSkew     float64
	CrossAZShare float64 // share of shuffled bytes that cross availability zones
}

// Stacks run from the worst design to the best, using only things measured in
// this repository, except the best stack's 80% utilisation and its spot prices.
func Stacks() []Stack {
	return []Stack{
		{
			// Utilisation is the shared map's 1.4x speedup on 8 workers (1.4/8);
			// skew is whole-artist partitioning at 8,192 partitions; a random shuffle
			// across three zones sends two thirds of its bytes between them.
			Name: "worst: x86 on-demand, shared map, all in RAM, whole artists", Prices: X86OnDemand,
			Utilisation: 1.4 / 8, Aggregate: KeyAggregateRAM, FansSkew: 148, CrossAZShare: 2.0 / 3,
		},
		{
			// 4.0x on 8 workers is the user-partitioned design; 1.8 is splitting only the hot artists.
			Name: "typical: Graviton on-demand, partition by user, rollups", Prices: GravitonOnDemand,
			Utilisation: 4.0 / 8, Aggregate: KeyAggregateRoll, FansSkew: 1.8, CrossAZShare: 2.0 / 3,
		},
		{
			// 0.8 is an assumption: every node owns its partition and shares nothing.
			Name: "best: Graviton spot, one zone, rollups", Prices: GravitonSpot,
			Utilisation: 0.8, Aggregate: KeyAggregateRoll, FansSkew: 1.8, CrossAZShare: 0,
		},
	}
}

// Line is one item of a bill and the arithmetic behind it.
type Line struct {
	Item    string
	Dollars float64
	Calc    string
}

// Bill is what one stack costs for one pipeline.
type Bill struct {
	Stack string
	Lines []Line
}

// Total is the sum of the lines.
func (b Bill) Total() float64 {
	var sum float64
	for _, l := range b.Lines {
		sum += l.Dollars
	}
	return sum
}

// Cost prices the pipeline a stack runs, with twinKey as its twin search (or none).
// It covers compute and the bytes shuffled between zones. It leaves out storage,
// reading the logs, serving, replication and retries.
func Cost(stages []Stage, st Stack, twinKey string) Bill {
	bill := Bill{Stack: st.Name}
	var movedTB float64
	for _, stage := range Pipeline(stages, st.Aggregate, twinKey) {
		price, class := st.Prices.CPU, "compute"
		if stage.MemoryBound {
			price, class = st.Prices.MemoryOptimised, "memory"
		}
		skew := 1.0
		if stage.Key == KeyFans {
			skew = st.FansSkew
		}
		billed := stage.CoreHours / st.Utilisation * skew
		bill.Lines = append(bill.Lines, Line{
			Item:    stage.Name,
			Dollars: billed * price,
			Calc: fmt.Sprintf("%.4g core-h / %.3g utilisation x %.3g skew = %.4g vCPU-h x $%.5f (%s) = $%.4g",
				stage.CoreHours, st.Utilisation, skew, billed, price, class, billed*price),
		})
		movedTB += stage.MovedTB
	}
	gb := movedTB * 1000 * st.CrossAZShare
	bill.Lines = append(bill.Lines, Line{
		Item:    "shuffle between availability zones",
		Dollars: gb * st.Prices.CrossAZPerGB,
		Calc: fmt.Sprintf("%.4g TB moved x 1000 x %.3g crossing = %.4g GB x $%.2f = $%.4g",
			movedTB, st.CrossAZShare, gb, st.Prices.CrossAZPerGB, gb*st.Prices.CrossAZPerGB),
	})
	return bill
}
