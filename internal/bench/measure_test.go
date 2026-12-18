package bench

import (
	"runtime"
	"testing"
	"time"
)

var sink []byte

func TestMeasureReportsWallHeapAndGC(t *testing.T) {
	res := Measure(func() {
		sink = make([]byte, 64<<20)
		time.Sleep(3 * sampleEvery)
		runtime.GC()
	})
	if res.Wall < 3*sampleEvery {
		t.Errorf("wall = %v, want at least %v", res.Wall, 3*sampleEvery)
	}
	if res.PeakHeap < 32<<20 {
		t.Errorf("peak heap = %d bytes, want at least the 64 MiB allocated", res.PeakHeap)
	}
	// GC CPU is not asserted here: the runtime folds it in as each cycle ends, so
	// one forced collection of a short run can read as zero.
	if res.GCs == 0 || res.GCCPU < 0 {
		t.Errorf("expected a recorded GC, got %+v", res)
	}
}

func TestGCCPUShowsUpUnderAllocationPressure(t *testing.T) {
	res := Measure(func() {
		for range 4000 {
			sink = make([]byte, 256<<10) // garbage, so the collector has work every few allocations
		}
	})
	if res.GCs < 5 || res.GCCPU <= 0 {
		t.Errorf("1 GiB of garbage should cost several collections and some CPU, got %+v", res)
	}
}
