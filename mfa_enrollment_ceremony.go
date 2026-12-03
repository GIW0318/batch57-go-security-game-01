// Package task models multi-factor factor enrollment: a new factor is staged
// in a pending area, verification only marks the enrollment as verified, and
// activation installs the new factor while retiring same-type factors in one
// transition.
package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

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

// MfaConfig carries the hard limits of the module. A non-positive limit
// disables the corresponding check.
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

	enrollments   map[string]*FactorEnrollment
	secrets       map[string]string
	factors       map[string]*Factor
	epochs        map[string]int
	enrollmentSeq uint64
	factorSeq     uint64
	orderSeq      uint64
}

// NewMfaEnrollmentCeremony builds an empty module with the given limits.
func NewMfaEnrollmentCeremony(cfg MfaConfig) *MfaEnrollmentCeremony {
	return &MfaEnrollmentCeremony{
		cfg:         cfg,
		enrollments: make(map[string]*FactorEnrollment),
		secrets:     make(map[string]string),
		factors:     make(map[string]*Factor),
		epochs:      make(map[string]int),
	}
}

// Config returns the limits the module was built with.
func (m *MfaEnrollmentCeremony) Config() MfaConfig {
	return m.cfg
}

// SetNow moves the logical time used for expiry decisions.
func (m *MfaEnrollmentCeremony) SetNow(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

func epochKey(userID, factorType string) string {
	return userID + "\x00" + factorType
}

// StartEnrollment opens one pending enrollment for a factor type.
func (m *MfaEnrollmentCeremony) StartEnrollment(req EnrollmentRequest) (FactorEnrollment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if req.UserID == "" || req.FactorType == "" || req.DeviceRef == "" || req.Secret == "" {
		return FactorEnrollment{}, ErrInvalidEnrollment
	}
	if !req.ExpiresAt.After(m.now) {
		return FactorEnrollment{}, ErrInvalidEnrollment
	}
	if m.cfg.MaxPendingPerUser > 0 {
		pending := 0
		for _, enrollment := range m.enrollments {
			if enrollment.UserID != req.UserID {
				continue
			}
			if enrollment.State == EnrollmentPending || enrollment.State == EnrollmentVerified {
				pending++
			}
		}
		if pending >= m.cfg.MaxPendingPerUser {
			return FactorEnrollment{}, ErrPendingLimit
		}
	}

	m.enrollmentSeq++
	m.orderSeq++
	enrollment := &FactorEnrollment{
		ID:         fmt.Sprintf("enr-%06d", m.enrollmentSeq),
		UserID:     req.UserID,
		FactorType: req.FactorType,
		DeviceRef:  req.DeviceRef,
		State:      EnrollmentPending,
		ExpiresAt:  req.ExpiresAt,
		Order:      m.orderSeq,
	}
	m.enrollments[enrollment.ID] = enrollment
	m.secrets[enrollment.ID] = req.Secret
	return *enrollment, nil
}

// SubmitVerification checks one secret and, on success, only marks the
// enrollment verified without touching the active factor set.
func (m *MfaEnrollmentCeremony) SubmitVerification(enrollmentID, secret string) (FactorEnrollment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	enrollment, ok := m.enrollments[enrollmentID]
	if !ok {
		return FactorEnrollment{}, ErrEnrollmentNotFound
	}
	if enrollment.State != EnrollmentPending && enrollment.State != EnrollmentVerified {
		return FactorEnrollment{}, ErrEnrollmentState
	}
	if !m.now.Before(enrollment.ExpiresAt) {
		enrollment.State = EnrollmentExpired
		return *enrollment, ErrEnrollmentExpired
	}
	if m.secrets[enrollmentID] != secret {
		enrollment.Attempts++
		if m.cfg.MaxVerifyAttempts > 0 && enrollment.Attempts >= m.cfg.MaxVerifyAttempts {
			enrollment.State = EnrollmentRejected
			return *enrollment, ErrVerifyLimit
		}
		return *enrollment, ErrVerificationFailed
	}

	enrollment.State = EnrollmentVerified
	enrollment.VerifiedAt = m.now
	enrollment.VerifiedEpoch = m.epochs[epochKey(enrollment.UserID, enrollment.FactorType)]
	return *enrollment, nil
}

// Activate installs the verified enrollment's factor and retires every active
// factor of the same user and type in the same transition.
func (m *MfaEnrollmentCeremony) Activate(enrollmentID string) (ActivationResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	enrollment, ok := m.enrollments[enrollmentID]
	if !ok {
		return ActivationResult{}, ErrEnrollmentNotFound
	}
	if enrollment.State != EnrollmentVerified {
		return ActivationResult{}, ErrEnrollmentState
	}
	key := epochKey(enrollment.UserID, enrollment.FactorType)
	if enrollment.VerifiedEpoch != m.epochs[key] {
		enrollment.State = EnrollmentRejected
		return ActivationResult{}, ErrTypeConflict
	}

	var sameType []*Factor
	active := 0
	for _, factor := range m.factors {
		if factor.UserID != enrollment.UserID || factor.State != FactorActive {
			continue
		}
		active++
		if factor.FactorType == enrollment.FactorType {
			sameType = append(sameType, factor)
		}
	}
	if m.cfg.MaxActiveFactors > 0 && active-len(sameType)+1 > m.cfg.MaxActiveFactors {
		return ActivationResult{}, ErrFactorLimit
	}

	sort.Slice(sameType, func(i, j int) bool { return sameType[i].Order < sameType[j].Order })
	retiredIDs := make([]string, 0, len(sameType))
	for _, factor := range sameType {
		factor.State = FactorRetired
		factor.RetiredAt = m.now
		factor.RetireReason = "replaced"
		retiredIDs = append(retiredIDs, factor.ID)
	}

	m.factorSeq++
	m.orderSeq++
	factor := &Factor{
		ID:           fmt.Sprintf("fac-%06d", m.factorSeq),
		UserID:       enrollment.UserID,
		FactorType:   enrollment.FactorType,
		DeviceRef:    enrollment.DeviceRef,
		EnrollmentID: enrollment.ID,
		State:        FactorActive,
		ActivatedAt:  m.now,
		Order:        m.orderSeq,
	}
	m.factors[factor.ID] = factor

	enrollment.State = EnrollmentActive
	enrollment.ActivatedAt = m.now
	m.epochs[key]++

	return ActivationResult{
		Enrollment:       *enrollment,
		Factor:           *factor,
		RetiredFactorIDs: retiredIDs,
	}, nil
}

// CancelEnrollment cancels one pending or verified enrollment.
func (m *MfaEnrollmentCeremony) CancelEnrollment(enrollmentID string) (FactorEnrollment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	enrollment, ok := m.enrollments[enrollmentID]
	if !ok {
		return FactorEnrollment{}, ErrEnrollmentNotFound
	}
	if enrollment.State != EnrollmentPending && enrollment.State != EnrollmentVerified {
		return FactorEnrollment{}, ErrEnrollmentState
	}
	enrollment.State = EnrollmentCancelled
	return *enrollment, nil
}

// RetireFactor retires one active factor with an explicit reason. It never
// advances the per-type activation epoch.
func (m *MfaEnrollmentCeremony) RetireFactor(factorID, reason string) (Factor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	factor, ok := m.factors[factorID]
	if !ok {
		return Factor{}, ErrFactorNotFound
	}
	if reason == "" || factor.State != FactorActive {
		return Factor{}, ErrFactorState
	}
	factor.State = FactorRetired
	factor.RetiredAt = m.now
	factor.RetireReason = reason
	return *factor, nil
}

// SweepExpired expires pending and verified enrollments whose deadline passed.
func (m *MfaEnrollmentCeremony) SweepExpired() []FactorEnrollment {
	m.mu.Lock()
	defer m.mu.Unlock()

	var swept []*FactorEnrollment
	for _, enrollment := range m.enrollments {
		if enrollment.State != EnrollmentPending && enrollment.State != EnrollmentVerified {
			continue
		}
		if m.now.Before(enrollment.ExpiresAt) {
			continue
		}
		enrollment.State = EnrollmentExpired
		swept = append(swept, enrollment)
	}
	sort.Slice(swept, func(i, j int) bool {
		if !swept[i].ExpiresAt.Equal(swept[j].ExpiresAt) {
			return swept[i].ExpiresAt.Before(swept[j].ExpiresAt)
		}
		return swept[i].Order < swept[j].Order
	})
	out := make([]FactorEnrollment, 0, len(swept))
	for _, enrollment := range swept {
		out = append(out, *enrollment)
	}
	return out
}

// ActiveFactors lists the active factors of one user ordered by type and
// activation order.
func (m *MfaEnrollmentCeremony) ActiveFactors(userID string) []Factor {
	m.mu.Lock()
	defer m.mu.Unlock()

	var out []Factor
	for _, factor := range m.factors {
		if factor.UserID == userID && factor.State == FactorActive {
			out = append(out, *factor)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].FactorType != out[j].FactorType {
			return out[i].FactorType < out[j].FactorType
		}
		return out[i].Order < out[j].Order
	})
	return out
}

