package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-vuln-06"
)

var deadlineNow = time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

func newDeadlineArbiter() *impl.PatchDeadlineArbiter {
	return impl.NewPatchDeadlineArbiter(impl.DeadlineConfig{
		MaxFindings:      8,
		MaxExceptionDays: 14,
		MaxPolicyEntries: 16,
	})
}

func withDefaultPolicy(t *testing.T, a *impl.PatchDeadlineArbiter) {
	t.Helper()
	err := a.SetPolicy(impl.Policy{Version: "v1", Days: map[string]map[string]int{
		"critical": {"internet": 3, "internal": 7},
		"high":     {"internet": 14, "internal": 30},
		"medium":   {"internal": 45},
	}})
	if err != nil {
		t.Fatalf("SetPolicy(v1) failed: %v", err)
	}
}

func addFinding(t *testing.T, a *impl.PatchDeadlineArbiter, id, severity, exposure, digest string) impl.Finding {
	t.Helper()
	finding, err := a.Register(id, severity, exposure, digest)
	if err != nil {
		t.Fatalf("Register(%q, %q, %q) failed: %v", id, severity, exposure, err)
	}
	return finding
}

func requireFinding(t *testing.T, a *impl.PatchDeadlineArbiter, id string) impl.Finding {
	t.Helper()
	finding, ok := a.FindingOf(id)
	if !ok {
		t.Fatalf("FindingOf(%q) not found", id)
	}
	return finding
}

func TestRegisterValidation(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	cfg := a.Config()
	if cfg.MaxFindings != 8 || cfg.MaxExceptionDays != 14 || cfg.MaxPolicyEntries != 16 {
		t.Fatalf("Config() = %+v, want the constructed limits", cfg)
	}
	if _, err := a.Register("f1", "critical", "internet", "sha-256:a"); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("register without policy error = %v, want ErrInvalidPolicy", err)
	}
	withDefaultPolicy(t, a)
	if _, err := a.Register("  ", "critical", "internet", "sha-256:a"); !errors.Is(err, impl.ErrInvalidFinding) {
		t.Fatalf("blank identifier error = %v, want ErrInvalidFinding", err)
	}
	if _, err := a.Register("f1", "", "internet", "sha-256:a"); !errors.Is(err, impl.ErrInvalidFinding) {
		t.Fatalf("blank severity error = %v, want ErrInvalidFinding", err)
	}
	if _, err := a.Register("f1", "critical", "", "sha-256:a"); !errors.Is(err, impl.ErrInvalidFinding) {
		t.Fatalf("blank exposure error = %v, want ErrInvalidFinding", err)
	}
	if _, err := a.Register("f1", "critical", "internet", " "); !errors.Is(err, impl.ErrInvalidFinding) {
		t.Fatalf("blank digest error = %v, want ErrInvalidFinding", err)
	}
	if _, err := a.Register("f1", "urgent", "internet", "sha-256:a"); !errors.Is(err, impl.ErrInvalidFinding) {
		t.Fatalf("unknown severity error = %v, want ErrInvalidFinding", err)
	}
	if _, err := a.Register("f1", "critical", "unknown", "sha-256:a"); !errors.Is(err, impl.ErrInvalidFinding) {
		t.Fatalf("unknown exposure error = %v, want ErrInvalidFinding", err)
	}
	finding := addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	if finding.State != impl.FindingPending || finding.PolicyVersion != "v1" {
		t.Fatalf("registered finding = %+v, want pending on v1", finding)
	}
	if _, err := a.Register("f1", "critical", "internet", "sha-256:a"); !errors.Is(err, impl.ErrFindingExists) {
		t.Fatalf("duplicate finding error = %v, want ErrFindingExists", err)
	}
	limited := impl.NewPatchDeadlineArbiter(impl.DeadlineConfig{MaxFindings: 1, MaxExceptionDays: 14, MaxPolicyEntries: 16})
	limited.SetNow(deadlineNow)
	withDefaultPolicy(t, limited)
	addFinding(t, limited, "g1", "critical", "internet", "sha-256:g")
	if _, err := limited.Register("g2", "critical", "internet", "sha-256:h"); !errors.Is(err, impl.ErrFindingLimit) {
		t.Fatalf("finding over limit error = %v, want ErrFindingLimit", err)
	}
}

