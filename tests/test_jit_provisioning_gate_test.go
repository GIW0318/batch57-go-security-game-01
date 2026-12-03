package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-22"
)

func newGate(cfg impl.JitConfig) *impl.JitProvisioningGate {
	return impl.NewJitProvisioningGate(cfg)
}

func testGateConfig() impl.JitConfig {
	return impl.JitConfig{MaxAccountsPerTenant: 8, MaxDomainClaims: 4}
}

func verifiedTenant(t *testing.T, g *impl.JitProvisioningGate, tenantID, domain string) {
	t.Helper()
	if _, err := g.ClaimDomain(tenantID, domain); err != nil {
		t.Fatalf("ClaimDomain(%q, %q) failed: %v", tenantID, domain, err)
	}
	if _, err := g.VerifyDomain(tenantID, domain); err != nil {
		t.Fatalf("VerifyDomain(%q, %q) failed: %v", tenantID, domain, err)
	}
}

func login(t *testing.T, g *impl.JitProvisioningGate, tenantID, issuer, subject, email string) impl.LoginResult {
	t.Helper()
	result, err := g.Login(tenantID, issuer, subject, email, true)
	if err != nil {
		t.Fatalf("Login(%q, %q, %q, %q) failed: %v", tenantID, issuer, subject, email, err)
	}
	return result
}

func TestClaimDomainValidation(t *testing.T) {
	g := newGate(testGateConfig())
	if got := g.Config(); got.MaxAccountsPerTenant != 8 || got.MaxDomainClaims != 4 {
		t.Fatalf("Config() = %+v, want the configured limits", got)
	}
	if _, err := g.ClaimDomain("  ", "a.example"); !errors.Is(err, impl.ErrInvalidClaim) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidClaim", err)
	}
	if _, err := g.ClaimDomain("t1", "  "); !errors.Is(err, impl.ErrInvalidClaim) {
		t.Fatalf("blank domain error = %v, want ErrInvalidClaim", err)
	}
	if _, err := g.ClaimDomain("t1", "not a domain"); !errors.Is(err, impl.ErrInvalidClaim) {
		t.Fatalf("malformed domain error = %v, want ErrInvalidClaim", err)
	}

	claim, err := g.ClaimDomain("t1", "A.Example")
	if err != nil {
		t.Fatalf("ClaimDomain failed: %v", err)
	}
	if claim.TenantID != "t1" || claim.Domain != "a.example" || claim.Verified {
		t.Fatalf("new claim = %+v, want unverified t1/a.example", claim)
	}
	if _, err := g.ClaimDomain("t1", "a.example"); !errors.Is(err, impl.ErrDomainClaimExists) {
		t.Fatalf("duplicate claim error = %v, want ErrDomainClaimExists", err)
	}
	verified, err := g.VerifyDomain("t1", "a.example")
	if err != nil {
		t.Fatalf("VerifyDomain failed: %v", err)
	}
	if !verified.Verified {
		t.Fatalf("verified claim = %+v, want verified", verified)
	}
	if _, err := g.VerifyDomain("t1", "missing.example"); !errors.Is(err, impl.ErrDomainNotFound) {
		t.Fatalf("verify unknown error = %v, want ErrDomainNotFound", err)
	}
}

func TestClaimLimitAndRevoke(t *testing.T) {
	cfg := testGateConfig()
	cfg.MaxDomainClaims = 2
	g := newGate(cfg)
	if _, err := g.ClaimDomain("t1", "a.example"); err != nil {
		t.Fatalf("first claim failed: %v", err)
	}
	if _, err := g.ClaimDomain("t1", "b.example"); err != nil {
		t.Fatalf("second claim failed: %v", err)
	}
	if _, err := g.ClaimDomain("t1", "c.example"); !errors.Is(err, impl.ErrDomainClaimLimit) {
		t.Fatalf("over claim limit error = %v, want ErrDomainClaimLimit", err)
	}

	if _, err := g.VerifyDomain("t1", "a.example"); err != nil {
		t.Fatalf("VerifyDomain failed: %v", err)
	}
	revoked, err := g.RevokeDomain("t1", "a.example")
	if err != nil {
		t.Fatalf("RevokeDomain failed: %v", err)
	}
	if revoked.Verified {
		t.Fatalf("revoked claim = %+v, want unverified", revoked)
	}
	claim, ok := g.DomainClaimOf("t1", "a.example")
	if !ok || claim.Verified {
		t.Fatalf("DomainClaimOf after revoke = %+v, %v; want unverified", claim, ok)
	}
	if _, err := g.RevokeDomain("t1", "missing.example"); !errors.Is(err, impl.ErrDomainNotFound) {
		t.Fatalf("revoke unknown error = %v, want ErrDomainNotFound", err)
	}
	if _, ok := g.DomainClaimOf("t9", "a.example"); ok {
		t.Fatalf("DomainClaimOf on unknown tenant reported a claim")
	}
}

