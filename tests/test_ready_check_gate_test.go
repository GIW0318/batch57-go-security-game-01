package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-27"
)

func newReadyGate() *impl.ReadyCheckGate {
	return impl.NewReadyCheckGate(impl.ReadyCheckConfig{
		MaxPlayers:    4,
		WindowTicks:   20,
		CooldownTicks: 30,
		MaxChecks:     6,
	})
}

func startCheck(t *testing.T, g *impl.ReadyCheckGate, checkID, partyID string, members []string, atTick int64) impl.ReadyCheck {
	t.Helper()
	check, err := g.StartCheck(checkID, partyID, members, atTick)
	if err != nil {
		t.Fatalf("StartCheck(%q, %q) failed: %v", checkID, partyID, err)
	}
	return check
}

func replyReady(t *testing.T, g *impl.ReadyCheckGate, checkID, playerID string, atTick int64) impl.ReadyCheck {
	t.Helper()
	check, err := g.ReplyReady(checkID, playerID, atTick)
	if err != nil {
		t.Fatalf("ReplyReady(%q, %q) failed: %v", checkID, playerID, err)
	}
	return check
}

func closeCheck(t *testing.T, g *impl.ReadyCheckGate, checkID string, atTick int64) impl.ReadyCheck {
	t.Helper()
	check, err := g.CloseWindow(checkID, atTick)
	if err != nil {
		t.Fatalf("CloseWindow(%q, %d) failed: %v", checkID, atTick, err)
	}
	return check
}

func requireCheck(t *testing.T, g *impl.ReadyCheckGate, checkID string) impl.ReadyCheck {
	t.Helper()
	check, ok := g.CheckOf(checkID)
	if !ok {
		t.Fatalf("CheckOf(%q) not found", checkID)
	}
	return check
}

func TestStartCheckValidation(t *testing.T) {
	g := newReadyGate()
	cfg := g.Config()
	if cfg.MaxPlayers != 4 || cfg.WindowTicks != 20 || cfg.CooldownTicks != 30 || cfg.MaxChecks != 6 {
		t.Fatalf("config = %+v, want constructor values", cfg)
	}
	if _, err := g.StartCheck("  ", "p-1", []string{"a"}, 1000); !errors.Is(err, impl.ErrInvalidCheck) {
		t.Fatalf("blank check id error = %v, want ErrInvalidCheck", err)
	}
	if _, err := g.StartCheck("c-1", "", []string{"a"}, 1000); !errors.Is(err, impl.ErrInvalidCheck) {
		t.Fatalf("blank party id error = %v, want ErrInvalidCheck", err)
	}
	if _, err := g.StartCheck("c-1", "p-1", nil, 1000); !errors.Is(err, impl.ErrInvalidMember) {
		t.Fatalf("empty members error = %v, want ErrInvalidMember", err)
	}
	if _, err := g.StartCheck("c-1", "p-1", []string{"a", "a"}, 1000); !errors.Is(err, impl.ErrInvalidMember) {
		t.Fatalf("duplicate member error = %v, want ErrInvalidMember", err)
	}
	if _, err := g.StartCheck("c-1", "p-1", []string{"a", "  "}, 1000); !errors.Is(err, impl.ErrInvalidMember) {
		t.Fatalf("blank member error = %v, want ErrInvalidMember", err)
	}
	if _, err := g.StartCheck("c-1", "p-1", []string{"a", "b", "c", "d", "e"}, 1000); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("too many members error = %v, want ErrMemberLimit", err)
	}
	check := startCheck(t, g, "c-1", "p-1", []string{"a", "b", "c"}, 1000)
	if check.State != impl.CheckChecking || check.PartyID != "p-1" {
		t.Fatalf("started check = %+v, want checking for p-1", check)
	}
	if len(check.Roster) != 3 || check.Roster[0] != "a" || check.Roster[2] != "c" {
		t.Fatalf("check members = %v, want [a b c]", check.Roster)
	}
	if check.WindowEndTick != 1020 {
		t.Fatalf("window end = %d, want 1020", check.WindowEndTick)
	}
	if _, ok := g.CheckOf("c-missing"); ok {
		t.Fatalf("CheckOf for unknown check reported found")
	}
}

