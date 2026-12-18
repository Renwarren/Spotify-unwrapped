// Command launch fits the opened-Wrapped counter to the three phone readings,
// checks the fit on the reading it was not given, and replays the counter.
package main

import (
	"flag"
	"fmt"
	"log"
	"time"

	"unwrapped/internal/counter"
	"unwrapped/internal/launch"
)

func main() {
	launchAt := flag.String("launch", "2026-12-02T08:00", "launch moment, Eastern time (December has no daylight saving)")
	tau1 := flag.Float64("tau1", 2, "decay time of the launch spike, in hours (an assumption: nothing observed fixes it)")
	seed := flag.Uint64("seed", 1, "random seed for the simulated opens")
	flag.Parse()

	eastern := time.FixedZone("EST", -5*3600)
	start, err := time.ParseInLocation("2006-01-02T15:04", *launchAt, eastern)
	if err != nil {
		log.Fatal(err)
	}
	c, err := launch.Fit(start, *tau1)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("launch %s ET, spike decays over %.0f h\n", start.Format("Jan 2 15:04"), *tau1)
	fmt.Printf("fitted: %.0f opens/s at launch (spike %.0f + tail %.0f); the tail decays over %.0f h\n",
		(c.A1+c.A2)/3600, c.A1/3600, c.A2/3600, c.Tau2)

	r3 := launch.Readings[2]
	predicted := c.Opened(r3.At.Sub(start).Hours())
	fmt.Printf("\nheld-out reading, %s: predicted %.1fM, read %.1fM (%+.1f%%)\n",
		r3.At.Format("Jan 2 15:04"), predicted/1e6, float64(r3.Opened)/1e6, (predicted-float64(r3.Opened))/float64(r3.Opened)*100)

	fmt.Println("\nhow much the unknown launch hour matters:")
	for _, hour := range []int{0, 3, 6, 8, 10, 12} {
		at := time.Date(2026, 12, 2, hour, 0, 0, 0, eastern)
		fit, err := launch.Fit(at, *tau1)
		if err != nil {
			fmt.Printf("  %02d:00  %v\n", hour, err)
			continue
		}
		got := fit.Opened(r3.At.Sub(at).Hours())
		fmt.Printf("  %02d:00  %6.0f opens/s at launch, held-out reading %+.1f%%\n",
			hour, (fit.A1+fit.A2)/3600, (got-float64(r3.Opened))/float64(r3.Opened)*100)
	}

	// Replay up to the second reading's neighbourhood and show what a phone sees.
	second := launch.Readings[1].At
	around := int(second.Sub(start).Seconds())
	opens := launch.Simulate(c, around+60, *seed)
	total := counter.NewSharded(64)
	view := counter.NewCached(total)
	shown := launch.Replay(opens, total, view, func(int) bool { return true })

	fmt.Printf("\nrefreshing the cached total once a second, around %s (the 7.5 s recording):\n", second.Format("Jan 2 15:04"))
	for s := around - 3; s <= around+4; s++ {
		fmt.Printf("  %s  shown %d  (+%d)\n", start.Add(time.Duration(s)*time.Second).Format("15:04:05"), shown[s], shown[s]-shown[s-1])
	}
	fmt.Printf("true total %d, shown %d: the screen is at most one refresh behind\n", total.Total(), view.Value())
}
