package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidView   = errors.New("invalid view")
	ErrViewExists    = errors.New("view already exists")
	ErrViewNotFound  = errors.New("view not found")
	ErrInvalidTarget = errors.New("invalid target")
	ErrInvalidLimits = errors.New("invalid limits")
	ErrInvalidRate   = errors.New("invalid step")
	ErrLocked        = errors.New("exposure locked")
	ErrBadSnapshot   = errors.New("malformed snapshot")
)

// Frame reason codes reported by Explain.
const (
	ReasonConverging = "converging"
	ReasonDeadband   = "deadband"
	ReasonStable     = "stable"
	ReasonClamped    = "clamped"
	ReasonLocked     = "locked"
	ReasonUnknown    = "unknown"
)

// ExposureConfig carries the value range, step and deadband settings.
type ExposureConfig struct {
	Min          int64
	Max          int64
	Baseline     int64
	Step         int64
	MaxStep      int64
	Deadband     int64
	StableFrames int
}

// ExposureState is one view and its adaptation bookkeeping.
type ExposureState struct {
	ViewID         string
	Value          int64
	Target         int64
	Frame          int64
	Stable         bool
	Locked         bool
	DeadbandFrames int
}

// FrameResult is the settlement of one advanced frame.
type FrameResult struct {
	ViewID         string
	Frame          int64
	Previous       int64
	Value          int64
	Target         int64
	Moved          bool
	Clamped        bool
	DeadbandFrames int
	Stable         bool
}

// FrameReason explains the last settled frame of one view.
type FrameReason struct {
	ViewID string
	Code   string
	Detail string
}

// ExposureAdaptationDriver adapts per view exposure frame by frame.
type ExposureAdaptationDriver struct {
	cfg ExposureConfig
	mu  sync.Mutex
}

// NewExposureAdaptationDriver builds an empty driver with the given settings.
func NewExposureAdaptationDriver(cfg ExposureConfig) *ExposureAdaptationDriver {
	return &ExposureAdaptationDriver{cfg: cfg}
}

// Config returns the settings the driver was built with.
func (d *ExposureAdaptationDriver) Config() ExposureConfig {
	return d.cfg
}

// NewView creates one view at an initial exposure value.
func (d *ExposureAdaptationDriver) NewView(viewID string, initial int64) error {
	return errNotImplemented
}

// SetTarget writes the target exposure of one view.
func (d *ExposureAdaptationDriver) SetTarget(viewID string, target int64) error {
	return errNotImplemented
}

// AdvanceFrame settles one frame of one view.
func (d *ExposureAdaptationDriver) AdvanceFrame(viewID string) (FrameResult, error) {
	return FrameResult{}, errNotImplemented
}

// Value returns the current exposure value of one view.
func (d *ExposureAdaptationDriver) Value(viewID string) (int64, bool) {
	return 0, false
}

// State returns the whole exposure state of one view.
func (d *ExposureAdaptationDriver) State(viewID string) (ExposureState, bool) {
	return ExposureState{}, false
}

// Lock freezes the exposure value of one view.
func (d *ExposureAdaptationDriver) Lock(viewID string) error {
	return errNotImplemented
}

// Unlock resumes exposure adaptation of one view.
func (d *ExposureAdaptationDriver) Unlock(viewID string) error {
	return errNotImplemented
}

// Reset pulls one view back to the baseline value.
func (d *ExposureAdaptationDriver) Reset(viewID string) (int64, error) {
	return 0, errNotImplemented
}

// SwitchCamera resets one view for a camera change.
func (d *ExposureAdaptationDriver) SwitchCamera(viewID string) (int64, error) {
	return 0, errNotImplemented
}

// SetLimits changes the value range of one view.
func (d *ExposureAdaptationDriver) SetLimits(viewID string, min, max int64) error {
	return errNotImplemented
}

// SetRate changes the per frame step of one view.
func (d *ExposureAdaptationDriver) SetRate(viewID string, step int64) error {
	return errNotImplemented
}

// Explain reports the reason of the last settled frame of one view.
func (d *ExposureAdaptationDriver) Explain(viewID string) FrameReason {
	return FrameReason{}
}

// Snapshot exports every view state.
func (d *ExposureAdaptationDriver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (d *ExposureAdaptationDriver) Restore(data []byte) error {
	return errNotImplemented
}
