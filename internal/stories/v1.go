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

// ArtistMs is one eligible user's total listening to one artist.
type ArtistMs struct {
	User, Artist uint32
	Ms           int64
}

// ComputeIDsWithArtists is ComputeIDs plus every eligible user's total for every
// artist they played, the input to the top-fan ranking.
func ComputeIDsWithArtists(events iter.Seq[model.Event], rules Rules) (ResultID, []ArtistMs) {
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
	var pairs []ArtistMs
	for user, evs := range byUser {
		report, artists, ok := buildReport(user, evs, rules)
		if !ok {
			res.Ineligible++
			continue
		}
		res.Reports[user] = report
		for _, a := range artists {
			pairs = append(pairs, ArtistMs{User: user, Artist: a.Artist, Ms: a.Ms})
		}
	}
	return res, pairs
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
	r, _, ok := buildReport(user, evs, rules)
	return r, ok
}

// buildReport also returns the user's total for every artist, which the
// top-fan stage needs and BuildReport discards.
func buildReport(user uint32, evs []model.Event, rules Rules) (ReportID, []RankedID, bool) {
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
	var bestDay int64
	for i, ms := range days {
		// Days run in order, so a tie keeps the earlier one.
		if ms > r.BiggestMs {
			bestDay, r.BiggestMs = firstDay+int64(i), ms
		}
	}
	r.BiggestDay = time.Unix(bestDay*86400, 0).UTC()
	return rank(r, songTallies(evs), rules)
}

// rank finishes a report from per-song tallies: eligibility, artist totals and
// the top lists. v1 and the rollup version share it, so they cannot drift apart.
func rank(r ReportID, songs []RankedID, rules Rules) (ReportID, []RankedID, bool) {
	artists := artistTallies(songs)
	if len(songs) < rules.MinSongs || len(artists) < rules.MinArtists {
		return ReportID{}, nil, false
	}
	r.Songs, r.Artists = len(songs), len(artists)
	r.TopSongs = topIDs(songs, rules.TopN)
	r.TopArtists = topIDs(artists, rules.TopN)
	return r, artists, true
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

// topIDs returns the n best items, ordered by streams, then minutes, then ID,
// so equal listeners get the same list on every run. v0 breaks exact ties by
// name, so tied entries can differ between versions.
//
// It keeps a short sorted list instead of sorting everything: a user can have
// thousands of songs and only five are wanted.
func topIDs(items []RankedID, n int) []RankedID {
	if n <= 0 {
		return nil
	}
	top := make([]RankedID, 0, min(n, len(items)))
	for _, item := range items {
		switch {
		case len(top) < n:
			top = append(top, item)
		case before(item, top[n-1]):
			top[n-1] = item
		default:
			continue
		}
		for i := len(top) - 1; i > 0 && before(top[i], top[i-1]); i-- {
			top[i], top[i-1] = top[i-1], top[i]
		}
	}
	return top
}

func before(a, b RankedID) bool {
	return cmp.Or(
		cmp.Compare(b.Streams, a.Streams),
		cmp.Compare(b.Ms, a.Ms),
		cmp.Compare(a.Artist, b.Artist),
		cmp.Compare(a.Track, b.Track),
	) < 0
}
