package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidTarget    = errors.New("invalid render target declaration")
	ErrTargetExists     = errors.New("render target already exists")
	ErrTargetNotFound   = errors.New("render target not found")
	ErrTargetLimit      = errors.New("render target limit reached")
	ErrInvalidPassGraph = errors.New("invalid pass graph")
	ErrInvalidBudget    = errors.New("invalid slot budget")
	ErrBudgetExceeded   = errors.New("slot budget exceeded")
	ErrPlanNotReady     = errors.New("alias plan not ready")
	ErrStalePlan        = errors.New("alias plan version mismatch")
	ErrFrameOrder       = errors.New("frame release out of order")
	ErrInvalidPlan      = errors.New("alias plan is not valid")
	ErrBadSnapshot      = errors.New("malformed alias snapshot")
)

// Alias explanations.
const (
	ReasonNewSlot      = "new_slot"
	ReasonReuse        = "reuse"
	ReasonReserved     = "reserved"
	ReasonIncompatible = "incompatible"
	ReasonOverlap      = "overlap"
)

// AliasConfig carries the hard limits of the planner.
type AliasConfig struct {
	MaxTargets int
	MaxSlots   int
}

// TargetDecl is one transient render target declaration.
type TargetDecl struct {
	Name      string
	Width     int
	Height    int
	Format    string
	FirstPass int
	LastPass  int
	Reserved  bool
}

// SlotAssignment maps one target to one physical slot.
type SlotAssignment struct {
	Target string
	Slot   int
}

// AliasPlan is the slot assignment for one pass graph version.
type AliasPlan struct {
	Version     int
	Slots       int
	PassGraph   []int
	Assignments []SlotAssignment
}

// Binding is one frame-scoped target binding.
type Binding struct {
	Target  string
	Slot    int
	Version int
	Frame   int
}

// AliasExplanation explains why a target landed in its slot.
type AliasExplanation struct {
	Target     string
	Slot       int
	SharedWith []string
	Reason     string
}

// RenderTargetAliasPlanner plans transient target aliasing per frame.
type RenderTargetAliasPlanner struct {
	cfg AliasConfig
	mu  sync.Mutex
}

// NewRenderTargetAliasPlanner builds an empty planner with the given limits.
func NewRenderTargetAliasPlanner(cfg AliasConfig) *RenderTargetAliasPlanner {
	return &RenderTargetAliasPlanner{cfg: cfg}
}

// Config returns the limits the planner was built with.
func (p *RenderTargetAliasPlanner) Config() AliasConfig {
	return p.cfg
}

// DeclareTarget registers one transient target with its pass interval.
func (p *RenderTargetAliasPlanner) DeclareTarget(name string, width, height int, format string, fromPass, toPass int, reserved bool) (TargetDecl, error) {
	return TargetDecl{}, errNotImplemented
}

// RemoveTarget removes one declaration and invalidates the plan.
func (p *RenderTargetAliasPlanner) RemoveTarget(name string) error {
	return errNotImplemented
}

// UpdatePassGraph replaces the active pass set and returns the new plan version.
func (p *RenderTargetAliasPlanner) UpdatePassGraph(activePasses []int) (int, error) {
	return 0, errNotImplemented
}

// SetBudget changes the physical slot budget.
func (p *RenderTargetAliasPlanner) SetBudget(maxSlots int) error {
	return errNotImplemented
}

// Plan builds the alias plan for the current declarations.
func (p *RenderTargetAliasPlanner) Plan() (AliasPlan, error) {
	return AliasPlan{}, errNotImplemented
}

// Assign binds one target to its planned slot for the current frame.
func (p *RenderTargetAliasPlanner) Assign(target string, planVersion int) (Binding, error) {
	return Binding{}, errNotImplemented
}

// ReleaseFrame settles one frame and clears its bindings.
func (p *RenderTargetAliasPlanner) ReleaseFrame(frame int) error {
	return errNotImplemented
}

// ExplainAlias explains the slot of one target.
func (p *RenderTargetAliasPlanner) ExplainAlias(target string) (AliasExplanation, bool) {
	return AliasExplanation{}, false
}

// ValidatePlan checks one plan against declarations and the current version.
func (p *RenderTargetAliasPlanner) ValidatePlan(plan AliasPlan) error {
	return errNotImplemented
}

// TargetOf returns one target declaration.
func (p *RenderTargetAliasPlanner) TargetOf(name string) (TargetDecl, bool) {
	return TargetDecl{}, false
}

// BindingOf returns the current frame binding of one target.
func (p *RenderTargetAliasPlanner) BindingOf(target string) (Binding, bool) {
	return Binding{}, false
}

// Snapshot exports declarations, plan and bindings.
func (p *RenderTargetAliasPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (p *RenderTargetAliasPlanner) Restore(data []byte) error {
	return errNotImplemented
}
