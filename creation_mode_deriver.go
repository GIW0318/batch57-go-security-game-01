package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

var (
	ErrInvalidParent  = errors.New("invalid parent")
	ErrParentExists   = errors.New("parent already exists")
	ErrParentNotFound = errors.New("parent not found")
	ErrParentReadOnly = errors.New("parent is read only")
	ErrInvalidMode    = errors.New("invalid permission mode")
	ErrInvalidKind    = errors.New("invalid object kind")
	ErrInvalidRequest = errors.New("invalid creation request")
	ErrInvalidKey     = errors.New("invalid derivation key")
	ErrKeyConflict    = errors.New("derivation key already used with another request")
	ErrBadSnapshot    = errors.New("malformed snapshot")
)

// Object kinds accepted by the deriver.
const (
	KindFile = "file"
	KindDir  = "dir"
)

// ReasonParentReadOnly is recorded when a creation is rejected.
const ReasonParentReadOnly = "parent_read_only"

// Mode is a classic user, group and other permission triple.
type Mode struct {
	User  uint8
	Group uint8
	Other uint8
}

// SpecialBits carries the directory special bits that matter for creation.
type SpecialBits struct {
	SetGID bool
	Sticky bool
}

// DefaultSpec is the parent default entry set; Has flags mark declared classes.
type DefaultSpec struct {
	User     uint8
	Group    uint8
	Other    uint8
	HasUser  bool
	HasGroup bool
	HasOther bool
}

// ParentSpec registers one parent directory context.
type ParentSpec struct {
	ID       string
	Group    string
	Defaults DefaultSpec
	Special  SpecialBits
	ReadOnly bool
}

// Parent is the public view of one parent directory context.
type Parent struct {
	ID         string
	Group      string
	Defaults   DefaultSpec
	Special    SpecialBits
	ReadOnly   bool
	Generation uint64
}

// CreateRequest asks for the effective mode of one new object.
type CreateRequest struct {
	ParentID  string
	Name      string
	Kind      string
	Owner     string
	Group     string
	Requested Mode
}

// DerivedMode is the effective mode of one accepted creation.
type DerivedMode struct {
	Seq              uint64
	ParentID         string
	ParentGeneration uint64
	Name             string
	Kind             string
	Owner            string
	Group            string
	Mode             Mode
	Special          SpecialBits
	Key              string
}

// DeriveRecord is the audit record of one derivation attempt.
type DeriveRecord struct {
	Seq              uint64
	ParentID         string
	ParentGeneration uint64
	Name             string
	Kind             string
	Owner            string
	Group            string
	Key              string
	Requested        Mode
	Derived          Mode
	Special          SpecialBits
	Denied           bool
	Reason           string
}

// parentState is the internal, mutable view of one parent directory context.
type parentState struct {
	ID         string
	Group      string
	Defaults   DefaultSpec
	Special    SpecialBits
	ReadOnly   bool
	Generation uint64
}

func (p parentState) view() Parent {
	return Parent{
		ID:         p.ID,
		Group:      p.Group,
		Defaults:   p.Defaults,
		Special:    p.Special,
		ReadOnly:   p.ReadOnly,
		Generation: p.Generation,
	}
}

func validMode(m Mode) bool {
	return m.User <= 7 && m.Group <= 7 && m.Other <= 7
}

func validDefaults(spec DefaultSpec) bool {
	if spec.HasUser && spec.User > 7 {
		return false
	}
	if spec.HasGroup && spec.Group > 7 {
		return false
	}
	if spec.HasOther && spec.Other > 7 {
		return false
	}
	return true
}

// defaultClass resolves one class of a parent default entry. An undeclared
// class is zero permission: request bits or an all-permissive fill are never
// used to complete it.
func defaultClass(spec DefaultSpec, class string) uint8 {
	switch class {
	case "user":
		if spec.HasUser {
			return spec.User
		}
	case "group":
		if spec.HasGroup {
			return spec.Group
		}
	case "other":
		if spec.HasOther {
			return spec.Other
		}
	}
	return 0
}

