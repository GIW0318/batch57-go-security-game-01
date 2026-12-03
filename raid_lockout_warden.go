package task

import (
	"errors"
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

// RaidLockoutWarden owns raid progresses, their cycles and member bindings.
type RaidLockoutWarden struct {
	mu         sync.Mutex
	cfg        LockoutConfig
	progresses map[string]struct{}
	bindings   map[string]string
}

// NewRaidLockoutWarden builds an empty module with the given limits.
func NewRaidLockoutWarden(cfg LockoutConfig) *RaidLockoutWarden {
	return &RaidLockoutWarden{
		cfg:        cfg,
		progresses: make(map[string]struct{}),
		bindings:   make(map[string]string),
	}
}

// Config returns the limits the module was built with.
func (w *RaidLockoutWarden) Config() LockoutConfig {
	return w.cfg
}

// CreateProgress registers one progress in cycle 1.
func (w *RaidLockoutWarden) CreateProgress(progressID string) (ProgressRecord, error) {
	return ProgressRecord{}, errNotImplemented
}

// BindMember binds one member to a progress.
func (w *RaidLockoutWarden) BindMember(progressID, memberID string) (ProgressRecord, error) {
	return ProgressRecord{}, errNotImplemented
}

// LeaveMember removes one member from the active roster but keeps its binding.
func (w *RaidLockoutWarden) LeaveMember(progressID, memberID string) (ProgressRecord, error) {
	return ProgressRecord{}, errNotImplemented
}

// RecordKill records one boss kill in the current cycle.
func (w *RaidLockoutWarden) RecordKill(progressID, bossID string) (ProgressRecord, error) {
	return ProgressRecord{}, errNotImplemented
}

// JoinCheck decides whether one member may join a progress without mutating it.
func (w *RaidLockoutWarden) JoinCheck(progressID, memberID string) JoinResult {
	return JoinResult{}
}

// CycleRoll seals the current cycle and starts the next one.
func (w *RaidLockoutWarden) CycleRoll(progressID string) (ProgressRecord, error) {
	return ProgressRecord{}, errNotImplemented
}

// CurrentProgress returns the current cycle of one progress.
func (w *RaidLockoutWarden) CurrentProgress(progressID string) (ProgressRecord, bool) {
	return ProgressRecord{}, false
}

// ProgressView returns one cycle of one progress, current or archived.
func (w *RaidLockoutWarden) ProgressView(progressID string, cycleNo int) (ProgressRecord, bool) {
	return ProgressRecord{}, false
}

// Members lists the active members of one progress ordered by id.
func (w *RaidLockoutWarden) Members(progressID string) []string {
	return nil
}

// Snapshot exports progresses, cycle histories and member bindings.
func (w *RaidLockoutWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (w *RaidLockoutWarden) Restore(data []byte) error {
	return errNotImplemented
}
