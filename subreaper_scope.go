package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const snapshotVersion = 1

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

// proc is the mutable internal record behind a ProcessNode.
type proc struct {
	pid        int
	parentPID  int
	state      string
	subreaper  bool
	adopterPID int
	generation int
	exit       *ExitResult
}

func (p *proc) node() ProcessNode {
	return ProcessNode{
		PID:        p.pid,
		ParentPID:  p.parentPID,
		State:      p.state,
		Subreaper:  p.subreaper,
		AdopterPID: p.adopterPID,
		Generation: p.generation,
	}
}

// scopeRec is the mutable internal record behind a Scope.
type scopeRec struct {
	id       string
	rootPID  int
	maxDepth int
	state    string
	members  []int
	killed   []int
	report   *TerminationReport
}

func copyInts(in []int) []int {
	out := make([]int, len(in))
	copy(out, in)
	return out
}

func copyRecords(in []AdoptionRecord) []AdoptionRecord {
	out := make([]AdoptionRecord, len(in))
	copy(out, in)
	return out
}

func (sc *scopeRec) view() Scope {
	return Scope{
		ID:       sc.id,
		RootPID:  sc.rootPID,
		MaxDepth: sc.maxDepth,
		State:    sc.state,
		Members:  copyInts(sc.members),
		Killed:   copyInts(sc.killed),
	}
}

func repeatedExitResult(first *ExitResult) ExitResult {
	res := *first
	res.Repeated = true
	res.Adoptions = copyRecords(first.Adoptions)
	return res
}

func repeatedTerminationReport(first *TerminationReport) TerminationReport {
	res := *first
	res.Repeated = true
	res.Killed = copyInts(first.Killed)
	res.Survived = copyInts(first.Survived)
	return res
}

// SubreaperScope owns the process tree, adoption records and scopes.
// Every exported operation serializes through mu so exit/takeover and
// scope termination are atomic and idempotent under concurrent callers.
type SubreaperScope struct {
	mu        sync.Mutex
	nodes     map[int]*proc
	children  map[int][]int
	adoptions []AdoptionRecord
	seq       int
	scopes    map[string]*scopeRec
}

// NewSubreaperScope builds an empty process tree.
func NewSubreaperScope() *SubreaperScope {
	return &SubreaperScope{
		nodes:     make(map[int]*proc),
		children:  make(map[int][]int),
		adoptions: []AdoptionRecord{},
		scopes:    make(map[string]*scopeRec),
	}
}

// initLocked lazily initializes maps so a zero-value SubreaperScope is usable.
func (s *SubreaperScope) initLocked() {
	if s.nodes == nil {
		s.nodes = make(map[int]*proc)
	}
	if s.children == nil {
		s.children = make(map[int][]int)
	}
	if s.adoptions == nil {
		s.adoptions = []AdoptionRecord{}
	}
	if s.scopes == nil {
		s.scopes = make(map[string]*scopeRec)
	}
}

// reparentLocked moves child from its current parent to newParent and keeps
// the parent->children index consistent with the parent pointer.
func (s *SubreaperScope) reparentLocked(child *proc, newParent int) {
	oldParent := child.parentPID
	if oldParent == newParent {
		return
	}
	if list := s.children[oldParent]; list != nil {
		for i, pid := range list {
			if pid == child.pid {
				s.children[oldParent] = append(list[:i], list[i+1:]...)
				break
			}
		}
	}
	child.parentPID = newParent
	s.children[newParent] = append(s.children[newParent], child.pid)
}

// pickAdopterLocked selects the takeover target for the orphans of
// exitingPID. The nearest running marked subreaper ancestor wins; when no
// marked adoption point exists the nearest running ancestor is used.
// The exiting process itself is already marked exited and is never chosen.
func (s *SubreaperScope) pickAdopterLocked(exitingPID int) (int, bool) {
	exiting := s.nodes[exitingPID]
	if exiting == nil {
		return 0, false
	}
	cur := exiting.parentPID
	nearestLiving := 0
	for cur != 0 {
		node := s.nodes[cur]
		if node == nil {
			break
		}
		if node.state == ProcessRunning {
			if nearestLiving == 0 {
				nearestLiving = cur
			}
			if node.subreaper {
				return cur, true
			}
		}
		cur = node.parentPID
	}
	return nearestLiving, nearestLiving != 0
}

