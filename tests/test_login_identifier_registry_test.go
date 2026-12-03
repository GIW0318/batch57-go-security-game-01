package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-12"
)

func newLoginRegistry() *impl.LoginIdentifierRegistry {
	return impl.NewLoginIdentifierRegistry(impl.LoginConfig{
		MaxIdentifiers:       16,
		MaxAliasesPerAccount: 4,
		CooldownTicks:        10,
		MaxRetentionTicks:    20,
	})
}

func mustClaim(t *testing.T, r *impl.LoginIdentifierRegistry, accountID, identifier string, tick int64) impl.IdentifierRecord {
	t.Helper()
	record, err := r.Claim(accountID, identifier, tick)
	if err != nil {
		t.Fatalf("Claim(%q, %q, %d) failed: %v", accountID, identifier, tick, err)
	}
	return record
}

func mustRename(t *testing.T, r *impl.LoginIdentifierRegistry, accountID, identifier string, tick int64) impl.RenameResult {
	t.Helper()
	result, err := r.Rename(accountID, identifier, tick)
	if err != nil {
		t.Fatalf("Rename(%q, %q, %d) failed: %v", accountID, identifier, tick, err)
	}
	return result
}

func mustResolve(t *testing.T, r *impl.LoginIdentifierRegistry, identifier string, tick int64) impl.ResolvedIdentifier {
	t.Helper()
	resolved, err := r.Resolve(identifier, tick)
	if err != nil {
		t.Fatalf("Resolve(%q, %d) failed: %v", identifier, tick, err)
	}
	return resolved
}

func TestClaimRejectsBlank(t *testing.T) {
	r := newLoginRegistry()
	if _, err := r.Claim("   ", "alice", 5); !errors.Is(err, impl.ErrInvalidAccount) {
		t.Fatalf("blank account error = %v, want ErrInvalidAccount", err)
	}
	if _, err := r.Claim("acc-a", "   ", 5); !errors.Is(err, impl.ErrInvalidIdentifier) {
		t.Fatalf("blank identifier error = %v, want ErrInvalidIdentifier", err)
	}
	if _, err := r.Claim("acc-a", " -_ ", 5); !errors.Is(err, impl.ErrInvalidIdentifier) {
		t.Fatalf("separator-only identifier error = %v, want ErrInvalidIdentifier", err)
	}
}

func TestClaimNormalizesCaseAndSeparators(t *testing.T) {
	r := newLoginRegistry()
	record := mustClaim(t, r, "acc-a", "Alice_Smith", 5)
	if record.Identifier != "alice-smith" || record.State != impl.IdentActive {
		t.Fatalf("claimed record = %+v, want normalized active identifier", record)
	}
	if record.AccountID != "acc-a" || record.SinceTick != 5 {
		t.Fatalf("claimed record = %+v, want acc-a since 5", record)
	}
	if _, err := r.Claim("acc-b", "alice--smith", 6); !errors.Is(err, impl.ErrIdentifierTaken) {
		t.Fatalf("separator variant error = %v, want ErrIdentifierTaken", err)
	}
	if _, err := r.Claim("acc-b", "ALICE_SMITH", 7); !errors.Is(err, impl.ErrIdentifierTaken) {
		t.Fatalf("case variant error = %v, want ErrIdentifierTaken", err)
	}
}

func TestClaimSingleActivePerAccount(t *testing.T) {
	r := newLoginRegistry()
	mustClaim(t, r, "acc-a", "alice", 5)
	if _, err := r.Claim("acc-a", "alice-two", 6); !errors.Is(err, impl.ErrAccountHasIdentifier) {
		t.Fatalf("second active identifier error = %v, want ErrAccountHasIdentifier", err)
	}
	active, ok := r.ActiveOf("acc-a")
	if !ok || active.Identifier != "alice" {
		t.Fatalf("ActiveOf(acc-a) = %+v, %v; want alice", active, ok)
	}
}

func TestClaimAliasKeyReserved(t *testing.T) {
	r := newLoginRegistry()
	mustClaim(t, r, "acc-a", "login_a", 5)
	mustRename(t, r, "acc-a", "login_b", 6)
	if _, err := r.Claim("acc-b", "LOGIN-A", 7); !errors.Is(err, impl.ErrIdentifierReserved) {
		t.Fatalf("alias key claim error = %v, want ErrIdentifierReserved", err)
	}
}

