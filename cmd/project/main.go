// Command project prints what each stage of the pipeline would cost at
// Spotify's scale, from the costs measured on this laptop.
package main

import (
	"flag"
	"fmt"
	"time"

	"unwrapped/internal/project"
)

func main() {
	nodes := flag.Int("nodes", 1000, "machines in the cluster")
	cores := flag.Int("cores", 16, "cores per machine")
	efficiency := flag.Float64("efficiency", 0.5, "share of each core's time that is useful work")
	price := flag.Float64("price", 0.04, "dollars per core-hour (an assumption, not a Spotify figure)")
	flag.Parse()
	cluster := project.Cluster{Nodes: *nodes, CoresPerNode: *cores, Efficiency: *efficiency}

	// Monthly users and the counter's 342 million opens are Spotify's. Streams a
	// day and eligibility are estimates: nothing found gives daily users, so the
	// scenarios are daily users times streams each, and 4 billion streams a day
	// is 13 each for 300 million people, half of what the real export in this
	// repository does on a day it listens.
	scenarios := []project.Scenario{
		{Name: "floor: 4B streams a day (300M daily users x 13), 342M eligible (the people who had opened by Dec 18)", StreamsPerDay: 4e9, WindowDays: 319, EligibleUsers: 342e6},
		{Name: "central: 8B streams a day (300M daily users x 27), 470M eligible (60% of monthly users)", StreamsPerDay: 8e9, WindowDays: 319, EligibleUsers: 470e6},
		{Name: "heavy: 11B streams a day (the record day, sustained), 630M eligible (80%)", StreamsPerDay: 11e9, WindowDays: 319, EligibleUsers: 630e6},
	}
	for i := range scenarios {
		s := &scenarios[i]
		s.AdultShare, s.Artists, s.ArtistsPerUser = 0.84, 10e6, 41
	}

	rates := project.Measured()
	fmt.Printf("cluster: %d machines x %d cores at %.0f%% efficiency; compute at $%.2f per core-hour\n", *nodes, *cores, *efficiency*100, *price)
	for _, s := range scenarios {
		fmt.Printf("\n%s\n%.2e streams, %.2e plays with the skips, in the window\n", s.Name, s.Streams(), s.Plays(rates))
		fmt.Printf("%-44s %12s %10s %10s %9s %9s\n", "stage", "core-hours", "$/M users", "moved TB", "held TB", "wall*")
		var total float64
		for _, st := range project.Project(s, rates) {
			total += st.CoreHours
			fmt.Printf("%-44s %12.3g %10.2f %10.3g %9.3g %9s\n", st.Name, st.CoreHours,
				project.CostPerMillionUsers(st.CoreHours, s.EligibleUsers, *price), st.MovedTB, st.HeldTB, wall(cluster.Wall(st.CoreHours)))
		}
		fmt.Printf("%-44s %12.3g %10.2f\n", "all stages, exact search left out", total-exactSearch(s, rates), project.CostPerMillionUsers(total-exactSearch(s, rates), s.EligibleUsers, *price))
	}
	fmt.Println("\n* wall is compute only, on the cluster above. Every rate was measured on data already in memory, so reading, shuffling over a network and storing are not in it.")
}

func exactSearch(s project.Scenario, r project.Rates) float64 {
	for _, st := range project.Project(s, r) {
		if st.Name == "nearest twin, exact search" {
			return st.CoreHours
		}
	}
	return 0
}

func wall(seconds float64) string {
	d := time.Duration(seconds * float64(time.Second))
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%.1f s", seconds)
	case d < time.Hour:
		return fmt.Sprintf("%.1f min", seconds/60)
	case d < 48*time.Hour:
		return fmt.Sprintf("%.1f h", seconds/3600)
	default:
		return fmt.Sprintf("%.0f days", seconds/86400)
	}
}
