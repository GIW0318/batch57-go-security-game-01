package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors returned by the mix voice preemptor.
var (
	ErrInvalidLimits = errors.New("invalid mix limits")
	ErrInvalidVoice  = errors.New("invalid voice request")
	ErrVoiceExists   = errors.New("voice already resident")
	ErrVoiceNotFound = errors.New("voice not found")
	ErrBusLimit      = errors.New("mix bus limit reached")
	ErrNoSlot        = errors.New("no free voice slot")
	ErrPreemptBudget = errors.New("preemption budget exhausted")
	ErrTailBudget    = errors.New("tail budget exhausted")
	ErrBadSnapshot   = errors.New("malformed voice snapshot")
)

// Voice states.
const (
	VoiceResident = "resident"
	VoiceSettling = "settling"
	VoiceReleased = "released"
)

const snapshotVersion = 1

// MixLimits carries the hard limits of the module.
type MixLimits struct {
	SlotsPerBus      int
	TailsPerBus      int
	MaxBuses         int
	PreemptsPerFrame int
	TailFrames       int
}

// VoiceRequest asks one voice to be placed on a mix bus.
type VoiceRequest struct {
	ID        string
	Bus       string
	Priority  int
	Protected bool
}

// VoiceState is one voice and its slot bookkeeping.
type VoiceState struct {
	ID        string
	Bus       string
	Slot      int
	Priority  int
	Protected bool
	State     string
	TailLeft  int
	Frame     int
}

// TickReport summarises one settled frame.
type TickReport struct {
	Frame         int
	Audible       int
	Settling      int
	Preempts      int
	TailsFinished int
}

// BusReport summarises one bus.
type BusReport struct {
	Bus      string
	Slots    int
	Audible  int
	Settling int
}

// MixStats accumulates module wide counters.
type MixStats struct {
	Accepted      int
	Rejected      int
	Preemptions   int
	TailsFinished int
}

type voiceRecord struct {
	state     VoiceState
	acceptSeq uint64
}

type busState struct {
	name  string
	slots map[int]*voiceRecord
}

// MixVoicePreemptor places voices on per bus slots and preempts the lowest
// unprotected resident voice when a strictly higher priority voice arrives.
type MixVoicePreemptor struct {
	limits MixLimits

	mu                sync.Mutex
	buses             map[string]*busState
	residents         map[string]*voiceRecord
	settling          []*voiceRecord
	released          map[string]*voiceRecord
	frame             int
	preemptsThisFrame int
	stats             MixStats
	nextAcceptSeq     uint64
}

type snapshotSlot struct {
	Slot  int           `json:"slot"`
	Voice snapshotVoice `json:"voice"`
}

type snapshotBus struct {
	Name  string         `json:"name"`
	Slots []snapshotSlot `json:"slots"`
}

type snapshotVoice struct {
	State     VoiceState `json:"state"`
	AcceptSeq uint64     `json:"accept_seq"`
}

type snapshotData struct {
	Version           int             `json:"version"`
	Limits            MixLimits       `json:"limits"`
	Frame             int             `json:"frame"`
	PreemptsThisFrame int             `json:"preempts_this_frame"`
	Stats             MixStats        `json:"stats"`
	NextAcceptSeq     uint64          `json:"next_accept_seq"`
	Buses             []snapshotBus   `json:"buses"`
	Settling          []snapshotVoice `json:"settling"`
	Released          []snapshotVoice `json:"released"`
}

// NewMixVoicePreemptor builds an empty preemptor with the given limits.
func NewMixVoicePreemptor(limits MixLimits) (*MixVoicePreemptor, error) {
	if !validLimits(limits) {
		return nil, ErrInvalidLimits
	}
	return &MixVoicePreemptor{
		limits:        limits,
		buses:         make(map[string]*busState),
		residents:     make(map[string]*voiceRecord),
		released:      make(map[string]*voiceRecord),
		nextAcceptSeq: 1,
	}, nil
}

func validLimits(limits MixLimits) bool {
	return limits.SlotsPerBus > 0 &&
		limits.TailsPerBus > 0 &&
		limits.MaxBuses > 0 &&
		limits.PreemptsPerFrame >= 0 &&
		limits.TailFrames > 0
}

// Limits returns the limits the preemptor was built with.
func (p *MixVoicePreemptor) Limits() MixLimits {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.limits
}

