package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-12"
)

func newSeasonResetter() *impl.SeasonBoardResetter {
	return impl.NewSeasonBoardResetter(impl.SeasonConfig{
		FloorScore: 1000,
		MaxPlayers: 4,
		MaxSeasons: 6,
	})
}

func mustOpenSeason(t *testing.T, r *impl.SeasonBoardResetter, seasonID string, tick int64) impl.SeasonRecord {
	t.Helper()
	record, err := r.OpenSeason(seasonID, tick)
	if err != nil {
		t.Fatalf("OpenSeason(%q, %d) failed: %v", seasonID, tick, err)
	}
	return record
}

func mustSubmitSeason(t *testing.T, r *impl.SeasonBoardResetter, seasonID, playerID string, score int64, tick int64) impl.ScoreRecord {
	t.Helper()
	record, err := r.SubmitScore(seasonID, playerID, score, tick)
	if err != nil {
		t.Fatalf("SubmitScore(%q, %q, %d, %d) failed: %v", seasonID, playerID, score, tick, err)
	}
	return record
}

func mustCloseSeason(t *testing.T, r *impl.SeasonBoardResetter, seasonID string, tick int64) impl.SeasonRecord {
	t.Helper()
	record, err := r.CloseSeason(seasonID, tick)
	if err != nil {
		t.Fatalf("CloseSeason(%q, %d) failed: %v", seasonID, tick, err)
	}
	return record
}

func mustFreezeBoard(t *testing.T, r *impl.SeasonBoardResetter, seasonID string, tick int64) impl.BoardSnapshot {
	t.Helper()
	snapshot, err := r.FreezeBoard(seasonID, tick)
	if err != nil {
		t.Fatalf("FreezeBoard(%q, %d) failed: %v", seasonID, tick, err)
	}
	return snapshot
}

func TestOpenSeasonValidation(t *testing.T) {
	r := newSeasonResetter()
	if _, err := r.OpenSeason("  ", 5); !errors.Is(err, impl.ErrInvalidSeason) {
		t.Fatalf("blank season error = %v, want ErrInvalidSeason", err)
	}
	season := mustOpenSeason(t, r, "s1", 5)
	if season.State != impl.SeasonActive || season.CreatedTick != 5 {
		t.Fatalf("opened season = %+v, want active created at 5", season)
	}
	if _, err := r.OpenSeason("s1", 6); !errors.Is(err, impl.ErrSeasonExists) {
		t.Fatalf("duplicate season error = %v, want ErrSeasonExists", err)
	}
	capped := impl.NewSeasonBoardResetter(impl.SeasonConfig{FloorScore: 1000, MaxPlayers: 4, MaxSeasons: 1})
	mustOpenSeason(t, capped, "only", 5)
	if _, err := capped.OpenSeason("second", 6); !errors.Is(err, impl.ErrSeasonLimit) {
		t.Fatalf("season over limit error = %v, want ErrSeasonLimit", err)
	}
}

func TestSubmitScoreValidation(t *testing.T) {
	r := newSeasonResetter()
	if _, err := r.SubmitScore("missing", "p1", 1500, 5); !errors.Is(err, impl.ErrSeasonNotFound) {
		t.Fatalf("unknown season error = %v, want ErrSeasonNotFound", err)
	}
	mustOpenSeason(t, r, "s1", 5)
	mustSubmitSeason(t, r, "s1", "p1", 1500, 10)
	if _, err := r.SubmitScore("s1", "p1", 1400, 9); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("regressed tick error = %v, want ErrTickRegression", err)
	}
	mustCloseSeason(t, r, "s1", 20)
	if _, err := r.SubmitScore("s1", "p1", 1600, 21); !errors.Is(err, impl.ErrSeasonClosed) {
		t.Fatalf("score after close error = %v, want ErrSeasonClosed", err)
	}
}

func TestSubmitScorePlayerLimits(t *testing.T) {
	r := impl.NewSeasonBoardResetter(impl.SeasonConfig{FloorScore: 1000, MaxPlayers: 2, MaxSeasons: 4})
	mustOpenSeason(t, r, "s1", 5)
	if _, err := r.SubmitScore("s1", "  ", 1500, 10); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank player error = %v, want ErrInvalidPlayer", err)
	}
	if _, err := r.SubmitScore("s1", "p1", -1, 10); !errors.Is(err, impl.ErrInvalidScore) {
		t.Fatalf("negative score error = %v, want ErrInvalidScore", err)
	}
	mustSubmitSeason(t, r, "s1", "p1", 1500, 10)
	mustSubmitSeason(t, r, "s1", "p2", 1400, 11)
	if _, err := r.SubmitScore("s1", "p3", 1300, 12); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("player over limit error = %v, want ErrPlayerLimit", err)
	}
}

