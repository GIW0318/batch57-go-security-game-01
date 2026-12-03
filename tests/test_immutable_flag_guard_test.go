package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-06"
)

const flagNow int64 = 1000

func newFlagGuard() *impl.ImmutableFlagGuard {
	return newFlagGuardWith(impl.FlagConfig{
		MaxObjects:       4,
		MaxActiveGrants:  4,
		MaxPathsPerGrant: 2,
		MaxGrantTicks:    100,
	})
}

func newFlagGuardWith(cfg impl.FlagConfig) *impl.ImmutableFlagGuard {
	g := impl.NewImmutableFlagGuard(cfg)
	g.SetNow(flagNow)
	return g
}

func registerObject(t *testing.T, g *impl.ImmutableFlagGuard, objectID string) impl.ProtectedFlag {
	t.Helper()
	flag, err := g.RegisterObject(objectID, "immutable")
	if err != nil {
		t.Fatalf("RegisterObject(%q) failed: %v", objectID, err)
	}
	return flag
}

func issueGrant(t *testing.T, g *impl.ImmutableFlagGuard, objectID string, paths []string, expiresAt int64) impl.Grant {
	t.Helper()
	grant, err := g.IssueGrant(objectID, paths, expiresAt)
	if err != nil {
		t.Fatalf("IssueGrant(%q) failed: %v", objectID, err)
	}
	return grant
}

func activateGrant(t *testing.T, g *impl.ImmutableFlagGuard, grantID string) impl.Grant {
	t.Helper()
	grant, err := g.ActivateGrant(grantID)
	if err != nil {
		t.Fatalf("ActivateGrant(%q) failed: %v", grantID, err)
	}
	return grant
}

func requireFlag(t *testing.T, g *impl.ImmutableFlagGuard, objectID string) impl.ProtectedFlag {
	t.Helper()
	flag, ok := g.FlagOf(objectID)
	if !ok {
		t.Fatalf("FlagOf(%q) not found", objectID)
	}
	return flag
}

func requireGrant(t *testing.T, g *impl.ImmutableFlagGuard, grantID string) impl.Grant {
	t.Helper()
	grant, ok := g.GrantOf(grantID)
	if !ok {
		t.Fatalf("GrantOf(%q) not found", grantID)
	}
	return grant
}

func TestRegisterObjectValidation(t *testing.T) {
	g := newFlagGuard()
	if _, err := g.RegisterObject("", "immutable"); !errors.Is(err, impl.ErrInvalidObject) {
		t.Fatalf("blank object error = %v, want ErrInvalidObject", err)
	}
	if _, err := g.RegisterObject("tenant-a", ""); !errors.Is(err, impl.ErrInvalidObject) {
		t.Fatalf("blank attribute error = %v, want ErrInvalidObject", err)
	}
	flag := registerObject(t, g, "tenant-a")
	if flag.State != impl.FlagReadOnly {
		t.Fatalf("new flag state = %q, want readonly", flag.State)
	}
	if flag.Attribute != "immutable" {
		t.Fatalf("new flag attribute = %q, want immutable", flag.Attribute)
	}
	if _, err := g.RegisterObject("tenant-a", "immutable"); !errors.Is(err, impl.ErrObjectExists) {
		t.Fatalf("duplicate object error = %v, want ErrObjectExists", err)
	}

	limited := newFlagGuardWith(impl.FlagConfig{
		MaxObjects:       1,
		MaxActiveGrants:  4,
		MaxPathsPerGrant: 2,
		MaxGrantTicks:    100,
	})
	registerObject(t, limited, "tenant-a")
	if _, err := limited.RegisterObject("tenant-b", "immutable"); !errors.Is(err, impl.ErrObjectLimit) {
		t.Fatalf("object limit error = %v, want ErrObjectLimit", err)
	}
}

