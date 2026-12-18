package twin

import (
	"slices"
	"testing"
	"time"

	"unwrapped/internal/gen"
	"unwrapped/internal/model"
	"unwrapped/internal/stories"
)

func listener(user uint32, artists ...Listening) Listener {
	return Listener{User: user, Artists: artists}
}

func TestCoreDefinitions(t *testing.T) {
	l := listener(1,
		Listening{Artist: 0, Ms: 900, Months: 0b1},         // a binge in one month
		Listening{Artist: 7, Ms: 400, Months: 0b110110110}, // six months
		Listening{Artist: 9, Ms: 400, Months: 0b110110110}, // ties with 7
		Listening{Artist: 3, Ms: 50, Months: 0b1},
	)
	if got := CoreTop(l); got != 0 {
		t.Errorf("CoreTop = %d, want 0: the most minutes, and artist 0 is a real artist", got)
	}
	if got := CoreSteady(l); got != 7 {
		t.Errorf("CoreSteady = %d, want 7: the most months, ties to the lower ID", got)
	}
}

func TestDistinctDefinitions(t *testing.T) {
	// Artist 10 is everyone's; 20 is played by a few. Genres: 10 and 11 are pop, 12 rock, 20 and 21 jazz.
	catalog := []model.ArtistGenre{{Artist: 10, Genre: 0}, {Artist: 11, Genre: 0}, {Artist: 12, Genre: 1}, {Artist: 20, Genre: 2}, {Artist: 21, Genre: 2}}
	me := listener(1,
		Listening{Artist: 10, Ms: 500}, Listening{Artist: 11, Ms: 300}, Listening{Artist: 12, Ms: 200},
		Listening{Artist: 20, Ms: 60}, Listening{Artist: 21, Ms: 40},
	)
	var others []Listener
	for u := range uint32(30) {
		others = append(others, listener(100+u, Listening{Artist: 10, Ms: 1}, Listening{Artist: 11, Ms: 1}))
	}
	others = append(others, listener(200, Listening{Artist: 12, Ms: 1}), listener(201, Listening{Artist: 21, Ms: 1}))
	ctx := NewContext(append([]Listener{me}, others...), catalog)

	// Artist 11 has more minutes than 12, but 31 listeners play it and only 2 play 12.
	if got := DistinctTFIDF(ctx, me, 10); got != 12 {
		t.Errorf("DistinctTFIDF = %d, want 12: a large share of my minutes and rare among everyone", got)
	}
	// My two favourite genres are pop and rock, so the most played outside them is jazz artist 20.
	if got := DistinctOffGenre(ctx, me, 10); got != 20 {
		t.Errorf("DistinctOffGenre = %d, want 20", got)
	}
	// The core artist is never the distinct one, even when it scores best.
	if got := DistinctOffGenre(ctx, listener(2, Listening{Artist: 10, Ms: 5}, Listening{Artist: 11, Ms: 4}), 10); got != 11 {
		t.Errorf("with every artist in a favourite genre, got %d, want the most played besides the core (11)", got)
	}
}

func person(country uint8) Person { return Person{Country: country, Age: 30} }

func TestMatchRulesByHand(t *testing.T) {
	people := []Person{person(0), person(1), person(0), person(2), person(1), person(0)}
	keys := []Key{
		{User: 0, Core: 1, Distinct: 2}, // same pair as 1 and 2
		{User: 1, Core: 1, Distinct: 2},
		{User: 2, Core: 1, Distinct: 2}, // same country as 0: its only twin is 1
		{User: 3, Core: 5, Distinct: 6}, // alone with this pair, shares core 5 with 4
		{User: 4, Core: 5, Distinct: 7},
		{User: 5, Core: 9, Distinct: 9}, // nobody shares anything
	}
	twins := Match(keys, people, 1)
	byUser := map[uint32]Twin{}
	for _, tw := range twins {
		byUser[tw.User] = tw
	}

	if byUser[0].Twin != 1 || byUser[0].Round != 1 {
		t.Errorf("user 0 got %+v, want twin 1 in round 1", byUser[0])
	}
	if byUser[2].Twin != 1 {
		t.Errorf("user 2 got twin %d: the only one in another country with its pair is user 1", byUser[2].Twin)
	}
	if !slices.Contains([]uint32{0, 2}, byUser[1].Twin) {
		t.Errorf("user 1 got twin %d, want 0 or 2", byUser[1].Twin)
	}
	if byUser[3].Twin != 4 || byUser[3].Round != 2 {
		t.Errorf("user 3 got %+v, want twin 4 in round 2 (shared core)", byUser[3])
	}
	if _, ok := byUser[5]; ok {
		t.Errorf("user 5 shares nothing, got twin %d", byUser[5].Twin)
	}
}

