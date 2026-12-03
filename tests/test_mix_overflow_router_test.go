package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-04"
)

func newRouter(t *testing.T, cfg impl.RouterConfig) *impl.MixOverflowRouter {
	t.Helper()
	r, err := impl.NewMixOverflowRouter(cfg)
	if err != nil {
		t.Fatalf("NewMixOverflowRouter(%+v) failed: %v", cfg, err)
	}
	if r == nil {
		t.Fatalf("NewMixOverflowRouter(%+v) returned nil", cfg)
	}
	return r
}

func defaultRouter(t *testing.T) *impl.MixOverflowRouter {
	t.Helper()
	return newRouter(t, impl.RouterConfig{PriorityThreshold: 2, MaxOverflowsPerFrame: 4})
}

func addBus(t *testing.T, r *impl.MixOverflowRouter, busID, parentID string, budget int) impl.BusNode {
	t.Helper()
	bus, err := r.AddBus(busID, parentID, budget)
	if err != nil {
		t.Fatalf("AddBus(%q, %q, %d) failed: %v", busID, parentID, budget, err)
	}
	return bus
}

func addVoice(t *testing.T, r *impl.MixOverflowRouter, voiceID, busID string, priority int) impl.Voice {
	t.Helper()
	voice, err := r.AddVoice(voiceID, busID, priority)
	if err != nil {
		t.Fatalf("AddVoice(%q, %q, %d) failed: %v", voiceID, busID, priority, err)
	}
	return voice
}

func requestVoice(t *testing.T, r *impl.MixOverflowRouter, voiceID string) impl.VoicePlacement {
	t.Helper()
	placement, err := r.RequestVoice(voiceID)
	if err != nil {
		t.Fatalf("RequestVoice(%q) failed: %v", voiceID, err)
	}
	return placement
}

func mustBus(t *testing.T, r *impl.MixOverflowRouter, busID string) impl.BusNode {
	t.Helper()
	bus, ok := r.BusState(busID)
	if !ok {
		t.Fatalf("BusState(%q) not found", busID)
	}
	return bus
}

func TestAddBusValidation(t *testing.T) {
	r := defaultRouter(t)
	if _, err := r.AddBus("  ", "", 1); !errors.Is(err, impl.ErrInvalidBus) {
		t.Fatalf("blank bus error = %v, want ErrInvalidBus", err)
	}
	if _, err := r.AddBus("master", "", -1); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("negative budget error = %v, want ErrInvalidBudget", err)
	}
	root := addBus(t, r, "master", "", 4)
	if root.ParentID != "" || root.Budget != 4 || root.Used != 0 {
		t.Fatalf("root bus = %+v, want empty root with budget 4", root)
	}
	if _, err := r.AddBus("other-root", "", 4); !errors.Is(err, impl.ErrRootExists) {
		t.Fatalf("second root error = %v, want ErrRootExists", err)
	}
	if _, err := r.AddBus("voice-bus", "missing", 2); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrBusNotFound", err)
	}
	child := addBus(t, r, "voice-bus", "master", 2)
	if child.ParentID != "master" {
		t.Fatalf("child parent = %q, want master", child.ParentID)
	}
	if _, err := r.AddBus("voice-bus", "master", 2); !errors.Is(err, impl.ErrBusExists) {
		t.Fatalf("duplicate bus error = %v, want ErrBusExists", err)
	}
}

func TestAddVoiceValidation(t *testing.T) {
	r := defaultRouter(t)
	addBus(t, r, "master", "", 4)
	if _, err := r.AddVoice("  ", "master", 1); !errors.Is(err, impl.ErrInvalidVoice) {
		t.Fatalf("blank voice error = %v, want ErrInvalidVoice", err)
	}
	if _, err := r.AddVoice("v1", "missing", 1); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("unknown bus error = %v, want ErrBusNotFound", err)
	}
	if _, err := r.AddVoice("v1", "master", -1); !errors.Is(err, impl.ErrInvalidVoice) {
		t.Fatalf("negative priority error = %v, want ErrInvalidVoice", err)
	}
	voice := addVoice(t, r, "v1", "master", 3)
	if voice.State != impl.VoiceIdle || voice.BusID != "master" || voice.Overflow {
		t.Fatalf("new voice = %+v, want idle on master", voice)
	}
	if _, err := r.AddVoice("v1", "master", 3); !errors.Is(err, impl.ErrVoiceExists) {
		t.Fatalf("duplicate voice error = %v, want ErrVoiceExists", err)
	}
}

