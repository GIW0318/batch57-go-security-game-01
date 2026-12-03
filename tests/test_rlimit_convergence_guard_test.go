package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-16"
)

func newGuard() *impl.RlimitConvergenceGuard {
	return impl.NewRlimitConvergenceGuard(impl.RlimitConfig{MaxBoostTicks: 8, MaxGeneration: 100})
}

func registerResource(t *testing.T, g *impl.RlimitConvergenceGuard, name string, soft, hard, inherited uint64) impl.RlimitTriple {
	t.Helper()
	triple, err := g.RegisterResource(name, soft, hard, inherited)
	if err != nil {
		t.Fatalf("RegisterResource(%q, %d, %d, %d) failed: %v", name, soft, hard, inherited, err)
	}
	return triple
}

func TestRegisterResourceValidation(t *testing.T) {
	g := newGuard()
	if got := g.Config(); got.MaxBoostTicks != 8 || got.MaxGeneration != 100 {
		t.Fatalf("Config() = %+v, want MaxBoostTicks 8 MaxGeneration 100", got)
	}
	if _, err := g.RegisterResource("  ", 1, 2, 1); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("blank resource error = %v, want ErrInvalidResource", err)
	}
	if _, err := g.RegisterResource("nofile", 100, 50, 10); !errors.Is(err, impl.ErrSoftExceedsHard) {
		t.Fatalf("soft above hard error = %v, want ErrSoftExceedsHard", err)
	}
	if _, err := g.RegisterResource("nofile", 10, 50, 60); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("inherited above hard error = %v, want ErrInvalidLimit", err)
	}
	if _, err := g.RegisterResource("nofile", 10, 0, 0); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("zero hard limit error = %v, want ErrInvalidLimit", err)
	}
	triple := registerResource(t, g, "nofile", 100, 200, 150)
	if triple.Resource != "nofile" || triple.Soft != 100 || triple.Hard != 200 || triple.Inherited != 150 {
		t.Fatalf("registered triple = %+v, want 100/200/150", triple)
	}
	if triple.BaseSoft != 100 || triple.Generation != 0 || triple.BoostActive {
		t.Fatalf("registered triple = %+v, want base 100 generation 0 without boost", triple)
	}
	if _, err := g.RegisterResource("nofile", 10, 20, 10); !errors.Is(err, impl.ErrResourceExists) {
		t.Fatalf("duplicate resource error = %v, want ErrResourceExists", err)
	}
	if record, ok := g.Limits("missing"); ok {
		t.Fatalf("Limits(missing) = %+v, want absent", record)
	}
}

func TestSetSoftLimitWithinHard(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 200, 150)
	lowered, err := g.SetSoftLimit("nofile", 50)
	if err != nil {
		t.Fatalf("SetSoftLimit(50) failed: %v", err)
	}
	if lowered.Soft != 50 || lowered.BaseSoft != 50 || lowered.Hard != 200 {
		t.Fatalf("triple after lowering soft = %+v, want soft 50 hard 200", lowered)
	}
	raised, err := g.SetSoftLimit("nofile", 180)
	if err != nil {
		t.Fatalf("SetSoftLimit(180) failed: %v", err)
	}
	if raised.Soft != 180 || raised.BaseSoft != 180 {
		t.Fatalf("triple after raising soft = %+v, want soft 180", raised)
	}
	if got := g.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0 for soft changes", got)
	}
	if _, err := g.SetSoftLimit("missing", 10); !errors.Is(err, impl.ErrUnknownResource) {
		t.Fatalf("unknown resource error = %v, want ErrUnknownResource", err)
	}
}

func TestSoftAboveHardRejected(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 200, 150)
	if _, err := g.SetSoftLimit("nofile", 201); !errors.Is(err, impl.ErrSoftExceedsHard) {
		t.Fatalf("soft above hard error = %v, want ErrSoftExceedsHard", err)
	}
	triple, ok := g.Limits("nofile")
	if !ok || triple.Soft != 100 || triple.BaseSoft != 100 {
		t.Fatalf("triple after rejected change = %+v, want soft 100", triple)
	}
}

