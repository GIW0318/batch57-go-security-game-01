package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-15"
)

func newLadder() *impl.BidIncrementLadder {
	return impl.NewBidIncrementLadder(impl.LadderConfig{
		MaxLots:        8,
		MaxBidsPerLot:  10,
		MaxLadderSteps: 3,
		LateWindow:     2,
		Extension:      5,
		MaxDuration:    100,
	})
}

func newTightLadder(maxLots, maxBids int) *impl.BidIncrementLadder {
	return impl.NewBidIncrementLadder(impl.LadderConfig{
		MaxLots:        maxLots,
		MaxBidsPerLot:  maxBids,
		MaxLadderSteps: 3,
		LateWindow:     2,
		Extension:      5,
		MaxDuration:    100,
	})
}

func openLot(t *testing.T, l *impl.BidIncrementLadder, lotID string, start int64, duration int64) impl.LotState {
	t.Helper()
	state, err := l.OpenLot(lotID, start, duration)
	if err != nil {
		t.Fatalf("OpenLot(%q, %d, %d) failed: %v", lotID, start, duration, err)
	}
	return state
}

func setLadder(t *testing.T, l *impl.BidIncrementLadder, lotID string, rungs []impl.LadderRung) {
	t.Helper()
	if err := l.SetLadder(lotID, rungs); err != nil {
		t.Fatalf("SetLadder(%q) failed: %v", lotID, err)
	}
}

func placeBid(t *testing.T, l *impl.BidIncrementLadder, lotID, bidder string, amount int64) impl.BidRecord {
	t.Helper()
	rec, err := l.PlaceBid(lotID, bidder, amount)
	if err != nil {
		t.Fatalf("PlaceBid(%q, %q, %d) failed: %v", lotID, bidder, amount, err)
	}
	return rec
}

func requireLot(t *testing.T, l *impl.BidIncrementLadder, lotID string) impl.LotState {
	t.Helper()
	state, ok := l.LotStateOf(lotID)
	if !ok {
		t.Fatalf("LotStateOf(%q) not found", lotID)
	}
	return state
}

func TestOpenLotDefaults(t *testing.T) {
	l := newLadder()
	state := openLot(t, l, " lot-1 ", 100, 10)
	if state.LotID != "lot-1" || state.State != impl.LotOpen {
		t.Fatalf("opened lot = %+v, want open lot-1", state)
	}
	if state.StartPrice != 100 || state.CurrentPrice != 100 || state.LeaderID != "" {
		t.Fatalf("opened prices = %+v, want start and current 100 without leader", state)
	}
	if state.OpenTick != 0 || state.CloseTick != 10 {
		t.Fatalf("opened ticks = %+v, want open 0 close 10", state)
	}
	if state.ExtensionUsed || state.AcceptedBids != 0 {
		t.Fatalf("opened flags = %+v, want unused extension and no accepted bids", state)
	}
	if got := requireLot(t, l, "lot-1"); got != state {
		t.Fatalf("stored lot = %+v, want %+v", got, state)
	}
}

func TestOpenLotValidation(t *testing.T) {
	l := newLadder()
	if _, err := l.OpenLot("  ", 100, 10); !errors.Is(err, impl.ErrInvalidLot) {
		t.Fatalf("blank lot error = %v, want ErrInvalidLot", err)
	}
	if _, err := l.OpenLot("lot-1", 0, 10); !errors.Is(err, impl.ErrInvalidPrice) {
		t.Fatalf("zero start price error = %v, want ErrInvalidPrice", err)
	}
	if _, err := l.OpenLot("lot-1", 100, 0); !errors.Is(err, impl.ErrInvalidLot) {
		t.Fatalf("zero duration error = %v, want ErrInvalidLot", err)
	}
	if _, err := l.OpenLot("lot-1", 100, 101); !errors.Is(err, impl.ErrInvalidLot) {
		t.Fatalf("oversized duration error = %v, want ErrInvalidLot", err)
	}
	openLot(t, l, "lot-1", 100, 10)
	if _, err := l.OpenLot("lot-1", 200, 10); !errors.Is(err, impl.ErrLotExists) {
		t.Fatalf("duplicate lot error = %v, want ErrLotExists", err)
	}

	capped := newTightLadder(1, 10)
	openLot(t, capped, "only", 100, 10)
	if _, err := capped.OpenLot("second", 100, 10); !errors.Is(err, impl.ErrLotLimit) {
		t.Fatalf("lot over limit error = %v, want ErrLotLimit", err)
	}
}