func TestDirectPlacementConsumesOwnBudget(t *testing.T) {
	r := defaultRouter(t)
	addBus(t, r, "master", "", 4)
	addVoice(t, r, "v1", "master", 5)
	placement := requestVoice(t, r, "v1")
	if placement.VoiceID != "v1" || placement.BusID != "master" || placement.CarrierBusID != "master" {
		t.Fatalf("placement = %+v, want direct on master", placement)
	}
	if placement.Overflow || placement.MeteredBusID != "master" || placement.Frame != 0 {
		t.Fatalf("placement = %+v, want direct metered on master at frame 0", placement)
	}
	if bus := mustBus(t, r, "master"); bus.Used != 1 {
		t.Fatalf("master used = %d, want 1", bus.Used)
	}
	voice, ok := r.VoiceState("v1")
	if !ok || voice.State != impl.VoicePlaced || voice.CarrierBusID != "master" {
		t.Fatalf("voice state = %+v, %v; want placed on master", voice, ok)
	}
}

func TestChildFullOverflowsToParent(t *testing.T) {
	r := defaultRouter(t)
	addBus(t, r, "master", "", 4)
	addBus(t, r, "child", "master", 1)
	addVoice(t, r, "v1", "child", 5)
	addVoice(t, r, "v2", "child", 5)
	requestVoice(t, r, "v1")
	placement := requestVoice(t, r, "v2")
	if !placement.Overflow || placement.CarrierBusID != "master" || placement.BusID != "child" {
		t.Fatalf("overflow placement = %+v, want v2 carried by master", placement)
	}
	child := mustBus(t, r, "child")
	if child.Used != 1 {
		t.Fatalf("child used = %d, want 1", child.Used)
	}
	master := mustBus(t, r, "master")
	if master.Used != 1 || master.OverflowReceived != 1 || master.OverflowActive != 1 {
		t.Fatalf("master = %+v, want used 1 with one active overflow", master)
	}
}

func TestMeterKeepsAtomicBus(t *testing.T) {
	r := defaultRouter(t)
	addBus(t, r, "master", "", 4)
	addBus(t, r, "child", "master", 1)
	addVoice(t, r, "v1", "child", 5)
	addVoice(t, r, "v2", "child", 5)
	requestVoice(t, r, "v1")
	requestVoice(t, r, "v2")
	meter, err := r.Meter("v2")
	if err != nil {
		t.Fatalf("Meter(v2) failed: %v", err)
	}
	if meter.MeteredBusID != "child" {
		t.Fatalf("metered bus = %q, want child", meter.MeteredBusID)
	}
	if meter.CarrierBusID != "master" || !meter.Overflow {
		t.Fatalf("meter carrier = %q overflow %v, want master and true", meter.CarrierBusID, meter.Overflow)
	}
}

func TestExplainReportsDirectAndOverflow(t *testing.T) {
	r := defaultRouter(t)
	addBus(t, r, "master", "", 4)
	addBus(t, r, "child", "master", 1)
	addVoice(t, r, "v1", "child", 5)
	addVoice(t, r, "v2", "child", 5)
	requestVoice(t, r, "v1")
	requestVoice(t, r, "v2")
	explain, err := r.Explain("v1")
	if err != nil {
		t.Fatalf("Explain(v1) failed: %v", err)
	}
	if !explain.Placed || explain.Reason != impl.ReasonDirect {
		t.Fatalf("explain v1 = %+v, want placed direct", explain)
	}
	explain, err = r.Explain("v2")
	if err != nil {
		t.Fatalf("Explain(v2) failed: %v", err)
	}
	if !explain.Placed || explain.Reason != impl.ReasonOverflowParent {
		t.Fatalf("explain v2 = %+v, want placed overflow", explain)
	}
}

func TestRootBusFullCannotOverflow(t *testing.T) {
	r := defaultRouter(t)
	addBus(t, r, "master", "", 1)
	addVoice(t, r, "v1", "master", 5)
	addVoice(t, r, "v2", "master", 5)
	requestVoice(t, r, "v1")
	if _, err := r.RequestVoice("v2"); !errors.Is(err, impl.ErrBusFull) {
		t.Fatalf("root overflow error = %v, want ErrBusFull", err)
	}
	explain, err := r.Explain("v2")
	if err != nil {
		t.Fatalf("Explain(v2) failed: %v", err)
	}
	if explain.Placed || explain.Reason != impl.ReasonNoParent {
		t.Fatalf("explain v2 = %+v, want not placed without parent", explain)
	}
	if bus := mustBus(t, r, "master"); bus.Used != 1 {
		t.Fatalf("master used = %d, want 1", bus.Used)
	}
	if voice, ok := r.VoiceState("v2"); !ok || voice.State != impl.VoiceIdle {
		t.Fatalf("voice v2 = %+v, %v; want idle", voice, ok)
	}
}

