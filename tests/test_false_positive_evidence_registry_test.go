package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-12"
)

func registryConfig() impl.RegistryConfig {
	return impl.RegistryConfig{
		MaxAlerts:           8,
		MaxEvidencePerAlert: 12,
		MaxTTLSteps:         40,
	}
}

func newRegistry(cfg impl.RegistryConfig) *impl.FalsePositiveEvidenceRegistry {
	return impl.NewFalsePositiveEvidenceRegistry(cfg)
}

func registerAlert(t *testing.T, r *impl.FalsePositiveEvidenceRegistry, alertID, advisoryID string, revision int) impl.AlertRecord {
	t.Helper()
	alert, err := r.RegisterAlert(alertID, advisoryID, revision)
	if err != nil {
		t.Fatalf("RegisterAlert(%q, %q, %d) failed: %v", alertID, advisoryID, revision, err)
	}
	return alert
}

func submitEvidence(t *testing.T, r *impl.FalsePositiveEvidenceRegistry, alertID, evidenceID, class, origin string, ttl int) impl.Evidence {
	t.Helper()
	evidence, err := r.SubmitEvidence(alertID, evidenceID, class, origin, ttl)
	if err != nil {
		t.Fatalf("SubmitEvidence(%q, %q, %q, %q, %d) failed: %v", alertID, evidenceID, class, origin, ttl, err)
	}
	return evidence
}

func requireVerdict(t *testing.T, r *impl.FalsePositiveEvidenceRegistry, alertID string) impl.Verdict {
	t.Helper()
	verdict, err := r.Verdict(alertID)
	if err != nil {
		t.Fatalf("Verdict(%q) failed: %v", alertID, err)
	}
	return verdict
}

func TestRegisterAlertValidation(t *testing.T) {
	r := newRegistry(impl.RegistryConfig{MaxAlerts: 1, MaxEvidencePerAlert: 4, MaxTTLSteps: 10})
	if err := r.SetStep(-1); !errors.Is(err, impl.ErrInvalidStep) {
		t.Fatalf("negative step error = %v, want ErrInvalidStep", err)
	}
	if err := r.SetStep(3); err != nil {
		t.Fatalf("SetStep(3) failed: %v", err)
	}
	if _, err := r.RegisterAlert(" ", "adv", 1); !errors.Is(err, impl.ErrInvalidAlert) {
		t.Fatalf("blank alert error = %v, want ErrInvalidAlert", err)
	}
	if _, err := r.RegisterAlert("a1", "  ", 1); !errors.Is(err, impl.ErrInvalidAlert) {
		t.Fatalf("blank advisory error = %v, want ErrInvalidAlert", err)
	}
	if _, err := r.RegisterAlert("a1", "adv", 0); !errors.Is(err, impl.ErrInvalidAlert) {
		t.Fatalf("zero revision error = %v, want ErrInvalidAlert", err)
	}
	alert := registerAlert(t, r, "a1", "adv", 1)
	if alert.State != impl.AlertPending || alert.Revision != 1 {
		t.Fatalf("new alert = %+v, want pending revision 1", alert)
	}
	if _, err := r.RegisterAlert("a1", "adv", 1); !errors.Is(err, impl.ErrAlertExists) {
		t.Fatalf("duplicate alert error = %v, want ErrAlertExists", err)
	}
	if _, err := r.RegisterAlert("a2", "adv", 1); !errors.Is(err, impl.ErrAlertLimit) {
		t.Fatalf("alert over limit error = %v, want ErrAlertLimit", err)
	}
}

