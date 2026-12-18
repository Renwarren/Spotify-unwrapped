package twin

import "slices"

// Summary measures a matching, to compare ways of choosing the two artists.
type Summary struct {
	Users, Matched int
	ByRound        [3]int

	Buckets       int // groups of listeners sharing the same pair
	LargestBucket int
	InSingleton   int // listeners whose pair nobody else has

	Mutual    int // listeners whose twin chose them back
	MaxChosen int // the most listeners that picked the same person

	// SameTaste is the share of matched twins with the same main taste group as
	// the listener; Baseline is what two random listeners would share.
	SameTaste, Baseline float64
}

// Summarize needs the main taste group of every listener, which only the
// synthetic data knows.
func Summarize(keys []Key, twins []Twin, taste func(user uint32) int) Summary {
	s := Summary{Users: len(keys), Matched: len(twins)}

	pairs := make([]uint64, len(keys))
	for i, k := range keys {
		pairs[i] = rounds[0](k)
	}
	slices.Sort(pairs)
	for i := 0; i < len(pairs); {
		j := i
		for j < len(pairs) && pairs[j] == pairs[i] {
			j++
		}
		s.Buckets++
		s.LargestBucket = max(s.LargestBucket, j-i)
		if j-i == 1 {
			s.InSingleton++
		}
		i = j
	}

	twinOf := make(map[uint32]uint32, len(twins))
	chosen := map[uint32]int{}
	same := 0
	for _, t := range twins {
		s.ByRound[t.Round-1]++
		twinOf[t.User] = t.Twin
		chosen[t.Twin]++
		if taste(t.User) == taste(t.Twin) {
			same++
		}
	}
	for _, t := range twins {
		if back, ok := twinOf[t.Twin]; ok && back == t.User {
			s.Mutual++
		}
	}
	for _, n := range chosen {
		s.MaxChosen = max(s.MaxChosen, n)
	}
	if len(twins) > 0 {
		s.SameTaste = float64(same) / float64(len(twins))
	}

	groups := map[int]int{}
	for _, k := range keys {
		groups[taste(k.User)]++
	}
	for _, n := range groups {
		share := float64(n) / float64(len(keys))
		s.Baseline += share * share
	}
	return s
}

// Spread says how evenly the twin choices are shared out.
type Spread struct {
	NeverChosen  float64 // share of listeners that nobody was matched with
	MostChosen   int     // the most times one listener was chosen
	Top1PctShare float64 // share of all choices that went to the most-chosen 1% of listeners
}

// SpreadOf measures how often each of the listeners was picked as a twin.
func SpreadOf(listeners int, twins []Twin) Spread {
	chosen := map[uint32]int{}
	for _, t := range twins {
		chosen[t.Twin]++
	}
	counts := make([]int, 0, len(chosen))
	for _, n := range chosen {
		counts = append(counts, n)
	}
	slices.SortFunc(counts, func(a, b int) int { return b - a })

	s := Spread{NeverChosen: 1 - float64(len(chosen))/float64(listeners)}
	if len(counts) > 0 {
		s.MostChosen = counts[0]
	}
	top, sum := max(1, listeners/100), 0
	for _, n := range counts[:min(top, len(counts))] {
		sum += n
	}
	if len(twins) > 0 {
		s.Top1PctShare = float64(sum) / float64(len(twins))
	}
	return s
}
