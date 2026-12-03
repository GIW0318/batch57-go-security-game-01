package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the trust overlap module.
var (
	ErrInvalidAnchor   = errors.New("invalid trust anchor")
	ErrAnchorExists    = errors.New("trust anchor already registered")
	ErrAnchorNotFound  = errors.New("trust anchor not found")
	ErrAnchorState     = errors.New("trust anchor state conflict")
	ErrAnchorInUse     = errors.New("trust anchor still referenced by sessions")
	ErrAnchorLimit     = errors.New("trust anchor limit reached")
	ErrInvalidPeer     = errors.New("invalid peer handshake")
	ErrCertExpired     = errors.New("peer certificate expired")
	ErrBindingLimit    = errors.New("peer binding limit reached")
	ErrBindingNotFound = errors.New("peer binding not found")
	ErrInvalidSession  = errors.New("invalid session")
	ErrSessionExists   = errors.New("session already established")
	ErrSessionDenied   = errors.New("handshake decision is not allowed")
	ErrSessionNotFound = errors.New("session not found")
	ErrBadSnapshot     = errors.New("malformed trust snapshot")
)

// Anchor states.
const (
	AnchorPending  = "pending"
	AnchorEnabled  = "enabled"
	AnchorDraining = "draining"
	AnchorRetired  = "retired"
)

// Session states.
const (
	SessionEstablished = "established"
	SessionClosed      = "closed"
)

// Handshake reason codes.
const (
	ReasonAccepted        = "accepted"
	ReasonAnchorPending   = "anchor_pending"
	ReasonAnchorDraining  = "anchor_draining"
	ReasonAnchorRetired   = "anchor_retired"
	ReasonBindingConflict = "binding_conflict"
)

const snapshotVersion = 1

// OverlapConfig carries the hard limits and the binding retention window.
type OverlapConfig struct {
	MaxAnchors       int
	MaxBindings      int
	BindingRetention time.Duration
}

// TrustAnchor describes one generation of a trust anchor.
type TrustAnchor struct {
	ID          string
	Generation  int
	Fingerprint string
}

// AnchorState is the visible state of one trust anchor.
type AnchorState struct {
	ID          string
	Generation  int
	Fingerprint string
	State       string
	RetiredAt   time.Time
}

// PeerHandshake is one incoming peer certificate presentation.
type PeerHandshake struct {
	Identity    string
	Fingerprint string
	IssuedAt    time.Time
	NotAfter    time.Time
	AnchorID    string
}

// HandshakeDecision is the outcome of one handshake evaluation.
type HandshakeDecision struct {
	Allowed     bool
	Identity    string
	AnchorID    string
	Generation  int
	Fingerprint string
	ReasonCode  string
}

// PeerBinding is the single current certificate binding of one identity.
type PeerBinding struct {
	Identity     string
	Fingerprint  string
	AnchorID     string
	Generation   int
	CertIssuedAt time.Time
	BoundAt      time.Time
	LastSeenAt   time.Time
}

// SessionState is one established or closed session.
type SessionState struct {
	ID            string
	Identity      string
	AnchorID      string
	Generation    int
	State         string
	EstablishedAt time.Time
	ClosedAt      time.Time
}

type snapshotEnvelope struct {
	Version  int                     `json:"version"`
	Anchors  map[string]AnchorState  `json:"anchors"`
	Bindings map[string]PeerBinding  `json:"bindings"`
	Sessions map[string]SessionState `json:"sessions"`
}

// MtlsTrustOverlap owns trust anchor generations, peer bindings and sessions
// during the anchor overlap period.
type MtlsTrustOverlap struct {
	cfg      OverlapConfig
	now      time.Time
	mu       sync.Mutex
	anchors  map[string]AnchorState
	bindings map[string]PeerBinding
	sessions map[string]SessionState
}

// NewMtlsTrustOverlap builds an empty module with the given limits.
func NewMtlsTrustOverlap(cfg OverlapConfig) *MtlsTrustOverlap {
	return &MtlsTrustOverlap{
		cfg:      cfg,
		anchors:  make(map[string]AnchorState),
		bindings: make(map[string]PeerBinding),
		sessions: make(map[string]SessionState),
	}
}

