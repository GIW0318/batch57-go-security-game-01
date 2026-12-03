package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-18"
)

func newGate(t *testing.T) *impl.SignalDomainGate {
	t.Helper()
	g := impl.NewSignalDomainGate(impl.GateConfig{
		MaxDomains:          4,
		MaxProcesses:        8,
		MaxPendingPerTarget: 3,
	})
	g.SetNow(10)
	return g
}

func addDomain(t *testing.T, g *impl.SignalDomainGate, domainID string) impl.DomainState {
	t.Helper()
	domain, err := g.RegisterDomain(domainID)
	if err != nil {
		t.Fatalf("RegisterDomain(%q) error = %v", domainID, err)
	}
	return domain
}

func addProcess(t *testing.T, g *impl.SignalDomainGate, processID, domainID string, generation int64) impl.ProcessIdentity {
	t.Helper()
	process, err := g.RegisterProcess(processID, domainID, generation)
	if err != nil {
		t.Fatalf("RegisterProcess(%q, %q, %d) error = %v", processID, domainID, generation, err)
	}
	return process
}

func makeDeliverable(t *testing.T, g *impl.SignalDomainGate, processID string) impl.ProcessIdentity {
	t.Helper()
	process, err := g.MarkDeliverable(processID)
	if err != nil {
		t.Fatalf("MarkDeliverable(%q) error = %v", processID, err)
	}
	return process
}

func signalDomainPair(t *testing.T, g *impl.SignalDomainGate) {
	t.Helper()
	addDomain(t, g, "dom-a")
	addProcess(t, g, "proc-s", "dom-a", 1)
	addProcess(t, g, "proc-t", "dom-a", 1)
	makeDeliverable(t, g, "proc-t")
}

func TestRegisterDomainValidation(t *testing.T) {
	g := newGate(t)
	if _, err := g.RegisterDomain("  "); !errors.Is(err, impl.ErrInvalidDomain) {
		t.Fatalf("blank domain error = %v, want ErrInvalidDomain", err)
	}
	domain := addDomain(t, g, "dom-a")
	if domain.State != impl.DomainActive {
		t.Fatalf("new domain = %+v, want active", domain)
	}
	if _, err := g.RegisterDomain("dom-a"); !errors.Is(err, impl.ErrDomainExists) {
		t.Fatalf("duplicate domain error = %v, want ErrDomainExists", err)
	}
	if got, ok := g.DomainStateOf("dom-a"); !ok || got.State != impl.DomainActive {
		t.Fatalf("DomainStateOf(dom-a) = %+v, %v; want active", got, ok)
	}
	limited := impl.NewSignalDomainGate(impl.GateConfig{MaxDomains: 1, MaxProcesses: 4, MaxPendingPerTarget: 2})
	limited.SetNow(10)
	addDomain(t, limited, "only")
	if _, err := limited.RegisterDomain("second"); !errors.Is(err, impl.ErrDomainLimit) {
		t.Fatalf("domain over limit error = %v, want ErrDomainLimit", err)
	}
}

func TestRegisterProcessValidation(t *testing.T) {
	g := newGate(t)
	addDomain(t, g, "dom-a")
	if _, err := g.RegisterProcess(" ", "dom-a", 1); !errors.Is(err, impl.ErrInvalidProcess) {
		t.Fatalf("blank process error = %v, want ErrInvalidProcess", err)
	}
	if _, err := g.RegisterProcess("proc-a", "dom-missing", 1); !errors.Is(err, impl.ErrDomainNotFound) {
		t.Fatalf("unknown domain error = %v, want ErrDomainNotFound", err)
	}
	if _, err := g.RegisterProcess("proc-a", "dom-a", 0); !errors.Is(err, impl.ErrInvalidGeneration) {
		t.Fatalf("zero generation error = %v, want ErrInvalidGeneration", err)
	}
	process := addProcess(t, g, "proc-a", "dom-a", 3)
	if process.State != impl.ProcessBlocked || process.StartGeneration != 3 || process.DomainID != "dom-a" {
		t.Fatalf("new process = %+v, want blocked generation 3 in dom-a", process)
	}
	if _, err := g.RegisterProcess("proc-a", "dom-a", 4); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate process error = %v, want ErrProcessExists", err)
	}
	addDomain(t, g, "dom-b")
	if _, err := g.ExitDomain("dom-b"); err != nil {
		t.Fatalf("ExitDomain(dom-b) error = %v", err)
	}
	if _, err := g.RegisterProcess("proc-b", "dom-b", 1); !errors.Is(err, impl.ErrDomainExited) {
		t.Fatalf("process in exited domain error = %v, want ErrDomainExited", err)
	}
	limited := impl.NewSignalDomainGate(impl.GateConfig{MaxDomains: 2, MaxProcesses: 1, MaxPendingPerTarget: 2})
	limited.SetNow(10)
	addDomain(t, limited, "dom-a")
	addProcess(t, limited, "proc-a", "dom-a", 1)
	if _, err := limited.RegisterProcess("proc-b", "dom-a", 1); !errors.Is(err, impl.ErrProcessLimit) {
		t.Fatalf("process over limit error = %v, want ErrProcessLimit", err)
	}
}

