package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-game-dev-22"
)

func newArbiter(cfg impl.HitConfig) *impl.HitRegistrationArbiter {
	return impl.NewHitRegistrationArbiter(cfg)
}

func testHitConfig() impl.HitConfig {
	return impl.HitConfig{HistoryWindow: 20, MaxPending: 8, MaxTargets: 4}
}

func addTarget(t *testing.T, h *impl.HitRegistrationArbiter, id string, health, shield int) impl.TargetState {
	t.Helper()
	target, err := h.AddTarget(id, health, shield)
	if err != nil {
		t.Fatalf("AddTarget(%q, %d, %d) failed: %v", id, health, shield, err)
	}
	return target
}

func addSample(t *testing.T, h *impl.HitRegistrationArbiter, id string, frame int64, x, y int) {
	t.Helper()
	if _, err := h.SamplePosition(id, frame, x, y); err != nil {
		t.Fatalf("SamplePosition(%q, %d) failed: %v", id, frame, err)
	}
}

func registerAttack(t *testing.T, h *impl.HitRegistrationArbiter, seq int64, target string, frame int64, damage, originX, originY, reach int) impl.HitRecord {
	t.Helper()
	record, err := h.RegisterAttack(impl.Attack{
		Seq:        seq,
		AttackerID: "attacker-1",
		TargetID:   target,
		Frame:      frame,
		Damage:     damage,
		OriginX:    originX,
		OriginY:    originY,
		Range:      reach,
	})
	if err != nil {
		t.Fatalf("RegisterAttack(seq %d, target %q) failed: %v", seq, target, err)
	}
	return record
}

func resolveAttack(t *testing.T, h *impl.HitRegistrationArbiter, seq int64, target string, frame int64) impl.HitRecord {
	t.Helper()
	record, err := h.ResolveHit(seq, target, frame)
	if err != nil {
		t.Fatalf("ResolveHit(seq %d, target %q) failed: %v", seq, target, err)
	}
	return record
}

func TestAddTargetValidation(t *testing.T) {
	cfg := testHitConfig()
	cfg.MaxTargets = 2
	h := newArbiter(cfg)
	if got := h.Config(); got.HistoryWindow != 20 || got.MaxPending != 8 || got.MaxTargets != 2 {
		t.Fatalf("Config() = %+v, want the configured limits", got)
	}
	if _, err := h.AddTarget("  ", 10, 0); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("blank target error = %v, want ErrInvalidTarget", err)
	}
	if _, err := h.AddTarget("t1", -1, 0); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("negative health error = %v, want ErrInvalidTarget", err)
	}
	if _, err := h.AddTarget("t1", 10, -1); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("negative shield error = %v, want ErrInvalidTarget", err)
	}
	target := addTarget(t, h, "t1", 20, 5)
	if target.ID != "t1" || target.Health != 20 || target.Shield != 5 {
		t.Fatalf("target = %+v, want t1 with 20 health and 5 shield", target)
	}
	if _, err := h.AddTarget("t1", 1, 1); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("duplicate target error = %v, want ErrTargetExists", err)
	}
	addTarget(t, h, "t2", 10, 0)
	if _, err := h.AddTarget("t3", 10, 0); !errors.Is(err, impl.ErrTargetLimit) {
		t.Fatalf("over target limit error = %v, want ErrTargetLimit", err)
	}
	if _, ok := h.TargetStateOf("t1"); !ok {
		t.Fatalf("TargetStateOf(t1) not found")
	}
}

