package task

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidClient    = errors.New("invalid client identity")
	ErrClientExists     = errors.New("client already registered")
	ErrClientNotFound   = errors.New("client not registered")
	ErrInvalidSecret    = errors.New("invalid secret identity")
	ErrInvalidRequest   = errors.New("invalid rotation request")
	ErrSecretState      = errors.New("secret state conflict")
	ErrRotationCooldown = errors.New("rotation cooling down")
	ErrNoFreeSlot       = errors.New("no free secret slot")
	ErrOverlapActive    = errors.New("overlap window still open")
	ErrSecretInUse      = errors.New("secret still in recent use")
	ErrBadSnapshot      = errors.New("malformed rotator snapshot")
)

// Secret states.
const (
	SecretActive   = "active"
	SecretRetiring = "retiring"
	SecretRetired  = "retired"
)

// Authentication reason codes.
const (
	ReasonActive       = "active"
	ReasonOverlap      = "overlap"
	ReasonOverlapEnded = "overlap_ended"
	ReasonRetired      = "retired"
	ReasonSecretAbsent = "not_found"
)

// RotatorConfig carries the timing limits of the rotator.
type RotatorConfig struct {
	OverlapWindow    time.Duration
	RetirementGrace  time.Duration
	RotationCooldown time.Duration
}

// SecretRecord is the summary of one issued client secret.
type SecretRecord struct {
	SecretID     string
	ClientID     string
	State        string
	Slot         int
	Fingerprint  string
	IssuedAt     time.Time
	ActivatedAt  time.Time
	LastUsedAt   time.Time
	RetiredAt    time.Time
	OverlapUntil time.Time
}

// SecretGrant is the one-time plaintext grant of a first issuance or rotation.
type SecretGrant struct {
	ClientID          string
	SecretID          string
	Plaintext         string
	State             string
	OverlapUntil      time.Time
	RotationRequestID string
}

// SecretUseMark records one observed use of a secret.
type SecretUseMark struct {
	ClientID string
	SecretID string
	UsedAt   time.Time
}

// SecretVerdict is the authentication conclusion for one secret.
type SecretVerdict struct {
	ClientID     string
	SecretID     string
	Allowed      bool
	Reason       string
	State        string
	OverlapUntil time.Time
}

// RotationRecord is one completed rotation of a client secret pair.
type RotationRecord struct {
	RequestID    string
	ClientID     string
	NewSecretID  string
	OldSecretID  string
	RotatedAt    time.Time
	OverlapUntil time.Time
}

// ClientRecord is the per-client summary.
type ClientRecord struct {
	ClientID      string
	CreatedAt     time.Time
	SecretCount   int
	ActiveCount   int
	RotationCount int
}

// secretState is the internal ledger entry for one issued secret. Plaintext is
// never stored here; it is delivered once in a SecretGrant and only retained in
// the per-request idempotency ledger so replays return the same grant.
type secretState struct {
	id           string
	clientID     string
	state        string
	slot         int
	fingerprint  string
	issuedAt     time.Time
	activatedAt  time.Time
	lastUsedAt   time.Time
	retiredAt    time.Time
	overlapUntil time.Time
}

// clientState owns the fixed two slots, the full secret ledger (including
// retired secrets), the ordered rotation history and the request-idempotency
// map for one caller.
type clientState struct {
	id        string
	createdAt time.Time
	slots     [2]*secretState
	secrets   map[string]*secretState
	history   []RotationRecord
	requests  map[string]SecretGrant
}

const snapshotFormatVersion = 1

type snapshotPayload struct {
	Version   int              `json:"version"`
	Config    configSnapshot   `json:"config"`
	Now       time.Time        `json:"now"`
	SecretSeq uint64           `json:"secret_seq"`
	Clients   []clientSnapshot `json:"clients"`
}

type configSnapshot struct {
	OverlapWindow    int64 `json:"overlap_window_ns"`
	RetirementGrace  int64 `json:"retirement_grace_ns"`
	RotationCooldown int64 `json:"rotation_cooldown_ns"`
}

type clientSnapshot struct {
	ID        string            `json:"id"`
	CreatedAt time.Time         `json:"created_at"`
	Slots     []*secretSnapshot `json:"slots"`
	Secrets   []secretSnapshot  `json:"secrets"`
	History   []RotationRecord  `json:"history"`
	Requests  []requestSnapshot `json:"requests"`
}

