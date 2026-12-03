package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-25"
)

func beaconConfig() impl.BeaconConfig {
	return impl.BeaconConfig{MaxBeacons: 6, MaxPollersPerBeacon: 4}
}

func mustOpenBeacon(t *testing.T, w *impl.SessionStateBeacon, sessionID, callerID, origin, salt string) impl.BeaconRecord {
	t.Helper()
	rec, err := w.OpenBeacon(sessionID, callerID, origin, salt)
	if err != nil {
		t.Fatalf("OpenBeacon(%q) failed: %v", sessionID, err)
	}
	return rec
}

func mustAdvance(t *testing.T, w *impl.SessionStateBeacon, sessionID, changeID string) impl.BeaconRecord {
	t.Helper()
	rec, err := w.Advance(sessionID, changeID)
	if err != nil {
		t.Fatalf("Advance(%q, %q) failed: %v", sessionID, changeID, err)
	}
	return rec
}

func mustDerive(t *testing.T, w *impl.SessionStateBeacon, sessionID, callerID, origin string) impl.BeaconValue {
	t.Helper()
	value, err := w.Derive(sessionID, callerID, origin)
	if err != nil {
		t.Fatalf("Derive(%q) failed: %v", sessionID, err)
	}
	return value
}

func TestOpenBeaconValidation(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	if _, err := w.OpenBeacon("  ", "caller", "origin", "salt"); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank session error = %v, want ErrInvalidSession", err)
	}
	if _, err := w.OpenBeacon("s-1", "  ", "origin", "salt"); !errors.Is(err, impl.ErrInvalidCaller) {
		t.Fatalf("blank caller error = %v, want ErrInvalidCaller", err)
	}
	if _, err := w.OpenBeacon("s-1", "caller", "  ", "salt"); !errors.Is(err, impl.ErrInvalidOrigin) {
		t.Fatalf("blank origin error = %v, want ErrInvalidOrigin", err)
	}
	if _, err := w.OpenBeacon("s-1", "caller", "origin", "  "); !errors.Is(err, impl.ErrInvalidSalt) {
		t.Fatalf("blank salt error = %v, want ErrInvalidSalt", err)
	}
	rec := mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	if rec.Generation != 1 || rec.State != impl.BeaconDerived || rec.Pollers != 0 {
		t.Fatalf("new beacon = %+v, want derived generation 1", rec)
	}
	if _, err := w.OpenBeacon("s-1", "caller-1", "origin-1", "salt-2"); !errors.Is(err, impl.ErrBeaconExists) {
		t.Fatalf("duplicate beacon error = %v, want ErrBeaconExists", err)
	}

	limited := impl.NewSessionStateBeacon(impl.BeaconConfig{MaxBeacons: 1, MaxPollersPerBeacon: 2})
	mustOpenBeacon(t, limited, "only", "caller", "origin", "salt")
	if _, err := limited.OpenBeacon("second", "caller", "origin", "salt"); !errors.Is(err, impl.ErrBeaconLimit) {
		t.Fatalf("beacon over limit error = %v, want ErrBeaconLimit", err)
	}
}

func TestDeriveDeterministicAndFormat(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	first := mustDerive(t, w, "s-1", "caller-1", "origin-1")
	second := mustDerive(t, w, "s-1", "caller-1", "origin-1")
	if first.Digest != second.Digest || first.Generation != 1 || second.Generation != 1 {
		t.Fatalf("repeated derive = %+v then %+v, want identical generation 1", first, second)
	}
	if len(first.Digest) != 64 {
		t.Fatalf("digest length = %d, want 64", len(first.Digest))
	}
	for _, ch := range first.Digest {
		if !strings.ContainsRune("0123456789abcdef", ch) {
			t.Fatalf("digest %q contains non-lowercase-hex rune %q", first.Digest, ch)
		}
	}
	if strings.Contains(first.Digest, "salt-alpha-1") {
		t.Fatalf("digest contains salt in clear: %q", first.Digest)
	}
	mustOpenBeacon(t, w, "s-2", "caller-1", "origin-1", "salt-alpha-1")
	other := mustDerive(t, w, "s-2", "caller-1", "origin-1")
	if other.Digest == first.Digest {
		t.Fatalf("different sessions produced the same digest")
	}
}

