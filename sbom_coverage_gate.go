package task

import (
	"encoding/json"
	"errors"
	"strings"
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

	roster      []ComponentID
	rosterSet   map[ComponentID]struct{}
	rosterRev   int
	declared    []ComponentID
	declaredSet map[ComponentID]struct{}
	declaredRev int
	submitted   bool
	policy      Policy
	report      *CoverageReport
	audit       []AuditEvent
	auditSeq    int64
}

// NewSbomCoverageGate builds an empty module with the given limits.
func NewSbomCoverageGate(cfg GateConfig) *SbomCoverageGate {
	return &SbomCoverageGate{
		cfg:         cfg,
		rosterSet:   make(map[ComponentID]struct{}),
		declaredSet: make(map[ComponentID]struct{}),
		policy:      Policy{Revision: 1, MinCoverageBps: 10000},
	}
}

// Config returns the limits the module was built with.
func (g *SbomCoverageGate) Config() GateConfig {
	return g.cfg
}

func normalizeComponent(id ComponentID) (ComponentID, error) {
	id.Ecosystem = strings.TrimSpace(id.Ecosystem)
	id.Name = strings.TrimSpace(id.Name)
	id.Version = strings.TrimSpace(id.Version)
	if id.Ecosystem == "" || id.Name == "" || id.Version == "" {
		return ComponentID{}, ErrInvalidComponent
	}
	return id, nil
}

func cloneReport(report CoverageReport) CoverageReport {
	copied := report
	if report.Unknown != nil {
		copied.Unknown = append([]UnknownEntry(nil), report.Unknown...)
	}
	return copied
}

func (g *SbomCoverageGate) recordLocked(kind string, revision int) {
	g.auditSeq++
	g.audit = append(g.audit, AuditEvent{
		Seq:      g.auditSeq,
		Kind:     kind,
		Revision: revision,
	})
}

func (g *SbomCoverageGate) staleLocked(report *CoverageReport) bool {
	return report.RosterRevision != g.rosterRev ||
		report.SbomRevision != g.declaredRev ||
		report.PolicyRevision != g.policy.Revision
}

// AddRosterComponent adds one identity to the locked roster.
func (g *SbomCoverageGate) AddRosterComponent(id ComponentID) (int, error) {
	id, err := normalizeComponent(id)
	if err != nil {
		return 0, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.rosterSet[id]; exists {
		return g.rosterRev, nil
	}
	if len(g.roster) >= g.cfg.MaxRoster {
		return 0, ErrRosterLimit
	}

	g.roster = append(g.roster, id)
	g.rosterSet[id] = struct{}{}
	g.rosterRev++
	g.recordLocked(EventRosterAdded, g.rosterRev)
	return g.rosterRev, nil
}

// RosterSize returns the number of roster entries.
func (g *SbomCoverageGate) RosterSize() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.roster)
}

// SubmitSBOM replaces the latest declared component set.
func (g *SbomCoverageGate) SubmitSBOM(ids []ComponentID) (int, error) {
	unique := make([]ComponentID, 0, len(ids))
	seen := make(map[ComponentID]struct{}, len(ids))
	for _, id := range ids {
		id, err := normalizeComponent(id)
		if err != nil {
			return 0, err
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if len(unique) > g.cfg.MaxComponents {
		return 0, ErrComponentLimit
	}

	g.declared = unique
	g.declaredSet = seen
	g.declaredRev++
	g.submitted = true
	g.recordLocked(EventSbomSubmitted, g.declaredRev)
	return g.declaredRev, nil
}

// SbomSize returns the number of declared component identities.
func (g *SbomCoverageGate) SbomSize() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.declared)
}

