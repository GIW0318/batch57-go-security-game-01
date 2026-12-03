package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-03"
)

func mixLimits(slots, tails, buses, preempts, tailFrames int) impl.MixLimits {
	return impl.MixLimits{
		SlotsPerBus:      slots,
		TailsPerBus:      tails,
		MaxBuses:         buses,
		PreemptsPerFrame: preempts,
		TailFrames:       tailFrames,
	}
}

func newVoicePreemptor(t *testing.T, limits impl.MixLimits) *impl.MixVoicePreemptor {
	t.Helper()
	p, err := impl.NewMixVoicePreemptor(limits)
	if err != nil {
		t.Fatalf("NewMixVoicePreemptor(%+v) failed: %v", limits, err)
	}
	return p
}

func requestVoice(t *testing.T, p *impl.MixVoicePreemptor, id, bus string, priority int, protected bool) impl.VoiceState {
	t.Helper()
	state, err := p.Request(impl.VoiceRequest{ID: id, Bus: bus, Priority: priority, Protected: protected})
	if err != nil {
		t.Fatalf("Request(%q, %q, %d) failed: %v", id, bus, priority, err)
	}
	return state
}

func TestNewValidatesLimits(t *testing.T) {
	cases := []impl.MixLimits{
		mixLimits(0, 2, 2, 2, 2),
		mixLimits(2, 0, 2, 2, 2),
		mixLimits(2, 2, 0, 2, 2),
		mixLimits(2, 2, 2, -1, 2),
		mixLimits(2, 2, 2, 2, 0),
	}
	for _, limits := range cases {
		if _, err := impl.NewMixVoicePreemptor(limits); !errors.Is(err, impl.ErrInvalidLimits) {
			t.Fatalf("NewMixVoicePreemptor(%+v) error = %v, want ErrInvalidLimits", limits, err)
		}
	}
	limits := mixLimits(2, 2, 2, 2, 2)
	p := newVoicePreemptor(t, limits)
	if got := p.Limits(); got != limits {
		t.Fatalf("Limits() = %+v, want %+v", got, limits)
	}
}

func TestRequestUsesFreeSlot(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(2, 2, 2, 2, 2))
	a := requestVoice(t, p, "a", "sfx", 1, false)
	b := requestVoice(t, p, "b", "sfx", 1, false)
	if a.State != impl.VoiceResident || b.State != impl.VoiceResident {
		t.Fatalf("states = %q, %q; want resident", a.State, b.State)
	}
	if a.Slot == b.Slot {
		t.Fatalf("slots = %d, %d; want distinct", a.Slot, b.Slot)
	}
	if got := len(p.Active()); got != 2 {
		t.Fatalf("active = %d, want 2", got)
	}
	if _, err := p.Request(impl.VoiceRequest{ID: "c", Bus: "sfx", Priority: 1}); !errors.Is(err, impl.ErrNoSlot) {
		t.Fatalf("third request error = %v, want ErrNoSlot", err)
	}
	if p.Stats().Accepted != 2 || p.Stats().Rejected != 1 {
		t.Fatalf("stats = %+v, want 2 accepted and 1 rejected", p.Stats())
	}
}

func TestStrictlyHigherPriorityPreemptsLowest(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(1, 1, 2, 2, 2))
	a := requestVoice(t, p, "a", "sfx", 3, false)
	b := requestVoice(t, p, "b", "sfx", 5, false)
	if b.State != impl.VoiceResident || b.Slot != a.Slot {
		t.Fatalf("preempting voice = %+v, want resident in slot %d", b, a.Slot)
	}
	victim, ok := p.Explain("a")
	if !ok || victim.State != impl.VoiceSettling || victim.TailLeft != 2 {
		t.Fatalf("victim = %+v, %v; want settling with two tail frames", victim, ok)
	}
	if got := p.Active(); len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("active = %+v, want only b", got)
	}
	if p.Stats().Preemptions != 1 {
		t.Fatalf("preemptions = %d, want 1", p.Stats().Preemptions)
	}
}

func TestEqualPriorityDoesNotPreempt(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(1, 2, 2, 2, 2))
	requestVoice(t, p, "a", "sfx", 3, false)
	if _, err := p.Request(impl.VoiceRequest{ID: "b", Bus: "sfx", Priority: 3}); !errors.Is(err, impl.ErrNoSlot) {
		t.Fatalf("equal priority error = %v, want ErrNoSlot", err)
	}
	state, ok := p.Explain("a")
	if !ok || state.State != impl.VoiceResident {
		t.Fatalf("resident voice = %+v, %v; want untouched", state, ok)
	}
	if p.Stats().Preemptions != 0 {
		t.Fatalf("preemptions = %d, want 0", p.Stats().Preemptions)
	}
}

func TestLowerPriorityRejected(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(1, 2, 2, 2, 2))
	requestVoice(t, p, "a", "sfx", 5, false)
	if _, err := p.Request(impl.VoiceRequest{ID: "b", Bus: "sfx", Priority: 3}); !errors.Is(err, impl.ErrNoSlot) {
		t.Fatalf("lower priority error = %v, want ErrNoSlot", err)
	}
	if state, _ := p.Explain("a"); state.State != impl.VoiceResident {
		t.Fatalf("resident voice = %+v, want untouched", state)
	}
}

