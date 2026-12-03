package task

import (
	"encoding/json"
	"errors"
	"strings"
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
	cfg           FenceConfig
	now           int64
	accounts      map[string]*AccountState
	sessions      map[string]*SessionRecord
	sessionCounts map[string]int
	writes        map[string]*WriteRecord
	changes       map[string]ChangeResult
	mu            sync.Mutex
}

// NewCredentialChangeFence builds the fence with the given limits.
func NewCredentialChangeFence(cfg FenceConfig) (*CredentialChangeFence, error) {
	if !validFenceConfig(cfg) {
		return nil, ErrInvalidConfig
	}
	return &CredentialChangeFence{
		cfg:           cfg,
		accounts:      make(map[string]*AccountState),
		sessions:      make(map[string]*SessionRecord),
		sessionCounts: make(map[string]int),
		writes:        make(map[string]*WriteRecord),
		changes:       make(map[string]ChangeResult),
	}, nil
}

// Config returns the limits the fence was built with.
func (f *CredentialChangeFence) Config() FenceConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

// SetNow moves the logical tick used for change and write stamps.
func (f *CredentialChangeFence) SetNow(tick int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = tick
}

// RegisterAccount adds one account at epoch one.
func (f *CredentialChangeFence) RegisterAccount(accountID string) (AccountState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if isBlank(accountID) {
		return AccountState{}, ErrInvalidAccount
	}
	if _, ok := f.accounts[accountID]; ok {
		return AccountState{}, ErrAccountExists
	}
	if len(f.accounts) >= f.cfg.MaxAccounts {
		return AccountState{}, ErrAccountLimit
	}

	account := &AccountState{ID: accountID, Epoch: 1}
	f.accounts[accountID] = account
	return *account, nil
}

// RegisterSession pins a new session to the account's current epoch.
func (f *CredentialChangeFence) RegisterSession(sessionID, accountID string) (SessionRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if isBlank(sessionID) {
		return SessionRecord{}, ErrInvalidSession
	}
	if _, ok := f.sessions[sessionID]; ok {
		return SessionRecord{}, ErrSessionExists
	}
	account, ok := f.accounts[accountID]
	if !ok {
		return SessionRecord{}, ErrAccountNotFound
	}
	if f.sessionCounts[accountID] >= f.cfg.MaxSessionsPerAccount {
		return SessionRecord{}, ErrSessionLimit
	}

	session := &SessionRecord{
		ID:        sessionID,
		AccountID: accountID,
		Epoch:     account.Epoch,
		State:     SessionWritable,
	}
	f.sessions[sessionID] = session
	f.sessionCounts[accountID]++
	return *session, nil
}

// ChangeCredential advances the account epoch once per change id.
func (f *CredentialChangeFence) ChangeCredential(accountID, changeID string) (ChangeResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if isBlank(changeID) {
		return ChangeResult{}, ErrInvalidChange
	}
	account, ok := f.accounts[accountID]
	if !ok {
		return ChangeResult{}, ErrAccountNotFound
	}
	if applied, ok := f.changes[changeID]; ok {
		if applied.AccountID != accountID {
			return ChangeResult{}, ErrChangeConflict
		}
		return applied, nil
	}

	previousEpoch := account.Epoch
	nextEpoch := previousEpoch + 1
	quieted := 0
	for _, session := range f.sessions {
		if session.AccountID != accountID || session.Epoch >= nextEpoch {
			continue
		}
		if session.State == SessionWritable {
			session.State = SessionReadOnly
			quieted++
		}
	}

	account.Epoch = nextEpoch
	account.ChangeCount++
	account.LastChangeID = changeID
	result := ChangeResult{
		AccountID:       accountID,
		ChangeID:        changeID,
		PreviousEpoch:   previousEpoch,
		Epoch:           nextEpoch,
		SessionsQuieted: quieted,
		AppliedAt:       f.now,
	}
	f.changes[changeID] = result
	return result, nil
}

