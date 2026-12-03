package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-23"
)

func leaseConfig(idle, window int) impl.LeaseConfig {
	return impl.LeaseConfig{
		MaxInstances:          6,
		MaxMembersPerInstance: 4,
		IdleBudgetTicks:       idle,
		ExtendWindowTicks:     window,
	}
}

func mustOpenLease(t *testing.T, w *impl.InstanceLeaseWarden, instanceID string) impl.LeaseRecord {
	t.Helper()
	rec, err := w.OpenInstance(instanceID)
	if err != nil {
		t.Fatalf("OpenInstance(%q) failed: %v", instanceID, err)
	}
	return rec
}

func mustEnterLease(t *testing.T, w *impl.InstanceLeaseWarden, instanceID, memberID string) impl.LeaseRecord {
	t.Helper()
	rec, err := w.EnterMember(instanceID, memberID)
	if err != nil {
		t.Fatalf("EnterMember(%q, %q) failed: %v", instanceID, memberID, err)
	}
	return rec
}

func mustLease(t *testing.T, w *impl.InstanceLeaseWarden, instanceID string) impl.LeaseRecord {
	t.Helper()
	rec, ok := w.StateOf(instanceID)
	if !ok {
		t.Fatalf("StateOf(%q) not found", instanceID)
	}
	return rec
}

func TestOpenInstanceValidation(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(leaseConfig(3, 2))
	if _, err := w.OpenInstance("   "); !errors.Is(err, impl.ErrInvalidInstance) {
		t.Fatalf("blank instance error = %v, want ErrInvalidInstance", err)
	}
	rec := mustOpenLease(t, w, "i-1")
	if rec.State != impl.LeaseActive || rec.InstanceID != "i-1" {
		t.Fatalf("new lease = %+v, want active i-1", rec)
	}
	if rec.RemainingTicks != 3 || len(rec.Members) != 0 || rec.Extended {
		t.Fatalf("new lease budget = %+v, want 3 empty ticks with no extension", rec)
	}
	if _, err := w.OpenInstance("i-1"); !errors.Is(err, impl.ErrInstanceExists) {
		t.Fatalf("duplicate open error = %v, want ErrInstanceExists", err)
	}
	if w.Tick() != 0 {
		t.Fatalf("tick = %d, want 0", w.Tick())
	}

	limited := impl.NewInstanceLeaseWarden(impl.LeaseConfig{
		MaxInstances: 1, MaxMembersPerInstance: 2, IdleBudgetTicks: 3, ExtendWindowTicks: 2,
	})
	mustOpenLease(t, limited, "only")
	if _, err := limited.OpenInstance("second"); !errors.Is(err, impl.ErrInstanceLimit) {
		t.Fatalf("instance over limit error = %v, want ErrInstanceLimit", err)
	}
}

func TestEnterMemberRejectedDuringExpiringAndAfterReclaim(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(leaseConfig(1, 2))
	mustOpenLease(t, w, "i-1")
	if tick := w.AdvanceTick(); tick != 1 {
		t.Fatalf("advance tick = %d, want 1", tick)
	}
	if rec := mustLease(t, w, "i-1"); rec.State != impl.LeaseExpiring {
		t.Fatalf("lease after idle = %+v, want expiring", rec)
	}
	if _, err := w.EnterMember("i-1", "m-1"); !errors.Is(err, impl.ErrLeaseExpiring) {
		t.Fatalf("enter while expiring error = %v, want ErrLeaseExpiring", err)
	}
	if _, err := w.Reclaim("i-1"); err != nil {
		t.Fatalf("Reclaim failed: %v", err)
	}
	if _, err := w.EnterMember("i-1", "m-2"); !errors.Is(err, impl.ErrLeaseReclaimed) {
		t.Fatalf("enter after reclaim error = %v, want ErrLeaseReclaimed", err)
	}
}

