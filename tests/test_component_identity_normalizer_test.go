package task

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-03"
)

func sourcePolicies() []impl.SourcePolicy {
	return []impl.SourcePolicy{
		{Name: "alpha", Trust: 9},
		{Name: "beta", Trust: 5},
		{Name: "gamma", Trust: 1},
	}
}

func newNormalizer(t *testing.T) *impl.ComponentIdentityNormalizer {
	t.Helper()
	n, err := impl.NewComponentIdentityNormalizer(sourcePolicies())
	if err != nil {
		t.Fatalf("NewComponentIdentityNormalizer failed: %v", err)
	}
	return n
}

func sampleID() impl.ComponentID {
	return impl.ComponentID{Ecosystem: "Maven", Namespace: "org.example", Name: "lib-core", Version: "1.4.2"}
}

func digestOf(letter string) string {
	return strings.Repeat(letter, 64)
}

func submitEntry(t *testing.T, n *impl.ComponentIdentityNormalizer, entryID, source string, id impl.ComponentID, digest string, qualifiers map[string]string) string {
	t.Helper()
	got, err := n.Submit(impl.ComponentEntry{
		EntryID:    entryID,
		Source:     source,
		ID:         id,
		Qualifiers: qualifiers,
		Digest:     digest,
	})
	if err != nil {
		t.Fatalf("Submit(%q, %q) failed: %v", entryID, source, err)
	}
	return got
}

func requireQualifier(t *testing.T, got map[string]string, key, want string) {
	t.Helper()
	if value, ok := got[key]; !ok || value != want {
		t.Fatalf("qualifier %q = %q, %v; want %q", key, value, ok, want)
	}
}

func TestNewValidatesSourcePolicies(t *testing.T) {
	if _, err := impl.NewComponentIdentityNormalizer([]impl.SourcePolicy{
		{Name: "alpha", Trust: 1},
		{Name: "alpha", Trust: 2},
	}); !errors.Is(err, impl.ErrInvalidSource) {
		t.Fatalf("duplicate source error = %v, want ErrInvalidSource", err)
	}
	if _, err := impl.NewComponentIdentityNormalizer([]impl.SourcePolicy{{Name: " ", Trust: 1}}); !errors.Is(err, impl.ErrInvalidSource) {
		t.Fatalf("blank source error = %v, want ErrInvalidSource", err)
	}
	if _, err := impl.NewComponentIdentityNormalizer([]impl.SourcePolicy{{Name: "alpha", Trust: -1}}); !errors.Is(err, impl.ErrInvalidSource) {
		t.Fatalf("negative trust error = %v, want ErrInvalidSource", err)
	}
	tooMany := make([]impl.SourcePolicy, 0, impl.MaxSources+1)
	for i := 0; i <= impl.MaxSources; i++ {
		tooMany = append(tooMany, impl.SourcePolicy{Name: fmt.Sprintf("s-%d", i), Trust: i})
	}
	if _, err := impl.NewComponentIdentityNormalizer(tooMany); !errors.Is(err, impl.ErrSourceLimit) {
		t.Fatalf("source over limit error = %v, want ErrSourceLimit", err)
	}
	n := newNormalizer(t)
	if got := len(n.Policies()); got != 3 {
		t.Fatalf("policies = %d, want 3", got)
	}
}

