package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-20"
)

func arbiterConfig() impl.ThreatConfig {
	return impl.ThreatConfig{
		SwitchPercent:      110,
		MaxPlayersPerEnemy: 4,
		MaxEnemies:         4,
		MaxTauntTicks:      5,
		MaxThreatPerPlayer: 1000,
	}
}

func newArbiter(cfg impl.ThreatConfig) *impl.ThreatTableArbiter {
	return impl.NewThreatTableArbiter(cfg)
}

func mustEnemy(t *testing.T, a *impl.ThreatTableArbiter, enemyID string) impl.EnemyState {
	t.Helper()
	enemy, err := a.AddEnemy(enemyID)
	if err != nil {
		t.Fatalf("AddEnemy(%q) failed: %v", enemyID, err)
	}
	return enemy
}

func mustThreat(t *testing.T, a *impl.ThreatTableArbiter, enemyID, playerID string, amount int64) impl.ThreatRecord {
	t.Helper()
	rec, err := a.AddThreat(enemyID, playerID, amount)
	if err != nil {
		t.Fatalf("AddThreat(%q, %q, %d) failed: %v", enemyID, playerID, amount, err)
	}
	return rec
}

func mustSwitch(t *testing.T, a *impl.ThreatTableArbiter, enemyID string) impl.TargetChoice {
	t.Helper()
	choice, err := a.SwitchIfOver(enemyID)
	if err != nil {
		t.Fatalf("SwitchIfOver(%q) failed: %v", enemyID, err)
	}
	return choice
}

func TestAddEnemyAndThreatValidation(t *testing.T) {
	cfg := arbiterConfig()
	a := newArbiter(cfg)
	if got := a.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	if _, err := a.AddEnemy("  "); !errors.Is(err, impl.ErrInvalidEnemy) {
		t.Fatalf("blank enemy error = %v, want ErrInvalidEnemy", err)
	}
	enemy := mustEnemy(t, a, "e1")
	if enemy.ID != "e1" || enemy.PlayerCount != 0 || enemy.TargetID != "" {
		t.Fatalf("new enemy = %+v, want empty table", enemy)
	}
	if _, err := a.AddEnemy("e1"); !errors.Is(err, impl.ErrEnemyExists) {
		t.Fatalf("duplicate enemy error = %v, want ErrEnemyExists", err)
	}
	if _, err := a.AddThreat("e1", " ", 10); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank player error = %v, want ErrInvalidPlayer", err)
	}
	if _, err := a.AddThreat("e1", "p1", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero amount error = %v, want ErrInvalidAmount", err)
	}
	if _, err := a.AddThreat("e1", "p1", -5); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative amount error = %v, want ErrInvalidAmount", err)
	}
	if _, err := a.AddThreat("ghost", "p1", 10); !errors.Is(err, impl.ErrEnemyNotFound) {
		t.Fatalf("unknown enemy error = %v, want ErrEnemyNotFound", err)
	}
	rec := mustThreat(t, a, "e1", "p1", 10)
	if rec.Threat != 10 || rec.PlayerID != "p1" || rec.EnemyID != "e1" || rec.Dead {
		t.Fatalf("threat record = %+v, want 10 for p1", rec)
	}
	if _, ok := a.ThreatOf("e1", "p1"); !ok {
		t.Fatal("ThreatOf(e1, p1) not found")
	}
	if _, ok := a.ThreatOf("e1", "p2"); ok {
		t.Fatal("ThreatOf reported unknown player")
	}
	if _, ok := a.ThreatOf("ghost", "p1"); ok {
		t.Fatal("ThreatOf reported unknown enemy")
	}
}

func TestThreatClampAndTableOrder(t *testing.T) {
	cfg := arbiterConfig()
	cfg.MaxThreatPerPlayer = 150
	a := newArbiter(cfg)
	mustEnemy(t, a, "e1")
	mustThreat(t, a, "e1", "p1", 100)
	clamped := mustThreat(t, a, "e1", "p1", 80)
	if clamped.Threat != 150 {
		t.Fatalf("clamped threat = %d, want 150", clamped.Threat)
	}
	mustThreat(t, a, "e1", "p2", 50)
	mustThreat(t, a, "e1", "p3", 60)
	table := a.ThreatTable("e1")
	if len(table) != 3 {
		t.Fatalf("threat table = %+v, want three players", table)
	}
	if table[0].PlayerID != "p1" || table[0].Threat != 150 {
		t.Fatalf("table head = %+v, want p1 at 150", table[0])
	}
	if table[1].PlayerID != "p3" || table[2].PlayerID != "p2" {
		t.Fatalf("table order = %+v, want p1 p3 p2", table)
	}
	if got := a.ThreatTable("ghost"); len(got) != 0 {
		t.Fatalf("threat table of unknown enemy = %+v, want none", got)
	}
}

