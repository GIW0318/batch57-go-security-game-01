package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors returned by the material variant key registry.
var (
	ErrInvalidGroups   = errors.New("invalid variant groups")
	ErrGroupLimit      = errors.New("variant group limit reached")
	ErrFeatureLimit    = errors.New("variant feature limit reached")
	ErrInvalidLimits   = errors.New("invalid variant limits")
	ErrUnknownFeature  = errors.New("unknown variant feature")
	ErrKeyTooLong      = errors.New("variant key too long")
	ErrBudgetExhausted = errors.New("variant request budget exhausted")
	ErrUnknownVariant  = errors.New("unknown variant key")
	ErrParentCycle     = errors.New("variant parent cycle")
	ErrParentDepth     = errors.New("variant parent depth exceeded")
	ErrBadSnapshot     = errors.New("malformed variant snapshot")
)

// Variant states.
const (
	VariantPending  = "pending"
	VariantReady    = "ready"
	VariantFallback = "fallback"
)

// VariantGroup is one mutually exclusive feature group.
type VariantGroup struct {
	Name     string
	Features []string
	Default  string
}

// KeyLimits carries the hard limits of the module.
type KeyLimits struct {
	MaxGroups           int
	MaxFeaturesPerGroup int
	MaxKeyLen           int
	MaxParents          int
	MaxRequestsPerFrame int
}

// NormalizedKey is the canonical variant key of one feature set.
type NormalizedKey struct {
	Key     string
	Ignored []string
}

// VariantRequest is one build request booked for the current frame.
type VariantRequest struct {
	Key    string
	Frame  int
	Merged bool
}

// VariantState is one variant table entry.
type VariantState struct {
	Key            string
	State          string
	Parent         string
	RequestedFrame int
	ReadyFrame     int
}

// FrameReport summarises one settled frame.
type FrameReport struct {
	Frame     int
	Requested int
	Merged    int
	Dropped   int
	Satisfied int
}

// VariantStats accumulates module wide counters.
type VariantStats struct {
	Normalized int
	Requested  int
	Merged     int
	Dropped    int
	Ready      int
	Fallbacks  int
}

type variantEntry struct {
	state          string
	requestedFrame int
	readyFrame     int
}

type groupTable struct {
	groups       []VariantGroup
	groupIndex   map[string]int
	featureIndex []map[string]int
	defaultIndex []int
}

const snapshotVersion = 1

type registrySnapshot struct {
	Version        int               `json:"version"`
	Groups         []VariantGroup    `json:"groups"`
	Limits         KeyLimits         `json:"limits"`
	Frame          int               `json:"frame"`
	Entries        []VariantState    `json:"entries"`
	Parents        map[string]string `json:"parents"`
	FrameRequests  []string          `json:"frame_requests"`
	FrameMerged    int               `json:"frame_merged"`
	FrameDropped   int               `json:"frame_dropped"`
	FrameSatisfied int               `json:"frame_satisfied"`
	Stats          VariantStats      `json:"stats"`
}

// MaterialVariantKeyRegistry normalizes shader feature keys, books bounded
// per frame build requests and resolves ready variants with parent fallback.
type MaterialVariantKeyRegistry struct {
	mu sync.Mutex

	groups       []VariantGroup
	groupIndex   map[string]int
	featureIndex []map[string]int
	defaultIndex []int
	limits       KeyLimits

	frame int

	entries        map[string]*variantEntry
	parents        map[string]string
	frameRequests  map[string]struct{}
	frameMerged    int
	frameDropped   int
	frameSatisfied int

	stats VariantStats
}

