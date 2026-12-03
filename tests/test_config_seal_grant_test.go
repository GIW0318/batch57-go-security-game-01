package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-sys-20"
)

var sealNow = time.Date(2026, 8, 12, 10, 0, 0, 0, time.UTC)

func sealConfig() impl.SealConfig {
	return impl.SealConfig{
		MaxKeys:                6,
		MaxGrants:              12,
		MaxPendingGrantsPerKey: 3,
		GrantTTL:               time.Hour,
	}
}

func newSealGuard(cfg impl.SealConfig) *impl.ConfigSealGrant {
	g := impl.NewConfigSealGrant(cfg)
	g.SetNow(sealNow)
	return g
}

func mustKey(t *testing.T, g *impl.ConfigSealGrant, keyID, value string) impl.KeySeal {
	t.Helper()
	seal, err := g.RegisterKey(keyID, value)
	if err != nil {
		t.Fatalf("RegisterKey(%q, %q) failed: %v", keyID, value, err)
	}
	return seal
}

func mustGrant(t *testing.T, g *impl.ConfigSealGrant, keyID, newValue string) impl.Grant {
	t.Helper()
	grant, err := g.IssueGrant(keyID, newValue)
	if err != nil {
		t.Fatalf("IssueGrant(%q, %q) failed: %v", keyID, newValue, err)
	}
	return grant
}

func TestRegisterKeyValidation(t *testing.T) {
	cfg := sealConfig()
	g := newSealGuard(cfg)
	if got := g.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	if _, err := g.RegisterKey(" ", "v1"); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
	if _, err := g.RegisterKey("k1", ""); !errors.Is(err, impl.ErrInvalidValue) {
		t.Fatalf("blank value error = %v, want ErrInvalidValue", err)
	}
	seal := mustKey(t, g, "k1", "v1")
	if seal.State != impl.KeyWritable || seal.Version != 1 || seal.Digest == "" || seal.Value != "v1" {
		t.Fatalf("registered key = %+v, want writable version 1", seal)
	}
	if !seal.UpdatedAt.Equal(sealNow) {
		t.Fatalf("updated at = %v, want %v", seal.UpdatedAt, sealNow)
	}
	if _, err := g.RegisterKey("k1", "v2"); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	if _, ok := g.KeySealOf("k1"); !ok {
		t.Fatal("KeySealOf(k1) not found")
	}
	if _, ok := g.KeySealOf("missing"); ok {
		t.Fatal("KeySealOf reported an unknown key")
	}
	limited := newSealGuard(impl.SealConfig{MaxKeys: 1, MaxGrants: 4, MaxPendingGrantsPerKey: 1, GrantTTL: time.Hour})
	mustKey(t, limited, "only", "v1")
	if _, err := limited.RegisterKey("second", "v1"); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("key over limit error = %v, want ErrKeyLimit", err)
	}
}

func TestWriteKeyOnlyWritable(t *testing.T) {
	g := newSealGuard(sealConfig())
	first := mustKey(t, g, "k1", "v1")
	written, err := g.WriteKey("k1", "v2")
	if err != nil {
		t.Fatalf("WriteKey failed: %v", err)
	}
	if written.Value != "v2" || written.Version != 2 || written.Digest == first.Digest {
		t.Fatalf("written key = %+v, want version 2 with new digest", written)
	}
	if _, err := g.WriteKey("k1", "v2"); !errors.Is(err, impl.ErrNoChange) {
		t.Fatalf("unchanged write error = %v, want ErrNoChange", err)
	}
	if _, err := g.WriteKey("missing", "v3"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown key error = %v, want ErrKeyNotFound", err)
	}
	if _, err := g.WriteKey("k1", ""); !errors.Is(err, impl.ErrInvalidValue) {
		t.Fatalf("blank write error = %v, want ErrInvalidValue", err)
	}
	if _, err := g.FreezeKey("k1"); err != nil {
		t.Fatalf("FreezeKey failed: %v", err)
	}
	if _, err := g.WriteKey("k1", "v3"); !errors.Is(err, impl.ErrKeyFrozen) {
		t.Fatalf("write on frozen key error = %v, want ErrKeyFrozen", err)
	}
	if _, err := g.SealKey("k1"); err != nil {
		t.Fatalf("SealKey failed: %v", err)
	}
	if _, err := g.WriteKey("k1", "v4"); !errors.Is(err, impl.ErrKeySealed) {
		t.Fatalf("write on sealed key error = %v, want ErrKeySealed", err)
	}
}

