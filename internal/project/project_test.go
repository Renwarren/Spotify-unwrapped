package project

import (
	"math"
	"strings"
	"testing"
)

var spotify = Scenario{
	Name: "test", StreamsPerDay: 4e9, WindowDays: 319, EligibleUsers: 470e6,
	AdultShare: 0.84, Artists: 10e6, ArtistsPerUser: 41,
}

func stage(t *testing.T, stages []Stage, prefix string) Stage {
	t.Helper()
	for _, s := range stages {
		if strings.HasPrefix(s.Name, prefix) {
			return s
		}
	}
	t.Fatalf("no stage starting %q", prefix)
	return Stage{}
}

func TestEveryStageHasASaneCost(t *testing.T) {
	for _, s := range Project(spotify, Measured()) {
		if !(s.CoreHours > 0) || math.IsInf(s.CoreHours, 0) || s.MovedTB < 0 || s.HeldTB < 0 {
			t.Errorf("%s: %+v", s.Name, s)
		}
	}
}

// The stages that only touch each play once should cost twice as much for twice the plays.
func TestLinearStagesDoubleWithThePlays(t *testing.T) {
	double := spotify
	double.StreamsPerDay *= 2
	base, big := Project(spotify, Measured()), Project(double, Measured())
	for _, name := range []string{"decode", "aggregate", "daily rollups", "top-fan", "top genres", "distinct"} {
		got := stage(t, big, name).CoreHours / stage(t, base, name).CoreHours
		if math.Abs(got-2) > 1e-9 {
			t.Errorf("%s: doubling the plays multiplied the cost by %v, want 2", name, got)
		}
	}
}

func TestExactSearchGrowsWithTheSquareAndTheIndexDoesNot(t *testing.T) {
	double := spotify
	double.EligibleUsers *= 2
	base, big := Project(spotify, Measured()), Project(double, Measured())

	if got := stage(t, big, "nearest twin, exact").CoreHours / stage(t, base, "nearest twin, exact").CoreHours; math.Abs(got-4) > 1e-9 {
		t.Errorf("doubling the listeners multiplied exact search by %v, want 4", got)
	}
	idx := stage(t, big, "nearest twin, graph").CoreHours / stage(t, base, "nearest twin, graph").CoreHours
	if idx < 2 || idx > 2.2 {
		t.Errorf("doubling the listeners multiplied the index by %v, want a little over 2", idx)
	}
	if exact, graph := stage(t, base, "nearest twin, exact").CoreHours, stage(t, base, "nearest twin, graph").CoreHours; exact < 1000*graph {
		t.Errorf("exact search (%v core-hours) should be thousands of times the index (%v) at this size", exact, graph)
	}
}

func TestRollupsMoveTheWorkAheadOfTheDeadline(t *testing.T) {
	r := stage(t, Project(spotify, Measured()), "daily rollups")
	agg := stage(t, Project(spotify, Measured()), "aggregate")
	if !strings.Contains(r.Note, "core-hours") {
		t.Errorf("note %q should name the final job's cost", r.Note)
	}
	if r.HeldTB >= agg.HeldTB {
		t.Errorf("rollups hold %v TB, the in-memory aggregator %v TB: rollups should be smaller", r.HeldTB, agg.HeldTB)
	}
}

func TestWallTimeAndCostByHand(t *testing.T) {
	c := Cluster{Nodes: 100, CoresPerNode: 10, Efficiency: 0.5}
	// 5,000 core-hours over 500 useful cores is 10 hours.
	if got := c.Wall(5000); math.Abs(got-10*3600) > 1e-6 {
		t.Errorf("wall = %v s, want 36000", got)
	}
	// 2,000 core-hours at $0.05 for 4 million users is $25 per million.
	if got := CostPerMillionUsers(2000, 4e6, 0.05); math.Abs(got-25) > 1e-9 {
		t.Errorf("cost = %v, want 25", got)
	}
}

func TestMeasuredRatesAreWhatTheREADMEReports(t *testing.T) {
	r := Measured()
	// 20M plays in 3.5 s on one worker is 175 core-seconds per billion plays.
	if math.Abs(r.AggregateCoreSecPerBillionPlays-175) > 1e-6 {
		t.Errorf("aggregation rate %v, want 175", r.AggregateCoreSecPerBillionPlays)
	}
	if r.ExactCoreSecPerPair <= 0 || r.ALSFlopsPerCoreSec < 5e8 || r.ALSFlopsPerCoreSec > 1e9 {
		t.Errorf("implausible exact or ALS rate: %+v", r)
	}
}

// Reading the logs costs several times what aggregating them does, which is why
// the decoder was measured: a rate that starts after decoding leaves out the
// largest single compute cost.
func TestDecodingCostsSeveralTimesTheAggregation(t *testing.T) {
	stages := Project(spotify, Measured())
	decode, aggregate := stage(t, stages, "decode"), stage(t, stages, "aggregate")
	if ratio := decode.CoreHours / aggregate.CoreHours; ratio < 5 || ratio > 10 {
		t.Errorf("decoding takes %v core-hours and aggregating %v: expected between 5 and 10 times more, got %.1f", decode.CoreHours, aggregate.CoreHours, ratio)
	}
	if !strings.Contains(decode.Note, "TB") {
		t.Errorf("note %q should say how much JSON is read", decode.Note)
	}
}

func TestPlaysIncludeTheSkipsThatStreamsLeaveOut(t *testing.T) {
	r := Measured()
	streams, plays := spotify.Streams(), spotify.Plays(r)
	if want := streams / 0.74; math.Abs(plays-want) > 1 {
		t.Errorf("plays = %v, want streams over the stream share (%v)", plays, want)
	}
	if plays <= streams {
		t.Error("play events include the skips, so there must be more of them than streams")
	}
}
