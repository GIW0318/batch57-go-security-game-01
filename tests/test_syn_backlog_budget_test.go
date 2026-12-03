package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-14"
)

func newBudget(limit, maxBuckets, maxShare, prefixOctets, defaultShare int) *impl.SynBacklogBudget {
	return impl.NewSynBacklogBudget(impl.SynBudgetConfig{
		MaxHalfOpen:       limit,
		MaxBuckets:        maxBuckets,
		MaxSharePerBucket: maxShare,
		PrefixOctets:      prefixOctets,
		DefaultShare:      defaultShare,
	})
}

func addBucket(t *testing.T, b *impl.SynBacklogBudget, prefix string, share int) impl.BucketState {
	t.Helper()
	bucket, err := b.RegisterBucket(prefix, share)
	if err != nil {
		t.Fatalf("RegisterBucket(%q, %d) failed: %v", prefix, share, err)
	}
	return bucket
}

func reserve(t *testing.T, b *impl.SynBacklogBudget, leaseID, source string) impl.SynLease {
	t.Helper()
	lease, err := b.Reserve(leaseID, source)
	if err != nil {
		t.Fatalf("Reserve(%q, %q) failed: %v", leaseID, source, err)
	}
	return lease
}

func TestRegisterBucketValidation(t *testing.T) {
	b := newBudget(8, 3, 4, 3, 2)
	if got := b.Config(); got.MaxHalfOpen != 8 || got.PrefixOctets != 3 || got.DefaultShare != 2 {
		t.Fatalf("Config() = %+v, want limit 8 prefix 3 default 2", got)
	}
	if _, err := b.RegisterBucket("", 1); !errors.Is(err, impl.ErrInvalidPrefix) {
		t.Fatalf("blank prefix error = %v, want ErrInvalidPrefix", err)
	}
	if _, err := b.RegisterBucket("10..0", 1); !errors.Is(err, impl.ErrInvalidPrefix) {
		t.Fatalf("empty octet error = %v, want ErrInvalidPrefix", err)
	}
	if _, err := b.RegisterBucket("10.1.2.3.4", 1); !errors.Is(err, impl.ErrInvalidPrefix) {
		t.Fatalf("five octets error = %v, want ErrInvalidPrefix", err)
	}
	if _, err := b.RegisterBucket("10.1.2.300", 1); !errors.Is(err, impl.ErrInvalidPrefix) {
		t.Fatalf("octet out of range error = %v, want ErrInvalidPrefix", err)
	}
	if _, err := b.RegisterBucket("10.1", -1); !errors.Is(err, impl.ErrInvalidShare) {
		t.Fatalf("negative share error = %v, want ErrInvalidShare", err)
	}
	if _, err := b.RegisterBucket("10.1", 5); !errors.Is(err, impl.ErrInvalidShare) {
		t.Fatalf("oversized share error = %v, want ErrInvalidShare", err)
	}
	bucket := addBucket(t, b, "10.1", 2)
	if bucket.Share != 2 || bucket.HalfOpen != 0 || bucket.State != impl.BucketNormal {
		t.Fatalf("registered bucket = %+v, want share 2 normal", bucket)
	}
	if _, err := b.RegisterBucket("10.1", 2); !errors.Is(err, impl.ErrBucketExists) {
		t.Fatalf("duplicate bucket error = %v, want ErrBucketExists", err)
	}
	addBucket(t, b, "10.2", 1)
	addBucket(t, b, "10.3", 1)
	if _, err := b.RegisterBucket("10.4", 1); !errors.Is(err, impl.ErrBucketLimit) {
		t.Fatalf("bucket over limit error = %v, want ErrBucketLimit", err)
	}
}

func TestReserveReturnsBucketAndRemainingShare(t *testing.T) {
	b := newBudget(8, 4, 4, 3, 2)
	addBucket(t, b, "10", 3)
	first := reserve(t, b, "l1", "10.1.2.3")
	if first.Prefix != "10" || first.State != impl.LeaseHalfOpen {
		t.Fatalf("first lease = %+v, want half open in bucket 10", first)
	}
	if first.RemainingShare != 2 {
		t.Fatalf("first remaining share = %d, want 2", first.RemainingShare)
	}
	second := reserve(t, b, "l2", "10.9.9.9")
	if second.RemainingShare != 1 {
		t.Fatalf("second remaining share = %d, want 1", second.RemainingShare)
	}
	if usage := b.Usage(); usage.HalfOpen != 2 || usage.Free != 6 {
		t.Fatalf("usage = %+v, want half open 2 free 6", usage)
	}
}

