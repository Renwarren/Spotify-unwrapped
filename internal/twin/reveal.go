package twin

// Reveal is what a listener learns about their twin.
type Reveal struct {
	City      string
	TimeOfDay string // when the twin usually listens, on their clock
	Sign      string
	Gift      uint32 // a track from the twin's top songs
}

func RevealFor(twin Person, peakHour uint8, topTrack uint32) Reveal {
	return Reveal{
		City:      twin.City,
		TimeOfDay: timeOfDay(peakHour),
		Sign:      StarSign(int(twin.BirthMonth), int(twin.BirthDay)),
		Gift:      topTrack,
	}
}

func timeOfDay(hour uint8) string {
	switch {
	case hour >= 5 && hour < 12:
		return "morning"
	case hour >= 12 && hour < 17:
		return "afternoon"
	case hour >= 17 && hour < 22:
		return "evening"
	default:
		return "night"
	}
}

// signs[m] is the sign that begins in month m (January is 0), on the day in
// signStart[m]. Before that day the month still belongs to the previous sign.
var signs = [12]string{"Aquarius", "Pisces", "Aries", "Taurus", "Gemini", "Cancer", "Leo", "Virgo", "Libra", "Scorpio", "Sagittarius", "Capricorn"}
var signStart = [12]int{20, 19, 21, 20, 21, 21, 23, 23, 23, 23, 22, 22}

// StarSign is empty for a date that does not exist, so a listener with no
// birthday on record reveals nothing instead of crashing.
func StarSign(month, day int) string {
	if month < 1 || month > 12 || day < 1 {
		return ""
	}
	m := month - 1
	if day >= signStart[m] {
		return signs[m]
	}
	return signs[(m+11)%12]
}