func TestIssueGrantValidation(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")

	if _, err := g.IssueGrant("tenant-missing", []string{"/data/app"}, flagNow+10); !errors.Is(err, impl.ErrObjectNotFound) {
		t.Fatalf("unknown object error = %v, want ErrObjectNotFound", err)
	}
	if _, err := g.IssueGrant("tenant-a", nil, flagNow+10); !errors.Is(err, impl.ErrInvalidGrant) {
		t.Fatalf("empty paths error = %v, want ErrInvalidGrant", err)
	}
	if _, err := g.IssueGrant("tenant-a", []string{"/data/a", "/data/b", "/data/c"}, flagNow+10); !errors.Is(err, impl.ErrInvalidGrant) {
		t.Fatalf("too many paths error = %v, want ErrInvalidGrant", err)
	}
	if _, err := g.IssueGrant("tenant-a", []string{"data/app"}, flagNow+10); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("relative path error = %v, want ErrInvalidPath", err)
	}
	if _, err := g.IssueGrant("tenant-a", []string{"/data/../secret"}, flagNow+10); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("parent traversal error = %v, want ErrInvalidPath", err)
	}
	if _, err := g.IssueGrant("tenant-a", []string{"/data/app"}, flagNow); !errors.Is(err, impl.ErrInvalidGrant) {
		t.Fatalf("deadline equal to now error = %v, want ErrInvalidGrant", err)
	}
	if _, err := g.IssueGrant("tenant-a", []string{"/data/app"}, flagNow+101); !errors.Is(err, impl.ErrGrantLifetime) {
		t.Fatalf("oversized lifetime error = %v, want ErrGrantLifetime", err)
	}

	grant := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+10)
	if grant.State != impl.GrantIssued {
		t.Fatalf("new grant state = %q, want issued", grant.State)
	}
	if flag := requireFlag(t, g, "tenant-a"); flag.State != impl.FlagReadOnly {
		t.Fatalf("object state before activation = %q, want readonly", flag.State)
	}
}

func TestIssueGrantWhileLiveRejected(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")
	grant := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+10)
	if _, err := g.IssueGrant("tenant-a", []string{"/data/app"}, flagNow+20); !errors.Is(err, impl.ErrGrantActive) {
		t.Fatalf("second live grant error = %v, want ErrGrantActive", err)
	}
	activateGrant(t, g, grant.ID)
	if _, err := g.IssueGrant("tenant-a", []string{"/data/app"}, flagNow+20); !errors.Is(err, impl.ErrGrantActive) {
		t.Fatalf("grant over writable object error = %v, want ErrGrantActive", err)
	}
}

func TestActivateGrantState(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")
	grant := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+10)

	if err := g.AuthorizeWrite(grant.ID, "/data/app"); !errors.Is(err, impl.ErrGrantState) {
		t.Fatalf("write before activation error = %v, want ErrGrantState", err)
	}
	active := activateGrant(t, g, grant.ID)
	if active.State != impl.GrantActive {
		t.Fatalf("active grant state = %q, want active", active.State)
	}
	flag := requireFlag(t, g, "tenant-a")
	if flag.State != impl.FlagWritable || flag.GrantID != grant.ID || flag.GrantUntil != flagNow+10 {
		t.Fatalf("writable flag = %+v, want grant %s until %d", flag, grant.ID, flagNow+10)
	}
	if _, err := g.ActivateGrant(grant.ID); !errors.Is(err, impl.ErrGrantState) {
		t.Fatalf("second activation error = %v, want ErrGrantState", err)
	}
}

func TestAuthorizeWritePathBoundary(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")
	grant := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+10)
	activateGrant(t, g, grant.ID)

	if err := g.AuthorizeWrite(grant.ID, "/data/app"); err != nil {
		t.Fatalf("exact path rejected: %v", err)
	}
	if err := g.AuthorizeWrite(grant.ID, "/data/app/config.yml"); err != nil {
		t.Fatalf("child path rejected: %v", err)
	}
	if err := g.AuthorizeWrite(grant.ID, "/data/application"); !errors.Is(err, impl.ErrPathNotAllowed) {
		t.Fatalf("sibling prefix error = %v, want ErrPathNotAllowed", err)
	}
	if err := g.AuthorizeWrite(grant.ID, "/etc/passwd"); !errors.Is(err, impl.ErrPathNotAllowed) {
		t.Fatalf("outside path error = %v, want ErrPathNotAllowed", err)
	}
	if err := g.AuthorizeWrite(grant.ID, "/data/app/../secret"); !errors.Is(err, impl.ErrPathNotAllowed) {
		t.Fatalf("traversal path error = %v, want ErrPathNotAllowed", err)
	}
	if err := g.AuthorizeWrite(grant.ID, ""); !errors.Is(err, impl.ErrPathNotAllowed) {
		t.Fatalf("empty path error = %v, want ErrPathNotAllowed", err)
	}
}

func TestAuthorizeWriteAfterExpiryRestores(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")
	grant := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+10)
	activateGrant(t, g, grant.ID)

	g.SetNow(flagNow + 10)
	if err := g.AuthorizeWrite(grant.ID, "/data/app"); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("write after deadline error = %v, want ErrGrantExpired", err)
	}
	flag := requireFlag(t, g, "tenant-a")
	if flag.State != impl.FlagReadOnly || flag.RestoreState != impl.RestoreRestored {
		t.Fatalf("flag after expiry = %+v, want readonly and restored", flag)
	}
	if stored := requireGrant(t, g, grant.ID); stored.State != impl.GrantRestored {
		t.Fatalf("grant after expiry = %q, want restored", stored.State)
	}
	if results := g.ExpireGrants(); len(results) != 0 {
		t.Fatalf("expiry sweep after restore returned %d results", len(results))
	}
}

