package task

import (
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-10"
)

func newBroker() *impl.PushApprovalBroker {
	return impl.NewPushApprovalBroker(impl.BrokerConfig{
		MaxSessions:         4,
		MaxChallenges:       12,
		TTLTicks:            10,
		MaxIssuesPerWindow:  4,
		WindowTicks:         10,
		MaxApprovalAttempts: 3,
	})
}

func mustChallenge(t *testing.T, b *impl.PushApprovalBroker, sessionID, digest string) impl.Challenge {
	t.Helper()
	challenge, err := b.IssueChallenge(sessionID, digest)
	if err != nil {
		t.Fatalf("IssueChallenge(%q, %q) returned %v", sessionID, digest, err)
	}
	return challenge
}

func mustDelivered(t *testing.T, b *impl.PushApprovalBroker, challengeID, deviceID string) impl.Challenge {
	t.Helper()
	challenge, err := b.DeliverReceipt(challengeID, deviceID)
	if err != nil {
		t.Fatalf("DeliverReceipt(%q, %q) returned %v", challengeID, deviceID, err)
	}
	return challenge
}

func digitsOnly(value string) bool {
	if len(value) != 6 {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func TestIssueChallengeValidation(t *testing.T) {
	b := impl.NewPushApprovalBroker(impl.BrokerConfig{
		MaxSessions:         2,
		MaxChallenges:       3,
		TTLTicks:            10,
		MaxIssuesPerWindow:  4,
		WindowTicks:         10,
		MaxApprovalAttempts: 3,
	})
	if _, err := b.IssueChallenge("", "digest-aaaa"); err != impl.ErrInvalidSession {
		t.Fatalf("empty session error = %v, want ErrInvalidSession", err)
	}
	if _, err := b.IssueChallenge("s1", "short"); err != impl.ErrInvalidDigest {
		t.Fatalf("short digest error = %v, want ErrInvalidDigest", err)
	}
	first := mustChallenge(t, b, "s1", "digest-aaaa")
	second := mustChallenge(t, b, "s1", "digest-bbbb")
	mustChallenge(t, b, "s2", "digest-cccc")
	if first.ID == second.ID || first.MatchNumber == second.MatchNumber {
		t.Fatalf("consecutive challenges share identity: %+v and %+v", first, second)
	}
	if _, err := b.IssueChallenge("s3", "digest-dddd"); err != impl.ErrSessionLimit {
		t.Fatalf("session limit error = %v, want ErrSessionLimit", err)
	}

	small := impl.NewPushApprovalBroker(impl.BrokerConfig{
		MaxSessions:         4,
		MaxChallenges:       1,
		TTLTicks:            10,
		MaxIssuesPerWindow:  4,
		WindowTicks:         10,
		MaxApprovalAttempts: 3,
	})
	mustChallenge(t, small, "s1", "digest-aaaa")
	if _, err := small.IssueChallenge("s2", "digest-bbbb"); err != impl.ErrChallengeLimit {
		t.Fatalf("challenge limit error = %v, want ErrChallengeLimit", err)
	}
}

func TestIssueBudgetPerWindow(t *testing.T) {
	b := impl.NewPushApprovalBroker(impl.BrokerConfig{
		MaxSessions:         2,
		MaxChallenges:       10,
		TTLTicks:            10,
		MaxIssuesPerWindow:  3,
		WindowTicks:         5,
		MaxApprovalAttempts: 3,
	})
	if err := b.SetNow(0); err != nil {
		t.Fatalf("SetNow(0) returned %v", err)
	}
	mustChallenge(t, b, "s1", "digest-aaaa")
	mustChallenge(t, b, "s1", "digest-bbbb")
	mustChallenge(t, b, "s1", "digest-cccc")
	if _, err := b.IssueChallenge("s1", "digest-dddd"); err != impl.ErrIssueBudget {
		t.Fatalf("fourth issue in window error = %v, want ErrIssueBudget", err)
	}
	if err := b.SetNow(6); err != nil {
		t.Fatalf("SetNow(6) returned %v", err)
	}
	mustChallenge(t, b, "s1", "digest-eeee")
	if err := b.SetNow(5); err != impl.ErrClockRegress {
		t.Fatalf("clock regression error = %v, want ErrClockRegress", err)
	}
}

func TestChallengeTTLAndMatchNumber(t *testing.T) {
	b := newBroker()
	if err := b.SetNow(4); err != nil {
		t.Fatalf("SetNow(4) returned %v", err)
	}
	challenge := mustChallenge(t, b, "s1", "digest-aaaa")
	if challenge.IssuedTick != 4 || challenge.ExpiresTick != 14 {
		t.Fatalf("challenge ticks = %+v, want issued 4 expires 14", challenge)
	}
	if challenge.State != impl.ChallengeIssued || challenge.Attempts != 0 || challenge.DeviceID != "" {
		t.Fatalf("new challenge = %+v, want issued without device", challenge)
	}
	if !digitsOnly(challenge.MatchNumber) {
		t.Fatalf("match number %q is not six digits", challenge.MatchNumber)
	}

	other := mustChallenge(t, b, "s1", "digest-zzzz")
	if other.MatchNumber == challenge.MatchNumber {
		t.Fatalf("match numbers repeat across challenges: %q", other.MatchNumber)
	}
}

func TestDeliverReceiptRules(t *testing.T) {
	b := newBroker()
	challenge := mustChallenge(t, b, "s1", "digest-aaaa")

	if _, err := b.SubmitApproval(challenge.ID, challenge.MatchNumber, "device-1"); err != impl.ErrNotDelivered {
		t.Fatalf("approve before delivery error = %v, want ErrNotDelivered", err)
	}
	if _, err := b.DeliverReceipt(challenge.ID, ""); err != impl.ErrInvalidDevice {
		t.Fatalf("empty device error = %v, want ErrInvalidDevice", err)
	}
	delivered := mustDelivered(t, b, challenge.ID, "device-1")
	if delivered.State != impl.ChallengeDelivered || delivered.DeviceID != "device-1" {
		t.Fatalf("delivered challenge = %+v, want delivered on device-1", delivered)
	}
	if _, err := b.DeliverReceipt(challenge.ID, "device-2"); err != impl.ErrChallengeState {
		t.Fatalf("second delivery error = %v, want ErrChallengeState", err)
	}
}

func TestApprovalSuccess(t *testing.T) {
	b := newBroker()
	challenge := mustChallenge(t, b, "s1", "digest-aaaa")
	mustDelivered(t, b, challenge.ID, "device-1")

	result, err := b.SubmitApproval(challenge.ID, challenge.MatchNumber, "device-1")
	if err != nil {
		t.Fatalf("SubmitApproval returned %v", err)
	}
	if !result.Approved || result.State != impl.ChallengeApproved || result.Code != impl.CodeApproved {
		t.Fatalf("approval result = %+v, want approved", result)
	}
	if result.ChallengeID != challenge.ID || result.SessionID != "s1" || result.MatchNumber != challenge.MatchNumber {
		t.Fatalf("approval identity = %+v, want challenge and session echoed", result)
	}
	stored, ok := b.ChallengeState(challenge.ID)
	if !ok || stored.State != impl.ChallengeApproved {
		t.Fatalf("stored challenge = %+v, want approved", stored)
	}
	if stats := b.Stats(); stats.Approved != 1 {
		t.Fatalf("Approved = %d, want 1", stats.Approved)
	}
}

func TestWrongMatchNumberAttempts(t *testing.T) {
	b := impl.NewPushApprovalBroker(impl.BrokerConfig{
		MaxSessions:         4,
		MaxChallenges:       12,
		TTLTicks:            10,
		MaxIssuesPerWindow:  4,
		WindowTicks:         10,
		MaxApprovalAttempts: 2,
	})
	challenge := mustChallenge(t, b, "s1", "digest-aaaa")
	mustDelivered(t, b, challenge.ID, "device-1")
	wrong := "000000"
	if challenge.MatchNumber == wrong {
		wrong = "111111"
	}

	if _, err := b.SubmitApproval(challenge.ID, wrong, "device-1"); err != impl.ErrMatchNumber {
		t.Fatalf("first wrong number error = %v, want ErrMatchNumber", err)
	}
	afterFirst, ok := b.ChallengeState(challenge.ID)
	if !ok || afterFirst.Attempts != 1 || afterFirst.State != impl.ChallengeDelivered {
		t.Fatalf("challenge after first mismatch = %+v, want delivered with one attempt", afterFirst)
	}
	result, err := b.SubmitApproval(challenge.ID, wrong, "device-1")
	if err != impl.ErrMatchNumber {
		t.Fatalf("second wrong number error = %v, want ErrMatchNumber", err)
	}
	if result.State != impl.ChallengeRejected || result.Code != impl.CodeAttemptsExhausted {
		t.Fatalf("exhausted result = %+v, want rejected attempts_exhausted", result)
	}
	afterSecond, ok := b.ChallengeState(challenge.ID)
	if !ok || afterSecond.State != impl.ChallengeRejected {
		t.Fatalf("challenge after exhausted attempts = %+v, want rejected", afterSecond)
	}
	if _, err := b.SubmitApproval(challenge.ID, challenge.MatchNumber, "device-1"); err != impl.ErrChallengeState {
		t.Fatalf("approve after rejection error = %v, want ErrChallengeState", err)
	}
	if stats := b.Stats(); stats.Rejected != 1 || stats.Approved != 0 {
		t.Fatalf("stats after exhausted attempts = %+v, want one rejection", stats)
	}
}

func TestActiveChallengePerSessionReplacement(t *testing.T) {
	b := newBroker()
	first := mustChallenge(t, b, "s1", "digest-aaaa")
	second := mustChallenge(t, b, "s1", "digest-bbbb")

	active, ok := b.ActiveChallengeForSession("s1")
	if !ok || active.ID != second.ID {
		t.Fatalf("active challenge = %+v, want newest %q", active, second.ID)
	}
	replaced, ok := b.ChallengeState(first.ID)
	if !ok || replaced.State != impl.ChallengeReplaced {
		t.Fatalf("older challenge = %+v, want replaced", replaced)
	}
	if stats := b.Stats(); stats.Replaced != 1 {
		t.Fatalf("Replaced = %d, want 1", stats.Replaced)
	}
	third := mustChallenge(t, b, "s2", "digest-cccc")
	active, ok = b.ActiveChallengeForSession("s2")
	if !ok || active.ID != third.ID {
		t.Fatalf("active challenge of s2 = %+v, want %q", active, third.ID)
	}
	if _, ok := b.ActiveChallengeForSession("missing"); ok {
		t.Fatalf("ActiveChallengeForSession(missing) reported a challenge")
	}
}

func TestRejectTerminal(t *testing.T) {
	b := newBroker()
	challenge := mustChallenge(t, b, "s1", "digest-aaaa")
	mustDelivered(t, b, challenge.ID, "device-1")

	result, err := b.RejectChallenge(challenge.ID, "user denied")
	if err != nil {
		t.Fatalf("RejectChallenge returned %v", err)
	}
	if result.State != impl.ChallengeRejected || result.Code != impl.CodeRejected {
		t.Fatalf("reject result = %+v, want rejected", result)
	}
	if _, err := b.SubmitApproval(challenge.ID, challenge.MatchNumber, "device-1"); err != impl.ErrChallengeState {
		t.Fatalf("approve after reject error = %v, want ErrChallengeState", err)
	}
	if _, err := b.RejectChallenge(challenge.ID, "again"); err != impl.ErrChallengeState {
		t.Fatalf("second reject error = %v, want ErrChallengeState", err)
	}
	plain := mustChallenge(t, b, "s2", "digest-bbbb")
	if _, err := b.RejectChallenge(plain.ID, "   "); err != impl.ErrInvalidReason {
		t.Fatalf("blank reject reason error = %v, want ErrInvalidReason", err)
	}
	if stats := b.Stats(); stats.Rejected != 1 {
		t.Fatalf("Rejected = %d, want 1", stats.Rejected)
	}
}

func TestSweepExpiredMarksChallenges(t *testing.T) {
	b := newBroker()
	if err := b.SetNow(1); err != nil {
		t.Fatalf("SetNow(1) returned %v", err)
	}
	first := mustChallenge(t, b, "s1", "digest-aaaa")
	second := mustChallenge(t, b, "s2", "digest-bbbb")
	if err := b.SetNow(12); err != nil {
		t.Fatalf("SetNow(12) returned %v", err)
	}

	expired := b.SweepExpired(12)
	if len(expired) != 2 {
		t.Fatalf("SweepExpired returned %d challenges, want 2", len(expired))
	}
	if expired[0].ID != first.ID || expired[1].ID != second.ID {
		t.Fatalf("expired order = %q, %q, want %q, %q", expired[0].ID, expired[1].ID, first.ID, second.ID)
	}
	for _, challenge := range expired {
		if challenge.State != impl.ChallengeExpired {
			t.Fatalf("expired challenge = %+v, want expired state", challenge)
		}
	}
	if _, ok := b.ActiveChallengeForSession("s1"); ok {
		t.Fatalf("expired session still has an active challenge")
	}
	if again := b.SweepExpired(12); len(again) != 0 {
		t.Fatalf("second sweep returned %d challenges, want 0", len(again))
	}
	if stats := b.Stats(); stats.Expired != 2 {
		t.Fatalf("Expired = %d, want 2", stats.Expired)
	}
}

func TestRevokeSession(t *testing.T) {
	b := newBroker()
	challenge := mustChallenge(t, b, "s1", "digest-aaaa")
	mustDelivered(t, b, challenge.ID, "device-1")

	result, err := b.RevokeSession("s1")
	if err != nil {
		t.Fatalf("RevokeSession(s1) returned %v", err)
	}
	if result.State != impl.ChallengeRevoked || result.Code != impl.CodeRevoked {
		t.Fatalf("revoke result = %+v, want revoked", result)
	}
	stored, ok := b.ChallengeState(challenge.ID)
	if !ok || stored.State != impl.ChallengeRevoked {
		t.Fatalf("challenge after revoke = %+v, want revoked", stored)
	}
	if _, err := b.RevokeSession("s1"); err != impl.ErrNoActiveChallenge {
		t.Fatalf("second revoke error = %v, want ErrNoActiveChallenge", err)
	}
	if _, err := b.RevokeSession("missing"); err != impl.ErrNoActiveChallenge {
		t.Fatalf("revoke missing session error = %v, want ErrNoActiveChallenge", err)
	}
	other := mustChallenge(t, b, "s2", "digest-bbbb")
	if active, ok := b.ActiveChallengeForSession("s2"); !ok || active.ID != other.ID {
		t.Fatalf("unrelated session lost its active challenge: %+v", active)
	}
	if stats := b.Stats(); stats.Revoked != 1 {
		t.Fatalf("Revoked = %d, want 1", stats.Revoked)
	}
}

func TestDeviceBinding(t *testing.T) {
	b := newBroker()
	challenge := mustChallenge(t, b, "s1", "digest-aaaa")
	mustDelivered(t, b, challenge.ID, "device-1")

	if _, err := b.SubmitApproval(challenge.ID, challenge.MatchNumber, "device-2"); err != impl.ErrDeviceMismatch {
		t.Fatalf("approval from other device error = %v, want ErrDeviceMismatch", err)
	}
	stored, ok := b.ChallengeState(challenge.ID)
	if !ok || stored.State != impl.ChallengeDelivered || stored.Attempts != 0 {
		t.Fatalf("challenge after device mismatch = %+v, want delivered untouched", stored)
	}
	if _, err := b.SubmitApproval(challenge.ID, challenge.MatchNumber, "device-1"); err != nil {
		t.Fatalf("approval from bound device returned %v", err)
	}
}

func TestStatsCounts(t *testing.T) {
	b := newBroker()
	if err := b.SetNow(0); err != nil {
		t.Fatalf("SetNow(0) returned %v", err)
	}
	approved := mustChallenge(t, b, "s1", "digest-aaaa")
	mustDelivered(t, b, approved.ID, "device-1")
	if _, err := b.SubmitApproval(approved.ID, approved.MatchNumber, "device-1"); err != nil {
		t.Fatalf("SubmitApproval returned %v", err)
	}
	rejected := mustChallenge(t, b, "s1", "digest-bbbb")
	mustDelivered(t, b, rejected.ID, "device-1")
	if _, err := b.RejectChallenge(rejected.ID, "denied"); err != nil {
		t.Fatalf("RejectChallenge returned %v", err)
	}
	expiring := mustChallenge(t, b, "s2", "digest-cccc")
	if err := b.SetNow(20); err != nil {
		t.Fatalf("SetNow(20) returned %v", err)
	}
	if expired := b.SweepExpired(20); len(expired) != 1 || expired[0].ID != expiring.ID {
		t.Fatalf("expired challenges = %+v, want only %q", expired, expiring.ID)
	}

	stats := b.Stats()
	if stats.Issued != 3 || stats.Delivered != 2 || stats.Approved != 1 || stats.Rejected != 1 || stats.Expired != 1 || stats.Replaced != 0 || stats.Revoked != 0 {
		t.Fatalf("stats = %+v, want 3 issued, 2 delivered, 1 approved, 1 rejected, 1 expired", stats)
	}
}

func TestChallengeStateLookup(t *testing.T) {
	b := newBroker()
	if err := b.SetNow(3); err != nil {
		t.Fatalf("SetNow(3) returned %v", err)
	}
	challenge := mustChallenge(t, b, "s1", "digest-aaaa")
	stored, ok := b.ChallengeState(challenge.ID)
	if !ok {
		t.Fatalf("ChallengeState(%q) not found", challenge.ID)
	}
	if stored.SessionID != "s1" || stored.OperationDigest != "digest-aaaa" || stored.IssuedTick != 3 || stored.ExpiresTick != 13 {
		t.Fatalf("stored challenge = %+v, want session, digest and ticks", stored)
	}
	if _, ok := b.ChallengeState("ch-999"); ok {
		t.Fatalf("ChallengeState(ch-999) reported a challenge")
	}
}

func TestSnapshotRestoreKeepsTerminals(t *testing.T) {
	b := newBroker()
	challenge := mustChallenge(t, b, "s1", "digest-aaaa")
	mustDelivered(t, b, challenge.ID, "device-1")
	if _, err := b.SubmitApproval(challenge.ID, challenge.MatchNumber, "device-1"); err != nil {
		t.Fatalf("SubmitApproval returned %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot returned %v", err)
	}

	restored := newBroker()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore returned %v", err)
	}
	stored, ok := restored.ChallengeState(challenge.ID)
	if !ok || stored.State != impl.ChallengeApproved || stored.MatchNumber != challenge.MatchNumber {
		t.Fatalf("restored challenge = %+v, want approved with same number", stored)
	}
	if _, err := restored.RejectChallenge(challenge.ID, "late"); err != impl.ErrChallengeState {
		t.Fatalf("reject restored terminal challenge error = %v, want ErrChallengeState", err)
	}
	if _, ok := restored.ActiveChallengeForSession("s1"); ok {
		t.Fatalf("restored terminal challenge still active")
	}
	if err := restored.Restore([]byte("{not json")); err != impl.ErrBadSnapshot {
		t.Fatalf("Restore(garbage) error = %v, want ErrBadSnapshot", err)
	}
	after, ok := restored.ChallengeState(challenge.ID)
	if !ok || after.State != impl.ChallengeApproved {
		t.Fatalf("challenge after rejected restore = %+v, want still approved", after)
	}
}

func TestConcurrentApproveRejectSingleTerminal(t *testing.T) {
	b := newBroker()
	challenge := mustChallenge(t, b, "s1", "digest-aaaa")
	mustDelivered(t, b, challenge.ID, "device-1")

	var approveErr, rejectErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, approveErr = b.SubmitApproval(challenge.ID, challenge.MatchNumber, "device-1")
	}()
	go func() {
		defer wg.Done()
		_, rejectErr = b.RejectChallenge(challenge.ID, "denied")
	}()
	wg.Wait()

	if (approveErr == nil) == (rejectErr == nil) {
		t.Fatalf("concurrent terminals = approve %v, reject %v, want exactly one winner", approveErr, rejectErr)
	}
	loser := approveErr
	if loser == nil {
		loser = rejectErr
	}
	if loser != impl.ErrChallengeState {
		t.Fatalf("loser error = %v, want ErrChallengeState", loser)
	}
	stored, ok := b.ChallengeState(challenge.ID)
	if !ok || (stored.State != impl.ChallengeApproved && stored.State != impl.ChallengeRejected) {
		t.Fatalf("challenge after race = %+v, want a single terminal state", stored)
	}
	stats := b.Stats()
	if stats.Approved+stats.Rejected != 1 {
		t.Fatalf("terminal count = approved %d + rejected %d, want 1", stats.Approved, stats.Rejected)
	}
}
