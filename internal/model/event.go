package model

// Event is a play with names replaced by integer IDs. Integer fields keep it
// small and free of pointers, so the garbage collector never scans slices of it.
type Event struct {
	User     uint32
	Time     uint32 // unix seconds, UTC
	Artist   uint32
	Track    uint32
	MsPlayed uint32
}