func TestCompleteWriteRestoresReadOnly(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")
	grant := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+10)
	activateGrant(t, g, grant.ID)

	result, err := g.CompleteWrite(grant.ID)
	if err != nil {
		t.Fatalf("CompleteWrite failed: %v", err)
	}
	if result.State != impl.RestoreRestored || result.Attempts != 1 {
		t.Fatalf("restore result = %+v, want restored on first attempt", result)
	}
	flag := requireFlag(t, g, "tenant-a")
	if flag.State != impl.FlagReadOnly {
		t.Fatalf("flag state after write = %q, want readonly", flag.State)
	}
	if stored := requireGrant(t, g, grant.ID); stored.State != impl.GrantRestored {
		t.Fatalf("grant state after write = %q, want restored", stored.State)
	}
	if stored := requireGrant(t, g, grant.ID); stored.RestoredAt != flagNow {
		t.Fatalf("grant restored at %d, want %d", stored.RestoredAt, flagNow)
	}

	registerObject(t, g, "tenant-b")
	issued := issueGrant(t, g, "tenant-b", []string{"/data/app"}, flagNow+10)
	if _, err := g.CompleteWrite(issued.ID); !errors.Is(err, impl.ErrGrantState) {
		t.Fatalf("complete issued grant error = %v, want ErrGrantState", err)
	}
}

func TestRestoreFaultRestrictsObject(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")
	if err := g.FaultNextRestore("tenant-a"); err != nil {
		t.Fatalf("FaultNextRestore failed: %v", err)
	}
	grant := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+10)
	activateGrant(t, g, grant.ID)

	result, err := g.CompleteWrite(grant.ID)
	if !errors.Is(err, impl.ErrRestoreFailed) {
		t.Fatalf("failed restore error = %v, want ErrRestoreFailed", err)
	}
	if result.State != impl.RestoreFailed || result.Attempts != 1 {
		t.Fatalf("failed restore result = %+v, want failed on first attempt", result)
	}
	flag := requireFlag(t, g, "tenant-a")
	if flag.State != impl.FlagRestricted || flag.RestoreState != impl.RestoreFailed {
		t.Fatalf("flag after failed restore = %+v, want restricted", flag)
	}
	if _, err := g.IssueGrant("tenant-a", []string{"/data/app"}, flagNow+20); !errors.Is(err, impl.ErrFlagRestricted) {
		t.Fatalf("grant on restricted object error = %v, want ErrFlagRestricted", err)
	}
}

func TestRecoverRestrictedObject(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")
	if err := g.FaultNextRestore("tenant-a"); err != nil {
		t.Fatalf("FaultNextRestore failed: %v", err)
	}
	grant := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+10)
	activateGrant(t, g, grant.ID)
	if _, err := g.CompleteWrite(grant.ID); !errors.Is(err, impl.ErrRestoreFailed) {
		t.Fatalf("failed restore error = %v, want ErrRestoreFailed", err)
	}

	recovered, err := g.RecoverObject("tenant-a")
	if err != nil {
		t.Fatalf("RecoverObject failed: %v", err)
	}
	if recovered.State != impl.FlagReadOnly {
		t.Fatalf("recovered flag state = %q, want readonly", recovered.State)
	}
	if _, err := g.IssueGrant("tenant-a", []string{"/data/app"}, flagNow+30); err != nil {
		t.Fatalf("issue after recover failed: %v", err)
	}
	if _, err := g.RecoverObject("tenant-a"); !errors.Is(err, impl.ErrGrantState) {
		t.Fatalf("recover of readonly object error = %v, want ErrGrantState", err)
	}
}

func TestOneLiveGrantPerObject(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")
	first := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+10)
	if _, err := g.IssueGrant("tenant-a", []string{"/data/app"}, flagNow+20); !errors.Is(err, impl.ErrGrantActive) {
		t.Fatalf("second issued grant error = %v, want ErrGrantActive", err)
	}
	activateGrant(t, g, first.ID)
	if _, err := g.CompleteWrite(first.ID); err != nil {
		t.Fatalf("CompleteWrite failed: %v", err)
	}
	second := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+20)
	if second.State != impl.GrantIssued {
		t.Fatalf("second grant state = %q, want issued", second.State)
	}
}

