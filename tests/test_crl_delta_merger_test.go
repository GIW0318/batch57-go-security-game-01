package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-02"
)

func newMerger() *impl.CrlDeltaMerger {
	return impl.NewCrlDeltaMerger(impl.MergerConfig{MaxEntries: 16, MaxDeltas: 16})
}

func loadBase(t *testing.T, m *impl.CrlDeltaMerger, number int, entries ...string) impl.BaseState {
	t.Helper()
	state, err := m.LoadBase(impl.RevocationBase{Number: number, Entries: entries})
	if err != nil {
		t.Fatalf("LoadBase(%d) failed: %v", number, err)
	}
	return state
}

func submitDelta(t *testing.T, m *impl.CrlDeltaMerger, number, baseNumber int, added, removed []string) impl.DeltaResult {
	t.Helper()
	result, err := m.SubmitDelta(impl.RevocationDelta{
		Number:     number,
		BaseNumber: baseNumber,
		Added:      added,
		Removed:    removed,
	})
	if err != nil {
		t.Fatalf("SubmitDelta(%d) failed: %v", number, err)
	}
	return result
}

func requireRevoked(t *testing.T, m *impl.CrlDeltaMerger, certID string) bool {
	t.Helper()
	revoked, err := m.Revoked(certID)
	if err != nil {
		t.Fatalf("Revoked(%q) failed: %v", certID, err)
	}
	return revoked
}

func TestLoadBaseValidation(t *testing.T) {
	m := newMerger()
	if _, err := m.LoadBase(impl.RevocationBase{Number: 0}); !errors.Is(err, impl.ErrInvalidBase) {
		t.Fatalf("zero base number error = %v, want ErrInvalidBase", err)
	}
	if _, err := m.LoadBase(impl.RevocationBase{Number: 1, Entries: []string{" "}}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank entry error = %v, want ErrInvalidEntry", err)
	}
	state := loadBase(t, m, 10, "cert-a", "cert-a", "cert-b")
	if state.Number != 10 || state.Entries != 2 || state.Deltas != 0 {
		t.Fatalf("base state = %+v, want number 10 with two entries", state)
	}
	if _, err := m.LoadBase(impl.RevocationBase{Number: 11}); !errors.Is(err, impl.ErrBaseExists) {
		t.Fatalf("second base load error = %v, want ErrBaseExists", err)
	}
	capped := impl.NewCrlDeltaMerger(impl.MergerConfig{MaxEntries: 2, MaxDeltas: 4})
	if _, err := capped.LoadBase(impl.RevocationBase{Number: 1, Entries: []string{"a", "b", "c"}}); !errors.Is(err, impl.ErrBaseLimit) {
		t.Fatalf("base over entry limit error = %v, want ErrBaseLimit", err)
	}
}

func TestRevokedRequiresBase(t *testing.T) {
	m := newMerger()
	if _, err := m.Revoked("cert-a"); !errors.Is(err, impl.ErrNoBase) {
		t.Fatalf("Revoked without base error = %v, want ErrNoBase", err)
	}
	if _, err := m.RequestFull("operator"); !errors.Is(err, impl.ErrNoBase) {
		t.Fatalf("RequestFull without base error = %v, want ErrNoBase", err)
	}
	if _, err := m.ReplaceBase(impl.RevocationBase{Number: 5}); !errors.Is(err, impl.ErrNoBase) {
		t.Fatalf("ReplaceBase without base error = %v, want ErrNoBase", err)
	}
	if _, ok := m.BaseStateOf(); ok {
		t.Fatal("BaseStateOf reported a base before loading")
	}
	if m.EntryCount() != 0 || m.RequiresFull() {
		t.Fatalf("empty merger = %d entries full=%v, want empty", m.EntryCount(), m.RequiresFull())
	}
}

func TestBaseEntriesRevoked(t *testing.T) {
	m := newMerger()
	loadBase(t, m, 10, "cert-a", "cert-b")
	if !requireRevoked(t, m, "cert-a") || !requireRevoked(t, m, "cert-b") {
		t.Fatal("base entries are not reported as revoked")
	}
	if requireRevoked(t, m, "cert-c") {
		t.Fatal("unknown certificate reported as revoked")
	}
	if count := m.EntryCount(); count != 2 {
		t.Fatalf("entry count = %d, want 2", count)
	}
	state, ok := m.BaseStateOf()
	if !ok || state.Number != 10 || state.Entries != 2 || state.Deltas != 0 {
		t.Fatalf("base state = %+v, %v; want number 10 with two entries", state, ok)
	}
}

