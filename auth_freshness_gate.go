package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

var (
	ErrInvalidRule     = errors.New("invalid operation age rule")
	ErrRuleExists      = errors.New("operation age rule already registered")
	ErrRuleLimit       = errors.New("operation age rule limit reached")
	ErrInvalidSession  = errors.New("invalid auth session")
	ErrSessionExists   = errors.New("auth session already registered")
	ErrSessionNotFound = errors.New("auth session not found")
	ErrSessionRevoked  = errors.New("auth session revoked")
	ErrSessionLimit    = errors.New("auth session limit reached")
	ErrInvalidStrength = errors.New("invalid auth strength")
	ErrFutureAuth      = errors.New("auth time beyond tolerance")
	ErrReauthInFlight  = errors.New("reauth already in flight")
	ErrReauthLimit     = errors.New("reauth attempt limit reached")
	ErrReauthNotFound  = errors.New("reauth ticket not found")
	ErrBadSnapshot     = errors.New("malformed freshness snapshot")
)

// Freshness states.
const (
	FreshnessFresh   = "fresh"
	FreshnessAging   = "aging"
	FreshnessExpired = "expired"
	FreshnessReauth  = "reauth_in_progress"
	FreshnessRevoked = "revoked"
)

// Verdict reasons.
const (
	ReasonExpired          = "auth_age_exceeded"
	ReasonStrength         = "insufficient_strength"
	ReasonReauthInProgress = "reauth_in_progress"
	ReasonNoRule           = "no_rule_strictest"
	ReasonFutureAuth       = "future_auth"
)

// Reauth ticket states.
const (
	TicketPending = "pending"
	TicketDone    = "done"
	TicketFailed  = "failed"
)

// FreshnessConfig carries the hard limits of the freshness gate.
type FreshnessConfig struct {
	MaxSessions       int
	MaxRules          int
	ReauthSkew        time.Duration
	MaxReauthAttempts int
	MaxReauthExtend   time.Duration
	MaxSessionAge     time.Duration
}

// OperationAgeRule is the freshness requirement of one operation category.
type OperationAgeRule struct {
	Category    string
	MaxAge      time.Duration
	MinStrength int
}

// AuthRecord is the authentication bookkeeping of one session.
type AuthRecord struct {
	SessionID   string
	UserID      string
	AuthAt      time.Time
	Strength    int
	ReauthCount int
	Attempts    int
	Revoked     bool
}

// FreshnessVerdict is the freshness decision of one operation.
type FreshnessVerdict struct {
	SessionID  string
	Category   string
	Fresh      bool
	State      string
	AuthAge    time.Duration
	Deadline   time.Time
	NeedReauth bool
	Reason     string
}

// ReauthTicket is one in-flight reauthentication.
type ReauthTicket struct {
	ID        string
	SessionID string
	OpenedAt  time.Time
	State     string
}

// AuthFreshnessGate owns the operation age rules, the session auth stamps and
// the in-flight reauthentication tickets.
type AuthFreshnessGate struct {
	cfg FreshnessConfig
	mu  sync.Mutex

	rules       map[string]OperationAgeRule
	sessions    map[string]AuthRecord
	tickets     map[string]ReauthTicket
	ticketOwner map[string]string
	seq         map[string]int
}

// NewAuthFreshnessGate builds an empty gate with the given limits.
func NewAuthFreshnessGate(cfg FreshnessConfig) *AuthFreshnessGate {
	return &AuthFreshnessGate{
		cfg:         cfg,
		rules:       make(map[string]OperationAgeRule),
		sessions:    make(map[string]AuthRecord),
		tickets:     make(map[string]ReauthTicket),
		ticketOwner: make(map[string]string),
		seq:         make(map[string]int),
	}
}

// Config returns the limits the gate was built with.
func (g *AuthFreshnessGate) Config() FreshnessConfig {
	return g.cfg
}

