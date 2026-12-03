package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidProcess  = errors.New("invalid process")
	ErrProcessExists   = errors.New("process already exists")
	ErrProcessNotFound = errors.New("process not found")
	ErrProcessLimit    = errors.New("process limit reached")
	ErrInvalidParent   = errors.New("invalid parent process")
	ErrDepthLimit      = errors.New("descendant depth limit reached")
	ErrUserMismatch    = errors.New("requester and target belong to different users")
	ErrScopeDenied     = errors.New("attach denied by scope policy")
	ErrInvalidGrant    = errors.New("invalid grant")
	ErrGrantExists     = errors.New("grant already exists")
	ErrGrantNotFound   = errors.New("grant not found")
	ErrGrantLimit      = errors.New("grant limit reached")
	ErrGrantMismatch   = errors.New("grant does not match requester or target")
	ErrGrantConsumed   = errors.New("grant already consumed")
	ErrNotAttached     = errors.New("target is not attached")
	ErrAlreadyAttached = errors.New("target already attached")
	ErrBadSnapshot     = errors.New("malformed scope snapshot")
)

// Process states.
const (
	ProcessUnattached = "unattached"
	ProcessAttached   = "attached"
)

// Grant states.
const (
	GrantIssuedState   = "issued"
	GrantConsumedState = "consumed"
)

// Attach paths.
const (
	PathDescendant = "descendant"
	PathGrant      = "grant"
)

// Decision codes.
const (
	CodeDescendant      = "descendant_chain"
	CodeCrossChain      = "cross_chain"
	CodeCrossChainGrant = "cross_chain_grant"
	CodeUserMismatch    = "user_mismatch"
	CodeGrantMismatch   = "grant_mismatch"
	CodeGrantConsumed   = "grant_consumed"
	CodeAlreadyAttached = "already_attached"
	CodeNotAttached     = "not_attached"
)

// ScopeConfig carries the hard limits of the module.
type ScopeConfig struct {
	MaxProcesses int
	MaxDepth     int
	MaxGrants    int
}

// ProcessState is one registered process and its attach bookkeeping.
type ProcessState struct {
	ID         string
	UserID     string
	ParentID   string
	Depth      int
	State      string
	AttachedBy string
}

// AttachResult is the outcome of one debugger attach request.
type AttachResult struct {
	RequesterID string
	TargetID    string
	Allowed     bool
	Path        string
	GrantID     string
	Code        string
}

// Grant is one single-use cross-chain authorization.
type Grant struct {
	ID        string
	GranteeID string
	TargetID  string
	State     string
}

// Decision is the read-only explanation of one attach request.
type Decision struct {
	RequesterID string
	TargetID    string
	Allowed     bool
	Path        string
	GrantID     string
	Code        string
}

// ScopeStats counts attach activity.
type ScopeStats struct {
	Processes       int
	IssuedGrants    int
	ConsumedGrants  int
	AllowedAttaches int
	DeniedAttaches  int
}

// PtraceScopeGuard owns processes, descendant chains, one-time grants and
// attach decisions.
type PtraceScopeGuard struct {
	cfg ScopeConfig
	mu  sync.Mutex
}

// NewPtraceScopeGuard builds an empty guard with the given limits.
func NewPtraceScopeGuard(cfg ScopeConfig) *PtraceScopeGuard {
	return &PtraceScopeGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *PtraceScopeGuard) Config() ScopeConfig {
	return g.cfg
}

// RegisterProcess adds one process under an optional parent.
func (g *PtraceScopeGuard) RegisterProcess(procID, userID, parentID string) (ProcessState, error) {
	return ProcessState{}, errNotImplemented
}

// ReparentProcess moves one process under a different parent.
func (g *PtraceScopeGuard) ReparentProcess(procID, newParentID string) (ProcessState, error) {
	return ProcessState{}, errNotImplemented
}

// Descendants lists the whole descendant chain of one process.
func (g *PtraceScopeGuard) Descendants(procID string) ([]string, error) {
	return nil, errNotImplemented
}

// AttachProcess resolves one attach request against the chain and grants.
func (g *PtraceScopeGuard) AttachProcess(requesterID, targetID, grantID string) (AttachResult, error) {
	return AttachResult{}, errNotImplemented
}

// DetachProcess releases one attached target.
func (g *PtraceScopeGuard) DetachProcess(targetID string) (ProcessState, error) {
	return ProcessState{}, errNotImplemented
}

// GrantCrossChain issues one single-use grant bound to grantee and target.
func (g *PtraceScopeGuard) GrantCrossChain(grantID, granteeID, targetID string) (Grant, error) {
	return Grant{}, errNotImplemented
}

// GrantStateOf returns one grant record.
func (g *PtraceScopeGuard) GrantStateOf(grantID string) (Grant, bool) {
	return Grant{}, false
}

// ProcessStateOf returns one process record.
func (g *PtraceScopeGuard) ProcessStateOf(procID string) (ProcessState, bool) {
	return ProcessState{}, false
}

// Explain evaluates one attach request without changing any state.
func (g *PtraceScopeGuard) Explain(requesterID, targetID, grantID string) (Decision, error) {
	return Decision{}, errNotImplemented
}

// Stats returns the current counters.
func (g *PtraceScopeGuard) Stats() ScopeStats {
	return ScopeStats{}
}

// Snapshot exports processes, parent links, grants and attachments.
func (g *PtraceScopeGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (g *PtraceScopeGuard) Restore(data []byte) error {
	return errNotImplemented
}
