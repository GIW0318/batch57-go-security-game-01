package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-27"
)

var rebindBase = time.Date(2026, 7, 6, 8, 0, 0, 0, time.UTC)

func newRebinder() *impl.TenantSessionRebinder {
	return impl.NewTenantSessionRebinder(impl.RebindConfig{
		MaxSessions:      5,
		MaxMemberships:   6,
		MaxRetiredEpochs: 2,
	})
}

func grant(t *testing.T, m *impl.TenantSessionRebinder, principalID, tenantID string) {
	t.Helper()
	if err := m.GrantMembership(principalID, tenantID); err != nil {
		t.Fatalf("GrantMembership(%q, %q) failed: %v", principalID, tenantID, err)
	}
}

func openTenantSession(t *testing.T, m *impl.TenantSessionRebinder, sessionID, principalID, tenantID string, at time.Time) impl.TenantScope {
	t.Helper()
	scope, err := m.OpenSession(sessionID, principalID, tenantID, at)
	if err != nil {
		t.Fatalf("OpenSession(%q, %q, %q) failed: %v", sessionID, principalID, tenantID, err)
	}
	return scope
}

func switchTenant(t *testing.T, m *impl.TenantSessionRebinder, sessionID, targetTenantID string, at time.Time) impl.TenantScope {
	t.Helper()
	scope, err := m.SwitchTenant(sessionID, targetTenantID, at)
	if err != nil {
		t.Fatalf("SwitchTenant(%q, %q) failed: %v", sessionID, targetTenantID, err)
	}
	return scope
}

func TestOpenSessionValidation(t *testing.T) {
	m := newRebinder()
	cfg := m.Config()
	if cfg.MaxSessions != 5 || cfg.MaxMemberships != 6 || cfg.MaxRetiredEpochs != 2 {
		t.Fatalf("config = %+v, want constructor values", cfg)
	}
	if _, err := m.OpenSession("  ", "p-1", "t-a", rebindBase); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank session error = %v, want ErrInvalidSession", err)
	}
	if _, err := m.OpenSession("s-1", "", "t-a", rebindBase); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank principal error = %v, want ErrInvalidSession", err)
	}
	if _, err := m.OpenSession("s-1", "p-1", "  ", rebindBase); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenant", err)
	}
	if _, err := m.OpenSession("s-1", "p-1", "t-a", rebindBase); !errors.Is(err, impl.ErrNoMembership) {
		t.Fatalf("session without membership error = %v, want ErrNoMembership", err)
	}
	grant(t, m, "p-1", "t-a")
	scope := openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	if scope.State != impl.ScopeActive || scope.TenantID != "t-a" || scope.SessionID != "s-1" {
		t.Fatalf("opened scope = %+v, want active session in t-a", scope)
	}
	if scope.Epoch == "" || !scope.IssuedAt.Equal(rebindBase) {
		t.Fatalf("opened scope epoch/issued = %+v", scope)
	}
	if _, err := m.OpenSession("s-1", "p-1", "t-a", rebindBase); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
	current, ok := m.CurrentScope("s-1")
	if !ok || current.Epoch != scope.Epoch || current.TenantID != "t-a" {
		t.Fatalf("CurrentScope = %+v, %v; want opened scope", current, ok)
	}
}

func TestOpenSessionConcurrentSingleWinner(t *testing.T) {
	m := newRebinder()
	grant(t, m, "p-1", "t-a")
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.OpenSession("s-race", "p-1", "t-a", rebindBase)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	created, duplicates := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			created++
		case errors.Is(err, impl.ErrSessionExists):
			duplicates++
		default:
			t.Fatalf("concurrent OpenSession error = %v, want nil or ErrSessionExists", err)
		}
	}
	if created != 1 || duplicates != workers-1 {
		t.Fatalf("created=%d duplicates=%d, want 1 and %d", created, duplicates, workers-1)
	}
	if scope, ok := m.CurrentScope("s-race"); !ok || scope.TenantID != "t-a" {
		t.Fatalf("scope after concurrent open = %+v, %v", scope, ok)
	}
}

func TestSessionLimit(t *testing.T) {
	m := impl.NewTenantSessionRebinder(impl.RebindConfig{
		MaxSessions:      2,
		MaxMemberships:   3,
		MaxRetiredEpochs: 2,
	})
	grant(t, m, "p-1", "t-a")
	openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	openTenantSession(t, m, "s-2", "p-1", "t-a", rebindBase)
	if _, err := m.OpenSession("s-3", "p-1", "t-a", rebindBase); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("session over limit error = %v, want ErrSessionLimit", err)
	}
}

