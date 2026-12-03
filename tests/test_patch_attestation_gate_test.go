package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-02"
)

func newGate() *impl.PatchAttestationGate {
	return impl.NewPatchAttestationGate(impl.GateConfig{MaxArtifacts: 8})
}

func addArtifact(t *testing.T, g *impl.PatchAttestationGate, id, digest string) impl.ArtifactRecord {
	t.Helper()
	record, err := g.RegisterArtifact(id, digest)
	if err != nil {
		t.Fatalf("RegisterArtifact(%q, %q) failed: %v", id, digest, err)
	}
	return record
}

func addPackagerProof(t *testing.T, g *impl.PatchAttestationGate, artifactID, patchID, digest string) impl.AttestationProof {
	t.Helper()
	proof, err := g.SubmitPackagerProof(artifactID, patchID, digest)
	if err != nil {
		t.Fatalf("SubmitPackagerProof(%q, %q) failed: %v", artifactID, patchID, err)
	}
	return proof
}

func addBuildProof(t *testing.T, g *impl.PatchAttestationGate, artifactID, patchID, digest string) impl.AttestationProof {
	t.Helper()
	proof, err := g.SubmitBuildProof(artifactID, patchID, digest)
	if err != nil {
		t.Fatalf("SubmitBuildProof(%q, %q) failed: %v", artifactID, patchID, err)
	}
	return proof
}

func hasReason(reasons []string, want string) bool {
	for _, reason := range reasons {
		if reason == want {
			return true
		}
	}
	return false
}

func TestRegisterArtifactValidation(t *testing.T) {
	g := newGate()
	if _, err := g.RegisterArtifact("  ", "sha-1"); !errors.Is(err, impl.ErrInvalidArtifact) {
		t.Fatalf("blank artifact error = %v, want ErrInvalidArtifact", err)
	}
	if _, err := g.RegisterArtifact("art-1", " "); !errors.Is(err, impl.ErrInvalidDigest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidDigest", err)
	}
	record := addArtifact(t, g, "art-1", "sha-1")
	if record.Generation != 1 || record.Digest != "sha-1" {
		t.Fatalf("registered artifact = %+v, want generation 1 with sha-1", record)
	}
	if _, err := g.RegisterArtifact("art-1", "sha-1"); !errors.Is(err, impl.ErrArtifactExists) {
		t.Fatalf("duplicate artifact error = %v, want ErrArtifactExists", err)
	}
	capped := impl.NewPatchAttestationGate(impl.GateConfig{MaxArtifacts: 1})
	addArtifact(t, capped, "art-a", "sha-a")
	if _, err := capped.RegisterArtifact("art-b", "sha-b"); !errors.Is(err, impl.ErrArtifactLimit) {
		t.Fatalf("artifact over limit error = %v, want ErrArtifactLimit", err)
	}
}

func TestProofDigestMustMatchArtifact(t *testing.T) {
	g := newGate()
	addArtifact(t, g, "art-1", "sha-1")
	if _, err := g.SubmitPackagerProof("art-1", "patch-1", "sha-2"); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("stale digest proof error = %v, want ErrDigestMismatch", err)
	}
	if got := g.Evidence("art-1"); len(got) != 0 {
		t.Fatalf("evidence after rejected proof = %+v, want empty", got)
	}
	if _, err := g.SubmitBuildProof("art-1", " ", "sha-1"); !errors.Is(err, impl.ErrInvalidProof) {
		t.Fatalf("blank patch proof error = %v, want ErrInvalidProof", err)
	}
	proof := addPackagerProof(t, g, "art-1", "patch-1", "sha-1")
	if proof.Source != impl.SourcePackager || proof.State != impl.ProofActive || proof.PatchID != "patch-1" {
		t.Fatalf("packager proof = %+v, want active packager patch-1", proof)
	}
}

