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

const keymapSnapshotVersion = 1

var modifierRank = map[string]int{
	"ctrl":  0,
	"alt":   1,
	"shift": 2,
	"meta":  3,
}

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

type keymapSnapshot struct {
	Version     int       `json:"version"`
	NextOrdinal int       `json:"next_ordinal"`
	PresetID    string    `json:"preset_id"`
	Reserved    []string  `json:"reserved"`
	Bindings    []Binding `json:"bindings"`
}

// InputKeymapResolver owns bindings, reserved chords and preset application
// for a fixed set of device scopes.
type InputKeymapResolver struct {
	mu sync.Mutex

	cfg               KeymapConfig
	bindings          map[string]*Binding
	registrationOrder []string
	nextOrdinal       int
	reserved          map[string]struct{}
	presetID          string
}

// NewInputKeymapResolver builds an empty resolver with the given limits.
func NewInputKeymapResolver(cfg KeymapConfig) *InputKeymapResolver {
	return &InputKeymapResolver{
		cfg:         cfg,
		bindings:    make(map[string]*Binding),
		reserved:    make(map[string]struct{}),
		nextOrdinal: 1,
	}
}

// Config returns the limits the resolver was built with.
func (r *InputKeymapResolver) Config() KeymapConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// NormalizeChord turns a key list into the canonical order-independent chord.
func (r *InputKeymapResolver) NormalizeChord(keys []string) (string, error) {
	chord, _, err := normalizeChordKeys(keys)
	return chord, err
}