func TestMarkDeliverableAndRemoveProcess(t *testing.T) {
	g := newGate(t)
	addDomain(t, g, "dom-a")
	addProcess(t, g, "proc-a", "dom-a", 2)
	process := makeDeliverable(t, g, "proc-a")
	if process.State != impl.ProcessDeliverable {
		t.Fatalf("deliverable process = %+v, want deliverable", process)
	}
	again := makeDeliverable(t, g, "proc-a")
	if again.State != impl.ProcessDeliverable {
		t.Fatalf("repeat MarkDeliverable = %+v, want deliverable", again)
	}
	removed, err := g.RemoveProcess("proc-a")
	if err != nil {
		t.Fatalf("RemoveProcess(proc-a) error = %v", err)
	}
	if removed.State != impl.ProcessRemoved || removed.DomainID != "" {
		t.Fatalf("removed process = %+v, want removed without domain", removed)
	}
	if _, err := g.MarkDeliverable("proc-a"); !errors.Is(err, impl.ErrProcessState) {
		t.Fatalf("MarkDeliverable after remove error = %v, want ErrProcessState", err)
	}
	if _, err := g.RemoveProcess("proc-a"); !errors.Is(err, impl.ErrProcessState) {
		t.Fatalf("second RemoveProcess error = %v, want ErrProcessState", err)
	}
}

func TestSubmitSignalRequiresSameDomain(t *testing.T) {
	g := newGate(t)
	signalDomainPair(t, g)
	request, err := g.SubmitSignal("req-1", "proc-s", "proc-t", 1, 9)
	if err != nil {
		t.Fatalf("SubmitSignal() error = %v", err)
	}
	if request.State != impl.SignalPending || request.Generation != 1 || request.Signal != 9 || request.Sequence != 1 {
		t.Fatalf("pending request = %+v, want pending generation 1 signal 9 sequence 1", request)
	}
	pending := g.PendingSignals("proc-t")
	if len(pending) != 1 || pending[0].ID != "req-1" {
		t.Fatalf("PendingSignals(proc-t) = %+v, want [req-1]", pending)
	}
}

func TestCrossDomainSubmissionRejected(t *testing.T) {
	g := newGate(t)
	addDomain(t, g, "dom-a")
	addDomain(t, g, "dom-b")
	addProcess(t, g, "proc-s", "dom-a", 1)
	addProcess(t, g, "proc-t", "dom-b", 1)
	makeDeliverable(t, g, "proc-t")
	if _, err := g.SubmitSignal("req-x", "proc-s", "proc-t", 1, 7); !errors.Is(err, impl.ErrCrossDomain) {
		t.Fatalf("cross domain error = %v, want ErrCrossDomain", err)
	}
	if got := g.PendingSignals("proc-t"); len(got) != 0 {
		t.Fatalf("pending after cross domain = %+v, want none", got)
	}
	rejects := g.Rejections()
	if len(rejects) != 1 || rejects[0].Code != impl.RejectCrossDomain || rejects[0].RequestID != "req-x" {
		t.Fatalf("rejections = %+v, want one cross_domain for req-x", rejects)
	}
	record, ok := g.RequestStateOf("req-x")
	if !ok || record.State != impl.SignalRejected {
		t.Fatalf("RequestStateOf(req-x) = %+v, %v; want rejected", record, ok)
	}
}

