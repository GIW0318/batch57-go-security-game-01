package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-28"
)

func newDirector(t *testing.T) *impl.SpawnBudgetDirector {
	t.Helper()
	d := impl.NewSpawnBudgetDirector(impl.SpawnConfig{
		MaxZones:    8,
		DeferredCap: 32,
		MaxCount:    8,
	})
	if _, err := d.BeginTick(1); err != nil {
		t.Fatalf("BeginTick(1) failed: %v", err)
	}
	return d
}

func addZone(t *testing.T, d *impl.SpawnBudgetDirector, zoneID string, aliveCap, waveBudget int) impl.ZoneState {
	t.Helper()
	zone, err := d.RegisterZone(zoneID, aliveCap, waveBudget)
	if err != nil {
		t.Fatalf("RegisterZone(%q, %d, %d) failed: %v", zoneID, aliveCap, waveBudget, err)
	}
	return zone
}

func admit(t *testing.T, d *impl.SpawnBudgetDirector, req impl.SpawnRequest) impl.SpawnResult {
	t.Helper()
	res, err := d.Admit(req)
	if err != nil {
		t.Fatalf("Admit(%+v) failed: %v", req, err)
	}
	return res
}

func zoneOf(t *testing.T, d *impl.SpawnBudgetDirector, zoneID string) impl.ZoneState {
	t.Helper()
	zone, ok := d.ZoneStateOf(zoneID)
	if !ok {
		t.Fatalf("ZoneStateOf(%q) not found", zoneID)
	}
	return zone
}

func TestRegisterZoneValidatesInputs(t *testing.T) {
	d := newDirector(t)
	if _, err := d.RegisterZone("  ", 4, 10); !errors.Is(err, impl.ErrInvalidZone) {
		t.Fatalf("blank zone error = %v, want ErrInvalidZone", err)
	}
	if _, err := d.RegisterZone("z", 0, 10); !errors.Is(err, impl.ErrInvalidZone) {
		t.Fatalf("zero cap error = %v, want ErrInvalidZone", err)
	}
	if _, err := d.RegisterZone("z", 4, -1); !errors.Is(err, impl.ErrInvalidZone) {
		t.Fatalf("negative budget error = %v, want ErrInvalidZone", err)
	}
	zone := addZone(t, d, "z", 4, 10)
	if zone.Alive != 0 || zone.BudgetLeft != 10 || zone.Saturated {
		t.Fatalf("new zone = %+v, want empty with full budget", zone)
	}
	if _, err := d.RegisterZone("z", 4, 10); !errors.Is(err, impl.ErrZoneExists) {
		t.Fatalf("duplicate zone error = %v, want ErrZoneExists", err)
	}
	for i := 0; i < 7; i++ {
		addZone(t, d, fmt.Sprintf("extra-%d", i), 1, 1)
	}
	if _, err := d.RegisterZone("overflow", 1, 1); !errors.Is(err, impl.ErrZoneLimit) {
		t.Fatalf("zone over limit error = %v, want ErrZoneLimit", err)
	}
}

func TestBeginTickAdvancesAndResetsBudget(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z", 4, 10)
	admit(t, d, impl.SpawnRequest{RequestID: "r-1", ZoneID: "z", Priority: impl.PriorityElite, Count: 2})
	zone := zoneOf(t, d, "z")
	if zone.BudgetUsed != 6 || zone.BudgetLeft != 4 || zone.Alive != 2 {
		t.Fatalf("zone after elite spawn = %+v, want used 6 left 4 alive 2", zone)
	}
	if _, err := d.BeginTick(1); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("same tick error = %v, want ErrTickOrder", err)
	}
	if _, err := d.BeginTick(0); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("lower tick error = %v, want ErrTickOrder", err)
	}
	states, err := d.BeginTick(2)
	if err != nil {
		t.Fatalf("BeginTick(2) failed: %v", err)
	}
	if len(states) != 1 || states[0].BudgetLeft != 10 || states[0].BudgetUsed != 0 || states[0].Alive != 2 {
		t.Fatalf("tick states = %+v, want budget reset with alive kept", states)
	}
}

