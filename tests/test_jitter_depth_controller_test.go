package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch57-go-game-av-07"
)

func newJitter(cfg impl.JitterConfig) *impl.JitterDepthController {
	return impl.NewJitterDepthController(cfg)
}

func steadyConfig() impl.JitterConfig {
	return impl.JitterConfig{
		MinDepth:       1,
		MaxDepth:       6,
		InitialDepth:   1,
		RaiseStreak:    4,
		LowerStreak:    4,
		MinAdjustTicks: 1,
		IntervalTicks:  2,
		MaxWindow:      8,
	}
}

func mustPush(t *testing.T, j *impl.JitterDepthController, seq uint64, payload string, arrival int64) impl.JitterFrame {
	t.Helper()
	frame, err := j.Push(seq, payload, arrival)
	if err != nil {
		t.Fatalf("Push(%d, %q, %d) failed: %v", seq, payload, arrival, err)
	}
	return frame
}

func mustTick(t *testing.T, j *impl.JitterDepthController, tick int64) impl.TickResult {
	t.Helper()
	result, err := j.Tick(tick)
	if err != nil {
		t.Fatalf("Tick(%d) failed: %v", tick, err)
	}
	return result
}

func TestPushValidation(t *testing.T) {
	j := newJitter(steadyConfig())
	if _, err := j.Push(0, "   ", 0); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("blank payload error = %v, want ErrInvalidFrame", err)
	}
	if _, err := j.Push(0, "frame-0", -1); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("negative arrival error = %v, want ErrInvalidFrame", err)
	}
	frame := mustPush(t, j, 0, "frame-0", 0)
	if frame.Seq != 0 || frame.Payload != "frame-0" {
		t.Fatalf("pushed frame = %+v, want seq 0 with payload", frame)
	}
	if got := j.Pending(); !reflect.DeepEqual(got, []uint64{0}) {
		t.Fatalf("pending = %v, want [0]", got)
	}
}

func TestPushAndPendingOrder(t *testing.T) {
	j := newJitter(steadyConfig())
	mustPush(t, j, 2, "frame-2", 4)
	mustPush(t, j, 0, "frame-0", 0)
	mustPush(t, j, 1, "frame-1", 2)
	if got := j.Pending(); !reflect.DeepEqual(got, []uint64{0, 1, 2}) {
		t.Fatalf("pending = %v, want [0 1 2]", got)
	}
	frame, ok := j.FrameStateOf(1)
	if !ok || frame.Payload != "frame-1" || frame.ExpectedTick != 2 {
		t.Fatalf("FrameStateOf(1) = %+v, %v; want frame-1 at expected tick 2", frame, ok)
	}
	if _, ok := j.FrameStateOf(9); ok {
		t.Fatal("FrameStateOf(9) found")
	}
}

func TestTickOrderGuard(t *testing.T) {
	j := newJitter(steadyConfig())
	if _, err := j.Tick(2); err != nil {
		t.Fatalf("first Tick(2) failed: %v", err)
	}
	if _, err := j.Tick(1); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("backwards Tick(1) error = %v, want ErrTickOrder", err)
	}
	if _, err := j.Tick(-1); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("negative Tick(-1) error = %v, want ErrTickOrder", err)
	}
}

func TestEmitRequiresTargetDepth(t *testing.T) {
	cfg := steadyConfig()
	cfg.InitialDepth = 2
	cfg.LowerStreak = 5
	cfg.RaiseStreak = 5
	j := newJitter(cfg)
	mustPush(t, j, 0, "frame-0", 0)
	result := mustTick(t, j, 1)
	if !result.Underrun || result.Emitted != nil || result.Current != 1 {
		t.Fatalf("first tick = %+v, want underrun with one frame waiting", result)
	}
	mustPush(t, j, 1, "frame-1", 2)
	result = mustTick(t, j, 2)
	if result.Underrun {
		t.Fatalf("second tick = %+v, want emission", result)
	}
	if result.Emitted == nil || result.Emitted.Seq != 0 {
		t.Fatalf("emitted = %+v, want seq 0", result.Emitted)
	}
	if got := j.Pending(); !reflect.DeepEqual(got, []uint64{1}) {
		t.Fatalf("pending after emission = %v, want [1]", got)
	}
}

func TestOneFramePerTick(t *testing.T) {
	j := newJitter(steadyConfig())
	mustPush(t, j, 0, "frame-0", 0)
	mustPush(t, j, 1, "frame-1", 2)
	mustPush(t, j, 2, "frame-2", 4)
	first := mustTick(t, j, 1)
	if first.Emitted == nil || first.Emitted.Seq != 0 {
		t.Fatalf("first tick emitted = %+v, want seq 0", first.Emitted)
	}
	second := mustTick(t, j, 1)
	if second.Emitted == nil || second.Emitted.Seq != 0 {
		t.Fatalf("repeated tick emitted = %+v, want same seq 0", second.Emitted)
	}
	if got := j.Pending(); !reflect.DeepEqual(got, []uint64{1, 2}) {
		t.Fatalf("pending after repeated tick = %v, want [1 2]", got)
	}
	third := mustTick(t, j, 2)
	if third.Emitted == nil || third.Emitted.Seq != 1 {
		t.Fatalf("next tick emitted = %+v, want seq 1", third.Emitted)
	}
}

