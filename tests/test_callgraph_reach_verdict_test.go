package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-10"
)

func newVerdictModule() *impl.CallgraphReachVerdict {
	return impl.NewCallgraphReachVerdict(impl.VerdictConfig{
		MaxFunctions:   16,
		MaxEdges:       32,
		MaxGenerations: 8,
	})
}

func addFunction(t *testing.T, v *impl.CallgraphReachVerdict, id string, vulnerable bool) impl.Function {
	t.Helper()
	function, err := v.AddFunction(id, vulnerable)
	if err != nil {
		t.Fatalf("AddFunction(%q, %v) failed: %v", id, vulnerable, err)
	}
	return function
}

func addCallEdge(t *testing.T, v *impl.CallgraphReachVerdict, from, to string, resolved bool) impl.CallEdge {
	t.Helper()
	edge, err := v.AddCallEdge(from, to, resolved)
	if err != nil {
		t.Fatalf("AddCallEdge(%q, %q, %v) failed: %v", from, to, resolved, err)
	}
	return edge
}

func setEntries(t *testing.T, v *impl.CallgraphReachVerdict, ids ...string) {
	t.Helper()
	if err := v.SetEntryPoints(ids); err != nil {
		t.Fatalf("SetEntryPoints(%v) failed: %v", ids, err)
	}
}

func evaluateVerdict(t *testing.T, v *impl.CallgraphReachVerdict) impl.Verdict {
	t.Helper()
	verdict, err := v.Evaluate()
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	return verdict
}

func chainABC(t *testing.T, v *impl.CallgraphReachVerdict, lastResolved bool) {
	t.Helper()
	addFunction(t, v, "a", false)
	addFunction(t, v, "b", false)
	addFunction(t, v, "c", true)
	addCallEdge(t, v, "a", "b", true)
	addCallEdge(t, v, "b", "c", lastResolved)
	setEntries(t, v, "a")
}

func TestAddFunctionValidation(t *testing.T) {
	v := newVerdictModule()
	cfg := v.Config()
	if cfg.MaxFunctions != 16 || cfg.MaxEdges != 32 || cfg.MaxGenerations != 8 {
		t.Fatalf("Config = %+v, want default limits", cfg)
	}
	if _, err := v.AddFunction("  ", false); !errors.Is(err, impl.ErrInvalidFunction) {
		t.Fatalf("blank function error = %v, want ErrInvalidFunction", err)
	}
	function := addFunction(t, v, "f-a", true)
	if function.ID != "f-a" || !function.Vulnerable {
		t.Fatalf("function = %+v, want f-a vulnerable", function)
	}
	if _, err := v.AddFunction("f-a", false); !errors.Is(err, impl.ErrFunctionExists) {
		t.Fatalf("duplicate function error = %v, want ErrFunctionExists", err)
	}
	limited := impl.NewCallgraphReachVerdict(impl.VerdictConfig{MaxFunctions: 1, MaxEdges: 4, MaxGenerations: 2})
	addFunction(t, limited, "only", false)
	if _, err := limited.AddFunction("second", false); !errors.Is(err, impl.ErrFunctionLimit) {
		t.Fatalf("function over limit error = %v, want ErrFunctionLimit", err)
	}
}

func TestMarkVulnerable(t *testing.T) {
	v := newVerdictModule()
	if _, err := v.MarkVulnerable("missing", true); !errors.Is(err, impl.ErrFunctionNotFound) {
		t.Fatalf("unknown function mark error = %v, want ErrFunctionNotFound", err)
	}
	addFunction(t, v, "a", false)
	setEntries(t, v, "a")
	first := evaluateVerdict(t, v)
	unchanged, err := v.MarkVulnerable("a", false)
	if err != nil {
		t.Fatalf("MarkVulnerable same value failed: %v", err)
	}
	if unchanged.Vulnerable {
		t.Fatalf("function = %+v, want still not vulnerable", unchanged)
	}
	if reused := evaluateVerdict(t, v); reused.Generation != first.Generation {
		t.Fatalf("generation after same value = %d, want %d", reused.Generation, first.Generation)
	}
	marked, err := v.MarkVulnerable("a", true)
	if err != nil {
		t.Fatalf("MarkVulnerable change failed: %v", err)
	}
	if !marked.Vulnerable {
		t.Fatalf("function = %+v, want vulnerable", marked)
	}
	second := evaluateVerdict(t, v)
	if second.Generation <= first.Generation {
		t.Fatalf("generation after change = %d, want above %d", second.Generation, first.Generation)
	}
	if !reflect.DeepEqual(second.VulnerableReachable, []string{"a"}) {
		t.Fatalf("vulnerable reachable = %v, want [a]", second.VulnerableReachable)
	}
}

