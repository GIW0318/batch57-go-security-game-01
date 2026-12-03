package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-24"
)

func switcherConfig() impl.SwitcherConfig {
	return impl.SwitcherConfig{
		MaxContextsPerContainer:   4,
		MaxSessionsPerContext:     3,
		MaxCacheEntriesPerContext: 3,
	}
}

func mustOpenContext(t *testing.T, w *impl.AccountSwitcher, containerID, accountID string) impl.ContextRecord {
	t.Helper()
	rec, err := w.OpenContext(containerID, accountID)
	if err != nil {
		t.Fatalf("OpenContext(%q, %q) failed: %v", containerID, accountID, err)
	}
	return rec
}

func mustContext(t *testing.T, w *impl.AccountSwitcher, containerID, contextID string) impl.ContextRecord {
	t.Helper()
	rec, ok := w.ContextOf(containerID, contextID)
	if !ok {
		t.Fatalf("ContextOf(%q, %q) not found", containerID, contextID)
	}
	return rec
}

func TestOpenContextValidation(t *testing.T) {
	w := impl.NewAccountSwitcher(switcherConfig())
	if _, err := w.OpenContext("  ", "acct-1"); !errors.Is(err, impl.ErrInvalidContainer) {
		t.Fatalf("blank container error = %v, want ErrInvalidContainer", err)
	}
	if _, err := w.OpenContext("browser", "  "); !errors.Is(err, impl.ErrInvalidAccount) {
		t.Fatalf("blank account error = %v, want ErrInvalidAccount", err)
	}
	rec := mustOpenContext(t, w, "browser", "acct-1")
	if rec.State != impl.ContextCurrent || rec.AccountID != "acct-1" || rec.ContainerID != "browser" {
		t.Fatalf("first context = %+v, want current acct-1 in browser", rec)
	}
	current, ok := w.CurrentContext("browser")
	if !ok || current.ContextID != rec.ContextID {
		t.Fatalf("CurrentContext = %+v, %v; want %s", current, ok, rec.ContextID)
	}
}

func TestOpenSameAccountReusesContext(t *testing.T) {
	w := impl.NewAccountSwitcher(switcherConfig())
	first := mustOpenContext(t, w, "browser", "acct-1")
	second := mustOpenContext(t, w, "browser", "acct-1")
	if first.ContextID != second.ContextID {
		t.Fatalf("reopen got context %q, want reuse of %q", second.ContextID, first.ContextID)
	}
	contexts := w.Contexts("browser")
	if len(contexts) != 1 {
		t.Fatalf("contexts = %+v, want 1", contexts)
	}
	if contexts[0].AccountID != "acct-1" || contexts[0].State != impl.ContextCurrent {
		t.Fatalf("reused context = %+v, want current acct-1", contexts[0])
	}
}

func TestSecondContextIsBackgroundAndSwitch(t *testing.T) {
	w := impl.NewAccountSwitcher(switcherConfig())
	first := mustOpenContext(t, w, "browser", "acct-1")
	second := mustOpenContext(t, w, "browser", "acct-2")
	if first.State != impl.ContextCurrent || second.State != impl.ContextBackground {
		t.Fatalf("states = %q/%q, want current/background", first.State, second.State)
	}
	switched, err := w.SwitchCurrent("browser", second.ContextID)
	if err != nil {
		t.Fatalf("SwitchCurrent failed: %v", err)
	}
	if switched.State != impl.ContextCurrent {
		t.Fatalf("switched context = %+v, want current", switched)
	}
	if rec := mustContext(t, w, "browser", first.ContextID); rec.State != impl.ContextBackground {
		t.Fatalf("previous context = %+v, want background", rec)
	}
	if _, err := w.SwitchCurrent("browser", first.ContextID); err != nil {
		t.Fatalf("switch back failed: %v", err)
	}
	if rec := mustContext(t, w, "browser", second.ContextID); rec.State != impl.ContextBackground {
		t.Fatalf("second context after switch back = %+v, want background", rec)
	}
	if _, err := w.SwitchCurrent("browser", "ctx-missing"); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("unknown context error = %v, want ErrContextNotFound", err)
	}
	if _, err := w.SwitchCurrent("other", first.ContextID); !errors.Is(err, impl.ErrContainerNotFound) {
		t.Fatalf("unknown container error = %v, want ErrContainerNotFound", err)
	}
}

