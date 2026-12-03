package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch57-go-game-render-05/sprite-draw-group-sequencer"
	snapshotVersion = 1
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

	mu sync.Mutex

	// frame is the current frame number, starting at zero and only advancing.
	frame int
	// seqCounter is the monotonic insert-sequence counter shared across frames.
	seqCounter uint64
	// pending holds the current frame's submitted items keyed by item ID.
	pending map[string]DrawItem
	// published is the group table committed by the last successful Publish.
	published []DrawGroup
	// breaks is the break table committed together with published.
	breaks []BreakReason
}

// NewSpriteDrawGroupSequencer builds an empty module with the given limits.
func NewSpriteDrawGroupSequencer(cfg DrawConfig) *SpriteDrawGroupSequencer {
	return &SpriteDrawGroupSequencer{
		cfg:     cfg,
		pending: make(map[string]DrawItem),
	}
}

// Config returns the active limits; SetBudget updates the reported budget.
func (s *SpriteDrawGroupSequencer) Config() DrawConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// BeginFrame opens a new frame. Only strictly larger frame numbers are accepted;
// opening a frame clears pending items and break explanations while the last
// published group table is retained until the next successful publish.
func (s *SpriteDrawGroupSequencer) BeginFrame(frame int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if frame <= s.frame {
		return ErrFrameOrder
	}
	s.frame = frame
	s.pending = make(map[string]DrawItem)
	s.breaks = nil
	return nil
}

// Frame returns the current frame number.
func (s *SpriteDrawGroupSequencer) Frame() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.frame
}

