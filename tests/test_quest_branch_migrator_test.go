package task

import (
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-10"
)

func newMigrator() *impl.QuestBranchMigrator {
	return impl.NewQuestBranchMigrator(impl.MigratorConfig{MaxQuests: 8, MaxSteps: 8})
}

func makeSteps(ids ...string) []impl.StepDef {
	steps := make([]impl.StepDef, len(ids))
	for i, id := range ids {
		steps[i] = impl.StepDef{ID: id, Order: i + 1}
	}
	return steps
}

func mustQuest(t *testing.T, m *impl.QuestBranchMigrator, questID string, version int, steps []impl.StepDef) impl.QuestState {
	t.Helper()
	quest, err := m.RegisterQuest(questID, version, steps)
	if err != nil {
		t.Fatalf("RegisterQuest(%q, %d) returned %v", questID, version, err)
	}
	return quest
}

func mustComplete(t *testing.T, m *impl.QuestBranchMigrator, questID, stepID string) impl.QuestState {
	t.Helper()
	quest, err := m.CompleteStep(questID, stepID)
	if err != nil {
		t.Fatalf("CompleteStep(%q, %q) returned %v", questID, stepID, err)
	}
	return quest
}

func mustPlan(t *testing.T, m *impl.QuestBranchMigrator, questID string) impl.MigrationPlan {
	t.Helper()
	plan, err := m.PlanMigration(questID)
	if err != nil {
		t.Fatalf("PlanMigration(%q) returned %v", questID, err)
	}
	return plan
}

func TestRegisterQuestValidation(t *testing.T) {
	m := impl.NewQuestBranchMigrator(impl.MigratorConfig{MaxQuests: 2, MaxSteps: 3})
	if _, err := m.RegisterQuest("", 1, makeSteps("a")); err != impl.ErrInvalidQuest {
		t.Fatalf("empty quest id error = %v, want ErrInvalidQuest", err)
	}
	if _, err := m.RegisterQuest("q1", 0, makeSteps("a")); err != impl.ErrInvalidQuest {
		t.Fatalf("zero version error = %v, want ErrInvalidQuest", err)
	}
	if _, err := m.RegisterQuest("q1", 1, nil); err != impl.ErrInvalidStep {
		t.Fatalf("empty steps error = %v, want ErrInvalidStep", err)
	}
	if _, err := m.RegisterQuest("q1", 1, makeSteps("a", "a")); err != impl.ErrInvalidStep {
		t.Fatalf("duplicate step id error = %v, want ErrInvalidStep", err)
	}
	if _, err := m.RegisterQuest("q1", 1, []impl.StepDef{{ID: "a", Order: 1}, {ID: "b", Order: 1}}); err != impl.ErrStepOrder {
		t.Fatalf("duplicate order error = %v, want ErrStepOrder", err)
	}
	if _, err := m.RegisterQuest("q1", 1, []impl.StepDef{{ID: "a", Order: 1}, {ID: "b", Order: 3}}); err != impl.ErrStepOrder {
		t.Fatalf("order gap error = %v, want ErrStepOrder", err)
	}
	quest := mustQuest(t, m, "q1", 1, makeSteps("a", "b", "c"))
	if quest.State != impl.QuestActive || quest.Version != 1 || quest.StepCount != 3 || quest.CompletedCount != 0 {
		t.Fatalf("registered quest = %+v, want active version 1 with three steps", quest)
	}
	if _, err := m.RegisterQuest("q1", 1, makeSteps("a")); err != impl.ErrQuestExists {
		t.Fatalf("duplicate quest error = %v, want ErrQuestExists", err)
	}
	mustQuest(t, m, "q2", 1, makeSteps("a"))
	if _, err := m.RegisterQuest("q3", 1, makeSteps("a")); err != impl.ErrQuestLimit {
		t.Fatalf("quest limit error = %v, want ErrQuestLimit", err)
	}

	wide := impl.NewQuestBranchMigrator(impl.MigratorConfig{MaxQuests: 2, MaxSteps: 2})
	if _, err := wide.RegisterQuest("q1", 1, makeSteps("a", "b", "c")); err != impl.ErrInvalidStep {
		t.Fatalf("too many steps error = %v, want ErrInvalidStep", err)
	}
}

