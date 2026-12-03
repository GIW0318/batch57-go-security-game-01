package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-10"
)

func newPlanner(maxTargets, maxSlots int) *impl.RenderTargetAliasPlanner {
	return impl.NewRenderTargetAliasPlanner(impl.AliasConfig{MaxTargets: maxTargets, MaxSlots: maxSlots})
}

func declareTarget(t *testing.T, p *impl.RenderTargetAliasPlanner, name string, width, height int, format string, firstPass, lastPass int, reserved bool) impl.TargetDecl {
	t.Helper()
	target, err := p.DeclareTarget(name, width, height, format, firstPass, lastPass, reserved)
	if err != nil {
		t.Fatalf("DeclareTarget(%q, %dx%d, %q, %d, %d, %v) failed: %v", name, width, height, format, firstPass, lastPass, reserved, err)
	}
	return target
}

func mustPlan(t *testing.T, p *impl.RenderTargetAliasPlanner) impl.AliasPlan {
	t.Helper()
	plan, err := p.Plan()
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	return plan
}

func mustAssign(t *testing.T, p *impl.RenderTargetAliasPlanner, target string, version int) impl.Binding {
	t.Helper()
	binding, err := p.Assign(target, version)
	if err != nil {
		t.Fatalf("Assign(%q, %d) failed: %v", target, version, err)
	}
	return binding
}

func mustTarget(t *testing.T, p *impl.RenderTargetAliasPlanner, name string) impl.TargetDecl {
	t.Helper()
	target, ok := p.TargetOf(name)
	if !ok {
		t.Fatalf("TargetOf(%q) not found", name)
	}
	return target
}

func planSlot(t *testing.T, plan impl.AliasPlan, target string) int {
	t.Helper()
	for _, assignment := range plan.Assignments {
		if assignment.Target == target {
			return assignment.Slot
		}
	}
	t.Fatalf("target %q missing from plan %+v", target, plan)
	return 0
}

func TestDeclareTargetValidation(t *testing.T) {
	p := newPlanner(8, 8)
	cfg := p.Config()
	if cfg.MaxTargets != 8 || cfg.MaxSlots != 8 {
		t.Fatalf("Config = %+v, want 8 targets and 8 slots", cfg)
	}
	if _, err := p.DeclareTarget("", 64, 64, "rgba8", 1, 2, false); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("blank name error = %v, want ErrInvalidTarget", err)
	}
	if _, err := p.DeclareTarget("t", 0, 64, "rgba8", 1, 2, false); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("zero width error = %v, want ErrInvalidTarget", err)
	}
	if _, err := p.DeclareTarget("t", 64, 0, "rgba8", 1, 2, false); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("zero height error = %v, want ErrInvalidTarget", err)
	}
	if _, err := p.DeclareTarget("t", 64, 64, " ", 1, 2, false); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("blank format error = %v, want ErrInvalidTarget", err)
	}
	if _, err := p.DeclareTarget("t", 64, 64, "rgba8", 0, 2, false); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("zero first pass error = %v, want ErrInvalidTarget", err)
	}
	if _, err := p.DeclareTarget("t", 64, 64, "rgba8", 3, 2, false); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("reversed pass range error = %v, want ErrInvalidTarget", err)
	}
	target := declareTarget(t, p, "t", 64, 64, "rgba8", 1, 2, false)
	if target.FirstPass != 1 || target.LastPass != 2 || target.Reserved {
		t.Fatalf("declared target = %+v, want passes 1..2", target)
	}
	if _, err := p.DeclareTarget("t", 32, 32, "rgba8", 4, 5, false); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("duplicate target error = %v, want ErrTargetExists", err)
	}

	limited := newPlanner(1, 4)
	declareTarget(t, limited, "only", 64, 64, "rgba8", 1, 2, false)
	if _, err := limited.DeclareTarget("second", 64, 64, "rgba8", 4, 5, false); !errors.Is(err, impl.ErrTargetLimit) {
		t.Fatalf("target over limit error = %v, want ErrTargetLimit", err)
	}
}

