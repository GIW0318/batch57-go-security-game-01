package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-01"
)

var filterConfig = impl.FilterConfig{
	MaxAdvisories:            8,
	MaxAssets:                8,
	MaxExclusionsPerAdvisory: 3,
}

func newFilter(t *testing.T) *impl.AdvisoryApplicabilityFilter {
	t.Helper()
	return impl.NewAdvisoryApplicabilityFilter(filterConfig)
}

func mustAdvisory(t *testing.T, f *impl.AdvisoryApplicabilityFilter, id, component, minVersion, maxVersion string) impl.Advisory {
	t.Helper()
	adv, err := f.RegisterAdvisory(id, component, minVersion, maxVersion)
	if err != nil {
		t.Fatalf("RegisterAdvisory(%q) failed: %v", id, err)
	}
	return adv
}

func mustAsset(t *testing.T, f *impl.AdvisoryApplicabilityFilter, id, component, version, runtime, arch, variant string) impl.Asset {
	t.Helper()
	asset, err := f.RegisterAsset(id, component, version, runtime, arch, variant)
	if err != nil {
		t.Fatalf("RegisterAsset(%q) failed: %v", id, err)
	}
	return asset
}

func mustExclusion(t *testing.T, f *impl.AdvisoryApplicabilityFilter, advisoryID, exclusionID, kind, value string) impl.Exclusion {
	t.Helper()
	ex, err := f.AddExclusion(advisoryID, exclusionID, kind, value)
	if err != nil {
		t.Fatalf("AddExclusion(%q, %q, %q, %q) failed: %v", advisoryID, exclusionID, kind, value, err)
	}
	return ex
}

func mustBind(t *testing.T, f *impl.AdvisoryApplicabilityFilter, advisoryID, exclusionID, evidenceID string, version int) impl.Exclusion {
	t.Helper()
	ex, err := f.BindEvidence(advisoryID, exclusionID, evidenceID, version)
	if err != nil {
		t.Fatalf("BindEvidence(%q, %q, %q, %d) failed: %v", advisoryID, exclusionID, evidenceID, version, err)
	}
	return ex
}

func mustEvaluate(t *testing.T, f *impl.AdvisoryApplicabilityFilter, assetID, advisoryID string) impl.Verdict {
	t.Helper()
	v, err := f.Evaluate(assetID, advisoryID)
	if err != nil {
		t.Fatalf("Evaluate(%q, %q) failed: %v", assetID, advisoryID, err)
	}
	return v
}

func setupExcludedPair(t *testing.T, f *impl.AdvisoryApplicabilityFilter) {
	t.Helper()
	mustAdvisory(t, f, "adv-1", "libcurl", "1.0.0", "2.0.0")
	mustAsset(t, f, "asset-1", "libcurl", "1.5.0", "linux", "arm64", "static")
	mustExclusion(t, f, "adv-1", "ex-runtime", impl.ExclusionRuntime, "linux")
	mustExclusion(t, f, "adv-1", "ex-arch", impl.ExclusionArch, "arm64")
	mustExclusion(t, f, "adv-1", "ex-build", impl.ExclusionBuildVariant, "static")
	mustBind(t, f, "adv-1", "ex-runtime", "ev-runtime", 1)
	mustBind(t, f, "adv-1", "ex-arch", "ev-arch", 1)
	mustBind(t, f, "adv-1", "ex-build", "ev-build", 1)
}

func TestRegisterAdvisoryValidation(t *testing.T) {
	f := newFilter(t)
	if _, err := f.RegisterAdvisory("", "libcurl", "1.0.0", "2.0.0"); !errors.Is(err, impl.ErrInvalidAdvisory) {
		t.Fatalf("blank advisory error = %v, want ErrInvalidAdvisory", err)
	}
	if _, err := f.RegisterAdvisory("adv-x", "libcurl", "one", "2.0.0"); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("bad min version error = %v, want ErrInvalidVersion", err)
	}
	if _, err := f.RegisterAdvisory("adv-x", "libcurl", "2.0.0", "1.0.0"); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("reversed range error = %v, want ErrInvalidVersion", err)
	}
	adv := mustAdvisory(t, f, "adv-1", "libcurl", "1.0.0", "2.0.0")
	if adv.Revision != 1 || adv.Component != "libcurl" {
		t.Fatalf("advisory = %+v, want revision 1 for libcurl", adv)
	}
	if _, err := f.RegisterAdvisory("adv-1", "libcurl", "1.0.0", "2.0.0"); !errors.Is(err, impl.ErrAdvisoryExists) {
		t.Fatalf("duplicate advisory error = %v, want ErrAdvisoryExists", err)
	}
	if got := f.Config(); got != filterConfig {
		t.Fatalf("Config() = %+v, want %+v", got, filterConfig)
	}
}

