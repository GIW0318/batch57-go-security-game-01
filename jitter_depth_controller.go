package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidFrame   = errors.New("invalid jitter frame")
	ErrDuplicateFrame = errors.New("duplicate frame sequence")
	ErrStaleFrame     = errors.New("frame sequence already passed")
	ErrWindowFull     = errors.New("reorder window full")
	ErrBoundsRange    = errors.New("jitter depth bounds out of range")
	ErrTickOrder      = errors.New("tick order violation")
	ErrBadSnapshot    = errors.New("malformed jitter snapshot")
)

// JitterConfig carries the limits and thresholds of the reorder window.
type JitterConfig struct {
	MinDepth       int
	MaxDepth       int
	InitialDepth   int
	RaiseStreak    int
	LowerStreak    int
	MinAdjustTicks int64
	IntervalTicks  int64
	MaxWindow      int
}

// JitterFrame is one frame entry of the reorder window.
type JitterFrame struct {
	Seq          uint64
	Payload      string
	ArrivalTick  int64
	ExpectedTick int64
	Late         bool
}

// TickResult reports what one logical tick produced.
type TickResult struct {
	Tick     int64
	Target   int
	Current  int
	Emitted  *JitterFrame
	Underrun bool
	Adjusted bool
}

// DepthAdjustment records one target depth change.
type DepthAdjustment struct {
	Tick   int64
	From   int
	To     int
	Reason string
}

// JitterStats aggregates the counters of the controller.
type JitterStats struct {
	Received  int
	Emitted   int
	Dropped   int
	Late      int
	Underruns int
	Current   int
	Target    int
}

// JitterDepthController owns the reorder window and the adaptive target depth.
type JitterDepthController struct {
	mu                sync.Mutex
	cfg               JitterConfig
	target            int
	currentTick       int64
	hasTick           bool
	lastTickResult    TickResult
	window            map[uint64]*JitterFrame
	lastOutput        JitterFrame
	hasOutput         bool
	lastOutputSeq     uint64
	lateStreak        int
	onTimeStreak      int
	lastAdjustTick    int64
	hasAdjust         bool
	adjustedSinceTick bool
	received          int
	emitted           int
	dropped           int
	lateCount         int
	underruns         int
	adjustments       []DepthAdjustment
}

func normalizeConfig(cfg JitterConfig) JitterConfig {
	if cfg.MinDepth < 1 {
		cfg.MinDepth = 1
	}
	if cfg.MaxDepth < cfg.MinDepth {
		cfg.MaxDepth = cfg.MinDepth
	}
	if cfg.RaiseStreak < 1 {
		cfg.RaiseStreak = 1
	}
	if cfg.LowerStreak < 1 {
		cfg.LowerStreak = 1
	}
	if cfg.MinAdjustTicks < 0 {
		cfg.MinAdjustTicks = 0
	}
	if cfg.IntervalTicks < 1 {
		cfg.IntervalTicks = 1
	}
	if cfg.MaxWindow < 1 {
		cfg.MaxWindow = 1
	}
	return cfg
}

func clampDepth(depth int, cfg JitterConfig) int {
	if depth < cfg.MinDepth {
		return cfg.MinDepth
	}
	if depth > cfg.MaxDepth {
		return cfg.MaxDepth
	}
	return depth
}

// NewJitterDepthController builds an empty controller with the given limits.
func NewJitterDepthController(cfg JitterConfig) *JitterDepthController {
	cfg = normalizeConfig(cfg)
	return &JitterDepthController{
		cfg:         cfg,
		target:      clampDepth(cfg.InitialDepth, cfg),
		currentTick: -1,
		window:      make(map[uint64]*JitterFrame),
	}
}

// Config returns the effective limits of the controller.
func (j *JitterDepthController) Config() JitterConfig {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.cfg
}

