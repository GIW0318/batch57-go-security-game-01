package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-game-render-06"
)

func newRegistry() *impl.GpuBufferLeaseRegistry {
	return impl.NewGpuBufferLeaseRegistry(impl.GpuRegistryConfig{
		MaxBuffers:        4,
		MaxActiveLeases:   8,
		MaxReclaimPerCall: 4,
		MaxInFlightFrames: 4,
	})
}

func newRegistryWith(cfg impl.GpuRegistryConfig) *impl.GpuBufferLeaseRegistry {
	return impl.NewGpuBufferLeaseRegistry(cfg)
}

func acquire(t *testing.T, r *impl.GpuBufferLeaseRegistry, leaseID string, sizeClass int, usage uint32, frame int64) impl.Lease {
	t.Helper()
	lease, err := r.Acquire(leaseID, sizeClass, usage, frame)
	if err != nil {
		t.Fatalf("Acquire(%q, %d, %d, %d) failed: %v", leaseID, sizeClass, usage, frame, err)
	}
	return lease
}

func releaseLease(t *testing.T, r *impl.GpuBufferLeaseRegistry, leaseID string, frame int64) impl.Lease {
	t.Helper()
	lease, err := r.Release(leaseID, frame)
	if err != nil {
		t.Fatalf("Release(%q, %d) failed: %v", leaseID, frame, err)
	}
	return lease
}

func reclaimNow(t *testing.T, r *impl.GpuBufferLeaseRegistry) impl.ReclaimResult {
	t.Helper()
	result, err := r.Reclaim()
	if err != nil {
		t.Fatalf("Reclaim failed: %v", err)
	}
	return result
}

func advanceFence(t *testing.T, r *impl.GpuBufferLeaseRegistry, frame int64) int64 {
	t.Helper()
	fence, err := r.AdvanceFence(frame)
	if err != nil {
		t.Fatalf("AdvanceFence(%d) failed: %v", frame, err)
	}
	return fence
}

func TestAcquireValidation(t *testing.T) {
	r := newRegistry()
	if _, err := r.Acquire("", 1024, 1, 0); !errors.Is(err, impl.ErrInvalidLease) {
		t.Fatalf("blank lease error = %v, want ErrInvalidLease", err)
	}
	if _, err := r.Acquire("lease-1", 0, 1, 0); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("zero size class error = %v, want ErrInvalidSize", err)
	}
	if _, err := r.Acquire("lease-1", 1024, 0, 0); !errors.Is(err, impl.ErrInvalidUsage) {
		t.Fatalf("zero usage bits error = %v, want ErrInvalidUsage", err)
	}
	if _, err := r.Acquire("lease-1", 1024, 1, -1); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("negative frame error = %v, want ErrInvalidFrame", err)
	}

	lease := acquire(t, r, "lease-1", 1024, 1, 0)
	if lease.State != impl.LeaseActive {
		t.Fatalf("new lease state = %q, want active", lease.State)
	}
	if lease.BufferID == "" || lease.Generation != 1 {
		t.Fatalf("new lease = %+v, want first generation on a buffer", lease)
	}
	if _, err := r.Acquire("lease-1", 1024, 1, 0); !errors.Is(err, impl.ErrLeaseExists) {
		t.Fatalf("duplicate lease error = %v, want ErrLeaseExists", err)
	}

	advanceFence(t, r, 5)
	if _, err := r.Acquire("lease-2", 1024, 1, 4); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("lease behind fence error = %v, want ErrFrameOrder", err)
	}
}

func TestReleasedBlockNotReusedBeforeReclaim(t *testing.T) {
	r := newRegistry()
	first := acquire(t, r, "lease-1", 1024, 1, 0)
	releaseLease(t, r, "lease-1", 0)

	second := acquire(t, r, "lease-2", 1024, 1, 0)
	if second.BufferID == first.BufferID {
		t.Fatalf("released buffer %q reused before reclaim", first.BufferID)
	}

	reclaimed := reclaimNow(t, r)
	if len(reclaimed.Reclaimed) != 1 || reclaimed.Reclaimed[0] != first.BufferID {
		t.Fatalf("first reclaim = %v, want [%s]", reclaimed.Reclaimed, first.BufferID)
	}
	releaseLease(t, r, "lease-2", 0)
	reclaimNow(t, r)

	third := acquire(t, r, "lease-3", 1024, 1, 0)
	if third.BufferID != first.BufferID {
		t.Fatalf("third lease buffer = %q, want reused %q", third.BufferID, first.BufferID)
	}
	if third.Generation != 2 {
		t.Fatalf("third lease generation = %d, want 2", third.Generation)
	}
}