func TestContextLimitRejectsWithoutEviction(t *testing.T) {
	w := impl.NewAccountSwitcher(impl.SwitcherConfig{
		MaxContextsPerContainer:   2,
		MaxSessionsPerContext:     2,
		MaxCacheEntriesPerContext: 2,
	})
	first := mustOpenContext(t, w, "browser", "acct-1")
	mustOpenContext(t, w, "browser", "acct-2")
	if _, err := w.OpenContext("browser", "acct-3"); !errors.Is(err, impl.ErrContextLimit) {
		t.Fatalf("context over limit error = %v, want ErrContextLimit", err)
	}
	if contexts := w.Contexts("browser"); len(contexts) != 2 {
		t.Fatalf("contexts = %+v, want 2", contexts)
	}
	current, ok := w.CurrentContext("browser")
	if !ok || current.ContextID != first.ContextID {
		t.Fatalf("current after rejected open = %+v, %v; want %s", current, ok, first.ContextID)
	}
}

func TestIssueSessionPerContextAndLimits(t *testing.T) {
	w := impl.NewAccountSwitcher(impl.SwitcherConfig{
		MaxContextsPerContainer:   3,
		MaxSessionsPerContext:     2,
		MaxCacheEntriesPerContext: 2,
	})
	first := mustOpenContext(t, w, "browser", "acct-1")
	second := mustOpenContext(t, w, "browser", "acct-2")
	if _, err := w.IssueSession("browser", first.ContextID, "s-2"); err != nil {
		t.Fatalf("IssueSession(s-2) failed: %v", err)
	}
	if _, err := w.IssueSession("browser", first.ContextID, "s-1"); err != nil {
		t.Fatalf("IssueSession(s-1) failed: %v", err)
	}
	if got := w.Sessions("browser", first.ContextID); !reflect.DeepEqual(got, []string{"s-1", "s-2"}) {
		t.Fatalf("sessions = %v, want sorted s-1 s-2", got)
	}
	if got := w.Sessions("browser", second.ContextID); len(got) != 0 {
		t.Fatalf("sessions of other context = %v, want none", got)
	}
	if _, err := w.IssueSession("browser", first.ContextID, "s-1"); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
	if _, err := w.IssueSession("browser", first.ContextID, "s-3"); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("session over limit error = %v, want ErrSessionLimit", err)
	}
	if _, err := w.IssueSession("browser", first.ContextID, " "); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank session error = %v, want ErrInvalidSession", err)
	}
}

func TestSwitchRejectsClosedContext(t *testing.T) {
	w := impl.NewAccountSwitcher(switcherConfig())
	first := mustOpenContext(t, w, "browser", "acct-1")
	second := mustOpenContext(t, w, "browser", "acct-2")
	if _, err := w.CloseContext("browser", second.ContextID); err != nil {
		t.Fatalf("CloseContext failed: %v", err)
	}
	if _, err := w.SwitchCurrent("browser", second.ContextID); !errors.Is(err, impl.ErrContextClosed) {
		t.Fatalf("switch to closed error = %v, want ErrContextClosed", err)
	}
	if _, err := w.CloseContext("browser", second.ContextID); !errors.Is(err, impl.ErrContextClosed) {
		t.Fatalf("double close error = %v, want ErrContextClosed", err)
	}
	current, ok := w.CurrentContext("browser")
	if !ok || current.ContextID != first.ContextID {
		t.Fatalf("current after close = %+v, %v; want %s", current, ok, first.ContextID)
	}
}

