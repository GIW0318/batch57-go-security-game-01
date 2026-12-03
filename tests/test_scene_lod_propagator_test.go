package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch57-go-game-render-01"
)

func newLod() *impl.SceneLodPropagator {
	return impl.NewSceneLodPropagator(impl.LodConfig{
		MaxNodes:      16,
		MaxDepth:      4,
		Levels:        3,
		Thresholds:    []float64{10, 20},
		Hysteresis:    2,
		DefaultBudget: 16,
	})
}

func nodeSpec(id, parentID string, ownError float64) impl.NodeSpec {
	return impl.NodeSpec{ID: id, ParentID: parentID, OwnError: ownError, LodLevels: 3}
}

func registerNode(t *testing.T, p *impl.SceneLodPropagator, spec impl.NodeSpec) impl.NodeState {
	t.Helper()
	state, err := p.RegisterNode(spec)
	if err != nil {
		t.Fatalf("RegisterNode(%q) failed: %v", spec.ID, err)
	}
	return state
}

func beginFrame(t *testing.T, p *impl.SceneLodPropagator, frame uint64) {
	t.Helper()
	if err := p.BeginFrame(frame); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
}

func evaluateFrame(t *testing.T, p *impl.SceneLodPropagator) impl.FrameReport {
	t.Helper()
	report, err := p.Evaluate()
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	return report
}

func commitFrame(t *testing.T, p *impl.SceneLodPropagator) impl.VisibleSet {
	t.Helper()
	set, err := p.Commit()
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	return set
}

func mustNodeState(t *testing.T, p *impl.SceneLodPropagator, nodeID string) impl.NodeState {
	t.Helper()
	state, ok := p.NodeStateOf(nodeID)
	if !ok {
		t.Fatalf("NodeStateOf(%q) not found", nodeID)
	}
	return state
}

func mustExplain(t *testing.T, p *impl.SceneLodPropagator, nodeID string) impl.NodeExplanation {
	t.Helper()
	explanation, ok := p.Explain(nodeID)
	if !ok {
		t.Fatalf("Explain(%q) not found", nodeID)
	}
	return explanation
}

func visibleLevel(t *testing.T, set impl.VisibleSet, nodeID string) int {
	t.Helper()
	for _, node := range set.Nodes {
		if node.ID == nodeID {
			if !node.Visible {
				t.Fatalf("node %q is not visible", nodeID)
			}
			return node.Level
		}
	}
	t.Fatalf("node %q missing from visible set", nodeID)
	return 0
}

func TestRegisterNodeValidation(t *testing.T) {
	p := newLod()
	if _, err := p.RegisterNode(nodeSpec(" ", "", 1)); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("blank node id error = %v, want ErrInvalidNode", err)
	}
	if _, err := p.RegisterNode(nodeSpec("n1", "", -1)); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("negative error error = %v, want ErrInvalidNode", err)
	}
	zeroLevels := nodeSpec("n1", "", 1)
	zeroLevels.LodLevels = 0
	if _, err := p.RegisterNode(zeroLevels); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("zero lod levels error = %v, want ErrInvalidNode", err)
	}
	if _, err := p.RegisterNode(nodeSpec("n1", "missing", 1)); !errors.Is(err, impl.ErrInvalidParent) {
		t.Fatalf("missing parent error = %v, want ErrInvalidParent", err)
	}
	root := registerNode(t, p, nodeSpec("n1", "", 1))
	if root.ID != "n1" || root.State != impl.NodeUnevaluated {
		t.Fatalf("root state = %+v, want unevaluated n1", root)
	}
	if _, err := p.RegisterNode(nodeSpec("n1", "", 1)); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate node error = %v, want ErrNodeExists", err)
	}
	limited := impl.NewSceneLodPropagator(impl.LodConfig{
		MaxNodes: 2, MaxDepth: 4, Levels: 3, Thresholds: []float64{10, 20}, Hysteresis: 2, DefaultBudget: 4,
	})
	registerNode(t, limited, nodeSpec("a", "", 1))
	registerNode(t, limited, nodeSpec("b", "", 1))
	if _, err := limited.RegisterNode(nodeSpec("c", "", 1)); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("node over limit error = %v, want ErrNodeLimit", err)
	}
}

