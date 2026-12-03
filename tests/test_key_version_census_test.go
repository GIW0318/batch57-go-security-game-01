package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-01"
)

var censusConfig = impl.CensusConfig{MaxVersions: 8, MaxReferences: 32}

func newCensus(t *testing.T) *impl.KeyVersionCensus {
	t.Helper()
	return impl.NewKeyVersionCensus(censusConfig)
}

func mustVersion(t *testing.T, c *impl.KeyVersionCensus, versionID string) impl.KeyVersion {
	t.Helper()
	v, err := c.RegisterVersion(versionID)
	if err != nil {
		t.Fatalf("RegisterVersion(%q) failed: %v", versionID, err)
	}
	return v
}

func mustCiphertext(t *testing.T, c *impl.KeyVersionCensus, ciphertextID, versionID string) impl.CiphertextRef {
	t.Helper()
	ref, err := c.RegisterCiphertext(ciphertextID, versionID)
	if err != nil {
		t.Fatalf("RegisterCiphertext(%q, %q) failed: %v", ciphertextID, versionID, err)
	}
	return ref
}

func mustReport(t *testing.T, c *impl.KeyVersionCensus, versionID string) impl.CensusReport {
	t.Helper()
	report, err := c.Census(versionID)
	if err != nil {
		t.Fatalf("Census(%q) failed: %v", versionID, err)
	}
	return report
}

func TestRegisterVersionValidation(t *testing.T) {
	c := newCensus(t)
	if _, err := c.RegisterVersion("  "); !errors.Is(err, impl.ErrInvalidVersionID) {
		t.Fatalf("blank version error = %v, want ErrInvalidVersionID", err)
	}
	v := mustVersion(t, c, "v-a")
	if v.Phase != impl.PhaseActive || v.References != 0 || v.RetirementGeneration != 0 {
		t.Fatalf("version = %+v, want active without references", v)
	}
	if _, err := c.RegisterVersion("v-a"); !errors.Is(err, impl.ErrVersionExists) {
		t.Fatalf("duplicate version error = %v, want ErrVersionExists", err)
	}
	if got := c.Config(); got != censusConfig {
		t.Fatalf("Config() = %+v, want %+v", got, censusConfig)
	}
	limited := impl.NewKeyVersionCensus(impl.CensusConfig{MaxVersions: 2, MaxReferences: 4})
	mustVersion(t, limited, "l-a")
	mustVersion(t, limited, "l-b")
	if _, err := limited.RegisterVersion("l-c"); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("version limit error = %v, want ErrVersionLimit", err)
	}
}

func TestSetVersionPhaseTransitions(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-a")
	if _, err := c.SetVersionPhase("v-missing", impl.PhaseDecryptOnly); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("missing version error = %v, want ErrVersionNotFound", err)
	}
	sealed, err := c.SetVersionPhase("v-a", impl.PhaseDecryptOnly)
	if err != nil {
		t.Fatalf("SetVersionPhase failed: %v", err)
	}
	if sealed.Phase != impl.PhaseDecryptOnly {
		t.Fatalf("phase = %q, want decrypt_only", sealed.Phase)
	}
	if _, err := c.SetVersionPhase("v-a", impl.PhaseActive); !errors.Is(err, impl.ErrPhaseConflict) {
		t.Fatalf("reactivation error = %v, want ErrPhaseConflict", err)
	}
	if _, err := c.SetVersionPhase("v-a", impl.PhaseDecryptOnly); !errors.Is(err, impl.ErrPhaseConflict) {
		t.Fatalf("repeated phase error = %v, want ErrPhaseConflict", err)
	}
	mustVersion(t, c, "v-b")
	if _, err := c.SetVersionPhase("v-b", impl.PhaseRetired); !errors.Is(err, impl.ErrPhaseConflict) {
		t.Fatalf("direct retire error = %v, want ErrPhaseConflict", err)
	}
}

