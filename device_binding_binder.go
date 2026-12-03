package task

import (
	"crypto/hmac"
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
	ErrInvalidIdentity    = errors.New("invalid user, device or session")
	ErrDeviceExists       = errors.New("device already registered with another key")
	ErrDeviceOwned        = errors.New("device belongs to another user")
	ErrDeviceNotFound     = errors.New("device not found")
	ErrDeviceRevoked      = errors.New("device revoked")
	ErrDeviceQuota        = errors.New("device limit reached")
	ErrBindingNotFound    = errors.New("session binding not found")
	ErrBindingQuota       = errors.New("session binding limit reached")
	ErrBindingState       = errors.New("binding state conflict")
	ErrBindingInvalidated = errors.New("session binding invalidated")
	ErrGrantInvalid       = errors.New("auth grant invalid")
	ErrAssertionInvalid   = errors.New("assertion signature invalid")
	ErrAssertionStale     = errors.New("assertion generation or freshness mismatch")
	ErrAssertionReplayed  = errors.New("assertion already used")
	ErrBadSnapshot        = errors.New("malformed device binding snapshot")
)

// Device states.
const (
	DeviceActive  = "active"
	DeviceRevoked = "revoked"
)

// Binding states.
const (
	BindingActive      = "active"
	BindingInvalidated = "invalidated"
)

// Invalidation reasons.
const (
	InvalidReasonDeviceRevoked = "device_revoked"
)

// Assertion outcomes.
const (
	AssertionAccepted = "accepted"
)

const snapshotVersion = 1

// BindingConfig carries the hard limits of the module.
type BindingConfig struct {
	MaxDevicesPerUser    int
	MaxSessionsPerDevice int
	AssertionTTL         time.Duration
	GrantTTL             time.Duration
}

// DeviceRecord is one registered device key.
type DeviceRecord struct {
	DeviceID       string
	UserID         string
	KeyFingerprint string
	State          string
	RegisteredAt   time.Time
	RevokedAt      time.Time
}

// DeviceBinding is one session bound to one device generation.
type DeviceBinding struct {
	SessionID     string
	UserID        string
	DeviceID      string
	Generation    int64
	State         string
	BoundAt       time.Time
	InvalidatedAt time.Time
	InvalidReason string
}

// BindingAssertion is one signed assertion for a sensitive operation.
type BindingAssertion struct {
	SessionID  string
	Operation  string
	IssuedAt   time.Time
	Generation int64
	Signature  string
}

// AssertionResult is the outcome of one accepted assertion.
type AssertionResult struct {
	Accepted   bool
	SessionID  string
	Operation  string
	Generation int64
	Reason     string
}

// AuthGrant is one single use re-authentication credential.
type AuthGrant struct {
	ID        string
	UserID    string
	SessionID string
	ExpiresAt time.Time
	Used      bool
}

// RevokeResult reports one device revocation.
type RevokeResult struct {
	DeviceID        string
	State           string
	RevokedBindings int
	RevokedAt       time.Time
}

// DeviceQuota reports active devices against the per user limit.
type DeviceQuota struct {
	UserID  string
	Devices int
	Limit   int
}

// Snapshot is the versioned, JSON encoded durable state of the binder.
type Snapshot struct {
	Version  int               `json:"version"`
	Devices  []DeviceRecord    `json:"devices"`
	Keys     map[string]string `json:"keys"`
	Bindings []DeviceBinding   `json:"bindings"`
	Grants   []AuthGrant       `json:"grants"`
	Seen     []string          `json:"seen"`
}

// DeviceBindingBinder owns device keys and their session bindings.
type DeviceBindingBinder struct {
	cfg      BindingConfig
	now      time.Time
	mu       sync.Mutex
	devices  map[string]DeviceRecord
	keys     map[string]string
	bindings map[string]DeviceBinding
	grants   map[string]AuthGrant
	seen     map[string]struct{}
}

