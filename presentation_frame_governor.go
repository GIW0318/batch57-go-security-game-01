package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidFrame   = errors.New("invalid frame")
	ErrFrameExists    = errors.New("frame already submitted")
	ErrFrameLimit     = errors.New("frame limit reached")
	ErrDecodeOrderDup = errors.New("decode order already used")
	ErrTickRegress    = errors.New("tick moved backwards")
	ErrDropLimit      = errors.New("drop limit outside range")
	ErrBadSnapshot    = errors.New("malformed presentation snapshot")
)

// Frame states.
const (
	FramePending   = "pending"
	FramePresented = "presented"
	FrameSkipped   = "skipped"
)

// FrameConfig carries the hard limits of the governor.
type FrameConfig struct {
	MaxFrames        int
	DefaultDropLimit int
}

// Frame is one frame waiting for its presentation turn.
type Frame struct {
	ID          string
	PresentTick int64
	DecodeOrder int64
	Key         bool
	State       string
	Late        bool
}

// TickResult reports what one tick settled.
type TickResult struct {
	Tick        int64
	PresentedID string
	SkippedIDs  []string
	LateIDs     []string
}

// Decision explains one frame without changing state.
type Decision struct {
	FrameID     string
	State       string
	DueAt       int64
	Late        bool
	PresentedAt int64
}

// Stats reports the presentation counters.
type Stats struct {
	Tick             int64
	Presented        int
	Skipped          int
	ConsecutiveSkips int
	DropLimit        int
	Pending          int
}

// PresentationFrameGovernor owns submitted frames, tick progression and the
// single presentation slot of each tick.
type PresentationFrameGovernor struct {
	cfg FrameConfig
	mu  sync.Mutex
}

// NewPresentationFrameGovernor builds an empty governor with the given limits.
func NewPresentationFrameGovernor(cfg FrameConfig) *PresentationFrameGovernor {
	return &PresentationFrameGovernor{cfg: cfg}
}

// Config returns the limits the governor was built with.
func (g *PresentationFrameGovernor) Config() FrameConfig {
	return g.cfg
}

// Submit queues one frame with its presentation tick and decode order.
func (g *PresentationFrameGovernor) Submit(frameID string, presentTick, decodeOrder int64, key bool) (Frame, error) {
	return Frame{}, errNotImplemented
}

// SetDropLimit changes the consecutive skip limit for later ticks.
func (g *PresentationFrameGovernor) SetDropLimit(limit int) error {
	return errNotImplemented
}

// Tick advances the current tick and settles the due frames.
func (g *PresentationFrameGovernor) Tick(now int64) (TickResult, error) {
	return TickResult{}, errNotImplemented
}

// Present returns the frame presented at the current tick.
func (g *PresentationFrameGovernor) Present() (Frame, bool) {
	return Frame{}, false
}

// Pending returns the frames still waiting for presentation.
func (g *PresentationFrameGovernor) Pending() []Frame {
	return nil
}

// Explain reports the state of one frame without changing anything.
func (g *PresentationFrameGovernor) Explain(frameID string) (Decision, bool) {
	return Decision{}, false
}

// Stats returns the current counters.
func (g *PresentationFrameGovernor) Stats() Stats {
	return Stats{}
}

// FrameStateOf returns one submitted frame.
func (g *PresentationFrameGovernor) FrameStateOf(frameID string) (Frame, bool) {
	return Frame{}, false
}

// Snapshot exports frames, tick, skip streak and drop limit.
func (g *PresentationFrameGovernor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (g *PresentationFrameGovernor) Restore(data []byte) error {
	return errNotImplemented
}
