package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidPrefix  = errors.New("invalid source prefix")
	ErrInvalidSource  = errors.New("invalid source address")
	ErrInvalidShare   = errors.New("invalid bucket share")
	ErrInvalidLeaseID = errors.New("invalid lease identifier")
	ErrBucketExists   = errors.New("source bucket already registered")
	ErrBucketNotFound = errors.New("source bucket not found")
	ErrBucketLimit    = errors.New("source bucket limit reached")
	ErrLeaseExists    = errors.New("connection lease already recorded")
	ErrLeaseNotFound  = errors.New("connection lease not found")
	ErrLeaseState     = errors.New("connection lease state conflict")
	ErrShareExhausted = errors.New("bucket share exhausted")
	ErrBucketBlocked  = errors.New("source bucket blocked")
	ErrTableFull      = errors.New("half-open table full")
	ErrBadSnapshot    = errors.New("malformed backlog snapshot")
)

// Bucket states.
const (
	BucketNormal  = "normal"
	BucketLimited = "limited"
	BucketBlocked = "blocked"
)

// Lease states.
const (
	LeaseHalfOpen    = "half_open"
	LeaseEstablished = "established"
	LeaseDiscarded   = "discarded"
)

// Discard reasons.
const (
	DiscardReleased = "released"
	DiscardEvicted  = "evicted"
)

// SynBudgetConfig carries the hard limits of the half-open budget.
type SynBudgetConfig struct {
	MaxHalfOpen       int
	MaxBuckets        int
	MaxSharePerBucket int
	PrefixOctets      int
	DefaultShare      int
}

// BucketState is the accounting of one source prefix bucket.
type BucketState struct {
	Prefix             string
	Share              int
	HalfOpen           int
	Established        int
	State              string
	LastEstablishedSeq uint64
}

// SynLease is one half-open connection placeholder.
type SynLease struct {
	ID             string
	Prefix         string
	Source         string
	State          string
	Sequence       uint64
	RemainingShare int
	DiscardReason  string
}

// TableUsage is the aggregate half-open table occupancy.
type TableUsage struct {
	Limit       int
	HalfOpen    int
	Free        int
	Buckets     int
	Established int
	Evictions   int
}

// EvictionRecord describes one half-open lease removed to admit another.
type EvictionRecord struct {
	LeaseID  string
	Prefix   string
	Admitted string
	Sequence uint64
}

// SynBacklogBudget owns the half-open table, its source buckets and the
// eviction history.
type SynBacklogBudget struct {
	cfg SynBudgetConfig
	mu  sync.Mutex
}

// NewSynBacklogBudget builds an empty half-open budget with the given limits.
func NewSynBacklogBudget(cfg SynBudgetConfig) *SynBacklogBudget {
	return &SynBacklogBudget{cfg: cfg}
}

// Config returns the limits the budget was built with.
func (b *SynBacklogBudget) Config() SynBudgetConfig {
	return b.cfg
}

// SetPrefixOctets changes the octet count used for auto-created buckets.
func (b *SynBacklogBudget) SetPrefixOctets(octets int) error {
	return errNotImplemented
}

// RegisterBucket adds one explicit source prefix bucket with a share.
func (b *SynBacklogBudget) RegisterBucket(prefix string, share int) (BucketState, error) {
	return BucketState{}, errNotImplemented
}

// AdjustShare changes the share of one registered bucket.
func (b *SynBacklogBudget) AdjustShare(prefix string, share int) (BucketState, error) {
	return BucketState{}, errNotImplemented
}

// Reserve takes one half-open slot for a source address.
func (b *SynBacklogBudget) Reserve(leaseID, source string) (SynLease, error) {
	return SynLease{}, errNotImplemented
}

// Establish moves one half-open lease to the established state.
func (b *SynBacklogBudget) Establish(leaseID string) (SynLease, error) {
	return SynLease{}, errNotImplemented
}

// Discard releases one half-open lease and records the discard reason.
func (b *SynBacklogBudget) Discard(leaseID string) (SynLease, error) {
	return SynLease{}, errNotImplemented
}

// Bucket returns one bucket record by exact prefix.
func (b *SynBacklogBudget) Bucket(prefix string) (BucketState, bool) {
	return BucketState{}, false
}

// Lease returns one lease record by identifier.
func (b *SynBacklogBudget) Lease(leaseID string) (SynLease, bool) {
	return SynLease{}, false
}

// Usage reports the current table occupancy.
func (b *SynBacklogBudget) Usage() TableUsage {
	return TableUsage{}
}

// Evictions lists the leases removed to admit other reservations.
func (b *SynBacklogBudget) Evictions() []EvictionRecord {
	return nil
}

// Snapshot exports buckets, leases and eviction history.
func (b *SynBacklogBudget) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (b *SynBacklogBudget) Restore(data []byte) error {
	return errNotImplemented
}
