package stories

import (
	"cmp"
	"iter"
	"slices"
	"time"

	"unwrapped/internal/model"
)

type songKey struct{ artist, track string }

type tally struct {
	streams int
	ms      int64
}

// userAcc is deliberately naive: string-keyed maps per user, all in memory.
// It is the baseline that later versions are measured against.
type userAcc struct {
	songs    map[songKey]tally
	artists  map[string]tally
	days     map[int64]int64 // days since the epoch, UTC, to ms played
	ms       int64
	first    model.Play
	hasFirst bool
}

func newUserAcc() *userAcc {
	return &userAcc{
		songs:   map[songKey]tally{},
		artists: map[string]tally{},
		days:    map[int64]int64{},
	}
}

func (a *userAcc) add(p model.Play) {
	k := songKey{p.Artist, p.Track}
	s := a.songs[k]
	s.streams++
	s.ms += p.MsPlayed
	a.songs[k] = s

	ar := a.artists[p.Artist]
	ar.streams++
	ar.ms += p.MsPlayed
	a.artists[p.Artist] = ar

	a.days[p.EndTime.Unix()/86400] += p.MsPlayed
	a.ms += p.MsPlayed
	if !a.hasFirst || p.EndTime.Before(a.first.EndTime) {
		a.first, a.hasFirst = p, true
	}
}

// Compute reads every play, then builds a Report for each eligible user.
func Compute(plays iter.Seq2[model.Play, error], rules Rules) (Result, error) {
	accs := map[uint32]*userAcc{}
	var res Result
	for p, err := range plays {
		if err != nil {
			return Result{}, err
		}
		res.Plays++
		if !rules.counts(p.EndTime, p.MsPlayed) {
			continue
		}
		res.Counted++
		a := accs[p.User]
		if a == nil {
			a = newUserAcc()
			accs[p.User] = a
		}
		a.add(p)
	}

	res.Reports = make(map[uint32]Report)
	for user, a := range accs {
		if len(a.songs) < rules.MinSongs || len(a.artists) < rules.MinArtists {
			res.Ineligible++
			continue
		}
		res.Reports[user] = a.report(user, rules.TopN)
	}
	return res, nil
}

func (a *userAcc) report(user uint32, topN int) Report {
	r := Report{
		User:      user,
		Ms:        a.ms,
		Songs:     len(a.songs),
		Artists:   len(a.artists),
		FirstSong: a.first,
	}
	songs := make([]Ranked, 0, len(a.songs))
	for k, t := range a.songs {
		songs = append(songs, Ranked{Artist: k.artist, Track: k.track, Streams: t.streams, Ms: t.ms})
	}
	r.TopSongs = top(songs, topN)

	artists := make([]Ranked, 0, len(a.artists))
	for name, t := range a.artists {
		artists = append(artists, Ranked{Artist: name, Streams: t.streams, Ms: t.ms})
	}
	r.TopArtists = top(artists, topN)

	bestDay := int64(-1)
	for day, ms := range a.days {
		if ms > r.BiggestMs || (ms == r.BiggestMs && day < bestDay) {
			bestDay, r.BiggestMs = day, ms
		}
	}
	r.BiggestDay = time.Unix(bestDay*86400, 0).UTC()
	return r
}

// top orders by streams, then minutes, then name, so equal listeners get the
// same list on every run.
func top(items []Ranked, n int) []Ranked {
	slices.SortFunc(items, func(a, b Ranked) int {
		return cmp.Or(
			cmp.Compare(b.Streams, a.Streams),
			cmp.Compare(b.Ms, a.Ms),
			cmp.Compare(a.Artist, b.Artist),
			cmp.Compare(a.Track, b.Track),
		)
	})
	return items[:min(n, len(items))]
}
