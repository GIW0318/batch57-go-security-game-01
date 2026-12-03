package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-net-11"
)

var leaseNow = time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)

func newLeaseModule() *impl.DhcpAddressLease {
	d := impl.NewDhcpAddressLease(impl.LeaseConfig{
		MaxPools:      4,
		MaxPoolSize:   8,
		MaxTTL:        30 * time.Minute,
		QuarantineTTL: 5 * time.Minute,
	})
	d.SetNow(leaseNow)
	return d
}

func addPool(t *testing.T, d *impl.DhcpAddressLease, poolID string, addresses ...string) impl.PoolState {
	t.Helper()
	pool, err := d.RegisterPool(poolID, addresses)
	if err != nil {
		t.Fatalf("RegisterPool(%q, %v) failed: %v", poolID, addresses, err)
	}
	return pool
}

func offerLease(t *testing.T, d *impl.DhcpAddressLease, poolID, clientID, requestedIP string, ttl time.Duration) impl.Lease {
	t.Helper()
	lease, err := d.Offer(poolID, clientID, requestedIP, ttl)
	if err != nil {
		t.Fatalf("Offer(%q, %q, %q, %v) failed: %v", poolID, clientID, requestedIP, ttl, err)
	}
	return lease
}

func bindLease(t *testing.T, d *impl.DhcpAddressLease, leaseID string) impl.Lease {
	t.Helper()
	lease, err := d.Bind(leaseID)
	if err != nil {
		t.Fatalf("Bind(%q) failed: %v", leaseID, err)
	}
	return lease
}

func TestRegisterPoolValidation(t *testing.T) {
	d := newLeaseModule()
	if _, err := d.RegisterPool("  ", []string{"10.0.0.2"}); !errors.Is(err, impl.ErrInvalidPool) {
		t.Fatalf("blank pool error = %v, want ErrInvalidPool", err)
	}
	if _, err := d.RegisterPool("pool-1", nil); !errors.Is(err, impl.ErrInvalidPool) {
		t.Fatalf("empty pool error = %v, want ErrInvalidPool", err)
	}
	if _, err := d.RegisterPool("pool-1", []string{"10.0.0.256"}); !errors.Is(err, impl.ErrInvalidAddress) {
		t.Fatalf("invalid address error = %v, want ErrInvalidAddress", err)
	}
	pool := addPool(t, d, "pool-1", "10.0.0.2", "10.0.0.9")
	if pool.Total != 2 || pool.Free != 2 || pool.Offered != 0 {
		t.Fatalf("new pool = %+v, want two free addresses", pool)
	}
	if _, err := d.RegisterPool("pool-1", []string{"10.0.0.20"}); !errors.Is(err, impl.ErrPoolExists) {
		t.Fatalf("duplicate pool error = %v, want ErrPoolExists", err)
	}
	if _, err := d.RegisterPool("pool-2", []string{"10.0.0.2"}); !errors.Is(err, impl.ErrAddressExists) {
		t.Fatalf("duplicate address error = %v, want ErrAddressExists", err)
	}
	limited := impl.NewDhcpAddressLease(impl.LeaseConfig{
		MaxPools:      1,
		MaxPoolSize:   2,
		MaxTTL:        30 * time.Minute,
		QuarantineTTL: 5 * time.Minute,
	})
	limited.SetNow(leaseNow)
	addPool(t, limited, "pool-1", "10.0.0.2")
	if _, err := limited.RegisterPool("pool-2", []string{"10.0.0.3"}); !errors.Is(err, impl.ErrPoolLimit) {
		t.Fatalf("pool over limit error = %v, want ErrPoolLimit", err)
	}
	sized := impl.NewDhcpAddressLease(impl.LeaseConfig{
		MaxPools:      2,
		MaxPoolSize:   2,
		MaxTTL:        30 * time.Minute,
		QuarantineTTL: 5 * time.Minute,
	})
	sized.SetNow(leaseNow)
	if _, err := sized.RegisterPool("pool-1", []string{"10.0.0.2", "10.0.0.3", "10.0.0.4"}); !errors.Is(err, impl.ErrPoolLimit) {
		t.Fatalf("pool size over limit error = %v, want ErrPoolLimit", err)
	}
}

