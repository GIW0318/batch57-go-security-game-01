package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-15"
)

func newGate(t *testing.T, maxRoster, maxComponents, maxUnknown int) *impl.SbomCoverageGate {
	t.Helper()
	return impl.NewSbomCoverageGate(impl.GateConfig{
		MaxRoster:     maxRoster,
		MaxComponents: maxComponents,
		MaxUnknown:    maxUnknown,
	})
}

func component(ecosystem, name, version string) impl.ComponentID {
	return impl.ComponentID{Ecosystem: ecosystem, Name: name, Version: version}
}

func addRoster(t *testing.T, g *impl.SbomCoverageGate, id impl.ComponentID) int {
	t.Helper()
	revision, err := g.AddRosterComponent(id)
	if err != nil {
		t.Fatalf("AddRosterComponent(%+v) failed: %v", id, err)
	}
	return revision
}

func submitSbom(t *testing.T, g *impl.SbomCoverageGate, ids ...impl.ComponentID) int {
	t.Helper()
	revision, err := g.SubmitSBOM(ids)
	if err != nil {
		t.Fatalf("SubmitSBOM(%+v) failed: %v", ids, err)
	}
	return revision
}

func evaluateGate(t *testing.T, g *impl.SbomCoverageGate) impl.CoverageReport {
	t.Helper()
	report, err := g.Evaluate()
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	return report
}

func TestRosterAddValidation(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	invalid := []impl.ComponentID{
		{Ecosystem: "  ", Name: "pkg", Version: "1.0"},
		{Ecosystem: "npm", Name: " ", Version: "1.0"},
		{Ecosystem: "npm", Name: "pkg", Version: "\t"},
	}
	for i, id := range invalid {
		if _, err := g.AddRosterComponent(id); !errors.Is(err, impl.ErrInvalidComponent) {
			t.Fatalf("case %d error = %v, want ErrInvalidComponent", i, err)
		}
	}
	if revision := addRoster(t, g, component("npm", "left-pad", "1.0.0")); revision != 1 {
		t.Fatalf("first roster revision = %d, want 1", revision)
	}
	if revision := addRoster(t, g, component(" npm ", "left-pad", "1.0.0 ")); revision != 1 {
		t.Fatalf("duplicate roster revision = %d, want 1", revision)
	}
	if got := g.RosterSize(); got != 1 {
		t.Fatalf("roster size after duplicate = %d, want 1", got)
	}
	if revision := addRoster(t, g, component("npm", "right-pad", "1.0.0")); revision != 2 {
		t.Fatalf("second roster revision = %d, want 2", revision)
	}

	capped := newGate(t, 1, 4, 4)
	addRoster(t, capped, component("npm", "a", "1"))
	if _, err := capped.AddRosterComponent(component("npm", "b", "1")); !errors.Is(err, impl.ErrRosterLimit) {
		t.Fatalf("roster over limit error = %v, want ErrRosterLimit", err)
	}
	if got := capped.RosterSize(); got != 1 {
		t.Fatalf("capped roster size = %d, want 1", got)
	}
}

func TestPolicySetValidation(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	if got := g.Policy(); got.Revision != 1 || got.MinCoverageBps != 10000 {
		t.Fatalf("initial policy = %+v, want revision 1 threshold 10000", got)
	}
	if _, err := g.SetPolicy(-1); !errors.Is(err, impl.ErrCoverageRange) {
		t.Fatalf("negative threshold error = %v, want ErrCoverageRange", err)
	}
	if _, err := g.SetPolicy(10001); !errors.Is(err, impl.ErrCoverageRange) {
		t.Fatalf("oversized threshold error = %v, want ErrCoverageRange", err)
	}
	policy, err := g.SetPolicy(9000)
	if err != nil || policy.Revision != 2 || policy.MinCoverageBps != 9000 {
		t.Fatalf("SetPolicy = %+v, %v; want revision 2 threshold 9000", policy, err)
	}
	same, err := g.SetPolicy(9000)
	if err != nil || same.Revision != 3 {
		t.Fatalf("repeat SetPolicy = %+v, %v; want revision 3", same, err)
	}
	if got := g.Policy(); got.Revision != 3 || got.MinCoverageBps != 9000 {
		t.Fatalf("current policy = %+v, want revision 3 threshold 9000", got)
	}
}

