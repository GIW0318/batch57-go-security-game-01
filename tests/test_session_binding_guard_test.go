package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-14"
)

func baseTraits() impl.ClientTraits {
	return impl.ClientTraits{
		DeviceKey:     "device-a",
		CredentialID:  "credential-a",
		UserAgent:     "agent-a",
		Locale:        "zh-CN",
		NetworkPrefix: "10.0.0.0/8",
	}
}

func newGuard(maxSessions, maxWeak int) *impl.SessionBindingGuard {
	return impl.NewSessionBindingGuard(impl.BindingConfig{
		MaxSessions:   maxSessions,
		MaxWeakDrifts: maxWeak,
	})
}

func mustBind(t *testing.T, g *impl.SessionBindingGuard, sessionID, userID string, traits impl.ClientTraits) impl.Binding {
	t.Helper()
	binding, err := g.Bind(sessionID, userID, traits)
	if err != nil {
		t.Fatalf("Bind(%q, %q) failed: %v", sessionID, userID, err)
	}
	return binding
}

func mustSubmit(t *testing.T, g *impl.SessionBindingGuard, sessionID string, traits impl.ClientTraits, op string) impl.CheckResult {
	t.Helper()
	result, err := g.SubmitTraits(sessionID, traits, op)
	if err != nil {
		t.Fatalf("SubmitTraits(%q, %q) failed: %v", sessionID, op, err)
	}
	return result
}

func TestBindValidationAndLimit(t *testing.T) {
	g := newGuard(1, 3)
	if _, err := g.Bind(" ", "u-1", baseTraits()); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank session error = %v, want ErrInvalidSession", err)
	}
	if _, err := g.Bind("s-1", " ", baseTraits()); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank user error = %v, want ErrInvalidSession", err)
	}
	weak := baseTraits()
	weak.DeviceKey = ""
	if _, err := g.Bind("s-1", "u-1", weak); !errors.Is(err, impl.ErrInvalidTraits) {
		t.Fatalf("missing strong trait error = %v, want ErrInvalidTraits", err)
	}
	mustBind(t, g, "s-1", "u-1", baseTraits())
	if _, err := g.Bind("s-1", "u-1", baseTraits()); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
	if _, err := g.Bind("s-2", "u-1", baseTraits()); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("session limit error = %v, want ErrSessionLimit", err)
	}
}

func TestBindReturnsBoundSnapshot(t *testing.T) {
	g := newGuard(8, 3)
	traits := baseTraits()
	binding := mustBind(t, g, "s-1", "u-1", traits)
	if binding.State != impl.StateBound || binding.Generation != 1 || binding.Traits != traits {
		t.Fatalf("binding = %+v, want bound generation 1 with traits", binding)
	}
	got, ok := g.StateOf("s-1")
	if !ok || got != binding {
		t.Fatalf("StateOf(s-1) = %+v, %v; want %+v", got, ok, binding)
	}
}

func TestNoDriftStaysBound(t *testing.T) {
	g := newGuard(8, 3)
	mustBind(t, g, "s-1", "u-1", baseTraits())
	result := mustSubmit(t, g, "s-1", baseTraits(), impl.OpSensitive)
	if !result.Allowed || result.Drift != impl.DriftNone || result.State != impl.StateBound {
		t.Fatalf("no drift result = %+v, want allowed bound with no drift", result)
	}
	if len(result.Changed) != 0 {
		t.Fatalf("changed components = %v, want none", result.Changed)
	}
}

func TestWeakDriftEntersObserving(t *testing.T) {
	g := newGuard(8, 3)
	mustBind(t, g, "s-1", "u-1", baseTraits())
	traits := baseTraits()
	traits.UserAgent = "agent-b"
	result := mustSubmit(t, g, "s-1", traits, impl.OpSensitive)
	if result.State != impl.StateObserving || result.Drift != impl.DriftWeak || result.WeakDrifts != 1 {
		t.Fatalf("weak drift result = %+v, want observing with count 1", result)
	}
	if !result.Allowed {
		t.Fatalf("weak drift allowed = false, want operations still allowed")
	}
	if len(result.Changed) != 1 || result.Changed[0] != "user_agent" {
		t.Fatalf("changed = %v, want user_agent", result.Changed)
	}
	traits.Locale = "en-US"
	second := mustSubmit(t, g, "s-1", traits, impl.OpSensitive)
	if second.WeakDrifts != 2 || second.State != impl.StateObserving {
		t.Fatalf("second weak drift = %+v, want observing with count 2", second)
	}
}

func TestStrongDriftPendingDeniesSensitive(t *testing.T) {
	g := newGuard(8, 3)
	mustBind(t, g, "s-1", "u-1", baseTraits())
	traits := baseTraits()
	traits.DeviceKey = "device-b"
	result := mustSubmit(t, g, "s-1", traits, impl.OpSensitive)
	if result.State != impl.StatePendingReauth || result.Drift != impl.DriftStrong {
		t.Fatalf("strong drift result = %+v, want pending with strong drift", result)
	}
	if result.Allowed {
		t.Fatalf("sensitive operation allowed after strong drift, want denied")
	}
	if result.Reason != impl.ReasonReauthRequired {
		t.Fatalf("reason = %q, want %q", result.Reason, impl.ReasonReauthRequired)
	}
	state, _ := g.StateOf("s-1")
	if state.State != impl.StatePendingReauth || state.Traits != baseTraits() {
		t.Fatalf("session after strong drift = %+v, want pending with original binding snapshot", state)
	}
}

