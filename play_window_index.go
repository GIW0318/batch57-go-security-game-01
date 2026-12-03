package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Error values reported by PlayWindowIndex.
var (
	ErrInvalidSpan   = errors.New("invalid span")
	ErrSpanExists    = errors.New("span already exists")
	ErrSpanOverlap   = errors.New("span overlaps another span")
	ErrSpanLimit     = errors.New("span limit reached")
	ErrInvalidRange  = errors.New("invalid tick range")
	ErrTickBackwards = errors.New("tick moves backwards")
	ErrWindowSize    = errors.New("window size outside the allowed range")
	ErrBadSnapshot   = errors.New("malformed snapshot")
)

// WindowConfig carries the hard limits of the window index.
type WindowConfig struct {
	MaxSpans       int
	BackTicks      int64
	AheadTicks     int64
	MaxWindowTicks int64
}

// Span is one registered tick range. The range is left closed and right open:
// a span covers StartTick but not EndTick.
type Span struct {
	ID        string
	StartTick int64
	EndTick   int64
	Break     bool
	SlidOut   bool
}

// Window describes the playback window around the current tick.
type Window struct {
	CurrentTick int64
	BackTicks   int64
	AheadTicks  int64
	FirstTick   int64
	LastTick    int64
	Gen         int
	Retained    int
}

// PlayWindowIndex owns registered spans and the sliding playback window.
type PlayWindowIndex struct {
	cfg WindowConfig

	mu          sync.Mutex
	currentTick int64
	backTicks   int64
	aheadTicks  int64
	generation  int
	spans       map[string]Span
}

// NewPlayWindowIndex builds an empty index with the given limits.
func NewPlayWindowIndex(cfg WindowConfig) *PlayWindowIndex {
	return &PlayWindowIndex{
		cfg:        cfg,
		backTicks:  cfg.BackTicks,
		aheadTicks: cfg.AheadTicks,
		spans:      make(map[string]Span),
	}
}

// Config returns the limits the index was built with.
func (p *PlayWindowIndex) Config() WindowConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// Register adds one span with a half-open tick range.
func (p *PlayWindowIndex) Register(spanID string, startTick, endTick int64, breakPoint bool) (Span, error) {
	if strings.TrimSpace(spanID) == "" {
		return Span{}, ErrInvalidSpan
	}
	if startTick < 0 || endTick <= startTick {
		return Span{}, ErrInvalidRange
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.spans[spanID]; ok {
		return Span{}, ErrSpanExists
	}
	if p.cfg.MaxSpans < 0 || len(p.spans) >= p.cfg.MaxSpans {
		return Span{}, ErrSpanLimit
	}

	firstTick, _ := p.boundsLocked()
	slidOut := endTick < firstTick
	// Only spans that are still retained participate in the overlap
	// constraint. Trimmed ranges are not present, so their old ticks are free
	// for a new span.
	if !slidOut {
		for _, other := range p.spans {
			if other.SlidOut {
				continue
			}
			if startTick < other.EndTick && other.StartTick < endTick {
				return Span{}, ErrSpanOverlap
			}
		}
	}

	span := Span{
		ID:        spanID,
		StartTick: startTick,
		EndTick:   endTick,
		Break:     breakPoint,
		SlidOut:   slidOut,
	}
	p.spans[spanID] = span
	return span, nil
}

// Advance moves the playback tick forward and slides the window.
func (p *PlayWindowIndex) Advance(tick int64) (Window, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if tick < p.currentTick {
		return Window{}, ErrTickBackwards
	}
	if tick == p.currentTick {
		return p.windowLocked(), nil
	}

	p.currentTick = tick
	p.generation++
	firstTick, _ := p.boundsLocked()
	p.markSlidOutLocked(firstTick)
	return p.windowLocked(), nil
}

// Lookup returns the span covering the given tick, if it is inside the window.
func (p *PlayWindowIndex) Lookup(tick int64) (Span, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	firstTick, lastTick := p.boundsLocked()
	for _, candidate := range p.spans {
		if candidate.SlidOut {
			continue
		}
		if tick < candidate.StartTick || tick >= candidate.EndTick {
			continue
		}
		if candidate.StartTick <= lastTick && candidate.EndTick >= firstTick {
			return candidate, true
		}
	}
	return Span{}, false
}

// Window reports the current window bounds and generation.
func (p *PlayWindowIndex) Window() Window {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.windowLocked()
}

// Trim removes every slid out span and returns the removed count.
func (p *PlayWindowIndex) Trim() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	firstTick, _ := p.boundsLocked()
	p.markSlidOutLocked(firstTick)

	removed := 0
	for id, span := range p.spans {
		if span.SlidOut {
			delete(p.spans, id)
			removed++
		}
	}
	return removed
}

// SetWindowSize changes the retained range before and after the current tick.
func (p *PlayWindowIndex) SetWindowSize(backTicks, aheadTicks int64) (Window, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.validWindowSizeLocked(backTicks, aheadTicks) {
		return Window{}, ErrWindowSize
	}

	p.backTicks = backTicks
	p.aheadTicks = aheadTicks
	p.generation++
	firstTick, _ := p.boundsLocked()
	p.markSlidOutLocked(firstTick)
	return p.windowLocked(), nil
}

