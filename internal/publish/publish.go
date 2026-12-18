// Package publish turns the pipeline's results into the stories a user sees, and
// writes them to the store.
package publish

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"unwrapped/internal/fans"
	"unwrapped/internal/gen"
	"unwrapped/internal/joins"
	"unwrapped/internal/store"
	"unwrapped/internal/stories"
	"unwrapped/internal/twin"
)

// Reports maps each eligible user to their stories, as JSON.
type Reports map[uint32]map[store.Story][]byte

type summary struct {
	Minutes           float64   `json:"minutes"`
	Songs             int       `json:"songs"`
	Artists           int       `json:"artists"`
	BiggestDay        string    `json:"biggestDay"`
	BiggestDayMinutes float64   `json:"biggestDayMinutes"`
	FirstSong         firstSong `json:"firstSong"`
}

type firstSong struct {
	Artist string `json:"artist"`
	Track  string `json:"track"`
	At     string `json:"at"`
}

type topArtist struct {
	Rank       int     `json:"rank"`
	Artist     string  `json:"artist"`
	Minutes    float64 `json:"minutes"`
	Streams    int     `json:"streams"`
	FanRank    int     `json:"fanRank"`
	Listeners  int     `json:"listeners"`
	TopPercent float64 `json:"topPercent"`
}

type topSong struct {
	Rank    int    `json:"rank"`
	Artist  string `json:"artist"`
	Track   string `json:"track"`
	Streams int    `json:"streams"`
}

type topGenre struct {
	Rank    int     `json:"rank"`
	Genre   string  `json:"genre"`
	Minutes float64 `json:"minutes"`
}

type twinStory struct {
	City      string `json:"city"`
	Country   string `json:"country"`
	TimeOfDay string `json:"timeOfDay"`
	Sign      string `json:"sign"`
	GiftTrack string `json:"giftTrack"`
	GiftBy    string `json:"giftBy"`
}

// Build runs the pipeline over a generated dataset and returns every eligible
// user's stories. Users with no twin (minors, or nobody to match) get no twin story.
func Build(d *gen.Dataset, rules stories.Rules, seed uint64) (Reports, error) {
	workers := runtime.GOMAXPROCS(0)
	world, users := d.World(), d.Users()

	res, entries := stories.ComputeIDsWithArtists(d.Events(), rules)
	standings := fanStandings(res, entries, workers)

	genres, _ := joins.ShuffleHash(joins.PartitionByUser(entries, workers), d.GenreRows(), rules.TopN)

	listeners := twin.Profiles(d.Events(), rules, func(u uint32) int { return users[u].OffsetMinutes() })
	people := twin.PeopleFrom(users)
	peakHour := make(map[uint32]uint8, len(listeners))
	for _, l := range listeners {
		peakHour[l.User] = l.PeakHour
	}
	keys := twin.Keys(listeners, people, twin.NewContext(listeners, d.GenreRows()), twin.CoreTop, twin.DistinctOffGenre)
	twinOf := map[uint32]uint32{}
	for _, t := range twin.Match(keys, people, seed) {
		twinOf[t.User] = t.Twin
	}

	reports := make(Reports, len(res.Reports))
	for user, r := range res.Reports {
		s := summary{
			Minutes: float64(r.Ms) / 60_000, Songs: r.Songs, Artists: r.Artists,
			BiggestDay: r.BiggestDay.Format("2006-01-02"), BiggestDayMinutes: float64(r.BiggestMs) / 60_000,
			FirstSong: firstSong{world.ArtistName(r.FirstSong.Artist), world.TrackName(r.FirstSong.Track), time.Unix(int64(r.FirstSong.Time), 0).UTC().Format(time.RFC3339)},
		}
		var artists []topArtist
		for i, a := range r.TopArtists {
			st := standings[fanKey{user, a.Artist}]
			artists = append(artists, topArtist{i + 1, world.ArtistName(a.Artist), float64(a.Ms) / 60_000, a.Streams, st.Rank, st.Listeners, st.TopPercent()})
		}
		var songs []topSong
		for i, t := range r.TopSongs {
			songs = append(songs, topSong{i + 1, world.ArtistName(t.Artist), world.TrackName(t.Track), t.Streams})
		}
		var topGenres []topGenre
		for i, g := range genres[user] {
			topGenres = append(topGenres, topGenre{i + 1, gen.GenreName(g.Genre), float64(g.Ms) / 60_000})
		}

		parts := map[store.Story]any{
			store.Summary: s, store.TopArtists: artists, store.TopSongs: songs, store.TopGenres: topGenres,
		}
		if other, ok := twinOf[user]; ok {
			var gift topSong
			if theirs := res.Reports[other]; len(theirs.TopSongs) > 0 {
				gift = topSong{Artist: world.ArtistName(theirs.TopSongs[0].Artist), Track: world.TrackName(theirs.TopSongs[0].Track)}
			}
			reveal := twin.RevealFor(people[other], peakHour[other], 0)
			parts[store.Twin] = twinStory{reveal.City, users[other].Country, reveal.TimeOfDay, reveal.Sign, gift.Track, gift.Artist}
		}

		bodies := make(map[store.Story][]byte, len(parts))
		for name, v := range parts {
			body, err := json.Marshal(v)
			if err != nil {
				return nil, fmt.Errorf("user %d, story %s: %w", user, name, err)
			}
			bodies[name] = body
		}
		reports[user] = bodies
	}
	return reports, nil
}

type fanKey struct{ user, artist uint32 }

func fanStandings(res stories.ResultID, entries []stories.ArtistMs, workers int) map[fanKey]fans.Standing {
	out := map[fanKey]fans.Standing{}
	for _, s := range fans.Rank(entries, fans.QueriesFrom(res), workers, fans.SplitHot(entries, workers)) {
		out[fanKey{s.User, s.Artist}] = s
	}
	return out
}

// Users lists the users that have a report, in order.
func (r Reports) Users() []uint32 {
	users := make([]uint32, 0, len(r))
	for u := range r {
		users = append(users, u)
	}
	slices.Sort(users)
	return users
}

// Stats says what a publish did.
type Stats struct {
	Users int
	Took  time.Duration
}

// Write publishes every report to the store as the given version, with the given
// number of concurrent writers. Each user's stories are written before their
// marker. It stops at the first error.
func Write(ctx context.Context, s store.Store, reports Reports, version, writers int) (Stats, error) {
	start := time.Now()
	users := reports.Users()
	var (
		next    atomic.Int64
		wg      sync.WaitGroup
		once    sync.Once
		failure error
	)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= len(users) {
					return
				}
				if err := store.Write(ctx, s, users[i], version, reports[users[i]]); err != nil {
					once.Do(func() { failure = err; cancel() })
					return
				}
			}
		}()
	}
	wg.Wait()
	return Stats{Users: len(users), Took: time.Since(start)}, failure
}