func TestCloseContextOnlyAffectsOne(t *testing.T) {
	w := impl.NewAccountSwitcher(switcherConfig())
	first := mustOpenContext(t, w, "browser", "acct-1")
	second := mustOpenContext(t, w, "browser", "acct-2")
	w.IssueSession("browser", first.ContextID, "s-1")
	w.IssueSession("browser", second.ContextID, "s-2")
	if _, err := w.CloseContext("browser", second.ContextID); err != nil {
		t.Fatalf("CloseContext(second) failed: %v", err)
	}
	if got := w.Sessions("browser", first.ContextID); !reflect.DeepEqual(got, []string{"s-1"}) {
		t.Fatalf("first sessions after sibling close = %v, want [s-1]", got)
	}
	if got := w.Sessions("browser", second.ContextID); len(got) != 0 {
		t.Fatalf("closed sessions = %v, want none", got)
	}
	if rec := mustContext(t, w, "browser", second.ContextID); rec.State != impl.ContextClosed || rec.SessionCount != 0 {
		t.Fatalf("closed context = %+v, want closed with no sessions", rec)
	}
	if current, ok := w.CurrentContext("browser"); !ok || current.ContextID != first.ContextID {
		t.Fatalf("current = %+v, %v; want %s", current, ok, first.ContextID)
	}
	if _, err := w.OpenRequest("browser", first.ContextID); err != nil {
		t.Fatalf("request on surviving context failed: %v", err)
	}
}

func TestCloseAllCountsAndIsIdempotent(t *testing.T) {
	w := impl.NewAccountSwitcher(switcherConfig())
	mustOpenContext(t, w, "browser", "acct-1")
	mustOpenContext(t, w, "browser", "acct-2")
	mustOpenContext(t, w, "browser", "acct-3")
	if closed, err := w.CloseAll("browser"); err != nil || closed != 3 {
		t.Fatalf("CloseAll = %d, %v; want 3, nil", closed, err)
	}
	if _, ok := w.CurrentContext("browser"); ok {
		t.Fatalf("CurrentContext after CloseAll still present")
	}
	for _, rec := range w.Contexts("browser") {
		if rec.State != impl.ContextClosed {
			t.Fatalf("context after CloseAll = %+v, want closed", rec)
		}
	}
	if closed, err := w.CloseAll("browser"); err != nil || closed != 0 {
		t.Fatalf("second CloseAll = %d, %v; want 0, nil", closed, err)
	}
	if _, err := w.CloseAll("other"); !errors.Is(err, impl.ErrContainerNotFound) {
		t.Fatalf("unknown container CloseAll error = %v, want ErrContainerNotFound", err)
	}
}

func TestCacheNamespaceIsolation(t *testing.T) {
	w := impl.NewAccountSwitcher(switcherConfig())
	first := mustOpenContext(t, w, "browser", "acct-1")
	second := mustOpenContext(t, w, "browser", "acct-2")
	if _, err := w.PutCache("browser", first.ContextID, "profile-key", "value-a"); err != nil {
		t.Fatalf("PutCache(first) failed: %v", err)
	}
	if _, err := w.PutCache("browser", second.ContextID, "profile-key", "value-b"); err != nil {
		t.Fatalf("PutCache(second) failed: %v", err)
	}
	entry, err := w.ReadCache("browser", first.ContextID, "profile-key")
	if err != nil {
		t.Fatalf("ReadCache(first) failed: %v", err)
	}
	if entry.Value != "value-a" || entry.ContextID != first.ContextID {
		t.Fatalf("first cache entry = %+v, want value-a in %s", entry, first.ContextID)
	}
	entry, err = w.ReadCache("browser", second.ContextID, "profile-key")
	if err != nil {
		t.Fatalf("ReadCache(second) failed: %v", err)
	}
	if entry.Value != "value-b" || entry.ContextID != second.ContextID {
		t.Fatalf("second cache entry = %+v, want value-b in %s", entry, second.ContextID)
	}
	if _, err := w.ReadCache("browser", second.ContextID, "missing"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("missing key error = %v, want ErrKeyNotFound", err)
	}
}