func TestSamplePositionFrameOrder(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)
	if got := h.HistoryWindow(); got != 20 {
		t.Fatalf("HistoryWindow() = %d, want 20", got)
	}
	if _, err := h.SamplePosition("ghost", 1, 0, 0); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("sample unknown target error = %v, want ErrTargetNotFound", err)
	}
	if _, err := h.SamplePosition("t1", -1, 0, 0); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("negative frame error = %v, want ErrInvalidSample", err)
	}
	sample := addSampleValue(t, h, "t1", 10, 3, 4)
	if sample.Frame != 10 || sample.X != 3 || sample.Y != 4 {
		t.Fatalf("sample = %+v, want frame 10 at 3,4", sample)
	}
	if _, err := h.SamplePosition("t1", 10, 0, 0); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("repeated frame error = %v, want ErrInvalidSample", err)
	}
	if _, err := h.SamplePosition("t1", 5, 0, 0); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("backwards frame error = %v, want ErrInvalidSample", err)
	}
}

func addSampleValue(t *testing.T, h *impl.HitRegistrationArbiter, id string, frame int64, x, y int) impl.PositionSample {
	t.Helper()
	sample, err := h.SamplePosition(id, frame, x, y)
	if err != nil {
		t.Fatalf("SamplePosition(%q, %d) failed: %v", id, frame, err)
	}
	return sample
}

func TestRegisterAttackValidation(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)

	bad := []impl.Attack{
		{Seq: 0, AttackerID: "a", TargetID: "t1", Frame: 1, Damage: 1, Range: 1},
		{Seq: 1, AttackerID: "  ", TargetID: "t1", Frame: 1, Damage: 1, Range: 1},
		{Seq: 1, AttackerID: "a", TargetID: "  ", Frame: 1, Damage: 1, Range: 1},
		{Seq: 1, AttackerID: "a", TargetID: "t1", Frame: -1, Damage: 1, Range: 1},
		{Seq: 1, AttackerID: "a", TargetID: "t1", Frame: 1, Damage: 0, Range: 1},
		{Seq: 1, AttackerID: "a", TargetID: "t1", Frame: 1, Damage: 1, Range: 0},
	}
	for i, attack := range bad {
		if _, err := h.RegisterAttack(attack); !errors.Is(err, impl.ErrInvalidAttack) {
			t.Fatalf("invalid attack %d error = %v, want ErrInvalidAttack", i, err)
		}
	}
	if _, err := h.RegisterAttack(impl.Attack{Seq: 1, AttackerID: "a", TargetID: "ghost", Frame: 1, Damage: 1, Range: 1}); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("unknown target error = %v, want ErrTargetNotFound", err)
	}
}

func TestRegisterAttackPendingAndDedupeQuery(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)
	record := registerAttack(t, h, 7, "t1", 95, 8, 0, 0, 10)
	if record.State != impl.HitPending || record.AttackFrame != 95 || record.Damage != 8 {
		t.Fatalf("registered attack = %+v, want pending seq 7 at frame 95", record)
	}
	if !h.Dedupe(7, "t1") {
		t.Fatalf("Dedupe(7, t1) = false, want true")
	}
	if h.Dedupe(7, "t2") {
		t.Fatalf("Dedupe(7, t2) = true, want false for a different target")
	}
	if h.Dedupe(8, "t1") {
		t.Fatalf("Dedupe(8, t1) = true, want false before registration")
	}
	if got := h.PendingCount(); got != 1 {
		t.Fatalf("PendingCount = %d, want 1", got)
	}
	stored, ok := h.AttackRecord(7, "t1")
	if !ok || stored.State != impl.HitPending {
		t.Fatalf("AttackRecord = %+v, %v; want pending", stored, ok)
	}
	if _, ok := h.AttackRecord(7, "t2"); ok {
		t.Fatalf("AttackRecord on another target reported a record")
	}
}

func TestDuplicateAttackDeduped(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)
	registerAttack(t, h, 7, "t1", 95, 8, 0, 0, 10)

	second := registerAttack(t, h, 7, "t1", 95, 8, 0, 0, 10)
	if second.State != impl.HitDeduped {
		t.Fatalf("second submission = %+v, want deduped", second)
	}
	if got := h.PendingCount(); got != 1 {
		t.Fatalf("PendingCount after duplicate = %d, want 1", got)
	}
	stored, ok := h.AttackRecord(7, "t1")
	if !ok || stored.State != impl.HitPending {
		t.Fatalf("stored attack after duplicate = %+v, %v; want still pending", stored, ok)
	}
	target, ok := h.TargetStateOf("t1")
	if !ok || target.Health != 20 || target.Shield != 5 {
		t.Fatalf("target after duplicate = %+v, %v; want unchanged 20/5", target, ok)
	}
}

