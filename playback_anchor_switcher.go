package task

import (
	"errors"
)

var errNotImplemented = errors.New("not implemented")

// Configuration, anchor generation and pre-roll errors.
var (
	ErrBadConfig         = errors.New("invalid anchor config")
	ErrInvalidPosition   = errors.New("invalid playback position")
	ErrNoAnchor          = errors.New("no active anchor")
	ErrStaleGeneration   = errors.New("stale anchor generation")
	ErrNonMonotonic      = errors.New("non monotonic timestamp")
	ErrPreRollIncomplete = errors.New("pre-roll incomplete")
	ErrPreRollComplete   = errors.New("pre-roll already complete")
	ErrAnchorLocked      = errors.New("anchor already locked")
	ErrTickOrder         = errors.New("tick must increase")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// Anchor states.
const (
	AnchorPreRoll = "preroll"
	AnchorPrimed  = "primed"
	AnchorLocked  = "locked"
)

// AnchorConfig carries the fixed pre-roll length.
type AnchorConfig struct {
	PreRollFrames int
}

// Anchor is one playback anchor generation.
type Anchor struct {
	Gen           uint64
	Target        int64
	Tick          int64
	PreRollLeft   int
	State         string
	LastTimestamp int64
}

type anchorSnapshot struct {
	Config       AnchorConfig
	Tick         int64
	Current      Anchor
	HasCurrent   bool
	PresentedPos int64
	HasPresented bool
}

// PlaybackAnchorSwitcher re-anchors playback on seeks and discontinuities,
// gates presentation behind a fixed pre-roll and rejects stale generations.
type PlaybackAnchorSwitcher struct {
	cfg          AnchorConfig
	tick         int64
	lastTick     int64
	current      *Anchor
	presentedPos int64
	hasPresented bool
}

// NewPlaybackAnchorSwitcher builds an empty switcher with the given config.
func NewPlaybackAnchorSwitcher(cfg AnchorConfig) *PlaybackAnchorSwitcher {
	return &PlaybackAnchorSwitcher{cfg: cfg, lastTick: -1}
}

// Config returns the pre-roll configuration.
func (s *PlaybackAnchorSwitcher) Config() AnchorConfig {
	return s.cfg
}

// BeginTick advances the logical playback tick.
func (s *PlaybackAnchorSwitcher) BeginTick(tick int64) error {
	return errNotImplemented
}

// Tick returns the current logical tick.
func (s *PlaybackAnchorSwitcher) Tick() int64 {
	return 0
}

// SeekTo starts a new anchor generation at the given position.
func (s *PlaybackAnchorSwitcher) SeekTo(position int64) (Anchor, error) {
	return Anchor{}, errNotImplemented
}

// Discontinuity starts a new anchor generation for a timeline break.
func (s *PlaybackAnchorSwitcher) Discontinuity(position int64) (Anchor, error) {
	return Anchor{}, errNotImplemented
}

// Feed consumes one pre-roll frame of the given generation.
func (s *PlaybackAnchorSwitcher) Feed(gen uint64, timestamp int64) (Anchor, error) {
	return Anchor{}, errNotImplemented
}

// Commit locks the anchor once the whole pre-roll has been consumed.
func (s *PlaybackAnchorSwitcher) Commit(gen uint64) (Anchor, error) {
	return Anchor{}, errNotImplemented
}

// Current returns the newest anchor generation.
func (s *PlaybackAnchorSwitcher) Current() (Anchor, bool) {
	return Anchor{}, false
}

// Presented returns the position that is actually presented to output.
func (s *PlaybackAnchorSwitcher) Presented() (int64, bool) {
	return 0, false
}

// Generation returns the current anchor generation number.
func (s *PlaybackAnchorSwitcher) Generation() uint64 {
	return 0
}

// Snapshot exports config, tick, current anchor and presented position.
func (s *PlaybackAnchorSwitcher) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (s *PlaybackAnchorSwitcher) Restore(data []byte) error {
	return errNotImplemented
}