// RegisterRule adds one operation age rule.
func (g *AuthFreshnessGate) RegisterRule(rule OperationAgeRule) (OperationAgeRule, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if rule.Category == "" || rule.MaxAge <= 0 || rule.MinStrength < 1 || rule.MinStrength > 3 {
		return OperationAgeRule{}, ErrInvalidRule
	}
	if _, exists := g.rules[rule.Category]; exists {
		return OperationAgeRule{}, ErrRuleExists
	}
	if g.cfg.MaxRules > 0 && len(g.rules) >= g.cfg.MaxRules {
		return OperationAgeRule{}, ErrRuleLimit
	}
	g.rules[rule.Category] = rule
	return rule, nil
}

// Rule returns one registered operation age rule.
func (g *AuthFreshnessGate) Rule(category string) (OperationAgeRule, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rule, ok := g.rules[category]
	return rule, ok
}

// RegisterSession records the authentication stamp of one session.
func (g *AuthFreshnessGate) RegisterSession(sessionID, userID string, authAt time.Time, strength int) (AuthRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if sessionID == "" || userID == "" || authAt.IsZero() || strength < 1 || strength > 3 {
		return AuthRecord{}, ErrInvalidSession
	}
	if _, exists := g.sessions[sessionID]; exists {
		return AuthRecord{}, ErrSessionExists
	}
	if g.cfg.MaxSessions > 0 && len(g.sessions) >= g.cfg.MaxSessions {
		return AuthRecord{}, ErrSessionLimit
	}
	record := AuthRecord{
		SessionID: sessionID,
		UserID:    userID,
		AuthAt:    authAt,
		Strength:  strength,
	}
	g.sessions[sessionID] = record
	return record, nil
}

// Session returns one session record.
func (g *AuthFreshnessGate) Session(sessionID string) (AuthRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.sessions[sessionID]
	return record, ok
}

// Check decides whether one session is fresh enough for an operation.
func (g *AuthFreshnessGate) Check(sessionID, category string, now time.Time) (FreshnessVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.sessions[sessionID]
	if !ok {
		return FreshnessVerdict{}, ErrSessionNotFound
	}

	verdict := FreshnessVerdict{SessionID: sessionID, Category: category}

	if record.Revoked {
		verdict.Fresh = false
		verdict.State = FreshnessRevoked
		verdict.NeedReauth = true
		return verdict, ErrSessionRevoked
	}

	if _, inFlight := g.ticketOwner[sessionID]; inFlight {
		verdict.Fresh = false
		verdict.State = FreshnessReauth
		verdict.NeedReauth = true
		verdict.Reason = ReasonReauthInProgress
		return verdict, nil
	}

	rule, ruleOK := g.rules[category]
	if !ruleOK {
		rule = OperationAgeRule{Category: category, MaxAge: 0, MinStrength: 3}
	}
	verdict.Deadline = record.AuthAt.Add(rule.MaxAge)

	effectiveAt := record.AuthAt
	if record.AuthAt.After(now) {
		if record.AuthAt.Sub(now) > g.cfg.ReauthSkew {
			verdict.Fresh = false
			verdict.State = FreshnessExpired
			verdict.NeedReauth = true
			verdict.Reason = ReasonFutureAuth
			verdict.AuthAge = 0
			return verdict, ErrFutureAuth
		}
		effectiveAt = now
	}

	age := now.Sub(effectiveAt)
	if age < 0 {
		age = 0
	}
	verdict.AuthAge = age

	switch {
	case age > rule.MaxAge:
		verdict.Fresh = false
		verdict.State = FreshnessExpired
		verdict.NeedReauth = true
		verdict.Reason = ReasonExpired
	case age > (rule.MaxAge*3)/4:
		verdict.Fresh = true
		verdict.State = FreshnessAging
	default:
		verdict.Fresh = true
		verdict.State = FreshnessFresh
	}

	if record.Strength < rule.MinStrength {
		verdict.Fresh = false
		verdict.NeedReauth = true
		verdict.Reason = ReasonStrength
		if verdict.State == FreshnessFresh || verdict.State == FreshnessAging {
			verdict.State = FreshnessAging
		}
	}

	return verdict, nil
}

