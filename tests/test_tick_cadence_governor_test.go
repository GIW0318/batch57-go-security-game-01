package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-05"
)

func newGovernor(t *testing.T, cfg impl.CadenceConfig) *impl.TickCadenceGovernor {
	t.Helper()
	g := impl.NewTickCadenceGovernor(cfg)
	if got := g.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	return g
}

func beginFrame(t *testing.T, g *impl.TickCadenceGovernor, frame uint64, budget int) impl.FrameResult {
	t.Helper()
	result, err := g.BeginFrame(frame, budget)
	if err != nil {
		t.Fatalf("BeginFrame(%d, %d) failed: %v", frame, budget, err)
	}
	return result
}

func runTicks(t *testing.T, g *impl.TickCadenceGovernor) impl.FrameResult {
	t.Helper()
	result, err := g.RunTicks()
	if err != nil {
		t.Fatalf("RunTicks failed: %v", err)
	}
	return result
}

func presentFrame(t *testing.T, g *impl.TickCadenceGovernor) impl.FrameResult {
	t.Helper()
	result, err := g.Present()
	if err != nil {
		t.Fatalf("Present failed: %v", err)
	}
	return result
}

func TestInvalidConfigRejected(t *testing.T) {
	configs := []impl.CadenceConfig{
		{TickLength: 0, PresentEvery: 4, CatchUpCap: 8},
		{TickLength: 2, PresentEvery: 0, CatchUpCap: 8},
		{TickLength: 2, PresentEvery: 4, CatchUpCap: 0},
	}
	for _, cfg := range configs {
		g := impl.NewTickCadenceGovernor(cfg)
		if _, err := g.BeginFrame(1, 4); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("BeginFrame with config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestBeginFrameOrder(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 2, PresentEvery: 3, CatchUpCap: 8})
	if _, err := g.BeginFrame(2, 4); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("first BeginFrame(2) error = %v, want ErrFrameOrder", err)
	}
	first := beginFrame(t, g, 1, 4)
	if first.Frame != 1 || first.Accumulator != 4 || first.FrameTicks != 0 {
		t.Fatalf("BeginFrame(1, 4) = %+v, want frame 1 accumulator 4", first)
	}
	if _, err := g.BeginFrame(1, 4); !errors.Is(err, impl.ErrFrameOpen) {
		t.Fatalf("duplicate open BeginFrame(1) error = %v, want ErrFrameOpen", err)
	}
	if _, err := g.BeginFrame(2, 4); !errors.Is(err, impl.ErrFrameOpen) {
		t.Fatalf("BeginFrame(2) while frame 1 open error = %v, want ErrFrameOpen", err)
	}
	runTicks(t, g)
	presentFrame(t, g)
	if _, err := g.BeginFrame(3, 4); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("BeginFrame(3) after frame 1 error = %v, want ErrFrameOrder", err)
	}
}

func TestNegativeBudgetRejected(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 2, PresentEvery: 3, CatchUpCap: 8})
	if _, err := g.BeginFrame(1, -1); !errors.Is(err, impl.ErrBudgetRange) {
		t.Fatalf("negative frame budget error = %v, want ErrBudgetRange", err)
	}
	beginFrame(t, g, 1, 4)
	if err := g.AddBudget(-1); !errors.Is(err, impl.ErrBudgetRange) {
		t.Fatalf("negative extra budget error = %v, want ErrBudgetRange", err)
	}
	result := runTicks(t, g)
	if result.Ticks != 2 || result.Tick != 2 {
		t.Fatalf("RunTicks after rejected budget = %+v, want 2 ticks", result)
	}
}

func TestBasicTickConsumption(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 2, PresentEvery: 4, CatchUpCap: 8})
	beginFrame(t, g, 1, 5)
	result := runTicks(t, g)
	if result.Frame != 1 || result.Ticks != 2 || result.FrameTicks != 2 {
		t.Fatalf("RunTicks = %+v, want frame 1 two ticks", result)
	}
	if result.Tick != 2 || result.Accumulator != 1 || result.Debt != 0 {
		t.Fatalf("RunTicks counters = %+v, want tick 2 accumulator 1 debt 0", result)
	}
	if g.Tick() != 2 {
		t.Fatalf("Tick() = %d, want 2", g.Tick())
	}
}

