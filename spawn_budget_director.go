package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidZone     = errors.New("invalid zone")
	ErrZoneExists      = errors.New("zone already registered")
	ErrZoneNotFound    = errors.New("zone not found")
	ErrZoneLimit       = errors.New("zone limit reached")
	ErrInvalidRequest  = errors.New("invalid spawn request")
	ErrInvalidPriority = errors.New("invalid spawn priority")
	ErrTickOrder       = errors.New("tick must advance")
	ErrBudgetExhausted = errors.New("wave budget exhausted")
	ErrDeferredFull    = errors.New("deferred table full")
	ErrSlotUnderflow   = errors.New("release exceeds alive count")
	ErrBadSnapshot     = errors.New("malformed spawn snapshot")
)

// Spawn priorities. The higher the value, the more expensive the spawn.
const (
	PriorityNormal  = 1
	PriorityVeteran = 2
	PriorityElite   = 3
)

// Admission outcomes.
const (
	OutcomeSpawned  = "spawned"
	OutcomeDeferred = "deferred"
	OutcomeRejected = "rejected"
	OutcomeRefilled = "refilled"
)

// Admission reasons.
const (
	ReasonBudgetShort = "budget_short"
	ReasonAliveFull   = "alive_full"
)

// SpawnConfig carries the hard limits of the director.
type SpawnConfig struct {
	MaxZones    int
	DeferredCap int
	MaxCount    int
}

// ZoneSpec describes one spawn zone.
type ZoneSpec struct {
	ZoneID     string
	AliveCap   int
	WaveBudget int
}

// SpawnRequest asks one zone to spawn a number of units at a priority.
type SpawnRequest struct {
	RequestID string
	ZoneID    string
	Priority  int
	Count     int
}

// SpawnResult reports what happened to one spawn request.
type SpawnResult struct {
	RequestID  string
	ZoneID     string
	Outcome    string
	Granted    int
	Priority   int
	Downgraded bool
	Reason     string
	Tick       uint64
	Seq        uint64
}

// DeferredEntry is one request parked until slots and budget allow it.
type DeferredEntry struct {
	RequestID string
	ZoneID    string
	Priority  int
	Count     int
	Seq       uint64
	Tick      uint64
}

// ZoneState is the per-zone bookkeeping for the current tick.
type ZoneState struct {
	ZoneID     string
	Alive      int
	AliveCap   int
	WaveBudget int
	BudgetUsed int
	BudgetLeft int
	Deferred   int
	Saturated  bool
	Tick       uint64
}

// SpawnBudgetDirector owns spawn zones, per-tick wave budgets, alive slots and
// the deferred table.
type SpawnBudgetDirector struct {
	cfg SpawnConfig
	mu  sync.Mutex
}

// NewSpawnBudgetDirector builds an empty director with the given limits.
func NewSpawnBudgetDirector(cfg SpawnConfig) *SpawnBudgetDirector {
	return &SpawnBudgetDirector{cfg: cfg}
}

// Config returns the limits the director was built with.
func (d *SpawnBudgetDirector) Config() SpawnConfig {
	return d.cfg
}

// RegisterZone adds one spawn zone with an alive cap and a per-tick wave budget.
func (d *SpawnBudgetDirector) RegisterZone(zoneID string, aliveCap, waveBudget int) (ZoneState, error) {
	return ZoneState{}, errNotImplemented
}

// BeginTick advances the logical tick and resets every zone's wave budget.
func (d *SpawnBudgetDirector) BeginTick(tick uint64) ([]ZoneState, error) {
	return nil, errNotImplemented
}

// Admit reserves an alive slot and spends wave budget in one commit.
func (d *SpawnBudgetDirector) Admit(req SpawnRequest) (SpawnResult, error) {
	return SpawnResult{}, errNotImplemented
}

// ReleaseSlot returns alive slots to a zone.
func (d *SpawnBudgetDirector) ReleaseSlot(zoneID string, count int) (ZoneState, error) {
	return ZoneState{}, errNotImplemented
}

// Refill moves deferred requests back into a zone while slots and budget allow.
func (d *SpawnBudgetDirector) Refill(zoneID string, limit int) ([]SpawnResult, error) {
	return nil, errNotImplemented
}

// Deferred lists the deferred table of one zone in refill order.
func (d *SpawnBudgetDirector) Deferred(zoneID string) []DeferredEntry {
	return nil
}

// ZoneStateOf returns one zone's current bookkeeping.
func (d *SpawnBudgetDirector) ZoneStateOf(zoneID string) (ZoneState, bool) {
	return ZoneState{}, false
}

// Zones lists the registered zone identifiers in ascending order.
func (d *SpawnBudgetDirector) Zones() []string {
	return nil
}

// Snapshot exports zones, alive slots, budget usage, tick and deferred table.
func (d *SpawnBudgetDirector) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (d *SpawnBudgetDirector) Restore(data []byte) error {
	return errNotImplemented
}