func TestSubmitScoreLastWriteWins(t *testing.T) {
	r := newSeasonResetter()
	mustOpenSeason(t, r, "s1", 5)
	mustSubmitSeason(t, r, "s1", "p1", 1200, 10)
	record := mustSubmitSeason(t, r, "s1", "p1", 1250, 11)
	if record.Score != 1250 {
		t.Fatalf("overwritten score = %d, want 1250", record.Score)
	}
}

func TestCloseSeasonIdempotent(t *testing.T) {
	r := newSeasonResetter()
	mustOpenSeason(t, r, "s1", 5)
	first := mustCloseSeason(t, r, "s1", 20)
	if first.State != impl.SeasonClosed || first.ClosedTick != 20 {
		t.Fatalf("closed season = %+v, want closed at 20", first)
	}
	second := mustCloseSeason(t, r, "s1", 99)
	if second.ClosedTick != 20 || second.State != impl.SeasonClosed {
		t.Fatalf("second close = %+v, want closed at 20", second)
	}
	if _, err := r.CloseSeason("missing", 20); !errors.Is(err, impl.ErrSeasonNotFound) {
		t.Fatalf("unknown season close error = %v, want ErrSeasonNotFound", err)
	}
}

func TestConcurrentCloseSingleTransition(t *testing.T) {
	r := newSeasonResetter()
	mustOpenSeason(t, r, "s1", 5)
	mustSubmitSeason(t, r, "s1", "p1", 1500, 10)
	const workers = 8
	var wg sync.WaitGroup
	records := make([]impl.SeasonRecord, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			records[index], errs[index] = r.CloseSeason("s1", 20)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent close failed: %v", errs[i])
		}
		if records[i].State != impl.SeasonClosed || records[i].ClosedTick != 20 {
			t.Fatalf("close record %d = %+v, want closed at 20", i, records[i])
		}
	}
	if _, err := r.SubmitScore("s1", "p1", 1600, 21); !errors.Is(err, impl.ErrSeasonClosed) {
		t.Fatalf("score after concurrent close error = %v, want ErrSeasonClosed", err)
	}
}

func TestFreezeRequiresClosed(t *testing.T) {
	r := newSeasonResetter()
	mustOpenSeason(t, r, "s1", 5)
	if _, err := r.FreezeBoard("s1", 10); !errors.Is(err, impl.ErrNotClosed) {
		t.Fatalf("freeze active season error = %v, want ErrNotClosed", err)
	}
	if _, err := r.FreezeBoard("missing", 10); !errors.Is(err, impl.ErrSeasonNotFound) {
		t.Fatalf("freeze unknown season error = %v, want ErrSeasonNotFound", err)
	}
}

func TestFreezeBoardDeterministic(t *testing.T) {
	r := newSeasonResetter()
	mustOpenSeason(t, r, "s1", 5)
	mustSubmitSeason(t, r, "s1", "p2", 1500, 10)
	mustSubmitSeason(t, r, "s1", "p1", 1700, 11)
	mustSubmitSeason(t, r, "s1", "p3", 1300, 12)
	mustCloseSeason(t, r, "s1", 20)
	first := mustFreezeBoard(t, r, "s1", 30)
	if first.SeasonID != "s1" || first.SnapshotID == "" || first.Tick != 30 {
		t.Fatalf("frozen snapshot = %+v, want s1 with id at tick 30", first)
	}
	if len(first.Rows) != 3 {
		t.Fatalf("frozen rows = %+v, want three", first.Rows)
	}
	second := mustFreezeBoard(t, r, "s1", 40)
	if second.SnapshotID != first.SnapshotID || second.Tick != 30 {
		t.Fatalf("second freeze = %+v, want same snapshot as %+v", second, first)
	}
	rows, err := r.RankTies("s1")
	if err != nil {
		t.Fatalf("RankTies(s1) failed: %v", err)
	}
	if len(rows) != 3 || rows[0].PlayerID != "p1" || rows[1].PlayerID != "p2" {
		t.Fatalf("ranked rows = %+v, want p1 then p2 then p3", rows)
	}
}

func TestRankTiesCompetitionRank(t *testing.T) {
	r := newSeasonResetter()
	mustOpenSeason(t, r, "s1", 5)
	mustSubmitSeason(t, r, "s1", "p2", 1500, 10)
	mustSubmitSeason(t, r, "s1", "p1", 1500, 11)
	mustSubmitSeason(t, r, "s1", "p3", 1400, 12)
	mustCloseSeason(t, r, "s1", 20)
	mustFreezeBoard(t, r, "s1", 30)
	rows, err := r.RankTies("s1")
	if err != nil {
		t.Fatalf("RankTies(s1) failed: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %+v, want three", rows)
	}
	if rows[0].PlayerID != "p1" || rows[0].Rank != 1 || rows[0].Score != 1500 {
		t.Fatalf("first row = %+v, want p1 rank 1 score 1500", rows[0])
	}
	if rows[1].PlayerID != "p2" || rows[1].Rank != 1 {
		t.Fatalf("second row = %+v, want p2 rank 1", rows[1])
	}
	if rows[2].PlayerID != "p3" || rows[2].Rank != 3 {
		t.Fatalf("third row = %+v, want p3 rank 3", rows[2])
	}
}

