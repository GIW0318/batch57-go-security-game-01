package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the LOD propagator.
var (
	ErrInvalidNode   = errors.New("invalid scene node")
	ErrNodeExists    = errors.New("scene node already registered")
	ErrNodeNotFound  = errors.New("scene node not found")
	ErrNodeLimit     = errors.New("scene node limit reached")
	ErrDepthLimit    = errors.New("scene tree depth limit reached")
	ErrInvalidParent = errors.New("invalid parent node")
	ErrInvalidLevel  = errors.New("invalid lod level")
	ErrFrameOrder    = errors.New("frame order violation")
	ErrBudget        = errors.New("invalid evaluation budget")
	ErrNotEvaluated  = errors.New("frame not evaluated")
	ErrBadSnapshot   = errors.New("malformed lod snapshot")
)

// Node evaluation states.
const (
	NodeUnevaluated = "unevaluated"
	NodeSettled     = "settled"
	NodeCarried     = "carried"
)

// Clamp reasons reported by Explain.
const (
	ClampParent = "parent_level"
	ClampLock   = "lock_level"
)

// LodConfig carries the tree, level and budget limits.
type LodConfig struct {
	MaxNodes      int
	MaxDepth      int
	Levels        int
	Thresholds    []float64
	Hysteresis    float64
	DefaultBudget int
}

// NodeSpec is one scene node as registered by the caller.
type NodeSpec struct {
	ID        string
	ParentID  string
	OwnError  float64
	LodLevels int
	Locked    bool
	LockLevel int
}

// NodeState is the visible state of one scene node.
type NodeState struct {
	ID             string
	ParentID       string
	Level          int
	RawLevel       int
	AggregateError float64
	Locked         bool
	LockLevel      int
	State          string
	LastFrame      uint64
}

// NodeLevel is one node assignment inside a frame report.
type NodeLevel struct {
	NodeID string
	Level  int
}

// FrameReport is the outcome of one Evaluate call.
type FrameReport struct {
	Frame       uint64
	Budget      int
	Evaluated   int
	Exhausted   bool
	Assignments []NodeLevel
	Carried     []string
}

// VisibleNode is one node in the published visible set.
type VisibleNode struct {
	ID      string
	Level   int
	Visible bool
}

// VisibleSet is the published result of one frame.
type VisibleSet struct {
	Frame uint64
	Nodes []VisibleNode
}

// NodeExplanation describes why one node ended at its level.
type NodeExplanation struct {
	NodeID         string
	Frame          uint64
	OwnError       float64
	AggregateError float64
	RawLevel       int
	Level          int
	ParentLevel    int
	Locked         bool
	Clamp          string
	Carried        bool
}

type sceneLodNode struct {
	id             string
	parentID       string
	ownError       float64
	lodLevels      int
	depth          int
	locked         bool
	lockLevel      int
	level          int
	rawLevel       int
	aggregateError float64
	state          string
	lastFrame      uint64
	hasLevel       bool
}

type lodDecision struct {
	level   int
	carried bool
}

// SceneLodPropagator owns the scene tree, the per-frame error evaluation,
// the parent clamp and the published visible set.
type SceneLodPropagator struct {
	cfg        LodConfig
	thresholds []float64

	mu           sync.Mutex
	nodes        map[string]*sceneLodNode
	children     map[string][]string
	roots        []string
	lastFrame    uint64
	frameOpen    bool
	evaluated    bool
	budget       int
	report       FrameReport
	pending      *VisibleSet
	published    VisibleSet
	explanations map[string]NodeExplanation
}

type lodSnapshot struct {
	Version      int                        `json:"version"`
	Config       LodConfig                  `json:"config"`
	Budget       int                        `json:"budget"`
	Nodes        []snapshotNode             `json:"nodes"`
	LastFrame    uint64                     `json:"lastFrame"`
	FrameOpen    bool                       `json:"frameOpen"`
	Evaluated    bool                       `json:"evaluated"`
	Report       FrameReport                `json:"report"`
	Pending      *VisibleSet                `json:"pending"`
	Published    VisibleSet                 `json:"published"`
	Explanations map[string]NodeExplanation `json:"explanations"`
}

