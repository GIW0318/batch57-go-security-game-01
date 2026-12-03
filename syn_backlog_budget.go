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

const snapshotFormatVersion = 1

type bucketEntry struct {
	state  BucketState
	octets []int
}

type snapshotPayload struct {
	Version      int              `json:"version"`
	NextSequence uint64           `json:"next_sequence"`
	PrefixOctets int              `json:"prefix_octets"`
	Buckets      []BucketState    `json:"buckets"`
	Leases       []SynLease       `json:"leases"`
	Evictions    []EvictionRecord `json:"evictions"`
}

// SynBacklogBudget owns the half-open table, its source buckets and the
// eviction history.
type SynBacklogBudget struct {
	cfg          SynBudgetConfig
	mu           sync.Mutex
	buckets      map[string]*bucketEntry
	leases       map[string]SynLease
	evictions    []EvictionRecord
	nextSequence uint64
}

// NewSynBacklogBudget builds an empty half-open budget with the given limits.
func NewSynBacklogBudget(cfg SynBudgetConfig) *SynBacklogBudget {
	return &SynBacklogBudget{
		cfg:       cfg,
		buckets:   make(map[string]*bucketEntry),
		leases:    make(map[string]SynLease),
		evictions: make([]EvictionRecord, 0),
	}
}

