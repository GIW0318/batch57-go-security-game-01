package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-20"
)

var enrollmentNow = time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)

func guardConfig() impl.RetirementConfig {
	return impl.RetirementConfig{
		MaxRetirementLead:            4 * time.Hour,
		MaxMethodsPerAccount:         6,
		MaxReplacementsPerRetirement: 2,
		MaxRetirementsPerAccount:     6,
	}
}

func newGuard(cfg impl.RetirementConfig) *impl.AuthMethodRetirementGuard {
	g := impl.NewAuthMethodRetirementGuard(cfg)
	g.SetNow(enrollmentNow)
	return g
}

func mustEnroll(t *testing.T, g *impl.AuthMethodRetirementGuard, accountID, methodID, kind string) impl.AuthMethod {
	t.Helper()
	method, err := g.EnrollMethod(accountID, methodID, kind)
	if err != nil {
		t.Fatalf("EnrollMethod(%q, %q, %q) failed: %v", accountID, methodID, kind, err)
	}
	return method
}

func mustBegin(t *testing.T, g *impl.AuthMethodRetirementGuard, accountID, methodID string, lead time.Duration) impl.Retirement {
	t.Helper()
	ret, err := g.BeginRetirement(accountID, methodID, lead)
	if err != nil {
		t.Fatalf("BeginRetirement(%q, %q, %v) failed: %v", accountID, methodID, lead, err)
	}
	return ret
}

func methodsContain(methods []impl.AuthMethod, methodID string) bool {
	for _, method := range methods {
		if method.MethodID == methodID {
			return true
		}
	}
	return false
}

func TestEnrollMethodValidation(t *testing.T) {
	g := newGuard(guardConfig())
	if _, err := g.EnrollMethod("", "m1", "totp"); !errors.Is(err, impl.ErrInvalidMethod) {
		t.Fatalf("blank account error = %v, want ErrInvalidMethod", err)
	}
	if _, err := g.EnrollMethod("acct-1", " ", "totp"); !errors.Is(err, impl.ErrInvalidMethod) {
		t.Fatalf("blank method error = %v, want ErrInvalidMethod", err)
	}
	if _, err := g.EnrollMethod("acct-1", "m1", "  "); !errors.Is(err, impl.ErrInvalidMethod) {
		t.Fatalf("blank kind error = %v, want ErrInvalidMethod", err)
	}
	method := mustEnroll(t, g, "acct-1", "m1", "totp")
	if method.State != impl.MethodActive || method.MethodID != "m1" || method.Kind != "totp" || method.Ref == "" {
		t.Fatalf("enrolled method = %+v, want active totp with ref", method)
	}
	if _, err := g.EnrollMethod("acct-1", "m1", "webauthn"); !errors.Is(err, impl.ErrMethodExists) {
		t.Fatalf("duplicate method error = %v, want ErrMethodExists", err)
	}
	if _, ok := g.MethodOf("acct-1", "m1"); !ok {
		t.Fatal("MethodOf(acct-1, m1) not found")
	}
	if _, ok := g.MethodOf("acct-1", "missing"); ok {
		t.Fatal("MethodOf reported unknown method")
	}
	mustEnroll(t, g, "acct-2", "m1", "totp")
}

func TestMethodLimitFreesAfterRetirement(t *testing.T) {
	cfg := guardConfig()
	cfg.MaxMethodsPerAccount = 2
	g := newGuard(cfg)
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	if _, err := g.EnrollMethod("acct-1", "m3", "recovery_code"); !errors.Is(err, impl.ErrMethodLimit) {
		t.Fatalf("over limit error = %v, want ErrMethodLimit", err)
	}
	ret := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	g.SetNow(ret.EffectiveAt.Add(time.Minute))
	if _, err := g.VerifyRetirement("acct-1", "m1"); err != nil {
		t.Fatalf("VerifyRetirement failed: %v", err)
	}
	mustEnroll(t, g, "acct-1", "m3", "recovery_code")
	active := g.ActiveMethods("acct-1")
	if len(active) != 2 || !methodsContain(active, "m2") || !methodsContain(active, "m3") {
		t.Fatalf("active methods = %+v, want m2 and m3", active)
	}
}

