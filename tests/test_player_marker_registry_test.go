package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-05"
)

func newRegistry(t *testing.T) *impl.PlayerMarkerRegistry {
	t.Helper()
	registry := impl.NewPlayerMarkerRegistry(impl.MarkerConfig{WatchLimit: 2, AvoidLimit: 2, BlockLimit: 2})
	cfg := registry.Config()
	if cfg.WatchLimit != 2 || cfg.AvoidLimit != 2 || cfg.BlockLimit != 2 {
		t.Fatalf("Config() = %+v, want all limits 2", cfg)
	}
	if registry.MatchNumber() != 0 {
		t.Fatalf("MatchNumber() = %d, want 0", registry.MatchNumber())
	}
	return registry
}

func markPlayer(t *testing.T, registry *impl.PlayerMarkerRegistry, target, kind, source string, matches int) impl.Marker {
	t.Helper()
	entry, err := registry.Mark(target, kind, source, matches)
	if err != nil {
		t.Fatalf("Mark(%q, %q) failed: %v", target, kind, err)
	}
	return entry
}

func blockPlayer(t *testing.T, registry *impl.PlayerMarkerRegistry, target, source string, matches int) impl.Marker {
	t.Helper()
	entry, err := registry.Block(target, source, matches)
	if err != nil {
		t.Fatalf("Block(%q) failed: %v", target, err)
	}
	return entry
}

func advance(t *testing.T, registry *impl.PlayerMarkerRegistry) impl.MatchResult {
	t.Helper()
	result, err := registry.AdvanceMatch()
	if err != nil {
		t.Fatalf("AdvanceMatch failed: %v", err)
	}
	return result
}

