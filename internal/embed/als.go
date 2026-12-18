package embed

import (
	"math"
	"math/rand/v2"
	"runtime"
	"sync"
	"sync/atomic"
)

// Config sets the factorisation. The defaults come from the implicit ALS paper
// of Hu, Koren and Volinsky, except Factors, which the roadmap asks for.
type Config struct {
	Factors    int     // length of each vector
	Iterations int     // rounds of updating listeners then artists
	Alpha      float64 // how much a stronger signal raises confidence
	Lambda     float64 // regularisation
	Seed       uint64
	Workers    int
}

func DefaultConfig() Config {
	return Config{Factors: 64, Iterations: 8, Alpha: 40, Lambda: 0.1, Seed: 1, Workers: runtime.GOMAXPROCS(0)}
}

// Model is a fitted factorisation. Row i of User belongs to Users[i], and row j
// of Item to Artists[j]; both are flat arrays of Factors values per row.
type Model struct {
	Matrix
	K          int
	User, Item []float32
	Loss       []float64 // after each iteration
}

// Fit alternates between solving for every listener's vector with the artists'
// held fixed, and for every artist's with the listeners' held fixed. Each of
// those solves is a small independent linear system per row.
func Fit(m Matrix, cfg Config) (Model, error) {
	k := cfg.Factors
	model := Model{Matrix: m, K: k, User: make([]float32, len(m.Users)*k), Item: make([]float32, len(m.Artists)*k)}
	r := rand.New(rand.NewPCG(cfg.Seed, 99))
	for i := range model.Item {
		model.Item[i] = float32(r.NormFloat64() * 0.1)
	}

	for range cfg.Iterations {
		if err := solveSide(model.User, model.Item, m.byUser, cfg); err != nil {
			return Model{}, err
		}
		if err := solveSide(model.Item, model.User, m.byItem, cfg); err != nil {
			return Model{}, err
		}
		model.Loss = append(model.Loss, loss(model, cfg))
	}
	return model, nil
}

// solveSide recomputes every row of target from the fixed rows of other. For a
// row with observed entries j, weights c_j = 1 + alpha*value, it solves
//
//	(G + sum_j (c_j - 1) y_j y_jᵀ + lambda I) x = sum_j c_j y_j
//
// where G is the sum of y yᵀ over all of other: the unobserved entries enter
// through G once, instead of being visited one by one.
func solveSide(target, other []float32, side compressed, cfg Config) error {
	k := cfg.Factors
	gram := gramian(other, k, cfg.Workers)
	rows := len(side.start) - 1

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		failure error
		failed  atomic.Bool
		next    = make(chan [2]int, cfg.Workers)
	)
	for range cfg.Workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a, b := make([]float64, k*k), make([]float64, k)
			for span := range next {
				// After a failure keep draining the channel, so the sender never blocks.
				if failed.Load() {
					continue
				}
				for i := span[0]; i < span[1]; i++ {
					copy(a, gram)
					for p := range k {
						a[p*k+p] += cfg.Lambda
						b[p] = 0
					}
					idx, val := side.row(i)
					for n, j := range idx {
						c := 1 + cfg.Alpha*float64(val[n])
						y := other[int(j)*k : int(j)*k+k]
						for p := range k {
							yp := float64(y[p])
							b[p] += c * yp
							w := (c - 1) * yp
							for q := 0; q <= p; q++ {
								a[p*k+q] += w * float64(y[q])
							}
						}
					}
					if err := choleskySolve(a, b, k); err != nil {
						mu.Lock()
						failure = err
						mu.Unlock()
						failed.Store(true)
						break
					}
					for p := range k {
						target[i*k+p] = float32(b[p])
					}
				}
			}
		}()
	}
	const chunk = 256
	for lo := 0; lo < rows; lo += chunk {
		next <- [2]int{lo, min(lo+chunk, rows)}
	}
	close(next)
	wg.Wait()
	return failure
}

// gramian is the sum over rows of y yᵀ, as a full k-by-k matrix (lower
// triangle filled), built from per-worker partial sums.
func gramian(y []float32, k, workers int) []float64 {
	rows := len(y) / k
	parts := make([][]float64, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g := make([]float64, k*k)
			for i := rows * w / workers; i < rows*(w+1)/workers; i++ {
				row := y[i*k : i*k+k]
				for p := range k {
					yp := float64(row[p])
					for q := 0; q <= p; q++ {
						g[p*k+q] += yp * float64(row[q])
					}
				}
			}
			parts[w] = g
		}()
	}
	wg.Wait()
	total := make([]float64, k*k)
	for _, g := range parts {
		for i, v := range g {
			total[i] += v
		}
	}
	return total
}

// loss is the objective ALS minimises: confidence-weighted squared error over
// every listener-artist pair, plus regularisation. Unobserved pairs are
// folded in through the Gramian, as in the solve.
func loss(m Model, cfg Config) float64 {
	k := m.K
	gram := gramian(m.Item, k, cfg.Workers)
	var total float64
	for i := range len(m.Users) {
		x := m.User[i*k : i*k+k]
		for p := range k {
			xp := float64(x[p])
			total += cfg.Lambda * xp * xp
			for q := range k {
				g := gram[max(p, q)*k+min(p, q)]
				total += xp * g * float64(x[q])
			}
		}
		idx, val := m.byUser.row(i)
		for n, j := range idx {
			var s float64
			for p := range k {
				s += float64(x[p]) * float64(m.Item[int(j)*k+p])
			}
			c := 1 + cfg.Alpha*float64(val[n])
			total += c*(1-s)*(1-s) - s*s
		}
	}
	for _, v := range m.Item {
		total += cfg.Lambda * float64(v) * float64(v)
	}
	return total
}

// Cosine is the cosine similarity of two vectors.
func Cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// UserVector is the vector of the i-th listener.
func (m Model) UserVector(i int) []float32 { return m.User[i*m.K : i*m.K+m.K] }

// ItemVector is the vector of the j-th artist.
func (m Model) ItemVector(j int) []float32 { return m.Item[j*m.K : j*m.K+m.K] }