func TestRegisterDerivesDeadlineFromPolicy(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	finding := addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	want := deadlineNow.Add(3 * 24 * time.Hour)
	if !finding.Deadline.Equal(want) {
		t.Fatalf("derived deadline = %v, want %v", finding.Deadline, want)
	}
	deadline, ok := a.DeadlineOf("f1")
	if !ok || !deadline.At.Equal(want) || deadline.PolicyVersion != "v1" ||
		deadline.Severity != "critical" || deadline.Exposure != "internet" {
		t.Fatalf("DeadlineOf(f1) = %+v, %v; want v1 critical/internet at %v", deadline, ok, want)
	}
	slow := addFinding(t, a, "f2", "high", "internal", "sha-256:b")
	if want := deadlineNow.Add(30 * 24 * time.Hour); !slow.Deadline.Equal(want) {
		t.Fatalf("second deadline = %v, want %v", slow.Deadline, want)
	}
}

func TestPolicyValidationAndVersionIsolation(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	if err := a.SetPolicy(impl.Policy{Version: " "}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("blank version error = %v, want ErrInvalidPolicy", err)
	}
	if err := a.SetPolicy(impl.Policy{Version: "v0", Days: map[string]map[string]int{
		"critical": {"internet": 0},
	}}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("non-positive days error = %v, want ErrInvalidPolicy", err)
	}
	if err := a.SetPolicy(impl.Policy{Version: "v0", Days: map[string]map[string]int{
		"  ": {"internet": 3},
	}}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("blank severity key error = %v, want ErrInvalidPolicy", err)
	}
	withDefaultPolicy(t, a)
	addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	next := impl.Policy{Version: "v2", Days: map[string]map[string]int{
		"critical": {"internet": 10},
		"high":     {"internal": 30},
	}}
	if err := a.SetPolicy(next); err != nil {
		t.Fatalf("SetPolicy(v2) failed: %v", err)
	}
	if err := a.SetPolicy(next); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("reused policy version error = %v, want ErrInvalidPolicy", err)
	}
	deadline, ok := a.DeadlineOf("f1")
	if !ok || deadline.PolicyVersion != "v1" || !deadline.At.Equal(deadlineNow.Add(3*24*time.Hour)) {
		t.Fatalf("issued deadline after policy change = %+v, %v; want v1 and unchanged", deadline, ok)
	}
	fresh := addFinding(t, a, "f2", "critical", "internet", "sha-256:b")
	if !fresh.Deadline.Equal(deadlineNow.Add(10*24*time.Hour)) || fresh.PolicyVersion != "v2" {
		t.Fatalf("new finding = %+v, want v2 deadline at ten days", fresh)
	}
}

func TestSweepMarksOverdueOnce(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	a.SetNow(deadlineNow.Add(3 * 24 * time.Hour))
	if got := a.Sweep(); len(got) != 0 {
		t.Fatalf("sweep at the exact deadline = %v, want none", got)
	}
	if finding := requireFinding(t, a, "f1"); finding.State != impl.FindingPending {
		t.Fatalf("state at the exact deadline = %q, want pending", finding.State)
	}
	a.SetNow(deadlineNow.Add(3*24*time.Hour + time.Second))
	got := a.Sweep()
	if len(got) != 1 || got[0] != "f1" {
		t.Fatalf("sweep after the deadline = %v, want f1", got)
	}
	if finding := requireFinding(t, a, "f1"); finding.State != impl.FindingOverdue {
		t.Fatalf("state after the deadline = %q, want overdue", finding.State)
	}
	if again := a.Sweep(); len(again) != 0 {
		t.Fatalf("second sweep = %v, want none", again)
	}
	trail := a.AuditTrail("f1")
	if len(trail) < 2 || trail[len(trail)-1].Kind != impl.EventOverdue {
		t.Fatalf("audit trail = %+v, want a trailing overdue event", trail)
	}
	for i := 1; i < len(trail); i++ {
		if trail[i].Seq <= trail[i-1].Seq {
			t.Fatalf("audit sequence not increasing at %d: %+v", i, trail)
		}
	}
}

