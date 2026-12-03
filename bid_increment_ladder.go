package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

const maxInt64 = int64(^uint64(0) >> 1)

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

type lotData struct {
	state            LotState
	durationTicks    int64
	ladder           []LadderRung
	bids             []BidRecord
	bidStarted       bool
	hasAccepted      bool
	lastAcceptedTick int64
}

// BidIncrementLadder owns lots, increment ladders, bids and the auction tick.
type BidIncrementLadder struct {
	cfg  LadderConfig
	mu   sync.Mutex
	tick int64
	lots map[string]*lotData
}

// NewBidIncrementLadder builds an empty module with the given limits.
func NewBidIncrementLadder(cfg LadderConfig) *BidIncrementLadder {
	return &BidIncrementLadder{
		cfg:  cfg,
		lots: make(map[string]*lotData),
	}
}

// Config returns the limits the module was built with.
func (l *BidIncrementLadder) Config() LadderConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// AdvanceTick moves the auction tick forward and returns the new value.
func (l *BidIncrementLadder) AdvanceTick(ticks int64) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ticks <= 0 {
		return l.tick
	}
	if ticks > maxInt64-l.tick {
		l.tick = maxInt64
	} else {
		l.tick += ticks
	}
	return l.tick
}

// OpenLot registers one lot with its starting price and duration in ticks.
func (l *BidIncrementLadder) OpenLot(lotID string, startPrice, durationTicks int64) (LotState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	lotID = strings.TrimSpace(lotID)
	if lotID == "" {
		return LotState{}, ErrInvalidLot
	}
	if _, ok := l.lots[lotID]; ok {
		return LotState{}, ErrLotExists
	}
	if startPrice <= 0 {
		return LotState{}, ErrInvalidPrice
	}
	if durationTicks <= 0 || durationTicks > l.cfg.MaxDuration {
		return LotState{}, ErrInvalidLot
	}
	if len(l.lots) >= l.cfg.MaxLots {
		return LotState{}, ErrLotLimit
	}
	closeTick, ok := addInt64(l.tick, durationTicks)
	if !ok {
		return LotState{}, ErrInvalidLot
	}

	lot := &lotData{
		state: LotState{
			LotID:        lotID,
			State:        LotOpen,
			StartPrice:   startPrice,
			CurrentPrice: startPrice,
			OpenTick:     l.tick,
			CloseTick:    closeTick,
		},
		durationTicks: durationTicks,
	}
	l.lots[lotID] = lot
	return lot.state, nil
}

// SetLadder replaces the increment ladder of one lot before its first bid.
func (l *BidIncrementLadder) SetLadder(lotID string, rungList []LadderRung) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	lot, ok := l.lots[lotID]
	if !ok {
		return ErrLotNotFound
	}
	if lot.bidStarted || lot.state.State != LotOpen {
		return ErrLotState
	}
	if err := validateLadder(rungList, l.cfg.MaxLadderSteps); err != nil {
		return err
	}
	lot.ladder = append([]LadderRung(nil), rungList...)
	return nil
}

// MinIncrement returns the increment required at the lot's current price.
func (l *BidIncrementLadder) MinIncrement(lotID string) (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	lot, ok := l.lots[lotID]
	if !ok {
		return 0, ErrLotNotFound
	}
	return incrementAt(lot.ladder, lot.state.CurrentPrice), nil
}

