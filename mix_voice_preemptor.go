package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// MixVoicePreemptor places voices on per bus slots and preempts the lowest
// unprotected resident voice when a strictly higher priority voice arrives.
type MixVoicePreemptor struct {
	limits MixLimits

	mu sync.Mutex
}

// NewMixVoicePreemptor builds an empty preemptor with the given limits.
func NewMixVoicePreemptor(limits MixLimits) (*MixVoicePreemptor, error) {
	return nil, errNotImplemented
}

// Limits returns the limits the preemptor was built with.
func (p *MixVoicePreemptor) Limits() MixLimits {
	return p.limits
}

// Request places one voice on its bus, preempting a victim when allowed.
func (p *MixVoicePreemptor) Request(req VoiceRequest) (VoiceState, error) {
	return VoiceState{}, errNotImplemented
}

// Release returns one resident voice and its slot.
func (p *MixVoicePreemptor) Release(voiceID string) (VoiceState, error) {
	return VoiceState{}, errNotImplemented
}

// SetProtect updates the protection flag of one resident voice.
func (p *MixVoicePreemptor) SetProtect(voiceID string, protect bool) error {
	return errNotImplemented
}

// SetPriority updates the priority of one resident voice.
func (p *MixVoicePreemptor) SetPriority(voiceID string, priority int) error {
	return errNotImplemented
}

// AdvanceTick settles the current frame, advances all tails and opens the
// next frame.
func (p *MixVoicePreemptor) AdvanceTick() TickReport {
	return TickReport{}
}

// Active lists the audible voices of the current frame in slot order.
func (p *MixVoicePreemptor) Active() []VoiceState {
	return nil
}

// BusReport returns the slot usage of one bus.
func (p *MixVoicePreemptor) BusReport(bus string) (BusReport, bool) {
	return BusReport{}, false
}

// Explain returns the state of one voice by identifier.
func (p *MixVoicePreemptor) Explain(voiceID string) (VoiceState, bool) {
	return VoiceState{}, false
}

// Stats returns a copy of the module counters.
func (p *MixVoicePreemptor) Stats() MixStats {
	return MixStats{}
}

// Snapshot exports buses, slots, settling voices, frame counters and stats.
func (p *MixVoicePreemptor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the module state atomically from a snapshot.
func (p *MixVoicePreemptor) Restore(data []byte) error {
	return errNotImplemented
}
