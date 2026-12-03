package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-06"
)

var enrollNow = time.Date(2026, 4, 7, 9, 0, 0, 0, time.UTC)

const enrollSecret = "s3cret-value"

func newCeremony() *impl.MfaEnrollmentCeremony {
	return newCeremonyWith(impl.MfaConfig{
		MaxPendingPerUser: 3,
		MaxActiveFactors:  4,
		MaxVerifyAttempts: 3,
	})
}

func newCeremonyWith(cfg impl.MfaConfig) *impl.MfaEnrollmentCeremony {
	m := impl.NewMfaEnrollmentCeremony(cfg)
	m.SetNow(enrollNow)
	return m
}

func startEnrollment(t *testing.T, m *impl.MfaEnrollmentCeremony, user, factorType string, expires time.Time) impl.FactorEnrollment {
	t.Helper()
	enrollment, err := m.StartEnrollment(impl.EnrollmentRequest{
		UserID:     user,
		FactorType: factorType,
		DeviceRef:  user + "-" + factorType + "-device",
		Secret:     enrollSecret,
		ExpiresAt:  expires,
	})
	if err != nil {
		t.Fatalf("StartEnrollment(%q, %q) failed: %v", user, factorType, err)
	}
	return enrollment
}

func submitCode(t *testing.T, m *impl.MfaEnrollmentCeremony, enrollmentID, secret string) impl.FactorEnrollment {
	t.Helper()
	enrollment, err := m.SubmitVerification(enrollmentID, secret)
	if err != nil {
		t.Fatalf("SubmitVerification(%q) failed: %v", enrollmentID, err)
	}
	return enrollment
}

func activateEnrollment(t *testing.T, m *impl.MfaEnrollmentCeremony, enrollmentID string) impl.ActivationResult {
	t.Helper()
	result, err := m.Activate(enrollmentID)
	if err != nil {
		t.Fatalf("Activate(%q) failed: %v", enrollmentID, err)
	}
	return result
}

func verifiedEnrollment(t *testing.T, m *impl.MfaEnrollmentCeremony, user, factorType string, expires time.Time) impl.FactorEnrollment {
	t.Helper()
	enrollment := startEnrollment(t, m, user, factorType, expires)
	return submitCode(t, m, enrollment.ID, enrollSecret)
}

func activeFactor(t *testing.T, m *impl.MfaEnrollmentCeremony, user, factorType string, expires time.Time) impl.ActivationResult {
	t.Helper()
	enrollment := verifiedEnrollment(t, m, user, factorType, expires)
	return activateEnrollment(t, m, enrollment.ID)
}

func TestStartEnrollmentValidation(t *testing.T) {
	m := newCeremony()
	deadline := enrollNow.Add(time.Hour)

	if _, err := m.StartEnrollment(impl.EnrollmentRequest{UserID: "", FactorType: "totp", DeviceRef: "b", Secret: "s", ExpiresAt: deadline}); !errors.Is(err, impl.ErrInvalidEnrollment) {
		t.Fatalf("blank user error = %v, want ErrInvalidEnrollment", err)
	}
	if _, err := m.StartEnrollment(impl.EnrollmentRequest{UserID: "u1", FactorType: "", DeviceRef: "b", Secret: "s", ExpiresAt: deadline}); !errors.Is(err, impl.ErrInvalidEnrollment) {
		t.Fatalf("blank factor type error = %v, want ErrInvalidEnrollment", err)
	}
	if _, err := m.StartEnrollment(impl.EnrollmentRequest{UserID: "u1", FactorType: "totp", DeviceRef: "", Secret: "s", ExpiresAt: deadline}); !errors.Is(err, impl.ErrInvalidEnrollment) {
		t.Fatalf("blank device ref error = %v, want ErrInvalidEnrollment", err)
	}
	if _, err := m.StartEnrollment(impl.EnrollmentRequest{UserID: "u1", FactorType: "totp", DeviceRef: "b", Secret: "", ExpiresAt: deadline}); !errors.Is(err, impl.ErrInvalidEnrollment) {
		t.Fatalf("blank secret error = %v, want ErrInvalidEnrollment", err)
	}
	if _, err := m.StartEnrollment(impl.EnrollmentRequest{UserID: "u1", FactorType: "totp", DeviceRef: "b", Secret: "s", ExpiresAt: enrollNow}); !errors.Is(err, impl.ErrInvalidEnrollment) {
		t.Fatalf("deadline equal to now error = %v, want ErrInvalidEnrollment", err)
	}

	enrollment := startEnrollment(t, m, "u1", "totp", deadline)
	if enrollment.State != impl.EnrollmentPending {
		t.Fatalf("new enrollment state = %q, want %q", enrollment.State, impl.EnrollmentPending)
	}
	if enrollment.Attempts != 0 {
		t.Fatalf("new enrollment attempts = %d, want 0", enrollment.Attempts)
	}
	if !enrollment.ExpiresAt.Equal(deadline) {
		t.Fatalf("new enrollment deadline = %v, want %v", enrollment.ExpiresAt, deadline)
	}
}