type secretSnapshot struct {
	ID           string    `json:"id"`
	ClientID     string    `json:"client_id"`
	State        string    `json:"state"`
	Slot         int       `json:"slot"`
	Fingerprint  string    `json:"fingerprint"`
	IssuedAt     time.Time `json:"issued_at"`
	ActivatedAt  time.Time `json:"activated_at"`
	LastUsedAt   time.Time `json:"last_used_at"`
	RetiredAt    time.Time `json:"retired_at"`
	OverlapUntil time.Time `json:"overlap_until"`
}

type requestSnapshot struct {
	RequestID string      `json:"request_id"`
	Grant     SecretGrant `json:"grant"`
}

// ClientSecretRotator keeps two secret slots per client, rotates one active
// secret into the other slot and retires the old secret after the overlap
// window and the retirement threshold.
type ClientSecretRotator struct {
	cfg     RotatorConfig
	now     time.Time
	mu      sync.Mutex
	seq     uint64
	clients map[string]*clientState
}

// NewClientSecretRotator builds an empty rotator with the given limits.
func NewClientSecretRotator(cfg RotatorConfig) *ClientSecretRotator {
	return &ClientSecretRotator{
		cfg:     cfg,
		clients: make(map[string]*clientState),
	}
}

// Config returns the timing limits the rotator was built with.
func (r *ClientSecretRotator) Config() RotatorConfig {
	return r.cfg
}

// SetNow moves the logical clock used for windows and thresholds.
func (r *ClientSecretRotator) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// clock returns the current logical time. The caller must hold r.mu.
func (r *ClientSecretRotator) clock() time.Time {
	if r.now.IsZero() {
		return time.Now().UTC()
	}
	return r.now
}

// clientForLocked resolves and normalizes a caller identity. The caller must
// hold r.mu.
func (r *ClientSecretRotator) clientForLocked(clientID string) (*clientState, error) {
	id := strings.TrimSpace(clientID)
	if id == "" {
		return nil, ErrInvalidClient
	}
	client, ok := r.clients[id]
	if !ok {
		return nil, ErrClientNotFound
	}
	return client, nil
}

// nextSecretID assigns the next process-wide monotonic secret identifier. The
// caller must hold r.mu.
func (r *ClientSecretRotator) nextSecretID() string {
	r.seq++
	return fmt.Sprintf("sec-%d", r.seq)
}

func newSecretPlaintext() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return "sk-" + hex.EncodeToString(raw), nil
}

func fingerprintFor(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return "fp-" + hex.EncodeToString(sum[:])
}

func secretRecordOf(clientID string, slot int, secret *secretState) SecretRecord {
	return SecretRecord{
		SecretID:     secret.id,
		ClientID:     clientID,
		State:        secret.state,
		Slot:         slot,
		Fingerprint:  secret.fingerprint,
		IssuedAt:     secret.issuedAt,
		ActivatedAt:  secret.activatedAt,
		LastUsedAt:   secret.lastUsedAt,
		RetiredAt:    secret.retiredAt,
		OverlapUntil: secret.overlapUntil,
	}
}

// clientRecordLocked builds the per-client summary. The caller must hold r.mu.
func (r *ClientSecretRotator) clientRecordLocked(client *clientState) ClientRecord {
	activeCount := 0
	for _, secret := range client.secrets {
		if secret.state == SecretActive {
			activeCount++
		}
	}
	return ClientRecord{
		ClientID:      client.id,
		CreatedAt:     client.createdAt,
		SecretCount:   len(client.secrets),
		ActiveCount:   activeCount,
		RotationCount: len(client.history),
	}
}

// RegisterClient adds one client with two empty secret slots.
func (r *ClientSecretRotator) RegisterClient(clientID string) (ClientRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id := strings.TrimSpace(clientID)
	if id == "" {
		return ClientRecord{}, ErrInvalidClient
	}
	if _, exists := r.clients[id]; exists {
		return ClientRecord{}, ErrClientExists
	}

	client := &clientState{
		id:        id,
		createdAt: r.clock(),
		secrets:   make(map[string]*secretState),
		requests:  make(map[string]SecretGrant),
	}
	r.clients[id] = client
	return r.clientRecordLocked(client), nil
}

