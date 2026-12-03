package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
)

// Configuration and record validation errors.
var (
	ErrBadConfig             = errors.New("invalid arbiter config")
	ErrInvalidInput          = errors.New("invalid input")
	ErrFrameOrder            = errors.New("frame out of order")
	ErrFrameExists           = errors.New("frame already predicted")
	ErrFrameNotFound         = errors.New("frame not found")
	ErrStaleConfirm          = errors.New("confirm not after last confirmed frame")
	ErrPredictLimit          = errors.New("prediction horizon exceeded")
	ErrPendingReplay         = errors.New("pending replay")
	ErrNoPendingReplay       = errors.New("no pending replay")
	ErrStalled               = errors.New("arbiter stalled")
	ErrInputMismatch         = errors.New("replay input mismatch")
	ErrRollbackBeyondConfirm = errors.New("rollback target beyond confirmed frame")
	ErrBadSnapshot           = errors.New("malformed snapshot")
)

// Frame record states.
const (
	FramePredicted        = "predicted"
	FrameRollbackRequired = "rollback_required"
	FrameReplayed         = "replayed"
	FrameConfirmed        = "confirmed"
)

const (
	snapshotVersion = 1
	stallReason     = "pending replay depth exceeds budget"
)

// ArbiterConfig carries the hard limits of one arbiter.
type ArbiterConfig struct {
	DepthBudget int
	MaxPredict  int
}

// FrameRecord is the local state of one frame.
type FrameRecord struct {
	Frame    int
	State    string
	Input    string
	Checksum string
}

// ConfirmResult reports how one authoritative frame was folded in.
type ConfirmResult struct {
	Frame         int
	Accepted      bool
	Diverged      bool
	Depth         int
	WithinBudget  bool
	PendingFrames []int
}

// RollbackResult reports how far one rollback trimmed the frame log.
type RollbackResult struct {
	Base          int
	Trimmed       int
	PendingFrames []int
}

// StallInfo explains why the arbiter stopped advancing.
type StallInfo struct {
	Frame  int
	Depth  int
	Budget int
	Reason string
}

type arbiterSnapshot struct {
	Version       int           `json:"version"`
	Config        ArbiterConfig `json:"config"`
	Frames        []FrameRecord `json:"frames"`
	LastPredicted int           `json:"last_predicted"`
	LastConfirmed int           `json:"last_confirmed"`
	Queue         []int         `json:"queue"`
	ReplayCount   int           `json:"replay_count"`
	Stalled       bool          `json:"stalled"`
	Stall         StallInfo     `json:"stall"`
}

// RollbackFrameArbiter owns predicted frames, authoritative confirms and the
// replay queue that keeps the local timeline aligned with the authority.
type RollbackFrameArbiter struct {
	mu            sync.RWMutex
	cfg           ArbiterConfig
	frames        map[int]*FrameRecord
	lastPredicted int
	lastConfirmed int
	queue         []int
	replayCount   int
	stalled       bool
	stall         StallInfo
}

// NewRollbackFrameArbiter builds an empty arbiter with the given limits.
func NewRollbackFrameArbiter(cfg ArbiterConfig) *RollbackFrameArbiter {
	return &RollbackFrameArbiter{cfg: cfg, frames: make(map[int]*FrameRecord)}
}

// Config returns the limits the arbiter was built with.
func (a *RollbackFrameArbiter) Config() ArbiterConfig {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg
}

// Predict records one locally predicted frame with its submitted input.
func (a *RollbackFrameArbiter) Predict(frame int, input string) (FrameRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validConfig(a.cfg) {
		return FrameRecord{}, ErrBadConfig
	}
	if a.stalled {
		return FrameRecord{}, ErrStalled
	}
	if len(a.queue) > 0 {
		return FrameRecord{}, ErrPendingReplay
	}
	if strings.TrimSpace(input) == "" {
		return FrameRecord{}, ErrInvalidInput
	}
	if frame <= 0 {
		return FrameRecord{}, ErrFrameOrder
	}
	if _, ok := a.frames[frame]; ok {
		return FrameRecord{}, ErrFrameExists
	}
	if frame != a.lastPredicted+1 {
		return FrameRecord{}, ErrFrameOrder
	}
	if frame-a.lastConfirmed > a.cfg.MaxPredict {
		return FrameRecord{}, ErrPredictLimit
	}

	rec := &FrameRecord{
		Frame:    frame,
		State:    FramePredicted,
		Input:    input,
		Checksum: frameChecksum(frame, input),
	}
	a.frames[frame] = rec
	a.lastPredicted = frame
	return *rec, nil
}

