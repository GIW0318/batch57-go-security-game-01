package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidPool        = errors.New("invalid address pool")
	ErrPoolExists         = errors.New("address pool already exists")
	ErrPoolNotFound       = errors.New("address pool not found")
	ErrPoolLimit          = errors.New("address pool limit reached")
	ErrInvalidAddress     = errors.New("invalid address")
	ErrAddressExists      = errors.New("address already registered")
	ErrAddressNotFound    = errors.New("address not found")
	ErrAddressUnavailable = errors.New("address unavailable")
	ErrNoFreeAddress      = errors.New("no free address")
	ErrInvalidClient      = errors.New("invalid client identifier")
	ErrInvalidTTL         = errors.New("invalid lease duration")
	ErrLeaseNotFound      = errors.New("lease not found")
	ErrLeaseState         = errors.New("lease state conflict")
	ErrLeaseExpired       = errors.New("lease expired")
	ErrBadSnapshot        = errors.New("malformed lease snapshot")
)

// Lease states.
const (
	LeaseOffered    = "offered"
	LeaseBound      = "bound"
	LeaseRenewing   = "renewing"
	LeaseExpired    = "expired"
	LeaseReleased   = "released"
	LeaseConflicted = "conflicted"
)

// QuarantineReasonConflict is the reason recorded for a conflict probe.
const QuarantineReasonConflict = "conflict_probe"

// LeaseConfig carries the hard limits of the address lease module.
type LeaseConfig struct {
	MaxPools      int
	MaxPoolSize   int
	MaxTTL        time.Duration
	QuarantineTTL time.Duration
}

// PoolState is the current allocation counters of one address pool.
type PoolState struct {
	ID          string
	Total       int
	Free        int
	Offered     int
	Bound       int
	Quarantined int
}

// Lease is one address lease held by a client identifier.
type Lease struct {
	ID           string
	PoolID       string
	ClientID     string
	Address      string
	State        string
	OfferedAt    time.Time
	BoundAt      time.Time
	FirstBoundAt time.Time
	ExpiresAt    time.Time
	ReleasedAt   time.Time
}

// QuarantineRecord is one conflict-probed address kept out of allocation.
type QuarantineRecord struct {
	Address string
	PoolID  string
	Reason  string
	Since   time.Time
	Until   time.Time
}

type poolEntry struct {
	id        string
	addresses []string
}

type snapshotEntry struct {
	Version     int                `json:"version"`
	NextLeaseID int                `json:"next_lease_id"`
	Pools       []snapshotPool     `json:"pools"`
	Leases      []Lease            `json:"leases"`
	Quarantine  []QuarantineRecord `json:"quarantine"`
}

type snapshotPool struct {
	ID        string   `json:"id"`
	Addresses []string `json:"addresses"`
}

// DhcpAddressLease owns address pools, leases and the quarantine area.
type DhcpAddressLease struct {
	cfg LeaseConfig
	now time.Time
	mu  sync.Mutex

	pools        map[string]*poolEntry
	addressPool  map[string]string
	leases       map[string]*Lease
	nextLeaseID  int
	clientLease  map[string]string
	addressLease map[string]string
	quarantine   map[string]*QuarantineRecord
}

// NewDhcpAddressLease builds an empty module with the given limits.
func NewDhcpAddressLease(cfg LeaseConfig) *DhcpAddressLease {
	return &DhcpAddressLease{
		cfg:          cfg,
		now:          time.Now(),
		pools:        make(map[string]*poolEntry),
		addressPool:  make(map[string]string),
		leases:       make(map[string]*Lease),
		nextLeaseID:  1,
		clientLease:  make(map[string]string),
		addressLease: make(map[string]string),
		quarantine:   make(map[string]*QuarantineRecord),
	}
}

// Config returns the limits the module was built with.
func (d *DhcpAddressLease) Config() LeaseConfig {
	return d.cfg
}

// SetNow moves the module clock used for expiry and quarantine.
func (d *DhcpAddressLease) SetNow(now time.Time) {
	d.mu.Lock()
	d.now = now
	d.mu.Unlock()
}

func parseIPv4(value string) (string, error) {
	addr, err := netip.ParseAddr(value)
	if err != nil || !addr.Is4() {
		return "", ErrInvalidAddress
	}
	return addr.String(), nil
}