func TestCompleteStepAndSubmissionRules(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "b", "c"))

	first := mustComplete(t, m, "q1", "a")
	if first.CompletedCount != 1 {
		t.Fatalf("CompletedCount after first step = %d, want 1", first.CompletedCount)
	}
	again := mustComplete(t, m, "q1", "a")
	if again.CompletedCount != 1 {
		t.Fatalf("CompletedCount after duplicate completion = %d, want 1", again.CompletedCount)
	}
	if _, err := m.CompleteStep("q1", "ghost"); err != impl.ErrInvalidStep {
		t.Fatalf("unknown step error = %v, want ErrInvalidStep", err)
	}
	if _, err := m.CompleteStep("ghost", "a"); err != impl.ErrQuestNotFound {
		t.Fatalf("unknown quest error = %v, want ErrQuestNotFound", err)
	}
	submitting, err := m.BeginSubmission("q1")
	if err != nil {
		t.Fatalf("BeginSubmission returned %v", err)
	}
	if submitting.State != impl.QuestSubmitting {
		t.Fatalf("state after BeginSubmission = %q, want submitting", submitting.State)
	}
	if _, err := m.CompleteStep("q1", "b"); err != impl.ErrProgressLocked {
		t.Fatalf("completion during submission error = %v, want ErrProgressLocked", err)
	}
	if _, err := m.BeginSubmission("q1"); err != impl.ErrQuestState {
		t.Fatalf("second BeginSubmission error = %v, want ErrQuestState", err)
	}
	active, err := m.EndSubmission("q1")
	if err != nil {
		t.Fatalf("EndSubmission returned %v", err)
	}
	if active.State != impl.QuestActive {
		t.Fatalf("state after EndSubmission = %q, want active", active.State)
	}
	if _, err := m.EndSubmission("q1"); err != impl.ErrQuestState {
		t.Fatalf("second EndSubmission error = %v, want ErrQuestState", err)
	}
	if second := mustComplete(t, m, "q1", "b"); second.CompletedCount != 2 {
		t.Fatalf("CompletedCount after resuming = %d, want 2", second.CompletedCount)
	}
}

func TestReplaceWithoutProgress(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "b"))

	replaced, err := m.ReplaceDefinition("q1", 2, makeSteps("a", "c"))
	if err != nil {
		t.Fatalf("ReplaceDefinition returned %v", err)
	}
	if replaced.State != impl.QuestActive || replaced.Version != 2 || replaced.StepCount != 2 {
		t.Fatalf("quest after definition swap = %+v, want active version 2", replaced)
	}
	progress, ok := m.ProgressView("q1")
	if !ok {
		t.Fatalf("ProgressView(q1) not found")
	}
	if progress.Version != 2 || len(progress.Completed) != 0 || len(progress.Archived) != 0 {
		t.Fatalf("progress after swap = %+v, want version 2 with empty progress", progress)
	}
	if !reflect.DeepEqual(progress.Pending, []string{"a", "c"}) {
		t.Fatalf("pending after swap = %v, want [a c]", progress.Pending)
	}
	if _, err := m.ReplaceDefinition("q1", 2, makeSteps("a")); err != impl.ErrVersionRegress {
		t.Fatalf("same version swap error = %v, want ErrVersionRegress", err)
	}
	if _, err := m.ReplaceDefinition("q1", 1, makeSteps("a")); err != impl.ErrVersionRegress {
		t.Fatalf("older version swap error = %v, want ErrVersionRegress", err)
	}
	if _, err := m.ReplaceDefinition("ghost", 2, makeSteps("a")); err != impl.ErrQuestNotFound {
		t.Fatalf("swap on unknown quest error = %v, want ErrQuestNotFound", err)
	}
	if _, err := m.ReplaceDefinition("q1", 3, nil); err != impl.ErrInvalidStep {
		t.Fatalf("swap with empty steps error = %v, want ErrInvalidStep", err)
	}
}