func TestStartCheckDuplicateAndPending(t *testing.T) {
	g := newReadyGate()
	startCheck(t, g, "c-1", "p-1", []string{"a", "b"}, 1000)
	if _, err := g.StartCheck("c-1", "p-2", []string{"a"}, 1000); !errors.Is(err, impl.ErrCheckExists) {
		t.Fatalf("duplicate check id error = %v, want ErrCheckExists", err)
	}
	if _, err := g.StartCheck("c-2", "p-1", []string{"a", "b"}, 1001); !errors.Is(err, impl.ErrCheckPending) {
		t.Fatalf("second check on same party error = %v, want ErrCheckPending", err)
	}
	startCheck(t, g, "c-3", "p-2", []string{"x"}, 1001)
}

func TestStartCheckLimit(t *testing.T) {
	g := impl.NewReadyCheckGate(impl.ReadyCheckConfig{
		MaxPlayers:    4,
		WindowTicks:   20,
		CooldownTicks: 30,
		MaxChecks:     1,
	})
	startCheck(t, g, "c-1", "p-1", []string{"a"}, 1000)
	if _, err := g.StartCheck("c-2", "p-2", []string{"b"}, 1001); !errors.Is(err, impl.ErrCheckLimit) {
		t.Fatalf("check over limit error = %v, want ErrCheckLimit", err)
	}
}

func TestReplyKeepsCheckOpen(t *testing.T) {
	g := newReadyGate()
	startCheck(t, g, "c-1", "p-1", []string{"a", "b", "c"}, 1000)
	check := replyReady(t, g, "c-1", "a", 1001)
	if check.State != impl.CheckChecking {
		t.Fatalf("state after one reply = %q, want checking", check.State)
	}
	if len(check.Replies) != 1 || check.Replies[0].PlayerID != "a" || !check.Replies[0].Ready || check.Replies[0].Tick != 1001 {
		t.Fatalf("replies after first ready = %+v", check.Replies)
	}
	check, err := g.ReplyDecline("c-1", "b", 1002)
	if err != nil {
		t.Fatalf("ReplyDecline failed: %v", err)
	}
	if len(check.Replies) != 2 || check.Replies[1].PlayerID != "b" || check.Replies[1].Ready {
		t.Fatalf("replies after decline = %+v", check.Replies)
	}
	if check.State != impl.CheckChecking {
		t.Fatalf("state after two replies = %q, want checking", check.State)
	}
}

func TestReplyErrors(t *testing.T) {
	g := newReadyGate()
	if _, err := g.ReplyReady("c-missing", "a", 1001); !errors.Is(err, impl.ErrCheckNotFound) {
		t.Fatalf("reply to unknown check error = %v, want ErrCheckNotFound", err)
	}
	startCheck(t, g, "c-1", "p-1", []string{"a", "b"}, 1000)
	if _, err := g.ReplyReady("c-1", "ghost", 1001); !errors.Is(err, impl.ErrNotMember) {
		t.Fatalf("reply by non-member error = %v, want ErrNotMember", err)
	}
	replyReady(t, g, "c-1", "a", 1001)
	if _, err := g.ReplyReady("c-1", "a", 1002); !errors.Is(err, impl.ErrAlreadyReplied) {
		t.Fatalf("duplicate reply error = %v, want ErrAlreadyReplied", err)
	}
	replyReady(t, g, "c-1", "b", 1002)
	closeCheck(t, g, "c-1", 1003)
	if _, err := g.ReplyReady("c-1", "a", 1004); !errors.Is(err, impl.ErrCheckClosed) {
		t.Fatalf("reply after close error = %v, want ErrCheckClosed", err)
	}
}

func TestAllReadyEarlyClosePasses(t *testing.T) {
	g := newReadyGate()
	startCheck(t, g, "c-1", "p-1", []string{"a", "b", "c"}, 1000)
	replyReady(t, g, "c-1", "a", 1001)
	replyReady(t, g, "c-1", "b", 1002)
	replyReady(t, g, "c-1", "c", 1003)
	check := closeCheck(t, g, "c-1", 1004)
	if check.State != impl.CheckPassed || check.ConclusionCode != impl.ConclusionPassed {
		t.Fatalf("closed check = %+v, want passed/passed", check)
	}
	if check.CloseTick != 1004 {
		t.Fatalf("close tick = %d, want 1004", check.CloseTick)
	}
	if absent := g.AbsentList("c-1"); len(absent) != 0 {
		t.Fatalf("absent list = %v, want empty", absent)
	}
}

