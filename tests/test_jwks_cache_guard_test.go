package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-21"
)

type scriptedLoader struct {
	mu    sync.Mutex
	calls int
	plan  []impl.KeySetSnapshot
	err   error
}

func (l *scriptedLoader) load(setID string) (impl.KeySetSnapshot, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	if l.err != nil {
		return impl.KeySetSnapshot{}, l.err
	}
	if len(l.plan) == 0 {
		return impl.KeySetSnapshot{}, errors.New("empty load plan")
	}
	idx := l.calls - 1
	if idx >= len(l.plan) {
		idx = len(l.plan) - 1
	}
	return cloneSet(l.plan[idx]), nil
}

func cloneSet(snap impl.KeySetSnapshot) impl.KeySetSnapshot {
	return impl.KeySetSnapshot{
		SetID:   snap.SetID,
		Version: snap.Version,
		Keys:    append([]impl.KeyEntry(nil), snap.Keys...),
	}
}

func (l *scriptedLoader) callCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls
}

func (l *scriptedLoader) fail(err error) {
	l.mu.Lock()
	l.err = err
	l.mu.Unlock()
}

func key(kid, use, alg string) impl.KeyEntry {
	return impl.KeyEntry{Kid: kid, Use: use, Alg: alg}
}

func keySet(id string, keys ...impl.KeyEntry) impl.KeySetSnapshot {
	return impl.KeySetSnapshot{SetID: id, Keys: keys}
}

func testConfig() impl.JwksConfig {
	return impl.JwksConfig{MaxKeys: 8, MaxNegative: 4, MaxUnknownPerLoad: 8, GraceRounds: 4, NegativeTTLRounds: 3}
}

func newGuard(t *testing.T, cfg impl.JwksConfig, loader *scriptedLoader) *impl.JwksCacheGuard {
	t.Helper()
	return impl.NewJwksCacheGuard(cfg, loader.load)
}

func mustLoad(t *testing.T, g *impl.JwksCacheGuard, setID string) impl.KeySetSnapshot {
	t.Helper()
	snap, err := g.LoadKeySet(setID)
	if err != nil {
		t.Fatalf("LoadKeySet(%q) failed: %v", setID, err)
	}
	return snap
}

func mustVerify(t *testing.T, g *impl.JwksCacheGuard, setID, kid, use, alg string) impl.KeyEntry {
	t.Helper()
	entry, err := g.VerifyKey(setID, kid, use, alg)
	if err != nil {
		t.Fatalf("VerifyKey(%q, %q) failed: %v", setID, kid, err)
	}
	return entry
}

func TestConfigAndInitialState(t *testing.T) {
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1", key("k1", "sig", "RS256"))}}
	g := newGuard(t, testConfig(), loader)

	cfg := g.Config()
	if cfg.MaxKeys != 8 || cfg.MaxNegative != 4 || cfg.MaxUnknownPerLoad != 8 || cfg.GraceRounds != 4 || cfg.NegativeTTLRounds != 3 {
		t.Fatalf("Config() = %+v, want the configured limits", cfg)
	}
	if got := g.NegativeCacheSize("ks-1"); got != 0 {
		t.Fatalf("NegativeCacheSize on fresh cache = %d, want 0", got)
	}
	if _, ok := g.UnknownState("ks-1", "kid-x"); ok {
		t.Fatalf("UnknownState on fresh cache reported an entry")
	}
	if _, err := g.VerifyKey("ks-1", "k1", "sig", "RS256"); !errors.Is(err, impl.ErrKeySetMissing) {
		t.Fatalf("VerifyKey before load error = %v, want ErrKeySetMissing", err)
	}
	if got := g.CurrentVersion("ks-1"); got != 0 {
		t.Fatalf("CurrentVersion before load = %d, want 0", got)
	}
}

