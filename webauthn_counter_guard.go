package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidCredential   = errors.New("invalid passkey credential")
	ErrCredentialExists    = errors.New("passkey credential already exists")
	ErrCredentialNotFound  = errors.New("passkey credential not found")
	ErrCredentialSuspended = errors.New("passkey credential suspended")
	ErrCredentialRetired   = errors.New("passkey credential retired")
	ErrSubjectMismatch     = errors.New("assertion subject does not own credential")
	ErrSubjectLimit        = errors.New("per-subject credential limit reached")
	ErrCredentialLimit     = errors.New("credential limit reached")
	ErrCounterReplay       = errors.New("signature counter not greater than watermark")
	ErrCounterRegressed    = errors.New("signature counter regressed")
	ErrTickOrder           = errors.New("logical tick moved backwards")
	ErrBadSnapshot         = errors.New("malformed counter snapshot")
)

// Credential states.
const (
	CredentialActive    = "active"
	CredentialSuspended = "suspended"
	CredentialReplaced  = "replaced"
)

// Assertion decisions.
const (
	DecisionAccepted  = "accepted"
	DecisionSuspended = "suspended"
	DecisionRejected  = "rejected"
)

// Suspension reasons.
const (
	ReasonReplay    = "counter_replay"
	ReasonRegressed = "counter_regressed"
)

// CounterConfig carries the hard limits of the module.
type CounterConfig struct {
	MaxCredentials int
	MaxPerSubject  int
}

// PasskeyCredential is one registered passkey and its counter watermark.
type PasskeyCredential struct {
	CredentialID    string
	SubjectID       string
	State           string
	CounterCapable  bool
	Watermark       uint32
	SuspendedReason string
	ReplacedBy      string
	RetiredAt       int64
	CreatedAt       int64
}

// AssertionResult is the admission decision for one assertion counter.
type AssertionResult struct {
	CredentialID string
	Decision     string
	Counter      uint32
	Watermark    uint32
	Reason       string
}

// SignatureCounterGuard owns passkey credentials and their counter watermarks.
type SignatureCounterGuard struct {
	cfg   CounterConfig
	creds map[string]*PasskeyCredential
	now   int64
	mu    sync.Mutex
}

// NewSignatureCounterGuard builds an empty module with the given limits.
func NewSignatureCounterGuard(cfg CounterConfig) *SignatureCounterGuard {
	return &SignatureCounterGuard{cfg: cfg}
}

// Config returns the normalized limits.
func (g *SignatureCounterGuard) Config() CounterConfig {
	return CounterConfig{}
}

// SetTick moves the logical clock forward.
func (g *SignatureCounterGuard) SetTick(tick int64) error {
	return errNotImplemented
}

// RegisterCredential adds one active passkey credential for a subject.
func (g *SignatureCounterGuard) RegisterCredential(subjectID, credentialID string, counterCapable bool) (PasskeyCredential, error) {
	return PasskeyCredential{}, errNotImplemented
}

// SubmitAssertion admits one signature counter against the stored watermark.
func (g *SignatureCounterGuard) SubmitAssertion(subjectID, credentialID string, counter uint32) (AssertionResult, error) {
	return AssertionResult{}, errNotImplemented
}

// CredentialState returns one credential record.
func (g *SignatureCounterGuard) CredentialState(credentialID string) (PasskeyCredential, bool) {
	return PasskeyCredential{}, false
}

// SuspendCredential suspends one active credential with an explicit reason.
func (g *SignatureCounterGuard) SuspendCredential(credentialID, reason string) (PasskeyCredential, error) {
	return PasskeyCredential{}, errNotImplemented
}

// ReplaceCredential retires a credential and registers a fresh identity.
func (g *SignatureCounterGuard) ReplaceCredential(oldCredentialID, newCredentialID string) (PasskeyCredential, error) {
	return PasskeyCredential{}, errNotImplemented
}

// CredentialsBySubject lists all records of one subject in stable order.
func (g *SignatureCounterGuard) CredentialsBySubject(subjectID string) []PasskeyCredential {
	return nil
}

// SweepRetired drops replaced records retired at or before the given tick.
func (g *SignatureCounterGuard) SweepRetired(upToTick int64) int {
	return 0
}

// ActiveCount returns the number of active credentials.
func (g *SignatureCounterGuard) ActiveCount() int {
	return 0
}

// Snapshot exports every credential record with its watermark and state.
func (g *SignatureCounterGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (g *SignatureCounterGuard) Restore(data []byte) error {
	return errNotImplemented
}