func TestStateMonotonic(t *testing.T) {
	g := newSealGuard(sealConfig())
	mustKey(t, g, "k1", "v1")
	frozen, err := g.FreezeKey("k1")
	if err != nil || frozen.State != impl.KeyFrozen {
		t.Fatalf("FreezeKey = %+v, %v", frozen, err)
	}
	again, err := g.FreezeKey("k1")
	if err != nil || again.State != impl.KeyFrozen {
		t.Fatalf("second FreezeKey = %+v, %v", again, err)
	}
	sealed, err := g.SealKey("k1")
	if err != nil || sealed.State != impl.KeySealed {
		t.Fatalf("SealKey = %+v, %v", sealed, err)
	}
	if _, err := g.FreezeKey("k1"); !errors.Is(err, impl.ErrStateRegression) {
		t.Fatalf("relax attempt error = %v, want ErrStateRegression", err)
	}
	if again, err := g.SealKey("k1"); err != nil || again.State != impl.KeySealed {
		t.Fatalf("second SealKey = %+v, %v", again, err)
	}
	if _, err := g.FreezeKey("missing"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown freeze error = %v, want ErrKeyNotFound", err)
	}
}

func TestHardenBatchAtomic(t *testing.T) {
	g := newSealGuard(sealConfig())
	mustKey(t, g, "k1", "v1")
	mustKey(t, g, "k2", "v2")
	if _, err := g.HardenBatch([]string{"k1", "missing"}); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown key in batch error = %v, want ErrKeyNotFound", err)
	}
	if seal, _ := g.KeySealOf("k1"); seal.State != impl.KeyWritable {
		t.Fatalf("k1 after rejected batch = %+v, want writable", seal)
	}
	if _, err := g.HardenBatch([]string{"k1", "k1"}); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("duplicate key in batch error = %v, want ErrInvalidKey", err)
	}
	if _, err := g.HardenBatch(nil); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("empty batch error = %v, want ErrInvalidKey", err)
	}
	batch, err := g.HardenBatch([]string{"k1", "k2"})
	if err != nil {
		t.Fatalf("HardenBatch failed: %v", err)
	}
	if len(batch) != 2 || batch[0].State != impl.KeyFrozen || batch[1].State != impl.KeyFrozen {
		t.Fatalf("batch result = %+v, want both frozen", batch)
	}
	batch, err = g.HardenBatch([]string{"k1"})
	if err != nil || batch[0].State != impl.KeySealed {
		t.Fatalf("second harden = %+v, %v; want sealed", batch, err)
	}
	batch, err = g.HardenBatch([]string{"k1"})
	if err != nil || batch[0].State != impl.KeySealed {
		t.Fatalf("third harden = %+v, %v; want sealed unchanged", batch, err)
	}
}

func TestIssueGrantBindingAndSealedRejection(t *testing.T) {
	g := newSealGuard(sealConfig())
	seal := mustKey(t, g, "k1", "v1")
	if _, err := g.IssueGrant("missing", "v2"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown key error = %v, want ErrKeyNotFound", err)
	}
	if _, err := g.IssueGrant("k1", ""); !errors.Is(err, impl.ErrInvalidValue) {
		t.Fatalf("blank value error = %v, want ErrInvalidValue", err)
	}
	if _, err := g.IssueGrant("k1", "v1"); !errors.Is(err, impl.ErrNoChange) {
		t.Fatalf("unchanged value error = %v, want ErrNoChange", err)
	}
	grant := mustGrant(t, g, "k1", "v2")
	if grant.State != impl.GrantPending || grant.KeyID != "k1" || grant.BoundState != impl.KeyWritable {
		t.Fatalf("grant = %+v, want pending writable grant", grant)
	}
	if grant.OldDigest != seal.Digest || grant.NewDigest == seal.Digest {
		t.Fatalf("grant digests = %q/%q, want old %q and a new digest", grant.OldDigest, grant.NewDigest, seal.Digest)
	}
	if !grant.ExpiresAt.Equal(sealNow.Add(time.Hour)) {
		t.Fatalf("grant expiry = %v, want %v", grant.ExpiresAt, sealNow.Add(time.Hour))
	}
	if stored, ok := g.GrantOf(grant.ID); !ok || stored != grant {
		t.Fatalf("GrantOf = %+v, %v; want %+v", stored, ok, grant)
	}
	if _, ok := g.GrantOf("grant-99"); ok {
		t.Fatal("GrantOf reported an unknown grant")
	}
	if _, err := g.SealKey("k1"); err != nil {
		t.Fatalf("SealKey failed: %v", err)
	}
	if _, err := g.IssueGrant("k1", "v3"); !errors.Is(err, impl.ErrKeySealed) {
		t.Fatalf("grant on sealed key error = %v, want ErrKeySealed", err)
	}
	if _, _, err := g.RedeemGrant("grant-99", "v2"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("unknown grant redeem error = %v, want ErrGrantNotFound", err)
	}
	if _, err := g.VoidGrant("grant-99"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("unknown grant void error = %v, want ErrGrantNotFound", err)
	}
}