func TestReplaceWithProgressLocksSteps(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "b", "c"))
	mustComplete(t, m, "q1", "a")
	mustComplete(t, m, "q1", "b")

	pending, err := m.ReplaceDefinition("q1", 2, []impl.StepDef{
		{ID: "a", Order: 1},
		{ID: "d", Order: 2},
		{ID: "c", Order: 3},
	})
	if err != nil {
		t.Fatalf("ReplaceDefinition returned %v", err)
	}
	if pending.State != impl.QuestPendingMigration || pending.Version != 1 || pending.CompletedCount != 2 {
		t.Fatalf("quest after replace with progress = %+v, want pending migration on version 1", pending)
	}
	if _, err := m.CompleteStep("q1", "c"); err != impl.ErrProgressLocked {
		t.Fatalf("completion while pending error = %v, want ErrProgressLocked", err)
	}
	if _, err := m.ReplaceDefinition("q1", 3, makeSteps("a")); err != impl.ErrMigrationPending {
		t.Fatalf("second replacement error = %v, want ErrMigrationPending", err)
	}
	progress, ok := m.ProgressView("q1")
	if !ok || progress.Version != 1 || !reflect.DeepEqual(progress.Completed, []string{"a", "b"}) || !reflect.DeepEqual(progress.Pending, []string{"c"}) {
		t.Fatalf("progress while pending = %+v, want old version with a b completed", progress)
	}
	plan := mustPlan(t, m, "q1")
	if plan.FromVersion != 1 || plan.ToVersion != 2 {
		t.Fatalf("plan versions = %d -> %d, want 1 -> 2", plan.FromVersion, plan.ToVersion)
	}
	if !reflect.DeepEqual(plan.Mapped, []impl.StepMapping{{OldStepID: "a", NewStepID: "a", NewOrder: 1}}) {
		t.Fatalf("plan mapped = %+v, want a -> a", plan.Mapped)
	}
	if !reflect.DeepEqual(plan.Archived, []string{"b"}) {
		t.Fatalf("plan archived = %v, want [b]", plan.Archived)
	}
	if !reflect.DeepEqual(plan.Fresh, []string{"d", "c"}) {
		t.Fatalf("plan fresh = %v, want [d c]", plan.Fresh)
	}
}

func TestPlanMapsAndArchivesCounts(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "b", "c", "d"))
	mustComplete(t, m, "q1", "a")
	mustComplete(t, m, "q1", "b")
	mustComplete(t, m, "q1", "c")
	if _, err := m.ReplaceDefinition("q1", 2, []impl.StepDef{
		{ID: "a", Order: 1},
		{ID: "e", Order: 2},
		{ID: "c", Order: 3},
		{ID: "f", Order: 4},
	}); err != nil {
		t.Fatalf("ReplaceDefinition returned %v", err)
	}

	plan := mustPlan(t, m, "q1")
	wantMapped := []impl.StepMapping{
		{OldStepID: "a", NewStepID: "a", NewOrder: 1},
		{OldStepID: "c", NewStepID: "c", NewOrder: 3},
	}
	if !reflect.DeepEqual(plan.Mapped, wantMapped) {
		t.Fatalf("plan mapped = %+v, want %+v", plan.Mapped, wantMapped)
	}
	if !reflect.DeepEqual(plan.Archived, []string{"b"}) {
		t.Fatalf("plan archived = %v, want [b]", plan.Archived)
	}
	if !reflect.DeepEqual(plan.Fresh, []string{"e", "f"}) {
		t.Fatalf("plan fresh = %v, want [e f]", plan.Fresh)
	}
	if len(plan.Conflicts) != 0 {
		t.Fatalf("plan conflicts = %+v, want none", plan.Conflicts)
	}
}

func TestPlanDeterministic(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "b", "c"))
	mustComplete(t, m, "q1", "a")
	mustComplete(t, m, "q1", "b")
	if _, err := m.ReplaceDefinition("q1", 2, makeSteps("a", "d")); err != nil {
		t.Fatalf("ReplaceDefinition returned %v", err)
	}

	first := mustPlan(t, m, "q1")
	second := mustPlan(t, m, "q1")
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated plans differ: %+v vs %+v", first, second)
	}
	progress, ok := m.ProgressView("q1")
	if !ok || !reflect.DeepEqual(progress.Completed, []string{"a", "b"}) {
		t.Fatalf("progress changed by planning: %+v", progress)
	}
}

