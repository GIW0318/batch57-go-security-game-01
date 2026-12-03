package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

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

const snapshotFormatVersion = 1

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

	policy    Policy
	hasPolicy bool

	findings  map[string]Finding
	deadlines map[string]Deadline
	audit     map[string][]AuditEvent
}

// NewPatchDeadlineArbiter builds an empty arbiter with the given limits.
func NewPatchDeadlineArbiter(cfg DeadlineConfig) *PatchDeadlineArbiter {
	return &PatchDeadlineArbiter{
		cfg:       cfg,
		now:       time.Now(),
		findings:  make(map[string]Finding),
		deadlines: make(map[string]Deadline),
		audit:     make(map[string][]AuditEvent),
	}
}

// Config returns the limits the arbiter was built with.
func (p *PatchDeadlineArbiter) Config() DeadlineConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// SetNow moves the clock used by sweeps and state transitions.
func (p *PatchDeadlineArbiter) SetNow(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = now
}

// SetPolicy installs one policy version.
func (p *PatchDeadlineArbiter) SetPolicy(policy Policy) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.hasPolicy && policy.Version == p.policy.Version {
		return ErrInvalidPolicy
	}
	if err := validatePolicy(policy, p.cfg.MaxPolicyEntries); err != nil {
		return err
	}

	p.policy = clonePolicy(policy)
	p.hasPolicy = true
	return nil
}

// Register adds one finding and derives its deadline.
func (p *PatchDeadlineArbiter) Register(findingID, severity, exposure, patchDigest string) (Finding, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.hasPolicy {
		return Finding{}, ErrInvalidPolicy
	}
	if err := validateFindingInput(findingID, severity, exposure, patchDigest); err != nil {
		return Finding{}, err
	}
	if !policyContains(p.policy, severity, exposure) {
		return Finding{}, ErrInvalidFinding
	}
	if _, exists := p.findings[findingID]; exists {
		return Finding{}, ErrFindingExists
	}
	if len(p.findings) >= p.cfg.MaxFindings {
		return Finding{}, ErrFindingLimit
	}

	days := p.policy.Days[severity][exposure]
	deadline := Deadline{
		FindingID:     findingID,
		At:            p.now.Add(time.Duration(days) * 24 * time.Hour),
		PolicyVersion: p.policy.Version,
		Severity:      severity,
		Exposure:      exposure,
		DerivedAt:     p.now,
	}
	finding := Finding{
		ID:            findingID,
		Severity:      severity,
		Exposure:      exposure,
		State:         FindingPending,
		Deadline:      deadline.At,
		PolicyVersion: deadline.PolicyVersion,
		PatchDigest:   patchDigest,
	}

	p.findings[findingID] = finding
	p.deadlines[findingID] = deadline
	p.appendAudit(findingID, EventRegistered, fmt.Sprintf(
		"policy=%s severity=%s exposure=%s deadline=%s digest=%s",
		deadline.PolicyVersion, severity, exposure, formatTime(deadline.At), patchDigest,
	))
	return finding, nil
}

// Reassess records a new severity and exposure without reissuing the deadline.
func (p *PatchDeadlineArbiter) Reassess(findingID, severity, exposure string) (Deadline, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	finding, ok := p.findings[findingID]
	if !ok {
		return Deadline{}, ErrFindingNotFound
	}
	if finding.State == FindingVerified {
		return Deadline{}, ErrNotEligible
	}
	if !p.hasPolicy {
		return Deadline{}, ErrInvalidPolicy
	}
	if strings.TrimSpace(severity) == "" || strings.TrimSpace(exposure) == "" {
		return Deadline{}, ErrInvalidFinding
	}
	if !policyContains(p.policy, severity, exposure) {
		return Deadline{}, ErrInvalidFinding
	}

	finding.Severity = severity
	finding.Exposure = exposure
	p.findings[findingID] = finding
	deadline := p.deadlines[findingID]
	p.appendAudit(findingID, EventReassessed, fmt.Sprintf(
		"severity=%s exposure=%s policy=%s deadline=%s policy_version=%s",
		severity, exposure, p.policy.Version, formatTime(deadline.At), deadline.PolicyVersion,
	))
	return deadline, nil
}

