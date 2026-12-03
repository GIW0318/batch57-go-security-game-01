package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-15"
)

var authBase = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

func freshnessConfig(maxSessions, maxRules int) impl.FreshnessConfig {
	return impl.FreshnessConfig{
		MaxSessions:       maxSessions,
		MaxRules:          maxRules,
		ReauthSkew:        30 * time.Second,
		MaxReauthAttempts: 3,
		MaxReauthExtend:   24 * time.Hour,
		MaxSessionAge:     72 * time.Hour,
	}
}

func newGate() *impl.AuthFreshnessGate {
	return impl.NewAuthFreshnessGate(freshnessConfig(8, 4))
}

func mustRule(t *testing.T, g *impl.AuthFreshnessGate, category string, maxAge time.Duration, minStrength int) impl.OperationAgeRule {
	t.Helper()
	rule, err := g.RegisterRule(impl.OperationAgeRule{Category: category, MaxAge: maxAge, MinStrength: minStrength})
	if err != nil {
		t.Fatalf("RegisterRule(%q, %v, %d) failed: %v", category, maxAge, minStrength, err)
	}
	return rule
}

func mustSession(t *testing.T, g *impl.AuthFreshnessGate, sessionID, userID string, authAt time.Time, strength int) impl.AuthRecord {
	t.Helper()
	record, err := g.RegisterSession(sessionID, userID, authAt, strength)
	if err != nil {
		t.Fatalf("RegisterSession(%q, %q, %v, %d) failed: %v", sessionID, userID, authAt, strength, err)
	}
	return record
}

func mustBeginReauth(t *testing.T, g *impl.AuthFreshnessGate, sessionID string, now time.Time) impl.ReauthTicket {
	t.Helper()
	ticket, err := g.BeginReauth(sessionID, now)
	if err != nil {
		t.Fatalf("BeginReauth(%q) failed: %v", sessionID, err)
	}
	return ticket
}

func TestRegisterRuleAndSessionValidation(t *testing.T) {
	g := newGate()
	if got := g.Config(); got.MaxSessions != 8 || got.MaxRules != 4 || got.MaxReauthAttempts != 3 {
		t.Fatalf("Config() = %+v, want 8/4/3", got)
	}
	if _, err := g.RegisterRule(impl.OperationAgeRule{Category: "", MaxAge: time.Hour, MinStrength: 1}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("blank category error = %v, want ErrInvalidRule", err)
	}
	if _, err := g.RegisterRule(impl.OperationAgeRule{Category: "write", MaxAge: 0, MinStrength: 1}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("zero max age error = %v, want ErrInvalidRule", err)
	}
	if _, err := g.RegisterRule(impl.OperationAgeRule{Category: "write", MaxAge: -time.Hour, MinStrength: 1}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("negative max age error = %v, want ErrInvalidRule", err)
	}
	if _, err := g.RegisterRule(impl.OperationAgeRule{Category: "write", MaxAge: time.Hour, MinStrength: 0}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("zero strength error = %v, want ErrInvalidRule", err)
	}
	if _, err := g.RegisterRule(impl.OperationAgeRule{Category: "write", MaxAge: time.Hour, MinStrength: 4}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("oversized strength error = %v, want ErrInvalidRule", err)
	}
	rule := mustRule(t, g, "write", time.Hour, 1)
	if rule.Category != "write" || rule.MaxAge != time.Hour || rule.MinStrength != 1 {
		t.Fatalf("rule = %+v, want write/1h/1", rule)
	}
	if _, err := g.RegisterRule(impl.OperationAgeRule{Category: "write", MaxAge: time.Hour, MinStrength: 1}); !errors.Is(err, impl.ErrRuleExists) {
		t.Fatalf("duplicate rule error = %v, want ErrRuleExists", err)
	}
	limitedRules := impl.NewAuthFreshnessGate(freshnessConfig(8, 1))
	mustRule(t, limitedRules, "one", time.Hour, 1)
	if _, err := limitedRules.RegisterRule(impl.OperationAgeRule{Category: "two", MaxAge: time.Hour, MinStrength: 1}); !errors.Is(err, impl.ErrRuleLimit) {
		t.Fatalf("second rule error = %v, want ErrRuleLimit", err)
	}

	if _, err := g.RegisterSession("", "u1", authBase, 1); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank session error = %v, want ErrInvalidSession", err)
	}
	if _, err := g.RegisterSession("s1", "", authBase, 1); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank user error = %v, want ErrInvalidSession", err)
	}
	if _, err := g.RegisterSession("s1", "u1", time.Time{}, 1); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("zero auth time error = %v, want ErrInvalidSession", err)
	}
	if _, err := g.RegisterSession("s1", "u1", authBase, 0); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("zero strength error = %v, want ErrInvalidSession", err)
	}
	if _, err := g.RegisterSession("s1", "u1", authBase, 4); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("oversized strength error = %v, want ErrInvalidSession", err)
	}
	mustSession(t, g, "s1", "u1", authBase, 1)
	if _, err := g.RegisterSession("s1", "u1", authBase, 1); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
	limitedSessions := impl.NewAuthFreshnessGate(freshnessConfig(1, 4))
	mustSession(t, limitedSessions, "only", "u1", authBase, 1)
	if _, err := limitedSessions.RegisterSession("second", "u1", authBase, 1); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("second session error = %v, want ErrSessionLimit", err)
	}
}