// Config returns the limits the module was built with.
func (m *MtlsTrustOverlap) Config() OverlapConfig {
	return m.cfg
}

// SetNow moves the module clock used for expiry, retention and timestamps.
func (m *MtlsTrustOverlap) SetNow(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

func (m *MtlsTrustOverlap) currentTimeLocked() time.Time {
	if m.now.IsZero() {
		return time.Now().UTC()
	}
	return m.now
}

func validIdentifier(value string) bool {
	return strings.TrimSpace(value) != ""
}

func anchorDecision(allowed bool, reason string, attempt PeerHandshake, anchor AnchorState) HandshakeDecision {
	return HandshakeDecision{
		Allowed:     allowed,
		Identity:    attempt.Identity,
		AnchorID:    anchor.ID,
		Generation:  anchor.Generation,
		Fingerprint: attempt.Fingerprint,
		ReasonCode:  reason,
	}
}

func anchorDenialReason(state string) (string, bool) {
	switch state {
	case AnchorPending:
		return ReasonAnchorPending, true
	case AnchorDraining:
		return ReasonAnchorDraining, true
	case AnchorRetired:
		return ReasonAnchorRetired, true
	default:
		return "", false
	}
}

// RegisterAnchor adds one trust anchor in the pending state.
func (m *MtlsTrustOverlap) RegisterAnchor(anchor TrustAnchor) (AnchorState, error) {
	if !validIdentifier(anchor.ID) || anchor.Generation <= 0 || !validIdentifier(anchor.Fingerprint) {
		return AnchorState{}, ErrInvalidAnchor
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.anchors[anchor.ID]; exists {
		return AnchorState{}, ErrAnchorExists
	}
	if len(m.anchors) >= m.cfg.MaxAnchors {
		return AnchorState{}, ErrAnchorLimit
	}

	state := AnchorState{
		ID:          anchor.ID,
		Generation:  anchor.Generation,
		Fingerprint: anchor.Fingerprint,
		State:       AnchorPending,
	}
	m.anchors[anchor.ID] = state
	return state, nil
}

// AnchorStateOf returns one trust anchor record.
func (m *MtlsTrustOverlap) AnchorStateOf(anchorID string) (AnchorState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.anchors[anchorID]
	return state, ok
}

// EnableAnchor brings a pending anchor into service.
func (m *MtlsTrustOverlap) EnableAnchor(anchorID string) (AnchorState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	anchor, ok := m.anchors[anchorID]
	if !ok {
		return AnchorState{}, ErrAnchorNotFound
	}

	switch anchor.State {
	case AnchorPending:
		anchor.State = AnchorEnabled
		m.anchors[anchorID] = anchor
		return anchor, nil
	case AnchorEnabled:
		return anchor, nil
	default:
		return AnchorState{}, ErrAnchorState
	}
}

// DrainAnchor stops new handshakes while keeping established sessions.
func (m *MtlsTrustOverlap) DrainAnchor(anchorID string) (AnchorState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	anchor, ok := m.anchors[anchorID]
	if !ok {
		return AnchorState{}, ErrAnchorNotFound
	}

	switch anchor.State {
	case AnchorEnabled:
		anchor.State = AnchorDraining
		m.anchors[anchorID] = anchor
		return anchor, nil
	case AnchorDraining:
		return anchor, nil
	default:
		return AnchorState{}, ErrAnchorState
	}
}

func (m *MtlsTrustOverlap) hasEstablishedSessionLocked(anchorID string) bool {
	for _, session := range m.sessions {
		if session.AnchorID == anchorID && session.State == SessionEstablished {
			return true
		}
	}
	return false
}

// RetireAnchor retires a drained anchor that no session references.
func (m *MtlsTrustOverlap) RetireAnchor(anchorID string) (AnchorState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	anchor, ok := m.anchors[anchorID]
	if !ok {
		return AnchorState{}, ErrAnchorNotFound
	}

	if anchor.State != AnchorDraining {
		return AnchorState{}, ErrAnchorState
	}
	if m.hasEstablishedSessionLocked(anchorID) {
		return anchor, ErrAnchorInUse
	}

	anchor.State = AnchorRetired
	anchor.RetiredAt = m.currentTimeLocked()
	m.anchors[anchorID] = anchor
	return anchor, nil
}

func certificateReplacesCurrent(attempt PeerHandshake, current PeerBinding) bool {
	if attempt.IssuedAt.After(current.CertIssuedAt) {
		return true
	}
	if attempt.IssuedAt.Before(current.CertIssuedAt) {
		return false
	}
	return strings.Compare(attempt.Fingerprint, current.Fingerprint) < 0
}

// Handshake evaluates one peer certificate and resolves its binding.
func (m *MtlsTrustOverlap) Handshake(attempt PeerHandshake) (HandshakeDecision, error) {
	if !validIdentifier(attempt.Identity) || !validIdentifier(attempt.Fingerprint) {
		return HandshakeDecision{}, ErrInvalidPeer
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	anchor, ok := m.anchors[attempt.AnchorID]
	if !ok {
		return HandshakeDecision{}, ErrAnchorNotFound
	}

	now := m.currentTimeLocked()
	if !attempt.NotAfter.After(now) {
		return HandshakeDecision{}, ErrCertExpired
	}

	if anchor.State != AnchorEnabled {
		reason, ok := anchorDenialReason(anchor.State)
		if !ok {
			return HandshakeDecision{}, ErrAnchorState
		}
		return anchorDecision(false, reason, attempt, anchor), nil
	}

	current, exists := m.bindings[attempt.Identity]
	if !exists {
		if len(m.bindings) >= m.cfg.MaxBindings {
			return HandshakeDecision{}, ErrBindingLimit
		}
		binding := PeerBinding{
			Identity:     attempt.Identity,
			Fingerprint:  attempt.Fingerprint,
			AnchorID:     anchor.ID,
			Generation:   anchor.Generation,
			CertIssuedAt: attempt.IssuedAt,
			BoundAt:      now,
			LastSeenAt:   now,
		}
		m.bindings[attempt.Identity] = binding
		return anchorDecision(true, ReasonAccepted, attempt, anchor), nil
	}

	if attempt.Fingerprint == current.Fingerprint {
		current.LastSeenAt = now
		m.bindings[attempt.Identity] = current
		return anchorDecision(true, ReasonAccepted, attempt, anchor), nil
	}

	if !certificateReplacesCurrent(attempt, current) {
		return anchorDecision(false, ReasonBindingConflict, attempt, anchor), nil
	}

	binding := PeerBinding{
		Identity:     attempt.Identity,
		Fingerprint:  attempt.Fingerprint,
		AnchorID:     anchor.ID,
		Generation:   anchor.Generation,
		CertIssuedAt: attempt.IssuedAt,
		BoundAt:      now,
		LastSeenAt:   now,
	}
	m.bindings[attempt.Identity] = binding
	return anchorDecision(true, ReasonAccepted, attempt, anchor), nil
}

// BindingOf returns the current binding of one peer identity.
func (m *MtlsTrustOverlap) BindingOf(identity string) (PeerBinding, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	binding, ok := m.bindings[identity]
	return binding, ok
}

// BindingCount returns the number of current peer bindings.
func (m *MtlsTrustOverlap) BindingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.bindings)
}

// RevokeBinding removes the current binding of one peer identity.
func (m *MtlsTrustOverlap) RevokeBinding(identity string) (PeerBinding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	binding, ok := m.bindings[identity]
	if !ok {
		return PeerBinding{}, ErrBindingNotFound
	}
	delete(m.bindings, identity)
	return binding, nil
}

// EstablishSession opens one session from an allowed handshake decision.
func (m *MtlsTrustOverlap) EstablishSession(sessionID string, decision HandshakeDecision) (SessionState, error) {
	if !decision.Allowed {
		return SessionState{}, ErrSessionDenied
	}
	if !validIdentifier(sessionID) || !validIdentifier(decision.Identity) {
		return SessionState{}, ErrInvalidSession
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.sessions[sessionID]; exists {
		return SessionState{}, ErrSessionExists
	}

	session := SessionState{
		ID:            sessionID,
		Identity:      decision.Identity,
		AnchorID:      decision.AnchorID,
		Generation:    decision.Generation,
		State:         SessionEstablished,
		EstablishedAt: m.currentTimeLocked(),
	}
	m.sessions[sessionID] = session
	return session, nil
}

// CloseSession closes one established session; closing twice is idempotent.
func (m *MtlsTrustOverlap) CloseSession(sessionID string) (SessionState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	session, ok := m.sessions[sessionID]
	if !ok {
		return SessionState{}, ErrSessionNotFound
	}
	if session.State == SessionClosed {
		return session, nil
	}

	session.State = SessionClosed
	session.ClosedAt = m.currentTimeLocked()
	m.sessions[sessionID] = session
	return session, nil
}

// SessionsForAnchor lists every session that references one anchor.
func (m *MtlsTrustOverlap) SessionsForAnchor(anchorID string) []SessionState {
	m.mu.Lock()
	defer m.mu.Unlock()

	sessions := make([]SessionState, 0)
	for _, session := range m.sessions {
		if session.AnchorID == anchorID {
			sessions = append(sessions, session)
		}
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		if sessions[i].EstablishedAt.Equal(sessions[j].EstablishedAt) {
			return sessions[i].ID < sessions[j].ID
		}
		return sessions[i].EstablishedAt.Before(sessions[j].EstablishedAt)
	})
	return sessions
}

// SweepBindings drops bindings that stayed offline past the retention window.
func (m *MtlsTrustOverlap) SweepBindings() int {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.currentTimeLocked()
	removed := 0
	for identity, binding := range m.bindings {
		if now.Sub(binding.LastSeenAt) > m.cfg.BindingRetention {
			delete(m.bindings, identity)
			removed++
		}
	}
	return removed
}

func validateSnapshot(snapshot *snapshotEnvelope) error {
	if snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version", ErrBadSnapshot)
	}

	for anchorID, anchor := range snapshot.Anchors {
		if anchor.ID != anchorID || !validIdentifier(anchor.ID) || anchor.Generation <= 0 || !validIdentifier(anchor.Fingerprint) {
			return fmt.Errorf("%w: invalid anchor %q", ErrBadSnapshot, anchorID)
		}
		switch anchor.State {
		case AnchorPending, AnchorEnabled, AnchorDraining, AnchorRetired:
		default:
			return fmt.Errorf("%w: invalid anchor state %q", ErrBadSnapshot, anchor.State)
		}
	}

	for identity, binding := range snapshot.Bindings {
		if binding.Identity != identity || !validIdentifier(binding.Identity) || !validIdentifier(binding.Fingerprint) || !validIdentifier(binding.AnchorID) {
			return fmt.Errorf("%w: invalid binding %q", ErrBadSnapshot, identity)
		}
	}

	for sessionID, session := range snapshot.Sessions {
		if session.ID != sessionID || !validIdentifier(session.ID) || !validIdentifier(session.Identity) || !validIdentifier(session.AnchorID) {
			return fmt.Errorf("%w: invalid session %q", ErrBadSnapshot, sessionID)
		}
		if session.State != SessionEstablished && session.State != SessionClosed {
			return fmt.Errorf("%w: invalid session state %q", ErrBadSnapshot, session.State)
		}
	}

	return nil
}

// Snapshot exports anchors, bindings and sessions.
func (m *MtlsTrustOverlap) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot := snapshotEnvelope{
		Version:  snapshotVersion,
		Anchors:  make(map[string]AnchorState, len(m.anchors)),
		Bindings: make(map[string]PeerBinding, len(m.bindings)),
		Sessions: make(map[string]SessionState, len(m.sessions)),
	}
	for id, anchor := range m.anchors {
		snapshot.Anchors[id] = anchor
	}
	for id, binding := range m.bindings {
		snapshot.Bindings[id] = binding
	}
	for id, session := range m.sessions {
		snapshot.Sessions[id] = session
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole module state from a snapshot.
func (m *MtlsTrustOverlap) Restore(data []byte) error {
	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return err
	}

	if snapshot.Anchors == nil {
		snapshot.Anchors = make(map[string]AnchorState)
	}
	if snapshot.Bindings == nil {
		snapshot.Bindings = make(map[string]PeerBinding)
	}
	if snapshot.Sessions == nil {
		snapshot.Sessions = make(map[string]SessionState)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.anchors = snapshot.Anchors
	m.bindings = snapshot.Bindings
	m.sessions = snapshot.Sessions
	return nil
}
