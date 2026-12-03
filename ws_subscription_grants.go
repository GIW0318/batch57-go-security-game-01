package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidConnection  = errors.New("invalid connection")
	ErrConnectionExists   = errors.New("connection already registered")
	ErrConnectionMiss     = errors.New("connection not found")
	ErrConnectionLimit    = errors.New("connection limit reached")
	ErrConnectionState    = errors.New("connection state conflict")
	ErrConnectionDraining = errors.New("connection is draining")
	ErrConnectionClosed   = errors.New("connection is closed")
	ErrInvalidGrant       = errors.New("invalid subscription grant")
	ErrGrantExists        = errors.New("subscription grant already exists")
	ErrGrantMiss          = errors.New("subscription grant not found")
	ErrGrantRevoked       = errors.New("subscription grant revoked")
	ErrSubscriptionLimit  = errors.New("per-connection subscription limit reached")
	ErrRevisionStale      = errors.New("authorization revision is stale")
	ErrScopeDenied        = errors.New("topic pattern outside granted scopes")
	ErrNotGranted         = errors.New("no subscription grant for topic")
	ErrSeqReplay          = errors.New("delivery sequence not increasing")
	ErrBadSnapshot        = errors.New("malformed subscription snapshot")
)

// Connection states.
const (
	ConnectionEstablished = "established"
	ConnectionDraining    = "draining"
	ConnectionClosed      = "closed"
)

// Grant states.
const (
	GrantGranted = "granted"
	GrantRevoked = "revoked"
)

// Revocation reasons.
const (
	ReasonScopeNarrowed = "scope_narrowed"
	ReasonManual        = "manual_revocation"
	ReasonRevisionStale = "revision_stale"
)

// GrantConfig carries the hard limits of the module.
type GrantConfig struct {
	MaxConnections                int
	MaxSubscriptionsPerConnection int
}

// Connection is one long-lived connection and its pinned authorization revision.
type Connection struct {
	ConnectionID    string
	SubjectID       string
	State           string
	Revision        int64
	LastDeliverySeq int64
}

// Grant is one granted topic pattern bound to an authorization revision.
type Grant struct {
	GrantID       string
	ConnectionID  string
	TopicPattern  string
	Revision      int64
	State         string
	LastSeq       int64
	RevokedReason string
}

// RevisionResult reports the effect of a scope change on grants.
type RevisionResult struct {
	SubjectID           string
	OldRevision         int64
	NewRevision         int64
	AffectedConnections []string
	RevokedGrants       []string
	RetainedGrants      []string
}

// DeliveryReceipt records one accepted delivery sequence number.
type DeliveryReceipt struct {
	DeliveryID   string
	GrantID      string
	ConnectionID string
	Topic        string
	Seq          int64
	Revision     int64
}

// WsSubscriptionGrants owns connections, topic grants and scope revisions.
type WsSubscriptionGrants struct {
	cfg GrantConfig
	mu  sync.Mutex
}

// NewWsSubscriptionGrants builds an empty module with the given limits.
func NewWsSubscriptionGrants(cfg GrantConfig) *WsSubscriptionGrants {
	return &WsSubscriptionGrants{cfg: cfg}
}

// Config returns the normalized limits.
func (w *WsSubscriptionGrants) Config() GrantConfig {
	return GrantConfig{}
}

// RegisterConnection pins the current authorization revision on a new connection.
func (w *WsSubscriptionGrants) RegisterConnection(connectionID, subjectID string, revision int64) (Connection, error) {
	return Connection{}, errNotImplemented
}

// SetScopes replaces the subject scopes and advances its revision.
func (w *WsSubscriptionGrants) SetScopes(subjectID string, scopes []string) (RevisionResult, error) {
	return RevisionResult{}, errNotImplemented
}

// Scopes returns the current scopes and revision of one subject.
func (w *WsSubscriptionGrants) Scopes(subjectID string) ([]string, int64, bool) {
	return nil, 0, false
}

// RequestSubscription asks for one topic pattern on an established connection.
func (w *WsSubscriptionGrants) RequestSubscription(connectionID, grantID, topicPattern string, revision int64) (Grant, error) {
	return Grant{}, errNotImplemented
}

// GrantState returns one subscription grant record.
func (w *WsSubscriptionGrants) GrantState(grantID string) (Grant, bool) {
	return Grant{}, false
}

// GrantsForConnection lists all grants of one connection in stable order.
func (w *WsSubscriptionGrants) GrantsForConnection(connectionID string) []Grant {
	return nil
}

// Deliver re-checks grants under the pinned revision and records the sequence.
func (w *WsSubscriptionGrants) Deliver(connectionID, topic string, seq int64) (DeliveryReceipt, error) {
	return DeliveryReceipt{}, errNotImplemented
}

// RevokeGrant withdraws one grant; repeated revokes are idempotent.
func (w *WsSubscriptionGrants) RevokeGrant(grantID, reason string) (Grant, error) {
	return Grant{}, errNotImplemented
}

// CloseConnection starts draining an established connection.
func (w *WsSubscriptionGrants) CloseConnection(connectionID string) (Connection, error) {
	return Connection{}, errNotImplemented
}

// FinalizeConnection closes a drained connection.
func (w *WsSubscriptionGrants) FinalizeConnection(connectionID string) (Connection, error) {
	return Connection{}, errNotImplemented
}

// ConnectionState returns one connection record.
func (w *WsSubscriptionGrants) ConnectionState(connectionID string) (Connection, bool) {
	return Connection{}, false
}

// Snapshot exports connections, grants, revisions and delivery sequences.
func (w *WsSubscriptionGrants) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically and drops grants bound to stale revisions.
func (w *WsSubscriptionGrants) Restore(data []byte) error {
	return errNotImplemented
}
