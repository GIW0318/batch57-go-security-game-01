package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-09"
)

var bindBase = time.Date(2026, 4, 6, 9, 0, 0, 0, time.UTC)

func newBinder() *impl.DeviceBindingBinder {
	b := impl.NewDeviceBindingBinder(impl.BindingConfig{
		MaxDevicesPerUser:    3,
		MaxSessionsPerDevice: 2,
		AssertionTTL:         5 * time.Minute,
		GrantTTL:             10 * time.Minute,
	})
	b.SetNow(bindBase)
	return b
}

func mustDevice(t *testing.T, b *impl.DeviceBindingBinder, userID, deviceID, key string) impl.DeviceRecord {
	t.Helper()
	device, err := b.RegisterDevice(userID, deviceID, key)
	if err != nil {
		t.Fatalf("RegisterDevice(%q, %q) failed: %v", userID, deviceID, err)
	}
	return device
}

func mustBind(t *testing.T, b *impl.DeviceBindingBinder, userID, sessionID, deviceID string) impl.DeviceBinding {
	t.Helper()
	binding, err := b.BindSession(userID, sessionID, deviceID)
	if err != nil {
		t.Fatalf("BindSession(%q, %q, %q) failed: %v", userID, sessionID, deviceID, err)
	}
	return binding
}

func signedAssertion(b *impl.DeviceBindingBinder, key, sessionID, operation string, issuedAt time.Time, generation int64) impl.BindingAssertion {
	assertion := impl.BindingAssertion{
		SessionID:  sessionID,
		Operation:  operation,
		IssuedAt:   issuedAt,
		Generation: generation,
	}
	assertion.Signature = b.SignAssertion(key, assertion)
	return assertion
}

func TestRegisterDeviceCreatesActiveRecord(t *testing.T) {
	b := newBinder()
	if _, err := b.RegisterDevice("  ", "dev-1", "key-a"); !errors.Is(err, impl.ErrInvalidIdentity) {
		t.Fatalf("blank user error = %v, want ErrInvalidIdentity", err)
	}
	if _, err := b.RegisterDevice("u-1", " ", "key-a"); !errors.Is(err, impl.ErrInvalidIdentity) {
		t.Fatalf("blank device error = %v, want ErrInvalidIdentity", err)
	}
	if _, err := b.RegisterDevice("u-1", "dev-1", "  "); !errors.Is(err, impl.ErrInvalidIdentity) {
		t.Fatalf("blank key error = %v, want ErrInvalidIdentity", err)
	}
	device := mustDevice(t, b, "u-1", "dev-1", "key-a")
	if device.State != impl.DeviceActive || device.UserID != "u-1" {
		t.Fatalf("registered device = %+v, want active device of u-1", device)
	}
	sum := sha256.Sum256([]byte("key-a"))
	if device.KeyFingerprint != hex.EncodeToString(sum[:]) {
		t.Fatalf("fingerprint = %q, want %q", device.KeyFingerprint, hex.EncodeToString(sum[:]))
	}
	stored, ok := b.DeviceOf("dev-1")
	if !ok || stored.KeyFingerprint != device.KeyFingerprint {
		t.Fatalf("DeviceOf = %+v, %v; want stored device", stored, ok)
	}
}

func TestRegisterDeviceQuotaPerUser(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-1", "key-1")
	mustDevice(t, b, "u-1", "dev-2", "key-2")
	mustDevice(t, b, "u-1", "dev-3", "key-3")
	if _, err := b.RegisterDevice("u-1", "dev-4", "key-4"); !errors.Is(err, impl.ErrDeviceQuota) {
		t.Fatalf("over quota error = %v, want ErrDeviceQuota", err)
	}
	if _, err := b.RevokeDevice("dev-1"); err != nil {
		t.Fatalf("RevokeDevice failed: %v", err)
	}
	quota, err := b.QuotaOf("u-1")
	if err != nil {
		t.Fatalf("QuotaOf failed: %v", err)
	}
	if quota.Devices != 2 || quota.Limit != 3 {
		t.Fatalf("quota after revoke = %+v, want 2 of 3", quota)
	}
	mustDevice(t, b, "u-1", "dev-4", "key-4")
	mustDevice(t, b, "u-2", "dev-9", "key-9")
}

