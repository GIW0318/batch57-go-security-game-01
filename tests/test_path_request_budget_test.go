package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-29"
)

func newBudget(t *testing.T, maxRequests, tickBudget int) *impl.PathRequestBudget {
	t.Helper()
	return impl.NewPathRequestBudget(impl.PathConfig{MaxRequests: maxRequests, TickBudget: tickBudget})
}

func submitPath(t *testing.T, b *impl.PathRequestBudget, req impl.PathRequest) impl.PathResult {
	t.Helper()
	res, err := b.SubmitPath(req)
	if err != nil {
		t.Fatalf("SubmitPath(%+v) failed: %v", req, err)
	}
	return res
}

func resultOf(t *testing.T, b *impl.PathRequestBudget, requestID string) impl.PathResult {
	t.Helper()
	res, ok := b.ResultOf(requestID)
	if !ok {
		t.Fatalf("ResultOf(%q) not found", requestID)
	}
	return res
}

func TestSubmitPathValidatesInputs(t *testing.T) {
	b := newBudget(t, 3, 4)
	if _, err := b.SubmitPath(impl.PathRequest{RequestID: " ", Priority: impl.PriorityLow}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.SubmitPath(impl.PathRequest{RequestID: "t-0", Priority: 4}); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("bad priority error = %v, want ErrInvalidPriority", err)
	}
	first := submitPath(t, b, impl.PathRequest{RequestID: "t-1", Priority: impl.PriorityLow})
	if first.State != impl.PathPending || first.Seq == 0 || first.Tick != 0 {
		t.Fatalf("new request = %+v, want pending with sequence on tick zero", first)
	}
	submitPath(t, b, impl.PathRequest{RequestID: "t-2", Priority: impl.PriorityLow})
	submitPath(t, b, impl.PathRequest{RequestID: "t-3", Priority: impl.PriorityLow})
	if _, err := b.SubmitPath(impl.PathRequest{RequestID: "t-4", Priority: impl.PriorityLow}); !errors.Is(err, impl.ErrRequestLimit) {
		t.Fatalf("over limit error = %v, want ErrRequestLimit", err)
	}
}

func TestSettleSolvesInPriorityOrder(t *testing.T) {
	b := newBudget(t, 8, 3)
	submitPath(t, b, impl.PathRequest{RequestID: "low", Priority: impl.PriorityLow})
	submitPath(t, b, impl.PathRequest{RequestID: "high", Priority: impl.PriorityHigh})
	submitPath(t, b, impl.PathRequest{RequestID: "mid", Priority: impl.PriorityMid})
	report, err := b.Settle()
	if err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	want := []string{"high", "mid", "low"}
	if len(report.Solved) != 3 {
		t.Fatalf("solved requests = %v, want three", report.Solved)
	}
	for i, id := range want {
		if report.Solved[i] != id {
			t.Fatalf("solved order = %v, want %v", report.Solved, want)
		}
	}
	if report.BudgetUsed != 3 || report.BudgetLeft != 0 {
		t.Fatalf("report budget = used %d left %d, want 3 and 0", report.BudgetUsed, report.BudgetLeft)
	}
}

func TestSettleDegradesOverBudget(t *testing.T) {
	b := newBudget(t, 8, 2)
	for _, id := range []string{"a", "b", "c", "d"} {
		submitPath(t, b, impl.PathRequest{RequestID: id, Priority: impl.PriorityMid})
	}
	report, err := b.Settle()
	if err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if len(report.Solved) != 2 || report.Solved[0] != "a" || report.Solved[1] != "b" {
		t.Fatalf("solved = %v, want a b", report.Solved)
	}
	if len(report.DegradedNow) != 2 || report.DegradedNow[0] != "c" || report.DegradedNow[1] != "d" {
		t.Fatalf("degraded = %v, want c d", report.DegradedNow)
	}
	if got := resultOf(t, b, "c"); got.State != impl.PathDegraded || !got.Degraded {
		t.Fatalf("over-budget request = %+v, want degraded", got)
	}
	if report.BudgetLeft != 0 {
		t.Fatalf("budget left = %d, want 0", report.BudgetLeft)
	}
}

