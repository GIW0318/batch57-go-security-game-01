package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-26"
)

var lifetimeBase = time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)

func newLifetimeArbiter() *impl.SessionLifetimeArbiter {
	return impl.NewSessionLifetimeArbiter(impl.LifetimeConfig{
		IdleWindow:              10 * time.Minute,
		AbsoluteLifetime:        8 * time.Hour,
		MaxSessions:             6,
		MaxActivitiesPerSession: 5,
	})
}

func openLifetime(t *testing.T, a *impl.SessionLifetimeArbiter, sessionID, principalID string, at time.Time) impl.SessionLifetime {
	t.Helper()
	session, err := a.OpenSession(sessionID, principalID, at)
	if err != nil {
		t.Fatalf("OpenSession(%q, %q) failed: %v", sessionID, principalID, err)
	}
	return session
}

func TestOpenSessionValidation(t *testing.T) {
	a := newLifetimeArbiter()
	cfg := a.Config()
	if cfg.IdleWindow != 10*time.Minute || cfg.AbsoluteLifetime != 8*time.Hour ||
		cfg.MaxSessions != 6 || cfg.MaxActivitiesPerSession != 5 {
		t.Fatalf("config = %+v, want the values passed to the constructor", cfg)
	}
	if _, err := a.OpenSession("  ", "u-1", lifetimeBase); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank session error = %v, want ErrInvalidSession", err)
	}
	if _, err := a.OpenSession("s-1", "", lifetimeBase); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank principal error = %v, want ErrInvalidSession", err)
	}
	session := openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	if session.State != impl.SessionActive || session.PrincipalID != "u-1" {
		t.Fatalf("new session = %+v, want active for u-1", session)
	}
	if !session.CreatedAt.Equal(lifetimeBase) || !session.IdleStart.Equal(lifetimeBase) {
		t.Fatalf("new session times = created %v idle %v, want %v", session.CreatedAt, session.IdleStart, lifetimeBase)
	}
	if !session.AbsoluteUntil.Equal(lifetimeBase.Add(8 * time.Hour)) {
		t.Fatalf("absolute until = %v, want %v", session.AbsoluteUntil, lifetimeBase.Add(8*time.Hour))
	}
	if session.Activities != 0 {
		t.Fatalf("new session activity count = %d, want 0", session.Activities)
	}
	if _, err := a.OpenSession("s-1", "u-2", lifetimeBase); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
}

func TestOpenSessionConcurrentSingleWinner(t *testing.T) {
	a := newLifetimeArbiter()
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.OpenSession("s-race", "u-race", lifetimeBase)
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
	stored, ok := a.LifetimeOf("s-race", lifetimeBase)
	if !ok || stored.State != impl.SessionActive || stored.PrincipalID != "u-race" {
		t.Fatalf("stored session = %+v, %v; want active for u-race", stored, ok)
	}
}

func TestSubmitActivityValidation(t *testing.T) {
	a := newLifetimeArbiter()
	if _, err := a.SubmitActivity("s-missing", impl.ActivityForeground, lifetimeBase); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session activity error = %v, want ErrSessionNotFound", err)
	}
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	if _, err := a.SubmitActivity("s-1", impl.ActivityClass("system"), lifetimeBase); !errors.Is(err, impl.ErrInvalidActivity) {
		t.Fatalf("unknown activity class error = %v, want ErrInvalidActivity", err)
	}
	if _, err := a.SubmitActivity("s-1", impl.ActivityForeground, lifetimeBase.Add(5*time.Minute)); err != nil {
		t.Fatalf("first foreground activity failed: %v", err)
	}
	if _, err := a.SubmitActivity("s-1", impl.ActivityBackground, lifetimeBase.Add(4*time.Minute)); !errors.Is(err, impl.ErrActivityOrder) {
		t.Fatalf("out-of-order activity error = %v, want ErrActivityOrder", err)
	}
}

func TestForegroundActivityRefreshesIdleStart(t *testing.T) {
	a := newLifetimeArbiter()
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	at := lifetimeBase.Add(4 * time.Minute)
	session, err := a.SubmitActivity("s-1", impl.ActivityForeground, at)
	if err != nil {
		t.Fatalf("SubmitActivity foreground failed: %v", err)
	}
	if !session.IdleStart.Equal(at) || !session.LastActivityAt.Equal(at) {
		t.Fatalf("idle start %v last activity %v, want both %v", session.IdleStart, session.LastActivityAt, at)
	}
	if session.Activities != 1 || session.State != impl.SessionActive {
		t.Fatalf("session after foreground activity = %+v, want one activity and active", session)
	}
	remaining, err := a.RemainingIdle("s-1", at.Add(time.Minute))
	if err != nil {
		t.Fatalf("RemainingIdle failed: %v", err)
	}
	if remaining != 9*time.Minute {
		t.Fatalf("remaining idle = %v, want 9m after foreground refresh", remaining)
	}
}

