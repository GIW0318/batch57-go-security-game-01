package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-game-dev-21"
)

func newScheduler(cfg impl.TurnConfig) *impl.TurnOrderScheduler {
	return impl.NewTurnOrderScheduler(cfg)
}

func addActor(t *testing.T, s *impl.TurnOrderScheduler, id string, speed int, tieKey string) impl.Actor {
	t.Helper()
	actor, err := s.AddActor(id, speed, tieKey)
	if err != nil {
		t.Fatalf("AddActor(%q, %d, %q) failed: %v", id, speed, tieKey, err)
	}
	return actor
}

func startRound(t *testing.T, s *impl.TurnOrderScheduler) impl.RoundState {
	t.Helper()
	state, err := s.StartRound()
	if err != nil {
		t.Fatalf("StartRound failed: %v", err)
	}
	return state
}

func slotIDs(order []impl.TurnSlot) []string {
	ids := make([]string, 0, len(order))
	for _, slot := range order {
		ids = append(ids, slot.ActorID)
	}
	return ids
}

func requireOrder(t *testing.T, got []impl.TurnSlot, want ...string) {
	t.Helper()
	ids := slotIDs(got)
	if len(ids) != len(want) {
		t.Fatalf("order = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("order = %v, want %v", ids, want)
		}
	}
}

func TestAddActorValidation(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 2, DelayQuota: 1, MaxInserts: 2})
	if got := s.Config(); got.MaxActors != 2 || got.DelayQuota != 1 || got.MaxInserts != 2 {
		t.Fatalf("Config() = %+v, want the configured limits", got)
	}
	if _, err := s.AddActor("  ", 10, "a"); !errors.Is(err, impl.ErrInvalidActor) {
		t.Fatalf("blank id error = %v, want ErrInvalidActor", err)
	}
	if _, err := s.AddActor("a", 0, "a"); !errors.Is(err, impl.ErrInvalidActor) {
		t.Fatalf("zero speed error = %v, want ErrInvalidActor", err)
	}
	if _, err := s.AddActor("a", 10, "  "); !errors.Is(err, impl.ErrInvalidActor) {
		t.Fatalf("blank tie key error = %v, want ErrInvalidActor", err)
	}
	actor := addActor(t, s, "a", 10, "tie-a")
	if actor.ID != "a" || actor.Speed != 10 || actor.TieKey != "tie-a" {
		t.Fatalf("actor = %+v, want a/10/tie-a", actor)
	}
	if _, err := s.AddActor("a", 20, "tie-b"); !errors.Is(err, impl.ErrActorExists) {
		t.Fatalf("duplicate actor error = %v, want ErrActorExists", err)
	}
	addActor(t, s, "b", 9, "tie-b")
	if _, err := s.AddActor("c", 8, "tie-c"); !errors.Is(err, impl.ErrActorLimit) {
		t.Fatalf("over limit error = %v, want ErrActorLimit", err)
	}
}

func TestStartRoundBuildsSpeedOrder(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2})
	addActor(t, s, "A", 90, "a")
	addActor(t, s, "B", 100, "b")
	addActor(t, s, "C", 90, "c")

	state := startRound(t, s)
	if state.Round != 1 || state.Cursor != 0 || state.Active != "B" || state.Closed {
		t.Fatalf("first round state = %+v, want round 1 active B", state)
	}
	requireOrder(t, state.Order, "B", "A", "C")
	for _, slot := range state.Order {
		if slot.Kind != impl.SlotBase {
			t.Fatalf("slot kind = %q, want base before any insert", slot.Kind)
		}
	}
	base := s.BaseOrder()
	if len(base) != 3 || base[0] != "B" || base[1] != "A" || base[2] != "C" {
		t.Fatalf("BaseOrder() = %v, want [B A C]", base)
	}
}

func TestSameSpeedStableAcrossRounds(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2})
	addActor(t, s, "B", 100, "y")
	addActor(t, s, "A", 100, "x")

	for round := 1; round <= 3; round++ {
		state := startRound(t, s)
		if state.Round != round {
			t.Fatalf("round = %d, want %d", state.Round, round)
		}
		requireOrder(t, state.Order, "A", "B")
		if _, err := s.EndRound(); err != nil {
			t.Fatalf("EndRound on round %d failed: %v", round, err)
		}
	}
}

