package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-16"
)

var cacheNow = time.Date(2026, 4, 6, 9, 0, 0, 0, time.UTC)

func newCache(maxEntries, maxPerIssuer int) *impl.AssertionReplayCache {
	c := impl.NewAssertionReplayCache(impl.AssertionCacheConfig{
		MaxEntries:    maxEntries,
		MaxPerIssuer:  maxPerIssuer,
		DefaultWindow: time.Minute,
	})
	c.SetNow(cacheNow)
	return c
}

func TestConfigAndIdentityValidation(t *testing.T) {
	c := newCache(4, 2)
	if got := c.Config(); got.MaxEntries != 4 || got.MaxPerIssuer != 2 || got.DefaultWindow != time.Minute {
		t.Fatalf("Config() = %+v, want MaxEntries 4 MaxPerIssuer 2 DefaultWindow 1m", got)
	}
	if _, err := c.Admit("  ", "a-1", cacheNow.Add(time.Minute)); !errors.Is(err, impl.ErrInvalidAssertion) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidAssertion", err)
	}
	if _, err := c.Admit("issuer-a", " ", cacheNow.Add(time.Minute)); !errors.Is(err, impl.ErrInvalidAssertion) {
		t.Fatalf("blank assertion error = %v, want ErrInvalidAssertion", err)
	}
	if rec, ok := c.Seen("", "a-1"); ok {
		t.Fatalf("Seen with blank issuer = %+v, want absent", rec)
	}
	if _, err := c.Admit("issuer-a", "a-1", cacheNow); !errors.Is(err, impl.ErrExpiredAssertion) {
		t.Fatalf("window already over error = %v, want ErrExpiredAssertion", err)
	}
	if got := c.Count(); got != 0 {
		t.Fatalf("Count() = %d, want 0 after rejected admissions", got)
	}
}

func TestFirstAdmissionRegistersRecord(t *testing.T) {
	c := newCache(4, 2)
	expiry := cacheNow.Add(10 * time.Minute)
	decision, err := c.Admit("issuer-a", "a-1", expiry)
	if err != nil {
		t.Fatalf("Admit failed: %v", err)
	}
	if !decision.Accepted || decision.Replayed || decision.Reason != impl.ReasonRegistered {
		t.Fatalf("first decision = %+v, want accepted registered", decision)
	}
	if !decision.SeenAt.Equal(cacheNow) || !decision.ExpiresAt.Equal(expiry) || decision.Sequence != 1 {
		t.Fatalf("first decision = %+v, want seen %v expiry %v sequence 1", decision, cacheNow, expiry)
	}
	record, ok := c.Seen("issuer-a", "a-1")
	if !ok {
		t.Fatalf("Seen(issuer-a, a-1) missing after admission")
	}
	if !record.SeenAt.Equal(cacheNow) || !record.ExpiresAt.Equal(expiry) || record.Sequence != 1 {
		t.Fatalf("record = %+v, want seen %v expiry %v sequence 1", record, cacheNow, expiry)
	}
	if got := c.Count(); got != 1 {
		t.Fatalf("Count() = %d, want 1", got)
	}
	if got := c.CountIssuer("issuer-a"); got != 1 {
		t.Fatalf("CountIssuer(issuer-a) = %d, want 1", got)
	}
}

func TestDuplicateAdmissionIsReplay(t *testing.T) {
	c := newCache(4, 2)
	expiry := cacheNow.Add(10 * time.Minute)
	if _, err := c.Admit("issuer-a", "a-1", expiry); err != nil {
		t.Fatalf("first Admit failed: %v", err)
	}
	c.SetNow(cacheNow.Add(time.Minute))
	decision, err := c.Admit("issuer-a", "a-1", expiry)
	if err != nil {
		t.Fatalf("second Admit failed: %v", err)
	}
	if decision.Accepted || !decision.Replayed || decision.Reason != impl.ReasonAlreadySeen {
		t.Fatalf("second decision = %+v, want replayed already_seen", decision)
	}
	if got := c.Count(); got != 1 {
		t.Fatalf("Count() = %d, want 1 after duplicate", got)
	}
}