func TestPlanStateRules(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "b"))

	if _, err := m.PlanMigration("q1"); err != impl.ErrNotMigratable {
		t.Fatalf("plan on active quest error = %v, want ErrNotMigratable", err)
	}
	progress, ok := m.ProgressView("q1")
	if !ok {
		t.Fatalf("ProgressView(q1) not found")
	}
	if progress.Version != 1 || len(progress.Completed) != 0 || !reflect.DeepEqual(progress.Pending, []string{"a", "b"}) {
		t.Fatalf("progress of active quest = %+v, want no completion", progress)
	}
	if _, ok := m.ProgressView("ghost"); ok {
		t.Fatalf("ProgressView(ghost) reported a quest")
	}
	if _, ok := m.QuestStateOf("ghost"); ok {
		t.Fatalf("QuestStateOf(ghost) reported a quest")
	}
}

func TestMapStepConflict(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "b", "c"))
	mustComplete(t, m, "q1", "a")
	mustComplete(t, m, "q1", "b")
	if _, err := m.ReplaceDefinition("q1", 2, makeSteps("x", "y")); err != nil {
		t.Fatalf("ReplaceDefinition returned %v", err)
	}
	plan := mustPlan(t, m, "q1")
	if !reflect.DeepEqual(plan.Archived, []string{"a", "b"}) || !reflect.DeepEqual(plan.Fresh, []string{"x", "y"}) {
		t.Fatalf("initial plan = %+v, want a and b archived", plan)
	}
	if err := m.MapStep("q1", "a", "x"); err != nil {
		t.Fatalf("MapStep(a, x) returned %v", err)
	}
	if err := m.MapStep("q1", "b", "x"); err != nil {
		t.Fatalf("MapStep(b, x) returned %v", err)
	}
	conflicts := m.ConflictList("q1")
	if len(conflicts) != 2 {
		t.Fatalf("conflicts = %+v, want two entries for the shared target", conflicts)
	}
	if conflicts[0].OldStepID != "a" || conflicts[1].OldStepID != "b" || conflicts[0].NewStepID != "x" || conflicts[1].NewStepID != "x" {
		t.Fatalf("conflicts = %+v, want a and b both onto x", conflicts)
	}
	if conflicts[0].Code != impl.CodeDuplicateTarget {
		t.Fatalf("conflict code = %q, want %q", conflicts[0].Code, impl.CodeDuplicateTarget)
	}
	quest, ok := m.QuestStateOf("q1")
	if !ok || quest.State != impl.QuestBlocked {
		t.Fatalf("quest with conflicts = %+v, want blocked", quest)
	}
	if err := m.MapStep("q1", "c", "y"); err != impl.ErrInvalidStep {
		t.Fatalf("mapping incomplete step error = %v, want ErrInvalidStep", err)
	}
	if err := m.MapStep("q1", "a", "zzz"); err != impl.ErrInvalidStep {
		t.Fatalf("mapping to unknown step error = %v, want ErrInvalidStep", err)
	}

	other := newMigrator()
	mustQuest(t, other, "q2", 1, makeSteps("a"))
	mustComplete(t, other, "q2", "a")
	if _, err := other.ReplaceDefinition("q2", 2, makeSteps("a", "b")); err != nil {
		t.Fatalf("ReplaceDefinition on q2 returned %v", err)
	}
	if err := other.MapStep("q2", "a", "b"); err != impl.ErrNotRemappable {
		t.Fatalf("remap auto mapped step error = %v, want ErrNotRemappable", err)
	}
}

