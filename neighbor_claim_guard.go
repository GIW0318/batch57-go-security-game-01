package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidClaim     = errors.New("invalid neighbor claim")
	ErrClaimExists      = errors.New("neighbor claim already exists")
	ErrStaleClaim       = errors.New("neighbor claim sequence duplicated")
	ErrClaimLimit       = errors.New("neighbor claim limit reached")
	ErrClaimNotFound    = errors.New("neighbor claim not found")
	ErrClaimState       = errors.New("neighbor claim state conflict")
	ErrClaimOrder       = errors.New("earlier neighbor claim still pending")
	ErrAddressNotFound  = errors.New("address record not found")
	ErrAddressIdle      = errors.New("address has no effective binding")
	ErrAddressProtected = errors.New("address is inside protection window")
	ErrAddressConflict  = errors.New("address binding conflict")
	ErrInvalidConflict  = errors.New("invalid conflict report")
	ErrBadSnapshot      = errors.New("malformed neighbor snapshot")
)

// Claim states.
const (
	ClaimSubmitted  = "submitted"
	ClaimConfirmed  = "confirmed"
	ClaimConflicted = "conflicted"
	ClaimRevoked    = "revoked"
)

// Address states.
const (
	AddressFree      = "free"
	AddressClaimed   = "claimed"
	AddressProtected = "protected"
	AddressReleased  = "released"
)

// Binding states.
const (
	BindingEffective = "effective"
	BindingLapsed    = "lapsed"
)

const neighborSnapshotVersion = 1

// GuardConfig carries the hard limits of the module.
type GuardConfig struct {
	MaxClaims        int
	ProtectionWindow time.Duration
}

// Claim is one neighbor address declaration.
type Claim struct {
	ID          string
	Address     string
	LinkID      string
	Seq         int
	Proxied     bool
	State       string
	SubmittedAt time.Time
	ConfirmedAt time.Time
	RevokedAt   time.Time
}

// Binding is the effective or retired link binding of one address.
type Binding struct {
	Address string
	ClaimID string
	LinkID  string
	Proxied bool
	Seq     int
	State   string
	Since   time.Time
}

// AddressState is the guarded view of one neighbor address.
type AddressState struct {
	Address         string
	State           string
	EffectiveLinkID string
	Proxied         bool
	Forwarding      bool
	Answering       bool
	ProtectionUntil time.Time
	ConflictLinks   []string
}

// ConflictRecord is one adjudicated conflict of an address.
type ConflictRecord struct {
	Address          string
	ClaimID          string
	IncumbentLinkID  string
	ChallengerLinkID string
	Proxied          bool
	DetectedAt       time.Time
	ProtectionUntil  time.Time
}

type neighborSnapshot struct {
	Version   int                     `json:"version"`
	Now       time.Time               `json:"now"`
	Claims    map[string]Claim        `json:"claims"`
	Addresses map[string]AddressState `json:"addresses"`
	Bindings  map[string]Binding      `json:"bindings"`
	Conflicts []ConflictRecord        `json:"conflicts"`
}

// NeighborClaimGuard owns neighbor address declarations, bindings and the
// protection window that applies while two links fight over one address.
type NeighborClaimGuard struct {
	cfg GuardConfig
	now time.Time
	mu  sync.Mutex

	claims         map[string]Claim
	sequenceOwners map[string]map[int]string
	addresses      map[string]AddressState
	bindings       map[string]Binding
	conflicts      []ConflictRecord
}

// NewNeighborClaimGuard builds an empty guard with the given limits.
func NewNeighborClaimGuard(cfg GuardConfig) *NeighborClaimGuard {
	return &NeighborClaimGuard{
		cfg:            cfg,
		now:            time.Now(),
		claims:         make(map[string]Claim),
		sequenceOwners: make(map[string]map[int]string),
		addresses:      make(map[string]AddressState),
		bindings:       make(map[string]Binding),
	}
}

// Config returns the limits the guard was built with.
func (g *NeighborClaimGuard) Config() GuardConfig {
	return g.cfg
}

// SetNow moves the guard clock used for protection comparisons.
func (g *NeighborClaimGuard) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

func nonBlankIdentifier(value string) bool {
	return strings.TrimSpace(value) != ""
}

func cloneConflictLinks(links []string) []string {
	if links == nil {
		return nil
	}
	return append(make([]string, 0, len(links)), links...)
}

func cloneAddressState(state AddressState) AddressState {
	state.ConflictLinks = cloneConflictLinks(state.ConflictLinks)
	return state
}

func sameClaimContent(claim Claim, claimID, address, linkID string, seq int, proxied bool) bool {
	return claim.ID == claimID &&
		claim.Address == address &&
		claim.LinkID == linkID &&
		claim.Seq == seq &&
		claim.Proxied == proxied
}