// exitProcessLocked transitions p to exited and takes over its live direct
// children according to the ancestor adoption rules. It appends exactly the
// records produced by this first exit and caches the result for idempotent
// repeat calls. Callers must hold s.mu and must only call it for a process
// that has not exited yet.
func (s *SubreaperScope) exitProcessLocked(p *proc) ExitResult {
	p.state = ProcessExited

	children := copyInts(s.children[p.pid])
	sort.Ints(children)

	taken := []AdoptionRecord{}
	for _, childPID := range children {
		child := s.nodes[childPID]
		if child == nil || child.parentPID != p.pid {
			continue
		}
		// Only living orphans are taken over. Already exited/reaped children
		// keep their historical edge and never gain duplicate records.
		if child.state != ProcessRunning {
			continue
		}
		adopterPID, ok := s.pickAdopterLocked(p.pid)
		if !ok {
			// No living ancestor: keep the original parent pointer and do
			// not write an adoption record.
			continue
		}

		child.generation++
		s.reparentLocked(child, adopterPID)
		child.adopterPID = adopterPID

		s.seq++
		record := AdoptionRecord{
			Seq:        s.seq,
			PID:        child.pid,
			FromParent: p.pid,
			ToParent:   adopterPID,
			Generation: child.generation,
		}
		s.adoptions = append(s.adoptions, record)
		taken = append(taken, record)
	}

	result := ExitResult{
		PID:       p.pid,
		State:     ProcessExited,
		Adoptions: taken,
		Repeated:  false,
	}
	p.exit = &result
	return result
}

// RegisterProcess adds one running process without a parent.
func (s *SubreaperScope) RegisterProcess(pid int) (ProcessNode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	if pid <= 0 {
		return ProcessNode{}, ErrInvalidPID
	}
	if _, exists := s.nodes[pid]; exists {
		return ProcessNode{}, ErrProcessExists
	}

	node := &proc{pid: pid, parentPID: 0, state: ProcessRunning}
	s.nodes[pid] = node
	s.children[0] = append(s.children[0], pid)
	return node.node(), nil
}

// AttachChild adds a parent edge from a running parent to a new child.
func (s *SubreaperScope) AttachChild(parentPID, childPID int) (ProcessNode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	if parentPID <= 0 || childPID <= 0 {
		return ProcessNode{}, ErrInvalidPID
	}
	parent := s.nodes[parentPID]
	if parent == nil {
		return ProcessNode{}, ErrProcessNotFound
	}
	if parent.state != ProcessRunning {
		return ProcessNode{}, ErrProcessExited
	}
	if childPID == parentPID {
		return ProcessNode{}, ErrSelfParent
	}
	if _, exists := s.nodes[childPID]; exists {
		return ProcessNode{}, ErrProcessExists
	}

	child := &proc{pid: childPID, parentPID: parentPID, state: ProcessRunning}
	s.nodes[childPID] = child
	s.children[parentPID] = append(s.children[parentPID], childPID)
	return child.node(), nil
}

// MarkSubreaper marks one running process as an adoption point.
func (s *SubreaperScope) MarkSubreaper(pid int) (ProcessNode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	if pid <= 0 {
		return ProcessNode{}, ErrInvalidPID
	}
	node := s.nodes[pid]
	if node == nil {
		return ProcessNode{}, ErrProcessNotFound
	}
	if node.state != ProcessRunning {
		return ProcessNode{}, ErrProcessExited
	}
	node.subreaper = true
	return node.node(), nil
}

// Exit moves one process to the exited state and adopts its children.
// Repeated calls return the cached first result with Repeated set true and
// never produce additional adoption records.
func (s *SubreaperScope) Exit(pid int) (ExitResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	if pid <= 0 {
		return ExitResult{}, ErrInvalidPID
	}
	node := s.nodes[pid]
	if node == nil {
		return ExitResult{}, ErrProcessNotFound
	}
	if node.exit != nil {
		return repeatedExitResult(node.exit), nil
	}
	return s.exitProcessLocked(node), nil
}

