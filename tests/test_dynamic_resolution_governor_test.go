package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-15"
)

func governorConfig(over, spare, cooldown int) impl.GovernorConfig {
	return impl.GovernorConfig{
		Budget:         100,
		OverFrames:     over,
		SpareFrames:    spare,
		CooldownFrames: cooldown,
		MaxSteps:       4,
		MinScale:       0.25,
		MaxScale:       1.0,
	}
}

func newGovernor(t *testing.T, over, spare, cooldown int) *impl.DynamicResolutionGovernor {
	t.Helper()
	g := impl.NewDynamicResolutionGovernor(governorConfig(over, spare, cooldown))
	if err := g.SetSteps([]float64{0.5, 0.75, 1.0}); err != nil {
		t.Fatalf("SetSteps failed: %v", err)
	}
	return g
}

func beginFrame(t *testing.T, g *impl.DynamicResolutionGovernor) int64 {
	t.Helper()
	frame, err := g.BeginFrame()
	if err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	return frame
}

func recordCost(t *testing.T, g *impl.DynamicResolutionGovernor, cost int64) {
	t.Helper()
	if err := g.RecordCost(cost); err != nil {
		t.Fatalf("RecordCost(%d) failed: %v", cost, err)
	}
}

func decide(t *testing.T, g *impl.DynamicResolutionGovernor) impl.StepDecision {
	t.Helper()
	decision, err := g.Decide()
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}
	return decision
}

func applySetting(t *testing.T, g *impl.DynamicResolutionGovernor) impl.ResolutionSetting {
	t.Helper()
	setting, err := g.Apply()
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	return setting
}

func TestSetStepsValidation(t *testing.T) {
	g := newGovernor(t, 3, 3, 2)
	cases := []struct {
		scales []float64
		want   error
	}{
		{nil, impl.ErrInvalidStep},
		{[]float64{}, impl.ErrInvalidStep},
		{[]float64{0}, impl.ErrInvalidStep},
		{[]float64{1.0, 0.5}, impl.ErrInvalidStep},
		{[]float64{0.5, 0.5}, impl.ErrInvalidStep},
		{[]float64{1.1}, impl.ErrInvalidStep},
		{[]float64{0.2}, impl.ErrInvalidLimit},
		{[]float64{0.25, 0.5, 0.75, 0.9, 1.0}, impl.ErrStepLimit},
	}
	for i, c := range cases {
		if err := g.SetSteps(c.scales); !errors.Is(err, c.want) {
			t.Fatalf("case %d SetSteps(%v) error = %v, want %v", i, c.scales, err, c.want)
		}
	}
	if got := g.Current(); got.Scale != 1.0 || got.StepIndex != 2 {
		t.Fatalf("current after failed steps = %+v, want original 1.0", got)
	}
	if err := g.SetSteps([]float64{0.25, 0.5, 0.75}); err != nil {
		t.Fatalf("valid SetSteps failed: %v", err)
	}
	if got := g.Current(); got.Scale != 0.75 || got.StepIndex != 2 || got.Frame != 0 {
		t.Fatalf("current after valid steps = %+v, want 0.75 at index 2", got)
	}
}

func TestSetLimitsConflict(t *testing.T) {
	g := newGovernor(t, 3, 3, 2)
	if err := g.SetLimits(0, 1.0); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("zero min error = %v, want ErrInvalidLimit", err)
	}
	if err := g.SetLimits(0.5, 0.25); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("inverted limits error = %v, want ErrInvalidLimit", err)
	}
	if err := g.SetLimits(0.5, 1.1); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("oversized max error = %v, want ErrInvalidLimit", err)
	}
	if err := g.SetLimits(0.6, 1.0); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("limits excluding a step error = %v, want ErrInvalidLimit", err)
	}
	if got := g.Current(); got.Scale != 1.0 {
		t.Fatalf("current after rejected limits = %+v, want 1.0", got)
	}
	if err := g.SetLimits(0.5, 1.0); err != nil {
		t.Fatalf("valid SetLimits failed: %v", err)
	}
}

