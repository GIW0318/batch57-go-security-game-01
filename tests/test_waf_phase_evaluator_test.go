package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-07"
)

func newEvaluator() *impl.WafPhaseEvaluator {
	return impl.NewWafPhaseEvaluator(impl.WafConfig{
		Phases:         []string{"headers", "body"},
		ScoreThreshold: 20,
		MaxRules:       10,
		MaxRequests:    32,
	})
}

func mustRule(t *testing.T, e *impl.WafPhaseEvaluator, rule impl.WafRule) impl.WafRule {
	t.Helper()
	got, err := e.RegisterRule(rule)
	if err != nil {
		t.Fatalf("RegisterRule(%+v) failed: %v", rule, err)
	}
	return got
}

func mustEvaluate(t *testing.T, e *impl.WafPhaseEvaluator, req impl.WafRequest) impl.WafVerdict {
	t.Helper()
	verdict, err := e.Evaluate(req)
	if err != nil {
		t.Fatalf("Evaluate(%+v) failed: %v", req, err)
	}
	return verdict
}

func TestRegisterRuleValidation(t *testing.T) {
	e := newEvaluator()
	if _, err := e.RegisterRule(impl.WafRule{ID: "  ", Phase: "headers", Action: impl.ActionBlock}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("blank rule id error = %v, want ErrInvalidRule", err)
	}
	if _, err := e.RegisterRule(impl.WafRule{ID: "r1", Phase: "cookies", Action: impl.ActionBlock}); !errors.Is(err, impl.ErrInvalidPhase) {
		t.Fatalf("unknown phase error = %v, want ErrInvalidPhase", err)
	}
	if _, err := e.RegisterRule(impl.WafRule{ID: "r1", Phase: "headers", Priority: -1, Action: impl.ActionBlock}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("negative priority error = %v, want ErrInvalidRule", err)
	}
	if _, err := e.RegisterRule(impl.WafRule{ID: "r1", Phase: "headers", Action: "drop"}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("unknown action error = %v, want ErrInvalidRule", err)
	}
	if _, err := e.RegisterRule(impl.WafRule{ID: "r1", Phase: "headers", Action: impl.ActionScore}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("zero score error = %v, want ErrInvalidRule", err)
	}
	if _, err := e.RegisterRule(impl.WafRule{ID: "r1", Phase: "headers", Action: impl.ActionBlock, Score: 5}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("block with score error = %v, want ErrInvalidRule", err)
	}
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Action: impl.ActionBlock, Match: "attack"})
	if _, err := e.RegisterRule(impl.WafRule{ID: "r1", Phase: "body", Action: impl.ActionBlock}); !errors.Is(err, impl.ErrRuleExists) {
		t.Fatalf("duplicate rule error = %v, want ErrRuleExists", err)
	}
}

func TestRegisterRuleState(t *testing.T) {
	e := newEvaluator()
	rule := mustRule(t, e, impl.WafRule{
		ID: "r1", Phase: "headers", Priority: 2, Action: impl.ActionBlock, Match: "attack",
	})
	if rule.Generation != 1 || rule.ID != "r1" || rule.Priority != 2 || rule.Match != "attack" {
		t.Fatalf("registered rule = %+v, want generation 1 with given fields", rule)
	}
	stored, ok := e.RuleStateOf("r1")
	if !ok || stored != rule {
		t.Fatalf("RuleStateOf(r1) = %+v, %v; want %+v", stored, ok, rule)
	}
	if _, ok := e.RuleStateOf("nope"); ok {
		t.Fatal("RuleStateOf(nope) found")
	}
	if got := len(e.Rules()); got != 1 {
		t.Fatalf("rule count = %d, want 1", got)
	}
}