func TestSubmitSBOMValidation(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	if _, err := g.SubmitSBOM([]impl.ComponentID{{Ecosystem: "npm", Name: "", Version: "1"}}); !errors.Is(err, impl.ErrInvalidComponent) {
		t.Fatalf("blank declared component error = %v, want ErrInvalidComponent", err)
	}
	if revision := submitSbom(t, g, component("npm", "a", "1"), component("npm", "a", "1")); revision != 1 {
		t.Fatalf("first submission revision = %d, want 1", revision)
	}
	if got := g.SbomSize(); got != 1 {
		t.Fatalf("declared size after dedupe = %d, want 1", got)
	}
	if revision := submitSbom(t, g, component("npm", "a", "1"), component("npm", "b", "1")); revision != 2 {
		t.Fatalf("second submission revision = %d, want 2", revision)
	}
	if got := g.SbomSize(); got != 2 {
		t.Fatalf("declared size after second submission = %d, want 2", got)
	}

	capped := newGate(t, 8, 1, 4)
	if _, err := capped.SubmitSBOM([]impl.ComponentID{component("npm", "a", "1"), component("npm", "b", "1")}); !errors.Is(err, impl.ErrComponentLimit) {
		t.Fatalf("declared over limit error = %v, want ErrComponentLimit", err)
	}
	if got := capped.SbomSize(); got != 0 {
		t.Fatalf("declared size after limit error = %d, want 0", got)
	}
}

func TestEvaluateRequiresInputs(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	if _, err := g.Evaluate(); !errors.Is(err, impl.ErrEmptyRoster) {
		t.Fatalf("empty roster error = %v, want ErrEmptyRoster", err)
	}
	addRoster(t, g, component("npm", "a", "1"))
	if _, err := g.Evaluate(); !errors.Is(err, impl.ErrNoSBOM) {
		t.Fatalf("missing software list error = %v, want ErrNoSBOM", err)
	}
	if ok, reason := g.Gate(); ok || reason != impl.GateNoVerdict {
		t.Fatalf("gate before verdict = %v, %q; want false no_verdict", ok, reason)
	}
	if _, ok := g.Verdict(); ok {
		t.Fatalf("verdict before evaluation reported present")
	}

	submitSbom(t, g)
	report := evaluateGate(t, g)
	if report.RosterSize != 1 || report.DeclaredSize != 0 || report.Covered != 0 {
		t.Fatalf("empty submission report = %+v, want one roster entry with no declared components", report)
	}
	if report.CoverageBps != 0 || report.UnknownTotal != 1 || report.Pass {
		t.Fatalf("empty submission coverage = %+v, want 0 bps and one unknown", report)
	}
	if report.Unknown[0].Kind != impl.UnknownUncovered {
		t.Fatalf("unknown kind = %q, want uncovered", report.Unknown[0].Kind)
	}
}

func TestFullCoveragePassesAndGateAdmits(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	a := component("npm", "a", "1")
	b := component("npm", "b", "1")
	addRoster(t, g, a)
	addRoster(t, g, b)
	submitSbom(t, g, a, b)

	report := evaluateGate(t, g)
	if report.RosterSize != 2 || report.DeclaredSize != 2 || report.Covered != 2 {
		t.Fatalf("report = %+v, want two covered components", report)
	}
	if report.CoverageBps != 10000 || report.UnknownTotal != 0 {
		t.Fatalf("coverage = %+v, want 10000 bps and no unknown", report)
	}
	if !report.Pass || report.ReasonCode != "" {
		t.Fatalf("pass fields = %+v, want passing report", report)
	}
	if report.PolicyRevision != 1 || report.RosterRevision != 2 || report.SbomRevision != 1 {
		t.Fatalf("report revisions = %+v, want 1/2/1", report)
	}
	if ok, reason := g.Gate(); !ok || reason != impl.GateOK {
		t.Fatalf("gate = %v, %q; want true ok", ok, reason)
	}
	verdict, ok := g.Verdict()
	if !ok || verdict.Stale || !verdict.Pass {
		t.Fatalf("verdict = %+v, %v; want fresh passing", verdict, ok)
	}
}