func TestDepthReportsCurrentAndTarget(t *testing.T) {
	cfg := steadyConfig()
	cfg.InitialDepth = 2
	cfg.LowerStreak = 5
	cfg.RaiseStreak = 5
	j := newJitter(cfg)
	current, target := j.Depth()
	if current != 0 || target != 2 {
		t.Fatalf("initial depth = (%d, %d), want (0, 2)", current, target)
	}
	mustPush(t, j, 0, "frame-0", 0)
	mustPush(t, j, 1, "frame-1", 2)
	current, target = j.Depth()
	if current != 2 || target != 2 {
		t.Fatalf("depth after pushes = (%d, %d), want (2, 2)", current, target)
	}
}

func TestOnTimeStreakLowersDepth(t *testing.T) {
	cfg := steadyConfig()
	cfg.InitialDepth = 3
	cfg.LowerStreak = 2
	cfg.RaiseStreak = 5
	j := newJitter(cfg)
	mustPush(t, j, 1, "frame-1", 1)
	mustTick(t, j, 1)
	mustPush(t, j, 2, "frame-2", 3)
	_, target := j.Depth()
	if target != 2 {
		t.Fatalf("target after two on-time frames = %d, want 2", target)
	}
	adjustments := j.Adjustments()
	if len(adjustments) != 1 || adjustments[0].From != 3 || adjustments[0].To != 2 || adjustments[0].Reason != "on_time" {
		t.Fatalf("adjustments = %+v, want one 3 -> 2 on_time", adjustments)
	}
	result := mustTick(t, j, 2)
	if result.Emitted == nil || result.Emitted.Seq != 1 {
		t.Fatalf("tick after lowering = %+v, want seq 1 emitted", result)
	}
}

func TestLateStreakRaisesDepth(t *testing.T) {
	cfg := steadyConfig()
	cfg.InitialDepth = 2
	cfg.RaiseStreak = 2
	cfg.LowerStreak = 5
	j := newJitter(cfg)
	late := mustPush(t, j, 0, "frame-0", 5)
	if !late.Late {
		t.Fatalf("frame at tick 5 = %+v, want late against expected 0", late)
	}
	mustTick(t, j, 1)
	mustPush(t, j, 1, "frame-1", 9)
	_, target := j.Depth()
	if target != 3 {
		t.Fatalf("target after two late frames = %d, want 3", target)
	}
	adjustments := j.Adjustments()
	if len(adjustments) != 1 || adjustments[0].From != 2 || adjustments[0].To != 3 || adjustments[0].Reason != "late" {
		t.Fatalf("adjustments = %+v, want one 2 -> 3 late", adjustments)
	}
}

func TestAdjustIntervalEnforced(t *testing.T) {
	cfg := steadyConfig()
	cfg.InitialDepth = 2
	cfg.RaiseStreak = 2
	cfg.LowerStreak = 5
	cfg.MinAdjustTicks = 3
	j := newJitter(cfg)
	mustPush(t, j, 0, "frame-0", 5)
	mustTick(t, j, 1)
	mustPush(t, j, 1, "frame-1", 9)
	if _, target := j.Depth(); target != 3 {
		t.Fatalf("target after first raise = %d, want 3", target)
	}
	mustPush(t, j, 2, "frame-2", 13)
	mustPush(t, j, 3, "frame-3", 17)
	if _, target := j.Depth(); target != 3 {
		t.Fatalf("target inside quiet window = %d, want 3", target)
	}
	if got := len(j.Adjustments()); got != 1 {
		t.Fatalf("adjustments inside quiet window = %d, want 1", got)
	}
	mustTick(t, j, 5)
	mustPush(t, j, 4, "frame-4", 21)
	if _, target := j.Depth(); target != 4 {
		t.Fatalf("target after quiet window = %d, want 4", target)
	}
	adjustments := j.Adjustments()
	if len(adjustments) != 2 || adjustments[1].To != 4 {
		t.Fatalf("adjustments = %+v, want second raise to 4", adjustments)
	}
}