func parseIPv4Addr(value string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(value)
	if err != nil || !addr.Is4() {
		return netip.Addr{}, ErrInvalidAddress
	}
	return addr, nil
}

func lessAddress(left, right string) bool {
	a, errA := parseIPv4Addr(left)
	b, errB := parseIPv4Addr(right)
	if errA != nil || errB != nil {
		return left < right
	}
	return a.Compare(b) < 0
}

func sortAddresses(addresses []string) {
	sort.SliceStable(addresses, func(i, j int) bool {
		return lessAddress(addresses[i], addresses[j])
	})
}

func validLeaseState(state string) bool {
	switch state {
	case LeaseOffered, LeaseBound, LeaseRenewing, LeaseExpired, LeaseReleased, LeaseConflicted:
		return true
	default:
		return false
	}
}

func liveState(state string) bool {
	switch state {
	case LeaseOffered, LeaseBound, LeaseRenewing:
		return true
	default:
		return false
	}
}

func (d *DhcpAddressLease) validTTL(ttl time.Duration) bool {
	if ttl <= 0 {
		return false
	}
	return d.cfg.MaxTTL <= 0 || ttl <= d.cfg.MaxTTL
}

func (d *DhcpAddressLease) normalizeLocked() {
	for id, lease := range d.leases {
		if !liveState(lease.State) || d.now.Before(lease.ExpiresAt) {
			continue
		}
		lease.State = LeaseExpired
		if current, ok := d.clientLease[lease.ClientID]; ok && current == id {
			delete(d.clientLease, lease.ClientID)
		}
		if current, ok := d.addressLease[lease.Address]; ok && current == id {
			delete(d.addressLease, lease.Address)
		}
	}
}

func (d *DhcpAddressLease) quarantineActiveLocked(address string) bool {
	record, ok := d.quarantine[address]
	return ok && d.now.Before(record.Until)
}

// RegisterPool adds one address pool.
func (d *DhcpAddressLease) RegisterPool(poolID string, addresses []string) (PoolState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if strings.TrimSpace(poolID) == "" {
		return PoolState{}, ErrInvalidPool
	}
	if _, exists := d.pools[poolID]; exists {
		return PoolState{}, ErrPoolExists
	}
	if len(addresses) == 0 {
		return PoolState{}, ErrInvalidPool
	}
	if d.cfg.MaxPoolSize > 0 && len(addresses) > d.cfg.MaxPoolSize {
		return PoolState{}, ErrPoolLimit
	}
	if d.cfg.MaxPools > 0 && len(d.pools) >= d.cfg.MaxPools {
		return PoolState{}, ErrPoolLimit
	}

	normalized := make([]string, 0, len(addresses))
	seen := make(map[string]struct{}, len(addresses))
	for _, address := range addresses {
		canonical, err := parseIPv4(address)
		if err != nil {
			return PoolState{}, ErrInvalidAddress
		}
		if _, exists := seen[canonical]; exists {
			return PoolState{}, ErrAddressExists
		}
		if _, exists := d.addressPool[canonical]; exists {
			return PoolState{}, ErrAddressExists
		}
		seen[canonical] = struct{}{}
		normalized = append(normalized, canonical)
	}
	sortAddresses(normalized)

	pool := &poolEntry{id: poolID, addresses: normalized}
	d.pools[poolID] = pool
	for _, address := range normalized {
		d.addressPool[address] = poolID
	}
	return PoolState{ID: poolID, Total: len(normalized), Free: len(normalized)}, nil
}