func TestAdmissionAfterWindowStartsNewRecord(t *testing.T) {
	c := newCache(4, 2)
	if _, err := c.Admit("issuer-a", "a-1", cacheNow.Add(5*time.Minute)); err != nil {
		t.Fatalf("first Admit failed: %v", err)
	}
	c.SetNow(cacheNow.Add(5 * time.Minute))
	newExpiry := cacheNow.Add(20 * time.Minute)
	decision, err := c.Admit("issuer-a", "a-1", newExpiry)
	if err != nil {
		t.Fatalf("re-admit after window failed: %v", err)
	}
	if !decision.Accepted || decision.Replayed {
		t.Fatalf("re-admit decision = %+v, want accepted", decision)
	}
	if !decision.SeenAt.Equal(cacheNow.Add(5*time.Minute)) || !decision.ExpiresAt.Equal(newExpiry) {
		t.Fatalf("re-admit decision = %+v, want seen %v expiry %v", decision, cacheNow.Add(5*time.Minute), newExpiry)
	}
	if got := c.Count(); got != 1 {
		t.Fatalf("Count() = %d, want 1", got)
	}
}

func TestExpiredRecordsDropFromReads(t *testing.T) {
	c := newCache(4, 2)
	if _, err := c.Admit("issuer-a", "a-1", cacheNow.Add(5*time.Minute)); err != nil {
		t.Fatalf("Admit failed: %v", err)
	}
	c.SetNow(cacheNow.Add(5 * time.Minute))
	if record, ok := c.Seen("issuer-a", "a-1"); ok {
		t.Fatalf("Seen after window = %+v, want absent", record)
	}
	if got := c.Count(); got != 0 {
		t.Fatalf("Count() = %d, want 0", got)
	}
	if got := c.CountIssuer("issuer-a"); got != 0 {
		t.Fatalf("CountIssuer(issuer-a) = %d, want 0", got)
	}
}

func TestSweepExpiredRemovesOnlyDueRecords(t *testing.T) {
	c := newCache(8, 4)
	specs := []struct {
		issuer string
		id     string
		window time.Duration
	}{
		{"issuer-a", "a-1", 5 * time.Minute},
		{"issuer-b", "b-1", 15 * time.Minute},
		{"issuer-a", "a-2", 25 * time.Minute},
	}
	for _, spec := range specs {
		if _, err := c.Admit(spec.issuer, spec.id, cacheNow.Add(spec.window)); err != nil {
			t.Fatalf("Admit(%s, %s) failed: %v", spec.issuer, spec.id, err)
		}
	}
	c.SetNow(cacheNow.Add(10 * time.Minute))
	if got := c.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired() = %d, want 1", got)
	}
	if record, ok := c.Seen("issuer-a", "a-1"); ok {
		t.Fatalf("issuer-a/a-1 = %+v, want swept", record)
	}
	if _, ok := c.Seen("issuer-b", "b-1"); !ok {
		t.Fatalf("issuer-b/b-1 missing after sweep")
	}
	c.SetNow(cacheNow.Add(20 * time.Minute))
	if got := c.SweepExpired(); got != 1 {
		t.Fatalf("second SweepExpired() = %d, want 1", got)
	}
	if got := c.Count(); got != 1 {
		t.Fatalf("Count() = %d, want 1", got)
	}
}

func TestSweepBeforeExpiryKeepsRecords(t *testing.T) {
	c := newCache(4, 2)
	if _, err := c.Admit("issuer-a", "a-1", cacheNow.Add(10*time.Minute)); err != nil {
		t.Fatalf("Admit(a-1) failed: %v", err)
	}
	if _, err := c.Admit("issuer-a", "a-2", cacheNow.Add(20*time.Minute)); err != nil {
		t.Fatalf("Admit(a-2) failed: %v", err)
	}
	c.SetNow(cacheNow.Add(5 * time.Minute))
	if got := c.SweepExpired(); got != 0 {
		t.Fatalf("SweepExpired() = %d, want 0 before any window ends", got)
	}
	if got := c.Count(); got != 2 {
		t.Fatalf("Count() = %d, want 2", got)
	}
}