func TestCheckFreshWithinMaxAge(t *testing.T) {
	g := newGate()
	mustRule(t, g, "profile.read", 4*time.Hour, 1)
	mustSession(t, g, "s1", "u1", authBase, 1)
	now := authBase.Add(30 * time.Minute)
	verdict, err := g.Check("s1", "profile.read", now)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !verdict.Fresh || verdict.State != impl.FreshnessFresh {
		t.Fatalf("verdict = %+v, want fresh", verdict)
	}
	if verdict.AuthAge != 30*time.Minute {
		t.Fatalf("auth age = %v, want 30m", verdict.AuthAge)
	}
	if !verdict.Deadline.Equal(authBase.Add(4 * time.Hour)) {
		t.Fatalf("deadline = %v, want %v", verdict.Deadline, authBase.Add(4*time.Hour))
	}
	if verdict.NeedReauth || verdict.Reason != "" {
		t.Fatalf("verdict = %+v, want no reauth needed", verdict)
	}
}

func TestCheckAgingNearExpiry(t *testing.T) {
	g := newGate()
	mustRule(t, g, "profile.read", 4*time.Hour, 1)
	mustSession(t, g, "s1", "u1", authBase, 1)
	verdict, err := g.Check("s1", "profile.read", authBase.Add(3*time.Hour+30*time.Minute))
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !verdict.Fresh || verdict.State != impl.FreshnessAging {
		t.Fatalf("verdict = %+v, want fresh but aging", verdict)
	}
	if verdict.AuthAge != 3*time.Hour+30*time.Minute {
		t.Fatalf("auth age = %v, want 3h30m", verdict.AuthAge)
	}
}

func TestCheckExpiredAndUnknownSession(t *testing.T) {
	g := newGate()
	mustRule(t, g, "profile.read", 4*time.Hour, 1)
	mustSession(t, g, "s1", "u1", authBase, 1)
	now := authBase.Add(5 * time.Hour)
	verdict, err := g.Check("s1", "profile.read", now)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if verdict.Fresh || verdict.State != impl.FreshnessExpired || !verdict.NeedReauth {
		t.Fatalf("expired verdict = %+v, want expired needing reauth", verdict)
	}
	if verdict.Reason != impl.ReasonExpired {
		t.Fatalf("expired reason = %q, want %q", verdict.Reason, impl.ReasonExpired)
	}
	if verdict.AuthAge != 5*time.Hour {
		t.Fatalf("auth age = %v, want 5h", verdict.AuthAge)
	}
	if _, err := g.Check("missing", "profile.read", now); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session error = %v, want ErrSessionNotFound", err)
	}
}

