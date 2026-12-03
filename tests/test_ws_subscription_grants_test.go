package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-safety-net-04"
)

func newGrants(t *testing.T, cfg impl.GrantConfig) *impl.WsSubscriptionGrants {
	t.Helper()
	return impl.NewWsSubscriptionGrants(cfg)
}

func setScopes(t *testing.T, w *impl.WsSubscriptionGrants, subject string, scopes ...string) impl.RevisionResult {
	t.Helper()
	result, err := w.SetScopes(subject, scopes)
	if err != nil {
		t.Fatalf("SetScopes(%s): %v", subject, err)
	}
	return result
}

func connect(t *testing.T, w *impl.WsSubscriptionGrants, connID, subject string, revision int64) impl.Connection {
	t.Helper()
	conn, err := w.RegisterConnection(connID, subject, revision)
	if err != nil {
		t.Fatalf("RegisterConnection(%s): %v", connID, err)
	}
	return conn
}

func grantTopic(t *testing.T, w *impl.WsSubscriptionGrants, connID, grantID, pattern string, revision int64) impl.Grant {
	t.Helper()
	grant, err := w.RequestSubscription(connID, grantID, pattern, revision)
	if err != nil {
		t.Fatalf("RequestSubscription(%s): %v", pattern, err)
	}
	return grant
}

func TestConfigDefaults(t *testing.T) {
	w := impl.NewWsSubscriptionGrants(impl.GrantConfig{})
	cfg := w.Config()
	if cfg.MaxConnections != 100 || cfg.MaxSubscriptionsPerConnection != 32 {
		t.Fatalf("defaults = %+v, want 100/32", cfg)
	}
}

func TestRegisterConnection(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{})
	setScopes(t, w, "alice", "chat.room1")
	conn := connect(t, w, "c1", "alice", 1)
	if conn.State != impl.ConnectionEstablished {
		t.Fatalf("state = %q, want established", conn.State)
	}
	if conn.Revision != 1 {
		t.Fatalf("pinned revision = %d, want 1", conn.Revision)
	}
	if _, err := w.RegisterConnection("c1", "alice", 1); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("duplicate connection = %v, want ErrConnectionExists", err)
	}
}

func TestSetScopesRevision(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{})
	first := setScopes(t, w, "alice", "chat.room2", "chat.room1", "chat.room1")
	if first.OldRevision != 0 || first.NewRevision != 1 {
		t.Fatalf("first revision = %d->%d, want 0->1", first.OldRevision, first.NewRevision)
	}
	scopes, revision, ok := w.Scopes("alice")
	if !ok || revision != 1 {
		t.Fatalf("Scopes revision = %d ok=%v, want 1", revision, ok)
	}
	if len(scopes) != 2 || scopes[0] != "chat.room1" || scopes[1] != "chat.room2" {
		t.Fatalf("scopes = %v, want sorted unique pair", scopes)
	}
	second := setScopes(t, w, "alice", "chat.room1", "chat.room2")
	if second.OldRevision != 1 || second.NewRevision != 2 {
		t.Fatalf("second revision = %d->%d, want 1->2", second.OldRevision, second.NewRevision)
	}
}

func TestRequestSubscriptionGranted(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{})
	setScopes(t, w, "alice", "chat.room1")
	connect(t, w, "c1", "alice", 1)
	grant := grantTopic(t, w, "c1", "g1", "chat.room1", 1)
	if grant.State != impl.GrantGranted {
		t.Fatalf("state = %q, want granted", grant.State)
	}
	if grant.Revision != 1 || grant.ConnectionID != "c1" {
		t.Fatalf("grant = %+v, want revision 1 on c1", grant)
	}
	if len(w.GrantsForConnection("c1")) != 1 {
		t.Fatalf("grant count = %d, want 1", len(w.GrantsForConnection("c1")))
	}
}

func TestRequestSubscriptionStaleRevision(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{})
	setScopes(t, w, "alice", "chat.#")
	connect(t, w, "c1", "alice", 1)
	setScopes(t, w, "alice", "chat.#")
	if _, err := w.RequestSubscription("c1", "g1", "chat.room1", 1); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("stale revision request = %v, want ErrRevisionStale", err)
	}
}