func TestOfferAllocatesLowestFreeAddress(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.9", "10.0.0.2", "10.0.0.12")
	first := offerLease(t, d, "pool-1", "client-a", "", 10*time.Minute)
	if first.Address != "10.0.0.2" || first.State != impl.LeaseOffered || first.ID != "l-1" {
		t.Fatalf("first lease = %+v, want offered l-1 on 10.0.0.2", first)
	}
	if !first.OfferedAt.Equal(leaseNow) || !first.ExpiresAt.Equal(leaseNow.Add(10*time.Minute)) {
		t.Fatalf("lease times = %+v, want offer %v expiry %v", first, leaseNow, leaseNow.Add(10*time.Minute))
	}
	if !first.FirstBoundAt.IsZero() || !first.BoundAt.IsZero() {
		t.Fatalf("unbound lease stamps = %+v, want zero", first)
	}
	second := offerLease(t, d, "pool-1", "client-b", "", 10*time.Minute)
	if second.Address != "10.0.0.9" {
		t.Fatalf("second lease address = %q, want 10.0.0.9", second.Address)
	}
	usage, err := d.PoolUsage("pool-1")
	if err != nil {
		t.Fatalf("PoolUsage failed: %v", err)
	}
	if usage.Total != 3 || usage.Free != 1 || usage.Offered != 2 || usage.Bound != 0 {
		t.Fatalf("usage = %+v, want total 3 free 1 offered 2", usage)
	}
	owned, ok := d.LeaseOf("client-a")
	if !ok || owned.ID != first.ID || owned.Address != first.Address {
		t.Fatalf("LeaseOf(client-a) = %+v, %v", owned, ok)
	}
}

func TestOfferRequestedAddress(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2", "10.0.0.9", "10.0.0.12")
	lease := offerLease(t, d, "pool-1", "client-a", "10.0.0.12", 10*time.Minute)
	if lease.Address != "10.0.0.12" {
		t.Fatalf("requested address = %q, want 10.0.0.12", lease.Address)
	}
	if _, err := d.Offer("pool-1", "client-b", "10.0.0.12", 10*time.Minute); !errors.Is(err, impl.ErrAddressUnavailable) {
		t.Fatalf("occupied address error = %v, want ErrAddressUnavailable", err)
	}
	if _, err := d.Offer("pool-1", "client-b", "10.0.1.1", 10*time.Minute); !errors.Is(err, impl.ErrAddressUnavailable) {
		t.Fatalf("address outside pool error = %v, want ErrAddressUnavailable", err)
	}
	if _, err := d.Offer("pool-1", "client-b", "not-an-ip", 10*time.Minute); !errors.Is(err, impl.ErrInvalidAddress) {
		t.Fatalf("malformed request error = %v, want ErrInvalidAddress", err)
	}
	if _, err := d.Offer("pool-missing", "client-b", "", 10*time.Minute); !errors.Is(err, impl.ErrPoolNotFound) {
		t.Fatalf("unknown pool error = %v, want ErrPoolNotFound", err)
	}
	if _, err := d.Offer("pool-1", "client-b", "", 0); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("zero ttl error = %v, want ErrInvalidTTL", err)
	}
}

func TestOfferIdempotentPerClient(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2", "10.0.0.9", "10.0.0.12")
	first := offerLease(t, d, "pool-1", "client-a", "", 10*time.Minute)
	again := offerLease(t, d, "pool-1", "client-a", "10.0.0.9", 20*time.Minute)
	if again.ID != first.ID || again.Address != first.Address || !again.ExpiresAt.Equal(first.ExpiresAt) {
		t.Fatalf("repeat offer = %+v, want original %+v", again, first)
	}
	usage, err := d.PoolUsage("pool-1")
	if err != nil {
		t.Fatalf("PoolUsage failed: %v", err)
	}
	if usage.Offered != 1 || usage.Free != 2 {
		t.Fatalf("usage after repeat offer = %+v, want offered 1 free 2", usage)
	}
}

func TestBindSetsFirstBoundTime(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2")
	lease := offerLease(t, d, "pool-1", "client-a", "", 10*time.Minute)
	bound := bindLease(t, d, lease.ID)
	if bound.State != impl.LeaseBound || !bound.BoundAt.Equal(leaseNow) || !bound.FirstBoundAt.Equal(leaseNow) {
		t.Fatalf("bound lease = %+v, want bound at %v", bound, leaseNow)
	}
	d.SetNow(leaseNow.Add(3 * time.Minute))
	again := bindLease(t, d, lease.ID)
	if !again.FirstBoundAt.Equal(leaseNow) || !again.BoundAt.Equal(leaseNow) {
		t.Fatalf("second bind = %+v, want first stamps unchanged", again)
	}
	usage, err := d.PoolUsage("pool-1")
	if err != nil {
		t.Fatalf("PoolUsage failed: %v", err)
	}
	if usage.Bound != 1 || usage.Free != 0 || usage.Offered != 0 {
		t.Fatalf("usage after bind = %+v, want bound 1", usage)
	}
}

