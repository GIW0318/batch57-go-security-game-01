package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const signalSnapshotVersion = 1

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

// pendingQueue keeps the retained pending request for every distinct signal
// number of one target. The order slice is the delivery order.
type pendingQueue struct {
	order    []string
	bySignal map[int]string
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
	pending   map[string]*pendingQueue
	mu        sync.Mutex
}

// NewSignalDomainGate builds the gate with the given limits. A non-positive
// limit means that the corresponding dimension is unbounded.
func NewSignalDomainGate(cfg GateConfig) *SignalDomainGate {
	return &SignalDomainGate{
		cfg:       cfg,
		domains:   make(map[string]*DomainState),
		exits:     make(map[string]DomainExit),
		processes: make(map[string]*ProcessIdentity),
		requests:  make(map[string]*SignalRequest),
		pending:   make(map[string]*pendingQueue),
	}
}

// Config returns the limits the gate was built with.
func (g *SignalDomainGate) Config() GateConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the logical tick used for arrival and audit records.
func (g *SignalDomainGate) SetNow(tick int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = tick
}

// RegisterDomain adds one active isolation domain.
func (g *SignalDomainGate) RegisterDomain(domainID string) (DomainState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(domainID) == "" {
		return DomainState{}, ErrInvalidDomain
	}
	if _, ok := g.domains[domainID]; ok {
		return DomainState{}, ErrDomainExists
	}
	if g.cfg.MaxDomains > 0 && len(g.domains) >= g.cfg.MaxDomains {
		return DomainState{}, ErrDomainLimit
	}

	domain := &DomainState{ID: domainID, State: DomainActive}
	g.domains[domainID] = domain
	return *domain, nil
}

// DomainStateOf returns one domain record.
func (g *SignalDomainGate) DomainStateOf(domainID string) (DomainState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	domain, ok := g.domains[domainID]
	if !ok {
		return DomainState{}, false
	}
	return *domain, true
}

// RegisterProcess adds one process to a domain at a start generation.
func (g *SignalDomainGate) RegisterProcess(processID, domainID string, startGeneration int64) (ProcessIdentity, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(processID) == "" {
		return ProcessIdentity{}, ErrInvalidProcess
	}
	if startGeneration <= 0 {
		return ProcessIdentity{}, ErrInvalidGeneration
	}

	domain, ok := g.domains[domainID]
	if !ok {
		return ProcessIdentity{}, ErrDomainNotFound
	}
	if domain.State != DomainActive {
		return ProcessIdentity{}, ErrDomainExited
	}

	if existing, ok := g.processes[processID]; ok {
		switch existing.State {
		case ProcessBlocked, ProcessDeliverable:
			return *existing, ErrProcessExists
		case ProcessExited, ProcessRemoved:
			if startGeneration <= existing.StartGeneration {
				return *existing, ErrStaleGeneration
			}
			if g.cfg.MaxProcesses > 0 && g.liveProcessCountLocked() >= g.cfg.MaxProcesses {
				return *existing, ErrProcessLimit
			}
			// Recycling an identifier must discard every old pending item before
			// the new generation can receive anything.
			g.tombstoneTargetLocked(processID)

			process := &ProcessIdentity{
				ID:              processID,
				DomainID:        domainID,
				StartGeneration: startGeneration,
				State:           ProcessBlocked,
			}
			g.processes[processID] = process
			return *process, nil
		default:
			return *existing, ErrProcessState
		}
	}

	if g.cfg.MaxProcesses > 0 && g.liveProcessCountLocked() >= g.cfg.MaxProcesses {
		return ProcessIdentity{}, ErrProcessLimit
	}

	process := &ProcessIdentity{
		ID:              processID,
		DomainID:        domainID,
		StartGeneration: startGeneration,
		State:           ProcessBlocked,
	}
	g.processes[processID] = process
	return *process, nil
}

// MarkDeliverable moves a process into the deliverable state.
func (g *SignalDomainGate) MarkDeliverable(processID string) (ProcessIdentity, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[processID]
	if !ok {
		return ProcessIdentity{}, ErrProcessNotFound
	}

	switch process.State {
	case ProcessDeliverable:
		return *process, nil
	case ProcessBlocked:
		if domain, ok := g.domains[process.DomainID]; !ok || domain.State != DomainActive {
			return *process, ErrProcessState
		}
		process.State = ProcessDeliverable
		return *process, nil
	case ProcessRemoved, ProcessExited:
		return *process, ErrProcessState
	default:
		return *process, ErrProcessState
	}
}