func TestPlayerLimitAndEnemyLimit(t *testing.T) {
	cfg := arbiterConfig()
	cfg.MaxPlayersPerEnemy = 2
	cfg.MaxEnemies = 1
	a := newArbiter(cfg)
	mustEnemy(t, a, "e1")
	if _, err := a.AddEnemy("e2"); !errors.Is(err, impl.ErrEnemyLimit) {
		t.Fatalf("enemy over limit error = %v, want ErrEnemyLimit", err)
	}
	mustThreat(t, a, "e1", "p1", 10)
	mustThreat(t, a, "e1", "p2", 20)
	if _, err := a.AddThreat("e1", "p3", 30); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("player over limit error = %v, want ErrPlayerLimit", err)
	}
	rec := mustThreat(t, a, "e1", "p1", 5)
	if rec.Threat != 15 {
		t.Fatalf("existing player threat = %d, want 15", rec.Threat)
	}
	if table := a.ThreatTable("e1"); len(table) != 2 {
		t.Fatalf("threat table = %+v, want two players", table)
	}
}

func TestFirstSwitchPicksHighest(t *testing.T) {
	a := newArbiter(arbiterConfig())
	mustEnemy(t, a, "e1")
	mustThreat(t, a, "e1", "p1", 100)
	mustThreat(t, a, "e1", "p2", 50)
	if _, ok := a.TopTarget("e1"); ok {
		t.Fatal("TopTarget reported a target before the first switch")
	}
	choice := mustSwitch(t, a, "e1")
	if choice.PlayerID != "p1" || choice.Reason != impl.TargetReasonInitial || choice.Tick != 0 {
		t.Fatalf("first switch = %+v, want p1 initial at tick 0", choice)
	}
	top, ok := a.TopTarget("e1")
	if !ok || top.PlayerID != "p1" || top.Reason != impl.TargetReasonCurrent {
		t.Fatalf("TopTarget = %+v, %v; want p1 current", top, ok)
	}
	history := a.TargetHistory("e1")
	if len(history) != 1 || history[0].From != "" || history[0].To != "p1" || history[0].Reason != impl.TargetReasonInitial {
		t.Fatalf("history = %+v, want one initial transition", history)
	}
}

func TestSwitchWithinThresholdKept(t *testing.T) {
	a := newArbiter(arbiterConfig())
	mustEnemy(t, a, "e1")
	mustThreat(t, a, "e1", "p1", 100)
	mustThreat(t, a, "e1", "p2", 50)
	mustSwitch(t, a, "e1")
	mustThreat(t, a, "e1", "p2", 55)
	choice := mustSwitch(t, a, "e1")
	if choice.PlayerID != "p1" || choice.Reason != impl.TargetReasonWithin {
		t.Fatalf("switch with 105 against 100 = %+v, want p1 kept within threshold", choice)
	}
	if history := a.TargetHistory("e1"); len(history) != 1 {
		t.Fatalf("history = %+v, want only the initial switch", history)
	}
	if top, ok := a.TopTarget("e1"); !ok || top.PlayerID != "p1" {
		t.Fatalf("TopTarget = %+v, %v; want p1", top, ok)
	}
}

func TestSwitchWhenThresholdExceeded(t *testing.T) {
	a := newArbiter(arbiterConfig())
	mustEnemy(t, a, "e1")
	mustThreat(t, a, "e1", "p1", 100)
	mustThreat(t, a, "e1", "p2", 50)
	mustSwitch(t, a, "e1")
	mustThreat(t, a, "e1", "p2", 55)
	mustSwitch(t, a, "e1")
	mustThreat(t, a, "e1", "p2", 10)
	choice := mustSwitch(t, a, "e1")
	if choice.PlayerID != "p2" || choice.Reason != impl.TargetReasonExceeded {
		t.Fatalf("switch with 115 against 100 = %+v, want p2 exceeded", choice)
	}
	history := a.TargetHistory("e1")
	if len(history) != 2 {
		t.Fatalf("history = %+v, want two transitions", history)
	}
	if history[1].From != "p1" || history[1].To != "p2" || history[1].Reason != impl.TargetReasonExceeded {
		t.Fatalf("second transition = %+v, want p1 to p2", history[1])
	}
}

