package stories

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"unwrapped/internal/gen"
	"unwrapped/internal/model"
)

func TestRollUpSumsPerUserDayAndSong(t *testing.T) {
	evs := []model.Event{
		ev(2, "2026-03-01 09:00", 7, 70, 40_000),
		ev(1, "2026-03-01 10:00", 1, 10, 60_000),
		ev(1, "2026-03-01 08:00", 1, 10, 30_000), // the day's earliest play
		ev(1, "2026-03-01 11:00", 2, 20, 50_000),
		ev(1, "2026-03-02 11:00", 1, 10, 60_000), // another day
		ev(1, "2026-03-01 12:00", 1, 11, 29_999), // a skip
	}
	r := RollUp(eventSeq(evs), 30_000)

	if len(r.Days) != 3 {
		t.Fatalf("got %d user-days, want 3", len(r.Days))
	}
	day1 := r.Days[0] // days run in order, users within a day in order
	if day1.User != 1 || day1.Ms != 140_000 || day1.N != 2 {
		t.Errorf("user 1 on March 1 = %+v", day1)
	}
	if want := at("2026-03-01 08:00"); int64(day1.First.Time) != want.Unix() {
		t.Errorf("first play at %d, want %d", day1.First.Time, want.Unix())
	}
	songs := r.Songs[day1.Start : day1.Start+day1.N]
	if want := (SongDay{Artist: 1, Track: 10, Streams: 2, Ms: 90_000}); songs[0] != want {
		t.Errorf("song 10 = %+v, want %+v", songs[0], want)
	}
	if r.Bytes() <= 0 {
		t.Error("rollup should report its size")
	}
}

func TestFromRollupsNeedsDayAlignedWindow(t *testing.T) {
	loc := time.FixedZone("UTC-5", -5*3600)
	if _, err := FromRollups(Rollup{}, Wrapped2026In(loc)); err == nil {
		t.Error("a window starting at local midnight should be refused")
	}
}

func TestRollupsKeepPlaysOutsideTheWindowOutOfTheReport(t *testing.T) {
	evs := append(eligibleEvents(1),
		ev(1, "2025-12-31 23:59", 0, 100, 60_000),
		ev(1, "2026-11-16 00:00", 0, 101, 60_000),
	)
	res, err := FromRollups(RollUp(eventSeq(evs), 30_000), Wrapped2026())
	if err != nil {
		t.Fatal(err)
	}
	if res.Counted != 30 || res.Reports[1].Songs != 30 {
		t.Errorf("counted %d plays and %d songs, want 30 and 30", res.Counted, res.Reports[1].Songs)
	}
}

// TestRollupsMatchV1 runs the two-phase path on generated data and expects the
// reports of the one-phase path.
func TestRollupsMatchV1(t *testing.T) {
	d, err := gen.New(gen.Config{Seed: 11, Users: 400, Plays: 120_000})
	if err != nil {
		t.Fatal(err)
	}
	rules := Wrapped2026()
	want := ComputeIDs(d.Events(), rules)
	got, err := FromRollups(RollUp(d.Events(), rules.MinPlayMs), rules)
	if err != nil {
		t.Fatal(err)
	}

	if got.Counted != want.Counted || got.Ineligible != want.Ineligible || len(got.Reports) != len(want.Reports) {
		t.Fatalf("totals %d/%d/%d, want %d/%d/%d", got.Counted, got.Ineligible, len(got.Reports),
			want.Counted, want.Ineligible, len(want.Reports))
	}
	if len(want.Reports) < 50 {
		t.Fatalf("only %d eligible users", len(want.Reports))
	}
	for user, w := range want.Reports {
		g := got.Reports[user]
		// Plays in the same second leave "first" ambiguous, so compare its time only.
		w.FirstSong, g.FirstSong = model.Event{Time: w.FirstSong.Time}, model.Event{Time: g.FirstSong.Time}
		if !reflect.DeepEqual(g, w) {
			t.Fatalf("user %d differs:\n got %+v\nwant %+v", user, g, w)
		}
	}
}

func TestRollupIsSmallerThanRawEvents(t *testing.T) {
	d, err := gen.New(gen.Config{Seed: 11, Users: 400, Plays: 120_000})
	if err != nil {
		t.Fatal(err)
	}
	raw := slices.Collect(d.Events())
	r := RollUp(slices.Values(raw), 30_000)
	if r.Bytes() >= len(raw)*20 {
		t.Errorf("rollup is %d bytes, raw events %d", r.Bytes(), len(raw)*20)
	}
}
