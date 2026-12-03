package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-04"
)

func newBinder() *impl.SbomSubjectBinder {
	return impl.NewSbomSubjectBinder()
}

func registerArtifact(t *testing.T, b *impl.SbomSubjectBinder, artifactID, digest string) impl.Artifact {
	t.Helper()
	artifact, err := b.RegisterArtifact(artifactID, digest)
	if err != nil {
		t.Fatalf("RegisterArtifact(%q, %q) failed: %v", artifactID, digest, err)
	}
	return artifact
}

func submitSBOM(t *testing.T, b *impl.SbomSubjectBinder, sbomID, artifactID string, subjects []string, generation int, components []string) impl.Binding {
	t.Helper()
	binding, err := b.SubmitSBOM(sbomID, artifactID, subjects, generation, components)
	if err != nil {
		t.Fatalf("SubmitSBOM(%q, %q, %v, %d) failed: %v", sbomID, artifactID, subjects, generation, err)
	}
	return binding
}

func TestRegisterArtifactValidation(t *testing.T) {
	b := newBinder()
	if _, err := b.RegisterArtifact("  ", "sha256:aa"); !errors.Is(err, impl.ErrInvalidArtifact) {
		t.Fatalf("blank artifact error = %v, want ErrInvalidArtifact", err)
	}
	if _, err := b.RegisterArtifact("svc", " "); !errors.Is(err, impl.ErrInvalidArtifact) {
		t.Fatalf("blank digest error = %v, want ErrInvalidArtifact", err)
	}
	artifact := registerArtifact(t, b, "svc", "sha256:aa")
	if artifact.Epoch != 1 || artifact.Digest != "sha256:aa" {
		t.Fatalf("artifact = %+v, want epoch 1 with digest", artifact)
	}
	if _, err := b.RegisterArtifact("svc", "sha256:bb"); !errors.Is(err, impl.ErrArtifactExists) {
		t.Fatalf("duplicate artifact error = %v, want ErrArtifactExists", err)
	}
	if got, ok := b.ArtifactState("svc"); !ok || got.Epoch != 1 {
		t.Fatalf("ArtifactState(svc) = %+v, %v; want epoch 1", got, ok)
	}
	if _, ok := b.ArtifactState("other"); ok {
		t.Fatalf("ArtifactState(other) found, want missing")
	}
}

func TestRebuildArtifactValidation(t *testing.T) {
	b := newBinder()
	if _, err := b.RebuildArtifact("svc", "sha256:bb"); !errors.Is(err, impl.ErrArtifactNotFound) {
		t.Fatalf("rebuild unknown error = %v, want ErrArtifactNotFound", err)
	}
	registerArtifact(t, b, "svc", "sha256:aa")
	if _, err := b.RebuildArtifact("svc", " "); !errors.Is(err, impl.ErrInvalidDigest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidDigest", err)
	}
	if _, err := b.RebuildArtifact("svc", "sha256:aa"); !errors.Is(err, impl.ErrSameDigest) {
		t.Fatalf("same digest error = %v, want ErrSameDigest", err)
	}
	rebuilt := registerArtifactRebuild(t, b, "svc", "sha256:bb")
	if rebuilt.Epoch != 2 || rebuilt.Digest != "sha256:bb" {
		t.Fatalf("rebuilt artifact = %+v, want epoch 2 with new digest", rebuilt)
	}
}

func registerArtifactRebuild(t *testing.T, b *impl.SbomSubjectBinder, artifactID, digest string) impl.Artifact {
	t.Helper()
	artifact, err := b.RebuildArtifact(artifactID, digest)
	if err != nil {
		t.Fatalf("RebuildArtifact(%q, %q) failed: %v", artifactID, digest, err)
	}
	return artifact
}

