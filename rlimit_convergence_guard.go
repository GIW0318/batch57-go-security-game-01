package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidResource   = errors.New("invalid resource name")
	ErrResourceExists    = errors.New("resource already registered")
	ErrUnknownResource   = errors.New("resource not registered")
	ErrInvalidLimit      = errors.New("invalid limit value")
	ErrSoftExceedsHard   = errors.New("soft limit exceeds hard limit")
	ErrHardNotDecreasing = errors.New("hard limit would increase")
	ErrHardRaiseDenied   = errors.New("hard limit raise denied")
	ErrInvalidBoost      = errors.New("invalid temporary boost")
	ErrBadSnapshot       = errors.New("malformed limit snapshot")
)

// Audit event kinds.
const (
	KindHardLowered     = "hard_lowered"
	KindSoftClamped     = "soft_clamped"
	KindHardRaiseDenied = "hard_raise_denied"
	KindBoostGranted    = "boost_granted"
	KindBoostExpired    = "boost_expired"
	KindExecSettled     = "exec_settled"
)

// RlimitConfig carries the hard limits of the guard.
type RlimitConfig struct {
	MaxBoostTicks int
	MaxGeneration int
}

// RlimitTriple is the converged soft, hard and inherited limit of one
// resource together with the temporary boost bookkeeping.
type RlimitTriple struct {
	Resource       string
	Soft           uint64
	Hard           uint64
	Inherited      uint64
	BaseSoft       uint64
	BoostActive    bool
	BoostTicksLeft int
	Generation     int
}

// AuditEvent is one append-only record of a limit decision.
type AuditEvent struct {
	Seq        int
	Kind       string
	Resource   string
	From       uint64
	To         uint64
	Generation int
	Privileged bool
}

// ExecResult is the converged image handed to the next program image.
type ExecResult struct {
	ImageGeneration int
	DroppedBoosts   int
	Limits          []RlimitTriple
}

type resourceState struct {
	name           string
	baseSoft       uint64
	hard           uint64
	inherited      uint64
	boostActive    bool
	boostValue     uint64
	boostTicksLeft int
}

func (r *resourceState) effectiveSoft() uint64 {
	if r.boostActive {
		return r.boostValue
	}
	return r.baseSoft
}

// RlimitConvergenceGuard keeps the resource limits of one process image and
// converges every change against the hard limit.
type RlimitConvergenceGuard struct {
	cfg        RlimitConfig
	mu         sync.Mutex
	generation int
	resources  map[string]*resourceState
	events     []AuditEvent
}

// NewRlimitConvergenceGuard builds an empty guard with the given limits.
func NewRlimitConvergenceGuard(cfg RlimitConfig) *RlimitConvergenceGuard {
	return &RlimitConvergenceGuard{cfg: cfg, resources: make(map[string]*resourceState)}
}

// Config returns the limits the guard was built with.
func (g *RlimitConvergenceGuard) Config() RlimitConfig {
	return g.cfg
}

func (g *RlimitConvergenceGuard) tripleLocked(r *resourceState) RlimitTriple {
	return RlimitTriple{
		Resource:       r.name,
		Soft:           r.effectiveSoft(),
		Hard:           r.hard,
		Inherited:      r.inherited,
		BaseSoft:       r.baseSoft,
		BoostActive:    r.boostActive,
		BoostTicksLeft: r.boostTicksLeft,
		Generation:     g.generation,
	}
}

func (g *RlimitConvergenceGuard) appendEventLocked(kind, resource string, from, to uint64, privileged bool) {
	g.events = append(g.events, AuditEvent{
		Seq:        len(g.events) + 1,
		Kind:       kind,
		Resource:   resource,
		From:       from,
		To:         to,
		Generation: g.generation,
		Privileged: privileged,
	})
}

// RegisterResource registers one resource with its initial limit triple.
func (g *RlimitConvergenceGuard) RegisterResource(name string, soft, hard, inherited uint64) (RlimitTriple, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return RlimitTriple{}, ErrInvalidResource
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.resources[trimmed]; ok {
		return RlimitTriple{}, ErrResourceExists
	}
	if hard == 0 || inherited > hard {
		return RlimitTriple{}, ErrInvalidLimit
	}
	if soft > hard {
		return RlimitTriple{}, ErrSoftExceedsHard
	}
	r := &resourceState{name: trimmed, baseSoft: soft, hard: hard, inherited: inherited}
	g.resources[trimmed] = r
	return g.tripleLocked(r), nil
}

