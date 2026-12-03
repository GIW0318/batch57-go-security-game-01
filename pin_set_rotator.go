package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidSet     = errors.New("invalid pin set")
	ErrSetExists      = errors.New("pin set already registered")
	ErrSubjectBound   = errors.New("subject already bound to another pin set")
	ErrSetLimit       = errors.New("pin set limit reached")
	ErrSetNotFound    = errors.New("pin set not found")
	ErrInvalidPin     = errors.New("invalid pin")
	ErrPinExists      = errors.New("pin already registered")
	ErrPinNotFound    = errors.New("pin not found")
	ErrPinLimit       = errors.New("pin limit reached")
	ErrPinState       = errors.New("pin state conflict")
	ErrNoOverlap      = errors.New("pin set not in overlap")
	ErrOverlapActive  = errors.New("overlap still active")
	ErrOverlapExpired = errors.New("overlap period expired")
	ErrNotMatched     = errors.New("pin has no match record")
	ErrPinMismatch    = errors.New("digest does not match any accepted pin")
	ErrInvalidEpoch   = errors.New("invalid epoch")
	ErrConfig         = errors.New("invalid overlap configuration")
	ErrBadSnapshot    = errors.New("malformed rotator snapshot")
)

// Pin kinds.
const (
	PinKindSPKI = "spki"
	PinKindCert = "cert"
)

// Pin states.
const (
	PinCandidate = "candidate"
	PinMatched   = "matched"
	PinActive    = "active"
	PinReadonly  = "readonly"
	PinRetired   = "retired"
)

// Pin set stages.
const (
	SetProposed = "proposed"
	SetOverlap  = "overlap"
	SetSwitched = "switched"
	SetRetired  = "retired"
)

// Verify positions.
const (
	PositionPrimary = "primary"
	PositionBackup  = "backup"
)

// Audit action labels.
const (
	actionRegisterSet   = "register_pin_set"
	actionAddPin        = "add_pin"
	actionRecordMatch   = "record_match"
	actionBeginOverlap  = "begin_overlap"
	actionSwitchPrimary = "switch_primary"
	actionExpireOverlap = "expire_overlap"
	actionRetirePin     = "retire_pin"
)

// Snapshot format markers.
const (
	snapshotFormat  = "gsb-batch57-go-safety-net-13/pin-set-rotator"
	snapshotVersion = 1
)

// RotatorConfig carries the hard limits of the rotator.
type RotatorConfig struct {
	MaxPinSets       int
	MaxPinsPerSet    int
	OverlapEpochs    int64
	MaxOverlapEpochs int64
}

// Pin is one pinned digest and its rotation state.
type Pin struct {
	ID             string
	Digest         string
	Kind           string
	State          string
	MatchedEpoch   int64
	ActivatedEpoch int64
}

// PinSet is one rotation state machine over its pins.
type PinSet struct {
	ID                   string
	Subject              string
	State                string
	PrimaryPinID         string
	OverlapStartEpoch    int64
	OverlapDeadlineEpoch int64
}

// VerifyResult reports one verification decision.
type VerifyResult struct {
	SetID    string
	Matched  bool
	PinID    string
	Position string
	State    string
}

// RotatorAuditEvent is one audit trail entry.
type RotatorAuditEvent struct {
	Seq    int
	Action string
	SetID  string
	Detail string
}

// pinSetState is the live runtime representation of one set.
type pinSetState struct {
	PinSet
	pins map[string]*Pin
}

// snapshotFile is the versioned, JSON-encoded export of the rotator.
type snapshotFile struct {
	Format  string              `json:"format"`
	Version int                 `json:"version"`
	Epoch   int64               `json:"epoch"`
	Seq     int                 `json:"seq"`
	Config  RotatorConfig       `json:"config"`
	Sets    []snapshotSetEntry  `json:"sets"`
	Events  []RotatorAuditEvent `json:"events"`
}

type snapshotSetEntry struct {
	Set  PinSet `json:"set"`
	Pins []Pin  `json:"pins"`
}

// PinSetRotator rotates primary and backup certificate pins per subject.
type PinSetRotator struct {
	cfg     RotatorConfig
	epoch   int64
	seq     int
	mu      sync.Mutex
	sets    map[string]*pinSetState
	subject map[string]string
	events  []RotatorAuditEvent
}

