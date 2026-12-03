package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotMagic  = "gsb/batch57-go-game-render-09/frustum-cull-hierarchy"
	snapshotFormat = 1
)

// nodeRecord is the internal hierarchy entry.
type nodeRecord struct {
	id       string
	parentID string
	bounds   Box
	version  int64
	children []string
}

// cacheEntry is one reusable conclusive verdict, keyed by node id.
type cacheEntry struct {
	verdict       string
	camVersion    int64
	boundsVersion int64
	frame         int64
}

// walkContext carries the mutable state of one Test walk.
type walkContext struct {
	frame      int64
	budgetLeft int
	stats      *CullStats
	plan       map[string]VisibleNode
	exhausted  bool
}

type snapshotFile struct {
	Magic     string                        `json:"magic"`
	Format    int                           `json:"format"`
	Config    CullConfig                    `json:"config"`
	CameraVer int64                         `json:"camera_version"`
	ViewSet   bool                          `json:"view_set"`
	Planes    [6]Plane                      `json:"planes"`
	LastFrame int64                         `json:"last_frame"`
	Budget    int                           `json:"budget"`
	Roots     []string                      `json:"roots"`
	Nodes     []snapshotNode                `json:"nodes"`
	Cache     map[string]snapshotCacheEntry `json:"cache"`
}

type snapshotNode struct {
	ID            string   `json:"id"`
	ParentID      string   `json:"parent_id"`
	Bounds        Box      `json:"bounds"`
	BoundsVersion int64    `json:"bounds_version"`
	Children      []string `json:"children"`
}

type snapshotCacheEntry struct {
	Verdict       string `json:"verdict"`
	CameraVersion int64  `json:"camera_version"`
	BoundsVersion int64  `json:"bounds_version"`
	Frame         int64  `json:"frame"`
}

// FrustumCullHierarchy culls a hierarchy against one view volume.
type FrustumCullHierarchy struct {
	cfg CullConfig
	mu  sync.Mutex

	nodes   map[string]*nodeRecord
	roots   []string
	cache   map[string]cacheEntry
	explain map[string]CullExplanation

	planes     [6]Plane
	viewSet    bool
	camVersion int64

	budget int

	lastBeginFrame int64
	frameActive    bool
	frameTested    bool
	curFrame       int64

	plan      map[string]VisibleNode
	planReady bool
}

// NewFrustumCullHierarchy builds an empty hierarchy with the given limits.
func NewFrustumCullHierarchy(cfg CullConfig) *FrustumCullHierarchy {
	return &FrustumCullHierarchy{
		cfg:     cfg,
		nodes:   make(map[string]*nodeRecord),
		cache:   make(map[string]cacheEntry),
		explain: make(map[string]CullExplanation),
		budget:  cfg.TestBudget,
	}
}

// Config returns the limits the hierarchy was built with.
func (h *FrustumCullHierarchy) Config() CullConfig {
	return h.cfg
}

func validBounds(b Box) bool {
	return b.Min.X <= b.Max.X && b.Min.Y <= b.Max.Y && b.Min.Z <= b.Max.Z
}

func validPlane(p Plane) bool {
	return p.Normal.X != 0 || p.Normal.Y != 0 || p.Normal.Z != 0
}

func axisMinContribution(normal, min, max float64) float64 {
	if normal >= 0 {
		return normal * min
	}
	return normal * max
}

func axisMaxContribution(normal, min, max float64) float64 {
	if normal >= 0 {
		return normal * max
	}
	return normal * min
}

// boxMinDistance is the smallest signed plane distance attained over the box.
func boxMinDistance(b Box, p Plane) float64 {
	return axisMinContribution(p.Normal.X, b.Min.X, b.Max.X) +
		axisMinContribution(p.Normal.Y, b.Min.Y, b.Max.Y) +
		axisMinContribution(p.Normal.Z, b.Min.Z, b.Max.Z) + p.Offset
}

