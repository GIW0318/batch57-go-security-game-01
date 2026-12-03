package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidProcess    = errors.New("invalid process policy")
	ErrProcessExists     = errors.New("process policy already exists")
	ErrProcessNotFound   = errors.New("process policy not found")
	ErrProcessLimit      = errors.New("process limit reached")
	ErrInvalidRegion     = errors.New("invalid memory region")
	ErrRegionExists      = errors.New("memory region already exists")
	ErrRegionLimit       = errors.New("memory region limit reached")
	ErrInvalidTarget     = errors.New("invalid dump target")
	ErrTargetExists      = errors.New("dump target already exists")
	ErrTargetNotFound    = errors.New("dump target not found")
	ErrTargetLimit       = errors.New("dump target limit reached")
	ErrTargetPath        = errors.New("dump target path mismatch")
	ErrTargetReplaced    = errors.New("dump target replaced before write")
	ErrTargetUnverified  = errors.New("dump target not verified")
	ErrDecisionNotFound  = errors.New("dump decision not found")
	ErrDecisionDiscarded = errors.New("dump decision discarded")
	ErrBadSnapshot       = errors.New("malformed dump snapshot")
)

// Memory region classes.
const (
	RegionClassPublic     = "public"
	RegionClassPrivate    = "private"
	RegionClassCredential = "credential"
	RegionClassShared     = "shared"
)

// Discard reasons.
const (
	DiscardPrivileged = "privileged"
	DiscardBudget     = "budget"
)

// DumpConfig carries the hard limits of the policy guard.
type DumpConfig struct {
	MaxProcesses int
	MaxRegions   int
	MaxTargets   int
	MaxDumpBytes int64
}

// ProcessPolicy is the dump policy of one process.
type ProcessPolicy struct {
	ProcessID  string
	Privileged bool
	AllowDump  bool
}

// Region is one classified memory region of a process.
type Region struct {
	ProcessID string
	RegionID  string
	SizeBytes int64
	Class     string
	Priority  int
}

// DumpTarget is one pre-registered dump destination.
type DumpTarget struct {
	TargetID string
	Path     string
	Version  int
}

// DumpDecision is the sealed trim decision of one process dump.
type DumpDecision struct {
	DecisionID     string
	ProcessID      string
	TargetID       string
	TargetVersion  int
	Discarded      bool
	Reason         string
	KeptRegions    []string
	TrimmedRegions []string
	TotalBytes     int64
	Sealed         bool
}

// DumpResult is the outcome of committing one decision.
type DumpResult struct {
	DecisionID string
	TargetID   string
	Path       string
	Bytes      int64
	Written    bool
	Manifest   []string
}

// CoredumpPolicyGuard decides whether and what a crashing process may dump.
type CoredumpPolicyGuard struct {
	cfg DumpConfig
	mu  sync.Mutex
}

// NewCoredumpPolicyGuard builds an empty guard with the given limits.
func NewCoredumpPolicyGuard(cfg DumpConfig) *CoredumpPolicyGuard {
	return &CoredumpPolicyGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *CoredumpPolicyGuard) Config() DumpConfig {
	return g.cfg
}

// RegisterProcess records the dump policy of one process.
func (g *CoredumpPolicyGuard) RegisterProcess(processID string, privileged, allowDump bool) (ProcessPolicy, error) {
	return ProcessPolicy{}, errNotImplemented
}

// RegisterRegion records one classified memory region of a process.
func (g *CoredumpPolicyGuard) RegisterRegion(processID, regionID string, sizeBytes int64, class string, priority int) (Region, error) {
	return Region{}, errNotImplemented
}

// RegisterTarget records one dump destination and its path version.
func (g *CoredumpPolicyGuard) RegisterTarget(targetID, path string) (DumpTarget, error) {
	return DumpTarget{}, errNotImplemented
}

// ValidateTarget verifies that a destination still has its registered path.
func (g *CoredumpPolicyGuard) ValidateTarget(targetID, path string) (DumpTarget, error) {
	return DumpTarget{}, errNotImplemented
}

// EvaluateDump classifies regions and seals the trim decision.
func (g *CoredumpPolicyGuard) EvaluateDump(processID, targetID string) (DumpDecision, error) {
	return DumpDecision{}, errNotImplemented
}

// CommitDump writes one sealed decision to its verified target.
func (g *CoredumpPolicyGuard) CommitDump(decisionID string) (DumpResult, error) {
	return DumpResult{}, errNotImplemented
}

// DecisionOf returns one sealed decision.
func (g *CoredumpPolicyGuard) DecisionOf(decisionID string) (DumpDecision, bool) {
	return DumpDecision{}, false
}

// TargetOf returns one registered dump target.
func (g *CoredumpPolicyGuard) TargetOf(targetID string) (DumpTarget, bool) {
	return DumpTarget{}, false
}

// Snapshot exports processes, regions, targets and decisions.
func (g *CoredumpPolicyGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (g *CoredumpPolicyGuard) Restore(data []byte) error {
	return errNotImplemented
}
