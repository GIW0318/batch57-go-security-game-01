package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
	"sync"
)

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
	snapshotVersion       = 1
	matchNumberModulo     = 1_000_000
	matchNumberWidth      = 6
	challengeIDWidth      = 8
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

// snapshotEnvelope is the on-disk/on-wire form of the broker state.
type snapshotEnvelope struct {
	Version    int         `json:"version"`
	Now        int64       `json:"now"`
	NextSeq    int64       `json:"nextSeq"`
	Sessions   []string    `json:"sessions"`
	Challenges []Challenge `json:"challenges"`
	Stats      BrokerStats `json:"stats"`
}

// PushApprovalBroker owns sessions, push challenges and their single terminal
// state. Every exported entry point serializes through mu so that approval,
// rejection, expiry, replacement and revocation can never write two terminal
// outcomes for the same challenge.
type PushApprovalBroker struct {
	cfg        BrokerConfig
	mu         sync.Mutex
	now        int64
	nextSeq    int64
	sessions   map[string]struct{}
	challenges map[string]*Challenge
	stats      BrokerStats
}

// NewPushApprovalBroker builds an empty broker with the given limits.
func NewPushApprovalBroker(cfg BrokerConfig) *PushApprovalBroker {
	return &PushApprovalBroker{
		cfg:        cfg,
		sessions:   make(map[string]struct{}),
		challenges: make(map[string]*Challenge),
	}
}

// Config returns the limits the broker was built with.
func (b *PushApprovalBroker) Config() BrokerConfig {
	return b.cfg
}

// SetNow moves the broker clock forward. Equal ticks are accepted so repeated
// explicit clock readings stay idempotent; any smaller tick is a regression.
func (b *PushApprovalBroker) SetNow(now int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if now < b.now {
		return ErrClockRegress
	}
	b.now = now
	return nil
}

// isActiveState reports whether a challenge still participates in the single
// active challenge of its session.
func isActiveState(state string) bool {
	return state == ChallengeIssued || state == ChallengeDelivered
}

// isKnownState validates a persisted or produced state value.
func isKnownState(state string) bool {
	switch state {
	case ChallengeIssued, ChallengeDelivered, ChallengeApproved,
		ChallengeRejected, ChallengeExpired, ChallengeReplaced, ChallengeRevoked:
		return true
	default:
		return false
	}
}

// deriveMatchNumber turns the operation digest and the monotonic issuance
// sequence into a deterministic six-digit decimal code. The code is only
// handed to the approver through the issue result.
func deriveMatchNumber(operationDigest string, sequence int64) string {
	hasher := fnv.New64a()
	_, _ = hasher.Write([]byte(operationDigest))
	var sequenceBytes [8]byte
	for i := 7; i >= 0; i-- {
		sequenceBytes[i] = byte(sequence & 0xff)
		sequence >>= 8
	}
	_, _ = hasher.Write(sequenceBytes[:])
	return fmt.Sprintf("%0*d", matchNumberWidth, hasher.Sum64()%matchNumberModulo)
}

func challengeID(sequence int64) string {
	return fmt.Sprintf("ch-%0*d", challengeIDWidth, sequence)
}

// resultBase echoes the stable identity of a challenge in a result.
func resultBase(challenge *Challenge) ChallengeResult {
	return ChallengeResult{
		ChallengeID: challenge.ID,
		SessionID:   challenge.SessionID,
		State:       challenge.State,
		MatchNumber: challenge.MatchNumber,
	}
}

// resultCode maps a settled challenge state to its public result code.
func resultCode(challenge *Challenge) string {
	switch challenge.State {
	case ChallengeApproved:
		return CodeApproved
	case ChallengeRejected:
		if challenge.Reason == CodeAttemptsExhausted {
			return CodeAttemptsExhausted
		}
		return CodeRejected
	case ChallengeExpired:
		return CodeExpired
	case ChallengeRevoked:
		return CodeRevoked
	case ChallengeReplaced:
		return ChallengeReplaced
	default:
		return challenge.State
	}
}

func settledResult(challenge *Challenge) ChallengeResult {
	result := resultBase(challenge)
	result.Code = resultCode(challenge)
	if challenge.State == ChallengeApproved {
		result.Approved = true
	}
	return result
}

// terminalConflictError picks the sentinel that best describes a re-entry into a
// settled challenge. Expiry keeps its dedicated sentinel; every other terminal
// state is a generic state conflict.
func terminalConflictError(state string) error {
	if state == ChallengeExpired {
		return ErrChallengeExpired
	}
	return ErrChallengeState
}

// countIssuesInWindowLocked counts successful issuances of one session inside
// the left-open, right-closed window (now-WindowTicks, now].
func (b *PushApprovalBroker) countIssuesInWindowLocked(sessionID string) int {
	lowerBound := b.now - b.cfg.WindowTicks
	count := 0
	for _, challenge := range b.challenges {
		if challenge.SessionID != sessionID {
			continue
		}
		if challenge.IssuedTick > lowerBound && challenge.IssuedTick <= b.now {
			count++
		}
	}
	return count
}

