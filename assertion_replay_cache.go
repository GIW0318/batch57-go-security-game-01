package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidAssertion = errors.New("invalid assertion identity")
	ErrExpiredAssertion = errors.New("assertion window already over")
	ErrCacheFull        = errors.New("assertion cache full")
	ErrBadSnapshot      = errors.New("malformed assertion cache snapshot")
)

// Admission reason codes.
const (
	ReasonRegistered  = "registered"
	ReasonAlreadySeen = "already_seen"
)

// AssertionCacheConfig carries the limits and the default window of the cache.
type AssertionCacheConfig struct {
	MaxEntries    int
	MaxPerIssuer  int
	DefaultWindow time.Duration
}

// AssertionSeen is one registered assertion identity with its first sighting
// time and the expiry of the replay window it occupies.
type AssertionSeen struct {
	IssuerID    string
	AssertionID string
	SeenAt      time.Time
	ExpiresAt   time.Time
	Sequence    int
}

// AssertionDecision is the outcome of one admission attempt.
type AssertionDecision struct {
	IssuerID    string
	AssertionID string
	Accepted    bool
	Replayed    bool
	Reason      string
	SeenAt      time.Time
	ExpiresAt   time.Time
	Sequence    int
}

// IssuerBucket is the per-issuer summary of the live records.
type IssuerBucket struct {
	IssuerID       string
	Count          int
	EarliestExpiry time.Time
	LatestSeen     time.Time
}

// AssertionReplayCache keeps the seen assertion identities of every issuer and
// decides whether an assertion may be admitted once more.
type AssertionReplayCache struct {
	cfg AssertionCacheConfig
	now time.Time
	mu  sync.Mutex
}

// NewAssertionReplayCache builds an empty cache with the given limits.
func NewAssertionReplayCache(cfg AssertionCacheConfig) *AssertionReplayCache {
	return &AssertionReplayCache{cfg: cfg}
}

// Config returns the limits the cache was built with.
func (c *AssertionReplayCache) Config() AssertionCacheConfig {
	return c.cfg
}

// SetNow moves the logical clock used for window comparison.
func (c *AssertionReplayCache) SetNow(now time.Time) {
	c.now = now
}

// Admit registers one assertion identity and reports whether it was the first
// sighting inside its window.
func (c *AssertionReplayCache) Admit(issuerID, assertionID string, expiresAt time.Time) (AssertionDecision, error) {
	return AssertionDecision{}, errNotImplemented
}

// Seen reports the live record of one assertion identity.
func (c *AssertionReplayCache) Seen(issuerID, assertionID string) (AssertionSeen, bool) {
	return AssertionSeen{}, false
}

// SweepExpired drops every record whose window is over and returns the count.
func (c *AssertionReplayCache) SweepExpired() int {
	return 0
}

// PurgeIssuer drops every record of one issuer and returns the count.
func (c *AssertionReplayCache) PurgeIssuer(issuerID string) int {
	return 0
}

// CountIssuer returns the number of live records of one issuer.
func (c *AssertionReplayCache) CountIssuer(issuerID string) int {
	return 0
}

// Count returns the number of live records in the cache.
func (c *AssertionReplayCache) Count() int {
	return 0
}

// IssuerBuckets lists the live per-issuer summary ordered by issuer identity.
func (c *AssertionReplayCache) IssuerBuckets() []IssuerBucket {
	return nil
}

// Snapshot exports the configuration, the sequence watermark and every live
// record.
func (c *AssertionReplayCache) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole cache content from one snapshot.
func (c *AssertionReplayCache) Restore(data []byte) error {
	return errNotImplemented
}