// NewMaterialVariantKeyRegistry builds a registry from mutually exclusive
// feature groups and the given limits.
func NewMaterialVariantKeyRegistry(groups []VariantGroup, limits KeyLimits) (*MaterialVariantKeyRegistry, error) {
	if err := validateLimits(limits); err != nil {
		return nil, err
	}
	table, err := buildGroupTable(groups, limits)
	if err != nil {
		return nil, err
	}
	return &MaterialVariantKeyRegistry{
		groups:        table.groups,
		groupIndex:    table.groupIndex,
		featureIndex:  table.featureIndex,
		defaultIndex:  table.defaultIndex,
		limits:        limits,
		frame:         1,
		entries:       make(map[string]*variantEntry),
		parents:       make(map[string]string),
		frameRequests: make(map[string]struct{}),
	}, nil
}

// Groups returns the registered feature groups.
func (r *MaterialVariantKeyRegistry) Groups() []VariantGroup {
	r.mu.Lock()
	defer r.mu.Unlock()
	return copyGroups(r.groups)
}

// Normalize fills group defaults and folds mutually exclusive features into
// one canonical key.
func (r *MaterialVariantKeyRegistry) Normalize(features []string) (NormalizedKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	seen := make([]map[int]struct{}, len(r.groups))
	for _, feature := range features {
		groupName, featureName, ok := strings.Cut(feature, ":")
		if !ok {
			return NormalizedKey{}, ErrUnknownFeature
		}
		groupPos, ok := r.groupIndex[groupName]
		if !ok {
			return NormalizedKey{}, ErrUnknownFeature
		}
		featurePos, ok := r.featureIndex[groupPos][featureName]
		if !ok {
			return NormalizedKey{}, ErrUnknownFeature
		}
		if seen[groupPos] == nil {
			seen[groupPos] = make(map[int]struct{})
		}
		seen[groupPos][featurePos] = struct{}{}
	}

	chosen := make([]int, len(r.groups))
	ignored := make([]string, 0)
	var key strings.Builder
	for groupPos, group := range r.groups {
		chosen[groupPos] = r.defaultIndex[groupPos]
		if len(seen[groupPos]) > 0 {
			for featurePos := range group.Features {
				if _, ok := seen[groupPos][featurePos]; ok {
					chosen[groupPos] = featurePos
					break
				}
			}
		}

		if groupPos > 0 {
			key.WriteByte(';')
		}
		key.WriteString(group.Name)
		key.WriteByte('=')
		key.WriteString(group.Features[chosen[groupPos]])

		for featurePos, feature := range group.Features {
			if featurePos == chosen[groupPos] {
				continue
			}
			if _, ok := seen[groupPos][featurePos]; ok {
				ignored = append(ignored, group.Name+":"+feature)
			}
		}
	}

	normalized := key.String()
	if len(normalized) > r.limits.MaxKeyLen {
		return NormalizedKey{}, ErrKeyTooLong
	}
	r.stats.Normalized++
	return NormalizedKey{Key: normalized, Ignored: ignored}, nil
}

// Request books one build request for the canonical key in the current frame.
func (r *MaterialVariantKeyRegistry) Request(normalized string) (VariantRequest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.frameRequests[normalized]; ok {
		r.frameMerged++
		r.stats.Merged++
		return VariantRequest{Key: normalized, Frame: r.frame, Merged: true}, nil
	}
	if _, ok := r.bookLocked(normalized); !ok {
		return VariantRequest{}, ErrBudgetExhausted
	}
	return VariantRequest{Key: normalized, Frame: r.frame}, nil
}

// Resolve returns the usable variant of one key, falling back to its parent
// key and booking a missing build request when needed.
func (r *MaterialVariantKeyRegistry) Resolve(normalized string) (VariantState, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.resolveLocked(normalized)
	if ok && state.State == VariantFallback {
		r.stats.Fallbacks++
	}
	return state, ok
}

// MarkReady moves one requested key into the ready state.
func (r *MaterialVariantKeyRegistry) MarkReady(normalized string) (VariantState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.entries[normalized]
	if !ok {
		return VariantState{}, ErrUnknownVariant
	}
	if entry.state != VariantReady {
		entry.state = VariantReady
		entry.readyFrame = r.frame
		r.frameSatisfied++
		r.stats.Ready++
	}
	return r.variantState(normalized, entry), nil
}