func TestRegisterCiphertextValidation(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-a")
	if _, err := c.RegisterCiphertext(" ", "v-a"); !errors.Is(err, impl.ErrInvalidCiphertext) {
		t.Fatalf("blank ciphertext error = %v, want ErrInvalidCiphertext", err)
	}
	if _, err := c.RegisterCiphertext("ct-1", "v-missing"); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("missing version error = %v, want ErrVersionNotFound", err)
	}
	mustVersion(t, c, "v-b")
	if _, err := c.SetVersionPhase("v-b", impl.PhaseDecryptOnly); err != nil {
		t.Fatalf("SetVersionPhase failed: %v", err)
	}
	if _, err := c.RegisterCiphertext("ct-1", "v-b"); !errors.Is(err, impl.ErrVersionSealed) {
		t.Fatalf("sealed version error = %v, want ErrVersionSealed", err)
	}
	ref := mustCiphertext(t, c, "ct-1", "v-a")
	if ref.VersionID != "v-a" || ref.RewrappedFrom != "" {
		t.Fatalf("reference = %+v, want ct-1 under v-a", ref)
	}
	if _, err := c.RegisterCiphertext("ct-1", "v-a"); !errors.Is(err, impl.ErrCiphertextExists) {
		t.Fatalf("duplicate ciphertext error = %v, want ErrCiphertextExists", err)
	}
	limited := impl.NewKeyVersionCensus(impl.CensusConfig{MaxVersions: 2, MaxReferences: 2})
	mustVersion(t, limited, "l-a")
	mustCiphertext(t, limited, "l-1", "l-a")
	mustCiphertext(t, limited, "l-2", "l-a")
	if _, err := limited.RegisterCiphertext("l-3", "l-a"); !errors.Is(err, impl.ErrReferenceLimit) {
		t.Fatalf("reference limit error = %v, want ErrReferenceLimit", err)
	}
}

func TestCensusCountsAndGeneration(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-a")
	if got := c.Generation(); got != 0 {
		t.Fatalf("initial generation = %d, want 0", got)
	}
	mustCiphertext(t, c, "ct-b", "v-a")
	mustCiphertext(t, c, "ct-a", "v-a")
	if got := c.Generation(); got != 2 {
		t.Fatalf("generation after two references = %d, want 2", got)
	}
	report := mustReport(t, c, "v-a")
	if report.Generation != 2 || report.References != 2 || report.PendingRewraps != 0 || report.RetireAllowed {
		t.Fatalf("report = %+v, want two references at generation 2", report)
	}
	if len(report.Ciphertexts) != 2 || report.Ciphertexts[0] != "ct-a" || report.Ciphertexts[1] != "ct-b" {
		t.Fatalf("ciphertexts = %v, want sorted [ct-a ct-b]", report.Ciphertexts)
	}
	if _, err := c.Census("v-missing"); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("missing census error = %v, want ErrVersionNotFound", err)
	}
}

func TestRewrapKeepsDualReferences(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-old")
	mustVersion(t, c, "v-new")
	mustCiphertext(t, c, "ct-1", "v-old")
	rec, err := c.Rewrap("ct-1", "v-new")
	if err != nil {
		t.Fatalf("Rewrap failed: %v", err)
	}
	if rec.State != impl.RewrapPending || rec.FromVersion != "v-old" || rec.ToVersion != "v-new" || rec.Generation != 2 {
		t.Fatalf("rewrap record = %+v, want pending v-old to v-new at generation 2", rec)
	}
	oldRefs := c.References("v-old")
	newRefs := c.References("v-new")
	if len(oldRefs) != 1 || oldRefs[0].CiphertextID != "ct-1" {
		t.Fatalf("old references = %+v, want ct-1 still referenced", oldRefs)
	}
	if len(newRefs) != 1 || newRefs[0].CiphertextID != "ct-1" || newRefs[0].RewrappedFrom != "v-old" {
		t.Fatalf("new references = %+v, want ct-1 rewrapped from v-old", newRefs)
	}
	if got := mustReport(t, c, "v-old").References; got != 1 {
		t.Fatalf("old census references = %d, want 1", got)
	}
	newReport := mustReport(t, c, "v-new")
	if newReport.References != 1 || newReport.PendingRewraps != 1 {
		t.Fatalf("new census = %+v, want one reference and one pending rewrap", newReport)
	}
	stored, ok := c.RewrapRecordOf("ct-1")
	if !ok || stored != rec {
		t.Fatalf("RewrapRecordOf = %+v, %v; want %+v", stored, ok, rec)
	}
}

