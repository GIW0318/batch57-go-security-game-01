package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidSession  = errors.New("invalid session identifier")
	ErrInvalidUser     = errors.New("invalid user identifier")
	ErrSessionExists   = errors.New("session already open")
	ErrSessionNotFound = errors.New("session not found")
	ErrSessionLimit    = errors.New("session limit reached")
	ErrStrengthRange   = errors.New("assurance strength outside range")
	ErrStrengthDown    = errors.New("assurance strength downgrade")
	ErrAssuranceLow    = errors.New("assurance strength below grant floor")
	ErrInvalidAction   = errors.New("invalid action description")
	ErrGrantLimit      = errors.New("pending grant limit reached")
	ErrGrantNotFound   = errors.New("elevation grant not found")
	ErrDigestMismatch  = errors.New("action digest mismatch")
	ErrGrantUsed       = errors.New("elevation grant already used")
	ErrGrantRevoked    = errors.New("elevation grant revoked")
	ErrGrantExpired    = errors.New("elevation grant expired")
	ErrGrantState      = errors.New("elevation grant state conflict")
	ErrBadSnapshot     = errors.New("malformed grant snapshot")
)

// Grant states.
const (
	GrantPending = "pending"
	GrantUsed    = "used"
	GrantRevoked = "revoked"
	GrantExpired = "expired"
)

const (
	snapshotVersion = 1
	grantIDPrefix   = "grant-"
)

// GrantConfig carries the hard limits of the registry.
type GrantConfig struct {
	MaxSessions         int
	MaxStrength         int
	MinGrantStrength    int
	MaxUnusedPerSession int
	GrantWindow         time.Duration
}

// Session is one authenticated session and its context version.
type Session struct {
	ID             string
	UserID         string
	Strength       int
	ContextVersion uint64
	OpenedAt       time.Time
}

// ActionTarget is one described sensitive action and its digest.
type ActionTarget struct {
	Category string
	TargetID string
	Digest   string
}

// Grant is one single-use elevation credential.
type Grant struct {
	ID             string
	SessionID      string
	UserID         string
	Category       string
	TargetID       string
	Digest         string
	ContextVersion uint64
	IssuedAt       time.Time
	ExpiresAt      time.Time
	State          string
	UsedAt         time.Time
	RevokedAt      time.Time
	ExpiredAt      time.Time
}

// GrantUse reports one successful use of an elevation grant.
type GrantUse struct {
	GrantID   string
	SessionID string
	Category  string
	TargetID  string
	UsedAt    time.Time
}

// StepUpGrantRegistry owns sessions and single-use elevation grants.
type StepUpGrantRegistry struct {
	cfg GrantConfig
	now time.Time
	mu  sync.Mutex

	sessions     map[string]*Session
	grants       map[string]*Grant
	grantOrder   []string
	nextGrantSeq uint64
}

type registrySnapshot struct {
	Version      int        `json:"version"`
	Now          *time.Time `json:"now"`
	Sessions     []Session  `json:"sessions"`
	Grants       []Grant    `json:"grants"`
	NextSequence uint64     `json:"next_sequence"`
}

// NewStepUpGrantRegistry builds an empty registry with the given limits.
func NewStepUpGrantRegistry(cfg GrantConfig) *StepUpGrantRegistry {
	return &StepUpGrantRegistry{
		cfg:          cfg,
		sessions:     make(map[string]*Session),
		grants:       make(map[string]*Grant),
		grantOrder:   make([]string, 0),
		nextGrantSeq: 1,
	}
}

// Config returns the limits the registry was built with.
func (r *StepUpGrantRegistry) Config() GrantConfig {
	return r.cfg
}

