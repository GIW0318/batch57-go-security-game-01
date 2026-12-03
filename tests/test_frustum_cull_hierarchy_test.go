package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-game-render-09"
)

func cube(minX, minY, minZ, maxX, maxY, maxZ float64) impl.Box {
	return impl.Box{
		Min: impl.Vec3{X: minX, Y: minY, Z: minZ},
		Max: impl.Vec3{X: maxX, Y: maxY, Z: maxZ},
	}
}

func unitVolume() [6]impl.Plane {
	return [6]impl.Plane{
		{Normal: impl.Vec3{X: 1}, Offset: 100},
		{Normal: impl.Vec3{X: -1}, Offset: 100},
		{Normal: impl.Vec3{Y: 1}, Offset: 100},
		{Normal: impl.Vec3{Y: -1}, Offset: 100},
		{Normal: impl.Vec3{Z: 1}, Offset: 100},
		{Normal: impl.Vec3{Z: -1}, Offset: 100},
	}
}

func newCull() *impl.FrustumCullHierarchy {
	return impl.NewFrustumCullHierarchy(impl.CullConfig{MaxNodes: 16, TestBudget: 8})
}

func mustAdd(t *testing.T, h *impl.FrustumCullHierarchy, nodeID, parentID string, bounds impl.Box) impl.NodeState {
	t.Helper()
	node, err := h.AddNode(nodeID, parentID, bounds)
	if err != nil {
		t.Fatalf("AddNode(%q, %q) failed: %v", nodeID, parentID, err)
	}
	return node
}

func mustVolume(t *testing.T, h *impl.FrustumCullHierarchy) int64 {
	t.Helper()
	version, err := h.SetViewVolume(unitVolume())
	if err != nil {
		t.Fatalf("SetViewVolume failed: %v", err)
	}
	return version
}

func runFrame(t *testing.T, h *impl.FrustumCullHierarchy, frame int64) impl.CullStats {
	t.Helper()
	if err := h.BeginFrame(frame); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
	stats, err := h.Test()
	if err != nil {
		t.Fatalf("Test at frame %d failed: %v", frame, err)
	}
	return stats
}

func visibleMap(t *testing.T, h *impl.FrustumCullHierarchy) map[string]impl.VisibleNode {
	t.Helper()
	visible, err := h.PublishVisible()
	if err != nil {
		t.Fatalf("PublishVisible failed: %v", err)
	}
	out := make(map[string]impl.VisibleNode, len(visible))
	for _, node := range visible {
		out[node.NodeID] = node
	}
	return out
}

func TestAddNodeValidation(t *testing.T) {
	h := newCull()
	if _, err := h.AddNode("  ", "", cube(-1, -1, -1, 1, 1, 1)); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("blank node error = %v, want ErrInvalidNode", err)
	}
	if _, err := h.AddNode("n-1", "", cube(10, 10, 10, 1, 1, 1)); !errors.Is(err, impl.ErrInvalidBounds) {
		t.Fatalf("inverted bounds error = %v, want ErrInvalidBounds", err)
	}
	if _, err := h.AddNode("n-1", "n-missing", cube(-1, -1, -1, 1, 1, 1)); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("missing parent error = %v, want ErrNodeNotFound", err)
	}
	root := mustAdd(t, h, "n-root", "", cube(-10, -10, -10, 10, 10, 10))
	if root.BoundsVersion != 1 || root.ParentID != "" {
		t.Fatalf("root node = %+v, want version 1 without parent", root)
	}
	if _, err := h.AddNode("n-root", "", cube(-1, -1, -1, 1, 1, 1)); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate node error = %v, want ErrNodeExists", err)
	}
	child := mustAdd(t, h, "n-child", "n-root", cube(-5, -5, -5, 5, 5, 5))
	if child.ParentID != "n-root" || child.BoundsVersion != 1 {
		t.Fatalf("child node = %+v, want parent n-root version 1", child)
	}
	small := impl.NewFrustumCullHierarchy(impl.CullConfig{MaxNodes: 1, TestBudget: 4})
	mustAdd(t, small, "n-1", "", cube(-1, -1, -1, 1, 1, 1))
	if _, err := small.AddNode("n-2", "", cube(-1, -1, -1, 1, 1, 1)); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("node limit error = %v, want ErrNodeLimit", err)
	}
}

