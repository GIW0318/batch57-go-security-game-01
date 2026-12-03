package task

import (
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-09"
)

func newGuard() *impl.PtraceScopeGuard {
	return impl.NewPtraceScopeGuard(impl.ScopeConfig{MaxProcesses: 12, MaxDepth: 4, MaxGrants: 8})
}

func mustProcess(t *testing.T, g *impl.PtraceScopeGuard, id, user, parent string) impl.ProcessState {
	t.Helper()
	process, err := g.RegisterProcess(id, user, parent)
	if err != nil {
		t.Fatalf("RegisterProcess(%q, %q, %q) returned %v", id, user, parent, err)
	}
	return process
}

func mustGrant(t *testing.T, g *impl.PtraceScopeGuard, grantID, granteeID, targetID string) impl.Grant {
	t.Helper()
	grant, err := g.GrantCrossChain(grantID, granteeID, targetID)
	if err != nil {
		t.Fatalf("GrantCrossChain(%q, %q, %q) returned %v", grantID, granteeID, targetID, err)
	}
	return grant
}

func TestRegisterProcessValidation(t *testing.T) {
	g := impl.NewPtraceScopeGuard(impl.ScopeConfig{MaxProcesses: 3, MaxDepth: 2, MaxGrants: 4})
	if _, err := g.RegisterProcess("", "alice", ""); err != impl.ErrInvalidProcess {
		t.Fatalf("empty process id: got %v, want ErrInvalidProcess", err)
	}
	if _, err := g.RegisterProcess("p1", "", ""); err != impl.ErrInvalidProcess {
		t.Fatalf("empty user id: got %v, want ErrInvalidProcess", err)
	}
	if _, err := g.RegisterProcess("p1", "alice", "ghost"); err != impl.ErrInvalidParent {
		t.Fatalf("unknown parent: got %v, want ErrInvalidParent", err)
	}
	first := mustProcess(t, g, "p1", "alice", "")
	if first.Depth != 0 || first.State != impl.ProcessUnattached {
		t.Fatalf("root process = %+v, want depth 0 unattached", first)
	}
	if _, err := g.RegisterProcess("p1", "bob", ""); err != impl.ErrProcessExists {
		t.Fatalf("duplicate process id: got %v, want ErrProcessExists", err)
	}
	mustProcess(t, g, "p2", "alice", "p1")
	mustProcess(t, g, "p3", "alice", "p2")
	if _, err := g.RegisterProcess("p4", "alice", ""); err != impl.ErrProcessLimit {
		t.Fatalf("process limit: got %v, want ErrProcessLimit", err)
	}

	deep := impl.NewPtraceScopeGuard(impl.ScopeConfig{MaxProcesses: 10, MaxDepth: 2, MaxGrants: 4})
	mustProcess(t, deep, "r", "alice", "")
	mustProcess(t, deep, "c1", "alice", "r")
	mustProcess(t, deep, "c2", "alice", "c1")
	if _, err := deep.RegisterProcess("c3", "alice", "c2"); err != impl.ErrDepthLimit {
		t.Fatalf("depth beyond limit: got %v, want ErrDepthLimit", err)
	}
}

func TestDescendantsOrder(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "root", "alice", "")
	mustProcess(t, g, "b", "alice", "root")
	mustProcess(t, g, "a", "alice", "root")
	mustProcess(t, g, "d", "alice", "b")
	mustProcess(t, g, "c", "alice", "a")

	got, err := g.Descendants("root")
	if err != nil {
		t.Fatalf("Descendants(root) returned %v", err)
	}
	want := []string{"a", "b", "c", "d"}
	if len(got) != len(want) {
		t.Fatalf("Descendants(root) = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Descendants(root)[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	sub, err := g.Descendants("a")
	if err != nil {
		t.Fatalf("Descendants(a) returned %v", err)
	}
	if len(sub) != 1 || sub[0] != "c" {
		t.Fatalf("Descendants(a) = %v, want [c]", sub)
	}
	if _, err := g.Descendants("missing"); err != impl.ErrProcessNotFound {
		t.Fatalf("Descendants(missing) error = %v, want ErrProcessNotFound", err)
	}
}

func TestAttachDescendantAllowed(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "r", "alice", "")
	mustProcess(t, g, "a", "alice", "r")
	mustProcess(t, g, "b", "alice", "a")

	res, err := g.AttachProcess("r", "a", "")
	if err != nil {
		t.Fatalf("AttachProcess(r, a) returned %v", err)
	}
	if !res.Allowed || res.Path != impl.PathDescendant || res.Code != impl.CodeDescendant || res.GrantID != "" {
		t.Fatalf("AttachProcess(r, a) = %+v, want descendant allow without grant", res)
	}
	deeper, err := g.AttachProcess("r", "b", "")
	if err != nil || !deeper.Allowed {
		t.Fatalf("AttachProcess(r, b) = %+v, %v, want allowed", deeper, err)
	}
	if _, err := g.AttachProcess("b", "r", ""); err != impl.ErrScopeDenied {
		t.Fatalf("AttachProcess(b, r) error = %v, want ErrScopeDenied", err)
	}
	if stats := g.Stats(); stats.AllowedAttaches != 2 {
		t.Fatalf("AllowedAttaches = %d, want 2", stats.AllowedAttaches)
	}
}

