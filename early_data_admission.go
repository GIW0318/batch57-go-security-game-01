package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Credential states.
const (
	CredentialIssued   = "issued"
	CredentialConsumed = "consumed"
	CredentialRetired  = "retired"
)

// Connection states.
const (
	ConnectionHandshake   = "handshaking"
	ConnectionEstablished = "established"
	ConnectionClosed      = "closed"
)

// Admission states.
const (
	AdmissionAccepted  = "accepted"
	AdmissionCommitted = "committed"
	AdmissionDiscarded = "discarded"
)

// Admission rejection reasons.
const (
	ReasonParamMismatch = "param_mismatch"
	ReasonExpired       = "expired"
	ReasonOverLimit     = "over_limit"
)

// Error values reported by EarlyDataAdmission.
var (
	ErrInvalidCredential  = errors.New("invalid credential")
	ErrCredentialExists   = errors.New("credential already exists")
	ErrCredentialNotFound = errors.New("credential not found")
	ErrCredentialLimit    = errors.New("credential limit reached")
	ErrInvalidLifetime    = errors.New("credential lifetime outside the allowed range")
	ErrUnauthorized       = errors.New("transport parameters do not match")
	ErrCredentialExpired  = errors.New("credential expired")
	ErrCredentialConsumed = errors.New("credential already consumed")
	ErrCredentialRetired  = errors.New("credential retired")
	ErrEarlyDataLimit     = errors.New("early data byte limit exceeded")
	ErrInvalidData        = errors.New("invalid early data byte count")
	ErrInvalidConnection  = errors.New("invalid connection")
	ErrConnectionExists   = errors.New("connection already exists")
	ErrConnectionNotFound = errors.New("connection not found")
	ErrConnectionState    = errors.New("connection state does not allow the transition")
	ErrHandshakePending   = errors.New("handshake still pending on this connection")
	ErrConnectionLimit    = errors.New("connection limit reached")
	ErrBadSnapshot        = errors.New("malformed snapshot")
)

// AdmissionConfig carries the hard limits of the admission module.
type AdmissionConfig struct {
	MaxEarlyBytes  int
	MaxLifetime    time.Duration
	MaxCredentials int
	MaxConnections int
}

// Credential is one early data credential bound to transport parameters.
type Credential struct {
	ID          string
	Subject     string
	ParamDigest string
	State       string
	IssuedAt    time.Time
	ExpiresAt   time.Time
	Bytes       int
}

// Connection is one handshake in progress or finished.
type Connection struct {
	ID           string
	State        string
	CredentialID string
	Admission    string
	Bytes        int
	OpenedAt     time.Time
	ClosedAt     time.Time
}

// Admission is the outcome of one early data presentation.
type Admission struct {
	ConnectionID string
	CredentialID string
	Accepted     bool
	State        string
	Bytes        int
	Reason       string
}

// EarlyDataAdmission owns credentials, connections and early data admissions.
type EarlyDataAdmission struct {
	cfg AdmissionConfig
	now time.Time
	mu  sync.Mutex
}

// NewEarlyDataAdmission builds an empty module with the given limits.
func NewEarlyDataAdmission(cfg AdmissionConfig) *EarlyDataAdmission {
	return &EarlyDataAdmission{cfg: cfg}
}

// Config returns the limits the module was built with.
func (e *EarlyDataAdmission) Config() AdmissionConfig {
	return AdmissionConfig{}
}

// SetNow moves the clock used for expiry checks.
func (e *EarlyDataAdmission) SetNow(now time.Time) {
}

// IssueCredential issues one credential bound to a transport parameter digest.
func (e *EarlyDataAdmission) IssueCredential(credentialID, subject, paramDigest string, lifetime time.Duration) (Credential, error) {
	return Credential{}, errNotImplemented
}

// OpenConnection starts one handshake.
func (e *EarlyDataAdmission) OpenConnection(connectionID string) (Connection, error) {
	return Connection{}, errNotImplemented
}

// Present admits one early data batch on a handshaking connection.
func (e *EarlyDataAdmission) Present(connectionID, credentialID, paramDigest string, byteCount int) (Admission, error) {
	return Admission{}, errNotImplemented
}

// CompleteHandshake commits the accepted early data of one connection.
func (e *EarlyDataAdmission) CompleteHandshake(connectionID string) (Connection, error) {
	return Connection{}, errNotImplemented
}

// FailHandshake discards the early data of one connection.
func (e *EarlyDataAdmission) FailHandshake(connectionID string) (Connection, error) {
	return Connection{}, errNotImplemented
}

// RetireCredential retires one credential.
func (e *EarlyDataAdmission) RetireCredential(credentialID string) (Credential, error) {
	return Credential{}, errNotImplemented
}

// CredentialOf returns one credential record.
func (e *EarlyDataAdmission) CredentialOf(credentialID string) (Credential, bool) {
	return Credential{}, false
}

// ConnectionOf returns one connection record.
func (e *EarlyDataAdmission) ConnectionOf(connectionID string) (Connection, bool) {
	return Connection{}, false
}

// AdmissionOf returns the admission recorded on one connection.
func (e *EarlyDataAdmission) AdmissionOf(connectionID string) (Admission, bool) {
	return Admission{}, false
}

// Snapshot exports credentials, connections and admissions.
func (e *EarlyDataAdmission) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the module content from a snapshot.
func (e *EarlyDataAdmission) Restore(data []byte) error {
	return errNotImplemented
}
