package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

var (
	ErrInvalidInstance  = errors.New("invalid instance")
	ErrInstanceNotFound = errors.New("instance not found")
	ErrSlotLimit        = errors.New("slot limit reached")
	ErrFrameOrder       = errors.New("frame number must increase")
	ErrNoFrame          = errors.New("no frame begun")
	ErrInvalidBudget    = errors.New("invalid move budget")
	ErrBadSnapshot      = errors.New("malformed snapshot")
)

const (
	snapshotMagic   = "IVC1"
	snapshotVersion = 1
	snapshotHeader  = len(snapshotMagic) + sha256.Size
)

// CompactorConfig carries the slot upper bound and the per-frame move budget.
type CompactorConfig struct {
	MaxSlots         int
	MaxMovesPerFrame int
}

// DrawParams is the immutable draw payload attached to one instance.
type DrawParams struct {
	MeshID     string
	MaterialID string
	Layer      int
}

// Slot is the public view of one instance slot.
type Slot struct {
	ID               string
	Index            int
	Generation       uint64
	Visible          bool
	LastVisibleFrame uint64
}

// DrawArg is one entry of the draw argument list for the current frame.
type DrawArg struct {
	SlotIndex  int
	ID         string
	Generation uint64
	Params     DrawParams
	Ordered    bool
}

// CompactResult reports one compaction pass.
type CompactResult struct {
	Frame     uint64
	Visible   int
	Moved     int
	Remaining int
	Complete  bool
	Unmoved   []string
}

type slotRecord struct {
	ID               string     `json:"id"`
	Generation       uint64     `json:"generation"`
	Visible          bool       `json:"visible"`
	LastVisibleFrame uint64     `json:"lastVisibleFrame"`
	Params           DrawParams `json:"params"`
}

type compactorSnapshot struct {
	Version        int             `json:"version"`
	Config         CompactorConfig `json:"config"`
	Slots          []slotRecord    `json:"slots"`
	CurrentFrame   uint64          `json:"currentFrame"`
	FrameBegun     bool            `json:"frameBegun"`
	MovesThisFrame int             `json:"movesThisFrame"`
}

// InstanceVisibleCompactor owns instance slots and the compacted visible table.
type InstanceVisibleCompactor struct {
	cfg CompactorConfig
	mu  sync.Mutex

	slots          []slotRecord
	idIndex        map[string]int
	currentFrame   uint64
	frameBegun     bool
	movesThisFrame int
}

// NewInstanceVisibleCompactor builds an empty compactor with the given limits.
func NewInstanceVisibleCompactor(cfg CompactorConfig) *InstanceVisibleCompactor {
	if cfg.MaxSlots < 0 {
		cfg.MaxSlots = 0
	}
	if cfg.MaxMovesPerFrame < 0 {
		cfg.MaxMovesPerFrame = 0
	}

	slots := make([]slotRecord, cfg.MaxSlots)
	for i := range slots {
		slots[i].Generation = 1
	}
	return &InstanceVisibleCompactor{
		cfg:     cfg,
		slots:   slots,
		idIndex: make(map[string]int, cfg.MaxSlots),
	}
}

// Config returns the limits the compactor was built with.
func (c *InstanceVisibleCompactor) Config() CompactorConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Register allocates a stable id and the lowest free slot.
func (c *InstanceVisibleCompactor) Register(id string, params DrawParams) (Slot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if id == "" {
		return Slot{}, ErrInvalidInstance
	}
	if index, ok := c.idIndex[id]; ok {
		return c.slotView(index), nil
	}

	index := -1
	for i := range c.slots {
		if c.slots[i].ID == "" {
			index = i
			break
		}
	}
	if index < 0 {
		return Slot{}, ErrSlotLimit
	}

	c.slots[index] = slotRecord{
		ID:         id,
		Generation: c.slots[index].Generation,
		Params:     params,
	}
	c.idIndex[id] = index
	return c.slotView(index), nil
}

// SetVisible toggles the visible flag of one instance.
func (c *InstanceVisibleCompactor) SetVisible(id string, visible bool) (Slot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	index, ok := c.idIndex[id]
	if !ok {
		return Slot{}, ErrInstanceNotFound
	}
	c.slots[index].Visible = visible
	if visible {
		c.slots[index].LastVisibleFrame = c.currentFrame
	}
	return c.slotView(index), nil
}

// BeginFrame opens a new frame with a strictly increasing frame number.
func (c *InstanceVisibleCompactor) BeginFrame(frame uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.frameBegun && frame <= c.currentFrame {
		return ErrFrameOrder
	}
	c.currentFrame = frame
	c.frameBegun = true
	c.movesThisFrame = 0
	return nil
}

// Compact pulls visible instances into the front section within budget.
func (c *InstanceVisibleCompactor) Compact() (CompactResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.frameBegun {
		return CompactResult{}, ErrNoFrame
	}

	result := CompactResult{Frame: c.currentFrame}
	visibleIDs := c.visibleIDs()
	result.Visible = len(visibleIDs)
	if result.Visible == 0 {
		result.Complete = true
		return result, nil
	}

	available := c.cfg.MaxMovesPerFrame - c.movesThisFrame
	if available < 0 {
		available = 0
	}

	for target, id := range visibleIDs {
		current, ok := c.idIndex[id]
		if !ok || current == target {
			continue
		}
		if result.Moved >= available {
			break
		}
		c.swapSlots(target, current)
		result.Moved++
		c.movesThisFrame++
	}

	for target, id := range visibleIDs {
		if c.idIndex[id] != target {
			result.Unmoved = append(result.Unmoved, id)
		}
	}
	result.Remaining = len(result.Unmoved)
	result.Complete = result.Remaining == 0
	if result.Complete {
		result.Unmoved = nil
	}
	return result, nil
}

