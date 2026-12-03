package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-19"
)

func newBuffModuleWith(t *testing.T, cfg impl.BuffConfig) *impl.BuffStackArbiter {
	t.Helper()
	a, err := impl.NewBuffStackArbiter(cfg)
	if err != nil {
		t.Fatalf("NewBuffStackArbiter() error = %v", err)
	}
	return a
}

func newBuffModule(t *testing.T) *impl.BuffStackArbiter {
	t.Helper()
	return newBuffModuleWith(t, impl.BuffConfig{
		MaxTargets:  4,
		MaxLayers:   3,
		MinDuration: 1,
		MaxDuration: 50,
	})
}

func addTarget(t *testing.T, a *impl.BuffStackArbiter, targetID string) impl.TargetState {
	t.Helper()
	target, err := a.RegisterTarget(targetID)
	if err != nil {
		t.Fatalf("RegisterTarget(%q) error = %v", targetID, err)
	}
	return target
}

func applyBuff(t *testing.T, a *impl.BuffStackArbiter, targetID, sourceID, buffID string, duration int, tick int64) impl.LayerRecord {
	t.Helper()
	layer, err := a.ApplyBuff(targetID, sourceID, buffID, duration, tick)
	if err != nil {
		t.Fatalf("ApplyBuff(%q, %q, %q, %d, %d) error = %v", targetID, sourceID, buffID, duration, tick, err)
	}
	return layer
}

func TestRegisterTargetValidation(t *testing.T) {
	a := newBuffModule(t)
	if _, err := a.RegisterTarget("  "); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("blank target error = %v, want ErrInvalidTarget", err)
	}
	target := addTarget(t, a, "tgt-a")
	if target.Layers != 0 || target.TotalApplied != 0 || target.LastTick != 0 {
		t.Fatalf("new target = %+v, want empty stack at tick 0", target)
	}
	if _, err := a.RegisterTarget("tgt-a"); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("duplicate target error = %v, want ErrTargetExists", err)
	}
	if got, ok := a.TargetStateOf("tgt-a"); !ok || got.Layers != 0 {
		t.Fatalf("TargetStateOf(tgt-a) = %+v, %v; want empty stack", got, ok)
	}
	limited := newBuffModuleWith(t, impl.BuffConfig{MaxTargets: 1, MaxLayers: 2, MinDuration: 1, MaxDuration: 50})
	addTarget(t, limited, "only")
	if _, err := limited.RegisterTarget("second"); !errors.Is(err, impl.ErrTargetLimit) {
		t.Fatalf("target over limit error = %v, want ErrTargetLimit", err)
	}
}

func TestApplyBuffCreatesLayer(t *testing.T) {
	a := newBuffModule(t)
	addTarget(t, a, "tgt-a")
	layer := applyBuff(t, a, "tgt-a", "src-a", "buff-x", 10, 100)
	if layer.Layer != 1 || layer.Remaining != 10 || layer.ExpiresAt != 110 || layer.State != impl.LayerApplied {
		t.Fatalf("applied layer = %+v, want layer 1 remaining 10 expiring 110", layer)
	}
	view := a.LayerView("tgt-a")
	if len(view) != 1 || view[0].SourceID != "src-a" || view[0].BuffID != "buff-x" {
		t.Fatalf("LayerView = %+v, want one src-a layer", view)
	}
	target, ok := a.TargetStateOf("tgt-a")
	if !ok || target.Layers != 1 || target.TotalApplied != 1 || target.LastTick != 100 {
		t.Fatalf("target after apply = %+v, %v; want one layer at tick 100", target, ok)
	}
}