func TestSubmissionGenerationMustMatch(t *testing.T) {
	g := newGate(t)
	addDomain(t, g, "dom-a")
	addProcess(t, g, "proc-s", "dom-a", 1)
	addProcess(t, g, "proc-t", "dom-a", 2)
	makeDeliverable(t, g, "proc-t")
	if _, err := g.SubmitSignal("req-old", "proc-s", "proc-t", 1, 5); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation error = %v, want ErrStaleGeneration", err)
	}
	rejects := g.Rejections()
	if len(rejects) != 1 || rejects[0].Code != impl.RejectStaleGeneration {
		t.Fatalf("rejections = %+v, want one stale_generation", rejects)
	}
	if got := g.PendingSignals("proc-t"); len(got) != 0 {
		t.Fatalf("pending after stale generation = %+v, want none", got)
	}
	if _, err := g.SubmitSignal("req-new", "proc-s", "proc-t", 2, 5); err != nil {
		t.Fatalf("SubmitSignal() with current generation error = %v", err)
	}
	if got := g.PendingSignals("proc-t"); len(got) != 1 || got[0].ID != "req-new" {
		t.Fatalf("pending = %+v, want [req-new]", got)
	}
}

func TestSameSignalNumberMergesEarliest(t *testing.T) {
	g := newGate(t)
	signalDomainPair(t, g)
	first, err := g.SubmitSignal("req-1", "proc-s", "proc-t", 1, 9)
	if err != nil {
		t.Fatalf("first SubmitSignal() error = %v", err)
	}
	g.SetNow(20)
	second, err := g.SubmitSignal("req-2", "proc-s", "proc-t", 1, 9)
	if err != nil {
		t.Fatalf("second SubmitSignal() error = %v", err)
	}
	if second.State != impl.SignalMerged || second.MergedInto != first.ID {
		t.Fatalf("merged request = %+v, want merged into %q", second, first.ID)
	}
	pending := g.PendingSignals("proc-t")
	if len(pending) != 1 || pending[0].ID != "req-1" {
		t.Fatalf("pending = %+v, want only the earliest req-1", pending)
	}
	if pending[0].Tick != 10 {
		t.Fatalf("pending arrival tick = %d, want 10", pending[0].Tick)
	}
}

func TestPendingLimitCountsDistinctNumbers(t *testing.T) {
	g := impl.NewSignalDomainGate(impl.GateConfig{MaxDomains: 2, MaxProcesses: 4, MaxPendingPerTarget: 2})
	g.SetNow(10)
	addDomain(t, g, "dom-a")
	addProcess(t, g, "proc-s", "dom-a", 1)
	addProcess(t, g, "proc-t", "dom-a", 1)
	makeDeliverable(t, g, "proc-t")
	if _, err := g.SubmitSignal("req-1", "proc-s", "proc-t", 1, 1); err != nil {
		t.Fatalf("first SubmitSignal() error = %v", err)
	}
	if _, err := g.SubmitSignal("req-2", "proc-s", "proc-t", 1, 2); err != nil {
		t.Fatalf("second SubmitSignal() error = %v", err)
	}
	if _, err := g.SubmitSignal("req-3", "proc-s", "proc-t", 1, 3); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("third distinct signal error = %v, want ErrPendingLimit", err)
	}
	rejects := g.Rejections()
	if len(rejects) != 1 || rejects[0].Code != impl.RejectPendingLimit || rejects[0].RequestID != "req-3" {
		t.Fatalf("rejections = %+v, want one pending_limit for req-3", rejects)
	}
	merged, err := g.SubmitSignal("req-4", "proc-s", "proc-t", 1, 1)
	if err != nil {
		t.Fatalf("merge at limit error = %v", err)
	}
	if merged.State != impl.SignalMerged || merged.MergedInto != "req-1" {
		t.Fatalf("merge at limit = %+v, want merged into req-1", merged)
	}
	if got := g.PendingSignals("proc-t"); len(got) != 2 {
		t.Fatalf("pending at limit = %d, want 2", len(got))
	}
}