// boxMaxDistance is the largest signed plane distance attained over the box.
func boxMaxDistance(b Box, p Plane) float64 {
	return axisMaxContribution(p.Normal.X, b.Min.X, b.Max.X) +
		axisMaxContribution(p.Normal.Y, b.Min.Y, b.Max.Y) +
		axisMaxContribution(p.Normal.Z, b.Min.Z, b.Max.Z) + p.Offset
}

// classify returns inside, outside or partial for one box against the planes.
// A zero volume box behaves like a point and can only be inside or outside.
func classifyBounds(b Box, planes [6]Plane) string {
	for i := range planes {
		// Every point of the box lies on the negative side of this plane.
		if boxMaxDistance(b, planes[i]) < 0 {
			return VerdictOutside
		}
	}
	for i := range planes {
		// Some point of the box lies on the negative side of this plane.
		if boxMinDistance(b, planes[i]) < 0 {
			return VerdictPartial
		}
	}
	return VerdictInside
}

func nodeStateOf(rec *nodeRecord) NodeState {
	children := make([]string, len(rec.children))
	copy(children, rec.children)
	return NodeState{
		NodeID:        rec.id,
		ParentID:      rec.parentID,
		Bounds:        rec.bounds,
		BoundsVersion: rec.version,
		Children:      children,
	}
}

func removeString(items []string, target string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item != target {
			out = append(out, item)
		}
	}
	return out
}

// AddNode adds one node under an existing parent or as a root.
func (h *FrustumCullHierarchy) AddNode(nodeID, parentID string, bounds Box) (NodeState, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if nodeID == "" || strings.TrimSpace(nodeID) == "" {
		return NodeState{}, ErrInvalidNode
	}
	if !validBounds(bounds) {
		return NodeState{}, ErrInvalidBounds
	}
	if _, exists := h.nodes[nodeID]; exists {
		return NodeState{}, ErrNodeExists
	}
	if parentID != "" {
		if _, ok := h.nodes[parentID]; !ok {
			return NodeState{}, ErrNodeNotFound
		}
	}
	if h.cfg.MaxNodes > 0 && len(h.nodes) >= h.cfg.MaxNodes {
		return NodeState{}, ErrNodeLimit
	}

	rec := &nodeRecord{
		id:       nodeID,
		parentID: parentID,
		bounds:   bounds,
		version:  1,
		children: make([]string, 0),
	}
	h.nodes[nodeID] = rec
	if parentID == "" {
		h.roots = append(h.roots, nodeID)
	} else {
		parent := h.nodes[parentID]
		parent.children = append(parent.children, nodeID)
	}
	return nodeStateOf(rec), nil
}

// RemoveNode removes one node and its subtree.
func (h *FrustumCullHierarchy) RemoveNode(nodeID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	rec, ok := h.nodes[nodeID]
	if !ok {
		return ErrNodeNotFound
	}

	removed := make([]string, 0)
	stack := []string{nodeID}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		current := h.nodes[id]
		if current == nil {
			continue
		}
		removed = append(removed, id)
		stack = append(stack, current.children...)
	}

	if rec.parentID != "" {
		if parent, ok := h.nodes[rec.parentID]; ok {
			parent.children = removeString(parent.children, nodeID)
		}
	} else {
		h.roots = removeString(h.roots, nodeID)
	}

	for _, id := range removed {
		delete(h.nodes, id)
		delete(h.cache, id)
		delete(h.explain, id)
		delete(h.plan, id)
	}
	return nil
}

// UpdateBounds replaces the bounds of one node and raises its version.
func (h *FrustumCullHierarchy) UpdateBounds(nodeID string, bounds Box) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	rec, ok := h.nodes[nodeID]
	if !ok {
		return ErrNodeNotFound
	}
	if !validBounds(bounds) {
		return ErrInvalidBounds
	}
	rec.bounds = bounds
	rec.version++
	// Only this node's cache is cleared; descendant versions stay untouched.
	delete(h.cache, nodeID)
	return nil
}

