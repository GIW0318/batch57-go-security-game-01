package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-08"
)

func newGuard() *impl.TotpStepGuard {
	return impl.NewTotpStepGuard(impl.TotpConfig{
		StepSeconds:  30,
		WindowBefore: 1,
		WindowAfter:  1,
		MaxDrift:     3,
		ProbeSpan:    3,
		MaxFactors:   8,
	})
}

func atStep(step int64) time.Time {
	return time.Unix(step*30, 0)
}

func mustFactor(t *testing.T, g *impl.TotpStepGuard, factorID, subjectID string) impl.OtpFactor {
	t.Helper()
	factor, err := g.RegisterFactor(factorID, subjectID)
	if err != nil {
		t.Fatalf("RegisterFactor(%q, %q) failed: %v", factorID, subjectID, err)
	}
	return factor
}

func mustCode(t *testing.T, g *impl.TotpStepGuard, factorID string, step int64) string {
	t.Helper()
	code, err := g.ProvisionCode(factorID, step)
	if err != nil {
		t.Fatalf("ProvisionCode(%q, %d) failed: %v", factorID, step, err)
	}
	return code
}

func mustAccept(t *testing.T, g *impl.TotpStepGuard, factorID, code string, at time.Time) impl.OtpResult {
	t.Helper()
	result, err := g.Submit(factorID, code, at)
	if err != nil {
		t.Fatalf("Submit(%q, code, %v) failed: %v", factorID, at, err)
	}
	return result
}

func unusedCode(t *testing.T, g *impl.TotpStepGuard, factorID string, low, high int64) string {
	t.Helper()
	used := make(map[string]bool)
	for step := low; step <= high; step++ {
		used[mustCode(t, g, factorID, step)] = true
	}
	for _, candidate := range []string{"000000", "111111", "222222"} {
		if !used[candidate] {
			return candidate
		}
	}
	t.Fatalf("could not find an unused code for %q", factorID)
	return ""
}

func TestRegisterFactorValidation(t *testing.T) {
	g := newGuard()
	if _, err := g.RegisterFactor("   ", "subject-1"); !errors.Is(err, impl.ErrInvalidFactor) {
		t.Fatalf("blank factor error = %v, want ErrInvalidFactor", err)
	}
	if _, err := g.RegisterFactor("f1", "   "); !errors.Is(err, impl.ErrInvalidFactor) {
		t.Fatalf("blank subject error = %v, want ErrInvalidFactor", err)
	}
	factor := mustFactor(t, g, "f1", "subject-1")
	if factor.State != impl.FactorActive || factor.Watermark != -1 || factor.Accepts != 0 {
		t.Fatalf("new factor = %+v, want active with watermark -1", factor)
	}
	if _, err := g.RegisterFactor("f1", "subject-2"); !errors.Is(err, impl.ErrFactorExists) {
		t.Fatalf("duplicate factor error = %v, want ErrFactorExists", err)
	}
	limited := impl.NewTotpStepGuard(impl.TotpConfig{
		StepSeconds: 30, WindowBefore: 1, WindowAfter: 1, MaxDrift: 3, ProbeSpan: 3, MaxFactors: 1,
	})
	mustFactor(t, limited, "only", "subject-1")
	if _, err := limited.RegisterFactor("second", "subject-1"); !errors.Is(err, impl.ErrFactorLimit) {
		t.Fatalf("factor over limit error = %v, want ErrFactorLimit", err)
	}
}

func TestFactorsOfAndState(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f-b", "subject-1")
	mustFactor(t, g, "f-a", "subject-1")
	mustFactor(t, g, "f-c", "subject-2")
	got := g.FactorsOf("subject-1")
	if len(got) != 2 || got[0].ID != "f-a" || got[1].ID != "f-b" {
		t.Fatalf("FactorsOf(subject-1) = %+v, want f-a then f-b", got)
	}
	other := g.FactorsOf("subject-2")
	if len(other) != 1 || other[0].ID != "f-c" {
		t.Fatalf("FactorsOf(subject-2) = %+v, want f-c", other)
	}
	if got := g.FactorsOf("subject-3"); len(got) != 0 {
		t.Fatalf("FactorsOf(subject-3) = %+v, want empty", got)
	}
	if _, ok := g.FactorStateOf("f-a"); !ok {
		t.Fatal("FactorStateOf(f-a) not found")
	}
	if _, ok := g.FactorStateOf("missing"); ok {
		t.Fatal("FactorStateOf(missing) found")
	}
}

func TestProvisionCodeDeterministic(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	code := mustCode(t, g, "f1", 10)
	if len(code) != 6 {
		t.Fatalf("code %q length = %d, want 6", code, len(code))
	}
	for _, ch := range code {
		if ch < '0' || ch > '9' {
			t.Fatalf("code %q contains non digit %q", code, ch)
		}
	}
	if again := mustCode(t, g, "f1", 10); again != code {
		t.Fatalf("repeated code = %q, want %q", again, code)
	}
	if other := mustCode(t, g, "f1", 11); other == code {
		t.Fatalf("code at step 11 = %q, want different from step 10", other)
	}
	if _, err := g.ProvisionCode("missing", 10); !errors.Is(err, impl.ErrFactorNotFound) {
		t.Fatalf("unknown factor code error = %v, want ErrFactorNotFound", err)
	}
	if _, err := g.ProvisionCode("f1", -1); !errors.Is(err, impl.ErrInvalidStep) {
		t.Fatalf("negative step code error = %v, want ErrInvalidStep", err)
	}
}