func TestCheckInsufficientStrength(t *testing.T) {
	g := newGate()
	mustRule(t, g, "credential.change", 4*time.Hour, 2)
	mustSession(t, g, "s1", "u1", authBase, 1)
	verdict, err := g.Check("s1", "credential.change", authBase.Add(time.Hour))
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if verdict.Fresh || !verdict.NeedReauth {
		t.Fatalf("verdict = %+v, want not fresh", verdict)
	}
	if verdict.Reason != impl.ReasonStrength {
		t.Fatalf("reason = %q, want %q", verdict.Reason, impl.ReasonStrength)
	}
}

func TestReauthCompletesAndRefreshes(t *testing.T) {
	g := newGate()
	mustRule(t, g, "credential.change", 4*time.Hour, 1)
	mustSession(t, g, "s1", "u1", authBase, 1)
	now := authBase.Add(6 * time.Hour)
	before, err := g.Check("s1", "credential.change", now)
	if err != nil {
		t.Fatalf("Check before reauth failed: %v", err)
	}
	if before.Fresh {
		t.Fatalf("verdict before reauth = %+v, want expired", before)
	}
	ticket := mustBeginReauth(t, g, "s1", now)
	if ticket.ID == "" || ticket.State != impl.TicketPending || ticket.SessionID != "s1" {
		t.Fatalf("ticket = %+v, want pending for s1", ticket)
	}
	during, err := g.Check("s1", "credential.change", now)
	if err != nil {
		t.Fatalf("Check during reauth failed: %v", err)
	}
	if during.Fresh || during.State != impl.FreshnessReauth || during.Reason != impl.ReasonReauthInProgress {
		t.Fatalf("verdict during reauth = %+v, want reauth_in_progress", during)
	}
	record, err := g.CompleteReauth(ticket.ID, now, 2)
	if err != nil {
		t.Fatalf("CompleteReauth failed: %v", err)
	}
	if !record.AuthAt.Equal(now) || record.Strength != 2 || record.ReauthCount != 1 {
		t.Fatalf("record after reauth = %+v, want auth at now strength 2", record)
	}
	after, err := g.Check("s1", "credential.change", now)
	if err != nil {
		t.Fatalf("Check after reauth failed: %v", err)
	}
	if !after.Fresh || after.AuthAge != 0 {
		t.Fatalf("verdict after reauth = %+v, want fresh at age 0", after)
	}
}

func TestReauthRefreshIsCapped(t *testing.T) {
	cfg := freshnessConfig(8, 4)
	cfg.MaxReauthExtend = 2 * time.Hour
	g := impl.NewAuthFreshnessGate(cfg)
	mustRule(t, g, "profile.read", 4*time.Hour, 1)
	mustSession(t, g, "s1", "u1", authBase, 1)
	now := authBase.Add(10 * time.Hour)
	ticket := mustBeginReauth(t, g, "s1", now)
	record, err := g.CompleteReauth(ticket.ID, now, 1)
	if err != nil {
		t.Fatalf("CompleteReauth failed: %v", err)
	}
	want := authBase.Add(2 * time.Hour)
	if !record.AuthAt.Equal(want) {
		t.Fatalf("refreshed auth time = %v, want capped %v", record.AuthAt, want)
	}
	verdict, err := g.Check("s1", "profile.read", now)
	if err != nil {
		t.Fatalf("Check after capped reauth failed: %v", err)
	}
	if verdict.Fresh || verdict.AuthAge != 8*time.Hour {
		t.Fatalf("verdict after capped reauth = %+v, want expired at 8h", verdict)
	}
}

func TestFailedReauthKeepsOldAuthTime(t *testing.T) {
	g := newGate()
	mustRule(t, g, "profile.read", 4*time.Hour, 1)
	mustSession(t, g, "s1", "u1", authBase, 1)
	now := authBase.Add(6 * time.Hour)
	ticket := mustBeginReauth(t, g, "s1", now)
	record, err := g.FailReauth(ticket.ID, now)
	if err != nil {
		t.Fatalf("FailReauth failed: %v", err)
	}
	if !record.AuthAt.Equal(authBase) || record.ReauthCount != 0 || record.Attempts != 1 {
		t.Fatalf("record after failed reauth = %+v, want old auth time", record)
	}
	verdict, err := g.Check("s1", "profile.read", now)
	if err != nil {
		t.Fatalf("Check after failed reauth failed: %v", err)
	}
	if verdict.Fresh || verdict.AuthAge != 6*time.Hour {
		t.Fatalf("verdict after failed reauth = %+v, want still expired", verdict)
	}
	if _, err := g.CompleteReauth(ticket.ID, now, 1); !errors.Is(err, impl.ErrReauthNotFound) {
		t.Fatalf("complete finished ticket error = %v, want ErrReauthNotFound", err)
	}
}

