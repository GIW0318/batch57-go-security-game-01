package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-net-01"
)

var overlapNow = time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)

func newOverlap() *impl.MtlsTrustOverlap {
	m := impl.NewMtlsTrustOverlap(impl.OverlapConfig{
		MaxAnchors:       4,
		MaxBindings:      8,
		BindingRetention: 24 * time.Hour,
	})
	m.SetNow(overlapNow)
	return m
}

func peerHandshake(identity, fingerprint, anchorID string, issuedAt time.Time) impl.PeerHandshake {
	return impl.PeerHandshake{
		Identity:    identity,
		Fingerprint: fingerprint,
		IssuedAt:    issuedAt,
		NotAfter:    overlapNow.Add(30 * 24 * time.Hour),
		AnchorID:    anchorID,
	}
}

func mustAnchor(t *testing.T, m *impl.MtlsTrustOverlap, id string, generation int, fingerprint string) impl.AnchorState {
	t.Helper()
	state, err := m.RegisterAnchor(impl.TrustAnchor{ID: id, Generation: generation, Fingerprint: fingerprint})
	if err != nil {
		t.Fatalf("RegisterAnchor(%q) failed: %v", id, err)
	}
	return state
}

func mustEnable(t *testing.T, m *impl.MtlsTrustOverlap, id string) impl.AnchorState {
	t.Helper()
	state, err := m.EnableAnchor(id)
	if err != nil {
		t.Fatalf("EnableAnchor(%q) failed: %v", id, err)
	}
	return state
}

func mustHandshake(t *testing.T, m *impl.MtlsTrustOverlap, attempt impl.PeerHandshake) impl.HandshakeDecision {
	t.Helper()
	decision, err := m.Handshake(attempt)
	if err != nil {
		t.Fatalf("Handshake(%+v) failed: %v", attempt, err)
	}
	return decision
}

func mustSession(t *testing.T, m *impl.MtlsTrustOverlap, sessionID string, decision impl.HandshakeDecision) impl.SessionState {
	t.Helper()
	session, err := m.EstablishSession(sessionID, decision)
	if err != nil {
		t.Fatalf("EstablishSession(%q) failed: %v", sessionID, err)
	}
	return session
}

func TestRegisterAnchorValidation(t *testing.T) {
	m := newOverlap()
	if _, err := m.RegisterAnchor(impl.TrustAnchor{ID: " ", Generation: 1, Fingerprint: "fp"}); !errors.Is(err, impl.ErrInvalidAnchor) {
		t.Fatalf("blank anchor id error = %v, want ErrInvalidAnchor", err)
	}
	if _, err := m.RegisterAnchor(impl.TrustAnchor{ID: "a1", Generation: 0, Fingerprint: "fp"}); !errors.Is(err, impl.ErrInvalidAnchor) {
		t.Fatalf("zero generation error = %v, want ErrInvalidAnchor", err)
	}
	if _, err := m.RegisterAnchor(impl.TrustAnchor{ID: "a1", Generation: 1, Fingerprint: ""}); !errors.Is(err, impl.ErrInvalidAnchor) {
		t.Fatalf("blank fingerprint error = %v, want ErrInvalidAnchor", err)
	}
	state := mustAnchor(t, m, "a1", 1, "fp-a")
	if state.State != impl.AnchorPending || state.Generation != 1 {
		t.Fatalf("new anchor = %+v, want pending generation 1", state)
	}
	if _, err := m.RegisterAnchor(impl.TrustAnchor{ID: "a1", Generation: 2, Fingerprint: "fp-b"}); !errors.Is(err, impl.ErrAnchorExists) {
		t.Fatalf("duplicate anchor error = %v, want ErrAnchorExists", err)
	}
	limited := impl.NewMtlsTrustOverlap(impl.OverlapConfig{MaxAnchors: 1, MaxBindings: 2, BindingRetention: time.Hour})
	limited.SetNow(overlapNow)
	mustAnchor(t, limited, "only", 1, "fp")
	if _, err := limited.RegisterAnchor(impl.TrustAnchor{ID: "second", Generation: 1, Fingerprint: "fp2"}); !errors.Is(err, impl.ErrAnchorLimit) {
		t.Fatalf("anchor over limit error = %v, want ErrAnchorLimit", err)
	}
}

