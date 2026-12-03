package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidConfig     = errors.New("invalid partition config")
	ErrInvalidEntry      = errors.New("invalid cache entry")
	ErrInvalidTenant     = errors.New("invalid tenant")
	ErrInvalidScope      = errors.New("invalid share scope")
	ErrScopeMissingOwner = errors.New("share scope must contain the owner tenant")
	ErrEntryExists       = errors.New("cache entry already exists")
	ErrEntryNotFound     = errors.New("cache entry not found")
	ErrEntryLimit        = errors.New("cache entry limit reached")
	ErrDerivedNotFound   = errors.New("derived source entry not found")
	ErrDerivedInvalid    = errors.New("derived source entry is not live")
	ErrGenerationOrder   = errors.New("tenant generation must increase")
	ErrTenantClosed      = errors.New("tenant is closed")
	ErrBadSnapshot       = errors.New("malformed partition snapshot")
)

// Entry states.
const (
	EntryLive        = "live"
	EntryInvalidated = "invalidated"
	EntryTombstone   = "tombstone"
)

// Miss reasons.
const (
	ReasonAbsent       = "absent"
	ReasonOutOfScope   = "out_of_scope"
	ReasonInvalidated  = "invalidated"
	ReasonTenantClosed = "tenant_closed"
)

// PartitionConfig carries the entry limit.
type PartitionConfig struct {
	MaxEntries int
}

// CacheEntry is one shared cache entry with its owning tenant and share scope.
type CacheEntry struct {
	Key         string
	Owner       string
	Payload     string
	Scope       []string
	DerivedFrom string
	Generation  int
	State       string
}

// HitResult is the outcome of one cache lookup.
type HitResult struct {
	Key     string
	Hit     bool
	Owner   string
	Payload string
	Reason  string
}

// InvalidationResult lists the keys changed by one generation change or close.
type InvalidationResult struct {
	Changed    []string
	Generation int
}

// PartitionStats is a consistent view of the partition.
type PartitionStats struct {
	Entries       int
	Live          int
	Invalidated   int
	Tombstoned    int
	MaxEntries    int
	ClosedTenants int
}

// TenantCachePartition owns cache entries, their owning tenants, share scopes
// and the invalidation propagation along derived entries.
type TenantCachePartition struct {
	cfg PartitionConfig
	mu  sync.Mutex

	entries     map[string]CacheEntry
	generations map[string]int
	closed      map[string]struct{}
	children    map[string]map[string]struct{}
}

// NewTenantCachePartition builds an empty partition with the given limit.
func NewTenantCachePartition(cfg PartitionConfig) *TenantCachePartition {
	return &TenantCachePartition{
		cfg:         cfg,
		entries:     make(map[string]CacheEntry),
		generations: make(map[string]int),
		closed:      make(map[string]struct{}),
		children:    make(map[string]map[string]struct{}),
	}
}

// Config returns the limit the partition was built with.
func (p *TenantCachePartition) Config() PartitionConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// Put stores one cache entry with an owner, a share scope and an optional source.
func (p *TenantCachePartition) Put(key, owner, payload string, scope []string, derivedFrom string) (CacheEntry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.cfg.MaxEntries <= 0 {
		return CacheEntry{}, ErrInvalidConfig
	}
	p.ensureState()

	key = strings.TrimSpace(key)
	if key == "" {
		return CacheEntry{}, ErrInvalidEntry
	}
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return CacheEntry{}, ErrInvalidTenant
	}

	normalizedScope, err := normalizeScope(scope, owner)
	if err != nil {
		return CacheEntry{}, err
	}

	if _, ok := p.entries[key]; ok {
		return CacheEntry{}, ErrEntryExists
	}
	if len(p.entries) >= p.cfg.MaxEntries {
		return CacheEntry{}, ErrEntryLimit
	}
	if _, closed := p.closed[owner]; closed {
		return CacheEntry{}, ErrTenantClosed
	}

	derivedFrom = strings.TrimSpace(derivedFrom)
	if derivedFrom != "" {
		source, ok := p.entries[derivedFrom]
		if !ok {
			return CacheEntry{}, ErrDerivedNotFound
		}
		if source.State != EntryLive {
			return CacheEntry{}, ErrDerivedInvalid
		}
	}

	entry := CacheEntry{
		Key:         key,
		Owner:       owner,
		Payload:     payload,
		Scope:       normalizedScope,
		DerivedFrom: derivedFrom,
		Generation:  p.generations[owner],
		State:       EntryLive,
	}
	p.entries[key] = entry
	if derivedFrom != "" {
		childSet := p.children[derivedFrom]
		if childSet == nil {
			childSet = make(map[string]struct{})
			p.children[derivedFrom] = childSet
		}
		childSet[key] = struct{}{}
	}

	return cloneEntry(entry), nil
}