func TestUncoveredComponentReportedUnknown(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	a := component("npm", "a", "1")
	b := component("npm", "b", "1")
	c := component("npm", "c", "1")
	addRoster(t, g, a)
	addRoster(t, g, b)
	addRoster(t, g, c)
	submitSbom(t, g, a, b)

	report := evaluateGate(t, g)
	if report.Covered != 2 || report.CoverageBps != 6666 {
		t.Fatalf("coverage = %+v, want 2 of 3 covered at 6666 bps", report)
	}
	if report.UnknownTotal != 1 || len(report.Unknown) != 1 || report.Unknown[0].ID != c {
		t.Fatalf("unknown = %+v total %d, want c uncovered", report.Unknown, report.UnknownTotal)
	}
	if report.Unknown[0].Kind != impl.UnknownUncovered {
		t.Fatalf("unknown kind = %q, want uncovered", report.Unknown[0].Kind)
	}
	if report.Pass || report.ReasonCode != impl.ReasonUnknownComponents {
		t.Fatalf("pass fields = %+v, want unknown_components rejection", report)
	}
	if ok, reason := g.Gate(); ok || reason != impl.ReasonUnknownComponents {
		t.Fatalf("gate = %v, %q; want unknown_components", ok, reason)
	}
}

func TestVersionIdentityDistinguishesComponents(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	oldVersion := component("npm", "lib", "1.0.0")
	newVersion := component("npm", "lib", "2.0.0")
	addRoster(t, g, oldVersion)
	addRoster(t, g, newVersion)
	if got := g.RosterSize(); got != 2 {
		t.Fatalf("roster size = %d, want two distinct versions", got)
	}
	submitSbom(t, g, newVersion)
	report := evaluateGate(t, g)
	if report.Covered != 1 || report.CoverageBps != 5000 {
		t.Fatalf("coverage = %+v, want 1 of 2 covered at 5000 bps", report)
	}
	if report.UnknownTotal != 1 || report.Unknown[0].ID != oldVersion {
		t.Fatalf("unknown = %+v total %d, want old version uncovered", report.Unknown, report.UnknownTotal)
	}
}

func TestCoverageBpsAndUnknownOrder(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	a := component("npm", "a", "1")
	b := component("npm", "b", "1")
	c := component("npm", "c", "1")
	d := component("npm", "d", "1")
	for _, id := range []impl.ComponentID{a, b, c, d} {
		addRoster(t, g, id)
	}
	submitSbom(t, g, a)

	report := evaluateGate(t, g)
	if report.Covered != 1 || report.CoverageBps != 2500 {
		t.Fatalf("coverage = %+v, want 1 of 4 at 2500 bps", report)
	}
	if report.UnknownTotal != 3 || len(report.Unknown) != 3 || report.UnknownTruncated {
		t.Fatalf("unknown = %+v total %d truncated %v, want three entries", report.Unknown, report.UnknownTotal, report.UnknownTruncated)
	}
	if report.Unknown[0].ID != b || report.Unknown[1].ID != c || report.Unknown[2].ID != d {
		t.Fatalf("unknown order = %+v, want b c d", report.Unknown)
	}
}