func TestSetViewVolumeValidation(t *testing.T) {
	h := newCull()
	bad := unitVolume()
	bad[2].Normal = impl.Vec3{}
	if _, err := h.SetViewVolume(bad); !errors.Is(err, impl.ErrInvalidPlane) {
		t.Fatalf("degenerate plane error = %v, want ErrInvalidPlane", err)
	}
	first := mustVolume(t, h)
	if first != 1 {
		t.Fatalf("first camera version = %d, want 1", first)
	}
	second := mustVolume(t, h)
	if second != first+1 {
		t.Fatalf("second camera version = %d, want %d", second, first+1)
	}
}

func TestRootInsidePublishesWholeSubtree(t *testing.T) {
	h := newCull()
	mustAdd(t, h, "n-root", "", cube(-10, -10, -10, 10, 10, 10))
	mustAdd(t, h, "n-a", "n-root", cube(-8, -8, -8, -4, -4, -4))
	mustAdd(t, h, "n-b", "n-root", cube(4, 4, 4, 8, 8, 8))
	mustVolume(t, h)
	stats := runFrame(t, h, 1)
	if stats.TestedNodes != 1 || stats.CacheHits != 0 {
		t.Fatalf("stats = %+v, want one test and no cache hits", stats)
	}
	visible := visibleMap(t, h)
	if len(visible) != 3 {
		t.Fatalf("visible = %d nodes, want 3", len(visible))
	}
	for nodeID, node := range visible {
		if node.Untested {
			t.Fatalf("node %s = %+v, want tested", nodeID, node)
		}
	}
}

func TestRootOutsideCullsWholeSubtree(t *testing.T) {
	h := newCull()
	mustAdd(t, h, "n-root", "", cube(200, -10, -10, 300, 10, 10))
	mustAdd(t, h, "n-a", "n-root", cube(210, -5, -5, 220, 5, 5))
	mustVolume(t, h)
	stats := runFrame(t, h, 1)
	if stats.TestedNodes != 1 {
		t.Fatalf("stats = %+v, want one test", stats)
	}
	if visible := visibleMap(t, h); len(visible) != 0 {
		t.Fatalf("visible = %d nodes, want 0", len(visible))
	}
}

func TestPartialNodeRecursesIntoChildren(t *testing.T) {
	h := newCull()
	mustAdd(t, h, "n-root", "", cube(-200, -10, -10, 10, 10, 10))
	mustAdd(t, h, "n-left", "n-root", cube(-150, -5, -5, -120, 5, 5))
	mustAdd(t, h, "n-right", "n-root", cube(-50, -5, -5, -20, 5, 5))
	mustVolume(t, h)
	stats := runFrame(t, h, 1)
	if stats.TestedNodes != 3 {
		t.Fatalf("stats = %+v, want three tests", stats)
	}
	visible := visibleMap(t, h)
	if len(visible) != 2 {
		t.Fatalf("visible = %d nodes, want 2", len(visible))
	}
	if _, ok := visible["n-right"]; !ok {
		t.Fatalf("visible set = %+v, want n-right", visible)
	}
	if _, ok := visible["n-left"]; ok {
		t.Fatalf("visible set = %+v, n-left should be culled", visible)
	}
	if _, ok := visible["n-root"]; !ok {
		t.Fatalf("visible set = %+v, partial root should stay visible", visible)
	}
}

func TestSecondFrameUsesCache(t *testing.T) {
	h := newCull()
	mustAdd(t, h, "n-root", "", cube(-10, -10, -10, 10, 10, 10))
	mustAdd(t, h, "n-a", "n-root", cube(-8, -8, -8, -4, -4, -4))
	mustAdd(t, h, "n-b", "n-root", cube(4, 4, 4, 8, 8, 8))
	mustVolume(t, h)
	first := runFrame(t, h, 1)
	if first.TestedNodes != 1 {
		t.Fatalf("first frame = %+v, want one test", first)
	}
	second := runFrame(t, h, 2)
	if second.TestedNodes != 0 || second.CacheHits != 1 {
		t.Fatalf("second frame = %+v, want cache hit without tests", second)
	}
	if visible := visibleMap(t, h); len(visible) != 3 {
		t.Fatalf("second frame visible = %d nodes, want 3", len(visible))
	}
}

