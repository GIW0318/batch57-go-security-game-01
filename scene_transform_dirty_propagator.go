package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the transform propagator.
var (
	ErrInvalidNode   = errors.New("invalid node")
	ErrNodeExists    = errors.New("node already exists")
	ErrNodeNotFound  = errors.New("node not found")
	ErrNodeLimit     = errors.New("node limit reached")
	ErrDepthLimit    = errors.New("scene depth limit reached")
	ErrCycle         = errors.New("reparent would create a cycle")
	ErrInvalidBudget = errors.New("invalid update budget")
	ErrFrameSequence = errors.New("frame number out of sequence")
	ErrFrameActive   = errors.New("a frame wave is already open")
	ErrNoActiveFrame = errors.New("no frame wave is open")
	ErrNotUpdated    = errors.New("node world transform is not updated")
	ErrBadSnapshot   = errors.New("malformed scene snapshot")
)

// SceneConfig carries the hard limits of the propagator.
type SceneConfig struct {
	MaxNodes int
	MaxDepth int
	Budget   int
}

// Node is one scene node and its transform bookkeeping.
type Node struct {
	ID           string
	ParentID     string
	Depth        int
	LocalX       float64
	LocalY       float64
	LocalVersion uint64
	WorldVersion uint64
	WorldX       float64
	WorldY       float64
	Dirty        bool
	SubtreeDirty bool
}

// Wave is the per frame update wave.
type Wave struct {
	Frame         uint64
	Budget        int
	Used          int
	Updated       int
	FrontierDepth int
	Active        bool
}

// FrameResult is the settlement of one frame.
type FrameResult struct {
	Frame     uint64
	Updated   int
	Remaining int
	Sealed    bool
}

// WorldTransform is the derived world placement of one node.
type WorldTransform struct {
	NodeID       string
	X            float64
	Y            float64
	WorldVersion uint64
}

// NodeExplanation describes why one node is still pending.
type NodeExplanation struct {
	NodeID       string
	Depth        int
	Dirty        bool
	SubtreeDirty bool
	Pending      int
	LocalVersion uint64
	WorldVersion uint64
	Reason       string
}

// SceneTransformDirtyPropagator owns the scene tree and the frame waves.
type SceneTransformDirtyPropagator struct {
	cfg SceneConfig
	mu  sync.Mutex

	nodes     map[string]*Node
	children  map[string][]string
	lastFrame uint64
	wave      *Wave
}

// NewSceneTransformDirtyPropagator builds an empty scene with the given limits.
func NewSceneTransformDirtyPropagator(cfg SceneConfig) *SceneTransformDirtyPropagator {
	return &SceneTransformDirtyPropagator{
		cfg:      cfg,
		nodes:    make(map[string]*Node),
		children: make(map[string][]string),
	}
}

// Config returns the limits the scene was built with.
func (p *SceneTransformDirtyPropagator) Config() SceneConfig {
	return p.cfg
}