func TestOverdueListSorted(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	addFinding(t, a, "f3", "high", "internet", "sha-256:c")
	addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	addFinding(t, a, "f2", "critical", "internet", "sha-256:b")
	a.SetNow(deadlineNow.Add(20 * 24 * time.Hour))
	if got := a.Sweep(); len(got) != 3 || got[0] != "f1" || got[1] != "f2" || got[2] != "f3" {
		t.Fatalf("sweep result = %v, want f1 f2 f3", got)
	}
	if got := a.OverdueList(); len(got) != 3 || got[0] != "f1" || got[1] != "f2" || got[2] != "f3" {
		t.Fatalf("OverdueList() = %v, want f1 f2 f3", got)
	}
}

func TestPendingAtExactDeadlineStaysPending(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	addFinding(t, a, "f1", "medium", "internal", "sha-256:a")
	a.SetNow(deadlineNow.Add(45 * 24 * time.Hour))
	if got := a.Sweep(); len(got) != 0 {
		t.Fatalf("sweep at the exact deadline = %v, want none", got)
	}
	if finding := requireFinding(t, a, "f1"); finding.State != impl.FindingPending {
		t.Fatalf("state = %q, want pending", finding.State)
	}
}

func TestGrantExceptionKeepsDeadline(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	a.SetNow(deadlineNow.Add(24 * time.Hour))
	until := deadlineNow.Add(5 * 24 * time.Hour)
	finding, err := a.GrantException("f1", until)
	if err != nil {
		t.Fatalf("GrantException failed: %v", err)
	}
	if finding.State != impl.FindingException || !finding.ExceptionUntil.Equal(until) {
		t.Fatalf("finding after exception = %+v, want exception until %v", finding, until)
	}
	if want := deadlineNow.Add(3 * 24 * time.Hour); !finding.Deadline.Equal(want) {
		t.Fatalf("deadline after exception = %v, want original %v", finding.Deadline, want)
	}
	trail := a.AuditTrail("f1")
	if len(trail) == 0 || trail[len(trail)-1].Kind != impl.EventException {
		t.Fatalf("audit trail = %+v, want a trailing exception event", trail)
	}
}

func TestExceptionRangeRejected(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	if _, err := a.GrantException("f1", deadlineNow); !errors.Is(err, impl.ErrExceptionRange) {
		t.Fatalf("exception at the current time error = %v, want ErrExceptionRange", err)
	}
	if _, err := a.GrantException("f1", deadlineNow.Add(15*24*time.Hour)); !errors.Is(err, impl.ErrExceptionRange) {
		t.Fatalf("exception beyond the limit error = %v, want ErrExceptionRange", err)
	}
	if _, err := a.GrantException("f1", deadlineNow.Add(-time.Hour)); !errors.Is(err, impl.ErrExceptionRange) {
		t.Fatalf("exception in the past error = %v, want ErrExceptionRange", err)
	}
	if finding := requireFinding(t, a, "f1"); finding.State != impl.FindingPending {
		t.Fatalf("state after rejected exceptions = %q, want pending", finding.State)
	}
	if _, err := a.GrantException("missing", deadlineNow.Add(24*time.Hour)); !errors.Is(err, impl.ErrFindingNotFound) {
		t.Fatalf("exception for unknown finding error = %v, want ErrFindingNotFound", err)
	}
}

