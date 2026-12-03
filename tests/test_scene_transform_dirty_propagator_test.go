package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-08"
)

func newScene() *impl.SceneTransformDirtyPropagator {
	return impl.NewSceneTransformDirtyPropagator(impl.SceneConfig{
		MaxNodes: 8,
		MaxDepth: 4,
		Budget:   8,
	})
}

func addNode(t *testing.T, p *impl.SceneTransformDirtyPropagator, nodeID, parentID string, x, y float64) impl.Node {
	t.Helper()
	node, err := p.AddNode(nodeID, parentID, x, y)
	if err != nil {
		t.Fatalf("AddNode(%q, %q) failed: %v", nodeID, parentID, err)
	}
	return node
}

func requireWorld(t *testing.T, p *impl.SceneTransformDirtyPropagator, nodeID string) impl.WorldTransform {
	t.Helper()
	transform, err := p.WorldMatrix(nodeID)
	if err != nil {
		t.Fatalf("WorldMatrix(%q) failed: %v", nodeID, err)
	}
	return transform
}

func runFrame(t *testing.T, p *impl.SceneTransformDirtyPropagator, frame uint64) impl.FrameResult {
	t.Helper()
	if _, err := p.BeginFrame(frame); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
	if _, err := p.UpdateWave(); err != nil {
		t.Fatalf("UpdateWave in frame %d failed: %v", frame, err)
	}
	result, err := p.Flush()
	if err != nil {
		t.Fatalf("Flush in frame %d failed: %v", frame, err)
	}
	return result
}

func TestAddNodeValidation(t *testing.T) {
	p := newScene()
	if _, err := p.AddNode("  ", "", 0, 0); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("blank node error = %v, want ErrInvalidNode", err)
	}
	root := addNode(t, p, "a", "", 1, 1)
	if root.Depth != 0 || !root.Dirty || root.LocalVersion != 1 {
		t.Fatalf("root node = %+v, want depth 0 dirty with local version 1", root)
	}
	if _, err := p.AddNode("b", "missing", 0, 0); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrNodeNotFound", err)
	}
	if _, err := p.AddNode("a", "", 0, 0); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate node error = %v, want ErrNodeExists", err)
	}
	capped := impl.NewSceneTransformDirtyPropagator(impl.SceneConfig{MaxNodes: 1, MaxDepth: 4, Budget: 4})
	addNode(t, capped, "a", "", 0, 0)
	if _, err := capped.AddNode("b", "a", 0, 0); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("node over limit error = %v, want ErrNodeLimit", err)
	}
	shallow := impl.NewSceneTransformDirtyPropagator(impl.SceneConfig{MaxNodes: 8, MaxDepth: 1, Budget: 4})
	addNode(t, shallow, "a", "", 0, 0)
	addNode(t, shallow, "b", "a", 0, 0)
	if _, err := shallow.AddNode("c", "b", 0, 0); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("node over depth error = %v, want ErrDepthLimit", err)
	}
}

func TestAddNodeMarksBranchPending(t *testing.T) {
	p := newScene()
	addNode(t, p, "a", "", 0, 0)
	addNode(t, p, "b", "a", 1, 0)
	addNode(t, p, "c", "b", 0, 2)
	rootInfo, ok := p.Explain("a")
	if !ok {
		t.Fatalf("Explain(a) not found")
	}
	if !rootInfo.SubtreeDirty || rootInfo.Pending != 3 {
		t.Fatalf("root explanation = %+v, want subtree dirty with 3 pending", rootInfo)
	}
	leafInfo, ok := p.Explain("c")
	if !ok || !leafInfo.Dirty || leafInfo.Pending != 1 || leafInfo.Depth != 2 {
		t.Fatalf("leaf explanation = %+v, %v; want dirty at depth 2 with one pending", leafInfo, ok)
	}
	if _, ok := p.Explain("missing"); ok {
		t.Fatalf("Explain(missing) reported a node")
	}
}

func TestMarkDirtyBumpsLocalVersion(t *testing.T) {
	p := newScene()
	addNode(t, p, "a", "", 0, 0)
	addNode(t, p, "b", "a", 1, 0)
	runFrame(t, p, 1)
	before := requireWorld(t, p, "a")
	if _, err := p.MarkDirty("b"); err != nil {
		t.Fatalf("MarkDirty(b) failed: %v", err)
	}
	node, ok := p.NodeOf("b")
	if !ok || node.LocalVersion != 2 || !node.Dirty {
		t.Fatalf("node after mark = %+v, %v; want local version 2 and dirty", node, ok)
	}
	info, _ := p.Explain("a")
	if !info.SubtreeDirty || info.Dirty || info.Reason != "descendant_changed" {
		t.Fatalf("root explanation = %+v, want descendant_changed", info)
	}
	if _, err := p.WorldMatrix("b"); !errors.Is(err, impl.ErrNotUpdated) {
		t.Fatalf("WorldMatrix(b) error = %v, want ErrNotUpdated", err)
	}
	after := requireWorld(t, p, "a")
	if after.WorldVersion != before.WorldVersion {
		t.Fatalf("root world version changed without a local edit: %d -> %d", before.WorldVersion, after.WorldVersion)
	}
	if _, err := p.MarkDirty("missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("mark unknown node error = %v, want ErrNodeNotFound", err)
	}
}