func TestRunTicksWithoutRemainingBudget(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 2, PresentEvery: 4, CatchUpCap: 8})
	beginFrame(t, g, 1, 5)
	runTicks(t, g)
	again := runTicks(t, g)
	if again.Ticks != 0 || again.FrameTicks != 2 {
		t.Fatalf("second RunTicks = %+v, want zero new ticks and frame total 2", again)
	}
	if again.Tick != 2 || again.Accumulator != 1 {
		t.Fatalf("second RunTicks counters = %+v, want tick 2 accumulator 1", again)
	}
}

func TestAddBudgetAccumulates(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 2, PresentEvery: 4, CatchUpCap: 8})
	beginFrame(t, g, 1, 1)
	if err := g.AddBudget(2); err != nil {
		t.Fatalf("AddBudget(2) failed: %v", err)
	}
	result := runTicks(t, g)
	if result.Ticks != 1 || result.FrameTicks != 1 || result.Tick != 1 || result.Accumulator != 1 {
		t.Fatalf("RunTicks after AddBudget = %+v, want one tick accumulator 1", result)
	}
}

func TestPresentBeforeCadence(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 1, PresentEvery: 3, CatchUpCap: 8})
	beginFrame(t, g, 1, 2)
	runTicks(t, g)
	result := presentFrame(t, g)
	if result.Presented || result.PresentFrame != 0 {
		t.Fatalf("Present before cadence = %+v, want no presentation", result)
	}
	if result.FrameTicks != 2 || result.Tick != 2 {
		t.Fatalf("Present before cadence counters = %+v, want 2 ticks", result)
	}
	if g.PresentFrame() != 0 {
		t.Fatalf("PresentFrame() = %d, want 0", g.PresentFrame())
	}
}

func TestPresentAtCadence(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 1, PresentEvery: 4, CatchUpCap: 8})
	beginFrame(t, g, 1, 4)
	runTicks(t, g)
	first := presentFrame(t, g)
	if !first.Presented || first.PresentFrame != 1 {
		t.Fatalf("first Present = %+v, want presentation frame 1", first)
	}
	if first.Tick != 4 || first.FrameTicks != 4 {
		t.Fatalf("first Present counters = %+v, want tick 4", first)
	}

	beginFrame(t, g, 2, 3)
	runTicks(t, g)
	second := presentFrame(t, g)
	if second.Presented || second.PresentFrame != 1 || second.Tick != 7 {
		t.Fatalf("second Present = %+v, want no presentation at tick 7", second)
	}

	beginFrame(t, g, 3, 1)
	runTicks(t, g)
	third := presentFrame(t, g)
	if !third.Presented || third.PresentFrame != 2 || third.Tick != 8 {
		t.Fatalf("third Present = %+v, want presentation frame 2 at tick 8", third)
	}
}

func TestPresentMultiples(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 1, PresentEvery: 2, CatchUpCap: 8})
	beginFrame(t, g, 1, 5)
	runTicks(t, g)
	first := presentFrame(t, g)
	if !first.Presented || first.PresentFrame != 2 {
		t.Fatalf("five ticks with cadence two = %+v, want presentation frame 2", first)
	}
	beginFrame(t, g, 2, 1)
	runTicks(t, g)
	second := presentFrame(t, g)
	if !second.Presented || second.PresentFrame != 3 {
		t.Fatalf("sixth tick = %+v, want presentation frame 3", second)
	}
}

func TestOperationsWithoutOpenFrame(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 2, PresentEvery: 3, CatchUpCap: 8})
	if _, err := g.RunTicks(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("RunTicks without frame error = %v, want ErrNoFrame", err)
	}
	if _, err := g.Present(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("Present without frame error = %v, want ErrNoFrame", err)
	}
	if err := g.AddBudget(1); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("AddBudget without frame error = %v, want ErrNoFrame", err)
	}
}

func TestSetCatchUpCapValidation(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 2, PresentEvery: 3, CatchUpCap: 8})
	if err := g.SetCatchUpCap(0); !errors.Is(err, impl.ErrCatchUpRange) {
		t.Fatalf("SetCatchUpCap(0) error = %v, want ErrCatchUpRange", err)
	}
	if err := g.SetCatchUpCap(-2); !errors.Is(err, impl.ErrCatchUpRange) {
		t.Fatalf("SetCatchUpCap(-2) error = %v, want ErrCatchUpRange", err)
	}
	if err := g.SetCatchUpCap(6); err != nil {
		t.Fatalf("SetCatchUpCap(6) failed: %v", err)
	}
	if got := g.Config().CatchUpCap; got != 6 {
		t.Fatalf("Config().CatchUpCap = %d, want 6", got)
	}
}

