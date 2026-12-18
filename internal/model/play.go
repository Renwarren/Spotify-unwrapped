package model

import "time"

// Play is one listening event. EndTime is UTC: the export has no time zone.
// User is zero for a real export, which holds a single account.
type Play struct {
	User     uint32
	EndTime  time.Time
	Artist   string
	Track    string
	MsPlayed int64
}
