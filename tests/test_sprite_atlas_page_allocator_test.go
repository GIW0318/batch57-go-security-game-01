package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-04"
)

func newAtlas(t *testing.T, cfg impl.AtlasConfig) *impl.SpriteAtlasPageAllocator {
	t.Helper()
	a, err := impl.NewSpriteAtlasPageAllocator(cfg)
	if err != nil {
		t.Fatalf("NewSpriteAtlasPageAllocator(%+v) failed: %v", cfg, err)
	}
	if a == nil {
		t.Fatalf("NewSpriteAtlasPageAllocator(%+v) returned nil", cfg)
	}
	return a
}

func defaultAtlas(t *testing.T) *impl.SpriteAtlasPageAllocator {
	t.Helper()
	return newAtlas(t, impl.AtlasConfig{
		MaxPages:               4,
		SlotsPerPage:           4,
		GridColumns:            4,
		RetentionFrames:        2,
		MaxCompactionsPerFrame: 2,
	})
}

func mustAcquire(t *testing.T, a *impl.SpriteAtlasPageAllocator, entryID, sizeClass string) impl.AtlasEntry {
	t.Helper()
	entry, err := a.Acquire(entryID, sizeClass)
	if err != nil {
		t.Fatalf("Acquire(%q, %q) failed: %v", entryID, sizeClass, err)
	}
	return entry
}

func mustRelease(t *testing.T, a *impl.SpriteAtlasPageAllocator, entryID string) impl.AtlasEntry {
	t.Helper()
	entry, err := a.Release(entryID)
	if err != nil {
		t.Fatalf("Release(%q) failed: %v", entryID, err)
	}
	return entry
}

func TestAcquireAssignsDeterministicSlotsAndUV(t *testing.T) {
	a := defaultAtlas(t)
	first := mustAcquire(t, a, "hero-idle", "small")
	if first.PageID != 0 || first.Slot != 0 {
		t.Fatalf("first entry at page %d slot %d, want page 0 slot 0", first.PageID, first.Slot)
	}
	if want := (impl.Rect{U0: 0, V0: 0, U1: 0.25, V1: 1}); first.UV != want {
		t.Fatalf("first UV = %+v, want %+v", first.UV, want)
	}
	if first.PinCount != 0 || first.Released {
		t.Fatalf("first entry = %+v, want live and unpinned", first)
	}
	second := mustAcquire(t, a, "hero-run", "small")
	if second.PageID != 0 || second.Slot != 1 {
		t.Fatalf("second entry at page %d slot %d, want page 0 slot 1", second.PageID, second.Slot)
	}
	if want := (impl.Rect{U0: 0.25, V0: 0, U1: 0.5, V1: 1}); second.UV != want {
		t.Fatalf("second UV = %+v, want %+v", second.UV, want)
	}
	if got := a.CurrentFrame(); got != 0 {
		t.Fatalf("CurrentFrame() = %d, want 0", got)
	}
}

func TestAcquireRejectsBlankAndDuplicateEntries(t *testing.T) {
	a := defaultAtlas(t)
	if _, err := a.Acquire("  ", "small"); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank entry error = %v, want ErrInvalidEntry", err)
	}
	if _, err := a.Acquire("hero", ""); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank size class error = %v, want ErrInvalidEntry", err)
	}
	mustAcquire(t, a, "hero", "small")
	if _, err := a.Acquire("hero", "large"); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate entry error = %v, want ErrEntryExists", err)
	}
}

func TestPageLimitStopsFurtherPlacement(t *testing.T) {
	a := newAtlas(t, impl.AtlasConfig{
		MaxPages:               1,
		SlotsPerPage:           1,
		GridColumns:            1,
		RetentionFrames:        1,
		MaxCompactionsPerFrame: 1,
	})
	kept := mustAcquire(t, a, "only", "small")
	if _, err := a.Acquire("overflow", "small"); !errors.Is(err, impl.ErrPageLimit) {
		t.Fatalf("page limit error = %v, want ErrPageLimit", err)
	}
	uv, ok := a.ResolveUV(kept.ID)
	if !ok || uv != kept.UV {
		t.Fatalf("ResolveUV(%q) = %+v, %v; want original UV", kept.ID, uv, ok)
	}
}

