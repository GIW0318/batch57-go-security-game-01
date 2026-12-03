package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	mu  sync.Mutex
}

// NewPlayWindowIndex builds an empty index with the given limits.
func NewPlayWindowIndex(cfg WindowConfig) *PlayWindowIndex {
	return &PlayWindowIndex{cfg: cfg}
}

// Config returns the limits the index was built with.
func (p *PlayWindowIndex) Config() WindowConfig {
	return WindowConfig{}
}

// Register adds one span with a half-open tick range.
func (p *PlayWindowIndex) Register(spanID string, startTick, endTick int64, breakPoint bool) (Span, error) {
	return Span{}, errNotImplemented
}

// Advance moves the playback tick forward and slides the window.
func (p *PlayWindowIndex) Advance(tick int64) (Window, error) {
	return Window{}, errNotImplemented
}

// Lookup returns the span covering the given tick, if it is inside the window.
func (p *PlayWindowIndex) Lookup(tick int64) (Span, bool) {
	return Span{}, false
}

// Window reports the current window bounds and generation.
func (p *PlayWindowIndex) Window() Window {
	return Window{}
}

// Trim removes every slid out span and returns the removed count.
func (p *PlayWindowIndex) Trim() int {
	return 0
}

// SetWindowSize changes the retained range before and after the current tick.
func (p *PlayWindowIndex) SetWindowSize(backTicks, aheadTicks int64) (Window, error) {
	return Window{}, errNotImplemented
}

// Reset returns the window to tick zero and starts a new window generation.
func (p *PlayWindowIndex) Reset() Window {
	return Window{}
}

// SpanOf returns one registered span by identifier.
func (p *PlayWindowIndex) SpanOf(spanID string) (Span, bool) {
	return Span{}, false
}

// Spans lists every registered span ordered by start tick.
func (p *PlayWindowIndex) Spans() []Span {
	return nil
}

// Snapshot exports the window and every registered span.
func (p *PlayWindowIndex) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the index content from a snapshot.
func (p *PlayWindowIndex) Restore(data []byte) error {
	return errNotImplemented
}
