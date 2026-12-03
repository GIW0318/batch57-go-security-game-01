package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidGroup  = errors.New("invalid group id")
	ErrGroupExists   = errors.New("group already declared")
	ErrGroupNotFound = errors.New("group not found")
	ErrGroupLimit    = errors.New("group limit reached")
	ErrInvalidWeight = errors.New("invalid base weight")
	ErrInvalidStep   = errors.New("invalid weight step")
	ErrInvalidRoll   = errors.New("roll outside 0..99")
	ErrCapRange      = errors.New("group cap outside allowed range")
	ErrFrameOrder    = errors.New("frame number went backwards")
	ErrBadSnapshot   = errors.New("malformed weight snapshot")
)

// PityConfig carries the hard limits of the module.
type PityConfig struct {
	MaxGroups int
	MaxMiss   int
	MaxWeight int
}

// GroupState is one exclusive group and its weight bookkeeping.
type GroupState struct {
	GroupID    string
	BaseWeight int
	Step       int
	MissStreak int
	Cap        int
	Weight     int
	Draws      int
	Hits       int
}

// DrawResult is one deterministic draw outcome.
type DrawResult struct {
	GroupID string
	Frame   int64
	Seq     int
	Roll    int
	Weight  int
	Hit     bool
}

// SoftPityWeighter owns exclusive group weights driven by miss streaks.
type SoftPityWeighter struct {
	cfg    PityConfig
	mu     sync.Mutex
	groups map[string]*GroupState
	frame  int64
	seq    int
}

// NewSoftPityWeighter builds an empty weighter with the given limits.
func NewSoftPityWeighter(cfg PityConfig) *SoftPityWeighter {
	return &SoftPityWeighter{cfg: cfg, groups: make(map[string]*GroupState)}
}

// Config returns the limits the weighter was built with.
func (w *SoftPityWeighter) Config() PityConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// weightOf is the single source of truth for a group's weight:
// base weight plus step per consecutive miss, clamped at the group cap.
func weightOf(group *GroupState) int {
	weight := group.BaseWeight + group.MissStreak*group.Step
	if weight > group.Cap {
		weight = group.Cap
	}
	return weight
}

// advanceFrame validates frame ordering and returns the in-frame sequence
// number. It must be called with w.mu held.
func (w *SoftPityWeighter) advanceFrame(frame int64) (int, error) {
	if frame < w.frame {
		return 0, ErrFrameOrder
	}
	if frame != w.frame {
		w.frame = frame
		w.seq = 0
	}
	w.seq++
	return w.seq, nil
}