func TestFirstLoginCreatesAccount(t *testing.T) {
	g := newGate(testGateConfig())
	verifiedTenant(t, g, "t1", "a.example")

	result := login(t, g, "t1", "idp-1", "sub-1", "user@a.example")
	if !result.Created {
		t.Fatalf("first login = %+v, want created account", result)
	}
	account := result.Account
	if account.AccountID == "" || account.TenantID != "t1" || account.Issuer != "idp-1" || account.Subject != "sub-1" {
		t.Fatalf("created account = %+v, want bound to t1/idp-1/sub-1", account)
	}
	if account.Email != "user@a.example" || account.Domain != "a.example" || account.Source != impl.SourceJIT {
		t.Fatalf("created account attributes = %+v, want a.example with jit source", account)
	}
	if account.State != impl.AccountActive || account.ProfileVersion != 1 {
		t.Fatalf("created account state = %+v, want active version 1", account)
	}
	if got := g.CountAutoProvisioned("t1"); got != 1 {
		t.Fatalf("CountAutoProvisioned(t1) = %d, want 1", got)
	}
	stored, ok := g.AccountOf("t1", "idp-1", "sub-1")
	if !ok || stored.AccountID != account.AccountID {
		t.Fatalf("AccountOf = %+v, %v; want the created account", stored, ok)
	}
}

func TestLoginWithoutClaimRejected(t *testing.T) {
	g := newGate(testGateConfig())
	if _, err := g.Login("t1", "idp-1", "sub-1", "user@a.example", true); !errors.Is(err, impl.ErrDomainNotVerified) {
		t.Fatalf("login without claim error = %v, want ErrDomainNotVerified", err)
	}
	if got := g.CountAutoProvisioned("t1"); got != 0 {
		t.Fatalf("CountAutoProvisioned = %d, want 0", got)
	}
}

func TestLoginUnverifiedClaimRejected(t *testing.T) {
	g := newGate(testGateConfig())
	if _, err := g.ClaimDomain("t1", "a.example"); err != nil {
		t.Fatalf("ClaimDomain failed: %v", err)
	}
	if _, err := g.Login("t1", "idp-1", "sub-1", "user@a.example", true); !errors.Is(err, impl.ErrDomainNotVerified) {
		t.Fatalf("login on unverified claim error = %v, want ErrDomainNotVerified", err)
	}
	if got := g.CountAutoProvisioned("t1"); got != 0 {
		t.Fatalf("CountAutoProvisioned = %d, want 0", got)
	}
}

func TestLoginExistingAccountReturned(t *testing.T) {
	g := newGate(testGateConfig())
	verifiedTenant(t, g, "t1", "a.example")

	first := login(t, g, "t1", "idp-1", "sub-1", "user@a.example")
	second := login(t, g, "t1", "idp-1", "sub-1", "user@a.example")
	if second.Created {
		t.Fatalf("second login = %+v, want the existing account", second)
	}
	if second.Account.AccountID != first.Account.AccountID {
		t.Fatalf("second login account = %q, want %q", second.Account.AccountID, first.Account.AccountID)
	}
	if got := g.CountAutoProvisioned("t1"); got != 1 {
		t.Fatalf("CountAutoProvisioned = %d, want 1", got)
	}
}

func TestLoginInvalidSubject(t *testing.T) {
	g := newGate(testGateConfig())
	if _, err := g.Login("  ", "idp-1", "sub-1", "user@a.example", true); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidSubject", err)
	}
	if _, err := g.Login("t1", "  ", "sub-1", "user@a.example", true); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidSubject", err)
	}
	if _, err := g.Login("t1", "idp-1", "  ", "user@a.example", true); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("blank subject error = %v, want ErrInvalidSubject", err)
	}
	if _, err := g.Login("t1", "idp-1", "sub-1", "user.example", true); !errors.Is(err, impl.ErrInvalidEmail) {
		t.Fatalf("invalid email error = %v, want ErrInvalidEmail", err)
	}
	if _, err := g.Login("t1", "idp-1", "sub-1", "a@b@c.example", true); !errors.Is(err, impl.ErrInvalidEmail) {
		t.Fatalf("double at error = %v, want ErrInvalidEmail", err)
	}
}