// NewPinSetRotator builds an empty rotator with the given limits.
func NewPinSetRotator(cfg RotatorConfig) *PinSetRotator {
	return &PinSetRotator{
		cfg:     cfg,
		sets:    make(map[string]*pinSetState),
		subject: make(map[string]string),
	}
}

// Config returns the limits the rotator was built with.
func (r *PinSetRotator) Config() RotatorConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetEpoch moves the logical epoch used for overlap and match records.
func (r *PinSetRotator) SetEpoch(epoch int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if epoch < 0 {
		return ErrInvalidEpoch
	}
	r.epoch = epoch
	return nil
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validPinKind(kind string) bool {
	return kind == PinKindSPKI || kind == PinKindCert
}

func validPinState(state string) bool {
	switch state {
	case PinCandidate, PinMatched, PinActive, PinReadonly, PinRetired:
		return true
	default:
		return false
	}
}

func validSetStage(stage string) bool {
	switch stage {
	case SetProposed, SetOverlap, SetSwitched, SetRetired:
		return true
	default:
		return false
	}
}

// appendAuditLocked appends one strictly sequenced audit event. The caller
// must hold r.mu.
func (r *PinSetRotator) appendAuditLocked(action, setID, detail string) {
	r.seq++
	r.events = append(r.events, RotatorAuditEvent{
		Seq:    r.seq,
		Action: action,
		SetID:  setID,
		Detail: detail,
	})
}

func pinIDsSorted(set *pinSetState) []string {
	ids := make([]string, 0, len(set.pins))
	for id := range set.pins {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func verifyHit(set *pinSetState, pin *Pin, position string) VerifyResult {
	return VerifyResult{
		SetID:    set.ID,
		Matched:  true,
		PinID:    pin.ID,
		Position: position,
		State:    set.State,
	}
}

// RegisterPinSet registers one pin set with an active primary pin.
func (r *PinSetRotator) RegisterPinSet(setID, subject, primaryPinID, primaryDigest, primaryKind string) (PinSet, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlank(setID) {
		return PinSet{}, ErrInvalidSet
	}
	if isBlank(subject) {
		return PinSet{}, ErrInvalidSet
	}
	if isBlank(primaryPinID) {
		return PinSet{}, ErrInvalidPin
	}
	if isBlank(primaryDigest) {
		return PinSet{}, ErrInvalidPin
	}
	if !validPinKind(primaryKind) {
		return PinSet{}, ErrInvalidPin
	}
	if _, exists := r.sets[setID]; exists {
		return PinSet{}, ErrSetExists
	}
	if bound, ok := r.subject[subject]; ok && bound != setID {
		return PinSet{}, ErrSubjectBound
	}
	if len(r.sets) >= r.cfg.MaxPinSets {
		return PinSet{}, ErrSetLimit
	}

	primary := Pin{
		ID:             primaryPinID,
		Digest:         primaryDigest,
		Kind:           primaryKind,
		State:          PinActive,
		ActivatedEpoch: r.epoch,
	}
	state := &pinSetState{
		PinSet: PinSet{
			ID:           setID,
			Subject:      subject,
			State:        SetProposed,
			PrimaryPinID: primaryPinID,
		},
		pins: map[string]*Pin{primaryPinID: &primary},
	}
	r.sets[setID] = state
	r.subject[subject] = setID
	r.appendAuditLocked(actionRegisterSet, setID,
		fmt.Sprintf("subject=%s primary_pin=%s kind=%s", subject, primaryPinID, primaryKind))
	return state.PinSet, nil
}

// AddPin adds one candidate backup pin.
func (r *PinSetRotator) AddPin(setID, pinID, digest, kind string) (Pin, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	set, ok := r.sets[setID]
	if !ok {
		return Pin{}, ErrSetNotFound
	}
	if isBlank(pinID) || isBlank(digest) || !validPinKind(kind) {
		return Pin{}, ErrInvalidPin
	}
	if set.State != SetProposed {
		return Pin{}, ErrPinState
	}
	if _, exists := set.pins[pinID]; exists {
		return Pin{}, ErrPinExists
	}
	for _, existing := range set.pins {
		if existing.Digest == digest {
			return Pin{}, ErrPinExists
		}
	}
	if len(set.pins) >= r.cfg.MaxPinsPerSet {
		return Pin{}, ErrPinLimit
	}

	pin := Pin{
		ID:     pinID,
		Digest: digest,
		Kind:   kind,
		State:  PinCandidate,
	}
	set.pins[pinID] = &pin
	r.appendAuditLocked(actionAddPin, setID, fmt.Sprintf("pin=%s kind=%s", pinID, kind))
	return pin, nil
}

// RecordMatch records one successful match for a candidate pin.
func (r *PinSetRotator) RecordMatch(setID, pinID string) (Pin, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	set, ok := r.sets[setID]
	if !ok {
		return Pin{}, ErrSetNotFound
	}
	pin, ok := set.pins[pinID]
	if !ok {
		return Pin{}, ErrPinNotFound
	}
	if pin.State != PinCandidate && pin.State != PinMatched {
		return Pin{}, ErrPinState
	}

	pin.State = PinMatched
	pin.MatchedEpoch = r.epoch
	r.appendAuditLocked(actionRecordMatch, setID,
		fmt.Sprintf("pin=%s matched_epoch=%d", pinID, r.epoch))
	return *pin, nil
}

// BeginOverlap opens the overlap period for one pin set.
func (r *PinSetRotator) BeginOverlap(setID string) (PinSet, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	set, ok := r.sets[setID]
	if !ok {
		return PinSet{}, ErrSetNotFound
	}
	if set.State == SetOverlap {
		return PinSet{}, ErrOverlapActive
	}
	if set.State != SetProposed {
		return PinSet{}, ErrNoOverlap
	}
	if r.cfg.OverlapEpochs < 1 || r.cfg.OverlapEpochs > r.cfg.MaxOverlapEpochs {
		return PinSet{}, ErrConfig
	}

	hasMatchedBackup := false
	for _, pin := range set.pins {
		if pin.State == PinMatched {
			hasMatchedBackup = true
			break
		}
	}
	if !hasMatchedBackup {
		return PinSet{}, ErrNotMatched
	}

	start := r.epoch
	deadline := start + r.cfg.OverlapEpochs
	set.State = SetOverlap
	set.OverlapStartEpoch = start
	set.OverlapDeadlineEpoch = deadline
	r.appendAuditLocked(actionBeginOverlap, setID,
		fmt.Sprintf("start_epoch=%d deadline_epoch=%d", start, deadline))
	return set.PinSet, nil
}

// SwitchPrimary promotes one matched backup pin to primary.
func (r *PinSetRotator) SwitchPrimary(setID, pinID string) (PinSet, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	set, ok := r.sets[setID]
	if !ok {
		return PinSet{}, ErrSetNotFound
	}
	if set.State != SetOverlap {
		return PinSet{}, ErrNoOverlap
	}
	if r.epoch >= set.OverlapDeadlineEpoch {
		return PinSet{}, ErrOverlapExpired
	}
	pin, ok := set.pins[pinID]
	if !ok {
		return PinSet{}, ErrPinNotFound
	}
	if pin.State != PinMatched {
		return PinSet{}, ErrNotMatched
	}

	previousPrimary := set.pins[set.PrimaryPinID]
	oldPrimaryID := set.PrimaryPinID
	if previousPrimary != nil && previousPrimary.ID != pin.ID {
		previousPrimary.State = PinReadonly
	}
	pin.State = PinActive
	pin.ActivatedEpoch = r.epoch
	set.PrimaryPinID = pin.ID
	set.State = SetSwitched

	r.appendAuditLocked(actionSwitchPrimary, setID,
		fmt.Sprintf("new_primary=%s epoch=%d old_primary=%s", pinID, r.epoch, oldPrimaryID))
	return set.PinSet, nil
}

// RetirePin retires one read only pin.
func (r *PinSetRotator) RetirePin(setID, pinID string) (Pin, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	set, ok := r.sets[setID]
	if !ok {
		return Pin{}, ErrSetNotFound
	}
	pin, ok := set.pins[pinID]
	if !ok {
		return Pin{}, ErrPinNotFound
	}
	if pin.State == PinRetired {
		return *pin, nil
	}
	if pin.State != PinReadonly {
		return Pin{}, ErrPinState
	}

	pin.State = PinRetired
	r.appendAuditLocked(actionRetirePin, setID, fmt.Sprintf("pin=%s", pinID))
	return *pin, nil
}

// ExpireOverlap rolls an unswitched overlap back to the original primary.
func (r *PinSetRotator) ExpireOverlap(setID string) (PinSet, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	set, ok := r.sets[setID]
	if !ok {
		return PinSet{}, ErrSetNotFound
	}
	if set.State != SetOverlap {
		return PinSet{}, ErrNoOverlap
	}
	if r.epoch < set.OverlapDeadlineEpoch {
		return PinSet{}, ErrOverlapActive
	}

	set.State = SetProposed
	set.OverlapStartEpoch = 0
	set.OverlapDeadlineEpoch = 0
	for _, pin := range set.pins {
		if pin.State == PinMatched {
			pin.State = PinCandidate
		}
	}
	r.appendAuditLocked(actionExpireOverlap, setID,
		fmt.Sprintf("rolled_back_at_epoch=%d primary=%s", r.epoch, set.PrimaryPinID))
	return set.PinSet, nil
}

// Verify decides whether one digest matches an accepted pin.
func (r *PinSetRotator) Verify(setID, digest, kind string) (VerifyResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	set, ok := r.sets[setID]
	if !ok {
		return VerifyResult{}, ErrSetNotFound
	}
	base := VerifyResult{SetID: set.ID, State: set.State}

	var hit *Pin
	for _, id := range pinIDsSorted(set) {
		candidate := set.pins[id]
		if candidate.Digest == digest && candidate.Kind == kind {
			hit = candidate
			break
		}
	}
	if hit == nil {
		return base, ErrPinMismatch
	}

	isPrimary := hit.ID == set.PrimaryPinID

	switch set.State {
	case SetProposed:
		if isPrimary && hit.State == PinActive {
			return verifyHit(set, hit, PositionPrimary), nil
		}
		return base, ErrPinMismatch

	case SetOverlap:
		if r.epoch < set.OverlapDeadlineEpoch {
			if isPrimary {
				return verifyHit(set, hit, PositionPrimary), nil
			}
			if hit.State == PinMatched {
				return verifyHit(set, hit, PositionBackup), nil
			}
			return base, ErrPinMismatch
		}
		// At and after the deadline the backup window is closed. The primary
		// keeps being accepted exactly as before.
		if isPrimary {
			return verifyHit(set, hit, PositionPrimary), nil
		}
		return base, ErrOverlapExpired

	case SetSwitched:
		if isPrimary && hit.State == PinActive {
			return verifyHit(set, hit, PositionPrimary), nil
		}
		return base, ErrPinMismatch

	default:
		return base, ErrPinMismatch
	}
}

// SetOf returns one pin set.
func (r *PinSetRotator) SetOf(setID string) (PinSet, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	set, ok := r.sets[setID]
	if !ok {
		return PinSet{}, false
	}
	return set.PinSet, true
}

// PinOf returns one pin of a set.
func (r *PinSetRotator) PinOf(setID, pinID string) (Pin, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	set, ok := r.sets[setID]
	if !ok {
		return Pin{}, false
	}
	pin, ok := set.pins[pinID]
	if !ok {
		return Pin{}, false
	}
	return *pin, true
}

// PinsOf lists the pins of one set in ascending id order.
func (r *PinSetRotator) PinsOf(setID string) []Pin {
	r.mu.Lock()
	defer r.mu.Unlock()
	set, ok := r.sets[setID]
	if !ok {
		return nil
	}
	ids := pinIDsSorted(set)
	pins := make([]Pin, 0, len(ids))
	for _, id := range ids {
		pins = append(pins, *set.pins[id])
	}
	return pins
}

// Audit returns the audit trail in sequence order.
func (r *PinSetRotator) Audit() []RotatorAuditEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.events) == 0 {
		return nil
	}
	events := make([]RotatorAuditEvent, len(r.events))
	copy(events, r.events)
	return events
}

// Snapshot exports pin sets, pins, the current epoch and audit events.
func (r *PinSetRotator) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snap := snapshotFile{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Epoch:   r.epoch,
		Seq:     r.seq,
		Config:  r.cfg,
		Events:  append([]RotatorAuditEvent(nil), r.events...),
	}

	setIDs := make([]string, 0, len(r.sets))
	for id := range r.sets {
		setIDs = append(setIDs, id)
	}
	sort.Strings(setIDs)
	for _, setID := range setIDs {
		set := r.sets[setID]
		pins := make([]Pin, 0, len(set.pins))
		for _, pinID := range pinIDsSorted(set) {
			pins = append(pins, *set.pins[pinID])
		}
		snap.Sets = append(snap.Sets, snapshotSetEntry{Set: set.PinSet, Pins: pins})
	}

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically: the payload is fully decoded and
// validated before any live state is replaced.
func (r *PinSetRotator) Restore(data []byte) error {
	snap, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	sets := make(map[string]*pinSetState, len(snap.Sets))
	subjects := make(map[string]string, len(snap.Sets))
	for _, entry := range snap.Sets {
		set := &pinSetState{
			PinSet: entry.Set,
			pins:   make(map[string]*Pin, len(entry.Pins)),
		}
		for i := range entry.Pins {
			pin := entry.Pins[i]
			set.pins[pin.ID] = &pin
		}
		sets[entry.Set.ID] = set
		subjects[entry.Set.Subject] = entry.Set.ID
	}

	r.cfg = snap.Config
	r.epoch = snap.Epoch
	r.seq = snap.Seq
	r.events = append([]RotatorAuditEvent(nil), snap.Events...)
	r.sets = sets
	r.subject = subjects
	return nil
}

// decodeSnapshot parses and validates a snapshot payload without touching the
// rotator.
func decodeSnapshot(data []byte) (snapshotFile, error) {
	var snap snapshotFile
	if err := json.Unmarshal(data, &snap); err != nil {
		return snapshotFile{}, err
	}
	if snap.Format != snapshotFormat || snap.Version != snapshotVersion {
		return snapshotFile{}, errors.New("snapshot header mismatch")
	}
	if snap.Epoch < 0 || snap.Seq < 0 || snap.Seq != len(snap.Events) {
		return snapshotFile{}, errors.New("snapshot clock/audit mismatch")
	}
	for i, event := range snap.Events {
		if event.Seq != i+1 || event.Action == "" || event.SetID == "" {
			return snapshotFile{}, errors.New("snapshot audit sequence mismatch")
		}
	}

	seenSets := make(map[string]struct{}, len(snap.Sets))
	seenSubjects := make(map[string]struct{}, len(snap.Sets))
	for _, entry := range snap.Sets {
		ps := entry.Set
		if ps.ID == "" || ps.Subject == "" || ps.PrimaryPinID == "" {
			return snapshotFile{}, errors.New("snapshot set missing identity")
		}
		if !validSetStage(ps.State) {
			return snapshotFile{}, errors.New("snapshot set stage invalid")
		}
		if _, dup := seenSets[ps.ID]; dup {
			return snapshotFile{}, errors.New("snapshot duplicate set")
		}
		seenSets[ps.ID] = struct{}{}
		if _, dup := seenSubjects[ps.Subject]; dup {
			return snapshotFile{}, errors.New("snapshot duplicate subject")
		}
		seenSubjects[ps.Subject] = struct{}{}

		seenPins := make(map[string]struct{}, len(entry.Pins))
		seenDigests := make(map[string]struct{}, len(entry.Pins))
		activeCount := 0
		var primaryPin *Pin
		for i := range entry.Pins {
			pin := entry.Pins[i]
			if pin.ID == "" || pin.Digest == "" {
				return snapshotFile{}, errors.New("snapshot pin missing identity")
			}
			if !validPinKind(pin.Kind) || !validPinState(pin.State) {
				return snapshotFile{}, errors.New("snapshot pin kind/state invalid")
			}
			if _, dup := seenPins[pin.ID]; dup {
				return snapshotFile{}, errors.New("snapshot duplicate pin")
			}
			seenPins[pin.ID] = struct{}{}
			if _, dup := seenDigests[pin.Digest]; dup {
				return snapshotFile{}, errors.New("snapshot duplicate digest")
			}
			seenDigests[pin.Digest] = struct{}{}
			if pin.State == PinActive {
				activeCount++
			}
			if pin.ID == ps.PrimaryPinID {
				primaryPin = &pin
			}
		}
		if primaryPin == nil || primaryPin.State != PinActive || activeCount != 1 {
			return snapshotFile{}, errors.New("snapshot primary pin invariant broken")
		}
		if ps.State == SetOverlap {
			if ps.OverlapStartEpoch < 0 || ps.OverlapDeadlineEpoch <= ps.OverlapStartEpoch {
				return snapshotFile{}, errors.New("snapshot overlap window invalid")
			}
			if ps.OverlapDeadlineEpoch != ps.OverlapStartEpoch+snap.Config.OverlapEpochs {
				return snapshotFile{}, errors.New("snapshot overlap length mismatch")
			}
		}
	}
	return snap, nil
}
