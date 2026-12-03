package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidSession     = errors.New("invalid session")
	ErrSessionExists      = errors.New("session already exists")
	ErrSessionLimit       = errors.New("session limit reached")
	ErrSessionNotFound    = errors.New("session not found")
	ErrInvalidTenant      = errors.New("invalid tenant")
	ErrNoMembership       = errors.New("principal has no membership in tenant")
	ErrInvalidMembership  = errors.New("invalid membership")
	ErrMembershipLimit    = errors.New("membership limit reached")
	ErrMembershipNotFound = errors.New("membership not found")
	ErrInvalidScope       = errors.New("invalid scope epoch")
	ErrNoActiveScope      = errors.New("session has no active scope")
	ErrBadSnapshot        = errors.New("malformed rebind snapshot")
)

// Scope states.
const (
	ScopeActive  = "active"
	ScopeRetired = "retired"
)

// Scope decision codes.
const (
	ScopeCodeAllowed = "allowed"
	ScopeCodeRetired = "scope_retired"
	ScopeCodeUnknown = "scope_unknown"
)

// RebindConfig carries the fixed limits of the module.
type RebindConfig struct {
	MaxSessions      int
	MaxMemberships   int
	MaxRetiredEpochs int
}

// TenantScope is one active or retired tenant binding of a session.
type TenantScope struct {
	SessionID string
	TenantID  string
	Epoch     string
	State     string
	IssuedAt  time.Time
	RetiredAt time.Time
}

// ScopeDecision is the answer to one scope-bound request.
type ScopeDecision struct {
	SessionID string
	TenantID  string
	Epoch     string
	Allowed   bool
	Code      string
}

// SweepResult reports how many retired epochs were dropped and kept.
type SweepResult struct {
	Removed  int
	Retained int
}

// membershipKey identifies one principal/tenant pair.
type membershipKey struct {
	PrincipalID string `json:"principal_id"`
	TenantID    string `json:"tenant_id"`
}

// sessionState holds the active scope, retired history and monotonic epoch
// sequence of one session. Retired scopes are stored newest-retired first.
type sessionState struct {
	principalID string
	tenantID    string
	seq         uint64
	active      *TenantScope
	retired     []TenantScope
}

// TenantSessionRebinder owns session scopes, epochs and tenant memberships.
type TenantSessionRebinder struct {
	mu          sync.Mutex
	cfg         RebindConfig
	sessions    map[string]*sessionState
	memberships map[membershipKey]struct{}
}

// NewTenantSessionRebinder builds an empty module with the given limits.
func NewTenantSessionRebinder(cfg RebindConfig) *TenantSessionRebinder {
	return &TenantSessionRebinder{
		cfg:         cfg,
		sessions:    make(map[string]*sessionState),
		memberships: make(map[membershipKey]struct{}),
	}
}

