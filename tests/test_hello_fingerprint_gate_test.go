package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-20"
)

func gateConfig() impl.GateConfig {
	return impl.GateConfig{MaxEntries: 4, MaxRevisions: 6}
}

func newGate() *impl.HelloFingerprintGate {
	return impl.NewHelloFingerprintGate(gateConfig())
}

func helloA() []impl.HelloField {
	return []impl.HelloField{{Name: "ja3", Value: "aaa"}, {Name: "ext", Value: "1"}}
}

func helloB() []impl.HelloField {
	return []impl.HelloField{{Name: "ja3", Value: "bbb"}, {Name: "ext", Value: "1"}}
}

func helloC() []impl.HelloField {
	return []impl.HelloField{{Name: "ja3", Value: "zzz"}}
}

func mustEntry(t *testing.T, g *impl.HelloFingerprintGate, name string, fields []impl.HelloField, action string) impl.DirectoryEntry {
	t.Helper()
	entry, err := g.RegisterEntry(name, fields, action)
	if err != nil {
		t.Fatalf("RegisterEntry(%q, %v) failed: %v", name, action, err)
	}
	return entry
}

func mustPublish(t *testing.T, g *impl.HelloFingerprintGate) impl.Revision {
	t.Helper()
	rev, err := g.PublishRevision()
	if err != nil {
		t.Fatalf("PublishRevision failed: %v", err)
	}
	return rev
}

func mustOpen(t *testing.T, g *impl.HelloFingerprintGate, connID string, fields []impl.HelloField) impl.ConnectionVerdict {
	t.Helper()
	verdict, err := g.OpenConnection(connID, fields)
	if err != nil {
		t.Fatalf("OpenConnection(%q) failed: %v", connID, err)
	}
	return verdict
}

func TestComputeFingerprintNormalization(t *testing.T) {
	g := newGate()
	first, err := g.ComputeFingerprint(helloA())
	if err != nil {
		t.Fatalf("ComputeFingerprint failed: %v", err)
	}
	if first == "" {
		t.Fatal("fingerprint is empty")
	}
	reordered, err := g.ComputeFingerprint([]impl.HelloField{{Name: "ext", Value: "1"}, {Name: "ja3", Value: "aaa"}})
	if err != nil {
		t.Fatalf("reordered ComputeFingerprint failed: %v", err)
	}
	if reordered != first {
		t.Fatalf("extension order changed the fingerprint: %q vs %q", reordered, first)
	}
	caseFolded, err := g.ComputeFingerprint([]impl.HelloField{{Name: "JA3", Value: "aaa"}, {Name: "EXT", Value: "1"}})
	if err != nil {
		t.Fatalf("uppercase ComputeFingerprint failed: %v", err)
	}
	if caseFolded != first {
		t.Fatalf("field name case changed the fingerprint: %q vs %q", caseFolded, first)
	}
	other, err := g.ComputeFingerprint(helloB())
	if err != nil {
		t.Fatalf("ComputeFingerprint(B) failed: %v", err)
	}
	if other == first {
		t.Fatal("different field values produced the same fingerprint")
	}
	if _, err := g.ComputeFingerprint(nil); !errors.Is(err, impl.ErrInvalidHello) {
		t.Fatalf("empty hello error = %v, want ErrInvalidHello", err)
	}
	if _, err := g.ComputeFingerprint([]impl.HelloField{{Name: " ", Value: "x"}}); !errors.Is(err, impl.ErrInvalidHello) {
		t.Fatalf("blank field name error = %v, want ErrInvalidHello", err)
	}
	if _, err := g.ComputeFingerprint([]impl.HelloField{{Name: "ja3", Value: "a"}, {Name: "JA3", Value: "b"}}); !errors.Is(err, impl.ErrInvalidHello) {
		t.Fatalf("duplicate field name error = %v, want ErrInvalidHello", err)
	}
}