// Limits returns the current triple of one resource.
func (g *RlimitConvergenceGuard) Limits(name string) (RlimitTriple, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.resources[strings.TrimSpace(name)]
	if !ok {
		return RlimitTriple{}, false
	}
	return g.tripleLocked(r), true
}

// SetSoftLimit rewrites the baseline soft limit inside the hard limit.
func (g *RlimitConvergenceGuard) SetSoftLimit(name string, value uint64) (RlimitTriple, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.resources[strings.TrimSpace(name)]
	if !ok {
		return RlimitTriple{}, ErrUnknownResource
	}
	if value > r.hard {
		return RlimitTriple{}, ErrSoftExceedsHard
	}
	r.baseSoft = value
	return g.tripleLocked(r), nil
}

// LowerHardLimit lowers the hard limit of one generation.
func (g *RlimitConvergenceGuard) LowerHardLimit(name string, value uint64) (RlimitTriple, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.resources[strings.TrimSpace(name)]
	if !ok {
		return RlimitTriple{}, ErrUnknownResource
	}
	if value == 0 {
		return RlimitTriple{}, ErrInvalidLimit
	}
	if value > r.hard {
		return RlimitTriple{}, ErrHardNotDecreasing
	}
	if value == r.hard {
		return g.tripleLocked(r), nil
	}
	previous := r.hard
	r.hard = value
	g.generation++
	g.appendEventLocked(KindHardLowered, r.name, previous, value, false)
	if r.inherited > value {
		r.inherited = value
	}
	if r.baseSoft > value {
		g.appendEventLocked(KindSoftClamped, r.name, r.baseSoft, value, false)
		r.baseSoft = value
	}
	if r.boostActive && r.boostValue > value {
		g.appendEventLocked(KindSoftClamped, r.name, r.boostValue, value, false)
		r.boostValue = value
	}
	return g.tripleLocked(r), nil
}

// RaiseHardLimit requests a hard limit raise and records the denial.
func (g *RlimitConvergenceGuard) RaiseHardLimit(name string, value uint64, privileged bool) (RlimitTriple, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.resources[strings.TrimSpace(name)]
	if !ok {
		return RlimitTriple{}, ErrUnknownResource
	}
	g.appendEventLocked(KindHardRaiseDenied, r.name, r.hard, value, privileged)
	return g.tripleLocked(r), ErrHardRaiseDenied
}

// GrantTemporaryBoost raises the effective soft limit for a bounded number of
// logical ticks.
func (g *RlimitConvergenceGuard) GrantTemporaryBoost(name string, value uint64, ticks int) (RlimitTriple, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.resources[strings.TrimSpace(name)]
	if !ok {
		return RlimitTriple{}, ErrUnknownResource
	}
	if ticks < 1 || ticks > g.cfg.MaxBoostTicks {
		return RlimitTriple{}, ErrInvalidBoost
	}
	if value > r.hard {
		return RlimitTriple{}, ErrSoftExceedsHard
	}
	if value <= r.baseSoft {
		return RlimitTriple{}, ErrInvalidBoost
	}
	r.boostActive = true
	r.boostValue = value
	r.boostTicksLeft = ticks
	g.appendEventLocked(KindBoostGranted, r.name, r.baseSoft, value, false)
	return g.tripleLocked(r), nil
}

