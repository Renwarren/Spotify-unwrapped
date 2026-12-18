// Package hll is a HyperLogLog sketch: it estimates how many distinct keys it
// has seen in a few kilobytes, however many there are, with an error of about
// 1.04/sqrt(m) for m registers.
package hll

import (
	"errors"
	"math"
	"math/bits"
)

// Sketch holds 2^p one-byte registers.
type Sketch struct {
	p    uint8
	regs []uint8
}

func New(p uint8) (*Sketch, error) {
	if p < 7 || p > 18 {
		return nil, errors.New("hll: precision must be between 7 and 18")
	}
	return &Sketch{p: p, regs: make([]uint8, 1<<p)}, nil
}

// Add records a key. Adding it again changes nothing.
func (s *Sketch) Add(key uint64) {
	h := mix(key)
	index := h >> (64 - s.p)
	// The sentinel bit bounds the rank when the remaining bits are all zero.
	rank := uint8(bits.LeadingZeros64(h<<s.p|1<<(s.p-1))) + 1
	if rank > s.regs[index] {
		s.regs[index] = rank
	}
}

// Merge folds another sketch of the same precision in. The result is exactly
// the sketch of both key sets together, which is why sketches can be built on
// separate workers and combined by sending a few kilobytes.
func (s *Sketch) Merge(o *Sketch) error {
	if s.p != o.p {
		return errors.New("hll: cannot merge sketches of different precision")
	}
	for i, r := range o.regs {
		s.regs[i] = max(s.regs[i], r)
	}
	return nil
}

// Estimate is the number of distinct keys seen.
func (s *Sketch) Estimate() float64 {
	m := float64(len(s.regs))
	var sum float64
	zeros := 0
	for _, r := range s.regs {
		sum += math.Ldexp(1, -int(r))
		if r == 0 {
			zeros++
		}
	}
	alpha := 0.7213 / (1 + 1.079/m)
	estimate := alpha * m * m / sum
	// With many empty registers the raw estimate is biased high; counting the
	// empty registers directly is accurate there.
	if estimate <= 2.5*m && zeros > 0 {
		return m * math.Log(m/float64(zeros))
	}
	return estimate
}

// Bytes is the memory the registers use.
func (s *Sketch) Bytes() int { return len(s.regs) }

// StdError is the expected relative error of one estimate.
func (s *Sketch) StdError() float64 { return 1.04 / math.Sqrt(float64(len(s.regs))) }

// mix is the splitmix64 finaliser: HyperLogLog needs well-spread bits, and raw
// IDs are neither random nor evenly spread.
func mix(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}