func TestSwitchTenantIssuesNewEpoch(t *testing.T) {
	m := newRebinder()
	grant(t, m, "p-1", "t-a")
	grant(t, m, "p-1", "t-b")
	opened := openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	switched := switchTenant(t, m, "s-1", "t-b", rebindBase.Add(time.Minute))
	if switched.TenantID != "t-b" || switched.State != impl.ScopeActive {
		t.Fatalf("switched scope = %+v, want active in t-b", switched)
	}
	if switched.Epoch == opened.Epoch || switched.Epoch == "" {
		t.Fatalf("epoch after switch = %q, want a fresh non-empty epoch (old %q)", switched.Epoch, opened.Epoch)
	}
	if !switched.IssuedAt.Equal(rebindBase.Add(time.Minute)) {
		t.Fatalf("issued at = %v, want %v", switched.IssuedAt, rebindBase.Add(time.Minute))
	}
	retired := m.RetiredScopes("s-1")
	if len(retired) != 1 || retired[0].TenantID != "t-a" || retired[0].State != impl.ScopeRetired {
		t.Fatalf("retired scopes = %+v, want the original t-a scope retired", retired)
	}
	if !retired[0].RetiredAt.Equal(rebindBase.Add(time.Minute)) {
		t.Fatalf("retired at = %v, want switch time", retired[0].RetiredAt)
	}
	if current, ok := m.CurrentScope("s-1"); !ok || current.TenantID != "t-b" || current.Epoch != switched.Epoch {
		t.Fatalf("CurrentScope after switch = %+v, %v", current, ok)
	}
}

func TestSwitchToSameTenantIsIdempotent(t *testing.T) {
	m := newRebinder()
	grant(t, m, "p-1", "t-a")
	opened := openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	again := switchTenant(t, m, "s-1", "t-a", rebindBase.Add(time.Minute))
	if again.Epoch != opened.Epoch || !again.IssuedAt.Equal(opened.IssuedAt) {
		t.Fatalf("same tenant switch = %+v, want unchanged epoch and issue time", again)
	}
	if retired := m.RetiredScopes("s-1"); len(retired) != 0 {
		t.Fatalf("retired scopes after same tenant switch = %+v, want none", retired)
	}
}

func TestConcurrentSwitchSameTarget(t *testing.T) {
	m := newRebinder()
	grant(t, m, "p-1", "t-a")
	grant(t, m, "p-1", "t-b")
	openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan impl.TenantScope, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			scope, err := m.SwitchTenant("s-1", "t-b", rebindBase.Add(time.Minute))
			results <- scope
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent switch failed: %v", err)
		}
	}
	var first string
	for scope := range results {
		if scope.TenantID != "t-b" {
			t.Fatalf("concurrent scope = %+v, want t-b", scope)
		}
		if first == "" {
			first = scope.Epoch
		}
		if scope.Epoch != first {
			t.Fatalf("concurrent epochs = %q and %q, want one epoch", first, scope.Epoch)
		}
	}
	if current, ok := m.CurrentScope("s-1"); !ok || current.Epoch != first {
		t.Fatalf("current scope after concurrent switch = %+v, %v", current, ok)
	}
	if retired := m.RetiredScopes("s-1"); len(retired) != 1 {
		t.Fatalf("retired count after concurrent switch = %d, want 1", len(retired))
	}
}

func TestRetireScopeRules(t *testing.T) {
	m := newRebinder()
	grant(t, m, "p-1", "t-a")
	openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	retired, err := m.RetireScope("s-1", rebindBase.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("RetireScope failed: %v", err)
	}
	if retired.State != impl.ScopeRetired || retired.TenantID != "t-a" {
		t.Fatalf("retired scope = %+v, want retired t-a", retired)
	}
	if !retired.RetiredAt.Equal(rebindBase.Add(2 * time.Minute)) {
		t.Fatalf("retired at = %v, want +2m", retired.RetiredAt)
	}
	if _, ok := m.CurrentScope("s-1"); ok {
		t.Fatalf("CurrentScope after retire reported an active scope")
	}
	if _, err := m.RetireScope("s-1", rebindBase.Add(3*time.Minute)); !errors.Is(err, impl.ErrNoActiveScope) {
		t.Fatalf("second retire error = %v, want ErrNoActiveScope", err)
	}
	if got := m.RetiredScopes("s-1"); len(got) != 1 {
		t.Fatalf("retired scopes = %+v, want one", got)
	}
	if _, err := m.RetireScope("s-missing", rebindBase); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("retire unknown session error = %v, want ErrSessionNotFound", err)
	}
}

