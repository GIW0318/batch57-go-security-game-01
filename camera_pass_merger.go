package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
)

// Configuration, declaration and ordering errors.
var (
	ErrBadConfig      = errors.New("invalid merger config")
	ErrInvalidPass    = errors.New("invalid pass declaration")
	ErrPassExists     = errors.New("pass already declared for camera")
	ErrPassNotFound   = errors.New("pass not found")
	ErrPassBudget     = errors.New("pass count over budget")
	ErrCycle          = errors.New("pass graph contains a cycle")
	ErrBadCameraOrder = errors.New("invalid camera order")
	ErrBadSnapshot    = errors.New("malformed snapshot")
)

// MergeConfig carries the hard limits of one merger.
type MergeConfig struct {
	MaxPasses int
}

// PassNode is one merged pass with every camera that declared it.
type PassNode struct {
	ID        string
	Key       string
	Cameras   []string
	Reads     []string
	Writes    []string
	Disabled  bool
	DeclOrder int
}

// PassOrder is the published order of one frame.
type PassOrder struct {
	Frame int
	Nodes []string
}

type passDecl struct {
	camera   string
	key      string
	reads    []string
	writes   []string
	seq      int
	disabled bool
}

type declSnapshot struct {
	Camera   string   `json:"camera"`
	Key      string   `json:"key"`
	Reads    []string `json:"reads"`
	Writes   []string `json:"writes"`
	Seq      int      `json:"seq"`
	Disabled bool     `json:"disabled"`
}

type mergerSnapshot struct {
	Config      MergeConfig
	Decls       []declSnapshot
	CameraOrder []string
	LastOrder   PassOrder
	HasOrder    bool
}

// CameraPassMerger merges same-key passes from multiple cameras and sequences
// the resulting pass graph by resource dependencies.
type CameraPassMerger struct {
	cfg         MergeConfig
	decls       []passDecl
	cameraOrder []string
	merged      []PassNode
	lastOrder   PassOrder
	hasOrder    bool
	frame       int
}

// NewCameraPassMerger builds an empty merger with the given limits.
func NewCameraPassMerger(cfg MergeConfig) *CameraPassMerger {
	return &CameraPassMerger{cfg: cfg}
}

// Config returns the limits the merger was built with.
func (m *CameraPassMerger) Config() MergeConfig {
	return m.cfg
}

// SetBudget changes the maximum number of merged passes per frame.
func (m *CameraPassMerger) SetBudget(n int) error {
	if n <= 0 {
		return ErrBadConfig
	}
	m.cfg.MaxPasses = n
	return nil
}

// SetCameraOrder fixes the stable camera precedence used for tie breaks.
func (m *CameraPassMerger) SetCameraOrder(cameras []string) error {
	order, err := normalizeCameraOrder(cameras)
	if err != nil {
		return err
	}
	m.cameraOrder = order
	return nil
}

// DeclarePass adds one camera pass with its read and write resources.
func (m *CameraPassMerger) DeclarePass(camera, key string, reads, writes []string) (PassNode, error) {
	if isBlank(camera) || isBlank(key) {
		return PassNode{}, ErrInvalidPass
	}
	normReads, err := normalizeResourceSet(reads)
	if err != nil {
		return PassNode{}, err
	}
	normWrites, err := normalizeResourceSet(writes)
	if err != nil {
		return PassNode{}, err
	}
	for i := range m.decls {
		if m.decls[i].camera == camera && m.decls[i].key == key {
			return PassNode{}, ErrPassExists
		}
	}

	decl := passDecl{
		camera: camera,
		key:    key,
		reads:  normReads,
		writes: normWrites,
		seq:    len(m.decls),
	}
	m.decls = append(m.decls, decl)

	return PassNode{
		ID:        passID(key, camera),
		Key:       key,
		Cameras:   []string{camera},
		Reads:     cloneStrings(normReads),
		Writes:    cloneStrings(normWrites),
		Disabled:  false,
		DeclOrder: decl.seq,
	}, nil
}

// DisablePass disables one camera's declaration of a pass.
func (m *CameraPassMerger) DisablePass(camera, key string) error {
	for i := range m.decls {
		if m.decls[i].camera == camera && m.decls[i].key == key {
			m.decls[i].disabled = true
			return nil
		}
	}
	return ErrPassNotFound
}

// Merge deduplicates passes with identical keys and identical resource sets.
func (m *CameraPassMerger) Merge() (int, error) {
	nodes := m.buildMergedNodes()
	if len(nodes) > m.cfg.MaxPasses {
		return 0, ErrPassBudget
	}
	m.merged = cloneNodes(nodes)
	return len(nodes), nil
}

