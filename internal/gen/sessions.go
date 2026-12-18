package gen

import (
	"cmp"
	"math"
	"math/rand/v2"
	"slices"
	"time"
)

// Behaviour below is calibrated on aggregates of one real streaming-history
// export (sessions, hours, weekdays, replay), not on any single listener's content.
const (
	sessionMedian = 7.0 // plays per session; sigma gives a p90 near 25
	sessionSigma  = 0.95
	// Sessions pile onto days already used, so most days stay empty
	// (the real export was active on about two days in three).
	reuseDayRate = 0.5
)

// Sunday is index 0, matching time.Weekday.
var weekdayWeight = [7]float64{0.17, 0.14, 0.125, 0.125, 0.14, 0.15, 0.15}

// hourCDF is the local hour a session starts in: a commute bump and an evening peak.
var hourCDF = newCDF(24, func(h int) float64 {
	return [24]float64{25, 10, 12, 9, 18, 23, 31, 95, 43, 41, 48, 43, 46, 47, 49, 47, 40, 52, 55, 66, 65, 52, 50, 34}[h]
})

var maxWeekdayWeight = slices.Max(weekdayWeight[:])

var windowStartWeekday = time.Unix(windowStart, 0).UTC().Weekday()

// session is a run of back-to-back plays.
type session struct {
	start uint32
	plays int
}

func planSessions(r *rand.Rand, u *User, total int) []session {
	var sessions []session
	var usedDays []int
	for left := total; left > 0; {
		n := min(left, sessionLength(r))
		day := pickDay(r, &usedDays)
		sessions = append(sessions, session{start: sessionStart(r, u, day), plays: n})
		left -= n
	}
	slices.SortFunc(sessions, func(a, b session) int { return cmp.Compare(a.start, b.start) })
	return sessions
}

func sessionLength(r *rand.Rand) int {
	return max(1, int(math.Round(sessionMedian*math.Exp(r.NormFloat64()*sessionSigma))))
}

func pickDay(r *rand.Rand, used *[]int) int {
	if len(*used) > 0 && r.Float64() < reuseDayRate {
		return (*used)[r.IntN(len(*used))]
	}
	for {
		day := r.IntN(windowDays)
		weekday := (int(windowStartWeekday) + day) % 7
		// Rejection sampling keeps the weekday shape without a table per day.
		if r.Float64()*maxWeekdayWeight < weekdayWeight[weekday] {
			*used = append(*used, day)
			return day
		}
	}
}

func sessionStart(r *rand.Rand, u *User, day int) uint32 {
	local := day*86400 + hourCDF.sample(r)*3600 + r.IntN(3600)
	return uint32(windowStart + int64(local) - int64(u.offsetMin)*60)
}