func TestAuthorizeCurrentAndUnknownEpoch(t *testing.T) {
	m := newRebinder()
	grant(t, m, "p-1", "t-a")
	opened := openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	decision, err := m.Authorize("s-1", opened.Epoch, rebindBase.Add(time.Minute))
	if err != nil {
		t.Fatalf("Authorize current epoch failed: %v", err)
	}
	if !decision.Allowed || decision.Code != impl.ScopeCodeAllowed || decision.TenantID != "t-a" {
		t.Fatalf("current epoch decision = %+v, want allowed in t-a", decision)
	}
	unknown, err := m.Authorize("s-1", "epoch-that-never-existed", rebindBase.Add(time.Minute))
	if err != nil {
		t.Fatalf("Authorize unknown epoch failed: %v", err)
	}
	if unknown.Allowed || unknown.Code != impl.ScopeCodeUnknown || unknown.TenantID != "" {
		t.Fatalf("unknown epoch decision = %+v, want denied scope_unknown", unknown)
	}
	if _, err := m.Authorize("s-1", "  ", rebindBase); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("blank epoch error = %v, want ErrInvalidScope", err)
	}
	if _, err := m.Authorize("s-missing", opened.Epoch, rebindBase); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("authorize unknown session error = %v, want ErrSessionNotFound", err)
	}
}

func TestRetiredScopesNewestFirst(t *testing.T) {
	m := newRebinder()
	grant(t, m, "p-1", "t-a")
	grant(t, m, "p-1", "t-b")
	grant(t, m, "p-1", "t-c")
	openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	switchTenant(t, m, "s-1", "t-b", rebindBase.Add(time.Minute))
	switchTenant(t, m, "s-1", "t-c", rebindBase.Add(2*time.Minute))
	retired := m.RetiredScopes("s-1")
	if len(retired) != 2 {
		t.Fatalf("retired scopes = %+v, want 2", retired)
	}
	if retired[0].TenantID != "t-b" || retired[1].TenantID != "t-a" {
		t.Fatalf("retired order = [%s %s], want [t-b t-a] newest first", retired[0].TenantID, retired[1].TenantID)
	}
	for _, scope := range retired {
		if scope.State != impl.ScopeRetired {
			t.Fatalf("retired scope state = %q, want retired", scope.State)
		}
	}
	current, ok := m.CurrentScope("s-1")
	if !ok || current.TenantID != "t-c" {
		t.Fatalf("current scope = %+v, %v; want t-c", current, ok)
	}
}

func TestSweepRetiredTrimsOldest(t *testing.T) {
	m := impl.NewTenantSessionRebinder(impl.RebindConfig{
		MaxSessions:      4,
		MaxMemberships:   6,
		MaxRetiredEpochs: 2,
	})
	for _, tenant := range []string{"t-a", "t-b", "t-c", "t-d"} {
		grant(t, m, "p-1", tenant)
	}
	openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	switchTenant(t, m, "s-1", "t-b", rebindBase.Add(time.Minute))
	switchTenant(t, m, "s-1", "t-c", rebindBase.Add(2*time.Minute))
	switchTenant(t, m, "s-1", "t-d", rebindBase.Add(3*time.Minute))
	result, err := m.SweepRetired("s-1")
	if err != nil {
		t.Fatalf("SweepRetired failed: %v", err)
	}
	if result.Removed != 1 || result.Retained != 2 {
		t.Fatalf("sweep result = %+v, want removed 1 retained 2", result)
	}
	retired := m.RetiredScopes("s-1")
	if len(retired) != 2 || retired[0].TenantID != "t-c" || retired[1].TenantID != "t-b" {
		t.Fatalf("retired after sweep = %+v, want [t-c t-b]", retired)
	}
	again, err := m.SweepRetired("s-1")
	if err != nil || again.Removed != 0 || again.Retained != 2 {
		t.Fatalf("second sweep = %+v, %v; want no removals", again, err)
	}
	if _, err := m.SweepRetired("s-missing"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("sweep unknown session error = %v, want ErrSessionNotFound", err)
	}
}