func TestSubmitEvidenceValidation(t *testing.T) {
	r := newRegistry(registryConfig())
	registerAlert(t, r, "a1", "adv", 1)
	if _, err := r.SubmitEvidence("missing", "e1", impl.ClassReachability, "o1", 5); !errors.Is(err, impl.ErrAlertNotFound) {
		t.Fatalf("unknown alert error = %v, want ErrAlertNotFound", err)
	}
	if _, err := r.SubmitEvidence("a1", " ", impl.ClassReachability, "o1", 5); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("blank evidence id error = %v, want ErrInvalidEvidence", err)
	}
	if _, err := r.SubmitEvidence("a1", "e1", impl.ClassReachability, " ", 5); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("blank origin error = %v, want ErrInvalidEvidence", err)
	}
	if _, err := r.SubmitEvidence("a1", "e1", "rumour", "o1", 5); !errors.Is(err, impl.ErrUnknownClass) {
		t.Fatalf("unknown class error = %v, want ErrUnknownClass", err)
	}
	if _, err := r.SubmitEvidence("a1", "e1", impl.ClassReachability, "o1", 0); !errors.Is(err, impl.ErrTTLRange) {
		t.Fatalf("zero ttl error = %v, want ErrTTLRange", err)
	}
	if _, err := r.SubmitEvidence("a1", "e1", impl.ClassReachability, "o1", 41); !errors.Is(err, impl.ErrTTLRange) {
		t.Fatalf("oversized ttl error = %v, want ErrTTLRange", err)
	}
	submitEvidence(t, r, "a1", "e1", impl.ClassReachability, "o1", 5)
	if _, err := r.SubmitEvidence("a1", "e1", impl.ClassVendorFix, "o2", 5); !errors.Is(err, impl.ErrEvidenceExists) {
		t.Fatalf("duplicate evidence error = %v, want ErrEvidenceExists", err)
	}
}

func TestEvidenceLimit(t *testing.T) {
	r := newRegistry(impl.RegistryConfig{MaxAlerts: 4, MaxEvidencePerAlert: 2, MaxTTLSteps: 20})
	registerAlert(t, r, "a1", "adv", 1)
	submitEvidence(t, r, "a1", "e1", impl.ClassReachability, "o1", 5)
	submitEvidence(t, r, "a1", "e2", impl.ClassVendorFix, "o2", 5)
	if _, err := r.SubmitEvidence("a1", "e3", impl.ClassReachability, "o3", 5); !errors.Is(err, impl.ErrEvidenceLimit) {
		t.Fatalf("evidence over limit error = %v, want ErrEvidenceLimit", err)
	}
	evidence, err := r.EvidenceOf("a1")
	if err != nil {
		t.Fatalf("EvidenceOf failed: %v", err)
	}
	if len(evidence) != 2 {
		t.Fatalf("evidence count = %d, want 2", len(evidence))
	}
}

func TestSingleClassKeepsHold(t *testing.T) {
	r := newRegistry(registryConfig())
	registerAlert(t, r, "a1", "adv", 1)
	submitEvidence(t, r, "a1", "e1", impl.ClassReachability, "o1", 10)
	verdict := requireVerdict(t, r, "a1")
	if verdict.State != impl.AlertHold || verdict.EffectiveCount != 1 {
		t.Fatalf("verdict = %+v, want hold with 1 effective evidence", verdict)
	}
	classes, err := r.EffectiveClasses("a1")
	if err != nil {
		t.Fatalf("EffectiveClasses failed: %v", err)
	}
	if len(classes) != 1 || classes[0] != impl.ClassReachability {
		t.Fatalf("classes = %v, want [reachability]", classes)
	}
	alert, ok := r.AlertOf("a1")
	if !ok || alert.State != impl.AlertHold {
		t.Fatalf("alert = %+v, %v; want hold", alert, ok)
	}
}

func TestTwoIndependentClassesConfirm(t *testing.T) {
	r := newRegistry(registryConfig())
	registerAlert(t, r, "a1", "adv", 1)
	submitEvidence(t, r, "a1", "e1", impl.ClassReachability, "origin-a", 10)
	submitEvidence(t, r, "a1", "e2", impl.ClassVendorFix, "origin-b", 10)
	verdict := requireVerdict(t, r, "a1")
	if verdict.State != impl.AlertConfirmed || verdict.EffectiveCount != 2 {
		t.Fatalf("verdict = %+v, want confirmed with 2 effective evidence", verdict)
	}
	if len(verdict.Classes) != 2 || verdict.Classes[0] != impl.ClassReachability || verdict.Classes[1] != impl.ClassVendorFix {
		t.Fatalf("verdict classes = %v, want [reachability vendor_fix]", verdict.Classes)
	}
	if verdict.Revision != 1 || verdict.AlertID != "a1" {
		t.Fatalf("verdict identity = %+v, want a1 revision 1", verdict)
	}
	alert, ok := r.AlertOf("a1")
	if !ok || alert.State != impl.AlertConfirmed {
		t.Fatalf("alert = %+v, %v; want confirmed", alert, ok)
	}
}

