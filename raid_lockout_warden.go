package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidProgress  = errors.New("invalid progress id")
	ErrProgressExists   = errors.New("progress already exists")
	ErrProgressLimit    = errors.New("progress limit reached")
	ErrProgressNotFound = errors.New("progress not found")
	ErrInvalidMember    = errors.New("invalid member id")
	ErrMemberLimit      = errors.New("member limit reached")
	ErrMemberNotFound   = errors.New("member not active in progress")
	ErrProgressConflict = errors.New("member bound to another progress")
	ErrInvalidBoss      = errors.New("invalid boss id")
	ErrBossLimit        = errors.New("boss limit reached")
	ErrBadSnapshot      = errors.New("malformed lockout snapshot")
)

// Progress states.
const (
	ProgressFresh      = "fresh"
	ProgressProgressed = "progressed"
	ProgressLocked     = "locked"
)

// JoinCheck reasons.
const (
	JoinAllowed          = "ok"
	JoinProgressNotFound = "progress_not_found"
	JoinProgressConflict = "progress_conflict"
	JoinMemberLimit      = "member_limit"
	JoinInvalidMember    = "invalid_member"
)

// LockoutConfig carries the hard limits of the module.
type LockoutConfig struct {
	MaxProgresses         int
	MaxMembersPerProgress int
	MaxBossesPerCycle     int
}

// ProgressRecord is one raid progress in one cycle.
type ProgressRecord struct {
	ProgressID string   `json:"progress_id"`
	CycleNo    int      `json:"cycle_no"`
	State      string   `json:"state"`
	Bosses     []string `json:"bosses"`
	MemberIDs  []string `json:"member_ids"`
}

// JoinResult explains whether a member may join one progress.
type JoinResult struct {
	ProgressID string
	CycleNo    int
	Allowed    bool
	Reason     string
}

const snapshotFormatVersion = 1

// cycleState is one cycle inside a progress. A sealed cycle is treated as
// read-only: every write targets the cycle referenced by progressState.currentNo.
type cycleState struct {
	number  int
	state   string
	bosses  map[string]struct{}
	members map[string]struct{}
}

// progressState owns the ordered cycle chain of one progress.
type progressState struct {
	id        string
	currentNo int
	cycles    map[int]*cycleState
}

// RaidLockoutWarden owns raid progresses, their cycles and member bindings.
type RaidLockoutWarden struct {
	mu         sync.Mutex
	cfg        LockoutConfig
	progresses map[string]*progressState
	// bindings maps a trimmed member id to its single progress id. The entry
	// survives LeaveMember, so a departed member keeps its historical lockout
	// binding and can never be moved into another progress.
	bindings map[string]string
}

// NewRaidLockoutWarden builds an empty module with the given limits.
func NewRaidLockoutWarden(cfg LockoutConfig) *RaidLockoutWarden {
	return &RaidLockoutWarden{
		cfg:        cfg,
		progresses: make(map[string]*progressState),
		bindings:   make(map[string]string),
	}
}

// Config returns the limits the module was built with.
func (w *RaidLockoutWarden) Config() LockoutConfig {
	return w.cfg
}

func normalizeID(id string) string {
	return strings.TrimSpace(id)
}

