package embed

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"unwrapped/internal/gen"
	"unwrapped/internal/stories"
	"unwrapped/internal/twin"
)

func TestCholeskySolvesASymmetricPositiveDefiniteSystem(t *testing.T) {
	const k = 12
	r := rand.New(rand.NewPCG(1, 1))
	b := make([]float64, k*k)
	for i := range b {
		b[i] = r.NormFloat64()
	}
	a := make([]float64, k*k) // A = B Bᵀ + I
	for i := range k {
		for j := range k {
			for p := range k {
				a[i*k+j] += b[i*k+p] * b[j*k+p]
			}
		}
		a[i*k+i]++
	}
	want := make([]float64, k)
	rhs := make([]float64, k)
	for i := range k {
		want[i] = r.NormFloat64()
	}
	for i := range k {
		for j := range k {
			rhs[i] += a[i*k+j] * want[j]
		}
	}

	if err := choleskySolve(slices.Clone(a), rhs, k); err != nil {
		t.Fatal(err)
	}
	for i := range k {
		if math.Abs(rhs[i]-want[i]) > 1e-9 {
			t.Fatalf("x[%d] = %v, want %v", i, rhs[i], want[i])
		}
	}
	if err := choleskySolve([]float64{1, 2, 2, 1}, []float64{1, 1}, 2); err == nil {
		t.Error("an indefinite matrix should be refused")
	}
}

func TestNPYFileHasTheLayoutNumPyExpects(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteNPY(&buf, []int{2, 3}, []float32{1, 2, 3, 4, 5, 6}); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	if !bytes.HasPrefix(raw, []byte("\x93NUMPY\x01\x00")) {
		t.Fatalf("bad magic %q", raw[:8])
	}
	headerLen := int(binary.LittleEndian.Uint16(raw[8:10]))
	header := string(raw[10 : 10+headerLen])
	if (10+headerLen)%64 != 0 || !strings.HasSuffix(header, "\n") {
		t.Errorf("header of %d bytes is not 64-aligned or lacks a newline", 10+headerLen)
	}
	for _, want := range []string{"'descr': '<f4'", "'fortran_order': False", "'shape': (2, 3)"} {
		if !strings.Contains(header, want) {
			t.Errorf("header %q lacks %q", header, want)
		}
	}
	data := raw[10+headerLen:]
	if len(data) != 24 || math.Float32frombits(binary.LittleEndian.Uint32(data[20:])) != 6 {
		t.Errorf("data is %d bytes, last value wrong", len(data))
	}

	buf.Reset()
	if err := WriteNPY(&buf, []int{3}, []uint8{1, 2, 3}); err != nil || !strings.Contains(buf.String(), "'shape': (3,)") || !strings.Contains(buf.String(), "'|u1'") {
		t.Errorf("a one-dimensional uint8 array should say shape (3,) and |u1: %v", err)
	}
	if err := WriteNPY(&buf, []int{2, 2}, []float32{1}); err == nil {
		t.Error("a shape that does not match the data should be refused")
	}
}

func TestMatrixIsConsistentByRowAndByColumn(t *testing.T) {
	ls := []twin.Listener{
		{User: 5, Artists: []twin.Listening{{Artist: 2, Ms: 60_000}, {Artist: 9, Ms: 120_000}}},
		{User: 8, Artists: []twin.Listening{{Artist: 9, Ms: 60_000}}},
	}
	m := NewMatrix(ls)
	if !slices.Equal(m.Artists, []uint32{2, 9}) || m.Nonzeros() != 3 {
		t.Fatalf("artists %v, %d nonzeros", m.Artists, m.Nonzeros())
	}
	// Artist 9 has two listeners, so it appears twice in the by-artist form.
	idx, val := m.byItem.row(1)
	if !slices.Equal(idx, []int32{0, 1}) || len(val) != 2 {
		t.Errorf("artist 9 is played by rows %v", idx)
	}
	// The rarer artist weighs more per minute: the same minute of listening.
	rare, common := m.byUser.val[0], m.byUser.val[2] // artist 2 (1 listener) vs artist 9 (2), both log(2) minutes
	if rare <= common {
		t.Errorf("weight of the rarer artist %v should exceed the common one %v", rare, common)
	}
}

