package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch57-go-game-render-02"
)

func newMerger(maxPasses int) *impl.CameraPassMerger {
	return impl.NewCameraPassMerger(impl.MergeConfig{MaxPasses: maxPasses})
}

func mustDeclare(t *testing.T, m *impl.CameraPassMerger, camera, key string, reads, writes []string) impl.PassNode {
	t.Helper()
	node, err := m.DeclarePass(camera, key, reads, writes)
	if err != nil {
		t.Fatalf("DeclarePass(%q, %q) failed: %v", camera, key, err)
	}
	return node
}

func mustSequence(t *testing.T, m *impl.CameraPassMerger) []string {
	t.Helper()
	order, err := m.Sequence()
	if err != nil {
		t.Fatalf("Sequence() failed: %v", err)
	}
	return order
}

func nodeIDs(nodes []impl.PassNode) []string {
	ids := make([]string, len(nodes))
	for i, node := range nodes {
		ids[i] = node.ID
	}
	return ids
}

func TestDeclareAndListNodes(t *testing.T) {
	m := newMerger(8)
	shadow := mustDeclare(t, m, "camA", "shadow", nil, []string{"scene"})
	if shadow.ID != "shadow@camA" || shadow.Key != "shadow" || shadow.Disabled {
		t.Fatalf("shadow node = %+v, want enabled shadow@camA", shadow)
	}
	mustDeclare(t, m, "camA", "composite", []string{"scene"}, []string{"color"})
	nodes := m.Nodes()
	if len(nodes) != 2 {
		t.Fatalf("node count = %d, want 2", len(nodes))
	}
	if got := nodeIDs(nodes); !reflect.DeepEqual(got, []string{"shadow@camA", "composite@camA"}) {
		t.Fatalf("node ids = %v, want declaration order", got)
	}
	if !reflect.DeepEqual(nodes[0].Writes, []string{"scene"}) {
		t.Fatalf("shadow writes = %v, want [scene]", nodes[0].Writes)
	}
	if m.Config().MaxPasses != 8 {
		t.Fatalf("config = %+v, want MaxPasses 8", m.Config())
	}
}

func TestDeclareValidation(t *testing.T) {
	m := newMerger(8)
	if _, err := m.DeclarePass("  ", "shadow", nil, []string{"scene"}); !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("blank camera error = %v, want ErrInvalidPass", err)
	}
	if _, err := m.DeclarePass("camA", " ", nil, []string{"scene"}); !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("blank key error = %v, want ErrInvalidPass", err)
	}
	if _, err := m.DeclarePass("camA", "shadow", []string{" "}, nil); !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("blank resource error = %v, want ErrInvalidPass", err)
	}
	mustDeclare(t, m, "camA", "shadow", nil, []string{"scene"})
	if _, err := m.DeclarePass("camA", "shadow", nil, []string{"scene"}); !errors.Is(err, impl.ErrPassExists) {
		t.Fatalf("duplicate pass error = %v, want ErrPassExists", err)
	}
	if err := m.DisablePass("camA", "missing"); !errors.Is(err, impl.ErrPassNotFound) {
		t.Fatalf("disable missing pass error = %v, want ErrPassNotFound", err)
	}
}

func TestCameraOrderValidation(t *testing.T) {
	m := newMerger(8)
	if err := m.SetCameraOrder(nil); !errors.Is(err, impl.ErrBadCameraOrder) {
		t.Fatalf("empty camera order error = %v, want ErrBadCameraOrder", err)
	}
	if err := m.SetCameraOrder([]string{"camA", "camA"}); !errors.Is(err, impl.ErrBadCameraOrder) {
		t.Fatalf("duplicate camera error = %v, want ErrBadCameraOrder", err)
	}
	if err := m.SetCameraOrder([]string{" "}); !errors.Is(err, impl.ErrBadCameraOrder) {
		t.Fatalf("blank camera error = %v, want ErrBadCameraOrder", err)
	}
	if err := m.SetCameraOrder([]string{"camB", "camA"}); err != nil {
		t.Fatalf("valid camera order failed: %v", err)
	}
}

