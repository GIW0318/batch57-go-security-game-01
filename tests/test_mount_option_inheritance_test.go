package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-15"
)

func newMounts(t *testing.T, maxMounts, maxDepth int) *impl.MountOptionInheritance {
	t.Helper()
	return impl.NewMountOptionInheritance(impl.InheritanceConfig{
		MaxMounts: maxMounts,
		MaxDepth:  maxDepth,
	})
}

func createMount(t *testing.T, m *impl.MountOptionInheritance, mountID, parentID string, declared impl.MountFlags) impl.MountPoint {
	t.Helper()
	mount, err := m.CreateMount(mountID, parentID, declared)
	if err != nil {
		t.Fatalf("CreateMount(%q, %q, %v) failed: %v", mountID, parentID, declared, err)
	}
	return mount
}

func effective(t *testing.T, m *impl.MountOptionInheritance, mountID string) impl.MountFlags {
	t.Helper()
	flags, ok := m.EffectiveOptions(mountID)
	if !ok {
		t.Fatalf("EffectiveOptions(%q) not found", mountID)
	}
	return flags
}

func issueCredential(t *testing.T, m *impl.MountOptionInheritance, mountID string, relax impl.MountFlags) impl.Credential {
	t.Helper()
	cred, err := m.IssueCredential(mountID, relax)
	if err != nil {
		t.Fatalf("IssueCredential(%q, %v) failed: %v", mountID, relax, err)
	}
	return cred
}

func TestCreateMountValidation(t *testing.T) {
	m := newMounts(t, 8, 4)
	if _, err := m.CreateMount("  ", "", 0); !errors.Is(err, impl.ErrInvalidMount) {
		t.Fatalf("blank mount error = %v, want ErrInvalidMount", err)
	}
	root := createMount(t, m, " root ", "", impl.FlagReadOnly)
	if root.MountID != "root" || root.ParentID != "" || root.Depth != 0 {
		t.Fatalf("root mount = %+v, want root at depth 0", root)
	}
	if root.Declared != impl.FlagReadOnly || root.Effective != impl.FlagReadOnly || root.Generation != 1 {
		t.Fatalf("root options = %+v, want read-only at generation 1", root)
	}
	if !root.Effective.Has(impl.FlagReadOnly) || root.Effective.Has(impl.FlagNoExec) {
		t.Fatalf("root effective flags = %v, want only read-only", root.Effective)
	}
	if _, err := m.CreateMount("root", "", 0); !errors.Is(err, impl.ErrMountExists) {
		t.Fatalf("duplicate mount error = %v, want ErrMountExists", err)
	}
	if _, err := m.CreateMount("orphan", "missing", 0); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrMountNotFound", err)
	}
	if _, err := m.CreateMount("bad-flags", "", impl.MountFlags(1<<7)); !errors.Is(err, impl.ErrInvalidMount) {
		t.Fatalf("invalid flags error = %v, want ErrInvalidMount", err)
	}

	capped := newMounts(t, 1, 4)
	createMount(t, capped, "only", "", 0)
	if _, err := capped.CreateMount("second", "", 0); !errors.Is(err, impl.ErrMountLimit) {
		t.Fatalf("mount over limit error = %v, want ErrMountLimit", err)
	}
}

func TestDepthLimit(t *testing.T) {
	m := newMounts(t, 8, 1)
	root := createMount(t, m, "root", "", 0)
	child := createMount(t, m, "child", "root", 0)
	if root.Depth != 0 || child.Depth != 1 {
		t.Fatalf("depths = %d and %d, want 0 and 1", root.Depth, child.Depth)
	}
	if _, err := m.CreateMount("grandchild", "child", 0); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("depth over limit error = %v, want ErrDepthLimit", err)
	}
	if _, ok := m.MountInfo("grandchild"); ok {
		t.Fatalf("rejected mount was stored")
	}
}

