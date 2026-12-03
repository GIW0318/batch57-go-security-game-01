package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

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

	processes   map[string]ProcessState
	grants      map[string]Grant
	attachments map[string]AttachResult

	allowedAttaches int
	deniedAttaches  int
}

// NewPtraceScopeGuard builds an empty guard with the given limits.
func NewPtraceScopeGuard(cfg ScopeConfig) *PtraceScopeGuard {
	return &PtraceScopeGuard{
		cfg:         cfg,
		processes:   make(map[string]ProcessState),
		grants:      make(map[string]Grant),
		attachments: make(map[string]AttachResult),
	}
}

// Config returns the limits the guard was built with.
func (g *PtraceScopeGuard) Config() ScopeConfig {
	return g.cfg
}

// RegisterProcess adds one process under an optional parent.
func (g *PtraceScopeGuard) RegisterProcess(procID, userID, parentID string) (ProcessState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if procID == "" || userID == "" {
		return ProcessState{}, ErrInvalidProcess
	}
	if _, exists := g.processes[procID]; exists {
		return ProcessState{}, ErrProcessExists
	}

	depth := 0
	if parentID != "" {
		parent, ok := g.processes[parentID]
		if !ok {
			return ProcessState{}, ErrInvalidParent
		}
		depth = parent.Depth + 1
		if depth > g.cfg.MaxDepth {
			return ProcessState{}, ErrDepthLimit
		}
	}
	if len(g.processes) >= g.cfg.MaxProcesses {
		return ProcessState{}, ErrProcessLimit
	}

	p := ProcessState{
		ID:       procID,
		UserID:   userID,
		ParentID: parentID,
		Depth:    depth,
		State:    ProcessUnattached,
	}
	g.processes[procID] = p
	return p, nil
}

// ReparentProcess moves one process under a different parent.
func (g *PtraceScopeGuard) ReparentProcess(procID, newParentID string) (ProcessState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	_, ok := g.processes[procID]
	if !ok {
		return ProcessState{}, ErrProcessNotFound
	}
	if newParentID == "" || newParentID == procID {
		return ProcessState{}, ErrInvalidParent
	}
	newParent, ok := g.processes[newParentID]
	if !ok {
		return ProcessState{}, ErrInvalidParent
	}

	seen := make(map[string]bool)
	for cur := newParentID; cur != ""; {
		if cur == procID || seen[cur] {
			return ProcessState{}, ErrInvalidParent
		}
		seen[cur] = true
		parent, exists := g.processes[cur]
		if !exists {
			return ProcessState{}, ErrInvalidParent
		}
		cur = parent.ParentID
	}

	newDepth := newParent.Depth + 1
	if newDepth > g.cfg.MaxDepth {
		return ProcessState{}, ErrDepthLimit
	}

	children := g.childrenLocked()
	updates := map[string]int{procID: newDepth}
	queue := []string{procID}
	for len(queue) > 0 {
		parentID := queue[0]
		queue = queue[1:]
		parentDepth := updates[parentID]
		for _, childID := range children[parentID] {
			childDepth := parentDepth + 1
			if childDepth > g.cfg.MaxDepth {
				return ProcessState{}, ErrDepthLimit
			}
			updates[childID] = childDepth
			queue = append(queue, childID)
		}
	}

	for id, depth := range updates {
		p := g.processes[id]
		p.Depth = depth
		if id == procID {
			p.ParentID = newParentID
		}
		g.processes[id] = p
	}
	return g.processes[procID], nil
}

// Descendants lists the whole descendant chain of one process.
func (g *PtraceScopeGuard) Descendants(procID string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.processes[procID]; !ok {
		return nil, ErrProcessNotFound
	}

	children := g.childrenLocked()
	result := make([]string, 0)
	visited := map[string]bool{procID: true}
	level := []string{procID}
	for len(level) > 0 {
		next := make([]string, 0)
		for _, parentID := range level {
			for _, childID := range children[parentID] {
				if !visited[childID] {
					visited[childID] = true
					next = append(next, childID)
				}
			}
		}
		sort.Strings(next)
		for _, childID := range next {
			result = append(result, childID)
		}
		level = next
	}
	return result, nil
}

// AttachProcess resolves one attach request against the chain and grants.
func (g *PtraceScopeGuard) AttachProcess(requesterID, targetID, grantID string) (AttachResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	result, err := g.evaluateAttachLocked(requesterID, targetID, grantID, true)
	if err != nil {
		g.deniedAttaches++
	}
	return result, err
}

