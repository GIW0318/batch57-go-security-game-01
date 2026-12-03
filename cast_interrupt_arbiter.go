package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

var (
	ErrInvalidSpell     = errors.New("invalid spell")
	ErrSpellExists      = errors.New("spell already registered")
	ErrSpellNotFound    = errors.New("spell not found")
	ErrSpellLimit       = errors.New("spell limit reached")
	ErrCastTicksRange   = errors.New("cast ticks outside range")
	ErrResistanceRange  = errors.New("resistance outside range")
	ErrCooldownRange    = errors.New("cooldown ticks outside range")
	ErrInvalidCaster    = errors.New("invalid caster")
	ErrCasterLimit      = errors.New("caster limit reached")
	ErrCasterNotFound   = errors.New("caster not found")
	ErrAlreadyCasting   = errors.New("caster already casting")
	ErrCasterCooldown   = errors.New("caster in interrupt cooldown")
	ErrInvalidTicks     = errors.New("invalid tick count")
	ErrInvalidInterrupt = errors.New("invalid interrupt event")
	ErrPriorityRange    = errors.New("interrupt priority outside range")
	ErrNoActiveCast     = errors.New("no active cast")
	ErrBadSnapshot      = errors.New("malformed cast snapshot")
)

// Cast states.
const (
	CastIdle        = "idle"
	CastCasting     = "casting"
	CastCompleted   = "completed"
	CastInterrupted = "interrupted"
)

// CastConfig carries the hard limits of the arbiter.
type CastConfig struct {
	MaxSpells        int
	MaxCasters       int
	MaxCastTicks     int
	MaxCooldownTicks int
	MaxResistance    int
	MaxPriority      int
}

// SpellSpec is one registered spell.
type SpellSpec struct {
	SpellID       string
	CastTicks     int
	Resistance    int
	CooldownTicks int
}

// Cast is one caster and its cast bar or cooldown.
type Cast struct {
	CasterID          string
	SpellID           string
	State             string
	Remaining         int
	CooldownRemaining int
	Resistance        int
	InterruptedBy     string
}

// InterruptEvent is one submitted interrupt.
type InterruptEvent struct {
	SourceID string
	Priority int
	Kind     string
}

// InterruptResult reports one interrupt submission.
type InterruptResult struct {
	CasterID      string
	SourceID      string
	Applied       bool
	Resisted      bool
	State         string
	Resistance    int
	Priority      int
	CooldownTicks int
}

// FrameResult reports one resolved frame.
type FrameResult struct {
	CasterID        string
	Applied         bool
	WinningSourceID string
	Priority        int
	Resisted        int
	State           string
	CooldownTicks   int
}

// CastInterruptArbiter owns spell specs and per-caster cast records.
type CastInterruptArbiter struct {
	cfg    CastConfig
	mu     sync.Mutex
	spells map[string]SpellSpec
	casts  map[string]*Cast
}

// NewCastInterruptArbiter builds an empty arbiter with the given limits.
func NewCastInterruptArbiter(cfg CastConfig) *CastInterruptArbiter {
	return &CastInterruptArbiter{
		cfg:    cfg,
		spells: make(map[string]SpellSpec),
		casts:  make(map[string]*Cast),
	}
}

// Config returns the limits the arbiter was built with.
func (a *CastInterruptArbiter) Config() CastConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// RegisterSpell adds one spell definition.
func (a *CastInterruptArbiter) RegisterSpell(spellID string, castTicks, resistance, cooldownTicks int) (SpellSpec, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if strings.TrimSpace(spellID) == "" {
		return SpellSpec{}, ErrInvalidSpell
	}
	if castTicks < 1 || castTicks > a.cfg.MaxCastTicks {
		return SpellSpec{}, ErrCastTicksRange
	}
	if resistance < 0 || resistance > a.cfg.MaxResistance {
		return SpellSpec{}, ErrResistanceRange
	}
	if cooldownTicks < 0 || cooldownTicks > a.cfg.MaxCooldownTicks {
		return SpellSpec{}, ErrCooldownRange
	}
	if _, exists := a.spells[spellID]; exists {
		return SpellSpec{}, ErrSpellExists
	}
	if len(a.spells) >= a.cfg.MaxSpells {
		return SpellSpec{}, ErrSpellLimit
	}
	spec := SpellSpec{
		SpellID:       spellID,
		CastTicks:     castTicks,
		Resistance:    resistance,
		CooldownTicks: cooldownTicks,
	}
	a.spells[spellID] = spec
	return spec, nil
}

