package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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
	mu  sync.Mutex
	cfg GovernorConfig

	steps     []float64
	stepIndex int

	frame     int64
	frameOpen bool
	sampled   bool
	applied   bool

	overRun      int
	spareRun     int
	cooldownLeft int

	samples         int64
	downshifts      int
	upshifts        int
	floorOverFrames int64
	lastCost        int64
}

// NewDynamicResolutionGovernor builds an empty module with the given limits.
func NewDynamicResolutionGovernor(cfg GovernorConfig) *DynamicResolutionGovernor {
	return &DynamicResolutionGovernor{cfg: cfg, stepIndex: -1}
}

// Config returns the limits the module was built with.
func (g *DynamicResolutionGovernor) Config() GovernorConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// midFrame reports whether the open frame already carries a sample or an
// applied scale, which locks the configuration until the next boundary.
func (g *DynamicResolutionGovernor) midFrame() bool {
	return g.sampled || g.applied
}

// currentScale returns the scale of the active step, or zero without steps.
func (g *DynamicResolutionGovernor) currentScale() float64 {
	if g.stepIndex < 0 || g.stepIndex >= len(g.steps) {
		return 0
	}
	return g.steps[g.stepIndex]
}

// SetSteps replaces the discrete scale steps.
func (g *DynamicResolutionGovernor) SetSteps(scales []float64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.midFrame() {
		return ErrMidFrame
	}
	if len(scales) == 0 {
		return ErrInvalidStep
	}
	if g.cfg.MaxSteps > 0 && len(scales) > g.cfg.MaxSteps {
		return ErrStepLimit
	}
	prev := 0.0
	for _, s := range scales {
		if s <= 0 || s > 1 || s <= prev {
			return ErrInvalidStep
		}
		prev = s
	}
	for _, s := range scales {
		if s < g.cfg.MinScale || s > g.cfg.MaxScale {
			return ErrInvalidLimit
		}
	}
	g.steps = append([]float64(nil), scales...)
	g.stepIndex = len(scales) - 1
	g.overRun = 0
	g.spareRun = 0
	g.cooldownLeft = 0
	return nil
}

// SetLimits narrows or widens the allowed scale range.
func (g *DynamicResolutionGovernor) SetLimits(minScale, maxScale float64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.midFrame() {
		return ErrMidFrame
	}
	if minScale <= 0 || minScale > maxScale || maxScale > 1 {
		return ErrInvalidLimit
	}
	for _, s := range g.steps {
		if s < minScale || s > maxScale {
			return ErrInvalidLimit
		}
	}
	g.cfg.MinScale = minScale
	g.cfg.MaxScale = maxScale
	return nil
}

// SetBudget sets the per-frame cost budget.
func (g *DynamicResolutionGovernor) SetBudget(budget int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.midFrame() {
		return ErrMidFrame
	}
	if budget <= 0 {
		return ErrInvalidBudget
	}
	g.cfg.Budget = budget
	return nil
}

// SetHysteresis sets the consecutive frame thresholds and cooldown length.
func (g *DynamicResolutionGovernor) SetHysteresis(overFrames, spareFrames, cooldownFrames int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.midFrame() {
		return ErrMidFrame
	}
	if overFrames <= 0 || spareFrames <= 0 || cooldownFrames <= 0 {
		return ErrInvalidHysteresis
	}
	g.cfg.OverFrames = overFrames
	g.cfg.SpareFrames = spareFrames
	g.cfg.CooldownFrames = cooldownFrames
	return nil
}

// BeginFrame settles the previous frame and opens the next one.
func (g *DynamicResolutionGovernor) BeginFrame() (int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.frameOpen && !g.sampled {
		return g.frame, ErrFrameNotSampled
	}
	if g.frameOpen {
		switch {
		case g.lastCost > g.cfg.Budget:
			g.overRun++
			g.spareRun = 0
			if len(g.steps) > 0 && g.stepIndex == 0 && g.cfg.OverFrames > 0 && g.overRun >= g.cfg.OverFrames {
				g.floorOverFrames++
			}
		case g.lastCost < g.cfg.Budget:
			g.spareRun++
			g.overRun = 0
		default:
			g.overRun = 0
			g.spareRun = 0
		}
		if g.cooldownLeft > 0 {
			g.cooldownLeft--
		}
	}
	g.frame++
	g.frameOpen = true
	g.sampled = false
	g.applied = false
	return g.frame, nil
}

// RecordCost records the cost of the current frame once.
func (g *DynamicResolutionGovernor) RecordCost(cost int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.frameOpen {
		return ErrNoFrame
	}
	if cost < 0 {
		return ErrInvalidCost
	}
	if g.sampled {
		return ErrAlreadySampled
	}
	g.sampled = true
	g.lastCost = cost
	g.samples++
	return nil
}

