package task

import (
	"errors"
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
	return Node{}, errNotImplemented
}

// MoveNode changes the local placement of one node and marks its branch.
func (p *SceneTransformDirtyPropagator) MoveNode(nodeID string, x, y float64) (Node, error) {
	return Node{}, errNotImplemented
}

// MarkDirty bumps the local version of one node and its ancestors.
func (p *SceneTransformDirtyPropagator) MarkDirty(nodeID string) (Node, error) {
	return Node{}, errNotImplemented
}

// Reparent moves one node and its whole subtree to a new parent.
func (p *SceneTransformDirtyPropagator) Reparent(nodeID, newParentID string) (Node, error) {
	return Node{}, errNotImplemented
}

// BeginFrame opens one update wave for the given frame number.
func (p *SceneTransformDirtyPropagator) BeginFrame(frame uint64) (Wave, error) {
	return Wave{}, errNotImplemented
}

// UpdateWave consumes the budget from the shallowest dirty depth down.
func (p *SceneTransformDirtyPropagator) UpdateWave() (Wave, error) {
	return Wave{}, errNotImplemented
}

// Flush settles the open wave and carries remaining dirty nodes forward.
func (p *SceneTransformDirtyPropagator) Flush() (FrameResult, error) {
	return FrameResult{}, errNotImplemented
}

// WorldMatrix returns the derived world placement of one settled node.
func (p *SceneTransformDirtyPropagator) WorldMatrix(nodeID string) (WorldTransform, error) {
	return WorldTransform{}, errNotImplemented
}

// SetBudget replaces the per frame update budget.
func (p *SceneTransformDirtyPropagator) SetBudget(budget int) error {
	return errNotImplemented
}

// Explain describes the pending work below one node.
func (p *SceneTransformDirtyPropagator) Explain(nodeID string) (NodeExplanation, bool) {
	return NodeExplanation{}, false
}

// NodeOf returns one scene node.
func (p *SceneTransformDirtyPropagator) NodeOf(nodeID string) (Node, bool) {
	return Node{}, false
}

// Snapshot exports the scene tree, versions and frame counter as JSON.
func (p *SceneTransformDirtyPropagator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a scene snapshot after validating parent and depth relations.
func (p *SceneTransformDirtyPropagator) Restore(data []byte) error {
	return errNotImplemented
}
