package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-safety-net-06"
)

func newJournal() *impl.RateDecisionJournal {
	return impl.NewRateDecisionJournal(impl.RateJournalConfig{
		WindowTicks:  10,
		DefaultLimit: 2,
		MaxSubjects:  8,
		MaxRecords:   100,
		MaxRevisions: 8,
	})
}

func newJournalWith(cfg impl.RateJournalConfig) *impl.RateDecisionJournal {
	return impl.NewRateDecisionJournal(cfg)
}

func evaluate(t *testing.T, j *impl.RateDecisionJournal, subject string, tick int64) impl.Decision {
	t.Helper()
	decision, err := j.Evaluate(subject, tick)
	if err != nil {
		t.Fatalf("Evaluate(%q, %d) failed: %v", subject, tick, err)
	}
	return decision
}

func TestEvaluateRejectsInvalidInput(t *testing.T) {
	j := newJournal()
	if _, err := j.Evaluate("", 1); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("blank subject error = %v, want ErrInvalidSubject", err)
	}
	if _, err := j.Evaluate("peer-1", -1); !errors.Is(err, impl.ErrInvalidTick) {
		t.Fatalf("negative tick error = %v, want ErrInvalidTick", err)
	}
	if _, err := j.Replay(1); !errors.Is(err, impl.ErrDecisionNotFound) {
		t.Fatalf("replay of unknown decision error = %v, want ErrDecisionNotFound", err)
	}
}

func TestWindowBoundaryCountsOnce(t *testing.T) {
	j := newJournal()
	first := evaluate(t, j, "peer-1", 9)
	if first.WindowSeq != 0 {
		t.Fatalf("tick 9 window = %d, want 0", first.WindowSeq)
	}
	if first.UsedBefore != 0 || first.UsedAfter != 1 {
		t.Fatalf("tick 9 usage = %d/%d, want 0/1", first.UsedBefore, first.UsedAfter)
	}
	second := evaluate(t, j, "peer-1", 10)
	if second.WindowSeq != 1 {
		t.Fatalf("tick 10 window = %d, want 1", second.WindowSeq)
	}
	if second.UsedBefore != 0 || second.UsedAfter != 1 {
		t.Fatalf("tick 10 usage = %d/%d, want 0/1", second.UsedBefore, second.UsedAfter)
	}
	summary, ok := j.WindowSummaryOf(0)
	if !ok {
		t.Fatalf("WindowSummaryOf(0) not found")
	}
	if summary.Used["peer-1"] != 1 {
		t.Fatalf("window 0 usage = %d, want 1", summary.Used["peer-1"])
	}
}

func TestSubjectAllowedUntilLimit(t *testing.T) {
	j := newJournal()
	evaluate(t, j, "peer-1", 1)
	evaluate(t, j, "peer-1", 2)
	blocked := evaluate(t, j, "peer-1", 3)
	if blocked.Allowed {
		t.Fatalf("third decision allowed, want blocked")
	}
	if blocked.UsedBefore != 2 || blocked.UsedAfter != 2 {
		t.Fatalf("blocked usage = %d/%d, want 2/2", blocked.UsedBefore, blocked.UsedAfter)
	}
	summary, ok := j.WindowSummaryOf(0)
	if !ok {
		t.Fatalf("WindowSummaryOf(0) not found")
	}
	if summary.Decisions != 3 || summary.Allowed != 2 || summary.Blocked != 1 {
		t.Fatalf("window counts = %d/%d/%d, want 3/2/1", summary.Decisions, summary.Allowed, summary.Blocked)
	}
}

func TestSubjectsUseIndependentQuota(t *testing.T) {
	j := newJournal()
	evaluate(t, j, "peer-1", 1)
	evaluate(t, j, "peer-1", 2)
	if decision := evaluate(t, j, "peer-1", 3); decision.Allowed {
		t.Fatalf("peer-1 third decision allowed")
	}
	other := evaluate(t, j, "peer-2", 4)
	if !other.Allowed {
		t.Fatalf("peer-2 first decision blocked")
	}
	if other.UsedBefore != 0 || other.UsedAfter != 1 {
		t.Fatalf("peer-2 usage = %d/%d, want 0/1", other.UsedBefore, other.UsedAfter)
	}
}