// Offer proposes one lease to a client identifier.
func (d *DhcpAddressLease) Offer(poolID, clientID, requestedIP string, ttl time.Duration) (Lease, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.normalizeLocked()
	if strings.TrimSpace(clientID) == "" {
		return Lease{}, ErrInvalidClient
	}
	if !d.validTTL(ttl) {
		return Lease{}, ErrInvalidTTL
	}
	pool, ok := d.pools[poolID]
	if !ok {
		return Lease{}, ErrPoolNotFound
	}
	if id, ok := d.clientLease[clientID]; ok {
		if lease, exists := d.leases[id]; exists && liveState(lease.State) && d.now.Before(lease.ExpiresAt) {
			return *lease, nil
		}
		delete(d.clientLease, clientID)
	}

	chosen := ""
	if requestedIP != "" {
		canonical, err := parseIPv4(requestedIP)
		if err != nil {
			return Lease{}, ErrInvalidAddress
		}
		if owner, registered := d.addressPool[canonical]; !registered || owner != poolID {
			return Lease{}, ErrAddressUnavailable
		}
		if d.quarantineActiveLocked(canonical) {
			return Lease{}, ErrAddressUnavailable
		}
		if _, occupied := d.addressLease[canonical]; occupied {
			return Lease{}, ErrAddressUnavailable
		}
		chosen = canonical
	} else {
		for _, address := range pool.addresses {
			if d.quarantineActiveLocked(address) {
				continue
			}
			if _, occupied := d.addressLease[address]; occupied {
				continue
			}
			chosen = address
			break
		}
		if chosen == "" {
			return Lease{}, ErrNoFreeAddress
		}
	}

	lease := &Lease{
		ID:        fmt.Sprintf("l-%d", d.nextLeaseID),
		PoolID:    poolID,
		ClientID:  clientID,
		Address:   chosen,
		State:     LeaseOffered,
		OfferedAt: d.now,
		ExpiresAt: d.now.Add(ttl),
	}
	d.nextLeaseID++
	d.leases[lease.ID] = lease
	d.clientLease[clientID] = lease.ID
	d.addressLease[chosen] = lease.ID
	return *lease, nil
}

// Bind moves one offered lease into the bound state.
func (d *DhcpAddressLease) Bind(leaseID string) (Lease, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.normalizeLocked()
	lease, ok := d.leases[leaseID]
	if !ok {
		return Lease{}, ErrLeaseNotFound
	}
	switch lease.State {
	case LeaseBound, LeaseRenewing:
		return *lease, nil
	case LeaseOffered:
		if !d.now.Before(lease.ExpiresAt) {
			return Lease{}, ErrLeaseExpired
		}
		lease.State = LeaseBound
		lease.BoundAt = d.now
		lease.FirstBoundAt = d.now
		return *lease, nil
	case LeaseExpired:
		return Lease{}, ErrLeaseExpired
	default:
		return Lease{}, ErrLeaseState
	}
}

// Renew extends one bound or renewing lease.
func (d *DhcpAddressLease) Renew(leaseID string, ttl time.Duration) (Lease, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.normalizeLocked()
	if !d.validTTL(ttl) {
		return Lease{}, ErrInvalidTTL
	}
	lease, ok := d.leases[leaseID]
	if !ok {
		return Lease{}, ErrLeaseNotFound
	}
	switch lease.State {
	case LeaseBound, LeaseRenewing:
		if !d.now.Before(lease.ExpiresAt) {
			return Lease{}, ErrLeaseExpired
		}
		lease.State = LeaseRenewing
		lease.ExpiresAt = d.now.Add(ttl)
		return *lease, nil
	case LeaseExpired:
		return Lease{}, ErrLeaseExpired
	default:
		return Lease{}, ErrLeaseState
	}
}

// Release returns one lease address to its pool.
func (d *DhcpAddressLease) Release(leaseID string) (Lease, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.normalizeLocked()
	lease, ok := d.leases[leaseID]
	if !ok {
		return Lease{}, ErrLeaseNotFound
	}
	switch lease.State {
	case LeaseReleased:
		return *lease, nil
	case LeaseExpired:
		return Lease{}, ErrLeaseExpired
	case LeaseConflicted:
		return Lease{}, ErrLeaseState
	case LeaseOffered, LeaseBound, LeaseRenewing:
		lease.State = LeaseReleased
		lease.ReleasedAt = d.now
		if current, ok := d.clientLease[lease.ClientID]; ok && current == lease.ID {
			delete(d.clientLease, lease.ClientID)
		}
		if current, ok := d.addressLease[lease.Address]; ok && current == lease.ID {
			delete(d.addressLease, lease.Address)
		}
		return *lease, nil
	default:
		return Lease{}, ErrLeaseState
	}
}

