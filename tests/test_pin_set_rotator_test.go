package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-13"
)

func rotatorConfig() impl.RotatorConfig {
	return impl.RotatorConfig{
		MaxPinSets:       4,
		MaxPinsPerSet:    4,
		OverlapEpochs:    6,
		MaxOverlapEpochs: 10,
	}
}

func newRotator(cfg impl.RotatorConfig) *impl.PinSetRotator {
	return impl.NewPinSetRotator(cfg)
}

func setEpoch(t *testing.T, r *impl.PinSetRotator, epoch int64) {
	t.Helper()
	if err := r.SetEpoch(epoch); err != nil {
		t.Fatalf("SetEpoch(%d) failed: %v", epoch, err)
	}
}

func registerSet(t *testing.T, r *impl.PinSetRotator, setID, subject, pinID, digest, kind string) impl.PinSet {
	t.Helper()
	set, err := r.RegisterPinSet(setID, subject, pinID, digest, kind)
	if err != nil {
		t.Fatalf("RegisterPinSet(%q) failed: %v", setID, err)
	}
	return set
}

func addPin(t *testing.T, r *impl.PinSetRotator, setID, pinID, digest, kind string) impl.Pin {
	t.Helper()
	pin, err := r.AddPin(setID, pinID, digest, kind)
	if err != nil {
		t.Fatalf("AddPin(%q, %q) failed: %v", setID, pinID, err)
	}
	return pin
}

func matchPin(t *testing.T, r *impl.PinSetRotator, setID, pinID string) impl.Pin {
	t.Helper()
	pin, err := r.RecordMatch(setID, pinID)
	if err != nil {
		t.Fatalf("RecordMatch(%q, %q) failed: %v", setID, pinID, err)
	}
	return pin
}

func beginOverlap(t *testing.T, r *impl.PinSetRotator, setID string) impl.PinSet {
	t.Helper()
	set, err := r.BeginOverlap(setID)
	if err != nil {
		t.Fatalf("BeginOverlap(%q) failed: %v", setID, err)
	}
	return set
}