// Request places one voice on its bus, preempting a victim when allowed.
func (p *MixVoicePreemptor) Request(req VoiceRequest) (VoiceState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if strings.TrimSpace(req.ID) == "" ||
		strings.TrimSpace(req.Bus) == "" ||
		req.Priority < 0 {
		p.stats.Rejected++
		return VoiceState{}, ErrInvalidVoice
	}
	if _, ok := p.residents[req.ID]; ok {
		p.stats.Rejected++
		return VoiceState{}, ErrVoiceExists
	}

	bus, busExists := p.buses[req.Bus]
	if !busExists && len(p.buses) >= p.limits.MaxBuses {
		p.stats.Rejected++
		return VoiceState{}, ErrBusLimit
	}

	if busExists {
		if slot, ok := freeSlot(bus, p.limits.SlotsPerBus); ok {
			return p.acceptResident(req, bus, slot), nil
		}

		victim := lowestUnprotected(bus)
		if victim == nil || req.Priority <= victim.state.Priority {
			p.stats.Rejected++
			return VoiceState{}, ErrNoSlot
		}
		if p.preemptsThisFrame >= p.limits.PreemptsPerFrame {
			p.stats.Rejected++
			return VoiceState{}, ErrPreemptBudget
		}
		if p.settlingCount(req.Bus) >= p.limits.TailsPerBus {
			p.stats.Rejected++
			return VoiceState{}, ErrTailBudget
		}

		victimSlot := victim.state.Slot
		delete(bus.slots, victimSlot)
		delete(p.residents, victim.state.ID)
		victim.state.State = VoiceSettling
		victim.state.TailLeft = p.limits.TailFrames
		p.settling = append(p.settling, victim)
		p.stats.Preemptions++
		p.preemptsThisFrame++
		return p.acceptResident(req, bus, victimSlot), nil
	}

	bus = &busState{name: req.Bus, slots: make(map[int]*voiceRecord)}
	p.buses[req.Bus] = bus
	return p.acceptResident(req, bus, 0), nil
}

func freeSlot(bus *busState, slots int) (int, bool) {
	for slot := 0; slot < slots; slot++ {
		if _, occupied := bus.slots[slot]; !occupied {
			return slot, true
		}
	}
	return 0, false
}

func lowestUnprotected(bus *busState) *voiceRecord {
	var victim *voiceRecord
	for _, candidate := range bus.slots {
		if candidate.state.Protected {
			continue
		}
		if victim == nil ||
			candidate.state.Priority < victim.state.Priority ||
			(candidate.state.Priority == victim.state.Priority && candidate.acceptSeq < victim.acceptSeq) {
			victim = candidate
		}
	}
	return victim
}

func (p *MixVoicePreemptor) acceptResident(req VoiceRequest, bus *busState, slot int) VoiceState {
	record := &voiceRecord{
		state: VoiceState{
			ID:        req.ID,
			Bus:       req.Bus,
			Slot:      slot,
			Priority:  req.Priority,
			Protected: req.Protected,
			State:     VoiceResident,
			TailLeft:  0,
			Frame:     p.frame,
		},
		acceptSeq: p.nextAcceptSeq,
	}
	p.nextAcceptSeq++
	bus.slots[slot] = record
	p.residents[req.ID] = record
	delete(p.released, req.ID)
	p.stats.Accepted++
	return record.state
}

func (p *MixVoicePreemptor) settlingCount(bus string) int {
	count := 0
	for _, voice := range p.settling {
		if voice.state.Bus == bus {
			count++
		}
	}
	return count
}

// Release returns one resident voice and its slot.
func (p *MixVoicePreemptor) Release(voiceID string) (VoiceState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if voice, ok := p.residents[voiceID]; ok {
		delete(p.residents, voiceID)
		if bus := p.buses[voice.state.Bus]; bus != nil {
			delete(bus.slots, voice.state.Slot)
		}
		voice.state.State = VoiceReleased
		voice.state.TailLeft = 0
		p.released[voiceID] = voice
		return voice.state, nil
	}

	released, ok := p.released[voiceID]
	if !ok || p.hasNewerSettling(voiceID, released.acceptSeq) {
		return VoiceState{}, ErrVoiceNotFound
	}
	return released.state, nil
}

func (p *MixVoicePreemptor) hasNewerSettling(voiceID string, acceptSeq uint64) bool {
	for _, voice := range p.settling {
		if voice.state.ID == voiceID && voice.acceptSeq > acceptSeq {
			return true
		}
	}
	return false
}