func TestBlockTerminatesAcrossPhases(t *testing.T) {
	e := newEvaluator()
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Priority: 1, Action: impl.ActionBlock, Match: "attack"})
	mustRule(t, e, impl.WafRule{ID: "r2", Phase: "body", Priority: 1, Action: impl.ActionBlock, Match: "attack"})
	verdict := mustEvaluate(t, e, impl.WafRequest{ID: "req-1", Method: "POST", Path: "/login", Body: "attack"})
	if verdict.Action != impl.VerdictBlock || verdict.BlockedBy != "r1" || verdict.Phase != "headers" {
		t.Fatalf("verdict = %+v, want block by r1 in headers", verdict)
	}
	if verdict.Evaluated != 1 {
		t.Fatalf("evaluated count = %d, want 1", verdict.Evaluated)
	}
	trace, ok := e.Trace("req-1")
	if !ok || len(trace) != 2 {
		t.Fatalf("trace = %+v, %v; want two entries", trace, ok)
	}
	if !trace[0].Matched || !trace[1].Skipped || trace[1].Reason != impl.ReasonBlocked {
		t.Fatalf("trace entries = %+v, want first matched and second skipped by block", trace)
	}
	skipped := e.SkippedRules("req-1")
	if len(skipped) != 1 || skipped[0].RuleID != "r2" || skipped[0].Reason != impl.ReasonBlocked {
		t.Fatalf("skipped rules = %+v, want r2 blocked", skipped)
	}
}

func TestAllowSkipsOnlyItsPhase(t *testing.T) {
	e := newEvaluator()
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Priority: 1, Action: impl.ActionAllow, Match: "ok"})
	mustRule(t, e, impl.WafRule{ID: "r2", Phase: "headers", Priority: 2, Action: impl.ActionScore, Score: 10, Match: "ok"})
	mustRule(t, e, impl.WafRule{ID: "r3", Phase: "body", Priority: 1, Action: impl.ActionBlock, Match: "ok"})
	verdict := mustEvaluate(t, e, impl.WafRequest{ID: "req-2", Method: "GET", Path: "/ok", Body: "ok"})
	if verdict.Action != impl.VerdictBlock || verdict.BlockedBy != "r3" || verdict.Phase != "body" {
		t.Fatalf("verdict = %+v, want block by r3 in body", verdict)
	}
	if verdict.Score != 0 {
		t.Fatalf("verdict score = %d, want 0 because the score rule was skipped", verdict.Score)
	}
	skipped := e.SkippedRules("req-2")
	if len(skipped) != 1 || skipped[0].RuleID != "r2" || skipped[0].Reason != impl.ReasonAllow {
		t.Fatalf("skipped rules = %+v, want only r2 skipped by allow", skipped)
	}
	trace, _ := e.Trace("req-2")
	if len(trace) != 3 || !trace[0].Matched || !trace[1].Skipped || !trace[2].Matched {
		t.Fatalf("trace = %+v, want matched, skipped, matched", trace)
	}
}

func TestScoreAccumulatesToPhaseEnd(t *testing.T) {
	e := newEvaluator()
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Priority: 1, Action: impl.ActionScore, Score: 10, Match: "x"})
	mustRule(t, e, impl.WafRule{ID: "r2", Phase: "headers", Priority: 2, Action: impl.ActionScore, Score: 15, Match: "x"})
	mustRule(t, e, impl.WafRule{ID: "r3", Phase: "body", Priority: 1, Action: impl.ActionBlock, Match: "x"})
	verdict := mustEvaluate(t, e, impl.WafRequest{ID: "req-3", Method: "GET", Path: "/x", Body: "x"})
	if verdict.Action != impl.VerdictBlock || !verdict.ScoreBlocked || verdict.Phase != "headers" {
		t.Fatalf("verdict = %+v, want score block at end of headers", verdict)
	}
	if verdict.Score != 25 || verdict.BlockedBy != "" {
		t.Fatalf("verdict = %+v, want score 25 with no blocking rule", verdict)
	}
	skipped := e.SkippedRules("req-3")
	if len(skipped) != 1 || skipped[0].RuleID != "r3" || skipped[0].Reason != impl.ReasonScore {
		t.Fatalf("skipped rules = %+v, want r3 skipped by score", skipped)
	}
}

