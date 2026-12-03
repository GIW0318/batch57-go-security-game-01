package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	ErrInvalidIssuer       = errors.New("invalid identity provider")
	ErrInvalidBinding      = errors.New("invalid login binding")
	ErrBindingExists       = errors.New("login binding already exists")
	ErrBindingNotFound     = errors.New("login binding not found")
	ErrContextLimit        = errors.New("pending binding limit for context")
	ErrDiscoveryUnknown    = errors.New("discovery metadata not registered")
	ErrDiscoveryRegression = errors.New("discovery version not newer")
	ErrDiscoveryLimit      = errors.New("discovery version limit reached")
	ErrIssuerMismatch      = errors.New("callback issuer does not match binding")
	ErrStateMismatch       = errors.New("callback state or nonce mismatch")
	ErrBindingConsumed     = errors.New("login binding already consumed")
	ErrBindingRevoked      = errors.New("login binding revoked")
	ErrBindingExpired      = errors.New("login binding expired")
	ErrBindingState        = errors.New("login binding in terminal state")
	ErrDiscoveryStale      = errors.New("discovery metadata version superseded")
	ErrBadSnapshot         = errors.New("malformed issuer binding snapshot")
)

// Binding states.
const (
	BindingPending  = "pending"
	BindingConsumed = "consumed"
	BindingRevoked  = "revoked"
	BindingExpired  = "expired"
)

// MixupConfig carries the hard limits of the guard.
type MixupConfig struct {
	MaxBindingsPerContext int
	MaxDiscoveryVersions  int
	BindingTTLRounds      int
}

// DiscoverySnapshot is one registered version of a provider discovery document.
type DiscoverySnapshot struct {
	Issuer  string `json:"issuer"`
	Version int    `json:"version"`
	Active  bool   `json:"active"`
}

// IssuerBinding ties one login attempt to one identity provider.
type IssuerBinding struct {
	ID               string `json:"id"`
	ContextID        string `json:"context_id"`
	Issuer           string `json:"issuer"`
	DiscoveryVersion int    `json:"discovery_version"`
	State            string `json:"state"`
	StateToken       string `json:"state_token"`
	Nonce            string `json:"nonce"`
	CreatedRound     int64  `json:"created_round"`
	ExpiresRound     int64  `json:"expires_round"`
	SessionID        string `json:"session_id"`
}

// Callback is one provider callback presented for redemption.
type Callback struct {
	ContextID  string `json:"context_id"`
	BindingID  string `json:"binding_id"`
	Issuer     string `json:"issuer"`
	StateToken string `json:"state_token"`
	Nonce      string `json:"nonce"`
}

// IssuerMixupGuard owns discovery versions and pending login bindings.
type IssuerMixupGuard struct {
	cfg MixupConfig
	mu  sync.Mutex

	round       int64
	discoveries map[string]map[int]DiscoverySnapshot
	bindings    map[string]IssuerBinding
}

// NewIssuerMixupGuard builds an empty guard with the given limits.
func NewIssuerMixupGuard(cfg MixupConfig) *IssuerMixupGuard {
	return &IssuerMixupGuard{
		cfg:         cfg,
		discoveries: make(map[string]map[int]DiscoverySnapshot),
		bindings:    make(map[string]IssuerBinding),
	}
}

// Config returns the limits the guard was built with.
func (g *IssuerMixupGuard) Config() MixupConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetRound moves the logical round used for binding expiry.
func (g *IssuerMixupGuard) SetRound(round int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.round = round
}