// Confirm folds one authoritative frame checksum into the local timeline.
func (a *RollbackFrameArbiter) Confirm(frame int, checksum string) (ConfirmResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validConfig(a.cfg) {
		return ConfirmResult{}, ErrBadConfig
	}
	if strings.TrimSpace(checksum) == "" {
		return ConfirmResult{}, ErrInvalidInput
	}

	rec, ok := a.frames[frame]
	if !ok {
		return ConfirmResult{}, ErrFrameNotFound
	}
	if frame <= a.lastConfirmed {
		return ConfirmResult{}, ErrStaleConfirm
	}

	diverged := rec.Checksum != checksum
	if diverged {
		rec.Checksum = checksum
	}
	rec.State = FrameConfirmed
	a.lastConfirmed = frame

	depth := a.lastPredicted - frame
	pending := make([]int, 0, depth)
	for n := frame + 1; n <= a.lastPredicted; n++ {
		next, exists := a.frames[n]
		if !exists {
			continue
		}
		next.State = FrameRollbackRequired
		pending = append(pending, n)
	}

	withinBudget := depth <= a.cfg.DepthBudget
	if withinBudget {
		a.stalled = false
		a.stall = StallInfo{}
		a.queue = pending
	} else {
		a.stalled = true
		a.stall = StallInfo{
			Frame:  frame,
			Depth:  depth,
			Budget: a.cfg.DepthBudget,
			Reason: stallReason,
		}
		a.queue = nil
		pending = nil
	}

	return ConfirmResult{
		Frame:         frame,
		Accepted:      !diverged,
		Diverged:      diverged,
		Depth:         depth,
		WithinBudget:  withinBudget,
		PendingFrames: copyInts(pending),
	}, nil
}

// RollbackTo trims the log to target and queues later frames for replay.
func (a *RollbackFrameArbiter) RollbackTo(target int) (RollbackResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validConfig(a.cfg) {
		return RollbackResult{}, ErrBadConfig
	}
	if len(a.queue) > 0 {
		return RollbackResult{}, ErrPendingReplay
	}
	if a.stalled {
		return RollbackResult{}, ErrStalled
	}
	if target <= 0 || target > a.lastConfirmed {
		return RollbackResult{}, ErrRollbackBeyondConfirm
	}

	depth := a.lastPredicted - target
	if depth > a.cfg.DepthBudget {
		return RollbackResult{}, ErrStalled
	}

	pending := make([]int, 0, depth)
	for n := target + 1; n <= a.lastPredicted; n++ {
		rec, exists := a.frames[n]
		if !exists {
			continue
		}
		rec.State = FrameRollbackRequired
		pending = append(pending, n)
	}
	a.queue = pending

	return RollbackResult{
		Base:          target,
		Trimmed:       len(pending),
		PendingFrames: copyInts(pending),
	}, nil
}

// Resimulate replays one queued frame with its originally submitted input.
func (a *RollbackFrameArbiter) Resimulate(frame int, input string) (FrameRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validConfig(a.cfg) {
		return FrameRecord{}, ErrBadConfig
	}
	if a.stalled {
		return FrameRecord{}, ErrStalled
	}
	if len(a.queue) == 0 {
		return FrameRecord{}, ErrNoPendingReplay
	}
	if frame != a.queue[0] {
		return FrameRecord{}, ErrFrameOrder
	}

	rec, ok := a.frames[frame]
	if !ok {
		return FrameRecord{}, ErrFrameNotFound
	}
	if input != rec.Input {
		return FrameRecord{}, ErrInputMismatch
	}

	rec.State = FrameReplayed
	a.queue = a.queue[1:]
	a.replayCount++
	return *rec, nil
}

// DepthBudget reports the current replay depth and the configured budget.
func (a *RollbackFrameArbiter) DepthBudget() (int, int) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.stalled {
		return a.stall.Depth, a.cfg.DepthBudget
	}
	return len(a.queue), a.cfg.DepthBudget
}

// ReplayCount returns how many frames were resimulated since creation.
func (a *RollbackFrameArbiter) ReplayCount() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.replayCount
}

// PendingFrames lists the frames still waiting for resimulation in order.
func (a *RollbackFrameArbiter) PendingFrames() []int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return copyInts(a.queue)
}

// FrameOf returns one frame record.
func (a *RollbackFrameArbiter) FrameOf(frame int) (FrameRecord, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	rec, ok := a.frames[frame]
	if !ok {
		return FrameRecord{}, false
	}
	return *rec, true
}

// Stall reports the current stall, if any.
func (a *RollbackFrameArbiter) Stall() (StallInfo, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.stalled {
		return StallInfo{}, false
	}
	return a.stall, true
}

// LastConfirmed returns the highest authoritative frame number.
func (a *RollbackFrameArbiter) LastConfirmed() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.lastConfirmed
}