func TestScoreBelowThresholdAllows(t *testing.T) {
	e := newEvaluator()
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Priority: 1, Action: impl.ActionScore, Score: 10, Match: "x"})
	verdict := mustEvaluate(t, e, impl.WafRequest{ID: "req-4", Method: "GET", Path: "/x"})
	if verdict.Action != impl.VerdictAllow || verdict.ScoreBlocked {
		t.Fatalf("verdict = %+v, want allow below threshold", verdict)
	}
	if verdict.Score != 10 || verdict.Evaluated != 1 {
		t.Fatalf("verdict = %+v, want score 10 over one rule", verdict)
	}
	if got := len(e.SkippedRules("req-4")); got != 0 {
		t.Fatalf("skipped rule count = %d, want 0", got)
	}
}

func TestRulesEvaluateByPriority(t *testing.T) {
	e := newEvaluator()
	mustRule(t, e, impl.WafRule{ID: "r2", Phase: "headers", Priority: 5, Action: impl.ActionScore, Score: 5, Match: "z"})
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Priority: 1, Action: impl.ActionScore, Score: 10, Match: "z"})
	verdict := mustEvaluate(t, e, impl.WafRequest{ID: "req-5", Method: "GET", Path: "/z"})
	trace, ok := e.Trace("req-5")
	if !ok || len(trace) != 2 || trace[0].RuleID != "r1" || trace[1].RuleID != "r2" {
		t.Fatalf("trace order = %+v, want r1 then r2 by priority", trace)
	}
	if verdict.Score != 15 || verdict.Action != impl.VerdictAllow {
		t.Fatalf("verdict = %+v, want allow with score 15", verdict)
	}
}

func TestDuplicateRequestRejected(t *testing.T) {
	e := newEvaluator()
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Action: impl.ActionAllow})
	first := mustEvaluate(t, e, impl.WafRequest{ID: "req-6"})
	if first.Action != impl.VerdictAllow {
		t.Fatalf("first verdict = %+v, want allow", first)
	}
	if _, err := e.Evaluate(impl.WafRequest{ID: "req-6"}); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate request error = %v, want ErrRequestExists", err)
	}
	stored, ok := e.VerdictOf("req-6")
	if !ok || stored != first {
		t.Fatalf("stored verdict = %+v, %v; want first verdict", stored, ok)
	}
}

func TestUnknownRequestQueries(t *testing.T) {
	e := newEvaluator()
	if _, ok := e.Trace("missing"); ok {
		t.Fatal("Trace(missing) found")
	}
	if got := e.SkippedRules("missing"); len(got) != 0 {
		t.Fatalf("SkippedRules(missing) = %+v, want empty", got)
	}
	if _, ok := e.VerdictOf("missing"); ok {
		t.Fatal("VerdictOf(missing) found")
	}
	if _, ok := e.RuleStateOf("missing"); ok {
		t.Fatal("RuleStateOf(missing) found")
	}
	if got := e.Generation(); got != 1 {
		t.Fatalf("initial generation = %d, want 1", got)
	}
}

func TestReplaceRuleSetNewGeneration(t *testing.T) {
	e := newEvaluator()
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Priority: 1, Action: impl.ActionBlock, Match: "bad"})
	old := mustEvaluate(t, e, impl.WafRequest{ID: "old-1", Body: "bad"})
	if old.Generation != 1 || old.Action != impl.VerdictBlock {
		t.Fatalf("old verdict = %+v, want block at generation 1", old)
	}
	generation, err := e.ReplaceRuleSet([]impl.WafRule{
		{ID: "r2", Phase: "headers", Priority: 1, Action: impl.ActionAllow},
	})
	if err != nil {
		t.Fatalf("ReplaceRuleSet failed: %v", err)
	}
	if generation != 2 || e.Generation() != 2 {
		t.Fatalf("generation = %d, %d; want 2", generation, e.Generation())
	}
	fresh := mustEvaluate(t, e, impl.WafRequest{ID: "new-1", Body: "bad"})
	if fresh.Generation != 2 || fresh.Action != impl.VerdictAllow {
		t.Fatalf("fresh verdict = %+v, want allow at generation 2", fresh)
	}
	stored, ok := e.VerdictOf("old-1")
	if !ok || stored.Generation != 1 || stored.BlockedBy != "r1" {
		t.Fatalf("old stored verdict = %+v, %v; want unchanged generation 1", stored, ok)
	}
	rules := e.Rules()
	if len(rules) != 1 || rules[0].ID != "r2" || rules[0].Generation != 2 {
		t.Fatalf("rules after replace = %+v, want only r2 at generation 2", rules)
	}
}

