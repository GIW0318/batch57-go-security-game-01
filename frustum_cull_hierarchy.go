package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidNode   = errors.New("invalid node id")
	ErrNodeExists    = errors.New("node already added")
	ErrNodeNotFound  = errors.New("node not found")
	ErrNodeLimit     = errors.New("node limit reached")
	ErrInvalidBounds = errors.New("invalid node bounds")
	ErrInvalidPlane  = errors.New("invalid view plane")
	ErrNoViewVolume  = errors.New("view volume not set")
	ErrFrameOrder    = errors.New("frame number not increasing")
	ErrInvalidBudget = errors.New("invalid test budget")
	ErrNoFrame       = errors.New("frame not started")
	ErrNotTested     = errors.New("frame not tested yet")
	ErrFrameState    = errors.New("frame already tested")
	ErrBadSnapshot   = errors.New("malformed cull snapshot")
)

// Cull verdicts.
const (
	VerdictInside   = "inside"
	VerdictOutside  = "outside"
	VerdictPartial  = "partial"
	VerdictUntested = "untested"
)

// CullConfig carries the hard limits of the module.
type CullConfig struct {
	MaxNodes   int
	TestBudget int
}

// Vec3 is one point or direction.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// Box is one axis aligned bounding box.
type Box struct {
	Min Vec3
	Max Vec3
}

// Plane is one clip plane; points with a non negative signed distance are inside.
type Plane struct {
	Normal Vec3
	Offset float64
}

// NodeState is one hierarchy node and its bounds version.
type NodeState struct {
	NodeID        string
	ParentID      string
	Bounds        Box
	BoundsVersion int64
	Children      []string
}

// CullStats summarizes one tested frame.
type CullStats struct {
	Frame           int64
	TestedNodes     int
	CacheHits       int
	BudgetExhausted bool
}

// VisibleNode is one published node.
type VisibleNode struct {
	NodeID   string
	Untested bool
	Cached   bool
}

// CullExplanation describes the last verdict of one node.
type CullExplanation struct {
	NodeID      string
	Verdict     string
	Cached      bool
	TestedFrame int64
}

// FrustumCullHierarchy culls a hierarchy against one view volume.
type FrustumCullHierarchy struct {
	cfg CullConfig
	mu  sync.Mutex
}

// NewFrustumCullHierarchy builds an empty hierarchy with the given limits.
func NewFrustumCullHierarchy(cfg CullConfig) *FrustumCullHierarchy {
	return &FrustumCullHierarchy{cfg: cfg}
}

// Config returns the limits the hierarchy was built with.
func (h *FrustumCullHierarchy) Config() CullConfig {
	return h.cfg
}

// AddNode adds one node under an existing parent or as a root.
func (h *FrustumCullHierarchy) AddNode(nodeID, parentID string, bounds Box) (NodeState, error) {
	return NodeState{}, errNotImplemented
}

// RemoveNode removes one node and its subtree.
func (h *FrustumCullHierarchy) RemoveNode(nodeID string) error {
	return errNotImplemented
}

// UpdateBounds replaces the bounds of one node and raises its version.
func (h *FrustumCullHierarchy) UpdateBounds(nodeID string, bounds Box) error {
	return errNotImplemented
}

// SetViewVolume installs the six clip planes and raises the camera version.
func (h *FrustumCullHierarchy) SetViewVolume(planes [6]Plane) (int64, error) {
	return 0, errNotImplemented
}

// SetBudget sets the per frame test budget.
func (h *FrustumCullHierarchy) SetBudget(n int) error {
	return errNotImplemented
}

// BeginFrame starts one frame.
func (h *FrustumCullHierarchy) BeginFrame(frame int64) error {
	return errNotImplemented
}

// Test walks the hierarchy once for the current frame.
func (h *FrustumCullHierarchy) Test() (CullStats, error) {
	return CullStats{}, errNotImplemented
}

// PublishVisible returns the visible set of the tested frame.
func (h *FrustumCullHierarchy) PublishVisible() ([]VisibleNode, error) {
	return nil, errNotImplemented
}

// ExplainCull returns the last verdict of one node.
func (h *FrustumCullHierarchy) ExplainCull(nodeID string) (CullExplanation, bool) {
	return CullExplanation{}, false
}

// Invalidate clears the cached verdicts of one node and its subtree.
func (h *FrustumCullHierarchy) Invalidate(nodeID string) error {
	return errNotImplemented
}

// NodeOf returns one node record.
func (h *FrustumCullHierarchy) NodeOf(nodeID string) (NodeState, bool) {
	return NodeState{}, false
}

// Snapshot exports nodes, cached verdicts and the view volume.
func (h *FrustumCullHierarchy) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (h *FrustumCullHierarchy) Restore(data []byte) error {
	return errNotImplemented
}
