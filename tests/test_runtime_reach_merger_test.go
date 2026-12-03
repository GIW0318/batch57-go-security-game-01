package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-11"
)

func newReachMerger() *impl.RuntimeReachMerger {
	return impl.NewRuntimeReachMerger(impl.ReachConfig{
		MaxSymbols:       8,
		MaxPending:       2,
		WindowTicks:      10,
		PromoteThreshold: 3,
		EvidenceTicks:    30,
	})
}

func mustRegisterStatic(t *testing.T, m *impl.RuntimeReachMerger, symbol string, reachable bool) impl.StaticConclusion {
	t.Helper()
	got, err := m.RegisterStatic(symbol, reachable)
	if err != nil {
		t.Fatalf("RegisterStatic(%q, %v) failed: %v", symbol, reachable, err)
	}
	return got
}

func mustSubmitHit(t *testing.T, m *impl.RuntimeReachMerger, symbol string, tick int64) impl.Observation {
	t.Helper()
	obs, err := m.SubmitHit(symbol, tick)
	if err != nil {
		t.Fatalf("SubmitHit(%q, %d) failed: %v", symbol, tick, err)
	}
	return obs
}

func mustMerge(t *testing.T, m *impl.RuntimeReachMerger, symbol string) impl.MergedConclusion {
	t.Helper()
	merged, ok := m.Merge(symbol)
	if !ok {
		t.Fatalf("Merge(%q) not found", symbol)
	}
	return merged
}

func TestRegisterStaticValidation(t *testing.T) {
	m := newReachMerger()
	if _, err := m.RegisterStatic("   ", true); !errors.Is(err, impl.ErrInvalidSymbol) {
		t.Fatalf("blank symbol error = %v, want ErrInvalidSymbol", err)
	}
	reachable := mustRegisterStatic(t, m, "fs.read", true)
	if reachable.Verdict != impl.VerdictReachable || !reachable.Reachable {
		t.Fatalf("reachable baseline = %+v, want reachable", reachable)
	}
	unreachable := mustRegisterStatic(t, m, "fs.write", false)
	if unreachable.Verdict != impl.VerdictUnreachable || unreachable.Reachable {
		t.Fatalf("unreachable baseline = %+v, want unreachable", unreachable)
	}
	if _, err := m.RegisterStatic("fs.read", false); !errors.Is(err, impl.ErrSymbolExists) {
		t.Fatalf("duplicate symbol error = %v, want ErrSymbolExists", err)
	}
	capped := impl.NewRuntimeReachMerger(impl.ReachConfig{
		MaxSymbols:       1,
		MaxPending:       2,
		WindowTicks:      10,
		PromoteThreshold: 3,
		EvidenceTicks:    30,
	})
	mustRegisterStatic(t, capped, "only", false)
	if _, err := capped.RegisterStatic("extra", false); !errors.Is(err, impl.ErrSymbolLimit) {
		t.Fatalf("symbol over limit error = %v, want ErrSymbolLimit", err)
	}
}

func TestSubmitHitUnknownSymbolAndTickOrder(t *testing.T) {
	m := newReachMerger()
	mustRegisterStatic(t, m, "fn.a", false)
	if _, err := m.SubmitHit("fn.missing", 5); !errors.Is(err, impl.ErrSymbolNotFound) {
		t.Fatalf("unknown symbol error = %v, want ErrSymbolNotFound", err)
	}
	mustSubmitHit(t, m, "fn.a", 10)
	if _, err := m.SubmitHit("fn.a", 9); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("regressed tick error = %v, want ErrTickRegression", err)
	}
}

func TestSingleHitKeepsBaseline(t *testing.T) {
	m := newReachMerger()
	mustRegisterStatic(t, m, "fn.a", false)
	obs := mustSubmitHit(t, m, "fn.a", 5)
	if !obs.Counted || obs.HitCount != 1 {
		t.Fatalf("first hit = %+v, want counted once", obs)
	}
	if obs.Verdict != impl.VerdictUnreachable {
		t.Fatalf("verdict after one hit = %q, want unreachable", obs.Verdict)
	}
	if obs.WindowStart != 5 || obs.WindowEnd != 15 {
		t.Fatalf("window = [%d, %d), want [5, 15)", obs.WindowStart, obs.WindowEnd)
	}
	if obs.EvidenceExpiry != 0 {
		t.Fatalf("evidence expiry after one hit = %d, want 0", obs.EvidenceExpiry)
	}
	merged := mustMerge(t, m, "fn.a")
	if merged.Verdict != impl.VerdictUnreachable || merged.HitCount != 1 {
		t.Fatalf("merged after one hit = %+v, want unreachable with one hit", merged)
	}
}

