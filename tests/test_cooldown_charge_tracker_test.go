package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-17"
)

func newChargeTracker() *impl.CooldownChargeTracker {
	return impl.NewCooldownChargeTracker(impl.ChargeConfig{
		MaxSkills:           4,
		MaxCharges:          5,
		MinRecoverTicks:     2,
		MaxRecoverTicks:     12,
		MaxReductionPercent: 50,
	})
}

func registerSkill(t *testing.T, tr *impl.CooldownChargeTracker, skillID string, maxCharges, baseTicks int, keep bool) impl.SkillCharge {
	t.Helper()
	skill, err := tr.RegisterSkill(skillID, maxCharges, baseTicks, keep)
	if err != nil {
		t.Fatalf("RegisterSkill(%q) failed: %v", skillID, err)
	}
	return skill
}

func mustAdvance(t *testing.T, tr *impl.CooldownChargeTracker, ticks int) []impl.TickChange {
	t.Helper()
	changes, err := tr.AdvanceTick(ticks)
	if err != nil {
		t.Fatalf("AdvanceTick(%d) failed: %v", ticks, err)
	}
	return changes
}

func requireSkill(t *testing.T, tr *impl.CooldownChargeTracker, skillID string) impl.SkillCharge {
	t.Helper()
	skill, ok := tr.SkillStateOf(skillID)
	if !ok {
		t.Fatalf("SkillStateOf(%q) not found", skillID)
	}
	return skill
}

func TestRegisterSkillValidation(t *testing.T) {
	tr := newChargeTracker()
	if _, err := tr.RegisterSkill("  ", 2, 4, false); !errors.Is(err, impl.ErrInvalidSkill) {
		t.Fatalf("blank skill error = %v, want ErrInvalidSkill", err)
	}
	if _, err := tr.RegisterSkill("s-0", 0, 4, false); !errors.Is(err, impl.ErrChargeLimit) {
		t.Fatalf("zero charge error = %v, want ErrChargeLimit", err)
	}
	if _, err := tr.RegisterSkill("s-0", 6, 4, false); !errors.Is(err, impl.ErrChargeLimit) {
		t.Fatalf("over charge error = %v, want ErrChargeLimit", err)
	}
	if _, err := tr.RegisterSkill("s-0", 2, 1, false); !errors.Is(err, impl.ErrRecoverRange) {
		t.Fatalf("small recover error = %v, want ErrRecoverRange", err)
	}
	if _, err := tr.RegisterSkill("s-0", 2, 13, false); !errors.Is(err, impl.ErrRecoverRange) {
		t.Fatalf("large recover error = %v, want ErrRecoverRange", err)
	}
	skill := registerSkill(t, tr, "s-1", 2, 4, false)
	if skill.Charges != 2 || skill.MaxCharges != 2 || skill.RecoverStep != 4 || skill.SkillID != "s-1" {
		t.Fatalf("registered skill = %+v, want full two-layer skill with step 4", skill)
	}
	if _, err := tr.RegisterSkill("s-1", 2, 4, false); !errors.Is(err, impl.ErrSkillExists) {
		t.Fatalf("duplicate skill error = %v, want ErrSkillExists", err)
	}
	registerSkill(t, tr, "s-2", 1, 2, false)
	registerSkill(t, tr, "s-3", 1, 2, false)
	registerSkill(t, tr, "s-4", 1, 2, false)
	if _, err := tr.RegisterSkill("s-5", 1, 2, false); !errors.Is(err, impl.ErrSkillLimit) {
		t.Fatalf("skill over limit error = %v, want ErrSkillLimit", err)
	}
}

func TestNewSkillStartsFull(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "s-1", 3, 5, false)
	state := requireSkill(t, tr, "s-1")
	if state.Charges != 3 || state.Progress != 0 {
		t.Fatalf("new skill = %+v, want 3 charges and no progress", state)
	}
	if got, ok := tr.ChargeOf("s-1"); !ok || got != 3 {
		t.Fatalf("ChargeOf = %d, %v; want 3, true", got, ok)
	}
	if got, ok := tr.ProgressOf("s-1"); !ok || got != 0 {
		t.Fatalf("ProgressOf = %d, %v; want 0, true", got, ok)
	}
	if _, ok := tr.SkillStateOf("s-missing"); ok {
		t.Fatalf("SkillStateOf(unknown) reported found")
	}
	if _, ok := tr.ChargeOf("s-missing"); ok {
		t.Fatalf("ChargeOf(unknown) reported found")
	}
}

