package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-13"
)

const (
	patchA    = "sha256:patch-a"
	patchB    = "sha256:patch-b"
	suiteA    = "suite-r1"
	suiteB    = "suite-r2"
	artifactA = "sha256:artifact-a"
)

func newAttestor(maxInstances, maxEvidence int) *impl.FixRegressionAttestor {
	return impl.NewFixRegressionAttestor(impl.AttestorConfig{
		MaxInstances:           maxInstances,
		MaxEvidencePerInstance: maxEvidence,
	})
}

func mustOpen(t *testing.T, a *impl.FixRegressionAttestor, id, patch string) impl.Instance {
	t.Helper()
	inst, err := a.OpenInstance(id, patch)
	if err != nil {
		t.Fatalf("OpenInstance(%q) failed: %v", id, err)
	}
	return inst
}

func mustPending(t *testing.T, a *impl.FixRegressionAttestor, id string) {
	t.Helper()
	if _, err := a.BeginVerification(id); err != nil {
		t.Fatalf("BeginVerification(%q) failed: %v", id, err)
	}
}

func preparePending(t *testing.T, a *impl.FixRegressionAttestor, id string) {
	t.Helper()
	mustOpen(t, a, id, patchA)
	if _, err := a.SetSuiteRevision(id, suiteA); err != nil {
		t.Fatalf("SetSuiteRevision failed: %v", err)
	}
	if _, err := a.SetArtifactDigest(id, artifactA); err != nil {
		t.Fatalf("SetArtifactDigest failed: %v", err)
	}
	mustPending(t, a, id)
}

func passEvidence() impl.Evidence {
	return impl.Evidence{
		PatchDigest:    patchA,
		SuiteRevision:  suiteA,
		ArtifactDigest: artifactA,
		Passed:         true,
		Detail:         "all regression cases green",
	}
}

func failEvidence() impl.Evidence {
	return impl.Evidence{
		PatchDigest:    patchA,
		SuiteRevision:  suiteA,
		ArtifactDigest: artifactA,
		Passed:         false,
		Detail:         "regression detail retained",
	}
}

func mustSubmit(t *testing.T, a *impl.FixRegressionAttestor, id, key string, ev impl.Evidence) impl.Verdict {
	t.Helper()
	verdict, err := a.SubmitEvidence(id, key, ev)
	if err != nil {
		t.Fatalf("SubmitEvidence(%q, %q) failed: %v", id, key, err)
	}
	return verdict
}

func TestOpenInstanceValidationAndLimit(t *testing.T) {
	a := newAttestor(1, 4)
	if _, err := a.OpenInstance(" ", patchA); !errors.Is(err, impl.ErrInvalidInstance) {
		t.Fatalf("blank id error = %v, want ErrInvalidInstance", err)
	}
	if _, err := a.OpenInstance("i-1", " "); !errors.Is(err, impl.ErrInvalidDigest) {
		t.Fatalf("blank patch error = %v, want ErrInvalidDigest", err)
	}
	inst := mustOpen(t, a, "i-1", patchA)
	if inst.State != impl.StateOpen || inst.PatchDigest != patchA {
		t.Fatalf("opened instance = %+v, want open with patch digest", inst)
	}
	if _, err := a.OpenInstance("i-1", patchA); !errors.Is(err, impl.ErrInstanceExists) {
		t.Fatalf("duplicate instance error = %v, want ErrInstanceExists", err)
	}
	if _, err := a.OpenInstance("i-2", patchA); !errors.Is(err, impl.ErrInstanceLimit) {
		t.Fatalf("instance limit error = %v, want ErrInstanceLimit", err)
	}
}

func TestBeginVerificationStateMachine(t *testing.T) {
	a := newAttestor(4, 4)
	mustOpen(t, a, "i-1", patchA)
	if _, err := a.BeginVerification("missing"); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("unknown begin error = %v, want ErrInstanceNotFound", err)
	}
	inst, err := a.BeginVerification("i-1")
	if err != nil || inst.State != impl.StatePending {
		t.Fatalf("first begin = %+v, %v; want pending", inst, err)
	}
	again, err := a.BeginVerification("i-1")
	if err != nil || again.State != impl.StatePending {
		t.Fatalf("repeated begin = %+v, %v; want pending", again, err)
	}
	preparePending(t, a, "i-2")
	mustSubmit(t, a, "i-2", "pass-key", passEvidence())
	if _, err := a.BeginVerification("i-2"); !errors.Is(err, impl.ErrInstanceState) {
		t.Fatalf("begin verified error = %v, want ErrInstanceState", err)
	}
}

