package gen

import (
	"cmp"
	"errors"
	"iter"
	"math"
	"math/rand/v2"
	"slices"
	"time"
)

const (
	// The window runs past November 15 so the Wrapped cutoff has plays to exclude.
	windowDays = 365

	globalShare  = 0.30 // of newly discovered artists, from the mainstream pool
	exploreShare = 0.05 // of newly discovered artists, from anywhere

	newArtistRate   = 0.33  // a play discovers an artist the user has not played yet
	replayTrackRate = 0.50  // a replayed artist comes back with the same track
	repeatTrackRate = 0.065 // the previous track plays again straight away
	sameArtistRate  = 0.12  // the next track is by the previous artist

	fullListenRate = 0.526
	partialRate    = 0.205
	skipMeanMs     = 9000
)

var windowStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix()

type Config struct {
	Seed    uint64
	Users   int
	Plays   int // total across all users, approximately
	Artists int // 0 derives a size from Users
}

func (c *Config) validate() error {
	if c.Artists == 0 {
		c.Artists = min(max(c.Plays/20, 1000), 2_000_000)
	}
	switch {
	case c.Users < 1:
		return errors.New("users must be at least 1")
	case c.Plays < c.Users:
		return errors.New("plays must be at least one per user")
	case c.Artists < 100:
		return errors.New("artists must be at least 100")
	}
	return nil
}

// Dataset is a fully described synthetic population. Events are generated on
// demand and are identical for a given Config.
type Dataset struct {
	cfg         Config
	world       *World
	users       []User
	totalWeight float64
}

func New(cfg Config) (*Dataset, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	d := &Dataset{cfg: cfg, world: newWorld(cfg.Artists), users: make([]User, cfg.Users)}
	for i := range d.users {
		d.users[i] = newUser(cfg.Seed, uint32(i), d.world)
		d.totalWeight += d.users[i].weight
	}
	return d, nil
}

func (d *Dataset) World() *World { return d.world }

func (d *Dataset) Users() []User { return d.users }

// Events yields plays user by user, each user's plays in time order.
func (d *Dataset) Events() iter.Seq[Event] { return d.EventsStripe(0, 1) }

// EventsStripe yields the plays of users i, i+n, i+2n, and so on. The n stripes
// together hold exactly Events, so n goroutines can generate in parallel.
func (d *Dataset) EventsStripe(i, n int) iter.Seq[Event] {
	return func(yield func(Event) bool) {
		var buf []Event
		for u := i; u < len(d.users); u += n {
			buf = d.userEvents(&d.users[u], buf[:0])
			for _, e := range buf {
				if !yield(e) {
					return
				}
			}
		}
	}
}

func (d *Dataset) userEvents(u *User, buf []Event) []Event {
	r := rand.New(rand.NewPCG(d.cfg.Seed, uint64(u.ID)))
	total := max(1, int(math.Round(float64(d.cfg.Plays)*u.weight/d.totalWeight)))
	for _, s := range planSessions(r, u, total) {
		buf = d.playSession(r, u, s, buf)
	}
	// Sessions can overlap when a long one runs into the next on the same day.
	slices.SortFunc(buf, func(a, b Event) int { return cmp.Compare(a.Time, b.Time) })
	return buf
}

func (d *Dataset) playSession(r *rand.Rand, u *User, s session, buf []Event) []Event {
	clock := s.start
	var prev *Event
	for range s.plays {
		e := d.next(r, u, buf, prev)
		e.User = u.ID
		clock += e.MsPlayed/1000 + uint32(r.IntN(3))
		e.Time = clock
		buf = append(buf, e)
		prev = &buf[len(buf)-1]
	}
	return buf
}

// next picks what is played after prev. Replaying a random earlier play makes
// a user's favourites pull ahead of the rest, as in real listening.
func (d *Dataset) next(r *rand.Rand, u *User, history []Event, prev *Event) Event {
	var artist, track uint32
	switch x := r.Float64(); {
	case u.Superfan != "" && r.Float64() < superfanShare:
		artist = u.fanOf
		track = d.world.pickTrack(r, artist)
	case prev != nil && x < repeatTrackRate:
		artist, track = prev.Artist, prev.Track
	case prev != nil && x < repeatTrackRate+sameArtistRate:
		artist = prev.Artist
		track = d.world.pickTrack(r, artist)
	case len(history) > 0 && r.Float64() >= newArtistRate:
		old := history[r.IntN(len(history))]
		artist, track = old.Artist, old.Track
		if r.Float64() >= replayTrackRate {
			track = d.world.pickTrack(r, artist)
		}
	default:
		artist = d.discover(r, u)
		track = d.world.pickTrack(r, artist)
	}
	return Event{Artist: artist, Track: track, MsPlayed: msPlayed(r, track)}
}

func (d *Dataset) discover(r *rand.Rand, u *User) uint32 {
	switch x := r.Float64(); {
	case x < globalShare:
		return d.world.pick(r, 0)
	case x < globalShare+exploreShare:
		return uint32(r.IntN(d.world.artists))
	default:
		return d.world.pick(r, u.groupIdx[r.IntN(len(u.groupIdx))])
	}
}

// msPlayed mixes full listens, partial listens and early skips, so the
// 30-second rule has work to do.
func msPlayed(r *rand.Rand, track uint32) uint32 {
	dur := trackDuration(track)
	switch x := r.Float64(); {
	case x < fullListenRate:
		return dur - uint32(r.IntN(int(dur/20)))
	case x < fullListenRate+partialRate:
		return uint32(float64(dur) * (0.3 + 0.65*r.Float64()))
	default:
		return min(uint32(r.ExpFloat64()*skipMeanMs), dur*3/10)
	}
}