func TestWithdrawEvidenceRecomputes(t *testing.T) {
	r := newRegistry(registryConfig())
	registerAlert(t, r, "a1", "adv", 1)
	submitEvidence(t, r, "a1", "e1", impl.ClassReachability, "origin-a", 10)
	submitEvidence(t, r, "a1", "e2", impl.ClassVendorFix, "origin-b", 10)
	withdrawn, err := r.WithdrawEvidence("a1", "e2")
	if err != nil {
		t.Fatalf("WithdrawEvidence failed: %v", err)
	}
	if withdrawn.State != impl.EvidenceWithdrawn {
		t.Fatalf("withdrawn evidence = %+v, want withdrawn", withdrawn)
	}
	if verdict := requireVerdict(t, r, "a1"); verdict.State != impl.AlertHold {
		t.Fatalf("verdict after withdrawal = %+v, want hold", verdict)
	}
	again, err := r.WithdrawEvidence("a1", "e2")
	if err != nil {
		t.Fatalf("second WithdrawEvidence failed: %v", err)
	}
	if again.ID != withdrawn.ID || again.State != impl.EvidenceWithdrawn {
		t.Fatalf("second withdrawal = %+v, want same withdrawn record", again)
	}
	if _, err := r.WithdrawEvidence("a1", "e-missing"); !errors.Is(err, impl.ErrEvidenceNotFound) {
		t.Fatalf("withdraw unknown evidence error = %v, want ErrEvidenceNotFound", err)
	}
}

func TestExpireEvidenceReturnsToPending(t *testing.T) {
	r := newRegistry(registryConfig())
	if err := r.SetStep(10); err != nil {
		t.Fatalf("SetStep failed: %v", err)
	}
	registerAlert(t, r, "a1", "adv", 1)
	registerAlert(t, r, "a2", "adv", 1)
	submitEvidence(t, r, "a1", "e1", impl.ClassReachability, "o1", 5)
	submitEvidence(t, r, "a2", "e2", impl.ClassReachability, "o2", 5)
	submitEvidence(t, r, "a2", "e3", impl.ClassVendorFix, "o3", 10)
	if verdict := requireVerdict(t, r, "a1"); verdict.State != impl.AlertHold {
		t.Fatalf("a1 before expiry = %+v, want hold", verdict)
	}
	if verdict := requireVerdict(t, r, "a2"); verdict.State != impl.AlertConfirmed {
		t.Fatalf("a2 before expiry = %+v, want confirmed", verdict)
	}
	if err := r.SetStep(15); err != nil {
		t.Fatalf("SetStep(15) failed: %v", err)
	}
	changed := r.ExpireDue()
	if len(changed) != 2 || changed[0] != "a1" || changed[1] != "a2" {
		t.Fatalf("expire sweep = %v, want [a1 a2]", changed)
	}
	if verdict := requireVerdict(t, r, "a1"); verdict.State != impl.AlertPending || verdict.EffectiveCount != 0 {
		t.Fatalf("a1 after expiry = %+v, want pending", verdict)
	}
	if verdict := requireVerdict(t, r, "a2"); verdict.State != impl.AlertHold || verdict.EffectiveCount != 1 {
		t.Fatalf("a2 after expiry = %+v, want hold", verdict)
	}
}

func TestExpireDueIgnoresFutureEvidence(t *testing.T) {
	r := newRegistry(registryConfig())
	if err := r.SetStep(10); err != nil {
		t.Fatalf("SetStep failed: %v", err)
	}
	registerAlert(t, r, "a1", "adv", 1)
	submitEvidence(t, r, "a1", "e1", impl.ClassReachability, "o1", 5)
	if err := r.SetStep(14); err != nil {
		t.Fatalf("SetStep(14) failed: %v", err)
	}
	if changed := r.ExpireDue(); len(changed) != 0 {
		t.Fatalf("premature sweep = %v, want none", changed)
	}
	if verdict := requireVerdict(t, r, "a1"); verdict.State != impl.AlertHold {
		t.Fatalf("verdict before expiry = %+v, want hold", verdict)
	}
}