// Reap moves one exited process to the reaped state. Reaping an already
// reaped process returns its current record unchanged.
func (s *SubreaperScope) Reap(pid int) (ProcessNode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	if pid <= 0 {
		return ProcessNode{}, ErrInvalidPID
	}
	node := s.nodes[pid]
	if node == nil {
		return ProcessNode{}, ErrProcessNotFound
	}
	if node.state == ProcessRunning {
		return ProcessNode{}, ErrProcessState
	}
	if node.state == ProcessExited {
		node.state = ProcessReaped
	}
	return node.node(), nil
}

// collectMembersLocked walks the current parent/child tree from rootPID up to
// maxDepth edges and returns the running member PIDs in ascending order.
func (s *SubreaperScope) collectMembersLocked(rootPID, maxDepth int) []int {
	type frontier struct {
		pid   int
		depth int
	}
	members := []int{}
	seen := map[int]bool{rootPID: true}
	queue := []frontier{{pid: rootPID, depth: 0}}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]

		if node := s.nodes[cur.pid]; node != nil && node.state == ProcessRunning {
			members = append(members, cur.pid)
		}
		if cur.depth >= maxDepth {
			continue
		}
		for _, childPID := range s.children[cur.pid] {
			if seen[childPID] {
				continue
			}
			seen[childPID] = true
			queue = append(queue, frontier{pid: childPID, depth: cur.depth + 1})
		}
	}

	sort.Ints(members)
	return members
}

// freezeLocked captures the depth-limited living member set of an open scope.
func (s *SubreaperScope) freezeLocked(sc *scopeRec) {
	sc.members = s.collectMembersLocked(sc.rootPID, sc.maxDepth)
	sc.state = ScopeFrozen
}

// OpenScope opens a termination scope rooted at one running process.
func (s *SubreaperScope) OpenScope(scopeID string, rootPID, maxDepth int) (Scope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	if strings.TrimSpace(scopeID) == "" {
		return Scope{}, ErrInvalidScope
	}
	if maxDepth < 0 {
		return Scope{}, ErrInvalidScope
	}
	if _, exists := s.scopes[scopeID]; exists {
		return Scope{}, ErrScopeExists
	}
	root := s.nodes[rootPID]
	if root == nil {
		return Scope{}, ErrProcessNotFound
	}
	if root.state != ProcessRunning {
		return Scope{}, ErrProcessExited
	}

	sc := &scopeRec{
		id:       scopeID,
		rootPID:  rootPID,
		maxDepth: maxDepth,
		state:    ScopeOpen,
		members:  []int{},
		killed:   []int{},
	}
	s.scopes[scopeID] = sc
	return sc.view(), nil
}

// FreezeScope captures the surviving members of one open scope. A frozen
// scope keeps its original member set on repeated calls; a closed scope is
// rejected with ErrScopeState.
func (s *SubreaperScope) FreezeScope(scopeID string) (Scope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	sc := s.scopes[scopeID]
	if sc == nil {
		return Scope{}, ErrScopeNotFound
	}
	if sc.state == ScopeClosed {
		return Scope{}, ErrScopeState
	}
	if sc.state == ScopeOpen {
		s.freezeLocked(sc)
	}
	return sc.view(), nil
}

// Terminate propagates termination to the frozen members of one scope. An
// open scope is frozen first. Members are processed in ascending PID order;
// running members exit (with the normal takeover rules) and are reported as
// Killed, while members already gone are reported as Survived. Only frozen
// members are touched; repeated calls return the cached first report.
func (s *SubreaperScope) Terminate(scopeID string) (TerminationReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	sc := s.scopes[scopeID]
	if sc == nil {
		return TerminationReport{}, ErrScopeNotFound
	}
	if sc.report != nil {
		return repeatedTerminationReport(sc.report), nil
	}
	if sc.state == ScopeOpen {
		s.freezeLocked(sc)
	}

	killed := []int{}
	survived := []int{}
	for _, pid := range sc.members {
		node := s.nodes[pid]
		if node == nil {
			continue
		}
		if node.state == ProcessRunning {
			s.exitProcessLocked(node)
			killed = append(killed, pid)
		} else {
			survived = append(survived, pid)
		}
	}

	report := TerminationReport{
		ScopeID:  scopeID,
		Killed:   killed,
		Survived: survived,
		Closed:   true,
		Repeated: false,
	}
	cached := report
	cached.Killed = copyInts(killed)
	cached.Survived = copyInts(survived)
	sc.killed = copyInts(killed)
	sc.state = ScopeClosed
	sc.report = &cached
	return report, nil
}