func TestMemberValidationDuplicatesAndLimit(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(impl.LeaseConfig{
		MaxInstances: 4, MaxMembersPerInstance: 3, IdleBudgetTicks: 3, ExtendWindowTicks: 2,
	})
	mustOpenLease(t, w, "i-1")
	if _, err := w.EnterMember("i-1", "  "); !errors.Is(err, impl.ErrInvalidMember) {
		t.Fatalf("blank member error = %v, want ErrInvalidMember", err)
	}
	mustEnterLease(t, w, "i-1", "m-2")
	rec := mustEnterLease(t, w, "i-1", "m-1")
	if !reflect.DeepEqual(rec.Members, []string{"m-1", "m-2"}) {
		t.Fatalf("members = %v, want sorted m-1 m-2", rec.Members)
	}
	if _, err := w.EnterMember("i-1", "m-1"); !errors.Is(err, impl.ErrMemberExists) {
		t.Fatalf("duplicate member error = %v, want ErrMemberExists", err)
	}
	mustEnterLease(t, w, "i-1", "m-3")
	if _, err := w.EnterMember("i-1", "m-4"); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("member over limit error = %v, want ErrMemberLimit", err)
	}
	left, err := w.LeaveMember("i-1", "m-2")
	if err != nil {
		t.Fatalf("LeaveMember(m-2) failed: %v", err)
	}
	if !reflect.DeepEqual(left.Members, []string{"m-1", "m-3"}) {
		t.Fatalf("members after leave = %v, want m-1 m-3", left.Members)
	}
	if _, err := w.LeaveMember("i-1", "m-2"); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("double leave error = %v, want ErrMemberNotFound", err)
	}
	mustEnterLease(t, w, "i-1", "m-2")
}

func TestTouchActivityRenewsFullBudget(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(leaseConfig(3, 2))
	mustOpenLease(t, w, "i-1")
	mustEnterLease(t, w, "i-1", "m-1")
	w.AdvanceTick()
	w.AdvanceTick()
	if rec := mustLease(t, w, "i-1"); rec.RemainingTicks != 1 {
		t.Fatalf("remaining before touch = %d, want 1", rec.RemainingTicks)
	}
	rec, err := w.TouchActivity("i-1", "m-1")
	if err != nil {
		t.Fatalf("TouchActivity failed: %v", err)
	}
	if rec.RemainingTicks != 3 {
		t.Fatalf("remaining after touch = %d, want 3", rec.RemainingTicks)
	}
	if rec.State != impl.LeaseActive || w.Tick() != 2 {
		t.Fatalf("lease after touch = %+v tick %d, want active at tick 2", rec, w.Tick())
	}
}

func TestTouchActivityRequiresInsideMember(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(leaseConfig(2, 2))
	mustOpenLease(t, w, "i-1")
	if _, err := w.TouchActivity("i-1", "m-x"); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("touch by outsider error = %v, want ErrMemberNotFound", err)
	}
	mustEnterLease(t, w, "i-1", "m-1")
	w.AdvanceTick()
	w.AdvanceTick()
	if rec := mustLease(t, w, "i-1"); rec.State != impl.LeaseExpiring {
		t.Fatalf("lease = %+v, want expiring", rec)
	}
	if _, err := w.TouchActivity("i-1", "m-1"); !errors.Is(err, impl.ErrLeaseExpiring) {
		t.Fatalf("touch while expiring error = %v, want ErrLeaseExpiring", err)
	}
	if _, err := w.TouchActivity("i-missing", "m-1"); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("touch unknown instance error = %v, want ErrInstanceNotFound", err)
	}
}

func TestAdvanceTickMovesActiveToExpiring(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(leaseConfig(2, 3))
	mustOpenLease(t, w, "i-1")
	if tick := w.AdvanceTick(); tick != 1 {
		t.Fatalf("first tick = %d, want 1", tick)
	}
	if rec := mustLease(t, w, "i-1"); rec.State != impl.LeaseActive || rec.RemainingTicks != 1 {
		t.Fatalf("lease after one tick = %+v, want active with 1", rec)
	}
	if tick := w.AdvanceTick(); tick != 2 {
		t.Fatalf("second tick = %d, want 2", tick)
	}
	rec := mustLease(t, w, "i-1")
	if rec.State != impl.LeaseExpiring || rec.RemainingTicks != 3 || rec.ExpiringTick != 2 {
		t.Fatalf("lease at expiry = %+v, want expiring with window 3 at tick 2", rec)
	}
}