func TestRenewKeepsFirstBoundTime(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2")
	lease := offerLease(t, d, "pool-1", "client-a", "", 5*time.Minute)
	bindLease(t, d, lease.ID)
	d.SetNow(leaseNow.Add(2 * time.Minute))
	renewed, err := d.Renew(lease.ID, 20*time.Minute)
	if err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	if renewed.State != impl.LeaseRenewing || !renewed.FirstBoundAt.Equal(leaseNow) {
		t.Fatalf("renewed lease = %+v, want renewing with first bound %v", renewed, leaseNow)
	}
	if !renewed.ExpiresAt.Equal(leaseNow.Add(2*time.Minute + 20*time.Minute)) {
		t.Fatalf("renewed expiry = %v, want %v", renewed.ExpiresAt, leaseNow.Add(22*time.Minute))
	}
	if !renewed.BoundAt.Equal(leaseNow) {
		t.Fatalf("renewed bound time = %v, want %v", renewed.BoundAt, leaseNow)
	}
	d.SetNow(leaseNow.Add(3 * time.Minute))
	again, err := d.Renew(lease.ID, 10*time.Minute)
	if err != nil {
		t.Fatalf("second Renew failed: %v", err)
	}
	if !again.FirstBoundAt.Equal(leaseNow) || !again.ExpiresAt.Equal(leaseNow.Add(13*time.Minute)) {
		t.Fatalf("second renewal = %+v, want first bound kept and expiry %v", again, leaseNow.Add(13*time.Minute))
	}
}

func TestRenewRequiresBoundLease(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2")
	lease := offerLease(t, d, "pool-1", "client-a", "", 10*time.Minute)
	if _, err := d.Renew(lease.ID, 5*time.Minute); !errors.Is(err, impl.ErrLeaseState) {
		t.Fatalf("renew offered error = %v, want ErrLeaseState", err)
	}
	bindLease(t, d, lease.ID)
	if _, err := d.Release(lease.ID); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if _, err := d.Renew(lease.ID, 5*time.Minute); !errors.Is(err, impl.ErrLeaseState) {
		t.Fatalf("renew released error = %v, want ErrLeaseState", err)
	}
	if _, err := d.Renew("l-missing", 5*time.Minute); !errors.Is(err, impl.ErrLeaseNotFound) {
		t.Fatalf("renew unknown error = %v, want ErrLeaseNotFound", err)
	}
	if _, err := d.Renew(lease.ID, 0); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("renew zero ttl error = %v, want ErrInvalidTTL", err)
	}
}

func TestReleaseFreesAddress(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2", "10.0.0.9")
	lease := offerLease(t, d, "pool-1", "client-a", "10.0.0.2", 10*time.Minute)
	bindLease(t, d, lease.ID)
	d.SetNow(leaseNow.Add(time.Minute))
	released, err := d.Release(lease.ID)
	if err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if released.State != impl.LeaseReleased || !released.ReleasedAt.Equal(leaseNow.Add(time.Minute)) {
		t.Fatalf("released lease = %+v, want released at %v", released, leaseNow.Add(time.Minute))
	}
	if _, ok := d.LeaseOf("client-a"); ok {
		t.Fatalf("LeaseOf(client-a) found released lease")
	}
	d.SetNow(leaseNow.Add(4 * time.Minute))
	again, err := d.Release(lease.ID)
	if err != nil || !again.ReleasedAt.Equal(leaseNow.Add(time.Minute)) {
		t.Fatalf("second release = %+v, %v; want first release time", again, err)
	}
	next := offerLease(t, d, "pool-1", "client-b", "10.0.0.2", 10*time.Minute)
	if next.Address != "10.0.0.2" {
		t.Fatalf("address after release = %q, want 10.0.0.2", next.Address)
	}
	usage, err := d.PoolUsage("pool-1")
	if err != nil {
		t.Fatalf("PoolUsage failed: %v", err)
	}
	if usage.Total != 2 || usage.Offered != 1 || usage.Free != 1 || usage.Bound != 0 {
		t.Fatalf("usage after release = %+v", usage)
	}
}