func TestRosterExpansionRequiresReevaluation(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	a := component("npm", "a", "1")
	b := component("npm", "b", "1")
	addRoster(t, g, a)
	submitSbom(t, g, a)
	if report := evaluateGate(t, g); !report.Pass {
		t.Fatalf("initial report = %+v, want pass", report)
	}
	if ok, _ := g.Gate(); !ok {
		t.Fatalf("initial gate did not admit")
	}

	addRoster(t, g, b)
	verdict, ok := g.Verdict()
	if !ok || !verdict.Stale {
		t.Fatalf("verdict after roster expansion = %+v, %v; want stale", verdict, ok)
	}
	if ok, reason := g.Gate(); ok || reason != impl.GateStaleVerdict {
		t.Fatalf("gate after roster expansion = %v, %q; want stale_verdict", ok, reason)
	}

	report := evaluateGate(t, g)
	if report.UnknownTotal != 1 || report.Unknown[0].ID != b || report.Pass {
		t.Fatalf("report after expansion = %+v, want b unknown and fail", report)
	}
	submitSbom(t, g, a, b)
	if report := evaluateGate(t, g); !report.Pass {
		t.Fatalf("report after resubmission = %+v, want pass", report)
	}
	if ok, reason := g.Gate(); !ok || reason != impl.GateOK {
		t.Fatalf("gate after resubmission = %v, %q; want true ok", ok, reason)
	}
}

func TestPolicyRevisionInvalidatesVerdict(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	a := component("npm", "a", "1")
	addRoster(t, g, a)
	submitSbom(t, g, a)
	evaluateGate(t, g)

	policy, err := g.SetPolicy(9000)
	if err != nil || policy.Revision != 2 {
		t.Fatalf("SetPolicy = %+v, %v; want revision 2", policy, err)
	}
	if ok, reason := g.Gate(); ok || reason != impl.GateStaleVerdict {
		t.Fatalf("gate after policy change = %v, %q; want stale_verdict", ok, reason)
	}
	report := evaluateGate(t, g)
	if report.PolicyRevision != 2 || !report.Pass {
		t.Fatalf("report after policy change = %+v, want revision 2 passing", report)
	}
	if ok, reason := g.Gate(); !ok || reason != impl.GateOK {
		t.Fatalf("gate after reevaluation = %v, %q; want true ok", ok, reason)
	}

	again, err := g.SetPolicy(9000)
	if err != nil || again.Revision != 3 {
		t.Fatalf("same-value SetPolicy = %+v, %v; want revision 3", again, err)
	}
	if ok, reason := g.Gate(); ok || reason != impl.GateStaleVerdict {
		t.Fatalf("gate after same-value policy = %v, %q; want stale_verdict", ok, reason)
	}
}

func TestUnknownComponentsOrderAndCopy(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	a := component("npm", "a", "1")
	b := component("npm", "b", "1")
	c := component("npm", "c", "1")
	for _, id := range []impl.ComponentID{a, b, c} {
		addRoster(t, g, id)
	}
	submitSbom(t, g, b)
	evaluateGate(t, g)

	unknown := g.UnknownComponents()
	if len(unknown) != 2 || unknown[0] != a || unknown[1] != c {
		t.Fatalf("unknown components = %+v, want a c", unknown)
	}
	unknown[0].Name = "mutated"
	if got := g.UnknownComponents()[0].Name; got != "a" {
		t.Fatalf("unknown copy mutated to %q", got)
	}
}

func TestGateNoVerdict(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	addRoster(t, g, component("npm", "a", "1"))
	submitSbom(t, g, component("npm", "a", "1"))
	if ok, reason := g.Gate(); ok || reason != impl.GateNoVerdict {
		t.Fatalf("gate before evaluation = %v, %q; want no_verdict", ok, reason)
	}
	if got := g.UnknownComponents(); len(got) != 0 {
		t.Fatalf("unknown components before evaluation = %+v, want none", got)
	}
	evaluateGate(t, g)
	if ok, reason := g.Gate(); !ok || reason != impl.GateOK {
		t.Fatalf("gate after evaluation = %v, %q; want true ok", ok, reason)
	}
}

