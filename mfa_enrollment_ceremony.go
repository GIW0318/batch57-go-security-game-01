// Package task models multi-factor factor enrollment: a new factor is staged
// in a pending area, verification only marks the enrollment as verified, and
// activation installs the new factor while retiring same-type factors in one
// transition.
package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors returned by MfaEnrollmentCeremony.
var (
	ErrInvalidEnrollment  = errors.New("invalid enrollment request")
	ErrEnrollmentNotFound = errors.New("enrollment not found")
	ErrEnrollmentState    = errors.New("enrollment state conflict")
	ErrEnrollmentExpired  = errors.New("enrollment expired")
	ErrVerifyLimit        = errors.New("verification attempts exhausted")
	ErrVerificationFailed = errors.New("verification mismatched")
	ErrPendingLimit       = errors.New("pending enrollment limit reached")
	ErrFactorLimit        = errors.New("active factor limit reached")
	ErrFactorNotFound     = errors.New("factor not found")
	ErrFactorState        = errors.New("factor state conflict")
	ErrTypeConflict       = errors.New("factor type conflict")
	ErrSnapshotLimit      = errors.New("snapshot size limit reached")
	ErrBadSnapshot        = errors.New("malformed enrollment snapshot")
)

// Enrollment states.
const (
	EnrollmentPending   = "pending"
	EnrollmentVerified  = "verified"
	EnrollmentActive    = "active"
	EnrollmentExpired   = "expired"
	EnrollmentRejected  = "rejected"
	EnrollmentCancelled = "cancelled"
)

// Factor states.
const (
	FactorActive  = "active"
	FactorRetired = "retired"
)

// MfaConfig carries the hard limits of the module.
type MfaConfig struct {
	MaxPendingPerUser int
	MaxActiveFactors  int
	MaxVerifyAttempts int
	MaxSnapshotBytes  int
}

// EnrollmentRequest is the input of one enrollment ceremony.
type EnrollmentRequest struct {
	UserID     string
	FactorType string
	DeviceRef  string
	Secret     string
	ExpiresAt  time.Time
}

// FactorEnrollment is one pending, verified or terminal enrollment record.
type FactorEnrollment struct {
	ID            string
	UserID        string
	FactorType    string
	DeviceRef     string
	State         string
	Attempts      int
	ExpiresAt     time.Time
	VerifiedAt    time.Time
	ActivatedAt   time.Time
	VerifiedEpoch int
	Order         uint64
}

// Factor is one active or retired factor of a user.
type Factor struct {
	ID           string
	UserID       string
	FactorType   string
	DeviceRef    string
	EnrollmentID string
	State        string
	ActivatedAt  time.Time
	RetiredAt    time.Time
	RetireReason string
	Order        uint64
}

// ActivationResult reports one activation and the factors it retired.
type ActivationResult struct {
	Enrollment       FactorEnrollment
	Factor           Factor
	RetiredFactorIDs []string
}

// MfaEnrollmentCeremony owns enrollments, factors and per-type activation
// epochs for every user.
type MfaEnrollmentCeremony struct {
	cfg MfaConfig
	now time.Time
	mu  sync.Mutex
}

// NewMfaEnrollmentCeremony builds an empty module with the given limits.
func NewMfaEnrollmentCeremony(cfg MfaConfig) *MfaEnrollmentCeremony {
	return &MfaEnrollmentCeremony{cfg: cfg}
}

// Config returns the limits the module was built with.
func (m *MfaEnrollmentCeremony) Config() MfaConfig {
	return m.cfg
}

// SetNow moves the logical time used for expiry decisions.
func (m *MfaEnrollmentCeremony) SetNow(now time.Time) {
}

// StartEnrollment opens one pending enrollment for a factor type.
func (m *MfaEnrollmentCeremony) StartEnrollment(req EnrollmentRequest) (FactorEnrollment, error) {
	return FactorEnrollment{}, errNotImplemented
}

// SubmitVerification checks one secret and, on success, only marks the
// enrollment verified without touching the active factor set.
func (m *MfaEnrollmentCeremony) SubmitVerification(enrollmentID, secret string) (FactorEnrollment, error) {
	return FactorEnrollment{}, errNotImplemented
}

// Activate installs the verified enrollment's factor and retires every active
// factor of the same user and type in the same transition.
func (m *MfaEnrollmentCeremony) Activate(enrollmentID string) (ActivationResult, error) {
	return ActivationResult{}, errNotImplemented
}

// CancelEnrollment cancels one pending or verified enrollment.
func (m *MfaEnrollmentCeremony) CancelEnrollment(enrollmentID string) (FactorEnrollment, error) {
	return FactorEnrollment{}, errNotImplemented
}

// RetireFactor retires one active factor with an explicit reason.
func (m *MfaEnrollmentCeremony) RetireFactor(factorID, reason string) (Factor, error) {
	return Factor{}, errNotImplemented
}

// SweepExpired expires pending and verified enrollments whose deadline passed.
func (m *MfaEnrollmentCeremony) SweepExpired() []FactorEnrollment {
	return nil
}

// ActiveFactors lists the active factors of one user ordered by type and
// activation order.
func (m *MfaEnrollmentCeremony) ActiveFactors(userID string) []Factor {
	return nil
}

// ExportFactors lists every factor of one user including retired ones, ordered
// by activation order.
func (m *MfaEnrollmentCeremony) ExportFactors(userID string) []Factor {
	return nil
}

// EnrollmentOf returns one enrollment record.
func (m *MfaEnrollmentCeremony) EnrollmentOf(enrollmentID string) (FactorEnrollment, bool) {
	return FactorEnrollment{}, false
}

// FactorOf returns one factor record.
func (m *MfaEnrollmentCeremony) FactorOf(factorID string) (Factor, bool) {
	return Factor{}, false
}

// Snapshot exports enrollments, factors, type epochs and counters.
func (m *MfaEnrollmentCeremony) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot; verified enrollments stay verified and are never
// activated by the restore itself.
func (m *MfaEnrollmentCeremony) Restore(data []byte) error {
	return errNotImplemented
}