func TestRegisterPinSetValidation(t *testing.T) {
	r := newRotator(rotatorConfig())
	if _, err := r.RegisterPinSet(" ", "svc.example", "p0", "d0", impl.PinKindSPKI); !errors.Is(err, impl.ErrInvalidSet) {
		t.Fatalf("blank set id error = %v, want ErrInvalidSet", err)
	}
	if _, err := r.RegisterPinSet("s1", " ", "p0", "d0", impl.PinKindSPKI); !errors.Is(err, impl.ErrInvalidSet) {
		t.Fatalf("blank subject error = %v, want ErrInvalidSet", err)
	}
	if _, err := r.RegisterPinSet("s1", "svc.example", " ", "d0", impl.PinKindSPKI); !errors.Is(err, impl.ErrInvalidPin) {
		t.Fatalf("blank primary id error = %v, want ErrInvalidPin", err)
	}
	if _, err := r.RegisterPinSet("s1", "svc.example", "p0", " ", impl.PinKindSPKI); !errors.Is(err, impl.ErrInvalidPin) {
		t.Fatalf("blank primary digest error = %v, want ErrInvalidPin", err)
	}
	if _, err := r.RegisterPinSet("s1", "svc.example", "p0", "d0", "jwk"); !errors.Is(err, impl.ErrInvalidPin) {
		t.Fatalf("bad primary kind error = %v, want ErrInvalidPin", err)
	}
	set := registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	if set.State != impl.SetProposed || set.PrimaryPinID != "p0" {
		t.Fatalf("new set = %+v, want proposed with primary p0", set)
	}
	if _, err := r.RegisterPinSet("s1", "other.example", "p1", "d1", impl.PinKindSPKI); !errors.Is(err, impl.ErrSetExists) {
		t.Fatalf("duplicate set error = %v, want ErrSetExists", err)
	}
	if _, err := r.RegisterPinSet("s2", "svc.example", "p1", "d1", impl.PinKindSPKI); !errors.Is(err, impl.ErrSubjectBound) {
		t.Fatalf("duplicate subject error = %v, want ErrSubjectBound", err)
	}

	capped := newRotator(impl.RotatorConfig{
		MaxPinSets:       1,
		MaxPinsPerSet:    4,
		OverlapEpochs:    6,
		MaxOverlapEpochs: 10,
	})
	registerSet(t, capped, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	if _, err := capped.RegisterPinSet("s2", "other.example", "p1", "d1", impl.PinKindSPKI); !errors.Is(err, impl.ErrSetLimit) {
		t.Fatalf("set over limit error = %v, want ErrSetLimit", err)
	}
}

func TestAddPinValidation(t *testing.T) {
	r := newRotator(rotatorConfig())
	if _, err := r.AddPin("missing", "p1", "d1", impl.PinKindSPKI); !errors.Is(err, impl.ErrSetNotFound) {
		t.Fatalf("unknown set error = %v, want ErrSetNotFound", err)
	}
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	if _, err := r.AddPin("s1", " ", "d1", impl.PinKindSPKI); !errors.Is(err, impl.ErrInvalidPin) {
		t.Fatalf("blank pin id error = %v, want ErrInvalidPin", err)
	}
	if _, err := r.AddPin("s1", "p1", " ", impl.PinKindSPKI); !errors.Is(err, impl.ErrInvalidPin) {
		t.Fatalf("blank digest error = %v, want ErrInvalidPin", err)
	}
	if _, err := r.AddPin("s1", "p1", "d1", "jwk"); !errors.Is(err, impl.ErrInvalidPin) {
		t.Fatalf("bad kind error = %v, want ErrInvalidPin", err)
	}
	pin := addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	if pin.State != impl.PinCandidate || pin.ID != "p1" {
		t.Fatalf("new pin = %+v, want candidate p1", pin)
	}
	if _, err := r.AddPin("s1", "p1", "d-other", impl.PinKindSPKI); !errors.Is(err, impl.ErrPinExists) {
		t.Fatalf("duplicate pin id error = %v, want ErrPinExists", err)
	}
	if _, err := r.AddPin("s1", "p2", "d-backup", impl.PinKindSPKI); !errors.Is(err, impl.ErrPinExists) {
		t.Fatalf("duplicate digest error = %v, want ErrPinExists", err)
	}

	capped := newRotator(impl.RotatorConfig{
		MaxPinSets:       2,
		MaxPinsPerSet:    2,
		OverlapEpochs:    6,
		MaxOverlapEpochs: 10,
	})
	registerSet(t, capped, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, capped, "s1", "p1", "d-backup", impl.PinKindSPKI)
	if _, err := capped.AddPin("s1", "p2", "d-extra", impl.PinKindSPKI); !errors.Is(err, impl.ErrPinLimit) {
		t.Fatalf("pin over limit error = %v, want ErrPinLimit", err)
	}
}

func TestAddPinRejectedOutsideProposed(t *testing.T) {
	r := newRotator(rotatorConfig())
	setEpoch(t, r, 1)
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	matchPin(t, r, "s1", "p1")
	beginOverlap(t, r, "s1")
	if _, err := r.AddPin("s1", "p2", "d-late", impl.PinKindSPKI); !errors.Is(err, impl.ErrPinState) {
		t.Fatalf("add pin during overlap error = %v, want ErrPinState", err)
	}
}

func TestRecordMatchUpdatesPin(t *testing.T) {
	r := newRotator(rotatorConfig())
	setEpoch(t, r, 3)
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	pin := matchPin(t, r, "s1", "p1")
	if pin.State != impl.PinMatched || pin.MatchedEpoch != 3 {
		t.Fatalf("matched pin = %+v, want matched at epoch 3", pin)
	}
	if _, err := r.RecordMatch("s1", "p-missing"); !errors.Is(err, impl.ErrPinNotFound) {
		t.Fatalf("unknown pin match error = %v, want ErrPinNotFound", err)
	}
	if _, err := r.RecordMatch("s1", "p0"); !errors.Is(err, impl.ErrPinState) {
		t.Fatalf("primary match error = %v, want ErrPinState", err)
	}
}

func TestVerifyPrimaryAndMismatch(t *testing.T) {
	r := newRotator(rotatorConfig())
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	result, err := r.Verify("s1", "d-primary", impl.PinKindSPKI)
	if err != nil {
		t.Fatalf("Verify(primary) failed: %v", err)
	}
	if !result.Matched || result.PinID != "p0" || result.Position != impl.PositionPrimary || result.State != impl.SetProposed {
		t.Fatalf("primary verify = %+v, want p0 primary in proposed", result)
	}
	if _, err := r.Verify("s1", "d-unknown", impl.PinKindSPKI); !errors.Is(err, impl.ErrPinMismatch) {
		t.Fatalf("unknown digest error = %v, want ErrPinMismatch", err)
	}
	if _, err := r.Verify("missing", "d-primary", impl.PinKindSPKI); !errors.Is(err, impl.ErrSetNotFound) {
		t.Fatalf("unknown set verify error = %v, want ErrSetNotFound", err)
	}
}

func TestVerifyCandidateBeforeOverlapRejected(t *testing.T) {
	r := newRotator(rotatorConfig())
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	matchPin(t, r, "s1", "p1")
	if _, err := r.Verify("s1", "d-backup", impl.PinKindSPKI); !errors.Is(err, impl.ErrPinMismatch) {
		t.Fatalf("candidate before overlap error = %v, want ErrPinMismatch", err)
	}
}

func TestOverlapGuards(t *testing.T) {
	r := newRotator(rotatorConfig())
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	matchPin(t, r, "s1", "p1")
	setEpoch(t, r, 5)
	set := beginOverlap(t, r, "s1")
	if set.State != impl.SetOverlap || set.OverlapStartEpoch != 5 || set.OverlapDeadlineEpoch != 11 {
		t.Fatalf("overlap set = %+v, want overlap 5..11", set)
	}
	if _, err := r.BeginOverlap("s1"); !errors.Is(err, impl.ErrOverlapActive) {
		t.Fatalf("second overlap error = %v, want ErrOverlapActive", err)
	}
	if _, err := r.ExpireOverlap("s1"); !errors.Is(err, impl.ErrOverlapActive) {
		t.Fatalf("early expire error = %v, want ErrOverlapActive", err)
	}
}

func TestVerifyBackupDuringOverlap(t *testing.T) {
	r := newRotator(rotatorConfig())
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	matchPin(t, r, "s1", "p1")
	setEpoch(t, r, 5)
	beginOverlap(t, r, "s1")
	backup, err := r.Verify("s1", "d-backup", impl.PinKindSPKI)
	if err != nil {
		t.Fatalf("Verify(backup) failed: %v", err)
	}
	if !backup.Matched || backup.Position != impl.PositionBackup || backup.PinID != "p1" || backup.State != impl.SetOverlap {
		t.Fatalf("backup verify = %+v, want p1 backup in overlap", backup)
	}
	primary, err := r.Verify("s1", "d-primary", impl.PinKindSPKI)
	if err != nil {
		t.Fatalf("Verify(primary during overlap) failed: %v", err)
	}
	if primary.Position != impl.PositionPrimary || primary.PinID != "p0" {
		t.Fatalf("primary verify during overlap = %+v, want p0 primary", primary)
	}
}

func TestSwitchPrimaryPromotes(t *testing.T) {
	r := newRotator(rotatorConfig())
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	matchPin(t, r, "s1", "p1")
	setEpoch(t, r, 5)
	beginOverlap(t, r, "s1")
	set, err := r.SwitchPrimary("s1", "p1")
	if err != nil {
		t.Fatalf("SwitchPrimary failed: %v", err)
	}
	if set.State != impl.SetSwitched || set.PrimaryPinID != "p1" {
		t.Fatalf("switched set = %+v, want switched with p1", set)
	}
	old, ok := r.PinOf("s1", "p0")
	if !ok || old.State != impl.PinReadonly {
		t.Fatalf("old primary = %+v, %v; want readonly", old, ok)
	}
	promoted, ok := r.PinOf("s1", "p1")
	if !ok || promoted.State != impl.PinActive {
		t.Fatalf("new primary = %+v, %v; want active", promoted, ok)
	}
	result, err := r.Verify("s1", "d-backup", impl.PinKindSPKI)
	if err != nil {
		t.Fatalf("Verify(new primary) failed: %v", err)
	}
	if result.Position != impl.PositionPrimary || result.PinID != "p1" {
		t.Fatalf("new primary verify = %+v, want p1 primary", result)
	}
	events := r.Audit()
	if len(events) == 0 {
		t.Fatalf("audit trail is empty")
	}
	last := -1
	seen := false
	for _, event := range events {
		if event.Seq <= last {
			t.Fatalf("audit seq not increasing: %+v", events)
		}
		last = event.Seq
		if event.SetID == "s1" && event.Action != "" {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("audit trail has no s1 action: %+v", events)
	}
}

func TestVerifyOldPrimaryAfterSwitchRejected(t *testing.T) {
	r := newRotator(rotatorConfig())
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	matchPin(t, r, "s1", "p1")
	setEpoch(t, r, 5)
	beginOverlap(t, r, "s1")
	if _, err := r.SwitchPrimary("s1", "p1"); err != nil {
		t.Fatalf("SwitchPrimary failed: %v", err)
	}
	if _, err := r.Verify("s1", "d-primary", impl.PinKindSPKI); !errors.Is(err, impl.ErrPinMismatch) {
		t.Fatalf("old primary after switch error = %v, want ErrPinMismatch", err)
	}
}

func TestSwitchAfterDeadlineRejected(t *testing.T) {
	r := newRotator(rotatorConfig())
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	matchPin(t, r, "s1", "p1")
	setEpoch(t, r, 5)
	beginOverlap(t, r, "s1")
	setEpoch(t, r, 11)
	if _, err := r.SwitchPrimary("s1", "p1"); !errors.Is(err, impl.ErrOverlapExpired) {
		t.Fatalf("late switch error = %v, want ErrOverlapExpired", err)
	}
	set, ok := r.SetOf("s1")
	if !ok || set.PrimaryPinID != "p0" || set.State != impl.SetOverlap {
		t.Fatalf("set after late switch = %+v, %v; want unchanged overlap", set, ok)
	}
}

func TestVerifyBackupAfterDeadlineRejected(t *testing.T) {
	r := newRotator(rotatorConfig())
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	matchPin(t, r, "s1", "p1")
	setEpoch(t, r, 5)
	beginOverlap(t, r, "s1")
	setEpoch(t, r, 11)
	if _, err := r.Verify("s1", "d-backup", impl.PinKindSPKI); !errors.Is(err, impl.ErrOverlapExpired) {
		t.Fatalf("backup after deadline error = %v, want ErrOverlapExpired", err)
	}
	result, err := r.Verify("s1", "d-primary", impl.PinKindSPKI)
	if err != nil {
		t.Fatalf("primary after deadline failed: %v", err)
	}
	if result.Position != impl.PositionPrimary {
		t.Fatalf("primary after deadline = %+v, want primary position", result)
	}
}

func TestRetirePinIdempotent(t *testing.T) {
	r := newRotator(rotatorConfig())
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	matchPin(t, r, "s1", "p1")
	setEpoch(t, r, 5)
	beginOverlap(t, r, "s1")
	if _, err := r.SwitchPrimary("s1", "p1"); err != nil {
		t.Fatalf("SwitchPrimary failed: %v", err)
	}
	retired, err := r.RetirePin("s1", "p0")
	if err != nil {
		t.Fatalf("RetirePin failed: %v", err)
	}
	if retired.State != impl.PinRetired {
		t.Fatalf("retired pin = %+v, want retired", retired)
	}
	again, err := r.RetirePin("s1", "p0")
	if err != nil {
		t.Fatalf("second RetirePin failed: %v", err)
	}
	if again.State != impl.PinRetired || again.ID != retired.ID {
		t.Fatalf("second retire = %+v, want same retired pin", again)
	}
	if _, err := r.Verify("s1", "d-primary", impl.PinKindSPKI); !errors.Is(err, impl.ErrPinMismatch) {
		t.Fatalf("retired pin verify error = %v, want ErrPinMismatch", err)
	}
	if _, err := r.RetirePin("s1", "p1"); !errors.Is(err, impl.ErrPinState) {
		t.Fatalf("retire active pin error = %v, want ErrPinState", err)
	}
	if _, err := r.RetirePin("s1", "p-missing"); !errors.Is(err, impl.ErrPinNotFound) {
		t.Fatalf("retire unknown pin error = %v, want ErrPinNotFound", err)
	}
}

func TestConcurrentSwitchSingleWinner(t *testing.T) {
	r := newRotator(rotatorConfig())
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	matchPin(t, r, "s1", "p1")
	setEpoch(t, r, 5)
	beginOverlap(t, r, "s1")
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.SwitchPrimary("s1", "p1")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
			continue
		}
		if !errors.Is(err, impl.ErrNoOverlap) {
			t.Fatalf("concurrent switch error = %v, want ErrNoOverlap", err)
		}
	}
	if success != 1 {
		t.Fatalf("concurrent switch successes = %d, want 1", success)
	}
	set, ok := r.SetOf("s1")
	if !ok || set.State != impl.SetSwitched || set.PrimaryPinID != "p1" {
		t.Fatalf("set after concurrent switch = %+v, %v; want switched with p1", set, ok)
	}
	if old, _ := r.PinOf("s1", "p0"); old.State != impl.PinReadonly {
		t.Fatalf("old pin state = %q, want readonly", old.State)
	}
	if promoted, _ := r.PinOf("s1", "p1"); promoted.State != impl.PinActive {
		t.Fatalf("new pin state = %q, want active", promoted.State)
	}
}

