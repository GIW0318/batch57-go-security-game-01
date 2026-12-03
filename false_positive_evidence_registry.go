package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidAlert     = errors.New("invalid alert")
	ErrAlertExists      = errors.New("alert already registered")
	ErrAlertNotFound    = errors.New("alert not found")
	ErrAlertLimit       = errors.New("alert limit reached")
	ErrInvalidEvidence  = errors.New("invalid evidence")
	ErrEvidenceExists   = errors.New("evidence already submitted")
	ErrEvidenceNotFound = errors.New("evidence not found")
	ErrEvidenceLimit    = errors.New("evidence limit reached")
	ErrUnknownClass     = errors.New("unknown evidence class")
	ErrTTLRange         = errors.New("evidence ttl outside range")
	ErrInvalidStep      = errors.New("invalid step")
	ErrRevisionOrder    = errors.New("advisory revision must increase")
	ErrAdvisoryNotFound = errors.New("advisory not found")
	ErrBadSnapshot      = errors.New("malformed registry snapshot")
)

// Evidence classes.
const (
	ClassReachability = "reachability"
	ClassVendorFix    = "vendor_fix"
)

// Alert states.
const (
	AlertPending   = "pending"
	AlertHold      = "hold"
	AlertConfirmed = "confirmed"
)

// Evidence states.
const (
	EvidenceEffective  = "effective"
	EvidenceWithdrawn  = "withdrawn"
	EvidenceExpired    = "expired"
	EvidenceHistorical = "historical"
)

// RegistryConfig carries the hard limits of the registry.
type RegistryConfig struct {
	MaxAlerts           int
	MaxEvidencePerAlert int
	MaxTTLSteps         int
}

// AlertRecord is one alert under false positive evaluation.
type AlertRecord struct {
	ID              string
	AdvisoryID      string
	Revision        int
	State           string
	EvidenceVersion int
}

// Evidence is one piece of supporting or refuting evidence.
type Evidence struct {
	ID            string
	AlertID       string
	Class         string
	OriginID      string
	SubmittedStep int
	ExpiresAtStep int
	Revision      int
	State         string
}

// Verdict is the derived conclusion of one alert.
type Verdict struct {
	AlertID         string
	State           string
	Classes         []string
	Revision        int
	EvidenceVersion int
	EffectiveCount  int
}

// RegistryAuditEvent is one audit trail entry.
type RegistryAuditEvent struct {
	Seq     int
	Action  string
	AlertID string
	Detail  string
}

// FalsePositiveEvidenceRegistry tracks alerts, evidence and verdicts.
type FalsePositiveEvidenceRegistry struct {
	cfg  RegistryConfig
	step int
	seq  int
	mu   sync.Mutex
}

// NewFalsePositiveEvidenceRegistry builds an empty registry with the given limits.
func NewFalsePositiveEvidenceRegistry(cfg RegistryConfig) *FalsePositiveEvidenceRegistry {
	return &FalsePositiveEvidenceRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *FalsePositiveEvidenceRegistry) Config() RegistryConfig {
	return r.cfg
}

// SetStep moves the logical step used for evidence expiry.
func (r *FalsePositiveEvidenceRegistry) SetStep(step int) error {
	return errNotImplemented
}

// RegisterAlert registers one alert bound to an advisory revision.
func (r *FalsePositiveEvidenceRegistry) RegisterAlert(alertID, advisoryID string, revision int) (AlertRecord, error) {
	return AlertRecord{}, errNotImplemented
}

// AlertOf returns one alert record.
func (r *FalsePositiveEvidenceRegistry) AlertOf(alertID string) (AlertRecord, bool) {
	return AlertRecord{}, false
}

// SubmitEvidence adds one piece of evidence to an alert.
func (r *FalsePositiveEvidenceRegistry) SubmitEvidence(alertID, evidenceID, class, originID string, ttlSteps int) (Evidence, error) {
	return Evidence{}, errNotImplemented
}

// WithdrawEvidence retires one effective evidence entry.
func (r *FalsePositiveEvidenceRegistry) WithdrawEvidence(alertID, evidenceID string) (Evidence, error) {
	return Evidence{}, errNotImplemented
}

// EvidenceOf lists the retained evidence of one alert in ascending id order.
func (r *FalsePositiveEvidenceRegistry) EvidenceOf(alertID string) ([]Evidence, error) {
	return nil, errNotImplemented
}

// EffectiveClasses lists the distinct classes of currently effective evidence.
func (r *FalsePositiveEvidenceRegistry) EffectiveClasses(alertID string) ([]string, error) {
	return nil, errNotImplemented
}

// Verdict derives the conclusion of one alert from its effective evidence.
func (r *FalsePositiveEvidenceRegistry) Verdict(alertID string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// ExpireDue sweeps due evidence and returns the alerts whose conclusion or
// effective evidence set changed, in ascending id order.
func (r *FalsePositiveEvidenceRegistry) ExpireDue() []string {
	return nil
}

// NotifyRevision advances one advisory revision and invalidates derived verdicts.
func (r *FalsePositiveEvidenceRegistry) NotifyRevision(advisoryID string, revision int) ([]string, error) {
	return nil, errNotImplemented
}

// Audit returns the audit trail in sequence order.
func (r *FalsePositiveEvidenceRegistry) Audit() []RegistryAuditEvent {
	return nil
}

// Snapshot exports alerts, evidence, the current step and audit events.
func (r *FalsePositiveEvidenceRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (r *FalsePositiveEvidenceRegistry) Restore(data []byte) error {
	return errNotImplemented
}
