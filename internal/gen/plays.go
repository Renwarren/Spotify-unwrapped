package gen

import (
	"fmt"
	"iter"
	"time"

	"unwrapped/internal/model"
)

// Plays yields the dataset as model plays. Names are resolved here, once, so
// each play costs a slice lookup instead of a Sprintf.
func (d *Dataset) Plays() iter.Seq2[model.Play, error] {
	artists := make([]string, d.world.artists)
	for i := range artists {
		artists[i] = d.world.ArtistName(uint32(i))
	}
	tracks := make([]string, d.world.trackStart[d.world.artists])
	for i := range tracks {
		tracks[i] = fmt.Sprintf("track %d", i)
	}
	return func(yield func(model.Play, error) bool) {
		for e := range d.Events() {
			play := model.Play{
				User:     e.User,
				EndTime:  time.Unix(int64(e.Time), 0).UTC(),
				Artist:   artists[e.Artist],
				Track:    tracks[e.Track],
				MsPlayed: int64(e.MsPlayed),
			}
			if !yield(play, nil) {
				return
			}
		}
	}
}