// BeginCast starts one cast for a caster.
func (a *CastInterruptArbiter) BeginCast(casterID, spellID string) (Cast, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if strings.TrimSpace(casterID) == "" {
		return Cast{}, ErrInvalidCaster
	}
	spec, ok := a.spells[spellID]
	if !ok {
		return Cast{}, ErrSpellNotFound
	}
	cast, exists := a.casts[casterID]
	if exists {
		if cast.State == CastCasting {
			return Cast{}, ErrAlreadyCasting
		}
		if cast.CooldownRemaining > 0 {
			return Cast{}, ErrCasterCooldown
		}
	} else {
		if len(a.casts) >= a.cfg.MaxCasters {
			return Cast{}, ErrCasterLimit
		}
		cast = &Cast{CasterID: casterID}
		a.casts[casterID] = cast
	}
	cast.SpellID = spellID
	cast.State = CastCasting
	cast.Remaining = spec.CastTicks
	cast.CooldownRemaining = 0
	cast.Resistance = spec.Resistance
	cast.InterruptedBy = ""
	return *cast, nil
}

// AdvanceCast moves the cast bar or the interrupt cooldown forward.
func (a *CastInterruptArbiter) AdvanceCast(casterID string, ticks int) (Cast, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ticks <= 0 {
		return Cast{}, ErrInvalidTicks
	}
	cast, ok := a.casts[casterID]
	if !ok {
		return Cast{}, ErrCasterNotFound
	}
	switch cast.State {
	case CastCasting:
		cast.Remaining -= ticks
		if cast.Remaining <= 0 {
			cast.Remaining = 0
			cast.State = CastCompleted
		}
	case CastInterrupted:
		cast.CooldownRemaining -= ticks
		if cast.CooldownRemaining <= 0 {
			cast.CooldownRemaining = 0
			cast.State = CastIdle
		}
	}
	return *cast, nil
}

// Interrupt submits one interrupt against the current cast.
func (a *CastInterruptArbiter) Interrupt(casterID string, event InterruptEvent) (InterruptResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.validateEvent(event); err != nil {
		return InterruptResult{}, err
	}
	cast, ok := a.casts[casterID]
	if !ok {
		return InterruptResult{}, ErrCasterNotFound
	}
	if cast.State != CastCasting {
		return InterruptResult{}, ErrNoActiveCast
	}
	result := InterruptResult{
		CasterID:   casterID,
		SourceID:   event.SourceID,
		Resistance: cast.Resistance,
		Priority:   event.Priority,
	}
	if event.Priority < cast.Resistance {
		result.Resisted = true
		result.State = cast.State
		result.CooldownTicks = cast.CooldownRemaining
		return result, nil
	}
	spec := a.spells[cast.SpellID]
	cast.State = CastInterrupted
	cast.Remaining = 0
	cast.CooldownRemaining = spec.CooldownTicks
	cast.InterruptedBy = event.SourceID
	result.Applied = true
	result.State = cast.State
	result.CooldownTicks = cast.CooldownRemaining
	return result, nil
}

// ResolveFrame advances one frame and resolves all interrupts in it.
func (a *CastInterruptArbiter) ResolveFrame(casterID string, ticks int, events []InterruptEvent) (FrameResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ticks <= 0 {
		return FrameResult{}, ErrInvalidTicks
	}
	for _, event := range events {
		if err := a.validateEvent(event); err != nil {
			return FrameResult{}, err
		}
	}
	cast, ok := a.casts[casterID]
	if !ok {
		return FrameResult{}, ErrCasterNotFound
	}
	if cast.State != CastCasting {
		return FrameResult{}, ErrNoActiveCast
	}
	cast.Remaining -= ticks
	if cast.Remaining <= 0 {
		cast.Remaining = 0
		cast.State = CastCompleted
		return FrameResult{CasterID: casterID, State: cast.State}, nil
	}
	result := FrameResult{CasterID: casterID, State: cast.State}
	if len(events) == 0 {
		return result, nil
	}
	winner := events[0]
	for _, event := range events[1:] {
		if event.Priority > winner.Priority ||
			(event.Priority == winner.Priority && event.SourceID < winner.SourceID) {
			winner = event
		}
	}
	result.WinningSourceID = winner.SourceID
	result.Priority = winner.Priority
	if winner.Priority < cast.Resistance {
		result.Resisted = len(events)
		return result, nil
	}
	spec := a.spells[cast.SpellID]
	cast.State = CastInterrupted
	cast.Remaining = 0
	cast.CooldownRemaining = spec.CooldownTicks
	cast.InterruptedBy = winner.SourceID
	result.Applied = true
	result.Resisted = len(events) - 1
	result.State = cast.State
	result.CooldownTicks = cast.CooldownRemaining
	return result, nil
}