func TestReserveRejectsWhenShareExhausted(t *testing.T) {
	b := newBudget(8, 4, 4, 3, 2)
	addBucket(t, b, "10", 2)
	addBucket(t, b, "20", 2)
	reserve(t, b, "l1", "10.1.1.1")
	reserve(t, b, "l2", "10.2.2.2")
	if _, err := b.Reserve("l3", "10.3.3.3"); !errors.Is(err, impl.ErrShareExhausted) {
		t.Fatalf("over-share reserve error = %v, want ErrShareExhausted", err)
	}
	if bucket, ok := b.Bucket("10"); !ok || bucket.State != impl.BucketLimited || bucket.HalfOpen != 2 {
		t.Fatalf("exhausted bucket = %+v, %v; want limited with 2 half open", bucket, ok)
	}
	other := reserve(t, b, "l4", "20.4.4.4")
	if other.Prefix != "20" {
		t.Fatalf("other bucket lease = %+v, want prefix 20", other)
	}
	if _, err := b.Establish("l1"); err != nil {
		t.Fatalf("Establish(l1) failed: %v", err)
	}
	if bucket, _ := b.Bucket("10"); bucket.State != impl.BucketNormal {
		t.Fatalf("bucket after establish = %+v, want normal", bucket)
	}
}

func TestLongestPrefixRoutesReservation(t *testing.T) {
	b := newBudget(8, 4, 4, 3, 2)
	addBucket(t, b, "10", 4)
	addBucket(t, b, "10.1", 4)
	wide := reserve(t, b, "l1", "10.9.9.9")
	narrow := reserve(t, b, "l2", "10.1.9.9")
	if wide.Prefix != "10" {
		t.Fatalf("wide source prefix = %q, want 10", wide.Prefix)
	}
	if narrow.Prefix != "10.1" {
		t.Fatalf("narrow source prefix = %q, want 10.1", narrow.Prefix)
	}
	if bucket, _ := b.Bucket("10"); bucket.HalfOpen != 1 {
		t.Fatalf("wide bucket half open = %d, want 1", bucket.HalfOpen)
	}
	if bucket, _ := b.Bucket("10.1"); bucket.HalfOpen != 1 {
		t.Fatalf("narrow bucket half open = %d, want 1", bucket.HalfOpen)
	}
}

func TestEstablishReleasesHalfOpenSlot(t *testing.T) {
	b := newBudget(4, 4, 4, 3, 2)
	addBucket(t, b, "10", 2)
	reserve(t, b, "l1", "10.1.1.1")
	reserve(t, b, "l2", "10.2.2.2")
	established, err := b.Establish("l1")
	if err != nil {
		t.Fatalf("Establish(l1) failed: %v", err)
	}
	if established.State != impl.LeaseEstablished {
		t.Fatalf("established lease state = %q, want established", established.State)
	}
	if established.RemainingShare != 1 {
		t.Fatalf("established remaining share = %d, want 1", established.RemainingShare)
	}
	bucket, ok := b.Bucket("10")
	if !ok || bucket.HalfOpen != 1 || bucket.Established != 1 || bucket.LastEstablishedSeq == 0 {
		t.Fatalf("bucket after establish = %+v, %v", bucket, ok)
	}
	usage := b.Usage()
	if usage.HalfOpen != 1 || usage.Established != 1 || usage.Free != 3 {
		t.Fatalf("usage after establish = %+v, want half open 1 established 1 free 3", usage)
	}
}

func TestDiscardIsIdempotent(t *testing.T) {
	b := newBudget(4, 4, 4, 3, 2)
	addBucket(t, b, "10", 2)
	reserve(t, b, "l1", "10.1.1.1")
	discarded, err := b.Discard("l1")
	if err != nil {
		t.Fatalf("Discard(l1) failed: %v", err)
	}
	if discarded.State != impl.LeaseDiscarded || discarded.DiscardReason != impl.DiscardReleased {
		t.Fatalf("discarded lease = %+v, want discarded/released", discarded)
	}
	if usage := b.Usage(); usage.HalfOpen != 0 || usage.Free != 4 {
		t.Fatalf("usage after discard = %+v, want half open 0", usage)
	}
	again, err := b.Discard("l1")
	if err != nil {
		t.Fatalf("second Discard(l1) failed: %v", err)
	}
	if again.State != impl.LeaseDiscarded || again.DiscardReason != impl.DiscardReleased {
		t.Fatalf("second discard = %+v, want same discarded record", again)
	}
	if usage := b.Usage(); usage.HalfOpen != 0 {
		t.Fatalf("usage after second discard = %+v, want half open 0", usage)
	}
}