// Push inserts one frame into the reorder window.
func (j *JitterDepthController) Push(seq uint64, payload string, arrivalTick int64) (JitterFrame, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if strings.TrimSpace(payload) == "" || arrivalTick < 0 {
		return JitterFrame{}, ErrInvalidFrame
	}
	if j.hasOutput && seq <= j.lastOutputSeq {
		j.dropped++
		return JitterFrame{}, ErrStaleFrame
	}
	if _, ok := j.window[seq]; ok {
		j.dropped++
		return JitterFrame{}, ErrDuplicateFrame
	}
	if len(j.window) >= j.cfg.MaxWindow {
		return JitterFrame{}, ErrWindowFull
	}
	frame := &JitterFrame{
		Seq:          seq,
		Payload:      payload,
		ArrivalTick:  arrivalTick,
		ExpectedTick: int64(seq) * j.cfg.IntervalTicks,
	}
	frame.Late = arrivalTick > frame.ExpectedTick
	j.window[seq] = frame
	j.received++
	if frame.Late {
		j.lateCount++
		j.lateStreak++
		j.onTimeStreak = 0
		j.maybeRaiseLocked()
	} else {
		j.onTimeStreak++
		j.lateStreak = 0
		j.maybeLowerLocked()
	}
	return *frame, nil
}

func (j *JitterDepthController) adjustIntervalOKLocked() bool {
	if !j.hasAdjust {
		return true
	}
	return j.currentTick-j.lastAdjustTick >= j.cfg.MinAdjustTicks
}

func (j *JitterDepthController) recordAdjustmentLocked(to int, reason string) {
	j.adjustments = append(j.adjustments, DepthAdjustment{
		Tick:   j.currentTick,
		From:   j.target,
		To:     to,
		Reason: reason,
	})
	j.target = to
	j.lateStreak = 0
	j.onTimeStreak = 0
	j.lastAdjustTick = j.currentTick
	j.hasAdjust = true
	j.adjustedSinceTick = true
}

func (j *JitterDepthController) maybeRaiseLocked() {
	if j.lateStreak < j.cfg.RaiseStreak || j.target >= j.cfg.MaxDepth {
		return
	}
	if !j.adjustIntervalOKLocked() {
		return
	}
	j.recordAdjustmentLocked(j.target+1, "late")
}

func (j *JitterDepthController) maybeLowerLocked() {
	if j.onTimeStreak < j.cfg.LowerStreak || j.target <= j.cfg.MinDepth {
		return
	}
	if !j.adjustIntervalOKLocked() {
		return
	}
	j.recordAdjustmentLocked(j.target-1, "on_time")
}

// Tick advances to the given logical tick and emits at most one frame.
func (j *JitterDepthController) Tick(tick int64) (TickResult, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if tick < 0 {
		return TickResult{}, ErrTickOrder
	}
	if j.hasTick {
		if tick < j.currentTick {
			return TickResult{}, ErrTickOrder
		}
		if tick == j.currentTick {
			return j.lastTickResult, nil
		}
	}
	j.currentTick = tick
	j.hasTick = true
	result := TickResult{Tick: tick, Target: j.target, Adjusted: j.adjustedSinceTick}
	j.adjustedSinceTick = false
	if len(j.window) >= j.target {
		seqs := j.sortedSeqsLocked()
		frame := j.window[seqs[0]]
		delete(j.window, seqs[0])
		j.emitted++
		j.lastOutput = *frame
		j.hasOutput = true
		j.lastOutputSeq = frame.Seq
		emitted := *frame
		result.Emitted = &emitted
	} else {
		result.Underrun = true
		j.underruns++
	}
	result.Current = len(j.window)
	j.lastTickResult = result
	return result, nil
}

func (j *JitterDepthController) sortedSeqsLocked() []uint64 {
	seqs := make([]uint64, 0, len(j.window))
	for seq := range j.window {
		seqs = append(seqs, seq)
	}
	sort.Slice(seqs, func(a, b int) bool { return seqs[a] < seqs[b] })
	return seqs
}

// Pending lists the sequences waiting in the reorder window.
func (j *JitterDepthController) Pending() []uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.sortedSeqsLocked()
}

// Depth returns the current window depth and the target depth.
func (j *JitterDepthController) Depth() (int, int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.window), j.target
}

// SetBounds changes the target depth bounds and clamps the target.
func (j *JitterDepthController) SetBounds(min, max int) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if min < 1 || max < min {
		return ErrBoundsRange
	}
	j.cfg.MinDepth = min
	j.cfg.MaxDepth = max
	clamped := clampDepth(j.target, j.cfg)
	if clamped != j.target {
		j.recordAdjustmentLocked(clamped, "bounds")
	}
	return nil
}