func TestBudgetAndHysteresisValidation(t *testing.T) {
	g := newGovernor(t, 3, 3, 2)
	if err := g.SetBudget(0); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("zero budget error = %v, want ErrInvalidBudget", err)
	}
	if err := g.SetBudget(-10); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("negative budget error = %v, want ErrInvalidBudget", err)
	}
	if err := g.SetBudget(120); err != nil {
		t.Fatalf("valid SetBudget failed: %v", err)
	}
	if err := g.SetHysteresis(0, 3, 2); !errors.Is(err, impl.ErrInvalidHysteresis) {
		t.Fatalf("zero over frames error = %v, want ErrInvalidHysteresis", err)
	}
	if err := g.SetHysteresis(3, 0, 2); !errors.Is(err, impl.ErrInvalidHysteresis) {
		t.Fatalf("zero spare frames error = %v, want ErrInvalidHysteresis", err)
	}
	if err := g.SetHysteresis(3, 3, 0); !errors.Is(err, impl.ErrInvalidHysteresis) {
		t.Fatalf("zero cooldown error = %v, want ErrInvalidHysteresis", err)
	}
	if err := g.SetHysteresis(4, 4, 3); err != nil {
		t.Fatalf("valid SetHysteresis failed: %v", err)
	}
	if got := g.Stats().Budget; got != 120 {
		t.Fatalf("budget after SetBudget = %d, want 120", got)
	}
}

func TestBeginFrameAndRecordCostRules(t *testing.T) {
	g := newGovernor(t, 3, 3, 2)
	if _, err := g.Decide(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("Decide before frame error = %v, want ErrNoFrame", err)
	}
	if _, err := g.Apply(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("Apply before frame error = %v, want ErrNoFrame", err)
	}
	if err := g.RecordCost(10); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("RecordCost before frame error = %v, want ErrNoFrame", err)
	}
	if frame := beginFrame(t, g); frame != 1 {
		t.Fatalf("first frame = %d, want 1", frame)
	}
	if _, err := g.BeginFrame(); !errors.Is(err, impl.ErrFrameNotSampled) {
		t.Fatalf("BeginFrame without sample error = %v, want ErrFrameNotSampled", err)
	}
	if got := g.Current().Frame; got != 1 {
		t.Fatalf("frame after rejected BeginFrame = %d, want 1", got)
	}
	if err := g.RecordCost(-1); !errors.Is(err, impl.ErrInvalidCost) {
		t.Fatalf("negative cost error = %v, want ErrInvalidCost", err)
	}
	recordCost(t, g, 50)
	if err := g.RecordCost(60); !errors.Is(err, impl.ErrAlreadySampled) {
		t.Fatalf("second cost error = %v, want ErrAlreadySampled", err)
	}
	if _, err := g.Apply(); !errors.Is(err, impl.ErrMidFrame) {
		t.Fatalf("Apply after sample error = %v, want ErrMidFrame", err)
	}
	if frame := beginFrame(t, g); frame != 2 {
		t.Fatalf("second frame = %d, want 2", frame)
	}
}

func TestSingleSpikeDoesNotDownshift(t *testing.T) {
	g := newGovernor(t, 3, 3, 2)
	beginFrame(t, g)
	recordCost(t, g, 150)
	beginFrame(t, g)
	recordCost(t, g, 90)
	beginFrame(t, g)
	recordCost(t, g, 150)
	beginFrame(t, g)

	decision := decide(t, g)
	if decision.Direction != impl.DirectionHold || decision.Reason != impl.ReasonStable {
		t.Fatalf("decision = %+v, want hold stable", decision)
	}
	if decision.OverRun != 1 || decision.SpareRun != 0 {
		t.Fatalf("counters = %+v, want one over and zero spare", decision)
	}
	if setting := applySetting(t, g); setting.Scale != 1.0 || setting.StepIndex != 2 {
		t.Fatalf("setting after single spike = %+v, want 1.0", setting)
	}
}