func TestExpiredLeaseIsNotAllocatable(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2")
	lease := offerLease(t, d, "pool-1", "client-a", "", 5*time.Minute)
	bindLease(t, d, lease.ID)
	d.SetNow(leaseNow.Add(6 * time.Minute))
	if _, ok := d.LeaseOf("client-a"); ok {
		t.Fatalf("LeaseOf(client-a) found expired lease")
	}
	usage, err := d.PoolUsage("pool-1")
	if err != nil {
		t.Fatalf("PoolUsage failed: %v", err)
	}
	if usage.Total != 1 || usage.Free != 1 || usage.Bound != 0 {
		t.Fatalf("usage after expiry = %+v, want one free address", usage)
	}
	next := offerLease(t, d, "pool-1", "client-b", "10.0.0.2", 5*time.Minute)
	if next.Address != "10.0.0.2" {
		t.Fatalf("address after expiry = %q, want 10.0.0.2", next.Address)
	}
}

func TestMarkConflictOnFreeAddress(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2", "10.0.0.9", "10.0.0.12")
	record, err := d.MarkConflict("10.0.0.9")
	if err != nil {
		t.Fatalf("MarkConflict failed: %v", err)
	}
	if record.Address != "10.0.0.9" || record.PoolID != "pool-1" || record.Reason != impl.QuarantineReasonConflict {
		t.Fatalf("quarantine record = %+v, want pool-1 conflict probe", record)
	}
	quarantined := d.Quarantined()
	if len(quarantined) != 1 || quarantined[0].Address != "10.0.0.9" {
		t.Fatalf("Quarantined = %+v, want 10.0.0.9", quarantined)
	}
	if _, err := d.Offer("pool-1", "client-a", "10.0.0.9", 10*time.Minute); !errors.Is(err, impl.ErrAddressUnavailable) {
		t.Fatalf("quarantined request error = %v, want ErrAddressUnavailable", err)
	}
	auto := offerLease(t, d, "pool-1", "client-a", "", 10*time.Minute)
	if auto.Address != "10.0.0.2" {
		t.Fatalf("auto allocation = %q, want 10.0.0.2", auto.Address)
	}
	usage, err := d.PoolUsage("pool-1")
	if err != nil {
		t.Fatalf("PoolUsage failed: %v", err)
	}
	if usage.Total != 3 || usage.Free != 1 || usage.Offered != 1 || usage.Quarantined != 1 {
		t.Fatalf("usage with quarantine = %+v, want free 1 offered 1 quarantined 1", usage)
	}
}

func TestConflictOnBoundAddressInvalidatesLease(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2")
	lease := offerLease(t, d, "pool-1", "client-a", "", 10*time.Minute)
	bindLease(t, d, lease.ID)
	if _, err := d.MarkConflict("10.0.0.2"); err != nil {
		t.Fatalf("MarkConflict failed: %v", err)
	}
	if _, ok := d.LeaseOf("client-a"); ok {
		t.Fatalf("LeaseOf(client-a) found conflicted lease")
	}
	quarantined := d.Quarantined()
	if len(quarantined) != 1 || quarantined[0].Address != "10.0.0.2" {
		t.Fatalf("Quarantined = %+v, want 10.0.0.2", quarantined)
	}
	usage, err := d.PoolUsage("pool-1")
	if err != nil {
		t.Fatalf("PoolUsage failed: %v", err)
	}
	if usage.Total != 1 || usage.Free != 0 || usage.Bound != 0 || usage.Quarantined != 1 {
		t.Fatalf("usage after conflict = %+v, want quarantined 1", usage)
	}
}

func TestPoolUsageCounts(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2", "10.0.0.9", "10.0.0.12")
	offered := offerLease(t, d, "pool-1", "client-a", "10.0.0.2", 10*time.Minute)
	bound := offerLease(t, d, "pool-1", "client-b", "10.0.0.9", 10*time.Minute)
	bindLease(t, d, bound.ID)
	usage, err := d.PoolUsage("pool-1")
	if err != nil {
		t.Fatalf("PoolUsage failed: %v", err)
	}
	if usage.Total != 3 || usage.Free != 1 || usage.Offered != 1 || usage.Bound != 1 || usage.Quarantined != 0 {
		t.Fatalf("usage = %+v, want free 1 offered 1 bound 1", usage)
	}
	if _, err := d.MarkConflict("10.0.0.12"); err != nil {
		t.Fatalf("MarkConflict failed: %v", err)
	}
	usage, err = d.PoolUsage("pool-1")
	if err != nil {
		t.Fatalf("PoolUsage after conflict failed: %v", err)
	}
	if usage.Free != 0 || usage.Offered != 1 || usage.Bound != 1 || usage.Quarantined != 1 {
		t.Fatalf("usage after conflict = %+v, want offered 1 bound 1 quarantined 1", usage)
	}
	if _, err := d.Release(offered.ID); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	usage, err = d.PoolUsage("pool-1")
	if err != nil {
		t.Fatalf("PoolUsage after release failed: %v", err)
	}
	if usage.Total != 3 || usage.Free != 1 || usage.Offered != 0 || usage.Bound != 1 || usage.Quarantined != 1 {
		t.Fatalf("usage after release = %+v, want free 1 bound 1 quarantined 1", usage)
	}
}

