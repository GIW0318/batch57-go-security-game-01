package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidStep       = errors.New("invalid scale step")
	ErrStepLimit         = errors.New("scale step limit reached")
	ErrInvalidLimit      = errors.New("invalid scale limits")
	ErrInvalidBudget     = errors.New("invalid frame budget")
	ErrInvalidHysteresis = errors.New("invalid hysteresis configuration")
	ErrNoFrame           = errors.New("no open frame")
	ErrFrameNotSampled   = errors.New("previous frame has no cost sample")
	ErrAlreadySampled    = errors.New("frame already sampled")
	ErrInvalidCost       = errors.New("invalid frame cost")
	ErrMidFrame          = errors.New("frame already sampled or applied")
	ErrBadSnapshot       = errors.New("malformed governor snapshot")
)

// Decision directions.
const (
	DirectionDown = "down"
	DirectionUp   = "up"
	DirectionHold = "hold"
)

// Decision reasons.
const (
	ReasonStable   = "stable"
	ReasonOverRun  = "over_budget_run"
	ReasonSpareRun = "spare_run"
	ReasonCooldown = "cooldown"
	ReasonAtFloor  = "at_floor"
)

// GovernorConfig fixes the limits of the resolution governor.
type GovernorConfig struct {
	Budget         int64
	OverFrames     int
	SpareFrames    int
	CooldownFrames int
	MaxSteps       int
	MinScale       float64
	MaxScale       float64
}

// StepDecision is the proposal computed at the current frame boundary.
type StepDecision struct {
	Frame         int64
	CurrentScale  float64
	ProposedScale float64
	Direction     string
	Reason        string
	OverRun       int
	SpareRun      int
	CooldownLeft  int
	AtFloor       bool
}

// ResolutionSetting is the scale applied to one frame.
type ResolutionSetting struct {
	Frame     int64
	Scale     float64
	StepIndex int
	Applied   bool
}

// GovernorStats summarizes the run so far.
type GovernorStats struct {
	Frames          int64
	Samples         int64
	Downshifts      int
	Upshifts        int
	FloorOverFrames int64
	LastCost        int64
	Budget          int64
	CurrentScale    float64
}

// DynamicResolutionGovernor owns scale steps, frame samples and hysteresis.
type DynamicResolutionGovernor struct {
	cfg GovernorConfig
	mu  sync.Mutex
}

// NewDynamicResolutionGovernor builds an empty module with the given limits.
func NewDynamicResolutionGovernor(cfg GovernorConfig) *DynamicResolutionGovernor {
	return &DynamicResolutionGovernor{cfg: cfg}
}

// Config returns the limits the module was built with.
func (g *DynamicResolutionGovernor) Config() GovernorConfig {
	return GovernorConfig{}
}

// SetSteps replaces the discrete scale steps.
func (g *DynamicResolutionGovernor) SetSteps(scales []float64) error {
	return errNotImplemented
}

// SetLimits narrows or widens the allowed scale range.
func (g *DynamicResolutionGovernor) SetLimits(minScale, maxScale float64) error {
	return errNotImplemented
}

// SetBudget sets the per-frame cost budget.
func (g *DynamicResolutionGovernor) SetBudget(budget int64) error {
	return errNotImplemented
}

// SetHysteresis sets the consecutive frame thresholds and cooldown length.
func (g *DynamicResolutionGovernor) SetHysteresis(overFrames, spareFrames, cooldownFrames int) error {
	return errNotImplemented
}

// BeginFrame settles the previous frame and opens the next one.
func (g *DynamicResolutionGovernor) BeginFrame() (int64, error) {
	return 0, errNotImplemented
}

// RecordCost records the cost of the current frame once.
func (g *DynamicResolutionGovernor) RecordCost(cost int64) error {
	return errNotImplemented
}

// Decide computes the scale proposal for the current frame.
func (g *DynamicResolutionGovernor) Decide() (StepDecision, error) {
	return StepDecision{}, errNotImplemented
}

// Apply applies at most one step at the current frame boundary.
func (g *DynamicResolutionGovernor) Apply() (ResolutionSetting, error) {
	return ResolutionSetting{}, errNotImplemented
}

// Current returns the scale of the current frame.
func (g *DynamicResolutionGovernor) Current() ResolutionSetting {
	return ResolutionSetting{}
}

// Stats returns the accumulated counters.
func (g *DynamicResolutionGovernor) Stats() GovernorStats {
	return GovernorStats{}
}

// Snapshot exports steps, limits, hysteresis state and counters.
func (g *DynamicResolutionGovernor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot as a whole.
func (g *DynamicResolutionGovernor) Restore(data []byte) error {
	return errNotImplemented
}