func TestRebuildMovesBindingsToHistory(t *testing.T) {
	b := newBinder()
	registerArtifact(t, b, "svc", "sha256:aa")
	submitSBOM(t, b, "sbom-1", "svc", []string{"sha256:aa"}, 1, []string{"lib-a"})
	if _, ok := b.CurrentBinding("svc"); !ok {
		t.Fatalf("CurrentBinding(svc) missing before rebuild")
	}
	registerArtifactRebuild(t, b, "svc", "sha256:bb")
	if _, ok := b.CurrentBinding("svc"); ok {
		t.Fatalf("CurrentBinding(svc) still present after rebuild")
	}
	history := b.History("svc")
	if len(history) != 1 || history[0].SBOMID != "sbom-1" || history[0].State != impl.BindingHistorical {
		t.Fatalf("history = %+v, want sbom-1 historical", history)
	}
	binding, ok := b.BindingState("sbom-1")
	if !ok || binding.State != impl.BindingHistorical {
		t.Fatalf("BindingState(sbom-1) = %+v, %v; want historical", binding, ok)
	}
}

func TestSubmitMatchingDigestBecomesActive(t *testing.T) {
	b := newBinder()
	registerArtifact(t, b, "svc", "sha256:aa")
	binding := submitSBOM(t, b, "sbom-1", "svc", []string{"sha256:aa"}, 1, []string{"lib-a", "lib-b"})
	if binding.State != impl.BindingActive || binding.Primary != "sha256:aa" || binding.Epoch != 1 {
		t.Fatalf("binding = %+v, want active primary sha256:aa at epoch 1", binding)
	}
	current, ok := b.CurrentBinding("svc")
	if !ok || current.SBOMID != "sbom-1" {
		t.Fatalf("CurrentBinding(svc) = %+v, %v; want sbom-1", current, ok)
	}
}

func TestSubmitMismatchedDigestIsPending(t *testing.T) {
	b := newBinder()
	registerArtifact(t, b, "svc", "sha256:aa")
	binding := submitSBOM(t, b, "sbom-1", "svc", []string{"sha256:cc"}, 1, []string{"lib-a"})
	if binding.State != impl.BindingPending {
		t.Fatalf("binding state = %q, want pending", binding.State)
	}
	if _, ok := b.CurrentBinding("svc"); ok {
		t.Fatalf("CurrentBinding(svc) found for pending binding")
	}
	pending := b.PendingBindings()
	if len(pending) != 1 || pending[0].SBOMID != "sbom-1" {
		t.Fatalf("pending = %+v, want sbom-1", pending)
	}
}

func TestHigherGenerationWins(t *testing.T) {
	b := newBinder()
	registerArtifact(t, b, "svc", "sha256:aa")
	submitSBOM(t, b, "sbom-1", "svc", []string{"sha256:aa"}, 1, []string{"lib-a"})
	second := submitSBOM(t, b, "sbom-2", "svc", []string{"sha256:aa"}, 2, []string{"lib-b"})
	if second.State != impl.BindingActive {
		t.Fatalf("second binding = %+v, want active", second)
	}
	first, ok := b.BindingState("sbom-1")
	if !ok || first.State != impl.BindingSuperseded {
		t.Fatalf("first binding = %+v, %v; want superseded", first, ok)
	}
	current, ok := b.CurrentBinding("svc")
	if !ok || current.SBOMID != "sbom-2" {
		t.Fatalf("current binding = %+v, %v; want sbom-2", current, ok)
	}
}

func TestLowerGenerationIsSupersededImmediately(t *testing.T) {
	b := newBinder()
	registerArtifact(t, b, "svc", "sha256:aa")
	submitSBOM(t, b, "sbom-high", "svc", []string{"sha256:aa"}, 5, []string{"lib-a"})
	low := submitSBOM(t, b, "sbom-low", "svc", []string{"sha256:aa"}, 3, []string{"lib-b"})
	if low.State != impl.BindingSuperseded {
		t.Fatalf("low generation binding = %+v, want superseded", low)
	}
	current, ok := b.CurrentBinding("svc")
	if !ok || current.SBOMID != "sbom-high" {
		t.Fatalf("current binding = %+v, %v; want sbom-high", current, ok)
	}
}

