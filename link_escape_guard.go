package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	pathp "path"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidSubtree   = errors.New("invalid subtree")
	ErrSubtreeExists    = errors.New("subtree already registered")
	ErrSubtreeOverlap   = errors.New("subtree roots overlap")
	ErrSubtreeLimit     = errors.New("subtree limit reached")
	ErrInvalidNode      = errors.New("invalid node")
	ErrNodeExists       = errors.New("node already exists")
	ErrNodeNotFound     = errors.New("node not found")
	ErrNodeLimit        = errors.New("node limit reached")
	ErrOutsideBoundary  = errors.New("inode outside sandbox boundary")
	ErrCrossSubtree     = errors.New("cross subtree operation")
	ErrDescendantEscape = errors.New("descendant outside sandbox boundary")
	ErrDescendantBudget = errors.New("descendant expansion budget exceeded")
	ErrPlanNotFound     = errors.New("plan not found")
	ErrPlanState        = errors.New("plan state conflict")
	ErrPlanExpired      = errors.New("plan expired")
	ErrTxExists         = errors.New("transaction already exists")
	ErrSourceGone       = errors.New("source path no longer exists")
	ErrSourceReplaced   = errors.New("source inode replaced after preflight")
	ErrTargetParent     = errors.New("target parent invalid")
	ErrTargetExists     = errors.New("target path already exists")
	ErrTargetRemounted  = errors.New("target parent remounted after preflight")
	ErrReadOnly         = errors.New("target subtree is read only")
	ErrLinkLimit        = errors.New("inode link limit reached")
	ErrTxLimit          = errors.New("open plan limit reached")
	ErrBadSnapshot      = errors.New("malformed guard snapshot")
)

// Node kinds.
const (
	KindFile = "file"
	KindDir  = "dir"
)

// Plan kinds.
const (
	PlanRename = "rename"
	PlanLink   = "link"
)

// Plan states.
const (
	PlanPending   = "pending"
	PlanCommitted = "committed"
	PlanAborted   = "aborted"
)

// GuardConfig carries the hard limits of the guard.
type GuardConfig struct {
	MaxSubtrees      int
	MaxNodes         int
	MaxOpenPlans     int
	MaxPlanSteps     int
	MaxDescendants   int
	MaxLinksPerInode int
}

// Subtree is one allowed sandbox subtree.
type Subtree struct {
	ID       string
	RootPath string
	ReadOnly bool
}

// Node is one directory entry of the modelled tree.
type Node struct {
	Path  string
	Inode string
	Kind  string
}

// InodeRecord is the identity bookkeeping of one inode.
type InodeRecord struct {
	Inode     string
	Outside   bool
	LinkCount int
}

// RenamePlan is the frozen preflight record of one rename transaction.
type RenamePlan struct {
	TxID             string
	SrcPath          string
	DstPath          string
	SrcInode         string
	SrcSubtree       string
	DstParentInode   string
	DstParentSubtree string
	Descendants      []string
	ExpiresAtStep    int
	State            string
}

// RenameResult is the outcome of one committed rename.
type RenameResult struct {
	TxID       string
	SrcPath    string
	DstPath    string
	Inode      string
	MovedPaths []string
}

// LinkPlan is the frozen preflight record of one hard link transaction.
type LinkPlan struct {
	TxID           string
	TargetPath     string
	DstPath        string
	TargetInode    string
	DstParentInode string
	DstParentID    string
	ExpiresAtStep  int
	State          string
}

// LinkResult is the outcome of one committed hard link.
type LinkResult struct {
	TxID       string
	TargetPath string
	DstPath    string
	Inode      string
	LinkCount  int
}

// GuardAuditEvent is one audit trail entry.
type GuardAuditEvent struct {
	Seq    int
	Action string
	TxID   string
	Detail string
}

// LinkEscapeGuard adjudicates renames and hard links at sandbox boundaries.
type LinkEscapeGuard struct {
	cfg      GuardConfig
	step     int
	seq      int
	mu       sync.Mutex
	subtrees map[string]Subtree
	nodes    map[string]Node
	inodes   map[string]InodeRecord
	plans    map[string]*planRecord
	audit    []GuardAuditEvent
}

// planRecord keeps the frozen preflight data plus the replayable result.
type planRecord struct {
	kind         string
	rename       RenamePlan
	link         LinkPlan
	renameResult *RenameResult
	linkResult   *LinkResult
}

// NewLinkEscapeGuard builds an empty guard with the given limits.
func NewLinkEscapeGuard(cfg GuardConfig) *LinkEscapeGuard {
	return &LinkEscapeGuard{
		cfg:      cfg,
		subtrees: make(map[string]Subtree),
		nodes:    make(map[string]Node),
		inodes:   make(map[string]InodeRecord),
		plans:    make(map[string]*planRecord),
	}
}

