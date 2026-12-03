package task

import (
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-09"
)

func newGovernor() *impl.PresentationFrameGovernor {
	return impl.NewPresentationFrameGovernor(impl.FrameConfig{MaxFrames: 16, DefaultDropLimit: 3})
}

func mustSubmit(t *testing.T, g *impl.PresentationFrameGovernor, frameID string, presentTick, decodeOrder int64, key bool) impl.Frame {
	t.Helper()
	frame, err := g.Submit(frameID, presentTick, decodeOrder, key)
	if err != nil {
		t.Fatalf("Submit(%q, %d, %d, %t) returned %v", frameID, presentTick, decodeOrder, key, err)
	}
	return frame
}

func mustTick(t *testing.T, g *impl.PresentationFrameGovernor, now int64) impl.TickResult {
	t.Helper()
	res, err := g.Tick(now)
	if err != nil {
		t.Fatalf("Tick(%d) returned %v", now, err)
	}
	return res
}

func TestSubmitValidation(t *testing.T) {
	g := impl.NewPresentationFrameGovernor(impl.FrameConfig{MaxFrames: 2, DefaultDropLimit: 3})
	if _, err := g.Submit("", 5, 1, false); err != impl.ErrInvalidFrame {
		t.Fatalf("empty frame id: got %v, want ErrInvalidFrame", err)
	}
	if _, err := g.Submit("a", -1, 1, false); err != impl.ErrInvalidFrame {
		t.Fatalf("negative present tick: got %v, want ErrInvalidFrame", err)
	}
	if _, err := g.Submit("a", 5, -3, false); err != impl.ErrInvalidFrame {
		t.Fatalf("negative decode order: got %v, want ErrInvalidFrame", err)
	}
	mustSubmit(t, g, "a", 5, 1, false)
	if _, err := g.Submit("a", 6, 2, false); err != impl.ErrFrameExists {
		t.Fatalf("duplicate frame id: got %v, want ErrFrameExists", err)
	}
	if _, err := g.Submit("b", 6, 1, false); err != impl.ErrDecodeOrderDup {
		t.Fatalf("duplicate decode order: got %v, want ErrDecodeOrderDup", err)
	}
	mustSubmit(t, g, "b", 6, 2, true)
	if _, err := g.Submit("c", 7, 3, false); err != impl.ErrFrameLimit {
		t.Fatalf("frame limit: got %v, want ErrFrameLimit", err)
	}
}

func TestTickMonotonicity(t *testing.T) {
	g := newGovernor()
	first := mustTick(t, g, 2)
	if first.Tick != 2 || first.PresentedID != "" {
		t.Fatalf("first tick = %+v, want tick 2 with no presentation", first)
	}
	if _, err := g.Tick(1); err != impl.ErrTickRegress {
		t.Fatalf("tick regression error = %v, want ErrTickRegress", err)
	}
	repeat := mustTick(t, g, 2)
	if repeat.PresentedID != "" || repeat.Tick != 2 {
		t.Fatalf("repeated tick = %+v, want no settlement", repeat)
	}
	if stats := g.Stats(); stats.Tick != 2 || stats.Presented != 0 {
		t.Fatalf("stats after repeated tick = %+v, want tick 2 and no presentation", stats)
	}
}

func TestPresentNewestDueAmongMultipleDue(t *testing.T) {
	g := newGovernor()
	mustSubmit(t, g, "old", 2, 10, false)
	mustSubmit(t, g, "new", 3, 20, false)
	mustSubmit(t, g, "later", 6, 5, false)

	res := mustTick(t, g, 4)
	if res.PresentedID != "new" {
		t.Fatalf("tick 4 presented %q, want new", res.PresentedID)
	}
	if len(res.SkippedIDs) != 1 || res.SkippedIDs[0] != "old" {
		t.Fatalf("tick 4 skipped %v, want [old]", res.SkippedIDs)
	}
	pending := g.Pending()
	if len(pending) != 1 || pending[0].ID != "later" {
		t.Fatalf("pending after tick 4 = %v, want [later]", pending)
	}
	next := mustTick(t, g, 7)
	if next.PresentedID != "later" {
		t.Fatalf("tick 7 presented %q, want later", next.PresentedID)
	}
}

