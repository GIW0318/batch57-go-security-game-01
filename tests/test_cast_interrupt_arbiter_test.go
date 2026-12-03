package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-18"
)

func newCastArbiter() *impl.CastInterruptArbiter {
	return impl.NewCastInterruptArbiter(impl.CastConfig{
		MaxSpells:        4,
		MaxCasters:       4,
		MaxCastTicks:     10,
		MaxCooldownTicks: 10,
		MaxResistance:    5,
		MaxPriority:      10,
	})
}

func registerSpell(t *testing.T, a *impl.CastInterruptArbiter, spellID string, castTicks, resistance, cooldownTicks int) impl.SpellSpec {
	t.Helper()
	spec, err := a.RegisterSpell(spellID, castTicks, resistance, cooldownTicks)
	if err != nil {
		t.Fatalf("RegisterSpell(%q) failed: %v", spellID, err)
	}
	return spec
}

func beginCast(t *testing.T, a *impl.CastInterruptArbiter, casterID, spellID string) impl.Cast {
	t.Helper()
	cast, err := a.BeginCast(casterID, spellID)
	if err != nil {
		t.Fatalf("BeginCast(%q, %q) failed: %v", casterID, spellID, err)
	}
	return cast
}

func advanceCast(t *testing.T, a *impl.CastInterruptArbiter, casterID string, ticks int) impl.Cast {
	t.Helper()
	cast, err := a.AdvanceCast(casterID, ticks)
	if err != nil {
		t.Fatalf("AdvanceCast(%q, %d) failed: %v", casterID, ticks, err)
	}
	return cast
}

func submitInterrupt(t *testing.T, a *impl.CastInterruptArbiter, casterID string, event impl.InterruptEvent) impl.InterruptResult {
	t.Helper()
	result, err := a.Interrupt(casterID, event)
	if err != nil {
		t.Fatalf("Interrupt(%q) failed: %v", casterID, err)
	}
	return result
}

func TestRegisterSpellValidation(t *testing.T) {
	a := newCastArbiter()
	if _, err := a.RegisterSpell("  ", 3, 1, 2); !errors.Is(err, impl.ErrInvalidSpell) {
		t.Fatalf("blank spell error = %v, want ErrInvalidSpell", err)
	}
	if _, err := a.RegisterSpell("spell-1", 0, 1, 2); !errors.Is(err, impl.ErrCastTicksRange) {
		t.Fatalf("zero cast ticks error = %v, want ErrCastTicksRange", err)
	}
	if _, err := a.RegisterSpell("spell-1", 11, 1, 2); !errors.Is(err, impl.ErrCastTicksRange) {
		t.Fatalf("large cast ticks error = %v, want ErrCastTicksRange", err)
	}
	if _, err := a.RegisterSpell("spell-1", 3, -1, 2); !errors.Is(err, impl.ErrResistanceRange) {
		t.Fatalf("negative resistance error = %v, want ErrResistanceRange", err)
	}
	if _, err := a.RegisterSpell("spell-1", 3, 6, 2); !errors.Is(err, impl.ErrResistanceRange) {
		t.Fatalf("large resistance error = %v, want ErrResistanceRange", err)
	}
	if _, err := a.RegisterSpell("spell-1", 3, 1, -1); !errors.Is(err, impl.ErrCooldownRange) {
		t.Fatalf("negative cooldown error = %v, want ErrCooldownRange", err)
	}
	spec := registerSpell(t, a, "spell-1", 3, 1, 4)
	if spec.SpellID != "spell-1" || spec.CastTicks != 3 || spec.Resistance != 1 || spec.CooldownTicks != 4 {
		t.Fatalf("spell = %+v, want registered values", spec)
	}
	if _, err := a.RegisterSpell("spell-1", 3, 1, 4); !errors.Is(err, impl.ErrSpellExists) {
		t.Fatalf("duplicate spell error = %v, want ErrSpellExists", err)
	}
	registerSpell(t, a, "spell-2", 3, 1, 4)
	registerSpell(t, a, "spell-3", 3, 1, 4)
	registerSpell(t, a, "spell-4", 3, 1, 4)
	if _, err := a.RegisterSpell("spell-5", 3, 1, 4); !errors.Is(err, impl.ErrSpellLimit) {
		t.Fatalf("spell over limit error = %v, want ErrSpellLimit", err)
	}
}