// AddNode inserts one node under an existing parent, or as a root when empty.
func (p *SceneTransformDirtyPropagator) AddNode(nodeID, parentID string, x, y float64) (Node, error) {
	if strings.TrimSpace(nodeID) == "" {
		return Node{}, ErrInvalidNode
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.nodes[nodeID]; ok {
		return Node{}, ErrNodeExists
	}
	if len(p.nodes) >= p.cfg.MaxNodes {
		return Node{}, ErrNodeLimit
	}
	depth := 0
	if parentID != "" {
		parent, ok := p.nodes[parentID]
		if !ok {
			return Node{}, ErrNodeNotFound
		}
		depth = parent.Depth + 1
	}
	if depth > p.cfg.MaxDepth {
		return Node{}, ErrDepthLimit
	}
	node := &Node{
		ID:           nodeID,
		ParentID:     parentID,
		Depth:        depth,
		LocalX:       x,
		LocalY:       y,
		LocalVersion: 1,
		Dirty:        true,
		SubtreeDirty: true,
	}
	p.nodes[nodeID] = node
	if parentID != "" {
		p.children[parentID] = append(p.children[parentID], nodeID)
	}
	p.recomputeSubtreeFlagsLocked()
	return *node, nil
}

// MoveNode changes the local placement of one node and marks its branch.
func (p *SceneTransformDirtyPropagator) MoveNode(nodeID string, x, y float64) (Node, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	node, ok := p.nodes[nodeID]
	if !ok {
		return Node{}, ErrNodeNotFound
	}
	node.LocalX = x
	node.LocalY = y
	node.LocalVersion++
	node.Dirty = true
	p.recomputeSubtreeFlagsLocked()
	return *node, nil
}

// MarkDirty bumps the local version of one node and its ancestors.
func (p *SceneTransformDirtyPropagator) MarkDirty(nodeID string) (Node, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	node, ok := p.nodes[nodeID]
	if !ok {
		return Node{}, ErrNodeNotFound
	}
	node.LocalVersion++
	node.Dirty = true
	p.recomputeSubtreeFlagsLocked()
	return *node, nil
}

// Reparent moves one node and its whole subtree to a new parent.
func (p *SceneTransformDirtyPropagator) Reparent(nodeID, newParentID string) (Node, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	node, ok := p.nodes[nodeID]
	if !ok {
		return Node{}, ErrNodeNotFound
	}
	if newParentID != "" {
		if _, ok := p.nodes[newParentID]; !ok {
			return Node{}, ErrNodeNotFound
		}
		for cur := newParentID; cur != ""; {
			if cur == nodeID {
				return Node{}, ErrCycle
			}
			parent, ok := p.nodes[cur]
			if !ok {
				break
			}
			cur = parent.ParentID
		}
	}
	newDepth := 0
	if newParentID != "" {
		newDepth = p.nodes[newParentID].Depth + 1
	}
	height := p.subtreeHeightLocked(nodeID)
	if newDepth+height > p.cfg.MaxDepth {
		return Node{}, ErrDepthLimit
	}
	if node.ParentID != "" {
		siblings := p.children[node.ParentID]
		kept := siblings[:0]
		for _, id := range siblings {
			if id != nodeID {
				kept = append(kept, id)
			}
		}
		p.children[node.ParentID] = kept
	}
	node.ParentID = newParentID
	if newParentID != "" {
		p.children[newParentID] = append(p.children[newParentID], nodeID)
	}
	p.reindexDepthsLocked(nodeID, newDepth)
	p.markSubtreeLocked(nodeID)
	p.recomputeSubtreeFlagsLocked()
	return *node, nil
}

// BeginFrame opens one update wave for the given frame number.
func (p *SceneTransformDirtyPropagator) BeginFrame(frame uint64) (Wave, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.wave != nil && p.wave.Active {
		return Wave{}, ErrFrameActive
	}
	if frame != p.lastFrame+1 {
		return Wave{}, ErrFrameSequence
	}
	p.wave = &Wave{
		Frame:         frame,
		Budget:        p.cfg.Budget,
		FrontierDepth: p.frontierLocked(),
		Active:        true,
	}
	return *p.wave, nil
}

// UpdateWave consumes the budget from the shallowest dirty depth down.
func (p *SceneTransformDirtyPropagator) UpdateWave() (Wave, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.wave == nil || !p.wave.Active {
		return Wave{}, ErrNoActiveFrame
	}
	for p.wave.Used < p.wave.Budget {
		depth := p.frontierLocked()
		if depth < 0 {
			break
		}
		pending := p.dirtyAtDepthLocked(depth)
		if len(pending) == 0 {
			break
		}
		for _, nodeID := range pending {
			if p.wave.Used >= p.wave.Budget {
				break
			}
			p.updateNodeLocked(nodeID)
			p.wave.Used++
			p.wave.Updated++
		}
	}
	p.wave.FrontierDepth = p.frontierLocked()
	p.recomputeSubtreeFlagsLocked()
	return *p.wave, nil
}

// Flush settles the open wave and carries remaining dirty nodes forward.
func (p *SceneTransformDirtyPropagator) Flush() (FrameResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.wave == nil || !p.wave.Active {
		return FrameResult{}, ErrNoActiveFrame
	}
	remaining := 0
	for _, node := range p.nodes {
		if node.Dirty {
			remaining++
		}
	}
	result := FrameResult{
		Frame:     p.wave.Frame,
		Updated:   p.wave.Updated,
		Remaining: remaining,
		Sealed:    remaining == 0,
	}
	p.lastFrame = p.wave.Frame
	p.wave.Active = false
	return result, nil
}

// WorldMatrix returns the derived world placement of one settled node.
func (p *SceneTransformDirtyPropagator) WorldMatrix(nodeID string) (WorldTransform, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	node, ok := p.nodes[nodeID]
	if !ok {
		return WorldTransform{}, ErrNodeNotFound
	}
	if node.Dirty {
		return WorldTransform{}, ErrNotUpdated
	}
	for cur := node.ParentID; cur != ""; {
		parent, ok := p.nodes[cur]
		if !ok {
			break
		}
		if parent.Dirty {
			return WorldTransform{}, ErrNotUpdated
		}
		cur = parent.ParentID
	}
	return WorldTransform{
		NodeID:       node.ID,
		X:            node.WorldX,
		Y:            node.WorldY,
		WorldVersion: node.WorldVersion,
	}, nil
}

// SetBudget replaces the per frame update budget.
func (p *SceneTransformDirtyPropagator) SetBudget(budget int) error {
	if budget < 1 {
		return ErrInvalidBudget
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg.Budget = budget
	return nil
}

// Explain describes the pending work below one node.
func (p *SceneTransformDirtyPropagator) Explain(nodeID string) (NodeExplanation, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	node, ok := p.nodes[nodeID]
	if !ok {
		return NodeExplanation{}, false
	}
	pending := 0
	for _, id := range p.subtreeIDsLocked(nodeID) {
		if p.nodes[id].Dirty {
			pending++
		}
	}
	reason := "clean"
	if node.Dirty {
		reason = "local_changed"
	} else if node.SubtreeDirty {
		reason = "descendant_changed"
	}
	return NodeExplanation{
		NodeID:       node.ID,
		Depth:        node.Depth,
		Dirty:        node.Dirty,
		SubtreeDirty: node.SubtreeDirty,
		Pending:      pending,
		LocalVersion: node.LocalVersion,
		WorldVersion: node.WorldVersion,
		Reason:       reason,
	}, true
}

// NodeOf returns one scene node.
func (p *SceneTransformDirtyPropagator) NodeOf(nodeID string) (Node, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	node, ok := p.nodes[nodeID]
	if !ok {
		return Node{}, false
	}
	return *node, true
}

// Snapshot exports the scene tree, versions and frame counter as JSON.
func (p *SceneTransformDirtyPropagator) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	state := sceneSnapshot{Config: p.cfg, LastFrame: p.lastFrame}
	ids := make([]string, 0, len(p.nodes))
	for id := range p.nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		state.Nodes = append(state.Nodes, *p.nodes[id])
	}
	return json.Marshal(state)
}