func TestCastDeductsOneCharge(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "s-1", 2, 4, false)
	first, err := tr.Cast("s-1")
	if err != nil {
		t.Fatalf("first Cast failed: %v", err)
	}
	if first.Charges != 1 || first.SkillID != "s-1" {
		t.Fatalf("first cast receipt = %+v, want one charge left", first)
	}
	second, err := tr.Cast("s-1")
	if err != nil {
		t.Fatalf("second Cast failed: %v", err)
	}
	if second.Charges != 0 {
		t.Fatalf("second cast receipt = %+v, want zero charges", second)
	}
	if _, err := tr.Cast("s-1"); !errors.Is(err, impl.ErrNoCharge) {
		t.Fatalf("empty cast error = %v, want ErrNoCharge", err)
	}
	if got, _ := tr.ChargeOf("s-1"); got != 0 {
		t.Fatalf("charges after rejected cast = %d, want 0", got)
	}
	if _, err := tr.Cast("s-missing"); !errors.Is(err, impl.ErrSkillNotFound) {
		t.Fatalf("unknown cast error = %v, want ErrSkillNotFound", err)
	}
}

func TestAdvanceTickRecoversOneCharge(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "s-1", 2, 4, false)
	if _, err := tr.Cast("s-1"); err != nil {
		t.Fatalf("Cast failed: %v", err)
	}
	changes := mustAdvance(t, tr, 3)
	if len(changes) != 1 || changes[0].SkillID != "s-1" || changes[0].Charges != 1 || changes[0].Progress != 3 {
		t.Fatalf("changes after 3 ticks = %+v, want one charge and progress 3", changes)
	}
	changes = mustAdvance(t, tr, 1)
	if len(changes) != 1 || changes[0].Charges != 2 || changes[0].Progress != 0 {
		t.Fatalf("changes after 4 ticks = %+v, want two charges and no progress", changes)
	}
}

func TestAdvanceTickRefillsSeveralCharges(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "s-1", 3, 3, false)
	for i := 0; i < 3; i++ {
		if _, err := tr.Cast("s-1"); err != nil {
			t.Fatalf("Cast %d failed: %v", i, err)
		}
	}
	changes := mustAdvance(t, tr, 7)
	if len(changes) != 1 || changes[0].Charges != 2 || changes[0].Progress != 1 {
		t.Fatalf("changes after 7 ticks = %+v, want 2 charges and progress 1", changes)
	}
	changes = mustAdvance(t, tr, 2)
	if len(changes) != 1 || changes[0].Charges != 3 || changes[0].Progress != 0 {
		t.Fatalf("changes after 9 ticks = %+v, want full charges", changes)
	}
}

func TestReduceCooldownShortensStep(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "s-1", 2, 8, false)
	if _, err := tr.Cast("s-1"); err != nil {
		t.Fatalf("Cast failed: %v", err)
	}
	mustAdvance(t, tr, 2)
	skill, err := tr.ReduceCooldown("s-1", 50)
	if err != nil {
		t.Fatalf("ReduceCooldown failed: %v", err)
	}
	if skill.RecoverStep != 4 || skill.ReductionPercent != 50 {
		t.Fatalf("skill after reduction = %+v, want step 4 and 50 percent", skill)
	}
	if skill.Charges != 1 || skill.Progress != 2 {
		t.Fatalf("skill after reduction = %+v, want progress kept at 2", skill)
	}
	mustAdvance(t, tr, 2)
	if got, _ := tr.ChargeOf("s-1"); got != 2 {
		t.Fatalf("charges after shortened step = %d, want 2", got)
	}
}

func TestReduceCooldownSettlesAccumulatedProgress(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "s-1", 3, 8, false)
	for i := 0; i < 2; i++ {
		if _, err := tr.Cast("s-1"); err != nil {
			t.Fatalf("Cast %d failed: %v", i, err)
		}
	}
	mustAdvance(t, tr, 4)
	skill, err := tr.ReduceCooldown("s-1", 50)
	if err != nil {
		t.Fatalf("ReduceCooldown failed: %v", err)
	}
	if skill.Charges != 2 || skill.Progress != 0 {
		t.Fatalf("settled skill = %+v, want two charges and no progress", skill)
	}
	mustAdvance(t, tr, 3)
	if got, _ := tr.ChargeOf("s-1"); got != 2 {
		t.Fatalf("charges after 3 more ticks = %d, want 2", got)
	}
	mustAdvance(t, tr, 1)
	if got, _ := tr.ChargeOf("s-1"); got != 3 {
		t.Fatalf("charges after 4 more ticks = %d, want 3", got)
	}
}