func TestBeginCastValidation(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 5, 2, 4)
	if _, err := a.BeginCast("caster-1", "spell-missing"); !errors.Is(err, impl.ErrSpellNotFound) {
		t.Fatalf("unknown spell error = %v, want ErrSpellNotFound", err)
	}
	if _, err := a.BeginCast("  ", "spell-1"); !errors.Is(err, impl.ErrInvalidCaster) {
		t.Fatalf("blank caster error = %v, want ErrInvalidCaster", err)
	}
	cast := beginCast(t, a, "caster-1", "spell-1")
	if cast.State != impl.CastCasting || cast.Remaining != 5 || cast.Resistance != 2 {
		t.Fatalf("cast = %+v, want casting five ticks at resistance 2", cast)
	}
	if _, err := a.BeginCast("caster-1", "spell-1"); !errors.Is(err, impl.ErrAlreadyCasting) {
		t.Fatalf("double begin error = %v, want ErrAlreadyCasting", err)
	}
	limited := impl.NewCastInterruptArbiter(impl.CastConfig{
		MaxSpells: 4, MaxCasters: 1, MaxCastTicks: 10, MaxCooldownTicks: 10, MaxResistance: 5, MaxPriority: 10,
	})
	registerSpell(t, limited, "spell-1", 5, 2, 4)
	beginCast(t, limited, "caster-1", "spell-1")
	if _, err := limited.BeginCast("caster-2", "spell-1"); !errors.Is(err, impl.ErrCasterLimit) {
		t.Fatalf("caster over limit error = %v, want ErrCasterLimit", err)
	}
}

func TestAdvanceCastCompletes(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 5, 2, 4)
	beginCast(t, a, "caster-1", "spell-1")
	cast := advanceCast(t, a, "caster-1", 4)
	if cast.State != impl.CastCasting || cast.Remaining != 1 {
		t.Fatalf("cast after four ticks = %+v, want one tick left", cast)
	}
	cast = advanceCast(t, a, "caster-1", 1)
	if cast.State != impl.CastCompleted || cast.Remaining != 0 {
		t.Fatalf("cast after five ticks = %+v, want completed", cast)
	}
	cast = advanceCast(t, a, "caster-1", 3)
	if cast.State != impl.CastCompleted || cast.Remaining != 0 {
		t.Fatalf("completed cast advanced again = %+v, want unchanged", cast)
	}
	if got, ok := a.CooldownOf("caster-1"); !ok || got != 0 {
		t.Fatalf("cooldown after completion = %d, %v; want 0, true", got, ok)
	}
}

func TestAdvanceCastValidation(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 5, 2, 4)
	beginCast(t, a, "caster-1", "spell-1")
	if _, err := a.AdvanceCast("caster-1", 0); !errors.Is(err, impl.ErrInvalidTicks) {
		t.Fatalf("zero ticks error = %v, want ErrInvalidTicks", err)
	}
	if _, err := a.AdvanceCast("caster-1", -1); !errors.Is(err, impl.ErrInvalidTicks) {
		t.Fatalf("negative ticks error = %v, want ErrInvalidTicks", err)
	}
	if _, err := a.AdvanceCast("caster-missing", 1); !errors.Is(err, impl.ErrCasterNotFound) {
		t.Fatalf("unknown caster error = %v, want ErrCasterNotFound", err)
	}
	if cast, ok := a.CastStateOf("caster-1"); !ok || cast.Remaining != 5 {
		t.Fatalf("cast after rejected ticks = %+v, %v; want five ticks left", cast, ok)
	}
}