func TestNotifyRevisionResetsVerdicts(t *testing.T) {
	r := newRegistry(registryConfig())
	registerAlert(t, r, "a1", "adv", 1)
	registerAlert(t, r, "a2", "adv", 1)
	submitEvidence(t, r, "a1", "e1", impl.ClassReachability, "o1", 30)
	submitEvidence(t, r, "a1", "e2", impl.ClassVendorFix, "o2", 30)
	submitEvidence(t, r, "a2", "e3", impl.ClassReachability, "o3", 30)
	affected, err := r.NotifyRevision("adv", 2)
	if err != nil {
		t.Fatalf("NotifyRevision failed: %v", err)
	}
	if len(affected) != 2 || affected[0] != "a1" || affected[1] != "a2" {
		t.Fatalf("affected alerts = %v, want [a1 a2]", affected)
	}
	for _, alertID := range []string{"a1", "a2"} {
		verdict := requireVerdict(t, r, alertID)
		if verdict.State != impl.AlertPending || verdict.Revision != 2 || verdict.EffectiveCount != 0 {
			t.Fatalf("%s verdict after revision = %+v, want pending revision 2", alertID, verdict)
		}
		alert, ok := r.AlertOf(alertID)
		if !ok || alert.Revision != 2 {
			t.Fatalf("%s alert after revision = %+v, %v", alertID, alert, ok)
		}
	}
	evidence, err := r.EvidenceOf("a1")
	if err != nil {
		t.Fatalf("EvidenceOf failed: %v", err)
	}
	if len(evidence) != 2 {
		t.Fatalf("retained evidence = %d, want 2", len(evidence))
	}
	for _, item := range evidence {
		if item.State != impl.EvidenceHistorical {
			t.Fatalf("evidence %q state = %q, want historical", item.ID, item.State)
		}
	}
	submitEvidence(t, r, "a1", "e4", impl.ClassReachability, "o4", 30)
	if verdict := requireVerdict(t, r, "a1"); verdict.State != impl.AlertHold || verdict.Revision != 2 {
		t.Fatalf("verdict after new evidence = %+v, want hold at revision 2", verdict)
	}
}

func TestNotifyRevisionValidation(t *testing.T) {
	r := newRegistry(registryConfig())
	if _, err := r.NotifyRevision("unknown-adv", 2); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("unknown advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	registerAlert(t, r, "a1", "adv", 2)
	if _, err := r.NotifyRevision("adv", 2); !errors.Is(err, impl.ErrRevisionOrder) {
		t.Fatalf("equal revision error = %v, want ErrRevisionOrder", err)
	}
	if _, err := r.NotifyRevision("adv", 1); !errors.Is(err, impl.ErrRevisionOrder) {
		t.Fatalf("lower revision error = %v, want ErrRevisionOrder", err)
	}
	if _, err := r.NotifyRevision("adv", 3); err != nil {
		t.Fatalf("NotifyRevision(adv, 3) failed: %v", err)
	}
}

func TestEvidenceOrderingAndClasses(t *testing.T) {
	r := newRegistry(registryConfig())
	registerAlert(t, r, "a1", "adv", 1)
	submitEvidence(t, r, "a1", "e-c", impl.ClassReachability, "o1", 10)
	submitEvidence(t, r, "a1", "e-a", impl.ClassReachability, "o2", 10)
	submitEvidence(t, r, "a1", "e-b", impl.ClassVendorFix, "o3", 10)
	evidence, err := r.EvidenceOf("a1")
	if err != nil {
		t.Fatalf("EvidenceOf failed: %v", err)
	}
	if len(evidence) != 3 {
		t.Fatalf("evidence count = %d, want 3", len(evidence))
	}
	if evidence[0].ID != "e-a" || evidence[1].ID != "e-b" || evidence[2].ID != "e-c" {
		t.Fatalf("evidence order = %v, want e-a e-b e-c", []string{evidence[0].ID, evidence[1].ID, evidence[2].ID})
	}
	classes, err := r.EffectiveClasses("a1")
	if err != nil {
		t.Fatalf("EffectiveClasses failed: %v", err)
	}
	if len(classes) != 2 || classes[0] != impl.ClassReachability || classes[1] != impl.ClassVendorFix {
		t.Fatalf("classes = %v, want [reachability vendor_fix]", classes)
	}
}

func TestVerdictUnknownAlert(t *testing.T) {
	r := newRegistry(registryConfig())
	if _, err := r.Verdict("missing"); !errors.Is(err, impl.ErrAlertNotFound) {
		t.Fatalf("unknown verdict error = %v, want ErrAlertNotFound", err)
	}
	if _, err := r.EvidenceOf("missing"); !errors.Is(err, impl.ErrAlertNotFound) {
		t.Fatalf("unknown evidence query error = %v, want ErrAlertNotFound", err)
	}
	if _, err := r.EffectiveClasses("missing"); !errors.Is(err, impl.ErrAlertNotFound) {
		t.Fatalf("unknown classes query error = %v, want ErrAlertNotFound", err)
	}
	if alert, ok := r.AlertOf("missing"); ok {
		t.Fatalf("unknown alert returned %+v", alert)
	}
}

func TestConcurrentEvidenceSubmissions(t *testing.T) {
	r := newRegistry(impl.RegistryConfig{MaxAlerts: 2, MaxEvidencePerAlert: 20, MaxTTLSteps: 40})
	registerAlert(t, r, "a1", "adv", 1)
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			class := impl.ClassReachability
			if idx%2 == 1 {
				class = impl.ClassVendorFix
			}
			_, err := r.SubmitEvidence("a1", "e-"+string(rune('a'+idx)), class, "origin-"+string(rune('a'+idx)), 30)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent SubmitEvidence failed: %v", err)
		}
	}
	verdict := requireVerdict(t, r, "a1")
	if verdict.State != impl.AlertConfirmed || verdict.EffectiveCount != workers {
		t.Fatalf("verdict after concurrent submissions = %+v, want confirmed with %d evidence", verdict, workers)
	}
	evidence, err := r.EvidenceOf("a1")
	if err != nil {
		t.Fatalf("EvidenceOf failed: %v", err)
	}
	if len(evidence) != workers {
		t.Fatalf("evidence count = %d, want %d", len(evidence), workers)
	}
}