// TreeNode returns one process record.
func (s *SubreaperScope) TreeNode(pid int) (ProcessNode, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	node := s.nodes[pid]
	if node == nil {
		return ProcessNode{}, false
	}
	return node.node(), true
}

// Adoptions lists all adoption records in sequence order.
func (s *SubreaperScope) Adoptions() []AdoptionRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	return copyRecords(s.adoptions)
}

// ScopeState returns one scope record.
func (s *SubreaperScope) ScopeState(scopeID string) (Scope, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	sc := s.scopes[scopeID]
	if sc == nil {
		return Scope{}, false
	}
	return sc.view(), true
}

// ---- snapshot serialization ----

type snapshotFile struct {
	Version   int              `json:"version"`
	Seq       int              `json:"seq"`
	Nodes     []snapshotNode   `json:"nodes"`
	Adoptions []AdoptionRecord `json:"adoptions"`
	Scopes    []snapshotScope  `json:"scopes"`
}

type snapshotNode struct {
	PID        int         `json:"pid"`
	ParentPID  int         `json:"parent_pid"`
	State      string      `json:"state"`
	Subreaper  bool        `json:"subreaper"`
	AdopterPID int         `json:"adopter_pid"`
	Generation int         `json:"generation"`
	Exit       *ExitResult `json:"exit,omitempty"`
}

type snapshotScope struct {
	ID       string             `json:"id"`
	RootPID  int                `json:"root_pid"`
	MaxDepth int                `json:"max_depth"`
	State    string             `json:"state"`
	Members  []int              `json:"members"`
	Killed   []int              `json:"killed"`
	Report   *TerminationReport `json:"report,omitempty"`
}

func intsOrEmpty(in []int) []int {
	if in == nil {
		return []int{}
	}
	return copyInts(in)
}

