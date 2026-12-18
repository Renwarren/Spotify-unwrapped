package validate

import (
	"math"
	"os"
	"strings"
	"testing"

	"unwrapped/internal/ingest"
	"unwrapped/internal/stories"
)

func TestCompare(t *testing.T) {
	report := stories.Report{
		Ms: 60_000 * 990, Songs: 99, Artists: 50,
		TopArtists: []stories.Ranked{{Artist: "a"}},
	}
	c := Compare(report, Expected{Minutes: 1000, Songs: 100, Artists: 100, TopArtist: "a"})

	if got := c.Minutes.DeltaPct(); math.Abs(got+1) > 1e-9 {
		t.Errorf("minutes delta = %v, want -1", got)
	}
	if got := c.Artists.DeltaPct(); got != -50 {
		t.Errorf("artists delta = %v, want -50", got)
	}
	if c.TopArtist.Ours != "a" {
		t.Errorf("top artist = %q, want a", c.TopArtist.Ours)
	}
	if !math.IsNaN((Metric{Ours: 1}).DeltaPct()) {
		t.Error("a zero reference has no percentage")
	}
}

func TestReadExpected(t *testing.T) {
	e, err := ReadExpected(strings.NewReader(`{"minutes": 12.5, "songs": 3, "artists": 2, "topArtist": "x"}`))
	if err != nil {
		t.Fatal(err)
	}
	if e != (Expected{Minutes: 12.5, Songs: 3, Artists: 2, TopArtist: "x"}) {
		t.Errorf("got %+v", e)
	}
	if _, err := ReadExpected(strings.NewReader(`[]`)); err == nil {
		t.Error("expected an error for a non-object")
	}
}

// The end-to-end check: the real export, run through the pipeline, must land on
// the numbers Spotify showed in the app. It needs two local, untracked files.
func TestRealExportMatchesSpotify(t *testing.T) {
	const dir = "../../spotify_data"
	f, err := os.Open(dir + "/wrapped2026.json")
	if err != nil {
		t.Skip("spotify_data/wrapped2026.json not found")
	}
	defer f.Close()
	want, err := ReadExpected(f)
	if err != nil {
		t.Fatal(err)
	}

	res, err := stories.Compute(ingest.PlaysFromFS(os.DirFS(dir)), stories.Wrapped2026())
	if err != nil {
		t.Fatal(err)
	}
	report, ok := res.Reports[0]
	if !ok {
		t.Fatal("the real listener is not eligible")
	}
	got := Compare(report, want)

	// Minutes and songs follow from the published rules, so they must agree
	// closely. Artists cannot: the export names one artist per play, while the
	// app also credits featured artists, so ours may only undercount.
	for _, m := range []Metric{got.Minutes, got.Songs} {
		if d := math.Abs(m.DeltaPct()); d > 1.5 {
			t.Errorf("%s: ours %.0f, Spotify %.0f (%.1f%% off)", m.Name, m.Ours, m.Theirs, m.DeltaPct())
		}
	}
	if got.Artists.Ours > got.Artists.Theirs {
		t.Errorf("artists: ours %.0f exceeds Spotify's %.0f", got.Artists.Ours, got.Artists.Theirs)
	}
	if got.TopArtist.Ours != got.TopArtist.Theirs {
		t.Errorf("top artist: ours %q, Spotify %q", got.TopArtist.Ours, got.TopArtist.Theirs)
	}
}