func TestRegisterAssetValidation(t *testing.T) {
	f := newFilter(t)
	if _, err := f.RegisterAsset("", "libcurl", "1.5.0", "linux", "arm64", "static"); !errors.Is(err, impl.ErrInvalidAsset) {
		t.Fatalf("blank asset error = %v, want ErrInvalidAsset", err)
	}
	if _, err := f.RegisterAsset("asset-x", "libcurl", "1.5", "linux", "arm64", "static"); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("bad asset version error = %v, want ErrInvalidVersion", err)
	}
	if _, err := f.RegisterAsset("asset-x", "libcurl", "1.5.0", "", "arm64", "static"); !errors.Is(err, impl.ErrInvalidAsset) {
		t.Fatalf("blank runtime error = %v, want ErrInvalidAsset", err)
	}
	asset := mustAsset(t, f, "asset-1", "libcurl", "1.5.0", "linux", "arm64", "static")
	if asset.Revision != 1 || asset.BuildVariant != "static" {
		t.Fatalf("asset = %+v, want revision 1 with static build", asset)
	}
	if _, err := f.RegisterAsset("asset-1", "libcurl", "1.5.0", "linux", "arm64", "static"); !errors.Is(err, impl.ErrAssetExists) {
		t.Fatalf("duplicate asset error = %v, want ErrAssetExists", err)
	}
	if _, err := f.UpdateAsset("asset-missing", "1.5.0", "linux", "arm64", "static"); !errors.Is(err, impl.ErrAssetNotFound) {
		t.Fatalf("update missing asset error = %v, want ErrAssetNotFound", err)
	}
}

func TestEvaluateOutOfRange(t *testing.T) {
	f := newFilter(t)
	mustAdvisory(t, f, "adv-1", "libcurl", "1.0.0", "2.0.0")
	mustAsset(t, f, "asset-old", "libcurl", "0.9.9", "linux", "arm64", "static")
	mustAsset(t, f, "asset-new", "libcurl", "2.0.1", "linux", "arm64", "static")
	below := mustEvaluate(t, f, "asset-old", "adv-1")
	if below.Status != impl.StatusNotAffected || below.Reason != impl.ReasonVersionOutOfRange {
		t.Fatalf("below range verdict = %+v, want not affected / out of range", below)
	}
	above := mustEvaluate(t, f, "asset-new", "adv-1")
	if above.Status != impl.StatusNotAffected || above.Reason != impl.ReasonVersionOutOfRange {
		t.Fatalf("above range verdict = %+v, want not affected / out of range", above)
	}
	if _, err := f.Evaluate("asset-missing", "adv-1"); !errors.Is(err, impl.ErrAssetNotFound) {
		t.Fatalf("evaluate missing asset error = %v, want ErrAssetNotFound", err)
	}
	if _, err := f.Evaluate("asset-old", "adv-missing"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("evaluate missing advisory error = %v, want ErrAdvisoryNotFound", err)
	}
}

func TestEvaluateInRangeWithoutExclusions(t *testing.T) {
	f := newFilter(t)
	mustAdvisory(t, f, "adv-1", "libcurl", "1.0.0", "2.0.0")
	mustAsset(t, f, "asset-1", "libcurl", "1.5.0", "linux", "arm64", "static")
	lo := mustEvaluate(t, f, "asset-1", "adv-1")
	if lo.Status != impl.StatusAffected || lo.Reason != impl.ReasonVersionInRange {
		t.Fatalf("verdict = %+v, want affected / in range", lo)
	}
	lo2 := mustEvaluate(t, f, "asset-1", "adv-1")
	if lo2 != lo {
		t.Fatalf("repeated verdict = %+v, want identical to %+v", lo2, lo)
	}
	if _, err := f.Evaluate("asset-1", "adv-1"); err != nil {
		t.Fatalf("third Evaluate failed: %v", err)
	}
	if got := len(f.History("asset-1", "adv-1")); got != 1 {
		t.Fatalf("history length = %d, want 1", got)
	}
	if cur, ok := f.VerdictOf("asset-1", "adv-1"); !ok || cur != lo {
		t.Fatalf("VerdictOf = %+v, %v; want %+v", cur, ok, lo)
	}
}

