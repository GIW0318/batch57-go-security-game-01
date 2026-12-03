package task

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch57-go-safety-auth-04"
)

func registerPasskey(t *testing.T, g *impl.SignatureCounterGuard, subject, id string, capable bool) impl.PasskeyCredential {
	t.Helper()
	cred, err := g.RegisterCredential(subject, id, capable)
	if err != nil {
		t.Fatalf("RegisterCredential(%s): %v", id, err)
	}
	return cred
}

func TestConfigDefaults(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	cfg := g.Config()
	if cfg.MaxCredentials != 1000 || cfg.MaxPerSubject != 10 {
		t.Fatalf("defaults = %+v, want 1000/10", cfg)
	}
}

func TestRegisterCredential(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	cred := registerPasskey(t, g, "alice", "cred-a", true)
	if cred.State != impl.CredentialActive {
		t.Fatalf("state = %q, want active", cred.State)
	}
	if cred.Watermark != 0 {
		t.Fatalf("watermark = %d, want 0", cred.Watermark)
	}
	if !cred.CounterCapable {
		t.Fatalf("CounterCapable = false, want true")
	}
	if cred.SubjectID != "alice" {
		t.Fatalf("subject = %q, want alice", cred.SubjectID)
	}
}

func TestRegisterValidation(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{MaxPerSubject: 1})
	if _, err := g.RegisterCredential("", "cred-a", true); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank subject = %v, want ErrInvalidCredential", err)
	}
	if _, err := g.RegisterCredential("alice", " ", true); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank credential = %v, want ErrInvalidCredential", err)
	}
	registerPasskey(t, g, "alice", "cred-a", true)
	if _, err := g.RegisterCredential("alice", "cred-a", true); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential = %v, want ErrCredentialExists", err)
	}
	if _, err := g.RegisterCredential("alice", "cred-b", true); !errors.Is(err, impl.ErrSubjectLimit) {
		t.Fatalf("second credential = %v, want ErrSubjectLimit", err)
	}
}

func TestAssertionAdvancesWatermark(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	registerPasskey(t, g, "alice", "cred-a", true)
	first, err := g.SubmitAssertion("alice", "cred-a", 5)
	if err != nil {
		t.Fatalf("first assertion: %v", err)
	}
	if first.Decision != impl.DecisionAccepted || first.Watermark != 5 {
		t.Fatalf("first assertion = %+v, want accepted with watermark 5", first)
	}
	second, err := g.SubmitAssertion("alice", "cred-a", 7)
	if err != nil {
		t.Fatalf("second assertion: %v", err)
	}
	if second.Decision != impl.DecisionAccepted || second.Watermark != 7 {
		t.Fatalf("second assertion = %+v, want accepted with watermark 7", second)
	}
	cred, ok := g.CredentialState("cred-a")
	if !ok || cred.Watermark != 7 || cred.State != impl.CredentialActive {
		t.Fatalf("stored credential = %+v ok=%v", cred, ok)
	}
}

func TestCounterEqualitySuspends(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	registerPasskey(t, g, "alice", "cred-a", true)
	if _, err := g.SubmitAssertion("alice", "cred-a", 7); err != nil {
		t.Fatalf("first assertion: %v", err)
	}
	result, err := g.SubmitAssertion("alice", "cred-a", 7)
	if !errors.Is(err, impl.ErrCounterReplay) {
		t.Fatalf("equal counter = %v, want ErrCounterReplay", err)
	}
	if result.Decision != impl.DecisionSuspended {
		t.Fatalf("decision = %q, want suspended", result.Decision)
	}
	cred, ok := g.CredentialState("cred-a")
	if !ok || cred.State != impl.CredentialSuspended {
		t.Fatalf("state = %+v ok=%v, want suspended", cred, ok)
	}
	if cred.Watermark != 7 {
		t.Fatalf("watermark moved to %d on rejection, want 7", cred.Watermark)
	}
	if cred.SuspendedReason != impl.ReasonReplay {
		t.Fatalf("reason = %q, want %q", cred.SuspendedReason, impl.ReasonReplay)
	}
}

