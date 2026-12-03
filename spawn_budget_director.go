package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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
	cfg   SpawnConfig
	mu    sync.Mutex
	tick  uint64
	seq   uint64
	zones map[string]*zoneState
	seen  map[string]struct{}
}

// zoneState is the mutable per-zone bookkeeping guarded by the director lock.
type zoneState struct {
	aliveCap   int
	waveBudget int
	alive      int
	budgetUsed int
	deferred   []DeferredEntry
}

// NewSpawnBudgetDirector builds an empty director with the given limits.
func NewSpawnBudgetDirector(cfg SpawnConfig) *SpawnBudgetDirector {
	return &SpawnBudgetDirector{
		cfg:   cfg,
		zones: make(map[string]*zoneState),
		seen:  make(map[string]struct{}),
	}
}

// Config returns the limits the director was built with.
func (d *SpawnBudgetDirector) Config() SpawnConfig {
	return d.cfg
}

func (d *SpawnBudgetDirector) zoneView(zoneID string, z *zoneState) ZoneState {
	return ZoneState{
		ZoneID:     zoneID,
		Alive:      z.alive,
		AliveCap:   z.aliveCap,
		WaveBudget: z.waveBudget,
		BudgetUsed: z.budgetUsed,
		BudgetLeft: z.waveBudget - z.budgetUsed,
		Deferred:   len(z.deferred),
		Saturated:  z.alive >= z.aliveCap,
		Tick:       d.tick,
	}
}

// RegisterZone adds one spawn zone with an alive cap and a per-tick wave budget.
func (d *SpawnBudgetDirector) RegisterZone(zoneID string, aliveCap, waveBudget int) (ZoneState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if strings.TrimSpace(zoneID) == "" || aliveCap <= 0 || waveBudget <= 0 {
		return ZoneState{}, ErrInvalidZone
	}
	if _, ok := d.zones[zoneID]; ok {
		return ZoneState{}, ErrZoneExists
	}
	if d.cfg.MaxZones > 0 && len(d.zones) >= d.cfg.MaxZones {
		return ZoneState{}, ErrZoneLimit
	}
	z := &zoneState{aliveCap: aliveCap, waveBudget: waveBudget}
	d.zones[zoneID] = z
	return d.zoneView(zoneID, z), nil
}