func TestAcquireOpensNewPageWhenSlotsRunOut(t *testing.T) {
	a := newAtlas(t, impl.AtlasConfig{
		MaxPages:               2,
		SlotsPerPage:           1,
		GridColumns:            1,
		RetentionFrames:        1,
		MaxCompactionsPerFrame: 1,
	})
	mustAcquire(t, a, "first", "small")
	second := mustAcquire(t, a, "second", "small")
	if second.PageID != 1 || second.Slot != 0 {
		t.Fatalf("second entry at page %d slot %d, want page 1 slot 0", second.PageID, second.Slot)
	}
}

func TestSlotBindingStaysWithSizeClass(t *testing.T) {
	a := newAtlas(t, impl.AtlasConfig{
		MaxPages:               2,
		SlotsPerPage:           2,
		GridColumns:            2,
		RetentionFrames:        1,
		MaxCompactionsPerFrame: 1,
	})
	mustAcquire(t, a, "small-a", "small")
	large := mustAcquire(t, a, "large-a", "large")
	if large.Slot != 1 {
		t.Fatalf("large entry slot = %d, want 1", large.Slot)
	}
	third := mustAcquire(t, a, "small-b", "small")
	if third.PageID != 1 || third.Slot != 0 {
		t.Fatalf("third entry at page %d slot %d, want page 1 slot 0", third.PageID, third.Slot)
	}
}

func TestPinAndUnpinAdjustCounts(t *testing.T) {
	a := defaultAtlas(t)
	mustAcquire(t, a, "hero", "small")
	first, err := a.Pin("hero")
	if err != nil {
		t.Fatalf("Pin failed: %v", err)
	}
	if first.PinCount != 1 {
		t.Fatalf("pin count after first pin = %d, want 1", first.PinCount)
	}
	second, err := a.Pin("hero")
	if err != nil {
		t.Fatalf("second Pin failed: %v", err)
	}
	if second.PinCount != 2 {
		t.Fatalf("pin count after second pin = %d, want 2", second.PinCount)
	}
	once, err := a.Unpin("hero")
	if err != nil {
		t.Fatalf("first Unpin failed: %v", err)
	}
	if once.PinCount != 1 {
		t.Fatalf("pin count after first unpin = %d, want 1", once.PinCount)
	}
	twice, err := a.Unpin("hero")
	if err != nil {
		t.Fatalf("second Unpin failed: %v", err)
	}
	if twice.PinCount != 0 {
		t.Fatalf("pin count after second unpin = %d, want 0", twice.PinCount)
	}
	if _, err := a.Unpin("hero"); !errors.Is(err, impl.ErrPinUnderflow) {
		t.Fatalf("underflow error = %v, want ErrPinUnderflow", err)
	}
	if _, err := a.Pin("missing"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("Pin on unknown entry error = %v, want ErrEntryNotFound", err)
	}
}

func TestReleaseIsIdempotent(t *testing.T) {
	a := defaultAtlas(t)
	mustAcquire(t, a, "hero", "small")
	first := mustRelease(t, a, "hero")
	if !first.Released || first.ReleasedAtFrame != 0 || first.LastUsedFrame != 0 {
		t.Fatalf("first release = %+v, want released at frame 0", first)
	}
	if err := a.BeginFrame(3); err != nil {
		t.Fatalf("BeginFrame(3) failed: %v", err)
	}
	second := mustRelease(t, a, "hero")
	if second.ReleasedAtFrame != 0 || second.LastUsedFrame != 0 {
		t.Fatalf("second release = %+v, want first release frame 0", second)
	}
	if _, err := a.Pin("hero"); !errors.Is(err, impl.ErrEntryReleased) {
		t.Fatalf("Pin on released entry error = %v, want ErrEntryReleased", err)
	}
	if _, err := a.Touch("hero"); !errors.Is(err, impl.ErrEntryReleased) {
		t.Fatalf("Touch on released entry error = %v, want ErrEntryReleased", err)
	}
}

func TestBeginFrameRequiresStrictlyIncreasingNumbers(t *testing.T) {
	a := defaultAtlas(t)
	if err := a.BeginFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("BeginFrame(0) error = %v, want ErrFrameOrder", err)
	}
	if err := a.BeginFrame(-1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("BeginFrame(-1) error = %v, want ErrFrameOrder", err)
	}
	if err := a.BeginFrame(3); err != nil {
		t.Fatalf("BeginFrame(3) failed: %v", err)
	}
	if got := a.CurrentFrame(); got != 3 {
		t.Fatalf("CurrentFrame() = %d, want 3", got)
	}
	if err := a.BeginFrame(3); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("BeginFrame(3) again error = %v, want ErrFrameOrder", err)
	}
	if err := a.BeginFrame(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("BeginFrame(2) error = %v, want ErrFrameOrder", err)
	}
}

