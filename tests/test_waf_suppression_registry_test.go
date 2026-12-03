package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-vuln-08"
)

var wafBase = time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)

func newWafRegistry() *impl.WafSuppressionRegistry {
	r := impl.NewWafSuppressionRegistry(impl.SuppressionConfig{MaxPerTenant: 4, MaxTTLHours: 72})
	r.SetNow(wafBase)
	return r
}

func wafFP(rule, param, path string) impl.SuppressionFingerprint {
	return impl.SuppressionFingerprint{RuleID: rule, ParamName: param, PathTemplate: path}
}

func mustRegister(t *testing.T, r *impl.WafSuppressionRegistry, tenant string, fp impl.SuppressionFingerprint, ttl int) impl.SuppressionEntry {
	t.Helper()
	entry, err := r.RegisterSuppression(tenant, fp, ttl)
	if err != nil {
		t.Fatalf("RegisterSuppression(%q, %+v, %d) failed: %v", tenant, fp, ttl, err)
	}
	return entry
}

func mustVerdict(t *testing.T, r *impl.WafSuppressionRegistry, hit impl.HitObservation) impl.HitVerdict {
	t.Helper()
	verdict, err := r.EvaluateHit(hit)
	if err != nil {
		t.Fatalf("EvaluateHit(%+v) failed: %v", hit, err)
	}
	return verdict
}

func TestRegisterSuppressionNormalizesFingerprint(t *testing.T) {
	r := newWafRegistry()
	if _, err := r.RegisterSuppression("  ", wafFP("942100", "q", "/a"), 1); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenant", err)
	}
	if _, err := r.RegisterSuppression("t-1", wafFP(" ", "q", "/a"), 1); !errors.Is(err, impl.ErrInvalidFingerprint) {
		t.Fatalf("blank rule error = %v, want ErrInvalidFingerprint", err)
	}
	if _, err := r.RegisterSuppression("t-1", wafFP("942100", "q", "/a"), 0); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("zero ttl error = %v, want ErrInvalidTTL", err)
	}
	if _, err := r.RegisterSuppression("t-1", wafFP("942100", "q", "/a"), 100); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("oversized ttl error = %v, want ErrInvalidTTL", err)
	}
	entry := mustRegister(t, r, "t-1", wafFP(" 942100 ", "  User_ID[]  ", "/api/users/123/avatar/"), 24)
	if entry.State != impl.SuppressionActive || entry.Revision != 0 {
		t.Fatalf("new suppression = %+v, want active at revision 0", entry)
	}
	want := wafFP("942100", "user_id", "/api/users/{id}/avatar")
	if entry.Fingerprint != want {
		t.Fatalf("normalized fingerprint = %+v, want %+v", entry.Fingerprint, want)
	}
	if !entry.ExpiresAt.Equal(wafBase.Add(24 * time.Hour)) {
		t.Fatalf("expires at = %v, want %v", entry.ExpiresAt, wafBase.Add(24*time.Hour))
	}
}

func TestRegisterSuppressionIsIdempotentPerFingerprint(t *testing.T) {
	r := newWafRegistry()
	first := mustRegister(t, r, "t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar"), 24)
	second := mustRegister(t, r, "t-1", wafFP("942100", "USER_ID", "/api/users/9/avatar"), 48)
	if second.Fingerprint != first.Fingerprint {
		t.Fatalf("duplicate registration fingerprint = %+v, want %+v", second.Fingerprint, first.Fingerprint)
	}
	if !second.ExpiresAt.Equal(first.ExpiresAt) {
		t.Fatalf("duplicate registration moved expiry to %v, want %v", second.ExpiresAt, first.ExpiresAt)
	}
	usage, err := r.QuotaUsage("t-1")
	if err != nil {
		t.Fatalf("QuotaUsage failed: %v", err)
	}
	if usage.Used != 1 || usage.Limit != 4 {
		t.Fatalf("quota = %+v, want used 1 of limit 4", usage)
	}
	if entries := r.Entries("t-1"); len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
}