// ClientStateOf returns the per-client summary.
func (r *ClientSecretRotator) ClientStateOf(clientID string) (ClientRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id := strings.TrimSpace(clientID)
	client, ok := r.clients[id]
	if !ok {
		return ClientRecord{}, false
	}
	return r.clientRecordLocked(client), true
}

// IssueInitialSecret issues the first active secret of one client.
func (r *ClientSecretRotator) IssueInitialSecret(clientID string) (SecretGrant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	client, err := r.clientForLocked(clientID)
	if err != nil {
		return SecretGrant{}, err
	}
	// The first secret exists only while the caller has never held a secret;
	// retired ledger entries still count as prior issuance.
	if len(client.secrets) > 0 {
		return SecretGrant{}, ErrSecretState
	}

	now := r.clock()
	plaintext, err := newSecretPlaintext()
	if err != nil {
		return SecretGrant{}, err
	}
	secretID := r.nextSecretID()
	secret := &secretState{
		id:          secretID,
		clientID:    client.id,
		state:       SecretActive,
		slot:        1,
		fingerprint: fingerprintFor(plaintext),
		issuedAt:    now,
		activatedAt: now,
	}
	client.slots[0] = secret
	client.secrets[secretID] = secret

	return SecretGrant{
		ClientID:  client.id,
		SecretID:  secretID,
		Plaintext: plaintext,
		State:     SecretActive,
	}, nil
}

// RotateSecret issues a new active secret and moves the previous active one
// into the overlap window.
func (r *ClientSecretRotator) RotateSecret(clientID, requestID string) (SecretGrant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	client, err := r.clientForLocked(clientID)
	if err != nil {
		return SecretGrant{}, err
	}
	reqID := strings.TrimSpace(requestID)
	if reqID == "" {
		return SecretGrant{}, ErrInvalidRequest
	}

	// Idempotent replay wins over every state and timing check: the first
	// successful request returns the exact same grant without touching slots
	// or history.
	if grant, ok := client.requests[reqID]; ok {
		return grant, nil
	}

	now := r.clock()

	// Cooldown is measured from the last completed rotation. It only gates new
	// request numbers; replays of an existing request are handled above.
	if r.cfg.RotationCooldown > 0 && len(client.history) > 0 {
		lastRotatedAt := client.history[len(client.history)-1].RotatedAt
		if now.Sub(lastRotatedAt) < r.cfg.RotationCooldown {
			return SecretGrant{}, ErrRotationCooldown
		}
	}

	var activeSecret *secretState
	activeCount := 0
	freeSlot := -1
	for slotIndex, slotSecret := range client.slots {
		if slotSecret == nil {
			if freeSlot == -1 {
				freeSlot = slotIndex
			}
			continue
		}
		if slotSecret.state == SecretActive {
			activeCount++
			activeSecret = slotSecret
		}
	}

	// A rotation needs exactly one current active secret.
	if activeCount != 1 || activeSecret == nil {
		return SecretGrant{}, ErrSecretState
	}
	// Both fixed slots occupied: never evict an in-window secret or mint a
	// third one; retirement must free a slot first.
	if freeSlot == -1 {
		return SecretGrant{}, ErrNoFreeSlot
	}

	plaintext, err := newSecretPlaintext()
	if err != nil {
		return SecretGrant{}, err
	}
	newSecretID := r.nextSecretID()
	overlapUntil := now.Add(r.cfg.OverlapWindow)

	newSecret := &secretState{
		id:           newSecretID,
		clientID:     client.id,
		state:        SecretActive,
		slot:         freeSlot + 1,
		fingerprint:  fingerprintFor(plaintext),
		issuedAt:     now,
		activatedAt:  now,
		overlapUntil: time.Time{},
	}
	client.slots[freeSlot] = newSecret
	client.secrets[newSecretID] = newSecret

	// The previous active keeps its slot and enters the overlap window.
	activeSecret.state = SecretRetiring
	activeSecret.overlapUntil = overlapUntil

	record := RotationRecord{
		RequestID:    reqID,
		ClientID:     client.id,
		NewSecretID:  newSecretID,
		OldSecretID:  activeSecret.id,
		RotatedAt:    now,
		OverlapUntil: overlapUntil,
	}
	client.history = append(client.history, record)

	grant := SecretGrant{
		ClientID:          client.id,
		SecretID:          newSecretID,
		Plaintext:         plaintext,
		State:             SecretActive,
		OverlapUntil:      overlapUntil,
		RotationRequestID: reqID,
	}
	client.requests[reqID] = grant
	return grant, nil
}

