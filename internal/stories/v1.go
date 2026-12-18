package stories

import (
	"cmp"
	"iter"
	"slices"
	"time"

	"unwrapped/internal/model"
)

// RankedID is Ranked with names replaced by IDs. Track is zero for artists.
type RankedID struct {
	Artist  uint32
	Track   uint32
	Streams int
	Ms      int64
}

// ReportID is Report over integer IDs.
type ReportID struct {
	User       uint32
	Ms         int64
	Songs      int
	Artists    int
	TopSongs   []RankedID
	TopArtists []RankedID
	BiggestDay time.Time // UTC midnight
	BiggestMs  int64
	FirstSong  model.Event
}

type ResultID struct {
	Reports    map[uint32]ReportID
	Ineligible int
	Events     int
	Counted    int
}

// ComputeIDs keeps each user's counted plays as a flat slice of pointer-free
// events and aggregates them at the end. Compared with v0's nested string
// maps it holds far less memory and gives the garbage collector almost
// nothing to scan.
func ComputeIDs(events iter.Seq[model.Event], rules Rules) ResultID {
	byUser := map[uint32][]model.Event{}
	var res ResultID
	for e := range events {
		res.Events++
		if rules.CountsEvent(e) {
			res.Counted++
			byUser[e.User] = append(byUser[e.User], e)
		}
	}

	res.Reports = make(map[uint32]ReportID)
	for user, evs := range byUser {
		report, ok := BuildReport(user, evs, rules)
		if !ok {
			res.Ineligible++
			continue
		}
		res.Reports[user] = report
	}
	return res
}

// BuildReport aggregates one user's counted plays. It reorders evs, and is the
// unit of work that later versions spread across workers.
func BuildReport(user uint32, evs []model.Event, rules Rules) (ReportID, bool) {
	r := ReportID{User: user, FirstSong: evs[0]}
	// Taken before any sort so ties keep input order, as in v0.
	for _, e := range evs {
		r.Ms += int64(e.MsPlayed)
		if e.Time < r.FirstSong.Time {
			r.FirstSong = e
		}
	}

	slices.SortFunc(evs, func(a, b model.Event) int { return cmp.Compare(a.Artist, b.Artist) })
	artists := groupRuns(evs, func(a, b model.Event) bool { return a.Artist == b.Artist }, false)
	// A track belongs to one artist, so its ID alone identifies the song.
	slices.SortFunc(evs, func(a, b model.Event) int { return cmp.Compare(a.Track, b.Track) })
	songs := groupRuns(evs, func(a, b model.Event) bool { return a.Track == b.Track }, true)
	if len(songs) < rules.MinSongs || len(artists) < rules.MinArtists {
		return ReportID{}, false
	}
	r.Songs, r.Artists = len(songs), len(artists)
	r.TopSongs = topIDs(songs, rules.TopN)
	r.TopArtists = topIDs(artists, rules.TopN)
	r.BiggestDay, r.BiggestMs = biggestDay(evs)
	return r, true
}

// groupRuns counts runs of equal keys in a slice already sorted by that key.
func groupRuns(evs []model.Event, same func(a, b model.Event) bool, withTrack bool) []RankedID {
	var out []RankedID
	for i := 0; i < len(evs); {
		item := RankedID{Artist: evs[i].Artist}
		if withTrack {
			item.Track = evs[i].Track
		}
		j := i
		for ; j < len(evs) && same(evs[i], evs[j]); j++ {
			item.Ms += int64(evs[j].MsPlayed)
		}
		item.Streams = j - i
		out = append(out, item)
		i = j
	}
	return out
}

func biggestDay(evs []model.Event) (time.Time, int64) {
	slices.SortFunc(evs, func(a, b model.Event) int { return cmp.Compare(a.Time, b.Time) })
	var bestDay, best int64
	for i := 0; i < len(evs); {
		day := int64(evs[i].Time) / 86400
		var ms int64
		for ; i < len(evs) && int64(evs[i].Time)/86400 == day; i++ {
			ms += int64(evs[i].MsPlayed)
		}
		// Days arrive in order, so a tie keeps the earlier one.
		if ms > best {
			bestDay, best = day, ms
		}
	}
	return time.Unix(bestDay*86400, 0).UTC(), best
}

// topIDs breaks ties by ID because IDs are all the pipeline has. v0 breaks
// them by name, so tied entries can differ between versions.
func topIDs(items []RankedID, n int) []RankedID {
	slices.SortFunc(items, func(a, b RankedID) int {
		return cmp.Or(
			cmp.Compare(b.Streams, a.Streams),
			cmp.Compare(b.Ms, a.Ms),
			cmp.Compare(a.Artist, b.Artist),
			cmp.Compare(a.Track, b.Track),
		)
	})
	return items[:min(n, len(items))]
}