func TestReleaseIsIdempotent(t *testing.T) {
	r := newRegistry()
	acquire(t, r, "lease-1", 1024, 1, 0)
	first := releaseLease(t, r, "lease-1", 3)
	if first.State != impl.LeaseReturned {
		t.Fatalf("released lease state = %q, want returned", first.State)
	}
	second := releaseLease(t, r, "lease-1", 4)
	if second.State != impl.LeaseReturned {
		t.Fatalf("second release state = %q, want returned", second.State)
	}
	if pending := r.PendingReclaim(); len(pending) != 1 {
		t.Fatalf("pending reclaim = %v, want one entry", pending)
	}
	if _, err := r.Release("lease-missing", 0); !errors.Is(err, impl.ErrLeaseNotFound) {
		t.Fatalf("unknown lease error = %v, want ErrLeaseNotFound", err)
	}
}

func TestReclaimWaitsForFencePlusInFlight(t *testing.T) {
	r := newRegistry()
	if err := r.SetInFlight(2); err != nil {
		t.Fatalf("SetInFlight(2) failed: %v", err)
	}
	acquire(t, r, "lease-1", 1024, 1, 0)
	releaseLease(t, r, "lease-1", 5)

	if result := reclaimNow(t, r); len(result.Reclaimed) != 0 {
		t.Fatalf("reclaim before fence = %v, want none", result.Reclaimed)
	}
	advanceFence(t, r, 5)
	if result := reclaimNow(t, r); len(result.Reclaimed) != 0 {
		t.Fatalf("reclaim at release frame = %v, want none", result.Reclaimed)
	}
	advanceFence(t, r, 6)
	if result := reclaimNow(t, r); len(result.Reclaimed) != 0 {
		t.Fatalf("reclaim one frame short = %v, want none", result.Reclaimed)
	}
	advanceFence(t, r, 7)
	result := reclaimNow(t, r)
	if len(result.Reclaimed) != 1 {
		t.Fatalf("reclaim at release plus in-flight = %v, want one", result.Reclaimed)
	}
}

func TestZeroInFlightReclaims(t *testing.T) {
	r := newRegistry()
	if err := r.SetInFlight(0); err != nil {
		t.Fatalf("SetInFlight(0) failed: %v", err)
	}
	advanceFence(t, r, 3)
	acquire(t, r, "lease-1", 1024, 1, 3)
	releaseLease(t, r, "lease-1", 3)

	result := reclaimNow(t, r)
	if len(result.Reclaimed) != 1 {
		t.Fatalf("reclaim with zero in-flight = %v, want one", result.Reclaimed)
	}
	if second := reclaimNow(t, r); len(second.Reclaimed) != 0 {
		t.Fatalf("second reclaim = %v, want none", second.Reclaimed)
	}
}

func TestUsageBitsPreventReuse(t *testing.T) {
	r := newRegistry()
	first := acquire(t, r, "lease-1", 1024, 1, 0)
	releaseLease(t, r, "lease-1", 0)
	reclaimNow(t, r)

	second := acquire(t, r, "lease-2", 1024, 2, 0)
	if second.BufferID == first.BufferID {
		t.Fatalf("buffer reused across usage bits: %q", second.BufferID)
	}
	if stats := r.Stats(); stats.Buffers != 2 {
		t.Fatalf("buffer count = %d, want 2", stats.Buffers)
	}
}

func TestSizeClassPreventReuse(t *testing.T) {
	r := newRegistry()
	first := acquire(t, r, "lease-1", 1024, 1, 0)
	releaseLease(t, r, "lease-1", 0)
	reclaimNow(t, r)

	second := acquire(t, r, "lease-2", 2048, 1, 0)
	if second.BufferID == first.BufferID {
		t.Fatalf("buffer reused across size classes: %q", second.BufferID)
	}
	if stats := r.Stats(); stats.Buffers != 2 {
		t.Fatalf("buffer count = %d, want 2", stats.Buffers)
	}
}