// Config returns the limits the guard was built with.
func (g *LinkEscapeGuard) Config() GuardConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetStep moves the logical step used to measure plan validity.
func (g *LinkEscapeGuard) SetStep(step int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.step = step
}

// RegisterSubtree registers one allowed subtree rooted at an existing directory.
func (g *LinkEscapeGuard) RegisterSubtree(subtreeID, rootPath string, readOnly bool) (Subtree, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(subtreeID) == "" || strings.TrimSpace(rootPath) == "" {
		return Subtree{}, g.reject("subtree.register", "", ErrInvalidSubtree)
	}
	if _, ok := g.subtrees[subtreeID]; ok {
		return Subtree{}, g.reject("subtree.register", "", ErrSubtreeExists)
	}
	if g.cfg.MaxSubtrees >= 0 && len(g.subtrees) >= g.cfg.MaxSubtrees {
		return Subtree{}, g.reject("subtree.register", "", ErrSubtreeLimit)
	}

	root := canonicalPath(rootPath)
	node, ok := g.nodes[root]
	if !ok {
		return Subtree{}, g.reject("subtree.register", "", ErrNodeNotFound)
	}
	if node.Kind != KindDir {
		return Subtree{}, g.reject("subtree.register", "", ErrInvalidSubtree)
	}
	for _, existing := range g.subtrees {
		if pathContains(existing.RootPath, root) || pathContains(root, existing.RootPath) {
			return Subtree{}, g.reject("subtree.register", "", ErrSubtreeOverlap)
		}
	}

	subtree := Subtree{ID: subtreeID, RootPath: root, ReadOnly: readOnly}
	g.subtrees[subtreeID] = subtree
	g.record("subtree.register", "", fmt.Sprintf("id=%s root=%s readOnly=%t", subtreeID, root, readOnly))
	return subtree, nil
}

// AddNode adds one directory entry to the modelled tree.
func (g *LinkEscapeGuard) AddNode(path, inode, kind string) (Node, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(path) == "" || strings.TrimSpace(inode) == "" ||
		(kind != KindFile && kind != KindDir) {
		return Node{}, g.reject("node.add", "", ErrInvalidNode)
	}
	canonical := canonicalPath(path)
	if _, ok := g.nodes[canonical]; ok {
		return Node{}, g.reject("node.add", "", ErrNodeExists)
	}
	if g.cfg.MaxNodes >= 0 && len(g.nodes) >= g.cfg.MaxNodes {
		return Node{}, g.reject("node.add", "", ErrNodeLimit)
	}
	if err := g.validateParentLocked(canonical); err != nil {
		return Node{}, g.reject("node.add", "", err)
	}

	record, ok := g.inodes[inode]
	if !ok {
		record = InodeRecord{Inode: inode}
	}
	record.LinkCount++
	g.inodes[inode] = record

	node := Node{Path: canonical, Inode: inode, Kind: kind}
	g.nodes[canonical] = node
	g.record("node.add", "", fmt.Sprintf("path=%s inode=%s kind=%s", canonical, inode, kind))
	return node, nil
}

// AddOutsideInode marks one inode as living outside the sandbox boundary.
func (g *LinkEscapeGuard) AddOutsideInode(inode string) (InodeRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(inode) == "" {
		return InodeRecord{}, g.reject("outside.add", "", ErrInvalidNode)
	}
	record, ok := g.inodes[inode]
	if !ok {
		record = InodeRecord{Inode: inode}
	}
	record.Outside = true
	g.inodes[inode] = record
	g.record("outside.add", "", fmt.Sprintf("inode=%s links=%d", inode, record.LinkCount))
	return record, nil
}

