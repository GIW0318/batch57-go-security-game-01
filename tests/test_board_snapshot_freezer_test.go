package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-13"
)

func boardConfig() impl.BoardConfig {
	return impl.BoardConfig{
		MaxPlayers:       8,
		MaxSnapshots:     4,
		MaxScore:         1000000,
		ClaimWindowTicks: 10,
		Rewards: []impl.RewardRule{
			{MaxRank: 1, Coins: 100},
			{MaxRank: 3, Coins: 50},
			{MaxRank: 10, Coins: 20},
		},
	}
}

func newBoard(cfg impl.BoardConfig) *impl.BoardSnapshotFreezer {
	return impl.NewBoardSnapshotFreezer(cfg)
}

func setTick(t *testing.T, b *impl.BoardSnapshotFreezer, tick int64) {
	t.Helper()
	if err := b.SetTick(tick); err != nil {
		t.Fatalf("SetTick(%d) failed: %v", tick, err)
	}
}

func submitScore(t *testing.T, b *impl.BoardSnapshotFreezer, playerID string, score int64) impl.BoardEntry {
	t.Helper()
	entry, err := b.SubmitScore(playerID, score)
	if err != nil {
		t.Fatalf("SubmitScore(%q, %d) failed: %v", playerID, score, err)
	}
	return entry
}

func freezeBoard(t *testing.T, b *impl.BoardSnapshotFreezer, snapshotID string, tick int64) impl.BoardSnapshot {
	t.Helper()
	snapshot, err := b.FreezeAt(snapshotID, tick)
	if err != nil {
		t.Fatalf("FreezeAt(%q, %d) failed: %v", snapshotID, tick, err)
	}
	return snapshot
}

func TestSubmitScoreValidation(t *testing.T) {
	b := newBoard(impl.BoardConfig{
		MaxPlayers:       1,
		MaxSnapshots:     2,
		MaxScore:         500,
		ClaimWindowTicks: 10,
		Rewards:          []impl.RewardRule{{MaxRank: 1, Coins: 100}},
	})
	if err := b.SetTick(-1); !errors.Is(err, impl.ErrInvalidTick) {
		t.Fatalf("negative tick error = %v, want ErrInvalidTick", err)
	}
	setTick(t, b, 1)
	if _, err := b.SubmitScore(" ", 10); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank player error = %v, want ErrInvalidPlayer", err)
	}
	if _, err := b.SubmitScore("p1", -1); !errors.Is(err, impl.ErrInvalidScore) {
		t.Fatalf("negative score error = %v, want ErrInvalidScore", err)
	}
	if _, err := b.SubmitScore("p1", 501); !errors.Is(err, impl.ErrInvalidScore) {
		t.Fatalf("oversized score error = %v, want ErrInvalidScore", err)
	}
	submitScore(t, b, "p1", 10)
	if _, err := b.SubmitScore("p2", 10); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("player over limit error = %v, want ErrPlayerLimit", err)
	}
}

func TestSubmitScoreKeepsBestAndOrder(t *testing.T) {
	b := newBoard(boardConfig())
	setTick(t, b, 1)
	submitScore(t, b, "p-b", 90)
	submitScore(t, b, "p-a", 90)
	submitScore(t, b, "p-c", 100)
	board := b.Board()
	if len(board) != 3 {
		t.Fatalf("board size = %d, want 3", len(board))
	}
	if board[0].PlayerID != "p-c" || board[1].PlayerID != "p-a" || board[2].PlayerID != "p-b" {
		t.Fatalf("board order = %v, want p-c p-a p-b", []string{board[0].PlayerID, board[1].PlayerID, board[2].PlayerID})
	}
	entry := submitScore(t, b, "p-b", 80)
	if entry.Score != 90 || entry.Submissions != 2 {
		t.Fatalf("lower submission = %+v, want best 90 with 2 submissions", entry)
	}
	entry = submitScore(t, b, "p-b", 95)
	if entry.Score != 95 || entry.Submissions != 3 {
		t.Fatalf("higher submission = %+v, want 95 with 3 submissions", entry)
	}
}

