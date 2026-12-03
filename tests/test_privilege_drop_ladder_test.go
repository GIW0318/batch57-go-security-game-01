package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-07"
)

var dropStepIDs = []string{
	impl.StepSupplementaryGroups,
	impl.StepPrimaryGroup,
	impl.StepUserID,
	impl.StepCapabilities,
	impl.StepNoNewPrivileges,
}

func newLadder(t *testing.T) *impl.PrivilegeDropLadder {
	t.Helper()
	ladder := impl.NewPrivilegeDropLadder()
	for _, id := range dropStepIDs {
		if _, err := ladder.RegisterStep(id); err != nil {
			t.Fatalf("RegisterStep(%q) failed: %v", id, err)
		}
	}
	return ladder
}

func mustStart(t *testing.T, ladder *impl.PrivilegeDropLadder) {
	t.Helper()
	if _, err := ladder.RequestDrop(); err != nil {
		t.Fatalf("RequestDrop failed: %v", err)
	}
}

func mustExecute(t *testing.T, ladder *impl.PrivilegeDropLadder, stepID string) impl.DropStep {
	t.Helper()
	step, err := ladder.ExecuteStep(stepID)
	if err != nil {
		t.Fatalf("ExecuteStep(%q) failed: %v", stepID, err)
	}
	return step
}

func mustConfirm(t *testing.T, ladder *impl.PrivilegeDropLadder, stepID string) impl.DropStep {
	t.Helper()
	step, err := ladder.ConfirmStep(stepID)
	if err != nil {
		t.Fatalf("ConfirmStep(%q) failed: %v", stepID, err)
	}
	return step
}

func TestRegisterStepValidation(t *testing.T) {
	ladder := impl.NewPrivilegeDropLadder()
	if _, err := ladder.RegisterStep("bogus_step"); !errors.Is(err, impl.ErrInvalidStep) {
		t.Fatalf("unknown step error = %v, want ErrInvalidStep", err)
	}
	if _, err := ladder.RegisterStep(impl.StepPrimaryGroup); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("out of order first step error = %v, want ErrStepOrder", err)
	}
	if _, err := ladder.RegisterStep(impl.StepSupplementaryGroups); err != nil {
		t.Fatalf("first step rejected: %v", err)
	}
	if _, err := ladder.RegisterStep(impl.StepSupplementaryGroups); !errors.Is(err, impl.ErrStepExists) {
		t.Fatalf("duplicate step error = %v, want ErrStepExists", err)
	}
	if _, ok := ladder.StepStateOf(impl.StepSupplementaryGroups); !ok {
		t.Fatal("StepStateOf(supplementary_groups) not found")
	}
	if _, ok := ladder.StepStateOf(impl.StepUserID); ok {
		t.Fatal("StepStateOf(user_id) found before registration")
	}
	if _, err := ladder.RegisterStep(impl.StepUserID); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("skipped step error = %v, want ErrStepOrder", err)
	}
}

func TestRegisterStepSequence(t *testing.T) {
	ladder := newLadder(t)
	steps := ladder.Steps()
	if len(steps) != len(dropStepIDs) {
		t.Fatalf("registered steps = %d, want %d", len(steps), len(dropStepIDs))
	}
	for i, step := range steps {
		if step.ID != dropStepIDs[i] || step.Position != i || step.State != impl.StepPending {
			t.Fatalf("step %d = %+v, want %q pending", i, step, dropStepIDs[i])
		}
	}
	if got := ladder.Level(); got != impl.LevelPrivileged {
		t.Fatalf("initial level = %q, want %q", got, impl.LevelPrivileged)
	}
	if got := ladder.IrreversibleSteps(); len(got) != 0 {
		t.Fatalf("initial irreversible steps = %v, want none", got)
	}
	status := ladder.Status()
	if status.Status != impl.DropNotStarted || status.CurrentStep != impl.StepSupplementaryGroups {
		t.Fatalf("initial status = %+v, want not started at first step", status)
	}
}

func TestRequestDropRules(t *testing.T) {
	empty := impl.NewPrivilegeDropLadder()
	if _, err := empty.RequestDrop(); !errors.Is(err, impl.ErrDropState) {
		t.Fatalf("request on empty ladder error = %v, want ErrDropState", err)
	}
	ladder := newLadder(t)
	if _, err := ladder.ExecuteStep(impl.StepSupplementaryGroups); !errors.Is(err, impl.ErrDropState) {
		t.Fatalf("execute before request error = %v, want ErrDropState", err)
	}
	mustStart(t, ladder)
	status := ladder.Status()
	if status.Status != impl.DropInProgress || status.CurrentStep != impl.StepSupplementaryGroups {
		t.Fatalf("status after request = %+v, want in progress at first step", status)
	}
	if status.Level != impl.LevelPrivileged {
		t.Fatalf("level after request = %q, want privileged", status.Level)
	}
}

