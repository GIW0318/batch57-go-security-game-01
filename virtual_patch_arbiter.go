package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidAdvisory   = errors.New("invalid advisory")
	ErrAdvisoryExists    = errors.New("advisory already exists")
	ErrAdvisoryNotFound  = errors.New("advisory not found")
	ErrAdvisoryLimit     = errors.New("advisory limit reached")
	ErrAdvisoryWithdrawn = errors.New("advisory withdrawn")
	ErrInvalidVersion    = errors.New("invalid version")
	ErrVersionRange      = errors.New("invalid version range")
	ErrInvalidRule       = errors.New("invalid rule")
	ErrRuleExists        = errors.New("rule already exists")
	ErrRuleNotFound      = errors.New("rule not found")
	ErrRuleLimit         = errors.New("rule limit reached")
	ErrRuleState         = errors.New("rule state conflict")
	ErrInvalidAsset      = errors.New("invalid asset")
	ErrAssetNotFound     = errors.New("asset not found")
	ErrAssetLimit        = errors.New("asset limit reached")
	ErrInvalidProof      = errors.New("invalid fix proof")
	ErrProofExists       = errors.New("fix proof already exists")
	ErrProofLimit        = errors.New("fix proof limit reached")
	ErrInvalidRequest    = errors.New("invalid request")
	ErrRetireReason      = errors.New("retire reason required")
	ErrBadSnapshot       = errors.New("malformed patch snapshot")
)

// Rule states.
const (
	RuleCandidate = "candidate"
	RuleActive    = "active"
	RuleRetired   = "retired"
)

// Verdict codes.
const (
	CodeBlocked      = "blocked"
	CodeProofPresent = "proof_present"
	CodeNotAffected  = "not_affected"
)

// Audit events.
const (
	AuditFixProof          = "fix_proof"
	AuditManualRetire      = "manual_retire"
	AuditAdvisoryWithdrawn = "advisory_withdrawn"
)

// PatchConfig carries the hard limits of the arbiter.
type PatchConfig struct {
	MaxAdvisories int
	MaxRules      int
	MaxAssets     int
	MaxProofs     int
	MaxAudit      int
}

// Advisory is one published affected range with its generation.
type Advisory struct {
	ID              string
	MinVersion      string
	MaxVersion      string
	Generation      int
	Withdrawn       bool
	WithdrawnReason string
}

// Rule is one virtual patch rule and its retirement bookkeeping.
type Rule struct {
	ID                 string
	AdvisoryID         string
	MinVersion         string
	MaxVersion         string
	Generation         int
	AdvisoryGeneration int
	State              string
	RetiredReason      string
	RetiredDigest      string
}

// AssetState is one protected asset with its version and artifact digest.
type AssetState struct {
	ID      string
	Version string
	Digest  string
}

// Proof is one fix proof bound to an asset and an artifact digest.
type Proof struct {
	ID      string
	AssetID string
	Digest  string
}

// Verdict is the outcome of one request evaluation.
type Verdict struct {
	RequestID          string
	AssetID            string
	Blocked            bool
	RuleID             string
	RuleGeneration     int
	AdvisoryGeneration int
	Code               string
}

// AuditRecord is one append-only retirement record.
type AuditRecord struct {
	Seq    int
	RuleID string
	Event  string
	Digest string
	Reason string
}

// VirtualPatchArbiter owns advisories, rules, assets, fix proofs and the
// request verdicts derived from them.
type VirtualPatchArbiter struct {
	cfg PatchConfig
	mu  sync.Mutex
}

// NewVirtualPatchArbiter builds an empty arbiter with the given limits.
func NewVirtualPatchArbiter(cfg PatchConfig) *VirtualPatchArbiter {
	return &VirtualPatchArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *VirtualPatchArbiter) Config() PatchConfig {
	return a.cfg
}

// RegisterAdvisory adds one affected version range.
func (a *VirtualPatchArbiter) RegisterAdvisory(advisoryID, minVersion, maxVersion string) (Advisory, error) {
	return Advisory{}, errNotImplemented
}

// AdvanceAdvisory moves one advisory to its next generation.
func (a *VirtualPatchArbiter) AdvanceAdvisory(advisoryID string) (Advisory, error) {
	return Advisory{}, errNotImplemented
}

// NarrowAdvisory shrinks the display range of one advisory.
func (a *VirtualPatchArbiter) NarrowAdvisory(advisoryID, minVersion, maxVersion string) (Advisory, error) {
	return Advisory{}, errNotImplemented
}

// WithdrawAdvisory withdraws one advisory and retires its rules.
func (a *VirtualPatchArbiter) WithdrawAdvisory(advisoryID, reason string) (Advisory, error) {
	return Advisory{}, errNotImplemented
}

// RegisterRule adds one candidate virtual patch rule.
func (a *VirtualPatchArbiter) RegisterRule(ruleID, advisoryID, minVersion, maxVersion string) (Rule, error) {
	return Rule{}, errNotImplemented
}

// ActivateRule moves one candidate rule into effect.
func (a *VirtualPatchArbiter) ActivateRule(ruleID string) (Rule, error) {
	return Rule{}, errNotImplemented
}

// RetireRule retires one rule with a reason and keeps the record.
func (a *VirtualPatchArbiter) RetireRule(ruleID, reason string) (Rule, error) {
	return Rule{}, errNotImplemented
}

// RecertifyRule bumps one active rule generation and pins it to the current
// advisory generation.
func (a *VirtualPatchArbiter) RecertifyRule(ruleID string) (Rule, error) {
	return Rule{}, errNotImplemented
}

// UpdateAsset records the current version and digest of one asset.
func (a *VirtualPatchArbiter) UpdateAsset(assetID, version, digest string) (AssetState, error) {
	return AssetState{}, errNotImplemented
}

// SubmitFixProof records a fix proof for one asset digest.
func (a *VirtualPatchArbiter) SubmitFixProof(proofID, assetID, digest string) (Proof, error) {
	return Proof{}, errNotImplemented
}

// Evaluate returns the verdict for one request against one asset.
func (a *VirtualPatchArbiter) Evaluate(requestID, assetID string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// RuleStateOf returns one rule record.
func (a *VirtualPatchArbiter) RuleStateOf(ruleID string) (Rule, bool) {
	return Rule{}, false
}

// AdvisoryStateOf returns one advisory record.
func (a *VirtualPatchArbiter) AdvisoryStateOf(advisoryID string) (Advisory, bool) {
	return Advisory{}, false
}

// ActiveRules lists the rules that still take part in verdicts.
func (a *VirtualPatchArbiter) ActiveRules() []Rule {
	return nil
}

// AuditRecords lists every retirement record in sequence order.
func (a *VirtualPatchArbiter) AuditRecords() []AuditRecord {
	return nil
}

// AuditForRule lists the retirement records of one rule.
func (a *VirtualPatchArbiter) AuditForRule(ruleID string) []AuditRecord {
	return nil
}

// Snapshot exports advisories, rules, assets, proofs and audit records.
func (a *VirtualPatchArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (a *VirtualPatchArbiter) Restore(data []byte) error {
	return errNotImplemented
}