func TestTombstoneBlocksRecreation(t *testing.T) {
	g := newGate(testGateConfig())
	verifiedTenant(t, g, "t1", "a.example")
	created := login(t, g, "t1", "idp-1", "sub-1", "user@a.example")

	g.SetRound(7)
	tombstone, err := g.CloseAccount("t1", "idp-1", "sub-1")
	if err != nil {
		t.Fatalf("CloseAccount failed: %v", err)
	}
	if tombstone.TenantID != "t1" || tombstone.Issuer != "idp-1" || tombstone.Subject != "sub-1" || tombstone.ClosedAtRound != 7 {
		t.Fatalf("tombstone = %+v, want t1/idp-1/sub-1 at round 7", tombstone)
	}
	stored, ok := g.TombstoneOf("t1", "idp-1", "sub-1")
	if !ok || stored.ClosedAtRound != 7 {
		t.Fatalf("TombstoneOf = %+v, %v; want round 7", stored, ok)
	}
	if _, err := g.Login("t1", "idp-1", "sub-1", "user@a.example", true); !errors.Is(err, impl.ErrSubjectTombstoned) {
		t.Fatalf("login after close error = %v, want ErrSubjectTombstoned", err)
	}
	if got := g.CountAutoProvisioned("t1"); got != 1 {
		t.Fatalf("CountAutoProvisioned after close = %d, want 1", got)
	}
	account, ok := g.AccountOf("t1", "idp-1", "sub-1")
	if !ok || account.AccountID != created.Account.AccountID || account.State != impl.AccountClosed {
		t.Fatalf("closed account = %+v, %v; want closed %q", account, ok, created.Account.AccountID)
	}
	if _, ok := g.TombstoneOf("t1", "idp-1", "other"); ok {
		t.Fatalf("TombstoneOf for a never-seen subject reported a tombstone")
	}
}

func TestCloseIdempotentTombstone(t *testing.T) {
	g := newGate(testGateConfig())
	verifiedTenant(t, g, "t1", "a.example")
	login(t, g, "t1", "idp-1", "sub-1", "user@a.example")

	g.SetRound(3)
	first, err := g.CloseAccount("t1", "idp-1", "sub-1")
	if err != nil {
		t.Fatalf("first close failed: %v", err)
	}
	g.SetRound(9)
	second, err := g.CloseAccount("t1", "idp-1", "sub-1")
	if err != nil {
		t.Fatalf("second close failed: %v", err)
	}
	if second.ClosedAtRound != first.ClosedAtRound || second.ClosedAtRound != 3 {
		t.Fatalf("second close = %+v, want the first tombstone at round 3", second)
	}
	if _, err := g.CloseAccount("t1", "idp-1", "never"); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("close unknown account error = %v, want ErrAccountNotFound", err)
	}
}

func TestProfileUpdateNewerVersion(t *testing.T) {
	g := newGate(testGateConfig())
	verifiedTenant(t, g, "t1", "a.example")
	login(t, g, "t1", "idp-1", "sub-1", "user@a.example")

	account, updated, err := g.UpdateProfile("t1", "idp-1", "sub-1", "Alice", 3)
	if err != nil {
		t.Fatalf("UpdateProfile failed: %v", err)
	}
	if !updated || account.DisplayName != "Alice" || account.ProfileVersion != 3 {
		t.Fatalf("updated account = %+v, %v; want Alice at version 3", account, updated)
	}
	stored, ok := g.AccountOf("t1", "idp-1", "sub-1")
	if !ok || stored.DisplayName != "Alice" || stored.ProfileVersion != 3 {
		t.Fatalf("stored account = %+v, %v; want Alice at version 3", stored, ok)
	}
}

func TestProfileUpdateStaleIgnored(t *testing.T) {
	g := newGate(testGateConfig())
	verifiedTenant(t, g, "t1", "a.example")
	login(t, g, "t1", "idp-1", "sub-1", "user@a.example")
	if _, _, err := g.UpdateProfile("t1", "idp-1", "sub-1", "Alice", 3); err != nil {
		t.Fatalf("first update failed: %v", err)
	}

	account, updated, err := g.UpdateProfile("t1", "idp-1", "sub-1", "Bob", 2)
	if err != nil {
		t.Fatalf("stale update failed: %v", err)
	}
	if updated || account.DisplayName != "Alice" || account.ProfileVersion != 3 {
		t.Fatalf("stale update result = %+v, %v; want unchanged Alice at version 3", account, updated)
	}
	if _, _, err := g.UpdateProfile("t1", "idp-1", "never", "Bob", 1); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("update unknown account error = %v, want ErrAccountNotFound", err)
	}
}