// ExportFactors lists every factor of one user including retired ones, ordered
// by activation order.
func (m *MfaEnrollmentCeremony) ExportFactors(userID string) []Factor {
	m.mu.Lock()
	defer m.mu.Unlock()

	var out []Factor
	for _, factor := range m.factors {
		if factor.UserID == userID {
			out = append(out, *factor)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}

// EnrollmentOf returns one enrollment record by ID.
func (m *MfaEnrollmentCeremony) EnrollmentOf(enrollmentID string) (FactorEnrollment, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	enrollment, ok := m.enrollments[enrollmentID]
	if !ok {
		return FactorEnrollment{}, false
	}
	return *enrollment, true
}

// FactorOf returns one factor record by ID.
func (m *MfaEnrollmentCeremony) FactorOf(factorID string) (Factor, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	factor, ok := m.factors[factorID]
	if !ok {
		return Factor{}, false
	}
	return *factor, true
}

// snapshotData is the serialized form of the whole module state.
type snapshotData struct {
	Enrollments   []FactorEnrollment `json:"enrollments"`
	Secrets       map[string]string  `json:"secrets"`
	Factors       []Factor           `json:"factors"`
	Epochs        map[string]int     `json:"epochs"`
	EnrollmentSeq uint64             `json:"enrollmentSeq"`
	FactorSeq     uint64             `json:"factorSeq"`
	OrderSeq      uint64             `json:"orderSeq"`
}

// Snapshot serializes enrollments, factors, per-type epochs and counters.
func (m *MfaEnrollmentCeremony) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snap := snapshotData{
		Secrets:       make(map[string]string, len(m.secrets)),
		Epochs:        make(map[string]int, len(m.epochs)),
		EnrollmentSeq: m.enrollmentSeq,
		FactorSeq:     m.factorSeq,
		OrderSeq:      m.orderSeq,
	}
	for _, enrollment := range m.enrollments {
		snap.Enrollments = append(snap.Enrollments, *enrollment)
	}
	sort.Slice(snap.Enrollments, func(i, j int) bool { return snap.Enrollments[i].Order < snap.Enrollments[j].Order })
	for id, secret := range m.secrets {
		snap.Secrets[id] = secret
	}
	for _, factor := range m.factors {
		snap.Factors = append(snap.Factors, *factor)
	}
	sort.Slice(snap.Factors, func(i, j int) bool { return snap.Factors[i].Order < snap.Factors[j].Order })
	for key, epoch := range m.epochs {
		snap.Epochs[key] = epoch
	}

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	if m.cfg.MaxSnapshotBytes > 0 && len(data) > m.cfg.MaxSnapshotBytes {
		return nil, ErrSnapshotLimit
	}
	return data, nil
}

// Restore loads a snapshot; verified enrollments stay verified and are never
// activated by the restore itself.
func (m *MfaEnrollmentCeremony) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	enrollments := make(map[string]*FactorEnrollment, len(snap.Enrollments))
	for i := range snap.Enrollments {
		enrollment := snap.Enrollments[i]
		enrollments[enrollment.ID] = &enrollment
	}
	secrets := make(map[string]string, len(snap.Secrets))
	for id, secret := range snap.Secrets {
		secrets[id] = secret
	}
	factors := make(map[string]*Factor, len(snap.Factors))
	for i := range snap.Factors {
		factor := snap.Factors[i]
		factors[factor.ID] = &factor
	}
	epochs := make(map[string]int, len(snap.Epochs))
	for key, epoch := range snap.Epochs {
		epochs[key] = epoch
	}

	m.enrollments = enrollments
	m.secrets = secrets
	m.factors = factors
	m.epochs = epochs
	m.enrollmentSeq = snap.EnrollmentSeq
	m.factorSeq = snap.FactorSeq
	m.orderSeq = snap.OrderSeq
	return nil
}
