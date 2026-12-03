package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-02"
)

func baseMeta() impl.FileMeta {
	return impl.FileMeta{Device: 2049, Inode: 1001, Owner: "svc-reader", Mode: 0o600, Size: 128}
}

func newPin(maxPaths int) *impl.CredentialOpenPin {
	return impl.NewCredentialOpenPin(impl.PinConfig{MaxPaths: maxPaths, QuarantineTicks: 3})
}

func mustRegister(t *testing.T, p *impl.CredentialOpenPin, path string, meta impl.FileMeta) {
	t.Helper()
	if err := p.Register(path, meta); err != nil {
		t.Fatalf("Register(%q) failed: %v", path, err)
	}
}

func TestRegisterValidation(t *testing.T) {
	p := newPin(4)
	if err := p.Register("   ", baseMeta()); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("blank path error = %v, want ErrInvalidPath", err)
	}
	if err := p.Register("/etc/app/cred", impl.FileMeta{Inode: 1001, Owner: "svc"}); !errors.Is(err, impl.ErrInvalidMeta) {
		t.Fatalf("zero device error = %v, want ErrInvalidMeta", err)
	}
	if err := p.Register("/etc/app/cred", impl.FileMeta{Device: 2049, Inode: 1001, Owner: "  "}); !errors.Is(err, impl.ErrInvalidMeta) {
		t.Fatalf("blank owner error = %v, want ErrInvalidMeta", err)
	}
	mustRegister(t, p, "/etc/app/cred", baseMeta())
	if err := p.Register("/etc/app/cred", baseMeta()); !errors.Is(err, impl.ErrPathExists) {
		t.Fatalf("duplicate path error = %v, want ErrPathExists", err)
	}
	limited := newPin(1)
	mustRegister(t, limited, "/etc/app/one", baseMeta())
	if err := limited.Register("/etc/app/two", impl.FileMeta{Device: 2049, Inode: 1002, Owner: "svc-reader", Mode: 0o600, Size: 32}); !errors.Is(err, impl.ErrPathLimit) {
		t.Fatalf("path limit error = %v, want ErrPathLimit", err)
	}
}

func TestOpenAcceptsConsistentIdentity(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustRegister(t, p, "/etc/app/cred", baseMeta())
	meta := baseMeta()
	res, err := p.Open("/etc/app/cred", meta, meta)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if !res.Accepted || res.HandleID == "" || len(res.Differences) != 0 {
		t.Fatalf("open result = %+v, want accepted handle without differences", res)
	}
	handle, ok := p.HandleOf(res.HandleID)
	if !ok || handle.State != impl.HandleOpen || handle.Path != "/etc/app/cred" {
		t.Fatalf("handle = %+v/%v, want open handle for path", handle, ok)
	}
	if state, ok := p.PathStateOf("/etc/app/cred"); !ok || state.State != impl.PathNormal {
		t.Fatalf("path state = %+v/%v, want normal", state, ok)
	}
	if p.Config().QuarantineTicks != 3 {
		t.Fatalf("config = %+v, want quarantine ticks 3", p.Config())
	}
}

func TestOpenRejectsBaselineMismatch(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustRegister(t, p, "/etc/app/cred", baseMeta())
	opened := baseMeta()
	opened.Device = 2048
	res, err := p.Open("/etc/app/cred", opened, opened)
	if !errors.Is(err, impl.ErrBaselineMismatch) {
		t.Fatalf("baseline mismatch error = %v, want ErrBaselineMismatch", err)
	}
	if res.Accepted || res.HandleID != "" {
		t.Fatalf("result = %+v, want rejected without handle", res)
	}
	if !reflect.DeepEqual(res.Differences, []string{"device"}) {
		t.Fatalf("differences = %v, want [device]", res.Differences)
	}
	if res.QuarantineUntil != 13 {
		t.Fatalf("quarantine until = %d, want 13", res.QuarantineUntil)
	}
	state, ok := p.PathStateOf("/etc/app/cred")
	if !ok || state.State != impl.PathQuarantined || state.QuarantineUntil != 13 {
		t.Fatalf("path state = %+v/%v, want quarantined until 13", state, ok)
	}
}