// PlaceBid validates one bid against the ladder and records it.
func (l *BidIncrementLadder) PlaceBid(lotID, bidderID string, amount int64) (BidRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	lot, ok := l.lots[lotID]
	if !ok {
		return BidRecord{}, ErrLotNotFound
	}
	bidderID = strings.TrimSpace(bidderID)
	if bidderID == "" {
		return BidRecord{}, ErrInvalidBidder
	}
	if amount <= 0 {
		return BidRecord{}, ErrInvalidPrice
	}

	// The first valid bid attempt locks the ladder, even when it is rejected.
	lot.bidStarted = true
	record := BidRecord{
		LotID:    lotID,
		Seq:      len(lot.bids) + 1,
		BidderID: bidderID,
		Amount:   amount,
		Tick:     l.tick,
	}

	if lot.state.State == LotClosed {
		record.RejectCode = RejectLotClosed
		lot.bids = append(lot.bids, record)
		return record, nil
	}

	required, ok := addInt64(lot.state.CurrentPrice, incrementAt(lot.ladder, lot.state.CurrentPrice))
	if !ok || amount < required {
		record.RejectCode = RejectBelowIncrement
		lot.bids = append(lot.bids, record)
		return record, nil
	}
	if lot.state.AcceptedBids >= l.cfg.MaxBidsPerLot {
		record.RejectCode = RejectBidBudget
		lot.bids = append(lot.bids, record)
		return record, nil
	}

	record.Accepted = true
	lot.state.CurrentPrice = amount
	lot.state.LeaderID = bidderID
	lot.state.AcceptedBids++
	lot.hasAccepted = true
	lot.lastAcceptedTick = l.tick
	lot.bids = append(lot.bids, record)
	return record, nil
}

// ExtendOnce extends the settlement tick once when the last accepted bid was
// placed inside the late window.
func (l *BidIncrementLadder) ExtendOnce(lotID string) (LotState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	lot, ok := l.lots[lotID]
	if !ok {
		return LotState{}, ErrLotNotFound
	}
	if lot.state.State != LotOpen || lot.state.ExtensionUsed || !lot.hasAccepted {
		return LotState{}, ErrLotState
	}
	if l.cfg.LateWindow <= 0 || l.cfg.Extension <= 0 {
		return LotState{}, ErrLotState
	}
	if !inLateWindow(lot.lastAcceptedTick, lot.state.CloseTick, l.cfg.LateWindow) {
		return LotState{}, ErrLotState
	}
	closeTick, ok := addInt64(lot.state.CloseTick, l.cfg.Extension)
	if !ok {
		return LotState{}, ErrLotState
	}

	lot.state.CloseTick = closeTick
	lot.state.ExtensionUsed = true
	lot.state.State = LotExtended
	return lot.state, nil
}

// CloseLot closes one lot once the auction tick has reached its settlement tick.
func (l *BidIncrementLadder) CloseLot(lotID string) (LotState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	lot, ok := l.lots[lotID]
	if !ok {
		return LotState{}, ErrLotNotFound
	}
	if lot.state.State == LotClosed {
		return lot.state, nil
	}
	if l.tick < lot.state.CloseTick {
		return LotState{}, ErrLotState
	}
	lot.state.State = LotClosed
	return lot.state, nil
}

// LotStateOf returns the current lot state.
func (l *BidIncrementLadder) LotStateOf(lotID string) (LotState, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	lot, ok := l.lots[lotID]
	if !ok {
		return LotState{}, false
	}
	return lot.state, true
}

// BidLog returns the bid records of one lot in sequence order.
func (l *BidIncrementLadder) BidLog(lotID string) []BidRecord {
	l.mu.Lock()
	defer l.mu.Unlock()

	lot, ok := l.lots[lotID]
	if !ok {
		return []BidRecord{}
	}
	log := make([]BidRecord, len(lot.bids))
	copy(log, lot.bids)
	return log
}

type snapshotPayload struct {
	Version  int           `json:"version"`
	Tick     int64         `json:"tick"`
	Lots     []snapshotLot `json:"lots"`
	Checksum string        `json:"checksum"`
}

type snapshotLot struct {
	State         LotState     `json:"state"`
	DurationTicks int64        `json:"duration_ticks"`
	Ladder        []LadderRung `json:"ladder"`
	Bids          []BidRecord  `json:"bids"`
}

const snapshotVersion = 1

