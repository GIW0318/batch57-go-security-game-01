package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-11"
)

func newCredit() *impl.QuestObjectiveCredit {
	return impl.NewQuestObjectiveCredit(impl.CreditConfig{
		MaxQuests:             8,
		MaxObjectivesPerQuest: 4,
		MaxAmountPerEvent:     100,
	})
}

func addQuest(t *testing.T, q *impl.QuestObjectiveCredit, questID string) {
	t.Helper()
	if err := q.RegisterQuest(questID); err != nil {
		t.Fatalf("RegisterQuest(%q) failed: %v", questID, err)
	}
}

func addObjective(t *testing.T, q *impl.QuestObjectiveCredit, questID, objectiveID string, cap int64) impl.ObjectiveState {
	t.Helper()
	objective, err := q.RegisterObjective(objectiveID, questID, cap)
	if err != nil {
		t.Fatalf("RegisterObjective(%q, %q, %d) failed: %v", objectiveID, questID, cap, err)
	}
	return objective
}

func credit(t *testing.T, q *impl.QuestObjectiveCredit, eventID string, frame uint64, objectiveIDs []string, amount int64) []impl.CreditResult {
	t.Helper()
	results, err := q.Credit(eventID, frame, objectiveIDs, amount)
	if err != nil {
		t.Fatalf("Credit(%q, %d, %v, %d) failed: %v", eventID, frame, objectiveIDs, amount, err)
	}
	return results
}

func requireObjective(t *testing.T, q *impl.QuestObjectiveCredit, objectiveID string) impl.ObjectiveState {
	t.Helper()
	objective, ok := q.ProgressOf(objectiveID)
	if !ok {
		t.Fatalf("ProgressOf(%q) not found", objectiveID)
	}
	return objective
}

func TestRegisterQuestValidation(t *testing.T) {
	q := newCredit()
	if err := q.RegisterQuest("  "); !errors.Is(err, impl.ErrInvalidQuest) {
		t.Fatalf("blank quest error = %v, want ErrInvalidQuest", err)
	}
	addQuest(t, q, "quest-1")
	if err := q.RegisterQuest("quest-1"); !errors.Is(err, impl.ErrQuestExists) {
		t.Fatalf("duplicate quest error = %v, want ErrQuestExists", err)
	}
	limited := impl.NewQuestObjectiveCredit(impl.CreditConfig{
		MaxQuests:             1,
		MaxObjectivesPerQuest: 4,
		MaxAmountPerEvent:     100,
	})
	addQuest(t, limited, "quest-1")
	if err := limited.RegisterQuest("quest-2"); !errors.Is(err, impl.ErrQuestLimit) {
		t.Fatalf("quest over limit error = %v, want ErrQuestLimit", err)
	}
}

func TestRegisterObjectiveValidation(t *testing.T) {
	q := newCredit()
	if _, err := q.RegisterObjective("objective-1", "quest-missing", 5); !errors.Is(err, impl.ErrQuestNotFound) {
		t.Fatalf("unknown quest error = %v, want ErrQuestNotFound", err)
	}
	addQuest(t, q, "quest-1")
	if _, err := q.RegisterObjective("  ", "quest-1", 5); !errors.Is(err, impl.ErrInvalidObjective) {
		t.Fatalf("blank objective error = %v, want ErrInvalidObjective", err)
	}
	if _, err := q.RegisterObjective("objective-1", "quest-1", 0); !errors.Is(err, impl.ErrInvalidObjective) {
		t.Fatalf("zero cap error = %v, want ErrInvalidObjective", err)
	}
	addObjective(t, q, "quest-1", "objective-1", 5)
	if _, err := q.RegisterObjective("objective-1", "quest-1", 5); !errors.Is(err, impl.ErrObjectiveExists) {
		t.Fatalf("duplicate objective error = %v, want ErrObjectiveExists", err)
	}
	limited := impl.NewQuestObjectiveCredit(impl.CreditConfig{
		MaxQuests:             4,
		MaxObjectivesPerQuest: 1,
		MaxAmountPerEvent:     100,
	})
	addQuest(t, limited, "quest-1")
	addObjective(t, limited, "quest-1", "objective-1", 5)
	if _, err := limited.RegisterObjective("objective-2", "quest-1", 5); !errors.Is(err, impl.ErrObjectiveLimit) {
		t.Fatalf("objective over limit error = %v, want ErrObjectiveLimit", err)
	}
}