func TestAnchorLifecycleTransitions(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 1, "fp-a")
	if _, err := m.DrainAnchor("a1"); !errors.Is(err, impl.ErrAnchorState) {
		t.Fatalf("drain pending error = %v, want ErrAnchorState", err)
	}
	if _, err := m.RetireAnchor("a1"); !errors.Is(err, impl.ErrAnchorState) {
		t.Fatalf("retire pending error = %v, want ErrAnchorState", err)
	}
	if state := mustEnable(t, m, "a1"); state.State != impl.AnchorEnabled {
		t.Fatalf("enabled anchor = %+v, want enabled", state)
	}
	if state, err := m.EnableAnchor("a1"); err != nil || state.State != impl.AnchorEnabled {
		t.Fatalf("second enable = %+v, %v; want enabled without error", state, err)
	}
	draining, err := m.DrainAnchor("a1")
	if err != nil || draining.State != impl.AnchorDraining {
		t.Fatalf("drain = %+v, %v; want draining", draining, err)
	}
	if state, err := m.DrainAnchor("a1"); err != nil || state.State != impl.AnchorDraining {
		t.Fatalf("second drain = %+v, %v; want draining without error", state, err)
	}
	retired, err := m.RetireAnchor("a1")
	if err != nil || retired.State != impl.AnchorRetired || retired.RetiredAt.IsZero() {
		t.Fatalf("retire = %+v, %v; want retired with timestamp", retired, err)
	}
}

func TestRetiredAnchorCannotReenable(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 1, "fp-a")
	mustEnable(t, m, "a1")
	if _, err := m.DrainAnchor("a1"); err != nil {
		t.Fatalf("DrainAnchor failed: %v", err)
	}
	if _, err := m.RetireAnchor("a1"); err != nil {
		t.Fatalf("RetireAnchor failed: %v", err)
	}
	if _, err := m.EnableAnchor("a1"); !errors.Is(err, impl.ErrAnchorState) {
		t.Fatalf("enable retired error = %v, want ErrAnchorState", err)
	}
	if _, err := m.DrainAnchor("a1"); !errors.Is(err, impl.ErrAnchorState) {
		t.Fatalf("drain retired error = %v, want ErrAnchorState", err)
	}
	if _, err := m.RetireAnchor("a1"); !errors.Is(err, impl.ErrAnchorState) {
		t.Fatalf("retire retired error = %v, want ErrAnchorState", err)
	}
}

func TestHandshakeRejectsUnknownAnchorAndExpiredCert(t *testing.T) {
	m := newOverlap()
	if _, err := m.Handshake(peerHandshake("peer-1", "fp-a", "missing", overlapNow)); !errors.Is(err, impl.ErrAnchorNotFound) {
		t.Fatalf("unknown anchor error = %v, want ErrAnchorNotFound", err)
	}
	mustAnchor(t, m, "a1", 1, "fp-a")
	mustEnable(t, m, "a1")
	expired := peerHandshake("peer-1", "fp-a", "a1", overlapNow)
	expired.NotAfter = overlapNow
	if _, err := m.Handshake(expired); !errors.Is(err, impl.ErrCertExpired) {
		t.Fatalf("expired cert error = %v, want ErrCertExpired", err)
	}
	blank := peerHandshake(" ", "fp-a", "a1", overlapNow)
	if _, err := m.Handshake(blank); !errors.Is(err, impl.ErrInvalidPeer) {
		t.Fatalf("blank identity error = %v, want ErrInvalidPeer", err)
	}
}

func TestHandshakeRejectsPendingAnchor(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 3, "fp-a")
	decision := mustHandshake(t, m, peerHandshake("peer-1", "fp-a", "a1", overlapNow))
	if decision.Allowed {
		t.Fatalf("pending anchor decision = %+v, want denied", decision)
	}
	if decision.ReasonCode != impl.ReasonAnchorPending {
		t.Fatalf("pending anchor reason = %q, want %q", decision.ReasonCode, impl.ReasonAnchorPending)
	}
	if decision.Generation != 3 || decision.AnchorID != "a1" {
		t.Fatalf("pending anchor decision = %+v, want anchor a1 generation 3", decision)
	}
	if got := m.BindingCount(); got != 0 {
		t.Fatalf("binding count after denied handshake = %d, want 0", got)
	}
}

