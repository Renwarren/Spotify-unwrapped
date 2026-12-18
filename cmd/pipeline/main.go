// Command pipeline runs a real Spotify export through the Wrapped stories and,
// given Spotify's own numbers, explains where ours differ.
package main

import (
	"flag"
	"fmt"
	"iter"
	"log"
	"os"
	"text/tabwriter"
	"time"
	_ "time/tzdata" // Windows has no zone database for LoadLocation

	"unwrapped/internal/ingest"
	"unwrapped/internal/model"
	"unwrapped/internal/stories"
	"unwrapped/internal/validate"
)

func main() {
	in := flag.String("in", "spotify_data", "directory with the StreamingHistory_music_*.json files")
	expectedPath := flag.String("expected", "", "JSON file with Spotify's in-app numbers")
	tz := flag.String("tz", "America/New_York", "listener's time zone, for the local-time variant")
	flag.Parse()

	loc, err := time.LoadLocation(*tz)
	if err != nil {
		log.Fatal(err)
	}
	plays := ingest.PlaysFromFS(os.DirFS(*in))

	base, err := run(plays, stories.Wrapped2026())
	if err != nil {
		log.Fatal(err)
	}
	printReport(base)

	if *expectedPath == "" {
		return
	}
	f, err := os.Open(*expectedPath)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	want, err := validate.ReadExpected(f)
	if err != nil {
		log.Fatal(err)
	}
	printComparison(validate.Compare(base, want))
	printVariants(plays, want, loc)
}

func run(plays iter.Seq2[model.Play, error], rules stories.Rules) (stories.Report, error) {
	res, err := stories.Compute(plays, rules)
	if err != nil {
		return stories.Report{}, err
	}
	report, ok := res.Reports[0]
	if !ok {
		return stories.Report{}, fmt.Errorf("not eligible: %d plays read, %d counted", res.Plays, res.Counted)
	}
	return report, nil
}

func printReport(r stories.Report) {
	fmt.Printf("minutes %.0f, %d songs, %d artists\n", r.Minutes(), r.Songs, r.Artists)
	fmt.Printf("biggest day %s (%.0f minutes), first song %s - %s\n",
		r.BiggestDay.Format("2006-01-02"), float64(r.BiggestMs)/60_000, r.FirstSong.Artist, r.FirstSong.Track)
	fmt.Println("top artists:")
	for i, a := range r.TopArtists {
		fmt.Printf("  %d. %s (%d streams)\n", i+1, a.Artist, a.Streams)
	}
	fmt.Println("top songs:")
	for i, s := range r.TopSongs {
		fmt.Printf("  %d. %s - %s (%d streams)\n", i+1, s.Artist, s.Track, s.Streams)
	}
}

func printComparison(c validate.Comparison) {
	fmt.Println("\nagainst Spotify's in-app Wrapped:")
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "\tours\tspotify\tdiff")
	for _, m := range c.Metrics() {
		fmt.Fprintf(tw, "%s\t%.0f\t%.0f\t%+.1f%%\n", m.Name, m.Ours, m.Theirs, m.DeltaPct())
	}
	fmt.Fprintf(tw, "top artist\t%s\t%s\t\n", c.TopArtist.Ours, c.TopArtist.Theirs)
	tw.Flush()
}

// printVariants reruns the pipeline with one rule changed at a time, which
// shows how much of the gap each rule explains.
func printVariants(plays iter.Seq2[model.Play, error], want validate.Expected, loc *time.Location) {
	forever := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	variants := []struct {
		name  string
		rules stories.Rules
	}{
		{"published rules, UTC", stories.Wrapped2026()},
		{"published rules, " + loc.String(), stories.Wrapped2026In(loc)},
		{"count skips under 30 s", func() stories.Rules { r := stories.Wrapped2026(); r.MinPlayMs = 0; return r }()},
		{"ignore the Nov 15 cutoff", func() stories.Rules { r := stories.Wrapped2026(); r.End = forever; return r }()},
		{"whole history", func() stories.Rules {
			r := stories.Wrapped2026()
			r.Start, r.End = time.Time{}, forever
			return r
		}()},
	}
	fmt.Println("\nwhat each rule changes:")
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "variant\tminutes\tdiff\tsongs\tdiff\tartists\tdiff")
	for _, v := range variants {
		r, err := run(plays, v.rules)
		if err != nil {
			fmt.Fprintf(tw, "%s\t%v\n", v.name, err)
			continue
		}
		c := validate.Compare(r, want)
		fmt.Fprintf(tw, "%s\t%.0f\t%+.1f%%\t%d\t%+.1f%%\t%d\t%+.1f%%\n", v.name,
			c.Minutes.Ours, c.Minutes.DeltaPct(), r.Songs, c.Songs.DeltaPct(), r.Artists, c.Artists.DeltaPct())
	}
	tw.Flush()
}