func TestLowerHardClampsSoft(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 200, 150)
	if _, err := g.SetSoftLimit("nofile", 180); err != nil {
		t.Fatalf("SetSoftLimit(180) failed: %v", err)
	}
	triple, err := g.LowerHardLimit("nofile", 120)
	if err != nil {
		t.Fatalf("LowerHardLimit(120) failed: %v", err)
	}
	if triple.Hard != 120 || triple.Soft != 120 || triple.BaseSoft != 120 {
		t.Fatalf("triple after lowering hard = %+v, want soft and hard 120", triple)
	}
	if got := g.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	events := g.AuditEvents()
	if len(events) != 2 {
		t.Fatalf("audit events = %+v, want two records", events)
	}
	if events[0].Kind != impl.KindHardLowered || events[0].From != 200 || events[0].To != 120 {
		t.Fatalf("first audit event = %+v, want hard_lowered 200 -> 120", events[0])
	}
	if events[1].Kind != impl.KindSoftClamped || events[1].From != 180 || events[1].To != 120 {
		t.Fatalf("second audit event = %+v, want soft_clamped 180 -> 120", events[1])
	}
}

func TestLowerHardIdempotent(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 200, 150)
	if _, err := g.LowerHardLimit("nofile", 120); err != nil {
		t.Fatalf("first LowerHardLimit failed: %v", err)
	}
	eventsAfterFirst := len(g.AuditEvents())
	second, err := g.LowerHardLimit("nofile", 120)
	if err != nil {
		t.Fatalf("second LowerHardLimit failed: %v", err)
	}
	if second.Hard != 120 {
		t.Fatalf("second lowering triple = %+v, want hard 120", second)
	}
	if got := g.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 after repeated lowering", got)
	}
	if got := len(g.AuditEvents()); got != eventsAfterFirst {
		t.Fatalf("audit events = %d, want %d after idempotent lowering", got, eventsAfterFirst)
	}
}

func TestRaiseHardDeniedEvenPrivileged(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 200, 150)
	if _, err := g.RaiseHardLimit("nofile", 400, true); !errors.Is(err, impl.ErrHardRaiseDenied) {
		t.Fatalf("privileged raise error = %v, want ErrHardRaiseDenied", err)
	}
	triple, ok := g.Limits("nofile")
	if !ok || triple.Hard != 200 {
		t.Fatalf("triple after denied raise = %+v, want hard 200", triple)
	}
	events := g.AuditEvents()
	if len(events) != 1 {
		t.Fatalf("audit events = %+v, want one record", events)
	}
	event := events[0]
	if event.Kind != impl.KindHardRaiseDenied || event.From != 200 || event.To != 400 || !event.Privileged {
		t.Fatalf("audit event = %+v, want hard_raise_denied 200 -> 400 with privilege", event)
	}
}

func TestLowerThenRaiseRejected(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 200, 150)
	if _, err := g.LowerHardLimit("nofile", 80); err != nil {
		t.Fatalf("LowerHardLimit(80) failed: %v", err)
	}
	if _, err := g.RaiseHardLimit("nofile", 200, false); !errors.Is(err, impl.ErrHardRaiseDenied) {
		t.Fatalf("raise back error = %v, want ErrHardRaiseDenied", err)
	}
	triple, ok := g.Limits("nofile")
	if !ok || triple.Hard != 80 || triple.Soft != 80 {
		t.Fatalf("triple after rejected raise = %+v, want soft and hard 80", triple)
	}
}

func TestTemporaryBoostRaisesEffectiveSoft(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 200, 150)
	triple, err := g.GrantTemporaryBoost("nofile", 150, 3)
	if err != nil {
		t.Fatalf("GrantTemporaryBoost failed: %v", err)
	}
	if triple.Soft != 150 || triple.BaseSoft != 100 || triple.Hard != 200 {
		t.Fatalf("triple after boost = %+v, want effective 150 base 100 hard 200", triple)
	}
	if !triple.BoostActive || triple.BoostTicksLeft != 3 {
		t.Fatalf("boost bookkeeping = %+v, want active with 3 ticks", triple)
	}
	if got := g.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0 for a temporary boost", got)
	}
}

