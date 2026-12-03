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

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidAccount  = errors.New("invalid account")
	ErrAccountNotFound = errors.New("account not found")
	ErrNoAuthMethod    = errors.New("account has no available auth method")
	ErrInvalidMethod   = errors.New("invalid auth method")
	ErrMethodExists    = errors.New("auth method already exists")
	ErrMethodNotFound  = errors.New("auth method not found")
	ErrInvalidLink     = errors.New("invalid link request")
	ErrLinkNotFound    = errors.New("link not found")
	ErrLinkExists      = errors.New("link already exists")
	ErrLinkState       = errors.New("link state conflict")
	ErrLinkSession     = errors.New("confirming session does not match initiating session")
	ErrLinkOwnership   = errors.New("external identity owned by another account")
	ErrLinkExpired     = errors.New("pending link expired")
	ErrLastAuthMethod  = errors.New("last available auth method cannot be unbound")
	ErrLinkLimit       = errors.New("account link limit reached")
	ErrPendingLimit    = errors.New("pending link limit reached")
	ErrBadSnapshot     = errors.New("malformed binder snapshot")
)

// Link states.
const (
	LinkPending  = "pending"
	LinkActive   = "active"
	LinkCanceled = "canceled"
	LinkUnbound  = "unbound"
	LinkExpired  = "expired"
)

// Default limits applied when the matching configuration field is not positive.
const (
	DefaultMaxLinksPerAccount    = 4
	DefaultMaxPendingPerIdentity = 2
	DefaultPendingTTL            = 10 * time.Minute
)

// BinderConfig carries the hard limits of the binder.
type BinderConfig struct {
	MaxLinksPerAccount    int
	MaxPendingPerIdentity int
	PendingTTL            time.Duration
}

// AuthMethod is one local authentication method of an account.
type AuthMethod struct {
	AccountID    string
	MethodID     string
	Kind         string
	Available    bool
	RegisteredAt time.Time
}

// FederatedLink is one external identity link of a local account.
type FederatedLink struct {
	ID          string
	AccountID   string
	ExternalKey string
	SessionID   string
	State       string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	ConfirmedAt time.Time
	UnboundAt   time.Time
}

// FederatedLinkBinder owns local auth methods and external identity links.
type FederatedLinkBinder struct {
	cfg BinderConfig
	now time.Time
	mu  sync.Mutex

	accounts       map[string]map[string]AuthMethod
	links          map[string]*FederatedLink
	activeExternal map[string]string
	nextLinkID     int64
}

// NewFederatedLinkBinder builds an empty binder with the given limits.
func NewFederatedLinkBinder(cfg BinderConfig) *FederatedLinkBinder {
	return &FederatedLinkBinder{
		cfg:            normalizeBinderConfig(cfg),
		now:            time.Now().UTC(),
		accounts:       make(map[string]map[string]AuthMethod),
		links:          make(map[string]*FederatedLink),
		activeExternal: make(map[string]string),
	}
}

// Config returns the limits the binder was built with.
func (b *FederatedLinkBinder) Config() BinderConfig {
	return b.cfg
}

// SetNow moves the binder clock used for link expiry.
func (b *FederatedLinkBinder) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