func TestBoundsUpdateForcesRetest(t *testing.T) {
	h := newCull()
	mustAdd(t, h, "n-root", "", cube(-200, -10, -10, 10, 10, 10))
	mustAdd(t, h, "n-left", "n-root", cube(-150, -5, -5, -120, 5, 5))
	mustAdd(t, h, "n-right", "n-root", cube(-50, -5, -5, -20, 5, 5))
	mustVolume(t, h)
	first := runFrame(t, h, 1)
	if first.TestedNodes != 3 {
		t.Fatalf("first frame = %+v, want three tests", first)
	}
	second := runFrame(t, h, 2)
	if second.TestedNodes != 1 || second.CacheHits != 2 {
		t.Fatalf("second frame = %+v, want one test and two cache hits", second)
	}
	if err := h.UpdateBounds("n-right", cube(-60, -5, -5, -40, 5, 5)); err != nil {
		t.Fatalf("UpdateBounds failed: %v", err)
	}
	node, ok := h.NodeOf("n-right")
	if !ok || node.BoundsVersion != 2 {
		t.Fatalf("updated node = %+v, %v; want bounds version 2", node, ok)
	}
	third := runFrame(t, h, 3)
	if third.TestedNodes != 2 || third.CacheHits != 1 {
		t.Fatalf("third frame = %+v, want two tests and one cache hit", third)
	}
}

func TestCameraVersionBumpForcesRetest(t *testing.T) {
	h := newCull()
	mustAdd(t, h, "n-root", "", cube(-10, -10, -10, 10, 10, 10))
	mustAdd(t, h, "n-a", "n-root", cube(-8, -8, -8, -4, -4, -4))
	first := mustVolume(t, h)
	runFrame(t, h, 1)
	cached := runFrame(t, h, 2)
	if cached.TestedNodes != 0 || cached.CacheHits != 1 {
		t.Fatalf("cached frame = %+v, want one cache hit", cached)
	}
	bumped := mustVolume(t, h)
	if bumped != first+1 {
		t.Fatalf("camera version = %d, want %d", bumped, first+1)
	}
	fresh := runFrame(t, h, 3)
	if fresh.TestedNodes != 1 || fresh.CacheHits != 0 {
		t.Fatalf("frame after camera bump = %+v, want one test without cache hits", fresh)
	}
}

func TestBudgetExhaustionMarksUntestedVisible(t *testing.T) {
	h := newCull()
	mustAdd(t, h, "n-root", "", cube(-200, -10, -10, 10, 10, 10))
	mustAdd(t, h, "n-left", "n-root", cube(-150, -5, -5, -120, 5, 5))
	mustAdd(t, h, "n-right", "n-root", cube(-50, -5, -5, -20, 5, 5))
	mustVolume(t, h)
	if err := h.SetBudget(1); err != nil {
		t.Fatalf("SetBudget failed: %v", err)
	}
	stats := runFrame(t, h, 1)
	if stats.TestedNodes != 1 || !stats.BudgetExhausted {
		t.Fatalf("stats = %+v, want one test and exhausted budget", stats)
	}
	visible := visibleMap(t, h)
	if len(visible) != 3 {
		t.Fatalf("visible = %d nodes, want 3", len(visible))
	}
	if visible["n-root"].Untested {
		t.Fatalf("root marked untested, want tested partial node")
	}
	for _, nodeID := range []string{"n-left", "n-right"} {
		if !visible[nodeID].Untested {
			t.Fatalf("node %s = %+v, want untested visible", nodeID, visible[nodeID])
		}
	}
}

func TestPartialVerdictNotCached(t *testing.T) {
	h := newCull()
	mustAdd(t, h, "n-root", "", cube(-200, -10, -10, 10, 10, 10))
	mustAdd(t, h, "n-left", "n-root", cube(-150, -5, -5, -120, 5, 5))
	mustAdd(t, h, "n-right", "n-root", cube(-50, -5, -5, -20, 5, 5))
	mustVolume(t, h)
	runFrame(t, h, 1)
	second := runFrame(t, h, 2)
	if second.TestedNodes != 1 || second.CacheHits != 2 {
		t.Fatalf("second frame = %+v, want partial root retested and children cached", second)
	}
}

func TestExplainCullReportsVerdicts(t *testing.T) {
	h := newCull()
	mustAdd(t, h, "n-root", "", cube(-200, -10, -10, 10, 10, 10))
	mustAdd(t, h, "n-left", "n-root", cube(-150, -5, -5, -120, 5, 5))
	mustAdd(t, h, "n-right", "n-root", cube(-50, -5, -5, -20, 5, 5))
	mustVolume(t, h)
	runFrame(t, h, 1)
	root, ok := h.ExplainCull("n-root")
	if !ok || root.Verdict != impl.VerdictPartial || root.Cached || root.TestedFrame != 1 {
		t.Fatalf("root explanation = %+v, %v; want partial at frame 1", root, ok)
	}
	left, ok := h.ExplainCull("n-left")
	if !ok || left.Verdict != impl.VerdictOutside {
		t.Fatalf("left explanation = %+v, %v; want outside", left, ok)
	}
	right, ok := h.ExplainCull("n-right")
	if !ok || right.Verdict != impl.VerdictInside {
		t.Fatalf("right explanation = %+v, %v; want inside", right, ok)
	}
	if _, ok := h.ExplainCull("n-missing"); ok {
		t.Fatalf("ExplainCull(n-missing) found, want missing")
	}
}

