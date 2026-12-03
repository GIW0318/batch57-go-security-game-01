package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-29"
)

var flowNow = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)

func newCoordinator(t *testing.T) *impl.LoginFlowCoordinator {
	t.Helper()
	c := impl.NewLoginFlowCoordinator(impl.FlowConfig{
		MaxFlows: 8,
		FlowTTL:  10 * time.Minute,
	})
	c.SetNow(flowNow)
	return c
}

func createFlow(t *testing.T, c *impl.LoginFlowCoordinator, contextID, tabID, subject, action string) impl.LoginFlow {
	t.Helper()
	flow, err := c.CreateFlow(impl.BrowserContext{ContextID: contextID, TabID: tabID}, subject, action)
	if err != nil {
		t.Fatalf("CreateFlow(%q, %q) failed: %v", contextID, tabID, err)
	}
	return flow
}

func submitPrimary(t *testing.T, c *impl.LoginFlowCoordinator, flowID, assertion string) impl.StepResult {
	t.Helper()
	step, err := c.SubmitPrimary(flowID, assertion)
	if err != nil {
		t.Fatalf("SubmitPrimary(%q) failed: %v", flowID, err)
	}
	return step
}

func prepareSecond(t *testing.T, c *impl.LoginFlowCoordinator, flowID, method string) impl.LoginFlow {
	t.Helper()
	flow, err := c.PrepareSecond(flowID, method)
	if err != nil {
		t.Fatalf("PrepareSecond(%q, %q) failed: %v", flowID, method, err)
	}
	return flow
}

func flowState(t *testing.T, c *impl.LoginFlowCoordinator, flowID string) impl.LoginFlow {
	t.Helper()
	flow, ok := c.StateOf(flowID)
	if !ok {
		t.Fatalf("StateOf(%q) not found", flowID)
	}
	return flow
}

func TestCreateFlowValidatesInputs(t *testing.T) {
	c := newCoordinator(t)
	if _, err := c.CreateFlow(impl.BrowserContext{ContextID: "  ", TabID: "t"}, "user-1", "pay"); !errors.Is(err, impl.ErrInvalidContext) {
		t.Fatalf("blank context error = %v, want ErrInvalidContext", err)
	}
	if _, err := c.CreateFlow(impl.BrowserContext{ContextID: "ctx"}, "  ", "pay"); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("blank subject error = %v, want ErrInvalidSubject", err)
	}
	if _, err := c.CreateFlow(impl.BrowserContext{ContextID: "ctx"}, "user-1", " "); !errors.Is(err, impl.ErrInvalidFlow) {
		t.Fatalf("blank target error = %v, want ErrInvalidFlow", err)
	}

	limited := impl.NewLoginFlowCoordinator(impl.FlowConfig{MaxFlows: 1, FlowTTL: 10 * time.Minute})
	limited.SetNow(flowNow)
	createFlow(t, limited, "ctx-1", "tab", "user-1", "pay")
	if _, err := limited.CreateFlow(impl.BrowserContext{ContextID: "ctx-2", TabID: "tab"}, "user-2", "pay"); !errors.Is(err, impl.ErrFlowLimit) {
		t.Fatalf("over limit error = %v, want ErrFlowLimit", err)
	}
}

func TestCreateFlowInitialState(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-7", "user-1", "confirm-transfer")
	if flow.FlowID == "" {
		t.Fatalf("new flow has empty identifier")
	}
	if flow.State != impl.FlowCreated || flow.Generation != 1 {
		t.Fatalf("new flow = %+v, want created generation 1", flow)
	}
	if flow.ContextID != "ctx-1" || flow.TabID != "tab-7" || flow.SubjectID != "user-1" || flow.TargetAction != "confirm-transfer" {
		t.Fatalf("new flow binding = %+v, want context, tab, subject and action kept", flow)
	}
	if !flow.CreatedAt.Equal(flowNow) || !flow.ExpiresAt.Equal(flowNow.Add(10*time.Minute)) {
		t.Fatalf("new flow times = %v / %v, want created and expiry from logical clock", flow.CreatedAt, flow.ExpiresAt)
	}
	if len(flow.Steps) != 0 {
		t.Fatalf("new flow steps = %d, want none", len(flow.Steps))
	}
}