func TestInsertKeepsBaseOrder(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2})
	addActor(t, s, "A", 100, "a")
	addActor(t, s, "B", 90, "b")
	addActor(t, s, "C", 80, "c")
	startRound(t, s)

	state, err := s.InsertAct("C")
	if err != nil {
		t.Fatalf("InsertAct(C) failed: %v", err)
	}
	requireOrder(t, state.Order, "A", "C", "B", "C")
	if state.Active != "A" || state.Cursor != 0 {
		t.Fatalf("state after insert = %+v, want cursor still on A", state)
	}
	base := s.BaseOrder()
	if len(base) != 3 || base[0] != "A" || base[1] != "B" || base[2] != "C" {
		t.Fatalf("BaseOrder() after insert = %v, want [A B C]", base)
	}

	if _, err := s.EndRound(); err != nil {
		t.Fatalf("EndRound failed: %v", err)
	}
	next := startRound(t, s)
	requireOrder(t, next.Order, "A", "B", "C")
	if base := s.BaseOrder(); len(base) != 3 || base[0] != "A" || base[1] != "B" || base[2] != "C" {
		t.Fatalf("next round BaseOrder() = %v, want [A B C]", base)
	}
}

func TestInsertOncePerActorPerRound(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 3})
	addActor(t, s, "A", 100, "a")
	addActor(t, s, "B", 90, "b")
	addActor(t, s, "C", 80, "c")
	startRound(t, s)

	if _, err := s.InsertAct("C"); err != nil {
		t.Fatalf("first InsertAct(C) failed: %v", err)
	}
	if _, err := s.InsertAct("C"); !errors.Is(err, impl.ErrInsertUsed) {
		t.Fatalf("second InsertAct(C) error = %v, want ErrInsertUsed", err)
	}
	if _, err := s.EndRound(); err != nil {
		t.Fatalf("EndRound failed: %v", err)
	}
	startRound(t, s)
	if _, err := s.InsertAct("C"); err != nil {
		t.Fatalf("InsertAct(C) in a new round failed: %v", err)
	}
}

func TestInsertUnknownActor(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2})
	addActor(t, s, "A", 100, "a")

	if _, err := s.InsertAct("A"); !errors.Is(err, impl.ErrNoOpenRound) {
		t.Fatalf("insert before round error = %v, want ErrNoOpenRound", err)
	}
	startRound(t, s)
	if _, err := s.InsertAct("ghost"); !errors.Is(err, impl.ErrActorNotFound) {
		t.Fatalf("insert unknown actor error = %v, want ErrActorNotFound", err)
	}
}

func TestInsertBudgetPerRound(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2})
	addActor(t, s, "A", 100, "a")
	addActor(t, s, "B", 90, "b")
	addActor(t, s, "C", 80, "c")
	startRound(t, s)

	if _, err := s.InsertAct("C"); err != nil {
		t.Fatalf("first insert failed: %v", err)
	}
	if _, err := s.InsertAct("B"); err != nil {
		t.Fatalf("second insert failed: %v", err)
	}
	if _, err := s.InsertAct("A"); !errors.Is(err, impl.ErrInsertLimit) {
		t.Fatalf("third insert error = %v, want ErrInsertLimit", err)
	}
}

func TestDelayMovesActiveToEnd(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2})
	addActor(t, s, "A", 100, "a")
	addActor(t, s, "B", 90, "b")
	addActor(t, s, "C", 80, "c")
	startRound(t, s)

	state, err := s.DelayAct("A")
	if err != nil {
		t.Fatalf("DelayAct(A) failed: %v", err)
	}
	requireOrder(t, state.Order, "B", "C", "A")
	if state.Order[2].Kind != impl.SlotDelayed {
		t.Fatalf("delayed slot kind = %q, want delayed", state.Order[2].Kind)
	}
	if state.Active != "B" || state.Cursor != 0 {
		t.Fatalf("state after delay = %+v, want active B", state)
	}
	if got := s.QuotaOf("A"); got != 0 {
		t.Fatalf("QuotaOf(A) = %d, want 0", got)
	}
	base := s.BaseOrder()
	if len(base) != 3 || base[0] != "A" {
		t.Fatalf("BaseOrder() after delay = %v, want A still first", base)
	}
}

func TestDelayQuotaExhausted(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2})
	addActor(t, s, "A", 100, "a")
	addActor(t, s, "B", 90, "b")
	addActor(t, s, "C", 80, "c")
	startRound(t, s)

	if _, err := s.DelayAct("A"); err != nil {
		t.Fatalf("first delay failed: %v", err)
	}
	if _, err := s.Advance(); err != nil {
		t.Fatalf("first advance failed: %v", err)
	}
	if _, err := s.Advance(); err != nil {
		t.Fatalf("second advance failed: %v", err)
	}
	if got := s.ActiveActor(); got != "A" {
		t.Fatalf("active after delay and two advances = %q, want A", got)
	}
	if _, err := s.DelayAct("A"); !errors.Is(err, impl.ErrDelayQuota) {
		t.Fatalf("second delay error = %v, want ErrDelayQuota", err)
	}
}

