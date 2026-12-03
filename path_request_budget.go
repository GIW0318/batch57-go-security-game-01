package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidRequest  = errors.New("invalid path request")
	ErrRequestExists   = errors.New("path request already exists")
	ErrRequestNotFound = errors.New("path request not found")
	ErrRequestSettled  = errors.New("path request already settled")
	ErrInvalidPriority = errors.New("invalid path priority")
	ErrRequestLimit    = errors.New("path request limit reached")
	ErrBudgetExhausted = errors.New("tick solve budget exhausted")
	ErrInvalidCacheKey = errors.New("invalid cache entry")
	ErrPendingRequests = errors.New("pending requests must be settled")
	ErrBadSnapshot     = errors.New("malformed path snapshot")
)

// Path priorities. The higher the value, the earlier the request is processed.
const (
	PriorityLow  = 1
	PriorityMid  = 2
	PriorityHigh = 3
)

// Path request states.
const (
	PathPending  = "pending"
	PathSolved   = "solved"
	PathDegraded = "degraded"
)

// PathConfig carries the hard limits of the budget.
type PathConfig struct {
	MaxRequests int
	TickBudget  int
}

// Cell is one grid coordinate.
type Cell struct {
	X int
	Y int
}

// PathRequest asks for one path from Start to Goal.
type PathRequest struct {
	RequestID string
	Start     Cell
	Goal      Cell
	Priority  int
	CacheKey  string
}

// PathResult reports the outcome of one path request.
type PathResult struct {
	RequestID string
	State     string
	Cached    bool
	Degraded  bool
	Path      []Cell
	Cost      int
	Tick      uint64
	Seq       uint64
}

// TickReport summarises one settle pass.
type TickReport struct {
	Tick        uint64
	Solved      []string
	Cached      []string
	DegradedNow []string
	BudgetUsed  int
	BudgetLeft  int
}

// PathRequestBudget owns pending path requests, the per-tick solve budget and
// the cache of solved paths.
type PathRequestBudget struct {
	cfg        PathConfig
	mu         sync.Mutex
	tick       uint64
	nextSeq    uint64
	budgetUsed int
	requests   map[string]*PathResult
	pending    []string
	cache      map[string][]Cell
	details    map[string]requestDetail
}

// NewPathRequestBudget builds an empty budget with the given limits.
func NewPathRequestBudget(cfg PathConfig) *PathRequestBudget {
	return &PathRequestBudget{
		cfg:      cfg,
		requests: make(map[string]*PathResult),
		cache:    make(map[string][]Cell),
		details:  make(map[string]requestDetail),
	}
}

// Config returns the limits the budget was built with.
func (b *PathRequestBudget) Config() PathConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// Tick returns the current logical tick.
func (b *PathRequestBudget) Tick() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tick
}

// BudgetLeft returns the remaining solve budget of the current tick.
func (b *PathRequestBudget) BudgetLeft() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg.TickBudget - b.budgetUsed
}

