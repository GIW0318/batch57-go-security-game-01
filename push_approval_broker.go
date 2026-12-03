package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidSession    = errors.New("invalid session")
	ErrInvalidDigest     = errors.New("invalid operation digest")
	ErrSessionLimit      = errors.New("session limit reached")
	ErrChallengeLimit    = errors.New("challenge limit reached")
	ErrChallengeNotFound = errors.New("challenge not found")
	ErrChallengeState    = errors.New("challenge state conflict")
	ErrChallengeExpired  = errors.New("challenge expired")
	ErrNotDelivered      = errors.New("challenge not delivered")
	ErrInvalidDevice     = errors.New("invalid device")
	ErrDeviceMismatch    = errors.New("approval device mismatch")
	ErrMatchNumber       = errors.New("match number mismatch")
	ErrIssueBudget       = errors.New("issue budget exhausted")
	ErrClockRegress      = errors.New("clock moved backwards")
	ErrInvalidReason     = errors.New("reject reason required")
	ErrNoActiveChallenge = errors.New("no active challenge")
	ErrBadSnapshot       = errors.New("malformed approval snapshot")
)

// Challenge states.
const (
	ChallengeIssued    = "issued"
	ChallengeDelivered = "delivered"
	ChallengeApproved  = "approved"
	ChallengeRejected  = "rejected"
	ChallengeExpired   = "expired"
	ChallengeReplaced  = "replaced"
	ChallengeRevoked   = "revoked"
)

// Result codes.
const (
	CodeApproved          = "approved"
	CodeRejected          = "rejected"
	CodeRevoked           = "revoked"
	CodeExpired           = "expired"
	CodeAttemptsExhausted = "attempts_exhausted"
)

// BrokerConfig carries the hard limits of the broker.
type BrokerConfig struct {
	MaxSessions         int
	MaxChallenges       int
	TTLTicks            int64
	MaxIssuesPerWindow  int
	WindowTicks         int64
	MaxApprovalAttempts int
}

// Challenge is one push approval challenge and its state.
type Challenge struct {
	ID              string
	SessionID       string
	OperationDigest string
	MatchNumber     string
	State           string
	IssuedTick      int64
	ExpiresTick     int64
	DeviceID        string
	Attempts        int
	Reason          string
}

// ChallengeResult is the outcome of an approval, rejection or revocation.
type ChallengeResult struct {
	ChallengeID string
	SessionID   string
	State       string
	Approved    bool
	MatchNumber string
	Code        string
}

// BrokerStats counts challenge activity.
type BrokerStats struct {
	Issued    int
	Delivered int
	Approved  int
	Rejected  int
	Expired   int
	Replaced  int
	Revoked   int
}

// PushApprovalBroker owns sessions, push challenges and their single terminal
// state.
type PushApprovalBroker struct {
	cfg BrokerConfig
	mu  sync.Mutex
}

// NewPushApprovalBroker builds an empty broker with the given limits.
func NewPushApprovalBroker(cfg BrokerConfig) *PushApprovalBroker {
	return &PushApprovalBroker{cfg: cfg}
}

// Config returns the limits the broker was built with.
func (b *PushApprovalBroker) Config() BrokerConfig {
	return b.cfg
}

// SetNow moves the broker clock forward.
func (b *PushApprovalBroker) SetNow(now int64) error {
	return errNotImplemented
}

// IssueChallenge signs one push challenge for a session and operation digest.
func (b *PushApprovalBroker) IssueChallenge(sessionID, operationDigest string) (Challenge, error) {
	return Challenge{}, errNotImplemented
}

// DeliverReceipt records that the challenge reached one device.
func (b *PushApprovalBroker) DeliverReceipt(challengeID, deviceID string) (Challenge, error) {
	return Challenge{}, errNotImplemented
}

// SubmitApproval checks the returned match number and settles the challenge.
func (b *PushApprovalBroker) SubmitApproval(challengeID, matchNumber, deviceID string) (ChallengeResult, error) {
	return ChallengeResult{}, errNotImplemented
}

// RejectChallenge settles one challenge as rejected.
func (b *PushApprovalBroker) RejectChallenge(challengeID, reason string) (ChallengeResult, error) {
	return ChallengeResult{}, errNotImplemented
}

// ChallengeState returns one challenge record.
func (b *PushApprovalBroker) ChallengeState(challengeID string) (Challenge, bool) {
	return Challenge{}, false
}

// ActiveChallengeForSession returns the single live challenge of a session.
func (b *PushApprovalBroker) ActiveChallengeForSession(sessionID string) (Challenge, bool) {
	return Challenge{}, false
}

// RevokeSession revokes the live challenge of one session.
func (b *PushApprovalBroker) RevokeSession(sessionID string) (ChallengeResult, error) {
	return ChallengeResult{}, errNotImplemented
}

// SweepExpired expires the challenges due at or before now.
func (b *PushApprovalBroker) SweepExpired(now int64) []Challenge {
	return nil
}

// Stats returns the current counters.
func (b *PushApprovalBroker) Stats() BrokerStats {
	return BrokerStats{}
}

// Snapshot exports sessions, challenges and the current tick.
func (b *PushApprovalBroker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (b *PushApprovalBroker) Restore(data []byte) error {
	return errNotImplemented
}