func TestSuppressionQuotaPerTenant(t *testing.T) {
	r := newWafRegistry()
	for i := 0; i < 4; i++ {
		mustRegister(t, r, "t-1", wafFP("942100", fmt.Sprintf("p-%d", i), "/api/x"), 24)
	}
	if _, err := r.RegisterSuppression("t-1", wafFP("942101", "p-z", "/api/x"), 24); !errors.Is(err, impl.ErrSuppressionQuota) {
		t.Fatalf("over quota error = %v, want ErrSuppressionQuota", err)
	}
	mustRegister(t, r, "t-2", wafFP("942100", "p-a", "/api/x"), 24)
	usage, err := r.QuotaUsage("t-2")
	if err != nil {
		t.Fatalf("QuotaUsage(t-2) failed: %v", err)
	}
	if usage.Used != 1 {
		t.Fatalf("tenant t-2 quota used = %d, want 1", usage.Used)
	}
}

func TestEvaluateHitSuppressesExactFingerprint(t *testing.T) {
	r := newWafRegistry()
	mustRegister(t, r, "t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar"), 24)
	verdict := mustVerdict(t, r, impl.HitObservation{Tenant: "t-1", RuleID: "942100", ParamName: "user_id", Path: "/api/users/123/avatar"})
	if !verdict.Suppressed || verdict.Reason != impl.ReasonSuppressed {
		t.Fatalf("verdict = %+v, want suppressed", verdict)
	}
	if verdict.Revision != 0 {
		t.Fatalf("verdict revision = %d, want 0", verdict.Revision)
	}
}

func TestEvaluateHitDifferentRuleIsBlocked(t *testing.T) {
	r := newWafRegistry()
	mustRegister(t, r, "t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar"), 24)
	verdict := mustVerdict(t, r, impl.HitObservation{Tenant: "t-1", RuleID: "942101", ParamName: "user_id", Path: "/api/users/123/avatar"})
	if verdict.Suppressed || verdict.Reason != impl.ReasonBlocked {
		t.Fatalf("verdict = %+v, want blocked", verdict)
	}
	missing := mustVerdict(t, r, impl.HitObservation{Tenant: "t-1", RuleID: "942100", ParamName: "account", Path: "/api/users/123/avatar"})
	if missing.Suppressed {
		t.Fatalf("unregistered parameter verdict = %+v, want blocked", missing)
	}
}

func TestAdvanceRevisionMovesSuppressionsToPending(t *testing.T) {
	r := newWafRegistry()
	mustRegister(t, r, "t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar"), 24)
	mustRegister(t, r, "t-1", wafFP("942100", "order_id", "/api/orders/{id}/state"), 24)
	result, err := r.AdvanceRevision("t-1", 1)
	if err != nil {
		t.Fatalf("AdvanceRevision failed: %v", err)
	}
	if result.MovedToPending != 2 || result.Revision != 1 {
		t.Fatalf("advance result = %+v, want 2 moved at revision 1", result)
	}
	verdict := mustVerdict(t, r, impl.HitObservation{Tenant: "t-1", RuleID: "942100", ParamName: "user_id", Path: "/api/users/123/avatar"})
	if verdict.Suppressed || verdict.Reason != impl.ReasonPending {
		t.Fatalf("pending verdict = %+v, want pending_confirmation", verdict)
	}
	entry, ok := r.EntryOf("t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar"))
	if !ok || entry.State != impl.SuppressionPending || entry.Revision != 0 {
		t.Fatalf("pending entry = %+v, %v; want pending at revision 0", entry, ok)
	}
}

func TestAdvanceRevisionRequiresGreaterRevision(t *testing.T) {
	r := newWafRegistry()
	if _, err := r.AdvanceRevision("t-1", 2); err != nil {
		t.Fatalf("AdvanceRevision(2) failed: %v", err)
	}
	if _, err := r.AdvanceRevision("t-1", 2); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("equal revision error = %v, want ErrRevisionStale", err)
	}
	if _, err := r.AdvanceRevision("t-1", 1); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("lower revision error = %v, want ErrRevisionStale", err)
	}
	revision, ok := r.RevisionOf("t-1")
	if !ok || revision != 2 {
		t.Fatalf("RevisionOf = %d, %v; want 2, true", revision, ok)
	}
}