func TestGrantLimits(t *testing.T) {
	cfg := sealConfig()
	cfg.MaxPendingGrantsPerKey = 1
	cfg.MaxGrants = 2
	g := newSealGuard(cfg)
	mustKey(t, g, "k1", "v1")
	mustKey(t, g, "k2", "v1")
	mustGrant(t, g, "k1", "v2")
	if _, err := g.IssueGrant("k1", "v3"); !errors.Is(err, impl.ErrGrantLimit) {
		t.Fatalf("per-key grant limit error = %v, want ErrGrantLimit", err)
	}
	mustGrant(t, g, "k2", "v2")
	if _, err := g.IssueGrant("k2", "v3"); !errors.Is(err, impl.ErrGrantLimit) {
		t.Fatalf("total grant limit error = %v, want ErrGrantLimit", err)
	}
	if grants := g.Grants(); len(grants) != 2 {
		t.Fatalf("grants = %+v, want two records", grants)
	}
}

func TestRedeemGrantWritesOnce(t *testing.T) {
	g := newSealGuard(sealConfig())
	mustKey(t, g, "k1", "v1")
	grant := mustGrant(t, g, "k1", "v2")
	seal, redeemed, err := g.RedeemGrant(grant.ID, "v2")
	if err != nil {
		t.Fatalf("RedeemGrant failed: %v", err)
	}
	if seal.Value != "v2" || seal.Version != 2 || seal.Digest == grant.OldDigest {
		t.Fatalf("redeemed key = %+v, want version 2 with the new value", seal)
	}
	if redeemed.State != impl.GrantRedeemed || !redeemed.RedeemedAt.Equal(sealNow) {
		t.Fatalf("redeemed grant = %+v", redeemed)
	}
	againSeal, againGrant, err := g.RedeemGrant(grant.ID, "v2")
	if err != nil {
		t.Fatalf("second redeem failed: %v", err)
	}
	if againSeal.Version != 2 || againGrant.State != impl.GrantRedeemed {
		t.Fatalf("second redeem = %+v, %+v; want unchanged", againSeal, againGrant)
	}
	if keys := g.Keys(); len(keys) != 1 || keys[0].Version != 2 {
		t.Fatalf("keys = %+v, want one key at version 2", keys)
	}
}

func TestRedeemWrongValueRejected(t *testing.T) {
	g := newSealGuard(sealConfig())
	mustKey(t, g, "k1", "v1")
	grant := mustGrant(t, g, "k1", "v2")
	if _, _, err := g.RedeemGrant(grant.ID, "v3"); !errors.Is(err, impl.ErrGrantMismatch) {
		t.Fatalf("wrong value error = %v, want ErrGrantMismatch", err)
	}
	seal, ok := g.KeySealOf("k1")
	if !ok || seal.Value != "v1" || seal.Version != 1 {
		t.Fatalf("key after mismatch = %+v, %v; want unchanged", seal, ok)
	}
	stored, _ := g.GrantOf(grant.ID)
	if stored.State != impl.GrantPending {
		t.Fatalf("grant after mismatch = %+v, want pending", stored)
	}
	if _, _, err := g.RedeemGrant(grant.ID, "v2"); err != nil {
		t.Fatalf("redeem with bound value failed: %v", err)
	}
}

