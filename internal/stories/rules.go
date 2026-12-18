package stories

import "time"

// Rules decides which plays count and who gets a Wrapped.
type Rules struct {
	Start, End time.Time // plays are counted in [Start, End)
	MinPlayMs  int64     // shorter plays are skips and count for nothing
	MinSongs   int       // distinct songs needed to be eligible
	MinArtists int       // distinct artists needed to be eligible
	TopN       int
}

// Wrapped2026 follows Spotify's published rules. End is the day after the
// November 15 cutoff, so that whole day is still inside the window.
func Wrapped2026() Rules {
	return Rules{
		Start:      time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		End:        time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC),
		MinPlayMs:  30_000,
		MinSongs:   30,
		MinArtists: 5,
		TopN:       5,
	}
}

func (r Rules) counts(at time.Time, ms int64) bool {
	return ms >= r.MinPlayMs && !at.Before(r.Start) && at.Before(r.End)
}