func TestRewrapIdempotencyAndValidation(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-old")
	mustVersion(t, c, "v-new")
	mustVersion(t, c, "v-alt")
	mustVersion(t, c, "v-sealed")
	if _, err := c.SetVersionPhase("v-sealed", impl.PhaseDecryptOnly); err != nil {
		t.Fatalf("SetVersionPhase failed: %v", err)
	}
	mustCiphertext(t, c, "ct-1", "v-old")
	first, err := c.Rewrap("ct-1", "v-new")
	if err != nil {
		t.Fatalf("Rewrap failed: %v", err)
	}
	second, err := c.Rewrap("ct-1", "v-new")
	if err != nil {
		t.Fatalf("repeated Rewrap failed: %v", err)
	}
	if second != first {
		t.Fatalf("repeated rewrap = %+v, want unchanged %+v", second, first)
	}
	if got := c.Generation(); got != 2 {
		t.Fatalf("generation after repeated rewrap = %d, want 2", got)
	}
	if _, err := c.Rewrap("ct-1", "v-alt"); !errors.Is(err, impl.ErrRewrapExists) {
		t.Fatalf("second target error = %v, want ErrRewrapExists", err)
	}
	if _, err := c.Rewrap("ct-missing", "v-new"); !errors.Is(err, impl.ErrCiphertextNotFound) {
		t.Fatalf("missing ciphertext error = %v, want ErrCiphertextNotFound", err)
	}
	mustCiphertext(t, c, "ct-2", "v-old")
	if _, err := c.Rewrap("ct-2", "v-old"); !errors.Is(err, impl.ErrInvalidCiphertext) {
		t.Fatalf("same version rewrap error = %v, want ErrInvalidCiphertext", err)
	}
	if _, err := c.Rewrap("ct-2", "v-sealed"); !errors.Is(err, impl.ErrVersionSealed) {
		t.Fatalf("sealed target error = %v, want ErrVersionSealed", err)
	}
}

func TestConfirmRewrapDropsOldReference(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-old")
	mustVersion(t, c, "v-new")
	mustCiphertext(t, c, "ct-1", "v-old")
	if _, err := c.Rewrap("ct-1", "v-new"); err != nil {
		t.Fatalf("Rewrap failed: %v", err)
	}
	confirmed, err := c.ConfirmRewrap("ct-1")
	if err != nil {
		t.Fatalf("ConfirmRewrap failed: %v", err)
	}
	if confirmed.State != impl.RewrapConfirmed || confirmed.Generation != 3 {
		t.Fatalf("confirmed record = %+v, want confirmed at generation 3", confirmed)
	}
	if refs := c.References("v-old"); len(refs) != 0 {
		t.Fatalf("old references = %+v, want none", refs)
	}
	if refs := c.References("v-new"); len(refs) != 1 || refs[0].CiphertextID != "ct-1" {
		t.Fatalf("new references = %+v, want ct-1", refs)
	}
	if got := mustReport(t, c, "v-old").References; got != 0 {
		t.Fatalf("old census references = %d, want 0", got)
	}
	again, err := c.ConfirmRewrap("ct-1")
	if err != nil {
		t.Fatalf("repeated ConfirmRewrap failed: %v", err)
	}
	if again != confirmed || c.Generation() != 3 {
		t.Fatalf("repeated confirm = %+v at generation %d, want unchanged %+v at 3", again, c.Generation(), confirmed)
	}
}

func TestConfirmRewrapUnknownRecord(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-a")
	mustCiphertext(t, c, "ct-1", "v-a")
	if _, err := c.ConfirmRewrap("ct-1"); !errors.Is(err, impl.ErrRewrapNotFound) {
		t.Fatalf("confirm without rewrap error = %v, want ErrRewrapNotFound", err)
	}
	if _, err := c.ConfirmRewrap("ct-missing"); !errors.Is(err, impl.ErrRewrapNotFound) {
		t.Fatalf("confirm missing error = %v, want ErrRewrapNotFound", err)
	}
	if refs := c.References("v-a"); len(refs) != 1 {
		t.Fatalf("references after rejected confirm = %+v, want ct-1 intact", refs)
	}
}

