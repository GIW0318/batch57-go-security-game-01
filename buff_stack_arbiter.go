package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidConfig   = errors.New("invalid buff config")
	ErrInvalidTarget   = errors.New("invalid target")
	ErrTargetExists    = errors.New("target already registered")
	ErrTargetLimit     = errors.New("target limit reached")
	ErrTargetNotFound  = errors.New("target not found")
	ErrInvalidSource   = errors.New("invalid buff source")
	ErrInvalidBuff     = errors.New("invalid buff id")
	ErrInvalidTick     = errors.New("invalid tick")
	ErrTickRegress     = errors.New("tick moves backwards")
	ErrDurationRange   = errors.New("buff duration outside range")
	ErrLayerLimit      = errors.New("buff layer limit reached")
	ErrSourceNotFound  = errors.New("buff source not present")
	ErrDuplicateSource = errors.New("buff source already present")
	ErrInvalidCount    = errors.New("invalid layer count")
	ErrBadSnapshot     = errors.New("malformed buff stack snapshot")
)

// Layer states.
const (
	LayerApplied   = "applied"
	LayerRefreshed = "refreshed"
	LayerStacked   = "stacked"
	LayerActive    = "active"
	LayerExpired   = "expired"
	LayerDispelled = "dispelled"
)

// BuffConfig carries the layer ceiling and the duration bounds.
type BuffConfig struct {
	MaxTargets  int
	MaxLayers   int
	MinDuration int
	MaxDuration int
}

// TargetState is one buff holder and its stack counters.
type TargetState struct {
	ID           string
	Layers       int
	TotalApplied int
	LastTick     int64
}

// LayerRecord is one layer in a target stack.
type LayerRecord struct {
	TargetID  string
	SourceID  string
	BuffID    string
	Layer     int
	Remaining int
	ExpiresAt int64
	State     string
}

// ExpireResult reports the layers retired by one tick advance.
type ExpireResult struct {
	TargetID  string
	Layers    []LayerRecord
	Expired   int
	Remaining int
}

// DispelResult reports the layers removed by one dispel call.
type DispelResult struct {
	TargetID  string
	Layers    []LayerRecord
	Dispelled int
	Remaining int
}

type buffLayer struct {
	sourceID  string
	buffID    string
	remaining int
	expiresAt int64
}

// BuffStackArbiter keeps per-source buff layers, refreshes same-source
// applications instead of stacking them, and bounds the total layer count.
type BuffStackArbiter struct {
	cfg     BuffConfig
	targets map[string]*TargetState
	stacks  map[string][]buffLayer
	mu      sync.Mutex
}

const snapshotVersion = 1

type snapshotDoc struct {
	Version int              `json:"version"`
	Config  BuffConfig       `json:"config"`
	Targets []snapshotTarget `json:"targets"`
}

type snapshotTarget struct {
	State  TargetState     `json:"state"`
	Layers []snapshotLayer `json:"layers"`
}

type snapshotLayer struct {
	SourceID  string `json:"source_id"`
	BuffID    string `json:"buff_id"`
	Remaining int    `json:"remaining"`
	ExpiresAt int64  `json:"expires_at"`
}

// NewBuffStackArbiter builds the arbiter with the given limits.
func NewBuffStackArbiter(cfg BuffConfig) (*BuffStackArbiter, error) {
	if cfg.MaxTargets <= 0 || cfg.MaxLayers <= 0 ||
		cfg.MinDuration <= 0 || cfg.MaxDuration <= 0 ||
		cfg.MinDuration > cfg.MaxDuration {
		return nil, ErrInvalidConfig
	}
	return &BuffStackArbiter{
		cfg:     cfg,
		targets: make(map[string]*TargetState),
		stacks:  make(map[string][]buffLayer),
	}, nil
}

// Config returns the limits the arbiter was built with.
func (a *BuffStackArbiter) Config() BuffConfig {
	return a.cfg
}

// RegisterTarget adds one buff holder.
func (a *BuffStackArbiter) RegisterTarget(targetID string) (TargetState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(targetID) == "" {
		return TargetState{}, ErrInvalidTarget
	}
	if _, exists := a.targets[targetID]; exists {
		return TargetState{}, ErrTargetExists
	}
	if len(a.targets) >= a.cfg.MaxTargets {
		return TargetState{}, ErrTargetLimit
	}

	state := &TargetState{ID: targetID}
	a.targets[targetID] = state
	a.stacks[targetID] = []buffLayer{}
	return *state, nil
}