// Config returns the limits the budget was built with.
func (b *SynBacklogBudget) Config() SynBudgetConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// SetPrefixOctets changes the octet count used for auto-created buckets.
func (b *SynBacklogBudget) SetPrefixOctets(octets int) error {
	if octets < 1 || octets > 4 {
		return ErrInvalidPrefix
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg.PrefixOctets = octets
	return nil
}

// RegisterBucket adds one explicit source prefix bucket with a share.
func (b *SynBacklogBudget) RegisterBucket(prefix string, share int) (BucketState, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	octets, err := parseDottedOctets(prefix, 1, 4, ErrInvalidPrefix)
	if err != nil {
		return BucketState{}, err
	}
	if share < 0 || share > b.cfg.MaxSharePerBucket {
		return BucketState{}, ErrInvalidShare
	}
	if _, exists := b.buckets[prefix]; exists {
		return BucketState{}, ErrBucketExists
	}
	if len(b.buckets) >= b.cfg.MaxBuckets {
		return BucketState{}, ErrBucketLimit
	}

	b.buckets[prefix] = &bucketEntry{
		octets: octets,
		state: BucketState{
			Prefix: prefix,
			Share:  share,
			State:  deriveBucketState(share, 0),
		},
	}
	return b.bucketViewLocked(prefix), nil
}

// AdjustShare changes the share of one registered bucket.
func (b *SynBacklogBudget) AdjustShare(prefix string, share int) (BucketState, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	bucket, exists := b.buckets[prefix]
	if !exists {
		return BucketState{}, ErrBucketNotFound
	}
	if share < 0 || share > b.cfg.MaxSharePerBucket {
		return BucketState{}, ErrInvalidShare
	}

	bucket.state.Share = share
	bucket.state.State = deriveBucketState(share, bucket.state.HalfOpen)
	return b.bucketViewLocked(prefix), nil
}

// Reserve takes one half-open slot for a source address.
func (b *SynBacklogBudget) Reserve(leaseID, source string) (SynLease, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if leaseID == "" {
		return SynLease{}, ErrInvalidLeaseID
	}
	if _, exists := b.leases[leaseID]; exists {
		return SynLease{}, ErrLeaseExists
	}

	sourceOctets, err := parseDottedOctets(source, 4, 4, ErrInvalidSource)
	if err != nil {
		return SynLease{}, err
	}

	targetPrefix := b.matchBucketLocked(sourceOctets)
	var target *bucketEntry
	isNewBucket := false

	if targetPrefix == "" {
		octetCount := b.cfg.PrefixOctets
		if octetCount < 1 {
			octetCount = 1
		} else if octetCount > 4 {
			octetCount = 4
		}
		targetPrefix = formatOctets(sourceOctets[:octetCount])

		if existing, exists := b.buckets[targetPrefix]; exists {
			target = existing
		} else {
			if len(b.buckets) >= b.cfg.MaxBuckets {
				return SynLease{}, ErrBucketLimit
			}
			defaultShare := b.cfg.DefaultShare
			if defaultShare < 0 || defaultShare > b.cfg.MaxSharePerBucket {
				return SynLease{}, ErrInvalidShare
			}
			target = &bucketEntry{
				octets: append([]int(nil), sourceOctets[:octetCount]...),
				state: BucketState{
					Prefix: targetPrefix,
					Share:  defaultShare,
					State:  deriveBucketState(defaultShare, 0),
				},
			}
			isNewBucket = true
		}
	} else {
		target = b.buckets[targetPrefix]
	}

	if target.state.Share == 0 {
		return SynLease{}, ErrBucketBlocked
	}
	if target.state.HalfOpen >= target.state.Share {
		return SynLease{}, ErrShareExhausted
	}

	if b.countHalfOpenLocked() >= b.cfg.MaxHalfOpen {
		evictionPrefix := b.selectEvictionBucketLocked(targetPrefix)
		if evictionPrefix == "" || !b.evictOldestHalfOpenLocked(evictionPrefix, leaseID) {
			return SynLease{}, ErrTableFull
		}
	}

	if isNewBucket {
		b.buckets[targetPrefix] = target
	}

	b.nextSequence++
	target.state.HalfOpen++
	target.state.State = deriveBucketState(target.state.Share, target.state.HalfOpen)

	lease := SynLease{
		ID:             leaseID,
		Prefix:         targetPrefix,
		Source:         source,
		State:          LeaseHalfOpen,
		Sequence:       b.nextSequence,
		RemainingShare: target.state.Share - target.state.HalfOpen,
	}
	b.leases[leaseID] = lease
	return lease, nil
}

// Establish moves one half-open lease to the established state.
func (b *SynBacklogBudget) Establish(leaseID string) (SynLease, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	lease, exists := b.leases[leaseID]
	if !exists {
		return SynLease{}, ErrLeaseNotFound
	}
	if lease.State != LeaseHalfOpen {
		return SynLease{}, ErrLeaseState
	}

	bucket, exists := b.buckets[lease.Prefix]
	if !exists {
		return SynLease{}, ErrBadSnapshot
	}

	lease.State = LeaseEstablished
	bucket.state.HalfOpen--
	bucket.state.Established++
	bucket.state.LastEstablishedSeq = lease.Sequence
	lease.RemainingShare = bucket.state.Share - bucket.state.HalfOpen

	b.leases[leaseID] = lease
	bucket.state.State = deriveBucketState(bucket.state.Share, bucket.state.HalfOpen)
	return lease, nil
}

// Discard releases one half-open lease and records the discard reason.
func (b *SynBacklogBudget) Discard(leaseID string) (SynLease, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	lease, exists := b.leases[leaseID]
	if !exists {
		return SynLease{}, ErrLeaseNotFound
	}
	if lease.State == LeaseDiscarded {
		return lease, nil
	}
	if lease.State != LeaseHalfOpen {
		return SynLease{}, ErrLeaseState
	}

	bucket, exists := b.buckets[lease.Prefix]
	if !exists {
		return SynLease{}, ErrBadSnapshot
	}

	lease.State = LeaseDiscarded
	lease.DiscardReason = DiscardReleased
	bucket.state.HalfOpen--
	lease.RemainingShare = bucket.state.Share - bucket.state.HalfOpen

	b.leases[leaseID] = lease
	bucket.state.State = deriveBucketState(bucket.state.Share, bucket.state.HalfOpen)
	return lease, nil
}

// Bucket returns one bucket record by exact prefix.
func (b *SynBacklogBudget) Bucket(prefix string) (BucketState, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	_, exists := b.buckets[prefix]
	if !exists {
		return BucketState{}, false
	}
	return b.bucketViewLocked(prefix), true
}

// Lease returns one lease record by identifier.
func (b *SynBacklogBudget) Lease(leaseID string) (SynLease, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	lease, exists := b.leases[leaseID]
	if !exists {
		return SynLease{}, false
	}
	return lease, true
}

// Usage reports the current table occupancy.
func (b *SynBacklogBudget) Usage() TableUsage {
	b.mu.Lock()
	defer b.mu.Unlock()

	usage := TableUsage{
		Limit:     b.cfg.MaxHalfOpen,
		Buckets:   len(b.buckets),
		Evictions: len(b.evictions),
	}
	for _, bucket := range b.buckets {
		usage.HalfOpen += bucket.state.HalfOpen
		usage.Established += bucket.state.Established
	}
	usage.Free = usage.Limit - usage.HalfOpen
	return usage
}

// Evictions lists the leases removed to admit other reservations.
func (b *SynBacklogBudget) Evictions() []EvictionRecord {
	b.mu.Lock()
	defer b.mu.Unlock()

	records := make([]EvictionRecord, len(b.evictions))
	copy(records, b.evictions)
	return records
}

// Snapshot exports buckets, leases and eviction history.
func (b *SynBacklogBudget) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	prefixes := make([]string, 0, len(b.buckets))
	for prefix := range b.buckets {
		prefixes = append(prefixes, prefix)
	}
	sort.Strings(prefixes)

	leaseIDs := make([]string, 0, len(b.leases))
	for leaseID := range b.leases {
		leaseIDs = append(leaseIDs, leaseID)
	}
	sort.Strings(leaseIDs)

	payload := snapshotPayload{
		Version:      snapshotFormatVersion,
		NextSequence: b.nextSequence,
		PrefixOctets: b.cfg.PrefixOctets,
		Buckets:      make([]BucketState, 0, len(prefixes)),
		Leases:       make([]SynLease, 0, len(leaseIDs)),
		Evictions:    append([]EvictionRecord(nil), b.evictions...),
	}
	for _, prefix := range prefixes {
		payload.Buckets = append(payload.Buckets, b.bucketViewLocked(prefix))
	}
	for _, leaseID := range leaseIDs {
		payload.Leases = append(payload.Leases, b.leases[leaseID])
	}

	return json.Marshal(payload)
}