// Get resolves one lookup under the owner and share scope rules.
func (p *TenantCachePartition) Get(key, requester string) (HitResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureState()

	key = strings.TrimSpace(key)
	requester = strings.TrimSpace(requester)

	entry, exists := p.entries[key]
	result := HitResult{Key: key}
	if exists {
		result.Owner = entry.Owner
	}
	if _, closed := p.closed[requester]; closed {
		result.Reason = ReasonTenantClosed
		return result, nil
	}
	if !exists {
		result.Reason = ReasonAbsent
		return result, nil
	}

	switch entry.State {
	case EntryInvalidated:
		result.Reason = ReasonInvalidated
		return result, nil
	case EntryTombstone:
		result.Reason = ReasonTenantClosed
		return result, nil
	}

	if requester == entry.Owner || scopeContains(entry.Scope, requester) {
		result.Hit = true
		result.Payload = entry.Payload
		return result, nil
	}

	result.Reason = ReasonOutOfScope
	return result, nil
}

// SetTenantGeneration advances one tenant generation and invalidates its entries.
func (p *TenantCachePartition) SetTenantGeneration(tenant string, generation int) (InvalidationResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.cfg.MaxEntries <= 0 {
		return InvalidationResult{}, ErrInvalidConfig
	}
	p.ensureState()

	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return InvalidationResult{}, ErrInvalidTenant
	}
	if generation <= p.generations[tenant] {
		return InvalidationResult{}, ErrGenerationOrder
	}

	p.generations[tenant] = generation
	changed := make(map[string]struct{})
	seeds := make([]string, 0)
	for key, entry := range p.entries {
		if entry.Owner != tenant {
			continue
		}
		seeds = append(seeds, key)
		if entry.State == EntryLive {
			entry.State = EntryInvalidated
			p.entries[key] = entry
			changed[key] = struct{}{}
		}
	}
	p.propagate(seeds, changed)

	return InvalidationResult{
		Changed:    sortedKeys(changed),
		Generation: generation,
	}, nil
}

// Generation returns the current generation of one tenant.
func (p *TenantCachePartition) Generation(tenant string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureState()
	return p.generations[strings.TrimSpace(tenant)]
}

// CloseTenant closes one tenant and tombstones its entries and descendants.
func (p *TenantCachePartition) CloseTenant(tenant string) (InvalidationResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.cfg.MaxEntries <= 0 {
		return InvalidationResult{}, ErrInvalidConfig
	}
	p.ensureState()

	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return InvalidationResult{}, ErrInvalidTenant
	}
	if _, closed := p.closed[tenant]; closed {
		return InvalidationResult{
			Changed:    []string{},
			Generation: p.generations[tenant],
		}, nil
	}

	p.closed[tenant] = struct{}{}
	changed := make(map[string]struct{})
	seeds := make([]string, 0)
	for key, entry := range p.entries {
		if entry.Owner != tenant {
			continue
		}
		seeds = append(seeds, key)
		if entry.State != EntryTombstone {
			entry.State = EntryTombstone
			p.entries[key] = entry
			changed[key] = struct{}{}
		}
	}
	p.propagate(seeds, changed)

	return InvalidationResult{
		Changed:    sortedKeys(changed),
		Generation: p.generations[tenant],
	}, nil
}

// EntryOf returns one cache entry by key.
func (p *TenantCachePartition) EntryOf(key string) (CacheEntry, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureState()

	entry, ok := p.entries[strings.TrimSpace(key)]
	if !ok {
		return CacheEntry{}, false
	}
	return cloneEntry(entry), true
}

// Entries lists every cache entry in key order.
func (p *TenantCachePartition) Entries() []CacheEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureState()

	keys := make([]string, 0, len(p.entries))
	for key := range p.entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	entries := make([]CacheEntry, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, cloneEntry(p.entries[key]))
	}
	return entries
}

// Stats returns the current partition counters.
func (p *TenantCachePartition) Stats() PartitionStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureState()

	stats := PartitionStats{
		Entries:       len(p.entries),
		MaxEntries:    p.cfg.MaxEntries,
		ClosedTenants: len(p.closed),
	}
	for _, entry := range p.entries {
		switch entry.State {
		case EntryLive:
			stats.Live++
		case EntryInvalidated:
			stats.Invalidated++
		case EntryTombstone:
			stats.Tombstoned++
		}
	}
	return stats
}

