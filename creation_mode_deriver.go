package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// CreationModeDeriver derives effective creation modes.
type CreationModeDeriver struct {
	mu sync.Mutex
}

// NewCreationModeDeriver builds an empty deriver with umask 0.
func NewCreationModeDeriver() *CreationModeDeriver {
	return &CreationModeDeriver{}
}

// RegisterParent adds one parent directory context.
func (d *CreationModeDeriver) RegisterParent(spec ParentSpec) (Parent, error) {
	return Parent{}, errNotImplemented
}

// SetUmask replaces the module umask.
func (d *CreationModeDeriver) SetUmask(mode Mode) error {
	return errNotImplemented
}

// Umask returns the current module umask.
func (d *CreationModeDeriver) Umask() Mode {
	return Mode{}
}

// LookupParent returns one parent context.
func (d *CreationModeDeriver) LookupParent(parentID string) (Parent, bool) {
	return Parent{}, false
}

// Derive computes the effective mode of one creation and records it.
func (d *CreationModeDeriver) Derive(req CreateRequest) (DerivedMode, error) {
	return DerivedMode{}, errNotImplemented
}

// DeriveWithKey is Derive with an idempotency key.
func (d *CreationModeDeriver) DeriveWithKey(key string, req CreateRequest) (DerivedMode, error) {
	return DerivedMode{}, errNotImplemented
}

// LookupRecord returns one audit record by sequence number.
func (d *CreationModeDeriver) LookupRecord(seq uint64) (DeriveRecord, bool) {
	return DeriveRecord{}, false
}

// Records returns all derivation records in sequence order.
func (d *CreationModeDeriver) Records() []DeriveRecord {
	return nil
}

// SpecialBitsOf reports the special bits of one parent context.
func (d *CreationModeDeriver) SpecialBitsOf(parentID string) (SpecialBits, error) {
	return SpecialBits{}, errNotImplemented
}

// RotateDefaults replaces the defaults of one parent and advances its generation.
func (d *CreationModeDeriver) RotateDefaults(parentID string, defaults DefaultSpec) (Parent, error) {
	return Parent{}, errNotImplemented
}

// Snapshot exports parents, umask, records and idempotency keys.
func (d *CreationModeDeriver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (d *CreationModeDeriver) Restore(data []byte) error {
	return errNotImplemented
}