func TestSubmitAcceptsCurrentStep(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	result := mustAccept(t, g, "f1", mustCode(t, g, "f1", 10), atStep(10))
	if !result.Accepted || result.Step != 10 || result.Watermark != 10 || result.Reason != impl.ReasonAccepted {
		t.Fatalf("accepted result = %+v, want accepted at step 10", result)
	}
	mark, ok := g.Watermark("f1")
	if !ok || mark.Step != 10 || mark.Accepts != 1 {
		t.Fatalf("watermark = %+v, %v; want step 10 with one accept", mark, ok)
	}
	factor, _ := g.FactorStateOf("f1")
	if factor.Accepts != 1 || factor.LastStep != 10 {
		t.Fatalf("factor after accept = %+v, want one accept at step 10", factor)
	}
}

func TestSubmitRejectsReplaySameCode(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	code := mustCode(t, g, "f1", 10)
	mustAccept(t, g, "f1", code, atStep(10))
	result, err := g.Submit("f1", code, atStep(10))
	if !errors.Is(err, impl.ErrStepUsed) {
		t.Fatalf("replayed code error = %v, want ErrStepUsed", err)
	}
	if result.Accepted || result.Reason != impl.ReasonStepUsed || result.Watermark != 10 {
		t.Fatalf("replayed result = %+v, want step used at watermark 10", result)
	}
	mark, _ := g.Watermark("f1")
	if mark.Step != 10 || mark.Accepts != 1 {
		t.Fatalf("watermark after replay = %+v, want unchanged step 10", mark)
	}
}

func TestSubmitAcceptsEarlierWindowStep(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	result := mustAccept(t, g, "f1", mustCode(t, g, "f1", 9), atStep(10))
	if !result.Accepted || result.Step != 9 || result.Watermark != 9 {
		t.Fatalf("result = %+v, want accepted at step 9", result)
	}
}

func TestSubmitAcceptsLaterWindowStep(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	result := mustAccept(t, g, "f1", mustCode(t, g, "f1", 11), atStep(10))
	if !result.Accepted || result.Step != 11 || result.Watermark != 11 {
		t.Fatalf("result = %+v, want accepted at step 11", result)
	}
}

func TestRepeatedDriftLocksFactor(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	code := mustCode(t, g, "f1", 13)
	for attempt := 1; attempt <= 3; attempt++ {
		result, err := g.Submit("f1", code, atStep(10))
		if !errors.Is(err, impl.ErrStepDrift) {
			t.Fatalf("drift attempt %d error = %v, want ErrStepDrift", attempt, err)
		}
		if result.Accepted || result.Reason != impl.ReasonDrift || result.Watermark != -1 {
			t.Fatalf("drift attempt %d result = %+v, want drift without acceptance", attempt, result)
		}
		factor, _ := g.FactorStateOf("f1")
		if factor.DriftStreak != attempt {
			t.Fatalf("drift streak after attempt %d = %d, want %d", attempt, factor.DriftStreak, attempt)
		}
	}
	factor, _ := g.FactorStateOf("f1")
	if factor.State != impl.FactorLocked {
		t.Fatalf("factor state after drift limit = %q, want locked", factor.State)
	}
}

func TestCodeMismatchKeepsState(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	wrong := unusedCode(t, g, "f1", 7, 13)
	result, err := g.Submit("f1", wrong, atStep(10))
	if !errors.Is(err, impl.ErrCodeMismatch) {
		t.Fatalf("mismatched code error = %v, want ErrCodeMismatch", err)
	}
	if result.Accepted || result.Reason != impl.ReasonCodeMismatch || result.Watermark != -1 {
		t.Fatalf("mismatched result = %+v, want mismatch without acceptance", result)
	}
	factor, _ := g.FactorStateOf("f1")
	if factor.DriftStreak != 0 || factor.State != impl.FactorActive {
		t.Fatalf("factor after mismatch = %+v, want active without drift", factor)
	}
}

func TestSubmitValidation(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	if _, err := g.Submit("missing", "123456", atStep(10)); !errors.Is(err, impl.ErrFactorNotFound) {
		t.Fatalf("unknown factor error = %v, want ErrFactorNotFound", err)
	}
	if _, err := g.Submit("   ", "123456", atStep(10)); !errors.Is(err, impl.ErrInvalidFactor) {
		t.Fatalf("blank factor error = %v, want ErrInvalidFactor", err)
	}
	if _, err := g.Submit("f1", "   ", atStep(10)); !errors.Is(err, impl.ErrInvalidCode) {
		t.Fatalf("blank code error = %v, want ErrInvalidCode", err)
	}
	mark, _ := g.Watermark("f1")
	if mark.Step != -1 || mark.Accepts != 0 {
		t.Fatalf("watermark after rejected submissions = %+v, want unchanged", mark)
	}
}