// LastPredicted returns the highest predicted frame number.
func (a *RollbackFrameArbiter) LastPredicted() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.lastPredicted
}

// Snapshot exports config, frames, replay queue and stall state.
func (a *RollbackFrameArbiter) Snapshot() ([]byte, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	if !validConfig(a.cfg) {
		return nil, ErrBadConfig
	}

	snap := arbiterSnapshot{
		Version:       snapshotVersion,
		Config:        a.cfg,
		LastPredicted: a.lastPredicted,
		LastConfirmed: a.lastConfirmed,
		Queue:         copyInts(a.queue),
		ReplayCount:   a.replayCount,
		Stalled:       a.stalled,
		Stall:         a.stall,
	}
	snap.Frames = make([]FrameRecord, 0, len(a.frames))
	for n := 1; n <= a.lastPredicted; n++ {
		rec, ok := a.frames[n]
		if !ok {
			continue
		}
		snap.Frames = append(snap.Frames, *rec)
	}

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (a *RollbackFrameArbiter) Restore(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return ErrBadSnapshot
	}
	for _, key := range []string{
		"version", "config", "frames", "last_predicted", "last_confirmed",
		"queue", "replay_count", "stalled", "stall",
	} {
		if _, ok := fields[key]; !ok {
			return ErrBadSnapshot
		}
	}

	var snap arbiterSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	frames, err := validateSnapshot(snap)
	if err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snap.Config
	a.frames = frames
	a.lastPredicted = snap.LastPredicted
	a.lastConfirmed = snap.LastConfirmed
	a.queue = copyInts(snap.Queue)
	a.replayCount = snap.ReplayCount
	a.stalled = snap.Stalled
	a.stall = snap.Stall
	return nil
}

func validConfig(cfg ArbiterConfig) bool {
	return cfg.DepthBudget > 0 && cfg.MaxPredict > 0
}

func frameChecksum(frame int, input string) string {
	sum := sha256.Sum256([]byte(strconv.Itoa(frame) + "\x00" + input))
	return hex.EncodeToString(sum[:])
}

func copyInts(in []int) []int {
	out := make([]int, len(in))
	copy(out, in)
	return out
}

func validateSnapshot(snap arbiterSnapshot) (map[int]*FrameRecord, error) {
	if snap.Version != snapshotVersion || !validConfig(snap.Config) {
		return nil, ErrBadSnapshot
	}
	if snap.LastPredicted < 0 || snap.LastConfirmed < 0 || snap.LastConfirmed > snap.LastPredicted {
		return nil, ErrBadSnapshot
	}
	if snap.ReplayCount < 0 {
		return nil, ErrBadSnapshot
	}
	if len(snap.Frames) != snap.LastPredicted {
		return nil, ErrBadSnapshot
	}

	frames := make(map[int]*FrameRecord, len(snap.Frames))
	for _, rec := range snap.Frames {
		if rec.Frame <= 0 || rec.Frame > snap.LastPredicted {
			return nil, ErrBadSnapshot
		}
		if _, exists := frames[rec.Frame]; exists {
			return nil, ErrBadSnapshot
		}
		if !validFrameState(rec.State) || strings.TrimSpace(rec.Input) == "" || rec.Checksum == "" {
			return nil, ErrBadSnapshot
		}
		stored := rec
		frames[rec.Frame] = &stored
	}
	for n := 1; n <= snap.LastPredicted; n++ {
		if _, ok := frames[n]; !ok {
			return nil, ErrBadSnapshot
		}
	}

	if len(snap.Queue) > 0 && snap.Stalled {
		return nil, ErrBadSnapshot
	}
	for i, frame := range snap.Queue {
		if frame <= 0 || frame > snap.LastPredicted {
			return nil, ErrBadSnapshot
		}
		if i > 0 && frame <= snap.Queue[i-1] {
			return nil, ErrBadSnapshot
		}
		rec, ok := frames[frame]
		if !ok || rec.State != FrameRollbackRequired {
			return nil, ErrBadSnapshot
		}
	}

	if snap.Stalled {
		if snap.Stall.Frame <= 0 || snap.Stall.Frame > snap.LastPredicted ||
			snap.Stall.Depth <= snap.Config.DepthBudget ||
			snap.Stall.Budget != snap.Config.DepthBudget ||
			strings.TrimSpace(snap.Stall.Reason) == "" {
			return nil, ErrBadSnapshot
		}
	} else if snap.Stall != (StallInfo{}) {
		return nil, ErrBadSnapshot
	}

	return frames, nil
}

func validFrameState(state string) bool {
	switch state {
	case FramePredicted, FrameRollbackRequired, FrameReplayed, FrameConfirmed:
		return true
	default:
		return false
	}
}