func TestApplyBuffValidation(t *testing.T) {
	a := newBuffModule(t)
	if _, err := a.ApplyBuff("tgt-missing", "src-a", "buff-x", 10, 100); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("unknown target error = %v, want ErrTargetNotFound", err)
	}
	addTarget(t, a, "tgt-a")
	if _, err := a.ApplyBuff("tgt-a", " ", "buff-x", 10, 100); !errors.Is(err, impl.ErrInvalidSource) {
		t.Fatalf("blank source error = %v, want ErrInvalidSource", err)
	}
	if _, err := a.ApplyBuff("tgt-a", "src-a", " ", 10, 100); !errors.Is(err, impl.ErrInvalidBuff) {
		t.Fatalf("blank buff error = %v, want ErrInvalidBuff", err)
	}
	if _, err := a.ApplyBuff("tgt-a", "src-a", "buff-x", 0, 100); !errors.Is(err, impl.ErrDurationRange) {
		t.Fatalf("zero duration error = %v, want ErrDurationRange", err)
	}
	if _, err := a.ApplyBuff("tgt-a", "src-a", "buff-x", 51, 100); !errors.Is(err, impl.ErrDurationRange) {
		t.Fatalf("oversized duration error = %v, want ErrDurationRange", err)
	}
	if _, err := a.ApplyBuff("tgt-a", "src-a", "buff-x", 10, -1); !errors.Is(err, impl.ErrInvalidTick) {
		t.Fatalf("negative tick error = %v, want ErrInvalidTick", err)
	}
	applyBuff(t, a, "tgt-a", "src-a", "buff-x", 10, 100)
	if _, err := a.ApplyBuff("tgt-a", "src-a", "buff-x", 10, 90); !errors.Is(err, impl.ErrTickRegress) {
		t.Fatalf("backward tick error = %v, want ErrTickRegress", err)
	}
	if got := a.LayerView("tgt-a"); len(got) != 1 {
		t.Fatalf("layers after rejected apply = %d, want 1", len(got))
	}
}

func TestSameSourceApplyDoesNotStack(t *testing.T) {
	a := newBuffModule(t)
	addTarget(t, a, "tgt-a")
	applyBuff(t, a, "tgt-a", "src-a", "buff-x", 10, 100)
	second := applyBuff(t, a, "tgt-a", "src-a", "buff-x", 10, 105)
	if second.State != impl.LayerRefreshed || second.Layer != 1 || second.ExpiresAt != 115 {
		t.Fatalf("refreshed layer = %+v, want layer 1 refreshed to 115", second)
	}
	view := a.LayerView("tgt-a")
	if len(view) != 1 {
		t.Fatalf("LayerView length = %d, want 1 layer for one source", len(view))
	}
	target, ok := a.TargetStateOf("tgt-a")
	if !ok || target.Layers != 1 || target.TotalApplied != 2 {
		t.Fatalf("target after refresh = %+v, %v; want one layer and two applications", target, ok)
	}
}

func TestForeignSourceStacks(t *testing.T) {
	a := newBuffModule(t)
	addTarget(t, a, "tgt-a")
	applyBuff(t, a, "tgt-a", "src-a", "buff-x", 10, 100)
	second := applyBuff(t, a, "tgt-a", "src-b", "buff-x", 20, 100)
	if second.Layer != 2 || second.ExpiresAt != 120 || second.State != impl.LayerApplied {
		t.Fatalf("foreign layer = %+v, want layer 2 expiring 120", second)
	}
	view := a.LayerView("tgt-a")
	if len(view) != 2 || view[0].SourceID != "src-a" || view[1].SourceID != "src-b" {
		t.Fatalf("LayerView = %+v, want src-a then src-b", view)
	}
	if view[0].Layer != 1 || view[1].Layer != 2 {
		t.Fatalf("layer indexes = %d %d, want 1 2", view[0].Layer, view[1].Layer)
	}
}

func TestLayerCapRejectsNewSource(t *testing.T) {
	a := newBuffModule(t)
	addTarget(t, a, "tgt-a")
	applyBuff(t, a, "tgt-a", "src-a", "buff-x", 10, 100)
	applyBuff(t, a, "tgt-a", "src-b", "buff-x", 10, 100)
	applyBuff(t, a, "tgt-a", "src-c", "buff-x", 10, 100)
	if _, err := a.ApplyBuff("tgt-a", "src-d", "buff-x", 10, 100); !errors.Is(err, impl.ErrLayerLimit) {
		t.Fatalf("fourth source error = %v, want ErrLayerLimit", err)
	}
	if got := a.LayerView("tgt-a"); len(got) != 3 {
		t.Fatalf("layers at cap = %d, want 3", len(got))
	}
	refreshed := applyBuff(t, a, "tgt-a", "src-a", "buff-x", 10, 101)
	if refreshed.Layer != 1 || refreshed.State != impl.LayerRefreshed {
		t.Fatalf("refresh at cap = %+v, want layer 1 refreshed", refreshed)
	}
	if got := a.LayerView("tgt-a"); len(got) != 3 {
		t.Fatalf("layers after refresh at cap = %d, want 3", len(got))
	}
}