func TestHandshakeBindsPeerIdentity(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 2, "fp-a")
	mustEnable(t, m, "a1")
	decision := mustHandshake(t, m, peerHandshake("peer-1", "fp-peer", "a1", overlapNow))
	if !decision.Allowed || decision.ReasonCode != impl.ReasonAccepted {
		t.Fatalf("handshake decision = %+v, want accepted", decision)
	}
	binding, ok := m.BindingOf("peer-1")
	if !ok {
		t.Fatal("BindingOf(peer-1) missing after accepted handshake")
	}
	if binding.Fingerprint != "fp-peer" || binding.AnchorID != "a1" || binding.Generation != 2 {
		t.Fatalf("binding = %+v, want fp-peer on a1 generation 2", binding)
	}
	if !binding.BoundAt.Equal(overlapNow) || !binding.LastSeenAt.Equal(overlapNow) {
		t.Fatalf("binding timestamps = %v/%v, want both %v", binding.BoundAt, binding.LastSeenAt, overlapNow)
	}
	if got := m.BindingCount(); got != 1 {
		t.Fatalf("binding count = %d, want 1", got)
	}
}

func TestNewerCertificateRebinds(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 1, "fp-a")
	mustEnable(t, m, "a1")
	first := mustHandshake(t, m, peerHandshake("peer-1", "fp-old", "a1", overlapNow))
	if !first.Allowed {
		t.Fatalf("first handshake = %+v, want allowed", first)
	}
	newer := mustHandshake(t, m, peerHandshake("peer-1", "fp-new", "a1", overlapNow.Add(time.Hour)))
	if !newer.Allowed {
		t.Fatalf("newer certificate handshake = %+v, want allowed", newer)
	}
	binding, _ := m.BindingOf("peer-1")
	if binding.Fingerprint != "fp-new" {
		t.Fatalf("binding after newer cert = %q, want fp-new", binding.Fingerprint)
	}
	older := mustHandshake(t, m, peerHandshake("peer-1", "fp-old", "a1", overlapNow))
	if older.Allowed || older.ReasonCode != impl.ReasonBindingConflict {
		t.Fatalf("older certificate decision = %+v, want binding_conflict", older)
	}
	if binding, _ := m.BindingOf("peer-1"); binding.Fingerprint != "fp-new" {
		t.Fatalf("binding after older cert = %q, want fp-new", binding.Fingerprint)
	}
}

func TestOlderCertificateKeepsBinding(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 1, "fp-a")
	mustEnable(t, m, "a1")
	if decision := mustHandshake(t, m, peerHandshake("peer-1", "fp-new", "a1", overlapNow.Add(time.Hour))); !decision.Allowed {
		t.Fatalf("newer handshake = %+v, want allowed", decision)
	}
	decision := mustHandshake(t, m, peerHandshake("peer-1", "fp-old", "a1", overlapNow))
	if decision.Allowed || decision.ReasonCode != impl.ReasonBindingConflict {
		t.Fatalf("older handshake = %+v, want binding_conflict", decision)
	}
	binding, ok := m.BindingOf("peer-1")
	if !ok || binding.Fingerprint != "fp-new" {
		t.Fatalf("binding after rejected older cert = %+v, %v; want fp-new", binding, ok)
	}
	if got := m.BindingCount(); got != 1 {
		t.Fatalf("binding count = %d, want 1", got)
	}
}

