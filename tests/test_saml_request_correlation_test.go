package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-28"
)

var samlBase = time.Date(2026, 8, 3, 10, 0, 0, 0, time.UTC)

func newCorrelation() *impl.SamlRequestCorrelation {
	return impl.NewSamlRequestCorrelation(impl.CorrelationConfig{
		MaxPendingPerSession: 3,
		MaxRelayStateLen:     32,
		MaxRequests:          20,
		RequestTTL:           5 * time.Minute,
	})
}

func issueRequest(t *testing.T, m *impl.SamlRequestCorrelation, sessionID, requestID, relayState, binding string, at time.Time) impl.AuthnRequestRecord {
	t.Helper()
	record, err := m.IssueRequest(sessionID, requestID, relayState, binding, at)
	if err != nil {
		t.Fatalf("IssueRequest(%q, %q) failed: %v", sessionID, requestID, err)
	}
	return record
}

func requireRequest(t *testing.T, m *impl.SamlRequestCorrelation, requestID string) impl.AuthnRequestRecord {
	t.Helper()
	record, ok := m.RequestOf(requestID)
	if !ok {
		t.Fatalf("RequestOf(%q) not found", requestID)
	}
	return record
}

func TestIssueRequestValidation(t *testing.T) {
	m := newCorrelation()
	cfg := m.Config()
	if cfg.MaxPendingPerSession != 3 || cfg.MaxRelayStateLen != 32 || cfg.MaxRequests != 20 || cfg.RequestTTL != 5*time.Minute {
		t.Fatalf("config = %+v, want constructor values", cfg)
	}
	if _, err := m.IssueRequest("  ", "r-1", "state", impl.BindingPost, samlBase); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	if _, err := m.IssueRequest("s-1", "", "state", impl.BindingPost, samlBase); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := m.IssueRequest("s-1", "r-1", "state", "artifact", samlBase); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("invalid binding error = %v, want ErrInvalidBinding", err)
	}
	longRelay := "0123456789012345678901234567890123"
	if _, err := m.IssueRequest("s-1", "r-1", longRelay, impl.BindingPost, samlBase); !errors.Is(err, impl.ErrRelayStateTooLong) {
		t.Fatalf("long relay state error = %v, want ErrRelayStateTooLong", err)
	}
	record := issueRequest(t, m, "s-1", "r-1", "state-1", impl.BindingPost, samlBase)
	if record.State != impl.RequestPending || record.SessionID != "s-1" || record.Binding != impl.BindingPost {
		t.Fatalf("issued request = %+v, want pending post request for s-1", record)
	}
	if record.RelayDigest == "" || record.RelayDigest == "state-1" {
		t.Fatalf("relay digest = %q, want a non-plaintext digest", record.RelayDigest)
	}
	if !record.IssuedAt.Equal(samlBase) || !record.ExpiresAt.Equal(samlBase.Add(5*time.Minute)) {
		t.Fatalf("request times = issued %v expires %v", record.IssuedAt, record.ExpiresAt)
	}
	if _, err := m.IssueRequest("s-1", "r-1", "state-1", impl.BindingPost, samlBase); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate request error = %v, want ErrRequestExists", err)
	}
	if _, ok := m.RequestOf("r-missing"); ok {
		t.Fatalf("RequestOf for unknown request reported found")
	}
}

func TestPendingPerSessionLimit(t *testing.T) {
	m := impl.NewSamlRequestCorrelation(impl.CorrelationConfig{
		MaxPendingPerSession: 2,
		MaxRelayStateLen:     32,
		MaxRequests:          20,
		RequestTTL:           5 * time.Minute,
	})
	issueRequest(t, m, "s-1", "r-1", "state-1", impl.BindingPost, samlBase)
	issueRequest(t, m, "s-1", "r-2", "state-2", impl.BindingPost, samlBase)
	if _, err := m.IssueRequest("s-1", "r-3", "state-3", impl.BindingPost, samlBase); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("pending over limit error = %v, want ErrPendingLimit", err)
	}
	issueRequest(t, m, "s-2", "r-4", "state-4", impl.BindingPost, samlBase)
}

func TestRequestRetentionLimit(t *testing.T) {
	m := impl.NewSamlRequestCorrelation(impl.CorrelationConfig{
		MaxPendingPerSession: 3,
		MaxRelayStateLen:     32,
		MaxRequests:          2,
		RequestTTL:           5 * time.Minute,
	})
	issueRequest(t, m, "s-1", "r-1", "state-1", impl.BindingPost, samlBase)
	issueRequest(t, m, "s-1", "r-2", "state-2", impl.BindingPost, samlBase)
	if _, err := m.IssueRequest("s-1", "r-3", "state-3", impl.BindingPost, samlBase); !errors.Is(err, impl.ErrRequestLimit) {
		t.Fatalf("request over retention limit error = %v, want ErrRequestLimit", err)
	}
	if _, err := m.RedeemRequest("r-1", samlBase.Add(time.Minute)); err != nil {
		t.Fatalf("RedeemRequest failed: %v", err)
	}
	if _, err := m.IssueRequest("s-1", "r-3", "state-3", impl.BindingPost, samlBase); !errors.Is(err, impl.ErrRequestLimit) {
		t.Fatalf("request over retention limit after redeem error = %v, want ErrRequestLimit", err)
	}
}

