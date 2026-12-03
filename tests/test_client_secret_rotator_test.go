package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-17"
)

var rotatorNow = time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)

func newRotator() *impl.ClientSecretRotator {
	r := impl.NewClientSecretRotator(impl.RotatorConfig{
		OverlapWindow:    10 * time.Minute,
		RetirementGrace:  5 * time.Minute,
		RotationCooldown: 30 * time.Minute,
	})
	r.SetNow(rotatorNow)
	return r
}

func registerClient(t *testing.T, r *impl.ClientSecretRotator, clientID string) impl.ClientRecord {
	t.Helper()
	record, err := r.RegisterClient(clientID)
	if err != nil {
		t.Fatalf("RegisterClient(%q) failed: %v", clientID, err)
	}
	return record
}

func issueSecret(t *testing.T, r *impl.ClientSecretRotator, clientID string) impl.SecretGrant {
	t.Helper()
	grant, err := r.IssueInitialSecret(clientID)
	if err != nil {
		t.Fatalf("IssueInitialSecret(%q) failed: %v", clientID, err)
	}
	return grant
}

func rotateSecret(t *testing.T, r *impl.ClientSecretRotator, clientID, requestID string) impl.SecretGrant {
	t.Helper()
	grant, err := r.RotateSecret(clientID, requestID)
	if err != nil {
		t.Fatalf("RotateSecret(%q, %q) failed: %v", clientID, requestID, err)
	}
	return grant
}

func TestRegisterClientValidation(t *testing.T) {
	r := newRotator()
	if got := r.Config(); got.OverlapWindow != 10*time.Minute || got.RetirementGrace != 5*time.Minute || got.RotationCooldown != 30*time.Minute {
		t.Fatalf("Config() = %+v, want 10m/5m/30m", got)
	}
	if _, err := r.RegisterClient("  "); !errors.Is(err, impl.ErrInvalidClient) {
		t.Fatalf("blank client error = %v, want ErrInvalidClient", err)
	}
	record := registerClient(t, r, "client-a")
	if record.ClientID != "client-a" || record.SecretCount != 0 || record.RotationCount != 0 {
		t.Fatalf("client record = %+v, want empty client-a", record)
	}
	if !record.CreatedAt.Equal(rotatorNow) {
		t.Fatalf("CreatedAt = %v, want %v", record.CreatedAt, rotatorNow)
	}
	if _, err := r.RegisterClient("client-a"); !errors.Is(err, impl.ErrClientExists) {
		t.Fatalf("duplicate client error = %v, want ErrClientExists", err)
	}
	got, ok := r.ClientStateOf("client-a")
	if !ok || got.ClientID != "client-a" {
		t.Fatalf("ClientStateOf(client-a) = %+v, %v", got, ok)
	}
	if state, ok := r.ClientStateOf("client-b"); ok {
		t.Fatalf("ClientStateOf(client-b) = %+v, want absent", state)
	}
}

func TestIssueInitialSecret(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	grant, err := r.IssueInitialSecret("client-a")
	if err != nil {
		t.Fatalf("IssueInitialSecret failed: %v", err)
	}
	if grant.ClientID != "client-a" || grant.SecretID == "" || grant.Plaintext == "" {
		t.Fatalf("grant = %+v, want client-a with identity and plaintext", grant)
	}
	if grant.State != impl.SecretActive || !grant.OverlapUntil.IsZero() {
		t.Fatalf("grant = %+v, want active without overlap", grant)
	}
	live, err := r.ActiveSecrets("client-a")
	if err != nil {
		t.Fatalf("ActiveSecrets failed: %v", err)
	}
	if len(live) != 1 {
		t.Fatalf("live secrets = %+v, want one", live)
	}
	if live[0].SecretID != grant.SecretID || live[0].State != impl.SecretActive || live[0].Slot != 1 {
		t.Fatalf("live secret = %+v, want the issued secret in slot 1", live[0])
	}
	if live[0].Fingerprint == "" {
		t.Fatalf("live secret has no fingerprint")
	}
	state, ok := r.ClientStateOf("client-a")
	if !ok || state.SecretCount != 1 || state.ActiveCount != 1 {
		t.Fatalf("client state = %+v, want one secret and one active", state)
	}
}