func TestRedeemStaleDigestRejected(t *testing.T) {
	g := newSealGuard(sealConfig())
	mustKey(t, g, "k1", "v1")
	first := mustGrant(t, g, "k1", "v2")
	second := mustGrant(t, g, "k1", "v3")
	if _, _, err := g.RedeemGrant(second.ID, "v3"); err != nil {
		t.Fatalf("redeem second grant failed: %v", err)
	}
	if _, _, err := g.RedeemGrant(first.ID, "v2"); !errors.Is(err, impl.ErrGrantStale) {
		t.Fatalf("stale grant error = %v, want ErrGrantStale", err)
	}
	seal, _ := g.KeySealOf("k1")
	if seal.Value != "v3" || seal.Version != 2 {
		t.Fatalf("key after stale grant = %+v, want v3 at version 2", seal)
	}
	stored, _ := g.GrantOf(first.ID)
	if stored.State != impl.GrantPending {
		t.Fatalf("stale grant state = %+v, want pending", stored)
	}
}

func TestRedeemAfterFreezeRejected(t *testing.T) {
	g := newSealGuard(sealConfig())
	mustKey(t, g, "k1", "v1")
	grant := mustGrant(t, g, "k1", "v2")
	if _, err := g.FreezeKey("k1"); err != nil {
		t.Fatalf("FreezeKey failed: %v", err)
	}
	if _, _, err := g.RedeemGrant(grant.ID, "v2"); !errors.Is(err, impl.ErrGrantStale) {
		t.Fatalf("grant issued before freeze error = %v, want ErrGrantStale", err)
	}
	seal, _ := g.KeySealOf("k1")
	if seal.Value != "v1" || seal.Version != 1 || seal.State != impl.KeyFrozen {
		t.Fatalf("key after rejected redeem = %+v, want frozen v1", seal)
	}
}

func TestRedeemOnFrozenKeySucceeds(t *testing.T) {
	g := newSealGuard(sealConfig())
	mustKey(t, g, "k1", "v1")
	if _, err := g.FreezeKey("k1"); err != nil {
		t.Fatalf("FreezeKey failed: %v", err)
	}
	grant := mustGrant(t, g, "k1", "v2")
	if grant.BoundState != impl.KeyFrozen {
		t.Fatalf("grant bound state = %q, want frozen", grant.BoundState)
	}
	seal, redeemed, err := g.RedeemGrant(grant.ID, "v2")
	if err != nil {
		t.Fatalf("RedeemGrant on frozen key failed: %v", err)
	}
	if seal.Value != "v2" || seal.Version != 2 || seal.State != impl.KeyFrozen {
		t.Fatalf("frozen key after redeem = %+v, want v2 still frozen", seal)
	}
	if redeemed.State != impl.GrantRedeemed {
		t.Fatalf("grant = %+v, want redeemed", redeemed)
	}
}

func TestExpiryVoidsGrant(t *testing.T) {
	g := newSealGuard(sealConfig())
	mustKey(t, g, "k1", "v1")
	expired := mustGrant(t, g, "k1", "v2")
	g.SetNow(sealNow.Add(time.Hour))
	if _, _, err := g.RedeemGrant(expired.ID, "v2"); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("expired redeem error = %v, want ErrGrantExpired", err)
	}
	stored, _ := g.GrantOf(expired.ID)
	if stored.State != impl.GrantVoid || stored.VoidedAt.IsZero() {
		t.Fatalf("expired grant = %+v, want void with timestamp", stored)
	}
	if _, _, err := g.RedeemGrant(expired.ID, "v2"); !errors.Is(err, impl.ErrGrantVoid) {
		t.Fatalf("redeem after expiry void error = %v, want ErrGrantVoid", err)
	}
	mustKey(t, g, "k2", "v1")
	live := mustGrant(t, g, "k2", "v2")
	g.SetNow(sealNow.Add(90 * time.Minute))
	if _, _, err := g.RedeemGrant(live.ID, "v2"); err != nil {
		t.Fatalf("live grant redeem failed: %v", err)
	}
}