// PreflightRename validates one rename and freezes its identity anchors.
func (g *LinkEscapeGuard) PreflightRename(txID, srcPath, dstPath string) (RenamePlan, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.plans[txID]; ok {
		return RenamePlan{}, g.reject("rename.preflight", txID, ErrTxExists)
	}
	if g.cfg.MaxOpenPlans >= 0 && g.pendingPlansLocked() >= g.cfg.MaxOpenPlans {
		return RenamePlan{}, g.reject("rename.preflight", txID, ErrTxLimit)
	}

	src := canonicalPath(srcPath)
	dst := canonicalPath(dstPath)
	srcNode, ok := g.nodes[src]
	if !ok {
		return RenamePlan{}, g.reject("rename.preflight", txID, ErrNodeNotFound)
	}
	srcRecord, ok := g.inodes[srcNode.Inode]
	if !ok || srcRecord.Outside {
		return RenamePlan{}, g.reject("rename.preflight", txID, ErrOutsideBoundary)
	}
	srcSubtree, ok := g.subtreeOfLocked(src)
	if !ok {
		return RenamePlan{}, g.reject("rename.preflight", txID, ErrOutsideBoundary)
	}

	if srcNode.Kind == KindDir && src != dst && pathContains(src, dst) {
		return RenamePlan{}, g.reject("rename.preflight", txID, ErrTargetParent)
	}
	if _, exists := g.nodes[dst]; exists {
		return RenamePlan{}, g.reject("rename.preflight", txID, ErrTargetExists)
	}
	parent := pathp.Dir(dst)
	parentNode, ok := g.nodes[parent]
	if !ok || parentNode.Kind != KindDir {
		return RenamePlan{}, g.reject("rename.preflight", txID, ErrTargetParent)
	}
	dstSubtree, ok := g.subtreeOfLocked(parent)
	if !ok || dstSubtree.ID != srcSubtree.ID {
		return RenamePlan{}, g.reject("rename.preflight", txID, ErrCrossSubtree)
	}

	descendants := g.collectDescendantsLocked(src)
	if g.descendantLimitExceededLocked(len(descendants)) {
		return RenamePlan{}, g.reject("rename.preflight", txID, ErrDescendantBudget)
	}
	for _, descendant := range descendants {
		if err := g.validateDescendantLocked(descendant, srcSubtree.ID); err != nil {
			return RenamePlan{}, g.reject("rename.preflight", txID, err)
		}
	}

	plan := RenamePlan{
		TxID:             txID,
		SrcPath:          src,
		DstPath:          dst,
		SrcInode:         srcNode.Inode,
		SrcSubtree:       srcSubtree.ID,
		DstParentInode:   parentNode.Inode,
		DstParentSubtree: dstSubtree.ID,
		Descendants:      append([]string(nil), descendants...),
		ExpiresAtStep:    g.step + g.cfg.MaxPlanSteps,
		State:            PlanPending,
	}
	g.plans[txID] = &planRecord{kind: PlanRename, rename: plan}
	g.record("rename.preflight", txID,
		fmt.Sprintf("src=%s inode=%s dst=%s descendants=%d expires=%d",
			src, plan.SrcInode, dst, len(descendants), plan.ExpiresAtStep))
	return copyRenamePlan(plan), nil
}

// PreflightHardLink validates one hard link and freezes its identity anchors.
func (g *LinkEscapeGuard) PreflightHardLink(txID, targetPath, dstPath string) (LinkPlan, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.plans[txID]; ok {
		return LinkPlan{}, g.reject("link.preflight", txID, ErrTxExists)
	}
	if g.cfg.MaxOpenPlans >= 0 && g.pendingPlansLocked() >= g.cfg.MaxOpenPlans {
		return LinkPlan{}, g.reject("link.preflight", txID, ErrTxLimit)
	}

	target := canonicalPath(targetPath)
	dst := canonicalPath(dstPath)
	targetNode, ok := g.nodes[target]
	if !ok {
		return LinkPlan{}, g.reject("link.preflight", txID, ErrNodeNotFound)
	}
	targetRecord, ok := g.inodes[targetNode.Inode]
	if !ok || targetRecord.Outside {
		return LinkPlan{}, g.reject("link.preflight", txID, ErrOutsideBoundary)
	}
	if _, exists := g.nodes[dst]; exists {
		return LinkPlan{}, g.reject("link.preflight", txID, ErrTargetExists)
	}
	parent := pathp.Dir(dst)
	parentNode, ok := g.nodes[parent]
	if !ok || parentNode.Kind != KindDir {
		return LinkPlan{}, g.reject("link.preflight", txID, ErrTargetParent)
	}
	dstSubtree, ok := g.subtreeOfLocked(parent)
	if !ok {
		return LinkPlan{}, g.reject("link.preflight", txID, ErrCrossSubtree)
	}
	if dstSubtree.ReadOnly {
		return LinkPlan{}, g.reject("link.preflight", txID, ErrReadOnly)
	}
	if g.cfg.MaxLinksPerInode >= 0 && targetRecord.LinkCount >= g.cfg.MaxLinksPerInode {
		return LinkPlan{}, g.reject("link.preflight", txID, ErrLinkLimit)
	}

	plan := LinkPlan{
		TxID:           txID,
		TargetPath:     target,
		DstPath:        dst,
		TargetInode:    targetNode.Inode,
		DstParentInode: parentNode.Inode,
		DstParentID:    dstSubtree.ID,
		ExpiresAtStep:  g.step + g.cfg.MaxPlanSteps,
		State:          PlanPending,
	}
	g.plans[txID] = &planRecord{kind: PlanLink, link: plan}
	g.record("link.preflight", txID,
		fmt.Sprintf("target=%s inode=%s dst=%s parentInode=%s expires=%d",
			target, plan.TargetInode, dst, plan.DstParentInode, plan.ExpiresAtStep))
	return plan, nil
}

