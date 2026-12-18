package ingest

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"unwrapped/internal/model"
)

const twoPlays = `[ {
  "endTime" : "2025-12-16 02:00",
  "artistName" : "LAURA LAVI",
  "trackName" : "i hate 2 hate u",
  "msPlayed" : 15960
}, {
  "endTime" : "2025-12-16 02:01",
  "artistName" : "珀",
  "trackName" : "眩耀",
  "msPlayed" : 30140
} ]`

func collect(t *testing.T, seq func(func(model.Play, error) bool)) []model.Play {
	t.Helper()
	var plays []model.Play
	seq(func(p model.Play, err error) bool {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		plays = append(plays, p)
		return true
	})
	return plays
}

func TestPlays(t *testing.T) {
	plays := collect(t, Plays(strings.NewReader(twoPlays)))
	if len(plays) != 2 {
		t.Fatalf("got %d plays, want 2", len(plays))
	}
	want := model.Play{
		EndTime:  time.Date(2025, 12, 16, 2, 0, 0, 0, time.UTC),
		Artist:   "LAURA LAVI",
		Track:    "i hate 2 hate u",
		MsPlayed: 15960,
	}
	if plays[0] != want {
		t.Errorf("got %+v, want %+v", plays[0], want)
	}
	if plays[1].Artist != "珀" {
		t.Errorf("non-ASCII artist lost: %q", plays[1].Artist)
	}
}

func TestPlaysEmpty(t *testing.T) {
	if plays := collect(t, Plays(strings.NewReader("[]"))); len(plays) != 0 {
		t.Errorf("got %d plays, want 0", len(plays))
	}
}

func TestPlaysErrors(t *testing.T) {
	tests := map[string]string{
		"truncated": twoPlays[:len(twoPlays)-20],
		"bad time":  `[{"endTime":"yesterday","artistName":"a","trackName":"t","msPlayed":1}]`,
		"not array": `{}`,
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			var gotErr error
			for _, err := range Plays(strings.NewReader(input)) {
				if err != nil {
					gotErr = err
				}
			}
			if gotErr == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestPlaysStopsEarly(t *testing.T) {
	n := 0
	for range Plays(strings.NewReader(twoPlays)) {
		n++
		break
	}
	if n != 1 {
		t.Errorf("got %d iterations, want 1", n)
	}
}

func TestPlaysFromFSReadsFilesInOrder(t *testing.T) {
	fsys := fstest.MapFS{
		"StreamingHistory_music_1.json":   {Data: []byte(`[{"endTime":"2026-01-01 00:00","artistName":"b","trackName":"t","msPlayed":1}]`)},
		"StreamingHistory_music_0.json":   {Data: []byte(`[{"endTime":"2025-12-31 00:00","artistName":"a","trackName":"t","msPlayed":1}]`)},
		"StreamingHistory_podcast_0.json": {Data: []byte(`[]`)},
	}
	plays := collect(t, PlaysFromFS(fsys))
	if len(plays) != 2 || plays[0].Artist != "a" || plays[1].Artist != "b" {
		t.Errorf("got %+v", plays)
	}
}

func TestPlaysFromFSNamesBadFile(t *testing.T) {
	fsys := fstest.MapFS{"StreamingHistory_music_0.json": {Data: []byte(`[{`)}}
	for _, err := range PlaysFromFS(fsys) {
		if err == nil || !strings.Contains(err.Error(), "StreamingHistory_music_0.json") {
			t.Fatalf("error should name the file, got %v", err)
		}
		return
	}
	t.Fatal("expected an error")
}

func TestReadWrapped(t *testing.T) {
	const doc = `{
  "topArtists": {"topArtistUris": ["spotify:artist:a"], "numUniqueArtists": 7, "topNPercentileFan": 0.0129, "topArtistMsPlayed": 500},
  "topTracks": {"topTracks": [{"trackUri": "spotify:track:t", "count": 3, "msPlayed": 900}], "numUniqueTracks": 2},
  "yearlyMetrics": {"totalMsListened": 1000},
  "party": {"totalNumListeningMinutes": 60, "totalNumListeningDays": 4, "streakNumListeningDays": 2},
  "somethingNew": {}
}`
	w, err := ReadWrapped(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if w.TopArtists.UniqueArtists != 7 || w.TopTracks.Tracks[0].Count != 3 ||
		w.Yearly.TotalMs != 1000 || w.Party.LongestStreak != 2 {
		t.Errorf("unexpected decode: %+v", w)
	}
}

// BenchmarkPlays measures decoding the export's JSON, one record at a time. The
// records are shaped like the real ones: pretty-printed, with names of typical length.
func BenchmarkPlays(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("[ ")
	const records = 50_000
	for i := range records {
		if i > 0 {
			sb.WriteString(", ")
		}
		fmt.Fprintf(&sb, "{\n  \"endTime\" : \"2026-03-%02d %02d:%02d\",\n  \"artistName\" : \"Artist number %d\",\n  \"trackName\" : \"A song title %d\",\n  \"msPlayed\" : %d\n}",
			1+i%28, i%24, i%60, i%5000, i, 30_000+i%200_000)
	}
	sb.WriteString(" ]")
	data := sb.String()

	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for range b.N {
		n := 0
		for _, err := range Plays(strings.NewReader(data)) {
			if err != nil {
				b.Fatal(err)
			}
			n++
		}
		if n != records {
			b.Fatalf("decoded %d plays, want %d", n, records)
		}
	}
	b.ReportMetric(float64(records)*float64(b.N)/b.Elapsed().Seconds(), "plays/s")
}