func TestBufferLimit(t *testing.T) {
	r := newRegistryWith(impl.GpuRegistryConfig{
		MaxBuffers:        1,
		MaxActiveLeases:   4,
		MaxReclaimPerCall: 4,
		MaxInFlightFrames: 2,
	})
	acquire(t, r, "lease-1", 1024, 1, 0)
	releaseLease(t, r, "lease-1", 0)
	reclaimNow(t, r)
	if _, err := r.Acquire("lease-2", 1024, 2, 0); !errors.Is(err, impl.ErrBufferLimit) {
		t.Fatalf("buffer limit error = %v, want ErrBufferLimit", err)
	}
}

func TestLeaseLimit(t *testing.T) {
	r := newRegistryWith(impl.GpuRegistryConfig{
		MaxBuffers:        4,
		MaxActiveLeases:   2,
		MaxReclaimPerCall: 4,
		MaxInFlightFrames: 2,
	})
	acquire(t, r, "lease-1", 1024, 1, 0)
	acquire(t, r, "lease-2", 2048, 1, 0)
	if _, err := r.Acquire("lease-3", 4096, 1, 0); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("lease limit error = %v, want ErrLeaseLimit", err)
	}
}

func TestReclaimLimitPerCall(t *testing.T) {
	r := newRegistryWith(impl.GpuRegistryConfig{
		MaxBuffers:        4,
		MaxActiveLeases:   8,
		MaxReclaimPerCall: 2,
		MaxInFlightFrames: 2,
	})
	first := acquire(t, r, "lease-1", 1024, 1, 0)
	second := acquire(t, r, "lease-2", 2048, 1, 0)
	third := acquire(t, r, "lease-3", 4096, 1, 0)
	releaseLease(t, r, "lease-1", 1)
	releaseLease(t, r, "lease-2", 1)
	releaseLease(t, r, "lease-3", 1)
	advanceFence(t, r, 1)

	result := reclaimNow(t, r)
	if len(result.Reclaimed) != 2 {
		t.Fatalf("first reclaim count = %d, want 2", len(result.Reclaimed))
	}
	if result.Reclaimed[0] != first.BufferID || result.Reclaimed[1] != second.BufferID {
		t.Fatalf("first reclaim order = %v, want [%s %s]", result.Reclaimed, first.BufferID, second.BufferID)
	}
	if !result.LimitHit {
		t.Fatalf("first reclaim LimitHit = false, want true")
	}
	remaining := reclaimNow(t, r)
	if len(remaining.Reclaimed) != 1 || remaining.Reclaimed[0] != third.BufferID {
		t.Fatalf("second reclaim = %v, want [%s]", remaining.Reclaimed, third.BufferID)
	}
	if remaining.LimitHit {
		t.Fatalf("second reclaim LimitHit = true, want false")
	}
}

func TestReclaimOrderByReleaseFrame(t *testing.T) {
	r := newRegistry()
	later := acquire(t, r, "lease-1", 1024, 1, 0)
	earlier := acquire(t, r, "lease-2", 1024, 2, 0)
	releaseLease(t, r, "lease-1", 2)
	releaseLease(t, r, "lease-2", 1)

	if result := reclaimNow(t, r); len(result.Reclaimed) != 0 {
		t.Fatalf("reclaim before fence = %v, want none", result.Reclaimed)
	}
	advanceFence(t, r, 1)
	first := reclaimNow(t, r)
	if len(first.Reclaimed) != 1 || first.Reclaimed[0] != earlier.BufferID {
		t.Fatalf("first reclaim = %v, want [%s]", first.Reclaimed, earlier.BufferID)
	}
	advanceFence(t, r, 2)
	second := reclaimNow(t, r)
	if len(second.Reclaimed) != 1 || second.Reclaimed[0] != later.BufferID {
		t.Fatalf("second reclaim = %v, want [%s]", second.Reclaimed, later.BufferID)
	}
}

func TestFenceMonotonic(t *testing.T) {
	r := newRegistry()
	if fence := advanceFence(t, r, 5); fence != 5 {
		t.Fatalf("fence = %d, want 5", fence)
	}
	if _, err := r.AdvanceFence(4); !errors.Is(err, impl.ErrFenceRegression) {
		t.Fatalf("backwards fence error = %v, want ErrFenceRegression", err)
	}
	if fence := advanceFence(t, r, 5); fence != 5 {
		t.Fatalf("equal fence = %d, want 5", fence)
	}
	if _, err := r.AdvanceFence(-1); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("negative fence error = %v, want ErrInvalidFrame", err)
	}
}