// MarkSecretUse records one observed use of a secret.
func (r *ClientSecretRotator) MarkSecretUse(clientID, secretID string) (SecretUseMark, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	client, err := r.clientForLocked(clientID)
	if err != nil {
		return SecretUseMark{}, err
	}
	id := strings.TrimSpace(secretID)
	if id == "" {
		return SecretUseMark{}, ErrInvalidSecret
	}
	secret, ok := client.secrets[id]
	if !ok {
		return SecretUseMark{}, ErrInvalidSecret
	}
	if secret.state == SecretRetired {
		return SecretUseMark{}, ErrSecretState
	}

	usedAt := r.clock()
	secret.lastUsedAt = usedAt
	return SecretUseMark{
		ClientID: client.id,
		SecretID: secret.id,
		UsedAt:   usedAt,
	}, nil
}

// Authenticate judges one secret inside its active or overlap window.
func (r *ClientSecretRotator) Authenticate(clientID, secretID string) (SecretVerdict, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	client, err := r.clientForLocked(clientID)
	if err != nil {
		return SecretVerdict{}, err
	}
	id := strings.TrimSpace(secretID)
	if id == "" {
		return SecretVerdict{}, ErrInvalidSecret
	}

	secret, ok := client.secrets[id]
	if !ok {
		// Cross-caller and unknown identities are both "not found" verdicts,
		// never errors, so callers cannot probe another caller's secrets.
		return SecretVerdict{
			ClientID: client.id,
			SecretID: id,
			Allowed:  false,
			Reason:   ReasonSecretAbsent,
		}, nil
	}

	verdict := SecretVerdict{
		ClientID:     client.id,
		SecretID:     secret.id,
		State:        secret.state,
		OverlapUntil: secret.overlapUntil,
	}
	now := r.clock()

	switch secret.state {
	case SecretActive:
		verdict.Allowed = true
		verdict.Reason = ReasonActive
	case SecretRetired:
		verdict.Allowed = false
		verdict.Reason = ReasonRetired
	case SecretRetiring:
		// The deadline itself closes the window: at OverlapUntil the key is
		// already overlap_ended.
		if now.Before(secret.overlapUntil) {
			verdict.Allowed = true
			verdict.Reason = ReasonOverlap
		} else {
			verdict.Allowed = false
			verdict.Reason = ReasonOverlapEnded
		}
	default:
		verdict.Allowed = false
		verdict.Reason = ReasonSecretAbsent
	}
	return verdict, nil
}

// RetireSecret retires one overlapping secret once the window and the
// retirement threshold are both behind it.
func (r *ClientSecretRotator) RetireSecret(clientID, secretID string) (SecretRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	client, err := r.clientForLocked(clientID)
	if err != nil {
		return SecretRecord{}, err
	}
	id := strings.TrimSpace(secretID)
	if id == "" {
		return SecretRecord{}, ErrInvalidSecret
	}
	secret, ok := client.secrets[id]
	if !ok {
		return SecretRecord{}, ErrInvalidSecret
	}

	// Idempotent retirement: repeat calls return the first retirement record.
	if secret.state == SecretRetired {
		return secretRecordOf(client.id, secret.slot, secret), nil
	}
	// The sole active key (or any active key) can never be retired directly.
	if secret.state == SecretActive {
		return SecretRecord{}, ErrSecretState
	}

	now := r.clock()

	// Gate 1: the overlap window must be closed.
	if now.Before(secret.overlapUntil) {
		return SecretRecord{}, ErrOverlapActive
	}

	// Gate 2: the independent last-use threshold. Never-used secrets have a
	// zero LastUsedAt and are exempt from this gate.
	if !secret.lastUsedAt.IsZero() && now.Sub(secret.lastUsedAt) < r.cfg.RetirementGrace {
		return SecretRecord{}, ErrSecretInUse
	}

	secret.state = SecretRetired
	secret.retiredAt = now
	for slotIndex, slotSecret := range client.slots {
		if slotSecret == secret {
			client.slots[slotIndex] = nil
			break
		}
	}

	return secretRecordOf(client.id, secret.slot, secret), nil
}