func TestFrameSequenceAndStateErrors(t *testing.T) {
	p := newScene()
	addNode(t, p, "a", "", 0, 0)
	if _, err := p.UpdateWave(); !errors.Is(err, impl.ErrNoActiveFrame) {
		t.Fatalf("update without frame error = %v, want ErrNoActiveFrame", err)
	}
	if _, err := p.Flush(); !errors.Is(err, impl.ErrNoActiveFrame) {
		t.Fatalf("flush without frame error = %v, want ErrNoActiveFrame", err)
	}
	if _, err := p.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	if _, err := p.BeginFrame(2); !errors.Is(err, impl.ErrFrameActive) {
		t.Fatalf("second BeginFrame error = %v, want ErrFrameActive", err)
	}
	if _, err := p.UpdateWave(); err != nil {
		t.Fatalf("UpdateWave failed: %v", err)
	}
	if _, err := p.Flush(); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if _, err := p.BeginFrame(3); !errors.Is(err, impl.ErrFrameSequence) {
		t.Fatalf("out of sequence frame error = %v, want ErrFrameSequence", err)
	}
	if _, err := p.BeginFrame(2); err != nil {
		t.Fatalf("BeginFrame(2) after flush failed: %v", err)
	}
}

func TestUpdateWaveParentsBeforeChildren(t *testing.T) {
	p := newScene()
	addNode(t, p, "a", "", 1, 1)
	addNode(t, p, "b", "a", 2, 0)
	addNode(t, p, "c", "b", 0, 3)
	wave, err := p.BeginFrame(1)
	if err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	if wave.FrontierDepth != 0 {
		t.Fatalf("wave frontier = %d, want 0", wave.FrontierDepth)
	}
	wave, err = p.UpdateWave()
	if err != nil {
		t.Fatalf("UpdateWave failed: %v", err)
	}
	if wave.Updated != 3 {
		t.Fatalf("wave updated = %d, want 3", wave.Updated)
	}
	result, err := p.Flush()
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if !result.Sealed || result.Remaining != 0 {
		t.Fatalf("frame result = %+v, want sealed without remaining nodes", result)
	}
	root := requireWorld(t, p, "a")
	if root.X != 1 || root.Y != 1 {
		t.Fatalf("root world = %+v, want (1,1)", root)
	}
	mid := requireWorld(t, p, "b")
	if mid.X != 3 || mid.Y != 1 {
		t.Fatalf("middle world = %+v, want (3,1)", mid)
	}
	leaf := requireWorld(t, p, "c")
	if leaf.X != 3 || leaf.Y != 4 {
		t.Fatalf("leaf world = %+v, want (3,4)", leaf)
	}
	if root.WorldVersion == 0 || mid.WorldVersion == 0 || leaf.WorldVersion == 0 {
		t.Fatalf("world version was not raised: %+v %+v %+v", root, mid, leaf)
	}
}

func TestUpdateWaveRespectsBudget(t *testing.T) {
	p := impl.NewSceneTransformDirtyPropagator(impl.SceneConfig{MaxNodes: 8, MaxDepth: 4, Budget: 1})
	addNode(t, p, "a", "", 0, 0)
	addNode(t, p, "b", "a", 1, 0)
	addNode(t, p, "c", "b", 0, 2)
	if _, err := p.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	wave, err := p.UpdateWave()
	if err != nil {
		t.Fatalf("UpdateWave failed: %v", err)
	}
	if wave.Updated != 1 || wave.Used != 1 {
		t.Fatalf("wave after one budget unit = %+v, want exactly one update", wave)
	}
	if _, err := p.WorldMatrix("b"); !errors.Is(err, impl.ErrNotUpdated) {
		t.Fatalf("WorldMatrix(b) error = %v, want ErrNotUpdated", err)
	}
	result, err := p.Flush()
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if result.Sealed || result.Remaining != 2 {
		t.Fatalf("frame result = %+v, want two nodes carried over", result)
	}
}

