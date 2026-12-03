package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-08"
)

func newRotation() *impl.LootGuaranteeRotation {
	return impl.NewLootGuaranteeRotation(impl.RotationConfig{
		MaxPlayers:         8,
		MaxRounds:          16,
		GuaranteesPerRound: 4,
	})
}

func joinPlayer(t *testing.T, r *impl.LootGuaranteeRotation, playerID string) impl.Player {
	t.Helper()
	player, err := r.Join(playerID)
	if err != nil {
		t.Fatalf("Join(%q) failed: %v", playerID, err)
	}
	return player
}

func openRound(t *testing.T, r *impl.LootGuaranteeRotation, roundID string) impl.Round {
	t.Helper()
	round, err := r.OpenRound(roundID)
	if err != nil {
		t.Fatalf("OpenRound(%q) failed: %v", roundID, err)
	}
	return round
}

func assign(t *testing.T, r *impl.LootGuaranteeRotation, roundID, itemID string) impl.Grant {
	t.Helper()
	grant, err := r.AssignGuarantee(roundID, itemID)
	if err != nil {
		t.Fatalf("AssignGuarantee(%q, %q) failed: %v", roundID, itemID, err)
	}
	return grant
}

func requireRoundState(t *testing.T, r *impl.LootGuaranteeRotation, roundID string) impl.RotationState {
	t.Helper()
	state, ok := r.State(roundID)
	if !ok {
		t.Fatalf("State(%q) not found", roundID)
	}
	return state
}

func TestJoinValidationAndOrder(t *testing.T) {
	r := newRotation()
	if _, err := r.Join("   "); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank player error = %v, want ErrInvalidPlayer", err)
	}
	first := joinPlayer(t, r, "p-1")
	second := joinPlayer(t, r, "p-2")
	third := joinPlayer(t, r, "p-3")
	if first.JoinOrder != 1 || second.JoinOrder != 2 || third.JoinOrder != 3 {
		t.Fatalf("join order = %d %d %d, want 1 2 3", first.JoinOrder, second.JoinOrder, third.JoinOrder)
	}
	if first.State != impl.PlayerActive || first.GuaranteeCount != 0 {
		t.Fatalf("new player = %+v, want active with zero guarantees", first)
	}
	if _, err := r.Join("p-1"); !errors.Is(err, impl.ErrPlayerExists) {
		t.Fatalf("duplicate player error = %v, want ErrPlayerExists", err)
	}
	limited := impl.NewLootGuaranteeRotation(impl.RotationConfig{
		MaxPlayers: 2, MaxRounds: 4, GuaranteesPerRound: 1,
	})
	joinPlayer(t, limited, "a")
	joinPlayer(t, limited, "b")
	if _, err := limited.Join("c"); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("player over limit error = %v, want ErrPlayerLimit", err)
	}
}

func TestOpenRoundValidation(t *testing.T) {
	r := newRotation()
	if _, err := r.OpenRound("r-empty"); !errors.Is(err, impl.ErrRoundNoPlayers) {
		t.Fatalf("round without players error = %v, want ErrRoundNoPlayers", err)
	}
	joinPlayer(t, r, "p-1")
	if _, err := r.OpenRound(" "); !errors.Is(err, impl.ErrInvalidRound) {
		t.Fatalf("blank round error = %v, want ErrInvalidRound", err)
	}
	round := openRound(t, r, "r-1")
	if round.State != impl.RoundOpen || round.StartStep != 0 {
		t.Fatalf("new round = %+v, want open at step 0", round)
	}
	if _, err := r.OpenRound("r-1"); !errors.Is(err, impl.ErrRoundExists) {
		t.Fatalf("duplicate round error = %v, want ErrRoundExists", err)
	}
	capped := impl.NewLootGuaranteeRotation(impl.RotationConfig{
		MaxPlayers: 4, MaxRounds: 1, GuaranteesPerRound: 1,
	})
	joinPlayer(t, capped, "p-1")
	openRound(t, capped, "r-1")
	if _, err := capped.OpenRound("r-2"); !errors.Is(err, impl.ErrRoundLimit) {
		t.Fatalf("round over limit error = %v, want ErrRoundLimit", err)
	}
}