func TestMergeSameKeyAndSets(t *testing.T) {
	m := newMerger(8)
	mustDeclare(t, m, "camA", "shadow", []string{"scene"}, []string{"depth"})
	mustDeclare(t, m, "camB", "shadow", []string{"scene"}, []string{"depth"})
	merged, err := m.Merge()
	if err != nil {
		t.Fatalf("Merge() failed: %v", err)
	}
	if merged != 1 {
		t.Fatalf("merged count = %d, want 1", merged)
	}
	nodes := m.Nodes()
	if len(nodes) != 1 {
		t.Fatalf("node count = %d, want 1", len(nodes))
	}
	if !reflect.DeepEqual(nodes[0].Cameras, []string{"camA", "camB"}) {
		t.Fatalf("owners = %v, want [camA camB]", nodes[0].Cameras)
	}
	if order := mustSequence(t, m); !reflect.DeepEqual(order, []string{"shadow@camA"}) {
		t.Fatalf("sequence = %v, want single merged pass", order)
	}
}

func TestMergeKeepsDifferentReads(t *testing.T) {
	m := newMerger(8)
	mustDeclare(t, m, "camA", "lighting", []string{"r1"}, []string{"x"})
	mustDeclare(t, m, "camB", "lighting", []string{"r2"}, []string{"x"})
	merged, err := m.Merge()
	if err != nil {
		t.Fatalf("Merge() failed: %v", err)
	}
	if merged != 2 {
		t.Fatalf("merged count = %d, want 2", merged)
	}
	ids := nodeIDs(m.Nodes())
	if !reflect.DeepEqual(ids, []string{"lighting@camA", "lighting@camB"}) {
		t.Fatalf("node ids = %v, want separate nodes", ids)
	}
}

func TestWriteBeforeRead(t *testing.T) {
	m := newMerger(8)
	if err := m.SetCameraOrder([]string{"camA", "camB"}); err != nil {
		t.Fatalf("SetCameraOrder failed: %v", err)
	}
	mustDeclare(t, m, "camB", "sample", []string{"depth"}, []string{"color"})
	mustDeclare(t, m, "camA", "shadow", nil, []string{"depth"})
	order := mustSequence(t, m)
	if !reflect.DeepEqual(order, []string{"shadow@camA", "sample@camB"}) {
		t.Fatalf("sequence = %v, want writer before reader", order)
	}
}

func TestStableTieBreak(t *testing.T) {
	m := newMerger(8)
	if err := m.SetCameraOrder([]string{"camB", "camA"}); err != nil {
		t.Fatalf("SetCameraOrder failed: %v", err)
	}
	mustDeclare(t, m, "camA", "p1", nil, []string{"r1"})
	mustDeclare(t, m, "camA", "p2", nil, []string{"r2"})
	mustDeclare(t, m, "camB", "p3", nil, []string{"r3"})
	order := mustSequence(t, m)
	if !reflect.DeepEqual(order, []string{"p3@camB", "p1@camA", "p2@camA"}) {
		t.Fatalf("sequence = %v, want camera order then declaration order", order)
	}
}

func TestDisablePassRemovedFromOrder(t *testing.T) {
	m := newMerger(8)
	if err := m.SetCameraOrder([]string{"camA", "camB", "camC"}); err != nil {
		t.Fatalf("SetCameraOrder failed: %v", err)
	}
	mustDeclare(t, m, "camA", "write-x", nil, []string{"x"})
	mustDeclare(t, m, "camB", "middle", []string{"x"}, []string{"y"})
	mustDeclare(t, m, "camC", "read-y", []string{"y"}, nil)
	if err := m.DisablePass("camB", "middle"); err != nil {
		t.Fatalf("DisablePass failed: %v", err)
	}
	order := mustSequence(t, m)
	if !reflect.DeepEqual(order, []string{"write-x@camA", "read-y@camC"}) {
		t.Fatalf("sequence = %v, want disabled middle pass removed", order)
	}
	for _, node := range m.Nodes() {
		if node.ID == "middle@camB" {
			if !node.Disabled {
				t.Fatalf("middle node not marked disabled: %+v", node)
			}
			return
		}
	}
	t.Fatalf("disabled node missing from Nodes()")
}