func TestInheritanceUnion(t *testing.T) {
	m := newMounts(t, 8, 4)
	createMount(t, m, "root", "", impl.FlagReadOnly)
	createMount(t, m, "child-a", "root", impl.FlagNoExec)
	createMount(t, m, "child-b", "root", 0)
	createMount(t, m, "grandchild", "child-a", impl.FlagNoSetUID)

	if got := effective(t, m, "root"); got != impl.FlagReadOnly {
		t.Fatalf("root effective = %v, want read-only", got)
	}
	wantChild := impl.FlagReadOnly | impl.FlagNoExec
	if got := effective(t, m, "child-a"); got != wantChild {
		t.Fatalf("child-a effective = %v, want %v", got, wantChild)
	}
	wantGrandchild := wantChild | impl.FlagNoSetUID
	if got := effective(t, m, "grandchild"); got != wantGrandchild {
		t.Fatalf("grandchild effective = %v, want %v", got, wantGrandchild)
	}
	if !effective(t, m, "grandchild").Has(impl.FlagReadOnly | impl.FlagNoSetUID) {
		t.Fatalf("grandchild does not have inherited flags")
	}
	if _, ok := m.EffectiveOptions("missing"); ok {
		t.Fatalf("missing mount reported effective options")
	}
	info, ok := m.MountInfo("child-a")
	if !ok || info.ParentID != "root" || info.Depth != 1 || info.Declared != impl.FlagNoExec {
		t.Fatalf("child-a info = %+v, %v; want parent root at depth 1", info, ok)
	}
	children := m.Children("root")
	if len(children) != 2 || children[0].MountID != "child-a" || children[1].MountID != "child-b" {
		t.Fatalf("root children = %+v, want child-a child-b", children)
	}
	if got := m.Children("grandchild"); len(got) != 0 {
		t.Fatalf("grandchild children = %+v, want none", got)
	}
}

func TestTightenAndNewChildInherits(t *testing.T) {
	m := newMounts(t, 8, 4)
	createMount(t, m, "root", "", 0)
	tightened, err := m.Tighten("root", impl.FlagReadOnly)
	if err != nil {
		t.Fatalf("Tighten failed: %v", err)
	}
	if tightened.Generation != 2 || tightened.Effective != impl.FlagReadOnly {
		t.Fatalf("tightened root = %+v, want generation 2 read-only", tightened)
	}
	child := createMount(t, m, "child", "root", impl.FlagNoExec)
	want := impl.FlagReadOnly | impl.FlagNoExec
	if child.Effective != want {
		t.Fatalf("new child = %+v, want effective %v", child, want)
	}
	if got := effective(t, m, "child"); got != want {
		t.Fatalf("new child effective = %v, want %v", got, want)
	}
}

func TestExistingChildKeepsEffective(t *testing.T) {
	m := newMounts(t, 8, 4)
	createMount(t, m, "root", "", 0)
	createMount(t, m, "child-a", "root", impl.FlagNoExec)
	if _, err := m.Tighten("root", impl.FlagReadOnly); err != nil {
		t.Fatalf("Tighten failed: %v", err)
	}
	if got := effective(t, m, "child-a"); got != impl.FlagNoExec {
		t.Fatalf("existing child effective = %v, want unchanged noexec", got)
	}
	if got := effective(t, m, "root"); got != impl.FlagReadOnly {
		t.Fatalf("root effective = %v, want read-only", got)
	}
	childB := createMount(t, m, "child-b", "root", 0)
	if childB.Effective != impl.FlagReadOnly {
		t.Fatalf("new child-b = %+v, want inherited read-only", childB)
	}
	if _, err := m.Tighten("root", impl.FlagNoExec); err != nil {
		t.Fatalf("second Tighten failed: %v", err)
	}
	if got := effective(t, m, "child-a"); got != impl.FlagNoExec {
		t.Fatalf("child-a after second tighten = %v, want unchanged noexec", got)
	}
	if got := effective(t, m, "root"); got != impl.FlagReadOnly|impl.FlagNoExec {
		t.Fatalf("root after second tighten = %v, want read-only noexec", got)
	}
}

