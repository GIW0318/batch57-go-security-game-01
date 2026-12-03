package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-02"
)

var vaultConfig = impl.VaultConfig{
	MaxUnconsumedPerCaller: 4,
	MaxRequestBytes:        128,
	MaxSnapshotBytes:       1 << 20,
	RefTTLTicks:            10,
}

func newVault(t *testing.T) *impl.PushedRequestVault {
	t.Helper()
	return impl.NewPushedRequestVault(vaultConfig)
}

func mustPush(t *testing.T, v *impl.PushedRequestVault, caller string, params map[string]string) impl.RequestReference {
	t.Helper()
	ref, err := v.PushRequest(caller, params)
	if err != nil {
		t.Fatalf("PushRequest(%q) failed: %v", caller, err)
	}
	return ref
}

func mustRetrieve(t *testing.T, v *impl.PushedRequestVault, referenceID, caller, digest string) impl.FrozenRequest {
	t.Helper()
	frozen, err := v.Retrieve(referenceID, caller, digest)
	if err != nil {
		t.Fatalf("Retrieve(%q, %q) failed: %v", referenceID, caller, err)
	}
	return frozen
}

func advanceVault(t *testing.T, v *impl.PushedRequestVault, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		v.AdvanceTick()
	}
}

func TestPushRequestValidation(t *testing.T) {
	v := newVault(t)
	if _, err := v.PushRequest(" ", map[string]string{"scope": "read"}); !errors.Is(err, impl.ErrInvalidCaller) {
		t.Fatalf("blank caller error = %v, want ErrInvalidCaller", err)
	}
	if _, err := v.PushRequest("caller-a", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("nil params error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.PushRequest("caller-a", map[string]string{" ": "read"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank param key error = %v, want ErrInvalidRequest", err)
	}
	tiny := impl.NewPushedRequestVault(impl.VaultConfig{
		MaxUnconsumedPerCaller: 2,
		MaxRequestBytes:        8,
		MaxSnapshotBytes:       1 << 20,
		RefTTLTicks:            5,
	})
	if _, err := tiny.PushRequest("caller-a", map[string]string{"k": "12345678"}); !errors.Is(err, impl.ErrRequestTooLarge) {
		t.Fatalf("oversized request error = %v, want ErrRequestTooLarge", err)
	}
	ref := mustPush(t, v, "caller-a", map[string]string{"scope": "read"})
	if ref.State != impl.RefRetrievable || ref.CallerID != "caller-a" || ref.Digest == "" {
		t.Fatalf("reference = %+v, want retrievable caller-a with digest", ref)
	}
	if ref.ExpiresAtTick != vaultConfig.RefTTLTicks || ref.IssuedAtTick != 0 {
		t.Fatalf("reference ticks = %+v, want issued at 0 expiry at %d", ref, vaultConfig.RefTTLTicks)
	}
	if got := v.Config(); got != vaultConfig {
		t.Fatalf("Config() = %+v, want %+v", got, vaultConfig)
	}
	if got := v.UnconsumedCount("caller-a"); got != 1 {
		t.Fatalf("unconsumed count = %d, want 1", got)
	}
}

func TestRetrieveReturnsFrozenRequestAndConsumes(t *testing.T) {
	v := newVault(t)
	ref := mustPush(t, v, "caller-a", map[string]string{"scope": "read", "audience": "svc"})
	frozen := mustRetrieve(t, v, ref.ID, "caller-a", ref.Digest)
	if frozen.ReferenceID != ref.ID || frozen.CallerID != "caller-a" || frozen.Digest != ref.Digest {
		t.Fatalf("frozen header = %+v, want the pushed reference", frozen)
	}
	if frozen.Params["scope"] != "read" || frozen.Params["audience"] != "svc" || len(frozen.Params) != 2 {
		t.Fatalf("frozen params = %+v, want scope=read audience=svc", frozen.Params)
	}
	stored, ok := v.ReferenceOf(ref.ID)
	if !ok || stored.State != impl.RefConsumed {
		t.Fatalf("reference = %+v, %v; want consumed", stored, ok)
	}
	if got := v.UnconsumedCount("caller-a"); got != 0 {
		t.Fatalf("unconsumed count = %d, want 0", got)
	}
}

func TestSecondRetrieveDoesNotCreateRequest(t *testing.T) {
	v := newVault(t)
	ref := mustPush(t, v, "caller-a", map[string]string{"scope": "read"})
	before := v.Stats()
	mustRetrieve(t, v, ref.ID, "caller-a", ref.Digest)
	if _, err := v.Retrieve(ref.ID, "caller-a", ref.Digest); !errors.Is(err, impl.ErrRefConsumed) {
		t.Fatalf("second retrieve error = %v, want ErrRefConsumed", err)
	}
	after := v.Stats()
	if after.Requests != before.Requests || after.References != before.References {
		t.Fatalf("stats changed on rejected retrieve: before %+v after %+v", before, after)
	}
	if frozen, ok := v.FrozenRequestOf(ref.ID); !ok || frozen.Params["scope"] != "read" {
		t.Fatalf("FrozenRequestOf = %+v, %v; want the frozen object", frozen, ok)
	}
}

