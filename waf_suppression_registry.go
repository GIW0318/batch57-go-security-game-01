package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidTenant       = errors.New("invalid tenant")
	ErrInvalidFingerprint  = errors.New("invalid suppression fingerprint")
	ErrInvalidTTL          = errors.New("invalid suppression ttl")
	ErrSuppressionQuota    = errors.New("suppression quota exceeded")
	ErrSuppressionNotFound = errors.New("suppression not found")
	ErrSuppressionState    = errors.New("suppression state conflict")
	ErrRevisionStale       = errors.New("rule revision not greater than current")
	ErrInvalidHit          = errors.New("invalid hit observation")
	ErrBadSnapshot         = errors.New("malformed suppression snapshot")
)

// Suppression entry states.
const (
	SuppressionActive  = "active"
	SuppressionPending = "pending"
	SuppressionExpired = "expired"
)

// Hit verdict reasons.
const (
	ReasonSuppressed = "suppressed"
	ReasonPending    = "pending_confirmation"
	ReasonBlocked    = "blocked"
)

// Audit event kinds.
const (
	AuditRegistered = "suppression_registered"
	AuditPending    = "suppression_pending"
	AuditConfirmed  = "suppression_confirmed"
	AuditExpired    = "suppression_expired"
)

// SuppressionConfig carries the hard limits of the module.
type SuppressionConfig struct {
	MaxPerTenant int
	MaxTTLHours  int
}

// SuppressionFingerprint is the three part identity of one suppression.
type SuppressionFingerprint struct {
	RuleID       string
	ParamName    string
	PathTemplate string
}

// HitObservation is one rule hit that asks for suppression.
type HitObservation struct {
	Tenant    string
	RuleID    string
	ParamName string
	Path      string
}

// SuppressionEntry is one registered suppression and its binding revision.
type SuppressionEntry struct {
	Tenant      string
	Fingerprint SuppressionFingerprint
	State       string
	Revision    int64
	CreatedAt   time.Time
	ExpiresAt   time.Time
	ConfirmedAt time.Time
}

// HitVerdict is the decision for one observed hit.
type HitVerdict struct {
	Suppressed  bool
	Reason      string
	Fingerprint SuppressionFingerprint
	Revision    int64
}

// RevisionResult reports what one revision advance changed.
type RevisionResult struct {
	Tenant         string
	Revision       int64
	MovedToPending int
}

// QuotaUsage reports suppression entries occupying the tenant quota.
type QuotaUsage struct {
	Tenant string
	Used   int
	Limit  int
}

// AuditEvent is one append only suppression audit record.
type AuditEvent struct {
	Kind        string
	Tenant      string
	Fingerprint SuppressionFingerprint
	Revision    int64
	At          time.Time
}

// WafSuppressionRegistry owns suppression entries and rule revisions per tenant.
type WafSuppressionRegistry struct {
	cfg SuppressionConfig
	now time.Time
	mu  sync.Mutex
}

// NewWafSuppressionRegistry builds an empty registry with the given limits.
func NewWafSuppressionRegistry(cfg SuppressionConfig) *WafSuppressionRegistry {
	return &WafSuppressionRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *WafSuppressionRegistry) Config() SuppressionConfig {
	return r.cfg
}

// SetNow moves the module clock used for expiry comparison.
func (r *WafSuppressionRegistry) SetNow(now time.Time) {
	r.now = now
}

// RegisterSuppression registers one suppression for an exact fingerprint.
func (r *WafSuppressionRegistry) RegisterSuppression(tenant string, fp SuppressionFingerprint, ttlHours int) (SuppressionEntry, error) {
	return SuppressionEntry{}, errNotImplemented
}

// EvaluateHit decides whether one rule hit may pass under a suppression.
func (r *WafSuppressionRegistry) EvaluateHit(hit HitObservation) (HitVerdict, error) {
	return HitVerdict{}, errNotImplemented
}

// AdvanceRevision moves the tenant rule revision forward.
func (r *WafSuppressionRegistry) AdvanceRevision(tenant string, revision int64) (RevisionResult, error) {
	return RevisionResult{}, errNotImplemented
}

// ConfirmPending re-binds one pending suppression to the current revision.
func (r *WafSuppressionRegistry) ConfirmPending(tenant string, fp SuppressionFingerprint) (SuppressionEntry, error) {
	return SuppressionEntry{}, errNotImplemented
}

// RevisionOf returns the current rule revision of one tenant.
func (r *WafSuppressionRegistry) RevisionOf(tenant string) (int64, bool) {
	return 0, false
}

// QuotaUsage returns how many suppression entries occupy the tenant quota.
func (r *WafSuppressionRegistry) QuotaUsage(tenant string) (QuotaUsage, error) {
	return QuotaUsage{}, errNotImplemented
}

// EntryOf returns the suppression registered for one fingerprint.
func (r *WafSuppressionRegistry) EntryOf(tenant string, fp SuppressionFingerprint) (SuppressionEntry, bool) {
	return SuppressionEntry{}, false
}

// Entries lists the suppressions of one tenant in stable order.
func (r *WafSuppressionRegistry) Entries(tenant string) []SuppressionEntry {
	return nil
}

// SweepExpired turns every reached suppression into the expired state.
func (r *WafSuppressionRegistry) SweepExpired() []SuppressionEntry {
	return nil
}

// AuditEvents returns the append only audit trail.
func (r *WafSuppressionRegistry) AuditEvents() []AuditEvent {
	return nil
}

// Snapshot exports revisions, suppressions and audit events.
func (r *WafSuppressionRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (r *WafSuppressionRegistry) Restore(data []byte) error {
	return errNotImplemented
}