// TargetStateOf returns one target record.
func (a *BuffStackArbiter) TargetStateOf(targetID string) (TargetState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, ok := a.targets[targetID]
	if !ok {
		return TargetState{}, false
	}
	view := *state
	view.Layers = len(a.stacks[targetID])
	return view, true
}

// ApplyBuff applies a buff, refreshing instead of stacking the same source.
func (a *BuffStackArbiter) ApplyBuff(targetID, sourceID, buffID string, durationTicks int, tick int64) (LayerRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, err := a.lockedTarget(targetID)
	if err != nil {
		return LayerRecord{}, err
	}
	if err := validateApplication(sourceID, buffID, durationTicks, tick, a.cfg); err != nil {
		return LayerRecord{}, err
	}
	if tick < state.LastTick {
		return LayerRecord{}, ErrTickRegress
	}

	a.advanceLocked(targetID, state, tick)

	stack := a.stacks[targetID]
	if idx := findCombo(stack, sourceID, buffID); idx >= 0 {
		return a.refreshLocked(targetID, state, idx, durationTicks, tick), nil
	}
	if len(stack) >= a.cfg.MaxLayers {
		return LayerRecord{}, ErrLayerLimit
	}
	return a.appendLocked(targetID, state, sourceID, buffID, durationTicks, tick, LayerApplied), nil
}

// RefreshSameSource refreshes an existing same-source layer.
func (a *BuffStackArbiter) RefreshSameSource(targetID, sourceID, buffID string, durationTicks int, tick int64) (LayerRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, err := a.lockedTarget(targetID)
	if err != nil {
		return LayerRecord{}, err
	}
	if err := validateApplication(sourceID, buffID, durationTicks, tick, a.cfg); err != nil {
		return LayerRecord{}, err
	}
	if tick < state.LastTick {
		return LayerRecord{}, ErrTickRegress
	}

	a.advanceLocked(targetID, state, tick)

	stack := a.stacks[targetID]
	idx := findCombo(stack, sourceID, buffID)
	if idx < 0 {
		return LayerRecord{}, ErrSourceNotFound
	}
	return a.refreshLocked(targetID, state, idx, durationTicks, tick), nil
}

// StackForeign adds a layer from a source not yet present.
func (a *BuffStackArbiter) StackForeign(targetID, sourceID, buffID string, durationTicks int, tick int64) (LayerRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, err := a.lockedTarget(targetID)
	if err != nil {
		return LayerRecord{}, err
	}
	if err := validateApplication(sourceID, buffID, durationTicks, tick, a.cfg); err != nil {
		return LayerRecord{}, err
	}
	if tick < state.LastTick {
		return LayerRecord{}, ErrTickRegress
	}

	a.advanceLocked(targetID, state, tick)

	stack := a.stacks[targetID]
	if idx := findCombo(stack, sourceID, buffID); idx >= 0 {
		return LayerRecord{}, ErrDuplicateSource
	}
	if len(stack) >= a.cfg.MaxLayers {
		return LayerRecord{}, ErrLayerLimit
	}
	return a.appendLocked(targetID, state, sourceID, buffID, durationTicks, tick, LayerStacked), nil
}

// ExpireTick removes layers that reached their expiry tick.
func (a *BuffStackArbiter) ExpireTick(targetID string, tick int64) (ExpireResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, err := a.lockedTarget(targetID)
	if err != nil {
		return ExpireResult{}, err
	}
	if tick < 0 {
		return ExpireResult{}, ErrInvalidTick
	}
	if tick < state.LastTick {
		return ExpireResult{}, ErrTickRegress
	}

	removed := a.advanceLocked(targetID, state, tick)
	return ExpireResult{
		TargetID:  targetID,
		Layers:    removed,
		Expired:   len(removed),
		Remaining: len(a.stacks[targetID]),
	}, nil
}