func TestProtectedVoiceNotVictim(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(2, 2, 2, 2, 2))
	requestVoice(t, p, "a", "sfx", 1, true)
	requestVoice(t, p, "b", "sfx", 1, false)
	requestVoice(t, p, "c", "sfx", 9, false)
	if state, ok := p.Explain("a"); !ok || state.State != impl.VoiceResident {
		t.Fatalf("protected voice = %+v, %v; want resident", state, ok)
	}
	if state, ok := p.Explain("b"); !ok || state.State != impl.VoiceSettling {
		t.Fatalf("unprotected voice = %+v, %v; want settling", state, ok)
	}
	active := p.Active()
	if len(active) != 2 || active[0].ID != "a" || active[1].ID != "c" {
		t.Fatalf("active = %+v, want a and c", active)
	}
}

func TestPreemptBudgetPerFrame(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(2, 2, 2, 1, 2))
	requestVoice(t, p, "a", "sfx", 1, false)
	requestVoice(t, p, "b", "sfx", 2, false)
	requestVoice(t, p, "c", "sfx", 5, false)
	if _, err := p.Request(impl.VoiceRequest{ID: "d", Bus: "sfx", Priority: 6}); !errors.Is(err, impl.ErrPreemptBudget) {
		t.Fatalf("second preemption error = %v, want ErrPreemptBudget", err)
	}
	p.AdvanceTick()
	if _, err := p.Request(impl.VoiceRequest{ID: "d", Bus: "sfx", Priority: 6}); err != nil {
		t.Fatalf("request after tick failed: %v", err)
	}
	if state, ok := p.Explain("d"); !ok || state.State != impl.VoiceResident {
		t.Fatalf("voice d = %+v, %v; want resident", state, ok)
	}
}

func TestTailBudgetAndTailFrames(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(1, 1, 2, 5, 2))
	requestVoice(t, p, "a", "sfx", 1, false)
	requestVoice(t, p, "b", "sfx", 2, false)
	if _, err := p.Request(impl.VoiceRequest{ID: "c", Bus: "sfx", Priority: 3}); !errors.Is(err, impl.ErrTailBudget) {
		t.Fatalf("tail budget error = %v, want ErrTailBudget", err)
	}
	if state, _ := p.Explain("b"); state.State != impl.VoiceResident {
		t.Fatalf("voice b = %+v, want resident while tail budget is full", state)
	}
	first := p.AdvanceTick()
	if first.Settling != 1 || first.TailsFinished != 0 {
		t.Fatalf("first tick = %+v, want one settling voice and no finished tail", first)
	}
	second := p.AdvanceTick()
	if second.Settling != 0 || second.TailsFinished != 1 {
		t.Fatalf("second tick = %+v, want the tail finished", second)
	}
	if state, ok := p.Explain("a"); !ok || state.State != impl.VoiceReleased {
		t.Fatalf("voice a = %+v, %v; want released", state, ok)
	}
	requestVoice(t, p, "c", "sfx", 3, false)
	if state, ok := p.Explain("b"); !ok || state.State != impl.VoiceSettling {
		t.Fatalf("voice b = %+v, %v; want settling after tail budget freed", state, ok)
	}
}

func TestTailNotAudible(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(1, 1, 2, 2, 2))
	requestVoice(t, p, "a", "sfx", 1, false)
	requestVoice(t, p, "b", "sfx", 4, false)
	active := p.Active()
	if len(active) != 1 || active[0].ID != "b" {
		t.Fatalf("active = %+v, want only b", active)
	}
	report, ok := p.BusReport("sfx")
	if !ok {
		t.Fatalf("BusReport(sfx) ok = false, want true")
	}
	if report.Slots != 1 || report.Audible != 1 || report.Settling != 1 {
		t.Fatalf("bus report = %+v, want one slot, one audible and one settling", report)
	}
}

func TestReleaseIdempotent(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(1, 1, 2, 2, 2))
	requestVoice(t, p, "a", "sfx", 1, false)
	first, err := p.Release("a")
	if err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if first.State != impl.VoiceReleased {
		t.Fatalf("released state = %+v, want released", first)
	}
	second, err := p.Release("a")
	if err != nil {
		t.Fatalf("second Release failed: %v", err)
	}
	if second.State != impl.VoiceReleased || second.ID != "a" {
		t.Fatalf("second release = %+v, want same released voice", second)
	}
	if _, err := p.Release("missing"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("missing release error = %v, want ErrVoiceNotFound", err)
	}
	if got := len(p.Active()); got != 0 {
		t.Fatalf("active = %d, want 0", got)
	}
	requestVoice(t, p, "a", "sfx", 1, false)
	if state, ok := p.Explain("a"); !ok || state.State != impl.VoiceResident {
		t.Fatalf("re-requested voice = %+v, %v; want resident", state, ok)
	}
}

