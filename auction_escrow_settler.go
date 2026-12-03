package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidAuction    = errors.New("invalid auction")
	ErrAuctionExists     = errors.New("auction already exists")
	ErrAuctionNotFound   = errors.New("auction not found")
	ErrAuctionLimit      = errors.New("auction limit reached")
	ErrAuctionState      = errors.New("auction state conflict")
	ErrAuctionClosed     = errors.New("auction closed")
	ErrInvalidBid        = errors.New("invalid bidder")
	ErrInvalidAmount     = errors.New("invalid amount")
	ErrBidTooLow         = errors.New("bid amount too low")
	ErrSelfBid           = errors.New("seller cannot bid")
	ErrInsufficientFunds = errors.New("insufficient funds")
	ErrBidLimit          = errors.New("bid limit reached")
	ErrNoBids            = errors.New("auction has no bids")
	ErrReserveNotMet     = errors.New("reserve not met")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// Auction states.
const (
	StatusListed   = "listed"
	StatusBidding  = "bidding"
	StatusHammered = "hammered"
	StatusSettled  = "settled"
	StatusUnsold   = "unsold"
)

const (
	snapshotVersion = 1
	maxInt64        = int64(^uint64(0) >> 1)
)

// EscrowConfig carries the auction and bid upper bounds.
type EscrowConfig struct {
	MaxAuctions       int
	MaxBidsPerAuction int
}

// Auction is the public view of one escrowed auction.
type Auction struct {
	ID         string
	SellerID   string
	ItemID     string
	Reserve    int64
	Status     string
	Owner      string
	HighBidder string
	HighAmount int64
	Bids       int
	Tick       uint64
}

// BidResult reports one accepted bid and the funds moved with it.
type BidResult struct {
	AuctionID    string
	BidderID     string
	Amount       int64
	Frozen       int64
	Released     int64
	PrevBidder   string
	PrevReleased int64
	Bids         int
	Status       string
	Tick         uint64
}

// Settlement is the result of one settled auction.
type Settlement struct {
	AuctionID      string
	Winner         string
	Seller         string
	ItemID         string
	Amount         int64
	Seq            uint64
	Tick           uint64
	AlreadySettled bool
}

// RefundResult reports the refund of one unsold auction.
type RefundResult struct {
	AuctionID     string
	Bidder        string
	Refunded      int64
	Status        string
	Tick          uint64
	AlreadyVoided bool
}

type accountState struct {
	available int64
	frozen    int64
}

type auctionRecord struct {
	Auction
	escrow map[string]int64
}

// AuctionEscrowSettler freezes bidder funds, hammers and settles auctions.
type AuctionEscrowSettler struct {
	cfg EscrowConfig
	mu  sync.Mutex

	tick        uint64
	nextSeq     uint64
	accounts    map[string]*accountState
	auctions    map[string]*auctionRecord
	settlements map[string]Settlement
}

// NewAuctionEscrowSettler builds an empty settler.
func NewAuctionEscrowSettler(cfg EscrowConfig) *AuctionEscrowSettler {
	return &AuctionEscrowSettler{
		cfg:         cfg,
		accounts:    make(map[string]*accountState),
		auctions:    make(map[string]*auctionRecord),
		settlements: make(map[string]Settlement),
	}
}

// Config returns the limits the settler was built with.
func (s *AuctionEscrowSettler) Config() EscrowConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// AdvanceTick moves the deterministic auction tick forward.
func (s *AuctionEscrowSettler) AdvanceTick() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tick < ^uint64(0) {
		s.tick++
	}
	return s.tick
}