func TestIssueOnlyOnce(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	issueSecret(t, r, "client-a")
	if _, err := r.IssueInitialSecret("client-a"); !errors.Is(err, impl.ErrSecretState) {
		t.Fatalf("second issuance error = %v, want ErrSecretState", err)
	}
	if _, err := r.IssueInitialSecret("client-b"); !errors.Is(err, impl.ErrClientNotFound) {
		t.Fatalf("unknown client error = %v, want ErrClientNotFound", err)
	}
}

func TestAuthenticateStates(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	grant := issueSecret(t, r, "client-a")
	verdict, err := r.Authenticate("client-a", grant.SecretID)
	if err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if !verdict.Allowed || verdict.Reason != impl.ReasonActive || verdict.State != impl.SecretActive {
		t.Fatalf("active verdict = %+v, want allowed active", verdict)
	}
	missing, err := r.Authenticate("client-a", "sec-missing")
	if err != nil {
		t.Fatalf("Authenticate(unknown secret) failed: %v", err)
	}
	if missing.Allowed || missing.Reason != impl.ReasonSecretAbsent {
		t.Fatalf("unknown secret verdict = %+v, want denied not_found", missing)
	}
	if _, err := r.Authenticate("client-a", "  "); !errors.Is(err, impl.ErrInvalidSecret) {
		t.Fatalf("blank secret error = %v, want ErrInvalidSecret", err)
	}
	if _, err := r.Authenticate("client-b", grant.SecretID); !errors.Is(err, impl.ErrClientNotFound) {
		t.Fatalf("unknown client error = %v, want ErrClientNotFound", err)
	}
}

