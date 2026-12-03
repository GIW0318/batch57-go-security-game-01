package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-12"
)

func newExposureDriver() *impl.ExposureAdaptationDriver {
	return impl.NewExposureAdaptationDriver(impl.ExposureConfig{
		Min:          0,
		Max:          500,
		Baseline:     100,
		Step:         40,
		MaxStep:      80,
		Deadband:     2,
		StableFrames: 3,
	})
}

func mustNewView(t *testing.T, d *impl.ExposureAdaptationDriver, viewID string, initial int64) {
	t.Helper()
	if err := d.NewView(viewID, initial); err != nil {
		t.Fatalf("NewView(%q, %d) failed: %v", viewID, initial, err)
	}
}

func mustTarget(t *testing.T, d *impl.ExposureAdaptationDriver, viewID string, target int64) {
	t.Helper()
	if err := d.SetTarget(viewID, target); err != nil {
		t.Fatalf("SetTarget(%q, %d) failed: %v", viewID, target, err)
	}
}

func mustAdvance(t *testing.T, d *impl.ExposureAdaptationDriver, viewID string) impl.FrameResult {
	t.Helper()
	result, err := d.AdvanceFrame(viewID)
	if err != nil {
		t.Fatalf("AdvanceFrame(%q) failed: %v", viewID, err)
	}
	return result
}

func mustValue(t *testing.T, d *impl.ExposureAdaptationDriver, viewID string) int64 {
	t.Helper()
	value, ok := d.Value(viewID)
	if !ok {
		t.Fatalf("Value(%q) not found", viewID)
	}
	return value
}

func mustState(t *testing.T, d *impl.ExposureAdaptationDriver, viewID string) impl.ExposureState {
	t.Helper()
	state, ok := d.State(viewID)
	if !ok {
		t.Fatalf("State(%q) not found", viewID)
	}
	return state
}

func TestNewViewValidation(t *testing.T) {
	d := newExposureDriver()
	if err := d.NewView("  ", 100); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("blank view error = %v, want ErrInvalidView", err)
	}
	mustNewView(t, d, "v1", 100)
	if err := d.NewView("v1", 120); !errors.Is(err, impl.ErrViewExists) {
		t.Fatalf("duplicate view error = %v, want ErrViewExists", err)
	}
	if err := d.NewView("v2", 600); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("initial above max error = %v, want ErrInvalidTarget", err)
	}
	if err := d.NewView("v3", -1); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("initial below min error = %v, want ErrInvalidTarget", err)
	}
	state := mustState(t, d, "v1")
	if state.Value != 100 || state.Target != 100 || !state.Stable {
		t.Fatalf("new view state = %+v, want value 100 stable", state)
	}
}

func TestStepCapPerFrame(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 100)
	mustTarget(t, d, "v1", 400)
	first := mustAdvance(t, d, "v1")
	if first.Previous != 100 || first.Value != 140 {
		t.Fatalf("first frame = %+v, want 100 -> 140", first)
	}
	second := mustAdvance(t, d, "v1")
	if second.Previous != 140 || second.Value != 180 {
		t.Fatalf("second frame = %+v, want 140 -> 180", second)
	}
	if first.Value-first.Previous > 40 || second.Value-second.Previous > 40 {
		t.Fatalf("frame deltas exceed step: %+v %+v", first, second)
	}
}

func TestConvergenceReachesTarget(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 100)
	mustTarget(t, d, "v1", 180)
	mustAdvance(t, d, "v1")
	last := mustAdvance(t, d, "v1")
	if last.Value != 180 {
		t.Fatalf("converged value = %d, want 180", last.Value)
	}
	if value := mustValue(t, d, "v1"); value != 180 {
		t.Fatalf("Value after convergence = %d, want 180", value)
	}
	if state := mustState(t, d, "v1"); state.Target != 180 {
		t.Fatalf("target after convergence = %d, want 180", state.Target)
	}
}

