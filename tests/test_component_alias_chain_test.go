package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-14"
)

func newChain(maxAliases, maxChainLen, maxTenants int) *impl.ComponentAliasChain {
	return impl.NewComponentAliasChain(impl.AliasConfig{
		MaxAliases:  maxAliases,
		MaxChainLen: maxChainLen,
		MaxTenants:  maxTenants,
	})
}

func mustIdentity(t *testing.T, c *impl.ComponentAliasChain, tenant, name string) impl.Identity {
	t.Helper()
	identity, err := c.RegisterIdentity(tenant, name)
	if err != nil {
		t.Fatalf("RegisterIdentity(%q, %q) failed: %v", tenant, name, err)
	}
	return identity
}

func mustAlias(t *testing.T, c *impl.ComponentAliasChain, tenant, from, to string) impl.AliasEdge {
	t.Helper()
	edge, err := c.RegisterAlias(tenant, from, to)
	if err != nil {
		t.Fatalf("RegisterAlias(%q, %q, %q) failed: %v", tenant, from, to, err)
	}
	return edge
}

func mustResolve(t *testing.T, c *impl.ComponentAliasChain, tenant, name string) impl.ResolveResult {
	t.Helper()
	result, err := c.Resolve(tenant, name)
	if err != nil {
		t.Fatalf("Resolve(%q, %q) failed: %v", tenant, name, err)
	}
	return result
}

func TestRegisterIdentityValidation(t *testing.T) {
	c := newChain(4, 4, 2)
	if got := c.Config(); got.MaxAliases != 4 || got.MaxChainLen != 4 || got.MaxTenants != 2 {
		t.Fatalf("Config() = %+v, want 4/4/2", got)
	}
	if _, err := c.RegisterIdentity("", "comp-a"); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenant", err)
	}
	if _, err := c.RegisterIdentity("t", "  "); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("blank name error = %v, want ErrInvalidName", err)
	}
	identity := mustIdentity(t, c, "t", "comp-a")
	if identity.Tenant != "t" || identity.Name != "comp-a" || identity.Sequence == 0 {
		t.Fatalf("identity = %+v, want t/comp-a with sequence", identity)
	}
	if _, err := c.RegisterIdentity("t", "comp-a"); !errors.Is(err, impl.ErrIdentityExists) {
		t.Fatalf("duplicate identity error = %v, want ErrIdentityExists", err)
	}
	mustIdentity(t, c, "t2", "comp-b")
	if _, err := c.RegisterIdentity("t3", "comp-c"); !errors.Is(err, impl.ErrTenantLimit) {
		t.Fatalf("third tenant error = %v, want ErrTenantLimit", err)
	}
}

func TestRegisterAliasValidation(t *testing.T) {
	c := newChain(1, 4, 2)
	if _, err := c.RegisterAlias("", "a", "b"); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenant", err)
	}
	if _, err := c.RegisterAlias("t", "", "b"); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("blank source error = %v, want ErrInvalidName", err)
	}
	if _, err := c.RegisterAlias("t", "a", "  "); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("blank target error = %v, want ErrInvalidName", err)
	}
	edge := mustAlias(t, c, "t", "old-a", "comp-a")
	if edge.Tenant != "t" || edge.From != "old-a" || edge.To != "comp-a" || edge.Sequence == 0 {
		t.Fatalf("alias edge = %+v, want t old-a->comp-a with sequence", edge)
	}
	if _, err := c.RegisterAlias("t", "old-b", "comp-b"); !errors.Is(err, impl.ErrAliasLimit) {
		t.Fatalf("second alias error = %v, want ErrAliasLimit", err)
	}
}

func TestResolveDirectAlias(t *testing.T) {
	c := newChain(4, 4, 2)
	mustIdentity(t, c, "t", "comp-b")
	mustAlias(t, c, "t", "old-b", "comp-b")
	result := mustResolve(t, c, "t", "old-b")
	if !result.OK || result.Current != "comp-b" {
		t.Fatalf("resolve old-b = %+v, want current comp-b", result)
	}
	wantPath := []string{"old-b", "comp-b"}
	if !reflect.DeepEqual(result.Path, wantPath) {
		t.Fatalf("path = %v, want %v", result.Path, wantPath)
	}
	if got := c.AliasCount("t"); got != 1 {
		t.Fatalf("AliasCount(t) = %d, want 1", got)
	}
}

