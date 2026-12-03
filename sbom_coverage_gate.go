package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidComponent = errors.New("invalid component identity")
	ErrRosterLimit      = errors.New("roster limit reached")
	ErrComponentLimit   = errors.New("declared component limit reached")
	ErrCoverageRange    = errors.New("coverage threshold out of range")
	ErrEmptyRoster      = errors.New("roster is empty")
	ErrNoSBOM           = errors.New("no software list submitted")
	ErrBadSnapshot      = errors.New("malformed coverage snapshot")
)

// Unknown component sources.
const (
	UnknownUncovered  = "uncovered"
	UnknownUndeclared = "undeclared"
)

// Report and gate reason codes.
const (
	ReasonUnknownComponents      = "unknown_components"
	ReasonCoverageBelowThreshold = "coverage_below_threshold"
	GateOK                       = "ok"
	GateNoVerdict                = "no_verdict"
	GateStaleVerdict             = "stale_verdict"
)

// Audit event kinds.
const (
	EventRosterAdded   = "roster_component_added"
	EventSbomSubmitted = "sbom_submitted"
	EventPolicyChanged = "policy_changed"
	EventEvaluated     = "evaluated"
)

// GateConfig fixes the limits of the coverage gate.
type GateConfig struct {
	MaxRoster     int
	MaxComponents int
	MaxUnknown    int
}

// ComponentID is one component identity.
type ComponentID struct {
	Ecosystem string
	Name      string
	Version   string
}

// Policy is one coverage threshold revision.
type Policy struct {
	Revision       int
	MinCoverageBps int
}

// UnknownEntry is one component that is not cleanly covered.
type UnknownEntry struct {
	ID   ComponentID
	Kind string
}

// CoverageReport is the result of one coverage evaluation.
type CoverageReport struct {
	PolicyRevision   int
	RosterRevision   int
	SbomRevision     int
	RosterSize       int
	DeclaredSize     int
	Covered          int
	CoverageBps      int
	Unknown          []UnknownEntry
	UnknownTotal     int
	UnknownTruncated bool
	Pass             bool
	ReasonCode       string
	Stale            bool
}

// AuditEvent is one ordered record of a gate change.
type AuditEvent struct {
	Seq      int64
	Kind     string
	Revision int
}

// SbomCoverageGate owns the roster, the latest software list and the verdict.
type SbomCoverageGate struct {
	cfg GateConfig
	mu  sync.Mutex
}

// NewSbomCoverageGate builds an empty module with the given limits.
func NewSbomCoverageGate(cfg GateConfig) *SbomCoverageGate {
	return &SbomCoverageGate{cfg: cfg}
}

// Config returns the limits the module was built with.
func (g *SbomCoverageGate) Config() GateConfig {
	return GateConfig{}
}

// AddRosterComponent adds one identity to the locked roster.
func (g *SbomCoverageGate) AddRosterComponent(id ComponentID) (int, error) {
	return 0, errNotImplemented
}

// RosterSize returns the number of roster entries.
func (g *SbomCoverageGate) RosterSize() int {
	return 0
}

// SubmitSBOM replaces the latest declared component set.
func (g *SbomCoverageGate) SubmitSBOM(ids []ComponentID) (int, error) {
	return 0, errNotImplemented
}

// SbomSize returns the number of declared component identities.
func (g *SbomCoverageGate) SbomSize() int {
	return 0
}

// SetPolicy publishes a new coverage threshold revision.
func (g *SbomCoverageGate) SetPolicy(minCoverageBps int) (Policy, error) {
	return Policy{}, errNotImplemented
}

// Policy returns the current policy.
func (g *SbomCoverageGate) Policy() Policy {
	return Policy{}
}

// Evaluate computes and stores one coverage report.
func (g *SbomCoverageGate) Evaluate() (CoverageReport, error) {
	return CoverageReport{}, errNotImplemented
}

// Verdict returns the most recent report with its staleness flag.
func (g *SbomCoverageGate) Verdict() (CoverageReport, bool) {
	return CoverageReport{}, false
}

// Gate reports whether a fresh passing verdict exists.
func (g *SbomCoverageGate) Gate() (bool, string) {
	return false, ""
}

// UnknownComponents returns the unknown identities of the last report.
func (g *SbomCoverageGate) UnknownComponents() []ComponentID {
	return nil
}

// AuditEvents returns the ordered audit trail.
func (g *SbomCoverageGate) AuditEvents() []AuditEvent {
	return nil
}

// Snapshot exports roster, declared set, policy, revisions and last report.
func (g *SbomCoverageGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot as a whole.
func (g *SbomCoverageGate) Restore(data []byte) error {
	return errNotImplemented
}