func TestSetInFlightValidation(t *testing.T) {
	r := newRegistry()
	if err := r.SetInFlight(-1); !errors.Is(err, impl.ErrInvalidInFlight) {
		t.Fatalf("negative in-flight error = %v, want ErrInvalidInFlight", err)
	}
	if err := r.SetInFlight(5); !errors.Is(err, impl.ErrInvalidInFlight) {
		t.Fatalf("over-limit in-flight error = %v, want ErrInvalidInFlight", err)
	}
	if err := r.SetInFlight(4); err != nil {
		t.Fatalf("SetInFlight(4) failed: %v", err)
	}
	if stats := r.Stats(); stats.InFlight != 4 {
		t.Fatalf("stats in-flight = %d, want 4", stats.InFlight)
	}
}

func TestExplainLease(t *testing.T) {
	r := newRegistry()
	if err := r.SetInFlight(2); err != nil {
		t.Fatalf("SetInFlight(2) failed: %v", err)
	}
	acquired := acquire(t, r, "lease-1", 1024, 1, 0)
	explanation, ok := r.ExplainLease("lease-1")
	if !ok {
		t.Fatalf("ExplainLease(lease-1) not found")
	}
	if explanation.Reason != "leased" || explanation.ReclaimableAt != -1 {
		t.Fatalf("active explanation = %+v, want leased with no reclaim frame", explanation)
	}
	releaseLease(t, r, "lease-1", 4)
	explanation, ok = r.ExplainLease("lease-1")
	if !ok {
		t.Fatalf("ExplainLease(lease-1) not found after release")
	}
	if explanation.State != impl.LeaseReturned || explanation.ReleaseFrame != 4 {
		t.Fatalf("returned explanation = %+v, want returned at frame 4", explanation)
	}
	if explanation.ReclaimableAt != 6 || explanation.Reason != "waiting_fence" {
		t.Fatalf("returned explanation = %+v, want reclaimable at 6 waiting", explanation)
	}
	if explanation.Generation != acquired.Generation || explanation.BufferID != acquired.BufferID {
		t.Fatalf("explanation identity = %+v, want buffer %s generation %d", explanation, acquired.BufferID, acquired.Generation)
	}
	if err := r.SetInFlight(0); err != nil {
		t.Fatalf("SetInFlight(0) failed: %v", err)
	}
	advanceFence(t, r, 4)
	explanation, _ = r.ExplainLease("lease-1")
	if explanation.ReclaimableAt != 4 || explanation.Reason != "ready" {
		t.Fatalf("zero in-flight explanation = %+v, want reclaimable at 4 ready", explanation)
	}
	if _, ok := r.ExplainLease("lease-missing"); ok {
		t.Fatalf("unknown lease explained")
	}
}

func TestSnapshotRestorePreservesFenceGate(t *testing.T) {
	r := newRegistry()
	if err := r.SetInFlight(3); err != nil {
		t.Fatalf("SetInFlight(3) failed: %v", err)
	}
	acquired := acquire(t, r, "lease-1", 1024, 1, 0)
	releaseLease(t, r, "lease-1", 2)
	advanceFence(t, r, 4)

	before := r.Stats()
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("Snapshot returned no bytes")
	}

	restored := newRegistry()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := restored.Stats()
	if after.Buffers != before.Buffers || after.AwaitingReclaim != before.AwaitingReclaim ||
		after.Fence != before.Fence || after.InFlight != before.InFlight {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	if pending := restored.PendingReclaim(); len(pending) != 1 || pending[0] != acquired.BufferID {
		t.Fatalf("restored pending reclaim = %v, want [%s]", pending, acquired.BufferID)
	}
	explanation, ok := restored.ExplainLease("lease-1")
	if !ok || explanation.Reason != "waiting_fence" || explanation.ReclaimableAt != 5 {
		t.Fatalf("restored explanation = %+v, want waiting until 5", explanation)
	}
	if _, err := restored.Release("lease-1", 4); err != nil {
		t.Fatalf("idempotent release after restore failed: %v", err)
	}
	if pending := restored.PendingReclaim(); len(pending) != 1 {
		t.Fatalf("pending reclaim after repeated release = %v, want one entry", pending)
	}
	advanceFence(t, restored, 5)
	if result := reclaimNow(t, restored); len(result.Reclaimed) != 1 {
		t.Fatalf("restored reclaim = %v, want one", result.Reclaimed)
	}
}
