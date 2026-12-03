package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-13"
)

func newCompactor(maxSlots, maxMoves int) *impl.InstanceVisibleCompactor {
	return impl.NewInstanceVisibleCompactor(impl.CompactorConfig{
		MaxSlots:         maxSlots,
		MaxMovesPerFrame: maxMoves,
	})
}

func mustRegister(t *testing.T, c *impl.InstanceVisibleCompactor, id string, params impl.DrawParams) impl.Slot {
	t.Helper()
	slot, err := c.Register(id, params)
	if err != nil {
		t.Fatalf("Register(%q) failed: %v", id, err)
	}
	return slot
}

func mustSetVisible(t *testing.T, c *impl.InstanceVisibleCompactor, id string, visible bool) impl.Slot {
	t.Helper()
	slot, err := c.SetVisible(id, visible)
	if err != nil {
		t.Fatalf("SetVisible(%q, %v) failed: %v", id, visible, err)
	}
	return slot
}

func mustBeginFrame(t *testing.T, c *impl.InstanceVisibleCompactor, frame uint64) {
	t.Helper()
	if err := c.BeginFrame(frame); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
}

func mustCompact(t *testing.T, c *impl.InstanceVisibleCompactor) impl.CompactResult {
	t.Helper()
	result, err := c.Compact()
	if err != nil {
		t.Fatalf("Compact failed: %v", err)
	}
	return result
}

func TestRegisterAssignsStableSlotsAndEnforcesLimit(t *testing.T) {
	c := newCompactor(3, 4)
	if _, err := c.Register("", impl.DrawParams{}); !errors.Is(err, impl.ErrInvalidInstance) {
		t.Fatalf("blank id error = %v, want ErrInvalidInstance", err)
	}
	first := mustRegister(t, c, "a", impl.DrawParams{MeshID: "mesh-a"})
	if first.Index != 0 || first.Generation != 1 || first.Visible {
		t.Fatalf("first slot = %+v, want index 0 generation 1 hidden", first)
	}
	second := mustRegister(t, c, "b", impl.DrawParams{MeshID: "mesh-b"})
	if second.Index != 1 || second.Generation != 1 {
		t.Fatalf("second slot = %+v, want index 1 generation 1", second)
	}
	mustRegister(t, c, "c", impl.DrawParams{MeshID: "mesh-c"})
	if _, err := c.Register("d", impl.DrawParams{}); !errors.Is(err, impl.ErrSlotLimit) {
		t.Fatalf("over limit error = %v, want ErrSlotLimit", err)
	}
}

func TestDuplicateRegisterReturnsOriginalSlot(t *testing.T) {
	c := newCompactor(4, 2)
	first := mustRegister(t, c, "a", impl.DrawParams{MeshID: "mesh-a", Layer: 1})
	again, err := c.Register("a", impl.DrawParams{MeshID: "other", Layer: 9})
	if err != nil {
		t.Fatalf("duplicate Register failed: %v", err)
	}
	if again.Index != first.Index || again.Generation != first.Generation {
		t.Fatalf("duplicate slot = %+v, want original %+v", again, first)
	}
	next := mustRegister(t, c, "b", impl.DrawParams{MeshID: "mesh-b"})
	if next.Index != 1 {
		t.Fatalf("slot after duplicate = %d, want 1", next.Index)
	}
}

func TestReleaseAdvancesGenerationAndReusesSlot(t *testing.T) {
	c := newCompactor(4, 2)
	mustRegister(t, c, "a", impl.DrawParams{MeshID: "mesh-a"})
	if err := c.Release("a"); err != nil {
		t.Fatalf("Release(a) failed: %v", err)
	}
	if _, ok := c.Lookup("a"); ok {
		t.Fatalf("Lookup(a) after release = found, want missing")
	}
	reused := mustRegister(t, c, "b", impl.DrawParams{MeshID: "mesh-b"})
	if reused.Index != 0 || reused.Generation != 2 {
		t.Fatalf("reused slot = %+v, want index 0 generation 2", reused)
	}
}

func TestReleaseUnknownAndDuplicateRelease(t *testing.T) {
	c := newCompactor(2, 2)
	mustRegister(t, c, "a", impl.DrawParams{})
	if err := c.Release("missing"); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("release unknown error = %v, want ErrInstanceNotFound", err)
	}
	if err := c.Release("a"); err != nil {
		t.Fatalf("first release failed: %v", err)
	}
	if err := c.Release("a"); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("second release error = %v, want ErrInstanceNotFound", err)
	}
}

func TestSetVisibleRecordsFrameAndRejectsUnknown(t *testing.T) {
	c := newCompactor(2, 2)
	mustRegister(t, c, "a", impl.DrawParams{})
	mustBeginFrame(t, c, 1)
	slot := mustSetVisible(t, c, "a", true)
	if !slot.Visible || slot.LastVisibleFrame != 1 {
		t.Fatalf("visible slot = %+v, want visible at frame 1", slot)
	}
	if _, err := c.SetVisible("b", true); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("visible unknown error = %v, want ErrInstanceNotFound", err)
	}
}