// CommitRename applies one rename plan atomically.
func (g *LinkEscapeGuard) CommitRename(txID string) (RenameResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	plan, ok := g.plans[txID]
	if !ok {
		return RenameResult{}, g.reject("rename.commit", txID, ErrPlanNotFound)
	}
	if plan.kind != PlanRename {
		return RenameResult{}, g.reject("rename.commit", txID, ErrPlanState)
	}
	switch plan.rename.State {
	case PlanCommitted:
		if plan.renameResult == nil {
			return RenameResult{}, g.reject("rename.commit", txID, ErrPlanState)
		}
		g.record("rename.replay", txID, "already committed")
		return copyRenameResult(*plan.renameResult), nil
	case PlanAborted:
		return RenameResult{}, g.reject("rename.commit", txID, ErrPlanState)
	}
	if g.step > plan.rename.ExpiresAtStep {
		return RenameResult{}, g.reject("rename.commit", txID, ErrPlanExpired)
	}

	planValue := plan.rename
	srcNode, ok := g.nodes[planValue.SrcPath]
	if !ok {
		return RenameResult{}, g.reject("rename.commit", txID, ErrSourceGone)
	}
	if srcNode.Inode != planValue.SrcInode {
		return RenameResult{}, g.reject("rename.commit", txID, ErrSourceReplaced)
	}
	srcRecord, ok := g.inodes[srcNode.Inode]
	if !ok || srcRecord.Outside {
		return RenameResult{}, g.reject("rename.commit", txID, ErrOutsideBoundary)
	}

	parent := pathp.Dir(planValue.DstPath)
	parentNode, ok := g.nodes[parent]
	if !ok || parentNode.Kind != KindDir {
		return RenameResult{}, g.reject("rename.commit", txID, ErrTargetRemounted)
	}
	if parentNode.Inode != planValue.DstParentInode {
		return RenameResult{}, g.reject("rename.commit", txID, ErrTargetRemounted)
	}
	if _, exists := g.nodes[planValue.DstPath]; exists {
		return RenameResult{}, g.reject("rename.commit", txID, ErrTargetExists)
	}
	srcSubtree, ok := g.subtreeOfLocked(planValue.SrcPath)
	if !ok || srcSubtree.ID != planValue.SrcSubtree {
		return RenameResult{}, g.reject("rename.commit", txID, ErrCrossSubtree)
	}
	dstSubtree, ok := g.subtreeOfLocked(parent)
	if !ok || dstSubtree.ID != planValue.DstParentSubtree {
		return RenameResult{}, g.reject("rename.commit", txID, ErrCrossSubtree)
	}
	if srcNode.Kind == KindDir && planValue.SrcPath != planValue.DstPath &&
		pathContains(planValue.SrcPath, planValue.DstPath) {
		return RenameResult{}, g.reject("rename.commit", txID, ErrTargetParent)
	}

	descendants := g.collectDescendantsLocked(planValue.SrcPath)
	if g.descendantLimitExceededLocked(len(descendants)) {
		return RenameResult{}, g.reject("rename.commit", txID, ErrDescendantBudget)
	}
	for _, descendant := range descendants {
		if err := g.validateDescendantLocked(descendant, srcSubtree.ID); err != nil {
			return RenameResult{}, g.reject("rename.commit", txID, err)
		}
	}

	moves := make([]Node, 0, len(descendants)+1)
	moves = append(moves, srcNode)
	for _, descendant := range descendants {
		moves = append(moves, g.nodes[descendant])
	}
	targets := make(map[string]Node, len(moves))
	for _, node := range moves {
		newPath := planValue.DstPath + strings.TrimPrefix(node.Path, planValue.SrcPath)
		if _, exists := g.nodes[newPath]; exists {
			return RenameResult{}, g.reject("rename.commit", txID, ErrTargetExists)
		}
		if _, duplicate := targets[newPath]; duplicate {
			return RenameResult{}, g.reject("rename.commit", txID, ErrTargetExists)
		}
		targets[newPath] = Node{Path: newPath, Inode: node.Inode, Kind: node.Kind}
	}

	for _, node := range moves {
		delete(g.nodes, node.Path)
	}
	movedPaths := make([]string, 0, len(targets))
	for newPath, node := range targets {
		g.nodes[newPath] = node
		movedPaths = append(movedPaths, newPath)
	}
	sort.Strings(movedPaths)

	result := RenameResult{
		TxID:       txID,
		SrcPath:    planValue.SrcPath,
		DstPath:    planValue.DstPath,
		Inode:      planValue.SrcInode,
		MovedPaths: movedPaths,
	}
	plan.rename.State = PlanCommitted
	resultCopy := copyRenameResult(result)
	plan.renameResult = &resultCopy
	g.record("rename.commit", txID,
		fmt.Sprintf("src=%s dst=%s inode=%s moved=%d",
			planValue.SrcPath, planValue.DstPath, planValue.SrcInode, len(movedPaths)))
	return copyRenameResult(result), nil
}