func TestSubmitValidatesEntry(t *testing.T) {
	n := newNormalizer(t)
	badEcosystem := sampleID()
	badEcosystem.Ecosystem = " "
	if _, err := n.Submit(impl.ComponentEntry{EntryID: "e1", Source: "alpha", ID: badEcosystem, Digest: digestOf("a")}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank ecosystem error = %v, want ErrInvalidEntry", err)
	}
	badName := sampleID()
	badName.Name = ""
	if _, err := n.Submit(impl.ComponentEntry{EntryID: "e1", Source: "alpha", ID: badName, Digest: digestOf("a")}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank name error = %v, want ErrInvalidEntry", err)
	}
	badVersion := sampleID()
	badVersion.Version = " "
	if _, err := n.Submit(impl.ComponentEntry{EntryID: "e1", Source: "alpha", ID: badVersion, Digest: digestOf("a")}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank version error = %v, want ErrInvalidEntry", err)
	}
	if _, err := n.Submit(impl.ComponentEntry{EntryID: " ", Source: "alpha", ID: sampleID(), Digest: digestOf("a")}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank entry id error = %v, want ErrInvalidEntry", err)
	}
	if _, err := n.Submit(impl.ComponentEntry{EntryID: "e1", Source: "missing", ID: sampleID(), Digest: digestOf("a")}); !errors.Is(err, impl.ErrUnknownSource) {
		t.Fatalf("unknown source error = %v, want ErrUnknownSource", err)
	}
	if _, err := n.Submit(impl.ComponentEntry{EntryID: "e1", Source: "alpha", ID: sampleID(), Digest: "zz"}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("bad digest error = %v, want ErrInvalidEntry", err)
	}
	if _, err := n.Submit(impl.ComponentEntry{EntryID: "e1", Source: "alpha", ID: sampleID(), Digest: digestOf("a"), Qualifiers: map[string]string{" ": "x"}}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank qualifier key error = %v, want ErrInvalidEntry", err)
	}
	tooManyQualifiers := make(map[string]string, impl.MaxQualifiers+1)
	for i := 0; i <= impl.MaxQualifiers; i++ {
		tooManyQualifiers[fmt.Sprintf("k-%d", i)] = "v"
	}
	if _, err := n.Submit(impl.ComponentEntry{EntryID: "e1", Source: "alpha", ID: sampleID(), Digest: digestOf("a"), Qualifiers: tooManyQualifiers}); !errors.Is(err, impl.ErrQualifierLimit) {
		t.Fatalf("qualifier over limit error = %v, want ErrQualifierLimit", err)
	}
	entryID := submitEntry(t, n, "e-ok", "alpha", sampleID(), digestOf("a"), nil)
	if entryID != "e-ok" {
		t.Fatalf("submit token = %q, want e-ok", entryID)
	}
}

func TestSubmitIdempotentByEntryID(t *testing.T) {
	n := newNormalizer(t)
	submitEntry(t, n, "e1", "alpha", sampleID(), digestOf("a"), map[string]string{"arch": "amd64"})
	submitEntry(t, n, "e1", "alpha", sampleID(), digestOf("a"), map[string]string{"arch": "amd64"})
	if got := n.Stats().Entries; got != 1 {
		t.Fatalf("entries = %d, want 1 after identical resubmission", got)
	}
	if _, err := n.Submit(impl.ComponentEntry{
		EntryID: "e1",
		Source:  "alpha",
		ID:      sampleID(),
		Digest:  digestOf("b"),
	}); !errors.Is(err, impl.ErrEntryConflict) {
		t.Fatalf("conflicting entry error = %v, want ErrEntryConflict", err)
	}
	if got := n.Stats().Entries; got != 1 {
		t.Fatalf("entries = %d, want 1 after rejected resubmission", got)
	}
}

func TestQualifiersDoNotJoinIdentity(t *testing.T) {
	n := newNormalizer(t)
	id := sampleID()
	submitEntry(t, n, "e1", "alpha", id, digestOf("a"), map[string]string{"arch": "amd64"})
	submitEntry(t, n, "e2", "beta", id, digestOf("a"), map[string]string{"os": "linux"})
	clusters := n.Normalize()
	if len(clusters) != 1 {
		t.Fatalf("clusters = %d, want 1", len(clusters))
	}
	cluster := clusters[0]
	if cluster.Conflicted || cluster.Digest != digestOf("a") {
		t.Fatalf("cluster = %+v, want merged digest a", cluster)
	}
	requireQualifier(t, cluster.Qualifiers, "arch", "amd64")
	requireQualifier(t, cluster.Qualifiers, "os", "linux")
	if len(cluster.Sources) != 2 || cluster.Sources[0] != "alpha" || cluster.Sources[1] != "beta" {
		t.Fatalf("sources = %v, want [alpha beta]", cluster.Sources)
	}
}

