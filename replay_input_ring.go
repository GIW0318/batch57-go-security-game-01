// Package task models a replay input ring: inputs are keyed by player, tick
// and sequence, duplicates are idempotent, out-of-order inputs are reordered
// inside a bounded window, and the watermark only advances through contiguous
// applied ticks.
package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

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

// snapshotVersion is the only on-disk snapshot layout understood by Restore.
const snapshotVersion = 1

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

// inputKey is the identity of one input inside one player's state.
type inputKey struct {
	tick int64
	seq  int
}

// playerState owns one player's watermark, pending inputs, applied inputs and
// gap records. Maps guarantee each identity is stored at most once.
type playerState struct {
	playerID  string
	watermark int64
	buffered  map[inputKey]ReplayInput
	applied   map[inputKey]ReplayInput
	gaps      []Gap
}

func newPlayerState(playerID string) *playerState {
	return &playerState{
		playerID: playerID,
		buffered: make(map[inputKey]ReplayInput),
		applied:  make(map[inputKey]ReplayInput),
	}
}

func (p *playerState) addGap(tick int64, reason string) {
	p.gaps = append(p.gaps, Gap{PlayerID: p.playerID, Tick: tick, Reason: reason})
}

// sortInputs orders inputs by tick first and sequence second.
func sortInputs(inputs []ReplayInput) {
	sort.SliceStable(inputs, func(i, j int) bool {
		if inputs[i].Tick != inputs[j].Tick {
			return inputs[i].Tick < inputs[j].Tick
		}
		return inputs[i].Seq < inputs[j].Seq
	})
}

func (p *playerState) sortedBuffered() []ReplayInput {
	inputs := make([]ReplayInput, 0, len(p.buffered))
	for _, input := range p.buffered {
		inputs = append(inputs, input)
	}
	sortInputs(inputs)
	return inputs
}

func (p *playerState) sortedApplied() []ReplayInput {
	inputs := make([]ReplayInput, 0, len(p.applied))
	for _, input := range p.applied {
		inputs = append(inputs, input)
	}
	sortInputs(inputs)
	return inputs
}

func (p *playerState) sortedGaps() []Gap {
	gaps := make([]Gap, len(p.gaps))
	copy(gaps, p.gaps)
	sort.SliceStable(gaps, func(i, j int) bool {
		if gaps[i].Tick != gaps[j].Tick {
			return gaps[i].Tick < gaps[j].Tick
		}
		return gaps[i].Reason < gaps[j].Reason
	})
	return gaps
}

// ReplayInputRing owns player watermarks, buffered inputs, applied inputs and
// gap records.
type ReplayInputRing struct {
	cfg     RingConfig
	mu      sync.Mutex
	players map[string]*playerState
}

// NewReplayInputRing builds an empty ring with the given limits.
func NewReplayInputRing(cfg RingConfig) *ReplayInputRing {
	return &ReplayInputRing{
		cfg:     cfg,
		players: make(map[string]*playerState),
	}
}

// Config returns the limits the ring was built with.
func (r *ReplayInputRing) Config() RingConfig {
	return r.cfg
}

// bufferedTotal counts every pending input across all players; RingLimit is a
// hard cap on the whole pending area.
func (r *ReplayInputRing) bufferedTotal() int {
	total := 0
	for _, player := range r.players {
		total += len(player.buffered)
	}
	return total
}