func TestBelowPriorityThresholdRejected(t *testing.T) {
	r := defaultRouter(t)
	addBus(t, r, "master", "", 4)
	addBus(t, r, "child", "master", 1)
	addVoice(t, r, "v1", "child", 5)
	addVoice(t, r, "v2", "child", 1)
	requestVoice(t, r, "v1")
	if _, err := r.RequestVoice("v2"); !errors.Is(err, impl.ErrBusFull) {
		t.Fatalf("low priority overflow error = %v, want ErrBusFull", err)
	}
	explain, err := r.Explain("v2")
	if err != nil {
		t.Fatalf("Explain(v2) failed: %v", err)
	}
	if explain.Reason != impl.ReasonBelowPriority {
		t.Fatalf("explain reason = %q, want %q", explain.Reason, impl.ReasonBelowPriority)
	}
	if bus := mustBus(t, r, "master"); bus.Used != 0 {
		t.Fatalf("master used = %d, want 0", bus.Used)
	}
}

func TestFrameOverflowBudgetResets(t *testing.T) {
	r := newRouter(t, impl.RouterConfig{PriorityThreshold: 0, MaxOverflowsPerFrame: 2})
	addBus(t, r, "master", "", 4)
	addBus(t, r, "child", "master", 1)
	for _, id := range []string{"v1", "v2", "v3", "v4"} {
		addVoice(t, r, id, "child", 0)
	}
	requestVoice(t, r, "v1")
	requestVoice(t, r, "v2")
	requestVoice(t, r, "v3")
	if got := r.FrameOverflows(); got != 2 {
		t.Fatalf("FrameOverflows() = %d, want 2", got)
	}
	if _, err := r.RequestVoice("v4"); !errors.Is(err, impl.ErrBusFull) {
		t.Fatalf("over budget request error = %v, want ErrBusFull", err)
	}
	explain, err := r.Explain("v4")
	if err != nil {
		t.Fatalf("Explain(v4) failed: %v", err)
	}
	if explain.Reason != impl.ReasonFrameOverflowBudget {
		t.Fatalf("explain reason = %q, want %q", explain.Reason, impl.ReasonFrameOverflowBudget)
	}
	if frame := r.AdvanceFrame(); frame != 1 {
		t.Fatalf("AdvanceFrame() = %d, want 1", frame)
	}
	if got := r.FrameOverflows(); got != 0 {
		t.Fatalf("FrameOverflows() after advance = %d, want 0", got)
	}
	requestVoice(t, r, "v4")
	if bus := mustBus(t, r, "master"); bus.Used != 3 {
		t.Fatalf("master used = %d, want 3", bus.Used)
	}
}

func TestSetBudgetValidationAndGrowth(t *testing.T) {
	r := defaultRouter(t)
	addBus(t, r, "master", "", 4)
	addBus(t, r, "child", "master", 1)
	addVoice(t, r, "v1", "child", 5)
	addVoice(t, r, "v2", "child", 5)
	addVoice(t, r, "v3", "child", 5)
	requestVoice(t, r, "v1")
	if _, err := r.SetBudget("child", -1); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("negative budget error = %v, want ErrInvalidBudget", err)
	}
	if _, err := r.SetBudget("child", 0); !errors.Is(err, impl.ErrBudgetBelowUsed) {
		t.Fatalf("budget below used error = %v, want ErrBudgetBelowUsed", err)
	}
	grown, err := r.SetBudget("child", 2)
	if err != nil {
		t.Fatalf("SetBudget(child, 2) failed: %v", err)
	}
	if grown.Budget != 2 || grown.Used != 1 {
		t.Fatalf("grown bus = %+v, want budget 2 used 1", grown)
	}
	direct := requestVoice(t, r, "v2")
	if direct.Overflow {
		t.Fatalf("second placement = %+v, want direct after growth", direct)
	}
	overflow := requestVoice(t, r, "v3")
	if !overflow.Overflow {
		t.Fatalf("third placement = %+v, want overflow after budget fill", overflow)
	}
}