func TestRequestRetirementBlockedByReferences(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-a")
	mustCiphertext(t, c, "ct-1", "v-a")
	if _, err := c.SetVersionPhase("v-a", impl.PhaseDecryptOnly); err != nil {
		t.Fatalf("SetVersionPhase failed: %v", err)
	}
	if _, err := c.RequestRetirement("v-a"); !errors.Is(err, impl.ErrRetirementBlocked) {
		t.Fatalf("retirement with references error = %v, want ErrRetirementBlocked", err)
	}
	version, ok := c.Version("v-a")
	if !ok || version.Phase != impl.PhaseDecryptOnly || version.References != 1 {
		t.Fatalf("version = %+v, %v; want decrypt_only with one reference", version, ok)
	}
	audit := c.Audit()
	if len(audit) != 1 || audit[0].Action != impl.AuditRetirementRequested || audit[0].Allowed || audit[0].VersionID != "v-a" {
		t.Fatalf("audit = %+v, want one rejected retirement request", audit)
	}
	if _, err := c.RequestRetirement("v-missing"); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("missing retirement error = %v, want ErrVersionNotFound", err)
	}
	if _, err := c.RequestRetirement("v-a"); !errors.Is(err, impl.ErrRetirementBlocked) {
		t.Fatalf("repeated blocked retirement error = %v, want ErrRetirementBlocked", err)
	}
	if got := len(c.Audit()); got != 2 {
		t.Fatalf("audit length = %d, want 2 rejected requests", got)
	}
}

func TestRequestRetirementOnEmptyCensus(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-a")
	if _, err := c.RequestRetirement("v-a"); !errors.Is(err, impl.ErrPhaseConflict) {
		t.Fatalf("retirement on active version error = %v, want ErrPhaseConflict", err)
	}
	if _, err := c.SetVersionPhase("v-a", impl.PhaseDecryptOnly); err != nil {
		t.Fatalf("SetVersionPhase failed: %v", err)
	}
	pending, err := c.RequestRetirement("v-a")
	if err != nil {
		t.Fatalf("RequestRetirement failed: %v", err)
	}
	if pending.Phase != impl.PhasePendingRetirement || pending.RetirementGeneration != c.Generation() || pending.References != 0 {
		t.Fatalf("pending version = %+v, want empty pending retirement at generation %d", pending, c.Generation())
	}
	audit := c.Audit()
	if len(audit) != 1 || audit[0].Action != impl.AuditRetirementRequested || !audit[0].Allowed {
		t.Fatalf("audit = %+v, want one approved retirement request", audit)
	}
}

func TestRetireRejectedWhenGenerationMoves(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-old")
	mustVersion(t, c, "v-live")
	if _, err := c.SetVersionPhase("v-old", impl.PhaseDecryptOnly); err != nil {
		t.Fatalf("SetVersionPhase failed: %v", err)
	}
	if _, err := c.RequestRetirement("v-old"); err != nil {
		t.Fatalf("RequestRetirement failed: %v", err)
	}
	mustCiphertext(t, c, "ct-1", "v-live")
	if _, err := c.Retire("v-old"); !errors.Is(err, impl.ErrCensusStale) {
		t.Fatalf("stale retirement error = %v, want ErrCensusStale", err)
	}
	version, ok := c.Version("v-old")
	if !ok || version.Phase != impl.PhasePendingRetirement {
		t.Fatalf("version = %+v, %v; want pending retirement", version, ok)
	}
	audit := c.Audit()
	last := audit[len(audit)-1]
	if last.Action != impl.AuditRetirementRejected || last.Allowed || last.VersionID != "v-old" {
		t.Fatalf("last audit = %+v, want rejected retirement", last)
	}
}

func TestRetireSucceedsOnFreshEmptyCensus(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-a")
	if _, err := c.SetVersionPhase("v-a", impl.PhaseDecryptOnly); err != nil {
		t.Fatalf("SetVersionPhase failed: %v", err)
	}
	if _, err := c.RequestRetirement("v-a"); err != nil {
		t.Fatalf("RequestRetirement failed: %v", err)
	}
	retired, err := c.Retire("v-a")
	if err != nil {
		t.Fatalf("Retire failed: %v", err)
	}
	if retired.Phase != impl.PhaseRetired {
		t.Fatalf("phase = %q, want retired", retired.Phase)
	}
	audit := c.Audit()
	last := audit[len(audit)-1]
	if last.Action != impl.AuditRetirementApproved || !last.Allowed {
		t.Fatalf("last audit = %+v, want approved retirement", last)
	}
	if _, err := c.Retire("v-a"); !errors.Is(err, impl.ErrPhaseConflict) {
		t.Fatalf("repeated retire error = %v, want ErrPhaseConflict", err)
	}
}