func TestRegisterDeviceIdempotentForSameUser(t *testing.T) {
	b := newBinder()
	first := mustDevice(t, b, "u-1", "dev-1", "key-a")
	again := mustDevice(t, b, "u-1", "dev-1", "key-a")
	if again.KeyFingerprint != first.KeyFingerprint || !again.RegisteredAt.Equal(first.RegisteredAt) {
		t.Fatalf("idempotent registration = %+v, want %+v", again, first)
	}
	if _, err := b.RegisterDevice("u-1", "dev-1", "key-b"); !errors.Is(err, impl.ErrDeviceExists) {
		t.Fatalf("conflicting key error = %v, want ErrDeviceExists", err)
	}
}

func TestBindSessionCreatesGenerationOne(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-1", "key-a")
	binding := mustBind(t, b, "u-1", "s-1", "dev-1")
	if binding.Generation != 1 || binding.State != impl.BindingActive {
		t.Fatalf("binding = %+v, want generation 1 active", binding)
	}
	if !binding.BoundAt.Equal(bindBase) {
		t.Fatalf("bound at = %v, want %v", binding.BoundAt, bindBase)
	}
	repeat := mustBind(t, b, "u-1", "s-1", "dev-1")
	if repeat.Generation != binding.Generation || !repeat.BoundAt.Equal(binding.BoundAt) {
		t.Fatalf("repeated bind = %+v, want %+v", repeat, binding)
	}
	stored, ok := b.BindingStatus("s-1")
	if !ok || stored.DeviceID != "dev-1" {
		t.Fatalf("BindingStatus = %+v, %v; want dev-1", stored, ok)
	}
}

func TestBindSessionPerDeviceSessionLimit(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-1", "key-a")
	mustBind(t, b, "u-1", "s-1", "dev-1")
	mustBind(t, b, "u-1", "s-2", "dev-1")
	if _, err := b.BindSession("u-1", "s-3", "dev-1"); !errors.Is(err, impl.ErrBindingQuota) {
		t.Fatalf("over session limit error = %v, want ErrBindingQuota", err)
	}
}

func TestBindSessionValidation(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-1", "key-a")
	if _, err := b.BindSession("u-1", "  ", "dev-1"); !errors.Is(err, impl.ErrInvalidIdentity) {
		t.Fatalf("blank session error = %v, want ErrInvalidIdentity", err)
	}
	if _, err := b.BindSession("u-1", "s-1", "dev-missing"); !errors.Is(err, impl.ErrDeviceNotFound) {
		t.Fatalf("unknown device error = %v, want ErrDeviceNotFound", err)
	}
	if _, err := b.BindSession("u-2", "s-1", "dev-1"); !errors.Is(err, impl.ErrDeviceOwned) {
		t.Fatalf("foreign device error = %v, want ErrDeviceOwned", err)
	}
	mustDevice(t, b, "u-1", "dev-2", "key-b")
	if _, err := b.RevokeDevice("dev-2"); err != nil {
		t.Fatalf("RevokeDevice failed: %v", err)
	}
	if _, err := b.BindSession("u-1", "s-2", "dev-2"); !errors.Is(err, impl.ErrDeviceRevoked) {
		t.Fatalf("revoked device error = %v, want ErrDeviceRevoked", err)
	}
}

func TestSubmitAssertionAcceptsFreshSignedAssertion(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-1", "key-a")
	mustBind(t, b, "u-1", "s-1", "dev-1")
	assertion := signedAssertion(b, "key-a", "s-1", "profile.update", bindBase, 1)
	result, err := b.SubmitAssertion("s-1", assertion)
	if err != nil {
		t.Fatalf("SubmitAssertion failed: %v", err)
	}
	if !result.Accepted || result.Reason != impl.AssertionAccepted || result.Generation != 1 {
		t.Fatalf("assertion result = %+v, want accepted at generation 1", result)
	}
}

func TestSubmitAssertionRejectsTamperedSignature(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-1", "key-a")
	mustBind(t, b, "u-1", "s-1", "dev-1")
	assertion := signedAssertion(b, "key-other", "s-1", "profile.update", bindBase, 1)
	if _, err := b.SubmitAssertion("s-1", assertion); !errors.Is(err, impl.ErrAssertionInvalid) {
		t.Fatalf("wrong key error = %v, want ErrAssertionInvalid", err)
	}
	tampered := signedAssertion(b, "key-a", "s-1", "profile.update", bindBase, 1)
	last := len(tampered.Signature) - 1
	replacement := "0"
	if tampered.Signature[last] == '0' {
		replacement = "1"
	}
	tampered.Signature = tampered.Signature[:last] + replacement
	if _, err := b.SubmitAssertion("s-1", tampered); !errors.Is(err, impl.ErrAssertionInvalid) {
		t.Fatalf("tampered signature error = %v, want ErrAssertionInvalid", err)
	}
}