func TestConcurrentRosterAddsAtomic(t *testing.T) {
	g := newGate(t, 32, 8, 4)
	const workers = 20
	var wg sync.WaitGroup
	revisions := make(chan int, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			revision, err := g.AddRosterComponent(component("npm", fmt.Sprintf("pkg-%02d", index), "1"))
			revisions <- revision
			errs <- err
		}(i)
	}
	wg.Wait()
	close(revisions)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent roster add failed: %v", err)
		}
	}
	seen := make(map[int]bool)
	for revision := range revisions {
		if revision <= 0 || revision > workers || seen[revision] {
			t.Fatalf("revision %d out of order or duplicated", revision)
		}
		seen[revision] = true
	}
	if len(seen) != workers {
		t.Fatalf("distinct revisions = %d, want %d", len(seen), workers)
	}
	if got := g.RosterSize(); got != workers {
		t.Fatalf("roster size = %d, want %d", got, workers)
	}
	if got := len(g.AuditEvents()); got != workers {
		t.Fatalf("audit events = %d, want %d", got, workers)
	}
}

func TestSnapshotRestore(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	a := component("npm", "a", "1")
	b := component("npm", "b", "1")
	c := component("npm", "c", "1")
	d := component("npm", "d", "1")
	for _, id := range []impl.ComponentID{a, b, c} {
		addRoster(t, g, id)
	}
	submitSbom(t, g, a, b)
	if _, err := g.SetPolicy(9000); err != nil {
		t.Fatalf("SetPolicy failed: %v", err)
	}
	evaluateGate(t, g)

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate(t, 8, 8, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.RosterSize(); got != 3 {
		t.Fatalf("restored roster size = %d, want 3", got)
	}
	if got := restored.SbomSize(); got != 2 {
		t.Fatalf("restored declared size = %d, want 2", got)
	}
	if got := restored.Policy(); got.Revision != 2 || got.MinCoverageBps != 9000 {
		t.Fatalf("restored policy = %+v, want revision 2 threshold 9000", got)
	}
	verdict, ok := restored.Verdict()
	if !ok || verdict.Stale || verdict.PolicyRevision != 2 {
		t.Fatalf("restored verdict = %+v, %v; want fresh revision 2", verdict, ok)
	}
	if unknown := restored.UnknownComponents(); len(unknown) != 1 || unknown[0] != c {
		t.Fatalf("restored unknown = %+v, want c", unknown)
	}

	addRoster(t, restored, d)
	if ok, reason := restored.Gate(); ok || reason != impl.GateStaleVerdict {
		t.Fatalf("gate after restored expansion = %v, %q; want stale_verdict", ok, reason)
	}
	report := evaluateGate(t, restored)
	if report.UnknownTotal != 2 {
		t.Fatalf("unknown total after expansion = %d, want 2", report.UnknownTotal)
	}

	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.RosterSize(); got != 4 {
		t.Fatalf("roster size after bad restore = %d, want 4", got)
	}
}

func TestAuditEventsOrderAndCopy(t *testing.T) {
	g := newGate(t, 8, 8, 4)
	a := component("npm", "a", "1")
	addRoster(t, g, a)
	submitSbom(t, g, a)
	evaluateGate(t, g)
	if _, err := g.SetPolicy(9000); err != nil {
		t.Fatalf("SetPolicy failed: %v", err)
	}
	addRoster(t, g, component("npm", "b", "1"))

	events := g.AuditEvents()
	if len(events) != 5 {
		t.Fatalf("audit events = %d, want 5", len(events))
	}
	kinds := []string{
		impl.EventRosterAdded,
		impl.EventSbomSubmitted,
		impl.EventEvaluated,
		impl.EventPolicyChanged,
		impl.EventRosterAdded,
	}
	for i, event := range events {
		if event.Seq != int64(i+1) || event.Kind != kinds[i] {
			t.Fatalf("event %d = %+v, want seq %d kind %q", i, event, i+1, kinds[i])
		}
	}
	if events[0].Revision != 1 || events[3].Revision != 2 || events[4].Revision != 2 {
		t.Fatalf("event revisions = %+v, want roster 1 policy 2 roster 2", events)
	}
	events[0].Kind = "mutated"
	if got := g.AuditEvents()[0].Kind; got != impl.EventRosterAdded {
		t.Fatalf("audit copy mutated to %q", got)
	}
}