func TestRenameMovesActiveAndKeepsAlias(t *testing.T) {
	r := newLoginRegistry()
	mustClaim(t, r, "acc-a", "login_a", 5)
	result := mustRename(t, r, "acc-a", "Login_B", 6)
	if result.OldIdentifier != "login-a" || result.NewIdentifier != "login-b" {
		t.Fatalf("rename result = %+v, want login-a -> login-b", result)
	}
	active, ok := r.ActiveOf("acc-a")
	if !ok || active.Identifier != "login-b" || active.State != impl.IdentActive {
		t.Fatalf("active after rename = %+v, %v; want login-b", active, ok)
	}
	oldLogin := mustResolve(t, r, "login_a", 7)
	if oldLogin.AccountID != "acc-a" || oldLogin.State != impl.IdentAlias || !oldLogin.ReadOnly {
		t.Fatalf("resolved old identifier = %+v, want acc-a alias read-only", oldLogin)
	}
	aliases := r.Aliases("acc-a")
	if len(aliases) != 1 || aliases[0].Identifier != "login-a" {
		t.Fatalf("aliases after rename = %+v, want login-a", aliases)
	}
}

func TestReleaseStartsCooldown(t *testing.T) {
	r := newLoginRegistry()
	mustClaim(t, r, "acc-a", "solo", 10)
	released, err := r.Release("acc-a", 20)
	if err != nil {
		t.Fatalf("Release(acc-a, 20) failed: %v", err)
	}
	if released.State != impl.IdentCooling || released.CooldownUntil != 30 {
		t.Fatalf("released record = %+v, want cooling until 30", released)
	}
	if _, ok := r.ActiveOf("acc-a"); ok {
		t.Fatalf("ActiveOf(acc-a) still present after release")
	}
	if _, err := r.Claim("acc-b", "SOLO", 21); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("claim during cooldown error = %v, want ErrCooldown", err)
	}
}

func TestSweepCooldownAllowsReclaim(t *testing.T) {
	r := newLoginRegistry()
	mustClaim(t, r, "acc-a", "solo", 10)
	if _, err := r.Release("acc-a", 20); err != nil {
		t.Fatalf("Release(acc-a, 20) failed: %v", err)
	}
	if swept := r.SweepCooldowns(29); len(swept) != 0 {
		t.Fatalf("SweepCooldowns(29) = %+v, want none", swept)
	}
	swept := r.SweepCooldowns(30)
	if len(swept) != 1 || swept[0].Identifier != "solo" || swept[0].FormerAccount != "acc-a" {
		t.Fatalf("SweepCooldowns(30) = %+v, want solo from acc-a", swept)
	}
	if again := r.SweepCooldowns(30); len(again) != 0 {
		t.Fatalf("second SweepCooldowns(30) = %+v, want none", again)
	}
	reclaimed := mustClaim(t, r, "acc-b", "solo", 30)
	if reclaimed.AccountID != "acc-b" || reclaimed.State != impl.IdentActive {
		t.Fatalf("reclaimed record = %+v, want active for acc-b", reclaimed)
	}
}

func TestResolveUnknownAndInvalid(t *testing.T) {
	r := newLoginRegistry()
	if _, err := r.Resolve("nobody", 5); !errors.Is(err, impl.ErrIdentifierNotFound) {
		t.Fatalf("unknown identifier error = %v, want ErrIdentifierNotFound", err)
	}
	if _, err := r.Resolve(" -_ ", 5); !errors.Is(err, impl.ErrInvalidIdentifier) {
		t.Fatalf("invalid identifier error = %v, want ErrInvalidIdentifier", err)
	}
}

func TestRenameValidation(t *testing.T) {
	r := newLoginRegistry()
	if _, err := r.Rename("acc-a", "anything", 5); !errors.Is(err, impl.ErrNoActiveIdentifier) {
		t.Fatalf("rename without active error = %v, want ErrNoActiveIdentifier", err)
	}
	mustClaim(t, r, "acc-a", "alice", 6)
	if _, err := r.Rename("acc-a", "ALICE", 7); !errors.Is(err, impl.ErrSameIdentifier) {
		t.Fatalf("rename to same identifier error = %v, want ErrSameIdentifier", err)
	}
	mustClaim(t, r, "acc-b", "bob", 8)
	if _, err := r.Rename("acc-a", "bob", 9); !errors.Is(err, impl.ErrIdentifierTaken) {
		t.Fatalf("rename onto active identifier error = %v, want ErrIdentifierTaken", err)
	}
	if _, err := r.Release("acc-b", 20); err != nil {
		t.Fatalf("Release(acc-b, 20) failed: %v", err)
	}
	if _, err := r.Rename("acc-a", "bob", 21); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("rename onto cooling identifier error = %v, want ErrCooldown", err)
	}
}

func TestAliasChainLimit(t *testing.T) {
	r := impl.NewLoginIdentifierRegistry(impl.LoginConfig{
		MaxIdentifiers:       16,
		MaxAliasesPerAccount: 2,
		CooldownTicks:        10,
		MaxRetentionTicks:    20,
	})
	mustClaim(t, r, "acc-a", "alpha", 5)
	mustRename(t, r, "acc-a", "beta", 6)
	mustRename(t, r, "acc-a", "gamma", 7)
	if _, err := r.Rename("acc-a", "delta", 8); !errors.Is(err, impl.ErrAliasLimit) {
		t.Fatalf("third rename error = %v, want ErrAliasLimit", err)
	}
	active, ok := r.ActiveOf("acc-a")
	if !ok || active.Identifier != "gamma" {
		t.Fatalf("active after rejected rename = %+v, %v; want gamma", active, ok)
	}
	if aliases := r.Aliases("acc-a"); len(aliases) != 2 {
		t.Fatalf("aliases after rejected rename = %+v, want two", aliases)
	}
}

