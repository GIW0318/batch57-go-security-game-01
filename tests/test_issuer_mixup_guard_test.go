package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-23"
)

func newMixupGuard(cfg impl.MixupConfig) *impl.IssuerMixupGuard {
	return impl.NewIssuerMixupGuard(cfg)
}

func testMixupConfig() impl.MixupConfig {
	return impl.MixupConfig{MaxBindingsPerContext: 4, MaxDiscoveryVersions: 3, BindingTTLRounds: 5}
}

func registerDiscovery(t *testing.T, g *impl.IssuerMixupGuard, issuer string, version int) impl.DiscoverySnapshot {
	t.Helper()
	snapshot, err := g.RegisterDiscovery(issuer, version)
	if err != nil {
		t.Fatalf("RegisterDiscovery(%q, %d) failed: %v", issuer, version, err)
	}
	return snapshot
}

func beginBinding(t *testing.T, g *impl.IssuerMixupGuard, id, contextID, issuer string) impl.IssuerBinding {
	t.Helper()
	binding, err := g.BeginBinding(id, contextID, issuer, "state-"+id, "nonce-"+id)
	if err != nil {
		t.Fatalf("BeginBinding(%q, %q, %q) failed: %v", id, contextID, issuer, err)
	}
	return binding
}

func callbackFor(binding impl.IssuerBinding) impl.Callback {
	return impl.Callback{
		ContextID:  binding.ContextID,
		BindingID:  binding.ID,
		Issuer:     binding.Issuer,
		StateToken: binding.StateToken,
		Nonce:      binding.Nonce,
	}
}

func TestRegisterDiscoveryValidation(t *testing.T) {
	g := newMixupGuard(testMixupConfig())
	if got := g.Config(); got.MaxBindingsPerContext != 4 || got.MaxDiscoveryVersions != 3 || got.BindingTTLRounds != 5 {
		t.Fatalf("Config() = %+v, want the configured limits", got)
	}
	if _, err := g.RegisterDiscovery("  ", 1); !errors.Is(err, impl.ErrInvalidIssuer) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidIssuer", err)
	}
	if _, err := g.RegisterDiscovery("idp-a", 0); !errors.Is(err, impl.ErrDiscoveryRegression) {
		t.Fatalf("zero version error = %v, want ErrDiscoveryRegression", err)
	}
	snapshot := registerDiscovery(t, g, "idp-a", 1)
	if snapshot.Issuer != "idp-a" || snapshot.Version != 1 || !snapshot.Active {
		t.Fatalf("first discovery = %+v, want active idp-a version 1", snapshot)
	}
	if _, err := g.RegisterDiscovery("idp-a", 1); !errors.Is(err, impl.ErrDiscoveryRegression) {
		t.Fatalf("same version error = %v, want ErrDiscoveryRegression", err)
	}
	if _, err := g.RegisterDiscovery("idp-a", 0); !errors.Is(err, impl.ErrDiscoveryRegression) {
		t.Fatalf("older version error = %v, want ErrDiscoveryRegression", err)
	}
	if _, ok := g.ActiveDiscovery("idp-missing"); ok {
		t.Fatalf("ActiveDiscovery on unknown issuer reported metadata")
	}
	if _, ok := g.DiscoveryOf("idp-a", 2); ok {
		t.Fatalf("DiscoveryOf reported an unregistered version")
	}
}

func TestDiscoveryVersionLimit(t *testing.T) {
	cfg := testMixupConfig()
	cfg.MaxDiscoveryVersions = 2
	g := newMixupGuard(cfg)
	registerDiscovery(t, g, "idp-a", 1)
	registerDiscovery(t, g, "idp-a", 2)

	active, ok := g.ActiveDiscovery("idp-a")
	if !ok || active.Version != 2 || !active.Active {
		t.Fatalf("active discovery = %+v, %v; want version 2", active, ok)
	}
	old, ok := g.DiscoveryOf("idp-a", 1)
	if !ok || old.Active {
		t.Fatalf("old discovery = %+v, %v; want inactive version 1", old, ok)
	}
	if _, err := g.RegisterDiscovery("idp-a", 3); !errors.Is(err, impl.ErrDiscoveryLimit) {
		t.Fatalf("over version limit error = %v, want ErrDiscoveryLimit", err)
	}
	registerDiscovery(t, g, "idp-b", 1)
}

