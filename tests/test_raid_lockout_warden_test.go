package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-24"
)

func lockoutConfig() impl.LockoutConfig {
	return impl.LockoutConfig{
		MaxProgresses:         6,
		MaxMembersPerProgress: 4,
		MaxBossesPerCycle:     8,
	}
}

func mustCreateProgress(t *testing.T, w *impl.RaidLockoutWarden, progressID string) impl.ProgressRecord {
	t.Helper()
	rec, err := w.CreateProgress(progressID)
	if err != nil {
		t.Fatalf("CreateProgress(%q) failed: %v", progressID, err)
	}
	return rec
}

func mustBindMember(t *testing.T, w *impl.RaidLockoutWarden, progressID, memberID string) impl.ProgressRecord {
	t.Helper()
	rec, err := w.BindMember(progressID, memberID)
	if err != nil {
		t.Fatalf("BindMember(%q, %q) failed: %v", progressID, memberID, err)
	}
	return rec
}

func mustKill(t *testing.T, w *impl.RaidLockoutWarden, progressID, bossID string) impl.ProgressRecord {
	t.Helper()
	rec, err := w.RecordKill(progressID, bossID)
	if err != nil {
		t.Fatalf("RecordKill(%q, %q) failed: %v", progressID, bossID, err)
	}
	return rec
}

func mustProgress(t *testing.T, w *impl.RaidLockoutWarden, progressID string) impl.ProgressRecord {
	t.Helper()
	rec, ok := w.CurrentProgress(progressID)
	if !ok {
		t.Fatalf("CurrentProgress(%q) not found", progressID)
	}
	return rec
}

func TestCreateProgressValidation(t *testing.T) {
	w := impl.NewRaidLockoutWarden(lockoutConfig())
	if _, err := w.CreateProgress("   "); !errors.Is(err, impl.ErrInvalidProgress) {
		t.Fatalf("blank progress error = %v, want ErrInvalidProgress", err)
	}
	rec := mustCreateProgress(t, w, "p-1")
	if rec.State != impl.ProgressFresh || rec.CycleNo != 1 || rec.ProgressID != "p-1" {
		t.Fatalf("new progress = %+v, want fresh cycle 1", rec)
	}
	if len(rec.Bosses) != 0 || len(rec.MemberIDs) != 0 {
		t.Fatalf("new progress collections = %+v, want empty", rec)
	}
	if _, err := w.CreateProgress("p-1"); !errors.Is(err, impl.ErrProgressExists) {
		t.Fatalf("duplicate progress error = %v, want ErrProgressExists", err)
	}

	limited := impl.NewRaidLockoutWarden(impl.LockoutConfig{
		MaxProgresses: 1, MaxMembersPerProgress: 2, MaxBossesPerCycle: 2,
	})
	mustCreateProgress(t, limited, "only")
	if _, err := limited.CreateProgress("second"); !errors.Is(err, impl.ErrProgressLimit) {
		t.Fatalf("progress over limit error = %v, want ErrProgressLimit", err)
	}
}

func TestBindMemberConflictAndIdempotent(t *testing.T) {
	w := impl.NewRaidLockoutWarden(lockoutConfig())
	mustCreateProgress(t, w, "p-1")
	mustCreateProgress(t, w, "p-2")
	rec := mustBindMember(t, w, "p-1", "m-1")
	if !reflect.DeepEqual(rec.MemberIDs, []string{"m-1"}) {
		t.Fatalf("members = %v, want [m-1]", rec.MemberIDs)
	}
	if _, err := w.BindMember("p-2", "m-1"); !errors.Is(err, impl.ErrProgressConflict) {
		t.Fatalf("cross-progress bind error = %v, want ErrProgressConflict", err)
	}
	again := mustBindMember(t, w, "p-1", "m-1")
	if !reflect.DeepEqual(again.MemberIDs, []string{"m-1"}) {
		t.Fatalf("rebind members = %v, want [m-1]", again.MemberIDs)
	}
	if _, err := w.BindMember("p-1", "  "); !errors.Is(err, impl.ErrInvalidMember) {
		t.Fatalf("blank member error = %v, want ErrInvalidMember", err)
	}
	if _, err := w.BindMember("p-missing", "m-2"); !errors.Is(err, impl.ErrProgressNotFound) {
		t.Fatalf("unknown progress error = %v, want ErrProgressNotFound", err)
	}
}