func TestRetrieveChecksCallerOwnership(t *testing.T) {
	v := newVault(t)
	ref := mustPush(t, v, "caller-a", map[string]string{"scope": "read"})
	if _, err := v.Retrieve(ref.ID, "caller-b", ref.Digest); !errors.Is(err, impl.ErrRefNotOwned) {
		t.Fatalf("foreign retrieve error = %v, want ErrRefNotOwned", err)
	}
	if got := v.UnconsumedCount("caller-a"); got != 1 {
		t.Fatalf("unconsumed count after foreign retrieve = %d, want 1", got)
	}
	if stored, ok := v.ReferenceOf(ref.ID); !ok || stored.State != impl.RefRetrievable {
		t.Fatalf("reference = %+v, %v; want still retrievable", stored, ok)
	}
	mustRetrieve(t, v, ref.ID, "caller-a", ref.Digest)
}

func TestPushFreezesParams(t *testing.T) {
	v := newVault(t)
	params := map[string]string{"scope": "read"}
	ref := mustPush(t, v, "caller-a", params)
	params["scope"] = "write"
	params["extra"] = "injected"
	frozen := mustRetrieve(t, v, ref.ID, "caller-a", ref.Digest)
	if frozen.Params["scope"] != "read" {
		t.Fatalf("frozen scope = %q, want read", frozen.Params["scope"])
	}
	if len(frozen.Params) != 1 {
		t.Fatalf("frozen params = %+v, want the pushed one-key object", frozen.Params)
	}
	if frozen.Digest != ref.Digest {
		t.Fatalf("frozen digest = %q, want %q", frozen.Digest, ref.Digest)
	}
}

func TestReissueReferenceRevokesOld(t *testing.T) {
	v := newVault(t)
	ref := mustPush(t, v, "caller-a", map[string]string{"scope": "read"})
	if _, err := v.ReissueReference(ref.ID, "caller-b"); !errors.Is(err, impl.ErrRefNotOwned) {
		t.Fatalf("foreign reissue error = %v, want ErrRefNotOwned", err)
	}
	fresh, err := v.ReissueReference(ref.ID, "caller-a")
	if err != nil {
		t.Fatalf("ReissueReference failed: %v", err)
	}
	if fresh.ID == ref.ID || fresh.Digest != ref.Digest || fresh.State != impl.RefRetrievable {
		t.Fatalf("fresh reference = %+v, want a new retrievable reference with the same digest", fresh)
	}
	old, ok := v.ReferenceOf(ref.ID)
	if !ok || old.State != impl.RefRevoked {
		t.Fatalf("old reference = %+v, %v; want revoked", old, ok)
	}
	if _, err := v.Retrieve(ref.ID, "caller-a", ref.Digest); !errors.Is(err, impl.ErrRefRevoked) {
		t.Fatalf("old reference retrieve error = %v, want ErrRefRevoked", err)
	}
	if got := v.UnconsumedCount("caller-a"); got != 1 {
		t.Fatalf("unconsumed count = %d, want 1", got)
	}
	mustRetrieve(t, v, fresh.ID, "caller-a", fresh.Digest)
}

func TestRevokeReference(t *testing.T) {
	v := newVault(t)
	ref := mustPush(t, v, "caller-a", map[string]string{"scope": "read"})
	if _, err := v.RevokeReference(ref.ID, "caller-b"); !errors.Is(err, impl.ErrRefNotOwned) {
		t.Fatalf("foreign revoke error = %v, want ErrRefNotOwned", err)
	}
	revoked, err := v.RevokeReference(ref.ID, "caller-a")
	if err != nil {
		t.Fatalf("RevokeReference failed: %v", err)
	}
	if revoked.State != impl.RefRevoked {
		t.Fatalf("revoked state = %q, want revoked", revoked.State)
	}
	if got := v.UnconsumedCount("caller-a"); got != 0 {
		t.Fatalf("unconsumed count = %d, want 0", got)
	}
	if _, err := v.Retrieve(ref.ID, "caller-a", ref.Digest); !errors.Is(err, impl.ErrRefRevoked) {
		t.Fatalf("revoked retrieve error = %v, want ErrRefRevoked", err)
	}
	if _, err := v.RevokeReference(ref.ID, "caller-a"); !errors.Is(err, impl.ErrRefState) {
		t.Fatalf("repeated revoke error = %v, want ErrRefState", err)
	}
}

