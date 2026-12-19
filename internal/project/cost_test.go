package project

import (
	"math"
	"strings"
	"testing"
)

func near(got, want, tol float64) bool { return math.Abs(got-want) <= tol*math.Abs(want) }

func TestFromMAUByHand(t *testing.T) {
	s := FromMAU("x", 788e6, 10, 0.6)
	// 788M x 10 = 7.88B streams a day; x 319 days = 2.51372e12; 60% of 788M = 472.8M.
	if !near(s.StreamsPerDay, 7.88e9, 1e-12) || !near(s.Streams(), 2.51372e12, 1e-12) || !near(s.EligibleUsers, 472.8e6, 1e-12) {
		t.Errorf("%+v streams %v", s, s.Streams())
	}
}

// Worked outside Go from the README's raw measurements (scripts/check_projection.py):
// 8B streams a day gives 1,225 core-hours to decode.
func TestDecodeMatchesAnIndependentCalculation(t *testing.T) {
	s := FromMAU("x", 470e6/0.6, 8e9/(470e6/0.6), 0.6)
	if got := Pick(Project(s, Measured()), KeyDecode).CoreHours; !near(got, 1225, 0.005) {
		t.Errorf("decode = %v core-hours, want about 1225", got)
	}
}

func TestPipelineRunsOneAggregationAndOneTwinSearch(t *testing.T) {
	stages := Project(FromMAU("x", 788e6, 10, 0.6), Measured())
	got := Pipeline(stages, KeyAggregateRoll, KeyTwinGraphIndex)
	var aggregates, twins int
	for _, s := range got {
		switch s.Key {
		case KeyAggregateRAM, KeyAggregateRoll:
			aggregates++
		case KeyTwinExactLoop, KeyTwinExactBLAS, KeyTwinGraphIndex:
			twins++
		}
	}
	if aggregates != 1 || twins != 1 || len(got) != 7 {
		t.Errorf("%d aggregations, %d twin searches, %d stages", aggregates, twins, len(got))
	}
	if n := len(Pipeline(stages, KeyAggregateRoll, "")); n != 6 {
		t.Errorf("without a twin search the pipeline has %d stages, want 6", n)
	}
}

func TestCostByHand(t *testing.T) {
	stages := []Stage{
		{Key: KeyDecode, CoreHours: 100},
		{Key: KeyAggregateRAM, CoreHours: 50, MovedTB: 10, MemoryBound: true},
		{Key: KeyFans, CoreHours: 10},
	}
	st := Stack{
		Prices:      Prices{CPU: 0.04, MemoryOptimised: 0.06, CrossAZPerGB: 0.02},
		Utilisation: 0.5, Aggregate: KeyAggregateRAM, FansSkew: 3, CrossAZShare: 0.5,
	}
	// decode 100/0.5 x 0.04 = 8; aggregate 50/0.5 x 0.06 = 6; fans 10/0.5 x 3 x 0.04 = 2.4;
	// shuffle 10 TB x 1000 x 0.5 = 5,000 GB x 0.02 = 100.
	if got := Cost(stages, st, "").Total(); !near(got, 116.4, 1e-9) {
		t.Errorf("total = %v, want 116.4", got)
	}
}

func TestEachStackCostsLessThanTheOneBeforeIt(t *testing.T) {
	stages := Project(FromMAU("x", 788e6, 10, 0.6), Measured())
	stacks := Stacks()
	for _, twin := range []string{"", KeyTwinGraphIndex, KeyTwinExactBLAS, KeyTwinExactLoop} {
		for i := 1; i < len(stacks); i++ {
			worse, better := Cost(stages, stacks[i-1], twin).Total(), Cost(stages, stacks[i], twin).Total()
			if better >= worse {
				t.Errorf("twin %q: %q costs $%.4g, not less than %q at $%.4g", twin, stacks[i].Name, better, stacks[i-1].Name, worse)
			}
		}
	}
}

// Even with the search done as a matrix product, exact is hundreds of times the index.
func TestExactSearchStaysFarAboveTheIndexAtMatrixSpeed(t *testing.T) {
	stages := Project(FromMAU("x", 788e6, 10, 0.6), Measured())
	exact, graph := Pick(stages, KeyTwinExactBLAS).CoreHours, Pick(stages, KeyTwinGraphIndex).CoreHours
	if ratio := exact / graph; ratio < 100 || ratio > 1000 {
		t.Errorf("exact at matrix speed is %.0f times the index, want hundreds", ratio)
	}
	if loop := Pick(stages, KeyTwinExactLoop).CoreHours; loop < 20*exact {
		t.Errorf("the Go loop (%v) should be more than 20 times the matrix product (%v)", loop, exact)
	}
}

func TestEveryStageShowsItsArithmetic(t *testing.T) {
	for _, s := range Project(FromMAU("x", 788e6, 10, 0.6), Measured()) {
		if !strings.Contains(s.Calc, "core-h") {
			t.Errorf("%s: calc %q does not end in core-hours", s.Name, s.Calc)
		}
	}
}