// Snapshot exports the tick, lots, ladders and bid logs.
func (l *BidIncrementLadder) Snapshot() ([]byte, error) {
	l.mu.Lock()

	ids := make([]string, 0, len(l.lots))
	for lotID := range l.lots {
		ids = append(ids, lotID)
	}
	sort.Strings(ids)

	payload := snapshotPayload{
		Version: snapshotVersion,
		Tick:    l.tick,
		Lots:    make([]snapshotLot, 0, len(ids)),
	}
	for _, lotID := range ids {
		lot := l.lots[lotID]
		payload.Lots = append(payload.Lots, snapshotLot{
			State:         lot.state,
			DurationTicks: lot.durationTicks,
			Ladder:        append([]LadderRung(nil), lot.ladder...),
			Bids:          append([]BidRecord(nil), lot.bids...),
		})
	}
	payload.Checksum = ""
	data, err := json.Marshal(payload)
	l.mu.Unlock()
	if err != nil {
		return nil, err
	}
	payload.Checksum = snapshotChecksum(payload)
	data, err = json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot as a whole.
func (l *BidIncrementLadder) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Checksum == "" {
		return ErrBadSnapshot
	}
	checksum := payload.Checksum
	payload.Checksum = ""
	expected := snapshotChecksum(payload)
	if subtle.ConstantTimeCompare([]byte(checksum), []byte(expected)) != 1 {
		return ErrBadSnapshot
	}
	payload.Checksum = checksum
	lots, err := l.validateSnapshot(payload)
	if err != nil {
		return ErrBadSnapshot
	}

	l.mu.Lock()
	l.tick = payload.Tick
	l.lots = lots
	l.mu.Unlock()
	return nil
}

func validateLadder(rungList []LadderRung, maxSteps int) error {
	if len(rungList) == 0 || len(rungList) > maxSteps {
		return ErrInvalidLadder
	}
	if rungList[0].FromPrice != 0 {
		return ErrInvalidLadder
	}
	for i, rung := range rungList {
		if rung.Increment <= 0 {
			return ErrInvalidLadder
		}
		if i > 0 && rung.FromPrice <= rungList[i-1].FromPrice {
			return ErrInvalidLadder
		}
	}
	return nil
}

func incrementAt(rungList []LadderRung, price int64) int64 {
	var increment int64
	for _, rung := range rungList {
		if rung.FromPrice <= price {
			increment = rung.Increment
			continue
		}
		break
	}
	return increment
}

func addInt64(a, b int64) (int64, bool) {
	if b > 0 && a > maxInt64-b {
		return 0, false
	}
	if b < 0 && a < -maxInt64-1-b {
		return 0, false
	}
	return a + b, true
}

func inLateWindow(tick, closeTick, window int64) bool {
	if window <= 0 {
		return false
	}
	return tick >= closeTick-window && tick < closeTick
}

func snapshotChecksum(payload snapshotPayload) string {
	payload.Checksum = ""
	data, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum)
}

func (l *BidIncrementLadder) validateSnapshot(payload snapshotPayload) (map[string]*lotData, error) {
	if payload.Version != snapshotVersion || payload.Tick < 0 {
		return nil, ErrBadSnapshot
	}
	if len(payload.Lots) > l.cfg.MaxLots {
		return nil, ErrBadSnapshot
	}

	lots := make(map[string]*lotData, len(payload.Lots))
	for _, snapshot := range payload.Lots {
		state := snapshot.State
		lotID := strings.TrimSpace(state.LotID)
		if lotID == "" || lotID != state.LotID {
			return nil, ErrBadSnapshot
		}
		if _, exists := lots[lotID]; exists {
			return nil, ErrBadSnapshot
		}
		if state.State != LotOpen && state.State != LotExtended && state.State != LotClosed {
			return nil, ErrBadSnapshot
		}
		if state.StartPrice <= 0 || state.CurrentPrice < state.StartPrice || state.OpenTick < 0 || state.OpenTick > payload.Tick {
			return nil, ErrBadSnapshot
		}
		if snapshot.DurationTicks <= 0 || snapshot.DurationTicks > l.cfg.MaxDuration {
			return nil, ErrBadSnapshot
		}
		baseClose, ok := addInt64(state.OpenTick, snapshot.DurationTicks)
		if !ok {
			return nil, ErrBadSnapshot
		}
		extendedClose, extendedOK := addInt64(baseClose, l.cfg.Extension)
		if !extendedOK {
			return nil, ErrBadSnapshot
		}

		switch state.State {
		case LotOpen:
			if state.ExtensionUsed || state.CloseTick != baseClose {
				return nil, ErrBadSnapshot
			}
		case LotExtended:
			if !state.ExtensionUsed || l.cfg.Extension <= 0 || state.CloseTick != extendedClose {
				return nil, ErrBadSnapshot
			}
		case LotClosed:
			if payload.Tick < state.CloseTick {
				return nil, ErrBadSnapshot
			}
			if state.ExtensionUsed {
				if l.cfg.Extension <= 0 || state.CloseTick != extendedClose {
					return nil, ErrBadSnapshot
				}
			} else if state.CloseTick != baseClose {
				return nil, ErrBadSnapshot
			}
		}

		if len(snapshot.Ladder) > 0 {
			if err := validateLadder(snapshot.Ladder, l.cfg.MaxLadderSteps); err != nil {
				return nil, ErrBadSnapshot
			}
		}

		price, leader, acceptedCount, hasAccepted, lastAcceptedTick, closedSeen, lateAccepted := validateBids(
			snapshot,
			baseClose,
			payload.Tick,
			l.cfg.MaxBidsPerLot,
			l.cfg.LateWindow,
		)
		if price != state.CurrentPrice || leader != state.LeaderID || acceptedCount != state.AcceptedBids {
			return nil, ErrBadSnapshot
		}
		if state.State != LotClosed && closedSeen {
			return nil, ErrBadSnapshot
		}
		if state.ExtensionUsed && !lateAccepted {
			return nil, ErrBadSnapshot
		}
		if state.State == LotExtended && !hasAccepted {
			return nil, ErrBadSnapshot
		}

		lot := &lotData{
			state:            state,
			durationTicks:    snapshot.DurationTicks,
			ladder:           append([]LadderRung(nil), snapshot.Ladder...),
			bids:             append([]BidRecord(nil), snapshot.Bids...),
			bidStarted:       len(snapshot.Bids) > 0,
			hasAccepted:      hasAccepted,
			lastAcceptedTick: lastAcceptedTick,
		}
		lots[lotID] = lot
	}
	return lots, nil
}