func TestRegisterEntryValidation(t *testing.T) {
	g := newGate()
	if _, err := g.RegisterEntry(" ", helloA(), impl.ActionAllow); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank entry name error = %v, want ErrInvalidEntry", err)
	}
	if _, err := g.RegisterEntry("e1", helloA(), "block"); !errors.Is(err, impl.ErrInvalidAction) {
		t.Fatalf("invalid action error = %v, want ErrInvalidAction", err)
	}
	if _, err := g.RegisterEntry("e1", nil, impl.ActionAllow); !errors.Is(err, impl.ErrInvalidHello) {
		t.Fatalf("invalid hello error = %v, want ErrInvalidHello", err)
	}
	entry := mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	if entry.Name != "allow-hello" || entry.Action != impl.ActionAllow || entry.RevisionID != "rev-1" || entry.Fingerprint == "" {
		t.Fatalf("entry = %+v, want rule in rev-1", entry)
	}
	reordered := []impl.HelloField{{Name: "ext", Value: "1"}, {Name: "ja3", Value: "aaa"}}
	if _, err := g.RegisterEntry("dup", reordered, impl.ActionReject); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate fingerprint error = %v, want ErrEntryExists", err)
	}
	limited := impl.NewHelloFingerprintGate(impl.GateConfig{MaxEntries: 2, MaxRevisions: 6})
	mustEntry(t, limited, "one", helloA(), impl.ActionAllow)
	mustEntry(t, limited, "two", helloB(), impl.ActionAllow)
	if _, err := limited.RegisterEntry("three", helloC(), impl.ActionAllow); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("entry over limit error = %v, want ErrEntryLimit", err)
	}
}

func TestPublishRevisionStateMachine(t *testing.T) {
	g := newGate()
	if _, ok := g.ActiveRevision(); ok {
		t.Fatal("fresh gate reports an active revision")
	}
	if revs := g.Revisions(); len(revs) != 1 || revs[0].State != impl.RevisionDraft || revs[0].ID != "rev-1" {
		t.Fatalf("fresh revisions = %+v, want one draft rev-1", revs)
	}
	if _, err := g.PublishRevision(); !errors.Is(err, impl.ErrEmptyRevision) {
		t.Fatalf("publish empty revision error = %v, want ErrEmptyRevision", err)
	}
	mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	published := mustPublish(t, g)
	if published.ID != "rev-1" || published.Number != 1 || published.State != impl.RevisionActive || published.EntryCount != 1 || published.Digest == "" {
		t.Fatalf("published revision = %+v, want active rev-1 with one entry", published)
	}
	active, ok := g.ActiveRevision()
	if !ok || active.ID != "rev-1" {
		t.Fatalf("ActiveRevision = %+v, %v; want rev-1", active, ok)
	}
	if revs := g.Revisions(); len(revs) != 2 || revs[1].ID != "rev-2" || revs[1].State != impl.RevisionDraft {
		t.Fatalf("revisions after publish = %+v, want a new draft rev-2", revs)
	}
	if entries := g.EntriesOf("rev-2"); len(entries) != 1 || entries[0].RevisionID != "rev-2" {
		t.Fatalf("draft entries = %+v, want the copied rule", entries)
	}
	mustEntry(t, g, "reject-hello", helloB(), impl.ActionReject)
	second := mustPublish(t, g)
	if second.ID != "rev-2" || second.EntryCount != 2 || second.PrevID != "rev-1" {
		t.Fatalf("second revision = %+v, want rev-2 after rev-1", second)
	}
	revs := g.Revisions()
	if len(revs) != 3 || revs[0].State != impl.RevisionRetired || revs[1].State != impl.RevisionActive {
		t.Fatalf("revisions = %+v, want rev-1 retired and rev-2 active", revs)
	}
}

func TestRevisionLimit(t *testing.T) {
	g := impl.NewHelloFingerprintGate(impl.GateConfig{MaxEntries: 4, MaxRevisions: 2})
	mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	mustPublish(t, g)
	if _, err := g.PublishRevision(); !errors.Is(err, impl.ErrRevisionLimit) {
		t.Fatalf("publish over revision limit error = %v, want ErrRevisionLimit", err)
	}
	if active, ok := g.ActiveRevision(); !ok || active.ID != "rev-1" {
		t.Fatalf("active revision = %+v, %v; want rev-1", active, ok)
	}
}