// AdvanceTicks moves the logical tick counter and returns the expired boosts.
func (g *RlimitConvergenceGuard) AdvanceTicks(n int) int {
	if n <= 0 {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	expired := 0
	names := make([]string, 0, len(g.resources))
	for name := range g.resources {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		r := g.resources[name]
		if !r.boostActive {
			continue
		}
		r.boostTicksLeft -= n
		if r.boostTicksLeft > 0 {
			continue
		}
		g.appendEventLocked(KindBoostExpired, r.name, r.boostValue, r.baseSoft, false)
		r.boostActive = false
		r.boostValue = 0
		r.boostTicksLeft = 0
		expired++
	}
	return expired
}

// ExecSettlement converges the limits handed to the next program image.
func (g *RlimitConvergenceGuard) ExecSettlement() (ExecResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	dropped := 0
	names := make([]string, 0, len(g.resources))
	for name := range g.resources {
		names = append(names, name)
	}
	sort.Strings(names)
	g.generation++
	for _, name := range names {
		r := g.resources[name]
		if r.boostActive {
			dropped++
			r.boostActive = false
			r.boostValue = 0
			r.boostTicksLeft = 0
		}
		r.inherited = r.hard
	}
	g.appendEventLocked(KindExecSettled, "", 0, 0, false)
	result := ExecResult{ImageGeneration: g.generation, DroppedBoosts: dropped}
	for _, name := range names {
		result.Limits = append(result.Limits, g.tripleLocked(g.resources[name]))
	}
	return result, nil
}

// Generation returns the current limit generation.
func (g *RlimitConvergenceGuard) Generation() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.generation
}

// AuditEvents lists the append-only audit records in sequence order.
func (g *RlimitConvergenceGuard) AuditEvents() []AuditEvent {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]AuditEvent, len(g.events))
	copy(out, g.events)
	return out
}

type resourceSnapshot struct {
	Name           string `json:"name"`
	BaseSoft       uint64 `json:"base_soft"`
	Hard           uint64 `json:"hard"`
	Inherited      uint64 `json:"inherited"`
	BoostActive    bool   `json:"boost_active"`
	BoostValue     uint64 `json:"boost_value"`
	BoostTicksLeft int    `json:"boost_ticks_left"`
}

type guardSnapshot struct {
	Config     RlimitConfig       `json:"config"`
	Generation int                `json:"generation"`
	Resources  []resourceSnapshot `json:"resources"`
	Events     []AuditEvent       `json:"events"`
}

// Snapshot exports the configuration, the generation and every resource.
func (g *RlimitConvergenceGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap := guardSnapshot{
		Config:     g.cfg,
		Generation: g.generation,
		Events:     append([]AuditEvent(nil), g.events...),
	}
	names := make([]string, 0, len(g.resources))
	for name := range g.resources {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		r := g.resources[name]
		snap.Resources = append(snap.Resources, resourceSnapshot{
			Name:           r.name,
			BaseSoft:       r.baseSoft,
			Hard:           r.hard,
			Inherited:      r.inherited,
			BoostActive:    r.boostActive,
			BoostValue:     r.boostValue,
			BoostTicksLeft: r.boostTicksLeft,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole guard content from one snapshot.
func (g *RlimitConvergenceGuard) Restore(data []byte) error {
	var snap guardSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Generation < 0 {
		return ErrBadSnapshot
	}
	resources := make(map[string]*resourceState, len(snap.Resources))
	for _, rs := range snap.Resources {
		name := strings.TrimSpace(rs.Name)
		if name == "" {
			return ErrBadSnapshot
		}
		if _, ok := resources[name]; ok {
			return ErrBadSnapshot
		}
		if rs.Hard == 0 || rs.Inherited > rs.Hard || rs.BaseSoft > rs.Hard {
			return ErrBadSnapshot
		}
		if rs.BoostActive {
			if rs.BoostValue > rs.Hard || rs.BoostValue <= rs.BaseSoft ||
				rs.BoostTicksLeft < 1 || rs.BoostTicksLeft > snap.Config.MaxBoostTicks {
				return ErrBadSnapshot
			}
		}
		resources[name] = &resourceState{
			name:           name,
			baseSoft:       rs.BaseSoft,
			hard:           rs.Hard,
			inherited:      rs.Inherited,
			boostActive:    rs.BoostActive,
			boostValue:     rs.BoostValue,
			boostTicksLeft: rs.BoostTicksLeft,
		}
	}
	for i, event := range snap.Events {
		if event.Seq != i+1 {
			return ErrBadSnapshot
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.generation = snap.Generation
	g.resources = resources
	g.events = append([]AuditEvent(nil), snap.Events...)
	return nil
}
