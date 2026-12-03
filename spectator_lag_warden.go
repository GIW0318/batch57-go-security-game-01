package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const snapshotVersion = 1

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

type frameRecord struct {
	eventIDs []string
}

type maskedRecord struct {
	event        SensitiveEvent
	releaseFrame uint64
	order        uint64
	released     bool
}

type snapshotFrame struct {
	FrameNo  uint64   `json:"frame_no"`
	EventIDs []string `json:"event_ids"`
}

type snapshotMasked struct {
	EventID      string `json:"event_id"`
	FrameNo      uint64 `json:"frame_no"`
	Kind         string `json:"kind"`
	ReleaseFrame uint64 `json:"release_frame"`
	Order        uint64 `json:"order"`
	Released     bool   `json:"released"`
}

type snapshotData struct {
	Version        int              `json:"version"`
	Config         SpectatorConfig  `json:"config"`
	State          string           `json:"state"`
	LastIngested   uint64           `json:"last_ingested"`
	LastPlayed     uint64           `json:"last_played"`
	BufferedFrames int              `json:"buffered_frames"`
	PendingMasked  int              `json:"pending_masked"`
	ReleasedCount  int              `json:"released_count"`
	NextMaskOrder  uint64           `json:"next_mask_order"`
	Frames         []snapshotFrame  `json:"frames"`
	Masked         []snapshotMasked `json:"masked_events"`
}

// SpectatorLagWarden owns the frame buffer, the play watermark and the masked
// event table of one spectator stream.
type SpectatorLagWarden struct {
	cfg SpectatorConfig
	mu  sync.Mutex

	state         string
	lastIngested  uint64
	lastPlayed    uint64
	buffered      int
	pendingMasked int
	releasedCount int
	nextMaskOrder uint64
	frames        map[uint64]*frameRecord
	masked        map[string]*maskedRecord
}

// NewSpectatorLagWarden builds an empty warden with the given limits.
func NewSpectatorLagWarden(cfg SpectatorConfig) *SpectatorLagWarden {
	w := &SpectatorLagWarden{cfg: cfg}
	w.initLocked()
	return w
}

func (w *SpectatorLagWarden) initLocked() {
	if w.state == "" {
		w.state = StateBuffering
	}
	if w.frames == nil {
		w.frames = make(map[uint64]*frameRecord)
	}
	if w.masked == nil {
		w.masked = make(map[string]*maskedRecord)
	}
	if w.nextMaskOrder == 0 {
		w.nextMaskOrder = 1
	}
}

// Config returns the limits the warden was built with.
func (w *SpectatorLagWarden) Config() SpectatorConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

func releaseFrameFor(frameNo, lagTicks uint64) uint64 {
	if lagTicks > ^uint64(0)-frameNo {
		return ^uint64(0)
	}
	return frameNo + lagTicks
}

func effectiveBufferLimit(cfg SpectatorConfig) int {
	if cfg.MaxBufferedFrames < 0 {
		return 0
	}
	return cfg.MaxBufferedFrames
}

func effectiveMaskedLimit(cfg SpectatorConfig) int {
	if cfg.MaxMaskedEvents < 0 {
		return 0
	}
	return cfg.MaxMaskedEvents
}

func validState(state string) bool {
	return state == StateBuffering || state == StatePlaying || state == StateCatchingUp
}

// IngestFrame buffers one frame that arrived ahead of playback.
func (w *SpectatorLagWarden) IngestFrame(frame Frame) (IngestReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	if frame.FrameNo <= w.lastIngested {
		return IngestReport{}, ErrFrameOrder
	}

	seen := make(map[string]struct{}, len(frame.EventIDs))
	for _, eventID := range frame.EventIDs {
		if strings.TrimSpace(eventID) == "" {
			return IngestReport{}, ErrInvalidFrame
		}
		if _, exists := seen[eventID]; exists {
			return IngestReport{}, ErrInvalidFrame
		}
		seen[eventID] = struct{}{}
	}

	if w.buffered >= effectiveBufferLimit(w.cfg) {
		return IngestReport{}, ErrBufferFull
	}

	eventIDs := append([]string(nil), frame.EventIDs...)
	w.frames[frame.FrameNo] = &frameRecord{eventIDs: eventIDs}
	w.lastIngested = frame.FrameNo
	w.buffered++

	return IngestReport{FrameNo: frame.FrameNo, Buffered: w.buffered}, nil
}