func TestFreezeCapturesSortedRanks(t *testing.T) {
	b := newBoard(boardConfig())
	setTick(t, b, 7)
	submitScore(t, b, "p-b", 90)
	submitScore(t, b, "p-a", 90)
	submitScore(t, b, "p-c", 100)
	snapshot := freezeBoard(t, b, "s1", 7)
	if snapshot.State != impl.BoardClaiming || snapshot.Tick != 7 || snapshot.WindowEndTick != 17 {
		t.Fatalf("snapshot = %+v, want claiming at tick 7 ending 17", snapshot)
	}
	if len(snapshot.Entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(snapshot.Entries))
	}
	if snapshot.Entries[0].PlayerID != "p-c" || snapshot.Entries[0].Rank != 1 || snapshot.Entries[0].Tied != 1 {
		t.Fatalf("first entry = %+v, want p-c rank 1", snapshot.Entries[0])
	}
	if snapshot.Entries[1].PlayerID != "p-a" || snapshot.Entries[1].Rank != 2 || snapshot.Entries[1].Tied != 2 {
		t.Fatalf("second entry = %+v, want p-a rank 2 tied 2", snapshot.Entries[1])
	}
	if snapshot.Entries[2].PlayerID != "p-b" || snapshot.Entries[2].Rank != 2 || snapshot.Entries[2].Tied != 2 {
		t.Fatalf("third entry = %+v, want p-b rank 2 tied 2", snapshot.Entries[2])
	}
}

func TestFreezeValidation(t *testing.T) {
	b := newBoard(impl.BoardConfig{
		MaxPlayers:       4,
		MaxSnapshots:     1,
		MaxScore:         1000,
		ClaimWindowTicks: 10,
		Rewards:          []impl.RewardRule{{MaxRank: 4, Coins: 10}},
	})
	setTick(t, b, 10)
	submitScore(t, b, "p1", 10)
	if _, err := b.FreezeAt("s1", 9); !errors.Is(err, impl.ErrTickMismatch) {
		t.Fatalf("tick mismatch error = %v, want ErrTickMismatch", err)
	}
	if _, err := b.FreezeAt(" ", 10); !errors.Is(err, impl.ErrInvalidSnapshotID) {
		t.Fatalf("blank snapshot id error = %v, want ErrInvalidSnapshotID", err)
	}
	freezeBoard(t, b, "s1", 10)
	if _, err := b.FreezeAt("s1", 10); !errors.Is(err, impl.ErrSnapshotExists) {
		t.Fatalf("duplicate snapshot error = %v, want ErrSnapshotExists", err)
	}
	if _, err := b.FreezeAt("s2", 10); !errors.Is(err, impl.ErrSnapshotLimit) {
		t.Fatalf("snapshot over limit error = %v, want ErrSnapshotLimit", err)
	}

	broken := newBoard(impl.BoardConfig{
		MaxPlayers:       4,
		MaxSnapshots:     2,
		MaxScore:         1000,
		ClaimWindowTicks: 10,
	})
	setTick(t, broken, 0)
	submitScore(t, broken, "p1", 10)
	if _, err := broken.FreezeAt("s1", 0); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("empty reward rules error = %v, want ErrConfig", err)
	}
}

func TestRankOfFrozen(t *testing.T) {
	b := newBoard(boardConfig())
	setTick(t, b, 3)
	submitScore(t, b, "p1", 100)
	submitScore(t, b, "p2", 70)
	freezeBoard(t, b, "s1", 3)
	info, ok := b.RankOf("s1", "p1")
	if !ok || info.Rank != 1 || info.Score != 100 || info.Tied != 1 {
		t.Fatalf("RankOf(s1, p1) = %+v, %v; want rank 1 score 100", info, ok)
	}
	if _, ok := b.RankOf("s1", "ghost"); ok {
		t.Fatalf("unknown player resolved")
	}
	if _, ok := b.RankOf("missing", "p1"); ok {
		t.Fatalf("unknown snapshot resolved")
	}
}

func TestRewardByRankRange(t *testing.T) {
	b := newBoard(boardConfig())
	setTick(t, b, 2)
	submitScore(t, b, "p1", 100)
	submitScore(t, b, "p2", 90)
	submitScore(t, b, "p3", 80)
	submitScore(t, b, "p4", 70)
	freezeBoard(t, b, "s1", 2)
	cases := []struct {
		player string
		rank   int
		coins  int64
	}{
		{"p1", 1, 100},
		{"p2", 2, 50},
		{"p4", 4, 20},
	}
	for _, tc := range cases {
		reward, err := b.RewardOf("s1", tc.player)
		if err != nil {
			t.Fatalf("RewardOf(%q) failed: %v", tc.player, err)
		}
		if reward.Rank != tc.rank || reward.Coins != tc.coins || reward.SnapshotID != "s1" {
			t.Fatalf("reward of %q = %+v, want rank %d coins %d", tc.player, reward, tc.rank, tc.coins)
		}
	}
	if _, err := b.RewardOf("s1", "ghost"); !errors.Is(err, impl.ErrNotRanked) {
		t.Fatalf("unranked reward error = %v, want ErrNotRanked", err)
	}
	if _, err := b.RewardOf("missing", "p1"); !errors.Is(err, impl.ErrSnapshotNotFound) {
		t.Fatalf("missing snapshot reward error = %v, want ErrSnapshotNotFound", err)
	}
}