// SetViewVolume installs the six clip planes and raises the camera version.
func (h *FrustumCullHierarchy) SetViewVolume(planes [6]Plane) (int64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for _, plane := range planes {
		if !validPlane(plane) {
			return 0, ErrInvalidPlane
		}
	}
	h.planes = planes
	h.viewSet = true
	h.camVersion++
	// Existing cache entries stay in the map but can no longer match the
	// new camera version, so every old verdict is invalidated at once.
	return h.camVersion, nil
}

// SetBudget sets the per frame test budget.
func (h *FrustumCullHierarchy) SetBudget(n int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if n < 0 {
		return ErrInvalidBudget
	}
	h.budget = n
	return nil
}

// BeginFrame starts one frame.
func (h *FrustumCullHierarchy) BeginFrame(frame int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if frame <= h.lastBeginFrame {
		return ErrFrameOrder
	}
	h.lastBeginFrame = frame
	h.curFrame = frame
	h.frameActive = true
	h.frameTested = false
	h.planReady = false
	return nil
}

// markDescendantsVisible adds inherited visible entries for every descendant.
func (h *FrustumCullHierarchy) markDescendantsVisibleLocked(parent *nodeRecord, ctx *walkContext) {
	stack := append(make([]string, 0, len(parent.children)), parent.children...)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		rec := h.nodes[id]
		if rec == nil {
			continue
		}
		ctx.plan[id] = VisibleNode{NodeID: id, Untested: false, Cached: false}
		stack = append(stack, rec.children...)
	}
}

// markSubtreeUntested releases a whole subtree as visible but untested.
func (h *FrustumCullHierarchy) markSubtreeUntestedLocked(rec *nodeRecord, ctx *walkContext) {
	stack := []string{rec.id}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		current := h.nodes[id]
		if current == nil {
			continue
		}
		ctx.plan[id] = VisibleNode{NodeID: id, Untested: true, Cached: false}
		stack = append(stack, current.children...)
	}
}

// walkLocked evaluates one node and applies hierarchy pruning. The caller
// holds h.mu.
func (h *FrustumCullHierarchy) walkLocked(id string, ctx *walkContext) {
	rec := h.nodes[id]
	if rec == nil {
		return
	}

	// A cached conclusive verdict is reused only when both versions match.
	// Cache hits never consume the test budget.
	if entry, ok := h.cache[id]; ok &&
		entry.camVersion == h.camVersion &&
		entry.boundsVersion == rec.version &&
		(entry.verdict == VerdictInside || entry.verdict == VerdictOutside) {
		ctx.stats.CacheHits++
		h.explain[id] = CullExplanation{
			NodeID:      id,
			Verdict:     entry.verdict,
			Cached:      true,
			TestedFrame: entry.frame,
		}
		if entry.verdict == VerdictInside {
			ctx.plan[id] = VisibleNode{NodeID: id, Untested: false, Cached: true}
			h.markDescendantsVisibleLocked(rec, ctx)
		}
		// A cached outside verdict culls the whole subtree.
		return
	}

	// Budget exhausted: never cull, release the subtree as visible untested.
	if ctx.budgetLeft <= 0 {
		ctx.exhausted = true
		h.markSubtreeUntestedLocked(rec, ctx)
		return
	}

	verdict := classifyBounds(rec.bounds, h.planes)
	ctx.budgetLeft--
	ctx.stats.TestedNodes++
	h.explain[id] = CullExplanation{
		NodeID:      id,
		Verdict:     verdict,
		Cached:      false,
		TestedFrame: ctx.frame,
	}

	switch verdict {
	case VerdictInside:
		// Fully inside: cache the verdict and publish the whole subtree.
		h.cache[id] = cacheEntry{
			verdict:       VerdictInside,
			camVersion:    h.camVersion,
			boundsVersion: rec.version,
			frame:         ctx.frame,
		}
		ctx.plan[id] = VisibleNode{NodeID: id, Untested: false, Cached: false}
		h.markDescendantsVisibleLocked(rec, ctx)
	case VerdictOutside:
		// Fully outside: cache the verdict and cull the whole subtree.
		h.cache[id] = cacheEntry{
			verdict:       VerdictOutside,
			camVersion:    h.camVersion,
			boundsVersion: rec.version,
			frame:         ctx.frame,
		}
	case VerdictPartial:
		// Partial verdicts are never cached; recurse into the children.
		ctx.plan[id] = VisibleNode{NodeID: id, Untested: false, Cached: false}
		for _, childID := range rec.children {
			h.walkLocked(childID, ctx)
		}
	}
}

