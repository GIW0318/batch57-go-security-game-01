package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidFactor  = errors.New("invalid otp factor")
	ErrFactorExists   = errors.New("otp factor already registered")
	ErrFactorNotFound = errors.New("otp factor not found")
	ErrFactorLimit    = errors.New("otp factor limit reached")
	ErrFactorLocked   = errors.New("otp factor locked")
	ErrFactorRetired  = errors.New("otp factor retired")
	ErrFactorState    = errors.New("otp factor state conflict")
	ErrInvalidCode    = errors.New("invalid one time code")
	ErrCodeMismatch   = errors.New("one time code mismatch")
	ErrStepUsed       = errors.New("otp step already used")
	ErrStepDrift      = errors.New("otp step outside window")
	ErrInvalidStep    = errors.New("invalid otp step")
	ErrBadSnapshot    = errors.New("malformed otp snapshot")
)

// Factor states.
const (
	FactorActive  = "active"
	FactorLocked  = "locked"
	FactorRetired = "retired"
)

// Submit result reasons.
const (
	ReasonAccepted     = "accepted"
	ReasonStepUsed     = "step_used"
	ReasonCodeMismatch = "code_mismatch"
	ReasonDrift        = "drift"
	ReasonLocked       = "locked"
	ReasonRetired      = "retired"
)

// TotpConfig carries the step length and the hard limits of the guard.
type TotpConfig struct {
	StepSeconds  int
	WindowBefore int
	WindowAfter  int
	MaxDrift     int
	ProbeSpan    int
	MaxFactors   int
}

// OtpFactor is one dynamic code factor and its step watermark.
type OtpFactor struct {
	ID          string
	SubjectID   string
	State       string
	Watermark   int64
	DriftStreak int
	Accepts     int
	LastStep    int64
}

// OtpResult reports the outcome of one submission.
type OtpResult struct {
	FactorID  string
	Accepted  bool
	Step      int64
	Watermark int64
	Reason    string
}

// StepWatermark is the accepted step watermark of one factor.
type StepWatermark struct {
	FactorID string
	Step     int64
	Accepts  int
}

type factorRecord struct {
	ID          string
	SubjectID   string
	State       string
	Watermark   int64
	DriftStreak int
	Accepts     int
	LastStep    int64
}

// TotpStepGuard owns dynamic code factors and their step watermarks.
type TotpStepGuard struct {
	mu      sync.Mutex
	cfg     TotpConfig
	factors map[string]*factorRecord
}

// NewTotpStepGuard builds an empty guard with the given limits.
func NewTotpStepGuard(cfg TotpConfig) *TotpStepGuard {
	return &TotpStepGuard{cfg: cfg, factors: make(map[string]*factorRecord)}
}

// Config returns the effective step length and limits of the guard.
func (g *TotpStepGuard) Config() TotpConfig {
	return g.cfg
}

// RegisterFactor adds one active dynamic code factor.
func (g *TotpStepGuard) RegisterFactor(factorID, subjectID string) (OtpFactor, error) {
	return OtpFactor{}, errNotImplemented
}

// ProvisionCode derives the code of one factor at one step for enrollment.
func (g *TotpStepGuard) ProvisionCode(factorID string, step int64) (string, error) {
	return "", errNotImplemented
}

// Submit verifies one code at the given instant and advances the watermark.
func (g *TotpStepGuard) Submit(factorID, code string, at time.Time) (OtpResult, error) {
	return OtpResult{}, errNotImplemented
}

// Watermark returns the accepted step watermark of one factor.
func (g *TotpStepGuard) Watermark(factorID string) (StepWatermark, bool) {
	return StepWatermark{}, false
}

// LockFactor locks one factor so later submissions are rejected.
func (g *TotpStepGuard) LockFactor(factorID string) (OtpFactor, error) {
	return OtpFactor{}, errNotImplemented
}

// UnlockFactor returns one locked factor to the active state.
func (g *TotpStepGuard) UnlockFactor(factorID string) (OtpFactor, error) {
	return OtpFactor{}, errNotImplemented
}

// RetireFactor retires one factor permanently.
func (g *TotpStepGuard) RetireFactor(factorID string) (OtpFactor, error) {
	return OtpFactor{}, errNotImplemented
}

// FactorsOf lists the factors of one subject ordered by factor id.
func (g *TotpStepGuard) FactorsOf(subjectID string) []OtpFactor {
	return nil
}

// FactorStateOf returns one factor record.
func (g *TotpStepGuard) FactorStateOf(factorID string) (OtpFactor, bool) {
	return OtpFactor{}, false
}

// Snapshot exports every factor and its watermark.
func (g *TotpStepGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (g *TotpStepGuard) Restore(data []byte) error {
	return errNotImplemented
}
