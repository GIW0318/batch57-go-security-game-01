package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidConfig        = errors.New("invalid gate config")
	ErrInvalidDomain        = errors.New("invalid domain")
	ErrDomainExists         = errors.New("domain already registered")
	ErrDomainLimit          = errors.New("domain limit reached")
	ErrDomainNotFound       = errors.New("domain not found")
	ErrDomainExited         = errors.New("domain already exited")
	ErrInvalidProcess       = errors.New("invalid process")
	ErrProcessExists        = errors.New("process already registered")
	ErrProcessLimit         = errors.New("process limit reached")
	ErrProcessNotFound      = errors.New("process not found")
	ErrProcessState         = errors.New("process state conflict")
	ErrInvalidGeneration    = errors.New("invalid start generation")
	ErrStaleGeneration      = errors.New("start generation mismatch")
	ErrInvalidRequest       = errors.New("invalid signal request")
	ErrRequestExists        = errors.New("signal request already recorded")
	ErrInvalidSignal        = errors.New("invalid signal number")
	ErrSenderNotFound       = errors.New("sender not found")
	ErrTargetNotFound       = errors.New("target not found")
	ErrTargetExited         = errors.New("target already exited")
	ErrCrossDomain          = errors.New("cross domain delivery rejected")
	ErrPendingLimit         = errors.New("pending signal limit reached")
	ErrTargetNotDeliverable = errors.New("target not deliverable")
	ErrBadSnapshot          = errors.New("malformed signal gate snapshot")
)

// Domain states.
const (
	DomainActive = "active"
	DomainExited = "exited"
)

// Process states.
const (
	ProcessBlocked     = "blocked"
	ProcessDeliverable = "deliverable"
	ProcessExited      = "exited"
	ProcessRemoved     = "removed"
)

// Signal request states.
const (
	SignalPending    = "pending"
	SignalMerged     = "merged"
	SignalSettled    = "settled"
	SignalTombstoned = "tombstoned"
	SignalRejected   = "rejected"
)

// Rejection reason codes.
const (
	RejectCrossDomain     = "cross_domain"
	RejectStaleGeneration = "stale_generation"
	RejectTargetMissing   = "target_missing"
	RejectTargetExited    = "target_exited"
	RejectPendingLimit    = "pending_limit"
)

// GateConfig carries the hard limits of the gate.
type GateConfig struct {
	MaxDomains          int
	MaxProcesses        int
	MaxPendingPerTarget int
}

// DomainState is one isolation domain.
type DomainState struct {
	ID    string
	State string
}

// ProcessIdentity is one process and the generation that identifies its run.
type ProcessIdentity struct {
	ID              string
	DomainID        string
	StartGeneration int64
	State           string
}

// SignalRequest is one signal delivery request.
type SignalRequest struct {
	ID         string
	SenderID   string
	TargetID   string
	Generation int64
	Signal     int
	Tick       int64
	Sequence   int64
	State      string
	MergedInto string
}

// SettleResult lists the signal numbers delivered by one settlement.
type SettleResult struct {
	TargetID      string
	Generation    int64
	SignalNumbers []int
	RequestIDs    []string
}

// RejectReason is one audited rejection.
type RejectReason struct {
	RequestID string
	TargetID  string
	Code      string
	Tick      int64
}

// DomainExit reports what one domain exit retired.
type DomainExit struct {
	DomainID   string
	Tombstoned int
	Processes  int
}

// SignalDomainGate keeps signal delivery inside one isolation domain and
// identifies targets by process id plus start generation.
type SignalDomainGate struct {
	cfg       GateConfig
	now       int64
	seq       int64
	domains   map[string]*DomainState
	exits     map[string]DomainExit
	processes map[string]*ProcessIdentity
	requests  map[string]*SignalRequest
	rejects   []RejectReason
	mu        sync.Mutex
}

// NewSignalDomainGate builds the gate with the given limits.
func NewSignalDomainGate(cfg GateConfig) *SignalDomainGate {
	return &SignalDomainGate{cfg: cfg}
}

// Config returns the limits the gate was built with.
func (g *SignalDomainGate) Config() GateConfig {
	return g.cfg
}

// SetNow moves the logical tick used for arrival and audit records.
func (g *SignalDomainGate) SetNow(tick int64) {
	g.now = tick
}

// RegisterDomain adds one active isolation domain.
func (g *SignalDomainGate) RegisterDomain(domainID string) (DomainState, error) {
	return DomainState{}, errNotImplemented
}

// DomainStateOf returns one domain record.
func (g *SignalDomainGate) DomainStateOf(domainID string) (DomainState, bool) {
	return DomainState{}, false
}

// RegisterProcess adds one process to a domain at a start generation.
func (g *SignalDomainGate) RegisterProcess(processID, domainID string, startGeneration int64) (ProcessIdentity, error) {
	return ProcessIdentity{}, errNotImplemented
}

// MarkDeliverable moves a process into the deliverable state.
func (g *SignalDomainGate) MarkDeliverable(processID string) (ProcessIdentity, error) {
	return ProcessIdentity{}, errNotImplemented
}

// RemoveProcess takes a process out of its domain without exiting the domain.
func (g *SignalDomainGate) RemoveProcess(processID string) (ProcessIdentity, error) {
	return ProcessIdentity{}, errNotImplemented
}

// SubmitSignal records one same-domain delivery request.
func (g *SignalDomainGate) SubmitSignal(requestID, senderID, targetID string, targetGeneration int64, signal int) (SignalRequest, error) {
	return SignalRequest{}, errNotImplemented
}

// PendingSignals lists the pending requests of one target in arrival order.
func (g *SignalDomainGate) PendingSignals(targetID string) []SignalRequest {
	return nil
}

// SettlePending delivers the pending signals of a deliverable target.
func (g *SignalDomainGate) SettlePending(targetID string, targetGeneration int64) (SettleResult, error) {
	return SettleResult{}, errNotImplemented
}

// ExitDomain retires a domain and tombstones its pending signals.
func (g *SignalDomainGate) ExitDomain(domainID string) (DomainExit, error) {
	return DomainExit{}, errNotImplemented
}

// RequestStateOf returns one recorded signal request.
func (g *SignalDomainGate) RequestStateOf(requestID string) (SignalRequest, bool) {
	return SignalRequest{}, false
}

// Rejections lists the audited rejections in occurrence order.
func (g *SignalDomainGate) Rejections() []RejectReason {
	return nil
}

// Snapshot exports domains, processes, requests and rejection records.
func (g *SignalDomainGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (g *SignalDomainGate) Restore(data []byte) error {
	return errNotImplemented
}