// SetNow sets the logical clock used for issuance and expiry.
func (r *StepUpGrantRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

func (r *StepUpGrantRegistry) ensureLocked() {
	if r.sessions == nil {
		r.sessions = make(map[string]*Session)
	}
	if r.grants == nil {
		r.grants = make(map[string]*Grant)
	}
	if r.grantOrder == nil {
		r.grantOrder = make([]string, 0)
	}
	if r.nextGrantSeq == 0 {
		r.nextGrantSeq = 1
	}
}

// OpenSession registers one session for a user.
func (r *StepUpGrantRegistry) OpenSession(sessionID, userID string) (Session, error) {
	sessionID = strings.TrimSpace(sessionID)
	userID = strings.TrimSpace(userID)
	if sessionID == "" {
		return Session{}, ErrInvalidSession
	}
	if userID == "" {
		return Session{}, ErrInvalidUser
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()

	if _, exists := r.sessions[sessionID]; exists {
		return Session{}, ErrSessionExists
	}
	if len(r.sessions) >= r.cfg.MaxSessions {
		return Session{}, ErrSessionLimit
	}

	session := &Session{
		ID:             sessionID,
		UserID:         userID,
		Strength:       0,
		ContextVersion: 1,
		OpenedAt:       r.now,
	}
	r.sessions[sessionID] = session
	return *session, nil
}

// SessionOf returns one session record.
func (r *StepUpGrantRegistry) SessionOf(sessionID string) (Session, bool) {
	sessionID = strings.TrimSpace(sessionID)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()

	session, ok := r.sessions[sessionID]
	if !ok {
		return Session{}, false
	}
	return *session, true
}

// RaiseAssurance records a successful step-up authentication.
func (r *StepUpGrantRegistry) RaiseAssurance(sessionID string, strength int) (Session, error) {
	sessionID = strings.TrimSpace(sessionID)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()

	session, ok := r.sessions[sessionID]
	if !ok {
		return Session{}, ErrSessionNotFound
	}
	if strength < 1 || strength > r.cfg.MaxStrength {
		return Session{}, ErrStrengthRange
	}
	if strength < session.Strength {
		return Session{}, ErrStrengthDown
	}
	if strength > session.Strength {
		session.Strength = strength
	}
	return *session, nil
}

// ChangeContext marks a strong session context change.
func (r *StepUpGrantRegistry) ChangeContext(sessionID string) (Session, error) {
	sessionID = strings.TrimSpace(sessionID)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()

	session, ok := r.sessions[sessionID]
	if !ok {
		return Session{}, ErrSessionNotFound
	}

	session.ContextVersion++
	for _, grantID := range r.grantOrder {
		grant := r.grants[grantID]
		if grant.SessionID == sessionID && grant.State == GrantPending {
			grant.State = GrantRevoked
			grant.RevokedAt = r.now
		}
	}
	return *session, nil
}

func describeAction(category, targetID string) (ActionTarget, error) {
	category = strings.TrimSpace(category)
	targetID = strings.TrimSpace(targetID)
	if category == "" || targetID == "" {
		return ActionTarget{}, ErrInvalidAction
	}

	h := sha256.New()
	// Length prefixes keep the fixed category/target field order unambiguous.
	_, _ = h.Write([]byte(strconv.Itoa(len(category))))
	_, _ = h.Write([]byte(":"))
	_, _ = h.Write([]byte(category))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(strconv.Itoa(len(targetID))))
	_, _ = h.Write([]byte(":"))
	_, _ = h.Write([]byte(targetID))

	return ActionTarget{
		Category: category,
		TargetID: targetID,
		Digest:   hex.EncodeToString(h.Sum(nil)),
	}, nil
}

// DescribeAction builds the canonical action digest.
func (r *StepUpGrantRegistry) DescribeAction(category, targetID string) (ActionTarget, error) {
	return describeAction(category, targetID)
}

func (r *StepUpGrantRegistry) pendingForSessionLocked(sessionID string) int {
	pending := 0
	for _, grantID := range r.grantOrder {
		grant := r.grants[grantID]
		if grant.SessionID == sessionID && grant.State == GrantPending {
			pending++
		}
	}
	return pending
}

func (r *StepUpGrantRegistry) nextGrantIDLocked() string {
	if r.nextGrantSeq == 0 {
		r.nextGrantSeq = 1
	}
	for {
		id := fmt.Sprintf("%s%06d", grantIDPrefix, r.nextGrantSeq)
		r.nextGrantSeq++
		if _, exists := r.grants[id]; !exists {
			return id
		}
	}
}

// IssueGrant issues one grant bound to the described action.
func (r *StepUpGrantRegistry) IssueGrant(sessionID, category, targetID string) (Grant, error) {
	sessionID = strings.TrimSpace(sessionID)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()

	session, ok := r.sessions[sessionID]
	if !ok {
		return Grant{}, ErrSessionNotFound
	}
	target, err := describeAction(category, targetID)
	if err != nil {
		return Grant{}, err
	}
	if session.Strength < r.cfg.MinGrantStrength {
		return Grant{}, ErrAssuranceLow
	}
	if r.pendingForSessionLocked(sessionID) >= r.cfg.MaxUnusedPerSession {
		return Grant{}, ErrGrantLimit
	}

	grant := Grant{
		ID:             r.nextGrantIDLocked(),
		SessionID:      sessionID,
		UserID:         session.UserID,
		Category:       target.Category,
		TargetID:       target.TargetID,
		Digest:         target.Digest,
		ContextVersion: session.ContextVersion,
		IssuedAt:       r.now,
		ExpiresAt:      r.now.Add(r.cfg.GrantWindow),
		State:          GrantPending,
	}
	r.grants[grant.ID] = &grant
	r.grantOrder = append(r.grantOrder, grant.ID)
	return grant, nil
}

// UseGrant consumes one pending grant for the described action.
func (r *StepUpGrantRegistry) UseGrant(sessionID, category, targetID string) (GrantUse, error) {
	sessionID = strings.TrimSpace(sessionID)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()

	session, ok := r.sessions[sessionID]
	if !ok {
		return GrantUse{}, ErrSessionNotFound
	}
	target, err := describeAction(category, targetID)
	if err != nil {
		return GrantUse{}, err
	}

	var candidateID string
	var terminalErr error
	var expiredMatch bool
	pending := 0

	for _, grantID := range r.grantOrder {
		grant := r.grants[grantID]
		if grant.SessionID != sessionID {
			continue
		}
		if grant.State == GrantPending {
			pending++
		}
		if grant.Digest != target.Digest {
			continue
		}

		switch grant.State {
		case GrantPending:
			if grant.ContextVersion != session.ContextVersion {
				// A pending grant from another context must never validate.
				grant.State = GrantRevoked
				grant.RevokedAt = r.now
				if terminalErr == nil {
					terminalErr = ErrGrantRevoked
				}
				continue
			}
			if !r.now.Before(grant.ExpiresAt) {
				grant.State = GrantExpired
				grant.ExpiredAt = r.now
				expiredMatch = true
				continue
			}
			if candidateID == "" {
				candidateID = grantID
			}
		case GrantUsed:
			if terminalErr == nil {
				terminalErr = ErrGrantUsed
			}
		case GrantRevoked:
			if terminalErr == nil {
				terminalErr = ErrGrantRevoked
			}
		case GrantExpired:
			if terminalErr == nil {
				terminalErr = ErrGrantExpired
			}
		}
	}

	if candidateID != "" {
		grant := r.grants[candidateID]
		grant.State = GrantUsed
		grant.UsedAt = r.now
		return GrantUse{
			GrantID:   grant.ID,
			SessionID: grant.SessionID,
			Category:  grant.Category,
			TargetID:  grant.TargetID,
			UsedAt:    grant.UsedAt,
		}, nil
	}
	if expiredMatch {
		return GrantUse{}, ErrGrantExpired
	}
	if terminalErr != nil {
		return GrantUse{}, terminalErr
	}
	if pending > 0 {
		return GrantUse{}, ErrDigestMismatch
	}
	return GrantUse{}, ErrGrantNotFound
}

// RevokeGrant retires one grant and keeps it as a terminal record.
func (r *StepUpGrantRegistry) RevokeGrant(grantID string) (Grant, error) {
	grantID = strings.TrimSpace(grantID)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()

	grant, ok := r.grants[grantID]
	if !ok {
		return Grant{}, ErrGrantNotFound
	}
	switch grant.State {
	case GrantRevoked:
		return *grant, nil
	case GrantUsed, GrantExpired:
		return Grant{}, ErrGrantState
	case GrantPending:
		if !r.now.Before(grant.ExpiresAt) {
			grant.State = GrantExpired
			grant.ExpiredAt = r.now
			return Grant{}, ErrGrantState
		}
		grant.State = GrantRevoked
		grant.RevokedAt = r.now
		return *grant, nil
	default:
		return Grant{}, ErrGrantState
	}
}

// RevokeSessionGrants retires every pending grant of one session.
func (r *StepUpGrantRegistry) RevokeSessionGrants(sessionID string) ([]Grant, error) {
	sessionID = strings.TrimSpace(sessionID)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()

	if _, ok := r.sessions[sessionID]; !ok {
		return nil, ErrSessionNotFound
	}

	revoked := make([]Grant, 0)
	for _, grantID := range r.grantOrder {
		grant := r.grants[grantID]
		if grant.SessionID != sessionID || grant.State != GrantPending {
			continue
		}
		grant.State = GrantRevoked
		grant.RevokedAt = r.now
		revoked = append(revoked, *grant)
	}
	sort.Slice(revoked, func(i, j int) bool {
		return revoked[i].ID < revoked[j].ID
	})
	return revoked, nil
}

// GrantStateOf returns one grant record.
func (r *StepUpGrantRegistry) GrantStateOf(grantID string) (Grant, bool) {
	grantID = strings.TrimSpace(grantID)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()

	grant, ok := r.grants[grantID]
	if !ok {
		return Grant{}, false
	}
	return *grant, true
}

// SweepExpired marks pending grants past their window as expired.
func (r *StepUpGrantRegistry) SweepExpired() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()

	expired := 0
	for _, grantID := range r.grantOrder {
		grant := r.grants[grantID]
		if grant.State != GrantPending || r.now.Before(grant.ExpiresAt) {
			continue
		}
		grant.State = GrantExpired
		grant.ExpiredAt = r.now
		expired++
	}
	return expired
}

