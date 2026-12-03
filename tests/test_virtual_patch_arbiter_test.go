package task

import (
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-09"
)

func newArbiter() *impl.VirtualPatchArbiter {
	return impl.NewVirtualPatchArbiter(impl.PatchConfig{
		MaxAdvisories: 8,
		MaxRules:      16,
		MaxAssets:     8,
		MaxProofs:     8,
		MaxAudit:      32,
	})
}

func mustAdvisory(t *testing.T, a *impl.VirtualPatchArbiter, id, minVersion, maxVersion string) impl.Advisory {
	t.Helper()
	advisory, err := a.RegisterAdvisory(id, minVersion, maxVersion)
	if err != nil {
		t.Fatalf("RegisterAdvisory(%q, %q, %q) returned %v", id, minVersion, maxVersion, err)
	}
	return advisory
}

func mustRule(t *testing.T, a *impl.VirtualPatchArbiter, id, advisoryID, minVersion, maxVersion string) impl.Rule {
	t.Helper()
	rule, err := a.RegisterRule(id, advisoryID, minVersion, maxVersion)
	if err != nil {
		t.Fatalf("RegisterRule(%q, %q, %q, %q) returned %v", id, advisoryID, minVersion, maxVersion, err)
	}
	return rule
}

func mustActiveRule(t *testing.T, a *impl.VirtualPatchArbiter, id, advisoryID, minVersion, maxVersion string) impl.Rule {
	t.Helper()
	mustRule(t, a, id, advisoryID, minVersion, maxVersion)
	rule, err := a.ActivateRule(id)
	if err != nil {
		t.Fatalf("ActivateRule(%q) returned %v", id, err)
	}
	return rule
}

func mustAsset(t *testing.T, a *impl.VirtualPatchArbiter, id, version, digest string) impl.AssetState {
	t.Helper()
	asset, err := a.UpdateAsset(id, version, digest)
	if err != nil {
		t.Fatalf("UpdateAsset(%q, %q, %q) returned %v", id, version, digest, err)
	}
	return asset
}

func mustVerdict(t *testing.T, a *impl.VirtualPatchArbiter, requestID, assetID string) impl.Verdict {
	t.Helper()
	verdict, err := a.Evaluate(requestID, assetID)
	if err != nil {
		t.Fatalf("Evaluate(%q, %q) returned %v", requestID, assetID, err)
	}
	return verdict
}

func TestVersionComparisonAndRange(t *testing.T) {
	a := newArbiter()
	mustAdvisory(t, a, "adv", "1.0", "3.0")
	if _, err := a.RegisterAdvisory("bad", "1.x", "2.0"); err != impl.ErrInvalidVersion {
		t.Fatalf("non numeric segment error = %v, want ErrInvalidVersion", err)
	}
	if _, err := a.RegisterAdvisory("empty-segment", "1..2", "2.0"); err != impl.ErrInvalidVersion {
		t.Fatalf("empty segment error = %v, want ErrInvalidVersion", err)
	}
	if _, err := a.RegisterAdvisory("reversed", "2.0", "1.0"); err != impl.ErrVersionRange {
		t.Fatalf("reversed range error = %v, want ErrVersionRange", err)
	}

	mustActiveRule(t, a, "r1", "adv", "1.2", "1.15")
	mustAsset(t, a, "asset-1", "1.10", "sha-aaa")
	verdict := mustVerdict(t, a, "req-1", "asset-1")
	if !verdict.Blocked || verdict.RuleID != "r1" {
		t.Fatalf("verdict for 1.10 in [1.2, 1.15] = %+v, want blocked by r1", verdict)
	}
}