// BeginTick advances the logical tick and resets every zone's wave budget.
func (d *SpawnBudgetDirector) BeginTick(tick uint64) ([]ZoneState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if tick <= d.tick {
		return nil, ErrTickOrder
	}
	d.tick = tick
	ids := make([]string, 0, len(d.zones))
	for id := range d.zones {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	states := make([]ZoneState, 0, len(ids))
	for _, id := range ids {
		z := d.zones[id]
		z.budgetUsed = 0
		states = append(states, d.zoneView(id, z))
	}
	return states, nil
}

// Admit reserves an alive slot and spends wave budget in one commit.
func (d *SpawnBudgetDirector) Admit(req SpawnRequest) (SpawnResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if strings.TrimSpace(req.RequestID) == "" {
		return SpawnResult{}, ErrInvalidRequest
	}
	if req.Priority < PriorityNormal || req.Priority > PriorityElite {
		return SpawnResult{}, ErrInvalidPriority
	}
	if req.Count < 1 || (d.cfg.MaxCount > 0 && req.Count > d.cfg.MaxCount) {
		return SpawnResult{}, ErrInvalidRequest
	}
	z, ok := d.zones[req.ZoneID]
	if !ok {
		return SpawnResult{}, ErrZoneNotFound
	}
	if _, dup := d.seen[req.RequestID]; dup {
		return SpawnResult{}, ErrInvalidRequest
	}

	budgetLeft := z.waveBudget - z.budgetUsed
	if budgetLeft <= 0 {
		return SpawnResult{}, ErrBudgetExhausted
	}

	granted := req.Count
	priority := req.Priority
	downgraded := false
	reason := ""
	if cost := req.Priority * req.Count; cost > budgetLeft {
		granted = budgetLeft
		if granted > req.Count {
			granted = req.Count
		}
		priority = PriorityNormal
		downgraded = true
		reason = ReasonBudgetShort
	}

	d.seq++
	res := SpawnResult{
		RequestID:  req.RequestID,
		ZoneID:     req.ZoneID,
		Granted:    granted,
		Priority:   priority,
		Downgraded: downgraded,
		Reason:     reason,
		Tick:       d.tick,
		Seq:        d.seq,
	}

	if z.alive+granted > z.aliveCap {
		if d.cfg.DeferredCap > 0 && len(z.deferred) >= d.cfg.DeferredCap {
			d.seq--
			return SpawnResult{}, ErrDeferredFull
		}
		entry := DeferredEntry{
			RequestID: req.RequestID,
			ZoneID:    req.ZoneID,
			Priority:  req.Priority,
			Count:     req.Count,
			Seq:       d.seq,
			Tick:      d.tick,
		}
		z.deferred = insertDeferred(z.deferred, entry)
		d.seen[req.RequestID] = struct{}{}
		res.Outcome = OutcomeDeferred
		res.Granted = 0
		res.Priority = req.Priority
		res.Downgraded = false
		res.Reason = ReasonAliveFull
		return res, nil
	}

	z.alive += granted
	z.budgetUsed += priority * granted
	d.seen[req.RequestID] = struct{}{}
	res.Outcome = OutcomeSpawned
	return res, nil
}

// insertDeferred keeps the table ordered by priority desc, then seq asc.
func insertDeferred(table []DeferredEntry, entry DeferredEntry) []DeferredEntry {
	pos := sort.Search(len(table), func(i int) bool {
		if table[i].Priority != entry.Priority {
			return table[i].Priority < entry.Priority
		}
		return table[i].Seq > entry.Seq
	})
	table = append(table, DeferredEntry{})
	copy(table[pos+1:], table[pos:])
	table[pos] = entry
	return table
}

// ReleaseSlot returns alive slots to a zone.
func (d *SpawnBudgetDirector) ReleaseSlot(zoneID string, count int) (ZoneState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	z, ok := d.zones[zoneID]
	if !ok {
		return ZoneState{}, ErrZoneNotFound
	}
	if count <= 0 {
		return ZoneState{}, ErrInvalidRequest
	}
	if count > z.alive {
		return ZoneState{}, ErrSlotUnderflow
	}
	z.alive -= count
	return d.zoneView(zoneID, z), nil
}

// Refill moves deferred requests back into a zone while slots and budget allow.
func (d *SpawnBudgetDirector) Refill(zoneID string, limit int) ([]SpawnResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	z, ok := d.zones[zoneID]
	if !ok {
		return nil, ErrZoneNotFound
	}
	results := make([]SpawnResult, 0)
	for len(z.deferred) > 0 && len(results) < limit {
		head := z.deferred[0]
		cost := head.Priority * head.Count
		if z.waveBudget-z.budgetUsed < cost {
			break
		}
		if z.alive+head.Count > z.aliveCap {
			break
		}
		z.alive += head.Count
		z.budgetUsed += cost
		z.deferred = z.deferred[1:]
		d.seq++
		results = append(results, SpawnResult{
			RequestID: head.RequestID,
			ZoneID:    head.ZoneID,
			Outcome:   OutcomeRefilled,
			Granted:   head.Count,
			Priority:  head.Priority,
			Tick:      d.tick,
			Seq:       d.seq,
		})
	}
	return results, nil
}

// Deferred lists the deferred table of one zone in refill order.
func (d *SpawnBudgetDirector) Deferred(zoneID string) []DeferredEntry {
	d.mu.Lock()
	defer d.mu.Unlock()
	z, ok := d.zones[zoneID]
	if !ok || len(z.deferred) == 0 {
		return nil
	}
	out := make([]DeferredEntry, len(z.deferred))
	copy(out, z.deferred)
	return out
}

// ZoneStateOf returns one zone's current bookkeeping.
func (d *SpawnBudgetDirector) ZoneStateOf(zoneID string) (ZoneState, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	z, ok := d.zones[zoneID]
	if !ok {
		return ZoneState{}, false
	}
	return d.zoneView(zoneID, z), true
}

// Zones lists the registered zone identifiers in ascending order.
func (d *SpawnBudgetDirector) Zones() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	ids := make([]string, 0, len(d.zones))
	for id := range d.zones {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

const snapshotVersion = 1

type snapshotZone struct {
	ZoneID     string          `json:"zone_id"`
	AliveCap   int             `json:"alive_cap"`
	WaveBudget int             `json:"wave_budget"`
	Alive      int             `json:"alive"`
	BudgetUsed int             `json:"budget_used"`
	Deferred   []DeferredEntry `json:"deferred"`
}

type snapshot struct {
	Version int            `json:"version"`
	Tick    uint64         `json:"tick"`
	Seq     uint64         `json:"seq"`
	Zones   []snapshotZone `json:"zones"`
	Seen    []string       `json:"seen"`
}

// Snapshot exports zones, alive slots, budget usage, tick and deferred table.
func (d *SpawnBudgetDirector) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	ids := make([]string, 0, len(d.zones))
	for id := range d.zones {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	snap := snapshot{
		Version: snapshotVersion,
		Tick:    d.tick,
		Seq:     d.seq,
		Zones:   make([]snapshotZone, 0, len(ids)),
		Seen:    make([]string, 0, len(d.seen)),
	}
	for _, id := range ids {
		z := d.zones[id]
		def := make([]DeferredEntry, len(z.deferred))
		copy(def, z.deferred)
		snap.Zones = append(snap.Zones, snapshotZone{
			ZoneID:     id,
			AliveCap:   z.aliveCap,
			WaveBudget: z.waveBudget,
			Alive:      z.alive,
			BudgetUsed: z.budgetUsed,
			Deferred:   def,
		})
	}
	for id := range d.seen {
		snap.Seen = append(snap.Seen, id)
	}
	sort.Strings(snap.Seen)
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (d *SpawnBudgetDirector) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	zones := make(map[string]*zoneState, len(snap.Zones))
	for _, sz := range snap.Zones {
		if strings.TrimSpace(sz.ZoneID) == "" || sz.AliveCap <= 0 || sz.WaveBudget <= 0 {
			return ErrBadSnapshot
		}
		if sz.Alive < 0 || sz.Alive > sz.AliveCap || sz.BudgetUsed < 0 || sz.BudgetUsed > sz.WaveBudget {
			return ErrBadSnapshot
		}
		if _, dup := zones[sz.ZoneID]; dup {
			return ErrBadSnapshot
		}
		def := make([]DeferredEntry, len(sz.Deferred))
		copy(def, sz.Deferred)
		for _, e := range def {
			if strings.TrimSpace(e.RequestID) == "" || e.ZoneID != sz.ZoneID ||
				e.Priority < PriorityNormal || e.Priority > PriorityElite || e.Count < 1 {
				return ErrBadSnapshot
			}
		}
		zones[sz.ZoneID] = &zoneState{
			aliveCap:   sz.AliveCap,
			waveBudget: sz.WaveBudget,
			alive:      sz.Alive,
			budgetUsed: sz.BudgetUsed,
			deferred:   def,
		}
	}
	seen := make(map[string]struct{}, len(snap.Seen))
	for _, id := range snap.Seen {
		if strings.TrimSpace(id) == "" {
			return ErrBadSnapshot
		}
		seen[id] = struct{}{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tick = snap.Tick
	d.seq = snap.Seq
	d.zones = zones
	d.seen = seen
	return nil
}