func (w *SpectatorLagWarden) eventsForFrameLocked(frameNo uint64) []string {
	frame := w.frames[frameNo]
	events := make([]string, 0, len(frame.eventIDs))
	events = append(events, frame.eventIDs...)
	for _, masked := range w.masked {
		if masked.released && masked.event.FrameNo == frameNo {
			events = append(events, masked.event.EventID)
		}
	}
	sort.Strings(events)
	return events
}

func (w *SpectatorLagWarden) visibleEventsLocked(frameNo uint64) ([]string, error) {
	if _, ok := w.frames[frameNo]; !ok || frameNo > w.lastPlayed {
		return nil, ErrFrameNotReady
	}
	return w.eventsForFrameLocked(frameNo), nil
}

// PlayFrame plays the next frame once the lag window allows it.
func (w *SpectatorLagWarden) PlayFrame(frameNo uint64) (PlayReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	if frameNo != w.lastPlayed+1 {
		return PlayReport{}, ErrFrameOrder
	}
	if _, ok := w.frames[frameNo]; !ok {
		return PlayReport{}, ErrFrameNotReady
	}
	if w.lastIngested < releaseFrameFor(frameNo, w.cfg.LagTicks) {
		return PlayReport{}, ErrLagWindowPending
	}

	events := w.eventsForFrameLocked(frameNo)

	w.lastPlayed = frameNo
	if w.buffered > 0 {
		w.buffered--
	}
	w.state = StatePlaying

	return PlayReport{FrameNo: frameNo, Events: events}, nil
}

// MaskEvent registers one sensitive event for delayed release.
func (w *SpectatorLagWarden) MaskEvent(ev SensitiveEvent) (MaskReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	if _, ok := w.frames[ev.FrameNo]; !ok || ev.FrameNo <= w.lastPlayed {
		return MaskReport{}, ErrFrameNotReady
	}
	if strings.TrimSpace(ev.EventID) == "" {
		return MaskReport{}, ErrInvalidEvent
	}
	if _, exists := w.masked[ev.EventID]; exists {
		return MaskReport{}, ErrEventExists
	}
	if w.pendingMasked >= effectiveMaskedLimit(w.cfg) {
		return MaskReport{}, ErrMaskedLimit
	}

	releaseFrame := releaseFrameFor(ev.FrameNo, w.cfg.LagTicks)
	w.masked[ev.EventID] = &maskedRecord{
		event:        ev,
		releaseFrame: releaseFrame,
		order:        w.nextMaskOrder,
	}
	w.nextMaskOrder++
	w.pendingMasked++

	return MaskReport{
		EventID:      ev.EventID,
		FrameNo:      ev.FrameNo,
		ReleaseFrame: releaseFrame,
	}, nil
}

// ReleaseMasked releases every masked event whose window ended by atFrame.
func (w *SpectatorLagWarden) ReleaseMasked(atFrame uint64) ([]SensitiveEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	eligible := make([]*maskedRecord, 0, w.pendingMasked)
	for _, masked := range w.masked {
		if !masked.released && masked.releaseFrame <= atFrame {
			eligible = append(eligible, masked)
		}
	}
	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].event.FrameNo != eligible[j].event.FrameNo {
			return eligible[i].event.FrameNo < eligible[j].event.FrameNo
		}
		return eligible[i].order < eligible[j].order
	})

	released := make([]SensitiveEvent, 0, len(eligible))
	for _, masked := range eligible {
		masked.released = true
		w.pendingMasked--
		w.releasedCount++
		released = append(released, masked.event)
	}
	return released, nil
}