func TestBackgroundActivityIsRecorded(t *testing.T) {
	a := newLifetimeArbiter()
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	at := lifetimeBase.Add(2 * time.Minute)
	session, err := a.SubmitActivity("s-1", impl.ActivityBackground, at)
	if err != nil {
		t.Fatalf("background activity failed: %v", err)
	}
	if session.Activities != 1 || !session.LastActivityAt.Equal(at) || session.State != impl.SessionActive {
		t.Fatalf("session after background activity = %+v, want one recorded activity", session)
	}
	session, err = a.SubmitActivity("s-1", impl.ActivityBackground, at.Add(time.Minute))
	if err != nil {
		t.Fatalf("second background activity failed: %v", err)
	}
	if session.Activities != 2 {
		t.Fatalf("activity count = %d, want 2", session.Activities)
	}
}

func TestActivityLimitRejectsFurtherActivities(t *testing.T) {
	a := impl.NewSessionLifetimeArbiter(impl.LifetimeConfig{
		IdleWindow:              10 * time.Minute,
		AbsoluteLifetime:        8 * time.Hour,
		MaxSessions:             2,
		MaxActivitiesPerSession: 2,
	})
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	if _, err := a.SubmitActivity("s-1", impl.ActivityForeground, lifetimeBase.Add(time.Minute)); err != nil {
		t.Fatalf("first activity failed: %v", err)
	}
	if _, err := a.SubmitActivity("s-1", impl.ActivityBackground, lifetimeBase.Add(2*time.Minute)); err != nil {
		t.Fatalf("second activity failed: %v", err)
	}
	if _, err := a.SubmitActivity("s-1", impl.ActivityForeground, lifetimeBase.Add(3*time.Minute)); !errors.Is(err, impl.ErrActivityLimit) {
		t.Fatalf("activity over limit error = %v, want ErrActivityLimit", err)
	}
	session, ok := a.LifetimeOf("s-1", lifetimeBase.Add(3*time.Minute))
	if !ok || session.Activities != 2 {
		t.Fatalf("session after rejected activity = %+v, %v; want 2 recorded activities", session, ok)
	}
}

func TestAuthorizeActiveSessionAllows(t *testing.T) {
	a := newLifetimeArbiter()
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	decision, err := a.Authorize("s-1", "read-profile", lifetimeBase.Add(time.Minute))
	if err != nil {
		t.Fatalf("Authorize failed: %v", err)
	}
	if !decision.Allowed || decision.Code != impl.DecisionAllowed {
		t.Fatalf("decision = %+v, want allowed", decision)
	}
	if decision.SessionID != "s-1" || decision.Operation != "read-profile" {
		t.Fatalf("decision echo = %+v, want session and operation echoed", decision)
	}
	if _, err := a.Authorize("s-missing", "read-profile", lifetimeBase); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session authorize error = %v, want ErrSessionNotFound", err)
	}
}

func TestIdleExpiryMovesSessionToPendingReauth(t *testing.T) {
	a := newLifetimeArbiter()
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	expiredAt := lifetimeBase.Add(10 * time.Minute)
	decision, err := a.Authorize("s-1", "transfer-funds", expiredAt)
	if err != nil {
		t.Fatalf("Authorize at idle deadline failed: %v", err)
	}
	if decision.Allowed || decision.Code != impl.DecisionExpired {
		t.Fatalf("decision at idle deadline = %+v, want denied with session_expired", decision)
	}
	session, ok := a.LifetimeOf("s-1", expiredAt)
	if !ok || session.State != impl.SessionPendingReauth {
		t.Fatalf("session at idle deadline = %+v, %v; want pending_reauth", session, ok)
	}
	if !session.ExpiredAt.Equal(expiredAt) {
		t.Fatalf("expired at = %v, want %v", session.ExpiredAt, expiredAt)
	}
	if remaining, err := a.RemainingIdle("s-1", expiredAt.Add(time.Minute)); err != nil || remaining != 0 {
		t.Fatalf("remaining idle after expiry = %v, %v; want 0", remaining, err)
	}
	if _, err := a.SubmitActivity("s-1", impl.ActivityForeground, expiredAt.Add(time.Second)); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("activity on expired session error = %v, want ErrSessionExpired", err)
	}
}