func TestCreditWithinCapDiscardsOverflow(t *testing.T) {
	q := newCredit()
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-1", 5)
	results := credit(t, q, "event-1", 10, []string{"objective-1"}, 8)
	if len(results) != 1 {
		t.Fatalf("results = %d, want 1", len(results))
	}
	got := results[0]
	if got.Applied != 5 || got.Discarded != 3 || !got.Accepted || got.Code != impl.CreditApplied {
		t.Fatalf("credit result = %+v, want applied 5 discarded 3", got)
	}
	objective := requireObjective(t, q, "objective-1")
	if objective.Count != 5 || objective.State != impl.ObjectiveCapped || objective.LastFrame != 10 {
		t.Fatalf("objective = %+v, want capped at 5 on frame 10", objective)
	}
	if cap, ok := q.CapOf("objective-1"); !ok || cap != 5 {
		t.Fatalf("CapOf = %d, %v; want 5", cap, ok)
	}
	results = credit(t, q, "event-2", 11, []string{"objective-1"}, 2)
	if results[0].Applied != 0 || results[0].Discarded != 2 || results[0].Accepted || results[0].Code != impl.CreditFull {
		t.Fatalf("credit at cap = %+v, want full rejection", results[0])
	}
	if objective := requireObjective(t, q, "objective-1"); objective.Count != 5 {
		t.Fatalf("count after full rejection = %d, want 5", objective.Count)
	}
}

func TestCreditSharedEventAcrossObjectives(t *testing.T) {
	q := newCredit()
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-1", 4)
	addObjective(t, q, "quest-1", "objective-2", 6)
	results := credit(t, q, "event-1", 5, []string{"objective-1", "objective-2"}, 5)
	if len(results) != 2 || results[0].ObjectiveID != "objective-1" || results[1].ObjectiveID != "objective-2" {
		t.Fatalf("results = %+v, want objective-1 then objective-2", results)
	}
	if results[0].Applied != 4 || results[0].Discarded != 1 || results[0].Code != impl.CreditApplied {
		t.Fatalf("first objective result = %+v, want applied 4", results[0])
	}
	if results[1].Applied != 5 || results[1].Discarded != 0 || results[1].Code != impl.CreditApplied {
		t.Fatalf("second objective result = %+v, want applied 5", results[1])
	}
	if objective := requireObjective(t, q, "objective-1"); objective.Count != 4 || objective.State != impl.ObjectiveCapped {
		t.Fatalf("first objective = %+v, want capped at 4", objective)
	}
	if objective := requireObjective(t, q, "objective-2"); objective.Count != 5 || objective.State != impl.ObjectiveActive {
		t.Fatalf("second objective = %+v, want active at 5", objective)
	}
}

func TestCreditAccumulationUntilCap(t *testing.T) {
	q := newCredit()
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-1", 5)
	credit(t, q, "event-1", 1, []string{"objective-1"}, 3)
	results := credit(t, q, "event-2", 2, []string{"objective-1"}, 4)
	if results[0].Applied != 2 || results[0].Discarded != 2 {
		t.Fatalf("second credit = %+v, want applied 2 discarded 2", results[0])
	}
	if objective := requireObjective(t, q, "objective-1"); objective.Count != 5 || objective.State != impl.ObjectiveCapped {
		t.Fatalf("objective after accumulation = %+v, want capped at 5", objective)
	}
	results = credit(t, q, "event-3", 3, []string{"objective-1"}, 2)
	if results[0].Applied != 0 || results[0].Discarded != 2 || results[0].Code != impl.CreditFull {
		t.Fatalf("credit after cap = %+v, want full rejection", results[0])
	}
}

func TestFrozenObjectiveRejectsCredit(t *testing.T) {
	q := newCredit()
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-1", 5)
	credit(t, q, "event-1", 1, []string{"objective-1"}, 2)
	frozen, err := q.FreezeObjective("objective-1", 5)
	if err != nil {
		t.Fatalf("FreezeObjective failed: %v", err)
	}
	if frozen.State != impl.ObjectiveFrozen || frozen.FrozenFrame != 5 || frozen.Count != 2 {
		t.Fatalf("frozen objective = %+v, want frozen at frame 5 with count 2", frozen)
	}
	results := credit(t, q, "event-2", 6, []string{"objective-1"}, 3)
	if results[0].Accepted || results[0].Applied != 0 || results[0].Discarded != 3 || results[0].Code != impl.CreditFrozen {
		t.Fatalf("credit to frozen objective = %+v, want frozen rejection", results[0])
	}
	if objective := requireObjective(t, q, "objective-1"); objective.Count != 2 || objective.State != impl.ObjectiveFrozen {
		t.Fatalf("objective after frozen credit = %+v, want unchanged count 2", objective)
	}
}

