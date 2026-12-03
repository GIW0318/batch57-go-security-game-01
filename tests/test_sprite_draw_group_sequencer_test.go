package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-05"
)

func newSequencer() *impl.SpriteDrawGroupSequencer {
	return impl.NewSpriteDrawGroupSequencer(impl.DrawConfig{MaxGroups: 8})
}

func submitItem(t *testing.T, s *impl.SpriteDrawGroupSequencer, item impl.DrawItem) uint64 {
	t.Helper()
	seq, err := s.Submit(item)
	if err != nil {
		t.Fatalf("Submit(%q) failed: %v", item.ID, err)
	}
	return seq
}

func TestBeginFrameOrderAndSubmitValidation(t *testing.T) {
	s := newSequencer()
	if err := s.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	if err := s.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if err := s.BeginFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward frame error = %v, want ErrFrameOrder", err)
	}
	if got := s.Frame(); got != 1 {
		t.Fatalf("Frame() = %d, want 1", got)
	}
	seq := submitItem(t, s, impl.DrawItem{ID: "sprite-a", Layer: 0, Material: 1, AtlasPage: 0, Depth: 5, Alpha: 255})
	if seq != 1 {
		t.Fatalf("first insert seq = %d, want 1", seq)
	}
	if _, err := s.Submit(impl.DrawItem{ID: " ", Layer: 0, Material: 1, AtlasPage: 0, Alpha: 255}); !errors.Is(err, impl.ErrInvalidItem) {
		t.Fatalf("blank id error = %v, want ErrInvalidItem", err)
	}
	if _, err := s.Submit(impl.DrawItem{ID: "sprite-b", Layer: -1, Material: 1, Alpha: 255}); !errors.Is(err, impl.ErrInvalidItem) {
		t.Fatalf("negative layer error = %v, want ErrInvalidItem", err)
	}
	if _, err := s.Submit(impl.DrawItem{ID: "sprite-b", Layer: 0, Material: 1, Alpha: 256}); !errors.Is(err, impl.ErrInvalidItem) {
		t.Fatalf("alpha range error = %v, want ErrInvalidItem", err)
	}
	if _, err := s.Submit(impl.DrawItem{ID: "sprite-a", Layer: 0, Material: 1, AtlasPage: 0, Alpha: 255}); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate id error = %v, want ErrItemExists", err)
	}
}

func TestSortKeyFields(t *testing.T) {
	s := newSequencer()
	seq := submitItem(t, s, impl.DrawItem{ID: "sprite-a", Layer: 2, Material: 3, AtlasPage: 1, Depth: 9, Alpha: 255})
	key := s.SortKey(impl.DrawItem{ID: "sprite-a", Layer: 2, Material: 3, AtlasPage: 1, Depth: 9, Alpha: 255, InsertSeq: seq})
	want := impl.SortKey{Layer: 2, Material: 3, AtlasPage: 1, Seq: seq}
	if key != want {
		t.Fatalf("SortKey = %+v, want %+v", key, want)
	}
	next := submitItem(t, s, impl.DrawItem{ID: "sprite-b", Layer: 2, Material: 3, AtlasPage: 1, Depth: 1, Alpha: 255})
	if next != seq+1 {
		t.Fatalf("second insert seq = %d, want %d", next, seq+1)
	}
	if key.Seq >= next {
		t.Fatalf("insert seq = %d, want less than %d", key.Seq, next)
	}
}

func TestSameKeyKeepsInsertionOrder(t *testing.T) {
	s := newSequencer()
	submitItem(t, s, impl.DrawItem{ID: "sprite-b", Layer: 0, Material: 1, AtlasPage: 0, Depth: 5, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-a", Layer: 0, Material: 1, AtlasPage: 0, Depth: 5, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-c", Layer: 0, Material: 1, AtlasPage: 0, Depth: 5, Alpha: 255})
	groups, err := s.Publish()
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	want := []string{"sprite-b", "sprite-a", "sprite-c"}
	if !reflect.DeepEqual(groups[0].Items, want) {
		t.Fatalf("group items = %v, want insertion order %v", groups[0].Items, want)
	}
}

