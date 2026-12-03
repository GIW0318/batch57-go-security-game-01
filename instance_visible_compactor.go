package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidInstance  = errors.New("invalid instance")
	ErrInstanceNotFound = errors.New("instance not found")
	ErrSlotLimit        = errors.New("slot limit reached")
	ErrFrameOrder       = errors.New("frame number must increase")
	ErrNoFrame          = errors.New("no frame begun")
	ErrInvalidBudget    = errors.New("invalid move budget")
	ErrBadSnapshot      = errors.New("malformed snapshot")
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

// InstanceVisibleCompactor owns instance slots and the compacted visible table.
type InstanceVisibleCompactor struct {
	cfg CompactorConfig
	mu  sync.Mutex
}

// NewInstanceVisibleCompactor builds an empty compactor with the given limits.
func NewInstanceVisibleCompactor(cfg CompactorConfig) *InstanceVisibleCompactor {
	return &InstanceVisibleCompactor{cfg: cfg}
}

// Config returns the limits the compactor was built with.
func (c *InstanceVisibleCompactor) Config() CompactorConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Register allocates a stable id and the lowest free slot.
func (c *InstanceVisibleCompactor) Register(id string, params DrawParams) (Slot, error) {
	return Slot{}, errNotImplemented
}

// SetVisible toggles the visible flag of one instance.
func (c *InstanceVisibleCompactor) SetVisible(id string, visible bool) (Slot, error) {
	return Slot{}, errNotImplemented
}

// BeginFrame opens a new frame with a strictly increasing frame number.
func (c *InstanceVisibleCompactor) BeginFrame(frame uint64) error {
	return errNotImplemented
}

// Compact pulls visible instances into the front section within budget.
func (c *InstanceVisibleCompactor) Compact() (CompactResult, error) {
	return CompactResult{}, errNotImplemented
}

// DrawArgs returns the draw arguments of all visible instances in slot order.
func (c *InstanceVisibleCompactor) DrawArgs() []DrawArg {
	return nil
}

// Release clears one slot and advances its slot generation.
func (c *InstanceVisibleCompactor) Release(id string) error {
	return errNotImplemented
}

// SetBudget replaces the per-frame move budget.
func (c *InstanceVisibleCompactor) SetBudget(maxMoves int) error {
	return errNotImplemented
}

// Lookup returns the current view of one instance slot.
func (c *InstanceVisibleCompactor) Lookup(id string) (Slot, bool) {
	return Slot{}, false
}

// Snapshot exports slots, generations, visibility and the current frame.
func (c *InstanceVisibleCompactor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (c *InstanceVisibleCompactor) Restore(data []byte) error {
	return errNotImplemented
}
