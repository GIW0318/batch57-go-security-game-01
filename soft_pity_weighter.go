package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg PityConfig
	mu  sync.Mutex
}

// NewSoftPityWeighter builds an empty weighter with the given limits.
func NewSoftPityWeighter(cfg PityConfig) *SoftPityWeighter {
	return &SoftPityWeighter{cfg: cfg}
}

// Config returns the limits the weighter was built with.
func (w *SoftPityWeighter) Config() PityConfig {
	return w.cfg
}

// DeclareGroup declares one exclusive group with a base weight and a step.
func (w *SoftPityWeighter) DeclareGroup(groupID string, baseWeight, step int) (GroupState, error) {
	return GroupState{}, errNotImplemented
}

// GroupOf returns one group record.
func (w *SoftPityWeighter) GroupOf(groupID string) (GroupState, bool) {
	return GroupState{}, false
}

// WeightOf returns the current weight of one group.
func (w *SoftPityWeighter) WeightOf(groupID string) (int, bool) {
	return 0, false
}

// CapGroup sets the weight ceiling of one group.
func (w *SoftPityWeighter) CapGroup(groupID string, cap int) (GroupState, error) {
	return GroupState{}, errNotImplemented
}

// Draw resolves one draw by frame number and percentile roll.
func (w *SoftPityWeighter) Draw(groupID string, frame int64, roll int) (DrawResult, error) {
	return DrawResult{}, errNotImplemented
}

// OnHit reports one hit outside a draw and resets the streak.
func (w *SoftPityWeighter) OnHit(groupID string, frame int64) (GroupState, error) {
	return GroupState{}, errNotImplemented
}

// OnMiss reports one miss outside a draw and raises the streak.
func (w *SoftPityWeighter) OnMiss(groupID string, frame int64) (GroupState, error) {
	return GroupState{}, errNotImplemented
}

// Groups lists every group in stable order.
func (w *SoftPityWeighter) Groups() []GroupState {
	return nil
}

// Snapshot exports group counters and the frame sequence.
func (w *SoftPityWeighter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (w *SoftPityWeighter) Restore(data []byte) error {
	return errNotImplemented
}