func TestSubmitPrimaryAdvancesToPrimaryPassed(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	step := submitPrimary(t, c, flow.FlowID, "primary-assertion")
	if step.Outcome != impl.OutcomeAccepted || step.Step != impl.StepPrimary {
		t.Fatalf("primary step = %+v, want accepted primary", step)
	}
	if step.AcceptedAt.IsZero() {
		t.Fatalf("primary step accepted at is zero")
	}
	stored := flowState(t, c, flow.FlowID)
	if stored.State != impl.FlowPrimaryPassed || len(stored.Steps) != 1 {
		t.Fatalf("flow after primary = %+v, want primary_passed with one step", stored)
	}
}

func TestSubmitPrimaryReplayReturnsFirstResult(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	first := submitPrimary(t, c, flow.FlowID, "primary-assertion")
	c.SetNow(flowNow.Add(2 * time.Minute))
	second := submitPrimary(t, c, flow.FlowID, "primary-assertion")
	if second.Outcome != impl.OutcomeReplayed {
		t.Fatalf("replayed primary outcome = %q, want replayed", second.Outcome)
	}
	if !second.AcceptedAt.Equal(first.AcceptedAt) {
		t.Fatalf("replayed accepted at = %v, want first %v", second.AcceptedAt, first.AcceptedAt)
	}
	stored := flowState(t, c, flow.FlowID)
	if stored.State != impl.FlowPrimaryPassed || len(stored.Steps) != 1 {
		t.Fatalf("flow after replay = %+v, want primary_passed with one step", stored)
	}
}

func TestSubmitPrimaryRejectsDifferentAssertion(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	submitPrimary(t, c, flow.FlowID, "first-assertion")
	if _, err := c.SubmitPrimary(flow.FlowID, "other-assertion"); !errors.Is(err, impl.ErrStepConflict) {
		t.Fatalf("conflicting assertion error = %v, want ErrStepConflict", err)
	}
	if stored := flowState(t, c, flow.FlowID); stored.State != impl.FlowPrimaryPassed || len(stored.Steps) != 1 {
		t.Fatalf("flow after conflict = %+v, want unchanged primary_passed", stored)
	}
}

func TestPrepareSecondRules(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	if _, err := c.PrepareSecond(flow.FlowID, "totp"); !errors.Is(err, impl.ErrFlowState) {
		t.Fatalf("prepare before primary error = %v, want ErrFlowState", err)
	}
	submitPrimary(t, c, flow.FlowID, "primary-assertion")
	if _, err := c.PrepareSecond(flow.FlowID, "sms"); !errors.Is(err, impl.ErrMethodNotAllowed) {
		t.Fatalf("unknown method error = %v, want ErrMethodNotAllowed", err)
	}
	prepared := prepareSecond(t, c, flow.FlowID, "totp")
	if prepared.State != impl.FlowSecondPending || prepared.SecondMethod != "totp" {
		t.Fatalf("prepared flow = %+v, want second_pending with totp", prepared)
	}
}

func TestSubmitSecondCompletesFlowOnce(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	submitPrimary(t, c, flow.FlowID, "primary-assertion")
	prepareSecond(t, c, flow.FlowID, "totp")
	step, err := c.SubmitSecond(flow.FlowID, "second-assertion")
	if err != nil {
		t.Fatalf("SubmitSecond failed: %v", err)
	}
	if step.Outcome != impl.OutcomeAccepted || step.Step != impl.StepSecond {
		t.Fatalf("second step = %+v, want accepted second", step)
	}
	stored := flowState(t, c, flow.FlowID)
	if stored.State != impl.FlowCompleted || len(stored.Steps) != 2 {
		t.Fatalf("completed flow = %+v, want completed with two steps", stored)
	}
	if _, err := c.SubmitSecond(flow.FlowID, "second-assertion"); !errors.Is(err, impl.ErrFlowUsed) {
		t.Fatalf("second completion error = %v, want ErrFlowUsed", err)
	}
}