// DeclareGroup declares one exclusive group with a base weight and a step.
func (w *SoftPityWeighter) DeclareGroup(groupID string, baseWeight, step int) (GroupState, error) {
	if strings.TrimSpace(groupID) == "" {
		return GroupState{}, ErrInvalidGroup
	}
	if baseWeight < 1 || baseWeight > 100 {
		return GroupState{}, ErrInvalidWeight
	}
	if step < 1 || step > 100 {
		return GroupState{}, ErrInvalidStep
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if _, exists := w.groups[groupID]; exists {
		return GroupState{}, ErrGroupExists
	}
	if w.cfg.MaxGroups > 0 && len(w.groups) >= w.cfg.MaxGroups {
		return GroupState{}, ErrGroupLimit
	}

	group := &GroupState{
		GroupID:    groupID,
		BaseWeight: baseWeight,
		Step:       step,
		Cap:        w.cfg.MaxWeight,
		Weight:     baseWeight,
	}
	w.groups[groupID] = group
	return *group, nil
}

// GroupOf returns one group record.
func (w *SoftPityWeighter) GroupOf(groupID string) (GroupState, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	group, ok := w.groups[groupID]
	if !ok {
		return GroupState{}, false
	}
	return *group, true
}

// WeightOf returns the current weight of one group.
func (w *SoftPityWeighter) WeightOf(groupID string) (int, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	group, ok := w.groups[groupID]
	if !ok {
		return 0, false
	}
	return weightOf(group), true
}

// CapGroup sets the weight ceiling of one group.
func (w *SoftPityWeighter) CapGroup(groupID string, cap int) (GroupState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	group, ok := w.groups[groupID]
	if !ok {
		return GroupState{}, ErrGroupNotFound
	}
	if cap < group.BaseWeight || cap > w.cfg.MaxWeight {
		return GroupState{}, ErrCapRange
	}
	group.Cap = cap
	group.Weight = weightOf(group)
	return *group, nil
}

// Draw resolves one draw by frame number and percentile roll.
func (w *SoftPityWeighter) Draw(groupID string, frame int64, roll int) (DrawResult, error) {
	if roll < 0 || roll > 99 {
		return DrawResult{}, ErrInvalidRoll
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	group, ok := w.groups[groupID]
	if !ok {
		return DrawResult{}, ErrGroupNotFound
	}

	seq, err := w.advanceFrame(frame)
	if err != nil {
		return DrawResult{}, err
	}

	weight := weightOf(group)
	result := DrawResult{
		GroupID: groupID,
		Frame:   frame,
		Seq:     seq,
		Roll:    roll,
		Weight:  weight,
		Hit:     roll < weight,
	}

	group.Draws++
	if result.Hit {
		group.MissStreak = 0
		group.Hits++
	} else if group.MissStreak < w.cfg.MaxMiss {
		group.MissStreak++
	}
	group.Weight = weightOf(group)
	return result, nil
}

// OnHit reports one hit outside a draw and resets the streak.
func (w *SoftPityWeighter) OnHit(groupID string, frame int64) (GroupState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	group, ok := w.groups[groupID]
	if !ok {
		return GroupState{}, ErrGroupNotFound
	}
	if _, err := w.advanceFrame(frame); err != nil {
		return GroupState{}, err
	}

	group.MissStreak = 0
	group.Hits++
	group.Weight = weightOf(group)
	return *group, nil
}

// OnMiss reports one miss outside a draw and raises the streak.
func (w *SoftPityWeighter) OnMiss(groupID string, frame int64) (GroupState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	group, ok := w.groups[groupID]
	if !ok {
		return GroupState{}, ErrGroupNotFound
	}
	if _, err := w.advanceFrame(frame); err != nil {
		return GroupState{}, err
	}

	if group.MissStreak < w.cfg.MaxMiss {
		group.MissStreak++
	}
	group.Weight = weightOf(group)
	return *group, nil
}

// Groups lists every group in stable order.
func (w *SoftPityWeighter) Groups() []GroupState {
	w.mu.Lock()
	defer w.mu.Unlock()
	ids := make([]string, 0, len(w.groups))
	for id := range w.groups {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]GroupState, 0, len(ids))
	for _, id := range ids {
		out = append(out, *w.groups[id])
	}
	return out
}

type snapshotPayload struct {
	Frame  int64        `json:"frame"`
	Seq    int          `json:"seq"`
	Groups []GroupState `json:"groups"`
}

// Snapshot exports group counters and the frame sequence.
func (w *SoftPityWeighter) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	ids := make([]string, 0, len(w.groups))
	for id := range w.groups {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	payload := snapshotPayload{
		Frame:  w.frame,
		Seq:    w.seq,
		Groups: make([]GroupState, 0, len(ids)),
	}
	for _, id := range ids {
		payload.Groups = append(payload.Groups, *w.groups[id])
	}
	return json.Marshal(payload)
}

// Restore loads a snapshot atomically.
func (w *SoftPityWeighter) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	groups := make(map[string]*GroupState, len(payload.Groups))
	for i := range payload.Groups {
		group := payload.Groups[i]
		if strings.TrimSpace(group.GroupID) == "" {
			return ErrBadSnapshot
		}
		if group.BaseWeight < 1 || group.BaseWeight > 100 {
			return ErrBadSnapshot
		}
		if group.Step < 1 || group.Step > 100 {
			return ErrBadSnapshot
		}
		if group.MissStreak < 0 || group.MissStreak > w.cfg.MaxMiss {
			return ErrBadSnapshot
		}
		if group.Cap < group.BaseWeight || group.Cap > w.cfg.MaxWeight {
			return ErrBadSnapshot
		}
		if group.Draws < 0 || group.Hits < 0 || payload.Seq < 0 {
			return ErrBadSnapshot
		}
		if _, dup := groups[group.GroupID]; dup {
			return ErrBadSnapshot
		}
		if weightOf(&group) != group.Weight {
			return ErrBadSnapshot
		}
		groups[group.GroupID] = &group
	}
	if w.cfg.MaxGroups > 0 && len(groups) > w.cfg.MaxGroups {
		return ErrBadSnapshot
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.groups = groups
	w.frame = payload.Frame
	w.seq = payload.Seq
	return nil
}