func TestRotateCreatesOverlap(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	initial := issueSecret(t, r, "client-a")
	r.SetNow(rotatorNow.Add(time.Hour))
	grant := rotateSecret(t, r, "client-a", "req-1")
	if grant.SecretID == "" || grant.SecretID == initial.SecretID {
		t.Fatalf("rotation grant = %+v, want a fresh secret identity", grant)
	}
	if grant.State != impl.SecretActive || grant.Plaintext == "" {
		t.Fatalf("rotation grant = %+v, want active with plaintext", grant)
	}
	wantUntil := rotatorNow.Add(time.Hour + 10*time.Minute)
	if !grant.OverlapUntil.Equal(wantUntil) {
		t.Fatalf("grant overlap until = %v, want %v", grant.OverlapUntil, wantUntil)
	}
	live, err := r.ActiveSecrets("client-a")
	if err != nil {
		t.Fatalf("ActiveSecrets failed: %v", err)
	}
	if len(live) != 2 {
		t.Fatalf("live secrets = %+v, want two", live)
	}
	states := make(map[string]string, len(live))
	for _, secret := range live {
		states[secret.SecretID] = secret.State
	}
	if states[initial.SecretID] != impl.SecretRetiring {
		t.Fatalf("old secret state = %q, want retiring", states[initial.SecretID])
	}
	if states[grant.SecretID] != impl.SecretActive {
		t.Fatalf("new secret state = %q, want active", states[grant.SecretID])
	}
	history, err := r.RotationHistory("client-a")
	if err != nil {
		t.Fatalf("RotationHistory failed: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("rotation history = %+v, want one record", history)
	}
	if history[0].RequestID != "req-1" || history[0].OldSecretID != initial.SecretID || history[0].NewSecretID != grant.SecretID {
		t.Fatalf("rotation record = %+v, want req-1 old/new pair", history[0])
	}
}

func TestOverlapAuthenticationWindow(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	initial := issueSecret(t, r, "client-a")
	r.SetNow(rotatorNow.Add(time.Hour))
	rotateSecret(t, r, "client-a", "req-1")
	r.SetNow(rotatorNow.Add(time.Hour + 5*time.Minute))
	during, err := r.Authenticate("client-a", initial.SecretID)
	if err != nil {
		t.Fatalf("Authenticate inside overlap failed: %v", err)
	}
	if !during.Allowed || during.Reason != impl.ReasonOverlap {
		t.Fatalf("inside overlap verdict = %+v, want allowed overlap", during)
	}
	r.SetNow(rotatorNow.Add(time.Hour + 10*time.Minute))
	after, err := r.Authenticate("client-a", initial.SecretID)
	if err != nil {
		t.Fatalf("Authenticate after overlap failed: %v", err)
	}
	if after.Allowed || after.Reason != impl.ReasonOverlapEnded {
		t.Fatalf("after overlap verdict = %+v, want denied overlap_ended", after)
	}
}

func TestRotationRequestIdempotent(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	issueSecret(t, r, "client-a")
	r.SetNow(rotatorNow.Add(time.Hour))
	first := rotateSecret(t, r, "client-a", "req-1")
	second := rotateSecret(t, r, "client-a", "req-1")
	if second.SecretID != first.SecretID || second.Plaintext != first.Plaintext {
		t.Fatalf("replayed grant = %+v, want the first grant %+v", second, first)
	}
	history, err := r.RotationHistory("client-a")
	if err != nil {
		t.Fatalf("RotationHistory failed: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("rotation history = %+v, want one record after replay", history)
	}
	live, err := r.ActiveSecrets("client-a")
	if err != nil {
		t.Fatalf("ActiveSecrets failed: %v", err)
	}
	if len(live) != 2 {
		t.Fatalf("live secrets = %+v, want two after replay", live)
	}
}

func TestClientScopedIsolation(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	registerClient(t, r, "client-b")
	issueSecret(t, r, "client-a")
	issueSecret(t, r, "client-b")
	r.SetNow(rotatorNow.Add(time.Hour))
	rotateSecret(t, r, "client-a", "req-a")
	liveB, err := r.ActiveSecrets("client-b")
	if err != nil {
		t.Fatalf("ActiveSecrets(client-b) failed: %v", err)
	}
	if len(liveB) != 1 || liveB[0].State != impl.SecretActive {
		t.Fatalf("client-b secrets = %+v, want one active secret", liveB)
	}
	liveA, err := r.ActiveSecrets("client-a")
	if err != nil {
		t.Fatalf("ActiveSecrets(client-a) failed: %v", err)
	}
	if len(liveA) != 2 {
		t.Fatalf("client-a secrets = %+v, want two", liveA)
	}
	verdict, err := r.Authenticate("client-b", liveA[0].SecretID)
	if err != nil {
		t.Fatalf("cross-client Authenticate failed: %v", err)
	}
	if verdict.Allowed {
		t.Fatalf("cross-client verdict = %+v, want denial", verdict)
	}
}

func TestRetireBeforeOverlapEndsRejected(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	initial := issueSecret(t, r, "client-a")
	r.SetNow(rotatorNow.Add(time.Hour))
	rotateSecret(t, r, "client-a", "req-1")
	r.SetNow(rotatorNow.Add(time.Hour + 5*time.Minute))
	if _, err := r.RetireSecret("client-a", initial.SecretID); !errors.Is(err, impl.ErrOverlapActive) {
		t.Fatalf("early retirement error = %v, want ErrOverlapActive", err)
	}
	live, err := r.ActiveSecrets("client-a")
	if err != nil {
		t.Fatalf("ActiveSecrets failed: %v", err)
	}
	if len(live) != 2 {
		t.Fatalf("live secrets = %+v, want two after rejected retirement", live)
	}
}

func TestRetireAfterOverlapWithoutUse(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	initial := issueSecret(t, r, "client-a")
	r.SetNow(rotatorNow.Add(time.Hour))
	rotateSecret(t, r, "client-a", "req-1")
	r.SetNow(rotatorNow.Add(time.Hour + 10*time.Minute))
	retired, err := r.RetireSecret("client-a", initial.SecretID)
	if err != nil {
		t.Fatalf("RetireSecret failed: %v", err)
	}
	if retired.State != impl.SecretRetired || !retired.RetiredAt.Equal(rotatorNow.Add(time.Hour+10*time.Minute)) {
		t.Fatalf("retired record = %+v, want retired at the window end", retired)
	}
	live, err := r.ActiveSecrets("client-a")
	if err != nil {
		t.Fatalf("ActiveSecrets failed: %v", err)
	}
	if len(live) != 1 || live[0].State != impl.SecretActive {
		t.Fatalf("live secrets = %+v, want one active secret", live)
	}
	again, err := r.RetireSecret("client-a", initial.SecretID)
	if err != nil {
		t.Fatalf("repeated RetireSecret failed: %v", err)
	}
	if again.State != impl.SecretRetired || !again.RetiredAt.Equal(retired.RetiredAt) {
		t.Fatalf("repeated retirement = %+v, want the first retired record", again)
	}
	if _, err := r.MarkSecretUse("client-a", initial.SecretID); !errors.Is(err, impl.ErrSecretState) {
		t.Fatalf("use mark on retired secret error = %v, want ErrSecretState", err)
	}
}

func TestRetireActiveRejected(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	grant := issueSecret(t, r, "client-a")
	if _, err := r.RetireSecret("client-a", grant.SecretID); !errors.Is(err, impl.ErrSecretState) {
		t.Fatalf("retirement of the only active secret error = %v, want ErrSecretState", err)
	}
	verdict, err := r.Authenticate("client-a", grant.SecretID)
	if err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if !verdict.Allowed {
		t.Fatalf("verdict = %+v, want the secret still active", verdict)
	}
}

func TestRotateAfterRetirement(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	initial := issueSecret(t, r, "client-a")
	r.SetNow(rotatorNow.Add(time.Hour))
	firstRotation := rotateSecret(t, r, "client-a", "req-1")
	r.SetNow(rotatorNow.Add(2 * time.Hour))
	if _, err := r.RetireSecret("client-a", initial.SecretID); err != nil {
		t.Fatalf("RetireSecret failed: %v", err)
	}
	secondRotation := rotateSecret(t, r, "client-a", "req-2")
	if secondRotation.SecretID == initial.SecretID || secondRotation.SecretID == firstRotation.SecretID {
		t.Fatalf("second rotation grant = %+v, want a fresh secret", secondRotation)
	}
	history, err := r.RotationHistory("client-a")
	if err != nil {
		t.Fatalf("RotationHistory failed: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("rotation history = %+v, want two records", history)
	}
	if history[1].RequestID != "req-2" || history[1].OldSecretID != firstRotation.SecretID {
		t.Fatalf("second rotation record = %+v, want req-2 from the current active secret", history[1])
	}
	live, err := r.ActiveSecrets("client-a")
	if err != nil {
		t.Fatalf("ActiveSecrets failed: %v", err)
	}
	if len(live) != 2 {
		t.Fatalf("live secrets = %+v, want two after the second rotation", live)
	}
}

func TestMarkSecretUseUpdatesWatermark(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	grant := issueSecret(t, r, "client-a")
	usedAt := rotatorNow.Add(20 * time.Minute)
	r.SetNow(usedAt)
	mark, err := r.MarkSecretUse("client-a", grant.SecretID)
	if err != nil {
		t.Fatalf("MarkSecretUse failed: %v", err)
	}
	if !mark.UsedAt.Equal(usedAt) || mark.SecretID != grant.SecretID {
		t.Fatalf("use mark = %+v, want secret used at %v", mark, usedAt)
	}
	live, err := r.ActiveSecrets("client-a")
	if err != nil {
		t.Fatalf("ActiveSecrets failed: %v", err)
	}
	if len(live) != 1 || !live[0].LastUsedAt.Equal(usedAt) {
		t.Fatalf("live secret = %+v, want last used %v", live, usedAt)
	}
	if _, err := r.MarkSecretUse("client-a", "sec-missing"); !errors.Is(err, impl.ErrInvalidSecret) {
		t.Fatalf("unknown secret mark error = %v, want ErrInvalidSecret", err)
	}
	if _, err := r.MarkSecretUse("client-b", grant.SecretID); !errors.Is(err, impl.ErrClientNotFound) {
		t.Fatalf("unknown client mark error = %v, want ErrClientNotFound", err)
	}
}

func TestSnapshotRestore(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	initial := issueSecret(t, r, "client-a")
	r.SetNow(rotatorNow.Add(time.Hour))
	rotated := rotateSecret(t, r, "client-a", "req-1")
	if _, err := r.MarkSecretUse("client-a", rotated.SecretID); err != nil {
		t.Fatalf("MarkSecretUse failed: %v", err)
	}
	r.SetNow(rotatorNow.Add(time.Hour + 5*time.Minute))
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("Snapshot returned empty payload")
	}
	restored := newRotator()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	live, err := restored.ActiveSecrets("client-a")
	if err != nil {
		t.Fatalf("ActiveSecrets after restore failed: %v", err)
	}
	if len(live) != 2 {
		t.Fatalf("restored live secrets = %+v, want two", live)
	}
	overlap, err := restored.Authenticate("client-a", initial.SecretID)
	if err != nil {
		t.Fatalf("Authenticate after restore failed: %v", err)
	}
	if !overlap.Allowed || overlap.Reason != impl.ReasonOverlap {
		t.Fatalf("restored overlap verdict = %+v, want allowed inside the window", overlap)
	}
	history, err := restored.RotationHistory("client-a")
	if err != nil {
		t.Fatalf("RotationHistory after restore failed: %v", err)
	}
	if len(history) != 1 || history[0].RequestID != "req-1" {
		t.Fatalf("restored history = %+v, want the req-1 rotation", history)
	}
	if err := restored.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("broken snapshot error = %v, want ErrBadSnapshot", err)
	}
	after, err := restored.ActiveSecrets("client-a")
	if err != nil || len(after) != 2 {
		t.Fatalf("secrets after rejected restore = %+v, %v; want two", after, err)
	}
}

func TestConcurrentRotationSameRequest(t *testing.T) {
	r := newRotator()
	registerClient(t, r, "client-a")
	issueSecret(t, r, "client-a")
	r.SetNow(rotatorNow.Add(time.Hour))
	const workers = 12
	grants := make([]impl.SecretGrant, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			grants[i], errs[i] = r.RotateSecret("client-a", "req-race")
		}(i)
	}
	wg.Wait()
	firstID := ""
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d error = %v", i, errs[i])
		}
		if grants[i].SecretID == "" {
			t.Fatalf("worker %d grant = %+v, want a secret identity", i, grants[i])
		}
		if firstID == "" {
			firstID = grants[i].SecretID
			continue
		}
		if grants[i].SecretID != firstID {
			t.Fatalf("worker %d secret = %q, want %q", i, grants[i].SecretID, firstID)
		}
	}
	history, err := r.RotationHistory("client-a")
	if err != nil {
		t.Fatalf("RotationHistory failed: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("rotation history = %+v, want one record after concurrent replay", history)
	}
	live, err := r.ActiveSecrets("client-a")
	if err != nil {
		t.Fatalf("ActiveSecrets failed: %v", err)
	}
	if len(live) != 2 {
		t.Fatalf("live secrets = %+v, want two", live)
	}
}