func TestResolveMultiHopChain(t *testing.T) {
	c := newChain(4, 6, 2)
	mustIdentity(t, c, "t", "comp-c")
	mustAlias(t, c, "t", "old-a", "old-b")
	mustAlias(t, c, "t", "old-b", "comp-c")
	result := mustResolve(t, c, "t", "old-a")
	if !result.OK || result.Current != "comp-c" {
		t.Fatalf("resolve old-a = %+v, want current comp-c", result)
	}
	wantPath := []string{"old-a", "old-b", "comp-c"}
	if !reflect.DeepEqual(result.Path, wantPath) {
		t.Fatalf("path = %v, want %v", result.Path, wantPath)
	}
}

func TestResolveBrokenChainKeepsPath(t *testing.T) {
	c := newChain(4, 6, 2)
	mustAlias(t, c, "t", "old-a", "old-b")
	mustAlias(t, c, "t", "old-b", "old-c")
	result, err := c.Resolve("t", "old-a")
	if !errors.Is(err, impl.ErrBrokenChain) {
		t.Fatalf("broken chain error = %v, want ErrBrokenChain", err)
	}
	if result.OK || result.Current != "" || result.Reason != impl.ReasonBrokenChain {
		t.Fatalf("broken result = %+v, want not ok with %q", result, impl.ReasonBrokenChain)
	}
	wantPath := []string{"old-a", "old-b", "old-c"}
	if !reflect.DeepEqual(result.Path, wantPath) {
		t.Fatalf("broken path = %v, want %v", result.Path, wantPath)
	}
}

func TestResolveUnknownNameBecomesPending(t *testing.T) {
	c := newChain(4, 6, 2)
	result, err := c.Resolve("t", "ghost")
	if !errors.Is(err, impl.ErrUnknownName) {
		t.Fatalf("unknown name error = %v, want ErrUnknownName", err)
	}
	if result.OK || result.Reason != impl.ReasonUnknownName {
		t.Fatalf("unknown result = %+v, want reason %q", result, impl.ReasonUnknownName)
	}
	pending := c.PendingNames("t")
	if len(pending) != 1 || pending[0].Name != "ghost" || pending[0].Attempts != 1 {
		t.Fatalf("pending = %+v, want ghost with one attempt", pending)
	}
	if pending[0].FirstSeq == 0 {
		t.Fatalf("pending first sequence = 0, want a recorded sequence")
	}
	if _, err := c.Resolve("t", "ghost"); !errors.Is(err, impl.ErrUnknownName) {
		t.Fatalf("second unknown error = %v, want ErrUnknownName", err)
	}
	if pending := c.PendingNames("t"); len(pending) != 1 || pending[0].Attempts != 2 {
		t.Fatalf("pending after repeat = %+v, want two attempts", pending)
	}
}

func TestResolveDeclaredIdentityWithoutAlias(t *testing.T) {
	c := newChain(4, 6, 2)
	mustIdentity(t, c, "t", "solo")
	result := mustResolve(t, c, "t", "solo")
	if !result.OK || result.Current != "solo" {
		t.Fatalf("resolve solo = %+v, want current solo", result)
	}
	if !reflect.DeepEqual(result.Path, []string{"solo"}) {
		t.Fatalf("path = %v, want [solo]", result.Path)
	}
	path := c.ChainPath("t", "solo")
	if !reflect.DeepEqual(path, []string{"solo"}) {
		t.Fatalf("ChainPath(solo) = %v, want [solo]", path)
	}
	if path := c.ChainPath("t", "missing"); path != nil {
		t.Fatalf("ChainPath(missing) = %v, want nil", path)
	}
}

func TestRegisterAliasRejectsCycle(t *testing.T) {
	c := newChain(8, 6, 2)
	mustAlias(t, c, "t", "comp-a", "comp-b")
	mustAlias(t, c, "t", "comp-b", "comp-c")
	if _, err := c.RegisterAlias("t", "comp-c", "comp-a"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("cycle registration error = %v, want ErrCycle", err)
	}
	if got := c.AliasCount("t"); got != 2 {
		t.Fatalf("AliasCount(t) = %d, want 2 after cycle rejection", got)
	}
	result, err := c.Resolve("t", "comp-a")
	if !errors.Is(err, impl.ErrBrokenChain) {
		t.Fatalf("resolve after cycle rejection error = %v, want ErrBrokenChain", err)
	}
	if !reflect.DeepEqual(result.Path, []string{"comp-a", "comp-b", "comp-c"}) {
		t.Fatalf("path after cycle rejection = %v", result.Path)
	}
}

