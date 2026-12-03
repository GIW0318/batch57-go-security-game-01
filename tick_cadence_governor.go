package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

var (
	ErrInvalidConfig = errors.New("invalid cadence config")
	ErrFrameOrder    = errors.New("frame number out of order")
	ErrFrameOpen     = errors.New("another frame is open")
	ErrNoFrame       = errors.New("no open frame")
	ErrBudgetRange   = errors.New("budget out of range")
	ErrCatchUpRange  = errors.New("catch-up cap out of range")
	ErrBadSnapshot   = errors.New("malformed cadence snapshot")
)

const maxInt = int(^uint(0) >> 1)

// CadenceConfig carries the fixed tick length, the presentation cadence and
// the initial catch-up cap.
type CadenceConfig struct {
	TickLength   int
	PresentEvery int
	CatchUpCap   int
}

// FrameResult is the outcome of one cadence step.
type FrameResult struct {
	Frame        uint64
	Ticks        int
	FrameTicks   int
	Tick         uint64
	PresentFrame uint64
	Presented    bool
	Debt         int
	Accumulator  int
	Stale        bool
}

// CadenceStats is a consistent view of the cadence counters.
type CadenceStats struct {
	Frames        uint64
	Ticks         uint64
	PresentFrames uint64
	Debt          int
	Accumulator   int
	CatchUpCap    int
	Frame         uint64
	Open          bool
}

type openFrame struct {
	number uint64
	ticks  int
}

// TickCadenceGovernor converts per-present-frame integer budgets into logical
// ticks and keeps the presentation cadence bounded.
type TickCadenceGovernor struct {
	mu sync.Mutex

	cfg             CadenceConfig
	accumulator     int
	tick            uint64
	presentFrame    uint64
	lastPresentTick uint64
	debt            int
	lastSettled     uint64
	current         *openFrame
	settled         map[uint64]FrameResult

	stale       bool
	staleResult FrameResult
}

// NewTickCadenceGovernor builds an empty governor with the given cadence.
func NewTickCadenceGovernor(cfg CadenceConfig) *TickCadenceGovernor {
	return &TickCadenceGovernor{
		cfg:     cfg,
		settled: make(map[uint64]FrameResult),
	}
}

// Config returns the cadence the governor was built with.
func (g *TickCadenceGovernor) Config() CadenceConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetCatchUpCap changes the maximum number of ticks one frame may execute.
func (g *TickCadenceGovernor) SetCatchUpCap(cap int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if cap < 1 {
		return ErrCatchUpRange
	}
	if g.cfg.TickLength < 1 || g.cfg.PresentEvery < 1 {
		return ErrInvalidConfig
	}
	g.cfg.CatchUpCap = cap
	return nil
}

// BeginFrame opens one presentation frame with its integer budget.
func (g *TickCadenceGovernor) BeginFrame(frame uint64, budget int) (FrameResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(g.cfg) {
		return FrameResult{}, ErrInvalidConfig
	}
	if g.current != nil {
		return FrameResult{}, ErrFrameOpen
	}
	if frame <= g.lastSettled {
		if result, ok := g.settled[frame]; ok {
			result.Stale = true
			g.stale = true
			g.staleResult = result
			return result, nil
		}
		return FrameResult{}, ErrFrameOrder
	}
	if g.lastSettled == ^uint64(0) || frame != g.lastSettled+1 {
		return FrameResult{}, ErrFrameOrder
	}
	if budget < 0 || !canAddInt(g.accumulator, budget) {
		return FrameResult{}, ErrBudgetRange
	}

	g.accumulator += budget
	g.current = &openFrame{number: frame}
	g.stale = false
	g.staleResult = FrameResult{}

	return g.openResult(0), nil
}

// AddBudget adds extra integer budget to the open frame.
func (g *TickCadenceGovernor) AddBudget(units int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(g.cfg) {
		return ErrInvalidConfig
	}
	if g.current == nil {
		return ErrNoFrame
	}
	if units < 0 || !canAddInt(g.accumulator, units) {
		return ErrBudgetRange
	}
	g.accumulator += units
	return nil
}

// RunTicks consumes whole ticks from the accumulator under the catch-up cap.
func (g *TickCadenceGovernor) RunTicks() (FrameResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(g.cfg) {
		return FrameResult{}, ErrInvalidConfig
	}
	if g.stale {
		return g.staleResult, nil
	}
	if g.current == nil {
		return FrameResult{}, ErrNoFrame
	}

	available := g.accumulator / g.cfg.TickLength
	remainder := g.accumulator % g.cfg.TickLength
	allowed := g.cfg.CatchUpCap - g.current.ticks
	if allowed < 0 {
		allowed = 0
	}
	execute := available
	if execute > allowed {
		execute = allowed
	}
	excess := available - execute

	if g.debt > maxInt-excess {
		return FrameResult{}, ErrBudgetRange
	}
	if g.tick > ^uint64(0)-uint64(execute) || g.current.ticks > maxInt-execute {
		return FrameResult{}, ErrBudgetRange
	}

	g.accumulator = remainder
	g.debt += excess
	g.tick += uint64(execute)
	g.current.ticks += execute

	return g.openResult(execute), nil
}