func TestReleaseDirectIsIdempotent(t *testing.T) {
	r := defaultRouter(t)
	addBus(t, r, "master", "", 2)
	addVoice(t, r, "v1", "master", 3)
	addVoice(t, r, "v2", "master", 3)
	requestVoice(t, r, "v1")
	released, err := r.Release("v1")
	if err != nil {
		t.Fatalf("Release(v1) failed: %v", err)
	}
	if released.VoiceID != "v1" || released.CarrierBusID != "master" {
		t.Fatalf("release = %+v, want v1 released from master", released)
	}
	if bus := mustBus(t, r, "master"); bus.Used != 0 {
		t.Fatalf("master used after release = %d, want 0", bus.Used)
	}
	again, err := r.Release("v1")
	if err != nil {
		t.Fatalf("second Release(v1) failed: %v", err)
	}
	if again.CarrierBusID != released.CarrierBusID {
		t.Fatalf("second release = %+v, want %+v", again, released)
	}
	if bus := mustBus(t, r, "master"); bus.Used != 0 {
		t.Fatalf("master used after repeated release = %d, want 0", bus.Used)
	}
	if _, err := r.Release("v2"); !errors.Is(err, impl.ErrVoiceNotPlaced) {
		t.Fatalf("release idle voice error = %v, want ErrVoiceNotPlaced", err)
	}
}

func TestRequestVoiceIsIdempotent(t *testing.T) {
	r := defaultRouter(t)
	addBus(t, r, "master", "", 2)
	addVoice(t, r, "v1", "master", 3)
	first := requestVoice(t, r, "v1")
	second := requestVoice(t, r, "v1")
	if first != second {
		t.Fatalf("second request = %+v, want %+v", second, first)
	}
	if bus := mustBus(t, r, "master"); bus.Used != 1 {
		t.Fatalf("master used = %d, want 1", bus.Used)
	}
}

func TestConcurrentRequestHasSinglePlacement(t *testing.T) {
	r := defaultRouter(t)
	addBus(t, r, "master", "", 8)
	addVoice(t, r, "v1", "master", 3)
	const workers = 12
	var wg sync.WaitGroup
	placements := make([]impl.VoicePlacement, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			placements[idx], errs[idx] = r.RequestVoice("v1")
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if placements[i] != placements[0] {
			t.Fatalf("worker %d placement = %+v, want %+v", i, placements[i], placements[0])
		}
	}
	if bus := mustBus(t, r, "master"); bus.Used != 1 {
		t.Fatalf("master used = %d, want 1", bus.Used)
	}
}

func TestSnapshotRestoreKeepsPlacements(t *testing.T) {
	r := defaultRouter(t)
	addBus(t, r, "master", "", 4)
	addBus(t, r, "child", "master", 1)
	addVoice(t, r, "v1", "child", 5)
	addVoice(t, r, "v2", "child", 5)
	requestVoice(t, r, "v1")
	requestVoice(t, r, "v2")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := defaultRouter(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if bus := mustBus(t, restored, "master"); bus.Used != 1 || bus.OverflowActive != 1 {
		t.Fatalf("restored master = %+v, want used 1 active overflow 1", bus)
	}
	if bus := mustBus(t, restored, "child"); bus.Used != 1 {
		t.Fatalf("restored child = %+v, want used 1", bus)
	}
	meter, err := restored.Meter("v2")
	if err != nil {
		t.Fatalf("Meter(v2) after restore failed: %v", err)
	}
	if meter.CarrierBusID != "master" || meter.MeteredBusID != "child" {
		t.Fatalf("restored meter = %+v, want carried by master metered on child", meter)
	}
	if got := restored.FrameOverflows(); got != 1 {
		t.Fatalf("restored frame overflows = %d, want 1", got)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if bus := mustBus(t, restored, "master"); bus.Used != 1 {
		t.Fatalf("master after bad restore = %+v, want unchanged", bus)
	}
}

func TestUnknownIdentifiers(t *testing.T) {
	r := defaultRouter(t)
	if _, ok := r.BusState("missing"); ok {
		t.Fatalf("BusState(missing) found, want missing")
	}
	if _, ok := r.VoiceState("missing"); ok {
		t.Fatalf("VoiceState(missing) found, want missing")
	}
	if _, err := r.RequestVoice("missing"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("RequestVoice(missing) error = %v, want ErrVoiceNotFound", err)
	}
	if _, err := r.Release("missing"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("Release(missing) error = %v, want ErrVoiceNotFound", err)
	}
	if _, err := r.Meter("missing"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("Meter(missing) error = %v, want ErrVoiceNotFound", err)
	}
	if _, err := r.Explain("missing"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("Explain(missing) error = %v, want ErrVoiceNotFound", err)
	}
}