func TestAliasesSortedByKey(t *testing.T) {
	r := newLoginRegistry()
	mustClaim(t, r, "acc-a", "zulu", 5)
	mustRename(t, r, "acc-a", "mid", 6)
	mustRename(t, r, "acc-a", "alpha", 7)
	aliases := r.Aliases("acc-a")
	if len(aliases) != 2 {
		t.Fatalf("aliases = %+v, want two", aliases)
	}
	if aliases[0].Identifier != "mid" || aliases[1].Identifier != "zulu" {
		t.Fatalf("alias order = %+v, want mid then zulu", aliases)
	}
}

func TestConcurrentClaimSingleWinner(t *testing.T) {
	r := newLoginRegistry()
	const workers = 12
	var wg sync.WaitGroup
	errs := make([]error, workers)
	accounts := make([]string, workers)
	for i := 0; i < workers; i++ {
		accounts[i] = "acc-" + string(rune('a'+i))
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, errs[index] = r.Claim(accounts[index], "Team_Shared", 5)
		}(i)
	}
	wg.Wait()
	winners := 0
	winner := ""
	for i, err := range errs {
		if err == nil {
			winners++
			winner = accounts[i]
			continue
		}
		if !errors.Is(err, impl.ErrIdentifierTaken) {
			t.Fatalf("concurrent claim error = %v, want ErrIdentifierTaken", err)
		}
	}
	if winners != 1 {
		t.Fatalf("winners = %d, want exactly 1", winners)
	}
	active, ok := r.ActiveOf(winner)
	if !ok || active.Identifier != "team-shared" {
		t.Fatalf("winner active = %+v, %v; want team-shared", active, ok)
	}
}

func TestIdentifierLimit(t *testing.T) {
	r := impl.NewLoginIdentifierRegistry(impl.LoginConfig{
		MaxIdentifiers:       2,
		MaxAliasesPerAccount: 4,
		CooldownTicks:        10,
		MaxRetentionTicks:    20,
	})
	mustClaim(t, r, "acc-a", "one", 5)
	mustClaim(t, r, "acc-b", "two", 6)
	if _, err := r.Claim("acc-c", "three", 7); !errors.Is(err, impl.ErrIdentifierLimit) {
		t.Fatalf("identifier over limit error = %v, want ErrIdentifierLimit", err)
	}
}

func TestReclaimAfterCooldown(t *testing.T) {
	r := newLoginRegistry()
	mustClaim(t, r, "acc-a", "solo", 10)
	if _, err := r.Release("acc-a", 20); err != nil {
		t.Fatalf("Release(acc-a, 20) failed: %v", err)
	}
	if swept := r.SweepCooldowns(30); len(swept) != 1 {
		t.Fatalf("SweepCooldowns(30) = %+v, want one", swept)
	}
	reclaimed := mustClaim(t, r, "acc-a", "solo", 30)
	if reclaimed.State != impl.IdentActive || reclaimed.CooldownUntil != 0 {
		t.Fatalf("reclaimed record = %+v, want active without cooldown", reclaimed)
	}
}

func TestSnapshotRestoreKeepsAliasesAndCooldowns(t *testing.T) {
	cfg := impl.LoginConfig{
		MaxIdentifiers:       16,
		MaxAliasesPerAccount: 4,
		CooldownTicks:        10,
		MaxRetentionTicks:    20,
	}
	r := impl.NewLoginIdentifierRegistry(cfg)
	mustClaim(t, r, "acc-a", "first", 5)
	mustRename(t, r, "acc-a", "second", 6)
	mustClaim(t, r, "acc-b", "third", 10)
	if _, err := r.Release("acc-b", 30); err != nil {
		t.Fatalf("Release(acc-b, 30) failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewLoginIdentifierRegistry(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	active, ok := restored.ActiveOf("acc-a")
	if !ok || active.Identifier != "second" {
		t.Fatalf("restored active = %+v, %v; want second", active, ok)
	}
	aliases := restored.Aliases("acc-a")
	if len(aliases) != 1 || aliases[0].Identifier != "first" {
		t.Fatalf("restored aliases = %+v, want first", aliases)
	}
	if _, err := restored.Claim("acc-c", "third", 35); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("restored cooldown claim error = %v, want ErrCooldown", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if active, ok := restored.ActiveOf("acc-a"); !ok || active.Identifier != "second" {
		t.Fatalf("active after bad restore = %+v, %v; want second", active, ok)
	}
}