func TestReferenceExpiresOnLogicalTick(t *testing.T) {
	v := newVault(t)
	ref := mustPush(t, v, "caller-a", map[string]string{"scope": "read"})
	advanceVault(t, v, 9)
	if got := v.UnconsumedCount("caller-a"); got != 1 {
		t.Fatalf("unconsumed count at tick 9 = %d, want 1", got)
	}
	advanceVault(t, v, 1)
	if got := v.UnconsumedCount("caller-a"); got != 0 {
		t.Fatalf("unconsumed count at expiry = %d, want 0", got)
	}
	if _, err := v.Retrieve(ref.ID, "caller-a", ref.Digest); !errors.Is(err, impl.ErrRefExpired) {
		t.Fatalf("expired retrieve error = %v, want ErrRefExpired", err)
	}
	stored, ok := v.ReferenceOf(ref.ID)
	if !ok || stored.State != impl.RefExpired {
		t.Fatalf("reference = %+v, %v; want expired", stored, ok)
	}
}

func TestSweepExpiredReferences(t *testing.T) {
	v := impl.NewPushedRequestVault(impl.VaultConfig{
		MaxUnconsumedPerCaller: 4,
		MaxRequestBytes:        128,
		MaxSnapshotBytes:       1 << 20,
		RefTTLTicks:            3,
	})
	first := mustPush(t, v, "caller-a", map[string]string{"scope": "read"})
	advanceVault(t, v, 2)
	second := mustPush(t, v, "caller-a", map[string]string{"scope": "write"})
	advanceVault(t, v, 1)
	expired := v.SweepExpired()
	if len(expired) != 1 || expired[0] != first.ID {
		t.Fatalf("swept = %v, want [%s]", expired, first.ID)
	}
	if again := v.SweepExpired(); len(again) != 0 {
		t.Fatalf("second sweep = %v, want empty", again)
	}
	if got := v.UnconsumedCount("caller-a"); got != 1 {
		t.Fatalf("unconsumed count after sweep = %d, want 1", got)
	}
	if _, err := v.Retrieve(first.ID, "caller-a", first.Digest); !errors.Is(err, impl.ErrRefExpired) {
		t.Fatalf("swept retrieve error = %v, want ErrRefExpired", err)
	}
	mustRetrieve(t, v, second.ID, "caller-a", second.Digest)
}

func TestPerCallerUnconsumedLimit(t *testing.T) {
	v := impl.NewPushedRequestVault(impl.VaultConfig{
		MaxUnconsumedPerCaller: 2,
		MaxRequestBytes:        128,
		MaxSnapshotBytes:       1 << 20,
		RefTTLTicks:            10,
	})
	first := mustPush(t, v, "caller-a", map[string]string{"scope": "read"})
	second := mustPush(t, v, "caller-a", map[string]string{"scope": "write"})
	if _, err := v.PushRequest("caller-a", map[string]string{"scope": "admin"}); !errors.Is(err, impl.ErrCallerLimit) {
		t.Fatalf("over limit error = %v, want ErrCallerLimit", err)
	}
	if got := v.UnconsumedCount("caller-a"); got != 2 {
		t.Fatalf("unconsumed count = %d, want 2", got)
	}
	if stored, ok := v.ReferenceOf(first.ID); !ok || stored.State != impl.RefRetrievable {
		t.Fatalf("first reference = %+v, %v; want untouched", stored, ok)
	}
	if stored, ok := v.ReferenceOf(second.ID); !ok || stored.State != impl.RefRetrievable {
		t.Fatalf("second reference = %+v, %v; want untouched", stored, ok)
	}
	other := mustPush(t, v, "caller-b", map[string]string{"scope": "admin"})
	if other.CallerID != "caller-b" {
		t.Fatalf("other caller reference = %+v, want caller-b", other)
	}
}

func TestPushRejectsOversizedRequest(t *testing.T) {
	v := impl.NewPushedRequestVault(impl.VaultConfig{
		MaxUnconsumedPerCaller: 4,
		MaxRequestBytes:        8,
		MaxSnapshotBytes:       1 << 20,
		RefTTLTicks:            5,
	})
	if _, err := v.PushRequest("caller-a", map[string]string{"k": "1234567"}); err != nil {
		t.Fatalf("boundary PushRequest failed: %v", err)
	}
	if _, err := v.PushRequest("caller-a", map[string]string{"k": "12345678"}); !errors.Is(err, impl.ErrRequestTooLarge) {
		t.Fatalf("oversized error = %v, want ErrRequestTooLarge", err)
	}
	if got := v.UnconsumedCount("caller-a"); got != 1 {
		t.Fatalf("unconsumed count = %d, want 1", got)
	}
}