func TestPlanSingleTarget(t *testing.T) {
	p := newPlanner(8, 8)
	declareTarget(t, p, "albedo", 64, 64, "rgba8", 1, 2, false)
	plan := mustPlan(t, p)
	if plan.Version < 1 || plan.Slots != 1 || len(plan.Assignments) != 1 {
		t.Fatalf("plan = %+v, want one slot and one assignment", plan)
	}
	if slot := planSlot(t, plan, "albedo"); slot != 1 {
		t.Fatalf("albedo slot = %d, want 1", slot)
	}
	binding := mustAssign(t, p, "albedo", plan.Version)
	if binding.Slot != 1 || binding.Version != plan.Version || binding.Frame != 1 {
		t.Fatalf("binding = %+v, want slot 1 version %d frame 1", binding, plan.Version)
	}
	stored, ok := p.BindingOf("albedo")
	if !ok || stored != binding {
		t.Fatalf("BindingOf(albedo) = %+v, %v; want %+v", stored, ok, binding)
	}
	if target := mustTarget(t, p, "albedo"); target.Width != 64 || target.Format != "rgba8" {
		t.Fatalf("TargetOf(albedo) = %+v, want 64x64 rgba8", target)
	}
}

func TestDisjointTargetsShareSlot(t *testing.T) {
	p := newPlanner(8, 8)
	declareTarget(t, p, "a", 128, 128, "rgba8", 1, 2, false)
	declareTarget(t, p, "b", 128, 128, "rgba8", 4, 5, false)
	plan := mustPlan(t, p)
	if plan.Slots != 1 {
		t.Fatalf("plan slots = %d, want 1 shared slot", plan.Slots)
	}
	if planSlot(t, plan, "a") != 1 || planSlot(t, plan, "b") != 1 {
		t.Fatalf("assignments = %+v, want both in slot 1", plan.Assignments)
	}
	mustAssign(t, p, "a", plan.Version)
	if binding := mustAssign(t, p, "b", plan.Version); binding.Slot != 1 {
		t.Fatalf("b binding = %+v, want slot 1", binding)
	}
}

func TestOverlappingTargetsSeparateSlots(t *testing.T) {
	p := newPlanner(8, 8)
	declareTarget(t, p, "a", 128, 128, "rgba8", 1, 4, false)
	declareTarget(t, p, "b", 128, 128, "rgba8", 3, 6, false)
	plan := mustPlan(t, p)
	if plan.Slots != 2 {
		t.Fatalf("plan slots = %d, want 2", plan.Slots)
	}
	if planSlot(t, plan, "a") == planSlot(t, plan, "b") {
		t.Fatalf("overlapping targets share slot %d, want separate slots", planSlot(t, plan, "a"))
	}
}

func TestIncompatibleFormatOrSizeSeparate(t *testing.T) {
	p := newPlanner(8, 8)
	declareTarget(t, p, "a", 64, 64, "rgba8", 1, 2, false)
	declareTarget(t, p, "b", 64, 64, "bgra8", 4, 5, false)
	declareTarget(t, p, "c", 128, 64, "rgba8", 4, 5, false)
	plan := mustPlan(t, p)
	if plan.Slots != 3 {
		t.Fatalf("plan slots = %d, want 3", plan.Slots)
	}
	slotA := planSlot(t, plan, "a")
	slotB := planSlot(t, plan, "b")
	slotC := planSlot(t, plan, "c")
	if slotA == slotB || slotA == slotC || slotB == slotC {
		t.Fatalf("slots = %d, %d, %d; want all different", slotA, slotB, slotC)
	}
}

