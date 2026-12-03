package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-09"
)

func newWeighter() *impl.SoftPityWeighter {
	return impl.NewSoftPityWeighter(impl.PityConfig{MaxGroups: 4, MaxMiss: 5, MaxWeight: 100})
}

func mustDeclare(t *testing.T, w *impl.SoftPityWeighter, groupID string, baseWeight, step int) impl.GroupState {
	t.Helper()
	group, err := w.DeclareGroup(groupID, baseWeight, step)
	if err != nil {
		t.Fatalf("DeclareGroup(%q, %d, %d) failed: %v", groupID, baseWeight, step, err)
	}
	return group
}

func mustGroup(t *testing.T, w *impl.SoftPityWeighter, groupID string) impl.GroupState {
	t.Helper()
	group, ok := w.GroupOf(groupID)
	if !ok {
		t.Fatalf("GroupOf(%q) not found", groupID)
	}
	return group
}

func TestDeclareGroupValidation(t *testing.T) {
	w := newWeighter()
	if _, err := w.DeclareGroup("  ", 10, 5); !errors.Is(err, impl.ErrInvalidGroup) {
		t.Fatalf("blank group error = %v, want ErrInvalidGroup", err)
	}
	if _, err := w.DeclareGroup("g-1", 0, 5); !errors.Is(err, impl.ErrInvalidWeight) {
		t.Fatalf("zero base weight error = %v, want ErrInvalidWeight", err)
	}
	if _, err := w.DeclareGroup("g-1", 101, 5); !errors.Is(err, impl.ErrInvalidWeight) {
		t.Fatalf("oversized base weight error = %v, want ErrInvalidWeight", err)
	}
	if _, err := w.DeclareGroup("g-1", 10, 0); !errors.Is(err, impl.ErrInvalidStep) {
		t.Fatalf("zero step error = %v, want ErrInvalidStep", err)
	}
	mustDeclare(t, w, "g-1", 10, 5)
	if _, err := w.DeclareGroup("g-1", 10, 5); !errors.Is(err, impl.ErrGroupExists) {
		t.Fatalf("duplicate group error = %v, want ErrGroupExists", err)
	}
	mustDeclare(t, w, "g-2", 10, 5)
	mustDeclare(t, w, "g-3", 10, 5)
	mustDeclare(t, w, "g-4", 10, 5)
	if _, err := w.DeclareGroup("g-5", 10, 5); !errors.Is(err, impl.ErrGroupLimit) {
		t.Fatalf("group limit error = %v, want ErrGroupLimit", err)
	}
}

func TestDeclareGroupDefaults(t *testing.T) {
	w := newWeighter()
	group := mustDeclare(t, w, "g-1", 12, 3)
	if group.Cap != 100 || group.Weight != 12 || group.MissStreak != 0 {
		t.Fatalf("new group = %+v, want cap 100 weight 12 streak 0", group)
	}
	if group.Draws != 0 || group.Hits != 0 {
		t.Fatalf("new group counters = %+v, want zero draws and hits", group)
	}
	if weight, ok := w.WeightOf("g-1"); !ok || weight != 12 {
		t.Fatalf("WeightOf = %d, %v; want 12, true", weight, ok)
	}
}

func TestMissRaisesWeightLinearly(t *testing.T) {
	w := newWeighter()
	mustDeclare(t, w, "g-1", 10, 5)
	for frame := int64(1); frame <= 4; frame++ {
		if _, err := w.OnMiss("g-1", frame); err != nil {
			t.Fatalf("OnMiss frame %d failed: %v", frame, err)
		}
	}
	group := mustGroup(t, w, "g-1")
	if group.MissStreak != 4 || group.Weight != 30 {
		t.Fatalf("after four misses = %+v, want streak 4 weight 30", group)
	}
}

func TestWeightClampedByGroupCap(t *testing.T) {
	w := newWeighter()
	mustDeclare(t, w, "g-1", 10, 5)
	mustDeclare(t, w, "g-2", 10, 5)
	if _, err := w.CapGroup("g-2", 20); err != nil {
		t.Fatalf("CapGroup failed: %v", err)
	}
	capped := mustGroup(t, w, "g-2")
	if capped.Cap != 20 || capped.Weight != 10 {
		t.Fatalf("capped group = %+v, want cap 20 weight 10", capped)
	}
	for frame := int64(1); frame <= 3; frame++ {
		if _, err := w.OnMiss("g-2", frame); err != nil {
			t.Fatalf("OnMiss frame %d failed: %v", frame, err)
		}
	}
	capped = mustGroup(t, w, "g-2")
	if capped.Weight != 20 {
		t.Fatalf("capped weight = %d, want 20", capped.Weight)
	}
}