func TestPromotionRequiresThreshold(t *testing.T) {
	m := newReachMerger()
	mustRegisterStatic(t, m, "fn.a", false)
	mustSubmitHit(t, m, "fn.a", 5)
	second := mustSubmitHit(t, m, "fn.a", 7)
	if second.HitCount != 2 || second.Verdict != impl.VerdictUnreachable {
		t.Fatalf("second hit = %+v, want unreachable with two hits", second)
	}
	third := mustSubmitHit(t, m, "fn.a", 9)
	if !third.Counted || third.HitCount != 3 {
		t.Fatalf("third hit = %+v, want counted three times", third)
	}
	if third.Verdict != impl.VerdictSuspected {
		t.Fatalf("verdict at threshold = %q, want suspected", third.Verdict)
	}
	if third.EvidenceExpiry != 45 {
		t.Fatalf("evidence expiry at threshold = %d, want 45", third.EvidenceExpiry)
	}
	if merged := mustMerge(t, m, "fn.a"); merged.Verdict != impl.VerdictSuspected {
		t.Fatalf("merged at threshold = %+v, want suspected", merged)
	}
}

func TestDuplicateHitSameTickCountsOnce(t *testing.T) {
	m := newReachMerger()
	mustRegisterStatic(t, m, "fn.a", false)
	first := mustSubmitHit(t, m, "fn.a", 5)
	if !first.Counted || first.HitCount != 1 {
		t.Fatalf("first hit = %+v, want counted once", first)
	}
	again := mustSubmitHit(t, m, "fn.a", 5)
	if again.Counted || again.HitCount != 1 {
		t.Fatalf("duplicate hit at same tick = %+v, want ignored with count 1", again)
	}
	if merged := mustMerge(t, m, "fn.a"); merged.HitCount != 1 {
		t.Fatalf("stored hit count = %d, want 1", merged.HitCount)
	}
}

func TestWindowBoundsFixed(t *testing.T) {
	m := newReachMerger()
	mustRegisterStatic(t, m, "fn.a", false)
	first := mustSubmitHit(t, m, "fn.a", 5)
	late := mustSubmitHit(t, m, "fn.a", 14)
	if late.WindowStart != 5 || late.WindowEnd != 15 {
		t.Fatalf("window after late hit = [%d, %d), want [5, 15)", late.WindowStart, late.WindowEnd)
	}
	if late.HitCount != 2 {
		t.Fatalf("hit count inside window = %d, want 2", late.HitCount)
	}
	fresh := mustSubmitHit(t, m, "fn.a", 16)
	if fresh.WindowStart != 16 || fresh.WindowEnd != 26 {
		t.Fatalf("window after closed window = [%d, %d), want [16, 26)", fresh.WindowStart, fresh.WindowEnd)
	}
	if fresh.HitCount != 1 {
		t.Fatalf("hit count in fresh window = %d, want 1", fresh.HitCount)
	}
	if first.WindowEnd != 15 || fresh.WindowEnd != 26 {
		t.Fatalf("unexpected windows: first=%+v fresh=%+v", first, fresh)
	}
}

func TestWindowCloseWithoutPromotion(t *testing.T) {
	m := newReachMerger()
	mustRegisterStatic(t, m, "fn.a", false)
	mustSubmitHit(t, m, "fn.a", 5)
	settled, err := m.Advance(15)
	if err != nil {
		t.Fatalf("Advance(15) failed: %v", err)
	}
	if len(settled) != 1 {
		t.Fatalf("settlements = %+v, want one window close", settled)
	}
	if settled[0].Symbol != "fn.a" || settled[0].Kind != impl.SettleWindowClosed || settled[0].Tick != 15 {
		t.Fatalf("settlement = %+v, want fn.a window_closed at 15", settled[0])
	}
	if merged := mustMerge(t, m, "fn.a"); merged.Verdict != impl.VerdictUnreachable {
		t.Fatalf("merged after window close = %+v, want unreachable", merged)
	}
	if pending := m.Pending(); len(pending) != 0 {
		t.Fatalf("pending after window close = %+v, want none", pending)
	}
}

