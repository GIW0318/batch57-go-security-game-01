package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-net-09"
)

var corrBase = time.Date(2026, 5, 11, 8, 0, 0, 0, time.UTC)

func newCorrelator() *impl.IcmpErrorCorrelator {
	c := impl.NewIcmpErrorCorrelator(impl.CorrelatorConfig{
		MaxFlows:      4,
		MaxSendWindow: 3,
		BudgetLimit:   2,
		BudgetWindow:  time.Minute,
		MinQuoteBytes: 8,
	})
	c.SetNow(corrBase)
	return c
}

func mustFlow(t *testing.T, c *impl.IcmpErrorCorrelator, flowID string) impl.FlowRecord {
	t.Helper()
	flow, err := c.RegisterFlow(flowID, 40000, "203.0.113.9")
	if err != nil {
		t.Fatalf("RegisterFlow(%q) failed: %v", flowID, err)
	}
	return flow
}

func mustSend(t *testing.T, c *impl.IcmpErrorCorrelator, flowID string, sendNumber, payloadLen int) {
	t.Helper()
	if _, err := c.RecordSend(flowID, sendNumber, payloadLen); err != nil {
		t.Fatalf("RecordSend(%q, %d, %d) failed: %v", flowID, sendNumber, payloadLen, err)
	}
}

func report(kind, flowID string, sendNumber, quotedBytes int) impl.ErrorReport {
	return impl.ErrorReport{
		Kind:             kind,
		SourceAddr:       "198.51.100.7",
		FlowID:           flowID,
		QuotedSendNumber: sendNumber,
		QuotedBytes:      quotedBytes,
	}
}

func TestRegisterFlowValidation(t *testing.T) {
	c := newCorrelator()
	if _, err := c.RegisterFlow("  ", 40000, "203.0.113.9"); !errors.Is(err, impl.ErrInvalidFlow) {
		t.Fatalf("blank flow error = %v, want ErrInvalidFlow", err)
	}
	if _, err := c.RegisterFlow("f-1", 0, "203.0.113.9"); !errors.Is(err, impl.ErrInvalidFlow) {
		t.Fatalf("zero port error = %v, want ErrInvalidFlow", err)
	}
	if _, err := c.RegisterFlow("f-1", 70000, "203.0.113.9"); !errors.Is(err, impl.ErrInvalidFlow) {
		t.Fatalf("oversized port error = %v, want ErrInvalidFlow", err)
	}
	if _, err := c.RegisterFlow("f-1", 40000, "  "); !errors.Is(err, impl.ErrInvalidFlow) {
		t.Fatalf("blank peer error = %v, want ErrInvalidFlow", err)
	}
	flow := mustFlow(t, c, "f-1")
	if flow.State != impl.FlowOpen || flow.LocalPort != 40000 {
		t.Fatalf("new flow = %+v, want open on port 40000", flow)
	}
	if _, err := c.RegisterFlow("f-1", 40001, "203.0.113.9"); !errors.Is(err, impl.ErrFlowExists) {
		t.Fatalf("duplicate flow error = %v, want ErrFlowExists", err)
	}
	mustFlow(t, c, "f-2")
	mustFlow(t, c, "f-3")
	mustFlow(t, c, "f-4")
	if _, err := c.RegisterFlow("f-5", 40004, "203.0.113.9"); !errors.Is(err, impl.ErrFlowLimit) {
		t.Fatalf("flow limit error = %v, want ErrFlowLimit", err)
	}
}