func TestDownshiftAfterConsecutiveOverFrames(t *testing.T) {
	g := newGovernor(t, 3, 3, 2)
	for i := 0; i < 3; i++ {
		beginFrame(t, g)
		recordCost(t, g, 150)
	}
	beginFrame(t, g)

	decision := decide(t, g)
	if decision.Direction != impl.DirectionDown || decision.ProposedScale != 0.75 {
		t.Fatalf("decision = %+v, want down to 0.75", decision)
	}
	if decision.OverRun != 3 || decision.CurrentScale != 1.0 {
		t.Fatalf("decision counters = %+v, want 3 over frames from 1.0", decision)
	}
	setting := applySetting(t, g)
	if setting.Scale != 0.75 || setting.StepIndex != 1 || !setting.Applied {
		t.Fatalf("applied setting = %+v, want 0.75 at index 1", setting)
	}
	stats := g.Stats()
	if stats.Frames != 4 || stats.Samples != 3 || stats.Downshifts != 1 {
		t.Fatalf("stats = %+v, want 4 frames 3 samples 1 downshift", stats)
	}
}

func TestApplyTwiceSameFrameRejected(t *testing.T) {
	g := newGovernor(t, 3, 3, 2)
	for i := 0; i < 3; i++ {
		beginFrame(t, g)
		recordCost(t, g, 150)
	}
	beginFrame(t, g)
	applySetting(t, g)
	if _, err := g.Apply(); !errors.Is(err, impl.ErrMidFrame) {
		t.Fatalf("second Apply error = %v, want ErrMidFrame", err)
	}
	recordCost(t, g, 50)
	beginFrame(t, g)
	applySetting(t, g)
	if _, err := g.Apply(); !errors.Is(err, impl.ErrMidFrame) {
		t.Fatalf("second hold Apply error = %v, want ErrMidFrame", err)
	}
	if got := g.Current(); got.Scale != 0.75 || got.StepIndex != 1 {
		t.Fatalf("current after repeated apply = %+v, want 0.75", got)
	}
}

func TestCooldownBlocksUpshift(t *testing.T) {
	g := newGovernor(t, 2, 2, 4)
	beginFrame(t, g)
	recordCost(t, g, 150)
	beginFrame(t, g)
	recordCost(t, g, 150)
	beginFrame(t, g)
	if decision := decide(t, g); decision.Direction != impl.DirectionDown {
		t.Fatalf("decision = %+v, want down", decision)
	}
	applySetting(t, g)

	recordCost(t, g, 50)
	beginFrame(t, g)
	recordCost(t, g, 50)
	beginFrame(t, g)
	decision := decide(t, g)
	if decision.Direction != impl.DirectionHold || decision.Reason != impl.ReasonCooldown {
		t.Fatalf("decision during cooldown = %+v, want hold cooldown", decision)
	}
	if decision.SpareRun != 2 || decision.CooldownLeft != 2 {
		t.Fatalf("cooldown decision counters = %+v, want 2 spare and 2 cooldown", decision)
	}
	applySetting(t, g)

	recordCost(t, g, 50)
	beginFrame(t, g)
	recordCost(t, g, 50)
	beginFrame(t, g)
	final := decide(t, g)
	if final.Direction != impl.DirectionUp || final.ProposedScale != 1.0 {
		t.Fatalf("decision after cooldown = %+v, want up to 1.0", final)
	}
	if setting := applySetting(t, g); setting.Scale != 1.0 {
		t.Fatalf("setting after cooldown = %+v, want 1.0", setting)
	}
}

