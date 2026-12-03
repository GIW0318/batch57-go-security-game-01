package task

import (
	"errors"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// TenantSessionRebinder owns session scopes, epochs and tenant memberships.
type TenantSessionRebinder struct {
	cfg RebindConfig
}

// NewTenantSessionRebinder builds an empty module with the given limits.
func NewTenantSessionRebinder(cfg RebindConfig) *TenantSessionRebinder {
	return &TenantSessionRebinder{cfg: cfg}
}

// Config returns the limits the module was built with.
func (m *TenantSessionRebinder) Config() RebindConfig {
	return m.cfg
}

// OpenSession creates one session bound to a tenant scope.
func (m *TenantSessionRebinder) OpenSession(sessionID, principalID, tenantID string, at time.Time) (TenantScope, error) {
	return TenantScope{}, errNotImplemented
}

// SwitchTenant rebinds a session to another tenant scope.
func (m *TenantSessionRebinder) SwitchTenant(sessionID, targetTenantID string, at time.Time) (TenantScope, error) {
	return TenantScope{}, errNotImplemented
}

// Authorize decides whether one request carrying an epoch may proceed.
func (m *TenantSessionRebinder) Authorize(sessionID, epoch string, at time.Time) (ScopeDecision, error) {
	return ScopeDecision{}, errNotImplemented
}

// RetireScope retires the active scope of one session.
func (m *TenantSessionRebinder) RetireScope(sessionID string, at time.Time) (TenantScope, error) {
	return TenantScope{}, errNotImplemented
}

// CurrentScope returns the active scope of one session.
func (m *TenantSessionRebinder) CurrentScope(sessionID string) (TenantScope, bool) {
	return TenantScope{}, false
}

// RetiredScopes returns retired scopes newest first.
func (m *TenantSessionRebinder) RetiredScopes(sessionID string) []TenantScope {
	return nil
}

// GrantMembership records that a principal belongs to a tenant.
func (m *TenantSessionRebinder) GrantMembership(principalID, tenantID string) error {
	return errNotImplemented
}

// RevokeMembership removes one principal from a tenant.
func (m *TenantSessionRebinder) RevokeMembership(principalID, tenantID string) error {
	return errNotImplemented
}

// SweepRetired drops the oldest retired epochs beyond the configured cap.
func (m *TenantSessionRebinder) SweepRetired(sessionID string) (SweepResult, error) {
	return SweepResult{}, errNotImplemented
}

// Snapshot exports scopes, epochs and memberships.
func (m *TenantSessionRebinder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (m *TenantSessionRebinder) Restore(data []byte) error {
	return errNotImplemented
}