func TestMemberLimitAndSortedRoster(t *testing.T) {
	w := impl.NewRaidLockoutWarden(impl.LockoutConfig{
		MaxProgresses: 4, MaxMembersPerProgress: 2, MaxBossesPerCycle: 4,
	})
	mustCreateProgress(t, w, "p-1")
	mustBindMember(t, w, "p-1", "m-b")
	mustBindMember(t, w, "p-1", "m-a")
	if got := w.Members("p-1"); !reflect.DeepEqual(got, []string{"m-a", "m-b"}) {
		t.Fatalf("members = %v, want sorted m-a m-b", got)
	}
	if _, err := w.BindMember("p-1", "m-c"); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("member over limit error = %v, want ErrMemberLimit", err)
	}
	if got := w.Members("p-missing"); got != nil {
		t.Fatalf("members of unknown progress = %v, want nil", got)
	}
}

func TestRecordKillMarksProgressed(t *testing.T) {
	w := impl.NewRaidLockoutWarden(lockoutConfig())
	mustCreateProgress(t, w, "p-1")
	first := mustKill(t, w, "p-1", "boss-b")
	if first.State != impl.ProgressProgressed || !reflect.DeepEqual(first.Bosses, []string{"boss-b"}) {
		t.Fatalf("progress after kill = %+v, want progressed with boss-b", first)
	}
	second := mustKill(t, w, "p-1", "boss-a")
	if !reflect.DeepEqual(second.Bosses, []string{"boss-a", "boss-b"}) {
		t.Fatalf("bosses = %v, want sorted boss-a boss-b", second.Bosses)
	}
	if second.State != impl.ProgressProgressed || second.CycleNo != 1 {
		t.Fatalf("progress = %+v, want progressed cycle 1", second)
	}
}

func TestBossLimitAndValidation(t *testing.T) {
	w := impl.NewRaidLockoutWarden(impl.LockoutConfig{
		MaxProgresses: 4, MaxMembersPerProgress: 2, MaxBossesPerCycle: 2,
	})
	mustCreateProgress(t, w, "p-1")
	mustKill(t, w, "p-1", "boss-1")
	mustKill(t, w, "p-1", "boss-2")
	if _, err := w.RecordKill("p-1", "boss-3"); !errors.Is(err, impl.ErrBossLimit) {
		t.Fatalf("boss over limit error = %v, want ErrBossLimit", err)
	}
	if _, err := w.RecordKill("p-1", "  "); !errors.Is(err, impl.ErrInvalidBoss) {
		t.Fatalf("blank boss error = %v, want ErrInvalidBoss", err)
	}
	if _, err := w.RecordKill("p-missing", "boss-1"); !errors.Is(err, impl.ErrProgressNotFound) {
		t.Fatalf("kill on unknown progress error = %v, want ErrProgressNotFound", err)
	}
}

func TestCycleRollStartsFreshCycle(t *testing.T) {
	w := impl.NewRaidLockoutWarden(lockoutConfig())
	mustCreateProgress(t, w, "p-1")
	mustBindMember(t, w, "p-1", "m-1")
	mustKill(t, w, "p-1", "boss-1")
	rolled, err := w.CycleRoll("p-1")
	if err != nil {
		t.Fatalf("CycleRoll failed: %v", err)
	}
	if rolled.CycleNo != 2 || rolled.State != impl.ProgressFresh {
		t.Fatalf("rolled progress = %+v, want fresh cycle 2", rolled)
	}
	if len(rolled.Bosses) != 0 {
		t.Fatalf("rolled bosses = %v, want empty", rolled.Bosses)
	}
	if !reflect.DeepEqual(rolled.MemberIDs, []string{"m-1"}) {
		t.Fatalf("rolled members = %v, want [m-1]", rolled.MemberIDs)
	}
	if current := mustProgress(t, w, "p-1"); current.CycleNo != 2 || current.State != impl.ProgressFresh {
		t.Fatalf("current after roll = %+v, want fresh cycle 2", current)
	}
	if _, err := w.CycleRoll("p-missing"); !errors.Is(err, impl.ErrProgressNotFound) {
		t.Fatalf("roll unknown progress error = %v, want ErrProgressNotFound", err)
	}
}

