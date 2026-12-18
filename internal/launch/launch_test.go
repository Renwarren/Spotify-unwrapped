package launch

import (
	"math"
	"testing"
	"time"

	"unwrapped/internal/counter"
)

var eightAM = time.Date(2026, 12, 2, 8, 0, 0, 0, eastern)

func TestFitHitsWhatItWasGiven(t *testing.T) {
	c, err := Fit(eightAM, 2)
	if err != nil {
		t.Fatal(err)
	}
	h1 := Readings[0].At.Sub(eightAM).Hours()
	h2 := Readings[1].At.Sub(eightAM).Hours()
	for _, tc := range []struct {
		name      string
		got, want float64
	}{
		{"opened at the first reading", c.Opened(h1), float64(Readings[0].Opened)},
		{"opened at the second reading", c.Opened(h2), float64(Readings[1].Opened)},
		{"speed at the second reading", c.Rate(h2), PerSecondAtSecondReading * 3600},
	} {
		if math.Abs(tc.got-tc.want)/tc.want > 1e-6 {
			t.Errorf("%s: %.0f, want %.0f", tc.name, tc.got, tc.want)
		}
	}
}

func TestCurveOnlyEverSlowsDownAndGrows(t *testing.T) {
	c, err := Fit(eightAM, 2)
	if err != nil {
		t.Fatal(err)
	}
	for h := 0.0; h < 400; h += 7 {
		if c.Rate(h+7) >= c.Rate(h) || c.Opened(h+7) <= c.Opened(h) {
			t.Fatalf("at %vh the rate should fall and the total should grow", h)
		}
	}
}

// The third reading is never given to the fit, so predicting it is a real test.
func TestThirdReadingIsPredictedWithinTenPercent(t *testing.T) {
	for _, hour := range []int{0, 4, 8, 12} {
		launch := time.Date(2026, 12, 2, hour, 0, 0, 0, eastern)
		c, err := Fit(launch, 2)
		if err != nil {
			t.Fatalf("launch at %02d:00: %v", hour, err)
		}
		got := c.Opened(Readings[2].At.Sub(launch).Hours())
		want := float64(Readings[2].Opened)
		if rel := (got - want) / want; math.Abs(rel) > 0.10 {
			t.Errorf("launch at %02d:00: predicted %.1fM, read %.1fM (%+.1f%%)", hour, got/1e6, want/1e6, rel*100)
		}
	}
}

func TestFitRefusesWhatItCannotSeparate(t *testing.T) {
	if _, err := Fit(Readings[0].At.Add(time.Hour), 2); err == nil {
		t.Error("a launch after the first reading should be refused")
	}
	if _, err := Fit(time.Date(2026, 12, 2, 12, 0, 0, 0, eastern), 8); err == nil {
		t.Error("a slow spike launched late cannot be told from the tail, and should be refused")
	}
}

func TestSimulatedOpensFollowTheCurve(t *testing.T) {
	c, err := Fit(eightAM, 2)
	if err != nil {
		t.Fatal(err)
	}
	const seconds = 6 * 3600
	var total int64
	for _, n := range Simulate(c, seconds, 1) {
		total += int64(n)
	}
	want := c.Opened(seconds / 3600)
	if rel := math.Abs(float64(total)-want) / want; rel > 0.001 {
		t.Errorf("simulated %d opens in six hours, curve says %.0f (%.3f%% off)", total, want, rel*100)
	}
	if a, b := Simulate(c, 100, 1), Simulate(c, 100, 1); a[50] != b[50] {
		t.Error("the same seed should give the same opens")
	}
}

func TestReplayShowsALaggingButCorrectTotal(t *testing.T) {
	opens := []int32{100, 100, 100, 100, 100, 100}
	src := counter.NewSharded(8)
	view := counter.NewCached(src)
	shown := Replay(opens, src, view, func(s int) bool { return s%3 == 2 })

	want := []int64{0, 0, 300, 300, 300, 600}
	for i := range want {
		if shown[i] != want[i] {
			t.Errorf("second %d shows %d, want %d", i, shown[i], want[i])
		}
	}
	if src.Total() != 600 {
		t.Errorf("true total %d, want 600: the lag must not lose opens", src.Total())
	}
}
