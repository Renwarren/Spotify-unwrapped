package model

import "time"

// Play is one listening event. EndTime is UTC: the export has no time zone.
type Play struct {
	EndTime  time.Time
	Artist   string
	Track    string
	MsPlayed int64
}