func TestRevokeBindingAllowsRebind(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 1, "fp-a")
	mustEnable(t, m, "a1")
	mustHandshake(t, m, peerHandshake("peer-1", "fp-new", "a1", overlapNow.Add(time.Hour)))
	revoked, err := m.RevokeBinding("peer-1")
	if err != nil {
		t.Fatalf("RevokeBinding failed: %v", err)
	}
	if revoked.Fingerprint != "fp-new" {
		t.Fatalf("revoked binding = %+v, want fp-new", revoked)
	}
	if _, ok := m.BindingOf("peer-1"); ok {
		t.Fatal("BindingOf(peer-1) still present after revoke")
	}
	if got := m.BindingCount(); got != 0 {
		t.Fatalf("binding count after revoke = %d, want 0", got)
	}
	if decision := mustHandshake(t, m, peerHandshake("peer-1", "fp-old", "a1", overlapNow)); !decision.Allowed {
		t.Fatalf("rebind after revoke = %+v, want allowed", decision)
	}
	if _, err := m.RevokeBinding("peer-missing"); !errors.Is(err, impl.ErrBindingNotFound) {
		t.Fatalf("revoke missing binding error = %v, want ErrBindingNotFound", err)
	}
}

func TestSessionLifecycleIdempotentClose(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 1, "fp-a")
	mustEnable(t, m, "a1")
	decision := mustHandshake(t, m, peerHandshake("peer-1", "fp-a", "a1", overlapNow))
	session := mustSession(t, m, "s1", decision)
	if session.State != impl.SessionEstablished || session.AnchorID != "a1" || session.Identity != "peer-1" {
		t.Fatalf("session = %+v, want established on a1 for peer-1", session)
	}
	if _, err := m.EstablishSession("s1", decision); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
	closed, err := m.CloseSession("s1")
	if err != nil || closed.State != impl.SessionClosed || closed.ClosedAt.IsZero() {
		t.Fatalf("close session = %+v, %v; want closed", closed, err)
	}
	again, err := m.CloseSession("s1")
	if err != nil || again.State != impl.SessionClosed || !again.ClosedAt.Equal(closed.ClosedAt) {
		t.Fatalf("second close = %+v, %v; want same closed record", again, err)
	}
	if _, err := m.CloseSession("s-missing"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("close missing session error = %v, want ErrSessionNotFound", err)
	}
	if _, err := m.EstablishSession("s2", impl.HandshakeDecision{Allowed: false}); !errors.Is(err, impl.ErrSessionDenied) {
		t.Fatalf("denied decision session error = %v, want ErrSessionDenied", err)
	}
	if _, err := m.EstablishSession(" ", decision); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank session id error = %v, want ErrInvalidSession", err)
	}
}

func TestRetireBlockedByOpenSession(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 1, "fp-a")
	mustEnable(t, m, "a1")
	decision := mustHandshake(t, m, peerHandshake("peer-1", "fp-a", "a1", overlapNow))
	mustSession(t, m, "s1", decision)
	if _, err := m.DrainAnchor("a1"); err != nil {
		t.Fatalf("DrainAnchor failed: %v", err)
	}
	if _, err := m.RetireAnchor("a1"); !errors.Is(err, impl.ErrAnchorInUse) {
		t.Fatalf("retire with open session error = %v, want ErrAnchorInUse", err)
	}
	if _, err := m.CloseSession("s1"); err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}
	retired, err := m.RetireAnchor("a1")
	if err != nil || retired.State != impl.AnchorRetired {
		t.Fatalf("retire after close = %+v, %v; want retired", retired, err)
	}
	decision = mustHandshake(t, m, peerHandshake("peer-2", "fp-b", "a1", overlapNow))
	if decision.Allowed || decision.ReasonCode != impl.ReasonAnchorRetired {
		t.Fatalf("handshake on retired anchor = %+v, want anchor_retired", decision)
	}
}

func TestConcurrentHandshakeSingleBinding(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 1, "fp-a")
	mustEnable(t, m, "a1")
	const workers = 24
	var wg sync.WaitGroup
	decisions := make(chan impl.HandshakeDecision, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := m.Handshake(peerHandshake("peer-1", "fp-peer", "a1", overlapNow))
			decisions <- decision
			errs <- err
		}()
	}
	wg.Wait()
	close(decisions)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Handshake failed: %v", err)
		}
	}
	for decision := range decisions {
		if !decision.Allowed {
			t.Fatalf("concurrent decision = %+v, want allowed", decision)
		}
	}
	if got := m.BindingCount(); got != 1 {
		t.Fatalf("binding count after race = %d, want 1", got)
	}
	if binding, ok := m.BindingOf("peer-1"); !ok || binding.Fingerprint != "fp-peer" {
		t.Fatalf("binding after race = %+v, %v; want fp-peer", binding, ok)
	}
}

