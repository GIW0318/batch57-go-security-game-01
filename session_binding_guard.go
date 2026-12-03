package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidSession   = errors.New("invalid session")
	ErrSessionExists    = errors.New("session already exists")
	ErrSessionNotFound  = errors.New("session not found")
	ErrSessionLimit     = errors.New("session limit reached")
	ErrSessionRetired   = errors.New("session retired")
	ErrInvalidTraits    = errors.New("invalid client traits")
	ErrInvalidLimit     = errors.New("invalid weak drift limit")
	ErrInvalidOpClass   = errors.New("invalid operation class")
	ErrRebindNotAllowed = errors.New("session is not pending reauthentication")
	ErrBadSnapshot      = errors.New("malformed snapshot")
)

// Session states.
const (
	StateBound         = "bound"
	StateObserving     = "observing"
	StatePendingReauth = "pending_reauth"
	StateRetired       = "retired"
)

// Drift classes.
const (
	DriftNone   = "none"
	DriftWeak   = "weak"
	DriftStrong = "strong"
)

// Operation classes.
const (
	OpRead      = "read"
	OpSensitive = "sensitive"
)

// Reasons carried by check results and retired sessions.
const (
	ReasonReauthRequired = "reauth_required"
	ReasonRetired        = "retired"
	ReasonRebound        = "rebound"
)

// Default limits used when a configuration field is not positive.
const (
	defaultMaxSessions   = 1024
	defaultMaxWeakDrifts = 3

	snapshotVersion = 1
)

// BindingConfig carries the session upper bound and weak drift limit.
type BindingConfig struct {
	MaxSessions   int
	MaxWeakDrifts int
}

// ClientTraits is the terminal component set compared per request.
type ClientTraits struct {
	DeviceKey     string
	CredentialID  string
	UserAgent     string
	Locale        string
	NetworkPrefix string
}

// Binding is the public view of one session binding.
type Binding struct {
	SessionID    string
	UserID       string
	State        string
	Generation   uint64
	Traits       ClientTraits
	WeakDrifts   int
	BoundFrom    string
	RetireReason string
}

// CheckResult reports one trait comparison.
type CheckResult struct {
	SessionID  string
	State      string
	Allowed    bool
	Drift      string
	WeakDrifts int
	Changed    []string
	Reason     string
}

// RebindResult reports one completed rebind.
type RebindResult struct {
	OldSessionID string
	NewSessionID string
	NewBinding   Binding
	OldState     string
}

// sessionRecord is the mutable internal storage behind a Binding.
// binding.Traits is the immutable terminal snapshot for the session lineage
// generation; drift handling never mutates it in place.
type sessionRecord struct {
	binding Binding
}

// componentKind describes one terminal component and its drift class.
type componentKind struct {
	name   string
	strong bool
	value  func(ClientTraits) string
}

// bindingComponents is the single classification table shared by Bind,
// SubmitTraits and Rebind.
var bindingComponents = []componentKind{
	{name: "device_key", strong: true, value: func(t ClientTraits) string { return t.DeviceKey }},
	{name: "credential_id", strong: true, value: func(t ClientTraits) string { return t.CredentialID }},
	{name: "user_agent", strong: false, value: func(t ClientTraits) string { return t.UserAgent }},
	{name: "locale", strong: false, value: func(t ClientTraits) string { return t.Locale }},
	{name: "network_prefix", strong: false, value: func(t ClientTraits) string { return t.NetworkPrefix }},
}

// SessionBindingGuard binds sessions to strong and weak terminal components.
type SessionBindingGuard struct {
	cfg      BindingConfig
	mu       sync.Mutex
	sessions map[string]*sessionRecord
}

func isBlankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

func strongTraitsComplete(traits ClientTraits) bool {
	return strings.TrimSpace(traits.DeviceKey) != "" &&
		strings.TrimSpace(traits.CredentialID) != ""
}

func validOperationClass(opClass string) bool {
	return opClass == OpRead || opClass == OpSensitive
}

func validSessionState(state string) bool {
	switch state {
	case StateBound, StateObserving, StatePendingReauth, StateRetired:
		return true
	default:
		return false
	}
}

// diffTraits compares presented traits against the bound snapshot using the
// shared strong/weak classification. The changed names are returned in the
// canonical component order.
func diffTraits(snapshot, current ClientTraits) (changed []string, strongChanged, weakChanged bool) {
	changed = make([]string, 0)
	for _, component := range bindingComponents {
		if component.value(snapshot) != component.value(current) {
			changed = append(changed, component.name)
			if component.strong {
				strongChanged = true
			} else {
				weakChanged = true
			}
		}
	}
	return changed, strongChanged, weakChanged
}

func (g *SessionBindingGuard) sessionLimit() int {
	if g.cfg.MaxSessions > 0 {
		return g.cfg.MaxSessions
	}
	return defaultMaxSessions
}

func (g *SessionBindingGuard) weakDriftLimit() int {
	if g.cfg.MaxWeakDrifts > 0 {
		return g.cfg.MaxWeakDrifts
	}
	return defaultMaxWeakDrifts
}

