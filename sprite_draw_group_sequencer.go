package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Error codes returned by the sprite draw group sequencer module.
var (
	ErrInvalidItem   = errors.New("invalid draw item")
	ErrItemExists    = errors.New("draw item already submitted")
	ErrFrameOrder    = errors.New("frame order violation")
	ErrGroupBudget   = errors.New("draw group budget exceeded")
	ErrInvalidBudget = errors.New("invalid group budget")
	ErrBadSnapshot   = errors.New("malformed group snapshot")
)

// Break reason codes.
const (
	BreakLayer        = "layer"
	BreakMaterial     = "material"
	BreakAtlasPage    = "atlas_page"
	BreakTransparency = "transparency_depth"
)

// DrawConfig carries the hard limits of the module.
type DrawConfig struct {
	MaxGroups int
}

// DrawItem is one submitted sprite of the current frame.
type DrawItem struct {
	ID        string
	Layer     int
	Material  int
	AtlasPage int
	Depth     int
	Alpha     int
	InsertSeq uint64
}

// SortKey is the deterministic ordering key of one draw item.
type SortKey struct {
	Layer     int
	Material  int
	AtlasPage int
	Seq       uint64
}

// DrawGroup is one merged draw group of the published table.
type DrawGroup struct {
	Layer     int
	Material  int
	AtlasPage int
	Items     []string
}

// BreakReason explains why one draw item starts a new group.
type BreakReason struct {
	Index  int
	ItemID string
	Reason string
}

// SpriteDrawGroupSequencer owns draw items, sort keys and the published group table.
type SpriteDrawGroupSequencer struct {
	cfg DrawConfig
	mu  sync.Mutex
}

// NewSpriteDrawGroupSequencer builds an empty module with the given limits.
func NewSpriteDrawGroupSequencer(cfg DrawConfig) *SpriteDrawGroupSequencer {
	return &SpriteDrawGroupSequencer{cfg: cfg}
}

// Config returns the limits the module was built with.
func (s *SpriteDrawGroupSequencer) Config() DrawConfig {
	return s.cfg
}

// BeginFrame opens a new frame and clears pending items.
func (s *SpriteDrawGroupSequencer) BeginFrame(frame int) error {
	return errNotImplemented
}

// Frame returns the current frame number.
func (s *SpriteDrawGroupSequencer) Frame() int {
	return 0
}

// Submit adds one draw item to the current frame and returns its insert sequence.
func (s *SpriteDrawGroupSequencer) Submit(item DrawItem) (uint64, error) {
	return 0, errNotImplemented
}

// SortKey returns the deterministic ordering key of one item.
func (s *SpriteDrawGroupSequencer) SortKey(item DrawItem) SortKey {
	return SortKey{}
}

// SetBudget replaces the per-frame draw group budget.
func (s *SpriteDrawGroupSequencer) SetBudget(maxGroups int) error {
	return errNotImplemented
}

// BuildGroups sorts the pending items of the current frame and merges them.
func (s *SpriteDrawGroupSequencer) BuildGroups() ([]DrawGroup, error) {
	return nil, errNotImplemented
}

// Publish builds the current frame and stores the group table.
func (s *SpriteDrawGroupSequencer) Publish() ([]DrawGroup, error) {
	return nil, errNotImplemented
}

// Groups returns the published group table.
func (s *SpriteDrawGroupSequencer) Groups() []DrawGroup {
	return nil
}

// ExplainBreak returns the break reasons of the last successful build.
func (s *SpriteDrawGroupSequencer) ExplainBreak() []BreakReason {
	return nil
}

// Snapshot exports frame, pending items, published groups and the budget.
func (s *SpriteDrawGroupSequencer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (s *SpriteDrawGroupSequencer) Restore(data []byte) error {
	return errNotImplemented
}
