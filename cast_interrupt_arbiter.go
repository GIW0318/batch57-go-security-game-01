package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg CastConfig
	mu  sync.Mutex
}

// NewCastInterruptArbiter builds an empty arbiter with the given limits.
func NewCastInterruptArbiter(cfg CastConfig) *CastInterruptArbiter {
	return &CastInterruptArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *CastInterruptArbiter) Config() CastConfig {
	return a.cfg
}

// RegisterSpell adds one spell definition.
func (a *CastInterruptArbiter) RegisterSpell(spellID string, castTicks, resistance, cooldownTicks int) (SpellSpec, error) {
	return SpellSpec{}, errNotImplemented
}

// BeginCast starts one cast for a caster.
func (a *CastInterruptArbiter) BeginCast(casterID, spellID string) (Cast, error) {
	return Cast{}, errNotImplemented
}

// AdvanceCast moves the cast bar or the interrupt cooldown forward.
func (a *CastInterruptArbiter) AdvanceCast(casterID string, ticks int) (Cast, error) {
	return Cast{}, errNotImplemented
}

// Interrupt submits one interrupt against the current cast.
func (a *CastInterruptArbiter) Interrupt(casterID string, event InterruptEvent) (InterruptResult, error) {
	return InterruptResult{}, errNotImplemented
}

// ResolveFrame advances one frame and resolves all interrupts in it.
func (a *CastInterruptArbiter) ResolveFrame(casterID string, ticks int, events []InterruptEvent) (FrameResult, error) {
	return FrameResult{}, errNotImplemented
}

// ShiftResistance changes the current effective resistance of one cast.
func (a *CastInterruptArbiter) ShiftResistance(casterID string, delta int) (int, error) {
	return 0, errNotImplemented
}

// CastStateOf returns one caster record.
func (a *CastInterruptArbiter) CastStateOf(casterID string) (Cast, bool) {
	return Cast{}, false
}

// CooldownOf reports the remaining interrupt cooldown of one caster.
func (a *CastInterruptArbiter) CooldownOf(casterID string) (int, bool) {
	return 0, false
}

// Snapshot exports spells and cast records.
func (a *CastInterruptArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (a *CastInterruptArbiter) Restore(data []byte) error {
	return errNotImplemented
}