func TestReauthAttemptLimit(t *testing.T) {
	cfg := freshnessConfig(8, 4)
	cfg.MaxReauthAttempts = 1
	g := impl.NewAuthFreshnessGate(cfg)
	mustRule(t, g, "profile.read", 4*time.Hour, 1)
	mustSession(t, g, "s1", "u1", authBase, 1)
	now := authBase.Add(6 * time.Hour)
	ticket := mustBeginReauth(t, g, "s1", now)
	if _, err := g.FailReauth(ticket.ID, now); err != nil {
		t.Fatalf("FailReauth failed: %v", err)
	}
	if _, err := g.BeginReauth("s1", now); !errors.Is(err, impl.ErrReauthLimit) {
		t.Fatalf("second BeginReauth error = %v, want ErrReauthLimit", err)
	}
}

func TestFutureAuthBeyondToleranceRejected(t *testing.T) {
	g := newGate()
	mustRule(t, g, "profile.read", 4*time.Hour, 1)
	mustSession(t, g, "s1", "u1", authBase.Add(2*time.Minute), 1)
	verdict, err := g.Check("s1", "profile.read", authBase)
	if !errors.Is(err, impl.ErrFutureAuth) {
		t.Fatalf("future auth error = %v, want ErrFutureAuth", err)
	}
	if verdict.Fresh {
		t.Fatalf("future auth verdict = %+v, want not fresh", verdict)
	}
}

func TestRevokeSession(t *testing.T) {
	g := newGate()
	mustRule(t, g, "profile.read", 4*time.Hour, 1)
	mustSession(t, g, "s1", "u1", authBase, 1)
	if err := g.RevokeSession("s1"); err != nil {
		t.Fatalf("RevokeSession failed: %v", err)
	}
	record, ok := g.Session("s1")
	if !ok || !record.Revoked {
		t.Fatalf("session after revoke = %+v, %v; want revoked", record, ok)
	}
	verdict, err := g.Check("s1", "profile.read", authBase.Add(time.Minute))
	if !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("check revoked session error = %v, want ErrSessionRevoked", err)
	}
	if verdict.Fresh || verdict.State != impl.FreshnessRevoked {
		t.Fatalf("revoked verdict = %+v, want revoked", verdict)
	}
	if _, err := g.BeginReauth("s1", authBase.Add(time.Minute)); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("begin reauth on revoked session error = %v, want ErrSessionRevoked", err)
	}
	if err := g.RevokeSession("s1"); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("second revoke error = %v, want ErrSessionRevoked", err)
	}
}

func TestPurgeExpiredSessions(t *testing.T) {
	g := newGate()
	mustSession(t, g, "old-u1", "u1", authBase.Add(-73*time.Hour), 1)
	mustSession(t, g, "young-u1", "u1", authBase.Add(-time.Hour), 1)
	mustSession(t, g, "revoked-u1", "u1", authBase.Add(-time.Hour), 1)
	mustSession(t, g, "old-u2", "u2", authBase.Add(-73*time.Hour), 1)
	if err := g.RevokeSession("revoked-u1"); err != nil {
		t.Fatalf("RevokeSession failed: %v", err)
	}
	removed := g.PurgeExpired("u1", authBase)
	want := []string{"old-u1", "revoked-u1"}
	if len(removed) != len(want) {
		t.Fatalf("removed = %v, want %v", removed, want)
	}
	for i := range want {
		if removed[i] != want[i] {
			t.Fatalf("removed = %v, want %v", removed, want)
		}
	}
	if _, ok := g.Session("old-u1"); ok {
		t.Fatalf("old session still present after purge")
	}
	if _, ok := g.Session("revoked-u1"); ok {
		t.Fatalf("revoked session still present after purge")
	}
	if _, ok := g.Session("young-u1"); !ok {
		t.Fatalf("young session removed by purge")
	}
	if _, ok := g.Session("old-u2"); !ok {
		t.Fatalf("other user's session removed by purge")
	}
}

