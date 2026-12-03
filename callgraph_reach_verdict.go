package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidFunction  = errors.New("invalid function")
	ErrFunctionExists   = errors.New("function already exists")
	ErrFunctionNotFound = errors.New("function not found")
	ErrFunctionLimit    = errors.New("function limit reached")
	ErrInvalidEdge      = errors.New("invalid call edge")
	ErrEdgeExists       = errors.New("call edge already exists")
	ErrEdgeLimit        = errors.New("call edge limit reached")
	ErrInvalidEntries   = errors.New("invalid entry point set")
	ErrBadSnapshot      = errors.New("malformed call graph snapshot")
)

// VerdictConfig carries the hard limits of the verdict module.
type VerdictConfig struct {
	MaxFunctions   int
	MaxEdges       int
	MaxGenerations int
}

// Function is one call graph node and its vulnerability mark.
type Function struct {
	ID         string
	Vulnerable bool
}

// CallEdge is one directed call edge and its resolution state.
type CallEdge struct {
	From     string
	To       string
	Resolved bool
}

// Verdict is one generation of reachability conclusions.
type Verdict struct {
	Generation          int
	EntryPoints         []string
	GraphDigest         string
	Reachable           []string
	Conservative        []string
	VulnerableReachable []string
	Stale               bool
	InvalidationReason  string
}

// ReachExplanation explains one function in the current verdict.
type ReachExplanation struct {
	FunctionID   string
	Generation   int
	Reachable    bool
	Path         []string
	Conservative bool
}

// VerdictStats is a read-only view of the module counters.
type VerdictStats struct {
	Functions         int
	Edges             int
	Generations       int
	CurrentGeneration int
}

// CallgraphReachVerdict owns the call graph, the entry point set and the
// generation history of vulnerability reachability verdicts.
type CallgraphReachVerdict struct {
	cfg VerdictConfig
	mu  sync.Mutex
}

// NewCallgraphReachVerdict builds an empty verdict module.
func NewCallgraphReachVerdict(cfg VerdictConfig) *CallgraphReachVerdict {
	return &CallgraphReachVerdict{cfg: cfg}
}

// Config returns the limits the module was built with.
func (v *CallgraphReachVerdict) Config() VerdictConfig {
	return v.cfg
}

// AddFunction registers one call graph node.
func (v *CallgraphReachVerdict) AddFunction(id string, vulnerable bool) (Function, error) {
	return Function{}, errNotImplemented
}

// MarkVulnerable changes the vulnerability mark of one node.
func (v *CallgraphReachVerdict) MarkVulnerable(id string, vulnerable bool) (Function, error) {
	return Function{}, errNotImplemented
}

// AddCallEdge registers one directed call edge with its resolution state.
func (v *CallgraphReachVerdict) AddCallEdge(from, to string, resolved bool) (CallEdge, error) {
	return CallEdge{}, errNotImplemented
}

// SetEntryPoints replaces the whole entry point set.
func (v *CallgraphReachVerdict) SetEntryPoints(ids []string) error {
	return errNotImplemented
}

// Evaluate computes or reuses the verdict for the current graph and entries.
func (v *CallgraphReachVerdict) Evaluate() (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// VerdictOf returns one historical generation.
func (v *CallgraphReachVerdict) VerdictOf(generation int) (Verdict, bool) {
	return Verdict{}, false
}

// Generations lists all retained generations in ascending order.
func (v *CallgraphReachVerdict) Generations() []int {
	return nil
}

// Explain returns the current reachability path of one function.
func (v *CallgraphReachVerdict) Explain(functionID string) (ReachExplanation, bool) {
	return ReachExplanation{}, false
}

// Stats returns a consistent view of the module counters.
func (v *CallgraphReachVerdict) Stats() VerdictStats {
	return VerdictStats{}
}

// Snapshot exports functions, edges, entries and verdict generations.
func (v *CallgraphReachVerdict) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (v *CallgraphReachVerdict) Restore(data []byte) error {
	return errNotImplemented
}