func TestBeginRetirementLastMethodRejected(t *testing.T) {
	g := newGuard(guardConfig())
	mustEnroll(t, g, "acct-1", "m1", "totp")
	if _, err := g.BeginRetirement("acct-1", "m1", 2*time.Hour); !errors.Is(err, impl.ErrLastMethod) {
		t.Fatalf("last method retirement error = %v, want ErrLastMethod", err)
	}
	if _, ok := g.RetirementOf("acct-1", "m1"); ok {
		t.Fatal("retirement created for the last method")
	}
	if method, _ := g.MethodOf("acct-1", "m1"); method.State != impl.MethodActive {
		t.Fatalf("method state = %q, want active", method.State)
	}
	if _, err := g.BeginRetirement("acct-1", "missing", 2*time.Hour); !errors.Is(err, impl.ErrMethodNotFound) {
		t.Fatalf("unknown method error = %v, want ErrMethodNotFound", err)
	}
	if _, err := g.BeginRetirement("ghost", "m1", 2*time.Hour); !errors.Is(err, impl.ErrMethodNotFound) {
		t.Fatalf("unknown account error = %v, want ErrMethodNotFound", err)
	}
}

func TestBeginRetirementIdempotent(t *testing.T) {
	g := newGuard(guardConfig())
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	if _, err := g.BeginRetirement("acct-1", "m1", 0); !errors.Is(err, impl.ErrInvalidLead) {
		t.Fatalf("zero lead error = %v, want ErrInvalidLead", err)
	}
	if _, err := g.BeginRetirement("acct-1", "m1", 5*time.Hour); !errors.Is(err, impl.ErrInvalidLead) {
		t.Fatalf("oversized lead error = %v, want ErrInvalidLead", err)
	}
	ret := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	if ret.State != impl.RetirementPending || ret.MethodID != "m1" || ret.AccountID != "acct-1" {
		t.Fatalf("retirement = %+v, want pending for m1", ret)
	}
	if !ret.EffectiveAt.Equal(enrollmentNow.Add(2 * time.Hour)) {
		t.Fatalf("effective at = %v, want %v", ret.EffectiveAt, enrollmentNow.Add(2*time.Hour))
	}
	if !ret.CreatedAt.Equal(enrollmentNow) {
		t.Fatalf("created at = %v, want %v", ret.CreatedAt, enrollmentNow)
	}
	if method, _ := g.MethodOf("acct-1", "m1"); method.State != impl.MethodPending {
		t.Fatalf("method state = %q, want %q", method.State, impl.MethodPending)
	}
	again := mustBegin(t, g, "acct-1", "m1", time.Hour)
	if again.ID != ret.ID || !again.EffectiveAt.Equal(ret.EffectiveAt) {
		t.Fatalf("second begin = %+v, want first schedule %+v", again, ret)
	}
	if list := g.Retirements("acct-1"); len(list) != 1 {
		t.Fatalf("retirements = %+v, want a single schedule", list)
	}
}

func TestCancelRetirementRestoresMethod(t *testing.T) {
	g := newGuard(guardConfig())
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	first := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	cancelled, err := g.CancelRetirement("acct-1", "m1")
	if err != nil {
		t.Fatalf("CancelRetirement failed: %v", err)
	}
	if cancelled.State != impl.RetirementCancelled || !cancelled.CancelledAt.Equal(enrollmentNow) {
		t.Fatalf("cancelled retirement = %+v", cancelled)
	}
	if method, _ := g.MethodOf("acct-1", "m1"); method.State != impl.MethodActive {
		t.Fatalf("method state = %q, want active", method.State)
	}
	if active := g.ActiveMethods("acct-1"); len(active) != 2 {
		t.Fatalf("active methods = %+v, want both methods", active)
	}
	if _, err := g.CancelRetirement("acct-1", "m1"); !errors.Is(err, impl.ErrRetirementNotFound) {
		t.Fatalf("second cancel error = %v, want ErrRetirementNotFound", err)
	}
	second := mustBegin(t, g, "acct-1", "m1", time.Hour)
	if second.ID == first.ID {
		t.Fatalf("rescheduled retirement reused id %q", second.ID)
	}
	g.SetNow(second.EffectiveAt.Add(time.Minute))
	if _, err := g.VerifyRetirement("acct-1", "m1"); err != nil {
		t.Fatalf("VerifyRetirement failed: %v", err)
	}
	if _, err := g.CancelRetirement("acct-1", "m1"); !errors.Is(err, impl.ErrMethodRetired) {
		t.Fatalf("cancel retired method error = %v, want ErrMethodRetired", err)
	}
}

