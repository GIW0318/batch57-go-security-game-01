package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-01"
)

var vaultNow = time.Date(2026, 5, 12, 10, 0, 0, 0, time.UTC)

const testRedirectURI = "https://rp.example/callback"

func newAuthVault() *impl.OidcCorrelationVault {
	v := impl.NewOidcCorrelationVault(impl.VaultConfig{
		MaxPendingPerBrowser: 4,
		MaxPendingPerClient:  6,
		RecordTTL:            5 * time.Minute,
	})
	v.SetNow(vaultNow)
	return v
}

func beginRequest(state, nonce string) impl.BeginRequest {
	return impl.BeginRequest{
		OriginSession: "origin-1",
		BrowserID:     "browser-1",
		ClientID:      "client-1",
		State:         state,
		Nonce:         nonce,
		RedirectURI:   testRedirectURI,
	}
}

func beginWithOrigin(state, nonce, origin string) impl.BeginRequest {
	req := beginRequest(state, nonce)
	req.OriginSession = origin
	return req
}

func mustBegin(t *testing.T, v *impl.OidcCorrelationVault, state, nonce string) impl.CorrelationGrant {
	t.Helper()
	grant, err := v.Begin(beginRequest(state, nonce))
	if err != nil {
		t.Fatalf("Begin(%q) failed: %v", state, err)
	}
	return grant
}

func callbackProof(state, nonce string) impl.CallbackProof {
	return impl.CallbackProof{
		BrowserID:   "browser-1",
		ClientID:    "client-1",
		State:       state,
		Nonce:       nonce,
		RedirectURI: testRedirectURI,
	}
}

func mustRecord(t *testing.T, v *impl.OidcCorrelationVault, state string) impl.CorrelationRecord {
	t.Helper()
	rec, ok := v.Lookup(state)
	if !ok {
		t.Fatalf("Lookup(%q) not found", state)
	}
	return rec
}

func TestBeginRejectsBlankAndDuplicateState(t *testing.T) {
	v := newAuthVault()
	if _, err := v.Begin(beginRequest("", "nonce-1")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank state error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.Begin(beginRequest("state-1", "")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank nonce error = %v, want ErrInvalidRequest", err)
	}
	blankBrowser := beginRequest("state-1", "nonce-1")
	blankBrowser.BrowserID = " "
	if _, err := v.Begin(blankBrowser); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank browser error = %v, want ErrInvalidRequest", err)
	}
	grant := mustBegin(t, v, "state-1", "nonce-1")
	if grant.State != "state-1" || grant.BrowserID != "browser-1" || grant.ClientID != "client-1" {
		t.Fatalf("grant = %+v, want bound state-1/browser-1/client-1", grant)
	}
	if _, err := v.Begin(beginRequest("state-1", "nonce-2")); !errors.Is(err, impl.ErrStateExists) {
		t.Fatalf("duplicate state error = %v, want ErrStateExists", err)
	}
	if got := v.PendingCount("browser-1"); got != 1 {
		t.Fatalf("pending count = %d, want 1", got)
	}
}

func TestBeginRecordsBindingAndExpiry(t *testing.T) {
	v := newAuthVault()
	mustBegin(t, v, "state-2", "nonce-2")
	rec := mustRecord(t, v, "state-2")
	if rec.Status != impl.RecordPending {
		t.Fatalf("record status = %q, want pending", rec.Status)
	}
	if rec.BrowserID != "browser-1" || rec.ClientID != "client-1" || rec.OriginSession != "origin-1" {
		t.Fatalf("record binding = %+v, want browser-1/client-1/origin-1", rec)
	}
	if rec.RedirectURI != testRedirectURI {
		t.Fatalf("record redirect = %q, want %q", rec.RedirectURI, testRedirectURI)
	}
	if rec.StateDigest == "" || rec.NonceDigest == "" {
		t.Fatalf("record digests = %q/%q, want both present", rec.StateDigest, rec.NonceDigest)
	}
	if rec.StateDigest == "state-2" || rec.NonceDigest == "nonce-2" {
		t.Fatalf("record stores plaintext secrets: %+v", rec)
	}
	if want := vaultNow.Add(5 * time.Minute); !rec.ExpiresAt.Equal(want) {
		t.Fatalf("record expiry = %v, want %v", rec.ExpiresAt, want)
	}
}