func TestResolveConflict(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "b", "c"))
	mustComplete(t, m, "q1", "a")
	mustComplete(t, m, "q1", "b")
	if _, err := m.ReplaceDefinition("q1", 2, makeSteps("x", "y")); err != nil {
		t.Fatalf("ReplaceDefinition returned %v", err)
	}
	mustPlan(t, m, "q1")
	if err := m.MapStep("q1", "a", "x"); err != nil {
		t.Fatalf("MapStep(a, x) returned %v", err)
	}
	if err := m.MapStep("q1", "b", "x"); err != nil {
		t.Fatalf("MapStep(b, x) returned %v", err)
	}

	if err := m.ResolveConflict("q1", "a", true); err != nil {
		t.Fatalf("ResolveConflict(a, keep) returned %v", err)
	}
	if conflicts := m.ConflictList("q1"); len(conflicts) != 0 {
		t.Fatalf("conflicts after resolution = %+v, want none", conflicts)
	}
	quest, ok := m.QuestStateOf("q1")
	if !ok || quest.State != impl.QuestPendingMigration {
		t.Fatalf("quest after resolution = %+v, want pending migration", quest)
	}
	plan := mustPlan(t, m, "q1")
	if !reflect.DeepEqual(plan.Mapped, []impl.StepMapping{{OldStepID: "a", NewStepID: "x", NewOrder: 1}}) {
		t.Fatalf("plan mapped after resolution = %+v, want a -> x only", plan.Mapped)
	}
	if !reflect.DeepEqual(plan.Archived, []string{"b"}) {
		t.Fatalf("plan archived after resolution = %v, want [b]", plan.Archived)
	}
	if err := m.ResolveConflict("q1", "a", true); err != nil {
		t.Fatalf("repeat same resolution returned %v", err)
	}
	if err := m.ResolveConflict("q1", "a", false); err != impl.ErrConflictResolved {
		t.Fatalf("opposite resolution error = %v, want ErrConflictResolved", err)
	}
	if err := m.ResolveConflict("q1", "b", false); err != nil {
		t.Fatalf("keep archived side returned %v", err)
	}
	if err := m.ResolveConflict("q1", "b", true); err != impl.ErrConflictResolved {
		t.Fatalf("flip archived side error = %v, want ErrConflictResolved", err)
	}

	plain := newMigrator()
	mustQuest(t, plain, "q2", 1, makeSteps("a", "b"))
	mustComplete(t, plain, "q2", "a")
	if _, err := plain.ReplaceDefinition("q2", 2, makeSteps("a")); err != nil {
		t.Fatalf("ReplaceDefinition on q2 returned %v", err)
	}
	mustPlan(t, plain, "q2")
	if err := plain.ResolveConflict("q2", "a", true); err != impl.ErrNoConflict {
		t.Fatalf("resolution without conflict error = %v, want ErrNoConflict", err)
	}
}

func TestConflictBlocksCommitPerQuest(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "b"))
	mustComplete(t, m, "q1", "a")
	mustComplete(t, m, "q1", "b")
	if _, err := m.ReplaceDefinition("q1", 2, makeSteps("x")); err != nil {
		t.Fatalf("ReplaceDefinition on q1 returned %v", err)
	}
	mustPlan(t, m, "q1")
	if err := m.MapStep("q1", "a", "x"); err != nil {
		t.Fatalf("MapStep(a, x) returned %v", err)
	}
	if err := m.MapStep("q1", "b", "x"); err != nil {
		t.Fatalf("MapStep(b, x) returned %v", err)
	}
	if _, err := m.CommitMigration("q1"); err != impl.ErrMigrationBlocked {
		t.Fatalf("commit with conflicts error = %v, want ErrMigrationBlocked", err)
	}
	if quest, ok := m.QuestStateOf("q1"); !ok || quest.State != impl.QuestBlocked || quest.Version != 1 {
		t.Fatalf("blocked quest = %+v, want version 1 still blocked", quest)
	}

	mustQuest(t, m, "q2", 1, makeSteps("a", "b"))
	mustComplete(t, m, "q2", "a")
	if _, err := m.ReplaceDefinition("q2", 2, makeSteps("a", "c")); err != nil {
		t.Fatalf("ReplaceDefinition on q2 returned %v", err)
	}
	mustPlan(t, m, "q2")
	record, err := m.CommitMigration("q2")
	if err != nil {
		t.Fatalf("commit of clean quest returned %v", err)
	}
	if record.ToVersion != 2 || record.MappedCount != 1 || record.ArchivedCount != 0 {
		t.Fatalf("clean migration record = %+v, want version 2 with one mapped step", record)
	}

	mustQuest(t, m, "q3", 1, makeSteps("a", "b"))
	mustComplete(t, m, "q3", "b")
	if _, err := m.ReplaceDefinition("q3", 2, makeSteps("a")); err != nil {
		t.Fatalf("ReplaceDefinition on q3 returned %v", err)
	}
	if _, err := m.CommitMigration("q3"); err != impl.ErrNoPlan {
		t.Fatalf("commit without plan error = %v, want ErrNoPlan", err)
	}
}