func TestSkippedFramesAreTerminal(t *testing.T) {
	g := newGovernor()
	mustSubmit(t, g, "first", 2, 1, false)
	mustSubmit(t, g, "second", 3, 2, false)

	mustTick(t, g, 4)
	skipped, ok := g.FrameStateOf("first")
	if !ok || skipped.State != impl.FrameSkipped {
		t.Fatalf("frame first = %+v, want skipped", skipped)
	}
	if _, err := g.Tick(8); err != nil {
		t.Fatalf("Tick(8) returned %v", err)
	}
	after, ok := g.FrameStateOf("first")
	if !ok || after.State != impl.FrameSkipped {
		t.Fatalf("frame first after later tick = %+v, want still skipped", after)
	}
	for _, frame := range g.Pending() {
		if frame.ID == "first" {
			t.Fatalf("skipped frame first returned to pending")
		}
	}
}

func TestDropLimitChangeKeepsSettledTicks(t *testing.T) {
	g := impl.NewPresentationFrameGovernor(impl.FrameConfig{MaxFrames: 8, DefaultDropLimit: 4})
	mustSubmit(t, g, "a", 2, 1, false)
	mustSubmit(t, g, "b", 3, 2, false)
	mustSubmit(t, g, "c", 9, 3, false)

	res := mustTick(t, g, 5)
	if res.PresentedID != "b" {
		t.Fatalf("tick 5 presented %q, want b", res.PresentedID)
	}
	if len(res.SkippedIDs) != 1 || res.SkippedIDs[0] != "a" {
		t.Fatalf("tick 5 skipped %v, want [a]", res.SkippedIDs)
	}
	before := g.Stats()
	if before.Presented != 1 || before.Skipped != 1 || before.ConsecutiveSkips != 1 || before.Pending != 1 {
		t.Fatalf("stats after tick 5 = %+v", before)
	}
	if err := g.SetDropLimit(1); err != nil {
		t.Fatalf("SetDropLimit(1) returned %v", err)
	}
	after := g.Stats()
	if after.DropLimit != 1 {
		t.Fatalf("DropLimit after change = %d, want 1", after.DropLimit)
	}
	if after.Tick != before.Tick || after.Presented != before.Presented || after.Skipped != before.Skipped || after.ConsecutiveSkips != before.ConsecutiveSkips || after.Pending != before.Pending {
		t.Fatalf("settled stats changed by SetDropLimit: before %+v after %+v", before, after)
	}
	state, ok := g.FrameStateOf("a")
	if !ok || state.State != impl.FrameSkipped {
		t.Fatalf("frame a after limit change = %+v, want skipped", state)
	}
}

func TestDropLimitValidation(t *testing.T) {
	g := newGovernor()
	if err := g.SetDropLimit(0); err != impl.ErrDropLimit {
		t.Fatalf("SetDropLimit(0) error = %v, want ErrDropLimit", err)
	}
	if err := g.SetDropLimit(33); err != impl.ErrDropLimit {
		t.Fatalf("SetDropLimit(33) error = %v, want ErrDropLimit", err)
	}
	if err := g.SetDropLimit(32); err != nil {
		t.Fatalf("SetDropLimit(32) returned %v", err)
	}
	if stats := g.Stats(); stats.DropLimit != 32 {
		t.Fatalf("DropLimit = %d, want 32", stats.DropLimit)
	}
	fallback := impl.NewPresentationFrameGovernor(impl.FrameConfig{MaxFrames: 4, DefaultDropLimit: 99})
	if stats := fallback.Stats(); stats.DropLimit != 4 {
		t.Fatalf("fallback DropLimit = %d, want 4", stats.DropLimit)
	}
	custom := impl.NewPresentationFrameGovernor(impl.FrameConfig{MaxFrames: 4, DefaultDropLimit: 7})
	if stats := custom.Stats(); stats.DropLimit != 7 {
		t.Fatalf("custom DropLimit = %d, want 7", stats.DropLimit)
	}
}