func TestAddEdgeValidation(t *testing.T) {
	v := newVerdictModule()
	if _, err := v.AddCallEdge("", "b", true); !errors.Is(err, impl.ErrInvalidEdge) {
		t.Fatalf("blank from error = %v, want ErrInvalidEdge", err)
	}
	if _, err := v.AddCallEdge("a", "  ", true); !errors.Is(err, impl.ErrInvalidEdge) {
		t.Fatalf("blank to error = %v, want ErrInvalidEdge", err)
	}
	addFunction(t, v, "a", false)
	addFunction(t, v, "b", false)
	if _, err := v.AddCallEdge("a", "a", true); !errors.Is(err, impl.ErrInvalidEdge) {
		t.Fatalf("self edge error = %v, want ErrInvalidEdge", err)
	}
	if _, err := v.AddCallEdge("a", "missing", true); !errors.Is(err, impl.ErrFunctionNotFound) {
		t.Fatalf("unknown target error = %v, want ErrFunctionNotFound", err)
	}
	edge := addCallEdge(t, v, "a", "b", false)
	if edge.From != "a" || edge.To != "b" || edge.Resolved {
		t.Fatalf("edge = %+v, want unresolved a to b", edge)
	}
	if _, err := v.AddCallEdge("a", "b", false); !errors.Is(err, impl.ErrEdgeExists) {
		t.Fatalf("duplicate edge error = %v, want ErrEdgeExists", err)
	}
	limited := impl.NewCallgraphReachVerdict(impl.VerdictConfig{MaxFunctions: 4, MaxEdges: 1, MaxGenerations: 2})
	addFunction(t, limited, "a", false)
	addFunction(t, limited, "b", false)
	addFunction(t, limited, "c", false)
	addCallEdge(t, limited, "a", "b", true)
	if _, err := limited.AddCallEdge("a", "c", true); !errors.Is(err, impl.ErrEdgeLimit) {
		t.Fatalf("edge over limit error = %v, want ErrEdgeLimit", err)
	}
}

func TestSetEntryPointsValidation(t *testing.T) {
	v := newVerdictModule()
	if err := v.SetEntryPoints(nil); !errors.Is(err, impl.ErrInvalidEntries) {
		t.Fatalf("nil entries error = %v, want ErrInvalidEntries", err)
	}
	if err := v.SetEntryPoints([]string{}); !errors.Is(err, impl.ErrInvalidEntries) {
		t.Fatalf("empty entries error = %v, want ErrInvalidEntries", err)
	}
	addFunction(t, v, "a", false)
	addFunction(t, v, "b", false)
	if err := v.SetEntryPoints([]string{"a", "missing"}); !errors.Is(err, impl.ErrFunctionNotFound) {
		t.Fatalf("unknown entry error = %v, want ErrFunctionNotFound", err)
	}
	setEntries(t, v, "b", "a")
	verdict := evaluateVerdict(t, v)
	if !reflect.DeepEqual(verdict.EntryPoints, []string{"a", "b"}) {
		t.Fatalf("entry points = %v, want sorted [a b]", verdict.EntryPoints)
	}
	if !reflect.DeepEqual(verdict.Reachable, []string{"a", "b"}) {
		t.Fatalf("reachable = %v, want [a b]", verdict.Reachable)
	}
}