// PushInput accepts or rejects one replay input. Every rejection that belongs
// to a tracked class records one gap and leaves existing state untouched.
func (r *ReplayInputRing) PushInput(input ReplayInput) (PushResult, error) {
	if input.PlayerID == "" || input.Tick <= 0 || input.Seq <= 0 ||
		len(input.Payload) > r.cfg.MaxPayloadBytes {
		return PushResult{Input: input}, ErrInvalidInput
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	player, exists := r.players[input.PlayerID]
	if !exists {
		if len(r.players) >= r.cfg.MaxPlayers {
			return PushResult{Input: input}, ErrPlayerLimit
		}
		player = newPlayerState(input.PlayerID)
		r.players[input.PlayerID] = player
	}

	key := inputKey{tick: input.Tick, seq: input.Seq}

	// Identity dedup is idempotent and takes precedence over every rejection
	// class; the first stored payload is always the canonical one.
	if first, ok := player.applied[key]; ok {
		return PushResult{
			Input:     first,
			Status:    InputApplied,
			Watermark: player.watermark,
		}, nil
	}
	if first, ok := player.buffered[key]; ok {
		return PushResult{
			Input:     first,
			Status:    InputBuffered,
			Watermark: player.watermark,
		}, nil
	}

	// Fresh identity at or below the watermark can never be applied.
	if input.Tick <= player.watermark {
		player.addGap(input.Tick, GapLate)
		return PushResult{
			Input:     input,
			Status:    InputLate,
			Watermark: player.watermark,
			Reason:    GapLate,
		}, ErrInputTooLate
	}

	// The window boundary is inclusive: tick == watermark+MaxReorderTicks is
	// accepted, only a strictly larger tick is beyond the window.
	if input.Tick > player.watermark+r.cfg.MaxReorderTicks {
		player.addGap(input.Tick, GapBeyondWindow)
		return PushResult{
			Input:     input,
			Status:    InputBeyondWindow,
			Watermark: player.watermark,
			Reason:    GapBeyondWindow,
		}, ErrInputBeyondWindow
	}

	// The pending area is a hard global cap; duplicates are handled above, so
	// reaching the cap here means a genuinely new input must be rejected.
	if r.bufferedTotal() >= r.cfg.RingLimit {
		player.addGap(input.Tick, GapRingFull)
		return PushResult{
			Input:     input,
			Status:    InputRingFull,
			Watermark: player.watermark,
			Reason:    GapRingFull,
		}, ErrRingFull
	}

	player.buffered[key] = input
	return PushResult{
		Input:     input,
		Status:    InputBuffered,
		Watermark: player.watermark,
	}, nil
}

// Advance applies contiguous buffered ticks starting at watermark+1. Within a
// tick inputs are applied by ascending sequence; the first tick without any
// pending input stops the advance and the watermark only reaches the last
// tick that actually had inputs applied.
func (r *ReplayInputRing) Advance(playerID string, upto int64) (WatermarkUpdate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	player, exists := r.players[playerID]
	if !exists {
		return WatermarkUpdate{}, ErrInvalidInput
	}
	if upto < 1 {
		return WatermarkUpdate{}, ErrInvalidInput
	}
	if upto < player.watermark {
		return WatermarkUpdate{}, ErrWatermarkRegression
	}

	previous := player.watermark
	applied := make([]ReplayInput, 0)

	for tick := previous + 1; tick <= upto; tick++ {
		group := make([]ReplayInput, 0)
		for key, buffered := range player.buffered {
			if key.tick == tick {
				group = append(group, buffered)
			}
		}
		if len(group) == 0 {
			break
		}
		sortInputs(group)

		for _, input := range group {
			key := inputKey{tick: input.Tick, seq: input.Seq}
			delete(player.buffered, key)
			player.applied[key] = input
			applied = append(applied, input)
		}
		player.watermark = tick
	}

	return WatermarkUpdate{
		PlayerID:  playerID,
		Previous:  previous,
		Watermark: player.watermark,
		Applied:   applied,
		Buffered:  len(player.buffered),
	}, nil
}

// WatermarkOf returns one player's watermark.
func (r *ReplayInputRing) WatermarkOf(playerID string) (int64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	player, exists := r.players[playerID]
	if !exists {
		return 0, false
	}
	return player.watermark, true
}

// BufferedInputs lists one player's buffered inputs ordered by tick and
// sequence.
func (r *ReplayInputRing) BufferedInputs(playerID string) []ReplayInput {
	r.mu.Lock()
	defer r.mu.Unlock()

	player, exists := r.players[playerID]
	if !exists {
		return nil
	}
	return player.sortedBuffered()
}

// AppliedInputs lists one player's applied inputs ordered by tick and
// sequence.
func (r *ReplayInputRing) AppliedInputs(playerID string) []ReplayInput {
	r.mu.Lock()
	defer r.mu.Unlock()

	player, exists := r.players[playerID]
	if !exists {
		return nil
	}
	return player.sortedApplied()
}

// Gaps lists one player's gap records ordered by tick and reason.
func (r *ReplayInputRing) Gaps(playerID string) []Gap {
	r.mu.Lock()
	defer r.mu.Unlock()

	player, exists := r.players[playerID]
	if !exists {
		return nil
	}
	return player.sortedGaps()
}

// LookupApplied returns one applied input by identity.
func (r *ReplayInputRing) LookupApplied(playerID string, tick int64, seq int) (ReplayInput, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	player, exists := r.players[playerID]
	if !exists {
		return ReplayInput{}, false
	}
	input, ok := player.applied[inputKey{tick: tick, seq: seq}]
	return input, ok
}

// PlayerStats returns counters of one player.
func (r *ReplayInputRing) PlayerStats(playerID string) (PlayerStats, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	player, exists := r.players[playerID]
	if !exists {
		return PlayerStats{}, false
	}
	return PlayerStats{
		PlayerID:  player.playerID,
		Watermark: player.watermark,
		Buffered:  len(player.buffered),
		Applied:   len(player.applied),
		Gaps:      len(player.gaps),
	}, true
}

// Stats returns counters of the whole ring.
func (r *ReplayInputRing) Stats() RingStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := RingStats{Limit: r.cfg.RingLimit, Players: len(r.players)}
	for _, player := range r.players {
		stats.Buffered += len(player.buffered)
		stats.Applied += len(player.applied)
		stats.Gaps += len(player.gaps)
	}
	return stats
}