// NewDeviceBindingBinder builds an empty binder with the given limits.
func NewDeviceBindingBinder(cfg BindingConfig) *DeviceBindingBinder {
	return &DeviceBindingBinder{
		cfg:      cfg,
		devices:  make(map[string]DeviceRecord),
		keys:     make(map[string]string),
		bindings: make(map[string]DeviceBinding),
		grants:   make(map[string]AuthGrant),
		seen:     make(map[string]struct{}),
	}
}

// Config returns the limits the binder was built with.
func (b *DeviceBindingBinder) Config() BindingConfig {
	return b.cfg
}

// SetNow moves the module clock used for freshness and expiry.
func (b *DeviceBindingBinder) SetNow(now time.Time) {
	b.mu.Lock()
	b.now = now
	b.mu.Unlock()
}

func (b *DeviceBindingBinder) currentTime() time.Time {
	if b.now.IsZero() {
		return time.Now()
	}
	return b.now
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func blankAny(values ...string) bool {
	for _, value := range values {
		if isBlank(value) {
			return true
		}
	}
	return false
}

func fingerprintOf(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func digestOf(payload string) string {
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func newGrantID() string {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return fmt.Sprintf("gr-%d", time.Now().UnixNano())
	}
	return "gr-" + hex.EncodeToString(random[:])
}

func (b *DeviceBindingBinder) activeDeviceCount(userID string) int {
	count := 0
	for _, device := range b.devices {
		if device.UserID == userID && device.State == DeviceActive {
			count++
		}
	}
	return count
}

func (b *DeviceBindingBinder) activeBindingCount(deviceID string) int {
	count := 0
	for _, binding := range b.bindings {
		if binding.DeviceID == deviceID && binding.State == BindingActive {
			count++
		}
	}
	return count
}

// RegisterDevice records one device key for one user.
func (b *DeviceBindingBinder) RegisterDevice(userID, deviceID, key string) (DeviceRecord, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if blankAny(userID, deviceID, key) {
		return DeviceRecord{}, ErrInvalidIdentity
	}

	fingerprint := fingerprintOf(key)
	now := b.currentTime()

	if existing, ok := b.devices[deviceID]; ok {
		if existing.UserID != userID {
			return DeviceRecord{}, ErrDeviceOwned
		}
		if existing.State == DeviceRevoked {
			return DeviceRecord{}, ErrDeviceRevoked
		}
		if existing.KeyFingerprint != fingerprint {
			return DeviceRecord{}, ErrDeviceExists
		}
		return existing, nil
	}

	if b.cfg.MaxDevicesPerUser > 0 && b.activeDeviceCount(userID) >= b.cfg.MaxDevicesPerUser {
		return DeviceRecord{}, ErrDeviceQuota
	}

	record := DeviceRecord{
		DeviceID:       deviceID,
		UserID:         userID,
		KeyFingerprint: fingerprint,
		State:          DeviceActive,
		RegisteredAt:   now,
	}
	b.devices[deviceID] = record
	b.keys[deviceID] = key
	return record, nil
}

// DeviceOf returns one device record.
func (b *DeviceBindingBinder) DeviceOf(deviceID string) (DeviceRecord, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	record, ok := b.devices[deviceID]
	return record, ok
}

// BindSession binds one session to one active device.
func (b *DeviceBindingBinder) BindSession(userID, sessionID, deviceID string) (DeviceBinding, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if blankAny(userID, sessionID, deviceID) {
		return DeviceBinding{}, ErrInvalidIdentity
	}

	device, ok := b.devices[deviceID]
	if !ok {
		return DeviceBinding{}, ErrDeviceNotFound
	}
	if device.UserID != userID {
		return DeviceBinding{}, ErrDeviceOwned
	}
	if device.State != DeviceActive {
		return DeviceBinding{}, ErrDeviceRevoked
	}

	if current, exists := b.bindings[sessionID]; exists {
		if current.DeviceID == deviceID {
			return current, nil
		}
		return DeviceBinding{}, ErrBindingState
	}

	if b.cfg.MaxSessionsPerDevice > 0 && b.activeBindingCount(deviceID) >= b.cfg.MaxSessionsPerDevice {
		return DeviceBinding{}, ErrBindingQuota
	}

	binding := DeviceBinding{
		SessionID:  sessionID,
		UserID:     userID,
		DeviceID:   deviceID,
		Generation: 1,
		State:      BindingActive,
		BoundAt:    b.currentTime(),
	}
	b.bindings[sessionID] = binding
	return binding, nil
}

// BindingStatus returns the binding of one session.
func (b *DeviceBindingBinder) BindingStatus(sessionID string) (DeviceBinding, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	binding, ok := b.bindings[sessionID]
	return binding, ok
}

// IssueAuthGrant issues one single use re-authentication credential.
func (b *DeviceBindingBinder) IssueAuthGrant(userID, sessionID string) (AuthGrant, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if blankAny(userID, sessionID) {
		return AuthGrant{}, ErrInvalidIdentity
	}

	current, ok := b.bindings[sessionID]
	if !ok || current.UserID != userID {
		return AuthGrant{}, ErrBindingNotFound
	}

	grant := AuthGrant{
		ID:        newGrantID(),
		UserID:    userID,
		SessionID: sessionID,
		ExpiresAt: b.currentTime().Add(b.cfg.GrantTTL),
		Used:      false,
	}
	b.grants[grant.ID] = grant
	return grant, nil
}

// RebindSession moves one session to another device after re-authentication.
func (b *DeviceBindingBinder) RebindSession(userID, sessionID, deviceID, grantID string) (DeviceBinding, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if blankAny(userID, sessionID, deviceID, grantID) {
		return DeviceBinding{}, ErrInvalidIdentity
	}

	grant, ok := b.grants[grantID]
	if !ok || grant.UserID != userID || grant.SessionID != sessionID || grant.Used {
		return DeviceBinding{}, ErrGrantInvalid
	}
	if !b.currentTime().Before(grant.ExpiresAt) {
		return DeviceBinding{}, ErrGrantInvalid
	}

	device, ok := b.devices[deviceID]
	if !ok {
		return DeviceBinding{}, ErrDeviceNotFound
	}
	if device.UserID != userID {
		return DeviceBinding{}, ErrDeviceOwned
	}
	if device.State != DeviceActive {
		return DeviceBinding{}, ErrDeviceRevoked
	}

	current, exists := b.bindings[sessionID]
	if !exists {
		return DeviceBinding{}, ErrBindingNotFound
	}

	if current.DeviceID != deviceID &&
		b.cfg.MaxSessionsPerDevice > 0 &&
		b.activeBindingCount(deviceID) >= b.cfg.MaxSessionsPerDevice {
		return DeviceBinding{}, ErrBindingQuota
	}

	grant.Used = true
	b.grants[grant.ID] = grant

	binding := DeviceBinding{
		SessionID:  sessionID,
		UserID:     userID,
		DeviceID:   deviceID,
		Generation: current.Generation + 1,
		State:      BindingActive,
		BoundAt:    b.currentTime(),
	}
	b.bindings[sessionID] = binding
	return binding, nil
}

// AssertionPayload renders the canonical signed payload of one assertion.
func (b *DeviceBindingBinder) AssertionPayload(assertion BindingAssertion) string {
	return fmt.Sprintf("%s|%s|%s|%d",
		assertion.SessionID,
		assertion.Operation,
		assertion.IssuedAt.UTC().Format(time.RFC3339Nano),
		assertion.Generation,
	)
}

// SignAssertion computes the device side signature of one assertion.
func (b *DeviceBindingBinder) SignAssertion(key string, assertion BindingAssertion) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(b.AssertionPayload(assertion)))
	return hex.EncodeToString(mac.Sum(nil))
}