func TestBoostExpiresWithTicks(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 200, 150)
	if _, err := g.GrantTemporaryBoost("nofile", 150, 3); err != nil {
		t.Fatalf("GrantTemporaryBoost failed: %v", err)
	}
	if got := g.AdvanceTicks(2); got != 0 {
		t.Fatalf("AdvanceTicks(2) = %d, want 0", got)
	}
	triple, ok := g.Limits("nofile")
	if !ok || triple.Soft != 150 || triple.BoostTicksLeft != 1 {
		t.Fatalf("triple after two ticks = %+v, want effective 150 with 1 tick left", triple)
	}
	if got := g.AdvanceTicks(1); got != 1 {
		t.Fatalf("AdvanceTicks(1) = %d, want 1 expired boost", got)
	}
	triple, ok = g.Limits("nofile")
	if !ok || triple.Soft != 100 || triple.BoostActive {
		t.Fatalf("triple after expiry = %+v, want base soft 100 without boost", triple)
	}
	events := g.AuditEvents()
	if len(events) != 2 || events[1].Kind != impl.KindBoostExpired {
		t.Fatalf("audit events = %+v, want boost_granted then boost_expired", events)
	}
}

func TestBoostValidation(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 200, 150)
	if _, err := g.GrantTemporaryBoost("nofile", 250, 2); !errors.Is(err, impl.ErrSoftExceedsHard) {
		t.Fatalf("boost above hard error = %v, want ErrSoftExceedsHard", err)
	}
	if _, err := g.GrantTemporaryBoost("nofile", 90, 2); !errors.Is(err, impl.ErrInvalidBoost) {
		t.Fatalf("boost below base error = %v, want ErrInvalidBoost", err)
	}
	if _, err := g.GrantTemporaryBoost("nofile", 150, 0); !errors.Is(err, impl.ErrInvalidBoost) {
		t.Fatalf("zero ticks error = %v, want ErrInvalidBoost", err)
	}
	if _, err := g.GrantTemporaryBoost("nofile", 150, 9); !errors.Is(err, impl.ErrInvalidBoost) {
		t.Fatalf("oversized ticks error = %v, want ErrInvalidBoost", err)
	}
	if _, err := g.GrantTemporaryBoost("missing", 150, 1); !errors.Is(err, impl.ErrUnknownResource) {
		t.Fatalf("unknown resource boost error = %v, want ErrUnknownResource", err)
	}
	if got := len(g.AuditEvents()); got != 0 {
		t.Fatalf("audit events = %d, want 0 after rejected boosts", got)
	}
}

func TestExecDropsBoosts(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 200, 150)
	if _, err := g.GrantTemporaryBoost("nofile", 150, 4); err != nil {
		t.Fatalf("GrantTemporaryBoost failed: %v", err)
	}
	result, err := g.ExecSettlement()
	if err != nil {
		t.Fatalf("ExecSettlement failed: %v", err)
	}
	if result.DroppedBoosts != 1 {
		t.Fatalf("DroppedBoosts = %d, want 1", result.DroppedBoosts)
	}
	if result.ImageGeneration != 1 {
		t.Fatalf("ImageGeneration = %d, want 1", result.ImageGeneration)
	}
	if len(result.Limits) != 1 {
		t.Fatalf("result limits = %+v, want one resource", result.Limits)
	}
	if result.Limits[0].Soft != 100 || result.Limits[0].Hard != 200 || result.Limits[0].Inherited != 200 {
		t.Fatalf("settled limit = %+v, want soft 100 hard 200 inherited 200", result.Limits[0])
	}
	triple, ok := g.Limits("nofile")
	if !ok || triple.Soft != 100 || triple.BoostActive || triple.Inherited != 200 || triple.Generation != 1 {
		t.Fatalf("triple after exec = %+v, want settled image", triple)
	}
	events := g.AuditEvents()
	if len(events) != 2 || events[1].Kind != impl.KindExecSettled {
		t.Fatalf("audit events = %+v, want boost_granted then exec_settled", events)
	}
}