// NewSessionBindingGuard builds an empty guard.
func NewSessionBindingGuard(cfg BindingConfig) *SessionBindingGuard {
	return &SessionBindingGuard{
		cfg:      cfg,
		sessions: make(map[string]*sessionRecord),
	}
}

// Config returns the limits the guard was built with.
func (g *SessionBindingGuard) Config() BindingConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Bind records a new session binding at generation 1 with the supplied
// terminal snapshot. The snapshot is stored by value and never rewritten.
func (g *SessionBindingGuard) Bind(sessionID, userID string, traits ClientTraits) (Binding, error) {
	if isBlankIdentifier(sessionID) || isBlankIdentifier(userID) {
		return Binding{}, ErrInvalidSession
	}
	if !strongTraitsComplete(traits) {
		return Binding{}, ErrInvalidTraits
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.sessions[sessionID]; exists {
		return Binding{}, ErrSessionExists
	}
	if len(g.sessions) >= g.sessionLimit() {
		return Binding{}, ErrSessionLimit
	}

	binding := Binding{
		SessionID:  sessionID,
		UserID:     userID,
		State:      StateBound,
		Generation: 1,
		Traits:     traits,
		WeakDrifts: 0,
	}
	g.sessions[sessionID] = &sessionRecord{binding: binding}
	return binding, nil
}

// SubmitTraits compares the current terminal traits with the immutable bound
// snapshot and applies the state machine and operation-class policy.
func (g *SessionBindingGuard) SubmitTraits(sessionID string, traits ClientTraits, opClass string) (CheckResult, error) {
	if !validOperationClass(opClass) {
		return CheckResult{}, ErrInvalidOpClass
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.sessions[sessionID]
	if !ok {
		return CheckResult{}, ErrSessionNotFound
	}

	current := record.binding
	result := CheckResult{
		SessionID:  sessionID,
		State:      current.State,
		WeakDrifts: current.WeakDrifts,
		Changed:    make([]string, 0),
	}

	// A retired session is terminal: late requests are rejected and can
	// never borrow a newer session's binding.
	if current.State == StateRetired {
		changed, strongChanged, weakChanged := diffTraits(current.Traits, traits)
		result.Changed = changed
		result.State = StateRetired
		result.Allowed = false
		result.Reason = ReasonRetired
		switch {
		case strongChanged:
			result.Drift = DriftStrong
		case weakChanged:
			result.Drift = DriftWeak
		default:
			result.Drift = DriftNone
		}
		return result, nil
	}

	changed, strongChanged, weakChanged := diffTraits(current.Traits, traits)
	result.Changed = changed

	switch {
	case strongChanged:
		// Any strong component change immediately locks the session for
		// reauthentication. The operation decision follows the uniform
		// operation-class policy of the pending state.
		result.Drift = DriftStrong
		current.State = StatePendingReauth
		record.binding = current
		result.State = StatePendingReauth
		result.WeakDrifts = current.WeakDrifts
		if opClass == OpSensitive {
			result.Allowed = false
			result.Reason = ReasonReauthRequired
		} else {
			result.Allowed = true
		}
		return result, nil

	case weakChanged:
		result.Drift = DriftWeak
		if current.State == StatePendingReauth {
			// Pending sessions cannot return to bound through trait submission;
			// further observations do not move the state or the counter.
			result.State = StatePendingReauth
			result.WeakDrifts = current.WeakDrifts
			if opClass == OpSensitive {
				result.Allowed = false
				result.Reason = ReasonReauthRequired
			} else {
				result.Allowed = true
			}
			return result, nil
		}

		current.WeakDrifts++
		if current.WeakDrifts >= g.weakDriftLimit() {
			// Consecutive weak drift reaches the cap: converge to pending.
			// The submission that reaches the cap is itself a weak-drift
			// observation and stays admitted; the lock gates later requests.
			current.State = StatePendingReauth
			record.binding = current
			result.State = StatePendingReauth
			result.WeakDrifts = current.WeakDrifts
			result.Allowed = true
			return result, nil
		}

		current.State = StateObserving
		record.binding = current
		result.State = StateObserving
		result.WeakDrifts = current.WeakDrifts
		result.Allowed = true
		return result, nil

	default:
		// No drift against the bound snapshot. An observing session recovers
		// to bound and its accumulated weak drift count is cleared. A pending
		// session stays pending and is ruled by the operation-class policy.
		result.Drift = DriftNone
		if current.State == StateObserving {
			current.State = StateBound
			current.WeakDrifts = 0
			record.binding = current
		}
		result.State = current.State
		result.WeakDrifts = current.WeakDrifts
		if current.State == StatePendingReauth && opClass == OpSensitive {
			result.Allowed = false
			result.Reason = ReasonReauthRequired
			return result, nil
		}
		result.Allowed = true
		return result, nil
	}
}

// StateOf returns one session binding.
func (g *SessionBindingGuard) StateOf(sessionID string) (Binding, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.sessions[sessionID]
	if !ok {
		return Binding{}, false
	}
	return record.binding, true
}

// Rebind replaces a pending session with a brand-new bound session carrying a
// new snapshot. The old session is retired in the same commit and its snapshot
// is never rewritten. The mutex makes concurrent rebinds single-winner.
func (g *SessionBindingGuard) Rebind(oldSessionID, newSessionID string, traits ClientTraits) (RebindResult, error) {
	if isBlankIdentifier(newSessionID) {
		return RebindResult{}, ErrInvalidSession
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	oldRecord, ok := g.sessions[oldSessionID]
	if !ok {
		return RebindResult{}, ErrSessionNotFound
	}

	switch oldRecord.binding.State {
	case StateRetired:
		return RebindResult{}, ErrSessionRetired
	case StatePendingReauth:
		// the only state allowed to rebind
	default:
		return RebindResult{}, ErrRebindNotAllowed
	}

	if _, exists := g.sessions[newSessionID]; exists {
		return RebindResult{}, ErrSessionExists
	}
	if !strongTraitsComplete(traits) {
		return RebindResult{}, ErrInvalidTraits
	}

	oldBinding := oldRecord.binding
	oldBinding.State = StateRetired
	oldBinding.RetireReason = ReasonRebound
	oldRecord.binding = oldBinding

	newBinding := Binding{
		SessionID:    newSessionID,
		UserID:       oldBinding.UserID,
		State:        StateBound,
		Generation:   oldBinding.Generation + 1,
		Traits:       traits,
		WeakDrifts:   0,
		BoundFrom:    oldSessionID,
		RetireReason: "",
	}
	g.sessions[newSessionID] = &sessionRecord{binding: newBinding}

	return RebindResult{
		OldSessionID: oldSessionID,
		NewSessionID: newSessionID,
		NewBinding:   newBinding,
		OldState:     StateRetired,
	}, nil
}

// Retire retires one session. It is idempotent and returns the stored record.
func (g *SessionBindingGuard) Retire(sessionID string) (Binding, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.sessions[sessionID]
	if !ok {
		return Binding{}, ErrSessionNotFound
	}
	if record.binding.State != StateRetired {
		record.binding.State = StateRetired
		record.binding.RetireReason = ReasonRetired
	}
	return record.binding, nil
}

// PendingReauth lists the pending sessions of one user ordered by session id.
func (g *SessionBindingGuard) PendingReauth(userID string) []Binding {
	g.mu.Lock()
	defer g.mu.Unlock()

	pending := make([]Binding, 0)
	for _, record := range g.sessions {
		binding := record.binding
		if binding.UserID == userID && binding.State == StatePendingReauth {
			pending = append(pending, binding)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].SessionID < pending[j].SessionID
	})
	return pending
}

// SetWeakDriftLimit replaces the weak drift limit, valid range 1 to 10.
func (g *SessionBindingGuard) SetWeakDriftLimit(limit int) error {
	if limit < 1 || limit > 10 {
		return ErrInvalidLimit
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg.MaxWeakDrifts = limit
	return nil
}

// WeakDrifts returns the accumulated weak drift count of one session.
func (g *SessionBindingGuard) WeakDrifts(sessionID string) (int, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.sessions[sessionID]
	if !ok {
		return 0, false
	}
	return record.binding.WeakDrifts, true
}

// guardSnapshot is the versioned, self-contained snapshot envelope.
type guardSnapshot struct {
	Version  int           `json:"version"`
	Config   BindingConfig `json:"config"`
	Sessions []Binding     `json:"sessions"`
}

// Snapshot exports sessions, their bound trait snapshots, generations, weak
// drift counts, source links and retirement reasons.
func (g *SessionBindingGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	sessions := make([]Binding, 0, len(g.sessions))
	for _, record := range g.sessions {
		sessions = append(sessions, record.binding)
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		return sessions[i].SessionID < sessions[j].SessionID
	})

	payload, err := json.Marshal(guardSnapshot{
		Version:  snapshotVersion,
		Config:   g.cfg,
		Sessions: sessions,
	})
	if err != nil {
		return nil, err
	}
	return payload, nil
}

// Restore loads a snapshot atomically. All validation and reconstruction
// happens before the live state is swapped, so a malformed payload leaves the
// existing guard content untouched.
func (g *SessionBindingGuard) Restore(data []byte) error {
	var snapshot guardSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	records := make(map[string]*sessionRecord, len(snapshot.Sessions))
	for _, binding := range snapshot.Sessions {
		if isBlankIdentifier(binding.SessionID) || isBlankIdentifier(binding.UserID) {
			return ErrBadSnapshot
		}
		if !validSessionState(binding.State) {
			return ErrBadSnapshot
		}
		if !strongTraitsComplete(binding.Traits) {
			return ErrBadSnapshot
		}
		if binding.Generation < 1 || binding.WeakDrifts < 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := records[binding.SessionID]; duplicate {
			return ErrBadSnapshot
		}
		stored := binding
		records[binding.SessionID] = &sessionRecord{binding: stored}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.sessions = records
	g.cfg = snapshot.Config
	return nil
}
