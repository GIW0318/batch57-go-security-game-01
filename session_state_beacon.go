package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	ErrInvalidSession = errors.New("invalid session id")
	ErrInvalidCaller  = errors.New("invalid caller id")
	ErrInvalidOrigin  = errors.New("invalid origin")
	ErrInvalidSalt    = errors.New("invalid salt")
	ErrInvalidPoller  = errors.New("invalid poller id")
	ErrInvalidChange  = errors.New("invalid change id")
	ErrBeaconExists   = errors.New("beacon already exists")
	ErrBeaconLimit    = errors.New("beacon limit reached")
	ErrBeaconNotFound = errors.New("beacon not found")
	ErrBeaconInvalid  = errors.New("beacon is invalidated")
	ErrCallerMismatch = errors.New("caller mismatch")
	ErrOriginMismatch = errors.New("origin mismatch")
	ErrPollerLimit    = errors.New("poller limit reached")
	ErrBadSnapshot    = errors.New("malformed beacon snapshot")
)

// Beacon states.
const (
	BeaconDerived     = "derived"
	BeaconRotated     = "rotated"
	BeaconInvalidated = "invalidated"
)

// Poll statuses.
const (
	PollUnchanged = "unchanged"
	PollChanged   = "changed"
	PollInvalid   = "invalid"
)

const beaconSnapshotVersion = 1

// BeaconConfig carries the hard limits of the module.
type BeaconConfig struct {
	MaxBeacons          int
	MaxPollersPerBeacon int
}

// BeaconRecord is one session beacon and its rotation bookkeeping.
type BeaconRecord struct {
	SessionID  string `json:"session_id"`
	CallerID   string `json:"caller_id"`
	Origin     string `json:"origin"`
	Generation uint64 `json:"generation"`
	State      string `json:"state"`
	Pollers    int    `json:"pollers"`
	LastChange string `json:"last_change"`
}

// BeaconValue is one derived session state string.
type BeaconValue struct {
	SessionID  string
	CallerID   string
	Origin     string
	Generation uint64
	Digest     string
}

// PollResult tells one poller what happened since its known generation.
type PollResult struct {
	SessionID  string
	Status     string
	Generation uint64
}

type beacon struct {
	sessionID  string
	callerID   string
	origin     string
	salt       string
	generation uint64
	state      string
	lastChange string
	changes    map[string]struct{}
	pollers    map[pollerKey]struct{}
}

type pollerKey struct {
	id     string
	origin string
}

// SessionStateBeacon owns per-session beacons, salts and poller registrations.
type SessionStateBeacon struct {
	mu           sync.Mutex
	cfg          BeaconConfig
	beacons      map[string]*beacon
	retiredSalts map[string]map[string]struct{}
}

// NewSessionStateBeacon builds an empty module with the given limits.
func NewSessionStateBeacon(cfg BeaconConfig) *SessionStateBeacon {
	return &SessionStateBeacon{
		cfg:          cfg,
		beacons:      make(map[string]*beacon),
		retiredSalts: make(map[string]map[string]struct{}),
	}
}

// Config returns the limits the module was built with.
func (w *SessionStateBeacon) Config() BeaconConfig {
	return w.cfg
}

