package twin

import (
	"cmp"
	"slices"
	"sort"
)

// Key is a listener's pair of artists.
type Key struct{ User, Core, Distinct uint32 }

// Twin says who a listener was matched with, and in which round. Matching is
// one-way: one listener's twin need not pick them back, and a popular listener
// can be everyone's twin.
type Twin struct {
	User, Twin uint32
	Round      uint8 // 1 matched on both artists; 2 on the core artist only; 3 on the distinct artist only
}

// rounds are tried in order. Spotify describes only the first; the others are
// the fallbacks for listeners whose pair nobody else in another country shares.
var rounds = [...]func(Key) uint64{
	func(k Key) uint64 { return uint64(k.Core)<<32 | uint64(k.Distinct) },
	func(k Key) uint64 { return uint64(k.Core) },
	func(k Key) uint64 { return uint64(k.Distinct) },
}

type member struct {
	bucket  uint64
	country uint8
	user    uint32
}

// Keys pairs up the adults among the listeners. Listeners under 18 get no twin.
func Keys(listeners []Listener, people []Person, ctx Context, core Core, distinct Distinct) []Key {
	var keys []Key
	for _, l := range listeners {
		if people[l.User].Age < Adult {
			continue
		}
		c := core(l)
		keys = append(keys, Key{User: l.User, Core: c, Distinct: distinct(ctx, l, c)})
	}
	return keys
}

// Match gives every listener it can a twin in another country. In each round
// it groups listeners by that round's key, sorted by country, so the listeners
// in the same country form one block that is skipped: picking among the rest
// takes a couple of binary searches, however large the bucket is.
func Match(keys []Key, people []Person, seed uint64) []Twin {
	found := make([]bool, len(keys))
	twins := make([]Twin, 0, len(keys))
	for round, keyOf := range rounds {
		members := make([]member, len(keys))
		for i, k := range keys {
			members[i] = member{keyOf(k), people[k.User].Country, k.User}
		}
		slices.SortFunc(members, func(a, b member) int {
			return cmp.Or(cmp.Compare(a.bucket, b.bucket), cmp.Compare(a.country, b.country), cmp.Compare(a.user, b.user))
		})

		for i, k := range keys {
			if found[i] {
				continue
			}
			bucket, country := keyOf(k), people[k.User].Country
			lo := sort.Search(len(members), func(j int) bool { return members[j].bucket >= bucket })
			hi := lo + sort.Search(len(members)-lo, func(j int) bool { return members[lo+j].bucket > bucket })
			homeLo := lo + sort.Search(hi-lo, func(j int) bool { return members[lo+j].country >= country })
			homeHi := homeLo + sort.Search(hi-homeLo, func(j int) bool { return members[homeLo+j].country > country })

			others := (hi - lo) - (homeHi - homeLo)
			if others == 0 {
				continue
			}
			pos := lo + int(draw(seed, k.User, round)%uint64(others))
			if pos >= homeLo {
				pos += homeHi - homeLo // step over the listener's own country
			}
			twins = append(twins, Twin{User: k.User, Twin: members[pos].user, Round: uint8(round + 1)})
			found[i] = true
		}
	}
	slices.SortFunc(twins, func(a, b Twin) int { return cmp.Compare(a.User, b.User) })
	return twins
}

// draw is a repeatable pseudo-random number for one listener in one round, so a
// rerun with the same seed gives the same twins.
func draw(seed uint64, user uint32, round int) uint64 {
	x := seed ^ uint64(user)<<8 ^ uint64(round)
	x += 0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}