func TestPurgeIssuerIsScopedAndReportsCount(t *testing.T) {
	c := newCache(8, 4)
	if _, err := c.Admit("issuer-a", "a-1", cacheNow.Add(10*time.Minute)); err != nil {
		t.Fatalf("Admit(a-1) failed: %v", err)
	}
	if _, err := c.Admit("issuer-a", "a-2", cacheNow.Add(20*time.Minute)); err != nil {
		t.Fatalf("Admit(a-2) failed: %v", err)
	}
	if _, err := c.Admit("issuer-b", "b-1", cacheNow.Add(30*time.Minute)); err != nil {
		t.Fatalf("Admit(b-1) failed: %v", err)
	}

	buckets := c.IssuerBuckets()
	if len(buckets) != 2 {
		t.Fatalf("IssuerBuckets() = %+v, want 2 buckets", buckets)
	}
	if buckets[0].IssuerID != "issuer-a" || buckets[0].Count != 2 {
		t.Fatalf("first bucket = %+v, want issuer-a count 2", buckets[0])
	}
	if buckets[1].IssuerID != "issuer-b" || buckets[1].Count != 1 {
		t.Fatalf("second bucket = %+v, want issuer-b count 1", buckets[1])
	}
	if want := cacheNow.Add(10 * time.Minute); !buckets[0].EarliestExpiry.Equal(want) {
		t.Fatalf("first bucket earliest expiry = %v, want %v", buckets[0].EarliestExpiry, want)
	}

	if got := c.PurgeIssuer("issuer-b"); got != 1 {
		t.Fatalf("PurgeIssuer(issuer-b) = %d, want 1", got)
	}
	if got := c.PurgeIssuer("issuer-a"); got != 2 {
		t.Fatalf("PurgeIssuer(issuer-a) = %d, want 2", got)
	}
	if got := c.Count(); got != 0 {
		t.Fatalf("Count() = %d, want 0", got)
	}
	if got := c.PurgeIssuer("issuer-a"); got != 0 {
		t.Fatalf("second PurgeIssuer(issuer-a) = %d, want 0", got)
	}
	if record, ok := c.Seen("issuer-a", "a-1"); ok {
		t.Fatalf("Seen(issuer-a, a-1) = %+v, want purged", record)
	}
}

func TestPerIssuerLimitRejectsNewKey(t *testing.T) {
	c := newCache(10, 2)
	expiry := cacheNow.Add(10 * time.Minute)
	if _, err := c.Admit("issuer-a", "a-1", expiry); err != nil {
		t.Fatalf("Admit(a-1) failed: %v", err)
	}
	if _, err := c.Admit("issuer-a", "a-2", expiry); err != nil {
		t.Fatalf("Admit(a-2) failed: %v", err)
	}
	if _, err := c.Admit("issuer-a", "a-3", expiry); !errors.Is(err, impl.ErrCacheFull) {
		t.Fatalf("third admission error = %v, want ErrCacheFull", err)
	}
	if got := c.CountIssuer("issuer-a"); got != 2 {
		t.Fatalf("CountIssuer(issuer-a) = %d, want 2", got)
	}
	if record, ok := c.Seen("issuer-a", "a-1"); !ok || !record.ExpiresAt.Equal(expiry) {
		t.Fatalf("issuer-a/a-1 = %+v, %v; want untouched record", record, ok)
	}
	if _, err := c.Admit("issuer-b", "b-1", expiry); err != nil {
		t.Fatalf("other issuer admission failed: %v", err)
	}
}

func TestTotalLimitRejectsNewKey(t *testing.T) {
	c := newCache(2, 5)
	expiry := cacheNow.Add(10 * time.Minute)
	if _, err := c.Admit("issuer-a", "a-1", expiry); err != nil {
		t.Fatalf("Admit(a-1) failed: %v", err)
	}
	if _, err := c.Admit("issuer-b", "b-1", expiry); err != nil {
		t.Fatalf("Admit(b-1) failed: %v", err)
	}
	if _, err := c.Admit("issuer-b", "b-2", expiry); !errors.Is(err, impl.ErrCacheFull) {
		t.Fatalf("over total limit error = %v, want ErrCacheFull", err)
	}
	if got := c.Count(); got != 2 {
		t.Fatalf("Count() = %d, want 2", got)
	}
	if _, err := c.Admit("issuer-a", "a-1", expiry); err != nil {
		t.Fatalf("duplicate admission at limit failed: %v", err)
	}
}

func TestLimitReclaimsExpiredRecordsOnly(t *testing.T) {
	c := newCache(2, 2)
	if _, err := c.Admit("issuer-a", "a-1", cacheNow.Add(5*time.Minute)); err != nil {
		t.Fatalf("Admit(a-1) failed: %v", err)
	}
	if _, err := c.Admit("issuer-b", "b-1", cacheNow.Add(15*time.Minute)); err != nil {
		t.Fatalf("Admit(b-1) failed: %v", err)
	}
	c.SetNow(cacheNow.Add(10 * time.Minute))
	if _, err := c.Admit("issuer-b", "b-2", cacheNow.Add(30*time.Minute)); err != nil {
		t.Fatalf("Admit after expiry reclaim failed: %v", err)
	}
	if got := c.Count(); got != 2 {
		t.Fatalf("Count() = %d, want 2", got)
	}
	if record, ok := c.Seen("issuer-a", "a-1"); ok {
		t.Fatalf("issuer-a/a-1 = %+v, want reclaimed", record)
	}
	if _, ok := c.Seen("issuer-b", "b-2"); !ok {
		t.Fatalf("issuer-b/b-2 missing after reclaim")
	}
}

