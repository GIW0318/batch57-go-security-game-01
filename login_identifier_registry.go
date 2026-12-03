package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidAccount       = errors.New("invalid account")
	ErrInvalidIdentifier    = errors.New("invalid identifier")
	ErrAccountHasIdentifier = errors.New("account already has an identifier")
	ErrIdentifierTaken      = errors.New("identifier already in use")
	ErrIdentifierReserved   = errors.New("identifier reserved as alias")
	ErrCooldown             = errors.New("identifier still in cooldown")
	ErrIdentifierNotFound   = errors.New("identifier not found")
	ErrNoActiveIdentifier   = errors.New("account has no active identifier")
	ErrSameIdentifier       = errors.New("identifier unchanged")
	ErrAliasLimit           = errors.New("alias chain limit reached")
	ErrIdentifierLimit      = errors.New("identifier limit reached")
	ErrBadSnapshot          = errors.New("malformed snapshot")
)

// Identifier states.
const (
	IdentActive  = "active"
	IdentAlias   = "alias"
	IdentCooling = "cooling"
)

// LoginConfig carries the hard limits of the registry.
type LoginConfig struct {
	MaxIdentifiers       int
	MaxAliasesPerAccount int
	CooldownTicks        int64
	MaxRetentionTicks    int64
}

// IdentifierRecord is one identifier and the account holding it.
type IdentifierRecord struct {
	Identifier    string
	AccountID     string
	State         string
	SinceTick     int64
	CooldownUntil int64
}

// ResolvedIdentifier is the outcome of a login identifier resolution.
type ResolvedIdentifier struct {
	Identifier string
	AccountID  string
	State      string
	ReadOnly   bool
}

// AliasEntry is one read-only alias of an account.
type AliasEntry struct {
	Identifier string
	SinceTick  int64
}

// RenameResult reports the identifier rotation of one account.
type RenameResult struct {
	OldIdentifier string
	NewIdentifier string
	Aliases       []AliasEntry
}

// CooldownRelease is one swept cooldown record.
type CooldownRelease struct {
	Identifier    string
	FormerAccount string
	Tick          int64
}

// LoginIdentifierRegistry owns identifiers, aliases and release cooldowns.
type LoginIdentifierRegistry struct {
	cfg LoginConfig
	mu  sync.Mutex
}

// NewLoginIdentifierRegistry builds an empty registry with the given limits.
func NewLoginIdentifierRegistry(cfg LoginConfig) *LoginIdentifierRegistry {
	return &LoginIdentifierRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *LoginIdentifierRegistry) Config() LoginConfig {
	return r.cfg
}

// Claim binds one normalized login identifier to an account.
func (r *LoginIdentifierRegistry) Claim(accountID, identifier string, tick int64) (IdentifierRecord, error) {
	return IdentifierRecord{}, errNotImplemented
}

// Rename rotates the active identifier of one account and keeps the old one as an alias.
func (r *LoginIdentifierRegistry) Rename(accountID, identifier string, tick int64) (RenameResult, error) {
	return RenameResult{}, errNotImplemented
}

// Release moves the active identifier of one account into cooldown.
func (r *LoginIdentifierRegistry) Release(accountID string, tick int64) (IdentifierRecord, error) {
	return IdentifierRecord{}, errNotImplemented
}

// Resolve maps a login identifier to the account that may log in with it.
func (r *LoginIdentifierRegistry) Resolve(identifier string, tick int64) (ResolvedIdentifier, error) {
	return ResolvedIdentifier{}, errNotImplemented
}

// Aliases lists the read-only aliases of one account.
func (r *LoginIdentifierRegistry) Aliases(accountID string) []AliasEntry {
	return nil
}

// ActiveOf returns the active identifier record of one account.
func (r *LoginIdentifierRegistry) ActiveOf(accountID string) (IdentifierRecord, bool) {
	return IdentifierRecord{}, false
}

// SweepCooldowns drops the cooldown records that have expired.
func (r *LoginIdentifierRegistry) SweepCooldowns(tick int64) []CooldownRelease {
	return nil
}

// Snapshot exports identifiers, aliases and cooldowns.
func (r *LoginIdentifierRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (r *LoginIdentifierRegistry) Restore(data []byte) error {
	return errNotImplemented
}