func TestLookupFindsOnlyRegisteredStates(t *testing.T) {
	v := newAuthVault()
	if _, ok := v.Lookup("state-missing"); ok {
		t.Fatal("Lookup(state-missing) = found, want missing")
	}
	mustBegin(t, v, "state-3", "nonce-3")
	if rec, ok := v.Lookup("state-3"); !ok || rec.Status != impl.RecordPending {
		t.Fatalf("Lookup(state-3) = %+v, %v; want pending record", rec, ok)
	}
	if got := v.RecordCount(); got != 1 {
		t.Fatalf("record count = %d, want 1", got)
	}
}

func TestCompleteRejectsUnknownState(t *testing.T) {
	v := newAuthVault()
	if _, err := v.Complete(callbackProof("state-missing", "nonce-1")); !errors.Is(err, impl.ErrStateNotFound) {
		t.Fatalf("unknown state error = %v, want ErrStateNotFound", err)
	}
	if got := v.RecordCount(); got != 0 {
		t.Fatalf("record count after unknown callback = %d, want 0", got)
	}
}

func TestCompleteRejectsExpiredRecord(t *testing.T) {
	v := newAuthVault()
	mustBegin(t, v, "state-early", "nonce-early")
	v.SetNow(vaultNow.Add(5*time.Minute - time.Nanosecond))
	if _, err := v.Complete(callbackProof("state-early", "nonce-early")); err != nil {
		t.Fatalf("callback just before expiry failed: %v", err)
	}

	mustBegin(t, v, "state-late", "nonce-late")
	v.SetNow(vaultNow.Add(10*time.Minute - time.Nanosecond))
	if _, err := v.Complete(callbackProof("state-late", "nonce-late")); !errors.Is(err, impl.ErrStateExpired) {
		t.Fatalf("callback at expiry error = %v, want ErrStateExpired", err)
	}
}

func TestCompleteRejectsNonceMismatch(t *testing.T) {
	v := newAuthVault()
	mustBegin(t, v, "state-4", "nonce-4")
	if _, err := v.Complete(callbackProof("state-4", "nonce-wrong")); !errors.Is(err, impl.ErrNonceMismatch) {
		t.Fatalf("nonce mismatch error = %v, want ErrNonceMismatch", err)
	}
}

func TestCompleteRejectsBindingMismatch(t *testing.T) {
	v := newAuthVault()
	mustBegin(t, v, "state-5", "nonce-5")
	otherBrowser := callbackProof("state-5", "nonce-5")
	otherBrowser.BrowserID = "browser-2"
	if _, err := v.Complete(otherBrowser); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("browser mismatch error = %v, want ErrBindingMismatch", err)
	}
	otherClient := callbackProof("state-5", "nonce-5")
	otherClient.ClientID = "client-2"
	if _, err := v.Complete(otherClient); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("client mismatch error = %v, want ErrBindingMismatch", err)
	}
}

func TestCompleteEstablishesSingleSession(t *testing.T) {
	v := newAuthVault()
	mustBegin(t, v, "state-6", "nonce-6")
	grant, err := v.Complete(callbackProof("state-6", "nonce-6"))
	if err != nil {
		t.Fatalf("Complete(state-6) failed: %v", err)
	}
	if grant.SessionID == "" || grant.ClientID != "client-1" || grant.BrowserID != "browser-1" {
		t.Fatalf("session grant = %+v, want allocated session for client-1/browser-1", grant)
	}
	if !grant.EstablishedAt.Equal(vaultNow) {
		t.Fatalf("session established at = %v, want %v", grant.EstablishedAt, vaultNow)
	}
	rec := mustRecord(t, v, "state-6")
	if rec.Status != impl.RecordConsumed || rec.SessionGrantID != grant.SessionID || !rec.ConsumedAt.Equal(vaultNow) {
		t.Fatalf("consumed record = %+v, want consumed with session %q", rec, grant.SessionID)
	}
	if _, err := v.Complete(callbackProof("state-6", "nonce-6")); !errors.Is(err, impl.ErrStateConsumed) {
		t.Fatalf("second callback error = %v, want ErrStateConsumed", err)
	}
	if got := v.PendingCount("browser-1"); got != 0 {
		t.Fatalf("pending count after consume = %d, want 0", got)
	}
}