func TestResolveChainTooLong(t *testing.T) {
	c := newChain(8, 2, 2)
	mustIdentity(t, c, "t", "comp-d")
	mustAlias(t, c, "t", "comp-a", "comp-b")
	mustAlias(t, c, "t", "comp-b", "comp-c")
	mustAlias(t, c, "t", "comp-c", "comp-d")
	if _, err := c.Resolve("t", "comp-a"); !errors.Is(err, impl.ErrChainTooLong) {
		t.Fatalf("long chain error = %v, want ErrChainTooLong", err)
	}
	result, err := c.Resolve("t", "comp-a")
	if !errors.Is(err, impl.ErrChainTooLong) || result.OK {
		t.Fatalf("long chain result = %+v, %v; want not ok", result, err)
	}
}

func TestResolveManyKeepsInputOrder(t *testing.T) {
	c := newChain(4, 6, 2)
	mustIdentity(t, c, "t", "comp-x")
	mustAlias(t, c, "t", "old-x", "comp-x")
	results := c.ResolveMany("t", []string{"old-x", "ghost", "comp-x"})
	if len(results) != 3 {
		t.Fatalf("batch results = %d, want 3", len(results))
	}
	if !results[0].OK || results[0].Current != "comp-x" {
		t.Fatalf("results[0] = %+v, want current comp-x", results[0])
	}
	if results[1].OK || results[1].Reason != impl.ReasonUnknownName {
		t.Fatalf("results[1] = %+v, want unknown name", results[1])
	}
	if !results[2].OK || results[2].Current != "comp-x" {
		t.Fatalf("results[2] = %+v, want current comp-x", results[2])
	}
	if !reflect.DeepEqual(results[0].Path, []string{"old-x", "comp-x"}) {
		t.Fatalf("results[0].Path = %v", results[0].Path)
	}
	pending := c.PendingNames("t")
	if len(pending) != 1 || pending[0].Name != "ghost" {
		t.Fatalf("pending = %+v, want ghost", pending)
	}
}

func TestAssignPendingBindsName(t *testing.T) {
	c := newChain(4, 6, 2)
	if _, err := c.Resolve("t", "ghost"); !errors.Is(err, impl.ErrUnknownName) {
		t.Fatalf("unknown error = %v, want ErrUnknownName", err)
	}
	mustIdentity(t, c, "t", "comp-i")
	edge, err := c.AssignPending("t", "ghost", "comp-i")
	if err != nil {
		t.Fatalf("AssignPending failed: %v", err)
	}
	if edge.From != "ghost" || edge.To != "comp-i" {
		t.Fatalf("assigned edge = %+v, want ghost->comp-i", edge)
	}
	result := mustResolve(t, c, "t", "ghost")
	if !result.OK || result.Current != "comp-i" {
		t.Fatalf("resolve after assignment = %+v, want comp-i", result)
	}
	if pending := c.PendingNames("t"); len(pending) != 0 {
		t.Fatalf("pending after assignment = %+v, want none", pending)
	}
	if _, err := c.AssignPending("t", "ghost", "comp-i"); !errors.Is(err, impl.ErrUnknownPending) {
		t.Fatalf("second assignment error = %v, want ErrUnknownPending", err)
	}
	if _, err := c.Resolve("t", "other"); !errors.Is(err, impl.ErrUnknownName) {
		t.Fatalf("other unknown error = %v, want ErrUnknownName", err)
	}
	if _, err := c.AssignPending("t", "other", "comp-missing"); !errors.Is(err, impl.ErrUnknownIdentity) {
		t.Fatalf("missing identity error = %v, want ErrUnknownIdentity", err)
	}
	if pending := c.PendingNames("t"); len(pending) != 1 || pending[0].Name != "other" {
		t.Fatalf("pending after failed assignment = %+v, want other", pending)
	}
}

func TestTenantIsolation(t *testing.T) {
	c := newChain(8, 6, 2)
	mustIdentity(t, c, "ta", "comp-b")
	mustAlias(t, c, "ta", "old-a", "comp-b")
	mustIdentity(t, c, "tb", "old-a")
	result := mustResolve(t, c, "ta", "old-a")
	if result.Current != "comp-b" {
		t.Fatalf("tenant ta resolve = %+v, want comp-b", result)
	}
	other := mustResolve(t, c, "tb", "old-a")
	if other.Current != "old-a" {
		t.Fatalf("tenant tb resolve = %+v, want old-a", other)
	}
	if _, err := c.Resolve("tb", "comp-b"); !errors.Is(err, impl.ErrUnknownName) {
		t.Fatalf("cross-tenant name error = %v, want ErrUnknownName", err)
	}
	if _, err := c.RegisterIdentity("tc", "comp-c"); !errors.Is(err, impl.ErrTenantLimit) {
		t.Fatalf("third tenant error = %v, want ErrTenantLimit", err)
	}
}

