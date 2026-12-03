package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-02"
)

func newFanout() *impl.SignedCounterFanout {
	return impl.NewSignedCounterFanout(impl.FanoutConfig{MaxReceivers: 4, MaxCounter: 1000})
}

func issuePair(t *testing.T, f *impl.SignedCounterFanout, requestID string) impl.Grant {
	t.Helper()
	grant, err := f.Issue(requestID, 10, []impl.RangeSpec{
		{ReceiverID: "peer-a", Start: 1, End: 4},
		{ReceiverID: "peer-b", Start: 5, End: 10},
	})
	if err != nil {
		t.Fatalf("Issue(%q) failed: %v", requestID, err)
	}
	return grant
}

func mustConsume(t *testing.T, f *impl.SignedCounterFanout, requestID, receiverID string, seq uint64) impl.ConsumeResult {
	t.Helper()
	res, err := f.Consume(requestID, receiverID, seq)
	if err != nil {
		t.Fatalf("Consume(%q, %q, %d) failed: %v", requestID, receiverID, seq, err)
	}
	return res
}

func TestIssueCreatesDisjointRanges(t *testing.T) {
	f := newFanout()
	grant := issuePair(t, f, "req-1")
	if grant.RequestID != "req-1" || grant.Total != 10 || grant.Closed {
		t.Fatalf("grant = %+v, want open request total 10", grant)
	}
	if len(grant.Ranges) != 2 {
		t.Fatalf("range count = %d, want 2", len(grant.Ranges))
	}
	if grant.Ranges[0].ReceiverID != "peer-a" || grant.Ranges[0].Start != 1 || grant.Ranges[0].End != 4 {
		t.Fatalf("first range = %+v, want peer-a 1..4", grant.Ranges[0])
	}
	if grant.Ranges[0].State != impl.RangeIssued || grant.Ranges[1].State != impl.RangeIssued {
		t.Fatalf("new range states = %q/%q, want issued", grant.Ranges[0].State, grant.Ranges[1].State)
	}
	if got, ok := f.RangeOf("req-1", "peer-b"); !ok || got.End != 10 {
		t.Fatalf("RangeOf(peer-b) = %+v/%v, want end 10", got, ok)
	}
	if _, ok := f.GrantOf("req-1"); !ok {
		t.Fatalf("GrantOf(req-1) not found")
	}
}

func TestIssueRejectsOverlapAtomically(t *testing.T) {
	f := newFanout()
	_, err := f.Issue("req-overlap", 10, []impl.RangeSpec{
		{ReceiverID: "peer-a", Start: 1, End: 5},
		{ReceiverID: "peer-b", Start: 4, End: 9},
	})
	if !errors.Is(err, impl.ErrRangeOverlap) {
		t.Fatalf("overlap error = %v, want ErrRangeOverlap", err)
	}
	if _, ok := f.GrantOf("req-overlap"); ok {
		t.Fatalf("grant stored after rejected issue")
	}
	if _, ok := f.RangeOf("req-overlap", "peer-a"); ok {
		t.Fatalf("range stored after rejected issue")
	}
}

func TestIssueRejectsInvalidSpecs(t *testing.T) {
	f := newFanout()
	cases := []struct {
		name  string
		specs []impl.RangeSpec
		want  error
	}{
		{"zero start", []impl.RangeSpec{{ReceiverID: "peer-a", Start: 0, End: 3}}, impl.ErrInvalidRange},
		{"end over total", []impl.RangeSpec{{ReceiverID: "peer-a", Start: 1, End: 11}}, impl.ErrInvalidRange},
		{"reversed", []impl.RangeSpec{{ReceiverID: "peer-a", Start: 5, End: 3}}, impl.ErrInvalidRange},
		{"blank receiver", []impl.RangeSpec{{ReceiverID: "   ", Start: 1, End: 3}}, impl.ErrInvalidReceiver},
		{"duplicate receiver", []impl.RangeSpec{{ReceiverID: "peer-a", Start: 1, End: 3}, {ReceiverID: "peer-a", Start: 4, End: 6}}, impl.ErrDuplicateReceiver},
	}
	for _, tc := range cases {
		if _, err := f.Issue("req-"+tc.name, 10, tc.specs); !errors.Is(err, tc.want) {
			t.Fatalf("%s error = %v, want %v", tc.name, err, tc.want)
		}
		if _, ok := f.GrantOf("req-" + tc.name); ok {
			t.Fatalf("%s left a stored grant", tc.name)
		}
	}
}