func TestLeaseStateErrors(t *testing.T) {
	b := newBudget(4, 4, 4, 3, 2)
	addBucket(t, b, "10", 3)
	if _, err := b.Establish("missing"); !errors.Is(err, impl.ErrLeaseNotFound) {
		t.Fatalf("Establish unknown error = %v, want ErrLeaseNotFound", err)
	}
	reserve(t, b, "l1", "10.1.1.1")
	if _, err := b.Establish("l1"); err != nil {
		t.Fatalf("Establish(l1) failed: %v", err)
	}
	if _, err := b.Establish("l1"); !errors.Is(err, impl.ErrLeaseState) {
		t.Fatalf("second Establish error = %v, want ErrLeaseState", err)
	}
	if _, err := b.Discard("l1"); !errors.Is(err, impl.ErrLeaseState) {
		t.Fatalf("Discard established error = %v, want ErrLeaseState", err)
	}
	reserve(t, b, "l2", "10.2.2.2")
	if _, err := b.Discard("l2"); err != nil {
		t.Fatalf("Discard(l2) failed: %v", err)
	}
	if _, err := b.Establish("l2"); !errors.Is(err, impl.ErrLeaseState) {
		t.Fatalf("Establish discarded error = %v, want ErrLeaseState", err)
	}
	if _, err := b.Reserve("l2", "10.3.3.3"); !errors.Is(err, impl.ErrLeaseExists) {
		t.Fatalf("duplicate lease id error = %v, want ErrLeaseExists", err)
	}
	if _, err := b.Reserve("", "10.3.3.3"); !errors.Is(err, impl.ErrInvalidLeaseID) {
		t.Fatalf("blank lease id error = %v, want ErrInvalidLeaseID", err)
	}
	if _, err := b.Reserve("l3", "999.1.1.1"); !errors.Is(err, impl.ErrInvalidSource) {
		t.Fatalf("invalid source error = %v, want ErrInvalidSource", err)
	}
}

func TestAdjustShareBlocksAndResumes(t *testing.T) {
	b := newBudget(4, 4, 4, 3, 2)
	addBucket(t, b, "10", 2)
	blocked, err := b.AdjustShare("10", 0)
	if err != nil {
		t.Fatalf("AdjustShare to zero failed: %v", err)
	}
	if blocked.State != impl.BucketBlocked || blocked.Share != 0 {
		t.Fatalf("blocked bucket = %+v, want blocked share 0", blocked)
	}
	if _, err := b.Reserve("l1", "10.1.1.1"); !errors.Is(err, impl.ErrBucketBlocked) {
		t.Fatalf("reserve on blocked bucket error = %v, want ErrBucketBlocked", err)
	}
	resumed, err := b.AdjustShare("10", 2)
	if err != nil {
		t.Fatalf("AdjustShare resume failed: %v", err)
	}
	if resumed.State != impl.BucketNormal {
		t.Fatalf("resumed bucket state = %q, want normal", resumed.State)
	}
	reserve(t, b, "l1", "10.1.1.1")
	if _, err := b.AdjustShare("missing", 1); !errors.Is(err, impl.ErrBucketNotFound) {
		t.Fatalf("unknown bucket error = %v, want ErrBucketNotFound", err)
	}
	if _, err := b.AdjustShare("10", -1); !errors.Is(err, impl.ErrInvalidShare) {
		t.Fatalf("negative adjusted share error = %v, want ErrInvalidShare", err)
	}
	if _, err := b.AdjustShare("10", 5); !errors.Is(err, impl.ErrInvalidShare) {
		t.Fatalf("oversized adjusted share error = %v, want ErrInvalidShare", err)
	}
}