// Restore loads a scene snapshot after validating parent and depth relations.
func (p *SceneTransformDirtyPropagator) Restore(data []byte) error {
	var state sceneSnapshot
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	nodes := make(map[string]*Node, len(state.Nodes))
	for i := range state.Nodes {
		node := state.Nodes[i]
		if node.ID == "" {
			return ErrBadSnapshot
		}
		if _, ok := nodes[node.ID]; ok {
			return ErrBadSnapshot
		}
		nodes[node.ID] = &node
	}
	for _, node := range nodes {
		if node.ParentID == "" {
			if node.Depth != 0 {
				return ErrBadSnapshot
			}
			continue
		}
		parent, ok := nodes[node.ParentID]
		if !ok || parent.Depth+1 != node.Depth {
			return ErrBadSnapshot
		}
	}
	for _, node := range nodes {
		seen := map[string]bool{}
		for cur := node.ParentID; cur != ""; {
			if seen[cur] {
				return ErrBadSnapshot
			}
			seen[cur] = true
			parent, ok := nodes[cur]
			if !ok {
				return ErrBadSnapshot
			}
			cur = parent.ParentID
		}
	}
	children := make(map[string][]string, len(nodes))
	for id, node := range nodes {
		if node.ParentID != "" {
			children[node.ParentID] = append(children[node.ParentID], id)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = state.Config
	p.nodes = nodes
	p.children = children
	p.lastFrame = state.LastFrame
	p.wave = nil
	return nil
}

type sceneSnapshot struct {
	Config    SceneConfig
	Nodes     []Node
	LastFrame uint64
}

func (p *SceneTransformDirtyPropagator) frontierLocked() int {
	frontier := -1
	for _, node := range p.nodes {
		if !node.Dirty {
			continue
		}
		if frontier < 0 || node.Depth < frontier {
			frontier = node.Depth
		}
	}
	return frontier
}

func (p *SceneTransformDirtyPropagator) dirtyAtDepthLocked(depth int) []string {
	ids := make([]string, 0)
	for id, node := range p.nodes {
		if node.Dirty && node.Depth == depth {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func (p *SceneTransformDirtyPropagator) updateNodeLocked(nodeID string) {
	node := p.nodes[nodeID]
	var baseX, baseY float64
	if node.ParentID != "" {
		parent := p.nodes[node.ParentID]
		baseX = parent.WorldX
		baseY = parent.WorldY
	}
	node.WorldX = baseX + node.LocalX
	node.WorldY = baseY + node.LocalY
	node.WorldVersion++
	node.Dirty = false
	for _, childID := range p.children[nodeID] {
		child := p.nodes[childID]
		child.Dirty = true
	}
}

func (p *SceneTransformDirtyPropagator) recomputeSubtreeFlagsLocked() {
	ids := make([]string, 0, len(p.nodes))
	for id := range p.nodes {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		di := p.nodes[ids[i]].Depth
		dj := p.nodes[ids[j]].Depth
		if di != dj {
			return di > dj
		}
		return ids[i] > ids[j]
	})
	for _, id := range ids {
		node := p.nodes[id]
		dirty := node.Dirty
		for _, childID := range p.children[id] {
			if p.nodes[childID].SubtreeDirty {
				dirty = true
				break
			}
		}
		node.SubtreeDirty = dirty
	}
}

func (p *SceneTransformDirtyPropagator) subtreeIDsLocked(nodeID string) []string {
	out := []string{}
	stack := []string{nodeID}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		out = append(out, cur)
		stack = append(stack, p.children[cur]...)
	}
	return out
}

func (p *SceneTransformDirtyPropagator) subtreeHeightLocked(nodeID string) int {
	height := 0
	for _, id := range p.subtreeIDsLocked(nodeID) {
		depth := p.nodes[id].Depth - p.nodes[nodeID].Depth
		if depth > height {
			height = depth
		}
	}
	return height
}

func (p *SceneTransformDirtyPropagator) reindexDepthsLocked(nodeID string, depth int) {
	node := p.nodes[nodeID]
	node.Depth = depth
	for _, childID := range p.children[nodeID] {
		p.reindexDepthsLocked(childID, depth+1)
	}
}

func (p *SceneTransformDirtyPropagator) markSubtreeLocked(nodeID string) {
	node := p.nodes[nodeID]
	node.Dirty = true
	node.SubtreeDirty = true
	for _, childID := range p.children[nodeID] {
		p.markSubtreeLocked(childID)
	}
}