func TestTightenIdempotent(t *testing.T) {
	m := newMounts(t, 8, 4)
	createMount(t, m, "root", "", impl.FlagReadOnly)
	before := len(m.AuditEvents())
	again, err := m.Tighten("root", impl.FlagReadOnly)
	if err != nil {
		t.Fatalf("idempotent Tighten failed: %v", err)
	}
	if again.Generation != 1 || len(m.AuditEvents()) != before {
		t.Fatalf("idempotent tighten = %+v with %d events, want generation 1 and %d events", again, len(m.AuditEvents()), before)
	}
	changed, err := m.Tighten("root", impl.FlagNoExec)
	if err != nil || changed.Generation != 2 {
		t.Fatalf("second Tighten = %+v, %v; want generation 2", changed, err)
	}
	if _, err := m.Tighten("root", 0); !errors.Is(err, impl.ErrNoFlags) {
		t.Fatalf("zero flags error = %v, want ErrNoFlags", err)
	}
	if _, err := m.Tighten("missing", impl.FlagReadOnly); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("missing mount tighten error = %v, want ErrMountNotFound", err)
	}
	if _, err := m.Tighten("root", impl.MountFlags(1<<7)); !errors.Is(err, impl.ErrInvalidMount) {
		t.Fatalf("invalid tighten flags error = %v, want ErrInvalidMount", err)
	}
}

func TestIssueCredentialValidation(t *testing.T) {
	m := newMounts(t, 8, 4)
	if _, err := m.IssueCredential("missing", impl.FlagReadOnly); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("missing mount credential error = %v, want ErrMountNotFound", err)
	}
	createMount(t, m, "root", "", impl.FlagReadOnly|impl.FlagNoExec)
	if _, err := m.IssueCredential("root", 0); !errors.Is(err, impl.ErrNoFlags) {
		t.Fatalf("zero relax error = %v, want ErrNoFlags", err)
	}
	if _, err := m.IssueCredential("root", impl.MountFlags(1<<7)); !errors.Is(err, impl.ErrInvalidMount) {
		t.Fatalf("invalid relax flags error = %v, want ErrInvalidMount", err)
	}
	cred := issueCredential(t, m, "root", impl.FlagReadOnly)
	if cred.CredentialID == "" || cred.MountID != "root" {
		t.Fatalf("credential = %+v, want identifier and root mount", cred)
	}
	if cred.Relax != impl.FlagReadOnly || cred.Generation != 1 || cred.Used || cred.Revoked {
		t.Fatalf("credential state = %+v, want unused read-only at generation 1", cred)
	}
}

func TestRemountRelaxesOwnFlag(t *testing.T) {
	m := newMounts(t, 8, 4)
	createMount(t, m, "root", "", impl.FlagReadOnly|impl.FlagNoExec)
	cred := issueCredential(t, m, "root", impl.FlagReadOnly)

	outcome, err := m.Remount(cred.CredentialID)
	if err != nil {
		t.Fatalf("Remount failed: %v", err)
	}
	if !outcome.Accepted || outcome.ReasonCode != "" {
		t.Fatalf("outcome = %+v, want accepted", outcome)
	}
	if outcome.Before != impl.FlagReadOnly|impl.FlagNoExec || outcome.After != impl.FlagNoExec {
		t.Fatalf("outcome flags = %+v, want read-only noexec before and noexec after", outcome)
	}
	if outcome.Relax != impl.FlagReadOnly || outcome.Generation != 2 {
		t.Fatalf("outcome relax or generation = %+v, want read-only at generation 2", outcome)
	}
	info, ok := m.MountInfo("root")
	if !ok || info.Declared != impl.FlagNoExec || info.Effective != impl.FlagNoExec || info.Generation != 2 {
		t.Fatalf("mount after remount = %+v, %v; want noexec at generation 2", info, ok)
	}
}

func TestRemountCredentialSingleUse(t *testing.T) {
	m := newMounts(t, 8, 4)
	createMount(t, m, "root", "", impl.FlagReadOnly|impl.FlagNoExec)
	cred := issueCredential(t, m, "root", impl.FlagReadOnly)
	if _, err := m.Remount(cred.CredentialID); err != nil {
		t.Fatalf("first Remount failed: %v", err)
	}
	if _, err := m.Remount(cred.CredentialID); !errors.Is(err, impl.ErrCredentialInvalid) {
		t.Fatalf("second Remount error = %v, want ErrCredentialInvalid", err)
	}
	if got := effective(t, m, "root"); got != impl.FlagNoExec {
		t.Fatalf("effective after second remount = %v, want noexec", got)
	}
}