func TestRegisterAdvisoryValidation(t *testing.T) {
	a := impl.NewVirtualPatchArbiter(impl.PatchConfig{
		MaxAdvisories: 1,
		MaxRules:      4,
		MaxAssets:     4,
		MaxProofs:     4,
		MaxAudit:      8,
	})
	if _, err := a.RegisterAdvisory("", "1.0", "2.0"); err != impl.ErrInvalidAdvisory {
		t.Fatalf("empty advisory id error = %v, want ErrInvalidAdvisory", err)
	}
	first := mustAdvisory(t, a, "a1", "1.0", "2.0")
	if first.Generation != 1 || first.Withdrawn {
		t.Fatalf("new advisory = %+v, want generation 1 and not withdrawn", first)
	}
	if _, err := a.RegisterAdvisory("a1", "1.0", "2.0"); err != impl.ErrAdvisoryExists {
		t.Fatalf("duplicate advisory error = %v, want ErrAdvisoryExists", err)
	}
	if _, err := a.RegisterAdvisory("a2", "1.0", "2.0"); err != impl.ErrAdvisoryLimit {
		t.Fatalf("advisory limit error = %v, want ErrAdvisoryLimit", err)
	}
}

func TestRegisterRuleValidation(t *testing.T) {
	a := newArbiter()
	mustAdvisory(t, a, "a1", "1.0", "3.0")
	mustAdvisory(t, a, "a2", "1.0", "3.0")
	if _, err := a.WithdrawAdvisory("a2", "pulled"); err != nil {
		t.Fatalf("WithdrawAdvisory(a2) returned %v", err)
	}
	if _, err := a.RegisterRule("r0", "ghost", "1.0", "2.0"); err != impl.ErrAdvisoryNotFound {
		t.Fatalf("unknown advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if _, err := a.RegisterRule("r0", "a2", "1.0", "2.0"); err != impl.ErrAdvisoryWithdrawn {
		t.Fatalf("withdrawn advisory error = %v, want ErrAdvisoryWithdrawn", err)
	}
	if _, err := a.RegisterRule("r0", "a1", "2.0", "1.0"); err != impl.ErrVersionRange {
		t.Fatalf("reversed rule range error = %v, want ErrVersionRange", err)
	}
	if _, err := a.RegisterRule("", "a1", "1.0", "2.0"); err != impl.ErrInvalidRule {
		t.Fatalf("empty rule id error = %v, want ErrInvalidRule", err)
	}
	rule := mustRule(t, a, "r1", "a1", "1.0", "2.0")
	if rule.State != impl.RuleCandidate || rule.Generation != 1 || rule.AdvisoryGeneration != 1 {
		t.Fatalf("new rule = %+v, want candidate generation 1 pinned to advisory generation 1", rule)
	}
	if _, err := a.RegisterRule("r1", "a1", "1.0", "2.0"); err != impl.ErrRuleExists {
		t.Fatalf("duplicate rule error = %v, want ErrRuleExists", err)
	}

	b := impl.NewVirtualPatchArbiter(impl.PatchConfig{MaxAdvisories: 4, MaxRules: 1, MaxAssets: 4, MaxProofs: 4, MaxAudit: 8})
	mustAdvisory(t, b, "a1", "1.0", "2.0")
	mustRule(t, b, "r1", "a1", "1.0", "2.0")
	if _, err := b.RegisterRule("r2", "a1", "1.0", "2.0"); err != impl.ErrRuleLimit {
		t.Fatalf("rule limit error = %v, want ErrRuleLimit", err)
	}
}

func TestCandidateRuleDoesNotBlockUntilActivated(t *testing.T) {
	a := newArbiter()
	mustAdvisory(t, a, "adv", "1.0", "3.0")
	mustRule(t, a, "r1", "adv", "1.0", "2.0")
	mustAsset(t, a, "asset-1", "1.5", "sha-aaa")

	verdict := mustVerdict(t, a, "req-1", "asset-1")
	if verdict.Blocked || verdict.Code != impl.CodeNotAffected {
		t.Fatalf("verdict with candidate rule = %+v, want not affected", verdict)
	}
	active, err := a.ActivateRule("r1")
	if err != nil {
		t.Fatalf("ActivateRule(r1) returned %v", err)
	}
	if active.State != impl.RuleActive {
		t.Fatalf("activated rule state = %q, want active", active.State)
	}
	verdict = mustVerdict(t, a, "req-2", "asset-1")
	if !verdict.Blocked || verdict.RuleID != "r1" {
		t.Fatalf("verdict after activation = %+v, want blocked", verdict)
	}
	again, err := a.ActivateRule("r1")
	if err != nil || again.State != impl.RuleActive {
		t.Fatalf("repeat activation = %+v, %v, want idempotent active", again, err)
	}
}

func TestUpdateAssetValidation(t *testing.T) {
	a := impl.NewVirtualPatchArbiter(impl.PatchConfig{MaxAdvisories: 4, MaxRules: 4, MaxAssets: 2, MaxProofs: 4, MaxAudit: 8})
	if _, err := a.UpdateAsset("", "1.0", "sha-aaa"); err != impl.ErrInvalidAsset {
		t.Fatalf("empty asset id error = %v, want ErrInvalidAsset", err)
	}
	if _, err := a.UpdateAsset("asset-1", "1.x", "sha-aaa"); err != impl.ErrInvalidVersion {
		t.Fatalf("invalid asset version error = %v, want ErrInvalidVersion", err)
	}
	if _, err := a.UpdateAsset("asset-1", "1.0", ""); err != impl.ErrInvalidAsset {
		t.Fatalf("empty digest error = %v, want ErrInvalidAsset", err)
	}
	mustAsset(t, a, "asset-1", "1.0", "sha-aaa")
	mustAsset(t, a, "asset-2", "1.0", "sha-bbb")
	if _, err := a.UpdateAsset("asset-3", "1.0", "sha-ccc"); err != impl.ErrAssetLimit {
		t.Fatalf("asset limit error = %v, want ErrAssetLimit", err)
	}
	updated := mustAsset(t, a, "asset-1", "2.0", "sha-zzz")
	if updated.Version != "2.0" || updated.Digest != "sha-zzz" {
		t.Fatalf("updated asset = %+v, want new version and digest", updated)
	}
}

func TestEvaluateBlocksAffectedVersion(t *testing.T) {
	a := newArbiter()
	mustAdvisory(t, a, "adv", "1.0", "2.0")
	mustActiveRule(t, a, "r1", "adv", "1.0", "2.0")
	mustAsset(t, a, "asset-1", "1.10", "sha-aaa")

	verdict := mustVerdict(t, a, "req-1", "asset-1")
	if !verdict.Blocked || verdict.Code != impl.CodeBlocked {
		t.Fatalf("verdict = %+v, want blocked", verdict)
	}
	if verdict.RuleID != "r1" || verdict.RuleGeneration != 1 || verdict.AdvisoryGeneration != 1 {
		t.Fatalf("verdict rule fields = %+v, want r1 generation 1 pinned to advisory generation 1", verdict)
	}
	if verdict.RequestID != "req-1" || verdict.AssetID != "asset-1" {
		t.Fatalf("verdict identity = %+v, want request and asset echoed", verdict)
	}
}

func TestEvaluateNotAffectedOutsideRange(t *testing.T) {
	a := newArbiter()
	mustAdvisory(t, a, "adv", "1.0", "2.0")
	mustActiveRule(t, a, "r1", "adv", "1.0", "2.0")
	mustAsset(t, a, "asset-1", "3.0", "sha-aaa")

	verdict := mustVerdict(t, a, "req-1", "asset-1")
	if verdict.Blocked || verdict.Code != impl.CodeNotAffected || verdict.RuleID != "" {
		t.Fatalf("verdict outside range = %+v, want not affected", verdict)
	}
	if _, err := a.Evaluate("", "asset-1"); err != impl.ErrInvalidRequest {
		t.Fatalf("empty request id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Evaluate("req-2", "ghost"); err != impl.ErrAssetNotFound {
		t.Fatalf("unknown asset error = %v, want ErrAssetNotFound", err)
	}
}

func TestFixProofRetiresRule(t *testing.T) {
	a := newArbiter()
	mustAdvisory(t, a, "adv", "1.0", "2.0")
	mustActiveRule(t, a, "r1", "adv", "1.0", "2.0")
	mustAsset(t, a, "asset-1", "1.5", "sha-abc")
	if verdict := mustVerdict(t, a, "req-1", "asset-1"); !verdict.Blocked {
		t.Fatalf("verdict before proof = %+v, want blocked", verdict)
	}

	proof, err := a.SubmitFixProof("pf1", "asset-1", "sha-abc")
	if err != nil {
		t.Fatalf("SubmitFixProof returned %v", err)
	}
	if proof.ID != "pf1" || proof.AssetID != "asset-1" || proof.Digest != "sha-abc" {
		t.Fatalf("stored proof = %+v", proof)
	}
	rule, ok := a.RuleStateOf("r1")
	if !ok || rule.State != impl.RuleRetired {
		t.Fatalf("rule after proof = %+v, want retired", rule)
	}
	if rule.RetiredReason != impl.AuditFixProof || rule.RetiredDigest != "sha-abc" {
		t.Fatalf("rule retirement = %+v, want fix_proof with digest", rule)
	}
	records := a.AuditForRule("r1")
	if len(records) != 1 || records[0].Event != impl.AuditFixProof || records[0].Digest != "sha-abc" {
		t.Fatalf("audit for r1 = %+v, want one fix_proof record", records)
	}
	verdict := mustVerdict(t, a, "req-2", "asset-1")
	if verdict.Blocked || verdict.Code != impl.CodeProofPresent || verdict.RuleID != "r1" {
		t.Fatalf("verdict after proof = %+v, want proof_present", verdict)
	}
	if active := a.ActiveRules(); len(active) != 0 {
		t.Fatalf("active rules after proof = %v, want none", active)
	}
}

func TestRetiredRuleIsTerminal(t *testing.T) {
	a := newArbiter()
	mustAdvisory(t, a, "adv", "1.0", "2.0")
	mustRule(t, a, "r1", "adv", "1.0", "2.0")

	retired, err := a.RetireRule("r1", "superseded")
	if err != nil {
		t.Fatalf("RetireRule returned %v", err)
	}
	if retired.State != impl.RuleRetired || retired.RetiredReason != "superseded" {
		t.Fatalf("retired rule = %+v, want retired with reason", retired)
	}
	again, err := a.RetireRule("r1", "other reason")
	if err != nil {
		t.Fatalf("second RetireRule returned %v", err)
	}
	if again.RetiredReason != "superseded" {
		t.Fatalf("second retirement reason = %q, want first reason kept", again.RetiredReason)
	}
	if _, err := a.ActivateRule("r1"); err != impl.ErrRuleState {
		t.Fatalf("activate retired rule error = %v, want ErrRuleState", err)
	}
	if _, err := a.RecertifyRule("r1"); err != impl.ErrRuleState {
		t.Fatalf("recertify retired rule error = %v, want ErrRuleState", err)
	}
	if _, err := a.RecertifyRule("ghost"); err != impl.ErrRuleNotFound {
		t.Fatalf("recertify unknown rule error = %v, want ErrRuleNotFound", err)
	}
	if active := a.ActiveRules(); len(active) != 0 {
		t.Fatalf("active rules = %v, want none", active)
	}
	if _, err := a.RetireRule("ghost", "x"); err != impl.ErrRuleNotFound {
		t.Fatalf("retire unknown rule error = %v, want ErrRuleNotFound", err)
	}
}

func TestManualRetireRequiresReason(t *testing.T) {
	a := newArbiter()
	mustAdvisory(t, a, "adv", "1.0", "2.0")
	mustRule(t, a, "r1", "adv", "1.0", "2.0")

	if _, err := a.RetireRule("r1", ""); err != impl.ErrRetireReason {
		t.Fatalf("empty reason error = %v, want ErrRetireReason", err)
	}
	if _, err := a.RetireRule("r1", "   "); err != impl.ErrRetireReason {
		t.Fatalf("blank reason error = %v, want ErrRetireReason", err)
	}
	rule, ok := a.RuleStateOf("r1")
	if !ok || rule.State != impl.RuleCandidate {
		t.Fatalf("rule after rejected retirement = %+v, want candidate", rule)
	}
}

func TestWithdrawAdvisoryRetiresAllRules(t *testing.T) {
	a := newArbiter()
	mustAdvisory(t, a, "adv1", "1.0", "3.0")
	mustAdvisory(t, a, "adv2", "1.0", "3.0")
	mustRule(t, a, "r1", "adv1", "1.0", "2.0")
	mustRule(t, a, "r2", "adv1", "2.0", "3.0")
	mustActiveRule(t, a, "r3", "adv2", "1.0", "2.0")
	if _, err := a.ActivateRule("r2"); err != nil {
		t.Fatalf("ActivateRule(r2) returned %v", err)
	}

	withdrawn, err := a.WithdrawAdvisory("adv1", "advisory pulled")
	if err != nil {
		t.Fatalf("WithdrawAdvisory(adv1) returned %v", err)
	}
	if !withdrawn.Withdrawn || withdrawn.WithdrawnReason != "advisory pulled" {
		t.Fatalf("withdrawn advisory = %+v", withdrawn)
	}
	for _, id := range []string{"r1", "r2"} {
		rule, ok := a.RuleStateOf(id)
		if !ok || rule.State != impl.RuleRetired || rule.RetiredReason != impl.AuditAdvisoryWithdrawn {
			t.Fatalf("rule %s after withdrawal = %+v, want retired by advisory", id, rule)
		}
	}
	if rule, ok := a.RuleStateOf("r3"); !ok || rule.State != impl.RuleActive {
		t.Fatalf("rule r3 after unrelated withdrawal = %+v, want active", rule)
	}
	if records := a.AuditRecords(); len(records) != 2 {
		t.Fatalf("audit records after withdrawal = %d, want 2", len(records))
	}
	if _, err := a.WithdrawAdvisory("adv1", "second reason"); err != nil {
		t.Fatalf("repeat WithdrawAdvisory returned %v", err)
	}
	if records := a.AuditRecords(); len(records) != 2 {
		t.Fatalf("audit records after repeat withdrawal = %d, want still 2", len(records))
	}
	if _, err := a.WithdrawAdvisory("adv2", ""); err != impl.ErrRetireReason {
		t.Fatalf("empty withdrawal reason error = %v, want ErrRetireReason", err)
	}
	if _, err := a.WithdrawAdvisory("ghost", "x"); err != impl.ErrAdvisoryNotFound {
		t.Fatalf("unknown advisory withdrawal error = %v, want ErrAdvisoryNotFound", err)
	}
}

func TestGenerationPinningAfterAdvance(t *testing.T) {
	a := newArbiter()
	mustAdvisory(t, a, "adv", "1.0", "3.0")
	old := mustActiveRule(t, a, "r-old", "adv", "1.0", "2.0")
	if old.AdvisoryGeneration != 1 {
		t.Fatalf("old rule advisory generation = %d, want 1", old.AdvisoryGeneration)
	}
	advanced, err := a.AdvanceAdvisory("adv")
	if err != nil {
		t.Fatalf("AdvanceAdvisory returned %v", err)
	}
	if advanced.Generation != 2 {
		t.Fatalf("advanced generation = %d, want 2", advanced.Generation)
	}
	oldAfter, ok := a.RuleStateOf("r-old")
	if !ok || oldAfter.AdvisoryGeneration != 1 || oldAfter.Generation != 1 {
		t.Fatalf("old rule after advance = %+v, want generations pinned at 1", oldAfter)
	}
	fresh := mustActiveRule(t, a, "r-new", "adv", "2.5", "3.0")
	if fresh.AdvisoryGeneration != 2 || fresh.Generation != 1 {
		t.Fatalf("new rule = %+v, want generation 1 pinned to advisory generation 2", fresh)
	}
	recertified, err := a.RecertifyRule("r-new")
	if err != nil {
		t.Fatalf("RecertifyRule(r-new) returned %v", err)
	}
	if recertified.Generation != 2 || recertified.AdvisoryGeneration != 2 {
		t.Fatalf("recertified rule = %+v, want generation 2 on advisory generation 2", recertified)
	}
	mustAsset(t, a, "asset-old", "1.5", "sha-old")
	mustAsset(t, a, "asset-new", "2.7", "sha-new")
	if verdict := mustVerdict(t, a, "req-old", "asset-old"); verdict.AdvisoryGeneration != 1 || verdict.RuleGeneration != 1 || verdict.RuleID != "r-old" {
		t.Fatalf("old asset verdict = %+v, want pinned generations 1 and rule r-old", verdict)
	}
	if verdict := mustVerdict(t, a, "req-new", "asset-new"); verdict.AdvisoryGeneration != 2 || verdict.RuleGeneration != 2 || verdict.RuleID != "r-new" {
		t.Fatalf("new asset verdict = %+v, want regenerated rule r-new", verdict)
	}
}

func TestAuditQueryAndCap(t *testing.T) {
	a := impl.NewVirtualPatchArbiter(impl.PatchConfig{MaxAdvisories: 4, MaxRules: 8, MaxAssets: 4, MaxProofs: 4, MaxAudit: 2})
	mustAdvisory(t, a, "adv", "1.0", "3.0")
	for _, id := range []string{"r1", "r2", "r3"} {
		mustRule(t, a, id, "adv", "1.0", "2.0")
		if _, err := a.RetireRule(id, "gone"); err != nil {
			t.Fatalf("RetireRule(%s) returned %v", id, err)
		}
	}
	records := a.AuditRecords()
	if len(records) != 2 {
		t.Fatalf("audit records = %d, want capped at 2", len(records))
	}
	if records[0].Seq != 2 || records[0].RuleID != "r2" || records[1].Seq != 3 || records[1].RuleID != "r3" {
		t.Fatalf("audit window = %+v, want r2 then r3 with increasing seq", records)
	}
	if kept := a.AuditForRule("r1"); len(kept) != 0 {
		t.Fatalf("audit for dropped rule r1 = %+v, want none", kept)
	}
	if kept := a.AuditForRule("r3"); len(kept) != 1 || kept[0].Event != impl.AuditManualRetire || kept[0].Reason != "gone" {
		t.Fatalf("audit for r3 = %+v, want one manual retire", kept)
	}
}

func TestSnapshotRestoreKeepsRetiredRules(t *testing.T) {
	a := newArbiter()
	mustAdvisory(t, a, "adv", "1.0", "2.0")
	mustActiveRule(t, a, "r1", "adv", "1.0", "2.0")
	mustAsset(t, a, "asset-1", "1.5", "sha-abc")
	if _, err := a.SubmitFixProof("pf1", "asset-1", "sha-abc"); err != nil {
		t.Fatalf("SubmitFixProof returned %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot returned %v", err)
	}

	restored := newArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore returned %v", err)
	}
	rule, ok := restored.RuleStateOf("r1")
	if !ok || rule.State != impl.RuleRetired || rule.RetiredDigest != "sha-abc" {
		t.Fatalf("restored rule = %+v, want retired with digest", rule)
	}
	verdict := mustVerdict(t, restored, "req-1", "asset-1")
	if verdict.Blocked || verdict.Code != impl.CodeProofPresent {
		t.Fatalf("restored verdict = %+v, want proof_present", verdict)
	}
	if err := restored.Restore([]byte("broken snapshot")); err != impl.ErrBadSnapshot {
		t.Fatalf("Restore(garbage) error = %v, want ErrBadSnapshot", err)
	}
	after, ok := restored.RuleStateOf("r1")
	if !ok || after.State != impl.RuleRetired {
		t.Fatalf("rule after rejected restore = %+v, want still retired", after)
	}
}

func TestConcurrentProofSubmissionSingleRetire(t *testing.T) {
	a := newArbiter()
	mustAdvisory(t, a, "adv", "1.0", "2.0")
	mustActiveRule(t, a, "r1", "adv", "1.0", "2.0")
	mustAsset(t, a, "asset-1", "1.5", "sha-abc")

	const workers = 2
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, errs[index] = a.SubmitFixProof("pf"+string(rune('a'+index)), "asset-1", "sha-abc")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent SubmitFixProof %d returned %v", i, err)
		}
	}
	if records := a.AuditForRule("r1"); len(records) != 1 {
		t.Fatalf("audit for r1 = %d records, want exactly one retirement", len(records))
	}
	if rule, ok := a.RuleStateOf("r1"); !ok || rule.State != impl.RuleRetired {
		t.Fatalf("rule after concurrent proofs = %+v, want retired", rule)
	}
}