// Sweep marks due findings as overdue and returns their identifiers.
func (p *PatchDeadlineArbiter) Sweep() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	transitions := make([]string, 0)
	for id, finding := range p.findings {
		switch {
		case finding.State == FindingPending && p.now.After(finding.Deadline):
			finding.State = FindingOverdue
			p.findings[id] = finding
			p.appendAudit(id, EventOverdue, "deadline="+formatTime(finding.Deadline))
			transitions = append(transitions, id)
		case finding.State == FindingException && !p.now.Before(finding.ExceptionUntil):
			until := finding.ExceptionUntil
			finding.State = FindingOverdue
			finding.ExceptionUntil = time.Time{}
			p.findings[id] = finding
			p.appendAudit(id, EventExceptionEnd, fmt.Sprintf(
				"until=%s deadline=%s", formatTime(until), formatTime(finding.Deadline),
			))
			transitions = append(transitions, id)
		}
	}
	sort.Strings(transitions)
	return transitions
}

// GrantException defers one pending finding until the given absolute time.
func (p *PatchDeadlineArbiter) GrantException(findingID string, until time.Time) (Finding, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	finding, ok := p.findings[findingID]
	if !ok {
		return Finding{}, ErrFindingNotFound
	}

	switch finding.State {
	case FindingOverdue, FindingVerified:
		return Finding{}, ErrNotEligible
	case FindingException:
		if !p.now.Before(finding.ExceptionUntil) {
			p.expireException(findingID, &finding)
			return Finding{}, ErrNotEligible
		}
		return Finding{}, ErrExceptionActive
	}

	if finding.State != FindingPending {
		return Finding{}, ErrNotEligible
	}
	if p.now.After(finding.Deadline) {
		finding.State = FindingOverdue
		p.findings[findingID] = finding
		p.appendAudit(findingID, EventOverdue, "deadline="+formatTime(finding.Deadline))
		return Finding{}, ErrNotEligible
	}
	if !p.exceptionRangeValid(until) {
		return Finding{}, ErrExceptionRange
	}

	finding.State = FindingException
	finding.ExceptionUntil = until
	p.findings[findingID] = finding
	p.appendAudit(findingID, EventException, fmt.Sprintf(
		"until=%s deadline=%s", formatTime(until), formatTime(finding.Deadline),
	))
	return finding, nil
}

// SubmitEvidence verifies one finding when the patch digest matches.
func (p *PatchDeadlineArbiter) SubmitEvidence(findingID, patchDigest string) (Finding, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if strings.TrimSpace(patchDigest) == "" {
		return Finding{}, ErrInvalidEvidence
	}
	finding, ok := p.findings[findingID]
	if !ok {
		return Finding{}, ErrFindingNotFound
	}
	if patchDigest != finding.PatchDigest {
		return Finding{}, ErrEvidenceMismatch
	}
	if finding.State == FindingVerified {
		return finding, nil
	}

	finding.State = FindingVerified
	finding.VerifiedAt = p.now
	finding.EvidenceDigest = patchDigest
	finding.ExceptionUntil = time.Time{}
	p.findings[findingID] = finding
	p.appendAudit(findingID, EventVerified, fmt.Sprintf(
		"digest=%s verified_at=%s", patchDigest, formatTime(finding.VerifiedAt),
	))
	return finding, nil
}

// FindingOf returns one finding record.
func (p *PatchDeadlineArbiter) FindingOf(findingID string) (Finding, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	finding, ok := p.findings[findingID]
	return finding, ok
}

// DeadlineOf returns the issued deadline of one finding.
func (p *PatchDeadlineArbiter) DeadlineOf(findingID string) (Deadline, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	deadline, ok := p.deadlines[findingID]
	return deadline, ok
}