type snapshotNode struct {
	ID             string  `json:"id"`
	ParentID       string  `json:"parentId"`
	OwnError       float64 `json:"ownError"`
	LodLevels      int     `json:"lodLevels"`
	Locked         bool    `json:"locked"`
	LockLevel      int     `json:"lockLevel"`
	Level          int     `json:"level"`
	RawLevel       int     `json:"rawLevel"`
	AggregateError float64 `json:"aggregateError"`
	State          string  `json:"state"`
	LastFrame      uint64  `json:"lastFrame"`
	HasLevel       bool    `json:"hasLevel"`
}

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

const snapshotFormat = "gsb-scene-lod-propagator"
const snapshotVersion = 1

// NewSceneLodPropagator builds an empty propagator with the given limits.
func NewSceneLodPropagator(cfg LodConfig) *SceneLodPropagator {
	copyCfg := cloneLodConfig(cfg)
	thresholds := append([]float64(nil), cfg.Thresholds...)
	sort.Float64s(thresholds)
	return &SceneLodPropagator{
		cfg:          copyCfg,
		thresholds:   thresholds,
		nodes:        make(map[string]*sceneLodNode),
		children:     make(map[string][]string),
		budget:       cfg.DefaultBudget,
		explanations: make(map[string]NodeExplanation),
	}
}

// Config returns the limits the propagator was built with.
func (p *SceneLodPropagator) Config() LodConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloneLodConfig(p.cfg)
}

func cloneLodConfig(cfg LodConfig) LodConfig {
	cfg.Thresholds = append([]float64(nil), cfg.Thresholds...)
	return cfg
}

func validError(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0
}

func (p *SceneLodPropagator) nodeMaxLevel(n *sceneLodNode) int {
	limit := n.lodLevels - 1
	if global := p.cfg.Levels - 1; limit > global {
		limit = global
	}
	if limit < 0 {
		return 0
	}
	return limit
}

// RegisterNode adds one node under an existing parent.
func (p *SceneLodPropagator) RegisterNode(spec NodeSpec) (NodeState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if strings.TrimSpace(spec.ID) == "" || !validError(spec.OwnError) {
		return NodeState{}, ErrInvalidNode
	}
	if spec.LodLevels < 1 || spec.LodLevels > p.cfg.Levels {
		return NodeState{}, ErrInvalidNode
	}
	if spec.Locked && (spec.LockLevel < 0 || spec.LockLevel > spec.LodLevels-1) {
		return NodeState{}, ErrInvalidLevel
	}

	parentDepth := 0
	if spec.ParentID != "" {
		parent, ok := p.nodes[spec.ParentID]
		if !ok {
			return NodeState{}, ErrInvalidParent
		}
		parentDepth = parent.depth
	}
	if _, exists := p.nodes[spec.ID]; exists {
		return NodeState{}, ErrNodeExists
	}
	if len(p.nodes) >= p.cfg.MaxNodes {
		return NodeState{}, ErrNodeLimit
	}
	depth := parentDepth + 1
	if depth > p.cfg.MaxDepth {
		return NodeState{}, ErrDepthLimit
	}

	lockLevel := 0
	if spec.Locked {
		lockLevel = spec.LockLevel
	}
	n := &sceneLodNode{
		id:        spec.ID,
		parentID:  spec.ParentID,
		ownError:  spec.OwnError,
		lodLevels: spec.LodLevels,
		depth:     depth,
		locked:    spec.Locked,
		lockLevel: lockLevel,
		state:     NodeUnevaluated,
	}
	p.nodes[n.id] = n
	if n.parentID == "" {
		p.roots = append(p.roots, n.id)
	} else {
		p.children[n.parentID] = append(p.children[n.parentID], n.id)
	}
	sort.Strings(p.roots)
	if n.parentID != "" {
		sort.Strings(p.children[n.parentID])
	}
	return nodeState(n), nil
}