func TestConfirmPendingRestoresSuppression(t *testing.T) {
	r := newWafRegistry()
	mustRegister(t, r, "t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar"), 24)
	if _, err := r.AdvanceRevision("t-1", 3); err != nil {
		t.Fatalf("AdvanceRevision failed: %v", err)
	}
	entry, err := r.ConfirmPending("t-1", wafFP("942100", " USER_ID ", "/api/users/7/avatar"))
	if err != nil {
		t.Fatalf("ConfirmPending failed: %v", err)
	}
	if entry.State != impl.SuppressionActive || entry.Revision != 3 {
		t.Fatalf("confirmed entry = %+v, want active at revision 3", entry)
	}
	verdict := mustVerdict(t, r, impl.HitObservation{Tenant: "t-1", RuleID: "942100", ParamName: "user_id", Path: "/api/users/123/avatar"})
	if !verdict.Suppressed || verdict.Revision != 3 {
		t.Fatalf("confirmed verdict = %+v, want suppressed at revision 3", verdict)
	}
}

func TestConfirmPendingRejectsWrongState(t *testing.T) {
	r := newWafRegistry()
	mustRegister(t, r, "t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar"), 24)
	if _, err := r.ConfirmPending("t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar")); !errors.Is(err, impl.ErrSuppressionState) {
		t.Fatalf("confirm active error = %v, want ErrSuppressionState", err)
	}
	if _, err := r.ConfirmPending("t-1", wafFP("999999", "user_id", "/api/users/{id}/avatar")); !errors.Is(err, impl.ErrSuppressionNotFound) {
		t.Fatalf("confirm unknown error = %v, want ErrSuppressionNotFound", err)
	}
}

func TestSweepExpiredReleasesQuota(t *testing.T) {
	r := newWafRegistry()
	for i := 0; i < 4; i++ {
		mustRegister(t, r, "t-1", wafFP("942100", fmt.Sprintf("p-%d", i), "/api/x"), 1)
	}
	r.SetNow(wafBase.Add(2 * time.Hour))
	expired := r.SweepExpired()
	if len(expired) != 4 {
		t.Fatalf("swept entries = %d, want 4", len(expired))
	}
	for _, entry := range expired {
		if entry.State != impl.SuppressionExpired {
			t.Fatalf("swept entry = %+v, want expired", entry)
		}
	}
	usage, err := r.QuotaUsage("t-1")
	if err != nil {
		t.Fatalf("QuotaUsage failed: %v", err)
	}
	if usage.Used != 0 {
		t.Fatalf("quota used after sweep = %d, want 0", usage.Used)
	}
	verdict := mustVerdict(t, r, impl.HitObservation{Tenant: "t-1", RuleID: "942100", ParamName: "p-0", Path: "/api/x"})
	if verdict.Suppressed || verdict.Reason != impl.ReasonBlocked {
		t.Fatalf("expired verdict = %+v, want blocked", verdict)
	}
	if again := r.SweepExpired(); len(again) != 0 {
		t.Fatalf("second sweep returned %d entries, want 0", len(again))
	}
}

func TestExpiryNotExtendedByRepeatedRegistration(t *testing.T) {
	r := newWafRegistry()
	first := mustRegister(t, r, "t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar"), 2)
	r.SetNow(wafBase.Add(time.Hour))
	again := mustRegister(t, r, "t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar"), 12)
	if !again.ExpiresAt.Equal(first.ExpiresAt) {
		t.Fatalf("expiry after re-registration = %v, want %v", again.ExpiresAt, first.ExpiresAt)
	}
	r.SetNow(wafBase.Add(2 * time.Hour))
	verdict := mustVerdict(t, r, impl.HitObservation{Tenant: "t-1", RuleID: "942100", ParamName: "user_id", Path: "/api/users/123/avatar"})
	if verdict.Suppressed {
		t.Fatalf("verdict at absolute expiry = %+v, want blocked", verdict)
	}
}