// BeginReauth opens one reauthentication ticket.
func (g *AuthFreshnessGate) BeginReauth(sessionID string, now time.Time) (ReauthTicket, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.sessions[sessionID]
	if !ok {
		return ReauthTicket{}, ErrSessionNotFound
	}
	if record.Revoked {
		return ReauthTicket{}, ErrSessionRevoked
	}
	if _, inFlight := g.ticketOwner[sessionID]; inFlight {
		return ReauthTicket{}, ErrReauthInFlight
	}
	if g.cfg.MaxReauthAttempts > 0 && record.Attempts >= g.cfg.MaxReauthAttempts {
		return ReauthTicket{}, ErrReauthLimit
	}

	g.seq[sessionID]++
	sequence := g.seq[sessionID]
	ticket := ReauthTicket{
		ID:        ticketID(sessionID, sequence),
		SessionID: sessionID,
		OpenedAt:  now,
		State:     TicketPending,
	}
	g.tickets[ticket.ID] = ticket
	g.ticketOwner[sessionID] = ticket.ID

	record.Attempts++
	g.sessions[sessionID] = record

	return ticket, nil
}

// CompleteReauth finishes one reauthentication and refreshes the auth stamp.
func (g *AuthFreshnessGate) CompleteReauth(ticketID string, now time.Time, strength int) (AuthRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ticket, ok := g.tickets[ticketID]
	if !ok || ticket.State != TicketPending {
		return AuthRecord{}, ErrReauthNotFound
	}
	if strength < 1 || strength > 3 {
		return AuthRecord{}, ErrInvalidStrength
	}

	record := g.sessions[ticket.SessionID]
	oldAuthAt := record.AuthAt
	upper := oldAuthAt.Add(g.cfg.MaxReauthExtend)
	newAuthAt := medianTime(now, oldAuthAt, upper)

	record.AuthAt = newAuthAt
	record.Strength = strength
	record.ReauthCount++
	g.sessions[ticket.SessionID] = record

	ticket.State = TicketDone
	g.tickets[ticketID] = ticket
	delete(g.ticketOwner, ticket.SessionID)

	return record, nil
}

// FailReauth finishes one reauthentication without refreshing the auth stamp.
func (g *AuthFreshnessGate) FailReauth(ticketID string, now time.Time) (AuthRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ticket, ok := g.tickets[ticketID]
	if !ok || ticket.State != TicketPending {
		return AuthRecord{}, ErrReauthNotFound
	}

	ticket.State = TicketFailed
	g.tickets[ticketID] = ticket
	delete(g.ticketOwner, ticket.SessionID)

	return g.sessions[ticket.SessionID], nil
}

// RevokeSession revokes one session.
func (g *AuthFreshnessGate) RevokeSession(sessionID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	if record.Revoked {
		return ErrSessionRevoked
	}
	record.Revoked = true
	g.sessions[sessionID] = record
	return nil
}

// PurgeExpired removes the expired sessions of one user.
func (g *AuthFreshnessGate) PurgeExpired(userID string, now time.Time) []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	var removed []string
	for sessionID, record := range g.sessions {
		if record.UserID != userID {
			continue
		}
		if record.Revoked {
			removed = append(removed, sessionID)
			continue
		}
		if g.cfg.MaxSessionAge > 0 && now.Sub(record.AuthAt) > g.cfg.MaxSessionAge {
			removed = append(removed, sessionID)
		}
	}
	sort.Strings(removed)

	for _, sessionID := range removed {
		delete(g.sessions, sessionID)
		if ticketID, ok := g.ticketOwner[sessionID]; ok {
			delete(g.tickets, ticketID)
			delete(g.ticketOwner, sessionID)
		}
		delete(g.seq, sessionID)
	}

	if removed == nil {
		return []string{}
	}
	return removed
}