func TestIssueLimitsAndDuplicates(t *testing.T) {
	f := newFanout()
	if _, err := f.Issue("req-big", 1001, []impl.RangeSpec{{ReceiverID: "peer-a", Start: 1, End: 1001}}); !errors.Is(err, impl.ErrCounterLimit) {
		t.Fatalf("over counter limit error = %v, want ErrCounterLimit", err)
	}
	if _, err := f.Issue("req-zero", 0, []impl.RangeSpec{{ReceiverID: "peer-a", Start: 1, End: 1}}); !errors.Is(err, impl.ErrCounterLimit) {
		t.Fatalf("zero total error = %v, want ErrCounterLimit", err)
	}
	if _, err := f.Issue("req-many", 10, []impl.RangeSpec{
		{ReceiverID: "peer-a", Start: 1, End: 2},
		{ReceiverID: "peer-b", Start: 3, End: 4},
		{ReceiverID: "peer-c", Start: 5, End: 6},
		{ReceiverID: "peer-d", Start: 7, End: 8},
		{ReceiverID: "peer-e", Start: 9, End: 10},
	}); !errors.Is(err, impl.ErrReceiverLimit) {
		t.Fatalf("too many receivers error = %v, want ErrReceiverLimit", err)
	}
	if _, err := f.Issue("   ", 10, []impl.RangeSpec{{ReceiverID: "peer-a", Start: 1, End: 2}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	issuePair(t, f, "req-dup")
	if _, err := f.Issue("req-dup", 10, []impl.RangeSpec{{ReceiverID: "peer-c", Start: 1, End: 2}}); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate request error = %v, want ErrRequestExists", err)
	}
}

func TestConsumeAdvancesWatermark(t *testing.T) {
	f := newFanout()
	issuePair(t, f, "req-1")
	for _, seq := range []uint64{1, 3, 4} {
		res := mustConsume(t, f, "req-1", "peer-a", seq)
		if !res.Accepted || res.Duplicate || res.Reason != impl.ReasonOK {
			t.Fatalf("consume %d = %+v, want accepted ok", seq, res)
		}
	}
	wm, ok := f.Watermark("req-1", "peer-a")
	if !ok || wm != 4 {
		t.Fatalf("watermark = %d/%v, want 4", wm, ok)
	}
	count, ok := f.ConsumedCount("req-1", "peer-a")
	if !ok || count != 3 {
		t.Fatalf("consumed count = %d/%v, want 3", count, ok)
	}
	rng, ok := f.RangeOf("req-1", "peer-a")
	if !ok || rng.State != impl.RangeExhausted {
		t.Fatalf("range state = %+v/%v, want exhausted", rng, ok)
	}
}

func TestConsumeOutOfRangeRejected(t *testing.T) {
	f := newFanout()
	issuePair(t, f, "req-1")
	res := mustConsume(t, f, "req-1", "peer-b", 4)
	if res.Accepted || res.Reason != impl.ReasonOutOfRange {
		t.Fatalf("out of range result = %+v, want rejected out_of_range", res)
	}
	if wm, _ := f.Watermark("req-1", "peer-b"); wm != 0 {
		t.Fatalf("watermark after rejection = %d, want 0", wm)
	}
	if got := f.Rejections("req-1"); len(got) != 1 || !strings.Contains(got[0], impl.ReasonOutOfRange) {
		t.Fatalf("rejections = %v, want one out_of_range entry", got)
	}
}

func TestConsumeBelowWatermarkRejected(t *testing.T) {
	f := newFanout()
	issuePair(t, f, "req-1")
	mustConsume(t, f, "req-1", "peer-b", 7)
	res := mustConsume(t, f, "req-1", "peer-b", 6)
	if res.Accepted || res.Reason != impl.ReasonBelowWatermark {
		t.Fatalf("below watermark result = %+v, want rejected below_watermark", res)
	}
	if res.Watermark != 7 {
		t.Fatalf("result watermark = %d, want 7", res.Watermark)
	}
	if wm, _ := f.Watermark("req-1", "peer-b"); wm != 7 {
		t.Fatalf("watermark = %d, want 7", wm)
	}
}

func TestConsumeDuplicateIdempotent(t *testing.T) {
	f := newFanout()
	issuePair(t, f, "req-1")
	mustConsume(t, f, "req-1", "peer-b", 5)
	res := mustConsume(t, f, "req-1", "peer-b", 5)
	if !res.Accepted || !res.Duplicate || res.Reason != impl.ReasonDuplicate {
		t.Fatalf("duplicate result = %+v, want accepted duplicate", res)
	}
	count, _ := f.ConsumedCount("req-1", "peer-b")
	if count != 1 {
		t.Fatalf("consumed count = %d, want 1", count)
	}
	if wm, _ := f.Watermark("req-1", "peer-b"); wm != 5 {
		t.Fatalf("watermark = %d, want 5", wm)
	}
}

func TestReturnRangeClosesTail(t *testing.T) {
	f := newFanout()
	issuePair(t, f, "req-1")
	rng, err := f.ReturnRange("req-1", "peer-b")
	if err != nil {
		t.Fatalf("ReturnRange failed: %v", err)
	}
	if rng.State != impl.RangeClosed || rng.ReceiverID != "peer-b" {
		t.Fatalf("returned range = %+v, want closed peer-b", rng)
	}
	if _, err := f.Consume("req-1", "peer-b", 5); !errors.Is(err, impl.ErrRangeClosed) {
		t.Fatalf("consume on returned range error = %v, want ErrRangeClosed", err)
	}
	if _, ok := f.Watermark("req-1", "peer-b"); !ok {
		t.Fatalf("watermark unavailable after return")
	}
	if _, err := f.ReturnRange("req-1", "peer-b"); !errors.Is(err, impl.ErrRangeClosed) {
		t.Fatalf("second return error = %v, want ErrRangeClosed", err)
	}
}

func TestCloseRequestIdempotent(t *testing.T) {
	f := newFanout()
	issuePair(t, f, "req-1")
	first, err := f.Close("req-1")
	if err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if !first.Closed {
		t.Fatalf("close result = %+v, want closed", first)
	}
	second, err := f.Close("req-1")
	if err != nil || !second.Closed {
		t.Fatalf("second close = %+v/%v, want closed without error", second, err)
	}
	if _, err := f.Consume("req-1", "peer-a", 1); !errors.Is(err, impl.ErrRequestClosed) {
		t.Fatalf("consume after close error = %v, want ErrRequestClosed", err)
	}
	if _, err := f.ReturnRange("req-1", "peer-a"); !errors.Is(err, impl.ErrRequestClosed) {
		t.Fatalf("return after close error = %v, want ErrRequestClosed", err)
	}
}

func TestUnknownIdentifiers(t *testing.T) {
	f := newFanout()
	issuePair(t, f, "req-1")
	if _, err := f.Consume("req-missing", "peer-a", 1); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("unknown request error = %v, want ErrRequestNotFound", err)
	}
	if _, err := f.Consume("req-1", "peer-x", 1); !errors.Is(err, impl.ErrReceiverNotFound) {
		t.Fatalf("unknown receiver error = %v, want ErrReceiverNotFound", err)
	}
	if _, ok := f.Watermark("req-1", "peer-x"); ok {
		t.Fatalf("watermark for unknown receiver returned ok")
	}
	if _, ok := f.GrantOf("req-missing"); ok {
		t.Fatalf("GrantOf for unknown request returned ok")
	}
}

