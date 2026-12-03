// Package task models a replay input ring: inputs are keyed by player, tick
// and sequence, duplicates are idempotent, out-of-order inputs are reordered
// inside a bounded window, and the watermark only advances through contiguous
// applied ticks.
package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors returned by ReplayInputRing.
var (
	ErrInvalidInput        = errors.New("invalid replay input")
	ErrInputTooLate        = errors.New("input below the watermark")
	ErrInputBeyondWindow   = errors.New("input beyond the reorder window")
	ErrRingFull            = errors.New("replay ring is full")
	ErrPlayerLimit         = errors.New("player limit reached")
	ErrWatermarkRegression = errors.New("watermark cannot move backwards")
	ErrBadSnapshot         = errors.New("malformed replay ring snapshot")
)

// Push statuses.
const (
	InputBuffered     = "buffered"
	InputApplied      = "applied"
	InputLate         = "late"
	InputBeyondWindow = "beyond_window"
	InputRingFull     = "ring_full"
)

// Gap reasons.
const (
	GapLate         = "late"
	GapBeyondWindow = "beyond_window"
	GapRingFull     = "ring_full"
)

// RingConfig carries the hard limits of the module.
type RingConfig struct {
	RingLimit       int
	MaxReorderTicks int64
	MaxPlayers      int
	MaxPayloadBytes int
}

// ReplayInput is one recorded input of one player.
type ReplayInput struct {
	PlayerID string
	Tick     int64
	Seq      int
	Payload  string
}

// PushResult reports how one pushed input was handled.
type PushResult struct {
	Input     ReplayInput
	Status    string
	Watermark int64
	Reason    string
}

// WatermarkUpdate reports one watermark advance.
type WatermarkUpdate struct {
	PlayerID  string
	Previous  int64
	Watermark int64
	Applied   []ReplayInput
	Buffered  int
}

// Gap is one rejected or missing input position.
type Gap struct {
	PlayerID string
	Tick     int64
	Reason   string
}

// PlayerStats reports counters of one player.
type PlayerStats struct {
	PlayerID  string
	Watermark int64
	Buffered  int
	Applied   int
	Gaps      int
}

// RingStats reports counters of the whole ring.
type RingStats struct {
	Players  int
	Buffered int
	Applied  int
	Gaps     int
	Limit    int
}

// ReplayInputRing owns player watermarks, buffered inputs, applied inputs and
// gap records.
type ReplayInputRing struct {
	cfg RingConfig
	mu  sync.Mutex
}

// NewReplayInputRing builds an empty ring with the given limits.
func NewReplayInputRing(cfg RingConfig) *ReplayInputRing {
	return &ReplayInputRing{cfg: cfg}
}

// Config returns the limits the ring was built with.
func (r *ReplayInputRing) Config() RingConfig {
	return r.cfg
}

// PushInput accepts or rejects one replay input.
func (r *ReplayInputRing) PushInput(input ReplayInput) (PushResult, error) {
	return PushResult{}, errNotImplemented
}

// Advance applies contiguous buffered ticks up to the given tick.
func (r *ReplayInputRing) Advance(playerID string, upto int64) (WatermarkUpdate, error) {
	return WatermarkUpdate{}, errNotImplemented
}

// WatermarkOf returns one player's watermark.
func (r *ReplayInputRing) WatermarkOf(playerID string) (int64, bool) {
	return 0, false
}

// BufferedInputs lists one player's buffered inputs ordered by tick and
// sequence.
func (r *ReplayInputRing) BufferedInputs(playerID string) []ReplayInput {
	return nil
}

// AppliedInputs lists one player's applied inputs ordered by tick and
// sequence.
func (r *ReplayInputRing) AppliedInputs(playerID string) []ReplayInput {
	return nil
}

// Gaps lists one player's gap records ordered by tick and reason.
func (r *ReplayInputRing) Gaps(playerID string) []Gap {
	return nil
}

// LookupApplied returns one applied input by identity.
func (r *ReplayInputRing) LookupApplied(playerID string, tick int64, seq int) (ReplayInput, bool) {
	return ReplayInput{}, false
}

// PlayerStats returns counters of one player.
func (r *ReplayInputRing) PlayerStats(playerID string) (PlayerStats, bool) {
	return PlayerStats{}, false
}

// Stats returns counters of the whole ring.
func (r *ReplayInputRing) Stats() RingStats {
	return RingStats{}
}

// Snapshot exports watermarks, buffered inputs, applied inputs and gaps.
func (r *ReplayInputRing) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot; applied inputs are never replayed and buffered
// inputs stay buffered.
func (r *ReplayInputRing) Restore(data []byte) error {
	return errNotImplemented
}
