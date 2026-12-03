package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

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

	buses          map[string]BusNode
	voices         map[string]Voice
	placements     map[string]VoicePlacement
	explanations   map[string]PlacementExplanation
	lastReleases   map[string]VoicePlacement
	rootID         string
	frame          int
	frameOverflows int
}

// NewMixOverflowRouter builds an empty router with the given policy.
func NewMixOverflowRouter(cfg RouterConfig) (*MixOverflowRouter, error) {
	if cfg.PriorityThreshold < 0 || cfg.MaxOverflowsPerFrame <= 0 {
		return nil, ErrInvalidConfig
	}
	return &MixOverflowRouter{
		cfg:          cfg,
		buses:        make(map[string]BusNode),
		voices:       make(map[string]Voice),
		placements:   make(map[string]VoicePlacement),
		explanations: make(map[string]PlacementExplanation),
		lastReleases: make(map[string]VoicePlacement),
	}, nil
}

// Config returns the overflow policy of the router.
func (r *MixOverflowRouter) Config() RouterConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// AddBus adds one bus under an existing parent, or the single root bus.
func (r *MixOverflowRouter) AddBus(busID, parentID string, budget int) (BusNode, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(busID) == "" {
		return BusNode{}, ErrInvalidBus
	}
	if budget < 0 {
		return BusNode{}, ErrInvalidBudget
	}
	if _, ok := r.buses[busID]; ok {
		return BusNode{}, ErrBusExists
	}
	if parentID == "" {
		if r.rootID != "" {
			return BusNode{}, ErrRootExists
		}
	} else if _, ok := r.buses[parentID]; !ok {
		return BusNode{}, ErrBusNotFound
	}

	bus := BusNode{ID: busID, ParentID: parentID, Budget: budget}
	r.buses[busID] = bus
	if parentID == "" {
		r.rootID = busID
	}
	return bus, nil
}

// SetBudget replaces the budget of one bus.
func (r *MixOverflowRouter) SetBudget(busID string, budget int) (BusNode, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(busID) == "" {
		return BusNode{}, ErrInvalidBus
	}
	bus, ok := r.buses[busID]
	if !ok {
		return BusNode{}, ErrBusNotFound
	}
	if budget < 0 {
		return BusNode{}, ErrInvalidBudget
	}
	if bus.Used > budget {
		return BusNode{}, ErrBudgetBelowUsed
	}
	bus.Budget = budget
	r.buses[busID] = bus
	return bus, nil
}

// AddVoice adds one voice with its atomic bus and priority.
func (r *MixOverflowRouter) AddVoice(voiceID, busID string, priority int) (Voice, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(voiceID) == "" || priority < 0 {
		return Voice{}, ErrInvalidVoice
	}
	if _, ok := r.buses[busID]; !ok {
		return Voice{}, ErrBusNotFound
	}
	if _, ok := r.voices[voiceID]; ok {
		return Voice{}, ErrVoiceExists
	}

	voice := Voice{ID: voiceID, BusID: busID, Priority: priority, State: VoiceIdle}
	r.voices[voiceID] = voice
	return voice, nil
}

// RequestVoice places one voice on its atomic bus or on the direct parent.
func (r *MixOverflowRouter) RequestVoice(voiceID string) (VoicePlacement, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	voice, ok := r.voices[voiceID]
	if !ok {
		return VoicePlacement{}, ErrVoiceNotFound
	}
	if voice.State == VoicePlaced {
		if placement, ok := r.placements[voiceID]; ok {
			return placement, nil
		}
	}

	atomic, ok := r.buses[voice.BusID]
	if !ok {
		return VoicePlacement{}, ErrBusNotFound
	}
	if atomic.Used < atomic.Budget {
		atomic.Used++
		r.buses[atomic.ID] = atomic

		placement := VoicePlacement{
			VoiceID:      voice.ID,
			BusID:        atomic.ID,
			CarrierBusID: atomic.ID,
			MeteredBusID: atomic.ID,
			Frame:        r.frame,
		}
		voice.CarrierBusID = atomic.ID
		voice.Overflow = false
		voice.State = VoicePlaced
		r.voices[voice.ID] = voice
		r.placements[voice.ID] = placement
		r.explanations[voice.ID] = PlacementExplanation{
			VoiceID:      voice.ID,
			Placed:       true,
			Reason:       ReasonDirect,
			BusID:        atomic.ID,
			CarrierBusID: atomic.ID,
		}
		return placement, nil
	}

	parentID := atomic.ParentID
	if parentID == "" {
		return r.rejectVoice(voice, ReasonNoParent)
	}
	parent, ok := r.buses[parentID]
	if !ok {
		return r.rejectVoice(voice, ReasonNoParent)
	}
	if parent.Used >= parent.Budget {
		return r.rejectVoice(voice, ReasonChildAndParentFull)
	}
	if voice.Priority < r.cfg.PriorityThreshold {
		return r.rejectVoice(voice, ReasonBelowPriority)
	}
	if r.frameOverflows >= r.cfg.MaxOverflowsPerFrame {
		return r.rejectVoice(voice, ReasonFrameOverflowBudget)
	}

	parent.Used++
	parent.OverflowReceived++
	parent.OverflowActive++
	r.buses[parent.ID] = parent
	r.frameOverflows++

	placement := VoicePlacement{
		VoiceID:      voice.ID,
		BusID:        atomic.ID,
		CarrierBusID: parent.ID,
		Overflow:     true,
		MeteredBusID: atomic.ID,
		Frame:        r.frame,
	}
	voice.CarrierBusID = parent.ID
	voice.Overflow = true
	voice.State = VoicePlaced
	r.voices[voice.ID] = voice
	r.placements[voice.ID] = placement
	r.explanations[voice.ID] = PlacementExplanation{
		VoiceID:      voice.ID,
		Placed:       true,
		Reason:       ReasonOverflowParent,
		BusID:        atomic.ID,
		CarrierBusID: parent.ID,
	}
	return placement, nil
}

