package task

import (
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
	ErrInvalidKey      = errors.New("invalid configuration key")
	ErrKeyExists       = errors.New("configuration key already registered")
	ErrKeyNotFound     = errors.New("configuration key not found")
	ErrKeyLimit        = errors.New("configuration key limit reached")
	ErrKeyFrozen       = errors.New("configuration key is frozen")
	ErrKeySealed       = errors.New("configuration key is sealed")
	ErrStateRegression = errors.New("configuration key state cannot be relaxed")
	ErrInvalidValue    = errors.New("invalid configuration value")
	ErrNoChange        = errors.New("configuration value already equal")
	ErrGrantNotFound   = errors.New("rewrite grant not found")
	ErrGrantLimit      = errors.New("rewrite grant limit reached")
	ErrGrantExpired    = errors.New("rewrite grant expired")
	ErrGrantMismatch   = errors.New("rewrite grant value mismatch")
	ErrGrantStale      = errors.New("rewrite grant no longer matches the key")
	ErrGrantVoid       = errors.New("rewrite grant voided")
	ErrGrantRedeemed   = errors.New("rewrite grant already redeemed")
	ErrBadSnapshot     = errors.New("malformed config seal snapshot")
)

// Configuration key states, from loosest to strictest.
const (
	KeyWritable = "writable"
	KeyFrozen   = "frozen"
	KeySealed   = "sealed"
)

// Grant states.
const (
	GrantPending  = "pending"
	GrantRedeemed = "redeemed"
	GrantVoid     = "void"
)

const (
	snapshotMagic   = "gsb/batch57-config-seal-grant"
	snapshotVersion = 1
)

// SealConfig carries the hard limits and the grant lifetime.
type SealConfig struct {
	MaxKeys                int
	MaxGrants              int
	MaxPendingGrantsPerKey int
	GrantTTL               time.Duration
}

// KeySeal is one sealed configuration key record.
type KeySeal struct {
	KeyID     string
	Value     string
	Digest    string
	State     string
	Version   int
	UpdatedAt time.Time
}

// Grant is one single-use rewrite credential bound to a key digest.
type Grant struct {
	ID         string
	KeyID      string
	OldDigest  string
	NewDigest  string
	BoundState string
	State      string
	ExpiresAt  time.Time
	RedeemedAt time.Time
	VoidedAt   time.Time
}

// ConfigSealGrant owns configuration keys, their seal states and the
// single-use rewrite grants issued against them.
type ConfigSealGrant struct {
	cfg SealConfig
	now time.Time
	mu  sync.Mutex

	keys         map[string]KeySeal
	grants       map[string]Grant
	grantOrder   []string
	nextGrantSeq int
}

type sealSnapshot struct {
	Magic        string     `json:"magic"`
	Version      int        `json:"version"`
	Config       SealConfig `json:"config"`
	Now          time.Time  `json:"now"`
	NextGrantSeq int        `json:"next_grant_seq"`
	Keys         []KeySeal  `json:"keys"`
	Grants       []Grant    `json:"grants"`
}

// NewConfigSealGrant builds an empty guard with the given limits.
func NewConfigSealGrant(cfg SealConfig) *ConfigSealGrant {
	return &ConfigSealGrant{
		cfg:          cfg,
		keys:         make(map[string]KeySeal),
		grants:       make(map[string]Grant),
		nextGrantSeq: 1,
	}
}

// Config returns the limits the guard was built with.
func (g *ConfigSealGrant) Config() SealConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the guard clock used for grant expiry.
func (g *ConfigSealGrant) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// RegisterKey adds one configuration key in the writable state.
func (g *ConfigSealGrant) RegisterKey(keyID, value string) (KeySeal, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(keyID) {
		return KeySeal{}, ErrInvalidKey
	}
	if isBlank(value) {
		return KeySeal{}, ErrInvalidValue
	}
	if _, ok := g.keys[keyID]; ok {
		return KeySeal{}, ErrKeyExists
	}
	if len(g.keys) >= g.cfg.MaxKeys {
		return KeySeal{}, ErrKeyLimit
	}

	seal := KeySeal{
		KeyID:     keyID,
		Value:     value,
		Digest:    digestValue(value),
		State:     KeyWritable,
		Version:   1,
		UpdatedAt: g.now,
	}
	g.keys[keyID] = seal
	return seal, nil
}

// WriteKey rewrites one key directly while it is still writable.
func (g *ConfigSealGrant) WriteKey(keyID, value string) (KeySeal, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	seal, ok := g.keys[keyID]
	if !ok {
		return KeySeal{}, ErrKeyNotFound
	}
	switch seal.State {
	case KeyFrozen:
		return KeySeal{}, ErrKeyFrozen
	case KeySealed:
		return KeySeal{}, ErrKeySealed
	}
	if isBlank(value) {
		return KeySeal{}, ErrInvalidValue
	}
	if seal.Value == value {
		return KeySeal{}, ErrNoChange
	}

	seal.Value = value
	seal.Digest = digestValue(value)
	seal.Version++
	seal.UpdatedAt = g.now
	g.keys[keyID] = seal
	return seal, nil
}