// ShiftResistance changes the current effective resistance of one cast.
func (a *CastInterruptArbiter) ShiftResistance(casterID string, delta int) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cast, ok := a.casts[casterID]
	if !ok {
		return 0, ErrCasterNotFound
	}
	if cast.State != CastCasting {
		return 0, ErrNoActiveCast
	}
	resistance := cast.Resistance + delta
	if resistance < 0 {
		resistance = 0
	}
	if resistance > a.cfg.MaxResistance {
		resistance = a.cfg.MaxResistance
	}
	cast.Resistance = resistance
	return resistance, nil
}

// CastStateOf returns one caster record.
func (a *CastInterruptArbiter) CastStateOf(casterID string) (Cast, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cast, ok := a.casts[casterID]
	if !ok {
		return Cast{}, false
	}
	return *cast, true
}

// CooldownOf reports the remaining interrupt cooldown of one caster.
func (a *CastInterruptArbiter) CooldownOf(casterID string) (int, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cast, ok := a.casts[casterID]
	if !ok {
		return 0, false
	}
	return cast.CooldownRemaining, true
}

func (a *CastInterruptArbiter) validateEvent(event InterruptEvent) error {
	if strings.TrimSpace(event.SourceID) == "" {
		return ErrInvalidInterrupt
	}
	if event.Priority < 0 || event.Priority > a.cfg.MaxPriority {
		return ErrPriorityRange
	}
	return nil
}

type castSnapshot struct {
	Config CastConfig           `json:"config"`
	Spells map[string]SpellSpec `json:"spells"`
	Casts  map[string]Cast      `json:"casts"`
}

// Snapshot exports spells and cast records.
func (a *CastInterruptArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	snap := castSnapshot{
		Config: a.cfg,
		Spells: make(map[string]SpellSpec, len(a.spells)),
		Casts:  make(map[string]Cast, len(a.casts)),
	}
	for id, spec := range a.spells {
		snap.Spells[id] = spec
	}
	for id, cast := range a.casts {
		snap.Casts[id] = *cast
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (a *CastInterruptArbiter) Restore(data []byte) error {
	var snap castSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Spells == nil || snap.Casts == nil {
		return ErrBadSnapshot
	}
	cfg := snap.Config
	if cfg.MaxSpells < 0 || cfg.MaxCasters < 0 || cfg.MaxCastTicks < 0 ||
		cfg.MaxCooldownTicks < 0 || cfg.MaxResistance < 0 || cfg.MaxPriority < 0 {
		return ErrBadSnapshot
	}
	if len(snap.Spells) > cfg.MaxSpells || len(snap.Casts) > cfg.MaxCasters {
		return ErrBadSnapshot
	}
	for id, spec := range snap.Spells {
		if id != spec.SpellID || strings.TrimSpace(spec.SpellID) == "" ||
			spec.CastTicks < 1 || spec.CastTicks > cfg.MaxCastTicks ||
			spec.Resistance < 0 || spec.Resistance > cfg.MaxResistance ||
			spec.CooldownTicks < 0 || spec.CooldownTicks > cfg.MaxCooldownTicks {
			return ErrBadSnapshot
		}
	}
	for id, cast := range snap.Casts {
		if id != cast.CasterID || strings.TrimSpace(cast.CasterID) == "" {
			return ErrBadSnapshot
		}
		switch cast.State {
		case CastIdle, CastCasting, CastCompleted, CastInterrupted:
		default:
			return ErrBadSnapshot
		}
		if _, ok := snap.Spells[cast.SpellID]; !ok {
			return ErrBadSnapshot
		}
		if cast.Remaining < 0 || cast.Remaining > cfg.MaxCastTicks ||
			cast.CooldownRemaining < 0 || cast.CooldownRemaining > cfg.MaxCooldownTicks ||
			cast.Resistance < 0 || cast.Resistance > cfg.MaxResistance {
			return ErrBadSnapshot
		}
	}
	spells := make(map[string]SpellSpec, len(snap.Spells))
	for id, spec := range snap.Spells {
		spells[id] = spec
	}
	casts := make(map[string]*Cast, len(snap.Casts))
	for id, cast := range snap.Casts {
		copied := cast
		casts[id] = &copied
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = cfg
	a.spells = spells
	a.casts = casts
	return nil
}
