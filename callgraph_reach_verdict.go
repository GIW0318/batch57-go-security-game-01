package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidFunction  = errors.New("invalid function")
	ErrFunctionExists   = errors.New("function already exists")
	ErrFunctionNotFound = errors.New("function not found")
	ErrFunctionLimit    = errors.New("function limit reached")
	ErrInvalidEdge      = errors.New("invalid call edge")
	ErrEdgeExists       = errors.New("call edge already exists")
	ErrEdgeLimit        = errors.New("call edge limit reached")
	ErrInvalidEntries   = errors.New("invalid entry point set")
	ErrBadSnapshot      = errors.New("malformed call graph snapshot")
)

const callGraphSnapshotVersion = 1

// VerdictConfig carries the hard limits of the verdict module.
type VerdictConfig struct {
	MaxFunctions   int
	MaxEdges       int
	MaxGenerations int
}

// Function is one call graph node and its vulnerability mark.
type Function struct {
	ID         string
	Vulnerable bool
}

// CallEdge is one directed call edge and its resolution state.
type CallEdge struct {
	From     string
	To       string
	Resolved bool
}

// Verdict is one generation of reachability conclusions.
type Verdict struct {
	Generation          int
	EntryPoints         []string
	GraphDigest         string
	Reachable           []string
	Conservative        []string
	VulnerableReachable []string
	Stale               bool
	InvalidationReason  string
}

// ReachExplanation explains one function in the current verdict.
type ReachExplanation struct {
	FunctionID   string
	Generation   int
	Reachable    bool
	Path         []string
	Conservative bool
}

// VerdictStats is a read-only view of the module counters.
type VerdictStats struct {
	Functions         int
	Edges             int
	Generations       int
	CurrentGeneration int
}

type callEdgeKey struct {
	from string
	to   string
}

type storedVerdict struct {
	verdict Verdict
	paths   map[string][]string
}

type snapshotVerdict struct {
	Verdict Verdict             `json:"verdict"`
	Paths   map[string][]string `json:"paths"`
}

type callGraphSnapshot struct {
	Version           int               `json:"version"`
	Functions         []Function        `json:"functions"`
	Edges             []CallEdge        `json:"edges"`
	EntryPoints       []string          `json:"entry_points"`
	NextGeneration    int               `json:"next_generation"`
	CurrentGeneration int               `json:"current_generation"`
	Verdicts          []snapshotVerdict `json:"verdicts"`
}

// CallgraphReachVerdict owns the call graph, the entry point set and the
// generation history of vulnerability reachability verdicts.
type CallgraphReachVerdict struct {
	cfg VerdictConfig
	mu  sync.Mutex

	functions map[string]Function
	edges     map[callEdgeKey]CallEdge
	entries   []string

	verdicts          map[int]*storedVerdict
	generations       []int
	current           *storedVerdict
	currentGeneration int
	nextGeneration    int
}

// NewCallgraphReachVerdict builds an empty verdict module.
func NewCallgraphReachVerdict(cfg VerdictConfig) *CallgraphReachVerdict {
	return &CallgraphReachVerdict{
		cfg:            cfg,
		functions:      make(map[string]Function),
		edges:          make(map[callEdgeKey]CallEdge),
		verdicts:       make(map[int]*storedVerdict),
		nextGeneration: 1,
	}
}

// Config returns the limits the module was built with.
func (v *CallgraphReachVerdict) Config() VerdictConfig {
	return v.cfg
}

// AddFunction registers one call graph node.
func (v *CallgraphReachVerdict) AddFunction(id string, vulnerable bool) (Function, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if strings.TrimSpace(id) == "" {
		return Function{}, ErrInvalidFunction
	}
	if _, ok := v.functions[id]; ok {
		return Function{}, ErrFunctionExists
	}
	if v.cfg.MaxFunctions > 0 && len(v.functions) >= v.cfg.MaxFunctions {
		return Function{}, ErrFunctionLimit
	}

	function := Function{ID: id, Vulnerable: vulnerable}
	v.functions[id] = function
	v.invalidate("graph changed: function " + id + " added")
	return function, nil
}

// MarkVulnerable changes the vulnerability mark of one node.
func (v *CallgraphReachVerdict) MarkVulnerable(id string, vulnerable bool) (Function, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if strings.TrimSpace(id) == "" {
		return Function{}, ErrInvalidFunction
	}
	function, ok := v.functions[id]
	if !ok {
		return Function{}, ErrFunctionNotFound
	}
	if function.Vulnerable == vulnerable {
		return function, nil
	}

	function.Vulnerable = vulnerable
	v.functions[id] = function
	v.invalidate("graph changed: function " + id + " vulnerability changed")
	return function, nil
}