// SetPolicy publishes a new coverage threshold revision.
func (g *SbomCoverageGate) SetPolicy(minCoverageBps int) (Policy, error) {
	if minCoverageBps < 0 || minCoverageBps > 10000 {
		return Policy{}, ErrCoverageRange
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.policy.Revision++
	g.policy.MinCoverageBps = minCoverageBps
	g.recordLocked(EventPolicyChanged, g.policy.Revision)
	return g.policy, nil
}

// Policy returns the current policy.
func (g *SbomCoverageGate) Policy() Policy {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.policy
}

// Evaluate computes and stores one coverage report.
func (g *SbomCoverageGate) Evaluate() (CoverageReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(g.roster) == 0 {
		return CoverageReport{}, ErrEmptyRoster
	}
	if !g.submitted {
		return CoverageReport{}, ErrNoSBOM
	}

	covered := 0
	unknownAll := make([]UnknownEntry, 0, len(g.roster)+len(g.declared))
	for _, id := range g.roster {
		if _, declared := g.declaredSet[id]; declared {
			covered++
			continue
		}
		unknownAll = append(unknownAll, UnknownEntry{ID: id, Kind: UnknownUncovered})
	}
	for _, id := range g.declared {
		if _, rostered := g.rosterSet[id]; rostered {
			continue
		}
		unknownAll = append(unknownAll, UnknownEntry{ID: id, Kind: UnknownUndeclared})
	}

	coverageBps := covered * 10000 / len(g.roster)
	unknownTotal := len(unknownAll)

	limit := g.cfg.MaxUnknown
	if limit < 0 {
		limit = 0
	}
	kept := unknownTotal
	if kept > limit {
		kept = limit
	}
	unknown := append([]UnknownEntry(nil), unknownAll[:kept]...)
	truncated := unknownTotal > kept

	pass := unknownTotal == 0 && coverageBps >= g.policy.MinCoverageBps
	reason := ""
	switch {
	case unknownTotal > 0:
		reason = ReasonUnknownComponents
	case coverageBps < g.policy.MinCoverageBps:
		reason = ReasonCoverageBelowThreshold
	}

	report := CoverageReport{
		PolicyRevision:   g.policy.Revision,
		RosterRevision:   g.rosterRev,
		SbomRevision:     g.declaredRev,
		RosterSize:       len(g.roster),
		DeclaredSize:     len(g.declared),
		Covered:          covered,
		CoverageBps:      coverageBps,
		Unknown:          unknown,
		UnknownTotal:     unknownTotal,
		UnknownTruncated: truncated,
		Pass:             pass,
		ReasonCode:       reason,
	}
	g.report = &report
	g.recordLocked(EventEvaluated, g.policy.Revision)
	return cloneReport(report), nil
}

// Verdict returns the most recent report with its staleness flag.
func (g *SbomCoverageGate) Verdict() (CoverageReport, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.report == nil {
		return CoverageReport{}, false
	}
	report := cloneReport(*g.report)
	report.Stale = g.staleLocked(g.report)
	return report, true
}

// Gate reports whether a fresh passing verdict exists.
func (g *SbomCoverageGate) Gate() (bool, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.report == nil {
		return false, GateNoVerdict
	}
	if g.staleLocked(g.report) {
		return false, GateStaleVerdict
	}
	if !g.report.Pass || g.report.UnknownTotal != 0 {
		reason := g.report.ReasonCode
		if g.report.UnknownTotal != 0 {
			reason = ReasonUnknownComponents
		}
		return false, reason
	}
	return true, GateOK
}

// UnknownComponents returns the unknown identities of the last report.
func (g *SbomCoverageGate) UnknownComponents() []ComponentID {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.report == nil || len(g.report.Unknown) == 0 {
		return nil
	}
	unknown := make([]ComponentID, len(g.report.Unknown))
	for i, entry := range g.report.Unknown {
		unknown[i] = entry.ID
	}
	return unknown
}

// AuditEvents returns the ordered audit trail.
func (g *SbomCoverageGate) AuditEvents() []AuditEvent {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.audit) == 0 {
		return nil
	}
	return append([]AuditEvent(nil), g.audit...)
}

type coverageSnapshot struct {
	Version        int             `json:"version"`
	Roster         []ComponentID   `json:"roster"`
	Declared       []ComponentID   `json:"declared"`
	Submitted      bool            `json:"submitted"`
	RosterRevision int             `json:"rosterRevision"`
	SbomRevision   int             `json:"sbomRevision"`
	Policy         Policy          `json:"policy"`
	Report         *CoverageReport `json:"report,omitempty"`
	Audit          []AuditEvent    `json:"audit,omitempty"`
}

