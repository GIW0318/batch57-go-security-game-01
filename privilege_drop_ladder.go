package task

import (
	"encoding/json"
	"errors"
	"sync"
)

var (
	ErrInvalidStep  = errors.New("invalid privilege drop step")
	ErrStepExists   = errors.New("privilege drop step already registered")
	ErrStepOrder    = errors.New("privilege drop step out of order")
	ErrStepNotFound = errors.New("privilege drop step not found")
	ErrStepState    = errors.New("privilege drop step state conflict")
	ErrDropState    = errors.New("privilege drop state conflict")
	ErrBadSnapshot  = errors.New("malformed privilege drop snapshot")
)

// Drop sequence states.
const (
	DropNotStarted = "not_started"
	DropInProgress = "in_progress"
	DropCompleted  = "completed"
	DropAborted    = "aborted"
)

// Step states.
const (
	StepPending      = "pending"
	StepExecuted     = "executed"
	StepFailed       = "failed"
	StepIrreversible = "irreversible"
)

// Privilege levels.
const (
	LevelPrivileged   = "privileged"
	LevelPartial      = "partial"
	LevelUnprivileged = "unprivileged"
)

// Canonical drop step identifiers, in the fixed required order.
const (
	StepSupplementaryGroups = "supplementary_groups"
	StepPrimaryGroup        = "primary_group"
	StepUserID              = "user_id"
	StepCapabilities        = "capabilities"
	StepNoNewPrivileges     = "no_new_privs"
)

var canonicalStepOrder = []string{
	StepSupplementaryGroups,
	StepPrimaryGroup,
	StepUserID,
	StepCapabilities,
	StepNoNewPrivileges,
}

func canonicalPosition(stepID string) (int, bool) {
	for i, id := range canonicalStepOrder {
		if id == stepID {
			return i, true
		}
	}
	return -1, false
}

func validStepState(state string) bool {
	switch state {
	case StepPending, StepExecuted, StepFailed, StepIrreversible:
		return true
	}
	return false
}

func validDropStatus(status string) bool {
	switch status {
	case DropNotStarted, DropInProgress, DropCompleted, DropAborted:
		return true
	}
	return false
}

// DropStep is one step of the privilege drop sequence.
type DropStep struct {
	ID         string
	Position   int
	State      string
	ExecuteSeq int
	ConfirmSeq int
	FailSeq    int
	Reason     string
}

// DropState is the observable state of the whole drop sequence.
type DropState struct {
	Status       string
	Level        string
	CurrentStep  string
	Irreversible []string
	AbortReason  string
	AbortCount   int
	Seq          int
}

type stepRecord struct {
	ID         string `json:"id"`
	Position   int    `json:"position"`
	State      string `json:"state"`
	ExecuteSeq int    `json:"execute_seq"`
	ConfirmSeq int    `json:"confirm_seq"`
	FailSeq    int    `json:"fail_seq"`
	Reason     string `json:"reason"`
}

func toDropStep(rec *stepRecord) DropStep {
	return DropStep{
		ID:         rec.ID,
		Position:   rec.Position,
		State:      rec.State,
		ExecuteSeq: rec.ExecuteSeq,
		ConfirmSeq: rec.ConfirmSeq,
		FailSeq:    rec.FailSeq,
		Reason:     rec.Reason,
	}
}

// PrivilegeDropLadder owns the ordered drop steps and their irreversible marks.
type PrivilegeDropLadder struct {
	mu          sync.Mutex
	steps       []*stepRecord
	status      string
	abortReason string
	abortCount  int
	seq         int
}

// NewPrivilegeDropLadder builds an empty ladder that expects the fixed step order.
func NewPrivilegeDropLadder() *PrivilegeDropLadder {
	return &PrivilegeDropLadder{status: DropNotStarted}
}

// RegisterStep appends the next canonical step of the drop sequence.
func (l *PrivilegeDropLadder) RegisterStep(stepID string) (DropStep, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	pos, ok := canonicalPosition(stepID)
	if !ok {
		return DropStep{}, ErrInvalidStep
	}
	for _, rec := range l.steps {
		if rec.ID == stepID {
			return DropStep{}, ErrStepExists
		}
	}
	if pos != len(l.steps) {
		return DropStep{}, ErrStepOrder
	}
	rec := &stepRecord{ID: stepID, Position: pos, State: StepPending}
	l.steps = append(l.steps, rec)
	return toDropStep(rec), nil
}

// Steps returns every registered step in position order.
func (l *PrivilegeDropLadder) Steps() []DropStep {
	l.mu.Lock()
	defer l.mu.Unlock()
	steps := make([]DropStep, 0, len(l.steps))
	for _, rec := range l.steps {
		steps = append(steps, toDropStep(rec))
	}
	return steps
}

// StepStateOf returns one registered step.
func (l *PrivilegeDropLadder) StepStateOf(stepID string) (DropStep, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rec := l.findStepLocked(stepID)
	if rec == nil {
		return DropStep{}, false
	}
	return toDropStep(rec), true
}

// RequestDrop starts the drop sequence.
func (l *PrivilegeDropLadder) RequestDrop() (DropState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.status != DropNotStarted || len(l.steps) == 0 {
		return DropState{}, ErrDropState
	}
	l.status = DropInProgress
	return l.stateLocked(), nil
}

// ExecuteStep performs the current blocking step exactly once.
func (l *PrivilegeDropLadder) ExecuteStep(stepID string) (DropStep, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.status != DropInProgress {
		return DropStep{}, ErrDropState
	}
	rec := l.findStepLocked(stepID)
	if rec == nil {
		return DropStep{}, ErrStepNotFound
	}
	if rec.State == StepExecuted {
		return toDropStep(rec), nil
	}
	current := l.currentStepLocked()
	if current == nil || current.ID != stepID {
		return DropStep{}, ErrStepOrder
	}
	l.seq++
	rec.ExecuteSeq = l.seq
	rec.State = StepExecuted
	return toDropStep(rec), nil
}

