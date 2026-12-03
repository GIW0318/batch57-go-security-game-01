package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

var (
	ErrInvalidConfig      = errors.New("invalid amplification config")
	ErrRatioCeiling       = errors.New("amplification ratio exceeds declared ceiling")
	ErrInvalidPeer        = errors.New("invalid peer")
	ErrPeerExists         = errors.New("peer already registered")
	ErrPeerLimit          = errors.New("peer limit reached")
	ErrPeerNotFound       = errors.New("peer not found")
	ErrInvalidCredential  = errors.New("invalid credential id")
	ErrCredentialExists   = errors.New("credential already issued")
	ErrCredentialNotFound = errors.New("credential not found")
	ErrCredentialExpired  = errors.New("credential expired")
	ErrAddressMismatch    = errors.New("credential address mismatch")
	ErrPeerNotVerified    = errors.New("peer not verified")
	ErrInvalidSize        = errors.New("invalid byte size")
	ErrUnknownKind        = errors.New("unknown response kind")
	ErrBadSnapshot        = errors.New("malformed amplification snapshot")
)

// Peer verification states.
const (
	PeerUnverified       = "unverified"
	PeerCredentialIssued = "credential_issued"
	PeerVerified         = "verified"
	PeerTrusted          = "trusted"
)

// Validation credential states.
const (
	CredentialValid    = "valid"
	CredentialExpired  = "expired"
	CredentialRedeemed = "redeemed"
)

// Decision reason codes.
const (
	DecisionReasonVerified  = "verified_peer_full"
	DecisionReasonWithinCap = "within_cap"
	DecisionReasonTrimmed   = "trimmed_to_cap"
)

// AmplificationConfig carries the declared ratio ceiling and the trimming rules.
type AmplificationConfig struct {
	MaxPeers         int
	MaxRatio         int
	DefaultRatio     int
	Ratios           map[string]int
	TrimUnit         int
	CredentialWindow int64
}

// PeerState is one remote peer and its source-address validation state.
type PeerState struct {
	ID       string
	Address  string
	State    string
	Revision int
}

// ValidationCredential is one address-bound, time-windowed validation proof.
type ValidationCredential struct {
	ID        string
	PeerID    string
	Address   string
	IssuedAt  int64
	ExpiresAt int64
	State     string
}

// AmplificationDecision is the outcome of sizing one response.
type AmplificationDecision struct {
	PeerID       string
	Kind         string
	Verified     bool
	RequestBytes int
	OfferedBytes int
	AllowedBytes int
	TrimmedBytes int
	Trimmed      bool
	FullDigest   string
	Reason       string
}

// TrimRecord is one audit entry for a response that had to be trimmed.
type TrimRecord struct {
	Sequence     int64
	Tick         int64
	PeerID       string
	Kind         string
	RequestBytes int
	OfferedBytes int
	AllowedBytes int
	TrimmedBytes int
	FullDigest   string
}

// ResponseAmplificationCap bounds reply size for peers that have not proven
// their source address.
type ResponseAmplificationCap struct {
	cfg   AmplificationConfig
	now   int64
	seq   int64
	peers map[string]*PeerState
	creds map[string]*ValidationCredential
	trims []TrimRecord
	mu    sync.Mutex
}

// NewResponseAmplificationCap builds the module with the declared limits.
func NewResponseAmplificationCap(cfg AmplificationConfig) (*ResponseAmplificationCap, error) {
	if cfg.MaxPeers <= 0 || cfg.MaxRatio <= 0 || cfg.TrimUnit <= 0 ||
		cfg.CredentialWindow <= 0 || len(cfg.Ratios) == 0 {
		return nil, ErrInvalidConfig
	}
	for _, ratio := range cfg.Ratios {
		if ratio <= 0 {
			return nil, ErrInvalidConfig
		}
	}
	for _, ratio := range cfg.Ratios {
		if ratio > cfg.MaxRatio {
			return nil, ErrRatioCeiling
		}
	}
	ratios := make(map[string]int, len(cfg.Ratios))
	for kind, ratio := range cfg.Ratios {
		ratios[kind] = ratio
	}
	cfg.Ratios = ratios
	return &ResponseAmplificationCap{
		cfg:   cfg,
		peers: make(map[string]*PeerState),
		creds: make(map[string]*ValidationCredential),
		trims: make([]TrimRecord, 0),
	}, nil
}

