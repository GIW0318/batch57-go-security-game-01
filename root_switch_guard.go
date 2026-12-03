package task

import (
	"encoding/json"
	"errors"
	"path"
	"strings"
	"sync"
)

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

const snapshotVersion = 1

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

type snapshotDocument struct {
	Version  int       `json:"version"`
	Root     string    `json:"root"`
	WorkDir  string    `json:"work_dir"`
	Handles  []Handle  `json:"handles"`
	Requests []Request `json:"requests"`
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

func copyStringSlice(values []string) []string {
	if values == nil {
		return nil
	}
	return append(make([]string, 0, len(values)), values...)
}

func cloneRequest(request Request) Request {
	request.Blockers = copyStringSlice(request.Blockers)
	return request
}

func lexicalSegments(rawPath string) ([]string, error) {
	if rawPath == "" || !strings.HasPrefix(rawPath, "/") {
		return nil, ErrInvalidPath
	}

	segments := make([]string, 0)
	for _, segment := range strings.Split(rawPath, "/") {
		switch segment {
		case "":
			continue
		case ".", "..":
			return nil, ErrInvalidPath
		default:
			segments = append(segments, segment)
		}
	}
	return segments, nil
}

func joinSegments(segments []string) string {
	if len(segments) == 0 {
		return "/"
	}
	return "/" + strings.Join(segments, "/")
}

func normalizeAbsolutePath(rawPath string) (string, error) {
	segments, err := lexicalSegments(rawPath)
	if err != nil {
		return "", err
	}
	return joinSegments(segments), nil
}

func normalizeLimitedAbsolutePath(rawPath string, maxDepth int) (string, error) {
	segments, err := lexicalSegments(rawPath)
	if err != nil {
		return "", err
	}
	if len(segments) > maxDepth {
		return "", ErrPathDepth
	}
	return joinSegments(segments), nil
}

func pathWithinRoot(root, target string) bool {
	if target == root {
		return true
	}
	prefix := strings.TrimSuffix(root, "/") + "/"
	return strings.HasPrefix(target, prefix)
}

func nestedRoot(currentRoot, newRoot string) bool {
	if currentRoot == "/" {
		return false
	}
	return newRoot != currentRoot && pathWithinRoot(currentRoot, newRoot)
}

func isPendingRequestState(state string) bool {
	switch state {
	case RequestRequested, RequestChecked, RequestBlocked:
		return true
	default:
		return false
	}
}

func terminalRequestError(request *Request) error {
	if request.State == RequestCommitted || request.State == RequestAborted {
		return ErrRequestState
	}
	return nil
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
func (g *RootSwitchGuard) OpenHandle(handleID, rawPath, kind string) (Handle, error) {
	if strings.TrimSpace(handleID) == "" {
		return Handle{}, ErrInvalidHandle
	}
	if kind != HandleDir && kind != HandleFile {
		return Handle{}, ErrInvalidHandle
	}

	normalizedPath, err := normalizeLimitedAbsolutePath(rawPath, g.cfg.MaxPathDepth)
	if err != nil {
		return Handle{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.handles[handleID]; exists {
		return Handle{}, ErrHandleExists
	}
	if len(g.handles) >= g.cfg.MaxHandles {
		return Handle{}, ErrHandleLimit
	}

	handle := &Handle{
		ID:    handleID,
		Path:  normalizedPath,
		Kind:  kind,
		State: HandleOpen,
	}
	g.handles[handleID] = handle
	g.handleSeq = append(g.handleSeq, handleID)
	return *handle, nil
}

// CloseHandle closes one open handle.
func (g *RootSwitchGuard) CloseHandle(handleID string) (Handle, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	handle, exists := g.handles[handleID]
	if !exists {
		return Handle{}, ErrHandleNotFound
	}
	if handle.State != HandleOpen {
		return Handle{}, ErrHandleState
	}

	handle.State = HandleClosed
	return *handle, nil
}

// RequestSwitch opens one pending root switch request.
func (g *RootSwitchGuard) RequestSwitch(requestID, rawNewRoot, rawWorkDir string) (Request, error) {
	if strings.TrimSpace(requestID) == "" {
		return Request{}, ErrInvalidRequest
	}
	if rawNewRoot == "" || !strings.HasPrefix(rawNewRoot, "/") {
		return Request{}, ErrInvalidRequest
	}

	newRoot, err := normalizeAbsolutePath(rawNewRoot)
	if err != nil {
		return Request{}, ErrInvalidRequest
	}
	workDir := ""
	if rawWorkDir != "" {
		workDir = path.Clean(rawWorkDir)
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.requests[requestID]; exists {
		return Request{}, ErrRequestExists
	}
	for _, existingID := range g.reqOrder {
		if isPendingRequestState(g.requests[existingID].State) {
			return Request{}, ErrRequestBusy
		}
	}
	if nestedRoot(g.root, newRoot) {
		return Request{}, ErrNestedRoot
	}

	request := &Request{
		ID:       requestID,
		NewRoot:  newRoot,
		WorkDir:  workDir,
		State:    RequestRequested,
		Blockers: nil,
	}
	g.requests[requestID] = request
	g.reqOrder = append(g.reqOrder, requestID)
	return cloneRequest(*request), nil
}

func (g *RootSwitchGuard) classifyLocked(newRoot string) (inside []string, outside []string) {
	inside = make([]string, 0)
	outside = make([]string, 0)

	for _, handleID := range g.handleSeq {
		handle := g.handles[handleID]
		if handle == nil || handle.State != HandleOpen {
			continue
		}
		if handle.Kind != HandleDir && handle.Kind != HandleFile {
			continue
		}
		if pathWithinRoot(newRoot, handle.Path) {
			inside = append(inside, handleID)
		} else {
			outside = append(outside, handleID)
		}
	}
	return inside, outside
}

func (g *RootSwitchGuard) closedHandleCountLocked() int {
	count := 0
	for _, handleID := range g.handleSeq {
		if handle := g.handles[handleID]; handle != nil && handle.State == HandleClosed {
			count++
		}
	}
	return count
}

// CheckOwnership classifies every open handle against the new root.
func (g *RootSwitchGuard) CheckOwnership(requestID string) (OwnershipReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	request, exists := g.requests[requestID]
	if !exists {
		return OwnershipReport{}, ErrRequestNotFound
	}
	if err := terminalRequestError(request); err != nil {
		return OwnershipReport{}, err
	}

	inside, outside := g.classifyLocked(request.NewRoot)
	report := OwnershipReport{
		RequestID: requestID,
		Inside:    copyStringSlice(inside),
		Outside:   copyStringSlice(outside),
		Clean:     len(outside) == 0,
	}

	if len(outside) > 0 {
		request.State = RequestBlocked
		request.Blockers = copyStringSlice(outside)
	} else {
		request.State = RequestChecked
		request.Blockers = nil
	}
	return report, nil
}

// CloseExternalHandles closes every open handle outside the new root.
func (g *RootSwitchGuard) CloseExternalHandles(requestID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	request, exists := g.requests[requestID]
	if !exists {
		return 0, ErrRequestNotFound
	}
	if err := terminalRequestError(request); err != nil {
		return 0, err
	}

	_, outside := g.classifyLocked(request.NewRoot)
	closedCount := 0
	for _, handleID := range outside {
		handle := g.handles[handleID]
		if handle != nil && handle.State == HandleOpen {
			handle.State = HandleClosed
			closedCount++
		}
	}

	request.State = RequestChecked
	request.Blockers = nil
	return closedCount, nil
}

// CommitSwitch re-checks ownership and moves the root in one atomic step.
func (g *RootSwitchGuard) CommitSwitch(requestID string) (SwitchResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	request, exists := g.requests[requestID]
	if !exists {
		return SwitchResult{}, ErrRequestNotFound
	}
	if err := terminalRequestError(request); err != nil {
		return SwitchResult{}, err
	}

	_, outside := g.classifyLocked(request.NewRoot)
	if len(outside) > 0 {
		request.State = RequestBlocked
		request.Blockers = copyStringSlice(outside)
		return SwitchResult{
			RequestID:     requestID,
			Switched:      false,
			OldRoot:       g.root,
			NewRoot:       request.NewRoot,
			WorkDir:       request.WorkDir,
			Blockers:      copyStringSlice(outside),
			ClosedHandles: g.closedHandleCountLocked(),
			Reason:        ErrExternalHandles.Error(),
		}, ErrExternalHandles
	}

	request.State = RequestChecked
	request.Blockers = nil

	effectiveWorkDir := request.WorkDir
	if effectiveWorkDir == "" {
		effectiveWorkDir = request.NewRoot
	} else {
		effectiveWorkDir = path.Clean(effectiveWorkDir)
		if !pathWithinRoot(request.NewRoot, effectiveWorkDir) {
			return SwitchResult{
				RequestID:     requestID,
				Switched:      false,
				OldRoot:       g.root,
				NewRoot:       request.NewRoot,
				WorkDir:       request.WorkDir,
				Blockers:      []string{},
				ClosedHandles: g.closedHandleCountLocked(),
				Reason:        ErrWorkDirOutside.Error(),
			}, ErrWorkDirOutside
		}
	}

	oldRoot := g.root
	closedHandles := g.closedHandleCountLocked()

	g.root = request.NewRoot
	g.workDir = effectiveWorkDir
	request.WorkDir = effectiveWorkDir
	request.State = RequestCommitted
	request.Blockers = nil

	return SwitchResult{
		RequestID:     requestID,
		Switched:      true,
		OldRoot:       oldRoot,
		NewRoot:       request.NewRoot,
		WorkDir:       effectiveWorkDir,
		Blockers:      []string{},
		ClosedHandles: closedHandles,
		Reason:        "",
	}, nil
}

// AbortSwitch retires one pending request without touching the root.
func (g *RootSwitchGuard) AbortSwitch(requestID string) (Request, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	request, exists := g.requests[requestID]
	if !exists {
		return Request{}, ErrRequestNotFound
	}
	if err := terminalRequestError(request); err != nil {
		return Request{}, err
	}

	request.State = RequestAborted
	return cloneRequest(*request), nil
}

// RequestOf returns one switch request.
func (g *RootSwitchGuard) RequestOf(requestID string) (Request, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	request, exists := g.requests[requestID]
	if !exists {
		return Request{}, false
	}
	return cloneRequest(*request), true
}

// HandleOf returns one handle.
func (g *RootSwitchGuard) HandleOf(handleID string) (Handle, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	handle, exists := g.handles[handleID]
	if !exists {
		return Handle{}, false
	}
	return *handle, true
}

// Snapshot exports the root, the handles and the requests as JSON.
func (g *RootSwitchGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	document := snapshotDocument{
		Version:  snapshotVersion,
		Root:     g.root,
		WorkDir:  g.workDir,
		Handles:  make([]Handle, 0, len(g.handleSeq)),
		Requests: make([]Request, 0, len(g.reqOrder)),
	}

	for _, handleID := range g.handleSeq {
		document.Handles = append(document.Handles, *g.handles[handleID])
	}
	for _, requestID := range g.reqOrder {
		document.Requests = append(document.Requests, cloneRequest(*g.requests[requestID]))
	}

	return json.Marshal(document)
}

func snapshotStateFromDocument(document snapshotDocument) (
	string, string, map[string]*Handle, []string, map[string]*Request, []string, error,
) {
	if document.Version != snapshotVersion {
		return "", "", nil, nil, nil, nil, ErrBadSnapshot
	}

	root, err := normalizeAbsolutePath(document.Root)
	if err != nil {
		return "", "", nil, nil, nil, nil, err
	}
	workDir, err := normalizeAbsolutePath(document.WorkDir)
	if err != nil {
		return "", "", nil, nil, nil, nil, err
	}

	handles := make(map[string]*Handle, len(document.Handles))
	handleOrder := make([]string, 0, len(document.Handles))
	for _, item := range document.Handles {
		if strings.TrimSpace(item.ID) == "" {
			return "", "", nil, nil, nil, nil, ErrBadSnapshot
		}
		if item.Kind != HandleDir && item.Kind != HandleFile {
			return "", "", nil, nil, nil, nil, ErrBadSnapshot
		}
		if item.State != HandleOpen && item.State != HandleClosed {
			return "", "", nil, nil, nil, nil, ErrBadSnapshot
		}
		normalizedPath, err := normalizeAbsolutePath(item.Path)
		if err != nil {
			return "", "", nil, nil, nil, nil, err
		}
		if _, exists := handles[item.ID]; exists {
			return "", "", nil, nil, nil, nil, ErrBadSnapshot
		}

		handle := item
		handle.Path = normalizedPath
		handles[item.ID] = &handle
		handleOrder = append(handleOrder, item.ID)
	}

	requests := make(map[string]*Request, len(document.Requests))
	requestOrder := make([]string, 0, len(document.Requests))
	pendingCount := 0
	for _, item := range document.Requests {
		if strings.TrimSpace(item.ID) == "" {
			return "", "", nil, nil, nil, nil, ErrBadSnapshot
		}
		newRoot, err := normalizeAbsolutePath(item.NewRoot)
		if err != nil {
			return "", "", nil, nil, nil, nil, err
		}
		if item.State != RequestRequested &&
			item.State != RequestChecked &&
			item.State != RequestBlocked &&
			item.State != RequestCommitted &&
			item.State != RequestAborted {
			return "", "", nil, nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := requests[item.ID]; exists {
			return "", "", nil, nil, nil, nil, ErrBadSnapshot
		}

		request := item
		request.NewRoot = newRoot
		request.Blockers = copyStringSlice(item.Blockers)
		if request.WorkDir != "" {
			request.WorkDir = path.Clean(request.WorkDir)
		}
		if isPendingRequestState(request.State) {
			pendingCount++
		}

		requests[item.ID] = &request
		requestOrder = append(requestOrder, item.ID)
	}
	if pendingCount > 1 {
		return "", "", nil, nil, nil, nil, ErrBadSnapshot
	}

	for _, request := range requests {
		for _, blockerID := range request.Blockers {
			if _, exists := handles[blockerID]; !exists {
				return "", "", nil, nil, nil, nil, ErrBadSnapshot
			}
		}
	}

	return root, workDir, handles, handleOrder, requests, requestOrder, nil
}

// Restore loads a snapshot without turning a blocked request into a committed one.
func (g *RootSwitchGuard) Restore(data []byte) error {
	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return ErrBadSnapshot
	}

	root, workDir, handles, handleOrder, requests, requestOrder, err := snapshotStateFromDocument(document)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.root = root
	g.workDir = workDir
	g.handles = handles
	g.handleSeq = handleOrder
	g.requests = requests
	g.reqOrder = requestOrder
	return nil
}
