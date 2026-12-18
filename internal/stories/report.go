package stories

import (
	"time"

	"unwrapped/internal/model"
)

// Ranked is a song or an artist in a top list. Track is empty for artists.
type Ranked struct {
	Artist  string
	Track   string
	Streams int
	Ms      int64
}

// Report is one eligible user's Wrapped.
type Report struct {
	User       uint32
	Ms         int64
	Songs      int
	Artists    int
	TopSongs   []Ranked
	TopArtists []Ranked
	BiggestDay time.Time // UTC midnight
	BiggestMs  int64
	FirstSong  model.Play
}

func (r Report) Minutes() float64 { return float64(r.Ms) / 60_000 }

// Result is the output of one run. Only eligible users have a Report.
type Result struct {
	Reports    map[uint32]Report
	Ineligible int
	Plays      int // every play read
	Counted    int // plays inside the window and long enough to count
}