func TestAdvanceTickMovesExpiringToReclaimed(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(leaseConfig(1, 2))
	mustOpenLease(t, w, "i-1")
	w.AdvanceTick()
	w.AdvanceTick()
	if rec := mustLease(t, w, "i-1"); rec.State != impl.LeaseExpiring || rec.RemainingTicks != 1 {
		t.Fatalf("lease inside window = %+v, want expiring with 1", rec)
	}
	w.AdvanceTick()
	rec := mustLease(t, w, "i-1")
	if rec.State != impl.LeaseReclaimed || rec.ReclaimedTick != 3 || rec.RemainingTicks != 0 {
		t.Fatalf("lease after window = %+v, want reclaimed at tick 3", rec)
	}
}

func TestExtendOnceReturnsToActive(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(leaseConfig(2, 2))
	mustOpenLease(t, w, "i-1")
	mustEnterLease(t, w, "i-1", "m-1")
	w.AdvanceTick()
	w.AdvanceTick()
	rec, err := w.ExtendOnce("i-1")
	if err != nil {
		t.Fatalf("ExtendOnce failed: %v", err)
	}
	if rec.State != impl.LeaseActive || rec.RemainingTicks != 2 || !rec.Extended {
		t.Fatalf("extended lease = %+v, want active with full budget and flag", rec)
	}
	w.AdvanceTick()
	if rec := mustLease(t, w, "i-1"); rec.State != impl.LeaseActive || rec.RemainingTicks != 1 {
		t.Fatalf("lease after extension tick = %+v, want active with 1", rec)
	}
}

func TestExtendOnceRejectsSecondUse(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(leaseConfig(2, 2))
	mustOpenLease(t, w, "i-1")
	mustEnterLease(t, w, "i-1", "m-1")
	w.AdvanceTick()
	w.AdvanceTick()
	if _, err := w.ExtendOnce("i-1"); err != nil {
		t.Fatalf("first ExtendOnce failed: %v", err)
	}
	w.AdvanceTick()
	w.AdvanceTick()
	if rec := mustLease(t, w, "i-1"); rec.State != impl.LeaseExpiring {
		t.Fatalf("lease before second extension = %+v, want expiring", rec)
	}
	if _, err := w.ExtendOnce("i-1"); !errors.Is(err, impl.ErrExtendUsed) {
		t.Fatalf("second extension error = %v, want ErrExtendUsed", err)
	}
	if rec := mustLease(t, w, "i-1"); rec.RemainingTicks != 2 {
		t.Fatalf("remaining after rejected extension = %d, want 2", rec.RemainingTicks)
	}
}

func TestExtendOnceRejectedWhileActive(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(leaseConfig(3, 2))
	mustOpenLease(t, w, "i-1")
	if _, err := w.ExtendOnce("i-1"); !errors.Is(err, impl.ErrLeaseState) {
		t.Fatalf("extension while active error = %v, want ErrLeaseState", err)
	}
	if _, err := w.ExtendOnce("i-missing"); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("extension on unknown instance error = %v, want ErrInstanceNotFound", err)
	}
}

func TestReclaimIsIdempotent(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(leaseConfig(3, 2))
	mustOpenLease(t, w, "i-1")
	first, err := w.Reclaim("i-1")
	if err != nil {
		t.Fatalf("first Reclaim failed: %v", err)
	}
	if first.State != impl.LeaseReclaimed {
		t.Fatalf("first reclaim = %+v, want reclaimed", first)
	}
	w.AdvanceTick()
	second, err := w.Reclaim("i-1")
	if err != nil {
		t.Fatalf("second Reclaim failed: %v", err)
	}
	if second.State != impl.LeaseReclaimed || second.ReclaimedTick != first.ReclaimedTick {
		t.Fatalf("second reclaim = %+v, want same reclaimed tick %d", second, first.ReclaimedTick)
	}
	if _, err := w.Reclaim("i-missing"); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("reclaim unknown instance error = %v, want ErrInstanceNotFound", err)
	}
}

func TestReclaimedInstanceCannotReopen(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(leaseConfig(1, 1))
	mustOpenLease(t, w, "i-1")
	mustEnterLease(t, w, "i-1", "m-1")
	w.AdvanceTick()
	w.AdvanceTick()
	if rec := mustLease(t, w, "i-1"); rec.State != impl.LeaseReclaimed || rec.ReclaimedTick != 2 {
		t.Fatalf("lease = %+v, want reclaimed at tick 2", rec)
	}
	if _, err := w.OpenInstance("i-1"); !errors.Is(err, impl.ErrInstanceReclaimed) {
		t.Fatalf("reopen reclaimed instance error = %v, want ErrInstanceReclaimed", err)
	}
	rec, ok := w.StateOf("i-1")
	if !ok || rec.State != impl.LeaseReclaimed || rec.ReclaimedTick != 2 {
		t.Fatalf("StateOf reclaimed = %+v, %v; want reclaimed tick 2", rec, ok)
	}
}