// ActiveSecrets lists the live secrets of one client without plaintext.
func (r *ClientSecretRotator) ActiveSecrets(clientID string) ([]SecretRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	client, err := r.clientForLocked(clientID)
	if err != nil {
		return nil, err
	}

	live := make([]SecretRecord, 0, 2)
	for slotIndex, slotSecret := range client.slots {
		if slotSecret == nil {
			continue
		}
		if slotSecret.state != SecretActive && slotSecret.state != SecretRetiring {
			continue
		}
		live = append(live, secretRecordOf(client.id, slotIndex+1, slotSecret))
	}
	return live, nil
}

// RotationHistory lists the completed rotations of one client in order.
func (r *ClientSecretRotator) RotationHistory(clientID string) ([]RotationRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	client, err := r.clientForLocked(clientID)
	if err != nil {
		return nil, err
	}
	history := make([]RotationRecord, len(client.history))
	copy(history, client.history)
	return history, nil
}

// Snapshot exports the configuration, the logical clock and every client.
func (r *ClientSecretRotator) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	payload := snapshotPayload{
		Version: snapshotFormatVersion,
		Config: configSnapshot{
			OverlapWindow:    int64(r.cfg.OverlapWindow),
			RetirementGrace:  int64(r.cfg.RetirementGrace),
			RotationCooldown: int64(r.cfg.RotationCooldown),
		},
		Now:       r.clock(),
		SecretSeq: r.seq,
		Clients:   make([]clientSnapshot, 0, len(r.clients)),
	}

	clientIDs := make([]string, 0, len(r.clients))
	for clientID := range r.clients {
		clientIDs = append(clientIDs, clientID)
	}
	sort.Strings(clientIDs)

	for _, clientID := range clientIDs {
		client := r.clients[clientID]
		clientSnap := clientSnapshot{
			ID:        client.id,
			CreatedAt: client.createdAt,
			Slots:     make([]*secretSnapshot, 2),
			Secrets:   make([]secretSnapshot, 0, len(client.secrets)),
			History:   append([]RotationRecord(nil), client.history...),
			Requests:  make([]requestSnapshot, 0, len(client.requests)),
		}

		for slotIndex, slotSecret := range client.slots {
			if slotSecret == nil {
				continue
			}
			secretSnap := secretToSnapshot(slotSecret)
			clientSnap.Slots[slotIndex] = &secretSnap
		}

		secretIDs := make([]string, 0, len(client.secrets))
		for secretID := range client.secrets {
			secretIDs = append(secretIDs, secretID)
		}
		sort.Strings(secretIDs)
		for _, secretID := range secretIDs {
			clientSnap.Secrets = append(clientSnap.Secrets, secretToSnapshot(client.secrets[secretID]))
		}

		requestIDs := make([]string, 0, len(client.requests))
		for requestID := range client.requests {
			requestIDs = append(requestIDs, requestID)
		}
		sort.Strings(requestIDs)
		for _, requestID := range requestIDs {
			clientSnap.Requests = append(clientSnap.Requests, requestSnapshot{
				RequestID: requestID,
				Grant:     client.requests[requestID],
			})
		}

		payload.Clients = append(payload.Clients, clientSnap)
	}

	return json.Marshal(payload)
}

func secretToSnapshot(secret *secretState) secretSnapshot {
	return secretSnapshot{
		ID:           secret.id,
		ClientID:     secret.clientID,
		State:        secret.state,
		Slot:         secret.slot,
		Fingerprint:  secret.fingerprint,
		IssuedAt:     secret.issuedAt,
		ActivatedAt:  secret.activatedAt,
		LastUsedAt:   secret.lastUsedAt,
		RetiredAt:    secret.retiredAt,
		OverlapUntil: secret.overlapUntil,
	}
}

// Restore replaces the whole rotator content from one snapshot. The payload is
// fully decoded and validated before any live state is touched, so a malformed
// snapshot leaves the current rotator unchanged.
func (r *ClientSecretRotator) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	cfg, clients, err := buildSnapshotState(&payload)
	if err != nil {
		return ErrBadSnapshot
	}

	r.cfg = cfg
	r.now = payload.Now
	r.seq = payload.SecretSeq
	r.clients = clients
	return nil
}

func isKnownSecretState(state string) bool {
	return state == SecretActive || state == SecretRetiring || state == SecretRetired
}

