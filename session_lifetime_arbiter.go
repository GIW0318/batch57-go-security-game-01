package task

import (
	"errors"
	"time"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidSession    = errors.New("invalid session")
	ErrSessionExists     = errors.New("session already exists")
	ErrSessionLimit      = errors.New("session limit reached")
	ErrSessionNotFound   = errors.New("session not found")
	ErrInvalidActivity   = errors.New("invalid activity class")
	ErrActivityLimit     = errors.New("activity record limit reached")
	ErrActivityOrder     = errors.New("activity time out of order")
	ErrSessionExpired    = errors.New("session expired")
	ErrSessionTerminated = errors.New("session terminated")
	ErrReauthNotNeeded   = errors.New("session is not pending reauthentication")
	ErrBadSnapshot       = errors.New("malformed lifetime snapshot")
)

// Session states.
const (
	SessionActive        = "active"
	SessionPendingReauth = "pending_reauth"
	SessionTerminated    = "terminated"
)

// ActivityClass tells foreground user actions apart from background work.
type ActivityClass string

const (
	ActivityForeground ActivityClass = "foreground"
	ActivityBackground ActivityClass = "background"
)

// Decision codes returned by Authorize.
const (
	DecisionAllowed    = "allowed"
	DecisionExpired    = "session_expired"
	DecisionTerminated = "session_terminated"
)

// LifetimeConfig carries the fixed limits of the module.
type LifetimeConfig struct {
	IdleWindow              time.Duration
	AbsoluteLifetime        time.Duration
	MaxSessions             int
	MaxActivitiesPerSession int
}

// SessionLifetime is the bookkeeping of one session's idle and absolute life.
type SessionLifetime struct {
	SessionID      string
	PrincipalID    string
	State          string
	CreatedAt      time.Time
	IdleStart      time.Time
	LastActivityAt time.Time
	AbsoluteUntil  time.Time
	Activities     int
	ExpiredAt      time.Time
	TerminatedAt   time.Time
	SupersededBy   string
}

// Decision is the answer to one authorization question.
type Decision struct {
	SessionID string
	Operation string
	Allowed   bool
	Code      string
}

// SessionLifetimeArbiter owns session lifetimes and activity classification.
type SessionLifetimeArbiter struct {
	cfg LifetimeConfig
}

// NewSessionLifetimeArbiter builds an empty module with the given limits.
func NewSessionLifetimeArbiter(cfg LifetimeConfig) *SessionLifetimeArbiter {
	return &SessionLifetimeArbiter{cfg: cfg}
}

// Config returns the limits the module was built with.
func (a *SessionLifetimeArbiter) Config() LifetimeConfig {
	return a.cfg
}

// OpenSession creates one active session at the given instant.
func (a *SessionLifetimeArbiter) OpenSession(sessionID, principalID string, at time.Time) (SessionLifetime, error) {
	return SessionLifetime{}, errNotImplemented
}

// SubmitActivity records one classified activity at the given instant.
func (a *SessionLifetimeArbiter) SubmitActivity(sessionID string, class ActivityClass, at time.Time) (SessionLifetime, error) {
	return SessionLifetime{}, errNotImplemented
}

// Authorize decides whether one operation may run at the given instant.
func (a *SessionLifetimeArbiter) Authorize(sessionID, operation string, at time.Time) (Decision, error) {
	return Decision{}, errNotImplemented
}

// RemainingIdle reports how much idle time is left at the given instant.
func (a *SessionLifetimeArbiter) RemainingIdle(sessionID string, at time.Time) (time.Duration, error) {
	return 0, errNotImplemented
}

// AbsoluteDeadline reports the absolute deadline of one session.
func (a *SessionLifetimeArbiter) AbsoluteDeadline(sessionID string) (time.Time, bool) {
	return time.Time{}, false
}

// TerminateSession ends one session explicitly.
func (a *SessionLifetimeArbiter) TerminateSession(sessionID string, at time.Time) (SessionLifetime, error) {
	return SessionLifetime{}, errNotImplemented
}

// Reauthenticate creates a fresh session after the old one expired.
func (a *SessionLifetimeArbiter) Reauthenticate(sessionID, newSessionID string, at time.Time) (SessionLifetime, error) {
	return SessionLifetime{}, errNotImplemented
}

// SweepExpired moves every expired idle session to pending reauthentication.
func (a *SessionLifetimeArbiter) SweepExpired(at time.Time) []SessionLifetime {
	return nil
}

// LifetimeOf returns one session evaluated at the given instant.
func (a *SessionLifetimeArbiter) LifetimeOf(sessionID string, at time.Time) (SessionLifetime, bool) {
	return SessionLifetime{}, false
}

// Snapshot exports sessions with their idle and absolute bookkeeping.
func (a *SessionLifetimeArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (a *SessionLifetimeArbiter) Restore(data []byte) error {
	return errNotImplemented
}
