package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-14"
)

const (
	testSeller = "seller-1"
	testItem   = "item-1"
)

func newSettler(maxAuctions, maxBids int) *impl.AuctionEscrowSettler {
	return impl.NewAuctionEscrowSettler(impl.EscrowConfig{
		MaxAuctions:       maxAuctions,
		MaxBidsPerAuction: maxBids,
	})
}

func mustDeposit(t *testing.T, s *impl.AuctionEscrowSettler, bidder string, amount int64) {
	t.Helper()
	if err := s.Deposit(bidder, amount); err != nil {
		t.Fatalf("Deposit(%q, %d) failed: %v", bidder, amount, err)
	}
}

func mustList(t *testing.T, s *impl.AuctionEscrowSettler, auctionID string, reserve int64) impl.Auction {
	t.Helper()
	auction, err := s.List(auctionID, testSeller, testItem, reserve)
	if err != nil {
		t.Fatalf("List(%q, %d) failed: %v", auctionID, reserve, err)
	}
	return auction
}

func mustBid(t *testing.T, s *impl.AuctionEscrowSettler, auctionID, bidder string, amount int64) impl.BidResult {
	t.Helper()
	result, err := s.Bid(auctionID, bidder, amount)
	if err != nil {
		t.Fatalf("Bid(%q, %q, %d) failed: %v", auctionID, bidder, amount, err)
	}
	return result
}

func mustHammer(t *testing.T, s *impl.AuctionEscrowSettler, auctionID string) impl.Auction {
	t.Helper()
	auction, err := s.Hammer(auctionID)
	if err != nil {
		t.Fatalf("Hammer(%q) failed: %v", auctionID, err)
	}
	return auction
}

func mustSettle(t *testing.T, s *impl.AuctionEscrowSettler, auctionID string) impl.Settlement {
	t.Helper()
	settlement, err := s.Settle(auctionID)
	if err != nil {
		t.Fatalf("Settle(%q) failed: %v", auctionID, err)
	}
	return settlement
}

func TestDepositValidationAndBalance(t *testing.T) {
	s := newSettler(4, 4)
	if err := s.Deposit(" ", 10); !errors.Is(err, impl.ErrInvalidBid) {
		t.Fatalf("blank bidder error = %v, want ErrInvalidBid", err)
	}
	if err := s.Deposit("bidder-a", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero deposit error = %v, want ErrInvalidAmount", err)
	}
	if err := s.Deposit("bidder-a", -5); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative deposit error = %v, want ErrInvalidAmount", err)
	}
	mustDeposit(t, s, "bidder-a", 1000)
	mustDeposit(t, s, "bidder-a", 500)
	if got := s.BalanceOf("bidder-a"); got != 1500 {
		t.Fatalf("balance = %d, want 1500", got)
	}
	if got := s.BalanceOf("missing"); got != 0 {
		t.Fatalf("unknown balance = %d, want 0", got)
	}
}

func TestListValidationAndLimit(t *testing.T) {
	s := newSettler(1, 4)
	if _, err := s.List(" ", testSeller, testItem, 10); !errors.Is(err, impl.ErrInvalidAuction) {
		t.Fatalf("blank auction error = %v, want ErrInvalidAuction", err)
	}
	if _, err := s.List("a-1", " ", testItem, 10); !errors.Is(err, impl.ErrInvalidAuction) {
		t.Fatalf("blank seller error = %v, want ErrInvalidAuction", err)
	}
	if _, err := s.List("a-1", testSeller, "", 10); !errors.Is(err, impl.ErrInvalidAuction) {
		t.Fatalf("blank item error = %v, want ErrInvalidAuction", err)
	}
	if _, err := s.List("a-1", testSeller, testItem, -1); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative reserve error = %v, want ErrInvalidAmount", err)
	}
	auction := mustList(t, s, "a-1", 100)
	if auction.Status != impl.StatusListed || auction.Owner != testSeller || auction.HighBidder != "" || auction.Bids != 0 {
		t.Fatalf("listed auction = %+v, want listed with seller owner", auction)
	}
	if _, err := s.List("a-1", testSeller, testItem, 100); !errors.Is(err, impl.ErrAuctionExists) {
		t.Fatalf("duplicate auction error = %v, want ErrAuctionExists", err)
	}
	if _, err := s.List("a-2", testSeller, testItem, 100); !errors.Is(err, impl.ErrAuctionLimit) {
		t.Fatalf("auction limit error = %v, want ErrAuctionLimit", err)
	}
}

