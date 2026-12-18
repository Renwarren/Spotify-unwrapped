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
	if res.GCs == 0 || res.GCCPU <= 0 {
		t.Errorf("expected a recorded GC, got %+v", res)
	}
}
