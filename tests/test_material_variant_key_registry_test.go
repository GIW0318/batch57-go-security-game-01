package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-03"
)

func variantGroups() []impl.VariantGroup {
	return []impl.VariantGroup{
		{Name: "blend", Features: []string{"opaque", "mask", "translucent"}, Default: "opaque"},
		{Name: "shading", Features: []string{"lit", "unlit"}, Default: "lit"},
		{Name: "shadow", Features: []string{"none", "hard", "soft"}, Default: "none"},
	}
}

func variantLimits() impl.KeyLimits {
	return impl.KeyLimits{
		MaxGroups:           4,
		MaxFeaturesPerGroup: 4,
		MaxKeyLen:           96,
		MaxParents:          3,
		MaxRequestsPerFrame: 8,
	}
}

func newVariantRegistry(t *testing.T) *impl.MaterialVariantKeyRegistry {
	t.Helper()
	r, err := impl.NewMaterialVariantKeyRegistry(variantGroups(), variantLimits())
	if err != nil {
		t.Fatalf("NewMaterialVariantKeyRegistry failed: %v", err)
	}
	return r
}

func normalizeKey(t *testing.T, r *impl.MaterialVariantKeyRegistry, features ...string) string {
	t.Helper()
	nk, err := r.Normalize(features)
	if err != nil {
		t.Fatalf("Normalize(%v) failed: %v", features, err)
	}
	return nk.Key
}

func TestNewValidatesGroupsAndLimits(t *testing.T) {
	if _, err := impl.NewMaterialVariantKeyRegistry([]impl.VariantGroup{
		{Name: "blend", Features: []string{"opaque"}, Default: "opaque"},
		{Name: "blend", Features: []string{"mask"}, Default: "mask"},
	}, variantLimits()); !errors.Is(err, impl.ErrInvalidGroups) {
		t.Fatalf("duplicate group error = %v, want ErrInvalidGroups", err)
	}
	if _, err := impl.NewMaterialVariantKeyRegistry([]impl.VariantGroup{
		{Name: "blend", Features: []string{"opaque", "mask"}, Default: "translucent"},
	}, variantLimits()); !errors.Is(err, impl.ErrInvalidGroups) {
		t.Fatalf("default outside group error = %v, want ErrInvalidGroups", err)
	}
	if _, err := impl.NewMaterialVariantKeyRegistry([]impl.VariantGroup{
		{Name: "blend", Features: nil, Default: ""},
	}, variantLimits()); !errors.Is(err, impl.ErrInvalidGroups) {
		t.Fatalf("empty feature list error = %v, want ErrInvalidGroups", err)
	}

	tooManyGroups := variantLimits()
	tooManyGroups.MaxGroups = 1
	if _, err := impl.NewMaterialVariantKeyRegistry(variantGroups(), tooManyGroups); !errors.Is(err, impl.ErrGroupLimit) {
		t.Fatalf("group over limit error = %v, want ErrGroupLimit", err)
	}
	tooManyFeatures := variantLimits()
	tooManyFeatures.MaxFeaturesPerGroup = 1
	if _, err := impl.NewMaterialVariantKeyRegistry(variantGroups(), tooManyFeatures); !errors.Is(err, impl.ErrFeatureLimit) {
		t.Fatalf("feature over limit error = %v, want ErrFeatureLimit", err)
	}
	badParents := variantLimits()
	badParents.MaxParents = 4
	if _, err := impl.NewMaterialVariantKeyRegistry(variantGroups(), badParents); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("parent limit error = %v, want ErrInvalidLimits", err)
	}

	r := newVariantRegistry(t)
	if len(r.Groups()) != 3 {
		t.Fatalf("groups = %d, want 3", len(r.Groups()))
	}
}

func TestNormalizeFillsDefaults(t *testing.T) {
	r := newVariantRegistry(t)
	empty := normalizeKey(t, r)
	explicit := normalizeKey(t, r, "blend:opaque", "shading:lit", "shadow:none")
	if empty != explicit {
		t.Fatalf("explicit defaults key = %q, omitted key = %q; want equal", explicit, empty)
	}
	first := normalizeKey(t, r, "shadow:soft", "blend:mask")
	second := normalizeKey(t, r, "blend:mask", "shadow:soft")
	if first != second {
		t.Fatalf("feature order changed key: %q vs %q", first, second)
	}
	if first == empty {
		t.Fatalf("non default key = %q, want different from default", first)
	}
}