func TestConfigValidation(t *testing.T) {
	badConfigs := []impl.MarkerConfig{
		{WatchLimit: 0, AvoidLimit: 2, BlockLimit: 2},
		{WatchLimit: 2, AvoidLimit: -1, BlockLimit: 2},
		{WatchLimit: 2, AvoidLimit: 2, BlockLimit: 0},
	}
	for _, cfg := range badConfigs {
		registry := impl.NewPlayerMarkerRegistry(cfg)
		if _, err := registry.Mark("t", impl.MarkerWatch, "src", 1); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("Mark with config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestMarkValidation(t *testing.T) {
	registry := newRegistry(t)
	if _, err := registry.Mark("  ", impl.MarkerWatch, "src", 1); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("blank target error = %v, want ErrInvalidTarget", err)
	}
	if _, err := registry.Mark("t", impl.MarkerWatch, "  ", 1); !errors.Is(err, impl.ErrInvalidSource) {
		t.Fatalf("blank source error = %v, want ErrInvalidSource", err)
	}
	if _, err := registry.Mark("t", impl.MarkerBlock, "src", 1); !errors.Is(err, impl.ErrInvalidKind) {
		t.Fatalf("block through Mark error = %v, want ErrInvalidKind", err)
	}
	if _, err := registry.Mark("t", "unknown", "src", 1); !errors.Is(err, impl.ErrInvalidKind) {
		t.Fatalf("unknown kind error = %v, want ErrInvalidKind", err)
	}
	if _, err := registry.Mark("t", impl.MarkerWatch, "src", -1); !errors.Is(err, impl.ErrMatchRange) {
		t.Fatalf("negative matches error = %v, want ErrMatchRange", err)
	}
	if _, err := registry.Unmark("t", impl.MarkerBlock); !errors.Is(err, impl.ErrInvalidKind) {
		t.Fatalf("Unmark block error = %v, want ErrInvalidKind", err)
	}
	if _, err := registry.Quota("unknown"); !errors.Is(err, impl.ErrInvalidKind) {
		t.Fatalf("Quota unknown error = %v, want ErrInvalidKind", err)
	}
}

func TestMarkAndQuotaBasics(t *testing.T) {
	registry := newRegistry(t)
	entry := markPlayer(t, registry, "t1", impl.MarkerWatch, "src", 3)
	if entry.TargetID != "t1" || entry.Kind != impl.MarkerWatch || entry.Source != "src" {
		t.Fatalf("marker = %+v, want t1 watch src", entry)
	}
	if entry.CreatedMatch != 0 || entry.RemainingMatches != 3 {
		t.Fatalf("marker bookkeeping = %+v, want created 0 remaining 3", entry)
	}
	stored, ok := registry.MarkerOf("t1", impl.MarkerWatch)
	if !ok || stored != entry {
		t.Fatalf("MarkerOf(t1, watch) = %+v, %v; want stored marker", stored, ok)
	}
	quota, err := registry.Quota(impl.MarkerWatch)
	if err != nil {
		t.Fatalf("Quota(watch) failed: %v", err)
	}
	if quota.Kind != impl.MarkerWatch || quota.Limit != 2 || quota.Used != 1 || quota.Remaining != 1 {
		t.Fatalf("Quota(watch) = %+v, want limit 2 used 1 remaining 1", quota)
	}
	if kind, ok := registry.Effective("t1"); !ok || kind != impl.MarkerWatch {
		t.Fatalf("Effective(t1) = %q, %v; want watch", kind, ok)
	}
	if _, ok := registry.Effective("missing"); ok {
		t.Fatalf("Effective(missing) reported an unknown target")
	}
}

func TestDuplicateMarkIdempotent(t *testing.T) {
	registry := newRegistry(t)
	markPlayer(t, registry, "t1", impl.MarkerWatch, "src-one", 3)
	advance(t, registry)
	again := markPlayer(t, registry, "t1", impl.MarkerWatch, "src-two", 9)
	if again.Source != "src-one" || again.CreatedMatch != 0 || again.RemainingMatches != 2 {
		t.Fatalf("duplicate marker = %+v, want unchanged first entry created at 0 remaining 2", again)
	}
	quota, err := registry.Quota(impl.MarkerWatch)
	if err != nil {
		t.Fatalf("Quota(watch) failed: %v", err)
	}
	if quota.Used != 1 {
		t.Fatalf("watch usage = %d, want 1", quota.Used)
	}
	if registry.MatchNumber() != 1 {
		t.Fatalf("MatchNumber() = %d, want 1", registry.MatchNumber())
	}
}

func TestBlockRemovesOtherKinds(t *testing.T) {
	registry := newRegistry(t)
	markPlayer(t, registry, "t1", impl.MarkerWatch, "src", 3)
	markPlayer(t, registry, "t1", impl.MarkerAvoid, "src", 3)
	blocked := blockPlayer(t, registry, "t1", "src", 3)
	if blocked.Kind != impl.MarkerBlock || blocked.RemainingMatches != 3 {
		t.Fatalf("block marker = %+v, want block remaining 3", blocked)
	}
	if kind, ok := registry.Effective("t1"); !ok || kind != impl.MarkerBlock {
		t.Fatalf("Effective(t1) = %q, %v; want block", kind, ok)
	}
	if _, ok := registry.MarkerOf("t1", impl.MarkerWatch); ok {
		t.Fatalf("watch marker survived the block")
	}
	if _, ok := registry.MarkerOf("t1", impl.MarkerAvoid); ok {
		t.Fatalf("avoid marker survived the block")
	}
	watchQuota, err := registry.Quota(impl.MarkerWatch)
	if err != nil {
		t.Fatalf("Quota(watch) failed: %v", err)
	}
	if watchQuota.Used != 0 {
		t.Fatalf("watch usage = %d, want 0", watchQuota.Used)
	}
	avoidQuota, err := registry.Quota(impl.MarkerAvoid)
	if err != nil {
		t.Fatalf("Quota(avoid) failed: %v", err)
	}
	if avoidQuota.Used != 0 {
		t.Fatalf("avoid usage = %d, want 0", avoidQuota.Used)
	}
	if _, err := registry.Mark("t1", impl.MarkerWatch, "src", 1); !errors.Is(err, impl.ErrTargetBlocked) {
		t.Fatalf("mark on blocked target error = %v, want ErrTargetBlocked", err)
	}
}

func TestBlockPriorityAndEffective(t *testing.T) {
	registry := newRegistry(t)
	markPlayer(t, registry, "t2", impl.MarkerWatch, "src", 3)
	markPlayer(t, registry, "t2", impl.MarkerAvoid, "src", 3)
	if kind, ok := registry.Effective("t2"); !ok || kind != impl.MarkerAvoid {
		t.Fatalf("Effective(t2) = %q, %v; want avoid", kind, ok)
	}
	blockPlayer(t, registry, "t3", "src", 3)
	if kind, ok := registry.Effective("t3"); !ok || kind != impl.MarkerBlock {
		t.Fatalf("Effective(t3) = %q, %v; want block", kind, ok)
	}
	explanation, ok := registry.Explain("t2")
	if !ok || explanation.Effective != impl.MarkerAvoid || explanation.Reason != impl.MarkerAvoid {
		t.Fatalf("Explain(t2) = %+v, %v; want avoid", explanation, ok)
	}
	if _, ok := registry.Explain("missing"); ok {
		t.Fatalf("Explain(missing) reported an unknown target")
	}
}

func TestLimitRecyclesEarliest(t *testing.T) {
	registry := newRegistry(t)
	markPlayer(t, registry, "w1", impl.MarkerWatch, "src", 5)
	advance(t, registry)
	markPlayer(t, registry, "w2", impl.MarkerWatch, "src", 5)
	advance(t, registry)
	markPlayer(t, registry, "w3", impl.MarkerWatch, "src", 5)

	if _, ok := registry.MarkerOf("w1", impl.MarkerWatch); ok {
		t.Fatalf("earliest watch marker was not recycled")
	}
	if _, ok := registry.MarkerOf("w2", impl.MarkerWatch); !ok {
		t.Fatalf("second watch marker is missing")
	}
	stored, ok := registry.MarkerOf("w3", impl.MarkerWatch)
	if !ok || stored.CreatedMatch != 2 {
		t.Fatalf("third watch marker = %+v, %v; want created at match 2", stored, ok)
	}
	quota, err := registry.Quota(impl.MarkerWatch)
	if err != nil {
		t.Fatalf("Quota(watch) failed: %v", err)
	}
	if quota.Used != 2 || quota.Remaining != 0 {
		t.Fatalf("watch quota = %+v, want used 2 remaining 0", quota)
	}
}

func TestExpiredNotReturned(t *testing.T) {
	registry := newRegistry(t)
	markPlayer(t, registry, "t1", impl.MarkerWatch, "src", 2)
	first := advance(t, registry)
	if first.Expired != 0 {
		t.Fatalf("first advance expired = %d, want 0", first.Expired)
	}
	second := advance(t, registry)
	if second.Match != 2 || second.Expired != 1 {
		t.Fatalf("second advance = %+v, want match 2 expired 1", second)
	}
	if _, ok := registry.Effective("t1"); ok {
		t.Fatalf("expired watch marker is still effective")
	}
	third := advance(t, registry)
	if third.Expired != 0 {
		t.Fatalf("third advance expired = %d, want 0", third.Expired)
	}
}

func TestUnmarkAndUnblock(t *testing.T) {
	registry := newRegistry(t)
	markPlayer(t, registry, "t1", impl.MarkerWatch, "src", 3)
	removed, err := registry.Unmark("t1", impl.MarkerWatch)
	if err != nil || !removed {
		t.Fatalf("Unmark(t1, watch) = %v, %v; want removed", removed, err)
	}
	removed, err = registry.Unmark("t1", impl.MarkerWatch)
	if err != nil || removed {
		t.Fatalf("second Unmark(t1, watch) = %v, %v; want not removed", removed, err)
	}
	if removed, err := registry.Unmark("missing", impl.MarkerWatch); err != nil || removed {
		t.Fatalf("Unmark(missing) = %v, %v; want not removed", removed, err)
	}

	blockPlayer(t, registry, "t2", "src", 3)
	removed, err = registry.Unblock("t2")
	if err != nil || !removed {
		t.Fatalf("Unblock(t2) = %v, %v; want removed", removed, err)
	}
	removed, err = registry.Unblock("t2")
	if err != nil || removed {
		t.Fatalf("second Unblock(t2) = %v, %v; want not removed", removed, err)
	}
}

func TestAdvanceMatchDecrements(t *testing.T) {
	registry := newRegistry(t)
	markPlayer(t, registry, "m1", impl.MarkerWatch, "src", 2)
	markPlayer(t, registry, "m2", impl.MarkerAvoid, "src", 1)
	blockPlayer(t, registry, "m3", "src", 1)

	result := advance(t, registry)
	if result.Match != 1 || result.Expired != 2 {
		t.Fatalf("AdvanceMatch = %+v, want match 1 expired 2", result)
	}
	if registry.MatchNumber() != 1 {
		t.Fatalf("MatchNumber() = %d, want 1", registry.MatchNumber())
	}
	if kind, ok := registry.Effective("m1"); !ok || kind != impl.MarkerWatch {
		t.Fatalf("Effective(m1) = %q, %v; want watch", kind, ok)
	}
	if _, ok := registry.Effective("m2"); ok {
		t.Fatalf("expired avoid marker is still effective")
	}
	if _, ok := registry.Effective("m3"); ok {
		t.Fatalf("expired block marker is still effective")
	}
}

func TestQuotasAndUnknownKind(t *testing.T) {
	registry := newRegistry(t)
	markPlayer(t, registry, "t1", impl.MarkerWatch, "src", 2)
	markPlayer(t, registry, "t2", impl.MarkerAvoid, "src", 2)
	blockPlayer(t, registry, "t3", "src", 2)

	quotas := registry.Quotas()
	if len(quotas) != 3 {
		t.Fatalf("Quotas() = %d entries, want 3", len(quotas))
	}
	wantKinds := []string{impl.MarkerWatch, impl.MarkerAvoid, impl.MarkerBlock}
	for i, quota := range quotas {
		if quota.Kind != wantKinds[i] {
			t.Fatalf("Quotas()[%d] kind = %q, want %q", i, quota.Kind, wantKinds[i])
		}
		if quota.Limit != 2 || quota.Used != 1 || quota.Remaining != 1 {
			t.Fatalf("Quotas()[%d] = %+v, want limit 2 used 1 remaining 1", i, quota)
		}
	}
	blockQuota, err := registry.Quota(impl.MarkerBlock)
	if err != nil {
		t.Fatalf("Quota(block) failed: %v", err)
	}
	if blockQuota.Used != 1 || blockQuota.Remaining != 1 {
		t.Fatalf("block quota = %+v, want used 1 remaining 1", blockQuota)
	}
}

func TestExplainEntriesOrder(t *testing.T) {
	registry := newRegistry(t)
	markPlayer(t, registry, "t1", impl.MarkerWatch, "src", 3)
	markPlayer(t, registry, "t1", impl.MarkerAvoid, "src", 3)
	explanation, ok := registry.Explain("t1")
	if !ok || explanation.TargetID != "t1" {
		t.Fatalf("Explain(t1) = %+v, %v; want t1", explanation, ok)
	}
	if explanation.Effective != impl.MarkerAvoid || explanation.Reason != impl.MarkerAvoid {
		t.Fatalf("Explain(t1) = %+v, want avoid", explanation)
	}
	if len(explanation.Entries) != 2 {
		t.Fatalf("Explain(t1) entries = %d, want 2", len(explanation.Entries))
	}
	if explanation.Entries[0].Kind != impl.MarkerWatch || explanation.Entries[1].Kind != impl.MarkerAvoid {
		t.Fatalf("Explain(t1) entry order = %q, %q; want watch then avoid",
			explanation.Entries[0].Kind, explanation.Entries[1].Kind)
	}
}

func TestSnapshotRestore(t *testing.T) {
	registry := newRegistry(t)
	markPlayer(t, registry, "t1", impl.MarkerWatch, "src", 4)
	markPlayer(t, registry, "t1", impl.MarkerAvoid, "src", 3)
	blockPlayer(t, registry, "t2", "src", 3)
	advance(t, registry)
	data, err := registry.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := impl.NewPlayerMarkerRegistry(impl.MarkerConfig{WatchLimit: 2, AvoidLimit: 2, BlockLimit: 2})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.MatchNumber() != 1 {
		t.Fatalf("restored MatchNumber() = %d, want 1", restored.MatchNumber())
	}
	if kind, ok := restored.Effective("t1"); !ok || kind != impl.MarkerAvoid {
		t.Fatalf("restored Effective(t1) = %q, %v; want avoid", kind, ok)
	}
	if kind, ok := restored.Effective("t2"); !ok || kind != impl.MarkerBlock {
		t.Fatalf("restored Effective(t2) = %q, %v; want block", kind, ok)
	}
	watch, ok := restored.MarkerOf("t1", impl.MarkerWatch)
	if !ok || watch.RemainingMatches != 3 || watch.CreatedMatch != 0 {
		t.Fatalf("restored watch marker = %+v, %v; want remaining 3 created 0", watch, ok)
	}
	result := advance(t, restored)
	if result.Match != 2 || result.Expired != 0 {
		t.Fatalf("advance after restore = %+v, want match 2 expired 0", result)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	registry := newRegistry(t)
	markPlayer(t, registry, "t1", impl.MarkerWatch, "src", 3)
	if err := registry.Restore([]byte("{bad-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	if err := registry.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil payload error = %v, want ErrBadSnapshot", err)
	}
	if kind, ok := registry.Effective("t1"); !ok || kind != impl.MarkerWatch {
		t.Fatalf("Effective(t1) after failed restore = %q, %v; want watch", kind, ok)
	}
	if registry.MatchNumber() != 0 {
		t.Fatalf("MatchNumber() = %d after failed restore, want 0", registry.MatchNumber())
	}
}

func TestConcurrentMarks(t *testing.T) {
	registry := impl.NewPlayerMarkerRegistry(impl.MarkerConfig{WatchLimit: 20, AvoidLimit: 2, BlockLimit: 2})
	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := registry.Mark(fmt.Sprintf("target-%02d", n), impl.MarkerWatch, "src", 3)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Mark failed: %v", err)
		}
	}
	quota, err := registry.Quota(impl.MarkerWatch)
	if err != nil {
		t.Fatalf("Quota(watch) failed: %v", err)
	}
	if quota.Used != workers || quota.Remaining != 20-workers {
		t.Fatalf("watch quota after concurrent marks = %+v, want used %d", quota, workers)
	}
	if registry.MatchNumber() != 0 {
		t.Fatalf("MatchNumber() = %d, want 0", registry.MatchNumber())
	}
}
