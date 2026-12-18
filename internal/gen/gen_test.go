package gen

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

var testCfg = Config{Seed: 7, Users: 2000, Plays: 200_000}

func mustNew(t testing.TB, cfg Config) *Dataset {
	t.Helper()
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDeterministic(t *testing.T) {
	a := slices.Collect(mustNew(t, testCfg).Events())
	b := slices.Collect(mustNew(t, testCfg).Events())
	if !slices.Equal(a, b) {
		t.Error("same config produced different events")
	}
	other := testCfg
	other.Seed++
	if slices.Equal(a, slices.Collect(mustNew(t, other).Events())) {
		t.Error("different seeds produced identical events")
	}
}

func TestEventTotals(t *testing.T) {
	n := len(slices.Collect(mustNew(t, testCfg).Events()))
	if lo, hi := testCfg.Plays-testCfg.Users, testCfg.Plays+testCfg.Users; n < lo || n > hi {
		t.Errorf("got %d events, want within [%d, %d]", n, lo, hi)
	}
}

func TestEventsAreValid(t *testing.T) {
	d := mustNew(t, testCfg)
	end := uint32(windowStart + (windowDays+1)*86400)
	lastTime := map[uint32]uint32{}
	for e := range d.Events() {
		if int(e.User) >= testCfg.Users || int(e.Artist) >= d.world.artists {
			t.Fatalf("id out of range: %+v", e)
		}
		if e.Track < d.world.trackStart[e.Artist] || e.Track >= d.world.trackStart[e.Artist+1] {
			t.Fatalf("track %d does not belong to artist %d", e.Track, e.Artist)
		}
		if e.Time < uint32(windowStart)-86400 || e.Time > end {
			t.Fatalf("time outside the window: %+v", e)
		}
		if e.Time < lastTime[e.User] {
			t.Fatalf("user %d events out of order", e.User)
		}
		lastTime[e.User] = e.Time
	}
}

func TestArtistPopularityIsSkewed(t *testing.T) {
	plays := map[uint32]int{}
	total := 0
	for e := range mustNew(t, testCfg).Events() {
		plays[e.Artist]++
		total++
	}
	top := 0
	for _, n := range plays {
		top = max(top, n)
	}
	if share := float64(top) / float64(total); share < 0.05 {
		t.Errorf("top artist has %.1f%% of plays, want a giant above 5%%", share*100)
	}
	if len(plays) < 500 {
		t.Errorf("only %d distinct artists played, want a long tail", len(plays))
	}
}

func TestHeavyListenersPlayMore(t *testing.T) {
	d := mustNew(t, testCfg)
	perUser := make([]int, testCfg.Users)
	for e := range d.Events() {
		perUser[e.User]++
	}
	var heavy, other, nHeavy int
	for i, u := range d.users {
		if u.Heavy {
			heavy += perUser[i]
			nHeavy++
		} else {
			other += perUser[i]
		}
	}
	if nHeavy == 0 {
		t.Fatal("no heavy listeners generated")
	}
	avgHeavy, avgOther := float64(heavy)/float64(nHeavy), float64(other)/float64(testCfg.Users-nHeavy)
	if avgHeavy < 10*avgOther {
		t.Errorf("heavy average %.0f, others %.0f: want at least 10x", avgHeavy, avgOther)
	}
}

func TestTasteFollowsCountry(t *testing.T) {
	for _, u := range mustNew(t, testCfg).users {
		if u.Country == "JP" && u.Groups[0] != "j-pop" {
			t.Fatalf("JP user %d has main taste %q", u.ID, u.Groups[0])
		}
	}
}

func TestSomeUsersHaveTwoTastes(t *testing.T) {
	multi := 0
	for _, u := range mustNew(t, testCfg).users {
		if len(u.Groups) == 2 {
			multi++
		}
	}
	if multi == 0 {
		t.Error("expected some multi-taste users")
	}
}

func TestSkipsAndFullListens(t *testing.T) {
	skips, total := 0, 0
	for e := range mustNew(t, testCfg).Events() {
		total++
		if e.MsPlayed < 30_000 {
			skips++
		}
	}
	if share := float64(skips) / float64(total); share < 0.15 || share > 0.25 {
		t.Errorf("skip share %.2f, want about 0.2", share)
	}
}

func TestBinaryRoundTrip(t *testing.T) {
	want := slices.Collect(mustNew(t, testCfg).Events())
	var buf bytes.Buffer
	if err := writeEvents(&buf, slices.Values(want)); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != len(want)*eventSize {
		t.Fatalf("wrote %d bytes, want %d", buf.Len(), len(want)*eventSize)
	}

	var got []Event
	for e, err := range ReadEvents(bytes.NewReader(buf.Bytes())) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, e)
	}
	if !slices.Equal(got, want) {
		t.Error("round trip changed the events")
	}
}

func TestReadEventsRejectsTruncatedRecord(t *testing.T) {
	var gotErr error
	for _, err := range ReadEvents(bytes.NewReader(make([]byte, eventSize+3))) {
		gotErr = err
	}
	if gotErr == nil {
		t.Error("expected an error for a partial trailing record")
	}
}

func TestJSONLUsesExportFieldNames(t *testing.T) {
	d := mustNew(t, Config{Seed: 1, Users: 50, Plays: 1000})
	dir := t.TempDir()
	want, err := d.Write(dir, FormatJSONL)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "plays.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	if len(lines) != want {
		t.Fatalf("got %d lines, wrote %d plays", len(lines), want)
	}
	var rec playRecord
	if err := json.Unmarshal(lines[0], &rec); err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse("2006-01-02 15:04", rec.EndTime); err != nil || rec.Artist == "" || rec.Track == "" {
		t.Errorf("unexpected first record: %+v (%v)", rec, err)
	}
}

func TestWriteRejectsUnknownFormat(t *testing.T) {
	d := mustNew(t, Config{Seed: 1, Users: 50, Plays: 1000})
	if _, err := d.Write(t.TempDir(), "xml"); err == nil {
		t.Error("expected an error")
	}
}

func TestConfigValidation(t *testing.T) {
	bad := map[string]Config{
		"no users":       {Users: 0, Plays: 10},
		"fewer plays":    {Users: 10, Plays: 5},
		"too few artist": {Users: 10, Plays: 100, Artists: 10},
	}
	for name, cfg := range bad {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func BenchmarkEvents(b *testing.B) {
	d := mustNew(b, Config{Seed: 1, Users: 10_000, Plays: 1_000_000})
	b.ResetTimer()
	for range b.N {
		for range d.Events() {
		}
	}
}