// SetProtect updates the protection flag of one resident voice.
func (p *MixVoicePreemptor) SetProtect(voiceID string, protect bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	voice, ok := p.residents[voiceID]
	if !ok {
		return ErrVoiceNotFound
	}
	voice.state.Protected = protect
	return nil
}

// SetPriority updates the priority of one resident voice.
func (p *MixVoicePreemptor) SetPriority(voiceID string, priority int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	voice, ok := p.residents[voiceID]
	if !ok {
		return ErrVoiceNotFound
	}
	if priority < 0 {
		return ErrInvalidVoice
	}
	voice.state.Priority = priority
	return nil
}

// AdvanceTick settles the current frame, advances all tails and opens the
// next frame.
func (p *MixVoicePreemptor) AdvanceTick() TickReport {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.frame++
	preempts := p.preemptsThisFrame
	p.preemptsThisFrame = 0

	finished := 0
	kept := p.settling[:0]
	for _, voice := range p.settling {
		voice.state.TailLeft--
		if voice.state.TailLeft > 0 {
			kept = append(kept, voice)
			continue
		}
		voice.state.TailLeft = 0
		voice.state.State = VoiceReleased
		finished++
		if _, residentExists := p.residents[voice.state.ID]; !residentExists {
			existing := p.released[voice.state.ID]
			if existing == nil || existing.acceptSeq < voice.acceptSeq {
				p.released[voice.state.ID] = voice
			}
		}
	}
	p.settling = kept
	p.stats.TailsFinished += finished

	return TickReport{
		Frame:         p.frame,
		Audible:       len(p.residents),
		Settling:      len(p.settling),
		Preempts:      preempts,
		TailsFinished: finished,
	}
}

// Active lists the audible voices of the current frame in slot order.
func (p *MixVoicePreemptor) Active() []VoiceState {
	p.mu.Lock()
	defer p.mu.Unlock()

	type activeVoice struct {
		state VoiceState
		seq   uint64
	}
	voices := make([]activeVoice, 0, len(p.residents))
	for _, voice := range p.residents {
		voices = append(voices, activeVoice{state: voice.state, seq: voice.acceptSeq})
	}
	sort.Slice(voices, func(i, j int) bool {
		if voices[i].state.Slot != voices[j].state.Slot {
			return voices[i].state.Slot < voices[j].state.Slot
		}
		if voices[i].state.Bus != voices[j].state.Bus {
			return voices[i].state.Bus < voices[j].state.Bus
		}
		return voices[i].seq < voices[j].seq
	})

	result := make([]VoiceState, len(voices))
	for i := range voices {
		result[i] = voices[i].state
	}
	return result
}

// BusReport returns the slot usage of one bus.
func (p *MixVoicePreemptor) BusReport(bus string) (BusReport, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	state, ok := p.buses[bus]
	if !ok {
		return BusReport{}, false
	}
	return BusReport{
		Bus:      bus,
		Slots:    p.limits.SlotsPerBus,
		Audible:  len(state.slots),
		Settling: p.settlingCount(bus),
	}, true
}

// Explain returns the state of one voice by identifier.
func (p *MixVoicePreemptor) Explain(voiceID string) (VoiceState, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if voice, ok := p.residents[voiceID]; ok {
		return voice.state, true
	}

	var newest *voiceRecord
	for _, voice := range p.settling {
		if voice.state.ID == voiceID &&
			(newest == nil || voice.acceptSeq > newest.acceptSeq) {
			newest = voice
		}
	}
	if released, ok := p.released[voiceID]; ok &&
		(newest == nil || released.acceptSeq > newest.acceptSeq) {
		newest = released
	}
	if newest == nil {
		return VoiceState{}, false
	}
	return newest.state, true
}

// Stats returns a copy of the module counters.
func (p *MixVoicePreemptor) Stats() MixStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}