func TestCounterRegressionSuspends(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	registerPasskey(t, g, "alice", "cred-a", true)
	if _, err := g.SubmitAssertion("alice", "cred-a", 9); err != nil {
		t.Fatalf("first assertion: %v", err)
	}
	if _, err := g.SubmitAssertion("alice", "cred-a", 4); !errors.Is(err, impl.ErrCounterRegressed) {
		t.Fatalf("regressed counter = %v, want ErrCounterRegressed", err)
	}
	cred, ok := g.CredentialState("cred-a")
	if !ok || cred.State != impl.CredentialSuspended || cred.Watermark != 9 {
		t.Fatalf("credential = %+v ok=%v, want suspended at watermark 9", cred, ok)
	}
}

func TestSuspendedRejectsAssertion(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	registerPasskey(t, g, "alice", "cred-a", true)
	if _, err := g.SubmitAssertion("alice", "cred-a", 4); err != nil {
		t.Fatalf("first assertion: %v", err)
	}
	if _, err := g.SubmitAssertion("alice", "cred-a", 4); !errors.Is(err, impl.ErrCounterReplay) {
		t.Fatalf("equal counter = %v, want ErrCounterReplay", err)
	}
	if _, err := g.SubmitAssertion("alice", "cred-a", 12); !errors.Is(err, impl.ErrCredentialSuspended) {
		t.Fatalf("assertion after suspension = %v, want ErrCredentialSuspended", err)
	}
	cred, _ := g.CredentialState("cred-a")
	if cred.Watermark != 4 {
		t.Fatalf("watermark = %d after rejected assertion, want 4", cred.Watermark)
	}
}

func TestZeroCounterWithoutCapability(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	registerPasskey(t, g, "bob", "cred-b", false)
	for i := 0; i < 2; i++ {
		result, err := g.SubmitAssertion("bob", "cred-b", 0)
		if err != nil {
			t.Fatalf("assertion %d: %v", i+1, err)
		}
		if result.Decision != impl.DecisionAccepted {
			t.Fatalf("assertion %d decision = %q, want accepted", i+1, result.Decision)
		}
	}
	cred, ok := g.CredentialState("cred-b")
	if !ok || cred.State != impl.CredentialActive {
		t.Fatalf("credential = %+v ok=%v, want active", cred, ok)
	}
}

func TestReplaceCredentialUnlocks(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	registerPasskey(t, g, "alice", "cred-a", true)
	if _, err := g.SubmitAssertion("alice", "cred-a", 3); err != nil {
		t.Fatalf("first assertion: %v", err)
	}
	if _, err := g.SubmitAssertion("alice", "cred-a", 3); !errors.Is(err, impl.ErrCounterReplay) {
		t.Fatalf("equal counter = %v, want ErrCounterReplay", err)
	}
	fresh, err := g.ReplaceCredential("cred-a", "cred-a2")
	if err != nil {
		t.Fatalf("ReplaceCredential: %v", err)
	}
	if fresh.State != impl.CredentialActive || fresh.Watermark != 0 || fresh.SubjectID != "alice" {
		t.Fatalf("fresh credential = %+v, want active at watermark 0", fresh)
	}
	old, ok := g.CredentialState("cred-a")
	if !ok || old.State != impl.CredentialReplaced || old.ReplacedBy != "cred-a2" {
		t.Fatalf("old credential = %+v ok=%v, want replaced by cred-a2", old, ok)
	}
	if _, err := g.SubmitAssertion("alice", "cred-a2", 1); err != nil {
		t.Fatalf("assertion on fresh credential: %v", err)
	}
}

func TestReplaceValidation(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	registerPasskey(t, g, "alice", "cred-a", true)
	registerPasskey(t, g, "alice", "cred-b", true)
	if _, err := g.ReplaceCredential("missing", "cred-c"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown old credential = %v, want ErrCredentialNotFound", err)
	}
	if _, err := g.ReplaceCredential("cred-a", "cred-b"); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("existing new credential = %v, want ErrCredentialExists", err)
	}
	if _, err := g.ReplaceCredential("cred-a", "cred-a"); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("same identifier = %v, want ErrInvalidCredential", err)
	}
}

