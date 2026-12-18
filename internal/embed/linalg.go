package embed

import (
	"errors"
	"math"
)

// choleskySolve solves A x = b for a symmetric positive-definite k-by-k matrix.
// a is stored row by row and is overwritten, and b is overwritten with x. Only
// the lower triangle of a is read.
func choleskySolve(a, b []float64, k int) error {
	for j := range k {
		d := a[j*k+j]
		for p := range j {
			d -= a[j*k+p] * a[j*k+p]
		}
		if d <= 0 || math.IsNaN(d) {
			return errors.New("embed: matrix is not positive definite")
		}
		a[j*k+j] = math.Sqrt(d)
		for i := j + 1; i < k; i++ {
			s := a[i*k+j]
			for p := range j {
				s -= a[i*k+p] * a[j*k+p]
			}
			a[i*k+j] = s / a[j*k+j]
		}
	}
	for i := range k { // forward: L y = b
		for p := range i {
			b[i] -= a[i*k+p] * b[p]
		}
		b[i] /= a[i*k+i]
	}
	for i := k - 1; i >= 0; i-- { // backward: Lᵀ x = y
		for p := i + 1; p < k; p++ {
			b[i] -= a[p*k+i] * b[p]
		}
		b[i] /= a[i*k+i]
	}
	return nil
}