func TestStatsAggregates(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 2, PresentEvery: 3, CatchUpCap: 8})
	beginFrame(t, g, 1, 7)
	runTicks(t, g)
	presentFrame(t, g)
	beginFrame(t, g, 2, 2)
	runTicks(t, g)
	presentFrame(t, g)

	stats := g.Stats()
	if stats.Frames != 2 || stats.Ticks != 4 || stats.PresentFrames != 1 {
		t.Fatalf("Stats() = %+v, want 2 frames 4 ticks 1 presentation", stats)
	}
	if stats.Debt != 0 || stats.Accumulator != 1 || stats.CatchUpCap != 8 {
		t.Fatalf("Stats() counters = %+v, want debt 0 accumulator 1 cap 8", stats)
	}
	if stats.Frame != 2 || stats.Open {
		t.Fatalf("Stats() frame = %d open %v, want settled frame 2", stats.Frame, stats.Open)
	}
}

func TestSnapshotRestoreMidFrame(t *testing.T) {
	cfg := impl.CadenceConfig{TickLength: 2, PresentEvery: 3, CatchUpCap: 8}
	control := newGovernor(t, cfg)
	target := newGovernor(t, cfg)

	beginFrame(t, control, 1, 5)
	runTicks(t, control)
	if err := control.AddBudget(2); err != nil {
		t.Fatalf("control AddBudget failed: %v", err)
	}
	runTicks(t, control)

	beginFrame(t, target, 1, 5)
	runTicks(t, target)
	if err := target.AddBudget(2); err != nil {
		t.Fatalf("target AddBudget failed: %v", err)
	}
	runTicks(t, target)
	data, err := target.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGovernor(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Tick() != 3 || restored.Stats().Accumulator != 1 {
		t.Fatalf("restored mid-frame state tick %d accumulator %d, want 3 and 1", restored.Tick(), restored.Stats().Accumulator)
	}

	want := presentFrame(t, control)
	got := presentFrame(t, restored)
	if want.FrameTicks != got.FrameTicks || want.Tick != got.Tick || want.PresentFrame != got.PresentFrame ||
		want.Presented != got.Presented || want.Accumulator != got.Accumulator {
		t.Fatalf("present after restore = %+v, want %+v", got, want)
	}

	beginFrame(t, control, 2, 2)
	runTicks(t, control)
	beginFrame(t, restored, 2, 2)
	runTicks(t, restored)
	want = presentFrame(t, control)
	got = presentFrame(t, restored)
	if want.Tick != got.Tick || want.PresentFrame != got.PresentFrame || want.Presented != got.Presented {
		t.Fatalf("second frame after restore = %+v, want %+v", got, want)
	}
}

func TestDuplicateFrameReturnsSettledResult(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 2, PresentEvery: 3, CatchUpCap: 8})
	beginFrame(t, g, 1, 6)
	runTicks(t, g)
	presentFrame(t, g)

	duplicate := beginFrame(t, g, 1, 6)
	if !duplicate.Stale || duplicate.FrameTicks != 3 || duplicate.Tick != 3 || duplicate.PresentFrame != 1 {
		t.Fatalf("duplicate BeginFrame(1) = %+v, want settled frame ticks 3 tick 3 presentation 1", duplicate)
	}
	again := runTicks(t, g)
	if again.Ticks != 0 || g.Tick() != 3 {
		t.Fatalf("RunTicks on settled frame = %+v tick %d, want no new ticks", again, g.Tick())
	}
	settled := presentFrame(t, g)
	if settled.PresentFrame != 1 || settled.Tick != 3 {
		t.Fatalf("Present on settled frame = %+v, want unchanged", settled)
	}
	beginFrame(t, g, 2, 2)
}

func TestConcurrentBudgetAdds(t *testing.T) {
	g := newGovernor(t, impl.CadenceConfig{TickLength: 2, PresentEvery: 4, CatchUpCap: 32})
	beginFrame(t, g, 1, 1)

	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- g.AddBudget(2)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent AddBudget failed: %v", err)
		}
	}
	result := runTicks(t, g)
	if result.Ticks != 10 || result.Tick != 10 {
		t.Fatalf("RunTicks after concurrent budget = %+v, want 10 ticks", result)
	}
	if stats := g.Stats(); stats.Accumulator != 1 || stats.Debt != 0 {
		t.Fatalf("Stats() after concurrent budget = %+v, want accumulator 1 debt 0", stats)
	}
}
