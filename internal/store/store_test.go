package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var ctx = context.Background()

func stories(tag string) map[Story][]byte {
	return map[Story][]byte{
		Summary:    []byte(`{"v":"` + tag + `"}`),
		TopArtists: []byte(`[]`),
		TopSongs:   []byte(`[]`),
	}
}

func TestPublishedReportIsReadBack(t *testing.T) {
	s := NewMem()
	if _, err := s.Get(ctx, 7); !errors.Is(err, ErrNotPublished) {
		t.Fatalf("before publishing: %v, want ErrNotPublished", err)
	}
	if err := Write(ctx, s, 7, 1, stories("a")); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(ctx, 7)
	if err != nil || r.Version != 1 || string(r.Stories[Summary]) != `{"v":"a"}` || len(r.Stories) != 3 {
		t.Errorf("got %+v, %v", r, err)
	}
}

// failing makes PutStories fail, as a database that is down or full would.
type failing struct {
	Store
	puts atomic.Int32
}

func (f *failing) PutStories(context.Context, uint32, int, map[Story][]byte) error {
	f.puts.Add(1)
	return errors.New("disk full")
}

func TestAFailedStoryWriteNeverPublishesAMarker(t *testing.T) {
	inner := NewMem()
	if err := Write(ctx, inner, 1, 1, stories("old")); err != nil {
		t.Fatal(err)
	}
	f := &failing{Store: inner}
	if err := Write(ctx, f, 1, 2, stories("new")); err == nil {
		t.Fatal("expected the write to fail")
	}

	r, err := inner.Get(ctx, 1)
	if err != nil || r.Version != 1 || string(r.Stories[Summary]) != `{"v":"old"}` {
		t.Errorf("the user should still see version 1, got %+v, %v", r, err)
	}
	if _, err := inner.Get(ctx, 2); !errors.Is(err, ErrNotPublished) {
		t.Errorf("a user who was never published should have no report, got %v", err)
	}
}

// slow delays every story write, so a reader gets plenty of chances to arrive
// between the stories and the marker.
type slow struct {
	Store
	delay time.Duration
}

func (s slow) PutStories(c context.Context, user uint32, v int, st map[Story][]byte) error {
	time.Sleep(s.delay)
	return s.Store.PutStories(c, user, v, st)
}

// While new versions are being written, a reader sees the old version or the
// new one, whole: never a marker whose stories are missing, and never a mix.
func TestReadersNeverSeeAMarkerWithoutItsStories(t *testing.T) {
	inner := NewMem()
	if err := Write(ctx, inner, 1, 1, stories("v1")); err != nil {
		t.Fatal(err)
	}
	writer := slow{inner, 200 * time.Microsecond}

	var done atomic.Bool
	var wg sync.WaitGroup
	var reads, bad atomic.Int64
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !done.Load() {
				r, err := inner.Get(ctx, 1)
				reads.Add(1)
				want := `{"v":"v` + string(rune('0'+r.Version)) + `"}`
				if err != nil || string(r.Stories[Summary]) != want {
					bad.Add(1)
				}
			}
		}()
	}
	for v := 2; v <= 9; v++ {
		if err := Write(ctx, writer, 1, v, stories("v"+string(rune('0'+v)))); err != nil {
			t.Error(err)
		}
	}
	done.Store(true)
	wg.Wait()

	if bad.Load() != 0 {
		t.Errorf("%d of %d reads saw a missing or mixed report", bad.Load(), reads.Load())
	}
	if reads.Load() < 100 {
		t.Errorf("only %d reads happened: the test did not exercise the race", reads.Load())
	}
}

func TestAMarkerThatPromisesMoreThanExistsIsReported(t *testing.T) {
	s := NewMem()
	if err := s.PutStories(ctx, 3, 1, stories("a")); err != nil {
		t.Fatal(err)
	}
	// Breaking the rule on purpose: publish a marker that names four stories.
	if err := s.Publish(ctx, 3, 1, 4); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, 3); !errors.Is(err, ErrIncomplete) {
		t.Errorf("got %v, want ErrIncomplete", err)
	}
}