func TestAdjustShareBelowInFlightKeepsLeases(t *testing.T) {
	b := newBudget(8, 4, 4, 3, 2)
	addBucket(t, b, "10", 4)
	reserve(t, b, "l1", "10.1.1.1")
	reserve(t, b, "l2", "10.2.2.2")
	reserve(t, b, "l3", "10.3.3.3")
	adjusted, err := b.AdjustShare("10", 1)
	if err != nil {
		t.Fatalf("AdjustShare(10, 1) failed: %v", err)
	}
	if adjusted.Share != 1 || adjusted.HalfOpen != 3 || adjusted.State != impl.BucketLimited {
		t.Fatalf("adjusted bucket = %+v, want share 1 half open 3 limited", adjusted)
	}
	if _, err := b.Reserve("l4", "10.4.4.4"); !errors.Is(err, impl.ErrShareExhausted) {
		t.Fatalf("reserve after shrink error = %v, want ErrShareExhausted", err)
	}
	for _, leaseID := range []string{"l1", "l2"} {
		id := leaseID
		if _, err := b.Establish(id); err != nil {
			t.Fatalf("Establish(%q) failed: %v", id, err)
		}
	}
	if bucket, _ := b.Bucket("10"); bucket.State != impl.BucketLimited || bucket.HalfOpen != 1 {
		t.Fatalf("bucket with one half open = %+v, want limited", bucket)
	}
	if _, err := b.Establish("l3"); err != nil {
		t.Fatalf("Establish(l3) failed: %v", err)
	}
	if bucket, _ := b.Bucket("10"); bucket.State != impl.BucketNormal || bucket.HalfOpen != 0 {
		t.Fatalf("bucket after draining = %+v, want normal", bucket)
	}
}

func TestTableFullEvictsFromLargestBucket(t *testing.T) {
	b := newBudget(4, 4, 4, 3, 2)
	addBucket(t, b, "10", 4)
	addBucket(t, b, "20", 4)
	reserve(t, b, "a1", "10.1.1.1")
	reserve(t, b, "a2", "10.1.1.2")
	reserve(t, b, "a3", "10.1.1.3")
	reserve(t, b, "b1", "20.1.1.1")
	if usage := b.Usage(); usage.HalfOpen != 4 || usage.Free != 0 {
		t.Fatalf("usage before eviction = %+v, want full", usage)
	}
	b2 := reserve(t, b, "b2", "20.2.2.2")
	if b2.Prefix != "20" {
		t.Fatalf("admitted lease = %+v, want prefix 20", b2)
	}
	evictions := b.Evictions()
	if len(evictions) != 1 || evictions[0].LeaseID != "a1" || evictions[0].Admitted != "b2" {
		t.Fatalf("evictions = %+v, want a1 evicted for b2", evictions)
	}
	evicted, ok := b.Lease("a1")
	if !ok || evicted.State != impl.LeaseDiscarded || evicted.DiscardReason != impl.DiscardEvicted {
		t.Fatalf("evicted lease = %+v, %v; want discarded/evicted", evicted, ok)
	}
	if _, err := b.Establish("a1"); !errors.Is(err, impl.ErrLeaseState) {
		t.Fatalf("establish evicted lease error = %v, want ErrLeaseState", err)
	}
	if usage := b.Usage(); usage.HalfOpen != 4 || usage.Evictions != 1 {
		t.Fatalf("usage after eviction = %+v, want half open 4 with 1 eviction", usage)
	}
}

func TestTableFullWithoutOtherBucket(t *testing.T) {
	b := newBudget(2, 2, 4, 3, 2)
	addBucket(t, b, "10", 4)
	reserve(t, b, "a1", "10.1.1.1")
	reserve(t, b, "a2", "10.1.1.2")
	if _, err := b.Reserve("a3", "10.1.1.3"); !errors.Is(err, impl.ErrTableFull) {
		t.Fatalf("same bucket full error = %v, want ErrTableFull", err)
	}
	if usage := b.Usage(); usage.HalfOpen != 2 || usage.Evictions != 0 {
		t.Fatalf("usage after rejected reserve = %+v, want unchanged", usage)
	}
	if _, ok := b.Lease("a3"); ok {
		t.Fatalf("Lease(a3) exists after rejected reserve")
	}
}

func TestUsageAndBucketQueries(t *testing.T) {
	b := newBudget(8, 4, 5, 3, 2)
	addBucket(t, b, "10", 2)
	addBucket(t, b, "20", 3)
	reserve(t, b, "l1", "10.1.1.1")
	reserve(t, b, "l2", "20.1.1.1")
	reserve(t, b, "l3", "20.1.1.2")
	if _, err := b.Establish("l1"); err != nil {
		t.Fatalf("Establish(l1) failed: %v", err)
	}
	if _, err := b.Discard("l2"); err != nil {
		t.Fatalf("Discard(l2) failed: %v", err)
	}
	usage := b.Usage()
	if usage.Limit != 8 || usage.HalfOpen != 1 || usage.Free != 7 {
		t.Fatalf("usage = %+v, want limit 8 half open 1 free 7", usage)
	}
	if usage.Buckets != 2 || usage.Established != 1 || usage.Evictions != 0 {
		t.Fatalf("usage detail = %+v, want 2 buckets 1 established 0 evictions", usage)
	}
	if _, ok := b.Bucket("missing"); ok {
		t.Fatalf("Bucket(missing) reported found")
	}
	lease, ok := b.Lease("l3")
	if !ok || lease.Prefix != "20" || lease.State != impl.LeaseHalfOpen {
		t.Fatalf("Lease(l3) = %+v, %v; want half open in 20", lease, ok)
	}
}