func TestExecuteStepOrdering(t *testing.T) {
	ladder := newLadder(t)
	mustStart(t, ladder)
	if _, err := ladder.ExecuteStep(impl.StepPrimaryGroup); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("skipping first step error = %v, want ErrStepOrder", err)
	}
	if _, err := ladder.ExecuteStep("bogus_step"); !errors.Is(err, impl.ErrStepNotFound) {
		t.Fatalf("unknown step error = %v, want ErrStepNotFound", err)
	}
	mustExecute(t, ladder, impl.StepSupplementaryGroups)
	if _, err := ladder.Abort("operator stop"); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if _, err := ladder.ExecuteStep(impl.StepPrimaryGroup); !errors.Is(err, impl.ErrDropState) {
		t.Fatalf("execute after abort error = %v, want ErrDropState", err)
	}
}

func TestConfirmRequiresExecution(t *testing.T) {
	ladder := newLadder(t)
	mustStart(t, ladder)
	if _, err := ladder.ConfirmStep(impl.StepSupplementaryGroups); !errors.Is(err, impl.ErrStepState) {
		t.Fatalf("confirm pending step error = %v, want ErrStepState", err)
	}
	if _, err := ladder.ConfirmStep("bogus_step"); !errors.Is(err, impl.ErrStepNotFound) {
		t.Fatalf("confirm unknown step error = %v, want ErrStepNotFound", err)
	}
	mustExecute(t, ladder, impl.StepSupplementaryGroups)
	if _, err := ladder.ConfirmStep(impl.StepSupplementaryGroups); err != nil {
		t.Fatalf("confirm executed step failed: %v", err)
	}
}

func TestExecuteStepIdempotent(t *testing.T) {
	ladder := newLadder(t)
	mustStart(t, ladder)
	first := mustExecute(t, ladder, impl.StepSupplementaryGroups)
	if first.State != impl.StepExecuted || first.ExecuteSeq == 0 {
		t.Fatalf("first execution = %+v, want executed with sequence", first)
	}
	second := mustExecute(t, ladder, impl.StepSupplementaryGroups)
	if second.State != impl.StepExecuted || second.ExecuteSeq != first.ExecuteSeq {
		t.Fatalf("second execution = %+v, want same sequence %d", second, first.ExecuteSeq)
	}
	if got := ladder.Status().Seq; got != first.ExecuteSeq {
		t.Fatalf("sequence after repeated execute = %d, want %d", got, first.ExecuteSeq)
	}
	if got := ladder.Steps()[0]; got.ExecuteSeq != first.ExecuteSeq {
		t.Fatalf("stored step = %+v, want sequence %d", got, first.ExecuteSeq)
	}
}

func TestConfirmMarksIrreversible(t *testing.T) {
	ladder := newLadder(t)
	mustStart(t, ladder)
	executed := mustExecute(t, ladder, impl.StepSupplementaryGroups)
	confirmed := mustConfirm(t, ladder, impl.StepSupplementaryGroups)
	if confirmed.State != impl.StepIrreversible {
		t.Fatalf("confirmed step = %+v, want irreversible", confirmed)
	}
	if confirmed.ConfirmSeq <= executed.ExecuteSeq {
		t.Fatalf("confirm sequence = %d, want greater than execute %d", confirmed.ConfirmSeq, executed.ExecuteSeq)
	}
	if got := ladder.Level(); got != impl.LevelPartial {
		t.Fatalf("level after first confirm = %q, want %q", got, impl.LevelPartial)
	}
	if got := ladder.IrreversibleSteps(); !reflect.DeepEqual(got, []string{impl.StepSupplementaryGroups}) {
		t.Fatalf("irreversible steps = %v, want [supplementary_groups]", got)
	}
	again := mustConfirm(t, ladder, impl.StepSupplementaryGroups)
	if again.ConfirmSeq != confirmed.ConfirmSeq {
		t.Fatalf("repeated confirm sequence = %d, want %d", again.ConfirmSeq, confirmed.ConfirmSeq)
	}
}