func (r *MixOverflowRouter) rejectVoice(voice Voice, reason string) (VoicePlacement, error) {
	r.explanations[voice.ID] = PlacementExplanation{
		VoiceID: voice.ID,
		Placed:  false,
		Reason:  reason,
		BusID:   voice.BusID,
	}
	return VoicePlacement{}, ErrBusFull
}

// Release frees the slot held by one placed voice.
func (r *MixOverflowRouter) Release(voiceID string) (VoicePlacement, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	voice, ok := r.voices[voiceID]
	if !ok {
		return VoicePlacement{}, ErrVoiceNotFound
	}
	if voice.State != VoicePlaced {
		if released, ok := r.lastReleases[voiceID]; ok {
			return released, nil
		}
		return VoicePlacement{}, ErrVoiceNotPlaced
	}

	placement, ok := r.placements[voiceID]
	if !ok {
		return VoicePlacement{}, ErrVoiceNotPlaced
	}
	if voice.Overflow {
		carrier, ok := r.buses[placement.CarrierBusID]
		if ok {
			if carrier.Used > 0 {
				carrier.Used--
			}
			if carrier.OverflowActive > 0 {
				carrier.OverflowActive--
			}
			r.buses[carrier.ID] = carrier
		}
	} else {
		atomic, ok := r.buses[voice.BusID]
		if ok && atomic.Used > 0 {
			atomic.Used--
			r.buses[atomic.ID] = atomic
		}
	}

	voice.CarrierBusID = ""
	voice.Overflow = false
	voice.State = VoiceIdle
	r.voices[voice.ID] = voice
	delete(r.placements, voice.ID)
	r.lastReleases[voice.ID] = placement
	r.explanations[voice.ID] = PlacementExplanation{
		VoiceID: voice.ID,
		Placed:  false,
		Reason:  ReasonNotPlaced,
		BusID:   voice.BusID,
	}
	return placement, nil
}

// Meter reports the placement used for metering.
func (r *MixOverflowRouter) Meter(voiceID string) (VoicePlacement, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	voice, ok := r.voices[voiceID]
	if !ok {
		return VoicePlacement{}, ErrVoiceNotFound
	}
	if voice.State != VoicePlaced {
		return VoicePlacement{}, ErrVoiceNotPlaced
	}
	placement, ok := r.placements[voiceID]
	if !ok {
		return VoicePlacement{}, ErrVoiceNotPlaced
	}
	return placement, nil
}

// AdvanceFrame moves to the next frame and resets the overflow budget.
func (r *MixOverflowRouter) AdvanceFrame() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.frame++
	r.frameOverflows = 0
	return r.frame
}

// FrameOverflows returns the overflow count accepted on the current frame.
func (r *MixOverflowRouter) FrameOverflows() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.frameOverflows
}

// BusState returns one bus record.
func (r *MixOverflowRouter) BusState(busID string) (BusNode, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	bus, ok := r.buses[busID]
	return bus, ok
}

// VoiceState returns one voice record.
func (r *MixOverflowRouter) VoiceState(voiceID string) (Voice, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	voice, ok := r.voices[voiceID]
	return voice, ok
}

// Explain reports the last placement decision of one voice.
func (r *MixOverflowRouter) Explain(voiceID string) (PlacementExplanation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	voice, ok := r.voices[voiceID]
	if !ok {
		return PlacementExplanation{}, ErrVoiceNotFound
	}
	if voice.State == VoicePlaced {
		placement, ok := r.placements[voiceID]
		if ok {
			reason := ReasonDirect
			if placement.Overflow {
				reason = ReasonOverflowParent
			}
			return PlacementExplanation{
				VoiceID:      voice.ID,
				Placed:       true,
				Reason:       reason,
				BusID:        voice.BusID,
				CarrierBusID: placement.CarrierBusID,
			}, nil
		}
	}
	if explanation, ok := r.explanations[voiceID]; ok {
		return explanation, nil
	}
	return PlacementExplanation{
		VoiceID: voice.ID,
		Placed:  false,
		Reason:  ReasonNotPlaced,
		BusID:   voice.BusID,
	}, nil
}