// SetParent links a fallback parent for one canonical key.
func (r *MaterialVariantKeyRegistry) SetParent(child, parent string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if child == parent {
		return ErrParentCycle
	}

	depth := 1
	seen := map[string]struct{}{child: {}}
	cur := parent
	depthExceeded := false
	for cur != "" {
		if _, ok := seen[cur]; ok {
			return ErrParentCycle
		}
		seen[cur] = struct{}{}
		next, ok := r.parents[cur]
		if !ok {
			break
		}
		depth++
		if depth > r.limits.MaxParents {
			depthExceeded = true
		}
		cur = next
	}
	if depthExceeded {
		return ErrParentDepth
	}
	r.parents[child] = parent
	return nil
}

// AdvanceFrame settles the current frame and opens the next one.
func (r *MaterialVariantKeyRegistry) AdvanceFrame() FrameReport {
	r.mu.Lock()
	defer r.mu.Unlock()

	report := FrameReport{
		Frame:     r.frame,
		Requested: len(r.frameRequests),
		Merged:    r.frameMerged,
		Dropped:   r.frameDropped,
		Satisfied: r.frameSatisfied,
	}
	r.frame++
	r.frameRequests = make(map[string]struct{})
	r.frameMerged = 0
	r.frameDropped = 0
	r.frameSatisfied = 0
	return report
}

// SetBudget replaces the per frame request budget.
func (r *MaterialVariantKeyRegistry) SetBudget(maxRequests int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if maxRequests <= 0 {
		return ErrInvalidLimits
	}
	r.limits.MaxRequestsPerFrame = maxRequests
	return nil
}