func TestConcurrentBeginKeepsSingleRecord(t *testing.T) {
	v := newAuthVault()
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := v.Begin(beginRequest("state-race", "nonce-race"))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrStateExists):
		default:
			t.Fatalf("concurrent Begin error = %v, want nil or ErrStateExists", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted registrations = %d, want exactly 1", accepted)
	}
	if got := v.RecordCount(); got != 1 {
		t.Fatalf("record count after race = %d, want 1", got)
	}
}

func TestBrowserPendingLimit(t *testing.T) {
	v := newAuthVault()
	for i := 0; i < 4; i++ {
		mustBegin(t, v, fmt.Sprintf("state-b%d", i), fmt.Sprintf("nonce-b%d", i))
	}
	if _, err := v.Begin(beginRequest("state-over", "nonce-over")); !errors.Is(err, impl.ErrBrowserLimit) {
		t.Fatalf("browser over limit error = %v, want ErrBrowserLimit", err)
	}
	if got := v.PendingCount("browser-1"); got != 4 {
		t.Fatalf("pending count at limit = %d, want 4", got)
	}
	if _, err := v.Complete(callbackProof("state-b0", "nonce-b0")); err != nil {
		t.Fatalf("Complete(state-b0) failed: %v", err)
	}
	if _, err := v.Begin(beginRequest("state-over", "nonce-over")); err != nil {
		t.Fatalf("Begin after freeing slot failed: %v", err)
	}
	if got := v.RecordCount(); got != 5 {
		t.Fatalf("record count = %d, want 5", got)
	}
}

func TestClientPendingLimit(t *testing.T) {
	v := impl.NewOidcCorrelationVault(impl.VaultConfig{
		MaxPendingPerBrowser: 4,
		MaxPendingPerClient:  2,
		RecordTTL:            5 * time.Minute,
	})
	v.SetNow(vaultNow)
	for i := 0; i < 2; i++ {
		req := beginRequest(fmt.Sprintf("state-c%d", i), fmt.Sprintf("nonce-c%d", i))
		req.BrowserID = fmt.Sprintf("browser-%d", i)
		if _, err := v.Begin(req); err != nil {
			t.Fatalf("Begin(state-c%d) failed: %v", i, err)
		}
	}
	third := beginRequest("state-c2", "nonce-c2")
	third.BrowserID = "browser-3"
	if _, err := v.Begin(third); !errors.Is(err, impl.ErrClientLimit) {
		t.Fatalf("client over limit error = %v, want ErrClientLimit", err)
	}
	if got := v.PendingForClient("client-1"); got != 2 {
		t.Fatalf("client pending count = %d, want 2", got)
	}
}

