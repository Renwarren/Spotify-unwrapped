package store

import (
	"errors"
	"os"
	"testing"

	"github.com/gocql/gocql"
)

// These tests need a running ScyllaDB: set SCYLLA_HOST (for example 127.0.0.1)
// after `docker compose -f docker/compose.yml up -d scylla`.
func scylla(t *testing.T) *Scylla {
	t.Helper()
	host := os.Getenv("SCYLLA_HOST")
	if host == "" {
		t.Skip("SCYLLA_HOST is not set")
	}
	s, err := NewScylla(Options{Hosts: []string{host}, Consistency: gocql.One})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestScyllaPublishesAndReadsBack(t *testing.T) {
	s := scylla(t)
	const user = 4_000_000_001 // above the int32 range, to check the id is stored as 64 bits
	if err := Write(ctx, s, user, 1, stories("a")); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(ctx, user)
	if err != nil || r.Version != 1 || len(r.Stories) != 3 || string(r.Stories[Summary]) != `{"v":"a"}` {
		t.Errorf("got %+v, %v", r, err)
	}

	if err := Write(ctx, s, user, 2, stories("b")); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Get(ctx, user); r.Version != 2 || string(r.Stories[Summary]) != `{"v":"b"}` {
		t.Errorf("after the new version, got %+v", r)
	}
}

func TestScyllaUnpublishedUserHasNoReport(t *testing.T) {
	s := scylla(t)
	if _, err := s.Get(ctx, 3_999_999_999); !errors.Is(err, ErrNotPublished) {
		t.Errorf("got %v, want ErrNotPublished", err)
	}
}

func TestScyllaMarkerPromisingMissingStoriesIsReported(t *testing.T) {
	s := scylla(t)
	const user = 4_000_000_002
	if err := s.PutStories(ctx, user, 1, stories("a")); err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(ctx, user, 1, 9); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, user); !errors.Is(err, ErrIncomplete) {
		t.Errorf("got %v, want ErrIncomplete", err)
	}
}