func TestClaimOnce(t *testing.T) {
	b := newBoard(boardConfig())
	setTick(t, b, 4)
	submitScore(t, b, "p1", 100)
	submitScore(t, b, "p2", 60)
	freezeBoard(t, b, "s1", 4)
	record, err := b.Claim("s1", "p1")
	if err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	if record.Coins != 100 || record.Rank != 1 || record.ClaimedTick != 4 || record.State != "claimed" {
		t.Fatalf("claim record = %+v, want 100 coins at tick 4", record)
	}
	if _, err := b.Claim("s1", "p1"); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("second claim error = %v, want ErrAlreadyClaimed", err)
	}
	stored, ok := b.ClaimState("s1", "p1")
	if !ok || stored.Coins != 100 {
		t.Fatalf("ClaimState = %+v, %v; want 100 coins", stored, ok)
	}
	if _, ok := b.ClaimState("s1", "p2"); ok {
		t.Fatalf("unclaimed player reported as claimed")
	}
}

func TestClaimNotRanked(t *testing.T) {
	b := newBoard(boardConfig())
	setTick(t, b, 1)
	submitScore(t, b, "p1", 10)
	freezeBoard(t, b, "s1", 1)
	if _, err := b.Claim("s1", "ghost"); !errors.Is(err, impl.ErrNotRanked) {
		t.Fatalf("unranked claim error = %v, want ErrNotRanked", err)
	}
}

func TestClaimWindowBoundary(t *testing.T) {
	b := newBoard(boardConfig())
	setTick(t, b, 10)
	submitScore(t, b, "p1", 100)
	submitScore(t, b, "p2", 90)
	snapshot := freezeBoard(t, b, "s1", 10)
	if snapshot.WindowEndTick != 20 {
		t.Fatalf("window end = %d, want 20", snapshot.WindowEndTick)
	}
	setTick(t, b, 19)
	if _, err := b.Claim("s1", "p1"); err != nil {
		t.Fatalf("claim at last open tick failed: %v", err)
	}
	setTick(t, b, 20)
	if _, err := b.Claim("s1", "p2"); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("claim at window end error = %v, want ErrWindowClosed", err)
	}
	if _, ok := b.ClaimState("s1", "p2"); ok {
		t.Fatalf("closed window recorded a claim")
	}
}

func TestExpireWindowUnclaimed(t *testing.T) {
	b := newBoard(boardConfig())
	setTick(t, b, 10)
	submitScore(t, b, "p1", 100)
	submitScore(t, b, "p2", 90)
	submitScore(t, b, "p3", 80)
	freezeBoard(t, b, "s1", 10)
	if _, err := b.Claim("s1", "p1"); err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	if _, err := b.ExpireWindow("s1"); !errors.Is(err, impl.ErrWindowOpen) {
		t.Fatalf("early expire error = %v, want ErrWindowOpen", err)
	}
	setTick(t, b, 20)
	count, err := b.ExpireWindow("s1")
	if err != nil {
		t.Fatalf("ExpireWindow failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("unclaimed count = %d, want 2", count)
	}
	snapshot, ok := b.SnapshotOf("s1")
	if !ok || snapshot.State != impl.BoardExpired || snapshot.Expired != 2 {
		t.Fatalf("snapshot after expiry = %+v, %v; want expired with 2", snapshot, ok)
	}
	if _, err := b.Claim("s1", "p2"); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("claim after expiry error = %v, want ErrWindowClosed", err)
	}
	if again, err := b.ExpireWindow("s1"); err != nil || again != 0 {
		t.Fatalf("second expire = %d, %v; want 0, nil", again, err)
	}
}

func TestSettledAfterAllClaims(t *testing.T) {
	b := newBoard(boardConfig())
	setTick(t, b, 5)
	submitScore(t, b, "p1", 100)
	submitScore(t, b, "p2", 90)
	freezeBoard(t, b, "s1", 5)
	if _, err := b.Claim("s1", "p1"); err != nil {
		t.Fatalf("first claim failed: %v", err)
	}
	if _, err := b.Claim("s1", "p2"); err != nil {
		t.Fatalf("second claim failed: %v", err)
	}
	snapshot, ok := b.SnapshotOf("s1")
	if !ok || snapshot.State != impl.BoardSettled || snapshot.Claims != 2 {
		t.Fatalf("snapshot = %+v, %v; want settled with 2 claims", snapshot, ok)
	}
	if _, err := b.Claim("s1", "p1"); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("claim after settle error = %v, want ErrAlreadyClaimed", err)
	}
	setTick(t, b, 20)
	if count, err := b.ExpireWindow("s1"); err != nil || count != 0 {
		t.Fatalf("expire settled = %d, %v; want 0, nil", count, err)
	}
	if snapshot, _ := b.SnapshotOf("s1"); snapshot.State != impl.BoardSettled {
		t.Fatalf("settled snapshot changed to %q", snapshot.State)
	}
}