func TestCompactReclaimsAgedReleasedEntries(t *testing.T) {
	a := defaultAtlas(t)
	mustAcquire(t, a, "a", "small")
	mustAcquire(t, a, "b", "small")
	mustAcquire(t, a, "c", "small")
	mustRelease(t, a, "b")
	mustRelease(t, a, "c")
	if err := a.BeginFrame(5); err != nil {
		t.Fatalf("BeginFrame(5) failed: %v", err)
	}
	report, err := a.CompactPage(0)
	if err != nil {
		t.Fatalf("CompactPage(0) failed: %v", err)
	}
	if len(report.Reclaimed) != 2 || report.Reclaimed[0] != "b" || report.Reclaimed[1] != "c" {
		t.Fatalf("reclaimed = %v, want [b c]", report.Reclaimed)
	}
	if report.Remaining != 1 || report.Sealed {
		t.Fatalf("report = %+v, want one remaining and not sealed", report)
	}
	stats, ok := a.Stats(0)
	if !ok {
		t.Fatalf("Stats(0) not found")
	}
	if stats.UsedSlots != 1 || stats.FreeSlots != 3 || stats.TotalSlots != 4 {
		t.Fatalf("stats = %+v, want used 1 free 3 total 4", stats)
	}
	if _, ok := a.ResolveUV("b"); ok {
		t.Fatalf("ResolveUV(b) still resolves after reclaim")
	}
	if _, err := a.CompactPage(9); !errors.Is(err, impl.ErrPageNotFound) {
		t.Fatalf("compact unknown page error = %v, want ErrPageNotFound", err)
	}
}

func TestCompactRejectsPinnedPage(t *testing.T) {
	a := defaultAtlas(t)
	mustAcquire(t, a, "a", "small")
	mustAcquire(t, a, "b", "small")
	if _, err := a.Pin("a"); err != nil {
		t.Fatalf("Pin(a) failed: %v", err)
	}
	mustRelease(t, a, "b")
	if err := a.BeginFrame(5); err != nil {
		t.Fatalf("BeginFrame(5) failed: %v", err)
	}
	if _, err := a.CompactPage(0); !errors.Is(err, impl.ErrPagePinned) {
		t.Fatalf("compact pinned page error = %v, want ErrPagePinned", err)
	}
	stats, ok := a.Stats(0)
	if !ok || stats.UsedSlots != 2 || stats.PinnedSlots != 1 {
		t.Fatalf("stats after refused compact = %+v, %v; want used 2 pinned 1", stats, ok)
	}
}

func TestCompactionSealsEmptiedPage(t *testing.T) {
	a := defaultAtlas(t)
	mustAcquire(t, a, "a", "small")
	mustAcquire(t, a, "b", "small")
	mustRelease(t, a, "a")
	mustRelease(t, a, "b")
	if err := a.BeginFrame(6); err != nil {
		t.Fatalf("BeginFrame(6) failed: %v", err)
	}
	report, err := a.CompactPage(0)
	if err != nil {
		t.Fatalf("CompactPage(0) failed: %v", err)
	}
	if !report.Sealed || report.Remaining != 0 || len(report.Reclaimed) != 2 {
		t.Fatalf("report = %+v, want two reclaimed, none remaining, sealed", report)
	}
	stats, ok := a.Stats(0)
	if !ok || !stats.Sealed || stats.UsedSlots != 0 {
		t.Fatalf("stats = %+v, %v; want sealed with no used slots", stats, ok)
	}
	next := mustAcquire(t, a, "c", "small")
	if next.PageID != 1 {
		t.Fatalf("entry after seal at page %d, want new page 1", next.PageID)
	}
}