func TestSettleRequiresDeliverableTarget(t *testing.T) {
	g := newGate(t)
	addDomain(t, g, "dom-a")
	addProcess(t, g, "proc-s", "dom-a", 1)
	addProcess(t, g, "proc-t", "dom-a", 1)
	if _, err := g.SubmitSignal("req-1", "proc-s", "proc-t", 1, 5); err != nil {
		t.Fatalf("first SubmitSignal() error = %v", err)
	}
	if _, err := g.SubmitSignal("req-2", "proc-s", "proc-t", 1, 7); err != nil {
		t.Fatalf("second SubmitSignal() error = %v", err)
	}
	if _, err := g.SettlePending("proc-t", 1); !errors.Is(err, impl.ErrTargetNotDeliverable) {
		t.Fatalf("settle blocked target error = %v, want ErrTargetNotDeliverable", err)
	}
	if got := g.PendingSignals("proc-t"); len(got) != 2 {
		t.Fatalf("pending after rejected settle = %d, want 2", len(got))
	}
	makeDeliverable(t, g, "proc-t")
	result, err := g.SettlePending("proc-t", 1)
	if err != nil {
		t.Fatalf("SettlePending() error = %v", err)
	}
	if len(result.SignalNumbers) != 2 || result.SignalNumbers[0] != 5 || result.SignalNumbers[1] != 7 {
		t.Fatalf("settled signals = %+v, want [5 7] in arrival order", result.SignalNumbers)
	}
	if len(result.RequestIDs) != 2 || result.RequestIDs[0] != "req-1" || result.RequestIDs[1] != "req-2" {
		t.Fatalf("settled requests = %+v, want [req-1 req-2]", result.RequestIDs)
	}
	for _, id := range []string{"req-1", "req-2"} {
		record, ok := g.RequestStateOf(id)
		if !ok || record.State != impl.SignalSettled {
			t.Fatalf("RequestStateOf(%q) = %+v, %v; want settled", id, record, ok)
		}
	}
	if got := g.PendingSignals("proc-t"); len(got) != 0 {
		t.Fatalf("pending after settle = %d, want 0", len(got))
	}
	empty, err := g.SettlePending("proc-t", 1)
	if err != nil {
		t.Fatalf("second SettlePending() error = %v", err)
	}
	if len(empty.SignalNumbers) != 0 {
		t.Fatalf("second settle signals = %+v, want none", empty.SignalNumbers)
	}
}

func TestSettleStaleGenerationRejected(t *testing.T) {
	g := newGate(t)
	addDomain(t, g, "dom-a")
	addProcess(t, g, "proc-s", "dom-a", 1)
	addProcess(t, g, "proc-t", "dom-a", 2)
	makeDeliverable(t, g, "proc-t")
	if _, err := g.SubmitSignal("req-1", "proc-s", "proc-t", 2, 4); err != nil {
		t.Fatalf("SubmitSignal() error = %v", err)
	}
	if _, err := g.SettlePending("proc-t", 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale settle error = %v, want ErrStaleGeneration", err)
	}
	if got := g.PendingSignals("proc-t"); len(got) != 1 {
		t.Fatalf("pending after stale settle = %d, want 1", len(got))
	}
	result, err := g.SettlePending("proc-t", 2)
	if err != nil {
		t.Fatalf("SettlePending() with current generation error = %v", err)
	}
	if len(result.RequestIDs) != 1 || result.RequestIDs[0] != "req-1" {
		t.Fatalf("settled requests = %+v, want [req-1]", result.RequestIDs)
	}
}

