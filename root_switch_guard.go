package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the root switch guard.
var (
	ErrInvalidHandle   = errors.New("invalid handle")
	ErrHandleExists    = errors.New("handle already open")
	ErrHandleNotFound  = errors.New("handle not found")
	ErrHandleLimit     = errors.New("handle limit reached")
	ErrHandleState     = errors.New("handle state conflict")
	ErrInvalidPath     = errors.New("invalid path")
	ErrPathDepth       = errors.New("path depth limit reached")
	ErrInvalidRequest  = errors.New("invalid switch request")
	ErrRequestExists   = errors.New("switch request already exists")
	ErrRequestNotFound = errors.New("switch request not found")
	ErrRequestState    = errors.New("switch request state conflict")
	ErrRequestBusy     = errors.New("another switch request is open")
	ErrNestedRoot      = errors.New("new root is nested inside the current root")
	ErrExternalHandles = errors.New("handles outside the new root are still open")
	ErrWorkDirOutside  = errors.New("working directory is outside the new root")
	ErrBadSnapshot     = errors.New("malformed guard snapshot")
)

// Handle kinds.
const (
	HandleDir  = "dir"
	HandleFile = "file"
)

// Handle states.
const (
	HandleOpen   = "open"
	HandleClosed = "closed"
)

// Request states.
const (
	RequestRequested = "requested"
	RequestChecked   = "checked"
	RequestBlocked   = "blocked"
	RequestCommitted = "committed"
	RequestAborted   = "aborted"
)

// GuardConfig carries the hard limits of the guard.
type GuardConfig struct {
	MaxHandles   int
	MaxPathDepth int
}

// Handle is one path held open by the process.
type Handle struct {
	ID    string
	Path  string
	Kind  string
	State string
}

// Request is one pending root switch.
type Request struct {
	ID       string
	NewRoot  string
	WorkDir  string
	State    string
	Blockers []string
}

// OwnershipReport is the handle classification for one request.
type OwnershipReport struct {
	RequestID string
	Inside    []string
	Outside   []string
	Clean     bool
}

// SwitchResult reports one committed root switch.
type SwitchResult struct {
	RequestID     string
	Switched      bool
	OldRoot       string
	NewRoot       string
	WorkDir       string
	Blockers      []string
	ClosedHandles int
	Reason        string
}

// RootSwitchGuard owns open handles, pending requests and the current root.
type RootSwitchGuard struct {
	cfg GuardConfig
	mu  sync.Mutex

	root      string
	workDir   string
	handles   map[string]*Handle
	handleSeq []string
	requests  map[string]*Request
	reqOrder  []string
}

// NewRootSwitchGuard builds a guard whose process is placed at the file system root.
func NewRootSwitchGuard(cfg GuardConfig) *RootSwitchGuard {
	return &RootSwitchGuard{
		cfg:      cfg,
		root:     "/",
		workDir:  "/",
		handles:  make(map[string]*Handle),
		requests: make(map[string]*Request),
	}
}

// Config returns the limits the guard was built with.
func (g *RootSwitchGuard) Config() GuardConfig {
	return g.cfg
}

// Root returns the root the process is currently confined to.
func (g *RootSwitchGuard) Root() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.root
}

// WorkDir returns the current working directory.
func (g *RootSwitchGuard) WorkDir() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.workDir
}

// OpenHandle registers one directory or file handle held by the process.
func (g *RootSwitchGuard) OpenHandle(handleID, path, kind string) (Handle, error) {
	return Handle{}, errNotImplemented
}

// CloseHandle closes one open handle.
func (g *RootSwitchGuard) CloseHandle(handleID string) (Handle, error) {
	return Handle{}, errNotImplemented
}

// RequestSwitch opens one pending root switch request.
func (g *RootSwitchGuard) RequestSwitch(requestID, newRoot, workDir string) (Request, error) {
	return Request{}, errNotImplemented
}

// CheckOwnership classifies every open handle against the new root.
func (g *RootSwitchGuard) CheckOwnership(requestID string) (OwnershipReport, error) {
	return OwnershipReport{}, errNotImplemented
}

// CloseExternalHandles closes every open handle outside the new root.
func (g *RootSwitchGuard) CloseExternalHandles(requestID string) (int, error) {
	return 0, errNotImplemented
}

// CommitSwitch re-checks ownership and moves the root in one atomic step.
func (g *RootSwitchGuard) CommitSwitch(requestID string) (SwitchResult, error) {
	return SwitchResult{}, errNotImplemented
}

// AbortSwitch retires one pending request without touching the root.
func (g *RootSwitchGuard) AbortSwitch(requestID string) (Request, error) {
	return Request{}, errNotImplemented
}

// RequestOf returns one switch request.
func (g *RootSwitchGuard) RequestOf(requestID string) (Request, bool) {
	return Request{}, false
}

// HandleOf returns one handle.
func (g *RootSwitchGuard) HandleOf(handleID string) (Handle, bool) {
	return Handle{}, false
}

// Snapshot exports the root, the handles and the requests as JSON.
func (g *RootSwitchGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot without turning a blocked request into a committed one.
func (g *RootSwitchGuard) Restore(data []byte) error {
	return errNotImplemented
}