// CheckAccess returns the read or write verdict for one session.
func (f *CredentialChangeFence) CheckAccess(sessionID string, write bool) (AccessDecision, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	session, ok := f.sessions[sessionID]
	if !ok {
		return AccessDecision{}, ErrSessionNotFound
	}
	if session.State == SessionRevoked {
		return AccessDecision{}, ErrSessionRevoked
	}
	account, ok := f.accounts[session.AccountID]
	if !ok {
		return AccessDecision{}, ErrAccountNotFound
	}

	decision := AccessDecision{
		SessionID:    session.ID,
		AccountID:    session.AccountID,
		SessionEpoch: session.Epoch,
		AccountEpoch: account.Epoch,
	}
	stale := session.Epoch != account.Epoch
	readOnly := session.State == SessionReadOnly || stale

	if !write {
		decision.Allowed = true
		decision.ReadOnly = readOnly
		if readOnly {
			decision.Code = AccessCodeReadOnly
		} else {
			decision.Code = AccessCodeOK
		}
		return decision, nil
	}

	decision.ReadOnly = readOnly
	if stale {
		decision.Allowed = false
		decision.Code = AccessCodeEpochStale
		return decision, nil
	}
	if session.State != SessionWritable {
		decision.Allowed = false
		decision.Code = AccessCodeReadOnly
		return decision, nil
	}
	decision.Allowed = true
	decision.Code = AccessCodeOK
	return decision, nil
}

// BeginWrite receives one write from a session at its current epoch.
func (f *CredentialChangeFence) BeginWrite(writeID, sessionID string) (WriteRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if isBlank(writeID) {
		return WriteRecord{}, ErrInvalidWrite
	}
	session, ok := f.sessions[sessionID]
	if !ok {
		return WriteRecord{}, ErrSessionNotFound
	}
	if session.State == SessionRevoked {
		return WriteRecord{}, ErrSessionRevoked
	}
	account, ok := f.accounts[session.AccountID]
	if !ok {
		return WriteRecord{}, ErrAccountNotFound
	}
	if session.State != SessionWritable || session.Epoch != account.Epoch {
		return WriteRecord{}, ErrEpochStale
	}
	if _, ok := f.writes[writeID]; ok {
		return WriteRecord{}, ErrWriteExists
	}
	if len(f.writes) >= f.cfg.MaxWrites {
		return WriteRecord{}, ErrWriteLimit
	}

	write := &WriteRecord{
		ID:         writeID,
		SessionID:  session.ID,
		AccountID:  session.AccountID,
		Epoch:      session.Epoch,
		State:      WriteAccepted,
		ReceivedAt: f.now,
	}
	f.writes[writeID] = write
	return *write, nil
}

// CommitWrite completes a previously accepted write.
func (f *CredentialChangeFence) CommitWrite(writeID string) (WriteRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	write, ok := f.writes[writeID]
	if !ok {
		return WriteRecord{}, ErrWriteNotFound
	}
	switch write.State {
	case WriteCommitted:
		return *write, nil
	case WriteRejected:
		return WriteRecord{}, ErrWriteState
	case WriteAccepted:
		write.State = WriteCommitted
		write.CommittedAt = f.now
		return *write, nil
	default:
		return WriteRecord{}, ErrWriteState
	}
}

// RejectWrite rejects a previously accepted write.
func (f *CredentialChangeFence) RejectWrite(writeID, reason string) (WriteRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	write, ok := f.writes[writeID]
	if !ok {
		return WriteRecord{}, ErrWriteNotFound
	}
	switch write.State {
	case WriteRejected:
		return *write, nil
	case WriteCommitted:
		return WriteRecord{}, ErrWriteState
	case WriteAccepted:
		write.State = WriteRejected
		write.RejectReason = reason
		return *write, nil
	default:
		return WriteRecord{}, ErrWriteState
	}
}

// RevokeSession revokes one session permanently.
func (f *CredentialChangeFence) RevokeSession(sessionID string) (SessionRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	session, ok := f.sessions[sessionID]
	if !ok {
		return SessionRecord{}, ErrSessionNotFound
	}
	session.State = SessionRevoked
	return *session, nil
}

