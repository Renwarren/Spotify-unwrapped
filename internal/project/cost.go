package project

import "fmt"

// Prices are list prices per vCPU-hour. An x86 vCPU is a hyperthread, which is
// also what a "core-second" measured here is (12 threads on the laptop), so
// core-hours and vCPU-hours are the same unit. An Arm vCPU is a whole core, so it
// is probably a little stronger than a laptop thread; that is left out.
type Prices struct {
	CPU             float64 // compute-optimised
	MemoryOptimised float64 // for stages that hold their data in RAM
	CrossAZPerGB    float64 // both directions
}

// Cloud is the three price points the stacks use: x86 on demand, Arm on demand
// and spot.
type Cloud struct {
	Name                     string
	X86OnDemand, ArmOnDemand Prices
	Spot                     Prices
}

// AWS, us-east-1: the hourly price of a two-vCPU instance divided by two, read
// from third-party price trackers (doit.com, holori.com) in December 2026, not
// from AWS. c7i.large $0.0892, c7g.large $0.0725, r7g.large $0.1071 (16 GiB), and
// the lowest-zone spot snapshot for c7g.large $0.0245 and r7g.large $0.0456. Spot
// moves by the minute and zone. Data between availability zones is $0.01 a GB in
// each direction (AWS's published rate, not re-checked).
var AWS = Cloud{
	Name:        "AWS",
	X86OnDemand: Prices{CPU: 0.0892 / 2, MemoryOptimised: 0.1071 / 2, CrossAZPerGB: 0.02},
	ArmOnDemand: Prices{CPU: 0.0725 / 2, MemoryOptimised: 0.1071 / 2, CrossAZPerGB: 0.02},
	Spot:        Prices{CPU: 0.0245 / 2, MemoryOptimised: 0.0456 / 2, CrossAZPerGB: 0.02},
}

// GCP, us-central1, from holori.com in 2026, not from Google: four-vCPU machines
// divided by four. x86 is c3-highcpu-4 $0.1701 (8 GiB), Arm is c4a-highcpu-4
// $0.1515 (8 GiB), memory-optimised is c4a-highmem-4 $0.2358 (32 GiB), and spot is
// c3-highcpu-4 at $0.0397. Spot has no memory-optimised price here, so it reuses
// the on-demand one, which no stack in this file bills at spot. Data between
// zones is $0.01 a GiB each way (Google's VPC pricing page), which is $0.0186 a
// decimal GB for both.
var GCP = Cloud{
	Name:        "GCP",
	X86OnDemand: Prices{CPU: 0.1701 / 4, MemoryOptimised: 0.2358 / 4, CrossAZPerGB: 0.02 / 1.073741824},
	ArmOnDemand: Prices{CPU: 0.1515 / 4, MemoryOptimised: 0.2358 / 4, CrossAZPerGB: 0.02 / 1.073741824},
	Spot:        Prices{CPU: 0.0397 / 4, MemoryOptimised: 0.2358 / 4, CrossAZPerGB: 0.02 / 1.073741824},
}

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
func Stacks(c Cloud) []Stack {
	return []Stack{
		{
			// Utilisation is the shared map's 1.4x speedup on 8 workers (1.4/8);
			// skew is whole-artist partitioning at 8,192 partitions; a random shuffle
			// across three zones sends two thirds of its bytes between them.
			Name: "worst: x86 on-demand, shared map, all in RAM, whole artists", Prices: c.X86OnDemand,
			Utilisation: 1.4 / 8, Aggregate: KeyAggregateRAM, FansSkew: 148, CrossAZShare: 2.0 / 3,
		},
		{
			// 4.0x on 8 workers is the user-partitioned design; 1.8 is splitting only the hot artists.
			Name: "typical: Arm on-demand, partition by user, rollups", Prices: c.ArmOnDemand,
			Utilisation: 4.0 / 8, Aggregate: KeyAggregateRoll, FansSkew: 1.8, CrossAZShare: 2.0 / 3,
		},
		{
			// 0.8 is an assumption: every node owns its partition and shares nothing.
			Name: "best: spot, one zone, rollups", Prices: c.Spot,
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

// Timing is how long a pipeline takes on a cluster.
type Timing struct {
	TotalHours       float64 // everything, from raw logs
	AfterCutoffHours float64 // what is left once November 15 has passed
}

// Wall times the pipeline a stack runs on a cluster of vcpus, with the stages
// one after another, each spread across every vCPU. The top-fan stage waits for
// its busiest worker, so the skew stretches it. This is compute only: no reading
// from storage, network waits, start-up, retries or waiting for late logs.
//
// With daily rollups the decoding and the daily jobs run as each day's logs
// arrive, so only the final day's share and the final merge are left after the
// cutoff. With everything held in memory nothing can start before the cutoff.
func Wall(stages []Stage, st Stack, twinKey string, vcpus float64) Timing {
	var t Timing
	for _, stage := range Pipeline(stages, st.Aggregate, twinKey) {
		skew := 1.0
		if stage.Key == KeyFans {
			skew = st.FansSkew
		}
		hours := stage.CoreHours / (vcpus * st.Utilisation) * skew
		t.TotalHours += hours
		after := 1.0
		switch {
		case stage.Key == KeyDecode && st.Aggregate == KeyAggregateRoll:
			after = 1.0 / WindowDays
		case stage.Key == KeyAggregateRoll:
			after = stage.AfterCutoffShare
		}
		t.AfterCutoffHours += hours * after
	}
	return t
}