func TestTauntForcesTarget(t *testing.T) {
	a := newArbiter(arbiterConfig())
	mustEnemy(t, a, "e1")
	mustThreat(t, a, "e1", "p1", 100)
	mustThreat(t, a, "e1", "p2", 10)
	mustSwitch(t, a, "e1")
	taunt, err := a.Taunt("e1", "p2", 3)
	if err != nil {
		t.Fatalf("Taunt failed: %v", err)
	}
	if !taunt.Active || taunt.PlayerID != "p2" || taunt.StartTick != 0 || taunt.ExpiresTick != 3 {
		t.Fatalf("taunt = %+v, want p2 from tick 0 to 3", taunt)
	}
	top, ok := a.TopTarget("e1")
	if !ok || top.PlayerID != "p2" || top.Reason != impl.TargetReasonTauntLocked {
		t.Fatalf("TopTarget during taunt = %+v, %v; want p2 locked", top, ok)
	}
	mustThreat(t, a, "e1", "p1", 500)
	choice := mustSwitch(t, a, "e1")
	if choice.PlayerID != "p2" || choice.Reason != impl.TargetReasonTauntLocked {
		t.Fatalf("switch during taunt = %+v, want p2 locked", choice)
	}
	history := a.TargetHistory("e1")
	if len(history) != 2 || history[1].Reason != impl.TargetReasonTauntApplied {
		t.Fatalf("history = %+v, want initial and taunt_applied only", history)
	}
	if table := a.ThreatTable("e1"); table[0].PlayerID != "p1" {
		t.Fatalf("threat table = %+v, want p1 still highest", table)
	}
}

func TestTauntRejectsSecondTaunt(t *testing.T) {
	a := newArbiter(arbiterConfig())
	mustEnemy(t, a, "e1")
	mustThreat(t, a, "e1", "p1", 100)
	mustThreat(t, a, "e1", "p2", 10)
	if _, err := a.Taunt("e1", "p2", 0); !errors.Is(err, impl.ErrTauntDuration) {
		t.Fatalf("zero duration error = %v, want ErrTauntDuration", err)
	}
	if _, err := a.Taunt("e1", "p2", 6); !errors.Is(err, impl.ErrTauntDuration) {
		t.Fatalf("oversized duration error = %v, want ErrTauntDuration", err)
	}
	if _, err := a.Taunt("e1", " ", 3); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank taunter error = %v, want ErrInvalidPlayer", err)
	}
	if _, err := a.Taunt("e1", "px", 3); !errors.Is(err, impl.ErrPlayerNotFound) {
		t.Fatalf("unknown taunter error = %v, want ErrPlayerNotFound", err)
	}
	if _, err := a.Taunt("ghost", "p2", 3); !errors.Is(err, impl.ErrEnemyNotFound) {
		t.Fatalf("unknown enemy error = %v, want ErrEnemyNotFound", err)
	}
	if _, err := a.Taunt("e1", "p2", 3); err != nil {
		t.Fatalf("first taunt failed: %v", err)
	}
	if _, err := a.Taunt("e1", "p1", 2); !errors.Is(err, impl.ErrTauntActive) {
		t.Fatalf("second taunt error = %v, want ErrTauntActive", err)
	}
	if _, err := a.AdvanceTick(3); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	if _, err := a.Taunt("e1", "p1", 2); err != nil {
		t.Fatalf("taunt after expiry failed: %v", err)
	}
}

func TestTauntExpiresReselectsOnce(t *testing.T) {
	a := newArbiter(arbiterConfig())
	mustEnemy(t, a, "e1")
	mustThreat(t, a, "e1", "p1", 100)
	mustThreat(t, a, "e1", "p2", 10)
	mustSwitch(t, a, "e1")
	if _, err := a.Taunt("e1", "p2", 3); err != nil {
		t.Fatalf("Taunt failed: %v", err)
	}
	changes, err := a.AdvanceTick(2)
	if err != nil || len(changes) != 0 {
		t.Fatalf("AdvanceTick(2) = %+v, %v; want no transitions", changes, err)
	}
	if a.CurrentTick() != 2 {
		t.Fatalf("tick = %d, want 2", a.CurrentTick())
	}
	if taunt, ok := a.TauntOf("e1"); !ok || !taunt.Active {
		t.Fatalf("taunt at tick 2 = %+v, %v; want still active", taunt, ok)
	}
	changes, err = a.AdvanceTick(1)
	if err != nil {
		t.Fatalf("AdvanceTick(1) failed: %v", err)
	}
	if len(changes) != 1 {
		t.Fatalf("expiry changes = %+v, want exactly one", changes)
	}
	change := changes[0]
	if change.From != "p2" || change.To != "p1" || change.Reason != impl.TargetReasonTauntExpired || change.Tick != 3 {
		t.Fatalf("expiry change = %+v, want p2 to p1 at tick 3", change)
	}
	if taunt, ok := a.TauntOf("e1"); !ok || taunt.Active {
		t.Fatalf("taunt after expiry = %+v, %v; want inactive", taunt, ok)
	}
	if changes, err := a.AdvanceTick(1); err != nil || len(changes) != 0 {
		t.Fatalf("AdvanceTick after expiry = %+v, %v; want no further transitions", changes, err)
	}
	if history := a.TargetHistory("e1"); len(history) != 3 {
		t.Fatalf("history = %+v, want three transitions", history)
	}
}