func TestGenerationConflictRejected(t *testing.T) {
	b := newBinder()
	registerArtifact(t, b, "svc", "sha256:aa")
	submitSBOM(t, b, "sbom-1", "svc", []string{"sha256:aa"}, 2, []string{"lib-a"})
	if _, err := b.SubmitSBOM("sbom-2", "svc", []string{"sha256:cc"}, 2, nil); !errors.Is(err, impl.ErrGenerationConflict) {
		t.Fatalf("conflicting generation error = %v, want ErrGenerationConflict", err)
	}
	if _, err := b.SubmitSBOM("sbom-1", "svc", []string{"sha256:aa"}, 3, nil); !errors.Is(err, impl.ErrGenerationConflict) {
		t.Fatalf("resubmit with new generation error = %v, want ErrGenerationConflict", err)
	}
}

func TestIdempotentResubmit(t *testing.T) {
	b := newBinder()
	registerArtifact(t, b, "svc", "sha256:aa")
	first := submitSBOM(t, b, "sbom-1", "svc", []string{"sha256:aa"}, 1, []string{"lib-a"})
	again := submitSBOM(t, b, "sbom-1", "svc", []string{"sha256:aa"}, 1, []string{"lib-a"})
	if again.SBOMID != first.SBOMID || again.State != first.State || again.Generation != first.Generation {
		t.Fatalf("resubmit = %+v, want %+v", again, first)
	}
	other := submitSBOM(t, b, "sbom-other", "svc", []string{"sha256:aa"}, 1, []string{"lib-a"})
	if other.SBOMID != first.SBOMID {
		t.Fatalf("same generation submit = %+v, want existing %+v", other, first)
	}
	if _, ok := b.BindingState("sbom-other"); ok {
		t.Fatalf("BindingState(sbom-other) found, want only the first binding")
	}
}

func TestCurrentComponentsFollowBinding(t *testing.T) {
	b := newBinder()
	registerArtifact(t, b, "svc", "sha256:aa")
	submitSBOM(t, b, "sbom-1", "svc", []string{"sha256:aa"}, 1, []string{"lib-a", "lib-b"})
	components, ok := b.CurrentComponents("svc")
	if !ok || len(components) != 2 || components[0] != "lib-a" || components[1] != "lib-b" {
		t.Fatalf("components = %v, %v; want [lib-a lib-b]", components, ok)
	}
	registerArtifactRebuild(t, b, "svc", "sha256:bb")
	if _, ok := b.CurrentComponents("svc"); ok {
		t.Fatalf("components after rebuild still present")
	}
}

func TestHistoryOrderedByGeneration(t *testing.T) {
	b := newBinder()
	registerArtifact(t, b, "svc", "sha256:aa")
	submitSBOM(t, b, "sbom-1", "svc", []string{"sha256:aa"}, 1, []string{"lib-a"})
	submitSBOM(t, b, "sbom-2", "svc", []string{"sha256:aa"}, 2, []string{"lib-b"})
	registerArtifactRebuild(t, b, "svc", "sha256:bb")
	history := b.History("svc")
	if len(history) != 2 {
		t.Fatalf("history = %+v, want two entries", history)
	}
	if history[0].SBOMID != "sbom-2" || history[1].SBOMID != "sbom-1" {
		t.Fatalf("history order = %v, want sbom-2 then sbom-1", []string{history[0].SBOMID, history[1].SBOMID})
	}
	for _, entry := range history {
		if entry.State != impl.BindingHistorical {
			t.Fatalf("history entry = %+v, want historical", entry)
		}
	}
}

func TestPendingBindingsSortedByArtifact(t *testing.T) {
	b := newBinder()
	registerArtifact(t, b, "svc-a", "sha256:aa")
	registerArtifact(t, b, "svc-b", "sha256:bb")
	submitSBOM(t, b, "sbom-b", "svc-b", []string{"sha256:cc"}, 1, nil)
	submitSBOM(t, b, "sbom-a", "svc-a", []string{"sha256:dd"}, 1, nil)
	pending := b.PendingBindings()
	if len(pending) != 2 {
		t.Fatalf("pending = %+v, want two entries", pending)
	}
	if pending[0].SBOMID != "sbom-a" || pending[1].SBOMID != "sbom-b" {
		t.Fatalf("pending order = %v, want sbom-a then sbom-b", []string{pending[0].SBOMID, pending[1].SBOMID})
	}
}