// Snapshot exports buses, slots, settling voices, frame counters and stats.
func (p *MixVoicePreemptor) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	data := snapshotData{
		Version:           snapshotVersion,
		Limits:            p.limits,
		Frame:             p.frame,
		PreemptsThisFrame: p.preemptsThisFrame,
		Stats:             p.stats,
		NextAcceptSeq:     p.nextAcceptSeq,
		Buses:             make([]snapshotBus, 0, len(p.buses)),
		Settling:          make([]snapshotVoice, 0, len(p.settling)),
		Released:          make([]snapshotVoice, 0, len(p.released)),
	}

	busNames := make([]string, 0, len(p.buses))
	for name := range p.buses {
		busNames = append(busNames, name)
	}
	sort.Strings(busNames)
	for _, name := range busNames {
		bus := p.buses[name]
		slots := make([]snapshotSlot, 0, len(bus.slots))
		for slot, voice := range bus.slots {
			slots = append(slots, snapshotSlot{
				Slot: slot,
				Voice: snapshotVoice{
					State:     voice.state,
					AcceptSeq: voice.acceptSeq,
				},
			})
		}
		sort.Slice(slots, func(i, j int) bool { return slots[i].Slot < slots[j].Slot })
		data.Buses = append(data.Buses, snapshotBus{Name: name, Slots: slots})
	}

	for _, voice := range p.settling {
		data.Settling = append(data.Settling, snapshotVoice{
			State:     voice.state,
			AcceptSeq: voice.acceptSeq,
		})
	}
	releasedIDs := make([]string, 0, len(p.released))
	for id := range p.released {
		releasedIDs = append(releasedIDs, id)
	}
	sort.Strings(releasedIDs)
	for _, id := range releasedIDs {
		voice := p.released[id]
		data.Released = append(data.Released, snapshotVoice{
			State:     voice.state,
			AcceptSeq: voice.acceptSeq,
		})
	}

	return json.Marshal(data)
}

// Restore replaces the module state atomically from a snapshot.
func (p *MixVoicePreemptor) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion || !validLimits(snapshot.Limits) {
		return ErrBadSnapshot
	}
	if snapshot.Frame < 0 ||
		snapshot.PreemptsThisFrame < 0 ||
		snapshot.PreemptsThisFrame > snapshot.Limits.PreemptsPerFrame ||
		snapshot.NextAcceptSeq == 0 {
		return ErrBadSnapshot
	}
	if !validStats(snapshot.Stats) {
		return ErrBadSnapshot
	}

	p.mu.Lock()
	limits := p.limits
	p.mu.Unlock()
	if snapshot.Limits != limits {
		return ErrBadSnapshot
	}

	restored, err := buildSnapshotState(snapshot, limits)
	if err != nil {
		return ErrBadSnapshot
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.buses = restored.buses
	p.residents = restored.residents
	p.settling = restored.settling
	p.released = restored.released
	p.frame = restored.frame
	p.preemptsThisFrame = restored.preemptsThisFrame
	p.stats = restored.stats
	p.nextAcceptSeq = restored.nextAcceptSeq
	return nil
}

func validStats(stats MixStats) bool {
	return stats.Accepted >= 0 &&
		stats.Rejected >= 0 &&
		stats.Preemptions >= 0 &&
		stats.TailsFinished >= 0
}