func TestFreezeObjectiveIdempotent(t *testing.T) {
	q := newCredit()
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-1", 5)
	first, err := q.FreezeObjective("objective-1", 5)
	if err != nil {
		t.Fatalf("first FreezeObjective failed: %v", err)
	}
	second, err := q.FreezeObjective("objective-1", 9)
	if err != nil {
		t.Fatalf("second FreezeObjective failed: %v", err)
	}
	if first.FrozenFrame != 5 || second.FrozenFrame != 5 || second.State != impl.ObjectiveFrozen {
		t.Fatalf("freeze records = %+v and %+v, want frame 5 both", first, second)
	}
	if _, err := q.FreezeObjective("objective-missing", 1); !errors.Is(err, impl.ErrObjectiveNotFound) {
		t.Fatalf("unknown freeze error = %v, want ErrObjectiveNotFound", err)
	}
}

func TestCreditInputValidation(t *testing.T) {
	q := newCredit()
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-1", 5)
	addObjective(t, q, "quest-1", "objective-2", 5)
	if _, err := q.Credit("  ", 1, []string{"objective-1"}, 1); !errors.Is(err, impl.ErrInvalidCredit) {
		t.Fatalf("blank event error = %v, want ErrInvalidCredit", err)
	}
	if _, err := q.Credit("event-1", 1, nil, 1); !errors.Is(err, impl.ErrInvalidCredit) {
		t.Fatalf("empty objective list error = %v, want ErrInvalidCredit", err)
	}
	if _, err := q.Credit("event-1", 1, []string{"objective-1"}, 0); !errors.Is(err, impl.ErrAmountRange) {
		t.Fatalf("zero amount error = %v, want ErrAmountRange", err)
	}
	if _, err := q.Credit("event-1", 1, []string{"objective-1"}, 101); !errors.Is(err, impl.ErrAmountRange) {
		t.Fatalf("oversized amount error = %v, want ErrAmountRange", err)
	}
	if _, err := q.Credit("event-1", 1, []string{"objective-missing"}, 1); !errors.Is(err, impl.ErrObjectiveNotFound) {
		t.Fatalf("unknown objective error = %v, want ErrObjectiveNotFound", err)
	}
	if _, err := q.Credit("event-1", 1, []string{"objective-1", "objective-1"}, 1); !errors.Is(err, impl.ErrInvalidCredit) {
		t.Fatalf("duplicate objective error = %v, want ErrInvalidCredit", err)
	}
}

func TestCreditFrameOrdering(t *testing.T) {
	q := newCredit()
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-1", 10)
	credit(t, q, "event-1", 10, []string{"objective-1"}, 2)
	results := credit(t, q, "event-2", 9, []string{"objective-1"}, 3)
	if results[0].Accepted || results[0].Applied != 0 || results[0].Discarded != 3 || results[0].Code != impl.CreditOutOfOrder {
		t.Fatalf("out of order result = %+v, want out_of_order rejection", results[0])
	}
	if objective := requireObjective(t, q, "objective-1"); objective.Count != 2 || objective.LastFrame != 10 {
		t.Fatalf("objective after out of order = %+v, want count 2 frame 10", objective)
	}
	results = credit(t, q, "event-3", 10, []string{"objective-1"}, 1)
	if results[0].Applied != 1 || results[0].Code != impl.CreditApplied {
		t.Fatalf("same frame result = %+v, want applied 1", results[0])
	}
	if objective := requireObjective(t, q, "objective-1"); objective.Count != 3 {
		t.Fatalf("count after same frame = %d, want 3", objective.Count)
	}
}

