package task

import (
	"errors"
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
}

// NewFederatedLinkBinder builds an empty binder with the given limits.
func NewFederatedLinkBinder(cfg BinderConfig) *FederatedLinkBinder {
	return &FederatedLinkBinder{cfg: cfg}
}

// Config returns the limits the binder was built with.
func (b *FederatedLinkBinder) Config() BinderConfig {
	return b.cfg
}

// SetNow moves the binder clock used for link expiry.
func (b *FederatedLinkBinder) SetNow(now time.Time) {
	b.now = now
}

// RegisterAuthMethod adds one available local authentication method.
func (b *FederatedLinkBinder) RegisterAuthMethod(accountID, methodID, kind string) (AuthMethod, error) {
	return AuthMethod{}, errNotImplemented
}

// RevokeAuthMethod makes one local authentication method unavailable.
func (b *FederatedLinkBinder) RevokeAuthMethod(accountID, methodID string) (AuthMethod, error) {
	return AuthMethod{}, errNotImplemented
}

// BeginLink opens a pending link bound to the initiating session.
func (b *FederatedLinkBinder) BeginLink(accountID, externalKey, sessionID string) (FederatedLink, error) {
	return FederatedLink{}, errNotImplemented
}

// ConfirmLink activates a pending link from its initiating session.
func (b *FederatedLinkBinder) ConfirmLink(linkID, sessionID string) (FederatedLink, error) {
	return FederatedLink{}, errNotImplemented
}

// CancelLink cancels one pending link.
func (b *FederatedLinkBinder) CancelLink(linkID string) (FederatedLink, error) {
	return FederatedLink{}, errNotImplemented
}

// UnbindLink retires one active link.
func (b *FederatedLinkBinder) UnbindLink(linkID string) (FederatedLink, error) {
	return FederatedLink{}, errNotImplemented
}

// LinkOfExternal returns the active link owning one external identity.
func (b *FederatedLinkBinder) LinkOfExternal(externalKey string) (FederatedLink, bool) {
	return FederatedLink{}, false
}

// LinksOfAccount lists every link of one account, including terminal states.
func (b *FederatedLinkBinder) LinksOfAccount(accountID string) []FederatedLink {
	return nil
}

// RemainingAuthMethods lists the available local methods of one account.
func (b *FederatedLinkBinder) RemainingAuthMethods(accountID string) []AuthMethod {
	return nil
}

// Snapshot exports methods, links and link numbering.
func (b *FederatedLinkBinder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (b *FederatedLinkBinder) Restore(data []byte) error {
	return errNotImplemented
}