// Test walks the hierarchy once for the current frame.
func (h *FrustumCullHierarchy) Test() (CullStats, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if !h.frameActive {
		return CullStats{}, ErrNoFrame
	}
	if !h.viewSet {
		return CullStats{}, ErrNoViewVolume
	}
	if h.frameTested {
		return CullStats{}, ErrFrameState
	}

	budgetLeft := h.budget
	if budgetLeft < 0 {
		budgetLeft = 0
	}
	stats := &CullStats{Frame: h.curFrame}
	ctx := &walkContext{
		frame:      h.curFrame,
		budgetLeft: budgetLeft,
		stats:      stats,
		plan:       make(map[string]VisibleNode),
	}

	for _, rootID := range h.roots {
		h.walkLocked(rootID, ctx)
	}
	stats.BudgetExhausted = ctx.exhausted

	h.plan = ctx.plan
	h.planReady = true
	h.frameTested = true
	return *stats, nil
}

// PublishVisible returns the visible set of the tested frame, sorted by id.
func (h *FrustumCullHierarchy) PublishVisible() ([]VisibleNode, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if !h.planReady {
		return nil, ErrNotTested
	}

	visible := make([]VisibleNode, 0, len(h.plan))
	for _, node := range h.plan {
		visible = append(visible, node)
	}
	sort.Slice(visible, func(i, j int) bool {
		return visible[i].NodeID < visible[j].NodeID
	})
	return visible, nil
}

// ExplainCull returns the last verdict of one node.
func (h *FrustumCullHierarchy) ExplainCull(nodeID string) (CullExplanation, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if _, ok := h.nodes[nodeID]; !ok {
		return CullExplanation{}, false
	}
	if explanation, ok := h.explain[nodeID]; ok {
		return explanation, true
	}
	return CullExplanation{NodeID: nodeID, Verdict: VerdictUntested}, true
}

// Invalidate clears the cached verdicts of one node and its subtree.
func (h *FrustumCullHierarchy) Invalidate(nodeID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if _, ok := h.nodes[nodeID]; !ok {
		return ErrNodeNotFound
	}

	stack := []string{nodeID}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		delete(h.cache, id)
		current := h.nodes[id]
		if current != nil {
			stack = append(stack, current.children...)
		}
	}
	return nil
}

// NodeOf returns one node record.
func (h *FrustumCullHierarchy) NodeOf(nodeID string) (NodeState, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	rec, ok := h.nodes[nodeID]
	if !ok {
		return NodeState{}, false
	}
	return nodeStateOf(rec), true
}