func TestAdmitValidatesAndConsumesBudget(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z", 5, 10)

	if _, err := d.Admit(impl.SpawnRequest{RequestID: " ", ZoneID: "z", Priority: impl.PriorityNormal, Count: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := d.Admit(impl.SpawnRequest{RequestID: "r-0", ZoneID: "z", Priority: 4, Count: 1}); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("bad priority error = %v, want ErrInvalidPriority", err)
	}
	if _, err := d.Admit(impl.SpawnRequest{RequestID: "r-0", ZoneID: "z", Priority: impl.PriorityNormal, Count: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero count error = %v, want ErrInvalidRequest", err)
	}
	if _, err := d.Admit(impl.SpawnRequest{RequestID: "r-0", ZoneID: "z", Priority: impl.PriorityNormal, Count: 9}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("oversized count error = %v, want ErrInvalidRequest", err)
	}

	first := admit(t, d, impl.SpawnRequest{RequestID: "r-1", ZoneID: "z", Priority: impl.PriorityNormal, Count: 2})
	if first.Outcome != impl.OutcomeSpawned || first.Granted != 2 || first.Downgraded {
		t.Fatalf("normal admit = %+v, want spawned 2 without downgrade", first)
	}
	zone := zoneOf(t, d, "z")
	if zone.Alive != 2 || zone.BudgetUsed != 2 || zone.BudgetLeft != 8 {
		t.Fatalf("zone after normal admit = %+v, want alive 2 used 2 left 8", zone)
	}
	second := admit(t, d, impl.SpawnRequest{RequestID: "r-2", ZoneID: "z", Priority: impl.PriorityElite, Count: 2})
	if second.Outcome != impl.OutcomeSpawned || second.Granted != 2 || second.Seq <= first.Seq {
		t.Fatalf("elite admit = %+v, want spawned 2 with later sequence", second)
	}
	zone = zoneOf(t, d, "z")
	if zone.Alive != 4 || zone.BudgetUsed != 8 || zone.BudgetLeft != 2 {
		t.Fatalf("zone after elite admit = %+v, want alive 4 used 8 left 2", zone)
	}
	if _, err := d.Admit(impl.SpawnRequest{RequestID: "r-1", ZoneID: "z", Priority: impl.PriorityNormal, Count: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate request id error = %v, want ErrInvalidRequest", err)
	}
}

func TestAdmitDowngradesWhenBudgetShort(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z", 5, 3)
	res := admit(t, d, impl.SpawnRequest{RequestID: "elite", ZoneID: "z", Priority: impl.PriorityElite, Count: 2})
	if !res.Downgraded || res.Priority != impl.PriorityNormal || res.Granted != 2 {
		t.Fatalf("downgraded admit = %+v, want two normal units", res)
	}
	if res.Reason != impl.ReasonBudgetShort {
		t.Fatalf("downgrade reason = %q, want %q", res.Reason, impl.ReasonBudgetShort)
	}
	zone := zoneOf(t, d, "z")
	if zone.BudgetLeft != 1 || zone.Alive != 2 {
		t.Fatalf("zone after downgrade = %+v, want left 1 alive 2", zone)
	}
	partial := admit(t, d, impl.SpawnRequest{RequestID: "elite-2", ZoneID: "z", Priority: impl.PriorityVeteran, Count: 2})
	if partial.Granted != 1 || !partial.Downgraded {
		t.Fatalf("partial admit = %+v, want one unit granted", partial)
	}
	if zone := zoneOf(t, d, "z"); zone.BudgetLeft != 0 {
		t.Fatalf("budget left after partial admit = %d, want 0", zone.BudgetLeft)
	}
}

func TestAdmitRejectsExhaustedBudget(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z", 5, 2)
	admit(t, d, impl.SpawnRequest{RequestID: "r-1", ZoneID: "z", Priority: impl.PriorityNormal, Count: 2})
	if _, err := d.Admit(impl.SpawnRequest{RequestID: "r-2", ZoneID: "z", Priority: impl.PriorityElite, Count: 1}); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("exhausted budget error = %v, want ErrBudgetExhausted", err)
	}
	zone := zoneOf(t, d, "z")
	if zone.Alive != 2 || zone.BudgetLeft != 0 {
		t.Fatalf("zone after rejection = %+v, want unchanged alive 2 at zero budget", zone)
	}
	if got := d.Deferred("z"); len(got) != 0 {
		t.Fatalf("deferred after budget rejection = %+v, want none", got)
	}
}

func TestAdmitDefersWhenAliveIsFull(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z", 2, 10)
	admit(t, d, impl.SpawnRequest{RequestID: "r-1", ZoneID: "z", Priority: impl.PriorityNormal, Count: 2})
	res := admit(t, d, impl.SpawnRequest{RequestID: "r-2", ZoneID: "z", Priority: impl.PriorityElite, Count: 1})
	if res.Outcome != impl.OutcomeDeferred || res.Reason != impl.ReasonAliveFull {
		t.Fatalf("full zone admit = %+v, want deferred with alive_full", res)
	}
	if res.Seq == 0 || res.Tick != 1 {
		t.Fatalf("deferred result = %+v, want sequence and tick filled", res)
	}
	zone := zoneOf(t, d, "z")
	if zone.Alive != 2 || zone.BudgetLeft != 8 || zone.Deferred != 1 {
		t.Fatalf("zone after defer = %+v, want alive 2 left 8 deferred 1", zone)
	}
}

func TestDeferredOrderAndPersistence(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z", 1, 30)
	admit(t, d, impl.SpawnRequest{RequestID: "base", ZoneID: "z", Priority: impl.PriorityNormal, Count: 1})
	admit(t, d, impl.SpawnRequest{RequestID: "a", ZoneID: "z", Priority: impl.PriorityNormal, Count: 1})
	admit(t, d, impl.SpawnRequest{RequestID: "b", ZoneID: "z", Priority: impl.PriorityElite, Count: 1})
	admit(t, d, impl.SpawnRequest{RequestID: "c", ZoneID: "z", Priority: impl.PriorityVeteran, Count: 1})

	got := d.Deferred("z")
	if len(got) != 3 {
		t.Fatalf("deferred entries = %d, want 3", len(got))
	}
	if got[0].RequestID != "b" || got[1].RequestID != "c" || got[2].RequestID != "a" {
		t.Fatalf("deferred order = %v, want b c a", []string{got[0].RequestID, got[1].RequestID, got[2].RequestID})
	}
	if _, err := d.BeginTick(2); err != nil {
		t.Fatalf("BeginTick(2) failed: %v", err)
	}
	got = d.Deferred("z")
	if len(got) != 3 || got[0].RequestID != "b" || got[2].RequestID != "a" {
		t.Fatalf("deferred after tick = %+v, want order kept across ticks", got)
	}
}

func TestRefillPlacesDeferredHeadFirst(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z", 1, 20)
	admit(t, d, impl.SpawnRequest{RequestID: "base", ZoneID: "z", Priority: impl.PriorityNormal, Count: 1})
	admit(t, d, impl.SpawnRequest{RequestID: "low", ZoneID: "z", Priority: impl.PriorityNormal, Count: 1})
	admit(t, d, impl.SpawnRequest{RequestID: "high", ZoneID: "z", Priority: impl.PriorityElite, Count: 1})
	if _, err := d.ReleaseSlot("z", 1); err != nil {
		t.Fatalf("ReleaseSlot failed: %v", err)
	}
	results, err := d.Refill("z", 1)
	if err != nil {
		t.Fatalf("Refill failed: %v", err)
	}
	if len(results) != 1 || results[0].RequestID != "high" || results[0].Outcome != impl.OutcomeRefilled {
		t.Fatalf("refill results = %+v, want single refilled high", results)
	}
	got := d.Deferred("z")
	if len(got) != 1 || got[0].RequestID != "low" {
		t.Fatalf("deferred after refill = %+v, want only low", got)
	}
	zone := zoneOf(t, d, "z")
	if zone.Alive != 1 || zone.BudgetLeft != 16 {
		t.Fatalf("zone after refill = %+v, want alive 1 left 16", zone)
	}
}

func TestRefillStopsAtDeferredHead(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z", 2, 20)
	admit(t, d, impl.SpawnRequest{RequestID: "base", ZoneID: "z", Priority: impl.PriorityNormal, Count: 2})
	admit(t, d, impl.SpawnRequest{RequestID: "big", ZoneID: "z", Priority: impl.PriorityElite, Count: 2})
	admit(t, d, impl.SpawnRequest{RequestID: "small", ZoneID: "z", Priority: impl.PriorityNormal, Count: 1})
	if _, err := d.ReleaseSlot("z", 1); err != nil {
		t.Fatalf("ReleaseSlot failed: %v", err)
	}
	results, err := d.Refill("z", 5)
	if err != nil {
		t.Fatalf("Refill failed: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("refill results = %+v, want none while head does not fit", results)
	}
	got := d.Deferred("z")
	if len(got) != 2 || got[0].RequestID != "big" || got[1].RequestID != "small" {
		t.Fatalf("deferred after blocked refill = %+v, want big then small", got)
	}
	if zone := zoneOf(t, d, "z"); zone.Alive != 1 || zone.BudgetLeft != 18 {
		t.Fatalf("zone after blocked refill = %+v, want alive 1 left 18", zone)
	}
}

func TestReleaseSlotUnderflow(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z", 4, 10)
	admit(t, d, impl.SpawnRequest{RequestID: "r-1", ZoneID: "z", Priority: impl.PriorityNormal, Count: 2})
	if _, err := d.ReleaseSlot("z", 3); !errors.Is(err, impl.ErrSlotUnderflow) {
		t.Fatalf("over release error = %v, want ErrSlotUnderflow", err)
	}
	if zone := zoneOf(t, d, "z"); zone.Alive != 2 {
		t.Fatalf("alive after over release = %d, want 2", zone.Alive)
	}
	if _, err := d.ReleaseSlot("z", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero release error = %v, want ErrInvalidRequest", err)
	}
	zone, err := d.ReleaseSlot("z", 2)
	if err != nil {
		t.Fatalf("ReleaseSlot(2) failed: %v", err)
	}
	if zone.Alive != 0 || zone.Saturated {
		t.Fatalf("zone after full release = %+v, want empty and not saturated", zone)
	}
}

func TestUnknownZoneQueries(t *testing.T) {
	d := newDirector(t)
	if _, ok := d.ZoneStateOf("nope"); ok {
		t.Fatalf("ZoneStateOf(nope) found, want missing")
	}
	if got := d.Deferred("nope"); len(got) != 0 {
		t.Fatalf("Deferred(nope) = %+v, want empty", got)
	}
	if _, err := d.Admit(impl.SpawnRequest{RequestID: "r", ZoneID: "nope", Priority: impl.PriorityNormal, Count: 1}); !errors.Is(err, impl.ErrZoneNotFound) {
		t.Fatalf("admit into unknown zone error = %v, want ErrZoneNotFound", err)
	}
	if _, err := d.ReleaseSlot("nope", 1); !errors.Is(err, impl.ErrZoneNotFound) {
		t.Fatalf("release in unknown zone error = %v, want ErrZoneNotFound", err)
	}
	if _, err := d.Refill("nope", 1); !errors.Is(err, impl.ErrZoneNotFound) {
		t.Fatalf("refill unknown zone error = %v, want ErrZoneNotFound", err)
	}
}

func TestConcurrentAdmitNeverExceedsAliveCap(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z", 12, 100)
	type outcome struct {
		res impl.SpawnResult
		err error
	}
	const workers = 24
	results := make(chan outcome, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := d.Admit(impl.SpawnRequest{
				RequestID: fmt.Sprintf("r-%02d", i),
				ZoneID:    "z",
				Priority:  impl.PriorityNormal,
				Count:     1,
			})
			results <- outcome{res: res, err: err}
		}(i)
	}
	wg.Wait()
	close(results)
	spawned := 0
	deferred := 0
	for item := range results {
		if item.err != nil {
			t.Fatalf("concurrent Admit failed: %v", item.err)
		}
		switch item.res.Outcome {
		case impl.OutcomeSpawned:
			spawned++
		case impl.OutcomeDeferred:
			deferred++
		default:
			t.Fatalf("unexpected outcome %q", item.res.Outcome)
		}
	}
	if spawned != 12 || deferred != 12 {
		t.Fatalf("spawned=%d deferred=%d, want 12 and 12", spawned, deferred)
	}
	zone := zoneOf(t, d, "z")
	if zone.Alive != 12 || zone.Alive > zone.AliveCap {
		t.Fatalf("alive=%d cap=%d, want exactly the cap", zone.Alive, zone.AliveCap)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z", 2, 10)
	addZone(t, d, "y", 3, 5)
	admit(t, d, impl.SpawnRequest{RequestID: "z-1", ZoneID: "z", Priority: impl.PriorityNormal, Count: 2})
	admit(t, d, impl.SpawnRequest{RequestID: "z-2", ZoneID: "z", Priority: impl.PriorityElite, Count: 1})
	admit(t, d, impl.SpawnRequest{RequestID: "y-1", ZoneID: "y", Priority: impl.PriorityVeteran, Count: 1})

	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSpawnBudgetDirector(impl.SpawnConfig{MaxZones: 8, DeferredCap: 8, MaxCount: 8})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	zoneZ, ok := restored.ZoneStateOf("z")
	if !ok || zoneZ.Alive != 2 || zoneZ.BudgetLeft != 8 || zoneZ.Deferred != 1 {
		t.Fatalf("restored z = %+v, %v; want alive 2 left 8 deferred 1", zoneZ, ok)
	}
	zoneY, ok := restored.ZoneStateOf("y")
	if !ok || zoneY.Alive != 1 || zoneY.BudgetLeft != 3 {
		t.Fatalf("restored y = %+v, %v; want alive 1 left 3", zoneY, ok)
	}
	deferred := restored.Deferred("z")
	if len(deferred) != 1 || deferred[0].RequestID != "z-2" {
		t.Fatalf("restored deferred = %+v, want z-2", deferred)
	}
	if _, err := restored.BeginTick(2); err != nil {
		t.Fatalf("BeginTick after restore failed: %v", err)
	}
	if deferred := restored.Deferred("z"); len(deferred) != 1 || deferred[0].RequestID != "z-2" {
		t.Fatalf("deferred after tick on restored = %+v, want z-2 kept", deferred)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z", 2, 10)
	admit(t, d, impl.SpawnRequest{RequestID: "r-1", ZoneID: "z", Priority: impl.PriorityNormal, Count: 1})
	if err := d.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("broken snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := d.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("wrong version error = %v, want ErrBadSnapshot", err)
	}
	zone := zoneOf(t, d, "z")
	if zone.Alive != 1 || zone.BudgetLeft != 9 {
		t.Fatalf("zone after bad restore = %+v, want unchanged alive 1 left 9", zone)
	}
}

func TestZonesSortedAndSaturationFlag(t *testing.T) {
	d := newDirector(t)
	addZone(t, d, "z-b", 1, 5)
	addZone(t, d, "z-a", 2, 5)
	zones := d.Zones()
	if len(zones) != 2 || zones[0] != "z-a" || zones[1] != "z-b" {
		t.Fatalf("zones = %v, want [z-a z-b]", zones)
	}
	admit(t, d, impl.SpawnRequest{RequestID: "r-1", ZoneID: "z-b", Priority: impl.PriorityNormal, Count: 1})
	zone := zoneOf(t, d, "z-b")
	if !zone.Saturated || zone.Alive != 1 || zone.AliveCap != 1 {
		t.Fatalf("saturated zone = %+v, want saturated at cap", zone)
	}
}
