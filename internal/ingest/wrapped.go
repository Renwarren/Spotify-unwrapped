package ingest

import (
	"encoding/json/v2"
	"fmt"
	"io"
)

// Wrapped holds the parts of Spotify's own Wrapped file that the pipeline is
// validated against. Unlisted fields are ignored.
type Wrapped struct {
	TopArtists struct {
		URIs             []string `json:"topArtistUris"`
		UniqueArtists    int      `json:"numUniqueArtists"`
		TopFanPercentile float64  `json:"topNPercentileFan"`
		TopArtistMs      int64    `json:"topArtistMsPlayed"`
	} `json:"topArtists"`
	TopTracks struct {
		Tracks []struct {
			URI      string `json:"trackUri"`
			Count    int    `json:"count"`
			MsPlayed int64  `json:"msPlayed"`
		} `json:"topTracks"`
		UniqueTracks int `json:"numUniqueTracks"`
	} `json:"topTracks"`
	Yearly struct {
		TotalMs int64 `json:"totalMsListened"`
	} `json:"yearlyMetrics"`
	Party struct {
		ListeningMinutes int `json:"totalNumListeningMinutes"`
		ListeningDays    int `json:"totalNumListeningDays"`
		LongestStreak    int `json:"streakNumListeningDays"`
	} `json:"party"`
}

func ReadWrapped(r io.Reader) (Wrapped, error) {
	var w Wrapped
	if err := json.UnmarshalRead(r, &w); err != nil {
		return Wrapped{}, fmt.Errorf("decode wrapped: %w", err)
	}
	return w, nil
}