func TestRefreshSameSourceRequiresExisting(t *testing.T) {
	a := newBuffModule(t)
	addTarget(t, a, "tgt-a")
	if _, err := a.RefreshSameSource("tgt-a", "src-a", "buff-x", 10, 100); !errors.Is(err, impl.ErrSourceNotFound) {
		t.Fatalf("missing source error = %v, want ErrSourceNotFound", err)
	}
	applyBuff(t, a, "tgt-a", "src-a", "buff-x", 5, 100)
	refreshed, err := a.RefreshSameSource("tgt-a", "src-a", "buff-x", 20, 100)
	if err != nil {
		t.Fatalf("RefreshSameSource() error = %v", err)
	}
	if refreshed.State != impl.LayerRefreshed || refreshed.ExpiresAt != 120 || refreshed.Layer != 1 {
		t.Fatalf("refreshed layer = %+v, want layer 1 expiring 120", refreshed)
	}
	if got := a.LayerView("tgt-a"); len(got) != 1 {
		t.Fatalf("layers after refresh = %d, want 1", len(got))
	}
}

func TestStackForeignRejectsDuplicate(t *testing.T) {
	a := newBuffModule(t)
	addTarget(t, a, "tgt-a")
	applyBuff(t, a, "tgt-a", "src-a", "buff-x", 10, 100)
	if _, err := a.StackForeign("tgt-a", "src-a", "buff-x", 10, 100); !errors.Is(err, impl.ErrDuplicateSource) {
		t.Fatalf("duplicate foreign error = %v, want ErrDuplicateSource", err)
	}
	stacked, err := a.StackForeign("tgt-a", "src-b", "buff-x", 15, 100)
	if err != nil {
		t.Fatalf("StackForeign() error = %v", err)
	}
	if stacked.State != impl.LayerStacked || stacked.Layer != 2 || stacked.ExpiresAt != 115 {
		t.Fatalf("stacked layer = %+v, want layer 2 stacked to 115", stacked)
	}
}

func TestExpireRemovesEarliestFirst(t *testing.T) {
	a := newBuffModule(t)
	addTarget(t, a, "tgt-a")
	applyBuff(t, a, "tgt-a", "src-a", "buff-x", 5, 0)
	applyBuff(t, a, "tgt-a", "src-b", "buff-x", 10, 0)
	applyBuff(t, a, "tgt-a", "src-c", "buff-x", 15, 0)
	result, err := a.ExpireTick("tgt-a", 6)
	if err != nil {
		t.Fatalf("ExpireTick(6) error = %v", err)
	}
	if result.Expired != 1 || len(result.Layers) != 1 || result.Layers[0].SourceID != "src-a" {
		t.Fatalf("expire result = %+v, want only src-a", result)
	}
	if result.Layers[0].State != impl.LayerExpired || result.Remaining != 2 {
		t.Fatalf("expire result = %+v, want expired layer and two remaining", result)
	}
	view := a.LayerView("tgt-a")
	if len(view) != 2 || view[0].SourceID != "src-b" || view[1].SourceID != "src-c" {
		t.Fatalf("LayerView after expire = %+v, want src-b then src-c", view)
	}
	if view[0].Layer != 1 || view[1].Layer != 2 || view[0].Remaining != 4 || view[1].Remaining != 9 {
		t.Fatalf("renumbered layers = %+v, want 1/2 with remaining 4/9", view)
	}
	late, err := a.ExpireTick("tgt-a", 15)
	if err != nil {
		t.Fatalf("ExpireTick(15) error = %v", err)
	}
	if late.Expired != 2 || late.Layers[0].SourceID != "src-b" || late.Layers[1].SourceID != "src-c" {
		t.Fatalf("late expire = %+v, want src-b then src-c", late)
	}
	if got := a.LayerView("tgt-a"); len(got) != 0 {
		t.Fatalf("layers after full expire = %d, want 0", len(got))
	}
}