// MarkConflict quarantines one address after a conflict probe.
func (d *DhcpAddressLease) MarkConflict(address string) (QuarantineRecord, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.normalizeLocked()
	canonical, err := parseIPv4(address)
	if err != nil {
		return QuarantineRecord{}, ErrInvalidAddress
	}
	poolID, ok := d.addressPool[canonical]
	if !ok {
		return QuarantineRecord{}, ErrAddressNotFound
	}
	if record, exists := d.quarantine[canonical]; exists && d.now.Before(record.Until) {
		return *record, nil
	}

	if leaseID, occupied := d.addressLease[canonical]; occupied {
		if lease, exists := d.leases[leaseID]; exists && liveState(lease.State) {
			lease.State = LeaseConflicted
			if current, ok := d.clientLease[lease.ClientID]; ok && current == leaseID {
				delete(d.clientLease, lease.ClientID)
			}
		}
		delete(d.addressLease, canonical)
	}

	record := &QuarantineRecord{
		Address: canonical,
		PoolID:  poolID,
		Reason:  QuarantineReasonConflict,
		Since:   d.now,
		Until:   d.now.Add(d.cfg.QuarantineTTL),
	}
	d.quarantine[canonical] = record
	return *record, nil
}

// Quarantined lists the addresses currently kept out of allocation.
func (d *DhcpAddressLease) Quarantined() []QuarantineRecord {
	d.mu.Lock()
	defer d.mu.Unlock()

	records := make([]QuarantineRecord, 0)
	for _, record := range d.quarantine {
		if d.now.Before(record.Until) {
			records = append(records, *record)
		}
	}
	sort.SliceStable(records, func(i, j int) bool {
		return lessAddress(records[i].Address, records[j].Address)
	})
	return records
}

// LeaseOf returns the live lease of one client identifier.
func (d *DhcpAddressLease) LeaseOf(clientID string) (Lease, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.normalizeLocked()
	id, ok := d.clientLease[clientID]
	if !ok {
		return Lease{}, false
	}
	lease, ok := d.leases[id]
	if !ok || !liveState(lease.State) || !d.now.Before(lease.ExpiresAt) {
		return Lease{}, false
	}
	return *lease, true
}

// PoolUsage returns the current allocation counters of one pool.
func (d *DhcpAddressLease) PoolUsage(poolID string) (PoolState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.normalizeLocked()
	pool, ok := d.pools[poolID]
	if !ok {
		return PoolState{}, ErrPoolNotFound
	}
	state := PoolState{ID: poolID, Total: len(pool.addresses)}
	for _, address := range pool.addresses {
		if leaseID, occupied := d.addressLease[address]; occupied {
			if lease, exists := d.leases[leaseID]; exists && liveState(lease.State) {
				if lease.State == LeaseOffered {
					state.Offered++
				} else {
					state.Bound++
				}
				continue
			}
		}
		if d.quarantineActiveLocked(address) {
			state.Quarantined++
			continue
		}
		state.Free++
	}
	return state, nil
}

func leaseNumber(id string) int {
	if !strings.HasPrefix(id, "l-") {
		return 0
	}
	number, err := strconv.Atoi(strings.TrimPrefix(id, "l-"))
	if err != nil || number <= 0 {
		return 0
	}
	return number
}

