package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidConfig = errors.New("invalid cadence config")
	ErrFrameOrder    = errors.New("frame number out of order")
	ErrFrameOpen     = errors.New("another frame is open")
	ErrNoFrame       = errors.New("no open frame")
	ErrBudgetRange   = errors.New("budget out of range")
	ErrCatchUpRange  = errors.New("catch-up cap out of range")
	ErrBadSnapshot   = errors.New("malformed cadence snapshot")
)

// CadenceConfig carries the fixed tick length, the presentation cadence and
// the initial catch-up cap.
type CadenceConfig struct {
	TickLength   int
	PresentEvery int
	CatchUpCap   int
}

// FrameResult is the outcome of one cadence step.
type FrameResult struct {
	Frame        uint64
	Ticks        int
	FrameTicks   int
	Tick         uint64
	PresentFrame uint64
	Presented    bool
	Debt         int
	Accumulator  int
	Stale        bool
}

// CadenceStats is a consistent view of the cadence counters.
type CadenceStats struct {
	Frames        uint64
	Ticks         uint64
	PresentFrames uint64
	Debt          int
	Accumulator   int
	CatchUpCap    int
	Frame         uint64
	Open          bool
}

// TickCadenceGovernor converts per-present-frame integer budgets into logical
// ticks and keeps the presentation cadence bounded.
type TickCadenceGovernor struct {
	cfg CadenceConfig
	mu  sync.Mutex
}

// NewTickCadenceGovernor builds an empty governor with the given cadence.
func NewTickCadenceGovernor(cfg CadenceConfig) *TickCadenceGovernor {
	return &TickCadenceGovernor{cfg: cfg}
}

// Config returns the cadence the governor was built with.
func (g *TickCadenceGovernor) Config() CadenceConfig {
	return g.cfg
}

// SetCatchUpCap changes the maximum number of ticks one frame may execute.
func (g *TickCadenceGovernor) SetCatchUpCap(cap int) error {
	return errNotImplemented
}

// BeginFrame opens one presentation frame with its integer budget.
func (g *TickCadenceGovernor) BeginFrame(frame uint64, budget int) (FrameResult, error) {
	return FrameResult{}, errNotImplemented
}

// AddBudget adds extra integer budget to the open frame.
func (g *TickCadenceGovernor) AddBudget(units int) error {
	return errNotImplemented
}

// RunTicks consumes whole ticks from the accumulator under the catch-up cap.
func (g *TickCadenceGovernor) RunTicks() (FrameResult, error) {
	return FrameResult{}, errNotImplemented
}

// Present settles the open frame and advances the presentation cadence.
func (g *TickCadenceGovernor) Present() (FrameResult, error) {
	return FrameResult{}, errNotImplemented
}

// Pending returns the dropped tick debt.
func (g *TickCadenceGovernor) Pending() int {
	return 0
}

// Tick returns the current logical tick number.
func (g *TickCadenceGovernor) Tick() uint64 {
	return 0
}

// PresentFrame returns the current presentation frame number.
func (g *TickCadenceGovernor) PresentFrame() uint64 {
	return 0
}

// Stats returns the current cadence counters.
func (g *TickCadenceGovernor) Stats() CadenceStats {
	return CadenceStats{}
}

// Snapshot exports the cadence state.
func (g *TickCadenceGovernor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (g *TickCadenceGovernor) Restore(data []byte) error {
	return errNotImplemented
}
