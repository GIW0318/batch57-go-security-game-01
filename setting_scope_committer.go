package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidKey          = errors.New("invalid setting key")
	ErrInvalidScope        = errors.New("invalid setting scope")
	ErrSettingExists       = errors.New("setting already defined")
	ErrSettingNotFound     = errors.New("setting not found")
	ErrDependencyNotFound  = errors.New("dependency setting not found")
	ErrDependencyCycle     = errors.New("dependency cycle")
	ErrDependencyCondition = errors.New("dependency condition not met")
	ErrNoPending           = errors.New("no pending setting in scope")
	ErrBadSnapshot         = errors.New("malformed settings snapshot")
)

// Setting scopes.
const (
	ScopeGlobal  = "global"
	ScopeProfile = "profile"
	ScopeMatch   = "match"
)

// Dependency is one setting key together with a minimum value.
type Dependency struct {
	Key string
	Min int
}

// Setting is one declared setting with its applied and pending values.
type Setting struct {
	Key          string
	Scope        string
	Deps         []Dependency
	AppliedValue int
	PendingValue int
	HasPending   bool
}

// CommitReport is the outcome of one scope commit or rollback.
type CommitReport struct {
	Scope      string
	Applied    []string
	NoOp       bool
	RolledBack bool
	Reason     string
}

// Explanation describes the current values of one setting.
type Explanation struct {
	Key          string
	Scope        string
	AppliedValue int
	PendingValue int
	HasPending   bool
	BlockedBy    string
}

// SettingScopeCommitter owns settings, dependencies and commit waves.
type SettingScopeCommitter struct {
	mu sync.Mutex
}

// NewSettingScopeCommitter builds an empty committer.
func NewSettingScopeCommitter() *SettingScopeCommitter {
	return &SettingScopeCommitter{}
}

// Define declares one setting in one scope with its dependencies.
func (c *SettingScopeCommitter) Define(key, scope string, deps []Dependency) (Setting, error) {
	return Setting{}, errNotImplemented
}

// SetPending writes the pending value of one setting.
func (c *SettingScopeCommitter) SetPending(key string, value int) (Setting, error) {
	return Setting{}, errNotImplemented
}

// ClearPending drops the pending value of one setting.
func (c *SettingScopeCommitter) ClearPending(key string) (Setting, error) {
	return Setting{}, errNotImplemented
}

// Commit applies all pending values of one scope atomically.
func (c *SettingScopeCommitter) Commit(scope string) (CommitReport, error) {
	return CommitReport{}, errNotImplemented
}

// Rollback drops all pending values of one scope.
func (c *SettingScopeCommitter) Rollback(scope string) (CommitReport, error) {
	return CommitReport{}, errNotImplemented
}

// Applied returns the applied value of one setting.
func (c *SettingScopeCommitter) Applied(key string) (int, bool) {
	return 0, false
}

// Pending returns the pending value of one setting.
func (c *SettingScopeCommitter) Pending(key string) (int, bool) {
	return 0, false
}

// SettingState returns one setting record.
func (c *SettingScopeCommitter) SettingState(key string) (Setting, bool) {
	return Setting{}, false
}

// ScopeKeys lists the setting keys of one scope by name.
func (c *SettingScopeCommitter) ScopeKeys(scope string) []string {
	return nil
}

// Explain returns the current values of one setting.
func (c *SettingScopeCommitter) Explain(key string) (Explanation, error) {
	return Explanation{}, errNotImplemented
}

// Snapshot exports settings and their values.
func (c *SettingScopeCommitter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (c *SettingScopeCommitter) Restore(data []byte) error {
	return errNotImplemented
}