func TestReplacementRegistrationRules(t *testing.T) {
	cfg := guardConfig()
	cfg.MaxReplacementsPerRetirement = 1
	g := newGuard(cfg)
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	if _, err := g.RegisterReplacement("acct-1", "m1", "r1", "webauthn", enrollmentNow); !errors.Is(err, impl.ErrRetirementNotFound) {
		t.Fatalf("replacement without schedule error = %v, want ErrRetirementNotFound", err)
	}
	ret := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	late := ret.EffectiveAt.Add(time.Hour)
	if _, err := g.RegisterReplacement("acct-1", "m1", "r1", "webauthn", late); !errors.Is(err, impl.ErrReplacementLate) {
		t.Fatalf("late replacement error = %v, want ErrReplacementLate", err)
	}
	if _, err := g.RegisterReplacement("acct-1", "m1", "  ", "webauthn", enrollmentNow); !errors.Is(err, impl.ErrInvalidReplacement) {
		t.Fatalf("blank replacement error = %v, want ErrInvalidReplacement", err)
	}
	if _, err := g.RegisterReplacement("acct-1", "m1", "r1", " ", enrollmentNow); !errors.Is(err, impl.ErrInvalidReplacement) {
		t.Fatalf("blank kind error = %v, want ErrInvalidReplacement", err)
	}
	repl, err := g.RegisterReplacement("acct-1", "m1", "r1", "webauthn", enrollmentNow.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("RegisterReplacement failed: %v", err)
	}
	if repl.State != impl.ReplacementPending || repl.MethodID != "m1" || repl.Kind != "webauthn" {
		t.Fatalf("replacement = %+v, want pending for m1", repl)
	}
	if _, err := g.RegisterReplacement("acct-1", "m1", "r1", "webauthn", enrollmentNow); !errors.Is(err, impl.ErrReplacementExists) {
		t.Fatalf("duplicate replacement error = %v, want ErrReplacementExists", err)
	}
	if _, err := g.RegisterReplacement("acct-1", "m1", "r2", "totp", enrollmentNow); !errors.Is(err, impl.ErrReplacementLimit) {
		t.Fatalf("over replacement limit error = %v, want ErrReplacementLimit", err)
	}
	if _, err := g.RegisterReplacement("acct-1", "m1", "m2", "totp", enrollmentNow); !errors.Is(err, impl.ErrReplacementExists) {
		t.Fatalf("replacement reusing method id error = %v, want ErrReplacementExists", err)
	}
}

func TestReplacementCountsAtEffectiveTime(t *testing.T) {
	g := newGuard(guardConfig())
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	ret := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	if _, err := g.RegisterReplacement("acct-1", "m1", "r1", "webauthn", enrollmentNow.Add(30*time.Minute)); err != nil {
		t.Fatalf("RegisterReplacement failed: %v", err)
	}
	atStart := g.MethodsAt("acct-1", enrollmentNow)
	if len(atStart) != 2 || !methodsContain(atStart, "m1") || !methodsContain(atStart, "m2") {
		t.Fatalf("methods at start = %+v, want m1 and m2", atStart)
	}
	atHalf := g.MethodsAt("acct-1", enrollmentNow.Add(time.Hour))
	if len(atHalf) != 3 || !methodsContain(atHalf, "r1") {
		t.Fatalf("methods after replacement effective = %+v, want r1 counted", atHalf)
	}
	atEffective := g.MethodsAt("acct-1", ret.EffectiveAt)
	if len(atEffective) != 2 || methodsContain(atEffective, "m1") || !methodsContain(atEffective, "r1") {
		t.Fatalf("methods at retirement effective = %+v, want m2 and r1 only", atEffective)
	}
	if _, err := g.ActivateReplacement("acct-1", "r1"); !errors.Is(err, impl.ErrReplacementNotDue) {
		t.Fatalf("early activation error = %v, want ErrReplacementNotDue", err)
	}
	g.SetNow(enrollmentNow.Add(45 * time.Minute))
	active, err := g.ActivateReplacement("acct-1", "r1")
	if err != nil {
		t.Fatalf("ActivateReplacement failed: %v", err)
	}
	if active.State != impl.ReplacementActive || !active.ActivatedAt.Equal(enrollmentNow.Add(45*time.Minute)) {
		t.Fatalf("activated replacement = %+v", active)
	}
	again, err := g.ActivateReplacement("acct-1", "r1")
	if err != nil || again.State != impl.ReplacementActive {
		t.Fatalf("second activation = %+v, %v", again, err)
	}
}