func TestSubmitAssertionRejectsStaleFreshness(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-1", "key-a")
	mustBind(t, b, "u-1", "s-1", "dev-1")
	old := signedAssertion(b, "key-a", "s-1", "profile.update", bindBase.Add(-10*time.Minute), 1)
	if _, err := b.SubmitAssertion("s-1", old); !errors.Is(err, impl.ErrAssertionStale) {
		t.Fatalf("old assertion error = %v, want ErrAssertionStale", err)
	}
	future := signedAssertion(b, "key-a", "s-1", "profile.update", bindBase.Add(time.Minute), 1)
	if _, err := b.SubmitAssertion("s-1", future); !errors.Is(err, impl.ErrAssertionStale) {
		t.Fatalf("future assertion error = %v, want ErrAssertionStale", err)
	}
}

func TestSubmitAssertionReplayRejected(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-1", "key-a")
	mustBind(t, b, "u-1", "s-1", "dev-1")
	assertion := signedAssertion(b, "key-a", "s-1", "profile.update", bindBase, 1)
	if _, err := b.SubmitAssertion("s-1", assertion); err != nil {
		t.Fatalf("first SubmitAssertion failed: %v", err)
	}
	if _, err := b.SubmitAssertion("s-1", assertion); !errors.Is(err, impl.ErrAssertionReplayed) {
		t.Fatalf("replayed assertion error = %v, want ErrAssertionReplayed", err)
	}
	other := signedAssertion(b, "key-a", "s-1", "profile.update", bindBase.Add(-time.Minute), 1)
	if _, err := b.SubmitAssertion("s-1", other); err != nil {
		t.Fatalf("distinct assertion failed: %v", err)
	}
}

func TestSubmitAssertionBindsOperation(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-1", "key-a")
	mustBind(t, b, "u-1", "s-1", "dev-1")
	assertion := signedAssertion(b, "key-a", "s-1", "profile.update", bindBase, 1)
	assertion.Operation = "wallet.withdraw"
	if _, err := b.SubmitAssertion("s-1", assertion); !errors.Is(err, impl.ErrAssertionInvalid) {
		t.Fatalf("swapped operation error = %v, want ErrAssertionInvalid", err)
	}
}

func TestRevokeDeviceInvalidatesAllBindings(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-1", "key-a")
	mustBind(t, b, "u-1", "s-1", "dev-1")
	mustBind(t, b, "u-1", "s-2", "dev-1")
	result, err := b.RevokeDevice("dev-1")
	if err != nil {
		t.Fatalf("RevokeDevice failed: %v", err)
	}
	if result.State != impl.DeviceRevoked || result.RevokedBindings != 2 {
		t.Fatalf("revoke result = %+v, want revoked with 2 bindings", result)
	}
	if !result.RevokedAt.Equal(bindBase) {
		t.Fatalf("revoked at = %v, want %v", result.RevokedAt, bindBase)
	}
	for _, sessionID := range []string{"s-1", "s-2"} {
		binding, ok := b.BindingStatus(sessionID)
		if !ok || binding.State != impl.BindingInvalidated {
			t.Fatalf("binding %s = %+v, %v; want invalidated", sessionID, binding, ok)
		}
		if binding.InvalidReason != impl.InvalidReasonDeviceRevoked {
			t.Fatalf("binding %s reason = %q, want %q", sessionID, binding.InvalidReason, impl.InvalidReasonDeviceRevoked)
		}
	}
	again, err := b.RevokeDevice("dev-1")
	if err != nil {
		t.Fatalf("second RevokeDevice failed: %v", err)
	}
	if again.RevokedBindings != 0 || !again.RevokedAt.Equal(result.RevokedAt) {
		t.Fatalf("second revoke = %+v, want 0 new bindings at %v", again, result.RevokedAt)
	}
	if _, err := b.RevokeDevice("dev-missing"); !errors.Is(err, impl.ErrDeviceNotFound) {
		t.Fatalf("unknown device revoke error = %v, want ErrDeviceNotFound", err)
	}
	if _, err := b.BindSession("u-1", "s-3", "dev-1"); !errors.Is(err, impl.ErrDeviceRevoked) {
		t.Fatalf("bind revoked device error = %v, want ErrDeviceRevoked", err)
	}
}

