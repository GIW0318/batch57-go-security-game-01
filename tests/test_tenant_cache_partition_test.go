package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-05"
)

func newPartition(t *testing.T) *impl.TenantCachePartition {
	t.Helper()
	partition := impl.NewTenantCachePartition(impl.PartitionConfig{MaxEntries: 8})
	if cfg := partition.Config(); cfg.MaxEntries != 8 {
		t.Fatalf("Config() = %+v, want max entries 8", cfg)
	}
	return partition
}

func putEntry(t *testing.T, partition *impl.TenantCachePartition, key, owner, payload string, scope []string, derivedFrom string) impl.CacheEntry {
	t.Helper()
	entry, err := partition.Put(key, owner, payload, scope, derivedFrom)
	if err != nil {
		t.Fatalf("Put(%q, %q) failed: %v", key, owner, err)
	}
	return entry
}

func hit(partition *impl.TenantCachePartition, key, requester string) impl.HitResult {
	result, err := partition.Get(key, requester)
	if err != nil {
		return impl.HitResult{Key: key, Reason: "error:" + err.Error()}
	}
	return result
}

func TestConfigAndPutValidation(t *testing.T) {
	bad := impl.NewTenantCachePartition(impl.PartitionConfig{MaxEntries: 0})
	if _, err := bad.Put("k", "a", "p", []string{"a"}, ""); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("Put with zero limit error = %v, want ErrInvalidConfig", err)
	}

	partition := newPartition(t)
	if _, err := partition.Put("  ", "a", "p", []string{"a"}, ""); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank key error = %v, want ErrInvalidEntry", err)
	}
	if _, err := partition.Put("k", "  ", "p", []string{"a"}, ""); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("blank owner error = %v, want ErrInvalidTenant", err)
	}
	if _, err := partition.Put("k", "a", "p", []string{"a", "  "}, ""); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("blank scope member error = %v, want ErrInvalidScope", err)
	}
	if _, err := partition.Put("k", "a", "p", []string{"b"}, ""); !errors.Is(err, impl.ErrScopeMissingOwner) {
		t.Fatalf("scope without owner error = %v, want ErrScopeMissingOwner", err)
	}
	entry := putEntry(t, partition, "k1", "a", "payload", []string{"a"}, "")
	if entry.Key != "k1" || entry.Owner != "a" || entry.Payload != "payload" || entry.State != impl.EntryLive {
		t.Fatalf("stored entry = %+v, want live k1 owned by a", entry)
	}
	if entry.Generation != 0 {
		t.Fatalf("stored generation = %d, want 0", entry.Generation)
	}
	if _, err := partition.Put("k1", "b", "other", []string{"b"}, ""); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate key error = %v, want ErrEntryExists", err)
	}

	limited := impl.NewTenantCachePartition(impl.PartitionConfig{MaxEntries: 1})
	putEntry(t, limited, "k1", "a", "payload", []string{"a"}, "")
	if _, err := limited.Put("k2", "a", "payload", []string{"a"}, ""); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("entry over limit error = %v, want ErrEntryLimit", err)
	}
}

func TestScopeNormalizationAndHit(t *testing.T) {
	partition := newPartition(t)
	entry := putEntry(t, partition, "k1", "a", "payload", []string{"b", " a ", "b"}, "")
	if len(entry.Scope) != 2 || entry.Scope[0] != "a" || entry.Scope[1] != "b" {
		t.Fatalf("normalized scope = %v, want [a b]", entry.Scope)
	}
	if result := hit(partition, "k1", "a"); !result.Hit || result.Payload != "payload" {
		t.Fatalf("owner hit = %+v, want payload", result)
	}
	if result := hit(partition, "k1", "b"); !result.Hit || result.Payload != "payload" {
		t.Fatalf("scope hit = %+v, want payload", result)
	}
	result := hit(partition, "k1", "c")
	if result.Hit || result.Payload != "" || result.Reason != impl.ReasonOutOfScope || result.Owner != "a" {
		t.Fatalf("out of scope hit = %+v, want miss with owner a", result)
	}
}

