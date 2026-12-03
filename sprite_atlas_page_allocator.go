package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

// slot is one cell of a page; its size class binding is permanent once set.
type slot struct {
	sizeClass string
	entryID   string
}

// page is one atlas page with a fixed slot grid.
type page struct {
	id     int
	sealed bool
	slots  []slot
}

// SpriteAtlasPageAllocator owns atlas pages, slots and frame entries.
type SpriteAtlasPageAllocator struct {
	cfg       AtlasConfig
	mu        sync.Mutex
	frame     int
	pages     []*page
	entries   map[string]AtlasEntry
	compacted map[int]bool
}

// NewSpriteAtlasPageAllocator builds an empty allocator with the given limits.
func NewSpriteAtlasPageAllocator(cfg AtlasConfig) (*SpriteAtlasPageAllocator, error) {
	if cfg.MaxPages <= 0 || cfg.SlotsPerPage <= 0 || cfg.GridColumns <= 0 ||
		cfg.MaxCompactionsPerFrame <= 0 || cfg.GridColumns > cfg.SlotsPerPage ||
		cfg.RetentionFrames < 0 {
		return nil, ErrInvalidConfig
	}
	return &SpriteAtlasPageAllocator{
		cfg:       cfg,
		entries:   make(map[string]AtlasEntry),
		compacted: make(map[int]bool),
	}, nil
}

// Config returns the limits the allocator was built with.
func (a *SpriteAtlasPageAllocator) Config() AtlasConfig {
	return a.cfg
}

// CurrentFrame returns the logical frame number.
func (a *SpriteAtlasPageAllocator) CurrentFrame() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frame
}

// BeginFrame advances the logical frame number.
func (a *SpriteAtlasPageAllocator) BeginFrame(frame int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if frame <= a.frame {
		return ErrFrameOrder
	}
	a.frame = frame
	a.compacted = make(map[int]bool)
	return nil
}

// uvForSlot derives the stable UV rectangle of one slot from the grid shape.
func (a *SpriteAtlasPageAllocator) uvForSlot(slotIdx int) Rect {
	cols := a.cfg.GridColumns
	rows := (a.cfg.SlotsPerPage + cols - 1) / cols
	col := slotIdx % cols
	row := slotIdx / cols
	w := 1.0 / float64(cols)
	h := 1.0 / float64(rows)
	return Rect{
		U0: float64(col) * w,
		V0: float64(row) * h,
		U1: float64(col+1) * w,
		V1: float64(row+1) * h,
	}
}

// Acquire places one entry into a page slot of its size class.
func (a *SpriteAtlasPageAllocator) Acquire(entryID, sizeClass string) (AtlasEntry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if strings.TrimSpace(entryID) == "" || strings.TrimSpace(sizeClass) == "" {
		return AtlasEntry{}, ErrInvalidEntry
	}
	if _, ok := a.entries[entryID]; ok {
		return AtlasEntry{}, ErrEntryExists
	}
	for _, p := range a.pages {
		if p.sealed {
			continue
		}
		idx := -1
		for i, s := range p.slots {
			if s.entryID == "" && s.sizeClass == sizeClass {
				idx = i
				break
			}
		}
		if idx == -1 {
			for i, s := range p.slots {
				if s.entryID == "" && s.sizeClass == "" {
					idx = i
					break
				}
			}
		}
		if idx >= 0 {
			return a.placeLocked(p, idx, entryID, sizeClass), nil
		}
	}
	if len(a.pages) >= a.cfg.MaxPages {
		return AtlasEntry{}, ErrPageLimit
	}
	p := &page{id: len(a.pages), slots: make([]slot, a.cfg.SlotsPerPage)}
	a.pages = append(a.pages, p)
	return a.placeLocked(p, 0, entryID, sizeClass), nil
}

func (a *SpriteAtlasPageAllocator) placeLocked(p *page, slotIdx int, entryID, sizeClass string) AtlasEntry {
	p.slots[slotIdx].sizeClass = sizeClass
	p.slots[slotIdx].entryID = entryID
	entry := AtlasEntry{
		ID:            entryID,
		SizeClass:     sizeClass,
		PageID:        p.id,
		Slot:          slotIdx,
		UV:            a.uvForSlot(slotIdx),
		LastUsedFrame: a.frame,
	}
	a.entries[entryID] = entry
	return entry
}