func TestRemountStaleGeneration(t *testing.T) {
	m := newMounts(t, 8, 4)
	createMount(t, m, "root", "", impl.FlagReadOnly)
	cred := issueCredential(t, m, "root", impl.FlagReadOnly)
	if _, err := m.Tighten("root", impl.FlagNoExec); err != nil {
		t.Fatalf("Tighten failed: %v", err)
	}

	outcome, err := m.Remount(cred.CredentialID)
	if err != nil {
		t.Fatalf("stale Remount returned error: %v", err)
	}
	if outcome.Accepted || outcome.ReasonCode != impl.ReasonStaleGeneration {
		t.Fatalf("stale outcome = %+v, want stale_generation rejection", outcome)
	}
	want := impl.FlagReadOnly | impl.FlagNoExec
	if outcome.Before != want || outcome.After != want || outcome.Generation != 2 || outcome.Relax != 0 {
		t.Fatalf("stale outcome detail = %+v, want unchanged flags at generation 2", outcome)
	}
	if got := effective(t, m, "root"); got != want {
		t.Fatalf("effective after stale remount = %v, want %v", got, want)
	}
	if _, err := m.Remount(cred.CredentialID); !errors.Is(err, impl.ErrCredentialInvalid) {
		t.Fatalf("reuse of stale credential error = %v, want ErrCredentialInvalid", err)
	}
}

func TestRevokeCredential(t *testing.T) {
	m := newMounts(t, 8, 4)
	createMount(t, m, "root", "", impl.FlagReadOnly)
	cred := issueCredential(t, m, "root", impl.FlagReadOnly)
	if err := m.RevokeCredential(cred.CredentialID); err != nil {
		t.Fatalf("RevokeCredential failed: %v", err)
	}
	if _, err := m.Remount(cred.CredentialID); !errors.Is(err, impl.ErrCredentialInvalid) {
		t.Fatalf("revoked credential remount error = %v, want ErrCredentialInvalid", err)
	}
	if err := m.RevokeCredential("missing"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("revoke missing error = %v, want ErrCredentialNotFound", err)
	}
	if got := effective(t, m, "root"); got != impl.FlagReadOnly {
		t.Fatalf("effective after revoked remount = %v, want read-only", got)
	}
}

func TestConcurrentTightenAtomic(t *testing.T) {
	m := newMounts(t, 8, 4)
	createMount(t, m, "root", "", 0)

	const workers = 16
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		flag := impl.FlagReadOnly
		if i%2 == 1 {
			flag = impl.FlagNoExec
		}
		go func(f impl.MountFlags) {
			defer wg.Done()
			_, err := m.Tighten("root", f)
			errs <- err
		}(flag)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Tighten failed: %v", err)
		}
	}
	want := impl.FlagReadOnly | impl.FlagNoExec
	info, ok := m.MountInfo("root")
	if !ok || info.Effective != want {
		t.Fatalf("mount after concurrent tighten = %+v, %v; want %v", info, ok, want)
	}
	if info.Generation != 3 {
		t.Fatalf("generation after two distinct tightenings = %d, want 3", info.Generation)
	}
	if got := len(m.AuditEvents()); got != 3 {
		t.Fatalf("audit events = %d, want 3", got)
	}
}

func TestConcurrentRemountSingleWinner(t *testing.T) {
	m := newMounts(t, 8, 4)
	createMount(t, m, "root", "", impl.FlagReadOnly|impl.FlagNoExec)
	cred := issueCredential(t, m, "root", impl.FlagReadOnly)

	const workers = 8
	type result struct {
		outcome impl.RemountOutcome
		err     error
	}
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outcome, err := m.Remount(cred.CredentialID)
			results <- result{outcome: outcome, err: err}
		}()
	}
	wg.Wait()
	close(results)
	accepted := 0
	for res := range results {
		if res.err != nil {
			if !errors.Is(res.err, impl.ErrCredentialInvalid) {
				t.Fatalf("concurrent Remount error = %v, want ErrCredentialInvalid", res.err)
			}
			continue
		}
		if res.outcome.Accepted {
			accepted++
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted remounts = %d, want exactly 1", accepted)
	}
	if got := effective(t, m, "root"); got != impl.FlagNoExec {
		t.Fatalf("effective after concurrent remount = %v, want noexec", got)
	}
}