func TestDerivedSourceValidation(t *testing.T) {
	partition := newPartition(t)
	putEntry(t, partition, "src", "a", "payload", []string{"a"}, "")
	if _, err := partition.Put("d1", "a", "payload", []string{"a"}, "missing"); !errors.Is(err, impl.ErrDerivedNotFound) {
		t.Fatalf("missing derived source error = %v, want ErrDerivedNotFound", err)
	}
	derived := putEntry(t, partition, "d1", "a", "payload", []string{"a"}, "src")
	if derived.DerivedFrom != "src" {
		t.Fatalf("derived entry = %+v, want source src", derived)
	}
	if _, err := partition.SetTenantGeneration("a", 1); err != nil {
		t.Fatalf("SetTenantGeneration(a, 1) failed: %v", err)
	}
	if _, err := partition.Put("d2", "a", "payload", []string{"a"}, "src"); !errors.Is(err, impl.ErrDerivedInvalid) {
		t.Fatalf("invalid derived source error = %v, want ErrDerivedInvalid", err)
	}
}

func TestSameTenantAndScopeHit(t *testing.T) {
	partition := newPartition(t)
	putEntry(t, partition, "k1", "a", "payload-one", []string{"a", "b"}, "")
	if result := hit(partition, "k1", "a"); !result.Hit || result.Payload != "payload-one" {
		t.Fatalf("owner lookup = %+v, want hit", result)
	}
	if result := hit(partition, "k1", "b"); !result.Hit || result.Payload != "payload-one" {
		t.Fatalf("shared lookup = %+v, want hit", result)
	}
	if result := hit(partition, "k1", "c"); result.Hit || result.Payload != "" || result.Reason != impl.ReasonOutOfScope {
		t.Fatalf("foreign lookup = %+v, want out of scope miss", result)
	}
	absent := hit(partition, "missing", "a")
	if absent.Hit || absent.Reason != impl.ReasonAbsent || absent.Payload != "" {
		t.Fatalf("absent lookup = %+v, want absent miss", absent)
	}
}

func TestGetMissReasons(t *testing.T) {
	partition := newPartition(t)
	putEntry(t, partition, "k1", "a", "payload-a", []string{"a"}, "")
	putEntry(t, partition, "k2", "c", "payload-c", []string{"c"}, "")
	putEntry(t, partition, "k3", "b", "payload-b", []string{"b"}, "")

	if result := hit(partition, "k2", "c"); !result.Hit {
		t.Fatalf("live lookup = %+v, want hit", result)
	}
	if _, err := partition.SetTenantGeneration("a", 1); err != nil {
		t.Fatalf("SetTenantGeneration(a, 1) failed: %v", err)
	}
	invalidated := hit(partition, "k1", "a")
	if invalidated.Hit || invalidated.Reason != impl.ReasonInvalidated || invalidated.Payload != "" {
		t.Fatalf("invalidated lookup = %+v, want invalidated miss", invalidated)
	}
	if _, err := partition.CloseTenant("c"); err != nil {
		t.Fatalf("CloseTenant(c) failed: %v", err)
	}
	tombstoned := hit(partition, "k2", "c")
	if tombstoned.Hit || tombstoned.Reason != impl.ReasonTenantClosed || tombstoned.Payload != "" {
		t.Fatalf("tombstoned lookup = %+v, want tenant_closed miss", tombstoned)
	}
	closedRequester := hit(partition, "k3", "c")
	if closedRequester.Hit || closedRequester.Reason != impl.ReasonTenantClosed {
		t.Fatalf("closed requester lookup = %+v, want tenant_closed miss", closedRequester)
	}
}