// SetLock pins one node at a level no finer than the lock.
func (p *SceneLodPropagator) SetLock(nodeID string, level int) (NodeState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	n, ok := p.nodes[nodeID]
	if !ok {
		return NodeState{}, ErrNodeNotFound
	}
	if level < 0 || level > p.nodeMaxLevel(n) {
		return NodeState{}, ErrInvalidLevel
	}
	n.locked = true
	n.lockLevel = level
	return nodeState(n), nil
}

// ClearLock removes the lock of one node.
func (p *SceneLodPropagator) ClearLock(nodeID string) (NodeState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	n, ok := p.nodes[nodeID]
	if !ok {
		return NodeState{}, ErrNodeNotFound
	}
	n.locked = false
	n.lockLevel = 0
	return nodeState(n), nil
}

// SetError replaces the own screen error of one node.
func (p *SceneLodPropagator) SetError(nodeID string, ownError float64) (NodeState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	n, ok := p.nodes[nodeID]
	if !ok {
		return NodeState{}, ErrNodeNotFound
	}
	if !validError(ownError) {
		return NodeState{}, ErrInvalidNode
	}
	n.ownError = ownError
	return nodeState(n), nil
}

// BeginFrame opens the next deterministic frame.
func (p *SceneLodPropagator) BeginFrame(frame uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if frame == 0 || frame != p.lastFrame+1 {
		return ErrFrameOrder
	}
	p.lastFrame = frame
	p.frameOpen = true
	p.evaluated = false
	p.report = FrameReport{}
	p.pending = nil
	return nil
}

// Evaluate settles nodes by aggregated error within the frame budget.
func (p *SceneLodPropagator) Evaluate() (FrameReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.frameOpen {
		return FrameReport{}, ErrNotEvaluated
	}
	if p.evaluated {
		return cloneFrameReport(p.report), nil
	}

	p.computeAggregates()
	order := p.settlementOrder()
	budget := p.budget

	decisions := make(map[string]lodDecision, len(order))
	evaluated := 0
	for i, n := range order {
		raw := p.rawLevel(n.aggregateError, p.nodeMaxLevel(n))
		n.rawLevel = raw
		n.lastFrame = p.lastFrame

		if i < budget {
			level := raw
			if n.hasLevel {
				level = p.applyHysteresis(n.level, raw, n.aggregateError)
			}
			decisions[n.id] = lodDecision{level: level}
			n.state = NodeSettled
			n.hasLevel = true
			evaluated++
		} else {
			decisions[n.id] = lodDecision{level: n.level, carried: true}
			n.state = NodeCarried
		}
	}

	explanations := make(map[string]NodeExplanation, len(order))
	p.applyClamps(decisions, explanations)

	report := FrameReport{
		Frame:       p.lastFrame,
		Budget:      budget,
		Evaluated:   evaluated,
		Exhausted:   evaluated < len(order),
		Assignments: make([]NodeLevel, 0, evaluated),
		Carried:     make([]string, 0, len(order)-evaluated),
	}
	for _, n := range order {
		if n.state == NodeSettled {
			report.Assignments = append(report.Assignments, NodeLevel{NodeID: n.id, Level: n.level})
		} else {
			report.Carried = append(report.Carried, n.id)
		}
	}

	visible := p.visibleFromNodes(p.lastFrame)
	p.report = cloneFrameReport(report)
	p.pending = &visible
	p.explanations = explanations
	p.evaluated = true
	return cloneFrameReport(report), nil
}

// Commit publishes the visible set of the evaluated frame.
func (p *SceneLodPropagator) Commit() (VisibleSet, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.frameOpen || !p.evaluated || p.pending == nil {
		return VisibleSet{}, ErrNotEvaluated
	}
	p.published = cloneVisibleSet(*p.pending)
	return cloneVisibleSet(p.published), nil
}

