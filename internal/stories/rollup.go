package stories

import (
	"cmp"
	"errors"
	"iter"
	"maps"
	"slices"
	"time"
	"unsafe"

	"unwrapped/internal/model"
)

// SongDay is one song's plays by one user on one UTC day.
type SongDay struct {
	Artist, Track uint32
	Streams, Ms   uint32
}

// DayHeader is one user's rollup for one UTC day. Its songs are the
// Songs[Start : Start+N] slice of the Rollup that holds it.
type DayHeader struct {
	User, Day uint32 // Day counts days since the Unix epoch
	Ms        uint32
	First     model.Event // the day's earliest play
	Start, N  uint32
}

// Rollup is a batch of per-user daily summaries, kept in flat pointer-free slices.
type Rollup struct {
	Days  []DayHeader
	Songs []SongDay
}

// Bytes is the memory the rollup occupies, to compare against the raw events.
func (r Rollup) Bytes() int {
	return len(r.Days)*int(unsafe.Sizeof(DayHeader{})) + len(r.Songs)*int(unsafe.Sizeof(SongDay{}))
}

// RollUp is the daily job. Plays shorter than minPlayMs are dropped, and the
// rest are summed per user, day and song. It keeps plays outside the Wrapped
// window, so moving the cutoff later does not mean redoing old days.
func RollUp(events iter.Seq[model.Event], minPlayMs int64) Rollup {
	byDay := map[uint32][]model.Event{}
	for e := range events {
		if int64(e.MsPlayed) >= minPlayMs {
			day := e.Time / 86400
			byDay[day] = append(byDay[day], e)
		}
	}
	var out Rollup
	for _, day := range slices.Sorted(maps.Keys(byDay)) {
		rollDay(byDay[day], &out)
		delete(byDay, day) // a finished day's raw plays are no longer needed
	}
	return out
}

// rollDay sums one day's plays. Sorting by user, then song, then time makes each
// summary a run of adjacent events and fixes which play counts as the first.
func rollDay(evs []model.Event, out *Rollup) {
	slices.SortFunc(evs, func(a, b model.Event) int {
		return cmp.Or(cmp.Compare(a.User, b.User), cmp.Compare(a.Track, b.Track), cmp.Compare(a.Time, b.Time))
	})
	for i := 0; i < len(evs); {
		h := DayHeader{User: evs[i].User, Day: evs[i].Time / 86400, First: evs[i], Start: uint32(len(out.Songs))}
		for i < len(evs) && evs[i].User == h.User {
			song := SongDay{Artist: evs[i].Artist, Track: evs[i].Track}
			if evs[i].Time < h.First.Time {
				h.First = evs[i]
			}
			for ; i < len(evs) && evs[i].User == h.User && evs[i].Track == song.Track; i++ {
				song.Streams++
				song.Ms += evs[i].MsPlayed
			}
			h.Ms += song.Ms
			out.Songs = append(out.Songs, song)
		}
		h.N = uint32(len(out.Songs)) - h.Start
		out.Days = append(out.Days, h)
	}
}

var errWindowNotDayAligned = errors.New("rollups hold whole UTC days, so the window must start and end at UTC midnight")

// FromRollups is the final job: it merges each user's daily summaries into a
// report. It sorts r.Days. Counted is the plays inside the window; Events is
// zero because the raw plays are no longer in view.
func FromRollups(r Rollup, rules Rules) (ResultID, error) {
	if rules.Start.Unix()%86400 != 0 || rules.End.Unix()%86400 != 0 {
		return ResultID{}, errWindowNotDayAligned
	}
	first, end := uint32(rules.Start.Unix()/86400), uint32(rules.End.Unix()/86400)

	slices.SortFunc(r.Days, func(a, b DayHeader) int {
		return cmp.Or(cmp.Compare(a.User, b.User), cmp.Compare(a.Day, b.Day))
	})
	res := ResultID{Reports: make(map[uint32]ReportID)}
	var scratch []SongDay
	for i := 0; i < len(r.Days); {
		user := r.Days[i].User
		report := ReportID{User: user}
		scratch = scratch[:0]
		var bestDay uint32
		haveFirst := false
		for ; i < len(r.Days) && r.Days[i].User == user; i++ {
			h := r.Days[i]
			if h.Day < first || h.Day >= end {
				continue
			}
			scratch = append(scratch, r.Songs[h.Start:h.Start+h.N]...)
			report.Ms += int64(h.Ms)
			// Days run in order, so a tie keeps the earlier one.
			if int64(h.Ms) > report.BiggestMs {
				report.BiggestMs, bestDay = int64(h.Ms), h.Day
			}
			if !haveFirst || h.First.Time < report.FirstSong.Time {
				report.FirstSong, haveFirst = h.First, true
			}
		}
		if len(scratch) == 0 {
			continue
		}
		report.BiggestDay = time.Unix(int64(bestDay)*86400, 0).UTC()

		slices.SortFunc(scratch, func(a, b SongDay) int { return cmp.Compare(a.Track, b.Track) })
		// Not reused across users: the top lists returned below are slices of it.
		songs := make([]RankedID, 0, len(scratch))
		for j := 0; j < len(scratch); {
			song := RankedID{Artist: scratch[j].Artist, Track: scratch[j].Track}
			for ; j < len(scratch) && scratch[j].Track == song.Track; j++ {
				song.Streams += int(scratch[j].Streams)
				song.Ms += int64(scratch[j].Ms)
				res.Counted += int(scratch[j].Streams)
			}
			songs = append(songs, song)
		}
		if rep, _, ok := rank(report, songs, rules); ok {
			res.Reports[user] = rep
		} else {
			res.Ineligible++
		}
	}
	return res, nil
}