func TestCarryScoreConversion(t *testing.T) {
	r := newSeasonResetter()
	mustOpenSeason(t, r, "s1", 5)
	mustSubmitSeason(t, r, "s1", "p1", 2400, 10)
	mustSubmitSeason(t, r, "s1", "p2", 1800, 11)
	mustCloseSeason(t, r, "s1", 20)
	if _, err := r.CarryScore("s1", "p1"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("carry before freeze error = %v, want ErrNotFrozen", err)
	}
	mustFreezeBoard(t, r, "s1", 30)
	high, err := r.CarryScore("s1", "p1")
	if err != nil {
		t.Fatalf("CarryScore(s1, p1) failed: %v", err)
	}
	if high.PreviousScore != 2400 || high.NextScore != 1700 {
		t.Fatalf("carry p1 = %+v, want 2400 -> 1700", high)
	}
	mid, err := r.CarryScore("s1", "p2")
	if err != nil {
		t.Fatalf("CarryScore(s1, p2) failed: %v", err)
	}
	if mid.NextScore != 1400 {
		t.Fatalf("carry p2 = %+v, want 1400", mid)
	}
	if _, err := r.CarryScore("s1", "p9"); !errors.Is(err, impl.ErrPlayerNotFound) {
		t.Fatalf("carry unknown player error = %v, want ErrPlayerNotFound", err)
	}
}

func TestResetCreatesNextSeason(t *testing.T) {
	r := newSeasonResetter()
	mustOpenSeason(t, r, "s1", 5)
	mustSubmitSeason(t, r, "s1", "p1", 2400, 10)
	mustSubmitSeason(t, r, "s1", "p2", 1800, 11)
	mustCloseSeason(t, r, "s1", 20)
	mustFreezeBoard(t, r, "s1", 30)
	next, err := r.ResetSeason("s1", "s2", 40)
	if err != nil {
		t.Fatalf("ResetSeason(s1, s2) failed: %v", err)
	}
	if next.SeasonID != "s2" || next.State != impl.SeasonActive {
		t.Fatalf("next season = %+v, want active s2", next)
	}
	old, ok := r.SeasonView("s1")
	if !ok || old.State != impl.SeasonReset || old.NextSeasonID != "s2" {
		t.Fatalf("old season = %+v, %v; want reset with next s2", old, ok)
	}
	mustCloseSeason(t, r, "s2", 50)
	mustFreezeBoard(t, r, "s2", 60)
	rows, err := r.RankTies("s2")
	if err != nil {
		t.Fatalf("RankTies(s2) failed: %v", err)
	}
	if len(rows) != 2 || rows[0].PlayerID != "p1" || rows[0].Score != 1700 || rows[1].Score != 1400 {
		t.Fatalf("next season rows = %+v, want p1 1700 and p2 1400", rows)
	}
}

func TestResetIdempotent(t *testing.T) {
	r := newSeasonResetter()
	mustOpenSeason(t, r, "s1", 5)
	mustSubmitSeason(t, r, "s1", "p1", 2400, 10)
	mustCloseSeason(t, r, "s1", 20)
	mustFreezeBoard(t, r, "s1", 30)
	if _, err := r.ResetSeason("s1", "s2", 40); err != nil {
		t.Fatalf("first reset failed: %v", err)
	}
	again, err := r.ResetSeason("s1", "s2", 50)
	if err != nil {
		t.Fatalf("second reset failed: %v", err)
	}
	if again.SeasonID != "s2" || again.State != impl.SeasonActive {
		t.Fatalf("second reset result = %+v, want active s2", again)
	}
	if _, err := r.ResetSeason("s1", "s3", 60); !errors.Is(err, impl.ErrSeasonState) {
		t.Fatalf("reset with different next error = %v, want ErrSeasonState", err)
	}
	mustCloseSeason(t, r, "s2", 70)
	mustFreezeBoard(t, r, "s2", 80)
	rows, err := r.RankTies("s2")
	if err != nil {
		t.Fatalf("RankTies(s2) failed: %v", err)
	}
	if len(rows) != 1 || rows[0].Score != 1700 {
		t.Fatalf("next season rows after repeat reset = %+v, want 1700", rows)
	}
}