// CommitLink applies one hard link plan atomically.
func (g *LinkEscapeGuard) CommitLink(txID string) (LinkResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	plan, ok := g.plans[txID]
	if !ok {
		return LinkResult{}, g.reject("link.commit", txID, ErrPlanNotFound)
	}
	if plan.kind != PlanLink {
		return LinkResult{}, g.reject("link.commit", txID, ErrPlanState)
	}
	switch plan.link.State {
	case PlanCommitted:
		if plan.linkResult == nil {
			return LinkResult{}, g.reject("link.commit", txID, ErrPlanState)
		}
		g.record("link.replay", txID, "already committed")
		return *plan.linkResult, nil
	case PlanAborted:
		return LinkResult{}, g.reject("link.commit", txID, ErrPlanState)
	}
	if g.step > plan.link.ExpiresAtStep {
		return LinkResult{}, g.reject("link.commit", txID, ErrPlanExpired)
	}

	planValue := plan.link
	targetNode, ok := g.nodes[planValue.TargetPath]
	if !ok {
		return LinkResult{}, g.reject("link.commit", txID, ErrSourceGone)
	}
	if targetNode.Inode != planValue.TargetInode {
		return LinkResult{}, g.reject("link.commit", txID, ErrSourceReplaced)
	}
	record, ok := g.inodes[targetNode.Inode]
	if !ok || record.Outside {
		return LinkResult{}, g.reject("link.commit", txID, ErrOutsideBoundary)
	}

	parent := pathp.Dir(planValue.DstPath)
	parentNode, ok := g.nodes[parent]
	if !ok || parentNode.Kind != KindDir {
		return LinkResult{}, g.reject("link.commit", txID, ErrTargetRemounted)
	}
	if parentNode.Inode != planValue.DstParentInode {
		return LinkResult{}, g.reject("link.commit", txID, ErrTargetRemounted)
	}
	dstSubtree, ok := g.subtreeOfLocked(parent)
	if !ok || dstSubtree.ID != planValue.DstParentID {
		return LinkResult{}, g.reject("link.commit", txID, ErrCrossSubtree)
	}
	if dstSubtree.ReadOnly {
		return LinkResult{}, g.reject("link.commit", txID, ErrReadOnly)
	}
	if _, exists := g.nodes[planValue.DstPath]; exists {
		return LinkResult{}, g.reject("link.commit", txID, ErrTargetExists)
	}
	if g.cfg.MaxLinksPerInode >= 0 && record.LinkCount >= g.cfg.MaxLinksPerInode {
		return LinkResult{}, g.reject("link.commit", txID, ErrLinkLimit)
	}

	g.nodes[planValue.DstPath] = Node{
		Path:  planValue.DstPath,
		Inode: planValue.TargetInode,
		Kind:  targetNode.Kind,
	}
	record.LinkCount++
	g.inodes[record.Inode] = record

	result := LinkResult{
		TxID:       txID,
		TargetPath: planValue.TargetPath,
		DstPath:    planValue.DstPath,
		Inode:      planValue.TargetInode,
		LinkCount:  record.LinkCount,
	}
	plan.link.State = PlanCommitted
	plan.linkResult = &result
	g.record("link.commit", txID,
		fmt.Sprintf("target=%s dst=%s inode=%s links=%d",
			planValue.TargetPath, planValue.DstPath, planValue.TargetInode, result.LinkCount))
	return result, nil
}