func TestPendingLimitRejectsNewEnrollment(t *testing.T) {
	m := newCeremony()
	deadline := enrollNow.Add(time.Hour)

	first := startEnrollment(t, m, "u1", "totp", deadline)
	startEnrollment(t, m, "u1", "webauthn", deadline)
	startEnrollment(t, m, "u1", "push", deadline)

	if _, err := m.StartEnrollment(impl.EnrollmentRequest{UserID: "u1", FactorType: "sms", DeviceRef: "b", Secret: "s", ExpiresAt: deadline}); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("fourth pending error = %v, want ErrPendingLimit", err)
	}

	if _, err := m.CancelEnrollment(first.ID); err != nil {
		t.Fatalf("CancelEnrollment(%q) failed: %v", first.ID, err)
	}
	if _, err := m.StartEnrollment(impl.EnrollmentRequest{UserID: "u1", FactorType: "sms", DeviceRef: "b", Secret: "s", ExpiresAt: deadline}); err != nil {
		t.Fatalf("start after cancel failed: %v", err)
	}
	if _, err := m.StartEnrollment(impl.EnrollmentRequest{UserID: "u2", FactorType: "sms", DeviceRef: "b", Secret: "s", ExpiresAt: deadline}); err != nil {
		t.Fatalf("start for other user failed: %v", err)
	}
}

func TestWrongSecretCountsAttempts(t *testing.T) {
	m := newCeremony()
	enrollment := startEnrollment(t, m, "u1", "totp", enrollNow.Add(time.Hour))

	if _, err := m.SubmitVerification(enrollment.ID, "wrong-one"); !errors.Is(err, impl.ErrVerificationFailed) {
		t.Fatalf("first wrong secret error = %v, want ErrVerificationFailed", err)
	}
	if _, err := m.SubmitVerification(enrollment.ID, "wrong-two"); !errors.Is(err, impl.ErrVerificationFailed) {
		t.Fatalf("second wrong secret error = %v, want ErrVerificationFailed", err)
	}
	stored, ok := m.EnrollmentOf(enrollment.ID)
	if !ok {
		t.Fatalf("EnrollmentOf(%q) not found", enrollment.ID)
	}
	if stored.Attempts != 2 {
		t.Fatalf("attempts after two mismatches = %d, want 2", stored.Attempts)
	}
	if stored.State != impl.EnrollmentPending {
		t.Fatalf("state after two mismatches = %q, want pending", stored.State)
	}

	verified := submitCode(t, m, enrollment.ID, enrollSecret)
	if verified.State != impl.EnrollmentVerified {
		t.Fatalf("state after correct secret = %q, want verified", verified.State)
	}
	if verified.Attempts != 2 {
		t.Fatalf("attempts after success = %d, want 2", verified.Attempts)
	}
}

