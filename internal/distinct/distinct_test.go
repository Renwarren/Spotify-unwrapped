package distinct

import (
	"math"
	"slices"
	"testing"

	"unwrapped/internal/gen"
	"unwrapped/internal/model"
)

func events(t *testing.T) []model.Event {
	t.Helper()
	d, err := gen.New(gen.Config{Seed: 12, Users: 5000, Plays: 1_000_000, Artists: 30_000})
	if err != nil {
		t.Fatal(err)
	}
	return slices.Collect(d.Events())
}

func TestExactCountsDistinctKeysByHand(t *testing.T) {
	evs := []model.Event{
		{User: 1, Artist: 1}, {User: 1, Artist: 1}, {User: 1, Artist: 2},
		{User: 2, Artist: 1}, {User: 2, Artist: 1},
	}
	for _, workers := range []int{1, 2, 4} {
		chunks := Chunks(evs, workers)
		if got := Exact(chunks, UserArtist).Count; got != 3 {
			t.Errorf("exact = %v, want 3", got)
		}
		if got := ShardedExact(chunks, UserArtist, workers).Count; got != 3 {
			t.Errorf("sharded, %d workers = %v, want 3", workers, got)
		}
	}
}

func TestShardedExactEqualsExact(t *testing.T) {
	evs := events(t)
	for _, key := range []Keyer{UserArtist, UserTrack} {
		want := Exact(Chunks(evs, 1), key).Count
		for _, workers := range []int{1, 3, 8} {
			if got := ShardedExact(Chunks(evs, workers), key, workers).Count; got != want {
				t.Errorf("%d workers: %v, want %v", workers, got, want)
			}
		}
	}
}

func TestSketchIsCloseAndMovesLittle(t *testing.T) {
	evs := events(t)
	const workers, precision = 8, 14
	want := Exact(Chunks(evs, 1), UserTrack).Count

	got, err := Sketch(Chunks(evs, workers), UserTrack, precision)
	if err != nil {
		t.Fatal(err)
	}
	if rel := math.Abs(got.Count-want) / want; rel > 4*1.04/math.Sqrt(1<<precision) {
		t.Errorf("sketch %v vs exact %v: %.2f%% off", got.Count, want, rel*100)
	}
	if wantBytes := int64((workers - 1) * (1 << precision)); got.BytesMoved != wantBytes {
		t.Errorf("sketch moved %d bytes, want %d: one sketch per other worker", got.BytesMoved, wantBytes)
	}
	if sharded := ShardedExact(Chunks(evs, workers), UserTrack, workers); got.BytesMoved*20 > sharded.BytesMoved {
		t.Errorf("sketch moved %d bytes, sharded exact %d: expected under 5%% even at this small size", got.BytesMoved, sharded.BytesMoved)
	}
}

func TestSketchRejectsABadPrecision(t *testing.T) {
	if _, err := Sketch(Chunks(events(t), 2), UserTrack, 3); err == nil {
		t.Error("expected an error for precision 3")
	}
}
