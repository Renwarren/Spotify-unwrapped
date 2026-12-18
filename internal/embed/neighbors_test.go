package embed

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"testing"

	"unwrapped/internal/twin"
)

// toyModel is listeners with hand-set vectors, which is all NearestTwins reads.
func toyModel(vectors [][]float32) Model {
	m := Model{K: len(vectors[0])}
	for i, v := range vectors {
		m.Users = append(m.Users, uint32(i))
		m.User = append(m.User, v...)
	}
	return m
}

func adults(countries ...uint8) []twin.Person {
	people := make([]twin.Person, len(countries))
	for i, c := range countries {
		people[i] = twin.Person{Country: c, Age: 30}
	}
	return people
}

func TestNearestTwinsFollowTheRules(t *testing.T) {
	m := toyModel([][]float32{{1, 0}, {0.9, 0.1}, {0, 1}, {0.99, 0.02}, {2, 0}})
	people := adults(0, 1, 2, 0, 3)
	people[1].Age = 15 // a minor can be nobody's twin, and has none

	got := NearestTwins(m, people, 5, 2)
	if got[1] != nil {
		t.Errorf("a minor has neighbours %v", got[1])
	}
	// User 0's nearest are 4 (the same direction, so cosine 1) then 2; 3 shares
	// its country and 1 is a minor.
	want := []uint32{4, 2}
	var ids []uint32
	for _, n := range got[0] {
		ids = append(ids, n.User)
	}
	if !slices.Equal(ids, want) {
		t.Errorf("user 0's twins are %v, want %v", ids, want)
	}
	if got[0][0].Sim < 0.999 {
		t.Errorf("a vector twice as long in the same direction has cosine %v, want 1", got[0][0].Sim)
	}
}

func TestNearestTwinsAgreeWithAnObviousScan(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 5))
	const n, dim = 300, 12
	vectors := make([][]float32, n)
	countries := make([]uint8, n)
	for i := range vectors {
		vectors[i] = make([]float32, dim)
		for p := range dim {
			vectors[i][p] = float32(r.NormFloat64())
		}
		countries[i] = uint8(r.IntN(6))
	}
	m, people := toyModel(vectors), adults(countries...)

	for _, workers := range []int{1, 4} {
		got := NearestTwins(m, people, 3, workers)
		for i := range n {
			var all []Neighbor
			for j := range n {
				if countries[j] != countries[i] {
					all = append(all, Neighbor{uint32(j), float32(Cosine(vectors[i], vectors[j]))})
				}
			}
			slices.SortFunc(all, func(a, b Neighbor) int {
				return cmp.Or(cmp.Compare(b.Sim, a.Sim), cmp.Compare(a.User, b.User))
			})
			for rank := range 3 {
				if got[i][rank].User != all[rank].User {
					t.Fatalf("%d workers, listener %d, rank %d: got %d, want %d", workers, i, rank, got[i][rank].User, all[rank].User)
				}
			}
		}
	}
}

func TestPairMutuallyTakesTheBestPairsFirstAndUsesEveryoneOnce(t *testing.T) {
	users := []uint32{1, 2, 3, 4, 5}
	neighbors := [][]Neighbor{
		{{User: 2, Sim: 0.9}, {User: 3, Sim: 0.8}},  // 1: wants 2, then 3
		{{User: 1, Sim: 0.9}, {User: 3, Sim: 0.5}},  // 2: wants 1
		{{User: 4, Sim: 0.95}, {User: 1, Sim: 0.8}}, // 3: wants 4 most of all
		{{User: 3, Sim: 0.95}},
		{{User: 1, Sim: 0.1}}, // 5: only a weak pair, and 1 is gone by then
	}
	pairs := PairMutually(users, neighbors)

	if len(pairs) != 2 || pairs[0].A != 3 || pairs[0].B != 4 || pairs[1].A != 1 || pairs[1].B != 2 {
		t.Fatalf("got %+v, want 3-4 first and then 1-2", pairs)
	}
	seen := map[uint32]bool{}
	for _, p := range pairs {
		if seen[p.A] || seen[p.B] {
			t.Fatalf("listener paired twice in %+v", pairs)
		}
		seen[p.A], seen[p.B] = true, true
	}
	if seen[5] {
		t.Error("listener 5 should be left without a twin")
	}
}