func TestUpshiftAfterCooldownAndSpareRun(t *testing.T) {
	g := newGovernor(t, 2, 2, 2)
	beginFrame(t, g)
	recordCost(t, g, 150)
	beginFrame(t, g)
	recordCost(t, g, 150)
	beginFrame(t, g)
	applySetting(t, g)

	recordCost(t, g, 50)
	beginFrame(t, g)
	if decision := decide(t, g); decision.Direction != impl.DirectionHold || decision.SpareRun != 1 {
		t.Fatalf("decision after one spare frame = %+v, want hold with one spare", decision)
	}
	recordCost(t, g, 50)
	beginFrame(t, g)
	decision := decide(t, g)
	if decision.Direction != impl.DirectionUp || decision.ProposedScale != 1.0 {
		t.Fatalf("decision after cooldown = %+v, want up", decision)
	}
	if setting := applySetting(t, g); setting.Scale != 1.0 || setting.StepIndex != 2 {
		t.Fatalf("applied upshift = %+v, want 1.0", setting)
	}
	if got := g.Stats().Upshifts; got != 1 {
		t.Fatalf("upshift count = %d, want 1", got)
	}
}

func TestConfigLockedAfterSampling(t *testing.T) {
	g := newGovernor(t, 3, 3, 2)
	beginFrame(t, g)
	recordCost(t, g, 50)

	if err := g.SetSteps([]float64{0.5}); !errors.Is(err, impl.ErrMidFrame) {
		t.Fatalf("SetSteps after sampling error = %v, want ErrMidFrame", err)
	}
	if err := g.SetLimits(0.5, 1.0); !errors.Is(err, impl.ErrMidFrame) {
		t.Fatalf("SetLimits after sampling error = %v, want ErrMidFrame", err)
	}
	if err := g.SetBudget(200); !errors.Is(err, impl.ErrMidFrame) {
		t.Fatalf("SetBudget after sampling error = %v, want ErrMidFrame", err)
	}
	if err := g.SetHysteresis(4, 4, 3); !errors.Is(err, impl.ErrMidFrame) {
		t.Fatalf("SetHysteresis after sampling error = %v, want ErrMidFrame", err)
	}
	if got := g.Current(); got.Scale != 1.0 {
		t.Fatalf("scale after rejected config = %+v, want 1.0", got)
	}

	beginFrame(t, g)
	if err := g.SetBudget(120); err != nil {
		t.Fatalf("SetBudget at frame boundary failed: %v", err)
	}
	if err := g.SetHysteresis(4, 4, 3); err != nil {
		t.Fatalf("SetHysteresis at frame boundary failed: %v", err)
	}
	recordCost(t, g, 10)
	if err := g.SetBudget(200); !errors.Is(err, impl.ErrMidFrame) {
		t.Fatalf("SetBudget after new sample error = %v, want ErrMidFrame", err)
	}
	if got := g.Stats().Budget; got != 120 {
		t.Fatalf("budget after rejected change = %d, want 120", got)
	}
}

func TestStatsCounters(t *testing.T) {
	g := newGovernor(t, 3, 3, 2)
	for i := 0; i < 3; i++ {
		beginFrame(t, g)
		recordCost(t, g, 150)
	}
	beginFrame(t, g)
	applySetting(t, g)

	stats := g.Stats()
	if stats.Frames != 4 || stats.Samples != 3 || stats.Downshifts != 1 || stats.Upshifts != 0 {
		t.Fatalf("stats = %+v, want 4 frames 3 samples 1 down 0 up", stats)
	}
	if stats.LastCost != 150 || stats.Budget != 100 || stats.CurrentScale != 0.75 {
		t.Fatalf("stats values = %+v, want last 150 budget 100 scale 0.75", stats)
	}
	if stats.FloorOverFrames != 0 {
		t.Fatalf("floor frames = %d, want 0", stats.FloorOverFrames)
	}
}