func TestExpireKeepsRemainingAccurate(t *testing.T) {
	a := newBuffModule(t)
	addTarget(t, a, "tgt-a")
	applyBuff(t, a, "tgt-a", "src-a", "buff-x", 10, 100)
	result, err := a.ExpireTick("tgt-a", 102)
	if err != nil {
		t.Fatalf("ExpireTick(102) error = %v", err)
	}
	if result.Expired != 0 || len(result.Layers) != 0 || result.Remaining != 1 {
		t.Fatalf("expire result = %+v, want nothing expired with one remaining", result)
	}
	view := a.LayerView("tgt-a")
	if len(view) != 1 || view[0].Remaining != 8 {
		t.Fatalf("layer after tick advance = %+v, want remaining 8", view)
	}
	applyBuff(t, a, "tgt-a", "src-b", "buff-x", 5, 103)
	late, err := a.ExpireTick("tgt-a", 108)
	if err != nil {
		t.Fatalf("ExpireTick(108) error = %v", err)
	}
	if late.Expired != 1 || late.Layers[0].SourceID != "src-b" {
		t.Fatalf("expire at 108 = %+v, want only src-b", late)
	}
	view = a.LayerView("tgt-a")
	if len(view) != 1 || view[0].SourceID != "src-a" || view[0].Remaining != 2 {
		t.Fatalf("surviving layer = %+v, want src-a with remaining 2", view)
	}
}

func TestTickRegressRejected(t *testing.T) {
	a := newBuffModule(t)
	addTarget(t, a, "tgt-a")
	applyBuff(t, a, "tgt-a", "src-a", "buff-x", 10, 100)
	if _, err := a.ApplyBuff("tgt-a", "src-b", "buff-x", 10, 90); !errors.Is(err, impl.ErrTickRegress) {
		t.Fatalf("apply with backward tick error = %v, want ErrTickRegress", err)
	}
	if _, err := a.ExpireTick("tgt-a", 90); !errors.Is(err, impl.ErrTickRegress) {
		t.Fatalf("expire with backward tick error = %v, want ErrTickRegress", err)
	}
	if _, err := a.Dispel("tgt-a", 1, 90); !errors.Is(err, impl.ErrTickRegress) {
		t.Fatalf("dispel with backward tick error = %v, want ErrTickRegress", err)
	}
	if got := a.LayerView("tgt-a"); len(got) != 1 || got[0].ExpiresAt != 110 {
		t.Fatalf("stack after rejected ticks = %+v, want unchanged layer", got)
	}
}

func TestDispelRemovesFromLastBackward(t *testing.T) {
	a := newBuffModule(t)
	addTarget(t, a, "tgt-a")
	applyBuff(t, a, "tgt-a", "src-a", "buff-x", 10, 0)
	applyBuff(t, a, "tgt-a", "src-b", "buff-x", 20, 0)
	applyBuff(t, a, "tgt-a", "src-c", "buff-x", 30, 0)
	result, err := a.Dispel("tgt-a", 2, 5)
	if err != nil {
		t.Fatalf("Dispel(2, 5) error = %v", err)
	}
	if result.Dispelled != 2 || len(result.Layers) != 2 {
		t.Fatalf("dispel result = %+v, want two removed", result)
	}
	if result.Layers[0].SourceID != "src-c" || result.Layers[1].SourceID != "src-b" {
		t.Fatalf("dispel order = %+v, want src-c then src-b", result.Layers)
	}
	if result.Remaining != 1 {
		t.Fatalf("remaining after dispel = %d, want 1", result.Remaining)
	}
	view := a.LayerView("tgt-a")
	if len(view) != 1 || view[0].SourceID != "src-a" || view[0].Layer != 1 || view[0].Remaining != 5 {
		t.Fatalf("stack after dispel = %+v, want src-a at layer 1 remaining 5", view)
	}
	all, err := a.Dispel("tgt-a", 5, 5)
	if err != nil {
		t.Fatalf("Dispel(5, 5) error = %v", err)
	}
	if all.Dispelled != 1 || all.Remaining != 0 {
		t.Fatalf("oversized dispel = %+v, want one removed and empty stack", all)
	}
}