func TestPendingForSortsAndFilters(t *testing.T) {
	m := newCorrelation()
	issueRequest(t, m, "s-1", "r-b", "state-b", impl.BindingPost, samlBase)
	issueRequest(t, m, "s-1", "r-a", "state-a", impl.BindingPost, samlBase)
	issueRequest(t, m, "s-1", "r-c", "state-c", impl.BindingPost, samlBase)
	issueRequest(t, m, "s-2", "r-x", "state-x", impl.BindingPost, samlBase)
	if _, err := m.RedeemRequest("r-b", samlBase.Add(time.Minute)); err != nil {
		t.Fatalf("RedeemRequest failed: %v", err)
	}
	pending := m.PendingFor("s-1")
	if len(pending) != 2 || pending[0].RequestID != "r-a" || pending[1].RequestID != "r-c" {
		t.Fatalf("pending for s-1 = %+v, want [r-a r-c] sorted", pending)
	}
	if other := m.PendingFor("s-missing"); len(other) != 0 {
		t.Fatalf("pending for unknown session = %+v, want empty", other)
	}
}

func TestSubmitReplyMatchesAndRedeems(t *testing.T) {
	m := newCorrelation()
	issueRequest(t, m, "s-1", "r-1", "state-1", impl.BindingPost, samlBase)
	result, err := m.SubmitReply(impl.ReplyInput{
		InResponseTo: "r-1",
		RelayState:   "state-1",
		Binding:      impl.BindingPost,
		Subject:      "alice",
		At:           samlBase.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("SubmitReply failed: %v", err)
	}
	if !result.Allowed || result.Code != impl.ReplyMatched || result.SessionID != "s-1" {
		t.Fatalf("reply result = %+v, want matched for s-1", result)
	}
	record := requireRequest(t, m, "r-1")
	if record.State != impl.RequestRedeemed || record.Subject != "alice" {
		t.Fatalf("request after match = %+v, want redeemed with subject", record)
	}
	if !record.RedeemedAt.Equal(samlBase.Add(time.Minute)) {
		t.Fatalf("redeemed at = %v, want %v", record.RedeemedAt, samlBase.Add(time.Minute))
	}
}

func TestSubmitReplyUnknownRequest(t *testing.T) {
	m := newCorrelation()
	result, err := m.SubmitReply(impl.ReplyInput{
		InResponseTo: "r-missing",
		RelayState:   "state",
		Binding:      impl.BindingPost,
		At:           samlBase,
	})
	if err != nil {
		t.Fatalf("SubmitReply for unknown request failed: %v", err)
	}
	if result.Allowed || result.Code != impl.ReplyUnknownRequest {
		t.Fatalf("unknown request result = %+v, want denied unknown_request", result)
	}
}

func TestSubmitReplyTwiceIsRejected(t *testing.T) {
	m := newCorrelation()
	issueRequest(t, m, "s-1", "r-1", "state-1", impl.BindingPost, samlBase)
	reply := impl.ReplyInput{
		InResponseTo: "r-1",
		RelayState:   "state-1",
		Binding:      impl.BindingPost,
		Subject:      "alice",
		At:           samlBase.Add(time.Minute),
	}
	if _, err := m.SubmitReply(reply); err != nil {
		t.Fatalf("first SubmitReply failed: %v", err)
	}
	second, err := m.SubmitReply(reply)
	if err != nil {
		t.Fatalf("second SubmitReply returned error: %v", err)
	}
	if second.Allowed || second.Code != impl.ReplyAlreadyRedeemed {
		t.Fatalf("second reply result = %+v, want denied already_redeemed", second)
	}
	if record := requireRequest(t, m, "r-1"); record.State != impl.RequestRedeemed {
		t.Fatalf("request state = %q, want redeemed", record.State)
	}
}

func TestSubmitReplyOnRevokedRequest(t *testing.T) {
	m := newCorrelation()
	issueRequest(t, m, "s-1", "r-1", "state-1", impl.BindingPost, samlBase)
	revoked, err := m.RevokeRequest("r-1", samlBase.Add(time.Minute))
	if err != nil {
		t.Fatalf("RevokeRequest failed: %v", err)
	}
	if revoked.State != impl.RequestRevoked {
		t.Fatalf("revoked request = %+v, want revoked", revoked)
	}
	result, err := m.SubmitReply(impl.ReplyInput{
		InResponseTo: "r-1",
		RelayState:   "state-1",
		Binding:      impl.BindingPost,
		At:           samlBase.Add(2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("SubmitReply on revoked request failed: %v", err)
	}
	if result.Allowed || result.Code != impl.ReplyRevoked {
		t.Fatalf("revoked reply result = %+v, want denied request_revoked", result)
	}
	if record := requireRequest(t, m, "r-1"); record.State != impl.RequestRevoked {
		t.Fatalf("request state = %q, want revoked", record.State)
	}
}

func TestSubmitReplyAfterExpiry(t *testing.T) {
	m := newCorrelation()
	issueRequest(t, m, "s-1", "r-1", "state-1", impl.BindingPost, samlBase)
	result, err := m.SubmitReply(impl.ReplyInput{
		InResponseTo: "r-1",
		RelayState:   "state-1",
		Binding:      impl.BindingPost,
		At:           samlBase.Add(5 * time.Minute),
	})
	if err != nil {
		t.Fatalf("SubmitReply at expiry failed: %v", err)
	}
	if result.Allowed || result.Code != impl.ReplyExpired {
		t.Fatalf("expired reply result = %+v, want denied request_expired", result)
	}
	if record := requireRequest(t, m, "r-1"); record.State != impl.RequestExpired {
		t.Fatalf("request state = %q, want expired", record.State)
	}
}

func TestRedeemRequestRules(t *testing.T) {
	m := newCorrelation()
	if _, err := m.RedeemRequest("r-missing", samlBase); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("redeem unknown request error = %v, want ErrRequestNotFound", err)
	}
	issueRequest(t, m, "s-1", "r-1", "state-1", impl.BindingPost, samlBase)
	redeemed, err := m.RedeemRequest("r-1", samlBase.Add(time.Minute))
	if err != nil {
		t.Fatalf("RedeemRequest failed: %v", err)
	}
	if redeemed.State != impl.RequestRedeemed || !redeemed.RedeemedAt.Equal(samlBase.Add(time.Minute)) {
		t.Fatalf("redeemed request = %+v", redeemed)
	}
	if _, err := m.RedeemRequest("r-1", samlBase.Add(2*time.Minute)); !errors.Is(err, impl.ErrAlreadyRedeemed) {
		t.Fatalf("second redeem error = %v, want ErrAlreadyRedeemed", err)
	}
	issueRequest(t, m, "s-1", "r-2", "state-2", impl.BindingPost, samlBase)
	if _, err := m.RedeemRequest("r-2", samlBase.Add(6*time.Minute)); !errors.Is(err, impl.ErrRequestExpired) {
		t.Fatalf("redeem expired request error = %v, want ErrRequestExpired", err)
	}
	issueRequest(t, m, "s-1", "r-3", "state-3", impl.BindingPost, samlBase)
	if _, err := m.RevokeRequest("r-3", samlBase.Add(time.Minute)); err != nil {
		t.Fatalf("RevokeRequest failed: %v", err)
	}
	if _, err := m.RedeemRequest("r-3", samlBase.Add(2*time.Minute)); !errors.Is(err, impl.ErrRequestRevoked) {
		t.Fatalf("redeem revoked request error = %v, want ErrRequestRevoked", err)
	}
}

func TestRevokeRequestIsIdempotent(t *testing.T) {
	m := newCorrelation()
	issueRequest(t, m, "s-1", "r-1", "state-1", impl.BindingPost, samlBase)
	first, err := m.RevokeRequest("r-1", samlBase.Add(time.Minute))
	if err != nil {
		t.Fatalf("RevokeRequest failed: %v", err)
	}
	second, err := m.RevokeRequest("r-1", samlBase.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("second RevokeRequest failed: %v", err)
	}
	if second.State != impl.RequestRevoked || second.RequestID != first.RequestID {
		t.Fatalf("second revoke = %+v, want same revoked record", second)
	}
	if _, err := m.RevokeRequest("r-missing", samlBase); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("revoke unknown request error = %v, want ErrRequestNotFound", err)
	}
	result, err := m.SubmitReply(impl.ReplyInput{
		InResponseTo: "r-1",
		RelayState:   "state-1",
		Binding:      impl.BindingPost,
		At:           samlBase.Add(3 * time.Minute),
	})
	if err != nil || result.Allowed || result.Code != impl.ReplyRevoked {
		t.Fatalf("submit after revoke = %+v, %v", result, err)
	}
}

func TestSweepExpiredRequests(t *testing.T) {
	m := newCorrelation()
	issueRequest(t, m, "s-1", "r-a", "state-a", impl.BindingPost, samlBase)
	issueRequest(t, m, "s-1", "r-b", "state-b", impl.BindingPost, samlBase.Add(time.Minute))
	swept := m.SweepExpired(samlBase.Add(5 * time.Minute))
	if len(swept) != 1 || swept[0].RequestID != "r-a" {
		t.Fatalf("swept requests = %+v, want only r-a", swept)
	}
	if swept[0].State != impl.RequestExpired {
		t.Fatalf("swept request state = %q, want expired", swept[0].State)
	}
	if again := m.SweepExpired(samlBase.Add(5 * time.Minute)); len(again) != 0 {
		t.Fatalf("second sweep = %+v, want empty", again)
	}
	if pending := m.PendingFor("s-1"); len(pending) != 1 || pending[0].RequestID != "r-b" {
		t.Fatalf("pending after sweep = %+v, want [r-b]", pending)
	}
}

func TestSnapshotRestoreKeepsDigests(t *testing.T) {
	m := newCorrelation()
	issueRequest(t, m, "s-1", "r-1", "state-1", impl.BindingPost, samlBase)
	issueRequest(t, m, "s-1", "r-2", "state-2", impl.BindingRedirect, samlBase)
	if _, err := m.RedeemRequest("r-2", samlBase.Add(time.Minute)); err != nil {
		t.Fatalf("RedeemRequest failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCorrelation()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	pending := requireRequest(t, restored, "r-1")
	if pending.State != impl.RequestPending || pending.Binding != impl.BindingPost || pending.RelayDigest == "" {
		t.Fatalf("restored pending request = %+v", pending)
	}
	redeemed := requireRequest(t, restored, "r-2")
	if redeemed.State != impl.RequestRedeemed || !redeemed.RedeemedAt.Equal(samlBase.Add(time.Minute)) {
		t.Fatalf("restored redeemed request = %+v", redeemed)
	}
	result, err := restored.SubmitReply(impl.ReplyInput{
		InResponseTo: "r-1",
		RelayState:   "state-1",
		Binding:      impl.BindingPost,
		Subject:      "alice",
		At:           samlBase.Add(2 * time.Minute),
	})
	if err != nil || !result.Allowed || result.Code != impl.ReplyMatched {
		t.Fatalf("submit after restore = %+v, %v; want matched", result, err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if record, ok := restored.RequestOf("r-1"); !ok || record.State != impl.RequestRedeemed {
		t.Fatalf("request after bad restore = %+v, %v; want redeemed", record, ok)
	}
}

func TestConcurrentSubmitHasSingleWinner(t *testing.T) {
	m := newCorrelation()
	issueRequest(t, m, "s-1", "r-1", "state-1", impl.BindingPost, samlBase)
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan impl.ReplyResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := m.SubmitReply(impl.ReplyInput{
				InResponseTo: "r-1",
				RelayState:   "state-1",
				Binding:      impl.BindingPost,
				Subject:      "alice",
				At:           samlBase.Add(time.Minute),
			})
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent SubmitReply failed: %v", err)
		}
	}
	allowed, rejected := 0, 0
	for result := range results {
		switch {
		case result.Allowed && result.Code == impl.ReplyMatched:
			allowed++
		case !result.Allowed && result.Code == impl.ReplyAlreadyRedeemed:
			rejected++
		default:
			t.Fatalf("concurrent result = %+v, want matched or already_redeemed", result)
		}
	}
	if allowed != 1 || rejected != workers-1 {
		t.Fatalf("allowed=%d rejected=%d, want 1 and %d", allowed, rejected, workers-1)
	}
	if record := requireRequest(t, m, "r-1"); record.State != impl.RequestRedeemed {
		t.Fatalf("request state = %q, want redeemed", record.State)
	}
}

func TestSubmitReplyUnknownBindingRejected(t *testing.T) {
	m := newCorrelation()
	issueRequest(t, m, "s-1", "r-1", "state-1", impl.BindingPost, samlBase)
	result, err := m.SubmitReply(impl.ReplyInput{
		InResponseTo: "r-1",
		RelayState:   "state-1",
		Binding:      "artifact",
		At:           samlBase.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("SubmitReply with unknown binding returned error: %v", err)
	}
	if result.Allowed || result.Code != impl.ReplyBindingUnknown {
		t.Fatalf("unknown binding result = %+v, want denied binding_unknown", result)
	}
	if record := requireRequest(t, m, "r-1"); record.State != impl.RequestPending {
		t.Fatalf("request state = %q, want still pending", record.State)
	}
	result, err = m.SubmitReply(impl.ReplyInput{
		InResponseTo: "r-1",
		RelayState:   "state-1",
		Binding:      impl.BindingPost,
		Subject:      "alice",
		At:           samlBase.Add(2 * time.Minute),
	})
	if err != nil || !result.Allowed || result.Code != impl.ReplyMatched {
		t.Fatalf("valid reply after rejection = %+v, %v; want matched", result, err)
	}
}