func validateBids(snapshot snapshotLot, baseClose, auctionTick int64, maxBids int, lateWindow int64) (int64, string, int, bool, int64, bool, bool) {
	price := snapshot.State.StartPrice
	leader := ""
	accepted := 0
	closedSeen := false
	hasAccepted := false
	lastAcceptedTick := int64(-1)
	lateAccepted := false
	previousTick := int64(-1)

	for i, bid := range snapshot.Bids {
		if bid.LotID != snapshot.State.LotID || bid.Seq != i+1 || bid.BidderID == "" || strings.TrimSpace(bid.BidderID) != bid.BidderID {
			return 0, "", 0, false, 0, false, false
		}
		if bid.Amount <= 0 || bid.Tick < snapshot.State.OpenTick || bid.Tick > auctionTick || bid.Tick < previousTick {
			return 0, "", 0, false, 0, false, false
		}
		previousTick = bid.Tick

		if bid.Accepted {
			if bid.RejectCode != "" || closedSeen || accepted >= maxBids {
				return 0, "", 0, false, 0, false, false
			}
			required, ok := addInt64(price, incrementAt(snapshot.Ladder, price))
			if !ok || bid.Amount < required {
				return 0, "", 0, false, 0, false, false
			}
			price = bid.Amount
			leader = bid.BidderID
			accepted++
			hasAccepted = true
			lastAcceptedTick = bid.Tick
			if inLateWindow(bid.Tick, baseClose, lateWindow) {
				lateAccepted = true
			}
			continue
		}

		switch bid.RejectCode {
		case RejectBelowIncrement:
			if closedSeen {
				return 0, "", 0, false, 0, false, false
			}
			required, ok := addInt64(price, incrementAt(snapshot.Ladder, price))
			if ok && bid.Amount >= required {
				return 0, "", 0, false, 0, false, false
			}
		case RejectBidBudget:
			if closedSeen || accepted < maxBids {
				return 0, "", 0, false, 0, false, false
			}
		case RejectLotClosed:
			if snapshot.State.State != LotClosed || bid.Tick < snapshot.State.CloseTick {
				return 0, "", 0, false, 0, false, false
			}
			closedSeen = true
		default:
			return 0, "", 0, false, 0, false, false
		}
	}
	return price, leader, accepted, hasAccepted, lastAcceptedTick, closedSeen, lateAccepted
}