func TestDeltaAppliesSequentially(t *testing.T) {
	m := newMerger()
	loadBase(t, m, 10, "cert-a", "cert-b")
	first := submitDelta(t, m, 11, 10, []string{"cert-c", "cert-d"}, nil)
	if !first.Applied || first.Added != 2 || first.Removed != 0 {
		t.Fatalf("first delta = %+v, want two additions", first)
	}
	second := submitDelta(t, m, 12, 10, []string{"cert-e"}, []string{"cert-a", "cert-c", "cert-z"})
	if !second.Applied || second.Added != 1 || second.Removed != 2 {
		t.Fatalf("second delta = %+v, want one addition and two removals", second)
	}
	if len(second.IgnoredRemovals) != 1 || second.IgnoredRemovals[0] != "cert-z" {
		t.Fatalf("ignored removals = %v, want cert-z", second.IgnoredRemovals)
	}
	if requireRevoked(t, m, "cert-a") || requireRevoked(t, m, "cert-c") {
		t.Fatal("removed entries are still revoked")
	}
	if !requireRevoked(t, m, "cert-b") || !requireRevoked(t, m, "cert-e") {
		t.Fatal("remaining entries are not revoked")
	}
	if count := m.EntryCount(); count != 3 {
		t.Fatalf("entry count = %d, want 3", count)
	}
	if chain := m.DeltaChain(); len(chain) != 2 || chain[0].Number != 11 || chain[1].Number != 12 {
		t.Fatalf("delta chain = %+v, want 11 then 12", chain)
	}
}

func TestDeltaBaseMismatchRejected(t *testing.T) {
	m := newMerger()
	loadBase(t, m, 10, "cert-a")
	if _, err := m.SubmitDelta(impl.RevocationDelta{
		Number: 11, BaseNumber: 9, Added: []string{"cert-x"},
	}); !errors.Is(err, impl.ErrBaseMismatch) {
		t.Fatalf("base mismatch error = %v, want ErrBaseMismatch", err)
	}
	if requireRevoked(t, m, "cert-x") {
		t.Fatal("rejected delta changed the revoked set")
	}
	if !m.RequiresFull() {
		t.Fatal("base mismatch did not require a full list")
	}
	if count := m.EntryCount(); count != 1 {
		t.Fatalf("entry count = %d, want 1", count)
	}
	trace := m.Trace()
	if len(trace) == 0 || trace[len(trace)-1].Detail != impl.DetailBaseMismatch {
		t.Fatalf("trace = %+v, want a base mismatch rejection", trace)
	}
}

func TestDeltaGapRequiresFull(t *testing.T) {
	m := newMerger()
	loadBase(t, m, 10, "cert-a")
	if _, err := m.SubmitDelta(impl.RevocationDelta{
		Number: 12, BaseNumber: 10, Added: []string{"cert-x"},
	}); !errors.Is(err, impl.ErrDeltaGap) {
		t.Fatalf("gap error = %v, want ErrDeltaGap", err)
	}
	if !m.RequiresFull() {
		t.Fatal("gap did not require a full list")
	}
	if chain := m.DeltaChain(); len(chain) != 0 {
		t.Fatalf("delta chain after gap = %+v, want empty", chain)
	}
	if count := m.EntryCount(); count != 1 {
		t.Fatalf("entry count = %d, want 1", count)
	}
}

func TestDuplicateDeltaIdempotent(t *testing.T) {
	m := newMerger()
	loadBase(t, m, 10, "cert-a")
	submitDelta(t, m, 11, 10, []string{"cert-b"}, nil)
	again := submitDelta(t, m, 11, 10, []string{"cert-b"}, nil)
	if !again.Duplicate || again.Applied {
		t.Fatalf("duplicate delta = %+v, want duplicate without a second apply", again)
	}
	if again.Added != 1 {
		t.Fatalf("duplicate delta additions = %d, want the first result", again.Added)
	}
	if count := m.EntryCount(); count != 2 {
		t.Fatalf("entry count = %d, want 2", count)
	}
	if chain := m.DeltaChain(); len(chain) != 1 {
		t.Fatalf("delta chain = %+v, want one record", chain)
	}
}