// IssueChallenge signs one push challenge for a session and operation digest.
func (b *PushApprovalBroker) IssueChallenge(sessionID, operationDigest string) (Challenge, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if strings.TrimSpace(sessionID) == "" {
		return Challenge{}, ErrInvalidSession
	}
	if operationDigest == "" || len(operationDigest) < 8 {
		return Challenge{}, ErrInvalidDigest
	}

	_, sessionExists := b.sessions[sessionID]
	if !sessionExists && b.cfg.MaxSessions > 0 && len(b.sessions) >= b.cfg.MaxSessions {
		return Challenge{}, ErrSessionLimit
	}
	if b.cfg.MaxChallenges > 0 && len(b.challenges) >= b.cfg.MaxChallenges {
		return Challenge{}, ErrChallengeLimit
	}
	if b.cfg.MaxIssuesPerWindow > 0 && b.countIssuesInWindowLocked(sessionID) >= b.cfg.MaxIssuesPerWindow {
		return Challenge{}, ErrIssueBudget
	}

	// Single active challenge per session: every still-open challenge of this
	// session is superseded by the new one. Terminal challenges are untouched.
	for _, previous := range b.challenges {
		if previous.SessionID == sessionID && isActiveState(previous.State) {
			previous.State = ChallengeReplaced
			b.stats.Replaced++
		}
	}

	b.nextSeq++
	sequence := b.nextSeq
	challenge := &Challenge{
		ID:              challengeID(sequence),
		SessionID:       sessionID,
		OperationDigest: operationDigest,
		MatchNumber:     deriveMatchNumber(operationDigest, sequence),
		State:           ChallengeIssued,
		IssuedTick:      b.now,
		ExpiresTick:     b.now + b.cfg.TTLTicks,
	}
	b.challenges[challenge.ID] = challenge
	b.sessions[sessionID] = struct{}{}
	b.stats.Issued++

	return *challenge, nil
}

// DeliverReceipt records that the challenge reached one device.
func (b *PushApprovalBroker) DeliverReceipt(challengeID, deviceID string) (Challenge, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	challenge, ok := b.challenges[challengeID]
	if !ok {
		return Challenge{}, ErrChallengeNotFound
	}
	if deviceID == "" {
		return Challenge{}, ErrInvalidDevice
	}
	if challenge.State != ChallengeIssued {
		return Challenge{}, ErrChallengeState
	}

	challenge.State = ChallengeDelivered
	challenge.DeviceID = deviceID
	b.stats.Delivered++
	return *challenge, nil
}

// SubmitApproval checks the returned match number and settles the challenge.
// The mutex makes the terminal transition atomic against reject, revoke,
// replacement and sweep, so the sensitive operation can be released at most
// once.
func (b *PushApprovalBroker) SubmitApproval(challengeID, matchNumber, deviceID string) (ChallengeResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	challenge, ok := b.challenges[challengeID]
	if !ok {
		return ChallengeResult{}, ErrChallengeNotFound
	}

	// A completed approval is replayed as its first conclusion; the operation
	// is never executed again.
	if challenge.State == ChallengeApproved {
		return settledResult(challenge), nil
	}

	// Any other settled state wins over number/device checks: a replaced old
	// challenge must report replaced, an expired one must report expired, and
	// a rejected/revoked one stays closed.
	if !isActiveState(challenge.State) {
		return settledResult(challenge), terminalConflictError(challenge.State)
	}

	// The explicit broker tick is the authority for expiry here as well; this
	// settles the terminal state atomically instead of approving a stale code.
	if b.now >= challenge.ExpiresTick {
		challenge.State = ChallengeExpired
		b.stats.Expired++
		return settledResult(challenge), ErrChallengeExpired
	}

	if challenge.State == ChallengeIssued {
		return resultBase(challenge), ErrNotDelivered
	}

	if deviceID != challenge.DeviceID {
		return resultBase(challenge), ErrDeviceMismatch
	}

	if matchNumber != challenge.MatchNumber {
		challenge.Attempts++
		if challenge.Attempts >= b.cfg.MaxApprovalAttempts {
			challenge.State = ChallengeRejected
			challenge.Reason = CodeAttemptsExhausted
			b.stats.Rejected++
			return settledResult(challenge), ErrMatchNumber
		}
		return resultBase(challenge), ErrMatchNumber
	}

	challenge.State = ChallengeApproved
	b.stats.Approved++
	return settledResult(challenge), nil
}