// UnusedGrants lists pending grants of one user.
func (r *StepUpGrantRegistry) UnusedGrants(userID string) []Grant {
	userID = strings.TrimSpace(userID)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()

	unused := make([]Grant, 0)
	for _, grantID := range r.grantOrder {
		grant := r.grants[grantID]
		if grant.UserID == userID && grant.State == GrantPending {
			unused = append(unused, *grant)
		}
	}
	sort.Slice(unused, func(i, j int) bool {
		return unused[i].ID < unused[j].ID
	})
	return unused
}

// Snapshot exports sessions, grants and the logical clock.
func (r *StepUpGrantRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()

	sessions := make([]Session, 0, len(r.sessions))
	for _, session := range r.sessions {
		sessions = append(sessions, *session)
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].ID < sessions[j].ID
	})

	grants := make([]Grant, 0, len(r.grantOrder))
	for _, grantID := range r.grantOrder {
		grants = append(grants, *r.grants[grantID])
	}

	now := r.now
	snapshot := registrySnapshot{
		Version:      snapshotVersion,
		Now:          &now,
		Sessions:     sessions,
		Grants:       grants,
		NextSequence: r.nextGrantSeq,
	}
	return json.Marshal(snapshot)
}

func parseGrantSequence(grantID string) (uint64, bool) {
	if !strings.HasPrefix(grantID, grantIDPrefix) {
		return 0, false
	}
	sequence, err := strconv.ParseUint(strings.TrimPrefix(grantID, grantIDPrefix), 10, 64)
	if err != nil {
		return 0, false
	}
	return sequence, true
}