func TestCycleRejectedKeepsPreviousOrder(t *testing.T) {
	m := newMerger(8)
	if err := m.SetCameraOrder([]string{"camA", "camB", "camC"}); err != nil {
		t.Fatalf("SetCameraOrder failed: %v", err)
	}
	mustDeclare(t, m, "camA", "a", []string{"z"}, []string{"x"})
	mustDeclare(t, m, "camB", "b", []string{"x"}, []string{"y"})
	first, err := m.Publish()
	if err != nil {
		t.Fatalf("first Publish failed: %v", err)
	}
	if !reflect.DeepEqual(first.Nodes, []string{"a@camA", "b@camB"}) {
		t.Fatalf("first order = %v, want [a b]", first.Nodes)
	}
	mustDeclare(t, m, "camC", "c", []string{"y"}, []string{"z"})
	if _, err := m.Publish(); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("cycle publish error = %v, want ErrCycle", err)
	}
	order, ok := m.Order()
	if !ok || order.Frame != first.Frame {
		t.Fatalf("order after cycle = %+v/%v, want frame %d", order, ok, first.Frame)
	}
	if !reflect.DeepEqual(order.Nodes, first.Nodes) {
		t.Fatalf("order after cycle = %v, want previous %v", order.Nodes, first.Nodes)
	}
	if m.Frame() != first.Frame {
		t.Fatalf("frame = %d, want %d", m.Frame(), first.Frame)
	}
}

func TestBudgetExceeded(t *testing.T) {
	m := newMerger(2)
	mustDeclare(t, m, "camA", "p1", nil, []string{"r1"})
	mustDeclare(t, m, "camB", "p2", nil, []string{"r2"})
	mustDeclare(t, m, "camC", "p3", nil, []string{"r3"})
	if _, err := m.Merge(); !errors.Is(err, impl.ErrPassBudget) {
		t.Fatalf("merge over budget error = %v, want ErrPassBudget", err)
	}
	if _, err := m.Sequence(); !errors.Is(err, impl.ErrPassBudget) {
		t.Fatalf("sequence over budget error = %v, want ErrPassBudget", err)
	}
	if _, err := m.Publish(); !errors.Is(err, impl.ErrPassBudget) {
		t.Fatalf("publish over budget error = %v, want ErrPassBudget", err)
	}
	if m.Frame() != 0 {
		t.Fatalf("frame = %d, want 0 after rejected publish", m.Frame())
	}
	if err := m.SetBudget(3); err != nil {
		t.Fatalf("SetBudget failed: %v", err)
	}
	if _, err := m.Publish(); err != nil {
		t.Fatalf("Publish after budget raise failed: %v", err)
	}
	if m.Frame() != 1 {
		t.Fatalf("frame = %d, want 1", m.Frame())
	}
}

func TestPublishIncrementsFrame(t *testing.T) {
	m := newMerger(8)
	mustDeclare(t, m, "camA", "p1", nil, []string{"r1"})
	mustDeclare(t, m, "camB", "p2", nil, []string{"r2"})
	first, err := m.Publish()
	if err != nil {
		t.Fatalf("first Publish failed: %v", err)
	}
	if first.Frame != 1 || !reflect.DeepEqual(first.Nodes, []string{"p1@camA", "p2@camB"}) {
		t.Fatalf("first publish = %+v, want frame 1 ordered passes", first)
	}
	second, err := m.Publish()
	if err != nil {
		t.Fatalf("second Publish failed: %v", err)
	}
	if second.Frame != 2 || m.Frame() != 2 {
		t.Fatalf("second publish frame = %d/%d, want 2", second.Frame, m.Frame())
	}
	order, ok := m.Order()
	if !ok || order.Frame != 2 {
		t.Fatalf("Order() = %+v/%v, want frame 2", order, ok)
	}
	if !reflect.DeepEqual(mustSequence(t, m), order.Nodes) {
		t.Fatalf("Sequence() and published order diverged")
	}
}

