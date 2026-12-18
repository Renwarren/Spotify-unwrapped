// Package bench measures one run of a function: wall time, peak heap and GC cost.
package bench

import (
	"runtime"
	"runtime/metrics"
	"time"
)

type Result struct {
	Wall     time.Duration
	PeakHeap uint64 // peak heap in use, minus what was already live at the start
	GCs      int
	GCCPU    time.Duration // CPU spent in the collector, across all cores; the runtime adds it in as each cycle ends, so it undercounts runs of only a few collections
}

const sampleEvery = 20 * time.Millisecond

const (
	metricGCCycles = "/gc/cycles/total:gc-cycles"
	metricGCCPU    = "/cpu/classes/gc/total:cpu-seconds"
)

// Measure runs fn once. Peak heap is sampled, so a spike shorter than the
// sampling interval can be missed.
func Measure(fn func()) Result {
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	gcBefore := readGC()

	peak := before.HeapInuse
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var m runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(sampleEvery):
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapInuse)
			}
		}
	}()

	start := time.Now()
	fn()
	wall := time.Since(start)
	close(stop)
	<-done

	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	peak = max(peak, after.HeapInuse)
	gcAfter := readGC()

	return Result{
		Wall:     wall,
		PeakHeap: peak - before.HeapInuse,
		GCs:      int(gcAfter.cycles - gcBefore.cycles),
		GCCPU:    time.Duration((gcAfter.cpuSeconds - gcBefore.cpuSeconds) * float64(time.Second)),
	}
}

type gcStats struct {
	cycles     uint64
	cpuSeconds float64
}

// readGC reads GC cycles and CPU from runtime/metrics. The pause figures in
// MemStats, debug.ReadGCStats and the pause histogram all read zero on the
// dev machine even though GODEBUG=gctrace=1 shows pauses, so they are unused.
func readGC() gcStats {
	samples := []metrics.Sample{{Name: metricGCCycles}, {Name: metricGCCPU}}
	metrics.Read(samples)
	return gcStats{
		cycles:     samples[0].Value.Uint64(),
		cpuSeconds: samples[1].Value.Float64(),
	}
}
