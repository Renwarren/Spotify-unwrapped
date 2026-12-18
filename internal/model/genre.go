package model

// ArtistGenre is one row of the artist-to-genre catalogue. An artist has
// one to three rows.
type ArtistGenre struct {
	Artist uint32
	Genre  uint16
}