func TestSnapshotRestoreKeepsWatermark(t *testing.T) {
	f := newFanout()
	issuePair(t, f, "req-1")
	mustConsume(t, f, "req-1", "peer-b", 5)
	mustConsume(t, f, "req-1", "peer-b", 8)
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFanout()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if wm, ok := restored.Watermark("req-1", "peer-b"); !ok || wm != 8 {
		t.Fatalf("restored watermark = %d/%v, want 8", wm, ok)
	}
	if count, _ := restored.ConsumedCount("req-1", "peer-b"); count != 2 {
		t.Fatalf("restored consumed count = %d, want 2", count)
	}
	res := mustConsume(t, restored, "req-1", "peer-b", 6)
	if res.Accepted || res.Reason != impl.ReasonBelowWatermark {
		t.Fatalf("below watermark after restore = %+v, want rejected", res)
	}
	if res := mustConsume(t, restored, "req-1", "peer-b", 8); !res.Duplicate {
		t.Fatalf("duplicate after restore = %+v, want duplicate", res)
	}
}

func TestRestoreMalformedKeepsState(t *testing.T) {
	f := newFanout()
	issuePair(t, f, "req-1")
	mustConsume(t, f, "req-1", "peer-a", 2)
	if err := f.Restore([]byte("not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if wm, ok := f.Watermark("req-1", "peer-a"); !ok || wm != 2 {
		t.Fatalf("watermark after failed restore = %d/%v, want 2", wm, ok)
	}
	bad := []byte(`{"Grants":[{"RequestID":"req-x","Total":10,"Ranges":[{"ReceiverID":"peer-a","Start":1,"End":4,"Watermark":9,"State":"issued"}]}]}`)
	if err := f.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("watermark over end restore error = %v, want ErrBadSnapshot", err)
	}
}