func TestMidWindowRevisionAffectsNextWindowOnly(t *testing.T) {
	j := newJournal()
	first := evaluate(t, j, "peer-1", 1)
	if first.RevisionID != impl.DefaultRevisionID || first.Limit != 2 {
		t.Fatalf("first decision revision = %q limit %d, want default/2", first.RevisionID, first.Limit)
	}
	if _, err := j.PinRevision("rev-2", 5); err != nil {
		t.Fatalf("PinRevision(rev-2) failed: %v", err)
	}
	second := evaluate(t, j, "peer-1", 2)
	if second.RevisionID != impl.DefaultRevisionID || second.Limit != 2 {
		t.Fatalf("same-window revision = %q limit %d, want default/2", second.RevisionID, second.Limit)
	}
	third := evaluate(t, j, "peer-1", 11)
	if third.WindowSeq != 1 {
		t.Fatalf("revision window = %d, want 1", third.WindowSeq)
	}
	if third.RevisionID != "rev-2" || third.Limit != 5 {
		t.Fatalf("next-window revision = %q limit %d, want rev-2/5", third.RevisionID, third.Limit)
	}
	if revision, ok := j.RevisionOf(0); !ok || revision.ID != impl.DefaultRevisionID {
		t.Fatalf("RevisionOf(0) = %+v, want default", revision)
	}
	if revision := j.CurrentRevision(); revision.ID != "rev-2" || revision.Limit != 5 {
		t.Fatalf("CurrentRevision = %+v, want rev-2/5", revision)
	}
}

func TestPinRevisionValidation(t *testing.T) {
	j := newJournalWith(impl.RateJournalConfig{
		WindowTicks:  10,
		DefaultLimit: 2,
		MaxSubjects:  8,
		MaxRecords:   100,
		MaxRevisions: 2,
	})
	if _, err := j.PinRevision("", 3); !errors.Is(err, impl.ErrInvalidRevision) {
		t.Fatalf("blank revision error = %v, want ErrInvalidRevision", err)
	}
	if _, err := j.PinRevision("rev-zero", 0); !errors.Is(err, impl.ErrInvalidRevision) {
		t.Fatalf("zero limit error = %v, want ErrInvalidRevision", err)
	}
	if _, err := j.PinRevision("rev-a", 3); err != nil {
		t.Fatalf("PinRevision(rev-a) failed: %v", err)
	}
	if _, err := j.PinRevision("rev-a", 4); !errors.Is(err, impl.ErrRevisionExists) {
		t.Fatalf("duplicate revision error = %v, want ErrRevisionExists", err)
	}
	if _, err := j.PinRevision("rev-b", 4); err != nil {
		t.Fatalf("PinRevision(rev-b) failed: %v", err)
	}
	if _, err := j.PinRevision("rev-c", 5); !errors.Is(err, impl.ErrRevisionLimit) {
		t.Fatalf("third revision error = %v, want ErrRevisionLimit", err)
	}
}

func TestSealWindowRejectsAppend(t *testing.T) {
	j := newJournal()
	evaluate(t, j, "peer-1", 1)
	summary, err := j.SealWindow()
	if err != nil {
		t.Fatalf("SealWindow failed: %v", err)
	}
	if !summary.Sealed || summary.Decisions != 1 || summary.Allowed != 1 {
		t.Fatalf("sealed summary = %+v, want sealed with 1 allowed decision", summary)
	}
	if _, err := j.Evaluate("peer-1", 2); !errors.Is(err, impl.ErrWindowSealed) {
		t.Fatalf("append to sealed window error = %v, want ErrWindowSealed", err)
	}
	next := evaluate(t, j, "peer-1", 10)
	if next.WindowSeq != 1 || next.UsedBefore != 0 {
		t.Fatalf("next window decision = %+v, want window 1 with 0 used", next)
	}
}