// SubmitAssertion verifies one assertion for a sensitive operation.
func (b *DeviceBindingBinder) SubmitAssertion(sessionID string, assertion BindingAssertion) (AssertionResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if isBlank(sessionID) {
		return AssertionResult{}, ErrInvalidIdentity
	}

	binding, ok := b.bindings[sessionID]
	if !ok {
		return AssertionResult{}, ErrBindingNotFound
	}

	device, deviceKnown := b.devices[binding.DeviceID]
	if binding.State == BindingInvalidated || (deviceKnown && device.State == DeviceRevoked) {
		return AssertionResult{}, ErrDeviceRevoked
	}
	if !deviceKnown || device.State != DeviceActive {
		return AssertionResult{}, ErrDeviceRevoked
	}

	if assertion.Generation != binding.Generation {
		return AssertionResult{}, ErrAssertionStale
	}

	now := b.currentTime()
	earliest := now.Add(-b.cfg.AssertionTTL)
	if assertion.IssuedAt.Before(earliest) || assertion.IssuedAt.After(now) {
		return AssertionResult{}, ErrAssertionStale
	}

	payload := b.AssertionPayload(assertion)
	expectedSignature := b.SignAssertion(b.keys[binding.DeviceID], assertion)
	if !hmac.Equal([]byte(expectedSignature), []byte(assertion.Signature)) {
		return AssertionResult{}, ErrAssertionInvalid
	}

	digest := digestOf(payload)
	if _, replayed := b.seen[digest]; replayed {
		return AssertionResult{}, ErrAssertionReplayed
	}
	b.seen[digest] = struct{}{}

	return AssertionResult{
		Accepted:   true,
		SessionID:  assertion.SessionID,
		Operation:  assertion.Operation,
		Generation: assertion.Generation,
		Reason:     AssertionAccepted,
	}, nil
}