func TestAuditEventsOrderAndCopy(t *testing.T) {
	m := newMounts(t, 8, 4)
	createMount(t, m, "root", "", 0)
	createMount(t, m, "child", "root", 0)
	if _, err := m.Tighten("root", impl.FlagReadOnly); err != nil {
		t.Fatalf("Tighten failed: %v", err)
	}
	cred := issueCredential(t, m, "root", impl.FlagReadOnly)
	if _, err := m.Remount(cred.CredentialID); err != nil {
		t.Fatalf("Remount failed: %v", err)
	}

	events := m.AuditEvents()
	if len(events) != 5 {
		t.Fatalf("audit events = %d, want 5", len(events))
	}
	kinds := []string{
		impl.EventMountCreated,
		impl.EventMountCreated,
		impl.EventMountTightened,
		impl.EventCredentialIssued,
		impl.EventCredentialConsumed,
	}
	for i, event := range events {
		if event.Seq != int64(i+1) || event.Kind != kinds[i] {
			t.Fatalf("event %d = %+v, want seq %d kind %q", i, event, i+1, kinds[i])
		}
	}
	if events[2].Generation != 2 || !events[2].Flags.Has(impl.FlagReadOnly) {
		t.Fatalf("tighten event = %+v, want generation 2 read-only", events[2])
	}
	if events[3].CredentialID != cred.CredentialID || !events[4].Accepted {
		t.Fatalf("credential events = %+v and %+v, want issued id and accepted consumption", events[3], events[4])
	}
	events[0].Kind = "mutated"
	if got := m.AuditEvents()[0].Kind; got != impl.EventMountCreated {
		t.Fatalf("audit copy mutated to %q", got)
	}
}

func TestSnapshotRestore(t *testing.T) {
	m := newMounts(t, 8, 4)
	createMount(t, m, "root", "", impl.FlagReadOnly)
	createMount(t, m, "child", "root", 0)
	if _, err := m.Tighten("root", impl.FlagNoExec); err != nil {
		t.Fatalf("Tighten failed: %v", err)
	}
	cred := issueCredential(t, m, "root", impl.FlagNoExec)
	if _, err := m.Remount(cred.CredentialID); err != nil {
		t.Fatalf("Remount failed: %v", err)
	}

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMounts(t, 8, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := effective(t, restored, "root"); got != impl.FlagReadOnly {
		t.Fatalf("restored root effective = %v, want read-only", got)
	}
	if got := effective(t, restored, "child"); got != impl.FlagReadOnly {
		t.Fatalf("restored child effective = %v, want read-only snapshot", got)
	}
	info, ok := restored.MountInfo("root")
	if !ok || info.Generation != 3 {
		t.Fatalf("restored root = %+v, %v; want generation 3", info, ok)
	}
	if got := len(restored.AuditEvents()); got != 5 {
		t.Fatalf("restored audit events = %d, want 5", got)
	}
	if _, err := restored.Remount(cred.CredentialID); !errors.Is(err, impl.ErrCredentialInvalid) {
		t.Fatalf("restored used credential error = %v, want ErrCredentialInvalid", err)
	}

	fresh := issueCredential(t, restored, "root", impl.FlagReadOnly)
	outcome, err := restored.Remount(fresh.CredentialID)
	if err != nil || !outcome.Accepted {
		t.Fatalf("remount after restore = %+v, %v; want accepted", outcome, err)
	}
	if got := effective(t, restored, "root"); got != 0 {
		t.Fatalf("root effective after relaxed remount = %v, want none", got)
	}
	if got := restored.Children("root")[0].Effective; got != impl.FlagReadOnly {
		t.Fatalf("child effective after parent relax = %v, want snapshot read-only", got)
	}

	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if got := effective(t, restored, "root"); got != 0 {
		t.Fatalf("effective after bad restore = %v, want unchanged", got)
	}
}