// buildSnapshotState validates a decoded snapshot and constructs fresh runtime
// state. It never mutates the receiver.
func buildSnapshotState(payload *snapshotPayload) (RotatorConfig, map[string]*clientState, error) {
	if payload.Version != snapshotFormatVersion {
		return RotatorConfig{}, nil, ErrBadSnapshot
	}

	cfg := RotatorConfig{
		OverlapWindow:    time.Duration(payload.Config.OverlapWindow),
		RetirementGrace:  time.Duration(payload.Config.RetirementGrace),
		RotationCooldown: time.Duration(payload.Config.RotationCooldown),
	}
	if cfg.OverlapWindow < 0 || cfg.RetirementGrace < 0 || cfg.RotationCooldown < 0 {
		return RotatorConfig{}, nil, ErrBadSnapshot
	}

	clients := make(map[string]*clientState, len(payload.Clients))
	for _, clientSnap := range payload.Clients {
		clientID := strings.TrimSpace(clientSnap.ID)
		if clientID == "" {
			return RotatorConfig{}, nil, ErrBadSnapshot
		}
		if _, duplicate := clients[clientID]; duplicate {
			return RotatorConfig{}, nil, ErrBadSnapshot
		}
		if len(clientSnap.Slots) != 2 {
			return RotatorConfig{}, nil, ErrBadSnapshot
		}

		client := &clientState{
			id:        clientID,
			createdAt: clientSnap.CreatedAt,
			secrets:   make(map[string]*secretState, len(clientSnap.Secrets)),
			requests:  make(map[string]SecretGrant, len(clientSnap.Requests)),
		}

		for _, secretSnap := range clientSnap.Secrets {
			if secretSnap.ID == "" || secretSnap.ClientID != clientID || !isKnownSecretState(secretSnap.State) {
				return RotatorConfig{}, nil, ErrBadSnapshot
			}
			if secretSnap.Slot < 1 || secretSnap.Slot > 2 {
				return RotatorConfig{}, nil, ErrBadSnapshot
			}
			if _, duplicate := client.secrets[secretSnap.ID]; duplicate {
				return RotatorConfig{}, nil, ErrBadSnapshot
			}
			client.secrets[secretSnap.ID] = &secretState{
				id:           secretSnap.ID,
				clientID:     secretSnap.ClientID,
				state:        secretSnap.State,
				slot:         secretSnap.Slot,
				fingerprint:  secretSnap.Fingerprint,
				issuedAt:     secretSnap.IssuedAt,
				activatedAt:  secretSnap.ActivatedAt,
				lastUsedAt:   secretSnap.LastUsedAt,
				retiredAt:    secretSnap.RetiredAt,
				overlapUntil: secretSnap.OverlapUntil,
			}
		}

		for slotIndex, slotSnap := range clientSnap.Slots {
			if slotSnap == nil {
				continue
			}
			secret, ok := client.secrets[slotSnap.ID]
			if !ok || slotSnap.Slot != slotIndex+1 || secret.state == SecretRetired {
				return RotatorConfig{}, nil, ErrBadSnapshot
			}
			client.slots[slotIndex] = secret
		}

		for _, record := range clientSnap.History {
			if strings.TrimSpace(record.RequestID) == "" || record.ClientID != clientID {
				return RotatorConfig{}, nil, ErrBadSnapshot
			}
			if _, ok := client.secrets[record.NewSecretID]; !ok {
				return RotatorConfig{}, nil, ErrBadSnapshot
			}
			if _, ok := client.secrets[record.OldSecretID]; !ok {
				return RotatorConfig{}, nil, ErrBadSnapshot
			}
			client.history = append(client.history, record)
		}

		for _, requestSnap := range clientSnap.Requests {
			requestID := strings.TrimSpace(requestSnap.RequestID)
			if requestID == "" {
				return RotatorConfig{}, nil, ErrBadSnapshot
			}
			if _, duplicate := client.requests[requestID]; duplicate {
				return RotatorConfig{}, nil, ErrBadSnapshot
			}
			grant := requestSnap.Grant
			if grant.SecretID == "" || grant.ClientID != clientID {
				return RotatorConfig{}, nil, ErrBadSnapshot
			}
			client.requests[requestID] = grant
		}

		clients[clientID] = client
	}

	return cfg, clients, nil
}