func (g *NeighborClaimGuard) rememberSequenceLocked(claim Claim) {
	sequences := g.sequenceOwners[claim.Address]
	if sequences == nil {
		sequences = make(map[int]string)
		g.sequenceOwners[claim.Address] = sequences
	}
	sequences[claim.Seq] = claim.ID
}

func protectionActiveLocked(state AddressState, now time.Time) bool {
	return state.State == AddressProtected && now.Before(state.ProtectionUntil)
}

func (g *NeighborClaimGuard) hasEarlierPendingLocked(address string, seq int) bool {
	for _, claim := range g.claims {
		if claim.Address == address && claim.State == ClaimSubmitted && claim.Seq < seq {
			return true
		}
	}
	return false
}

func (g *NeighborClaimGuard) effectiveBindingLocked(address string) (Binding, bool) {
	binding, ok := g.bindings[address]
	if !ok || binding.State != BindingEffective {
		return Binding{}, false
	}
	return binding, true
}

// recordConflictLocked retires the incumbent binding and opens protection.
// The caller must hold g.mu and has already verified an effective binding.
func (g *NeighborClaimGuard) recordConflictLocked(address, challengerLinkID string, detectedAt time.Time) ConflictRecord {
	incumbent := g.bindings[address]
	addressState := g.addresses[address]
	protectionUntil := detectedAt.Add(g.cfg.ProtectionWindow)

	record := ConflictRecord{
		Address:          address,
		ClaimID:          incumbent.ClaimID,
		IncumbentLinkID:  incumbent.LinkID,
		ChallengerLinkID: challengerLinkID,
		Proxied:          incumbent.Proxied,
		DetectedAt:       detectedAt,
		ProtectionUntil:  protectionUntil,
	}

	incumbent.State = BindingLapsed
	g.bindings[address] = incumbent

	addressState.State = AddressProtected
	addressState.EffectiveLinkID = ""
	addressState.Forwarding = false
	addressState.Answering = true
	addressState.ProtectionUntil = protectionUntil
	addressState.ConflictLinks = append(addressState.ConflictLinks, challengerLinkID)
	g.addresses[address] = addressState

	g.conflicts = append(g.conflicts, record)
	return record
}

func (g *NeighborClaimGuard) releaseAddressLocked(address string) AddressState {
	addressState := g.addresses[address]
	if binding, ok := g.bindings[address]; ok && binding.State == BindingEffective {
		binding.State = BindingLapsed
		g.bindings[address] = binding
	}

	addressState.State = AddressReleased
	addressState.EffectiveLinkID = ""
	addressState.Forwarding = false
	addressState.Answering = false
	g.addresses[address] = addressState
	return cloneAddressState(addressState)
}

// SubmitClaim registers one address declaration with its sequence number.
func (g *NeighborClaimGuard) SubmitClaim(claimID, address, linkID string, seq int, proxied bool) (Claim, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !nonBlankIdentifier(claimID) || !nonBlankIdentifier(address) || !nonBlankIdentifier(linkID) || seq <= 0 {
		return Claim{}, ErrInvalidClaim
	}

	if existing, ok := g.claims[claimID]; ok {
		if sameClaimContent(existing, claimID, address, linkID, seq, proxied) {
			return existing, nil
		}
		return Claim{}, ErrClaimExists
	}

	if sequences := g.sequenceOwners[address]; sequences != nil {
		if _, duplicated := sequences[seq]; duplicated {
			return Claim{}, ErrStaleClaim
		}
	}

	if len(g.claims) >= g.cfg.MaxClaims {
		return Claim{}, ErrClaimLimit
	}

	claim := Claim{
		ID:          claimID,
		Address:     address,
		LinkID:      linkID,
		Seq:         seq,
		Proxied:     proxied,
		State:       ClaimSubmitted,
		SubmittedAt: g.now,
	}
	g.claims[claimID] = claim
	g.rememberSequenceLocked(claim)

	if _, exists := g.addresses[address]; !exists {
		g.addresses[address] = AddressState{
			Address:       address,
			State:         AddressFree,
			ConflictLinks: make([]string, 0),
		}
	}

	return claim, nil
}