// Snapshot exports roster, declared set, policy, revisions and last report.
func (g *SbomCoverageGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap := coverageSnapshot{
		Version:        1,
		Roster:         append([]ComponentID(nil), g.roster...),
		Declared:       append([]ComponentID(nil), g.declared...),
		Submitted:      g.submitted,
		RosterRevision: g.rosterRev,
		SbomRevision:   g.declaredRev,
		Policy:         g.policy,
		Audit:          append([]AuditEvent(nil), g.audit...),
	}
	if g.report != nil {
		report := cloneReport(*g.report)
		snap.Report = &report
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot as a whole.
func (g *SbomCoverageGate) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap coverageSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != 1 {
		return ErrBadSnapshot
	}

	roster := make([]ComponentID, 0, len(snap.Roster))
	rosterSet := make(map[ComponentID]struct{}, len(snap.Roster))
	for _, id := range snap.Roster {
		id, err := normalizeComponent(id)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, duplicate := rosterSet[id]; duplicate {
			return ErrBadSnapshot
		}
		rosterSet[id] = struct{}{}
		roster = append(roster, id)
	}
	if snap.RosterRevision != len(roster) {
		return ErrBadSnapshot
	}

	declared := make([]ComponentID, 0, len(snap.Declared))
	declaredSet := make(map[ComponentID]struct{}, len(snap.Declared))
	for _, id := range snap.Declared {
		id, err := normalizeComponent(id)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, duplicate := declaredSet[id]; duplicate {
			return ErrBadSnapshot
		}
		declaredSet[id] = struct{}{}
		declared = append(declared, id)
	}
	if !snap.Submitted {
		if snap.SbomRevision != 0 || len(declared) != 0 {
			return ErrBadSnapshot
		}
	} else if snap.SbomRevision < 1 {
		return ErrBadSnapshot
	}

	if snap.Policy.Revision < 1 || snap.Policy.MinCoverageBps < 0 || snap.Policy.MinCoverageBps > 10000 {
		return ErrBadSnapshot
	}

	if snap.Report != nil {
		report := *snap.Report
		if report.PolicyRevision < 1 || report.RosterRevision < 0 || report.SbomRevision < 0 ||
			report.RosterSize < 0 || report.DeclaredSize < 0 || report.Covered < 0 ||
			report.Covered > report.RosterSize || report.CoverageBps < 0 || report.CoverageBps > 10000 ||
			report.UnknownTotal < len(report.Unknown) || report.UnknownTotal < 0 {
			return ErrBadSnapshot
		}
		if report.UnknownTruncated && report.UnknownTotal <= len(report.Unknown) {
			return ErrBadSnapshot
		}
		if !report.UnknownTruncated && report.UnknownTotal != len(report.Unknown) {
			return ErrBadSnapshot
		}
		seen := make(map[ComponentID]struct{}, len(report.Unknown))
		for _, entry := range report.Unknown {
			id, err := normalizeComponent(entry.ID)
			if err != nil || id != entry.ID {
				return ErrBadSnapshot
			}
			if entry.Kind != UnknownUncovered && entry.Kind != UnknownUndeclared {
				return ErrBadSnapshot
			}
			if _, duplicate := seen[id]; duplicate {
				return ErrBadSnapshot
			}
			seen[id] = struct{}{}
		}
	}

	for i, event := range snap.Audit {
		if event.Seq != int64(i+1) || event.Kind == "" || event.Revision < 0 {
			return ErrBadSnapshot
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.roster = roster
	g.rosterSet = rosterSet
	g.rosterRev = snap.RosterRevision
	g.declared = declared
	g.declaredSet = declaredSet
	g.declaredRev = snap.SbomRevision
	g.submitted = snap.Submitted
	g.policy = snap.Policy
	g.audit = append([]AuditEvent(nil), snap.Audit...)
	g.auditSeq = int64(len(g.audit))
	if snap.Report == nil {
		g.report = nil
	} else {
		report := cloneReport(*snap.Report)
		g.report = &report
	}
	return nil
}