// AddCallEdge registers one directed call edge with its resolution state.
func (v *CallgraphReachVerdict) AddCallEdge(from, to string, resolved bool) (CallEdge, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" || from == to {
		return CallEdge{}, ErrInvalidEdge
	}
	if _, ok := v.functions[from]; !ok {
		return CallEdge{}, ErrFunctionNotFound
	}
	if _, ok := v.functions[to]; !ok {
		return CallEdge{}, ErrFunctionNotFound
	}

	key := callEdgeKey{from: from, to: to}
	if _, ok := v.edges[key]; ok {
		return CallEdge{}, ErrEdgeExists
	}
	if v.cfg.MaxEdges > 0 && len(v.edges) >= v.cfg.MaxEdges {
		return CallEdge{}, ErrEdgeLimit
	}

	edge := CallEdge{From: from, To: to, Resolved: resolved}
	v.edges[key] = edge
	v.invalidate("graph changed: call edge " + from + " -> " + to + " added")
	return edge, nil
}

// SetEntryPoints replaces the whole entry point set.
func (v *CallgraphReachVerdict) SetEntryPoints(ids []string) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if len(ids) == 0 {
		return ErrInvalidEntries
	}

	entries := make([]string, len(ids))
	copy(entries, ids)
	sort.Strings(entries)
	unique := entries[:0]
	for _, id := range entries {
		if len(unique) == 0 || unique[len(unique)-1] != id {
			unique = append(unique, id)
		}
	}
	entries = unique

	for _, id := range entries {
		if _, ok := v.functions[id]; !ok {
			return ErrFunctionNotFound
		}
	}

	if stringSlicesEqual(v.entries, entries) {
		return nil
	}

	v.entries = append([]string(nil), entries...)
	v.invalidate("entry points changed")
	return nil
}

// Evaluate computes or reuses the verdict for the current graph and entries.
func (v *CallgraphReachVerdict) Evaluate() (Verdict, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if len(v.entries) == 0 {
		return Verdict{}, ErrInvalidEntries
	}

	entries := append([]string(nil), v.entries...)
	digest := v.graphDigest()
	if v.current != nil {
		if !v.current.verdict.Stale &&
			v.current.verdict.GraphDigest == digest &&
			stringSlicesEqual(v.current.verdict.EntryPoints, entries) {
			return cloneVerdict(v.current.verdict), nil
		}

		reason := v.current.verdict.InvalidationReason
		if reason == "" {
			switch {
			case v.current.verdict.GraphDigest != digest:
				reason = "graph digest changed"
			case !stringSlicesEqual(v.current.verdict.EntryPoints, entries):
				reason = "entry points changed"
			default:
				reason = "verdict invalidated"
			}
		}
		v.invalidate(reason)
	}

	generation := v.nextGeneration
	if generation < 1 {
		generation = 1
	}
	v.nextGeneration = generation + 1

	reachable, conservative, paths := v.computeReachability()
	vulnerableReachable := make([]string, 0)
	for _, id := range reachable {
		if v.functions[id].Vulnerable {
			vulnerableReachable = append(vulnerableReachable, id)
		}
	}

	verdict := Verdict{
		Generation:          generation,
		EntryPoints:         cloneStrings(entries),
		GraphDigest:         digest,
		Reachable:           reachable,
		Conservative:        conservative,
		VulnerableReachable: vulnerableReachable,
		Stale:               false,
		InvalidationReason:  "",
	}
	stored := &storedVerdict{verdict: verdict, paths: paths}
	v.verdicts[generation] = stored
	v.generations = append(v.generations, generation)
	v.current = stored
	v.currentGeneration = generation
	v.pruneGenerations()

	return cloneVerdict(verdict), nil
}

// VerdictOf returns one historical generation.
func (v *CallgraphReachVerdict) VerdictOf(generation int) (Verdict, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	stored, ok := v.verdicts[generation]
	if !ok {
		return Verdict{}, false
	}
	return cloneVerdict(stored.verdict), true
}

// Generations lists all retained generations in ascending order.
func (v *CallgraphReachVerdict) Generations() []int {
	v.mu.Lock()
	defer v.mu.Unlock()

	result := make([]int, len(v.generations))
	copy(result, v.generations)
	return result
}