// RegisterAuthMethod adds one available local authentication method.
func (b *FederatedLinkBinder) RegisterAuthMethod(accountID, methodID, kind string) (AuthMethod, error) {
	if strings.TrimSpace(accountID) == "" {
		return AuthMethod{}, ErrInvalidAccount
	}
	if strings.TrimSpace(methodID) == "" {
		return AuthMethod{}, ErrInvalidMethod
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureInitialized()

	accountMethods, ok := b.accounts[accountID]
	if !ok {
		accountMethods = make(map[string]AuthMethod)
		b.accounts[accountID] = accountMethods
	}
	if _, exists := accountMethods[methodID]; exists {
		return AuthMethod{}, ErrMethodExists
	}

	method := AuthMethod{
		AccountID:    accountID,
		MethodID:     methodID,
		Kind:         kind,
		Available:    true,
		RegisteredAt: b.now,
	}
	accountMethods[methodID] = method
	return method, nil
}

// RevokeAuthMethod makes one local authentication method unavailable.
func (b *FederatedLinkBinder) RevokeAuthMethod(accountID, methodID string) (AuthMethod, error) {
	if strings.TrimSpace(accountID) == "" {
		return AuthMethod{}, ErrInvalidAccount
	}
	if strings.TrimSpace(methodID) == "" {
		return AuthMethod{}, ErrInvalidMethod
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureInitialized()

	accountMethods, ok := b.accounts[accountID]
	if !ok {
		return AuthMethod{}, ErrAccountNotFound
	}
	method, ok := accountMethods[methodID]
	if !ok {
		return AuthMethod{}, ErrMethodNotFound
	}
	if !method.Available {
		return method, nil
	}
	method.Available = false
	accountMethods[methodID] = method
	return method, nil
}

// BeginLink opens a pending link bound to the initiating session.
func (b *FederatedLinkBinder) BeginLink(accountID, externalKey, sessionID string) (FederatedLink, error) {
	if strings.TrimSpace(accountID) == "" {
		return FederatedLink{}, ErrInvalidAccount
	}
	if strings.TrimSpace(externalKey) == "" || strings.TrimSpace(sessionID) == "" {
		return FederatedLink{}, ErrInvalidLink
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureInitialized()

	accountMethods, ok := b.accounts[accountID]
	if !ok {
		return FederatedLink{}, ErrAccountNotFound
	}
	if !hasAvailableMethod(accountMethods) {
		return FederatedLink{}, ErrNoAuthMethod
	}

	now := b.now
	for _, link := range b.links {
		if link.AccountID == accountID && link.ExternalKey == externalKey && pendingUnexpired(link, now) {
			return *link, nil
		}
	}

	if b.countAccountLinksLocked(accountID, now) >= b.cfg.MaxLinksPerAccount {
		return FederatedLink{}, ErrLinkLimit
	}
	if b.countPendingForIdentityLocked(externalKey, now) >= b.cfg.MaxPendingPerIdentity {
		return FederatedLink{}, ErrPendingLimit
	}

	linkID := b.allocateLinkIDLocked()
	link := &FederatedLink{
		ID:          linkID,
		AccountID:   accountID,
		ExternalKey: externalKey,
		SessionID:   sessionID,
		State:       LinkPending,
		CreatedAt:   now,
		ExpiresAt:   now.Add(b.cfg.PendingTTL),
	}
	b.links[linkID] = link
	return *link, nil
}

// ConfirmLink activates a pending link from its initiating session.
func (b *FederatedLinkBinder) ConfirmLink(linkID, sessionID string) (FederatedLink, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureInitialized()

	link, ok := b.links[linkID]
	if !ok {
		return FederatedLink{}, ErrLinkNotFound
	}

	switch link.State {
	case LinkActive:
		return *link, nil
	case LinkCanceled, LinkUnbound, LinkExpired:
		return FederatedLink{}, ErrLinkState
	case LinkPending:
		// Continue below.
	default:
		return FederatedLink{}, ErrLinkState
	}

	if sessionID != link.SessionID {
		return FederatedLink{}, ErrLinkSession
	}

	now := b.now
	if now.After(link.ExpiresAt) {
		link.State = LinkExpired
		return FederatedLink{}, ErrLinkExpired
	}

	if activeID, exists := b.activeExternal[link.ExternalKey]; exists {
		if active, activeOK := b.links[activeID]; activeOK && active.State == LinkActive {
			if active.AccountID == link.AccountID {
				return FederatedLink{}, ErrLinkExists
			}
			return FederatedLink{}, ErrLinkOwnership
		}
		delete(b.activeExternal, link.ExternalKey)
	}

	link.State = LinkActive
	link.ConfirmedAt = now
	b.activeExternal[link.ExternalKey] = link.ID
	return *link, nil
}

// CancelLink cancels one pending link.
func (b *FederatedLinkBinder) CancelLink(linkID string) (FederatedLink, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureInitialized()

	link, ok := b.links[linkID]
	if !ok {
		return FederatedLink{}, ErrLinkNotFound
	}

	switch link.State {
	case LinkCanceled:
		return *link, nil
	case LinkPending:
		link.State = LinkCanceled
		return *link, nil
	default:
		return FederatedLink{}, ErrLinkState
	}
}

// UnbindLink retires one active link.
func (b *FederatedLinkBinder) UnbindLink(linkID string) (FederatedLink, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureInitialized()

	link, ok := b.links[linkID]
	if !ok {
		return FederatedLink{}, ErrLinkNotFound
	}

	switch link.State {
	case LinkUnbound:
		return *link, nil
	case LinkActive:
		// Continue below.
	default:
		return FederatedLink{}, ErrLinkState
	}

	if !hasAvailableMethod(b.accounts[link.AccountID]) {
		return FederatedLink{}, ErrLastAuthMethod
	}

	link.State = LinkUnbound
	link.UnboundAt = b.now
	if b.activeExternal[link.ExternalKey] == link.ID {
		delete(b.activeExternal, link.ExternalKey)
	}
	return *link, nil
}

// LinkOfExternal returns the active link owning one external identity.
func (b *FederatedLinkBinder) LinkOfExternal(externalKey string) (FederatedLink, bool) {
	if strings.TrimSpace(externalKey) == "" {
		return FederatedLink{}, false
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureInitialized()

	linkID, ok := b.activeExternal[externalKey]
	if !ok {
		return FederatedLink{}, false
	}
	link, ok := b.links[linkID]
	if !ok || link.State != LinkActive {
		return FederatedLink{}, false
	}
	return *link, true
}

// LinksOfAccount lists every link of one account, including terminal states.
func (b *FederatedLinkBinder) LinksOfAccount(accountID string) []FederatedLink {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureInitialized()

	links := make([]FederatedLink, 0)
	for _, link := range b.links {
		if link.AccountID == accountID {
			links = append(links, *link)
		}
	}
	sort.SliceStable(links, func(i, j int) bool {
		return links[i].ID < links[j].ID
	})
	return links
}

// RemainingAuthMethods lists the available local methods of one account.
func (b *FederatedLinkBinder) RemainingAuthMethods(accountID string) []AuthMethod {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureInitialized()

	methods := make([]AuthMethod, 0)
	for _, method := range b.accounts[accountID] {
		if method.Available {
			methods = append(methods, method)
		}
	}
	sort.SliceStable(methods, func(i, j int) bool {
		return methods[i].MethodID < methods[j].MethodID
	})
	return methods
}

// Snapshot exports methods, links and link numbering.
func (b *FederatedLinkBinder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureInitialized()

	methods := make([]AuthMethod, 0)
	for _, accountMethods := range b.accounts {
		for _, method := range accountMethods {
			methods = append(methods, method)
		}
	}
	sort.SliceStable(methods, func(i, j int) bool {
		if methods[i].AccountID != methods[j].AccountID {
			return methods[i].AccountID < methods[j].AccountID
		}
		return methods[i].MethodID < methods[j].MethodID
	})

	links := make([]FederatedLink, 0, len(b.links))
	for _, link := range b.links {
		links = append(links, *link)
	}
	sort.SliceStable(links, func(i, j int) bool {
		return links[i].ID < links[j].ID
	})

	payload, err := json.Marshal(binderSnapshot{
		Version:    binderSnapshotVersion,
		NextLinkID: b.nextLinkID,
		Methods:    methods,
		Links:      links,
	})
	if err != nil {
		return nil, err
	}
	return payload, nil
}

// Restore loads a snapshot atomically.
func (b *FederatedLinkBinder) Restore(data []byte) error {
	var snapshot binderSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != binderSnapshotVersion || snapshot.NextLinkID < 0 {
		return ErrBadSnapshot
	}

	accounts := make(map[string]map[string]AuthMethod)
	for _, method := range snapshot.Methods {
		if strings.TrimSpace(method.AccountID) == "" || strings.TrimSpace(method.MethodID) == "" {
			return ErrBadSnapshot
		}
		accountMethods, ok := accounts[method.AccountID]
		if !ok {
			accountMethods = make(map[string]AuthMethod)
			accounts[method.AccountID] = accountMethods
		}
		if _, exists := accountMethods[method.MethodID]; exists {
			return ErrBadSnapshot
		}
		accountMethods[method.MethodID] = method
	}

	links := make(map[string]*FederatedLink)
	activeExternal := make(map[string]string)
	maxLinkNumber := int64(0)
	for _, link := range snapshot.Links {
		if strings.TrimSpace(link.ID) == "" ||
			strings.TrimSpace(link.AccountID) == "" ||
			strings.TrimSpace(link.ExternalKey) == "" {
			return ErrBadSnapshot
		}
		if !validLinkState(link.State) {
			return ErrBadSnapshot
		}
		if _, exists := links[link.ID]; exists {
			return ErrBadSnapshot
		}
		if link.State == LinkActive {
			if _, exists := activeExternal[link.ExternalKey]; exists {
				return ErrBadSnapshot
			}
			activeExternal[link.ExternalKey] = link.ID
		}
		stored := link
		links[link.ID] = &stored
		if _, exists := accounts[link.AccountID]; !exists {
			accounts[link.AccountID] = make(map[string]AuthMethod)
		}
		if number, ok := linkSequenceNumber(link.ID); ok && number > maxLinkNumber {
			maxLinkNumber = number
		}
	}
	if snapshot.NextLinkID < maxLinkNumber {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureInitialized()
	b.accounts = accounts
	b.links = links
	b.activeExternal = activeExternal
	b.nextLinkID = snapshot.NextLinkID
	return nil
}

const binderSnapshotVersion = 1

type binderSnapshot struct {
	Version    int             `json:"version"`
	NextLinkID int64           `json:"next_link_id"`
	Methods    []AuthMethod    `json:"methods"`
	Links      []FederatedLink `json:"links"`
}

func normalizeBinderConfig(cfg BinderConfig) BinderConfig {
	if cfg.MaxLinksPerAccount <= 0 {
		cfg.MaxLinksPerAccount = DefaultMaxLinksPerAccount
	}
	if cfg.MaxPendingPerIdentity <= 0 {
		cfg.MaxPendingPerIdentity = DefaultMaxPendingPerIdentity
	}
	if cfg.PendingTTL <= 0 {
		cfg.PendingTTL = DefaultPendingTTL
	}
	return cfg
}

func (b *FederatedLinkBinder) ensureInitialized() {
	if b.accounts == nil {
		b.accounts = make(map[string]map[string]AuthMethod)
	}
	if b.links == nil {
		b.links = make(map[string]*FederatedLink)
	}
	if b.activeExternal == nil {
		b.activeExternal = make(map[string]string)
	}
}

func hasAvailableMethod(methods map[string]AuthMethod) bool {
	for _, method := range methods {
		if method.Available {
			return true
		}
	}
	return false
}

func pendingUnexpired(link *FederatedLink, now time.Time) bool {
	return link.State == LinkPending && !now.After(link.ExpiresAt)
}

func (b *FederatedLinkBinder) countAccountLinksLocked(accountID string, now time.Time) int {
	count := 0
	for _, link := range b.links {
		if link.AccountID != accountID {
			continue
		}
		if link.State == LinkActive || pendingUnexpired(link, now) {
			count++
		}
	}
	return count
}

func (b *FederatedLinkBinder) countPendingForIdentityLocked(externalKey string, now time.Time) int {
	count := 0
	for _, link := range b.links {
		if link.ExternalKey == externalKey && pendingUnexpired(link, now) {
			count++
		}
	}
	return count
}

func (b *FederatedLinkBinder) allocateLinkIDLocked() string {
	for {
		b.nextLinkID++
		linkID := fmt.Sprintf("fl-%d", b.nextLinkID)
		if _, exists := b.links[linkID]; !exists {
			return linkID
		}
	}
}

func validLinkState(state string) bool {
	switch state {
	case LinkPending, LinkActive, LinkCanceled, LinkUnbound, LinkExpired:
		return true
	default:
		return false
	}
}

func linkSequenceNumber(linkID string) (int64, bool) {
	if !strings.HasPrefix(linkID, "fl-") {
		return 0, false
	}
	var number int64
	if _, err := fmt.Sscanf(linkID, "fl-%d", &number); err != nil || number <= 0 {
		return 0, false
	}
	return number, true
}