func TestExceptionOnOverdueRejected(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	a.SetNow(deadlineNow.Add(4 * 24 * time.Hour))
	if got := a.Sweep(); len(got) != 1 {
		t.Fatalf("sweep = %v, want f1 overdue", got)
	}
	if _, err := a.GrantException("f1", deadlineNow.Add(5*24*time.Hour)); !errors.Is(err, impl.ErrNotEligible) {
		t.Fatalf("exception on overdue error = %v, want ErrNotEligible", err)
	}
	if finding := requireFinding(t, a, "f1"); finding.State != impl.FindingOverdue {
		t.Fatalf("state = %q, want overdue", finding.State)
	}
}

func TestExceptionExpiryReturnsOverdue(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	a.SetNow(deadlineNow.Add(24 * time.Hour))
	until := deadlineNow.Add(3 * 24 * time.Hour)
	if _, err := a.GrantException("f1", until); err != nil {
		t.Fatalf("GrantException failed: %v", err)
	}
	a.SetNow(until.Add(-time.Second))
	if got := a.Sweep(); len(got) != 0 {
		t.Fatalf("sweep before exception expiry = %v, want none", got)
	}
	a.SetNow(until)
	got := a.Sweep()
	if len(got) != 1 || got[0] != "f1" {
		t.Fatalf("sweep at exception expiry = %v, want f1", got)
	}
	finding := requireFinding(t, a, "f1")
	if finding.State != impl.FindingOverdue || !finding.ExceptionUntil.IsZero() {
		t.Fatalf("finding after exception expiry = %+v, want overdue without exception", finding)
	}
	if want := deadlineNow.Add(3 * 24 * time.Hour); !finding.Deadline.Equal(want) {
		t.Fatalf("deadline after expiry = %v, want original %v", finding.Deadline, want)
	}
}

func TestSubmitEvidenceVerifiesOnce(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	finding, err := a.SubmitEvidence("f1", "sha-256:a")
	if err != nil {
		t.Fatalf("SubmitEvidence failed: %v", err)
	}
	if finding.State != impl.FindingVerified || !finding.VerifiedAt.Equal(deadlineNow) {
		t.Fatalf("finding after evidence = %+v, want verified at %v", finding, deadlineNow)
	}
	a.SetNow(deadlineNow.Add(2 * time.Hour))
	again, err := a.SubmitEvidence("f1", "sha-256:a")
	if err != nil {
		t.Fatalf("repeated SubmitEvidence failed: %v", err)
	}
	if again.State != impl.FindingVerified || !again.VerifiedAt.Equal(deadlineNow) {
		t.Fatalf("finding after repeated evidence = %+v, want the first verification time", again)
	}
}

func TestEvidenceMismatchAndBlank(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	if _, err := a.SubmitEvidence("f1", "sha-256:other"); !errors.Is(err, impl.ErrEvidenceMismatch) {
		t.Fatalf("mismatched evidence error = %v, want ErrEvidenceMismatch", err)
	}
	if finding := requireFinding(t, a, "f1"); finding.State != impl.FindingPending {
		t.Fatalf("state after mismatch = %q, want pending", finding.State)
	}
	if _, err := a.SubmitEvidence("f1", "  "); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("blank evidence error = %v, want ErrInvalidEvidence", err)
	}
	if _, err := a.SubmitEvidence("missing", "sha-256:a"); !errors.Is(err, impl.ErrFindingNotFound) {
		t.Fatalf("evidence for unknown finding error = %v, want ErrFindingNotFound", err)
	}
}