// Explain returns the current reachability path of one function.
func (v *CallgraphReachVerdict) Explain(functionID string) (ReachExplanation, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.current == nil || v.current.verdict.Stale {
		return ReachExplanation{}, false
	}
	path, ok := v.current.paths[functionID]
	if !ok {
		return ReachExplanation{}, false
	}

	conservative := false
	for _, id := range v.current.verdict.Conservative {
		if id == functionID {
			conservative = true
			break
		}
	}
	return ReachExplanation{
		FunctionID:   functionID,
		Generation:   v.current.verdict.Generation,
		Reachable:    true,
		Path:         cloneStrings(path),
		Conservative: conservative,
	}, true
}

// Stats returns a consistent view of the module counters.
func (v *CallgraphReachVerdict) Stats() VerdictStats {
	v.mu.Lock()
	defer v.mu.Unlock()

	return VerdictStats{
		Functions:         len(v.functions),
		Edges:             len(v.edges),
		Generations:       len(v.verdicts),
		CurrentGeneration: v.currentGeneration,
	}
}

// Snapshot exports functions, edges, entries and verdict generations.
func (v *CallgraphReachVerdict) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	functions := make([]Function, 0, len(v.functions))
	for _, function := range v.functions {
		functions = append(functions, function)
	}
	sort.Slice(functions, func(i, j int) bool {
		return functions[i].ID < functions[j].ID
	})

	edges := make([]CallEdge, 0, len(v.edges))
	for _, edge := range v.edges {
		edges = append(edges, edge)
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return edges[i].From < edges[j].From
		}
		return edges[i].To < edges[j].To
	})

	verdicts := make([]snapshotVerdict, 0, len(v.verdicts))
	for _, generation := range v.generations {
		stored := v.verdicts[generation]
		paths := make(map[string][]string, len(stored.paths))
		for id, path := range stored.paths {
			paths[id] = cloneStrings(path)
		}
		verdicts = append(verdicts, snapshotVerdict{
			Verdict: cloneVerdict(stored.verdict),
			Paths:   paths,
		})
	}

	snapshot := callGraphSnapshot{
		Version:           callGraphSnapshotVersion,
		Functions:         functions,
		Edges:             edges,
		EntryPoints:       cloneStrings(v.entries),
		NextGeneration:    v.nextGeneration,
		CurrentGeneration: v.currentGeneration,
		Verdicts:          verdicts,
	}
	return json.Marshal(snapshot)
}

// Restore loads a snapshot atomically.
func (v *CallgraphReachVerdict) Restore(data []byte) error {
	var snapshot callGraphSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != callGraphSnapshotVersion {
		return ErrBadSnapshot
	}

	functions := make(map[string]Function, len(snapshot.Functions))
	for _, function := range snapshot.Functions {
		if strings.TrimSpace(function.ID) == "" {
			return ErrBadSnapshot
		}
		if _, ok := functions[function.ID]; ok {
			return ErrBadSnapshot
		}
		functions[function.ID] = function
	}
	if v.cfg.MaxFunctions > 0 && len(functions) > v.cfg.MaxFunctions {
		return ErrBadSnapshot
	}

	edges := make(map[callEdgeKey]CallEdge, len(snapshot.Edges))
	for _, edge := range snapshot.Edges {
		if strings.TrimSpace(edge.From) == "" ||
			strings.TrimSpace(edge.To) == "" ||
			edge.From == edge.To {
			return ErrBadSnapshot
		}
		if _, ok := functions[edge.From]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := functions[edge.To]; !ok {
			return ErrBadSnapshot
		}
		key := callEdgeKey{from: edge.From, to: edge.To}
		if _, ok := edges[key]; ok {
			return ErrBadSnapshot
		}
		edges[key] = edge
	}
	if v.cfg.MaxEdges > 0 && len(edges) > v.cfg.MaxEdges {
		return ErrBadSnapshot
	}

	entries := normalizeStrings(snapshot.EntryPoints)
	for _, id := range entries {
		if _, ok := functions[id]; !ok {
			return ErrBadSnapshot
		}
	}

	verdicts := make(map[int]*storedVerdict, len(snapshot.Verdicts))
	generations := make([]int, 0, len(snapshot.Verdicts))
	maxGeneration := 0
	for _, item := range snapshot.Verdicts {
		generation := item.Verdict.Generation
		if generation <= 0 {
			return ErrBadSnapshot
		}
		if _, ok := verdicts[generation]; ok {
			return ErrBadSnapshot
		}
		if err := validateSnapshotVerdict(item, functions, edges); err != nil {
			return err
		}
		if generation > maxGeneration {
			maxGeneration = generation
		}
		verdicts[generation] = &storedVerdict{
			verdict: cloneVerdict(item.Verdict),
			paths:   clonePaths(item.Paths),
		}
		generations = append(generations, generation)
	}
	if v.cfg.MaxGenerations > 0 && len(verdicts) > v.cfg.MaxGenerations {
		return ErrBadSnapshot
	}
	sort.Ints(generations)

	if snapshot.NextGeneration < 1 {
		return ErrBadSnapshot
	}
	if maxGeneration > 0 && snapshot.NextGeneration <= maxGeneration {
		return ErrBadSnapshot
	}
	if snapshot.CurrentGeneration != 0 {
		if _, ok := verdicts[snapshot.CurrentGeneration]; !ok {
			return ErrBadSnapshot
		}
		if snapshot.CurrentGeneration != maxGeneration {
			return ErrBadSnapshot
		}
	} else if len(verdicts) > 0 {
		return ErrBadSnapshot
	}

	v.functions = functions
	v.edges = edges
	v.entries = append([]string(nil), entries...)
	v.verdicts = verdicts
	v.generations = generations
	v.currentGeneration = snapshot.CurrentGeneration
	v.current = nil
	if v.currentGeneration != 0 {
		v.current = v.verdicts[v.currentGeneration]
	}
	v.nextGeneration = snapshot.NextGeneration
	return nil
}