func TestBothSourcesAgreeProven(t *testing.T) {
	g := newGate()
	addArtifact(t, g, "art-1", "sha-1")
	addPackagerProof(t, g, "art-1", "patch-7", "sha-1")
	addBuildProof(t, g, "art-1", "patch-7", "sha-1")
	verdict, err := g.Evaluate("art-1")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Decision != impl.DecisionProven {
		t.Fatalf("verdict = %+v, want proven", verdict)
	}
	if verdict.PatchID != "patch-7" {
		t.Fatalf("verdict patch = %q, want patch-7", verdict.PatchID)
	}
	if !hasReason(verdict.Reasons, impl.ReasonSourcesAgree) {
		t.Fatalf("verdict reasons = %v, want sources_agree", verdict.Reasons)
	}
	status, ok := g.Status("art-1")
	if !ok {
		t.Fatal("Status(art-1) not found")
	}
	if status.Decision != impl.DecisionProven || status.ActiveProofs != 2 || status.ManualApplied {
		t.Fatalf("status = %+v, want proven with two proofs and no manual", status)
	}
}

func TestSourceConflictWaitsForManual(t *testing.T) {
	g := newGate()
	addArtifact(t, g, "art-1", "sha-1")
	addPackagerProof(t, g, "art-1", "patch-1", "sha-1")
	addBuildProof(t, g, "art-1", "patch-2", "sha-1")
	verdict, err := g.Evaluate("art-1")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Decision != impl.DecisionPendingManual {
		t.Fatalf("verdict = %+v, want pending_manual", verdict)
	}
	if !hasReason(verdict.Reasons, impl.ReasonSourceConflict) {
		t.Fatalf("verdict reasons = %v, want source_conflict", verdict.Reasons)
	}
	status, ok := g.Status("art-1")
	if !ok || status.Decision != impl.DecisionPendingManual {
		t.Fatalf("status = %+v, %v; want pending_manual", status, ok)
	}
}

func TestSingleSourceInsufficient(t *testing.T) {
	g := newGate()
	addArtifact(t, g, "art-1", "sha-1")
	addPackagerProof(t, g, "art-1", "patch-3", "sha-1")
	verdict, err := g.Evaluate("art-1")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Decision != impl.DecisionInsufficient {
		t.Fatalf("verdict = %+v, want insufficient", verdict)
	}
	if !hasReason(verdict.Reasons, impl.ReasonBuildMissing) {
		t.Fatalf("verdict reasons = %v, want build_proof_missing", verdict.Reasons)
	}
	addBuildProof(t, g, "art-1", "patch-3", "sha-1")
	verdict, err = g.Evaluate("art-1")
	if err != nil {
		t.Fatalf("second Evaluate failed: %v", err)
	}
	if verdict.Decision != impl.DecisionProven {
		t.Fatalf("verdict after second source = %+v, want proven", verdict)
	}
}

func TestRebuildVoidsProofs(t *testing.T) {
	g := newGate()
	addArtifact(t, g, "art-1", "sha-1")
	addPackagerProof(t, g, "art-1", "patch-5", "sha-1")
	addBuildProof(t, g, "art-1", "patch-5", "sha-1")
	if _, err := g.RebuildArtifact("art-1", "sha-2"); err != nil {
		t.Fatalf("RebuildArtifact failed: %v", err)
	}
	record, err := g.RebuildArtifact("art-1", "sha-3")
	if err != nil {
		t.Fatalf("second RebuildArtifact failed: %v", err)
	}
	if record.Generation == 0 || record.Digest != "sha-3" {
		t.Fatalf("rebuilt record = %+v, want sha-3 with a new generation", record)
	}
	verdict, err := g.Evaluate("art-1")
	if err != nil {
		t.Fatalf("Evaluate after rebuild failed: %v", err)
	}
	if verdict.Decision != impl.DecisionInsufficient {
		t.Fatalf("verdict after rebuild = %+v, want insufficient", verdict)
	}
	for _, proof := range g.Evidence("art-1") {
		if proof.State == impl.ProofActive {
			t.Fatalf("proof after rebuild = %+v, want no active proof", proof)
		}
	}
	if _, err := g.SubmitPackagerProof("art-1", "patch-5", "sha-1"); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("old digest proof error = %v, want ErrDigestMismatch", err)
	}
	if _, err := g.SubmitPackagerProof("art-1", "patch-5", "sha-3"); err != nil {
		t.Fatalf("new digest proof failed: %v", err)
	}
}