func TestBeginFrameRequiresIncreasingNumbers(t *testing.T) {
	fresh := newCompactor(2, 2)
	if _, err := fresh.Compact(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("compact without frame error = %v, want ErrNoFrame", err)
	}
	c := newCompactor(2, 2)
	mustBeginFrame(t, c, 2)
	if err := c.BeginFrame(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("same frame error = %v, want ErrFrameOrder", err)
	}
	if err := c.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("older frame error = %v, want ErrFrameOrder", err)
	}
}

func TestCompactOrdersVisibleByStableID(t *testing.T) {
	c := newCompactor(4, 4)
	mustRegister(t, c, "a", impl.DrawParams{MeshID: "mesh-a"})
	mustRegister(t, c, "b", impl.DrawParams{MeshID: "mesh-b"})
	mustRegister(t, c, "c", impl.DrawParams{MeshID: "mesh-c"})
	if err := c.Release("a"); err != nil {
		t.Fatalf("Release(a) failed: %v", err)
	}
	mustRegister(t, c, "d", impl.DrawParams{MeshID: "mesh-d"})
	mustBeginFrame(t, c, 1)
	for _, id := range []string{"b", "c", "d"} {
		mustSetVisible(t, c, id, true)
	}
	result := mustCompact(t, c)
	if result.Moved != 2 || result.Remaining != 0 || !result.Complete || result.Visible != 3 {
		t.Fatalf("compact result = %+v, want 2 moves complete with 3 visible", result)
	}
	args := c.DrawArgs()
	if len(args) != 3 {
		t.Fatalf("draw args = %d, want 3", len(args))
	}
	want := []string{"b", "c", "d"}
	for i, arg := range args {
		if arg.ID != want[i] || arg.SlotIndex != i {
			t.Fatalf("draw arg %d = %+v, want id %s at slot %d", i, arg, want[i], i)
		}
	}
}

func TestCompactAlreadyOrderedNeedsNoMoves(t *testing.T) {
	c := newCompactor(3, 0)
	for _, id := range []string{"a", "b", "c"} {
		mustRegister(t, c, id, impl.DrawParams{MeshID: "mesh-" + id})
		mustSetVisible(t, c, id, true)
	}
	mustBeginFrame(t, c, 1)
	result := mustCompact(t, c)
	if result.Moved != 0 || result.Remaining != 0 || !result.Complete {
		t.Fatalf("ordered compact = %+v, want zero moves complete", result)
	}
	again := mustCompact(t, c)
	if again.Moved != 0 || !again.Complete {
		t.Fatalf("second compact = %+v, want zero moves complete", again)
	}
}

func TestCompactMoveBudgetPartial(t *testing.T) {
	c := newCompactor(4, 1)
	mustRegister(t, c, "a", impl.DrawParams{MeshID: "mesh-a"})
	mustRegister(t, c, "b", impl.DrawParams{MeshID: "mesh-b"})
	mustRegister(t, c, "c", impl.DrawParams{MeshID: "mesh-c"})
	if err := c.Release("a"); err != nil {
		t.Fatalf("Release(a) failed: %v", err)
	}
	mustRegister(t, c, "d", impl.DrawParams{MeshID: "mesh-d"})
	mustBeginFrame(t, c, 1)
	for _, id := range []string{"b", "c", "d"} {
		mustSetVisible(t, c, id, true)
	}
	result := mustCompact(t, c)
	if result.Moved != 1 || result.Remaining != 2 || result.Complete {
		t.Fatalf("partial compact = %+v, want 1 move 2 remaining incomplete", result)
	}
	if args := c.DrawArgs(); len(args) != 3 {
		t.Fatalf("partial draw args = %d, want 3", len(args))
	}
	again := mustCompact(t, c)
	if again.Moved != 0 || again.Remaining != 2 {
		t.Fatalf("second compact in same frame = %+v, want no further moves", again)
	}
}

func TestSetBudgetValidation(t *testing.T) {
	c := newCompactor(4, 4)
	if err := c.SetBudget(-1); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("negative budget error = %v, want ErrInvalidBudget", err)
	}
	if err := c.SetBudget(0); err != nil {
		t.Fatalf("zero budget failed: %v", err)
	}
	if got := c.Config().MaxMovesPerFrame; got != 0 {
		t.Fatalf("budget = %d, want 0", got)
	}
	mustRegister(t, c, "a", impl.DrawParams{})
	mustRegister(t, c, "b", impl.DrawParams{})
	if err := c.Release("a"); err != nil {
		t.Fatalf("Release(a) failed: %v", err)
	}
	mustRegister(t, c, "c", impl.DrawParams{})
	mustBeginFrame(t, c, 1)
	mustSetVisible(t, c, "b", true)
	mustSetVisible(t, c, "c", true)
	result := mustCompact(t, c)
	if result.Moved != 0 || result.Complete {
		t.Fatalf("zero budget compact = %+v, want no moves incomplete", result)
	}
	if err := c.SetBudget(2); err != nil {
		t.Fatalf("SetBudget(2) failed: %v", err)
	}
	mustBeginFrame(t, c, 2)
	result = mustCompact(t, c)
	if result.Moved != 1 || !result.Complete {
		t.Fatalf("raised budget compact = %+v, want 1 move complete", result)
	}
}

