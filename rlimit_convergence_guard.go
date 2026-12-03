package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// RlimitConvergenceGuard keeps the resource limits of one process image and
// converges every change against the hard limit.
type RlimitConvergenceGuard struct {
	cfg RlimitConfig
	mu  sync.Mutex
}

// NewRlimitConvergenceGuard builds an empty guard with the given limits.
func NewRlimitConvergenceGuard(cfg RlimitConfig) *RlimitConvergenceGuard {
	return &RlimitConvergenceGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *RlimitConvergenceGuard) Config() RlimitConfig {
	return g.cfg
}

// RegisterResource registers one resource with its initial limit triple.
func (g *RlimitConvergenceGuard) RegisterResource(name string, soft, hard, inherited uint64) (RlimitTriple, error) {
	return RlimitTriple{}, errNotImplemented
}

// Limits returns the current triple of one resource.
func (g *RlimitConvergenceGuard) Limits(name string) (RlimitTriple, bool) {
	return RlimitTriple{}, false
}

// SetSoftLimit rewrites the baseline soft limit inside the hard limit.
func (g *RlimitConvergenceGuard) SetSoftLimit(name string, value uint64) (RlimitTriple, error) {
	return RlimitTriple{}, errNotImplemented
}

// LowerHardLimit lowers the hard limit of one generation.
func (g *RlimitConvergenceGuard) LowerHardLimit(name string, value uint64) (RlimitTriple, error) {
	return RlimitTriple{}, errNotImplemented
}

// RaiseHardLimit requests a hard limit raise and records the denial.
func (g *RlimitConvergenceGuard) RaiseHardLimit(name string, value uint64, privileged bool) (RlimitTriple, error) {
	return RlimitTriple{}, errNotImplemented
}

// GrantTemporaryBoost raises the effective soft limit for a bounded number of
// logical ticks.
func (g *RlimitConvergenceGuard) GrantTemporaryBoost(name string, value uint64, ticks int) (RlimitTriple, error) {
	return RlimitTriple{}, errNotImplemented
}

// AdvanceTicks moves the logical tick counter and returns the expired boosts.
func (g *RlimitConvergenceGuard) AdvanceTicks(n int) int {
	return 0
}

// ExecSettlement converges the limits handed to the next program image.
func (g *RlimitConvergenceGuard) ExecSettlement() (ExecResult, error) {
	return ExecResult{}, errNotImplemented
}

// Generation returns the current limit generation.
func (g *RlimitConvergenceGuard) Generation() int {
	return 0
}

// AuditEvents lists the append-only audit records in sequence order.
func (g *RlimitConvergenceGuard) AuditEvents() []AuditEvent {
	return nil
}

// Snapshot exports the configuration, the generation and every resource.
func (g *RlimitConvergenceGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard content from one snapshot.
func (g *RlimitConvergenceGuard) Restore(data []byte) error {
	return errNotImplemented
}
