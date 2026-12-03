package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-game-dev-04"
)

func newPool(t *testing.T, cfg impl.MatchConfig) *impl.MatchPoolWidener {
	t.Helper()
	if cfg.MatchSize == 0 {
		cfg.MatchSize = 5
	}
	return impl.NewMatchPoolWidener(cfg)
}

func addEntry(t *testing.T, m *impl.MatchPoolWidener, id string, partySize, mmr int, tick int64) impl.PoolEntry {
	t.Helper()
	entry, err := m.AddEntry(id, "team-"+id, partySize, mmr, tick)
	if err != nil {
		t.Fatalf("AddEntry(%s): %v", id, err)
	}
	return entry
}

func TestConfigDefaults(t *testing.T) {
	m := impl.NewMatchPoolWidener(impl.MatchConfig{})
	cfg := m.Config()
	if cfg.MaxEntries != 100 || cfg.BaseWindow != 50 || cfg.StepWidth != 25 || cfg.MaxWindow != 200 || cfg.MatchSize != 10 || cfg.MaxWaitTicks != 30 {
		t.Fatalf("defaults = %+v", cfg)
	}
}

func TestAddEntryValid(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	entry := addEntry(t, m, "a", 2, 1000, 7)
	if entry.State != impl.EntryWaiting {
		t.Fatalf("state = %q, want waiting", entry.State)
	}
	if entry.WindowStep != 0 || entry.JoinedTick != 7 {
		t.Fatalf("entry = %+v, want step 0 joined 7", entry)
	}
	window, ok := m.WindowFor("a")
	if !ok || window != 50 {
		t.Fatalf("WindowFor = (%d, %v), want (50, true)", window, ok)
	}
}

func TestAddEntryValidation(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	if _, err := m.AddEntry("", "team", 2, 1000, 0); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank entry = %v, want ErrInvalidEntry", err)
	}
	if _, err := m.AddEntry("a", "team", 0, 1000, 0); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("zero party size = %v, want ErrInvalidEntry", err)
	}
	if _, err := m.AddEntry("a", "team", 6, 1000, 0); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("party above match size = %v, want ErrInvalidEntry", err)
	}
	addEntry(t, m, "a", 2, 1000, 5)
	if _, err := m.AddEntry("a", "team", 2, 1000, 5); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate entry = %v, want ErrEntryExists", err)
	}
	if _, err := m.AddEntry("b", "team", 2, 1000, 4); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("earlier tick = %v, want ErrTickOrder", err)
	}
}

func TestPoolFull(t *testing.T) {
	m := newPool(t, impl.MatchConfig{MaxEntries: 2})
	addEntry(t, m, "a", 2, 1000, 0)
	addEntry(t, m, "b", 3, 1000, 0)
	if _, err := m.AddEntry("c", "team-c", 2, 1000, 0); !errors.Is(err, impl.ErrPoolFull) {
		t.Fatalf("third addEntry = %v, want ErrPoolFull", err)
	}
	if _, ok := m.Entry("c"); ok {
		t.Fatalf("rejected entry was stored in the pool")
	}
}

func TestAdvanceOneStepPerTick(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	addEntry(t, m, "a", 2, 1000, 0)
	advanced, err := m.Advance(1)
	if err != nil {
		t.Fatalf("Advance 1: %v", err)
	}
	if advanced != 1 {
		t.Fatalf("advanced = %d, want 1", advanced)
	}
	if window, _ := m.WindowFor("a"); window != 75 {
		t.Fatalf("window after one tick = %d, want 75", window)
	}
	if _, err := m.Advance(3); err != nil {
		t.Fatalf("Advance 3: %v", err)
	}
	if window, _ := m.WindowFor("a"); window != 125 {
		t.Fatalf("window after three ticks = %d, want 125", window)
	}
}

func TestAdvanceTickOrder(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	addEntry(t, m, "a", 2, 1000, 0)
	if _, err := m.Advance(5); err != nil {
		t.Fatalf("Advance 5: %v", err)
	}
	if _, err := m.Advance(3); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("backwards advance = %v, want ErrTickOrder", err)
	}
	entry, ok := m.Entry("a")
	if !ok || entry.WindowStep != 5 {
		t.Fatalf("entry after rejected advance = %+v ok=%v, want step 5", entry, ok)
	}
}

func TestWindowCap(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	addEntry(t, m, "a", 2, 1000, 0)
	if _, err := m.Advance(100); err != nil {
		t.Fatalf("Advance 100: %v", err)
	}
	window, ok := m.WindowFor("a")
	if !ok || window != 200 {
		t.Fatalf("window = %d ok=%v, want capped at 200", window, ok)
	}
	entry, _ := m.Entry("a")
	if entry.WindowStep != 6 {
		t.Fatalf("step = %d, want 6 (capped)", entry.WindowStep)
	}
}

func TestPairSmallestDiff(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	addEntry(t, m, "a", 2, 1000, 0)
	addEntry(t, m, "b", 3, 1100, 0)
	addEntry(t, m, "c", 2, 1010, 0)
	addEntry(t, m, "d", 3, 1020, 0)
	pair, err := m.Pair(0)
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}
	if len(pair.EntryIDs) != 2 || pair.EntryIDs[0] != "c" || pair.EntryIDs[1] != "d" {
		t.Fatalf("paired entries = %v, want [c d] (smallest MMR gap)", pair.EntryIDs)
	}
	if pair.MMRDiff != 10 {
		t.Fatalf("mmr diff = %d, want 10", pair.MMRDiff)
	}
}