func TestRoundStateTransitions(t *testing.T) {
	r := newRotation()
	for _, id := range []string{"p-1", "p-2"} {
		joinPlayer(t, r, id)
	}
	openRound(t, r, "r-1")
	if state := requireRoundState(t, r, "r-1"); state.State != impl.RoundOpen {
		t.Fatalf("fresh round state = %q, want open", state.State)
	}
	assign(t, r, "r-1", "item-1")
	if state := requireRoundState(t, r, "r-1"); state.State != impl.RoundAssigning {
		t.Fatalf("round state after grant = %q, want assigning", state.State)
	}
	round, err := r.CloseRound("r-1")
	if err != nil {
		t.Fatalf("CloseRound(r-1) failed: %v", err)
	}
	if round.State != impl.RoundClosed {
		t.Fatalf("closed round = %+v, want closed", round)
	}
	if _, err := r.AssignGuarantee("r-1", "item-2"); !errors.Is(err, impl.ErrRoundState) {
		t.Fatalf("grant on closed round error = %v, want ErrRoundState", err)
	}
	if _, err := r.CloseRound("r-1"); !errors.Is(err, impl.ErrRoundState) {
		t.Fatalf("second close error = %v, want ErrRoundState", err)
	}
}

func TestGuaranteeRotationAcrossRounds(t *testing.T) {
	r := newRotation()
	for _, id := range []string{"p-1", "p-2", "p-3"} {
		joinPlayer(t, r, id)
	}
	want := []string{"p-1", "p-2", "p-3"}
	for i, roundID := range []string{"r-1", "r-2", "r-3"} {
		openRound(t, r, roundID)
		grant := assign(t, r, roundID, "item-"+roundID)
		if grant.PlayerID != want[i] {
			t.Fatalf("round %q owner = %q, want %q", roundID, grant.PlayerID, want[i])
		}
	}
	state := requireRoundState(t, r, "r-3")
	if state.Step != 3 {
		t.Fatalf("cursor step after three grants = %d, want 3", state.Step)
	}
	if state.NextPlayerID != "p-1" {
		t.Fatalf("next player after a full lap = %q, want p-1", state.NextPlayerID)
	}
}

func TestDuplicateItemCountedOnce(t *testing.T) {
	r := newRotation()
	for _, id := range []string{"p-1", "p-2", "p-3"} {
		joinPlayer(t, r, id)
	}
	openRound(t, r, "r-1")
	first := assign(t, r, "r-1", "item-x")
	if first.Status != impl.GrantGranted {
		t.Fatalf("first grant status = %q, want granted", first.Status)
	}
	second := assign(t, r, "r-1", "item-x")
	if second.Status != impl.GrantAlreadyCounted {
		t.Fatalf("second grant status = %q, want already_counted", second.Status)
	}
	if second.PlayerID != first.PlayerID || second.Seq != first.Seq {
		t.Fatalf("second grant = %+v, want the first grant owner and sequence", second)
	}
	if state := requireRoundState(t, r, "r-1"); state.Step != 1 || state.Grants != 1 {
		t.Fatalf("state after duplicate = %+v, want step 1 with one grant", state)
	}
	player, ok := r.PlayerOf(first.PlayerID)
	if !ok || player.GuaranteeCount != 1 {
		t.Fatalf("player after duplicate = %+v, %v; want one guarantee", player, ok)
	}
	openRound(t, r, "r-2")
	reissued := assign(t, r, "r-2", "item-x")
	if reissued.Status != impl.GrantGranted || reissued.PlayerID == first.PlayerID {
		t.Fatalf("same item in a new round = %+v, want a fresh grant to another player", reissued)
	}
}

func TestRoundBudgetLimit(t *testing.T) {
	r := impl.NewLootGuaranteeRotation(impl.RotationConfig{
		MaxPlayers: 4, MaxRounds: 4, GuaranteesPerRound: 2,
	})
	for _, id := range []string{"p-1", "p-2", "p-3"} {
		joinPlayer(t, r, id)
	}
	openRound(t, r, "r-1")
	assign(t, r, "r-1", "item-1")
	assign(t, r, "r-1", "item-2")
	if _, err := r.AssignGuarantee("r-1", "item-3"); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("grant over round budget error = %v, want ErrBudgetExhausted", err)
	}
	round, ok := r.RoundOf("r-1")
	if !ok || len(round.Grants) != 2 {
		t.Fatalf("round grants = %+v, %v; want exactly two", round, ok)
	}
}