func TestRecordSendValidationAndWindow(t *testing.T) {
	c := newCorrelator()
	if _, err := c.RecordSend("f-missing", 1, 100); !errors.Is(err, impl.ErrFlowNotFound) {
		t.Fatalf("unknown flow send error = %v, want ErrFlowNotFound", err)
	}
	mustFlow(t, c, "f-1")
	if _, err := c.RecordSend("f-1", 0, 100); !errors.Is(err, impl.ErrInvalidSend) {
		t.Fatalf("zero send number error = %v, want ErrInvalidSend", err)
	}
	if _, err := c.RecordSend("f-1", 1, -1); !errors.Is(err, impl.ErrInvalidSend) {
		t.Fatalf("negative payload error = %v, want ErrInvalidSend", err)
	}
	mustSend(t, c, "f-1", 1, 100)
	mustSend(t, c, "f-1", 2, 200)
	mustSend(t, c, "f-1", 3, 300)
	mustSend(t, c, "f-1", 4, 400)
	window, err := c.SendWindow("f-1")
	if err != nil {
		t.Fatalf("SendWindow failed: %v", err)
	}
	if len(window) != 3 {
		t.Fatalf("send window = %d records, want 3", len(window))
	}
	if window[0].SendNumber != 2 || window[2].SendNumber != 4 {
		t.Fatalf("send window bounds = %d..%d, want 2..4", window[0].SendNumber, window[2].SendNumber)
	}
	mustSend(t, c, "f-1", 3, 999)
	window, err = c.SendWindow("f-1")
	if err != nil {
		t.Fatalf("SendWindow after overwrite failed: %v", err)
	}
	if len(window) != 3 || window[1].PayloadLen != 999 {
		t.Fatalf("window after overwrite = %+v, want 3 records with payload 999", window)
	}
}

func TestUnreachableClosesFlow(t *testing.T) {
	c := newCorrelator()
	mustFlow(t, c, "f-1")
	mustSend(t, c, "f-1", 1, 100)
	mustSend(t, c, "f-1", 2, 100)
	decision, err := c.ReceiveReport(report(impl.ErrorUnreachable, "f-1", 2, 40))
	if err != nil {
		t.Fatalf("ReceiveReport failed: %v", err)
	}
	if !decision.Applied || decision.Reason != impl.ReasonApplied || decision.FlowState != impl.FlowClosed {
		t.Fatalf("decision = %+v, want applied closed", decision)
	}
	if decision.BudgetUsed != 1 {
		t.Fatalf("budget used = %d, want 1", decision.BudgetUsed)
	}
	flow, ok := c.FlowOf("f-1")
	if !ok || flow.State != impl.FlowClosed || flow.ErrorCount != 1 {
		t.Fatalf("flow = %+v, %v; want closed with one error", flow, ok)
	}
	if !flow.ClosedAt.Equal(corrBase) {
		t.Fatalf("closed at = %v, want %v", flow.ClosedAt, corrBase)
	}
}

func TestFragmentationMarksSoftError(t *testing.T) {
	c := newCorrelator()
	mustFlow(t, c, "f-1")
	mustSend(t, c, "f-1", 1, 100)
	decision, err := c.ReceiveReport(report(impl.ErrorFragmentation, "f-1", 1, 40))
	if err != nil {
		t.Fatalf("ReceiveReport failed: %v", err)
	}
	if !decision.Applied || decision.FlowState != impl.FlowSoftError {
		t.Fatalf("decision = %+v, want applied soft error", decision)
	}
	flow, ok := c.FlowOf("f-1")
	if !ok || flow.State != impl.FlowSoftError || !flow.ClosedAt.IsZero() {
		t.Fatalf("flow = %+v, %v; want soft error without close time", flow, ok)
	}
	if flow.ErrorCount != 1 {
		t.Fatalf("error count = %d, want 1", flow.ErrorCount)
	}
}

func TestDuplicateReportNotReapplied(t *testing.T) {
	c := newCorrelator()
	mustFlow(t, c, "f-1")
	mustSend(t, c, "f-1", 1, 100)
	first, err := c.ReceiveReport(report(impl.ErrorUnreachable, "f-1", 1, 40))
	if err != nil {
		t.Fatalf("first ReceiveReport failed: %v", err)
	}
	second, err := c.ReceiveReport(report(impl.ErrorUnreachable, "f-1", 1, 40))
	if err != nil {
		t.Fatalf("second ReceiveReport failed: %v", err)
	}
	if second.Applied || !second.Duplicate || second.Reason != impl.ReasonDuplicate {
		t.Fatalf("second decision = %+v, want duplicate", second)
	}
	if second.BudgetUsed != first.BudgetUsed {
		t.Fatalf("budget used after duplicate = %d, want %d", second.BudgetUsed, first.BudgetUsed)
	}
	flow, ok := c.FlowOf("f-1")
	if !ok || flow.ErrorCount != 1 {
		t.Fatalf("flow after duplicate = %+v, %v; want one error", flow, ok)
	}
	if c.DiscardedCount() != 0 {
		t.Fatalf("discarded = %d, want 0", c.DiscardedCount())
	}
}