func TestRebindSessionConsumesGrant(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-1", "key-a")
	mustDevice(t, b, "u-1", "dev-2", "key-b")
	mustBind(t, b, "u-1", "s-1", "dev-1")
	if _, err := b.IssueAuthGrant("u-1", "s-missing"); !errors.Is(err, impl.ErrBindingNotFound) {
		t.Fatalf("grant for unknown session error = %v, want ErrBindingNotFound", err)
	}
	grant, err := b.IssueAuthGrant("u-1", "s-1")
	if err != nil {
		t.Fatalf("IssueAuthGrant failed: %v", err)
	}
	if grant.ID == "" || grant.Used {
		t.Fatalf("grant = %+v, want unused grant with id", grant)
	}
	if !grant.ExpiresAt.Equal(bindBase.Add(10 * time.Minute)) {
		t.Fatalf("grant expiry = %v, want %v", grant.ExpiresAt, bindBase.Add(10*time.Minute))
	}
	rebound, err := b.RebindSession("u-1", "s-1", "dev-2", grant.ID)
	if err != nil {
		t.Fatalf("RebindSession failed: %v", err)
	}
	if rebound.DeviceID != "dev-2" || rebound.Generation != 2 || rebound.State != impl.BindingActive {
		t.Fatalf("rebound = %+v, want dev-2 generation 2 active", rebound)
	}
	if _, err := b.RebindSession("u-1", "s-1", "dev-1", grant.ID); !errors.Is(err, impl.ErrGrantInvalid) {
		t.Fatalf("reused grant error = %v, want ErrGrantInvalid", err)
	}
}

func TestListDevicesAndSessionsSorted(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-b", "key-b")
	mustDevice(t, b, "u-1", "dev-a", "key-a")
	mustBind(t, b, "u-1", "s-2", "dev-a")
	mustBind(t, b, "u-1", "s-1", "dev-a")
	devices := b.ListDevices("u-1")
	if len(devices) != 2 {
		t.Fatalf("devices = %d, want 2", len(devices))
	}
	if devices[0].DeviceID != "dev-a" || devices[1].DeviceID != "dev-b" {
		t.Fatalf("device order = %q, %q; want dev-a, dev-b", devices[0].DeviceID, devices[1].DeviceID)
	}
	sessions := b.SessionsOfDevice("dev-a")
	if len(sessions) != 2 {
		t.Fatalf("sessions = %d, want 2", len(sessions))
	}
	if sessions[0].SessionID != "s-1" || sessions[1].SessionID != "s-2" {
		t.Fatalf("session order = %q, %q; want s-1, s-2", sessions[0].SessionID, sessions[1].SessionID)
	}
	if len(b.ListDevices("u-9")) != 0 {
		t.Fatalf("unknown user devices = %d, want 0", len(b.ListDevices("u-9")))
	}
}

func TestSnapshotRestoreKeepsRevocation(t *testing.T) {
	b := newBinder()
	mustDevice(t, b, "u-1", "dev-1", "key-a")
	mustBind(t, b, "u-1", "s-1", "dev-1")
	if _, err := b.RevokeDevice("dev-1"); err != nil {
		t.Fatalf("RevokeDevice failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := impl.NewDeviceBindingBinder(impl.BindingConfig{
		MaxDevicesPerUser:    3,
		MaxSessionsPerDevice: 2,
		AssertionTTL:         5 * time.Minute,
		GrantTTL:             10 * time.Minute,
	})
	other.SetNow(bindBase.Add(time.Hour))
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	device, ok := other.DeviceOf("dev-1")
	if !ok || device.State != impl.DeviceRevoked {
		t.Fatalf("restored device = %+v, %v; want revoked", device, ok)
	}
	binding, ok := other.BindingStatus("s-1")
	if !ok || binding.State != impl.BindingInvalidated {
		t.Fatalf("restored binding = %+v, %v; want invalidated", binding, ok)
	}
	devices := other.ListDevices("u-1")
	if len(devices) != 1 || devices[0].State != impl.DeviceRevoked {
		t.Fatalf("restored devices = %+v, want one revoked device", devices)
	}
	if err := other.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if device, ok := other.DeviceOf("dev-1"); !ok || device.State != impl.DeviceRevoked {
		t.Fatalf("device lost after rejected restore: %+v, %v", device, ok)
	}
}