func TestKeyframeLatePresentedOnce(t *testing.T) {
	g := newGovernor()
	mustSubmit(t, g, "key", 2, 1, true)
	mustSubmit(t, g, "normal", 4, 2, false)

	first := mustTick(t, g, 5)
	if first.PresentedID != "normal" {
		t.Fatalf("tick 5 presented %q, want normal", first.PresentedID)
	}
	if len(first.LateIDs) != 1 || first.LateIDs[0] != "key" {
		t.Fatalf("tick 5 late frames = %v, want [key]", first.LateIDs)
	}
	second := mustTick(t, g, 6)
	if second.PresentedID != "key" {
		t.Fatalf("tick 6 presented %q, want late keyframe key", second.PresentedID)
	}
	third := mustTick(t, g, 7)
	if third.PresentedID != "" {
		t.Fatalf("tick 7 presented %q, want nothing", third.PresentedID)
	}
	key, ok := g.FrameStateOf("key")
	if !ok || key.State != impl.FramePresented {
		t.Fatalf("keyframe after late presentation = %+v, want presented", key)
	}
	if stats := g.Stats(); stats.Presented != 2 {
		t.Fatalf("Presented = %d, want 2", stats.Presented)
	}
}

func TestPendingSortedDeterministic(t *testing.T) {
	g := newGovernor()
	mustSubmit(t, g, "third", 9, 1, false)
	mustSubmit(t, g, "first", 5, 7, false)
	mustSubmit(t, g, "second", 6, 3, false)

	got := g.Pending()
	want := []string{"first", "second", "third"}
	if len(got) != len(want) {
		t.Fatalf("Pending = %v, want %v", got, want)
	}
	for i := range want {
		if got[i].ID != want[i] {
			t.Fatalf("Pending[%d] = %q, want %q", i, got[i].ID, want[i])
		}
	}
}

func TestExplainIsReadOnly(t *testing.T) {
	g := newGovernor()
	mustSubmit(t, g, "frame", 6, 4, false)

	decision, ok := g.Explain("frame")
	if !ok {
		t.Fatalf("Explain(frame) not found")
	}
	if decision.State != impl.FramePending || decision.DueAt != 6 || decision.Late {
		t.Fatalf("Explain(frame) = %+v, want pending due at 6", decision)
	}
	if stats := g.Stats(); stats.Tick != 0 || stats.Presented != 0 {
		t.Fatalf("stats changed by Explain: %+v", stats)
	}
	mustTick(t, g, 7)
	after, ok := g.Explain("frame")
	if !ok || after.State != impl.FramePresented || after.PresentedAt != 7 {
		t.Fatalf("Explain after presentation = %+v, want presented at 7", after)
	}
	if _, ok := g.Explain("ghost"); ok {
		t.Fatalf("Explain(ghost) reported a frame")
	}
}

func TestStatsCounts(t *testing.T) {
	g := newGovernor()
	mustSubmit(t, g, "a", 2, 1, false)
	mustSubmit(t, g, "b", 3, 2, false)
	mustSubmit(t, g, "c", 9, 3, false)

	mustTick(t, g, 4)
	stats := g.Stats()
	if stats.Tick != 4 || stats.Presented != 1 || stats.Skipped != 1 || stats.ConsecutiveSkips != 1 || stats.Pending != 1 || stats.DropLimit != 3 {
		t.Fatalf("stats after tick 4 = %+v", stats)
	}
	mustTick(t, g, 10)
	stats = g.Stats()
	if stats.Presented != 2 || stats.Skipped != 1 || stats.ConsecutiveSkips != 0 || stats.Pending != 0 {
		t.Fatalf("stats after tick 10 = %+v", stats)
	}
}