func TestStaleDeltaRejected(t *testing.T) {
	m := newMerger()
	loadBase(t, m, 10, "cert-a")
	submitDelta(t, m, 11, 10, []string{"cert-b"}, nil)
	if _, err := m.SubmitDelta(impl.RevocationDelta{
		Number: 10, BaseNumber: 10, Added: []string{"cert-x"},
	}); !errors.Is(err, impl.ErrDeltaStale) {
		t.Fatalf("stale delta error = %v, want ErrDeltaStale", err)
	}
	if requireRevoked(t, m, "cert-x") {
		t.Fatal("stale delta changed the revoked set")
	}
	if chain := m.DeltaChain(); len(chain) != 1 {
		t.Fatalf("delta chain after stale delta = %+v, want one record", chain)
	}
	if !m.RequiresFull() {
		t.Fatal("stale delta did not require a full list")
	}
}

func TestRemovalOnlyExistingEntries(t *testing.T) {
	m := newMerger()
	loadBase(t, m, 10, "cert-a")
	result := submitDelta(t, m, 11, 10, nil, []string{"cert-a", "cert-z"})
	if result.Removed != 1 || len(result.IgnoredRemovals) != 1 || result.IgnoredRemovals[0] != "cert-z" {
		t.Fatalf("removal result = %+v, want one removal and one ignored entry", result)
	}
	if requireRevoked(t, m, "cert-a") || requireRevoked(t, m, "cert-z") {
		t.Fatal("removal left an entry revoked")
	}
	if count := m.EntryCount(); count != 0 {
		t.Fatalf("entry count = %d, want 0", count)
	}
}

func TestReplaceBaseClearsChain(t *testing.T) {
	m := newMerger()
	loadBase(t, m, 10, "cert-a")
	submitDelta(t, m, 11, 10, []string{"cert-b"}, nil)
	state, err := m.ReplaceBase(impl.RevocationBase{Number: 20, Entries: []string{"cert-m", "cert-p"}})
	if err != nil {
		t.Fatalf("ReplaceBase failed: %v", err)
	}
	if state.Number != 20 || state.Deltas != 0 {
		t.Fatalf("replaced base = %+v, want number 20 with an empty chain", state)
	}
	if chain := m.DeltaChain(); len(chain) != 0 {
		t.Fatalf("delta chain after replacement = %+v, want empty", chain)
	}
	if m.RequiresFull() {
		t.Fatal("base replacement kept the full-list requirement")
	}
	if requireRevoked(t, m, "cert-a") || requireRevoked(t, m, "cert-b") {
		t.Fatal("replaced base kept entries from the old generation")
	}
	if !requireRevoked(t, m, "cert-m") || !requireRevoked(t, m, "cert-p") {
		t.Fatal("replaced base entries are not revoked")
	}
	submitDelta(t, m, 21, 20, []string{"cert-n"}, nil)
	if !requireRevoked(t, m, "cert-n") {
		t.Fatal("delta after base replacement was not applied")
	}
}

func TestRequestFullIdempotent(t *testing.T) {
	m := newMerger()
	loadBase(t, m, 10, "cert-a")
	first, err := m.RequestFull("operator")
	if err != nil {
		t.Fatalf("RequestFull failed: %v", err)
	}
	if !first.Requested || first.Reason != "operator" || first.ExpectedBase != 10 || first.Seq == 0 {
		t.Fatalf("full request = %+v, want an operator request for base 10", first)
	}
	second, err := m.RequestFull("other")
	if err != nil {
		t.Fatalf("second RequestFull failed: %v", err)
	}
	if second.Seq != first.Seq || second.Reason != first.Reason {
		t.Fatalf("second full request = %+v, want the first request", second)
	}
	if !m.RequiresFull() {
		t.Fatal("full request not reflected by RequiresFull")
	}
}

func TestDeltaLimit(t *testing.T) {
	m := impl.NewCrlDeltaMerger(impl.MergerConfig{MaxEntries: 16, MaxDeltas: 1})
	loadBase(t, m, 10, "cert-a")
	submitDelta(t, m, 11, 10, []string{"cert-b"}, nil)
	if _, err := m.SubmitDelta(impl.RevocationDelta{
		Number: 12, BaseNumber: 10, Added: []string{"cert-c"},
	}); !errors.Is(err, impl.ErrDeltaLimit) {
		t.Fatalf("delta over limit error = %v, want ErrDeltaLimit", err)
	}
	if chain := m.DeltaChain(); len(chain) != 1 {
		t.Fatalf("delta chain = %+v, want one record", chain)
	}
	if requireRevoked(t, m, "cert-c") {
		t.Fatal("rejected delta changed the revoked set")
	}
	trace := m.Trace()
	if len(trace) == 0 || trace[len(trace)-1].Detail != impl.DetailDeltaLimit {
		t.Fatalf("trace = %+v, want a delta limit rejection", trace)
	}
}