func TestConcurrentSubmitSameGeneration(t *testing.T) {
	b := newBinder()
	registerArtifact(t, b, "svc", "sha256:aa")
	const workers = 12
	var wg sync.WaitGroup
	results := make([]impl.Binding, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = b.SubmitSBOM(
				fmt.Sprintf("sbom-%02d", idx),
				"svc",
				[]string{"sha256:aa"},
				1,
				[]string{"lib-a"},
			)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if results[i].SBOMID != results[0].SBOMID {
			t.Fatalf("worker %d binding = %q, want %q", i, results[i].SBOMID, results[0].SBOMID)
		}
	}
	current, ok := b.CurrentBinding("svc")
	if !ok || current.SBOMID != results[0].SBOMID {
		t.Fatalf("current binding = %+v, %v; want single winner %q", current, ok, results[0].SBOMID)
	}
}

func TestSnapshotRestoreKeepsBindings(t *testing.T) {
	b := newBinder()
	registerArtifact(t, b, "svc", "sha256:aa")
	registerArtifact(t, b, "other", "sha256:bb")
	submitSBOM(t, b, "sbom-1", "svc", []string{"sha256:aa"}, 2, []string{"lib-a", "lib-b"})
	submitSBOM(t, b, "sbom-pending", "other", []string{"sha256:cc"}, 1, []string{"lib-c"})
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBinder()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	current, ok := restored.CurrentBinding("svc")
	if !ok || current.SBOMID != "sbom-1" || current.Generation != 2 {
		t.Fatalf("restored current = %+v, %v; want sbom-1 generation 2", current, ok)
	}
	components, ok := restored.CurrentComponents("svc")
	if !ok || len(components) != 2 || components[1] != "lib-b" {
		t.Fatalf("restored components = %v, %v; want [lib-a lib-b]", components, ok)
	}
	pending := restored.PendingBindings()
	if len(pending) != 1 || pending[0].SBOMID != "sbom-pending" {
		t.Fatalf("restored pending = %+v, want sbom-pending", pending)
	}
	if err := restored.Restore([]byte("bad")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if current, ok := restored.CurrentBinding("svc"); !ok || current.SBOMID != "sbom-1" {
		t.Fatalf("state after bad restore = %+v, %v; want unchanged", current, ok)
	}
}

func TestUnknownLookups(t *testing.T) {
	b := newBinder()
	if _, err := b.SubmitSBOM("sbom-1", "missing", []string{"sha256:aa"}, 1, nil); !errors.Is(err, impl.ErrArtifactNotFound) {
		t.Fatalf("submit to unknown artifact error = %v, want ErrArtifactNotFound", err)
	}
	if _, ok := b.CurrentBinding("missing"); ok {
		t.Fatalf("CurrentBinding(missing) found")
	}
	if _, ok := b.BindingState("missing"); ok {
		t.Fatalf("BindingState(missing) found")
	}
	if got := b.History("missing"); len(got) != 0 {
		t.Fatalf("History(missing) = %+v, want empty", got)
	}
	if got := b.PendingBindings(); len(got) != 0 {
		t.Fatalf("PendingBindings() = %+v, want empty", got)
	}
	registerArtifact(t, b, "svc", "sha256:aa")
	if _, err := b.SubmitSBOM("  ", "svc", []string{"sha256:aa"}, 1, nil); !errors.Is(err, impl.ErrInvalidSBOM) {
		t.Fatalf("blank sbom error = %v, want ErrInvalidSBOM", err)
	}
	if _, err := b.SubmitSBOM("sbom-1", "svc", nil, 1, nil); !errors.Is(err, impl.ErrInvalidSBOM) {
		t.Fatalf("empty subjects error = %v, want ErrInvalidSBOM", err)
	}
	if _, err := b.SubmitSBOM("sbom-1", "svc", []string{"sha256:aa"}, 0, nil); !errors.Is(err, impl.ErrInvalidSBOM) {
		t.Fatalf("zero generation error = %v, want ErrInvalidSBOM", err)
	}
}