func TestEvidenceExpiryRevertsToBaseline(t *testing.T) {
	m := newReachMerger()
	mustRegisterStatic(t, m, "fn.a", false)
	for _, tick := range []int64{5, 7, 9, 11} {
		mustSubmitHit(t, m, "fn.a", tick)
	}
	promoted := mustMerge(t, m, "fn.a")
	if promoted.Verdict != impl.VerdictSuspected || promoted.EvidenceExpiry != 45 {
		t.Fatalf("promoted conclusion = %+v, want suspected until 45", promoted)
	}
	settled, err := m.Advance(45)
	if err != nil {
		t.Fatalf("Advance(45) failed: %v", err)
	}
	if len(settled) != 1 || settled[0].Kind != impl.SettleEvidenceExpired || settled[0].Symbol != "fn.a" {
		t.Fatalf("settlements = %+v, want one evidence expiry for fn.a", settled)
	}
	after := mustMerge(t, m, "fn.a")
	if after.Verdict != impl.VerdictUnreachable {
		t.Fatalf("verdict after expiry = %q, want unreachable", after.Verdict)
	}
	if after.HitCount != 4 {
		t.Fatalf("hit count after expiry = %d, want 4", after.HitCount)
	}
	again, err := m.Advance(45)
	if err != nil {
		t.Fatalf("second Advance(45) failed: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second Advance(45) = %+v, want none", again)
	}
}

func TestAdvanceSettlesOncePerTick(t *testing.T) {
	m := newReachMerger()
	mustRegisterStatic(t, m, "fn.a", false)
	mustSubmitHit(t, m, "fn.a", 5)
	first, err := m.Advance(20)
	if err != nil {
		t.Fatalf("first Advance(20) failed: %v", err)
	}
	if len(first) != 1 {
		t.Fatalf("first Advance(20) = %+v, want one settlement", first)
	}
	second, err := m.Advance(20)
	if err != nil {
		t.Fatalf("second Advance(20) failed: %v", err)
	}
	if len(second) != 0 {
		t.Fatalf("second Advance(20) = %+v, want none", second)
	}
	if _, err := m.Advance(19); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("regressed Advance error = %v, want ErrTickRegression", err)
	}
}

func TestStaticReachableNotDemoted(t *testing.T) {
	m := newReachMerger()
	mustRegisterStatic(t, m, "fn.r", true)
	if _, err := m.Advance(1000); err != nil {
		t.Fatalf("Advance(1000) failed: %v", err)
	}
	merged := mustMerge(t, m, "fn.r")
	if merged.Verdict != impl.VerdictReachable {
		t.Fatalf("verdict without hits = %q, want reachable", merged.Verdict)
	}
	if merged.StaticVerdict != impl.VerdictReachable || merged.RuntimeVerdict != "" {
		t.Fatalf("verdicts = static %q runtime %q, want reachable and empty", merged.StaticVerdict, merged.RuntimeVerdict)
	}
	if len(merged.Sources) != 1 || merged.Sources[0].Origin != impl.OriginStatic {
		t.Fatalf("sources = %+v, want only static", merged.Sources)
	}
}

func TestMergeReportsBothSources(t *testing.T) {
	m := newReachMerger()
	mustRegisterStatic(t, m, "fn.a", false)
	for _, tick := range []int64{5, 7, 9, 11} {
		mustSubmitHit(t, m, "fn.a", tick)
	}
	merged := mustMerge(t, m, "fn.a")
	if merged.StaticVerdict != impl.VerdictUnreachable || merged.RuntimeVerdict != impl.VerdictSuspected {
		t.Fatalf("verdicts = static %q runtime %q, want unreachable and suspected", merged.StaticVerdict, merged.RuntimeVerdict)
	}
	if merged.Verdict != impl.VerdictSuspected {
		t.Fatalf("merged verdict = %q, want suspected", merged.Verdict)
	}
	if len(merged.Sources) != 2 {
		t.Fatalf("sources = %+v, want static and runtime", merged.Sources)
	}
	if merged.Sources[0].Origin != impl.OriginStatic || merged.Sources[1].Origin != impl.OriginRuntime {
		t.Fatalf("source order = %+v, want static then runtime", merged.Sources)
	}
	runtime := merged.Sources[1]
	if runtime.HitCount != 4 || runtime.FirstTick != 5 || runtime.LastTick != 11 || runtime.EvidenceExpiry != 45 {
		t.Fatalf("runtime source = %+v, want four hits from 5 to 11 expiring at 45", runtime)
	}
}

