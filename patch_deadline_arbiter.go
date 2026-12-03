package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Finding states.
const (
	FindingPending   = "pending"
	FindingOverdue   = "overdue"
	FindingException = "exception"
	FindingVerified  = "verified"
)

// Audit event kinds.
const (
	EventRegistered   = "registered"
	EventReassessed   = "reassessed"
	EventOverdue      = "overdue"
	EventException    = "exception_granted"
	EventExceptionEnd = "exception_expired"
	EventVerified     = "verified"
)

// Error values reported by PatchDeadlineArbiter.
var (
	ErrInvalidFinding   = errors.New("invalid finding")
	ErrFindingExists    = errors.New("finding already exists")
	ErrFindingNotFound  = errors.New("finding not found")
	ErrFindingLimit     = errors.New("finding limit reached")
	ErrInvalidPolicy    = errors.New("invalid deadline policy")
	ErrExceptionRange   = errors.New("exception window outside the allowed range")
	ErrExceptionActive  = errors.New("exception already active")
	ErrEvidenceMismatch = errors.New("evidence does not match the patch digest")
	ErrInvalidEvidence  = errors.New("invalid evidence")
	ErrNotEligible      = errors.New("state does not allow the transition")
	ErrBadSnapshot      = errors.New("malformed snapshot")
)

// DeadlineConfig carries the hard limits of the arbiter.
type DeadlineConfig struct {
	MaxFindings      int
	MaxExceptionDays int
	MaxPolicyEntries int
}

// Policy maps severity and exposure to a remediation day count.
type Policy struct {
	Version string
	Days    map[string]map[string]int
}

// Finding is one vulnerability instance and its remediation state.
type Finding struct {
	ID             string
	Severity       string
	Exposure       string
	State          string
	Deadline       time.Time
	PolicyVersion  string
	PatchDigest    string
	ExceptionUntil time.Time
	VerifiedAt     time.Time
	EvidenceDigest string
}

// Deadline is the issued remediation deadline of one finding.
type Deadline struct {
	FindingID     string
	At            time.Time
	PolicyVersion string
	Severity      string
	Exposure      string
	DerivedAt     time.Time
}

// AuditEvent is one recorded state transition.
type AuditEvent struct {
	FindingID string
	Seq       int64
	Kind      string
	Detail    string
	At        time.Time
}

// PatchDeadlineArbiter owns findings, policies and deadline state transitions.
type PatchDeadlineArbiter struct {
	cfg DeadlineConfig
	now time.Time
	mu  sync.Mutex
}

// NewPatchDeadlineArbiter builds an empty arbiter with the given limits.
func NewPatchDeadlineArbiter(cfg DeadlineConfig) *PatchDeadlineArbiter {
	return &PatchDeadlineArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (p *PatchDeadlineArbiter) Config() DeadlineConfig {
	return DeadlineConfig{}
}

// SetNow moves the clock used by sweeps and state transitions.
func (p *PatchDeadlineArbiter) SetNow(now time.Time) {
}

// SetPolicy installs one policy version.
func (p *PatchDeadlineArbiter) SetPolicy(policy Policy) error {
	return errNotImplemented
}

// Register adds one finding and derives its deadline.
func (p *PatchDeadlineArbiter) Register(findingID, severity, exposure, patchDigest string) (Finding, error) {
	return Finding{}, errNotImplemented
}

// Reassess records a new severity and exposure without reissuing the deadline.
func (p *PatchDeadlineArbiter) Reassess(findingID, severity, exposure string) (Deadline, error) {
	return Deadline{}, errNotImplemented
}

// Sweep marks due findings as overdue and returns their identifiers.
func (p *PatchDeadlineArbiter) Sweep() []string {
	return nil
}

// GrantException defers one pending finding until the given absolute time.
func (p *PatchDeadlineArbiter) GrantException(findingID string, until time.Time) (Finding, error) {
	return Finding{}, errNotImplemented
}

// SubmitEvidence verifies one finding when the patch digest matches.
func (p *PatchDeadlineArbiter) SubmitEvidence(findingID, patchDigest string) (Finding, error) {
	return Finding{}, errNotImplemented
}

// FindingOf returns one finding record.
func (p *PatchDeadlineArbiter) FindingOf(findingID string) (Finding, bool) {
	return Finding{}, false
}

// DeadlineOf returns the issued deadline of one finding.
func (p *PatchDeadlineArbiter) DeadlineOf(findingID string) (Deadline, bool) {
	return Deadline{}, false
}

// OverdueList lists overdue findings ordered by identifier.
func (p *PatchDeadlineArbiter) OverdueList() []string {
	return nil
}

// AuditTrail returns the ordered audit events of one finding.
func (p *PatchDeadlineArbiter) AuditTrail(findingID string) []AuditEvent {
	return nil
}

// Snapshot exports policies, findings and audit events.
func (p *PatchDeadlineArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the arbiter content from a snapshot.
func (p *PatchDeadlineArbiter) Restore(data []byte) error {
	return errNotImplemented
}