func TestRegisterNodeRejectsDepthLimit(t *testing.T) {
	p := impl.NewSceneLodPropagator(impl.LodConfig{
		MaxNodes: 8, MaxDepth: 2, Levels: 3, Thresholds: []float64{10, 20}, Hysteresis: 2, DefaultBudget: 8,
	})
	registerNode(t, p, nodeSpec("a", "", 0))
	registerNode(t, p, nodeSpec("b", "a", 0))
	if _, err := p.RegisterNode(nodeSpec("c", "b", 0)); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("depth limit error = %v, want ErrDepthLimit", err)
	}
}

func TestBeginFrameOrder(t *testing.T) {
	p := newLod()
	if err := p.BeginFrame(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("first frame 2 error = %v, want ErrFrameOrder", err)
	}
	beginFrame(t, p, 1)
	if err := p.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("duplicate frame error = %v, want ErrFrameOrder", err)
	}
	if err := p.BeginFrame(3); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("skipped frame error = %v, want ErrFrameOrder", err)
	}
	beginFrame(t, p, 2)
}

func TestAggregatedErrorReachesParent(t *testing.T) {
	p := newLod()
	registerNode(t, p, nodeSpec("root", "", 0))
	registerNode(t, p, nodeSpec("a", "root", 6))
	registerNode(t, p, nodeSpec("b", "root", 8))
	beginFrame(t, p, 1)
	evaluateFrame(t, p)
	commitFrame(t, p)

	root := mustExplain(t, p, "root")
	if root.AggregateError != 14 {
		t.Fatalf("root aggregate error = %v, want 14", root.AggregateError)
	}
	if root.RawLevel != 1 || root.Level != 1 {
		t.Fatalf("root levels = raw %d level %d, want 1/1", root.RawLevel, root.Level)
	}
	child := mustExplain(t, p, "a")
	if child.AggregateError != 6 || child.RawLevel != 0 {
		t.Fatalf("child explanation = %+v, want aggregate 6 raw 0", child)
	}
}

func TestChildClampedToParentLevel(t *testing.T) {
	p := newLod()
	registerNode(t, p, nodeSpec("root", "", 15))
	registerNode(t, p, nodeSpec("child", "root", 0))
	beginFrame(t, p, 1)
	evaluateFrame(t, p)
	set := commitFrame(t, p)
	if got := visibleLevel(t, set, "root"); got != 1 {
		t.Fatalf("root level = %d, want 1", got)
	}
	if got := visibleLevel(t, set, "child"); got != 1 {
		t.Fatalf("clamped child level = %d, want 1", got)
	}
	explanation := mustExplain(t, p, "child")
	if explanation.ParentLevel != 1 || explanation.Clamp != impl.ClampParent {
		t.Fatalf("child explanation = %+v, want parent clamp at 1", explanation)
	}
}

func TestLockPreventsRefinement(t *testing.T) {
	p := newLod()
	registerNode(t, p, nodeSpec("leaf", "", 0))
	locked, err := p.SetLock("leaf", 2)
	if err != nil {
		t.Fatalf("SetLock failed: %v", err)
	}
	if !locked.Locked || locked.LockLevel != 2 {
		t.Fatalf("locked state = %+v, want locked at 2", locked)
	}
	beginFrame(t, p, 1)
	evaluateFrame(t, p)
	set := commitFrame(t, p)
	if got := visibleLevel(t, set, "leaf"); got != 2 {
		t.Fatalf("locked level = %d, want 2", got)
	}
	unlocked, err := p.ClearLock("leaf")
	if err != nil {
		t.Fatalf("ClearLock failed: %v", err)
	}
	if unlocked.Locked {
		t.Fatalf("unlocked state = %+v, want unlocked", unlocked)
	}
	beginFrame(t, p, 2)
	evaluateFrame(t, p)
	set = commitFrame(t, p)
	if got := visibleLevel(t, set, "leaf"); got != 0 {
		t.Fatalf("unlocked level = %d, want 0", got)
	}
	if _, err := p.SetLock("leaf", 7); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("invalid lock level error = %v, want ErrInvalidLevel", err)
	}
}