// Touch marks one live entry as used on the current frame.
func (a *SpriteAtlasPageAllocator) Touch(entryID string) (AtlasEntry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.entries[entryID]
	if !ok {
		return AtlasEntry{}, ErrEntryNotFound
	}
	if entry.Released {
		return AtlasEntry{}, ErrEntryReleased
	}
	entry.LastUsedFrame = a.frame
	a.entries[entryID] = entry
	return entry, nil
}

// Pin raises the pin count of one live entry.
func (a *SpriteAtlasPageAllocator) Pin(entryID string) (AtlasEntry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.entries[entryID]
	if !ok {
		return AtlasEntry{}, ErrEntryNotFound
	}
	if entry.Released {
		return AtlasEntry{}, ErrEntryReleased
	}
	entry.PinCount++
	a.entries[entryID] = entry
	return entry, nil
}

// Unpin lowers the pin count of one entry.
func (a *SpriteAtlasPageAllocator) Unpin(entryID string) (AtlasEntry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.entries[entryID]
	if !ok {
		return AtlasEntry{}, ErrEntryNotFound
	}
	if entry.PinCount == 0 {
		return AtlasEntry{}, ErrPinUnderflow
	}
	entry.PinCount--
	a.entries[entryID] = entry
	return entry, nil
}

// Release marks one entry as released on the current frame.
func (a *SpriteAtlasPageAllocator) Release(entryID string) (AtlasEntry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.entries[entryID]
	if !ok {
		return AtlasEntry{}, ErrEntryNotFound
	}
	if entry.Released {
		return entry, nil
	}
	entry.Released = true
	entry.ReleasedAtFrame = a.frame
	entry.LastUsedFrame = a.frame
	a.entries[entryID] = entry
	return entry, nil
}

// CompactPage reclaims aged released entries from one page.
func (a *SpriteAtlasPageAllocator) CompactPage(pageID int) (CompactReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if pageID < 0 || pageID >= len(a.pages) {
		return CompactReport{}, ErrPageNotFound
	}
	p := a.pages[pageID]
	for _, s := range p.slots {
		if s.entryID == "" {
			continue
		}
		if a.entries[s.entryID].PinCount > 0 {
			return CompactReport{}, ErrPagePinned
		}
	}
	if a.compacted[pageID] || len(a.compacted) >= a.cfg.MaxCompactionsPerFrame {
		return CompactReport{}, ErrCompactBudget
	}
	a.compacted[pageID] = true

	type victim struct {
		slot int
		id   string
	}
	var victims []victim
	for i, s := range p.slots {
		if s.entryID == "" {
			continue
		}
		entry := a.entries[s.entryID]
		if entry.Released && a.frame-entry.LastUsedFrame > a.cfg.RetentionFrames {
			victims = append(victims, victim{slot: i, id: s.entryID})
		}
	}
	sort.Slice(victims, func(i, j int) bool { return victims[i].slot < victims[j].slot })
	report := CompactReport{PageID: pageID, Reclaimed: []string{}}
	for _, v := range victims {
		delete(a.entries, v.id)
		p.slots[v.slot].entryID = ""
		report.Reclaimed = append(report.Reclaimed, v.id)
	}
	for _, s := range p.slots {
		if s.entryID != "" {
			report.Remaining++
		}
	}
	if report.Remaining == 0 {
		p.sealed = true
	}
	report.Sealed = p.sealed
	return report, nil
}

// Stats returns the slot usage of one page.
func (a *SpriteAtlasPageAllocator) Stats(pageID int) (PageStats, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if pageID < 0 || pageID >= len(a.pages) {
		return PageStats{}, false
	}
	p := a.pages[pageID]
	stats := PageStats{PageID: pageID, TotalSlots: a.cfg.SlotsPerPage, Sealed: p.sealed}
	for _, s := range p.slots {
		if s.entryID == "" {
			continue
		}
		stats.UsedSlots++
		if a.entries[s.entryID].PinCount > 0 {
			stats.PinnedSlots++
		}
	}
	stats.FreeSlots = stats.TotalSlots - stats.UsedSlots
	return stats, true
}