const snapshotVersion = 1

type routerSnapshot struct {
	Version        int                    `json:"version"`
	Config         RouterConfig           `json:"config"`
	RootID         string                 `json:"root_id"`
	Frame          int                    `json:"frame"`
	FrameOverflows int                    `json:"frame_overflows"`
	Buses          []BusNode              `json:"buses"`
	Voices         []Voice                `json:"voices"`
	Placements     []VoicePlacement       `json:"placements"`
	Explanations   []PlacementExplanation `json:"explanations"`
	LastReleases   []VoicePlacement       `json:"last_releases"`
}

// Snapshot exports buses, voices and frame counters.
func (r *MixOverflowRouter) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := routerSnapshot{
		Version:        snapshotVersion,
		Config:         r.cfg,
		RootID:         r.rootID,
		Frame:          r.frame,
		FrameOverflows: r.frameOverflows,
	}

	busIDs := sortedBusIDs(r.buses)
	for _, id := range busIDs {
		snapshot.Buses = append(snapshot.Buses, r.buses[id])
	}
	voiceIDs := sortedVoiceIDs(r.voices)
	for _, id := range voiceIDs {
		snapshot.Voices = append(snapshot.Voices, r.voices[id])
	}
	for _, id := range voiceIDs {
		if placement, ok := r.placements[id]; ok {
			snapshot.Placements = append(snapshot.Placements, placement)
		}
		if explanation, ok := r.explanations[id]; ok {
			snapshot.Explanations = append(snapshot.Explanations, explanation)
		}
		if released, ok := r.lastReleases[id]; ok {
			snapshot.LastReleases = append(snapshot.LastReleases, released)
		}
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (r *MixOverflowRouter) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var snapshot routerSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return ErrBadSnapshot
	}

	buses := make(map[string]BusNode, len(snapshot.Buses))
	for _, bus := range snapshot.Buses {
		buses[bus.ID] = bus
	}
	voices := make(map[string]Voice, len(snapshot.Voices))
	for _, voice := range snapshot.Voices {
		voices[voice.ID] = voice
	}
	placements := make(map[string]VoicePlacement, len(snapshot.Placements))
	for _, placement := range snapshot.Placements {
		placements[placement.VoiceID] = placement
	}
	explanations := make(map[string]PlacementExplanation, len(snapshot.Explanations))
	for _, explanation := range snapshot.Explanations {
		explanations[explanation.VoiceID] = explanation
	}
	lastReleases := make(map[string]VoicePlacement, len(snapshot.LastReleases))
	for _, released := range snapshot.LastReleases {
		lastReleases[released.VoiceID] = released
	}

	r.cfg = snapshot.Config
	r.rootID = snapshot.RootID
	r.frame = snapshot.Frame
	r.frameOverflows = snapshot.FrameOverflows
	r.buses = buses
	r.voices = voices
	r.placements = placements
	r.explanations = explanations
	r.lastReleases = lastReleases
	return nil
}