// Dispel removes layers from the last one backwards.
func (a *BuffStackArbiter) Dispel(targetID string, count int, tick int64) (DispelResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, err := a.lockedTarget(targetID)
	if err != nil {
		return DispelResult{}, err
	}
	if count <= 0 {
		return DispelResult{}, ErrInvalidCount
	}
	if tick < 0 {
		return DispelResult{}, ErrInvalidTick
	}
	if tick < state.LastTick {
		return DispelResult{}, ErrTickRegress
	}

	// Advance the frame first: layers due at this tick are retired in expiry
	// order before the backward dispel sweep runs.
	a.advanceLocked(targetID, state, tick)

	stack := a.stacks[targetID]
	take := count
	if take > len(stack) {
		take = len(stack)
	}

	removed := make([]LayerRecord, 0, take)
	for offset := 0; offset < take; offset++ {
		idx := len(stack) - 1 - offset
		layer := stack[idx]
		removed = append(removed, makeRecord(targetID, layer, idx+1, tick, LayerDispelled))
	}

	a.stacks[targetID] = stack[:len(stack)-take]
	state.Layers = len(a.stacks[targetID])

	return DispelResult{
		TargetID:  targetID,
		Layers:    removed,
		Dispelled: take,
		Remaining: len(a.stacks[targetID]),
	}, nil
}

// LayerView lists the stack from the first layer to the last.
func (a *BuffStackArbiter) LayerView(targetID string) []LayerRecord {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, ok := a.targets[targetID]
	if !ok {
		return nil
	}
	stack := a.stacks[targetID]
	view := make([]LayerRecord, 0, len(stack))
	for idx, layer := range stack {
		view = append(view, makeRecord(targetID, layer, idx+1, state.LastTick, LayerActive))
	}
	return view
}

// Snapshot exports targets and their stacks.
func (a *BuffStackArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	doc := snapshotDoc{
		Version: snapshotVersion,
		Config:  a.cfg,
		Targets: []snapshotTarget{},
	}
	ids := make([]string, 0, len(a.targets))
	for id := range a.targets {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		state := a.targets[id]
		stack := a.stacks[id]
		layers := make([]snapshotLayer, 0, len(stack))
		for _, layer := range stack {
			layers = append(layers, snapshotLayer{
				SourceID:  layer.sourceID,
				BuffID:    layer.buffID,
				Remaining: layer.remaining,
				ExpiresAt: layer.expiresAt,
			})
		}
		savedState := *state
		savedState.Layers = len(stack)
		doc.Targets = append(doc.Targets, snapshotTarget{State: savedState, Layers: layers})
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("marshal buff stack snapshot: %w", err)
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (a *BuffStackArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if doc.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, doc.Version)
	}

	nextTargets := make(map[string]*TargetState, len(doc.Targets))
	nextStacks := make(map[string][]buffLayer, len(doc.Targets))

	for _, saved := range doc.Targets {
		targetID := saved.State.ID
		if strings.TrimSpace(targetID) == "" {
			return fmt.Errorf("%w: empty target id", ErrBadSnapshot)
		}
		if _, duplicate := nextTargets[targetID]; duplicate {
			return fmt.Errorf("%w: duplicate target %q", ErrBadSnapshot, targetID)
		}
		if saved.State.LastTick < 0 {
			return fmt.Errorf("%w: negative last tick", ErrBadSnapshot)
		}

		layers := make([]buffLayer, 0, len(saved.Layers))
		combos := make(map[string]struct{}, len(saved.Layers))
		for _, savedLayer := range saved.Layers {
			if strings.TrimSpace(savedLayer.SourceID) == "" || strings.TrimSpace(savedLayer.BuffID) == "" {
				return fmt.Errorf("%w: empty source or buff id", ErrBadSnapshot)
			}
			comboKey := savedLayer.SourceID + "\x00" + savedLayer.BuffID
			if _, duplicate := combos[comboKey]; duplicate {
				return fmt.Errorf("%w: duplicate source-buff combination", ErrBadSnapshot)
			}
			combos[comboKey] = struct{}{}
			if savedLayer.ExpiresAt < saved.State.LastTick {
				return fmt.Errorf("%w: layer expiry before last tick", ErrBadSnapshot)
			}
			layers = append(layers, buffLayer{
				sourceID:  savedLayer.SourceID,
				buffID:    savedLayer.BuffID,
				remaining: int(savedLayer.ExpiresAt - saved.State.LastTick),
				expiresAt: savedLayer.ExpiresAt,
			})
		}

		state := saved.State
		state.Layers = len(layers)
		nextTargets[targetID] = &state
		nextStacks[targetID] = layers
	}

	a.targets = nextTargets
	a.stacks = nextStacks
	return nil
}

// lockedTarget resolves a registered target while the arbiter lock is held.
func (a *BuffStackArbiter) lockedTarget(targetID string) (*TargetState, error) {
	state, ok := a.targets[targetID]
	if !ok {
		return nil, ErrTargetNotFound
	}
	return state, nil
}