// RevokeDevice revokes one device and every binding it owns.
func (b *DeviceBindingBinder) RevokeDevice(deviceID string) (RevokeResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	device, ok := b.devices[deviceID]
	if !ok {
		return RevokeResult{}, ErrDeviceNotFound
	}

	if device.State == DeviceRevoked {
		return RevokeResult{
			DeviceID:        deviceID,
			State:           DeviceRevoked,
			RevokedBindings: 0,
			RevokedAt:       device.RevokedAt,
		}, nil
	}

	revokedAt := b.currentTime()
	device.State = DeviceRevoked
	device.RevokedAt = revokedAt
	b.devices[deviceID] = device

	newlyInvalidated := 0
	for sessionID, binding := range b.bindings {
		if binding.DeviceID != deviceID || binding.State != BindingActive {
			continue
		}
		binding.State = BindingInvalidated
		binding.InvalidatedAt = revokedAt
		binding.InvalidReason = InvalidReasonDeviceRevoked
		b.bindings[sessionID] = binding
		newlyInvalidated++
	}

	return RevokeResult{
		DeviceID:        deviceID,
		State:           DeviceRevoked,
		RevokedBindings: newlyInvalidated,
		RevokedAt:       revokedAt,
	}, nil
}

// ListDevices lists the devices of one user in stable order.
func (b *DeviceBindingBinder) ListDevices(userID string) []DeviceRecord {
	b.mu.Lock()
	defer b.mu.Unlock()

	devices := make([]DeviceRecord, 0)
	for _, device := range b.devices {
		if device.UserID == userID {
			devices = append(devices, device)
		}
	}
	sort.Slice(devices, func(i, j int) bool {
		return devices[i].DeviceID < devices[j].DeviceID
	})
	return devices
}

// SessionsOfDevice lists the bindings of one device in stable order.
func (b *DeviceBindingBinder) SessionsOfDevice(deviceID string) []DeviceBinding {
	b.mu.Lock()
	defer b.mu.Unlock()

	bindings := make([]DeviceBinding, 0)
	for _, binding := range b.bindings {
		if binding.DeviceID == deviceID {
			bindings = append(bindings, binding)
		}
	}
	sort.Slice(bindings, func(i, j int) bool {
		return bindings[i].SessionID < bindings[j].SessionID
	})
	return bindings
}