func TestConnectionVerdictPinsRevision(t *testing.T) {
	g := newGate()
	mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	mustPublish(t, g)
	verdict := mustOpen(t, g, "c1", helloA())
	if verdict.Action != impl.ActionAllow || verdict.MatchedEntry != "allow-hello" {
		t.Fatalf("verdict = %+v, want allow via allow-hello", verdict)
	}
	if verdict.RevisionID != "rev-1" || verdict.RevisionNumber != 1 {
		t.Fatalf("verdict revision = %q/%d, want rev-1/1", verdict.RevisionID, verdict.RevisionNumber)
	}
	if verdict.State != impl.ConnectionOpenState || verdict.RequestCount != 1 || verdict.Fingerprint == "" {
		t.Fatalf("verdict = %+v, want open connection with one request", verdict)
	}
	stored, ok := g.VerdictOf("c1")
	if !ok || stored != verdict {
		t.Fatalf("VerdictOf = %+v, %v; want %+v", stored, ok, verdict)
	}
}

func TestEvaluateRequestKeepsPinnedVerdict(t *testing.T) {
	g := newGate()
	mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	mustPublish(t, g)
	mustOpen(t, g, "c1", helloA())
	mustEntry(t, g, "reject-hello", helloB(), impl.ActionReject)
	mustPublish(t, g)
	pinned, err := g.EvaluateRequest("c1", helloB())
	if err != nil {
		t.Fatalf("EvaluateRequest failed: %v", err)
	}
	if pinned.Action != impl.ActionAllow || pinned.RevisionID != "rev-1" || pinned.RequestCount != 2 {
		t.Fatalf("pinned verdict = %+v, want allow on rev-1 with two requests", pinned)
	}
	fresh := mustOpen(t, g, "c2", helloA())
	if fresh.RevisionID != "rev-2" || fresh.RevisionNumber != 2 || fresh.Action != impl.ActionAllow {
		t.Fatalf("fresh verdict = %+v, want rev-2 allow", fresh)
	}
	rejected := mustOpen(t, g, "c3", helloB())
	if rejected.Action != impl.ActionReject || rejected.MatchedEntry != "reject-hello" {
		t.Fatalf("reject verdict = %+v, want reject via reject-hello", rejected)
	}
}

func TestDefaultActionApplied(t *testing.T) {
	g := newGate()
	mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	mustPublish(t, g)
	unmatched := mustOpen(t, g, "c1", helloC())
	if unmatched.Action != impl.ActionAllow {
		t.Fatalf("unmatched verdict = %+v, want the default allow", unmatched)
	}
	if g.DefaultAction() != impl.ActionAllow {
		t.Fatalf("DefaultAction = %q, want allow", g.DefaultAction())
	}
	if err := g.SetDefaultAction(impl.ActionChallenge); err != nil {
		t.Fatalf("SetDefaultAction(challenge) failed: %v", err)
	}
	challenged := mustOpen(t, g, "c2", helloC())
	if challenged.Action != impl.ActionChallenge {
		t.Fatalf("unmatched verdict after default change = %+v, want challenge", challenged)
	}
	if err := g.SetDefaultAction("bogus"); !errors.Is(err, impl.ErrInvalidAction) {
		t.Fatalf("invalid default action error = %v, want ErrInvalidAction", err)
	}
	if g.DefaultAction() != impl.ActionChallenge {
		t.Fatalf("DefaultAction = %q, want challenge unchanged", g.DefaultAction())
	}
}