func TestAttachCrossChainDeniedWithoutGrant(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "r", "alice", "")
	mustProcess(t, g, "s", "alice", "")
	mustProcess(t, g, "t", "alice", "s")

	res, err := g.AttachProcess("r", "t", "")
	if err != impl.ErrScopeDenied {
		t.Fatalf("cross chain attach error = %v, want ErrScopeDenied", err)
	}
	if res.Allowed || res.Code != impl.CodeCrossChain {
		t.Fatalf("cross chain attach result = %+v, want denied cross_chain", res)
	}
	target, ok := g.ProcessStateOf("t")
	if !ok || target.State != impl.ProcessUnattached || target.AttachedBy != "" {
		t.Fatalf("target after denial = %+v, want unattached", target)
	}
	decision, err := g.Explain("r", "t", "")
	if err != nil {
		t.Fatalf("Explain(r, t) returned %v", err)
	}
	if decision.Allowed || decision.Code != impl.CodeCrossChain {
		t.Fatalf("Explain(r, t) = %+v, want denied cross_chain", decision)
	}
	if stats := g.Stats(); stats.DeniedAttaches != 1 || stats.AllowedAttaches != 0 {
		t.Fatalf("stats after denial = %+v, want one denial", stats)
	}
}

func TestAttachCrossChainWithGrant(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "r", "alice", "")
	mustProcess(t, g, "s", "alice", "")

	grant := mustGrant(t, g, "g1", "r", "s")
	if grant.State != impl.GrantIssuedState || grant.GranteeID != "r" || grant.TargetID != "s" {
		t.Fatalf("issued grant = %+v, want issued for r -> s", grant)
	}
	res, err := g.AttachProcess("r", "s", "g1")
	if err != nil {
		t.Fatalf("AttachProcess(r, s, g1) returned %v", err)
	}
	if !res.Allowed || res.Path != impl.PathGrant || res.GrantID != "g1" || res.Code != impl.CodeCrossChainGrant {
		t.Fatalf("AttachProcess(r, s, g1) = %+v, want grant allow", res)
	}
	after, ok := g.GrantStateOf("g1")
	if !ok || after.State != impl.GrantConsumedState {
		t.Fatalf("grant after attach = %+v, want consumed", after)
	}
	target, ok := g.ProcessStateOf("s")
	if !ok || target.State != impl.ProcessAttached || target.AttachedBy != "r" {
		t.Fatalf("target after attach = %+v, want attached by r", target)
	}
	stats := g.Stats()
	if stats.ConsumedGrants != 1 || stats.AllowedAttaches != 1 {
		t.Fatalf("stats after grant attach = %+v, want one consumed and one allowed", stats)
	}
}

func TestGrantGranteeMismatch(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "p1", "alice", "")
	mustProcess(t, g, "p2", "alice", "")
	mustProcess(t, g, "q", "bob", "")
	mustGrant(t, g, "g1", "q", "p2")

	res, err := g.AttachProcess("p1", "p2", "g1")
	if err != impl.ErrGrantMismatch {
		t.Fatalf("attach with foreign grant error = %v, want ErrGrantMismatch", err)
	}
	if res.Allowed || res.Code != impl.CodeGrantMismatch {
		t.Fatalf("attach with foreign grant = %+v, want mismatch", res)
	}
	grant, ok := g.GrantStateOf("g1")
	if !ok || grant.State != impl.GrantIssuedState {
		t.Fatalf("grant after mismatch = %+v, want still issued", grant)
	}
	target, ok := g.ProcessStateOf("p2")
	if !ok || target.State != impl.ProcessUnattached {
		t.Fatalf("target after mismatch = %+v, want unattached", target)
	}
}