func TestVerificationLimitRejectsEnrollment(t *testing.T) {
	m := newCeremony()
	enrollment := startEnrollment(t, m, "u1", "totp", enrollNow.Add(time.Hour))

	if _, err := m.SubmitVerification(enrollment.ID, "wrong-1"); !errors.Is(err, impl.ErrVerificationFailed) {
		t.Fatalf("wrong attempt 1 error = %v, want ErrVerificationFailed", err)
	}
	if _, err := m.SubmitVerification(enrollment.ID, "wrong-2"); !errors.Is(err, impl.ErrVerificationFailed) {
		t.Fatalf("wrong attempt 2 error = %v, want ErrVerificationFailed", err)
	}
	if _, err := m.SubmitVerification(enrollment.ID, "wrong-3"); !errors.Is(err, impl.ErrVerifyLimit) {
		t.Fatalf("wrong attempt 3 error = %v, want ErrVerifyLimit", err)
	}
	stored, ok := m.EnrollmentOf(enrollment.ID)
	if !ok {
		t.Fatalf("EnrollmentOf(%q) not found", enrollment.ID)
	}
	if stored.State != impl.EnrollmentRejected {
		t.Fatalf("state at verify limit = %q, want rejected", stored.State)
	}
	if stored.Attempts != 3 {
		t.Fatalf("attempts at verify limit = %d, want 3", stored.Attempts)
	}
}

func TestVerifiedEnrollmentStaysInactive(t *testing.T) {
	m := newCeremony()
	enrollment := verifiedEnrollment(t, m, "u1", "totp", enrollNow.Add(time.Hour))

	if enrollment.State != impl.EnrollmentVerified {
		t.Fatalf("verified state = %q, want verified", enrollment.State)
	}
	if enrollment.VerifiedAt.IsZero() {
		t.Fatalf("verified enrollment has no verification stamp")
	}
	if factors := m.ActiveFactors("u1"); len(factors) != 0 {
		t.Fatalf("active factors after verification = %d, want 0", len(factors))
	}
	if factors := m.ExportFactors("u1"); len(factors) != 0 {
		t.Fatalf("exported factors after verification = %d, want 0", len(factors))
	}
}

func TestSubmitAfterExpiryMarksExpired(t *testing.T) {
	m := newCeremony()
	enrollment := startEnrollment(t, m, "u1", "totp", enrollNow.Add(time.Hour))
	m.SetNow(enrollNow.Add(time.Hour))

	if _, err := m.SubmitVerification(enrollment.ID, enrollSecret); !errors.Is(err, impl.ErrEnrollmentExpired) {
		t.Fatalf("verification after deadline error = %v, want ErrEnrollmentExpired", err)
	}
	stored, ok := m.EnrollmentOf(enrollment.ID)
	if !ok {
		t.Fatalf("EnrollmentOf(%q) not found", enrollment.ID)
	}
	if stored.State != impl.EnrollmentExpired {
		t.Fatalf("state after deadline = %q, want expired", stored.State)
	}
}

func TestActivateRetiresSameTypeInSameStep(t *testing.T) {
	m := newCeremony()
	first := activeFactor(t, m, "u1", "totp", enrollNow.Add(time.Hour))
	if first.Factor.State != impl.FactorActive {
		t.Fatalf("first factor state = %q, want active", first.Factor.State)
	}
	if len(first.RetiredFactorIDs) != 0 {
		t.Fatalf("first activation retired %d factors, want 0", len(first.RetiredFactorIDs))
	}

	second := activeFactor(t, m, "u1", "totp", enrollNow.Add(time.Hour))
	if second.Factor.ID == first.Factor.ID {
		t.Fatalf("replacement reused factor %q", first.Factor.ID)
	}
	if len(second.RetiredFactorIDs) != 1 || second.RetiredFactorIDs[0] != first.Factor.ID {
		t.Fatalf("retired factors = %v, want [%s]", second.RetiredFactorIDs, first.Factor.ID)
	}
	old, ok := m.FactorOf(first.Factor.ID)
	if !ok {
		t.Fatalf("FactorOf(%q) not found", first.Factor.ID)
	}
	if old.State != impl.FactorRetired {
		t.Fatalf("old factor state = %q, want retired", old.State)
	}
	if old.RetiredAt.IsZero() {
		t.Fatalf("old factor has no retirement stamp")
	}
	active := m.ActiveFactors("u1")
	if len(active) != 1 || active[0].ID != second.Factor.ID {
		t.Fatalf("active factors = %+v, want only %s", active, second.Factor.ID)
	}
	if second.Enrollment.State != impl.EnrollmentActive {
		t.Fatalf("activated enrollment state = %q, want active", second.Enrollment.State)
	}
}

