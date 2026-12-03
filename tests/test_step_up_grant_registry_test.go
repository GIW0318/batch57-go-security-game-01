package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-18"
)

var grantNow = time.Date(2026, 6, 5, 9, 0, 0, 0, time.UTC)

func newGrantRegistry() *impl.StepUpGrantRegistry {
	r := impl.NewStepUpGrantRegistry(impl.GrantConfig{
		MaxSessions:         6,
		MaxStrength:         3,
		MinGrantStrength:    2,
		MaxUnusedPerSession: 3,
		GrantWindow:         10 * time.Minute,
	})
	r.SetNow(grantNow)
	return r
}

func openSession(t *testing.T, r *impl.StepUpGrantRegistry, sessionID, userID string) impl.Session {
	t.Helper()
	session, err := r.OpenSession(sessionID, userID)
	if err != nil {
		t.Fatalf("OpenSession(%q, %q) failed: %v", sessionID, userID, err)
	}
	return session
}

func raiseAssurance(t *testing.T, r *impl.StepUpGrantRegistry, sessionID string, strength int) impl.Session {
	t.Helper()
	session, err := r.RaiseAssurance(sessionID, strength)
	if err != nil {
		t.Fatalf("RaiseAssurance(%q, %d) failed: %v", sessionID, strength, err)
	}
	return session
}

func issueGrant(t *testing.T, r *impl.StepUpGrantRegistry, sessionID, category, targetID string) impl.Grant {
	t.Helper()
	grant, err := r.IssueGrant(sessionID, category, targetID)
	if err != nil {
		t.Fatalf("IssueGrant(%q, %q, %q) failed: %v", sessionID, category, targetID, err)
	}
	return grant
}

func TestOpenSessionValidation(t *testing.T) {
	r := newGrantRegistry()
	if _, err := r.OpenSession("  ", "u-1"); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank session error = %v, want ErrInvalidSession", err)
	}
	if _, err := r.OpenSession("s-1", "  "); !errors.Is(err, impl.ErrInvalidUser) {
		t.Fatalf("blank user error = %v, want ErrInvalidUser", err)
	}
	session := openSession(t, r, "s-1", "u-1")
	if session.UserID != "u-1" || session.Strength != 0 || session.ContextVersion != 1 {
		t.Fatalf("session = %+v, want fresh session at context version 1", session)
	}
	if !session.OpenedAt.Equal(grantNow) {
		t.Fatalf("session opened at = %v, want %v", session.OpenedAt, grantNow)
	}
	if _, err := r.OpenSession("s-1", "u-2"); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
	if got, ok := r.SessionOf("s-1"); !ok || got.UserID != "u-1" {
		t.Fatalf("SessionOf = %+v, %v; want u-1", got, ok)
	}
	limited := impl.NewStepUpGrantRegistry(impl.GrantConfig{
		MaxSessions: 1, MaxStrength: 3, MinGrantStrength: 2, MaxUnusedPerSession: 3, GrantWindow: time.Minute,
	})
	limited.SetNow(grantNow)
	openSession(t, limited, "s-1", "u-1")
	if _, err := limited.OpenSession("s-2", "u-2"); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("session over limit error = %v, want ErrSessionLimit", err)
	}
}

func TestRaiseAssurance(t *testing.T) {
	r := newGrantRegistry()
	if _, err := r.RaiseAssurance("s-missing", 2); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session error = %v, want ErrSessionNotFound", err)
	}
	openSession(t, r, "s-1", "u-1")
	if _, err := r.RaiseAssurance("s-1", 0); !errors.Is(err, impl.ErrStrengthRange) {
		t.Fatalf("zero strength error = %v, want ErrStrengthRange", err)
	}
	if _, err := r.RaiseAssurance("s-1", 4); !errors.Is(err, impl.ErrStrengthRange) {
		t.Fatalf("oversized strength error = %v, want ErrStrengthRange", err)
	}
	raised := raiseAssurance(t, r, "s-1", 2)
	if raised.Strength != 2 {
		t.Fatalf("raised session = %+v, want strength 2", raised)
	}
	if _, err := r.RaiseAssurance("s-1", 1); !errors.Is(err, impl.ErrStrengthDown) {
		t.Fatalf("downgrade error = %v, want ErrStrengthDown", err)
	}
	raised = raiseAssurance(t, r, "s-1", 3)
	if raised.Strength != 3 {
		t.Fatalf("raised session = %+v, want strength 3", raised)
	}
}