func TestGenerationOrderAndInvalidation(t *testing.T) {
	partition := newPartition(t)
	putEntry(t, partition, "k2", "a", "payload", []string{"a"}, "")
	putEntry(t, partition, "k1", "a", "payload", []string{"a"}, "")
	if partition.Generation("a") != 0 {
		t.Fatalf("initial generation = %d, want 0", partition.Generation("a"))
	}
	if _, err := partition.SetTenantGeneration("a", 0); !errors.Is(err, impl.ErrGenerationOrder) {
		t.Fatalf("same generation error = %v, want ErrGenerationOrder", err)
	}
	if _, err := partition.SetTenantGeneration("a", -1); !errors.Is(err, impl.ErrGenerationOrder) {
		t.Fatalf("lower generation error = %v, want ErrGenerationOrder", err)
	}
	result, err := partition.SetTenantGeneration("a", 3)
	if err != nil {
		t.Fatalf("SetTenantGeneration(a, 3) failed: %v", err)
	}
	if result.Generation != 3 {
		t.Fatalf("invalidation generation = %d, want 3", result.Generation)
	}
	if len(result.Changed) != 2 || result.Changed[0] != "k1" || result.Changed[1] != "k2" {
		t.Fatalf("changed keys = %v, want [k1 k2]", result.Changed)
	}
	if partition.Generation("a") != 3 {
		t.Fatalf("generation after change = %d, want 3", partition.Generation("a"))
	}
	if got := hit(partition, "k1", "a"); got.Hit || got.Reason != impl.ReasonInvalidated {
		t.Fatalf("lookup after generation change = %+v, want invalidated", got)
	}
	if _, err := partition.SetTenantGeneration("a", 2); !errors.Is(err, impl.ErrGenerationOrder) {
		t.Fatalf("backward generation error = %v, want ErrGenerationOrder", err)
	}
}

func TestGenerationIsolation(t *testing.T) {
	partition := newPartition(t)
	putEntry(t, partition, "a1", "a", "payload-a", []string{"a"}, "")
	putEntry(t, partition, "b1", "b", "payload-b", []string{"b"}, "")
	result, err := partition.SetTenantGeneration("a", 1)
	if err != nil {
		t.Fatalf("SetTenantGeneration(a, 1) failed: %v", err)
	}
	if len(result.Changed) != 1 || result.Changed[0] != "a1" {
		t.Fatalf("changed keys = %v, want [a1]", result.Changed)
	}
	if got := hit(partition, "b1", "b"); !got.Hit || got.Payload != "payload-b" {
		t.Fatalf("other tenant lookup = %+v, want hit", got)
	}
	if got := hit(partition, "a1", "a"); got.Hit || got.Reason != impl.ReasonInvalidated {
		t.Fatalf("changed tenant lookup = %+v, want invalidated", got)
	}
}

func TestDerivedChainInvalidation(t *testing.T) {
	partition := newPartition(t)
	putEntry(t, partition, "src", "a", "p", []string{"a"}, "")
	putEntry(t, partition, "d1", "a", "p", []string{"a"}, "src")
	putEntry(t, partition, "d2", "a", "p", []string{"a"}, "d1")
	result, err := partition.SetTenantGeneration("a", 1)
	if err != nil {
		t.Fatalf("SetTenantGeneration(a, 1) failed: %v", err)
	}
	want := []string{"d1", "d2", "src"}
	if len(result.Changed) != len(want) {
		t.Fatalf("changed keys = %v, want %v", result.Changed, want)
	}
	for i, key := range want {
		if result.Changed[i] != key {
			t.Fatalf("changed keys = %v, want %v", result.Changed, want)
		}
	}
	for _, key := range want {
		if got := hit(partition, key, "a"); got.Hit || got.Reason != impl.ReasonInvalidated {
			t.Fatalf("lookup(%q) = %+v, want invalidated", key, got)
		}
	}
}