func TestManualConclusionRequiresConflict(t *testing.T) {
	agree := newGate()
	addArtifact(t, agree, "art-1", "sha-1")
	addPackagerProof(t, agree, "art-1", "patch-1", "sha-1")
	addBuildProof(t, agree, "art-1", "patch-1", "sha-1")
	if _, err := agree.SubmitManualConclusion("art-1", "sha-1", "patch-1", impl.ConclusionRelease, "operator note"); !errors.Is(err, impl.ErrManualNotApplicable) {
		t.Fatalf("manual on proven artifact error = %v, want ErrManualNotApplicable", err)
	}
	single := newGate()
	addArtifact(t, single, "art-1", "sha-1")
	addPackagerProof(t, single, "art-1", "patch-1", "sha-1")
	if _, err := single.SubmitManualConclusion("art-1", "sha-1", "patch-1", impl.ConclusionRelease, "operator note"); !errors.Is(err, impl.ErrManualNotApplicable) {
		t.Fatalf("manual on insufficient artifact error = %v, want ErrManualNotApplicable", err)
	}
	conflict := newGate()
	addArtifact(t, conflict, "art-1", "sha-1")
	addPackagerProof(t, conflict, "art-1", "patch-1", "sha-1")
	addBuildProof(t, conflict, "art-1", "patch-2", "sha-1")
	if _, err := conflict.SubmitManualConclusion("art-1", "sha-old", "patch-2", impl.ConclusionRelease, "operator note"); !errors.Is(err, impl.ErrManualDigest) {
		t.Fatalf("stale digest manual error = %v, want ErrManualDigest", err)
	}
	if _, err := conflict.SubmitManualConclusion("art-1", "sha-1", "patch-2", impl.ConclusionRelease, " "); !errors.Is(err, impl.ErrInvalidManual) {
		t.Fatalf("blank reason manual error = %v, want ErrInvalidManual", err)
	}
	if _, err := conflict.SubmitManualConclusion("art-1", "sha-1", "patch-2", "maybe", "operator note"); !errors.Is(err, impl.ErrInvalidManual) {
		t.Fatalf("unknown conclusion error = %v, want ErrInvalidManual", err)
	}
}

func TestManualReleaseBindsCurrentDigest(t *testing.T) {
	g := newGate()
	addArtifact(t, g, "art-1", "sha-1")
	addPackagerProof(t, g, "art-1", "patch-1", "sha-1")
	addBuildProof(t, g, "art-1", "patch-2", "sha-1")
	manual, err := g.SubmitManualConclusion("art-1", "sha-1", "patch-2", impl.ConclusionRelease, "build manifest reviewed")
	if err != nil {
		t.Fatalf("SubmitManualConclusion failed: %v", err)
	}
	if manual.Digest != "sha-1" || manual.Conclusion != impl.ConclusionRelease {
		t.Fatalf("manual conclusion = %+v, want release bound to sha-1", manual)
	}
	verdict, err := g.Evaluate("art-1")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Decision != impl.DecisionProven || verdict.AuthoritativeSource != impl.SourceManual {
		t.Fatalf("verdict after manual release = %+v, want proven by manual", verdict)
	}
	if _, err := g.RebuildArtifact("art-1", "sha-2"); err != nil {
		t.Fatalf("RebuildArtifact failed: %v", err)
	}
	status, ok := g.Status("art-1")
	if !ok || status.ManualApplied {
		t.Fatalf("status after rebuild = %+v, %v; want manual conclusion cleared", status, ok)
	}
	verdict, err = g.Evaluate("art-1")
	if err != nil {
		t.Fatalf("Evaluate after rebuild failed: %v", err)
	}
	if verdict.Decision == impl.DecisionProven {
		t.Fatalf("verdict after rebuild = %+v, want not proven", verdict)
	}
	if _, err := g.SubmitManualConclusion("art-1", "sha-1", "patch-2", impl.ConclusionRelease, "stale note"); !errors.Is(err, impl.ErrManualDigest) {
		t.Fatalf("stale digest manual error = %v, want ErrManualDigest", err)
	}
}