func TestReductionNeverBelowMinimumStep(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "s-1", 2, 2, false)
	if _, err := tr.Cast("s-1"); err != nil {
		t.Fatalf("Cast failed: %v", err)
	}
	skill, err := tr.ReduceCooldown("s-1", 50)
	if err != nil {
		t.Fatalf("ReduceCooldown failed: %v", err)
	}
	if skill.RecoverStep != 2 {
		t.Fatalf("recover step = %d, want minimum 2", skill.RecoverStep)
	}
	mustAdvance(t, tr, 1)
	if got, _ := tr.ChargeOf("s-1"); got != 1 {
		t.Fatalf("charges after one tick = %d, want 1", got)
	}
	mustAdvance(t, tr, 1)
	if got, _ := tr.ChargeOf("s-1"); got != 2 {
		t.Fatalf("charges after two ticks = %d, want 2", got)
	}
}

func TestReduceCooldownValidation(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "s-1", 2, 8, false)
	if _, err := tr.ReduceCooldown("s-1", -1); !errors.Is(err, impl.ErrCooldownRange) {
		t.Fatalf("negative reduction error = %v, want ErrCooldownRange", err)
	}
	if _, err := tr.ReduceCooldown("s-1", 51); !errors.Is(err, impl.ErrCooldownRange) {
		t.Fatalf("oversized reduction error = %v, want ErrCooldownRange", err)
	}
	if _, err := tr.ReduceCooldown("s-1", 30); err != nil {
		t.Fatalf("first reduction failed: %v", err)
	}
	if _, err := tr.ReduceCooldown("s-1", 30); !errors.Is(err, impl.ErrCooldownRange) {
		t.Fatalf("cumulative over limit error = %v, want ErrCooldownRange", err)
	}
	skill := requireSkill(t, tr, "s-1")
	if skill.ReductionPercent != 30 {
		t.Fatalf("reduction after rejected add = %d, want 30", skill.ReductionPercent)
	}
	skill, err := tr.ReduceCooldown("s-1", 20)
	if err != nil {
		t.Fatalf("second reduction failed: %v", err)
	}
	if skill.ReductionPercent != 50 || skill.RecoverStep != 4 {
		t.Fatalf("skill at reduction cap = %+v, want 50 percent and step 4", skill)
	}
	if _, err := tr.ReduceCooldown("s-missing", 10); !errors.Is(err, impl.ErrSkillNotFound) {
		t.Fatalf("unknown reduction error = %v, want ErrSkillNotFound", err)
	}
}

func TestFullChargesStopAccumulating(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "s-1", 2, 3, false)
	if _, err := tr.Cast("s-1"); err != nil {
		t.Fatalf("Cast failed: %v", err)
	}
	mustAdvance(t, tr, 100)
	if got, _ := tr.ChargeOf("s-1"); got != 2 {
		t.Fatalf("charges after long advance = %d, want 2", got)
	}
	changes := mustAdvance(t, tr, 5)
	if len(changes) != 1 || changes[0].Charges != 2 {
		t.Fatalf("changes while full = %+v, want full charges", changes)
	}
}

func TestSceneSwitchKeepsMarkedSkills(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "keep-skill", 2, 4, true)
	registerSkill(t, tr, "drop-skill", 2, 4, false)
	for _, id := range []string{"keep-skill", "drop-skill"} {
		if _, err := tr.Cast(id); err != nil {
			t.Fatalf("Cast(%q) failed: %v", id, err)
		}
	}
	changes, err := tr.SceneSwitch("scene-2")
	if err != nil {
		t.Fatalf("SceneSwitch failed: %v", err)
	}
	if len(changes) != 2 {
		t.Fatalf("scene changes = %+v, want two entries", changes)
	}
	if changes[0].SkillID != "drop-skill" || changes[1].SkillID != "keep-skill" {
		t.Fatalf("scene change order = %v, want drop-skill before keep-skill", []string{changes[0].SkillID, changes[1].SkillID})
	}
	if changes[0].Carried || !changes[1].Carried {
		t.Fatalf("scene carry flags = %+v, want kept skill marked as carried", changes)
	}
	if got := requireSkill(t, tr, "keep-skill").Charges; got != 1 {
		t.Fatalf("kept skill charges = %d, want 1", got)
	}
	if got := requireSkill(t, tr, "drop-skill").Charges; got != 2 {
		t.Fatalf("reset skill charges = %d, want 2", got)
	}
	if _, err := tr.SceneSwitch("  "); !errors.Is(err, impl.ErrInvalidScene) {
		t.Fatalf("blank scene error = %v, want ErrInvalidScene", err)
	}
}