// DetachProcess releases one attached target.
func (g *PtraceScopeGuard) DetachProcess(targetID string) (ProcessState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	target, ok := g.processes[targetID]
	if !ok {
		return ProcessState{}, ErrProcessNotFound
	}
	if target.State != ProcessAttached {
		return ProcessState{}, ErrNotAttached
	}

	target.State = ProcessUnattached
	target.AttachedBy = ""
	g.processes[targetID] = target
	delete(g.attachments, targetID)
	return target, nil
}

// GrantCrossChain issues one single-use grant bound to grantee and target.
func (g *PtraceScopeGuard) GrantCrossChain(grantID, granteeID, targetID string) (Grant, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if grantID == "" {
		return Grant{}, ErrInvalidGrant
	}
	if _, exists := g.grants[grantID]; exists {
		return Grant{}, ErrGrantExists
	}
	if len(g.grants) >= g.cfg.MaxGrants {
		return Grant{}, ErrGrantLimit
	}
	if _, ok := g.processes[granteeID]; !ok {
		return Grant{}, ErrProcessNotFound
	}
	if _, ok := g.processes[targetID]; !ok {
		return Grant{}, ErrProcessNotFound
	}

	grant := Grant{
		ID:        grantID,
		GranteeID: granteeID,
		TargetID:  targetID,
		State:     GrantIssuedState,
	}
	g.grants[grantID] = grant
	return grant, nil
}

// GrantStateOf returns one grant record.
func (g *PtraceScopeGuard) GrantStateOf(grantID string) (Grant, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	grant, ok := g.grants[grantID]
	return grant, ok
}

// ProcessStateOf returns one process record.
func (g *PtraceScopeGuard) ProcessStateOf(procID string) (ProcessState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	process, ok := g.processes[procID]
	return process, ok
}

// Explain evaluates one attach request without changing any state.
func (g *PtraceScopeGuard) Explain(requesterID, targetID, grantID string) (Decision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	result, err := g.evaluateAttachLocked(requesterID, targetID, grantID, false)
	switch err {
	case ErrScopeDenied, ErrUserMismatch, ErrGrantMismatch, ErrGrantConsumed, ErrAlreadyAttached:
		err = nil
	}
	return decisionFromResult(result), err
}

// Stats returns the current counters.
func (g *PtraceScopeGuard) Stats() ScopeStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statsLocked()
}

const snapshotVersion = 1

type scopeSnapshot struct {
	Version     int            `json:"version"`
	Processes   []ProcessState `json:"processes"`
	Grants      []Grant        `json:"grants"`
	Attachments []AttachResult `json:"attachments"`
	Stats       ScopeStats     `json:"stats"`
}