func TestQuoteTooShortDropped(t *testing.T) {
	c := newCorrelator()
	mustFlow(t, c, "f-1")
	mustSend(t, c, "f-1", 1, 100)
	decision, err := c.ReceiveReport(report(impl.ErrorUnreachable, "f-1", 1, 7))
	if err != nil {
		t.Fatalf("ReceiveReport failed: %v", err)
	}
	if decision.Applied || decision.Reason != impl.ReasonQuoteTooShort {
		t.Fatalf("decision = %+v, want quote_too_short", decision)
	}
	flow, ok := c.FlowOf("f-1")
	if !ok || flow.State != impl.FlowOpen || flow.ErrorCount != 0 {
		t.Fatalf("flow after short quote = %+v, %v; want untouched open", flow, ok)
	}
	if c.DiscardedCount() != 1 {
		t.Fatalf("discarded = %d, want 1", c.DiscardedCount())
	}
	if used, _ := c.BudgetUsage(); used != 0 {
		t.Fatalf("budget used = %d, want 0", used)
	}
}

func TestUnknownFlowDropped(t *testing.T) {
	c := newCorrelator()
	decision, err := c.ReceiveReport(report(impl.ErrorUnreachable, "f-missing", 1, 40))
	if err != nil {
		t.Fatalf("ReceiveReport failed: %v", err)
	}
	if decision.Applied || decision.Reason != impl.ReasonFlowUnknown {
		t.Fatalf("decision = %+v, want flow_unknown", decision)
	}
	if c.DiscardedCount() != 1 {
		t.Fatalf("discarded = %d, want 1", c.DiscardedCount())
	}
	if used, _ := c.BudgetUsage(); used != 0 {
		t.Fatalf("budget used = %d, want 0", used)
	}
}

func TestSendNumberOutsideWindowDropped(t *testing.T) {
	c := newCorrelator()
	mustFlow(t, c, "f-1")
	mustSend(t, c, "f-1", 1, 100)
	mustSend(t, c, "f-1", 2, 100)
	mustSend(t, c, "f-1", 3, 100)
	decision, err := c.ReceiveReport(report(impl.ErrorFragmentation, "f-1", 9, 40))
	if err != nil {
		t.Fatalf("ReceiveReport failed: %v", err)
	}
	if decision.Applied || decision.Reason != impl.ReasonSendWindowMiss {
		t.Fatalf("decision = %+v, want send_window_miss", decision)
	}
	flow, ok := c.FlowOf("f-1")
	if !ok || flow.State != impl.FlowOpen {
		t.Fatalf("flow after window miss = %+v, %v; want open", flow, ok)
	}
	if c.DiscardedCount() != 1 {
		t.Fatalf("discarded = %d, want 1", c.DiscardedCount())
	}
}

func TestBudgetExhaustedKeepsFlowState(t *testing.T) {
	c := newCorrelator()
	mustFlow(t, c, "f-1")
	mustSend(t, c, "f-1", 1, 100)
	mustSend(t, c, "f-1", 2, 100)
	mustSend(t, c, "f-1", 3, 100)
	for _, sendNumber := range []int{1, 2} {
		decision, err := c.ReceiveReport(report(impl.ErrorFragmentation, "f-1", sendNumber, 40))
		if err != nil {
			t.Fatalf("ReceiveReport(%d) failed: %v", sendNumber, err)
		}
		if !decision.Applied {
			t.Fatalf("decision %d = %+v, want applied", sendNumber, decision)
		}
	}
	decision, err := c.ReceiveReport(report(impl.ErrorFragmentation, "f-1", 3, 40))
	if err != nil {
		t.Fatalf("ReceiveReport(3) failed: %v", err)
	}
	if decision.Applied || decision.Reason != impl.ReasonBudgetExhausted {
		t.Fatalf("over budget decision = %+v, want budget_exhausted", decision)
	}
	flow, ok := c.FlowOf("f-1")
	if !ok || flow.ErrorCount != 2 || flow.State != impl.FlowSoftError {
		t.Fatalf("flow after budget drop = %+v, %v; want two errors in soft error", flow, ok)
	}
	if c.DiscardedCount() != 1 {
		t.Fatalf("discarded = %d, want 1", c.DiscardedCount())
	}
}

