package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

var (
	ErrInvalidConfig = errors.New("invalid av sync config")
	ErrInvalidAnchor = errors.New("invalid sync anchor")
	ErrInvalidRate   = errors.New("invalid audio sample rate")
	ErrInvalidHold   = errors.New("invalid frame hold")
	ErrNotAnchored   = errors.New("governor has no anchor")
	ErrBadSnapshot   = errors.New("malformed drift snapshot")
)

// State labels reported by Explain.
const (
	StateUnanchored = "unanchored"
	StateLocked     = "locked"
	StateDiverged   = "diverged"
)

const snapshotVersion = 1

// AvSyncConfig carries the integer time base and the drift budgets.
// SampleRate must be divisible by TickRate; FrameDurationTicks must be positive.
type AvSyncConfig struct {
	SampleRate         int
	TickRate           int
	FrameDurationTicks int
	DeadbandSamples    int
	MaxStepSamples     int
	ResyncThreshold    int
}

// Anchor is the audio sample count, video frame number and logical tick pair
// that later observations are measured against.
type Anchor struct {
	StartSample int64
	StartFrame  int64
	StartTick   int64
	SampleRate  int
}

// Observation is the per-tick comparison of audio samples and video frame
// position, both counted since the current anchor.
type Observation struct {
	Tick             int64
	Frame            int64
	AudioSinceAnchor int64
	VideoSinceAnchor int64
	Drift            int64
	InDeadband       bool
	Direction        int
}

// Correction is the presentation-only adjustment chosen for one tick.
type Correction struct {
	Tick        int64
	Frame       int64
	Direction   int
	StepSamples int
	Remainder   int
	SignFlipped bool
	Resynced    bool
}

// ResyncRecord captures one anchor replacement.
type ResyncRecord struct {
	Tick         int64
	Frame        int64
	AudioSamples int64
	DriftBefore  int64
	Reason       string
}

// Explanation is a read-only summary of the current drift state.
type Explanation struct {
	Tick     int64
	Frame    int64
	Audio    int64
	Video    int64
	Drift    int64
	Shift    int64
	Deadband int
	MaxStep  int
	Resyncs  int
	State    string
}

type governorSnapshot struct {
	Version    int          `json:"version"`
	Config     AvSyncConfig `json:"config"`
	Anchor     Anchor       `json:"anchor"`
	Anchored   bool         `json:"anchored"`
	Tick       int64        `json:"tick"`
	Frame      int64        `json:"frame"`
	Audio      int64        `json:"audio"`
	Shift      int64        `json:"shift"`
	Direction  int          `json:"direction"`
	Resyncs    int          `json:"resyncs"`
	Rate       int          `json:"rate"`
	FrameTicks int64        `json:"frame_ticks"`
	HoldTicks  int64        `json:"hold_ticks"`
	Checksum   string       `json:"checksum"`
}

// AvSyncDriftGovernor keeps the audio sample count and the video frame number
// on one logical tick base and derives bounded presentation corrections.
type AvSyncDriftGovernor struct {
	mu sync.Mutex

	cfg      AvSyncConfig
	anchor   Anchor
	anchored bool

	tick       int64
	frame      int64
	audio      int64
	frameTicks int64
	holdTicks  int64
	rate       int

	// shift is the cumulative presentation-only adjustment in samples.
	// Effective drift is raw drift minus shift.
	shift     int64
	direction int
	resyncs   int
}

// NewAvSyncDriftGovernor builds a governor with the given time base and budgets.
func NewAvSyncDriftGovernor(cfg AvSyncConfig) *AvSyncDriftGovernor {
	return &AvSyncDriftGovernor{
		cfg:  cfg,
		rate: cfg.SampleRate,
	}
}

// Config returns the limits the governor was built with.
func (g *AvSyncDriftGovernor) Config() AvSyncConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetAnchor installs the sample, frame and tick that drift is measured from.
func (g *AvSyncDriftGovernor) SetAnchor(startSample, startFrame, startTick int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(g.cfg) {
		return ErrInvalidConfig
	}
	if startSample < 0 || startFrame < 0 || startTick < 0 {
		return ErrInvalidAnchor
	}

	g.anchor = Anchor{
		StartSample: startSample,
		StartFrame:  startFrame,
		StartTick:   startTick,
		SampleRate:  g.rate,
	}
	g.anchored = true
	g.tick = startTick
	g.frame = startFrame
	g.audio = startSample
	g.frameTicks = 0
	g.holdTicks = 0
	g.shift = 0
	g.direction = 0
	g.resyncs = 0
	return nil
}

// Anchor returns the active anchor.
func (g *AvSyncDriftGovernor) Anchor() (Anchor, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.anchor, g.anchored
}

