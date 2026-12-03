package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch57-go-game-render-11"
)

func newSplitter() *impl.ShadowCascadeSplitter {
	return impl.NewShadowCascadeSplitter(impl.CascadeConfig{
		Ratios:      []float64{0.2, 0.5, 1.0},
		MaxDistance: 100,
		Resolution:  200,
		Budget:      4,
	})
}

func approx(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func beginFrame(t *testing.T, s *impl.ShadowCascadeSplitter, frame uint64) {
	t.Helper()
	if err := s.BeginFrame(frame); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
}

func requireSplit(t *testing.T, s *impl.ShadowCascadeSplitter) []impl.CascadeRange {
	t.Helper()
	ranges, err := s.Split()
	if err != nil {
		t.Fatalf("Split failed: %v", err)
	}
	return ranges
}

func selectCascade(t *testing.T, s *impl.ShadowCascadeSplitter, receiverID string, depth float64) impl.Selection {
	t.Helper()
	selection, err := s.SelectCascade(receiverID, depth)
	if err != nil {
		t.Fatalf("SelectCascade(%q, %v) failed: %v", receiverID, depth, err)
	}
	return selection
}

func TestConfigureValidation(t *testing.T) {
	s := newSplitter()
	if err := s.Configure(nil, 100, 200); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("empty ratios error = %v, want ErrInvalidConfig", err)
	}
	if err := s.Configure([]float64{0.5, 0.5, 1}, 100, 200); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("non increasing ratios error = %v, want ErrInvalidConfig", err)
	}
	if err := s.Configure([]float64{0.2, 0.5, 0.9}, 100, 200); !errors.Is(err, impl.ErrRatioCoverage) {
		t.Fatalf("partial coverage error = %v, want ErrRatioCoverage", err)
	}
	if err := s.Configure([]float64{0.2, 0.5, 1.2}, 100, 200); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("ratio above one error = %v, want ErrInvalidConfig", err)
	}
	if err := s.Configure([]float64{0, 0.5, 1}, 100, 200); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero ratio error = %v, want ErrInvalidConfig", err)
	}
	if err := s.Configure([]float64{0.5, 1}, 0, 200); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero distance error = %v, want ErrInvalidConfig", err)
	}
	if err := s.Configure([]float64{0.5, 1}, 100, 0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero resolution error = %v, want ErrInvalidConfig", err)
	}
	if err := s.Configure([]float64{0.25, 0.5, 1}, 100, 200); err != nil {
		t.Fatalf("valid Configure failed: %v", err)
	}
}

func TestConfigureBudgetLimit(t *testing.T) {
	s := impl.NewShadowCascadeSplitter(impl.CascadeConfig{
		Ratios:      []float64{0.5, 1},
		MaxDistance: 100,
		Resolution:  200,
		Budget:      2,
	})
	if err := s.Configure([]float64{0.2, 0.5, 1}, 100, 200); !errors.Is(err, impl.ErrCascadeBudget) {
		t.Fatalf("over budget error = %v, want ErrCascadeBudget", err)
	}
	if err := s.SetBudget(0); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("zero budget error = %v, want ErrInvalidBudget", err)
	}
	full := newSplitter()
	if err := full.SetBudget(2); !errors.Is(err, impl.ErrCascadeBudget) {
		t.Fatalf("budget below cascade count error = %v, want ErrCascadeBudget", err)
	}
	if err := full.SetBudget(5); err != nil {
		t.Fatalf("SetBudget(5) failed: %v", err)
	}
	if full.Budget() != 5 {
		t.Fatalf("Budget() = %d, want 5", full.Budget())
	}
}