// Stats returns a copy of the registry counters.
func (r *MaterialVariantKeyRegistry) Stats() VariantStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// Snapshot exports groups, entries, parents, counters and the frame number.
func (r *MaterialVariantKeyRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entryKeys := make([]string, 0, len(r.entries))
	for key := range r.entries {
		entryKeys = append(entryKeys, key)
	}
	sort.Strings(entryKeys)
	entries := make([]VariantState, 0, len(entryKeys))
	for _, key := range entryKeys {
		entries = append(entries, r.variantState(key, r.entries[key]))
	}

	parents := make(map[string]string, len(r.parents))
	for child, parent := range r.parents {
		parents[child] = parent
	}

	requests := make([]string, 0, len(r.frameRequests))
	for key := range r.frameRequests {
		requests = append(requests, key)
	}
	sort.Strings(requests)

	snapshot := registrySnapshot{
		Version:        snapshotVersion,
		Groups:         copyGroups(r.groups),
		Limits:         r.limits,
		Frame:          r.frame,
		Entries:        entries,
		Parents:        parents,
		FrameRequests:  requests,
		FrameMerged:    r.frameMerged,
		FrameDropped:   r.frameDropped,
		FrameSatisfied: r.frameSatisfied,
		Stats:          r.stats,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the registry state atomically from a snapshot.
func (r *MaterialVariantKeyRegistry) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var snapshot registrySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.Frame < 1 {
		return ErrBadSnapshot
	}
	if err := validateLimits(snapshot.Limits); err != nil {
		return ErrBadSnapshot
	}
	table, err := buildGroupTable(snapshot.Groups, snapshot.Limits)
	if err != nil {
		return ErrBadSnapshot
	}
	if !validStats(snapshot.Stats) || snapshot.FrameMerged < 0 || snapshot.FrameDropped < 0 || snapshot.FrameSatisfied < 0 {
		return ErrBadSnapshot
	}
	if snapshot.FrameMerged > snapshot.Stats.Merged ||
		snapshot.FrameDropped > snapshot.Stats.Dropped ||
		snapshot.FrameSatisfied > snapshot.Stats.Ready {
		return ErrBadSnapshot
	}

	parents := make(map[string]string, len(snapshot.Parents))
	for child, parent := range snapshot.Parents {
		parents[child] = parent
	}
	if err := validateParentGraph(parents, snapshot.Limits.MaxParents); err != nil {
		return ErrBadSnapshot
	}

	entries := make(map[string]*variantEntry, len(snapshot.Entries))
	readyEntries := 0
	for _, state := range snapshot.Entries {
		if _, exists := entries[state.Key]; exists {
			return ErrBadSnapshot
		}
		if state.RequestedFrame < 1 || state.RequestedFrame > snapshot.Frame {
			return ErrBadSnapshot
		}
		switch state.State {
		case VariantPending:
			if state.ReadyFrame != 0 {
				return ErrBadSnapshot
			}
		case VariantReady:
			if state.ReadyFrame < 1 || state.ReadyFrame > snapshot.Frame {
				return ErrBadSnapshot
			}
			readyEntries++
		default:
			return ErrBadSnapshot
		}
		if state.Parent != parents[state.Key] {
			return ErrBadSnapshot
		}
		entries[state.Key] = &variantEntry{
			state:          state.State,
			requestedFrame: state.RequestedFrame,
			readyFrame:     state.ReadyFrame,
		}
	}
	if len(entries) > snapshot.Stats.Requested || readyEntries > snapshot.Stats.Ready {
		return ErrBadSnapshot
	}

	frameRequests := make(map[string]struct{}, len(snapshot.FrameRequests))
	for _, key := range snapshot.FrameRequests {
		if _, exists := frameRequests[key]; exists {
			return ErrBadSnapshot
		}
		entry, ok := entries[key]
		if !ok || entry.requestedFrame != snapshot.Frame {
			return ErrBadSnapshot
		}
		frameRequests[key] = struct{}{}
	}
	if len(frameRequests) > snapshot.Stats.Requested {
		return ErrBadSnapshot
	}

	r.groups = table.groups
	r.groupIndex = table.groupIndex
	r.featureIndex = table.featureIndex
	r.defaultIndex = table.defaultIndex
	r.limits = snapshot.Limits
	r.frame = snapshot.Frame
	r.entries = entries
	r.parents = parents
	r.frameRequests = frameRequests
	r.frameMerged = snapshot.FrameMerged
	r.frameDropped = snapshot.FrameDropped
	r.frameSatisfied = snapshot.FrameSatisfied
	r.stats = snapshot.Stats
	return nil
}

func (r *MaterialVariantKeyRegistry) bookLocked(key string) (*variantEntry, bool) {
	if _, ok := r.frameRequests[key]; ok {
		return r.entries[key], true
	}
	if len(r.frameRequests) >= r.limits.MaxRequestsPerFrame {
		r.frameDropped++
		r.stats.Dropped++
		return nil, false
	}

	r.frameRequests[key] = struct{}{}
	r.stats.Requested++
	entry, ok := r.entries[key]
	if !ok {
		entry = &variantEntry{state: VariantPending, requestedFrame: r.frame}
		r.entries[key] = entry
	} else {
		entry.requestedFrame = r.frame
	}
	return entry, true
}

func (r *MaterialVariantKeyRegistry) resolveLocked(key string) (VariantState, bool) {
	if entry, ok := r.entries[key]; ok {
		state := r.variantState(key, entry)
		return state, entry.state == VariantReady
	}

	parent, hasParent := r.parents[key]
	if !hasParent || parent == "" {
		r.bookLocked(key)
		return VariantState{}, false
	}

	parentEntry, parentExists := r.entries[parent]
	if parentExists && parentEntry.state != VariantReady {
		return VariantState{}, false
	}
	if !parentExists {
		fallbackEntry, fallbackKey, hasFallback := r.readyAncestorLocked(r.parents[parent])
		r.bookLocked(parent)
		if !hasFallback {
			return VariantState{}, false
		}
		return VariantState{
			Key:        key,
			State:      VariantFallback,
			Parent:     fallbackKey,
			ReadyFrame: fallbackEntry.readyFrame,
		}, true
	}

	childEntry, booked := r.bookLocked(key)
	state := VariantState{
		Key:        key,
		State:      VariantFallback,
		Parent:     parent,
		ReadyFrame: parentEntry.readyFrame,
	}
	if booked && childEntry != nil {
		state.RequestedFrame = childEntry.requestedFrame
	}
	return state, true
}

func (r *MaterialVariantKeyRegistry) readyAncestorLocked(start string) (*variantEntry, string, bool) {
	seen := make(map[string]struct{})
	cur := start
	for cur != "" {
		if _, ok := seen[cur]; ok {
			return nil, "", false
		}
		seen[cur] = struct{}{}
		if entry, ok := r.entries[cur]; ok {
			if entry.state != VariantReady {
				return nil, "", false
			}
			return entry, cur, true
		}
		next, ok := r.parents[cur]
		if !ok {
			break
		}
		cur = next
	}
	return nil, "", false
}

func (r *MaterialVariantKeyRegistry) variantState(key string, entry *variantEntry) VariantState {
	return VariantState{
		Key:            key,
		State:          entry.state,
		Parent:         r.parents[key],
		RequestedFrame: entry.requestedFrame,
		ReadyFrame:     entry.readyFrame,
	}
}

func validateLimits(limits KeyLimits) error {
	if limits.MaxParents < 1 || limits.MaxParents > 3 ||
		limits.MaxKeyLen <= 0 || limits.MaxRequestsPerFrame <= 0 {
		return ErrInvalidLimits
	}
	return nil
}

func buildGroupTable(groups []VariantGroup, limits KeyLimits) (*groupTable, error) {
	table := &groupTable{
		groups:       copyGroups(groups),
		groupIndex:   make(map[string]int, len(groups)),
		featureIndex: make([]map[string]int, len(groups)),
		defaultIndex: make([]int, len(groups)),
	}
	for groupPos, group := range table.groups {
		if len(group.Features) == 0 {
			return nil, ErrInvalidGroups
		}
		if _, exists := table.groupIndex[group.Name]; exists {
			return nil, ErrInvalidGroups
		}
		table.groupIndex[group.Name] = groupPos
		table.featureIndex[groupPos] = make(map[string]int, len(group.Features))
		for featurePos, feature := range group.Features {
			if _, exists := table.featureIndex[groupPos][feature]; exists {
				return nil, ErrInvalidGroups
			}
			table.featureIndex[groupPos][feature] = featurePos
		}
		defaultPos, ok := table.featureIndex[groupPos][group.Default]
		if !ok {
			return nil, ErrInvalidGroups
		}
		table.defaultIndex[groupPos] = defaultPos
	}
	if len(table.groups) > limits.MaxGroups {
		return nil, ErrGroupLimit
	}
	for _, group := range table.groups {
		if len(group.Features) > limits.MaxFeaturesPerGroup {
			return nil, ErrFeatureLimit
		}
	}
	return table, nil
}

func copyGroups(groups []VariantGroup) []VariantGroup {
	copied := make([]VariantGroup, len(groups))
	for i, group := range groups {
		copied[i] = VariantGroup{
			Name:     group.Name,
			Features: append([]string(nil), group.Features...),
			Default:  group.Default,
		}
	}
	return copied
}

func validateParentGraph(parents map[string]string, maxParents int) error {
	for child := range parents {
		seen := make(map[string]struct{})
		depth := 0
		cur := child
		for {
			if _, ok := seen[cur]; ok {
				return ErrParentCycle
			}
			seen[cur] = struct{}{}
			parent, ok := parents[cur]
			if !ok || parent == "" {
				break
			}
			if parent == cur {
				return ErrParentCycle
			}
			depth++
			if depth > maxParents {
				return ErrParentDepth
			}
			cur = parent
		}
	}
	return nil
}

func validStats(stats VariantStats) bool {
	return stats.Normalized >= 0 &&
		stats.Requested >= 0 &&
		stats.Merged >= 0 &&
		stats.Dropped >= 0 &&
		stats.Ready >= 0 &&
		stats.Fallbacks >= 0
}