func TestExclusionValidation(t *testing.T) {
	f := newFilter(t)
	mustAdvisory(t, f, "adv-1", "libcurl", "1.0.0", "2.0.0")
	mustAsset(t, f, "asset-1", "libcurl", "1.5.0", "linux", "arm64", "static")
	if _, err := f.AddExclusion("adv-missing", "ex-1", impl.ExclusionRuntime, "linux"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("missing advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if _, err := f.AddExclusion("adv-1", "ex-1", "kernel", "linux"); !errors.Is(err, impl.ErrInvalidExclusion) {
		t.Fatalf("bad kind error = %v, want ErrInvalidExclusion", err)
	}
	if _, err := f.AddExclusion("adv-1", "ex-1", impl.ExclusionRuntime, "  "); !errors.Is(err, impl.ErrInvalidExclusion) {
		t.Fatalf("blank value error = %v, want ErrInvalidExclusion", err)
	}
	mustExclusion(t, f, "adv-1", "ex-runtime", impl.ExclusionRuntime, "Linux")
	mustExclusion(t, f, "adv-1", "ex-arch", impl.ExclusionArch, "arm64")
	if _, err := f.AddExclusion("adv-1", "ex-runtime-2", impl.ExclusionRuntime, "linux"); !errors.Is(err, impl.ErrExclusionExists) {
		t.Fatalf("duplicate exclusion error = %v, want ErrExclusionExists", err)
	}
	mustExclusion(t, f, "adv-1", "ex-build", impl.ExclusionBuildVariant, "static")
	if _, err := f.AddExclusion("adv-1", "ex-extra", impl.ExclusionBuildVariant, "shared"); !errors.Is(err, impl.ErrExclusionLimit) {
		t.Fatalf("exclusion limit error = %v, want ErrExclusionLimit", err)
	}
	if _, err := f.BindEvidence("adv-1", "ex-missing", "ev-1", 1); !errors.Is(err, impl.ErrExclusionNotFound) {
		t.Fatalf("bind missing exclusion error = %v, want ErrExclusionNotFound", err)
	}
	if _, err := f.BindEvidence("adv-1", "ex-runtime", " ", 1); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("blank evidence error = %v, want ErrInvalidEvidence", err)
	}
	if _, err := f.BindEvidence("adv-1", "ex-runtime", "ev-1", 0); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("zero evidence version error = %v, want ErrInvalidEvidence", err)
	}
	list := f.Exclusions("adv-1")
	if len(list) != 3 || list[0].Kind != impl.ExclusionRuntime || list[0].Value != "linux" {
		t.Fatalf("exclusions = %+v, want three entries with normalized runtime value", list)
	}
}

func TestMissingEvidenceKeepsAffected(t *testing.T) {
	f := newFilter(t)
	mustAdvisory(t, f, "adv-1", "libcurl", "1.0.0", "2.0.0")
	mustAsset(t, f, "asset-1", "libcurl", "1.5.0", "linux", "arm64", "static")
	mustExclusion(t, f, "adv-1", "ex-runtime", impl.ExclusionRuntime, "linux")
	mustExclusion(t, f, "adv-1", "ex-arch", impl.ExclusionArch, "arm64")
	v := mustEvaluate(t, f, "asset-1", "adv-1")
	if v.Status != impl.StatusAffected || v.Reason != impl.ReasonMissingEvidence || v.BlockedBy != impl.ExclusionRuntime {
		t.Fatalf("verdict without evidence = %+v, want affected / missing evidence blocked by runtime", v)
	}
	mustBind(t, f, "adv-1", "ex-runtime", "ev-runtime", 1)
	v = mustEvaluate(t, f, "asset-1", "adv-1")
	if v.Status != impl.StatusAffected || v.Reason != impl.ReasonMissingEvidence || v.BlockedBy != impl.ExclusionArch {
		t.Fatalf("verdict with one missing evidence = %+v, want affected blocked by arch", v)
	}
	mustBind(t, f, "adv-1", "ex-arch", "ev-arch", 1)
	v = mustEvaluate(t, f, "asset-1", "adv-1")
	if v.Status != impl.StatusNotAffected || v.Reason != impl.ReasonExcluded {
		t.Fatalf("verdict with full evidence = %+v, want not affected / excluded", v)
	}
}