func TestVerifyRetirementNotDue(t *testing.T) {
	g := newGuard(guardConfig())
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	ret := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	g.SetNow(ret.EffectiveAt.Add(-time.Minute))
	if _, err := g.VerifyRetirement("acct-1", "m1"); !errors.Is(err, impl.ErrRetirementNotDue) {
		t.Fatalf("early verify error = %v, want ErrRetirementNotDue", err)
	}
	stored, ok := g.RetirementOf("acct-1", "m1")
	if !ok || stored.State != impl.RetirementPending || !stored.CommittedAt.IsZero() {
		t.Fatalf("retirement after early verify = %+v, %v", stored, ok)
	}
	if method, _ := g.MethodOf("acct-1", "m1"); method.State != impl.MethodPending {
		t.Fatalf("method state = %q, want pending", method.State)
	}
}

func TestVerifyRetirementCommits(t *testing.T) {
	g := newGuard(guardConfig())
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	ret := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	commitAt := ret.EffectiveAt.Add(time.Minute)
	g.SetNow(commitAt)
	committed, err := g.VerifyRetirement("acct-1", "m1")
	if err != nil {
		t.Fatalf("VerifyRetirement failed: %v", err)
	}
	if committed.State != impl.RetirementCommitted || !committed.CommittedAt.Equal(commitAt) {
		t.Fatalf("committed retirement = %+v, want committed at %v", committed, commitAt)
	}
	if method, _ := g.MethodOf("acct-1", "m1"); method.State != impl.MethodRetired {
		t.Fatalf("method state = %q, want retired", method.State)
	}
	active := g.ActiveMethods("acct-1")
	if len(active) != 1 || !methodsContain(active, "m2") {
		t.Fatalf("active methods = %+v, want only m2", active)
	}
	if later := g.MethodsAt("acct-1", commitAt.Add(24*time.Hour)); methodsContain(later, "m1") {
		t.Fatalf("methods at later time = %+v, want m1 gone", later)
	}
	again, err := g.VerifyRetirement("acct-1", "m1")
	if err != nil || again.State != impl.RetirementCommitted || !again.CommittedAt.Equal(commitAt) {
		t.Fatalf("second verify = %+v, %v; want unchanged committed record", again, err)
	}
	if _, err := g.BeginRetirement("acct-1", "m1", time.Hour); !errors.Is(err, impl.ErrMethodRetired) {
		t.Fatalf("retire retired method error = %v, want ErrMethodRetired", err)
	}
}