func TestSplitRangesAndTexel(t *testing.T) {
	s := newSplitter()
	beginFrame(t, s, 1)
	ranges := requireSplit(t, s)
	if len(ranges) != 3 {
		t.Fatalf("ranges = %d, want 3", len(ranges))
	}
	wantNear := []float64{0, 20, 50}
	wantFar := []float64{20, 50, 100}
	wantTexel := []float64{0.1, 0.15, 0.25}
	for i, r := range ranges {
		if r.Index != i || !approx(r.Near, wantNear[i]) || !approx(r.Far, wantFar[i]) || !approx(r.Texel, wantTexel[i]) {
			t.Fatalf("range %d = %+v, want near %v far %v texel %v", i, r, wantNear[i], wantFar[i], wantTexel[i])
		}
	}
	if !approx(ranges[len(ranges)-1].Far, 100) {
		t.Fatalf("last far = %v, want max distance 100", ranges[len(ranges)-1].Far)
	}
	texel, err := s.TexelSize(1)
	if err != nil || !approx(texel, 0.15) {
		t.Fatalf("TexelSize(1) = %v, %v; want 0.15", texel, err)
	}
	if _, err := s.TexelSize(3); !errors.Is(err, impl.ErrInvalidCascade) {
		t.Fatalf("out of range cascade error = %v, want ErrInvalidCascade", err)
	}
	if _, err := s.TexelSize(-1); !errors.Is(err, impl.ErrInvalidCascade) {
		t.Fatalf("negative cascade error = %v, want ErrInvalidCascade", err)
	}
}

func TestFrameFreezesConfig(t *testing.T) {
	s := newSplitter()
	beginFrame(t, s, 1)
	first := requireSplit(t, s)
	if err := s.Configure([]float64{0.25, 0.5, 1}, 100, 200); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	sameFrame := requireSplit(t, s)
	if !reflect.DeepEqual(first, sameFrame) {
		t.Fatalf("split changed inside frame: %+v vs %+v", first, sameFrame)
	}
	if ratios := s.Config().Ratios; len(ratios) != 3 || !approx(ratios[0], 0.25) {
		t.Fatalf("active config ratios = %v, want new 0.25 first", ratios)
	}
	beginFrame(t, s, 2)
	next := requireSplit(t, s)
	if !approx(next[0].Far, 25) || !approx(next[1].Far, 50) || !approx(next[2].Far, 100) {
		t.Fatalf("next frame fars = %v %v %v, want 25 50 100", next[0].Far, next[1].Far, next[2].Far)
	}
}

func TestFrameOrder(t *testing.T) {
	s := newSplitter()
	if _, err := s.Split(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("split before frame error = %v, want ErrNoFrame", err)
	}
	if err := s.BeginFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("frame zero error = %v, want ErrFrameOrder", err)
	}
	beginFrame(t, s, 1)
	if err := s.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("duplicate frame error = %v, want ErrFrameOrder", err)
	}
	if err := s.BeginFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward frame error = %v, want ErrFrameOrder", err)
	}
}

func TestSelectCascadeByDepth(t *testing.T) {
	s := newSplitter()
	beginFrame(t, s, 1)
	cases := []struct {
		receiver string
		depth    float64
		want     int
	}{
		{"r-near", 5, 0},
		{"r-mid", 30, 1},
		{"r-far", 80, 2},
	}
	for _, tc := range cases {
		selection := selectCascade(t, s, tc.receiver, tc.depth)
		if selection.Cascade != tc.want || selection.Frame != 1 || selection.Stable || selection.Attenuated {
			t.Fatalf("selection for %q at %v = %+v, want cascade %d", tc.receiver, tc.depth, selection, tc.want)
		}
		if !approx(selection.Depth, tc.depth) {
			t.Fatalf("selection depth = %v, want %v", selection.Depth, tc.depth)
		}
	}
}

func TestSelectKeepsCascadeInsideBoundaryBand(t *testing.T) {
	s := newSplitter()
	beginFrame(t, s, 1)
	if got := selectCascade(t, s, "r-lower", 19.0); got.Cascade != 0 {
		t.Fatalf("frame 1 lower selection = %+v, want cascade 0", got)
	}
	if got := selectCascade(t, s, "r-upper", 20.05); got.Cascade != 1 {
		t.Fatalf("frame 1 upper selection = %+v, want cascade 1", got)
	}
	beginFrame(t, s, 2)
	keptLower := selectCascade(t, s, "r-lower", 20.05)
	if keptLower.Cascade != 0 || !keptLower.Stable || keptLower.Attenuated {
		t.Fatalf("band selection from 0 = %+v, want stable cascade 0", keptLower)
	}
	keptUpper := selectCascade(t, s, "r-upper", 19.95)
	if keptUpper.Cascade != 1 || !keptUpper.Stable {
		t.Fatalf("band selection from 1 = %+v, want stable cascade 1", keptUpper)
	}
}