func TestLoadKeySetStoresSnapshot(t *testing.T) {
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1", key("k1", "sig", "RS256"))}}
	g := newGuard(t, testConfig(), loader)

	snap := mustLoad(t, g, "ks-1")
	if snap.SetID != "ks-1" || snap.Version != 1 || len(snap.Keys) != 1 {
		t.Fatalf("loaded snapshot = %+v, want ks-1 version 1 with one key", snap)
	}
	if snap.Keys[0].State != impl.KeyCurrent || snap.Keys[0].SetID != "ks-1" {
		t.Fatalf("loaded key = %+v, want current in ks-1", snap.Keys[0])
	}
	entry := mustVerify(t, g, "ks-1", "k1", "sig", "RS256")
	if entry.Kid != "k1" || entry.Use != "sig" || entry.Alg != "RS256" {
		t.Fatalf("verified key = %+v, want k1 sig RS256", entry)
	}
	if got := loader.callCount(); got != 1 {
		t.Fatalf("loader calls = %d, want 1", got)
	}
	if got := g.CurrentVersion("ks-1"); got != 1 {
		t.Fatalf("CurrentVersion = %d, want 1", got)
	}
}

func TestLoadKeySetValidation(t *testing.T) {
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1", key("k1", "sig", "RS256"))}}
	g := newGuard(t, testConfig(), loader)

	if _, err := g.LoadKeySet("   "); !errors.Is(err, impl.ErrInvalidSet) {
		t.Fatalf("blank set error = %v, want ErrInvalidSet", err)
	}
	if _, err := g.VerifyKey("", "k1", "sig", "RS256"); !errors.Is(err, impl.ErrInvalidSet) {
		t.Fatalf("blank set verify error = %v, want ErrInvalidSet", err)
	}
	if _, err := g.VerifyKey("ks-1", "  ", "sig", "RS256"); !errors.Is(err, impl.ErrInvalidKid) {
		t.Fatalf("blank kid error = %v, want ErrInvalidKid", err)
	}

	bad := &scriptedLoader{err: errors.New("endpoint unavailable")}
	failing := newGuard(t, testConfig(), bad)
	if _, err := failing.LoadKeySet("ks-2"); !errors.Is(err, impl.ErrRefreshFailed) {
		t.Fatalf("failing loader error = %v, want ErrRefreshFailed", err)
	}
	if got := failing.CurrentVersion("ks-2"); got != 0 {
		t.Fatalf("version after failed load = %d, want 0", got)
	}
}

func TestVerifyKeyUseAndAlgMatch(t *testing.T) {
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1",
		key("sig-1", "sig", "RS256"),
		key("enc-1", "enc", "RSA-OAEP"),
	)}}
	g := newGuard(t, testConfig(), loader)
	mustLoad(t, g, "ks-1")

	if _, err := g.VerifyKey("ks-1", "sig-1", "enc", "RS256"); !errors.Is(err, impl.ErrKeyMismatch) {
		t.Fatalf("wrong use error = %v, want ErrKeyMismatch", err)
	}
	if _, err := g.VerifyKey("ks-1", "sig-1", "sig", "ES256"); !errors.Is(err, impl.ErrKeyMismatch) {
		t.Fatalf("wrong alg error = %v, want ErrKeyMismatch", err)
	}
	if _, err := g.VerifyKey("ks-1", "sig-1", "", "RS256"); !errors.Is(err, impl.ErrKeyMismatch) {
		t.Fatalf("blank use error = %v, want ErrKeyMismatch", err)
	}
	entry := mustVerify(t, g, "ks-1", "enc-1", "enc", "RSA-OAEP")
	if entry.Kid != "enc-1" {
		t.Fatalf("enc key = %+v, want enc-1", entry)
	}
}

func TestVerifyUnknownKidTriggersRefresh(t *testing.T) {
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{
		keySet("ks-1", key("k1", "sig", "RS256")),
		keySet("ks-1", key("k1", "sig", "RS256"), key("k2", "sig", "RS256")),
	}}
	g := newGuard(t, testConfig(), loader)
	mustLoad(t, g, "ks-1")

	entry, err := g.VerifyKey("ks-1", "k2", "sig", "RS256")
	if err != nil {
		t.Fatalf("VerifyKey(k2) after refresh failed: %v", err)
	}
	if entry.Kid != "k2" {
		t.Fatalf("refreshed key = %+v, want k2", entry)
	}
	if got := loader.callCount(); got != 2 {
		t.Fatalf("loader calls = %d, want one initial load plus one refresh", got)
	}
	if got := g.CurrentVersion("ks-1"); got != 2 {
		t.Fatalf("version after refresh = %d, want 2", got)
	}
	if got := g.NegativeCacheSize("ks-1"); got != 0 {
		t.Fatalf("negative cache size = %d, want 0 after a hit", got)
	}
}