func TestInterruptThreshold(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 5, 3, 4)
	t.Run("below resistance is resisted", func(t *testing.T) {
		beginCast(t, a, "caster-1", "spell-1")
		result := submitInterrupt(t, a, "caster-1", impl.InterruptEvent{SourceID: "src-1", Priority: 2})
		if result.Applied || !result.Resisted {
			t.Fatalf("result = %+v, want resisted", result)
		}
		if result.State != impl.CastCasting {
			t.Fatalf("state = %q, want casting", result.State)
		}
		cast, _ := a.CastStateOf("caster-1")
		if cast.Remaining != 5 || cast.CooldownRemaining != 0 {
			t.Fatalf("cast after resisted interrupt = %+v, want untouched", cast)
		}
	})
	t.Run("equal resistance applies", func(t *testing.T) {
		beginCast(t, a, "caster-2", "spell-1")
		result := submitInterrupt(t, a, "caster-2", impl.InterruptEvent{SourceID: "src-2", Priority: 3})
		if !result.Applied || result.Resisted {
			t.Fatalf("result = %+v, want applied", result)
		}
		if result.State != impl.CastInterrupted || result.CooldownTicks != 4 {
			t.Fatalf("result = %+v, want interrupted with cooldown 4", result)
		}
		cast, _ := a.CastStateOf("caster-2")
		if cast.State != impl.CastInterrupted || cast.CooldownRemaining != 4 || cast.InterruptedBy != "src-2" {
			t.Fatalf("cast = %+v, want interrupted by src-2", cast)
		}
	})
}

func TestInterruptWhenNotCasting(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 2, 0, 4)
	if _, err := a.Interrupt("caster-missing", impl.InterruptEvent{SourceID: "src-1", Priority: 1}); !errors.Is(err, impl.ErrCasterNotFound) {
		t.Fatalf("unknown caster error = %v, want ErrCasterNotFound", err)
	}
	beginCast(t, a, "caster-1", "spell-1")
	advanceCast(t, a, "caster-1", 2)
	if _, err := a.Interrupt("caster-1", impl.InterruptEvent{SourceID: "src-1", Priority: 1}); !errors.Is(err, impl.ErrNoActiveCast) {
		t.Fatalf("interrupt after completion error = %v, want ErrNoActiveCast", err)
	}
	beginCast(t, a, "caster-1", "spell-1")
	if _, err := a.Interrupt("caster-1", impl.InterruptEvent{SourceID: "  ", Priority: 1}); !errors.Is(err, impl.ErrInvalidInterrupt) {
		t.Fatalf("blank source error = %v, want ErrInvalidInterrupt", err)
	}
	if _, err := a.Interrupt("caster-1", impl.InterruptEvent{SourceID: "src-1", Priority: 11}); !errors.Is(err, impl.ErrPriorityRange) {
		t.Fatalf("priority over range error = %v, want ErrPriorityRange", err)
	}
}

func TestCooldownBlocksBeginCast(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 5, 0, 4)
	beginCast(t, a, "caster-1", "spell-1")
	submitInterrupt(t, a, "caster-1", impl.InterruptEvent{SourceID: "src-1", Priority: 1})
	if _, err := a.BeginCast("caster-1", "spell-1"); !errors.Is(err, impl.ErrCasterCooldown) {
		t.Fatalf("begin during cooldown error = %v, want ErrCasterCooldown", err)
	}
	cast := advanceCast(t, a, "caster-1", 3)
	if cast.State != impl.CastInterrupted || cast.CooldownRemaining != 1 {
		t.Fatalf("cast after three cooldown ticks = %+v, want one tick left", cast)
	}
	if _, err := a.BeginCast("caster-1", "spell-1"); !errors.Is(err, impl.ErrCasterCooldown) {
		t.Fatalf("begin with one cooldown tick error = %v, want ErrCasterCooldown", err)
	}
	cast = advanceCast(t, a, "caster-1", 1)
	if cast.State != impl.CastIdle || cast.CooldownRemaining != 0 {
		t.Fatalf("cast after cooldown = %+v, want idle", cast)
	}
	beginCast(t, a, "caster-1", "spell-1")
}