func TestReservedTargetExclusive(t *testing.T) {
	p := newPlanner(8, 8)
	declareTarget(t, p, "anchor", 64, 64, "rgba8", 1, 2, true)
	declareTarget(t, p, "b", 64, 64, "rgba8", 4, 5, false)
	declareTarget(t, p, "c", 64, 64, "rgba8", 6, 7, false)
	plan := mustPlan(t, p)
	if plan.Slots != 2 {
		t.Fatalf("plan slots = %d, want 2", plan.Slots)
	}
	if planSlot(t, plan, "anchor") != 1 {
		t.Fatalf("reserved slot = %d, want 1", planSlot(t, plan, "anchor"))
	}
	if planSlot(t, plan, "b") != 2 {
		t.Fatalf("b slot = %d, want 2 (reserved slot cannot be shared)", planSlot(t, plan, "b"))
	}
	if planSlot(t, plan, "c") != 2 {
		t.Fatalf("c slot = %d, want 2 (reuse after b)", planSlot(t, plan, "c"))
	}
}

func TestDeclareInvalidatesPlanVersion(t *testing.T) {
	p := newPlanner(8, 8)
	declareTarget(t, p, "a", 64, 64, "rgba8", 1, 2, false)
	first := mustPlan(t, p)
	declareTarget(t, p, "b", 64, 64, "rgba8", 4, 5, false)
	second := mustPlan(t, p)
	if second.Version <= first.Version {
		t.Fatalf("plan version after declare = %d, want above %d", second.Version, first.Version)
	}
	if _, err := p.Assign("a", first.Version); !errors.Is(err, impl.ErrStalePlan) {
		t.Fatalf("assign with old version error = %v, want ErrStalePlan", err)
	}
	if _, ok := p.BindingOf("a"); ok {
		t.Fatalf("BindingOf(a) found after stale assign, want none")
	}
	mustAssign(t, p, "a", second.Version)
	if err := p.RemoveTarget("b"); err != nil {
		t.Fatalf("RemoveTarget(b) failed: %v", err)
	}
	third := mustPlan(t, p)
	if third.Version <= second.Version {
		t.Fatalf("plan version after remove = %d, want above %d", third.Version, second.Version)
	}
	if _, ok := p.TargetOf("b"); ok {
		t.Fatalf("TargetOf(b) found after removal")
	}
	if _, err := p.Assign("a", second.Version); !errors.Is(err, impl.ErrStalePlan) {
		t.Fatalf("assign after removal error = %v, want ErrStalePlan", err)
	}
}

func TestPassGraphChangeInvalidatesPlanVersion(t *testing.T) {
	p := newPlanner(8, 8)
	declareTarget(t, p, "a", 64, 64, "rgba8", 1, 2, false)
	first := mustPlan(t, p)
	version, err := p.UpdatePassGraph([]int{1, 2, 3, 4, 5, 6})
	if err != nil {
		t.Fatalf("UpdatePassGraph failed: %v", err)
	}
	if version <= first.Version {
		t.Fatalf("version after pass graph = %d, want above %d", version, first.Version)
	}
	if _, err := p.Assign("a", first.Version); !errors.Is(err, impl.ErrStalePlan) {
		t.Fatalf("assign with stale version error = %v, want ErrStalePlan", err)
	}
	if _, err := p.UpdatePassGraph(nil); !errors.Is(err, impl.ErrInvalidPassGraph) {
		t.Fatalf("empty pass graph error = %v, want ErrInvalidPassGraph", err)
	}
	if _, err := p.UpdatePassGraph([]int{1, 1}); !errors.Is(err, impl.ErrInvalidPassGraph) {
		t.Fatalf("duplicate pass error = %v, want ErrInvalidPassGraph", err)
	}
	if _, err := p.UpdatePassGraph([]int{0, 1}); !errors.Is(err, impl.ErrInvalidPassGraph) {
		t.Fatalf("zero pass error = %v, want ErrInvalidPassGraph", err)
	}
	plan := mustPlan(t, p)
	if plan.Version != version {
		t.Fatalf("plan version = %d, want %d", plan.Version, version)
	}
}