func TestDeriveCallerAndOriginMismatch(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	if _, err := w.Derive("s-1", "caller-2", "origin-1"); !errors.Is(err, impl.ErrCallerMismatch) {
		t.Fatalf("cross-caller derive error = %v, want ErrCallerMismatch", err)
	}
	if _, err := w.Derive("s-1", "caller-1", "origin-2"); !errors.Is(err, impl.ErrOriginMismatch) {
		t.Fatalf("cross-origin derive error = %v, want ErrOriginMismatch", err)
	}
	if _, err := w.Derive("s-missing", "caller-1", "origin-1"); !errors.Is(err, impl.ErrBeaconNotFound) {
		t.Fatalf("unknown derive error = %v, want ErrBeaconNotFound", err)
	}
}

func TestAdvanceIncrementsGeneration(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	rec := mustAdvance(t, w, "s-1", "login-1")
	if rec.Generation != 2 || rec.State != impl.BeaconRotated || rec.LastChange != "login-1" {
		t.Fatalf("advanced beacon = %+v, want rotated generation 2", rec)
	}
	if gen, ok := w.GenerationOf("s-1"); !ok || gen != 2 {
		t.Fatalf("GenerationOf = %d, %v; want 2, true", gen, ok)
	}
	if stored, ok := w.BeaconOf("s-1"); !ok || stored.Generation != 2 || stored.State != impl.BeaconRotated {
		t.Fatalf("BeaconOf = %+v, %v; want rotated generation 2", stored, ok)
	}
}

func TestAdvanceIdempotentForSameChange(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	mustAdvance(t, w, "s-1", "login-1")
	again := mustAdvance(t, w, "s-1", "login-1")
	if again.Generation != 2 {
		t.Fatalf("repeated change generation = %d, want 2", again.Generation)
	}
	next := mustAdvance(t, w, "s-1", "login-2")
	if next.Generation != 3 || next.State != impl.BeaconRotated {
		t.Fatalf("new change = %+v, want rotated generation 3", next)
	}
}

func TestAdvanceAndRevokeErrors(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	if _, err := w.Advance("s-missing", "change-1"); !errors.Is(err, impl.ErrBeaconNotFound) {
		t.Fatalf("advance unknown error = %v, want ErrBeaconNotFound", err)
	}
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	if _, err := w.Advance("s-1", "  "); !errors.Is(err, impl.ErrInvalidChange) {
		t.Fatalf("blank change error = %v, want ErrInvalidChange", err)
	}
	if _, err := w.RevokeBeacon("s-missing"); !errors.Is(err, impl.ErrBeaconNotFound) {
		t.Fatalf("revoke unknown error = %v, want ErrBeaconNotFound", err)
	}
	if _, err := w.Poll("s-missing", "poller-1", "origin-1", 1); !errors.Is(err, impl.ErrBeaconNotFound) {
		t.Fatalf("poll unknown error = %v, want ErrBeaconNotFound", err)
	}
}

func TestRevokeInvalidatesAndBumpsOnce(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	first, err := w.RevokeBeacon("s-1")
	if err != nil {
		t.Fatalf("first RevokeBeacon failed: %v", err)
	}
	if first.State != impl.BeaconInvalidated || first.Generation != 2 {
		t.Fatalf("first revoke = %+v, want invalidated generation 2", first)
	}
	second, err := w.RevokeBeacon("s-1")
	if err != nil {
		t.Fatalf("second RevokeBeacon failed: %v", err)
	}
	if second.Generation != first.Generation || second.State != impl.BeaconInvalidated {
		t.Fatalf("second revoke = %+v, want unchanged generation %d", second, first.Generation)
	}
	if stored, ok := w.BeaconOf("s-1"); !ok || stored.State != impl.BeaconInvalidated {
		t.Fatalf("BeaconOf after revoke = %+v, %v; want invalidated", stored, ok)
	}
}

func TestDeriveRejectsInvalidBeacon(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	if _, err := w.RevokeBeacon("s-1"); err != nil {
		t.Fatalf("RevokeBeacon failed: %v", err)
	}
	if _, err := w.Derive("s-1", "caller-1", "origin-1"); !errors.Is(err, impl.ErrBeaconInvalid) {
		t.Fatalf("derive invalid error = %v, want ErrBeaconInvalid", err)
	}
	if _, err := w.Advance("s-1", "login-2"); !errors.Is(err, impl.ErrBeaconInvalid) {
		t.Fatalf("advance invalid error = %v, want ErrBeaconInvalid", err)
	}
}