func TestVerifyRollbackKeepsMethodActive(t *testing.T) {
	g := newGuard(guardConfig())
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	firstRet := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	secondRet := mustBegin(t, g, "acct-1", "m2", time.Hour)
	if !secondRet.EffectiveAt.Before(firstRet.EffectiveAt) {
		t.Fatalf("second schedule effective %v, want before %v", secondRet.EffectiveAt, firstRet.EffectiveAt)
	}
	g.SetNow(secondRet.EffectiveAt.Add(time.Minute))
	if _, err := g.VerifyRetirement("acct-1", "m2"); err != nil {
		t.Fatalf("VerifyRetirement(m2) failed: %v", err)
	}
	g.SetNow(firstRet.EffectiveAt.Add(time.Minute))
	rolledBack, err := g.VerifyRetirement("acct-1", "m1")
	if !errors.Is(err, impl.ErrRetirementRolledBack) {
		t.Fatalf("rollback error = %v, want ErrRetirementRolledBack", err)
	}
	if rolledBack.State != impl.RetirementRolledBack || rolledBack.RolledBackAt.IsZero() {
		t.Fatalf("rolled back retirement = %+v", rolledBack)
	}
	if method, _ := g.MethodOf("acct-1", "m1"); method.State != impl.MethodActive {
		t.Fatalf("method state after rollback = %q, want active", method.State)
	}
	active := g.ActiveMethods("acct-1")
	if len(active) != 1 || !methodsContain(active, "m1") {
		t.Fatalf("active methods after rollback = %+v, want m1", active)
	}
}

func TestReplacementSavesRetirement(t *testing.T) {
	g := newGuard(guardConfig())
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	m1Ret := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	if _, err := g.RegisterReplacement("acct-1", "m1", "r1", "webauthn", enrollmentNow.Add(30*time.Minute)); err != nil {
		t.Fatalf("RegisterReplacement failed: %v", err)
	}
	m2Ret := mustBegin(t, g, "acct-1", "m2", time.Hour)
	g.SetNow(m2Ret.EffectiveAt.Add(time.Minute))
	if _, err := g.VerifyRetirement("acct-1", "m2"); err != nil {
		t.Fatalf("VerifyRetirement(m2) failed: %v", err)
	}
	g.SetNow(m1Ret.EffectiveAt.Add(time.Minute))
	committed, err := g.VerifyRetirement("acct-1", "m1")
	if err != nil {
		t.Fatalf("VerifyRetirement(m1) failed: %v", err)
	}
	if committed.State != impl.RetirementCommitted {
		t.Fatalf("m1 retirement = %+v, want committed", committed)
	}
	atEffective := g.MethodsAt("acct-1", m1Ret.EffectiveAt.Add(time.Minute))
	if len(atEffective) != 1 || !methodsContain(atEffective, "r1") {
		t.Fatalf("methods after m1 effective = %+v, want replacement r1 only", atEffective)
	}
}

func TestRollbackAllowsReschedule(t *testing.T) {
	g := newGuard(guardConfig())
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	m1Ret := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	m2Ret := mustBegin(t, g, "acct-1", "m2", time.Hour)
	g.SetNow(m2Ret.EffectiveAt.Add(time.Minute))
	if _, err := g.VerifyRetirement("acct-1", "m2"); err != nil {
		t.Fatalf("VerifyRetirement(m2) failed: %v", err)
	}
	g.SetNow(m1Ret.EffectiveAt.Add(time.Minute))
	if _, err := g.VerifyRetirement("acct-1", "m1"); !errors.Is(err, impl.ErrRetirementRolledBack) {
		t.Fatalf("rollback error = %v, want ErrRetirementRolledBack", err)
	}
	list := g.Retirements("acct-1")
	if len(list) != 2 || list[0].State != impl.RetirementRolledBack || list[1].State != impl.RetirementCommitted {
		t.Fatalf("retirements = %+v, want rolled_back then committed", list)
	}
	mustEnroll(t, g, "acct-1", "m3", "recovery_code")
	rescheduled := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	wantRescheduledAt := m1Ret.EffectiveAt.Add(time.Minute).Add(2 * time.Hour)
	if rescheduled.State != impl.RetirementPending || !rescheduled.EffectiveAt.Equal(wantRescheduledAt) {
		t.Fatalf("rescheduled retirement = %+v, want effective %v", rescheduled, wantRescheduledAt)
	}
	if list := g.Retirements("acct-1"); len(list) != 3 {
		t.Fatalf("retirements after reschedule = %+v, want three records", list)
	}
	latest, ok := g.RetirementOf("acct-1", "m1")
	if !ok || latest.ID != rescheduled.ID || latest.State != impl.RetirementPending {
		t.Fatalf("RetirementOf(m1) = %+v, %v; want newest pending", latest, ok)
	}
}