// Snapshot exports processes, adoption records, exit results and scopes as
// a versioned JSON payload.
func (s *SubreaperScope) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	file := snapshotFile{
		Version:   snapshotVersion,
		Seq:       s.seq,
		Nodes:     []snapshotNode{},
		Adoptions: copyRecords(s.adoptions),
		Scopes:    []snapshotScope{},
	}

	pids := make([]int, 0, len(s.nodes))
	for pid := range s.nodes {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	for _, pid := range pids {
		node := s.nodes[pid]
		file.Nodes = append(file.Nodes, snapshotNode{
			PID:        node.pid,
			ParentPID:  node.parentPID,
			State:      node.state,
			Subreaper:  node.subreaper,
			AdopterPID: node.adopterPID,
			Generation: node.generation,
			Exit:       node.exit,
		})
	}

	scopeIDs := make([]string, 0, len(s.scopes))
	for id := range s.scopes {
		scopeIDs = append(scopeIDs, id)
	}
	sort.Strings(scopeIDs)
	for _, id := range scopeIDs {
		sc := s.scopes[id]
		file.Scopes = append(file.Scopes, snapshotScope{
			ID:       sc.id,
			RootPID:  sc.rootPID,
			MaxDepth: sc.maxDepth,
			State:    sc.state,
			Members:  intsOrEmpty(sc.members),
			Killed:   intsOrEmpty(sc.killed),
			Report:   sc.report,
		})
	}

	data, err := json.Marshal(file)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore loads a snapshot atomically. Every byte is decoded and validated
// before the live state is replaced, so a corrupt payload leaves the current
// tree untouched and reports ErrBadSnapshot.
func (s *SubreaperScope) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ErrBadSnapshot
	}
	if file.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	newNodes := make(map[int]*proc, len(file.Nodes))
	for _, nd := range file.Nodes {
		if nd.PID <= 0 {
			return ErrBadSnapshot
		}
		if _, dup := newNodes[nd.PID]; dup {
			return ErrBadSnapshot
		}
		if nd.State != ProcessRunning && nd.State != ProcessExited && nd.State != ProcessReaped {
			return ErrBadSnapshot
		}
		if nd.Generation < 0 {
			return ErrBadSnapshot
		}
		newNodes[nd.PID] = &proc{
			pid:        nd.PID,
			parentPID:  nd.ParentPID,
			state:      nd.State,
			subreaper:  nd.Subreaper,
			adopterPID: nd.AdopterPID,
			generation: nd.Generation,
			exit:       nd.Exit,
		}
	}

	newChildren := make(map[int][]int)
	for _, node := range newNodes {
		if node.parentPID != 0 {
			if _, ok := newNodes[node.parentPID]; !ok {
				return ErrBadSnapshot
			}
			newChildren[node.parentPID] = append(newChildren[node.parentPID], node.pid)
		} else {
			newChildren[0] = append(newChildren[0], node.pid)
		}
		if node.adopterPID != 0 {
			if _, ok := newNodes[node.adopterPID]; !ok {
				return ErrBadSnapshot
			}
		}
	}
	for parent := range newChildren {
		sort.Ints(newChildren[parent])
	}

	newAdoptions := make([]AdoptionRecord, 0, len(file.Adoptions))
	maxSeq := 0
	for _, record := range file.Adoptions {
		if record.Seq <= 0 || record.PID <= 0 || record.FromParent <= 0 || record.ToParent <= 0 {
			return ErrBadSnapshot
		}
		if _, ok := newNodes[record.PID]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := newNodes[record.FromParent]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := newNodes[record.ToParent]; !ok {
			return ErrBadSnapshot
		}
		if record.Generation < 0 {
			return ErrBadSnapshot
		}
		if record.Seq > maxSeq {
			maxSeq = record.Seq
		}
		newAdoptions = append(newAdoptions, record)
	}
	sort.SliceStable(newAdoptions, func(i, j int) bool {
		return newAdoptions[i].Seq < newAdoptions[j].Seq
	})

	newScopes := make(map[string]*scopeRec, len(file.Scopes))
	for _, sd := range file.Scopes {
		if strings.TrimSpace(sd.ID) == "" {
			return ErrBadSnapshot
		}
		if _, dup := newScopes[sd.ID]; dup {
			return ErrBadSnapshot
		}
		if sd.RootPID <= 0 {
			return ErrBadSnapshot
		}
		if _, ok := newNodes[sd.RootPID]; !ok {
			return ErrBadSnapshot
		}
		if sd.MaxDepth < 0 {
			return ErrBadSnapshot
		}
		if sd.State != ScopeOpen && sd.State != ScopeFrozen && sd.State != ScopeClosed {
			return ErrBadSnapshot
		}
		for _, pid := range sd.Members {
			if _, ok := newNodes[pid]; !ok {
				return ErrBadSnapshot
			}
		}
		for _, pid := range sd.Killed {
			if _, ok := newNodes[pid]; !ok {
				return ErrBadSnapshot
			}
		}
		var report *TerminationReport
		if sd.Report != nil {
			copied := *sd.Report
			copied.Killed = copyInts(sd.Report.Killed)
			copied.Survived = copyInts(sd.Report.Survived)
			if copied.ScopeID == "" {
				copied.ScopeID = sd.ID
			}
			report = &copied
		}
		newScopes[sd.ID] = &scopeRec{
			id:       sd.ID,
			rootPID:  sd.RootPID,
			maxDepth: sd.MaxDepth,
			state:    sd.State,
			members:  copyInts(sd.Members),
			killed:   copyInts(sd.Killed),
			report:   report,
		}
	}

	newSeq := file.Seq
	if newSeq < maxSeq {
		newSeq = maxSeq
	}

	// All payload content validated: swap the live state in one step.
	s.nodes = newNodes
	s.children = newChildren
	s.adoptions = newAdoptions
	s.seq = newSeq
	s.scopes = newScopes
	return nil
}