func TestBudgetExceededThenRaise(t *testing.T) {
	p := newPlanner(8, 1)
	declareTarget(t, p, "a", 64, 64, "rgba8", 1, 4, false)
	declareTarget(t, p, "b", 64, 64, "rgba8", 3, 6, false)
	if _, err := p.Plan(); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("plan over budget error = %v, want ErrBudgetExceeded", err)
	}
	if err := p.SetBudget(2); err != nil {
		t.Fatalf("SetBudget(2) failed: %v", err)
	}
	plan := mustPlan(t, p)
	if plan.Slots != 2 {
		t.Fatalf("plan slots after raise = %d, want 2", plan.Slots)
	}
	if err := p.SetBudget(1); err != nil {
		t.Fatalf("SetBudget(1) failed: %v", err)
	}
	if _, err := p.Plan(); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("plan after lowering budget error = %v, want ErrBudgetExceeded", err)
	}
	if err := p.SetBudget(0); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("SetBudget(0) error = %v, want ErrInvalidBudget", err)
	}
}

func TestValidatePlanAcceptsAndRejects(t *testing.T) {
	p := newPlanner(8, 8)
	declareTarget(t, p, "a", 64, 64, "rgba8", 1, 4, false)
	declareTarget(t, p, "b", 64, 64, "rgba8", 3, 6, false)
	plan := mustPlan(t, p)
	if err := p.ValidatePlan(plan); err != nil {
		t.Fatalf("ValidatePlan(valid) failed: %v", err)
	}
	tampered := plan
	tampered.Assignments = append([]impl.SlotAssignment(nil), plan.Assignments...)
	tampered.Assignments[1].Slot = tampered.Assignments[0].Slot
	if err := p.ValidatePlan(tampered); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("ValidatePlan(overlap) error = %v, want ErrInvalidPlan", err)
	}
	wrongVersion := plan
	wrongVersion.Version = plan.Version + 10
	if err := p.ValidatePlan(wrongVersion); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("ValidatePlan(stale version) error = %v, want ErrInvalidPlan", err)
	}
}

func TestExplainAliasMatchesBinding(t *testing.T) {
	p := newPlanner(8, 8)
	declareTarget(t, p, "a", 64, 64, "rgba8", 1, 2, false)
	declareTarget(t, p, "b", 64, 64, "rgba8", 4, 5, false)
	declareTarget(t, p, "anchor", 64, 64, "rgba8", 6, 7, true)
	plan := mustPlan(t, p)
	explanation, ok := p.ExplainAlias("a")
	if !ok {
		t.Fatalf("ExplainAlias(a) not found")
	}
	if explanation.Slot != planSlot(t, plan, "a") || explanation.Reason != impl.ReasonReuse {
		t.Fatalf("explanation for a = %+v, want reuse in slot %d", explanation, planSlot(t, plan, "a"))
	}
	if !reflect.DeepEqual(explanation.SharedWith, []string{"b"}) {
		t.Fatalf("a shared with = %v, want [b]", explanation.SharedWith)
	}
	reserved, ok := p.ExplainAlias("anchor")
	if !ok || reserved.Reason != impl.ReasonReserved || len(reserved.SharedWith) != 0 {
		t.Fatalf("explanation for anchor = %+v, %v; want reserved alone", reserved, ok)
	}
	if _, ok := p.ExplainAlias("missing"); ok {
		t.Fatalf("ExplainAlias(missing) found, want none")
	}
}