func TestProgressViewReadsHistory(t *testing.T) {
	w := impl.NewRaidLockoutWarden(lockoutConfig())
	mustCreateProgress(t, w, "p-1")
	mustBindMember(t, w, "p-1", "m-1")
	mustKill(t, w, "p-1", "boss-1")
	if _, err := w.CycleRoll("p-1"); err != nil {
		t.Fatalf("CycleRoll failed: %v", err)
	}
	archived, ok := w.ProgressView("p-1", 1)
	if !ok {
		t.Fatalf("ProgressView(p-1, 1) not found")
	}
	if archived.State != impl.ProgressLocked || !reflect.DeepEqual(archived.Bosses, []string{"boss-1"}) {
		t.Fatalf("archived cycle = %+v, want locked with boss-1", archived)
	}
	if !reflect.DeepEqual(archived.MemberIDs, []string{"m-1"}) {
		t.Fatalf("archived members = %v, want [m-1]", archived.MemberIDs)
	}
	current, ok := w.ProgressView("p-1", 2)
	if !ok || current.State != impl.ProgressFresh || len(current.Bosses) != 0 {
		t.Fatalf("current view = %+v, %v; want fresh empty cycle 2", current, ok)
	}
	if _, ok := w.ProgressView("p-1", 3); ok {
		t.Fatalf("ProgressView(p-1, 3) unexpectedly found")
	}
	if _, ok := w.ProgressView("p-missing", 1); ok {
		t.Fatalf("ProgressView of unknown progress unexpectedly found")
	}
}

func TestKillAfterRollGoesToNewCycle(t *testing.T) {
	w := impl.NewRaidLockoutWarden(lockoutConfig())
	mustCreateProgress(t, w, "p-1")
	mustKill(t, w, "p-1", "boss-1")
	if _, err := w.CycleRoll("p-1"); err != nil {
		t.Fatalf("CycleRoll failed: %v", err)
	}
	rec := mustKill(t, w, "p-1", "boss-2")
	if rec.CycleNo != 2 || !reflect.DeepEqual(rec.Bosses, []string{"boss-2"}) {
		t.Fatalf("kill after roll = %+v, want cycle 2 with boss-2", rec)
	}
	archived, ok := w.ProgressView("p-1", 1)
	if !ok || !reflect.DeepEqual(archived.Bosses, []string{"boss-1"}) || archived.State != impl.ProgressLocked {
		t.Fatalf("archived cycle after new kill = %+v, %v; want locked boss-1 only", archived, ok)
	}
}

func TestJoinCheckReasons(t *testing.T) {
	w := impl.NewRaidLockoutWarden(impl.LockoutConfig{
		MaxProgresses: 4, MaxMembersPerProgress: 1, MaxBossesPerCycle: 4,
	})
	mustCreateProgress(t, w, "p-1")
	mustCreateProgress(t, w, "p-2")
	mustBindMember(t, w, "p-1", "m-1")

	conflict := w.JoinCheck("p-2", "m-1")
	if conflict.Allowed || conflict.Reason != impl.JoinProgressConflict {
		t.Fatalf("cross-progress join = %+v, want progress_conflict", conflict)
	}
	missing := w.JoinCheck("p-missing", "m-2")
	if missing.Allowed || missing.Reason != impl.JoinProgressNotFound {
		t.Fatalf("missing progress join = %+v, want progress_not_found", missing)
	}
	limited := w.JoinCheck("p-1", "m-2")
	if limited.Allowed || limited.Reason != impl.JoinMemberLimit {
		t.Fatalf("full roster join = %+v, want member_limit", limited)
	}
	allowed := w.JoinCheck("p-1", "m-1")
	if !allowed.Allowed || allowed.Reason != impl.JoinAllowed || allowed.CycleNo != 1 {
		t.Fatalf("existing member join = %+v, want ok cycle 1", allowed)
	}
	blank := w.JoinCheck("p-1", "  ")
	if blank.Allowed || blank.Reason != impl.JoinInvalidMember {
		t.Fatalf("blank member join = %+v, want invalid_member", blank)
	}
	if rec := mustProgress(t, w, "p-1"); !reflect.DeepEqual(rec.MemberIDs, []string{"m-1"}) {
		t.Fatalf("roster after join checks = %v, want [m-1]", rec.MemberIDs)
	}
}