// snapshotFile is the JSON envelope written by Snapshot.
type snapshotFile struct {
	Version int              `json:"version"`
	Players []snapshotPlayer `json:"players"`
}

// snapshotPlayer carries one player's full recoverable state.
type snapshotPlayer struct {
	PlayerID  string        `json:"player_id"`
	Watermark int64         `json:"watermark"`
	Buffered  []ReplayInput `json:"buffered"`
	Applied   []ReplayInput `json:"applied"`
	Gaps      []Gap         `json:"gaps"`
}

// Snapshot exports watermarks, buffered inputs, applied inputs and gaps.
func (r *ReplayInputRing) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	players := make([]*playerState, 0, len(r.players))
	for _, player := range r.players {
		players = append(players, player)
	}
	sort.Slice(players, func(i, j int) bool {
		return players[i].playerID < players[j].playerID
	})

	snapshot := snapshotFile{
		Version: snapshotVersion,
		Players: make([]snapshotPlayer, 0, len(players)),
	}
	for _, player := range players {
		snapshot.Players = append(snapshot.Players, snapshotPlayer{
			PlayerID:  player.playerID,
			Watermark: player.watermark,
			Buffered:  player.sortedBuffered(),
			Applied:   player.sortedApplied(),
			Gaps:      player.sortedGaps(),
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode replay ring snapshot: %w", err)
	}
	return data, nil
}

// Restore loads a snapshot and replaces the current ring state. Buffered
// inputs stay buffered and applied inputs stay applied, so a restored ring
// never applies the same identity twice. Malformed bytes or conflicting
// identities return ErrBadSnapshot.
func (r *ReplayInputRing) Restore(data []byte) error {
	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: invalid JSON: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, snapshot.Version)
	}

	restored := make(map[string]*playerState, len(snapshot.Players))
	for _, record := range snapshot.Players {
		if record.PlayerID == "" || record.Watermark < 0 {
			return fmt.Errorf("%w: invalid player record", ErrBadSnapshot)
		}
		if _, duplicatePlayer := restored[record.PlayerID]; duplicatePlayer {
			return fmt.Errorf("%w: duplicate player %q", ErrBadSnapshot, record.PlayerID)
		}

		player := newPlayerState(record.PlayerID)
		player.watermark = record.Watermark

		for _, input := range record.Buffered {
			if err := validateSnapshotInput(input, record.PlayerID); err != nil {
				return err
			}
			key := inputKey{tick: input.Tick, seq: input.Seq}
			if _, exists := player.buffered[key]; exists {
				return fmt.Errorf("%w: duplicate buffered identity %s tick=%d seq=%d",
					ErrBadSnapshot, record.PlayerID, input.Tick, input.Seq)
			}
			if _, exists := player.applied[key]; exists {
				return fmt.Errorf("%w: identity %s tick=%d seq=%d appears twice",
					ErrBadSnapshot, record.PlayerID, input.Tick, input.Seq)
			}
			player.buffered[key] = input
		}

		for _, input := range record.Applied {
			if err := validateSnapshotInput(input, record.PlayerID); err != nil {
				return err
			}
			key := inputKey{tick: input.Tick, seq: input.Seq}
			if _, exists := player.applied[key]; exists {
				return fmt.Errorf("%w: duplicate applied identity %s tick=%d seq=%d",
					ErrBadSnapshot, record.PlayerID, input.Tick, input.Seq)
			}
			if _, exists := player.buffered[key]; exists {
				return fmt.Errorf("%w: identity %s tick=%d seq=%d exists in both buffered and applied",
					ErrBadSnapshot, record.PlayerID, input.Tick, input.Seq)
			}
			player.applied[key] = input
		}

		for _, gap := range record.Gaps {
			if gap.PlayerID != record.PlayerID || gap.Tick <= 0 || gap.Reason == "" {
				return fmt.Errorf("%w: invalid gap record", ErrBadSnapshot)
			}
			player.gaps = append(player.gaps, gap)
		}

		restored[record.PlayerID] = player
	}

	r.mu.Lock()
	r.players = restored
	r.mu.Unlock()
	return nil
}

// validateSnapshotInput checks the structural invariants of one serialized
// input identity.
func validateSnapshotInput(input ReplayInput, playerID string) error {
	if input.PlayerID != playerID || input.Tick <= 0 || input.Seq <= 0 {
		return fmt.Errorf("%w: invalid input identity for player %q", ErrBadSnapshot, playerID)
	}
	return nil
}