func TestEvaluateReachesVulnerable(t *testing.T) {
	v := newVerdictModule()
	chainABC(t, v, true)
	verdict := evaluateVerdict(t, v)
	if verdict.Generation < 1 {
		t.Fatalf("generation = %d, want at least 1", verdict.Generation)
	}
	if !reflect.DeepEqual(verdict.EntryPoints, []string{"a"}) {
		t.Fatalf("entries = %v, want [a]", verdict.EntryPoints)
	}
	if !reflect.DeepEqual(verdict.Reachable, []string{"a", "b", "c"}) {
		t.Fatalf("reachable = %v, want [a b c]", verdict.Reachable)
	}
	if !reflect.DeepEqual(verdict.VulnerableReachable, []string{"c"}) {
		t.Fatalf("vulnerable reachable = %v, want [c]", verdict.VulnerableReachable)
	}
	if len(verdict.Conservative) != 0 {
		t.Fatalf("conservative = %v, want none", verdict.Conservative)
	}
	if verdict.GraphDigest == "" {
		t.Fatalf("graph digest is empty")
	}
	if verdict.Stale {
		t.Fatalf("fresh verdict marked stale")
	}
	stats := v.Stats()
	if stats.Functions != 3 || stats.Edges != 2 || stats.Generations != 1 || stats.CurrentGeneration != verdict.Generation {
		t.Fatalf("stats = %+v, want 3 functions 2 edges 1 generation", stats)
	}
}

func TestEvaluateIdempotentGeneration(t *testing.T) {
	v := newVerdictModule()
	chainABC(t, v, true)
	first := evaluateVerdict(t, v)
	second := evaluateVerdict(t, v)
	if second.Generation != first.Generation {
		t.Fatalf("second evaluation generation = %d, want %d", second.Generation, first.Generation)
	}
	if second.GraphDigest != first.GraphDigest {
		t.Fatalf("digest changed without graph change")
	}
	if !reflect.DeepEqual(second.Reachable, first.Reachable) {
		t.Fatalf("reachable changed without graph change")
	}
	if len(v.Generations()) != 1 {
		t.Fatalf("generations = %v, want one", v.Generations())
	}
}

func TestEntryAdditionInvalidates(t *testing.T) {
	v := newVerdictModule()
	addFunction(t, v, "a", false)
	addFunction(t, v, "b", true)
	addCallEdge(t, v, "a", "b", true)
	setEntries(t, v, "a")
	first := evaluateVerdict(t, v)
	if !reflect.DeepEqual(first.VulnerableReachable, []string{"b"}) {
		t.Fatalf("first vulnerable reachable = %v, want [b]", first.VulnerableReachable)
	}
	addFunction(t, v, "d", true)
	setEntries(t, v, "a", "d")
	old, ok := v.VerdictOf(first.Generation)
	if !ok {
		t.Fatalf("VerdictOf(%d) not found", first.Generation)
	}
	if !old.Stale || old.InvalidationReason == "" {
		t.Fatalf("old verdict = %+v, want stale with reason", old)
	}
	second := evaluateVerdict(t, v)
	if second.Generation <= first.Generation {
		t.Fatalf("new generation = %d, want above %d", second.Generation, first.Generation)
	}
	if !reflect.DeepEqual(second.EntryPoints, []string{"a", "d"}) {
		t.Fatalf("new entries = %v, want [a d]", second.EntryPoints)
	}
	if !reflect.DeepEqual(second.VulnerableReachable, []string{"b", "d"}) {
		t.Fatalf("new vulnerable reachable = %v, want [b d]", second.VulnerableReachable)
	}
	if got := v.Generations(); !reflect.DeepEqual(got, []int{first.Generation, second.Generation}) {
		t.Fatalf("generations = %v, want [%d %d]", got, first.Generation, second.Generation)
	}
}