func TestSnapshotRestoreKeepsVerdicts(t *testing.T) {
	r := newRegistry(registryConfig())
	if err := r.SetStep(4); err != nil {
		t.Fatalf("SetStep failed: %v", err)
	}
	registerAlert(t, r, "a1", "adv", 1)
	registerAlert(t, r, "a2", "adv", 1)
	submitEvidence(t, r, "a1", "e1", impl.ClassReachability, "o1", 20)
	submitEvidence(t, r, "a1", "e2", impl.ClassVendorFix, "o2", 20)
	submitEvidence(t, r, "a2", "e3", impl.ClassReachability, "o3", 20)
	before := requireVerdict(t, r, "a1")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRegistry(registryConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := requireVerdict(t, restored, "a1")
	if after.State != before.State || after.EvidenceVersion != before.EvidenceVersion || after.EffectiveCount != before.EffectiveCount {
		t.Fatalf("restored verdict = %+v, want %+v", after, before)
	}
	if verdict := requireVerdict(t, restored, "a2"); verdict.State != impl.AlertHold {
		t.Fatalf("restored a2 = %+v, want hold", verdict)
	}
	if _, err := restored.SubmitEvidence("a1", "e4", impl.ClassVendorFix, "o4", 20); err != nil {
		t.Fatalf("submit after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if verdict := requireVerdict(t, restored, "a1"); verdict.State != impl.AlertConfirmed {
		t.Fatalf("verdict after bad restore = %+v, want confirmed", verdict)
	}
}

func TestAuditTrailRecordsChanges(t *testing.T) {
	r := newRegistry(registryConfig())
	registerAlert(t, r, "a1", "adv", 1)
	submitEvidence(t, r, "a1", "e1", impl.ClassReachability, "o1", 10)
	submitEvidence(t, r, "a1", "e2", impl.ClassVendorFix, "o2", 10)
	if _, err := r.WithdrawEvidence("a1", "e2"); err != nil {
		t.Fatalf("WithdrawEvidence failed: %v", err)
	}
	events := r.Audit()
	if len(events) == 0 {
		t.Fatalf("audit trail is empty")
	}
	last := -1
	for _, event := range events {
		if event.Seq <= last {
			t.Fatalf("audit seq not increasing: %+v", events)
		}
		last = event.Seq
		if event.Action == "" {
			t.Fatalf("audit event with empty action: %+v", event)
		}
	}
}