func TestSubmitRequiresPendingAndKnownInstance(t *testing.T) {
	a := newAttestor(4, 4)
	mustOpen(t, a, "i-1", patchA)
	if _, err := a.SetSuiteRevision("i-1", suiteA); err != nil {
		t.Fatalf("SetSuiteRevision failed: %v", err)
	}
	if _, err := a.SetArtifactDigest("i-1", artifactA); err != nil {
		t.Fatalf("SetArtifactDigest failed: %v", err)
	}
	if _, err := a.SubmitEvidence("i-1", "early", passEvidence()); !errors.Is(err, impl.ErrInstanceState) {
		t.Fatalf("submit on open error = %v, want ErrInstanceState", err)
	}
	if _, err := a.SubmitEvidence("missing", "early", passEvidence()); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("submit unknown error = %v, want ErrInstanceNotFound", err)
	}
}

func TestPassingEvidenceVerifiesAndBindsDigests(t *testing.T) {
	a := newAttestor(4, 4)
	preparePending(t, a, "i-1")
	verdict := mustSubmit(t, a, "i-1", "pass-1", passEvidence())
	if !verdict.Accepted || verdict.State != impl.StateVerified || verdict.Reason != impl.ReasonPassed {
		t.Fatalf("verdict = %+v, want accepted verified pass", verdict)
	}
	conclusion, ok := a.Conclusion("i-1")
	if !ok || !conclusion.Valid || !conclusion.Passed {
		t.Fatalf("conclusion = %+v, %v; want valid pass", conclusion, ok)
	}
	if conclusion.PatchDigest != patchA || conclusion.SuiteRevision != suiteA || conclusion.ArtifactDigest != artifactA {
		t.Fatalf("conclusion digests = %+v, want all three bound", conclusion)
	}
	inst, ok := a.InstanceOf("i-1")
	if !ok || inst.State != impl.StateVerified || inst.Conclusions != 1 {
		t.Fatalf("instance = %+v, %v; want verified with one conclusion", inst, ok)
	}
}

func TestDigestMismatchRejected(t *testing.T) {
	a := newAttestor(4, 4)
	preparePending(t, a, "i-1")
	wrongPatch := passEvidence()
	wrongPatch.PatchDigest = patchB
	if _, err := a.SubmitEvidence("i-1", "k-patch", wrongPatch); !errors.Is(err, impl.ErrEvidenceMismatch) {
		t.Fatalf("wrong patch error = %v, want ErrEvidenceMismatch", err)
	}
	wrongSuite := passEvidence()
	wrongSuite.SuiteRevision = suiteB
	if _, err := a.SubmitEvidence("i-1", "k-suite", wrongSuite); !errors.Is(err, impl.ErrEvidenceMismatch) {
		t.Fatalf("wrong suite error = %v, want ErrEvidenceMismatch", err)
	}
	wrongArtifact := passEvidence()
	wrongArtifact.ArtifactDigest = ""
	if _, err := a.SubmitEvidence("i-1", "k-artifact", wrongArtifact); !errors.Is(err, impl.ErrEvidenceMismatch) {
		t.Fatalf("empty artifact error = %v, want ErrEvidenceMismatch", err)
	}
	if got := len(a.History("i-1")); got != 0 {
		t.Fatalf("history = %d, want 0 after mismatches", got)
	}
	inst, _ := a.InstanceOf("i-1")
	if inst.State != impl.StatePending {
		t.Fatalf("instance state = %q, want pending", inst.State)
	}
}

func TestSuiteRevisionChangeInvalidatesConclusion(t *testing.T) {
	a := newAttestor(4, 4)
	preparePending(t, a, "i-1")
	mustSubmit(t, a, "i-1", "pass-1", passEvidence())
	inst, err := a.SetSuiteRevision("i-1", suiteB)
	if err != nil {
		t.Fatalf("SetSuiteRevision failed: %v", err)
	}
	if inst.State != impl.StatePending || inst.SuiteRevision != suiteB {
		t.Fatalf("instance after suite change = %+v, want pending with new revision", inst)
	}
	history := a.History("i-1")
	if len(history) != 1 || history[0].Valid || history[0].InvalidReason != impl.ReasonSuiteChanged {
		t.Fatalf("history after suite change = %+v, want invalidated pass", history)
	}
	if _, ok := a.Conclusion("i-1"); ok {
		t.Fatalf("Conclusion after suite change = valid, want none")
	}
}