func TestCameraOrderChangeResequences(t *testing.T) {
	m := newMerger(8)
	mustDeclare(t, m, "camA", "p1", nil, []string{"r1"})
	mustDeclare(t, m, "camB", "p2", nil, []string{"r2"})
	first, err := m.Publish()
	if err != nil {
		t.Fatalf("first Publish failed: %v", err)
	}
	if !reflect.DeepEqual(first.Nodes, []string{"p1@camA", "p2@camB"}) {
		t.Fatalf("first order = %v, want p1 then p2", first.Nodes)
	}
	if err := m.SetCameraOrder([]string{"camB", "camA"}); err != nil {
		t.Fatalf("SetCameraOrder failed: %v", err)
	}
	second, err := m.Publish()
	if err != nil {
		t.Fatalf("second Publish failed: %v", err)
	}
	if !reflect.DeepEqual(second.Nodes, []string{"p2@camB", "p1@camA"}) {
		t.Fatalf("second order = %v, want p2 then p1", second.Nodes)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	m := newMerger(8)
	if err := m.SetCameraOrder([]string{"camA", "camB"}); err != nil {
		t.Fatalf("SetCameraOrder failed: %v", err)
	}
	mustDeclare(t, m, "camA", "shadow", nil, []string{"depth"})
	mustDeclare(t, m, "camB", "sample", []string{"depth"}, []string{"color"})
	if _, err := m.Publish(); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMerger(1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Frame() != 1 {
		t.Fatalf("restored frame = %d, want 1", restored.Frame())
	}
	order, ok := restored.Order()
	if !ok || !reflect.DeepEqual(order.Nodes, []string{"shadow@camA", "sample@camB"}) {
		t.Fatalf("restored order = %+v/%v, want shadow before sample", order, ok)
	}
	if got := mustSequence(t, restored); !reflect.DeepEqual(got, order.Nodes) {
		t.Fatalf("restored sequence = %v, want %v", got, order.Nodes)
	}
	if len(restored.Nodes()) != 2 {
		t.Fatalf("restored node count = %d, want 2", len(restored.Nodes()))
	}
}

func TestRestoreMalformedKeepsState(t *testing.T) {
	m := newMerger(8)
	mustDeclare(t, m, "camA", "p1", nil, []string{"r1"})
	if _, err := m.Publish(); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if err := m.Restore([]byte("not json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore([]byte(`{"Config":{"MaxPasses":0}}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("zero budget restore error = %v, want ErrBadSnapshot", err)
	}
	if m.Frame() != 1 {
		t.Fatalf("frame after failed restore = %d, want 1", m.Frame())
	}
	if order, ok := m.Order(); !ok || !reflect.DeepEqual(order.Nodes, []string{"p1@camA"}) {
		t.Fatalf("order after failed restore = %+v/%v, want preserved", order, ok)
	}
}

func TestEmptyGraphPublish(t *testing.T) {
	m := newMerger(4)
	order, err := m.Sequence()
	if err != nil {
		t.Fatalf("empty Sequence failed: %v", err)
	}
	if len(order) != 0 {
		t.Fatalf("empty sequence = %v, want empty", order)
	}
	published, err := m.Publish()
	if err != nil {
		t.Fatalf("empty Publish failed: %v", err)
	}
	if published.Frame != 1 || len(published.Nodes) != 0 {
		t.Fatalf("empty publish = %+v, want frame 1 with no passes", published)
	}
	if len(m.Nodes()) != 0 {
		t.Fatalf("empty Nodes() = %v, want none", m.Nodes())
	}
}