func TestSweepBindingsByRetention(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 1, "fp-a")
	mustEnable(t, m, "a1")
	mustHandshake(t, m, peerHandshake("peer-old", "fp-old", "a1", overlapNow))
	mustHandshake(t, m, peerHandshake("peer-new", "fp-new", "a1", overlapNow))
	m.SetNow(overlapNow.Add(25 * time.Hour))
	mustHandshake(t, m, peerHandshake("peer-new", "fp-new", "a1", overlapNow))
	if got := m.SweepBindings(); got != 1 {
		t.Fatalf("SweepBindings = %d, want 1", got)
	}
	if _, ok := m.BindingOf("peer-old"); ok {
		t.Fatal("stale binding still present after sweep")
	}
	if _, ok := m.BindingOf("peer-new"); !ok {
		t.Fatal("refreshed binding missing after sweep")
	}
	if got := m.BindingCount(); got != 1 {
		t.Fatalf("binding count after sweep = %d, want 1", got)
	}
}

func TestSnapshotRestorePreservesAnchorAndBinding(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 1, "fp-a")
	mustAnchor(t, m, "a2", 2, "fp-b")
	mustEnable(t, m, "a1")
	mustEnable(t, m, "a2")
	if _, err := m.DrainAnchor("a2"); err != nil {
		t.Fatalf("DrainAnchor(a2) failed: %v", err)
	}
	if _, err := m.RetireAnchor("a2"); err != nil {
		t.Fatalf("RetireAnchor(a2) failed: %v", err)
	}
	decision := mustHandshake(t, m, peerHandshake("peer-1", "fp-peer", "a1", overlapNow))
	mustSession(t, m, "s1", decision)
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newOverlap()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if state, ok := restored.AnchorStateOf("a2"); !ok || state.State != impl.AnchorRetired {
		t.Fatalf("restored a2 = %+v, %v; want retired", state, ok)
	}
	if _, err := restored.EnableAnchor("a2"); !errors.Is(err, impl.ErrAnchorState) {
		t.Fatalf("enable restored retired anchor error = %v, want ErrAnchorState", err)
	}
	if binding, ok := restored.BindingOf("peer-1"); !ok || binding.Fingerprint != "fp-peer" {
		t.Fatalf("restored binding = %+v, %v; want fp-peer", binding, ok)
	}
	sessions := restored.SessionsForAnchor("a1")
	if len(sessions) != 1 || sessions[0].ID != "s1" || sessions[0].State != impl.SessionEstablished {
		t.Fatalf("restored sessions = %+v, want s1 established", sessions)
	}
	if _, err := restored.DrainAnchor("a1"); err != nil {
		t.Fatalf("DrainAnchor(a1) on restored failed: %v", err)
	}
	if _, err := restored.RetireAnchor("a1"); !errors.Is(err, impl.ErrAnchorInUse) {
		t.Fatalf("retire restored a1 error = %v, want ErrAnchorInUse", err)
	}
	if _, err := restored.CloseSession("s1"); err != nil {
		t.Fatalf("CloseSession on restored failed: %v", err)
	}
	if _, err := restored.RetireAnchor("a1"); err != nil {
		t.Fatalf("RetireAnchor(a1) after close failed: %v", err)
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	m := newOverlap()
	mustAnchor(t, m, "a1", 1, "fp-a")
	mustEnable(t, m, "a1")
	mustHandshake(t, m, peerHandshake("peer-1", "fp-peer", "a1", overlapNow))
	if err := m.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if state, ok := m.AnchorStateOf("a1"); !ok || state.State != impl.AnchorEnabled {
		t.Fatalf("anchor after bad restore = %+v, %v; want enabled", state, ok)
	}
	if _, ok := m.BindingOf("peer-1"); !ok {
		t.Fatal("binding lost after bad restore")
	}
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := m.BindingCount(); got != 1 {
		t.Fatalf("binding count after bad restore = %d, want 1", got)
	}
}