func TestGraphChangeCreatesNewGeneration(t *testing.T) {
	v := newVerdictModule()
	addFunction(t, v, "a", false)
	addFunction(t, v, "b", false)
	addFunction(t, v, "c", true)
	addCallEdge(t, v, "a", "b", true)
	setEntries(t, v, "a")
	first := evaluateVerdict(t, v)
	addCallEdge(t, v, "b", "c", true)
	second := evaluateVerdict(t, v)
	if second.Generation <= first.Generation {
		t.Fatalf("generation after edge = %d, want above %d", second.Generation, first.Generation)
	}
	if second.GraphDigest == first.GraphDigest {
		t.Fatalf("digest unchanged after new edge")
	}
	if !reflect.DeepEqual(second.Reachable, []string{"a", "b", "c"}) {
		t.Fatalf("reachable after edge = %v, want [a b c]", second.Reachable)
	}
	if stale, _ := v.VerdictOf(first.Generation); !stale.Stale {
		t.Fatalf("first generation not stale after graph change")
	}
}

func TestVulnerabilityChangeCreatesNewGeneration(t *testing.T) {
	v := newVerdictModule()
	addFunction(t, v, "a", false)
	addFunction(t, v, "b", false)
	addCallEdge(t, v, "a", "b", true)
	setEntries(t, v, "a")
	first := evaluateVerdict(t, v)
	if len(first.VulnerableReachable) != 0 {
		t.Fatalf("first vulnerable reachable = %v, want none", first.VulnerableReachable)
	}
	if _, err := v.MarkVulnerable("b", true); err != nil {
		t.Fatalf("MarkVulnerable failed: %v", err)
	}
	second := evaluateVerdict(t, v)
	if second.Generation <= first.Generation {
		t.Fatalf("generation after vulnerability change = %d, want above %d", second.Generation, first.Generation)
	}
	if !reflect.DeepEqual(second.VulnerableReachable, []string{"b"}) {
		t.Fatalf("vulnerable reachable = %v, want [b]", second.VulnerableReachable)
	}
	if stale, _ := v.VerdictOf(first.Generation); !stale.Stale {
		t.Fatalf("first generation not stale after vulnerability change")
	}
}

func TestUnresolvedEdgeConservative(t *testing.T) {
	v := newVerdictModule()
	chainABC(t, v, false)
	verdict := evaluateVerdict(t, v)
	if !reflect.DeepEqual(verdict.Reachable, []string{"a", "b", "c"}) {
		t.Fatalf("reachable = %v, want [a b c]", verdict.Reachable)
	}
	if !reflect.DeepEqual(verdict.Conservative, []string{"c"}) {
		t.Fatalf("conservative = %v, want [c]", verdict.Conservative)
	}
	if !reflect.DeepEqual(verdict.VulnerableReachable, []string{"c"}) {
		t.Fatalf("vulnerable reachable = %v, want [c]", verdict.VulnerableReachable)
	}
	explanation, ok := v.Explain("c")
	if !ok || !explanation.Reachable || !explanation.Conservative {
		t.Fatalf("explanation for c = %+v, %v; want conservative reachable", explanation, ok)
	}
}

func TestResolvedGraphHasNoConservative(t *testing.T) {
	v := newVerdictModule()
	chainABC(t, v, true)
	verdict := evaluateVerdict(t, v)
	if len(verdict.Conservative) != 0 {
		t.Fatalf("conservative = %v, want none for fully resolved graph", verdict.Conservative)
	}
	if explanation, ok := v.Explain("c"); !ok || explanation.Conservative {
		t.Fatalf("explanation for c = %+v, %v; want exact reachable", explanation, ok)
	}
}

func TestHistoricalVerdictReadOnly(t *testing.T) {
	v := newVerdictModule()
	addFunction(t, v, "a", false)
	addFunction(t, v, "b", true)
	addCallEdge(t, v, "a", "b", true)
	setEntries(t, v, "a")
	first := evaluateVerdict(t, v)
	addFunction(t, v, "c", true)
	setEntries(t, v, "a", "c")
	second := evaluateVerdict(t, v)
	old, ok := v.VerdictOf(first.Generation)
	if !ok {
		t.Fatalf("VerdictOf(%d) not found", first.Generation)
	}
	if !old.Stale {
		t.Fatalf("old verdict not stale")
	}
	if !reflect.DeepEqual(old.Reachable, []string{"a", "b"}) {
		t.Fatalf("old reachable = %v, want [a b]", old.Reachable)
	}
	if !reflect.DeepEqual(old.VulnerableReachable, []string{"b"}) {
		t.Fatalf("old vulnerable reachable = %v, want [b]", old.VulnerableReachable)
	}
	old.Reachable[0] = "tampered"
	again, _ := v.VerdictOf(first.Generation)
	if again.Reachable[0] != "a" {
		t.Fatalf("historical verdict mutated through returned slice: %v", again.Reachable)
	}
	if second.Generation != again.Generation+1 {
		t.Fatalf("generation sequence = %d then %d, want consecutive", again.Generation, second.Generation)
	}
	if _, ok := v.VerdictOf(99); ok {
		t.Fatalf("VerdictOf(99) found, want none")
	}
}