func TestBeginBindingValidation(t *testing.T) {
	g := newMixupGuard(testMixupConfig())
	registerDiscovery(t, g, "idp-a", 1)

	if _, err := g.BeginBinding("  ", "ctx-1", "idp-a", "state", "nonce"); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("blank id error = %v, want ErrInvalidBinding", err)
	}
	if _, err := g.BeginBinding("b1", "  ", "idp-a", "state", "nonce"); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("blank context error = %v, want ErrInvalidBinding", err)
	}
	if _, err := g.BeginBinding("b1", "ctx-1", "idp-a", "  ", "nonce"); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("blank state error = %v, want ErrInvalidBinding", err)
	}
	if _, err := g.BeginBinding("b1", "ctx-1", "idp-a", "state", "  "); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("blank nonce error = %v, want ErrInvalidBinding", err)
	}
	if _, err := g.BeginBinding("b1", "ctx-1", "idp-missing", "state", "nonce"); !errors.Is(err, impl.ErrDiscoveryUnknown) {
		t.Fatalf("unknown issuer error = %v, want ErrDiscoveryUnknown", err)
	}

	binding := beginBinding(t, g, "b1", "ctx-1", "idp-a")
	if _, err := g.BeginBinding("b1", "ctx-2", "idp-a", "state", "nonce"); !errors.Is(err, impl.ErrBindingExists) {
		t.Fatalf("duplicate binding error = %v, want ErrBindingExists", err)
	}
	if _, ok := g.BindingState("b-missing"); ok {
		t.Fatalf("BindingState on unknown id reported a binding")
	}
	if binding.ID != "b1" {
		t.Fatalf("binding id = %q, want b1", binding.ID)
	}
}

func TestBeginBindingStoresPending(t *testing.T) {
	g := newMixupGuard(testMixupConfig())
	registerDiscovery(t, g, "idp-a", 1)
	binding := beginBinding(t, g, "b1", "ctx-1", "idp-a")

	if binding.State != impl.BindingPending || binding.DiscoveryVersion != 1 {
		t.Fatalf("new binding = %+v, want pending on discovery version 1", binding)
	}
	if binding.CreatedRound != 0 || binding.ExpiresRound != 5 || binding.SessionID != "" {
		t.Fatalf("new binding timing = %+v, want expiry 5 and no session", binding)
	}
	if got := g.PendingForContext("ctx-1"); got != 1 {
		t.Fatalf("PendingForContext = %d, want 1", got)
	}
	stored, ok := g.BindingState("b1")
	if !ok || stored.StateToken != "state-b1" || stored.Nonce != "nonce-b1" {
		t.Fatalf("BindingState = %+v, %v; want stored state and nonce", stored, ok)
	}
}

func TestContextBindingLimit(t *testing.T) {
	cfg := testMixupConfig()
	cfg.MaxBindingsPerContext = 1
	g := newMixupGuard(cfg)
	registerDiscovery(t, g, "idp-a", 1)

	beginBinding(t, g, "b1", "ctx-1", "idp-a")
	if _, err := g.BeginBinding("b2", "ctx-1", "idp-a", "state-b2", "nonce-b2"); !errors.Is(err, impl.ErrContextLimit) {
		t.Fatalf("second binding in context error = %v, want ErrContextLimit", err)
	}
	beginBinding(t, g, "b3", "ctx-2", "idp-a")
	if _, err := g.CompleteCallback(callbackFor(mustBinding(t, g, "b1"))); err != nil {
		t.Fatalf("callback for b1 failed: %v", err)
	}
	beginBinding(t, g, "b4", "ctx-1", "idp-a")
	if got := g.PendingForContext("ctx-1"); got != 1 {
		t.Fatalf("PendingForContext after reuse = %d, want 1", got)
	}
}