func TestNormalizeMutualExclusion(t *testing.T) {
	r := newVariantRegistry(t)
	chosen := normalizeKey(t, r, "blend:mask")
	nk, err := r.Normalize([]string{"blend:translucent", "blend:mask"})
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	if nk.Key != chosen {
		t.Fatalf("key = %q, want group order winner %q", nk.Key, chosen)
	}
	if len(nk.Ignored) != 1 || nk.Ignored[0] != "blend:translucent" {
		t.Fatalf("ignored = %v, want [blend:translucent]", nk.Ignored)
	}
}

func TestNormalizeUnknownFeature(t *testing.T) {
	r := newVariantRegistry(t)
	if _, err := r.Normalize([]string{"blend:wireframe"}); !errors.Is(err, impl.ErrUnknownFeature) {
		t.Fatalf("unknown feature error = %v, want ErrUnknownFeature", err)
	}
	if _, err := r.Normalize([]string{"lighting:lit"}); !errors.Is(err, impl.ErrUnknownFeature) {
		t.Fatalf("unknown group error = %v, want ErrUnknownFeature", err)
	}
}

func TestNormalizeKeyLengthLimit(t *testing.T) {
	limits := variantLimits()
	limits.MaxKeyLen = 20
	r, err := impl.NewMaterialVariantKeyRegistry(variantGroups(), limits)
	if err != nil {
		t.Fatalf("NewMaterialVariantKeyRegistry failed: %v", err)
	}
	if _, err := r.Normalize(nil); !errors.Is(err, impl.ErrKeyTooLong) {
		t.Fatalf("long key error = %v, want ErrKeyTooLong", err)
	}
}

func TestRequestDeduplicatesWithinFrame(t *testing.T) {
	r := newVariantRegistry(t)
	key := normalizeKey(t, r)
	first, err := r.Request(key)
	if err != nil {
		t.Fatalf("first Request failed: %v", err)
	}
	if first.Key != key || first.Merged {
		t.Fatalf("first request = %+v, want new request for %q", first, key)
	}
	second, err := r.Request(key)
	if err != nil {
		t.Fatalf("second Request failed: %v", err)
	}
	if !second.Merged {
		t.Fatalf("second request = %+v, want merged", second)
	}
	stats := r.Stats()
	if stats.Requested != 1 || stats.Merged != 1 {
		t.Fatalf("stats = %+v, want one request and one merge", stats)
	}
	report := r.AdvanceFrame()
	if report.Frame != 1 || report.Requested != 1 || report.Merged != 1 {
		t.Fatalf("frame report = %+v, want frame 1 with one merged request", report)
	}
	next, err := r.Request(key)
	if err != nil {
		t.Fatalf("request in next frame failed: %v", err)
	}
	if next.Merged {
		t.Fatalf("next frame request = %+v, want a fresh request", next)
	}
	if r.Stats().Requested != 2 {
		t.Fatalf("requested count = %d, want 2", r.Stats().Requested)
	}
}

func TestFrameBudgetAndSetBudget(t *testing.T) {
	limits := variantLimits()
	limits.MaxRequestsPerFrame = 2
	r, err := impl.NewMaterialVariantKeyRegistry(variantGroups(), limits)
	if err != nil {
		t.Fatalf("NewMaterialVariantKeyRegistry failed: %v", err)
	}
	k1 := normalizeKey(t, r)
	k2 := normalizeKey(t, r, "shadow:soft")
	k3 := normalizeKey(t, r, "shading:unlit")
	if _, err := r.Request(k1); err != nil {
		t.Fatalf("request k1 failed: %v", err)
	}
	if _, err := r.Request(k2); err != nil {
		t.Fatalf("request k2 failed: %v", err)
	}
	if _, err := r.Request(k3); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("over budget error = %v, want ErrBudgetExhausted", err)
	}
	if r.Stats().Dropped != 1 {
		t.Fatalf("dropped = %d, want 1", r.Stats().Dropped)
	}
	if err := r.SetBudget(3); err != nil {
		t.Fatalf("SetBudget failed: %v", err)
	}
	if _, err := r.Request(k3); err != nil {
		t.Fatalf("request after raising budget failed: %v", err)
	}
	report := r.AdvanceFrame()
	if report.Requested != 3 || report.Dropped != 1 {
		t.Fatalf("frame report = %+v, want 3 requested and 1 dropped", report)
	}
	if err := r.SetBudget(0); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("zero budget error = %v, want ErrInvalidLimits", err)
	}
}