// RemoveProcess takes a process out of its domain without exiting the domain.
func (g *SignalDomainGate) RemoveProcess(processID string) (ProcessIdentity, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[processID]
	if !ok {
		return ProcessIdentity{}, ErrProcessNotFound
	}
	if process.State != ProcessBlocked && process.State != ProcessDeliverable {
		return *process, ErrProcessState
	}

	// A removed process can never be settled again, so none of its old
	// generation pending items may survive into a later reuse of the id.
	g.tombstoneTargetLocked(processID)
	process.State = ProcessRemoved
	process.DomainID = ""
	return *process, nil
}

// SubmitSignal records one same-domain delivery request.
func (g *SignalDomainGate) SubmitSignal(requestID, senderID, targetID string, targetGeneration int64, signal int) (SignalRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(requestID) == "" {
		return SignalRequest{}, ErrInvalidRequest
	}
	if signal <= 0 {
		return SignalRequest{}, ErrInvalidSignal
	}
	if existing, ok := g.requests[requestID]; ok {
		return *existing, ErrRequestExists
	}

	g.seq++
	request := SignalRequest{
		ID:         requestID,
		SenderID:   senderID,
		TargetID:   targetID,
		Generation: targetGeneration,
		Signal:     signal,
		Tick:       g.now,
		Sequence:   g.seq,
		State:      SignalRejected,
	}

	sender, senderOK := g.processes[senderID]
	if !senderOK {
		g.requests[requestID] = &request
		return request, ErrSenderNotFound
	}

	target, targetOK := g.processes[targetID]
	if !targetOK {
		g.rejectLocked(&request, RejectTargetMissing)
		return request, ErrTargetNotFound
	}
	if target.State == ProcessRemoved {
		// The target has no domain any more, so there cannot be a legitimate
		// same-domain delivery to it.
		g.rejectLocked(&request, RejectCrossDomain)
		return request, ErrCrossDomain
	}
	if target.State == ProcessExited {
		g.rejectLocked(&request, RejectTargetExited)
		return request, ErrTargetExited
	}
	if sender.State == ProcessRemoved || sender.State == ProcessExited {
		g.rejectLocked(&request, RejectCrossDomain)
		return request, ErrCrossDomain
	}

	senderDomain, senderDomainOK := g.domains[sender.DomainID]
	targetDomain, targetDomainOK := g.domains[target.DomainID]
	if !targetDomainOK || targetDomain.State != DomainActive {
		g.rejectLocked(&request, RejectTargetExited)
		return request, ErrTargetExited
	}
	if !senderDomainOK || senderDomain.State != DomainActive ||
		sender.DomainID == "" || target.DomainID == "" ||
		sender.DomainID != target.DomainID {
		g.rejectLocked(&request, RejectCrossDomain)
		return request, ErrCrossDomain
	}
	if targetGeneration != target.StartGeneration {
		g.rejectLocked(&request, RejectStaleGeneration)
		return request, ErrStaleGeneration
	}

	if queue, ok := g.pending[targetID]; ok {
		if retainedID, merged := queue.bySignal[signal]; merged {
			request.State = SignalMerged
			request.MergedInto = retainedID
			g.requests[requestID] = &request
			return request, nil
		}
		if g.cfg.MaxPendingPerTarget > 0 && len(queue.order) >= g.cfg.MaxPendingPerTarget {
			g.rejectLocked(&request, RejectPendingLimit)
			return request, ErrPendingLimit
		}
	}

	queue, ok := g.pending[targetID]
	if !ok {
		queue = &pendingQueue{bySignal: make(map[int]string)}
		g.pending[targetID] = queue
	}
	request.State = SignalPending
	queue.order = append(queue.order, requestID)
	queue.bySignal[signal] = requestID
	g.requests[requestID] = &request
	return request, nil
}

// PendingSignals lists the pending requests of one target in arrival order.
func (g *SignalDomainGate) PendingSignals(targetID string) []SignalRequest {
	g.mu.Lock()
	defer g.mu.Unlock()

	queue, ok := g.pending[targetID]
	if !ok || len(queue.order) == 0 {
		return nil
	}

	result := make([]SignalRequest, 0, len(queue.order))
	for _, requestID := range queue.order {
		request, ok := g.requests[requestID]
		if !ok || request.State != SignalPending {
			continue
		}
		result = append(result, *request)
	}
	return result
}