func TestCredentialsBySubjectSorted(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	registerPasskey(t, g, "alice", "cred-z", true)
	registerPasskey(t, g, "alice", "cred-a", true)
	registerPasskey(t, g, "bob", "cred-b", true)
	got := g.CredentialsBySubject("alice")
	if len(got) != 2 {
		t.Fatalf("credential count = %d, want 2", len(got))
	}
	if got[0].CredentialID != "cred-a" || got[1].CredentialID != "cred-z" {
		t.Fatalf("order = %s,%s, want cred-a,cred-z", got[0].CredentialID, got[1].CredentialID)
	}
}

func TestSweepRetired(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	registerPasskey(t, g, "alice", "cred-a", true)
	if err := g.SetTick(5); err != nil {
		t.Fatalf("SetTick: %v", err)
	}
	if _, err := g.ReplaceCredential("cred-a", "cred-a2"); err != nil {
		t.Fatalf("ReplaceCredential: %v", err)
	}
	if removed := g.SweepRetired(4); removed != 0 {
		t.Fatalf("sweep before retirement = %d, want 0", removed)
	}
	if removed := g.SweepRetired(5); removed != 1 {
		t.Fatalf("sweep at retirement = %d, want 1", removed)
	}
	if _, ok := g.CredentialState("cred-a"); ok {
		t.Fatalf("retired credential still present after sweep")
	}
	if _, ok := g.CredentialState("cred-a2"); !ok {
		t.Fatalf("fresh credential removed by sweep")
	}
}

func TestSnapshotRestore(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	registerPasskey(t, g, "alice", "cred-a", true)
	registerPasskey(t, g, "bob", "cred-b", true)
	if _, err := g.SubmitAssertion("alice", "cred-a", 7); err != nil {
		t.Fatalf("assertion cred-a: %v", err)
	}
	if _, err := g.SubmitAssertion("bob", "cred-b", 2); err != nil {
		t.Fatalf("assertion cred-b: %v", err)
	}
	if _, err := g.SubmitAssertion("bob", "cred-b", 2); !errors.Is(err, impl.ErrCounterReplay) {
		t.Fatalf("equal counter = %v, want ErrCounterReplay", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	cred, ok := restored.CredentialState("cred-a")
	if !ok || cred.Watermark != 7 || cred.State != impl.CredentialActive {
		t.Fatalf("restored cred-a = %+v ok=%v", cred, ok)
	}
	suspended, ok := restored.CredentialState("cred-b")
	if !ok || suspended.State != impl.CredentialSuspended {
		t.Fatalf("restored cred-b = %+v ok=%v, want suspended", suspended, ok)
	}
	if _, err := restored.SubmitAssertion("bob", "cred-b", 5); !errors.Is(err, impl.ErrCredentialSuspended) {
		t.Fatalf("restored suspended assertion = %v, want ErrCredentialSuspended", err)
	}
	if result, err := restored.SubmitAssertion("alice", "cred-a", 8); err != nil || result.Decision != impl.DecisionAccepted {
		t.Fatalf("restored accepted assertion = (%+v, %v)", result, err)
	}
}

func TestRestoreBadSnapshot(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	registerPasskey(t, g, "alice", "cred-a", true)
	if err := g.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore = %v, want ErrBadSnapshot", err)
	}
	if _, ok := g.CredentialState("cred-a"); !ok {
		t.Fatalf("state changed after rejected restore")
	}
}

func TestConcurrentAssertionsSingleAdvance(t *testing.T) {
	g := impl.NewSignatureCounterGuard(impl.CounterConfig{})
	registerPasskey(t, g, "alice", "cred-a", true)
	const workers = 8
	var accepted int32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if result, err := g.SubmitAssertion("alice", "cred-a", 9); err == nil && result.Decision == impl.DecisionAccepted {
				atomic.AddInt32(&accepted, 1)
			}
		}()
	}
	wg.Wait()
	if got := atomic.LoadInt32(&accepted); got != 1 {
		t.Fatalf("accepted assertions = %d, want exactly 1", got)
	}
	cred, ok := g.CredentialState("cred-a")
	if !ok || cred.Watermark != 9 {
		t.Fatalf("watermark = %+v ok=%v, want 9", cred, ok)
	}
	if cred.State != impl.CredentialSuspended {
		t.Fatalf("state = %q, want suspended after replay of equal counter", cred.State)
	}
}