// sortedIDs returns the ids of a set de-duplicated and ordered ascending.
func sortedIDs(set map[string]struct{}) []string {
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func newCycle(number int, state string) *cycleState {
	return &cycleState{
		number:  number,
		state:   state,
		bosses:  make(map[string]struct{}),
		members: make(map[string]struct{}),
	}
}

func (c *cycleState) record(progressID string) ProgressRecord {
	return ProgressRecord{
		ProgressID: progressID,
		CycleNo:    c.number,
		State:      c.state,
		Bosses:     sortedIDs(c.bosses),
		MemberIDs:  sortedIDs(c.members),
	}
}

func (p *progressState) currentCycle() *cycleState {
	return p.cycles[p.currentNo]
}

func limitEnabled(limit int) bool {
	return limit > 0
}

// CreateProgress registers one progress in cycle 1.
func (w *RaidLockoutWarden) CreateProgress(progressID string) (ProgressRecord, error) {
	id := normalizeID(progressID)
	if id == "" {
		return ProgressRecord{}, ErrInvalidProgress
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if _, exists := w.progresses[id]; exists {
		return ProgressRecord{}, ErrProgressExists
	}
	if limitEnabled(w.cfg.MaxProgresses) && len(w.progresses) >= w.cfg.MaxProgresses {
		return ProgressRecord{}, ErrProgressLimit
	}

	cycle := newCycle(1, ProgressFresh)
	progress := &progressState{
		id:        id,
		currentNo: 1,
		cycles:    map[int]*cycleState{1: cycle},
	}
	w.progresses[id] = progress
	return cycle.record(id), nil
}

// BindMember binds one member to a progress.
func (w *RaidLockoutWarden) BindMember(progressID, memberID string) (ProgressRecord, error) {
	pid := normalizeID(progressID)
	mid := normalizeID(memberID)
	if mid == "" {
		return ProgressRecord{}, ErrInvalidMember
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	progress, ok := w.progresses[pid]
	if !ok {
		return ProgressRecord{}, ErrProgressNotFound
	}
	current := progress.currentCycle()

	if boundPID, bound := w.bindings[mid]; bound && boundPID != pid {
		return ProgressRecord{}, ErrProgressConflict
	}

	// Already active in this progress: repeated binding is idempotent.
	if _, active := current.members[mid]; active {
		return current.record(pid), nil
	}

	// A brand-new member consumes a roster slot. A returning member has a
	// persisted binding to this same progress and restores it without
	// creating a second binding or a duplicate roster entry.
	if limitEnabled(w.cfg.MaxMembersPerProgress) && len(current.members) >= w.cfg.MaxMembersPerProgress {
		return ProgressRecord{}, ErrMemberLimit
	}

	current.members[mid] = struct{}{}
	w.bindings[mid] = pid
	return current.record(pid), nil
}

// LeaveMember removes one member from the active roster but keeps its binding.
func (w *RaidLockoutWarden) LeaveMember(progressID, memberID string) (ProgressRecord, error) {
	pid := normalizeID(progressID)
	mid := normalizeID(memberID)
	if mid == "" {
		return ProgressRecord{}, ErrInvalidMember
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	progress, ok := w.progresses[pid]
	if !ok {
		return ProgressRecord{}, ErrProgressNotFound
	}
	current := progress.currentCycle()

	if _, active := current.members[mid]; !active {
		return ProgressRecord{}, ErrMemberNotFound
	}

	delete(current.members, mid)
	// w.bindings[mid] is intentionally retained as the historical lockout marker.
	return current.record(pid), nil
}

// RecordKill records one boss kill in the current cycle.
func (w *RaidLockoutWarden) RecordKill(progressID, bossID string) (ProgressRecord, error) {
	pid := normalizeID(progressID)
	boss := normalizeID(bossID)
	if boss == "" {
		return ProgressRecord{}, ErrInvalidBoss
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	progress, ok := w.progresses[pid]
	if !ok {
		return ProgressRecord{}, ErrProgressNotFound
	}
	current := progress.currentCycle()

	// The same boss killed again counts exactly once.
	if _, killed := current.bosses[boss]; killed {
		return current.record(pid), nil
	}
	if limitEnabled(w.cfg.MaxBossesPerCycle) && len(current.bosses) >= w.cfg.MaxBossesPerCycle {
		return ProgressRecord{}, ErrBossLimit
	}

	current.bosses[boss] = struct{}{}
	current.state = ProgressProgressed
	return current.record(pid), nil
}

// JoinCheck decides whether one member may join a progress without mutating it.
func (w *RaidLockoutWarden) JoinCheck(progressID, memberID string) JoinResult {
	pid := normalizeID(progressID)
	mid := normalizeID(memberID)
	result := JoinResult{ProgressID: pid}

	if mid == "" {
		result.Reason = JoinInvalidMember
		return result
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	progress, ok := w.progresses[pid]
	if !ok {
		result.Reason = JoinProgressNotFound
		return result
	}
	current := progress.currentCycle()
	result.CycleNo = current.number

	if boundPID, bound := w.bindings[mid]; bound && boundPID != pid {
		result.Reason = JoinProgressConflict
		return result
	}

	if _, active := current.members[mid]; !active &&
		limitEnabled(w.cfg.MaxMembersPerProgress) &&
		len(current.members) >= w.cfg.MaxMembersPerProgress {
		result.Reason = JoinMemberLimit
		return result
	}

	result.Allowed = true
	result.Reason = JoinAllowed
	return result
}

// CycleRoll seals the current cycle and starts the next one.
func (w *RaidLockoutWarden) CycleRoll(progressID string) (ProgressRecord, error) {
	pid := normalizeID(progressID)

	w.mu.Lock()
	defer w.mu.Unlock()

	progress, ok := w.progresses[pid]
	if !ok {
		return ProgressRecord{}, ErrProgressNotFound
	}

	previous := progress.currentCycle()
	previous.state = ProgressLocked

	next := newCycle(previous.number+1, ProgressFresh)
	for member := range previous.members {
		next.members[member] = struct{}{}
	}

	progress.cycles[next.number] = next
	progress.currentNo = next.number
	return next.record(pid), nil
}

// CurrentProgress returns the current cycle of one progress.
func (w *RaidLockoutWarden) CurrentProgress(progressID string) (ProgressRecord, bool) {
	pid := normalizeID(progressID)

	w.mu.Lock()
	defer w.mu.Unlock()

	progress, ok := w.progresses[pid]
	if !ok {
		return ProgressRecord{}, false
	}
	return progress.currentCycle().record(pid), true
}

// ProgressView returns one cycle of one progress, current or archived.
func (w *RaidLockoutWarden) ProgressView(progressID string, cycleNo int) (ProgressRecord, bool) {
	pid := normalizeID(progressID)

	w.mu.Lock()
	defer w.mu.Unlock()

	progress, ok := w.progresses[pid]
	if !ok {
		return ProgressRecord{}, false
	}
	cycle, ok := progress.cycles[cycleNo]
	if !ok {
		return ProgressRecord{}, false
	}
	return cycle.record(pid), true
}

// Members lists the active members of one progress ordered by id.
func (w *RaidLockoutWarden) Members(progressID string) []string {
	pid := normalizeID(progressID)

	w.mu.Lock()
	defer w.mu.Unlock()

	progress, ok := w.progresses[pid]
	if !ok {
		return nil
	}
	return sortedIDs(progress.currentCycle().members)
}

// cycleSnapshot is the serializable form of one cycle.
type cycleSnapshot struct {
	CycleNo int      `json:"cycle_no"`
	State   string   `json:"state"`
	Bosses  []string `json:"bosses"`
	Members []string `json:"members"`
}

// progressSnapshot is the serializable form of one progress and its history.
type progressSnapshot struct {
	ProgressID string          `json:"progress_id"`
	CurrentNo  int             `json:"current_no"`
	Cycles     []cycleSnapshot `json:"cycles"`
}

// snapshotFile is the full warden payload.
type snapshotFile struct {
	Version    int                `json:"version"`
	Progresses []progressSnapshot `json:"progresses"`
	Bindings   map[string]string  `json:"bindings"`
}

// Snapshot exports progresses, cycle histories and member bindings.
func (w *RaidLockoutWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	snap := snapshotFile{
		Version:    snapshotFormatVersion,
		Progresses: make([]progressSnapshot, 0, len(w.progresses)),
		Bindings:   make(map[string]string, len(w.bindings)),
	}
	for member, pid := range w.bindings {
		snap.Bindings[member] = pid
	}

	progressIDs := make([]string, 0, len(w.progresses))
	for id := range w.progresses {
		progressIDs = append(progressIDs, id)
	}
	sort.Strings(progressIDs)

	for _, pid := range progressIDs {
		progress := w.progresses[pid]
		entry := progressSnapshot{
			ProgressID: progress.id,
			CurrentNo:  progress.currentNo,
			Cycles:     make([]cycleSnapshot, 0, len(progress.cycles)),
		}

		cycleNumbers := make([]int, 0, len(progress.cycles))
		for number := range progress.cycles {
			cycleNumbers = append(cycleNumbers, number)
		}
		sort.Ints(cycleNumbers)

		for _, number := range cycleNumbers {
			cycle := progress.cycles[number]
			entry.Cycles = append(entry.Cycles, cycleSnapshot{
				CycleNo: cycle.number,
				State:   cycle.state,
				Bosses:  sortedIDs(cycle.bosses),
				Members: sortedIDs(cycle.members),
			})
		}
		snap.Progresses = append(snap.Progresses, entry)
	}

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically. A malformed payload returns
// ErrBadSnapshot and leaves the existing warden state untouched.
func (w *RaidLockoutWarden) Restore(data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	var snap snapshotFile
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotFormatVersion {
		return ErrBadSnapshot
	}

	nextProgresses := make(map[string]*progressState, len(snap.Progresses))
	for _, entry := range snap.Progresses {
		pid := normalizeID(entry.ProgressID)
		if pid == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := nextProgresses[pid]; duplicate {
			return ErrBadSnapshot
		}
		if len(entry.Cycles) == 0 {
			return ErrBadSnapshot
		}

		progress := &progressState{
			id:        pid,
			cycles:    make(map[int]*cycleState, len(entry.Cycles)),
			currentNo: entry.CurrentNo,
		}
		seenCycles := make(map[int]struct{}, len(entry.Cycles))

		for _, cycleEntry := range entry.Cycles {
			if cycleEntry.CycleNo <= 0 {
				return ErrBadSnapshot
			}
			if _, duplicate := seenCycles[cycleEntry.CycleNo]; duplicate {
				return ErrBadSnapshot
			}
			seenCycles[cycleEntry.CycleNo] = struct{}{}

			switch cycleEntry.State {
			case ProgressFresh, ProgressProgressed, ProgressLocked:
			default:
				return ErrBadSnapshot
			}

			cycle := newCycle(cycleEntry.CycleNo, cycleEntry.State)
			for _, bossID := range cycleEntry.Bosses {
				boss := normalizeID(bossID)
				if boss == "" {
					return ErrBadSnapshot
				}
				cycle.bosses[boss] = struct{}{}
			}
			for _, memberID := range cycleEntry.Members {
				member := normalizeID(memberID)
				if member == "" {
					return ErrBadSnapshot
				}
				cycle.members[member] = struct{}{}
			}
			progress.cycles[cycleEntry.CycleNo] = cycle
		}

		if _, ok := progress.cycles[entry.CurrentNo]; !ok {
			return ErrBadSnapshot
		}
		nextProgresses[pid] = progress
	}

	nextBindings := make(map[string]string, len(snap.Bindings))
	for memberID, progressID := range snap.Bindings {
		member := normalizeID(memberID)
		pid := normalizeID(progressID)
		if member == "" || pid == "" {
			return ErrBadSnapshot
		}
		if _, ok := nextProgresses[pid]; !ok {
			return ErrBadSnapshot
		}
		nextBindings[member] = pid
	}

	// The payload is fully validated and rebuilt; swap the state atomically.
	w.progresses = nextProgresses
	w.bindings = nextBindings
	return nil
}