func TestCurrentReflectsFrameBoundary(t *testing.T) {
	g := newGovernor(t, 3, 3, 2)
	if got := g.Current(); got.Frame != 0 || got.Scale != 1.0 || got.StepIndex != 2 || got.Applied {
		t.Fatalf("initial current = %+v, want frame 0 scale 1.0", got)
	}
	beginFrame(t, g)
	if got := g.Current(); got.Frame != 1 || got.Applied {
		t.Fatalf("current after BeginFrame = %+v, want frame 1 not applied", got)
	}
	if setting := applySetting(t, g); setting.Frame != 1 || !setting.Applied {
		t.Fatalf("applied setting = %+v, want frame 1 applied", setting)
	}
	if got := g.Current(); !got.Applied || got.Scale != 1.0 {
		t.Fatalf("current after apply = %+v, want applied at 1.0", got)
	}
	recordCost(t, g, 50)
	if _, err := g.Apply(); !errors.Is(err, impl.ErrMidFrame) {
		t.Fatalf("Apply after sample error = %v, want ErrMidFrame", err)
	}
}

func TestConcurrentRecordCostSingleSample(t *testing.T) {
	g := newGovernor(t, 3, 3, 2)
	beginFrame(t, g)

	const workers = 8
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- g.RecordCost(50)
		}()
	}
	wg.Wait()
	close(errs)
	succeeded := 0
	for err := range errs {
		if err == nil {
			succeeded++
			continue
		}
		if !errors.Is(err, impl.ErrAlreadySampled) {
			t.Fatalf("concurrent RecordCost error = %v, want ErrAlreadySampled", err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("successful RecordCost calls = %d, want 1", succeeded)
	}
	if stats := g.Stats(); stats.Samples != 1 || stats.LastCost != 50 {
		t.Fatalf("stats after concurrent samples = %+v, want one sample of 50", stats)
	}
}

func TestSnapshotRestoreContinuesHysteresis(t *testing.T) {
	g := newGovernor(t, 2, 2, 3)
	beginFrame(t, g)
	recordCost(t, g, 150)
	beginFrame(t, g)
	recordCost(t, g, 150)
	beginFrame(t, g)
	applySetting(t, g)
	recordCost(t, g, 50)
	beginFrame(t, g)

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewDynamicResolutionGovernor(governorConfig(2, 2, 3))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Current(); got.Scale != 0.75 || got.Frame != 4 {
		t.Fatalf("restored current = %+v, want 0.75 at frame 4", got)
	}
	if stats := restored.Stats(); stats.Frames != 4 || stats.Samples != 3 || stats.Downshifts != 1 {
		t.Fatalf("restored stats = %+v, want 4 frames 3 samples 1 downshift", stats)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Current(); got.Scale != 0.75 {
		t.Fatalf("current after bad restore = %+v, want 0.75", got)
	}

	recordCost(t, restored, 50)
	beginFrame(t, restored)
	if decision := decide(t, restored); decision.Direction != impl.DirectionHold {
		t.Fatalf("decision after restore = %+v, want hold", decision)
	}
	recordCost(t, restored, 50)
	beginFrame(t, restored)
	if decision := decide(t, restored); decision.Direction != impl.DirectionUp {
		t.Fatalf("final decision after restore = %+v, want up", decision)
	}
	if setting := applySetting(t, restored); setting.Scale != 1.0 {
		t.Fatalf("final setting after restore = %+v, want 1.0", setting)
	}
}

func TestNoUpshiftAtTopStep(t *testing.T) {
	g := newGovernor(t, 3, 3, 2)
	for i := 0; i < 3; i++ {
		beginFrame(t, g)
		recordCost(t, g, 50)
	}
	beginFrame(t, g)
	decision := decide(t, g)
	if decision.Direction != impl.DirectionHold || decision.SpareRun != 3 {
		t.Fatalf("decision at top step = %+v, want hold with three spare", decision)
	}
	if setting := applySetting(t, g); setting.Scale != 1.0 {
		t.Fatalf("setting at top step = %+v, want 1.0", setting)
	}
	if stats := g.Stats(); stats.Upshifts != 0 || stats.Downshifts != 0 {
		t.Fatalf("stats at top step = %+v, want no shifts", stats)
	}
}