// RejectChallenge settles one challenge as rejected.
func (b *PushApprovalBroker) RejectChallenge(challengeID, reason string) (ChallengeResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	challenge, ok := b.challenges[challengeID]
	if !ok {
		return ChallengeResult{}, ErrChallengeNotFound
	}
	if strings.TrimSpace(reason) == "" {
		return ChallengeResult{}, ErrInvalidReason
	}
	if !isActiveState(challenge.State) {
		return settledResult(challenge), ErrChallengeState
	}

	challenge.State = ChallengeRejected
	challenge.Reason = reason
	b.stats.Rejected++
	return settledResult(challenge), nil
}

// ChallengeState returns one challenge record.
func (b *PushApprovalBroker) ChallengeState(challengeID string) (Challenge, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	challenge, ok := b.challenges[challengeID]
	if !ok {
		return Challenge{}, false
	}
	return *challenge, true
}

// ActiveChallengeForSession returns the single live challenge of a session.
func (b *PushApprovalBroker) ActiveChallengeForSession(sessionID string) (Challenge, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	for _, challenge := range b.challenges {
		if challenge.SessionID == sessionID && isActiveState(challenge.State) {
			return *challenge, true
		}
	}
	return Challenge{}, false
}

// RevokeSession revokes the live challenge of one session.
func (b *PushApprovalBroker) RevokeSession(sessionID string) (ChallengeResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	var active *Challenge
	for _, challenge := range b.challenges {
		if challenge.SessionID == sessionID && isActiveState(challenge.State) {
			active = challenge
			break
		}
	}
	if active == nil {
		return ChallengeResult{}, ErrNoActiveChallenge
	}

	active.State = ChallengeRevoked
	b.stats.Revoked++
	return settledResult(active), nil
}

// SweepExpired expires the active challenges whose expiry tick is at or
// before now, returned in identifier ascending order. Terminal challenges are
// never touched or reported again.
func (b *PushApprovalBroker) SweepExpired(now int64) []Challenge {
	b.mu.Lock()
	defer b.mu.Unlock()

	due := make([]*Challenge, 0)
	for _, challenge := range b.challenges {
		if isActiveState(challenge.State) && challenge.ExpiresTick <= now {
			due = append(due, challenge)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		return due[i].ID < due[j].ID
	})

	expired := make([]Challenge, 0, len(due))
	for _, challenge := range due {
		challenge.State = ChallengeExpired
		b.stats.Expired++
		expired = append(expired, *challenge)
	}
	return expired
}

// Stats returns the current counters.
func (b *PushApprovalBroker) Stats() BrokerStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Snapshot exports sessions, challenges (with state, match numbers and
// attempts), the clock tick, the issuance sequence and counters.
func (b *PushApprovalBroker) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	sessionIDs := make([]string, 0, len(b.sessions))
	for sessionID := range b.sessions {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Strings(sessionIDs)

	challenges := make([]Challenge, 0, len(b.challenges))
	for _, challenge := range b.challenges {
		challenges = append(challenges, *challenge)
	}
	sort.Slice(challenges, func(i, j int) bool {
		return challenges[i].ID < challenges[j].ID
	})

	envelope := snapshotEnvelope{
		Version:    snapshotVersion,
		Now:        b.now,
		NextSeq:    b.nextSeq,
		Sessions:   sessionIDs,
		Challenges: challenges,
		Stats:      b.stats,
	}
	return json.Marshal(envelope)
}

// Restore loads a snapshot atomically. The payload is fully parsed and
// validated before the live state is replaced, so a corrupt snapshot leaves
// the broker untouched and reports ErrBadSnapshot.
func (b *PushApprovalBroker) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	seenIDs := make(map[string]struct{}, len(envelope.Challenges))
	for i := range envelope.Challenges {
		challenge := &envelope.Challenges[i]
		if challenge.ID == "" || challenge.SessionID == "" ||
			!isKnownState(challenge.State) || !isSixDigitNumber(challenge.MatchNumber) {
			return ErrBadSnapshot
		}
		if _, duplicate := seenIDs[challenge.ID]; duplicate {
			return ErrBadSnapshot
		}
		seenIDs[challenge.ID] = struct{}{}
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	sessions := make(map[string]struct{}, len(envelope.Sessions)+len(envelope.Challenges))
	for _, sessionID := range envelope.Sessions {
		if sessionID != "" {
			sessions[sessionID] = struct{}{}
		}
	}
	challenges := make(map[string]*Challenge, len(envelope.Challenges))
	for i := range envelope.Challenges {
		challenge := envelope.Challenges[i]
		sessions[challenge.SessionID] = struct{}{}
		challenges[challenge.ID] = &challenge
	}

	b.now = envelope.Now
	b.nextSeq = envelope.NextSeq
	b.sessions = sessions
	b.challenges = challenges
	b.stats = envelope.Stats
	return nil
}

// isSixDigitNumber validates the persisted six-digit code shape.
func isSixDigitNumber(value string) bool {
	if len(value) != matchNumberWidth {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