func TestCacheEntryLimitPerContext(t *testing.T) {
	w := impl.NewAccountSwitcher(impl.SwitcherConfig{
		MaxContextsPerContainer:   2,
		MaxSessionsPerContext:     2,
		MaxCacheEntriesPerContext: 2,
	})
	first := mustOpenContext(t, w, "browser", "acct-1")
	if _, err := w.PutCache("browser", first.ContextID, "k-1", "v-1"); err != nil {
		t.Fatalf("PutCache(k-1) failed: %v", err)
	}
	if _, err := w.PutCache("browser", first.ContextID, "k-2", "v-2"); err != nil {
		t.Fatalf("PutCache(k-2) failed: %v", err)
	}
	if _, err := w.PutCache("browser", first.ContextID, "k-3", "v-3"); !errors.Is(err, impl.ErrCacheLimit) {
		t.Fatalf("cache over limit error = %v, want ErrCacheLimit", err)
	}
	if _, err := w.PutCache("browser", first.ContextID, "k-1", "v-1b"); err != nil {
		t.Fatalf("overwrite existing key failed: %v", err)
	}
	rec := mustContext(t, w, "browser", first.ContextID)
	if rec.CacheEntries != 2 {
		t.Fatalf("cache entries = %d, want 2", rec.CacheEntries)
	}
	entry, err := w.ReadCache("browser", first.ContextID, "k-1")
	if err != nil || entry.Value != "v-1b" {
		t.Fatalf("overwritten entry = %+v, %v; want v-1b", entry, err)
	}
}

func TestOpenRequestSequencesPerContext(t *testing.T) {
	w := impl.NewAccountSwitcher(switcherConfig())
	first := mustOpenContext(t, w, "browser", "acct-1")
	second := mustOpenContext(t, w, "browser", "acct-2")
	one, err := w.OpenRequest("browser", first.ContextID)
	if err != nil {
		t.Fatalf("first request failed: %v", err)
	}
	two, err := w.OpenRequest("browser", first.ContextID)
	if err != nil {
		t.Fatalf("second request failed: %v", err)
	}
	other, err := w.OpenRequest("browser", second.ContextID)
	if err != nil {
		t.Fatalf("other request failed: %v", err)
	}
	if one.Seq != 1 || two.Seq != 2 || other.Seq != 1 {
		t.Fatalf("sequences = %d,%d,%d; want 1,2,1", one.Seq, two.Seq, other.Seq)
	}
	if other.ContextID != second.ContextID || other.AccountID != "acct-2" {
		t.Fatalf("other ticket = %+v, want context %s acct-2", other, second.ContextID)
	}
	if _, err := w.SwitchCurrent("browser", second.ContextID); err != nil {
		t.Fatalf("switch failed: %v", err)
	}
	three, err := w.OpenRequest("browser", first.ContextID)
	if err != nil {
		t.Fatalf("request after switch failed: %v", err)
	}
	if three.Seq != 3 || three.ContextID != first.ContextID || three.AccountID != "acct-1" {
		t.Fatalf("ticket after switch = %+v, want seq 3 for first context", three)
	}
}

func TestClosedContextRejectsRequestsAndSessions(t *testing.T) {
	w := impl.NewAccountSwitcher(switcherConfig())
	rec := mustOpenContext(t, w, "browser", "acct-1")
	if _, err := w.CloseContext("browser", rec.ContextID); err != nil {
		t.Fatalf("CloseContext failed: %v", err)
	}
	if _, err := w.OpenRequest("browser", rec.ContextID); !errors.Is(err, impl.ErrContextClosed) {
		t.Fatalf("request on closed context error = %v, want ErrContextClosed", err)
	}
	if _, err := w.PutCache("browser", rec.ContextID, "k", "v"); !errors.Is(err, impl.ErrContextClosed) {
		t.Fatalf("cache write on closed context error = %v, want ErrContextClosed", err)
	}
	if _, err := w.IssueSession("browser", rec.ContextID, "s-1"); !errors.Is(err, impl.ErrContextClosed) {
		t.Fatalf("session on closed context error = %v, want ErrContextClosed", err)
	}
}