func TestVerifyUnknownKidNegativeCache(t *testing.T) {
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1", key("k1", "sig", "RS256"))}}
	g := newGuard(t, testConfig(), loader)
	mustLoad(t, g, "ks-1")

	if _, err := g.VerifyKey("ks-1", "zzz", "sig", "RS256"); !errors.Is(err, impl.ErrUnknownKid) {
		t.Fatalf("unknown kid error = %v, want ErrUnknownKid", err)
	}
	if got := loader.callCount(); got != 2 {
		t.Fatalf("loader calls = %d, want one refresh", got)
	}
	if got := g.NegativeCacheSize("ks-1"); got != 1 {
		t.Fatalf("negative cache size = %d, want 1", got)
	}
	entry, ok := g.UnknownState("ks-1", "zzz")
	if !ok || entry.ExpiresAt != 3 {
		t.Fatalf("UnknownState(zzz) = %+v, %v; want expiry 3", entry, ok)
	}
	if _, err := g.VerifyKey("ks-1", "zzz", "sig", "RS256"); !errors.Is(err, impl.ErrUnknownKid) {
		t.Fatalf("second unknown kid error = %v, want ErrUnknownKid", err)
	}
	if got := loader.callCount(); got != 2 {
		t.Fatalf("loader calls after cached rejection = %d, want 2", got)
	}
}

func TestNegativeCacheCap(t *testing.T) {
	cfg := testConfig()
	cfg.MaxNegative = 2
	cfg.MaxUnknownPerLoad = 10
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1", key("k1", "sig", "RS256"))}}
	g := newGuard(t, cfg, loader)
	mustLoad(t, g, "ks-1")

	for _, kid := range []string{"a", "b"} {
		if _, err := g.VerifyKey("ks-1", kid, "sig", "RS256"); !errors.Is(err, impl.ErrUnknownKid) {
			t.Fatalf("VerifyKey(%q) error = %v, want ErrUnknownKid", kid, err)
		}
	}
	if got := g.NegativeCacheSize("ks-1"); got != 2 {
		t.Fatalf("negative cache size = %d, want 2", got)
	}
	if _, err := g.VerifyKey("ks-1", "c", "sig", "RS256"); !errors.Is(err, impl.ErrNegativeCacheFull) {
		t.Fatalf("third unknown error = %v, want ErrNegativeCacheFull", err)
	}
	if got := g.NegativeCacheSize("ks-1"); got != 2 {
		t.Fatalf("negative cache size after full = %d, want 2", got)
	}
	if got := loader.callCount(); got != 3 {
		t.Fatalf("loader calls = %d, want no refresh for the rejected third id", got)
	}
}

func TestUnknownKidBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxNegative = 10
	cfg.MaxUnknownPerLoad = 2
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1", key("k1", "sig", "RS256"))}}
	g := newGuard(t, cfg, loader)
	mustLoad(t, g, "ks-1")

	for _, kid := range []string{"a", "b"} {
		if _, err := g.VerifyKey("ks-1", kid, "sig", "RS256"); !errors.Is(err, impl.ErrUnknownKid) {
			t.Fatalf("VerifyKey(%q) error = %v, want ErrUnknownKid", kid, err)
		}
	}
	if _, err := g.VerifyKey("ks-1", "c", "sig", "RS256"); !errors.Is(err, impl.ErrUnknownBudget) {
		t.Fatalf("over budget error = %v, want ErrUnknownBudget", err)
	}
	if got := loader.callCount(); got != 3 {
		t.Fatalf("loader calls = %d, want one initial load plus two refreshes", got)
	}
	if got := g.NegativeCacheSize("ks-1"); got != 2 {
		t.Fatalf("negative cache size = %d, want 2", got)
	}
}

