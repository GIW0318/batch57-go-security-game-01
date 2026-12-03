package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

var (
	ErrInvalidConfig    = errors.New("invalid gate config")
	ErrInvalidSnapshot  = errors.New("invalid scan snapshot")
	ErrInvalidDigest    = errors.New("invalid lock digest")
	ErrFindingRange     = errors.New("finding counts out of range")
	ErrSnapshotExists   = errors.New("scan snapshot already registered")
	ErrSnapshotLimit    = errors.New("scan snapshot limit reached")
	ErrInvalidBuild     = errors.New("invalid build id")
	ErrBuildExists      = errors.New("build already registered")
	ErrBuildLimit       = errors.New("build limit reached")
	ErrBuildNotFound    = errors.New("build not found")
	ErrSnapshotNotFound = errors.New("scan snapshot not found")
	ErrDigestMismatch   = errors.New("lock digest does not match snapshot")
	ErrPolicyVersion    = errors.New("policy version must increase")
	ErrBadSnapshot      = errors.New("malformed gate snapshot")
)

// Build states.
const (
	BuildPendingPin    = "pending_pin"
	BuildPinned        = "pinned"
	BuildReleasable    = "releasable"
	BuildPendingRescan = "pending_rescan"
	BuildBlocked       = "blocked"
)

// Decision values.
const (
	DecisionPending = "pending"
	DecisionAllow   = "allow"
	DecisionRescan  = "rescan"
	DecisionDeny    = "deny"
)

// Decision reasons.
const (
	ReasonSnapshotNotPinned = "snapshot_not_pinned"
	ReasonLockChanged       = "lock_digest_changed"
	ReasonPolicyOutdated    = "policy_outdated"
	ReasonCritical          = "critical_over_budget"
	ReasonOK                = "ok"
)

// GateConfig carries the entry limits and the allowed critical finding count.
type GateConfig struct {
	MaxBuilds    int
	MaxSnapshots int
	MaxCritical  int
}

// ScanSnapshot is one dependency scan result sealed under a policy version.
type ScanSnapshot struct {
	ID              string
	LockDigest      string
	PolicyVersion   int
	Vulnerabilities int
	Critical        int
}

// BuildRequest is one build waiting for or holding a scan snapshot.
type BuildRequest struct {
	ID         string
	LockDigest string
	SnapshotID string
	State      string
	Reason     string
}

// GateDecision is the release conclusion of one build.
type GateDecision struct {
	BuildID       string
	SnapshotID    string
	PolicyVersion int
	Decision      string
	Allowed       bool
	State         string
	Reason        string
}

// GateStats is a consistent view of the gate state.
type GateStats struct {
	Builds        int
	Snapshots     int
	Allowed       int
	Rescan        int
	Denied        int
	Pending       int
	PolicyVersion int
}

// buildRecord is the internal build state: the public request plus the
// invalidation flag raised by a lock change notification.
type buildRecord struct {
	BuildRequest
	Invalidated bool
}

// auditEntry is one readable audit record; an empty BuildID marks a
// gate-wide event such as a snapshot registration or a policy advance.
type auditEntry struct {
	BuildID string
	Text    string
}

// gateState is the serializable content of the gate.
type gateState struct {
	Config        GateConfig              `json:"config"`
	PolicyVersion int                     `json:"policy_version"`
	Snapshots     map[string]ScanSnapshot `json:"snapshots"`
	Builds        map[string]buildRecord  `json:"builds"`
	Decisions     map[string]GateDecision `json:"decisions"`
	Audit         []auditEntry            `json:"audit"`
}

// BuildGateSnapshot binds build release decisions to a sealed dependency scan
// snapshot, its lock digest and the current policy version.
type BuildGateSnapshot struct {
	cfg           GateConfig
	mu            sync.Mutex
	policyVersion int
	snapshots     map[string]ScanSnapshot
	builds        map[string]buildRecord
	decisions     map[string]GateDecision
	audit         []auditEntry
}

// NewBuildGateSnapshot builds an empty gate with the given limits.
func NewBuildGateSnapshot(cfg GateConfig) *BuildGateSnapshot {
	return &BuildGateSnapshot{
		cfg:           cfg,
		policyVersion: 1,
		snapshots:     make(map[string]ScanSnapshot),
		builds:        make(map[string]buildRecord),
		decisions:     make(map[string]GateDecision),
	}
}

func validConfig(cfg GateConfig) bool {
	return cfg.MaxBuilds > 0 && cfg.MaxSnapshots > 0 && cfg.MaxCritical >= 0
}

// Config returns the limits the gate was built with.
func (g *BuildGateSnapshot) Config() GateConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