func TestBudgetCarriesAcrossFrames(t *testing.T) {
	p := impl.NewSceneTransformDirtyPropagator(impl.SceneConfig{MaxNodes: 8, MaxDepth: 4, Budget: 1})
	addNode(t, p, "a", "", 1, 0)
	addNode(t, p, "b", "a", 2, 0)
	addNode(t, p, "c", "b", 0, 3)
	first := runFrame(t, p, 1)
	if first.Sealed {
		t.Fatalf("first frame = %+v, want remaining work", first)
	}
	second := runFrame(t, p, 2)
	if second.Sealed {
		t.Fatalf("second frame = %+v, want remaining work", second)
	}
	third := runFrame(t, p, 3)
	if !third.Sealed {
		t.Fatalf("third frame = %+v, want a sealed frame", third)
	}
	leaf := requireWorld(t, p, "c")
	if leaf.X != 3 || leaf.Y != 3 {
		t.Fatalf("leaf world after three frames = %+v, want (3,3)", leaf)
	}
}

func TestWorldMatrixRejectsStaleSubtree(t *testing.T) {
	p := newScene()
	addNode(t, p, "a", "", 5, 5)
	addNode(t, p, "b", "a", 1, 1)
	runFrame(t, p, 1)
	if _, err := p.MarkDirty("a"); err != nil {
		t.Fatalf("MarkDirty(a) failed: %v", err)
	}
	if _, err := p.WorldMatrix("b"); !errors.Is(err, impl.ErrNotUpdated) {
		t.Fatalf("WorldMatrix(b) with a dirty ancestor = %v, want ErrNotUpdated", err)
	}
	if _, err := p.WorldMatrix("a"); !errors.Is(err, impl.ErrNotUpdated) {
		t.Fatalf("WorldMatrix(a) after mark = %v, want ErrNotUpdated", err)
	}
	runFrame(t, p, 2)
	transform := requireWorld(t, p, "b")
	if transform.X != 6 || transform.Y != 6 {
		t.Fatalf("child world after parent move = %+v, want (6,6)", transform)
	}
	if _, err := p.WorldMatrix("missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("WorldMatrix(missing) error = %v, want ErrNodeNotFound", err)
	}
}

func TestReparentMarksSubtreeAndRecomputes(t *testing.T) {
	p := newScene()
	addNode(t, p, "a", "", 0, 0)
	addNode(t, p, "b", "a", 1, 0)
	addNode(t, p, "c", "b", 0, 2)
	addNode(t, p, "d", "", 10, 0)
	runFrame(t, p, 1)
	before := requireWorld(t, p, "b")

	moved, err := p.Reparent("b", "d")
	if err != nil {
		t.Fatalf("Reparent(b, d) failed: %v", err)
	}
	if moved.ParentID != "d" || moved.Depth != 1 || !moved.Dirty {
		t.Fatalf("reparented node = %+v, want depth 1 under d and dirty", moved)
	}
	child, ok := p.NodeOf("c")
	if !ok || child.Depth != 2 || !child.Dirty {
		t.Fatalf("child after reparent = %+v, %v; want depth 2 and dirty", child, ok)
	}
	info, _ := p.Explain("b")
	if info.Pending != 2 {
		t.Fatalf("pending below b = %d, want 2", info.Pending)
	}
	runFrame(t, p, 2)
	recomputed := requireWorld(t, p, "b")
	if recomputed.X != 11 || recomputed.Y != 0 {
		t.Fatalf("reparented world = %+v, want (11,0)", recomputed)
	}
	if recomputed.WorldVersion <= before.WorldVersion {
		t.Fatalf("world version after reparent = %d, want above %d", recomputed.WorldVersion, before.WorldVersion)
	}
	deep := requireWorld(t, p, "c")
	if deep.X != 11 || deep.Y != 2 {
		t.Fatalf("subtree leaf world = %+v, want (11,2)", deep)
	}
}

func TestReparentRejectsCycle(t *testing.T) {
	p := newScene()
	addNode(t, p, "a", "", 0, 0)
	addNode(t, p, "b", "a", 1, 0)
	addNode(t, p, "c", "b", 0, 1)
	if _, err := p.Reparent("a", "c"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("cycle reparent error = %v, want ErrCycle", err)
	}
	if _, err := p.Reparent("b", "b"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("self reparent error = %v, want ErrCycle", err)
	}
	if _, err := p.Reparent("missing", "a"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown node reparent error = %v, want ErrNodeNotFound", err)
	}
	if _, err := p.Reparent("b", "missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown parent reparent error = %v, want ErrNodeNotFound", err)
	}
	node, ok := p.NodeOf("b")
	if !ok || node.ParentID != "a" {
		t.Fatalf("node after rejected reparent = %+v, %v; want parent a", node, ok)
	}
}

