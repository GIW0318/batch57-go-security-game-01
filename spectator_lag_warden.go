package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidFrame     = errors.New("invalid spectator frame")
	ErrFrameOrder       = errors.New("frame must advance")
	ErrFrameNotReady    = errors.New("frame not buffered")
	ErrLagWindowPending = errors.New("lag window not elapsed")
	ErrBufferFull       = errors.New("frame buffer full")
	ErrInvalidEvent     = errors.New("invalid sensitive event")
	ErrEventExists      = errors.New("sensitive event already masked")
	ErrMaskedLimit      = errors.New("masked event limit reached")
	ErrWouldReplay      = errors.New("resume would replay played frames")
	ErrBadSnapshot      = errors.New("malformed spectator snapshot")
)

// Warden states.
const (
	StateBuffering  = "buffering"
	StatePlaying    = "playing"
	StateCatchingUp = "catching_up"
)

// SpectatorConfig carries the hard limits of the warden.
type SpectatorConfig struct {
	MaxBufferedFrames int
	LagTicks          uint64
	MaxMaskedEvents   int
}

// Frame is one ingested frame and its ordinary event identifiers.
type Frame struct {
	FrameNo  uint64
	EventIDs []string
}

// SensitiveEvent is one event that must stay hidden during the lag window.
type SensitiveEvent struct {
	EventID string
	FrameNo uint64
	Kind    string
}

// WardenState reports the playback watermarks and counters.
type WardenState struct {
	State          string
	LastIngested   uint64
	LastPlayed     uint64
	BufferedFrames int
	PendingMasked  int
	ReleasedCount  int
}

// IngestReport reports one ingested frame.
type IngestReport struct {
	FrameNo  uint64
	Buffered int
}

// PlayReport reports one played frame and the events visible on it.
type PlayReport struct {
	FrameNo uint64
	Events  []string
}

// MaskReport reports where one masked event will be released.
type MaskReport struct {
	EventID      string
	FrameNo      uint64
	ReleaseFrame uint64
}

// CatchUpReport reports one catch-up run.
type CatchUpReport struct {
	FromFrame     uint64
	ToFrame       uint64
	Played        int
	SkippedMasked int
}

// ResumeReport reports the frame a resumed stream continues at.
type ResumeReport struct {
	ResumeAt   uint64
	LastPlayed uint64
	Rejected   bool
}

// SpectatorLagWarden owns the frame buffer, the play watermark and the masked
// event table of one spectator stream.
type SpectatorLagWarden struct {
	cfg SpectatorConfig
	mu  sync.Mutex
}

// NewSpectatorLagWarden builds an empty warden with the given limits.
func NewSpectatorLagWarden(cfg SpectatorConfig) *SpectatorLagWarden {
	return &SpectatorLagWarden{cfg: cfg}
}

// Config returns the limits the warden was built with.
func (w *SpectatorLagWarden) Config() SpectatorConfig {
	return w.cfg
}

// IngestFrame buffers one frame that arrived ahead of playback.
func (w *SpectatorLagWarden) IngestFrame(frame Frame) (IngestReport, error) {
	return IngestReport{}, errNotImplemented
}

// PlayFrame plays the next frame once the lag window allows it.
func (w *SpectatorLagWarden) PlayFrame(frameNo uint64) (PlayReport, error) {
	return PlayReport{}, errNotImplemented
}

// MaskEvent registers one sensitive event for delayed release.
func (w *SpectatorLagWarden) MaskEvent(ev SensitiveEvent) (MaskReport, error) {
	return MaskReport{}, errNotImplemented
}

// ReleaseMasked releases every masked event whose window ended by atFrame.
func (w *SpectatorLagWarden) ReleaseMasked(atFrame uint64) ([]SensitiveEvent, error) {
	return nil, errNotImplemented
}

// CatchUp plays a contiguous run of buffered frames atomically.
func (w *SpectatorLagWarden) CatchUp(targetFrame uint64) (CatchUpReport, error) {
	return CatchUpReport{}, errNotImplemented
}

// ResumeFrom continues playback after a stream break.
func (w *SpectatorLagWarden) ResumeFrom(frameNo uint64) (ResumeReport, error) {
	return ResumeReport{}, errNotImplemented
}

// Break marks the stream as broken and waiting for a resume point.
func (w *SpectatorLagWarden) Break() WardenState {
	return WardenState{}
}

// StateOf returns the current watermarks and counters.
func (w *SpectatorLagWarden) StateOf() WardenState {
	return WardenState{}
}

// VisibleEvents lists the events visible on one already played frame.
func (w *SpectatorLagWarden) VisibleEvents(frameNo uint64) ([]string, error) {
	return nil, errNotImplemented
}

// PendingMasked lists masked events that have not been released yet.
func (w *SpectatorLagWarden) PendingMasked() []SensitiveEvent {
	return nil
}

// Snapshot exports frames, watermarks, masked events and the warden state.
func (w *SpectatorLagWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (w *SpectatorLagWarden) Restore(data []byte) error {
	return errNotImplemented
}