// Reset returns the window to tick zero and starts a new window generation.
func (p *PlayWindowIndex) Reset() Window {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.currentTick = 0
	p.generation++
	// Slid-out is a one-way state. Reset intentionally leaves it untouched so
	// earlier spans cannot be revived by a later widen or reset.
	return p.windowLocked()
}

// SpanOf returns one registered span by identifier.
func (p *PlayWindowIndex) SpanOf(spanID string) (Span, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	span, ok := p.spans[spanID]
	return span, ok
}

// Spans lists every registered span ordered by start tick.
func (p *PlayWindowIndex) Spans() []Span {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sortedSpansLocked()
}

type snapshotData struct {
	Version     int    `json:"version"`
	CurrentTick int64  `json:"current_tick"`
	BackTicks   int64  `json:"back_ticks"`
	AheadTicks  int64  `json:"ahead_ticks"`
	Generation  int    `json:"generation"`
	Spans       []Span `json:"spans"`
}

// Snapshot exports the window and every registered span.
func (p *PlayWindowIndex) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	data, err := json.Marshal(snapshotData{
		Version:     1,
		CurrentTick: p.currentTick,
		BackTicks:   p.backTicks,
		AheadTicks:  p.aheadTicks,
		Generation:  p.generation,
		Spans:       p.sortedSpansLocked(),
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the index content from a snapshot.
func (p *PlayWindowIndex) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Version != 1 {
		return ErrBadSnapshot
	}
	if snapshot.CurrentTick < 0 || snapshot.Generation < 0 ||
		!p.validWindowSizeLocked(snapshot.BackTicks, snapshot.AheadTicks) {
		return ErrBadSnapshot
	}
	if p.cfg.MaxSpans < 0 || len(snapshot.Spans) > p.cfg.MaxSpans {
		return ErrBadSnapshot
	}

	next := make(map[string]Span, len(snapshot.Spans))
	for _, span := range snapshot.Spans {
		if strings.TrimSpace(span.ID) == "" || span.StartTick < 0 || span.EndTick <= span.StartTick {
			return ErrBadSnapshot
		}
		if _, ok := next[span.ID]; ok {
			return ErrBadSnapshot
		}
		next[span.ID] = span
	}

	firstTick := snapshot.CurrentTick - snapshot.BackTicks
	if firstTick < 0 {
		firstTick = 0
	}
	for _, span := range next {
		if span.SlidOut {
			continue
		}
		if span.EndTick < firstTick {
			return ErrBadSnapshot
		}
		for _, other := range next {
			if other.ID == span.ID || other.SlidOut {
				continue
			}
			if span.StartTick < other.EndTick && other.StartTick < span.EndTick {
				return ErrBadSnapshot
			}
		}
	}

	p.currentTick = snapshot.CurrentTick
	p.backTicks = snapshot.BackTicks
	p.aheadTicks = snapshot.AheadTicks
	p.generation = snapshot.Generation
	p.spans = next
	return nil
}

func (p *PlayWindowIndex) boundsLocked() (int64, int64) {
	backTicks := p.backTicks
	if backTicks < 0 {
		backTicks = 0
	}
	aheadTicks := p.aheadTicks
	if aheadTicks < 0 {
		aheadTicks = 0
	}

	firstTick := p.currentTick - backTicks
	if firstTick < 0 {
		firstTick = 0
	}

	lastTick := p.currentTick
	if aheadTicks > 0 {
		const maxInt64 = int64(^uint64(0) >> 1)
		if lastTick > maxInt64-aheadTicks {
			lastTick = maxInt64
		} else {
			lastTick += aheadTicks
		}
	}
	return firstTick, lastTick
}

func (p *PlayWindowIndex) markSlidOutLocked(firstTick int64) {
	for id, span := range p.spans {
		if span.SlidOut || span.EndTick >= firstTick {
			continue
		}
		span.SlidOut = true
		p.spans[id] = span
	}
}

func (p *PlayWindowIndex) windowLocked() Window {
	firstTick, lastTick := p.boundsLocked()
	retained := 0
	for _, span := range p.spans {
		if !span.SlidOut && span.StartTick <= lastTick && span.EndTick >= firstTick {
			retained++
		}
	}
	return Window{
		CurrentTick: p.currentTick,
		BackTicks:   p.backTicks,
		AheadTicks:  p.aheadTicks,
		FirstTick:   firstTick,
		LastTick:    lastTick,
		Gen:         p.generation,
		Retained:    retained,
	}
}

func (p *PlayWindowIndex) validWindowSizeLocked(backTicks, aheadTicks int64) bool {
	if backTicks < 0 || aheadTicks < 0 {
		return false
	}
	maxWindowTicks := p.cfg.MaxWindowTicks
	if maxWindowTicks < 0 || backTicks > maxWindowTicks || aheadTicks > maxWindowTicks {
		return false
	}
	return backTicks <= maxWindowTicks-aheadTicks
}

func (p *PlayWindowIndex) sortedSpansLocked() []Span {
	spans := make([]Span, 0, len(p.spans))
	for _, span := range p.spans {
		spans = append(spans, span)
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].StartTick != spans[j].StartTick {
			return spans[i].StartTick < spans[j].StartTick
		}
		if spans[i].EndTick != spans[j].EndTick {
			return spans[i].EndTick < spans[j].EndTick
		}
		return spans[i].ID < spans[j].ID
	})
	return spans
}