func TestWeightClampedByConfigCeiling(t *testing.T) {
	w := newWeighter()
	mustDeclare(t, w, "g-1", 90, 5)
	for frame := int64(1); frame <= 4; frame++ {
		if _, err := w.OnMiss("g-1", frame); err != nil {
			t.Fatalf("OnMiss frame %d failed: %v", frame, err)
		}
	}
	group := mustGroup(t, w, "g-1")
	if group.Cap != 100 || group.Weight != 100 {
		t.Fatalf("ceiling group = %+v, want cap 100 weight 100", group)
	}
	if _, err := w.CapGroup("g-1", 101); !errors.Is(err, impl.ErrCapRange) {
		t.Fatalf("cap above ceiling error = %v, want ErrCapRange", err)
	}
	if _, err := w.CapGroup("g-1", 9); !errors.Is(err, impl.ErrCapRange) {
		t.Fatalf("cap below base error = %v, want ErrCapRange", err)
	}
	if _, err := w.CapGroup("g-missing", 50); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("cap unknown group error = %v, want ErrGroupNotFound", err)
	}
}

func TestHitResetsCounterAndWeight(t *testing.T) {
	w := newWeighter()
	mustDeclare(t, w, "g-1", 10, 5)
	for frame := int64(1); frame <= 3; frame++ {
		if _, err := w.OnMiss("g-1", frame); err != nil {
			t.Fatalf("OnMiss frame %d failed: %v", frame, err)
		}
	}
	if group := mustGroup(t, w, "g-1"); group.Weight != 25 {
		t.Fatalf("weight before hit = %d, want 25", group.Weight)
	}
	group, err := w.OnHit("g-1", 4)
	if err != nil {
		t.Fatalf("OnHit failed: %v", err)
	}
	if group.MissStreak != 0 || group.Weight != 10 || group.Hits != 1 {
		t.Fatalf("group after hit = %+v, want streak 0 weight 10 hits 1", group)
	}
}

func TestDrawMissAdvancesCounter(t *testing.T) {
	w := newWeighter()
	mustDeclare(t, w, "g-1", 10, 5)
	result, err := w.Draw("g-1", 1, 50)
	if err != nil {
		t.Fatalf("Draw failed: %v", err)
	}
	if result.Hit || result.Weight != 10 || result.Frame != 1 || result.Seq != 1 {
		t.Fatalf("draw result = %+v, want miss at weight 10 frame 1 seq 1", result)
	}
	group := mustGroup(t, w, "g-1")
	if group.MissStreak != 1 || group.Weight != 15 || group.Draws != 1 {
		t.Fatalf("group after miss = %+v, want streak 1 weight 15 draws 1", group)
	}
}

func TestDrawHitResetsCounter(t *testing.T) {
	w := newWeighter()
	mustDeclare(t, w, "g-1", 10, 5)
	for frame := int64(1); frame <= 3; frame++ {
		if _, err := w.OnMiss("g-1", frame); err != nil {
			t.Fatalf("OnMiss frame %d failed: %v", frame, err)
		}
	}
	result, err := w.Draw("g-1", 4, 0)
	if err != nil {
		t.Fatalf("Draw failed: %v", err)
	}
	if !result.Hit || result.Weight != 25 || result.Seq != 1 {
		t.Fatalf("draw result = %+v, want hit at weight 25", result)
	}
	group := mustGroup(t, w, "g-1")
	if group.MissStreak != 0 || group.Weight != 10 || group.Hits != 1 {
		t.Fatalf("group after hit = %+v, want streak 0 weight 10 hits 1", group)
	}
}

func TestDrawRollBoundaryAndInvalid(t *testing.T) {
	w := newWeighter()
	mustDeclare(t, w, "g-1", 10, 5)
	hit, err := w.Draw("g-1", 1, 9)
	if err != nil {
		t.Fatalf("boundary hit draw failed: %v", err)
	}
	if !hit.Hit {
		t.Fatalf("roll 9 at weight 10 = %+v, want hit", hit)
	}
	miss, err := w.Draw("g-1", 2, 10)
	if err != nil {
		t.Fatalf("boundary miss draw failed: %v", err)
	}
	if miss.Hit {
		t.Fatalf("roll 10 at weight 10 = %+v, want miss", miss)
	}
	if _, err := w.Draw("g-1", 3, 100); !errors.Is(err, impl.ErrInvalidRoll) {
		t.Fatalf("roll 100 error = %v, want ErrInvalidRoll", err)
	}
	if _, err := w.Draw("g-1", 3, -1); !errors.Is(err, impl.ErrInvalidRoll) {
		t.Fatalf("roll -1 error = %v, want ErrInvalidRoll", err)
	}
	if _, err := w.Draw("g-missing", 4, 0); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown group draw error = %v, want ErrGroupNotFound", err)
	}
}

