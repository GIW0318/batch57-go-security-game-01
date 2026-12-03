package task

import (
	"errors"
	"time"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidRequest    = errors.New("invalid authentication request")
	ErrRequestExists     = errors.New("authentication request already exists")
	ErrRequestNotFound   = errors.New("authentication request not found")
	ErrInvalidBinding    = errors.New("invalid SAML binding")
	ErrRelayStateTooLong = errors.New("relay state too long")
	ErrPendingLimit      = errors.New("pending request limit reached for session")
	ErrRequestLimit      = errors.New("request record limit reached")
	ErrAlreadyRedeemed   = errors.New("request already redeemed")
	ErrRequestExpired    = errors.New("request expired")
	ErrRequestRevoked    = errors.New("request revoked")
	ErrBadSnapshot       = errors.New("malformed correlation snapshot")
)

// SAML binding modes.
const (
	BindingPost     = "post"
	BindingRedirect = "redirect"
)

// Request states.
const (
	RequestPending  = "pending"
	RequestRedeemed = "redeemed"
	RequestRevoked  = "revoked"
	RequestExpired  = "expired"
)

// Reply result codes.
const (
	ReplyMatched         = "matched"
	ReplyNoCorrelation   = "no_correlation"
	ReplyUnknownRequest  = "unknown_request"
	ReplyBindingWeakened = "binding_weakened"
	ReplyRelayMismatch   = "relay_mismatch"
	ReplyAlreadyRedeemed = "already_redeemed"
	ReplyRevoked         = "request_revoked"
	ReplyExpired         = "request_expired"
	ReplyBindingUnknown  = "binding_unknown"
)

// CorrelationConfig carries the fixed limits of the module.
type CorrelationConfig struct {
	MaxPendingPerSession int
	MaxRelayStateLen     int
	MaxRequests          int
	RequestTTL           time.Duration
}

// AuthnRequestRecord is one issued authentication request.
type AuthnRequestRecord struct {
	RequestID   string
	SessionID   string
	RelayDigest string
	Binding     string
	State       string
	IssuedAt    time.Time
	ExpiresAt   time.Time
	RedeemedAt  time.Time
	Subject     string
}

// ReplyInput is one inbound authentication reply.
type ReplyInput struct {
	InResponseTo string
	RelayState   string
	Binding      string
	Subject      string
	At           time.Time
}

// ReplyResult is the correlation decision for one reply.
type ReplyResult struct {
	RequestID string
	SessionID string
	Allowed   bool
	Code      string
}

// SamlRequestCorrelation owns request issuance, reply correlation and redemption.
type SamlRequestCorrelation struct {
	cfg CorrelationConfig
}

// NewSamlRequestCorrelation builds an empty module with the given limits.
func NewSamlRequestCorrelation(cfg CorrelationConfig) *SamlRequestCorrelation {
	return &SamlRequestCorrelation{cfg: cfg}
}

// Config returns the limits the module was built with.
func (m *SamlRequestCorrelation) Config() CorrelationConfig {
	return m.cfg
}

// IssueRequest signs out one authentication request with its binding and relay digest.
func (m *SamlRequestCorrelation) IssueRequest(sessionID, requestID, relayState, binding string, at time.Time) (AuthnRequestRecord, error) {
	return AuthnRequestRecord{}, errNotImplemented
}

// SubmitReply correlates one inbound reply and redeems it on success.
func (m *SamlRequestCorrelation) SubmitReply(reply ReplyInput) (ReplyResult, error) {
	return ReplyResult{}, errNotImplemented
}

// RedeemRequest consumes one pending request explicitly.
func (m *SamlRequestCorrelation) RedeemRequest(requestID string, at time.Time) (AuthnRequestRecord, error) {
	return AuthnRequestRecord{}, errNotImplemented
}

// RevokeRequest retires one pending request.
func (m *SamlRequestCorrelation) RevokeRequest(requestID string, at time.Time) (AuthnRequestRecord, error) {
	return AuthnRequestRecord{}, errNotImplemented
}

// PendingFor lists the pending requests of one session sorted by request id.
func (m *SamlRequestCorrelation) PendingFor(sessionID string) []AuthnRequestRecord {
	return nil
}

// SweepExpired moves expired pending requests to the expired state.
func (m *SamlRequestCorrelation) SweepExpired(at time.Time) []AuthnRequestRecord {
	return nil
}

// RequestOf returns one request record.
func (m *SamlRequestCorrelation) RequestOf(requestID string) (AuthnRequestRecord, bool) {
	return AuthnRequestRecord{}, false
}

// Snapshot exports request records and their digests.
func (m *SamlRequestCorrelation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (m *SamlRequestCorrelation) Restore(data []byte) error {
	return errNotImplemented
}