func TestCloseTenantTombstones(t *testing.T) {
	partition := newPartition(t)
	putEntry(t, partition, "a1", "a", "p", []string{"a"}, "")
	putEntry(t, partition, "a2", "a", "p", []string{"a"}, "")
	putEntry(t, partition, "d1", "a", "p", []string{"a"}, "a1")
	putEntry(t, partition, "b1", "b", "payload-b", []string{"b"}, "")

	result, err := partition.CloseTenant("a")
	if err != nil {
		t.Fatalf("CloseTenant(a) failed: %v", err)
	}
	want := []string{"a1", "a2", "d1"}
	if len(result.Changed) != len(want) {
		t.Fatalf("closed keys = %v, want %v", result.Changed, want)
	}
	for i, key := range want {
		if result.Changed[i] != key {
			t.Fatalf("closed keys = %v, want %v", result.Changed, want)
		}
		entry, ok := partition.EntryOf(key)
		if !ok || entry.State != impl.EntryTombstone {
			t.Fatalf("EntryOf(%q) = %+v, %v; want tombstone", key, entry, ok)
		}
	}
	if got := hit(partition, "a1", "a"); got.Hit || got.Reason != impl.ReasonTenantClosed {
		t.Fatalf("closed tenant lookup = %+v, want tenant_closed", got)
	}
	if got := hit(partition, "b1", "b"); !got.Hit || got.Payload != "payload-b" {
		t.Fatalf("surviving tenant lookup = %+v, want hit", got)
	}

	again, err := partition.CloseTenant("a")
	if err != nil {
		t.Fatalf("second CloseTenant(a) failed: %v", err)
	}
	if len(again.Changed) != 0 {
		t.Fatalf("second close changed = %v, want empty", again.Changed)
	}
	stats := partition.Stats()
	if stats.Entries != 4 || stats.Live != 1 || stats.Invalidated != 0 || stats.Tombstoned != 3 || stats.ClosedTenants != 1 {
		t.Fatalf("Stats() after close = %+v, want 4 entries 1 live 3 tombstoned", stats)
	}
}

func TestPutAfterCloseRejected(t *testing.T) {
	partition := newPartition(t)
	if _, err := partition.CloseTenant("a"); err != nil {
		t.Fatalf("CloseTenant(a) failed: %v", err)
	}
	if _, err := partition.Put("k1", "a", "p", []string{"a"}, ""); !errors.Is(err, impl.ErrTenantClosed) {
		t.Fatalf("Put for closed owner error = %v, want ErrTenantClosed", err)
	}
	putEntry(t, partition, "k2", "b", "p", []string{"b"}, "")
}

func TestEntriesSortedAndEntryOf(t *testing.T) {
	partition := newPartition(t)
	putEntry(t, partition, "k3", "a", "payload-3", []string{"a"}, "")
	putEntry(t, partition, "k1", "a", "payload-1", []string{"a"}, "")
	putEntry(t, partition, "k2", "b", "payload-2", []string{"b"}, "")

	entries := partition.Entries()
	if len(entries) != 3 || entries[0].Key != "k1" || entries[1].Key != "k2" || entries[2].Key != "k3" {
		t.Fatalf("Entries() = %+v, want keys k1 k2 k3", entries)
	}
	entry, ok := partition.EntryOf("k1")
	if !ok || entry.Payload != "payload-1" || entry.Owner != "a" {
		t.Fatalf("EntryOf(k1) = %+v, %v; want payload-1 owned by a", entry, ok)
	}
	if _, ok := partition.EntryOf("missing"); ok {
		t.Fatalf("EntryOf(missing) reported a missing entry")
	}
}

func TestStats(t *testing.T) {
	partition := newPartition(t)
	putEntry(t, partition, "k1", "a", "p", []string{"a"}, "")
	putEntry(t, partition, "k2", "a", "p", []string{"a"}, "")
	putEntry(t, partition, "k3", "b", "p", []string{"b"}, "")
	putEntry(t, partition, "k4", "b", "p", []string{"b"}, "k3")
	if _, err := partition.SetTenantGeneration("a", 1); err != nil {
		t.Fatalf("SetTenantGeneration(a, 1) failed: %v", err)
	}
	if _, err := partition.CloseTenant("b"); err != nil {
		t.Fatalf("CloseTenant(b) failed: %v", err)
	}
	stats := partition.Stats()
	if stats.Entries != 4 || stats.Live != 0 || stats.Invalidated != 2 || stats.Tombstoned != 2 {
		t.Fatalf("Stats() = %+v, want 4 entries 2 invalidated 2 tombstoned", stats)
	}
	if stats.MaxEntries != 8 || stats.ClosedTenants != 1 {
		t.Fatalf("Stats() limits = %+v, want max 8 closed 1", stats)
	}
}