// Sequence returns the topological pass order of the current declarations.
func (m *CameraPassMerger) Sequence() ([]string, error) {
	order, _, err := m.plan()
	if err != nil {
		return nil, err
	}
	return order, nil
}

// Publish sequences the current graph and makes it the frame order.
func (m *CameraPassMerger) Publish() (PassOrder, error) {
	order, nodes, err := m.plan()
	if err != nil {
		return PassOrder{}, err
	}

	m.frame++
	published := PassOrder{Frame: m.frame, Nodes: cloneStrings(order)}
	m.lastOrder = PassOrder{Frame: published.Frame, Nodes: cloneStrings(order)}
	m.hasOrder = true
	m.merged = cloneNodes(nodes)
	return clonePassOrder(published), nil
}

// Order returns the most recently published frame order.
func (m *CameraPassMerger) Order() (PassOrder, bool) {
	if !m.hasOrder {
		return PassOrder{}, false
	}
	return clonePassOrder(m.lastOrder), true
}

// Nodes returns the merged pass nodes of the current declarations.
func (m *CameraPassMerger) Nodes() []PassNode {
	return m.buildMergedNodes()
}

// Frame returns the number of published frames.
func (m *CameraPassMerger) Frame() int {
	return m.frame
}

// Snapshot exports declarations, camera order and the last published order.
func (m *CameraPassMerger) Snapshot() ([]byte, error) {
	snap := mergerSnapshot{
		Config:      m.cfg,
		Decls:       make([]declSnapshot, 0, len(m.decls)),
		CameraOrder: cloneStrings(m.cameraOrder),
		LastOrder: PassOrder{
			Frame: m.lastOrder.Frame,
			Nodes: cloneStrings(m.lastOrder.Nodes),
		},
		HasOrder: m.hasOrder,
	}
	for _, decl := range m.decls {
		snap.Decls = append(snap.Decls, declSnapshot{
			Camera:   decl.camera,
			Key:      decl.key,
			Reads:    cloneStrings(decl.reads),
			Writes:   cloneStrings(decl.writes),
			Seq:      decl.seq,
			Disabled: decl.disabled,
		})
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (m *CameraPassMerger) Restore(data []byte) error {
	var snap mergerSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Config.MaxPasses <= 0 {
		return ErrBadSnapshot
	}
	cameraOrder, err := restoredCameraOrder(snap.CameraOrder)
	if err != nil {
		return ErrBadSnapshot
	}

	decls := make([]passDecl, 0, len(snap.Decls))
	identities := make(map[string]struct{}, len(snap.Decls))
	for _, entry := range snap.Decls {
		if isBlank(entry.Camera) || isBlank(entry.Key) {
			return ErrBadSnapshot
		}
		reads, err := normalizeResourceSet(entry.Reads)
		if err != nil {
			return ErrBadSnapshot
		}
		writes, err := normalizeResourceSet(entry.Writes)
		if err != nil {
			return ErrBadSnapshot
		}
		identity := entry.Camera + "\x00" + entry.Key
		if _, duplicated := identities[identity]; duplicated {
			return ErrBadSnapshot
		}
		identities[identity] = struct{}{}
		decls = append(decls, passDecl{
			camera:   entry.Camera,
			key:      entry.Key,
			reads:    reads,
			writes:   writes,
			seq:      entry.Seq,
			disabled: entry.Disabled,
		})
	}

	// Every payload invariant is verified before any live state is touched.
	m.cfg = MergeConfig{MaxPasses: snap.Config.MaxPasses}
	m.decls = decls
	m.cameraOrder = cameraOrder
	m.merged = nil
	if snap.HasOrder {
		m.hasOrder = true
		m.frame = snap.LastOrder.Frame
		m.lastOrder = PassOrder{
			Frame: snap.LastOrder.Frame,
			Nodes: cloneStrings(snap.LastOrder.Nodes),
		}
	} else {
		m.hasOrder = false
		m.frame = 0
		m.lastOrder = PassOrder{}
	}
	return nil
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func clonePassOrder(order PassOrder) PassOrder {
	return PassOrder{Frame: order.Frame, Nodes: cloneStrings(order.Nodes)}
}

func cloneNodes(in []PassNode) []PassNode {
	out := make([]PassNode, len(in))
	for i, node := range in {
		node.Cameras = cloneStrings(node.Cameras)
		node.Reads = cloneStrings(node.Reads)
		node.Writes = cloneStrings(node.Writes)
		out[i] = node
	}
	return out
}

func passID(key, camera string) string {
	return key + "@" + camera
}

// normalizeResourceSet treats resources as a set: duplicates collapse and the
// remaining names are put in canonical sorted order. Blank names are illegal.
func normalizeResourceSet(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, resource := range in {
		if isBlank(resource) {
			return nil, ErrInvalidPass
		}
		if _, exists := seen[resource]; exists {
			continue
		}
		seen[resource] = struct{}{}
		out = append(out, resource)
	}
	sort.Strings(out)
	return out, nil
}

// normalizeCameraOrder validates and copies an explicit camera precedence.
func normalizeCameraOrder(cameras []string) ([]string, error) {
	if len(cameras) == 0 {
		return nil, ErrBadCameraOrder
	}
	seen := make(map[string]struct{}, len(cameras))
	out := make([]string, 0, len(cameras))
	for _, camera := range cameras {
		if isBlank(camera) {
			return nil, ErrBadCameraOrder
		}
		if _, duplicated := seen[camera]; duplicated {
			return nil, ErrBadCameraOrder
		}
		seen[camera] = struct{}{}
		out = append(out, camera)
	}
	return out, nil
}

// restoredCameraOrder accepts a missing/empty explicit order (meaning "no
// explicit precedence") but rejects blank or duplicated entries.
func restoredCameraOrder(cameras []string) ([]string, error) {
	if len(cameras) == 0 {
		return nil, nil
	}
	return normalizeCameraOrder(cameras)
}

// mergeGroupKey is a collision-free canonical key for a merge identity:
// the pass key plus its normalized read and write sets.
func mergeGroupKey(key string, reads, writes []string) string {
	var builder strings.Builder
	builder.WriteString(strconv.Itoa(len(key)))
	builder.WriteByte(':')
	builder.WriteString(key)
	appendSetKey := func(tag string, set []string) {
		builder.WriteString(tag)
		builder.WriteString(strconv.Itoa(len(set)))
		builder.WriteByte(':')
		for _, resource := range set {
			builder.WriteString(strconv.Itoa(len(resource)))
			builder.WriteByte(':')
			builder.WriteString(resource)
			builder.WriteByte(';')
		}
	}
	appendSetKey("R", reads)
	appendSetKey("W", writes)
	return builder.String()
}

// buildMergedNodes groups declarations by identical key and identical
// read/write sets. Groups are emitted in the order their first source
// declaration appeared. A group is marked disabled only when every source
// camera declaration is disabled.
func (m *CameraPassMerger) buildMergedNodes() []PassNode {
	groups := make([]*PassNode, 0, len(m.decls))
	groupIndex := make(map[string]*PassNode, len(m.decls))

	for i := range m.decls {
		decl := &m.decls[i]
		groupKey := mergeGroupKey(decl.key, decl.reads, decl.writes)
		node, exists := groupIndex[groupKey]
		if !exists {
			node = &PassNode{
				ID:        passID(decl.key, decl.camera),
				Key:       decl.key,
				Cameras:   []string{decl.camera},
				Reads:     cloneStrings(decl.reads),
				Writes:    cloneStrings(decl.writes),
				Disabled:  decl.disabled,
				DeclOrder: decl.seq,
			}
			groupIndex[groupKey] = node
			groups = append(groups, node)
			continue
		}

		node.Cameras = append(node.Cameras, decl.camera)
		node.Reads = cloneStrings(decl.reads)
		node.Writes = cloneStrings(decl.writes)
		if decl.seq < node.DeclOrder {
			node.DeclOrder = decl.seq
		}
		node.Disabled = node.Disabled && decl.disabled
	}

	nodes := make([]PassNode, 0, len(groups))
	for _, group := range groups {
		nodes = append(nodes, PassNode{
			ID:        group.ID,
			Key:       group.Key,
			Cameras:   cloneStrings(group.Cameras),
			Reads:     cloneStrings(group.Reads),
			Writes:    cloneStrings(group.Writes),
			Disabled:  group.Disabled,
			DeclOrder: group.DeclOrder,
		})
	}
	return nodes
}

// cameraRanks resolves the total camera precedence: explicit order first
// (including cameras that declare no pass), then cameras only seen in
// declarations ordered by their first declaration sequence.
func (m *CameraPassMerger) cameraRanks() map[string]int {
	ranks := make(map[string]int, len(m.cameraOrder)+len(m.decls))
	for index, camera := range m.cameraOrder {
		ranks[camera] = index
	}

	type firstAppearance struct {
		camera string
		seq    int
	}
	extra := make([]firstAppearance, 0)
	firstSeq := make(map[string]int)
	for _, decl := range m.decls {
		if _, listed := ranks[decl.camera]; listed {
			continue
		}
		if seq, seen := firstSeq[decl.camera]; !seen || decl.seq < seq {
			firstSeq[decl.camera] = decl.seq
		}
	}
	for camera, seq := range firstSeq {
		extra = append(extra, firstAppearance{camera: camera, seq: seq})
	}
	sort.Slice(extra, func(i, j int) bool {
		if extra[i].seq != extra[j].seq {
			return extra[i].seq < extra[j].seq
		}
		return extra[i].camera < extra[j].camera
	})

	nextRank := len(m.cameraOrder)
	for _, appearance := range extra {
		ranks[appearance.camera] = nextRank
		nextRank++
	}
	return ranks
}

// nodeSortKey is the deterministic within-layer arbitration key: best camera
// precedence among the source cameras, then earliest declaration order, then
// the stable node ID as a final tie breaker.
type nodeSortKey struct {
	cameraRank int
	declOrder  int
	id         string
}

func makeNodeSortKey(node PassNode, ranks map[string]int) nodeSortKey {
	bestRank := len(ranks) + 1
	for _, camera := range node.Cameras {
		if rank, ok := ranks[camera]; ok && rank < bestRank {
			bestRank = rank
		}
	}
	return nodeSortKey{cameraRank: bestRank, declOrder: node.DeclOrder, id: node.ID}
}

func lessNodeSortKey(left, right nodeSortKey) bool {
	if left.cameraRank != right.cameraRank {
		return left.cameraRank < right.cameraRank
	}
	if left.declOrder != right.declOrder {
		return left.declOrder < right.declOrder
	}
	return left.id < right.id
}

// plan is the single reproducible pipeline: merge declarations, enforce the
// frame budget and topologically order the active merged nodes.
func (m *CameraPassMerger) plan() ([]string, []PassNode, error) {
	nodes := m.buildMergedNodes()
	if len(nodes) > m.cfg.MaxPasses {
		return nil, nodes, ErrPassBudget
	}

	ranks := m.cameraRanks()
	active := make([]PassNode, 0, len(nodes))
	for _, node := range nodes {
		if !node.Disabled {
			active = append(active, node)
		}
	}
	order, err := sequenceNodes(active, ranks)
	if err != nil {
		return nil, nodes, err
	}
	return order, nodes, nil
}

// sequenceNodes derives resource dependencies (every writer of a resource
// precedes every reader of it) and builds topological layers. Each layer is
// the whole frontier of nodes whose dependencies are already satisfied; the
// layer is emitted in camera-order then declaration-order arbitration, so
// the result is independent of map iteration and declaration enumeration.
func sequenceNodes(nodes []PassNode, ranks map[string]int) ([]string, error) {
	if len(nodes) == 0 {
		return []string{}, nil
	}

	byID := make(map[string]PassNode, len(nodes))
	keys := make(map[string]nodeSortKey, len(nodes))
	adjacency := make(map[string]map[string]struct{}, len(nodes))
	indegree := make(map[string]int, len(nodes))
	for _, node := range nodes {
		byID[node.ID] = node
		keys[node.ID] = makeNodeSortKey(node, ranks)
		adjacency[node.ID] = make(map[string]struct{})
		indegree[node.ID] = 0
	}

	addEdge := func(from, to string) {
		if from == to {
			return
		}
		if _, exists := adjacency[from][to]; exists {
			return
		}
		adjacency[from][to] = struct{}{}
		indegree[to]++
	}

	writersByResource := make(map[string][]string)
	readersByResource := make(map[string][]string)
	for _, node := range nodes {
		for _, resource := range node.Writes {
			writersByResource[resource] = append(writersByResource[resource], node.ID)
		}
		for _, resource := range node.Reads {
			readersByResource[resource] = append(readersByResource[resource], node.ID)
		}
	}
	for resource, writers := range writersByResource {
		for _, reader := range readersByResource[resource] {
			for _, writer := range writers {
				addEdge(writer, reader)
			}
		}
	}

	emitted := make(map[string]bool, len(nodes))
	order := make([]string, 0, len(nodes))
	remaining := len(nodes)
	for remaining > 0 {
		layer := make([]string, 0)
		for id := range byID {
			if !emitted[id] && indegree[id] == 0 {
				layer = append(layer, id)
			}
		}
		if len(layer) == 0 {
			return nil, ErrCycle
		}
		sort.Slice(layer, func(i, j int) bool {
			return lessNodeSortKey(keys[layer[i]], keys[layer[j]])
		})

		for _, id := range layer {
			emitted[id] = true
			order = append(order, id)
			for next := range adjacency[id] {
				indegree[next]--
			}
		}
		remaining -= len(layer)
	}
	return order, nil
}