func TestResistanceReadAtSubmitTime(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 5, 1, 4)
	beginCast(t, a, "caster-1", "spell-1")
	if got, err := a.ShiftResistance("caster-1", 2); err != nil || got != 3 {
		t.Fatalf("ShiftResistance = %d, %v; want 3, nil", got, err)
	}
	result := submitInterrupt(t, a, "caster-1", impl.InterruptEvent{SourceID: "src-1", Priority: 2})
	if result.Applied || !result.Resisted || result.Resistance != 3 {
		t.Fatalf("result = %+v, want resisted at resistance 3", result)
	}
	if got, err := a.ShiftResistance("caster-1", -5); err != nil || got != 0 {
		t.Fatalf("ShiftResistance = %d, %v; want 0, nil", got, err)
	}
	result = submitInterrupt(t, a, "caster-1", impl.InterruptEvent{SourceID: "src-2", Priority: 0})
	if !result.Applied || result.Resistance != 0 {
		t.Fatalf("result = %+v, want applied at resistance 0", result)
	}
}

func TestShiftResistanceClampedAndGuarded(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 5, 2, 4)
	if _, err := a.ShiftResistance("caster-missing", 1); !errors.Is(err, impl.ErrCasterNotFound) {
		t.Fatalf("unknown caster error = %v, want ErrCasterNotFound", err)
	}
	beginCast(t, a, "caster-1", "spell-1")
	if got, err := a.ShiftResistance("caster-1", -100); err != nil || got != 0 {
		t.Fatalf("lower clamp = %d, %v; want 0, nil", got, err)
	}
	if got, err := a.ShiftResistance("caster-1", 100); err != nil || got != 5 {
		t.Fatalf("upper clamp = %d, %v; want 5, nil", got, err)
	}
	submitInterrupt(t, a, "caster-1", impl.InterruptEvent{SourceID: "src-1", Priority: 5})
	if _, err := a.ShiftResistance("caster-1", 1); !errors.Is(err, impl.ErrNoActiveCast) {
		t.Fatalf("shift after interrupt error = %v, want ErrNoActiveCast", err)
	}
}

func TestResolveFrameHighestPriority(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 5, 2, 4)
	beginCast(t, a, "caster-1", "spell-1")
	result, err := a.ResolveFrame("caster-1", 1, []impl.InterruptEvent{
		{SourceID: "src-1", Priority: 1},
		{SourceID: "src-5", Priority: 5},
		{SourceID: "src-3", Priority: 3},
	})
	if err != nil {
		t.Fatalf("ResolveFrame failed: %v", err)
	}
	if !result.Applied || result.WinningSourceID != "src-5" || result.Priority != 5 {
		t.Fatalf("frame result = %+v, want src-5 applied", result)
	}
	if result.Resisted != 2 || result.CooldownTicks != 4 || result.State != impl.CastInterrupted {
		t.Fatalf("frame result = %+v, want two resisted and one cooldown", result)
	}
	if got, _ := a.CooldownOf("caster-1"); got != 4 {
		t.Fatalf("cooldown = %d, want 4", got)
	}
}

func TestResolveFrameAllResisted(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 5, 5, 4)
	beginCast(t, a, "caster-1", "spell-1")
	result, err := a.ResolveFrame("caster-1", 1, []impl.InterruptEvent{
		{SourceID: "src-1", Priority: 3},
		{SourceID: "src-2", Priority: 2},
		{SourceID: "src-3", Priority: 4},
	})
	if err != nil {
		t.Fatalf("ResolveFrame failed: %v", err)
	}
	if result.Applied || result.Resisted != 3 {
		t.Fatalf("frame result = %+v, want all three resisted", result)
	}
	if result.State != impl.CastCasting || result.CooldownTicks != 0 {
		t.Fatalf("frame result = %+v, want cast still running", result)
	}
	if got, _ := a.CooldownOf("caster-1"); got != 0 {
		t.Fatalf("cooldown = %d, want 0", got)
	}
}