func TestReassessKeepsIssuedDeadline(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	next := impl.Policy{Version: "v2", Days: map[string]map[string]int{
		"critical": {"internet": 10},
		"high":     {"internal": 30},
	}}
	if err := a.SetPolicy(next); err != nil {
		t.Fatalf("SetPolicy(v2) failed: %v", err)
	}
	deadline, err := a.Reassess("f1", "high", "internal")
	if err != nil {
		t.Fatalf("Reassess failed: %v", err)
	}
	if deadline.PolicyVersion != "v1" || !deadline.At.Equal(deadlineNow.Add(3*24*time.Hour)) {
		t.Fatalf("Reassess deadline = %+v, want the issued v1 deadline", deadline)
	}
	finding := requireFinding(t, a, "f1")
	if finding.Severity != "high" || finding.Exposure != "internal" {
		t.Fatalf("finding after reassessment = %+v, want high/internal", finding)
	}
	if want := deadlineNow.Add(3 * 24 * time.Hour); !finding.Deadline.Equal(want) {
		t.Fatalf("stored deadline after reassessment = %v, want %v", finding.Deadline, want)
	}
	fresh := addFinding(t, a, "f2", "high", "internal", "sha-256:b")
	if want := deadlineNow.Add(30 * 24 * time.Hour); !fresh.Deadline.Equal(want) {
		t.Fatalf("new finding deadline = %v, want %v", fresh.Deadline, want)
	}
}

func TestVerifiedIsTerminal(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	if _, err := a.SubmitEvidence("f1", "sha-256:a"); err != nil {
		t.Fatalf("SubmitEvidence failed: %v", err)
	}
	if _, err := a.GrantException("f1", deadlineNow.Add(24*time.Hour)); !errors.Is(err, impl.ErrNotEligible) {
		t.Fatalf("exception on verified error = %v, want ErrNotEligible", err)
	}
	if _, err := a.Reassess("f1", "high", "internet"); !errors.Is(err, impl.ErrNotEligible) {
		t.Fatalf("reassessment of verified error = %v, want ErrNotEligible", err)
	}
	if _, err := a.SubmitEvidence("f1", "sha-256:other"); !errors.Is(err, impl.ErrEvidenceMismatch) {
		t.Fatalf("other evidence on verified error = %v, want ErrEvidenceMismatch", err)
	}
	finding := requireFinding(t, a, "f1")
	if finding.State != impl.FindingVerified || !finding.VerifiedAt.Equal(deadlineNow) {
		t.Fatalf("verified finding after rejected transitions = %+v, want unchanged", finding)
	}
	if got := a.OverdueList(); len(got) != 0 {
		t.Fatalf("OverdueList() = %v, want none", got)
	}
}

func TestSnapshotRestoreKeepsDeadlines(t *testing.T) {
	a := newDeadlineArbiter()
	a.SetNow(deadlineNow)
	withDefaultPolicy(t, a)
	addFinding(t, a, "f1", "critical", "internet", "sha-256:a")
	if _, err := a.SubmitEvidence("f1", "sha-256:a"); err != nil {
		t.Fatalf("SubmitEvidence failed: %v", err)
	}
	addFinding(t, a, "f2", "high", "internal", "sha-256:b")
	addFinding(t, a, "f3", "critical", "internet", "sha-256:c")
	a.SetNow(deadlineNow.Add(24 * time.Hour))
	if _, err := a.GrantException("f2", deadlineNow.Add(10*24*time.Hour)); err != nil {
		t.Fatalf("GrantException failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot() = %d bytes, %v; want data", len(data), err)
	}
	restored := newDeadlineArbiter()
	restored.SetNow(deadlineNow.Add(4 * 24 * time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if finding := requireFinding(t, restored, "f1"); finding.State != impl.FindingVerified {
		t.Fatalf("restored f1 = %+v, want verified", finding)
	}
	if finding := requireFinding(t, restored, "f2"); finding.State != impl.FindingException {
		t.Fatalf("restored f2 = %+v, want exception", finding)
	}
	if got := restored.Sweep(); len(got) != 1 || got[0] != "f3" {
		t.Fatalf("restored sweep = %v, want f3 only", got)
	}
	if err := restored.Restore([]byte("broken-payload")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if finding := requireFinding(t, restored, "f3"); finding.State != impl.FindingOverdue {
		t.Fatalf("state after corrupt restore = %q, want overdue", finding.State)
	}
}