func TestExitDomainTombstonesPending(t *testing.T) {
	g := newGate(t)
	addDomain(t, g, "dom-a")
	addProcess(t, g, "proc-s", "dom-a", 1)
	addProcess(t, g, "proc-t", "dom-a", 1)
	makeDeliverable(t, g, "proc-t")
	if _, err := g.SubmitSignal("req-1", "proc-s", "proc-t", 1, 1); err != nil {
		t.Fatalf("first SubmitSignal() error = %v", err)
	}
	if _, err := g.SubmitSignal("req-2", "proc-s", "proc-t", 1, 2); err != nil {
		t.Fatalf("second SubmitSignal() error = %v", err)
	}
	exit, err := g.ExitDomain("dom-a")
	if err != nil {
		t.Fatalf("ExitDomain(dom-a) error = %v", err)
	}
	if exit.Tombstoned != 2 || exit.Processes != 2 {
		t.Fatalf("domain exit = %+v, want 2 tombstoned and 2 processes", exit)
	}
	if got, ok := g.DomainStateOf("dom-a"); !ok || got.State != impl.DomainExited {
		t.Fatalf("domain after exit = %+v, %v; want exited", got, ok)
	}
	if got := g.PendingSignals("proc-t"); len(got) != 0 {
		t.Fatalf("pending after exit = %d, want 0", len(got))
	}
	for _, id := range []string{"req-1", "req-2"} {
		record, ok := g.RequestStateOf(id)
		if !ok || record.State != impl.SignalTombstoned {
			t.Fatalf("RequestStateOf(%q) = %+v, %v; want tombstoned", id, record, ok)
		}
	}
	if _, err := g.SettlePending("proc-t", 1); !errors.Is(err, impl.ErrTargetExited) {
		t.Fatalf("settle after exit error = %v, want ErrTargetExited", err)
	}
	if _, err := g.RegisterProcess("proc-new", "dom-a", 1); !errors.Is(err, impl.ErrDomainExited) {
		t.Fatalf("register in exited domain error = %v, want ErrDomainExited", err)
	}
}

func TestPidReuseDoesNotReachOldSignals(t *testing.T) {
	g := newGate(t)
	addDomain(t, g, "dom-a")
	addDomain(t, g, "dom-b")
	addProcess(t, g, "proc-s", "dom-a", 1)
	addProcess(t, g, "proc-t", "dom-a", 1)
	makeDeliverable(t, g, "proc-t")
	if _, err := g.SubmitSignal("req-old", "proc-s", "proc-t", 1, 9); err != nil {
		t.Fatalf("SubmitSignal(req-old) error = %v", err)
	}
	if _, err := g.ExitDomain("dom-a"); err != nil {
		t.Fatalf("ExitDomain(dom-a) error = %v", err)
	}
	if _, err := g.RegisterProcess("proc-t", "dom-b", 2); err != nil {
		t.Fatalf("reused process registration error = %v", err)
	}
	addProcess(t, g, "proc-s2", "dom-b", 1)
	makeDeliverable(t, g, "proc-t")
	result, err := g.SettlePending("proc-t", 2)
	if err != nil {
		t.Fatalf("SettlePending() for reused process error = %v", err)
	}
	if len(result.SignalNumbers) != 0 {
		t.Fatalf("reused process received %+v, want nothing", result.SignalNumbers)
	}
	if _, err := g.SubmitSignal("req-stale", "proc-s2", "proc-t", 1, 9); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old generation submit error = %v, want ErrStaleGeneration", err)
	}
	if _, err := g.SubmitSignal("req-new", "proc-t", "proc-t", 2, 9); err != nil {
		t.Fatalf("new generation submit error = %v", err)
	}
	result, err = g.SettlePending("proc-t", 2)
	if err != nil {
		t.Fatalf("SettlePending() for new signal error = %v", err)
	}
	if len(result.RequestIDs) != 1 || result.RequestIDs[0] != "req-new" {
		t.Fatalf("settled requests = %+v, want [req-new]", result.RequestIDs)
	}
	old, ok := g.RequestStateOf("req-old")
	if !ok || old.State != impl.SignalTombstoned {
		t.Fatalf("old request = %+v, %v; want tombstoned", old, ok)
	}
}

