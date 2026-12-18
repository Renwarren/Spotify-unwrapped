package falseshare

import (
	"fmt"
	"testing"
)

func TestBothLayoutsCountEverything(t *testing.T) {
	for _, workers := range []int{1, 4, 9} {
		want := int64(workers * 1000)
		if got := CountAdjacent(workers, 1000); got != want {
			t.Errorf("adjacent, %d workers: %d, want %d", workers, got, want)
		}
		if got := CountPadded(workers, 1000); got != want {
			t.Errorf("padded, %d workers: %d, want %d", workers, got, want)
		}
	}
}

const increments = 5_000_000

func BenchmarkCounters(b *testing.B) {
	for _, workers := range []int{1, 2, 4, 8} {
		b.Run(fmt.Sprintf("adjacent/workers=%d", workers), func(b *testing.B) {
			for range b.N {
				CountAdjacent(workers, increments)
			}
		})
		b.Run(fmt.Sprintf("padded/workers=%d", workers), func(b *testing.B) {
			for range b.N {
				CountPadded(workers, increments)
			}
		})
	}
}