func TestClampAtUpperLimit(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 100)
	mustTarget(t, d, "v1", 1000)
	for i := 0; i < 10; i++ {
		mustAdvance(t, d, "v1")
	}
	if value := mustValue(t, d, "v1"); value != 500 {
		t.Fatalf("value at upper limit = %d, want 500", value)
	}
	held := mustAdvance(t, d, "v1")
	if held.Moved || !held.Clamped || held.Value != 500 {
		t.Fatalf("frame at upper limit = %+v, want held and clamped at 500", held)
	}
}

func TestClampAtLowerLimit(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 100)
	mustTarget(t, d, "v1", -1000)
	for i := 0; i < 3; i++ {
		mustAdvance(t, d, "v1")
	}
	if value := mustValue(t, d, "v1"); value != 0 {
		t.Fatalf("value at lower limit = %d, want 0", value)
	}
	state := mustState(t, d, "v1")
	if state.Value != 0 {
		t.Fatalf("state at lower limit = %+v, want value 0", state)
	}
}

func TestSetLimitsValidation(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 100)
	if err := d.SetLimits("v1", 0, 0); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("empty range error = %v, want ErrInvalidLimits", err)
	}
	if err := d.SetLimits("v1", 200, 500); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("baseline outside range error = %v, want ErrInvalidLimits", err)
	}
	if err := d.SetLimits("v1", 50, 500); err != nil {
		t.Fatalf("SetLimits(v1, 50, 500) failed: %v", err)
	}
	if err := d.SetLimits("missing", 50, 500); !errors.Is(err, impl.ErrViewNotFound) {
		t.Fatalf("unknown view limits error = %v, want ErrViewNotFound", err)
	}
}

func TestSetRateValidation(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 100)
	if err := d.SetRate("v1", 0); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("zero step error = %v, want ErrInvalidRate", err)
	}
	if err := d.SetRate("v1", 81); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("step above max error = %v, want ErrInvalidRate", err)
	}
	if err := d.SetRate("v1", 20); err != nil {
		t.Fatalf("SetRate(v1, 20) failed: %v", err)
	}
	mustTarget(t, d, "v1", 400)
	if result := mustAdvance(t, d, "v1"); result.Value != 120 {
		t.Fatalf("frame after rate change = %+v, want 120", result)
	}
}

func TestSetLimitsClampsValue(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 400)
	mustTarget(t, d, "v1", 450)
	if err := d.SetLimits("v1", 50, 300); err != nil {
		t.Fatalf("SetLimits(v1, 50, 300) failed: %v", err)
	}
	if value := mustValue(t, d, "v1"); value != 300 {
		t.Fatalf("value after tightening limits = %d, want 300", value)
	}
	if state := mustState(t, d, "v1"); state.Value != 300 {
		t.Fatalf("state after tightening limits = %+v, want value 300", state)
	}
}

func TestExplainLockedReason(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 100)
	mustTarget(t, d, "v1", 400)
	if err := d.Lock("v1"); err != nil {
		t.Fatalf("Lock(v1) failed: %v", err)
	}
	held := mustAdvance(t, d, "v1")
	if held.Moved || held.Value != 100 {
		t.Fatalf("locked frame = %+v, want held at 100", held)
	}
	if reason := d.Explain("v1"); reason.Code != impl.ReasonLocked {
		t.Fatalf("reason while locked = %+v, want locked", reason)
	}
}

func TestResetStableThenFarTargetConverges(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 100)
	mustTarget(t, d, "v1", 300)
	for i := 0; i < 5; i++ {
		mustAdvance(t, d, "v1")
	}
	if _, err := d.Reset("v1"); err != nil {
		t.Fatalf("Reset(v1) failed: %v", err)
	}
	if state := mustState(t, d, "v1"); !state.Stable {
		t.Fatalf("state after reset = %+v, want stable", state)
	}
	mustTarget(t, d, "v1", 300)
	if state := mustState(t, d, "v1"); state.Stable {
		t.Fatalf("state after far target = %+v, want not stable", state)
	}
	if result := mustAdvance(t, d, "v1"); !result.Moved || result.Value != 140 {
		t.Fatalf("frame after far target = %+v, want moved to 140", result)
	}
}