func TestBudgetWindowRollsOver(t *testing.T) {
	c := newCorrelator()
	mustFlow(t, c, "f-1")
	mustSend(t, c, "f-1", 1, 100)
	mustSend(t, c, "f-1", 2, 100)
	mustSend(t, c, "f-1", 3, 100)
	for _, sendNumber := range []int{1, 2} {
		if _, err := c.ReceiveReport(report(impl.ErrorFragmentation, "f-1", sendNumber, 40)); err != nil {
			t.Fatalf("ReceiveReport(%d) failed: %v", sendNumber, err)
		}
	}
	if used, limit := c.BudgetUsage(); used != 2 || limit != 2 {
		t.Fatalf("budget usage = %d of %d, want 2 of 2", used, limit)
	}
	c.SetNow(corrBase.Add(2 * time.Minute))
	if used, limit := c.BudgetUsage(); used != 0 || limit != 2 {
		t.Fatalf("budget usage after rollover = %d of %d, want 0 of 2", used, limit)
	}
	decision, err := c.ReceiveReport(report(impl.ErrorFragmentation, "f-1", 3, 40))
	if err != nil {
		t.Fatalf("ReceiveReport after rollover failed: %v", err)
	}
	if !decision.Applied || decision.BudgetUsed != 1 {
		t.Fatalf("decision after rollover = %+v, want applied with budget 1", decision)
	}
}

func TestInvalidReportRejected(t *testing.T) {
	c := newCorrelator()
	cases := []impl.ErrorReport{
		{Kind: "", SourceAddr: "198.51.100.7", FlowID: "f-1", QuotedSendNumber: 1, QuotedBytes: 40},
		{Kind: "redirect", SourceAddr: "198.51.100.7", FlowID: "f-1", QuotedSendNumber: 1, QuotedBytes: 40},
		{Kind: impl.ErrorUnreachable, SourceAddr: "  ", FlowID: "f-1", QuotedSendNumber: 1, QuotedBytes: 40},
		{Kind: impl.ErrorUnreachable, SourceAddr: "198.51.100.7", FlowID: " ", QuotedSendNumber: 1, QuotedBytes: 40},
		{Kind: impl.ErrorUnreachable, SourceAddr: "198.51.100.7", FlowID: "f-1", QuotedSendNumber: 0, QuotedBytes: 40},
		{Kind: impl.ErrorUnreachable, SourceAddr: "198.51.100.7", FlowID: "f-1", QuotedSendNumber: 1, QuotedBytes: -1},
	}
	for _, bad := range cases {
		if _, err := c.ReceiveReport(bad); !errors.Is(err, impl.ErrInvalidReport) {
			t.Fatalf("ReceiveReport(%+v) error = %v, want ErrInvalidReport", bad, err)
		}
	}
}

func TestFlowsSortedAndLookup(t *testing.T) {
	c := newCorrelator()
	mustFlow(t, c, "f-c")
	mustFlow(t, c, "f-a")
	mustFlow(t, c, "f-b")
	flows := c.Flows()
	if len(flows) != 3 {
		t.Fatalf("flows = %d, want 3", len(flows))
	}
	want := []string{"f-a", "f-b", "f-c"}
	for i := range want {
		if flows[i].FlowID != want[i] {
			t.Fatalf("flow order = %q at %d, want %q", flows[i].FlowID, i, want[i])
		}
	}
	if _, ok := c.FlowOf("f-missing"); ok {
		t.Fatalf("FlowOf(f-missing) found, want missing")
	}
}