// Restore loads a snapshot atomically.
func (b *SynBacklogBudget) Restore(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil || payload.Version != snapshotFormatVersion {
		return ErrBadSnapshot
	}

	candidateBuckets := make(map[string]*bucketEntry, len(payload.Buckets))
	for _, bucketState := range payload.Buckets {
		octets, err := parseDottedOctets(bucketState.Prefix, 1, 4, ErrBadSnapshot)
		if err != nil {
			return ErrBadSnapshot
		}
		if bucketState.Share < 0 || bucketState.Share > b.cfg.MaxSharePerBucket {
			return ErrBadSnapshot
		}
		if bucketState.HalfOpen < 0 || bucketState.Established < 0 {
			return ErrBadSnapshot
		}
		if _, exists := candidateBuckets[bucketState.Prefix]; exists {
			return ErrBadSnapshot
		}
		candidateBuckets[bucketState.Prefix] = &bucketEntry{
			octets: octets,
			state:  bucketState,
		}
	}
	if len(candidateBuckets) > b.cfg.MaxBuckets {
		return ErrBadSnapshot
	}
	if payload.PrefixOctets < 1 || payload.PrefixOctets > 4 {
		return ErrBadSnapshot
	}

	candidateLeases := make(map[string]SynLease, len(payload.Leases))
	bucketHalfOpen := make(map[string]int, len(candidateBuckets))
	bucketEstablished := make(map[string]int, len(candidateBuckets))
	bucketLastEstablished := make(map[string]uint64, len(candidateBuckets))
	seenSequences := make(map[uint64]bool, len(payload.Leases))
	maxSequence := uint64(0)
	totalHalfOpen := 0

	for _, lease := range payload.Leases {
		if lease.ID == "" {
			return ErrBadSnapshot
		}
		if _, exists := candidateLeases[lease.ID]; exists {
			return ErrBadSnapshot
		}
		sourceOctets, err := parseDottedOctets(lease.Source, 4, 4, ErrBadSnapshot)
		if err != nil {
			return ErrBadSnapshot
		}
		bucket, exists := candidateBuckets[lease.Prefix]
		if !exists || !prefixMatches(bucket.octets, sourceOctets) {
			return ErrBadSnapshot
		}
		if lease.Sequence == 0 || seenSequences[lease.Sequence] {
			return ErrBadSnapshot
		}
		seenSequences[lease.Sequence] = true
		if lease.Sequence > maxSequence {
			maxSequence = lease.Sequence
		}

		switch lease.State {
		case LeaseHalfOpen:
			if lease.DiscardReason != "" {
				return ErrBadSnapshot
			}
			bucketHalfOpen[lease.Prefix]++
			totalHalfOpen++
		case LeaseEstablished:
			if lease.DiscardReason != "" {
				return ErrBadSnapshot
			}
			bucketEstablished[lease.Prefix]++
			if lease.Sequence > bucketLastEstablished[lease.Prefix] {
				bucketLastEstablished[lease.Prefix] = lease.Sequence
			}
		case LeaseDiscarded:
			if lease.DiscardReason != DiscardReleased && lease.DiscardReason != DiscardEvicted {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}

		candidateLeases[lease.ID] = lease
	}

	if totalHalfOpen > b.cfg.MaxHalfOpen {
		return ErrBadSnapshot
	}
	if payload.NextSequence < maxSequence {
		return ErrBadSnapshot
	}

	for prefix, bucket := range candidateBuckets {
		if bucket.state.HalfOpen != bucketHalfOpen[prefix] ||
			bucket.state.Established != bucketEstablished[prefix] {
			return ErrBadSnapshot
		}
		bucket.state.HalfOpen = bucketHalfOpen[prefix]
		bucket.state.Established = bucketEstablished[prefix]
		bucket.state.LastEstablishedSeq = bucketLastEstablished[prefix]
		bucket.state.State = deriveBucketState(bucket.state.Share, bucket.state.HalfOpen)
	}

	recordedVictims := make(map[string]bool, len(payload.Evictions))
	for _, record := range payload.Evictions {
		victim, exists := candidateLeases[record.LeaseID]
		if !exists {
			return ErrBadSnapshot
		}
		if victim.State != LeaseDiscarded || victim.DiscardReason != DiscardEvicted {
			return ErrBadSnapshot
		}
		if record.Prefix != victim.Prefix || record.Sequence != victim.Sequence {
			return ErrBadSnapshot
		}
		if record.LeaseID == record.Admitted {
			return ErrBadSnapshot
		}
		if _, exists := candidateLeases[record.Admitted]; !exists {
			return ErrBadSnapshot
		}
		if recordedVictims[record.LeaseID] {
			return ErrBadSnapshot
		}
		recordedVictims[record.LeaseID] = true
	}

	evictedLeaseCount := 0
	for _, lease := range candidateLeases {
		if lease.State == LeaseDiscarded && lease.DiscardReason == DiscardEvicted {
			evictedLeaseCount++
			if !recordedVictims[lease.ID] {
				return ErrBadSnapshot
			}
		}
	}
	if evictedLeaseCount != len(payload.Evictions) {
		return ErrBadSnapshot
	}

	b.cfg.PrefixOctets = payload.PrefixOctets
	b.buckets = candidateBuckets
	b.leases = candidateLeases
	b.evictions = append([]EvictionRecord(nil), payload.Evictions...)
	b.nextSequence = payload.NextSequence
	return nil
}

func parseDottedOctets(value string, minSegments, maxSegments int, invalid error) ([]int, error) {
	segments := strings.Split(value, ".")
	if len(segments) < minSegments || len(segments) > maxSegments {
		return nil, invalid
	}

	octets := make([]int, 0, len(segments))
	for _, segment := range segments {
		if segment == "" || len(segment) > 3 {
			return nil, invalid
		}

		octet := 0
		for _, character := range segment {
			if character < '0' || character > '9' {
				return nil, invalid
			}
			octet = octet*10 + int(character-'0')
			if octet > 255 {
				return nil, invalid
			}
		}
		octets = append(octets, octet)
	}
	return octets, nil
}

func formatOctets(octets []int) string {
	segments := make([]string, len(octets))
	for index, octet := range octets {
		segments[index] = strconv.Itoa(octet)
	}
	return strings.Join(segments, ".")
}

func prefixMatches(prefixOctets, sourceOctets []int) bool {
	if len(prefixOctets) > len(sourceOctets) {
		return false
	}
	for index, octet := range prefixOctets {
		if octet != sourceOctets[index] {
			return false
		}
	}
	return true
}

func deriveBucketState(share, halfOpen int) string {
	if share == 0 {
		return BucketBlocked
	}
	if halfOpen >= share {
		return BucketLimited
	}
	return BucketNormal
}

func (b *SynBacklogBudget) countHalfOpenLocked() int {
	total := 0
	for _, bucket := range b.buckets {
		total += bucket.state.HalfOpen
	}
	return total
}

func (b *SynBacklogBudget) matchBucketLocked(sourceOctets []int) string {
	matchedPrefix := ""
	matchedLength := 0

	for prefix, bucket := range b.buckets {
		if len(bucket.octets) > len(sourceOctets) {
			continue
		}
		if prefixMatches(bucket.octets, sourceOctets) && len(bucket.octets) > matchedLength {
			matchedPrefix = prefix
			matchedLength = len(bucket.octets)
		}
	}
	return matchedPrefix
}

func (b *SynBacklogBudget) bucketViewLocked(prefix string) BucketState {
	bucket := b.buckets[prefix]
	view := bucket.state
	view.State = deriveBucketState(view.Share, view.HalfOpen)
	return view
}

func (b *SynBacklogBudget) selectEvictionBucketLocked(applicantPrefix string) string {
	candidates := make([]*bucketEntry, 0, len(b.buckets))
	for prefix, bucket := range b.buckets {
		if prefix == applicantPrefix || bucket.state.HalfOpen == 0 {
			continue
		}
		candidates = append(candidates, bucket)
	}

	sort.Slice(candidates, func(i, j int) bool {
		left := candidates[i].state
		right := candidates[j].state
		if left.HalfOpen != right.HalfOpen {
			return left.HalfOpen > right.HalfOpen
		}
		if left.LastEstablishedSeq != right.LastEstablishedSeq {
			return left.LastEstablishedSeq < right.LastEstablishedSeq
		}
		return left.Prefix < right.Prefix
	})

	if len(candidates) == 0 {
		return ""
	}
	return candidates[0].state.Prefix
}

func (b *SynBacklogBudget) evictOldestHalfOpenLocked(prefix, admittedID string) bool {
	var victim SynLease
	found := false

	for _, lease := range b.leases {
		if lease.Prefix != prefix || lease.State != LeaseHalfOpen {
			continue
		}
		if !found || lease.Sequence < victim.Sequence {
			victim = lease
			found = true
		}
	}
	if !found {
		return false
	}

	victim.State = LeaseDiscarded
	victim.DiscardReason = DiscardEvicted
	b.leases[victim.ID] = victim

	bucket := b.buckets[prefix]
	bucket.state.HalfOpen--
	bucket.state.State = deriveBucketState(bucket.state.Share, bucket.state.HalfOpen)

	b.evictions = append(b.evictions, EvictionRecord{
		LeaseID:  victim.ID,
		Prefix:   prefix,
		Admitted: admittedID,
		Sequence: victim.Sequence,
	})
	return true
}
