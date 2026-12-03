package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// SceneLodPropagator owns the scene tree, the per-frame error evaluation,
// the parent clamp and the published visible set.
type SceneLodPropagator struct {
	cfg LodConfig
	mu  sync.Mutex
}

// NewSceneLodPropagator builds an empty propagator with the given limits.
func NewSceneLodPropagator(cfg LodConfig) *SceneLodPropagator {
	return &SceneLodPropagator{cfg: cfg}
}

// Config returns the limits the propagator was built with.
func (p *SceneLodPropagator) Config() LodConfig {
	return p.cfg
}

// RegisterNode adds one node under an existing parent.
func (p *SceneLodPropagator) RegisterNode(spec NodeSpec) (NodeState, error) {
	return NodeState{}, errNotImplemented
}

// SetLock pins one node at a level no finer than the lock.
func (p *SceneLodPropagator) SetLock(nodeID string, level int) (NodeState, error) {
	return NodeState{}, errNotImplemented
}

// ClearLock removes the lock of one node.
func (p *SceneLodPropagator) ClearLock(nodeID string) (NodeState, error) {
	return NodeState{}, errNotImplemented
}

// SetError replaces the own screen error of one node.
func (p *SceneLodPropagator) SetError(nodeID string, ownError float64) (NodeState, error) {
	return NodeState{}, errNotImplemented
}

// BeginFrame opens the next deterministic frame.
func (p *SceneLodPropagator) BeginFrame(frame uint64) error {
	return errNotImplemented
}

// Evaluate settles nodes by aggregated error within the frame budget.
func (p *SceneLodPropagator) Evaluate() (FrameReport, error) {
	return FrameReport{}, errNotImplemented
}

// Commit publishes the visible set of the evaluated frame.
func (p *SceneLodPropagator) Commit() (VisibleSet, error) {
	return VisibleSet{}, errNotImplemented
}

// Published returns the currently published visible set.
func (p *SceneLodPropagator) Published() VisibleSet {
	return VisibleSet{}
}

// SetBudget changes the per-frame node evaluation budget.
func (p *SceneLodPropagator) SetBudget(budget int) error {
	return errNotImplemented
}

// Explain describes the last evaluation of one node.
func (p *SceneLodPropagator) Explain(nodeID string) (NodeExplanation, bool) {
	return NodeExplanation{}, false
}

// NodeStateOf returns one node record.
func (p *SceneLodPropagator) NodeStateOf(nodeID string) (NodeState, bool) {
	return NodeState{}, false
}

// Snapshot exports nodes, levels, locks and the frame counter.
func (p *SceneLodPropagator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole propagator state from a snapshot.
func (p *SceneLodPropagator) Restore(data []byte) error {
	return errNotImplemented
}
