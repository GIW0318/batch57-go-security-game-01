package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// NewBuffStackArbiter builds the arbiter with the given limits.
func NewBuffStackArbiter(cfg BuffConfig) (*BuffStackArbiter, error) {
	return &BuffStackArbiter{cfg: cfg}, nil
}

// Config returns the limits the arbiter was built with.
func (a *BuffStackArbiter) Config() BuffConfig {
	return a.cfg
}

// RegisterTarget adds one buff holder.
func (a *BuffStackArbiter) RegisterTarget(targetID string) (TargetState, error) {
	return TargetState{}, errNotImplemented
}

// TargetStateOf returns one target record.
func (a *BuffStackArbiter) TargetStateOf(targetID string) (TargetState, bool) {
	return TargetState{}, false
}

// ApplyBuff applies a buff, refreshing instead of stacking the same source.
func (a *BuffStackArbiter) ApplyBuff(targetID, sourceID, buffID string, durationTicks int, tick int64) (LayerRecord, error) {
	return LayerRecord{}, errNotImplemented
}

// RefreshSameSource refreshes an existing same-source layer.
func (a *BuffStackArbiter) RefreshSameSource(targetID, sourceID, buffID string, durationTicks int, tick int64) (LayerRecord, error) {
	return LayerRecord{}, errNotImplemented
}

// StackForeign adds a layer from a source not yet present.
func (a *BuffStackArbiter) StackForeign(targetID, sourceID, buffID string, durationTicks int, tick int64) (LayerRecord, error) {
	return LayerRecord{}, errNotImplemented
}

// ExpireTick removes layers that reached their expiry tick.
func (a *BuffStackArbiter) ExpireTick(targetID string, tick int64) (ExpireResult, error) {
	return ExpireResult{}, errNotImplemented
}

// Dispel removes layers from the last one backwards.
func (a *BuffStackArbiter) Dispel(targetID string, count int, tick int64) (DispelResult, error) {
	return DispelResult{}, errNotImplemented
}

// LayerView lists the stack from the first layer to the last.
func (a *BuffStackArbiter) LayerView(targetID string) []LayerRecord {
	return nil
}

// Snapshot exports targets and their stacks.
func (a *BuffStackArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (a *BuffStackArbiter) Restore(data []byte) error {
	return errNotImplemented
}