func TestLockedFactorRejectsSubmit(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	locked, err := g.LockFactor("f1")
	if err != nil {
		t.Fatalf("LockFactor failed: %v", err)
	}
	if locked.State != impl.FactorLocked {
		t.Fatalf("locked factor = %+v, want locked", locked)
	}
	wrong := unusedCode(t, g, "f1", 7, 13)
	result, err := g.Submit("f1", wrong, atStep(10))
	if !errors.Is(err, impl.ErrFactorLocked) {
		t.Fatalf("submit on locked factor error = %v, want ErrFactorLocked", err)
	}
	if result.Reason != impl.ReasonLocked || result.Accepted {
		t.Fatalf("locked result = %+v, want locked reason", result)
	}
}

func TestUnlockKeepsWatermark(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	mustAccept(t, g, "f1", mustCode(t, g, "f1", 10), atStep(10))
	if _, err := g.LockFactor("f1"); err != nil {
		t.Fatalf("LockFactor failed: %v", err)
	}
	unlocked, err := g.UnlockFactor("f1")
	if err != nil {
		t.Fatalf("UnlockFactor failed: %v", err)
	}
	if unlocked.State != impl.FactorActive || unlocked.Watermark != 10 {
		t.Fatalf("unlocked factor = %+v, want active with watermark 10", unlocked)
	}
	result := mustAccept(t, g, "f1", mustCode(t, g, "f1", 11), atStep(11))
	if result.Watermark != 11 {
		t.Fatalf("watermark after unlock accept = %d, want 11", result.Watermark)
	}
}

func TestRetireFactorTerminal(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	retired, err := g.RetireFactor("f1")
	if err != nil {
		t.Fatalf("RetireFactor failed: %v", err)
	}
	if retired.State != impl.FactorRetired {
		t.Fatalf("retired factor = %+v, want retired", retired)
	}
	result, err := g.Submit("f1", mustCode(t, g, "f1", 10), atStep(10))
	if !errors.Is(err, impl.ErrFactorRetired) {
		t.Fatalf("submit retired factor error = %v, want ErrFactorRetired", err)
	}
	if result.Reason != impl.ReasonRetired || result.Accepted {
		t.Fatalf("retired result = %+v, want retired reason", result)
	}
	if _, err := g.LockFactor("f1"); !errors.Is(err, impl.ErrFactorRetired) {
		t.Fatalf("lock retired factor error = %v, want ErrFactorRetired", err)
	}
	if _, err := g.UnlockFactor("f1"); !errors.Is(err, impl.ErrFactorRetired) {
		t.Fatalf("unlock retired factor error = %v, want ErrFactorRetired", err)
	}
	again, err := g.RetireFactor("f1")
	if err != nil || again.State != impl.FactorRetired {
		t.Fatalf("repeated retire = %+v, %v; want retired without error", again, err)
	}
}

func TestSnapshotRestoreKeepsWatermarks(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	mustFactor(t, g, "f2", "subject-2")
	mustAccept(t, g, "f1", mustCode(t, g, "f1", 10), atStep(10))
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	mark, ok := restored.Watermark("f1")
	if !ok || mark.Step != 10 || mark.Accepts != 1 {
		t.Fatalf("restored f1 watermark = %+v, %v; want step 10", mark, ok)
	}
	second, ok := restored.Watermark("f2")
	if !ok || second.Step != -1 || second.Accepts != 0 {
		t.Fatalf("restored f2 watermark = %+v, %v; want unused factor", second, ok)
	}
	if _, err := restored.Submit("f1", mustCode(t, restored, "f1", 10), atStep(10)); !errors.Is(err, impl.ErrStepUsed) {
		t.Fatalf("replayed code after restore error = %v, want ErrStepUsed", err)
	}
	result := mustAccept(t, restored, "f1", mustCode(t, restored, "f1", 11), atStep(11))
	if result.Watermark != 11 {
		t.Fatalf("watermark after restored accept = %d, want 11", result.Watermark)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	mark, _ = restored.Watermark("f1")
	if mark.Step != 11 {
		t.Fatalf("watermark after bad restore = %d, want 11", mark.Step)
	}
}

func TestConcurrentSameCodeSingleAccept(t *testing.T) {
	g := newGuard()
	mustFactor(t, g, "f1", "subject-1")
	code := mustCode(t, g, "f1", 10)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Submit("f1", code, atStep(10))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrStepUsed):
		default:
			t.Fatalf("concurrent submit error = %v, want nil or ErrStepUsed", err)
		}
	}
	if success != 1 {
		t.Fatalf("successful submissions = %d, want exactly 1", success)
	}
	mark, ok := g.Watermark("f1")
	if !ok || mark.Step != 10 || mark.Accepts != 1 {
		t.Fatalf("watermark after concurrent submits = %+v, %v; want step 10 once", mark, ok)
	}
}