// decideLocked computes the proposal for the current frame boundary.
func (g *DynamicResolutionGovernor) decideLocked() StepDecision {
	d := StepDecision{
		Frame:         g.frame,
		CurrentScale:  g.currentScale(),
		ProposedScale: g.currentScale(),
		Direction:     DirectionHold,
		Reason:        ReasonStable,
		OverRun:       g.overRun,
		SpareRun:      g.spareRun,
		CooldownLeft:  g.cooldownLeft,
	}
	switch {
	case g.cfg.OverFrames > 0 && g.overRun >= g.cfg.OverFrames:
		if g.stepIndex > 0 {
			d.Direction = DirectionDown
			d.Reason = ReasonOverRun
			d.ProposedScale = g.steps[g.stepIndex-1]
		} else {
			d.AtFloor = true
			d.Reason = ReasonAtFloor
		}
	case g.cfg.SpareFrames > 0 && g.spareRun >= g.cfg.SpareFrames:
		switch {
		case g.cooldownLeft > 0:
			d.Reason = ReasonCooldown
		case g.stepIndex < len(g.steps)-1:
			d.Direction = DirectionUp
			d.Reason = ReasonSpareRun
			d.ProposedScale = g.steps[g.stepIndex+1]
		}
	}
	return d
}

// Decide computes the scale proposal for the current frame.
func (g *DynamicResolutionGovernor) Decide() (StepDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.frameOpen {
		return StepDecision{}, ErrNoFrame
	}
	if len(g.steps) == 0 {
		return StepDecision{}, ErrInvalidStep
	}
	return g.decideLocked(), nil
}

// Apply applies at most one step at the current frame boundary.
func (g *DynamicResolutionGovernor) Apply() (ResolutionSetting, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.frameOpen {
		return ResolutionSetting{}, ErrNoFrame
	}
	if g.midFrame() {
		return ResolutionSetting{}, ErrMidFrame
	}
	if len(g.steps) == 0 {
		return ResolutionSetting{}, ErrInvalidStep
	}
	d := g.decideLocked()
	switch d.Direction {
	case DirectionDown:
		g.stepIndex--
		g.cooldownLeft = g.cfg.CooldownFrames
		g.downshifts++
		g.overRun = 0
		g.spareRun = 0
	case DirectionUp:
		g.stepIndex++
		g.upshifts++
		g.overRun = 0
		g.spareRun = 0
	}
	g.applied = true
	return ResolutionSetting{
		Frame:     g.frame,
		Scale:     g.currentScale(),
		StepIndex: g.stepIndex,
		Applied:   true,
	}, nil
}

// Current returns the scale of the current frame.
func (g *DynamicResolutionGovernor) Current() ResolutionSetting {
	g.mu.Lock()
	defer g.mu.Unlock()
	return ResolutionSetting{
		Frame:     g.frame,
		Scale:     g.currentScale(),
		StepIndex: g.stepIndex,
		Applied:   g.applied,
	}
}

// Stats returns the accumulated counters.
func (g *DynamicResolutionGovernor) Stats() GovernorStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return GovernorStats{
		Frames:          g.frame,
		Samples:         g.samples,
		Downshifts:      g.downshifts,
		Upshifts:        g.upshifts,
		FloorOverFrames: g.floorOverFrames,
		LastCost:        g.lastCost,
		Budget:          g.cfg.Budget,
		CurrentScale:    g.currentScale(),
	}
}

// governorSnapshot is the serialized form of the whole governor state.
type governorSnapshot struct {
	Config          GovernorConfig
	Steps           []float64
	StepIndex       int
	Frame           int64
	FrameOpen       bool
	Sampled         bool
	Applied         bool
	OverRun         int
	SpareRun        int
	CooldownLeft    int
	Samples         int64
	Downshifts      int
	Upshifts        int
	FloorOverFrames int64
	LastCost        int64
}

// Snapshot exports steps, limits, hysteresis state and counters.
func (g *DynamicResolutionGovernor) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap := governorSnapshot{
		Config:          g.cfg,
		Steps:           append([]float64(nil), g.steps...),
		StepIndex:       g.stepIndex,
		Frame:           g.frame,
		FrameOpen:       g.frameOpen,
		Sampled:         g.sampled,
		Applied:         g.applied,
		OverRun:         g.overRun,
		SpareRun:        g.spareRun,
		CooldownLeft:    g.cooldownLeft,
		Samples:         g.samples,
		Downshifts:      g.downshifts,
		Upshifts:        g.upshifts,
		FloorOverFrames: g.floorOverFrames,
		LastCost:        g.lastCost,
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot as a whole.
func (g *DynamicResolutionGovernor) Restore(data []byte) error {
	var snap governorSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.StepIndex < -1 || snap.StepIndex >= len(snap.Steps) {
		return ErrBadSnapshot
	}
	if len(snap.Steps) == 0 && snap.StepIndex != -1 {
		return ErrBadSnapshot
	}
	prev := 0.0
	for _, s := range snap.Steps {
		if s <= 0 || s > 1 || s <= prev {
			return ErrBadSnapshot
		}
		prev = s
	}
	if snap.Frame < 0 || snap.OverRun < 0 || snap.SpareRun < 0 || snap.CooldownLeft < 0 ||
		snap.Samples < 0 || snap.Downshifts < 0 || snap.Upshifts < 0 || snap.FloorOverFrames < 0 {
		return ErrBadSnapshot
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.steps = append([]float64(nil), snap.Steps...)
	g.stepIndex = snap.StepIndex
	g.frame = snap.Frame
	g.frameOpen = snap.FrameOpen
	g.sampled = snap.Sampled
	g.applied = snap.Applied
	g.overRun = snap.OverRun
	g.spareRun = snap.SpareRun
	g.cooldownLeft = snap.CooldownLeft
	g.samples = snap.Samples
	g.downshifts = snap.Downshifts
	g.upshifts = snap.Upshifts
	g.floorOverFrames = snap.FloorOverFrames
	g.lastCost = snap.LastCost
	return nil
}