func TestUpdateClosedAccountRejected(t *testing.T) {
	g := newGate(testGateConfig())
	verifiedTenant(t, g, "t1", "a.example")
	login(t, g, "t1", "idp-1", "sub-1", "user@a.example")
	if _, err := g.CloseAccount("t1", "idp-1", "sub-1"); err != nil {
		t.Fatalf("CloseAccount failed: %v", err)
	}
	if _, _, err := g.UpdateProfile("t1", "idp-1", "sub-1", "Alice", 5); !errors.Is(err, impl.ErrAccountClosed) {
		t.Fatalf("update closed account error = %v, want ErrAccountClosed", err)
	}
}

func TestAccountLimitPerTenant(t *testing.T) {
	cfg := testGateConfig()
	cfg.MaxAccountsPerTenant = 1
	g := newGate(cfg)
	verifiedTenant(t, g, "t1", "a.example")

	login(t, g, "t1", "idp-1", "sub-1", "first@a.example")
	if _, err := g.Login("t1", "idp-1", "sub-2", "second@a.example", true); !errors.Is(err, impl.ErrAccountLimit) {
		t.Fatalf("second account error = %v, want ErrAccountLimit", err)
	}
	if got := g.CountAutoProvisioned("t1"); got != 1 {
		t.Fatalf("CountAutoProvisioned = %d, want 1", got)
	}
	if _, ok := g.AccountOf("t1", "idp-1", "sub-2"); ok {
		t.Fatalf("second subject was provisioned despite the limit")
	}
}

func TestConcurrentFirstLoginSingleAccount(t *testing.T) {
	g := newGate(testGateConfig())
	verifiedTenant(t, g, "t1", "a.example")

	const workers = 16
	var wg sync.WaitGroup
	results := make([]impl.LoginResult, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			results[slot], errs[slot] = g.Login("t1", "idp-1", "sub-1", "user@a.example", true)
		}(i)
	}
	wg.Wait()

	var accountID string
	created := 0
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent login %d failed: %v", i, errs[i])
		}
		if results[i].Created {
			created++
		}
		if accountID == "" {
			accountID = results[i].Account.AccountID
		}
		if results[i].Account.AccountID != accountID {
			t.Fatalf("concurrent login %d account = %q, want %q", i, results[i].Account.AccountID, accountID)
		}
	}
	if created != 1 {
		t.Fatalf("created count = %d, want exactly one creation", created)
	}
	if got := g.CountAutoProvisioned("t1"); got != 1 {
		t.Fatalf("CountAutoProvisioned = %d, want 1", got)
	}
}

func TestSnapshotRestoreAndBadPayload(t *testing.T) {
	cfg := testGateConfig()
	g := newGate(cfg)
	verifiedTenant(t, g, "t1", "a.example")
	verifiedTenant(t, g, "t2", "b.example")

	login(t, g, "t1", "idp-1", "sub-1", "user@a.example")
	if _, err := g.CloseAccount("t1", "idp-1", "sub-1"); err != nil {
		t.Fatalf("CloseAccount failed: %v", err)
	}
	second := login(t, g, "t2", "idp-2", "sub-2", "user@b.example")
	if _, _, err := g.UpdateProfile("t2", "idp-2", "sub-2", "Bob", 4); err != nil {
		t.Fatalf("UpdateProfile failed: %v", err)
	}

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.CountAutoProvisioned("t1"); got != 1 {
		t.Fatalf("restored t1 count = %d, want 1", got)
	}
	if got := restored.CountAutoProvisioned("t2"); got != 1 {
		t.Fatalf("restored t2 count = %d, want 1", got)
	}
	if _, ok := restored.TombstoneOf("t1", "idp-1", "sub-1"); !ok {
		t.Fatalf("restored tombstone missing")
	}
	account, ok := restored.AccountOf("t2", "idp-2", "sub-2")
	if !ok || account.DisplayName != "Bob" || account.ProfileVersion != 4 {
		t.Fatalf("restored account = %+v, %v; want Bob at version 4", account, ok)
	}
	again, err := restored.Login("t2", "idp-2", "sub-2", "user@b.example", true)
	if err != nil {
		t.Fatalf("login after restore failed: %v", err)
	}
	if again.Created || again.Account.AccountID != second.Account.AccountID {
		t.Fatalf("login after restore = %+v, want existing %q", again, second.Account.AccountID)
	}

	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.CountAutoProvisioned("t2"); got != 1 {
		t.Fatalf("count after rejected restore = %d, want 1", got)
	}
}