func TestExpireGrantsSweepOrder(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")
	registerObject(t, g, "tenant-b")
	registerObject(t, g, "tenant-c")
	first := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+5)
	activateGrant(t, g, first.ID)
	second := issueGrant(t, g, "tenant-b", []string{"/data/app"}, flagNow+9)
	activateGrant(t, g, second.ID)
	issuedOnly := issueGrant(t, g, "tenant-c", []string{"/data/app"}, flagNow+5)

	g.SetNow(flagNow + 6)
	results := g.ExpireGrants()
	if len(results) != 1 || results[0].GrantID != first.ID || results[0].State != impl.RestoreRestored {
		t.Fatalf("first sweep results = %+v, want only %s restored", results, first.ID)
	}
	if flag := requireFlag(t, g, "tenant-b"); flag.State != impl.FlagWritable {
		t.Fatalf("tenant-b state after early sweep = %q, want writable", flag.State)
	}
	if stored := requireGrant(t, g, issuedOnly.ID); stored.State != impl.GrantExpired {
		t.Fatalf("inactive grant after expiry = %q, want expired", stored.State)
	}
	if results := g.ExpireGrants(); len(results) != 0 {
		t.Fatalf("second sweep returned %d results, want 0", len(results))
	}

	g.SetNow(flagNow + 9)
	results = g.ExpireGrants()
	if len(results) != 1 || results[0].GrantID != second.ID {
		t.Fatalf("deadline sweep results = %+v, want only %s", results, second.ID)
	}
}

func TestGrantLimit(t *testing.T) {
	g := newFlagGuardWith(impl.FlagConfig{
		MaxObjects:       4,
		MaxActiveGrants:  2,
		MaxPathsPerGrant: 2,
		MaxGrantTicks:    100,
	})
	registerObject(t, g, "tenant-a")
	registerObject(t, g, "tenant-b")
	registerObject(t, g, "tenant-c")
	issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+10)
	issueGrant(t, g, "tenant-b", []string{"/data/app"}, flagNow+10)
	if _, err := g.IssueGrant("tenant-c", []string{"/data/app"}, flagNow+10); !errors.Is(err, impl.ErrGrantLimit) {
		t.Fatalf("third live grant error = %v, want ErrGrantLimit", err)
	}
}

func TestGrantHistoryOrdered(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")
	first := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+10)
	activateGrant(t, g, first.ID)
	if _, err := g.CompleteWrite(first.ID); err != nil {
		t.Fatalf("CompleteWrite failed: %v", err)
	}
	second := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+20)
	activateGrant(t, g, second.ID)

	history := g.GrantHistory("tenant-a")
	if len(history) != 2 {
		t.Fatalf("grant history = %d entries, want 2", len(history))
	}
	if history[0].ID != first.ID || history[1].ID != second.ID {
		t.Fatalf("grant history order = [%s %s]", history[0].ID, history[1].ID)
	}
	if history[0].State != impl.GrantRestored {
		t.Fatalf("first grant state = %q, want restored", history[0].State)
	}
	if history[1].State != impl.GrantActive {
		t.Fatalf("second grant state = %q, want active", history[1].State)
	}
	if other := g.GrantHistory("tenant-missing"); len(other) != 0 {
		t.Fatalf("unknown object history = %d entries, want 0", len(other))
	}
}

func TestSnapshotRestoreCompletesWritable(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")
	grant := issueGrant(t, g, "tenant-a", []string{"/data/app"}, flagNow+10)
	activateGrant(t, g, grant.ID)

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("Snapshot returned no bytes")
	}

	restored := newFlagGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	flag := requireFlag(t, restored, "tenant-a")
	if flag.State != impl.FlagReadOnly || flag.RestoreState != impl.RestoreRestored {
		t.Fatalf("restored flag = %+v, want readonly and restored", flag)
	}
	if stored := requireGrant(t, restored, grant.ID); stored.State != impl.GrantRestored {
		t.Fatalf("restored grant = %q, want restored", stored.State)
	}
	if _, err := restored.IssueGrant("tenant-a", []string{"/data/app"}, flagNow+20); err != nil {
		t.Fatalf("issue after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
}

func TestConcurrentIssueGrantSingleWinner(t *testing.T) {
	g := newFlagGuard()
	registerObject(t, g, "tenant-a")

	var wg sync.WaitGroup
	results := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, results[index] = g.IssueGrant("tenant-a", []string{"/data/app"}, flagNow+10)
		}(i)
	}
	wg.Wait()

	success := 0
	conflicts := 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrGrantActive):
			conflicts++
		default:
			t.Fatalf("unexpected grant error: %v", err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("grant outcomes success=%d conflict=%d, want 1/1", success, conflicts)
	}
	if history := g.GrantHistory("tenant-a"); len(history) != 1 {
		t.Fatalf("grant history after concurrency = %d entries, want 1", len(history))
	}
}