func mustBinding(t *testing.T, g *impl.IssuerMixupGuard, id string) impl.IssuerBinding {
	t.Helper()
	binding, ok := g.BindingState(id)
	if !ok {
		t.Fatalf("BindingState(%q) not found", id)
	}
	return binding
}

func TestCompleteCallbackSuccess(t *testing.T) {
	g := newMixupGuard(testMixupConfig())
	registerDiscovery(t, g, "idp-a", 1)
	beginBinding(t, g, "b1", "ctx-1", "idp-a")

	binding, err := g.CompleteCallback(callbackFor(mustBinding(t, g, "b1")))
	if err != nil {
		t.Fatalf("CompleteCallback failed: %v", err)
	}
	if binding.State != impl.BindingConsumed || binding.SessionID != "session-b1" {
		t.Fatalf("consumed binding = %+v, want consumed with session-b1", binding)
	}
	if got := g.PendingForContext("ctx-1"); got != 0 {
		t.Fatalf("PendingForContext = %d, want 0", got)
	}
}

func TestCallbackStateOrNonceMismatch(t *testing.T) {
	g := newMixupGuard(testMixupConfig())
	registerDiscovery(t, g, "idp-a", 1)
	beginBinding(t, g, "b1", "ctx-1", "idp-a")

	cb := callbackFor(mustBinding(t, g, "b1"))
	cb.StateToken = "wrong-state"
	if _, err := g.CompleteCallback(cb); !errors.Is(err, impl.ErrStateMismatch) {
		t.Fatalf("wrong state error = %v, want ErrStateMismatch", err)
	}
	cb = callbackFor(mustBinding(t, g, "b1"))
	cb.Nonce = "wrong-nonce"
	if _, err := g.CompleteCallback(cb); !errors.Is(err, impl.ErrStateMismatch) {
		t.Fatalf("wrong nonce error = %v, want ErrStateMismatch", err)
	}
	if state := mustBinding(t, g, "b1"); state.State != impl.BindingPending {
		t.Fatalf("binding state after mismatch = %q, want pending", state.State)
	}
}

func TestCallbackWrongContext(t *testing.T) {
	g := newMixupGuard(testMixupConfig())
	registerDiscovery(t, g, "idp-a", 1)
	beginBinding(t, g, "b1", "ctx-1", "idp-a")

	cb := callbackFor(mustBinding(t, g, "b1"))
	cb.ContextID = "ctx-other"
	if _, err := g.CompleteCallback(cb); !errors.Is(err, impl.ErrBindingNotFound) {
		t.Fatalf("wrong context error = %v, want ErrBindingNotFound", err)
	}
	if state := mustBinding(t, g, "b1"); state.State != impl.BindingPending {
		t.Fatalf("binding state after wrong context = %q, want pending", state.State)
	}
}

func TestCallbackConsumedOnce(t *testing.T) {
	g := newMixupGuard(testMixupConfig())
	registerDiscovery(t, g, "idp-a", 1)
	beginBinding(t, g, "b1", "ctx-1", "idp-a")
	cb := callbackFor(mustBinding(t, g, "b1"))
	if _, err := g.CompleteCallback(cb); err != nil {
		t.Fatalf("first callback failed: %v", err)
	}
	if _, err := g.CompleteCallback(cb); !errors.Is(err, impl.ErrBindingConsumed) {
		t.Fatalf("second callback error = %v, want ErrBindingConsumed", err)
	}
}