// SetAudioSampleRate changes the audio rate used from this point on.
func (g *AvSyncDriftGovernor) SetAudioSampleRate(rate int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validRate(g.cfg.TickRate, rate) {
		return ErrInvalidRate
	}
	g.rate = rate
	return nil
}

// HoldFrames freezes the video frame number for the given number of ticks.
func (g *AvSyncDriftGovernor) HoldFrames(ticks int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if ticks < 0 {
		return ErrInvalidHold
	}
	g.holdTicks = ticks
	return nil
}

// AdvanceTick moves the logical tick by one and reports the new value.
func (g *AvSyncDriftGovernor) AdvanceTick() (int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.anchored {
		return 0, ErrNotAnchored
	}

	g.tick++
	g.audio += int64(g.rate / g.cfg.TickRate)
	if g.holdTicks > 0 {
		g.holdTicks--
		return g.tick, nil
	}

	g.frameTicks++
	if g.frameTicks >= int64(g.cfg.FrameDurationTicks) {
		g.frameTicks -= int64(g.cfg.FrameDurationTicks)
		g.frame++
	}
	return g.tick, nil
}

// Tick returns the current logical tick.
func (g *AvSyncDriftGovernor) Tick() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tick
}

// FrameIndex returns the current video frame number.
func (g *AvSyncDriftGovernor) FrameIndex() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.frame
}

// AudioSamples returns the absolute audio sample counter.
func (g *AvSyncDriftGovernor) AudioSamples() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.audio
}

// Observe compares audio samples and video frames on the current tick.
func (g *AvSyncDriftGovernor) Observe() (Observation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.observeLocked()
}

func (g *AvSyncDriftGovernor) observeLocked() (Observation, error) {
	if !g.anchored {
		return Observation{}, ErrNotAnchored
	}

	audioSince := g.audio - g.anchor.StartSample
	videoSince := (g.frame - g.anchor.StartFrame) * g.samplesPerFrame()
	effective := videoSince - audioSince - g.shift
	return Observation{
		Tick:             g.tick,
		Frame:            g.frame,
		AudioSinceAnchor: audioSince,
		VideoSinceAnchor: videoSince,
		Drift:            effective,
		InDeadband:       abs64(effective) <= int64(g.cfg.DeadbandSamples),
		Direction:        sign64(effective),
	}, nil
}

func (g *AvSyncDriftGovernor) rawDriftLocked() int64 {
	audioSince := g.audio - g.anchor.StartSample
	videoSince := (g.frame - g.anchor.StartFrame) * g.samplesPerFrame()
	return videoSince - audioSince
}

// Correct chooses at most one step of video presentation adjustment.
func (g *AvSyncDriftGovernor) Correct() (Correction, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.anchored {
		return Correction{}, ErrNotAnchored
	}

	obs, _ := g.observeLocked()
	effective := obs.Drift
	correction := Correction{Tick: g.tick, Frame: g.frame}

	if abs64(effective) <= int64(g.cfg.DeadbandSamples) {
		g.direction = 0
		return correction, nil
	}

	if abs64(effective) > int64(g.cfg.ResyncThreshold) {
		g.reanchorLocked()
		correction.Resynced = true
		return correction, nil
	}

	direction := sign64(effective)
	if g.direction != 0 && direction != g.direction {
		correction.SignFlipped = true
	}

	step := abs64(effective)
	if step > int64(g.cfg.MaxStepSamples) {
		step = int64(g.cfg.MaxStepSamples)
	}
	g.shift += int64(direction) * step
	g.direction = direction

	correction.Direction = direction
	correction.StepSamples = int(step)
	correction.Remainder = int(abs64(effective) - step)
	return correction, nil
}

// Resync replaces the anchor at the current position with the given reason.
func (g *AvSyncDriftGovernor) Resync(reason string) (ResyncRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.anchored {
		return ResyncRecord{}, ErrNotAnchored
	}

	record := ResyncRecord{
		Tick:         g.tick,
		Frame:        g.frame,
		AudioSamples: g.audio,
		DriftBefore:  g.rawDriftLocked(),
		Reason:       reason,
	}
	g.reanchorLocked()
	return record, nil
}

// Drift returns the effective drift after earlier presentation adjustments.
func (g *AvSyncDriftGovernor) Drift() (int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.anchored {
		return 0, ErrNotAnchored
	}
	obs, _ := g.observeLocked()
	return obs.Drift, nil
}