func TestActivateRejectsStaleEpoch(t *testing.T) {
	m := newCeremony()
	first := activeFactor(t, m, "u1", "totp", enrollNow.Add(time.Hour))

	left := verifiedEnrollment(t, m, "u1", "totp", enrollNow.Add(time.Hour))
	right := verifiedEnrollment(t, m, "u1", "totp", enrollNow.Add(time.Hour))

	activateEnrollment(t, m, left.ID)
	if _, err := m.Activate(right.ID); !errors.Is(err, impl.ErrTypeConflict) {
		t.Fatalf("stale activation error = %v, want ErrTypeConflict", err)
	}
	stale, ok := m.EnrollmentOf(right.ID)
	if !ok {
		t.Fatalf("EnrollmentOf(%q) not found", right.ID)
	}
	if stale.State != impl.EnrollmentRejected {
		t.Fatalf("stale enrollment state = %q, want rejected", stale.State)
	}
	if factors := m.ActiveFactors("u1"); len(factors) != 1 {
		t.Fatalf("active factors after stale activation = %d, want 1", len(factors))
	}
	if _, found := m.FactorOf(first.Factor.ID); !found {
		t.Fatalf("FactorOf(%q) not found", first.Factor.ID)
	}
}

func TestConcurrentActivateSingleWinner(t *testing.T) {
	m := newCeremony()
	activeFactor(t, m, "u1", "totp", enrollNow.Add(time.Hour))
	left := verifiedEnrollment(t, m, "u1", "totp", enrollNow.Add(time.Hour))
	right := verifiedEnrollment(t, m, "u1", "totp", enrollNow.Add(time.Hour))

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, id := range []string{left.ID, right.ID} {
		wg.Add(1)
		go func(index int, enrollmentID string) {
			defer wg.Done()
			_, errs[index] = m.Activate(enrollmentID)
		}(i, id)
	}
	wg.Wait()

	success := 0
	conflicts := 0
	for _, err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrTypeConflict):
			conflicts++
		default:
			t.Fatalf("unexpected activation error: %v", err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("activation outcomes success=%d conflict=%d, want 1/1", success, conflicts)
	}
	if factors := m.ActiveFactors("u1"); len(factors) != 1 {
		t.Fatalf("active factors after concurrent activation = %d, want 1", len(factors))
	}
}

func TestActiveFactorLimitRejectsActivation(t *testing.T) {
	m := newCeremony()
	deadline := enrollNow.Add(time.Hour)
	for _, factorType := range []string{"totp", "webauthn", "push", "recovery"} {
		activeFactor(t, m, "u1", factorType, deadline)
	}
	if factors := m.ActiveFactors("u1"); len(factors) != 4 {
		t.Fatalf("active factors before limit = %d, want 4", len(factors))
	}

	extra := verifiedEnrollment(t, m, "u1", "sms", deadline)
	if _, err := m.Activate(extra.ID); !errors.Is(err, impl.ErrFactorLimit) {
		t.Fatalf("activation over factor limit error = %v, want ErrFactorLimit", err)
	}
	stored, ok := m.EnrollmentOf(extra.ID)
	if !ok {
		t.Fatalf("EnrollmentOf(%q) not found", extra.ID)
	}
	if stored.State != impl.EnrollmentVerified {
		t.Fatalf("rejected-by-limit enrollment state = %q, want verified", stored.State)
	}
	if factors := m.ActiveFactors("u1"); len(factors) != 4 {
		t.Fatalf("active factors after rejected activation = %d, want 4", len(factors))
	}
}

