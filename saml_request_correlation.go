package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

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

// snapshotRecord is the serialized form of one request record. Only the relay
// state digest is ever persisted, never the plaintext relay state.
type snapshotRecord struct {
	RequestID   string    `json:"request_id"`
	SessionID   string    `json:"session_id"`
	RelayDigest string    `json:"relay_digest"`
	Binding     string    `json:"binding"`
	State       string    `json:"state"`
	IssuedAt    time.Time `json:"issued_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	RedeemedAt  time.Time `json:"redeemed_at"`
	Subject     string    `json:"subject"`
}

type snapshotPayload struct {
	Version int              `json:"version"`
	Records []snapshotRecord `json:"records"`
}

// SamlRequestCorrelation owns request issuance, reply correlation and redemption.
type SamlRequestCorrelation struct {
	mu      sync.Mutex
	cfg     CorrelationConfig
	records map[string]*AuthnRequestRecord
}

// NewSamlRequestCorrelation builds an empty module with the given limits.
func NewSamlRequestCorrelation(cfg CorrelationConfig) *SamlRequestCorrelation {
	return &SamlRequestCorrelation{
		cfg:     cfg,
		records: make(map[string]*AuthnRequestRecord),
	}
}

// Config returns the limits the module was built with.
func (m *SamlRequestCorrelation) Config() CorrelationConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

func relayDigest(relayState string) string {
	sum := sha256.Sum256([]byte(relayState))
	return hex.EncodeToString(sum[:])
}

func bindingRank(binding string) (int, bool) {
	switch binding {
	case BindingRedirect:
		return 1, true
	case BindingPost:
		return 2, true
	default:
		return 0, false
	}
}

// IssueRequest signs out one authentication request with its binding and relay digest.
func (m *SamlRequestCorrelation) IssueRequest(sessionID, requestID, relayState, binding string, at time.Time) (AuthnRequestRecord, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(requestID) == "" {
		return AuthnRequestRecord{}, ErrInvalidRequest
	}
	if _, ok := bindingRank(binding); !ok {
		return AuthnRequestRecord{}, ErrInvalidBinding
	}
	if len(relayState) > m.cfg.MaxRelayStateLen {
		return AuthnRequestRecord{}, ErrRelayStateTooLong
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.records[requestID]; exists {
		return AuthnRequestRecord{}, ErrRequestExists
	}

	pendingForSession := 0
	for _, record := range m.records {
		if record.SessionID == sessionID && record.State == RequestPending {
			pendingForSession++
		}
	}
	if pendingForSession >= m.cfg.MaxPendingPerSession {
		return AuthnRequestRecord{}, ErrPendingLimit
	}
	if len(m.records) >= m.cfg.MaxRequests {
		return AuthnRequestRecord{}, ErrRequestLimit
	}

	record := AuthnRequestRecord{
		RequestID:   requestID,
		SessionID:   sessionID,
		RelayDigest: relayDigest(relayState),
		Binding:     binding,
		State:       RequestPending,
		IssuedAt:    at,
		ExpiresAt:   at.Add(m.cfg.RequestTTL),
	}
	m.records[requestID] = &record
	return record, nil
}

// SubmitReply correlates one inbound reply and redeems it on success. The
// four checks (known request, binding recognized, binding strength, relay
// digest) and the redemption happen in one critical section, so concurrent
// replies for one request produce exactly one session.
func (m *SamlRequestCorrelation) SubmitReply(reply ReplyInput) (ReplyResult, error) {
	if strings.TrimSpace(reply.InResponseTo) == "" {
		return ReplyResult{Code: ReplyNoCorrelation}, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	record, ok := m.records[reply.InResponseTo]
	if !ok {
		return ReplyResult{RequestID: reply.InResponseTo, Code: ReplyUnknownRequest}, nil
	}

	result := ReplyResult{RequestID: record.RequestID, SessionID: record.SessionID}

	switch record.State {
	case RequestRedeemed:
		result.Code = ReplyAlreadyRedeemed
		return result, nil
	case RequestRevoked:
		result.Code = ReplyRevoked
		return result, nil
	case RequestPending:
		if !reply.At.Before(record.ExpiresAt) {
			record.State = RequestExpired
			result.Code = ReplyExpired
			return result, nil
		}
	default:
		result.Code = ReplyExpired
		return result, nil
	}

	replyRank, known := bindingRank(reply.Binding)
	if !known {
		result.Code = ReplyBindingUnknown
		return result, nil
	}
	requestRank, _ := bindingRank(record.Binding)
	if replyRank < requestRank {
		result.Code = ReplyBindingWeakened
		return result, nil
	}
	if relayDigest(reply.RelayState) != record.RelayDigest {
		result.Code = ReplyRelayMismatch
		return result, nil
	}

	record.State = RequestRedeemed
	record.RedeemedAt = reply.At
	record.Subject = reply.Subject
	result.Allowed = true
	result.Code = ReplyMatched
	return result, nil
}

// RedeemRequest consumes one pending request explicitly after signature verification.
func (m *SamlRequestCorrelation) RedeemRequest(requestID string, at time.Time) (AuthnRequestRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	record, ok := m.records[requestID]
	if !ok {
		return AuthnRequestRecord{}, ErrRequestNotFound
	}

	switch record.State {
	case RequestRedeemed:
		return *record, ErrAlreadyRedeemed
	case RequestRevoked:
		return *record, ErrRequestRevoked
	case RequestExpired:
		return *record, ErrRequestExpired
	}

	if !at.Before(record.ExpiresAt) {
		record.State = RequestExpired
		return *record, ErrRequestExpired
	}

	record.State = RequestRedeemed
	record.RedeemedAt = at
	return *record, nil
}

// RevokeRequest retires one pending request. Revoking a request already in a
// terminal state is idempotent and returns the same record.
func (m *SamlRequestCorrelation) RevokeRequest(requestID string, at time.Time) (AuthnRequestRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	record, ok := m.records[requestID]
	if !ok {
		return AuthnRequestRecord{}, ErrRequestNotFound
	}
	if record.State == RequestPending {
		record.State = RequestRevoked
	}
	return *record, nil
}

// PendingFor lists the pending requests of one session sorted by request id.
func (m *SamlRequestCorrelation) PendingFor(sessionID string) []AuthnRequestRecord {
	m.mu.Lock()
	defer m.mu.Unlock()

	pending := make([]AuthnRequestRecord, 0)
	for _, record := range m.records {
		if record.SessionID == sessionID && record.State == RequestPending {
			pending = append(pending, *record)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].RequestID < pending[j].RequestID
	})
	return pending
}

// SweepExpired moves expired pending requests to the expired state and returns
// the records transitioned in this call, sorted by request id.
func (m *SamlRequestCorrelation) SweepExpired(at time.Time) []AuthnRequestRecord {
	m.mu.Lock()
	defer m.mu.Unlock()

	swept := make([]AuthnRequestRecord, 0)
	for _, record := range m.records {
		if record.State == RequestPending && !at.Before(record.ExpiresAt) {
			record.State = RequestExpired
			swept = append(swept, *record)
		}
	}
	sort.Slice(swept, func(i, j int) bool {
		return swept[i].RequestID < swept[j].RequestID
	})
	return swept
}

// RequestOf returns one request record.
func (m *SamlRequestCorrelation) RequestOf(requestID string) (AuthnRequestRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	record, ok := m.records[requestID]
	if !ok {
		return AuthnRequestRecord{}, false
	}
	return *record, true
}

// Snapshot exports request records and their digests.
func (m *SamlRequestCorrelation) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	payload := snapshotPayload{Version: 1, Records: make([]snapshotRecord, 0, len(m.records))}
	for _, record := range m.records {
		payload.Records = append(payload.Records, snapshotRecord{
			RequestID:   record.RequestID,
			SessionID:   record.SessionID,
			RelayDigest: record.RelayDigest,
			Binding:     record.Binding,
			State:       record.State,
			IssuedAt:    record.IssuedAt,
			ExpiresAt:   record.ExpiresAt,
			RedeemedAt:  record.RedeemedAt,
			Subject:     record.Subject,
		})
	}
	sort.Slice(payload.Records, func(i, j int) bool {
		return payload.Records[i].RequestID < payload.Records[j].RequestID
	})

	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically. A malformed payload leaves the existing
// records untouched.
func (m *SamlRequestCorrelation) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != 1 || payload.Records == nil {
		return ErrBadSnapshot
	}

	restored := make(map[string]*AuthnRequestRecord, len(payload.Records))
	for _, entry := range payload.Records {
		if strings.TrimSpace(entry.RequestID) == "" || strings.TrimSpace(entry.SessionID) == "" {
			return ErrBadSnapshot
		}
		if !validState(entry.State) {
			return ErrBadSnapshot
		}
		if _, ok := bindingRank(entry.Binding); !ok {
			return ErrBadSnapshot
		}
		if len(entry.RelayDigest) == 0 {
			return ErrBadSnapshot
		}
		if _, exists := restored[entry.RequestID]; exists {
			return ErrBadSnapshot
		}
		restored[entry.RequestID] = &AuthnRequestRecord{
			RequestID:   entry.RequestID,
			SessionID:   entry.SessionID,
			RelayDigest: entry.RelayDigest,
			Binding:     entry.Binding,
			State:       entry.State,
			IssuedAt:    entry.IssuedAt,
			ExpiresAt:   entry.ExpiresAt,
			RedeemedAt:  entry.RedeemedAt,
			Subject:     entry.Subject,
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.records = restored
	return nil
}

func validState(state string) bool {
	switch state {
	case RequestPending, RequestRedeemed, RequestRevoked, RequestExpired:
		return true
	default:
		return false
	}
}