func TestNoFreeAddress(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2")
	lease := offerLease(t, d, "pool-1", "client-a", "", 10*time.Minute)
	bindLease(t, d, lease.ID)
	if _, err := d.Offer("pool-1", "client-b", "", 10*time.Minute); !errors.Is(err, impl.ErrNoFreeAddress) {
		t.Fatalf("exhausted pool error = %v, want ErrNoFreeAddress", err)
	}
	if _, err := d.Offer("pool-1", "client-b", "10.0.0.2", 10*time.Minute); !errors.Is(err, impl.ErrAddressUnavailable) {
		t.Fatalf("occupied request error = %v, want ErrAddressUnavailable", err)
	}
	if _, err := d.Release(lease.ID); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	next := offerLease(t, d, "pool-1", "client-b", "", 10*time.Minute)
	if next.Address != "10.0.0.2" {
		t.Fatalf("allocation after release = %q, want 10.0.0.2", next.Address)
	}
}

func TestConcurrentOffersSameAddress(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2")
	const workers = 16
	var wg sync.WaitGroup
	successes := make(chan impl.Lease, workers)
	conflicts := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			clientID := "client-" + string(rune('a'+index))
			lease, err := d.Offer("pool-1", clientID, "10.0.0.2", 10*time.Minute)
			if err != nil {
				conflicts <- err
				return
			}
			successes <- lease
		}(i)
	}
	wg.Wait()
	close(successes)
	close(conflicts)
	got := 0
	for lease := range successes {
		got++
		if lease.Address != "10.0.0.2" || lease.State != impl.LeaseOffered {
			t.Fatalf("successful offer = %+v, want offered 10.0.0.2", lease)
		}
	}
	if got != 1 {
		t.Fatalf("successful offers = %d, want 1", got)
	}
	for err := range conflicts {
		if !errors.Is(err, impl.ErrAddressUnavailable) {
			t.Fatalf("concurrent conflict error = %v, want ErrAddressUnavailable", err)
		}
	}
	usage, err := d.PoolUsage("pool-1")
	if err != nil {
		t.Fatalf("PoolUsage failed: %v", err)
	}
	if usage.Total != 1 || usage.Free != 0 || usage.Offered != 1 {
		t.Fatalf("usage after concurrent offers = %+v, want one offered", usage)
	}
}

func TestSnapshotRestoreAndBadPayload(t *testing.T) {
	d := newLeaseModule()
	addPool(t, d, "pool-1", "10.0.0.2", "10.0.0.9")
	lease := offerLease(t, d, "pool-1", "client-a", "10.0.0.2", 10*time.Minute)
	bindLease(t, d, lease.ID)
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLeaseModule()
	restored.SetNow(leaseNow.Add(5 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	owned, ok := restored.LeaseOf("client-a")
	if !ok || !owned.FirstBoundAt.Equal(leaseNow) || owned.State != impl.LeaseBound {
		t.Fatalf("restored lease = %+v, %v; want bound with first bound %v", owned, ok, leaseNow)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.LeaseOf("client-a"); !ok {
		t.Fatalf("lease lost after bad restore")
	}
	restored.SetNow(leaseNow.Add(11 * time.Minute))
	if _, ok := restored.LeaseOf("client-a"); ok {
		t.Fatalf("restored expired lease became live")
	}
	usage, err := restored.PoolUsage("pool-1")
	if err != nil {
		t.Fatalf("PoolUsage failed: %v", err)
	}
	if usage.Total != 2 || usage.Free != 2 {
		t.Fatalf("usage after restored expiry = %+v, want two free addresses", usage)
	}
}