// FreezeKey moves one key into the frozen state.
func (g *ConfigSealGrant) FreezeKey(keyID string) (KeySeal, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	seal, ok := g.keys[keyID]
	if !ok {
		return KeySeal{}, ErrKeyNotFound
	}
	switch seal.State {
	case KeyWritable:
		seal.State = KeyFrozen
		g.keys[keyID] = seal
	case KeyFrozen:
		// Idempotent.
	case KeySealed:
		return KeySeal{}, ErrStateRegression
	default:
		return KeySeal{}, ErrStateRegression
	}
	return seal, nil
}

// SealKey moves one key into the terminal sealed state.
func (g *ConfigSealGrant) SealKey(keyID string) (KeySeal, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	seal, ok := g.keys[keyID]
	if !ok {
		return KeySeal{}, ErrKeyNotFound
	}
	switch seal.State {
	case KeyWritable, KeyFrozen:
		seal.State = KeySealed
		g.keys[keyID] = seal
	case KeySealed:
		// Idempotent.
	default:
		return KeySeal{}, ErrStateRegression
	}
	return seal, nil
}

// HardenBatch moves a set of keys one state stricter in one atomic step.
func (g *ConfigSealGrant) HardenBatch(keyIDs []string) ([]KeySeal, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(keyIDs) == 0 {
		return nil, ErrInvalidKey
	}
	seen := make(map[string]struct{}, len(keyIDs))
	for _, keyID := range keyIDs {
		if isBlank(keyID) {
			return nil, ErrInvalidKey
		}
		if _, ok := seen[keyID]; ok {
			return nil, ErrInvalidKey
		}
		seen[keyID] = struct{}{}
	}
	for _, keyID := range keyIDs {
		if _, ok := g.keys[keyID]; !ok {
			return nil, ErrKeyNotFound
		}
	}

	out := make([]KeySeal, 0, len(keyIDs))
	for _, keyID := range keyIDs {
		seal := g.keys[keyID]
		switch seal.State {
		case KeyWritable:
			seal.State = KeyFrozen
		case KeyFrozen:
			seal.State = KeySealed
		case KeySealed:
			// Already terminal.
		}
		g.keys[keyID] = seal
		out = append(out, seal)
	}
	return out, nil
}

// IssueGrant issues one single-use rewrite credential for a key.
func (g *ConfigSealGrant) IssueGrant(keyID, newValue string) (Grant, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	seal, ok := g.keys[keyID]
	if !ok {
		return Grant{}, ErrKeyNotFound
	}
	if seal.State == KeySealed {
		return Grant{}, ErrKeySealed
	}
	if isBlank(newValue) {
		return Grant{}, ErrInvalidValue
	}
	if seal.Value == newValue {
		return Grant{}, ErrNoChange
	}

	pending := 0
	for _, grant := range g.grants {
		if grant.KeyID == keyID && grant.State == GrantPending {
			pending++
		}
	}
	if pending >= g.cfg.MaxPendingGrantsPerKey {
		return Grant{}, ErrGrantLimit
	}
	if len(g.grants) >= g.cfg.MaxGrants {
		return Grant{}, ErrGrantLimit
	}

	grant := Grant{
		ID:         g.makeGrantIDLocked(),
		KeyID:      keyID,
		OldDigest:  seal.Digest,
		NewDigest:  digestValue(newValue),
		BoundState: seal.State,
		State:      GrantPending,
		ExpiresAt:  g.now.Add(g.cfg.GrantTTL),
	}
	g.grants[grant.ID] = grant
	g.grantOrder = append(g.grantOrder, grant.ID)
	return grant, nil
}

// RedeemGrant consumes one grant and writes the bound value in the same step.
func (g *ConfigSealGrant) RedeemGrant(grantID, newValue string) (KeySeal, Grant, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	grant, ok := g.grants[grantID]
	if !ok {
		return KeySeal{}, Grant{}, ErrGrantNotFound
	}
	if grant.State == GrantRedeemed {
		seal, ok := g.keys[grant.KeyID]
		if !ok {
			return KeySeal{}, Grant{}, ErrKeyNotFound
		}
		return seal, grant, nil
	}
	if grant.State == GrantVoid {
		return KeySeal{}, Grant{}, ErrGrantVoid
	}
	if !g.now.Before(grant.ExpiresAt) {
		grant.State = GrantVoid
		grant.VoidedAt = g.now
		g.grants[grant.ID] = grant
		return KeySeal{}, Grant{}, ErrGrantExpired
	}
	if digestValue(newValue) != grant.NewDigest {
		return KeySeal{}, Grant{}, ErrGrantMismatch
	}

	seal, ok := g.keys[grant.KeyID]
	if !ok {
		return KeySeal{}, Grant{}, ErrKeyNotFound
	}
	if seal.Digest != grant.OldDigest || seal.State != grant.BoundState {
		return KeySeal{}, Grant{}, ErrGrantStale
	}

	seal.Value = newValue
	seal.Digest = grant.NewDigest
	seal.Version++
	seal.UpdatedAt = g.now
	g.keys[grant.KeyID] = seal

	grant.State = GrantRedeemed
	grant.RedeemedAt = g.now
	g.grants[grant.ID] = grant
	return seal, grant, nil
}