// OverdueList lists overdue findings ordered by identifier.
func (p *PatchDeadlineArbiter) OverdueList() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	ids := make([]string, 0)
	for id, finding := range p.findings {
		if finding.State == FindingOverdue {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// AuditTrail returns the ordered audit events of one finding.
func (p *PatchDeadlineArbiter) AuditTrail(findingID string) []AuditEvent {
	p.mu.Lock()
	defer p.mu.Unlock()

	events := p.audit[findingID]
	if len(events) == 0 {
		return nil
	}
	out := make([]AuditEvent, len(events))
	copy(out, events)
	return out
}

type snapshotPayload struct {
	Version   int          `json:"version"`
	Policy    *Policy      `json:"policy,omitempty"`
	Findings  []Finding    `json:"findings"`
	Deadlines []Deadline   `json:"deadlines"`
	Audit     []AuditEvent `json:"audit"`
}

// Snapshot exports policies, findings and audit events.
func (p *PatchDeadlineArbiter) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	ids := make([]string, 0, len(p.findings))
	for id := range p.findings {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	findings := make([]Finding, 0, len(ids))
	deadlines := make([]Deadline, 0, len(ids))
	audit := make([]AuditEvent, 0)
	for _, id := range ids {
		findings = append(findings, p.findings[id])
		deadlines = append(deadlines, p.deadlines[id])
		audit = append(audit, p.audit[id]...)
	}

	payload := snapshotPayload{
		Version:   snapshotFormatVersion,
		Findings:  findings,
		Deadlines: deadlines,
		Audit:     audit,
	}
	if p.hasPolicy {
		policy := clonePolicy(p.policy)
		payload.Policy = &policy
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the arbiter content from a snapshot.
func (p *PatchDeadlineArbiter) Restore(data []byte) error {
	var payload snapshotPayload
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if err := ensureEOF(decoder); err != nil {
		return ErrBadSnapshot
	}

	state, err := p.validatedSnapshotState(payload)
	if err != nil {
		return ErrBadSnapshot
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.hasPolicy = state.hasPolicy
	p.policy = state.policy
	p.findings = state.findings
	p.deadlines = state.deadlines
	p.audit = state.audit
	return nil
}

type restoredState struct {
	hasPolicy bool
	policy    Policy
	findings  map[string]Finding
	deadlines map[string]Deadline
	audit     map[string][]AuditEvent
}

func (p *PatchDeadlineArbiter) validatedSnapshotState(payload snapshotPayload) (restoredState, error) {
	var zero restoredState
	if payload.Version != snapshotFormatVersion {
		return zero, ErrBadSnapshot
	}

	state := restoredState{
		findings:  make(map[string]Finding, len(payload.Findings)),
		deadlines: make(map[string]Deadline, len(payload.Deadlines)),
		audit:     make(map[string][]AuditEvent),
	}
	if payload.Policy != nil {
		if err := validatePolicy(*payload.Policy, p.cfg.MaxPolicyEntries); err != nil {
			return zero, err
		}
		state.hasPolicy = true
		state.policy = clonePolicy(*payload.Policy)
	}
	if len(payload.Findings) > p.cfg.MaxFindings {
		return zero, ErrBadSnapshot
	}
	if len(payload.Findings) > 0 && !state.hasPolicy {
		return zero, ErrBadSnapshot
	}

	for _, finding := range payload.Findings {
		if err := validateFindingInput(finding.ID, finding.Severity, finding.Exposure, finding.PatchDigest); err != nil {
			return zero, err
		}
		if _, exists := state.findings[finding.ID]; exists {
			return zero, ErrBadSnapshot
		}
		if finding.Deadline.IsZero() || finding.PolicyVersion == "" {
			return zero, ErrBadSnapshot
		}
		switch finding.State {
		case FindingPending, FindingOverdue:
			if !finding.ExceptionUntil.IsZero() || !finding.VerifiedAt.IsZero() || finding.EvidenceDigest != "" {
				return zero, ErrBadSnapshot
			}
		case FindingException:
			if finding.ExceptionUntil.IsZero() || !finding.VerifiedAt.IsZero() || finding.EvidenceDigest != "" {
				return zero, ErrBadSnapshot
			}
		case FindingVerified:
			if finding.VerifiedAt.IsZero() || finding.EvidenceDigest != finding.PatchDigest || !finding.ExceptionUntil.IsZero() {
				return zero, ErrBadSnapshot
			}
		default:
			return zero, ErrBadSnapshot
		}
		state.findings[finding.ID] = finding
	}

	for _, deadline := range payload.Deadlines {
		if deadline.FindingID == "" || deadline.At.IsZero() || deadline.PolicyVersion == "" ||
			deadline.Severity == "" || deadline.Exposure == "" || deadline.DerivedAt.IsZero() {
			return zero, ErrBadSnapshot
		}
		finding, ok := state.findings[deadline.FindingID]
		if !ok {
			return zero, ErrBadSnapshot
		}
		if _, exists := state.deadlines[deadline.FindingID]; exists {
			return zero, ErrBadSnapshot
		}
		if deadline.PolicyVersion != finding.PolicyVersion || !deadline.At.Equal(finding.Deadline) {
			return zero, ErrBadSnapshot
		}
		state.deadlines[deadline.FindingID] = deadline
	}
	for id := range state.findings {
		if _, ok := state.deadlines[id]; !ok {
			return zero, ErrBadSnapshot
		}
	}

	lastSeq := make(map[string]int64, len(state.findings))
	for _, event := range payload.Audit {
		if _, ok := state.findings[event.FindingID]; !ok || event.Seq <= 0 || event.Kind == "" || event.At.IsZero() {
			return zero, ErrBadSnapshot
		}
		if !knownEventKind(event.Kind) {
			return zero, ErrBadSnapshot
		}
		if event.Seq <= lastSeq[event.FindingID] {
			return zero, ErrBadSnapshot
		}
		lastSeq[event.FindingID] = event.Seq
		state.audit[event.FindingID] = append(state.audit[event.FindingID], event)
	}
	for id := range state.findings {
		events := state.audit[id]
		if len(events) == 0 || events[0].Kind != EventRegistered {
			return zero, ErrBadSnapshot
		}
	}

	return state, nil
}

func validatePolicy(policy Policy, maxEntries int) error {
	if strings.TrimSpace(policy.Version) == "" || len(policy.Days) == 0 {
		return ErrInvalidPolicy
	}

	entries := 0
	for severity, exposures := range policy.Days {
		if strings.TrimSpace(severity) == "" || len(exposures) == 0 {
			return ErrInvalidPolicy
		}
		for exposure, days := range exposures {
			if strings.TrimSpace(exposure) == "" || days <= 0 {
				return ErrInvalidPolicy
			}
			entries++
			if entries > maxEntries {
				return ErrInvalidPolicy
			}
		}
	}
	if entries == 0 {
		return ErrInvalidPolicy
	}
	return nil
}

func validateFindingInput(findingID, severity, exposure, patchDigest string) error {
	if strings.TrimSpace(findingID) == "" ||
		strings.TrimSpace(severity) == "" ||
		strings.TrimSpace(exposure) == "" ||
		strings.TrimSpace(patchDigest) == "" {
		return ErrInvalidFinding
	}
	return nil
}

func policyContains(policy Policy, severity, exposure string) bool {
	exposures, ok := policy.Days[severity]
	if !ok {
		return false
	}
	days, ok := exposures[exposure]
	return ok && days > 0
}

func clonePolicy(policy Policy) Policy {
	clone := Policy{Version: policy.Version, Days: make(map[string]map[string]int, len(policy.Days))}
	for severity, exposures := range policy.Days {
		copied := make(map[string]int, len(exposures))
		for exposure, days := range exposures {
			copied[exposure] = days
		}
		clone.Days[severity] = copied
	}
	return clone
}

func (p *PatchDeadlineArbiter) exceptionRangeValid(until time.Time) bool {
	if until.IsZero() || p.cfg.MaxExceptionDays <= 0 || !until.After(p.now) {
		return false
	}
	limit := p.now.Add(time.Duration(p.cfg.MaxExceptionDays) * 24 * time.Hour)
	return !until.After(limit)
}

func (p *PatchDeadlineArbiter) expireException(findingID string, finding *Finding) {
	until := finding.ExceptionUntil
	finding.State = FindingOverdue
	finding.ExceptionUntil = time.Time{}
	p.findings[findingID] = *finding
	p.appendAudit(findingID, EventExceptionEnd, fmt.Sprintf(
		"until=%s deadline=%s", formatTime(until), formatTime(finding.Deadline),
	))
}

func (p *PatchDeadlineArbiter) appendAudit(findingID, kind, detail string) {
	seq := int64(1)
	if events := p.audit[findingID]; len(events) > 0 {
		seq = events[len(events)-1].Seq + 1
	}
	p.audit[findingID] = append(p.audit[findingID], AuditEvent{
		FindingID: findingID,
		Seq:       seq,
		Kind:      kind,
		Detail:    detail,
		At:        p.now,
	})
}

func knownEventKind(kind string) bool {
	switch kind {
	case EventRegistered, EventReassessed, EventOverdue, EventException, EventExceptionEnd, EventVerified:
		return true
	default:
		return false
	}
}

func ensureEOF(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("trailing snapshot data")
	}
	return err
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}