func TestConcurrentCastConsumesEachChargeOnce(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "s-1", 5, 4, false)
	const workers = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	noCharge := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := tr.Cast("s-1")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				success++
			case errors.Is(err, impl.ErrNoCharge):
				noCharge++
			}
		}()
	}
	wg.Wait()
	if success != 5 || noCharge != 11 {
		t.Fatalf("cast results = %d success, %d no charge; want 5 and 11", success, noCharge)
	}
	if got, _ := tr.ChargeOf("s-1"); got != 0 {
		t.Fatalf("charges after concurrent casts = %d, want 0", got)
	}
}

func TestAdvanceTickRejectsNonPositiveTicks(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "s-1", 2, 4, false)
	if _, err := tr.Cast("s-1"); err != nil {
		t.Fatalf("Cast failed: %v", err)
	}
	if _, err := tr.AdvanceTick(0); !errors.Is(err, impl.ErrInvalidTicks) {
		t.Fatalf("zero tick error = %v, want ErrInvalidTicks", err)
	}
	if _, err := tr.AdvanceTick(-2); !errors.Is(err, impl.ErrInvalidTicks) {
		t.Fatalf("negative tick error = %v, want ErrInvalidTicks", err)
	}
	if got, _ := tr.ChargeOf("s-1"); got != 1 {
		t.Fatalf("charges after rejected ticks = %d, want 1", got)
	}
	if got, _ := tr.ProgressOf("s-1"); got != 0 {
		t.Fatalf("progress after rejected ticks = %d, want 0", got)
	}
}

func TestTickChangesSortedBySkill(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "zeta", 2, 4, false)
	registerSkill(t, tr, "alpha", 3, 4, false)
	for _, id := range []string{"zeta", "alpha"} {
		if _, err := tr.Cast(id); err != nil {
			t.Fatalf("Cast(%q) failed: %v", id, err)
		}
	}
	first := mustAdvance(t, tr, 1)
	if len(first) != 2 || first[0].SkillID != "alpha" || first[1].SkillID != "zeta" {
		t.Fatalf("tick changes = %+v, want alpha before zeta", first)
	}
	second := mustAdvance(t, tr, 1)
	if len(second) != 2 || second[0].SkillID != "alpha" || second[1].SkillID != "zeta" {
		t.Fatalf("tick changes repeat = %+v, want same order", second)
	}
	if second[0].Progress != 2 || second[1].Progress != 2 {
		t.Fatalf("tick progress = %+v, want 2 for both skills", second)
	}
}

func TestSnapshotRestoreKeepsProgress(t *testing.T) {
	tr := newChargeTracker()
	registerSkill(t, tr, "s-1", 2, 4, true)
	if _, err := tr.Cast("s-1"); err != nil {
		t.Fatalf("Cast failed: %v", err)
	}
	mustAdvance(t, tr, 2)
	data, err := tr.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newChargeTracker()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, _ := restored.ChargeOf("s-1"); got != 1 {
		t.Fatalf("restored charges = %d, want 1", got)
	}
	if got, _ := restored.ProgressOf("s-1"); got != 2 {
		t.Fatalf("restored progress = %d, want 2", got)
	}
	if _, err := restored.AdvanceTick(2); err != nil {
		t.Fatalf("AdvanceTick after restore failed: %v", err)
	}
	if got, _ := restored.ChargeOf("s-1"); got != 2 {
		t.Fatalf("charges after restored advance = %d, want 2", got)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got, _ := restored.ChargeOf("s-1"); got != 2 {
		t.Fatalf("charges after bad restore = %d, want 2", got)
	}
}