func TestWithdrawProofFallsBackToInsufficient(t *testing.T) {
	g := newGate()
	addArtifact(t, g, "art-1", "sha-1")
	packager := addPackagerProof(t, g, "art-1", "patch-4", "sha-1")
	addBuildProof(t, g, "art-1", "patch-4", "sha-1")
	withdrawn, err := g.WithdrawProof(packager.ID)
	if err != nil {
		t.Fatalf("WithdrawProof failed: %v", err)
	}
	if withdrawn.State != impl.ProofWithdrawn {
		t.Fatalf("withdrawn proof = %+v, want withdrawn", withdrawn)
	}
	verdict, err := g.Evaluate("art-1")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Decision != impl.DecisionInsufficient {
		t.Fatalf("verdict after withdrawal = %+v, want insufficient", verdict)
	}
	again, err := g.WithdrawProof(packager.ID)
	if err != nil {
		t.Fatalf("second WithdrawProof failed: %v", err)
	}
	if again.Seq != withdrawn.Seq || again.State != impl.ProofWithdrawn {
		t.Fatalf("second withdrawal = %+v, want the first record", again)
	}
}

func TestProofReplacementSupersedesSameSource(t *testing.T) {
	g := newGate()
	addArtifact(t, g, "art-1", "sha-1")
	addPackagerProof(t, g, "art-1", "patch-1", "sha-1")
	addBuildProof(t, g, "art-1", "patch-1", "sha-1")
	addPackagerProof(t, g, "art-1", "patch-2", "sha-1")
	verdict, err := g.Evaluate("art-1")
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Decision != impl.DecisionPendingManual {
		t.Fatalf("verdict after replacement = %+v, want pending_manual", verdict)
	}
	evidence := g.Evidence("art-1")
	if len(evidence) != 3 {
		t.Fatalf("evidence = %d records, want 3", len(evidence))
	}
	if evidence[0].Source != impl.SourcePackager || evidence[0].State != impl.ProofSuperseded {
		t.Fatalf("first packager proof = %+v, want superseded", evidence[0])
	}
	if evidence[2].State != impl.ProofActive || evidence[2].PatchID != "patch-2" {
		t.Fatalf("replacement proof = %+v, want active patch-2", evidence[2])
	}
}

func TestConcurrentProofSubmissionSingleRecord(t *testing.T) {
	g := newGate()
	addArtifact(t, g, "art-1", "sha-1")
	const workers = 16
	var wg sync.WaitGroup
	ids := make(chan string, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			proof, err := g.SubmitPackagerProof("art-1", "patch-9", "sha-1")
			ids <- proof.ID
			errs <- err
		}()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent proof submission failed: %v", err)
		}
	}
	first := ""
	for id := range ids {
		if first == "" {
			first = id
			continue
		}
		if id != first {
			t.Fatalf("concurrent proof ids = %q and %q, want one record", first, id)
		}
	}
	evidence := g.Evidence("art-1")
	if len(evidence) != 1 || evidence[0].State != impl.ProofActive {
		t.Fatalf("evidence = %+v, want one active proof", evidence)
	}
}

func TestConcurrentEvaluateSameVerdict(t *testing.T) {
	g := newGate()
	addArtifact(t, g, "art-1", "sha-1")
	addPackagerProof(t, g, "art-1", "patch-7", "sha-1")
	addBuildProof(t, g, "art-1", "patch-7", "sha-1")
	const workers = 12
	var wg sync.WaitGroup
	verdicts := make(chan impl.Verdict, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := g.Evaluate("art-1")
			verdicts <- verdict
			errs <- err
		}()
	}
	wg.Wait()
	close(verdicts)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Evaluate failed: %v", err)
		}
	}
	for verdict := range verdicts {
		if verdict.Decision != impl.DecisionProven || verdict.PatchID != "patch-7" {
			t.Fatalf("concurrent verdict = %+v, want proven patch-7", verdict)
		}
	}
	if evidence := g.Evidence("art-1"); len(evidence) != 2 {
		t.Fatalf("evidence after concurrent evaluation = %d, want 2", len(evidence))
	}
}