func TestLeaveMemberKeepsBinding(t *testing.T) {
	w := impl.NewRaidLockoutWarden(lockoutConfig())
	mustCreateProgress(t, w, "p-1")
	mustCreateProgress(t, w, "p-2")
	mustBindMember(t, w, "p-1", "m-1")
	rec, err := w.LeaveMember("p-1", "m-1")
	if err != nil {
		t.Fatalf("LeaveMember failed: %v", err)
	}
	if len(rec.MemberIDs) != 0 {
		t.Fatalf("roster after leave = %v, want empty", rec.MemberIDs)
	}
	if _, err := w.LeaveMember("p-1", "m-1"); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("double leave error = %v, want ErrMemberNotFound", err)
	}
	if _, err := w.BindMember("p-2", "m-1"); !errors.Is(err, impl.ErrProgressConflict) {
		t.Fatalf("bind after leave error = %v, want ErrProgressConflict", err)
	}
	if check := w.JoinCheck("p-1", "m-1"); !check.Allowed {
		t.Fatalf("join check of former member = %+v, want ok", check)
	}
}

func TestTwoCycleRollsKeepHistories(t *testing.T) {
	w := impl.NewRaidLockoutWarden(lockoutConfig())
	mustCreateProgress(t, w, "p-1")
	mustBindMember(t, w, "p-1", "m-1")
	mustKill(t, w, "p-1", "boss-1")
	if _, err := w.CycleRoll("p-1"); err != nil {
		t.Fatalf("first roll failed: %v", err)
	}
	mustKill(t, w, "p-1", "boss-2")
	if _, err := w.CycleRoll("p-1"); err != nil {
		t.Fatalf("second roll failed: %v", err)
	}
	first, ok := w.ProgressView("p-1", 1)
	if !ok || first.State != impl.ProgressLocked || !reflect.DeepEqual(first.Bosses, []string{"boss-1"}) {
		t.Fatalf("cycle 1 view = %+v, %v; want locked boss-1", first, ok)
	}
	second, ok := w.ProgressView("p-1", 2)
	if !ok || second.State != impl.ProgressLocked || !reflect.DeepEqual(second.Bosses, []string{"boss-2"}) {
		t.Fatalf("cycle 2 view = %+v, %v; want locked boss-2", second, ok)
	}
	current := mustProgress(t, w, "p-1")
	if current.CycleNo != 3 || current.State != impl.ProgressFresh || len(current.Bosses) != 0 {
		t.Fatalf("current cycle = %+v, want fresh cycle 3", current)
	}
	if !reflect.DeepEqual(current.MemberIDs, []string{"m-1"}) {
		t.Fatalf("current members = %v, want [m-1]", current.MemberIDs)
	}
}

func TestConcurrentDistinctKillsAreKept(t *testing.T) {
	w := impl.NewRaidLockoutWarden(impl.LockoutConfig{
		MaxProgresses: 2, MaxMembersPerProgress: 2, MaxBossesPerCycle: 20,
	})
	mustCreateProgress(t, w, "p-1")
	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := w.RecordKill("p-1", fmt.Sprintf("boss-%02d", n))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent kill failed: %v", err)
		}
	}
	rec := mustProgress(t, w, "p-1")
	if len(rec.Bosses) != workers {
		t.Fatalf("bosses = %v, want %d entries", rec.Bosses, workers)
	}
	for i := 1; i < len(rec.Bosses); i++ {
		if rec.Bosses[i-1] >= rec.Bosses[i] {
			t.Fatalf("bosses not sorted: %v", rec.Bosses)
		}
	}
	if rec.State != impl.ProgressProgressed {
		t.Fatalf("state = %q, want progressed", rec.State)
	}
}