func TestSealedVersionsRejectNewReferences(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-sealed")
	if _, err := c.SetVersionPhase("v-sealed", impl.PhaseDecryptOnly); err != nil {
		t.Fatalf("SetVersionPhase failed: %v", err)
	}
	if _, err := c.RegisterCiphertext("ct-1", "v-sealed"); !errors.Is(err, impl.ErrVersionSealed) {
		t.Fatalf("register on decrypt_only error = %v, want ErrVersionSealed", err)
	}
	mustVersion(t, c, "v-retired")
	if _, err := c.SetVersionPhase("v-retired", impl.PhaseDecryptOnly); err != nil {
		t.Fatalf("SetVersionPhase failed: %v", err)
	}
	if _, err := c.RequestRetirement("v-retired"); err != nil {
		t.Fatalf("RequestRetirement failed: %v", err)
	}
	if _, err := c.Retire("v-retired"); err != nil {
		t.Fatalf("Retire failed: %v", err)
	}
	if _, err := c.RegisterCiphertext("ct-2", "v-retired"); !errors.Is(err, impl.ErrVersionSealed) {
		t.Fatalf("register on retired error = %v, want ErrVersionSealed", err)
	}
	if refs := c.References("v-retired"); len(refs) != 0 {
		t.Fatalf("retired references = %+v, want none", refs)
	}
}

func TestSnapshotRestoreAndMalformedPayload(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-old")
	mustVersion(t, c, "v-new")
	mustCiphertext(t, c, "ct-1", "v-old")
	if _, err := c.Rewrap("ct-1", "v-new"); err != nil {
		t.Fatalf("Rewrap failed: %v", err)
	}
	snapshot, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if _, err := c.ConfirmRewrap("ct-1"); err != nil {
		t.Fatalf("ConfirmRewrap failed: %v", err)
	}
	if c.Generation() != 3 {
		t.Fatalf("generation before restore = %d, want 3", c.Generation())
	}
	if err := c.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := c.Generation(); got != 2 {
		t.Fatalf("generation after restore = %d, want 2", got)
	}
	oldRefs := c.References("v-old")
	if len(oldRefs) != 1 || oldRefs[0].CiphertextID != "ct-1" {
		t.Fatalf("old references after restore = %+v, want ct-1", oldRefs)
	}
	rec, ok := c.RewrapRecordOf("ct-1")
	if !ok || rec.State != impl.RewrapPending || rec.Generation != 2 {
		t.Fatalf("rewrap after restore = %+v, %v; want pending at generation 2", rec, ok)
	}
	if got := mustReport(t, c, "v-old").References; got != 1 {
		t.Fatalf("census after restore = %d, want 1", got)
	}
	if err := c.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := c.Generation(); got != 2 {
		t.Fatalf("generation changed after rejected restore = %d, want 2", got)
	}
}

func TestConcurrentReferenceRegistration(t *testing.T) {
	c := newCensus(t)
	mustVersion(t, c, "v-a")
	const workers = 10
	ids := []string{"r-0", "r-1", "r-2", "r-3", "r-4", "r-5", "r-6", "r-7", "r-8", "r-9"}
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = c.RegisterCiphertext(ids[idx], "v-a")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent RegisterCiphertext #%d failed: %v", i, err)
		}
	}
	if got := c.Generation(); got != workers {
		t.Fatalf("generation = %d, want %d", got, workers)
	}
	report := mustReport(t, c, "v-a")
	if report.References != workers || len(report.Ciphertexts) != workers {
		t.Fatalf("report = %+v, want %d references", report, workers)
	}
	seen := make(map[string]bool, workers)
	for _, id := range report.Ciphertexts {
		if seen[id] {
			t.Fatalf("duplicate ciphertext %q in census", id)
		}
		seen[id] = true
	}
	if len(seen) != workers {
		t.Fatalf("distinct ciphertexts = %d, want %d", len(seen), workers)
	}
}
