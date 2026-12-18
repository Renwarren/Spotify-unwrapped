// Package twin builds Audio Twin the way Spotify describes it: pick two artists
// for every listener, one core to their usual sound and one distinct from their
// regular rotation, and match them with someone in another country who has the
// same pair. Spotify does not say how either artist is chosen, so the choices
// here are definitions to compare, not copies.
package twin

import (
	"cmp"
	"iter"
	"maps"
	"math/bits"
	"slices"
	"time"

	"unwrapped/internal/model"
	"unwrapped/internal/stories"
)

// Listening is one listener's play of one artist over the Wrapped window.
type Listening struct {
	Artist uint32
	Ms     int64
	Months uint16 // bit m is set if they played the artist in month m (0 is January)
}

// Listener is an eligible listener with everything Audio Twin needs to know
// about their listening. Artists are in artist order.
type Listener struct {
	User     uint32
	Artists  []Listening
	PeakHour uint8 // the hour of the day they play most, on their own clock
}

// Person is who a listener is, apart from what they play.
type Person struct {
	Country    uint8 // an ID: twins must differ in it
	Age        uint8
	City       string
	BirthMonth uint8
	BirthDay   uint8
}

// Adult is the age from which Spotify offers Audio Twin.
const Adult = 18

// Profiles groups events by listener and keeps the eligible ones. offsetMin
// gives a listener's clock offset from UTC, for finding their peak hour.
func Profiles(events iter.Seq[model.Event], rules stories.Rules, offsetMin func(user uint32) int) []Listener {
	byUser := map[uint32][]model.Event{}
	for e := range events {
		if rules.CountsEvent(e) {
			byUser[e.User] = append(byUser[e.User], e)
		}
	}

	var arena []Listening
	var out []Listener
	for _, user := range slices.Sorted(maps.Keys(byUser)) {
		evs := byUser[user]
		// BuildReport applies the Wrapped eligibility rules, so Audio Twin and
		// the report can never disagree about who is eligible.
		if _, ok := stories.BuildReport(user, evs, rules); !ok {
			continue
		}
		var hours [24]int
		for _, e := range evs {
			local := int64(e.Time) + int64(offsetMin(user))*60
			hours[(local/3600%24+24)%24]++
		}
		slices.SortFunc(evs, func(a, b model.Event) int { return cmp.Compare(a.Artist, b.Artist) })

		first := len(arena)
		for i := 0; i < len(evs); {
			l := Listening{Artist: evs[i].Artist}
			for ; i < len(evs) && evs[i].Artist == l.Artist; i++ {
				l.Ms += int64(evs[i].MsPlayed)
				l.Months |= 1 << (time.Unix(int64(evs[i].Time), 0).UTC().Month() - 1)
			}
			arena = append(arena, l)
		}
		out = append(out, Listener{
			User:     user,
			Artists:  arena[first:len(arena):len(arena)],
			PeakHour: uint8(slices.Index(hours[:], slices.Max(hours[:]))),
		})
	}
	return out
}

func activeMonths(l Listening) int { return bits.OnesCount16(l.Months) }