// QuotaOf reports active devices of one user.
func (b *DeviceBindingBinder) QuotaOf(userID string) (DeviceQuota, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return DeviceQuota{
		UserID:  userID,
		Devices: b.activeDeviceCount(userID),
		Limit:   b.cfg.MaxDevicesPerUser,
	}, nil
}

// Snapshot exports devices, bindings, grants and accepted assertions.
func (b *DeviceBindingBinder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snapshot := Snapshot{
		Version:  snapshotVersion,
		Keys:     make(map[string]string, len(b.keys)),
		Seen:     make([]string, 0, len(b.seen)),
		Devices:  make([]DeviceRecord, 0, len(b.devices)),
		Bindings: make([]DeviceBinding, 0, len(b.bindings)),
		Grants:   make([]AuthGrant, 0, len(b.grants)),
	}
	for deviceID, key := range b.keys {
		snapshot.Keys[deviceID] = key
	}
	for _, device := range b.devices {
		snapshot.Devices = append(snapshot.Devices, device)
	}
	for _, binding := range b.bindings {
		snapshot.Bindings = append(snapshot.Bindings, binding)
	}
	for _, grant := range b.grants {
		snapshot.Grants = append(snapshot.Grants, grant)
	}
	for digest := range b.seen {
		snapshot.Seen = append(snapshot.Seen, digest)
	}
	sort.Strings(snapshot.Seen)

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode device binding snapshot: %w", err)
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (b *DeviceBindingBinder) Restore(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	var snapshot Snapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	devices := make(map[string]DeviceRecord, len(snapshot.Devices))
	for _, device := range snapshot.Devices {
		if isBlank(device.DeviceID) || isBlank(device.UserID) || isBlank(device.KeyFingerprint) {
			return ErrBadSnapshot
		}
		if device.State != DeviceActive && device.State != DeviceRevoked {
			return ErrBadSnapshot
		}
		if _, duplicated := devices[device.DeviceID]; duplicated {
			return ErrBadSnapshot
		}
		devices[device.DeviceID] = device
	}

	keys := make(map[string]string, len(snapshot.Keys))
	for deviceID, key := range snapshot.Keys {
		if _, ok := devices[deviceID]; !ok {
			return ErrBadSnapshot
		}
		keys[deviceID] = key
	}

	bindings := make(map[string]DeviceBinding, len(snapshot.Bindings))
	for _, binding := range snapshot.Bindings {
		if isBlank(binding.SessionID) || isBlank(binding.UserID) || isBlank(binding.DeviceID) {
			return ErrBadSnapshot
		}
		if binding.State != BindingActive && binding.State != BindingInvalidated {
			return ErrBadSnapshot
		}
		if _, duplicated := bindings[binding.SessionID]; duplicated {
			return ErrBadSnapshot
		}
		if _, ok := devices[binding.DeviceID]; !ok {
			return ErrBadSnapshot
		}
		bindings[binding.SessionID] = binding
	}

	grants := make(map[string]AuthGrant, len(snapshot.Grants))
	for _, grant := range snapshot.Grants {
		if isBlank(grant.ID) || isBlank(grant.UserID) || isBlank(grant.SessionID) {
			return ErrBadSnapshot
		}
		if _, duplicated := grants[grant.ID]; duplicated {
			return ErrBadSnapshot
		}
		grants[grant.ID] = grant
	}

	seen := make(map[string]struct{}, len(snapshot.Seen))
	for _, digest := range snapshot.Seen {
		if isBlank(digest) {
			return ErrBadSnapshot
		}
		seen[digest] = struct{}{}
	}

	b.devices = devices
	b.keys = keys
	b.bindings = bindings
	b.grants = grants
	b.seen = seen
	return nil
}