func validateSnapshot(snapshot routerSnapshot) error {
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Config.PriorityThreshold < 0 || snapshot.Config.MaxOverflowsPerFrame <= 0 {
		return ErrBadSnapshot
	}
	if snapshot.Frame < 0 || snapshot.FrameOverflows < 0 || snapshot.FrameOverflows > snapshot.Config.MaxOverflowsPerFrame {
		return ErrBadSnapshot
	}

	buses := make(map[string]BusNode, len(snapshot.Buses))
	for _, bus := range snapshot.Buses {
		if strings.TrimSpace(bus.ID) == "" || bus.Budget < 0 || bus.Used < 0 || bus.Used > bus.Budget {
			return ErrBadSnapshot
		}
		if bus.OverflowReceived < 0 || bus.OverflowActive < 0 || bus.OverflowActive > bus.OverflowReceived || bus.OverflowActive > bus.Used {
			return ErrBadSnapshot
		}
		if _, exists := buses[bus.ID]; exists {
			return ErrBadSnapshot
		}
		buses[bus.ID] = bus
	}

	roots := 0
	rootID := ""
	for _, bus := range buses {
		if bus.ParentID == "" {
			roots++
			rootID = bus.ID
			continue
		}
		if bus.ParentID == bus.ID {
			return ErrBadSnapshot
		}
		if _, ok := buses[bus.ParentID]; !ok {
			return ErrBadSnapshot
		}
	}
	if roots > 1 || (roots == 1 && snapshot.RootID != rootID) || (roots == 0 && (len(buses) > 0 || snapshot.RootID != "")) {
		return ErrBadSnapshot
	}
	for id := range buses {
		if !reachesRoot(id, buses) {
			return ErrBadSnapshot
		}
	}

	voices := make(map[string]Voice, len(snapshot.Voices))
	for _, voice := range snapshot.Voices {
		if strings.TrimSpace(voice.ID) == "" || voice.Priority < 0 {
			return ErrBadSnapshot
		}
		if _, ok := buses[voice.BusID]; !ok {
			return ErrBadSnapshot
		}
		if voice.State != VoiceIdle && voice.State != VoicePlaced {
			return ErrBadSnapshot
		}
		if _, exists := voices[voice.ID]; exists {
			return ErrBadSnapshot
		}
		voices[voice.ID] = voice
	}

	placements := make(map[string]VoicePlacement, len(snapshot.Placements))
	directOnBus := make(map[string]int)
	activeOnBus := make(map[string]int)
	for _, placement := range snapshot.Placements {
		voice, ok := voices[placement.VoiceID]
		if !ok || voice.State != VoicePlaced {
			return ErrBadSnapshot
		}
		if placement.BusID != voice.BusID || placement.MeteredBusID != voice.BusID {
			return ErrBadSnapshot
		}
		if placement.Frame < 0 || placement.Frame > snapshot.Frame {
			return ErrBadSnapshot
		}
		if placement.Overflow != voice.Overflow || placement.CarrierBusID != voice.CarrierBusID {
			return ErrBadSnapshot
		}
		if placement.Overflow {
			atomic, ok := buses[placement.BusID]
			if !ok || atomic.ParentID != placement.CarrierBusID {
				return ErrBadSnapshot
			}
			if _, ok := buses[placement.CarrierBusID]; !ok {
				return ErrBadSnapshot
			}
			activeOnBus[placement.CarrierBusID]++
		} else {
			if placement.CarrierBusID != placement.BusID {
				return ErrBadSnapshot
			}
			directOnBus[placement.BusID]++
		}
		if _, exists := placements[placement.VoiceID]; exists {
			return ErrBadSnapshot
		}
		placements[placement.VoiceID] = placement
	}
	for _, voice := range voices {
		_, placed := placements[voice.ID]
		if voice.State == VoicePlaced {
			if !placed {
				return ErrBadSnapshot
			}
		} else if placed || voice.CarrierBusID != "" || voice.Overflow {
			return ErrBadSnapshot
		}
	}
	for id, bus := range buses {
		if bus.OverflowActive != activeOnBus[id] {
			return ErrBadSnapshot
		}
		if bus.Used != directOnBus[id]+activeOnBus[id] {
			return ErrBadSnapshot
		}
	}

	explanations := make(map[string]PlacementExplanation)
	for _, explanation := range snapshot.Explanations {
		if _, ok := voices[explanation.VoiceID]; !ok {
			return ErrBadSnapshot
		}
		if explanation.Placed {
			placement, ok := placements[explanation.VoiceID]
			if !ok || explanation.CarrierBusID != placement.CarrierBusID {
				return ErrBadSnapshot
			}
			if explanation.Reason != ReasonDirect && explanation.Reason != ReasonOverflowParent {
				return ErrBadSnapshot
			}
		}
		if _, exists := explanations[explanation.VoiceID]; exists {
			return ErrBadSnapshot
		}
		explanations[explanation.VoiceID] = explanation
	}

	for _, released := range snapshot.LastReleases {
		voice, ok := voices[released.VoiceID]
		if !ok || voice.BusID != released.BusID || released.MeteredBusID != released.BusID {
			return ErrBadSnapshot
		}
		if released.CarrierBusID == "" {
			return ErrBadSnapshot
		}
		if _, ok := buses[released.CarrierBusID]; !ok {
			return ErrBadSnapshot
		}
		if released.Overflow {
			atomic := buses[released.BusID]
			if atomic.ParentID != released.CarrierBusID {
				return ErrBadSnapshot
			}
		} else if released.CarrierBusID != released.BusID {
			return ErrBadSnapshot
		}
	}
	return nil
}

func reachesRoot(busID string, buses map[string]BusNode) bool {
	seen := make(map[string]bool, len(buses))
	for busID != "" {
		if seen[busID] {
			return false
		}
		seen[busID] = true
		bus, ok := buses[busID]
		if !ok {
			return false
		}
		busID = bus.ParentID
	}
	return true
}

func sortedBusIDs(buses map[string]BusNode) []string {
	ids := make([]string, 0, len(buses))
	for id := range buses {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func sortedVoiceIDs(voices map[string]Voice) []string {
	ids := make([]string, 0, len(voices))
	for id := range voices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