func TestSnapshotRestoreKeepsVerdict(t *testing.T) {
	g := newGate()
	addArtifact(t, g, "art-1", "sha-1")
	addPackagerProof(t, g, "art-1", "patch-1", "sha-1")
	addBuildProof(t, g, "art-1", "patch-2", "sha-1")
	if _, err := g.SubmitManualConclusion("art-1", "sha-1", "patch-2", impl.ConclusionRelease, "build manifest reviewed"); err != nil {
		t.Fatalf("SubmitManualConclusion failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	verdict, err := restored.Evaluate("art-1")
	if err != nil {
		t.Fatalf("Evaluate after restore failed: %v", err)
	}
	if verdict.Decision != impl.DecisionProven || verdict.AuthoritativeSource != impl.SourceManual {
		t.Fatalf("restored verdict = %+v, want manual release", verdict)
	}
	status, ok := restored.Status("art-1")
	if !ok || !status.ManualApplied || status.Generation != 1 {
		t.Fatalf("restored status = %+v, %v; want manual applied at generation 1", status, ok)
	}
	if err := restored.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	verdict, err = restored.Evaluate("art-1")
	if err != nil || verdict.Decision != impl.DecisionProven {
		t.Fatalf("verdict after bad restore = %+v, %v; want unchanged", verdict, err)
	}
}

func TestUnknownArtifactOperations(t *testing.T) {
	g := newGate()
	if _, err := g.Evaluate("art-missing"); !errors.Is(err, impl.ErrArtifactNotFound) {
		t.Fatalf("Evaluate unknown error = %v, want ErrArtifactNotFound", err)
	}
	if _, ok := g.Status("art-missing"); ok {
		t.Fatal("Status(art-missing) reported found")
	}
	if evidence := g.Evidence("art-missing"); len(evidence) != 0 {
		t.Fatalf("evidence for unknown artifact = %+v, want empty", evidence)
	}
	if _, err := g.RebuildArtifact("art-missing", "sha-1"); !errors.Is(err, impl.ErrArtifactNotFound) {
		t.Fatalf("RebuildArtifact unknown error = %v, want ErrArtifactNotFound", err)
	}
	if _, err := g.SubmitPackagerProof("art-missing", "patch-1", "sha-1"); !errors.Is(err, impl.ErrArtifactNotFound) {
		t.Fatalf("SubmitPackagerProof unknown error = %v, want ErrArtifactNotFound", err)
	}
	if _, err := g.SubmitManualConclusion("art-missing", "sha-1", "patch-1", impl.ConclusionRelease, "note"); !errors.Is(err, impl.ErrArtifactNotFound) {
		t.Fatalf("SubmitManualConclusion unknown error = %v, want ErrArtifactNotFound", err)
	}
	if _, err := g.WithdrawProof("proof-missing"); !errors.Is(err, impl.ErrProofNotFound) {
		t.Fatalf("WithdrawProof unknown error = %v, want ErrProofNotFound", err)
	}
}

func TestEvidenceOrderAndRebuildGenerations(t *testing.T) {
	g := newGate()
	addArtifact(t, g, "art-1", "sha-1")
	addBuildProof(t, g, "art-1", "patch-1", "sha-1")
	addPackagerProof(t, g, "art-1", "patch-1", "sha-1")
	evidence := g.Evidence("art-1")
	if len(evidence) != 2 {
		t.Fatalf("evidence = %d records, want 2", len(evidence))
	}
	if evidence[0].Source != impl.SourceBuild || evidence[1].Source != impl.SourcePackager {
		t.Fatalf("evidence order = %q then %q, want submission order", evidence[0].Source, evidence[1].Source)
	}
	first, err := g.RebuildArtifact("art-1", "sha-2")
	if err != nil {
		t.Fatalf("first rebuild failed: %v", err)
	}
	second, err := g.RebuildArtifact("art-1", "sha-3")
	if err != nil {
		t.Fatalf("second rebuild failed: %v", err)
	}
	if first.Generation != 2 || second.Generation != 3 {
		t.Fatalf("generations = %d then %d, want 2 then 3", first.Generation, second.Generation)
	}
	for _, proof := range g.Evidence("art-1") {
		if proof.State != impl.ProofVoid {
			t.Fatalf("proof after rebuilds = %+v, want void", proof)
		}
	}
}