func TestCacheHitDoesNotSpendBudget(t *testing.T) {
	b := newBudget(t, 8, 1)
	cachedPath := []impl.Cell{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 2, Y: 0}}
	if err := b.PutCache("shared", cachedPath); err != nil {
		t.Fatalf("PutCache failed: %v", err)
	}
	submitPath(t, b, impl.PathRequest{RequestID: "cached", Priority: impl.PriorityHigh, CacheKey: "shared"})
	submitPath(t, b, impl.PathRequest{RequestID: "plain", Priority: impl.PriorityLow})
	report, err := b.Settle()
	if err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if len(report.Cached) != 1 || report.Cached[0] != "cached" {
		t.Fatalf("cached = %v, want cached", report.Cached)
	}
	if len(report.Solved) != 1 || report.Solved[0] != "plain" {
		t.Fatalf("solved = %v, want plain", report.Solved)
	}
	if report.BudgetUsed != 1 || report.BudgetLeft != 0 {
		t.Fatalf("report budget = used %d left %d, want 1 and 0", report.BudgetUsed, report.BudgetLeft)
	}
	if got := resultOf(t, b, "cached"); !got.Cached || got.Cost != 0 {
		t.Fatalf("cached request = %+v, want zero cost", got)
	}
}

func TestDegradedStaysAfterNextTick(t *testing.T) {
	b := newBudget(t, 8, 1)
	submitPath(t, b, impl.PathRequest{RequestID: "a", Priority: impl.PriorityLow})
	submitPath(t, b, impl.PathRequest{RequestID: "b", Priority: impl.PriorityLow})
	if _, err := b.Settle(); err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if got := resultOf(t, b, "b"); got.State != impl.PathDegraded {
		t.Fatalf("request b = %+v, want degraded after settle", got)
	}
	report, err := b.NextTick()
	if err != nil {
		t.Fatalf("NextTick failed: %v", err)
	}
	if report.Tick != 1 || report.BudgetLeft != 1 {
		t.Fatalf("next tick report = %+v, want tick 1 with full budget", report)
	}
	if got := resultOf(t, b, "b"); got.State != impl.PathDegraded || !got.Degraded || got.Tick != 0 {
		t.Fatalf("degraded request after next tick = %+v, want unchanged degraded", got)
	}
	if report, err := b.Settle(); err != nil || len(report.Solved) != 0 || len(report.DegradedNow) != 0 {
		t.Fatalf("settle after next tick = %+v, %v; want empty", report, err)
	}
}

func TestNextTickRequiresSettledPending(t *testing.T) {
	b := newBudget(t, 8, 2)
	submitPath(t, b, impl.PathRequest{RequestID: "a", Priority: impl.PriorityLow})
	if _, err := b.NextTick(); !errors.Is(err, impl.ErrPendingRequests) {
		t.Fatalf("next tick with pending error = %v, want ErrPendingRequests", err)
	}
	if b.Tick() != 0 {
		t.Fatalf("tick after rejected advance = %d, want 0", b.Tick())
	}
	if _, err := b.Settle(); err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	report, err := b.NextTick()
	if err != nil {
		t.Fatalf("NextTick failed: %v", err)
	}
	if report.Tick != 1 || b.Tick() != 1 || b.BudgetLeft() != 2 {
		t.Fatalf("tick state = %+v tick=%d left=%d, want tick 1 with full budget", report, b.Tick(), b.BudgetLeft())
	}
}

func TestSolveRequiresRemainingBudget(t *testing.T) {
	b := newBudget(t, 8, 1)
	submitPath(t, b, impl.PathRequest{RequestID: "a", Priority: impl.PriorityLow})
	submitPath(t, b, impl.PathRequest{RequestID: "b", Priority: impl.PriorityLow})
	if _, err := b.Solve("a"); err != nil {
		t.Fatalf("Solve(a) failed: %v", err)
	}
	if _, err := b.Solve("b"); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("Solve(b) error = %v, want ErrBudgetExhausted", err)
	}
	if got := resultOf(t, b, "b"); got.State != impl.PathPending {
		t.Fatalf("request b after exhausted solve = %+v, want pending", got)
	}
	degraded, err := b.Degrade("b")
	if err != nil {
		t.Fatalf("Degrade(b) failed: %v", err)
	}
	if degraded.State != impl.PathDegraded || len(degraded.Path) != 2 {
		t.Fatalf("degraded request = %+v, want straight line of two cells", degraded)
	}
}

