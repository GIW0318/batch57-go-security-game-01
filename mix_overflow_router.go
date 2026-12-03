package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidConfig   = errors.New("invalid router config")
	ErrInvalidBus      = errors.New("invalid bus")
	ErrBusExists       = errors.New("bus already exists")
	ErrBusNotFound     = errors.New("bus not found")
	ErrRootExists      = errors.New("root bus already exists")
	ErrInvalidBudget   = errors.New("invalid bus budget")
	ErrBudgetBelowUsed = errors.New("budget below current usage")
	ErrInvalidVoice    = errors.New("invalid voice")
	ErrVoiceExists     = errors.New("voice already exists")
	ErrVoiceNotFound   = errors.New("voice not found")
	ErrVoiceNotPlaced  = errors.New("voice is not placed")
	ErrBusFull         = errors.New("no headroom for voice")
	ErrBadSnapshot     = errors.New("malformed router snapshot")
)

// Voice states.
const (
	VoiceIdle   = "idle"
	VoicePlaced = "placed"
)

// Placement reason codes.
const (
	ReasonDirect              = "direct"
	ReasonOverflowParent      = "overflow_to_parent"
	ReasonChildAndParentFull  = "child_and_parent_full"
	ReasonBelowPriority       = "priority_below_threshold"
	ReasonNoParent            = "no_parent_bus"
	ReasonFrameOverflowBudget = "frame_overflow_budget_exhausted"
	ReasonNotPlaced           = "not_placed"
)

// RouterConfig carries the overflow policy of the router.
type RouterConfig struct {
	PriorityThreshold    int
	MaxOverflowsPerFrame int
}

// BusNode is one mixing bus with its budget and overflow counters.
type BusNode struct {
	ID               string
	ParentID         string
	Budget           int
	Used             int
	OverflowReceived int
	OverflowActive   int
}

// Voice is one sound source bound to its atomic bus.
type Voice struct {
	ID           string
	BusID        string
	Priority     int
	CarrierBusID string
	Overflow     bool
	State        string
}

// VoicePlacement is where one voice is currently carried.
type VoicePlacement struct {
	VoiceID      string
	BusID        string
	CarrierBusID string
	Overflow     bool
	MeteredBusID string
	Frame        int
}

// PlacementExplanation describes the last placement decision.
type PlacementExplanation struct {
	VoiceID      string
	Placed       bool
	Reason       string
	BusID        string
	CarrierBusID string
}

// MixOverflowRouter owns the bus tree and voice placements.
type MixOverflowRouter struct {
	cfg RouterConfig
	mu  sync.Mutex
}

// NewMixOverflowRouter builds an empty router with the given policy.
func NewMixOverflowRouter(cfg RouterConfig) (*MixOverflowRouter, error) {
	return nil, errNotImplemented
}

// Config returns the overflow policy of the router.
func (r *MixOverflowRouter) Config() RouterConfig {
	return RouterConfig{}
}

// AddBus adds one bus under an existing parent, or the single root bus.
func (r *MixOverflowRouter) AddBus(busID, parentID string, budget int) (BusNode, error) {
	return BusNode{}, errNotImplemented
}

// SetBudget replaces the budget of one bus.
func (r *MixOverflowRouter) SetBudget(busID string, budget int) (BusNode, error) {
	return BusNode{}, errNotImplemented
}

// AddVoice adds one voice with its atomic bus and priority.
func (r *MixOverflowRouter) AddVoice(voiceID, busID string, priority int) (Voice, error) {
	return Voice{}, errNotImplemented
}

// RequestVoice places one voice on its atomic bus or on the direct parent.
func (r *MixOverflowRouter) RequestVoice(voiceID string) (VoicePlacement, error) {
	return VoicePlacement{}, errNotImplemented
}

// Release frees the slot held by one placed voice.
func (r *MixOverflowRouter) Release(voiceID string) (VoicePlacement, error) {
	return VoicePlacement{}, errNotImplemented
}

// Meter reports the placement used for metering.
func (r *MixOverflowRouter) Meter(voiceID string) (VoicePlacement, error) {
	return VoicePlacement{}, errNotImplemented
}

// AdvanceFrame moves to the next frame and resets the overflow budget.
func (r *MixOverflowRouter) AdvanceFrame() int {
	return 0
}

// FrameOverflows returns the overflow count accepted on the current frame.
func (r *MixOverflowRouter) FrameOverflows() int {
	return 0
}

// BusState returns one bus record.
func (r *MixOverflowRouter) BusState(busID string) (BusNode, bool) {
	return BusNode{}, false
}

// VoiceState returns one voice record.
func (r *MixOverflowRouter) VoiceState(voiceID string) (Voice, bool) {
	return Voice{}, false
}

// Explain reports the last placement decision of one voice.
func (r *MixOverflowRouter) Explain(voiceID string) (PlacementExplanation, error) {
	return PlacementExplanation{}, errNotImplemented
}

// Snapshot exports buses, voices and frame counters.
func (r *MixOverflowRouter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (r *MixOverflowRouter) Restore(data []byte) error {
	return errNotImplemented
}