func TestSetParentRejectsCycle(t *testing.T) {
	r := newVariantRegistry(t)
	k0 := normalizeKey(t, r)
	k1 := normalizeKey(t, r, "shadow:soft")
	if err := r.SetParent(k1, k0); err != nil {
		t.Fatalf("SetParent failed: %v", err)
	}
	if err := r.SetParent(k0, k1); !errors.Is(err, impl.ErrParentCycle) {
		t.Fatalf("cycle error = %v, want ErrParentCycle", err)
	}
	if err := r.SetParent(k0, k0); !errors.Is(err, impl.ErrParentCycle) {
		t.Fatalf("self cycle error = %v, want ErrParentCycle", err)
	}
	if _, err := r.Request(k1); err != nil {
		t.Fatalf("request k1 failed: %v", err)
	}
	if _, err := r.MarkReady(k1); err != nil {
		t.Fatalf("MarkReady(k1) failed: %v", err)
	}
	state, ok := r.Resolve(k1)
	if !ok || state.State != impl.VariantReady {
		t.Fatalf("Resolve(k1) = %+v, %v; want ready without a parent", state, ok)
	}
}

func TestSetParentRejectsDepthBeyondLimit(t *testing.T) {
	r := newVariantRegistry(t)
	k0 := normalizeKey(t, r)
	k1 := normalizeKey(t, r, "shadow:soft")
	k2 := normalizeKey(t, r, "shadow:hard")
	k3 := normalizeKey(t, r, "shading:unlit")
	k4 := normalizeKey(t, r, "blend:mask")
	for _, pair := range [][2]string{{k1, k0}, {k2, k1}, {k3, k2}} {
		if err := r.SetParent(pair[0], pair[1]); err != nil {
			t.Fatalf("SetParent(%q, %q) failed: %v", pair[0], pair[1], err)
		}
	}
	if err := r.SetParent(k4, k3); !errors.Is(err, impl.ErrParentDepth) {
		t.Fatalf("depth error = %v, want ErrParentDepth", err)
	}
	if err := r.SetParent(k2, k1); err != nil {
		t.Fatalf("original parent lost after rejected link: %v", err)
	}
}

func TestResolveFallsBackToParent(t *testing.T) {
	r := newVariantRegistry(t)
	parent := normalizeKey(t, r)
	child := normalizeKey(t, r, "shadow:soft")
	if err := r.SetParent(child, parent); err != nil {
		t.Fatalf("SetParent failed: %v", err)
	}
	if _, err := r.Request(parent); err != nil {
		t.Fatalf("request parent failed: %v", err)
	}
	if _, err := r.MarkReady(parent); err != nil {
		t.Fatalf("MarkReady(parent) failed: %v", err)
	}
	state, ok := r.Resolve(child)
	if !ok {
		t.Fatalf("Resolve(child) ok = false, want fallback result")
	}
	if state.State != impl.VariantFallback || state.Key != child || state.Parent != parent {
		t.Fatalf("fallback state = %+v, want fallback to %q", state, parent)
	}
	if r.Stats().Requested != 2 {
		t.Fatalf("requested = %d, want parent plus child request", r.Stats().Requested)
	}
	if r.Stats().Fallbacks != 1 {
		t.Fatalf("fallbacks = %d, want 1", r.Stats().Fallbacks)
	}
}

func TestResolveMissingWithoutParent(t *testing.T) {
	r := newVariantRegistry(t)
	key := normalizeKey(t, r)
	state, ok := r.Resolve(key)
	if ok {
		t.Fatalf("Resolve(%q) ok = true, want false", key)
	}
	if state.State != "" {
		t.Fatalf("state = %+v, want zero state", state)
	}
	if r.Stats().Requested != 1 {
		t.Fatalf("requested = %d, want the missing key booked once", r.Stats().Requested)
	}
}