func TestVoidGrantRules(t *testing.T) {
	g := newSealGuard(sealConfig())
	mustKey(t, g, "k1", "v1")
	pending := mustGrant(t, g, "k1", "v2")
	voided, err := g.VoidGrant(pending.ID)
	if err != nil || voided.State != impl.GrantVoid || voided.VoidedAt.IsZero() {
		t.Fatalf("VoidGrant = %+v, %v", voided, err)
	}
	again, err := g.VoidGrant(pending.ID)
	if err != nil || again.State != impl.GrantVoid || !again.VoidedAt.Equal(voided.VoidedAt) {
		t.Fatalf("second VoidGrant = %+v, %v; want unchanged void", again, err)
	}
	if _, _, err := g.RedeemGrant(pending.ID, "v2"); !errors.Is(err, impl.ErrGrantVoid) {
		t.Fatalf("redeem void grant error = %v, want ErrGrantVoid", err)
	}
	mustKey(t, g, "k2", "v1")
	redeemed := mustGrant(t, g, "k2", "v2")
	if _, _, err := g.RedeemGrant(redeemed.ID, "v2"); err != nil {
		t.Fatalf("redeem failed: %v", err)
	}
	if _, err := g.VoidGrant(redeemed.ID); !errors.Is(err, impl.ErrGrantRedeemed) {
		t.Fatalf("void redeemed grant error = %v, want ErrGrantRedeemed", err)
	}
}

func TestSnapshotRestoreKeepsKeysAndGrants(t *testing.T) {
	g := newSealGuard(sealConfig())
	mustKey(t, g, "k1", "v1")
	mustKey(t, g, "k2", "v1")
	if _, err := g.WriteKey("k1", "v2"); err != nil {
		t.Fatalf("WriteKey failed: %v", err)
	}
	if _, err := g.FreezeKey("k1"); err != nil {
		t.Fatalf("FreezeKey failed: %v", err)
	}
	grant := mustGrant(t, g, "k1", "v3")
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSealGuard(sealConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	seal, ok := restored.KeySealOf("k1")
	if !ok || seal.Value != "v2" || seal.Version != 2 || seal.State != impl.KeyFrozen || seal.Digest == "" {
		t.Fatalf("restored key = %+v, %v", seal, ok)
	}
	stored, ok := restored.GrantOf(grant.ID)
	if !ok || stored.State != impl.GrantPending || stored.NewDigest != grant.NewDigest || !stored.ExpiresAt.Equal(grant.ExpiresAt) {
		t.Fatalf("restored grant = %+v, %v", stored, ok)
	}
	if keys := restored.Keys(); len(keys) != 2 {
		t.Fatalf("restored keys = %+v, want two", keys)
	}
	if _, _, err := restored.RedeemGrant(grant.ID, "v3"); err != nil {
		t.Fatalf("redeem after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("{bad snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	after, ok := restored.KeySealOf("k1")
	if !ok || after.Value != "v3" || after.Version != 3 {
		t.Fatalf("key after malformed restore = %+v, %v; want unchanged", after, ok)
	}
}

func TestConcurrentRedeemSingleWrite(t *testing.T) {
	g := newSealGuard(sealConfig())
	mustKey(t, g, "k1", "v1")
	grant := mustGrant(t, g, "k1", "v2")
	const workers = 24
	var wg sync.WaitGroup
	seals := make(chan impl.KeySeal, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			seal, _, err := g.RedeemGrant(grant.ID, "v2")
			seals <- seal
			errs <- err
		}()
	}
	wg.Wait()
	close(seals)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent redeem failed: %v", err)
		}
	}
	for seal := range seals {
		if seal.Version != 2 || seal.Value != "v2" {
			t.Fatalf("concurrent seal = %+v, want version 2 value v2", seal)
		}
	}
	stored, ok := g.KeySealOf("k1")
	if !ok || stored.Version != 2 {
		t.Fatalf("final key = %+v, %v; want version 2", stored, ok)
	}
	if grantRecord, _ := g.GrantOf(grant.ID); grantRecord.State != impl.GrantRedeemed {
		t.Fatalf("final grant = %+v, want redeemed", grantRecord)
	}
}