func TestRetirementLimitAndLookups(t *testing.T) {
	cfg := guardConfig()
	cfg.MaxRetirementsPerAccount = 1
	g := newGuard(cfg)
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	if _, err := g.CancelRetirement("acct-1", "m1"); err != nil {
		t.Fatalf("CancelRetirement failed: %v", err)
	}
	if _, err := g.BeginRetirement("acct-1", "m1", 2*time.Hour); !errors.Is(err, impl.ErrRetirementLimit) {
		t.Fatalf("schedule over limit error = %v, want ErrRetirementLimit", err)
	}
	if list := g.Retirements("acct-1"); len(list) != 1 {
		t.Fatalf("retirements = %+v, want one record", list)
	}
	if _, ok := g.RetirementOf("acct-1", "m2"); ok {
		t.Fatal("RetirementOf reported a schedule for m2")
	}
	if list := g.Retirements("ghost"); len(list) != 0 {
		t.Fatalf("retirements of unknown account = %+v, want none", list)
	}
}

func TestSnapshotRestoreKeepsSchedules(t *testing.T) {
	g := newGuard(guardConfig())
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	ret := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	if _, err := g.RegisterReplacement("acct-1", "m1", "r1", "webauthn", enrollmentNow.Add(30*time.Minute)); err != nil {
		t.Fatalf("RegisterReplacement failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard(guardConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	method, ok := restored.MethodOf("acct-1", "m1")
	if !ok || method.State != impl.MethodPending {
		t.Fatalf("restored method = %+v, %v; want pending", method, ok)
	}
	storedRet, ok := restored.RetirementOf("acct-1", "m1")
	if !ok || storedRet.State != impl.RetirementPending || !storedRet.EffectiveAt.Equal(ret.EffectiveAt) {
		t.Fatalf("restored retirement = %+v, %v", storedRet, ok)
	}
	if list := restored.Replacements("acct-1"); len(list) != 1 || list[0].ID != "r1" {
		t.Fatalf("restored replacements = %+v, want r1", list)
	}
	atEffective := restored.MethodsAt("acct-1", ret.EffectiveAt)
	if !methodsContain(atEffective, "r1") || methodsContain(atEffective, "m1") {
		t.Fatalf("restored methods at effective = %+v", atEffective)
	}
	if err := restored.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if method, ok := restored.MethodOf("acct-1", "m1"); !ok || method.State != impl.MethodPending {
		t.Fatalf("state changed after malformed restore: %+v %v", method, ok)
	}
	restored.SetNow(ret.EffectiveAt.Add(time.Minute))
	committed, err := restored.VerifyRetirement("acct-1", "m1")
	if err != nil || committed.State != impl.RetirementCommitted {
		t.Fatalf("verify after restore = %+v, %v", committed, err)
	}
}

func TestConcurrentVerifyCommitsOnce(t *testing.T) {
	g := newGuard(guardConfig())
	mustEnroll(t, g, "acct-1", "m1", "totp")
	mustEnroll(t, g, "acct-1", "m2", "webauthn")
	ret := mustBegin(t, g, "acct-1", "m1", 2*time.Hour)
	commitAt := ret.EffectiveAt.Add(time.Minute)
	g.SetNow(commitAt)
	const workers = 24
	var wg sync.WaitGroup
	results := make(chan impl.Retirement, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			record, err := g.VerifyRetirement("acct-1", "m1")
			results <- record
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent verify failed: %v", err)
		}
	}
	for record := range results {
		if record.State != impl.RetirementCommitted || !record.CommittedAt.Equal(commitAt) {
			t.Fatalf("concurrent result = %+v, want single committed record", record)
		}
	}
	if method, _ := g.MethodOf("acct-1", "m1"); method.State != impl.MethodRetired {
		t.Fatalf("method state = %q, want retired", method.State)
	}
	if active := g.ActiveMethods("acct-1"); len(active) != 1 || !methodsContain(active, "m2") {
		t.Fatalf("active methods = %+v, want only m2", active)
	}
}
