package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

// frameEntry pairs the exported Frame view with internal bookkeeping.
type frameEntry struct {
	Frame
	presentedAt int64
}

// PresentationFrameGovernor owns submitted frames, tick progression and the
// single presentation slot of each tick.
type PresentationFrameGovernor struct {
	cfg FrameConfig
	mu  sync.Mutex

	frames    map[string]*frameEntry
	decodeSet map[int64]struct{}

	tick      int64
	started   bool
	dropLimit int

	streak    int
	presented int
	skipped   int
	currentID string
}

// normalizeDropLimit falls back to 4 whenever the limit is outside 1..32.
func normalizeDropLimit(limit int) int {
	if limit < 1 || limit > 32 {
		return 4
	}
	return limit
}

// NewPresentationFrameGovernor builds an empty governor with the given limits.
func NewPresentationFrameGovernor(cfg FrameConfig) *PresentationFrameGovernor {
	return &PresentationFrameGovernor{
		cfg:       cfg,
		frames:    make(map[string]*frameEntry),
		decodeSet: make(map[int64]struct{}),
		dropLimit: normalizeDropLimit(cfg.DefaultDropLimit),
	}
}

// Config returns the limits the governor was built with.
func (g *PresentationFrameGovernor) Config() FrameConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Submit queues one frame with its presentation tick and decode order.
func (g *PresentationFrameGovernor) Submit(frameID string, presentTick, decodeOrder int64, key bool) (Frame, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if frameID == "" || presentTick < 0 || decodeOrder < 0 {
		return Frame{}, ErrInvalidFrame
	}
	if _, ok := g.frames[frameID]; ok {
		return Frame{}, ErrFrameExists
	}
	if _, ok := g.decodeSet[decodeOrder]; ok {
		return Frame{}, ErrDecodeOrderDup
	}
	if len(g.frames) >= g.cfg.MaxFrames {
		return Frame{}, ErrFrameLimit
	}

	entry := &frameEntry{
		Frame: Frame{
			ID:          frameID,
			PresentTick: presentTick,
			DecodeOrder: decodeOrder,
			Key:         key,
			State:       FramePending,
		},
	}
	g.frames[frameID] = entry
	g.decodeSet[decodeOrder] = struct{}{}
	return entry.Frame, nil
}

// SetDropLimit changes the consecutive skip limit for later ticks.
func (g *PresentationFrameGovernor) SetDropLimit(limit int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if limit < 1 || limit > 32 {
		return ErrDropLimit
	}
	g.dropLimit = limit
	return nil
}

// Tick advances the current tick and settles the due frames.
func (g *PresentationFrameGovernor) Tick(now int64) (TickResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	result := TickResult{Tick: now}
	if g.started && now < g.tick {
		return TickResult{}, ErrTickRegress
	}
	if g.started && now == g.tick {
		return result, nil
	}

	g.tick = now
	g.started = true
	g.currentID = ""
	g.settle(now, &result)
	return result, nil
}

// settle consumes the single presentation slot of the current tick.
func (g *PresentationFrameGovernor) settle(now int64, result *TickResult) {
	if late := g.pickLateKeyframe(); late != nil {
		g.markPresented(late, now)
		result.PresentedID = late.ID
		g.streak = 0
		return
	}

	due := g.dueFrames(now)
	if len(due) == 0 {
		return
	}

	selected := due[0]
	for _, frame := range due[1:] {
		if frame.DecodeOrder > selected.DecodeOrder {
			selected = frame
		}
	}

	skipCount := 0
	for _, frame := range due {
		if frame == selected || frame.Key {
			continue
		}
		skipCount++
	}

	if g.streak+skipCount >= g.dropLimit {
		earliest := due[0]
		g.markPresented(earliest, now)
		result.PresentedID = earliest.ID
		g.streak = 0
		return
	}

	g.markPresented(selected, now)
	result.PresentedID = selected.ID
	for _, frame := range due {
		if frame == selected {
			continue
		}
		if frame.Key {
			frame.Late = true
			result.LateIDs = append(result.LateIDs, frame.ID)
			continue
		}
		frame.State = FrameSkipped
		g.skipped++
		g.streak++
		result.SkippedIDs = append(result.SkippedIDs, frame.ID)
	}
	if skipCount == 0 {
		g.streak = 0
	}
}

// pickLateKeyframe returns the earliest late keyframe still waiting for its
// one-time catch-up presentation.
func (g *PresentationFrameGovernor) pickLateKeyframe() *frameEntry {
	var picked *frameEntry
	for _, frame := range g.frames {
		if frame.State != FramePending || !frame.Key || !frame.Late {
			continue
		}
		if picked == nil || frame.PresentTick < picked.PresentTick ||
			(frame.PresentTick == picked.PresentTick && frame.DecodeOrder < picked.DecodeOrder) {
			picked = frame
		}
	}
	return picked
}

// dueFrames returns pending frames due at now, sorted by presentation tick
// then decode order.
func (g *PresentationFrameGovernor) dueFrames(now int64) []*frameEntry {
	due := make([]*frameEntry, 0)
	for _, frame := range g.frames {
		if frame.State == FramePending && frame.PresentTick <= now {
			due = append(due, frame)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if due[i].PresentTick != due[j].PresentTick {
			return due[i].PresentTick < due[j].PresentTick
		}
		return due[i].DecodeOrder < due[j].DecodeOrder
	})
	return due
}

func (g *PresentationFrameGovernor) markPresented(frame *frameEntry, now int64) {
	frame.State = FramePresented
	frame.presentedAt = now
	g.presented++
	g.currentID = frame.ID
}

// Present returns the frame presented at the current tick.
func (g *PresentationFrameGovernor) Present() (Frame, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.currentID == "" {
		return Frame{}, false
	}
	frame := g.frames[g.currentID]
	if frame == nil {
		return Frame{}, false
	}
	return frame.Frame, true
}