func TestResetValidation(t *testing.T) {
	r := newSeasonResetter()
	mustOpenSeason(t, r, "s1", 5)
	if _, err := r.ResetSeason("s1", "s2", 10); !errors.Is(err, impl.ErrSeasonState) {
		t.Fatalf("reset active season error = %v, want ErrSeasonState", err)
	}
	mustSubmitSeason(t, r, "s1", "p1", 2400, 11)
	mustCloseSeason(t, r, "s1", 20)
	if _, err := r.ResetSeason("s1", "s2", 30); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("reset without freeze error = %v, want ErrNotFrozen", err)
	}
	mustFreezeBoard(t, r, "s1", 40)
	mustOpenSeason(t, r, "s3", 45)
	if _, err := r.ResetSeason("s1", "s3", 50); !errors.Is(err, impl.ErrSeasonExists) {
		t.Fatalf("reset onto existing season error = %v, want ErrSeasonExists", err)
	}
	if _, err := r.ResetSeason("s1", "  ", 50); !errors.Is(err, impl.ErrInvalidSeason) {
		t.Fatalf("reset with blank next error = %v, want ErrInvalidSeason", err)
	}
	if _, err := r.ResetSeason("s1", "s1", 50); !errors.Is(err, impl.ErrInvalidSeason) {
		t.Fatalf("reset onto itself error = %v, want ErrInvalidSeason", err)
	}
}

func TestSeasonViewStates(t *testing.T) {
	r := newSeasonResetter()
	mustOpenSeason(t, r, "s1", 5)
	view, ok := r.SeasonView("s1")
	if !ok || view.State != impl.SeasonActive || view.PlayerCount != 0 {
		t.Fatalf("active view = %+v, %v; want active with no players", view, ok)
	}
	mustSubmitSeason(t, r, "s1", "p1", 1500, 10)
	mustSubmitSeason(t, r, "s1", "p2", 1400, 11)
	view, ok = r.SeasonView("s1")
	if !ok || view.PlayerCount != 2 {
		t.Fatalf("view after writes = %+v, want two players", view)
	}
	mustCloseSeason(t, r, "s1", 20)
	view, ok = r.SeasonView("s1")
	if !ok || view.State != impl.SeasonClosed || view.ClosedTick != 20 {
		t.Fatalf("closed view = %+v, %v; want closed at 20", view, ok)
	}
	mustFreezeBoard(t, r, "s1", 30)
	if _, err := r.ResetSeason("s1", "s2", 40); err != nil {
		t.Fatalf("ResetSeason(s1, s2) failed: %v", err)
	}
	view, ok = r.SeasonView("s1")
	if !ok || view.State != impl.SeasonReset || view.NextSeasonID != "s2" || view.SnapshotID == "" {
		t.Fatalf("reset view = %+v, %v; want reset with next s2", view, ok)
	}
	if _, ok := r.SeasonView("missing"); ok {
		t.Fatalf("unknown season view reported found")
	}
}

func TestSnapshotRestoreKeepsSeasons(t *testing.T) {
	cfg := impl.SeasonConfig{FloorScore: 1000, MaxPlayers: 4, MaxSeasons: 6}
	r := impl.NewSeasonBoardResetter(cfg)
	mustOpenSeason(t, r, "s1", 5)
	mustSubmitSeason(t, r, "s1", "p1", 2400, 10)
	mustSubmitSeason(t, r, "s1", "p2", 1800, 11)
	mustCloseSeason(t, r, "s1", 20)
	mustFreezeBoard(t, r, "s1", 30)
	if _, err := r.ResetSeason("s1", "s2", 40); err != nil {
		t.Fatalf("ResetSeason(s1, s2) failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSeasonBoardResetter(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	old, ok := restored.SeasonView("s1")
	if !ok || old.State != impl.SeasonReset {
		t.Fatalf("restored old season = %+v, %v; want reset", old, ok)
	}
	next, ok := restored.SeasonView("s2")
	if !ok || next.State != impl.SeasonActive {
		t.Fatalf("restored next season = %+v, %v; want active", next, ok)
	}
	rows, err := restored.RankTies("s1")
	if err != nil {
		t.Fatalf("restored RankTies(s1) failed: %v", err)
	}
	if len(rows) != 2 || rows[0].Score != 2400 || rows[1].Score != 1800 {
		t.Fatalf("restored rows = %+v, want 2400 and 1800", rows)
	}
	if _, err := restored.SubmitScore("s1", "p1", 2600, 50); !errors.Is(err, impl.ErrSeasonClosed) {
		t.Fatalf("score on restored reset season error = %v, want ErrSeasonClosed", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if old, ok := restored.SeasonView("s1"); !ok || old.State != impl.SeasonReset {
		t.Fatalf("old season after bad restore = %+v, %v; want reset", old, ok)
	}
}
