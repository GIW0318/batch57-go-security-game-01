package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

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
	ID          string    `json:"id"`
	Subject     string    `json:"subject"`
	ParamDigest string    `json:"param_digest"`
	State       string    `json:"state"`
	IssuedAt    time.Time `json:"issued_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	Bytes       int       `json:"bytes"`
}

// Connection is one handshake in progress or finished.
type Connection struct {
	ID           string    `json:"id"`
	State        string    `json:"state"`
	CredentialID string    `json:"credential_id"`
	Admission    string    `json:"admission"`
	Bytes        int       `json:"bytes"`
	OpenedAt     time.Time `json:"opened_at"`
	ClosedAt     time.Time `json:"closed_at"`
}

// Admission is the outcome of one early data presentation.
type Admission struct {
	ConnectionID string `json:"connection_id"`
	CredentialID string `json:"credential_id"`
	Accepted     bool   `json:"accepted"`
	State        string `json:"state"`
	Bytes        int    `json:"bytes"`
	Reason       string `json:"reason"`
}

// EarlyDataAdmission owns credentials, connections and early data admissions.
type EarlyDataAdmission struct {
	cfg         AdmissionConfig
	now         time.Time
	mu          sync.Mutex
	credentials map[string]*Credential
	connections map[string]*Connection
	admissions  map[string]*Admission
}

// NewEarlyDataAdmission builds an empty module with the given limits.
func NewEarlyDataAdmission(cfg AdmissionConfig) *EarlyDataAdmission {
	return &EarlyDataAdmission{
		cfg:         cfg,
		now:         time.Now(),
		credentials: make(map[string]*Credential),
		connections: make(map[string]*Connection),
		admissions:  make(map[string]*Admission),
	}
}

// Config returns the limits the module was built with.
func (e *EarlyDataAdmission) Config() AdmissionConfig {
	return e.cfg
}

// SetNow moves the clock used for expiry checks.
func (e *EarlyDataAdmission) SetNow(now time.Time) {
	e.mu.Lock()
	e.now = now
	e.mu.Unlock()
}

// IssueCredential issues one credential bound to a transport parameter digest.
func (e *EarlyDataAdmission) IssueCredential(credentialID, subject, paramDigest string, lifetime time.Duration) (Credential, error) {
	if isBlank(credentialID) || isBlank(subject) || isBlank(paramDigest) {
		return Credential{}, ErrInvalidCredential
	}
	if lifetime <= 0 || lifetime > e.cfg.MaxLifetime {
		return Credential{}, ErrInvalidLifetime
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if _, ok := e.credentials[credentialID]; ok {
		return Credential{}, ErrCredentialExists
	}
	if len(e.credentials) >= e.cfg.MaxCredentials {
		return Credential{}, ErrCredentialLimit
	}

	issuedAt := e.now
	credential := &Credential{
		ID:          credentialID,
		Subject:     subject,
		ParamDigest: paramDigest,
		State:       CredentialIssued,
		IssuedAt:    issuedAt,
		ExpiresAt:   issuedAt.Add(lifetime),
	}
	e.credentials[credentialID] = credential
	return *credential, nil
}

// OpenConnection starts one handshake.
func (e *EarlyDataAdmission) OpenConnection(connectionID string) (Connection, error) {
	if isBlank(connectionID) {
		return Connection{}, ErrInvalidConnection
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if _, ok := e.connections[connectionID]; ok {
		return Connection{}, ErrConnectionExists
	}
	if len(e.connections) >= e.cfg.MaxConnections {
		return Connection{}, ErrConnectionLimit
	}

	connection := &Connection{
		ID:       connectionID,
		State:    ConnectionHandshake,
		OpenedAt: e.now,
	}
	e.connections[connectionID] = connection
	return *connection, nil
}

// Present admits one early data batch on a handshaking connection.
func (e *EarlyDataAdmission) Present(connectionID, credentialID, paramDigest string, byteCount int) (Admission, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	connection, ok := e.connections[connectionID]
	if !ok {
		return Admission{}, ErrConnectionNotFound
	}
	if connection.State != ConnectionHandshake {
		return Admission{}, ErrConnectionState
	}
	if byteCount <= 0 {
		return Admission{}, ErrInvalidData
	}

	credential, ok := e.credentials[credentialID]
	if !ok {
		return Admission{}, ErrCredentialNotFound
	}
	if credential.State == CredentialRetired {
		return Admission{}, ErrCredentialRetired
	}
	if credential.State == CredentialConsumed {
		return Admission{}, ErrCredentialConsumed
	}
	if credential.ParamDigest != paramDigest {
		return Admission{}, ErrUnauthorized
	}
	if !e.now.Before(credential.ExpiresAt) {
		return Admission{}, ErrCredentialExpired
	}
	if connection.Admission != "" {
		return Admission{}, ErrHandshakePending
	}

	// Consumption, admission recording and byte accounting happen in one
	// critical section so a credential can only ever be accepted once.
	credential.State = CredentialConsumed

	if byteCount > e.cfg.MaxEarlyBytes {
		credential.Bytes = 0
		connection.CredentialID = credentialID
		connection.Admission = AdmissionDiscarded
		connection.Bytes = 0
		admission := &Admission{
			ConnectionID: connectionID,
			CredentialID: credentialID,
			Accepted:     false,
			State:        AdmissionDiscarded,
			Bytes:        0,
			Reason:       ReasonOverLimit,
		}
		e.admissions[connectionID] = admission
		return *admission, ErrEarlyDataLimit
	}

	credential.Bytes = byteCount
	connection.CredentialID = credentialID
	connection.Admission = AdmissionAccepted
	connection.Bytes = byteCount
	admission := &Admission{
		ConnectionID: connectionID,
		CredentialID: credentialID,
		Accepted:     true,
		State:        AdmissionAccepted,
		Bytes:        byteCount,
	}
	e.admissions[connectionID] = admission
	return *admission, nil
}

// CompleteHandshake commits the accepted early data of one connection.
func (e *EarlyDataAdmission) CompleteHandshake(connectionID string) (Connection, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	connection, ok := e.connections[connectionID]
	if !ok {
		return Connection{}, ErrConnectionNotFound
	}
	if connection.State != ConnectionHandshake {
		return Connection{}, ErrConnectionState
	}

	connection.State = ConnectionEstablished
	if admission, ok := e.admissions[connectionID]; ok && admission.State == AdmissionAccepted {
		admission.State = AdmissionCommitted
		connection.Admission = AdmissionCommitted
	}
	return *connection, nil
}

// FailHandshake discards the early data of one connection.
func (e *EarlyDataAdmission) FailHandshake(connectionID string) (Connection, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	connection, ok := e.connections[connectionID]
	if !ok {
		return Connection{}, ErrConnectionNotFound
	}
	if connection.State != ConnectionHandshake {
		return Connection{}, ErrConnectionState
	}

	connection.State = ConnectionClosed
	connection.ClosedAt = e.now
	if admission, ok := e.admissions[connectionID]; ok {
		admission.State = AdmissionDiscarded
		admission.Accepted = false
		admission.Bytes = 0
		connection.Admission = AdmissionDiscarded
		connection.Bytes = 0
	}
	return *connection, nil
}

// RetireCredential retires one credential.
func (e *EarlyDataAdmission) RetireCredential(credentialID string) (Credential, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	credential, ok := e.credentials[credentialID]
	if !ok {
		return Credential{}, ErrCredentialNotFound
	}
	credential.State = CredentialRetired
	return *credential, nil
}

// CredentialOf returns one credential record.
func (e *EarlyDataAdmission) CredentialOf(credentialID string) (Credential, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	credential, ok := e.credentials[credentialID]
	if !ok {
		return Credential{}, false
	}
	return *credential, true
}

// ConnectionOf returns one connection record.
func (e *EarlyDataAdmission) ConnectionOf(connectionID string) (Connection, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	connection, ok := e.connections[connectionID]
	if !ok {
		return Connection{}, false
	}
	return *connection, true
}

// AdmissionOf returns the admission recorded on one connection.
func (e *EarlyDataAdmission) AdmissionOf(connectionID string) (Admission, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	admission, ok := e.admissions[connectionID]
	if !ok {
		return Admission{}, false
	}
	return *admission, true
}

const snapshotVersion = 1

type snapshotState struct {
	Version     int          `json:"version"`
	Credentials []Credential `json:"credentials"`
	Connections []Connection `json:"connections"`
	Admissions  []Admission  `json:"admissions"`
}

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

// Snapshot exports credentials, connections and admissions.
func (e *EarlyDataAdmission) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	state := snapshotState{
		Version:     snapshotVersion,
		Credentials: make([]Credential, 0, len(e.credentials)),
		Connections: make([]Connection, 0, len(e.connections)),
		Admissions:  make([]Admission, 0, len(e.admissions)),
	}
	for _, credential := range e.credentials {
		state.Credentials = append(state.Credentials, *credential)
	}
	for _, connection := range e.connections {
		state.Connections = append(state.Connections, *connection)
	}
	for _, admission := range e.admissions {
		state.Admissions = append(state.Admissions, *admission)
	}
	sort.Slice(state.Credentials, func(i, j int) bool {
		return state.Credentials[i].ID < state.Credentials[j].ID
	})
	sort.Slice(state.Connections, func(i, j int) bool {
		return state.Connections[i].ID < state.Connections[j].ID
	})
	sort.Slice(state.Admissions, func(i, j int) bool {
		return state.Admissions[i].ConnectionID < state.Admissions[j].ConnectionID
	})

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  payload,
	}
	return json.Marshal(envelope)
}

// Restore replaces the module content from a snapshot.
func (e *EarlyDataAdmission) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	digest, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(digest) != sha256.Size {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if subtle.ConstantTimeCompare(digest, sum[:]) != 1 {
		return ErrBadSnapshot
	}

	var state snapshotState
	decoder := json.NewDecoder(bytes.NewReader(envelope.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if state.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	credentials, err := restoreCredentials(state.Credentials)
	if err != nil {
		return ErrBadSnapshot
	}
	connections, err := restoreConnections(state.Connections)
	if err != nil {
		return ErrBadSnapshot
	}
	admissions, err := restoreAdmissions(state.Admissions)
	if err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshotLinks(credentials, connections, admissions); err != nil {
		return ErrBadSnapshot
	}

	// All parsing and validation happened against temporary state, so a bad
	// payload never disturbs the live module.
	e.mu.Lock()
	e.credentials = credentials
	e.connections = connections
	e.admissions = admissions
	e.mu.Unlock()
	return nil
}

func restoreCredentials(records []Credential) (map[string]*Credential, error) {
	result := make(map[string]*Credential, len(records))
	for _, record := range records {
		if isBlank(record.ID) || isBlank(record.Subject) || isBlank(record.ParamDigest) {
			return nil, ErrBadSnapshot
		}
		if record.State != CredentialIssued && record.State != CredentialConsumed && record.State != CredentialRetired {
			return nil, ErrBadSnapshot
		}
		if record.Bytes < 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := result[record.ID]; exists {
			return nil, ErrBadSnapshot
		}
		cloned := record
		result[record.ID] = &cloned
	}
	return result, nil
}

func restoreConnections(records []Connection) (map[string]*Connection, error) {
	result := make(map[string]*Connection, len(records))
	for _, record := range records {
		if isBlank(record.ID) {
			return nil, ErrBadSnapshot
		}
		switch record.State {
		case ConnectionHandshake, ConnectionEstablished, ConnectionClosed:
		default:
			return nil, ErrBadSnapshot
		}
		switch record.Admission {
		case "", AdmissionAccepted, AdmissionCommitted, AdmissionDiscarded:
		default:
			return nil, ErrBadSnapshot
		}
		if record.Bytes < 0 {
			return nil, ErrBadSnapshot
		}
		if record.Admission != "" && isBlank(record.CredentialID) {
			return nil, ErrBadSnapshot
		}
		if _, exists := result[record.ID]; exists {
			return nil, ErrBadSnapshot
		}
		cloned := record
		result[record.ID] = &cloned
	}
	return result, nil
}

func restoreAdmissions(records []Admission) (map[string]*Admission, error) {
	result := make(map[string]*Admission, len(records))
	for _, record := range records {
		if isBlank(record.ConnectionID) || isBlank(record.CredentialID) {
			return nil, ErrBadSnapshot
		}
		switch record.State {
		case AdmissionAccepted, AdmissionCommitted, AdmissionDiscarded:
		default:
			return nil, ErrBadSnapshot
		}
		if record.Bytes < 0 {
			return nil, ErrBadSnapshot
		}
		if record.State != AdmissionDiscarded && !record.Accepted {
			return nil, ErrBadSnapshot
		}
		if record.State == AdmissionDiscarded && record.Accepted {
			return nil, ErrBadSnapshot
		}
		if _, exists := result[record.ConnectionID]; exists {
			return nil, ErrBadSnapshot
		}
		cloned := record
		result[record.ConnectionID] = &cloned
	}
	return result, nil
}

func validateSnapshotLinks(credentials map[string]*Credential, connections map[string]*Connection, admissions map[string]*Admission) error {
	for connectionID, connection := range connections {
		admission, hasAdmission := admissions[connectionID]
		if connection.Admission == "" {
			if hasAdmission {
				return ErrBadSnapshot
			}
			continue
		}
		if !hasAdmission || admission.State != connection.Admission {
			return ErrBadSnapshot
		}
		if admission.CredentialID != connection.CredentialID || admission.Bytes != connection.Bytes {
			return ErrBadSnapshot
		}
		if _, ok := credentials[admission.CredentialID]; !ok {
			return ErrBadSnapshot
		}
		switch connection.State {
		case ConnectionHandshake:
			if admission.State == AdmissionCommitted {
				return ErrBadSnapshot
			}
		case ConnectionEstablished:
			if admission.State == AdmissionAccepted {
				return ErrBadSnapshot
			}
		case ConnectionClosed:
			if admission.State != AdmissionDiscarded {
				return ErrBadSnapshot
			}
		}
	}
	for connectionID := range admissions {
		if _, ok := connections[connectionID]; !ok {
			return ErrBadSnapshot
		}
	}
	return nil
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