// CatchUp plays a contiguous run of buffered frames atomically.
func (w *SpectatorLagWarden) CatchUp(targetFrame uint64) (CatchUpReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	fromFrame := w.lastPlayed + 1
	if targetFrame < fromFrame {
		return CatchUpReport{}, ErrFrameOrder
	}

	for frameNo := fromFrame; frameNo <= targetFrame; frameNo++ {
		if _, ok := w.frames[frameNo]; !ok {
			return CatchUpReport{}, ErrFrameNotReady
		}
		if w.lastIngested < releaseFrameFor(frameNo, w.cfg.LagTicks) {
			return CatchUpReport{}, ErrLagWindowPending
		}
	}

	skippedMasked := 0
	for _, masked := range w.masked {
		if !masked.released && masked.event.FrameNo >= fromFrame && masked.event.FrameNo <= targetFrame {
			skippedMasked++
		}
	}

	played := 0
	for frameNo := fromFrame; frameNo <= targetFrame; frameNo++ {
		if w.buffered > 0 {
			w.buffered--
		}
		played++
	}
	w.lastPlayed = targetFrame
	w.state = StatePlaying

	return CatchUpReport{
		FromFrame:     fromFrame,
		ToFrame:       targetFrame,
		Played:        played,
		SkippedMasked: skippedMasked,
	}, nil
}

// ResumeFrom continues playback after a stream break.
func (w *SpectatorLagWarden) ResumeFrom(frameNo uint64) (ResumeReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	resumeAt := w.lastPlayed + 1
	report := ResumeReport{
		ResumeAt:   resumeAt,
		LastPlayed: w.lastPlayed,
		Rejected:   true,
	}

	if frameNo < w.lastPlayed {
		return report, ErrWouldReplay
	}
	if frameNo > w.lastPlayed {
		return report, ErrFrameOrder
	}

	w.state = StatePlaying
	report.Rejected = false
	return report, nil
}

func (w *SpectatorLagWarden) stateLocked() WardenState {
	return WardenState{
		State:          w.state,
		LastIngested:   w.lastIngested,
		LastPlayed:     w.lastPlayed,
		BufferedFrames: w.buffered,
		PendingMasked:  w.pendingMasked,
		ReleasedCount:  w.releasedCount,
	}
}

// Break marks the stream as broken and waiting for a resume point.
func (w *SpectatorLagWarden) Break() WardenState {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	w.state = StateBuffering
	return w.stateLocked()
}

// StateOf returns the current watermarks and counters.
func (w *SpectatorLagWarden) StateOf() WardenState {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	return w.stateLocked()
}

// VisibleEvents lists the events visible on one already played frame.
func (w *SpectatorLagWarden) VisibleEvents(frameNo uint64) ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	return w.visibleEventsLocked(frameNo)
}

// PendingMasked lists masked events that have not been released yet.
func (w *SpectatorLagWarden) PendingMasked() []SensitiveEvent {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	pending := make([]*maskedRecord, 0, w.pendingMasked)
	for _, masked := range w.masked {
		if !masked.released {
			pending = append(pending, masked)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].event.FrameNo != pending[j].event.FrameNo {
			return pending[i].event.FrameNo < pending[j].event.FrameNo
		}
		return pending[i].order < pending[j].order
	})

	events := make([]SensitiveEvent, 0, len(pending))
	for _, masked := range pending {
		events = append(events, masked.event)
	}
	return events
}

// Snapshot exports frames, watermarks, masked events and the warden state.
func (w *SpectatorLagWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()

	state := w.stateLocked()
	frames := make([]snapshotFrame, 0, len(w.frames))
	for frameNo, frame := range w.frames {
		frames = append(frames, snapshotFrame{
			FrameNo:  frameNo,
			EventIDs: append([]string(nil), frame.eventIDs...),
		})
	}
	sort.Slice(frames, func(i, j int) bool { return frames[i].FrameNo < frames[j].FrameNo })

	masked := make([]snapshotMasked, 0, len(w.masked))
	for _, record := range w.masked {
		masked = append(masked, snapshotMasked{
			EventID:      record.event.EventID,
			FrameNo:      record.event.FrameNo,
			Kind:         record.event.Kind,
			ReleaseFrame: record.releaseFrame,
			Order:        record.order,
			Released:     record.released,
		})
	}
	sort.Slice(masked, func(i, j int) bool { return masked[i].Order < masked[j].Order })

	return json.Marshal(snapshotData{
		Version:        snapshotVersion,
		Config:         w.cfg,
		State:          state.State,
		LastIngested:   state.LastIngested,
		LastPlayed:     state.LastPlayed,
		BufferedFrames: state.BufferedFrames,
		PendingMasked:  state.PendingMasked,
		ReleasedCount:  state.ReleasedCount,
		NextMaskOrder:  w.nextMaskOrder,
		Frames:         frames,
		Masked:         masked,
	})
}