func TestRevokeBySessionRevokesPendingOnly(t *testing.T) {
	v := newAuthVault()
	if _, err := v.Begin(beginWithOrigin("state-r1", "nonce-r1", "origin-1")); err != nil {
		t.Fatalf("Begin(state-r1) failed: %v", err)
	}
	if _, err := v.Begin(beginWithOrigin("state-r2", "nonce-r2", "origin-1")); err != nil {
		t.Fatalf("Begin(state-r2) failed: %v", err)
	}
	if _, err := v.Begin(beginWithOrigin("state-r3", "nonce-r3", "origin-2")); err != nil {
		t.Fatalf("Begin(state-r3) failed: %v", err)
	}
	if _, err := v.Complete(callbackProof("state-r2", "nonce-r2")); err != nil {
		t.Fatalf("Complete(state-r2) failed: %v", err)
	}
	if got := v.RevokeBySession("origin-1"); got != 1 {
		t.Fatalf("RevokeBySession(origin-1) = %d, want 1", got)
	}
	if _, err := v.Complete(callbackProof("state-r1", "nonce-r1")); !errors.Is(err, impl.ErrStateRevoked) {
		t.Fatalf("revoked callback error = %v, want ErrStateRevoked", err)
	}
	if rec := mustRecord(t, v, "state-r2"); rec.Status != impl.RecordConsumed {
		t.Fatalf("consumed record after revoke = %q, want consumed", rec.Status)
	}
	if _, err := v.Complete(callbackProof("state-r3", "nonce-r3")); err != nil {
		t.Fatalf("callback from other origin session failed: %v", err)
	}
	if got := v.RevokeBySession("origin-1"); got != 0 {
		t.Fatalf("second RevokeBySession = %d, want 0", got)
	}
}

func TestSweepExpiredCountsAndKeepsConsumed(t *testing.T) {
	v := newAuthVault()
	mustBegin(t, v, "state-s1", "nonce-s1")
	mustBegin(t, v, "state-s2", "nonce-s2")
	if _, err := v.Complete(callbackProof("state-s2", "nonce-s2")); err != nil {
		t.Fatalf("Complete(state-s2) failed: %v", err)
	}
	v.SetNow(vaultNow.Add(3 * time.Minute))
	mustBegin(t, v, "state-s3", "nonce-s3")
	v.SetNow(vaultNow.Add(6 * time.Minute))
	if got := v.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	if rec := mustRecord(t, v, "state-s1"); rec.Status != impl.RecordExpired {
		t.Fatalf("swept record status = %q, want expired", rec.Status)
	}
	if rec := mustRecord(t, v, "state-s2"); rec.Status != impl.RecordConsumed {
		t.Fatalf("consumed record status = %q, want consumed", rec.Status)
	}
	if rec := mustRecord(t, v, "state-s3"); rec.Status != impl.RecordPending {
		t.Fatalf("fresh record status = %q, want pending", rec.Status)
	}
	if got := v.SweepExpired(); got != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", got)
	}
}

func TestSnapshotRestorePreservesPendingAndConsumed(t *testing.T) {
	v := newAuthVault()
	mustBegin(t, v, "state-p1", "nonce-p1")
	mustBegin(t, v, "state-p2", "nonce-p2")
	if _, err := v.Complete(callbackProof("state-p2", "nonce-p2")); err != nil {
		t.Fatalf("Complete(state-p2) failed: %v", err)
	}
	v.SetNow(vaultNow.Add(2 * time.Minute))
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAuthVault()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(vaultNow.Add(2 * time.Minute))
	rec := mustRecord(t, restored, "state-p1")
	if rec.Status != impl.RecordPending {
		t.Fatalf("restored pending record = %q, want pending", rec.Status)
	}
	if want := vaultNow.Add(5 * time.Minute); !rec.ExpiresAt.Equal(want) {
		t.Fatalf("restored expiry = %v, want %v", rec.ExpiresAt, want)
	}
	if _, err := restored.Complete(callbackProof("state-p2", "nonce-p2")); !errors.Is(err, impl.ErrStateConsumed) {
		t.Fatalf("restored consumed callback error = %v, want ErrStateConsumed", err)
	}
	restored.SetNow(vaultNow.Add(5 * time.Minute))
	if _, err := restored.Complete(callbackProof("state-p1", "nonce-p1")); !errors.Is(err, impl.ErrStateExpired) {
		t.Fatalf("restored pending callback at expiry error = %v, want ErrStateExpired", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	v := newAuthVault()
	mustBegin(t, v, "state-keep", "nonce-keep")
	if err := v.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := v.PendingCount("browser-1"); got != 1 {
		t.Fatalf("pending count after bad restore = %d, want 1", got)
	}
	if err := v.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if rec := mustRecord(t, v, "state-keep"); rec.Status != impl.RecordPending {
		t.Fatalf("record after bad restore = %q, want pending", rec.Status)
	}
}