func TestConcurrentBeginReauthOpensOneTicket(t *testing.T) {
	cfg := freshnessConfig(8, 4)
	cfg.MaxReauthAttempts = 8
	g := impl.NewAuthFreshnessGate(cfg)
	mustRule(t, g, "profile.read", 4*time.Hour, 1)
	mustSession(t, g, "s1", "u1", authBase, 1)
	now := authBase.Add(6 * time.Hour)
	const workers = 8
	var wg sync.WaitGroup
	tickets := make(chan impl.ReauthTicket, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticket, err := g.BeginReauth("s1", now)
			if err != nil {
				errs <- err
				return
			}
			tickets <- ticket
		}()
	}
	wg.Wait()
	close(tickets)
	close(errs)
	var winner impl.ReauthTicket
	wins := 0
	for ticket := range tickets {
		winner = ticket
		wins++
	}
	if wins != 1 {
		t.Fatalf("successful BeginReauth calls = %d, want 1", wins)
	}
	for err := range errs {
		if !errors.Is(err, impl.ErrReauthInFlight) {
			t.Fatalf("unexpected BeginReauth error: %v", err)
		}
	}
	verdict, err := g.Check("s1", "profile.read", now)
	if err != nil {
		t.Fatalf("Check during reauth failed: %v", err)
	}
	if verdict.Fresh || verdict.State != impl.FreshnessReauth {
		t.Fatalf("verdict during concurrent reauth = %+v, want reauth_in_progress", verdict)
	}
	if _, err := g.CompleteReauth(winner.ID, now, 1); err != nil {
		t.Fatalf("CompleteReauth failed: %v", err)
	}
	after, err := g.Check("s1", "profile.read", now)
	if err != nil {
		t.Fatalf("Check after reauth failed: %v", err)
	}
	if !after.Fresh {
		t.Fatalf("verdict after reauth = %+v, want fresh", after)
	}
}

func TestSnapshotRestoreKeepsFreshness(t *testing.T) {
	g := newGate()
	mustRule(t, g, "credential.change", 4*time.Hour, 1)
	mustSession(t, g, "s1", "u1", authBase, 1)
	now := authBase.Add(6 * time.Hour)
	ticket := mustBeginReauth(t, g, "s1", now)
	if _, err := g.CompleteReauth(ticket.ID, now, 1); err != nil {
		t.Fatalf("CompleteReauth failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	record, ok := restored.Session("s1")
	if !ok || !record.AuthAt.Equal(now) || record.ReauthCount != 1 {
		t.Fatalf("restored session = %+v, %v; want auth at now", record, ok)
	}
	if rule, ok := restored.Rule("credential.change"); !ok || rule.MaxAge != 4*time.Hour {
		t.Fatalf("restored rule = %+v, %v", rule, ok)
	}
	verdict, err := restored.Check("s1", "credential.change", now.Add(time.Hour))
	if err != nil {
		t.Fatalf("Check after restore failed: %v", err)
	}
	if !verdict.Fresh || verdict.AuthAge != time.Hour {
		t.Fatalf("verdict after restore = %+v, want fresh at 1h", verdict)
	}
}

func TestBadSnapshotLeavesStateUntouched(t *testing.T) {
	g := newGate()
	mustRule(t, g, "profile.read", 4*time.Hour, 1)
	mustSession(t, g, "s1", "u1", authBase, 1)
	if err := g.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	record, ok := g.Session("s1")
	if !ok || !record.AuthAt.Equal(authBase) || record.Revoked {
		t.Fatalf("session after bad restore = %+v, %v", record, ok)
	}
	verdict, err := g.Check("s1", "profile.read", authBase.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("Check after bad restore failed: %v", err)
	}
	if !verdict.Fresh {
		t.Fatalf("verdict after bad restore = %+v, want fresh", verdict)
	}
}