func wardenFromSnapshot(data snapshotData) (*SpectatorLagWarden, error) {
	if data.Version != snapshotVersion || !validState(data.State) || data.NextMaskOrder == 0 {
		return nil, ErrBadSnapshot
	}

	frames := make(map[uint64]*frameRecord, len(data.Frames))
	var maxFrame uint64
	for _, frame := range data.Frames {
		if frame.FrameNo == 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := frames[frame.FrameNo]; exists {
			return nil, ErrBadSnapshot
		}

		seen := make(map[string]struct{}, len(frame.EventIDs))
		for _, eventID := range frame.EventIDs {
			if strings.TrimSpace(eventID) == "" {
				return nil, ErrBadSnapshot
			}
			if _, exists := seen[eventID]; exists {
				return nil, ErrBadSnapshot
			}
			seen[eventID] = struct{}{}
		}
		frames[frame.FrameNo] = &frameRecord{eventIDs: append([]string(nil), frame.EventIDs...)}
		if frame.FrameNo > maxFrame {
			maxFrame = frame.FrameNo
		}
	}
	if data.LastIngested != maxFrame || data.LastPlayed > data.LastIngested {
		return nil, ErrBadSnapshot
	}
	playedFrames := 0
	for frameNo := range frames {
		if frameNo <= data.LastPlayed {
			playedFrames++
		}
	}
	if uint64(playedFrames) != data.LastPlayed {
		return nil, ErrBadSnapshot
	}

	buffered := 0
	for frameNo := range frames {
		if frameNo > data.LastPlayed {
			buffered++
		}
	}
	if data.BufferedFrames != buffered || buffered > effectiveBufferLimit(data.Config) {
		return nil, ErrBadSnapshot
	}

	masked := make(map[string]*maskedRecord, len(data.Masked))
	pending := 0
	released := 0
	var maxOrder uint64
	for _, event := range data.Masked {
		if strings.TrimSpace(event.EventID) == "" || event.FrameNo == 0 || event.Order == 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := masked[event.EventID]; exists {
			return nil, ErrBadSnapshot
		}
		if _, ok := frames[event.FrameNo]; !ok {
			return nil, ErrBadSnapshot
		}
		if event.ReleaseFrame != releaseFrameFor(event.FrameNo, data.Config.LagTicks) {
			return nil, ErrBadSnapshot
		}
		if event.Order > maxOrder {
			maxOrder = event.Order
		}
		masked[event.EventID] = &maskedRecord{
			event: SensitiveEvent{
				EventID: event.EventID,
				FrameNo: event.FrameNo,
				Kind:    event.Kind,
			},
			releaseFrame: event.ReleaseFrame,
			order:        event.Order,
			released:     event.Released,
		}
		if event.Released {
			released++
		} else {
			pending++
		}
	}
	if maxOrder >= data.NextMaskOrder || data.PendingMasked != pending || data.ReleasedCount != released || pending > effectiveMaskedLimit(data.Config) {
		return nil, ErrBadSnapshot
	}

	return &SpectatorLagWarden{
		cfg:           data.Config,
		state:         data.State,
		lastIngested:  data.LastIngested,
		lastPlayed:    data.LastPlayed,
		buffered:      buffered,
		pendingMasked: pending,
		releasedCount: released,
		nextMaskOrder: data.NextMaskOrder,
		frames:        frames,
		masked:        masked,
	}, nil
}

// Restore loads a snapshot atomically.
func (w *SpectatorLagWarden) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	restored, err := wardenFromSnapshot(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = restored.cfg
	w.state = restored.state
	w.lastIngested = restored.lastIngested
	w.lastPlayed = restored.lastPlayed
	w.buffered = restored.buffered
	w.pendingMasked = restored.pendingMasked
	w.releasedCount = restored.releasedCount
	w.nextMaskOrder = restored.nextMaskOrder
	w.frames = restored.frames
	w.masked = restored.masked
	return nil
}