func TestSnapshotRestoreRejectsSeenAssertion(t *testing.T) {
	c := newCache(8, 4)
	if _, err := c.Admit("issuer-a", "a-1", cacheNow.Add(10*time.Minute)); err != nil {
		t.Fatalf("Admit(a-1) failed: %v", err)
	}
	if _, err := c.Admit("issuer-a", "a-2", cacheNow.Add(20*time.Minute)); err != nil {
		t.Fatalf("Admit(a-2) failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("Snapshot returned empty payload")
	}
	restored := impl.NewAssertionReplayCache(impl.AssertionCacheConfig{
		MaxEntries:    1,
		MaxPerIssuer:  1,
		DefaultWindow: time.Second,
	})
	restored.SetNow(cacheNow)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got.MaxEntries != 8 || got.MaxPerIssuer != 4 || got.DefaultWindow != time.Minute {
		t.Fatalf("restored Config() = %+v, want snapshot limits 8/4/1m", got)
	}
	decision, err := restored.Admit("issuer-a", "a-1", cacheNow.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("Admit after restore failed: %v", err)
	}
	if decision.Accepted || !decision.Replayed || decision.Reason != impl.ReasonAlreadySeen {
		t.Fatalf("decision after restore = %+v, want replay", decision)
	}
	if got := restored.Count(); got != 2 {
		t.Fatalf("restored Count() = %d, want 2", got)
	}
}

func TestRestoreCorruptPayloadKeepsState(t *testing.T) {
	c := newCache(8, 4)
	if _, err := c.Admit("issuer-a", "a-1", cacheNow.Add(10*time.Minute)); err != nil {
		t.Fatalf("Admit failed: %v", err)
	}
	before, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := c.Restore([]byte(`{"format":"other"}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("restore of foreign payload error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("restore of broken payload error = %v, want ErrBadSnapshot", err)
	}
	after, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after bad restore failed: %v", err)
	}
	if string(before) != string(after) {
		t.Fatalf("cache changed after rejected restore")
	}
	if got := c.Count(); got != 1 {
		t.Fatalf("Count() = %d, want 1", got)
	}
}

func TestConcurrentFirstAdmissionSingleWinner(t *testing.T) {
	c := newCache(8, 8)
	const workers = 16
	expiry := cacheNow.Add(10 * time.Minute)
	decisions := make([]impl.AssertionDecision, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			decisions[i], errs[i] = c.Admit("issuer-a", "race-1", expiry)
		}(i)
	}
	wg.Wait()
	accepted := 0
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d error = %v", i, errs[i])
		}
		if decisions[i].Accepted {
			accepted++
			if !decisions[i].ExpiresAt.Equal(expiry) {
				t.Fatalf("worker %d expiry = %v, want %v", i, decisions[i].ExpiresAt, expiry)
			}
		} else if !decisions[i].Replayed {
			t.Fatalf("worker %d decision = %+v, want replay", i, decisions[i])
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted admissions = %d, want exactly 1", accepted)
	}
	if got := c.Count(); got != 1 {
		t.Fatalf("Count() = %d, want 1", got)
	}
}

func TestRestoreDropsRecordsAlreadyExpired(t *testing.T) {
	c := newCache(8, 4)
	if _, err := c.Admit("issuer-a", "a-1", cacheNow.Add(5*time.Minute)); err != nil {
		t.Fatalf("Admit failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCache(8, 4)
	restored.SetNow(cacheNow.Add(6 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Count(); got != 0 {
		t.Fatalf("restored Count() = %d, want 0 for already expired records", got)
	}
	if record, ok := restored.Seen("issuer-a", "a-1"); ok {
		t.Fatalf("restored Seen(issuer-a, a-1) = %+v, want absent", record)
	}
	decision, err := restored.Admit("issuer-a", "a-1", cacheNow.Add(20*time.Minute))
	if err != nil {
		t.Fatalf("Admit after restore failed: %v", err)
	}
	if !decision.Accepted {
		t.Fatalf("decision after restore = %+v, want accepted", decision)
	}
}