func TestConcurrentDuplicateDeltaSingleApply(t *testing.T) {
	m := newMerger()
	loadBase(t, m, 10, "cert-a")
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.DeltaResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := m.SubmitDelta(impl.RevocationDelta{
				Number: 11, BaseNumber: 10, Added: []string{"cert-b"},
			})
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent delta submission failed: %v", err)
		}
	}
	applied := 0
	duplicates := 0
	for result := range results {
		if result.Applied {
			applied++
		}
		if result.Duplicate {
			duplicates++
		}
	}
	if applied != 1 || duplicates != workers-1 {
		t.Fatalf("concurrent results applied=%d duplicates=%d, want one apply", applied, duplicates)
	}
	if chain := m.DeltaChain(); len(chain) != 1 {
		t.Fatalf("delta chain = %+v, want one record", chain)
	}
	if count := m.EntryCount(); count != 2 {
		t.Fatalf("entry count = %d, want 2", count)
	}
}

func TestSnapshotRestoreState(t *testing.T) {
	m := newMerger()
	loadBase(t, m, 10, "cert-a", "cert-b")
	submitDelta(t, m, 11, 10, []string{"cert-c"}, []string{"cert-a"})
	if _, err := m.RequestFull("operator"); err != nil {
		t.Fatalf("RequestFull failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMerger()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !requireRevoked(t, restored, "cert-b") || !requireRevoked(t, restored, "cert-c") {
		t.Fatal("restored merger lost revoked entries")
	}
	if requireRevoked(t, restored, "cert-a") {
		t.Fatal("restored merger kept a removed entry")
	}
	if count := restored.EntryCount(); count != 2 {
		t.Fatalf("restored entry count = %d, want 2", count)
	}
	if !restored.RequiresFull() {
		t.Fatal("restored merger lost the full-list requirement")
	}
	state, ok := restored.BaseStateOf()
	if !ok || state.Number != 10 || state.Entries != 2 || state.Deltas != 1 {
		t.Fatalf("restored base state = %+v, %v; want base 10 with one delta", state, ok)
	}
	if chain := restored.DeltaChain(); len(chain) != 1 {
		t.Fatalf("restored chain = %+v, want one record", chain)
	}
	if err := restored.Restore([]byte("nope")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if !requireRevoked(t, restored, "cert-c") {
		t.Fatal("bad restore changed the revoked set")
	}
}

func TestTraceOrderAndRejections(t *testing.T) {
	m := newMerger()
	loadBase(t, m, 10, "cert-a")
	submitDelta(t, m, 11, 10, []string{"cert-b"}, nil)
	if _, err := m.SubmitDelta(impl.RevocationDelta{
		Number: 13, BaseNumber: 10, Added: []string{"cert-c"},
	}); !errors.Is(err, impl.ErrDeltaGap) {
		t.Fatalf("gap error = %v, want ErrDeltaGap", err)
	}
	trace := m.Trace()
	if len(trace) < 4 {
		t.Fatalf("trace = %+v, want base, apply and rejection events", trace)
	}
	if trace[0].Kind != impl.EventBaseLoaded || trace[1].Kind != impl.EventDeltaApplied {
		t.Fatalf("trace head = %+v, want base_loaded then delta_applied", trace[:2])
	}
	if trace[len(trace)-1].Kind != impl.EventDeltaReject || trace[len(trace)-1].Detail != impl.DetailDeltaGap {
		t.Fatalf("trace tail = %+v, want a delta gap rejection", trace[len(trace)-1])
	}
	sawFull := false
	for index, event := range trace {
		if index > 0 && event.Seq <= trace[index-1].Seq {
			t.Fatalf("trace sequence not increasing at %d: %+v", index, trace)
		}
		if event.Kind == impl.EventFullRequest {
			sawFull = true
		}
	}
	if !sawFull {
		t.Fatalf("trace = %+v, want a full_list request event", trace)
	}
}