func TestRetireFactorTwiceRejected(t *testing.T) {
	m := newCeremony()
	created := activeFactor(t, m, "u1", "totp", enrollNow.Add(time.Hour))

	retired, err := m.RetireFactor(created.Factor.ID, "lost-device")
	if err != nil {
		t.Fatalf("RetireFactor(%q) failed: %v", created.Factor.ID, err)
	}
	if retired.State != impl.FactorRetired {
		t.Fatalf("retired factor state = %q, want retired", retired.State)
	}
	if retired.RetireReason != "lost-device" {
		t.Fatalf("retired factor reason = %q, want lost-device", retired.RetireReason)
	}
	if retired.RetiredAt.IsZero() {
		t.Fatalf("retired factor has no retirement stamp")
	}
	if _, err := m.RetireFactor(created.Factor.ID, "again"); !errors.Is(err, impl.ErrFactorState) {
		t.Fatalf("second retirement error = %v, want ErrFactorState", err)
	}
	if _, err := m.RetireFactor("fac-missing", "gone"); !errors.Is(err, impl.ErrFactorNotFound) {
		t.Fatalf("unknown factor error = %v, want ErrFactorNotFound", err)
	}
	if factors := m.ActiveFactors("u1"); len(factors) != 0 {
		t.Fatalf("active factors after retirement = %d, want 0", len(factors))
	}
}

func TestCancelEnrollmentStateRules(t *testing.T) {
	m := newCeremony()
	deadline := enrollNow.Add(time.Hour)

	pending := startEnrollment(t, m, "u1", "totp", deadline)
	if canceled, err := m.CancelEnrollment(pending.ID); err != nil {
		t.Fatalf("cancel pending failed: %v", err)
	} else if canceled.State != impl.EnrollmentCancelled {
		t.Fatalf("cancelled pending state = %q, want cancelled", canceled.State)
	}
	if _, err := m.CancelEnrollment(pending.ID); !errors.Is(err, impl.ErrEnrollmentState) {
		t.Fatalf("second cancel error = %v, want ErrEnrollmentState", err)
	}

	verified := verifiedEnrollment(t, m, "u1", "push", deadline)
	if canceled, err := m.CancelEnrollment(verified.ID); err != nil {
		t.Fatalf("cancel verified failed: %v", err)
	} else if canceled.State != impl.EnrollmentCancelled {
		t.Fatalf("cancelled verified state = %q, want cancelled", canceled.State)
	}

	activated := activeFactor(t, m, "u1", "webauthn", deadline)
	if _, err := m.CancelEnrollment(activated.Enrollment.ID); !errors.Is(err, impl.ErrEnrollmentState) {
		t.Fatalf("cancel active enrollment error = %v, want ErrEnrollmentState", err)
	}
	if _, err := m.CancelEnrollment("enr-missing"); !errors.Is(err, impl.ErrEnrollmentNotFound) {
		t.Fatalf("cancel unknown error = %v, want ErrEnrollmentNotFound", err)
	}
}