func TestCompactionBudgetIsPerFrame(t *testing.T) {
	a := newAtlas(t, impl.AtlasConfig{
		MaxPages:               4,
		SlotsPerPage:           1,
		GridColumns:            1,
		RetentionFrames:        0,
		MaxCompactionsPerFrame: 1,
	})
	mustAcquire(t, a, "a", "small")
	mustAcquire(t, a, "b", "small")
	mustRelease(t, a, "a")
	mustRelease(t, a, "b")
	if err := a.BeginFrame(4); err != nil {
		t.Fatalf("BeginFrame(4) failed: %v", err)
	}
	if _, err := a.CompactPage(0); err != nil {
		t.Fatalf("first CompactPage(0) failed: %v", err)
	}
	if _, err := a.CompactPage(1); !errors.Is(err, impl.ErrCompactBudget) {
		t.Fatalf("second page compaction error = %v, want ErrCompactBudget", err)
	}
	if err := a.BeginFrame(5); err != nil {
		t.Fatalf("BeginFrame(5) failed: %v", err)
	}
	report, err := a.CompactPage(1)
	if err != nil {
		t.Fatalf("CompactPage(1) after new frame failed: %v", err)
	}
	if len(report.Reclaimed) != 1 || report.Reclaimed[0] != "b" {
		t.Fatalf("reclaimed after new frame = %v, want [b]", report.Reclaimed)
	}
}

func TestResolveUVSurvivesNeighbourCompaction(t *testing.T) {
	a := defaultAtlas(t)
	live := mustAcquire(t, a, "live", "small")
	mustAcquire(t, a, "dead", "small")
	before, ok := a.ResolveUV("live")
	if !ok || before != live.UV {
		t.Fatalf("ResolveUV(live) = %+v, %v; want %+v", before, ok, live.UV)
	}
	mustRelease(t, a, "dead")
	if err := a.BeginFrame(9); err != nil {
		t.Fatalf("BeginFrame(9) failed: %v", err)
	}
	if _, err := a.CompactPage(0); err != nil {
		t.Fatalf("CompactPage(0) failed: %v", err)
	}
	after, ok := a.ResolveUV("live")
	if !ok || after != before {
		t.Fatalf("ResolveUV(live) after compact = %+v, %v; want %+v", after, ok, before)
	}
	names := a.EntriesOnPage(0)
	if len(names) != 1 || names[0] != "live" {
		t.Fatalf("EntriesOnPage(0) = %v, want [live]", names)
	}
}

func TestConcurrentAcquireHasSingleWinner(t *testing.T) {
	a := defaultAtlas(t)
	const workers = 16
	var wg sync.WaitGroup
	results := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := a.Acquire("contended", "small")
			results[idx] = err
		}(i)
	}
	wg.Wait()
	winners := 0
	for _, err := range results {
		if err == nil {
			winners++
			continue
		}
		if !errors.Is(err, impl.ErrEntryExists) {
			t.Fatalf("loser error = %v, want ErrEntryExists", err)
		}
	}
	if winners != 1 {
		t.Fatalf("winners = %d, want exactly 1", winners)
	}
	if stats, ok := a.Stats(0); !ok || stats.UsedSlots != 1 {
		t.Fatalf("stats = %+v, %v; want exactly one used slot", stats, ok)
	}
}

func TestSnapshotRestoreKeepsUVAndPins(t *testing.T) {
	a := defaultAtlas(t)
	hero := mustAcquire(t, a, "hero", "small")
	mustAcquire(t, a, "ghost", "small")
	if _, err := a.Pin("hero"); err != nil {
		t.Fatalf("Pin(hero) failed: %v", err)
	}
	mustRelease(t, a, "ghost")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := defaultAtlas(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	uv, ok := restored.ResolveUV("hero")
	if !ok || uv != hero.UV {
		t.Fatalf("restored UV = %+v, %v; want %+v", uv, ok, hero.UV)
	}
	entry, err := restored.Pin("hero")
	if err != nil {
		t.Fatalf("Pin on restored entry failed: %v", err)
	}
	if entry.PinCount != 2 {
		t.Fatalf("restored pin count = %d, want 2", entry.PinCount)
	}
	if stats, ok := restored.Stats(0); !ok || stats.UsedSlots != 2 {
		t.Fatalf("restored stats = %+v, %v; want two used slots", stats, ok)
	}
	if err := restored.Restore([]byte("broken-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if stats, ok := restored.Stats(0); !ok || stats.UsedSlots != 2 {
		t.Fatalf("stats after bad restore = %+v, %v; want unchanged", stats, ok)
	}
}