func TestGrantTargetMismatch(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "p1", "alice", "")
	mustProcess(t, g, "t1", "alice", "")
	mustProcess(t, g, "t2", "alice", "")
	mustGrant(t, g, "g1", "p1", "t1")

	if _, err := g.AttachProcess("p1", "t2", "g1"); err != impl.ErrGrantMismatch {
		t.Fatalf("attach with grant for other target error = %v, want ErrGrantMismatch", err)
	}
	if _, ok := g.GrantStateOf("g1"); !ok {
		t.Fatalf("grant g1 disappeared")
	}
	res, err := g.AttachProcess("p1", "t1", "g1")
	if err != nil || !res.Allowed {
		t.Fatalf("attach with bound target = %+v, %v, want allowed", res, err)
	}
}

func TestGrantConsumedOnce(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "p1", "alice", "")
	mustProcess(t, g, "t1", "alice", "")
	mustGrant(t, g, "g1", "p1", "t1")

	if _, err := g.AttachProcess("p1", "t1", "g1"); err != nil {
		t.Fatalf("first attach returned %v", err)
	}
	if _, err := g.DetachProcess("t1"); err != nil {
		t.Fatalf("DetachProcess(t1) returned %v", err)
	}
	if _, err := g.AttachProcess("p1", "t1", "g1"); err != impl.ErrGrantConsumed {
		t.Fatalf("second attach with consumed grant error = %v, want ErrGrantConsumed", err)
	}
	target, ok := g.ProcessStateOf("t1")
	if !ok || target.State != impl.ProcessUnattached {
		t.Fatalf("target after rejected attach = %+v, want unattached", target)
	}
	if stats := g.Stats(); stats.DeniedAttaches != 1 {
		t.Fatalf("DeniedAttaches = %d, want 1", stats.DeniedAttaches)
	}
}

func TestAttachIdempotentSameRequester(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "p1", "alice", "")
	mustProcess(t, g, "t1", "alice", "")
	mustGrant(t, g, "g1", "p1", "t1")

	first, err := g.AttachProcess("p1", "t1", "g1")
	if err != nil || !first.Allowed {
		t.Fatalf("first attach = %+v, %v, want allowed", first, err)
	}
	second, err := g.AttachProcess("p1", "t1", "g1")
	if err != nil {
		t.Fatalf("second attach returned %v, want idempotent success", err)
	}
	if !second.Allowed || second.Path != first.Path || second.GrantID != first.GrantID || second.Code != first.Code {
		t.Fatalf("second attach = %+v, want same result as %+v", second, first)
	}
	stats := g.Stats()
	if stats.AllowedAttaches != 1 || stats.ConsumedGrants != 1 {
		t.Fatalf("stats after repeat = %+v, want one allowed and one consumed", stats)
	}
}

func TestUserMismatchDenied(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "r", "alice", "")
	mustProcess(t, g, "foreign", "bob", "r")

	if _, err := g.AttachProcess("r", "foreign", ""); err != impl.ErrUserMismatch {
		t.Fatalf("attach across users error = %v, want ErrUserMismatch", err)
	}
	mustGrant(t, g, "g1", "r", "foreign")
	if _, err := g.AttachProcess("r", "foreign", "g1"); err != impl.ErrUserMismatch {
		t.Fatalf("attach across users with grant error = %v, want ErrUserMismatch", err)
	}
	target, ok := g.ProcessStateOf("foreign")
	if !ok || target.State != impl.ProcessUnattached {
		t.Fatalf("target after user mismatch = %+v, want unattached", target)
	}
}

func TestDetachRules(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "r", "alice", "")
	mustProcess(t, g, "a", "alice", "r")
	mustProcess(t, g, "b", "alice", "r")

	if _, err := g.AttachProcess("r", "a", ""); err != nil {
		t.Fatalf("AttachProcess(r, a) returned %v", err)
	}
	released, err := g.DetachProcess("a")
	if err != nil {
		t.Fatalf("DetachProcess(a) returned %v", err)
	}
	if released.State != impl.ProcessUnattached || released.AttachedBy != "" {
		t.Fatalf("released process = %+v, want unattached with empty AttachedBy", released)
	}
	if _, err := g.DetachProcess("a"); err != impl.ErrNotAttached {
		t.Fatalf("second detach error = %v, want ErrNotAttached", err)
	}
	if _, err := g.DetachProcess("b"); err != impl.ErrNotAttached {
		t.Fatalf("detach never attached error = %v, want ErrNotAttached", err)
	}
}

