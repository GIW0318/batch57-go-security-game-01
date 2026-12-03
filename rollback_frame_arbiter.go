package task

import (
	"errors"
)

var errNotImplemented = errors.New("not implemented")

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

// RollbackFrameArbiter owns predicted frames, authoritative confirms and the
// replay queue that keeps the local timeline aligned with the authority.
type RollbackFrameArbiter struct {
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
	return a.cfg
}

// Predict records one locally predicted frame with its submitted input.
func (a *RollbackFrameArbiter) Predict(frame int, input string) (FrameRecord, error) {
	return FrameRecord{}, errNotImplemented
}

// Confirm folds one authoritative frame checksum into the local timeline.
func (a *RollbackFrameArbiter) Confirm(frame int, checksum string) (ConfirmResult, error) {
	return ConfirmResult{}, errNotImplemented
}

// RollbackTo trims the log to target and queues later frames for replay.
func (a *RollbackFrameArbiter) RollbackTo(target int) (RollbackResult, error) {
	return RollbackResult{}, errNotImplemented
}

// Resimulate replays one queued frame with its originally submitted input.
func (a *RollbackFrameArbiter) Resimulate(frame int, input string) (FrameRecord, error) {
	return FrameRecord{}, errNotImplemented
}

// DepthBudget reports the current replay depth and the configured budget.
func (a *RollbackFrameArbiter) DepthBudget() (int, int) {
	return 0, 0
}

// ReplayCount returns how many frames were resimulated since creation.
func (a *RollbackFrameArbiter) ReplayCount() int {
	return 0
}

// PendingFrames lists the frames still waiting for resimulation in order.
func (a *RollbackFrameArbiter) PendingFrames() []int {
	return nil
}

// FrameOf returns one frame record.
func (a *RollbackFrameArbiter) FrameOf(frame int) (FrameRecord, bool) {
	return FrameRecord{}, false
}

// Stall reports the current stall, if any.
func (a *RollbackFrameArbiter) Stall() (StallInfo, bool) {
	return StallInfo{}, false
}

// LastConfirmed returns the highest authoritative frame number.
func (a *RollbackFrameArbiter) LastConfirmed() int {
	return 0
}

// LastPredicted returns the highest predicted frame number.
func (a *RollbackFrameArbiter) LastPredicted() int {
	return 0
}

// Snapshot exports config, frames, replay queue and stall state.
func (a *RollbackFrameArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (a *RollbackFrameArbiter) Restore(data []byte) error {
	return errNotImplemented
}