// Abort discards one pending plan without touching the tree.
func (g *LinkEscapeGuard) Abort(txID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	plan, ok := g.plans[txID]
	if !ok {
		return g.reject("abort", txID, ErrPlanNotFound)
	}
	switch plan.kind {
	case PlanRename:
		if plan.rename.State != PlanPending {
			return g.reject("abort", txID, ErrPlanState)
		}
		plan.rename.State = PlanAborted
	case PlanLink:
		if plan.link.State != PlanPending {
			return g.reject("abort", txID, ErrPlanState)
		}
		plan.link.State = PlanAborted
	default:
		return g.reject("abort", txID, ErrPlanState)
	}
	g.record("abort", txID, "plan aborted")
	return nil
}

// ExpandDescendants lists every direct and indirect descendant path in ascending order.
func (g *LinkEscapeGuard) ExpandDescendants(path string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	base := canonicalPath(path)
	if _, ok := g.nodes[base]; !ok {
		return nil, g.reject("descendants.expand", "", ErrNodeNotFound)
	}
	descendants := g.collectDescendantsLocked(base)
	if g.descendantLimitExceededLocked(len(descendants)) {
		return nil, g.reject("descendants.expand", "", ErrDescendantBudget)
	}
	return append([]string(nil), descendants...), nil
}

// InodeOf resolves the inode record behind one path.
func (g *LinkEscapeGuard) InodeOf(path string) (InodeRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	node, ok := g.nodes[canonicalPath(path)]
	if !ok {
		return InodeRecord{}, false
	}
	record, ok := g.inodes[node.Inode]
	if !ok {
		return InodeRecord{}, false
	}
	return record, true
}

// SubtreeOf resolves the allowed subtree that owns one path.
func (g *LinkEscapeGuard) SubtreeOf(path string) (Subtree, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.subtreeOfLocked(canonicalPath(path))
}

// Audit returns the audit trail in sequence order.
func (g *LinkEscapeGuard) Audit() []GuardAuditEvent {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]GuardAuditEvent(nil), g.audit...)
}

// Snapshot exports subtrees, nodes, inode marks, plans and audit events.
func (g *LinkEscapeGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := guardSnapshot{
		Version: 1,
		Config:  g.cfg,
		Step:    g.step,
		Seq:     g.seq,
	}
	for _, subtree := range g.subtrees {
		snapshot.Subtrees = append(snapshot.Subtrees, subtree)
	}
	sort.Slice(snapshot.Subtrees, func(i, j int) bool {
		return snapshot.Subtrees[i].ID < snapshot.Subtrees[j].ID
	})
	for _, node := range g.nodes {
		snapshot.Nodes = append(snapshot.Nodes, node)
	}
	sort.Slice(snapshot.Nodes, func(i, j int) bool {
		return snapshot.Nodes[i].Path < snapshot.Nodes[j].Path
	})
	for _, record := range g.inodes {
		snapshot.Inodes = append(snapshot.Inodes, record)
	}
	sort.Slice(snapshot.Inodes, func(i, j int) bool {
		return snapshot.Inodes[i].Inode < snapshot.Inodes[j].Inode
	})
	snapshot.Plans = make([]snapshotPlan, 0, len(g.plans))
	for txID, plan := range g.plans {
		entry := snapshotPlan{TxID: txID, Kind: plan.kind}
		switch plan.kind {
		case PlanRename:
			rename := copyRenamePlan(plan.rename)
			entry.Rename = &rename
			if plan.renameResult != nil {
				result := copyRenameResult(*plan.renameResult)
				entry.RenameResult = &result
			}
		case PlanLink:
			link := plan.link
			entry.Link = &link
			if plan.linkResult != nil {
				result := *plan.linkResult
				entry.LinkResult = &result
			}
		}
		snapshot.Plans = append(snapshot.Plans, entry)
	}
	sort.Slice(snapshot.Plans, func(i, j int) bool {
		return snapshot.Plans[i].TxID < snapshot.Plans[j].TxID
	})
	snapshot.Audit = append([]GuardAuditEvent(nil), g.audit...)

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (g *LinkEscapeGuard) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = state.cfg
	g.step = state.step
	g.seq = state.seq
	g.subtrees = state.subtrees
	g.nodes = state.nodes
	g.inodes = state.inodes
	g.plans = state.plans
	g.audit = state.audit
	return nil
}

type guardSnapshot struct {
	Version  int               `json:"version"`
	Config   GuardConfig       `json:"config"`
	Step     int               `json:"step"`
	Seq      int               `json:"seq"`
	Subtrees []Subtree         `json:"subtrees"`
	Nodes    []Node            `json:"nodes"`
	Inodes   []InodeRecord     `json:"inodes"`
	Plans    []snapshotPlan    `json:"plans"`
	Audit    []GuardAuditEvent `json:"audit"`
}