// RegisterDiscovery records a newer discovery version for one provider.
func (g *IssuerMixupGuard) RegisterDiscovery(issuer string, version int) (DiscoverySnapshot, error) {
	if !nonBlank(issuer) {
		return DiscoverySnapshot{}, ErrInvalidIssuer
	}
	if version <= 0 {
		return DiscoverySnapshot{}, ErrDiscoveryRegression
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	versions := g.discoveries[issuer]
	latest := 0
	for registered := range versions {
		if registered > latest {
			latest = registered
		}
	}
	if version <= latest {
		return DiscoverySnapshot{}, ErrDiscoveryRegression
	}
	if len(versions) >= g.cfg.MaxDiscoveryVersions {
		return DiscoverySnapshot{}, ErrDiscoveryLimit
	}

	if versions == nil {
		versions = make(map[int]DiscoverySnapshot)
		g.discoveries[issuer] = versions
	}
	for registered, snapshot := range versions {
		if snapshot.Active {
			snapshot.Active = false
			versions[registered] = snapshot
		}
	}

	snapshot := DiscoverySnapshot{Issuer: issuer, Version: version, Active: true}
	versions[version] = snapshot
	return snapshot, nil
}

// ActiveDiscovery returns the current discovery version of one provider.
func (g *IssuerMixupGuard) ActiveDiscovery(issuer string) (DiscoverySnapshot, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.activeDiscoveryLocked(issuer)
}

// DiscoveryOf returns one specific discovery version of a provider.
func (g *IssuerMixupGuard) DiscoveryOf(issuer string, version int) (DiscoverySnapshot, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	versions := g.discoveries[issuer]
	snapshot, ok := versions[version]
	return snapshot, ok
}

// BeginBinding records one login attempt bound to one provider.
func (g *IssuerMixupGuard) BeginBinding(id, contextID, issuer, stateToken, nonce string) (IssuerBinding, error) {
	if !nonBlank(id) || !nonBlank(contextID) || !nonBlank(stateToken) || !nonBlank(nonce) {
		return IssuerBinding{}, ErrInvalidBinding
	}
	if !nonBlank(issuer) {
		return IssuerBinding{}, ErrInvalidIssuer
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.bindings[id]; exists {
		return IssuerBinding{}, ErrBindingExists
	}
	discovery, ok := g.activeDiscoveryLocked(issuer)
	if !ok {
		return IssuerBinding{}, ErrDiscoveryUnknown
	}
	if g.pendingCountLocked(contextID) >= g.cfg.MaxBindingsPerContext {
		return IssuerBinding{}, ErrContextLimit
	}

	binding := IssuerBinding{
		ID:               id,
		ContextID:        contextID,
		Issuer:           issuer,
		DiscoveryVersion: discovery.Version,
		State:            BindingPending,
		StateToken:       stateToken,
		Nonce:            nonce,
		CreatedRound:     g.round,
		ExpiresRound:     g.round + int64(g.cfg.BindingTTLRounds),
	}
	g.bindings[id] = binding
	return binding, nil
}

// CompleteCallback redeems one binding with the callback it received.
func (g *IssuerMixupGuard) CompleteCallback(cb Callback) (IssuerBinding, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	binding, ok := g.bindings[cb.BindingID]
	if !ok || binding.ContextID != cb.ContextID {
		return IssuerBinding{}, ErrBindingNotFound
	}

	switch binding.State {
	case BindingRevoked:
		return binding, ErrBindingRevoked
	case BindingConsumed:
		return binding, ErrBindingConsumed
	case BindingExpired:
		return binding, ErrBindingExpired
	case BindingPending:
		// Continue with complete validation below.
	default:
		return binding, ErrBindingState
	}

	if g.round >= binding.ExpiresRound {
		binding.State = BindingExpired
		g.bindings[binding.ID] = binding
		return binding, ErrBindingExpired
	}
	if cb.Issuer != binding.Issuer {
		return binding, ErrIssuerMismatch
	}
	if cb.StateToken != binding.StateToken || cb.Nonce != binding.Nonce {
		return binding, ErrStateMismatch
	}
	active, ok := g.activeDiscoveryLocked(binding.Issuer)
	if !ok || active.Version != binding.DiscoveryVersion {
		// Discovery metadata is monotonic. Once a version has been superseded it
		// can never become active again, so seal the binding as expired.
		binding.State = BindingExpired
		g.bindings[binding.ID] = binding
		return binding, ErrDiscoveryStale
	}

	binding.State = BindingConsumed
	binding.SessionID = "session-" + binding.ID
	g.bindings[binding.ID] = binding
	return binding, nil
}

// SwitchIssuer retires one pending binding and starts a new one elsewhere.
func (g *IssuerMixupGuard) SwitchIssuer(bindingID, newIssuer string) (IssuerBinding, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	old, ok := g.bindings[bindingID]
	if !ok {
		return IssuerBinding{}, ErrBindingNotFound
	}
	if old.State != BindingPending {
		return old, ErrBindingState
	}
	if g.round >= old.ExpiresRound {
		old.State = BindingExpired
		g.bindings[old.ID] = old
		return old, ErrBindingExpired
	}
	if !nonBlank(newIssuer) {
		return old, ErrInvalidIssuer
	}
	discovery, ok := g.activeDiscoveryLocked(newIssuer)
	if !ok {
		return old, ErrDiscoveryUnknown
	}
	if g.pendingCountLocked(old.ContextID)-1 >= g.cfg.MaxBindingsPerContext {
		return old, ErrContextLimit
	}

	newID := g.nextSwitchIDLocked(old.ID)
	next := IssuerBinding{
		ID:               newID,
		ContextID:        old.ContextID,
		Issuer:           newIssuer,
		DiscoveryVersion: discovery.Version,
		State:            BindingPending,
		StateToken:       "state-" + newID,
		Nonce:            "nonce-" + newID,
		CreatedRound:     g.round,
		ExpiresRound:     g.round + int64(g.cfg.BindingTTLRounds),
	}

	old.State = BindingRevoked
	g.bindings[old.ID] = old
	g.bindings[next.ID] = next
	return next, nil
}

// RevokeBinding retires one pending binding.
func (g *IssuerMixupGuard) RevokeBinding(bindingID string) (IssuerBinding, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	binding, ok := g.bindings[bindingID]
	if !ok {
		return IssuerBinding{}, ErrBindingNotFound
	}
	switch binding.State {
	case BindingRevoked:
		return binding, nil
	case BindingConsumed:
		return binding, ErrBindingConsumed
	case BindingExpired:
		return binding, ErrBindingExpired
	case BindingPending:
		if g.round >= binding.ExpiresRound {
			binding.State = BindingExpired
			g.bindings[binding.ID] = binding
			return binding, ErrBindingExpired
		}
		binding.State = BindingRevoked
		g.bindings[binding.ID] = binding
		return binding, nil
	default:
		return binding, ErrBindingState
	}
}

// BindingState returns one binding record.
func (g *IssuerMixupGuard) BindingState(bindingID string) (IssuerBinding, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	binding, ok := g.bindings[bindingID]
	return binding, ok
}

// PendingForContext counts pending bindings of one browser context.
func (g *IssuerMixupGuard) PendingForContext(contextID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.pendingCountLocked(contextID)
}

// SweepExpired marks all past-due pending bindings as expired.
func (g *IssuerMixupGuard) SweepExpired() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	expired := 0
	for id, binding := range g.bindings {
		if binding.State == BindingPending && g.round >= binding.ExpiresRound {
			binding.State = BindingExpired
			g.bindings[id] = binding
			expired++
		}
	}
	return expired
}

const snapshotFormat = "issuer-mixup-guard.v1"

type snapshotPayload struct {
	Format      string              `json:"format"`
	Round       int64               `json:"round"`
	Discoveries []DiscoverySnapshot `json:"discoveries"`
	Bindings    []IssuerBinding     `json:"bindings"`
}

// Snapshot exports discovery versions and bindings.
func (g *IssuerMixupGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	payload := snapshotPayload{
		Format:      snapshotFormat,
		Round:       g.round,
		Discoveries: make([]DiscoverySnapshot, 0),
		Bindings:    make([]IssuerBinding, 0, len(g.bindings)),
	}

	issuers := make([]string, 0, len(g.discoveries))
	for issuer := range g.discoveries {
		issuers = append(issuers, issuer)
	}
	sort.Strings(issuers)
	for _, issuer := range issuers {
		versions := g.discoveries[issuer]
		numbers := make([]int, 0, len(versions))
		for version := range versions {
			numbers = append(numbers, version)
		}
		sort.Ints(numbers)
		for _, version := range numbers {
			payload.Discoveries = append(payload.Discoveries, versions[version])
		}
	}

	ids := make([]string, 0, len(g.bindings))
	for id := range g.bindings {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		payload.Bindings = append(payload.Bindings, g.bindings[id])
	}
	g.mu.Unlock()

	return json.Marshal(payload)
}

// Restore loads a snapshot atomically and rejects malformed payloads.
func (g *IssuerMixupGuard) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil || payload.Format != snapshotFormat {
		return ErrBadSnapshot
	}

	discoveries, err := g.restoreDiscoveries(payload.Discoveries)
	if err != nil {
		return ErrBadSnapshot
	}
	bindings, err := g.restoreBindings(payload.Bindings, payload.Round, discoveries)
	if err != nil {
		return ErrBadSnapshot
	}

	g.round = payload.Round
	g.discoveries = discoveries
	g.bindings = bindings
	return nil
}

