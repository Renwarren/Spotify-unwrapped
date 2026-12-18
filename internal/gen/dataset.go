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
	windowDays   = 365
	skipRate     = 0.2
	globalShare  = 0.30
	exploreShare = 0.05
)

var windowStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix()

// hourCDF peaks in the evening, in the listener's local time.
var hourCDF = newCDF(24, func(h int) float64 {
	return [24]float64{2, 1, 1, 1, 1, 1, 2, 4, 5, 5, 5, 5, 6, 6, 6, 6, 7, 8, 9, 10, 10, 9, 6, 4}[h]
})

type Config struct {
	Seed    uint64
	Users   int
	Plays   int // total across all users, approximately
	Artists int // 0 derives a size from Users
}

func (c *Config) validate() error {
	if c.Artists == 0 {
		c.Artists = min(max(c.Users/20, 1000), 500_000)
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
		d.users[i] = newUser(cfg.Seed, uint32(i))
		d.totalWeight += d.users[i].weight()
	}
	return d, nil
}

func (d *Dataset) World() *World { return d.world }

func (d *Dataset) Users() []User { return d.users }

// Events yields plays user by user, each user's plays in time order.
func (d *Dataset) Events() iter.Seq[Event] {
	return func(yield func(Event) bool) {
		var buf []Event
		for i := range d.users {
			buf = d.userEvents(&d.users[i], buf[:0])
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
	share := float64(d.cfg.Plays) * u.weight() / d.totalWeight
	for range max(1, int(math.Round(share))) {
		buf = append(buf, d.event(r, u))
	}
	slices.SortFunc(buf, func(a, b Event) int { return cmp.Compare(a.Time, b.Time) })
	return buf
}

func (d *Dataset) event(r *rand.Rand, u *User) Event {
	artist := d.artist(r, u)
	// Squaring the draw favours an artist's first tracks, so each has hits.
	x := r.Float64()
	track := d.world.trackStart[artist] + uint32(float64(d.world.trackCount(artist))*x*x)
	return Event{
		User:     u.ID,
		Time:     d.timestamp(r, u),
		Artist:   artist,
		Track:    track,
		MsPlayed: msPlayed(r, track),
	}
}

func (d *Dataset) artist(r *rand.Rand, u *User) uint32 {
	switch x := r.Float64(); {
	case x < globalShare:
		return d.world.pick(r, 0)
	case x < globalShare+exploreShare:
		return uint32(r.IntN(d.world.artists))
	default:
		return d.world.pick(r, u.groupIdx[r.IntN(len(u.groupIdx))])
	}
}

func (d *Dataset) timestamp(r *rand.Rand, u *User) uint32 {
	local := r.IntN(windowDays)*86400 + hourCDF.sample(r)*3600 + r.IntN(3600)
	return uint32(windowStart + int64(local) - int64(u.offsetMin)*60)
}

// msPlayed mixes skips with full listens, so the 30-second rule has work to do.
func msPlayed(r *rand.Rand, track uint32) uint32 {
	if r.Float64() < skipRate {
		return 1000 + uint32(r.IntN(29_000))
	}
	return trackDuration(track)
}