func buildSnapshotState(snapshot snapshotData, limits MixLimits) (*MixVoicePreemptor, error) {
	restored := &MixVoicePreemptor{
		limits:            limits,
		buses:             make(map[string]*busState, len(snapshot.Buses)),
		residents:         make(map[string]*voiceRecord),
		released:          make(map[string]*voiceRecord, len(snapshot.Released)),
		settling:          make([]*voiceRecord, 0, len(snapshot.Settling)),
		frame:             snapshot.Frame,
		preemptsThisFrame: snapshot.PreemptsThisFrame,
		stats:             snapshot.Stats,
		nextAcceptSeq:     snapshot.NextAcceptSeq,
	}

	seenBuses := make(map[string]struct{}, len(snapshot.Buses))
	seenAccepted := make(map[uint64]struct{})
	var maxAcceptSeq uint64
	recordSeq := func(seq uint64) error {
		if seq == 0 {
			return ErrBadSnapshot
		}
		if _, ok := seenAccepted[seq]; ok {
			return ErrBadSnapshot
		}
		seenAccepted[seq] = struct{}{}
		if seq > maxAcceptSeq {
			maxAcceptSeq = seq
		}
		return nil
	}

	for _, busSnapshot := range snapshot.Buses {
		if strings.TrimSpace(busSnapshot.Name) == "" {
			return nil, ErrBadSnapshot
		}
		if _, ok := seenBuses[busSnapshot.Name]; ok {
			return nil, ErrBadSnapshot
		}
		seenBuses[busSnapshot.Name] = struct{}{}
		if len(busSnapshot.Slots) > limits.SlotsPerBus {
			return nil, ErrBadSnapshot
		}

		bus := &busState{name: busSnapshot.Name, slots: make(map[int]*voiceRecord)}
		seenSlots := make(map[int]struct{}, len(busSnapshot.Slots))
		for _, slotSnapshot := range busSnapshot.Slots {
			state := slotSnapshot.Voice.State
			if slotSnapshot.Slot < 0 || slotSnapshot.Slot >= limits.SlotsPerBus {
				return nil, ErrBadSnapshot
			}
			if _, ok := seenSlots[slotSnapshot.Slot]; ok {
				return nil, ErrBadSnapshot
			}
			seenSlots[slotSnapshot.Slot] = struct{}{}
			if err := validateVoiceState(state, VoiceResident, busSnapshot.Name, limits, snapshot.Frame); err != nil {
				return nil, err
			}
			if state.Slot != slotSnapshot.Slot {
				return nil, ErrBadSnapshot
			}
			if err := recordSeq(slotSnapshot.Voice.AcceptSeq); err != nil {
				return nil, err
			}
			if _, ok := restored.residents[state.ID]; ok {
				return nil, ErrBadSnapshot
			}
			record := &voiceRecord{state: state, acceptSeq: slotSnapshot.Voice.AcceptSeq}
			bus.slots[slotSnapshot.Slot] = record
			restored.residents[state.ID] = record
		}
		restored.buses[busSnapshot.Name] = bus
	}
	if len(restored.buses) > limits.MaxBuses {
		return nil, ErrBadSnapshot
	}

	for _, settlingSnapshot := range snapshot.Settling {
		state := settlingSnapshot.State
		if state.Bus == "" {
			return nil, ErrBadSnapshot
		}
		if _, ok := restored.buses[state.Bus]; !ok {
			return nil, ErrBadSnapshot
		}
		if err := validateVoiceState(state, VoiceSettling, state.Bus, limits, snapshot.Frame); err != nil {
			return nil, err
		}
		if state.TailLeft <= 0 || state.TailLeft > limits.TailFrames {
			return nil, ErrBadSnapshot
		}
		if err := recordSeq(settlingSnapshot.AcceptSeq); err != nil {
			return nil, err
		}
		restored.settling = append(restored.settling, &voiceRecord{
			state:     state,
			acceptSeq: settlingSnapshot.AcceptSeq,
		})
	}

	settlingCounts := make(map[string]int)
	for _, voice := range restored.settling {
		settlingCounts[voice.state.Bus]++
		if settlingCounts[voice.state.Bus] > limits.TailsPerBus {
			return nil, ErrBadSnapshot
		}
	}

	for _, releasedSnapshot := range snapshot.Released {
		state := releasedSnapshot.State
		if strings.TrimSpace(state.ID) == "" || strings.TrimSpace(state.Bus) == "" {
			return nil, ErrBadSnapshot
		}
		if _, ok := restored.buses[state.Bus]; !ok {
			return nil, ErrBadSnapshot
		}
		if err := validateVoiceState(state, VoiceReleased, state.Bus, limits, snapshot.Frame); err != nil {
			return nil, err
		}
		if _, ok := restored.released[state.ID]; ok {
			return nil, ErrBadSnapshot
		}
		if err := recordSeq(releasedSnapshot.AcceptSeq); err != nil {
			return nil, err
		}
		restored.released[state.ID] = &voiceRecord{
			state:     state,
			acceptSeq: releasedSnapshot.AcceptSeq,
		}
	}

	if snapshot.NextAcceptSeq <= maxAcceptSeq {
		return nil, ErrBadSnapshot
	}
	return restored, nil
}

func validateVoiceState(state VoiceState, wanted, bus string, limits MixLimits, maxFrame int) error {
	if strings.TrimSpace(state.ID) == "" || state.Bus != bus || state.State != wanted {
		return ErrBadSnapshot
	}
	if state.Priority < 0 || state.Frame < 0 || state.Frame > maxFrame {
		return ErrBadSnapshot
	}
	if state.Slot < 0 || state.Slot >= limits.SlotsPerBus {
		return ErrBadSnapshot
	}
	if wanted != VoiceSettling && state.TailLeft != 0 {
		return ErrBadSnapshot
	}
	return nil
}