func TestResolveFrameTieBreak(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 5, 0, 4)
	beginCast(t, a, "caster-1", "spell-1")
	events := []impl.InterruptEvent{
		{SourceID: "src-b", Priority: 3},
		{SourceID: "src-a", Priority: 3},
	}
	first, err := a.ResolveFrame("caster-1", 1, events)
	if err != nil {
		t.Fatalf("ResolveFrame failed: %v", err)
	}
	if !first.Applied || first.WinningSourceID != "src-a" {
		t.Fatalf("frame result = %+v, want src-a from tie break", first)
	}
	beginCast(t, a, "caster-2", "spell-1")
	second, err := a.ResolveFrame("caster-2", 1, events)
	if err != nil {
		t.Fatalf("repeat ResolveFrame failed: %v", err)
	}
	if second.WinningSourceID != first.WinningSourceID {
		t.Fatalf("repeat winner = %q, want %q", second.WinningSourceID, first.WinningSourceID)
	}
}

func TestConcurrentInterruptSingleWinner(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 5, 0, 4)
	beginCast(t, a, "caster-1", "spell-1")
	const workers = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	applied := 0
	rejected := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := a.Interrupt("caster-1", impl.InterruptEvent{SourceID: "src-" + string(rune('a'+index)), Priority: 2})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				applied++
			case errors.Is(err, impl.ErrNoActiveCast):
				rejected++
			}
		}(i)
	}
	wg.Wait()
	if applied != 1 || rejected != workers-1 {
		t.Fatalf("interrupt results = %d applied, %d rejected; want 1 and %d", applied, rejected, workers-1)
	}
	cast, ok := a.CastStateOf("caster-1")
	if !ok || cast.State != impl.CastInterrupted || cast.CooldownRemaining != 4 {
		t.Fatalf("cast after concurrent interrupts = %+v, %v; want cooldown 4", cast, ok)
	}
}

func TestSnapshotRestoreCasting(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 6, 2, 4)
	beginCast(t, a, "caster-1", "spell-1")
	advanceCast(t, a, "caster-1", 2)
	if _, err := a.ShiftResistance("caster-1", 1); err != nil {
		t.Fatalf("ShiftResistance failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCastArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	cast, ok := restored.CastStateOf("caster-1")
	if !ok || cast.State != impl.CastCasting || cast.Remaining != 4 || cast.Resistance != 3 {
		t.Fatalf("restored cast = %+v, %v; want casting four ticks at resistance 3", cast, ok)
	}
	cast = advanceCast(t, restored, "caster-1", 4)
	if cast.State != impl.CastCompleted {
		t.Fatalf("cast after restored advance = %+v, want completed", cast)
	}
}

func TestSnapshotRestoreCooldown(t *testing.T) {
	a := newCastArbiter()
	registerSpell(t, a, "spell-1", 5, 0, 5)
	beginCast(t, a, "caster-1", "spell-1")
	submitInterrupt(t, a, "caster-1", impl.InterruptEvent{SourceID: "src-1", Priority: 1})
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCastArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, ok := restored.CooldownOf("caster-1"); !ok || got != 5 {
		t.Fatalf("restored cooldown = %d, %v; want 5, true", got, ok)
	}
	cast := advanceCast(t, restored, "caster-1", 5)
	if cast.State != impl.CastIdle {
		t.Fatalf("cast after restored cooldown = %+v, want idle", cast)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if cast, ok := restored.CastStateOf("caster-1"); !ok || cast.State != impl.CastIdle {
		t.Fatalf("state after bad restore = %+v, %v; want idle", cast, ok)
	}
}