func TestSendWindowRetainedRecords(t *testing.T) {
	c := newCorrelator()
	mustFlow(t, c, "f-1")
	mustSend(t, c, "f-1", 7, 700)
	mustSend(t, c, "f-1", 3, 300)
	mustSend(t, c, "f-1", 5, 500)
	window, err := c.SendWindow("f-1")
	if err != nil {
		t.Fatalf("SendWindow failed: %v", err)
	}
	numbers := []int{3, 5, 7}
	payloads := []int{300, 500, 700}
	for i := range numbers {
		if window[i].SendNumber != numbers[i] || window[i].PayloadLen != payloads[i] {
			t.Fatalf("window[%d] = %+v, want number %d payload %d", i, window[i], numbers[i], payloads[i])
		}
	}
	if _, err := c.SendWindow("f-missing"); !errors.Is(err, impl.ErrFlowNotFound) {
		t.Fatalf("unknown flow window error = %v, want ErrFlowNotFound", err)
	}
}

func TestSnapshotRestoreKeepsDedupeAndBudget(t *testing.T) {
	c := newCorrelator()
	mustFlow(t, c, "f-1")
	mustSend(t, c, "f-1", 1, 100)
	if _, err := c.ReceiveReport(report(impl.ErrorUnreachable, "f-1", 1, 40)); err != nil {
		t.Fatalf("ReceiveReport failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := impl.NewIcmpErrorCorrelator(impl.CorrelatorConfig{
		MaxFlows:      4,
		MaxSendWindow: 3,
		BudgetLimit:   2,
		BudgetWindow:  time.Minute,
		MinQuoteBytes: 8,
	})
	other.SetNow(corrBase.Add(time.Hour))
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	flow, ok := other.FlowOf("f-1")
	if !ok || flow.State != impl.FlowClosed || flow.ErrorCount != 1 {
		t.Fatalf("restored flow = %+v, %v; want closed with one error", flow, ok)
	}
	decision, err := other.ReceiveReport(report(impl.ErrorUnreachable, "f-1", 1, 40))
	if err != nil {
		t.Fatalf("ReceiveReport after restore failed: %v", err)
	}
	if !decision.Duplicate || decision.Applied {
		t.Fatalf("restored duplicate decision = %+v, want duplicate", decision)
	}
	if used, limit := other.BudgetUsage(); used != 1 || limit != 2 {
		t.Fatalf("restored budget = %d of %d, want 1 of 2", used, limit)
	}
	if err := other.Restore([]byte("[broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if flow, ok := other.FlowOf("f-1"); !ok || flow.State != impl.FlowClosed {
		t.Fatalf("flow lost after rejected restore: %+v, %v", flow, ok)
	}
}

func TestConcurrentDuplicateReports(t *testing.T) {
	c := newCorrelator()
	mustFlow(t, c, "f-1")
	mustSend(t, c, "f-1", 1, 100)
	const workers = 8
	decisions := make([]impl.Decision, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			decisions[i], errs[i] = c.ReceiveReport(report(impl.ErrorUnreachable, "f-1", 1, 40))
		}(i)
	}
	wg.Wait()
	applied, duplicates := 0, 0
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
		if decisions[i].Applied {
			applied++
		}
		if decisions[i].Duplicate {
			duplicates++
		}
	}
	if applied != 1 || duplicates != workers-1 {
		t.Fatalf("applied = %d, duplicates = %d; want 1 and %d", applied, duplicates, workers-1)
	}
	flow, ok := c.FlowOf("f-1")
	if !ok || flow.ErrorCount != 1 {
		t.Fatalf("flow after concurrent reports = %+v, %v; want one error", flow, ok)
	}
	if c.DiscardedCount() != 0 {
		t.Fatalf("discarded = %d, want 0", c.DiscardedCount())
	}
	if used, _ := c.BudgetUsage(); used != 1 {
		t.Fatalf("budget used = %d, want 1", used)
	}
}