func TestQualifierMergePrefersTrustedSource(t *testing.T) {
	n := newNormalizer(t)
	id := sampleID()
	submitEntry(t, n, "e1", "alpha", id, digestOf("a"), map[string]string{"arch": "amd64"})
	submitEntry(t, n, "e2", "beta", id, digestOf("a"), map[string]string{"arch": "arm64", "os": "linux"})
	cluster, ok := n.Cluster(id)
	if !ok {
		t.Fatalf("Cluster not found")
	}
	requireQualifier(t, cluster.Qualifiers, "arch", "amd64")
	requireQualifier(t, cluster.Qualifiers, "os", "linux")
}

func TestQualifierTieBreakBySourceName(t *testing.T) {
	n, err := impl.NewComponentIdentityNormalizer([]impl.SourcePolicy{
		{Name: "beta", Trust: 3},
		{Name: "alpha", Trust: 3},
	})
	if err != nil {
		t.Fatalf("NewComponentIdentityNormalizer failed: %v", err)
	}
	id := sampleID()
	submitEntry(t, n, "e1", "beta", id, digestOf("a"), map[string]string{"arch": "arm64"})
	submitEntry(t, n, "e2", "alpha", id, digestOf("a"), map[string]string{"arch": "amd64"})
	cluster, ok := n.Cluster(id)
	if !ok {
		t.Fatalf("Cluster not found")
	}
	requireQualifier(t, cluster.Qualifiers, "arch", "amd64")
}

func TestDifferentVersionIsDifferentCluster(t *testing.T) {
	n := newNormalizer(t)
	first := sampleID()
	second := sampleID()
	second.Version = "1.4.3"
	submitEntry(t, n, "e1", "alpha", first, digestOf("a"), nil)
	submitEntry(t, n, "e2", "alpha", second, digestOf("a"), nil)
	if got := len(n.Normalize()); got != 2 {
		t.Fatalf("clusters = %d, want 2", got)
	}
	if _, ok := n.Cluster(first); !ok {
		t.Fatalf("Cluster(first) not found")
	}
	if _, ok := n.Cluster(second); !ok {
		t.Fatalf("Cluster(second) not found")
	}
}

func TestEcosystemAndNamespaceCaseInsensitive(t *testing.T) {
	n := newNormalizer(t)
	lower := sampleID()
	upper := sampleID()
	upper.Ecosystem = "MAVEN"
	upper.Namespace = "ORG.EXAMPLE"
	otherName := sampleID()
	otherName.Name = "Lib-Core"
	submitEntry(t, n, "e1", "alpha", lower, digestOf("a"), nil)
	submitEntry(t, n, "e2", "beta", upper, digestOf("a"), nil)
	submitEntry(t, n, "e3", "alpha", otherName, digestOf("a"), nil)
	clusters := n.Normalize()
	if len(clusters) != 2 {
		t.Fatalf("clusters = %d, want 2", len(clusters))
	}
	merged, ok := n.Cluster(lower)
	if !ok || len(merged.Sources) != 2 {
		t.Fatalf("Cluster(lower) = %+v, %v; want two sources", merged, ok)
	}
	if _, ok := n.Cluster(otherName); !ok {
		t.Fatalf("Cluster(otherName) not found; names must stay case sensitive")
	}
}

func TestDigestConflictIsolatesCandidates(t *testing.T) {
	n := newNormalizer(t)
	id := sampleID()
	submitEntry(t, n, "e1", "alpha", id, digestOf("a"), map[string]string{"arch": "amd64"})
	submitEntry(t, n, "e2", "beta", id, digestOf("b"), map[string]string{"arch": "arm64"})
	cluster, ok := n.Cluster(id)
	if !ok {
		t.Fatalf("Cluster not found")
	}
	if !cluster.Conflicted || cluster.Digest != "" {
		t.Fatalf("cluster = %+v, want conflicted without merged digest", cluster)
	}
	if len(cluster.Candidates) != 2 {
		t.Fatalf("candidates = %d, want 2", len(cluster.Candidates))
	}
	if cluster.Candidates[0].Digest != digestOf("a") || cluster.Candidates[1].Digest != digestOf("b") {
		t.Fatalf("candidate digests = %q, %q; want sorted a, b", cluster.Candidates[0].Digest, cluster.Candidates[1].Digest)
	}
	if len(n.Conflicts()) != 1 {
		t.Fatalf("conflicts = %d, want 1", len(n.Conflicts()))
	}
	stats := n.Stats()
	if stats.Conflicted != 1 || stats.Candidates != 2 {
		t.Fatalf("stats = %+v, want 1 conflicted and 2 candidates", stats)
	}
}

