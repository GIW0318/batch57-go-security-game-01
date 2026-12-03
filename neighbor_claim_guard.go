package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// NeighborClaimGuard owns neighbor address declarations, bindings and the
// protection window that applies while two links fight over one address.
type NeighborClaimGuard struct {
	cfg GuardConfig
	now time.Time
	mu  sync.Mutex
}

// NewNeighborClaimGuard builds an empty guard with the given limits.
func NewNeighborClaimGuard(cfg GuardConfig) *NeighborClaimGuard {
	return &NeighborClaimGuard{cfg: cfg}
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

// SubmitClaim registers one address declaration with its sequence number.
func (g *NeighborClaimGuard) SubmitClaim(claimID, address, linkID string, seq int, proxied bool) (Claim, error) {
	return Claim{}, errNotImplemented
}

// ConfirmClaim confirms one pending declaration and rewrites the binding.
func (g *NeighborClaimGuard) ConfirmClaim(claimID string) (Claim, error) {
	return Claim{}, errNotImplemented
}

// ReportConflict reports that a link challenges the current binding.
func (g *NeighborClaimGuard) ReportConflict(address, challengerLinkID string) (ConflictRecord, error) {
	return ConflictRecord{}, errNotImplemented
}

// AddressStateOf returns the guarded state of one address.
func (g *NeighborClaimGuard) AddressStateOf(address string) (AddressState, bool) {
	return AddressState{}, false
}

// BindingOf returns the current binding record of one address.
func (g *NeighborClaimGuard) BindingOf(address string) (Binding, bool) {
	return Binding{}, false
}

// RevokeClaim retires one declaration and releases its binding if needed.
func (g *NeighborClaimGuard) RevokeClaim(claimID string) (Claim, error) {
	return Claim{}, errNotImplemented
}

// ReleaseAddress releases one address after the protection window.
func (g *NeighborClaimGuard) ReleaseAddress(address string) (AddressState, error) {
	return AddressState{}, errNotImplemented
}

// Conflicts lists all adjudicated conflicts in detection order.
func (g *NeighborClaimGuard) Conflicts() []ConflictRecord {
	return nil
}

// Snapshot exports claims, bindings, addresses and conflicts.
func (g *NeighborClaimGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (g *NeighborClaimGuard) Restore(data []byte) error {
	return errNotImplemented
}
