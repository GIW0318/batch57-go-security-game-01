package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidLot    = errors.New("invalid lot")
	ErrLotExists     = errors.New("lot already exists")
	ErrLotNotFound   = errors.New("lot not found")
	ErrLotLimit      = errors.New("lot limit reached")
	ErrInvalidPrice  = errors.New("invalid price")
	ErrInvalidLadder = errors.New("invalid increment ladder")
	ErrLotState      = errors.New("lot state conflict")
	ErrInvalidBidder = errors.New("invalid bidder")
	ErrBadSnapshot   = errors.New("malformed auction snapshot")
)

// Lot states.
const (
	LotOpen     = "open"
	LotExtended = "extended"
	LotClosed   = "closed"
)

// Bid reject reason codes.
const (
	RejectBelowIncrement = "below_increment"
	RejectLotClosed      = "lot_closed"
	RejectBidBudget      = "bid_budget"
)

// LadderConfig fixes the limits of the auction module.
type LadderConfig struct {
	MaxLots        int
	MaxBidsPerLot  int
	MaxLadderSteps int
	LateWindow     int64
	Extension      int64
	MaxDuration    int64
}

// LadderRung is one increment step that starts at FromPrice.
type LadderRung struct {
	FromPrice int64
	Increment int64
}

// LotState is the settlement-facing view of one lot.
type LotState struct {
	LotID         string
	State         string
	StartPrice    int64
	CurrentPrice  int64
	LeaderID      string
	OpenTick      int64
	CloseTick     int64
	ExtensionUsed bool
	AcceptedBids  int
}

// BidRecord is one bid attempt in a lot's bid log.
type BidRecord struct {
	LotID      string
	Seq        int
	BidderID   string
	Amount     int64
	Tick       int64
	Accepted   bool
	RejectCode string
}

// BidIncrementLadder owns lots, increment ladders, bids and the auction tick.
type BidIncrementLadder struct {
	cfg LadderConfig
	mu  sync.Mutex
}

// NewBidIncrementLadder builds an empty module with the given limits.
func NewBidIncrementLadder(cfg LadderConfig) *BidIncrementLadder {
	return &BidIncrementLadder{cfg: cfg}
}

// Config returns the limits the module was built with.
func (l *BidIncrementLadder) Config() LadderConfig {
	return LadderConfig{}
}

// AdvanceTick moves the auction tick forward and returns the new value.
func (l *BidIncrementLadder) AdvanceTick(ticks int64) int64 {
	return 0
}

// OpenLot registers one lot with its starting price and duration in ticks.
func (l *BidIncrementLadder) OpenLot(lotID string, startPrice, durationTicks int64) (LotState, error) {
	return LotState{}, errNotImplemented
}

// SetLadder replaces the increment ladder of one lot before its first bid.
func (l *BidIncrementLadder) SetLadder(lotID string, rungList []LadderRung) error {
	return errNotImplemented
}

// MinIncrement returns the increment required at the lot's current price.
func (l *BidIncrementLadder) MinIncrement(lotID string) (int64, error) {
	return 0, errNotImplemented
}

// PlaceBid validates one bid against the ladder and records it.
func (l *BidIncrementLadder) PlaceBid(lotID, bidderID string, amount int64) (BidRecord, error) {
	return BidRecord{}, errNotImplemented
}

// ExtendOnce extends the settlement tick once when the last accepted bid was
// placed inside the late window.
func (l *BidIncrementLadder) ExtendOnce(lotID string) (LotState, error) {
	return LotState{}, errNotImplemented
}

// CloseLot closes one lot once the auction tick has reached its settlement tick.
func (l *BidIncrementLadder) CloseLot(lotID string) (LotState, error) {
	return LotState{}, errNotImplemented
}

// LotStateOf returns the current lot state.
func (l *BidIncrementLadder) LotStateOf(lotID string) (LotState, bool) {
	return LotState{}, false
}

// BidLog returns the bid records of one lot in sequence order.
func (l *BidIncrementLadder) BidLog(lotID string) []BidRecord {
	return nil
}

// Snapshot exports the tick, lots, ladders and bid logs.
func (l *BidIncrementLadder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot as a whole.
func (l *BidIncrementLadder) Restore(data []byte) error {
	return errNotImplemented
}