// Present settles the open frame and advances the presentation cadence.
func (g *TickCadenceGovernor) Present() (FrameResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(g.cfg) {
		return FrameResult{}, ErrInvalidConfig
	}
	if g.stale {
		return g.staleResult, nil
	}
	if g.current == nil {
		return FrameResult{}, ErrNoFrame
	}

	presentEvery := uint64(g.cfg.PresentEvery)
	elapsed := g.tick - g.lastPresentTick
	advances := elapsed / presentEvery
	nextPresentTick := g.lastPresentTick + advances*presentEvery

	result := g.openResult(0)
	result.PresentFrame = g.presentFrame + advances
	result.Presented = advances > 0
	result.Stale = false

	g.presentFrame = result.PresentFrame
	g.lastPresentTick = nextPresentTick
	g.lastSettled = g.current.number
	g.settled[g.current.number] = result
	g.current = nil
	g.stale = false
	g.staleResult = FrameResult{}

	return result, nil
}

// Pending returns the dropped tick debt.
func (g *TickCadenceGovernor) Pending() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.debt
}

// Tick returns the current logical tick number.
func (g *TickCadenceGovernor) Tick() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tick
}

// PresentFrame returns the current presentation frame number.
func (g *TickCadenceGovernor) PresentFrame() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.presentFrame
}

// Stats returns the current cadence counters.
func (g *TickCadenceGovernor) Stats() CadenceStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := CadenceStats{
		Frames:        g.lastSettled,
		Ticks:         g.tick,
		PresentFrames: g.presentFrame,
		Debt:          g.debt,
		Accumulator:   g.accumulator,
		CatchUpCap:    g.cfg.CatchUpCap,
		Frame:         g.lastSettled,
		Open:          g.current != nil,
	}
	if g.current != nil {
		stats.Frame = g.current.number
	}
	return stats
}

const snapshotVersion = 1

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	State    json.RawMessage `json:"state"`
}

type cadenceSnapshot struct {
	Config          CadenceConfig `json:"config"`
	Accumulator     int           `json:"accumulator"`
	Tick            uint64        `json:"tick"`
	PresentFrame    uint64        `json:"presentFrame"`
	LastPresentTick uint64        `json:"lastPresentTick"`
	Debt            int           `json:"debt"`
	LastSettled     uint64        `json:"lastSettled"`
	Current         *openSnapshot `json:"current,omitempty"`
	Settled         []FrameResult `json:"settled"`
	Stale           bool          `json:"stale"`
	StaleResult     *FrameResult  `json:"staleResult,omitempty"`
}

type openSnapshot struct {
	Frame uint64 `json:"frame"`
	Ticks int    `json:"ticks"`
}

// Snapshot exports the cadence state.
func (g *TickCadenceGovernor) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := cadenceSnapshot{
		Config:          g.cfg,
		Accumulator:     g.accumulator,
		Tick:            g.tick,
		PresentFrame:    g.presentFrame,
		LastPresentTick: g.lastPresentTick,
		Debt:            g.debt,
		LastSettled:     g.lastSettled,
		Stale:           g.stale,
	}
	if g.current != nil {
		state.Current = &openSnapshot{Frame: g.current.number, Ticks: g.current.ticks}
	}
	if g.stale {
		value := g.staleResult
		state.StaleResult = &value
	}
	state.Settled = make([]FrameResult, 0, len(g.settled))
	for _, result := range g.settled {
		state.Settled = append(state.Settled, result)
	}
	sort.Slice(state.Settled, func(i, j int) bool {
		return state.Settled[i].Frame < state.Settled[j].Frame
	})

	stateBytes, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(stateBytes)
	envelopeBytes, err := json.Marshal(snapshotEnvelope{
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		State:    stateBytes,
	})
	if err != nil {
		return nil, err
	}
	return envelopeBytes, nil
}

// Restore loads a snapshot atomically.
func (g *TickCadenceGovernor) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	restored, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	g.cfg = restored.cfg
	g.accumulator = restored.accumulator
	g.tick = restored.tick
	g.presentFrame = restored.presentFrame
	g.lastPresentTick = restored.lastPresentTick
	g.debt = restored.debt
	g.lastSettled = restored.lastSettled
	g.current = restored.current
	g.settled = restored.settled
	g.stale = restored.stale
	g.staleResult = restored.staleResult
	return nil
}