func TestObservingRecoversToBound(t *testing.T) {
	g := newGuard(8, 3)
	mustBind(t, g, "s-1", "u-1", baseTraits())
	traits := baseTraits()
	traits.NetworkPrefix = "192.168.0.0/16"
	mustSubmit(t, g, "s-1", traits, impl.OpSensitive)
	result := mustSubmit(t, g, "s-1", baseTraits(), impl.OpSensitive)
	if result.State != impl.StateBound || result.WeakDrifts != 0 || result.Drift != impl.DriftNone {
		t.Fatalf("recovery result = %+v, want bound with zero weak drifts", result)
	}
	if count, ok := g.WeakDrifts("s-1"); !ok || count != 0 {
		t.Fatalf("WeakDrifts = %d, %v; want 0", count, ok)
	}
}

func TestSetWeakDriftLimitValidation(t *testing.T) {
	g := newGuard(8, 3)
	if err := g.SetWeakDriftLimit(0); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("zero limit error = %v, want ErrInvalidLimit", err)
	}
	if err := g.SetWeakDriftLimit(11); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("oversized limit error = %v, want ErrInvalidLimit", err)
	}
	if err := g.SetWeakDriftLimit(5); err != nil {
		t.Fatalf("SetWeakDriftLimit(5) failed: %v", err)
	}
	if got := g.Config().MaxWeakDrifts; got != 5 {
		t.Fatalf("drift limit = %d, want 5", got)
	}
}

func TestRebindRequiresPendingState(t *testing.T) {
	g := newGuard(8, 3)
	mustBind(t, g, "s-1", "u-1", baseTraits())
	if _, err := g.Rebind("s-1", "s-2", baseTraits()); !errors.Is(err, impl.ErrRebindNotAllowed) {
		t.Fatalf("rebind bound error = %v, want ErrRebindNotAllowed", err)
	}
	traits := baseTraits()
	traits.UserAgent = "agent-c"
	mustSubmit(t, g, "s-1", traits, impl.OpSensitive)
	if _, err := g.Rebind("s-1", "s-2", baseTraits()); !errors.Is(err, impl.ErrRebindNotAllowed) {
		t.Fatalf("rebind observing error = %v, want ErrRebindNotAllowed", err)
	}
}

func TestRebindCreatesNewBoundSession(t *testing.T) {
	g := newGuard(8, 3)
	mustBind(t, g, "s-1", "u-1", baseTraits())
	traits := baseTraits()
	traits.DeviceKey = "device-b"
	mustSubmit(t, g, "s-1", traits, impl.OpSensitive)
	newTraits := impl.ClientTraits{
		DeviceKey:     "device-b",
		CredentialID:  "credential-b",
		UserAgent:     "agent-b",
		Locale:        "en-US",
		NetworkPrefix: "192.168.0.0/16",
	}
	result, err := g.Rebind("s-1", "s-2", newTraits)
	if err != nil {
		t.Fatalf("Rebind failed: %v", err)
	}
	if result.OldSessionID != "s-1" || result.NewSessionID != "s-2" || result.OldState != impl.StateRetired {
		t.Fatalf("rebind result = %+v, want old s-1 retired and new s-2", result)
	}
	if result.NewBinding.State != impl.StateBound || result.NewBinding.Generation != 2 ||
		result.NewBinding.Traits != newTraits || result.NewBinding.BoundFrom != "s-1" {
		t.Fatalf("new binding = %+v, want bound generation 2 from s-1", result.NewBinding)
	}
	if got, ok := g.StateOf("s-2"); !ok || got != result.NewBinding {
		t.Fatalf("StateOf(s-2) = %+v, %v; want new binding", got, ok)
	}
}

func TestRebindValidation(t *testing.T) {
	g := newGuard(8, 3)
	mustBind(t, g, "s-1", "u-1", baseTraits())
	traits := baseTraits()
	traits.CredentialID = "credential-b"
	mustSubmit(t, g, "s-1", traits, impl.OpSensitive)
	if _, err := g.Rebind("s-1", " ", baseTraits()); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank new session error = %v, want ErrInvalidSession", err)
	}
	mustBind(t, g, "s-other", "u-2", baseTraits())
	if _, err := g.Rebind("s-1", "s-other", baseTraits()); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("existing new session error = %v, want ErrSessionExists", err)
	}
	if _, err := g.Rebind("missing", "s-9", baseTraits()); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown old session error = %v, want ErrSessionNotFound", err)
	}
	if _, err := g.Rebind("s-1", "s-2", baseTraits()); err != nil {
		t.Fatalf("Rebind(s-1, s-2) failed: %v", err)
	}
	if _, err := g.Rebind("s-1", "s-3", baseTraits()); !errors.Is(err, impl.ErrSessionRetired) {
		t.Fatalf("rebind retired error = %v, want ErrSessionRetired", err)
	}
}