func TestOpenDetectsReplacementOnRecheck(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustRegister(t, p, "/etc/app/cred", baseMeta())
	opened := baseMeta()
	current := baseMeta()
	current.Size = 4096
	res, err := p.Open("/etc/app/cred", opened, current)
	if !errors.Is(err, impl.ErrIdentityMismatch) {
		t.Fatalf("replacement error = %v, want ErrIdentityMismatch", err)
	}
	if !reflect.DeepEqual(res.Differences, []string{"size"}) {
		t.Fatalf("differences = %v, want [size]", res.Differences)
	}
	if res.Accepted || res.HandleID != "" {
		t.Fatalf("result = %+v, want no handle after replacement", res)
	}
	if _, ok := p.HandleOf(""); ok {
		t.Fatalf("empty handle returned after replacement")
	}
	if state, _ := p.PathStateOf("/etc/app/cred"); state.State != impl.PathQuarantined {
		t.Fatalf("path state = %+v, want quarantined", state)
	}
}

func TestQuarantineBlocksOpen(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustRegister(t, p, "/etc/app/cred", baseMeta())
	opened := baseMeta()
	current := baseMeta()
	current.Size = 4096
	if _, err := p.Open("/etc/app/cred", opened, current); !errors.Is(err, impl.ErrIdentityMismatch) {
		t.Fatalf("setup replacement error = %v, want ErrIdentityMismatch", err)
	}
	meta := baseMeta()
	if _, err := p.Open("/etc/app/cred", meta, meta); !errors.Is(err, impl.ErrPathQuarantined) {
		t.Fatalf("open during quarantine error = %v, want ErrPathQuarantined", err)
	}
	state, _ := p.PathStateOf("/etc/app/cred")
	if state.State != impl.PathQuarantined || state.QuarantineUntil != 13 {
		t.Fatalf("path state = %+v, want quarantined until 13", state)
	}
}

func TestQuarantineDeadlineAndRelease(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustRegister(t, p, "/etc/app/cred", baseMeta())
	opened := baseMeta()
	current := baseMeta()
	current.Size = 4096
	if _, err := p.Open("/etc/app/cred", opened, current); !errors.Is(err, impl.ErrIdentityMismatch) {
		t.Fatalf("setup replacement error = %v, want ErrIdentityMismatch", err)
	}
	if err := p.SetTick(13); err != nil {
		t.Fatalf("SetTick(13) failed: %v", err)
	}
	state, err := p.Release("/etc/app/cred")
	if err != nil || state.State != impl.PathNormal {
		t.Fatalf("release at deadline = %+v/%v, want normal", state, err)
	}
	meta := baseMeta()
	if _, err := p.Open("/etc/app/cred", meta, meta); err != nil {
		t.Fatalf("Open after release failed: %v", err)
	}
}

func TestPathStateAndDifferences(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(20); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustRegister(t, p, "/etc/app/cred", baseMeta())
	opened := baseMeta()
	current := baseMeta()
	current.Owner = "svc-other"
	if _, err := p.Open("/etc/app/cred", opened, current); !errors.Is(err, impl.ErrIdentityMismatch) {
		t.Fatalf("owner change error = %v, want ErrIdentityMismatch", err)
	}
	if diff := p.Differences("/etc/app/cred"); !reflect.DeepEqual(diff, []string{"owner"}) {
		t.Fatalf("differences = %v, want [owner]", diff)
	}
	state, ok := p.PathStateOf("/etc/app/cred")
	if !ok || state.State != impl.PathQuarantined || state.QuarantineUntil != 23 || state.Reason == "" {
		t.Fatalf("path state = %+v/%v, want quarantined until 23 with reason", state, ok)
	}
}

func TestRecheckOnLiveHandle(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustRegister(t, p, "/etc/app/cred", baseMeta())
	meta := baseMeta()
	res, err := p.Open("/etc/app/cred", meta, meta)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	changed := baseMeta()
	changed.Owner = "svc-intruder"
	recheck, err := p.Recheck(res.HandleID, changed)
	if !errors.Is(err, impl.ErrIdentityMismatch) {
		t.Fatalf("recheck error = %v, want ErrIdentityMismatch", err)
	}
	if !reflect.DeepEqual(recheck.Differences, []string{"owner"}) {
		t.Fatalf("recheck differences = %v, want [owner]", recheck.Differences)
	}
	handle, ok := p.HandleOf(res.HandleID)
	if !ok || handle.State != impl.HandleClosed {
		t.Fatalf("handle after recheck = %+v/%v, want closed", handle, ok)
	}
	if state, _ := p.PathStateOf("/etc/app/cred"); state.State != impl.PathQuarantined {
		t.Fatalf("path state after recheck = %+v, want quarantined", state)
	}
}