func TestAdvanceTickValidation(t *testing.T) {
	a := newArbiter(arbiterConfig())
	mustEnemy(t, a, "e1")
	if _, err := a.AdvanceTick(-1); !errors.Is(err, impl.ErrInvalidTicks) {
		t.Fatalf("negative tick error = %v, want ErrInvalidTicks", err)
	}
	if a.CurrentTick() != 0 {
		t.Fatalf("tick after rejected advance = %d, want 0", a.CurrentTick())
	}
	changes, err := a.AdvanceTick(0)
	if err != nil || len(changes) != 0 {
		t.Fatalf("AdvanceTick(0) = %+v, %v; want no changes", changes, err)
	}
	if _, err := a.AdvanceTick(3); err != nil {
		t.Fatalf("AdvanceTick(3) failed: %v", err)
	}
	if a.CurrentTick() != 3 {
		t.Fatalf("tick = %d, want 3", a.CurrentTick())
	}
}

func TestClearOnDeathClearsThreat(t *testing.T) {
	a := newArbiter(arbiterConfig())
	mustEnemy(t, a, "e1")
	mustThreat(t, a, "e1", "p1", 100)
	mustThreat(t, a, "e1", "p2", 50)
	mustThreat(t, a, "e1", "p3", 40)
	mustSwitch(t, a, "e1")
	dead, err := a.ClearOnDeath("e1", "p2")
	if err != nil {
		t.Fatalf("ClearOnDeath(p2) failed: %v", err)
	}
	if !dead.Dead || dead.Threat != 0 {
		t.Fatalf("dead record = %+v, want zeroed threat", dead)
	}
	if table := a.ThreatTable("e1"); len(table) != 2 || table[0].PlayerID != "p1" || table[1].PlayerID != "p3" {
		t.Fatalf("threat table after p2 death = %+v, want p1 and p3", table)
	}
	if top, ok := a.TopTarget("e1"); !ok || top.PlayerID != "p1" {
		t.Fatalf("TopTarget after non-target death = %+v, %v; want p1", top, ok)
	}
	if _, err := a.ClearOnDeath("e1", "p1"); err != nil {
		t.Fatalf("ClearOnDeath(p1) failed: %v", err)
	}
	if _, ok := a.TopTarget("e1"); ok {
		t.Fatal("TopTarget still reports a target after the target died")
	}
	history := a.TargetHistory("e1")
	if len(history) != 2 || history[1].Reason != impl.TargetReasonTargetDead || history[1].To != "" {
		t.Fatalf("history = %+v, want a target_dead transition", history)
	}
	choice := mustSwitch(t, a, "e1")
	if choice.PlayerID != "p3" || choice.Reason != impl.TargetReasonInitial {
		t.Fatalf("switch after target death = %+v, want p3 initial", choice)
	}
}