func TestArtifactDigestChangeInvalidatesConclusion(t *testing.T) {
	a := newAttestor(4, 4)
	preparePending(t, a, "i-1")
	mustSubmit(t, a, "i-1", "pass-1", passEvidence())
	inst, err := a.SetArtifactDigest("i-1", "sha256:artifact-b")
	if err != nil {
		t.Fatalf("SetArtifactDigest failed: %v", err)
	}
	if inst.State != impl.StatePending {
		t.Fatalf("instance after artifact change = %+v, want pending", inst)
	}
	history := a.History("i-1")
	if len(history) != 1 || history[0].Valid || history[0].InvalidReason != impl.ReasonArtifactChanged {
		t.Fatalf("history after artifact change = %+v, want invalidated pass", history)
	}
}

func TestSameDigestSetIsNoOp(t *testing.T) {
	a := newAttestor(4, 4)
	preparePending(t, a, "i-1")
	mustSubmit(t, a, "i-1", "pass-1", passEvidence())
	for _, set := range []func() (impl.Instance, error){
		func() (impl.Instance, error) { return a.SetSuiteRevision("i-1", suiteA) },
		func() (impl.Instance, error) { return a.SetArtifactDigest("i-1", artifactA) },
		func() (impl.Instance, error) { return a.SetPatchDigest("i-1", patchA) },
	} {
		inst, err := set()
		if err != nil {
			t.Fatalf("same digest set failed: %v", err)
		}
		if inst.State != impl.StateVerified {
			t.Fatalf("state after same digest = %q, want verified", inst.State)
		}
	}
	if conclusion, ok := a.Conclusion("i-1"); !ok || !conclusion.Valid {
		t.Fatalf("conclusion after same digest = %+v, %v; want still valid", conclusion, ok)
	}
}

func TestFailingEvidenceReopensAndKeepsEvidence(t *testing.T) {
	a := newAttestor(4, 4)
	preparePending(t, a, "i-1")
	verdict := mustSubmit(t, a, "i-1", "fail-1", failEvidence())
	if !verdict.Accepted || verdict.State != impl.StateOpen || verdict.Reason != impl.ReasonRegressionFailed {
		t.Fatalf("failure verdict = %+v, want accepted reopen", verdict)
	}
	failures := a.FailedEvidence("i-1")
	if len(failures) != 1 || failures[0].Detail != "regression detail retained" || failures[0].Passed {
		t.Fatalf("failed evidence = %+v, want retained failing detail", failures)
	}
	history := a.History("i-1")
	if len(history) != 1 || history[0].Passed || history[0].Valid {
		t.Fatalf("history after failure = %+v, want one failing conclusion", history)
	}
	if inst, _ := a.InstanceOf("i-1"); inst.State != impl.StateOpen {
		t.Fatalf("instance state = %q, want open", inst.State)
	}
	if _, err := a.BeginVerification("i-1"); err != nil {
		t.Fatalf("BeginVerification after failure failed: %v", err)
	}
}

func TestPassHistoryPreservedAfterReopen(t *testing.T) {
	a := newAttestor(4, 4)
	preparePending(t, a, "i-1")
	mustSubmit(t, a, "i-1", "pass-1", passEvidence())
	if _, err := a.SetPatchDigest("i-1", patchB); err != nil {
		t.Fatalf("SetPatchDigest failed: %v", err)
	}
	failed := failEvidence()
	failed.PatchDigest = patchB
	mustSubmit(t, a, "i-1", "fail-2", failed)
	history := a.History("i-1")
	if len(history) != 2 {
		t.Fatalf("history = %d, want pass and failure retained", len(history))
	}
	if history[0].Passed != true || history[0].Valid || history[0].InvalidReason != impl.ReasonPatchChanged {
		t.Fatalf("pass history = %+v, want invalidated pass retained", history[0])
	}
	if history[1].Passed || history[1].Valid {
		t.Fatalf("failure history = %+v, want failing conclusion", history[1])
	}
	if got := len(a.FailedEvidence("i-1")); got != 1 {
		t.Fatalf("failed evidence = %d, want 1", got)
	}
	if _, ok := a.Conclusion("i-1"); ok {
		t.Fatalf("Conclusion = valid, want none after reopen")
	}
}

func TestEvidenceKeyIdempotencyAndConflict(t *testing.T) {
	a := newAttestor(4, 8)
	preparePending(t, a, "i-1")
	first := mustSubmit(t, a, "i-1", "key-1", passEvidence())
	replay := mustSubmit(t, a, "i-1", "key-1", passEvidence())
	if replay.ConclusionSeq != first.ConclusionSeq || replay.State != first.State {
		t.Fatalf("replay = %+v, want original %+v", replay, first)
	}
	if got := len(a.History("i-1")); got != 1 {
		t.Fatalf("history after replay = %d, want 1", got)
	}
	changed := passEvidence()
	changed.Detail = "different detail"
	if _, err := a.SubmitEvidence("i-1", "key-1", changed); !errors.Is(err, impl.ErrEvidenceConflict) {
		t.Fatalf("key conflict error = %v, want ErrEvidenceConflict", err)
	}
	if _, err := a.SubmitEvidence("i-1", "key-2", passEvidence()); !errors.Is(err, impl.ErrInstanceState) {
		t.Fatalf("new key on verified error = %v, want ErrInstanceState", err)
	}
}