func TestPollUnchangedThenChanged(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	first, err := w.Poll("s-1", "poller-1", "origin-1", 1)
	if err != nil {
		t.Fatalf("first Poll failed: %v", err)
	}
	if first.Status != impl.PollUnchanged || first.Generation != 1 {
		t.Fatalf("first poll = %+v, want unchanged generation 1", first)
	}
	mustAdvance(t, w, "s-1", "login-1")
	second, err := w.Poll("s-1", "poller-1", "origin-1", 1)
	if err != nil {
		t.Fatalf("second Poll failed: %v", err)
	}
	if second.Status != impl.PollChanged || second.Generation != 2 {
		t.Fatalf("second poll = %+v, want changed generation 2", second)
	}
	third, err := w.Poll("s-1", "poller-1", "origin-1", 2)
	if err != nil {
		t.Fatalf("third Poll failed: %v", err)
	}
	if third.Status != impl.PollUnchanged || third.Generation != 2 {
		t.Fatalf("third poll = %+v, want unchanged generation 2", third)
	}
	if gen, _ := w.GenerationOf("s-1"); gen != 2 {
		t.Fatalf("generation after polls = %d, want 2", gen)
	}
}

func TestPollInvalidStatus(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	if _, err := w.RevokeBeacon("s-1"); err != nil {
		t.Fatalf("RevokeBeacon failed: %v", err)
	}
	result, err := w.Poll("s-1", "poller-1", "origin-1", 2)
	if err != nil {
		t.Fatalf("Poll invalid failed: %v", err)
	}
	if result.Status != impl.PollInvalid || result.Generation != 2 {
		t.Fatalf("invalid poll = %+v, want invalid generation 2", result)
	}
}

func TestPollerLimit(t *testing.T) {
	w := impl.NewSessionStateBeacon(impl.BeaconConfig{MaxBeacons: 3, MaxPollersPerBeacon: 2})
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	if _, err := w.Poll("s-1", "poller-1", "origin-1", 1); err != nil {
		t.Fatalf("poller-1 failed: %v", err)
	}
	if _, err := w.Poll("s-1", "poller-2", "origin-1", 1); err != nil {
		t.Fatalf("poller-2 failed: %v", err)
	}
	if _, err := w.Poll("s-1", "poller-3", "origin-1", 1); !errors.Is(err, impl.ErrPollerLimit) {
		t.Fatalf("poller over limit error = %v, want ErrPollerLimit", err)
	}
	if _, err := w.Poll("s-1", "poller-1", "origin-1", 1); err != nil {
		t.Fatalf("registered poller failed: %v", err)
	}
	if _, err := w.Poll("s-1", "  ", "origin-1", 1); !errors.Is(err, impl.ErrInvalidPoller) {
		t.Fatalf("blank poller error = %v, want ErrInvalidPoller", err)
	}
	if rec, ok := w.BeaconOf("s-1"); !ok || rec.Pollers != 2 {
		t.Fatalf("poller count = %+v, %v; want 2", rec, ok)
	}
}

func TestSweepInvalidSortedAndReopen(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	mustOpenBeacon(t, w, "s-c", "caller", "origin", "salt-c")
	mustOpenBeacon(t, w, "s-a", "caller", "origin", "salt-a")
	mustOpenBeacon(t, w, "s-b", "caller", "origin", "salt-b")
	if _, err := w.RevokeBeacon("s-a"); err != nil {
		t.Fatalf("revoke s-a failed: %v", err)
	}
	if _, err := w.RevokeBeacon("s-b"); err != nil {
		t.Fatalf("revoke s-b failed: %v", err)
	}
	removed := w.SweepInvalid()
	if len(removed) != 2 || removed[0] != "s-a" || removed[1] != "s-b" {
		t.Fatalf("sweep result = %v, want [s-a s-b]", removed)
	}
	if _, ok := w.BeaconOf("s-a"); ok {
		t.Fatalf("swept beacon still present")
	}
	if _, ok := w.BeaconOf("s-c"); !ok {
		t.Fatalf("live beacon removed by sweep")
	}
	if again := w.SweepInvalid(); len(again) != 0 {
		t.Fatalf("second sweep = %v, want empty", again)
	}
	reopened := mustOpenBeacon(t, w, "s-a", "caller", "origin", "salt-a-new")
	if reopened.Generation != 1 || reopened.State != impl.BeaconDerived {
		t.Fatalf("reopened beacon = %+v, want derived generation 1", reopened)
	}
	if gen, ok := w.GenerationOf("s-a"); !ok || gen != 1 {
		t.Fatalf("reopened generation = %d, %v; want 1", gen, ok)
	}
}

