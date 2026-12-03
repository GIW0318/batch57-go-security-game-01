package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch57-go-game-av-10"
)

func newResampler(t *testing.T, ratio float64) *impl.ResamplePhaseContinuity {
	t.Helper()
	r, err := impl.NewResamplePhaseContinuity(impl.ResampleConfig{
		InitialRatio: ratio,
		MinRatio:     0.25,
		MaxRatio:     4,
	})
	if err != nil {
		t.Fatalf("NewResamplePhaseContinuity(%v) failed: %v", ratio, err)
	}
	return r
}

func processBlock(t *testing.T, r *impl.ResamplePhaseContinuity, input []float64) []float64 {
	t.Helper()
	out, err := r.ProcessBlock(input)
	if err != nil {
		t.Fatalf("ProcessBlock(%d samples) failed: %v", len(input), err)
	}
	return out
}

func ramp(start, count int) []float64 {
	out := make([]float64, count)
	for i := 0; i < count; i++ {
		out[i] = float64(start + i)
	}
	return out
}

func nearlyEqual(a, b, tolerance float64) bool {
	return math.Abs(a-b) <= tolerance
}

func TestConstructorValidation(t *testing.T) {
	if _, err := impl.NewResamplePhaseContinuity(impl.ResampleConfig{InitialRatio: 0, MinRatio: 0.25, MaxRatio: 4}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero initial ratio error = %v, want ErrInvalidConfig", err)
	}
	if _, err := impl.NewResamplePhaseContinuity(impl.ResampleConfig{InitialRatio: 2, MinRatio: 0, MaxRatio: 4}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero min ratio error = %v, want ErrInvalidConfig", err)
	}
	if _, err := impl.NewResamplePhaseContinuity(impl.ResampleConfig{InitialRatio: 2, MinRatio: 3, MaxRatio: 1}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("inverted range error = %v, want ErrInvalidConfig", err)
	}
	if _, err := impl.NewResamplePhaseContinuity(impl.ResampleConfig{InitialRatio: 5, MinRatio: 0.25, MaxRatio: 4}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("initial ratio above range error = %v, want ErrInvalidConfig", err)
	}
	r, err := impl.NewResamplePhaseContinuity(impl.ResampleConfig{InitialRatio: 2, MinRatio: 0.25, MaxRatio: 4})
	if err != nil {
		t.Fatalf("valid config failed: %v", err)
	}
	cfg := r.Config()
	if cfg.InitialRatio != 2 || cfg.MinRatio != 0.25 || cfg.MaxRatio != 4 {
		t.Fatalf("Config = %+v, want initial 2 in [0.25, 4]", cfg)
	}
}

func TestSetRatioValidation(t *testing.T) {
	r := newResampler(t, 2)
	if err := r.SetRatio(0); !errors.Is(err, impl.ErrInvalidRatio) {
		t.Fatalf("zero ratio error = %v, want ErrInvalidRatio", err)
	}
	if err := r.SetRatio(-1); !errors.Is(err, impl.ErrInvalidRatio) {
		t.Fatalf("negative ratio error = %v, want ErrInvalidRatio", err)
	}
	if err := r.SetRatio(math.NaN()); !errors.Is(err, impl.ErrInvalidRatio) {
		t.Fatalf("NaN ratio error = %v, want ErrInvalidRatio", err)
	}
	if err := r.SetRatio(math.Inf(1)); !errors.Is(err, impl.ErrInvalidRatio) {
		t.Fatalf("infinite ratio error = %v, want ErrInvalidRatio", err)
	}
	if err := r.SetRatio(5); !errors.Is(err, impl.ErrRatioRange) {
		t.Fatalf("ratio above range error = %v, want ErrRatioRange", err)
	}
	if err := r.SetRatio(0.1); !errors.Is(err, impl.ErrRatioRange) {
		t.Fatalf("ratio below range error = %v, want ErrRatioRange", err)
	}
	if err := r.SetRatio(1.5); err != nil {
		t.Fatalf("valid ratio failed: %v", err)
	}
	stats := r.Stats()
	if stats.Ratio != 2 || stats.PendingRatio != 1.5 {
		t.Fatalf("stats before block = %+v, want ratio 2 pending 1.5", stats)
	}
}