func TestSnapshotRestoreAndMalformedPayload(t *testing.T) {
	v := newVault(t)
	first := mustPush(t, v, "caller-a", map[string]string{"scope": "read"})
	mustRetrieve(t, v, first.ID, "caller-a", first.Digest)
	second := mustPush(t, v, "caller-a", map[string]string{"scope": "write"})
	snapshot, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	advanceVault(t, v, 5)
	if _, err := v.RevokeReference(second.ID, "caller-a"); err != nil {
		t.Fatalf("RevokeReference failed: %v", err)
	}
	if err := v.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := v.Tick(); got != 0 {
		t.Fatalf("tick after restore = %d, want 0", got)
	}
	if _, err := v.Retrieve(first.ID, "caller-a", first.Digest); !errors.Is(err, impl.ErrRefConsumed) {
		t.Fatalf("consumed reference after restore error = %v, want ErrRefConsumed", err)
	}
	if got := v.UnconsumedCount("caller-a"); got != 1 {
		t.Fatalf("unconsumed count after restore = %d, want 1", got)
	}
	mustRetrieve(t, v, second.ID, "caller-a", second.Digest)
	if err := v.Restore([]byte("broken-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := v.UnconsumedCount("caller-a"); got != 0 {
		t.Fatalf("state after rejected restore: unconsumed = %d, want 0", got)
	}
}

func TestConcurrentRetrievalHasOneWinner(t *testing.T) {
	v := newVault(t)
	ref := mustPush(t, v, "caller-a", map[string]string{"scope": "read"})
	const workers = 16
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = v.Retrieve(ref.ID, "caller-a", ref.Digest)
		}(i)
	}
	wg.Wait()
	successes := 0
	consumed := 0
	for i, err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrRefConsumed):
			consumed++
		default:
			t.Fatalf("concurrent Retrieve #%d error = %v, want nil or ErrRefConsumed", i, err)
		}
	}
	if successes != 1 || consumed != workers-1 {
		t.Fatalf("successes/consumed = %d/%d, want 1/%d", successes, consumed, workers-1)
	}
	if got := v.UnconsumedCount("caller-a"); got != 0 {
		t.Fatalf("unconsumed count = %d, want 0", got)
	}
}

func TestTwoCallersWithSameParamsAreIsolated(t *testing.T) {
	v := newVault(t)
	params := map[string]string{"scope": "read"}
	first := mustPush(t, v, "caller-a", params)
	second := mustPush(t, v, "caller-b", params)
	if first.ID == second.ID || first.RequestID == second.RequestID {
		t.Fatalf("references are not distinct: %+v vs %+v", first, second)
	}
	if first.Digest != second.Digest {
		t.Fatalf("digests = %q/%q, want equal for equal params", first.Digest, second.Digest)
	}
	mustRetrieve(t, v, first.ID, "caller-a", first.Digest)
	if got := v.UnconsumedCount("caller-a"); got != 0 {
		t.Fatalf("caller-a unconsumed = %d, want 0", got)
	}
	if got := v.UnconsumedCount("caller-b"); got != 1 {
		t.Fatalf("caller-b unconsumed = %d, want 1", got)
	}
	mustRetrieve(t, v, second.ID, "caller-b", second.Digest)
}

func TestStatsAndRecords(t *testing.T) {
	v := newVault(t)
	first := mustPush(t, v, "caller-a", map[string]string{"scope": "read", "audience": "svc"})
	second := mustPush(t, v, "caller-b", map[string]string{"scope": "write"})
	stats := v.Stats()
	if stats.Tick != 0 || stats.Requests != 2 || stats.References != 2 || stats.Unconsumed != 2 {
		t.Fatalf("stats = %+v, want 2 live requests at tick 0", stats)
	}
	request, ok := v.RequestOf(first.RequestID)
	if !ok || request.CallerID != "caller-a" || request.ParamsCount != 2 || request.Digest != first.Digest {
		t.Fatalf("request = %+v, %v; want caller-a with two params", request, ok)
	}
	if _, ok := v.RequestOf("req-missing"); ok {
		t.Fatal("RequestOf found an unknown request")
	}
	if _, ok := v.ReferenceOf("ref-missing"); ok {
		t.Fatal("ReferenceOf found an unknown reference")
	}
	if _, ok := v.FrozenRequestOf("ref-missing"); ok {
		t.Fatal("FrozenRequestOf found an unknown reference")
	}
	mustRetrieve(t, v, first.ID, "caller-a", first.Digest)
	if got := v.Stats().Unconsumed; got != 1 {
		t.Fatalf("unconsumed after retrieve = %d, want 1", got)
	}
	mustRetrieve(t, v, second.ID, "caller-b", second.Digest)
}