// Submit adds one draw item to the current frame and returns its insert sequence.
// The sequence is allocated under the lock, unique for the whole sequencer and
// keeps monotonic across frames.
func (s *SpriteDrawGroupSequencer) Submit(item DrawItem) (uint64, error) {
	if err := validateDrawItem(item); err != nil {
		return 0, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.pending[item.ID]; exists {
		return 0, ErrItemExists
	}

	s.seqCounter++
	assignedSeq := s.seqCounter
	stored := item
	stored.InsertSeq = assignedSeq
	s.pending[item.ID] = stored
	return assignedSeq, nil
}

// SortKey returns the deterministic ordering key of one item: layer, material,
// atlas page and insert sequence compared field by field in ascending order.
func (s *SpriteDrawGroupSequencer) SortKey(item DrawItem) SortKey {
	return SortKey{
		Layer:     item.Layer,
		Material:  item.Material,
		AtlasPage: item.AtlasPage,
		Seq:       item.InsertSeq,
	}
}

// SetBudget replaces the per-frame draw group budget. Only positive values are
// accepted; the new budget applies to later publishes.
func (s *SpriteDrawGroupSequencer) SetBudget(maxGroups int) error {
	if maxGroups <= 0 {
		return ErrInvalidBudget
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.MaxGroups = maxGroups
	return nil
}

// BuildGroups deterministically sorts the pending items of the current frame
// and merges them into groups. It is a read-only build and does not commit.
func (s *SpriteDrawGroupSequencer) BuildGroups() ([]DrawGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	groups, _ := buildGroupsLocked(s.pending)
	return cloneDrawGroups(groups), nil
}

// Publish builds the current frame, enforces the group budget and atomically
// commits the group table together with its break explanations. A budget
// violation returns ErrGroupBudget and leaves the previous table intact.
func (s *SpriteDrawGroupSequencer) Publish() ([]DrawGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	groups, breaks := buildGroupsLocked(s.pending)
	if len(groups) > s.cfg.MaxGroups {
		return nil, ErrGroupBudget
	}

	s.published = cloneDrawGroups(groups)
	s.breaks = cloneBreakReasons(breaks)
	return cloneDrawGroups(s.published), nil
}

// Groups returns a copy of the published group table. Before the first
// successful publish it returns an empty non-nil slice.
func (s *SpriteDrawGroupSequencer) Groups() []DrawGroup {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneDrawGroups(s.published)
}

// ExplainBreak returns a copy of the break reasons from the last successful
// publish, in sorted item order.
func (s *SpriteDrawGroupSequencer) ExplainBreak() []BreakReason {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneBreakReasons(s.breaks)
}

// validateDrawItem enforces the per-item invariants. A whitespace-only ID is
// treated as empty.
func validateDrawItem(item DrawItem) error {
	if strings.TrimSpace(item.ID) == "" {
		return ErrInvalidItem
	}
	if item.Layer < 0 || item.Material < 0 || item.AtlasPage < 0 {
		return ErrInvalidItem
	}
	if item.Alpha < 0 || item.Alpha > 255 {
		return ErrInvalidItem
	}
	return nil
}

// sortKeyOf builds the ordering key carried by a stored item.
func sortKeyOf(item DrawItem) SortKey {
	return SortKey{
		Layer:     item.Layer,
		Material:  item.Material,
		AtlasPage: item.AtlasPage,
		Seq:       item.InsertSeq,
	}
}

// compareSortKeys compares keys field by field in ascending order.
func compareSortKeys(a, b SortKey) int {
	switch {
	case a.Layer < b.Layer:
		return -1
	case a.Layer > b.Layer:
		return 1
	case a.Material < b.Material:
		return -1
	case a.Material > b.Material:
		return 1
	case a.AtlasPage < b.AtlasPage:
		return -1
	case a.AtlasPage > b.AtlasPage:
		return 1
	case a.Seq < b.Seq:
		return -1
	case a.Seq > b.Seq:
		return 1
	default:
		return 0
	}
}

// buildGroupsLocked performs the deterministic sort and adjacent merge. It
// expects the caller to hold s.mu or to pass an isolated pending map.
func buildGroupsLocked(pending map[string]DrawItem) ([]DrawGroup, []BreakReason) {
	items := make([]DrawItem, 0, len(pending))
	for _, item := range pending {
		// Zero-alpha sprites are invisible: skip them without a group,
		// a break reason or budget consumption.
		if item.Alpha == 0 {
			continue
		}
		items = append(items, item)
	}

	sort.Slice(items, func(i, j int) bool {
		return compareSortKeys(sortKeyOf(items[i]), sortKeyOf(items[j])) < 0
	})

	groups := make([]DrawGroup, 0)
	breakReasons := make([]BreakReason, 0)

	for index, item := range items {
		if index == 0 {
			groups = append(groups, newDrawGroup(item))
			continue
		}

		previous := items[index-1]
		reason := adjacentBreakReason(previous, item)
		if reason == "" {
			groups[len(groups)-1].Items = append(groups[len(groups)-1].Items, item.ID)
			continue
		}

		breakReasons = append(breakReasons, BreakReason{
			Index:  index,
			ItemID: item.ID,
			Reason: reason,
		})
		groups = append(groups, newDrawGroup(item))
	}

	return groups, breakReasons
}

// newDrawGroup starts a group at the given item.
func newDrawGroup(item DrawItem) DrawGroup {
	return DrawGroup{
		Layer:     item.Layer,
		Material:  item.Material,
		AtlasPage: item.AtlasPage,
		Items:     []string{item.ID},
	}
}

// adjacentBreakReason reports why the sorted adjacent pair (previous, current)
// must be split. Key fields take precedence in sort-key order; only when all
// three match does the transparent depth inversion rule apply, and only to the
// current transparent item versus its immediate predecessor.
func adjacentBreakReason(previous, current DrawItem) string {
	if current.Layer != previous.Layer {
		return BreakLayer
	}
	if current.Material != previous.Material {
		return BreakMaterial
	}
	if current.AtlasPage != previous.AtlasPage {
		return BreakAtlasPage
	}
	if current.Alpha < 255 && current.Depth < previous.Depth {
		return BreakTransparency
	}
	return ""
}

// cloneDrawGroups returns a deep copy of the group table.
func cloneDrawGroups(groups []DrawGroup) []DrawGroup {
	cloned := make([]DrawGroup, len(groups))
	for index, group := range groups {
		cloned[index] = group
		cloned[index].Items = append([]string(nil), group.Items...)
	}
	return cloned
}

// cloneBreakReasons returns a copy of the break table.
func cloneBreakReasons(reasons []BreakReason) []BreakReason {
	cloned := make([]BreakReason, len(reasons))
	copy(cloned, reasons)
	return cloned
}

// snapshotEnvelope is the versioned, self-describing snapshot payload.
type snapshotEnvelope struct {
	Magic    string        `json:"magic"`
	Version  int           `json:"version"`
	Frame    int           `json:"frame"`
	SeqCount uint64        `json:"seq_count"`
	Budget   int           `json:"budget"`
	Pending  []DrawItem    `json:"pending"`
	Groups   []DrawGroup   `json:"groups"`
	Breaks   []BreakReason `json:"breaks"`
}

// Snapshot exports frame number, insert-sequence counter, pending items, the
// published group table, break explanations and the group budget.
func (s *SpriteDrawGroupSequencer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pending := make([]DrawItem, 0, len(s.pending))
	for _, item := range s.pending {
		pending = append(pending, item)
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].InsertSeq < pending[j].InsertSeq
	})

	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Frame:    s.frame,
		SeqCount: s.seqCounter,
		Budget:   s.cfg.MaxGroups,
		Pending:  pending,
		Groups:   cloneDrawGroups(s.published),
		Breaks:   cloneBreakReasons(s.breaks),
	}

	return json.Marshal(envelope)
}