func TestRejectionsRecorded(t *testing.T) {
	f := newFanout()
	issuePair(t, f, "req-1")
	mustConsume(t, f, "req-1", "peer-a", 9)
	mustConsume(t, f, "req-1", "peer-b", 7)
	mustConsume(t, f, "req-1", "peer-b", 6)
	mustConsume(t, f, "req-1", "peer-a", 2)
	got := f.Rejections("req-1")
	if len(got) != 2 {
		t.Fatalf("rejections = %v, want 2 entries", got)
	}
	if !strings.Contains(got[0], "out_of_range") || !strings.Contains(got[1], "below_watermark") {
		t.Fatalf("rejections = %v, want out_of_range then below_watermark", got)
	}
	if f.Rejections("req-missing") != nil {
		t.Fatalf("rejections for unknown request not nil")
	}
}

func TestConcurrentConsumeAndWatermarkReads(t *testing.T) {
	f := newFanout()
	issuePair(t, f, "req-1")
	const readers = 6
	var wg sync.WaitGroup
	start := make(chan struct{})
	var mu sync.Mutex
	observed := make([]uint64, 0, readers*3)
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for round := 0; round < 3; round++ {
				wm, ok := f.Watermark("req-1", "peer-a")
				if !ok {
					continue
				}
				if _, found := f.RangeOf("req-1", "peer-a"); !found {
					continue
				}
				mu.Lock()
				observed = append(observed, wm)
				mu.Unlock()
			}
		}()
	}
	close(start)
	for _, seq := range []uint64{1, 2, 3} {
		mustConsume(t, f, "req-1", "peer-a", seq)
	}
	wg.Wait()
	mustConsume(t, f, "req-1", "peer-a", 4)
	if wm, _ := f.Watermark("req-1", "peer-a"); wm != 4 {
		t.Fatalf("final watermark = %d, want 4", wm)
	}
	for _, wm := range observed {
		if wm > 4 {
			t.Fatalf("observed watermark %d exceeds final 4", wm)
		}
	}
	if count, _ := f.ConsumedCount("req-1", "peer-a"); count != 4 {
		t.Fatalf("consumed count = %d, want 4", count)
	}
}