func TestTerminateSessionIsIdempotent(t *testing.T) {
	a := newLifetimeArbiter()
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	terminated, err := a.TerminateSession("s-1", lifetimeBase.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("TerminateSession failed: %v", err)
	}
	if terminated.State != impl.SessionTerminated || !terminated.TerminatedAt.Equal(lifetimeBase.Add(2*time.Minute)) {
		t.Fatalf("terminated session = %+v, want terminated at +2m", terminated)
	}
	again, err := a.TerminateSession("s-1", lifetimeBase.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("second TerminateSession failed: %v", err)
	}
	if !again.TerminatedAt.Equal(terminated.TerminatedAt) {
		t.Fatalf("second termination time = %v, want first %v", again.TerminatedAt, terminated.TerminatedAt)
	}
	decision, err := a.Authorize("s-1", "read-profile", lifetimeBase.Add(4*time.Minute))
	if err != nil || decision.Allowed || decision.Code != impl.DecisionTerminated {
		t.Fatalf("authorize terminated = %+v, %v; want denied terminated", decision, err)
	}
	if remaining, err := a.RemainingIdle("s-1", lifetimeBase.Add(4*time.Minute)); err != nil || remaining != 0 {
		t.Fatalf("remaining idle on terminated = %v, %v; want 0", remaining, err)
	}
	if _, err := a.SubmitActivity("s-1", impl.ActivityBackground, lifetimeBase.Add(5*time.Minute)); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("activity on terminated session error = %v, want ErrSessionTerminated", err)
	}
}

func TestReauthenticateCreatesFreshSession(t *testing.T) {
	a := newLifetimeArbiter()
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	expiredAt := lifetimeBase.Add(10 * time.Minute)
	if _, err := a.Authorize("s-1", "read-profile", expiredAt); err != nil {
		t.Fatalf("expire via Authorize failed: %v", err)
	}
	fresh, err := a.Reauthenticate("s-1", "s-2", expiredAt)
	if err != nil {
		t.Fatalf("Reauthenticate failed: %v", err)
	}
	if fresh.SessionID != "s-2" || fresh.State != impl.SessionActive || fresh.PrincipalID != "u-1" {
		t.Fatalf("fresh session = %+v, want active s-2 for u-1", fresh)
	}
	if !fresh.CreatedAt.Equal(expiredAt) || !fresh.IdleStart.Equal(expiredAt) || fresh.Activities != 0 {
		t.Fatalf("fresh session must start at reauth time, got %+v", fresh)
	}
	old, ok := a.LifetimeOf("s-1", expiredAt)
	if !ok || old.State != impl.SessionTerminated || old.SupersededBy != "s-2" {
		t.Fatalf("old session after reauth = %+v, %v; want terminated superseded by s-2", old, ok)
	}
	if !old.TerminatedAt.Equal(expiredAt) {
		t.Fatalf("old termination time = %v, want %v", old.TerminatedAt, expiredAt)
	}
	if _, err := a.Reauthenticate("s-1", "s-3", expiredAt); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("reauth terminated session error = %v, want ErrSessionTerminated", err)
	}
	if _, err := a.OpenSession("s-2", "u-1", expiredAt); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate fresh session error = %v, want ErrSessionExists", err)
	}
	if remaining, err := a.RemainingIdle("s-2", expiredAt.Add(time.Minute)); err != nil || remaining != 9*time.Minute {
		t.Fatalf("fresh session remaining idle = %v, %v; want 9m", remaining, err)
	}
}

func TestReauthenticateValidation(t *testing.T) {
	a := newLifetimeArbiter()
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	if _, err := a.Reauthenticate("s-1", "s-2", lifetimeBase.Add(time.Minute)); !errors.Is(err, impl.ErrReauthNotNeeded) {
		t.Fatalf("reauth active session error = %v, want ErrReauthNotNeeded", err)
	}
	if _, err := a.Reauthenticate("s-missing", "s-2", lifetimeBase); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("reauth unknown session error = %v, want ErrSessionNotFound", err)
	}
	if _, err := a.Reauthenticate("s-1", "  ", lifetimeBase.Add(time.Minute)); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("reauth blank new id error = %v, want ErrInvalidSession", err)
	}
}