func TestCloseHandleState(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustRegister(t, p, "/etc/app/cred", baseMeta())
	meta := baseMeta()
	res, err := p.Open("/etc/app/cred", meta, meta)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if err := p.Close(res.HandleID); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := p.Close(res.HandleID); !errors.Is(err, impl.ErrHandleClosed) {
		t.Fatalf("second close error = %v, want ErrHandleClosed", err)
	}
	if _, err := p.Recheck(res.HandleID, meta); !errors.Is(err, impl.ErrHandleClosed) {
		t.Fatalf("recheck after close error = %v, want ErrHandleClosed", err)
	}
	if handle, ok := p.HandleOf(res.HandleID); !ok || handle.State != impl.HandleClosed {
		t.Fatalf("handle = %+v/%v, want closed", handle, ok)
	}
}

func TestUnknownIdentifiers(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	meta := baseMeta()
	if _, err := p.Open("/etc/app/missing", meta, meta); !errors.Is(err, impl.ErrPathNotRegistered) {
		t.Fatalf("unknown path error = %v, want ErrPathNotRegistered", err)
	}
	if _, err := p.Recheck("missing-handle", meta); !errors.Is(err, impl.ErrHandleNotFound) {
		t.Fatalf("unknown handle error = %v, want ErrHandleNotFound", err)
	}
	if _, ok := p.HandleOf("missing-handle"); ok {
		t.Fatalf("HandleOf unknown returned ok")
	}
	if _, ok := p.PathStateOf("/etc/app/missing"); ok {
		t.Fatalf("PathStateOf unknown returned ok")
	}
	if diff := p.Differences("/etc/app/missing"); diff != nil {
		t.Fatalf("Differences unknown = %v, want nil", diff)
	}
	if _, err := p.Release("/etc/app/missing"); !errors.Is(err, impl.ErrPathNotRegistered) {
		t.Fatalf("release unknown path error = %v, want ErrPathNotRegistered", err)
	}
}

func TestTwoPathsIndependent(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	metaOne := baseMeta()
	metaTwo := impl.FileMeta{Device: 2049, Inode: 1002, Owner: "svc-reader", Mode: 0o600, Size: 256}
	mustRegister(t, p, "/etc/app/one", metaOne)
	mustRegister(t, p, "/etc/app/two", metaTwo)
	first, err := p.Open("/etc/app/one", metaOne, metaOne)
	if err != nil {
		t.Fatalf("open first path failed: %v", err)
	}
	second, err := p.Open("/etc/app/two", metaTwo, metaTwo)
	if err != nil {
		t.Fatalf("open second path failed: %v", err)
	}
	changed := metaTwo
	changed.Size = 999
	if _, err := p.Open("/etc/app/two", metaTwo, changed); !errors.Is(err, impl.ErrIdentityMismatch) {
		t.Fatalf("second path replacement error = %v, want ErrIdentityMismatch", err)
	}
	if state, _ := p.PathStateOf("/etc/app/one"); state.State != impl.PathNormal {
		t.Fatalf("first path state = %+v, want normal", state)
	}
	if handle, ok := p.HandleOf(first.HandleID); !ok || handle.State != impl.HandleOpen {
		t.Fatalf("first handle = %+v/%v, want still open", handle, ok)
	}
	if handle, ok := p.HandleOf(second.HandleID); !ok || handle.State != impl.HandleOpen {
		t.Fatalf("second handle = %+v/%v, want untouched", handle, ok)
	}
	if _, err := p.Open("/etc/app/one", metaOne, metaOne); err != nil {
		t.Fatalf("reopen first path failed: %v", err)
	}
}