func (g *IssuerMixupGuard) restoreDiscoveries(entries []DiscoverySnapshot) (map[string]map[int]DiscoverySnapshot, error) {
	discoveries := make(map[string]map[int]DiscoverySnapshot)
	for _, snapshot := range entries {
		if !nonBlank(snapshot.Issuer) || snapshot.Version <= 0 {
			return nil, ErrBadSnapshot
		}
		versions := discoveries[snapshot.Issuer]
		if versions == nil {
			versions = make(map[int]DiscoverySnapshot)
			discoveries[snapshot.Issuer] = versions
		}
		if _, exists := versions[snapshot.Version]; exists {
			return nil, ErrBadSnapshot
		}
		versions[snapshot.Version] = snapshot
	}

	for _, versions := range discoveries {
		if len(versions) > g.cfg.MaxDiscoveryVersions {
			return nil, ErrBadSnapshot
		}
		latest := 0
		for version := range versions {
			if version > latest {
				latest = version
			}
		}
		for version, snapshot := range versions {
			if snapshot.Active != (version == latest) {
				return nil, ErrBadSnapshot
			}
		}
	}
	return discoveries, nil
}

func (g *IssuerMixupGuard) restoreBindings(entries []IssuerBinding, round int64, discoveries map[string]map[int]DiscoverySnapshot) (map[string]IssuerBinding, error) {
	bindings := make(map[string]IssuerBinding, len(entries))
	pendingByContext := make(map[string]int)
	for _, binding := range entries {
		if !nonBlank(binding.ID) || !nonBlank(binding.ContextID) || !nonBlank(binding.Issuer) ||
			binding.DiscoveryVersion <= 0 || !nonBlank(binding.StateToken) || !nonBlank(binding.Nonce) {
			return nil, ErrBadSnapshot
		}
		if _, exists := bindings[binding.ID]; exists {
			return nil, ErrBadSnapshot
		}
		switch binding.State {
		case BindingPending, BindingRevoked, BindingExpired:
			if binding.SessionID != "" {
				return nil, ErrBadSnapshot
			}
		case BindingConsumed:
			if !nonBlank(binding.SessionID) {
				return nil, ErrBadSnapshot
			}
		default:
			return nil, ErrBadSnapshot
		}
		versions := discoveries[binding.Issuer]
		if _, exists := versions[binding.DiscoveryVersion]; !exists {
			return nil, ErrBadSnapshot
		}
		bindings[binding.ID] = binding
		if binding.State == BindingPending && round < binding.ExpiresRound {
			pendingByContext[binding.ContextID]++
		}
	}
	for _, pending := range pendingByContext {
		if pending > g.cfg.MaxBindingsPerContext {
			return nil, ErrBadSnapshot
		}
	}
	return bindings, nil
}

func (g *IssuerMixupGuard) activeDiscoveryLocked(issuer string) (DiscoverySnapshot, bool) {
	for _, snapshot := range g.discoveries[issuer] {
		if snapshot.Active {
			return snapshot, true
		}
	}
	return DiscoverySnapshot{}, false
}

func (g *IssuerMixupGuard) pendingCountLocked(contextID string) int {
	pending := 0
	for _, binding := range g.bindings {
		if binding.ContextID == contextID && binding.State == BindingPending && g.round < binding.ExpiresRound {
			pending++
		}
	}
	return pending
}

func (g *IssuerMixupGuard) nextSwitchIDLocked(base string) string {
	for suffix := 1; ; suffix++ {
		candidate := base + "-switch-" + strconv.Itoa(suffix)
		if _, exists := g.bindings[candidate]; !exists {
			return candidate
		}
	}
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}