// Restore loads a snapshot. The payload is fully decoded and validated before
// any state is touched, so a failure returns ErrBadSnapshot and preserves the
// current sequencer state.
func (s *SpriteDrawGroupSequencer) Restore(data []byte) error {
	envelope, err := decodeSnapshotEnvelope(data)
	if err != nil {
		return err
	}

	pending := make(map[string]DrawItem, len(envelope.Pending))
	for _, item := range envelope.Pending {
		pending[item.ID] = item
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = DrawConfig{MaxGroups: envelope.Budget}
	s.frame = envelope.Frame
	s.seqCounter = envelope.SeqCount
	s.pending = pending
	s.published = cloneDrawGroups(envelope.Groups)
	s.breaks = cloneBreakReasons(envelope.Breaks)
	return nil
}

// decodeSnapshotEnvelope parses and validates a snapshot without touching the
// receiver state.
func decodeSnapshotEnvelope(data []byte) (*snapshotEnvelope, error) {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if envelope.Frame < 0 {
		return nil, ErrBadSnapshot
	}

	pendingIDs := make(map[string]struct{}, len(envelope.Pending))
	for _, item := range envelope.Pending {
		if err := validateDrawItem(item); err != nil {
			return nil, ErrBadSnapshot
		}
		if item.InsertSeq == 0 || item.InsertSeq > envelope.SeqCount {
			return nil, ErrBadSnapshot
		}
		if _, duplicated := pendingIDs[item.ID]; duplicated {
			return nil, ErrBadSnapshot
		}
		pendingIDs[item.ID] = struct{}{}
	}

	for _, group := range envelope.Groups {
		if group.Layer < 0 || group.Material < 0 || group.AtlasPage < 0 || len(group.Items) == 0 {
			return nil, ErrBadSnapshot
		}
		for _, itemID := range group.Items {
			if strings.TrimSpace(itemID) == "" {
				return nil, ErrBadSnapshot
			}
		}
	}

	for _, reason := range envelope.Breaks {
		if reason.Index < 0 || strings.TrimSpace(reason.ItemID) == "" {
			return nil, ErrBadSnapshot
		}
		switch reason.Reason {
		case BreakLayer, BreakMaterial, BreakAtlasPage, BreakTransparency:
		default:
			return nil, ErrBadSnapshot
		}
	}

	return &envelope, nil
}