func TestIssueGrantValidation(t *testing.T) {
	r := newGrantRegistry()
	if _, err := r.IssueGrant("s-missing", "transfer", "acct-1"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session error = %v, want ErrSessionNotFound", err)
	}
	openSession(t, r, "s-1", "u-1")
	if _, err := r.IssueGrant("s-1", "  ", "acct-1"); !errors.Is(err, impl.ErrInvalidAction) {
		t.Fatalf("blank category error = %v, want ErrInvalidAction", err)
	}
	if _, err := r.IssueGrant("s-1", "transfer", "  "); !errors.Is(err, impl.ErrInvalidAction) {
		t.Fatalf("blank target error = %v, want ErrInvalidAction", err)
	}
	raiseAssurance(t, r, "s-1", 1)
	if _, err := r.IssueGrant("s-1", "transfer", "acct-1"); !errors.Is(err, impl.ErrAssuranceLow) {
		t.Fatalf("low assurance error = %v, want ErrAssuranceLow", err)
	}
	raiseAssurance(t, r, "s-1", 2)
	target, err := r.DescribeAction("transfer", "acct-1")
	if err != nil {
		t.Fatalf("DescribeAction failed: %v", err)
	}
	grant := issueGrant(t, r, "s-1", "transfer", "acct-1")
	if grant.State != impl.GrantPending || grant.SessionID != "s-1" || grant.UserID != "u-1" {
		t.Fatalf("grant = %+v, want pending grant for u-1", grant)
	}
	if grant.Digest == "" || grant.Digest != target.Digest {
		t.Fatalf("grant digest = %q, want %q", grant.Digest, target.Digest)
	}
	if grant.ContextVersion != 1 || !grant.IssuedAt.Equal(grantNow) {
		t.Fatalf("grant = %+v, want context version 1 issued now", grant)
	}
	if !grant.ExpiresAt.Equal(grantNow.Add(10 * time.Minute)) {
		t.Fatalf("grant expiry = %v, want window end", grant.ExpiresAt)
	}
}

func TestIssueGrantPendingLimit(t *testing.T) {
	r := newGrantRegistry()
	openSession(t, r, "s-1", "u-1")
	raiseAssurance(t, r, "s-1", 2)
	first := issueGrant(t, r, "s-1", "transfer", "acct-1")
	issueGrant(t, r, "s-1", "transfer", "acct-2")
	issueGrant(t, r, "s-1", "transfer", "acct-3")
	if _, err := r.IssueGrant("s-1", "transfer", "acct-4"); !errors.Is(err, impl.ErrGrantLimit) {
		t.Fatalf("pending over limit error = %v, want ErrGrantLimit", err)
	}
	if got, ok := r.GrantStateOf(first.ID); !ok || got.State != impl.GrantPending {
		t.Fatalf("first grant = %+v, %v; want still pending", got, ok)
	}
	if got := len(r.UnusedGrants("u-1")); got != 3 {
		t.Fatalf("unused grants = %d, want 3", got)
	}
}

func TestUseGrantSuccess(t *testing.T) {
	r := newGrantRegistry()
	openSession(t, r, "s-1", "u-1")
	raiseAssurance(t, r, "s-1", 2)
	grant := issueGrant(t, r, "s-1", "transfer", "acct-1")
	use, err := r.UseGrant("s-1", "transfer", "acct-1")
	if err != nil {
		t.Fatalf("UseGrant failed: %v", err)
	}
	if use.GrantID != grant.ID || use.Category != "transfer" || use.TargetID != "acct-1" {
		t.Fatalf("grant use = %+v, want consumed grant identity", use)
	}
	if !use.UsedAt.Equal(grantNow) {
		t.Fatalf("used at = %v, want %v", use.UsedAt, grantNow)
	}
	stored, ok := r.GrantStateOf(grant.ID)
	if !ok || stored.State != impl.GrantUsed || !stored.UsedAt.Equal(grantNow) {
		t.Fatalf("stored grant = %+v, %v; want used", stored, ok)
	}
	if _, err := r.UseGrant("s-1", "transfer", "acct-1"); !errors.Is(err, impl.ErrGrantUsed) {
		t.Fatalf("second use error = %v, want ErrGrantUsed", err)
	}
}

func TestUseGrantWrongTargetKeepsPending(t *testing.T) {
	r := newGrantRegistry()
	openSession(t, r, "s-1", "u-1")
	raiseAssurance(t, r, "s-1", 2)
	grant := issueGrant(t, r, "s-1", "transfer", "acct-1")
	if _, err := r.UseGrant("s-1", "transfer", "acct-2"); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("wrong target error = %v, want ErrDigestMismatch", err)
	}
	stored, ok := r.GrantStateOf(grant.ID)
	if !ok || stored.State != impl.GrantPending {
		t.Fatalf("grant after mismatch = %+v, %v; want still pending", stored, ok)
	}
	if _, err := r.UseGrant("s-1", "transfer", "acct-1"); err != nil {
		t.Fatalf("correct use after mismatch failed: %v", err)
	}
}