// SubmitPath adds one path request to the pending set.
func (b *PathRequestBudget) SubmitPath(req PathRequest) (PathResult, error) {
	if strings.TrimSpace(req.RequestID) == "" {
		return PathResult{}, ErrInvalidRequest
	}
	if req.Priority < PriorityLow || req.Priority > PriorityHigh {
		return PathResult{}, ErrInvalidPriority
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, exists := b.requests[req.RequestID]; exists {
		return PathResult{}, ErrRequestExists
	}
	if b.cfg.MaxRequests > 0 && len(b.requests) >= b.cfg.MaxRequests {
		return PathResult{}, ErrRequestLimit
	}

	b.nextSeq++
	result := &PathResult{
		RequestID: req.RequestID,
		State:     PathPending,
		Path:      nil,
		Tick:      b.tick,
		Seq:       b.nextSeq,
	}
	b.requests[req.RequestID] = result
	b.pending = append(b.pending, req.RequestID)
	b.details[req.RequestID] = requestDetail{
		Start:    req.Start,
		Goal:     req.Goal,
		Priority: req.Priority,
		CacheKey: req.CacheKey,
	}

	return cloneResult(result), nil
}

// Solve solves one pending request immediately when budget allows it.
func (b *PathRequestBudget) Solve(requestID string) (PathResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	result, ok := b.requests[requestID]
	if !ok {
		return PathResult{}, ErrRequestNotFound
	}
	if result.State != PathPending {
		return PathResult{}, ErrRequestSettled
	}

	detail := b.details[result.RequestID]
	if path, hit := b.lookupCache(detail.CacheKey); hit {
		result.State = PathSolved
		result.Cached = true
		result.Degraded = false
		result.Cost = 0
		result.Path = path
		b.removePending(requestID)
		return cloneResult(result), nil
	}

	if b.budgetUsed >= b.cfg.TickBudget {
		return PathResult{}, ErrBudgetExhausted
	}

	b.budgetUsed++
	result.State = PathSolved
	result.Cached = false
	result.Degraded = false
	result.Cost = 1
	result.Path = buildSolvedPath(detail.Start, detail.Goal)
	b.removePending(requestID)

	return cloneResult(result), nil
}

// Degrade turns one pending request into a straight-line fallback.
func (b *PathRequestBudget) Degrade(requestID string) (PathResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	result, ok := b.requests[requestID]
	if !ok {
		return PathResult{}, ErrRequestNotFound
	}
	if result.State != PathPending {
		return PathResult{}, ErrRequestSettled
	}

	detail := b.details[result.RequestID]
	result.State = PathDegraded
	result.Cached = false
	result.Degraded = true
	result.Cost = 0
	result.Path = straightLine(detail.Start, detail.Goal)
	b.removePending(requestID)

	return cloneResult(result), nil
}

// CacheHit reports whether one request has a cached path.
func (b *PathRequestBudget) CacheHit(requestID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	detail, ok := b.details[requestID]
	if !ok || detail.CacheKey == "" {
		return false
	}
	_, hit := b.cache[detail.CacheKey]
	return hit
}

// PutCache stores one path under a cache key.
func (b *PathRequestBudget) PutCache(key string, path []Cell) error {
	if strings.TrimSpace(key) == "" {
		return ErrInvalidCacheKey
	}
	if len(path) == 0 {
		return ErrInvalidCacheKey
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.cache[key] = cloneCells(path)
	return nil
}

// Settle processes every pending request of the current tick in order.
func (b *PathRequestBudget) Settle() (TickReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	report := TickReport{
		Tick:        b.tick,
		Solved:      []string{},
		Cached:      []string{},
		DegradedNow: []string{},
	}

	ordered := b.orderedPendingLocked()
	for _, id := range ordered {
		result := b.requests[id]
		detail := b.details[result.RequestID]

		if path, hit := b.lookupCache(detail.CacheKey); hit {
			result.State = PathSolved
			result.Cached = true
			result.Degraded = false
			result.Cost = 0
			result.Path = path
			report.Cached = append(report.Cached, id)
			continue
		}

		if b.budgetUsed < b.cfg.TickBudget {
			b.budgetUsed++
			result.State = PathSolved
			result.Cached = false
			result.Degraded = false
			result.Cost = 1
			result.Path = buildSolvedPath(detail.Start, detail.Goal)
			report.Solved = append(report.Solved, id)
			continue
		}

		result.State = PathDegraded
		result.Cached = false
		result.Degraded = true
		result.Cost = 0
		result.Path = straightLine(detail.Start, detail.Goal)
		report.DegradedNow = append(report.DegradedNow, id)
	}

	b.pending = b.pending[:0]
	report.BudgetUsed = b.budgetUsed
	report.BudgetLeft = b.cfg.TickBudget - b.budgetUsed

	return report, nil
}

// NextTick advances the logical tick after the pending set is empty.
func (b *PathRequestBudget) NextTick() (TickReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.pending) > 0 {
		return TickReport{}, ErrPendingRequests
	}

	b.tick++
	b.budgetUsed = 0

	return TickReport{
		Tick:        b.tick,
		Solved:      []string{},
		Cached:      []string{},
		DegradedNow: []string{},
		BudgetUsed:  0,
		BudgetLeft:  b.cfg.TickBudget,
	}, nil
}

// ResultOf returns one request record.
func (b *PathRequestBudget) ResultOf(requestID string) (PathResult, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	result, ok := b.requests[requestID]
	if !ok {
		return PathResult{}, false
	}
	return cloneResult(result), true
}

// Pending lists pending requests in settlement order.
func (b *PathRequestBudget) Pending() []PathResult {
	b.mu.Lock()
	defer b.mu.Unlock()

	out := make([]PathResult, 0, len(b.pending))
	for _, id := range b.orderedPendingLocked() {
		out = append(out, cloneResult(b.requests[id]))
	}
	return out
}

// Snapshot exports tick, budget usage, requests and cached paths.
func (b *PathRequestBudget) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snap := snapshotData{
		Version:    snapshotVersion,
		Config:     b.cfg,
		Tick:       b.tick,
		NextSeq:    b.nextSeq,
		BudgetUsed: b.budgetUsed,
		Requests:   make([]snapshotRequest, 0, len(b.requests)),
		Cache:      make(map[string][]Cell, len(b.cache)),
	}

	for id, result := range b.requests {
		detail := b.details[result.RequestID]
		snap.Requests = append(snap.Requests, snapshotRequest{
			Request: PathRequest{
				RequestID: id,
				Start:     detail.Start,
				Goal:      detail.Goal,
				Priority:  detail.Priority,
				CacheKey:  detail.CacheKey,
			},
			Result:  cloneResult(result),
			Pending: result.State == PathPending,
		})
	}
	sort.Slice(snap.Requests, func(i, j int) bool {
		return snap.Requests[i].Result.Seq < snap.Requests[j].Result.Seq
	})

	for key, path := range b.cache {
		snap.Cache[key] = cloneCells(path)
	}

	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (b *PathRequestBudget) Restore(data []byte) error {
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	requests := make(map[string]*PathResult, len(snap.Requests))
	details := make(map[string]requestDetail, len(snap.Requests))
	pending := make([]string, 0, len(snap.Requests))
	for i := range snap.Requests {
		entry := snap.Requests[i]
		if entry.Request.RequestID == "" || entry.Result.RequestID != entry.Request.RequestID {
			return ErrBadSnapshot
		}
		if _, dup := requests[entry.Request.RequestID]; dup {
			return ErrBadSnapshot
		}
		result := entry.Result
		result.Path = cloneCells(entry.Result.Path)
		requests[entry.Request.RequestID] = &result
		details[entry.Request.RequestID] = requestDetail{
			Start:    entry.Request.Start,
			Goal:     entry.Request.Goal,
			Priority: entry.Request.Priority,
			CacheKey: entry.Request.CacheKey,
		}
		if entry.Pending && result.State == PathPending {
			pending = append(pending, entry.Request.RequestID)
		}
	}

	cache := make(map[string][]Cell, len(snap.Cache))
	for key, path := range snap.Cache {
		if strings.TrimSpace(key) == "" || len(path) == 0 {
			return ErrBadSnapshot
		}
		cache[key] = cloneCells(path)
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.cfg = snap.Config
	b.tick = snap.Tick
	b.nextSeq = snap.NextSeq
	b.budgetUsed = snap.BudgetUsed
	b.requests = requests
	b.cache = cache
	b.details = details

	sort.Slice(pending, func(i, j int) bool {
		return requests[pending[i]].Seq < requests[pending[j]].Seq
	})
	b.pending = pending

	return nil
}

const snapshotVersion = 1

type snapshotData struct {
	Version    int               `json:"version"`
	Config     PathConfig        `json:"config"`
	Tick       uint64            `json:"tick"`
	NextSeq    uint64            `json:"nextSeq"`
	BudgetUsed int               `json:"budgetUsed"`
	Requests   []snapshotRequest `json:"requests"`
	Cache      map[string][]Cell `json:"cache"`
}

type snapshotRequest struct {
	Request PathRequest `json:"request"`
	Result  PathResult  `json:"result"`
	Pending bool        `json:"pending"`
}

type requestDetail struct {
	Start    Cell
	Goal     Cell
	Priority int
	CacheKey string
}

// orderedPendingLocked returns pending request IDs in settlement order:
// higher priority first, then the monotonic submission sequence.
func (b *PathRequestBudget) orderedPendingLocked() []string {
	ordered := make([]string, len(b.pending))
	copy(ordered, b.pending)
	sort.SliceStable(ordered, func(i, j int) bool {
		left := b.requests[ordered[i]]
		right := b.requests[ordered[j]]
		if left.Seq == right.Seq {
			return false
		}
		leftPriority := b.details[left.RequestID].Priority
		rightPriority := b.details[right.RequestID].Priority
		if leftPriority != rightPriority {
			return leftPriority > rightPriority
		}
		return left.Seq < right.Seq
	})
	return ordered
}

// removePending drops one request from the pending set under the held lock.
func (b *PathRequestBudget) removePending(requestID string) {
	for i, id := range b.pending {
		if id == requestID {
			b.pending = append(b.pending[:i], b.pending[i+1:]...)
			return
		}
	}
}

// lookupCache returns a private copy of the cached path for a non-empty key.
func (b *PathRequestBudget) lookupCache(key string) ([]Cell, bool) {
	if key == "" {
		return nil, false
	}
	path, ok := b.cache[key]
	if !ok {
		return nil, false
	}
	return cloneCells(path), true
}

// buildSolvedPath walks the Manhattan distance cell by cell, first along X and
// then along Y, producing a deterministic fully-solved path.
func buildSolvedPath(start, goal Cell) []Cell {
	path := []Cell{start}

	stepX := 0
	switch {
	case goal.X > start.X:
		stepX = 1
	case goal.X < start.X:
		stepX = -1
	}
	for x := start.X + stepX; stepX != 0 && ((stepX > 0 && x <= goal.X) || (stepX < 0 && x >= goal.X)); x += stepX {
		path = append(path, Cell{X: x, Y: start.Y})
	}

	stepY := 0
	switch {
	case goal.Y > start.Y:
		stepY = 1
	case goal.Y < start.Y:
		stepY = -1
	}
	for y := start.Y + stepY; stepY != 0 && ((stepY > 0 && y <= goal.Y) || (stepY < 0 && y >= goal.Y)); y += stepY {
		path = append(path, Cell{X: goal.X, Y: y})
	}

	return path
}

// straightLine is the degraded fallback: only the start and goal cells.
func straightLine(start, goal Cell) []Cell {
	return []Cell{{X: start.X, Y: start.Y}, {X: goal.X, Y: goal.Y}}
}

func cloneCells(path []Cell) []Cell {
	if len(path) == 0 {
		return nil
	}
	clone := make([]Cell, len(path))
	copy(clone, path)
	return clone
}

func cloneResult(result *PathResult) PathResult {
	clone := *result
	clone.Path = cloneCells(result.Path)
	return clone
}
