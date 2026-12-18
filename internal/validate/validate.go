// Package validate compares a computed Wrapped with the numbers Spotify showed.
package validate

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"math"

	"unwrapped/internal/stories"
)

// Expected holds the figures read off Spotify's in-app Wrapped. It lives in a
// local file because it describes a real person's listening.
type Expected struct {
	Minutes   float64 `json:"minutes"`
	Songs     int     `json:"songs"`
	Artists   int     `json:"artists"`
	TopArtist string  `json:"topArtist"`
}

func ReadExpected(r io.Reader) (Expected, error) {
	var e Expected
	if err := json.UnmarshalRead(r, &e); err != nil {
		return Expected{}, fmt.Errorf("decode expected wrapped: %w", err)
	}
	return e, nil
}

type Metric struct {
	Name         string
	Ours, Theirs float64
}

// DeltaPct is how far ours is from Spotify's, as a percentage of Spotify's.
func (m Metric) DeltaPct() float64 {
	if m.Theirs == 0 {
		return math.NaN()
	}
	return (m.Ours - m.Theirs) / m.Theirs * 100
}

type Comparison struct {
	Minutes, Songs, Artists Metric
	TopArtist               struct{ Ours, Theirs string }
}

func Compare(r stories.Report, e Expected) Comparison {
	c := Comparison{
		Minutes: Metric{"minutes", r.Minutes(), e.Minutes},
		Songs:   Metric{"songs", float64(r.Songs), float64(e.Songs)},
		Artists: Metric{"artists", float64(r.Artists), float64(e.Artists)},
	}
	c.TopArtist.Theirs = e.TopArtist
	if len(r.TopArtists) > 0 {
		c.TopArtist.Ours = r.TopArtists[0].Artist
	}
	return c
}

func (c Comparison) Metrics() []Metric { return []Metric{c.Minutes, c.Songs, c.Artists} }