// OpenBeacon derives a new beacon at generation 1.
func (w *SessionStateBeacon) OpenBeacon(sessionID, callerID, origin, salt string) (BeaconRecord, error) {
	sessionID = strings.TrimSpace(sessionID)
	callerID = strings.TrimSpace(callerID)
	origin = strings.TrimSpace(origin)
	salt = strings.TrimSpace(salt)
	if sessionID == "" {
		return BeaconRecord{}, ErrInvalidSession
	}
	if callerID == "" {
		return BeaconRecord{}, ErrInvalidCaller
	}
	if origin == "" {
		return BeaconRecord{}, ErrInvalidOrigin
	}
	if salt == "" {
		return BeaconRecord{}, ErrInvalidSalt
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.beacons == nil {
		w.beacons = make(map[string]*beacon)
	}
	if w.retiredSalts == nil {
		w.retiredSalts = make(map[string]map[string]struct{})
	}
	if _, ok := w.beacons[sessionID]; ok {
		return BeaconRecord{}, ErrBeaconExists
	}
	if w.cfg.MaxBeacons > 0 && len(w.beacons) >= w.cfg.MaxBeacons {
		return BeaconRecord{}, ErrBeaconLimit
	}
	if salts, ok := w.retiredSalts[sessionID]; ok {
		if _, reused := salts[salt]; reused {
			return BeaconRecord{}, ErrInvalidSalt
		}
	}

	b := &beacon{
		sessionID:  sessionID,
		callerID:   callerID,
		origin:     origin,
		salt:       salt,
		generation: 1,
		state:      BeaconDerived,
		changes:    make(map[string]struct{}),
		pollers:    make(map[pollerKey]struct{}),
	}
	w.beacons[sessionID] = b
	return beaconRecord(b), nil
}

// Advance moves one beacon forward for a new change identifier.
func (w *SessionStateBeacon) Advance(sessionID, changeID string) (BeaconRecord, error) {
	sessionID = strings.TrimSpace(sessionID)
	changeID = strings.TrimSpace(changeID)
	if sessionID == "" {
		return BeaconRecord{}, ErrInvalidSession
	}
	if changeID == "" {
		return BeaconRecord{}, ErrInvalidChange
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	b, ok := w.beacons[sessionID]
	if !ok {
		return BeaconRecord{}, ErrBeaconNotFound
	}
	if b.state == BeaconInvalidated {
		return BeaconRecord{}, ErrBeaconInvalid
	}
	if _, applied := b.changes[changeID]; applied {
		return beaconRecord(b), nil
	}
	b.changes[changeID] = struct{}{}
	b.generation++
	b.state = BeaconRotated
	b.lastChange = changeID
	return beaconRecord(b), nil
}

// RevokeBeacon invalidates one beacon after a logout; repeated calls are idempotent.
func (w *SessionStateBeacon) RevokeBeacon(sessionID string) (BeaconRecord, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return BeaconRecord{}, ErrInvalidSession
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	b, ok := w.beacons[sessionID]
	if !ok {
		return BeaconRecord{}, ErrBeaconNotFound
	}
	if b.state == BeaconInvalidated {
		return beaconRecord(b), nil
	}
	b.generation++
	b.state = BeaconInvalidated
	return beaconRecord(b), nil
}

// Derive returns the state string for the current generation.
func (w *SessionStateBeacon) Derive(sessionID, callerID, origin string) (BeaconValue, error) {
	sessionID = strings.TrimSpace(sessionID)
	callerID = strings.TrimSpace(callerID)
	origin = strings.TrimSpace(origin)
	if sessionID == "" {
		return BeaconValue{}, ErrInvalidSession
	}
	if callerID == "" {
		return BeaconValue{}, ErrInvalidCaller
	}
	if origin == "" {
		return BeaconValue{}, ErrInvalidOrigin
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	b, ok := w.beacons[sessionID]
	if !ok {
		return BeaconValue{}, ErrBeaconNotFound
	}
	if callerID != b.callerID {
		return BeaconValue{}, ErrCallerMismatch
	}
	if origin != b.origin {
		return BeaconValue{}, ErrOriginMismatch
	}
	if b.state == BeaconInvalidated {
		return BeaconValue{}, ErrBeaconInvalid
	}
	return BeaconValue{
		SessionID:  b.sessionID,
		CallerID:   b.callerID,
		Origin:     b.origin,
		Generation: b.generation,
		Digest:     deriveDigest(b),
	}, nil
}

// Poll compares one poller's known generation with the current one.
func (w *SessionStateBeacon) Poll(sessionID, pollerID, origin string, knownGeneration uint64) (PollResult, error) {
	sessionID = strings.TrimSpace(sessionID)
	pollerID = strings.TrimSpace(pollerID)
	origin = strings.TrimSpace(origin)
	if sessionID == "" {
		return PollResult{}, ErrInvalidSession
	}
	if pollerID == "" {
		return PollResult{}, ErrInvalidPoller
	}
	if origin == "" {
		return PollResult{}, ErrInvalidOrigin
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	b, ok := w.beacons[sessionID]
	if !ok {
		return PollResult{}, ErrBeaconNotFound
	}
	if origin != b.origin {
		return PollResult{}, ErrOriginMismatch
	}

	key := pollerKey{id: pollerID, origin: origin}
	if _, registered := b.pollers[key]; !registered {
		if w.cfg.MaxPollersPerBeacon > 0 && len(b.pollers) >= w.cfg.MaxPollersPerBeacon {
			return PollResult{}, ErrPollerLimit
		}
		b.pollers[key] = struct{}{}
	}

	result := PollResult{SessionID: b.sessionID, Generation: b.generation}
	switch {
	case b.state == BeaconInvalidated:
		result.Status = PollInvalid
	case knownGeneration == b.generation:
		result.Status = PollUnchanged
	default:
		result.Status = PollChanged
	}
	return result, nil
}

// GenerationOf returns the current generation of one beacon.
func (w *SessionStateBeacon) GenerationOf(sessionID string) (uint64, bool) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return 0, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	b, ok := w.beacons[sessionID]
	if !ok {
		return 0, false
	}
	return b.generation, true
}

// BeaconOf returns one beacon record.
func (w *SessionStateBeacon) BeaconOf(sessionID string) (BeaconRecord, bool) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return BeaconRecord{}, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	b, ok := w.beacons[sessionID]
	if !ok {
		return BeaconRecord{}, false
	}
	return beaconRecord(b), true
}

// SweepInvalid removes invalidated beacons and returns their ids ordered.
func (w *SessionStateBeacon) SweepInvalid() []string {
	w.mu.Lock()
	defer w.mu.Unlock()

	removed := make([]string, 0)
	for sessionID, b := range w.beacons {
		if b.state != BeaconInvalidated {
			continue
		}
		removed = append(removed, sessionID)
		if _, ok := w.retiredSalts[sessionID]; !ok {
			w.retiredSalts[sessionID] = make(map[string]struct{})
		}
		w.retiredSalts[sessionID][b.salt] = struct{}{}
		delete(w.beacons, sessionID)
	}
	sort.Strings(removed)
	return removed
}

type snapshotBeacon struct {
	SessionID  string           `json:"session_id"`
	CallerID   string           `json:"caller_id"`
	Origin     string           `json:"origin"`
	Salt       string           `json:"salt"`
	Generation uint64           `json:"generation"`
	State      string           `json:"state"`
	LastChange string           `json:"last_change,omitempty"`
	Changes    []string         `json:"changes,omitempty"`
	Pollers    []snapshotPoller `json:"pollers,omitempty"`
}

type snapshotPoller struct {
	PollerID string `json:"poller_id"`
	Origin   string `json:"origin"`
}

type snapshotPayload struct {
	Version      int                 `json:"version"`
	Beacons      []snapshotBeacon    `json:"beacons"`
	RetiredSalts map[string][]string `json:"retired_salts,omitempty"`
}

type snapshotEnvelope struct {
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

// Snapshot exports beacons, salts, applied changes and poller registrations.
func (w *SessionStateBeacon) Snapshot() ([]byte, error) {
	w.mu.Lock()
	payload := snapshotPayload{
		Version:      beaconSnapshotVersion,
		Beacons:      make([]snapshotBeacon, 0, len(w.beacons)),
		RetiredSalts: make(map[string][]string, len(w.retiredSalts)),
	}
	for _, b := range w.beacons {
		sb := snapshotBeacon{
			SessionID:  b.sessionID,
			CallerID:   b.callerID,
			Origin:     b.origin,
			Salt:       b.salt,
			Generation: b.generation,
			State:      b.state,
			LastChange: b.lastChange,
			Changes:    make([]string, 0, len(b.changes)),
			Pollers:    make([]snapshotPoller, 0, len(b.pollers)),
		}
		for changeID := range b.changes {
			sb.Changes = append(sb.Changes, changeID)
		}
		sort.Strings(sb.Changes)
		for p := range b.pollers {
			sb.Pollers = append(sb.Pollers, snapshotPoller{PollerID: p.id, Origin: p.origin})
		}
		sort.Slice(sb.Pollers, func(i, j int) bool {
			if sb.Pollers[i].PollerID == sb.Pollers[j].PollerID {
				return sb.Pollers[i].Origin < sb.Pollers[j].Origin
			}
			return sb.Pollers[i].PollerID < sb.Pollers[j].PollerID
		})
		payload.Beacons = append(payload.Beacons, sb)
	}
	sort.Slice(payload.Beacons, func(i, j int) bool {
		return payload.Beacons[i].SessionID < payload.Beacons[j].SessionID
	})
	for sessionID, salts := range w.retiredSalts {
		if len(salts) == 0 {
			continue
		}
		list := make([]string, 0, len(salts))
		for salt := range salts {
			list = append(list, salt)
		}
		sort.Strings(list)
		payload.RetiredSalts[sessionID] = list
	}
	w.mu.Unlock()

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	envelope := snapshotEnvelope{
		Payload:  json.RawMessage(raw),
		Checksum: hex.EncodeToString(sum[:]),
	}
	return json.Marshal(envelope)
}

// Restore loads a snapshot atomically.
func (w *SessionStateBeacon) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if len(envelope.Payload) == 0 || envelope.Checksum == "" {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	want := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(want), []byte(envelope.Checksum)) != 1 {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(envelope.Payload))
	decoder.DisallowUnknownFields()
	var payload snapshotPayload
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != beaconSnapshotVersion {
		return ErrBadSnapshot
	}

	nextBeacons := make(map[string]*beacon, len(payload.Beacons))
	for _, sb := range payload.Beacons {
		if sb.SessionID != strings.TrimSpace(sb.SessionID) ||
			sb.CallerID != strings.TrimSpace(sb.CallerID) ||
			sb.Origin != strings.TrimSpace(sb.Origin) ||
			sb.Salt != strings.TrimSpace(sb.Salt) {
			return ErrBadSnapshot
		}
		if sb.SessionID == "" || sb.CallerID == "" || sb.Origin == "" || sb.Salt == "" {
			return ErrBadSnapshot
		}
		if sb.Generation == 0 {
			return ErrBadSnapshot
		}
		if sb.State != BeaconDerived && sb.State != BeaconRotated && sb.State != BeaconInvalidated {
			return ErrBadSnapshot
		}
		if _, exists := nextBeacons[sb.SessionID]; exists {
			return ErrBadSnapshot
		}

		b := &beacon{
			sessionID:  sb.SessionID,
			callerID:   sb.CallerID,
			origin:     sb.Origin,
			salt:       sb.Salt,
			generation: sb.Generation,
			state:      sb.State,
			lastChange: sb.LastChange,
			changes:    make(map[string]struct{}, len(sb.Changes)),
			pollers:    make(map[pollerKey]struct{}, len(sb.Pollers)),
		}
		for _, changeID := range sb.Changes {
			if changeID != strings.TrimSpace(changeID) || changeID == "" {
				return ErrBadSnapshot
			}
			if _, duplicate := b.changes[changeID]; duplicate {
				return ErrBadSnapshot
			}
			b.changes[changeID] = struct{}{}
		}
		if b.lastChange != "" {
			if _, ok := b.changes[b.lastChange]; !ok {
				return ErrBadSnapshot
			}
		}
		for _, p := range sb.Pollers {
			if p.PollerID != strings.TrimSpace(p.PollerID) ||
				p.Origin != strings.TrimSpace(p.Origin) ||
				p.PollerID == "" || p.Origin == "" {
				return ErrBadSnapshot
			}
			key := pollerKey{id: p.PollerID, origin: p.Origin}
			if _, duplicate := b.pollers[key]; duplicate {
				return ErrBadSnapshot
			}
			b.pollers[key] = struct{}{}
		}
		nextBeacons[sb.SessionID] = b
	}

	nextRetired := make(map[string]map[string]struct{}, len(payload.RetiredSalts))
	for sessionID, salts := range payload.RetiredSalts {
		if sessionID != strings.TrimSpace(sessionID) || sessionID == "" {
			return ErrBadSnapshot
		}
		set := make(map[string]struct{}, len(salts))
		for _, salt := range salts {
			if salt != strings.TrimSpace(salt) || salt == "" {
				return ErrBadSnapshot
			}
			set[salt] = struct{}{}
		}
		if len(set) != 0 {
			nextRetired[sessionID] = set
		}
	}
	w.mu.Lock()
	w.beacons = nextBeacons
	w.retiredSalts = nextRetired
	w.mu.Unlock()
	return nil
}

func beaconRecord(b *beacon) BeaconRecord {
	return BeaconRecord{
		SessionID:  b.sessionID,
		CallerID:   b.callerID,
		Origin:     b.origin,
		Generation: b.generation,
		State:      b.state,
		Pollers:    len(b.pollers),
		LastChange: b.lastChange,
	}
}

func deriveDigest(b *beacon) string {
	value := b.callerID + b.origin + b.sessionID + b.salt + strconv.FormatUint(b.generation, 10)
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