func TestExplainIsReadOnly(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "p1", "alice", "")
	mustProcess(t, g, "t1", "alice", "")
	mustGrant(t, g, "g1", "p1", "t1")

	decision, err := g.Explain("p1", "t1", "g1")
	if err != nil {
		t.Fatalf("Explain(p1, t1, g1) returned %v", err)
	}
	if !decision.Allowed || decision.Path != impl.PathGrant || decision.GrantID != "g1" {
		t.Fatalf("Explain(p1, t1, g1) = %+v, want grant allow", decision)
	}
	grant, ok := g.GrantStateOf("g1")
	if !ok || grant.State != impl.GrantIssuedState {
		t.Fatalf("grant after Explain = %+v, want still issued", grant)
	}
	if stats := g.Stats(); stats.ConsumedGrants != 0 || stats.AllowedAttaches != 0 {
		t.Fatalf("stats after Explain = %+v, want no change", stats)
	}
	if _, err := g.Explain("p1", "ghost", ""); err != impl.ErrProcessNotFound {
		t.Fatalf("Explain with unknown target error = %v, want ErrProcessNotFound", err)
	}
}

func TestConcurrentRegistrationSingleWinner(t *testing.T) {
	g := impl.NewPtraceScopeGuard(impl.ScopeConfig{MaxProcesses: 8, MaxDepth: 4, MaxGrants: 4})
	const workers = 8
	results := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := g.RegisterProcess("contended", fmt.Sprintf("user%d", index), "")
			results[index] = err
		}(i)
	}
	wg.Wait()

	succeeded := 0
	rejected := 0
	for _, err := range results {
		switch err {
		case nil:
			succeeded++
		case impl.ErrProcessExists:
			rejected++
		default:
			t.Fatalf("unexpected concurrent registration error %v", err)
		}
	}
	if succeeded != 1 || rejected != workers-1 {
		t.Fatalf("concurrent registration = %d winners, %d duplicates, want 1 and %d", succeeded, rejected, workers-1)
	}
}

func TestSnapshotRestoreKeepsConsumedGrants(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "p1", "alice", "")
	mustProcess(t, g, "t1", "alice", "")
	mustGrant(t, g, "g1", "p1", "t1")
	if _, err := g.AttachProcess("p1", "t1", "g1"); err != nil {
		t.Fatalf("AttachProcess(p1, t1, g1) returned %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot returned %v", err)
	}

	restored := impl.NewPtraceScopeGuard(impl.ScopeConfig{MaxProcesses: 12, MaxDepth: 4, MaxGrants: 8})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore returned %v", err)
	}
	target, ok := restored.ProcessStateOf("t1")
	if !ok || target.State != impl.ProcessAttached || target.AttachedBy != "p1" {
		t.Fatalf("restored target = %+v, want attached by p1", target)
	}
	grant, ok := restored.GrantStateOf("g1")
	if !ok || grant.State != impl.GrantConsumedState {
		t.Fatalf("restored grant = %+v, want consumed", grant)
	}
	if _, err := restored.DetachProcess("t1"); err != nil {
		t.Fatalf("restored DetachProcess(t1) returned %v", err)
	}
	if _, err := restored.AttachProcess("p1", "t1", "g1"); err != impl.ErrGrantConsumed {
		t.Fatalf("attach after restore with old grant error = %v, want ErrGrantConsumed", err)
	}
}

func TestBadSnapshotRejected(t *testing.T) {
	g := newGuard()
	mustProcess(t, g, "p1", "alice", "")

	if err := g.Restore([]byte("not a snapshot")); err != impl.ErrBadSnapshot {
		t.Fatalf("Restore(garbage) error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := g.ProcessStateOf("p1"); !ok {
		t.Fatalf("existing process lost after rejected restore")
	}
	if _, err := g.RegisterProcess("p2", "alice", "p1"); err != nil {
		t.Fatalf("RegisterProcess after rejected restore returned %v", err)
	}
}