func TestMarkReadyIsIdempotent(t *testing.T) {
	r := newVariantRegistry(t)
	key := normalizeKey(t, r)
	if _, err := r.Request(key); err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	first, err := r.MarkReady(key)
	if err != nil {
		t.Fatalf("first MarkReady failed: %v", err)
	}
	if first.State != impl.VariantReady || first.ReadyFrame != 1 {
		t.Fatalf("ready state = %+v, want ready on frame 1", first)
	}
	second, err := r.MarkReady(key)
	if err != nil {
		t.Fatalf("second MarkReady failed: %v", err)
	}
	if second.ReadyFrame != first.ReadyFrame {
		t.Fatalf("second ready frame = %d, want %d", second.ReadyFrame, first.ReadyFrame)
	}
	unknown := normalizeKey(t, r, "shadow:soft")
	if _, err := r.MarkReady(unknown); !errors.Is(err, impl.ErrUnknownVariant) {
		t.Fatalf("unknown variant error = %v, want ErrUnknownVariant", err)
	}
}

func TestAdvanceFrameReport(t *testing.T) {
	r := newVariantRegistry(t)
	k1 := normalizeKey(t, r)
	k2 := normalizeKey(t, r, "shadow:soft")
	if _, err := r.Request(k1); err != nil {
		t.Fatalf("request k1 failed: %v", err)
	}
	if _, err := r.Request(k1); err != nil {
		t.Fatalf("duplicate request failed: %v", err)
	}
	if _, err := r.MarkReady(k1); err != nil {
		t.Fatalf("MarkReady failed: %v", err)
	}
	if _, err := r.Request(k2); err != nil {
		t.Fatalf("request k2 failed: %v", err)
	}
	report := r.AdvanceFrame()
	if report.Frame != 1 || report.Requested != 2 || report.Merged != 1 || report.Satisfied != 1 || report.Dropped != 0 {
		t.Fatalf("frame report = %+v, want requested 2 merged 1 satisfied 1", report)
	}
	next := r.AdvanceFrame()
	if next.Frame != 2 || next.Requested != 0 || next.Satisfied != 0 {
		t.Fatalf("second frame report = %+v, want empty frame 2", next)
	}
}

func TestSnapshotRestoreKeepsPendingVariants(t *testing.T) {
	r := newVariantRegistry(t)
	key := normalizeKey(t, r)
	if _, err := r.Request(key); err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	blob, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if _, err := r.MarkReady(key); err != nil {
		t.Fatalf("MarkReady failed: %v", err)
	}
	r.AdvanceFrame()

	if err := r.Restore(blob); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := r.Resolve(key)
	if ok || state.State != impl.VariantPending {
		t.Fatalf("restored state = %+v, %v; want pending", state, ok)
	}
	ready, err := r.MarkReady(key)
	if err != nil {
		t.Fatalf("MarkReady after restore failed: %v", err)
	}
	if ready.ReadyFrame != 1 {
		t.Fatalf("ready frame after restore = %d, want 1", ready.ReadyFrame)
	}
	if err := r.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if state, ok := r.Resolve(key); !ok || state.State != impl.VariantReady {
		t.Fatalf("state after bad restore = %+v, %v; want ready", state, ok)
	}
}

func TestConcurrentRequestMergesToOne(t *testing.T) {
	r := newVariantRegistry(t)
	key := normalizeKey(t, r)
	const workers = 24
	var wg sync.WaitGroup
	requests := make(chan impl.VariantRequest, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := r.Request(key)
			requests <- req
			errs <- err
		}()
	}
	wg.Wait()
	close(requests)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Request failed: %v", err)
		}
	}
	for req := range requests {
		if req.Key != key {
			t.Fatalf("request key = %q, want %q", req.Key, key)
		}
	}
	stats := r.Stats()
	if stats.Requested != 1 || stats.Merged != workers-1 {
		t.Fatalf("stats = %+v, want 1 request and %d merges", stats, workers-1)
	}
}
