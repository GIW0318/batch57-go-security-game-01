package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// BuildGateSnapshot binds build release decisions to a sealed dependency scan
// snapshot, its lock digest and the current policy version.
type BuildGateSnapshot struct {
	cfg GateConfig
	mu  sync.Mutex
}

// NewBuildGateSnapshot builds an empty gate with the given limits.
func NewBuildGateSnapshot(cfg GateConfig) *BuildGateSnapshot {
	return &BuildGateSnapshot{cfg: cfg}
}

// Config returns the limits the gate was built with.
func (g *BuildGateSnapshot) Config() GateConfig {
	return g.cfg
}

// RegisterSnapshot seals one dependency scan result under the current policy.
func (g *BuildGateSnapshot) RegisterSnapshot(id, lockDigest string, vulnerabilities, critical int) (ScanSnapshot, error) {
	return ScanSnapshot{}, errNotImplemented
}

// UpdatePolicy advances the policy version.
func (g *BuildGateSnapshot) UpdatePolicy(version int) error {
	return errNotImplemented
}

// PolicyVersion returns the current policy version.
func (g *BuildGateSnapshot) PolicyVersion() int {
	return 0
}

// RegisterBuild adds one build with its lock digest.
func (g *BuildGateSnapshot) RegisterBuild(buildID, lockDigest string) (BuildRequest, error) {
	return BuildRequest{}, errNotImplemented
}

// PinSnapshot pins one scan snapshot to a build after checking the digest.
func (g *BuildGateSnapshot) PinSnapshot(buildID, snapshotID string) (BuildRequest, error) {
	return BuildRequest{}, errNotImplemented
}

// NotifyLockChange records a lock manifest change and invalidates the pin.
func (g *BuildGateSnapshot) NotifyLockChange(buildID, newDigest string) (BuildRequest, error) {
	return BuildRequest{}, errNotImplemented
}

// Evaluate computes and stores the release decision of one build.
func (g *BuildGateSnapshot) Evaluate(buildID string) (GateDecision, error) {
	return GateDecision{}, errNotImplemented
}

// DecisionOf returns the last decision of one build.
func (g *BuildGateSnapshot) DecisionOf(buildID string) (GateDecision, bool) {
	return GateDecision{}, false
}

// BuildOf returns one build request record.
func (g *BuildGateSnapshot) BuildOf(buildID string) (BuildRequest, bool) {
	return BuildRequest{}, false
}

// AuditTrail lists the readable audit entries of one build.
func (g *BuildGateSnapshot) AuditTrail(buildID string) []string {
	return nil
}

// Stats returns the current gate counters.
func (g *BuildGateSnapshot) Stats() GateStats {
	return GateStats{}
}

// Snapshot exports config, policy, snapshots, builds and audit entries.
func (g *BuildGateSnapshot) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a gate snapshot atomically.
func (g *BuildGateSnapshot) Restore(data []byte) error {
	return errNotImplemented
}