func TestMaterialChangeBreaksGroup(t *testing.T) {
	s := newSequencer()
	submitItem(t, s, impl.DrawItem{ID: "sprite-a", Layer: 0, Material: 1, AtlasPage: 0, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-b", Layer: 0, Material: 2, AtlasPage: 0, Alpha: 255})
	groups, err := s.Publish()
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if len(groups) != 2 || groups[0].Material != 1 || groups[1].Material != 2 {
		t.Fatalf("groups = %+v, want one group per material", groups)
	}
	breaks := s.ExplainBreak()
	if len(breaks) != 1 || breaks[0].ItemID != "sprite-b" || breaks[0].Reason != impl.BreakMaterial {
		t.Fatalf("breaks = %+v, want material break at sprite-b", breaks)
	}
}

func TestAtlasPageChangeBreaksGroup(t *testing.T) {
	s := newSequencer()
	submitItem(t, s, impl.DrawItem{ID: "sprite-a", Layer: 0, Material: 1, AtlasPage: 0, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-b", Layer: 0, Material: 1, AtlasPage: 1, Alpha: 255})
	groups, err := s.Publish()
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if len(groups) != 2 || groups[0].AtlasPage != 0 || groups[1].AtlasPage != 1 {
		t.Fatalf("groups = %+v, want one group per atlas page", groups)
	}
	if breaks := s.ExplainBreak(); len(breaks) != 1 || breaks[0].Reason != impl.BreakAtlasPage {
		t.Fatalf("breaks = %+v, want atlas page break", breaks)
	}
}

func TestLayerSortsGroups(t *testing.T) {
	s := newSequencer()
	submitItem(t, s, impl.DrawItem{ID: "sprite-front", Layer: 5, Material: 1, AtlasPage: 0, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-back", Layer: 1, Material: 1, AtlasPage: 0, Alpha: 255})
	groups, err := s.Publish()
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if len(groups) != 2 || groups[0].Layer != 1 || groups[1].Layer != 5 {
		t.Fatalf("groups = %+v, want ascending layer order", groups)
	}
	if groups[0].Items[0] != "sprite-back" || groups[1].Items[0] != "sprite-front" {
		t.Fatalf("group items = %v, %v; want back then front", groups[0].Items, groups[1].Items)
	}
}

func TestZeroAlphaItemsSkipped(t *testing.T) {
	s := newSequencer()
	submitItem(t, s, impl.DrawItem{ID: "sprite-a", Layer: 0, Material: 1, AtlasPage: 0, Depth: 10, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-hidden", Layer: 0, Material: 1, AtlasPage: 0, Depth: 2, Alpha: 0})
	submitItem(t, s, impl.DrawItem{ID: "sprite-b", Layer: 0, Material: 1, AtlasPage: 0, Depth: 5, Alpha: 255})
	groups, err := s.Publish()
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1 merged group", len(groups))
	}
	if !reflect.DeepEqual(groups[0].Items, []string{"sprite-a", "sprite-b"}) {
		t.Fatalf("group items = %v, want hidden item skipped", groups[0].Items)
	}
	if breaks := s.ExplainBreak(); len(breaks) != 0 {
		t.Fatalf("breaks = %+v, want none", breaks)
	}
}

func TestTransparentDepthInversionBreaksGroup(t *testing.T) {
	s := newSequencer()
	submitItem(t, s, impl.DrawItem{ID: "sprite-back", Layer: 0, Material: 1, AtlasPage: 0, Depth: 10, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-glass", Layer: 0, Material: 1, AtlasPage: 0, Depth: 5, Alpha: 128})
	groups, err := s.Publish()
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want forced break at transparent inversion", len(groups))
	}
	breaks := s.ExplainBreak()
	if len(breaks) != 1 || breaks[0].Index != 1 || breaks[0].ItemID != "sprite-glass" || breaks[0].Reason != impl.BreakTransparency {
		t.Fatalf("breaks = %+v, want transparency break at index 1", breaks)
	}
}

func TestOpaqueDepthInversionKeepsGroup(t *testing.T) {
	s := newSequencer()
	submitItem(t, s, impl.DrawItem{ID: "sprite-back", Layer: 0, Material: 1, AtlasPage: 0, Depth: 10, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-front", Layer: 0, Material: 1, AtlasPage: 0, Depth: 5, Alpha: 255})
	groups, err := s.Publish()
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if len(groups) != 1 || !reflect.DeepEqual(groups[0].Items, []string{"sprite-back", "sprite-front"}) {
		t.Fatalf("groups = %+v, want one group keeping opaque order", groups)
	}
	if breaks := s.ExplainBreak(); len(breaks) != 0 {
		t.Fatalf("breaks = %+v, want none for opaque inversion", breaks)
	}
}

func TestGroupBudgetKeepsPreviousTable(t *testing.T) {
	s := impl.NewSpriteDrawGroupSequencer(impl.DrawConfig{MaxGroups: 3})
	submitItem(t, s, impl.DrawItem{ID: "sprite-a", Layer: 0, Material: 1, AtlasPage: 0, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-b", Layer: 0, Material: 2, AtlasPage: 0, Alpha: 255})
	published, err := s.Publish()
	if err != nil {
		t.Fatalf("first Publish failed: %v", err)
	}
	if len(published) != 2 {
		t.Fatalf("first publish groups = %d, want 2", len(published))
	}
	submitItem(t, s, impl.DrawItem{ID: "sprite-c", Layer: 0, Material: 3, AtlasPage: 0, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-d", Layer: 0, Material: 4, AtlasPage: 0, Alpha: 255})
	if _, err := s.Publish(); !errors.Is(err, impl.ErrGroupBudget) {
		t.Fatalf("over budget error = %v, want ErrGroupBudget", err)
	}
	kept := s.Groups()
	if len(kept) != 2 || kept[0].Items[0] != "sprite-a" || kept[1].Items[0] != "sprite-b" {
		t.Fatalf("published table = %+v, want previous two groups kept", kept)
	}
	if err := s.SetBudget(6); err != nil {
		t.Fatalf("SetBudget(6) failed: %v", err)
	}
	groups, err := s.Publish()
	if err != nil {
		t.Fatalf("Publish after budget raise failed: %v", err)
	}
	if len(groups) != 4 {
		t.Fatalf("groups after budget raise = %d, want 4", len(groups))
	}
}

func TestSetBudgetValidation(t *testing.T) {
	s := impl.NewSpriteDrawGroupSequencer(impl.DrawConfig{MaxGroups: 8})
	if err := s.SetBudget(0); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("zero budget error = %v, want ErrInvalidBudget", err)
	}
	if err := s.SetBudget(-3); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("negative budget error = %v, want ErrInvalidBudget", err)
	}
	if err := s.SetBudget(2); err != nil {
		t.Fatalf("SetBudget(2) failed: %v", err)
	}
	for idx, id := range []string{"sprite-a", "sprite-b", "sprite-c"} {
		submitItem(t, s, impl.DrawItem{ID: id, Layer: 0, Material: idx + 1, AtlasPage: 0, Alpha: 255})
	}
	if _, err := s.Publish(); !errors.Is(err, impl.ErrGroupBudget) {
		t.Fatalf("three groups over budget error = %v, want ErrGroupBudget", err)
	}
	if err := s.SetBudget(5); err != nil {
		t.Fatalf("SetBudget(5) failed: %v", err)
	}
	groups, err := s.Publish()
	if err != nil || len(groups) != 3 {
		t.Fatalf("publish with raised budget = %+v, %v; want three groups", groups, err)
	}
	if got := s.Config().MaxGroups; got != 5 {
		t.Fatalf("config budget = %d, want 5", got)
	}
}

func TestExplainBreakReasons(t *testing.T) {
	s := newSequencer()
	submitItem(t, s, impl.DrawItem{ID: "sprite-a", Layer: 0, Material: 1, AtlasPage: 1, Depth: 10, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-b", Layer: 0, Material: 2, AtlasPage: 1, Depth: 10, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-c", Layer: 0, Material: 2, AtlasPage: 2, Depth: 10, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-d", Layer: 0, Material: 2, AtlasPage: 2, Depth: 2, Alpha: 128})
	if _, err := s.Publish(); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	breaks := s.ExplainBreak()
	if len(breaks) != 3 {
		t.Fatalf("breaks = %+v, want three reasons", breaks)
	}
	if breaks[0].ItemID != "sprite-b" || breaks[0].Reason != impl.BreakMaterial || breaks[0].Index != 1 {
		t.Fatalf("first break = %+v, want material at index 1", breaks[0])
	}
	if breaks[1].ItemID != "sprite-c" || breaks[1].Reason != impl.BreakAtlasPage || breaks[1].Index != 2 {
		t.Fatalf("second break = %+v, want atlas page at index 2", breaks[1])
	}
	if breaks[2].ItemID != "sprite-d" || breaks[2].Reason != impl.BreakTransparency || breaks[2].Index != 3 {
		t.Fatalf("third break = %+v, want transparency at index 3", breaks[2])
	}
}

func TestPublishIsDeterministic(t *testing.T) {
	s := newSequencer()
	for idx, id := range []string{"sprite-a", "sprite-b", "sprite-c", "sprite-d"} {
		submitItem(t, s, impl.DrawItem{ID: id, Layer: idx % 2, Material: idx % 3, AtlasPage: idx % 2, Depth: idx, Alpha: 255})
	}
	first, err := s.Publish()
	if err != nil {
		t.Fatalf("first Publish failed: %v", err)
	}
	second, err := s.Publish()
	if err != nil {
		t.Fatalf("second Publish failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("published tables differ: %+v vs %+v", first, second)
	}
	if !reflect.DeepEqual(s.Groups(), first) {
		t.Fatalf("Groups() = %+v, want published table %+v", s.Groups(), first)
	}
	built, err := s.BuildGroups()
	if err != nil {
		t.Fatalf("BuildGroups failed: %v", err)
	}
	if !reflect.DeepEqual(built, first) {
		t.Fatalf("BuildGroups = %+v, want same table as Publish %+v", built, first)
	}
}

func TestConcurrentSubmitUniqueSequence(t *testing.T) {
	s := newSequencer()
	const workers = 40
	var wg sync.WaitGroup
	seqs := make(chan uint64, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			seq, err := s.Submit(impl.DrawItem{
				ID:        "sprite-" + string(rune('a'+idx%26)) + string(rune('a'+idx/26)),
				Layer:     0,
				Material:  1,
				AtlasPage: 0,
				Alpha:     255,
			})
			seqs <- seq
			errs <- err
		}(i)
	}
	wg.Wait()
	close(seqs)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Submit failed: %v", err)
		}
	}
	seen := map[uint64]bool{}
	for seq := range seqs {
		if seq < 1 || seq > workers {
			t.Fatalf("insert seq = %d, want within 1..%d", seq, workers)
		}
		if seen[seq] {
			t.Fatalf("insert seq %d handed out twice", seq)
		}
		seen[seq] = true
	}
	if len(seen) != workers {
		t.Fatalf("distinct seqs = %d, want %d", len(seen), workers)
	}
	groups, err := s.Publish()
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if len(groups) != 1 || len(groups[0].Items) != workers {
		t.Fatalf("groups = %+v, want one group with %d items", groups, workers)
	}
}

func TestSnapshotRestoreKeepsFrame(t *testing.T) {
	s := newSequencer()
	if err := s.BeginFrame(2); err != nil {
		t.Fatalf("BeginFrame(2) failed: %v", err)
	}
	submitItem(t, s, impl.DrawItem{ID: "sprite-a", Layer: 0, Material: 1, AtlasPage: 0, Alpha: 255})
	submitItem(t, s, impl.DrawItem{ID: "sprite-b", Layer: 0, Material: 2, AtlasPage: 0, Alpha: 255})
	if _, err := s.Publish(); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSequencer()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Frame(); got != 2 {
		t.Fatalf("restored frame = %d, want 2", got)
	}
	groups := restored.Groups()
	if len(groups) != 2 || groups[0].Items[0] != "sprite-a" || groups[1].Items[0] != "sprite-b" {
		t.Fatalf("restored groups = %+v, want published table", groups)
	}
	if err := restored.BeginFrame(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("restored frame order error = %v, want ErrFrameOrder", err)
	}
	if err := restored.BeginFrame(3); err != nil {
		t.Fatalf("BeginFrame(3) after restore failed: %v", err)
	}
	cleared, err := restored.Publish()
	if err != nil {
		t.Fatalf("Publish after new frame failed: %v", err)
	}
	if len(cleared) != 0 {
		t.Fatalf("groups after new frame = %+v, want empty", cleared)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Frame(); got != 3 {
		t.Fatalf("frame after bad restore = %d, want 3", got)
	}
}