func TestOpenConnectionValidation(t *testing.T) {
	g := newGate()
	if _, err := g.OpenConnection(" ", helloA()); !errors.Is(err, impl.ErrInvalidConnection) {
		t.Fatalf("blank connection error = %v, want ErrInvalidConnection", err)
	}
	if _, err := g.OpenConnection("c1", helloA()); !errors.Is(err, impl.ErrNoActiveRevision) {
		t.Fatalf("open without active revision error = %v, want ErrNoActiveRevision", err)
	}
	mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	mustPublish(t, g)
	if _, err := g.OpenConnection("c1", nil); !errors.Is(err, impl.ErrInvalidHello) {
		t.Fatalf("invalid hello error = %v, want ErrInvalidHello", err)
	}
	mustOpen(t, g, "c1", helloA())
	if _, err := g.OpenConnection("c1", helloA()); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("duplicate connection error = %v, want ErrConnectionExists", err)
	}
	if _, err := g.EvaluateRequest("ghost", helloA()); !errors.Is(err, impl.ErrUnknownConnection) {
		t.Fatalf("unknown connection error = %v, want ErrUnknownConnection", err)
	}
}

func TestCloseConnectionIdempotent(t *testing.T) {
	g := newGate()
	mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	mustPublish(t, g)
	mustOpen(t, g, "c1", helloA())
	closed, err := g.CloseConnection("c1")
	if err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	if closed.State != impl.ConnectionClosedState || closed.Action != impl.ActionAllow || closed.RequestCount != 1 {
		t.Fatalf("closed verdict = %+v, want closed allow with one request", closed)
	}
	again, err := g.CloseConnection("c1")
	if err != nil || again != closed {
		t.Fatalf("second close = %+v, %v; want the same verdict", again, err)
	}
	if _, err := g.EvaluateRequest("c1", helloA()); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("request after close error = %v, want ErrConnectionClosed", err)
	}
	if _, err := g.OpenConnection("c1", helloA()); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("reopening a used identifier error = %v, want ErrConnectionExists", err)
	}
	if stored, ok := g.VerdictOf("c1"); !ok || stored.State != impl.ConnectionClosedState {
		t.Fatalf("VerdictOf after close = %+v, %v", stored, ok)
	}
}

func TestEntriesOfRevisionRetained(t *testing.T) {
	g := newGate()
	mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	mustPublish(t, g)
	mustEntry(t, g, "reject-hello", helloB(), impl.ActionReject)
	mustPublish(t, g)
	firstEntries := g.EntriesOf("rev-1")
	if len(firstEntries) != 1 || firstEntries[0].Name != "allow-hello" || firstEntries[0].RevisionID != "rev-1" {
		t.Fatalf("rev-1 entries = %+v, want the retired rule", firstEntries)
	}
	if entries := g.EntriesOf("rev-2"); len(entries) != 2 {
		t.Fatalf("rev-2 entries = %+v, want two rules", entries)
	}
	if entries := g.EntriesOf("rev-3"); len(entries) != 2 {
		t.Fatalf("rev-3 entries = %+v, want the copied draft", entries)
	}
	if entries := g.EntriesOf("rev-9"); len(entries) != 0 {
		t.Fatalf("unknown revision entries = %+v, want none", entries)
	}
}

func TestRequestCountMonotonic(t *testing.T) {
	g := newGate()
	mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	mustPublish(t, g)
	mustOpen(t, g, "c1", helloA())
	for i := 0; i < 3; i++ {
		if _, err := g.EvaluateRequest("c1", helloA()); err != nil {
			t.Fatalf("EvaluateRequest %d failed: %v", i, err)
		}
	}
	stored, _ := g.VerdictOf("c1")
	if stored.RequestCount != 4 {
		t.Fatalf("request count = %d, want 4", stored.RequestCount)
	}
	if _, err := g.CloseConnection("c1"); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	if stored, _ := g.VerdictOf("c1"); stored.RequestCount != 4 {
		t.Fatalf("request count after close = %d, want 4", stored.RequestCount)
	}
}