// ConfirmClaim confirms one pending declaration and rewrites the binding.
func (g *NeighborClaimGuard) ConfirmClaim(claimID string) (Claim, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	claim, ok := g.claims[claimID]
	if !ok {
		return Claim{}, ErrClaimNotFound
	}

	if claim.State == ClaimConfirmed {
		return claim, nil
	}
	if claim.State != ClaimSubmitted {
		return Claim{}, ErrClaimState
	}

	addressState := g.addresses[claim.Address]
	if protectionActiveLocked(addressState, g.now) {
		return claim, ErrAddressProtected
	}
	if g.hasEarlierPendingLocked(claim.Address, claim.Seq) {
		return claim, ErrClaimOrder
	}

	if _, hasEffectiveBinding := g.effectiveBindingLocked(claim.Address); !hasEffectiveBinding {
		confirmedAt := g.now
		claim.State = ClaimConfirmed
		claim.ConfirmedAt = confirmedAt
		g.claims[claimID] = claim

		g.bindings[claim.Address] = Binding{
			Address: claim.Address,
			ClaimID: claim.ID,
			LinkID:  claim.LinkID,
			Proxied: claim.Proxied,
			Seq:     claim.Seq,
			State:   BindingEffective,
			Since:   confirmedAt,
		}

		addressState.State = AddressClaimed
		addressState.EffectiveLinkID = claim.LinkID
		addressState.Proxied = claim.Proxied
		addressState.Forwarding = true
		addressState.Answering = true
		addressState.ProtectionUntil = time.Time{}
		g.addresses[claim.Address] = addressState

		return claim, nil
	}

	g.recordConflictLocked(claim.Address, claim.LinkID, g.now)
	claim.State = ClaimConflicted
	g.claims[claimID] = claim

	return claim, ErrAddressConflict
}

// ReportConflict reports that a link challenges the current binding.
func (g *NeighborClaimGuard) ReportConflict(address, challengerLinkID string) (ConflictRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.addresses[address]; !ok {
		return ConflictRecord{}, ErrAddressNotFound
	}

	incumbent, ok := g.effectiveBindingLocked(address)
	if !ok {
		return ConflictRecord{}, ErrAddressIdle
	}

	if !nonBlankIdentifier(challengerLinkID) || challengerLinkID == incumbent.LinkID {
		return ConflictRecord{}, ErrInvalidConflict
	}

	record := g.recordConflictLocked(address, challengerLinkID, g.now)
	return record, nil
}

// AddressStateOf returns the guarded state of one address.
func (g *NeighborClaimGuard) AddressStateOf(address string) (AddressState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state, ok := g.addresses[address]
	if !ok {
		return AddressState{}, false
	}
	return cloneAddressState(state), true
}

// BindingOf returns the current binding record of one address.
func (g *NeighborClaimGuard) BindingOf(address string) (Binding, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	binding, ok := g.bindings[address]
	return binding, ok
}

// RevokeClaim retires one declaration and releases its binding if needed.
func (g *NeighborClaimGuard) RevokeClaim(claimID string) (Claim, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	claim, ok := g.claims[claimID]
	if !ok {
		return Claim{}, ErrClaimNotFound
	}
	if claim.State == ClaimRevoked {
		return claim, nil
	}

	claim.State = ClaimRevoked
	claim.RevokedAt = g.now
	g.claims[claimID] = claim

	if binding, ok := g.bindings[claim.Address]; ok &&
		binding.State == BindingEffective &&
		binding.ClaimID == claimID {
		g.releaseAddressLocked(claim.Address)
	}

	return claim, nil
}

// ReleaseAddress releases one address after the protection window.
func (g *NeighborClaimGuard) ReleaseAddress(address string) (AddressState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	addressState, ok := g.addresses[address]
	if !ok {
		return AddressState{}, ErrAddressNotFound
	}

	if addressState.State == AddressReleased {
		return cloneAddressState(addressState), nil
	}
	if protectionActiveLocked(addressState, g.now) {
		return AddressState{}, ErrAddressProtected
	}

	return g.releaseAddressLocked(address), nil
}

// Conflicts lists all adjudicated conflicts in detection order.
func (g *NeighborClaimGuard) Conflicts() []ConflictRecord {
	g.mu.Lock()
	defer g.mu.Unlock()

	return append(make([]ConflictRecord, 0, len(g.conflicts)), g.conflicts...)
}

// Snapshot exports claims, bindings, addresses and conflicts.
func (g *NeighborClaimGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := neighborSnapshot{
		Version:   neighborSnapshotVersion,
		Now:       g.now,
		Claims:    make(map[string]Claim, len(g.claims)),
		Addresses: make(map[string]AddressState, len(g.addresses)),
		Bindings:  make(map[string]Binding, len(g.bindings)),
		Conflicts: append(make([]ConflictRecord, 0, len(g.conflicts)), g.conflicts...),
	}
	for id, claim := range g.claims {
		snapshot.Claims[id] = claim
	}
	for address, state := range g.addresses {
		snapshot.Addresses[address] = cloneAddressState(state)
	}
	for address, binding := range g.bindings {
		snapshot.Bindings[address] = binding
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal neighbor snapshot: %w", err)
	}
	return data, nil
}