func TestEvidenceLimit(t *testing.T) {
	a := newAttestor(4, 2)
	preparePending(t, a, "i-1")
	mustSubmit(t, a, "i-1", "fail-1", failEvidence())
	mustPending(t, a, "i-1")
	mustSubmit(t, a, "i-1", "fail-2", failEvidence())
	mustPending(t, a, "i-1")
	if _, err := a.SubmitEvidence("i-1", "fail-3", failEvidence()); !errors.Is(err, impl.ErrEvidenceLimit) {
		t.Fatalf("evidence limit error = %v, want ErrEvidenceLimit", err)
	}
	if got := len(a.History("i-1")); got != 2 {
		t.Fatalf("history = %d, want 2", got)
	}
}

func TestUnknownInstanceErrors(t *testing.T) {
	a := newAttestor(4, 4)
	if _, err := a.SetPatchDigest("missing", patchA); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("set patch unknown error = %v, want ErrInstanceNotFound", err)
	}
	if _, err := a.SetSuiteRevision("missing", suiteA); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("set suite unknown error = %v, want ErrInstanceNotFound", err)
	}
	if _, err := a.SetArtifactDigest("missing", artifactA); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("set artifact unknown error = %v, want ErrInstanceNotFound", err)
	}
	if _, ok := a.InstanceOf("missing"); ok {
		t.Fatalf("InstanceOf(missing) = found, want missing")
	}
	if history := a.History("missing"); history != nil {
		t.Fatalf("History(missing) = %+v, want nil", history)
	}
	if failures := a.FailedEvidence("missing"); failures != nil {
		t.Fatalf("FailedEvidence(missing) = %+v, want nil", failures)
	}
	if _, ok := a.Conclusion("missing"); ok {
		t.Fatalf("Conclusion(missing) = found, want missing")
	}
	mustOpen(t, a, "i-1", patchA)
	if _, err := a.SetPatchDigest("i-1", ""); !errors.Is(err, impl.ErrInvalidDigest) {
		t.Fatalf("blank patch error = %v, want ErrInvalidDigest", err)
	}
}

func TestSnapshotRestorePreservesConclusions(t *testing.T) {
	a := newAttestor(4, 4)
	preparePending(t, a, "i-1")
	pass := mustSubmit(t, a, "i-1", "pass-1", passEvidence())
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAttestor(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	inst, ok := restored.InstanceOf("i-1")
	if !ok || inst.State != impl.StateVerified || inst.Conclusions != 1 {
		t.Fatalf("restored instance = %+v, %v; want verified", inst, ok)
	}
	conclusion, ok := restored.Conclusion("i-1")
	if !ok || conclusion.Seq != pass.ConclusionSeq || !conclusion.Valid {
		t.Fatalf("restored conclusion = %+v, %v; want valid seq %d", conclusion, ok, pass.ConclusionSeq)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Conclusion("i-1"); !ok {
		t.Fatalf("conclusion lost after bad restore")
	}
	if _, err := restored.SetSuiteRevision("i-1", suiteB); err != nil {
		t.Fatalf("suite change after restore failed: %v", err)
	}
	if _, ok := restored.Conclusion("i-1"); ok {
		t.Fatalf("conclusion still valid after suite change, want invalidated")
	}
}

func TestConcurrentSubmitSameKeySingleConclusion(t *testing.T) {
	a := newAttestor(4, 8)
	preparePending(t, a, "i-1")
	const workers = 32
	var wg sync.WaitGroup
	verdicts := make(chan impl.Verdict, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := a.SubmitEvidence("i-1", "shared-key", passEvidence())
			verdicts <- verdict
			errs <- err
		}()
	}
	wg.Wait()
	close(verdicts)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent SubmitEvidence failed: %v", err)
		}
	}
	var seq uint64
	for verdict := range verdicts {
		if seq == 0 {
			seq = verdict.ConclusionSeq
		}
		if verdict.ConclusionSeq != seq || verdict.State != impl.StateVerified {
			t.Fatalf("concurrent verdict = %+v, want same conclusion seq", verdict)
		}
	}
	if got := len(a.History("i-1")); got != 1 {
		t.Fatalf("history = %d, want exactly one conclusion", got)
	}
}