func TestBidValidation(t *testing.T) {
	s := newSettler(4, 4)
	mustList(t, s, "a-1", 100)
	if _, err := s.Bid("missing", "bidder-a", 100); !errors.Is(err, impl.ErrAuctionNotFound) {
		t.Fatalf("unknown auction error = %v, want ErrAuctionNotFound", err)
	}
	if _, err := s.Bid("a-1", testSeller, 100); !errors.Is(err, impl.ErrSelfBid) {
		t.Fatalf("self bid error = %v, want ErrSelfBid", err)
	}
	if _, err := s.Bid("a-1", " ", 100); !errors.Is(err, impl.ErrInvalidBid) {
		t.Fatalf("blank bidder error = %v, want ErrInvalidBid", err)
	}
	if _, err := s.Bid("a-1", "bidder-a", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero bid error = %v, want ErrInvalidAmount", err)
	}
	mustDeposit(t, s, "bidder-a", 100)
	if _, err := s.Bid("a-1", "bidder-a", 150); !errors.Is(err, impl.ErrInsufficientFunds) {
		t.Fatalf("insufficient funds error = %v, want ErrInsufficientFunds", err)
	}
	if got := s.BalanceOf("bidder-a"); got != 100 {
		t.Fatalf("balance after rejected bid = %d, want 100", got)
	}
	mustBid(t, s, "a-1", "bidder-a", 100)
	mustDeposit(t, s, "bidder-b", 500)
	if _, err := s.Bid("a-1", "bidder-b", 100); !errors.Is(err, impl.ErrBidTooLow) {
		t.Fatalf("equal bid error = %v, want ErrBidTooLow", err)
	}
	if _, err := s.Bid("a-1", "bidder-b", 90); !errors.Is(err, impl.ErrBidTooLow) {
		t.Fatalf("lower bid error = %v, want ErrBidTooLow", err)
	}
}

func TestBidFreezesFunds(t *testing.T) {
	s := newSettler(4, 4)
	mustDeposit(t, s, "bidder-a", 1000)
	mustList(t, s, "a-1", 100)
	result := mustBid(t, s, "a-1", "bidder-a", 100)
	if result.Frozen != 100 || result.Released != 0 || result.Bids != 1 || result.Status != impl.StatusBidding {
		t.Fatalf("bid result = %+v, want frozen 100 first bid", result)
	}
	if got := s.BalanceOf("bidder-a"); got != 900 {
		t.Fatalf("balance = %d, want 900", got)
	}
	if got := s.FrozenOf("bidder-a"); got != 100 {
		t.Fatalf("frozen = %d, want 100", got)
	}
	auction, ok := s.AuctionOf("a-1")
	if !ok || auction.HighBidder != "bidder-a" || auction.HighAmount != 100 || auction.Status != impl.StatusBidding {
		t.Fatalf("auction = %+v, %v; want high bidder a at 100", auction, ok)
	}
}

func TestOutbidReleasesPreviousBidder(t *testing.T) {
	s := newSettler(4, 4)
	mustDeposit(t, s, "bidder-a", 1000)
	mustDeposit(t, s, "bidder-b", 1000)
	mustList(t, s, "a-1", 100)
	mustBid(t, s, "a-1", "bidder-a", 100)
	result := mustBid(t, s, "a-1", "bidder-b", 150)
	if result.PrevBidder != "bidder-a" || result.PrevReleased != 100 || result.Released != 100 {
		t.Fatalf("outbid result = %+v, want previous bidder a released 100", result)
	}
	if got := s.BalanceOf("bidder-a"); got != 1000 {
		t.Fatalf("bidder-a balance = %d, want restored 1000", got)
	}
	if got := s.FrozenOf("bidder-a"); got != 0 {
		t.Fatalf("bidder-a frozen = %d, want 0", got)
	}
	if got := s.BalanceOf("bidder-b"); got != 850 {
		t.Fatalf("bidder-b balance = %d, want 850", got)
	}
	if got := s.FrozenOf("bidder-b"); got != 150 {
		t.Fatalf("bidder-b frozen = %d, want 150", got)
	}
}