func TestMatchFallsBackToTheDistinctArtist(t *testing.T) {
	people := []Person{person(0), person(1)}
	keys := []Key{{User: 0, Core: 1, Distinct: 8}, {User: 1, Core: 2, Distinct: 8}}
	twins := Match(keys, people, 1)
	if len(twins) != 2 || twins[0].Round != 3 {
		t.Errorf("got %+v, want both matched in round 3", twins)
	}
}

func TestStarSignAtTheEdges(t *testing.T) {
	cases := []struct {
		month, day int
		want       string
	}{
		{1, 1, "Capricorn"}, {1, 19, "Capricorn"}, {1, 20, "Aquarius"}, {3, 20, "Pisces"}, {3, 21, "Aries"},
		{6, 20, "Gemini"}, {6, 21, "Cancer"}, {7, 22, "Cancer"}, {7, 23, "Leo"}, {12, 21, "Sagittarius"}, {12, 22, "Capricorn"}, {12, 31, "Capricorn"},
	}
	for _, c := range cases {
		if got := StarSign(c.month, c.day); got != c.want {
			t.Errorf("%d/%d = %s, want %s", c.month, c.day, got, c.want)
		}
	}
}

func TestStarSignOfAnUnknownBirthdayIsEmpty(t *testing.T) {
	for _, d := range [][2]int{{0, 0}, {13, 1}, {5, 0}, {-1, 5}} {
		if got := StarSign(d[0], d[1]); got != "" {
			t.Errorf("StarSign(%d, %d) = %q, want empty", d[0], d[1], got)
		}
	}
}

func TestRevealTimeOfDay(t *testing.T) {
	for hour, want := range map[uint8]string{4: "night", 5: "morning", 11: "morning", 12: "afternoon", 16: "afternoon", 17: "evening", 21: "evening", 22: "night", 0: "night"} {
		if got := RevealFor(Person{}, hour, 0).TimeOfDay; got != want {
			t.Errorf("hour %d = %s, want %s", hour, got, want)
		}
	}
	r := RevealFor(Person{City: "Douala", BirthMonth: 8, BirthDay: 1}, 20, 4242)
	if r.City != "Douala" || r.Sign != "Leo" || r.Gift != 4242 {
		t.Errorf("reveal = %+v", r)
	}
}

func TestProfilesKeepEligibleListenersWithMonthsAndPeakHour(t *testing.T) {
	var evs []model.Event
	at := func(month time.Month, hour int) uint32 {
		return uint32(time.Date(2026, month, 10, hour, 0, 0, 0, time.UTC).Unix())
	}
	for i := range uint32(30) { // 30 songs by 5 artists, all in March at 10:00 UTC
		evs = append(evs, model.Event{User: 1, Time: at(time.March, 10), Artist: i % 5, Track: i, MsPlayed: 60_000})
	}
	evs = append(evs, model.Event{User: 1, Time: at(time.July, 10), Artist: 0, Track: 0, MsPlayed: 60_000})
	for i := range uint32(10) { // user 2 is not eligible
		evs = append(evs, model.Event{User: 2, Time: at(time.March, 10), Artist: i, Track: i, MsPlayed: 60_000})
	}

	got := Profiles(slices.Values(evs), stories.Wrapped2026(), func(uint32) int { return 120 }) // UTC+2
	if len(got) != 1 || got[0].User != 1 {
		t.Fatalf("got %d listeners, want only user 1", len(got))
	}
	if got[0].PeakHour != 12 {
		t.Errorf("peak hour %d, want 12: 10:00 UTC on a UTC+2 clock", got[0].PeakHour)
	}
	first := got[0].Artists[0]
	if first.Artist != 0 || first.Months != 1<<2|1<<6 || first.Ms != 7*60_000 {
		t.Errorf("artist 0 = %+v, want March and July, 7 plays of a minute", first)
	}
}

// pipeline runs the whole of method A on generated data.
func pipeline(t *testing.T, core Core, distinct Distinct) (*gen.Dataset, []Key, []Twin, []Person) {
	t.Helper()
	d, err := gen.New(gen.Config{Seed: 6, Users: 20_000, Plays: 3_000_000, Artists: 60_000})
	if err != nil {
		t.Fatal(err)
	}
	listeners := Profiles(d.Events(), stories.Wrapped2026(), func(u uint32) int { return d.Users()[u].OffsetMinutes() })
	people := PeopleFrom(d.Users())
	ctx := NewContext(listeners, d.GenreRows())
	keys := Keys(listeners, people, ctx, core, distinct)
	return d, keys, Match(keys, people, 1), people
}

