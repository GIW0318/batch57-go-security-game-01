package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Set states.
const (
	SetActive  = "active"
	SetRetired = "retired"
)

// RedeemOutcome describes an accepted redemption.
const RedeemAccepted = "accepted"

// Error values reported by RecoveryCodeSet.
var (
	ErrInvalidUser     = errors.New("invalid user")
	ErrSetActive       = errors.New("an active set already exists")
	ErrNoActiveSet     = errors.New("no active set")
	ErrInvalidCode     = errors.New("invalid recovery code")
	ErrCodeUnknown     = errors.New("recovery code unknown")
	ErrCodeUsed        = errors.New("recovery code already used")
	ErrSetRetired      = errors.New("recovery code set retired")
	ErrSetLimit        = errors.New("code set limit reached")
	ErrRegenerateLimit = errors.New("regeneration limit reached")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// RecoveryConfig carries the hard limits of the code set store.
type RecoveryConfig struct {
	CodesPerSet      int
	CodeChars        int
	MaxRegenerations int
	MaxSetsPerUser   int
}

// SetSummary describes one issued recovery code set without plaintext codes.
type SetSummary struct {
	UserID     string
	SetID      string
	Generation int
	Active     bool
	Total      int
	Remaining  int
	CreatedAt  time.Time
	RetiredAt  time.Time
}

// IssuedSet is the one-time result of generating a set.
type IssuedSet struct {
	SetSummary
	Codes []string
}

// RedeemResult describes one accepted redemption.
type RedeemResult struct {
	UserID     string
	SetID      string
	Generation int
	Outcome    string
	Remaining  int
	At         time.Time
}

// RecoveryCodeSet owns immutable recovery code sets and their redemptions.
type RecoveryCodeSet struct {
	cfg RecoveryConfig
	now time.Time
	mu  sync.Mutex
}

// NewRecoveryCodeSet builds an empty store with the given limits.
func NewRecoveryCodeSet(cfg RecoveryConfig) *RecoveryCodeSet {
	return &RecoveryCodeSet{cfg: cfg}
}

// Config returns the limits the store was built with.
func (r *RecoveryCodeSet) Config() RecoveryConfig {
	return RecoveryConfig{}
}

// SetNow moves the clock used for issuance and retirement stamps.
func (r *RecoveryCodeSet) SetNow(now time.Time) {
}

// GenerateSet issues the first recovery code set of one user.
func (r *RecoveryCodeSet) GenerateSet(userID string) (IssuedSet, error) {
	return IssuedSet{}, errNotImplemented
}

// CurrentSet returns the active set summary of one user.
func (r *RecoveryCodeSet) CurrentSet(userID string) (SetSummary, bool) {
	return SetSummary{}, false
}

// Redeem consumes one recovery code.
func (r *RecoveryCodeSet) Redeem(userID, code string) (RedeemResult, error) {
	return RedeemResult{}, errNotImplemented
}

// Remaining counts unused codes in the active set.
func (r *RecoveryCodeSet) Remaining(userID string) (int, error) {
	return 0, errNotImplemented
}

// Retire retires the active set of one user.
func (r *RecoveryCodeSet) Retire(userID string) (SetSummary, error) {
	return SetSummary{}, errNotImplemented
}

// Regenerate issues a new set and retires the previous one.
func (r *RecoveryCodeSet) Regenerate(userID string) (IssuedSet, error) {
	return IssuedSet{}, errNotImplemented
}

// History lists every set of one user, newest generation first.
func (r *RecoveryCodeSet) History(userID string) []SetSummary {
	return nil
}

// Snapshot exports sets, code digests and used records.
func (r *RecoveryCodeSet) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the store content from a snapshot.
func (r *RecoveryCodeSet) Restore(data []byte) error {
	return errNotImplemented
}