// Published returns the currently published visible set.
func (p *SceneLodPropagator) Published() VisibleSet {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloneVisibleSet(p.published)
}

// SetBudget changes the per-frame node evaluation budget.
func (p *SceneLodPropagator) SetBudget(budget int) error {
	if budget <= 0 {
		return ErrBudget
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.budget = budget
	return nil
}

// Explain describes the last evaluation of one node.
func (p *SceneLodPropagator) Explain(nodeID string) (NodeExplanation, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	n, ok := p.nodes[nodeID]
	if !ok {
		return NodeExplanation{}, false
	}
	if explanation, exists := p.explanations[nodeID]; exists {
		return explanation, true
	}
	parentLevel := -1
	if n.parentID != "" {
		parentLevel = p.nodes[n.parentID].level
	}
	return NodeExplanation{
		NodeID:         n.id,
		Frame:          n.lastFrame,
		OwnError:       n.ownError,
		AggregateError: n.aggregateError,
		RawLevel:       n.rawLevel,
		Level:          n.level,
		ParentLevel:    parentLevel,
		Locked:         n.locked,
		Carried:        n.state == NodeCarried,
	}, true
}

// NodeStateOf returns one node record.
func (p *SceneLodPropagator) NodeStateOf(nodeID string) (NodeState, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	n, ok := p.nodes[nodeID]
	if !ok {
		return NodeState{}, false
	}
	return nodeState(n), true
}

func nodeState(n *sceneLodNode) NodeState {
	return NodeState{
		ID:             n.id,
		ParentID:       n.parentID,
		Level:          n.level,
		RawLevel:       n.rawLevel,
		AggregateError: n.aggregateError,
		Locked:         n.locked,
		LockLevel:      n.lockLevel,
		State:          n.state,
		LastFrame:      n.lastFrame,
	}
}

func (p *SceneLodPropagator) computeAggregates() {
	var visit func(*sceneLodNode) float64
	visit = func(n *sceneLodNode) float64 {
		sum := n.ownError
		for _, childID := range p.children[n.id] {
			sum += visit(p.nodes[childID])
		}
		n.aggregateError = sum
		return sum
	}
	for _, rootID := range p.roots {
		visit(p.nodes[rootID])
	}
}

// settlementOrder returns nodes by descending aggregate error. Equal-error
// nodes are ordered parent-before-child, then by node ID.
func (p *SceneLodPropagator) settlementOrder() []*sceneLodNode {
	groups := make(map[float64][]*sceneLodNode)
	keys := make([]float64, 0)
	for _, n := range p.nodes {
		if _, exists := groups[n.aggregateError]; !exists {
			keys = append(keys, n.aggregateError)
		}
		groups[n.aggregateError] = append(groups[n.aggregateError], n)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] > keys[j] })

	order := make([]*sceneLodNode, 0, len(p.nodes))
	for _, key := range keys {
		group := groups[key]
		sort.Slice(group, func(i, j int) bool { return group[i].id < group[j].id })
		inGroup := make(map[string]*sceneLodNode, len(group))
		for _, n := range group {
			inGroup[n.id] = n
		}
		indegree := make(map[string]int, len(group))
		for _, n := range group {
			if n.parentID != "" {
				if _, ok := inGroup[n.parentID]; ok {
					indegree[n.id]++
				}
			}
		}
		available := make([]*sceneLodNode, 0, len(group))
		for _, n := range group {
			if indegree[n.id] == 0 {
				available = append(available, n)
			}
		}
		for len(available) > 0 {
			next := available[0]
			available = available[1:]
			order = append(order, next)
			for _, childID := range p.children[next.id] {
				if _, ok := inGroup[childID]; !ok {
					continue
				}
				indegree[childID]--
				if indegree[childID] == 0 {
					available = append(available, inGroup[childID])
					sort.Slice(available, func(i, j int) bool { return available[i].id < available[j].id })
				}
			}
		}
	}
	return order
}