func TestSnapshotRestoreKeepsBeacons(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	mustOpenBeacon(t, w, "s-2", "caller-2", "origin-2", "salt-beta-2")
	mustAdvance(t, w, "s-1", "login-1")
	if _, err := w.Poll("s-1", "poller-1", "origin-1", 1); err != nil {
		t.Fatalf("Poll failed: %v", err)
	}
	if _, err := w.RevokeBeacon("s-2"); err != nil {
		t.Fatalf("RevokeBeacon failed: %v", err)
	}
	before := mustDerive(t, w, "s-1", "caller-1", "origin-1")
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSessionStateBeacon(beaconConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := mustDerive(t, restored, "s-1", "caller-1", "origin-1")
	if after.Digest != before.Digest || after.Generation != before.Generation {
		t.Fatalf("restored derive = %+v, want %+v", after, before)
	}
	result, err := restored.Poll("s-1", "poller-1", "origin-1", 2)
	if err != nil {
		t.Fatalf("restored Poll failed: %v", err)
	}
	if result.Status != impl.PollUnchanged || result.Generation != 2 {
		t.Fatalf("restored poll = %+v, want unchanged generation 2", result)
	}
	if rec, ok := restored.BeaconOf("s-2"); !ok || rec.State != impl.BeaconInvalidated {
		t.Fatalf("restored invalid beacon = %+v, %v; want invalidated", rec, ok)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if gen, ok := restored.GenerationOf("s-1"); !ok || gen != 2 {
		t.Fatalf("generation after bad restore = %d, %v; want 2", gen, ok)
	}
}

func TestPollDoesNotRotateOrChangeDigest(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	before := mustDerive(t, w, "s-1", "caller-1", "origin-1")
	for i := 0; i < 5; i++ {
		if _, err := w.Poll("s-1", "poller-1", "origin-1", 1); err != nil {
			t.Fatalf("Poll attempt %d failed: %v", i, err)
		}
	}
	if _, err := w.Poll("s-1", "poller-2", "origin-1", 1); err != nil {
		t.Fatalf("second poller failed: %v", err)
	}
	after := mustDerive(t, w, "s-1", "caller-1", "origin-1")
	if after.Digest != before.Digest || after.Generation != before.Generation {
		t.Fatalf("derive after polls = %+v, want unchanged %+v", after, before)
	}
	if gen, ok := w.GenerationOf("s-1"); !ok || gen != 1 {
		t.Fatalf("generation after polls = %d, %v; want 1", gen, ok)
	}
	if rec, ok := w.BeaconOf("s-1"); !ok || rec.Pollers != 2 || rec.State != impl.BeaconDerived {
		t.Fatalf("beacon after polls = %+v, %v; want derived with 2 pollers", rec, ok)
	}
}

func TestConcurrentAdvanceSameChange(t *testing.T) {
	w := impl.NewSessionStateBeacon(beaconConfig())
	mustOpenBeacon(t, w, "s-1", "caller-1", "origin-1", "salt-alpha-1")
	const workers = 24
	var wg sync.WaitGroup
	results := make(chan impl.BeaconRecord, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec, err := w.Advance("s-1", "login-1")
			results <- rec
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent advance failed: %v", err)
		}
	}
	for rec := range results {
		if rec.Generation != 2 {
			t.Fatalf("concurrent generation = %d, want 2", rec.Generation)
		}
	}
	if gen, ok := w.GenerationOf("s-1"); !ok || gen != 2 {
		t.Fatalf("final generation = %d, %v; want 2", gen, ok)
	}
	first := mustDerive(t, w, "s-1", "caller-1", "origin-1")
	second := mustDerive(t, w, "s-1", "caller-1", "origin-1")
	if first.Digest != second.Digest || first.Generation != 2 {
		t.Fatalf("derived values after concurrency = %+v / %+v, want stable generation 2", first, second)
	}
}
