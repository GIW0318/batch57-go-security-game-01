package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidConfig   = errors.New("invalid fence config")
	ErrInvalidAccount  = errors.New("invalid account")
	ErrAccountExists   = errors.New("account already registered")
	ErrAccountLimit    = errors.New("account limit reached")
	ErrAccountNotFound = errors.New("account not found")
	ErrInvalidSession  = errors.New("invalid session")
	ErrSessionExists   = errors.New("session already registered")
	ErrSessionLimit    = errors.New("session limit reached")
	ErrSessionNotFound = errors.New("session not found")
	ErrSessionRevoked  = errors.New("session revoked")
	ErrInvalidChange   = errors.New("invalid credential change")
	ErrChangeConflict  = errors.New("credential change belongs to another account")
	ErrInvalidWrite    = errors.New("invalid write id")
	ErrWriteExists     = errors.New("write already recorded")
	ErrWriteNotFound   = errors.New("write not found")
	ErrWriteState      = errors.New("write state conflict")
	ErrEpochStale      = errors.New("session epoch is stale")
	ErrWriteLimit      = errors.New("write record limit reached")
	ErrBadSnapshot     = errors.New("malformed fence snapshot")
)

// Session states.
const (
	SessionWritable = "writable"
	SessionReadOnly = "read_only"
	SessionRevoked  = "revoked"
)

// Write states.
const (
	WriteAccepted  = "accepted"
	WriteCommitted = "committed"
	WriteRejected  = "rejected"
)

// Access decision codes.
const (
	AccessCodeOK         = "ok"
	AccessCodeReadOnly   = "read_only"
	AccessCodeEpochStale = "epoch_stale"
)

// FenceConfig carries the hard limits of the fence.
type FenceConfig struct {
	MaxAccounts           int
	MaxSessionsPerAccount int
	MaxWrites             int
}

// AccountState is one account and its current credential epoch.
type AccountState struct {
	ID           string
	Epoch        int64
	ChangeCount  int
	LastChangeID string
}

// SessionRecord is one session pinned to the epoch it was created in.
type SessionRecord struct {
	ID        string
	AccountID string
	Epoch     int64
	State     string
}

// ChangeResult is the outcome of one credential change.
type ChangeResult struct {
	AccountID       string
	ChangeID        string
	PreviousEpoch   int64
	Epoch           int64
	SessionsQuieted int
	AppliedAt       int64
}

// AccessDecision is the read or write verdict for one session.
type AccessDecision struct {
	SessionID    string
	AccountID    string
	SessionEpoch int64
	AccountEpoch int64
	Allowed      bool
	ReadOnly     bool
	Code         string
}

// WriteRecord is one write received from a session.
type WriteRecord struct {
	ID           string
	SessionID    string
	AccountID    string
	Epoch        int64
	State        string
	ReceivedAt   int64
	CommittedAt  int64
	RejectReason string
}

// CredentialChangeFence makes every credential change advance the account
// epoch and turns older sessions read-only without interrupting reads or
// already accepted writes.
type CredentialChangeFence struct {
	cfg      FenceConfig
	now      int64
	accounts map[string]*AccountState
	sessions map[string]*SessionRecord
	writes   map[string]*WriteRecord
	changes  map[string]ChangeResult
	mu       sync.Mutex
}

// NewCredentialChangeFence builds the fence with the given limits.
func NewCredentialChangeFence(cfg FenceConfig) (*CredentialChangeFence, error) {
	return &CredentialChangeFence{cfg: cfg}, nil
}

// Config returns the limits the fence was built with.
func (f *CredentialChangeFence) Config() FenceConfig {
	return f.cfg
}

// SetNow moves the logical tick used for change and write stamps.
func (f *CredentialChangeFence) SetNow(tick int64) {
	f.now = tick
}

// RegisterAccount adds one account at epoch one.
func (f *CredentialChangeFence) RegisterAccount(accountID string) (AccountState, error) {
	return AccountState{}, errNotImplemented
}

// RegisterSession pins a new session to the account's current epoch.
func (f *CredentialChangeFence) RegisterSession(sessionID, accountID string) (SessionRecord, error) {
	return SessionRecord{}, errNotImplemented
}

// ChangeCredential advances the account epoch once per change id.
func (f *CredentialChangeFence) ChangeCredential(accountID, changeID string) (ChangeResult, error) {
	return ChangeResult{}, errNotImplemented
}

// CheckAccess returns the read or write verdict for one session.
func (f *CredentialChangeFence) CheckAccess(sessionID string, write bool) (AccessDecision, error) {
	return AccessDecision{}, errNotImplemented
}

// BeginWrite receives one write from a session at its current epoch.
func (f *CredentialChangeFence) BeginWrite(writeID, sessionID string) (WriteRecord, error) {
	return WriteRecord{}, errNotImplemented
}

// CommitWrite completes a previously accepted write.
func (f *CredentialChangeFence) CommitWrite(writeID string) (WriteRecord, error) {
	return WriteRecord{}, errNotImplemented
}

// RejectWrite rejects a previously accepted write.
func (f *CredentialChangeFence) RejectWrite(writeID, reason string) (WriteRecord, error) {
	return WriteRecord{}, errNotImplemented
}

// RevokeSession revokes one session permanently.
func (f *CredentialChangeFence) RevokeSession(sessionID string) (SessionRecord, error) {
	return SessionRecord{}, errNotImplemented
}

// AccountStateOf returns one account record.
func (f *CredentialChangeFence) AccountStateOf(accountID string) (AccountState, bool) {
	return AccountState{}, false
}

// SessionStateOf returns one session record.
func (f *CredentialChangeFence) SessionStateOf(sessionID string) (SessionRecord, bool) {
	return SessionRecord{}, false
}

// WriteStateOf returns one write record.
func (f *CredentialChangeFence) WriteStateOf(writeID string) (WriteRecord, bool) {
	return WriteRecord{}, false
}

// Snapshot exports accounts, sessions, writes and applied changes.
func (f *CredentialChangeFence) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (f *CredentialChangeFence) Restore(data []byte) error {
	return errNotImplemented
}