func TestPendingLimit(t *testing.T) {
	m := newReachMerger()
	for _, symbol := range []string{"fn.a", "fn.b", "fn.c"} {
		mustRegisterStatic(t, m, symbol, false)
	}
	mustSubmitHit(t, m, "fn.a", 5)
	mustSubmitHit(t, m, "fn.b", 6)
	if _, err := m.SubmitHit("fn.c", 7); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("third window error = %v, want ErrPendingLimit", err)
	}
	if pending := m.Pending(); len(pending) != 2 {
		t.Fatalf("pending = %+v, want two windows", pending)
	}
	grown := mustSubmitHit(t, m, "fn.a", 8)
	if grown.HitCount != 2 {
		t.Fatalf("existing window hit count = %d, want 2", grown.HitCount)
	}
}

func TestConcurrentHitsSingleWindow(t *testing.T) {
	m := newReachMerger()
	mustRegisterStatic(t, m, "fn.a", false)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.SubmitHit("fn.a", 5)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent SubmitHit failed: %v", err)
		}
	}
	merged := mustMerge(t, m, "fn.a")
	if merged.HitCount != 1 {
		t.Fatalf("hit count after concurrent same-tick submissions = %d, want 1", merged.HitCount)
	}
	if pending := m.Pending(); len(pending) != 1 || pending[0].WindowStart != 5 {
		t.Fatalf("pending after concurrent submissions = %+v, want one window at 5", pending)
	}
}

func TestSnapshotRestoreKeepsWindowsAndEvidence(t *testing.T) {
	cfg := impl.ReachConfig{
		MaxSymbols:       8,
		MaxPending:       3,
		WindowTicks:      10,
		PromoteThreshold: 3,
		EvidenceTicks:    30,
	}
	m := impl.NewRuntimeReachMerger(cfg)
	mustRegisterStatic(t, m, "fn.a", false)
	mustRegisterStatic(t, m, "fn.b", false)
	for _, tick := range []int64{5, 7, 9, 11} {
		mustSubmitHit(t, m, "fn.a", tick)
	}
	mustSubmitHit(t, m, "fn.b", 12)
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewRuntimeReachMerger(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	merged := mustMerge(t, restored, "fn.a")
	if merged.Verdict != impl.VerdictSuspected || merged.EvidenceExpiry != 45 {
		t.Fatalf("restored conclusion = %+v, want suspected until 45", merged)
	}
	if pending := restored.Pending(); len(pending) != 2 {
		t.Fatalf("restored pending = %+v, want two windows", pending)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if merged := mustMerge(t, restored, "fn.a"); merged.Verdict != impl.VerdictSuspected {
		t.Fatalf("conclusion after bad restore = %+v, want suspected", merged)
	}
}

func TestExpiredEvidenceKeepsRuntimeSource(t *testing.T) {
	m := newReachMerger()
	mustRegisterStatic(t, m, "fn.a", false)
	for _, tick := range []int64{5, 7, 9, 11} {
		mustSubmitHit(t, m, "fn.a", tick)
	}
	if _, err := m.Advance(45); err != nil {
		t.Fatalf("Advance(45) failed: %v", err)
	}
	sources := m.Sources("fn.a")
	if len(sources) != 2 {
		t.Fatalf("sources after expiry = %+v, want static and runtime", sources)
	}
	runtime := sources[1]
	if runtime.Origin != impl.OriginRuntime || runtime.HitCount != 4 {
		t.Fatalf("runtime source after expiry = %+v, want origin runtime with four hits", runtime)
	}
	if runtime.Verdict != impl.VerdictUnreachable || runtime.EvidenceExpiry != 0 {
		t.Fatalf("runtime source after expiry = %+v, want unreachable with expiry cleared", runtime)
	}
}