func TestCloseEarlyWithPendingRepliesRejected(t *testing.T) {
	g := newReadyGate()
	startCheck(t, g, "c-1", "p-1", []string{"a", "b"}, 1000)
	replyReady(t, g, "c-1", "a", 1001)
	if _, err := g.CloseWindow("c-1", 1005); !errors.Is(err, impl.ErrWindowOpen) {
		t.Fatalf("early close error = %v, want ErrWindowOpen", err)
	}
	check := requireCheck(t, g, "c-1")
	if check.State != impl.CheckChecking {
		t.Fatalf("state after rejected close = %q, want checking", check.State)
	}
	if _, err := g.CloseWindow("c-missing", 1005); !errors.Is(err, impl.ErrCheckNotFound) {
		t.Fatalf("close unknown check error = %v, want ErrCheckNotFound", err)
	}
}

func TestDeclineFailsCheck(t *testing.T) {
	g := newReadyGate()
	startCheck(t, g, "c-1", "p-1", []string{"a", "b"}, 1000)
	replyReady(t, g, "c-1", "a", 1001)
	if _, err := g.ReplyDecline("c-1", "b", 1002); err != nil {
		t.Fatalf("ReplyDecline failed: %v", err)
	}
	check := closeCheck(t, g, "c-1", 1020)
	if check.State != impl.CheckFailed || check.ConclusionCode != impl.ConclusionDeclined {
		t.Fatalf("closed check = %+v, want failed/declined", check)
	}
	if absent := g.AbsentList("c-1"); len(absent) != 0 {
		t.Fatalf("absent list = %v, want empty", absent)
	}
}

func TestAbsentMembersFailAndAreSorted(t *testing.T) {
	g := newReadyGate()
	startCheck(t, g, "c-1", "p-1", []string{"c", "b", "a"}, 1000)
	replyReady(t, g, "c-1", "a", 1001)
	check := closeCheck(t, g, "c-1", 1020)
	if check.State != impl.CheckFailed || check.ConclusionCode != impl.ConclusionAbsent {
		t.Fatalf("closed check = %+v, want failed/absent", check)
	}
	absent := g.AbsentList("c-1")
	if len(absent) != 2 || absent[0] != "b" || absent[1] != "c" {
		t.Fatalf("absent list = %v, want sorted [b c]", absent)
	}
	if check.CloseTick != 1020 {
		t.Fatalf("close tick = %d, want 1020", check.CloseTick)
	}
	if check.State == impl.CheckPassed {
		t.Fatalf("absent members must not yield a passed check")
	}
}

func TestCooldownBlocksStartAndCountsDown(t *testing.T) {
	g := newReadyGate()
	startCheck(t, g, "c-1", "p-1", []string{"a"}, 1000)
	replyReady(t, g, "c-1", "a", 1001)
	closeCheck(t, g, "c-1", 1005)
	if got := g.CooldownOf("p-1", 1005); got != 30 {
		t.Fatalf("cooldown at close = %d, want 30", got)
	}
	if got := g.CooldownOf("p-1", 1020); got != 15 {
		t.Fatalf("cooldown at +15 = %d, want 15", got)
	}
	if got := g.CooldownOf("p-1", 1035); got != 0 {
		t.Fatalf("cooldown at end = %d, want 0", got)
	}
	if _, err := g.StartCheck("c-2", "p-1", []string{"a"}, 1034); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("start inside cooldown error = %v, want ErrCooldown", err)
	}
	startCheck(t, g, "c-2", "p-1", []string{"a"}, 1035)
	startCheck(t, g, "c-3", "p-2", []string{"x"}, 1006)
}

func TestCooldownOfWithoutHistory(t *testing.T) {
	g := newReadyGate()
	if got := g.CooldownOf("p-x", 1000); got != 0 {
		t.Fatalf("cooldown without history = %d, want 0", got)
	}
	startCheck(t, g, "c-1", "p-1", []string{"a"}, 1000)
	if got := g.CooldownOf("p-1", 1001); got != 0 {
		t.Fatalf("cooldown before close = %d, want 0", got)
	}
	replyReady(t, g, "c-1", "a", 1001)
	closeCheck(t, g, "c-1", 1002)
	if got := g.CooldownOf("p-x", 1002); got != 0 {
		t.Fatalf("cooldown of other party = %d, want 0", got)
	}
}