func TestFirstBlockOutput(t *testing.T) {
	r := newResampler(t, 2)
	out := processBlock(t, r, ramp(0, 8))
	if len(out) != 15 {
		t.Fatalf("first block outputs = %d, want 15", len(out))
	}
	if out[0] != 0 || out[2] != 1 || out[4] != 2 || out[14] != 7 {
		t.Fatalf("first block samples = first %v second %v third %v last %v, want 0 1 2 7", out[0], out[2], out[4], out[14])
	}
	stats := r.Stats()
	if stats.BlockIndex != 1 || stats.TotalInput != 8 || stats.TotalOutput != 15 {
		t.Fatalf("stats = %+v, want one block 8 in 15 out", stats)
	}
}

func TestSecondBlockPhaseContinuity(t *testing.T) {
	r := newResampler(t, 2)
	processBlock(t, r, ramp(0, 8))
	out := processBlock(t, r, ramp(8, 8))
	if len(out) != 16 {
		t.Fatalf("second block outputs = %d, want 16", len(out))
	}
	if !nearlyEqual(out[0], 7.5, 1e-9) {
		t.Fatalf("second block first sample = %v, want midpoint 7.5", out[0])
	}
	if !nearlyEqual(out[2], 8.5, 1e-9) {
		t.Fatalf("second block third sample = %v, want 8.5", out[2])
	}
	if !nearlyEqual(out[15], 15, 1e-9) {
		t.Fatalf("second block last sample = %v, want 15", out[15])
	}
	if !nearlyEqual(r.Phase(), 0.5, 1e-9) {
		t.Fatalf("phase after second block = %v, want 0.5", r.Phase())
	}
}

func TestSteadyBlockCounts(t *testing.T) {
	r := newResampler(t, 2)
	processBlock(t, r, ramp(0, 8))
	processBlock(t, r, ramp(8, 8))
	out := processBlock(t, r, ramp(16, 8))
	if len(out) != 16 {
		t.Fatalf("third block outputs = %d, want 16", len(out))
	}
	if r.BlockIndex() != 3 {
		t.Fatalf("block index = %d, want 3", r.BlockIndex())
	}
	if stats := r.Stats(); stats.TotalInput != 24 || stats.TotalOutput != 47 {
		t.Fatalf("stats = %+v, want 24 in and 47 out", stats)
	}
}

func TestRatioSwitchNextBlock(t *testing.T) {
	r := newResampler(t, 2)
	processBlock(t, r, ramp(0, 8))
	if err := r.SetRatio(0.5); err != nil {
		t.Fatalf("SetRatio(0.5) failed: %v", err)
	}
	out := processBlock(t, r, ramp(8, 8))
	if len(out) != 4 {
		t.Fatalf("block after ratio switch outputs = %d, want 4", len(out))
	}
	if !nearlyEqual(out[0], 7.5, 1e-9) {
		t.Fatalf("first switched sample = %v, want 7.5 from carried phase", out[0])
	}
	if !nearlyEqual(out[1], 9.5, 1e-9) {
		t.Fatalf("second switched sample = %v, want 9.5", out[1])
	}
	stats := r.Stats()
	if stats.Ratio != 0.5 || stats.PendingRatio != 0 {
		t.Fatalf("stats after switch = %+v, want ratio 0.5 and no pending", stats)
	}
}

func TestPendingRatioAppliedAtBoundary(t *testing.T) {
	r := newResampler(t, 2)
	first := processBlock(t, r, ramp(0, 8))
	if len(first) != 15 {
		t.Fatalf("first block outputs = %d, want 15", len(first))
	}
	if err := r.SetRatio(1.5); err != nil {
		t.Fatalf("SetRatio(1.5) failed: %v", err)
	}
	before := r.Stats()
	if before.Ratio != 2 || before.PendingRatio != 1.5 {
		t.Fatalf("stats before boundary = %+v, want ratio 2 pending 1.5", before)
	}
	second := processBlock(t, r, ramp(8, 8))
	if len(second) != 12 {
		t.Fatalf("second block outputs = %d, want 12 under new ratio", len(second))
	}
	after := r.Stats()
	if after.Ratio != 1.5 || after.PendingRatio != 0 {
		t.Fatalf("stats after second block = %+v, want ratio 1.5 applied", after)
	}
}