func validGrantState(state string) bool {
	switch state {
	case GrantPending, GrantUsed, GrantRevoked, GrantExpired:
		return true
	default:
		return false
	}
}

func (g Grant) hasOnlyTimestamps(used, revoked, expired bool) bool {
	return (g.UsedAt.IsZero() || used) &&
		(g.RevokedAt.IsZero() || revoked) &&
		(g.ExpiredAt.IsZero() || expired)
}

// Restore loads a snapshot atomically.
func (r *StepUpGrantRegistry) Restore(data []byte) error {
	var snapshot registrySnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.Now == nil {
		return ErrBadSnapshot
	}

	sessions := make(map[string]*Session, len(snapshot.Sessions))
	for i := range snapshot.Sessions {
		session := snapshot.Sessions[i]
		if session.ID == "" || session.ID != strings.TrimSpace(session.ID) {
			return ErrBadSnapshot
		}
		if _, exists := sessions[session.ID]; exists {
			return ErrBadSnapshot
		}
		if session.UserID == "" || session.UserID != strings.TrimSpace(session.UserID) {
			return ErrBadSnapshot
		}
		if session.Strength < 0 || session.ContextVersion == 0 {
			return ErrBadSnapshot
		}
		sessions[session.ID] = &session
	}

	grants := make(map[string]*Grant, len(snapshot.Grants))
	grantOrder := make([]string, 0, len(snapshot.Grants))
	for i := range snapshot.Grants {
		grant := snapshot.Grants[i]
		if grant.ID == "" || grant.ID != strings.TrimSpace(grant.ID) {
			return ErrBadSnapshot
		}
		if _, exists := grants[grant.ID]; exists {
			return ErrBadSnapshot
		}
		session, exists := sessions[grant.SessionID]
		if !exists || grant.UserID != session.UserID {
			return ErrBadSnapshot
		}
		if grant.Category == "" || grant.Category != strings.TrimSpace(grant.Category) {
			return ErrBadSnapshot
		}
		if grant.TargetID == "" || grant.TargetID != strings.TrimSpace(grant.TargetID) {
			return ErrBadSnapshot
		}
		target, err := describeAction(grant.Category, grant.TargetID)
		if err != nil || grant.Digest != target.Digest {
			return ErrBadSnapshot
		}
		if !validGrantState(grant.State) {
			return ErrBadSnapshot
		}
		if grant.ContextVersion == 0 || grant.ContextVersion > session.ContextVersion {
			return ErrBadSnapshot
		}
		if grant.State == GrantPending && grant.ContextVersion != session.ContextVersion {
			return ErrBadSnapshot
		}
		switch grant.State {
		case GrantPending:
			if !grant.hasOnlyTimestamps(false, false, false) {
				return ErrBadSnapshot
			}
		case GrantUsed:
			if !grant.hasOnlyTimestamps(true, false, false) {
				return ErrBadSnapshot
			}
		case GrantRevoked:
			if !grant.hasOnlyTimestamps(false, true, false) {
				return ErrBadSnapshot
			}
		case GrantExpired:
			if !grant.hasOnlyTimestamps(false, false, true) {
				return ErrBadSnapshot
			}
		}

		grants[grant.ID] = &grant
		grantOrder = append(grantOrder, grant.ID)
	}

	nextSequence := snapshot.NextSequence
	if nextSequence == 0 {
		nextSequence = 1
	}
	for _, grantID := range grantOrder {
		if sequence, ok := parseGrantSequence(grantID); ok && sequence >= nextSequence {
			nextSequence = sequence + 1
		}
	}

	now := *snapshot.Now
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
	r.sessions = sessions
	r.grants = grants
	r.grantOrder = grantOrder
	r.nextGrantSeq = nextSequence
	return nil
}
