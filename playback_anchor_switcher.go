package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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
	mu           sync.Mutex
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

func validAnchorConfig(cfg AnchorConfig) bool {
	return cfg.PreRollFrames > 0
}

// Config returns the pre-roll configuration.
func (s *PlaybackAnchorSwitcher) Config() AnchorConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// BeginTick advances the logical playback tick.
func (s *PlaybackAnchorSwitcher) BeginTick(tick int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tick <= s.lastTick {
		return ErrTickOrder
	}
	s.lastTick = tick
	s.tick = tick
	return nil
}

// Tick returns the current logical tick.
func (s *PlaybackAnchorSwitcher) Tick() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tick
}

func (s *PlaybackAnchorSwitcher) startAnchorLocked(position int64) (Anchor, error) {
	if position < 0 {
		return Anchor{}, ErrInvalidPosition
	}
	if !validAnchorConfig(s.cfg) {
		return Anchor{}, ErrBadConfig
	}

	generation := uint64(1)
	if s.current != nil {
		generation = s.current.Gen + 1
	}

	anchor := Anchor{
		Gen:         generation,
		Target:      position,
		Tick:        s.tick,
		PreRollLeft: s.cfg.PreRollFrames,
		State:       AnchorPreRoll,
	}
	s.current = &anchor
	return anchor, nil
}

// SeekTo starts a new anchor generation at the given position.
func (s *PlaybackAnchorSwitcher) SeekTo(position int64) (Anchor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.startAnchorLocked(position)
}

// Discontinuity starts a new anchor generation for a timeline break.
func (s *PlaybackAnchorSwitcher) Discontinuity(position int64) (Anchor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.startAnchorLocked(position)
}

// Feed consumes one pre-roll frame of the given generation.
func (s *PlaybackAnchorSwitcher) Feed(gen uint64, timestamp int64) (Anchor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.current == nil {
		return Anchor{}, ErrNoAnchor
	}

	anchor := *s.current
	if gen != anchor.Gen {
		return Anchor{}, ErrStaleGeneration
	}

	switch anchor.State {
	case AnchorLocked:
		return Anchor{}, ErrAnchorLocked
	case AnchorPrimed:
		return Anchor{}, ErrPreRollComplete
	case AnchorPreRoll:
		if anchor.PreRollLeft <= 0 || anchor.PreRollLeft > s.cfg.PreRollFrames {
			return Anchor{}, ErrBadSnapshot
		}

		framesFed := s.cfg.PreRollFrames - anchor.PreRollLeft
		if framesFed > 0 && timestamp <= anchor.LastTimestamp {
			return Anchor{}, ErrNonMonotonic
		}

		anchor.LastTimestamp = timestamp
		anchor.PreRollLeft--
		if anchor.PreRollLeft == 0 {
			anchor.State = AnchorPrimed
		}
		s.current = &anchor
		return anchor, nil
	default:
		return Anchor{}, ErrBadSnapshot
	}
}

// Commit locks the anchor once the whole pre-roll has been consumed.
func (s *PlaybackAnchorSwitcher) Commit(gen uint64) (Anchor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.current == nil {
		return Anchor{}, ErrNoAnchor
	}

	anchor := *s.current
	if gen != anchor.Gen {
		return Anchor{}, ErrStaleGeneration
	}

	switch anchor.State {
	case AnchorLocked:
		return anchor, nil
	case AnchorPrimed:
		anchor.State = AnchorLocked
		s.current = &anchor
		s.presentedPos = anchor.Target
		s.hasPresented = true
		return anchor, nil
	case AnchorPreRoll:
		return Anchor{}, ErrPreRollIncomplete
	default:
		return Anchor{}, ErrBadSnapshot
	}
}

// Current returns the newest anchor generation.
func (s *PlaybackAnchorSwitcher) Current() (Anchor, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return Anchor{}, false
	}
	return *s.current, true
}

// Presented returns the position that is actually presented to output.
func (s *PlaybackAnchorSwitcher) Presented() (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.presentedPos, s.hasPresented
}

// Generation returns the current anchor generation number.
func (s *PlaybackAnchorSwitcher) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return 0
	}
	return s.current.Gen
}

// Snapshot exports config, tick, current anchor and presented position.
func (s *PlaybackAnchorSwitcher) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot := anchorSnapshot{
		Config:       s.cfg,
		Tick:         s.tick,
		HasCurrent:   s.current != nil,
		PresentedPos: s.presentedPos,
		HasPresented: s.hasPresented,
	}
	if s.current != nil {
		snapshot.Current = *s.current
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

func validateSnapshot(snapshot anchorSnapshot) error {
	if !validAnchorConfig(snapshot.Config) || snapshot.Tick < 0 {
		return ErrBadSnapshot
	}
	if snapshot.HasPresented && snapshot.PresentedPos < 0 {
		return ErrBadSnapshot
	}
	if !snapshot.HasCurrent {
		if snapshot.HasPresented || snapshot.Current != (Anchor{}) {
			return ErrBadSnapshot
		}
		return nil
	}

	anchor := snapshot.Current
	if anchor.Gen == 0 || anchor.Target < 0 || anchor.Tick < 0 {
		return ErrBadSnapshot
	}
	if anchor.PreRollLeft < 0 || anchor.PreRollLeft > snapshot.Config.PreRollFrames {
		return ErrBadSnapshot
	}

	switch anchor.State {
	case AnchorPreRoll:
		if anchor.PreRollLeft == 0 {
			return ErrBadSnapshot
		}
	case AnchorPrimed:
		if anchor.PreRollLeft != 0 {
			return ErrBadSnapshot
		}
	case AnchorLocked:
		if anchor.PreRollLeft != 0 || !snapshot.HasPresented {
			return ErrBadSnapshot
		}
		if snapshot.PresentedPos != anchor.Target {
			return ErrBadSnapshot
		}
	default:
		return ErrBadSnapshot
	}

	return nil
}

// Restore loads a snapshot atomically.
func (s *PlaybackAnchorSwitcher) Restore(data []byte) error {
	var snapshot anchorSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.cfg = snapshot.Config
	s.tick = snapshot.Tick
	s.lastTick = snapshot.Tick
	s.presentedPos = snapshot.PresentedPos
	s.hasPresented = snapshot.HasPresented

	if snapshot.HasCurrent {
		anchor := snapshot.Current
		s.current = &anchor
	} else {
		s.current = nil
	}
	return nil
}