func TestSolveAndDegradeTerminalStates(t *testing.T) {
	b := newBudget(t, 8, 4)
	cached := []impl.Cell{{X: 0, Y: 0}, {X: 0, Y: 1}}
	if err := b.PutCache("k", cached); err != nil {
		t.Fatalf("PutCache failed: %v", err)
	}
	submitPath(t, b, impl.PathRequest{RequestID: "cached", Priority: impl.PriorityMid, CacheKey: "k"})
	got, err := b.Solve("cached")
	if err != nil {
		t.Fatalf("Solve(cached) failed: %v", err)
	}
	if !got.Cached || got.Cost != 0 || len(got.Path) != 2 {
		t.Fatalf("solved cached request = %+v, want cached path at zero cost", got)
	}
	submitPath(t, b, impl.PathRequest{RequestID: "plain", Priority: impl.PriorityMid, Start: impl.Cell{X: 1, Y: 1}, Goal: impl.Cell{X: 4, Y: 1}})
	if _, err := b.Degrade("plain"); err != nil {
		t.Fatalf("Degrade(plain) failed: %v", err)
	}
	if _, err := b.Solve("plain"); !errors.Is(err, impl.ErrRequestSettled) {
		t.Fatalf("solve settled request error = %v, want ErrRequestSettled", err)
	}
	if _, err := b.Degrade("plain"); !errors.Is(err, impl.ErrRequestSettled) {
		t.Fatalf("degrade settled request error = %v, want ErrRequestSettled", err)
	}
	if _, err := b.Solve("missing"); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("solve missing request error = %v, want ErrRequestNotFound", err)
	}
}

func TestSettleWithNoPendingIsEmpty(t *testing.T) {
	b := newBudget(t, 8, 2)
	report, err := b.Settle()
	if err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if len(report.Solved) != 0 || len(report.Cached) != 0 || len(report.DegradedNow) != 0 {
		t.Fatalf("empty settle report = %+v, want all empty", report)
	}
	if report.BudgetUsed != 0 || report.BudgetLeft != 2 || report.Tick != 0 {
		t.Fatalf("empty settle budget = %+v, want tick 0 with full budget", report)
	}
}

func TestPendingKeepsPriorityAndSequenceOrder(t *testing.T) {
	b := newBudget(t, 8, 2)
	submitPath(t, b, impl.PathRequest{RequestID: "low", Priority: impl.PriorityLow})
	submitPath(t, b, impl.PathRequest{RequestID: "high-1", Priority: impl.PriorityHigh})
	submitPath(t, b, impl.PathRequest{RequestID: "high-2", Priority: impl.PriorityHigh})
	submitPath(t, b, impl.PathRequest{RequestID: "mid", Priority: impl.PriorityMid})
	pending := b.Pending()
	if len(pending) != 4 {
		t.Fatalf("pending count = %d, want 4", len(pending))
	}
	want := []string{"high-1", "high-2", "mid", "low"}
	for i, id := range want {
		if pending[i].RequestID != id {
			t.Fatalf("pending order = %v, want %v", pending, want)
		}
	}
	if _, err := b.Settle(); err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if got := b.Pending(); len(got) != 0 {
		t.Fatalf("pending after settle = %+v, want empty", got)
	}
}

func TestUnknownQueriesAndCacheValidation(t *testing.T) {
	b := newBudget(t, 8, 2)
	if _, ok := b.ResultOf("missing"); ok {
		t.Fatalf("ResultOf(missing) found, want missing")
	}
	if b.CacheHit("missing") {
		t.Fatalf("CacheHit(missing) reported a hit")
	}
	if err := b.PutCache(" ", []impl.Cell{{X: 0, Y: 0}}); !errors.Is(err, impl.ErrInvalidCacheKey) {
		t.Fatalf("blank cache key error = %v, want ErrInvalidCacheKey", err)
	}
	if err := b.PutCache("k", nil); !errors.Is(err, impl.ErrInvalidCacheKey) {
		t.Fatalf("empty cache path error = %v, want ErrInvalidCacheKey", err)
	}
}