func TestFullyEvidencedExclusionsExclude(t *testing.T) {
	f := newFilter(t)
	setupExcludedPair(t, f)
	v := mustEvaluate(t, f, "asset-1", "adv-1")
	if v.Status != impl.StatusNotAffected || v.Reason != impl.ReasonExcluded {
		t.Fatalf("verdict = %+v, want not affected / excluded", v)
	}
	if v.BlockedBy != "" {
		t.Fatalf("blockedBy = %q, want empty for a clear exclusion", v.BlockedBy)
	}
	if v.EvidenceDigest == "" {
		t.Fatal("evidence digest is empty")
	}
	if v.AssetRevision != 1 || v.AdvisoryRevision != 1 {
		t.Fatalf("verdict revisions = %+v, want asset 1 advisory 1", v)
	}
}

func TestPartialMatchDoesNotExclude(t *testing.T) {
	f := newFilter(t)
	mustAdvisory(t, f, "adv-1", "libcurl", "1.0.0", "2.0.0")
	mustAsset(t, f, "asset-1", "libcurl", "1.5.0", "linux", "amd64", "static")
	mustExclusion(t, f, "adv-1", "ex-runtime", impl.ExclusionRuntime, "linux")
	mustExclusion(t, f, "adv-1", "ex-arch", impl.ExclusionArch, "arm64")
	mustBind(t, f, "adv-1", "ex-runtime", "ev-runtime", 1)
	mustBind(t, f, "adv-1", "ex-arch", "ev-arch", 1)
	v := mustEvaluate(t, f, "asset-1", "adv-1")
	if v.Status != impl.StatusAffected || v.Reason != impl.ReasonExclusionMismatch || v.BlockedBy != impl.ExclusionArch {
		t.Fatalf("verdict = %+v, want affected / mismatch blocked by arch", v)
	}
}

func TestComponentMismatchIsNotAffected(t *testing.T) {
	f := newFilter(t)
	mustAdvisory(t, f, "adv-1", "libcurl", "1.0.0", "2.0.0")
	mustAsset(t, f, "asset-1", "openssl", "1.5.0", "linux", "arm64", "static")
	v := mustEvaluate(t, f, "asset-1", "adv-1")
	if v.Status != impl.StatusNotAffected || v.Reason != impl.ReasonComponentMismatch {
		t.Fatalf("verdict = %+v, want not affected / component mismatch", v)
	}
}

func TestEvidenceRebindInvalidatesVerdict(t *testing.T) {
	f := newFilter(t)
	setupExcludedPair(t, f)
	first := mustEvaluate(t, f, "asset-1", "adv-1")
	if first.Status != impl.StatusNotAffected || first.Revision != 1 {
		t.Fatalf("first verdict = %+v, want revision 1 not affected", first)
	}
	mustBind(t, f, "adv-1", "ex-arch", "ev-arch-v2", 2)
	pending := f.Pending()
	if len(pending) != 1 || pending[0].Reason != impl.ReasonEvidenceChanged {
		t.Fatalf("pending = %+v, want one evidence_changed entry", pending)
	}
	second := mustEvaluate(t, f, "asset-1", "adv-1")
	if second.Revision != 2 || second.AdvisoryRevision != 2 || second.Status != impl.StatusNotAffected {
		t.Fatalf("second verdict = %+v, want revision 2 with advisory revision 2", second)
	}
	if second.EvidenceDigest == first.EvidenceDigest {
		t.Fatal("evidence digest did not change after rebinding evidence")
	}
	history := f.History("asset-1", "adv-1")
	if len(history) != 2 {
		t.Fatalf("history length = %d, want 2", len(history))
	}
	if history[0].Revision != 1 || history[0].Status != impl.StatusNotAffected || !history[0].Superseded {
		t.Fatalf("old verdict = %+v, want revision 1 kept read-only and superseded", history[0])
	}
	if history[1].Superseded {
		t.Fatalf("current verdict = %+v, want not superseded", history[1])
	}
	if len(f.Pending()) != 0 {
		t.Fatalf("pending after re-evaluation = %+v, want empty", f.Pending())
	}
}