func TestSubmitSecondRequiresPreparedStage(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	if _, err := c.SubmitSecond(flow.FlowID, "second-assertion"); !errors.Is(err, impl.ErrFlowState) {
		t.Fatalf("second before primary error = %v, want ErrFlowState", err)
	}
	submitPrimary(t, c, flow.FlowID, "primary-assertion")
	if _, err := c.SubmitSecond(flow.FlowID, "second-assertion"); !errors.Is(err, impl.ErrFlowState) {
		t.Fatalf("second before method error = %v, want ErrFlowState", err)
	}
	if stored := flowState(t, c, flow.FlowID); stored.State != impl.FlowPrimaryPassed {
		t.Fatalf("flow after rejected second = %+v, want primary_passed", stored)
	}
}

func TestRestartFlowStartsNewGeneration(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	submitPrimary(t, c, flow.FlowID, "primary-assertion")
	prepareSecond(t, c, flow.FlowID, "totp")
	restarted, err := c.RestartFlow(flow.FlowID)
	if err != nil {
		t.Fatalf("RestartFlow failed: %v", err)
	}
	if restarted.FlowID == flow.FlowID || restarted.Generation != 2 {
		t.Fatalf("restarted flow = %+v, want new identifier at generation 2", restarted)
	}
	if restarted.State != impl.FlowCreated || len(restarted.Steps) != 0 {
		t.Fatalf("restarted flow = %+v, want created without steps", restarted)
	}
	old := flowState(t, c, flow.FlowID)
	if old.State != impl.FlowVoided || old.VoidReason != impl.VoidRestarted {
		t.Fatalf("old flow after restart = %+v, want voided by restart", old)
	}
	if _, err := c.SubmitSecond(restarted.FlowID, "second-assertion"); !errors.Is(err, impl.ErrFlowState) {
		t.Fatalf("second on restarted flow error = %v, want ErrFlowState", err)
	}
}

func TestCancelFlowVoidsAndFreesContext(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	cancelled, err := c.CancelFlow(flow.FlowID)
	if err != nil {
		t.Fatalf("CancelFlow failed: %v", err)
	}
	if cancelled.State != impl.FlowVoided || cancelled.VoidReason != impl.VoidCancelled {
		t.Fatalf("cancelled flow = %+v, want voided by cancel", cancelled)
	}
	if _, ok := c.ActiveFlow("ctx-1"); ok {
		t.Fatalf("ActiveFlow found a cancelled flow")
	}
	again, err := c.CancelFlow(flow.FlowID)
	if err != nil {
		t.Fatalf("second CancelFlow failed: %v", err)
	}
	if again.State != impl.FlowVoided || again.VoidReason != impl.VoidCancelled {
		t.Fatalf("second cancel = %+v, want same voided record", again)
	}
	next := createFlow(t, c, "ctx-1", "tab-2", "user-1", "pay")
	if next.State != impl.FlowCreated || next.Generation != 1 {
		t.Fatalf("flow after cancel = %+v, want fresh created flow", next)
	}
}

func TestSwitchMethodStartsOver(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	submitPrimary(t, c, flow.FlowID, "primary-assertion")
	prepareSecond(t, c, flow.FlowID, "totp")
	switched, err := c.SwitchMethod(flow.FlowID, "push")
	if err != nil {
		t.Fatalf("SwitchMethod failed: %v", err)
	}
	if switched.FlowID == flow.FlowID || switched.Generation != 2 {
		t.Fatalf("switched flow = %+v, want new identifier at generation 2", switched)
	}
	if switched.State != impl.FlowCreated || switched.SecondMethod != "push" || len(switched.Steps) != 0 {
		t.Fatalf("switched flow = %+v, want created push flow without steps", switched)
	}
	old := flowState(t, c, flow.FlowID)
	if old.State != impl.FlowVoided || old.VoidReason != impl.VoidSwitched {
		t.Fatalf("old flow after switch = %+v, want voided by switch", old)
	}
}