// SettlePending delivers the pending signals of a deliverable target.
func (g *SignalDomainGate) SettlePending(targetID string, targetGeneration int64) (SettleResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[targetID]
	if !ok {
		return SettleResult{}, ErrTargetNotFound
	}

	switch process.State {
	case ProcessExited:
		return SettleResult{}, ErrTargetExited
	case ProcessBlocked, ProcessRemoved:
		return SettleResult{}, ErrTargetNotDeliverable
	case ProcessDeliverable:
		// continue below
	default:
		return SettleResult{}, ErrTargetNotDeliverable
	}

	domain, ok := g.domains[process.DomainID]
	if !ok || domain.State != DomainActive {
		return SettleResult{}, ErrTargetExited
	}
	if targetGeneration != process.StartGeneration {
		return SettleResult{}, ErrStaleGeneration
	}

	result := SettleResult{TargetID: targetID, Generation: targetGeneration}
	queue, ok := g.pending[targetID]
	if !ok || len(queue.order) == 0 {
		delete(g.pending, targetID)
		return result, nil
	}

	for _, requestID := range queue.order {
		request, ok := g.requests[requestID]
		if !ok || request.State != SignalPending {
			continue
		}
		// A pending item from an older incarnation must never reach this
		// generation even if it somehow survived an earlier operation.
		if request.TargetID != targetID || request.Generation != process.StartGeneration {
			request.State = SignalTombstoned
			continue
		}
		request.State = SignalSettled
		result.SignalNumbers = append(result.SignalNumbers, request.Signal)
		result.RequestIDs = append(result.RequestIDs, request.ID)
	}
	delete(g.pending, targetID)
	return result, nil
}

// ExitDomain retires a domain and tombstones its pending signals.
func (g *SignalDomainGate) ExitDomain(domainID string) (DomainExit, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	domain, ok := g.domains[domainID]
	if !ok {
		return DomainExit{}, ErrDomainNotFound
	}
	if domain.State == DomainExited {
		if previous, ok := g.exits[domainID]; ok {
			return previous, nil
		}
		return DomainExit{DomainID: domainID}, nil
	}

	processIDs := make([]string, 0)
	for processID, process := range g.processes {
		if process.DomainID != domainID {
			continue
		}
		if process.State == ProcessRemoved || process.State == ProcessExited {
			continue
		}
		processIDs = append(processIDs, processID)
	}

	tombstoned := 0
	for _, processID := range processIDs {
		tombstoned += g.tombstoneTargetLocked(processID)
	}
	for _, processID := range processIDs {
		g.processes[processID].State = ProcessExited
	}

	domain.State = DomainExited
	exit := DomainExit{
		DomainID:   domainID,
		Tombstoned: tombstoned,
		Processes:  len(processIDs),
	}
	g.exits[domainID] = exit
	return exit, nil
}

// RequestStateOf returns one recorded signal request.
func (g *SignalDomainGate) RequestStateOf(requestID string) (SignalRequest, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	request, ok := g.requests[requestID]
	if !ok {
		return SignalRequest{}, false
	}
	return *request, true
}

// Rejections lists the audited rejections in occurrence order.
func (g *SignalDomainGate) Rejections() []RejectReason {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(g.rejects) == 0 {
		return nil
	}
	result := make([]RejectReason, len(g.rejects))
	copy(result, g.rejects)
	return result
}

// signalGateSnapshot is the on-wire form of the gate state. Pending order is
// reconstructed from the request sequence, which is the arrival sequence.
type signalGateSnapshot struct {
	Version   int               `json:"version"`
	Now       int64             `json:"now"`
	Seq       int64             `json:"seq"`
	Domains   []DomainState     `json:"domains"`
	Exits     []DomainExit      `json:"exits"`
	Processes []ProcessIdentity `json:"processes"`
	Requests  []SignalRequest   `json:"requests"`
	Rejects   []RejectReason    `json:"rejects"`
}