func TestSelectLeavesBandOutsideWidth(t *testing.T) {
	s := newSplitter()
	beginFrame(t, s, 1)
	selectCascade(t, s, "r-lower", 19.9)
	selectCascade(t, s, "r-upper", 20.05)
	beginFrame(t, s, 2)
	crossed := selectCascade(t, s, "r-lower", 20.5)
	if crossed.Cascade != 1 || crossed.Stable {
		t.Fatalf("outside band selection = %+v, want fresh cascade 1", crossed)
	}
	returned := selectCascade(t, s, "r-upper", 19.5)
	if returned.Cascade != 0 || returned.Stable {
		t.Fatalf("outside band return = %+v, want fresh cascade 0", returned)
	}
}

func TestSnapOriginAlignedToTexel(t *testing.T) {
	s := newSplitter()
	beginFrame(t, s, 1)
	first, err := s.SnapOrigin(0, impl.Vec2{X: 10.03, Y: 20.02})
	if err != nil {
		t.Fatalf("SnapOrigin failed: %v", err)
	}
	second, err := s.SnapOrigin(0, impl.Vec2{X: 10.04, Y: 20.01})
	if err != nil {
		t.Fatalf("second SnapOrigin failed: %v", err)
	}
	if !approx(first.X, 10) || !approx(first.Y, 20) {
		t.Fatalf("snapped origin = %+v, want 10 20", first)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("nearby camera positions snapped differently: %+v vs %+v", first, second)
	}
	if math.Abs(first.X/0.1-math.Round(first.X/0.1)) > 1e-9 || math.Abs(first.Y/0.1-math.Round(first.Y/0.1)) > 1e-9 {
		t.Fatalf("snapped origin %+v is not on the 0.1 texel grid", first)
	}
}

func TestSnapOriginValidation(t *testing.T) {
	s := newSplitter()
	if _, err := s.SnapOrigin(0, impl.Vec2{}); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("snap before frame error = %v, want ErrNoFrame", err)
	}
	beginFrame(t, s, 1)
	if _, err := s.SnapOrigin(-1, impl.Vec2{}); !errors.Is(err, impl.ErrInvalidCascade) {
		t.Fatalf("negative cascade error = %v, want ErrInvalidCascade", err)
	}
	if _, err := s.SnapOrigin(3, impl.Vec2{}); !errors.Is(err, impl.ErrInvalidCascade) {
		t.Fatalf("out of range cascade error = %v, want ErrInvalidCascade", err)
	}
	if _, err := s.SnapOrigin(0, impl.Vec2{X: math.Inf(1), Y: 0}); !errors.Is(err, impl.ErrInvalidOrigin) {
		t.Fatalf("infinite origin error = %v, want ErrInvalidOrigin", err)
	}
}

func TestPublishCascadeTable(t *testing.T) {
	s := newSplitter()
	if _, err := s.Publish(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("publish before frame error = %v, want ErrNoFrame", err)
	}
	beginFrame(t, s, 1)
	table, err := s.Publish()
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if table.Frame != 1 || table.ConfigVersion != 1 || len(table.Ranges) != 3 {
		t.Fatalf("table = %+v, want frame 1 version 1 with 3 ranges", table)
	}
	ranges := requireSplit(t, s)
	if !reflect.DeepEqual(table.Ranges, ranges) {
		t.Fatalf("published ranges = %+v, want %+v", table.Ranges, ranges)
	}
	again, err := s.Publish()
	if err != nil || !reflect.DeepEqual(again, table) {
		t.Fatalf("second Publish = %+v, %v; want unchanged", again, err)
	}
	if err := s.Configure([]float64{0.25, 0.5, 1}, 100, 200); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	still, err := s.Publish()
	if err != nil || still.ConfigVersion != 1 || !approx(still.Ranges[0].Far, 20) {
		t.Fatalf("publish inside frame = %+v, %v; want old version 1", still, err)
	}
	beginFrame(t, s, 2)
	updated, err := s.Publish()
	if err != nil || updated.ConfigVersion != 2 || !approx(updated.Ranges[0].Far, 25) {
		t.Fatalf("publish next frame = %+v, %v; want version 2 far 25", updated, err)
	}
}