func TestFullDropCompletes(t *testing.T) {
	ladder := newLadder(t)
	mustStart(t, ladder)
	for _, id := range dropStepIDs {
		mustExecute(t, ladder, id)
		mustConfirm(t, ladder, id)
	}
	status := ladder.Status()
	if status.Status != impl.DropCompleted {
		t.Fatalf("final status = %q, want completed", status.Status)
	}
	if status.Level != impl.LevelUnprivileged {
		t.Fatalf("final level = %q, want unprivileged", status.Level)
	}
	if status.CurrentStep != "" {
		t.Fatalf("final current step = %q, want empty", status.CurrentStep)
	}
	if len(status.Irreversible) != len(dropStepIDs) {
		t.Fatalf("final irreversible = %v, want all steps", status.Irreversible)
	}
	for _, step := range ladder.Steps() {
		if step.State != impl.StepIrreversible {
			t.Fatalf("step %q = %q, want irreversible", step.ID, step.State)
		}
	}
}

func TestFailStepAborts(t *testing.T) {
	ladder := newLadder(t)
	mustStart(t, ladder)
	mustExecute(t, ladder, impl.StepSupplementaryGroups)
	mustConfirm(t, ladder, impl.StepSupplementaryGroups)
	mustExecute(t, ladder, impl.StepPrimaryGroup)
	state, err := ladder.FailStep(impl.StepPrimaryGroup, "group switch denied")
	if err != nil {
		t.Fatalf("FailStep failed: %v", err)
	}
	if state.Status != impl.DropAborted || state.AbortCount != 1 || state.AbortReason != "group switch denied" {
		t.Fatalf("aborted state = %+v, want aborted with reason", state)
	}
	if state.Level != impl.LevelPartial {
		t.Fatalf("level after failure = %q, want partial", state.Level)
	}
	if got := ladder.IrreversibleSteps(); !reflect.DeepEqual(got, []string{impl.StepSupplementaryGroups}) {
		t.Fatalf("irreversible after failure = %v, want only first step", got)
	}
	failed, ok := ladder.StepStateOf(impl.StepPrimaryGroup)
	if !ok || failed.State != impl.StepFailed || failed.FailSeq == 0 || failed.Reason != "group switch denied" {
		t.Fatalf("failed step = %+v, %v; want failed with reason", failed, ok)
	}
}

func TestAbortKeepsLevel(t *testing.T) {
	ladder := newLadder(t)
	mustStart(t, ladder)
	mustExecute(t, ladder, impl.StepSupplementaryGroups)
	mustConfirm(t, ladder, impl.StepSupplementaryGroups)
	mustExecute(t, ladder, impl.StepPrimaryGroup)
	state, err := ladder.Abort("operator stop")
	if err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if state.Status != impl.DropAborted || state.AbortCount != 1 {
		t.Fatalf("abort state = %+v, want aborted once", state)
	}
	if state.Level != impl.LevelPartial {
		t.Fatalf("level after abort = %q, want partial", state.Level)
	}
	if got := len(ladder.IrreversibleSteps()); got != 1 {
		t.Fatalf("irreversible count after abort = %d, want 1", got)
	}
	if _, err := ladder.ConfirmStep(impl.StepPrimaryGroup); !errors.Is(err, impl.ErrDropState) {
		t.Fatalf("confirm after abort error = %v, want ErrDropState", err)
	}
}

func TestLevelTransitions(t *testing.T) {
	ladder := newLadder(t)
	if got := ladder.Level(); got != impl.LevelPrivileged {
		t.Fatalf("level before drop = %q, want privileged", got)
	}
	mustStart(t, ladder)
	mustExecute(t, ladder, impl.StepSupplementaryGroups)
	mustConfirm(t, ladder, impl.StepSupplementaryGroups)
	if got := ladder.Level(); got != impl.LevelPartial {
		t.Fatalf("level after first confirm = %q, want partial", got)
	}
	mustExecute(t, ladder, impl.StepPrimaryGroup)
	mustConfirm(t, ladder, impl.StepPrimaryGroup)
	if got := ladder.Level(); got != impl.LevelPartial {
		t.Fatalf("level after second confirm = %q, want partial", got)
	}
	for _, id := range dropStepIDs[2:] {
		mustExecute(t, ladder, id)
		mustConfirm(t, ladder, id)
	}
	if got := ladder.Level(); got != impl.LevelUnprivileged {
		t.Fatalf("level after full drop = %q, want unprivileged", got)
	}
	if _, err := ladder.RequestDrop(); !errors.Is(err, impl.ErrDropState) {
		t.Fatalf("request after completion error = %v, want ErrDropState", err)
	}
}