func TestWithdrawSourceRecomputesCluster(t *testing.T) {
	n := newNormalizer(t)
	id := sampleID()
	submitEntry(t, n, "e1", "alpha", id, digestOf("a"), map[string]string{"arch": "amd64"})
	submitEntry(t, n, "e2", "beta", id, digestOf("b"), map[string]string{"arch": "arm64", "os": "linux"})
	removed, err := n.WithdrawSource("beta")
	if err != nil {
		t.Fatalf("WithdrawSource failed: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	cluster, ok := n.Cluster(id)
	if !ok || cluster.Conflicted {
		t.Fatalf("cluster after withdraw = %+v, %v; want merged", cluster, ok)
	}
	if cluster.Digest != digestOf("a") {
		t.Fatalf("digest after withdraw = %q, want %q", cluster.Digest, digestOf("a"))
	}
	requireQualifier(t, cluster.Qualifiers, "arch", "amd64")
	if _, ok := cluster.Qualifiers["os"]; ok {
		t.Fatalf("qualifiers = %v, want beta contribution removed", cluster.Qualifiers)
	}
	if len(n.CandidatesFor(id)) != 0 {
		t.Fatalf("candidates after withdraw = %d, want 0", len(n.CandidatesFor(id)))
	}
	if n.Stats().WithdrawnEntries != 1 {
		t.Fatalf("withdrawn entries = %d, want 1", n.Stats().WithdrawnEntries)
	}
}

func TestWithdrawUnknownSource(t *testing.T) {
	n := newNormalizer(t)
	id := sampleID()
	submitEntry(t, n, "e1", "alpha", id, digestOf("a"), nil)
	if _, err := n.WithdrawSource("missing"); !errors.Is(err, impl.ErrUnknownSource) {
		t.Fatalf("unknown source error = %v, want ErrUnknownSource", err)
	}
	removed, err := n.WithdrawSource("gamma")
	if err != nil || removed != 0 {
		t.Fatalf("WithdrawSource(gamma) = %d, %v; want 0, nil", removed, err)
	}
	if _, ok := n.Cluster(id); !ok {
		t.Fatalf("Cluster not found after withdrawing an empty source")
	}
	if n.Stats().Entries != 1 {
		t.Fatalf("entries = %d, want 1", n.Stats().Entries)
	}
}

func TestWithdrawEntryKeepsOtherSources(t *testing.T) {
	n := newNormalizer(t)
	id := sampleID()
	submitEntry(t, n, "e1", "alpha", id, digestOf("a"), map[string]string{"arch": "amd64"})
	submitEntry(t, n, "e2", "beta", id, digestOf("a"), map[string]string{"os": "linux"})
	if err := n.WithdrawEntry("e1"); err != nil {
		t.Fatalf("WithdrawEntry failed: %v", err)
	}
	cluster, ok := n.Cluster(id)
	if !ok {
		t.Fatalf("Cluster not found")
	}
	if len(cluster.Sources) != 1 || cluster.Sources[0] != "beta" {
		t.Fatalf("sources = %v, want [beta]", cluster.Sources)
	}
	requireQualifier(t, cluster.Qualifiers, "os", "linux")
	if _, ok := cluster.Qualifiers["arch"]; ok {
		t.Fatalf("qualifiers = %v, want alpha contribution removed", cluster.Qualifiers)
	}
	if err := n.WithdrawEntry("e1"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("second withdraw error = %v, want ErrEntryNotFound", err)
	}
}

func TestNormalizeDeterministicAcrossSubmitOrder(t *testing.T) {
	id := sampleID()
	entries := []impl.ComponentEntry{
		{EntryID: "e1", Source: "alpha", ID: id, Digest: digestOf("a"), Qualifiers: map[string]string{"z": "1"}},
		{EntryID: "e2", Source: "beta", ID: id, Digest: digestOf("a"), Qualifiers: map[string]string{"a": "2"}},
	}
	first := newNormalizer(t)
	submitEntry(t, first, entries[0].EntryID, entries[0].Source, entries[0].ID, entries[0].Digest, entries[0].Qualifiers)
	submitEntry(t, first, entries[1].EntryID, entries[1].Source, entries[1].ID, entries[1].Digest, entries[1].Qualifiers)
	second := newNormalizer(t)
	submitEntry(t, second, entries[1].EntryID, entries[1].Source, entries[1].ID, entries[1].Digest, entries[1].Qualifiers)
	submitEntry(t, second, entries[0].EntryID, entries[0].Source, entries[0].ID, entries[0].Digest, entries[0].Qualifiers)
	left := first.Normalize()
	right := second.Normalize()
	if len(left) != 1 || len(right) != 1 {
		t.Fatalf("cluster counts = %d, %d; want 1, 1", len(left), len(right))
	}
	if left[0].Key != right[0].Key || left[0].Digest != right[0].Digest {
		t.Fatalf("clusters differ across submit order: %+v vs %+v", left[0], right[0])
	}
	if !reflect.DeepEqual(left[0].Sources, right[0].Sources) {
		t.Fatalf("source order differs: %v vs %v", left[0].Sources, right[0].Sources)
	}
	if !reflect.DeepEqual(left[0].Qualifiers, right[0].Qualifiers) {
		t.Fatalf("qualifiers differ: %v vs %v", left[0].Qualifiers, right[0].Qualifiers)
	}
}

func TestConcurrentSubmit(t *testing.T) {
	n := newNormalizer(t)
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			id := sampleID()
			id.Name = fmt.Sprintf("lib-%d", index)
			_, err := n.Submit(impl.ComponentEntry{
				EntryID: fmt.Sprintf("e-%d", index),
				Source:  "alpha",
				ID:      id,
				Digest:  digestOf("a"),
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Submit failed: %v", err)
		}
	}
	if got := n.Stats().Entries; got != workers {
		t.Fatalf("entries = %d, want %d", got, workers)
	}
	if got := len(n.Normalize()); got != workers {
		t.Fatalf("clusters = %d, want %d", got, workers)
	}
}

func TestSnapshotRestoreKeepsConflictCandidates(t *testing.T) {
	n := newNormalizer(t)
	id := sampleID()
	submitEntry(t, n, "e1", "alpha", id, digestOf("a"), map[string]string{"arch": "amd64"})
	submitEntry(t, n, "e2", "beta", id, digestOf("b"), map[string]string{"arch": "arm64"})
	blob, err := n.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if _, err := n.WithdrawSource("beta"); err != nil {
		t.Fatalf("WithdrawSource failed: %v", err)
	}
	if _, ok := n.Cluster(id); !ok {
		t.Fatalf("Cluster not found after withdraw")
	}
	if len(n.Conflicts()) != 0 {
		t.Fatalf("conflicts after withdraw = %d, want 0", len(n.Conflicts()))
	}
	if err := n.Restore(blob); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := len(n.Conflicts()); got != 1 {
		t.Fatalf("conflicts after restore = %d, want 1", got)
	}
	candidates := n.CandidatesFor(id)
	if len(candidates) != 2 || candidates[0].Digest != digestOf("a") || candidates[1].Digest != digestOf("b") {
		t.Fatalf("candidates after restore = %+v, want two sorted candidates", candidates)
	}
	if err := n.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if got := len(n.Conflicts()); got != 1 {
		t.Fatalf("conflicts after bad restore = %d, want unchanged", got)
	}
	removed, err := n.WithdrawSource("beta")
	if err != nil || removed != 1 {
		t.Fatalf("WithdrawSource after restore = %d, %v; want 1, nil", removed, err)
	}
}