// MapAction registers one binding with a normalized chord and priority.
func (r *InputKeymapResolver) MapAction(bindingID, action, scope string, keys []string, priority int) (Binding, error) {
	if err := validateBindingInput(bindingID, action, scope, priority); err != nil {
		return Binding{}, err
	}

	chord, canonicalKeys, err := normalizeChordKeys(keys)
	if err != nil {
		return Binding{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.bindings[bindingID]; exists {
		return Binding{}, ErrBindingExists
	}
	if r.cfg.MaxBindings > 0 && len(r.bindings) >= r.cfg.MaxBindings {
		return Binding{}, ErrBindingLimit
	}
	if _, reserved := r.reserved[chord]; reserved {
		return Binding{}, ErrReservedChord
	}

	binding := &Binding{
		ID:       bindingID,
		Action:   action,
		Scope:    scope,
		Keys:     canonicalKeys,
		Priority: priority,
		Ordinal:  r.nextOrdinal,
		State:    BindingCandidate,
	}
	r.nextOrdinal++
	r.bindings[bindingID] = binding
	r.registrationOrder = append(r.registrationOrder, bindingID)

	r.reconcileScopeLocked(scope)
	return cloneBinding(binding), nil
}

// SetChord replaces the chord of one existing binding.
func (r *InputKeymapResolver) SetChord(bindingID string, keys []string) (Binding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	binding, exists := r.bindings[bindingID]
	if !exists {
		return Binding{}, ErrBindingNotFound
	}
	if binding.State == BindingDisabled {
		return Binding{}, ErrBindingDisabled
	}

	chord, canonicalKeys, err := normalizeChordKeys(keys)
	if err != nil {
		return Binding{}, err
	}
	if chord == chordOf(binding) {
		return cloneBinding(binding), nil
	}
	if _, reserved := r.reserved[chord]; reserved {
		return Binding{}, ErrReservedChord
	}

	binding.Keys = canonicalKeys
	binding.State = BindingCandidate
	r.reconcileScopeLocked(binding.Scope)
	return cloneBinding(binding), nil
}

// RemoveChord unbinds one existing binding and keeps its record.
func (r *InputKeymapResolver) RemoveChord(bindingID string) (Binding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	binding, exists := r.bindings[bindingID]
	if !exists {
		return Binding{}, ErrBindingNotFound
	}
	if binding.State == BindingUnbound {
		return cloneBinding(binding), nil
	}

	binding.State = BindingUnbound
	binding.Keys = []string{}
	r.reconcileScopeLocked(binding.Scope)
	return cloneBinding(binding), nil
}

// Resolve returns the effective action of one scope and chord lookup.
func (r *InputKeymapResolver) Resolve(scope string, keys []string) (Resolution, error) {
	chord, _, err := normalizeChordKeys(keys)
	if err != nil {
		return Resolution{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, bindingID := range r.registrationOrder {
		binding := r.bindings[bindingID]
		if binding.Scope == scope && binding.State == BindingEffective && chordOf(binding) == chord {
			return Resolution{
				Scope:     scope,
				Chord:     chord,
				Action:    binding.Action,
				BindingID: binding.ID,
				Found:     true,
			}, nil
		}
	}

	return Resolution{Scope: scope, Chord: chord, Found: false}, nil
}

// SetReserved adds one chord that future bindings may not use.
func (r *InputKeymapResolver) SetReserved(keys []string) ([]string, error) {
	chord, _, err := normalizeChordKeys(keys)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.reserved[chord] = struct{}{}
	return sortedChords(r.reserved), nil
}

// Reserved lists the reserved chords in canonical order.
func (r *InputKeymapResolver) Reserved() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return sortedChords(r.reserved)
}

// DisableScope disables every binding of one device scope and reports the count.
func (r *InputKeymapResolver) DisableScope(scope string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.scopeKnownLocked(scope) {
		return 0, ErrScopeNotFound
	}

	count := 0
	for _, bindingID := range r.registrationOrder {
		binding := r.bindings[bindingID]
		if binding.Scope != scope || binding.State == BindingUnbound {
			continue
		}
		binding.State = BindingDisabled
		count++
	}
	return count, nil
}

// EnableScope re-enables one disabled device scope and reports the count.
func (r *InputKeymapResolver) EnableScope(scope string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.scopeKnownLocked(scope) {
		return 0, ErrScopeNotFound
	}

	count := 0
	for _, bindingID := range r.registrationOrder {
		binding := r.bindings[bindingID]
		if binding.Scope == scope && binding.State == BindingDisabled {
			binding.State = BindingCandidate
			count++
		}
	}
	r.reconcileScopeLocked(scope)
	return count, nil
}

// ApplyPreset replaces the whole binding table atomically.
func (r *InputKeymapResolver) ApplyPreset(presetID string, specs []BindingSpec) (Preset, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cfg.MaxPresetEntries > 0 && len(specs) > r.cfg.MaxPresetEntries {
		return Preset{}, ErrPresetLimit
	}
	if r.cfg.MaxBindings > 0 && len(specs) > r.cfg.MaxBindings {
		return Preset{}, ErrBindingLimit
	}

	planned := make([]*Binding, 0, len(specs))
	seenIDs := make(map[string]struct{}, len(specs))
	for index, spec := range specs {
		if err := validateBindingInput(spec.ID, spec.Action, spec.Scope, spec.Priority); err != nil {
			return Preset{}, ErrInvalidPreset
		}
		if _, duplicate := seenIDs[spec.ID]; duplicate {
			return Preset{}, ErrInvalidPreset
		}
		seenIDs[spec.ID] = struct{}{}

		chord, canonicalKeys, err := normalizeChordKeys(spec.Keys)
		if err != nil {
			return Preset{}, ErrInvalidPreset
		}
		if _, reserved := r.reserved[chord]; reserved {
			return Preset{}, ErrInvalidPreset
		}

		planned = append(planned, &Binding{
			ID:       spec.ID,
			Action:   spec.Action,
			Scope:    spec.Scope,
			Keys:     canonicalKeys,
			Priority: spec.Priority,
			Ordinal:  index + 1,
			State:    BindingCandidate,
		})
	}

	newBindings := make(map[string]*Binding, len(planned))
	newOrder := make([]string, 0, len(planned))
	scopes := make(map[string]struct{})
	for _, binding := range planned {
		newBindings[binding.ID] = binding
		newOrder = append(newOrder, binding.ID)
		scopes[binding.Scope] = struct{}{}
	}

	r.bindings = newBindings
	r.registrationOrder = newOrder
	r.nextOrdinal = len(planned) + 1
	r.presetID = presetID
	for scope := range scopes {
		r.reconcileScopeLocked(scope)
	}

	return Preset{ID: presetID, Applied: true, Size: len(planned)}, nil
}

// Binding returns one binding record.
func (r *InputKeymapResolver) Binding(bindingID string) (Binding, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	binding, exists := r.bindings[bindingID]
	if !exists {
		return Binding{}, false
	}
	return cloneBinding(binding), true
}

// Bindings returns all records in one scope in registration order.
func (r *InputKeymapResolver) Bindings(scope string) []Binding {
	r.mu.Lock()
	defer r.mu.Unlock()

	result := make([]Binding, 0)
	for _, bindingID := range r.registrationOrder {
		binding := r.bindings[bindingID]
		if binding.Scope == scope {
			result = append(result, cloneBinding(binding))
		}
	}
	return result
}

// Explain describes why one binding is or is not effective.
func (r *InputKeymapResolver) Explain(bindingID string) (Explanation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	binding, exists := r.bindings[bindingID]
	if !exists {
		return Explanation{}, ErrBindingNotFound
	}

	explanation := Explanation{
		BindingID: binding.ID,
		Action:    binding.Action,
		Scope:     binding.Scope,
		Chord:     chordOf(binding),
		State:     binding.State,
	}

	switch binding.State {
	case BindingSuppressed:
		winner := r.effectiveBindingLocked(binding.Scope, explanation.Chord)
		if winner != nil {
			explanation.ConflictWith = winner.ID
			explanation.Reason = fmt.Sprintf(
				"priority %d and ordinal %d lost arbitration to %s (priority %d, ordinal %d)",
				binding.Priority, binding.Ordinal, winner.ID, winner.Priority, winner.Ordinal,
			)
		} else {
			explanation.Reason = "suppressed after scope chord arbitration"
		}
	case BindingEffective:
		explanation.Reason = fmt.Sprintf("effective owner of %s in scope %s", explanation.Chord, binding.Scope)
	case BindingDisabled:
		explanation.Reason = "scope is disabled"
	case BindingUnbound:
		explanation.Reason = "binding has no chord"
	default:
		explanation.Reason = "binding is waiting for arbitration"
	}

	return explanation, nil
}

// Snapshot serializes bindings, ordinals, reserved chords and the preset marker.
func (r *InputKeymapResolver) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	bindings := make([]Binding, 0, len(r.registrationOrder))
	for _, bindingID := range r.registrationOrder {
		bindings = append(bindings, cloneBinding(r.bindings[bindingID]))
	}

	snapshot := keymapSnapshot{
		Version:     keymapSnapshotVersion,
		NextOrdinal: r.nextOrdinal,
		PresetID:    r.presetID,
		Reserved:    sortedChords(r.reserved),
		Bindings:    bindings,
	}
	return json.Marshal(snapshot)
}

// Restore replaces all resolver state from a valid snapshot.
func (r *InputKeymapResolver) Restore(data []byte) error {
	var snapshot keymapSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != keymapSnapshotVersion || snapshot.NextOrdinal < 1 {
		return ErrBadSnapshot
	}

	reserved := make(map[string]struct{}, len(snapshot.Reserved))
	for _, chord := range snapshot.Reserved {
		canonical, _, err := normalizeChordKeys(strings.Split(chord, "+"))
		if err != nil || canonical != chord {
			return ErrBadSnapshot
		}
		reserved[chord] = struct{}{}
	}

	bindings := make(map[string]*Binding, len(snapshot.Bindings))
	order := make([]string, 0, len(snapshot.Bindings))
	seenIDs := make(map[string]struct{}, len(snapshot.Bindings))
	seenOrdinals := make(map[int]struct{}, len(snapshot.Bindings))
	maxOrdinal := 0

	for _, saved := range snapshot.Bindings {
		if err := validateBindingInput(saved.ID, saved.Action, saved.Scope, saved.Priority); err != nil {
			return ErrBadSnapshot
		}
		if saved.Ordinal < 1 {
			return ErrBadSnapshot
		}
		if _, duplicate := seenIDs[saved.ID]; duplicate {
			return ErrBadSnapshot
		}
		if _, duplicate := seenOrdinals[saved.Ordinal]; duplicate {
			return ErrBadSnapshot
		}
		switch saved.State {
		case BindingCandidate, BindingEffective, BindingSuppressed, BindingDisabled, BindingUnbound:
		default:
			return ErrBadSnapshot
		}

		seenIDs[saved.ID] = struct{}{}
		seenOrdinals[saved.Ordinal] = struct{}{}
		if saved.Ordinal > maxOrdinal {
			maxOrdinal = saved.Ordinal
		}

		record := saved
		if saved.State == BindingUnbound {
			if len(saved.Keys) != 0 {
				return ErrBadSnapshot
			}
			record.Keys = []string{}
		} else {
			_, canonicalKeys, err := normalizeChordKeys(saved.Keys)
			if err != nil {
				return ErrBadSnapshot
			}
			record.Keys = canonicalKeys
		}

		bindings[record.ID] = &record
		order = append(order, record.ID)
	}

	if snapshot.NextOrdinal != maxOrdinal+1 {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.bindings = bindings
	r.registrationOrder = order
	r.nextOrdinal = snapshot.NextOrdinal
	r.reserved = reserved
	r.presetID = snapshot.PresetID
	r.reconcileAllLocked()
	return nil
}

func normalizeChordKeys(keys []string) (string, []string, error) {
	if len(keys) == 0 {
		return "", nil, ErrInvalidChord
	}

	seen := make(map[string]struct{}, len(keys))
	modifiers := make([]string, 0, len(keys))
	ordinaryKeys := make([]string, 0, len(keys))

	for _, key := range keys {
		normalized := strings.ToLower(strings.TrimSpace(key))
		if normalized == "" || strings.Contains(normalized, "+") {
			return "", nil, ErrInvalidChord
		}
		if _, duplicate := seen[normalized]; duplicate {
			continue
		}
		seen[normalized] = struct{}{}

		if _, isModifier := modifierRank[normalized]; isModifier {
			modifiers = append(modifiers, normalized)
		} else {
			ordinaryKeys = append(ordinaryKeys, normalized)
		}
	}

	if len(modifiers) == 0 && len(ordinaryKeys) == 0 {
		return "", nil, ErrInvalidChord
	}

	sort.SliceStable(modifiers, func(i, j int) bool {
		return modifierRank[modifiers[i]] < modifierRank[modifiers[j]]
	})
	sort.Strings(ordinaryKeys)

	canonicalKeys := make([]string, 0, len(modifiers)+len(ordinaryKeys))
	canonicalKeys = append(canonicalKeys, modifiers...)
	canonicalKeys = append(canonicalKeys, ordinaryKeys...)
	return strings.Join(canonicalKeys, "+"), canonicalKeys, nil
}

func validateBindingInput(bindingID, action, scope string, priority int) error {
	if strings.TrimSpace(bindingID) == "" ||
		strings.TrimSpace(action) == "" ||
		strings.TrimSpace(scope) == "" ||
		priority < 0 {
		return ErrInvalidBinding
	}
	return nil
}

func cloneBinding(binding *Binding) Binding {
	keys := make([]string, len(binding.Keys))
	copy(keys, binding.Keys)
	return Binding{
		ID:       binding.ID,
		Action:   binding.Action,
		Scope:    binding.Scope,
		Keys:     keys,
		Priority: binding.Priority,
		Ordinal:  binding.Ordinal,
		State:    binding.State,
	}
}

func chordOf(binding *Binding) string {
	return strings.Join(binding.Keys, "+")
}

func sortedChords(chords map[string]struct{}) []string {
	result := make([]string, 0, len(chords))
	for chord := range chords {
		result = append(result, chord)
	}
	sort.Strings(result)
	return result
}

func (r *InputKeymapResolver) scopeKnownLocked(scope string) bool {
	for _, bindingID := range r.registrationOrder {
		if r.bindings[bindingID].Scope == scope {
			return true
		}
	}
	return false
}

func (r *InputKeymapResolver) effectiveBindingLocked(scope, chord string) *Binding {
	for _, bindingID := range r.registrationOrder {
		binding := r.bindings[bindingID]
		if binding.Scope == scope && binding.State == BindingEffective && chordOf(binding) == chord {
			return binding
		}
	}
	return nil
}

func (r *InputKeymapResolver) reconcileAllLocked() {
	scopes := make(map[string]struct{})
	for _, bindingID := range r.registrationOrder {
		scopes[r.bindings[bindingID].Scope] = struct{}{}
	}
	for scope := range scopes {
		r.reconcileScopeLocked(scope)
	}
}

func (r *InputKeymapResolver) reconcileScopeLocked(scope string) {
	groups := make(map[string][]*Binding)
	for _, bindingID := range r.registrationOrder {
		binding := r.bindings[bindingID]
		if binding.Scope != scope || binding.State == BindingUnbound || binding.State == BindingDisabled {
			continue
		}
		chord := chordOf(binding)
		if chord == "" {
			continue
		}
		groups[chord] = append(groups[chord], binding)
	}

	for _, group := range groups {
		winner := group[0]
		for _, candidate := range group[1:] {
			if bindingWinsArbitration(candidate, winner) {
				winner = candidate
			}
		}
		for _, binding := range group {
			if binding == winner {
				binding.State = BindingEffective
			} else {
				binding.State = BindingSuppressed
			}
		}
	}
}

func bindingWinsArbitration(candidate, current *Binding) bool {
	if candidate.Priority != current.Priority {
		return candidate.Priority > current.Priority
	}
	return candidate.Ordinal > current.Ordinal
}