func TestRequestSubscriptionDuplicate(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{})
	setScopes(t, w, "alice", "chat.room1")
	connect(t, w, "c1", "alice", 1)
	grantTopic(t, w, "c1", "g1", "chat.room1", 1)
	again, err := w.RequestSubscription("c1", "g2", "chat.room1", 1)
	if err != nil {
		t.Fatalf("duplicate request: %v", err)
	}
	if again.GrantID != "g1" {
		t.Fatalf("duplicate request grant = %q, want existing g1", again.GrantID)
	}
	if got := len(w.GrantsForConnection("c1")); got != 1 {
		t.Fatalf("grant count = %d, want 1", got)
	}
}

func TestRequestSubscriptionLimit(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{MaxSubscriptionsPerConnection: 1})
	setScopes(t, w, "alice", "chat.#")
	connect(t, w, "c1", "alice", 1)
	grantTopic(t, w, "c1", "g1", "chat.room1", 1)
	if _, err := w.RequestSubscription("c1", "g2", "chat.room2", 1); !errors.Is(err, impl.ErrSubscriptionLimit) {
		t.Fatalf("over-limit subscription = %v, want ErrSubscriptionLimit", err)
	}
}

func TestRequestSubscriptionScopeDenied(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{})
	setScopes(t, w, "alice", "chat.#")
	connect(t, w, "c1", "alice", 1)
	if _, err := w.RequestSubscription("c1", "g1", "metrics.cpu", 1); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("outside-scope request = %v, want ErrScopeDenied", err)
	}
}

func TestDeliverSeqMonotonic(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{})
	setScopes(t, w, "alice", "chat.room1")
	connect(t, w, "c1", "alice", 1)
	grantTopic(t, w, "c1", "g1", "chat.room1", 1)
	if _, err := w.Deliver("c1", "chat.room1", 1); err != nil {
		t.Fatalf("deliver seq 1: %v", err)
	}
	receipt, err := w.Deliver("c1", "chat.room1", 2)
	if err != nil {
		t.Fatalf("deliver seq 2: %v", err)
	}
	if receipt.GrantID != "g1" || receipt.Seq != 2 {
		t.Fatalf("receipt = %+v, want g1 at seq 2", receipt)
	}
	if _, err := w.Deliver("c1", "chat.room1", 1); !errors.Is(err, impl.ErrSeqReplay) {
		t.Fatalf("deliver old seq = %v, want ErrSeqReplay", err)
	}
	if _, err := w.Deliver("c1", "chat.room1", 2); !errors.Is(err, impl.ErrSeqReplay) {
		t.Fatalf("deliver repeated seq = %v, want ErrSeqReplay", err)
	}
}

func TestDeliverNotGranted(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{})
	setScopes(t, w, "alice", "chat.room1")
	connect(t, w, "c1", "alice", 1)
	grantTopic(t, w, "c1", "g1", "chat.room1", 1)
	if _, err := w.Deliver("c1", "metrics.cpu", 1); !errors.Is(err, impl.ErrNotGranted) {
		t.Fatalf("undeliverable topic = %v, want ErrNotGranted", err)
	}
}

func TestNarrowRevokes(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{})
	setScopes(t, w, "alice", "chat.room1", "chat.room2")
	connect(t, w, "c1", "alice", 1)
	grantTopic(t, w, "c1", "g1", "chat.room1", 1)
	grantTopic(t, w, "c1", "g2", "chat.room2", 1)
	result := setScopes(t, w, "alice", "chat.room1")
	if len(result.RevokedGrants) != 1 || result.RevokedGrants[0] != "g2" {
		t.Fatalf("revoked = %v, want [g2]", result.RevokedGrants)
	}
	if len(result.RetainedGrants) != 1 || result.RetainedGrants[0] != "g1" {
		t.Fatalf("retained = %v, want [g1]", result.RetainedGrants)
	}
	if len(result.AffectedConnections) != 1 || result.AffectedConnections[0] != "c1" {
		t.Fatalf("affected = %v, want [c1]", result.AffectedConnections)
	}
	revoked, ok := w.GrantState("g2")
	if !ok || revoked.State != impl.GrantRevoked || revoked.RevokedReason != impl.ReasonScopeNarrowed {
		t.Fatalf("revoked grant = %+v ok=%v", revoked, ok)
	}
	if _, err := w.Deliver("c1", "chat.room2", 1); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("delivery on narrowed topic = %v, want ErrGrantRevoked", err)
	}
	receipt, err := w.Deliver("c1", "chat.room1", 1)
	if err != nil {
		t.Fatalf("delivery on retained topic: %v", err)
	}
	if receipt.Revision != 2 {
		t.Fatalf("delivery revision = %d, want 2", receipt.Revision)
	}
}

