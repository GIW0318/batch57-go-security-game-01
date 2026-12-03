package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Bond states.
const (
	BondUnbound = "unbound"
	BondPick    = "pick_bound"
	BondEquip   = "equip_bound"
	BondAccount = "account_bound"
)

// Transfer channels.
const (
	ChannelTrade = "trade"
	ChannelMail  = "mail"
)

// Transfer rejection reasons.
const (
	ReasonClear        = "clear"
	ReasonBonded       = "bonded"
	ReasonMigrating    = "migrating"
	ReasonIrreversible = "irreversible"
)

// Error values reported by EquipBondWarden.
var (
	ErrInvalidItem       = errors.New("invalid item")
	ErrItemExists        = errors.New("item already exists")
	ErrItemNotFound      = errors.New("item not found")
	ErrItemLimit         = errors.New("item limit reached")
	ErrBondRegression    = errors.New("bond state cannot move backwards")
	ErrIrreversible      = errors.New("bond record is irreversible")
	ErrNotBound          = errors.New("item is not bound")
	ErrInvalidCredential = errors.New("invalid unbind credential")
	ErrCredentialSpent   = errors.New("unbind credential already spent")
	ErrInvalidChannel    = errors.New("invalid transfer channel")
	ErrFrameOrder        = errors.New("frame moves backwards")
	ErrFrameRange        = errors.New("frame outside the allowed range")
	ErrMigrationPending  = errors.New("bond migration is still pending")
	ErrItemBound         = errors.New("item is still bound")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// BondConfig carries the hard limits of the warden.
type BondConfig struct {
	MaxItems     int
	MaxLookahead int64
}

// BondRecord is the bind state of one item.
type BondRecord struct {
	ItemID       string
	State        string
	Frame        int64
	Irreversible bool
	Pending      bool
}

// Verdict is the result of one transfer preflight.
type Verdict struct {
	ItemID  string
	Channel string
	Allowed bool
	Reason  string
}

// FrameMark reports one settled frame.
type FrameMark struct {
	Settled int64
	Cleared int
}

const snapshotVersion = 1

type snapshotPayload struct {
	Version int                   `json:"version"`
	Settled int64                 `json:"settled"`
	Items   map[string]BondRecord `json:"items"`
	Events  map[int64][]string    `json:"events"`
	Creds   map[string]bool       `json:"credentials"`
}

// EquipBondWarden owns item bind records and frame settlement.
type EquipBondWarden struct {
	cfg      BondConfig
	mu       sync.Mutex
	settled  int64
	items    map[string]BondRecord
	events   map[int64][]string
	usedCred map[string]struct{}
}

// NewEquipBondWarden builds an empty warden with the given limits.
func NewEquipBondWarden(cfg BondConfig) *EquipBondWarden {
	return &EquipBondWarden{
		cfg:      cfg,
		items:    make(map[string]BondRecord),
		events:   make(map[int64][]string),
		usedCred: make(map[string]struct{}),
	}
}

// Config returns the limits the warden was built with.
func (e *EquipBondWarden) Config() BondConfig {
	return e.cfg
}

func bondRank(state string) int {
	switch state {
	case BondUnbound:
		return 0
	case BondPick:
		return 1
	case BondEquip:
		return 2
	case BondAccount:
		return 3
	default:
		return -1
	}
}

// validateFrame enforces the monotonic frame window shared by every frame
// stamped registration. lastFrame is the frame already recorded on the item.
func (e *EquipBondWarden) validateFrame(frame, lastFrame int64) error {
	if frame < 1 || frame <= e.settled {
		return ErrFrameOrder
	}
	if frame > e.settled+e.cfg.MaxLookahead {
		return ErrFrameRange
	}
	if lastFrame > 0 && frame < lastFrame {
		return ErrFrameOrder
	}
	return nil
}

// addEventLocked records an item identifier at one frame without duplicates.
// The caller must hold e.mu.
func (e *EquipBondWarden) addEventLocked(frame int64, itemID string) {
	entries := e.events[frame]
	for _, existing := range entries {
		if existing == itemID {
			return
		}
	}
	e.events[frame] = append(entries, itemID)
}

// transition is the single entry point for the forward-only bond migrations.
func (e *EquipBondWarden) transition(itemID, target string, frame int64) (BondRecord, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	record, ok := e.items[itemID]
	if !ok {
		return BondRecord{}, ErrItemNotFound
	}
	if record.Irreversible {
		return BondRecord{}, ErrIrreversible
	}

	targetRank := bondRank(target)
	currentRank := bondRank(record.State)
	if targetRank < 0 || currentRank < 0 {
		return BondRecord{}, ErrInvalidItem
	}

	if err := e.validateFrame(frame, record.Frame); err != nil {
		return BondRecord{}, err
	}

	if targetRank < currentRank {
		return BondRecord{}, ErrBondRegression
	}
	if targetRank == currentRank {
		// Same-state repeat is idempotent: keep the first frame and skip the
		// frame event so no second frame record is written.
		return record, nil
	}

	record.State = target
	record.Frame = frame
	record.Pending = true
	e.items[itemID] = record
	e.addEventLocked(frame, itemID)
	return record, nil
}

// RegisterItem adds one unbound item.
func (e *EquipBondWarden) RegisterItem(itemID string) (BondRecord, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if strings.TrimSpace(itemID) == "" {
		return BondRecord{}, ErrInvalidItem
	}
	if _, exists := e.items[itemID]; exists {
		return BondRecord{}, ErrItemExists
	}
	if len(e.items) >= e.cfg.MaxItems {
		return BondRecord{}, ErrItemLimit
	}

	record := BondRecord{ItemID: itemID, State: BondUnbound}
	e.items[itemID] = record
	return record, nil
}

// BondOnPick moves one item to the pick bound state.
func (e *EquipBondWarden) BondOnPick(itemID string, frame int64) (BondRecord, error) {
	return e.transition(itemID, BondPick, frame)
}

// BondOnEquip moves one item to the equip bound state.
func (e *EquipBondWarden) BondOnEquip(itemID string, frame int64) (BondRecord, error) {
	return e.transition(itemID, BondEquip, frame)
}

// BondAccount moves one item to the account bound state.
func (e *EquipBondWarden) BondAccount(itemID string, frame int64) (BondRecord, error) {
	return e.transition(itemID, BondAccount, frame)
}

// Unbind consumes one credential and clears the bind state.
func (e *EquipBondWarden) Unbind(itemID, credential string, frame int64) (BondRecord, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if strings.TrimSpace(credential) == "" {
		return BondRecord{}, ErrInvalidCredential
	}

	record, ok := e.items[itemID]
	if !ok {
		return BondRecord{}, ErrItemNotFound
	}

	if _, spent := e.usedCred[credential]; spent {
		return BondRecord{}, ErrCredentialSpent
	}

	if record.Irreversible || record.State == BondAccount {
		return BondRecord{}, ErrIrreversible
	}
	if record.State == BondUnbound {
		return BondRecord{}, ErrNotBound
	}

	if err := e.validateFrame(frame, record.Frame); err != nil {
		return BondRecord{}, err
	}

	// Credential write-off and the irreversible mark land in the same
	// commit; every rejection path above returns before this point, so a
	// failed unbind never consumes the credential.
	e.usedCred[credential] = struct{}{}
	record.State = BondUnbound
	record.Irreversible = true
	record.Pending = false
	record.Frame = frame
	e.items[itemID] = record
	e.addEventLocked(frame, itemID)
	return record, nil
}

// TransferCheck reports whether one item may enter a transfer channel.
func (e *EquipBondWarden) TransferCheck(itemID, channel string) (Verdict, error) {
	if channel != ChannelTrade && channel != ChannelMail {
		return Verdict{}, ErrInvalidChannel
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	record, ok := e.items[itemID]
	if !ok {
		return Verdict{}, ErrItemNotFound
	}

	verdict := Verdict{ItemID: itemID, Channel: channel}
	switch {
	case record.Irreversible:
		verdict.Reason = ReasonIrreversible
	case record.Pending:
		verdict.Reason = ReasonMigrating
	case record.State != BondUnbound:
		verdict.Reason = ReasonBonded
	default:
		verdict.Allowed = true
		verdict.Reason = ReasonClear
	}
	return verdict, nil
}

// SettleFrame commits every pending migration up to the given frame.
func (e *EquipBondWarden) SettleFrame(frame int64) (FrameMark, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if frame <= e.settled {
		return FrameMark{}, ErrFrameOrder
	}
	if frame > e.settled+e.cfg.MaxLookahead {
		return FrameMark{}, ErrFrameRange
	}

	cleared := 0
	for itemID, record := range e.items {
		if record.Pending && record.Frame <= frame {
			record.Pending = false
			e.items[itemID] = record
			cleared++
		}
	}

	e.settled = frame
	return FrameMark{Settled: frame, Cleared: cleared}, nil
}

// FrameEvents lists item identifiers recorded at one frame, sorted ascending.
func (e *EquipBondWarden) FrameEvents(frame int64) []string {
	e.mu.Lock()
	defer e.mu.Unlock()

	entries := e.events[frame]
	if len(entries) == 0 {
		return nil
	}
	result := append([]string(nil), entries...)
	sort.Strings(result)
	return result
}

// ItemOf returns one bond record.
func (e *EquipBondWarden) ItemOf(itemID string) (BondRecord, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	record, ok := e.items[itemID]
	return record, ok
}

// RemoveItem deletes one unbound item without pending migrations.
func (e *EquipBondWarden) RemoveItem(itemID string) (BondRecord, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	record, ok := e.items[itemID]
	if !ok {
		return BondRecord{}, ErrItemNotFound
	}
	if record.Pending {
		return BondRecord{}, ErrMigrationPending
	}
	if record.State != BondUnbound {
		return BondRecord{}, ErrItemBound
	}

	delete(e.items, itemID)
	return record, nil
}

// Snapshot exports the settled frame, bind records, frame events and spent
// credentials.
func (e *EquipBondWarden) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	payload := snapshotPayload{
		Version: snapshotVersion,
		Settled: e.settled,
		Items:   make(map[string]BondRecord, len(e.items)),
		Events:  make(map[int64][]string, len(e.events)),
		Creds:   make(map[string]bool, len(e.usedCred)),
	}
	for itemID, record := range e.items {
		payload.Items[itemID] = record
	}
	for frame, entries := range e.events {
		copied := append([]string(nil), entries...)
		sort.Strings(copied)
		payload.Events[frame] = copied
	}
	for credential := range e.usedCred {
		payload.Creds[credential] = true
	}

	return json.Marshal(payload)
}

// Restore replaces the warden content from a snapshot. The payload is fully
// decoded and validated before the live state is touched, so a corrupt
// snapshot leaves the current warden untouched.
func (e *EquipBondWarden) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	items := make(map[string]BondRecord, len(payload.Items))
	for itemID, record := range payload.Items {
		if record.ItemID != itemID || bondRank(record.State) < 0 {
			return ErrBadSnapshot
		}
		items[itemID] = record
	}

	events := make(map[int64][]string, len(payload.Events))
	for frame, entries := range payload.Events {
		copied := append([]string(nil), entries...)
		sort.Strings(copied)
		events[frame] = copied
	}

	credentials := make(map[string]struct{}, len(payload.Creds))
	for credential, spent := range payload.Creds {
		if spent {
			credentials[credential] = struct{}{}
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.settled = payload.Settled
	e.items = items
	e.events = events
	e.usedCred = credentials
	return nil
}