// Config returns the limits the module was built with.
func (m *ResponseAmplificationCap) Config() AmplificationConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// SetNow moves the logical tick used for credential windows and audit records.
func (m *ResponseAmplificationCap) SetNow(tick int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = tick
}

// RegisterPeer adds one peer in the unverified state.
func (m *ResponseAmplificationCap) RegisterPeer(peerID, address string) (PeerState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if isBlank(peerID) || isBlank(address) {
		return PeerState{}, ErrInvalidPeer
	}
	if _, ok := m.peers[peerID]; ok {
		return PeerState{}, ErrPeerExists
	}
	if len(m.peers) >= m.cfg.MaxPeers {
		return PeerState{}, ErrPeerLimit
	}
	peer := &PeerState{
		ID:       peerID,
		Address:  address,
		State:    PeerUnverified,
		Revision: 0,
	}
	m.peers[peerID] = peer
	return *peer, nil
}

// UpdatePeerAddress rebinds a peer to a new source address.
func (m *ResponseAmplificationCap) UpdatePeerAddress(peerID, address string) (PeerState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if isBlank(peerID) || isBlank(address) {
		return PeerState{}, ErrInvalidPeer
	}
	peer, ok := m.peers[peerID]
	if !ok {
		return PeerState{}, ErrPeerNotFound
	}
	peer.Address = address
	peer.Revision++
	peer.State = PeerUnverified
	return *peer, nil
}

// IssueCredential emits one address-bound, time-windowed validation proof.
func (m *ResponseAmplificationCap) IssueCredential(credentialID, peerID string) (ValidationCredential, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if isBlank(credentialID) {
		return ValidationCredential{}, ErrInvalidCredential
	}
	if _, ok := m.creds[credentialID]; ok {
		return ValidationCredential{}, ErrCredentialExists
	}
	peer, ok := m.peers[peerID]
	if !ok {
		return ValidationCredential{}, ErrPeerNotFound
	}
	credential := &ValidationCredential{
		ID:        credentialID,
		PeerID:    peerID,
		Address:   peer.Address,
		IssuedAt:  m.now,
		ExpiresAt: m.now + m.cfg.CredentialWindow,
		State:     CredentialValid,
	}
	m.creds[credentialID] = credential
	if peer.State == PeerUnverified {
		peer.State = PeerCredentialIssued
	}
	return *credential, nil
}

// RedeemCredential verifies a peer when the presented address matches the proof.
func (m *ResponseAmplificationCap) RedeemCredential(credentialID, address string) (PeerState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	credential, ok := m.creds[credentialID]
	if !ok {
		return PeerState{}, ErrCredentialNotFound
	}
	peer := m.peers[credential.PeerID]
	if credential.State == CredentialRedeemed {
		return *peer, nil
	}
	if m.now >= credential.ExpiresAt {
		credential.State = CredentialExpired
		return PeerState{}, ErrCredentialExpired
	}
	if address != credential.Address || peer.Address != credential.Address {
		return PeerState{}, ErrAddressMismatch
	}
	credential.State = CredentialRedeemed
	peer.State = PeerVerified
	return *peer, nil
}

// PeerStateOf returns one peer record.
func (m *ResponseAmplificationCap) PeerStateOf(peerID string) (PeerState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	peer, ok := m.peers[peerID]
	if !ok {
		return PeerState{}, false
	}
	return *peer, true
}

// CredentialOf returns one credential record.
func (m *ResponseAmplificationCap) CredentialOf(credentialID string) (ValidationCredential, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	credential, ok := m.creds[credentialID]
	if !ok {
		return ValidationCredential{}, false
	}
	return *credential, true
}

