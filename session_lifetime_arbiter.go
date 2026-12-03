package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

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

// sessionRecord is the mutable bookkeeping kept behind the arbiter lock.
type sessionRecord struct {
	ID             string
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

func (r *sessionRecord) lifetime() SessionLifetime {
	return SessionLifetime{
		SessionID:      r.ID,
		PrincipalID:    r.PrincipalID,
		State:          r.State,
		CreatedAt:      r.CreatedAt,
		IdleStart:      r.IdleStart,
		LastActivityAt: r.LastActivityAt,
		AbsoluteUntil:  r.AbsoluteUntil,
		Activities:     r.Activities,
		ExpiredAt:      r.ExpiredAt,
		TerminatedAt:   r.TerminatedAt,
		SupersededBy:   r.SupersededBy,
	}
}

// SessionLifetimeArbiter owns session lifetimes and activity classification.
type SessionLifetimeArbiter struct {
	mu       sync.Mutex
	cfg      LifetimeConfig
	sessions map[string]*sessionRecord
}

// NewSessionLifetimeArbiter builds an empty module with the given limits.
func NewSessionLifetimeArbiter(cfg LifetimeConfig) *SessionLifetimeArbiter {
	return &SessionLifetimeArbiter{
		cfg:      cfg,
		sessions: make(map[string]*sessionRecord),
	}
}

// Config returns the limits the module was built with.
func (a *SessionLifetimeArbiter) Config() LifetimeConfig {
	return a.cfg
}

// evaluateLocked applies the time-based expiry rule to one record. The caller
// must hold a.mu. It returns true exactly when the record moved from active
// to pending_reauth during this call, and records the first observation time.
func (a *SessionLifetimeArbiter) evaluateLocked(rec *sessionRecord, at time.Time) bool {
	if rec.State != SessionActive {
		return false
	}
	idleDeadline := rec.IdleStart.Add(a.cfg.IdleWindow)
	if at.Before(idleDeadline) && at.Before(rec.AbsoluteUntil) {
		return false
	}
	rec.State = SessionPendingReauth
	if rec.ExpiredAt.IsZero() {
		rec.ExpiredAt = at
	}
	return true
}

// OpenSession creates one active session at the given instant.
func (a *SessionLifetimeArbiter) OpenSession(sessionID, principalID string, at time.Time) (SessionLifetime, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(principalID) == "" {
		return SessionLifetime{}, ErrInvalidSession
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.sessions[sessionID]; exists {
		return SessionLifetime{}, ErrSessionExists
	}
	if len(a.sessions) >= a.cfg.MaxSessions {
		return SessionLifetime{}, ErrSessionLimit
	}

	rec := &sessionRecord{
		ID:             sessionID,
		PrincipalID:    principalID,
		State:          SessionActive,
		CreatedAt:      at,
		IdleStart:      at,
		LastActivityAt: at,
		AbsoluteUntil:  at.Add(a.cfg.AbsoluteLifetime),
	}
	a.sessions[sessionID] = rec
	return rec.lifetime(), nil
}

// SubmitActivity records one classified activity at the given instant.
func (a *SessionLifetimeArbiter) SubmitActivity(sessionID string, class ActivityClass, at time.Time) (SessionLifetime, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.sessions[sessionID]
	if !ok {
		return SessionLifetime{}, ErrSessionNotFound
	}

	// Expiry is judged from the supplied instant first. Once a session is due it
	// can never be pulled back to active by a later activity.
	a.evaluateLocked(rec, at)
	switch rec.State {
	case SessionPendingReauth:
		return rec.lifetime(), ErrSessionExpired
	case SessionTerminated:
		return rec.lifetime(), ErrSessionTerminated
	}

	if class != ActivityForeground && class != ActivityBackground {
		return SessionLifetime{}, ErrInvalidActivity
	}
	if at.Before(rec.LastActivityAt) {
		return SessionLifetime{}, ErrActivityOrder
	}
	if rec.Activities >= a.cfg.MaxActivitiesPerSession {
		return rec.lifetime(), ErrActivityLimit
	}

	rec.Activities++
	rec.LastActivityAt = at
	if class == ActivityForeground {
		rec.IdleStart = at
	}
	return rec.lifetime(), nil
}

// Authorize decides whether one operation may run at the given instant.
func (a *SessionLifetimeArbiter) Authorize(sessionID, operation string, at time.Time) (Decision, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.sessions[sessionID]
	if !ok {
		return Decision{}, ErrSessionNotFound
	}

	a.evaluateLocked(rec, at)

	decision := Decision{SessionID: sessionID, Operation: operation}
	switch rec.State {
	case SessionActive:
		decision.Allowed = true
		decision.Code = DecisionAllowed
	case SessionPendingReauth:
		decision.Code = DecisionExpired
	case SessionTerminated:
		decision.Code = DecisionTerminated
	}
	return decision, nil
}

// RemainingIdle reports how much idle time is left at the given instant.
func (a *SessionLifetimeArbiter) RemainingIdle(sessionID string, at time.Time) (time.Duration, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.sessions[sessionID]
	if !ok {
		return 0, ErrSessionNotFound
	}

	a.evaluateLocked(rec, at)
	if rec.State != SessionActive {
		return 0, nil
	}

	remaining := rec.IdleStart.Add(a.cfg.IdleWindow).Sub(at)
	if remaining < 0 {
		return 0, nil
	}
	return remaining, nil
}

// AbsoluteDeadline reports the absolute deadline of one session.
func (a *SessionLifetimeArbiter) AbsoluteDeadline(sessionID string) (time.Time, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.sessions[sessionID]
	if !ok {
		return time.Time{}, false
	}
	return rec.AbsoluteUntil, true
}

// TerminateSession ends one session explicitly.
func (a *SessionLifetimeArbiter) TerminateSession(sessionID string, at time.Time) (SessionLifetime, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.sessions[sessionID]
	if !ok {
		return SessionLifetime{}, ErrSessionNotFound
	}

	if rec.State != SessionTerminated {
		rec.State = SessionTerminated
		rec.TerminatedAt = at
	}
	return rec.lifetime(), nil
}

// Reauthenticate creates a fresh session after the old one expired.
func (a *SessionLifetimeArbiter) Reauthenticate(sessionID, newSessionID string, at time.Time) (SessionLifetime, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	old, ok := a.sessions[sessionID]
	if !ok {
		return SessionLifetime{}, ErrSessionNotFound
	}

	// The replacement identifier is request input; validate it before the old
	// session's lifecycle state is consulted.
	if strings.TrimSpace(newSessionID) == "" {
		return SessionLifetime{}, ErrInvalidSession
	}

	// Judge the old record at the supplied instant so a deadline just reached is
	// observed even without a prior authorize or sweep call.
	a.evaluateLocked(old, at)
	switch old.State {
	case SessionActive:
		return SessionLifetime{}, ErrReauthNotNeeded
	case SessionTerminated:
		return SessionLifetime{}, ErrSessionTerminated
	}

	if _, exists := a.sessions[newSessionID]; exists {
		return SessionLifetime{}, ErrSessionExists
	}
	if len(a.sessions) >= a.cfg.MaxSessions {
		return SessionLifetime{}, ErrSessionLimit
	}

	old.State = SessionTerminated
	old.TerminatedAt = at
	old.SupersededBy = newSessionID

	fresh := &sessionRecord{
		ID:             newSessionID,
		PrincipalID:    old.PrincipalID,
		State:          SessionActive,
		CreatedAt:      at,
		IdleStart:      at,
		LastActivityAt: at,
		AbsoluteUntil:  at.Add(a.cfg.AbsoluteLifetime),
	}
	a.sessions[newSessionID] = fresh
	return fresh.lifetime(), nil
}

// SweepExpired moves every due active session to pending reauthentication.
func (a *SessionLifetimeArbiter) SweepExpired(at time.Time) []SessionLifetime {
	a.mu.Lock()
	defer a.mu.Unlock()

	ids := make([]string, 0, len(a.sessions))
	for id, rec := range a.sessions {
		if rec.State == SessionActive {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)

	swept := make([]SessionLifetime, 0, len(ids))
	for _, id := range ids {
		rec := a.sessions[id]
		if a.evaluateLocked(rec, at) {
			swept = append(swept, rec.lifetime())
		}
	}
	return swept
}

// LifetimeOf returns one session evaluated at the given instant.
func (a *SessionLifetimeArbiter) LifetimeOf(sessionID string, at time.Time) (SessionLifetime, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.sessions[sessionID]
	if !ok {
		return SessionLifetime{}, false
	}
	a.evaluateLocked(rec, at)
	return rec.lifetime(), true
}

const snapshotFormatVersion = 1

type snapshotFile struct {
	Version  int               `json:"version"`
	Sessions []sessionSnapshot `json:"sessions"`
}

type sessionSnapshot struct {
	SessionID      string    `json:"session_id"`
	PrincipalID    string    `json:"principal_id"`
	State          string    `json:"state"`
	CreatedAt      time.Time `json:"created_at"`
	IdleStart      time.Time `json:"idle_start"`
	LastActivityAt time.Time `json:"last_activity_at"`
	AbsoluteUntil  time.Time `json:"absolute_until"`
	Activities     int       `json:"activities"`
	ExpiredAt      time.Time `json:"expired_at"`
	TerminatedAt   time.Time `json:"terminated_at"`
	SupersededBy   string    `json:"superseded_by"`
}

// Snapshot exports every retained session with its deadline bookkeeping.
func (a *SessionLifetimeArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	ids := make([]string, 0, len(a.sessions))
	for id := range a.sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	file := snapshotFile{
		Version:  snapshotFormatVersion,
		Sessions: make([]sessionSnapshot, 0, len(ids)),
	}
	for _, id := range ids {
		rec := a.sessions[id]
		file.Sessions = append(file.Sessions, sessionSnapshot{
			SessionID:      rec.ID,
			PrincipalID:    rec.PrincipalID,
			State:          rec.State,
			CreatedAt:      rec.CreatedAt,
			IdleStart:      rec.IdleStart,
			LastActivityAt: rec.LastActivityAt,
			AbsoluteUntil:  rec.AbsoluteUntil,
			Activities:     rec.Activities,
			ExpiredAt:      rec.ExpiredAt,
			TerminatedAt:   rec.TerminatedAt,
			SupersededBy:   rec.SupersededBy,
		})
	}

	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the retained records with a previously exported snapshot.
// A malformed payload returns ErrBadSnapshot and leaves the current content
// unchanged.
func (a *SessionLifetimeArbiter) Restore(data []byte) error {
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ErrBadSnapshot
	}
	if file.Version != snapshotFormatVersion {
		return ErrBadSnapshot
	}

	restored := make(map[string]*sessionRecord, len(file.Sessions))
	for _, entry := range file.Sessions {
		if strings.TrimSpace(entry.SessionID) == "" {
			return ErrBadSnapshot
		}
		switch entry.State {
		case SessionActive, SessionPendingReauth, SessionTerminated:
		default:
			return ErrBadSnapshot
		}
		if entry.CreatedAt.IsZero() || entry.IdleStart.IsZero() ||
			entry.LastActivityAt.IsZero() || entry.AbsoluteUntil.IsZero() {
			return ErrBadSnapshot
		}
		if _, exists := restored[entry.SessionID]; exists {
			return ErrBadSnapshot
		}
		restored[entry.SessionID] = &sessionRecord{
			ID:             entry.SessionID,
			PrincipalID:    entry.PrincipalID,
			State:          entry.State,
			CreatedAt:      entry.CreatedAt,
			IdleStart:      entry.IdleStart,
			LastActivityAt: entry.LastActivityAt,
			AbsoluteUntil:  entry.AbsoluteUntil,
			Activities:     entry.Activities,
			ExpiredAt:      entry.ExpiredAt,
			TerminatedAt:   entry.TerminatedAt,
			SupersededBy:   entry.SupersededBy,
		}
	}

	a.mu.Lock()
	a.sessions = restored
	a.mu.Unlock()
	return nil
}