// Deposit credits available funds to one bidder.
func (s *AuctionEscrowSettler) Deposit(bidderID string, amount int64) error {
	if blank(bidderID) {
		return ErrInvalidBid
	}
	if amount <= 0 {
		return ErrInvalidAmount
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	account := s.accounts[bidderID]
	var available int64
	if account != nil {
		available = account.available
	}
	if available > maxInt64-amount {
		return ErrInvalidAmount
	}
	if account == nil {
		account = &accountState{}
		s.accounts[bidderID] = account
	}
	account.available += amount
	return nil
}

// BalanceOf returns the available funds of one bidder.
func (s *AuctionEscrowSettler) BalanceOf(bidderID string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if account := s.accounts[bidderID]; account != nil {
		return account.available
	}
	return 0
}

// FrozenOf returns the frozen funds of one bidder.
func (s *AuctionEscrowSettler) FrozenOf(bidderID string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if account := s.accounts[bidderID]; account != nil {
		return account.frozen
	}
	return 0
}

// List opens one auction in the listed state.
func (s *AuctionEscrowSettler) List(auctionID, sellerID, itemID string, reserve int64) (Auction, error) {
	if blank(auctionID) || blank(sellerID) || blank(itemID) {
		return Auction{}, ErrInvalidAuction
	}
	if reserve < 0 {
		return Auction{}, ErrInvalidAmount
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.auctions[auctionID]; exists {
		return Auction{}, ErrAuctionExists
	}
	if s.cfg.MaxAuctions > 0 && len(s.auctions) >= s.cfg.MaxAuctions {
		return Auction{}, ErrAuctionLimit
	}

	rec := &auctionRecord{
		Auction: Auction{
			ID:       auctionID,
			SellerID: sellerID,
			ItemID:   itemID,
			Reserve:  reserve,
			Status:   StatusListed,
			Owner:    sellerID,
			Bids:     0,
			Tick:     s.tick,
		},
		escrow: make(map[string]int64),
	}
	s.auctions[auctionID] = rec
	return rec.Auction, nil
}

// Bid places a higher bid, freezing the delta and releasing the previous holder.
func (s *AuctionEscrowSettler) Bid(auctionID, bidderID string, amount int64) (BidResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.auctions[auctionID]
	if !ok {
		return BidResult{}, ErrAuctionNotFound
	}
	if rec.Status != StatusListed && rec.Status != StatusBidding {
		return BidResult{}, ErrAuctionClosed
	}
	if blank(bidderID) {
		return BidResult{}, ErrInvalidBid
	}
	if amount <= 0 {
		return BidResult{}, ErrInvalidAmount
	}
	if bidderID == rec.SellerID {
		return BidResult{}, ErrSelfBid
	}
	if amount <= rec.HighAmount {
		return BidResult{}, ErrBidTooLow
	}
	if s.cfg.MaxBidsPerAuction > 0 && rec.Bids >= s.cfg.MaxBidsPerAuction {
		return BidResult{}, ErrBidLimit
	}

	previousBidder := rec.HighBidder
	previousFrozen := int64(0)
	if previousBidder != "" {
		previousFrozen = rec.escrow[previousBidder]
	}

	freeze := amount
	release := int64(0)
	if bidderID == previousBidder {
		freeze = amount - previousFrozen
	} else {
		release = previousFrozen
	}
	if freeze < 0 {
		return BidResult{}, ErrAuctionState
	}

	account := s.accounts[bidderID]
	var available int64
	var frozen int64
	if account != nil {
		available = account.available
		frozen = account.frozen
	}
	if available < freeze {
		return BidResult{}, ErrInsufficientFunds
	}
	if frozen > maxInt64-freeze {
		return BidResult{}, ErrInvalidAmount
	}

	if previousBidder != "" && bidderID != previousBidder {
		previousAccount := s.accounts[previousBidder]
		if previousAccount == nil || previousAccount.frozen < release {
			return BidResult{}, ErrAuctionState
		}
		previousAccount.frozen -= release
		previousAccount.available += release
		delete(rec.escrow, previousBidder)
	}

	if account == nil {
		account = &accountState{}
		s.accounts[bidderID] = account
	}
	account.available -= freeze
	account.frozen += freeze
	rec.escrow[bidderID] += freeze

	rec.HighBidder = bidderID
	rec.HighAmount = amount
	rec.Bids++
	rec.Status = StatusBidding
	rec.Tick = s.tick

	return BidResult{
		AuctionID:    rec.ID,
		BidderID:     bidderID,
		Amount:       amount,
		Frozen:       freeze,
		Released:     release,
		PrevBidder:   previousBidder,
		PrevReleased: release,
		Bids:         rec.Bids,
		Status:       rec.Status,
		Tick:         rec.Tick,
	}, nil
}

// Hammer ends bidding when the highest bid reaches the reserve.
func (s *AuctionEscrowSettler) Hammer(auctionID string) (Auction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.auctions[auctionID]
	if !ok {
		return Auction{}, ErrAuctionNotFound
	}
	if rec.Status == StatusHammered {
		return rec.Auction, nil
	}
	if rec.Status != StatusBidding {
		if rec.Status == StatusListed && rec.Bids == 0 {
			return Auction{}, ErrNoBids
		}
		return Auction{}, ErrAuctionState
	}
	if rec.Bids == 0 || rec.HighBidder == "" {
		return Auction{}, ErrNoBids
	}
	if rec.HighAmount < rec.Reserve {
		return Auction{}, ErrReserveNotMet
	}

	rec.Status = StatusHammered
	rec.Tick = s.tick
	return rec.Auction, nil
}

// Settle transfers ownership and the hammer amount to the seller exactly once.
func (s *AuctionEscrowSettler) Settle(auctionID string) (Settlement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.auctions[auctionID]
	if !ok {
		return Settlement{}, ErrAuctionNotFound
	}
	if rec.Status == StatusSettled {
		settlement, exists := s.settlements[auctionID]
		if !exists {
			return Settlement{}, ErrAuctionState
		}
		settlement.AlreadySettled = true
		return settlement, nil
	}
	if rec.Status != StatusHammered {
		return Settlement{}, ErrAuctionState
	}

	winner := rec.HighBidder
	amount := rec.HighAmount
	if winner == "" || amount <= 0 {
		return Settlement{}, ErrAuctionState
	}
	winnerFrozen := rec.escrow[winner]
	if winnerFrozen != amount {
		return Settlement{}, ErrAuctionState
	}

	winnerAccount := s.accounts[winner]
	if winnerAccount == nil || winnerAccount.frozen < winnerFrozen {
		return Settlement{}, ErrAuctionState
	}
	sellerAccount := s.accounts[rec.SellerID]
	var sellerAvailable int64
	if sellerAccount != nil {
		sellerAvailable = sellerAccount.available
	}
	if sellerAvailable > maxInt64-amount {
		return Settlement{}, ErrInvalidAmount
	}
	if s.nextSeq == ^uint64(0) {
		return Settlement{}, ErrAuctionState
	}

	winnerAccount.frozen -= winnerFrozen
	delete(rec.escrow, winner)
	if sellerAccount == nil {
		sellerAccount = &accountState{}
		s.accounts[rec.SellerID] = sellerAccount
	}
	sellerAccount.available += amount

	rec.Status = StatusSettled
	rec.Owner = winner
	rec.Tick = s.tick

	s.nextSeq++
	settlement := Settlement{
		AuctionID:      auctionID,
		Winner:         winner,
		Seller:         rec.SellerID,
		ItemID:         rec.ItemID,
		Amount:         amount,
		Seq:            s.nextSeq,
		Tick:           s.tick,
		AlreadySettled: true,
	}
	s.settlements[auctionID] = settlement

	result := settlement
	result.AlreadySettled = false
	return result, nil
}

// VoidUnsold ends an auction without a sale and refunds every frozen amount.
func (s *AuctionEscrowSettler) VoidUnsold(auctionID string) (RefundResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.auctions[auctionID]
	if !ok {
		return RefundResult{}, ErrAuctionNotFound
	}
	if rec.Status != StatusListed && rec.Status != StatusBidding {
		return RefundResult{}, ErrAuctionState
	}

	bidders := make([]string, 0, len(rec.escrow))
	for bidder, frozen := range rec.escrow {
		if frozen < 0 {
			return RefundResult{}, ErrAuctionState
		}
		if frozen > 0 {
			account := s.accounts[bidder]
			if account == nil || account.frozen < frozen || account.available > maxInt64-frozen {
				return RefundResult{}, ErrAuctionState
			}
			bidders = append(bidders, bidder)
		}
	}
	sort.Strings(bidders)

	refunded := int64(0)
	for _, bidder := range bidders {
		frozen := rec.escrow[bidder]
		if refunded > maxInt64-frozen {
			return RefundResult{}, ErrAuctionState
		}
		refunded += frozen
	}

	for _, bidder := range bidders {
		frozen := rec.escrow[bidder]
		account := s.accounts[bidder]
		account.frozen -= frozen
		account.available += frozen
		delete(rec.escrow, bidder)
	}

	refundBidder := rec.HighBidder
	if len(bidders) > 0 && refundBidder == "" {
		refundBidder = bidders[0]
	}
	rec.Status = StatusUnsold
	rec.Tick = s.tick

	return RefundResult{
		AuctionID:     auctionID,
		Bidder:        refundBidder,
		Refunded:      refunded,
		Status:        rec.Status,
		Tick:          rec.Tick,
		AlreadyVoided: false,
	}, nil
}

// AuctionOf returns one auction record.
func (s *AuctionEscrowSettler) AuctionOf(auctionID string) (Auction, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.auctions[auctionID]
	if !ok {
		return Auction{}, false
	}
	return rec.Auction, true
}

// SettlementOf returns the stored settlement of one auction.
func (s *AuctionEscrowSettler) SettlementOf(auctionID string) (Settlement, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	settlement, ok := s.settlements[auctionID]
	return settlement, ok
}

type snapshotAccount struct {
	Available int64 `json:"available"`
	Frozen    int64 `json:"frozen"`
}

type snapshotAuction struct {
	ID         string           `json:"id"`
	SellerID   string           `json:"seller_id"`
	ItemID     string           `json:"item_id"`
	Reserve    int64            `json:"reserve"`
	Status     string           `json:"status"`
	Owner      string           `json:"owner"`
	HighBidder string           `json:"high_bidder"`
	HighAmount int64            `json:"high_amount"`
	Bids       int              `json:"bids"`
	Tick       uint64           `json:"tick"`
	Escrow     map[string]int64 `json:"escrow"`
}

type snapshotState struct {
	Version     int                        `json:"version"`
	Tick        uint64                     `json:"tick"`
	NextSeq     uint64                     `json:"next_seq"`
	Config      EscrowConfig               `json:"config"`
	Accounts    map[string]snapshotAccount `json:"accounts"`
	Auctions    map[string]snapshotAuction `json:"auctions"`
	Settlements map[string]Settlement      `json:"settlements"`
}

// Snapshot exports auctions, escrow balances and settlement records.
func (s *AuctionEscrowSettler) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state := snapshotState{
		Version:     snapshotVersion,
		Tick:        s.tick,
		NextSeq:     s.nextSeq,
		Config:      s.cfg,
		Accounts:    make(map[string]snapshotAccount, len(s.accounts)),
		Auctions:    make(map[string]snapshotAuction, len(s.auctions)),
		Settlements: make(map[string]Settlement, len(s.settlements)),
	}
	for bidder, account := range s.accounts {
		state.Accounts[bidder] = snapshotAccount{
			Available: account.available,
			Frozen:    account.frozen,
		}
	}
	for auctionID, rec := range s.auctions {
		escrow := make(map[string]int64, len(rec.escrow))
		for bidder, amount := range rec.escrow {
			escrow[bidder] = amount
		}
		state.Auctions[auctionID] = snapshotAuction{
			ID:         rec.ID,
			SellerID:   rec.SellerID,
			ItemID:     rec.ItemID,
			Reserve:    rec.Reserve,
			Status:     rec.Status,
			Owner:      rec.Owner,
			HighBidder: rec.HighBidder,
			HighAmount: rec.HighAmount,
			Bids:       rec.Bids,
			Tick:       rec.Tick,
			Escrow:     escrow,
		}
	}
	for auctionID, settlement := range s.settlements {
		state.Settlements[auctionID] = settlement
	}
	return json.Marshal(state)
}

// Restore loads a snapshot atomically.
func (s *AuctionEscrowSettler) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}

	accounts, auctions, settlements, err := validateSnapshot(&state)
	if err != nil {
		return ErrBadSnapshot
	}

	s.cfg = state.Config
	s.tick = state.Tick
	s.nextSeq = state.NextSeq
	s.accounts = accounts
	s.auctions = auctions
	s.settlements = settlements
	return nil
}