// AdmitResponse sizes one response against the peer's verification state.
func (m *ResponseAmplificationCap) AdmitResponse(peerID, kind string, requestBytes, offeredBytes int, fullDigest string) (AmplificationDecision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	peer, ok := m.peers[peerID]
	if !ok {
		return AmplificationDecision{}, ErrPeerNotFound
	}
	if requestBytes <= 0 || offeredBytes < 0 {
		return AmplificationDecision{}, ErrInvalidSize
	}
	ratio, ok := m.cfg.Ratios[kind]
	if !ok {
		return AmplificationDecision{}, ErrUnknownKind
	}
	decision := AmplificationDecision{
		PeerID:       peerID,
		Kind:         kind,
		RequestBytes: requestBytes,
		OfferedBytes: offeredBytes,
		FullDigest:   fullDigest,
	}
	if peer.State == PeerVerified || peer.State == PeerTrusted {
		decision.Verified = true
		decision.AllowedBytes = offeredBytes
		decision.Reason = DecisionReasonVerified
		return decision, nil
	}
	rawCap := int64(requestBytes) * int64(ratio)
	allowed := rawCap / int64(m.cfg.TrimUnit) * int64(m.cfg.TrimUnit)
	if allowed > int64(offeredBytes) {
		allowed = int64(offeredBytes)
	}
	decision.AllowedBytes = int(allowed)
	if offeredBytes > decision.AllowedBytes {
		decision.Trimmed = true
		decision.TrimmedBytes = offeredBytes - decision.AllowedBytes
		decision.Reason = DecisionReasonTrimmed
		m.seq++
		m.trims = append(m.trims, TrimRecord{
			Sequence:     m.seq,
			Tick:         m.now,
			PeerID:       peerID,
			Kind:         kind,
			RequestBytes: requestBytes,
			OfferedBytes: offeredBytes,
			AllowedBytes: decision.AllowedBytes,
			TrimmedBytes: decision.TrimmedBytes,
			FullDigest:   fullDigest,
		})
	} else {
		decision.Reason = DecisionReasonWithinCap
	}
	return decision, nil
}

// PromoteTrusted moves a verified peer into the trusted set.
func (m *ResponseAmplificationCap) PromoteTrusted(peerID string) (PeerState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	peer, ok := m.peers[peerID]
	if !ok {
		return PeerState{}, ErrPeerNotFound
	}
	if peer.State == PeerTrusted {
		return *peer, nil
	}
	if peer.State != PeerVerified {
		return PeerState{}, ErrPeerNotVerified
	}
	peer.State = PeerTrusted
	return *peer, nil
}

// TrimRecords lists the trimming audit entries in occurrence order.
func (m *ResponseAmplificationCap) TrimRecords() []TrimRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	records := make([]TrimRecord, len(m.trims))
	copy(records, m.trims)
	return records
}

const snapshotVersion = 1

type snapshotPayload struct {
	Version     int                    `json:"version"`
	Now         int64                  `json:"now"`
	Sequence    int64                  `json:"sequence"`
	Peers       []PeerState            `json:"peers"`
	Credentials []ValidationCredential `json:"credentials"`
	Trims       []TrimRecord           `json:"trims"`
}

// Snapshot exports peers, credentials, trimming records and the tick counter.
func (m *ResponseAmplificationCap) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	payload := snapshotPayload{
		Version:     snapshotVersion,
		Now:         m.now,
		Sequence:    m.seq,
		Peers:       make([]PeerState, 0, len(m.peers)),
		Credentials: make([]ValidationCredential, 0, len(m.creds)),
		Trims:       make([]TrimRecord, len(m.trims)),
	}
	copy(payload.Trims, m.trims)
	for _, peer := range m.peers {
		payload.Peers = append(payload.Peers, *peer)
	}
	for _, credential := range m.creds {
		payload.Credentials = append(payload.Credentials, *credential)
	}
	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (m *ResponseAmplificationCap) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	peers := make(map[string]*PeerState, len(payload.Peers))
	for _, peer := range payload.Peers {
		peerCopy := peer
		peers[peerCopy.ID] = &peerCopy
	}
	credentials := make(map[string]*ValidationCredential, len(payload.Credentials))
	for _, credential := range payload.Credentials {
		credentialCopy := credential
		credentials[credentialCopy.ID] = &credentialCopy
	}
	trims := make([]TrimRecord, len(payload.Trims))
	copy(trims, payload.Trims)
	m.now = payload.Now
	m.seq = payload.Sequence
	m.peers = peers
	m.creds = credentials
	m.trims = trims
	return nil
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
