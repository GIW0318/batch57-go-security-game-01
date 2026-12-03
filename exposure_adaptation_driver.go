package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

func absDiff(a, b int64) int64 {
	if a > b {
		return a - b
	}
	return b - a
}

func clampValue(v, min, max int64) int64 {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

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

// viewState is the per view adaptation bookkeeping.
type viewState struct {
	value          int64
	target         int64
	frame          int64
	deadbandFrames int
	stable         bool
	locked         bool
	min            int64
	max            int64
	step           int64
	reason         string
	detail         string
}

// ExposureAdaptationDriver adapts per view exposure frame by frame.
type ExposureAdaptationDriver struct {
	cfg   ExposureConfig
	mu    sync.Mutex
	views map[string]*viewState
}

// NewExposureAdaptationDriver builds an empty driver with the given settings.
func NewExposureAdaptationDriver(cfg ExposureConfig) *ExposureAdaptationDriver {
	return &ExposureAdaptationDriver{cfg: cfg, views: make(map[string]*viewState)}
}

// Config returns the settings the driver was built with.
func (d *ExposureAdaptationDriver) Config() ExposureConfig {
	return d.cfg
}

// NewView creates one view at an initial exposure value.
func (d *ExposureAdaptationDriver) NewView(viewID string, initial int64) error {
	id := strings.TrimSpace(viewID)
	if id == "" {
		return ErrInvalidView
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.views[id]; ok {
		return ErrViewExists
	}
	if initial < d.cfg.Min || initial > d.cfg.Max {
		return ErrInvalidTarget
	}
	d.views[id] = &viewState{
		value:  initial,
		target: initial,
		stable: true,
		min:    d.cfg.Min,
		max:    d.cfg.Max,
		step:   d.cfg.Step,
		reason: ReasonUnknown,
	}
	return nil
}

func (d *ExposureAdaptationDriver) view(id string) (*viewState, error) {
	v, ok := d.views[id]
	if !ok {
		return nil, ErrViewNotFound
	}
	return v, nil
}

// SetTarget writes the target exposure of one view.
func (d *ExposureAdaptationDriver) SetTarget(viewID string, target int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, err := d.view(viewID)
	if err != nil {
		return err
	}
	if v.locked {
		return ErrLocked
	}
	v.target = target
	if absDiff(target, v.value) > d.cfg.Deadband {
		v.stable = false
		v.deadbandFrames = 0
	}
	return nil
}

// AdvanceFrame settles one frame of one view.
func (d *ExposureAdaptationDriver) AdvanceFrame(viewID string) (FrameResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, err := d.view(viewID)
	if err != nil {
		return FrameResult{}, err
	}
	v.frame++
	previous := v.value
	result := FrameResult{
		ViewID:   viewID,
		Frame:    v.frame,
		Previous: previous,
		Target:   v.target,
	}
	switch {
	case v.locked:
		v.reason = ReasonLocked
		v.detail = fmt.Sprintf("frame %d: exposure locked at %d", v.frame, v.value)
	case absDiff(v.target, v.value) <= d.cfg.Deadband:
		v.deadbandFrames++
		if v.deadbandFrames >= d.cfg.StableFrames {
			v.stable = true
		}
		if v.stable {
			v.reason = ReasonStable
			v.detail = fmt.Sprintf("frame %d: stable after %d deadband frames", v.frame, v.deadbandFrames)
		} else {
			v.reason = ReasonDeadband
			v.detail = fmt.Sprintf("frame %d: within deadband (%d/%d)", v.frame, v.deadbandFrames, d.cfg.StableFrames)
		}
	default:
		delta := v.target - v.value
		if delta > v.step {
			delta = v.step
		} else if delta < -v.step {
			delta = -v.step
		}
		next := v.value + delta
		clamped := false
		if next > v.max {
			next = v.max
			clamped = true
		} else if next < v.min {
			next = v.min
			clamped = true
		}
		v.value = next
		v.deadbandFrames = 0
		v.stable = false
		result.Moved = v.value != previous
		result.Clamped = clamped
		if clamped {
			v.reason = ReasonClamped
			v.detail = fmt.Sprintf("frame %d: clamped to [%d, %d] at %d", v.frame, v.min, v.max, v.value)
		} else {
			v.reason = ReasonConverging
			v.detail = fmt.Sprintf("frame %d: converging %d -> %d toward %d", v.frame, previous, v.value, v.target)
		}
	}
	result.Value = v.value
	result.DeadbandFrames = v.deadbandFrames
	result.Stable = v.stable
	return result, nil
}

// Value returns the current exposure value of one view.
func (d *ExposureAdaptationDriver) Value(viewID string) (int64, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, ok := d.views[viewID]
	if !ok {
		return 0, false
	}
	return v.value, true
}

// State returns the whole exposure state of one view.
func (d *ExposureAdaptationDriver) State(viewID string) (ExposureState, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, ok := d.views[viewID]
	if !ok {
		return ExposureState{}, false
	}
	return ExposureState{
		ViewID:         viewID,
		Value:          v.value,
		Target:         v.target,
		Frame:          v.frame,
		Stable:         v.stable,
		Locked:         v.locked,
		DeadbandFrames: v.deadbandFrames,
	}, true
}

// Lock freezes the exposure value of one view.
func (d *ExposureAdaptationDriver) Lock(viewID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, err := d.view(viewID)
	if err != nil {
		return err
	}
	v.locked = true
	return nil
}

// Unlock resumes exposure adaptation of one view.
func (d *ExposureAdaptationDriver) Unlock(viewID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, err := d.view(viewID)
	if err != nil {
		return err
	}
	v.locked = false
	return nil
}

// Reset pulls one view back to the baseline value.
func (d *ExposureAdaptationDriver) Reset(viewID string) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, err := d.view(viewID)
	if err != nil {
		return 0, err
	}
	baseline := clampValue(d.cfg.Baseline, v.min, v.max)
	v.value = baseline
	v.target = baseline
	v.deadbandFrames = 0
	v.stable = true
	return baseline, nil
}

// SwitchCamera resets one view for a camera change.
func (d *ExposureAdaptationDriver) SwitchCamera(viewID string) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, err := d.view(viewID)
	if err != nil {
		return 0, err
	}
	baseline := clampValue(d.cfg.Baseline, v.min, v.max)
	v.value = baseline
	v.deadbandFrames = 0
	v.stable = absDiff(v.target, baseline) <= d.cfg.Deadband
	return baseline, nil
}