func TestAuditTrailIsPerTenant(t *testing.T) {
	c := newChain(8, 6, 2)
	mustIdentity(t, c, "t", "comp-e")
	mustAlias(t, c, "t", "old-a", "comp-e")
	mustResolve(t, c, "t", "old-a")
	if _, err := c.Resolve("t", "ghost"); !errors.Is(err, impl.ErrUnknownName) {
		t.Fatalf("unknown error = %v, want ErrUnknownName", err)
	}
	mustIdentity(t, c, "t", "comp-i")
	if _, err := c.AssignPending("t", "ghost", "comp-i"); err != nil {
		t.Fatalf("AssignPending failed: %v", err)
	}
	audit := c.AuditTrail("t")
	if len(audit) < 5 {
		t.Fatalf("audit entries = %d, want at least 5", len(audit))
	}
	lastSequence := uint64(0)
	for _, entry := range audit {
		if entry.Tenant != "t" {
			t.Fatalf("audit entry leaks tenant: %+v", entry)
		}
		if entry.Sequence <= lastSequence {
			t.Fatalf("audit sequence not increasing: %+v", audit)
		}
		lastSequence = entry.Sequence
	}
	if last := audit[len(audit)-1]; last.Action != impl.ActionAssignPending || last.From != "ghost" {
		t.Fatalf("last audit entry = %+v, want assign_pending ghost", last)
	}
	if got := len(c.AuditTrail("other")); got != 0 {
		t.Fatalf("audit entries for other tenant = %d, want 0", got)
	}
}

func TestConcurrentAliasRegistration(t *testing.T) {
	c := newChain(32, 8, 2)
	const workers = 8
	for i := 0; i < workers; i++ {
		mustIdentity(t, c, "t", fmt.Sprintf("comp-%02d", i))
	}
	var wg sync.WaitGroup
	edges := make(chan impl.AliasEdge, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			edge, err := c.RegisterAlias(
				"t",
				fmt.Sprintf("old-%02d", index),
				fmt.Sprintf("comp-%02d", index),
			)
			if err != nil {
				errs <- err
				return
			}
			edges <- edge
		}(i)
	}
	wg.Wait()
	close(edges)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent RegisterAlias failed: %v", err)
	}
	seen := make(map[uint64]bool)
	for edge := range edges {
		if seen[edge.Sequence] {
			t.Fatalf("duplicate alias sequence %d", edge.Sequence)
		}
		seen[edge.Sequence] = true
	}
	if got := c.AliasCount("t"); got != workers {
		t.Fatalf("AliasCount(t) = %d, want %d", got, workers)
	}
	for i := 0; i < workers; i++ {
		result := mustResolve(t, c, "t", fmt.Sprintf("old-%02d", i))
		if !result.OK || result.Current != fmt.Sprintf("comp-%02d", i) {
			t.Fatalf("resolve old-%02d = %+v", i, result)
		}
	}
}

func TestSnapshotRestoreKeepsGraphAndPending(t *testing.T) {
	c := newChain(8, 6, 2)
	mustIdentity(t, c, "t", "comp-b")
	mustAlias(t, c, "t", "old-a", "comp-b")
	if _, err := c.Resolve("t", "ghost"); !errors.Is(err, impl.ErrUnknownName) {
		t.Fatalf("unknown error = %v, want ErrUnknownName", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newChain(8, 6, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	result := mustResolve(t, restored, "t", "old-a")
	if !result.OK || result.Current != "comp-b" {
		t.Fatalf("restored resolve = %+v, want comp-b", result)
	}
	if got := restored.AliasCount("t"); got != 1 {
		t.Fatalf("restored AliasCount(t) = %d, want 1", got)
	}
	pending := restored.PendingNames("t")
	if len(pending) != 1 || pending[0].Name != "ghost" || pending[0].Attempts != 1 {
		t.Fatalf("restored pending = %+v, want ghost", pending)
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	again := mustResolve(t, restored, "t", "old-a")
	if again.Current != "comp-b" {
		t.Fatalf("resolve after bad restore = %+v, want comp-b", again)
	}
	if got := len(restored.PendingNames("t")); got != 1 {
		t.Fatalf("pending after bad restore = %d, want 1", got)
	}
}
