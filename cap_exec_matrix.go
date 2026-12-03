package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors returned by the capability execution matrix.
var (
	ErrInvalidState       = errors.New("invalid capability state")
	ErrInvalidSet         = errors.New("unknown capability set")
	ErrInvalidFile        = errors.New("invalid file capability record")
	ErrFileExists         = errors.New("file capability record exists")
	ErrFileNotFound       = errors.New("file capability record not found")
	ErrInvalidRequest     = errors.New("invalid execution request")
	ErrDeclaredViolation  = errors.New("capability exceeds declaration")
	ErrDropUnknown        = errors.New("drop of unheld capability")
	ErrWiden              = errors.New("narrow would widen a capability set")
	ErrReWiden            = errors.New("re-widen within single execution")
	ErrAmbientNotEligible = errors.New("ambient raise not eligible")
	ErrAmbientConflict    = errors.New("ambient raise conflicts with file capability")
	ErrOverrun            = errors.New("capability set overrun")
	ErrBadSnapshot        = errors.New("malformed capability snapshot")
)

// Capability set names.
const (
	SetInheritable = "inheritable"
	SetPermitted   = "permitted"
	SetEffective   = "effective"
	SetAmbient     = "ambient"
)

// CapDeclaration is the declared ceiling of the four capability sets.
type CapDeclaration struct {
	Inheritable []string
	Permitted   []string
	Effective   []string
	Ambient     []string
}

// CapSnapshot is one full four set capability state.
type CapSnapshot struct {
	Inheritable []string
	Permitted   []string
	Effective   []string
	Ambient     []string
}

// FileCap is the capability part of one executable file record.
type FileCap struct {
	Name        string
	Permitted   bool
	Inheritable bool
}

// ExecRequest is one execution transition request.
type ExecRequest struct {
	ID              string
	FileID          string
	DropInheritable []string
	DropAmbient     []string
	RaiseAmbient    []string
	KeepEffective   bool
}

// CapDelta is the per set change of one accepted execution.
type CapDelta struct {
	Set     string
	Added   []string
	Removed []string
}

// ExecOutcome is the committed or rolled back result of one execution.
type ExecOutcome struct {
	RequestID string
	Accepted  bool
	Reason    string
	Before    CapSnapshot
	After     CapSnapshot
	Deltas    []CapDelta
}

// ExecStats accumulates module wide counters.
type ExecStats struct {
	Accepted  int
	Rejected  int
	Rollbacks int
}

// CapExecMatrix evaluates the transfer of the four capability sets across an
// execution boundary and commits it as one atomic transition.
type CapExecMatrix struct {
	mu sync.Mutex
}

// NewCapExecMatrix builds a matrix from the declared ceiling and the initial
// capability state.
func NewCapExecMatrix(decl CapDeclaration, initial CapSnapshot) (*CapExecMatrix, error) {
	return nil, errNotImplemented
}

// Declaration returns the current declared ceiling.
func (m *CapExecMatrix) Declaration() CapDeclaration {
	return CapDeclaration{}
}

// Current returns the current four set capability state.
func (m *CapExecMatrix) Current() CapSnapshot {
	return CapSnapshot{}
}

// RegisterFile records the capability part of one executable file.
func (m *CapExecMatrix) RegisterFile(fileID string, caps []FileCap) error {
	return errNotImplemented
}

// FileCaps returns the registered capability record of one file.
func (m *CapExecMatrix) FileCaps(fileID string) ([]FileCap, bool) {
	return nil, false
}

// Execute evaluates one execution transition and commits it atomically, or
// rolls all four sets back on rejection.
func (m *CapExecMatrix) Execute(req ExecRequest) (ExecOutcome, error) {
	return ExecOutcome{}, errNotImplemented
}

// Narrow shrinks one capability set to a subset of its current value.
func (m *CapExecMatrix) Narrow(set string, caps []string) error {
	return errNotImplemented
}

// UpdateDeclaration replaces the declared ceiling for later executions.
func (m *CapExecMatrix) UpdateDeclaration(decl CapDeclaration) error {
	return errNotImplemented
}

// Stats returns a copy of the module counters.
func (m *CapExecMatrix) Stats() ExecStats {
	return ExecStats{}
}

// Snapshot exports declaration, sets, file records and committed requests.
func (m *CapExecMatrix) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the module state atomically from a snapshot.
func (m *CapExecMatrix) Restore(data []byte) error {
	return errNotImplemented
}