type snapshotPlan struct {
	TxID         string        `json:"txID"`
	Kind         string        `json:"kind"`
	Rename       *RenamePlan   `json:"rename,omitempty"`
	Link         *LinkPlan     `json:"link,omitempty"`
	RenameResult *RenameResult `json:"renameResult,omitempty"`
	LinkResult   *LinkResult   `json:"linkResult,omitempty"`
}

type restoredState struct {
	cfg      GuardConfig
	step     int
	seq      int
	subtrees map[string]Subtree
	nodes    map[string]Node
	inodes   map[string]InodeRecord
	plans    map[string]*planRecord
	audit    []GuardAuditEvent
}

func decodeSnapshot(data []byte) (*restoredState, error) {
	var snapshot guardSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&snapshot); err != nil {
		return nil, err
	}
	var extra interface{}
	if err := decoder.Decode(&extra); err != nil {
		if !errors.Is(err, io.EOF) {
			return nil, err
		}
	} else {
		return nil, ErrBadSnapshot
	}
	if snapshot.Version != 1 {
		return nil, ErrBadSnapshot
	}

	state := &restoredState{
		cfg:      snapshot.Config,
		step:     snapshot.Step,
		seq:      snapshot.Seq,
		subtrees: make(map[string]Subtree, len(snapshot.Subtrees)),
		nodes:    make(map[string]Node, len(snapshot.Nodes)),
		inodes:   make(map[string]InodeRecord, len(snapshot.Inodes)),
		plans:    make(map[string]*planRecord, len(snapshot.Plans)),
		audit:    append([]GuardAuditEvent(nil), snapshot.Audit...),
	}
	if state.seq < 0 {
		return nil, ErrBadSnapshot
	}

	for _, subtree := range snapshot.Subtrees {
		if strings.TrimSpace(subtree.ID) == "" || strings.TrimSpace(subtree.RootPath) == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.subtrees[subtree.ID]; exists {
			return nil, ErrBadSnapshot
		}
		subtree.RootPath = canonicalPath(subtree.RootPath)
		state.subtrees[subtree.ID] = subtree
	}

	for _, node := range snapshot.Nodes {
		if strings.TrimSpace(node.Path) == "" || strings.TrimSpace(node.Inode) == "" ||
			(node.Kind != KindFile && node.Kind != KindDir) {
			return nil, ErrBadSnapshot
		}
		node.Path = canonicalPath(node.Path)
		if _, exists := state.nodes[node.Path]; exists {
			return nil, ErrBadSnapshot
		}
		state.nodes[node.Path] = node
	}
	for _, node := range state.nodes {
		parent := pathp.Dir(node.Path)
		if parent == node.Path {
			continue
		}
		if parent == "/" {
			if root, exists := state.nodes["/"]; exists && root.Kind != KindDir {
				return nil, ErrBadSnapshot
			}
			continue
		}
		parentNode, exists := state.nodes[parent]
		if !exists || parentNode.Kind != KindDir {
			return nil, ErrBadSnapshot
		}
	}
	for _, subtree := range state.subtrees {
		root, exists := state.nodes[subtree.RootPath]
		if !exists || root.Kind != KindDir {
			return nil, ErrBadSnapshot
		}
	}
	for _, first := range state.subtrees {
		for _, second := range state.subtrees {
			if first.ID == second.ID {
				continue
			}
			if pathContains(first.RootPath, second.RootPath) ||
				pathContains(second.RootPath, first.RootPath) {
				return nil, ErrBadSnapshot
			}
		}
	}

	pathCounts := make(map[string]int)
	for _, node := range state.nodes {
		pathCounts[node.Inode]++
	}
	for _, record := range snapshot.Inodes {
		if strings.TrimSpace(record.Inode) == "" || record.LinkCount < 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.inodes[record.Inode]; exists {
			return nil, ErrBadSnapshot
		}
		if record.LinkCount != pathCounts[record.Inode] {
			return nil, ErrBadSnapshot
		}
		state.inodes[record.Inode] = record
	}
	for _, node := range state.nodes {
		if _, exists := state.inodes[node.Inode]; !exists {
			return nil, ErrBadSnapshot
		}
	}

	for _, entry := range snapshot.Plans {
		if _, exists := state.plans[entry.TxID]; exists {
			return nil, ErrBadSnapshot
		}
		record := &planRecord{kind: entry.Kind}
		switch entry.Kind {
		case PlanRename:
			if entry.Rename == nil || entry.Rename.TxID != entry.TxID ||
				!validPlanState(entry.Rename.State) {
				return nil, ErrBadSnapshot
			}
			record.rename = copyRenamePlan(*entry.Rename)
			if entry.RenameResult != nil {
				if entry.Rename.State != PlanCommitted || entry.RenameResult.TxID != entry.TxID {
					return nil, ErrBadSnapshot
				}
				result := copyRenameResult(*entry.RenameResult)
				record.renameResult = &result
			} else if entry.Rename.State == PlanCommitted {
				return nil, ErrBadSnapshot
			}
		case PlanLink:
			if entry.Link == nil || entry.Link.TxID != entry.TxID ||
				!validPlanState(entry.Link.State) {
				return nil, ErrBadSnapshot
			}
			record.link = *entry.Link
			if entry.LinkResult != nil {
				if entry.Link.State != PlanCommitted || entry.LinkResult.TxID != entry.TxID {
					return nil, ErrBadSnapshot
				}
				result := *entry.LinkResult
				record.linkResult = &result
			} else if entry.Link.State == PlanCommitted {
				return nil, ErrBadSnapshot
			}
		default:
			return nil, ErrBadSnapshot
		}
		state.plans[entry.TxID] = record
	}

	lastSeq := 0
	for _, event := range state.audit {
		if event.Action == "" || event.Seq <= lastSeq {
			return nil, ErrBadSnapshot
		}
		lastSeq = event.Seq
	}
	if lastSeq > state.seq {
		return nil, ErrBadSnapshot
	}
	return state, nil
}