func TestRemoveMemberValidation(t *testing.T) {
	g := newReadyGate()
	if _, err := g.RemoveMember("c-missing", "a"); !errors.Is(err, impl.ErrCheckNotFound) {
		t.Fatalf("remove from unknown check error = %v, want ErrCheckNotFound", err)
	}
	startCheck(t, g, "c-1", "p-1", []string{"a", "b"}, 1000)
	if _, err := g.RemoveMember("c-1", "ghost"); !errors.Is(err, impl.ErrNotMember) {
		t.Fatalf("remove unknown member error = %v, want ErrNotMember", err)
	}
	replyReady(t, g, "c-1", "a", 1001)
	replyReady(t, g, "c-1", "b", 1002)
	closeCheck(t, g, "c-1", 1003)
	if _, err := g.RemoveMember("c-1", "a"); !errors.Is(err, impl.ErrCheckClosed) {
		t.Fatalf("remove after close error = %v, want ErrCheckClosed", err)
	}
}

func TestSnapshotRestoreKeepsWindow(t *testing.T) {
	g := newReadyGate()
	startCheck(t, g, "c-1", "p-1", []string{"a", "b"}, 1000)
	replyReady(t, g, "c-1", "a", 1001)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newReadyGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	check := requireCheck(t, restored, "c-1")
	if check.State != impl.CheckChecking || check.WindowEndTick != 1020 || len(check.Replies) != 1 {
		t.Fatalf("restored check = %+v, want checking window 1020 with one reply", check)
	}
	if len(check.Roster) != 2 || check.Roster[1] != "b" {
		t.Fatalf("restored members = %v, want [a b]", check.Roster)
	}
	closed := closeCheck(t, restored, "c-1", 1020)
	if closed.State != impl.CheckFailed || closed.ConclusionCode != impl.ConclusionAbsent {
		t.Fatalf("closed restored check = %+v, want failed/absent", closed)
	}
	if absent := restored.AbsentList("c-1"); len(absent) != 1 || absent[0] != "b" {
		t.Fatalf("restored absent list = %v, want [b]", absent)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if check, ok := restored.CheckOf("c-1"); !ok || check.State != impl.CheckFailed {
		t.Fatalf("check after bad restore = %+v, %v; want failed", check, ok)
	}
}

func TestConcurrentRepliesAllCounted(t *testing.T) {
	g := impl.NewReadyCheckGate(impl.ReadyCheckConfig{
		MaxPlayers:    8,
		WindowTicks:   20,
		CooldownTicks: 30,
		MaxChecks:     4,
	})
	members := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	startCheck(t, g, "c-1", "p-1", members, 1000)
	var wg sync.WaitGroup
	errs := make(chan error, len(members))
	for _, player := range members {
		wg.Add(1)
		go func(playerID string) {
			defer wg.Done()
			_, err := g.ReplyReady("c-1", playerID, 1001)
			errs <- err
		}(player)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent reply failed: %v", err)
		}
	}
	check := requireCheck(t, g, "c-1")
	if len(check.Replies) != len(members) {
		t.Fatalf("reply count = %d, want %d", len(check.Replies), len(members))
	}
	closed := closeCheck(t, g, "c-1", 1002)
	if closed.State != impl.CheckPassed {
		t.Fatalf("closed check = %+v, want passed", closed)
	}
}

func TestDeclineTakesPrecedenceOverAbsent(t *testing.T) {
	g := newReadyGate()
	startCheck(t, g, "c-1", "p-1", []string{"a", "b", "c", "d"}, 1000)
	replyReady(t, g, "c-1", "a", 1001)
	if _, err := g.ReplyDecline("c-1", "b", 1002); err != nil {
		t.Fatalf("ReplyDecline failed: %v", err)
	}
	check := closeCheck(t, g, "c-1", 1020)
	if check.State != impl.CheckFailed || check.ConclusionCode != impl.ConclusionDeclined {
		t.Fatalf("closed check = %+v, want failed/declined", check)
	}
	absent := g.AbsentList("c-1")
	if len(absent) != 2 || absent[0] != "c" || absent[1] != "d" {
		t.Fatalf("absent list = %v, want [c d]", absent)
	}
}