func TestSealWindowRequiresOpenWindow(t *testing.T) {
	j := newJournal()
	if _, err := j.SealWindow(); !errors.Is(err, impl.ErrNoOpenWindow) {
		t.Fatalf("seal without window error = %v, want ErrNoOpenWindow", err)
	}
	evaluate(t, j, "peer-1", 1)
	if _, err := j.SealWindow(); err != nil {
		t.Fatalf("first seal failed: %v", err)
	}
	if _, err := j.SealWindow(); !errors.Is(err, impl.ErrWindowSealed) {
		t.Fatalf("second seal error = %v, want ErrWindowSealed", err)
	}
}

func TestReplayIsConsistent(t *testing.T) {
	j := newJournal()
	evaluate(t, j, "peer-1", 1)
	evaluate(t, j, "peer-1", 2)
	evaluate(t, j, "peer-1", 3)
	for seq := uint64(1); seq <= 3; seq++ {
		result, err := j.Replay(seq)
		if err != nil {
			t.Fatalf("Replay(%d) failed: %v", seq, err)
		}
		if !result.Consistent {
			t.Fatalf("Replay(%d) inconsistent: %+v", seq, result)
		}
		if result.ReplayedAllowed != result.RecordedAllowed {
			t.Fatalf("Replay(%d) allowed = %v, want %v", seq, result.ReplayedAllowed, result.RecordedAllowed)
		}
		if result.Limit != 2 {
			t.Fatalf("Replay(%d) limit = %d, want 2", seq, result.Limit)
		}
	}
	third, err := j.Replay(3)
	if err != nil {
		t.Fatalf("Replay(3) failed: %v", err)
	}
	if third.UsedBefore != 2 || third.RecordedAllowed {
		t.Fatalf("Replay(3) = %+v, want used 2 and blocked", third)
	}
}

func TestExplainReportsRevision(t *testing.T) {
	j := newJournal()
	evaluate(t, j, "peer-1", 1)
	if _, err := j.PinRevision("rev-2", 5); err != nil {
		t.Fatalf("PinRevision(rev-2) failed: %v", err)
	}
	evaluate(t, j, "peer-1", 11)

	second, err := j.Explain(2)
	if err != nil {
		t.Fatalf("Explain(2) failed: %v", err)
	}
	if second.RevisionID != "rev-2" || second.Limit != 5 {
		t.Fatalf("explanation revision = %q limit %d, want rev-2/5", second.RevisionID, second.Limit)
	}
	if second.UsedBefore != 0 || second.UsedAfter != 1 || !second.Allowed {
		t.Fatalf("explanation usage = %d/%d allowed=%v, want 0/1 true", second.UsedBefore, second.UsedAfter, second.Allowed)
	}
	if !second.Consistent || second.Cause != "" {
		t.Fatalf("explanation consistency = %v cause %q, want consistent and empty cause", second.Consistent, second.Cause)
	}
	first, err := j.Explain(1)
	if err != nil {
		t.Fatalf("Explain(1) failed: %v", err)
	}
	if first.RevisionID != impl.DefaultRevisionID || !first.Sealed {
		t.Fatalf("first explanation = %+v, want default revision in sealed window", first)
	}
	if _, err := j.Explain(99); !errors.Is(err, impl.ErrDecisionNotFound) {
		t.Fatalf("unknown explanation error = %v, want ErrDecisionNotFound", err)
	}
}

func TestDecisionsBySubjectOrdered(t *testing.T) {
	j := newJournal()
	evaluate(t, j, "peer-1", 1)
	evaluate(t, j, "peer-2", 2)
	evaluate(t, j, "peer-1", 11)

	decisions := j.DecisionsBySubject("peer-1")
	if len(decisions) != 2 {
		t.Fatalf("peer-1 decisions = %d, want 2", len(decisions))
	}
	if decisions[0].Seq >= decisions[1].Seq {
		t.Fatalf("decision sequence not ascending: %d then %d", decisions[0].Seq, decisions[1].Seq)
	}
	if decisions[0].WindowSeq != 0 || decisions[1].WindowSeq != 1 {
		t.Fatalf("decision windows = %d/%d, want 0/1", decisions[0].WindowSeq, decisions[1].WindowSeq)
	}
	if other := j.DecisionsBySubject("peer-2"); len(other) != 1 {
		t.Fatalf("peer-2 decisions = %d, want 1", len(other))
	}
}