func TestRosterAndBossListsSorted(t *testing.T) {
	w := impl.NewRaidLockoutWarden(lockoutConfig())
	mustCreateProgress(t, w, "p-1")
	mustBindMember(t, w, "p-1", "m-c")
	mustBindMember(t, w, "p-1", "m-a")
	mustBindMember(t, w, "p-1", "m-b")
	if got := w.Members("p-1"); !reflect.DeepEqual(got, []string{"m-a", "m-b", "m-c"}) {
		t.Fatalf("members = %v, want sorted", got)
	}
	mustKill(t, w, "p-1", "boss-z")
	mustKill(t, w, "p-1", "boss-a")
	rec := mustKill(t, w, "p-1", "boss-m")
	if !reflect.DeepEqual(rec.Bosses, []string{"boss-a", "boss-m", "boss-z"}) {
		t.Fatalf("bosses = %v, want sorted", rec.Bosses)
	}
}

func TestSnapshotRestoreKeepsCycles(t *testing.T) {
	w := impl.NewRaidLockoutWarden(lockoutConfig())
	mustCreateProgress(t, w, "p-1")
	mustCreateProgress(t, w, "p-2")
	mustBindMember(t, w, "p-1", "m-1")
	mustBindMember(t, w, "p-2", "m-2")
	mustKill(t, w, "p-1", "boss-1")
	if _, err := w.CycleRoll("p-1"); err != nil {
		t.Fatalf("CycleRoll failed: %v", err)
	}
	mustKill(t, w, "p-1", "boss-2")
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewRaidLockoutWarden(lockoutConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	before := mustProgress(t, w, "p-1")
	after := mustProgress(t, restored, "p-1")
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("restored current = %+v, want %+v", after, before)
	}
	archived, ok := restored.ProgressView("p-1", 1)
	if !ok || archived.State != impl.ProgressLocked || !reflect.DeepEqual(archived.Bosses, []string{"boss-1"}) {
		t.Fatalf("restored archived = %+v, %v; want locked boss-1", archived, ok)
	}
	if got := restored.Members("p-2"); !reflect.DeepEqual(got, []string{"m-2"}) {
		t.Fatalf("restored members = %v, want [m-2]", got)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if current := mustProgress(t, restored, "p-1"); current.CycleNo != 2 {
		t.Fatalf("state after bad restore = %+v, want unchanged cycle 2", current)
	}
}

func TestProgressIsolation(t *testing.T) {
	w := impl.NewRaidLockoutWarden(lockoutConfig())
	mustCreateProgress(t, w, "p-1")
	mustCreateProgress(t, w, "p-2")
	mustBindMember(t, w, "p-1", "m-1")
	mustBindMember(t, w, "p-2", "m-2")
	mustKill(t, w, "p-1", "boss-1")
	if _, err := w.CycleRoll("p-1"); err != nil {
		t.Fatalf("CycleRoll(p-1) failed: %v", err)
	}
	other := mustProgress(t, w, "p-2")
	if other.CycleNo != 1 || other.State != impl.ProgressFresh || len(other.Bosses) != 0 {
		t.Fatalf("other progress = %+v, want untouched fresh cycle 1", other)
	}
	if !reflect.DeepEqual(other.MemberIDs, []string{"m-2"}) {
		t.Fatalf("other members = %v, want [m-2]", other.MemberIDs)
	}
	archived, ok := w.ProgressView("p-1", 1)
	if !ok || archived.State != impl.ProgressLocked {
		t.Fatalf("rolled cycle = %+v, %v; want locked", archived, ok)
	}
	own, ok := w.ProgressView("p-2", 1)
	if !ok || own.State != impl.ProgressFresh {
		t.Fatalf("other cycle view = %+v, %v; want fresh", own, ok)
	}
}
