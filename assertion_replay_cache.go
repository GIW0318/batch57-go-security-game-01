package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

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

// snapshotFormat marks payloads produced and consumed by this cache.
const snapshotFormat = "assertion-replay-cache/v1"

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

// assertionKey is the composite identity of one assertion. The issuer scopes
// the assertion number so equal numbers from different issuers never collide.
type assertionKey struct {
	issuerID    string
	assertionID string
}

// assertionRecord is one live entry of the replay cache.
type assertionRecord struct {
	seenAt    time.Time
	expiresAt time.Time
	sequence  int
}

// snapshotConfig is the on-the-wire shape of AssertionCacheConfig.
type snapshotConfig struct {
	MaxEntries        int   `json:"max_entries"`
	MaxPerIssuer      int   `json:"max_per_issuer"`
	DefaultWindowNano int64 `json:"default_window_nano"`
}

// snapshotRecord is the on-the-wire shape of one live record.
type snapshotRecord struct {
	IssuerID    string    `json:"issuer_id"`
	AssertionID string    `json:"assertion_id"`
	SeenAt      time.Time `json:"seen_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	Sequence    int       `json:"sequence"`
}

// snapshotPayload is the full on-the-wire shape of one snapshot.
type snapshotPayload struct {
	Format   string           `json:"format"`
	Config   snapshotConfig   `json:"config"`
	Sequence int              `json:"sequence"`
	Records  []snapshotRecord `json:"records"`
}

// AssertionReplayCache keeps the seen assertion identities of every issuer and
// decides whether an assertion may be admitted once more.
type AssertionReplayCache struct {
	cfg       AssertionCacheConfig
	now       time.Time
	sequence  int
	records   map[assertionKey]assertionRecord
	perIssuer map[string]int
	mu        sync.Mutex
}

// NewAssertionReplayCache builds an empty cache with the given limits.
func NewAssertionReplayCache(cfg AssertionCacheConfig) *AssertionReplayCache {
	return &AssertionReplayCache{
		cfg:       cfg,
		records:   make(map[assertionKey]assertionRecord),
		perIssuer: make(map[string]int),
	}
}

// Config returns the limits the cache was built with.
func (c *AssertionReplayCache) Config() AssertionCacheConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// SetNow moves the logical clock used for window comparison.
func (c *AssertionReplayCache) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// Admit registers one assertion identity and reports whether it was the first
// sighting inside its window.
func (c *AssertionReplayCache) Admit(issuerID, assertionID string, expiresAt time.Time) (AssertionDecision, error) {
	if strings.TrimSpace(issuerID) == "" || strings.TrimSpace(assertionID) == "" {
		return AssertionDecision{}, ErrInvalidAssertion
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTime()
	c.sweepExpiredLocked(now)

	if expiresAt.IsZero() {
		expiresAt = now.Add(c.cfg.DefaultWindow)
	}
	if !expiresAt.After(now) {
		return AssertionDecision{}, ErrExpiredAssertion
	}

	key := assertionKey{issuerID: issuerID, assertionID: assertionID}
	if record, ok := c.records[key]; ok {
		return c.decisionFromRecord(key, record, false), nil
	}

	if c.cfg.MaxEntries > 0 && len(c.records) >= c.cfg.MaxEntries {
		return AssertionDecision{}, ErrCacheFull
	}
	if c.cfg.MaxPerIssuer > 0 && c.perIssuer[issuerID] >= c.cfg.MaxPerIssuer {
		return AssertionDecision{}, ErrCacheFull
	}

	c.sequence++
	record := assertionRecord{
		seenAt:    now,
		expiresAt: expiresAt,
		sequence:  c.sequence,
	}
	c.records[key] = record
	c.perIssuer[issuerID]++
	return c.decisionFromRecord(key, record, true), nil
}

// Seen reports the live record of one assertion identity.
func (c *AssertionReplayCache) Seen(issuerID, assertionID string) (AssertionSeen, bool) {
	if strings.TrimSpace(issuerID) == "" || strings.TrimSpace(assertionID) == "" {
		return AssertionSeen{}, false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTime()
	c.sweepExpiredLocked(now)

	key := assertionKey{issuerID: issuerID, assertionID: assertionID}
	record, ok := c.records[key]
	if !ok {
		return AssertionSeen{}, false
	}
	return AssertionSeen{
		IssuerID:    issuerID,
		AssertionID: assertionID,
		SeenAt:      record.seenAt,
		ExpiresAt:   record.expiresAt,
		Sequence:    record.sequence,
	}, true
}

// SweepExpired drops every record whose window is over and returns the count.
func (c *AssertionReplayCache) SweepExpired() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sweepExpiredLocked(c.currentTime())
}

// PurgeIssuer drops every record of one issuer and returns the count.
func (c *AssertionReplayCache) PurgeIssuer(issuerID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTime()
	c.sweepExpiredLocked(now)

	count := c.perIssuer[issuerID]
	if count == 0 {
		return 0
	}
	for key := range c.records {
		if key.issuerID == issuerID {
			delete(c.records, key)
		}
	}
	delete(c.perIssuer, issuerID)
	return count
}

// CountIssuer returns the number of live records of one issuer.
func (c *AssertionReplayCache) CountIssuer(issuerID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTime()
	c.sweepExpiredLocked(now)
	return c.perIssuer[issuerID]
}

// Count returns the number of live records in the cache.
func (c *AssertionReplayCache) Count() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTime()
	c.sweepExpiredLocked(now)
	return len(c.records)
}

// IssuerBuckets lists the live per-issuer summary ordered by issuer identity.
func (c *AssertionReplayCache) IssuerBuckets() []IssuerBucket {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTime()
	c.sweepExpiredLocked(now)

	buckets := make([]IssuerBucket, 0, len(c.perIssuer))
	for issuerID, count := range c.perIssuer {
		bucket := IssuerBucket{IssuerID: issuerID, Count: count}
		for key, record := range c.records {
			if key.issuerID != issuerID {
				continue
			}
			if bucket.EarliestExpiry.IsZero() || record.expiresAt.Before(bucket.EarliestExpiry) {
				bucket.EarliestExpiry = record.expiresAt
			}
			if record.seenAt.After(bucket.LatestSeen) {
				bucket.LatestSeen = record.seenAt
			}
		}
		buckets = append(buckets, bucket)
	}
	sort.Slice(buckets, func(i, j int) bool {
		return buckets[i].IssuerID < buckets[j].IssuerID
	})
	return buckets
}

// Snapshot exports the configuration, the sequence watermark and every live
// record.
func (c *AssertionReplayCache) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTime()
	c.sweepExpiredLocked(now)

	keys := make([]assertionKey, 0, len(c.records))
	for key := range c.records {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].issuerID != keys[j].issuerID {
			return keys[i].issuerID < keys[j].issuerID
		}
		return keys[i].assertionID < keys[j].assertionID
	})

	records := make([]snapshotRecord, 0, len(keys))
	for _, key := range keys {
		record := c.records[key]
		records = append(records, snapshotRecord{
			IssuerID:    key.issuerID,
			AssertionID: key.assertionID,
			SeenAt:      record.seenAt,
			ExpiresAt:   record.expiresAt,
			Sequence:    record.sequence,
		})
	}

	payload := snapshotPayload{
		Format: snapshotFormat,
		Config: snapshotConfig{
			MaxEntries:        c.cfg.MaxEntries,
			MaxPerIssuer:      c.cfg.MaxPerIssuer,
			DefaultWindowNano: int64(c.cfg.DefaultWindow),
		},
		Sequence: c.sequence,
		Records:  records,
	}
	return json.Marshal(payload)
}

// Restore replaces the whole cache content from one snapshot.
func (c *AssertionReplayCache) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat {
		return ErrBadSnapshot
	}
	if payload.Config.MaxEntries < 0 || payload.Config.MaxPerIssuer < 0 || payload.Config.DefaultWindowNano < 0 {
		return ErrBadSnapshot
	}
	if payload.Sequence < 0 {
		return ErrBadSnapshot
	}

	now := c.currentTime()
	records := make(map[assertionKey]assertionRecord, len(payload.Records))
	perIssuer := make(map[string]int)
	watermark := 0

	for _, entry := range payload.Records {
		if strings.TrimSpace(entry.IssuerID) == "" || strings.TrimSpace(entry.AssertionID) == "" {
			return ErrBadSnapshot
		}
		if entry.Sequence <= 0 || entry.Sequence > payload.Sequence {
			return ErrBadSnapshot
		}
		if entry.Sequence > watermark {
			watermark = entry.Sequence
		}
		if !entry.ExpiresAt.After(entry.SeenAt) {
			return ErrBadSnapshot
		}
		if !entry.ExpiresAt.After(now) {
			continue
		}
		key := assertionKey{issuerID: entry.IssuerID, assertionID: entry.AssertionID}
		if _, exists := records[key]; exists {
			return ErrBadSnapshot
		}
		records[key] = assertionRecord{
			seenAt:    entry.SeenAt,
			expiresAt: entry.ExpiresAt,
			sequence:  entry.Sequence,
		}
		perIssuer[entry.IssuerID]++
	}

	if payload.Config.MaxEntries > 0 && len(records) > payload.Config.MaxEntries {
		return ErrBadSnapshot
	}
	if payload.Config.MaxPerIssuer > 0 {
		for _, count := range perIssuer {
			if count > payload.Config.MaxPerIssuer {
				return ErrBadSnapshot
			}
		}
	}

	c.cfg = AssertionCacheConfig{
		MaxEntries:    payload.Config.MaxEntries,
		MaxPerIssuer:  payload.Config.MaxPerIssuer,
		DefaultWindow: time.Duration(payload.Config.DefaultWindowNano),
	}
	c.sequence = payload.Sequence
	c.records = records
	c.perIssuer = perIssuer
	return nil
}

// currentTime returns the logical clock, falling back to wall time when it was
// never set.
func (c *AssertionReplayCache) currentTime() time.Time {
	if c.now.IsZero() {
		return time.Now()
	}
	return c.now
}

// sweepExpiredLocked removes every record whose window is no longer live.
func (c *AssertionReplayCache) sweepExpiredLocked(now time.Time) int {
	removed := 0
	for key, record := range c.records {
		if record.expiresAt.After(now) {
			continue
		}
		delete(c.records, key)
		removed++
		c.perIssuer[key.issuerID]--
		if c.perIssuer[key.issuerID] <= 0 {
			delete(c.perIssuer, key.issuerID)
		}
	}
	return removed
}

// decisionFromRecord projects one stored record into an admission decision.
func (c *AssertionReplayCache) decisionFromRecord(key assertionKey, record assertionRecord, accepted bool) AssertionDecision {
	decision := AssertionDecision{
		IssuerID:    key.issuerID,
		AssertionID: key.assertionID,
		Accepted:    accepted,
		Replayed:    !accepted,
		SeenAt:      record.seenAt,
		ExpiresAt:   record.expiresAt,
		Sequence:    record.sequence,
	}
	if accepted {
		decision.Reason = ReasonRegistered
	} else {
		decision.Reason = ReasonAlreadySeen
	}
	return decision
}