func validateSnapshot(state *snapshotState) (map[string]*accountState, map[string]*auctionRecord, map[string]Settlement, error) {
	if state.Version != snapshotVersion || state.Config.MaxAuctions < 0 || state.Config.MaxBidsPerAuction < 0 {
		return nil, nil, nil, ErrBadSnapshot
	}

	accounts := make(map[string]*accountState, len(state.Accounts))
	for bidder, account := range state.Accounts {
		if blank(bidder) || account.Available < 0 || account.Frozen < 0 {
			return nil, nil, nil, ErrBadSnapshot
		}
		accounts[bidder] = &accountState{
			available: account.Available,
			frozen:    account.Frozen,
		}
	}

	auctions := make(map[string]*auctionRecord, len(state.Auctions))
	for auctionID, auction := range state.Auctions {
		if blank(auctionID) || auction.ID != auctionID || blank(auction.SellerID) || blank(auction.ItemID) ||
			auction.Reserve < 0 || blank(auction.Owner) || auction.Bids < 0 || auction.HighAmount < 0 ||
			auction.Tick > state.Tick || !validStatus(auction.Status) {
			return nil, nil, nil, ErrBadSnapshot
		}
		rec := &auctionRecord{
			Auction: Auction{
				ID:         auction.ID,
				SellerID:   auction.SellerID,
				ItemID:     auction.ItemID,
				Reserve:    auction.Reserve,
				Status:     auction.Status,
				Owner:      auction.Owner,
				HighBidder: auction.HighBidder,
				HighAmount: auction.HighAmount,
				Bids:       auction.Bids,
				Tick:       auction.Tick,
			},
			escrow: make(map[string]int64, len(auction.Escrow)),
		}
		for bidder, amount := range auction.Escrow {
			if blank(bidder) || amount <= 0 {
				return nil, nil, nil, ErrBadSnapshot
			}
			if _, ok := accounts[bidder]; !ok {
				return nil, nil, nil, ErrBadSnapshot
			}
			rec.escrow[bidder] = amount
		}
		auctions[auctionID] = rec
	}

	settlements := make(map[string]Settlement, len(state.Settlements))
	var maxSeq uint64
	for auctionID, settlement := range state.Settlements {
		if blank(auctionID) || settlement.AuctionID != auctionID || blank(settlement.Winner) ||
			blank(settlement.Seller) || blank(settlement.ItemID) || settlement.Amount <= 0 ||
			settlement.Seq == 0 || settlement.Tick > state.Tick {
			return nil, nil, nil, ErrBadSnapshot
		}
		rec, ok := auctions[auctionID]
		if !ok || rec.Status != StatusSettled || rec.HighBidder != settlement.Winner ||
			rec.HighAmount != settlement.Amount || rec.SellerID != settlement.Seller ||
			rec.ItemID != settlement.ItemID || rec.Owner != settlement.Winner {
			return nil, nil, nil, ErrBadSnapshot
		}
		settlements[auctionID] = settlement
		if settlement.Seq > maxSeq {
			maxSeq = settlement.Seq
		}
	}
	if state.NextSeq < maxSeq {
		return nil, nil, nil, ErrBadSnapshot
	}

	frozenByBidder := make(map[string]int64)
	for auctionID, rec := range auctions {
		switch rec.Status {
		case StatusListed:
			if rec.Bids != 0 || rec.HighBidder != "" || rec.HighAmount != 0 || rec.Owner != rec.SellerID || len(rec.escrow) != 0 {
				return nil, nil, nil, ErrBadSnapshot
			}
		case StatusBidding, StatusHammered:
			if rec.Bids == 0 || rec.HighBidder == "" || rec.HighAmount <= 0 || rec.Owner != rec.SellerID ||
				len(rec.escrow) != 1 || rec.escrow[rec.HighBidder] != rec.HighAmount {
				return nil, nil, nil, ErrBadSnapshot
			}
		case StatusSettled:
			if rec.Bids == 0 || rec.HighBidder == "" || rec.HighAmount <= 0 || len(rec.escrow) != 0 {
				return nil, nil, nil, ErrBadSnapshot
			}
			if _, ok := settlements[auctionID]; !ok {
				return nil, nil, nil, ErrBadSnapshot
			}
		case StatusUnsold:
			if len(rec.escrow) != 0 || rec.Owner != rec.SellerID {
				return nil, nil, nil, ErrBadSnapshot
			}
			if _, ok := settlements[auctionID]; ok {
				return nil, nil, nil, ErrBadSnapshot
			}
		default:
			return nil, nil, nil, ErrBadSnapshot
		}

		for bidder, amount := range rec.escrow {
			current := frozenByBidder[bidder]
			if current > maxInt64-amount {
				return nil, nil, nil, ErrBadSnapshot
			}
			frozenByBidder[bidder] = current + amount
		}
	}

	for bidder, account := range accounts {
		if account.frozen != frozenByBidder[bidder] {
			return nil, nil, nil, ErrBadSnapshot
		}
	}

	return accounts, auctions, settlements, nil
}

func validStatus(status string) bool {
	switch status {
	case StatusListed, StatusBidding, StatusHammered, StatusSettled, StatusUnsold:
		return true
	default:
		return false
	}
}

func blank(value string) bool {
	return strings.TrimSpace(value) == ""
}