func TestSnapshotRestoreKeepsPhases(t *testing.T) {
	r := newRotator(rotatorConfig())
	registerSet(t, r, "s1", "svc.example", "p0", "d-primary", impl.PinKindSPKI)
	addPin(t, r, "s1", "p1", "d-backup", impl.PinKindSPKI)
	matchPin(t, r, "s1", "p1")
	setEpoch(t, r, 5)
	beginOverlap(t, r, "s1")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRotator(rotatorConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	set, ok := restored.SetOf("s1")
	if !ok || set.State != impl.SetOverlap || set.OverlapDeadlineEpoch != 11 {
		t.Fatalf("restored set = %+v, %v; want overlap deadline 11", set, ok)
	}
	if result, err := restored.Verify("s1", "d-backup", impl.PinKindSPKI); err != nil || result.Position != impl.PositionBackup {
		t.Fatalf("backup verify after restore = %+v, %v", result, err)
	}
	if _, err := restored.SwitchPrimary("s1", "p1"); err != nil {
		t.Fatalf("switch after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if result, err := restored.Verify("s1", "d-backup", impl.PinKindSPKI); err != nil || result.Position != impl.PositionPrimary {
		t.Fatalf("verify after bad restore = %+v, %v; want primary", result, err)
	}
	pins := restored.PinsOf("s1")
	if len(pins) != 2 || pins[0].ID != "p0" || pins[1].ID != "p1" {
		t.Fatalf("restored pins = %+v, want p0 p1", pins)
	}
}