func TestSweepExpiredOrdersByExpiry(t *testing.T) {
	m := newCeremonyWith(impl.MfaConfig{
		MaxPendingPerUser: 4,
		MaxActiveFactors:  4,
		MaxVerifyAttempts: 3,
	})
	early := startEnrollment(t, m, "u1", "totp", enrollNow.Add(time.Hour))
	middle := startEnrollment(t, m, "u1", "webauthn", enrollNow.Add(2*time.Hour))
	late := startEnrollment(t, m, "u1", "push", enrollNow.Add(3*time.Hour))
	canceled := startEnrollment(t, m, "u1", "sms", enrollNow.Add(time.Hour))
	if _, err := m.CancelEnrollment(canceled.ID); err != nil {
		t.Fatalf("CancelEnrollment(%q) failed: %v", canceled.ID, err)
	}

	m.SetNow(enrollNow.Add(150 * time.Minute))
	swept := m.SweepExpired()
	if len(swept) != 2 {
		t.Fatalf("swept enrollments = %d, want 2", len(swept))
	}
	if swept[0].ID != early.ID || swept[1].ID != middle.ID {
		t.Fatalf("swept order = [%s %s], want [%s %s]", swept[0].ID, swept[1].ID, early.ID, middle.ID)
	}
	if swept[0].State != impl.EnrollmentExpired || swept[1].State != impl.EnrollmentExpired {
		t.Fatalf("swept states = [%s %s], want expired", swept[0].State, swept[1].State)
	}
	if stored, ok := m.EnrollmentOf(late.ID); !ok || stored.State != impl.EnrollmentPending {
		t.Fatalf("late enrollment = %+v, want pending", stored)
	}
	if again := m.SweepExpired(); len(again) != 0 {
		t.Fatalf("second sweep returned %d records, want 0", len(again))
	}
}

func TestExportOrdersRetiredFactors(t *testing.T) {
	m := newCeremony()
	deadline := enrollNow.Add(time.Hour)
	first := activeFactor(t, m, "u1", "totp", deadline)
	second := activeFactor(t, m, "u1", "totp", deadline)
	third := activeFactor(t, m, "u1", "webauthn", deadline)
	activeFactor(t, m, "u2", "totp", deadline)

	exported := m.ExportFactors("u1")
	if len(exported) != 3 {
		t.Fatalf("exported factors = %d, want 3", len(exported))
	}
	if exported[0].ID != first.Factor.ID || exported[1].ID != second.Factor.ID || exported[2].ID != third.Factor.ID {
		t.Fatalf("exported order = [%s %s %s]", exported[0].ID, exported[1].ID, exported[2].ID)
	}
	if exported[0].State != impl.FactorRetired {
		t.Fatalf("first exported state = %q, want retired", exported[0].State)
	}
	active := m.ActiveFactors("u1")
	if len(active) != 2 || active[0].ID != second.Factor.ID || active[1].ID != third.Factor.ID {
		t.Fatalf("active factors order = %+v, want [%s %s]", active, second.Factor.ID, third.Factor.ID)
	}
}

func TestSnapshotRestoreKeepsVerifiedPending(t *testing.T) {
	m := newCeremony()
	deadline := enrollNow.Add(time.Hour)
	first := activeFactor(t, m, "u1", "totp", deadline)

	pending := startEnrollment(t, m, "u1", "totp", deadline)
	if _, err := m.SubmitVerification(pending.ID, "wrong-once"); !errors.Is(err, impl.ErrVerificationFailed) {
		t.Fatalf("wrong secret error = %v, want ErrVerificationFailed", err)
	}
	verified := submitCode(t, m, pending.ID, enrollSecret)

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("Snapshot returned no bytes")
	}

	restored := newCeremony()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.EnrollmentOf(verified.ID)
	if !ok {
		t.Fatalf("restored EnrollmentOf(%q) not found", verified.ID)
	}
	if stored.State != impl.EnrollmentVerified {
		t.Fatalf("restored enrollment state = %q, want verified", stored.State)
	}
	if stored.Attempts != 1 {
		t.Fatalf("restored enrollment attempts = %d, want 1", stored.Attempts)
	}
	if factors := restored.ActiveFactors("u1"); len(factors) != 1 || factors[0].ID != first.Factor.ID {
		t.Fatalf("restored active factors = %+v, want only %s", factors, first.Factor.ID)
	}
	activated := activateEnrollment(t, restored, verified.ID)
	if len(activated.RetiredFactorIDs) != 1 || activated.RetiredFactorIDs[0] != first.Factor.ID {
		t.Fatalf("restored activation retired %v, want [%s]", activated.RetiredFactorIDs, first.Factor.ID)
	}
	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
}
