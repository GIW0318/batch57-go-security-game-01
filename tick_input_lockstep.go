package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the lockstep engine.
var (
	ErrInvalidInput  = errors.New("invalid player input")
	ErrTickExists    = errors.New("tick slot already opened")
	ErrFrameOrder    = errors.New("frame order violation")
	ErrTickNotFound  = errors.New("tick slot not found")
	ErrTickState     = errors.New("tick slot state conflict")
	ErrTickApplied   = errors.New("tick already applied")
	ErrPlayerLimit   = errors.New("player limit reached for tick")
	ErrTickLimit     = errors.New("tick limit reached")
	ErrDiverged      = errors.New("lockstep diverged and frozen")
	ErrBadCheckpoint = errors.New("malformed checkpoint")
)

// Tick slot status values.
const (
	SlotReceiving = "receiving"
	SlotSealed    = "sealed"
	SlotApplied   = "applied"
)

// Input receipt codes.
const (
	CodeAccepted     = "accepted"
	CodeDuplicate    = "duplicate"
	CodeLateBuffered = "late_buffered"
	CodeLateDropped  = "late_dropped"
)

// LockstepConfig carries the hard limits of the engine.
type LockstepConfig struct {
	MaxPlayers    int
	MaxTicks      int
	MaxLateInputs int
}

// PlayerInput is one player command bound to a frame and submit sequence.
type PlayerInput struct {
	Frame    uint64
	PlayerID string
	Seq      uint64
	Digest   string
}

// InputReceipt reports how one submission was treated.
type InputReceipt struct {
	Frame    uint64
	PlayerID string
	Seq      uint64
	Accepted bool
	Late     bool
	Code     string
}

// TickSlot is the visible state of one tick input slot.
type TickSlot struct {
	Frame           uint64
	Status          string
	AcceptedPlayers []string
	AcceptedCount   int
	LateCount       int
}

// TickResult is the outcome of applying one sealed tick.
type TickResult struct {
	Frame        uint64
	AppliedCount int
	StateDigest  string
	Diverged     bool
}

// Divergence is one late input that disagrees with the applied result.
type Divergence struct {
	Frame          uint64
	PlayerID       string
	AcceptedDigest string
	LateDigest     string
}

// SlotCheckpoint is one slot inside a checkpoint.
type SlotCheckpoint struct {
	Frame  uint64
	Status string
	Inputs []PlayerInput
}

// Checkpoint is the exported state of the engine at one applied frame.
type Checkpoint struct {
	Version      int
	AppliedFrame uint64
	AppliedCount int
	StateDigest  string
	OpenedFrame  uint64
	Slots        []SlotCheckpoint
	Late         []PlayerInput
	Divergences  []Divergence
	Frozen       bool
}

// TickInputLockstep owns per-tick input slots, the late buffer and the
// deterministic applied state digest.
type TickInputLockstep struct {
	cfg LockstepConfig
	mu  sync.Mutex
}

// NewTickInputLockstep builds an empty engine with the given limits.
func NewTickInputLockstep(cfg LockstepConfig) *TickInputLockstep {
	return &TickInputLockstep{cfg: cfg}
}

// Config returns the limits the engine was built with.
func (l *TickInputLockstep) Config() LockstepConfig {
	return l.cfg
}

// OpenTick opens the input slot of the next frame.
func (l *TickInputLockstep) OpenTick(frame uint64) (TickSlot, error) {
	return TickSlot{}, errNotImplemented
}

// SubmitInput offers one player input to its tick slot.
func (l *TickInputLockstep) SubmitInput(input PlayerInput) (InputReceipt, error) {
	return InputReceipt{}, errNotImplemented
}

// SealTick closes the input slot of one frame.
func (l *TickInputLockstep) SealTick(frame uint64) (TickSlot, error) {
	return TickSlot{}, errNotImplemented
}

// ApplySealed applies one sealed tick in frame order.
func (l *TickInputLockstep) ApplySealed(frame uint64) (TickResult, error) {
	return TickResult{}, errNotImplemented
}

// Checkpoint exports the applied state and the pending late buffer.
func (l *TickInputLockstep) Checkpoint() (Checkpoint, error) {
	return Checkpoint{}, errNotImplemented
}

// Restore replaces the whole engine state from a checkpoint.
func (l *TickInputLockstep) Restore(cp Checkpoint) error {
	return errNotImplemented
}

// DivergenceReport lists the late inputs that disagreed with applied slots.
func (l *TickInputLockstep) DivergenceReport() []Divergence {
	return nil
}

// PendingLate lists the late buffer of one frame in deterministic order.
func (l *TickInputLockstep) PendingLate(frame uint64) []PlayerInput {
	return nil
}

// SlotOf returns the visible slot state of one frame.
func (l *TickInputLockstep) SlotOf(frame uint64) (TickSlot, bool) {
	return TickSlot{}, false
}

// Digest returns the digest of the applied state.
func (l *TickInputLockstep) Digest() string {
	return ""
}

// AppliedFrames lists the applied frames in ascending order.
func (l *TickInputLockstep) AppliedFrames() []uint64 {
	return nil
}