func TestUseGrantWithoutGrant(t *testing.T) {
	r := newGrantRegistry()
	if _, err := r.UseGrant("s-missing", "transfer", "acct-1"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session error = %v, want ErrSessionNotFound", err)
	}
	openSession(t, r, "s-1", "u-1")
	raiseAssurance(t, r, "s-1", 2)
	if _, err := r.UseGrant("s-1", "transfer", "acct-1"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("missing grant error = %v, want ErrGrantNotFound", err)
	}
}

func TestConcurrentUseSingleWinner(t *testing.T) {
	r := newGrantRegistry()
	openSession(t, r, "s-1", "u-1")
	raiseAssurance(t, r, "s-1", 2)
	grant := issueGrant(t, r, "s-1", "transfer", "acct-1")
	const workers = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	used := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.UseGrant("s-1", "transfer", "acct-1")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				success++
			case errors.Is(err, impl.ErrGrantUsed):
				used++
			}
		}()
	}
	wg.Wait()
	if success != 1 || used != workers-1 {
		t.Fatalf("use results = %d success, %d used; want 1 and %d", success, used, workers-1)
	}
	stored, ok := r.GrantStateOf(grant.ID)
	if !ok || stored.State != impl.GrantUsed {
		t.Fatalf("grant after concurrent use = %+v, %v; want used", stored, ok)
	}
}

func TestRevokeGrantTerminalAndIdempotent(t *testing.T) {
	r := newGrantRegistry()
	openSession(t, r, "s-1", "u-1")
	raiseAssurance(t, r, "s-1", 2)
	grant := issueGrant(t, r, "s-1", "transfer", "acct-1")
	revoked, err := r.RevokeGrant(grant.ID)
	if err != nil {
		t.Fatalf("RevokeGrant failed: %v", err)
	}
	if revoked.State != impl.GrantRevoked || !revoked.RevokedAt.Equal(grantNow) {
		t.Fatalf("revoked grant = %+v, want revoked at now", revoked)
	}
	again, err := r.RevokeGrant(grant.ID)
	if err != nil {
		t.Fatalf("second RevokeGrant failed: %v", err)
	}
	if again.State != impl.GrantRevoked || !again.RevokedAt.Equal(revoked.RevokedAt) {
		t.Fatalf("second revoke = %+v, want same record", again)
	}
	if _, err := r.UseGrant("s-1", "transfer", "acct-1"); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("use after revoke error = %v, want ErrGrantRevoked", err)
	}
	usedGrant := issueGrant(t, r, "s-1", "transfer", "acct-2")
	if _, err := r.UseGrant("s-1", "transfer", "acct-2"); err != nil {
		t.Fatalf("use before revoke failed: %v", err)
	}
	if _, err := r.RevokeGrant(usedGrant.ID); !errors.Is(err, impl.ErrGrantState) {
		t.Fatalf("revoke used grant error = %v, want ErrGrantState", err)
	}
}

func TestRevokeSessionGrants(t *testing.T) {
	r := newGrantRegistry()
	openSession(t, r, "s-1", "u-1")
	openSession(t, r, "s-2", "u-2")
	raiseAssurance(t, r, "s-1", 2)
	raiseAssurance(t, r, "s-2", 2)
	issueGrant(t, r, "s-1", "transfer", "acct-1")
	issueGrant(t, r, "s-1", "transfer", "acct-2")
	issueGrant(t, r, "s-2", "transfer", "acct-3")
	revoked, err := r.RevokeSessionGrants("s-1")
	if err != nil {
		t.Fatalf("RevokeSessionGrants failed: %v", err)
	}
	if len(revoked) != 2 {
		t.Fatalf("revoked grants = %d, want 2", len(revoked))
	}
	for _, grant := range revoked {
		if grant.State != impl.GrantRevoked || grant.RevokedAt.IsZero() {
			t.Fatalf("revoked grant = %+v, want revoked record", grant)
		}
	}
	if got := len(r.UnusedGrants("u-1")); got != 0 {
		t.Fatalf("unused grants for u-1 = %d, want 0", got)
	}
	if got := len(r.UnusedGrants("u-2")); got != 1 {
		t.Fatalf("unused grants for u-2 = %d, want 1", got)
	}
	if _, err := r.RevokeSessionGrants("s-missing"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session error = %v, want ErrSessionNotFound", err)
	}
}