func validPlanState(state string) bool {
	return state == PlanPending || state == PlanCommitted || state == PlanAborted
}

func canonicalPath(raw string) string {
	return pathp.Clean(strings.TrimSpace(raw))
}

func pathContains(root, candidate string) bool {
	if root == candidate {
		return true
	}
	if root == "/" {
		return strings.HasPrefix(candidate, "/") && candidate != "/"
	}
	return strings.HasPrefix(candidate, root+"/")
}

func copyRenamePlan(plan RenamePlan) RenamePlan {
	plan.Descendants = append([]string(nil), plan.Descendants...)
	return plan
}

func copyRenameResult(result RenameResult) RenameResult {
	result.MovedPaths = append([]string(nil), result.MovedPaths...)
	return result
}

func (g *LinkEscapeGuard) validateParentLocked(path string) error {
	parent := pathp.Dir(path)
	if parent == path {
		return nil
	}
	if parent == "/" {
		if root, ok := g.nodes["/"]; ok && root.Kind != KindDir {
			return ErrNodeNotFound
		}
		return nil
	}
	node, ok := g.nodes[parent]
	if !ok || node.Kind != KindDir {
		return ErrNodeNotFound
	}
	return nil
}

func (g *LinkEscapeGuard) subtreeOfLocked(path string) (Subtree, bool) {
	var (
		found  Subtree
		exists bool
	)
	for _, subtree := range g.subtrees {
		if !pathContains(subtree.RootPath, path) {
			continue
		}
		if !exists || len(subtree.RootPath) > len(found.RootPath) {
			found = subtree
			exists = true
		}
	}
	return found, exists
}

func (g *LinkEscapeGuard) collectDescendantsLocked(base string) []string {
	descendants := make([]string, 0)
	for path := range g.nodes {
		if path != base && pathContains(base, path) {
			descendants = append(descendants, path)
		}
	}
	sort.Strings(descendants)
	return descendants
}

func (g *LinkEscapeGuard) descendantLimitExceededLocked(count int) bool {
	return g.cfg.MaxDescendants >= 0 && count > g.cfg.MaxDescendants
}

func (g *LinkEscapeGuard) validateDescendantLocked(descendant, subtreeID string) error {
	node, ok := g.nodes[descendant]
	if !ok {
		return ErrDescendantEscape
	}
	record, ok := g.inodes[node.Inode]
	if !ok || record.Outside {
		return ErrDescendantEscape
	}
	subtree, ok := g.subtreeOfLocked(descendant)
	if !ok || subtree.ID != subtreeID {
		return ErrDescendantEscape
	}
	return nil
}

func (g *LinkEscapeGuard) pendingPlansLocked() int {
	count := 0
	for _, plan := range g.plans {
		switch plan.kind {
		case PlanRename:
			if plan.rename.State == PlanPending {
				count++
			}
		case PlanLink:
			if plan.link.State == PlanPending {
				count++
			}
		}
	}
	return count
}

func (g *LinkEscapeGuard) record(action, txID, detail string) {
	g.seq++
	g.audit = append(g.audit, GuardAuditEvent{
		Seq:    g.seq,
		Action: action,
		TxID:   txID,
		Detail: detail,
	})
}

func (g *LinkEscapeGuard) reject(action, txID string, err error) error {
	g.record(action+".rejected", txID, err.Error())
	return err
}