type decodedState struct {
	cfg             CadenceConfig
	accumulator     int
	tick            uint64
	presentFrame    uint64
	lastPresentTick uint64
	debt            int
	lastSettled     uint64
	current         *openFrame
	settled         map[uint64]FrameResult
	stale           bool
	staleResult     FrameResult
}

func decodeSnapshot(data []byte) (decodedState, error) {
	var envelope snapshotEnvelope
	if err := decodeStrict(data, &envelope); err != nil {
		return decodedState{}, err
	}
	if envelope.Version != snapshotVersion || len(envelope.State) == 0 {
		return decodedState{}, ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.State)
	if envelope.Checksum != hex.EncodeToString(sum[:]) {
		return decodedState{}, ErrBadSnapshot
	}

	var snapshot cadenceSnapshot
	if err := decodeStrict(envelope.State, &snapshot); err != nil {
		return decodedState{}, err
	}
	if err := validateSnapshot(snapshot); err != nil {
		return decodedState{}, err
	}

	settled := make(map[uint64]FrameResult, len(snapshot.Settled))
	for _, result := range snapshot.Settled {
		settled[result.Frame] = result
	}
	var current *openFrame
	if snapshot.Current != nil {
		current = &openFrame{number: snapshot.Current.Frame, ticks: snapshot.Current.Ticks}
	}
	staleResult := FrameResult{}
	if snapshot.StaleResult != nil {
		staleResult = *snapshot.StaleResult
	}
	return decodedState{
		cfg:             snapshot.Config,
		accumulator:     snapshot.Accumulator,
		tick:            snapshot.Tick,
		presentFrame:    snapshot.PresentFrame,
		lastPresentTick: snapshot.LastPresentTick,
		debt:            snapshot.Debt,
		lastSettled:     snapshot.LastSettled,
		current:         current,
		settled:         settled,
		stale:           snapshot.Stale,
		staleResult:     staleResult,
	}, nil
}

func validateSnapshot(snapshot cadenceSnapshot) error {
	if !validConfig(snapshot.Config) {
		return ErrBadSnapshot
	}
	if snapshot.Accumulator < 0 || snapshot.Debt < 0 {
		return ErrBadSnapshot
	}
	if snapshot.LastPresentTick > snapshot.Tick {
		return ErrBadSnapshot
	}
	presentEvery := uint64(snapshot.Config.PresentEvery)
	if snapshot.LastPresentTick%presentEvery != 0 ||
		snapshot.PresentFrame != snapshot.LastPresentTick/presentEvery {
		return ErrBadSnapshot
	}
	if snapshot.LastSettled == ^uint64(0) {
		if snapshot.Current != nil {
			return ErrBadSnapshot
		}
	} else if snapshot.Current != nil && snapshot.Current.Frame != snapshot.LastSettled+1 {
		return ErrBadSnapshot
	}
	if snapshot.Current != nil && snapshot.Current.Ticks < 0 {
		return ErrBadSnapshot
	}
	if uint64(len(snapshot.Settled)) != snapshot.LastSettled {
		return ErrBadSnapshot
	}
	if snapshot.Stale {
		if snapshot.StaleResult == nil || snapshot.Current != nil {
			return ErrBadSnapshot
		}
	}

	seen := make(map[uint64]struct{}, len(snapshot.Settled))
	for _, result := range snapshot.Settled {
		if result.Frame == 0 || result.Frame > snapshot.LastSettled {
			return ErrBadSnapshot
		}
		if _, exists := seen[result.Frame]; exists {
			return ErrBadSnapshot
		}
		seen[result.Frame] = struct{}{}
		if result.FrameTicks < 0 || result.Debt < 0 || result.Accumulator < 0 ||
			result.Tick > snapshot.Tick || result.PresentFrame > snapshot.PresentFrame ||
			result.Debt > snapshot.Debt || result.Stale {
			return ErrBadSnapshot
		}
	}
	if snapshot.StaleResult != nil {
		if _, ok := seen[snapshot.StaleResult.Frame]; !ok || !snapshot.StaleResult.Stale {
			return ErrBadSnapshot
		}
	}
	return nil
}

func decodeStrict(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return ErrBadSnapshot
		}
		return err
	}
	return nil
}

func (g *TickCadenceGovernor) openResult(ticks int) FrameResult {
	result := FrameResult{
		Frame:        g.current.number,
		Ticks:        ticks,
		FrameTicks:   g.current.ticks,
		Tick:         g.tick,
		PresentFrame: g.presentFrame,
		Debt:         g.debt,
		Accumulator:  g.accumulator,
	}
	return result
}

func validConfig(cfg CadenceConfig) bool {
	return cfg.TickLength > 0 && cfg.PresentEvery > 0 && cfg.CatchUpCap > 0
}

func canAddInt(left, right int) bool {
	return right >= 0 && left >= 0 && left <= maxInt-right
}