func TestOutbidChainKeepsOnlyLatestFrozen(t *testing.T) {
	s := newSettler(4, 8)
	for _, bidder := range []string{"bidder-a", "bidder-b", "bidder-c"} {
		mustDeposit(t, s, bidder, 1000)
	}
	mustList(t, s, "a-1", 100)
	mustBid(t, s, "a-1", "bidder-a", 100)
	mustBid(t, s, "a-1", "bidder-b", 150)
	result := mustBid(t, s, "a-1", "bidder-c", 200)
	if result.PrevBidder != "bidder-b" || result.Released != 150 || result.Frozen != 200 {
		t.Fatalf("third bid = %+v, want previous b released 150 and frozen 200", result)
	}
	if s.FrozenOf("bidder-a") != 0 || s.FrozenOf("bidder-b") != 0 {
		t.Fatalf("earlier bidders still frozen: a=%d b=%d", s.FrozenOf("bidder-a"), s.FrozenOf("bidder-b"))
	}
	if got := s.FrozenOf("bidder-c"); got != 200 {
		t.Fatalf("bidder-c frozen = %d, want 200", got)
	}
	if got := s.BalanceOf("bidder-c"); got != 800 {
		t.Fatalf("bidder-c balance = %d, want 800", got)
	}
}

func TestBidMustIncreaseAndLeaveStateUnchanged(t *testing.T) {
	s := newSettler(4, 8)
	mustDeposit(t, s, "bidder-a", 500)
	mustDeposit(t, s, "bidder-b", 500)
	mustList(t, s, "a-1", 100)
	mustBid(t, s, "a-1", "bidder-a", 100)
	if _, err := s.Bid("a-1", "bidder-a", 100); !errors.Is(err, impl.ErrBidTooLow) {
		t.Fatalf("same bid error = %v, want ErrBidTooLow", err)
	}
	if _, err := s.Bid("a-1", "bidder-b", 50); !errors.Is(err, impl.ErrBidTooLow) {
		t.Fatalf("lower bid error = %v, want ErrBidTooLow", err)
	}
	if s.FrozenOf("bidder-a") != 100 || s.FrozenOf("bidder-b") != 0 {
		t.Fatalf("frozen changed after rejected bids: a=%d b=%d", s.FrozenOf("bidder-a"), s.FrozenOf("bidder-b"))
	}
	auction, _ := s.AuctionOf("a-1")
	if auction.HighBidder != "bidder-a" || auction.HighAmount != 100 || auction.Bids != 1 {
		t.Fatalf("auction after rejected bids = %+v, want unchanged", auction)
	}
}

func TestBidLimit(t *testing.T) {
	s := newSettler(4, 2)
	for _, bidder := range []string{"bidder-a", "bidder-b", "bidder-c"} {
		mustDeposit(t, s, bidder, 1000)
	}
	mustList(t, s, "a-1", 100)
	mustBid(t, s, "a-1", "bidder-a", 100)
	mustBid(t, s, "a-1", "bidder-b", 150)
	if _, err := s.Bid("a-1", "bidder-c", 200); !errors.Is(err, impl.ErrBidLimit) {
		t.Fatalf("bid limit error = %v, want ErrBidLimit", err)
	}
	if got := s.BalanceOf("bidder-c"); got != 1000 {
		t.Fatalf("bidder-c balance = %d, want untouched 1000", got)
	}
	auction, _ := s.AuctionOf("a-1")
	if auction.HighBidder != "bidder-b" || auction.Bids != 2 {
		t.Fatalf("auction after limit = %+v, want high bidder b with 2 bids", auction)
	}
}