// ResolveUV returns the stable UV rectangle of one live entry.
func (a *SpriteAtlasPageAllocator) ResolveUV(entryID string) (Rect, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.entries[entryID]
	if !ok || entry.Released {
		return Rect{}, false
	}
	return entry.UV, true
}

// EntriesOnPage lists the live entry identifiers of one page by slot.
func (a *SpriteAtlasPageAllocator) EntriesOnPage(pageID int) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if pageID < 0 || pageID >= len(a.pages) {
		return nil
	}
	var ids []string
	for _, s := range a.pages[pageID].slots {
		if s.entryID == "" {
			continue
		}
		if entry := a.entries[s.entryID]; !entry.Released {
			ids = append(ids, s.entryID)
		}
	}
	return ids
}

type snapshotPayload struct {
	Version int
	Frame   int
	Pages   []snapshotPage
	Entries []AtlasEntry
}

type snapshotPage struct {
	ID     int
	Sealed bool
	Slots  []snapshotSlot
}

type snapshotSlot struct {
	SizeClass string
	EntryID   string
}

// Snapshot exports pages, slot bindings, entries and counters.
func (a *SpriteAtlasPageAllocator) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	payload := snapshotPayload{Version: 1, Frame: a.frame}
	for _, p := range a.pages {
		sp := snapshotPage{ID: p.id, Sealed: p.sealed, Slots: make([]snapshotSlot, len(p.slots))}
		for i, s := range p.slots {
			sp.Slots[i] = snapshotSlot{SizeClass: s.sizeClass, EntryID: s.entryID}
		}
		payload.Pages = append(payload.Pages, sp)
	}
	for _, entry := range a.entries {
		payload.Entries = append(payload.Entries, entry)
	}
	sort.Slice(payload.Entries, func(i, j int) bool { return payload.Entries[i].ID < payload.Entries[j].ID })
	return json.Marshal(payload)
}

// Restore loads a snapshot atomically.
func (a *SpriteAtlasPageAllocator) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != 1 || payload.Frame < 0 || len(payload.Pages) > a.cfg.MaxPages {
		return ErrBadSnapshot
	}
	pages := make([]*page, len(payload.Pages))
	entries := make(map[string]AtlasEntry, len(payload.Entries))
	for i, sp := range payload.Pages {
		if sp.ID != i || len(sp.Slots) != a.cfg.SlotsPerPage {
			return ErrBadSnapshot
		}
		p := &page{id: sp.ID, sealed: sp.Sealed, slots: make([]slot, len(sp.Slots))}
		for j, ss := range sp.Slots {
			if ss.EntryID == "" {
				if ss.SizeClass != "" {
					p.slots[j] = slot{sizeClass: ss.SizeClass}
				}
				continue
			}
			if ss.SizeClass == "" {
				return ErrBadSnapshot
			}
			p.slots[j] = slot{sizeClass: ss.SizeClass, entryID: ss.EntryID}
		}
		pages[i] = p
	}
	for _, entry := range payload.Entries {
		if entry.ID == "" || entry.SizeClass == "" || entry.PinCount < 0 {
			return ErrBadSnapshot
		}
		if _, dup := entries[entry.ID]; dup {
			return ErrBadSnapshot
		}
		if entry.PageID < 0 || entry.PageID >= len(pages) ||
			entry.Slot < 0 || entry.Slot >= a.cfg.SlotsPerPage {
			return ErrBadSnapshot
		}
		s := pages[entry.PageID].slots[entry.Slot]
		if s.entryID != entry.ID || s.sizeClass != entry.SizeClass {
			return ErrBadSnapshot
		}
		if entry.UV != a.uvForSlot(entry.Slot) {
			return ErrBadSnapshot
		}
		entries[entry.ID] = entry
	}
	for _, p := range pages {
		for _, s := range p.slots {
			if s.entryID == "" {
				continue
			}
			entry, ok := entries[s.entryID]
			if !ok || entry.PageID != p.id {
				return ErrBadSnapshot
			}
		}
	}
	a.frame = payload.Frame
	a.pages = pages
	a.entries = entries
	a.compacted = make(map[int]bool)
	return nil
}