// validateApplication checks the request-shape fields common to every apply
// entry. Tick regression against the target watermark is checked separately.
func validateApplication(sourceID, buffID string, durationTicks int, tick int64, cfg BuffConfig) error {
	if strings.TrimSpace(sourceID) == "" {
		return ErrInvalidSource
	}
	if strings.TrimSpace(buffID) == "" {
		return ErrInvalidBuff
	}
	if durationTicks < cfg.MinDuration || durationTicks > cfg.MaxDuration {
		return ErrDurationRange
	}
	if tick < 0 {
		return ErrInvalidTick
	}
	return nil
}

func findCombo(stack []buffLayer, sourceID, buffID string) int {
	for idx := range stack {
		if stack[idx].sourceID == sourceID && stack[idx].buffID == buffID {
			return idx
		}
	}
	return -1
}

// makeRecord projects one internal layer into its public record. Remaining
// ticks are always derived from the absolute expiry tick and the frame tick,
// so the layer table stays the single source of truth.
func makeRecord(targetID string, layer buffLayer, sequence int, tick int64, state string) LayerRecord {
	return LayerRecord{
		TargetID:  targetID,
		SourceID:  layer.sourceID,
		BuffID:    layer.buffID,
		Layer:     sequence,
		Remaining: int(layer.expiresAt - tick),
		ExpiresAt: layer.expiresAt,
		State:     state,
	}
}

// advanceLocked moves the target to tick: layers with expiry at or before the
// tick are retired in (expiresAt, layer sequence) order, survivors get their
// remaining ticks recomputed, and the surviving slice is compacted so sequence
// numbers stay continuous. The target watermark becomes tick. Caller holds a.mu.
func (a *BuffStackArbiter) advanceLocked(targetID string, state *TargetState, tick int64) []LayerRecord {
	stack := a.stacks[targetID]

	type dueLayer struct {
		sequence int
		layer    buffLayer
	}
	due := make([]dueLayer, 0)
	kept := make([]buffLayer, 0, len(stack))

	for idx := range stack {
		layer := stack[idx]
		if layer.expiresAt <= tick {
			due = append(due, dueLayer{sequence: idx + 1, layer: layer})
			continue
		}
		layer.remaining = int(layer.expiresAt - tick)
		kept = append(kept, layer)
	}

	sort.SliceStable(due, func(i, j int) bool {
		if due[i].layer.expiresAt != due[j].layer.expiresAt {
			return due[i].layer.expiresAt < due[j].layer.expiresAt
		}
		return due[i].sequence < due[j].sequence
	})

	removed := make([]LayerRecord, 0, len(due))
	for _, item := range due {
		removed = append(removed, makeRecord(targetID, item.layer, item.sequence, tick, LayerExpired))
	}

	a.stacks[targetID] = kept
	state.Layers = len(kept)
	state.LastTick = tick
	return removed
}

// refreshLocked applies the same-source refresh rule: the new expiry is the
// later of the old expiry and tick+duration, so a longer residual is never
// shortened. Sequence and position are unchanged.
func (a *BuffStackArbiter) refreshLocked(targetID string, state *TargetState, idx int, durationTicks int, tick int64) LayerRecord {
	stack := a.stacks[targetID]
	layer := stack[idx]

	newExpiresAt := tick + int64(durationTicks)
	if layer.expiresAt < newExpiresAt {
		layer.expiresAt = newExpiresAt
	}
	layer.remaining = int(layer.expiresAt - tick)
	stack[idx] = layer
	a.stacks[targetID] = stack

	state.TotalApplied++
	return makeRecord(targetID, layer, idx+1, tick, LayerRefreshed)
}

// appendLocked adds a brand-new layer at the tail with the next sequence.
func (a *BuffStackArbiter) appendLocked(targetID string, state *TargetState, sourceID, buffID string, durationTicks int, tick int64, recordState string) LayerRecord {
	layer := buffLayer{
		sourceID:  sourceID,
		buffID:    buffID,
		remaining: durationTicks,
		expiresAt: tick + int64(durationTicks),
	}
	stack := append(a.stacks[targetID], layer)
	a.stacks[targetID] = stack

	state.Layers = len(stack)
	state.TotalApplied++
	return makeRecord(targetID, layer, len(stack), tick, recordState)
}