func TestProgressAndCapQueries(t *testing.T) {
	q := newCredit()
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-2", 6)
	addObjective(t, q, "quest-1", "objective-1", 4)
	objectives := q.ObjectivesOf("quest-1")
	if len(objectives) != 2 || objectives[0].ID != "objective-1" || objectives[1].ID != "objective-2" {
		t.Fatalf("ObjectivesOf = %+v, want objective-1 objective-2", objectives)
	}
	if cap, ok := q.CapOf("objective-2"); !ok || cap != 6 {
		t.Fatalf("CapOf(objective-2) = %d, %v; want 6", cap, ok)
	}
	if _, ok := q.CapOf("objective-missing"); ok {
		t.Fatalf("CapOf unknown objective found")
	}
	if _, ok := q.ProgressOf("objective-missing"); ok {
		t.Fatalf("ProgressOf unknown objective found")
	}
	if objectives := q.ObjectivesOf("quest-missing"); len(objectives) != 0 {
		t.Fatalf("ObjectivesOf unknown quest = %+v, want none", objectives)
	}
}

func TestSubmitQuestReadsAndLocks(t *testing.T) {
	q := newCredit()
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-1", 5)
	credit(t, q, "event-1", 1, []string{"objective-1"}, 3)
	progress, err := q.SubmitQuest("quest-1")
	if err != nil {
		t.Fatalf("SubmitQuest failed: %v", err)
	}
	if progress.State != impl.QuestSubmitted || len(progress.Objectives) != 1 {
		t.Fatalf("submitted progress = %+v, want submitted with one objective", progress)
	}
	if progress.Objectives[0].Count != 3 || progress.Objectives[0].Cap != 5 {
		t.Fatalf("submitted objective = %+v, want count 3 cap 5", progress.Objectives[0])
	}
	again, err := q.SubmitQuest("quest-1")
	if err != nil || again.State != impl.QuestSubmitted || again.Objectives[0].Count != 3 {
		t.Fatalf("second SubmitQuest = %+v, %v; want same read-only progress", again, err)
	}
	results := credit(t, q, "event-2", 2, []string{"objective-1"}, 2)
	if results[0].Accepted || results[0].Applied != 0 || results[0].Code != impl.CreditQuestSubmitted {
		t.Fatalf("credit after submit = %+v, want quest_submitted rejection", results[0])
	}
	if objective := requireObjective(t, q, "objective-1"); objective.Count != 3 {
		t.Fatalf("count after submitted credit = %d, want 3", objective.Count)
	}
	if _, err := q.ReplaceObjective("quest-1", "objective-1", "objective-2", 5); !errors.Is(err, impl.ErrQuestSubmitted) {
		t.Fatalf("replace after submit error = %v, want ErrQuestSubmitted", err)
	}
}

func TestReplaceObjectiveValidation(t *testing.T) {
	q := impl.NewQuestObjectiveCredit(impl.CreditConfig{
		MaxQuests:             4,
		MaxObjectivesPerQuest: 2,
		MaxAmountPerEvent:     100,
	})
	if _, err := q.ReplaceObjective("quest-missing", "objective-1", "objective-2", 5); !errors.Is(err, impl.ErrQuestNotFound) {
		t.Fatalf("unknown quest error = %v, want ErrQuestNotFound", err)
	}
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-1", 5)
	if _, err := q.ReplaceObjective("quest-1", "objective-missing", "objective-2", 5); !errors.Is(err, impl.ErrObjectiveNotFound) {
		t.Fatalf("unknown old objective error = %v, want ErrObjectiveNotFound", err)
	}
	if _, err := q.ReplaceObjective("quest-1", "objective-1", "  ", 5); !errors.Is(err, impl.ErrInvalidObjective) {
		t.Fatalf("blank new objective error = %v, want ErrInvalidObjective", err)
	}
	if _, err := q.ReplaceObjective("quest-1", "objective-1", "objective-2", 0); !errors.Is(err, impl.ErrInvalidObjective) {
		t.Fatalf("zero cap error = %v, want ErrInvalidObjective", err)
	}
	addObjective(t, q, "quest-1", "objective-2", 5)
	if _, err := q.ReplaceObjective("quest-1", "objective-1", "objective-2", 5); !errors.Is(err, impl.ErrObjectiveExists) {
		t.Fatalf("duplicate new objective error = %v, want ErrObjectiveExists", err)
	}
	if _, err := q.ReplaceObjective("quest-1", "objective-1", "objective-3", 5); !errors.Is(err, impl.ErrObjectiveLimit) {
		t.Fatalf("replacement over limit error = %v, want ErrObjectiveLimit", err)
	}
}