func (g *BuildGateSnapshot) appendAudit(buildID, format string, args ...any) {
	g.audit = append(g.audit, auditEntry{BuildID: buildID, Text: fmt.Sprintf(format, args...)})
}

// RegisterSnapshot seals one dependency scan result under the current policy.
func (g *BuildGateSnapshot) RegisterSnapshot(id, lockDigest string, vulnerabilities, critical int) (ScanSnapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return ScanSnapshot{}, ErrInvalidConfig
	}
	id = strings.TrimSpace(id)
	lockDigest = strings.TrimSpace(lockDigest)
	if id == "" {
		return ScanSnapshot{}, ErrInvalidSnapshot
	}
	if lockDigest == "" {
		return ScanSnapshot{}, ErrInvalidDigest
	}
	if vulnerabilities < 0 || critical < 0 || critical > vulnerabilities {
		return ScanSnapshot{}, ErrFindingRange
	}
	if _, exists := g.snapshots[id]; exists {
		return ScanSnapshot{}, ErrSnapshotExists
	}
	if len(g.snapshots) >= g.cfg.MaxSnapshots {
		return ScanSnapshot{}, ErrSnapshotLimit
	}
	snapshot := ScanSnapshot{
		ID:              id,
		LockDigest:      lockDigest,
		PolicyVersion:   g.policyVersion,
		Vulnerabilities: vulnerabilities,
		Critical:        critical,
	}
	g.snapshots[id] = snapshot
	g.appendAudit("", "snapshot_registered id=%s digest=%s policy=%d vulnerabilities=%d critical=%d",
		id, lockDigest, snapshot.PolicyVersion, vulnerabilities, critical)
	return snapshot, nil
}

// UpdatePolicy advances the policy version.
func (g *BuildGateSnapshot) UpdatePolicy(version int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return ErrInvalidConfig
	}
	if version <= g.policyVersion {
		return ErrPolicyVersion
	}
	g.policyVersion = version
	g.appendAudit("", "policy_updated version=%d", version)
	return nil
}

// PolicyVersion returns the current policy version.
func (g *BuildGateSnapshot) PolicyVersion() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.policyVersion
}

// RegisterBuild adds one build with its lock digest.
func (g *BuildGateSnapshot) RegisterBuild(buildID, lockDigest string) (BuildRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return BuildRequest{}, ErrInvalidConfig
	}
	buildID = strings.TrimSpace(buildID)
	lockDigest = strings.TrimSpace(lockDigest)
	if buildID == "" {
		return BuildRequest{}, ErrInvalidBuild
	}
	if lockDigest == "" {
		return BuildRequest{}, ErrInvalidDigest
	}
	if _, exists := g.builds[buildID]; exists {
		return BuildRequest{}, ErrBuildExists
	}
	if len(g.builds) >= g.cfg.MaxBuilds {
		return BuildRequest{}, ErrBuildLimit
	}
	record := buildRecord{BuildRequest: BuildRequest{
		ID:         buildID,
		LockDigest: lockDigest,
		State:      BuildPendingPin,
	}}
	g.builds[buildID] = record
	g.appendAudit(buildID, "build_registered build=%s digest=%s", buildID, lockDigest)
	return record.BuildRequest, nil
}

// PinSnapshot pins one scan snapshot to a build after checking the digest.
func (g *BuildGateSnapshot) PinSnapshot(buildID, snapshotID string) (BuildRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return BuildRequest{}, ErrInvalidConfig
	}
	record, exists := g.builds[buildID]
	if !exists {
		return BuildRequest{}, ErrBuildNotFound
	}
	snapshot, exists := g.snapshots[snapshotID]
	if !exists {
		return BuildRequest{}, ErrSnapshotNotFound
	}
	if snapshot.LockDigest != record.LockDigest {
		return BuildRequest{}, ErrDigestMismatch
	}
	record.SnapshotID = snapshotID
	record.State = BuildPinned
	record.Reason = ""
	record.Invalidated = false
	g.builds[buildID] = record
	delete(g.decisions, buildID)
	g.appendAudit(buildID, "snapshot_pinned build=%s snapshot=%s digest=%s policy=%d",
		buildID, snapshotID, snapshot.LockDigest, snapshot.PolicyVersion)
	return record.BuildRequest, nil
}