func TestHammerRules(t *testing.T) {
	s := newSettler(4, 8)
	mustList(t, s, "a-1", 100)
	if _, err := s.Hammer("a-1"); !errors.Is(err, impl.ErrNoBids) {
		t.Fatalf("hammer without bids error = %v, want ErrNoBids", err)
	}
	mustDeposit(t, s, "bidder-a", 1000)
	mustBid(t, s, "a-1", "bidder-a", 50)
	if _, err := s.Hammer("a-1"); !errors.Is(err, impl.ErrReserveNotMet) {
		t.Fatalf("below reserve error = %v, want ErrReserveNotMet", err)
	}
	auction, _ := s.AuctionOf("a-1")
	if auction.Status != impl.StatusBidding {
		t.Fatalf("status after reserve miss = %q, want bidding", auction.Status)
	}
	mustList(t, s, "a-2", 100)
	mustBid(t, s, "a-2", "bidder-a", 120)
	hammered := mustHammer(t, s, "a-2")
	if hammered.Status != impl.StatusHammered || hammered.HighBidder != "bidder-a" || hammered.HighAmount != 120 {
		t.Fatalf("hammered auction = %+v, want winner a at 120", hammered)
	}
	if again := mustHammer(t, s, "a-2"); again.Status != impl.StatusHammered {
		t.Fatalf("repeated hammer = %+v, want hammered", again)
	}
	if _, err := s.Hammer("missing"); !errors.Is(err, impl.ErrAuctionNotFound) {
		t.Fatalf("hammer unknown error = %v, want ErrAuctionNotFound", err)
	}
}

func TestSettleTransfersOwnershipAndCreditsSeller(t *testing.T) {
	s := newSettler(4, 8)
	mustDeposit(t, s, "bidder-a", 1000)
	mustList(t, s, "a-1", 100)
	mustBid(t, s, "a-1", "bidder-a", 150)
	mustHammer(t, s, "a-1")
	settlement := mustSettle(t, s, "a-1")
	if settlement.Winner != "bidder-a" || settlement.Seller != testSeller || settlement.Amount != 150 {
		t.Fatalf("settlement = %+v, want winner a amount 150", settlement)
	}
	if settlement.AlreadySettled {
		t.Fatalf("first settlement marked already settled")
	}
	if got := s.BalanceOf(testSeller); got != 150 {
		t.Fatalf("seller balance = %d, want 150", got)
	}
	if got := s.FrozenOf("bidder-a"); got != 0 {
		t.Fatalf("winner frozen = %d, want 0", got)
	}
	if got := s.BalanceOf("bidder-a"); got != 850 {
		t.Fatalf("winner balance = %d, want 850", got)
	}
	auction, _ := s.AuctionOf("a-1")
	if auction.Owner != "bidder-a" || auction.Status != impl.StatusSettled {
		t.Fatalf("auction after settle = %+v, want owner a settled", auction)
	}
}

func TestSettleIsIdempotent(t *testing.T) {
	s := newSettler(4, 8)
	mustDeposit(t, s, "bidder-a", 1000)
	mustList(t, s, "a-1", 100)
	mustBid(t, s, "a-1", "bidder-a", 150)
	mustHammer(t, s, "a-1")
	first := mustSettle(t, s, "a-1")
	second := mustSettle(t, s, "a-1")
	if !second.AlreadySettled || second.Seq != first.Seq || second.Amount != first.Amount {
		t.Fatalf("second settlement = %+v, want already settled with same seq", second)
	}
	if got := s.BalanceOf(testSeller); got != 150 {
		t.Fatalf("seller balance after repeated settle = %d, want 150", got)
	}
	auction, _ := s.AuctionOf("a-1")
	if auction.Owner != "bidder-a" {
		t.Fatalf("owner after repeated settle = %q, want bidder-a", auction.Owner)
	}
}

func TestVoidUnsoldRefundsFrozenAmount(t *testing.T) {
	s := newSettler(4, 8)
	mustDeposit(t, s, "bidder-a", 1000)
	mustDeposit(t, s, "bidder-b", 1000)
	mustList(t, s, "a-1", 100)
	mustBid(t, s, "a-1", "bidder-a", 100)
	mustBid(t, s, "a-1", "bidder-b", 150)
	if got := s.FrozenOf("bidder-b"); got != 150 {
		t.Fatalf("frozen before void = %d, want 150", got)
	}
	refund, err := s.VoidUnsold("a-1")
	if err != nil {
		t.Fatalf("VoidUnsold failed: %v", err)
	}
	if refund.Refunded != 150 || refund.Bidder != "bidder-b" || refund.Status != impl.StatusUnsold {
		t.Fatalf("refund = %+v, want 150 back to bidder-b", refund)
	}
	if got := s.BalanceOf("bidder-b"); got != 1000 {
		t.Fatalf("bidder-b balance = %d, want restored 1000", got)
	}
	if got := s.FrozenOf("bidder-b"); got != 0 {
		t.Fatalf("bidder-b frozen = %d, want 0", got)
	}
	auction, _ := s.AuctionOf("a-1")
	if auction.Status != impl.StatusUnsold {
		t.Fatalf("auction status = %q, want unsold", auction.Status)
	}
}