// Explain reports the current positions, budgets and state label.
func (g *AvSyncDriftGovernor) Explain() (Explanation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.anchored {
		return Explanation{}, ErrNotAnchored
	}

	obs, _ := g.observeLocked()
	effective := obs.Drift
	state := StateDiverged
	if abs64(effective) <= int64(g.cfg.DeadbandSamples) {
		state = StateLocked
	}
	return Explanation{
		Tick:     g.tick,
		Frame:    g.frame,
		Audio:    obs.AudioSinceAnchor,
		Video:    obs.VideoSinceAnchor,
		Drift:    effective,
		Shift:    g.shift,
		Deadband: g.cfg.DeadbandSamples,
		MaxStep:  g.cfg.MaxStepSamples,
		Resyncs:  g.resyncs,
		State:    state,
	}, nil
}

// Snapshot exports the anchor, counters and correction budget.
func (g *AvSyncDriftGovernor) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := governorSnapshot{
		Version:    snapshotVersion,
		Config:     g.cfg,
		Anchor:     g.anchor,
		Anchored:   g.anchored,
		Tick:       g.tick,
		Frame:      g.frame,
		Audio:      g.audio,
		Shift:      g.shift,
		Direction:  g.direction,
		Resyncs:    g.resyncs,
		Rate:       g.rate,
		FrameTicks: g.frameTicks,
		HoldTicks:  g.holdTicks,
	}
	checksum := snapshotChecksum(snapshot)
	snapshot.Checksum = checksum

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (g *AvSyncDriftGovernor) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var snapshot governorSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Checksum == "" || snapshotChecksum(snapshot) != snapshot.Checksum {
		return ErrBadSnapshot
	}
	if !validConfig(snapshot.Config) || !snapshotStateValid(snapshot) {
		return ErrBadSnapshot
	}

	g.cfg = snapshot.Config
	g.anchor = snapshot.Anchor
	g.anchored = snapshot.Anchored
	g.tick = snapshot.Tick
	g.frame = snapshot.Frame
	g.audio = snapshot.Audio
	g.shift = snapshot.Shift
	g.direction = snapshot.Direction
	g.resyncs = snapshot.Resyncs
	g.rate = snapshot.Rate
	g.frameTicks = snapshot.FrameTicks
	g.holdTicks = snapshot.HoldTicks
	return nil
}

func (g *AvSyncDriftGovernor) samplesPerFrame() int64 {
	return int64(g.anchor.SampleRate/g.cfg.TickRate) * int64(g.cfg.FrameDurationTicks)
}

func (g *AvSyncDriftGovernor) reanchorLocked() {
	g.anchor = Anchor{
		StartSample: g.audio,
		StartFrame:  g.frame,
		StartTick:   g.tick,
		SampleRate:  g.rate,
	}
	g.anchored = true
	g.shift = 0
	g.direction = 0
	g.resyncs++
}

func validConfig(cfg AvSyncConfig) bool {
	return cfg.SampleRate > 0 &&
		cfg.TickRate > 0 &&
		cfg.SampleRate%cfg.TickRate == 0 &&
		cfg.SampleRate/cfg.TickRate >= 1 &&
		cfg.FrameDurationTicks > 0 &&
		cfg.DeadbandSamples > 0 &&
		cfg.MaxStepSamples > 0 &&
		cfg.ResyncThreshold > 0
}

func validRate(tickRate, rate int) bool {
	return tickRate > 0 &&
		rate > 0 &&
		rate%tickRate == 0 &&
		rate/tickRate >= 1
}

func snapshotStateValid(snapshot governorSnapshot) bool {
	if snapshot.Direction < -1 || snapshot.Direction > 1 || snapshot.Resyncs < 0 {
		return false
	}
	if snapshot.Rate <= 0 || !validRate(snapshot.Config.TickRate, snapshot.Rate) {
		return false
	}
	if snapshot.Tick < 0 || snapshot.Frame < 0 || snapshot.Audio < 0 {
		return false
	}
	if snapshot.FrameTicks < 0 || snapshot.FrameTicks >= int64(snapshot.Config.FrameDurationTicks) {
		return false
	}
	if snapshot.HoldTicks < 0 {
		return false
	}
	if !snapshot.Anchored {
		return true
	}
	if snapshot.Anchor.StartSample < 0 || snapshot.Anchor.StartFrame < 0 || snapshot.Anchor.StartTick < 0 {
		return false
	}
	if !validRate(snapshot.Config.TickRate, snapshot.Anchor.SampleRate) {
		return false
	}
	return snapshot.Audio >= snapshot.Anchor.StartSample &&
		snapshot.Frame >= snapshot.Anchor.StartFrame &&
		snapshot.Tick >= snapshot.Anchor.StartTick
}

func snapshotChecksum(snapshot governorSnapshot) string {
	snapshot.Checksum = ""
	data, err := json.Marshal(snapshot)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sign64(value int64) int {
	switch {
	case value > 0:
		return 1
	case value < 0:
		return -1
	default:
		return 0
	}
}

func abs64(value int64) int64 {
	if value < 0 {
		return -value
	}
	return value
}