func TestAdvanceCursorSkipsPosition(t *testing.T) {
	r := newRotation()
	for _, id := range []string{"p-1", "p-2", "p-3"} {
		joinPlayer(t, r, id)
	}
	openRound(t, r, "r-1")
	state, err := r.AdvanceCursor("r-1")
	if err != nil {
		t.Fatalf("AdvanceCursor(r-1) failed: %v", err)
	}
	if state.Step != 1 || state.NextPlayerID != "p-2" {
		t.Fatalf("state after advance = %+v, want step 1 with p-2 next", state)
	}
	grant := assign(t, r, "r-1", "item-1")
	if grant.PlayerID != "p-2" {
		t.Fatalf("owner after advance = %q, want p-2", grant.PlayerID)
	}
	if _, err := r.AdvanceCursor("r-missing"); !errors.Is(err, impl.ErrRoundNotFound) {
		t.Fatalf("advance on unknown round error = %v, want ErrRoundNotFound", err)
	}
}

func TestSuspendKeepsCountAndSkipsSlot(t *testing.T) {
	r := newRotation()
	for _, id := range []string{"p-1", "p-2", "p-3"} {
		joinPlayer(t, r, id)
	}
	openRound(t, r, "r-1")
	if grant := assign(t, r, "r-1", "item-1"); grant.PlayerID != "p-1" {
		t.Fatalf("first owner = %q, want p-1", grant.PlayerID)
	}
	suspended, err := r.SuspendPlayer("p-1")
	if err != nil {
		t.Fatalf("SuspendPlayer(p-1) failed: %v", err)
	}
	if suspended.State != impl.PlayerSuspended || suspended.GuaranteeCount != 1 {
		t.Fatalf("suspended player = %+v, want suspended with the old count", suspended)
	}
	openRound(t, r, "r-2")
	grant := assign(t, r, "r-2", "item-2")
	if grant.PlayerID != "p-2" {
		t.Fatalf("owner while p-1 is suspended = %q, want p-2", grant.PlayerID)
	}
	player, ok := r.PlayerOf("p-1")
	if !ok || player.GuaranteeCount != 1 {
		t.Fatalf("suspended player after another round = %+v, %v; want count kept", player, ok)
	}
}

func TestResumeReturnsToRing(t *testing.T) {
	r := newRotation()
	for _, id := range []string{"p-1", "p-2", "p-3"} {
		joinPlayer(t, r, id)
	}
	if _, err := r.SuspendPlayer("p-1"); err != nil {
		t.Fatalf("SuspendPlayer(p-1) failed: %v", err)
	}
	resumed, err := r.ResumePlayer("p-1")
	if err != nil {
		t.Fatalf("ResumePlayer(p-1) failed: %v", err)
	}
	if resumed.State != impl.PlayerActive {
		t.Fatalf("resumed player = %+v, want active", resumed)
	}
	openRound(t, r, "r-1")
	grant := assign(t, r, "r-1", "item-1")
	if grant.PlayerID != "p-1" {
		t.Fatalf("owner after resume = %q, want p-1", grant.PlayerID)
	}
}

func TestPlayerStateErrors(t *testing.T) {
	r := newRotation()
	if _, err := r.SuspendPlayer("p-x"); !errors.Is(err, impl.ErrPlayerNotFound) {
		t.Fatalf("suspend unknown player error = %v, want ErrPlayerNotFound", err)
	}
	joinPlayer(t, r, "p-1")
	if _, err := r.ResumePlayer("p-1"); !errors.Is(err, impl.ErrPlayerState) {
		t.Fatalf("resume active player error = %v, want ErrPlayerState", err)
	}
	if _, err := r.SuspendPlayer("p-1"); err != nil {
		t.Fatalf("SuspendPlayer(p-1) failed: %v", err)
	}
	if _, err := r.SuspendPlayer("p-1"); !errors.Is(err, impl.ErrPlayerState) {
		t.Fatalf("second suspend error = %v, want ErrPlayerState", err)
	}
	if _, err := r.ResumePlayer("p-x"); !errors.Is(err, impl.ErrPlayerNotFound) {
		t.Fatalf("resume unknown player error = %v, want ErrPlayerNotFound", err)
	}
}

func TestGuaranteeCountsAccumulate(t *testing.T) {
	r := newRotation()
	for _, id := range []string{"p-1", "p-2", "p-3"} {
		joinPlayer(t, r, id)
	}
	for _, roundID := range []string{"r-1", "r-2", "r-3", "r-4"} {
		openRound(t, r, roundID)
		assign(t, r, roundID, "item-"+roundID)
	}
	want := map[string]int{"p-1": 2, "p-2": 1, "p-3": 1}
	for id, count := range want {
		player, ok := r.PlayerOf(id)
		if !ok || player.GuaranteeCount != count {
			t.Fatalf("player %q guarantee count = %d, %v; want %d", id, player.GuaranteeCount, ok, count)
		}
	}
}