func TestHammeredAuctionCannotBeVoided(t *testing.T) {
	s := newSettler(4, 8)
	mustDeposit(t, s, "bidder-a", 1000)
	mustList(t, s, "a-1", 100)
	mustBid(t, s, "a-1", "bidder-a", 150)
	mustHammer(t, s, "a-1")
	if _, err := s.VoidUnsold("a-1"); !errors.Is(err, impl.ErrAuctionState) {
		t.Fatalf("void hammered error = %v, want ErrAuctionState", err)
	}
	mustSettle(t, s, "a-1")
	if _, err := s.VoidUnsold("a-1"); !errors.Is(err, impl.ErrAuctionState) {
		t.Fatalf("void settled error = %v, want ErrAuctionState", err)
	}
	if _, err := s.Bid("a-1", "bidder-a", 300); !errors.Is(err, impl.ErrAuctionClosed) {
		t.Fatalf("bid on settled error = %v, want ErrAuctionClosed", err)
	}
}

func TestSnapshotRestorePreservesEscrow(t *testing.T) {
	s := newSettler(4, 8)
	mustDeposit(t, s, "bidder-a", 1000)
	mustList(t, s, "a-1", 100)
	mustBid(t, s, "a-1", "bidder-a", 100)
	mustHammer(t, s, "a-1")
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSettler(0, 0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	auction, ok := restored.AuctionOf("a-1")
	if !ok || auction.Status != impl.StatusHammered || auction.HighBidder != "bidder-a" {
		t.Fatalf("restored auction = %+v, %v; want hammered high bidder a", auction, ok)
	}
	if got := restored.BalanceOf("bidder-a"); got != 900 {
		t.Fatalf("restored balance = %d, want 900", got)
	}
	if got := restored.FrozenOf("bidder-a"); got != 100 {
		t.Fatalf("restored frozen = %d, want 100", got)
	}
	if _, ok := restored.SettlementOf("a-1"); ok {
		t.Fatalf("restored settlement exists before settle")
	}
	mustSettle(t, restored, "a-1")
	if got := restored.BalanceOf(testSeller); got != 100 {
		t.Fatalf("seller balance after restored settle = %d, want 100", got)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	auction, _ = restored.AuctionOf("a-1")
	if auction.Status != impl.StatusSettled {
		t.Fatalf("state after bad restore = %q, want settled", auction.Status)
	}
}

func TestConcurrentSettleSingleCredit(t *testing.T) {
	s := newSettler(4, 8)
	mustDeposit(t, s, "bidder-a", 1000)
	mustList(t, s, "a-1", 100)
	mustBid(t, s, "a-1", "bidder-a", 200)
	mustHammer(t, s, "a-1")
	const workers = 24
	var wg sync.WaitGroup
	results := make(chan impl.Settlement, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			settlement, err := s.Settle("a-1")
			results <- settlement
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Settle failed: %v", err)
		}
	}
	fresh := 0
	var seq uint64
	for settlement := range results {
		if !settlement.AlreadySettled {
			fresh++
			seq = settlement.Seq
		} else if settlement.Seq != seq && seq != 0 {
			t.Fatalf("settlement seq = %d, want %d", settlement.Seq, seq)
		}
	}
	if fresh != 1 {
		t.Fatalf("first settlements = %d, want exactly 1", fresh)
	}
	if got := s.BalanceOf(testSeller); got != 200 {
		t.Fatalf("seller balance = %d, want credited once with 200", got)
	}
	if got := s.FrozenOf("bidder-a"); got != 0 {
		t.Fatalf("winner frozen = %d, want 0", got)
	}
}