func TestDispelValidation(t *testing.T) {
	a := newBuffModule(t)
	if _, err := a.Dispel("tgt-missing", 1, 0); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("unknown target error = %v, want ErrTargetNotFound", err)
	}
	addTarget(t, a, "tgt-a")
	if _, err := a.Dispel("tgt-a", 0, 0); !errors.Is(err, impl.ErrInvalidCount) {
		t.Fatalf("zero count error = %v, want ErrInvalidCount", err)
	}
	if _, err := a.Dispel("tgt-a", -1, 0); !errors.Is(err, impl.ErrInvalidCount) {
		t.Fatalf("negative count error = %v, want ErrInvalidCount", err)
	}
	empty, err := a.Dispel("tgt-a", 3, 0)
	if err != nil {
		t.Fatalf("dispel empty stack error = %v", err)
	}
	if empty.Dispelled != 0 || empty.Remaining != 0 || len(empty.Layers) != 0 {
		t.Fatalf("empty dispel = %+v, want nothing removed", empty)
	}
}

func TestConcurrentDistinctSourcesKeepOneStack(t *testing.T) {
	a := newBuffModuleWith(t, impl.BuffConfig{
		MaxTargets:  2,
		MaxLayers:   8,
		MinDuration: 1,
		MaxDuration: 50,
	})
	addTarget(t, a, "tgt-a")
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := a.ApplyBuff("tgt-a", "src-"+string(rune('a'+index)), "buff-x", 10, 50)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ApplyBuff error = %v", err)
		}
	}
	view := a.LayerView("tgt-a")
	if len(view) != workers {
		t.Fatalf("layers = %d, want %d", len(view), workers)
	}
	seen := make(map[string]bool)
	for i, layer := range view {
		if layer.Layer != i+1 {
			t.Fatalf("layer %d index = %d, want %d", i, layer.Layer, i+1)
		}
		if seen[layer.SourceID] {
			t.Fatalf("source %q appears twice", layer.SourceID)
		}
		seen[layer.SourceID] = true
	}
}

func TestSnapshotRestoreKeepsLayersAndLastTick(t *testing.T) {
	a := newBuffModuleWith(t, impl.BuffConfig{
		MaxTargets:  2,
		MaxLayers:   4,
		MinDuration: 1,
		MaxDuration: 50,
	})
	addTarget(t, a, "tgt-a")
	applyBuff(t, a, "tgt-a", "src-a", "buff-x", 10, 100)
	applyBuff(t, a, "tgt-a", "src-b", "buff-x", 20, 100)
	applyBuff(t, a, "tgt-a", "src-c", "buff-x", 30, 100)
	if _, err := a.ExpireTick("tgt-a", 105); err != nil {
		t.Fatalf("ExpireTick(105) error = %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	restored := newBuffModuleWith(t, impl.BuffConfig{
		MaxTargets:  2,
		MaxLayers:   4,
		MinDuration: 1,
		MaxDuration: 50,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	view := restored.LayerView("tgt-a")
	if len(view) != 3 {
		t.Fatalf("restored layers = %d, want 3", len(view))
	}
	wantRemaining := []int{5, 15, 25}
	for i, layer := range view {
		if layer.Remaining != wantRemaining[i] {
			t.Fatalf("restored layer %d remaining = %d, want %d", i, layer.Remaining, wantRemaining[i])
		}
	}
	if _, err := restored.ExpireTick("tgt-a", 104); !errors.Is(err, impl.ErrTickRegress) {
		t.Fatalf("restored backward tick error = %v, want ErrTickRegress", err)
	}
	if _, err := restored.ApplyBuff("tgt-a", "src-d", "buff-x", 5, 106); err != nil {
		t.Fatalf("restored ApplyBuff() error = %v", err)
	}
	if got := restored.LayerView("tgt-a"); len(got) != 4 {
		t.Fatalf("layers after restored apply = %d, want 4", len(got))
	}
	if err := restored.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.LayerView("tgt-a"); len(got) != 4 {
		t.Fatalf("layers after bad restore = %d, want 4", len(got))
	}
}