func TestArchiveStepRules(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "b", "c"))
	mustComplete(t, m, "q1", "a")
	mustComplete(t, m, "q1", "b")
	mustComplete(t, m, "q1", "c")
	if _, err := m.ReplaceDefinition("q1", 2, []impl.StepDef{
		{ID: "a", Order: 1},
		{ID: "d", Order: 2},
		{ID: "c", Order: 3},
	}); err != nil {
		t.Fatalf("ReplaceDefinition returned %v", err)
	}
	mustPlan(t, m, "q1")

	if err := m.ArchiveStep("q1", "a"); err != impl.ErrNotArchivable {
		t.Fatalf("archive mapped step error = %v, want ErrNotArchivable", err)
	}
	if err := m.ArchiveStep("q1", "b"); err != nil {
		t.Fatalf("archive unmapped step returned %v", err)
	}
	if err := m.MapStep("q1", "b", "d"); err != nil {
		t.Fatalf("MapStep(b, d) returned %v", err)
	}
	if err := m.ArchiveStep("q1", "b"); err != impl.ErrNotArchivable {
		t.Fatalf("archive remapped step error = %v, want ErrNotArchivable", err)
	}
	if err := m.ArchiveStep("q1", "ghost"); err != impl.ErrInvalidStep {
		t.Fatalf("archive unknown step error = %v, want ErrInvalidStep", err)
	}
	if err := m.ArchiveStep("ghost", "b"); err != impl.ErrQuestNotFound {
		t.Fatalf("archive on unknown quest error = %v, want ErrQuestNotFound", err)
	}
}

func TestCommitIdempotent(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "c", "b"))
	mustComplete(t, m, "q1", "a")
	mustComplete(t, m, "q1", "b")
	if _, err := m.ReplaceDefinition("q1", 2, makeSteps("a", "c")); err != nil {
		t.Fatalf("ReplaceDefinition returned %v", err)
	}
	if _, err := m.CommitMigration("q1"); err != impl.ErrNoPlan {
		t.Fatalf("commit before planning error = %v, want ErrNoPlan", err)
	}
	mustPlan(t, m, "q1")

	record, err := m.CommitMigration("q1")
	if err != nil {
		t.Fatalf("CommitMigration returned %v", err)
	}
	if record.FromVersion != 1 || record.ToVersion != 2 || record.MappedCount != 1 || record.ArchivedCount != 1 || record.Sequence != 1 {
		t.Fatalf("migration record = %+v, want 1 -> 2 with one mapped and one archived", record)
	}
	quest, ok := m.QuestStateOf("q1")
	if !ok || quest.State != impl.QuestMigrated || quest.Version != 2 || quest.CompletedCount != 1 {
		t.Fatalf("quest after commit = %+v, want migrated version 2", quest)
	}
	again, err := m.CommitMigration("q1")
	if err != nil {
		t.Fatalf("second CommitMigration returned %v", err)
	}
	if !reflect.DeepEqual(again, record) {
		t.Fatalf("second commit record = %+v, want first %+v", again, record)
	}
	progress, ok := m.ProgressView("q1")
	if !ok {
		t.Fatalf("ProgressView(q1) not found")
	}
	if progress.Version != 2 || !reflect.DeepEqual(progress.Completed, []string{"a"}) || !reflect.DeepEqual(progress.Archived, []string{"b"}) || !reflect.DeepEqual(progress.Pending, []string{"c"}) {
		t.Fatalf("progress after commit = %+v, want a completed, b archived, c pending", progress)
	}
	if _, err := m.CompleteStep("q1", "b"); err != impl.ErrInvalidStep {
		t.Fatalf("completing archived step error = %v, want ErrInvalidStep", err)
	}
	if step := mustComplete(t, m, "q1", "c"); step.CompletedCount != 2 {
		t.Fatalf("CompletedCount after migrating continuation = %d, want 2", step.CompletedCount)
	}
}

