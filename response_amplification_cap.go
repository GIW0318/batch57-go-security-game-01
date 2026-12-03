package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return &ResponseAmplificationCap{cfg: cfg}, nil
}

// Config returns the limits the module was built with.
func (m *ResponseAmplificationCap) Config() AmplificationConfig {
	return m.cfg
}

// SetNow moves the logical tick used for credential windows and audit records.
func (m *ResponseAmplificationCap) SetNow(tick int64) {
	m.now = tick
}

// RegisterPeer adds one peer in the unverified state.
func (m *ResponseAmplificationCap) RegisterPeer(peerID, address string) (PeerState, error) {
	return PeerState{}, errNotImplemented
}

// UpdatePeerAddress rebinds a peer to a new source address.
func (m *ResponseAmplificationCap) UpdatePeerAddress(peerID, address string) (PeerState, error) {
	return PeerState{}, errNotImplemented
}

// IssueCredential emits one address-bound, time-windowed validation proof.
func (m *ResponseAmplificationCap) IssueCredential(credentialID, peerID string) (ValidationCredential, error) {
	return ValidationCredential{}, errNotImplemented
}

// RedeemCredential verifies a peer when the presented address matches the proof.
func (m *ResponseAmplificationCap) RedeemCredential(credentialID, address string) (PeerState, error) {
	return PeerState{}, errNotImplemented
}

// PeerStateOf returns one peer record.
func (m *ResponseAmplificationCap) PeerStateOf(peerID string) (PeerState, bool) {
	return PeerState{}, false
}

// CredentialOf returns one credential record.
func (m *ResponseAmplificationCap) CredentialOf(credentialID string) (ValidationCredential, bool) {
	return ValidationCredential{}, false
}

// AdmitResponse sizes one response against the peer's verification state.
func (m *ResponseAmplificationCap) AdmitResponse(peerID, kind string, requestBytes, offeredBytes int, fullDigest string) (AmplificationDecision, error) {
	return AmplificationDecision{}, errNotImplemented
}

// PromoteTrusted moves a verified peer into the trusted set.
func (m *ResponseAmplificationCap) PromoteTrusted(peerID string) (PeerState, error) {
	return PeerState{}, errNotImplemented
}

// TrimRecords lists the trimming audit entries in occurrence order.
func (m *ResponseAmplificationCap) TrimRecords() []TrimRecord {
	return nil
}

// Snapshot exports peers, credentials, trimming records and the tick counter.
func (m *ResponseAmplificationCap) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (m *ResponseAmplificationCap) Restore(data []byte) error {
	return errNotImplemented
}