func TestReleaseFrameClearsBindings(t *testing.T) {
	p := newPlanner(8, 8)
	declareTarget(t, p, "a", 64, 64, "rgba8", 1, 2, false)
	plan := mustPlan(t, p)
	mustAssign(t, p, "a", plan.Version)
	if err := p.ReleaseFrame(1); err != nil {
		t.Fatalf("ReleaseFrame(1) failed: %v", err)
	}
	if _, ok := p.BindingOf("a"); ok {
		t.Fatalf("BindingOf(a) still present after frame release")
	}
	if err := p.ReleaseFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("second ReleaseFrame(1) error = %v, want ErrFrameOrder", err)
	}
	binding := mustAssign(t, p, "a", plan.Version)
	if binding.Frame != 2 {
		t.Fatalf("binding frame = %d, want 2", binding.Frame)
	}
}

func TestSnapshotRestoreKeepsPlan(t *testing.T) {
	p := newPlanner(8, 8)
	declareTarget(t, p, "a", 64, 64, "rgba8", 1, 2, false)
	declareTarget(t, p, "b", 128, 64, "bgra8", 3, 4, false)
	plan := mustPlan(t, p)
	mustAssign(t, p, "a", plan.Version)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPlanner(8, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restoredPlan := mustPlan(t, restored)
	if restoredPlan.Version != plan.Version || restoredPlan.Slots != plan.Slots {
		t.Fatalf("restored plan = %+v, want version %d slots %d", restoredPlan, plan.Version, plan.Slots)
	}
	if !reflect.DeepEqual(restoredPlan.Assignments, plan.Assignments) {
		t.Fatalf("restored assignments = %+v, want %+v", restoredPlan.Assignments, plan.Assignments)
	}
	if target := mustTarget(t, restored, "b"); target.Width != 128 || target.Format != "bgra8" {
		t.Fatalf("restored target b = %+v", target)
	}
	if binding := mustAssign(t, restored, "a", restoredPlan.Version); binding.Slot != planSlot(t, plan, "a") {
		t.Fatalf("restored binding = %+v, want slot %d", binding, planSlot(t, plan, "a"))
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if plan := mustPlan(t, restored); plan.Version != restoredPlan.Version {
		t.Fatalf("plan after bad restore = %+v, want version %d", plan, restoredPlan.Version)
	}
}

func TestConcurrentAssignIdempotent(t *testing.T) {
	p := newPlanner(8, 8)
	declareTarget(t, p, "a", 64, 64, "rgba8", 1, 2, false)
	plan := mustPlan(t, p)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.Binding, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			binding, err := p.Assign("a", plan.Version)
			results <- binding
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Assign failed: %v", err)
		}
	}
	for binding := range results {
		if binding.Slot != 1 || binding.Version != plan.Version || binding.Frame != 1 {
			t.Fatalf("concurrent binding = %+v, want slot 1 version %d frame 1", binding, plan.Version)
		}
	}
	if stored, ok := p.BindingOf("a"); !ok || stored.Slot != 1 {
		t.Fatalf("BindingOf(a) = %+v, %v; want slot 1", stored, ok)
	}
}

func TestPlanDeterministicAcrossDeclareOrder(t *testing.T) {
	first := newPlanner(8, 8)
	declareTarget(t, first, "a", 64, 64, "rgba8", 1, 2, false)
	declareTarget(t, first, "b", 64, 64, "rgba8", 4, 6, false)
	declareTarget(t, first, "c", 64, 64, "rgba8", 3, 5, false)

	second := newPlanner(8, 8)
	declareTarget(t, second, "c", 64, 64, "rgba8", 3, 5, false)
	declareTarget(t, second, "a", 64, 64, "rgba8", 1, 2, false)
	declareTarget(t, second, "b", 64, 64, "rgba8", 4, 6, false)

	firstPlan := mustPlan(t, first)
	secondPlan := mustPlan(t, second)
	if firstPlan.Slots != secondPlan.Slots {
		t.Fatalf("slots differ: %d vs %d", firstPlan.Slots, secondPlan.Slots)
	}
	if !reflect.DeepEqual(firstPlan.Assignments, secondPlan.Assignments) {
		t.Fatalf("assignments differ by declare order: %+v vs %+v", firstPlan.Assignments, secondPlan.Assignments)
	}
}