func TestGraceKeyVerifiesButCannotIssue(t *testing.T) {
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1", key("k1", "sig", "RS256"))}}
	g := newGuard(t, testConfig(), loader)
	mustLoad(t, g, "ks-1")

	grace, err := g.MarkRotationGrace("ks-1", "k1", 2)
	if err != nil {
		t.Fatalf("MarkRotationGrace failed: %v", err)
	}
	if grace.State != impl.KeyGrace || grace.GraceUntil != 2 {
		t.Fatalf("grace key = %+v, want grace until 2", grace)
	}
	if _, err := g.VerifyKey("ks-1", "k1", "sig", "RS256"); err != nil {
		t.Fatalf("VerifyKey on grace key failed: %v", err)
	}
	if _, err := g.IssuanceKey("ks-1", "sig", "RS256"); !errors.Is(err, impl.ErrKeyInGrace) {
		t.Fatalf("IssuanceKey on grace-only set error = %v, want ErrKeyInGrace", err)
	}
	if _, err := g.MarkRotationGrace("ks-1", "k1", 9); !errors.Is(err, impl.ErrGraceRange) {
		t.Fatalf("out of range grace error = %v, want ErrGraceRange", err)
	}
	if _, err := g.MarkRotationGrace("ks-1", "missing", 1); !errors.Is(err, impl.ErrUnknownKid) {
		t.Fatalf("unknown grace key error = %v, want ErrUnknownKid", err)
	}
}

func TestGraceExpiryRetiresKey(t *testing.T) {
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1", key("k1", "sig", "RS256"), key("k2", "sig", "RS256"))}}
	g := newGuard(t, testConfig(), loader)
	mustLoad(t, g, "ks-1")
	if _, err := g.MarkRotationGrace("ks-1", "k1", 2); err != nil {
		t.Fatalf("MarkRotationGrace failed: %v", err)
	}

	g.SetRound(1)
	if _, err := g.VerifyKey("ks-1", "k1", "sig", "RS256"); err != nil {
		t.Fatalf("VerifyKey inside grace failed: %v", err)
	}
	issuance, err := g.IssuanceKey("ks-1", "sig", "RS256")
	if err != nil {
		t.Fatalf("IssuanceKey with a current key failed: %v", err)
	}
	if issuance.Kid != "k2" {
		t.Fatalf("issuance key = %q, want k2 while k1 is in grace", issuance.Kid)
	}

	g.SetRound(2)
	if _, err := g.VerifyKey("ks-1", "k1", "sig", "RS256"); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("expired grace verification error = %v, want ErrKeyRetired", err)
	}
	state, ok := g.KeyState("ks-1", "k1")
	if !ok || state.State != impl.KeyRetired {
		t.Fatalf("key state after grace expiry = %+v, %v; want retired", state, ok)
	}
}

func TestRetireKeyRejectsVerification(t *testing.T) {
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1", key("k1", "sig", "RS256"))}}
	g := newGuard(t, testConfig(), loader)
	mustLoad(t, g, "ks-1")

	retired, err := g.RetireKey("ks-1", "k1")
	if err != nil {
		t.Fatalf("RetireKey failed: %v", err)
	}
	if retired.State != impl.KeyRetired {
		t.Fatalf("retired key = %+v, want retired", retired)
	}
	if _, err := g.VerifyKey("ks-1", "k1", "sig", "RS256"); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("verification after retire error = %v, want ErrKeyRetired", err)
	}
	again, err := g.RetireKey("ks-1", "k1")
	if err != nil {
		t.Fatalf("second RetireKey failed: %v", err)
	}
	if again.State != impl.KeyRetired {
		t.Fatalf("second retire = %+v, want retired", again)
	}
	if _, err := g.RetireKey("ks-1", "missing"); !errors.Is(err, impl.ErrUnknownKid) {
		t.Fatalf("retire unknown key error = %v, want ErrUnknownKid", err)
	}
}

func TestForceRefreshAndFailureKeepsSnapshot(t *testing.T) {
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{
		keySet("ks-1", key("k1", "sig", "RS256")),
		keySet("ks-1", key("k1", "sig", "RS256"), key("k2", "sig", "RS256")),
	}}
	g := newGuard(t, testConfig(), loader)
	mustLoad(t, g, "ks-1")

	result, err := g.ForceRefresh("ks-1")
	if err != nil {
		t.Fatalf("ForceRefresh failed: %v", err)
	}
	if !result.Refreshed || result.Version != 2 || result.Keys != 2 {
		t.Fatalf("refresh result = %+v, want version 2 with two keys", result)
	}

	loader.fail(errors.New("endpoint unavailable"))
	if _, err := g.ForceRefresh("ks-1"); !errors.Is(err, impl.ErrRefreshFailed) {
		t.Fatalf("failed refresh error = %v, want ErrRefreshFailed", err)
	}
	if got := g.CurrentVersion("ks-1"); got != 2 {
		t.Fatalf("version after failed refresh = %d, want 2", got)
	}
	if _, err := g.VerifyKey("ks-1", "k1", "sig", "RS256"); err != nil {
		t.Fatalf("verification after failed refresh failed: %v", err)
	}
}