func TestSnapshotRestore(t *testing.T) {
	partition := newPartition(t)
	putEntry(t, partition, "k1", "a", "payload-1", []string{"a", "b"}, "")
	putEntry(t, partition, "k2", "b", "payload-2", []string{"b"}, "")
	putEntry(t, partition, "d1", "a", "payload-d", []string{"a"}, "k1")
	if _, err := partition.SetTenantGeneration("a", 1); err != nil {
		t.Fatalf("SetTenantGeneration(a, 1) failed: %v", err)
	}
	putEntry(t, partition, "k3", "c", "payload-3", []string{"c"}, "")
	if _, err := partition.CloseTenant("c"); err != nil {
		t.Fatalf("CloseTenant(c) failed: %v", err)
	}
	data, err := partition.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := impl.NewTenantCachePartition(impl.PartitionConfig{MaxEntries: 8})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := hit(restored, "k1", "b"); got.Hit || got.Reason != impl.ReasonInvalidated {
		t.Fatalf("restored invalidated lookup = %+v, want invalidated", got)
	}
	if got := hit(restored, "k2", "b"); !got.Hit || got.Payload != "payload-2" {
		t.Fatalf("restored live lookup = %+v, want hit", got)
	}
	if got := hit(restored, "k3", "c"); got.Hit || got.Reason != impl.ReasonTenantClosed {
		t.Fatalf("restored closed lookup = %+v, want tenant_closed", got)
	}
	if restored.Generation("a") != 1 {
		t.Fatalf("restored generation = %d, want 1", restored.Generation("a"))
	}
	if got, want := restored.Stats(), partition.Stats(); got != want {
		t.Fatalf("restored Stats() = %+v, want %+v", got, want)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	partition := newPartition(t)
	putEntry(t, partition, "k1", "a", "payload", []string{"a"}, "")
	if err := partition.Restore([]byte("{bad-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	if err := partition.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil payload error = %v, want ErrBadSnapshot", err)
	}
	if got := hit(partition, "k1", "a"); !got.Hit || got.Payload != "payload" {
		t.Fatalf("lookup after failed restore = %+v, want hit", got)
	}
	if stats := partition.Stats(); stats.Entries != 1 || stats.Live != 1 {
		t.Fatalf("Stats() after failed restore = %+v, want one live entry", stats)
	}
}

func TestConcurrentGetAndGeneration(t *testing.T) {
	partition := newPartition(t)
	putEntry(t, partition, "k1", "a", "payload", []string{"a"}, "")
	putEntry(t, partition, "k2", "a", "payload", []string{"a"}, "")

	const readers = 12
	var wg sync.WaitGroup
	results := make(chan impl.HitResult, readers)
	errs := make(chan error, readers+1)
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := partition.Get("k1", "a")
			results <- result
			errs <- err
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err := partition.SetTenantGeneration("a", 1)
		errs <- err
	}()
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent operation failed: %v", err)
		}
	}
	for result := range results {
		if result.Hit {
			if result.Payload != "payload" {
				t.Fatalf("concurrent hit returned payload %q", result.Payload)
			}
			continue
		}
		if result.Reason != impl.ReasonInvalidated {
			t.Fatalf("concurrent miss = %+v, want invalidated", result)
		}
	}
	if got := hit(partition, "k1", "a"); got.Hit || got.Reason != impl.ReasonInvalidated {
		t.Fatalf("final lookup = %+v, want invalidated", got)
	}
	if got := hit(partition, "k1", fmt.Sprintf("tenant-%d", 0)); got.Hit {
		t.Fatalf("final foreign lookup hit = %+v", got)
	}
}
