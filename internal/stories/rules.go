package stories

import (
	"time"

	"unwrapped/internal/model"
)

// Rules decides which plays count and who gets a Wrapped.
type Rules struct {
	Start, End time.Time // plays are counted in [Start, End)
	MinPlayMs  int64     // shorter plays are skips and count for nothing
	MinSongs   int       // distinct songs needed to be eligible
	MinArtists int       // distinct artists needed to be eligible
	TopN       int
}

// Wrapped2026 follows Spotify's published rules in UTC.
func Wrapped2026() Rules { return Wrapped2026In(time.UTC) }

// Wrapped2026In places the window in a listener's own time zone. End is the
// day after the November 15 cutoff, so that whole day is still inside it.
func Wrapped2026In(loc *time.Location) Rules {
	return Rules{
		Start:      time.Date(2026, 1, 1, 0, 0, 0, 0, loc),
		End:        time.Date(2026, 11, 16, 0, 0, 0, 0, loc),
		MinPlayMs:  30_000,
		MinSongs:   30,
		MinArtists: 5,
		TopN:       5,
	}
}

func (r Rules) counts(at time.Time, ms int64) bool {
	return ms >= r.MinPlayMs && !at.Before(r.Start) && at.Before(r.End)
}

// countsEvent is counts for integer events, whose time is whole unix seconds.
func (r Rules) countsEvent(e model.Event) bool {
	at := int64(e.Time)
	return int64(e.MsPlayed) >= r.MinPlayMs && at >= r.Start.Unix() && at < r.End.Unix()
}