func TestHysteresisKeepsLevelInsideBand(t *testing.T) {
	p := newLod()
	registerNode(t, p, nodeSpec("leaf", "", 11))
	beginFrame(t, p, 1)
	evaluateFrame(t, p)
	if got := visibleLevel(t, commitFrame(t, p), "leaf"); got != 1 {
		t.Fatalf("initial level = %d, want 1", got)
	}
	if _, err := p.SetError("leaf", 9.5); err != nil {
		t.Fatalf("SetError failed: %v", err)
	}
	beginFrame(t, p, 2)
	evaluateFrame(t, p)
	if got := visibleLevel(t, commitFrame(t, p), "leaf"); got != 1 {
		t.Fatalf("level inside band = %d, want 1", got)
	}
	if _, err := p.SetError("leaf", 7); err != nil {
		t.Fatalf("SetError failed: %v", err)
	}
	beginFrame(t, p, 3)
	evaluateFrame(t, p)
	if got := visibleLevel(t, commitFrame(t, p), "leaf"); got != 0 {
		t.Fatalf("level outside band = %d, want 0", got)
	}
}

func TestHysteresisAllowsCoarseningOutsideBand(t *testing.T) {
	p := newLod()
	registerNode(t, p, nodeSpec("leaf", "", 0))
	beginFrame(t, p, 1)
	evaluateFrame(t, p)
	if got := visibleLevel(t, commitFrame(t, p), "leaf"); got != 0 {
		t.Fatalf("initial level = %d, want 0", got)
	}
	if _, err := p.SetError("leaf", 11); err != nil {
		t.Fatalf("SetError failed: %v", err)
	}
	beginFrame(t, p, 2)
	evaluateFrame(t, p)
	if got := visibleLevel(t, commitFrame(t, p), "leaf"); got != 0 {
		t.Fatalf("level inside band = %d, want 0", got)
	}
	if _, err := p.SetError("leaf", 13); err != nil {
		t.Fatalf("SetError failed: %v", err)
	}
	beginFrame(t, p, 3)
	evaluateFrame(t, p)
	if got := visibleLevel(t, commitFrame(t, p), "leaf"); got != 1 {
		t.Fatalf("level outside band = %d, want 1", got)
	}
}

func TestExplainReportsCarriedNode(t *testing.T) {
	p := newLod()
	registerNode(t, p, nodeSpec("n1", "", 61))
	registerNode(t, p, nodeSpec("n2", "", 51))
	registerNode(t, p, nodeSpec("n3", "", 41))
	if err := p.SetBudget(1); err != nil {
		t.Fatalf("SetBudget failed: %v", err)
	}
	beginFrame(t, p, 1)
	evaluateFrame(t, p)
	explanation := mustExplain(t, p, "n2")
	if !explanation.Carried || explanation.Frame != 1 {
		t.Fatalf("carried explanation = %+v, want carried at frame 1", explanation)
	}
	if explanation.Level != 0 || explanation.RawLevel != 2 {
		t.Fatalf("carried levels = %d/%d, want level 0 raw 2", explanation.Level, explanation.RawLevel)
	}
	if explanation.ParentLevel != -1 {
		t.Fatalf("carried parent level = %d, want -1", explanation.ParentLevel)
	}
	if state := mustNodeState(t, p, "n2"); state.State != impl.NodeCarried {
		t.Fatalf("carried node state = %q, want carried", state.State)
	}
}

func TestBudgetExhaustionCarriesPrevious(t *testing.T) {
	p := newLod()
	registerNode(t, p, nodeSpec("n1", "", 61))
	registerNode(t, p, nodeSpec("n2", "", 51))
	registerNode(t, p, nodeSpec("n3", "", 41))
	registerNode(t, p, nodeSpec("n4", "", 31))
	registerNode(t, p, nodeSpec("n5", "", 21))
	registerNode(t, p, nodeSpec("n6", "", 11))
	if err := p.SetBudget(3); err != nil {
		t.Fatalf("SetBudget failed: %v", err)
	}
	beginFrame(t, p, 1)
	report := evaluateFrame(t, p)
	if report.Evaluated != 3 || report.Budget != 3 || !report.Exhausted {
		t.Fatalf("report = %+v, want evaluated 3 of budget 3 exhausted", report)
	}
	if len(report.Carried) != 3 || len(report.Assignments) != 3 {
		t.Fatalf("report carried/assignments = %d/%d, want 3/3", len(report.Carried), len(report.Assignments))
	}
	set := commitFrame(t, p)
	if len(set.Nodes) != 6 {
		t.Fatalf("visible nodes = %d, want 6", len(set.Nodes))
	}
	for _, id := range []string{"n1", "n2", "n3"} {
		if got := visibleLevel(t, set, id); got != 2 {
			t.Fatalf("evaluated node %q level = %d, want 2", id, got)
		}
	}
	for _, id := range []string{"n4", "n5", "n6"} {
		if got := visibleLevel(t, set, id); got != 0 {
			t.Fatalf("carried node %q level = %d, want previous 0", id, got)
		}
	}
}