func TestReplaceInvalidRuleSetKeepsOld(t *testing.T) {
	e := newEvaluator()
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Action: impl.ActionAllow})
	if _, err := e.ReplaceRuleSet([]impl.WafRule{
		{ID: "r2", Phase: "cookies", Action: impl.ActionBlock},
	}); !errors.Is(err, impl.ErrInvalidPhase) {
		t.Fatalf("invalid phase replace error = %v, want ErrInvalidPhase", err)
	}
	if _, err := e.ReplaceRuleSet([]impl.WafRule{
		{ID: "r2", Phase: "headers", Action: impl.ActionAllow},
		{ID: "r2", Phase: "body", Action: impl.ActionAllow},
	}); !errors.Is(err, impl.ErrRuleExists) {
		t.Fatalf("duplicate replace error = %v, want ErrRuleExists", err)
	}
	if got := e.Generation(); got != 1 {
		t.Fatalf("generation after rejected replace = %d, want 1", got)
	}
	rules := e.Rules()
	if len(rules) != 1 || rules[0].ID != "r1" {
		t.Fatalf("rules after rejected replace = %+v, want r1 only", rules)
	}
	if verdict := mustEvaluate(t, e, impl.WafRequest{ID: "req-7"}); verdict.Action != impl.VerdictAllow {
		t.Fatalf("verdict after rejected replace = %+v, want allow", verdict)
	}
}

func TestRuleLimit(t *testing.T) {
	e := impl.NewWafPhaseEvaluator(impl.WafConfig{
		Phases: []string{"headers", "body"}, ScoreThreshold: 20, MaxRules: 2, MaxRequests: 8,
	})
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Action: impl.ActionAllow})
	mustRule(t, e, impl.WafRule{ID: "r2", Phase: "body", Action: impl.ActionAllow})
	if _, err := e.RegisterRule(impl.WafRule{ID: "r3", Phase: "headers", Action: impl.ActionAllow}); !errors.Is(err, impl.ErrRuleLimit) {
		t.Fatalf("register over limit error = %v, want ErrRuleLimit", err)
	}
	if _, err := e.ReplaceRuleSet([]impl.WafRule{
		{ID: "a", Phase: "headers", Action: impl.ActionAllow},
		{ID: "b", Phase: "headers", Action: impl.ActionAllow},
		{ID: "c", Phase: "body", Action: impl.ActionAllow},
	}); !errors.Is(err, impl.ErrRuleLimit) {
		t.Fatalf("replace over limit error = %v, want ErrRuleLimit", err)
	}
	if got := e.Generation(); got != 1 {
		t.Fatalf("generation after rejected replace = %d, want 1", got)
	}
}