func TestSweepExpiredNegativeEntries(t *testing.T) {
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1", key("k1", "sig", "RS256"))}}
	g := newGuard(t, testConfig(), loader)
	mustLoad(t, g, "ks-1")
	if _, err := g.VerifyKey("ks-1", "zzz", "sig", "RS256"); !errors.Is(err, impl.ErrUnknownKid) {
		t.Fatalf("unknown kid error = %v, want ErrUnknownKid", err)
	}

	g.SetRound(2)
	if got := g.SweepExpired("ks-1"); got != 0 {
		t.Fatalf("sweep before expiry = %d, want 0", got)
	}
	if got := g.NegativeCacheSize("ks-1"); got != 1 {
		t.Fatalf("negative cache size before expiry = %d, want 1", got)
	}
	g.SetRound(3)
	if got := g.SweepExpired("ks-1"); got != 1 {
		t.Fatalf("sweep at expiry = %d, want 1", got)
	}
	if got := g.NegativeCacheSize("ks-1"); got != 0 {
		t.Fatalf("negative cache size after sweep = %d, want 0", got)
	}
	if got := g.SweepExpired("ks-other"); got != 0 {
		t.Fatalf("sweep on unknown set = %d, want 0", got)
	}
}

func TestConcurrentUnknownKidSingleFlight(t *testing.T) {
	cfg := testConfig()
	cfg.MaxNegative = 20
	cfg.MaxUnknownPerLoad = 100
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1", key("k1", "sig", "RS256"))}}
	g := newGuard(t, cfg, loader)
	mustLoad(t, g, "ks-1")

	const workers = 24
	var wg sync.WaitGroup
	started := make(chan struct{}, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			started <- struct{}{}
			_, err := g.VerifyKey("ks-1", "zzz", "sig", "RS256")
			errs <- err
		}()
	}
	for i := 0; i < workers; i++ {
		<-started
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		if !errors.Is(err, impl.ErrUnknownKid) {
			t.Fatalf("concurrent verification error = %v, want ErrUnknownKid", err)
		}
	}
	if got := loader.callCount(); got != 2 {
		t.Fatalf("loader calls = %d, want exactly one merged refresh", got)
	}
	if got := g.NegativeCacheSize("ks-1"); got != 1 {
		t.Fatalf("negative cache size = %d, want 1 entry", got)
	}
}

func TestSnapshotRestoreAndBadPayload(t *testing.T) {
	loader := &scriptedLoader{plan: []impl.KeySetSnapshot{keySet("ks-1", key("k1", "sig", "RS256"))}}
	g := newGuard(t, testConfig(), loader)
	mustLoad(t, g, "ks-1")
	if _, err := g.VerifyKey("ks-1", "zzz", "sig", "RS256"); !errors.Is(err, impl.ErrUnknownKid) {
		t.Fatalf("unknown kid error = %v, want ErrUnknownKid", err)
	}
	if _, err := g.MarkRotationGrace("ks-1", "k1", 2); err != nil {
		t.Fatalf("MarkRotationGrace failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := impl.NewJwksCacheGuard(testConfig(), nil)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.CurrentVersion("ks-1"); got != 2 {
		t.Fatalf("restored version = %d, want 2", got)
	}
	if got := restored.NegativeCacheSize("ks-1"); got != 1 {
		t.Fatalf("restored negative cache = %d, want 1", got)
	}
	state, ok := restored.KeyState("ks-1", "k1")
	if !ok || state.State != impl.KeyGrace || state.GraceUntil != 2 {
		t.Fatalf("restored key = %+v, %v; want grace until 2", state, ok)
	}
	if _, err := restored.VerifyKey("ks-1", "k1", "sig", "RS256"); err != nil {
		t.Fatalf("verification after restore failed: %v", err)
	}
	if _, present := restored.UnknownState("ks-1", "zzz"); !present {
		t.Fatalf("restored negative entry missing")
	}

	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.VerifyKey("ks-1", "k1", "sig", "RS256"); err != nil {
		t.Fatalf("verification after rejected restore failed: %v", err)
	}
}