func TestMembershipRegistryRules(t *testing.T) {
	m := impl.NewTenantSessionRebinder(impl.RebindConfig{
		MaxSessions:      4,
		MaxMemberships:   3,
		MaxRetiredEpochs: 2,
	})
	if err := m.GrantMembership("  ", "t-a"); !errors.Is(err, impl.ErrInvalidMembership) {
		t.Fatalf("blank grant error = %v, want ErrInvalidMembership", err)
	}
	if err := m.GrantMembership("p-1", "t-a"); err != nil {
		t.Fatalf("first grant failed: %v", err)
	}
	if err := m.GrantMembership("p-1", "t-a"); err != nil {
		t.Fatalf("duplicate grant must be idempotent: %v", err)
	}
	if err := m.GrantMembership("p-1", "t-b"); err != nil {
		t.Fatalf("second grant failed: %v", err)
	}
	if err := m.GrantMembership("p-1", "t-c"); err != nil {
		t.Fatalf("third grant failed: %v", err)
	}
	if err := m.GrantMembership("p-1", "t-d"); !errors.Is(err, impl.ErrMembershipLimit) {
		t.Fatalf("grant over limit error = %v, want ErrMembershipLimit", err)
	}
	if err := m.RevokeMembership("p-1", "t-b"); err != nil {
		t.Fatalf("RevokeMembership failed: %v", err)
	}
	if err := m.RevokeMembership("p-1", "t-z"); !errors.Is(err, impl.ErrMembershipNotFound) {
		t.Fatalf("revoke unknown error = %v, want ErrMembershipNotFound", err)
	}
	if err := m.GrantMembership("p-1", "t-d"); err != nil {
		t.Fatalf("grant after revoke failed: %v", err)
	}
}

func TestSnapshotRestoreKeepsScopes(t *testing.T) {
	m := newRebinder()
	grant(t, m, "p-1", "t-a")
	grant(t, m, "p-1", "t-b")
	openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	switched := switchTenant(t, m, "s-1", "t-b", rebindBase.Add(time.Minute))
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRebinder()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	current, ok := restored.CurrentScope("s-1")
	if !ok || current.TenantID != "t-b" || current.Epoch != switched.Epoch {
		t.Fatalf("restored current scope = %+v, %v", current, ok)
	}
	retired := restored.RetiredScopes("s-1")
	if len(retired) != 1 || retired[0].TenantID != "t-a" || retired[0].State != impl.ScopeRetired {
		t.Fatalf("restored retired scopes = %+v", retired)
	}
	decision, err := restored.Authorize("s-1", switched.Epoch, rebindBase.Add(2*time.Minute))
	if err != nil || !decision.Allowed {
		t.Fatalf("authorize restored current epoch = %+v, %v", decision, err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if current, ok := restored.CurrentScope("s-1"); !ok || current.Epoch != switched.Epoch {
		t.Fatalf("scope after bad restore = %+v, %v; want unchanged", current, ok)
	}
}

func TestSwitchValidation(t *testing.T) {
	m := newRebinder()
	grant(t, m, "p-1", "t-a")
	openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	if _, err := m.SwitchTenant("s-missing", "t-a", rebindBase); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("switch unknown session error = %v, want ErrSessionNotFound", err)
	}
	if _, err := m.SwitchTenant("s-1", "  ", rebindBase); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("switch blank tenant error = %v, want ErrInvalidTenant", err)
	}
	if _, err := m.SwitchTenant("  ", "t-a", rebindBase); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("switch blank session error = %v, want ErrInvalidSession", err)
	}
}

func TestEpochsNeverRepeatAcrossSwitches(t *testing.T) {
	m := newRebinder()
	for _, tenant := range []string{"t-a", "t-b", "t-c", "t-d"} {
		grant(t, m, "p-1", tenant)
	}
	seen := map[string]bool{}
	opened := openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	seen[opened.Epoch] = true
	for i, tenant := range []string{"t-b", "t-c", "t-d"} {
		scope := switchTenant(t, m, "s-1", tenant, rebindBase.Add(time.Duration(i+1)*time.Minute))
		if scope.Epoch == "" {
			t.Fatalf("switch %d to %s returned an empty epoch", i+1, tenant)
		}
		if seen[scope.Epoch] {
			t.Fatalf("epoch %q was reused on switch %d", scope.Epoch, i+1)
		}
		seen[scope.Epoch] = true
	}
	if len(seen) != 4 {
		t.Fatalf("distinct epochs = %d, want 4", len(seen))
	}
}

func TestMembershipIsolationBetweenPrincipals(t *testing.T) {
	m := newRebinder()
	grant(t, m, "p-1", "t-a")
	grant(t, m, "p-2", "t-b")
	openTenantSession(t, m, "s-1", "p-1", "t-a", rebindBase)
	if _, err := m.OpenSession("s-2", "p-2", "t-a", rebindBase); !errors.Is(err, impl.ErrNoMembership) {
		t.Fatalf("cross principal membership error = %v, want ErrNoMembership", err)
	}
	openTenantSession(t, m, "s-3", "p-2", "t-b", rebindBase)
	if _, err := m.OpenSession("s-4", "p-1", "t-b", rebindBase); !errors.Is(err, impl.ErrNoMembership) {
		t.Fatalf("second cross principal error = %v, want ErrNoMembership", err)
	}
	if scope, ok := m.CurrentScope("s-3"); !ok || scope.TenantID != "t-b" {
		t.Fatalf("current scope of p-2 session = %+v, %v", scope, ok)
	}
}