// AccountStateOf returns one account record.
func (f *CredentialChangeFence) AccountStateOf(accountID string) (AccountState, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	account, ok := f.accounts[accountID]
	if !ok {
		return AccountState{}, false
	}
	return *account, true
}

// SessionStateOf returns one session record.
func (f *CredentialChangeFence) SessionStateOf(sessionID string) (SessionRecord, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	session, ok := f.sessions[sessionID]
	if !ok {
		return SessionRecord{}, false
	}
	return *session, true
}

// WriteStateOf returns one write record.
func (f *CredentialChangeFence) WriteStateOf(writeID string) (WriteRecord, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	write, ok := f.writes[writeID]
	if !ok {
		return WriteRecord{}, false
	}
	return *write, true
}

// Snapshot exports accounts, sessions, writes and applied changes.
func (f *CredentialChangeFence) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	snapshot := fenceSnapshot{
		Version:  snapshotVersion,
		Now:      f.now,
		Accounts: make(map[string]AccountState, len(f.accounts)),
		Sessions: make(map[string]SessionRecord, len(f.sessions)),
		Writes:   make(map[string]WriteRecord, len(f.writes)),
		Changes:  make(map[string]ChangeResult, len(f.changes)),
	}
	for id, account := range f.accounts {
		snapshot.Accounts[id] = *account
	}
	for id, session := range f.sessions {
		snapshot.Sessions[id] = *session
	}
	for id, write := range f.writes {
		snapshot.Writes[id] = *write
	}
	for id, change := range f.changes {
		snapshot.Changes[id] = change
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (f *CredentialChangeFence) Restore(data []byte) error {
	var snapshot fenceSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	state, err := buildFenceState(snapshot, f.cfg)
	if err != nil {
		return ErrBadSnapshot
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = state.now
	f.accounts = state.accounts
	f.sessions = state.sessions
	f.sessionCounts = state.sessionCounts
	f.writes = state.writes
	f.changes = state.changes
	return nil
}

const snapshotVersion = 1

type fenceSnapshot struct {
	Version  int                      `json:"version"`
	Now      int64                    `json:"now"`
	Accounts map[string]AccountState  `json:"accounts"`
	Sessions map[string]SessionRecord `json:"sessions"`
	Writes   map[string]WriteRecord   `json:"writes"`
	Changes  map[string]ChangeResult  `json:"changes"`
}

type fenceState struct {
	now           int64
	accounts      map[string]*AccountState
	sessions      map[string]*SessionRecord
	sessionCounts map[string]int
	writes        map[string]*WriteRecord
	changes       map[string]ChangeResult
}

func validFenceConfig(cfg FenceConfig) bool {
	return cfg.MaxAccounts > 0 && cfg.MaxSessionsPerAccount > 0 && cfg.MaxWrites > 0
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validSessionState(state string) bool {
	return state == SessionWritable || state == SessionReadOnly || state == SessionRevoked
}

func validWriteState(state string) bool {
	return state == WriteAccepted || state == WriteCommitted || state == WriteRejected
}

func buildFenceState(snapshot fenceSnapshot, cfg FenceConfig) (*fenceState, error) {
	if snapshot.Version != snapshotVersion || !validFenceConfig(cfg) {
		return nil, ErrBadSnapshot
	}
	if snapshot.Accounts == nil || snapshot.Sessions == nil || snapshot.Writes == nil || snapshot.Changes == nil {
		return nil, ErrBadSnapshot
	}
	if len(snapshot.Accounts) > cfg.MaxAccounts || len(snapshot.Writes) > cfg.MaxWrites {
		return nil, ErrBadSnapshot
	}

	state := &fenceState{
		now:           snapshot.Now,
		accounts:      make(map[string]*AccountState, len(snapshot.Accounts)),
		sessions:      make(map[string]*SessionRecord, len(snapshot.Sessions)),
		sessionCounts: make(map[string]int, len(snapshot.Accounts)),
		writes:        make(map[string]*WriteRecord, len(snapshot.Writes)),
		changes:       make(map[string]ChangeResult, len(snapshot.Changes)),
	}

	for id, raw := range snapshot.Accounts {
		if isBlank(id) || raw.ID != id || raw.Epoch < 1 || raw.ChangeCount < 0 {
			return nil, ErrBadSnapshot
		}
		if raw.Epoch != 1+int64(raw.ChangeCount) {
			return nil, ErrBadSnapshot
		}
		if raw.ChangeCount == 0 && raw.LastChangeID != "" {
			return nil, ErrBadSnapshot
		}
		if raw.ChangeCount > 0 && isBlank(raw.LastChangeID) {
			return nil, ErrBadSnapshot
		}
		account := raw
		state.accounts[id] = &account
	}

	for id, raw := range snapshot.Sessions {
		if isBlank(id) || raw.ID != id || isBlank(raw.AccountID) || !validSessionState(raw.State) {
			return nil, ErrBadSnapshot
		}
		account, ok := state.accounts[raw.AccountID]
		if !ok || raw.Epoch < 1 || raw.Epoch > account.Epoch {
			return nil, ErrBadSnapshot
		}
		switch raw.State {
		case SessionWritable:
			if raw.Epoch != account.Epoch {
				return nil, ErrBadSnapshot
			}
		case SessionReadOnly:
			if raw.Epoch >= account.Epoch {
				return nil, ErrBadSnapshot
			}
		}
		state.sessionCounts[raw.AccountID]++
		if state.sessionCounts[raw.AccountID] > cfg.MaxSessionsPerAccount {
			return nil, ErrBadSnapshot
		}
		session := raw
		state.sessions[id] = &session
	}

	for id, raw := range snapshot.Writes {
		if isBlank(id) || raw.ID != id || !validWriteState(raw.State) {
			return nil, ErrBadSnapshot
		}
		session, ok := state.sessions[raw.SessionID]
		if !ok || raw.AccountID != session.AccountID || raw.Epoch != session.Epoch {
			return nil, ErrBadSnapshot
		}
		switch raw.State {
		case WriteAccepted:
			if raw.CommittedAt != 0 || raw.RejectReason != "" {
				return nil, ErrBadSnapshot
			}
		case WriteCommitted:
			if raw.RejectReason != "" {
				return nil, ErrBadSnapshot
			}
		case WriteRejected:
			if raw.CommittedAt != 0 {
				return nil, ErrBadSnapshot
			}
		}
		write := raw
		state.writes[id] = &write
	}

	changesByAccountEpoch := make(map[string]map[int64]string, len(snapshot.Accounts))
	for id, raw := range snapshot.Changes {
		if isBlank(id) || raw.ChangeID != id || isBlank(raw.AccountID) || raw.PreviousEpoch < 1 || raw.Epoch != raw.PreviousEpoch+1 || raw.SessionsQuieted < 0 {
			return nil, ErrBadSnapshot
		}
		account, ok := state.accounts[raw.AccountID]
		if !ok || raw.Epoch > account.Epoch {
			return nil, ErrBadSnapshot
		}
		byEpoch := changesByAccountEpoch[raw.AccountID]
		if byEpoch == nil {
			byEpoch = make(map[int64]string)
			changesByAccountEpoch[raw.AccountID] = byEpoch
		}
		if _, exists := byEpoch[raw.Epoch]; exists {
			return nil, ErrBadSnapshot
		}
		byEpoch[raw.Epoch] = id
		state.changes[id] = raw
	}

	for id, account := range state.accounts {
		byEpoch := changesByAccountEpoch[id]
		if len(byEpoch) != account.ChangeCount {
			return nil, ErrBadSnapshot
		}
		for epoch := int64(2); epoch <= account.Epoch; epoch++ {
			if _, ok := byEpoch[epoch]; !ok {
				return nil, ErrBadSnapshot
			}
		}
		if account.ChangeCount > 0 {
			last, ok := state.changes[account.LastChangeID]
			if !ok || last.AccountID != id || last.Epoch != account.Epoch {
				return nil, ErrBadSnapshot
			}
		}
	}

	return state, nil
}