func TestConcurrentSwitchKeepsSingleCurrent(t *testing.T) {
	w := impl.NewAccountSwitcher(switcherConfig())
	first := mustOpenContext(t, w, "browser", "acct-1")
	second := mustOpenContext(t, w, "browser", "acct-2")
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			target := first.ContextID
			if n%2 == 1 {
				target = second.ContextID
			}
			_, err := w.SwitchCurrent("browser", target)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent switch failed: %v", err)
		}
	}
	currentCount := 0
	for _, rec := range w.Contexts("browser") {
		if rec.State == impl.ContextCurrent {
			currentCount++
		}
	}
	if currentCount != 1 {
		t.Fatalf("current contexts = %d, want exactly 1", currentCount)
	}
	current, ok := w.CurrentContext("browser")
	if !ok || (current.ContextID != first.ContextID && current.ContextID != second.ContextID) {
		t.Fatalf("current = %+v, %v; want one of the two contexts", current, ok)
	}
}

func TestSnapshotRestoreKeepsContexts(t *testing.T) {
	w := impl.NewAccountSwitcher(switcherConfig())
	first := mustOpenContext(t, w, "browser", "acct-1")
	second := mustOpenContext(t, w, "browser", "acct-2")
	w.IssueSession("browser", first.ContextID, "s-2")
	w.IssueSession("browser", first.ContextID, "s-1")
	w.PutCache("browser", first.ContextID, "k-a", "value-a")
	w.PutCache("browser", second.ContextID, "k-b", "value-b")
	if _, err := w.OpenRequest("browser", first.ContextID); err != nil {
		t.Fatalf("OpenRequest failed: %v", err)
	}
	if _, err := w.SwitchCurrent("browser", second.ContextID); err != nil {
		t.Fatalf("SwitchCurrent failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewAccountSwitcher(switcherConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	current, ok := restored.CurrentContext("browser")
	if !ok || current.ContextID != second.ContextID {
		t.Fatalf("restored current = %+v, %v; want %s", current, ok, second.ContextID)
	}
	if got := restored.Sessions("browser", first.ContextID); !reflect.DeepEqual(got, []string{"s-1", "s-2"}) {
		t.Fatalf("restored sessions = %v, want [s-1 s-2]", got)
	}
	entry, err := restored.ReadCache("browser", second.ContextID, "k-b")
	if err != nil || entry.Value != "value-b" {
		t.Fatalf("restored cache = %+v, %v; want value-b", entry, err)
	}
	if rec := mustContext(t, restored, "browser", first.ContextID); rec.LastSeq != 1 {
		t.Fatalf("restored last seq = %d, want 1", rec.LastSeq)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if current, ok := restored.CurrentContext("browser"); !ok || current.ContextID != second.ContextID {
		t.Fatalf("state after bad restore = %+v, %v; want unchanged %s", current, ok, second.ContextID)
	}
	if got := restored.Sessions("browser", first.ContextID); len(got) != 2 {
		t.Fatalf("sessions after bad restore = %v, want unchanged", got)
	}
}

func TestReopenAfterCloseCreatesNewContext(t *testing.T) {
	w := impl.NewAccountSwitcher(switcherConfig())
	first := mustOpenContext(t, w, "browser", "acct-1")
	if _, err := w.CloseContext("browser", first.ContextID); err != nil {
		t.Fatalf("CloseContext failed: %v", err)
	}
	reopened := mustOpenContext(t, w, "browser", "acct-1")
	if reopened.ContextID == first.ContextID {
		t.Fatalf("reopened context id = %q, want a new context", reopened.ContextID)
	}
	if reopened.State != impl.ContextCurrent || reopened.SessionCount != 0 {
		t.Fatalf("reopened context = %+v, want current with no sessions", reopened)
	}
	if contexts := w.Contexts("browser"); len(contexts) != 2 {
		t.Fatalf("contexts after reopen = %+v, want closed plus new", contexts)
	}
	for _, rec := range w.Contexts("browser") {
		if rec.ContextID == first.ContextID && rec.State != impl.ContextClosed {
			t.Fatalf("old context = %+v, want still closed", rec)
		}
	}
}