// Snapshot exports domains, processes, requests and rejection records.
func (g *SignalDomainGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := signalGateSnapshot{
		Version: signalSnapshotVersion,
		Now:     g.now,
		Seq:     g.seq,
	}

	snapshot.Domains = make([]DomainState, 0, len(g.domains))
	for _, domain := range g.domains {
		snapshot.Domains = append(snapshot.Domains, *domain)
	}
	sort.Slice(snapshot.Domains, func(i, j int) bool {
		return snapshot.Domains[i].ID < snapshot.Domains[j].ID
	})

	snapshot.Exits = make([]DomainExit, 0, len(g.exits))
	for _, exit := range g.exits {
		snapshot.Exits = append(snapshot.Exits, exit)
	}
	sort.Slice(snapshot.Exits, func(i, j int) bool {
		return snapshot.Exits[i].DomainID < snapshot.Exits[j].DomainID
	})

	snapshot.Processes = make([]ProcessIdentity, 0, len(g.processes))
	for _, process := range g.processes {
		snapshot.Processes = append(snapshot.Processes, *process)
	}
	sort.Slice(snapshot.Processes, func(i, j int) bool {
		return snapshot.Processes[i].ID < snapshot.Processes[j].ID
	})

	snapshot.Requests = make([]SignalRequest, 0, len(g.requests))
	for _, request := range g.requests {
		snapshot.Requests = append(snapshot.Requests, *request)
	}
	sort.Slice(snapshot.Requests, func(i, j int) bool {
		if snapshot.Requests[i].Sequence != snapshot.Requests[j].Sequence {
			return snapshot.Requests[i].Sequence < snapshot.Requests[j].Sequence
		}
		return snapshot.Requests[i].ID < snapshot.Requests[j].ID
	})

	if len(g.rejects) > 0 {
		snapshot.Rejects = make([]RejectReason, len(g.rejects))
		copy(snapshot.Rejects, g.rejects)
	}

	return json.Marshal(snapshot)
}