// Config returns the limits the module was built with.
func (m *TenantSessionRebinder) Config() RebindConfig {
	return m.cfg
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func (m *TenantSessionRebinder) hasMembership(principalID, tenantID string) bool {
	_, ok := m.memberships[membershipKey{PrincipalID: principalID, TenantID: tenantID}]
	return ok
}

// issueEpoch advances the per-session monotonic sequence and returns a fresh
// epoch that can never collide with an earlier one, even after a restore.
func (s *sessionState) issueEpoch(sessionID string) string {
	s.seq++
	return fmt.Sprintf("ep-%s-%d", sessionID, s.seq)
}

// OpenSession creates one session bound to a tenant scope.
func (m *TenantSessionRebinder) OpenSession(sessionID, principalID, tenantID string, at time.Time) (TenantScope, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if isBlank(sessionID) || isBlank(principalID) {
		return TenantScope{}, ErrInvalidSession
	}
	if isBlank(tenantID) {
		return TenantScope{}, ErrInvalidTenant
	}
	if !m.hasMembership(principalID, tenantID) {
		return TenantScope{}, ErrNoMembership
	}
	if _, exists := m.sessions[sessionID]; exists {
		return TenantScope{}, ErrSessionExists
	}
	if len(m.sessions) >= m.cfg.MaxSessions {
		return TenantScope{}, ErrSessionLimit
	}

	state := &sessionState{principalID: principalID, tenantID: tenantID}
	scope := TenantScope{
		SessionID: sessionID,
		TenantID:  tenantID,
		Epoch:     state.issueEpoch(sessionID),
		State:     ScopeActive,
		IssuedAt:  at,
	}
	state.active = &scope
	m.sessions[sessionID] = state
	return scope, nil
}

// SwitchTenant rebinds a session to another tenant scope. Membership is
// verified before any mutation, and retiring the old scope plus issuing the
// new epoch happen in the same critical section.
func (m *TenantSessionRebinder) SwitchTenant(sessionID, targetTenantID string, at time.Time) (TenantScope, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if isBlank(sessionID) {
		return TenantScope{}, ErrInvalidSession
	}
	if isBlank(targetTenantID) {
		return TenantScope{}, ErrInvalidTenant
	}
	state, ok := m.sessions[sessionID]
	if !ok {
		return TenantScope{}, ErrSessionNotFound
	}
	if state.active != nil && state.active.TenantID == targetTenantID {
		return *state.active, nil
	}
	if state.active == nil {
		return TenantScope{}, ErrNoActiveScope
	}
	if !m.hasMembership(state.principalID, targetTenantID) {
		return TenantScope{}, ErrNoMembership
	}

	retired := *state.active
	retired.State = ScopeRetired
	retired.RetiredAt = at
	state.retired = append([]TenantScope{retired}, state.retired...)

	scope := TenantScope{
		SessionID: sessionID,
		TenantID:  targetTenantID,
		Epoch:     state.issueEpoch(sessionID),
		State:     ScopeActive,
		IssuedAt:  at,
	}
	state.active = &scope
	state.tenantID = targetTenantID
	return scope, nil
}

// Authorize decides whether one request carrying an epoch may proceed.
func (m *TenantSessionRebinder) Authorize(sessionID, epoch string, at time.Time) (ScopeDecision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.sessions[sessionID]
	if !ok {
		return ScopeDecision{}, ErrSessionNotFound
	}
	if isBlank(epoch) {
		return ScopeDecision{}, ErrInvalidScope
	}

	decision := ScopeDecision{SessionID: sessionID, Epoch: epoch}
	if state.active != nil && state.active.Epoch == epoch {
		decision.Allowed = true
		decision.Code = ScopeCodeAllowed
		decision.TenantID = state.active.TenantID
		return decision, nil
	}
	for _, retired := range state.retired {
		if retired.Epoch == epoch {
			decision.Code = ScopeCodeRetired
			return decision, nil
		}
	}
	decision.Code = ScopeCodeUnknown
	return decision, nil
}

// RetireScope retires the active scope of one session.
func (m *TenantSessionRebinder) RetireScope(sessionID string, at time.Time) (TenantScope, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if isBlank(sessionID) {
		return TenantScope{}, ErrInvalidSession
	}
	state, ok := m.sessions[sessionID]
	if !ok {
		return TenantScope{}, ErrSessionNotFound
	}
	if state.active == nil {
		return TenantScope{}, ErrNoActiveScope
	}

	retired := *state.active
	retired.State = ScopeRetired
	retired.RetiredAt = at
	state.retired = append([]TenantScope{retired}, state.retired...)
	state.active = nil
	return retired, nil
}

// CurrentScope returns the active scope of one session.
func (m *TenantSessionRebinder) CurrentScope(sessionID string) (TenantScope, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.sessions[sessionID]
	if !ok || state.active == nil {
		return TenantScope{}, false
	}
	return *state.active, true
}

// RetiredScopes returns retired scopes newest first.
func (m *TenantSessionRebinder) RetiredScopes(sessionID string) []TenantScope {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.sessions[sessionID]
	if !ok || len(state.retired) == 0 {
		return nil
	}
	out := make([]TenantScope, len(state.retired))
	copy(out, state.retired)
	return out
}

// GrantMembership records that a principal belongs to a tenant.
func (m *TenantSessionRebinder) GrantMembership(principalID, tenantID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if isBlank(principalID) || isBlank(tenantID) {
		return ErrInvalidMembership
	}
	key := membershipKey{PrincipalID: principalID, TenantID: tenantID}
	if _, exists := m.memberships[key]; exists {
		return nil
	}
	if len(m.memberships) >= m.cfg.MaxMemberships {
		return ErrMembershipLimit
	}
	m.memberships[key] = struct{}{}
	return nil
}

// RevokeMembership removes one principal from a tenant.
func (m *TenantSessionRebinder) RevokeMembership(principalID, tenantID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if isBlank(principalID) || isBlank(tenantID) {
		return ErrInvalidMembership
	}
	key := membershipKey{PrincipalID: principalID, TenantID: tenantID}
	if _, exists := m.memberships[key]; !exists {
		return ErrMembershipNotFound
	}
	delete(m.memberships, key)
	return nil
}

// SweepRetired drops the oldest retired epochs beyond the configured cap.
func (m *TenantSessionRebinder) SweepRetired(sessionID string) (SweepResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if isBlank(sessionID) {
		return SweepResult{}, ErrInvalidSession
	}
	state, ok := m.sessions[sessionID]
	if !ok {
		return SweepResult{}, ErrSessionNotFound
	}

	keep := m.cfg.MaxRetiredEpochs
	if keep < 0 {
		keep = 0
	}
	result := SweepResult{Retained: len(state.retired)}
	if len(state.retired) > keep {
		result.Removed = len(state.retired) - keep
		result.Retained = keep
		state.retired = state.retired[:keep]
	}
	return result, nil
}

// sessionSnapshot is the serialized form of one session.
type sessionSnapshot struct {
	PrincipalID string        `json:"principal_id"`
	TenantID    string        `json:"tenant_id"`
	Seq         uint64        `json:"seq"`
	Active      *TenantScope  `json:"active"`
	Retired     []TenantScope `json:"retired"`
}

// rebindSnapshot is the serialized form of the whole module.
type rebindSnapshot struct {
	Sessions    map[string]sessionSnapshot `json:"sessions"`
	Memberships []membershipKey            `json:"memberships"`
}

// Snapshot exports scopes, epochs and memberships.
func (m *TenantSessionRebinder) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snap := rebindSnapshot{
		Sessions:    make(map[string]sessionSnapshot, len(m.sessions)),
		Memberships: make([]membershipKey, 0, len(m.memberships)),
	}
	for id, state := range m.sessions {
		entry := sessionSnapshot{
			PrincipalID: state.principalID,
			TenantID:    state.tenantID,
			Seq:         state.seq,
			Retired:     append([]TenantScope(nil), state.retired...),
		}
		if state.active != nil {
			active := *state.active
			entry.Active = &active
		}
		snap.Sessions[id] = entry
	}
	for key := range m.memberships {
		snap.Memberships = append(snap.Memberships, key)
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically. The payload is fully decoded into local
// state first, so a malformed payload leaves the existing content untouched.
func (m *TenantSessionRebinder) Restore(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}
	var snap rebindSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	sessions := make(map[string]*sessionState, len(snap.Sessions))
	for id, entry := range snap.Sessions {
		if isBlank(id) || isBlank(entry.PrincipalID) {
			return ErrBadSnapshot
		}
		state := &sessionState{
			principalID: entry.PrincipalID,
			tenantID:    entry.TenantID,
			seq:         entry.Seq,
			retired:     append([]TenantScope(nil), entry.Retired...),
		}
		if entry.Active != nil {
			active := *entry.Active
			state.active = &active
			state.tenantID = active.TenantID
		}
		sessions[id] = state
	}

	memberships := make(map[membershipKey]struct{}, len(snap.Memberships))
	for _, key := range snap.Memberships {
		if isBlank(key.PrincipalID) || isBlank(key.TenantID) {
			return ErrBadSnapshot
		}
		memberships[key] = struct{}{}
	}

	m.mu.Lock()
	m.sessions = sessions
	m.memberships = memberships
	m.mu.Unlock()
	return nil
}