func (p *SceneLodPropagator) rawLevel(value float64, nodeMax int) int {
	globalMax := p.cfg.Levels - 1
	if globalMax < 0 {
		globalMax = 0
	}
	if nodeMax > globalMax {
		nodeMax = globalMax
	}
	if nodeMax < 0 || len(p.thresholds) == 0 {
		return 0
	}

	level := 0
	for _, threshold := range p.thresholds {
		if value >= threshold {
			level++
		} else {
			break
		}
	}
	if value > p.thresholds[len(p.thresholds)-1] {
		level = globalMax
	}
	if level > nodeMax {
		level = nodeMax
	}
	if level < 0 {
		level = 0
	}
	return level
}

func (p *SceneLodPropagator) thresholdFor(index int) float64 {
	if len(p.thresholds) == 0 {
		return 0
	}
	if index < 0 {
		index = 0
	}
	if index >= len(p.thresholds) {
		index = len(p.thresholds) - 1
	}
	return p.thresholds[index]
}

func (p *SceneLodPropagator) applyHysteresis(current, target int, value float64) int {
	if current < 0 {
		current = 0
	}
	if target == current {
		return target
	}
	if len(p.thresholds) == 0 {
		return target
	}
	band := p.cfg.Hysteresis
	if band < 0 {
		band = 0
	}
	if target > current {
		boundary := p.thresholdFor(target - 1)
		if value <= boundary+band {
			return current
		}
		return target
	}
	boundary := p.thresholdFor(current - 1)
	if value >= boundary-band {
		return current
	}
	return target
}

func (p *SceneLodPropagator) applyClamps(decisions map[string]lodDecision, explanations map[string]NodeExplanation) {
	var visit func(*sceneLodNode, int)
	visit = func(n *sceneLodNode, parentLevel int) {
		decision := decisions[n.id]
		candidate := decision.level
		final := candidate

		lockLevel := -1
		if n.locked {
			lockLevel = n.lockLevel
			if lockLevel > final {
				final = lockLevel
			}
		}
		if parentLevel >= 0 && parentLevel > final {
			final = parentLevel
		}

		clamp := ""
		if final > candidate {
			parentApplies := parentLevel >= 0 && parentLevel > candidate
			lockApplies := lockLevel > candidate
			switch {
			case parentApplies && parentLevel >= lockLevel:
				clamp = ClampParent
			case lockApplies:
				clamp = ClampLock
			case parentApplies:
				clamp = ClampParent
			}
		}
		n.level = final
		explanations[n.id] = NodeExplanation{
			NodeID:         n.id,
			Frame:          p.lastFrame,
			OwnError:       n.ownError,
			AggregateError: n.aggregateError,
			RawLevel:       n.rawLevel,
			Level:          final,
			ParentLevel:    parentLevel,
			Locked:         n.locked,
			Clamp:          clamp,
			Carried:        decision.carried,
		}
		for _, childID := range p.children[n.id] {
			visit(p.nodes[childID], final)
		}
	}
	for _, rootID := range p.roots {
		visit(p.nodes[rootID], -1)
	}
}

func (p *SceneLodPropagator) visibleFromNodes(frame uint64) VisibleSet {
	ids := make([]string, 0, len(p.nodes))
	for id := range p.nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	nodes := make([]VisibleNode, 0, len(ids))
	for _, id := range ids {
		n := p.nodes[id]
		nodes = append(nodes, VisibleNode{ID: id, Level: n.level, Visible: true})
	}
	return VisibleSet{Frame: frame, Nodes: nodes}
}

func cloneFrameReport(report FrameReport) FrameReport {
	report.Assignments = append([]NodeLevel(nil), report.Assignments...)
	report.Carried = append([]string(nil), report.Carried...)
	return report
}