func TestSnapshotRestorePinnedVerdicts(t *testing.T) {
	g := newGate()
	mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	mustPublish(t, g)
	opened := mustOpen(t, g, "c1", helloA())
	mustEntry(t, g, "reject-hello", helloB(), impl.ActionReject)
	mustPublish(t, g)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.VerdictOf("c1")
	if !ok || stored != opened {
		t.Fatalf("restored verdict = %+v, %v; want %+v", stored, ok, opened)
	}
	pinned, err := restored.EvaluateRequest("c1", helloB())
	if err != nil {
		t.Fatalf("EvaluateRequest after restore failed: %v", err)
	}
	if pinned.RevisionID != "rev-1" || pinned.Action != impl.ActionAllow || pinned.RequestCount != 2 {
		t.Fatalf("pinned verdict after restore = %+v", pinned)
	}
	if revs := restored.Revisions(); len(revs) != 3 || revs[0].State != impl.RevisionRetired || revs[1].State != impl.RevisionActive {
		t.Fatalf("restored revisions = %+v", revs)
	}
	if err := restored.Restore([]byte("not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if stored, ok := restored.VerdictOf("c1"); !ok || stored != pinned {
		t.Fatalf("state changed after malformed restore: %+v %v, want %+v", stored, ok, pinned)
	}
}

func TestSnapshotRestoreDraftAndAction(t *testing.T) {
	g := newGate()
	if err := g.SetDefaultAction(impl.ActionReject); err != nil {
		t.Fatalf("SetDefaultAction failed: %v", err)
	}
	mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.DefaultAction(); got != impl.ActionReject {
		t.Fatalf("restored default action = %q, want reject", got)
	}
	mustEntry(t, restored, "reject-hello", helloB(), impl.ActionReject)
	rev := mustPublish(t, restored)
	if rev.ID != "rev-1" || rev.EntryCount != 2 {
		t.Fatalf("published revision = %+v, want rev-1 with two entries", rev)
	}
}

func TestConcurrentOpenConnectionUnique(t *testing.T) {
	g := newGate()
	mustEntry(t, g, "allow-hello", helloA(), impl.ActionAllow)
	mustPublish(t, g)
	const workers = 24
	var wg sync.WaitGroup
	var mu sync.Mutex
	okCount := 0
	conflictCount := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.OpenConnection("shared", helloA())
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				okCount++
			case errors.Is(err, impl.ErrConnectionExists):
				conflictCount++
			}
		}()
	}
	wg.Wait()
	if okCount != 1 || conflictCount != workers-1 {
		t.Fatalf("concurrent open results: ok=%d conflict=%d, want 1/%d", okCount, conflictCount, workers-1)
	}
	verdict, ok := g.VerdictOf("shared")
	if !ok || verdict.RequestCount != 1 || verdict.Action != impl.ActionAllow {
		t.Fatalf("stored verdict = %+v, %v; want one allow verdict", verdict, ok)
	}
}

func TestFingerprintStableAcrossInstances(t *testing.T) {
	first := newGate()
	second := newGate()
	fp1, err := first.ComputeFingerprint(helloA())
	if err != nil {
		t.Fatalf("first fingerprint failed: %v", err)
	}
	fp2, err := second.ComputeFingerprint(helloA())
	if err != nil {
		t.Fatalf("second fingerprint failed: %v", err)
	}
	if fp1 != fp2 {
		t.Fatalf("fingerprints differ across instances: %q vs %q", fp1, fp2)
	}
	mustEntry(t, first, "allow-hello", helloA(), impl.ActionAllow)
	mustEntry(t, first, "reject-hello", helloB(), impl.ActionReject)
	mustPublish(t, first)
	mustEntry(t, second, "allow-hello", helloA(), impl.ActionAllow)
	mustEntry(t, second, "reject-hello", helloB(), impl.ActionReject)
	mustPublish(t, second)
	revA, okA := first.ActiveRevision()
	revB, okB := second.ActiveRevision()
	if !okA || !okB || revA.Digest != revB.Digest || revA.ID != revB.ID {
		t.Fatalf("revision digests differ: %+v vs %+v", revA, revB)
	}
}