func TestFrameStateLookup(t *testing.T) {
	g := newGovernor()
	submitted := mustSubmit(t, g, "frame", 8, 6, true)
	if submitted.ID != "frame" || submitted.PresentTick != 8 || submitted.DecodeOrder != 6 || !submitted.Key || submitted.State != impl.FramePending {
		t.Fatalf("submitted frame = %+v", submitted)
	}
	stored, ok := g.FrameStateOf("frame")
	if !ok || stored.ID != "frame" || stored.DecodeOrder != 6 || !stored.Key {
		t.Fatalf("FrameStateOf(frame) = %+v, want stored frame", stored)
	}
	if _, ok := g.FrameStateOf("missing"); ok {
		t.Fatalf("FrameStateOf(missing) reported a frame")
	}
}

func TestSnapshotRestoreKeepsState(t *testing.T) {
	g := newGovernor()
	mustSubmit(t, g, "a", 2, 1, false)
	mustSubmit(t, g, "b", 3, 2, false)
	mustSubmit(t, g, "c", 12, 3, false)
	mustTick(t, g, 4)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot returned %v", err)
	}

	restored := impl.NewPresentationFrameGovernor(impl.FrameConfig{MaxFrames: 16, DefaultDropLimit: 3})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore returned %v", err)
	}
	if got, want := restored.Stats(), g.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}
	if pending := restored.Pending(); len(pending) != 1 || pending[0].ID != "c" {
		t.Fatalf("restored pending = %v, want [c]", pending)
	}
	if _, err := restored.Tick(4); err != nil {
		t.Fatalf("restored Tick(4) returned %v", err)
	}
	if stats := restored.Stats(); stats.Presented != 1 {
		t.Fatalf("restored Presented = %d, want no replay", stats.Presented)
	}
	res := mustTick(t, restored, 13)
	if res.PresentedID != "c" {
		t.Fatalf("restored tick 13 presented %q, want c", res.PresentedID)
	}
}

func TestBadSnapshotRejected(t *testing.T) {
	g := newGovernor()
	mustSubmit(t, g, "a", 4, 1, false)

	if err := g.Restore([]byte("{broken")); err != impl.ErrBadSnapshot {
		t.Fatalf("Restore(garbage) error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := g.FrameStateOf("a"); !ok {
		t.Fatalf("submitted frame lost after rejected restore")
	}
	if stats := g.Stats(); stats.Pending != 1 {
		t.Fatalf("pending after rejected restore = %d, want 1", stats.Pending)
	}
}

func TestConcurrentTickPresentsOnce(t *testing.T) {
	g := newGovernor()
	mustSubmit(t, g, "only", 4, 1, false)

	const workers = 8
	results := make([]impl.TickResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			results[index], errs[index] = g.Tick(5)
		}(i)
	}
	wg.Wait()

	presented := 0
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("concurrent tick %d returned %v", i, errs[i])
		}
		if results[i].PresentedID == "only" {
			presented++
		}
	}
	if presented != 1 {
		t.Fatalf("concurrent ticks presenting = %d, want 1", presented)
	}
	if stats := g.Stats(); stats.Presented != 1 {
		t.Fatalf("Presented after concurrent ticks = %d, want 1", stats.Presented)
	}
}

func TestPresentReportsTickFrame(t *testing.T) {
	g := newGovernor()
	if _, ok := g.Present(); ok {
		t.Fatalf("Present before any tick reported a frame")
	}
	mustSubmit(t, g, "frame", 5, 1, false)
	mustTick(t, g, 6)
	frame, ok := g.Present()
	if !ok || frame.ID != "frame" {
		t.Fatalf("Present after tick 6 = %+v, %t, want frame", frame, ok)
	}
	again, ok := g.Present()
	if !ok || again.ID != "frame" {
		t.Fatalf("second Present = %+v, %t, want same frame", again, ok)
	}
	mustTick(t, g, 11)
	if _, ok := g.Present(); ok {
		t.Fatalf("Present after empty tick 11 reported a frame")
	}
}