func TestCallbackExpired(t *testing.T) {
	cfg := testMixupConfig()
	cfg.BindingTTLRounds = 2
	g := newMixupGuard(cfg)
	registerDiscovery(t, g, "idp-a", 1)
	beginBinding(t, g, "b1", "ctx-1", "idp-a")

	g.SetRound(2)
	if _, err := g.CompleteCallback(callbackFor(mustBinding(t, g, "b1"))); !errors.Is(err, impl.ErrBindingExpired) {
		t.Fatalf("expired callback error = %v, want ErrBindingExpired", err)
	}
	if state := mustBinding(t, g, "b1"); state.State != impl.BindingExpired {
		t.Fatalf("binding state after expiry = %q, want expired", state.State)
	}
}

func TestSwitchIssuerRevokesOldBinding(t *testing.T) {
	g := newMixupGuard(testMixupConfig())
	registerDiscovery(t, g, "idp-a", 1)
	registerDiscovery(t, g, "idp-b", 1)
	beginBinding(t, g, "b1", "ctx-1", "idp-a")

	next, err := g.SwitchIssuer("b1", "idp-b")
	if err != nil {
		t.Fatalf("SwitchIssuer failed: %v", err)
	}
	if next.Issuer != "idp-b" || next.State != impl.BindingPending || next.ContextID != "ctx-1" {
		t.Fatalf("switched binding = %+v, want pending idp-b in ctx-1", next)
	}
	if old := mustBinding(t, g, "b1"); old.State != impl.BindingRevoked {
		t.Fatalf("old binding state = %q, want revoked", old.State)
	}
	if _, err := g.CompleteCallback(callbackFor(mustBinding(t, g, "b1"))); !errors.Is(err, impl.ErrBindingRevoked) {
		t.Fatalf("callback on old binding error = %v, want ErrBindingRevoked", err)
	}
	if _, err := g.CompleteCallback(callbackFor(next)); err != nil {
		t.Fatalf("callback on switched binding failed: %v", err)
	}
	if _, err := g.SwitchIssuer(next.ID, "idp-a"); !errors.Is(err, impl.ErrBindingState) {
		t.Fatalf("switch on consumed binding error = %v, want ErrBindingState", err)
	}
	beginBinding(t, g, "b3", "ctx-2", "idp-a")
	if _, err := g.SwitchIssuer("b3", "idp-missing"); !errors.Is(err, impl.ErrDiscoveryUnknown) {
		t.Fatalf("switch to unknown issuer error = %v, want ErrDiscoveryUnknown", err)
	}
}

func TestRevokeBindingIdempotent(t *testing.T) {
	g := newMixupGuard(testMixupConfig())
	registerDiscovery(t, g, "idp-a", 1)
	beginBinding(t, g, "b1", "ctx-1", "idp-a")

	first, err := g.RevokeBinding("b1")
	if err != nil {
		t.Fatalf("first revoke failed: %v", err)
	}
	if first.State != impl.BindingRevoked {
		t.Fatalf("revoked binding = %+v, want revoked", first)
	}
	second, err := g.RevokeBinding("b1")
	if err != nil {
		t.Fatalf("second revoke failed: %v", err)
	}
	if second.State != impl.BindingRevoked {
		t.Fatalf("second revoke = %+v, want revoked", second)
	}
	if _, err := g.CompleteCallback(callbackFor(mustBinding(t, g, "b1"))); !errors.Is(err, impl.ErrBindingRevoked) {
		t.Fatalf("callback after revoke error = %v, want ErrBindingRevoked", err)
	}

	beginBinding(t, g, "b2", "ctx-1", "idp-a")
	if _, err := g.CompleteCallback(callbackFor(mustBinding(t, g, "b2"))); err != nil {
		t.Fatalf("callback for b2 failed: %v", err)
	}
	if _, err := g.RevokeBinding("b2"); !errors.Is(err, impl.ErrBindingConsumed) {
		t.Fatalf("revoke consumed binding error = %v, want ErrBindingConsumed", err)
	}
	if _, err := g.RevokeBinding("b-missing"); !errors.Is(err, impl.ErrBindingNotFound) {
		t.Fatalf("revoke unknown binding error = %v, want ErrBindingNotFound", err)
	}
}

