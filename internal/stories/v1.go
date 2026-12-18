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

// BuildReport aggregates one user's plays, which must already pass
// Rules.CountsEvent. It reorders evs, and is the unit of work that parallel
// versions spread across workers.
//
// Profiling showed sorting the events dominated the whole pipeline, so only
// one sort touches every event; the rest work on much smaller data.
func BuildReport(user uint32, evs []model.Event, rules Rules) (ReportID, bool) {
	r := ReportID{User: user, FirstSong: evs[0]}
	// A day's total goes straight into its slot because the window is short
	// and fixed, which avoids sorting the events by time.
	firstDay := rules.Start.Unix() / 86400
	days := make([]int64, (rules.End.Unix()-1)/86400-firstDay+1)
	// Taken before any sort so ties keep input order, as in v0.
	for _, e := range evs {
		r.Ms += int64(e.MsPlayed)
		days[int64(e.Time)/86400-firstDay] += int64(e.MsPlayed)
		if e.Time < r.FirstSong.Time {
			r.FirstSong = e
		}
	}

	// A track belongs to one artist, so its ID alone identifies the song.
	slices.SortFunc(evs, func(a, b model.Event) int { return cmp.Compare(a.Track, b.Track) })
	songs := songTallies(evs)
	artists := artistTallies(songs)
	if len(songs) < rules.MinSongs || len(artists) < rules.MinArtists {
		return ReportID{}, false
	}
	r.Songs, r.Artists = len(songs), len(artists)
	r.TopSongs = topIDs(songs, rules.TopN)
	r.TopArtists = topIDs(artists, rules.TopN)

	var bestDay int64
	for i, ms := range days {
		// Days run in order, so a tie keeps the earlier one.
		if ms > r.BiggestMs {
			bestDay, r.BiggestMs = firstDay+int64(i), ms
		}
	}
	r.BiggestDay = time.Unix(bestDay*86400, 0).UTC()
	return r, true
}

// songTallies counts runs of one track in events sorted by track.
func songTallies(evs []model.Event) []RankedID {
	var out []RankedID
	for i := 0; i < len(evs); {
		song := RankedID{Artist: evs[i].Artist, Track: evs[i].Track}
		j := i
		for ; j < len(evs) && evs[j].Track == song.Track; j++ {
			song.Ms += int64(evs[j].MsPlayed)
		}
		song.Streams = j - i
		out = append(out, song)
		i = j
	}
	return out
}

// artistTallies sums songs by artist. It sorts a copy, because songs are
// still needed in track order for ranking.
func artistTallies(songs []RankedID) []RankedID {
	byArtist := slices.Clone(songs)
	slices.SortFunc(byArtist, func(a, b RankedID) int { return cmp.Compare(a.Artist, b.Artist) })
	var out []RankedID
	for i := 0; i < len(byArtist); {
		artist := RankedID{Artist: byArtist[i].Artist}
		for ; i < len(byArtist) && byArtist[i].Artist == artist.Artist; i++ {
			artist.Streams += byArtist[i].Streams
			artist.Ms += byArtist[i].Ms
		}
		out = append(out, artist)
	}
	return out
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