func TestEntriesAndAuditTrailAreStable(t *testing.T) {
	r := newWafRegistry()
	mustRegister(t, r, "t-1", wafFP("942102", "b", "/api/b"), 24)
	mustRegister(t, r, "t-1", wafFP("942100", "z", "/api/z"), 24)
	mustRegister(t, r, "t-1", wafFP("942100", "a", "/api/a"), 24)
	entries := r.Entries("t-1")
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Fingerprint.RuleID+"/"+entry.Fingerprint.ParamName)
	}
	want := []string{"942100/a", "942100/z", "942102/b"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry order = %v, want %v", got, want)
		}
	}
	if _, err := r.AdvanceRevision("t-1", 1); err != nil {
		t.Fatalf("AdvanceRevision failed: %v", err)
	}
	events := r.AuditEvents()
	if len(events) != 6 {
		t.Fatalf("audit events = %d, want 6", len(events))
	}
	registered, pending := 0, 0
	for _, event := range events {
		switch event.Kind {
		case impl.AuditRegistered:
			registered++
		case impl.AuditPending:
			pending++
		}
		if event.Tenant != "t-1" {
			t.Fatalf("audit event tenant = %q, want t-1", event.Tenant)
		}
	}
	if registered != 3 || pending != 3 {
		t.Fatalf("audit kinds = %d registered, %d pending; want 3 and 3", registered, pending)
	}
}

func TestSnapshotRestorePreservesSuppressionState(t *testing.T) {
	r := newWafRegistry()
	mustRegister(t, r, "t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar"), 24)
	if _, err := r.AdvanceRevision("t-1", 2); err != nil {
		t.Fatalf("AdvanceRevision failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := impl.NewWafSuppressionRegistry(impl.SuppressionConfig{MaxPerTenant: 4, MaxTTLHours: 72})
	other.SetNow(wafBase.Add(time.Hour))
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	entry, ok := other.EntryOf("t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar"))
	if !ok || entry.State != impl.SuppressionPending {
		t.Fatalf("restored entry = %+v, %v; want pending", entry, ok)
	}
	revision, ok := other.RevisionOf("t-1")
	if !ok || revision != 2 {
		t.Fatalf("restored revision = %d, %v; want 2, true", revision, ok)
	}
	verdict := mustVerdict(t, other, impl.HitObservation{Tenant: "t-1", RuleID: "942100", ParamName: "user_id", Path: "/api/users/123/avatar"})
	if verdict.Reason != impl.ReasonPending {
		t.Fatalf("restored verdict = %+v, want pending_confirmation", verdict)
	}
	if err := other.Restore([]byte("{not json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := other.EntryOf("t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar")); !ok {
		t.Fatalf("entry lost after rejected restore")
	}
}

func TestConcurrentRegistrationKeepsSingleEntry(t *testing.T) {
	r := newWafRegistry()
	const workers = 8
	results := make([]impl.SuppressionEntry, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = r.RegisterSuppression("t-1", wafFP("942100", "user_id", "/api/users/{id}/avatar"), 24)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
	}
	for i := 1; i < workers; i++ {
		if !results[i].ExpiresAt.Equal(results[0].ExpiresAt) {
			t.Fatalf("worker %d expiry = %v, want %v", i, results[i].ExpiresAt, results[0].ExpiresAt)
		}
	}
	if entries := r.Entries("t-1"); len(entries) != 1 {
		t.Fatalf("entries after concurrent registration = %d, want 1", len(entries))
	}
	usage, err := r.QuotaUsage("t-1")
	if err != nil {
		t.Fatalf("QuotaUsage failed: %v", err)
	}
	if usage.Used != 1 {
		t.Fatalf("quota used = %d, want 1", usage.Used)
	}
}

func TestEvaluateHitRejectsInvalidObservation(t *testing.T) {
	r := newWafRegistry()
	cases := []impl.HitObservation{
		{Tenant: "  ", RuleID: "942100", ParamName: "p", Path: "/api/x"},
		{Tenant: "t-1", RuleID: "", ParamName: "p", Path: "/api/x"},
		{Tenant: "t-1", RuleID: "942100", ParamName: "p", Path: "   "},
	}
	for _, hit := range cases {
		if _, err := r.EvaluateHit(hit); !errors.Is(err, impl.ErrInvalidHit) {
			t.Fatalf("EvaluateHit(%+v) error = %v, want ErrInvalidHit", hit, err)
		}
	}
}
