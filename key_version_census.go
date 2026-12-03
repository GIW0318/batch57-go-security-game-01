package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidVersionID   = errors.New("invalid key version")
	ErrVersionExists      = errors.New("key version already exists")
	ErrVersionLimit       = errors.New("key version limit reached")
	ErrVersionNotFound    = errors.New("key version not found")
	ErrPhaseConflict      = errors.New("key version phase conflict")
	ErrVersionSealed      = errors.New("key version does not accept new references")
	ErrInvalidCiphertext  = errors.New("invalid ciphertext reference")
	ErrCiphertextExists   = errors.New("ciphertext already exists")
	ErrCiphertextNotFound = errors.New("ciphertext not found")
	ErrReferenceLimit     = errors.New("ciphertext reference limit reached")
	ErrRewrapNotFound     = errors.New("rewrap record not found")
	ErrRewrapExists       = errors.New("ciphertext already has a pending rewrap")
	ErrRetirementBlocked  = errors.New("retirement blocked by references")
	ErrCensusStale        = errors.New("census generation is stale")
	ErrBadSnapshot        = errors.New("malformed census snapshot")
)

// Key version phases.
const (
	PhaseActive            = "active"
	PhaseDecryptOnly       = "decrypt_only"
	PhasePendingRetirement = "pending_retirement"
	PhaseRetired           = "retired"
)

// Rewrap states.
const (
	RewrapPending   = "pending"
	RewrapConfirmed = "confirmed"
)

// Audit actions.
const (
	AuditRetirementRequested = "retirement_requested"
	AuditRetirementApproved  = "retirement_approved"
	AuditRetirementRejected  = "retirement_rejected"
)

// CensusConfig carries the hard limits of the census.
type CensusConfig struct {
	MaxVersions   int
	MaxReferences int
}

// KeyVersion is one key version and its phase bookkeeping.
type KeyVersion struct {
	ID                   string
	Phase                string
	References           int
	RetirementGeneration int64
}

// CiphertextRef is one ciphertext reference held by one key version.
type CiphertextRef struct {
	CiphertextID  string
	VersionID     string
	RewrappedFrom string
}

// CensusReport is the reference census of one key version at one generation.
type CensusReport struct {
	VersionID      string
	Generation     int64
	References     int
	Ciphertexts    []string
	PendingRewraps int
	RetireAllowed  bool
}

// RewrapRecord is one rewrap of a ciphertext from an old version to a new one.
type RewrapRecord struct {
	CiphertextID string
	FromVersion  string
	ToVersion    string
	State        string
	Generation   int64
}

// AuditEntry is one retirement decision.
type AuditEntry struct {
	VersionID  string
	Action     string
	Generation int64
	Allowed    bool
	Detail     string
}

// KeyVersionCensus tracks key versions, ciphertext references and rewrap
// migrations so that a version can only be retired on an empty census.
type KeyVersionCensus struct {
	mu sync.Mutex
}

// NewKeyVersionCensus builds an empty census with the given limits.
func NewKeyVersionCensus(cfg CensusConfig) *KeyVersionCensus {
	return &KeyVersionCensus{}
}

// Config returns the limits the census was built with.
func (c *KeyVersionCensus) Config() CensusConfig {
	return CensusConfig{}
}

// RegisterVersion adds one key version in the active phase.
func (c *KeyVersionCensus) RegisterVersion(versionID string) (KeyVersion, error) {
	return KeyVersion{}, errNotImplemented
}

// SetVersionPhase moves one active version into the decrypt-only phase.
func (c *KeyVersionCensus) SetVersionPhase(versionID, phase string) (KeyVersion, error) {
	return KeyVersion{}, errNotImplemented
}

// RegisterCiphertext adds one ciphertext reference under an active version.
func (c *KeyVersionCensus) RegisterCiphertext(ciphertextID, versionID string) (CiphertextRef, error) {
	return CiphertextRef{}, errNotImplemented
}

// Rewrap starts moving one ciphertext to a new version and keeps both references.
func (c *KeyVersionCensus) Rewrap(ciphertextID, newVersionID string) (RewrapRecord, error) {
	return RewrapRecord{}, errNotImplemented
}

// ConfirmRewrap drops the old reference of one completed rewrap.
func (c *KeyVersionCensus) ConfirmRewrap(ciphertextID string) (RewrapRecord, error) {
	return RewrapRecord{}, errNotImplemented
}

// Census reports the current reference census of one version.
func (c *KeyVersionCensus) Census(versionID string) (CensusReport, error) {
	return CensusReport{}, errNotImplemented
}

// RequestRetirement asks to retire one version with an empty census.
func (c *KeyVersionCensus) RequestRetirement(versionID string) (KeyVersion, error) {
	return KeyVersion{}, errNotImplemented
}

// Retire moves a pending version to retired when the census is still empty.
func (c *KeyVersionCensus) Retire(versionID string) (KeyVersion, error) {
	return KeyVersion{}, errNotImplemented
}

// Generation returns the current reference list generation.
func (c *KeyVersionCensus) Generation() int64 {
	return 0
}

// Version returns one key version record.
func (c *KeyVersionCensus) Version(versionID string) (KeyVersion, bool) {
	return KeyVersion{}, false
}

// References lists the ciphertext references of one version in identifier order.
func (c *KeyVersionCensus) References(versionID string) []CiphertextRef {
	return nil
}

// Audit lists retirement decisions in order.
func (c *KeyVersionCensus) Audit() []AuditEntry {
	return nil
}

// RewrapRecordOf returns the rewrap record of one ciphertext.
func (c *KeyVersionCensus) RewrapRecordOf(ciphertextID string) (RewrapRecord, bool) {
	return RewrapRecord{}, false
}

// Snapshot exports versions, references, rewraps and audit entries.
func (c *KeyVersionCensus) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (c *KeyVersionCensus) Restore(data []byte) error {
	return errNotImplemented
}