func TestSetProtectAndPriority(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(2, 2, 2, 2, 2))
	requestVoice(t, p, "a", "sfx", 5, false)
	requestVoice(t, p, "b", "sfx", 1, false)
	if err := p.SetProtect("a", true); err != nil {
		t.Fatalf("SetProtect failed: %v", err)
	}
	requestVoice(t, p, "c", "sfx", 9, false)
	if state, _ := p.Explain("a"); state.State != impl.VoiceResident {
		t.Fatalf("protected voice a = %+v, want resident", state)
	}
	if state, _ := p.Explain("b"); state.State != impl.VoiceSettling {
		t.Fatalf("voice b = %+v, want settling", state)
	}
	if err := p.SetProtect("missing", true); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("missing protect error = %v, want ErrVoiceNotFound", err)
	}
	if err := p.SetPriority("missing", 1); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("missing priority error = %v, want ErrVoiceNotFound", err)
	}
	if err := p.SetPriority("b", 3); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("settling priority error = %v, want ErrVoiceNotFound", err)
	}
}

func TestBusLimit(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(2, 2, 1, 2, 2))
	requestVoice(t, p, "a", "sfx", 1, false)
	if _, err := p.Request(impl.VoiceRequest{ID: "b", Bus: "music", Priority: 1}); !errors.Is(err, impl.ErrBusLimit) {
		t.Fatalf("second bus error = %v, want ErrBusLimit", err)
	}
	if _, ok := p.BusReport("music"); ok {
		t.Fatalf("BusReport(music) ok = true, want false")
	}
	report, ok := p.BusReport("sfx")
	if !ok || report.Slots != 2 || report.Audible != 1 {
		t.Fatalf("BusReport(sfx) = %+v, %v; want two slots and one audible", report, ok)
	}
}

func TestConcurrentRequestsRespectSlots(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(4, 2, 2, 0, 2))
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := p.Request(impl.VoiceRequest{ID: fmt.Sprintf("v-%d", index), Bus: "sfx", Priority: 1})
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	accepted := 0
	rejected := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrNoSlot):
			rejected++
		default:
			t.Fatalf("unexpected request error: %v", err)
		}
	}
	if accepted != 4 || rejected != workers-4 {
		t.Fatalf("accepted = %d, rejected = %d; want 4 and %d", accepted, rejected, workers-4)
	}
	if got := len(p.Active()); got != 4 {
		t.Fatalf("active = %d, want 4", got)
	}
	if p.Stats().Accepted != 4 || p.Stats().Rejected != workers-4 {
		t.Fatalf("stats = %+v, want 4 accepted and %d rejected", p.Stats(), workers-4)
	}
}

func TestSnapshotRestoreKeepsTails(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(1, 1, 2, 2, 2))
	requestVoice(t, p, "a", "sfx", 1, false)
	requestVoice(t, p, "b", "sfx", 2, false)
	blob, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	p.AdvanceTick()
	p.AdvanceTick()
	if state, _ := p.Explain("a"); state.State != impl.VoiceReleased {
		t.Fatalf("voice a after ticks = %+v, want released", state)
	}
	if err := p.Restore(blob); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := p.Explain("a")
	if !ok || state.State != impl.VoiceSettling || state.TailLeft != 2 {
		t.Fatalf("restored voice a = %+v, %v; want settling with two tail frames", state, ok)
	}
	if err := p.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if state, _ := p.Explain("a"); state.State != impl.VoiceSettling || state.TailLeft != 2 {
		t.Fatalf("voice a after bad restore = %+v, want unchanged", state)
	}
	first := p.AdvanceTick()
	if first.Settling != 1 {
		t.Fatalf("first tick after restore = %+v, want one settling voice", first)
	}
	second := p.AdvanceTick()
	if second.TailsFinished != 1 {
		t.Fatalf("second tick after restore = %+v, want tail finished", second)
	}
}

func TestStatsAndTickReport(t *testing.T) {
	p := newVoicePreemptor(t, mixLimits(1, 1, 2, 1, 1))
	requestVoice(t, p, "a", "sfx", 1, false)
	requestVoice(t, p, "b", "sfx", 4, false)
	if _, err := p.Request(impl.VoiceRequest{ID: "c", Bus: "sfx", Priority: 6}); !errors.Is(err, impl.ErrPreemptBudget) {
		t.Fatalf("budget error = %v, want ErrPreemptBudget", err)
	}
	stats := p.Stats()
	if stats.Accepted != 2 || stats.Rejected != 1 || stats.Preemptions != 1 {
		t.Fatalf("stats = %+v, want 2 accepted, 1 rejected, 1 preemption", stats)
	}
	report := p.AdvanceTick()
	if report.Frame != 1 || report.Audible != 1 || report.Settling != 0 || report.Preempts != 1 || report.TailsFinished != 1 {
		t.Fatalf("tick report = %+v, want frame 1 with one preemption and one finished tail", report)
	}
	if p.Stats().TailsFinished != 1 {
		t.Fatalf("tails finished = %d, want 1", p.Stats().TailsFinished)
	}
}