func TestConcurrentSameSignalMergesToOne(t *testing.T) {
	g := newGate(t)
	signalDomainPair(t, g)
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			requestID := "req-" + string(rune('a'+index))
			_, err := g.SubmitSignal(requestID, "proc-s", "proc-t", 1, 9)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent SubmitSignal error = %v", err)
		}
	}
	pending := g.PendingSignals("proc-t")
	if len(pending) != 1 {
		t.Fatalf("pending = %d, want exactly one instance", len(pending))
	}
	merged := 0
	for i := 0; i < workers; i++ {
		record, ok := g.RequestStateOf("req-" + string(rune('a'+i)))
		if !ok {
			t.Fatalf("request %d missing from records", i)
		}
		switch record.State {
		case impl.SignalPending:
		case impl.SignalMerged:
			merged++
		default:
			t.Fatalf("request %d state = %q, want pending or merged", i, record.State)
		}
	}
	if merged != workers-1 {
		t.Fatalf("merged requests = %d, want %d", merged, workers-1)
	}
}

func TestExitDomainIsIdempotent(t *testing.T) {
	g := newGate(t)
	addDomain(t, g, "dom-a")
	addProcess(t, g, "proc-s", "dom-a", 1)
	addProcess(t, g, "proc-t", "dom-a", 1)
	makeDeliverable(t, g, "proc-t")
	if _, err := g.SubmitSignal("req-1", "proc-s", "proc-t", 1, 3); err != nil {
		t.Fatalf("SubmitSignal() error = %v", err)
	}
	first, err := g.ExitDomain("dom-a")
	if err != nil {
		t.Fatalf("first ExitDomain() error = %v", err)
	}
	second, err := g.ExitDomain("dom-a")
	if err != nil {
		t.Fatalf("second ExitDomain() error = %v", err)
	}
	if second != first {
		t.Fatalf("second exit = %+v, want first exit %+v", second, first)
	}
	if first.Tombstoned != 1 || first.Processes != 2 {
		t.Fatalf("exit = %+v, want 1 tombstoned and 2 processes", first)
	}
	if _, err := g.SettlePending("proc-t", 1); !errors.Is(err, impl.ErrTargetExited) {
		t.Fatalf("settle after exit error = %v, want ErrTargetExited", err)
	}
}

func TestSnapshotRestoreKeepsPendingAndTombstones(t *testing.T) {
	g := newGate(t)
	addDomain(t, g, "dom-a")
	addDomain(t, g, "dom-b")
	addProcess(t, g, "proc-s", "dom-a", 1)
	addProcess(t, g, "proc-t", "dom-a", 1)
	makeDeliverable(t, g, "proc-t")
	if _, err := g.SubmitSignal("req-live", "proc-s", "proc-t", 1, 6); err != nil {
		t.Fatalf("SubmitSignal(req-live) error = %v", err)
	}
	addProcess(t, g, "proc-b", "dom-b", 1)
	if _, err := g.SubmitSignal("req-dead", "proc-b", "proc-b", 1, 8); err != nil {
		t.Fatalf("SubmitSignal(req-dead) error = %v", err)
	}
	if _, err := g.ExitDomain("dom-b"); err != nil {
		t.Fatalf("ExitDomain(dom-b) error = %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	restored := newGate(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if got, ok := restored.DomainStateOf("dom-b"); !ok || got.State != impl.DomainExited {
		t.Fatalf("restored dom-b = %+v, %v; want exited", got, ok)
	}
	dead, ok := restored.RequestStateOf("req-dead")
	if !ok || dead.State != impl.SignalTombstoned {
		t.Fatalf("restored req-dead = %+v, %v; want tombstoned", dead, ok)
	}
	if got := restored.PendingSignals("proc-t"); len(got) != 1 || got[0].ID != "req-live" {
		t.Fatalf("restored pending = %+v, want [req-live]", got)
	}
	if err := restored.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.PendingSignals("proc-t"); len(got) != 1 {
		t.Fatalf("pending after bad restore = %d, want 1", len(got))
	}
	result, err := restored.SettlePending("proc-t", 1)
	if err != nil {
		t.Fatalf("restored SettlePending() error = %v", err)
	}
	if len(result.RequestIDs) != 1 || result.RequestIDs[0] != "req-live" {
		t.Fatalf("restored settled requests = %+v, want [req-live]", result.RequestIDs)
	}
}