// Snapshot exports processes, parent links, grants and attachments.
func (g *PtraceScopeGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	procIDs := make([]string, 0, len(g.processes))
	for id := range g.processes {
		procIDs = append(procIDs, id)
	}
	sort.Strings(procIDs)

	grantIDs := make([]string, 0, len(g.grants))
	for id := range g.grants {
		grantIDs = append(grantIDs, id)
	}
	sort.Strings(grantIDs)

	targetIDs := make([]string, 0, len(g.attachments))
	for id := range g.attachments {
		targetIDs = append(targetIDs, id)
	}
	sort.Strings(targetIDs)

	snap := scopeSnapshot{
		Version:     snapshotVersion,
		Processes:   make([]ProcessState, 0, len(procIDs)),
		Grants:      make([]Grant, 0, len(grantIDs)),
		Attachments: make([]AttachResult, 0, len(targetIDs)),
		Stats:       g.statsLocked(),
	}
	for _, id := range procIDs {
		snap.Processes = append(snap.Processes, g.processes[id])
	}
	for _, id := range grantIDs {
		snap.Grants = append(snap.Grants, g.grants[id])
	}
	for _, id := range targetIDs {
		snap.Attachments = append(snap.Attachments, g.attachments[id])
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (g *PtraceScopeGuard) Restore(data []byte) error {
	var snap scopeSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return ErrBadSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrBadSnapshot
	}

	processes, grants, attachments, err := g.validateSnapshot(snap)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	g.processes = processes
	g.grants = grants
	g.attachments = attachments
	g.allowedAttaches = snap.Stats.AllowedAttaches
	g.deniedAttaches = snap.Stats.DeniedAttaches
	g.mu.Unlock()
	return nil
}

func (g *PtraceScopeGuard) evaluateAttachLocked(requesterID, targetID, grantID string, mutate bool) (AttachResult, error) {
	result := AttachResult{
		RequesterID: requesterID,
		TargetID:    targetID,
		GrantID:     grantID,
	}

	requester, ok := g.processes[requesterID]
	if !ok {
		return result, ErrProcessNotFound
	}
	target, ok := g.processes[targetID]
	if !ok {
		return result, ErrProcessNotFound
	}
	if requester.UserID != target.UserID {
		result.Code = CodeUserMismatch
		return result, ErrUserMismatch
	}

	if attached, ok := g.attachments[targetID]; ok {
		if attached.RequesterID == requesterID {
			return attached, nil
		}
		result.Code = CodeAlreadyAttached
		return result, ErrAlreadyAttached
	}

	if g.onDescendantChainLocked(requesterID, targetID) {
		result = AttachResult{
			RequesterID: requesterID,
			TargetID:    targetID,
			Allowed:     true,
			Path:        PathDescendant,
			Code:        CodeDescendant,
		}
		if mutate {
			target.State = ProcessAttached
			target.AttachedBy = requesterID
			g.processes[targetID] = target
			g.attachments[targetID] = result
			g.allowedAttaches++
		}
		return result, nil
	}

	if grantID == "" {
		result.GrantID = ""
		result.Code = CodeCrossChain
		return result, ErrScopeDenied
	}

	grant, ok := g.grants[grantID]
	if !ok {
		result.Code = CodeCrossChain
		return result, ErrGrantNotFound
	}
	if grant.GranteeID != requesterID || grant.TargetID != targetID {
		result.Code = CodeGrantMismatch
		return result, ErrGrantMismatch
	}
	if grant.State == GrantConsumedState {
		result.Code = CodeGrantConsumed
		return result, ErrGrantConsumed
	}
	if grant.State != GrantIssuedState {
		result.Code = CodeCrossChain
		return result, ErrInvalidGrant
	}

	result = AttachResult{
		RequesterID: requesterID,
		TargetID:    targetID,
		Allowed:     true,
		Path:        PathGrant,
		GrantID:     grantID,
		Code:        CodeCrossChainGrant,
	}
	if mutate {
		grant.State = GrantConsumedState
		g.grants[grantID] = grant
		target.State = ProcessAttached
		target.AttachedBy = requesterID
		g.processes[targetID] = target
		g.attachments[targetID] = result
		g.allowedAttaches++
	}
	return result, nil
}

func (g *PtraceScopeGuard) onDescendantChainLocked(ancestorID, targetID string) bool {
	if ancestorID == "" || targetID == "" || ancestorID == targetID {
		return false
	}
	for cur, steps := targetID, 0; cur != "" && steps <= len(g.processes); steps++ {
		process, ok := g.processes[cur]
		if !ok {
			return false
		}
		cur = process.ParentID
		if cur == ancestorID {
			return true
		}
	}
	return false
}

func (g *PtraceScopeGuard) childrenLocked() map[string][]string {
	children := make(map[string][]string, len(g.processes))
	for id, process := range g.processes {
		if process.ParentID != "" {
			children[process.ParentID] = append(children[process.ParentID], id)
		}
	}
	return children
}

func (g *PtraceScopeGuard) statsLocked() ScopeStats {
	consumed := 0
	for _, grant := range g.grants {
		if grant.State == GrantConsumedState {
			consumed++
		}
	}
	return ScopeStats{
		Processes:       len(g.processes),
		IssuedGrants:    len(g.grants),
		ConsumedGrants:  consumed,
		AllowedAttaches: g.allowedAttaches,
		DeniedAttaches:  g.deniedAttaches,
	}
}

func decisionFromResult(result AttachResult) Decision {
	return Decision{
		RequesterID: result.RequesterID,
		TargetID:    result.TargetID,
		Allowed:     result.Allowed,
		Path:        result.Path,
		GrantID:     result.GrantID,
		Code:        result.Code,
	}
}

func (g *PtraceScopeGuard) validateSnapshot(snap scopeSnapshot) (map[string]ProcessState, map[string]Grant, map[string]AttachResult, error) {
	if snap.Version != snapshotVersion {
		return nil, nil, nil, ErrBadSnapshot
	}
	if len(snap.Processes) > g.cfg.MaxProcesses || len(snap.Grants) > g.cfg.MaxGrants {
		return nil, nil, nil, ErrBadSnapshot
	}

	processes := make(map[string]ProcessState, len(snap.Processes))
	for _, process := range snap.Processes {
		if process.ID == "" || process.UserID == "" {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := processes[process.ID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		if process.State != ProcessUnattached && process.State != ProcessAttached {
			return nil, nil, nil, ErrBadSnapshot
		}
		if process.Depth < 0 {
			return nil, nil, nil, ErrBadSnapshot
		}
		if process.ParentID != "" && process.ParentID == process.ID {
			return nil, nil, nil, ErrBadSnapshot
		}
		processes[process.ID] = process
	}

	const (
		unvisited = iota
		visiting
		visited
	)
	colors := make(map[string]int, len(processes))
	depths := make(map[string]int, len(processes))
	var visit func(string) (int, error)
	visit = func(id string) (int, error) {
		switch colors[id] {
		case visiting:
			return 0, ErrBadSnapshot
		case visited:
			return depths[id], nil
		}
		colors[id] = visiting
		process := processes[id]
		depth := 0
		if process.ParentID != "" {
			if _, ok := processes[process.ParentID]; !ok {
				return 0, ErrBadSnapshot
			}
			parentDepth, err := visit(process.ParentID)
			if err != nil {
				return 0, err
			}
			depth = parentDepth + 1
		}
		if depth > g.cfg.MaxDepth {
			return 0, ErrBadSnapshot
		}
		depths[id] = depth
		colors[id] = visited
		return depth, nil
	}
	for id, process := range processes {
		depth, err := visit(id)
		if err != nil || process.Depth != depth {
			return nil, nil, nil, ErrBadSnapshot
		}
	}

	grants := make(map[string]Grant, len(snap.Grants))
	consumedGrants := 0
	for _, grant := range snap.Grants {
		if grant.ID == "" || grant.GranteeID == "" || grant.TargetID == "" {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := grants[grant.ID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, ok := processes[grant.GranteeID]; !ok {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, ok := processes[grant.TargetID]; !ok {
			return nil, nil, nil, ErrBadSnapshot
		}
		if grant.State != GrantIssuedState && grant.State != GrantConsumedState {
			return nil, nil, nil, ErrBadSnapshot
		}
		if grant.State == GrantConsumedState {
			consumedGrants++
		}
		grants[grant.ID] = grant
	}

	attachments := make(map[string]AttachResult, len(snap.Attachments))
	for _, attachment := range snap.Attachments {
		if !attachment.Allowed || attachment.TargetID == "" || attachment.RequesterID == "" {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := attachments[attachment.TargetID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		target, ok := processes[attachment.TargetID]
		if !ok || target.State != ProcessAttached || target.AttachedBy != attachment.RequesterID {
			return nil, nil, nil, ErrBadSnapshot
		}
		requester, ok := processes[attachment.RequesterID]
		if !ok || requester.UserID != target.UserID {
			return nil, nil, nil, ErrBadSnapshot
		}
		switch attachment.Path {
		case PathDescendant:
			if attachment.Code != CodeDescendant || attachment.GrantID != "" {
				return nil, nil, nil, ErrBadSnapshot
			}
		case PathGrant:
			if attachment.Code != CodeCrossChainGrant || attachment.GrantID == "" {
				return nil, nil, nil, ErrBadSnapshot
			}
			grant, ok := grants[attachment.GrantID]
			if !ok || grant.State != GrantConsumedState ||
				grant.GranteeID != attachment.RequesterID || grant.TargetID != attachment.TargetID {
				return nil, nil, nil, ErrBadSnapshot
			}
		default:
			return nil, nil, nil, ErrBadSnapshot
		}
		attachments[attachment.TargetID] = attachment
	}
	for id, process := range processes {
		_, attached := attachments[id]
		if process.State == ProcessAttached {
			if process.AttachedBy == "" || !attached {
				return nil, nil, nil, ErrBadSnapshot
			}
		} else if process.AttachedBy != "" || attached {
			return nil, nil, nil, ErrBadSnapshot
		}
	}

	if snap.Stats.Processes != len(processes) ||
		snap.Stats.IssuedGrants != len(grants) ||
		snap.Stats.ConsumedGrants != consumedGrants ||
		snap.Stats.AllowedAttaches < len(attachments) ||
		snap.Stats.AllowedAttaches < consumedGrants ||
		snap.Stats.DeniedAttaches < 0 {
		return nil, nil, nil, ErrBadSnapshot
	}

	return processes, grants, attachments, nil
}