func TestReparentDepthLimit(t *testing.T) {
	p := impl.NewSceneTransformDirtyPropagator(impl.SceneConfig{MaxNodes: 8, MaxDepth: 2, Budget: 8})
	addNode(t, p, "a", "", 0, 0)
	addNode(t, p, "b", "a", 0, 0)
	addNode(t, p, "c", "b", 0, 0)
	addNode(t, p, "x", "", 5, 0)
	addNode(t, p, "y", "x", 0, 0)
	if _, err := p.Reparent("b", "y"); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("deep reparent error = %v, want ErrDepthLimit", err)
	}
	moved, err := p.Reparent("c", "x")
	if err != nil {
		t.Fatalf("Reparent(c, x) failed: %v", err)
	}
	if moved.Depth != 1 || moved.ParentID != "x" {
		t.Fatalf("moved leaf = %+v, want depth 1 under x", moved)
	}
}

func TestSetBudgetRules(t *testing.T) {
	p := newScene()
	addNode(t, p, "a", "", 0, 0)
	addNode(t, p, "b", "a", 1, 0)
	addNode(t, p, "c", "b", 0, 1)
	addNode(t, p, "d", "c", 0, 1)
	if err := p.SetBudget(0); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("zero budget error = %v, want ErrInvalidBudget", err)
	}
	if err := p.SetBudget(-2); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("negative budget error = %v, want ErrInvalidBudget", err)
	}
	if err := p.SetBudget(2); err != nil {
		t.Fatalf("SetBudget(2) failed: %v", err)
	}
	if _, err := p.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	wave, err := p.UpdateWave()
	if err != nil {
		t.Fatalf("UpdateWave failed: %v", err)
	}
	if wave.Budget != 2 || wave.Updated != 2 {
		t.Fatalf("wave = %+v, want budget 2 with two updates", wave)
	}
	result, err := p.Flush()
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if result.Remaining != 2 {
		t.Fatalf("remaining nodes = %d, want 2", result.Remaining)
	}
}

func TestExplainPendingCounts(t *testing.T) {
	p := newScene()
	addNode(t, p, "a", "", 0, 0)
	addNode(t, p, "b", "a", 1, 0)
	addNode(t, p, "c", "a", 2, 0)
	addNode(t, p, "d", "b", 0, 1)
	info, ok := p.Explain("a")
	if !ok || info.Pending != 4 {
		t.Fatalf("root explanation = %+v, %v; want 4 pending", info, ok)
	}
	runFrame(t, p, 1)
	info, _ = p.Explain("a")
	if info.Pending != 0 || info.SubtreeDirty || info.Reason != "clean" {
		t.Fatalf("root explanation after frame = %+v, want clean", info)
	}
	if _, err := p.MarkDirty("d"); err != nil {
		t.Fatalf("MarkDirty(d) failed: %v", err)
	}
	info, _ = p.Explain("a")
	if !info.SubtreeDirty || info.Pending != 1 || info.Reason != "descendant_changed" {
		t.Fatalf("root explanation after leaf mark = %+v, want one pending descendant", info)
	}
}

func TestConcurrentMarkDirtyIsAtomic(t *testing.T) {
	p := newScene()
	addNode(t, p, "a", "", 0, 0)
	addNode(t, p, "b", "a", 1, 0)
	runFrame(t, p, 1)
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := p.MarkDirty("b")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent MarkDirty failed: %v", err)
		}
	}
	node, ok := p.NodeOf("b")
	if !ok || node.LocalVersion != uint64(1+workers) {
		t.Fatalf("local version = %d, %v; want %d", node.LocalVersion, ok, 1+workers)
	}
}

func TestSnapshotRestore(t *testing.T) {
	p := newScene()
	addNode(t, p, "a", "", 2, 3)
	addNode(t, p, "b", "a", 1, 1)
	runFrame(t, p, 1)
	if _, err := p.MarkDirty("b"); err != nil {
		t.Fatalf("MarkDirty(b) failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSceneTransformDirtyPropagator(impl.SceneConfig{MaxNodes: 1, MaxDepth: 1, Budget: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	root := requireWorld(t, restored, "a")
	if root.X != 2 || root.Y != 3 {
		t.Fatalf("restored root world = %+v, want (2,3)", root)
	}
	if _, err := restored.WorldMatrix("b"); !errors.Is(err, impl.ErrNotUpdated) {
		t.Fatalf("restored dirty node error = %v, want ErrNotUpdated", err)
	}
	runFrame(t, restored, 2)
	child := requireWorld(t, restored, "b")
	if child.X != 3 || child.Y != 4 {
		t.Fatalf("restored child world = %+v, want (3,4)", child)
	}
	if err := restored.Restore([]byte("[]")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.WorldMatrix("a"); err != nil {
		t.Fatalf("WorldMatrix(a) after bad restore failed: %v", err)
	}
}