func TestAssetUpdateInvalidatesVerdict(t *testing.T) {
	f := newFilter(t)
	setupExcludedPair(t, f)
	first := mustEvaluate(t, f, "asset-1", "adv-1")
	if first.Status != impl.StatusNotAffected {
		t.Fatalf("first verdict = %+v, want not affected", first)
	}
	updated, err := f.UpdateAsset("asset-1", "1.6.0", "linux", "amd64", "static")
	if err != nil {
		t.Fatalf("UpdateAsset failed: %v", err)
	}
	if updated.Revision != 2 || updated.Arch != "amd64" {
		t.Fatalf("updated asset = %+v, want revision 2 with amd64", updated)
	}
	pending := f.Pending()
	if len(pending) != 1 || pending[0].Reason != impl.ReasonAssetChanged {
		t.Fatalf("pending = %+v, want one asset_changed entry", pending)
	}
	second := mustEvaluate(t, f, "asset-1", "adv-1")
	if second.Status != impl.StatusAffected || second.Reason != impl.ReasonExclusionMismatch || second.Revision != 2 || second.AssetRevision != 2 {
		t.Fatalf("second verdict = %+v, want affected at asset revision 2", second)
	}
	if got := len(f.History("asset-1", "adv-1")); got != 2 {
		t.Fatalf("history length = %d, want 2", got)
	}
}

func TestPolicyVersionChangeInvalidatesVerdict(t *testing.T) {
	f := newFilter(t)
	setupExcludedPair(t, f)
	first := mustEvaluate(t, f, "asset-1", "adv-1")
	if first.PolicyVersion != 1 {
		t.Fatalf("policy version = %d, want 1", first.PolicyVersion)
	}
	if err := f.SetPolicyVersion(0); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("policy 0 error = %v, want ErrInvalidPolicy", err)
	}
	if err := f.SetPolicyVersion(2); err != nil {
		t.Fatalf("SetPolicyVersion(2) failed: %v", err)
	}
	pending := f.Pending()
	if len(pending) != 1 || pending[0].Reason != impl.ReasonPolicyChanged {
		t.Fatalf("pending = %+v, want one policy_changed entry", pending)
	}
	second := mustEvaluate(t, f, "asset-1", "adv-1")
	if second.PolicyVersion != 2 || second.Revision != 2 {
		t.Fatalf("second verdict = %+v, want policy 2 revision 2", second)
	}
}

func TestRepeatedEvaluationIsStable(t *testing.T) {
	f := newFilter(t)
	setupExcludedPair(t, f)
	first := mustEvaluate(t, f, "asset-1", "adv-1")
	second := mustEvaluate(t, f, "asset-1", "adv-1")
	if first != second {
		t.Fatalf("repeated verdicts differ:\n%+v\n%+v", first, second)
	}
	if got := len(f.History("asset-1", "adv-1")); got != 1 {
		t.Fatalf("history length = %d, want 1", got)
	}
}

func TestConcurrentEvaluation(t *testing.T) {
	f := newFilter(t)
	setupExcludedPair(t, f)
	const workers = 8
	verdicts := make([]impl.Verdict, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			verdicts[idx], errs[idx] = f.Evaluate("asset-1", "adv-1")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Evaluate #%d failed: %v", i, err)
		}
	}
	for i := 1; i < workers; i++ {
		if verdicts[i] != verdicts[0] {
			t.Fatalf("verdict #%d = %+v, want %+v", i, verdicts[i], verdicts[0])
		}
	}
	if got := len(f.History("asset-1", "adv-1")); got != 1 {
		t.Fatalf("history length = %d, want 1", got)
	}
}

func TestSnapshotRestoreAndMalformedPayload(t *testing.T) {
	f := newFilter(t)
	setupExcludedPair(t, f)
	first := mustEvaluate(t, f, "asset-1", "adv-1")
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if _, err := f.UpdateAsset("asset-1", "1.7.0", "linux", "amd64", "static"); err != nil {
		t.Fatalf("UpdateAsset failed: %v", err)
	}
	changed := mustEvaluate(t, f, "asset-1", "adv-1")
	if changed.Status != impl.StatusAffected {
		t.Fatalf("verdict after asset update = %+v, want affected", changed)
	}
	if err := f.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored, ok := f.VerdictOf("asset-1", "adv-1")
	if !ok || restored != first {
		t.Fatalf("verdict after restore = %+v, %v; want %+v", restored, ok, first)
	}
	asset, ok := f.AssetOf("asset-1")
	if !ok || asset.Revision != 1 || asset.Arch != "arm64" {
		t.Fatalf("asset after restore = %+v, %v; want revision 1 arm64", asset, ok)
	}
	if got := len(f.History("asset-1", "adv-1")); got != 1 {
		t.Fatalf("history length after restore = %d, want 1", got)
	}
	if got := len(f.Pending()); got != 0 {
		t.Fatalf("pending after restore = %d, want 0", got)
	}
	if err := f.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if again, ok := f.VerdictOf("asset-1", "adv-1"); !ok || again != first {
		t.Fatalf("verdict changed after rejected restore: %+v", again)
	}
}