func smallModel(t *testing.T) (Model, *gen.Dataset, []twin.Listener) {
	t.Helper()
	d, err := gen.New(gen.Config{Seed: 4, Users: 8000, Plays: 1_600_000, Artists: 25_000})
	if err != nil {
		t.Fatal(err)
	}
	ls := twin.Profiles(d.Events(), stories.Wrapped2026(), func(u uint32) int { return d.Users()[u].OffsetMinutes() })
	cfg := DefaultConfig()
	cfg.Factors, cfg.Iterations = 16, 6
	m, err := Fit(NewMatrix(ls), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return m, d, ls
}

func TestLossNeverIncreases(t *testing.T) {
	m, _, _ := smallModel(t)
	if len(m.Loss) != 6 {
		t.Fatalf("%d losses, want one per iteration", len(m.Loss))
	}
	for i := 1; i < len(m.Loss); i++ {
		if m.Loss[i] > m.Loss[i-1]*(1+1e-9) {
			t.Errorf("loss rose from %v to %v at iteration %d", m.Loss[i-1], m.Loss[i], i)
		}
	}
	if m.Loss[len(m.Loss)-1] >= m.Loss[0]*0.9 {
		t.Errorf("loss only fell from %v to %v: the fit is not learning", m.Loss[0], m.Loss[len(m.Loss)-1])
	}
}

func TestListenersWithTheSameTasteEndUpCloser(t *testing.T) {
	m, d, _ := smallModel(t)
	var same, different float64
	var nSame, nDifferent int
	r := rand.New(rand.NewPCG(3, 3))
	for range 20_000 {
		a, b := r.IntN(len(m.Users)), r.IntN(len(m.Users))
		if a == b {
			continue
		}
		sim := Cosine(m.UserVector(a), m.UserVector(b))
		if d.Users()[m.Users[a]].GroupIndex() == d.Users()[m.Users[b]].GroupIndex() {
			same, nSame = same+sim, nSame+1
		} else {
			different, nDifferent = different+sim, nDifferent+1
		}
	}
	if same/float64(nSame) < different/float64(nDifferent)+0.2 {
		t.Errorf("mean cosine %.2f within a taste group and %.2f across: expected a gap of at least 0.2", same/float64(nSame), different/float64(nDifferent))
	}
}

func TestEmbeddingDefinitionsPickPlayedArtists(t *testing.T) {
	m, _, ls := smallModel(t)
	core, distinct := m.CoreCentral(0), m.DistinctFarthest(0.02)
	for _, l := range ls[:300] {
		c := core(l)
		dist := distinct(twin.Context{}, l, c)
		played := func(a uint32) bool {
			return slices.ContainsFunc(l.Artists, func(x twin.Listening) bool { return x.Artist == a })
		}
		if !played(c) || !played(dist) || c == dist {
			t.Fatalf("user %d: core %d, distinct %d: both must be played, and different", l.User, c, dist)
		}
	}
}

func TestAFailedSolveIsReportedNotHung(t *testing.T) {
	_, _, ls := smallModel(t)
	cfg := DefaultConfig()
	cfg.Factors, cfg.Iterations, cfg.Lambda, cfg.Workers = 8, 2, -100, 3 // not positive definite
	if _, err := Fit(NewMatrix(ls[:200]), cfg); err == nil {
		t.Error("expected an error from a system that cannot be solved")
	}
}

func TestCoreCentralHonoursTheListenerFloor(t *testing.T) {
	m, _, ls := smallModel(t)
	_, cols := m.indexes()
	listeners := func(artist uint32) int {
		j := cols[artist]
		return int(m.byItem.start[j+1] - m.byItem.start[j])
	}
	const floor = 20
	withFloor, raw := m.CoreCentral(floor), m.CoreCentral(0)

	var rawLoners int
	for _, l := range ls {
		if listeners(raw(l)) < floor {
			rawLoners++
		}
		eligible := false
		for _, a := range l.Artists {
			eligible = eligible || listeners(a.Artist) >= floor
		}
		if got := listeners(withFloor(l)); eligible && got < floor {
			t.Fatalf("user %d: core has %d listeners, below the floor, though a qualifying artist was played", l.User, got)
		}
	}
	if rawLoners < len(ls)/4 {
		t.Errorf("only %d of %d unfloored cores are rare artists; the floor was supposed to fix a common problem", rawLoners, len(ls))
	}
}