// Pending returns the frames still waiting for presentation.
func (g *PresentationFrameGovernor) Pending() []Frame {
	g.mu.Lock()
	defer g.mu.Unlock()

	pending := make([]Frame, 0)
	for _, frame := range g.frames {
		if frame.State == FramePending {
			pending = append(pending, frame.Frame)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].PresentTick != pending[j].PresentTick {
			return pending[i].PresentTick < pending[j].PresentTick
		}
		return pending[i].DecodeOrder < pending[j].DecodeOrder
	})
	return pending
}

// Explain reports the state of one frame without changing anything.
func (g *PresentationFrameGovernor) Explain(frameID string) (Decision, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	frame, ok := g.frames[frameID]
	if !ok {
		return Decision{}, false
	}
	return Decision{
		FrameID:     frame.ID,
		State:       frame.State,
		DueAt:       frame.PresentTick,
		Late:        frame.Late,
		PresentedAt: frame.presentedAt,
	}, true
}

// Stats returns the current counters.
func (g *PresentationFrameGovernor) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()

	pending := 0
	for _, frame := range g.frames {
		if frame.State == FramePending {
			pending++
		}
	}
	return Stats{
		Tick:             g.tick,
		Presented:        g.presented,
		Skipped:          g.skipped,
		ConsecutiveSkips: g.streak,
		DropLimit:        g.dropLimit,
		Pending:          pending,
	}
}

// FrameStateOf returns one submitted frame.
func (g *PresentationFrameGovernor) FrameStateOf(frameID string) (Frame, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	frame, ok := g.frames[frameID]
	if !ok {
		return Frame{}, false
	}
	return frame.Frame, true
}

// snapshotFrame is the serialized view of one frame entry.
type snapshotFrame struct {
	ID          string
	PresentTick int64
	DecodeOrder int64
	Key         bool
	State       string
	Late        bool
	PresentedAt int64
}

// snapshotData is the full serialized governor state.
type snapshotData struct {
	Version            int
	Tick               int64
	Started            bool
	DropLimit          int
	ConsecutiveSkips   int
	PresentedCount     int
	SkippedCount       int
	CurrentPresentedID string
	Frames             []snapshotFrame
}

// Snapshot exports frames, tick, skip streak and drop limit.
func (g *PresentationFrameGovernor) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	data := snapshotData{
		Version:            1,
		Tick:               g.tick,
		Started:            g.started,
		DropLimit:          g.dropLimit,
		ConsecutiveSkips:   g.streak,
		PresentedCount:     g.presented,
		SkippedCount:       g.skipped,
		CurrentPresentedID: g.currentID,
		Frames:             make([]snapshotFrame, 0, len(g.frames)),
	}
	for _, frame := range g.frames {
		data.Frames = append(data.Frames, snapshotFrame{
			ID:          frame.ID,
			PresentTick: frame.PresentTick,
			DecodeOrder: frame.DecodeOrder,
			Key:         frame.Key,
			State:       frame.State,
			Late:        frame.Late,
			PresentedAt: frame.presentedAt,
		})
	}
	sort.Slice(data.Frames, func(i, j int) bool {
		if data.Frames[i].PresentTick != data.Frames[j].PresentTick {
			return data.Frames[i].PresentTick < data.Frames[j].PresentTick
		}
		return data.Frames[i].DecodeOrder < data.Frames[j].DecodeOrder
	})
	return json.MarshalIndent(data, "", "  ")
}

// Restore loads a snapshot atomically.
func (g *PresentationFrameGovernor) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var loaded snapshotData
	if err := json.Unmarshal(data, &loaded); err != nil {
		return ErrBadSnapshot
	}
	if loaded.Tick < 0 || loaded.ConsecutiveSkips < 0 ||
		loaded.PresentedCount < 0 || loaded.SkippedCount < 0 {
		return ErrBadSnapshot
	}
	if loaded.DropLimit < 1 || loaded.DropLimit > 32 {
		return ErrBadSnapshot
	}

	frames := make(map[string]*frameEntry, len(loaded.Frames))
	decodeSet := make(map[int64]struct{}, len(loaded.Frames))
	for _, raw := range loaded.Frames {
		switch raw.State {
		case FramePending, FramePresented, FrameSkipped:
		default:
			return ErrBadSnapshot
		}
		if raw.ID == "" || raw.PresentTick < 0 || raw.DecodeOrder < 0 {
			return ErrBadSnapshot
		}
		if _, dup := frames[raw.ID]; dup {
			return ErrBadSnapshot
		}
		if _, dup := decodeSet[raw.DecodeOrder]; dup {
			return ErrBadSnapshot
		}
		frames[raw.ID] = &frameEntry{
			Frame: Frame{
				ID:          raw.ID,
				PresentTick: raw.PresentTick,
				DecodeOrder: raw.DecodeOrder,
				Key:         raw.Key,
				State:       raw.State,
				Late:        raw.Late,
			},
			presentedAt: raw.PresentedAt,
		}
		decodeSet[raw.DecodeOrder] = struct{}{}
	}
	if loaded.CurrentPresentedID != "" {
		frame, ok := frames[loaded.CurrentPresentedID]
		if !ok || frame.State != FramePresented {
			return ErrBadSnapshot
		}
	}

	g.frames = frames
	g.decodeSet = decodeSet
	g.tick = loaded.Tick
	g.started = loaded.Started
	g.dropLimit = loaded.DropLimit
	g.streak = loaded.ConsecutiveSkips
	g.presented = loaded.PresentedCount
	g.skipped = loaded.SkippedCount
	g.currentID = loaded.CurrentPresentedID
	return nil
}