// Snapshot exports pools, leases, quarantine records and lease numbering.
func (d *DhcpAddressLease) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.normalizeLocked()

	pools := make([]snapshotPool, 0, len(d.pools))
	for _, pool := range d.pools {
		addresses := append([]string(nil), pool.addresses...)
		pools = append(pools, snapshotPool{ID: pool.id, Addresses: addresses})
	}
	sort.Slice(pools, func(i, j int) bool { return pools[i].ID < pools[j].ID })

	leases := make([]Lease, 0, len(d.leases))
	for _, lease := range d.leases {
		leases = append(leases, *lease)
	}
	sort.SliceStable(leases, func(i, j int) bool {
		left, right := leaseNumber(leases[i].ID), leaseNumber(leases[j].ID)
		if left != 0 && right != 0 {
			return left < right
		}
		return leases[i].ID < leases[j].ID
	})

	quarantine := make([]QuarantineRecord, 0, len(d.quarantine))
	for _, record := range d.quarantine {
		if d.now.Before(record.Until) {
			quarantine = append(quarantine, *record)
		}
	}
	sort.SliceStable(quarantine, func(i, j int) bool {
		return lessAddress(quarantine[i].Address, quarantine[j].Address)
	})

	entry := snapshotEntry{
		Version:     1,
		NextLeaseID: d.nextLeaseID,
		Pools:       pools,
		Leases:      leases,
		Quarantine:  quarantine,
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (d *DhcpAddressLease) Restore(data []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if len(data) == 0 || bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return ErrBadSnapshot
	}
	var entry snapshotEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return ErrBadSnapshot
	}
	if entry.Version != 1 {
		return ErrBadSnapshot
	}
	if d.cfg.MaxPools > 0 && len(entry.Pools) > d.cfg.MaxPools {
		return ErrBadSnapshot
	}

	pools := make(map[string]*poolEntry, len(entry.Pools))
	addressPool := make(map[string]string)
	for _, pool := range entry.Pools {
		if strings.TrimSpace(pool.ID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := pools[pool.ID]; exists {
			return ErrBadSnapshot
		}
		if len(pool.Addresses) == 0 {
			return ErrBadSnapshot
		}
		if d.cfg.MaxPoolSize > 0 && len(pool.Addresses) > d.cfg.MaxPoolSize {
			return ErrBadSnapshot
		}
		addresses := make([]string, 0, len(pool.Addresses))
		seen := make(map[string]struct{}, len(pool.Addresses))
		for _, raw := range pool.Addresses {
			address, err := parseIPv4(raw)
			if err != nil {
				return ErrBadSnapshot
			}
			if _, exists := seen[address]; exists {
				return ErrBadSnapshot
			}
			if _, exists := addressPool[address]; exists {
				return ErrBadSnapshot
			}
			seen[address] = struct{}{}
			addressPool[address] = pool.ID
			addresses = append(addresses, address)
		}
		sortAddresses(addresses)
		pools[pool.ID] = &poolEntry{id: pool.ID, addresses: addresses}
	}

	leases := make(map[string]*Lease, len(entry.Leases))
	for index := range entry.Leases {
		lease := entry.Leases[index]
		if lease.ID == "" {
			return ErrBadSnapshot
		}
		if _, exists := leases[lease.ID]; exists {
			return ErrBadSnapshot
		}
		if strings.TrimSpace(lease.ClientID) == "" || !validLeaseState(lease.State) {
			return ErrBadSnapshot
		}
		address, err := parseIPv4(lease.Address)
		if err != nil {
			return ErrBadSnapshot
		}
		poolID, exists := addressPool[address]
		if !exists || poolID != lease.PoolID {
			return ErrBadSnapshot
		}
		lease.Address = address
		if liveState(lease.State) && !d.now.Before(lease.ExpiresAt) {
			lease.State = LeaseExpired
		}
		leases[lease.ID] = &lease
	}

	clientLease := make(map[string]string)
	addressLease := make(map[string]string)
	for id, lease := range leases {
		if !liveState(lease.State) || !d.now.Before(lease.ExpiresAt) {
			continue
		}
		if _, exists := clientLease[lease.ClientID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := addressLease[lease.Address]; exists {
			return ErrBadSnapshot
		}
		clientLease[lease.ClientID] = id
		addressLease[lease.Address] = id
	}

	quarantine := make(map[string]*QuarantineRecord, len(entry.Quarantine))
	for index := range entry.Quarantine {
		record := entry.Quarantine[index]
		address, err := parseIPv4(record.Address)
		if err != nil {
			return ErrBadSnapshot
		}
		poolID, exists := addressPool[address]
		if !exists || poolID != record.PoolID {
			return ErrBadSnapshot
		}
		if _, exists := quarantine[address]; exists {
			return ErrBadSnapshot
		}
		if d.now.Before(record.Until) {
			if _, occupied := addressLease[address]; occupied {
				return ErrBadSnapshot
			}
		}
		record.Address = address
		if record.Reason == "" {
			record.Reason = QuarantineReasonConflict
		}
		quarantine[address] = &record
	}

	nextLeaseID := entry.NextLeaseID
	if nextLeaseID <= 0 {
		nextLeaseID = 1
	}
	for id := range leases {
		if number := leaseNumber(id); number >= nextLeaseID {
			nextLeaseID = number + 1
		}
	}

	d.pools = pools
	d.addressPool = addressPool
	d.leases = leases
	d.nextLeaseID = nextLeaseID
	d.clientLease = clientLease
	d.addressLease = addressLease
	d.quarantine = quarantine
	return nil
}