func TestConcurrentSubmitAssignsUniqueSequence(t *testing.T) {
	b := newBudget(t, 64, 4)
	const workers = 24
	type outcome struct {
		res impl.PathResult
		err error
	}
	results := make(chan outcome, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := b.SubmitPath(impl.PathRequest{
				RequestID: fmt.Sprintf("t-%02d", i),
				Priority:  impl.PriorityMid,
			})
			results <- outcome{res: res, err: err}
		}(i)
	}
	wg.Wait()
	close(results)
	seqs := make(map[uint64]bool)
	for item := range results {
		if item.err != nil {
			t.Fatalf("concurrent SubmitPath failed: %v", item.err)
		}
		if item.res.Seq == 0 || seqs[item.res.Seq] {
			t.Fatalf("sequence %d is zero or duplicated", item.res.Seq)
		}
		seqs[item.res.Seq] = true
	}
	if len(seqs) != workers {
		t.Fatalf("distinct sequences = %d, want %d", len(seqs), workers)
	}
	if got := b.Pending(); len(got) != workers {
		t.Fatalf("pending count = %d, want %d", len(got), workers)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	b := newBudget(t, 8, 3)
	submitPath(t, b, impl.PathRequest{RequestID: "a", Priority: impl.PriorityLow})
	submitPath(t, b, impl.PathRequest{RequestID: "b", Priority: impl.PriorityMid})
	submitPath(t, b, impl.PathRequest{RequestID: "c", Priority: impl.PriorityHigh, CacheKey: "shared"})
	if _, err := b.Solve("a"); err != nil {
		t.Fatalf("Solve(a) failed: %v", err)
	}
	if _, err := b.Degrade("b"); err != nil {
		t.Fatalf("Degrade(b) failed: %v", err)
	}
	if err := b.PutCache("shared", []impl.Cell{{X: 0, Y: 0}, {X: 0, Y: 2}}); err != nil {
		t.Fatalf("PutCache failed: %v", err)
	}

	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBudget(t, 8, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := resultOf(t, restored, "a"); got.State != impl.PathSolved {
		t.Fatalf("restored a = %+v, want solved", got)
	}
	if got := resultOf(t, restored, "b"); got.State != impl.PathDegraded {
		t.Fatalf("restored b = %+v, want degraded", got)
	}
	if got := resultOf(t, restored, "c"); got.State != impl.PathPending {
		t.Fatalf("restored c = %+v, want pending", got)
	}
	if restored.BudgetLeft() != 2 || restored.Tick() != 0 {
		t.Fatalf("restored budget = left %d tick %d, want 2 and 0", restored.BudgetLeft(), restored.Tick())
	}
	if !restored.CacheHit("c") {
		t.Fatalf("restored cache lost the shared key")
	}
	report, err := restored.Settle()
	if err != nil {
		t.Fatalf("Settle after restore failed: %v", err)
	}
	if len(report.Cached) != 1 || report.Cached[0] != "c" {
		t.Fatalf("settle after restore cached = %v, want c", report.Cached)
	}
	if report.BudgetLeft != 2 {
		t.Fatalf("budget left after cached settle = %d, want 2", report.BudgetLeft)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	b := newBudget(t, 8, 2)
	submitPath(t, b, impl.PathRequest{RequestID: "a", Priority: impl.PriorityLow})
	if err := b.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("broken snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("wrong version error = %v, want ErrBadSnapshot", err)
	}
	if got := resultOf(t, b, "a"); got.State != impl.PathPending {
		t.Fatalf("request after bad restore = %+v, want unchanged pending", got)
	}
}

func TestSolvedAndDegradedPaths(t *testing.T) {
	b := newBudget(t, 8, 4)
	submitPath(t, b, impl.PathRequest{
		RequestID: "stair",
		Priority:  impl.PriorityMid,
		Start:     impl.Cell{X: 0, Y: 0},
		Goal:      impl.Cell{X: 2, Y: 3},
	})
	solved, err := b.Solve("stair")
	if err != nil {
		t.Fatalf("Solve(stair) failed: %v", err)
	}
	if len(solved.Path) != 6 {
		t.Fatalf("solved path length = %d, want 6", len(solved.Path))
	}
	if solved.Path[0] != (impl.Cell{X: 0, Y: 0}) || solved.Path[5] != (impl.Cell{X: 2, Y: 3}) {
		t.Fatalf("solved path endpoints = %v to %v, want start and goal", solved.Path[0], solved.Path[5])
	}
	submitPath(t, b, impl.PathRequest{
		RequestID: "fallback",
		Priority:  impl.PriorityLow,
		Start:     impl.Cell{X: 5, Y: 5},
		Goal:      impl.Cell{X: 5, Y: 9},
	})
	degraded, err := b.Degrade("fallback")
	if err != nil {
		t.Fatalf("Degrade(fallback) failed: %v", err)
	}
	if len(degraded.Path) != 2 || degraded.Path[0] != (impl.Cell{X: 5, Y: 5}) || degraded.Path[1] != (impl.Cell{X: 5, Y: 9}) {
		t.Fatalf("degraded path = %+v, want start to goal straight line", degraded.Path)
	}
}
