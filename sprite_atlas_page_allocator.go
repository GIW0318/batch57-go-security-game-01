package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidConfig = errors.New("invalid atlas config")
	ErrInvalidEntry  = errors.New("invalid atlas entry")
	ErrEntryExists   = errors.New("atlas entry already exists")
	ErrEntryNotFound = errors.New("atlas entry not found")
	ErrEntryReleased = errors.New("atlas entry already released")
	ErrPageLimit     = errors.New("atlas page limit reached")
	ErrPageNotFound  = errors.New("atlas page not found")
	ErrPagePinned    = errors.New("atlas page has pinned entries")
	ErrPinUnderflow  = errors.New("atlas pin count underflow")
	ErrFrameOrder    = errors.New("atlas frame number must increase")
	ErrCompactBudget = errors.New("frame compaction budget exhausted")
	ErrBadSnapshot   = errors.New("malformed atlas snapshot")
)

// AtlasConfig carries the hard limits of one atlas.
type AtlasConfig struct {
	MaxPages               int
	SlotsPerPage           int
	GridColumns            int
	RetentionFrames        int
	MaxCompactionsPerFrame int
}

// Rect is the normalized UV rectangle of one frame inside its page.
type Rect struct {
	U0 float64
	V0 float64
	U1 float64
	V1 float64
}

// AtlasEntry is one frame entry living in a page slot.
type AtlasEntry struct {
	ID              string
	SizeClass       string
	PageID          int
	Slot            int
	UV              Rect
	PinCount        int
	LastUsedFrame   int
	Released        bool
	ReleasedAtFrame int
}

// PageStats reports the slot usage of one page.
type PageStats struct {
	PageID      int
	TotalSlots  int
	UsedSlots   int
	FreeSlots   int
	PinnedSlots int
	Sealed      bool
}

// CompactReport is the result of one page compaction.
type CompactReport struct {
	PageID    int
	Reclaimed []string
	Remaining int
	Sealed    bool
}

// SpriteAtlasPageAllocator owns atlas pages, slots and frame entries.
type SpriteAtlasPageAllocator struct {
	cfg AtlasConfig
	mu  sync.Mutex
}

// NewSpriteAtlasPageAllocator builds an empty allocator with the given limits.
func NewSpriteAtlasPageAllocator(cfg AtlasConfig) (*SpriteAtlasPageAllocator, error) {
	return nil, errNotImplemented
}

// Config returns the limits the allocator was built with.
func (a *SpriteAtlasPageAllocator) Config() AtlasConfig {
	return AtlasConfig{}
}

// CurrentFrame returns the logical frame number.
func (a *SpriteAtlasPageAllocator) CurrentFrame() int {
	return 0
}

// BeginFrame advances the logical frame number.
func (a *SpriteAtlasPageAllocator) BeginFrame(frame int) error {
	return errNotImplemented
}

// Acquire places one entry into a page slot of its size class.
func (a *SpriteAtlasPageAllocator) Acquire(entryID, sizeClass string) (AtlasEntry, error) {
	return AtlasEntry{}, errNotImplemented
}

// Touch marks one live entry as used on the current frame.
func (a *SpriteAtlasPageAllocator) Touch(entryID string) (AtlasEntry, error) {
	return AtlasEntry{}, errNotImplemented
}

// Pin raises the pin count of one live entry.
func (a *SpriteAtlasPageAllocator) Pin(entryID string) (AtlasEntry, error) {
	return AtlasEntry{}, errNotImplemented
}

// Unpin lowers the pin count of one entry.
func (a *SpriteAtlasPageAllocator) Unpin(entryID string) (AtlasEntry, error) {
	return AtlasEntry{}, errNotImplemented
}

// Release marks one entry as released on the current frame.
func (a *SpriteAtlasPageAllocator) Release(entryID string) (AtlasEntry, error) {
	return AtlasEntry{}, errNotImplemented
}

// CompactPage reclaims aged released entries from one page.
func (a *SpriteAtlasPageAllocator) CompactPage(pageID int) (CompactReport, error) {
	return CompactReport{}, errNotImplemented
}

// Stats returns the slot usage of one page.
func (a *SpriteAtlasPageAllocator) Stats(pageID int) (PageStats, bool) {
	return PageStats{}, false
}

// ResolveUV returns the stable UV rectangle of one live entry.
func (a *SpriteAtlasPageAllocator) ResolveUV(entryID string) (Rect, bool) {
	return Rect{}, false
}

// EntriesOnPage lists the live entry identifiers of one page by slot.
func (a *SpriteAtlasPageAllocator) EntriesOnPage(pageID int) []string {
	return nil
}

// Snapshot exports pages, slot bindings, entries and counters.
func (a *SpriteAtlasPageAllocator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (a *SpriteAtlasPageAllocator) Restore(data []byte) error {
	return errNotImplemented
}