func TestCommitRequiresEvaluation(t *testing.T) {
	p := newLod()
	registerNode(t, p, nodeSpec("root", "", 5))
	beginFrame(t, p, 1)
	if _, err := p.Commit(); !errors.Is(err, impl.ErrNotEvaluated) {
		t.Fatalf("commit before evaluate error = %v, want ErrNotEvaluated", err)
	}
	evaluateFrame(t, p)
	if _, err := p.Commit(); err != nil {
		t.Fatalf("commit after evaluate failed: %v", err)
	}
}

func TestRepeatedCommitSameFrameIdentical(t *testing.T) {
	p := newLod()
	registerNode(t, p, nodeSpec("root", "", 12))
	registerNode(t, p, nodeSpec("child", "root", 3))
	beginFrame(t, p, 1)
	evaluateFrame(t, p)
	first := commitFrame(t, p)
	second := commitFrame(t, p)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("visible sets differ between commits: %+v vs %+v", first, second)
	}
	if !reflect.DeepEqual(p.Published(), first) {
		t.Fatalf("Published() = %+v, want %+v", p.Published(), first)
	}
	if first.Frame != 1 || len(first.Nodes) != 2 {
		t.Fatalf("visible set = %+v, want frame 1 with two nodes", first)
	}
}

func TestSetBudgetValidation(t *testing.T) {
	p := newLod()
	if err := p.SetBudget(0); !errors.Is(err, impl.ErrBudget) {
		t.Fatalf("zero budget error = %v, want ErrBudget", err)
	}
	if err := p.SetBudget(-2); !errors.Is(err, impl.ErrBudget) {
		t.Fatalf("negative budget error = %v, want ErrBudget", err)
	}
	registerNode(t, p, nodeSpec("root", "", 5))
	if err := p.SetBudget(3); err != nil {
		t.Fatalf("SetBudget(3) failed: %v", err)
	}
	beginFrame(t, p, 1)
	report := evaluateFrame(t, p)
	if report.Budget != 3 {
		t.Fatalf("report budget = %d, want 3", report.Budget)
	}
}

func TestSnapshotRestoreKeepsLevelsAndLocks(t *testing.T) {
	p := newLod()
	registerNode(t, p, nodeSpec("root", "", 15))
	childSpec := nodeSpec("child", "root", 0)
	childSpec.Locked = true
	childSpec.LockLevel = 1
	registerNode(t, p, childSpec)
	beginFrame(t, p, 1)
	evaluateFrame(t, p)
	commitFrame(t, p)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLod()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.NodeStateOf("child")
	if !ok {
		t.Fatal("restored child missing")
	}
	if state.Level != 1 || !state.Locked || state.LockLevel != 1 || state.ParentID != "root" {
		t.Fatalf("restored child = %+v, want level 1 locked at 1 under root", state)
	}
	beginFrame(t, restored, 2)
	evaluateFrame(t, restored)
	set := commitFrame(t, restored)
	if got := visibleLevel(t, set, "child"); got != 1 {
		t.Fatalf("restored frame level = %d, want 1", got)
	}
	if got := visibleLevel(t, set, "root"); got != 1 {
		t.Fatalf("restored root level = %d, want 1", got)
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	p := newLod()
	registerNode(t, p, nodeSpec("root", "", 5))
	beginFrame(t, p, 1)
	evaluateFrame(t, p)
	published := commitFrame(t, p)
	if err := p.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if state := mustNodeState(t, p, "root"); state.ID != "root" {
		t.Fatalf("node after bad restore = %+v, want root", state)
	}
	if !reflect.DeepEqual(p.Published(), published) {
		t.Fatalf("published set changed after bad restore")
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := len(p.Published().Nodes); got != 1 {
		t.Fatalf("published nodes after nil restore = %d, want 1", got)
	}
}