func TestExplainPath(t *testing.T) {
	v := newVerdictModule()
	chainABC(t, v, true)
	verdict := evaluateVerdict(t, v)
	explanation, ok := v.Explain("c")
	if !ok {
		t.Fatalf("Explain(c) not found")
	}
	if !explanation.Reachable || explanation.Conservative {
		t.Fatalf("explanation = %+v, want exact reachable", explanation)
	}
	if explanation.Generation != verdict.Generation {
		t.Fatalf("explanation generation = %d, want %d", explanation.Generation, verdict.Generation)
	}
	if !reflect.DeepEqual(explanation.Path, []string{"a", "b", "c"}) {
		t.Fatalf("path = %v, want [a b c]", explanation.Path)
	}
	root, ok := v.Explain("a")
	if !ok || !reflect.DeepEqual(root.Path, []string{"a"}) {
		t.Fatalf("root explanation = %+v, %v; want path [a]", root, ok)
	}
	if _, ok := v.Explain("missing"); ok {
		t.Fatalf("Explain(missing) found, want none")
	}
}

func TestConcurrentEvaluateSingleGeneration(t *testing.T) {
	v := newVerdictModule()
	chainABC(t, v, true)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.Verdict, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := v.Evaluate()
			results <- verdict
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Evaluate failed: %v", err)
		}
	}
	var want impl.Verdict
	first := true
	for verdict := range results {
		if first {
			want = verdict
			first = false
			continue
		}
		if !reflect.DeepEqual(verdict, want) {
			t.Fatalf("concurrent verdict = %+v, want %+v", verdict, want)
		}
	}
	if len(v.Generations()) != 1 {
		t.Fatalf("generations = %v, want one after concurrent evaluate", v.Generations())
	}
	if stats := v.Stats(); stats.Generations != 1 || stats.CurrentGeneration != want.Generation {
		t.Fatalf("stats = %+v, want single current generation %d", stats, want.Generation)
	}
}

func TestSnapshotRestoreKeepsGenerations(t *testing.T) {
	v := newVerdictModule()
	addFunction(t, v, "a", false)
	addFunction(t, v, "b", true)
	addCallEdge(t, v, "a", "b", true)
	setEntries(t, v, "a")
	first := evaluateVerdict(t, v)
	addFunction(t, v, "c", false)
	setEntries(t, v, "a", "c")
	second := evaluateVerdict(t, v)
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newVerdictModule()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Generations(); !reflect.DeepEqual(got, []int{first.Generation, second.Generation}) {
		t.Fatalf("restored generations = %v, want [%d %d]", got, first.Generation, second.Generation)
	}
	old, ok := restored.VerdictOf(first.Generation)
	if !ok || !old.Stale {
		t.Fatalf("restored old verdict = %+v, %v; want stale", old, ok)
	}
	current := evaluateVerdict(t, restored)
	if current.Generation != second.Generation {
		t.Fatalf("evaluate after restore generation = %d, want retained %d", current.Generation, second.Generation)
	}
	if !reflect.DeepEqual(current.EntryPoints, []string{"a", "c"}) {
		t.Fatalf("restored entries = %v, want [a c]", current.EntryPoints)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := len(restored.Generations()); got != 2 {
		t.Fatalf("generations after bad restore = %d, want 2", got)
	}
}
