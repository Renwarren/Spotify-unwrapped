package embed

import (
	"math"
	"slices"
	"sync"

	"unwrapped/internal/twin"
)

// Neighbor is another listener and how similar they are (cosine).
type Neighbor struct {
	User uint32
	Sim  float32
}

// NearestTwins finds, for every adult, the k most similar adults in other
// countries, best first, by comparing against all of them. Row i of the result
// belongs to m.Users[i]; minors get nil. It is the true answer that the
// approximate indexes in python/twin-ann are measured against.
func NearestTwins(m Model, people []twin.Person, k, workers int) [][]Neighbor {
	n, dim := len(m.Users), m.K
	unit := make([]float32, len(m.User))
	for i := range n {
		v := m.UserVector(i)
		var norm float64
		for _, x := range v {
			norm += float64(x) * float64(x)
		}
		if norm == 0 {
			continue
		}
		scale := float32(1 / math.Sqrt(norm))
		for p := range dim {
			unit[i*dim+p] = v[p] * scale
		}
	}

	var adults []int
	for i, u := range m.Users {
		if people[u].Age >= twin.Adult {
			adults = append(adults, i)
		}
	}

	out := make([][]Neighbor, n)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, i := range adults[len(adults)*w/workers : len(adults)*(w+1)/workers] {
				out[i] = nearest(unit, dim, m.Users, people, adults, i, k)
			}
		}()
	}
	wg.Wait()
	return out
}

func nearest(unit []float32, dim int, users []uint32, people []twin.Person, adults []int, i, k int) []Neighbor {
	query := unit[i*dim : i*dim+dim]
	country := people[users[i]].Country
	top := make([]Neighbor, 0, k)
	for _, j := range adults {
		if people[users[j]].Country == country {
			continue // the same country, and with it the listener themselves
		}
		cand := unit[j*dim : j*dim+dim]
		var sim float32
		for p := range dim {
			sim += query[p] * cand[p]
		}
		if len(top) == k && !closer(Neighbor{users[j], sim}, top[k-1]) {
			continue
		}
		if len(top) < k {
			top = append(top, Neighbor{})
		}
		pos := len(top) - 1
		for pos > 0 && closer(Neighbor{users[j], sim}, top[pos-1]) {
			top[pos] = top[pos-1]
			pos--
		}
		top[pos] = Neighbor{users[j], sim}
	}
	return top
}

// closer orders neighbours by similarity, and by user ID when they tie, so the
// answer never depends on the order the candidates were scanned in.
func closer(a, b Neighbor) bool { return a.Sim > b.Sim || (a.Sim == b.Sim && a.User < b.User) }

// Pair is two listeners matched with each other.
type Pair struct {
	A, B uint32
	Sim  float32
}

// PairMutually forces two-way twins: it takes every listener's neighbours as
// possible pairs, best first, and pairs two listeners whenever neither has been
// paired yet. It is greedy, not optimal, and some listeners end up unpaired.
func PairMutually(users []uint32, neighbors [][]Neighbor) []Pair {
	var edges []Pair
	for i, ns := range neighbors {
		for _, n := range ns {
			edges = append(edges, Pair{A: users[i], B: n.User, Sim: n.Sim})
		}
	}
	slices.SortFunc(edges, func(x, y Pair) int {
		switch {
		case x.Sim != y.Sim:
			if x.Sim > y.Sim {
				return -1
			}
			return 1
		case x.A != y.A:
			return int(x.A) - int(y.A)
		default:
			return int(x.B) - int(y.B)
		}
	})
	paired := map[uint32]bool{}
	var pairs []Pair
	for _, e := range edges {
		if !paired[e.A] && !paired[e.B] {
			paired[e.A], paired[e.B] = true, true
			pairs = append(pairs, e)
		}
	}
	return pairs
}