// Snapshot exports config, entries, generations and closed tenants.
func (p *TenantCachePartition) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ensureState()

	entries := make([]CacheEntry, 0, len(p.entries))
	for _, entry := range p.entries {
		entries = append(entries, cloneEntry(entry))
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Key < entries[j].Key
	})

	generations := make(map[string]int, len(p.generations))
	for tenant, generation := range p.generations {
		generations[tenant] = generation
	}
	closedTenants := make([]string, 0, len(p.closed))
	for tenant := range p.closed {
		closedTenants = append(closedTenants, tenant)
	}
	sort.Strings(closedTenants)

	config := p.cfg
	data, err := json.Marshal(partitionSnapshot{
		Config:        &config,
		Entries:       &entries,
		Generations:   &generations,
		ClosedTenants: &closedTenants,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a partition snapshot atomically.
func (p *TenantCachePartition) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	next, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	p.cfg = next.cfg
	p.entries = next.entries
	p.generations = next.generations
	p.closed = next.closed
	p.children = next.children
	return nil
}

type partitionSnapshot struct {
	Config        *PartitionConfig
	Entries       *[]CacheEntry
	Generations   *map[string]int
	ClosedTenants *[]string
}

type restoredPartition struct {
	cfg         PartitionConfig
	entries     map[string]CacheEntry
	generations map[string]int
	closed      map[string]struct{}
	children    map[string]map[string]struct{}
}

func normalizeScope(scope []string, owner string) ([]string, error) {
	normalized := make([]string, 0, len(scope))
	seen := make(map[string]struct{}, len(scope))
	for _, member := range scope {
		member = strings.TrimSpace(member)
		if member == "" {
			return nil, ErrInvalidScope
		}
		if _, ok := seen[member]; ok {
			continue
		}
		seen[member] = struct{}{}
		normalized = append(normalized, member)
	}
	sort.Strings(normalized)
	if _, ok := seen[owner]; !ok {
		return nil, ErrScopeMissingOwner
	}
	return normalized, nil
}

func scopeContains(scope []string, tenant string) bool {
	index := sort.SearchStrings(scope, tenant)
	return index < len(scope) && scope[index] == tenant
}

func cloneEntry(entry CacheEntry) CacheEntry {
	entry.Scope = append([]string(nil), entry.Scope...)
	return entry
}

func sortedKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (p *TenantCachePartition) ensureState() {
	if p.entries == nil {
		p.entries = make(map[string]CacheEntry)
	}
	if p.generations == nil {
		p.generations = make(map[string]int)
	}
	if p.closed == nil {
		p.closed = make(map[string]struct{})
	}
	if p.children == nil {
		p.children = make(map[string]map[string]struct{})
	}
}

func (p *TenantCachePartition) propagate(seeds []string, changed map[string]struct{}) {
	if len(seeds) == 0 {
		return
	}

	queue := append([]string(nil), seeds...)
	visited := make(map[string]struct{}, len(queue))
	for _, key := range queue {
		visited[key] = struct{}{}
	}

	for head := 0; head < len(queue); head++ {
		parentKey := queue[head]
		parent := p.entries[parentKey]
		for childKey := range p.children[parentKey] {
			child, ok := p.entries[childKey]
			if !ok {
				continue
			}

			if parent.State == EntryTombstone {
				if child.State != EntryTombstone {
					child.State = EntryTombstone
					p.entries[childKey] = child
					changed[childKey] = struct{}{}
				}
			} else if child.State == EntryLive {
				child.State = EntryInvalidated
				p.entries[childKey] = child
				changed[childKey] = struct{}{}
			}

			if _, seen := visited[childKey]; !seen {
				visited[childKey] = struct{}{}
				queue = append(queue, childKey)
			}
		}
	}
}

func decodeSnapshot(data []byte) (restoredPartition, error) {
	var snapshot *partitionSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil || snapshot == nil ||
		snapshot.Config == nil || snapshot.Entries == nil ||
		snapshot.Generations == nil || snapshot.ClosedTenants == nil {
		return restoredPartition{}, ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return restoredPartition{}, ErrBadSnapshot
	}

	restored := restoredPartition{
		cfg:         *snapshot.Config,
		entries:     make(map[string]CacheEntry, len(*snapshot.Entries)),
		generations: make(map[string]int, len(*snapshot.Generations)),
		closed:      make(map[string]struct{}, len(*snapshot.ClosedTenants)),
		children:    make(map[string]map[string]struct{}),
	}
	if snapshot.Config.MaxEntries <= 0 && len(*snapshot.Entries) > 0 {
		return restoredPartition{}, ErrBadSnapshot
	}
	if snapshot.Config.MaxEntries > 0 && len(*snapshot.Entries) > snapshot.Config.MaxEntries {
		return restoredPartition{}, ErrBadSnapshot
	}

	for tenant, generation := range *snapshot.Generations {
		tenant = strings.TrimSpace(tenant)
		if tenant == "" || generation < 0 {
			return restoredPartition{}, ErrBadSnapshot
		}
		if _, exists := restored.generations[tenant]; exists {
			return restoredPartition{}, ErrBadSnapshot
		}
		restored.generations[tenant] = generation
	}
	for _, tenant := range *snapshot.ClosedTenants {
		tenant = strings.TrimSpace(tenant)
		if tenant == "" {
			return restoredPartition{}, ErrBadSnapshot
		}
		if _, exists := restored.closed[tenant]; exists {
			return restoredPartition{}, ErrBadSnapshot
		}
		restored.closed[tenant] = struct{}{}
	}

	for _, entry := range *snapshot.Entries {
		key := strings.TrimSpace(entry.Key)
		owner := strings.TrimSpace(entry.Owner)
		derivedFrom := strings.TrimSpace(entry.DerivedFrom)
		if key == "" || owner == "" || key != entry.Key || owner != entry.Owner ||
			derivedFrom != entry.DerivedFrom || entry.Generation < 0 {
			return restoredPartition{}, ErrBadSnapshot
		}
		if entry.State != EntryLive && entry.State != EntryInvalidated && entry.State != EntryTombstone {
			return restoredPartition{}, ErrBadSnapshot
		}
		scope, err := normalizeScope(entry.Scope, owner)
		if err != nil || !sameStrings(scope, entry.Scope) {
			return restoredPartition{}, ErrBadSnapshot
		}
		if _, exists := restored.entries[key]; exists {
			return restoredPartition{}, ErrBadSnapshot
		}
		entry.Key = key
		entry.Owner = owner
		entry.DerivedFrom = derivedFrom
		entry.Scope = scope
		restored.entries[key] = entry
	}

	for key, entry := range restored.entries {
		if entry.DerivedFrom == "" {
			continue
		}
		if entry.DerivedFrom == key {
			return restoredPartition{}, ErrBadSnapshot
		}
		source, ok := restored.entries[entry.DerivedFrom]
		if !ok {
			return restoredPartition{}, ErrBadSnapshot
		}
		if entry.State == EntryLive && source.State != EntryLive {
			return restoredPartition{}, ErrBadSnapshot
		}
		childSet := restored.children[entry.DerivedFrom]
		if childSet == nil {
			childSet = make(map[string]struct{})
			restored.children[entry.DerivedFrom] = childSet
		}
		childSet[key] = struct{}{}
	}

	for _, entry := range restored.entries {
		if _, closed := restored.closed[entry.Owner]; closed && entry.State != EntryTombstone {
			return restoredPartition{}, ErrBadSnapshot
		}
		if entry.DerivedFrom == "" {
			continue
		}
		source := restored.entries[entry.DerivedFrom]
		if source.State == EntryTombstone && entry.State != EntryTombstone {
			return restoredPartition{}, ErrBadSnapshot
		}
		if source.State == EntryInvalidated && entry.State == EntryLive {
			return restoredPartition{}, ErrBadSnapshot
		}
		if entry.State == EntryLive {
			generation, ok := restored.generations[entry.Owner]
			if !ok {
				generation = 0
			}
			if entry.Generation != generation {
				return restoredPartition{}, ErrBadSnapshot
			}
		}
	}
	if hasSnapshotCycle(restored.entries) {
		return restoredPartition{}, ErrBadSnapshot
	}

	return restored, nil
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func hasSnapshotCycle(entries map[string]CacheEntry) bool {
	state := make(map[string]uint8, len(entries))
	var visit func(string) bool
	visit = func(key string) bool {
		switch state[key] {
		case 1:
			return true
		case 2:
			return false
		}
		state[key] = 1
		entry := entries[key]
		if entry.DerivedFrom != "" && visit(entry.DerivedFrom) {
			return true
		}
		state[key] = 2
		return false
	}
	for key := range entries {
		if visit(key) {
			return true
		}
	}
	return false
}