func TestFrameOrderRejected(t *testing.T) {
	w := newWeighter()
	mustDeclare(t, w, "g-1", 10, 5)
	if _, err := w.OnMiss("g-1", 5); err != nil {
		t.Fatalf("OnMiss frame 5 failed: %v", err)
	}
	if _, err := w.OnMiss("g-1", 4); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backwards frame error = %v, want ErrFrameOrder", err)
	}
	group := mustGroup(t, w, "g-1")
	if group.MissStreak != 1 || group.Weight != 15 {
		t.Fatalf("group after rejected frame = %+v, want streak 1 weight 15", group)
	}
	if _, err := w.OnMiss("g-1", 5); err != nil {
		t.Fatalf("same frame miss failed: %v", err)
	}
	if group = mustGroup(t, w, "g-1"); group.MissStreak != 2 {
		t.Fatalf("streak after same frame = %d, want 2", group.MissStreak)
	}
}

func TestGroupsKeepIndependentCounters(t *testing.T) {
	w := newWeighter()
	mustDeclare(t, w, "g-a", 10, 5)
	mustDeclare(t, w, "g-b", 20, 7)
	for frame := int64(1); frame <= 3; frame++ {
		if _, err := w.OnMiss("g-a", frame); err != nil {
			t.Fatalf("OnMiss g-a frame %d failed: %v", frame, err)
		}
	}
	groupA := mustGroup(t, w, "g-a")
	groupB := mustGroup(t, w, "g-b")
	if groupA.Weight != 25 || groupA.MissStreak != 3 {
		t.Fatalf("group a = %+v, want weight 25 streak 3", groupA)
	}
	if groupB.Weight != 20 || groupB.MissStreak != 0 {
		t.Fatalf("group b = %+v, want untouched weight 20 streak 0", groupB)
	}
	if _, err := w.OnHit("g-a", 4); err != nil {
		t.Fatalf("OnHit g-a failed: %v", err)
	}
	if groupB = mustGroup(t, w, "g-b"); groupB.Weight != 20 || groupB.Hits != 0 {
		t.Fatalf("group b after g-a hit = %+v, want untouched", groupB)
	}
}

func TestMissStreakCapped(t *testing.T) {
	w := newWeighter()
	mustDeclare(t, w, "g-1", 10, 5)
	for frame := int64(1); frame <= 8; frame++ {
		if _, err := w.OnMiss("g-1", frame); err != nil {
			t.Fatalf("OnMiss frame %d failed: %v", frame, err)
		}
	}
	group := mustGroup(t, w, "g-1")
	if group.MissStreak != 5 || group.Weight != 35 {
		t.Fatalf("capped streak group = %+v, want streak 5 weight 35", group)
	}
}

func TestGroupsSortedAndLookup(t *testing.T) {
	w := newWeighter()
	mustDeclare(t, w, "g-c", 10, 5)
	mustDeclare(t, w, "g-a", 10, 5)
	mustDeclare(t, w, "g-b", 10, 5)
	groups := w.Groups()
	if len(groups) != 3 {
		t.Fatalf("groups = %d, want 3", len(groups))
	}
	want := []string{"g-a", "g-b", "g-c"}
	for i := range want {
		if groups[i].GroupID != want[i] {
			t.Fatalf("group order = %q at %d, want %q", groups[i].GroupID, i, want[i])
		}
	}
	if _, ok := w.GroupOf("g-missing"); ok {
		t.Fatalf("GroupOf(g-missing) found, want missing")
	}
	if _, ok := w.WeightOf("g-missing"); ok {
		t.Fatalf("WeightOf(g-missing) found, want missing")
	}
}

func TestSnapshotRestoreKeepsStreaks(t *testing.T) {
	w := newWeighter()
	mustDeclare(t, w, "g-1", 10, 5)
	for frame := int64(1); frame <= 4; frame++ {
		if _, err := w.OnMiss("g-1", frame); err != nil {
			t.Fatalf("OnMiss frame %d failed: %v", frame, err)
		}
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newWeighter()
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	group := mustGroup(t, other, "g-1")
	if group.MissStreak != 4 || group.Weight != 30 {
		t.Fatalf("restored group = %+v, want streak 4 weight 30", group)
	}
	if _, err := other.OnMiss("g-1", 3); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("restored frame order error = %v, want ErrFrameOrder", err)
	}
	if _, err := other.OnMiss("g-1", 5); err != nil {
		t.Fatalf("OnMiss after restore failed: %v", err)
	}
	if err := other.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if group, ok := other.GroupOf("g-1"); !ok || group.MissStreak != 5 {
		t.Fatalf("group lost after rejected restore: %+v, %v", group, ok)
	}
}

func TestConcurrentDeclareGroup(t *testing.T) {
	w := newWeighter()
	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = w.DeclareGroup("g-1", 10, 5)
		}(i)
	}
	wg.Wait()
	success := 0
	for i, err := range errs {
		switch {
		case err == nil:
			success++
		case !errors.Is(err, impl.ErrGroupExists):
			t.Fatalf("worker %d error = %v, want nil or ErrGroupExists", i, err)
		}
	}
	if success != 1 {
		t.Fatalf("successful declares = %d, want 1", success)
	}
	if groups := w.Groups(); len(groups) != 1 {
		t.Fatalf("groups after concurrent declare = %d, want 1", len(groups))
	}
}