func TestPhaseCarriedAndBounded(t *testing.T) {
	r := newResampler(t, 1.3)
	for block := 1; block <= 5; block++ {
		start := (block - 1) * 8
		out := processBlock(t, r, ramp(start, 8))
		if len(out) == 0 {
			t.Fatalf("block %d produced no samples", block)
		}
		phase := r.Phase()
		if phase < 0 || phase >= 1/1.3+1e-9 {
			t.Fatalf("block %d phase = %v, want within one input sample", block, phase)
		}
	}
	if r.BlockIndex() != 5 {
		t.Fatalf("block index = %d, want 5", r.BlockIndex())
	}
}

func TestCountsAcrossRatios(t *testing.T) {
	cases := []struct {
		ratio      float64
		firstCount int
		nextCount  int
	}{
		{ratio: 1.25, firstCount: 9, nextCount: 10},
		{ratio: 2.5, firstCount: 18, nextCount: 20},
		{ratio: 0.5, firstCount: 4, nextCount: 4},
	}
	for _, c := range cases {
		r := newResampler(t, c.ratio)
		if got := len(processBlock(t, r, ramp(0, 8))); got != c.firstCount {
			t.Fatalf("ratio %v first block = %d, want %d", c.ratio, got, c.firstCount)
		}
		if got := len(processBlock(t, r, ramp(8, 8))); got != c.nextCount {
			t.Fatalf("ratio %v second block = %d, want %d", c.ratio, got, c.nextCount)
		}
	}
}

func TestBlockIndexMonotonic(t *testing.T) {
	r := newResampler(t, 2)
	if r.BlockIndex() != 0 {
		t.Fatalf("fresh block index = %d, want 0", r.BlockIndex())
	}
	for want := 1; want <= 3; want++ {
		processBlock(t, r, ramp((want-1)*8, 8))
		if got := r.BlockIndex(); got != want {
			t.Fatalf("block index = %d, want %d", got, want)
		}
	}
}

func TestFlushResidual(t *testing.T) {
	r := newResampler(t, 2)
	processBlock(t, r, ramp(0, 8))
	if got := r.Residual(); got != 1 {
		t.Fatalf("residual = %d, want 1", got)
	}
	tail, err := r.Flush()
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if len(tail) != 1 || tail[0] != 7 {
		t.Fatalf("flush tail = %v, want [7]", tail)
	}
	if got := r.Residual(); got != 0 {
		t.Fatalf("residual after flush = %d, want 0", got)
	}
	if _, err := r.ProcessBlock(ramp(8, 8)); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("process after flush error = %v, want ErrStreamClosed", err)
	}
	if _, err := r.Flush(); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("second flush error = %v, want ErrStreamClosed", err)
	}
	if !r.Stats().Closed {
		t.Fatalf("stats closed = false, want true")
	}
}

func TestFlushOnFreshStream(t *testing.T) {
	r := newResampler(t, 2)
	if got := r.Residual(); got != 0 {
		t.Fatalf("fresh residual = %d, want 0", got)
	}
	tail, err := r.Flush()
	if err != nil {
		t.Fatalf("fresh Flush failed: %v", err)
	}
	if len(tail) != 0 {
		t.Fatalf("fresh flush tail = %v, want empty", tail)
	}
	if _, err := r.Flush(); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("second fresh flush error = %v, want ErrStreamClosed", err)
	}
}

func TestSnapshotRestoreContinues(t *testing.T) {
	r := newResampler(t, 2)
	processBlock(t, r, ramp(0, 8))
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newResampler(t, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != r.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), r.Stats())
	}
	want := processBlock(t, r, ramp(8, 8))
	got := processBlock(t, restored, ramp(8, 8))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restored continuation differs: got %v want %v", got, want)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	r := newResampler(t, 2)
	processBlock(t, r, ramp(0, 8))
	before := r.Stats()
	if err := r.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if r.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", r.Stats(), before)
	}
	out := processBlock(t, r, ramp(8, 8))
	if len(out) != 16 {
		t.Fatalf("continuation after bad restore = %d outputs, want 16", len(out))
	}
}

func TestTotalsCounted(t *testing.T) {
	r := newResampler(t, 2)
	first := processBlock(t, r, ramp(0, 8))
	second := processBlock(t, r, ramp(8, 8))
	stats := r.Stats()
	if stats.TotalInput != 16 || stats.TotalOutput != len(first)+len(second) {
		t.Fatalf("stats = %+v, want 16 inputs and %d outputs", stats, len(first)+len(second))
	}
	if stats.TotalOutput != 31 || stats.BlockIndex != 2 {
		t.Fatalf("stats = %+v, want 31 outputs over 2 blocks", stats)
	}
}