func TestChangeContextVersion(t *testing.T) {
	r := newGrantRegistry()
	openSession(t, r, "s-1", "u-1")
	raiseAssurance(t, r, "s-1", 2)
	issueGrant(t, r, "s-1", "transfer", "acct-1")
	changed, err := r.ChangeContext("s-1")
	if err != nil {
		t.Fatalf("ChangeContext failed: %v", err)
	}
	if changed.ContextVersion != 2 {
		t.Fatalf("context version = %d, want 2", changed.ContextVersion)
	}
	grant := issueGrant(t, r, "s-1", "transfer", "acct-2")
	if grant.ContextVersion != 2 {
		t.Fatalf("new grant context version = %d, want 2", grant.ContextVersion)
	}
	if _, err := r.ChangeContext("s-missing"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown context change error = %v, want ErrSessionNotFound", err)
	}
}

func TestSweepExpired(t *testing.T) {
	r := newGrantRegistry()
	openSession(t, r, "s-1", "u-1")
	raiseAssurance(t, r, "s-1", 2)
	first := issueGrant(t, r, "s-1", "transfer", "acct-1")
	second := issueGrant(t, r, "s-1", "transfer", "acct-2")
	r.SetNow(grantNow.Add(10 * time.Minute))
	if got := r.SweepExpired(); got != 2 {
		t.Fatalf("swept grants = %d, want 2", got)
	}
	for _, id := range []string{first.ID, second.ID} {
		stored, ok := r.GrantStateOf(id)
		if !ok || stored.State != impl.GrantExpired {
			t.Fatalf("grant %q = %+v, %v; want expired", id, stored, ok)
		}
	}
	if got := len(r.UnusedGrants("u-1")); got != 0 {
		t.Fatalf("unused grants after sweep = %d, want 0", got)
	}
	if got := r.SweepExpired(); got != 0 {
		t.Fatalf("second sweep = %d, want 0", got)
	}
}

func TestUnusedGrantsSortedPerUser(t *testing.T) {
	r := newGrantRegistry()
	openSession(t, r, "s-1", "u-1")
	openSession(t, r, "s-2", "u-1")
	openSession(t, r, "s-3", "u-2")
	for _, id := range []string{"s-1", "s-2", "s-3"} {
		raiseAssurance(t, r, id, 2)
	}
	issueGrant(t, r, "s-1", "transfer", "acct-1")
	issueGrant(t, r, "s-2", "transfer", "acct-2")
	issueGrant(t, r, "s-3", "transfer", "acct-3")
	grants := r.UnusedGrants("u-1")
	if len(grants) != 2 {
		t.Fatalf("unused grants = %d, want 2", len(grants))
	}
	if grants[0].ID >= grants[1].ID {
		t.Fatalf("unused grants not sorted: %q then %q", grants[0].ID, grants[1].ID)
	}
	for _, grant := range grants {
		if grant.UserID != "u-1" || grant.State != impl.GrantPending {
			t.Fatalf("unused grant = %+v, want pending grant of u-1", grant)
		}
	}
	if got := len(r.UnusedGrants("u-2")); got != 1 {
		t.Fatalf("unused grants for u-2 = %d, want 1", got)
	}
}

func TestSnapshotRestorePendingGrant(t *testing.T) {
	r := newGrantRegistry()
	openSession(t, r, "s-1", "u-1")
	raiseAssurance(t, r, "s-1", 2)
	grant := issueGrant(t, r, "s-1", "transfer", "acct-1")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGrantRegistry()
	restored.SetNow(grantNow.Add(48 * time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.GrantStateOf(grant.ID)
	if !ok || stored.State != impl.GrantPending {
		t.Fatalf("restored grant = %+v, %v; want pending", stored, ok)
	}
	if _, ok := restored.SessionOf("s-1"); !ok {
		t.Fatalf("restored session missing")
	}
	if _, err := restored.UseGrant("s-1", "transfer", "acct-1"); err != nil {
		t.Fatalf("use restored grant failed: %v", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
}

func TestDescribeActionDeterminism(t *testing.T) {
	r := newGrantRegistry()
	first, err := r.DescribeAction("transfer", "acct-1")
	if err != nil {
		t.Fatalf("DescribeAction failed: %v", err)
	}
	second, err := r.DescribeAction("transfer", "acct-1")
	if err != nil {
		t.Fatalf("repeat DescribeAction failed: %v", err)
	}
	if first.Digest == "" || first.Digest != second.Digest {
		t.Fatalf("digests = %q, %q; want stable non-empty digest", first.Digest, second.Digest)
	}
	other, err := r.DescribeAction("transfer", "acct-2")
	if err != nil {
		t.Fatalf("other DescribeAction failed: %v", err)
	}
	if other.Digest == first.Digest {
		t.Fatalf("different targets share digest %q", first.Digest)
	}
	if _, err := r.DescribeAction("  ", "acct-1"); !errors.Is(err, impl.ErrInvalidAction) {
		t.Fatalf("blank category error = %v, want ErrInvalidAction", err)
	}
}