// DrawArgs returns the draw arguments of all visible instances in slot order.
func (c *InstanceVisibleCompactor) DrawArgs() []DrawArg {
	c.mu.Lock()
	defer c.mu.Unlock()

	orderedIDs := c.visibleIDs()
	args := make([]DrawArg, 0, len(orderedIDs))
	for index, slot := range c.slots {
		if slot.ID == "" || !slot.Visible {
			continue
		}
		ordered := index < len(orderedIDs) && orderedIDs[index] == slot.ID
		args = append(args, DrawArg{
			SlotIndex:  index,
			ID:         slot.ID,
			Generation: slot.Generation,
			Params:     slot.Params,
			Ordered:    ordered,
		})
	}
	return args
}

// Release clears one slot and advances its slot generation.
func (c *InstanceVisibleCompactor) Release(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	index, ok := c.idIndex[id]
	if !ok {
		return ErrInstanceNotFound
	}

	generation := c.slots[index].Generation
	c.slots[index] = slotRecord{Generation: generation + 1}
	delete(c.idIndex, id)
	return nil
}

// SetBudget replaces the per-frame move budget.
func (c *InstanceVisibleCompactor) SetBudget(maxMoves int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if maxMoves < 0 {
		return ErrInvalidBudget
	}
	c.cfg.MaxMovesPerFrame = maxMoves
	return nil
}

// Lookup returns the current view of one instance slot.
func (c *InstanceVisibleCompactor) Lookup(id string) (Slot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	index, ok := c.idIndex[id]
	if !ok {
		return Slot{}, false
	}
	return c.slotView(index), true
}

// Snapshot exports slots, generations, visibility and the current frame.
func (c *InstanceVisibleCompactor) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state := compactorSnapshot{
		Version:        snapshotVersion,
		Config:         c.cfg,
		Slots:          append([]slotRecord(nil), c.slots...),
		CurrentFrame:   c.currentFrame,
		FrameBegun:     c.frameBegun,
		MovesThisFrame: c.movesThisFrame,
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}

	hash := sha256.Sum256(payload)
	data := make([]byte, snapshotHeader+len(payload))
	copy(data, snapshotMagic)
	copy(data[len(snapshotMagic):snapshotHeader], hash[:])
	copy(data[snapshotHeader:], payload)
	return data, nil
}

// Restore loads a snapshot atomically.
func (c *InstanceVisibleCompactor) Restore(data []byte) error {
	if len(data) < snapshotHeader || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return ErrBadSnapshot
	}
	payload := data[snapshotHeader:]
	hash := sha256.Sum256(payload)
	if !bytes.Equal(hash[:], data[len(snapshotMagic):snapshotHeader]) {
		return ErrBadSnapshot
	}

	var state compactorSnapshot
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if state.Version != snapshotVersion || state.Config.MaxSlots < 0 || state.Config.MaxMovesPerFrame < 0 {
		return ErrBadSnapshot
	}
	if len(state.Slots) != state.Config.MaxSlots || state.MovesThisFrame < 0 {
		return ErrBadSnapshot
	}
	if !state.FrameBegun && state.CurrentFrame != 0 {
		return ErrBadSnapshot
	}

	slots := append([]slotRecord(nil), state.Slots...)
	idIndex := make(map[string]int, len(slots))
	for index := range slots {
		slot := &slots[index]
		if slot.ID == "" {
			if slot.Visible {
				return ErrBadSnapshot
			}
			continue
		}
		if slot.Generation == 0 {
			return ErrBadSnapshot
		}
		if _, exists := idIndex[slot.ID]; exists {
			return ErrBadSnapshot
		}
		idIndex[slot.ID] = index
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = state.Config
	c.slots = slots
	c.idIndex = idIndex
	c.currentFrame = state.CurrentFrame
	c.frameBegun = state.FrameBegun
	c.movesThisFrame = state.MovesThisFrame
	return nil
}

func (c *InstanceVisibleCompactor) slotView(index int) Slot {
	slot := c.slots[index]
	return Slot{
		ID:               slot.ID,
		Index:            index,
		Generation:       slot.Generation,
		Visible:          slot.Visible,
		LastVisibleFrame: slot.LastVisibleFrame,
	}
}

func (c *InstanceVisibleCompactor) visibleIDs() []string {
	ids := make([]string, 0)
	for i := range c.slots {
		if c.slots[i].ID != "" && c.slots[i].Visible {
			ids = append(ids, c.slots[i].ID)
		}
	}
	sort.Strings(ids)
	return ids
}

func (c *InstanceVisibleCompactor) swapSlots(a, b int) {
	left := c.slots[a]
	right := c.slots[b]
	c.slots[a] = right
	c.slots[b] = left

	if left.ID != "" {
		c.idIndex[left.ID] = b
	}
	if right.ID != "" {
		c.idIndex[right.ID] = a
	}
}