func cloneVisibleSet(set VisibleSet) VisibleSet {
	set.Nodes = append([]VisibleNode(nil), set.Nodes...)
	return set
}

// Snapshot exports nodes, levels, locks, frame state and the effective budget.
func (p *SceneLodPropagator) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	ids := make([]string, 0, len(p.nodes))
	for id := range p.nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	nodes := make([]snapshotNode, 0, len(ids))
	for _, id := range ids {
		n := p.nodes[id]
		nodes = append(nodes, snapshotNode{
			ID:             n.id,
			ParentID:       n.parentID,
			OwnError:       n.ownError,
			LodLevels:      n.lodLevels,
			Locked:         n.locked,
			LockLevel:      n.lockLevel,
			Level:          n.level,
			RawLevel:       n.rawLevel,
			AggregateError: n.aggregateError,
			State:          n.state,
			LastFrame:      n.lastFrame,
			HasLevel:       n.hasLevel,
		})
	}
	explanations := make(map[string]NodeExplanation, len(p.explanations))
	for id, explanation := range p.explanations {
		explanations[id] = explanation
	}
	var pending *VisibleSet
	if p.pending != nil {
		clone := cloneVisibleSet(*p.pending)
		pending = &clone
	}
	payload := lodSnapshot{
		Version:      snapshotVersion,
		Config:       cloneLodConfig(p.cfg),
		Budget:       p.budget,
		Nodes:        nodes,
		LastFrame:    p.lastFrame,
		FrameOpen:    p.frameOpen,
		Evaluated:    p.evaluated,
		Report:       cloneFrameReport(p.report),
		Pending:      pending,
		Published:    cloneVisibleSet(p.published),
		Explanations: explanations,
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	checksum := sha256.Sum256(payloadBytes)
	envelopeBytes, err := json.Marshal(snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Payload:  json.RawMessage(payloadBytes),
		Checksum: hex.EncodeToString(checksum[:]),
	})
	if err != nil {
		return nil, err
	}
	return envelopeBytes, nil
}