// Snapshot exports nodes, versions, cached verdicts, camera version and planes.
func (h *FrustumCullHierarchy) Snapshot() ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	snap := snapshotFile{
		Magic:     snapshotMagic,
		Format:    snapshotFormat,
		Config:    h.cfg,
		CameraVer: h.camVersion,
		ViewSet:   h.viewSet,
		Planes:    h.planes,
		LastFrame: h.lastBeginFrame,
		Budget:    h.budget,
		Roots:     append(make([]string, 0, len(h.roots)), h.roots...),
		Nodes:     make([]snapshotNode, 0, len(h.nodes)),
		Cache:     make(map[string]snapshotCacheEntry, len(h.cache)),
	}
	for _, rec := range h.nodes {
		snap.Nodes = append(snap.Nodes, snapshotNode{
			ID:            rec.id,
			ParentID:      rec.parentID,
			Bounds:        rec.bounds,
			BoundsVersion: rec.version,
			Children:      append(make([]string, 0, len(rec.children)), rec.children...),
		})
	}
	sort.Slice(snap.Nodes, func(i, j int) bool {
		return snap.Nodes[i].ID < snap.Nodes[j].ID
	})
	for id, entry := range h.cache {
		snap.Cache[id] = snapshotCacheEntry{
			Verdict:       entry.verdict,
			CameraVersion: entry.camVersion,
			BoundsVersion: entry.boundsVersion,
			Frame:         entry.frame,
		}
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically; malformed payloads leave the
// existing hierarchy untouched and return ErrBadSnapshot.
func (h *FrustumCullHierarchy) Restore(data []byte) error {
	var snap snapshotFile
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Format != snapshotFormat {
		return ErrBadSnapshot
	}
	if snap.ViewSet != (snap.CameraVer > 0) {
		return ErrBadSnapshot
	}
	if snap.ViewSet {
		for _, plane := range snap.Planes {
			if !validPlane(plane) {
				return ErrBadSnapshot
			}
		}
	}

	nodes := make(map[string]*nodeRecord, len(snap.Nodes))
	for i := range snap.Nodes {
		sn := snap.Nodes[i]
		if sn.ID == "" || strings.TrimSpace(sn.ID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := nodes[sn.ID]; duplicate {
			return ErrBadSnapshot
		}
		if !validBounds(sn.Bounds) || sn.BoundsVersion < 1 {
			return ErrBadSnapshot
		}
		children := make([]string, len(sn.Children))
		copy(children, sn.Children)
		nodes[sn.ID] = &nodeRecord{
			id:       sn.ID,
			parentID: sn.ParentID,
			bounds:   sn.Bounds,
			version:  sn.BoundsVersion,
			children: children,
		}
	}

	for _, rec := range nodes {
		if rec.parentID != "" {
			if _, ok := nodes[rec.parentID]; !ok {
				return ErrBadSnapshot
			}
		}
	}

	for _, sn := range snap.Nodes {
		for _, childID := range sn.Children {
			child, ok := nodes[childID]
			if !ok || child.parentID != sn.ID {
				return ErrBadSnapshot
			}
		}
		for _, rec := range nodes {
			if rec.parentID != sn.ID {
				continue
			}
			listed := false
			for _, childID := range sn.Children {
				if childID == rec.id {
					listed = true
					break
				}
			}
			if !listed {
				return ErrBadSnapshot
			}
		}
	}

	roots := make([]string, 0, len(snap.Roots))
	seenRoot := make(map[string]bool)
	for _, rootID := range snap.Roots {
		rec, ok := nodes[rootID]
		if !ok || rec.parentID != "" || seenRoot[rootID] {
			return ErrBadSnapshot
		}
		seenRoot[rootID] = true
		roots = append(roots, rootID)
	}

	visited := make(map[string]bool)
	stack := make([]string, 0, len(nodes))
	stack = append(stack, roots...)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visited[id] {
			return ErrBadSnapshot
		}
		visited[id] = true
		stack = append(stack, nodes[id].children...)
	}
	if len(visited) != len(nodes) {
		return ErrBadSnapshot
	}

	cache := make(map[string]cacheEntry, len(snap.Cache))
	for id, entry := range snap.Cache {
		if _, ok := nodes[id]; !ok {
			return ErrBadSnapshot
		}
		if entry.Verdict != VerdictInside && entry.Verdict != VerdictOutside {
			return ErrBadSnapshot
		}
		if entry.BoundsVersion < 1 || entry.CameraVersion < 0 {
			return ErrBadSnapshot
		}
		cache[id] = cacheEntry{
			verdict:       entry.Verdict,
			camVersion:    entry.CameraVersion,
			boundsVersion: entry.BoundsVersion,
			frame:         entry.Frame,
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	h.nodes = nodes
	h.roots = roots
	h.cache = cache
	h.explain = make(map[string]CullExplanation)
	h.planes = snap.Planes
	h.viewSet = snap.ViewSet
	h.camVersion = snap.CameraVer
	h.budget = snap.Budget
	h.lastBeginFrame = snap.LastFrame
	h.curFrame = 0
	h.frameActive = false
	h.frameTested = false
	h.plan = nil
	h.planReady = false
	return nil
}
