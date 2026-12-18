package hll

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

func mustNew(t *testing.T, p uint8) *Sketch {
	t.Helper()
	s, err := New(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestEmptyAndPrecisionLimits(t *testing.T) {
	if got := mustNew(t, 12).Estimate(); got != 0 {
		t.Errorf("empty sketch estimates %v, want 0", got)
	}
	for _, p := range []uint8{0, 6, 19} {
		if _, err := New(p); err == nil {
			t.Errorf("precision %d should be refused", p)
		}
	}
	if mustNew(t, 14).Bytes() != 16384 {
		t.Error("precision 14 should use 16 KiB")
	}
}

func TestEstimateIsWithinTheExpectedError(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, p := range []uint8{10, 12, 14} {
		for _, n := range []int{10, 100, 1000, 10_000, 100_000, 1_000_000} {
			s := mustNew(t, p)
			for range n {
				s.Add(r.Uint64())
			}
			// Four standard errors; one more fixed run per case, so this is
			// deterministic, and wide enough to hold the known small-range bias.
			tolerance := 4 * s.StdError()
			if err := math.Abs(s.Estimate()-float64(n)) / float64(n); err > tolerance {
				t.Errorf("p=%d n=%d: estimate %.0f is %.2f%% off, want within %.2f%%", p, n, s.Estimate(), err*100, tolerance*100)
			}
		}
	}
}

func TestSequentialIDsAreEstimatedAsWellAsRandomOnes(t *testing.T) {
	s := mustNew(t, 14)
	for i := range 500_000 {
		s.Add(uint64(i))
	}
	if err := math.Abs(s.Estimate()-500_000) / 500_000; err > 4*s.StdError() {
		t.Errorf("sequential keys estimated %.0f, %.2f%% off", s.Estimate(), err*100)
	}
}

func TestDuplicatesChangeNothing(t *testing.T) {
	s := mustNew(t, 12)
	for i := range 1000 {
		s.Add(uint64(i))
	}
	before := slices.Clone(s.regs)
	for range 5 {
		for i := range 1000 {
			s.Add(uint64(i))
		}
	}
	if !slices.Equal(before, s.regs) {
		t.Error("adding keys again changed the registers")
	}
}

func TestMergeEqualsTheSketchOfTheUnion(t *testing.T) {
	a, b, both := mustNew(t, 12), mustNew(t, 12), mustNew(t, 12)
	for i := range 40_000 {
		key := uint64(i * 7)
		both.Add(key)
		if i%3 == 0 {
			a.Add(key)
		} else {
			b.Add(key)
		}
	}
	// Overlapping keys must not be counted twice.
	for i := range 5000 {
		a.Add(uint64(i * 7))
	}
	if err := a.Merge(b); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.regs, both.regs) {
		t.Error("merged registers differ from the sketch of the union")
	}
	if err := a.Merge(mustNew(t, 10)); err == nil {
		t.Error("merging different precisions should be refused")
	}
}