func TestRevokeGrantIdempotent(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{})
	setScopes(t, w, "alice", "chat.room1")
	connect(t, w, "c1", "alice", 1)
	grantTopic(t, w, "c1", "g1", "chat.room1", 1)
	first, err := w.RevokeGrant("g1", "")
	if err != nil {
		t.Fatalf("RevokeGrant: %v", err)
	}
	if first.State != impl.GrantRevoked || first.RevokedReason != impl.ReasonManual {
		t.Fatalf("revoked grant = %+v, want manual revocation", first)
	}
	second, err := w.RevokeGrant("g1", "second")
	if err != nil {
		t.Fatalf("second RevokeGrant: %v", err)
	}
	if second.RevokedReason != impl.ReasonManual {
		t.Fatalf("second revoke changed reason to %q", second.RevokedReason)
	}
	if _, err := w.Deliver("c1", "chat.room1", 1); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("delivery after revoke = %v, want ErrGrantRevoked", err)
	}
	if _, err := w.RequestSubscription("c1", "g2", "chat.room1", 1); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("resubscribe after revoke = %v, want ErrGrantRevoked", err)
	}
}

func TestDrainingRejectsNewSubscription(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{})
	setScopes(t, w, "alice", "chat.#")
	connect(t, w, "c1", "alice", 1)
	grantTopic(t, w, "c1", "g1", "chat.room1", 1)
	draining, err := w.CloseConnection("c1")
	if err != nil {
		t.Fatalf("CloseConnection: %v", err)
	}
	if draining.State != impl.ConnectionDraining {
		t.Fatalf("state = %q, want draining", draining.State)
	}
	if _, err := w.RequestSubscription("c1", "g2", "chat.room2", 1); !errors.Is(err, impl.ErrConnectionDraining) {
		t.Fatalf("subscription during drain = %v, want ErrConnectionDraining", err)
	}
	if _, err := w.Deliver("c1", "chat.room1", 1); err != nil {
		t.Fatalf("delivery during drain: %v", err)
	}
	closed, err := w.FinalizeConnection("c1")
	if err != nil {
		t.Fatalf("FinalizeConnection: %v", err)
	}
	if closed.State != impl.ConnectionClosed {
		t.Fatalf("state = %q, want closed", closed.State)
	}
	if _, err := w.RequestSubscription("c1", "g3", "chat.room3", 1); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("subscription after close = %v, want ErrConnectionClosed", err)
	}
	if _, err := w.Deliver("c1", "chat.room1", 2); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("delivery after close = %v, want ErrConnectionClosed", err)
	}
}

func TestSnapshotRestore(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{})
	setScopes(t, w, "alice", "chat.room1")
	connect(t, w, "c1", "alice", 1)
	grantTopic(t, w, "c1", "g1", "chat.room1", 1)
	if _, err := w.Deliver("c1", "chat.room1", 5); err != nil {
		t.Fatalf("deliver seq 5: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := impl.NewWsSubscriptionGrants(impl.GrantConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	grant, ok := restored.GrantState("g1")
	if !ok || grant.State != impl.GrantGranted || grant.LastSeq != 5 {
		t.Fatalf("restored grant = %+v ok=%v, want granted at seq 5", grant, ok)
	}
	conn, ok := restored.ConnectionState("c1")
	if !ok || conn.LastDeliverySeq != 5 {
		t.Fatalf("restored connection = %+v ok=%v", conn, ok)
	}
	if _, err := restored.Deliver("c1", "chat.room1", 6); err != nil {
		t.Fatalf("delivery after restore: %v", err)
	}
	if err := restored.Restore([]byte("[]")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.GrantState("g1"); !ok {
		t.Fatalf("state changed after rejected restore")
	}
}

func TestConnectionLimit(t *testing.T) {
	w := newGrants(t, impl.GrantConfig{MaxConnections: 1})
	setScopes(t, w, "alice", "chat.room1")
	connect(t, w, "c1", "alice", 1)
	if _, err := w.RegisterConnection("c2", "alice", 1); !errors.Is(err, impl.ErrConnectionLimit) {
		t.Fatalf("second connection = %v, want ErrConnectionLimit", err)
	}
}