func TestListExpiringSortedAndFiltered(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(impl.LeaseConfig{
		MaxInstances: 6, MaxMembersPerInstance: 2, IdleBudgetTicks: 1, ExtendWindowTicks: 5,
	})
	mustOpenLease(t, w, "i-c")
	mustOpenLease(t, w, "i-a")
	mustOpenLease(t, w, "i-b")
	w.AdvanceTick()
	list := w.ListExpiring()
	if len(list) != 3 {
		t.Fatalf("expiring list = %+v, want 3", list)
	}
	if list[0].InstanceID != "i-a" || list[1].InstanceID != "i-b" || list[2].InstanceID != "i-c" {
		t.Fatalf("expiring order = %v, want i-a i-b i-c", []string{list[0].InstanceID, list[1].InstanceID, list[2].InstanceID})
	}
	if _, err := w.Reclaim("i-a"); err != nil {
		t.Fatalf("Reclaim(i-a) failed: %v", err)
	}
	list = w.ListExpiring()
	if len(list) != 2 || list[0].InstanceID != "i-b" || list[1].InstanceID != "i-c" {
		t.Fatalf("expiring list after reclaim = %+v, want i-b i-c", list)
	}
}

func TestSnapshotRestoreKeepsLeaseState(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(leaseConfig(3, 2))
	mustOpenLease(t, w, "i-a")
	mustEnterLease(t, w, "i-a", "m-1")
	mustOpenLease(t, w, "i-b")
	w.AdvanceTick()
	w.AdvanceTick()
	if _, err := w.TouchActivity("i-a", "m-1"); err != nil {
		t.Fatalf("TouchActivity(i-a) failed: %v", err)
	}
	w.AdvanceTick()
	if rec := mustLease(t, w, "i-a"); rec.State != impl.LeaseActive || rec.RemainingTicks != 2 {
		t.Fatalf("lease a before snapshot = %+v, want active with 2", rec)
	}
	if rec := mustLease(t, w, "i-b"); rec.State != impl.LeaseExpiring {
		t.Fatalf("lease b before snapshot = %+v, want expiring", rec)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewInstanceLeaseWarden(leaseConfig(3, 2))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Tick() != w.Tick() {
		t.Fatalf("restored tick = %d, want %d", restored.Tick(), w.Tick())
	}
	for _, id := range []string{"i-a", "i-b"} {
		before := mustLease(t, w, id)
		after := mustLease(t, restored, id)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("restored %s = %+v, want %+v", id, after, before)
		}
	}
	list := restored.ListExpiring()
	if len(list) != 1 || list[0].InstanceID != "i-b" {
		t.Fatalf("restored expiring list = %+v, want only i-b", list)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if rec := mustLease(t, restored, "i-a"); rec.State != impl.LeaseActive {
		t.Fatalf("state after bad restore = %+v, want unchanged active", rec)
	}
}

func TestConcurrentEnterRespectsMemberLimit(t *testing.T) {
	w := impl.NewInstanceLeaseWarden(impl.LeaseConfig{
		MaxInstances: 4, MaxMembersPerInstance: 5, IdleBudgetTicks: 3, ExtendWindowTicks: 2,
	})
	mustOpenLease(t, w, "i-1")
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := w.EnterMember("i-1", fmt.Sprintf("m-%02d", n))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	okCount := 0
	limitCount := 0
	for err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, impl.ErrMemberLimit):
			limitCount++
		default:
			t.Fatalf("unexpected enter error: %v", err)
		}
	}
	if okCount != 5 || limitCount != workers-5 {
		t.Fatalf("enter results = %d ok / %d limited, want 5 / %d", okCount, limitCount, workers-5)
	}
	rec := mustLease(t, w, "i-1")
	if len(rec.Members) != 5 {
		t.Fatalf("members = %v, want 5", rec.Members)
	}
	for i := 1; i < len(rec.Members); i++ {
		if rec.Members[i-1] >= rec.Members[i] {
			t.Fatalf("members not sorted: %v", rec.Members)
		}
	}
}