func TestConcurrentReserveNeverExceedsLimit(t *testing.T) {
	b := newBudget(6, 4, 6, 3, 2)
	addBucket(t, b, "10", 6)
	addBucket(t, b, "20", 6)
	const workers = 30
	var wg sync.WaitGroup
	leases := make(chan impl.SynLease, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			prefix := "10"
			if index%2 == 1 {
				prefix = "20"
			}
			lease, err := b.Reserve(
				fmt.Sprintf("lease-%02d", index),
				fmt.Sprintf("%s.1.1.%d", prefix, index%200+1),
			)
			if err != nil {
				errs <- err
				return
			}
			leases <- lease
		}(i)
	}
	wg.Wait()
	close(leases)
	close(errs)
	seen := make(map[string]bool)
	successes := 0
	for lease := range leases {
		if seen[lease.ID] {
			t.Fatalf("duplicate lease id %q", lease.ID)
		}
		seen[lease.ID] = true
		successes++
	}
	for err := range errs {
		if !errors.Is(err, impl.ErrShareExhausted) && !errors.Is(err, impl.ErrTableFull) {
			t.Fatalf("unexpected reserve error: %v", err)
		}
	}
	if successes == 0 {
		t.Fatalf("no reservation succeeded")
	}
	usage := b.Usage()
	if usage.HalfOpen > usage.Limit || usage.HalfOpen != successes-len(b.Evictions()) {
		t.Fatalf("usage = %+v with %d successes, want consistent occupancy", usage, successes)
	}
	for _, prefix := range []string{"10", "20"} {
		if bucket, ok := b.Bucket(prefix); !ok || bucket.HalfOpen > bucket.Share {
			t.Fatalf("bucket %q = %+v, %v; want within share", prefix, bucket, ok)
		}
	}
}

func TestSnapshotRestoreKeepsAccounting(t *testing.T) {
	b := newBudget(8, 4, 4, 3, 2)
	addBucket(t, b, "10", 3)
	reserve(t, b, "l1", "10.1.1.1")
	reserve(t, b, "l2", "10.1.1.2")
	reserve(t, b, "l3", "10.1.1.3")
	if _, err := b.Establish("l1"); err != nil {
		t.Fatalf("Establish(l1) failed: %v", err)
	}
	if _, err := b.Discard("l2"); err != nil {
		t.Fatalf("Discard(l2) failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBudget(8, 4, 4, 3, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	usage := restored.Usage()
	if usage.HalfOpen != 1 || usage.Established != 1 || usage.Free != 7 {
		t.Fatalf("restored usage = %+v, want half open 1 established 1 free 7", usage)
	}
	if lease, ok := restored.Lease("l1"); !ok || lease.State != impl.LeaseEstablished {
		t.Fatalf("restored l1 = %+v, %v; want established", lease, ok)
	}
	if lease, ok := restored.Lease("l2"); !ok || lease.State != impl.LeaseDiscarded || lease.DiscardReason != impl.DiscardReleased {
		t.Fatalf("restored l2 = %+v, %v; want discarded/released", lease, ok)
	}
	bucket, ok := restored.Bucket("10")
	if !ok || bucket.Share != 3 || bucket.HalfOpen != 1 || bucket.Established != 1 {
		t.Fatalf("restored bucket = %+v, %v", bucket, ok)
	}
	next := reserve(t, restored, "l4", "10.4.4.4")
	if next.RemainingShare != 1 {
		t.Fatalf("remaining share after restore = %d, want 1", next.RemainingShare)
	}
}

func TestBadSnapshotLeavesStateUntouched(t *testing.T) {
	b := newBudget(4, 4, 4, 3, 2)
	addBucket(t, b, "10", 2)
	reserve(t, b, "l1", "10.1.1.1")
	before := b.Usage()
	if err := b.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	after := b.Usage()
	if after != before {
		t.Fatalf("usage changed by bad restore: before %+v after %+v", before, after)
	}
	if lease, ok := b.Lease("l1"); !ok || lease.State != impl.LeaseHalfOpen {
		t.Fatalf("lease after bad restore = %+v, %v", lease, ok)
	}
}