func TestConcurrentCallbacksSingleWinner(t *testing.T) {
	g := newMixupGuard(testMixupConfig())
	registerDiscovery(t, g, "idp-a", 1)
	beginBinding(t, g, "b1", "ctx-1", "idp-a")
	cb := callbackFor(mustBinding(t, g, "b1"))

	const workers = 12
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			_, errs[slot] = g.CompleteCallback(cb)
		}(i)
	}
	wg.Wait()

	winners := 0
	for i := 0; i < workers; i++ {
		if errs[i] == nil {
			winners++
			continue
		}
		if !errors.Is(errs[i], impl.ErrBindingConsumed) {
			t.Fatalf("concurrent callback %d error = %v, want ErrBindingConsumed", i, errs[i])
		}
	}
	if winners != 1 {
		t.Fatalf("winners = %d, want exactly one consuming callback", winners)
	}
	if state := mustBinding(t, g, "b1"); state.State != impl.BindingConsumed {
		t.Fatalf("binding state = %q, want consumed", state.State)
	}
}

func TestSweepExpiredBindings(t *testing.T) {
	cfg := testMixupConfig()
	cfg.BindingTTLRounds = 2
	g := newMixupGuard(cfg)
	registerDiscovery(t, g, "idp-a", 1)
	beginBinding(t, g, "b1", "ctx-1", "idp-a")
	beginBinding(t, g, "b2", "ctx-2", "idp-a")

	g.SetRound(1)
	if got := g.SweepExpired(); got != 0 {
		t.Fatalf("sweep before expiry = %d, want 0", got)
	}
	g.SetRound(2)
	if got := g.SweepExpired(); got != 2 {
		t.Fatalf("sweep at expiry = %d, want 2", got)
	}
	if got := g.PendingForContext("ctx-1"); got != 0 {
		t.Fatalf("PendingForContext after sweep = %d, want 0", got)
	}
	if state := mustBinding(t, g, "b1"); state.State != impl.BindingExpired {
		t.Fatalf("swept binding state = %q, want expired", state.State)
	}
	if got := g.SweepExpired(); got != 0 {
		t.Fatalf("second sweep = %d, want 0", got)
	}
}

func TestSnapshotRestoreAndBadPayload(t *testing.T) {
	cfg := testMixupConfig()
	g := newMixupGuard(cfg)
	registerDiscovery(t, g, "idp-a", 1)
	registerDiscovery(t, g, "idp-b", 1)
	beginBinding(t, g, "b1", "ctx-1", "idp-a")
	if _, err := g.CompleteCallback(callbackFor(mustBinding(t, g, "b1"))); err != nil {
		t.Fatalf("callback for b1 failed: %v", err)
	}
	beginBinding(t, g, "b2", "ctx-1", "idp-a")

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMixupGuard(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	active, ok := restored.ActiveDiscovery("idp-a")
	if !ok || active.Version != 1 || !active.Active {
		t.Fatalf("restored discovery = %+v, %v; want active version 1", active, ok)
	}
	if state := mustBinding(t, restored, "b1"); state.State != impl.BindingConsumed || state.SessionID != "session-b1" {
		t.Fatalf("restored b1 = %+v, want consumed with session-b1", state)
	}
	if state := mustBinding(t, restored, "b2"); state.State != impl.BindingPending {
		t.Fatalf("restored b2 = %+v, want pending", state)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	if state := mustBinding(t, restored, "b2"); state.State != impl.BindingPending {
		t.Fatalf("b2 after rejected restore = %+v, want pending", state)
	}
	if _, err := restored.CompleteCallback(callbackFor(mustBinding(t, restored, "b2"))); err != nil {
		t.Fatalf("callback after restore failed: %v", err)
	}
}