func TestDrawArgsExcludesHiddenInstances(t *testing.T) {
	c := newCompactor(3, 2)
	mustRegister(t, c, "a", impl.DrawParams{MeshID: "mesh-a", MaterialID: "mat-a", Layer: 2})
	mustRegister(t, c, "b", impl.DrawParams{MeshID: "mesh-b"})
	mustBeginFrame(t, c, 1)
	mustSetVisible(t, c, "a", true)
	args := c.DrawArgs()
	if len(args) != 1 {
		t.Fatalf("draw args = %d, want only the visible instance", len(args))
	}
	if args[0].ID != "a" || args[0].Generation != 1 || args[0].Params.MeshID != "mesh-a" || args[0].Params.Layer != 2 {
		t.Fatalf("draw arg = %+v, want instance a generation 1 with its params", args[0])
	}
}

func TestLookupReturnsSlotState(t *testing.T) {
	c := newCompactor(3, 2)
	slot := mustRegister(t, c, "a", impl.DrawParams{MeshID: "mesh-a"})
	got, ok := c.Lookup("a")
	if !ok || got != slot {
		t.Fatalf("Lookup(a) = %+v, %v; want %+v", got, ok, slot)
	}
	if _, ok := c.Lookup("missing"); ok {
		t.Fatalf("Lookup(missing) = found, want missing")
	}
}

func TestSnapshotRestorePreservesSlotsAndGenerations(t *testing.T) {
	c := newCompactor(4, 4)
	mustRegister(t, c, "a", impl.DrawParams{MeshID: "mesh-a"})
	mustRegister(t, c, "b", impl.DrawParams{MeshID: "mesh-b"})
	if err := c.Release("a"); err != nil {
		t.Fatalf("Release(a) failed: %v", err)
	}
	mustRegister(t, c, "c", impl.DrawParams{MeshID: "mesh-c"})
	mustBeginFrame(t, c, 3)
	mustSetVisible(t, c, "b", true)
	mustSetVisible(t, c, "c", true)
	mustCompact(t, c)
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCompactor(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	slot, ok := restored.Lookup("c")
	if !ok || slot.Index != 1 || slot.Generation != 2 || !slot.Visible {
		t.Fatalf("restored slot c = %+v, %v; want index 1 generation 2 visible", slot, ok)
	}
	args := restored.DrawArgs()
	if len(args) != 2 || args[0].ID != "b" || args[1].ID != "c" {
		t.Fatalf("restored draw args = %+v, want b then c", args)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Lookup("b"); !ok {
		t.Fatalf("state lost after bad restore")
	}
}

func TestConcurrentRegisterUsesUniqueSlots(t *testing.T) {
	const workers = 48
	c := newCompactor(64, 4)
	var wg sync.WaitGroup
	results := make(chan impl.Slot, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			slot, err := c.Register(fmt.Sprintf("i-%02d", n), impl.DrawParams{MeshID: "mesh"})
			results <- slot
			errs <- err
		}(i)
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Register failed: %v", err)
		}
	}
	used := make(map[int]string)
	for slot := range results {
		if _, exists := used[slot.Index]; exists {
			t.Fatalf("slot index %d assigned twice", slot.Index)
		}
		used[slot.Index] = slot.ID
	}
	if len(used) != workers {
		t.Fatalf("used slots = %d, want %d", len(used), workers)
	}
}

func TestReleaseMiddleSlotKeepsOtherSlots(t *testing.T) {
	c := newCompactor(4, 2)
	first := mustRegister(t, c, "a", impl.DrawParams{})
	middle := mustRegister(t, c, "b", impl.DrawParams{})
	last := mustRegister(t, c, "c", impl.DrawParams{})
	if err := c.Release("b"); err != nil {
		t.Fatalf("Release(b) failed: %v", err)
	}
	reused := mustRegister(t, c, "d", impl.DrawParams{})
	if reused.Index != middle.Index || reused.Generation != middle.Generation+1 {
		t.Fatalf("reused slot = %+v, want index %d generation %d", reused, middle.Index, middle.Generation+1)
	}
	if got, ok := c.Lookup("a"); !ok || got.Index != first.Index || got.Generation != first.Generation {
		t.Fatalf("slot a changed after release of b: %+v, %v", got, ok)
	}
	if got, ok := c.Lookup("c"); !ok || got.Index != last.Index || got.Generation != last.Generation {
		t.Fatalf("slot c changed after release of b: %+v, %v", got, ok)
	}
}