func TestSnapshotRestoreKeepsTraces(t *testing.T) {
	e := newEvaluator()
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Priority: 1, Action: impl.ActionBlock, Match: "attack"})
	mustRule(t, e, impl.WafRule{ID: "r2", Phase: "body", Priority: 1, Action: impl.ActionBlock, Match: "attack"})
	want := mustEvaluate(t, e, impl.WafRequest{ID: "req-8", Body: "attack"})
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newEvaluator()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Generation(); got != 1 {
		t.Fatalf("restored generation = %d, want 1", got)
	}
	gotVerdict, ok := restored.VerdictOf("req-8")
	if !ok || gotVerdict != want {
		t.Fatalf("restored verdict = %+v, %v; want %+v", gotVerdict, ok, want)
	}
	gotTrace, ok := restored.Trace("req-8")
	wantTrace, _ := e.Trace("req-8")
	if !ok || !reflect.DeepEqual(gotTrace, wantTrace) {
		t.Fatalf("restored trace = %+v, want %+v", gotTrace, wantTrace)
	}
	if skipped := restored.SkippedRules("req-8"); len(skipped) != 1 || skipped[0].RuleID != "r2" {
		t.Fatalf("restored skipped = %+v, want r2", skipped)
	}
	if _, err := restored.Evaluate(impl.WafRequest{ID: "req-8"}); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate after restore error = %v, want ErrRequestExists", err)
	}
	if verdict := mustEvaluate(t, restored, impl.WafRequest{ID: "req-9"}); verdict.Action != impl.VerdictAllow {
		t.Fatalf("fresh verdict after restore = %+v, want allow", verdict)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.VerdictOf("req-8"); !ok {
		t.Fatal("verdict lost after bad restore")
	}
}

func TestTraceRecordsSkippedAndUnmatched(t *testing.T) {
	e := newEvaluator()
	mustRule(t, e, impl.WafRule{ID: "r0", Phase: "headers", Priority: 1, Action: impl.ActionBlock, Match: "nomatch"})
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Priority: 2, Action: impl.ActionAllow, Match: "k"})
	mustRule(t, e, impl.WafRule{ID: "r2", Phase: "headers", Priority: 3, Action: impl.ActionScore, Score: 5, Match: "k"})
	mustRule(t, e, impl.WafRule{ID: "r3", Phase: "body", Priority: 1, Action: impl.ActionBlock, Match: "k"})
	verdict := mustEvaluate(t, e, impl.WafRequest{ID: "req-10", Body: "k"})
	if verdict.Action != impl.VerdictBlock || verdict.BlockedBy != "r3" {
		t.Fatalf("verdict = %+v, want block by r3", verdict)
	}
	trace, _ := e.Trace("req-10")
	if len(trace) != 4 {
		t.Fatalf("trace length = %d, want 4", len(trace))
	}
	if trace[0].Matched || trace[0].Skipped {
		t.Fatalf("unmatched entry = %+v, want evaluated and not skipped", trace[0])
	}
	if !trace[1].Matched || trace[1].Skipped {
		t.Fatalf("allow entry = %+v, want matched and not skipped", trace[1])
	}
	if !trace[2].Skipped || trace[2].Reason != impl.ReasonAllow || trace[2].Score != 0 {
		t.Fatalf("score entry = %+v, want skipped by allow without score", trace[2])
	}
	if !trace[3].Matched || trace[3].Skipped {
		t.Fatalf("block entry = %+v, want matched and not skipped", trace[3])
	}
	if verdict.Score != 0 {
		t.Fatalf("verdict score = %d, want 0", verdict.Score)
	}
}

func TestConcurrentSameRequestSingleTrace(t *testing.T) {
	e := newEvaluator()
	mustRule(t, e, impl.WafRule{ID: "r1", Phase: "headers", Priority: 1, Action: impl.ActionBlock, Match: "spray"})
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.Evaluate(impl.WafRequest{ID: "req-11", Body: "spray"})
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
		case errors.Is(err, impl.ErrRequestExists):
		default:
			t.Fatalf("concurrent evaluate error = %v, want nil or ErrRequestExists", err)
		}
	}
	if success != 1 {
		t.Fatalf("successful evaluations = %d, want exactly 1", success)
	}
	verdict, ok := e.VerdictOf("req-11")
	if !ok || verdict.Action != impl.VerdictBlock || verdict.BlockedBy != "r1" {
		t.Fatalf("stored verdict = %+v, %v; want block by r1", verdict, ok)
	}
}