func TestSubjectLimitPerWindow(t *testing.T) {
	j := newJournalWith(impl.RateJournalConfig{
		WindowTicks:  10,
		DefaultLimit: 5,
		MaxSubjects:  2,
		MaxRecords:   100,
		MaxRevisions: 8,
	})
	evaluate(t, j, "peer-1", 1)
	evaluate(t, j, "peer-2", 2)
	if _, err := j.Evaluate("peer-3", 3); !errors.Is(err, impl.ErrSubjectLimit) {
		t.Fatalf("third subject error = %v, want ErrSubjectLimit", err)
	}
	again := evaluate(t, j, "peer-1", 4)
	if !again.Allowed || again.UsedBefore != 1 {
		t.Fatalf("existing subject decision = %+v, want allowed with used 1", again)
	}
	if _, ok := j.Decision(4); ok {
		t.Fatalf("rejected subject created decision 4")
	}
}

func TestRecordLimit(t *testing.T) {
	j := newJournalWith(impl.RateJournalConfig{
		WindowTicks:  10,
		DefaultLimit: 5,
		MaxSubjects:  8,
		MaxRecords:   3,
		MaxRevisions: 8,
	})
	evaluate(t, j, "peer-1", 1)
	evaluate(t, j, "peer-2", 2)
	evaluate(t, j, "peer-3", 3)
	if _, err := j.Evaluate("peer-4", 4); !errors.Is(err, impl.ErrRecordLimit) {
		t.Fatalf("fourth record error = %v, want ErrRecordLimit", err)
	}
	if _, ok := j.Decision(4); ok {
		t.Fatalf("record limit did not stop appending")
	}
}

func TestWindowSummaryReportsRevisionAndUsage(t *testing.T) {
	j := newJournal()
	evaluate(t, j, "peer-1", 1)
	evaluate(t, j, "peer-2", 2)
	summary, ok := j.WindowSummaryOf(0)
	if !ok {
		t.Fatalf("WindowSummaryOf(0) not found")
	}
	if summary.RevisionID != impl.DefaultRevisionID || summary.Limit != 2 {
		t.Fatalf("window revision = %q limit %d, want default/2", summary.RevisionID, summary.Limit)
	}
	if summary.Used["peer-1"] != 1 || summary.Used["peer-2"] != 1 {
		t.Fatalf("window usage = %v, want one per subject", summary.Used)
	}
	if summary.Sealed {
		t.Fatalf("window 0 sealed before advancing")
	}
	evaluate(t, j, "peer-1", 10)
	sealed, ok := j.WindowSummaryOf(0)
	if !ok {
		t.Fatalf("WindowSummaryOf(0) missing after advance")
	}
	if !sealed.Sealed {
		t.Fatalf("window 0 not sealed after advancing")
	}
	if _, ok := j.WindowSummaryOf(9); ok {
		t.Fatalf("WindowSummaryOf(9) returned an unknown window")
	}
}

func TestSnapshotRestoreKeepsSealedWindow(t *testing.T) {
	j := newJournal()
	evaluate(t, j, "peer-1", 1)
	evaluate(t, j, "peer-1", 2)
	evaluate(t, j, "peer-1", 3)
	if _, err := j.SealWindow(); err != nil {
		t.Fatalf("SealWindow failed: %v", err)
	}

	data, err := j.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("Snapshot returned no bytes")
	}

	restored := newJournal()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := restored.Evaluate("peer-1", 4); !errors.Is(err, impl.ErrWindowSealed) {
		t.Fatalf("append after restore error = %v, want ErrWindowSealed", err)
	}
	next := evaluate(t, restored, "peer-1", 10)
	if next.WindowSeq != 1 || next.UsedBefore != 0 || !next.Allowed {
		t.Fatalf("post-restore window decision = %+v, want window 1 allowed from 0", next)
	}
	if decisions := restored.DecisionsBySubject("peer-1"); len(decisions) != 4 {
		t.Fatalf("restored decisions = %d, want 4", len(decisions))
	}
	result, err := restored.Replay(1)
	if err != nil || !result.Consistent {
		t.Fatalf("restored Replay(1) = %+v, %v", result, err)
	}
	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
}