func TestLadderValidation(t *testing.T) {
	l := newLadder()
	if err := l.SetLadder("missing", []impl.LadderRung{{FromPrice: 0, Increment: 10}}); !errors.Is(err, impl.ErrLotNotFound) {
		t.Fatalf("missing lot ladder error = %v, want ErrLotNotFound", err)
	}
	openLot(t, l, "lot-1", 100, 10)
	cases := [][]impl.LadderRung{
		nil,
		{{FromPrice: 10, Increment: 10}},
		{{FromPrice: 0, Increment: 0}},
		{{FromPrice: 0, Increment: 10}, {FromPrice: 0, Increment: 20}},
		{{FromPrice: 0, Increment: 10}, {FromPrice: 500, Increment: 0}},
		{{FromPrice: 0, Increment: 10}, {FromPrice: 100, Increment: 10}, {FromPrice: 200, Increment: 10}, {FromPrice: 300, Increment: 10}},
	}
	for i, rungs := range cases {
		if err := l.SetLadder("lot-1", rungs); !errors.Is(err, impl.ErrInvalidLadder) {
			t.Fatalf("case %d ladder error = %v, want ErrInvalidLadder", i, err)
		}
	}
	setLadder(t, l, "lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 10}, {FromPrice: 1000, Increment: 50}})
	if got, err := l.MinIncrement("lot-1"); err != nil || got != 10 {
		t.Fatalf("MinIncrement at 100 = %d, %v; want 10", got, err)
	}
}

func TestLadderLockedAfterFirstBid(t *testing.T) {
	l := newLadder()
	openLot(t, l, "lot-1", 100, 10)
	setLadder(t, l, "lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 10}})
	if rec := placeBid(t, l, "lot-1", "p1", 111); !rec.Accepted {
		t.Fatalf("bid record = %+v, want accepted", rec)
	}
	if err := l.SetLadder("lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 5}}); !errors.Is(err, impl.ErrLotState) {
		t.Fatalf("ladder after accepted bid error = %v, want ErrLotState", err)
	}

	openLot(t, l, "lot-2", 100, 10)
	placeBid(t, l, "lot-2", "p1", 50)
	if err := l.SetLadder("lot-2", []impl.LadderRung{{FromPrice: 0, Increment: 5}}); !errors.Is(err, impl.ErrLotState) {
		t.Fatalf("ladder after rejected bid error = %v, want ErrLotState", err)
	}
}

func TestMinIncrementBands(t *testing.T) {
	l := newLadder()
	openLot(t, l, "lot-1", 100, 10)
	setLadder(t, l, "lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 10}, {FromPrice: 1000, Increment: 50}})

	if got, err := l.MinIncrement("lot-1"); err != nil || got != 10 {
		t.Fatalf("band below 1000 = %d, %v; want 10", got, err)
	}
	placeBid(t, l, "lot-1", "p1", 111)
	placeBid(t, l, "lot-1", "p2", 1110)
	if got, err := l.MinIncrement("lot-1"); err != nil || got != 50 {
		t.Fatalf("band at 1110 = %d, %v; want 50", got, err)
	}
	placeBid(t, l, "lot-1", "p3", 1161)
	if got, err := l.MinIncrement("lot-1"); err != nil || got != 50 {
		t.Fatalf("band at 1161 = %d, %v; want 50", got, err)
	}
	if _, err := l.MinIncrement("missing"); !errors.Is(err, impl.ErrLotNotFound) {
		t.Fatalf("missing lot increment error = %v, want ErrLotNotFound", err)
	}
}

func TestBelowIncrementRejected(t *testing.T) {
	l := newLadder()
	openLot(t, l, "lot-1", 100, 10)
	setLadder(t, l, "lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 10}})

	rec := placeBid(t, l, "lot-1", "p1", 109)
	if rec.Accepted || rec.RejectCode != impl.RejectBelowIncrement {
		t.Fatalf("low bid = %+v, want below_increment rejection", rec)
	}
	state := requireLot(t, l, "lot-1")
	if state.CurrentPrice != 100 || state.LeaderID != "" || state.AcceptedBids != 0 {
		t.Fatalf("state after low bid = %+v, want unchanged", state)
	}
	placeBid(t, l, "lot-1", "p2", 111)
	rec = placeBid(t, l, "lot-1", "p3", 120)
	if rec.Accepted || rec.RejectCode != impl.RejectBelowIncrement {
		t.Fatalf("second low bid = %+v, want below_increment rejection", rec)
	}
	if state := requireLot(t, l, "lot-1"); state.CurrentPrice != 111 || state.LeaderID != "p2" {
		t.Fatalf("state after second low bid = %+v, want 111 led by p2", state)
	}
}

func TestAcceptedBidUpdatesPriceAndLeader(t *testing.T) {
	l := newLadder()
	openLot(t, l, "lot-1", 100, 10)
	setLadder(t, l, "lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 10}})

	rec := placeBid(t, l, "lot-1", "p1", 111)
	if !rec.Accepted || rec.Seq != 1 || rec.Amount != 111 || rec.Tick != 0 {
		t.Fatalf("first bid = %+v, want accepted seq 1 at tick 0", rec)
	}
	rec = placeBid(t, l, "lot-1", "p2", 122)
	if !rec.Accepted || rec.Seq != 2 {
		t.Fatalf("second bid = %+v, want accepted seq 2", rec)
	}
	state := requireLot(t, l, "lot-1")
	if state.CurrentPrice != 122 || state.LeaderID != "p2" || state.AcceptedBids != 2 {
		t.Fatalf("state after bids = %+v, want 122 led by p2 with 2 accepted", state)
	}
}

func TestExtensionWithinLateWindow(t *testing.T) {
	l := newLadder()
	openLot(t, l, "lot-1", 100, 10)
	setLadder(t, l, "lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 10}})

	l.AdvanceTick(7)
	placeBid(t, l, "lot-1", "p1", 111)
	if _, err := l.ExtendOnce("lot-1"); !errors.Is(err, impl.ErrLotState) {
		t.Fatalf("extension before late window error = %v, want ErrLotState", err)
	}
	if state := requireLot(t, l, "lot-1"); state.CloseTick != 10 || state.State != impl.LotOpen {
		t.Fatalf("state after early extension = %+v, want open with close 10", state)
	}

	l.AdvanceTick(1)
	placeBid(t, l, "lot-1", "p2", 122)
	state, err := l.ExtendOnce("lot-1")
	if err != nil {
		t.Fatalf("ExtendOnce in late window failed: %v", err)
	}
	if state.CloseTick != 15 || !state.ExtensionUsed || state.State != impl.LotExtended {
		t.Fatalf("extended state = %+v, want close 15 extended with flag", state)
	}

	l.AdvanceTick(5)
	placeBid(t, l, "lot-1", "p3", 133)
	if _, err := l.ExtendOnce("lot-1"); !errors.Is(err, impl.ErrLotState) {
		t.Fatalf("second extension error = %v, want ErrLotState", err)
	}
	if state := requireLot(t, l, "lot-1"); state.CloseTick != 15 {
		t.Fatalf("close tick after second extension = %d, want 15", state.CloseTick)
	}
}

func TestExtensionRejectedOutsideLateWindow(t *testing.T) {
	l := newLadder()
	openLot(t, l, "lot-1", 100, 10)
	setLadder(t, l, "lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 10}})

	if _, err := l.ExtendOnce("lot-1"); !errors.Is(err, impl.ErrLotState) {
		t.Fatalf("extension without bids error = %v, want ErrLotState", err)
	}
	placeBid(t, l, "lot-1", "p1", 111)
	if _, err := l.ExtendOnce("lot-1"); !errors.Is(err, impl.ErrLotState) {
		t.Fatalf("extension at tick 0 error = %v, want ErrLotState", err)
	}
	state := requireLot(t, l, "lot-1")
	if state.CloseTick != 10 || state.ExtensionUsed {
		t.Fatalf("state after rejected extension = %+v, want unchanged close 10", state)
	}
	if _, err := l.ExtendOnce("missing"); !errors.Is(err, impl.ErrLotNotFound) {
		t.Fatalf("missing lot extension error = %v, want ErrLotNotFound", err)
	}
}

func TestCloseLotRules(t *testing.T) {
	l := newLadder()
	openLot(t, l, "lot-1", 100, 10)
	setLadder(t, l, "lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 10}})
	placeBid(t, l, "lot-1", "p1", 111)

	l.AdvanceTick(9)
	if _, err := l.CloseLot("lot-1"); !errors.Is(err, impl.ErrLotState) {
		t.Fatalf("early close error = %v, want ErrLotState", err)
	}
	if state := requireLot(t, l, "lot-1"); state.State != impl.LotOpen {
		t.Fatalf("state after early close = %q, want open", state.State)
	}

	l.AdvanceTick(1)
	closed, err := l.CloseLot("lot-1")
	if err != nil || closed.State != impl.LotClosed {
		t.Fatalf("CloseLot = %+v, %v; want closed", closed, err)
	}
	again, err := l.CloseLot("lot-1")
	if err != nil || again != closed {
		t.Fatalf("second CloseLot = %+v, %v; want same closed state", again, err)
	}

	rec := placeBid(t, l, "lot-1", "p2", 999)
	if rec.Accepted || rec.RejectCode != impl.RejectLotClosed {
		t.Fatalf("bid after close = %+v, want lot_closed rejection", rec)
	}
	state := requireLot(t, l, "lot-1")
	if state.CurrentPrice != 111 || state.LeaderID != "p1" {
		t.Fatalf("state after closed bid = %+v, want 111 led by p1", state)
	}
}

func TestBidBudget(t *testing.T) {
	l := newTightLadder(4, 2)
	openLot(t, l, "lot-1", 100, 10)
	setLadder(t, l, "lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 10}})
	placeBid(t, l, "lot-1", "p1", 111)
	placeBid(t, l, "lot-1", "p2", 122)

	rec := placeBid(t, l, "lot-1", "p3", 133)
	if rec.Accepted || rec.RejectCode != impl.RejectBidBudget {
		t.Fatalf("third bid = %+v, want bid_budget rejection", rec)
	}
	state := requireLot(t, l, "lot-1")
	if state.CurrentPrice != 122 || state.AcceptedBids != 2 {
		t.Fatalf("state after budget rejection = %+v, want 122 with 2 accepted", state)
	}
}

func TestConcurrentBidsSingleWinner(t *testing.T) {
	l := newLadder()
	openLot(t, l, "lot-1", 100, 10)
	setLadder(t, l, "lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 10}})

	const workers = 16
	records := make(chan impl.BidRecord, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec, err := l.PlaceBid("lot-1", "p1", 111)
			records <- rec
			errs <- err
		}()
	}
	wg.Wait()
	close(records)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent bid failed: %v", err)
		}
	}
	accepted := 0
	seqs := make(map[int]bool)
	for rec := range records {
		if rec.Accepted {
			accepted++
		} else if rec.RejectCode != impl.RejectBelowIncrement {
			t.Fatalf("losing bid = %+v, want below_increment", rec)
		}
		if seqs[rec.Seq] {
			t.Fatalf("duplicate sequence %d", rec.Seq)
		}
		seqs[rec.Seq] = true
	}
	if accepted != 1 {
		t.Fatalf("accepted bids = %d, want exactly 1", accepted)
	}
	state := requireLot(t, l, "lot-1")
	if state.CurrentPrice != 111 || state.AcceptedBids != 1 {
		t.Fatalf("state after concurrent bids = %+v, want 111 with 1 accepted", state)
	}
	if len(seqs) != workers {
		t.Fatalf("sequence count = %d, want %d", len(seqs), workers)
	}
}

func TestBidLogOrderAndCopy(t *testing.T) {
	l := newLadder()
	openLot(t, l, "lot-1", 100, 10)
	setLadder(t, l, "lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 10}})
	placeBid(t, l, "lot-1", "p1", 111)
	placeBid(t, l, "lot-1", "p2", 109)
	l.AdvanceTick(3)
	placeBid(t, l, "lot-1", "p3", 122)

	log := l.BidLog("lot-1")
	if len(log) != 3 {
		t.Fatalf("bid log length = %d, want 3", len(log))
	}
	for i, rec := range log {
		if rec.Seq != i+1 {
			t.Fatalf("bid log[%d] seq = %d, want %d", i, rec.Seq, i+1)
		}
	}
	if log[1].Accepted || log[1].RejectCode != impl.RejectBelowIncrement {
		t.Fatalf("bid log[1] = %+v, want rejected low bid", log[1])
	}
	if log[2].Tick != 3 {
		t.Fatalf("bid log[2] tick = %d, want 3", log[2].Tick)
	}
	log[0].Amount = 1
	if got := l.BidLog("lot-1")[0].Amount; got != 111 {
		t.Fatalf("bid log copy amount = %d, want 111", got)
	}
	if got := l.BidLog("missing"); len(got) != 0 {
		t.Fatalf("missing lot bid log = %+v, want empty", got)
	}
}

func TestInvalidBidInputs(t *testing.T) {
	l := newLadder()
	if _, err := l.PlaceBid("missing", "p1", 100); !errors.Is(err, impl.ErrLotNotFound) {
		t.Fatalf("unknown lot bid error = %v, want ErrLotNotFound", err)
	}
	openLot(t, l, "lot-1", 100, 10)
	if _, err := l.PlaceBid("lot-1", "  ", 100); !errors.Is(err, impl.ErrInvalidBidder) {
		t.Fatalf("blank bidder error = %v, want ErrInvalidBidder", err)
	}
	if _, err := l.PlaceBid("lot-1", "p1", 0); !errors.Is(err, impl.ErrInvalidPrice) {
		t.Fatalf("zero amount error = %v, want ErrInvalidPrice", err)
	}
	if _, err := l.PlaceBid("lot-1", "p1", -5); !errors.Is(err, impl.ErrInvalidPrice) {
		t.Fatalf("negative amount error = %v, want ErrInvalidPrice", err)
	}
	if got := l.BidLog("lot-1"); len(got) != 0 {
		t.Fatalf("bid log after invalid inputs = %+v, want empty", got)
	}
}

func TestSnapshotRestore(t *testing.T) {
	l := newLadder()
	openLot(t, l, "lot-1", 100, 10)
	setLadder(t, l, "lot-1", []impl.LadderRung{{FromPrice: 0, Increment: 10}, {FromPrice: 500, Increment: 40}})
	placeBid(t, l, "lot-1", "p1", 111)
	openLot(t, l, "lot-2", 200, 20)
	l.AdvanceTick(4)
	placeBid(t, l, "lot-1", "p2", 600)

	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLadder()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := requireLot(t, restored, "lot-1"); got.CurrentPrice != 600 || got.LeaderID != "p2" {
		t.Fatalf("restored lot-1 = %+v, want 600 led by p2", got)
	}
	if got := requireLot(t, restored, "lot-2"); got.CurrentPrice != 200 {
		t.Fatalf("restored lot-2 = %+v, want 200", got)
	}
	if got, err := restored.MinIncrement("lot-1"); err != nil || got != 40 {
		t.Fatalf("restored increment = %d, %v; want 40", got, err)
	}
	if got := restored.BidLog("lot-1"); len(got) != 2 || got[1].Tick != 4 {
		t.Fatalf("restored bid log = %+v, want 2 records ending at tick 4", got)
	}
	if tick := restored.AdvanceTick(0); tick != 4 {
		t.Fatalf("restored tick = %d, want 4", tick)
	}

	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if got := requireLot(t, restored, "lot-1"); got.CurrentPrice != 600 {
		t.Fatalf("state after bad restore = %+v, want unchanged 600", got)
	}
}