// ConfirmStep marks one executed step irreversible.
func (l *PrivilegeDropLadder) ConfirmStep(stepID string) (DropStep, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.status != DropInProgress {
		return DropStep{}, ErrDropState
	}
	rec := l.findStepLocked(stepID)
	if rec == nil {
		return DropStep{}, ErrStepNotFound
	}
	switch rec.State {
	case StepIrreversible:
		return toDropStep(rec), nil
	case StepExecuted:
		l.seq++
		rec.ConfirmSeq = l.seq
		rec.State = StepIrreversible
		if l.currentStepLocked() == nil {
			l.status = DropCompleted
		}
		return toDropStep(rec), nil
	default:
		return DropStep{}, ErrStepState
	}
}

// FailStep aborts the sequence at the current blocking step.
func (l *PrivilegeDropLadder) FailStep(stepID string, reason string) (DropState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.status != DropInProgress {
		return DropState{}, ErrDropState
	}
	rec := l.findStepLocked(stepID)
	if rec == nil {
		return DropState{}, ErrStepNotFound
	}
	current := l.currentStepLocked()
	if current == nil || current.ID != stepID {
		return DropState{}, ErrStepOrder
	}
	l.seq++
	rec.FailSeq = l.seq
	rec.Reason = reason
	rec.State = StepFailed
	l.status = DropAborted
	l.abortReason = reason
	l.abortCount++
	return l.stateLocked(), nil
}

// Abort stops the sequence and keeps the current privilege level.
func (l *PrivilegeDropLadder) Abort(reason string) (DropState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.status != DropInProgress {
		return DropState{}, ErrDropState
	}
	l.status = DropAborted
	l.abortReason = reason
	l.abortCount++
	return l.stateLocked(), nil
}

// Resume restarts an aborted sequence from its first unfinished step.
func (l *PrivilegeDropLadder) Resume() (DropState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.status != DropAborted {
		return DropState{}, ErrDropState
	}
	for _, rec := range l.steps {
		if rec.State == StepFailed {
			rec.State = StepPending
		}
	}
	l.status = DropInProgress
	return l.stateLocked(), nil
}

// Level returns the current privilege level.
func (l *PrivilegeDropLadder) Level() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.levelLocked()
}

// IrreversibleSteps lists the steps that can no longer be undone.
func (l *PrivilegeDropLadder) IrreversibleSteps() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.irreversibleLocked()
}

// Status returns the full observable state of the sequence.
func (l *PrivilegeDropLadder) Status() DropState {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stateLocked()
}

type ladderSnapshot struct {
	Status      string       `json:"status"`
	AbortReason string       `json:"abort_reason"`
	AbortCount  int          `json:"abort_count"`
	Seq         int          `json:"seq"`
	Steps       []stepRecord `json:"steps"`
}

// Snapshot exports the sequence and every irreversible mark.
func (l *PrivilegeDropLadder) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	snap := ladderSnapshot{
		Status:      l.status,
		AbortReason: l.abortReason,
		AbortCount:  l.abortCount,
		Seq:         l.seq,
		Steps:       make([]stepRecord, 0, len(l.steps)),
	}
	for _, rec := range l.steps {
		snap.Steps = append(snap.Steps, *rec)
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (l *PrivilegeDropLadder) Restore(data []byte) error {
	var snap ladderSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if !validDropStatus(snap.Status) || snap.Seq < 0 || snap.AbortCount < 0 {
		return ErrBadSnapshot
	}
	if len(snap.Steps) > len(canonicalStepOrder) {
		return ErrBadSnapshot
	}
	for i, rec := range snap.Steps {
		if rec.ID != canonicalStepOrder[i] || rec.Position != i || !validStepState(rec.State) {
			return ErrBadSnapshot
		}
	}
	steps := make([]*stepRecord, len(snap.Steps))
	for i := range snap.Steps {
		rec := snap.Steps[i]
		steps[i] = &rec
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.steps = steps
	l.status = snap.Status
	l.abortReason = snap.AbortReason
	l.abortCount = snap.AbortCount
	l.seq = snap.Seq
	return nil
}

func (l *PrivilegeDropLadder) findStepLocked(stepID string) *stepRecord {
	for _, rec := range l.steps {
		if rec.ID == stepID {
			return rec
		}
	}
	return nil
}

func (l *PrivilegeDropLadder) currentStepLocked() *stepRecord {
	for _, rec := range l.steps {
		if rec.State != StepIrreversible {
			return rec
		}
	}
	return nil
}

func (l *PrivilegeDropLadder) irreversibleLocked() []string {
	var ids []string
	for _, rec := range l.steps {
		if rec.State == StepIrreversible {
			ids = append(ids, rec.ID)
		}
	}
	return ids
}

func (l *PrivilegeDropLadder) levelLocked() string {
	irreversible := 0
	for _, rec := range l.steps {
		if rec.State == StepIrreversible {
			irreversible++
		}
	}
	switch {
	case irreversible == 0:
		return LevelPrivileged
	case irreversible == len(l.steps):
		return LevelUnprivileged
	default:
		return LevelPartial
	}
}

func (l *PrivilegeDropLadder) stateLocked() DropState {
	currentID := ""
	if current := l.currentStepLocked(); current != nil {
		currentID = current.ID
	}
	return DropState{
		Status:       l.status,
		Level:        l.levelLocked(),
		CurrentStep:  currentID,
		Irreversible: l.irreversibleLocked(),
		AbortReason:  l.abortReason,
		AbortCount:   l.abortCount,
		Seq:          l.seq,
	}
}