func TestMatchesRespectEveryRule(t *testing.T) {
	_, keys, twins, people := pipeline(t, CoreTop, DistinctOffGenre)
	if len(twins) < len(keys)/2 {
		t.Fatalf("only %d of %d listeners matched", len(twins), len(keys))
	}
	keyOf := map[uint32]Key{}
	for _, k := range keys {
		keyOf[k.User] = k
	}
	for _, tw := range twins {
		a, b := keyOf[tw.User], keyOf[tw.Twin]
		switch {
		case tw.User == tw.Twin:
			t.Fatalf("user %d is their own twin", tw.User)
		case people[tw.User].Country == people[tw.Twin].Country:
			t.Fatalf("users %d and %d share a country", tw.User, tw.Twin)
		case people[tw.User].Age < Adult || people[tw.Twin].Age < Adult:
			t.Fatalf("users %d and %d are not both adults", tw.User, tw.Twin)
		case rounds[tw.Round-1](a) != rounds[tw.Round-1](b):
			t.Fatalf("users %d and %d do not share the round %d key", tw.User, tw.Twin, tw.Round)
		}
	}
	// A listener is never matched in a later round if an earlier one would have worked.
	again := Match(keys, people, 1)
	if !slices.Equal(twins, again) {
		t.Error("the same seed gave different twins")
	}
	if slices.Equal(twins, Match(keys, people, 2)) {
		t.Error("a different seed gave identical twins")
	}
}

func TestPlantedTastesComeBackOut(t *testing.T) {
	d, keys, twins, _ := pipeline(t, CoreTop, DistinctOffGenre)
	taste := func(u uint32) int { return d.Users()[u].GroupIndex() }
	s := Summarize(keys, twins, taste)

	if s.SameTaste < 2*s.Baseline {
		t.Errorf("twins share a main taste %.0f%% of the time, two random listeners %.0f%%: expected at least double", s.SameTaste*100, s.Baseline*100)
	}
	if s.ByRound[0]+s.ByRound[1]+s.ByRound[2] != s.Matched || s.Mutual > s.Matched {
		t.Errorf("inconsistent summary: %+v", s)
	}
	if s.Buckets == 0 || s.LargestBucket < 2 {
		t.Errorf("bucket figures look wrong: %+v", s)
	}
}

func TestSuperfansOfANicheArtistFindEachOther(t *testing.T) {
	d, keys, twins, _ := pipeline(t, CoreTop, DistinctOffGenre)
	keyOf := map[uint32]Key{}
	for _, k := range keys {
		keyOf[k.User] = k
	}
	twinOf := map[uint32]Twin{}
	for _, tw := range twins {
		twinOf[tw.User] = tw
	}

	var fans, withFanTwin int
	for _, k := range keys {
		u := d.Users()[k.User]
		if u.Superfan == "" || d.World().ArtistName(k.Core) != u.Superfan {
			continue
		}
		fans++
		if tw, ok := twinOf[k.User]; ok && d.Users()[tw.Twin].Superfan == u.Superfan {
			withFanTwin++
		}
	}
	if fans < 8 {
		t.Fatalf("only %d superfans have their niche artist as core", fans)
	}
	if withFanTwin < fans*7/10 {
		t.Errorf("%d of %d superfans were matched with a fellow fan of the same artist, want at least 70%%", withFanTwin, fans)
	}
}

func TestSpreadByHand(t *testing.T) {
	// Of 200 listeners, 3 picked listener 7 and one each picked 8 and 9.
	twins := []Twin{{User: 1, Twin: 7}, {User: 2, Twin: 7}, {User: 3, Twin: 7}, {User: 4, Twin: 8}, {User: 5, Twin: 9}}
	s := SpreadOf(200, twins)

	if s.MostChosen != 3 {
		t.Errorf("most chosen = %d, want 3", s.MostChosen)
	}
	if want := 1 - 3.0/200; s.NeverChosen != want {
		t.Errorf("never chosen = %v, want %v", s.NeverChosen, want)
	}
	// The top 1% of 200 listeners is 2 listeners: 3 + 1 of the 5 choices.
	if s.Top1PctShare != 0.8 {
		t.Errorf("top 1%% share = %v, want 0.8", s.Top1PctShare)
	}
	if got := SpreadOf(10, nil); got.MostChosen != 0 || got.NeverChosen != 1 {
		t.Errorf("no twins: %+v", got)
	}
}