func TestStatusReportsCurrentStep(t *testing.T) {
	ladder := newLadder(t)
	mustStart(t, ladder)
	if got := ladder.Status().CurrentStep; got != impl.StepSupplementaryGroups {
		t.Fatalf("current step before execute = %q, want supplementary_groups", got)
	}
	mustExecute(t, ladder, impl.StepSupplementaryGroups)
	mustConfirm(t, ladder, impl.StepSupplementaryGroups)
	if got := ladder.Status().CurrentStep; got != impl.StepPrimaryGroup {
		t.Fatalf("current step after first confirm = %q, want primary_group", got)
	}
	mustExecute(t, ladder, impl.StepPrimaryGroup)
	status := ladder.Status()
	if status.CurrentStep != impl.StepPrimaryGroup {
		t.Fatalf("current step after execute = %q, want primary_group", status.CurrentStep)
	}
	if status.Seq != 3 {
		t.Fatalf("sequence = %d, want 3", status.Seq)
	}
}

func TestConcurrentExecuteSameStep(t *testing.T) {
	ladder := newLadder(t)
	mustStart(t, ladder)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.DropStep, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			step, err := ladder.ExecuteStep(impl.StepSupplementaryGroups)
			results <- step
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ExecuteStep failed: %v", err)
		}
	}
	var want int
	for step := range results {
		if step.State != impl.StepExecuted {
			t.Fatalf("concurrent result = %+v, want executed", step)
		}
		if want == 0 {
			want = step.ExecuteSeq
		}
		if step.ExecuteSeq != want {
			t.Fatalf("concurrent execute sequence = %d, want %d", step.ExecuteSeq, want)
		}
	}
	if got := ladder.Status().Seq; got != want {
		t.Fatalf("stored sequence = %d, want %d", got, want)
	}
	confirmed := mustConfirm(t, ladder, impl.StepSupplementaryGroups)
	if confirmed.ConfirmSeq != want+1 {
		t.Fatalf("confirm sequence = %d, want %d", confirmed.ConfirmSeq, want+1)
	}
}

func TestSnapshotRestore(t *testing.T) {
	ladder := newLadder(t)
	mustStart(t, ladder)
	mustExecute(t, ladder, impl.StepSupplementaryGroups)
	mustConfirm(t, ladder, impl.StepSupplementaryGroups)
	mustExecute(t, ladder, impl.StepPrimaryGroup)
	data, err := ladder.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewPrivilegeDropLadder()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Steps(), ladder.Steps()) {
		t.Fatalf("restored steps = %+v, want %+v", restored.Steps(), ladder.Steps())
	}
	status := restored.Status()
	if status.Status != impl.DropInProgress || status.Level != impl.LevelPartial || status.CurrentStep != impl.StepPrimaryGroup {
		t.Fatalf("restored status = %+v, want in progress partial at primary_group", status)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Level(); got != impl.LevelPartial {
		t.Fatalf("level after bad restore = %q, want partial", got)
	}
	if got := len(restored.Steps()); got != len(dropStepIDs) {
		t.Fatalf("step count after bad restore = %d, want %d", got, len(dropStepIDs))
	}
	confirmed := mustConfirm(t, restored, impl.StepPrimaryGroup)
	if confirmed.State != impl.StepIrreversible {
		t.Fatalf("confirm after restore = %+v, want irreversible", confirmed)
	}
	if got := restored.Status().CurrentStep; got != impl.StepUserID {
		t.Fatalf("current step after restore confirm = %q, want user_id", got)
	}
}

func TestUnknownQueriesAndTerminalErrors(t *testing.T) {
	ladder := newLadder(t)
	if _, ok := ladder.StepStateOf("bogus_step"); ok {
		t.Fatal("StepStateOf(bogus_step) found")
	}
	if _, err := ladder.Abort("stop"); !errors.Is(err, impl.ErrDropState) {
		t.Fatalf("abort before request error = %v, want ErrDropState", err)
	}
	if _, err := ladder.Resume(); !errors.Is(err, impl.ErrDropState) {
		t.Fatalf("resume before abort error = %v, want ErrDropState", err)
	}
	if _, err := ladder.FailStep(impl.StepSupplementaryGroups, "x"); !errors.Is(err, impl.ErrDropState) {
		t.Fatalf("fail before request error = %v, want ErrDropState", err)
	}
	mustStart(t, ladder)
	for _, id := range dropStepIDs {
		mustExecute(t, ladder, id)
		mustConfirm(t, ladder, id)
	}
	if _, err := ladder.ConfirmStep(impl.StepSupplementaryGroups); !errors.Is(err, impl.ErrDropState) {
		t.Fatalf("confirm after completion error = %v, want ErrDropState", err)
	}
	if got := ladder.Steps(); len(got) != len(dropStepIDs) {
		t.Fatalf("steps after terminal errors = %d, want %d", len(got), len(dropStepIDs))
	}
}