func TestConcurrentSecondFactorHasSingleWinner(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	submitPrimary(t, c, flow.FlowID, "primary-assertion")
	prepareSecond(t, c, flow.FlowID, "totp")

	const workers = 16
	type outcome struct {
		step impl.StepResult
		err  error
	}
	results := make(chan outcome, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			step, err := c.SubmitSecond(flow.FlowID, "second-assertion")
			results <- outcome{step: step, err: err}
		}(i)
	}
	wg.Wait()
	close(results)
	accepted := 0
	used := 0
	for item := range results {
		switch {
		case item.err == nil:
			accepted++
			if item.step.Outcome != impl.OutcomeAccepted {
				t.Fatalf("winning step = %+v, want accepted", item.step)
			}
		case errors.Is(item.err, impl.ErrFlowUsed):
			used++
		default:
			t.Fatalf("unexpected concurrent error: %v", item.err)
		}
	}
	if accepted != 1 || used != workers-1 {
		t.Fatalf("accepted=%d used=%d, want 1 and %d", accepted, used, workers-1)
	}
	if stored := flowState(t, c, flow.FlowID); stored.State != impl.FlowCompleted || len(stored.Steps) != 2 {
		t.Fatalf("flow after concurrent second = %+v, want completed with two steps", stored)
	}
}

func TestExpireDueVoidsLiveFlows(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	submitPrimary(t, c, flow.FlowID, "primary-assertion")
	prepareSecond(t, c, flow.FlowID, "totp")

	c.SetNow(flowNow.Add(5 * time.Minute))
	if got := c.ExpireDue(); got != 0 {
		t.Fatalf("ExpireDue before deadline = %d, want 0", got)
	}
	c.SetNow(flowNow.Add(11 * time.Minute))
	if got := c.ExpireDue(); got != 1 {
		t.Fatalf("ExpireDue after deadline = %d, want 1", got)
	}
	stored := flowState(t, c, flow.FlowID)
	if stored.State != impl.FlowVoided || stored.VoidReason != impl.VoidExpired {
		t.Fatalf("expired flow = %+v, want voided by expiry", stored)
	}
	if _, ok := c.ActiveFlow("ctx-1"); ok {
		t.Fatalf("ActiveFlow found an expired flow")
	}
	if got := c.ExpireDue(); got != 0 {
		t.Fatalf("second ExpireDue = %d, want 0", got)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := newCoordinator(t)
	pending := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	submitPrimary(t, c, pending.FlowID, "primary-assertion")
	prepareSecond(t, c, pending.FlowID, "totp")
	fresh := createFlow(t, c, "ctx-2", "tab-2", "user-2", "change-email")

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewLoginFlowCoordinator(impl.FlowConfig{MaxFlows: 8, FlowTTL: 10 * time.Minute})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored := flowState(t, restored, pending.FlowID)
	if stored.State != impl.FlowSecondPending || stored.SecondMethod != "totp" || len(stored.Steps) != 1 {
		t.Fatalf("restored pending flow = %+v, want second_pending with one step", stored)
	}
	if got := flowState(t, restored, fresh.FlowID); got.State != impl.FlowCreated {
		t.Fatalf("restored fresh flow = %+v, want created", got)
	}
	step, err := restored.SubmitSecond(pending.FlowID, "second-assertion")
	if err != nil {
		t.Fatalf("SubmitSecond after restore failed: %v", err)
	}
	if step.Outcome != impl.OutcomeAccepted {
		t.Fatalf("second after restore outcome = %q, want accepted", step.Outcome)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	c := newCoordinator(t)
	flow := createFlow(t, c, "ctx-1", "tab-1", "user-1", "pay")
	if err := c.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("broken snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("wrong version error = %v, want ErrBadSnapshot", err)
	}
	if stored := flowState(t, c, flow.FlowID); stored.State != impl.FlowCreated || stored.ContextID != "ctx-1" {
		t.Fatalf("flow after bad restore = %+v, want unchanged", stored)
	}
}