func TestPairTeamComplement(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	addEntry(t, m, "a", 2, 1000, 0)
	addEntry(t, m, "b", 2, 1000, 0)
	addEntry(t, m, "c", 3, 1000, 0)
	pair, err := m.Pair(0)
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}
	if len(pair.EntryIDs) != 2 || pair.EntryIDs[0] != "a" || pair.EntryIDs[1] != "c" {
		t.Fatalf("paired entries = %v, want [a c] with party sizes 2+3", pair.EntryIDs)
	}
}

func TestPairNoMatch(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	addEntry(t, m, "a", 2, 1000, 0)
	if _, err := m.Pair(0); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("single entry pair = %v, want ErrNoMatch", err)
	}
}

func TestPairMarksReserved(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	addEntry(t, m, "a", 2, 1000, 0)
	addEntry(t, m, "b", 3, 1000, 0)
	pair, err := m.Pair(0)
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}
	for _, id := range pair.EntryIDs {
		entry, ok := m.Entry(id)
		if !ok || entry.State != impl.EntryReserved || entry.MatchID != pair.MatchID {
			t.Fatalf("entry %s = %+v ok=%v, want reserved on %s", id, entry, ok, pair.MatchID)
		}
	}
	if _, err := m.Pair(0); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("second pair in same tick = %v, want ErrNoMatch", err)
	}
}

func TestConfirmMatch(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	addEntry(t, m, "a", 2, 1000, 0)
	addEntry(t, m, "b", 3, 1000, 0)
	pair, err := m.Pair(0)
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}
	confirmed, err := m.Confirm(pair.MatchID)
	if err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if confirmed.State != impl.MatchConfirmed {
		t.Fatalf("match state = %q, want confirmed", confirmed.State)
	}
	for _, id := range confirmed.EntryIDs {
		entry, _ := m.Entry(id)
		if entry.State != impl.EntryPaired {
			t.Fatalf("entry %s state = %q, want paired", id, entry.State)
		}
	}
}

func TestReleaseMatch(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	addEntry(t, m, "a", 2, 1000, 0)
	addEntry(t, m, "b", 3, 1000, 0)
	if _, err := m.Advance(2); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	pair, err := m.Pair(2)
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}
	released, err := m.Release(pair.MatchID, 3)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if len(released) != 2 {
		t.Fatalf("released entries = %d, want 2", len(released))
	}
	for _, entry := range released {
		if entry.State != impl.EntryWaiting || entry.MatchID != "" {
			t.Fatalf("released entry = %+v, want waiting without match", entry)
		}
		if entry.WindowStep != 2 {
			t.Fatalf("window step = %d, want preserved at 2", entry.WindowStep)
		}
	}
	stored, ok := m.MatchState(pair.MatchID)
	if !ok || stored.State != impl.MatchReleased {
		t.Fatalf("match after release = %+v ok=%v, want released", stored, ok)
	}
	if _, err := m.Pair(3); err != nil {
		t.Fatalf("re-pair after release: %v", err)
	}
}

func TestCancelIdempotent(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	addEntry(t, m, "a", 2, 1000, 0)
	first, err := m.Cancel("a")
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if first.State != impl.EntryCancelled {
		t.Fatalf("state = %q, want cancelled", first.State)
	}
	second, err := m.Cancel("a")
	if err != nil {
		t.Fatalf("second Cancel: %v", err)
	}
	if second.State != impl.EntryCancelled {
		t.Fatalf("second cancel state = %q, want cancelled", second.State)
	}
	addEntry(t, m, "b", 3, 1000, 0)
	if _, err := m.Pair(0); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("pair with one cancelled entry = %v, want ErrNoMatch", err)
	}
}

func TestSnapshotRestore(t *testing.T) {
	m := newPool(t, impl.MatchConfig{})
	addEntry(t, m, "a", 2, 1000, 0)
	addEntry(t, m, "b", 3, 1000, 0)
	if _, err := m.Advance(2); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	pair, err := m.Pair(2)
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := impl.NewMatchPoolWidener(impl.MatchConfig{MatchSize: 5})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	entry, ok := restored.Entry("a")
	if !ok || entry.State != impl.EntryReserved || entry.WindowStep != 2 {
		t.Fatalf("restored entry = %+v ok=%v", entry, ok)
	}
	stored, ok := restored.MatchState(pair.MatchID)
	if !ok || stored.State != impl.MatchReserved {
		t.Fatalf("restored match = %+v ok=%v, want reserved", stored, ok)
	}
	released, err := restored.Release(pair.MatchID, 3)
	if err != nil {
		t.Fatalf("Release after restore: %v", err)
	}
	if len(released) != 2 {
		t.Fatalf("released entries = %d, want 2", len(released))
	}
	if err := restored.Restore([]byte("null")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Entry("a"); !ok {
		t.Fatalf("state changed after rejected restore")
	}
}
