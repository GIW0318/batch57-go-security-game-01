package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidBinding  = errors.New("invalid binding")
	ErrBindingExists   = errors.New("binding already exists")
	ErrBindingNotFound = errors.New("binding not found")
	ErrBindingLimit    = errors.New("binding limit reached")
	ErrBindingDisabled = errors.New("binding disabled")
	ErrInvalidChord    = errors.New("invalid chord")
	ErrReservedChord   = errors.New("chord reserved")
	ErrScopeNotFound   = errors.New("scope not found")
	ErrInvalidPreset   = errors.New("invalid preset")
	ErrPresetLimit     = errors.New("preset limit reached")
	ErrBadSnapshot     = errors.New("malformed keymap snapshot")
)

// Binding states.
const (
	BindingCandidate  = "candidate"
	BindingEffective  = "effective"
	BindingSuppressed = "suppressed"
	BindingDisabled   = "disabled"
	BindingUnbound    = "unbound"
)

// KeymapConfig carries the hard limits of the resolver.
type KeymapConfig struct {
	MaxBindings      int
	MaxPresetEntries int
}

// Binding is one action bound to a normalized chord inside a device scope.
type Binding struct {
	ID       string
	Action   string
	Scope    string
	Keys     []string
	Priority int
	Ordinal  int
	State    string
}

// Resolution is the effective action of one scope and chord lookup.
type Resolution struct {
	Scope     string
	Chord     string
	Action    string
	BindingID string
	Found     bool
}

// BindingSpec is one entry of a preset to apply.
type BindingSpec struct {
	ID       string
	Action   string
	Scope    string
	Keys     []string
	Priority int
}

// Preset is the outcome of one preset application.
type Preset struct {
	ID      string
	Applied bool
	Size    int
}

// Explanation describes why one binding is or is not effective.
type Explanation struct {
	BindingID    string
	Action       string
	Scope        string
	Chord        string
	State        string
	ConflictWith string
	Reason       string
}

// InputKeymapResolver owns bindings, reserved chords and preset application
// for a fixed set of device scopes.
type InputKeymapResolver struct {
	mu sync.Mutex
}

// NewInputKeymapResolver builds an empty resolver with the given limits.
func NewInputKeymapResolver(cfg KeymapConfig) *InputKeymapResolver {
	return &InputKeymapResolver{}
}

// Config returns the limits the resolver was built with.
func (r *InputKeymapResolver) Config() KeymapConfig {
	return KeymapConfig{}
}

// MapAction registers one binding with a normalized chord and priority.
func (r *InputKeymapResolver) MapAction(bindingID, action, scope string, keys []string, priority int) (Binding, error) {
	return Binding{}, errNotImplemented
}

// SetChord replaces the chord of one existing binding.
func (r *InputKeymapResolver) SetChord(bindingID string, keys []string) (Binding, error) {
	return Binding{}, errNotImplemented
}

// RemoveChord unbinds one existing binding and keeps its record.
func (r *InputKeymapResolver) RemoveChord(bindingID string) (Binding, error) {
	return Binding{}, errNotImplemented
}

// Resolve returns the effective action of one scope and chord lookup.
func (r *InputKeymapResolver) Resolve(scope string, keys []string) (Resolution, error) {
	return Resolution{}, errNotImplemented
}

// NormalizeChord turns a key list into the canonical order-independent chord.
func (r *InputKeymapResolver) NormalizeChord(keys []string) (string, error) {
	return "", errNotImplemented
}

// SetReserved adds one chord that future bindings may not use.
func (r *InputKeymapResolver) SetReserved(keys []string) ([]string, error) {
	return nil, errNotImplemented
}

// Reserved lists the reserved chords in canonical order.
func (r *InputKeymapResolver) Reserved() []string {
	return nil
}

// DisableScope disables every binding of one device scope and reports the count.
func (r *InputKeymapResolver) DisableScope(scope string) (int, error) {
	return 0, errNotImplemented
}

// EnableScope re-enables one disabled device scope and reports the count.
func (r *InputKeymapResolver) EnableScope(scope string) (int, error) {
	return 0, errNotImplemented
}

// ApplyPreset replaces the whole binding table atomically.
func (r *InputKeymapResolver) ApplyPreset(presetID string, specs []BindingSpec) (Preset, error) {
	return Preset{}, errNotImplemented
}

// Binding returns one binding record.
func (r *InputKeymapResolver) Binding(bindingID string) (Binding, bool) {
	return Binding{}, false
}

// Bindings lists the bindings of one scope in ordinal order.
func (r *InputKeymapResolver) Bindings(scope string) []Binding {
	return nil
}

// Explain reports the chord, state and winning binding of one binding.
func (r *InputKeymapResolver) Explain(bindingID string) (Explanation, error) {
	return Explanation{}, errNotImplemented
}

// Snapshot exports bindings, reserved chords and the applied preset.
func (r *InputKeymapResolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (r *InputKeymapResolver) Restore(data []byte) error {
	return errNotImplemented
}