// CreationModeDeriver derives effective creation modes.
type CreationModeDeriver struct {
	mu       sync.Mutex
	umask    Mode
	parents  map[string]parentState
	records  []DeriveRecord
	keyIndex map[string]uint64
}

// NewCreationModeDeriver builds an empty deriver with umask 0.
func NewCreationModeDeriver() *CreationModeDeriver {
	return &CreationModeDeriver{
		parents:  make(map[string]parentState),
		keyIndex: make(map[string]uint64),
	}
}

// RegisterParent adds one parent directory context.
func (d *CreationModeDeriver) RegisterParent(spec ParentSpec) (Parent, error) {
	if strings.TrimSpace(spec.ID) == "" || strings.TrimSpace(spec.Group) == "" {
		return Parent{}, ErrInvalidParent
	}
	if !validDefaults(spec.Defaults) {
		return Parent{}, ErrInvalidMode
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if _, exists := d.parents[spec.ID]; exists {
		return Parent{}, ErrParentExists
	}
	state := parentState{
		ID:         spec.ID,
		Group:      spec.Group,
		Defaults:   spec.Defaults,
		Special:    spec.Special,
		ReadOnly:   spec.ReadOnly,
		Generation: 1,
	}
	d.parents[spec.ID] = state
	return state.view(), nil
}

// SetUmask replaces the module umask.
func (d *CreationModeDeriver) SetUmask(mode Mode) error {
	if !validMode(mode) {
		return ErrInvalidMode
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.umask = mode
	return nil
}

// Umask returns the current module umask.
func (d *CreationModeDeriver) Umask() Mode {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.umask
}

// LookupParent returns one parent context.
func (d *CreationModeDeriver) LookupParent(parentID string) (Parent, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	state, ok := d.parents[parentID]
	if !ok {
		return Parent{}, false
	}
	return state.view(), true
}

// Derive computes the effective mode of one creation and records it.
func (d *CreationModeDeriver) Derive(req CreateRequest) (DerivedMode, error) {
	return d.derive("", req)
}

// DeriveWithKey is Derive with an idempotency key.
func (d *CreationModeDeriver) DeriveWithKey(key string, req CreateRequest) (DerivedMode, error) {
	if strings.TrimSpace(key) == "" {
		return DerivedMode{}, ErrInvalidKey
	}
	return d.derive(key, req)
}

func (d *CreationModeDeriver) derive(key string, req CreateRequest) (DerivedMode, error) {
	if strings.TrimSpace(req.Name) == "" {
		return DerivedMode{}, ErrInvalidRequest
	}
	if req.Kind != KindFile && req.Kind != KindDir {
		return DerivedMode{}, ErrInvalidKind
	}
	if !validMode(req.Requested) {
		return DerivedMode{}, ErrInvalidMode
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if key != "" {
		if existingSeq, seen := d.keyIndex[key]; seen {
			existing := d.records[existingSeq-1]
			if !sameRequest(existing, req) {
				return DerivedMode{}, ErrKeyConflict
			}
			return derivedFromRecord(existing), nil
		}
	}

	state, ok := d.parents[req.ParentID]
	if !ok {
		return DerivedMode{}, ErrParentNotFound
	}

	record := DeriveRecord{
		Seq:              uint64(len(d.records) + 1),
		ParentID:         req.ParentID,
		ParentGeneration: state.Generation,
		Name:             req.Name,
		Kind:             req.Kind,
		Owner:            req.Owner,
		Group:            req.Group,
		Key:              key,
		Requested:        req.Requested,
	}

	if state.ReadOnly {
		record.Denied = true
		record.Reason = ReasonParentReadOnly
		d.records = append(d.records, record)
		return DerivedMode{}, ErrParentReadOnly
	}

	defaults := state.Defaults
	mode := Mode{
		User:  req.Requested.User & defaultClass(defaults, "user") &^ d.umask.User,
		Group: req.Requested.Group & defaultClass(defaults, "group") &^ d.umask.Group,
		Other: req.Requested.Other & defaultClass(defaults, "other") &^ d.umask.Other,
	}
	record.Derived = mode

	// A setgid parent forces its own group onto the child. A new directory
	// keeps the setgid bit; a file never does. Sticky is never inherited.
	if state.Special.SetGID {
		record.Group = state.Group
		if req.Kind == KindDir {
			record.Special.SetGID = true
		}
	}

	d.records = append(d.records, record)
	if key != "" {
		d.keyIndex[key] = record.Seq
	}
	return derivedFromRecord(record), nil
}

func sameRequest(record DeriveRecord, req CreateRequest) bool {
	return record.ParentID == req.ParentID &&
		record.Name == req.Name &&
		record.Kind == req.Kind &&
		record.Owner == req.Owner &&
		record.Group == req.Group &&
		record.Requested == req.Requested
}

func derivedFromRecord(record DeriveRecord) DerivedMode {
	return DerivedMode{
		Seq:              record.Seq,
		ParentID:         record.ParentID,
		ParentGeneration: record.ParentGeneration,
		Name:             record.Name,
		Kind:             record.Kind,
		Owner:            record.Owner,
		Group:            record.Group,
		Mode:             record.Derived,
		Special:          record.Special,
		Key:              record.Key,
	}
}

// LookupRecord returns one audit record by sequence number.
func (d *CreationModeDeriver) LookupRecord(seq uint64) (DeriveRecord, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if seq == 0 || seq > uint64(len(d.records)) {
		return DeriveRecord{}, false
	}
	return d.records[seq-1], true
}

// Records returns all derivation records in sequence order.
func (d *CreationModeDeriver) Records() []DeriveRecord {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]DeriveRecord, len(d.records))
	copy(out, d.records)
	return out
}

// SpecialBitsOf reports the special bits of one parent context.
func (d *CreationModeDeriver) SpecialBitsOf(parentID string) (SpecialBits, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	state, ok := d.parents[parentID]
	if !ok {
		return SpecialBits{}, ErrParentNotFound
	}
	return state.Special, nil
}

// RotateDefaults replaces the defaults of one parent and advances its generation.
func (d *CreationModeDeriver) RotateDefaults(parentID string, defaults DefaultSpec) (Parent, error) {
	if !validDefaults(defaults) {
		return Parent{}, ErrInvalidMode
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	state, ok := d.parents[parentID]
	if !ok {
		return Parent{}, ErrParentNotFound
	}
	state.Defaults = defaults
	state.Generation++
	d.parents[parentID] = state
	return state.view(), nil
}

// snapshotPayload is the serialized form of a deriver state.
type snapshotPayload struct {
	Umask    Mode
	Parents  []parentState
	Records  []DeriveRecord
	KeyIndex map[string]uint64
}

// Snapshot exports parents, umask, records and idempotency keys.
func (d *CreationModeDeriver) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	payload := snapshotPayload{
		Umask:    d.umask,
		Parents:  make([]parentState, 0, len(d.parents)),
		Records:  make([]DeriveRecord, len(d.records)),
		KeyIndex: make(map[string]uint64, len(d.keyIndex)),
	}
	for _, state := range d.parents {
		payload.Parents = append(payload.Parents, state)
	}
	copy(payload.Records, d.records)
	for key, seq := range d.keyIndex {
		payload.KeyIndex[key] = seq
	}
	return json.Marshal(payload)
}

// Restore loads a snapshot atomically. A malformed payload leaves the current
// state untouched.
func (d *CreationModeDeriver) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	parents := make(map[string]parentState, len(payload.Parents))
	for _, state := range payload.Parents {
		parents[state.ID] = state
	}
	records := make([]DeriveRecord, len(payload.Records))
	copy(records, payload.Records)
	keyIndex := make(map[string]uint64, len(payload.KeyIndex))
	for key, seq := range payload.KeyIndex {
		keyIndex[key] = seq
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.umask = payload.Umask
	d.parents = parents
	d.records = records
	d.keyIndex = keyIndex
	return nil
}