func validateNeighborSnapshot(snapshot *neighborSnapshot) error {
	badSnapshot := func() error {
		return fmt.Errorf("%w: inconsistent snapshot payload", ErrBadSnapshot)
	}

	if snapshot.Version != neighborSnapshotVersion ||
		snapshot.Claims == nil ||
		snapshot.Addresses == nil ||
		snapshot.Bindings == nil {
		return badSnapshot()
	}

	sequenceOwners := make(map[string]map[int]string)
	for claimID, claim := range snapshot.Claims {
		if claim.ID != claimID ||
			!nonBlankIdentifier(claim.ID) ||
			!nonBlankIdentifier(claim.Address) ||
			!nonBlankIdentifier(claim.LinkID) ||
			claim.Seq <= 0 {
			return badSnapshot()
		}
		switch claim.State {
		case ClaimSubmitted, ClaimConfirmed, ClaimConflicted, ClaimRevoked:
		default:
			return badSnapshot()
		}
		if _, ok := snapshot.Addresses[claim.Address]; !ok {
			return badSnapshot()
		}

		sequences := sequenceOwners[claim.Address]
		if sequences == nil {
			sequences = make(map[int]string)
			sequenceOwners[claim.Address] = sequences
		}
		if _, duplicated := sequences[claim.Seq]; duplicated {
			return badSnapshot()
		}
		sequences[claim.Seq] = claimID
	}

	for address, state := range snapshot.Addresses {
		if state.Address != address || !nonBlankIdentifier(address) {
			return badSnapshot()
		}
		switch state.State {
		case AddressFree, AddressClaimed, AddressProtected, AddressReleased:
		default:
			return badSnapshot()
		}

		for _, linkID := range state.ConflictLinks {
			if !nonBlankIdentifier(linkID) {
				return badSnapshot()
			}
		}

		switch state.State {
		case AddressClaimed:
			if state.EffectiveLinkID == "" || !state.Forwarding || !state.Answering {
				return badSnapshot()
			}
			binding, ok := snapshot.Bindings[address]
			if !ok || binding.State != BindingEffective ||
				binding.Address != address || binding.LinkID != state.EffectiveLinkID {
				return badSnapshot()
			}
			claim, ok := snapshot.Claims[binding.ClaimID]
			if !ok || claim.State != ClaimConfirmed ||
				claim.Address != address || claim.LinkID != binding.LinkID ||
				claim.Seq != binding.Seq || claim.Proxied != binding.Proxied {
				return badSnapshot()
			}
		case AddressProtected:
			if state.EffectiveLinkID != "" || state.Forwarding || !state.Answering {
				return badSnapshot()
			}
		case AddressFree, AddressReleased:
			if state.Forwarding {
				return badSnapshot()
			}
		}
	}

	for address, binding := range snapshot.Bindings {
		if binding.Address != address || !nonBlankIdentifier(binding.LinkID) {
			return badSnapshot()
		}
		switch binding.State {
		case BindingEffective, BindingLapsed:
		default:
			return badSnapshot()
		}

		claim, ok := snapshot.Claims[binding.ClaimID]
		if !ok || claim.Address != address || claim.LinkID != binding.LinkID ||
			claim.Seq != binding.Seq || claim.Proxied != binding.Proxied {
			return badSnapshot()
		}
		if binding.State == BindingEffective {
			state, ok := snapshot.Addresses[address]
			if !ok || state.State != AddressClaimed || state.EffectiveLinkID != binding.LinkID {
				return badSnapshot()
			}
		}
	}

	for _, record := range snapshot.Conflicts {
		if !nonBlankIdentifier(record.Address) ||
			!nonBlankIdentifier(record.ClaimID) ||
			!nonBlankIdentifier(record.IncumbentLinkID) ||
			!nonBlankIdentifier(record.ChallengerLinkID) {
			return badSnapshot()
		}
		if _, ok := snapshot.Addresses[record.Address]; !ok {
			return badSnapshot()
		}
		if _, ok := snapshot.Claims[record.ClaimID]; !ok {
			return badSnapshot()
		}
	}

	return nil
}

// Restore loads a snapshot atomically.
func (g *NeighborClaimGuard) Restore(data []byte) error {
	var snapshot neighborSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateNeighborSnapshot(&snapshot); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.now = snapshot.Now
	g.claims = snapshot.Claims
	g.addresses = snapshot.Addresses
	g.bindings = snapshot.Bindings
	g.conflicts = snapshot.Conflicts
	g.sequenceOwners = make(map[string]map[int]string)
	for _, claim := range g.claims {
		g.rememberSequenceLocked(claim)
	}

	return nil
}