// Restore loads a snapshot atomically. A malformed snapshot leaves the
// current gate contents untouched.
func (g *SignalDomainGate) Restore(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ErrBadSnapshot
	}

	var snapshot signalGateSnapshot
	if err := json.Unmarshal(trimmed, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != signalSnapshotVersion || snapshot.Seq < 0 {
		return ErrBadSnapshot
	}

	domains := make(map[string]*DomainState, len(snapshot.Domains))
	for _, domain := range snapshot.Domains {
		if strings.TrimSpace(domain.ID) == "" {
			return ErrBadSnapshot
		}
		if domain.State != DomainActive && domain.State != DomainExited {
			return ErrBadSnapshot
		}
		if _, duplicate := domains[domain.ID]; duplicate {
			return ErrBadSnapshot
		}
		copied := domain
		domains[domain.ID] = &copied
	}

	exits := make(map[string]DomainExit, len(snapshot.Exits))
	for _, exit := range snapshot.Exits {
		domain, ok := domains[exit.DomainID]
		if !ok || domain.State != DomainExited || exit.Tombstoned < 0 || exit.Processes < 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := exits[exit.DomainID]; duplicate {
			return ErrBadSnapshot
		}
		exits[exit.DomainID] = exit
	}
	for domainID, domain := range domains {
		if domain.State == DomainExited {
			if _, ok := exits[domainID]; !ok {
				return ErrBadSnapshot
			}
		}
	}

	processes := make(map[string]*ProcessIdentity, len(snapshot.Processes))
	for _, process := range snapshot.Processes {
		if strings.TrimSpace(process.ID) == "" || process.StartGeneration <= 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := processes[process.ID]; duplicate {
			return ErrBadSnapshot
		}
		switch process.State {
		case ProcessBlocked, ProcessDeliverable:
			domain, ok := domains[process.DomainID]
			if !ok || domain.State != DomainActive {
				return ErrBadSnapshot
			}
		case ProcessRemoved:
			if process.DomainID != "" {
				return ErrBadSnapshot
			}
		case ProcessExited:
			if process.DomainID != "" {
				domain, ok := domains[process.DomainID]
				if !ok || domain.State != DomainExited {
					return ErrBadSnapshot
				}
			}
		default:
			return ErrBadSnapshot
		}
		copied := process
		processes[process.ID] = &copied
	}

	requests := make(map[string]*SignalRequest, len(snapshot.Requests))
	maxSequence := int64(0)
	seenSequences := make(map[int64]string, len(snapshot.Requests))
	for _, request := range snapshot.Requests {
		if strings.TrimSpace(request.ID) == "" || request.Signal <= 0 || request.Sequence <= 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := requests[request.ID]; duplicate {
			return ErrBadSnapshot
		}
		if _, duplicate := seenSequences[request.Sequence]; duplicate {
			return ErrBadSnapshot
		} else {
			seenSequences[request.Sequence] = request.ID
		}
		if request.Sequence > maxSequence {
			maxSequence = request.Sequence
		}
		switch request.State {
		case SignalPending, SignalMerged, SignalSettled, SignalTombstoned, SignalRejected:
		default:
			return ErrBadSnapshot
		}
		if request.State != SignalMerged && request.MergedInto != "" {
			return ErrBadSnapshot
		}
		copied := request
		requests[request.ID] = &copied
	}
	if snapshot.Seq < maxSequence {
		return ErrBadSnapshot
	}

	for _, request := range requests {
		if request.State == SignalMerged {
			if request.MergedInto == "" || request.MergedInto == request.ID {
				return ErrBadSnapshot
			}
			parent, ok := requests[request.MergedInto]
			if !ok || parent.TargetID != request.TargetID || parent.Signal != request.Signal ||
				parent.Sequence >= request.Sequence {
				return ErrBadSnapshot
			}
		}
	}

	type pendingEntry struct {
		request *SignalRequest
	}
	pendingByTarget := make(map[string][]pendingEntry)
	for _, request := range requests {
		if request.State != SignalPending {
			continue
		}
		process, ok := processes[request.TargetID]
		if !ok {
			return ErrBadSnapshot
		}
		if process.State != ProcessBlocked && process.State != ProcessDeliverable {
			return ErrBadSnapshot
		}
		if request.Generation != process.StartGeneration {
			return ErrBadSnapshot
		}
		domain, ok := domains[process.DomainID]
		if !ok || domain.State != DomainActive {
			return ErrBadSnapshot
		}
		pendingByTarget[request.TargetID] = append(pendingByTarget[request.TargetID], pendingEntry{request: request})
	}

	pending := make(map[string]*pendingQueue, len(pendingByTarget))
	for targetID, entries := range pendingByTarget {
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].request.Sequence < entries[j].request.Sequence
		})
		queue := &pendingQueue{bySignal: make(map[int]string, len(entries))}
		for _, entry := range entries {
			if _, duplicate := queue.bySignal[entry.request.Signal]; duplicate {
				return ErrBadSnapshot
			}
			queue.order = append(queue.order, entry.request.ID)
			queue.bySignal[entry.request.Signal] = entry.request.ID
		}
		pending[targetID] = queue
	}

	for _, rejection := range snapshot.Rejects {
		switch rejection.Code {
		case RejectCrossDomain, RejectStaleGeneration, RejectTargetMissing, RejectTargetExited, RejectPendingLimit:
		default:
			return ErrBadSnapshot
		}
		if _, ok := requests[rejection.RequestID]; !ok {
			return ErrBadSnapshot
		}
	}
	if len(snapshot.Rejects) > 0 {
		// Keep a private copy so callers cannot mutate restored audit history.
		rejects := make([]RejectReason, len(snapshot.Rejects))
		copy(rejects, snapshot.Rejects)
		snapshot.Rejects = rejects
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.now = snapshot.Now
	g.seq = snapshot.Seq
	g.domains = domains
	g.exits = exits
	g.processes = processes
	g.requests = requests
	g.pending = pending
	g.rejects = snapshot.Rejects
	return nil
}

// liveProcessCountLocked counts processes that still own a live identity.
func (g *SignalDomainGate) liveProcessCountLocked() int {
	count := 0
	for _, process := range g.processes {
		switch process.State {
		case ProcessBlocked, ProcessDeliverable:
			count++
		}
	}
	return count
}

// rejectLocked records one rejected request and appends its audit entry in
// occurrence order.
func (g *SignalDomainGate) rejectLocked(request *SignalRequest, code string) {
	request.State = SignalRejected
	request.MergedInto = ""
	g.requests[request.ID] = request
	g.rejects = append(g.rejects, RejectReason{
		RequestID: request.ID,
		TargetID:  request.TargetID,
		Code:      code,
		Tick:      request.Tick,
	})
}

// tombstoneTargetLocked tombstones every retained pending item of one target
// and drops its ordering queue. It returns the number of pending items retired.
func (g *SignalDomainGate) tombstoneTargetLocked(targetID string) int {
	queue, ok := g.pending[targetID]
	if !ok {
		return 0
	}
	count := 0
	for _, requestID := range queue.order {
		request, ok := g.requests[requestID]
		if !ok || request.State != SignalPending {
			continue
		}
		request.State = SignalTombstoned
		count++
	}
	delete(g.pending, targetID)
	return count
}