func (v *CallgraphReachVerdict) invalidate(reason string) {
	if v.current == nil || v.current.verdict.Stale {
		return
	}
	v.current.verdict.Stale = true
	v.current.verdict.InvalidationReason = reason
}

func (v *CallgraphReachVerdict) graphDigest() string {
	functions := make([]Function, 0, len(v.functions))
	for _, function := range v.functions {
		functions = append(functions, function)
	}
	sort.Slice(functions, func(i, j int) bool {
		return functions[i].ID < functions[j].ID
	})

	edges := make([]CallEdge, 0, len(v.edges))
	for _, edge := range v.edges {
		edges = append(edges, edge)
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return edges[i].From < edges[j].From
		}
		return edges[i].To < edges[j].To
	})

	payload := struct {
		Version   int        `json:"version"`
		Functions []Function `json:"functions"`
		Edges     []CallEdge `json:"edges"`
	}{
		Version:   callGraphSnapshotVersion,
		Functions: functions,
		Edges:     edges,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (v *CallgraphReachVerdict) computeReachability() ([]string, []string, map[string][]string) {
	adjacency := make(map[string][]CallEdge, len(v.functions))
	for _, edge := range v.edges {
		adjacency[edge.From] = append(adjacency[edge.From], edge)
	}
	for from := range adjacency {
		sort.Slice(adjacency[from], func(i, j int) bool {
			return adjacency[from][i].To < adjacency[from][j].To
		})
	}

	type queueItem struct {
		id   string
		path []string
	}
	visited := make(map[string]bool, len(v.functions))
	paths := make(map[string][]string, len(v.functions))
	queue := make([]queueItem, 0, len(v.functions))
	for _, entry := range v.entries {
		if visited[entry] {
			continue
		}
		visited[entry] = true
		path := []string{entry}
		paths[entry] = path
		queue = append(queue, queueItem{id: entry, path: path})
	}

	for head := 0; head < len(queue); head++ {
		item := queue[head]
		for _, edge := range adjacency[item.id] {
			if visited[edge.To] {
				continue
			}
			visited[edge.To] = true
			path := make([]string, len(item.path)+1)
			copy(path, item.path)
			path[len(path)-1] = edge.To
			paths[edge.To] = path
			queue = append(queue, queueItem{id: edge.To, path: path})
		}
	}

	reachable := make([]string, 0, len(visited))
	for id := range visited {
		reachable = append(reachable, id)
	}
	sort.Strings(reachable)

	conservativeSet := make(map[string]bool, len(visited))
	conservativeQueue := make([]string, 0, len(visited))
	for _, id := range reachable {
		for _, edge := range adjacency[id] {
			if edge.Resolved || conservativeSet[edge.To] {
				continue
			}
			conservativeSet[edge.To] = true
			conservativeQueue = append(conservativeQueue, edge.To)
		}
	}
	for head := 0; head < len(conservativeQueue); head++ {
		id := conservativeQueue[head]
		for _, edge := range adjacency[id] {
			if conservativeSet[edge.To] {
				continue
			}
			conservativeSet[edge.To] = true
			conservativeQueue = append(conservativeQueue, edge.To)
		}
	}

	conservative := make([]string, 0, len(conservativeSet))
	for id := range conservativeSet {
		conservative = append(conservative, id)
	}
	sort.Strings(conservative)
	return reachable, conservative, paths
}

func (v *CallgraphReachVerdict) pruneGenerations() {
	if v.cfg.MaxGenerations <= 0 {
		return
	}
	for len(v.verdicts) > v.cfg.MaxGenerations && len(v.generations) > 0 {
		oldest := v.generations[0]
		if v.current != nil && oldest == v.current.verdict.Generation {
			break
		}
		delete(v.verdicts, oldest)
		v.generations = v.generations[1:]
	}
}

func validateSnapshotVerdict(item snapshotVerdict, functions map[string]Function, edges map[callEdgeKey]CallEdge) error {
	verdict := item.Verdict
	if verdict.Generation <= 0 {
		return ErrBadSnapshot
	}
	if strings.TrimSpace(verdict.GraphDigest) == "" {
		return ErrBadSnapshot
	}
	if len(verdict.EntryPoints) == 0 || !isSortedUnique(verdict.EntryPoints) {
		return ErrBadSnapshot
	}
	for _, id := range verdict.EntryPoints {
		if _, ok := functions[id]; !ok {
			return ErrBadSnapshot
		}
	}
	if !isSortedUnique(verdict.Reachable) ||
		!isSortedUnique(verdict.Conservative) ||
		!isSortedUnique(verdict.VulnerableReachable) {
		return ErrBadSnapshot
	}
	for _, id := range verdict.Reachable {
		if _, ok := functions[id]; !ok {
			return ErrBadSnapshot
		}
	}
	if !isSubset(verdict.Conservative, verdict.Reachable) ||
		!isSubset(verdict.VulnerableReachable, verdict.Reachable) {
		return ErrBadSnapshot
	}
	if verdict.Stale && strings.TrimSpace(verdict.InvalidationReason) == "" {
		return ErrBadSnapshot
	}

	for _, id := range verdict.Reachable {
		path, ok := item.Paths[id]
		if !ok || len(path) == 0 || path[len(path)-1] != id {
			return ErrBadSnapshot
		}
		seen := make(map[string]bool, len(path))
		startFound := false
		for _, entry := range verdict.EntryPoints {
			if path[0] == entry {
				startFound = true
				break
			}
		}
		if !startFound {
			return ErrBadSnapshot
		}
		for _, id := range path {
			if _, ok := functions[id]; !ok {
				return ErrBadSnapshot
			}
			if seen[id] {
				return ErrBadSnapshot
			}
			seen[id] = true
		}
		for i := 1; i < len(path); i++ {
			if _, ok := edges[callEdgeKey{from: path[i-1], to: path[i]}]; !ok {
				return ErrBadSnapshot
			}
		}
	}
	for id := range item.Paths {
		if _, ok := functions[id]; !ok || !containsString(verdict.Reachable, id) {
			return ErrBadSnapshot
		}
	}
	return nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func normalizeStrings(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	result := make([]string, len(values))
	copy(result, values)
	sort.Strings(result)
	unique := result[:0]
	for _, value := range result {
		if len(unique) == 0 || unique[len(unique)-1] != value {
			unique = append(unique, value)
		}
	}
	return unique
}

func isSortedUnique(values []string) bool {
	for i := 1; i < len(values); i++ {
		if values[i-1] >= values[i] {
			return false
		}
	}
	return true
}

func isSubset(subset, set []string) bool {
	if len(subset) > len(set) {
		return false
	}
	index := 0
	for _, value := range subset {
		for index < len(set) && set[index] < value {
			index++
		}
		if index >= len(set) || set[index] != value {
			return false
		}
	}
	return true
}

func stringSlicesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func cloneStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	result := make([]string, len(values))
	copy(result, values)
	return result
}

func cloneVerdict(verdict Verdict) Verdict {
	verdict.EntryPoints = cloneStrings(verdict.EntryPoints)
	verdict.Reachable = cloneStrings(verdict.Reachable)
	verdict.Conservative = cloneStrings(verdict.Conservative)
	verdict.VulnerableReachable = cloneStrings(verdict.VulnerableReachable)
	return verdict
}

func clonePaths(paths map[string][]string) map[string][]string {
	result := make(map[string][]string, len(paths))
	for id, path := range paths {
		result[id] = cloneStrings(path)
	}
	return result
}