func TestClearOnDeathValidation(t *testing.T) {
	a := newArbiter(arbiterConfig())
	mustEnemy(t, a, "e1")
	mustThreat(t, a, "e1", "p1", 100)
	if _, err := a.ClearOnDeath("ghost", "p1"); !errors.Is(err, impl.ErrEnemyNotFound) {
		t.Fatalf("unknown enemy error = %v, want ErrEnemyNotFound", err)
	}
	if _, err := a.ClearOnDeath("e1", " "); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank player error = %v, want ErrInvalidPlayer", err)
	}
	if _, err := a.ClearOnDeath("e1", "px"); !errors.Is(err, impl.ErrPlayerNotFound) {
		t.Fatalf("unknown player error = %v, want ErrPlayerNotFound", err)
	}
	if _, err := a.ClearOnDeath("e1", "p1"); err != nil {
		t.Fatalf("first death failed: %v", err)
	}
	if _, err := a.ClearOnDeath("e1", "p1"); !errors.Is(err, impl.ErrPlayerDead) {
		t.Fatalf("second death error = %v, want ErrPlayerDead", err)
	}
	if _, err := a.AddThreat("e1", "p1", 10); !errors.Is(err, impl.ErrPlayerDead) {
		t.Fatalf("threat for dead player error = %v, want ErrPlayerDead", err)
	}
	if _, err := a.Taunt("e1", "p1", 2); !errors.Is(err, impl.ErrPlayerDead) {
		t.Fatalf("taunt by dead player error = %v, want ErrPlayerDead", err)
	}
}

func TestSnapshotRestoreKeepsTickAndTaunt(t *testing.T) {
	a := newArbiter(arbiterConfig())
	mustEnemy(t, a, "e1")
	mustThreat(t, a, "e1", "p1", 100)
	mustThreat(t, a, "e1", "p2", 10)
	mustSwitch(t, a, "e1")
	if _, err := a.Taunt("e1", "p2", 3); err != nil {
		t.Fatalf("Taunt failed: %v", err)
	}
	if _, err := a.AdvanceTick(1); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter(arbiterConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.CurrentTick() != 1 {
		t.Fatalf("restored tick = %d, want 1", restored.CurrentTick())
	}
	taunt, ok := restored.TauntOf("e1")
	if !ok || !taunt.Active || taunt.PlayerID != "p2" || taunt.ExpiresTick != 3 {
		t.Fatalf("restored taunt = %+v, %v", taunt, ok)
	}
	if rec, ok := restored.ThreatOf("e1", "p1"); !ok || rec.Threat != 100 {
		t.Fatalf("restored threat = %+v, %v; want 100", rec, ok)
	}
	if top, ok := restored.TopTarget("e1"); !ok || top.PlayerID != "p2" {
		t.Fatalf("restored TopTarget = %+v, %v; want p2", top, ok)
	}
	if err := restored.Restore([]byte("not json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.CurrentTick() != 1 {
		t.Fatalf("tick changed after malformed restore = %d, want 1", restored.CurrentTick())
	}
	changes, err := restored.AdvanceTick(2)
	if err != nil {
		t.Fatalf("AdvanceTick after restore failed: %v", err)
	}
	if len(changes) != 1 || changes[0].Reason != impl.TargetReasonTauntExpired || changes[0].To != "p1" {
		t.Fatalf("expiry after restore = %+v, want p2 to p1", changes)
	}
}

func TestConcurrentAddThreatAccumulates(t *testing.T) {
	a := newArbiter(arbiterConfig())
	mustEnemy(t, a, "e1")
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.AddThreat("e1", "p1", 10)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent AddThreat failed: %v", err)
		}
	}
	rec, ok := a.ThreatOf("e1", "p1")
	if !ok || rec.Threat != 240 {
		t.Fatalf("accumulated threat = %+v, %v; want 240", rec, ok)
	}
}

func TestTargetHistoryOrderedByTick(t *testing.T) {
	a := newArbiter(arbiterConfig())
	mustEnemy(t, a, "e1")
	mustThreat(t, a, "e1", "p1", 100)
	mustSwitch(t, a, "e1")
	mustThreat(t, a, "e1", "p2", 105)
	mustSwitch(t, a, "e1")
	mustThreat(t, a, "e1", "p2", 10)
	mustSwitch(t, a, "e1")
	if _, err := a.AdvanceTick(2); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	mustThreat(t, a, "e1", "p1", 500)
	mustSwitch(t, a, "e1")
	history := a.TargetHistory("e1")
	if len(history) != 3 {
		t.Fatalf("history = %+v, want three transitions", history)
	}
	if history[0].Tick != 0 || history[1].Tick != 0 || history[2].Tick != 2 {
		t.Fatalf("history ticks = [%d %d %d], want [0 0 2]", history[0].Tick, history[1].Tick, history[2].Tick)
	}
	if history[0].Reason != impl.TargetReasonInitial || history[1].Reason != impl.TargetReasonExceeded ||
		history[2].Reason != impl.TargetReasonExceeded {
		t.Fatalf("history reasons = %+v", history)
	}
	if history[2].From != "p2" || history[2].To != "p1" {
		t.Fatalf("last transition = %+v, want p2 to p1", history[2])
	}
}