func TestDelayOnlyActiveActor(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2})
	addActor(t, s, "A", 100, "a")
	addActor(t, s, "B", 90, "b")

	if _, err := s.DelayAct("A"); !errors.Is(err, impl.ErrNoOpenRound) {
		t.Fatalf("delay before round error = %v, want ErrNoOpenRound", err)
	}
	startRound(t, s)
	if _, err := s.DelayAct("B"); !errors.Is(err, impl.ErrNotActive) {
		t.Fatalf("delay non-active error = %v, want ErrNotActive", err)
	}
	if _, err := s.DelayAct("ghost"); !errors.Is(err, impl.ErrActorNotFound) {
		t.Fatalf("delay unknown error = %v, want ErrActorNotFound", err)
	}
}

func TestAdvanceAndCloseRound(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2})
	addActor(t, s, "A", 100, "a")
	addActor(t, s, "B", 90, "b")
	addActor(t, s, "C", 80, "c")
	startRound(t, s)

	state, err := s.Advance()
	if err != nil || state.Active != "B" {
		t.Fatalf("advance to B = %+v, %v", state, err)
	}
	state, err = s.Advance()
	if err != nil || state.Active != "C" {
		t.Fatalf("advance to C = %+v, %v", state, err)
	}
	state, err = s.Advance()
	if err != nil || state.Active != "" || state.Cursor != 3 {
		t.Fatalf("advance past C = %+v, %v; want exhausted", state, err)
	}
	if _, err := s.Advance(); !errors.Is(err, impl.ErrRoundComplete) {
		t.Fatalf("advance on exhausted round error = %v, want ErrRoundComplete", err)
	}

	closed, err := s.EndRound()
	if err != nil {
		t.Fatalf("EndRound failed: %v", err)
	}
	if !closed.Closed || closed.Active != "" {
		t.Fatalf("closed state = %+v, want closed with no active actor", closed)
	}
	if _, err := s.EndRound(); !errors.Is(err, impl.ErrNoOpenRound) {
		t.Fatalf("second EndRound error = %v, want ErrNoOpenRound", err)
	}
	next := startRound(t, s)
	if next.Round != 2 || next.Active != "A" {
		t.Fatalf("next round = %+v, want round 2 active A", next)
	}
}

func TestStartRoundWhileOpenRejected(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2})
	addActor(t, s, "A", 100, "a")
	startRound(t, s)
	if _, err := s.StartRound(); !errors.Is(err, impl.ErrRoundOpen) {
		t.Fatalf("second StartRound error = %v, want ErrRoundOpen", err)
	}
}

func TestEndRoundWithoutOpenRejected(t *testing.T) {
	s := newScheduler(impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2})
	addActor(t, s, "A", 100, "a")
	if _, err := s.EndRound(); !errors.Is(err, impl.ErrNoOpenRound) {
		t.Fatalf("EndRound before start error = %v, want ErrNoOpenRound", err)
	}
}

func TestSnapshotRestoreMidRound(t *testing.T) {
	cfg := impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2}
	s := newScheduler(cfg)
	addActor(t, s, "A", 100, "a")
	addActor(t, s, "B", 90, "b")
	addActor(t, s, "C", 80, "c")
	startRound(t, s)
	if _, err := s.InsertAct("C"); err != nil {
		t.Fatalf("InsertAct(C) failed: %v", err)
	}
	if _, err := s.Advance(); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newScheduler(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	requireOrder(t, restored.CurrentOrder(), "A", "C", "B", "C")
	if got := restored.ActiveActor(); got != "C" {
		t.Fatalf("restored active = %q, want C", got)
	}
	if got := restored.QuotaOf("A"); got != 1 {
		t.Fatalf("restored quota of A = %d, want 1", got)
	}
	if _, err := restored.InsertAct("C"); !errors.Is(err, impl.ErrInsertUsed) {
		t.Fatalf("insert after restore error = %v, want ErrInsertUsed", err)
	}
	if base := restored.BaseOrder(); len(base) != 3 || base[0] != "A" || base[1] != "B" || base[2] != "C" {
		t.Fatalf("restored base order = %v, want [A B C]", base)
	}
	if _, err := restored.EndRound(); err != nil {
		t.Fatalf("EndRound after restore failed: %v", err)
	}
	next := startRound(t, restored)
	requireOrder(t, next.Order, "A", "B", "C")
}

func TestBadSnapshotRejected(t *testing.T) {
	cfg := impl.TurnConfig{MaxActors: 4, DelayQuota: 1, MaxInserts: 2}
	s := newScheduler(cfg)
	addActor(t, s, "A", 100, "a")
	addActor(t, s, "B", 90, "b")
	startRound(t, s)

	if err := s.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	if got := s.ActiveActor(); got != "A" {
		t.Fatalf("active after rejected restore = %q, want A", got)
	}
	if got := len(s.CurrentOrder()); got != 2 {
		t.Fatalf("order size after rejected restore = %d, want 2", got)
	}
}