func TestExecWithoutBoost(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 200, 150)
	result, err := g.ExecSettlement()
	if err != nil {
		t.Fatalf("ExecSettlement failed: %v", err)
	}
	if result.DroppedBoosts != 0 {
		t.Fatalf("DroppedBoosts = %d, want 0", result.DroppedBoosts)
	}
	if result.ImageGeneration != 1 {
		t.Fatalf("ImageGeneration = %d, want 1", result.ImageGeneration)
	}
	if got := g.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestConcurrentSameLoweringSingleGeneration(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 200, 150)
	const workers = 16
	triples := make([]impl.RlimitTriple, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			triples[i], errs[i] = g.LowerHardLimit("nofile", 120)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d error = %v", i, errs[i])
		}
		if triples[i].Hard != 120 {
			t.Fatalf("worker %d triple = %+v, want hard 120", i, triples[i])
		}
	}
	if got := g.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want exactly one generation change", got)
	}
	triple, ok := g.Limits("nofile")
	if !ok || triple.Hard != 120 || triple.Soft > triple.Hard {
		t.Fatalf("final triple = %+v, want hard 120 with soft not above it", triple)
	}
}

func TestSnapshotRestore(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 300, 200)
	if _, err := g.SetSoftLimit("nofile", 180); err != nil {
		t.Fatalf("SetSoftLimit failed: %v", err)
	}
	if _, err := g.LowerHardLimit("nofile", 250); err != nil {
		t.Fatalf("LowerHardLimit failed: %v", err)
	}
	if _, err := g.GrantTemporaryBoost("nofile", 240, 3); err != nil {
		t.Fatalf("GrantTemporaryBoost failed: %v", err)
	}
	before, ok := g.Limits("nofile")
	if !ok {
		t.Fatalf("Limits(nofile) missing before snapshot")
	}
	generationBefore := g.Generation()
	eventsBefore := len(g.AuditEvents())
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after, ok := restored.Limits("nofile")
	if !ok || after != before {
		t.Fatalf("restored triple = %+v, want %+v", after, before)
	}
	if got := restored.Generation(); got != generationBefore {
		t.Fatalf("restored Generation() = %d, want %d", got, generationBefore)
	}
	if got := len(restored.AuditEvents()); got != eventsBefore {
		t.Fatalf("restored audit events = %d, want %d", got, eventsBefore)
	}
	if got := restored.AdvanceTicks(2); got != 0 {
		t.Fatalf("AdvanceTicks(2) after restore = %d, want 0", got)
	}
	if active, ok := restored.Limits("nofile"); !ok || active.Soft != 240 {
		t.Fatalf("restored boost triple = %+v, want effective soft 240", active)
	}
	if got := restored.AdvanceTicks(1); got != 1 {
		t.Fatalf("AdvanceTicks(1) after restore = %d, want 1", got)
	}
	ended, ok := restored.Limits("nofile")
	if !ok || ended.Soft != 180 || ended.BoostActive {
		t.Fatalf("restored settled triple = %+v, want base soft 180", ended)
	}
	if err := restored.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("broken snapshot error = %v, want ErrBadSnapshot", err)
	}
	if after, ok := restored.Limits("nofile"); !ok || after != ended {
		t.Fatalf("triple after rejected restore = %+v, want %+v", after, ended)
	}
}

func TestAuditSequenceStable(t *testing.T) {
	g := newGuard()
	registerResource(t, g, "nofile", 100, 300, 200)
	if _, err := g.SetSoftLimit("nofile", 180); err != nil {
		t.Fatalf("SetSoftLimit failed: %v", err)
	}
	if _, err := g.LowerHardLimit("nofile", 150); err != nil {
		t.Fatalf("LowerHardLimit failed: %v", err)
	}
	if _, err := g.RaiseHardLimit("nofile", 400, false); !errors.Is(err, impl.ErrHardRaiseDenied) {
		t.Fatalf("raise error = %v, want ErrHardRaiseDenied", err)
	}
	if _, err := g.ExecSettlement(); err != nil {
		t.Fatalf("ExecSettlement failed: %v", err)
	}
	wantKinds := []string{
		impl.KindHardLowered,
		impl.KindSoftClamped,
		impl.KindHardRaiseDenied,
		impl.KindExecSettled,
	}
	events := g.AuditEvents()
	if len(events) != len(wantKinds) {
		t.Fatalf("audit events = %+v, want %d records", events, len(wantKinds))
	}
	for i, kind := range wantKinds {
		if events[i].Kind != kind {
			t.Fatalf("audit event %d kind = %q, want %q", i, events[i].Kind, kind)
		}
		if events[i].Seq != i+1 {
			t.Fatalf("audit event %d seq = %d, want %d", i, events[i].Seq, i+1)
		}
	}
}
