// Package store holds the finished Wrapped reports, one row per user.
//
// A report is published in two steps: its stories are written first, and a
// marker that points to them is written last. A reader reads the marker and then
// the stories it names, so it can never be sent to a story that is not there yet,
// even while a new version is still being written.
package store

import (
	"context"
	"errors"
	"fmt"
)

// Story names one part of a report. Each is a column in the row of a user.
type Story string

const (
	Summary    Story = "summary"
	TopArtists Story = "top_artists"
	TopSongs   Story = "top_songs"
	TopGenres  Story = "top_genres"
	Twin       Story = "twin"
)

// Report is what a user sees: the stories of the version their marker names.
type Report struct {
	Version int
	Stories map[Story][]byte
}

var (
	// ErrNotPublished means the user has no report, which for most people is true
	// until the launch: they were not eligible, or it was not written yet.
	ErrNotPublished = errors.New("store: no report published for this user")
	// ErrIncomplete means a marker points at fewer stories than it promised. The
	// write order makes that impossible, so seeing it means a store broke it.
	ErrIncomplete = errors.New("store: report is missing stories its marker promised")
)

// Store keeps stories and markers. Implementations must make PutStories durable
// before it returns, because Write relies on that to order the two steps.
type Store interface {
	PutStories(ctx context.Context, user uint32, version int, stories map[Story][]byte) error
	// Publish points the user at a version whose stories are already written.
	Publish(ctx context.Context, user uint32, version, stories int) error
	Get(ctx context.Context, user uint32) (Report, error)
}

// Write publishes a user's report: all stories first, then the marker. If any
// story fails to write, no marker is written and the user keeps the previous
// version, or none.
func Write(ctx context.Context, s Store, user uint32, version int, stories map[Story][]byte) error {
	if err := s.PutStories(ctx, user, version, stories); err != nil {
		return fmt.Errorf("write stories of user %d: %w", user, err)
	}
	if err := s.Publish(ctx, user, version, len(stories)); err != nil {
		return fmt.Errorf("publish user %d: %w", user, err)
	}
	return nil
}