func TestRemainingIdleAndAbsoluteDeadline(t *testing.T) {
	a := newLifetimeArbiter()
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	remaining, err := a.RemainingIdle("s-1", lifetimeBase.Add(4*time.Minute))
	if err != nil {
		t.Fatalf("RemainingIdle failed: %v", err)
	}
	if remaining != 6*time.Minute {
		t.Fatalf("remaining idle = %v, want 6m", remaining)
	}
	deadline, ok := a.AbsoluteDeadline("s-1")
	if !ok || !deadline.Equal(lifetimeBase.Add(8*time.Hour)) {
		t.Fatalf("absolute deadline = %v, %v; want %v", deadline, ok, lifetimeBase.Add(8*time.Hour))
	}
	if _, ok := a.AbsoluteDeadline("s-missing"); ok {
		t.Fatalf("absolute deadline of unknown session reported found")
	}
	if _, err := a.RemainingIdle("s-missing", lifetimeBase); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("remaining idle unknown session error = %v, want ErrSessionNotFound", err)
	}
}

func TestSweepExpiredIdleSessions(t *testing.T) {
	a := newLifetimeArbiter()
	openLifetime(t, a, "s-2", "u-2", lifetimeBase)
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	if _, err := a.TerminateSession("s-2", lifetimeBase.Add(time.Minute)); err != nil {
		t.Fatalf("TerminateSession failed: %v", err)
	}
	swept := a.SweepExpired(lifetimeBase.Add(11 * time.Minute))
	if len(swept) != 1 || swept[0].SessionID != "s-1" {
		t.Fatalf("swept sessions = %+v, want only s-1", swept)
	}
	if swept[0].State != impl.SessionPendingReauth {
		t.Fatalf("swept session state = %q, want pending_reauth", swept[0].State)
	}
	if again := a.SweepExpired(lifetimeBase.Add(11 * time.Minute)); len(again) != 0 {
		t.Fatalf("second sweep = %+v, want empty", again)
	}
	if stored, ok := a.LifetimeOf("s-2", lifetimeBase.Add(11*time.Minute)); !ok || stored.State != impl.SessionTerminated {
		t.Fatalf("terminated session after sweep = %+v, %v; want untouched", stored, ok)
	}
}

func TestSnapshotRestoreKeepsDeadlinesAndStates(t *testing.T) {
	a := newLifetimeArbiter()
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	openLifetime(t, a, "s-2", "u-2", lifetimeBase.Add(time.Minute))
	if _, err := a.Authorize("s-1", "read-profile", lifetimeBase.Add(10*time.Minute)); err != nil {
		t.Fatalf("expire s-1 failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLifetimeArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	pending, ok := restored.LifetimeOf("s-1", lifetimeBase.Add(10*time.Minute))
	if !ok || pending.State != impl.SessionPendingReauth || !pending.ExpiredAt.Equal(lifetimeBase.Add(10*time.Minute)) {
		t.Fatalf("restored expired session = %+v, %v", pending, ok)
	}
	active, ok := restored.LifetimeOf("s-2", lifetimeBase.Add(10*time.Minute))
	if !ok || active.State != impl.SessionActive || !active.IdleStart.Equal(lifetimeBase.Add(time.Minute)) {
		t.Fatalf("restored active session = %+v, %v", active, ok)
	}
	if deadline, ok := restored.AbsoluteDeadline("s-2"); !ok || !deadline.Equal(lifetimeBase.Add(time.Minute).Add(8*time.Hour)) {
		t.Fatalf("restored absolute deadline = %v, %v", deadline, ok)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if stored, ok := restored.LifetimeOf("s-1", lifetimeBase.Add(10*time.Minute)); !ok || stored.State != impl.SessionPendingReauth {
		t.Fatalf("state after bad restore = %+v, %v; want pending_reauth", stored, ok)
	}
}

func TestSessionLimitCountsRetainedRecords(t *testing.T) {
	a := impl.NewSessionLifetimeArbiter(impl.LifetimeConfig{
		IdleWindow:              10 * time.Minute,
		AbsoluteLifetime:        8 * time.Hour,
		MaxSessions:             2,
		MaxActivitiesPerSession: 5,
	})
	openLifetime(t, a, "s-1", "u-1", lifetimeBase)
	openLifetime(t, a, "s-2", "u-2", lifetimeBase)
	if _, err := a.OpenSession("s-3", "u-3", lifetimeBase); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("session over limit error = %v, want ErrSessionLimit", err)
	}
	if _, err := a.TerminateSession("s-1", lifetimeBase.Add(time.Minute)); err != nil {
		t.Fatalf("TerminateSession failed: %v", err)
	}
	if _, err := a.OpenSession("s-3", "u-3", lifetimeBase.Add(time.Minute)); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("session over limit after termination error = %v, want ErrSessionLimit", err)
	}
}