func TestSwitchCameraAndReset(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 100)
	mustTarget(t, d, "v1", 300)
	for i := 0; i < 5; i++ {
		mustAdvance(t, d, "v1")
	}
	if value := mustValue(t, d, "v1"); value != 300 {
		t.Fatalf("value before camera switch = %d, want 300", value)
	}
	switched, err := d.SwitchCamera("v1")
	if err != nil {
		t.Fatalf("SwitchCamera(v1) failed: %v", err)
	}
	if switched != 100 {
		t.Fatalf("value after camera switch = %d, want baseline 100", switched)
	}
	if result := mustAdvance(t, d, "v1"); result.Value != 140 {
		t.Fatalf("frame after camera switch = %+v, want 140", result)
	}
	reset, err := d.Reset("v1")
	if err != nil {
		t.Fatalf("Reset(v1) failed: %v", err)
	}
	if reset != 100 || mustValue(t, d, "v1") != 100 {
		t.Fatalf("reset value = %d, want baseline 100", reset)
	}
}

func TestLockFreezesMovement(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 100)
	mustTarget(t, d, "v1", 400)
	if err := d.Lock("v1"); err != nil {
		t.Fatalf("Lock(v1) failed: %v", err)
	}
	held := mustAdvance(t, d, "v1")
	if held.Moved || held.Value != 100 {
		t.Fatalf("locked frame = %+v, want held at 100", held)
	}
	if err := d.SetTarget("v1", 300); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("target while locked error = %v, want ErrLocked", err)
	}
	if err := d.Unlock("v1"); err != nil {
		t.Fatalf("Unlock(v1) failed: %v", err)
	}
	if result := mustAdvance(t, d, "v1"); !result.Moved || result.Value != 140 {
		t.Fatalf("frame after unlock = %+v, want moved to 140", result)
	}
}

func TestConcurrentAdvanceTotalsSteps(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 100)
	mustTarget(t, d, "v1", 1000)
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := d.AdvanceFrame("v1")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent AdvanceFrame failed: %v", err)
		}
	}
	if value := mustValue(t, d, "v1"); value != 420 {
		t.Fatalf("value after concurrent frames = %d, want 420", value)
	}
}

func TestExplainClampedReason(t *testing.T) {
	d := newExposureDriver()
	mustNewView(t, d, "v1", 100)
	mustTarget(t, d, "v1", 1000)
	for i := 0; i < 11; i++ {
		mustAdvance(t, d, "v1")
	}
	reason := d.Explain("v1")
	if reason.Code != impl.ReasonClamped {
		t.Fatalf("reason at limit = %+v, want clamped", reason)
	}
	mustTarget(t, d, "v1", 140)
	if result := mustAdvance(t, d, "v1"); result.Value != 460 {
		t.Fatalf("frame away from limit = %+v, want 460", result)
	}
	if reason := d.Explain("v1"); reason.Code != impl.ReasonConverging {
		t.Fatalf("reason while moving = %+v, want converging", reason)
	}
}

func TestSnapshotRestoreKeepsViews(t *testing.T) {
	cfg := impl.ExposureConfig{
		Min:          0,
		Max:          500,
		Baseline:     100,
		Step:         40,
		MaxStep:      80,
		Deadband:     2,
		StableFrames: 3,
	}
	d := impl.NewExposureAdaptationDriver(cfg)
	mustNewView(t, d, "v1", 100)
	mustNewView(t, d, "v2", 100)
	mustTarget(t, d, "v1", 300)
	mustAdvance(t, d, "v1")
	mustTarget(t, d, "v2", 60)
	mustAdvance(t, d, "v2")
	mustAdvance(t, d, "v2")
	if err := d.Lock("v2"); err != nil {
		t.Fatalf("Lock(v2) failed: %v", err)
	}
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewExposureAdaptationDriver(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	first := mustState(t, restored, "v1")
	if first.Value != 140 || first.Target != 300 {
		t.Fatalf("restored v1 = %+v, want value 140 target 300", first)
	}
	second := mustState(t, restored, "v2")
	if second.Value != 60 || !second.Locked {
		t.Fatalf("restored v2 = %+v, want value 60 locked", second)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if value := mustValue(t, restored, "v2"); value != 60 {
		t.Fatalf("value after bad restore = %d, want 60", value)
	}
}