func TestRetireIsIdempotent(t *testing.T) {
	g := newGuard(8, 3)
	mustBind(t, g, "s-1", "u-1", baseTraits())
	first, err := g.Retire("s-1")
	if err != nil {
		t.Fatalf("Retire failed: %v", err)
	}
	if first.State != impl.StateRetired || first.RetireReason != impl.ReasonRetired {
		t.Fatalf("retired binding = %+v, want retired with reason", first)
	}
	second, err := g.Retire("s-1")
	if err != nil {
		t.Fatalf("second Retire failed: %v", err)
	}
	if second.State != impl.StateRetired || second.RetireReason != first.RetireReason {
		t.Fatalf("second retire = %+v, want same retired record", second)
	}
	if _, err := g.Retire("missing"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("retire unknown error = %v, want ErrSessionNotFound", err)
	}
}

func TestPendingReauthListSortedBySessionID(t *testing.T) {
	g := newGuard(8, 3)
	for _, id := range []string{"s-3", "s-1", "s-2"} {
		mustBind(t, g, id, "u-1", baseTraits())
	}
	drifted := baseTraits()
	drifted.DeviceKey = "device-b"
	mustSubmit(t, g, "s-3", drifted, impl.OpSensitive)
	mustSubmit(t, g, "s-1", drifted, impl.OpSensitive)
	pending := g.PendingReauth("u-1")
	if len(pending) != 2 || pending[0].SessionID != "s-1" || pending[1].SessionID != "s-3" {
		t.Fatalf("pending sessions = %+v, want s-1 then s-3", pending)
	}
	if got := g.PendingReauth("u-other"); len(got) != 0 {
		t.Fatalf("pending for other user = %+v, want empty", got)
	}
	if got := g.PendingReauth("u-1"); len(got) != 2 || got[0].State != impl.StatePendingReauth {
		t.Fatalf("pending states = %+v, want pending reauth", got)
	}
}

func TestSubmitTraitsValidation(t *testing.T) {
	g := newGuard(8, 3)
	mustBind(t, g, "s-1", "u-1", baseTraits())
	if _, err := g.SubmitTraits("missing", baseTraits(), impl.OpRead); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session error = %v, want ErrSessionNotFound", err)
	}
	if _, err := g.SubmitTraits("s-1", baseTraits(), "write"); !errors.Is(err, impl.ErrInvalidOpClass) {
		t.Fatalf("invalid op class error = %v, want ErrInvalidOpClass", err)
	}
}

func TestSnapshotRestoreKeepsPendingReauth(t *testing.T) {
	g := newGuard(8, 3)
	mustBind(t, g, "s-1", "u-1", baseTraits())
	traits := baseTraits()
	traits.DeviceKey = "device-b"
	mustSubmit(t, g, "s-1", traits, impl.OpSensitive)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.StateOf("s-1")
	if !ok || state.State != impl.StatePendingReauth || state.Traits != baseTraits() {
		t.Fatalf("restored session = %+v, %v; want pending with original traits", state, ok)
	}
	result := mustSubmit(t, restored, "s-1", baseTraits(), impl.OpSensitive)
	if result.Allowed || result.Reason != impl.ReasonReauthRequired {
		t.Fatalf("restored sensitive check = %+v, want denied reauth", result)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.StateOf("s-1"); !ok {
		t.Fatalf("state lost after bad restore")
	}
	if _, err := restored.Bind("s-1", "u-1", baseTraits()); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate after restore error = %v, want ErrSessionExists", err)
	}
}

func TestConcurrentRebindSingleWinner(t *testing.T) {
	g := newGuard(64, 3)
	mustBind(t, g, "s-old", "u-1", baseTraits())
	traits := baseTraits()
	traits.DeviceKey = "device-b"
	mustSubmit(t, g, "s-old", traits, impl.OpSensitive)
	const workers = 16
	var wg sync.WaitGroup
	success := make(chan impl.RebindResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			result, err := g.Rebind("s-old", fmt.Sprintf("s-new-%02d", n), baseTraits())
			if err == nil {
				success <- result
			}
			errs <- err
		}(i)
	}
	wg.Wait()
	close(success)
	close(errs)
	winners := 0
	for range success {
		winners++
	}
	if winners != 1 {
		t.Fatalf("successful rebinds = %d, want exactly 1", winners)
	}
	failures := 0
	for err := range errs {
		if err != nil {
			failures++
		}
	}
	if failures != workers-1 {
		t.Fatalf("failed rebinds = %d, want %d", failures, workers-1)
	}
	created := 0
	for i := 0; i < workers; i++ {
		if _, ok := g.StateOf(fmt.Sprintf("s-new-%02d", i)); ok {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("created new sessions = %d, want 1", created)
	}
}