// NotifyLockChange records a lock manifest change and invalidates the pin.
func (g *BuildGateSnapshot) NotifyLockChange(buildID, newDigest string) (BuildRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return BuildRequest{}, ErrInvalidConfig
	}
	newDigest = strings.TrimSpace(newDigest)
	if newDigest == "" {
		return BuildRequest{}, ErrInvalidDigest
	}
	record, exists := g.builds[buildID]
	if !exists {
		return BuildRequest{}, ErrBuildNotFound
	}
	record.LockDigest = newDigest
	if record.SnapshotID != "" {
		record.State = BuildPendingRescan
		record.Reason = ReasonLockChanged
		record.Invalidated = true
		delete(g.decisions, buildID)
	}
	g.builds[buildID] = record
	g.appendAudit(buildID, "lock_changed build=%s digest=%s state=%s", buildID, newDigest, record.State)
	return record.BuildRequest, nil
}

// Evaluate computes and stores the release decision of one build.
func (g *BuildGateSnapshot) Evaluate(buildID string) (GateDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return GateDecision{}, ErrInvalidConfig
	}
	record, exists := g.builds[buildID]
	if !exists {
		return GateDecision{}, ErrBuildNotFound
	}

	decision := GateDecision{
		BuildID:       buildID,
		SnapshotID:    record.SnapshotID,
		PolicyVersion: g.policyVersion,
	}
	switch {
	case record.SnapshotID == "":
		decision.Decision = DecisionPending
		decision.State = BuildPendingPin
		decision.Reason = ReasonSnapshotNotPinned
	case record.Invalidated:
		decision.Decision = DecisionRescan
		decision.State = BuildPendingRescan
		decision.Reason = ReasonLockChanged
	default:
		snapshot := g.snapshots[record.SnapshotID]
		switch {
		case snapshot.LockDigest != record.LockDigest:
			decision.Decision = DecisionRescan
			decision.State = BuildPendingRescan
			decision.Reason = ReasonLockChanged
		case snapshot.PolicyVersion != g.policyVersion:
			decision.Decision = DecisionRescan
			decision.State = BuildPendingRescan
			decision.Reason = ReasonPolicyOutdated
		case snapshot.Critical > g.cfg.MaxCritical:
			decision.Decision = DecisionDeny
			decision.State = BuildBlocked
			decision.Reason = ReasonCritical
		default:
			decision.Decision = DecisionAllow
			decision.Allowed = true
			decision.State = BuildReleasable
			decision.Reason = ReasonOK
		}
	}

	record.State = decision.State
	record.Reason = decision.Reason
	g.builds[buildID] = record
	g.decisions[buildID] = decision
	g.appendAudit(buildID, "evaluated build=%s snapshot=%s policy=%d decision=%s reason=%s",
		buildID, decision.SnapshotID, decision.PolicyVersion, decision.Decision, decision.Reason)
	return decision, nil
}

// DecisionOf returns the last decision of one build.
func (g *BuildGateSnapshot) DecisionOf(buildID string) (GateDecision, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	decision, ok := g.decisions[buildID]
	return decision, ok
}

// BuildOf returns one build request record.
func (g *BuildGateSnapshot) BuildOf(buildID string) (BuildRequest, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.builds[buildID]
	return record.BuildRequest, ok
}

// AuditTrail lists the readable audit entries of one build.
func (g *BuildGateSnapshot) AuditTrail(buildID string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	trail := make([]string, 0, len(g.audit))
	for _, entry := range g.audit {
		if entry.BuildID == "" || entry.BuildID == buildID {
			trail = append(trail, entry.Text)
		}
	}
	return trail
}

// Stats returns the current gate counters.
func (g *BuildGateSnapshot) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := GateStats{
		Builds:        len(g.builds),
		Snapshots:     len(g.snapshots),
		PolicyVersion: g.policyVersion,
	}
	for _, record := range g.builds {
		switch record.State {
		case BuildReleasable:
			stats.Allowed++
		case BuildPendingRescan:
			stats.Rescan++
		case BuildBlocked:
			stats.Denied++
		default:
			stats.Pending++
		}
	}
	return stats
}

// Snapshot exports config, policy, snapshots, builds and audit entries.
func (g *BuildGateSnapshot) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(g.cfg) {
		return nil, ErrInvalidConfig
	}
	state := gateState{
		Config:        g.cfg,
		PolicyVersion: g.policyVersion,
		Snapshots:     g.snapshots,
		Builds:        g.builds,
		Decisions:     g.decisions,
		Audit:         g.audit,
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a gate snapshot atomically.
func (g *BuildGateSnapshot) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	var state gateState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if !validConfig(state.Config) || state.PolicyVersion < 1 ||
		state.Snapshots == nil || state.Builds == nil || state.Decisions == nil {
		return ErrBadSnapshot
	}
	g.cfg = state.Config
	g.policyVersion = state.PolicyVersion
	g.snapshots = state.Snapshots
	g.builds = state.Builds
	g.decisions = state.Decisions
	g.audit = state.Audit
	return nil
}