func TestReplaceObjectiveFreezesOld(t *testing.T) {
	q := newCredit()
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-old", 5)
	credit(t, q, "event-1", 3, []string{"objective-old"}, 3)
	created, err := q.ReplaceObjective("quest-1", "objective-old", "objective-new", 4)
	if err != nil {
		t.Fatalf("ReplaceObjective failed: %v", err)
	}
	if created.ID != "objective-new" || created.State != impl.ObjectiveActive || created.Count != 0 || created.Cap != 4 {
		t.Fatalf("replacement objective = %+v, want active empty cap 4", created)
	}
	old := requireObjective(t, q, "objective-old")
	if old.State != impl.ObjectiveFrozen || old.Count != 3 || old.Cap != 5 {
		t.Fatalf("old objective = %+v, want frozen count 3 cap 5", old)
	}
	results := credit(t, q, "event-2", 4, []string{"objective-old"}, 2)
	if results[0].Code != impl.CreditFrozen || results[0].Applied != 0 {
		t.Fatalf("credit to replaced objective = %+v, want frozen rejection", results[0])
	}
	results = credit(t, q, "event-3", 5, []string{"objective-new"}, 4)
	if results[0].Applied != 4 || results[0].Code != impl.CreditApplied {
		t.Fatalf("credit to replacement = %+v, want applied 4", results[0])
	}
	if objective := requireObjective(t, q, "objective-new"); objective.State != impl.ObjectiveCapped {
		t.Fatalf("replacement after credit = %+v, want capped", objective)
	}
}

func TestConcurrentCreditRespectsCap(t *testing.T) {
	q := newCredit()
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-1", 10)
	const workers = 24
	var wg sync.WaitGroup
	applied := make(chan int64, workers)
	discarded := make(chan int64, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			eventID := "event-" + string(rune('a'+index))
			results, err := q.Credit(eventID, 100, []string{"objective-1"}, 1)
			if err != nil {
				errs <- err
				return
			}
			applied <- results[0].Applied
			discarded <- results[0].Discarded
		}(i)
	}
	wg.Wait()
	close(applied)
	close(discarded)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent credit failed: %v", err)
	}
	var appliedSum, discardedSum int64
	for value := range applied {
		appliedSum += value
	}
	for value := range discarded {
		discardedSum += value
	}
	if appliedSum != 10 || discardedSum != 14 {
		t.Fatalf("applied = %d discarded = %d, want 10 and 14", appliedSum, discardedSum)
	}
	objective := requireObjective(t, q, "objective-1")
	if objective.Count != 10 || objective.State != impl.ObjectiveCapped {
		t.Fatalf("objective after concurrent credit = %+v, want capped at 10", objective)
	}
}

func TestSnapshotRestoreKeepsCounters(t *testing.T) {
	q := newCredit()
	addQuest(t, q, "quest-1")
	addObjective(t, q, "quest-1", "objective-1", 5)
	credit(t, q, "event-1", 1, []string{"objective-1"}, 3)
	if _, err := q.FreezeObjective("objective-1", 7); err != nil {
		t.Fatalf("FreezeObjective failed: %v", err)
	}
	addQuest(t, q, "quest-2")
	addObjective(t, q, "quest-2", "objective-2", 4)
	credit(t, q, "event-2", 2, []string{"objective-2"}, 2)
	if _, err := q.SubmitQuest("quest-2"); err != nil {
		t.Fatalf("SubmitQuest failed: %v", err)
	}
	data, err := q.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCredit()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	frozen := requireObjective(t, restored, "objective-1")
	if frozen.Count != 3 || frozen.State != impl.ObjectiveFrozen || frozen.FrozenFrame != 7 {
		t.Fatalf("restored frozen objective = %+v, want count 3 frozen frame 7", frozen)
	}
	submitted := requireObjective(t, restored, "objective-2")
	if submitted.Count != 2 || submitted.Cap != 4 {
		t.Fatalf("restored submitted objective = %+v, want count 2 cap 4", submitted)
	}
	results := credit(t, restored, "event-3", 3, []string{"objective-2"}, 1)
	if results[0].Code != impl.CreditQuestSubmitted {
		t.Fatalf("credit after restored submit = %+v, want quest_submitted", results[0])
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if objective := requireObjective(t, restored, "objective-1"); objective.Count != 3 || objective.State != impl.ObjectiveFrozen {
		t.Fatalf("state after bad restore = %+v, want unchanged", objective)
	}
}