func TestMapStepRerouteClearsConflict(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "b"))
	mustComplete(t, m, "q1", "a")
	mustComplete(t, m, "q1", "b")
	if _, err := m.ReplaceDefinition("q1", 2, makeSteps("x", "y")); err != nil {
		t.Fatalf("ReplaceDefinition returned %v", err)
	}
	mustPlan(t, m, "q1")
	if err := m.MapStep("q1", "a", "x"); err != nil {
		t.Fatalf("MapStep(a, x) returned %v", err)
	}
	if err := m.MapStep("q1", "b", "x"); err != nil {
		t.Fatalf("MapStep(b, x) returned %v", err)
	}
	if len(m.ConflictList("q1")) != 2 {
		t.Fatalf("conflicts before reroute = %+v, want two", m.ConflictList("q1"))
	}
	if err := m.MapStep("q1", "b", "y"); err != nil {
		t.Fatalf("MapStep(b, y) returned %v", err)
	}
	if conflicts := m.ConflictList("q1"); len(conflicts) != 0 {
		t.Fatalf("conflicts after reroute = %+v, want none", conflicts)
	}
	plan := mustPlan(t, m, "q1")
	want := []impl.StepMapping{
		{OldStepID: "a", NewStepID: "x", NewOrder: 1},
		{OldStepID: "b", NewStepID: "y", NewOrder: 2},
	}
	if !reflect.DeepEqual(plan.Mapped, want) {
		t.Fatalf("plan mapped after reroute = %+v, want %+v", plan.Mapped, want)
	}
	if len(plan.Fresh) != 0 {
		t.Fatalf("plan fresh after reroute = %v, want none", plan.Fresh)
	}
	if _, err := m.CommitMigration("q1"); err != nil {
		t.Fatalf("commit after reroute returned %v", err)
	}
}

func TestSnapshotRestoreKeepsMigration(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("a", "c", "b"))
	mustComplete(t, m, "q1", "a")
	mustComplete(t, m, "q1", "b")
	if _, err := m.ReplaceDefinition("q1", 2, makeSteps("a", "c")); err != nil {
		t.Fatalf("ReplaceDefinition returned %v", err)
	}
	mustPlan(t, m, "q1")
	record, err := m.CommitMigration("q1")
	if err != nil {
		t.Fatalf("CommitMigration returned %v", err)
	}
	before, _ := m.ProgressView("q1")
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot returned %v", err)
	}

	restored := newMigrator()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore returned %v", err)
	}
	quest, ok := restored.QuestStateOf("q1")
	if !ok || quest.State != impl.QuestMigrated || quest.Version != 2 {
		t.Fatalf("restored quest = %+v, want migrated version 2", quest)
	}
	after, ok := restored.ProgressView("q1")
	if !ok || !reflect.DeepEqual(after, before) {
		t.Fatalf("restored progress = %+v, want %+v", after, before)
	}
	again, err := restored.CommitMigration("q1")
	if err != nil {
		t.Fatalf("commit on restored quest returned %v", err)
	}
	if !reflect.DeepEqual(again, record) {
		t.Fatalf("restored commit record = %+v, want %+v", again, record)
	}
	if err := restored.Restore([]byte("broken")); err != impl.ErrBadSnapshot {
		t.Fatalf("Restore(garbage) error = %v, want ErrBadSnapshot", err)
	}
	if quest, ok := restored.QuestStateOf("q1"); !ok || quest.State != impl.QuestMigrated {
		t.Fatalf("quest after rejected restore = %+v, want still migrated", quest)
	}
}

func TestConcurrentCompleteSteps(t *testing.T) {
	m := newMigrator()
	mustQuest(t, m, "q1", 1, makeSteps("s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8"))

	const workers = 2
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			step := makeSteps("s1", "s2")[index]
			_, errs[index] = m.CompleteStep("q1", step.ID)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent completion %d returned %v", i, err)
		}
	}
	quest, ok := m.QuestStateOf("q1")
	if !ok || quest.CompletedCount != 2 {
		t.Fatalf("quest after concurrent completion = %+v, want two completed steps", quest)
	}
	progress, ok := m.ProgressView("q1")
	if !ok || len(progress.Completed) != 2 {
		t.Fatalf("progress after concurrent completion = %+v, want two completed", progress)
	}
}