// VoidGrant voids a pending grant without touching the key.
func (g *ConfigSealGrant) VoidGrant(grantID string) (Grant, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	grant, ok := g.grants[grantID]
	if !ok {
		return Grant{}, ErrGrantNotFound
	}
	switch grant.State {
	case GrantRedeemed:
		return Grant{}, ErrGrantRedeemed
	case GrantVoid:
		return grant, nil
	case GrantPending:
		grant.State = GrantVoid
		grant.VoidedAt = g.now
		g.grants[grant.ID] = grant
		return grant, nil
	default:
		return Grant{}, ErrBadSnapshot
	}
}

// GrantOf returns one grant record.
func (g *ConfigSealGrant) GrantOf(grantID string) (Grant, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	grant, ok := g.grants[grantID]
	return grant, ok
}

// KeySealOf returns one key record.
func (g *ConfigSealGrant) KeySealOf(keyID string) (KeySeal, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	seal, ok := g.keys[keyID]
	return seal, ok
}

// Keys lists all key records sorted by key identifier.
func (g *ConfigSealGrant) Keys() []KeySeal {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.keysLocked()
}

// Grants lists all grant records in creation order.
func (g *ConfigSealGrant) Grants() []Grant {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.grantsLocked()
}

// Snapshot exports keys, grants, counters and the guard clock.
func (g *ConfigSealGrant) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := sealSnapshot{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		Config:       g.cfg,
		Now:          g.now,
		NextGrantSeq: g.nextGrantSeq,
		Keys:         g.keysLocked(),
		Grants:       g.grantsLocked(),
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore validates and loads a snapshot atomically.
func (g *ConfigSealGrant) Restore(data []byte) error {
	var snap sealSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snap.NextGrantSeq < 1 {
		return ErrBadSnapshot
	}

	keys := make(map[string]KeySeal, len(snap.Keys))
	for _, seal := range snap.Keys {
		if isBlank(seal.KeyID) || isBlank(seal.Value) {
			return ErrBadSnapshot
		}
		if !validKeyState(seal.State) || seal.Version < 1 {
			return ErrBadSnapshot
		}
		if seal.Digest != digestValue(seal.Value) {
			return ErrBadSnapshot
		}
		if _, ok := keys[seal.KeyID]; ok {
			return ErrBadSnapshot
		}
		keys[seal.KeyID] = seal
	}

	grants := make(map[string]Grant, len(snap.Grants))
	order := make([]string, 0, len(snap.Grants))
	for _, grant := range snap.Grants {
		if isBlank(grant.ID) || isBlank(grant.KeyID) {
			return ErrBadSnapshot
		}
		if _, ok := keys[grant.KeyID]; !ok {
			return ErrBadSnapshot
		}
		if !validGrantState(grant.State) || !validGrantBoundState(grant.BoundState) {
			return ErrBadSnapshot
		}
		if grant.OldDigest == "" || grant.NewDigest == "" {
			return ErrBadSnapshot
		}
		if _, ok := grants[grant.ID]; ok {
			return ErrBadSnapshot
		}
		grants[grant.ID] = grant
		order = append(order, grant.ID)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.now = snap.Now
	g.nextGrantSeq = snap.NextGrantSeq
	g.keys = keys
	g.grants = grants
	g.grantOrder = order
	return nil
}

func (g *ConfigSealGrant) makeGrantIDLocked() string {
	for {
		id := fmt.Sprintf("grant-%d", g.nextGrantSeq)
		g.nextGrantSeq++
		if _, ok := g.grants[id]; !ok {
			return id
		}
	}
}

func (g *ConfigSealGrant) keysLocked() []KeySeal {
	out := make([]KeySeal, 0, len(g.keys))
	for _, seal := range g.keys {
		out = append(out, seal)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].KeyID < out[j].KeyID })
	return out
}

func (g *ConfigSealGrant) grantsLocked() []Grant {
	out := make([]Grant, 0, len(g.grantOrder))
	for _, id := range g.grantOrder {
		if grant, ok := g.grants[id]; ok {
			out = append(out, grant)
		}
	}
	return out
}

func digestValue(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validKeyState(state string) bool {
	switch state {
	case KeyWritable, KeyFrozen, KeySealed:
		return true
	default:
		return false
	}
}

func validGrantState(state string) bool {
	switch state {
	case GrantPending, GrantRedeemed, GrantVoid:
		return true
	default:
		return false
	}
}

func validGrantBoundState(state string) bool {
	switch state {
	case KeyWritable, KeyFrozen:
		return true
	default:
		return false
	}
}