// Snapshot exports rules, sessions and pending tickets.
func (g *AuthFreshnessGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := gateSnapshot{
		Rules:    g.rules,
		Sessions: g.sessions,
		Tickets:  g.tickets,
		Owner:    g.ticketOwner,
		Seq:      g.seq,
	}
	return json.Marshal(snap)
}

// Restore loads a snapshot atomically.
func (g *AuthFreshnessGate) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var snap gateSnapshot
	if len(data) == 0 || json.Unmarshal(data, &snap) != nil {
		return ErrBadSnapshot
	}

	rules := make(map[string]OperationAgeRule, len(snap.Rules))
	for category, rule := range snap.Rules {
		if category == "" || category != rule.Category || rule.MaxAge <= 0 ||
			rule.MinStrength < 1 || rule.MinStrength > 3 {
			return ErrBadSnapshot
		}
		rules[category] = rule
	}
	if g.cfg.MaxRules > 0 && len(rules) > g.cfg.MaxRules {
		return ErrBadSnapshot
	}

	sessions := make(map[string]AuthRecord, len(snap.Sessions))
	for sessionID, record := range snap.Sessions {
		if sessionID == "" || sessionID != record.SessionID || record.UserID == "" ||
			record.AuthAt.IsZero() || record.Strength < 1 || record.Strength > 3 ||
			record.ReauthCount < 0 || record.Attempts < 0 {
			return ErrBadSnapshot
		}
		sessions[sessionID] = record
	}
	if g.cfg.MaxSessions > 0 && len(sessions) > g.cfg.MaxSessions {
		return ErrBadSnapshot
	}

	seq := make(map[string]int, len(snap.Seq))
	for sessionID, sequence := range snap.Seq {
		if _, ok := sessions[sessionID]; !ok || sequence <= 0 {
			return ErrBadSnapshot
		}
		seq[sessionID] = sequence
	}

	tickets := make(map[string]ReauthTicket, len(snap.Tickets))
	owner := make(map[string]string, len(snap.Owner))
	for sessionID, ticketID := range snap.Owner {
		record, ok := sessions[sessionID]
		if !ok || record.Revoked {
			return ErrBadSnapshot
		}
		ticket, ok := snap.Tickets[ticketID]
		if !ok || ticket.ID != ticketID || ticket.SessionID != sessionID ||
			ticket.State != TicketPending {
			return ErrBadSnapshot
		}
		if want := ticketRef(sessionID, seq[sessionID]); ticketID != want {
			return ErrBadSnapshot
		}
		tickets[ticketID] = ticket
		owner[sessionID] = ticketID
	}
	for ticketID, ticket := range snap.Tickets {
		if ticket.State != TicketPending {
			continue
		}
		if owner[ticket.SessionID] != ticketID {
			return ErrBadSnapshot
		}
	}

	g.rules = rules
	g.sessions = sessions
	g.tickets = tickets
	g.ticketOwner = owner
	g.seq = seq
	return nil
}

type gateSnapshot struct {
	Rules    map[string]OperationAgeRule `json:"rules"`
	Sessions map[string]AuthRecord       `json:"sessions"`
	Tickets  map[string]ReauthTicket     `json:"tickets"`
	Owner    map[string]string           `json:"owner"`
	Seq      map[string]int              `json:"seq"`
}

func ticketRef(sessionID string, sequence int) string {
	return fmt.Sprintf("%s#%d", sessionID, sequence)
}

func ticketID(sessionID string, sequence int) string {
	return ticketRef(sessionID, sequence)
}

func medianTime(a, b, c time.Time) time.Time {
	lo, hi := a, b
	if lo.After(hi) {
		lo, hi = hi, lo
	}
	if c.Before(lo) {
		return lo
	}
	if c.After(hi) {
		return hi
	}
	return c
}
