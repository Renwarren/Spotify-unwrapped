// Command project prints what each stage of the pipeline would cost at
// Spotify's scale, from the costs measured on this laptop.
package main

import (
	"flag"
	"fmt"
	"time"

	"unwrapped/internal/project"
)

// Monthly users and the counter's 342 million opens are Spotify's. Nothing
// published gives daily users, so the volume is a guess: streams per monthly
// user per day, which is the share of them listening on a day times the streams
// each plays. 10 is 40% of users at 25 streams. 14 is the newsroom's record day
// (over 11 billion) spread over every monthly user, so it is a ceiling.
const mau = 788e6

func main() {
	nodes := flag.Int("nodes", 1000, "machines in the cluster")
	cores := flag.Int("cores", 16, "cores per machine")
	efficiency := flag.Float64("efficiency", 0.5, "share of each core's time that is useful work")
	explain := flag.Bool("explain", false, "print the arithmetic behind every figure")
	flag.Parse()
	cluster := project.Cluster{Nodes: *nodes, CoresPerNode: *cores, Efficiency: *efficiency}

	scenarios := []project.Scenario{
		project.FromMAU("floor: 5 streams per monthly user per day, 342M eligible (the opens by Dec 18)", mau, 5, 342e6/mau),
		project.FromMAU("central: 10 streams per monthly user per day, 60% eligible", mau, 10, 0.6),
		project.FromMAU("heavy: 14 streams per monthly user per day (the record day, sustained), 80% eligible", mau, 14, 0.8),
	}
	rates := project.Measured()
	fmt.Printf("%.0fM monthly users. Wall time: %d machines x %d cores at %.0f%% efficiency.\n", mau/1e6, *nodes, *cores, *efficiency*100)
	for _, s := range scenarios {
		stages := project.Project(s, rates)
		fmt.Printf("\n%s\n%.4g streams a day, %.4g streams and %.4g plays in the window, %.4g eligible\n",
			s.Name, s.StreamsPerDay, s.Streams(), s.Plays(rates), s.EligibleUsers)
		fmt.Printf("%-48s %12s %10s %9s %9s\n", "stage", "core-hours", "moved TB", "held TB", "wall*")
		for _, st := range stages {
			fmt.Printf("%-48s %12.4g %10.3g %9.3g %9s\n", st.Name, st.CoreHours, st.MovedTB, st.HeldTB, wall(cluster.Wall(st.CoreHours)))
			if *explain {
				fmt.Printf("    %s\n", st.Calc)
			}
		}
		rollups := project.Pipeline(stages, project.KeyAggregateRoll, project.KeyTwinGraphIndex)
		fmt.Printf("%-48s %12.4g\n", "pipeline: rollups, graph index", sum(rollups))
		fmt.Printf("%-48s %12.4g\n", "pipeline: in memory, graph index", sum(project.Pipeline(stages, project.KeyAggregateRAM, project.KeyTwinGraphIndex)))
		printCosts(stages, *explain)
	}
	fmt.Println("\n* wall is compute only. Every rate was measured on data already in memory, so reading, shuffling over a network and storing are not in it.")
}

func printCosts(stages []project.Stage, explain bool) {
	twins := []struct{ name, key string }{
		{"no twin", ""},
		{"+graph index", project.KeyTwinGraphIndex},
		{"+exact (matrix product)", project.KeyTwinExactBLAS},
		{"+exact (Go loop)", project.KeyTwinExactLoop},
	}
	fmt.Printf("\nAWS cost in dollars: compute and cross-zone shuffle only\n%-62s", "")
	for _, t := range twins {
		fmt.Printf(" %24s", t.name)
	}
	fmt.Println()
	for _, st := range project.Stacks() {
		fmt.Printf("%-62s", st.Name)
		for _, t := range twins {
			fmt.Printf(" %24.4g", project.Cost(stages, st, t.key).Total())
		}
		fmt.Println()
	}
	if !explain {
		return
	}
	for _, st := range project.Stacks() {
		fmt.Printf("\n%s (utilisation %.3g, fans skew %.3g, %.0f%% of shuffle crosses zones)\n", st.Name, st.Utilisation, st.FansSkew, st.CrossAZShare*100)
		for _, l := range project.Cost(stages, st, project.KeyTwinExactBLAS).Lines {
			fmt.Printf("  %-46s $%-10.4g %s\n", l.Item, l.Dollars, l.Calc)
		}
	}
}

func sum(stages []project.Stage) float64 {
	var total float64
	for _, st := range stages {
		total += st.CoreHours
	}
	return total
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