// SetLimits changes the value range of one view.
func (d *ExposureAdaptationDriver) SetLimits(viewID string, min, max int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, err := d.view(viewID)
	if err != nil {
		return err
	}
	if min >= max || d.cfg.Baseline < min || d.cfg.Baseline > max {
		return ErrInvalidLimits
	}
	v.min = min
	v.max = max
	v.value = clampValue(v.value, min, max)
	return nil
}

// SetRate changes the per frame step of one view.
func (d *ExposureAdaptationDriver) SetRate(viewID string, step int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, err := d.view(viewID)
	if err != nil {
		return err
	}
	if step <= 0 || step > d.cfg.MaxStep {
		return ErrInvalidRate
	}
	v.step = step
	return nil
}

// Explain reports the reason of the last settled frame of one view.
func (d *ExposureAdaptationDriver) Explain(viewID string) FrameReason {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, ok := d.views[viewID]
	if !ok {
		return FrameReason{ViewID: viewID, Code: ReasonUnknown, Detail: "view not found"}
	}
	return FrameReason{ViewID: viewID, Code: v.reason, Detail: v.detail}
}

type snapshotView struct {
	ViewID         string `json:"view_id"`
	Value          int64  `json:"value"`
	Target         int64  `json:"target"`
	Frame          int64  `json:"frame"`
	DeadbandFrames int    `json:"deadband_frames"`
	Stable         bool   `json:"stable"`
	Locked         bool   `json:"locked"`
	Min            int64  `json:"min"`
	Max            int64  `json:"max"`
	Step           int64  `json:"step"`
	Reason         string `json:"reason"`
	Detail         string `json:"detail"`
}

type snapshot struct {
	Views []snapshotView `json:"views"`
}

// Snapshot exports every view state.
func (d *ExposureAdaptationDriver) Snapshot() ([]byte, error) {
	d.mu.Lock()
	ids := make([]string, 0, len(d.views))
	for id := range d.views {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	snap := snapshot{Views: make([]snapshotView, 0, len(ids))}
	for _, id := range ids {
		v := d.views[id]
		snap.Views = append(snap.Views, snapshotView{
			ViewID:         id,
			Value:          v.value,
			Target:         v.target,
			Frame:          v.frame,
			DeadbandFrames: v.deadbandFrames,
			Stable:         v.stable,
			Locked:         v.locked,
			Min:            v.min,
			Max:            v.max,
			Step:           v.step,
			Reason:         v.reason,
			Detail:         v.detail,
		})
	}
	d.mu.Unlock()
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (d *ExposureAdaptationDriver) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	views := make(map[string]*viewState, len(snap.Views))
	for _, sv := range snap.Views {
		id := strings.TrimSpace(sv.ViewID)
		if id == "" || id != sv.ViewID {
			return ErrBadSnapshot
		}
		if _, dup := views[id]; dup {
			return ErrBadSnapshot
		}
		if sv.Min >= sv.Max || sv.Step <= 0 || sv.Step > d.cfg.MaxStep {
			return ErrBadSnapshot
		}
		if sv.Value < sv.Min || sv.Value > sv.Max {
			return ErrBadSnapshot
		}
		reason := sv.Reason
		switch reason {
		case ReasonConverging, ReasonDeadband, ReasonStable, ReasonClamped, ReasonLocked, ReasonUnknown:
		default:
			return ErrBadSnapshot
		}
		views[id] = &viewState{
			value:          sv.Value,
			target:         sv.Target,
			frame:          sv.Frame,
			deadbandFrames: sv.DeadbandFrames,
			stable:         sv.Stable,
			locked:         sv.Locked,
			min:            sv.Min,
			max:            sv.Max,
			step:           sv.Step,
			reason:         reason,
			detail:         sv.Detail,
		}
	}
	d.mu.Lock()
	d.views = views
	d.mu.Unlock()
	return nil
}