func TestPendingBudget(t *testing.T) {
	cfg := testHitConfig()
	cfg.MaxPending = 1
	h := newArbiter(cfg)
	addTarget(t, h, "t1", 20, 5)
	addTarget(t, h, "t2", 20, 5)
	registerAttack(t, h, 1, "t1", 10, 4, 0, 0, 10)
	if _, err := h.RegisterAttack(impl.Attack{Seq: 2, AttackerID: "a", TargetID: "t2", Frame: 10, Damage: 4, Range: 10}); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("over pending limit error = %v, want ErrPendingLimit", err)
	}
	if got := h.PendingCount(); got != 1 {
		t.Fatalf("PendingCount = %d, want 1", got)
	}
	if h.Dedupe(2, "t2") {
		t.Fatalf("rejected attack was stored")
	}
}

func TestResolveHitInWindow(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)
	addSample(t, h, "t1", 90, 0, 0)
	registerAttack(t, h, 7, "t1", 95, 8, 0, 0, 10)

	record := resolveAttack(t, h, 7, "t1", 100)
	if record.State != impl.HitResolved || record.ResolvedFrame != 100 {
		t.Fatalf("resolved attack = %+v, want resolved at frame 100", record)
	}
	if record.ShieldAbsorbed != 0 || record.HealthDamage != 0 || record.Applied {
		t.Fatalf("resolved attack before apply = %+v, want no damage applied yet", record)
	}
	target, ok := h.TargetStateOf("t1")
	if !ok || target.Health != 20 || target.Shield != 5 {
		t.Fatalf("target before apply = %+v, %v; want unchanged", target, ok)
	}
	if got := h.PendingCount(); got != 0 {
		t.Fatalf("PendingCount after resolve = %d, want 0", got)
	}
}

func TestResolveOutOfWindow(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)
	registerAttack(t, h, 3, "t1", 10, 6, 0, 0, 10)

	record := resolveAttack(t, h, 3, "t1", 40)
	if record.State != impl.HitOutOfWindow {
		t.Fatalf("late resolution = %+v, want out_of_window", record)
	}
	if _, err := h.ApplyDamage(3, "t1"); !errors.Is(err, impl.ErrAttackRejected) {
		t.Fatalf("apply on out-of-window attack error = %v, want ErrAttackRejected", err)
	}
	if got := h.PendingCount(); got != 0 {
		t.Fatalf("PendingCount = %d, want 0", got)
	}
}

func TestResolveAttackFrameAheadRejected(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)
	registerAttack(t, h, 4, "t1", 100, 6, 0, 0, 10)

	record := resolveAttack(t, h, 4, "t1", 90)
	if record.State != impl.HitOutOfWindow {
		t.Fatalf("resolution before attack frame = %+v, want out_of_window", record)
	}
}

func TestResolveMissBeyondRange(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)
	addSample(t, h, "t1", 95, 100, 0)
	registerAttack(t, h, 5, "t1", 95, 6, 0, 0, 10)

	record := resolveAttack(t, h, 5, "t1", 100)
	if record.State != impl.HitRejected {
		t.Fatalf("out of reach resolution = %+v, want rejected", record)
	}
	if _, err := h.ApplyDamage(5, "t1"); !errors.Is(err, impl.ErrAttackRejected) {
		t.Fatalf("apply on miss error = %v, want ErrAttackRejected", err)
	}
}