func TestConcurrentAssignUsesDistinctPlayers(t *testing.T) {
	r := impl.NewLootGuaranteeRotation(impl.RotationConfig{
		MaxPlayers: 3, MaxRounds: 2, GuaranteesPerRound: 3,
	})
	for _, id := range []string{"p-1", "p-2", "p-3"} {
		joinPlayer(t, r, id)
	}
	openRound(t, r, "r-1")
	items := []string{"item-1", "item-2", "item-3"}
	var wg sync.WaitGroup
	results := make(chan impl.Grant, len(items))
	errs := make(chan error, len(items))
	for _, item := range items {
		wg.Add(1)
		go func(itemID string) {
			defer wg.Done()
			grant, err := r.AssignGuarantee("r-1", itemID)
			results <- grant
			errs <- err
		}(item)
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent AssignGuarantee failed: %v", err)
		}
	}
	seen := make(map[string]bool)
	for grant := range results {
		if grant.Status != impl.GrantGranted {
			t.Fatalf("concurrent grant = %+v, want granted", grant)
		}
		if seen[grant.PlayerID] {
			t.Fatalf("player %q received two concurrent guarantees", grant.PlayerID)
		}
		seen[grant.PlayerID] = true
	}
	if len(seen) != 3 {
		t.Fatalf("distinct owners = %d, want 3", len(seen))
	}
	if state := requireRoundState(t, r, "r-1"); state.Step != 3 {
		t.Fatalf("cursor after concurrent grants = %d, want 3", state.Step)
	}
}

func TestCloseRoundRules(t *testing.T) {
	r := newRotation()
	joinPlayer(t, r, "p-1")
	if _, err := r.CloseRound("r-missing"); !errors.Is(err, impl.ErrRoundNotFound) {
		t.Fatalf("close unknown round error = %v, want ErrRoundNotFound", err)
	}
	openRound(t, r, "r-1")
	closed, err := r.CloseRound("r-1")
	if err != nil {
		t.Fatalf("CloseRound(r-1) failed: %v", err)
	}
	if closed.State != impl.RoundClosed || len(closed.Grants) != 0 {
		t.Fatalf("closed empty round = %+v, want closed without grants", closed)
	}
	stored, ok := r.RoundOf("r-1")
	if !ok || stored.State != impl.RoundClosed {
		t.Fatalf("stored round = %+v, %v; want closed", stored, ok)
	}
}

func TestLookups(t *testing.T) {
	r := newRotation()
	if _, ok := r.PlayerOf("p-x"); ok {
		t.Fatalf("PlayerOf(p-x) reported a player")
	}
	if _, ok := r.RoundOf("r-x"); ok {
		t.Fatalf("RoundOf(r-x) reported a round")
	}
	if _, ok := r.State("r-x"); ok {
		t.Fatalf("State(r-x) reported a round")
	}
	joinPlayer(t, r, "p-1")
	openRound(t, r, "r-1")
	state := requireRoundState(t, r, "r-1")
	if state.RoundID != "r-1" || state.Remaining != 4 || state.NextPlayerID != "p-1" {
		t.Fatalf("derived state = %+v, want r-1 with budget 4 and p-1 next", state)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := newRotation()
	for _, id := range []string{"p-1", "p-2", "p-3"} {
		joinPlayer(t, r, id)
	}
	for _, roundID := range []string{"r-1", "r-2"} {
		openRound(t, r, roundID)
		assign(t, r, roundID, "item-"+roundID)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewLootGuaranteeRotation(impl.RotationConfig{
		MaxPlayers: 1, MaxRounds: 1, GuaranteesPerRound: 1,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got.MaxPlayers != 8 || got.GuaranteesPerRound != 4 {
		t.Fatalf("restored config = %+v, want the snapshot limits", got)
	}
	openRound(t, restored, "r-3")
	grant := assign(t, restored, "r-3", "item-r-3")
	if grant.PlayerID != "p-3" {
		t.Fatalf("owner after restore = %q, want p-3", grant.PlayerID)
	}
	if player, ok := restored.PlayerOf("p-1"); !ok || player.GuaranteeCount != 1 {
		t.Fatalf("restored player = %+v, %v; want count 1", player, ok)
	}
	if err := restored.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if round, ok := restored.RoundOf("r-3"); !ok || len(round.Grants) != 1 {
		t.Fatalf("round after bad restore = %+v, %v; want the grant kept", round, ok)
	}
}