func TestSetBoundsClampsTarget(t *testing.T) {
	cfg := steadyConfig()
	cfg.InitialDepth = 4
	cfg.LowerStreak = 5
	cfg.RaiseStreak = 5
	j := newJitter(cfg)
	if err := j.SetBounds(2, 3); err != nil {
		t.Fatalf("SetBounds(2, 3) failed: %v", err)
	}
	if _, target := j.Depth(); target != 3 {
		t.Fatalf("target after narrowing bounds = %d, want 3", target)
	}
	adjustments := j.Adjustments()
	if len(adjustments) != 1 || adjustments[0].Reason != "bounds" || adjustments[0].To != 3 {
		t.Fatalf("adjustments = %+v, want one bounds clamp to 3", adjustments)
	}
	if err := j.SetBounds(0, 3); !errors.Is(err, impl.ErrBoundsRange) {
		t.Fatalf("zero lower bound error = %v, want ErrBoundsRange", err)
	}
	if err := j.SetBounds(3, 2); !errors.Is(err, impl.ErrBoundsRange) {
		t.Fatalf("inverted bounds error = %v, want ErrBoundsRange", err)
	}
	if _, target := j.Depth(); target != 3 {
		t.Fatalf("target after rejected bounds = %d, want 3", target)
	}
}

func TestUnderrunKeepsLastOutput(t *testing.T) {
	j := newJitter(steadyConfig())
	mustPush(t, j, 0, "frame-0", 0)
	first := mustTick(t, j, 1)
	if first.Emitted == nil || first.Emitted.Seq != 0 {
		t.Fatalf("first tick = %+v, want seq 0", first)
	}
	under := mustTick(t, j, 2)
	if !under.Underrun || under.Emitted != nil {
		t.Fatalf("empty tick = %+v, want underrun without emission", under)
	}
	last, ok := j.LastOutput()
	if !ok || last.Seq != 0 {
		t.Fatalf("last output = %+v, %v; want seq 0", last, ok)
	}
	repeated := mustTick(t, j, 2)
	if !repeated.Underrun || repeated.Emitted != nil {
		t.Fatalf("repeated tick = %+v, want same underrun", repeated)
	}
}

func TestStatsCounters(t *testing.T) {
	j := newJitter(steadyConfig())
	mustPush(t, j, 1, "frame-1", 1)
	mustPush(t, j, 2, "frame-2", 3)
	mustTick(t, j, 1)
	mustTick(t, j, 2)
	stats := j.Stats()
	if stats.Received != 2 || stats.Emitted != 2 || stats.Current != 0 || stats.Target != 1 {
		t.Fatalf("stats = %+v, want 2 received, 2 emitted, empty window at target 1", stats)
	}
	if stats.Underruns != 0 || stats.Late != 0 {
		t.Fatalf("stats = %+v, want no underruns or late frames", stats)
	}
}

func TestFrameStateOfPendingOnly(t *testing.T) {
	j := newJitter(steadyConfig())
	mustPush(t, j, 0, "frame-0", 0)
	if _, ok := j.FrameStateOf(0); !ok {
		t.Fatal("FrameStateOf(0) not found before emission")
	}
	mustTick(t, j, 1)
	if _, ok := j.FrameStateOf(0); ok {
		t.Fatal("FrameStateOf(0) still pending after emission")
	}
	last, ok := j.LastOutput()
	if !ok || last.Seq != 0 || last.Payload != "frame-0" {
		t.Fatalf("LastOutput = %+v, %v; want emitted frame 0", last, ok)
	}
}

func TestWindowLimit(t *testing.T) {
	cfg := steadyConfig()
	cfg.MaxWindow = 2
	cfg.InitialDepth = 3
	j := newJitter(cfg)
	mustPush(t, j, 0, "frame-0", 0)
	mustPush(t, j, 1, "frame-1", 2)
	if _, err := j.Push(2, "frame-2", 4); !errors.Is(err, impl.ErrWindowFull) {
		t.Fatalf("over window error = %v, want ErrWindowFull", err)
	}
	if got := len(j.Pending()); got != 2 {
		t.Fatalf("pending after full window = %d, want 2", got)
	}
}

func TestSnapshotRestore(t *testing.T) {
	j := newJitter(steadyConfig())
	mustPush(t, j, 0, "frame-0", 0)
	mustPush(t, j, 1, "frame-1", 2)
	mustTick(t, j, 1)
	data, err := j.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newJitter(steadyConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := restored.Pending(), j.Pending(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored pending = %v, want %v", got, want)
	}
	if current, target := restored.Depth(); current != 1 || target != 1 {
		t.Fatalf("restored depth = (%d, %d), want (1, 1)", current, target)
	}
	last, ok := restored.LastOutput()
	if !ok || last.Seq != 0 {
		t.Fatalf("restored last output = %+v, %v; want seq 0", last, ok)
	}
	stats := restored.Stats()
	if stats.Received != 2 || stats.Emitted != 1 {
		t.Fatalf("restored stats = %+v, want 2 received, 1 emitted", stats)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Pending(); !reflect.DeepEqual(got, []uint64{1}) {
		t.Fatalf("pending after bad restore = %v, want [1]", got)
	}
}