func TestInvalidateSubtreeClearsCache(t *testing.T) {
	h := newCull()
	mustAdd(t, h, "n-root", "", cube(-200, -10, -10, 10, 10, 10))
	mustAdd(t, h, "n-left", "n-root", cube(-150, -5, -5, -120, 5, 5))
	mustAdd(t, h, "n-right", "n-root", cube(-50, -5, -5, -20, 5, 5))
	mustVolume(t, h)
	runFrame(t, h, 1)
	runFrame(t, h, 2)
	if err := h.Invalidate("n-right"); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	third := runFrame(t, h, 3)
	if third.TestedNodes != 2 || third.CacheHits != 1 {
		t.Fatalf("frame after invalidate = %+v, want two tests and one cache hit", third)
	}
}

func TestSnapshotRestoreKeepsCache(t *testing.T) {
	h := newCull()
	mustAdd(t, h, "n-root", "", cube(-10, -10, -10, 10, 10, 10))
	mustAdd(t, h, "n-a", "n-root", cube(-8, -8, -8, -4, -4, -4))
	mustVolume(t, h)
	runFrame(t, h, 1)
	data, err := h.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newCull()
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if node, ok := other.NodeOf("n-root"); !ok || node.BoundsVersion != 1 {
		t.Fatalf("restored node = %+v, %v; want n-root version 1", node, ok)
	}
	stats := runFrame(t, other, 2)
	if stats.TestedNodes != 0 || stats.CacheHits != 1 {
		t.Fatalf("restored frame = %+v, want reused cache", stats)
	}
	if err := other.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := other.NodeOf("n-root"); !ok {
		t.Fatalf("node lost after rejected restore")
	}
}

func TestBeginFrameOrderAndState(t *testing.T) {
	h := newCull()
	mustVolume(t, h)
	if _, err := h.Test(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("test without frame error = %v, want ErrNoFrame", err)
	}
	if err := h.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	if _, err := h.Test(); err != nil {
		t.Fatalf("Test failed: %v", err)
	}
	if _, err := h.Test(); !errors.Is(err, impl.ErrFrameState) {
		t.Fatalf("second test error = %v, want ErrFrameState", err)
	}
	if err := h.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("same frame error = %v, want ErrFrameOrder", err)
	}
	if err := h.BeginFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("older frame error = %v, want ErrFrameOrder", err)
	}
	fresh := newCull()
	if err := fresh.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame on empty hierarchy failed: %v", err)
	}
	if _, err := fresh.Test(); !errors.Is(err, impl.ErrNoViewVolume) {
		t.Fatalf("test without volume error = %v, want ErrNoViewVolume", err)
	}
}

func TestPublishSortedAndBudgetValidation(t *testing.T) {
	h := newCull()
	mustAdd(t, h, "n-root", "", cube(-10, -10, -10, 10, 10, 10))
	mustAdd(t, h, "n-b", "n-root", cube(4, 4, 4, 8, 8, 8))
	mustAdd(t, h, "n-a", "n-root", cube(-8, -8, -8, -4, -4, -4))
	mustVolume(t, h)
	if _, err := h.PublishVisible(); !errors.Is(err, impl.ErrNotTested) {
		t.Fatalf("publish before test error = %v, want ErrNotTested", err)
	}
	runFrame(t, h, 1)
	visible, err := h.PublishVisible()
	if err != nil {
		t.Fatalf("PublishVisible failed: %v", err)
	}
	want := []string{"n-a", "n-b", "n-root"}
	if len(visible) != len(want) {
		t.Fatalf("visible = %d nodes, want %d", len(visible), len(want))
	}
	for i := range want {
		if visible[i].NodeID != want[i] {
			t.Fatalf("visible order = %q at %d, want %q", visible[i].NodeID, i, want[i])
		}
	}
	if err := h.SetBudget(-1); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("negative budget error = %v, want ErrInvalidBudget", err)
	}
	if err := h.SetBudget(0); err != nil {
		t.Fatalf("SetBudget(0) failed: %v", err)
	}
}
