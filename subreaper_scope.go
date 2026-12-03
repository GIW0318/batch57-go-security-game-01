package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidPID      = errors.New("invalid process id")
	ErrProcessExists   = errors.New("process already registered")
	ErrProcessNotFound = errors.New("process not found")
	ErrProcessExited   = errors.New("process already exited")
	ErrProcessState    = errors.New("process state conflict")
	ErrSelfParent      = errors.New("process cannot parent itself")
	ErrCycle           = errors.New("parent edge would create a cycle")
	ErrInvalidScope    = errors.New("invalid scope")
	ErrScopeExists     = errors.New("scope already exists")
	ErrScopeNotFound   = errors.New("scope not found")
	ErrScopeState      = errors.New("scope state conflict")
	ErrBadSnapshot     = errors.New("malformed process tree snapshot")
)

// Process states.
const (
	ProcessRunning = "running"
	ProcessExited  = "exited"
	ProcessReaped  = "reaped"
)

// Scope states.
const (
	ScopeOpen   = "open"
	ScopeFrozen = "frozen"
	ScopeClosed = "closed"
)

// ProcessNode is one process in the tree with its adoption bookkeeping.
type ProcessNode struct {
	PID        int
	ParentPID  int
	State      string
	Subreaper  bool
	AdopterPID int
	Generation int
}

// AdoptionRecord is one takeover of an orphan by an adopter.
type AdoptionRecord struct {
	Seq        int
	PID        int
	FromParent int
	ToParent   int
	Generation int
}

// ExitResult is the outcome of one process exit.
type ExitResult struct {
	PID       int
	State     string
	Adoptions []AdoptionRecord
	Repeated  bool
}

// Scope is one termination scope rooted at a process.
type Scope struct {
	ID       string
	RootPID  int
	MaxDepth int
	State    string
	Members  []int
	Killed   []int
}

// TerminationReport is the outcome of one scope termination.
type TerminationReport struct {
	ScopeID  string
	Killed   []int
	Survived []int
	Closed   bool
	Repeated bool
}

// SubreaperScope owns the process tree, adoption records and scopes.
type SubreaperScope struct {
	mu sync.Mutex
}

// NewSubreaperScope builds an empty process tree.
func NewSubreaperScope() *SubreaperScope {
	return &SubreaperScope{}
}

// RegisterProcess adds one running process without a parent.
func (s *SubreaperScope) RegisterProcess(pid int) (ProcessNode, error) {
	return ProcessNode{}, errNotImplemented
}

// AttachChild adds a parent edge from a running parent to a new child.
func (s *SubreaperScope) AttachChild(parentPID, childPID int) (ProcessNode, error) {
	return ProcessNode{}, errNotImplemented
}

// MarkSubreaper marks one running process as an adoption point.
func (s *SubreaperScope) MarkSubreaper(pid int) (ProcessNode, error) {
	return ProcessNode{}, errNotImplemented
}

// Exit moves one process to the exited state and adopts its children.
func (s *SubreaperScope) Exit(pid int) (ExitResult, error) {
	return ExitResult{}, errNotImplemented
}

// Reap moves one exited process to the reaped state.
func (s *SubreaperScope) Reap(pid int) (ProcessNode, error) {
	return ProcessNode{}, errNotImplemented
}

// OpenScope opens a termination scope rooted at one running process.
func (s *SubreaperScope) OpenScope(scopeID string, rootPID, maxDepth int) (Scope, error) {
	return Scope{}, errNotImplemented
}

// FreezeScope captures the surviving members of one open scope.
func (s *SubreaperScope) FreezeScope(scopeID string) (Scope, error) {
	return Scope{}, errNotImplemented
}

// Terminate propagates termination to the frozen members of one scope.
func (s *SubreaperScope) Terminate(scopeID string) (TerminationReport, error) {
	return TerminationReport{}, errNotImplemented
}

// TreeNode returns one process record.
func (s *SubreaperScope) TreeNode(pid int) (ProcessNode, bool) {
	return ProcessNode{}, false
}

// Adoptions lists all adoption records in sequence order.
func (s *SubreaperScope) Adoptions() []AdoptionRecord {
	return nil
}

// ScopeState returns one scope record.
func (s *SubreaperScope) ScopeState(scopeID string) (Scope, bool) {
	return Scope{}, false
}

// Snapshot exports processes, adoption records and scopes.
func (s *SubreaperScope) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (s *SubreaperScope) Restore(data []byte) error {
	return errNotImplemented
}