func TestExplainKeptPreviousSelection(t *testing.T) {
	s := newSplitter()
	beginFrame(t, s, 1)
	selectCascade(t, s, "r-1", 19.9)
	beginFrame(t, s, 2)
	selection := selectCascade(t, s, "r-1", 20.05)
	if selection.Cascade != 0 || !selection.Stable {
		t.Fatalf("selection = %+v, want stable cascade 0", selection)
	}
	explanation, ok := s.Explain("r-1")
	if !ok {
		t.Fatalf("Explain(r-1) not found")
	}
	if explanation.Cascade != 0 || !explanation.KeptPrevious || !explanation.WithinBand || explanation.Attenuated {
		t.Fatalf("explanation = %+v, want kept previous inside band", explanation)
	}
	if !approx(explanation.Boundary, 20) || !approx(explanation.HalfWidth, 0.15) {
		t.Fatalf("explanation band = %+v, want boundary 20 half width 0.15", explanation)
	}
	if _, ok := s.Explain("r-missing"); ok {
		t.Fatalf("Explain(r-missing) found")
	}
}

func TestSelectValidation(t *testing.T) {
	s := newSplitter()
	if _, err := s.SelectCascade("r-1", 5); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("select before frame error = %v, want ErrNoFrame", err)
	}
	beginFrame(t, s, 1)
	if _, err := s.SelectCascade("  ", 5); !errors.Is(err, impl.ErrInvalidReceiver) {
		t.Fatalf("blank receiver error = %v, want ErrInvalidReceiver", err)
	}
	if _, err := s.SelectCascade("r-1", -1); !errors.Is(err, impl.ErrInvalidDepth) {
		t.Fatalf("negative depth error = %v, want ErrInvalidDepth", err)
	}
	if _, err := s.SelectCascade("r-1", math.Inf(1)); !errors.Is(err, impl.ErrInvalidDepth) {
		t.Fatalf("infinite depth error = %v, want ErrInvalidDepth", err)
	}
}

func TestSnapshotRestoreKeepsFrameState(t *testing.T) {
	s := newSplitter()
	beginFrame(t, s, 1)
	selectCascade(t, s, "r-1", 19.0)
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSplitter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	original := s.Config()
	saved := restored.Config()
	if !reflect.DeepEqual(original.Ratios, saved.Ratios) || !approx(saved.MaxDistance, original.MaxDistance) || saved.Resolution != original.Resolution {
		t.Fatalf("restored config = %+v, want %+v", saved, original)
	}
	if ranges := requireSplit(t, restored); len(ranges) != 3 || !approx(ranges[0].Far, 20) {
		t.Fatalf("restored split = %+v, want original ranges", ranges)
	}
	beginFrame(t, restored, 2)
	kept := selectCascade(t, restored, "r-1", 20.05)
	if kept.Cascade != 0 || !kept.Stable {
		t.Fatalf("restored selection = %+v, want stable cascade 0", kept)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if ranges := requireSplit(t, restored); len(ranges) != 3 {
		t.Fatalf("state after bad restore = %+v, want intact frame", ranges)
	}
}

func TestSetBudgetAllowsMoreCascades(t *testing.T) {
	s := impl.NewShadowCascadeSplitter(impl.CascadeConfig{
		Ratios:      []float64{0.5, 1},
		MaxDistance: 100,
		Resolution:  200,
		Budget:      2,
	})
	beginFrame(t, s, 1)
	if ranges := requireSplit(t, s); len(ranges) != 2 {
		t.Fatalf("initial ranges = %d, want 2", len(ranges))
	}
	if err := s.SetBudget(4); err != nil {
		t.Fatalf("SetBudget(4) failed: %v", err)
	}
	if err := s.Configure([]float64{0.25, 0.5, 0.75, 1}, 100, 200); err != nil {
		t.Fatalf("Configure four cascades failed: %v", err)
	}
	beginFrame(t, s, 2)
	ranges := requireSplit(t, s)
	if len(ranges) != 4 {
		t.Fatalf("ranges after budget raise = %d, want 4", len(ranges))
	}
	if !approx(ranges[3].Far, 100) {
		t.Fatalf("last far = %v, want 100", ranges[3].Far)
	}
}