func TestConcurrentClaimSingleAward(t *testing.T) {
	b := newBoard(boardConfig())
	setTick(t, b, 1)
	submitScore(t, b, "p1", 100)
	freezeBoard(t, b, "s1", 1)
	const workers = 16
	var wg sync.WaitGroup
	records := make(chan impl.ClaimRecord, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			record, err := b.Claim("s1", "p1")
			records <- record
			errs <- err
		}()
	}
	wg.Wait()
	close(records)
	close(errs)
	success := 0
	claimed := 0
	for err := range errs {
		if err == nil {
			success++
			continue
		}
		if !errors.Is(err, impl.ErrAlreadyClaimed) {
			t.Fatalf("concurrent claim error = %v, want ErrAlreadyClaimed", err)
		}
	}
	for record := range records {
		if record.State == "claimed" && record.Coins == 100 {
			claimed++
		}
	}
	if success != 1 || claimed != 1 {
		t.Fatalf("concurrent success = %d, claimed records = %d; want 1 each", success, claimed)
	}
	snapshot, _ := b.SnapshotOf("s1")
	if snapshot.Claims != 1 {
		t.Fatalf("snapshot claims = %d, want 1", snapshot.Claims)
	}
}

func TestSnapshotRestoreKeepsFrozenBoardAndClaims(t *testing.T) {
	b := newBoard(boardConfig())
	setTick(t, b, 6)
	submitScore(t, b, "p1", 100)
	submitScore(t, b, "p2", 90)
	freezeBoard(t, b, "s1", 6)
	if _, err := b.Claim("s1", "p1"); err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBoard(boardConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if snapshot, ok := restored.SnapshotOf("s1"); !ok || snapshot.State != impl.BoardClaiming || snapshot.Claims != 1 {
		t.Fatalf("restored snapshot = %+v, %v", snapshot, ok)
	}
	if record, ok := restored.ClaimState("s1", "p1"); !ok || record.Coins != 100 {
		t.Fatalf("restored claim = %+v, %v; want 100 coins", record, ok)
	}
	if _, err := restored.Claim("s1", "p2"); err != nil {
		t.Fatalf("claim after restore failed: %v", err)
	}
	if info, ok := restored.RankOf("s1", "p1"); !ok || info.Rank != 1 {
		t.Fatalf("rank after restore = %+v, %v; want rank 1", info, ok)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.ClaimState("s1", "p2"); !ok {
		t.Fatalf("bad restore dropped claim records")
	}
}

func TestSnapshotStateAndUnknown(t *testing.T) {
	b := newBoard(boardConfig())
	if _, ok := b.SnapshotOf("missing"); ok {
		t.Fatalf("unknown snapshot resolved")
	}
	if _, ok := b.RankOf("missing", "p1"); ok {
		t.Fatalf("unknown snapshot rank resolved")
	}
	if _, ok := b.ClaimState("missing", "p1"); ok {
		t.Fatalf("unknown snapshot claim resolved")
	}
	if _, err := b.RewardOf("missing", "p1"); !errors.Is(err, impl.ErrSnapshotNotFound) {
		t.Fatalf("unknown reward error = %v, want ErrSnapshotNotFound", err)
	}
	if _, err := b.Claim("missing", "p1"); !errors.Is(err, impl.ErrSnapshotNotFound) {
		t.Fatalf("unknown claim error = %v, want ErrSnapshotNotFound", err)
	}
	if _, err := b.ExpireWindow("missing"); !errors.Is(err, impl.ErrSnapshotNotFound) {
		t.Fatalf("unknown expire error = %v, want ErrSnapshotNotFound", err)
	}
}

func TestAuditTrailRecordsFreezeAndClaim(t *testing.T) {
	b := newBoard(boardConfig())
	setTick(t, b, 1)
	submitScore(t, b, "p1", 100)
	freezeBoard(t, b, "s1", 1)
	if _, err := b.Claim("s1", "p1"); err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	events := b.Audit()
	if len(events) == 0 {
		t.Fatalf("audit trail is empty")
	}
	last := -1
	seenSnapshot := false
	for _, event := range events {
		if event.Seq <= last {
			t.Fatalf("audit seq not increasing: %+v", events)
		}
		last = event.Seq
		if event.Action == "" {
			t.Fatalf("audit event with empty action: %+v", event)
		}
		if event.SnapshotID == "s1" {
			seenSnapshot = true
		}
	}
	if !seenSnapshot {
		t.Fatalf("audit events carry no snapshot id: %+v", events)
	}
}
