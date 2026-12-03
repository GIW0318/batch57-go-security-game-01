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

const (
	snapshotMagic  = "gsb/batch57-go-game-render-10/render-target-alias-planner"
	snapshotFormat = 1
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

type aliasSlot struct {
	id       int
	reserved bool
	members  []TargetDecl
}

type snapshotDocument struct {
	Magic     string       `json:"magic"`
	Format    int          `json:"format"`
	Config    AliasConfig  `json:"config"`
	Budget    int          `json:"budget"`
	Version   int          `json:"version"`
	Frame     int          `json:"frame"`
	PassGraph []int        `json:"pass_graph"`
	Targets   []TargetDecl `json:"targets"`
	Plan      *AliasPlan   `json:"plan,omitempty"`
	Bindings  []Binding    `json:"bindings"`
}

// RenderTargetAliasPlanner plans transient target aliasing per frame.
type RenderTargetAliasPlanner struct {
	cfg       AliasConfig
	mu        sync.Mutex
	targets   map[string]TargetDecl
	passGraph []int
	budget    int
	version   int
	frame     int
	plan      *AliasPlan
	bindings  map[string]Binding
}

// NewRenderTargetAliasPlanner builds an empty planner with the given limits.
func NewRenderTargetAliasPlanner(cfg AliasConfig) *RenderTargetAliasPlanner {
	return &RenderTargetAliasPlanner{
		cfg:      cfg,
		targets:  make(map[string]TargetDecl),
		bindings: make(map[string]Binding),
		budget:   cfg.MaxSlots,
		frame:    1,
	}
}

// Config returns the limits the planner was built with.
func (p *RenderTargetAliasPlanner) Config() AliasConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// DeclareTarget registers one transient target with its pass interval.
func (p *RenderTargetAliasPlanner) DeclareTarget(name string, width, height int, format string, fromPass, toPass int, reserved bool) (TargetDecl, error) {
	if err := validateTargetDeclaration(name, format, width, height, fromPass, toPass); err != nil {
		return TargetDecl{}, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.targets[name]; exists {
		return TargetDecl{}, ErrTargetExists
	}
	if len(p.targets) >= p.cfg.MaxTargets {
		return TargetDecl{}, ErrTargetLimit
	}

	decl := TargetDecl{
		Name:      name,
		Width:     width,
		Height:    height,
		Format:    format,
		FirstPass: fromPass,
		LastPass:  toPass,
		Reserved:  reserved,
	}
	p.targets[name] = decl
	p.invalidateLocked()
	return decl, nil
}

// RemoveTarget removes one declaration and invalidates the plan.
func (p *RenderTargetAliasPlanner) RemoveTarget(name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.targets[name]; !ok {
		return ErrTargetNotFound
	}

	delete(p.targets, name)
	p.invalidateLocked()
	return nil
}

// UpdatePassGraph replaces the active pass set and returns the new plan version.
func (p *RenderTargetAliasPlanner) UpdatePassGraph(activePasses []int) (int, error) {
	if err := validatePassGraph(activePasses, false); err != nil {
		return 0, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.passGraph = cloneInts(activePasses)
	p.invalidateLocked()
	return p.version, nil
}

// SetBudget changes the physical slot budget.
func (p *RenderTargetAliasPlanner) SetBudget(maxSlots int) error {
	if maxSlots <= 0 {
		return ErrInvalidBudget
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.budget = maxSlots
	p.invalidateLocked()
	return nil
}

// Plan builds the alias plan for the current declarations.
func (p *RenderTargetAliasPlanner) Plan() (AliasPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	plan, err := p.buildPlanLocked()
	if err != nil {
		return AliasPlan{}, err
	}

	p.plan = cloneAliasPlan(&plan)
	return *cloneAliasPlan(&plan), nil
}

// Assign binds one target to its planned slot for the current frame.
func (p *RenderTargetAliasPlanner) Assign(target string, planVersion int) (Binding, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if planVersion != p.version {
		return Binding{}, ErrStalePlan
	}
	if p.plan == nil || p.plan.Version != planVersion {
		return Binding{}, ErrPlanNotReady
	}
	if _, ok := p.targets[target]; !ok {
		return Binding{}, ErrTargetNotFound
	}

	if existing, ok := p.bindings[target]; ok && existing.Frame == p.frame {
		return existing, nil
	}

	slot := 0
	for _, assignment := range p.plan.Assignments {
		if assignment.Target == target {
			slot = assignment.Slot
			break
		}
	}
	if slot == 0 {
		return Binding{}, ErrInvalidPlan
	}

	binding := Binding{
		Target:  target,
		Slot:    slot,
		Version: planVersion,
		Frame:   p.frame,
	}
	p.bindings[target] = binding
	return binding, nil
}

// ReleaseFrame settles one frame and clears its bindings.
func (p *RenderTargetAliasPlanner) ReleaseFrame(frame int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if frame != p.frame {
		return ErrFrameOrder
	}

	clear(p.bindings)
	p.frame++
	return nil
}

// ExplainAlias explains the slot of one target.
func (p *RenderTargetAliasPlanner) ExplainAlias(target string) (AliasExplanation, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	decl, ok := p.targets[target]
	if !ok {
		return AliasExplanation{}, false
	}

	_, slots := allocateSlots(p.targets)
	for _, slot := range slots {
		for _, member := range slot.members {
			if member.Name != target {
				continue
			}

			sharedWith := make([]string, 0, len(slot.members)-1)
			for _, other := range slot.members {
				if other.Name != target {
					sharedWith = append(sharedWith, other.Name)
				}
			}

			reason := ReasonNewSlot
			switch {
			case decl.Reserved:
				reason = ReasonReserved
			case len(slot.members) > 1:
				reason = ReasonReuse
			}

			return AliasExplanation{
				Target:     target,
				Slot:       slot.id,
				SharedWith: sharedWith,
				Reason:     reason,
			}, true
		}
	}

	return AliasExplanation{}, false
}

// ValidatePlan checks one plan against declarations and the current version.
func (p *RenderTargetAliasPlanner) ValidatePlan(plan AliasPlan) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	return validatePlanAgainstState(plan, p.targets, p.passGraph, p.version, p.budget)
}

// TargetOf returns one target declaration.
func (p *RenderTargetAliasPlanner) TargetOf(name string) (TargetDecl, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	target, ok := p.targets[name]
	return target, ok
}

// BindingOf returns the current frame binding of one target.
func (p *RenderTargetAliasPlanner) BindingOf(target string) (Binding, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	binding, ok := p.bindings[target]
	return binding, ok
}

// Snapshot exports declarations, plan and bindings.
func (p *RenderTargetAliasPlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	document := snapshotDocument{
		Magic:     snapshotMagic,
		Format:    snapshotFormat,
		Config:    p.cfg,
		Budget:    p.budget,
		Version:   p.version,
		Frame:     p.frame,
		PassGraph: cloneInts(p.passGraph),
		Targets:   snapshotTargets(p.targets),
		Bindings:  snapshotBindings(p.bindings),
	}
	if p.plan != nil {
		document.Plan = cloneAliasPlan(p.plan)
	}

	data, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("marshal alias snapshot: %w", err)
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (p *RenderTargetAliasPlanner) Restore(data []byte) error {
	document, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.cfg = document.Config
	p.targets = make(map[string]TargetDecl, len(document.Targets))
	for _, target := range document.Targets {
		p.targets[target.Name] = target
	}
	p.passGraph = cloneInts(document.PassGraph)
	p.budget = document.Budget
	p.version = document.Version
	p.frame = document.Frame
	p.bindings = make(map[string]Binding, len(document.Bindings))
	for _, binding := range document.Bindings {
		p.bindings[binding.Target] = binding
	}
	if document.Plan != nil {
		p.plan = cloneAliasPlan(document.Plan)
	} else {
		p.plan = nil
	}
	return nil
}

func (p *RenderTargetAliasPlanner) buildPlanLocked() (AliasPlan, error) {
	assignments, slots := allocateSlots(p.targets)
	if len(slots) > p.budget {
		return AliasPlan{}, ErrBudgetExceeded
	}

	return AliasPlan{
		Version:     p.version,
		Slots:       len(slots),
		PassGraph:   cloneInts(p.passGraph),
		Assignments: assignments,
	}, nil
}

func (p *RenderTargetAliasPlanner) invalidateLocked() {
	p.version++
	p.plan = nil
	clear(p.bindings)
}

func validateTargetDeclaration(name, format string, width, height, firstPass, lastPass int) error {
	if strings.TrimSpace(name) == "" || strings.TrimSpace(format) == "" {
		return ErrInvalidTarget
	}
	if width <= 0 || height <= 0 || firstPass < 1 || lastPass < firstPass {
		return ErrInvalidTarget
	}
	return nil
}

func validatePassGraph(passes []int, allowEmpty bool) error {
	if !allowEmpty && len(passes) == 0 {
		return ErrInvalidPassGraph
	}

	seen := make(map[int]struct{}, len(passes))
	for _, pass := range passes {
		if pass <= 0 {
			return ErrInvalidPassGraph
		}
		if _, exists := seen[pass]; exists {
			return ErrInvalidPassGraph
		}
		seen[pass] = struct{}{}
	}
	return nil
}

func sortedTargetNames(targets map[string]TargetDecl) []string {
	names := make([]string, 0, len(targets))
	for name := range targets {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		left := targets[names[i]]
		right := targets[names[j]]
		if left.FirstPass != right.FirstPass {
			return left.FirstPass < right.FirstPass
		}
		return names[i] < names[j]
	})
	return names
}

func allocateSlots(targets map[string]TargetDecl) ([]SlotAssignment, []aliasSlot) {
	names := sortedTargetNames(targets)
	slots := make([]aliasSlot, 0)
	assignments := make([]SlotAssignment, 0, len(names))

	for _, name := range names {
		target := targets[name]
		chosen := -1

		if !target.Reserved {
			for index := range slots {
				if slots[index].reserved {
					continue
				}

				compatible := true
				for _, member := range slots[index].members {
					if !canShareTargets(target, member) {
						compatible = false
						break
					}
				}
				if compatible {
					chosen = index
					break
				}
			}
		}

		if chosen == -1 {
			slots = append(slots, aliasSlot{
				id:       len(slots) + 1,
				reserved: target.Reserved,
				members:  []TargetDecl{target},
			})
			chosen = len(slots) - 1
		} else {
			slots[chosen].members = append(slots[chosen].members, target)
		}

		assignments = append(assignments, SlotAssignment{
			Target: name,
			Slot:   slots[chosen].id,
		})
	}

	return assignments, slots
}

func canShareTargets(left, right TargetDecl) bool {
	return !left.Reserved &&
		!right.Reserved &&
		left.Width == right.Width &&
		left.Height == right.Height &&
		left.Format == right.Format &&
		!intervalsOverlap(left.FirstPass, left.LastPass, right.FirstPass, right.LastPass)
}

func intervalsOverlap(leftFirst, leftLast, rightFirst, rightLast int) bool {
	return leftFirst <= rightLast && rightFirst <= leftLast
}

func validatePlanAgainstState(plan AliasPlan, targets map[string]TargetDecl, passGraph []int, version, budget int) error {
	if plan.Version != version {
		return ErrInvalidPlan
	}
	if !equalIntSlices(plan.PassGraph, passGraph) {
		return ErrInvalidPlan
	}
	if plan.Slots < 0 || plan.Slots > budget {
		return ErrInvalidPlan
	}
	if len(plan.Assignments) != len(targets) {
		return ErrInvalidPlan
	}

	assigned := make(map[string]int, len(plan.Assignments))
	membersBySlot := make(map[int][]TargetDecl, plan.Slots)
	for _, assignment := range plan.Assignments {
		target, ok := targets[assignment.Target]
		if !ok || assignment.Slot < 1 || assignment.Slot > plan.Slots {
			return ErrInvalidPlan
		}
		if _, duplicated := assigned[assignment.Target]; duplicated {
			return ErrInvalidPlan
		}
		assigned[assignment.Target] = assignment.Slot
		membersBySlot[assignment.Slot] = append(membersBySlot[assignment.Slot], target)
	}

	if len(assigned) != len(targets) {
		return ErrInvalidPlan
	}
	for slot := 1; slot <= plan.Slots; slot++ {
		members := membersBySlot[slot]
		if len(members) == 0 {
			return ErrInvalidPlan
		}

		for i := 0; i < len(members); i++ {
			left := members[i]
			if left.Reserved && len(members) != 1 {
				return ErrInvalidPlan
			}
			for j := i + 1; j < len(members); j++ {
				right := members[j]
				if !canShareTargets(left, right) {
					return ErrInvalidPlan
				}
			}
		}
	}

	return nil
}

func decodeSnapshot(data []byte) (*snapshotDocument, error) {
	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	if document.Magic != snapshotMagic || document.Format != snapshotFormat {
		return nil, ErrBadSnapshot
	}
	if document.Version < 0 || document.Frame < 1 || document.Budget < 0 {
		return nil, ErrBadSnapshot
	}
	if err := validatePassGraph(document.PassGraph, true); err != nil {
		return nil, ErrBadSnapshot
	}

	targets := make(map[string]TargetDecl, len(document.Targets))
	for _, target := range document.Targets {
		if err := validateTargetDeclaration(target.Name, target.Format, target.Width, target.Height, target.FirstPass, target.LastPass); err != nil {
			return nil, ErrBadSnapshot
		}
		if _, exists := targets[target.Name]; exists {
			return nil, ErrBadSnapshot
		}
		targets[target.Name] = target
	}
	if document.Config.MaxTargets >= 0 && len(document.Targets) > document.Config.MaxTargets {
		return nil, ErrBadSnapshot
	}

	boundTargets := make(map[string]struct{}, len(document.Bindings))
	for _, binding := range document.Bindings {
		if _, ok := targets[binding.Target]; !ok {
			return nil, ErrBadSnapshot
		}
		if binding.Frame != document.Frame || binding.Version != document.Version {
			return nil, ErrBadSnapshot
		}
		if _, duplicated := boundTargets[binding.Target]; duplicated {
			return nil, ErrBadSnapshot
		}
		boundTargets[binding.Target] = struct{}{}
	}

	if document.Plan == nil {
		if len(document.Bindings) > 0 {
			return nil, ErrBadSnapshot
		}
		return &document, nil
	}

	if err := validatePlanAgainstState(*document.Plan, targets, document.PassGraph, document.Version, document.Budget); err != nil {
		return nil, ErrBadSnapshot
	}
	slotByTarget := make(map[string]int, len(document.Plan.Assignments))
	for _, assignment := range document.Plan.Assignments {
		slotByTarget[assignment.Target] = assignment.Slot
	}
	for _, binding := range document.Bindings {
		if slot, ok := slotByTarget[binding.Target]; !ok || slot != binding.Slot {
			return nil, ErrBadSnapshot
		}
	}

	return &document, nil
}

func snapshotTargets(targets map[string]TargetDecl) []TargetDecl {
	names := sortedTargetNames(targets)
	result := make([]TargetDecl, 0, len(names))
	for _, name := range names {
		result = append(result, targets[name])
	}
	return result
}

func snapshotBindings(bindings map[string]Binding) []Binding {
	names := make([]string, 0, len(bindings))
	for name := range bindings {
		names = append(names, name)
	}
	sort.Strings(names)

	result := make([]Binding, 0, len(names))
	for _, name := range names {
		result = append(result, bindings[name])
	}
	return result
}

func cloneAliasPlan(plan *AliasPlan) *AliasPlan {
	if plan == nil {
		return nil
	}
	clone := *plan
	clone.PassGraph = cloneInts(plan.PassGraph)
	clone.Assignments = cloneSlotAssignments(plan.Assignments)
	return &clone
}

func cloneSlotAssignments(assignments []SlotAssignment) []SlotAssignment {
	if assignments == nil {
		return nil
	}
	clone := make([]SlotAssignment, len(assignments))
	copy(clone, assignments)
	return clone
}

func cloneInts(values []int) []int {
	if values == nil {
		return nil
	}
	clone := make([]int, len(values))
	copy(clone, values)
	return clone
}

func equalIntSlices(left, right []int) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