// FrameStateOf returns one frame still waiting in the window.
func (j *JitterDepthController) FrameStateOf(seq uint64) (JitterFrame, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	frame, ok := j.window[seq]
	if !ok {
		return JitterFrame{}, false
	}
	return *frame, true
}

// LastOutput returns the frame that was emitted last.
func (j *JitterDepthController) LastOutput() (JitterFrame, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.lastOutput, j.hasOutput
}

// Stats returns the counters of the controller.
func (j *JitterDepthController) Stats() JitterStats {
	j.mu.Lock()
	defer j.mu.Unlock()
	return JitterStats{
		Received:  j.received,
		Emitted:   j.emitted,
		Dropped:   j.dropped,
		Late:      j.lateCount,
		Underruns: j.underruns,
		Current:   len(j.window),
		Target:    j.target,
	}
}

// Adjustments returns the target depth change history.
func (j *JitterDepthController) Adjustments() []DepthAdjustment {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]DepthAdjustment, len(j.adjustments))
	copy(out, j.adjustments)
	return out
}

type jitterSnapshot struct {
	Config            JitterConfig
	Target            int
	CurrentTick       int64
	HasTick           bool
	LastTickResult    TickResult
	Window            []JitterFrame
	LastOutput        JitterFrame
	HasOutput         bool
	LastOutputSeq     uint64
	LateStreak        int
	OnTimeStreak      int
	LastAdjustTick    int64
	HasAdjust         bool
	AdjustedSinceTick bool
	Received          int
	Emitted           int
	Dropped           int
	LateCount         int
	Underruns         int
	Adjustments       []DepthAdjustment
}

// Snapshot exports the window and the adaptive depth state.
func (j *JitterDepthController) Snapshot() ([]byte, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	snap := jitterSnapshot{
		Config:            j.cfg,
		Target:            j.target,
		CurrentTick:       j.currentTick,
		HasTick:           j.hasTick,
		LastTickResult:    j.lastTickResult,
		LastOutput:        j.lastOutput,
		HasOutput:         j.hasOutput,
		LastOutputSeq:     j.lastOutputSeq,
		LateStreak:        j.lateStreak,
		OnTimeStreak:      j.onTimeStreak,
		LastAdjustTick:    j.lastAdjustTick,
		HasAdjust:         j.hasAdjust,
		AdjustedSinceTick: j.adjustedSinceTick,
		Received:          j.received,
		Emitted:           j.emitted,
		Dropped:           j.dropped,
		LateCount:         j.lateCount,
		Underruns:         j.underruns,
		Adjustments:       append([]DepthAdjustment(nil), j.adjustments...),
	}
	for _, seq := range j.sortedSeqsLocked() {
		snap.Window = append(snap.Window, *j.window[seq])
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (j *JitterDepthController) Restore(data []byte) error {
	var snap jitterSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	cfg := normalizeConfig(snap.Config)
	if len(snap.Window) > cfg.MaxWindow {
		return ErrBadSnapshot
	}
	window := make(map[uint64]*JitterFrame, len(snap.Window))
	for i := range snap.Window {
		frame := snap.Window[i]
		if _, ok := window[frame.Seq]; ok {
			return ErrBadSnapshot
		}
		frameCopy := frame
		window[frame.Seq] = &frameCopy
	}
	target := clampDepth(snap.Target, cfg)
	if target < 1 {
		return ErrBadSnapshot
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.cfg = cfg
	j.target = target
	j.currentTick = snap.CurrentTick
	j.hasTick = snap.HasTick
	j.lastTickResult = snap.LastTickResult
	j.window = window
	j.lastOutput = snap.LastOutput
	j.hasOutput = snap.HasOutput
	j.lastOutputSeq = snap.LastOutputSeq
	j.lateStreak = snap.LateStreak
	j.onTimeStreak = snap.OnTimeStreak
	j.lastAdjustTick = snap.LastAdjustTick
	j.hasAdjust = snap.HasAdjust
	j.adjustedSinceTick = snap.AdjustedSinceTick
	j.received = snap.Received
	j.emitted = snap.Emitted
	j.dropped = snap.Dropped
	j.lateCount = snap.LateCount
	j.underruns = snap.Underruns
	j.adjustments = append([]DepthAdjustment(nil), snap.Adjustments...)
	return nil
}