// Restore replaces the whole propagator state from a snapshot. The payload is
// validated into a fresh aggregate before the live state is swapped.
func (p *SceneLodPropagator) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	checksum := sha256.Sum256(envelope.Payload)
	if !strings.EqualFold(envelope.Checksum, hex.EncodeToString(checksum[:])) {
		return ErrBadSnapshot
	}
	var snapshot lodSnapshot
	if err := json.Unmarshal(envelope.Payload, &snapshot); err != nil || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	cfg := cloneLodConfig(snapshot.Config)
	if cfg.Levels < 0 || cfg.MaxNodes < 0 || cfg.MaxDepth < 0 || snapshot.Budget < 0 {
		return ErrBadSnapshot
	}
	if !validError(cfg.Hysteresis) {
		return ErrBadSnapshot
	}
	for _, threshold := range cfg.Thresholds {
		if !validError(threshold) {
			return ErrBadSnapshot
		}
	}
	if len(snapshot.Nodes) > cfg.MaxNodes || (cfg.Levels < 1 && len(snapshot.Nodes) > 0) {
		return ErrBadSnapshot
	}

	nodes := make(map[string]*sceneLodNode, len(snapshot.Nodes))
	for _, saved := range snapshot.Nodes {
		if strings.TrimSpace(saved.ID) == "" || !validError(saved.OwnError) || !validError(saved.AggregateError) {
			return ErrBadSnapshot
		}
		if _, exists := nodes[saved.ID]; exists {
			return ErrBadSnapshot
		}
		if saved.LodLevels < 1 || saved.LodLevels > cfg.Levels {
			return ErrBadSnapshot
		}
		nodeMax := saved.LodLevels - 1
		if saved.RawLevel < 0 || saved.RawLevel > nodeMax {
			return ErrBadSnapshot
		}
		if saved.Locked {
			if saved.LockLevel < 0 || saved.LockLevel > nodeMax {
				return ErrBadSnapshot
			}
		} else if saved.LockLevel != 0 {
			return ErrBadSnapshot
		}
		if saved.Level < 0 || saved.Level >= cfg.Levels {
			return ErrBadSnapshot
		}
		if saved.State != NodeUnevaluated && saved.State != NodeSettled && saved.State != NodeCarried {
			return ErrBadSnapshot
		}
		if saved.State == NodeUnevaluated && saved.LastFrame != 0 {
			return ErrBadSnapshot
		}
		if saved.LastFrame > snapshot.LastFrame {
			return ErrBadSnapshot
		}
		nodes[saved.ID] = &sceneLodNode{
			id:             saved.ID,
			parentID:       saved.ParentID,
			ownError:       saved.OwnError,
			lodLevels:      saved.LodLevels,
			locked:         saved.Locked,
			lockLevel:      saved.LockLevel,
			level:          saved.Level,
			rawLevel:       saved.RawLevel,
			aggregateError: saved.AggregateError,
			state:          saved.State,
			lastFrame:      saved.LastFrame,
			hasLevel:       saved.HasLevel,
		}
	}

	children := make(map[string][]string)
	roots := make([]string, 0)
	for id, n := range nodes {
		if n.parentID == "" {
			roots = append(roots, id)
			continue
		}
		if _, ok := nodes[n.parentID]; !ok {
			return ErrBadSnapshot
		}
		children[n.parentID] = append(children[n.parentID], id)
	}
	sort.Strings(roots)
	for parent := range children {
		sort.Strings(children[parent])
	}
	visited := make(map[string]bool, len(nodes))
	var walk func(string, int) error
	walk = func(id string, depth int) error {
		if visited[id] || depth > cfg.MaxDepth {
			return ErrBadSnapshot
		}
		visited[id] = true
		nodes[id].depth = depth
		for _, childID := range children[id] {
			if err := walk(childID, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	for _, root := range roots {
		if err := walk(root, 1); err != nil {
			return ErrBadSnapshot
		}
	}
	if len(visited) != len(nodes) {
		return ErrBadSnapshot
	}

	if !snapshot.FrameOpen && snapshot.Evaluated {
		return ErrBadSnapshot
	}
	if snapshot.Evaluated {
		if snapshot.Report.Frame != snapshot.LastFrame || snapshot.Pending == nil {
			return ErrBadSnapshot
		}
	}
	if !snapshot.Evaluated && snapshot.Pending != nil {
		return ErrBadSnapshot
	}
	if snapshot.Report.Evaluated < 0 || snapshot.Report.Evaluated > len(nodes) ||
		snapshot.Report.Evaluated != len(snapshot.Report.Assignments) {
		return ErrBadSnapshot
	}
	if err := validateSnapshotReport(nodes, cfg.Levels, snapshot.Report, snapshot.LastFrame, snapshot.Evaluated); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Pending != nil {
		if err := validateSnapshotPending(nodes, cfg.Levels, *snapshot.Pending, snapshot.LastFrame); err != nil {
			return ErrBadSnapshot
		}
	}
	if err := validateSnapshotVisible(nodes, cfg.Levels, snapshot.Published); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Published.Frame > snapshot.LastFrame {
		return ErrBadSnapshot
	}

	explanations := make(map[string]NodeExplanation, len(snapshot.Explanations))
	for id, explanation := range snapshot.Explanations {
		n, ok := nodes[id]
		if !ok || explanation.NodeID != id || explanation.Frame > snapshot.LastFrame {
			return ErrBadSnapshot
		}
		if !validError(explanation.OwnError) || !validError(explanation.AggregateError) {
			return ErrBadSnapshot
		}
		if explanation.RawLevel < 0 || explanation.RawLevel > n.lodLevels-1 ||
			explanation.Level < 0 || explanation.Level >= cfg.Levels {
			return ErrBadSnapshot
		}
		if explanation.ParentLevel < -1 || explanation.ParentLevel >= cfg.Levels {
			return ErrBadSnapshot
		}
		if explanation.Clamp != "" && explanation.Clamp != ClampParent && explanation.Clamp != ClampLock {
			return ErrBadSnapshot
		}
		explanations[id] = explanation
	}

	p.cfg = cfg
	p.thresholds = append([]float64(nil), cfg.Thresholds...)
	sort.Float64s(p.thresholds)
	p.nodes = nodes
	p.children = children
	p.roots = roots
	p.lastFrame = snapshot.LastFrame
	p.frameOpen = snapshot.FrameOpen
	p.evaluated = snapshot.Evaluated
	p.budget = snapshot.Budget
	p.report = cloneFrameReport(snapshot.Report)
	if snapshot.Pending != nil {
		pending := cloneVisibleSet(*snapshot.Pending)
		p.pending = &pending
	} else {
		p.pending = nil
	}
	p.published = cloneVisibleSet(snapshot.Published)
	p.explanations = explanations
	return nil
}

func validateSnapshotReport(nodes map[string]*sceneLodNode, levels int, report FrameReport, lastFrame uint64, evaluated bool) error {
	if !evaluated {
		if report.Frame != 0 || report.Budget != 0 || report.Evaluated != 0 || report.Exhausted ||
			len(report.Assignments) != 0 || len(report.Carried) != 0 {
			return ErrBadSnapshot
		}
		return nil
	}
	if len(report.Assignments)+len(report.Carried) > len(nodes) {
		return ErrBadSnapshot
	}
	seen := make(map[string]bool, len(nodes))
	for _, assignment := range report.Assignments {
		n, ok := nodes[assignment.NodeID]
		if !ok || seen[assignment.NodeID] || n.state != NodeSettled || n.level != assignment.Level {
			return ErrBadSnapshot
		}
		if assignment.Level < 0 || assignment.Level >= levels {
			return ErrBadSnapshot
		}
		seen[assignment.NodeID] = true
	}
	for _, id := range report.Carried {
		n, ok := nodes[id]
		if !ok || seen[id] || n.state != NodeCarried {
			return ErrBadSnapshot
		}
		seen[id] = true
	}
	// Nodes registered after the last evaluation are not part of that report;
	// they remain unevaluated until the next frame.
	for id, n := range nodes {
		if !seen[id] && n.state != NodeUnevaluated {
			return ErrBadSnapshot
		}
	}
	if report.Frame > lastFrame {
		return ErrBadSnapshot
	}
	return nil
}

func validateSnapshotPending(nodes map[string]*sceneLodNode, levels int, set VisibleSet, lastFrame uint64) error {
	if set.Frame != lastFrame || len(set.Nodes) > len(nodes) {
		return ErrBadSnapshot
	}
	seen := make(map[string]bool, len(nodes))
	for _, visible := range set.Nodes {
		n, ok := nodes[visible.ID]
		if !ok || seen[visible.ID] || !visible.Visible || visible.Level != n.level {
			return ErrBadSnapshot
		}
		if visible.Level < 0 || visible.Level >= levels {
			return ErrBadSnapshot
		}
		seen[visible.ID] = true
	}
	for id, n := range nodes {
		if !seen[id] && n.state != NodeUnevaluated {
			return ErrBadSnapshot
		}
	}
	return nil
}

func validateSnapshotVisible(nodes map[string]*sceneLodNode, levels int, set VisibleSet) error {
	seen := make(map[string]bool, len(set.Nodes))
	for _, visible := range set.Nodes {
		if _, ok := nodes[visible.ID]; !ok || seen[visible.ID] || !visible.Visible {
			return ErrBadSnapshot
		}
		if visible.Level < 0 || visible.Level >= levels {
			return ErrBadSnapshot
		}
		seen[visible.ID] = true
	}
	return nil
}