func TestResolveNoHistory(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)
	addSample(t, h, "t1", 50, 0, 0)
	registerAttack(t, h, 6, "t1", 95, 6, 0, 0, 10)

	record := resolveAttack(t, h, 6, "t1", 100)
	if record.State != impl.HitRejected {
		t.Fatalf("resolution without in-window history = %+v, want rejected", record)
	}
	if got := h.PendingCount(); got != 0 {
		t.Fatalf("PendingCount = %d, want 0", got)
	}
}

func TestApplyDamageShieldFirst(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)
	addSample(t, h, "t1", 90, 0, 0)
	registerAttack(t, h, 7, "t1", 95, 8, 0, 0, 10)
	resolveAttack(t, h, 7, "t1", 100)

	target, err := h.ApplyDamage(7, "t1")
	if err != nil {
		t.Fatalf("ApplyDamage failed: %v", err)
	}
	if target.Shield != 0 || target.Health != 17 {
		t.Fatalf("target after damage = %+v, want shield 0 and health 17", target)
	}
	record, ok := h.AttackRecord(7, "t1")
	if !ok || !record.Applied || record.ShieldAbsorbed != 5 || record.HealthDamage != 3 {
		t.Fatalf("applied record = %+v, %v; want 5 absorbed and 3 health damage", record, ok)
	}
}

func TestApplyDamageOnceOnly(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)
	addSample(t, h, "t1", 90, 0, 0)
	registerAttack(t, h, 7, "t1", 95, 8, 0, 0, 10)
	resolveAttack(t, h, 7, "t1", 100)
	if _, err := h.ApplyDamage(7, "t1"); err != nil {
		t.Fatalf("first apply failed: %v", err)
	}

	if _, err := h.ApplyDamage(7, "t1"); !errors.Is(err, impl.ErrAlreadyApplied) {
		t.Fatalf("second apply error = %v, want ErrAlreadyApplied", err)
	}
	target, ok := h.TargetStateOf("t1")
	if !ok || target.Health != 17 || target.Shield != 0 {
		t.Fatalf("target after second apply = %+v, %v; want unchanged 17/0", target, ok)
	}
}

func TestApplyBeforeResolve(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)
	registerAttack(t, h, 9, "t1", 95, 4, 0, 0, 10)

	if _, err := h.ApplyDamage(9, "t1"); !errors.Is(err, impl.ErrNotResolved) {
		t.Fatalf("apply on pending attack error = %v, want ErrNotResolved", err)
	}
	if _, err := h.ApplyDamage(99, "t1"); !errors.Is(err, impl.ErrAttackNotFound) {
		t.Fatalf("apply on unknown attack error = %v, want ErrAttackNotFound", err)
	}
}

func TestSnapshotRestoreAndBadPayload(t *testing.T) {
	h := newArbiter(testHitConfig())
	addTarget(t, h, "t1", 20, 5)
	addSample(t, h, "t1", 90, 0, 0)
	registerAttack(t, h, 7, "t1", 95, 8, 0, 0, 10)
	resolveAttack(t, h, 7, "t1", 100)
	if _, err := h.ApplyDamage(7, "t1"); err != nil {
		t.Fatalf("ApplyDamage failed: %v", err)
	}
	data, err := h.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newArbiter(testHitConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	target, ok := restored.TargetStateOf("t1")
	if !ok || target.Health != 17 || target.Shield != 0 {
		t.Fatalf("restored target = %+v, %v; want 17/0", target, ok)
	}
	record, ok := restored.AttackRecord(7, "t1")
	if !ok || !record.Applied || record.State != impl.HitResolved {
		t.Fatalf("restored record = %+v, %v; want resolved and applied", record, ok)
	}
	if _, err := restored.ApplyDamage(7, "t1"); !errors.Is(err, impl.ErrAlreadyApplied) {
		t.Fatalf("apply after restore error = %v, want ErrAlreadyApplied", err)
	}

	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	if again, ok := restored.TargetStateOf("t1"); !ok || again.Health != 17 {
		t.Fatalf("target after rejected restore = %+v, %v; want 17", again, ok)
	}
}