func TestTickMonotonic(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(5); err != nil {
		t.Fatalf("SetTick(5) failed: %v", err)
	}
	if p.Tick() != 5 {
		t.Fatalf("tick = %d, want 5", p.Tick())
	}
	if err := p.SetTick(5); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("same tick error = %v, want ErrTickOrder", err)
	}
	if err := p.SetTick(3); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("decreasing tick error = %v, want ErrTickOrder", err)
	}
	if err := p.SetTick(-1); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("negative tick error = %v, want ErrTickOrder", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	metaOne := baseMeta()
	metaTwo := impl.FileMeta{Device: 2049, Inode: 1002, Owner: "svc-reader", Mode: 0o600, Size: 256}
	mustRegister(t, p, "/etc/app/one", metaOne)
	mustRegister(t, p, "/etc/app/two", metaTwo)
	opened, err := p.Open("/etc/app/one", metaOne, metaOne)
	if err != nil {
		t.Fatalf("open first path failed: %v", err)
	}
	changed := metaTwo
	changed.Size = 999
	if _, err := p.Open("/etc/app/two", metaTwo, changed); !errors.Is(err, impl.ErrIdentityMismatch) {
		t.Fatalf("setup replacement error = %v, want ErrIdentityMismatch", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewCredentialOpenPin(impl.PinConfig{MaxPaths: 1, QuarantineTicks: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Tick() != 10 {
		t.Fatalf("restored tick = %d, want 10", restored.Tick())
	}
	state, ok := restored.PathStateOf("/etc/app/two")
	if !ok || state.State != impl.PathQuarantined || state.QuarantineUntil != 13 {
		t.Fatalf("restored quarantine = %+v/%v, want until 13", state, ok)
	}
	if _, err := restored.Open("/etc/app/two", metaTwo, metaTwo); !errors.Is(err, impl.ErrPathQuarantined) {
		t.Fatalf("restored open error = %v, want ErrPathQuarantined", err)
	}
	if handle, ok := restored.HandleOf(opened.HandleID); !ok || handle.State != impl.HandleOpen {
		t.Fatalf("restored handle = %+v/%v, want open", handle, ok)
	}
	if _, err := restored.Open("/etc/app/one", metaOne, metaOne); err != nil {
		t.Fatalf("Open after restore failed: %v", err)
	}
}

func TestRestoreMalformedKeepsState(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(4); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustRegister(t, p, "/etc/app/cred", baseMeta())
	if err := p.Restore([]byte("not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	bad := []byte(`{"Config":{"MaxPaths":4,"QuarantineTicks":3},"Tick":4,"Paths":[{"Path":"/etc/app/x","Meta":{"Device":0,"Inode":1,"Owner":"svc"}}]}`)
	if err := p.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("invalid meta restore error = %v, want ErrBadSnapshot", err)
	}
	if p.Tick() != 4 {
		t.Fatalf("tick after failed restore = %d, want 4", p.Tick())
	}
	if state, ok := p.PathStateOf("/etc/app/cred"); !ok || state.State != impl.PathNormal {
		t.Fatalf("path state after failed restore = %+v/%v, want normal", state, ok)
	}
	if diff := p.Differences("/etc/app/cred"); diff != nil {
		t.Fatalf("differences after failed restore = %v, want nil", diff)
	}
}

func TestConcurrentOpenSingleQuarantine(t *testing.T) {
	p := newPin(4)
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustRegister(t, p, "/etc/app/cred", baseMeta())
	opened := baseMeta()
	current := baseMeta()
	current.Size = 4096
	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := p.Open("/etc/app/cred", opened, current)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	mismatch, quarantined := 0, 0
	for err := range errs {
		switch {
		case errors.Is(err, impl.ErrIdentityMismatch):
			mismatch++
		case errors.Is(err, impl.ErrPathQuarantined):
			quarantined++
		default:
			t.Fatalf("unexpected concurrent open error: %v", err)
		}
	}
	if mismatch != 1 || quarantined != workers-1 {
		t.Fatalf("outcomes mismatch/quarantined = %d/%d, want 1/%d", mismatch, quarantined, workers-1)
	}
	if state, _ := p.PathStateOf("/etc/app/cred"); state.State != impl.PathQuarantined {
		t.Fatalf("path state = %+v, want quarantined", state)
	}
}
